package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// ---------- fakes ----------

type fakeAuth struct {
	denyRecentAuth bool
}

func principalFromRequest(r *http.Request) *domain.Principal {
	if p := domain.PrincipalFromContext(r.Context()); p != nil {
		return p
	}
	uid := strings.TrimSpace(r.Header.Get("X-Test-User"))
	if uid == "" {
		return nil
	}
	role := strings.TrimSpace(r.Header.Get("X-Test-Role"))
	if role == "" {
		role = domain.RoleUser
	}
	return &domain.Principal{
		UserID: uid, Email: uid + "@example.com", Role: role,
		SessionID: "sess-" + uid, CSRFToken: "csrf-" + uid,
	}
}

func (f *fakeAuth) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := principalFromRequest(r)
		if p == nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "unauthenticated", false))
			return
		}
		next.ServeHTTP(w, r.WithContext(domain.ContextWithPrincipal(r.Context(), p)))
	})
}
func (f *fakeAuth) OptionalAuth(next http.Handler) http.Handler { return next }
func (f *fakeAuth) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := principalFromRequest(r)
			if p == nil {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "unauthenticated", false))
				return
			}
			for _, role := range roles {
				if p.Role == role {
					next.ServeHTTP(w, r.WithContext(domain.ContextWithPrincipal(r.Context(), p)))
					return
				}
			}
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "forbidden", false))
		})
	}
}
func (f *fakeAuth) RequireCSRF(next http.Handler) http.Handler             { return next }
func (f *fakeAuth) VerifyRecentAuth(*domain.Principal, time.Duration) bool { return !f.denyRecentAuth }
func (f *fakeAuth) CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error) {
	return "sess-" + userID, "csrf", nil
}
func (f *fakeAuth) GetUserByID(ctx context.Context, userID string) (*domain.User, *domain.APIError) {
	return &domain.User{ID: userID}, nil
}
func (f *fakeAuth) ReserveQuota(ctx context.Context, userID, operationID string, bytes int64) *domain.APIError {
	return nil
}
func (f *fakeAuth) CommitQuota(ctx context.Context, userID, operationID string, actualBytes int64) *domain.APIError {
	return nil
}
func (f *fakeAuth) ReleaseQuota(ctx context.Context, userID, operationID string) *domain.APIError {
	return nil
}
func (f *fakeAuth) AdjustUsedQuota(ctx context.Context, userID string, deltaBytes int64) *domain.APIError {
	return nil
}

type fakeRegistry struct {
	policies []domain.StoragePolicyInfo
}

func (r *fakeRegistry) DriverForPolicy(ctx context.Context, policyID string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	return nil, nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "no driver", true)
}
func (r *fakeRegistry) ListPolicies(ctx context.Context) ([]domain.StoragePolicyInfo, *domain.APIError) {
	return r.policies, nil
}
func (r *fakeRegistry) ProbePolicy(ctx context.Context, policyID string) (*domain.ProbeResult, *domain.APIError) {
	return &domain.ProbeResult{PolicyID: policyID, Healthy: true, CheckedAt: domain.NowUTC()}, nil
}

// ---------- environment ----------

type adminEnv struct {
	t        *testing.T
	db       *db.DB
	cfg      *config.Config
	auth     *fakeAuth
	svc      *Service
	mux      *http.ServeMux
	metrics  *httpwrap.Metrics
	registry *fakeRegistry
}

func newAdminEnv(t *testing.T) *adminEnv {
	t.Helper()
	key := bytes.Repeat([]byte{7}, 32)
	cfg := &config.Config{
		BaseURL:               "http://127.0.0.1:9999",
		DataDir:               t.TempDir(),
		MasterKeys:            map[string][]byte{"v1": key},
		ActiveKeyVer:          "v1",
		CursorSecret:          []byte("admin-test-cursor-secret"),
		MaxUploadBytes:        5 << 30,
		TrashRetentionDays:    30,
		AdminEmail:            "admin@test.local",
		AdminPassword:         "Admin#12345",
		AdminPasswordExplicit: true,
	}
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	ctx := context.Background()
	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	metrics := httpwrap.NewMetrics()
	registry := &fakeRegistry{policies: []domain.StoragePolicyInfo{
		{ID: "pol-local", Name: "本地 SSD", Driver: "local", Enabled: true, IsDefault: true},
		{ID: "pol-s3", Name: "S3 兼容存储", Driver: "s3", Enabled: false},
	}}
	auth := &fakeAuth{}
	svc := NewService(database, cfg, auth, registry, metrics)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	return &adminEnv{t: t, db: database, cfg: cfg, auth: auth, svc: svc, mux: mux, metrics: metrics, registry: registry}
}

func (e *adminEnv) do(method, target string, body []byte, userID, role string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if userID != "" {
		req.Header.Set("X-Test-User", userID)
	}
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func decodeData(t *testing.T, rec *httptest.ResponseRecorder, out any) {
	t.Helper()
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v body=%s", err, rec.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			t.Fatalf("decode data: %v body=%s", err, rec.Body.String())
		}
	}
}

func decodeErr(t *testing.T, rec *httptest.ResponseRecorder) domain.APIError {
	t.Helper()
	var env struct {
		Error domain.APIError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error: %v body=%s", err, rec.Body.String())
	}
	return env.Error
}

func (e *adminEnv) insertUser(id, email, name, groupID, role, status string, quota, used int64) {
	e.t.Helper()
	now := domain.NowUTC()
	_, err := e.db.Exec(context.Background(), `
		INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, two_fa_enabled, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, last_ip, created_at, updated_at)
		VALUES (?, ?, ?, '', 'U', '#0B57D0', '', ?, ?, ?, 0, ?, ?, 0, '{}', '', ?, ?)
	`, id, email, name, groupID, role, status, quota, used, now, now)
	if err != nil {
		e.t.Fatalf("insert user: %v", err)
	}
}

func (e *adminEnv) insertSession(id, userID string, revoked bool) {
	e.t.Helper()
	now := domain.NowUTC()
	var revokedAt any
	if revoked {
		revokedAt = now
	}
	_, err := e.db.Exec(context.Background(), `
		INSERT INTO sessions (id, user_id, token_hash, csrf_token, device, ip_masked, remember_me, last_auth_at, last_seen_at, idle_expires_at, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, 'csrf', 'dev', '1.2.3.0', 0, ?, ?, ?, ?, ?, ?)
	`, id, userID, "hash-"+id, now, now, now, now, revokedAt, now)
	if err != nil {
		e.t.Fatalf("insert session: %v", err)
	}
}

// ---------- tests ----------

func TestAdminUsersListAndPatchDisableRevokesSessions(t *testing.T) {
	env := newAdminEnv(t)
	env.insertUser("usr-target", "target@example.com", "Target", "grp-user", domain.RoleUser, "active", 1000, 10)
	env.insertSession("sess-t1", "usr-target", false)
	env.insertSession("sess-t2", "usr-target", false)
	env.insertSession("sess-t0", "usr-target", true)
	env.insertSession("sess-admin", "usr-admin", false)

	// Admin lists users.
	rec := env.do(http.MethodGet, "/api/v1/admin/users", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin list users: %d %s", rec.Code, rec.Body.String())
	}
	var userPage page[domain.User]
	decodeData(t, rec, &userPage)
	users := userPage.Items
	foundTarget := false
	for _, u := range users {
		if u.ID == "usr-target" {
			foundTarget = true
			if u.Email != "target@example.com" || u.QuotaLimitBytes != "1000" {
				t.Fatalf("unexpected user fields: %+v", u)
			}
		}
	}
	if !foundTarget {
		t.Fatalf("usr-target missing from admin list")
	}
	body := rec.Body.String()
	if strings.Contains(strings.ToLower(body), "password") || strings.Contains(body, "$argon2id") {
		t.Fatalf("users list leaked password material: %s", body)
	}

	// Role separation: operator/user cannot list or mutate users.
	if rec := env.do(http.MethodGet, "/api/v1/admin/users", nil, "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator list users expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodGet, "/api/v1/admin/users", nil, "usr-target", domain.RoleUser); rec.Code != http.StatusForbidden {
		t.Fatalf("user list users expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodPatch, "/api/v1/admin/users/usr-target", []byte(`{"role":"admin"}`), "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator patch user expected 403 got %d", rec.Code)
	}

	// Admin patches user: role/status/group -> disabling revokes all active sessions and audits.
	rec = env.do(http.MethodPatch, "/api/v1/admin/users/usr-target",
		[]byte(`{"role":"operator","status":"disabled","group_id":"grp-admin"}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch user: %d %s", rec.Code, rec.Body.String())
	}
	var updated domain.User
	decodeData(t, rec, &updated)
	if updated.Role != domain.RoleOperator || updated.Status != "disabled" || updated.GroupID != "grp-admin" {
		t.Fatalf("unexpected updated user: %+v", updated)
	}
	var activeSessions, revokedSessions int
	_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM sessions WHERE user_id = 'usr-target' AND revoked_at IS NULL`).Scan(&activeSessions)
	_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM sessions WHERE user_id = 'usr-target' AND revoked_at IS NOT NULL`).Scan(&revokedSessions)
	if activeSessions != 0 || revokedSessions != 3 {
		t.Fatalf("expected all target sessions revoked: active=%d revoked=%d", activeSessions, revokedSessions)
	}
	// Admin's own session untouched.
	var adminActive int
	_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM sessions WHERE id = 'sess-admin' AND revoked_at IS NULL`).Scan(&adminActive)
	if adminActive != 1 {
		t.Fatalf("admin session should remain active, got %d", adminActive)
	}
	var auditCount int
	_ = env.db.QueryRow(context.Background(), `
		SELECT COUNT(*) FROM audit_logs WHERE action = 'admin.user.update' AND target_id = 'usr-target' AND actor_id = 'usr-admin'
	`).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("expected audit log for user patch, got %d", auditCount)
	}

	// Not found -> 404.
	if rec := env.do(http.MethodPatch, "/api/v1/admin/users/usr-missing", []byte(`{"role":"user"}`), "usr-admin", domain.RoleAdmin); rec.Code != http.StatusNotFound {
		t.Fatalf("patch missing user expected 404 got %d", rec.Code)
	}
	// Invalid role -> 400.
	env.insertUser("usr-ok", "ok@example.com", "OK", "grp-user", domain.RoleUser, "active", 100, 0)
	if rec := env.do(http.MethodPatch, "/api/v1/admin/users/usr-ok", []byte(`{"role":"superadmin"}`), "usr-admin", domain.RoleAdmin); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid role expected 400 got %d", rec.Code)
	}
	// Self-disable / self-demote rejected.
	if rec := env.do(http.MethodPatch, "/api/v1/admin/users/usr-admin", []byte(`{"status":"disabled"}`), "usr-admin", domain.RoleAdmin); rec.Code != http.StatusBadRequest {
		t.Fatalf("self-disable expected 400 got %d", rec.Code)
	}
	if rec := env.do(http.MethodPatch, "/api/v1/admin/users/usr-admin", []byte(`{"role":"user"}`), "usr-admin", domain.RoleAdmin); rec.Code != http.StatusBadRequest {
		t.Fatalf("self-demote expected 400 got %d", rec.Code)
	}
}

func TestAdminQuotaPreviewAndApply(t *testing.T) {
	env := newAdminEnv(t)
	env.insertUser("usr-q1", "q1@example.com", "Q One", "grp-user", domain.RoleUser, "active", 100, 30)
	env.insertUser("usr-q2", "q2@example.com", "Q Two", "grp-user", domain.RoleUser, "active", 200, 50)

	previewBody := []byte(`{"user_ids":["usr-q1","usr-q2","usr-q1","usr-missing"],"new_quota_limit_bytes":"123456789"}`)
	rec := env.do(http.MethodPost, "/api/v1/admin/users/quota-preview", previewBody, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("quota preview: %d %s", rec.Code, rec.Body.String())
	}
	var preview struct {
		ImpactedCount int                `json:"impacted_count"`
		Items         []quotaPreviewItem `json:"items"`
	}
	decodeData(t, rec, &preview)
	if preview.ImpactedCount != 2 || len(preview.Items) != 2 {
		t.Fatalf("unexpected preview counts: %+v", preview)
	}
	byID := map[string]quotaPreviewItem{}
	for _, item := range preview.Items {
		byID[item.UserID] = item
	}
	q1 := byID["usr-q1"]
	if q1.Email != "q1@example.com" || q1.Name != "Q One" || q1.OldQuotaLimitBytes != "100" || q1.NewQuotaLimitBytes != "123456789" || q1.UsedBytes != "30" {
		t.Fatalf("unexpected q1 preview item: %+v", q1)
	}
	if byID["usr-q2"].OldQuotaLimitBytes != "200" || byID["usr-q2"].UsedBytes != "50" {
		t.Fatalf("unexpected q2 preview item: %+v", byID["usr-q2"])
	}
	// Preview must not mutate DB.
	var currentQuota int64
	_ = env.db.QueryRow(context.Background(), `SELECT quota_limit_bytes FROM users WHERE id = 'usr-q1'`).Scan(&currentQuota)
	if currentQuota != 100 {
		t.Fatalf("preview mutated quota: %d", currentQuota)
	}

	// Numeric JSON input also accepted.
	rec = env.do(http.MethodPost, "/api/v1/admin/users/quota-preview", []byte(`{"user_ids":["usr-q1"],"new_quota_limit_bytes":987654321}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("numeric quota preview: %d %s", rec.Code, rec.Body.String())
	}
	// Validation errors.
	for _, bad := range []string{
		`{"user_ids":[],"new_quota_limit_bytes":"100"}`,
		`{"user_ids":["usr-q1"],"new_quota_limit_bytes":"-5"}`,
		`{"user_ids":["usr-q1"],"new_quota_limit_bytes":"abc"}`,
	} {
		if rec := env.do(http.MethodPost, "/api/v1/admin/users/quota-preview", []byte(bad), "usr-admin", domain.RoleAdmin); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad preview %s expected 400 got %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	// Operator is forbidden from preview/apply.
	if rec := env.do(http.MethodPost, "/api/v1/admin/users/quota-preview", previewBody, "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator preview expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodPost, "/api/v1/admin/users/quota-apply", previewBody, "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator apply expected 403 got %d", rec.Code)
	}

	// Apply in a batch transaction + audit log.
	applyBody := []byte(`{"user_ids":["usr-q1","usr-q2"],"new_quota_limit_bytes":"123456789"}`)
	rec = env.do(http.MethodPost, "/api/v1/admin/users/quota-apply", applyBody, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("quota apply: %d %s", rec.Code, rec.Body.String())
	}
	var applied struct {
		Updated       int                `json:"updated"`
		ImpactedCount int                `json:"impacted_count"`
		Items         []quotaPreviewItem `json:"items"`
	}
	decodeData(t, rec, &applied)
	if applied.Updated != 2 || applied.ImpactedCount != 2 || len(applied.Items) != 2 {
		t.Fatalf("unexpected applied count: %+v", applied)
	}
	for _, uid := range []string{"usr-q1", "usr-q2"} {
		var quota int64
		_ = env.db.QueryRow(context.Background(), `SELECT quota_limit_bytes FROM users WHERE id = ?`, uid).Scan(&quota)
		if quota != 123456789 {
			t.Fatalf("user %s quota not updated: %d", uid, quota)
		}
	}
	var adminQuota int64
	_ = env.db.QueryRow(context.Background(), `SELECT quota_limit_bytes FROM users WHERE id = 'usr-admin'`).Scan(&adminQuota)
	if adminQuota == 123456789 {
		t.Fatal("unrelated user quota changed")
	}
	var auditCount int
	_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action = 'admin.quota.apply' AND actor_id = 'usr-admin'`).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("expected quota apply audit log, got %d", auditCount)
	}
}

func TestAdminGroupsList(t *testing.T) {
	env := newAdminEnv(t)
	rec := env.do(http.MethodGet, "/api/v1/admin/groups", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("list groups: %d %s", rec.Code, rec.Body.String())
	}
	var groups []struct {
		ID              string `json:"id"`
		Name            string `json:"name"`
		QuotaLimitBytes string `json:"quota_limit_bytes"`
		MemberCount     int    `json:"member_count"`
		DefaultPolicyID string `json:"default_policy_id"`
		ShareEnabled    bool   `json:"share_enabled"`
	}
	decodeData(t, rec, &groups)
	if len(groups) < 2 {
		t.Fatalf("expected seeded groups, got %+v", groups)
	}
	seen := map[string]int{}
	for i, g := range groups {
		seen[g.ID] = i
		if _, err := strconv.ParseInt(g.QuotaLimitBytes, 10, 64); err != nil {
			t.Fatalf("quota_limit_bytes not a decimal string: %q", g.QuotaLimitBytes)
		}
	}
	idx, ok := seen["grp-admin"]
	if !ok {
		t.Fatal("grp-admin missing")
	}
	if groups[idx].MemberCount != 1 {
		t.Fatalf("expected admin member count 1, got %d", groups[idx].MemberCount)
	}
	if rec := env.do(http.MethodGet, "/api/v1/admin/groups", nil, "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator list groups expected 403 got %d", rec.Code)
	}
}

func TestAuditPageBeyondFiveThousand(t *testing.T) {
	env := newAdminEnv(t)
	_, err := env.db.Exec(t.Context(), `WITH RECURSIVE seq(i) AS (
		SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<5001
	) INSERT INTO audit_logs(id,occurred_at,action)
	SELECT printf('batch-%05d',i),?, 'file.upload' FROM seq`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	cursor := ""
	seen := map[string]bool{}
	for i := 0; i < 52; i++ {
		r := env.do("GET", "/api/v1/admin/audit-logs?limit=100&cursor="+url.QueryEscape(cursor), nil, "usr-admin", domain.RoleAdmin)
		var out struct {
			Data []domain.AuditEventDTO `json:"data"`
			Page domain.PageMeta        `json:"page"`
		}
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
			t.Fatal("invalid page", i, r.Code)
		}
		for _, ev := range out.Data {
			if seen[ev.ID] || ev.Action == "audit.read" {
				t.Fatal("page drift", i, ev.ID)
			}
			seen[ev.ID] = true
		}
		if out.Page.NextCursor == nil {
			break
		}
		cursor = *out.Page.NextCursor
	}
	if len(seen) != 5001 || !seen["batch-00001"] {
		t.Fatal("incomplete audit history", len(seen))
	}
}

func TestAdminAuditLogsFiltersCursorAndAccessAudited(t *testing.T) {
	env := newAdminEnv(t)
	now := time.Now().UTC()
	insertAudit := func(id string, occurred time.Time, service, backend, level, requestID, action string) {
		t.Helper()
		_, err := env.db.Exec(context.Background(), `
			INSERT INTO audit_logs (id, occurred_at, level, service, storage_backend, action, actor_id, actor_role, target_type, target_id, request_id, trace_id, error_code, duration_ms, details_json)
			VALUES (?, ?, ?, ?, ?, ?, 'usr-someone', 'user', 'file', 'file-1', ?, '', '', 5, '{}')
		`, id, occurred.Format(time.RFC3339Nano), level, service, backend, action, requestID)
		if err != nil {
			t.Fatalf("insert audit: %v", err)
		}
	}
	insertAudit("aud-old", now.Add(-2*time.Hour), "api", "local", "info", "req-old", "file.upload")
	for i := range 5 {
		insertAudit("aud-a"+strconv.Itoa(i), now.Add(-time.Minute*time.Duration(i+1)), "api", "local", "info", "req-a"+strconv.Itoa(i), "file.list")
	}
	insertAudit("aud-filter", now.Add(-30*time.Second), "drive", "s3", "warn", "req-filter", "drive.upload")

	if rec := env.do("GET", "/api/v1/admin/audit-logs", nil, "op-1", domain.RoleOperator); rec.Code != 403 {
		t.Fatalf("operator expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodGet, "/api/v1/admin/audit-logs", nil, "usr-normal", domain.RoleUser); rec.Code != http.StatusForbidden {
		t.Fatalf("user audit-logs expected 403 got %d", rec.Code)
	}

	type auditPage struct {
		Data []domain.AuditEventDTO `json:"data"`
		Page domain.PageMeta        `json:"page"`
	}
	fetch := func(target, user, role string) auditPage {
		t.Helper()
		rec := env.do(http.MethodGet, target, nil, user, role)
		if rec.Code != http.StatusOK {
			t.Fatalf("audit-logs %s: %d %s", target, rec.Code, rec.Body.String())
		}
		var out auditPage
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode audit page: %v", err)
		}
		return out
	}

	// Default since=1h + service filter, cursor pagination with limit=2.
	seen := map[string]bool{}
	var order []string
	cursor := ""
	pages := 0
	for {
		pages++
		if pages > 10 {
			t.Fatal("too many audit pages")
		}
		target := "/api/v1/admin/audit-logs?service=api&limit=2"
		if cursor != "" {
			target += "&cursor=" + url.QueryEscape(cursor)
		}
		page := fetch(target, "usr-admin", domain.RoleAdmin)
		for _, ev := range page.Data {
			if seen[ev.ID] {
				t.Fatalf("duplicate audit event across pages: %s", ev.ID)
			}
			seen[ev.ID] = true
			order = append(order, ev.ID)
		}
		if !page.Page.HasMore {
			if page.Page.NextCursor != nil {
				t.Fatalf("last page must not include next_cursor")
			}
			break
		}
		if page.Page.NextCursor == nil || *page.Page.NextCursor == "" {
			t.Fatal("has_more page missing next_cursor")
		}
		cursor = *page.Page.NextCursor
	}
	if len(order) != 5 {
		t.Fatalf("expected 5 recent api audit events, got %d (%v)", len(order), order)
	}
	if seen["aud-old"] {
		t.Fatal("default since=1h must exclude 2h old event")
	}
	if order[0] != "aud-a0" || order[4] != "aud-a4" {
		t.Fatalf("unexpected ordering (newest first): %v", order)
	}

	// Cursor is bound to filter scope: reusing with different filters is rejected.
	first := fetch("/api/v1/admin/audit-logs?service=api&limit=2", "usr-admin", domain.RoleAdmin)
	if first.Page.NextCursor == nil {
		t.Fatal("expected next cursor from first page")
	}
	badRec := env.do(http.MethodGet, "/api/v1/admin/audit-logs?service=drive&limit=2&cursor="+url.QueryEscape(*first.Page.NextCursor), nil, "usr-admin", domain.RoleAdmin)
	if badRec.Code != http.StatusBadRequest || decodeErr(t, badRec).Code != domain.CodeCursorExpired {
		t.Fatalf("cursor scope mismatch expected 400 CURSOR_EXPIRED, got %d %s", badRec.Code, badRec.Body.String())
	}

	// Explicit since duration includes old record.
	oldPage := fetch("/api/v1/admin/audit-logs?service=api&since=3h&limit=50", "usr-admin", domain.RoleAdmin)
	foundOld := false
	for _, ev := range oldPage.Data {
		if ev.ID == "aud-old" {
			foundOld = true
		}
	}
	if !foundOld {
		t.Fatal("since=3h should include old audit event")
	}

	// Combined filters: service, storage_backend, level, request_id.
	filterPage := fetch("/api/v1/admin/audit-logs?service=drive&storage_backend=s3&level=warn&request_id=req-filter", "usr-admin", domain.RoleAdmin)
	if len(filterPage.Data) != 1 || filterPage.Data[0].ID != "aud-filter" || filterPage.Data[0].Action != "drive.upload" {
		t.Fatalf("unexpected filtered audit logs: %+v", filterPage.Data)
	}

	// Audit access itself is recorded (P19).
	var readCount int
	_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action = 'audit.read' AND actor_id = 'usr-admin' AND actor_role = 'admin' AND target_type = 'audit_logs'`).Scan(&readCount)
	if readCount < 5 {
		t.Fatalf("expected audit.read rows for each audit query, got %d", readCount)
	}
}

func TestAdminMetricsAndRoleSeparation(t *testing.T) {
	env := newAdminEnv(t)
	env.metrics.Observe(http.StatusOK, 10)
	env.metrics.Observe(http.StatusInternalServerError, 30)

	// Insert an old queued job to compute oldest wait.
	oldCreated := time.Now().UTC().Add(-120 * time.Second).Format(time.RFC3339Nano)
	now := domain.NowUTC()
	if _, err := env.db.Exec(context.Background(), `
		INSERT INTO jobs (id, user_id, kind, status, stage, attempt, max_attempts, lease_until, progress, payload_json, result_json, error_code, error_message, request_id, created_at, updated_at)
		VALUES ('job-old-queued', 'usr-admin', 'test', 'queued', 'queued', 0, 5, NULL, 0, '{}', '{}', '', '', 'req-1', ?, ?)
	`, oldCreated, now); err != nil {
		t.Fatal(err)
	}

	if rec := env.do("GET", "/api/v1/admin/metrics", nil, "op-1", domain.RoleOperator); rec.Code != 403 {
		t.Fatalf("operator expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodGet, "/api/v1/admin/metrics", nil, "usr-normal", domain.RoleUser); rec.Code != http.StatusForbidden {
		t.Fatalf("user metrics expected 403 got %d", rec.Code)
	}
	rec := env.do(http.MethodGet, "/api/v1/admin/metrics", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin metrics: %d %s", rec.Code, rec.Body.String())
	}
	var metricsResp struct {
		LatencyP95Ms        float64                    `json:"latency_p95_ms"`
		ErrorRate           float64                    `json:"error_rate"`
		TotalRequests       int64                      `json:"total_requests"`
		OldestQueuedWaitSec *float64                   `json:"oldest_queued_wait_seconds"`
		Policies            []domain.StoragePolicyInfo `json:"policies"`
		FreeDiskBytes       *string                    `json:"free_disk_bytes"`
		UpdatedAt           string                     `json:"updated_at"`
	}
	decodeData(t, rec, &metricsResp)
	if metricsResp.TotalRequests != 2 || metricsResp.ErrorRate < 0.49 || metricsResp.ErrorRate > 0.51 {
		t.Fatalf("unexpected request metrics: %+v", metricsResp)
	}
	if metricsResp.LatencyP95Ms != 10 {
		t.Fatalf("expected p95 10, got %v", metricsResp.LatencyP95Ms)
	}
	if metricsResp.OldestQueuedWaitSec == nil || *metricsResp.OldestQueuedWaitSec < 100 {
		t.Fatalf("expected oldest queued wait >=100s, got %v", metricsResp.OldestQueuedWaitSec)
	}
	if len(metricsResp.Policies) != 2 {
		t.Fatalf("expected 2 policies, got %d", len(metricsResp.Policies))
	}
	if metricsResp.UpdatedAt == "" {
		t.Fatal("updated_at missing")
	}
	if _, err := time.Parse(time.RFC3339Nano, metricsResp.UpdatedAt); err != nil {
		t.Fatalf("updated_at invalid: %v", err)
	}
	if metricsResp.FreeDiskBytes == nil {
		t.Fatal("free_disk_bytes should be collected on local disk")
	}
	if n, err := strconv.ParseInt(*metricsResp.FreeDiskBytes, 10, 64); err != nil || n <= 0 {
		t.Fatalf("free_disk_bytes invalid: %q err=%v", *metricsResp.FreeDiskBytes, err)
	}
	// Admin can also read metrics.
	if rec := env.do(http.MethodGet, "/api/v1/admin/metrics", nil, "usr-admin", domain.RoleAdmin); rec.Code != http.StatusOK {
		t.Fatalf("admin metrics expected 200 got %d", rec.Code)
	}
	// Operator cannot mutate users/quotas (role separation around admin-only routes).
	if rec := env.do(http.MethodPost, "/api/v1/admin/users/quota-apply", []byte(`{"user_ids":["usr-admin"],"new_quota_limit_bytes":"1"}`), "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator quota-apply expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodPatch, "/api/v1/admin/users/usr-admin", []byte(`{"role":"user"}`), "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator patch expected 403 got %d", rec.Code)
	}
	// No queued jobs -> wait resets to 0.
	if _, err := env.db.Exec(context.Background(), `UPDATE jobs SET status = 'succeeded' WHERE id = 'job-old-queued'`); err != nil {
		t.Fatal(err)
	}
	rec = env.do(http.MethodGet, "/api/v1/admin/metrics", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics after queue drain: %d", rec.Code)
	}
	decodeData(t, rec, &metricsResp)
	if metricsResp.OldestQueuedWaitSec != nil {
		t.Fatalf("expected null queued wait when no queued jobs, got %v", *metricsResp.OldestQueuedWaitSec)
	}
}

func TestAdminPoliciesCRUD(t *testing.T) {
	env := newAdminEnv(t)
	ctx := context.Background()

	createBody := `{"name":"阿里云测试","label":"OSS 测试","driver":"oss","region":"cn-hangzhou","endpoint":"https://oss-cn-hangzhou.aliyuncs.com","bucket":"bucket-1","prefix":"p/","quota_total_bytes":"1073741824","max_file_size_bytes":"1048576","options":{"access_key":"SUPER_SECRET_AK","secret_key":"SUPER_SECRET_SK","force_path_style":false},"enabled":true,"is_default":true}`

	// Role separation: operator and normal user cannot mutate policies.
	if rec := env.do(http.MethodPost, "/api/v1/admin/policies", []byte(createBody), "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator create policy expected 403 got %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.do(http.MethodPost, "/api/v1/admin/policies", []byte(createBody), "usr-normal", domain.RoleUser); rec.Code != http.StatusForbidden {
		t.Fatalf("user create policy expected 403 got %d", rec.Code)
	}

	// Validation failures.
	for _, bad := range []string{
		`{"name":"","label":"x","driver":"local"}`,
		`{"name":"x","label":"","driver":"local"}`,
		`{"name":"x","label":"x","driver":"bogus"}`,
		`{"name":"x","label":"x","driver":"s3","endpoint":"https://s3.example.com"}`,
		`{"name":"x","label":"x","driver":"remote"}`,
		`{"name":"x","label":"x","driver":"oss","region":"cn-hangzhou","bucket":"b","quota_total_bytes":"-1"}`,
	} {
		if rec := env.do(http.MethodPost, "/api/v1/admin/policies", []byte(bad), "usr-admin", domain.RoleAdmin); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad create %s expected 400 got %d %s", bad, rec.Code, rec.Body.String())
		}
	}

	// Create policy with is_default=true atomically clears previous default.
	rec := env.do(http.MethodPost, "/api/v1/admin/policies", []byte(createBody), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create policy: %d %s", rec.Code, rec.Body.String())
	}
	rawBody := rec.Body.String()
	if strings.Contains(rawBody, "SUPER_SECRET") || strings.Contains(rawBody, "access_key") || strings.Contains(rawBody, "secret_key") {
		t.Fatalf("create response leaked secrets: %s", rawBody)
	}
	var created domain.StoragePolicyInfo
	decodeData(t, rec, &created)
	if !strings.HasPrefix(created.ID, "pol-") || created.Name != "阿里云测试" || created.Label != "OSS 测试" ||
		created.Driver != "oss" || created.Region != "cn-hangzhou" || created.Bucket != "bucket-1" ||
		created.Prefix != "p/" || created.QuotaTotalBytes != "1073741824" || created.MaxFileSizeBytes != "1048576" ||
		!created.Enabled || !created.IsDefault || created.QuotaUsedBytes != "0" {
		t.Fatalf("unexpected created policy: %+v", created)
	}
	if _, ok := created.Options["access_key"]; ok {
		t.Fatalf("created options leaked access_key: %+v", created.Options)
	}
	if _, ok := created.Options["secret_key"]; ok {
		t.Fatalf("created options leaked secret_key: %+v", created.Options)
	}
	if v, ok := created.Options["force_path_style"]; !ok || v != false {
		t.Fatalf("non-secret option missing: %+v", created.Options)
	}
	var defaultCount int
	_ = env.db.QueryRow(ctx, `SELECT COUNT(*) FROM storage_policies WHERE is_default = 1`).Scan(&defaultCount)
	if defaultCount != 1 {
		t.Fatalf("expected exactly 1 default policy, got %d", defaultCount)
	}
	var newDefault, oldDefault int
	_ = env.db.QueryRow(ctx, `SELECT is_default FROM storage_policies WHERE id = ?`, created.ID).Scan(&newDefault)
	_ = env.db.QueryRow(ctx, `SELECT is_default FROM storage_policies WHERE id = 'pol-local'`).Scan(&oldDefault)
	if newDefault != 1 || oldDefault != 0 {
		t.Fatalf("default flags not atomic: new=%d old=%d", newDefault, oldDefault)
	}
	var storedOptions string
	_ = env.db.QueryRow(ctx, `SELECT options_json FROM storage_policies WHERE id = ?`, created.ID).Scan(&storedOptions)
	if strings.Contains(storedOptions, "SUPER_SECRET") {
		t.Fatalf("secret stored in plaintext: %s", storedOptions)
	}
	var storedMap map[string]any
	_ = json.Unmarshal([]byte(storedOptions), &storedMap)
	if _, ok := storedMap["access_key"]; !ok {
		t.Fatalf("encrypted access_key not persisted: %s", storedOptions)
	}
	if _, ok := storedMap["secret_key"]; !ok {
		t.Fatalf("encrypted secret_key not persisted: %s", storedOptions)
	}
	var auditCount int
	_ = env.db.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'admin.policy.create' AND target_id = ? AND actor_id = 'usr-admin'`, created.ID).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("expected create audit log, got %d", auditCount)
	}

	// Duplicate name -> 409 NAME_CONFLICT.
	dupRec := env.do(http.MethodPost, "/api/v1/admin/policies", []byte(createBody), "usr-admin", domain.RoleAdmin)
	if dupRec.Code != http.StatusConflict || decodeErr(t, dupRec).Code != domain.CodeNameConflict {
		t.Fatalf("duplicate policy expected 409 NAME_CONFLICT got %d %s", dupRec.Code, dupRec.Body.String())
	}

	// PATCH updates fields, preserves encrypted secrets, sanitizes response.
	if rec := env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID, []byte(`{"label":"x"}`), "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator patch policy expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodPatch, "/api/v1/admin/policies/pol-missing", []byte(`{"label":"x"}`), "usr-admin", domain.RoleAdmin); rec.Code != http.StatusNotFound {
		t.Fatalf("patch missing policy expected 404 got %d", rec.Code)
	}
	if rec := env.do("PATCH", "/api/v1/admin/policies/"+created.ID, []byte(`{"enabled":false}`), "usr-admin", domain.RoleAdmin); rec.Code != 409 {
		t.Fatalf("disable default: %d", rec.Code)
	}
	patchBody := `{"label":"OSS 更新","endpoint":"https://oss-cn-shanghai.aliyuncs.com","bucket":"bucket-2","prefix":"p2/","quota_total_bytes":"2147483648","max_file_size_bytes":"2097152","options":{"force_path_style":true},"enabled":true}`
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID, []byte(patchBody), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch policy: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "SUPER_SECRET") || strings.Contains(rec.Body.String(), "access_key") {
		t.Fatalf("patch response leaked secrets: %s", rec.Body.String())
	}
	var updated domain.StoragePolicyInfo
	decodeData(t, rec, &updated)
	if updated.Label != "OSS 更新" || updated.Endpoint != "https://oss-cn-shanghai.aliyuncs.com" || updated.Bucket != "bucket-2" ||
		updated.Prefix != "p2/" || updated.QuotaTotalBytes != "2147483648" || updated.MaxFileSizeBytes != "2097152" ||
		!updated.Enabled || !updated.IsDefault {
		t.Fatalf("unexpected patched policy: %+v", updated)
	}
	if v, ok := updated.Options["force_path_style"]; !ok || v != true {
		t.Fatalf("patched options = %+v", updated.Options)
	}
	if _, ok := updated.Options["access_key"]; ok {
		t.Fatalf("patched options leaked access_key: %+v", updated.Options)
	}
	var storedAfterPatch string
	_ = env.db.QueryRow(ctx, `SELECT options_json FROM storage_policies WHERE id = ?`, created.ID).Scan(&storedAfterPatch)
	if strings.Contains(storedAfterPatch, "SUPER_SECRET") {
		t.Fatalf("patched secret stored in plaintext: %s", storedAfterPatch)
	}
	var afterMap map[string]any
	_ = json.Unmarshal([]byte(storedAfterPatch), &afterMap)
	if _, ok := afterMap["access_key"]; !ok {
		t.Fatalf("patch wiped preserved secret: %s", storedAfterPatch)
	}
	if _, ok := afterMap["secret_key"]; !ok {
		t.Fatalf("patch wiped preserved secret_key: %s", storedAfterPatch)
	}

	// Create second policy and make it default via PATCH.
	secondBody := `{"name":"本地备用","label":"本地备用","driver":"local","endpoint":"","is_default":false}`
	rec = env.do(http.MethodPost, "/api/v1/admin/policies", []byte(secondBody), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create second policy: %d %s", rec.Code, rec.Body.String())
	}
	var second domain.StoragePolicyInfo
	decodeData(t, rec, &second)
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+second.ID, []byte(`{"is_default":true}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch second default: %d %s", rec.Code, rec.Body.String())
	}
	var firstDefault, secondDefault int
	_ = env.db.QueryRow(ctx, `SELECT is_default FROM storage_policies WHERE id = ?`, created.ID).Scan(&firstDefault)
	_ = env.db.QueryRow(ctx, `SELECT is_default FROM storage_policies WHERE id = ?`, second.ID).Scan(&secondDefault)
	if firstDefault != 0 || secondDefault != 1 {
		t.Fatalf("patch default flags not atomic: first=%d second=%d", firstDefault, secondDefault)
	}
	if rec := env.do(http.MethodPatch, "/api/v1/admin/policies/"+second.ID, []byte(`{"label":""}`), "usr-admin", domain.RoleAdmin); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty label patch expected 400 got %d", rec.Code)
	}
	var updateAudit int
	_ = env.db.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'admin.policy.update' AND target_id = ? AND actor_id = 'usr-admin'`, created.ID).Scan(&updateAudit)
	if updateAudit < 1 {
		t.Fatalf("expected policy update audit log, got %d", updateAudit)
	}

	// DELETE guards: pol-local, in-use nodes, operator forbidden.
	if rec := env.do(http.MethodDelete, "/api/v1/admin/policies/"+created.ID, nil, "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator delete policy expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodDelete, "/api/v1/admin/policies/pol-local", nil, "usr-admin", domain.RoleAdmin); rec.Code != http.StatusConflict || decodeErr(t, rec).Code != domain.CodeInvalidArgument {
		t.Fatalf("delete pol-local expected 409 INVALID_ARGUMENT got %d %s", rec.Code, rec.Body.String())
	}
	now := domain.NowUTC()
	if _, err := env.db.Exec(ctx, `
		INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, policy_id, size_bytes, deleted_at, created_at, updated_at)
		VALUES ('node-pol', 'space-1', 'usr-admin', 'root', 'node-pol', 'node-pol', 'file', 'doc', ?, 10, NULL, ?, ?)
	`, second.ID, now, now); err != nil {
		t.Fatalf("insert node: %v", err)
	}
	if rec := env.do(http.MethodDelete, "/api/v1/admin/policies/"+second.ID, nil, "usr-admin", domain.RoleAdmin); rec.Code != http.StatusConflict || decodeErr(t, rec).Code != domain.CodeInvalidArgument {
		t.Fatalf("delete in-use policy expected 409 INVALID_ARGUMENT got %d %s", rec.Code, rec.Body.String())
	}

	// Unreferenced policy can be deleted with 204 and audit log.
	thirdBody := `{"name":"临时本地","label":"临时本地","driver":"local","endpoint":""}`
	rec = env.do(http.MethodPost, "/api/v1/admin/policies", []byte(thirdBody), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create third policy: %d %s", rec.Code, rec.Body.String())
	}
	var third domain.StoragePolicyInfo
	decodeData(t, rec, &third)
	rec = env.do(http.MethodDelete, "/api/v1/admin/policies/"+third.ID, nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete third policy expected 204 got %d %s", rec.Code, rec.Body.String())
	}
	var remaining int
	_ = env.db.QueryRow(ctx, `SELECT COUNT(*) FROM storage_policies WHERE id = ?`, third.ID).Scan(&remaining)
	if remaining != 0 {
		t.Fatalf("deleted policy still exists")
	}
	var deleteAudit int
	_ = env.db.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'admin.policy.delete' AND target_id = ? AND actor_id = 'usr-admin'`, third.ID).Scan(&deleteAudit)
	if deleteAudit != 1 {
		t.Fatalf("expected delete audit log, got %d", deleteAudit)
	}
}
