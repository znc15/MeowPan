package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type testEnv struct {
	t        *testing.T
	database *db.DB
	cfg      *config.Config
	svc      *Service
	mux      *http.ServeMux
}

func newTestEnv(t *testing.T, mutate func(*config.Config)) *testEnv {
	t.Helper()
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	cfg.DatabaseURL = ":memory:"
	cfg.CookieSecure = false
	cfg.AllowedOrigins = []string{"http://example.com", "http://localhost:5183"}
	cfg.Features.RegistrationEnabled = true
	cfg.AdminEmail = "admin@meowpan.local"
	cfg.AdminPassword = "MeowPan#2026!"
	cfg.AdminPasswordExplicit = true
	cfg.TrashRetentionDays = 30
	cfg.MaxUploadBytes = 5 * 1024 * 1024 * 1024
	if mutate != nil {
		mutate(cfg)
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
		t.Fatalf("seed defaults: %v", err)
	}
	svc := NewService(database, cfg)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	return &testEnv{t: t, database: database, cfg: cfg, svc: svc, mux: mux}
}

type testResponse struct {
	status  int
	body    map[string]any
	raw     []byte
	header  http.Header
	cookies []*http.Cookie
}

func doRequest(t *testing.T, mux *http.ServeMux, method, path string, body any, cookies []*http.Cookie, headers map[string]string) testResponse {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		reader = bytes.NewReader(buf)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = "192.168.1.10:54321"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	res := rec.Result()
	raw := rec.Body.Bytes()
	var decoded map[string]any
	if len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	return testResponse{
		status:  rec.Code,
		body:    decoded,
		raw:     raw,
		header:  res.Header,
		cookies: res.Cookies(),
	}
}

func requireStatus(t *testing.T, resp testResponse, want int) {
	t.Helper()
	if resp.status != want {
		t.Fatalf("status = %d, want %d; body=%s", resp.status, want, string(resp.raw))
	}
}

func requireErrorCode(t *testing.T, resp testResponse, wantCode string) map[string]any {
	t.Helper()
	errObj, ok := resp.body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error object; body=%s", string(resp.raw))
	}
	if errObj["code"] != wantCode {
		t.Fatalf("error.code = %v, want %s; body=%s", errObj["code"], wantCode, string(resp.raw))
	}
	return errObj
}

func requireFieldError(t *testing.T, resp testResponse, field string) {
	t.Helper()
	errObj, ok := resp.body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error object; body=%s", string(resp.raw))
	}
	fields, ok := errObj["field_errors"].(map[string]any)
	if !ok {
		t.Fatalf("missing field_errors; body=%s", string(resp.raw))
	}
	if _, ok := fields[field]; !ok {
		t.Fatalf("field_errors missing %q: %v", field, fields)
	}
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func sessionCookie(t *testing.T, resp testResponse) *http.Cookie {
	t.Helper()
	c := findCookie(resp.cookies, SessionCookieName)
	if c == nil || c.Value == "" || c.MaxAge < 0 {
		t.Fatalf("missing session cookie; cookies=%v body=%s", resp.cookies, string(resp.raw))
	}
	return c
}

func dataMap(t *testing.T, resp testResponse) map[string]any {
	t.Helper()
	m, ok := resp.body["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data object; body=%s", string(resp.raw))
	}
	return m
}

func dataList(t *testing.T, resp testResponse) []any {
	t.Helper()
	list, ok := resp.body["data"].([]any)
	if !ok {
		t.Fatalf("missing data list; body=%s", string(resp.raw))
	}
	return list
}

type registeredUser struct {
	id     string
	email  string
	csrf   string
	cookie *http.Cookie
	user   map[string]any
}

func register(t *testing.T, env *testEnv, email, name, password string) registeredUser {
	t.Helper()
	resp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email":    email,
		"name":     name,
		"password": password,
	}, nil, nil)
	requireStatus(t, resp, http.StatusCreated)
	data := dataMap(t, resp)
	csrf, _ := data["csrf_token"].(string)
	if csrf == "" {
		t.Fatalf("empty csrf_token; body=%s", string(resp.raw))
	}
	user, ok := data["user"].(map[string]any)
	if !ok {
		t.Fatalf("missing user; body=%s", string(resp.raw))
	}
	id, _ := user["id"].(string)
	return registeredUser{
		id:     id,
		email:  email,
		csrf:   csrf,
		cookie: sessionCookie(t, resp),
		user:   user,
	}
}

func login(t *testing.T, env *testEnv, email, password string, remember bool, priorCookies ...*http.Cookie) (testResponse, string) {
	t.Helper()
	resp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":       email,
		"password":    password,
		"remember_me": remember,
	}, priorCookies, nil)
	if resp.status == http.StatusOK {
		data := dataMap(t, resp)
		csrf, _ := data["csrf_token"].(string)
		return resp, csrf
	}
	return resp, ""
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestPasswordHashingAndMaskIP(t *testing.T) {
	hash1, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !strings.HasPrefix(hash1, "$argon2id$v=19$m=65536,t=3,p=1$") {
		t.Fatalf("unexpected hash format: %s", hash1)
	}
	hash2, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash2: %v", err)
	}
	if hash1 == hash2 {
		t.Fatalf("expected random salt per hash")
	}
	if !VerifyPassword(hash1, "correct horse battery staple") {
		t.Fatalf("valid password did not verify")
	}
	if VerifyPassword(hash1, "wrong password") {
		t.Fatalf("wrong password verified")
	}
	if VerifyPassword("not-a-hash", "x") || VerifyPassword("", "x") {
		t.Fatalf("malformed hash verified")
	}

	cases := map[string]string{
		"192.168.1.42":                        "192.168.1.*",
		"10.0.0.255":                          "10.0.0.*",
		"::ffff:192.168.1.9":                  "192.168.1.*",
		"2001:db8:85a3:1234:5678:90ab:cdef:1": "2001:db8:85a3:1234::*",
		"":                                    "",
		"not-an-ip":                           "",
	}
	for input, want := range cases {
		if got := MaskIP(input); got != want {
			t.Errorf("MaskIP(%q) = %q, want %q", input, got, want)
		}
	}

	now := time.Now().UTC()
	recent := &domain.Principal{LastAuthAt: now}
	if !(&Service{}).VerifyRecentAuth(recent, 5*time.Minute) {
		t.Errorf("expected recent auth to pass")
	}
	old := &domain.Principal{LastAuthAt: now.Add(-10 * time.Minute)}
	if (&Service{}).VerifyRecentAuth(old, 5*time.Minute) {
		t.Errorf("expected old auth to fail")
	}
	if (&Service{}).VerifyRecentAuth(nil, 5*time.Minute) {
		t.Errorf("nil principal should fail")
	}
}

func TestRegisterDuplicateValidationAndAudit(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "Alice@Example.com", "Alice", "password123")
	if user.user["email"] != "alice@example.com" {
		t.Fatalf("email not normalized: %v", user.user["email"])
	}
	if user.user["role"] != domain.RoleUser || user.user["group_id"] != "grp-user" {
		t.Fatalf("unexpected role/group: %v", user.user)
	}
	if user.user["quota_limit_bytes"] != "50000000000" || user.user["quota_used_bytes"] != "0" || user.user["quota_reserved_bytes"] != "0" {
		t.Fatalf("unexpected quota: %v", user.user)
	}
	if user.user["last_ip"] != "192.168.1.*" {
		t.Fatalf("last_ip not masked: %v", user.user["last_ip"])
	}
	c := user.cookie
	if c.Name != SessionCookieName || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure || c.Path != "/" {
		t.Fatalf("unexpected cookie attributes: %+v", c)
	}

	ctx := context.Background()
	var tokenHash, csrf, passwordHash string
	if err := env.database.QueryRow(ctx, `SELECT token_hash, csrf_token FROM sessions WHERE user_id = ?`, user.id).Scan(&tokenHash, &csrf); err != nil {
		t.Fatalf("query session: %v", err)
	}
	if tokenHash == c.Value || tokenHash != sha256Hex(c.Value) {
		t.Fatalf("session token must be stored only as sha256 hex")
	}
	if strings.Contains(tokenHash, c.Value) {
		t.Fatalf("raw token found in token_hash")
	}
	if csrf != user.csrf {
		t.Fatalf("csrf mismatch: db=%q response=%q", csrf, user.csrf)
	}
	if err := env.database.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = ?`, user.id).Scan(&passwordHash); err != nil {
		t.Fatalf("query password: %v", err)
	}
	if !strings.HasPrefix(passwordHash, "$argon2id$") || !VerifyPassword(passwordHash, "password123") {
		t.Fatalf("password hash not argon2id verifiable: %s", passwordHash)
	}

	dup := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email":    "alice@example.com",
		"name":     "Alice 2",
		"password": "password123",
	}, nil, nil)
	requireStatus(t, dup, http.StatusConflict)
	requireErrorCode(t, dup, domain.CodeNameConflict)
	requireFieldError(t, dup, "email")

	bad := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email":    "bad-email",
		"name":     "   ",
		"password": "short",
	}, nil, nil)
	requireStatus(t, bad, http.StatusBadRequest)
	errObj := requireErrorCode(t, bad, domain.CodeInvalidArgument)
	fields := errObj["field_errors"].(map[string]any)
	for _, key := range []string{"email", "name", "password"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing field error %q: %v", key, fields)
		}
	}

	var auditCount int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'auth.register' AND actor_id = ?`, user.id).Scan(&auditCount); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("audit count = %d, want 1", auditCount)
	}

	disabledEnv := newTestEnv(t, func(c *config.Config) {
		c.Features.RegistrationEnabled = false
	})
	disabledResp := doRequest(t, disabledEnv.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email":    "bob@example.com",
		"name":     "Bob",
		"password": "password123",
	}, nil, nil)
	requireStatus(t, disabledResp, http.StatusForbidden)
	requireErrorCode(t, disabledResp, domain.CodePermissionDenied)
}

func TestFirstRegisteredUserBecomesAdmin(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		c.AdminPasswordExplicit = false
		c.Features.RegistrationEnabled = false
	})
	ctx := context.Background()
	var totalUsers int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&totalUsers); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if totalUsers != 0 {
		t.Fatalf("expected empty user table, got %d", totalUsers)
	}

	first := register(t, env, "founder@example.com", "Founder", "password123")
	if first.user["role"] != domain.RoleAdmin || first.user["group_id"] != "grp-admin" {
		t.Fatalf("first user should be admin/grp-admin: %v", first.user)
	}
	if first.user["quota_limit_bytes"] != "500000000000" {
		t.Fatalf("first admin quota = %v, want 500000000000", first.user["quota_limit_bytes"])
	}

	blocked := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email":    "second@example.com",
		"name":     "Second",
		"password": "password123",
	}, nil, nil)
	requireStatus(t, blocked, http.StatusForbidden)
	blockedErr := requireErrorCode(t, blocked, domain.CodePermissionDenied)
	if blockedErr["message"] != "当前未开放注册" {
		t.Fatalf("unexpected disabled-registration message: %v", blockedErr["message"])
	}

	env.cfg.Features.RegistrationEnabled = true
	second := register(t, env, "second@example.com", "Second", "password123")
	if second.user["role"] != domain.RoleUser || second.user["group_id"] != "grp-user" {
		t.Fatalf("second user should be user/grp-user: %v", second.user)
	}
	if second.user["quota_limit_bytes"] != "50000000000" {
		t.Fatalf("second user quota = %v, want 50000000000", second.user["quota_limit_bytes"])
	}

	var firstDetails, secondDetails string
	if err := env.database.QueryRow(ctx, `SELECT details_json FROM audit_logs WHERE action = 'auth.register' AND actor_id = ?`, first.id).Scan(&firstDetails); err != nil {
		t.Fatalf("query first audit: %v", err)
	}
	if !strings.Contains(firstDetails, `"is_first_admin":true`) {
		t.Fatalf("first register audit missing is_first_admin=true: %s", firstDetails)
	}
	if err := env.database.QueryRow(ctx, `SELECT details_json FROM audit_logs WHERE action = 'auth.register' AND actor_id = ?`, second.id).Scan(&secondDetails); err != nil {
		t.Fatalf("query second audit: %v", err)
	}
	if !strings.Contains(secondDetails, `"is_first_admin":false`) {
		t.Fatalf("second register audit missing is_first_admin=false: %s", secondDetails)
	}
}

func TestFirstRegisteredUserConcurrentRace(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		c.AdminPasswordExplicit = false
	})
	emails := []string{
		"race1@example.com",
		"race2@example.com",
		"race3@example.com",
		"race4@example.com",
	}
	start := make(chan struct{})
	results := make(chan testResponse, len(emails))
	var wg sync.WaitGroup
	for _, email := range emails {
		wg.Add(1)
		go func(email string) {
			defer wg.Done()
			<-start
			results <- doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
				"email":    email,
				"name":     "Race User",
				"password": "password123",
			}, nil, nil)
		}(email)
	}
	close(start)
	wg.Wait()
	close(results)

	adminCount := 0
	userCount := 0
	for resp := range results {
		requireStatus(t, resp, http.StatusCreated)
		user, ok := dataMap(t, resp)["user"].(map[string]any)
		if !ok {
			t.Fatalf("missing user; body=%s", string(resp.raw))
		}
		switch user["role"] {
		case domain.RoleAdmin:
			adminCount++
			if user["group_id"] != "grp-admin" {
				t.Fatalf("admin group = %v, want grp-admin", user["group_id"])
			}
		case domain.RoleUser:
			userCount++
			if user["group_id"] != "grp-user" {
				t.Fatalf("user group = %v, want grp-user", user["group_id"])
			}
		default:
			t.Fatalf("unexpected role: %v", user["role"])
		}
	}
	if adminCount != 1 || userCount != 3 {
		t.Fatalf("race produced admin=%d user=%d, want 1/3", adminCount, userCount)
	}
	var dbAdmins int
	if err := env.database.QueryRow(context.Background(), `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&dbAdmins); err != nil {
		t.Fatalf("count admins: %v", err)
	}
	if dbAdmins != 1 {
		t.Fatalf("db admin count = %d, want 1", dbAdmins)
	}
}

func TestSessionCookieSameSiteNone(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		c.CookieSameSite = "none"
		c.CookieSecure = false
	})
	user := register(t, env, "crossorigin@example.com", "Cross Origin", "password123")
	if user.cookie.SameSite != http.SameSiteNoneMode || !user.cookie.Secure {
		t.Fatalf("SameSite=None cookie must be Secure: %+v", user.cookie)
	}
	logout := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/logout", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, logout, http.StatusNoContent)
	cleared := findCookie(logout.cookies, SessionCookieName)
	if cleared == nil || cleared.SameSite != http.SameSiteNoneMode || !cleared.Secure || cleared.MaxAge >= 0 {
		t.Fatalf("clear cookie attributes wrong: %+v", cleared)
	}
}

func TestLoginWrongPasswordRememberAndRateLimit(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "bob@example.com", "Bob", "password123")

	wrong := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    "bob@example.com",
		"password": "wrong-password",
	}, nil, nil)
	requireStatus(t, wrong, http.StatusUnauthorized)
	errWrong := requireErrorCode(t, wrong, domain.CodeInvalidArgument)
	if len(wrong.cookies) != 0 {
		t.Fatalf("failed login must not set cookie")
	}

	unknown := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    "nobody@example.com",
		"password": "wrong-password",
	}, nil, nil)
	requireStatus(t, unknown, http.StatusUnauthorized)
	errUnknown := requireErrorCode(t, unknown, domain.CodeInvalidArgument)
	if errWrong["message"] != errUnknown["message"] {
		t.Fatalf("account enumeration leak: %q vs %q", errWrong["message"], errUnknown["message"])
	}
	if len(unknown.cookies) != 0 {
		t.Fatalf("unknown-user login must not set cookie")
	}

	okResp, csrf := login(t, env, "bob@example.com", "password123", false)
	requireStatus(t, okResp, http.StatusOK)
	data := dataMap(t, okResp)
	if data["csrf_token"] != csrf || csrf == "" {
		t.Fatalf("missing csrf token")
	}
	cookie := sessionCookie(t, okResp)
	var remember int
	var expiresAt string
	if err := env.database.QueryRow(context.Background(), `SELECT remember_me, expires_at FROM sessions WHERE token_hash = ?`, sha256Hex(cookie.Value)).Scan(&remember, &expiresAt); err != nil {
		t.Fatalf("query session: %v", err)
	}
	if remember != 0 {
		t.Fatalf("remember_me = %d, want 0", remember)
	}
	exp, ok := parseTime(expiresAt)
	if !ok {
		t.Fatalf("invalid expires_at %q", expiresAt)
	}
	if d := time.Until(exp); d < 11*time.Hour || d > 13*time.Hour {
		t.Fatalf("absolute ttl out of range: %v", d)
	}

	rememberResp, _ := login(t, env, "bob@example.com", "password123", true)
	requireStatus(t, rememberResp, http.StatusOK)
	rememberCookie := sessionCookie(t, rememberResp)
	if err := env.database.QueryRow(context.Background(), `SELECT remember_me, expires_at FROM sessions WHERE token_hash = ?`, sha256Hex(rememberCookie.Value)).Scan(&remember, &expiresAt); err != nil {
		t.Fatalf("query remember session: %v", err)
	}
	if remember != 1 {
		t.Fatalf("remember_me = %d, want 1", remember)
	}
	exp, _ = parseTime(expiresAt)
	if d := time.Until(exp); d < 6*24*time.Hour || d > 8*24*time.Hour {
		t.Fatalf("remember ttl out of range: %v", d)
	}

	// Disabled accounts cannot log in and produce the same generic 401.
	disabledUser := register(t, env, "carol@example.com", "Carol", "password123")
	if _, err := env.database.Exec(context.Background(), `UPDATE users SET status = 'disabled' WHERE id = ?`, disabledUser.id); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	disabledResp, _ := login(t, env, "carol@example.com", "password123", false)
	requireStatus(t, disabledResp, http.StatusUnauthorized)
	disabledErr := requireErrorCode(t, disabledResp, domain.CodeInvalidArgument)
	if disabledErr["message"] != errWrong["message"] {
		t.Fatalf("disabled login leaks account state")
	}

	if _, err := env.database.Exec(context.Background(), `UPDATE users SET status = 'active' WHERE id = ?`, user.id); err != nil {
		t.Fatalf("reset user: %v", err)
	}

	// Rate limit: first 10 attempts allowed, 11th returns 429 with retry metadata.
	rateEnv := newTestEnv(t, nil)
	register(t, rateEnv, "dave@example.com", "Dave", "password123")
	for i := range 10 {
		resp := doRequest(t, rateEnv.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"email":    "dave@example.com",
			"password": "wrong-password",
		}, nil, nil)
		if resp.status != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401; body=%s", i+1, resp.status, string(resp.raw))
		}
	}
	limited := doRequest(t, rateEnv.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    "dave@example.com",
		"password": "password123",
	}, nil, nil)
	requireStatus(t, limited, http.StatusTooManyRequests)
	rateErr := requireErrorCode(t, limited, domain.CodeRateLimited)
	ra, ok := rateErr["retry_after_seconds"].(float64)
	if !ok || ra <= 0 {
		t.Fatalf("missing retry_after_seconds: %v", rateErr)
	}
	if limited.header.Get("Retry-After") == "" {
		t.Fatalf("missing Retry-After header")
	}
}

func TestSessionRotationIdleAbsoluteDisabledAndOptionalAuth(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "erin@example.com", "Erin", "password123")
	ctx := context.Background()

	// Rotation revokes the prior cookie session.
	loginResp, csrf2 := login(t, env, "erin@example.com", "password123", false, user.cookie)
	requireStatus(t, loginResp, http.StatusOK)
	newCookie := sessionCookie(t, loginResp)
	if newCookie.Value == user.cookie.Value {
		t.Fatalf("session token was not rotated")
	}
	var oldRevoked, newRevoked *string
	var oldID, newID string
	if err := env.database.QueryRow(ctx, `SELECT id, revoked_at FROM sessions WHERE token_hash = ?`, sha256Hex(user.cookie.Value)).Scan(&oldID, &oldRevoked); err != nil {
		t.Fatalf("query old session: %v", err)
	}
	if oldRevoked == nil || *oldRevoked == "" {
		t.Fatalf("prior cookie session was not revoked on login")
	}
	if err := env.database.QueryRow(ctx, `SELECT id, revoked_at FROM sessions WHERE token_hash = ?`, sha256Hex(newCookie.Value)).Scan(&newID, &newRevoked); err != nil {
		t.Fatalf("query new session: %v", err)
	}
	if newRevoked != nil && *newRevoked != "" {
		t.Fatalf("new session unexpectedly revoked")
	}
	if newID == oldID {
		t.Fatalf("session id was not rotated")
	}
	oldMe := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, oldMe, http.StatusUnauthorized)
	requireErrorCode(t, oldMe, domain.CodeSessionExpired)
	newMe := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{newCookie}, nil)
	requireStatus(t, newMe, http.StatusOK)

	// Rolling idle expiration extends on authenticated requests.
	beforeStr := ""
	if err := env.database.QueryRow(ctx, `SELECT idle_expires_at FROM sessions WHERE id = ?`, newID).Scan(&beforeStr); err != nil {
		t.Fatalf("query idle: %v", err)
	}
	// Force a near idle expiry so the rolling update is observable.
	near := formatTime(time.Now().Add(2 * time.Minute))
	if _, err := env.database.Exec(ctx, `UPDATE sessions SET idle_expires_at = ? WHERE id = ?`, near, newID); err != nil {
		t.Fatalf("set near idle: %v", err)
	}
	me2 := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{newCookie}, nil)
	requireStatus(t, me2, http.StatusOK)
	afterStr := ""
	if err := env.database.QueryRow(ctx, `SELECT idle_expires_at FROM sessions WHERE id = ?`, newID).Scan(&afterStr); err != nil {
		t.Fatalf("query idle after: %v", err)
	}
	afterT, ok := parseTime(afterStr)
	if !ok || time.Until(afterT) < 25*time.Minute {
		t.Fatalf("idle expiry was not rolled forward: before=%s after=%s", beforeStr, afterStr)
	}

	// Expired idle session is rejected.
	past := formatTime(time.Now().Add(-time.Minute))
	if _, err := env.database.Exec(ctx, `UPDATE sessions SET idle_expires_at = ? WHERE id = ?`, past, newID); err != nil {
		t.Fatalf("expire idle: %v", err)
	}
	expiredIdle := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{newCookie}, nil)
	requireStatus(t, expiredIdle, http.StatusUnauthorized)
	requireErrorCode(t, expiredIdle, domain.CodeSessionExpired)

	// Expired absolute session is rejected even while idle expiry is far away.
	loginResp2, _ := login(t, env, "erin@example.com", "password123", false)
	requireStatus(t, loginResp2, http.StatusOK)
	absCookie := sessionCookie(t, loginResp2)
	if _, err := env.database.Exec(ctx, `UPDATE sessions SET expires_at = ?, idle_expires_at = ? WHERE token_hash = ?`, past, formatTime(time.Now().Add(time.Hour)), sha256Hex(absCookie.Value)); err != nil {
		t.Fatalf("expire absolute: %v", err)
	}
	expiredAbs := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{absCookie}, nil)
	requireStatus(t, expiredAbs, http.StatusUnauthorized)
	requireErrorCode(t, expiredAbs, domain.CodeSessionExpired)

	// Disabled user sessions are rejected and revoked.
	loginResp3, _ := login(t, env, "erin@example.com", "password123", false)
	requireStatus(t, loginResp3, http.StatusOK)
	disabledCookie := sessionCookie(t, loginResp3)
	if _, err := env.database.Exec(ctx, `UPDATE users SET status = 'disabled' WHERE id = ?`, user.id); err != nil {
		t.Fatalf("disable: %v", err)
	}
	disabledMe := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{disabledCookie}, nil)
	requireStatus(t, disabledMe, http.StatusUnauthorized)
	requireErrorCode(t, disabledMe, domain.CodeSessionExpired)
	var revokedAt *string
	if err := env.database.QueryRow(ctx, `SELECT revoked_at FROM sessions WHERE token_hash = ?`, sha256Hex(disabledCookie.Value)).Scan(&revokedAt); err != nil {
		t.Fatalf("query disabled session: %v", err)
	}
	if revokedAt == nil || *revokedAt == "" {
		t.Fatalf("disabled user's session was not revoked")
	}
	if _, err := env.database.Exec(ctx, `UPDATE users SET status = 'active' WHERE id = ?`, user.id); err != nil {
		t.Fatalf("re-enable: %v", err)
	}

	// OptionalAuth behaves correctly for missing, invalid, and valid cookies.
	activeLogin, _ := login(t, env, "erin@example.com", "password123", false)
	requireStatus(t, activeLogin, http.StatusOK)
	activeCookie := sessionCookie(t, activeLogin)
	optMux := http.NewServeMux()
	optHandler := env.svc.OptionalAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := domain.PrincipalFromContext(r.Context())
		if p == nil {
			_, _ = w.Write([]byte("none"))
			return
		}
		_, _ = w.Write([]byte(p.UserID))
	}))
	optMux.Handle("GET /opt", optHandler)

	noCookieResp := doRequest(t, optMux, http.MethodGet, "/opt", nil, nil, nil)
	requireStatus(t, noCookieResp, http.StatusOK)
	if string(noCookieResp.raw) != "none" {
		t.Fatalf("optional auth without cookie = %s", noCookieResp.raw)
	}
	badCookie := &http.Cookie{Name: SessionCookieName, Value: "invalid-token"}
	badResp := doRequest(t, optMux, http.MethodGet, "/opt", nil, []*http.Cookie{badCookie}, nil)
	requireStatus(t, badResp, http.StatusOK)
	if string(badResp.raw) != "none" {
		t.Fatalf("optional auth invalid cookie = %s", badResp.raw)
	}
	goodResp := doRequest(t, optMux, http.MethodGet, "/opt", nil, []*http.Cookie{activeCookie}, nil)
	requireStatus(t, goodResp, http.StatusOK)
	if string(goodResp.raw) != user.id {
		t.Fatalf("optional auth principal = %s, want %s", goodResp.raw, user.id)
	}
	_ = csrf2
}

func TestCSRFProfilePasswordChangeAndRoles(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "frank@example.com", "Frank", "password123")
	ctx := context.Background()

	// GET /me includes user, csrf, identities.
	meResp := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, meResp, http.StatusOK)
	meData := dataMap(t, meResp)
	if meData["csrf_token"] != user.csrf {
		t.Fatalf("csrf_token mismatch")
	}
	if ids, ok := meData["identities"].([]any); !ok || len(ids) != 0 {
		t.Fatalf("identities = %v, want empty array", meData["identities"])
	}

	// CSRF missing/wrong/bad origin rejected.
	noToken := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{"name": "Frank 2"}, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, noToken, http.StatusForbidden)
	requireErrorCode(t, noToken, domain.CodePermissionDenied)
	wrongToken := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{"name": "Frank 2"}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": "wrong"})
	requireStatus(t, wrongToken, http.StatusForbidden)
	requireErrorCode(t, wrongToken, domain.CodePermissionDenied)
	badOrigin := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{"name": "Frank 2"}, []*http.Cookie{user.cookie}, map[string]string{
		"X-CSRF-Token": user.csrf,
		"Origin":       "https://evil.example",
	})
	requireStatus(t, badOrigin, http.StatusForbidden)
	requireErrorCode(t, badOrigin, domain.CodePermissionDenied)

	// Valid CSRF + Origin updates profile fields.
	goodPatch := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"name":        "Franklin",
		"bio":         "hello",
		"avatar_bg":   "#146C2E",
		"avatar_text": "FK",
		"preferences": map[string]any{"theme": "dark", "compact": true},
	}, []*http.Cookie{user.cookie}, map[string]string{
		"X-CSRF-Token": user.csrf,
		"Origin":       "http://example.com",
	})
	requireStatus(t, goodPatch, http.StatusOK)
	updated := dataMap(t, goodPatch)
	if updated["name"] != "Franklin" || updated["bio"] != "hello" || updated["avatar_bg"] != "#146C2E" || updated["avatar_text"] != "FK" {
		t.Fatalf("profile not updated: %v", updated)
	}
	prefs, ok := updated["preferences"].(map[string]any)
	if !ok || prefs["theme"] != "dark" || prefs["compact"] != true {
		t.Fatalf("preferences not updated: %v", updated["preferences"])
	}
	unknownField := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{"unknown": 1}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, unknownField, http.StatusBadRequest)
	requireErrorCode(t, unknownField, domain.CodeInvalidArgument)

	for _, body := range []map[string]any{{}, {"current_password": "wrong", "new_password": "newpassword123"}} {
		bad := doRequest(t, env.mux, "POST", "/api/v1/auth/change-password", body, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
		requireStatus(t, bad, http.StatusBadRequest)
	}
	// Role middleware.
	env.mux.Handle("GET /test-admin", env.svc.RequireAuth(env.svc.RequireRole(domain.RoleAdmin)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))))
	forbiddenRole := doRequest(t, env.mux, http.MethodGet, "/test-admin", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, forbiddenRole, http.StatusForbidden)
	requireErrorCode(t, forbiddenRole, domain.CodePermissionDenied)
	if _, err := env.database.Exec(ctx, `UPDATE users SET role = 'admin' WHERE id = ?`, user.id); err != nil {
		t.Fatalf("set admin: %v", err)
	}
	allowedRole := doRequest(t, env.mux, http.MethodGet, "/test-admin", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, allowedRole, http.StatusOK)
	if _, err := env.database.Exec(ctx, `UPDATE users SET role = 'user' WHERE id = ?`, user.id); err != nil {
		t.Fatalf("reset role: %v", err)
	}

	// Create a second session for the same user.
	loginResp2, _ := login(t, env, "frank@example.com", "password123", false)
	requireStatus(t, loginResp2, http.StatusOK)
	otherCookie := sessionCookie(t, loginResp2)
	var sessionCount int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM sessions WHERE user_id = ? AND revoked_at IS NULL`, user.id).Scan(&sessionCount); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessionCount != 2 {
		t.Fatalf("session count = %d, want 2", sessionCount)
	}

	// Password change validations.
	missingCurrent := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{"new_password": "newpassword123"}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, missingCurrent, http.StatusBadRequest)
	requireFieldError(t, missingCurrent, "current_password")
	shortNew := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"current_password": "password123",
		"new_password":     "short",
	}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, shortNew, http.StatusBadRequest)
	requireFieldError(t, shortNew, "new_password")
	wrongCurrent := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"current_password": "not-my-password",
		"new_password":     "newpassword123",
	}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, wrongCurrent, http.StatusBadRequest)
	requireFieldError(t, wrongCurrent, "current_password")

	changeResp := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"current_password": "password123",
		"new_password":     "newpassword123",
	}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, changeResp, http.StatusOK)
	changeUser := dataMap(t, changeResp)
	if changeUser["id"] != user.id {
		t.Fatalf("unexpected user id after password change")
	}
	// Other session revoked, current session remains valid.
	otherMe := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{otherCookie}, nil)
	requireStatus(t, otherMe, http.StatusUnauthorized)
	currentMe := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, currentMe, http.StatusOK)
	oldLogin, _ := login(t, env, "frank@example.com", "password123", false)
	requireStatus(t, oldLogin, http.StatusUnauthorized)
	newLogin, _ := login(t, env, "frank@example.com", "newpassword123", false)
	requireStatus(t, newLogin, http.StatusOK)

	changedAgain := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/change-password", map[string]any{
		"current_password": "newpassword123",
		"new_password":     "thirdpassword456",
	}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, changedAgain, http.StatusOK)
	afterPost, _ := login(t, env, "frank@example.com", "thirdpassword456", false)
	requireStatus(t, afterPost, http.StatusOK)

	var auditCount int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'auth.password_change' AND actor_id = ?`, user.id).Scan(&auditCount); err != nil {
		t.Fatalf("query password audit: %v", err)
	}
	if auditCount < 1 {
		t.Fatalf("password change audit missing")
	}
}

func TestSessionsListAndRevocation(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "grace@example.com", "Grace", "password123")
	login2, _ := login(t, env, "grace@example.com", "password123", true)
	requireStatus(t, login2, http.StatusOK)
	cookie2 := sessionCookie(t, login2)
	login3, _ := login(t, env, "grace@example.com", "password123", false)
	requireStatus(t, login3, http.StatusOK)
	cookie3 := sessionCookie(t, login3)

	ctx := context.Background()
	var session1ID, session2ID, session3ID string
	for token, dst := range map[string]*string{
		user.cookie.Value: &session1ID,
		cookie2.Value:     &session2ID,
		cookie3.Value:     &session3ID,
	} {
		if err := env.database.QueryRow(ctx, `SELECT id FROM sessions WHERE token_hash = ?`, sha256Hex(token)).Scan(dst); err != nil {
			t.Fatalf("query session id: %v", err)
		}
	}

	listResp := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/sessions", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, listResp, http.StatusOK)
	list := dataList(t, listResp)
	if len(list) != 3 {
		t.Fatalf("session list len = %d, want 3; body=%s", len(list), string(listResp.raw))
	}
	currentCount := 0
	foundCurrent := false
	for _, item := range list {
		m := item.(map[string]any)
		if m["id"] == session1ID && m["current"] == true {
			foundCurrent = true
			if m["ip_masked"] != "192.168.1.*" {
				t.Fatalf("ip not masked: %v", m["ip_masked"])
			}
		}
		if m["current"] == true {
			currentCount++
		}
	}
	if !foundCurrent || currentCount != 1 {
		t.Fatalf("current session flags wrong: currentCount=%d found=%v", currentCount, foundCurrent)
	}

	// Revoke another owned session.
	revokeResp := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/sessions/"+session2ID, nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, revokeResp, http.StatusNoContent)
	revokedMe := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{cookie2}, nil)
	requireStatus(t, revokedMe, http.StatusUnauthorized)
	listAfter := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/sessions", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, listAfter, http.StatusOK)
	if len(dataList(t, listAfter)) != 2 {
		t.Fatalf("session list len after revoke != 2")
	}

	// Not owned session returns 404.
	otherUser := register(t, env, "heidi@example.com", "Heidi", "password123")
	var otherSessionID string
	if err := env.database.QueryRow(ctx, `SELECT id FROM sessions WHERE token_hash = ?`, sha256Hex(otherUser.cookie.Value)).Scan(&otherSessionID); err != nil {
		t.Fatalf("query other session: %v", err)
	}
	notOwned := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/sessions/"+otherSessionID, nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, notOwned, http.StatusNotFound)
	requireErrorCode(t, notOwned, domain.CodeResourceNotFound)
	otherMe := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{otherUser.cookie}, nil)
	requireStatus(t, otherMe, http.StatusOK)

	missing := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/sessions/does-not-exist", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, missing, http.StatusNotFound)

	// Logout revokes current session and expires cookie.
	logoutResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/logout", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, logoutResp, http.StatusNoContent)
	cleared := findCookie(logoutResp.cookies, SessionCookieName)
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("session cookie not expired on logout: %+v", cleared)
	}
	afterLogout := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, afterLogout, http.StatusUnauthorized)
	_ = session3ID

	var logoutAudit int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'auth.logout' AND actor_id = ?`, user.id).Scan(&logoutAudit); err != nil {
		t.Fatalf("query logout audit: %v", err)
	}
	if logoutAudit != 1 {
		t.Fatalf("logout audit count = %d, want 1", logoutAudit)
	}
}

func TestIdentityUnlinkProtection(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "ivan@example.com", "Ivan", "password123")
	ctx := context.Background()
	nowStr := formatTime(time.Now())

	insertIdentity := func(id, userID, subject string) {
		t.Helper()
		if _, err := env.database.Exec(ctx, `
			INSERT INTO user_identities (id, user_id, provider_key, issuer, subject, email, email_verified, tenant_id, display_name, created_at, updated_at)
			VALUES (?, ?, 'google', 'https://accounts.google.com', ?, ?, 1, '', 'Ivan', ?, ?)
		`, id, userID, subject, user.email, nowStr, nowStr); err != nil {
			t.Fatalf("insert identity: %v", err)
		}
	}

	insertIdentity("idn-1", user.id, "sub-1")
	meResp := doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{user.cookie}, nil)
	requireStatus(t, meResp, http.StatusOK)
	meData := dataMap(t, meResp)
	ids, ok := meData["identities"].([]any)
	if !ok || len(ids) != 1 {
		t.Fatalf("identities = %v, want 1", meData["identities"])
	}
	identMap := ids[0].(map[string]any)
	if identMap["id"] != "idn-1" || identMap["provider_key"] != "google" || identMap["email_verified"] != true {
		t.Fatalf("unexpected identity DTO: %v", identMap)
	}

	// Password still exists, so unlinking the only identity is allowed.
	unlinkResp := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/identities/idn-1", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, unlinkResp, http.StatusNoContent)
	var remaining int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM user_identities WHERE id = 'idn-1'`).Scan(&remaining); err != nil {
		t.Fatalf("count identities: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("identity not deleted")
	}

	// OAuth-only user cannot unlink the last identity.
	oauthUser := register(t, env, "judy@example.com", "Judy", "password123")
	if _, err := env.database.Exec(ctx, `UPDATE users SET password_hash = '' WHERE id = ?`, oauthUser.id); err != nil {
		t.Fatalf("clear password hash: %v", err)
	}
	insertIdentity("idn-2", oauthUser.id, "sub-2")
	insertIdentity("idn-3", oauthUser.id, "sub-3")

	// Unlinking other user's identity returns 404.
	notOwned := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/identities/idn-2", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, notOwned, http.StatusNotFound)

	first := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/identities/idn-2", nil, []*http.Cookie{oauthUser.cookie}, map[string]string{"X-CSRF-Token": oauthUser.csrf})
	requireStatus(t, first, http.StatusNoContent)
	last := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/identities/idn-3", nil, []*http.Cookie{oauthUser.cookie}, map[string]string{"X-CSRF-Token": oauthUser.csrf})
	requireStatus(t, last, http.StatusConflict)
	requireErrorCode(t, last, domain.CodeInvalidArgument)
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM user_identities WHERE id = 'idn-3'`).Scan(&remaining); err != nil {
		t.Fatalf("count last identity: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("last identity was deleted")
	}

	// Sensitive identity unlink requires recent re-authentication.
	insertIdentity("idn-4", user.id, "sub-4")
	staleAuthAt := formatTime(time.Now().Add(-20 * time.Minute))
	if _, err := env.database.Exec(ctx, `UPDATE sessions SET last_auth_at = ? WHERE token_hash = ?`, staleAuthAt, sha256Hex(user.cookie.Value)); err != nil {
		t.Fatalf("age session last_auth_at: %v", err)
	}
	stale := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/identities/idn-4", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, stale, http.StatusForbidden)
	staleErr := requireErrorCode(t, stale, domain.CodePermissionDenied)
	if staleErr["message"] != "请重新验证身份后再解绑外部登录方式" {
		t.Fatalf("stale unlink message = %v", staleErr["message"])
	}
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM user_identities WHERE id = 'idn-4'`).Scan(&remaining); err != nil {
		t.Fatalf("count protected identity: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("stale-auth unlink deleted identity")
	}
	if _, err := env.database.Exec(ctx, `UPDATE sessions SET last_auth_at = ? WHERE token_hash = ?`, formatTime(time.Now()), sha256Hex(user.cookie.Value)); err != nil {
		t.Fatalf("refresh session last_auth_at: %v", err)
	}
	unlinkAgain := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/identities/idn-4", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, unlinkAgain, http.StatusNoContent)

	var auditCount int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'auth.identity_unlink'`).Scan(&auditCount); err != nil {
		t.Fatalf("query identity audit: %v", err)
	}
	if auditCount < 2 {
		t.Fatalf("identity unlink audit count = %d, want >= 2", auditCount)
	}
}

func TestPublicAuthOriginProtection(t *testing.T) {
	env := newTestEnv(t, nil)
	regBody := map[string]any{"email": "origin@example.com", "name": "Origin", "password": "password123"}
	blockedReg := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/register", regBody, nil, map[string]string{"Origin": "https://evil.example"})
	requireStatus(t, blockedReg, http.StatusForbidden)
	requireErrorCode(t, blockedReg, domain.CodePermissionDenied)

	allowedReg := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/register", regBody, nil, map[string]string{"Origin": "http://example.com"})
	requireStatus(t, allowedReg, http.StatusCreated)

	loginBody := map[string]any{"email": "origin@example.com", "password": "password123"}
	blockedLogin := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", loginBody, nil, map[string]string{"Origin": "https://evil.example"})
	requireStatus(t, blockedLogin, http.StatusForbidden)
	requireErrorCode(t, blockedLogin, domain.CodePermissionDenied)

	allowedLogin := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", loginBody, nil, map[string]string{"Origin": "http://example.com"})
	requireStatus(t, allowedLogin, http.StatusOK)
}

func TestQuotaConcurrentReservationRaceAndAccounting(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "kate@example.com", "Kate", "password123")
	ctx := context.Background()
	if _, err := env.database.Exec(ctx, `UPDATE users SET quota_limit_bytes = 1000 WHERE id = ?`, user.id); err != nil {
		t.Fatalf("set quota limit: %v", err)
	}

	type result struct {
		op     string
		apiErr *domain.APIError
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, op := range []string{"op-a", "op-b"} {
		wg.Add(1)
		go func(operationID string) {
			defer wg.Done()
			<-start
			results <- result{op: operationID, apiErr: env.svc.ReserveQuota(ctx, user.id, operationID, 800)}
		}(op)
	}
	close(start)
	wg.Wait()
	close(results)

	var winner string
	var failures []*domain.APIError
	for r := range results {
		if r.apiErr == nil {
			if winner != "" {
				t.Fatalf("more than one reservation succeeded")
			}
			winner = r.op
		} else {
			failures = append(failures, r.apiErr)
		}
	}
	if winner == "" || len(failures) != 1 {
		t.Fatalf("race result: winner=%q failures=%d", winner, len(failures))
	}
	quotaErr := failures[0]
	if quotaErr.HTTPStatus != http.StatusConflict || quotaErr.Code != domain.CodeQuotaExceeded {
		t.Fatalf("unexpected quota error: status=%d code=%s", quotaErr.HTTPStatus, quotaErr.Code)
	}
	wantParams := map[string]string{
		"required_bytes":       "600",
		"quota_limit_bytes":    "1000",
		"quota_used_bytes":     "0",
		"quota_reserved_bytes": "800",
	}
	for k, want := range wantParams {
		got, ok := quotaErr.Params[k].(string)
		if !ok || got != want {
			t.Fatalf("quota param %s = %v (%T), want %q", k, quotaErr.Params[k], quotaErr.Params[k], want)
		}
	}

	var used, reserved int64
	if err := env.database.QueryRow(ctx, `SELECT quota_used_bytes, quota_reserved_bytes FROM users WHERE id = ?`, user.id).Scan(&used, &reserved); err != nil {
		t.Fatalf("query quota: %v", err)
	}
	if used != 0 || reserved != 800 {
		t.Fatalf("after race used=%d reserved=%d, want 0/800", used, reserved)
	}
	var resCount int
	var status string
	var resBytes int64
	loser := "op-b"
	if winner == "op-b" {
		loser = "op-a"
	}
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM quota_reservations WHERE user_id = ?`, user.id).Scan(&resCount); err != nil {
		t.Fatalf("count reservations: %v", err)
	}
	if resCount != 1 {
		t.Fatalf("reservation count = %d, want 1", resCount)
	}
	if err := env.database.QueryRow(ctx, `SELECT status, bytes FROM quota_reservations WHERE operation_id = ?`, winner).Scan(&status, &resBytes); err != nil {
		t.Fatalf("query winner reservation: %v", err)
	}
	if status != "reserved" || resBytes != 800 {
		t.Fatalf("winner reservation status=%s bytes=%d", status, resBytes)
	}

	// Idempotent reserve and conflicting reuse.
	if apiErr := env.svc.ReserveQuota(ctx, user.id, winner, 800); apiErr != nil {
		t.Fatalf("idempotent reserve failed: %v", apiErr)
	}
	conflict := env.svc.ReserveQuota(ctx, user.id, winner, 799)
	if conflict == nil || conflict.HTTPStatus != http.StatusConflict || conflict.Code != domain.CodeIdempotencyClash {
		t.Fatalf("expected idempotency conflict, got %+v", conflict)
	}
	reserved = 0
	if err := env.database.QueryRow(ctx, `SELECT quota_reserved_bytes FROM users WHERE id = ?`, user.id).Scan(&reserved); err != nil {
		t.Fatalf("query reserved: %v", err)
	}
	if reserved != 800 {
		t.Fatalf("reserved after idempotent render = %d, want 800", reserved)
	}

	if apiErr := env.svc.CommitQuota(ctx, user.id, loser, 100); apiErr == nil || apiErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 committing missing reservation, got %+v", apiErr)
	}
	if apiErr := env.svc.CommitQuota(ctx, user.id, winner, 600); apiErr != nil {
		t.Fatalf("commit failed: %v", apiErr)
	}
	if err := env.database.QueryRow(ctx, `SELECT quota_used_bytes, quota_reserved_bytes FROM users WHERE id = ?`, user.id).Scan(&used, &reserved); err != nil {
		t.Fatalf("query after commit: %v", err)
	}
	if used != 600 || reserved != 0 {
		t.Fatalf("after commit used=%d reserved=%d, want 600/0", used, reserved)
	}
	if err := env.database.QueryRow(ctx, `SELECT status FROM quota_reservations WHERE operation_id = ?`, winner).Scan(&status); err != nil {
		t.Fatalf("query committed status: %v", err)
	}
	if status != "committed" {
		t.Fatalf("reservation status = %s, want committed", status)
	}
	if apiErr := env.svc.CommitQuota(ctx, user.id, winner, 600); apiErr != nil {
		t.Fatalf("idempotent commit failed: %v", apiErr)
	}
	if err := env.database.QueryRow(ctx, `SELECT quota_used_bytes, quota_reserved_bytes FROM users WHERE id = ?`, user.id).Scan(&used, &reserved); err != nil {
		t.Fatalf("query re-commit: %v", err)
	}
	if used != 600 || reserved != 0 {
		t.Fatalf("idempotent commit changed accounting: used=%d reserved=%d", used, reserved)
	}

	// Reserve/release lifecycle is idempotent.
	if apiErr := env.svc.ReserveQuota(ctx, user.id, "op-release", 100); apiErr != nil {
		t.Fatalf("reserve for release failed: %v", apiErr)
	}
	if apiErr := env.svc.ReleaseQuota(ctx, user.id, "op-release"); apiErr != nil {
		t.Fatalf("release failed: %v", apiErr)
	}
	if apiErr := env.svc.ReleaseQuota(ctx, user.id, "op-release"); apiErr != nil {
		t.Fatalf("idempotent release failed: %v", apiErr)
	}
	if err := env.database.QueryRow(ctx, `SELECT quota_used_bytes, quota_reserved_bytes FROM users WHERE id = ?`, user.id).Scan(&used, &reserved); err != nil {
		t.Fatalf("query after release: %v", err)
	}
	if used != 600 || reserved != 0 {
		t.Fatalf("after release used=%d reserved=%d, want 600/0", used, reserved)
	}
	if err := env.database.QueryRow(ctx, `SELECT status FROM quota_reservations WHERE operation_id = 'op-release'`).Scan(&status); err != nil {
		t.Fatalf("query released status: %v", err)
	}
	if status != "released" {
		t.Fatalf("release status = %s, want released", status)
	}

	// AdjustUsedQuota: positive respects limit/used/reserved; negative clamps at zero.
	if apiErr := env.svc.AdjustUsedQuota(ctx, user.id, 300); apiErr != nil {
		t.Fatalf("adjust +300 failed: %v", apiErr)
	}
	over := env.svc.AdjustUsedQuota(ctx, user.id, 200)
	if over == nil || over.HTTPStatus != http.StatusConflict || over.Code != domain.CodeQuotaExceeded {
		t.Fatalf("expected quota exceeded on adjust, got %+v", over)
	}
	if got, _ := over.Params["required_bytes"].(string); got != "100" {
		t.Fatalf("adjust shortfall = %q, want 100", got)
	}
	if apiErr := env.svc.ReserveQuota(ctx, user.id, "op-q", 100); apiErr != nil {
		t.Fatalf("reserve op-q failed: %v", apiErr)
	}
	overReserved := env.svc.AdjustUsedQuota(ctx, user.id, 1)
	if overReserved == nil || overReserved.HTTPStatus != http.StatusConflict || overReserved.Code != domain.CodeQuotaExceeded {
		t.Fatalf("expected quota exceeded with reserved bytes, got %+v", overReserved)
	}
	if apiErr := env.svc.AdjustUsedQuota(ctx, user.id, -200); apiErr != nil {
		t.Fatalf("adjust -200 failed: %v", apiErr)
	}
	if apiErr := env.svc.AdjustUsedQuota(ctx, user.id, -100000); apiErr != nil {
		t.Fatalf("adjust negative clamp failed: %v", apiErr)
	}
	if err := env.database.QueryRow(ctx, `SELECT quota_used_bytes, quota_reserved_bytes FROM users WHERE id = ?`, user.id).Scan(&used, &reserved); err != nil {
		t.Fatalf("query after adjust: %v", err)
	}
	if used != 0 || reserved != 100 {
		t.Fatalf("after adjust used=%d reserved=%d, want 0/100", used, reserved)
	}
	if apiErr := env.svc.ReleaseQuota(ctx, user.id, "op-q"); apiErr != nil {
		t.Fatalf("release op-q failed: %v", apiErr)
	}

	// Update quota limit so reserve rejects when shortfall params are formatted strings.
	if _, err := env.database.Exec(ctx, `UPDATE users SET quota_limit_bytes = 0 WHERE id = ?`, user.id); err != nil {
		t.Fatalf("set zero quota: %v", err)
	}
	empty := env.svc.ReserveQuota(ctx, user.id, "op-zero", 5)
	if empty == nil || empty.Code != domain.CodeQuotaExceeded {
		t.Fatalf("expected quota exceeded at zero limit, got %+v", empty)
	}
	if got, _ := empty.Params["required_bytes"].(string); got != "5" {
		t.Fatalf("zero-limit required_bytes = %q, want 5", got)
	}
}

func TestPreferenceMergeAndLoginSync(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "preferences@test.local", "Test", "valid-password")
	patch := func(prefs map[string]any, want int) {
		t.Helper()
		res := doRequest(t, env.mux, "PATCH", "/api/v1/auth/me", map[string]any{"preferences": prefs}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
		requireStatus(t, res, want)
		if want == 400 {
			requireErrorCode(t, res, domain.CodeInvalidArgument)
		}
	}
	patch(map[string]any{"theme": "system", "density": "compact", "shape": "standard", "seed": "sage", "rail_mode": true, "notifications": map[string]bool{"uploadDone": true}}, 200)
	patch(map[string]any{"default_view": "list", "default_sort": "name", "default_direction": "asc", "page_size": 25, "upload_slots": 1, "minimize_uploads": true, "download_mode": "browser", "share_days": 30, "share_code": true, "share_preview": true, "share_download": false, "show_details": false}, 200)
	patch(map[string]any{"theme": "dark"}, 200)
	patch(map[string]any{"page_size": 500, "share_days": 1}, 400)
	patch(map[string]any{"upload_slots": 0}, 400)
	patch(map[string]any{"download_mode": "unknown"}, 400)
	patch(map[string]any{"default_sort": "bogus"}, 400)
	patch(map[string]any{"share_code": "true"}, 400)
	patch(map[string]any{"theme": "auto"}, 400)
	patch(map[string]any{"role": "admin"}, 400)
	patch(map[string]any{"rail_mode": "true"}, 400)
	other, _ := login(t, env, "preferences@test.local", "valid-password", false)
	requireStatus(t, other, 200)
	me := doRequest(t, env.mux, "GET", "/api/v1/auth/me", nil, []*http.Cookie{sessionCookie(t, other)}, nil)
	requireStatus(t, me, 200)
	prefs := dataMap(t, me)["user"].(map[string]any)["preferences"].(map[string]any)
	if prefs["page_size"] != 25.0 || prefs["share_days"] != 30.0 || prefs["share_download"] != false || prefs["upload_slots"] != 1.0 || prefs["download_mode"] != "browser" || prefs["default_view"] != "list" {
		t.Fatal("file or share defaults were lost")
	}
	if prefs["theme"] != "dark" || prefs["seed"] != "sage" || prefs["shape"] != "standard" || prefs["density"] != "compact" || prefs["rail_mode"] != true || prefs["notifications"].(map[string]any)["uploadDone"] != true {
		t.Fatal("preference merge not persisted")
	}
}
