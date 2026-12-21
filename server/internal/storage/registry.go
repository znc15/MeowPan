package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	cloudFolderCacheTTL     = 5 * time.Minute
	cloudFolderCacheMaxSize = 4096
)

type folderCacheEntry struct {
	id        string
	expiresAt time.Time
}

func newCloudTransport() *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	// Multipart uploads keep up to 32 part connections per policy in flight;
	// keep enough idle sockets that a 10-part upload never re-handshakes.
	tr.MaxIdleConns = 256
	tr.MaxIdleConnsPerHost = 64
	tr.IdleConnTimeout = 90 * time.Second
	tr.WriteBufferSize = 256 << 10
	tr.ReadBufferSize = 256 << 10
	tr.ForceAttemptHTTP2 = true
	return tr
}

var defaultCloudTransport = newCloudTransport()

// defaultCloudClient is the fallback shared client for drivers constructed
// outside a Registry (tests, probes of drafts).
var defaultCloudClient = &http.Client{Transport: defaultCloudTransport, Timeout: 5 * time.Minute}

const (
	cloudDriverCacheMaxSize = 256
	cloudDriverCacheTTL     = 30 * time.Second
)

type driverCacheEntry struct {
	driver    domain.StorageDriver
	expiresAt time.Time
}

// cacheKey identifies the exact policy snapshot a driver was built from. Any
// policy field change produces a new key, so a direct SQL edit can never serve
// a stale driver.
func (row *policyRow) cacheKey() string {
	return strings.Join([]string{
		row.ID, normalizeDriver(row.Driver), row.Region, row.Endpoint, row.Bucket, row.Prefix,
		row.SecretRef, row.OptionsJSON, row.UpdatedAt,
	}, "\x00")
}

// Registry resolves storage policies from the database into live StorageDrivers.
type Registry struct {
	refresh  singleflight.Group
	database *db.DB
	cfg      *config.Config

	probeMu sync.Mutex
	probes  map[string]*policyProbe

	folderCacheMu  sync.RWMutex
	folderCache    map[string]folderCacheEntry
	cloudTransport *http.Transport
	cloudClient    *http.Client

	driverCacheMu sync.RWMutex
	driverCache   map[string]driverCacheEntry
}

var _ domain.StorageRegistry = (*Registry)(nil)

// NewRegistry creates a storage policy registry.
func NewRegistry(database *db.DB, cfg *config.Config) *Registry {
	tr := newCloudTransport()
	return &Registry{
		database:       database,
		cfg:            cfg,
		probes:         make(map[string]*policyProbe),
		folderCache:    make(map[string]folderCacheEntry),
		driverCache:    make(map[string]driverCacheEntry),
		cloudTransport: tr,
		cloudClient:    &http.Client{Transport: tr, Timeout: 5 * time.Minute},
	}
}

func (r *Registry) httpTransport() *http.Transport {
	if r != nil && r.cloudTransport != nil {
		return r.cloudTransport
	}
	return defaultCloudTransport
}

// httpClient is the single connection pool shared by every HTTP-backed driver
// of this registry. Multipart uploads issue dozens of concurrent requests per
// policy; a per-driver client would multiply handshakes and idle sockets.
func (r *Registry) httpClient() *http.Client {
	if r != nil && r.cloudClient != nil {
		return r.cloudClient
	}
	if r != nil && r.cloudTransport != nil {
		return &http.Client{Transport: r.cloudTransport, Timeout: 5 * time.Minute}
	}
	return defaultCloudClient
}

func (r *Registry) cachedDriver(key string) (domain.StorageDriver, bool) {
	if r == nil {
		return nil, false
	}
	now := time.Now()
	r.driverCacheMu.RLock()
	entry, ok := r.driverCache[key]
	r.driverCacheMu.RUnlock()
	if !ok {
		return nil, false
	}
	if !now.Before(entry.expiresAt) {
		r.driverCacheMu.Lock()
		if cur, exists := r.driverCache[key]; exists && !now.Before(cur.expiresAt) {
			delete(r.driverCache, key)
		}
		r.driverCacheMu.Unlock()
		return nil, false
	}
	return entry.driver, true
}

func (r *Registry) storeDriver(key string, driver domain.StorageDriver) {
	if r == nil || driver == nil {
		return
	}
	now := time.Now()
	r.driverCacheMu.Lock()
	if r.driverCache == nil {
		r.driverCache = make(map[string]driverCacheEntry)
	}
	if len(r.driverCache) >= cloudDriverCacheMaxSize {
		for k, v := range r.driverCache {
			if !now.Before(v.expiresAt) {
				delete(r.driverCache, k)
			}
		}
		if len(r.driverCache) >= cloudDriverCacheMaxSize {
			clear(r.driverCache)
		}
	}
	r.driverCache[key] = driverCacheEntry{driver: driver, expiresAt: now.Add(cloudDriverCacheTTL)}
	r.driverCacheMu.Unlock()
}

func folderCacheKey(policyID, parentID, name string) string {
	return policyID + "\x00" + parentID + "\x00" + name
}

func (r *Registry) getFolderID(policyID, parentID, name string) (string, bool) {
	if r == nil {
		return "", false
	}
	key := folderCacheKey(policyID, parentID, name)
	now := time.Now()
	r.folderCacheMu.RLock()
	entry, ok := r.folderCache[key]
	r.folderCacheMu.RUnlock()
	if !ok {
		return "", false
	}
	if !now.Before(entry.expiresAt) {
		r.folderCacheMu.Lock()
		if cur, exists := r.folderCache[key]; exists && !now.Before(cur.expiresAt) {
			delete(r.folderCache, key)
		}
		r.folderCacheMu.Unlock()
		return "", false
	}
	return entry.id, true
}

func (r *Registry) setFolderID(policyID, parentID, name, id string) {
	if r == nil || id == "" {
		return
	}
	key := folderCacheKey(policyID, parentID, name)
	now := time.Now()
	r.folderCacheMu.Lock()
	if r.folderCache == nil {
		r.folderCache = make(map[string]folderCacheEntry)
	}
	if len(r.folderCache) >= cloudFolderCacheMaxSize {
		for k, v := range r.folderCache {
			if !now.Before(v.expiresAt) {
				delete(r.folderCache, k)
			}
		}
		if len(r.folderCache) >= cloudFolderCacheMaxSize {
			clear(r.folderCache)
		}
	}
	r.folderCache[key] = folderCacheEntry{
		id:        id,
		expiresAt: now.Add(cloudFolderCacheTTL),
	}
	r.folderCacheMu.Unlock()
}

func (r *Registry) deleteFolderID(policyID, parentID, name string) {
	if r == nil {
		return
	}
	key := folderCacheKey(policyID, parentID, name)
	r.folderCacheMu.Lock()
	delete(r.folderCache, key)
	r.folderCacheMu.Unlock()
}

func (r *Registry) clearPolicyFolders(policyID string) {
	if r == nil {
		return
	}
	prefix := policyID + "\x00"
	r.folderCacheMu.Lock()
	for k := range r.folderCache {
		if strings.HasPrefix(k, prefix) {
			delete(r.folderCache, k)
		}
	}
	r.folderCacheMu.Unlock()
}

type policyRow struct {
	ID               string
	Name             string
	Label            string
	Driver           string
	Region           string
	Endpoint         string
	Bucket           string
	Prefix           string
	SecretRef        string
	MaxFileSizeBytes int64
	AllowedMimeTypes string
	CapabilitiesJSON string
	OptionsJSON      string
	IsDefault        int
	Enabled          int
	QuotaTotalBytes  int64
	QuotaUsedBytes   int64
	UpdatedAt        string
}

const policySelectColumns = `
	p.id, p.name, p.label, p.driver, p.region, p.endpoint, p.bucket, p.prefix, p.secret_ref,
	p.max_file_size_bytes, p.allowed_mime_types, p.capabilities_json, p.options_json, p.is_default, p.enabled,
	p.quota_total_bytes, p.updated_at,
	` + PolicyUsageSQL + `
`

func scanPolicyRow(scan func(dest ...any) error) (*policyRow, error) {
	row := &policyRow{}
	err := scan(
		&row.ID, &row.Name, &row.Label, &row.Driver, &row.Region, &row.Endpoint, &row.Bucket, &row.Prefix, &row.SecretRef,
		&row.MaxFileSizeBytes, &row.AllowedMimeTypes, &row.CapabilitiesJSON, &row.OptionsJSON, &row.IsDefault, &row.Enabled,
		&row.QuotaTotalBytes, &row.UpdatedAt, &row.QuotaUsedBytes,
	)
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (r *Registry) loadPolicy(ctx context.Context, policyID string) (*policyRow, error) {
	if r.database == nil {
		return nil, errors.New("storage registry has no database")
	}
	query := `SELECT ` + policySelectColumns + ` FROM storage_policies p WHERE p.id = ?`
	return scanPolicyRow(r.database.QueryRow(ctx, query, policyID).Scan)
}

// Driver resolution and probes need current configuration, not object usage.
func (r *Registry) loadDriverPolicy(ctx context.Context, id string) (*policyRow, *domain.APIError) {
	if r.database == nil {
		return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "存储策略数据库不可用", true)
	}
	row := &policyRow{ID: id}
	err := r.database.QueryRow(ctx, `SELECT driver,region,endpoint,bucket,prefix,secret_ref,options_json,enabled,updated_at
		FROM storage_policies WHERE id=?`, id).Scan(&row.Driver, &row.Region, &row.Endpoint, &row.Bucket, &row.Prefix,
		&row.SecretRef, &row.OptionsJSON, &row.Enabled, &row.UpdatedAt)
	if err != nil {
		return nil, policyLoadError(err)
	}
	return row, nil
}

func policyLoadError(err error) *domain.APIError {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "存储策略不存在", false)
	}
	return domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "加载存储策略失败", true)
}

func defaultCapsForDriver(driver string) map[string]bool {
	return DriverCapabilitiesFor(driver)
}

func capabilitiesForPolicy(driver, rawJSON string) map[string]bool {
	caps := defaultCapsForDriver(driver)
	if strings.TrimSpace(rawJSON) != "" {
		var override map[string]bool
		if err := json.Unmarshal([]byte(rawJSON), &override); err == nil {
			for k, v := range override {
				caps[k] = v
			}
		}
	}
	return caps
}

func (r *Registry) rowToInfo(row *policyRow) domain.StoragePolicyInfo {
	rawOpts := parseOptionsJSON(row.OptionsJSON)
	return domain.StoragePolicyInfo{
		ID:               row.ID,
		Name:             row.Name,
		Label:            row.Label,
		Remark:           PolicyRemark(rawOpts),
		Driver:           row.Driver,
		Region:           row.Region,
		Endpoint:         SafeEndpoint(row.Endpoint),
		Bucket:           row.Bucket,
		Prefix:           row.Prefix,
		MaxFileSizeBytes: domain.FormatBytesString(row.MaxFileSizeBytes),
		QuotaTotalBytes:  domain.FormatBytesString(row.QuotaTotalBytes),
		QuotaUsedBytes:   domain.FormatBytesString(row.QuotaUsedBytes),
		Capabilities:     capabilitiesForPolicy(row.Driver, row.CapabilitiesJSON),
		Options:          SanitizeOptions(rawOpts),
		IsDefault:        row.IsDefault != 0,
		Enabled:          row.Enabled != 0,
	}
}

func (r *Registry) ListPolicies(ctx context.Context) ([]domain.StoragePolicyInfo, *domain.APIError) {
	if r.database == nil {
		return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "存储策略数据库不可用", true)
	}
	query := `SELECT ` + policySelectColumns + ` FROM storage_policies p ORDER BY p.is_default DESC, p.id ASC`
	return r.listPolicies(ctx, query)
}

func (r *Registry) listPolicies(ctx context.Context, query string, args ...any) ([]domain.StoragePolicyInfo, *domain.APIError) {
	rows, err := r.database.Query(ctx, query, args...)
	if err != nil {
		return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "加载存储策略失败", true)
	}
	defer func() { _ = rows.Close() }()

	policies := make([]domain.StoragePolicyInfo, 0)
	for rows.Next() {
		row, scanErr := scanPolicyRow(rows.Scan)
		if scanErr != nil {
			return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取存储策略失败", true)
		}
		policies = append(policies, r.rowToInfo(row))
	}
	if err := rows.Err(); err != nil {
		return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取存储策略失败", true)
	}
	return policies, nil
}

func (r *Registry) localRootForPolicy(row *policyRow) string {
	dataDir := "."
	if r.cfg != nil && strings.TrimSpace(r.cfg.DataDir) != "" {
		dataDir = strings.TrimSpace(r.cfg.DataDir)
	}
	endpoint := strings.TrimSpace(row.Endpoint)
	if endpoint == "" {
		return dataDir
	}
	cleanEndpoint := filepath.Clean(endpoint)
	cleanData := filepath.Clean(dataDir)
	defaultObjectsDir := filepath.Clean(filepath.Join(cleanData, "objects"))
	if cleanEndpoint == defaultObjectsDir {
		return cleanData
	}
	if filepath.Base(cleanEndpoint) == "objects" {
		return filepath.Dir(cleanEndpoint)
	}
	return cleanEndpoint
}

func (r *Registry) s3ConfigForPolicy(row *policyRow, opts map[string]any, creds map[string]string) config.S3Config {
	var s3cfg config.S3Config
	if r.cfg != nil {
		s3cfg = r.cfg.S3
	}
	if row.Endpoint != "" {
		s3cfg.Endpoint = row.Endpoint
	} else if ep := optionString(opts, "endpoint"); ep != "" {
		s3cfg.Endpoint = ep
	}
	if row.Bucket != "" {
		s3cfg.Bucket = row.Bucket
	} else if bucket := optionString(opts, "bucket"); bucket != "" {
		s3cfg.Bucket = bucket
	}
	if row.Region != "" {
		s3cfg.Region = row.Region
	} else if region := optionString(opts, "region"); region != "" {
		s3cfg.Region = region
	}
	if row.Prefix != "" {
		s3cfg.Prefix = row.Prefix
	} else if prefix := optionString(opts, "prefix"); prefix != "" {
		s3cfg.Prefix = prefix
	}
	if v, ok := optionBool(opts, "force_path_style", "path_style", "pathstyle"); ok {
		s3cfg.ForcePathStyle = v
	}
	if ak := credValue(creds, "access_key_id", "access_key", "accesskeyid", "accesskey"); ak != "" {
		s3cfg.AccessKeyID = ak
	}
	if sk := credValue(creds, "secret_access_key", "secret_key", "secretaccesskey", "secretkey", "secret"); sk != "" {
		s3cfg.SecretAccessKey = sk
	}
	s3cfg.AccessKeyID = strings.TrimSpace(s3cfg.AccessKeyID)
	s3cfg.SecretAccessKey = strings.TrimSpace(s3cfg.SecretAccessKey)
	s3cfg.Enabled = true
	return s3cfg
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (r *Registry) buildDriver(row *policyRow) (domain.StorageDriver, *domain.APIError) {
	key := row.cacheKey()
	if driver, ok := r.cachedDriver(key); ok {
		return driver, nil
	}
	driver, apiErr := r.buildDriverUncached(row)
	if apiErr != nil {
		return nil, apiErr
	}
	r.storeDriver(key, driver)
	return driver, nil
}

// buildDriverUncached constructs a fresh driver. Credential resolution decrypts
// every secret option, which is far too expensive to repeat for each part.
func (r *Registry) buildDriverUncached(row *policyRow) (domain.StorageDriver, *domain.APIError) {
	driver := normalizeDriver(row.Driver)
	opts := decryptOptionsMap(parseOptionsJSON(row.OptionsJSON), r.cfg)
	creds := r.resolveCredentials(row, opts)
	client := r.httpClient()

	switch driver {
	case "local":
		return NewLocalDriver(r.localRootForPolicy(row)), nil
	case "s3":
		return NewS3Driver(r.s3ConfigForPolicy(row, opts, creds), client), nil
	case "oss", "cos", "obs", "r2", "b2", "qiniu":
		if _, ok := s3PresetFor(driver); !ok {
			break
		}
		return NewPresetS3Driver(driver, r.presetS3ConfigForPolicy(row, opts, creds), client), nil
	case "upyun":
		cfg := UpyunConfig{
			Endpoint: firstNonEmpty(row.Endpoint, optionString(opts, "endpoint")),
			Bucket:   row.Bucket,
			Prefix:   row.Prefix,
			Operator: credValue(creds, "operator", "username", "user", "access_key", "access_key_id", "accesskey", "accesskeyid"),
			Password: credValue(creds, "password", "secret_key", "secret_access_key", "secret", "secretkey", "secretaccesskey"),
		}
		return NewUpyunDriver(cfg, client), nil
	case "remote":
		cfg := RemoteConfig{
			Endpoint:  firstNonEmpty(row.Endpoint, optionString(opts, "endpoint")),
			Bucket:    row.Bucket,
			Prefix:    row.Prefix,
			AccessKey: credValue(creds, "access_key", "access_key_id", "accesskey", "accesskeyid"),
			SecretKey: credValue(creds, "secret_key", "secret_access_key", "signing_secret", "signingsecret", "secret", "secretkey", "secretaccesskey", "token", "password"),
		}
		return NewRemoteDriver(cfg, client), nil
	case "webdav":
		cfg := WebDAVConfig{
			Endpoint: firstNonEmpty(row.Endpoint, optionString(opts, "endpoint")),
			Bucket:   row.Bucket,
			Prefix:   row.Prefix,
			Username: credValue(creds, "username", "user", "operator", "access_key", "access_key_id", "accesskey", "accesskeyid"),
			Password: credValue(creds, "password", "secret_key", "secret_access_key", "secret", "secretkey", "secretaccesskey"),
			Token:    credValue(creds, "token", "access_token", "bearer_token", "accesstoken", "bearertoken"),
			AuthType: optionString(opts, "auth_type", "auth"),
		}
		return NewWebDAVDriver(cfg, client), nil
	case "google_drive", "dropbox", "box", "yandex_disk":
		return r.cloud(row, opts, creds), nil
	case "onedrive":
		cfg := OneDriveConfig{
			Endpoint:     firstNonEmpty(row.Endpoint, optionString(opts, "endpoint", "base_url"), "https://graph.microsoft.com/v1.0"),
			Prefix:       row.Prefix,
			AccessToken:  credValue(creds, "access_token", "token", "accesstoken"),
			RefreshToken: credValue(creds, "refresh_token", "refreshtoken"),
			ClientID:     firstNonEmpty(optionString(opts, "client_id", "clientid"), credValue(creds, "client_id", "clientid")),
			ClientSecret: credValue(creds, "client_secret", "clientsecret"),
			TenantID:     firstNonEmpty(optionString(opts, "tenant_id", "tenant", "tenantid"), credValue(creds, "tenant_id", "tenantid"), "common"),
			TokenURL:     optionString(opts, "token_url"),
			Scope:        optionString(opts, "scope"),
			DriveID:      optionString(opts, "drive_id", "driveid"),
			SiteID:       optionString(opts, "site_id", "siteid"),
		}
		if cfg.RefreshToken != "" {
			cfg.source = r.cloud(row, opts, creds)
		}
		return NewOneDriveStorageDriver(cfg, client), nil
	}
	return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable,
		fmt.Sprintf("不支持的存储驱动: %s", row.Driver), false)
}

func (r *Registry) enabledDriver(row *policyRow) (domain.StorageDriver, *domain.APIError) {
	if row.Enabled != 1 {
		return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "存储策略未启用", false)
	}
	return r.buildDriver(row)
}

// DriverForIO resolves a live driver without computing policy usage.
func (r *Registry) DriverForIO(ctx context.Context, id string) (domain.StorageDriver, *domain.APIError) {
	row, ae := r.loadDriverPolicy(ctx, id)
	if ae != nil {
		return nil, ae
	}
	return r.enabledDriver(row)
}

func (r *Registry) DriverForPolicy(ctx context.Context, policyID string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	row, err := r.loadPolicy(ctx, policyID)
	if err != nil {
		return nil, nil, policyLoadError(err)
	}
	driver, apiErr := r.enabledDriver(row)
	if apiErr != nil {
		return nil, nil, apiErr
	}
	info := r.rowToInfo(row)
	return driver, &info, nil
}

func probeFailureMessage(driver string) string {
	switch normalizeDriver(driver) {
	case "local":
		return "存储目录不可读写"
	case "s3", "oss", "cos", "obs", "r2", "b2", "qiniu":
		return "对象存储连接失败"
	case "upyun":
		return "又拍云存储连接失败"
	case "remote":
		return "远程存储节点连接失败"
	case "webdav":
		return "WebDAV 存储连接失败"
	case "onedrive":
		return "OneDrive 存储连接失败"
	case "google_drive", "dropbox", "box", "yandex_disk":
		return "云盘连接失败，请检查授权与根目录权限"
	default:
		return "存储探测失败"
	}
}

func (r *Registry) probeDriver(ctx context.Context, row *policyRow) (domain.ProbeResult, domain.StorageDriver) {
	result := domain.ProbeResult{
		PolicyID:  row.ID,
		Driver:    row.Driver,
		CheckedAt: domain.NowUTC(),
	}
	driver, apiErr := r.buildDriver(row)
	if apiErr != nil {
		result.Message = "存储策略配置无效"
		return result, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	latency, probeErr := driver.Probe(probeCtx)
	result.LatencyMs = max(0, latency)
	result.Healthy = probeErr == nil
	result.Message = "ok"
	if probeErr != nil {
		result.Message = probeFailureMessage(row.Driver)
	}
	return result, driver
}

// RegisterRoutes mounts storage policy and driver catalog HTTP endpoints.
func (r *Registry) RegisterRoutes(mux *http.ServeMux, authSvc domain.AuthService) {
	requireAuth := func(next http.Handler) http.Handler {
		if authSvc == nil {
			return next
		}
		return authSvc.RequireAuth(next)
	}
	requireCSRF := func(next http.Handler) http.Handler {
		if authSvc == nil {
			return next
		}
		return authSvc.RequireCSRF(next)
	}

	mux.Handle("GET /api/v1/storage/drivers", requireAuth(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		httpwrap.WriteJSON(w, req, http.StatusOK, DriverCatalog())
	})))

	mux.Handle("GET /api/v1/policies", requireAuth(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var policies []domain.StoragePolicyInfo
		var apiErr *domain.APIError
		if p := domain.PrincipalFromContext(req.Context()); p != nil {
			policies, apiErr = r.ListUserPolicies(req.Context(), p.UserID)
		} else {
			policies, apiErr = r.ListPolicies(req.Context())
		}
		if apiErr != nil {
			httpwrap.WriteError(w, req, apiErr)
			return
		}
		httpwrap.WriteJSON(w, req, http.StatusOK, policies)
	})))

	mux.Handle("POST /api/v1/policies/{id}/probe", requireAuth(requireCSRF(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		id := strings.TrimSpace(req.PathValue("id"))
		if id == "" {
			httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少存储策略 ID", false))
			return
		}
		if ae := r.checkProbeAccess(req.Context(), domain.PrincipalFromContext(req.Context()), id); ae != nil {
			httpwrap.WriteError(w, req, ae)
			return
		}
		result, apiErr := r.ProbePolicy(req.Context(), id)
		if apiErr != nil {
			httpwrap.WriteError(w, req, apiErr)
			return
		}
		httpwrap.WriteJSON(w, req, http.StatusOK, result)
	}))))
}

func (r *Registry) ProbeDraft(ctx context.Context, p domain.StoragePolicyInfo, secretRef string, options map[string]any) domain.ProbeResult {
	result := domain.ProbeResult{Driver: p.Driver, CheckedAt: domain.NowUTC(), Message: probeFailureMessage(p.Driver)}
	raw, _ := json.Marshal(options)
	d, ae := r.buildDriverUncached(&policyRow{Driver: p.Driver, Region: p.Region, Bucket: p.Bucket, Endpoint: p.Endpoint, Prefix: p.Prefix, SecretRef: secretRef, OptionsJSON: string(raw)})
	if ae != nil {
		return result
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ms, e := d.Probe(ctx)
	result.LatencyMs = ms
	if e == nil {
		result.Healthy = true
		result.Message = "连接正常"
	} else if ctx.Err() != nil {
		result.Message = "连接超时"
	} else if _, ok := d.(*cloudDriver); ok {
		result.Message = "云盘读写测试失败，请检查授权与目录权限"
		var status cloudStatus
		if errors.As(e, &status) {
			result.Message += ": " + status.Error()
		}
	}
	return result
}
