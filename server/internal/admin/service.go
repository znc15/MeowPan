package admin

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// Service implements admin user, group, quota, audit log, and metrics APIs.
type Service struct {
	db         *db.DB
	cfg        *config.Config
	authSvc    domain.AuthService
	storageReg domain.StorageRegistry
	metrics    *httpwrap.Metrics
}

// NewService constructs an admin service.
func NewService(database *db.DB, cfg *config.Config, authSvc domain.AuthService, storageReg domain.StorageRegistry, metrics *httpwrap.Metrics) *Service {
	return &Service{
		db:         database,
		cfg:        cfg,
		authSvc:    authSvc,
		storageReg: storageReg,
		metrics:    metrics,
	}
}

// RegisterRoutes registers admin endpoints with role separation and CSRF on mutations.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	adminOnly := func(h http.HandlerFunc) http.Handler {
		if s.authSvc == nil {
			return h
		}
		return s.authSvc.RequireAuth(s.authSvc.RequireRole(domain.RoleAdmin)(h))
	}
	adminCSRF := func(h http.HandlerFunc) http.Handler {
		if s.authSvc == nil {
			return h
		}
		return s.authSvc.RequireAuth(s.authSvc.RequireRole(domain.RoleAdmin)(s.authSvc.RequireCSRF(h)))
	}
	readOps := func(h http.HandlerFunc) http.Handler {
		if s.authSvc == nil {
			return h
		}
		return s.authSvc.RequireAuth(s.authSvc.RequireRole(domain.RoleAdmin, domain.RoleOperator)(h))
	}
	mux.Handle("GET /api/v1/admin/users", adminOnly(s.handleListUsers))
	mux.Handle("PATCH /api/v1/admin/users/{id}", adminCSRF(s.handlePatchUser))
	mux.Handle("POST /api/v1/admin/users/quota-preview", adminCSRF(s.handleQuotaPreview))
	mux.Handle("POST /api/v1/admin/users/quota-apply", adminCSRF(s.handleQuotaApply))
	mux.Handle("GET /api/v1/admin/groups", adminOnly(s.handleListGroups))
	mux.Handle("GET /api/v1/admin/audit-logs", readOps(s.handleAuditLogs))
	mux.Handle("GET /api/v1/admin/metrics", readOps(s.handleMetrics))
	mux.Handle("POST /api/v1/admin/policies", adminCSRF(s.handleCreatePolicy))
	mux.Handle("PATCH /api/v1/admin/policies/{id}", adminCSRF(s.handlePatchPolicy))
	mux.Handle("DELETE /api/v1/admin/policies/{id}", adminCSRF(s.handleDeletePolicy))
}

const userSelectColumns = `u.id, u.email, u.name, u.bio, u.avatar_text, u.avatar_bg, u.group_id, COALESCE(g.name, ''),
	u.role, u.status, u.two_fa_enabled, u.quota_limit_bytes, u.quota_used_bytes, u.quota_reserved_bytes,
	u.preferences_json, u.last_ip, u.created_at, u.updated_at`

func scanUser(scanner interface{ Scan(dest ...any) error }) (*domain.User, error) {
	var u domain.User
	var groupName, prefsJSON string
	var twoFA int
	var quotaLimit, quotaUsed, quotaReserved int64
	err := scanner.Scan(
		&u.ID, &u.Email, &u.Name, &u.Bio, &u.AvatarText, &u.AvatarBg, &u.GroupID, &groupName,
		&u.Role, &u.Status, &twoFA, &quotaLimit, &quotaUsed, &quotaReserved,
		&prefsJSON, &u.LastIP, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	u.GroupName = groupName
	u.TwoFAEnabled = twoFA != 0
	u.QuotaLimitBytes = domain.FormatBytesString(quotaLimit)
	u.QuotaUsedBytes = domain.FormatBytesString(quotaUsed)
	u.QuotaReservedBytes = domain.FormatBytesString(quotaReserved)
	u.Preferences = map[string]any{}
	if strings.TrimSpace(prefsJSON) != "" {
		_ = json.Unmarshal([]byte(prefsJSON), &u.Preferences)
	}
	return &u, nil
}

func (s *Service) loadUserDTO(ctx context.Context, id string) (*domain.User, error) {
	row := s.db.QueryRow(ctx, `
		SELECT `+userSelectColumns+`
		FROM users u LEFT JOIN groups g ON g.id = u.group_id
		WHERE u.id = ?
	`, id)
	return scanUser(row)
}

func (s *Service) handleListUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT `+userSelectColumns+`
		FROM users u LEFT JOIN groups g ON g.id = u.group_id
		ORDER BY u.created_at ASC, u.id ASC
	`)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取用户列表失败", true))
		return
	}
	defer rows.Close()
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	roleFilter := strings.TrimSpace(r.URL.Query().Get("role"))
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	groupFilter := strings.TrimSpace(r.URL.Query().Get("group_id"))
	out := make([]domain.User, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取用户列表失败", true))
			return
		}
		if q != "" && !strings.Contains(strings.ToLower(u.Email), q) && !strings.Contains(strings.ToLower(u.Name), q) {
			continue
		}
		if roleFilter != "" && u.Role != roleFilter {
			continue
		}
		if statusFilter != "" && u.Status != statusFilter {
			continue
		}
		if groupFilter != "" && u.GroupID != groupFilter {
			continue
		}
		out = append(out, *u)
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, out)
}

func (s *Service) handlePatchUser(w http.ResponseWriter, r *http.Request) {
	principal := domain.PrincipalFromContext(r.Context())
	targetID := r.PathValue("id")
	if targetID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少用户 ID", false))
		return
	}
	var req struct {
		Role    *string `json:"role"`
		Status  *string `json:"status"`
		GroupID *string `json:"group_id"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if req.Role == nil && req.Status == nil && req.GroupID == nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "未提供可更新字段", false))
		return
	}
	target, err := s.loadUserDTO(r.Context(), targetID)
	if err == sql.ErrNoRows {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "用户不存在", false))
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取用户失败", true))
		return
	}
	updates := []string{}
	args := []any{}
	changed := map[string]any{}
	newRole := target.Role
	newStatus := target.Status
	if req.Role != nil {
		role := strings.TrimSpace(*req.Role)
		if role != domain.RoleUser && role != domain.RoleOperator && role != domain.RoleAdmin {
			apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "无效的角色", false)
			apiErr.FieldErrors = map[string]string{"role": "角色必须是 user、operator 或 admin"}
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		newRole = role
		updates = append(updates, "role = ?")
		args = append(args, role)
		changed["role"] = map[string]any{"old": target.Role, "new": role}
	}
	if req.Status != nil {
		status := strings.TrimSpace(*req.Status)
		if status != "active" && status != "disabled" {
			apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "无效的账户状态", false)
			apiErr.FieldErrors = map[string]string{"status": "状态必须是 active 或 disabled"}
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		newStatus = status
		updates = append(updates, "status = ?")
		args = append(args, status)
		changed["status"] = map[string]any{"old": target.Status, "new": status}
	}
	if req.GroupID != nil {
		groupID := strings.TrimSpace(*req.GroupID)
		var exists int
		err := s.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM groups WHERE id = ?`, groupID).Scan(&exists)
		if err != nil || exists == 0 {
			apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "用户组不存在", false)
			apiErr.FieldErrors = map[string]string{"group_id": "用户组不存在"}
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		updates = append(updates, "group_id = ?")
		args = append(args, groupID)
		changed["group_id"] = map[string]any{"old": target.GroupID, "new": groupID}
	}
	if principal != nil && target.ID == principal.UserID {
		if newStatus != "active" {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "不能禁用当前登录的管理员账户", false))
			return
		}
		if newRole != domain.RoleAdmin {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "不能降级当前登录的管理员账户", false))
			return
		}
	}
	nowStr := domain.NowUTC()
	updates = append(updates, "updated_at = ?")
	args = append(args, nowStr, target.ID)
	disabling := req.Status != nil && newStatus == "disabled"
	var errLastActiveAdmin = errors.New("last active admin")
	err = s.db.WithTx(r.Context(), func(tx *db.Tx) error {
		var currentRole, currentStatus string
		if err := tx.QueryRow(r.Context(), `SELECT role, status FROM users WHERE id = ?`, target.ID).Scan(&currentRole, &currentStatus); err != nil {
			return err
		}
		desiredRole := currentRole
		if req.Role != nil {
			desiredRole = newRole
		}
		desiredStatus := currentStatus
		if req.Status != nil {
			desiredStatus = newStatus
		}
		// Last-active-admin guard and the UPDATE share one transaction so two
		// concurrent demotions/disables cannot both observe another admin.
		if currentRole == domain.RoleAdmin && currentStatus == "active" && (desiredRole != domain.RoleAdmin || desiredStatus != "active") {
			var otherAdmins int
			if err := tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM users WHERE role = 'admin' AND status = 'active' AND id <> ?`, target.ID).Scan(&otherAdmins); err != nil {
				return err
			}
			if otherAdmins == 0 {
				return errLastActiveAdmin
			}
		}
		if _, err := tx.Exec(r.Context(), `UPDATE users SET `+strings.Join(updates, ", ")+` WHERE id = ?`, args...); err != nil {
			return err
		}
		if disabling {
			if _, err := tx.Exec(r.Context(), `
				UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL
			`, nowStr, target.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errLastActiveAdmin) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "至少需要保留一个可用的管理员账户", false))
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "用户不存在", false))
			return
		}
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "更新用户失败", true))
		return
	}
	actorID, actorRole := "", ""
	if principal != nil {
		actorID = principal.UserID
		actorRole = principal.Role
	}
	details := map[string]any{"changed": changed, "sessions_revoked": disabling}
	s.db.RecordAudit(r.Context(), domain.AuditEventDTO{
		Level:      "info",
		Service:    "admin",
		Action:     "admin.user.update",
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: "user",
		TargetID:   target.ID,
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		Details:    details,
	})
	updated, err := s.loadUserDTO(r.Context(), target.ID)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取更新后的用户失败", true))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, updated)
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
	principal := domain.PrincipalFromContext(r.Context())
	nowStr := domain.NowUTC()
	items := make([]quotaPreviewItem, 0, len(req.UserIDs))
	updated := 0
	err := s.db.WithTx(r.Context(), func(tx *db.Tx) error {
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
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "批量调整配额失败", true))
		return
	}
	actorID, actorRole := "", ""
	if principal != nil {
		actorID = principal.UserID
		actorRole = principal.Role
	}
	s.db.RecordAudit(r.Context(), domain.AuditEventDTO{
		Level:      "info",
		Service:    "admin",
		Action:     "admin.quota.apply",
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: "users",
		TargetID:   strings.Join(req.UserIDs, ","),
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		Details: map[string]any{
			"user_ids":              req.UserIDs,
			"impacted_count":        len(items),
			"updated":               updated,
			"new_quota_limit_bytes": domain.FormatBytesString(newQuota),
		},
	})
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		Updated       int                `json:"updated"`
		ImpactedCount int                `json:"impacted_count"`
		Items         []quotaPreviewItem `json:"items"`
	}{Updated: updated, ImpactedCount: len(items), Items: items})
}

func (s *Service) handleListGroups(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT g.id, g.name, g.default_policy_id, g.quota_limit_bytes, g.max_file_size_bytes,
		       g.trash_retention_days, g.share_enabled, g.created_at,
		       (SELECT COUNT(*) FROM users u WHERE u.group_id = g.id)
		FROM groups g ORDER BY g.id ASC
	`)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取用户组失败", true))
		return
	}
	defer rows.Close()
	type groupDTO struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		DefaultPolicyID    string `json:"default_policy_id"`
		QuotaLimitBytes    string `json:"quota_limit_bytes"`
		MaxFileSizeBytes   string `json:"max_file_size_bytes"`
		TrashRetentionDays int    `json:"trash_retention_days"`
		ShareEnabled       bool   `json:"share_enabled"`
		MemberCount        int    `json:"member_count"`
		CreatedAt          string `json:"created_at"`
	}
	out := make([]groupDTO, 0)
	for rows.Next() {
		var g groupDTO
		var quota, maxFile int64
		var shareEnabled int
		if err := rows.Scan(&g.ID, &g.Name, &g.DefaultPolicyID, &quota, &maxFile, &g.TrashRetentionDays, &shareEnabled, &g.CreatedAt, &g.MemberCount); err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取用户组失败", true))
			return
		}
		g.QuotaLimitBytes = domain.FormatBytesString(quota)
		g.MaxFileSizeBytes = domain.FormatBytesString(maxFile)
		g.ShareEnabled = shareEnabled != 0
		out = append(out, g)
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, out)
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
	offset, apiErr := httpwrap.DecodeCursor(secret, qp.Get("cursor"), principal.UserID, scopeHash)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	where := []string{}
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
	// Widen SQL lower bound then filter exact timestamp in Go (RFC3339Nano lexical variance).
	where = append(where, "occurred_at >= ?")
	args = append(args, since.Add(-2*time.Second).Format(time.RFC3339Nano))
	query := `SELECT id, occurred_at, level, service, storage_backend, action, actor_id, actor_role, target_type, target_id, request_id, trace_id, error_code, duration_ms, details_json FROM audit_logs WHERE ` + strings.Join(where, " AND ") + ` ORDER BY occurred_at DESC, id DESC LIMIT 5000`
	rows, err := s.db.Query(r.Context(), query, args...)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取审计日志失败", true))
		return
	}
	defer rows.Close()
	filtered := make([]domain.AuditEventDTO, 0)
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
		}
		occ, ok := parseTimeValue(ev.OccurredAt)
		if !ok || occ.Before(since) {
			continue
		}
		filtered = append(filtered, ev)
	}
	if err := rows.Err(); err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取审计日志失败", true))
		return
	}

	items := make([]domain.AuditEventDTO, 0)
	hasMore := false
	nextOffset := 0
	if offset < len(filtered) {
		end := offset + limit
		if end > len(filtered) {
			end = len(filtered)
		}
		items = filtered[offset:end]
		if end < len(filtered) {
			hasMore = true
			nextOffset = end
		}
	}
	page := domain.PageMeta{HasMore: hasMore}
	if hasMore {
		cursor := httpwrap.EncodeCursor(secret, principal.UserID, scopeHash, nextOffset)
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
