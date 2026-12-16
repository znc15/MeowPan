package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/meowpan/server/internal/domain"
)

// OneDriveConfig configures the Microsoft Graph OneDrive/SharePoint driver.
type OneDriveConfig struct {
	source       *cloudDriver
	Endpoint     string
	Prefix       string
	AccessToken  string
	RefreshToken string
	ClientID     string
	ClientSecret string
	TenantID     string
	TokenURL     string
	Scope        string
	DriveID      string
	SiteID       string
}

type onedriveSession struct {
	storageKey string
	fullKey    string
	mimeType   string
	uploadURL  string
}

// OneDriveStorageDriver implements domain.StorageDriver against Microsoft
// Graph v1.0 OneDrive / SharePoint.
type OneDriveStorageDriver struct {
	cfg       OneDriveConfig
	client    *http.Client
	baseURL   string
	driveBase string
	prefix    string
	mu        sync.Mutex
	token     string
	expiresAt time.Time
	sessions  map[string]*onedriveSession
}

var _ domain.StorageDriver = (*OneDriveStorageDriver)(nil)

// NewOneDriveStorageDriver creates a Microsoft Graph OneDrive storage driver.
func NewOneDriveStorageDriver(cfg OneDriveConfig, clients ...*http.Client) *OneDriveStorageDriver {
	d := &OneDriveStorageDriver{cfg: cfg, sessions: make(map[string]*onedriveSession)}
	if len(clients) > 0 && clients[0] != nil {
		d.client = clients[0]
	} else {
		d.client = &http.Client{Timeout: 5 * time.Minute}
	}
	base := strings.TrimSpace(cfg.Endpoint)
	if base == "" {
		base = "https://graph.microsoft.com/v1.0"
	}
	base = strings.TrimRight(base, "/")
	d.baseURL = base
	if site := strings.TrimSpace(cfg.SiteID); site != "" {
		d.driveBase = base + "/sites/" + url.PathEscape(site) + "/drive"
	} else if drive := strings.TrimSpace(cfg.DriveID); drive != "" {
		d.driveBase = base + "/drives/" + url.PathEscape(drive)
	} else {
		d.driveBase = base + "/me/drive"
	}
	d.prefix = normalizePrefix(cfg.Prefix)
	return d
}

func (d *OneDriveStorageDriver) Kind() string { return "onedrive" }

func (d *OneDriveStorageDriver) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{
		Multipart:  true,
		Range:      true,
		Copy:       true,
		Presign:    false,
		StreamRead: true,
		Delete:     true,
		Probe:      true,
	}
}

func (d *OneDriveStorageDriver) fullKey(key string) (clean, full string, err error) {
	clean, err = sanitizeKey(key)
	if err != nil {
		return "", "", err
	}
	return clean, d.prefix + clean, nil
}

func escapeGraphPath(key string) string {
	segments := strings.Split(key, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return strings.Join(segments, "/")
}

func (d *OneDriveStorageDriver) itemURL(fullKey string) string {
	return d.driveBase + "/root:/" + escapeGraphPath(fullKey) + ":"
}

func (d *OneDriveStorageDriver) contentURL(fullKey string) string {
	return d.driveBase + "/root:/" + escapeGraphPath(fullKey) + ":/content"
}

func (d *OneDriveStorageDriver) uploadSessionURL(fullKey string) string {
	return d.driveBase + "/root:/" + escapeGraphPath(fullKey) + ":/createUploadSession"
}

func (d *OneDriveStorageDriver) copyURL(fullKey string) string {
	return d.driveBase + "/root:/" + escapeGraphPath(fullKey) + ":/copy"
}

func (d *OneDriveStorageDriver) accessToken(ctx context.Context) (string, error) {
	if d.cfg.source != nil {
		return d.cfg.source.token(ctx, "")
	}
	if token := strings.TrimSpace(d.cfg.AccessToken); token != "" {
		return token, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token != "" && time.Now().Before(d.expiresAt) {
		return d.token, nil
	}
	refresh := strings.TrimSpace(d.cfg.RefreshToken)
	if refresh == "" {
		return "", errors.New("onedrive access token is not configured")
	}
	tokenURL := strings.TrimSpace(d.cfg.TokenURL)
	if tokenURL == "" {
		tenant := strings.TrimSpace(d.cfg.TenantID)
		if tenant == "" {
			tenant = "common"
		}
		tokenURL = "https://login.microsoftonline.com/" + url.PathEscape(tenant) + "/oauth2/v2.0/token"
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refresh)
	if d.cfg.ClientID != "" {
		form.Set("client_id", d.cfg.ClientID)
	}
	if d.cfg.ClientSecret != "" {
		form.Set("client_secret", d.cfg.ClientSecret)
	}
	scope := strings.TrimSpace(d.cfg.Scope)
	if scope == "" {
		scope = "https://graph.microsoft.com/.default offline_access"
	}
	form.Set("scope", scope)
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := d.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("onedrive token refresh failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", providerResponseError("onedrive token", resp)
	}
	var result struct {
		AccessToken  string `json:"access_token"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("decode onedrive token response: %w", err)
	}
	if strings.TrimSpace(result.AccessToken) == "" {
		return "", errors.New("onedrive token response missing access_token")
	}
	d.token = strings.TrimSpace(result.AccessToken)
	ttl := time.Duration(result.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = time.Hour
	}
	if ttl > time.Minute {
		ttl -= 30 * time.Second
	}
	d.expiresAt = time.Now().Add(ttl)
	if strings.TrimSpace(result.RefreshToken) != "" {
		d.cfg.RefreshToken = strings.TrimSpace(result.RefreshToken)
	}
	return d.token, nil
}

func (d *OneDriveStorageDriver) newRequest(ctx context.Context, method, rawURL string, headers map[string]string, body io.Reader, contentLength int64) (*http.Request, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	token, err := d.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if body != nil && contentLength >= 0 {
		req.ContentLength = contentLength
		if contentLength == 0 {
			req.Body = http.NoBody
		}
	} else if body == nil {
		req.ContentLength = 0
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return req, nil
}

func (d *OneDriveStorageDriver) do(req *http.Request) (*http.Response, error) {
	if d.client == nil {
		return nil, errors.New("onedrive http client is nil")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("onedrive request failed: %w", err)
	}
	return resp, nil
}

type onedriveItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	ETag string `json:"eTag"`
}

func parseOneDriveItem(body []byte) onedriveItem {
	var item onedriveItem
	if len(bytes.TrimSpace(body)) > 0 {
		_ = json.Unmarshal(body, &item)
	}
	return item
}

func (d *OneDriveStorageDriver) PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
	cleanKey, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, err
	}
	tmp, written, sha, err := spoolToTemp(ctx, r)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	headers := map[string]string{}
	if strings.TrimSpace(mimeType) != "" {
		headers["Content-Type"] = mimeType
	}
	req, err := d.newRequest(ctx, http.MethodPut, d.contentURL(fullKey), headers, tmp, written)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerResponseError("onedrive", resp)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	item := parseOneDriveItem(body)
	outSize := written
	if item.Size > 0 {
		outSize = item.Size
	}
	etag := strings.TrimSpace(item.ETag)
	if etag == "" {
		etag = strings.TrimSpace(resp.Header.Get("ETag"))
	}
	if etag == "" {
		etag = quotedSHA256ETag(sha)
	}
	return &domain.ObjectMeta{
		StorageKey: cleanKey,
		SizeBytes:  outSize,
		ETag:       etag,
		SHA256:     sha,
	}, nil
}

func (d *OneDriveStorageDriver) createUploadSession(ctx context.Context, fullKey string) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"item": map[string]any{
			"@microsoft.graph.conflictBehavior": "replace",
			"name":                              path.Base(fullKey),
		},
	})
	headers := map[string]string{"Content-Type": "application/json"}
	req, err := d.newRequest(ctx, http.MethodPost, d.uploadSessionURL(fullKey), headers, bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return "", err
	}
	resp, err := d.do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", providerResponseError("onedrive", resp)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var result struct {
		UploadURL string `json:"uploadUrl"`
	}
	_ = json.Unmarshal(body, &result)
	uploadURL := strings.TrimSpace(result.UploadURL)
	if uploadURL != "" && !strings.Contains(uploadURL, "://") {
		if base, err := url.Parse(d.baseURL); err == nil {
			if ref, err := url.Parse(uploadURL); err == nil {
				uploadURL = base.ResolveReference(ref).String()
			}
		}
	}
	return uploadURL, nil
}

func (d *OneDriveStorageDriver) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
	cleanKey, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return "", err
	}
	uploadURL, err := d.createUploadSession(ctx, fullKey)
	if err != nil {
		return "", err
	}
	uploadID, err := stageInit()
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	d.sessions[uploadID] = &onedriveSession{
		storageKey: cleanKey,
		fullKey:    fullKey,
		mimeType:   mimeType,
		uploadURL:  uploadURL,
	}
	d.mu.Unlock()
	return uploadID, nil
}

func (d *OneDriveStorageDriver) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
	if _, _, err := d.fullKey(storageKey); err != nil {
		return "", "", 0, err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", "", 0, err
		}
	}
	return stagePutPart(driverUploadID, partNo, r)
}

func (d *OneDriveStorageDriver) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	cleanKey, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, err
	}
	files, err := stageOrderedPartFiles(driverUploadID, parts)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, part := range files {
		total += part.Size
	}
	if total == 0 {
		meta, putErr := d.PutObject(ctx, storageKey, "", bytes.NewReader(nil), 0)
		if putErr != nil {
			return nil, putErr
		}
		_ = stageRemove(driverUploadID)
		d.dropSession(driverUploadID)
		return meta, nil
	}
	d.mu.Lock()
	session := d.sessions[driverUploadID]
	d.mu.Unlock()
	uploadURL := ""
	if session != nil {
		uploadURL = session.uploadURL
	}
	if uploadURL == "" {
		uploadURL, err = d.createUploadSession(ctx, fullKey)
		if err != nil {
			return nil, err
		}
	}
	hasher := sha256.New()
	var offset int64
	var finalItem onedriveItem
	for _, part := range files {
		if part.Size == 0 {
			continue
		}
		pf, openErr := os.Open(part.Path)
		if openErr != nil {
			return nil, fmt.Errorf("open part %d: %w", part.PartNo, openErr)
		}
		start := offset
		end := offset + part.Size - 1
		headers := map[string]string{
			"Content-Range": fmt.Sprintf("bytes %d-%d/%d", start, end, total),
		}
		req, reqErr := d.newRequest(ctx, http.MethodPut, uploadURL, headers, io.TeeReader(pf, hasher), part.Size)
		if reqErr != nil {
			_ = pf.Close()
			return nil, reqErr
		}
		resp, doErr := d.do(req)
		if doErr != nil {
			_ = pf.Close()
			return nil, doErr
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		_ = pf.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("onedrive upload chunk failed: status %d", resp.StatusCode)
		}
		if item := parseOneDriveItem(body); item.ETag != "" || item.Size > 0 {
			finalItem = item
		}
		offset = end + 1
	}
	sha := hex.EncodeToString(hasher.Sum(nil))
	etag := strings.TrimSpace(finalItem.ETag)
	if etag == "" {
		etag = quotedSHA256ETag(sha)
	}
	outSize := total
	if finalItem.Size > 0 {
		outSize = finalItem.Size
	}
	_ = stageRemove(driverUploadID)
	d.dropSession(driverUploadID)
	return &domain.ObjectMeta{
		StorageKey: cleanKey,
		SizeBytes:  outSize,
		ETag:       etag,
		SHA256:     sha,
	}, nil
}

func (d *OneDriveStorageDriver) dropSession(uploadID string) {
	d.mu.Lock()
	delete(d.sessions, uploadID)
	d.mu.Unlock()
}

func (d *OneDriveStorageDriver) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
	if _, _, err := d.fullKey(storageKey); err != nil {
		return err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	d.mu.Lock()
	session := d.sessions[driverUploadID]
	d.mu.Unlock()
	var cancelErr error
	if session != nil && strings.TrimSpace(session.uploadURL) != "" {
		req, err := d.newRequest(ctx, http.MethodDelete, session.uploadURL, nil, nil, 0)
		if err != nil {
			cancelErr = err
		} else {
			resp, doErr := d.do(req)
			if doErr != nil {
				cancelErr = doErr
			} else {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				if resp.StatusCode != http.StatusNotFound && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
					cancelErr = fmt.Errorf("onedrive cancel upload failed: status %d", resp.StatusCode)
				}
				_ = resp.Body.Close()
			}
		}
	}
	_ = stageRemove(driverUploadID)
	d.dropSession(driverUploadID)
	return cancelErr
}

func (d *OneDriveStorageDriver) objectSize(ctx context.Context, fullKey string) (int64, bool) {
	req, err := d.newRequest(ctx, http.MethodGet, d.itemURL(fullKey), nil, nil, 0)
	if err != nil {
		return 0, false
	}
	resp, err := d.do(req)
	if err != nil {
		return 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	item := parseOneDriveItem(body)
	if item.Size >= 0 && len(bytes.TrimSpace(body)) > 0 {
		return item.Size, true
	}
	return 0, false
}

func (d *OneDriveStorageDriver) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, 0, err
	}
	if offset < 0 {
		return nil, 0, errors.New("range offset must be >= 0")
	}
	headers := map[string]string{"Range": rangeHeaderValue(offset, length)}
	req, err := d.newRequest(ctx, http.MethodGet, d.contentURL(fullKey), headers, nil, 0)
	if err != nil {
		return nil, 0, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset == 0 {
		if total, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); !ok || total != 0 {
			_ = resp.Body.Close()
			if size, ok := d.objectSize(ctx, fullKey); ok && size == 0 {
				return io.NopCloser(bytes.NewReader(nil)), 0, nil
			}
			return nil, 0, errors.New("onedrive range not satisfiable")
		}
	}
	return rangeResultFromResponse("onedrive", resp, offset, length)
}

func (d *OneDriveStorageDriver) CopyObject(ctx context.Context, srcKey, dstKey string) (*domain.ObjectMeta, error) {
	_, srcFull, err := d.fullKey(srcKey)
	if err != nil {
		return nil, err
	}
	cleanDst, dstFull, err := d.fullKey(dstKey)
	if err != nil {
		return nil, err
	}
	dir := path.Dir(dstFull)
	if dir == "." || dir == "/" {
		dir = ""
	}
	parentPath := "/drive/root:"
	if dir != "" {
		parentPath = "/drive/root:/" + dir
	}
	payload, _ := json.Marshal(map[string]any{
		"parentReference": map[string]any{"path": parentPath},
		"name":            path.Base(dstFull),
	})
	headers := map[string]string{"Content-Type": "application/json"}
	req, err := d.newRequest(ctx, http.MethodPost, d.copyURL(srcFull), headers, bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerResponseError("onedrive", resp)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	item := parseOneDriveItem(body)
	etag := strings.TrimSpace(item.ETag)
	if etag == "" {
		etag = strings.TrimSpace(resp.Header.Get("ETag"))
	}
	return &domain.ObjectMeta{
		StorageKey: cleanDst,
		SizeBytes:  item.Size,
		ETag:       etag,
		SHA256:     "",
	}, nil
}

func (d *OneDriveStorageDriver) DeleteObject(ctx context.Context, storageKey string) error {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return err
	}
	urls := []string{d.itemURL(fullKey), d.driveBase + "/root:/" + escapeGraphPath(fullKey)}
	for i, rawURL := range urls {
		req, err := d.newRequest(ctx, http.MethodDelete, rawURL, nil, nil, 0)
		if err != nil {
			return err
		}
		resp, err := d.do(req)
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return nil
		}
		if resp.StatusCode == http.StatusNotFound && i == 0 {
			continue
		}
		if resp.StatusCode == http.StatusNotFound {
			return nil
		}
		return providerResponseError("onedrive", &http.Response{StatusCode: resp.StatusCode, Body: io.NopCloser(bytes.NewReader(body))})
	}
	return nil
}

func (d *OneDriveStorageDriver) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "", errors.New("presign not supported on onedrive driver")
}

func (d *OneDriveStorageDriver) Probe(ctx context.Context) (int64, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := d.newRequest(ctx, http.MethodGet, d.driveBase, nil, nil, 0)
	if err != nil {
		return time.Since(start).Milliseconds(), err
	}
	resp, err := d.do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return latency, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return latency, fmt.Errorf("onedrive probe failed: status %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return latency, nil
}
