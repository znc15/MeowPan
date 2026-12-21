package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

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
	ReservedBytes    int64
	OpenUploads      int
	UpdatedAt        string
	FileCount        int
}

const adminPolicySelectSQL = `
	SELECT p.id, p.name, p.label, p.driver, p.region, p.endpoint, p.bucket, p.prefix, p.secret_ref,
		p.max_file_size_bytes, p.allowed_mime_types, p.capabilities_json, p.options_json, p.is_default, p.enabled,
		p.quota_total_bytes,
		` + storage.PolicyUsageSQL + `,
		CAST(COALESCE((SELECT SUM(us.total_size_bytes) FROM upload_sessions us WHERE us.policy_id=p.id AND us.status='open'),0) AS BIGINT),
		(SELECT COUNT(*) FROM upload_sessions us WHERE us.policy_id=p.id AND us.status='open'), p.updated_at,
 (SELECT COUNT(*) FROM nodes n WHERE n.policy_id=p.id AND n.deleted_at IS NULL AND n.kind='file')
 FROM storage_policies p
`

func scanPolicyRecord(sc scanner) (*policyRecord, error) {
	rec := &policyRecord{}
	err := sc.Scan(
		&rec.ID, &rec.Name, &rec.Label, &rec.Driver, &rec.Region, &rec.Endpoint, &rec.Bucket, &rec.Prefix, &rec.SecretRef,
		&rec.MaxFileSizeBytes, &rec.AllowedMimeTypes, &rec.CapabilitiesJSON, &rec.OptionsJSON, &rec.IsDefault, &rec.Enabled,
		&rec.QuotaTotalBytes, &rec.QuotaUsedBytes, &rec.ReservedBytes, &rec.OpenUploads, &rec.UpdatedAt, &rec.FileCount,
	)
	if err != nil {
		return nil, err
	}
	return rec, nil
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
		Remark:           storage.PolicyRemark(opts),
		Driver:           rec.Driver,
		Region:           rec.Region,
		Endpoint:         storage.SafeEndpoint(rec.Endpoint),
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
	for _, raw := range []string{endpoint, optEndpoint, adminOptionString(options, "token_url"), adminOptionString(options, "upload_url")} {
		if raw == "" || driver == "local" {
			continue
		}
		u, e := url.Parse(raw)
		if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || storage.SafeEndpoint(raw) != raw {
			errs["endpoint"] = "请填写无凭据的 HTTP(S) 端点"
		}
	}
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
	case "onedrive", "google_drive", "dropbox", "box", "yandex_disk":
		if adminOptionString(options, "access_token", "token", "refresh_token", "secret_ref") == "" {
			errs["options"] = "请授权云盘或提供凭据"
		}
		if adminOptionString(options, "refresh_token") != "" && adminOptionString(options, "client_id") == "" {
			errs["client_id"] = "请填写客户端 ID"
		}
	}
	for field, message := range storage.ValidateUploadOptions(options) {
		errs[field] = message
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
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}

func isForeignKeyConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "foreign key")
}

type policyView struct {
	domain.StoragePolicyInfo
	ReservedBytes    string              `json:"quota_reserved_bytes"`
	AvailableBytes   string              `json:"quota_available_bytes"`
	OpenUploads      int                 `json:"open_upload_count"`
	LastProbe        *domain.ProbeResult `json:"last_probe,omitempty"`
	FileCount        int                 `json:"file_count"`
	AllowedMimeTypes []string            `json:"allowed_mime_types"`
	Options          map[string]any      `json:"options"`
}

func viewPolicy(rec *policyRecord) policyView {
	info := policyRecordToInfo(rec)
	var allowed []string
	_ = json.Unmarshal([]byte(rec.AllowedMimeTypes), &allowed)
	if allowed == nil {
		allowed = []string{}
	}
	if info.Options == nil {
		info.Options = map[string]any{}
	}
	return policyView{
		StoragePolicyInfo: info, FileCount: rec.FileCount, AllowedMimeTypes: allowed, Options: info.Options,
		ReservedBytes:  domain.FormatBytesString(rec.ReservedBytes),
		AvailableBytes: domain.FormatBytesString(max(0, rec.QuotaTotalBytes-rec.QuotaUsedBytes-rec.ReservedBytes)),
		OpenUploads:    rec.OpenUploads,
	}
}

func (s *Service) listPolicies(r *http.Request) (any, error) {
	rows, err := s.db.Query(r.Context(), adminPolicySelectSQL+" ORDER BY p.is_default DESC,p.id")
	if err != nil {
		return nil, err
	}
	return collect(rows, func(sc scanner) (policyView, error) {
		rec, err := scanPolicyRecord(sc)
		if err != nil {
			return policyView{}, err
		}
		v := viewPolicy(rec)
		if reg, ok := s.storageReg.(*storage.Registry); ok && v.Enabled {
			v.LastProbe = reg.LastProbe(rec.ID, rec.UpdatedAt)
		}
		return v, nil
	})
}

type policyChange struct {
	GroupIDs     []string        `json:"group_ids"`
	Ticket       string          `json:"oauth_ticket"`
	ID           string          `json:"id"`
	Name         *string         `json:"name"`
	Label        *string         `json:"label"`
	Remark       *string         `json:"remark"`
	Driver       *string         `json:"driver"`
	Region       *string         `json:"region"`
	Endpoint     *string         `json:"endpoint"`
	Bucket       *string         `json:"bucket"`
	Prefix       *string         `json:"prefix"`
	SecretRef    *string         `json:"secret_ref"`
	Quota        json.RawMessage `json:"quota_total_bytes"`
	MaxFile      json.RawMessage `json:"max_file_size_bytes"`
	Allowed      []string        `json:"allowed_mime_types"`
	Options      json.RawMessage `json:"options"`
	Enabled      *bool           `json:"enabled"`
	Default      *bool           `json:"is_default"`
	Capabilities map[string]bool `json:"capabilities"`
}

func (s *Service) createPolicy(r *http.Request) (any, error) { return s.savePolicy(r, true) }
func (s *Service) updatePolicy(r *http.Request) (any, error) { return s.savePolicy(r, false) }

func (s *Service) savePolicy(r *http.Request, create bool) (any, error) {
	ctx, id, action := r.Context(), r.PathValue("id"), "policy.update"
	var req policyChange
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if create {
		id = strings.TrimSpace(req.ID)
		if id == "" {
			id = "pol-" + uuid.NewString()
		}
		action = "policy.create"
	} else if req.ID != "" || (req.Name == nil && req.Label == nil && req.Remark == nil && req.Driver == nil && req.Region == nil && req.Endpoint == nil && req.Bucket == nil && req.Prefix == nil && req.SecretRef == nil && req.Quota == nil && req.MaxFile == nil && req.Allowed == nil && req.Options == nil && req.Enabled == nil && req.Default == nil && req.Capabilities == nil && req.GroupIDs == nil && req.Ticket == "") {
		return nil, invalid("request", "请提供可编辑的策略字段")
	}
	incoming, _, err := parsePolicyOptionsField(req.Options)
	if err != nil {
		return nil, invalid("options", "请提供驱动配置对象")
	}
	var result policyView
	err = s.mutate(r, action, "storage_policy", id, func(tx *db.Tx) error {
		rec := &policyRecord{ID: id, QuotaTotalBytes: 100 << 30, MaxFileSizeBytes: 5 << 30, AllowedMimeTypes: "[]", OptionsJSON: "{}", Enabled: 1}
		if s.cfg != nil && s.cfg.MaxUploadBytes > 0 {
			rec.MaxFileSizeBytes = s.cfg.MaxUploadBytes
		}
		var err error
		if !create {
			rec, err = scanPolicyRecord(tx.QueryRow(ctx, adminPolicySelectSQL+" WHERE p.id=?", id))
			if err != nil {
				return err
			}
		}
		oldDriver := rec.Driver
		for dst, src := range map[*string]*string{&rec.Name: req.Name, &rec.Label: req.Label, &rec.Driver: req.Driver, &rec.Region: req.Region, &rec.Endpoint: req.Endpoint, &rec.Bucket: req.Bucket, &rec.Prefix: req.Prefix, &rec.SecretRef: req.SecretRef} {
			if src != nil {
				*dst = strings.TrimSpace(*src)
			}
		}
		rec.Driver = strings.ToLower(rec.Driver)
		if !create && oldDriver != rec.Driver {
			var used bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM objects WHERE policy_id=? UNION ALL SELECT 1 FROM upload_sessions WHERE policy_id=? AND status='open')`, id, id).Scan(&used); err != nil {
				return err
			}
			if used {
				return conflict("策略仍有关联对象或上传任务，无法切换驱动")
			}
			rec.OptionsJSON = "{}"
			if req.SecretRef == nil {
				rec.SecretRef = ""
			}
		}
		if req.Enabled != nil {
			rec.Enabled = boolInt(*req.Enabled)
		}
		makeDefault := req.Default != nil && *req.Default
		if rec.IsDefault == 1 && (rec.Enabled != 1 || (req.Default != nil && !*req.Default)) {
			return conflict("请先将其他启用的策略设为默认")
		}
		if makeDefault && rec.Enabled == 0 {
			return invalid("enabled", "默认策略必须启用")
		}
		if rec.Enabled == 0 && !create {
			var refs int
			if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM groups WHERE default_policy_id=?", id).Scan(&refs); err != nil {
				return err
			}
			if refs > 0 {
				return conflict("请先更改关联用户组的默认策略")
			}
		}
		rec.QuotaTotalBytes, err = bytesValue(req.Quota, "quota_total_bytes", rec.QuotaTotalBytes)
		if err != nil {
			return err
		}
		rec.MaxFileSizeBytes, err = bytesValue(req.MaxFile, "max_file_size_bytes", rec.MaxFileSizeBytes)
		if err != nil {
			return err
		}
		if req.Allowed != nil {
			for i, value := range req.Allowed {
				rule, valid := storage.NormalizeMimeRule(value)
				if !valid {
					return invalid("allowed_mime_types", "请填写有效的 MIME 类型，如 image/* 或 text/plain")
				}
				req.Allowed[i] = rule
			}
			raw, _ := json.Marshal(req.Allowed)
			rec.AllowedMimeTypes = string(raw)
		}
		opts := map[string]any{}
		if err := json.Unmarshal([]byte(rec.OptionsJSON), &opts); err != nil {
			return err
		}
		if opts == nil {
			opts = map[string]any{}
		}
		for k, v := range incoming {
			if v == nil {
				delete(opts, k)
				continue
			}
			if storage.IsSecretOptionKey(k) {
				str, ok := v.(string)
				if !ok {
					return invalid("options", "密钥参数应为文本")
				}
				if strings.TrimSpace(str) == "" {
					continue
				}
			}
			opts[k] = v
		}
		if rawRemark, hasRemark := opts["remark"]; hasRemark {
			str, ok := rawRemark.(string)
			if !ok {
				return invalid("remark", "备注应为文本")
			}
			norm := storage.NormalizePolicyRemark(str)
			if norm == "" {
				delete(opts, "remark")
			} else {
				opts["remark"] = norm
			}
		}
		if req.Remark != nil {
			norm := storage.NormalizePolicyRemark(*req.Remark)
			if norm == "" {
				delete(opts, "remark")
			} else {
				opts["remark"] = norm
			}
		}
		if req.Ticket != "" {
			if e := s.applyTicket(r, tx, req.Ticket, rec.Driver, opts, true); e != nil {
				return e
			}
		}
		validation := opts
		if rec.SecretRef != "" {
			validation = map[string]any{"secret_ref": rec.SecretRef}
			for k, v := range opts {
				validation[k] = v
			}
		}
		if errs := validatePolicyConfig(rec.Driver, rec.Name, rec.Label, rec.Endpoint, rec.Region, rec.Bucket, validation); len(errs) > 0 {
			return policyFieldError(errs)
		}
		if storage.SafeEndpoint(rec.Endpoint) != rec.Endpoint {
			return invalid("endpoint", "端点请移除凭据、查询参数和片段")
		}
		caps := storage.DriverCapabilitiesFor(rec.Driver)
		if oldDriver == rec.Driver && rec.CapabilitiesJSON != "" {
			_ = json.Unmarshal([]byte(rec.CapabilitiesJSON), &caps)
		}
		if caps == nil {
			caps = storage.DriverCapabilitiesFor(rec.Driver)
		}
		for k, v := range req.Capabilities {
			caps[k] = v
		}
		capsRaw, _ := json.Marshal(caps)
		rec.CapabilitiesJSON = string(capsRaw)
		raw, err := storage.SecureOptions(opts, s.cfg)
		if err != nil {
			return err
		}
		rec.OptionsJSON = string(raw)
		now := domain.NowUTC()
		args := []any{rec.Name, rec.Label, rec.Driver, rec.Region, rec.Endpoint, rec.Bucket, rec.Prefix, rec.SecretRef, rec.MaxFileSizeBytes, rec.AllowedMimeTypes, rec.CapabilitiesJSON, rec.OptionsJSON, rec.Enabled, rec.QuotaTotalBytes, now, id}
		if create {
			_, err = tx.Exec(ctx, `INSERT INTO storage_policies(name,label,driver,region,endpoint,bucket,prefix,secret_ref,max_file_size_bytes,allowed_mime_types,capabilities_json,options_json,enabled,quota_total_bytes,updated_at,id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, append(args, now)...)
		} else {
			_, err = tx.Exec(ctx, `UPDATE storage_policies SET name=?,label=?,driver=?,region=?,endpoint=?,bucket=?,prefix=?,secret_ref=?,max_file_size_bytes=?,allowed_mime_types=?,capabilities_json=?,options_json=?,enabled=?,quota_total_bytes=?,updated_at=? WHERE id=?`, args...)
		}
		if err != nil {
			return err
		}
		if makeDefault {
			if err := setDefaultPolicy(ctx, tx, id); err != nil {
				return err
			}
			rec.IsDefault = 1
		}
		if id == "pol-s3" {
			if err := db.PutSetting(ctx, tx, "policy:pol-s3", "managed", domain.PrincipalFromContext(ctx).UserID, now); err != nil {
				return err
			}
		}
		for _, group := range req.GroupIDs {
			if rec.Enabled == 0 {
				return invalid("group_ids", "请先启用存储策略")
			}
			if e := db.Changed(tx.Exec(ctx, "UPDATE groups SET default_policy_id=? WHERE id=?", id, group)); e != nil {
				return invalid("group_ids", "用户组不存在")
			}
		}
		result = viewPolicy(rec)
		return nil
	})
	if err == nil {
		s.db.InvalidateSettings(ctx)
	}
	return result, err
}

func (s *Service) deletePolicy(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "policy.delete", "storage_policy", id, func(tx *db.Tx) error {
		var def bool
		if err := tx.QueryRow(ctx, s.lock("SELECT is_default FROM storage_policies WHERE id=?"), id).Scan(&def); err != nil {
			return err
		}
		if def || id == "pol-local" {
			return conflict("默认策略及内置本地策略需保留")
		}
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE policy_id=? UNION ALL SELECT 1 FROM objects WHERE policy_id=?
 UNION ALL SELECT 1 FROM upload_sessions WHERE policy_id=? UNION ALL SELECT 1 FROM groups WHERE default_policy_id=?
 UNION ALL SELECT 1 FROM group_policies WHERE policy_id=?)`, id, id, id, id, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return conflict("策略仍被文件、对象、上传会话或用户组使用")
		}
		if id == "pol-s3" {
			if err := db.PutSetting(ctx, tx, "policy:pol-s3", "removed", domain.PrincipalFromContext(ctx).UserID, domain.NowUTC()); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "DELETE FROM storage_policies WHERE id=?", id)
		return err
	})
	if reg, ok := s.storageReg.(*storage.Registry); ok && err == nil {
		reg.InvalidateProbe(id)
	}
	if err == nil {
		s.db.InvalidateSettings(ctx)
	}
	return nil, err
}

func (s *Service) probePolicy(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	var driver string
	if err := s.db.QueryRow(ctx, "SELECT driver FROM storage_policies WHERE id=?", id).Scan(&driver); err != nil {
		return nil, err
	}
	start := time.Now()
	var result *domain.ProbeResult
	if s.storageReg != nil {
		res, ae := s.storageReg.ProbePolicy(ctx, id)
		if ae != nil {
			return nil, ae
		}
		result = res
	}
	if result == nil {
		result = &domain.ProbeResult{PolicyID: id, Driver: driver, LatencyMs: time.Since(start).Milliseconds(), CheckedAt: domain.NowUTC(), Message: "驱动不可用，请检查策略配置和服务连接"}
	}
	if result.Message == "" {
		if result.Healthy {
			result.Message = "ok"
		} else {
			result.Message = "驱动连接失败"
		}
	}
	return result, s.mutate(r, "policy.probe", "storage_policy", id, func(tx *db.Tx) error { return nil })
}
