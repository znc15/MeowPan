package admin

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/jobs"
)

// Service implements admin user, group, quota, audit log, and metrics APIs.
type Service struct {
	db         *db.DB
	cfg        *config.Config
	cache      *cache.Cache
	authSvc    domain.AuthService
	storageReg domain.StorageRegistry
	metrics    *httpwrap.Metrics
	runner     *jobs.Runner
}

// NewService constructs an admin service.
func NewService(database *db.DB, cfg *config.Config, authSvc domain.AuthService, storageReg domain.StorageRegistry, metrics *httpwrap.Metrics) *Service {
	return &Service{
		db:         database,
		cfg:        cfg,
		authSvc:    authSvc,
		storageReg: storageReg,
		metrics:    metrics,
		runner:     jobs.NewRunner(database, storageReg, nil),
	}
}

// UseRunner attaches the running worker so cancellations reach its in-flight contexts.
func (s *Service) UseRunner(r *jobs.Runner) { s.runner = r }

// UseCache attaches the Two-Tier Cache for site asset caching and admin user/session invalidation.
func (s *Service) UseCache(c *cache.Cache) {
	if s == nil {
		return
	}
	s.cache = c
}

func (s *Service) getCache() *cache.Cache {
	if s == nil {
		return nil
	}
	if s.cache != nil {
		return s.cache
	}
	if s.db != nil {
		return s.db.Cache()
	}
	return nil
}

func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	secure := func(h http.HandlerFunc) http.Handler {
		if s.authSvc == nil {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpwrap.WriteError(w, r, domain.NewAPIError(401, domain.CodeSessionExpired, "请先登录", false))
			})
		}
		return s.authSvc.RequireAuth(s.authSvc.RequireRole(domain.RoleAdmin)(s.authSvc.RequireCSRF(h)))
	}
	s.registerBilling(mux, secure)
	s.registerGovernance(mux, secure)
	s.registerAnnouncements(mux, secure)
	mux.Handle("GET /api/v1/admin/overview", secure(respond(200, s.overview)))
	mux.Handle("GET /api/v1/admin/users", secure(respond(200, s.listUsers)))
	mux.Handle("POST /api/v1/admin/users", secure(respond(201, s.createUser)))
	mux.Handle("POST /api/v1/admin/users/quota-preview", secure(s.handleQuotaPreview))
	mux.Handle("POST /api/v1/admin/users/quota-apply", secure(s.handleQuotaApply))
	mux.Handle("POST /api/v1/admin/users/batch", secure(s.HandleBatchUsers))
	mux.Handle("GET /api/v1/admin/users/{id}", secure(s.HandleGetUser))
	mux.Handle("PATCH /api/v1/admin/users/{id}", secure(respond(200, s.updateUser)))
	mux.Handle("DELETE /api/v1/admin/users/{id}", secure(respond(204, s.deleteUser)))
	mux.Handle("POST /api/v1/admin/users/{id}/reset-password", secure(respond(204, s.resetPassword)))
	mux.Handle("POST /api/v1/admin/users/{id}/calibrate-quota", secure(s.HandleCalibrateUserQuota))
	mux.Handle("POST /api/v1/admin/users/{id}/revoke-sessions", secure(s.HandleRevokeUserSessions))
	mux.Handle("POST /api/v1/admin/users/{id}/disable-mfa", secure(s.HandleDisableUserMFA))
	mux.Handle("POST /api/v1/admin/users/{id}/avatar", secure(s.HandleUploadUserAvatar))
	mux.Handle("DELETE /api/v1/admin/users/{id}/avatar", secure(s.HandleDeleteUserAvatar))
	mux.Handle("GET /api/v1/admin/groups", secure(respond(200, s.listGroups)))
	mux.Handle("POST /api/v1/admin/groups", secure(respond(201, s.createGroup)))
	mux.Handle("PATCH /api/v1/admin/groups/{id}", secure(respond(200, s.updateGroup)))
	mux.Handle("DELETE /api/v1/admin/groups/{id}", secure(respond(204, s.deleteGroup)))
	mux.Handle("POST /api/v1/admin/policies/test", secure(respond(200, s.testDraft)))
	mux.Handle("POST /api/v1/admin/policies/oauth/start", secure(respond(200, s.startStorage)))
	mux.Handle("GET /oauth/admin/storage/{driver}/callback", secure(s.storageCallback))
	mux.Handle("GET /api/v1/admin/policies", secure(respond(200, s.listPolicies)))
	mux.Handle("POST /api/v1/admin/policies", secure(respond(201, s.createPolicy)))
	mux.Handle("PATCH /api/v1/admin/policies/{id}", secure(respond(200, s.updatePolicy)))
	mux.Handle("DELETE /api/v1/admin/policies/{id}", secure(respond(204, s.deletePolicy)))
	mux.Handle("POST /api/v1/admin/policies/{id}/probe", secure(respond(200, s.probePolicy)))
	mux.Handle("GET /api/v1/admin/files", secure(respond(200, s.listFiles)))
	mux.Handle("GET /api/v1/admin/files/{id}", secure(respond(200, s.getFile)))
	mux.Handle("PATCH /api/v1/admin/files/{id}", secure(respond(200, s.updateFile)))
	mux.Handle("DELETE /api/v1/admin/files/{id}", secure(respond(204, s.deleteFile)))
	mux.Handle("GET /api/v1/admin/shares", secure(respond(200, s.listShares)))
	mux.Handle("GET /api/v1/admin/shares/{id}", secure(respond(200, s.getShare)))
	mux.Handle("PATCH /api/v1/admin/shares/{id}", secure(respond(200, s.updateShare)))
	mux.Handle("DELETE /api/v1/admin/shares/{id}", secure(respond(204, s.deleteShare)))
	mux.Handle("GET /api/v1/admin/trash", secure(respond(200, s.listTrash)))
	mux.Handle("POST /api/v1/admin/trash/{id}/restore", secure(respond(200, s.restoreTrash)))
	mux.Handle("DELETE /api/v1/admin/trash/{id}", secure(respond(204, s.purgeTrash)))
	mux.Handle("POST /api/v1/admin/trash/purge-expired", secure(respond(200, s.purgeExpired)))
	mux.Handle("GET /api/v1/admin/settings/oauth-login", secure(respond(200, s.logins)))
	mux.Handle("PATCH /api/v1/admin/settings/oauth-login/{provider_key}", secure(respond(200, s.changeLogin)))
	mux.Handle("DELETE /api/v1/admin/settings/oauth-login/{provider_key}", secure(respond(204, s.deleteLogin)))
	mux.Handle("GET /api/v1/admin/settings", secure(respond(200, s.getSettings)))
	mux.Handle("PATCH /api/v1/admin/settings", secure(respond(200, s.updateSettings)))
	mux.Handle("GET /api/v1/admin/settings/captcha", secure(respond(200, s.getCaptcha)))
	mux.Handle("PUT /api/v1/admin/settings/captcha", secure(respond(200, s.updateCaptcha)))
	mux.Handle("POST /api/v1/admin/settings/assets/{slot}", secure(s.HandleUploadSiteAsset))
	mux.Handle("DELETE /api/v1/admin/settings/assets/{slot}", secure(s.HandleDeleteSiteAsset))
	mux.Handle("GET /api/v1/admin/oauth-providers", secure(respond(200, s.listProviders)))
	mux.Handle("PATCH /api/v1/admin/oauth-providers/{provider_key}", secure(respond(200, s.updateProvider)))
	mux.Handle("GET /api/v1/admin/jobs", secure(respond(200, s.listJobs)))
	mux.Handle("POST /api/v1/admin/jobs/{id}/retry", secure(respond(200, s.retryJob)))
	mux.Handle("POST /api/v1/admin/jobs/{id}/cancel", secure(respond(200, s.cancelJob)))
	mux.Handle("DELETE /api/v1/admin/jobs/{id}", secure(respond(204, s.deleteJob)))
	mux.Handle("GET /api/v1/admin/audit-logs", secure(s.handleAuditLogs))
	mux.Handle("GET /api/v1/admin/metrics", secure(s.handleMetrics))
}

type quotaChangeRequest struct {
	UserIDs            []string        `json:"user_ids"`
	NewQuotaLimitBytes json.RawMessage `json:"new_quota_limit_bytes"`
}

func parseByteInput(raw json.RawMessage) (int64, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少 new_quota_limit_bytes", false)
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return 0, err
		}
		return domain.ParseBytesString(s)
	}
	var n int64
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return 0, err
	}
	return n, nil
}

func parseQuotaRequest(r *http.Request) (*quotaChangeRequest, int64, *domain.APIError) {
	var req quotaChangeRequest
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		return nil, 0, apiErr
	}
	seen := map[string]struct{}{}
	clean := make([]string, 0, len(req.UserIDs))
	for _, id := range req.UserIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请至少选择一个用户", false)
		apiErr.FieldErrors = map[string]string{"user_ids": "不能为空"}
		return nil, 0, apiErr
	}
	req.UserIDs = clean
	newQuota, err := parseByteInput(req.NewQuotaLimitBytes)
	if err != nil {
		if apiErr, ok := err.(*domain.APIError); ok {
			return nil, 0, apiErr
		}
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "配额字节数必须是十进制整数字符串", false)
		apiErr.FieldErrors = map[string]string{"new_quota_limit_bytes": "必须是十进制整数字符串"}
		return nil, 0, apiErr
	}
	if newQuota < 0 {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "配额不能为负数", false)
		apiErr.FieldErrors = map[string]string{"new_quota_limit_bytes": "不能为负数"}
		return nil, 0, apiErr
	}
	return &req, newQuota, nil
}

type quotaPreviewItem struct {
	UserID             string `json:"user_id"`
	Email              string `json:"email"`
	Name               string `json:"name"`
	OldQuotaLimitBytes string `json:"old_quota_limit_bytes"`
	NewQuotaLimitBytes string `json:"new_quota_limit_bytes"`
	UsedBytes          string `json:"used_bytes"`
}

func (s *Service) computeQuotaItems(ctx context.Context, userIDs []string, newQuota int64) ([]quotaPreviewItem, *domain.APIError) {
	items := make([]quotaPreviewItem, 0, len(userIDs))
	for _, uid := range userIDs {
		var id, email, name string
		var oldLimit, used int64
		err := s.db.QueryRow(ctx, `SELECT id, email, name, quota_limit_bytes, quota_used_bytes FROM users WHERE id = ?`, uid).
			Scan(&id, &email, &name, &oldLimit, &used)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取用户配额失败", true)
		}
		items = append(items, quotaPreviewItem{
			UserID:             id,
			Email:              email,
			Name:               name,
			OldQuotaLimitBytes: domain.FormatBytesString(oldLimit),
			NewQuotaLimitBytes: domain.FormatBytesString(newQuota),
			UsedBytes:          domain.FormatBytesString(used),
		})
	}
	return items, nil
}

func (s *Service) handleQuotaPreview(w http.ResponseWriter, r *http.Request) {
	req, newQuota, apiErr := parseQuotaRequest(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	items, apiErr := s.computeQuotaItems(r.Context(), req.UserIDs, newQuota)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if err := s.mutate(r, "quota.preview", "users", "", func(tx *db.Tx) error { return nil }); err != nil {
		writeError(w, r, err)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		ImpactedCount int                `json:"impacted_count"`
		Items         []quotaPreviewItem `json:"items"`
	}{ImpactedCount: len(items), Items: items})
}

func (s *Service) handleQuotaApply(w http.ResponseWriter, r *http.Request) {
	req, newQuota, apiErr := parseQuotaRequest(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	nowStr := domain.NowUTC()
	items := make([]quotaPreviewItem, 0, len(req.UserIDs))
	updated := 0
	err := s.mutate(r, "quota.apply", "users", strings.Join(req.UserIDs, ","), func(tx *db.Tx) error {
		for _, uid := range req.UserIDs {
			var id, email, name string
			var oldLimit, used int64
			err := tx.QueryRow(r.Context(), `SELECT id, email, name, quota_limit_bytes, quota_used_bytes FROM users WHERE id = ?`, uid).
				Scan(&id, &email, &name, &oldLimit, &used)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
			res, err := tx.Exec(r.Context(), `UPDATE users SET quota_limit_bytes = ?, updated_at = ? WHERE id = ?`, newQuota, nowStr, id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				updated++
			}
			items = append(items, quotaPreviewItem{
				UserID:             id,
				Email:              email,
				Name:               name,
				OldQuotaLimitBytes: domain.FormatBytesString(oldLimit),
				NewQuotaLimitBytes: domain.FormatBytesString(newQuota),
				UsedBytes:          domain.FormatBytesString(used),
			})
		}
		return nil
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		Updated       int                `json:"updated"`
		ImpactedCount int                `json:"impacted_count"`
		Items         []quotaPreviewItem `json:"items"`
	}{Updated: updated, ImpactedCount: len(items), Items: items})
}

func parseSince(raw string, now time.Time) (time.Time, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		t := now.Add(-time.Hour)
		return t, t.Format(time.RFC3339Nano), true
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, t.Format(time.RFC3339Nano), true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, t.Format(time.RFC3339Nano), true
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		t := now.Add(-d)
		return t, t.Format(time.RFC3339Nano), true
	}
	return time.Time{}, "", false
}

func (s *Service) handleAuditLogs(w http.ResponseWriter, r *http.Request) {
	principal := domain.PrincipalFromContext(r.Context())
	if principal == nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "请先登录", false))
		return
	}
	qp := r.URL.Query()
	sinceRaw := qp.Get("since")
	now := time.Now().UTC()
	since, sinceNorm, ok := parseSince(sinceRaw, now)
	if !ok {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "since 时间格式无效", false)
		apiErr.FieldErrors = map[string]string{"since": "必须是 RFC 3339 时间或时长（如 1h）"}
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	serviceFilter := strings.TrimSpace(qp.Get("service"))
	storageBackend := strings.TrimSpace(qp.Get("storage_backend"))
	level := strings.TrimSpace(qp.Get("level"))
	requestID := strings.TrimSpace(qp.Get("request_id"))
	limit := 50
	if raw := strings.TrimSpace(qp.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "limit 参数无效", false))
			return
		}
		limit = n
	}
	if limit > 100 {
		limit = 100
	}
	// Bind the cursor to the raw since parameter: default/relative windows would
	// otherwise produce a different absolute timestamp on every page request.
	scopeHash := httpwrap.HashScope("audit", strings.TrimSpace(sinceRaw), serviceFilter, storageBackend, level, requestID)
	var secret []byte
	if s.cfg != nil {
		secret = s.cfg.CursorSecret
	}
	pos, apiErr := httpwrap.DecodePosition(secret, qp.Get("cursor"), principal.UserID, scopeHash)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	where := []string{"archive_id IS NULL"}
	args := []any{}
	if serviceFilter != "" {
		where = append(where, "service = ?")
		args = append(args, serviceFilter)
	}
	if storageBackend != "" {
		where = append(where, "storage_backend = ?")
		args = append(args, storageBackend)
	}
	if level != "" {
		where = append(where, "level = ?")
		args = append(args, level)
	}
	if requestID != "" {
		where = append(where, "request_id = ?")
		args = append(args, requestID)
	}
	// Reading this endpoint adds an audit event. Resume below the last row
	// rather than shifting the next page whenever new events arrive.
	if pos.BeforeID != "" {
		where = append(where, "(occurred_at, id) < (?, ?)")
		args = append(args, pos.BeforeTime, pos.BeforeID)
	}
	// Widen SQL lower bound then filter exact timestamp in Go (RFC3339Nano lexical variance).
	where = append(where, "occurred_at >= ?")
	args = append(args, since.Add(-2*time.Second).Format(time.RFC3339Nano))
	query := `SELECT id, occurred_at, level, service, storage_backend, action, actor_id, actor_role, target_type, target_id, request_id, trace_id, error_code, duration_ms, details_json FROM audit_logs WHERE ` + strings.Join(where, " AND ") + ` ORDER BY occurred_at DESC, id DESC LIMIT ? OFFSET ?`
	args = append(args, limit+1, pos.Offset)
	rows, err := s.db.Query(r.Context(), query, args...)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取审计日志失败", true))
		return
	}
	defer rows.Close()
	items := make([]domain.AuditEventDTO, 0, limit+1)
	for rows.Next() {
		var ev domain.AuditEventDTO
		var detailsJSON string
		if err := rows.Scan(&ev.ID, &ev.OccurredAt, &ev.Level, &ev.Service, &ev.StorageBackend, &ev.Action, &ev.ActorID, &ev.ActorRole,
			&ev.TargetType, &ev.TargetID, &ev.RequestID, &ev.TraceID, &ev.ErrorCode, &ev.DurationMs, &detailsJSON); err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取审计日志失败", true))
			return
		}
		ev.Details = map[string]any{}
		if strings.TrimSpace(detailsJSON) != "" {
			_ = json.Unmarshal([]byte(detailsJSON), &ev.Details)
			ev.Details = db.RedactDetails(ev.Details)
		}
		occ, ok := parseTimeValue(ev.OccurredAt)
		if !ok || occ.Before(since) {
			continue
		}
		items = append(items, ev)
	}
	if err := rows.Err(); err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取审计日志失败", true))
		return
	}

	page := domain.PageMeta{HasMore: len(items) > limit}
	if page.HasMore {
		items = items[:limit]
		last := items[limit-1]
		cursor := httpwrap.EncodePosition(secret, httpwrap.CursorPayload{
			UserID: principal.UserID, ScopeHash: scopeHash,
			BeforeTime: last.OccurredAt, BeforeID: last.ID,
		})
		page.NextCursor = &cursor
	}

	// P19: audit log access itself is audited.
	s.db.RecordAudit(r.Context(), domain.AuditEventDTO{
		Level:      "info",
		Service:    "admin",
		Action:     "audit.read",
		ActorID:    principal.UserID,
		ActorRole:  principal.Role,
		TargetType: "audit_logs",
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		Details: map[string]any{
			"since":           sinceNorm,
			"service":         serviceFilter,
			"storage_backend": storageBackend,
			"level":           level,
			"request_id":      requestID,
			"returned":        len(items),
		},
	})
	httpwrap.WriteList(w, r, http.StatusOK, items, page)
}

func parseTimeValue(s string) (time.Time, bool) {
	if strings.TrimSpace(s) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func (s *Service) handleMetrics(w http.ResponseWriter, r *http.Request) {
	var p95 float64
	var errRate float64
	var total int64
	if s.metrics != nil {
		p95, errRate, total, _ = s.metrics.Snapshot()
	}
	var oldestWait *float64
	var createdAt string
	err := s.db.QueryRow(r.Context(), `SELECT created_at FROM jobs WHERE status = 'queued' ORDER BY created_at ASC LIMIT 1`).Scan(&createdAt)
	if err == nil {
		if t, ok := parseTimeValue(createdAt); ok {
			v := time.Since(t).Seconds()
			if v < 0 {
				v = 0
			}
			oldestWait = &v
		}
	}
	policies := make([]domain.StoragePolicyInfo, 0)
	if s.storageReg != nil {
		if list, apiErr := s.storageReg.ListPolicies(r.Context()); apiErr == nil && list != nil {
			policies = list
		}
	}
	var freeBytes *string
	dataDir := "."
	if s.cfg != nil && strings.TrimSpace(s.cfg.DataDir) != "" {
		dataDir = s.cfg.DataDir
	}
	if n, err := freeDiskBytes(dataDir); err == nil {
		v := domain.FormatBytesString(n)
		freeBytes = &v
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		LatencyP95Ms        float64                    `json:"latency_p95_ms"`
		ErrorRate           float64                    `json:"error_rate"`
		TotalRequests       int64                      `json:"total_requests"`
		OldestQueuedWaitSec *float64                   `json:"oldest_queued_wait_seconds"`
		Policies            []domain.StoragePolicyInfo `json:"policies"`
		FreeDiskBytes       *string                    `json:"free_disk_bytes"`
		UpdatedAt           string                     `json:"updated_at"`
	}{
		LatencyP95Ms:        p95,
		ErrorRate:           errRate,
		TotalRequests:       total,
		OldestQueuedWaitSec: oldestWait,
		Policies:            policies,
		FreeDiskBytes:       freeBytes,
		UpdatedAt:           domain.NowUTC(),
	})
}

func findExistingPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		path = "."
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	cur := abs
	for {
		info, err := os.Stat(cur)
		if err == nil {
			if info.IsDir() {
				return cur, nil
			}
			return filepath.Dir(cur), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur, nil
		}
		cur = parent
	}
}
