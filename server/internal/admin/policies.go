package admin

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
)

type policyRecord struct {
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
}

const adminPolicySelectSQL = `
	SELECT p.id, p.name, p.label, p.driver, p.region, p.endpoint, p.bucket, p.prefix, p.secret_ref,
		p.max_file_size_bytes, p.allowed_mime_types, p.capabilities_json, p.options_json, p.is_default, p.enabled,
		p.quota_total_bytes,
		CAST(COALESCE((SELECT SUM(n.size_bytes) FROM nodes n WHERE n.policy_id = p.id AND n.deleted_at IS NULL), 0) AS BIGINT)
	FROM storage_policies p WHERE p.id = ?
`

type policyRowQueryer interface {
	QueryRow(ctx context.Context, query string, args ...any) *sql.Row
}

func scanPolicyRecord(scanner interface{ Scan(dest ...any) error }) (*policyRecord, error) {
	rec := &policyRecord{}
	err := scanner.Scan(
		&rec.ID, &rec.Name, &rec.Label, &rec.Driver, &rec.Region, &rec.Endpoint, &rec.Bucket, &rec.Prefix, &rec.SecretRef,
		&rec.MaxFileSizeBytes, &rec.AllowedMimeTypes, &rec.CapabilitiesJSON, &rec.OptionsJSON, &rec.IsDefault, &rec.Enabled,
		&rec.QuotaTotalBytes, &rec.QuotaUsedBytes,
	)
	if err != nil {
		return nil, err
	}
	return rec, nil
}

func loadPolicyRecordWith(ctx context.Context, q policyRowQueryer, id string) (*policyRecord, error) {
	return scanPolicyRecord(q.QueryRow(ctx, adminPolicySelectSQL, id))
}

func (s *Service) loadPolicyRecord(ctx context.Context, id string) (*policyRecord, error) {
	return loadPolicyRecordWith(ctx, s.db, id)
}

func policyRecordToInfo(rec *policyRecord) domain.StoragePolicyInfo {
	caps := map[string]bool{}
	if strings.TrimSpace(rec.CapabilitiesJSON) != "" {
		_ = json.Unmarshal([]byte(rec.CapabilitiesJSON), &caps)
	}
	if len(caps) == 0 {
		caps = storage.DriverCapabilitiesFor(rec.Driver)
	}
	opts := map[string]any{}
	if strings.TrimSpace(rec.OptionsJSON) != "" {
		_ = json.Unmarshal([]byte(rec.OptionsJSON), &opts)
	}
	return domain.StoragePolicyInfo{
		ID:               rec.ID,
		Name:             rec.Name,
		Label:            rec.Label,
		Driver:           rec.Driver,
		Region:           rec.Region,
		Endpoint:         rec.Endpoint,
		Bucket:           rec.Bucket,
		Prefix:           rec.Prefix,
		MaxFileSizeBytes: domain.FormatBytesString(rec.MaxFileSizeBytes),
		QuotaTotalBytes:  domain.FormatBytesString(rec.QuotaTotalBytes),
		QuotaUsedBytes:   domain.FormatBytesString(rec.QuotaUsedBytes),
		Capabilities:     caps,
		Options:          storage.SanitizeOptions(opts),
		IsDefault:        rec.IsDefault != 0,
		Enabled:          rec.Enabled != 0,
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func parseOptionalPolicyBytes(raw json.RawMessage) (int64, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, false, nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return 0, false, err
		}
		n, err := domain.ParseBytesString(s)
		return n, true, err
	}
	var n int64
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return 0, false, err
	}
	return n, true, nil
}

func parsePolicyOptionsField(raw json.RawMessage) (map[string]any, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false, nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil, false, err
		}
		trimmed = bytes.TrimSpace([]byte(s))
		if len(trimmed) == 0 {
			return map[string]any{}, true, nil
		}
	}
	if trimmed[0] != '{' {
		return nil, false, errors.New("options must be a JSON object")
	}
	var opts map[string]any
	if err := json.Unmarshal(trimmed, &opts); err != nil {
		return nil, false, err
	}
	if opts == nil {
		opts = map[string]any{}
	}
	return opts, true, nil
}

func adminOptionString(opts map[string]any, keys ...string) string {
	for _, wanted := range keys {
		wk := strings.ToLower(strings.TrimSpace(wanted))
		wk = strings.ReplaceAll(wk, "-", "_")
		for k, v := range opts {
			nk := strings.ToLower(strings.TrimSpace(k))
			nk = strings.ReplaceAll(nk, "-", "_")
			if nk != wk {
				continue
			}
			switch tv := v.(type) {
			case string:
				if s := strings.TrimSpace(tv); s != "" {
					return s
				}
			case float64:
				if tv != 0 {
					return strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(jsonNumberString(tv), ".0"), "."))
				}
			}
		}
	}
	return ""
}

func jsonNumberString(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func validatePolicyConfig(driver, name, label, endpoint, region, bucket string, options map[string]any) map[string]string {
	errs := map[string]string{}
	if strings.TrimSpace(name) == "" {
		errs["name"] = "不能为空"
	}
	if strings.TrimSpace(label) == "" {
		errs["label"] = "不能为空"
	}
	driver = strings.ToLower(strings.TrimSpace(driver))
	if !storage.IsSupportedDriver(driver) {
		errs["driver"] = "不支持的存储驱动"
		return errs
	}
	endpoint = strings.TrimSpace(endpoint)
	region = strings.TrimSpace(region)
	bucket = strings.TrimSpace(bucket)
	optEndpoint := adminOptionString(options, "endpoint")
	optRegion := adminOptionString(options, "region")
	optBucket := adminOptionString(options, "bucket")
	switch driver {
	case "local":
	case "s3":
		if endpoint == "" && optEndpoint == "" {
			errs["endpoint"] = "不能为空"
		}
		if bucket == "" && optBucket == "" {
			errs["bucket"] = "不能为空"
		}
	case "oss", "cos", "obs", "b2", "qiniu":
		if bucket == "" && optBucket == "" {
			errs["bucket"] = "不能为空"
		}
		if endpoint == "" && optEndpoint == "" && region == "" && optRegion == "" {
			errs["region"] = "区域或端点不能为空"
		}
	case "r2":
		if bucket == "" && optBucket == "" {
			errs["bucket"] = "不能为空"
		}
		if endpoint == "" && optEndpoint == "" && adminOptionString(options, "account_id", "accountid", "account") == "" {
			errs["account_id"] = "账号 ID 或端点不能为空"
		}
	case "upyun":
		if bucket == "" && optBucket == "" {
			errs["bucket"] = "不能为空"
		}
	case "remote", "webdav":
		if endpoint == "" && optEndpoint == "" {
			errs["endpoint"] = "不能为空"
		}
	case "onedrive":
	}
	return errs
}

func policyFieldError(errs map[string]string) *domain.APIError {
	apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "存储策略参数无效", false)
	apiErr.FieldErrors = errs
	return apiErr
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate") || strings.Contains(msg, "constraint failed")
}

func isForeignKeyConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "foreign key") || strings.Contains(msg, "constraint failed")
}

type createPolicyRequest struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Label            string          `json:"label"`
	Driver           string          `json:"driver"`
	Region           string          `json:"region"`
	Endpoint         string          `json:"endpoint"`
	Bucket           string          `json:"bucket"`
	Prefix           string          `json:"prefix"`
	SecretRef        string          `json:"secret_ref"`
	QuotaTotalBytes  json.RawMessage `json:"quota_total_bytes"`
	MaxFileSizeBytes json.RawMessage `json:"max_file_size_bytes"`
	AllowedMimeTypes []string        `json:"allowed_mime_types"`
	Options          json.RawMessage `json:"options"`
	Enabled          *bool           `json:"enabled"`
	IsDefault        *bool           `json:"is_default"`
	Capabilities     map[string]bool `json:"capabilities"`
}

type patchPolicyRequest struct {
	Label            *string         `json:"label"`
	Region           *string         `json:"region"`
	Endpoint         *string         `json:"endpoint"`
	Bucket           *string         `json:"bucket"`
	Prefix           *string         `json:"prefix"`
	SecretRef        *string         `json:"secret_ref"`
	QuotaTotalBytes  json.RawMessage `json:"quota_total_bytes"`
	MaxFileSizeBytes json.RawMessage `json:"max_file_size_bytes"`
	Options          json.RawMessage `json:"options"`
	Enabled          *bool           `json:"enabled"`
	IsDefault        *bool           `json:"is_default"`
}

var errPolicyNameExists = errors.New("storage policy name already exists")

func (s *Service) handleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	var req createPolicyRequest
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	driver := strings.ToLower(strings.TrimSpace(req.Driver))
	name := strings.TrimSpace(req.Name)
	label := strings.TrimSpace(req.Label)
	endpoint := strings.TrimSpace(req.Endpoint)
	region := strings.TrimSpace(req.Region)
	bucket := strings.TrimSpace(req.Bucket)
	prefix := strings.TrimSpace(req.Prefix)
	secretRef := strings.TrimSpace(req.SecretRef)

	options, _, optErr := parsePolicyOptionsField(req.Options)
	if optErr != nil {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "存储策略参数无效", false)
		apiErr.FieldErrors = map[string]string{"options": "必须是 JSON 对象"}
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if options == nil {
		options = map[string]any{}
	}
	if errs := validatePolicyConfig(driver, name, label, endpoint, region, bucket, options); len(errs) > 0 {
		httpwrap.WriteError(w, r, policyFieldError(errs))
		return
	}

	quotaTotal, hasQuota, err := parseOptionalPolicyBytes(req.QuotaTotalBytes)
	if err != nil || (hasQuota && quotaTotal < 0) {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "存储策略参数无效", false)
		apiErr.FieldErrors = map[string]string{"quota_total_bytes": "必须是非负十进制整数字符串"}
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if !hasQuota {
		quotaTotal = int64(100) * 1024 * 1024 * 1024
	}
	maxFile, hasMax, err := parseOptionalPolicyBytes(req.MaxFileSizeBytes)
	if err != nil || (hasMax && maxFile < 0) {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "存储策略参数无效", false)
		apiErr.FieldErrors = map[string]string{"max_file_size_bytes": "必须是非负十进制整数字符串"}
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if !hasMax {
		maxFile = int64(5) * 1024 * 1024 * 1024
		if s.cfg != nil && s.cfg.MaxUploadBytes > 0 {
			maxFile = s.cfg.MaxUploadBytes
		}
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	isDefault := false
	if req.IsDefault != nil {
		isDefault = *req.IsDefault
	}
	caps := storage.DriverCapabilitiesFor(driver)
	for k, v := range req.Capabilities {
		caps[k] = v
	}
	capsJSON, _ := json.Marshal(caps)
	allowedMimeJSON := "[]"
	if len(req.AllowedMimeTypes) > 0 {
		if b, err := json.Marshal(req.AllowedMimeTypes); err == nil {
			allowedMimeJSON = string(b)
		}
	}
	storedOpts := storage.EncryptOptionSecrets(options, s.cfg)
	if storedOpts == nil {
		storedOpts = map[string]any{}
	}
	optionsJSON, _ := json.Marshal(storedOpts)
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = "pol-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	now := domain.NowUTC()

	var created *policyRecord
	err = s.db.WithTx(r.Context(), func(tx *db.Tx) error {
		var count int
		if err := tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM storage_policies WHERE name = ?`, name).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return errPolicyNameExists
		}
		if isDefault {
			if _, err := tx.Exec(r.Context(), `UPDATE storage_policies SET is_default = 0, updated_at = ? WHERE is_default = 1`, now); err != nil {
				return err
			}
		}
		_, err := tx.Exec(r.Context(), `
			INSERT INTO storage_policies (id, name, label, driver, region, endpoint, bucket, prefix, secret_ref,
				max_file_size_bytes, allowed_mime_types, capabilities_json, options_json, is_default, enabled, quota_total_bytes,
				created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, id, name, label, driver, region, endpoint, bucket, prefix, secretRef,
			maxFile, allowedMimeJSON, string(capsJSON), string(optionsJSON), boolInt(isDefault), boolInt(enabled), quotaTotal,
			now, now)
		if err != nil {
			if isUniqueConstraintError(err) {
				return errPolicyNameExists
			}
			return err
		}
		rec, err := loadPolicyRecordWith(r.Context(), tx, id)
		if err != nil {
			return err
		}
		created = rec
		return nil
	})
	if err != nil {
		if errors.Is(err, errPolicyNameExists) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeNameConflict, "存储策略名称已存在", false))
			return
		}
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "创建存储策略失败", true))
		return
	}

	principal := domain.PrincipalFromContext(r.Context())
	actorID, actorRole := "", ""
	if principal != nil {
		actorID = principal.UserID
		actorRole = principal.Role
	}
	s.db.RecordAudit(r.Context(), domain.AuditEventDTO{
		Level:      "info",
		Service:    "admin",
		Action:     "admin.policy.create",
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: "storage_policy",
		TargetID:   created.ID,
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		Details: map[string]any{
			"name":       created.Name,
			"driver":     created.Driver,
			"bucket":     created.Bucket,
			"enabled":    created.Enabled != 0,
			"is_default": created.IsDefault != 0,
		},
	})
	httpwrap.WriteJSON(w, r, http.StatusCreated, policyRecordToInfo(created))
}

func (s *Service) handlePatchPolicy(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少存储策略 ID", false))
		return
	}
	var req patchPolicyRequest
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	hasQuota := len(bytes.TrimSpace(req.QuotaTotalBytes)) > 0 && !bytes.Equal(bytes.TrimSpace(req.QuotaTotalBytes), []byte("null"))
	hasMax := len(bytes.TrimSpace(req.MaxFileSizeBytes)) > 0 && !bytes.Equal(bytes.TrimSpace(req.MaxFileSizeBytes), []byte("null"))
	incomingOpts, hasOptions, optErr := parsePolicyOptionsField(req.Options)
	if optErr != nil {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "存储策略参数无效", false)
		apiErr.FieldErrors = map[string]string{"options": "必须是 JSON 对象"}
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if req.Label == nil && req.Region == nil && req.Endpoint == nil && req.Bucket == nil && req.Prefix == nil &&
		req.SecretRef == nil && !hasQuota && !hasMax && !hasOptions && req.Enabled == nil && req.IsDefault == nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "未提供可更新字段", false))
		return
	}

	rec, err := s.loadPolicyRecord(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "存储策略不存在", false))
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "加载存储策略失败", true))
		return
	}

	newLabel, newRegion, newEndpoint, newBucket, newPrefix, newSecretRef := rec.Label, rec.Region, rec.Endpoint, rec.Bucket, rec.Prefix, rec.SecretRef
	if req.Label != nil {
		newLabel = strings.TrimSpace(*req.Label)
	}
	if req.Region != nil {
		newRegion = strings.TrimSpace(*req.Region)
	}
	if req.Endpoint != nil {
		newEndpoint = strings.TrimSpace(*req.Endpoint)
	}
	if req.Bucket != nil {
		newBucket = strings.TrimSpace(*req.Bucket)
	}
	if req.Prefix != nil {
		newPrefix = strings.TrimSpace(*req.Prefix)
	}
	if req.SecretRef != nil {
		newSecretRef = strings.TrimSpace(*req.SecretRef)
	}
	newQuotaTotal := rec.QuotaTotalBytes
	if hasQuota {
		n, _, parseErr := parseOptionalPolicyBytes(req.QuotaTotalBytes)
		if parseErr != nil || n < 0 {
			apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "存储策略参数无效", false)
			apiErr.FieldErrors = map[string]string{"quota_total_bytes": "必须是非负十进制整数字符串"}
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		newQuotaTotal = n
	}
	newMaxFile := rec.MaxFileSizeBytes
	if hasMax {
		n, _, parseErr := parseOptionalPolicyBytes(req.MaxFileSizeBytes)
		if parseErr != nil || n < 0 {
			apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "存储策略参数无效", false)
			apiErr.FieldErrors = map[string]string{"max_file_size_bytes": "必须是非负十进制整数字符串"}
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		newMaxFile = n
	}

	existingOpts := map[string]any{}
	if strings.TrimSpace(rec.OptionsJSON) != "" {
		_ = json.Unmarshal([]byte(rec.OptionsJSON), &existingOpts)
	}
	validationOpts := existingOpts
	if hasOptions {
		validationOpts = make(map[string]any, len(existingOpts)+len(incomingOpts))
		for k, v := range existingOpts {
			validationOpts[k] = v
		}
		for k, v := range incomingOpts {
			validationOpts[k] = v
		}
	}
	if errs := validatePolicyConfig(rec.Driver, rec.Name, newLabel, newEndpoint, newRegion, newBucket, validationOpts); len(errs) > 0 {
		httpwrap.WriteError(w, r, policyFieldError(errs))
		return
	}

	now := domain.NowUTC()
	updates := make([]string, 0, 10)
	args := make([]any, 0, 11)
	changed := map[string]any{}
	if newLabel != rec.Label {
		updates = append(updates, "label = ?")
		args = append(args, newLabel)
		changed["label"] = map[string]any{"old": rec.Label, "new": newLabel}
	}
	if newRegion != rec.Region {
		updates = append(updates, "region = ?")
		args = append(args, newRegion)
		changed["region"] = map[string]any{"old": rec.Region, "new": newRegion}
	}
	if newEndpoint != rec.Endpoint {
		updates = append(updates, "endpoint = ?")
		args = append(args, newEndpoint)
		changed["endpoint"] = map[string]any{"old": rec.Endpoint, "new": newEndpoint}
	}
	if newBucket != rec.Bucket {
		updates = append(updates, "bucket = ?")
		args = append(args, newBucket)
		changed["bucket"] = map[string]any{"old": rec.Bucket, "new": newBucket}
	}
	if newPrefix != rec.Prefix {
		updates = append(updates, "prefix = ?")
		args = append(args, newPrefix)
		changed["prefix"] = map[string]any{"old": rec.Prefix, "new": newPrefix}
	}
	if newSecretRef != rec.SecretRef {
		updates = append(updates, "secret_ref = ?")
		args = append(args, newSecretRef)
		changed["secret_ref"] = map[string]any{"updated": true}
	}
	if newQuotaTotal != rec.QuotaTotalBytes {
		updates = append(updates, "quota_total_bytes = ?")
		args = append(args, newQuotaTotal)
		changed["quota_total_bytes"] = map[string]any{"old": domain.FormatBytesString(rec.QuotaTotalBytes), "new": domain.FormatBytesString(newQuotaTotal)}
	}
	if newMaxFile != rec.MaxFileSizeBytes {
		updates = append(updates, "max_file_size_bytes = ?")
		args = append(args, newMaxFile)
		changed["max_file_size_bytes"] = map[string]any{"old": domain.FormatBytesString(rec.MaxFileSizeBytes), "new": domain.FormatBytesString(newMaxFile)}
	}
	if hasOptions {
		merged := make(map[string]any, len(incomingOpts)+len(existingOpts))
		for k, v := range incomingOpts {
			if storage.IsSecretOptionKey(k) {
				if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
					continue
				}
			}
			merged[k] = v
		}
		for k, v := range existingOpts {
			if storage.IsSecretOptionKey(k) {
				if _, provided := incomingOpts[k]; !provided {
					merged[k] = v
				}
			}
		}
		storedOpts := storage.EncryptOptionSecrets(merged, s.cfg)
		if storedOpts == nil {
			storedOpts = map[string]any{}
		}
		optionsJSON, _ := json.Marshal(storedOpts)
		if string(optionsJSON) != rec.OptionsJSON {
			updates = append(updates, "options_json = ?")
			args = append(args, string(optionsJSON))
			changed["options"] = map[string]any{"updated": true}
		}
	}
	newEnabled := rec.Enabled != 0
	if req.Enabled != nil {
		newEnabled = *req.Enabled
		if boolInt(newEnabled) != rec.Enabled {
			updates = append(updates, "enabled = ?")
			args = append(args, boolInt(newEnabled))
			changed["enabled"] = map[string]any{"old": rec.Enabled != 0, "new": newEnabled}
		}
	}
	newIsDefault := rec.IsDefault != 0
	if req.IsDefault != nil {
		newIsDefault = *req.IsDefault
		if boolInt(newIsDefault) != rec.IsDefault {
			updates = append(updates, "is_default = ?")
			args = append(args, boolInt(newIsDefault))
			changed["is_default"] = map[string]any{"old": rec.IsDefault != 0, "new": newIsDefault}
		}
	}
	updates = append(updates, "updated_at = ?")
	args = append(args, now)

	var updated *policyRecord
	err = s.db.WithTx(r.Context(), func(tx *db.Tx) error {
		var existing int
		if err := tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM storage_policies WHERE id = ?`, id).Scan(&existing); err != nil {
			return err
		}
		if existing == 0 {
			return sql.ErrNoRows
		}
		if req.IsDefault != nil && *req.IsDefault {
			if _, err := tx.Exec(r.Context(), `UPDATE storage_policies SET is_default = 0, updated_at = ? WHERE id <> ?`, now, id); err != nil {
				return err
			}
		}
		query := `UPDATE storage_policies SET ` + strings.Join(updates, ", ") + ` WHERE id = ?`
		execArgs := append(append([]any(nil), args...), id)
		if _, err := tx.Exec(r.Context(), query, execArgs...); err != nil {
			return err
		}
		rec, err := loadPolicyRecordWith(r.Context(), tx, id)
		if err != nil {
			return err
		}
		updated = rec
		return nil
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "存储策略不存在", false))
			return
		}
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "更新存储策略失败", true))
		return
	}

	principal := domain.PrincipalFromContext(r.Context())
	actorID, actorRole := "", ""
	if principal != nil {
		actorID = principal.UserID
		actorRole = principal.Role
	}
	s.db.RecordAudit(r.Context(), domain.AuditEventDTO{
		Level:      "info",
		Service:    "admin",
		Action:     "admin.policy.update",
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: "storage_policy",
		TargetID:   id,
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		Details:    map[string]any{"changed": changed},
	})
	httpwrap.WriteJSON(w, r, http.StatusOK, policyRecordToInfo(updated))
}

func (s *Service) handleDeletePolicy(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少存储策略 ID", false))
		return
	}
	if id == "pol-local" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeInvalidArgument, "默认本地存储策略不可删除", false))
		return
	}
	rec, err := s.loadPolicyRecord(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "存储策略不存在", false))
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "加载存储策略失败", true))
		return
	}
	var nodeCount int
	if err := s.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM nodes WHERE policy_id = ? AND deleted_at IS NULL`, id).Scan(&nodeCount); err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "检查存储策略引用失败", true))
		return
	}
	if nodeCount > 0 {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeInvalidArgument, "存储策略仍被文件节点使用，无法删除", false))
		return
	}
	var objectCount int
	if err := s.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM objects WHERE policy_id = ?`, id).Scan(&objectCount); err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "检查存储策略引用失败", true))
		return
	}
	if objectCount > 0 {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeInvalidArgument, "存储策略仍被存储对象使用，无法删除", false))
		return
	}
	if _, err := s.db.Exec(r.Context(), `DELETE FROM storage_policies WHERE id = ?`, id); err != nil {
		if isForeignKeyConstraintError(err) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeInvalidArgument, "存储策略仍被引用，无法删除", false))
			return
		}
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "删除存储策略失败", true))
		return
	}

	principal := domain.PrincipalFromContext(r.Context())
	actorID, actorRole := "", ""
	if principal != nil {
		actorID = principal.UserID
		actorRole = principal.Role
	}
	s.db.RecordAudit(r.Context(), domain.AuditEventDTO{
		Level:      "info",
		Service:    "admin",
		Action:     "admin.policy.delete",
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: "storage_policy",
		TargetID:   id,
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		Details:    map[string]any{"name": rec.Name, "driver": rec.Driver},
	})
	httpwrap.WriteNoContent(w, r)
}
