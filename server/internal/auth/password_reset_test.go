package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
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

type capturedResetMail struct {
	policy   db.RegistrationPolicy
	password string
	email    string
	url      string
	token    string
}

type passwordResetEnv struct {
	*testEnv
	mu         sync.Mutex
	now        time.Time
	sent       []capturedResetMail
	failedURLs []string
	sendErr    error
}

func newPasswordResetEnv(t *testing.T, configureSMTP bool) *passwordResetEnv {
	t.Helper()
	sum := sha256.Sum256([]byte("password-reset-isolated-test-key"))
	cfg := &config.Config{
		Env:                   "development",
		DataDir:               t.TempDir(),
		DatabaseURL:           ":memory:",
		BaseURL:               "https://pan.example.test/",
		AllowedOrigins:        []string{"https://pan.example.test", "http://localhost:5183"},
		CookieSecure:          false,
		CookieSameSite:        "lax",
		SessionSecret:         sum[:],
		CursorSecret:          sum[:],
		MasterKeys:            map[string][]byte{"v1": sum[:]},
		ActiveKeyVer:          "v1",
		SessionIdleTTL:        30 * time.Minute,
		SessionAbsoluteTTL:    12 * time.Hour,
		SessionRememberTTL:    7 * 24 * time.Hour,
		MaxUploadBytes:        5 * 1024 * 1024 * 1024,
		TrashRetentionDays:    30,
		AdminEmail:            "admin@example.test",
		AdminPassword:         "Admin#12345",
		AdminPasswordExplicit: true,
		FeatureDefaultsLoaded: true,
		Features: config.FeatureFlags{
			RegistrationEnabled: true,
		},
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
	env := &passwordResetEnv{
		testEnv: &testEnv{t: t, database: database, cfg: cfg, svc: svc, mux: http.NewServeMux()},
		now:     time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
	}
	svc.now = func() time.Time {
		env.mu.Lock()
		defer env.mu.Unlock()
		return env.now
	}
	svc.sendReset = func(_ context.Context, policy db.RegistrationPolicy, password, email, resetURL string) error {
		env.mu.Lock()
		defer env.mu.Unlock()
		if env.sendErr != nil {
			env.failedURLs = append(env.failedURLs, resetURL)
			return env.sendErr
		}
		_, token, _ := strings.Cut(resetURL, "/login#reset=")
		env.sent = append(env.sent, capturedResetMail{
			policy:   policy,
			password: password,
			email:    email,
			url:      resetURL,
			token:    token,
		})
		return nil
	}
	svc.RegisterRoutes(env.mux)
	if configureSMTP {
		env.saveSMTP(db.RegistrationPolicy{
			Allow:    []string{},
			Deny:     []string{},
			Host:     "smtp.example.test",
			Port:     587,
			From:     "noreply@example.test",
			Username: "mailer",
		}, "smtp-secret-value")
	}
	return env
}

func (e *passwordResetEnv) saveSMTP(policy db.RegistrationPolicy, plainPassword string) {
	e.t.Helper()
	cfg := db.RegistrationConfig{RegistrationPolicy: policy}
	if plainPassword != "" {
		enc, err := e.cfg.Seal(plainPassword, db.RegistrationKey)
		if err != nil {
			e.t.Fatalf("seal smtp password: %v", err)
		}
		cfg.PasswordEnc = enc
	}
	err := e.database.WithTx(context.Background(), func(tx *db.Tx) error {
		return db.PutSetting(context.Background(), tx, db.RegistrationKey, cfg, "usr-admin", domain.NowUTC())
	})
	if err != nil {
		e.t.Fatalf("put registration smtp setting: %v", err)
	}
}

func (e *passwordResetEnv) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

func (e *passwordResetEnv) lastMail() capturedResetMail {
	e.t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.sent) == 0 {
		e.t.Fatal("expected at least one reset email")
	}
	return e.sent[len(e.sent)-1]
}

func (e *passwordResetEnv) sentCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.sent)
}

func (e *passwordResetEnv) post(path string, body any, ip, host string, headers map[string]string) testResponse {
	e.t.Helper()
	var buf []byte
	if body != nil {
		var err error
		buf, err = json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(buf))
	if ip == "" {
		ip = "198.51.100.10:12345"
	}
	req.RemoteAddr = ip
	if host != "" {
		req.Host = host
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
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

func TestPasswordResetSuccessURLRevokeSessionsAndSecrecy(t *testing.T) {
	env := newPasswordResetEnv(t, true)
	alice := register(t, env.testEnv, "alice@example.com", "Alice", "old-pass-123")
	bob := register(t, env.testEnv, "bob@example.com", "Bob", "bob-pass-123")

	// Disable public registration and deny alice's domain in registration policy:
	// password reset must still work for existing active local-password accounts.
	env.cfg.Features.RegistrationEnabled = false
	env.saveSMTP(db.RegistrationPolicy{
		Allow:    []string{},
		Deny:     []string{"example.com"},
		Host:     "smtp.example.test",
		Port:     587,
		From:     "noreply@example.test",
		Username: "mailer",
	}, "smtp-secret-value")

	// Second login session + parked multi-account session for alice.
	login2, _ := login(t, env.testEnv, alice.email, "old-pass-123", false)
	requireStatus(t, login2, http.StatusOK)
	aliceCookie2 := sessionCookie(t, login2)

	addResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/accounts/login",
		map[string]string{"email": bob.email, "password": "bob-pass-123"},
		[]*http.Cookie{alice.cookie},
		map[string]string{"X-CSRF-Token": alice.csrf},
	)
	requireStatus(t, addResp, http.StatusOK)
	deviceCookie := findCookie(addResp.cookies, accountCookie)
	bobActiveCookie := sessionCookie(t, addResp)
	bobActiveCSRF := dataMap(t, addResp)["csrf_token"].(string)
	accounts := dataList(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/accounts", nil, []*http.Cookie{bobActiveCookie, deviceCookie}, nil))
	if len(accounts) != 2 {
		t.Fatalf("expected 2 device accounts, got %v", accounts)
	}
	parkedAliceID := accounts[1].(map[string]any)["id"].(string)

	// Spoof Host and X-Forwarded-Host; reset URL must come strictly from cfg.BaseURL.
	reqResp := env.post("/api/v1/auth/password-reset/request",
		map[string]string{"email": "  Alice@Example.COM  "},
		"198.51.100.11:1000",
		"evil.attacker.invalid",
		map[string]string{
			"Origin":           "https://pan.example.test",
			"X-Forwarded-Host": "evil.attacker.invalid",
		},
	)
	requireStatus(t, reqResp, http.StatusNoContent)
	if len(reqResp.raw) != 0 {
		t.Fatalf("expected empty 204 body, got %q", string(reqResp.raw))
	}
	if len(reqResp.cookies) != 0 {
		t.Fatalf("expected no cookies on request, got %v", reqResp.cookies)
	}

	mail := env.lastMail()
	if mail.email != "alice@example.com" || mail.password != "smtp-secret-value" || mail.policy.Host != "smtp.example.test" {
		t.Fatalf("unexpected mail payload: %+v", mail)
	}
	if !strings.HasPrefix(mail.url, "https://pan.example.test/login#reset=") || strings.Contains(mail.url, "evil.attacker.invalid") {
		t.Fatalf("unexpected reset URL: %s", mail.url)
	}
	if len(mail.token) != 64 {
		t.Fatalf("expected 64-char hex token, got len=%d", len(mail.token))
	}

	// Database must store only the SHA-256 hash, never plaintext token.
	ctx := context.Background()
	var storedHash string
	if err := env.database.QueryRow(ctx, `SELECT token_hash FROM password_reset_tokens WHERE user_id = ?`, alice.id).Scan(&storedHash); err != nil {
		t.Fatalf("query stored token: %v", err)
	}
	if storedHash != hashToken(mail.token) || storedHash == mail.token {
		t.Fatalf("token not hashed properly: got %q", storedHash)
	}

	// Short password must fail without consuming the valid token.
	shortResp := env.post("/api/v1/auth/password-reset/confirm",
		map[string]string{"token": mail.token, "password": "密码12345"},
		"198.51.100.11:1001", "", map[string]string{"Origin": "https://pan.example.test"},
	)
	requireStatus(t, shortResp, http.StatusBadRequest)
	requireErrorCode(t, shortResp, domain.CodeInvalidArgument)
	requireFieldError(t, shortResp, "password")

	// Confirm reset succeeds with 204, empty body, and no session cookie (no auto-login).
	confirmResp := env.post("/api/v1/auth/password-reset/confirm",
		map[string]string{"token": mail.token, "password": "new-secure-pass-456"},
		"198.51.100.11:1002", "", map[string]string{"Origin": "https://pan.example.test"},
	)
	requireStatus(t, confirmResp, http.StatusNoContent)
	if len(confirmResp.raw) != 0 {
		t.Fatalf("expected empty 204 body, got %q", string(confirmResp.raw))
	}
	if len(confirmResp.cookies) != 0 {
		t.Fatalf("password reset must not auto-login or set cookies, got %v", confirmResp.cookies)
	}

	// Replay of consumed token must fail.
	replayResp := env.post("/api/v1/auth/password-reset/confirm",
		map[string]string{"token": mail.token, "password": "another-pass-789"},
		"198.51.100.11:1003", "", map[string]string{"Origin": "https://pan.example.test"},
	)
	requireStatus(t, replayResp, http.StatusBadRequest)
	requireErrorCode(t, replayResp, domain.CodeInvalidArgument)
	requireFieldError(t, replayResp, "token")

	// All alice sessions (active and parked) must be revoked.
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{aliceCookie2}, nil), http.StatusUnauthorized)
	requireStatus(t, doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/accounts/"+parkedAliceID+"/switch", nil, []*http.Cookie{bobActiveCookie, deviceCookie}, map[string]string{"X-CSRF-Token": bobActiveCSRF}), http.StatusNotFound)

	// Bob's session must remain active.
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{bobActiveCookie}, nil), http.StatusOK)

	// Old password fails; new password logs in.
	oldLogin, _ := login(t, env.testEnv, alice.email, "old-pass-123", false)
	requireStatus(t, oldLogin, http.StatusUnauthorized)
	newLogin, _ := login(t, env.testEnv, alice.email, "new-secure-pass-456", false)
	requireStatus(t, newLogin, http.StatusOK)

	// Plaintext token and password must never appear in audit logs.
	var leaked int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE details_json LIKE ? OR details_json LIKE ? OR target_id = ?`,
		"%"+mail.token+"%", "%new-secure-pass-456%", mail.token).Scan(&leaked); err != nil {
		t.Fatalf("query audit logs: %v", err)
	}
	if leaked != 0 {
		t.Fatalf("found %d audit rows leaking secret", leaked)
	}
}

func TestPasswordResetExpiryAndReplacement(t *testing.T) {
	env := newPasswordResetEnv(t, true)
	user := register(t, env.testEnv, "expiry@example.com", "Expiry", "initial-pass-123")

	// Request 1 -> Request 2: new link invalidates old link.
	requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.20:1000", "", nil), http.StatusNoContent)
	token1 := env.lastMail().token
	requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.20:1001", "", nil), http.StatusNoContent)
	token2 := env.lastMail().token
	if token1 == token2 {
		t.Fatal("expected distinct tokens on consecutive requests")
	}
	oldResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token1, "password": "updated-pass-123"}, "198.51.100.20:1002", "", nil)
	requireStatus(t, oldResp, http.StatusBadRequest)
	requireFieldError(t, oldResp, "token")

	// Exact 15-minute expiry boundary rejects token2.
	env.advance(15 * time.Minute)
	expResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token2, "password": "updated-pass-123"}, "198.51.100.20:1003", "", nil)
	requireStatus(t, expResp, http.StatusBadRequest)
	requireFieldError(t, expResp, "token")
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{user.cookie}, nil), http.StatusOK)

	// Token valid at 14m59s succeeds.
	requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.21:1000", "", nil), http.StatusNoContent)
	token3 := env.lastMail().token
	env.advance(14*time.Minute + 59*time.Second)
	requireStatus(t, env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token3, "password": "updated-pass-123"}, "198.51.100.21:1001", "", nil), http.StatusNoContent)
}

func TestPasswordResetPreserves2FA(t *testing.T) {
	env := newPasswordResetEnv(t, true)
	user := register(t, env.testEnv, "mfa@example.com", "MFA User", "mfa-old-pass-123")

	setupResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/2fa/setup", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, setupResp, http.StatusOK)
	secret := dataMap(t, setupResp)["secret"].(string)
	key, err := base32.StdEncoding.DecodeString(secret)
	if err != nil {
		t.Fatalf("decode totp secret: %v", err)
	}
	code := totpCode(key, time.Now().Unix()/30)
	verifyResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/2fa/verify", map[string]string{"code": code}, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, verifyResp, http.StatusOK)

	requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.30:1000", "", nil), http.StatusNoContent)
	token := env.lastMail().token
	requireStatus(t, env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token, "password": "mfa-new-pass-456"}, "198.51.100.30:1001", "", nil), http.StatusNoContent)

	// Old session revoked; 2FA still required for login with new password.
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{user.cookie}, nil), http.StatusUnauthorized)
	noCodeResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "mfa-new-pass-456",
	}, nil, nil)
	requireStatus(t, noCodeResp, http.StatusUnauthorized)
	requireErrorCode(t, noCodeResp, "MFA_REQUIRED")

	freshCode := totpCode(key, time.Now().Unix()/30)
	withCodeResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":     user.email,
		"password":  "mfa-new-pass-456",
		"totp_code": freshCode,
	}, nil, nil)
	requireStatus(t, withCodeResp, http.StatusOK)
	if dataMap(t, withCodeResp)["user"].(map[string]any)["two_fa_enabled"] != true {
		t.Fatal("expected two_fa_enabled to stay true after password reset")
	}
}

func TestPasswordResetInvalidatedByExternalChanges(t *testing.T) {
	ctx := context.Background()

	t.Run("normal password change invalidates token", func(t *testing.T) {
		env := newPasswordResetEnv(t, true)
		user := register(t, env.testEnv, "selfchange@example.com", "Self", "pass-one-123")
		requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.40:1000", "", nil), http.StatusNoContent)
		token := env.lastMail().token

		changeResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/change-password",
			map[string]string{"current_password": "pass-one-123", "new_password": "pass-two-456"},
			[]*http.Cookie{user.cookie},
			map[string]string{"X-CSRF-Token": user.csrf},
		)
		requireStatus(t, changeResp, http.StatusOK)

		confirmResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token, "password": "pass-three-789"}, "198.51.100.40:1001", "", nil)
		requireStatus(t, confirmResp, http.StatusBadRequest)
		requireFieldError(t, confirmResp, "token")
	})

	t.Run("admin password reset invalidates token", func(t *testing.T) {
		env := newPasswordResetEnv(t, true)
		user := register(t, env.testEnv, "adminreset@example.com", "Managed", "pass-one-123")
		requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.41:1000", "", nil), http.StatusNoContent)
		token := env.lastMail().token

		adminHash, err := HashPassword("admin-set-pass-456")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.database.Exec(ctx, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, adminHash, domain.NowUTC(), user.id); err != nil {
			t.Fatal(err)
		}

		confirmResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token, "password": "pass-three-789"}, "198.51.100.41:1001", "", nil)
		requireStatus(t, confirmResp, http.StatusBadRequest)
		requireFieldError(t, confirmResp, "token")
	})

	t.Run("email change invalidates token", func(t *testing.T) {
		env := newPasswordResetEnv(t, true)
		user := register(t, env.testEnv, "oldmail@example.com", "Mail", "pass-one-123")
		requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.42:1000", "", nil), http.StatusNoContent)
		token := env.lastMail().token

		if _, err := env.database.Exec(ctx, `UPDATE users SET email = ?, updated_at = ? WHERE id = ?`, "newmail@example.com", domain.NowUTC(), user.id); err != nil {
			t.Fatal(err)
		}

		confirmResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token, "password": "pass-three-789"}, "198.51.100.42:1001", "", nil)
		requireStatus(t, confirmResp, http.StatusBadRequest)
		requireFieldError(t, confirmResp, "token")
	})

	t.Run("disabling user invalidates token even after re-enabling", func(t *testing.T) {
		env := newPasswordResetEnv(t, true)
		user := register(t, env.testEnv, "suspend@example.com", "Suspend", "pass-one-123")
		requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.43:1000", "", nil), http.StatusNoContent)
		token := env.lastMail().token

		if _, err := env.database.Exec(ctx, `UPDATE users SET status = 'disabled', updated_at = ? WHERE id = ?`, domain.NowUTC(), user.id); err != nil {
			t.Fatal(err)
		}
		if _, err := env.database.Exec(ctx, `UPDATE users SET status = 'active', updated_at = ? WHERE id = ?`, domain.NowUTC(), user.id); err != nil {
			t.Fatal(err)
		}

		confirmResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token, "password": "pass-three-789"}, "198.51.100.43:1001", "", nil)
		requireStatus(t, confirmResp, http.StatusBadRequest)
		requireFieldError(t, confirmResp, "token")
	})

	t.Run("unrelated profile update preserves token", func(t *testing.T) {
		env := newPasswordResetEnv(t, true)
		user := register(t, env.testEnv, "profile@example.com", "Profile", "pass-one-123")
		requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.44:1000", "", nil), http.StatusNoContent)
		token := env.lastMail().token

		patchResp := doRequest(t, env.mux, http.MethodPatch, "/api/v1/auth/me",
			map[string]string{"name": "Renamed Profile"},
			[]*http.Cookie{user.cookie},
			map[string]string{"X-CSRF-Token": user.csrf},
		)
		requireStatus(t, patchResp, http.StatusOK)

		requireStatus(t, env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token, "password": "pass-three-789"}, "198.51.100.44:1001", "", nil), http.StatusNoContent)
	})
}

func TestPasswordResetUserIsolationAndConcurrency(t *testing.T) {
	env := newPasswordResetEnv(t, true)
	u1 := register(t, env.testEnv, "iso1@example.com", "User One", "u1-old-pass-123")
	u2 := register(t, env.testEnv, "iso2@example.com", "User Two", "u2-old-pass-123")

	requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": u1.email}, "198.51.100.50:1000", "", nil), http.StatusNoContent)
	token1 := env.lastMail().token
	requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": u2.email}, "198.51.100.51:1000", "", nil), http.StatusNoContent)
	token2 := env.lastMail().token

	// Concurrent confirm against token1 must allow exactly one winner.
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		okCount int
		errCnt  int
	)
	for i := range 4 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			resp := env.post("/api/v1/auth/password-reset/confirm",
				map[string]string{"token": token1, "password": "u1-new-pass-456"},
				"198.51.100.52:1000", "", nil,
			)
			mu.Lock()
			defer mu.Unlock()
			switch resp.status {
			case http.StatusNoContent:
				okCount++
			case http.StatusBadRequest:
				errCnt++
			default:
				t.Errorf("goroutine %d unexpected status %d: %s", idx, resp.status, string(resp.raw))
			}
		}(i)
	}
	wg.Wait()
	if okCount != 1 || errCnt != 3 {
		t.Fatalf("concurrent confirm results: ok=%d bad_request=%d, want 1 and 3", okCount, errCnt)
	}

	// User 1 session revoked; User 2 session, password, and token2 remain intact.
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{u1.cookie}, nil), http.StatusUnauthorized)
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{u2.cookie}, nil), http.StatusOK)
	u2OldLogin, _ := login(t, env.testEnv, u2.email, "u2-old-pass-123", false)
	requireStatus(t, u2OldLogin, http.StatusOK)

	// Now User 2 consumes token2 without affecting User 1.
	requireStatus(t, env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": token2, "password": "u2-new-pass-456"}, "198.51.100.53:1000", "", nil), http.StatusNoContent)
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{u2.cookie}, nil), http.StatusUnauthorized)
	u1NewLogin, _ := login(t, env.testEnv, u1.email, "u1-new-pass-456", false)
	requireStatus(t, u1NewLogin, http.StatusOK)
	u2NewLogin, _ := login(t, env.testEnv, u2.email, "u2-new-pass-456", false)
	requireStatus(t, u2NewLogin, http.StatusOK)
}

func TestPasswordResetStatusesEligibilityOriginAndRateLimits(t *testing.T) {
	ctx := context.Background()

	// 1. Unconfigured SMTP -> PasswordResetEnabled false, request returns 503 PROVIDER_ERROR.
	unconfigured := newPasswordResetEnv(t, false)
	if unconfigured.svc.PasswordResetEnabled(ctx) {
		t.Fatal("expected PasswordResetEnabled=false when SMTP is unconfigured")
	}
	resp := unconfigured.post("/api/v1/auth/password-reset/request", map[string]string{"email": "anyone@example.com"}, "198.51.100.60:1000", "", nil)
	requireStatus(t, resp, http.StatusServiceUnavailable)
	requireErrorCode(t, resp, domain.CodeProviderError)

	// Missing or invalid BaseURL -> PasswordResetEnabled false, request returns 503 PROVIDER_ERROR.
	env := newPasswordResetEnv(t, true)
	if !env.svc.PasswordResetEnabled(ctx) {
		t.Fatal("expected PasswordResetEnabled=true when SMTP and BaseURL are configured")
	}
	origBase := env.cfg.BaseURL
	env.cfg.BaseURL = ""
	if env.svc.PasswordResetEnabled(ctx) {
		t.Fatal("expected PasswordResetEnabled=false when BaseURL is empty")
	}
	resp = env.post("/api/v1/auth/password-reset/request", map[string]string{"email": "anyone@example.com"}, "198.51.100.60:1001", "", nil)
	requireStatus(t, resp, http.StatusServiceUnavailable)
	requireErrorCode(t, resp, domain.CodeProviderError)
	env.cfg.BaseURL = origBase

	// SMTP username set without sealed password -> PasswordResetEnabled false.
	env.saveSMTP(db.RegistrationPolicy{Host: "smtp.example.test", Port: 587, From: "noreply@example.test", Username: "mailer"}, "")
	if env.svc.PasswordResetEnabled(ctx) {
		t.Fatal("expected PasswordResetEnabled=false when SMTP username lacks password")
	}
	env.saveSMTP(db.RegistrationPolicy{Host: "smtp.example.test", Port: 587, From: "noreply@example.test", Username: "mailer"}, "smtp-secret-value")
	if !env.svc.PasswordResetEnabled(ctx) {
		t.Fatal("expected PasswordResetEnabled=true after restoring SMTP password")
	}

	// 2. Origin check on both endpoints -> 403 PERMISSION_DENIED.
	for _, path := range []string{"/api/v1/auth/password-reset/request", "/api/v1/auth/password-reset/confirm"} {
		badOrigin := env.post(path, map[string]string{"email": "anyone@example.com"}, "198.51.100.60:1002", "", map[string]string{"Origin": "https://evil.example"})
		requireStatus(t, badOrigin, http.StatusForbidden)
		requireErrorCode(t, badOrigin, domain.CodePermissionDenied)
	}

	// 3. Invalid arguments -> 400 INVALID_ARGUMENT.
	badEmail := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": "not-an-email"}, "198.51.100.60:1003", "", nil)
	requireStatus(t, badEmail, http.StatusBadRequest)
	requireErrorCode(t, badEmail, domain.CodeInvalidArgument)
	requireFieldError(t, badEmail, "email")

	emptyConfirm := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": "", "password": "short"}, "198.51.100.60:1004", "", nil)
	requireStatus(t, emptyConfirm, http.StatusBadRequest)
	requireErrorCode(t, emptyConfirm, domain.CodeInvalidArgument)
	requireFieldError(t, emptyConfirm, "token")
	requireFieldError(t, emptyConfirm, "password")

	unknownToken := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": "nonexistent-token", "password": "valid-password-123"}, "198.51.100.60:1005", "", nil)
	requireStatus(t, unknownToken, http.StatusBadRequest)
	requireErrorCode(t, unknownToken, domain.CodeInvalidArgument)
	requireFieldError(t, unknownToken, "token")

	// 4. Anti-enumeration: nonexistent, disabled, and OAuth-only accounts all return 204 without sending mail.
	disabled := register(t, env.testEnv, "disabled@example.com", "Disabled", "disabled-pass-123")
	if _, err := env.database.Exec(ctx, `UPDATE users SET status = 'disabled' WHERE id = ?`, disabled.id); err != nil {
		t.Fatal(err)
	}
	now := domain.NowUTC()
	if _, err := env.database.Exec(ctx, `
		INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, two_fa_enabled, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, last_ip, created_at, updated_at)
		VALUES ('usr-oauth-only', 'oauth@example.com', 'OAuth User', '', 'OU', '#0B57D0', '', 'grp-user', 'user', 'active', 0, 50000000000, 0, 0, '{}', '', ?, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"missing@example.com", disabled.email, "oauth@example.com"} {
		r := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": target}, "198.51.100.61:1000", "", nil)
		requireStatus(t, r, http.StatusNoContent)
	}
	if env.sentCount() != 0 {
		t.Fatalf("expected 0 emails for ineligible accounts, got %d", env.sentCount())
	}
	var tokenRows int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM password_reset_tokens`).Scan(&tokenRows); err != nil {
		t.Fatal(err)
	}
	if tokenRows != 0 {
		t.Fatalf("expected 0 tokens for ineligible accounts, got %d", tokenRows)
	}

	// 5. Unauthenticated SMTP relay (empty username + empty password) works.
	env.saveSMTP(db.RegistrationPolicy{Host: "relay.example.test", Port: 25, From: "noreply@example.test"}, "")
	if !env.svc.PasswordResetEnabled(ctx) {
		t.Fatal("expected PasswordResetEnabled=true for unauthenticated SMTP relay")
	}
	active := register(t, env.testEnv, "active@example.com", "Active", "active-pass-123")
	fresh := register(t, env.testEnv, "freshfail@example.com", "FreshFail", "fresh-pass-123")
	requireStatus(t, env.post("/api/v1/auth/password-reset/request", map[string]string{"email": active.email}, "198.51.100.62:1000", "", nil), http.StatusNoContent)
	prevToken := env.lastMail().token
	if env.lastMail().password != "" {
		t.Fatal("expected empty password for unauthenticated relay")
	}

	// 6. SMTP delivery failure (e.g. recipient rejected) returns 204 to avoid enumerating accounts,
	// writes a redacted audit without email/token/underlying error, creates no usable token,
	// and preserves any previously delivered valid token.
	const rawSMTPErr = "550 5.1.1 recipient rejected: mailbox unavailable"
	env.mu.Lock()
	env.sendErr = errors.New(rawSMTPErr)
	env.mu.Unlock()

	freshFailResp := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": fresh.email}, "198.51.100.63:1000", "", nil)
	requireStatus(t, freshFailResp, http.StatusNoContent)
	if len(freshFailResp.raw) != 0 {
		t.Fatalf("expected empty 204 body on delivery failure, got %q", string(freshFailResp.raw))
	}
	failResp := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": active.email}, "198.51.100.63:1001", "", nil)
	requireStatus(t, failResp, http.StatusNoContent)
	if len(failResp.raw) != 0 {
		t.Fatalf("expected empty 204 body on delivery failure, got %q", string(failResp.raw))
	}

	env.mu.Lock()
	failedCopy := append([]string(nil), env.failedURLs...)
	env.sendErr = nil
	env.mu.Unlock()
	if len(failedCopy) != 2 {
		t.Fatalf("expected 2 failed delivery attempts, got %d", len(failedCopy))
	}
	_, failedFreshToken, _ := strings.Cut(failedCopy[0], "/login#reset=")
	_, failedActiveToken, _ := strings.Cut(failedCopy[1], "/login#reset=")
	if failedFreshToken == "" || failedActiveToken == "" {
		t.Fatal("expected captured tokens on failed delivery attempts")
	}

	// No token persisted for fresh user; neither failed token is usable.
	var freshTokenCount int
	if err := env.database.QueryRow(ctx, `SELECT COUNT(*) FROM password_reset_tokens WHERE user_id = ?`, fresh.id).Scan(&freshTokenCount); err != nil {
		t.Fatal(err)
	}
	if freshTokenCount != 0 {
		t.Fatalf("expected 0 tokens for user after failed delivery, got %d", freshTokenCount)
	}
	for _, badTok := range []string{failedFreshToken, failedActiveToken} {
		badConfirm := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": badTok, "password": "blocked-pass-456"}, "198.51.100.63:1002", "", nil)
		requireStatus(t, badConfirm, http.StatusBadRequest)
		requireFieldError(t, badConfirm, "token")
	}

	// Delivery failure audit must exist and never leak email, token, URL, or raw SMTP error.
	var (
		auditLevel   string
		auditErrCode string
		auditDetails string
	)
	if err := env.database.QueryRow(ctx, `
		SELECT level, error_code, details_json
		FROM audit_logs
		WHERE action = 'auth.password_reset_request' AND actor_id = ? AND error_code = ?
		ORDER BY occurred_at DESC
		LIMIT 1
	`, fresh.id, domain.CodeProviderError).Scan(&auditLevel, &auditErrCode, &auditDetails); err != nil {
		t.Fatalf("expected delivery failure audit row: %v", err)
	}
	if auditLevel != "warn" || auditErrCode != domain.CodeProviderError {
		t.Fatalf("unexpected audit metadata: level=%q error_code=%q", auditLevel, auditErrCode)
	}
	for _, secret := range []string{fresh.email, failedFreshToken, failedCopy[0], rawSMTPErr, "550", "recipient rejected"} {
		if strings.Contains(auditDetails, secret) {
			t.Fatalf("delivery failure audit leaked %q: %s", secret, auditDetails)
		}
	}

	// Previously delivered valid token for active user remains usable.
	requireStatus(t, env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": prevToken, "password": "active-new-pass-456"}, "198.51.100.63:1003", "", nil), http.StatusNoContent)

	// 7. Per-email rate limit (3 per 15m across different IPs, applies equally to nonexistent email).
	for i := range passwordResetEmailRateLimit {
		r := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": "ratelimit-target@example.com"}, fmt.Sprintf("198.51.100.%d:1000", 70+i), "", nil)
		requireStatus(t, r, http.StatusNoContent)
	}
	emailLimited := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": "ratelimit-target@example.com"}, "198.51.100.99:1000", "", nil)
	requireStatus(t, emailLimited, http.StatusTooManyRequests)
	requireErrorCode(t, emailLimited, domain.CodeRateLimited)
	if emailLimited.header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header on email rate limit")
	}

	// 8. Per-IP rate limit on /request (10 per 15m across distinct emails).
	const sprayIP = "203.0.113.10:4000"
	for i := range passwordResetIPRateLimit {
		r := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": "spray-" + string(rune('a'+i)) + "@example.com"}, sprayIP, "", nil)
		requireStatus(t, r, http.StatusNoContent)
	}
	ipLimited := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": "spray-extra@example.com"}, sprayIP, "", nil)
	requireStatus(t, ipLimited, http.StatusTooManyRequests)
	requireErrorCode(t, ipLimited, domain.CodeRateLimited)
	if ipLimited.header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header on IP rate limit")
	}

	// 9. Per-IP rate limit on /confirm (10 per 10m).
	const confirmIP = "203.0.113.20:5000"
	for range passwordResetConfirmIPRateLimit {
		r := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": "bogus-token", "password": "valid-password-123"}, confirmIP, "", nil)
		requireStatus(t, r, http.StatusBadRequest)
	}
	confirmLimited := env.post("/api/v1/auth/password-reset/confirm", map[string]string{"token": "bogus-token", "password": "valid-password-123"}, confirmIP, "", nil)
	requireStatus(t, confirmLimited, http.StatusTooManyRequests)
	requireErrorCode(t, confirmLimited, domain.CodeRateLimited)
	if confirmLimited.header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header on confirm IP rate limit")
	}
}
