package oauth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// ---------- fake auth service ----------

type fakeAuth struct {
	mu          sync.Mutex
	createCalls []string
	failCreate  error
}

func (f *fakeAuth) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if domain.PrincipalFromContext(r.Context()) == nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "unauthenticated", false))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (f *fakeAuth) OptionalAuth(next http.Handler) http.Handler { return next }

func (f *fakeAuth) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := domain.PrincipalFromContext(r.Context())
			if p == nil {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "unauthenticated", false))
				return
			}
			ok := false
			for _, role := range roles {
				if p.Role == role {
					ok = true
					break
				}
			}
			if !ok {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "forbidden", false))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (f *fakeAuth) RequireCSRF(next http.Handler) http.Handler { return next }

func (f *fakeAuth) VerifyRecentAuth(*domain.Principal, time.Duration) bool { return true }

func (f *fakeAuth) CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error) {
	f.mu.Lock()
	f.createCalls = append(f.createCalls, userID)
	err := f.failCreate
	f.mu.Unlock()
	if err != nil {
		return "", "", err
	}
	sid := "sess-" + userID
	http.SetCookie(w, &http.Cookie{Name: "meowpan_session", Value: sid, Path: "/", HttpOnly: true})
	return sid, "csrf-" + sid, nil
}

func (f *fakeAuth) GetUserByID(ctx context.Context, userID string) (*domain.User, *domain.APIError) {
	return &domain.User{ID: userID, Email: userID + "@example.com", Role: domain.RoleUser, Status: "active"}, nil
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

func (f *fakeAuth) sessionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.createCalls)
}

// ---------- helpers ----------

func testConfig(t *testing.T, srvURL string) *config.Config {
	t.Helper()
	key := sha256.Sum256([]byte("oauth-test-master-key"))
	return &config.Config{
		BaseURL:            "http://127.0.0.1:9999",
		DataDir:            t.TempDir(),
		MasterKeys:         map[string][]byte{"v1": key[:]},
		ActiveKeyVer:       "v1",
		CursorSecret:       []byte("oauth-test-cursor-secret"),
		MaxUploadBytes:     5 << 30,
		TrashRetentionDays: 30,
		AdminEmail:         "admin@test.local",
		AdminPassword:      "Admin#12345",
		Features:           config.FeatureFlags{RegistrationEnabled: true, DriveEnabled: true},
		GoogleLogin: config.OAuthClientConfig{
			Enabled:      true,
			ClientID:     "google-client-id",
			ClientSecret: "google-client-secret",
			RedirectURI:  "http://127.0.0.1:9999/oauth/google/login/callback",
			AuthBaseURL:  srvURL + "/auth",
			TokenURL:     srvURL + "/token",
			JWKSURL:      srvURL + "/jwks",
			RevokeURL:    srvURL + "/revoke",
		},
		GoogleDrive: config.OAuthClientConfig{
			Enabled:         true,
			ClientID:        "drive-client-id",
			ClientSecret:    "drive-client-secret",
			RedirectURI:     "http://127.0.0.1:9999/oauth/google/drive/callback",
			AuthBaseURL:     srvURL + "/auth",
			TokenURL:        srvURL + "/token",
			RevokeURL:       srvURL + "/revoke",
			DriveAPIBaseURL: srvURL + "/drive/v3",
			PickerAPIKey:    "picker-key",
			PickerAppID:     "picker-app",
		},
		GitHubLogin: config.OAuthClientConfig{
			Enabled:      true,
			ClientID:     "gh-client-id",
			ClientSecret: "gh-client-secret",
			RedirectURI:  "http://127.0.0.1:9999/oauth/github/login/callback",
			AuthBaseURL:  srvURL + "/auth",
			TokenURL:     srvURL + "/gh/token",
			UserInfoURL:  srvURL + "/gh/user",
		},
		EntraLogin: config.OAuthClientConfig{Enabled: false},
	}
}

func setupOAuthDB(t *testing.T, cfg *config.Config) *db.DB {
	t.Helper()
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
	return database
}

func newTestService(t *testing.T, cfg *config.Config, database *db.DB, auth *fakeAuth) (*Service, *http.ServeMux) {
	t.Helper()
	vault, err := NewVault(cfg.MasterKeys, cfg.ActiveKeyVer)
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	svc := NewService(database, cfg, auth, vault, nil)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	return svc, mux
}

func insertUser(t *testing.T, database *db.DB, id, email, role string) {
	t.Helper()
	now := domain.NowUTC()
	_, err := database.Exec(context.Background(), `
		INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, two_fa_enabled, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, last_ip, created_at, updated_at)
		VALUES (?, ?, ?, '', 'U', '#0B57D0', '', 'grp-user', ?, 'active', 0, 50000000000, 0, 0, '{}', '', ?, ?)
	`, id, email, email, role, now, now)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
}

type oidcMock struct {
	srv        *httptest.Server
	key        *rsa.PrivateKey
	kid        string
	issuer     string
	clientID   string
	secret     string
	mu         sync.Mutex
	challenge  string
	nonce      string
	tokenCalls int
	jwksCalls  int
	signKey    *rsa.PrivateKey
	mutate     func(map[string]any)
	tokenResp  func() (int, map[string]any)
	tokenScope string
	driveAbout map[string]any
}

func newOIDCMock(t *testing.T, issuer, clientID, clientSecret string) *oidcMock {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	m := &oidcMock{
		key:      key,
		signKey:  key,
		kid:      "kid-1",
		issuer:   issuer,
		clientID: clientID,
		secret:   clientSecret,
		driveAbout: map[string]any{
			"user": map[string]any{
				"permissionId": "perm-123",
				"emailAddress": "drive@example.com",
				"displayName":  "Drive User",
			},
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.jwksCalls++
		m.mu.Unlock()
		n := base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes())
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA", "kid": m.kid, "alg": "RS256", "use": "sig", "n": n, "e": e,
			}},
		})
	})
	mux.HandleFunc("/token", m.handleToken)
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/drive/v3/about", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(m.driveAbout)
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func signTestJWT(_ *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	payload, _ := json.Marshal(claims)
	h := base64.RawURLEncoding.EncodeToString(header)
	p := base64.RawURLEncoding.EncodeToString(payload)
	input := h + "." + p
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (m *oidcMock) handleToken(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	m.mu.Lock()
	m.tokenCalls++
	challenge := m.challenge
	nonce := m.nonce
	signKey := m.signKey
	mutate := m.mutate
	tokenResp := m.tokenResp
	tokenScope := m.tokenScope
	m.mu.Unlock()

	if tokenResp != nil {
		code, body := tokenResp()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
		return
	}
	if r.Form.Get("grant_type") != "authorization_code" ||
		r.Form.Get("client_id") != m.clientID ||
		r.Form.Get("client_secret") != m.secret ||
		r.Form.Get("redirect_uri") == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_request"}`))
		return
	}
	verifier := r.Form.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if verifier == "" || gotChallenge != challenge {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"pkce mismatch"}`))
		return
	}
	claims := map[string]any{
		"iss":            m.issuer,
		"aud":            m.clientID,
		"sub":            "sub-123",
		"email":          "newuser@example.com",
		"email_verified": true,
		"name":           "New User",
		"nonce":          nonce,
		"exp":            time.Now().Add(10 * time.Minute).Unix(),
		"iat":            time.Now().Unix(),
	}
	if mutate != nil {
		mutate(claims)
	}
	idToken := signTestJWT(nil, signKey, m.kid, claims)
	scope := tokenScope
	if scope == "" {
		scope = "openid email profile"
		if strings.Contains(r.Form.Get("redirect_uri"), "/drive/") {
			scope += " https://www.googleapis.com/auth/drive.file"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":  "upstream-access-token",
		"token_type":    "Bearer",
		"expires_in":    3600,
		"refresh_token": "upstream-refresh-token",
		"id_token":      idToken,
		"scope":         scope,
	})
}

func (m *oidcMock) setPKCE(challenge, nonce string) {
	m.mu.Lock()
	m.challenge = challenge
	m.nonce = nonce
	m.mu.Unlock()
}

type startData struct {
	AuthorizeURL   string `json:"authorize_url"`
	StateExpiresAt string `json:"state_expires_at"`
}

func doStart(t *testing.T, mux *http.ServeMux, provider, purpose, returnTo string, principal *domain.Principal) (*httptest.ResponseRecorder, startData, *http.Cookie) {
	t.Helper()
	body := map[string]any{}
	if purpose != "" {
		body["purpose"] = purpose
	}
	if returnTo != "" {
		body["return_to"] = returnTo
	}
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/"+provider+"/start", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if principal != nil {
		req = req.WithContext(domain.ContextWithPrincipal(req.Context(), principal))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var env struct {
		Data startData `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	var sid *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == oauthSIDCookieName {
			sid = c
		}
	}
	return rec, env.Data, sid
}

func doCallback(mux *http.ServeMux, path, state, code, errParam, sid string, principal *domain.Principal) *httptest.ResponseRecorder {
	q := url.Values{}
	if state != "" {
		q.Set("state", state)
	}
	if code != "" {
		q.Set("code", code)
	}
	if errParam != "" {
		q.Set("error", errParam)
	}
	target := path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if sid != "" {
		req.AddCookie(&http.Cookie{Name: oauthSIDCookieName, Value: sid})
	}
	if principal != nil {
		req = req.WithContext(domain.ContextWithPrincipal(req.Context(), principal))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// ---------- Vault tests ----------

func TestVaultEncryptDecryptAndAAD(t *testing.T) {
	key := sha256.Sum256([]byte("vault-key-one"))
	v, err := NewVault(map[string][]byte{"v1": key[:]}, "v1")
	if err != nil {
		t.Fatalf("new vault: %v", err)
	}
	aad := "usr-1|google_drive|conn-1|1"
	plaintext := []byte(`{"access_token":"secret-access","refresh_token":"secret-refresh"}`)
	ct, nonce, wrapped, kv, err := v.Encrypt(plaintext, aad)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if ct == "" || nonce == "" || wrapped == "" || kv != "v1" {
		t.Fatalf("unexpected envelope: ct=%q nonce=%q wrapped=%q kv=%q", ct, nonce, wrapped, kv)
	}
	got, err := v.Decrypt(ct, nonce, wrapped, kv, aad)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("plaintext mismatch: %q", got)
	}
	// AAD tampering must fail both layers.
	if _, err := v.Decrypt(ct, nonce, wrapped, kv, "usr-2|google_drive|conn-1|1"); err == nil {
		t.Fatal("expected decrypt failure with wrong AAD")
	}
	// Ciphertext tampering must fail authentication.
	tampered := []byte(ct)
	if tampered[0] == 'A' {
		tampered[0] = 'B'
	} else {
		tampered[0] = 'A'
	}
	if _, err := v.Decrypt(string(tampered), nonce, wrapped, kv, aad); err == nil {
		t.Fatal("expected decrypt failure with tampered ciphertext")
	}
	// Wrong key version rejected.
	if _, err := v.Decrypt(ct, nonce, wrapped, "v9", aad); err == nil {
		t.Fatal("expected failure for unknown key version")
	}
	// Vault validation.
	if _, err := NewVault(map[string][]byte{"v1": []byte("short")}, "v1"); err == nil {
		t.Fatal("expected short key error")
	}
	if _, err := NewVault(map[string][]byte{"v1": key[:]}, "v2"); err == nil {
		t.Fatal("expected missing active key error")
	}
}

func TestVaultRewrapRotation(t *testing.T) {
	k0 := sha256.Sum256([]byte("old-kek"))
	k1 := sha256.Sum256([]byte("new-kek"))
	keys := map[string][]byte{"v0": k0[:], "v1": k1[:]}
	oldVault, err := NewVault(keys, "v0")
	if err != nil {
		t.Fatalf("old vault: %v", err)
	}
	aad := "usr-1|google_drive|conn-9|1"
	ct, nonce, wrappedV0, kv0, err := oldVault.Encrypt([]byte("rotate-me"), aad)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if kv0 != "v0" {
		t.Fatalf("expected v0, got %s", kv0)
	}
	newVault, err := NewVault(keys, "v1")
	if err != nil {
		t.Fatalf("new vault: %v", err)
	}
	// Old records still decrypt using their recorded key version.
	plain, err := newVault.Decrypt(ct, nonce, wrappedV0, kv0, aad)
	if err != nil || string(plain) != "rotate-me" {
		t.Fatalf("decrypt old record: %q err=%v", plain, err)
	}
	// Rewrap DEK v0 -> v1 and decrypt using new wrapped DEK/key version.
	wrappedV1, newKV, err := newVault.Rewrap(wrappedV0, "v0", aad)
	if err != nil {
		t.Fatalf("rewrap: %v", err)
	}
	if newKV != "v1" || wrappedV1 == wrappedV0 {
		t.Fatalf("unexpected rewrap result: kv=%s", newKV)
	}
	plain2, err := newVault.Decrypt(ct, nonce, wrappedV1, newKV, aad)
	if err != nil || string(plain2) != "rotate-me" {
		t.Fatalf("decrypt rewrapped: %q err=%v", plain2, err)
	}
	// Wrong AAD cannot unwrap.
	if _, _, err := newVault.Rewrap(wrappedV0, "v0", "other-aad"); err == nil {
		t.Fatal("expected rewrap AAD failure")
	}
	// Unknown version cannot unwrap.
	if _, _, err := newVault.Rewrap(wrappedV0, "v7", aad); err == nil {
		t.Fatal("expected unknown key version failure")
	}
}

// ---------- Service flow tests ----------

func TestOAuthProvidersListNoSecrets(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/providers", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("providers status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"provider_key":"google"`) || !strings.Contains(body, `"enabled":true`) {
		t.Fatalf("unexpected providers response: %s", body)
	}
	for _, secret := range []string{"google-client-secret", "drive-client-secret", "gh-client-secret"} {
		if strings.Contains(body, secret) {
			t.Fatalf("providers leaked secret %q", secret)
		}
	}
}

func TestOAuthStartValidationAndCookie(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	cfg.AllowedOrigins = []string{"http://allowed.example"}
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	// P0-04: start endpoint enforces Origin validation.
	originReq := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/google/start", strings.NewReader(`{}`))
	originReq.Header.Set("Content-Type", "application/json")
	originReq.Header.Set("Origin", "https://evil.example")
	originRec := httptest.NewRecorder()
	mux.ServeHTTP(originRec, originReq)
	if originRec.Code != http.StatusForbidden {
		t.Fatalf("untrusted Origin expected 403 got %d %s", originRec.Code, originRec.Body.String())
	}
	allowedReq := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/google/start", strings.NewReader(`{}`))
	allowedReq.Header.Set("Content-Type", "application/json")
	allowedReq.Header.Set("Origin", "http://allowed.example")
	allowedRec := httptest.NewRecorder()
	mux.ServeHTTP(allowedRec, allowedReq)
	if allowedRec.Code != http.StatusOK {
		t.Fatalf("allowed Origin expected 200 got %d %s", allowedRec.Code, allowedRec.Body.String())
	}

	// Unsafe return_to rejected.
	for _, bad := range []string{"//evil.example/x", "https://evil.example/x", "/\\evil", "relative"} {
		rec, _, _ := doStart(t, mux, "google", "login", bad, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("return_to %q: expected 400 got %d", bad, rec.Code)
		}
	}
	// Unknown provider -> 404.
	rec, _, _ := doStart(t, mux, "nope", "login", "/", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown provider: expected 404 got %d", rec.Code)
	}
	// Disabled provider -> 400.
	rec, _, _ = doStart(t, mux, "entra", "login", "/", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("disabled provider: expected 400 got %d", rec.Code)
	}
	// bind requires auth.
	rec, _, _ = doStart(t, mux, "google", "bind", "/", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bind without auth: expected 401 got %d", rec.Code)
	}
	// Successful login start sets oauth sid cookie and PKCE/nonce params.
	rec, data, sidCookie := doStart(t, mux, "google", "login", "/files?folder=root", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start login: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if sidCookie == nil || !sidCookie.HttpOnly || sidCookie.SameSite != http.SameSiteLaxMode || len(sidCookie.Value) < 16 {
		t.Fatalf("unexpected oauth sid cookie: %+v", sidCookie)
	}
	u, err := url.Parse(data.AuthorizeURL)
	if err != nil {
		t.Fatalf("parse authorize_url: %v", err)
	}
	q := u.Query()
	if q.Get("response_type") != "code" || q.Get("client_id") != "google-client-id" || q.Get("state") == "" {
		t.Fatalf("unexpected authorize query: %v", q)
	}
	if q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) < 40 {
		t.Fatalf("missing PKCE S256 challenge: %v", q)
	}
	if q.Get("nonce") == "" {
		t.Fatal("missing OIDC nonce")
	}
	if q.Get("redirect_uri") != "http://127.0.0.1:9999/oauth/google/login/callback" {
		t.Fatalf("unexpected redirect_uri: %s", q.Get("redirect_uri"))
	}
}

func TestOIDCLoginSuccessAndReplayRejected(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	rec, data, sidCookie := doStart(t, mux, "google", "login", "/files?folder=root", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	u, _ := url.Parse(data.AuthorizeURL)
	q := u.Query()
	mock.setPKCE(q.Get("code_challenge"), q.Get("nonce"))

	cb := doCallback(mux, "/oauth/google/login/callback", q.Get("state"), "auth-code-1", "", sidCookie.Value, nil)
	if cb.Code != http.StatusSeeOther {
		t.Fatalf("callback status=%d body=%s", cb.Code, cb.Body.String())
	}
	loc := cb.Header().Get("Location")
	if loc != "/files?folder=root" {
		t.Fatalf("unexpected redirect location: %q", loc)
	}
	if strings.Contains(loc, "token") || strings.Contains(loc, "code") {
		t.Fatalf("redirect leaked sensitive params: %q", loc)
	}
	if cb.Header().Get("Cache-Control") != "no-store" || cb.Header().Get("Pragma") != "no-cache" || cb.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing callback security headers: %v", cb.Header())
	}
	if auth.sessionCount() != 1 {
		t.Fatalf("expected 1 session created, got %d", auth.sessionCount())
	}
	// New user + identity created; login tokens are never persisted.
	var userID, subject string
	if err := database.QueryRow(context.Background(), `SELECT user_id, subject FROM user_identities WHERE provider_key = 'google' AND issuer = 'https://accounts.google.com'`).Scan(&userID, &subject); err != nil {
		t.Fatalf("identity not found: %v", err)
	}
	if subject != "sub-123" {
		t.Fatalf("unexpected subject: %s", subject)
	}
	var email string
	if err := database.QueryRow(context.Background(), `SELECT email FROM users WHERE id = ?`, userID).Scan(&email); err != nil || email != "newuser@example.com" {
		t.Fatalf("user email mismatch: %q err=%v", email, err)
	}
	var connCount int
	_ = database.QueryRow(context.Background(), `SELECT COUNT(*) FROM cloud_connections`).Scan(&connCount)
	if connCount != 0 {
		t.Fatalf("login must not persist upstream drive connection, got %d", connCount)
	}

	// Replay of the same state must be rejected.
	replay := doCallback(mux, "/oauth/google/login/callback", q.Get("state"), "auth-code-1", "", sidCookie.Value, nil)
	if replay.Code != http.StatusBadRequest {
		t.Fatalf("replay expected 400 got %d body=%s", replay.Code, replay.Body.String())
	}
	if auth.sessionCount() != 1 {
		t.Fatalf("replay must not create session, count=%d", auth.sessionCount())
	}
	// Tampered session cookie mismatch is also rejected before the token endpoint.
	_, data2, _ := doStart(t, mux, "google", "login", "/", nil)
	u2, _ := url.Parse(data2.AuthorizeURL)
	q2 := u2.Query()
	mock.setPKCE(q2.Get("code_challenge"), q2.Get("nonce"))
	mismatch := doCallback(mux, "/oauth/google/login/callback", q2.Get("state"), "auth-code-2", "", "wrong-sid-cookie-value", nil)
	if mismatch.Code != http.StatusBadRequest {
		t.Fatalf("session mismatch expected 400 got %d", mismatch.Code)
	}
}

func TestOIDCRejectsWrongIssuerNonceAndSignature(t *testing.T) {
	issuer := "https://accounts.google.com"
	mock := newOIDCMock(t, issuer, "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	run := func(t *testing.T, mutate func(map[string]any), wrongKey bool) {
		mock.mu.Lock()
		mock.mutate = mutate
		if wrongKey {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			mock.signKey = k
		} else {
			mock.signKey = mock.key
		}
		mock.mu.Unlock()
		rec, data, sid := doStart(t, mux, "google", "login", "/after", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
		}
		u, _ := url.Parse(data.AuthorizeURL)
		q := u.Query()
		mock.setPKCE(q.Get("code_challenge"), q.Get("nonce"))
		cb := doCallback(mux, "/oauth/google/login/callback", q.Get("state"), "code", "", sid.Value, nil)
		if cb.Code != http.StatusSeeOther {
			t.Fatalf("expected error redirect, got status=%d body=%s", cb.Code, cb.Body.String())
		}
		loc := cb.Header().Get("Location")
		if !strings.Contains(loc, "oauth_error=oidc_validation_failed") {
			t.Fatalf("expected oidc_validation_failed redirect, got %q", loc)
		}
		if auth.sessionCount() != 0 {
			t.Fatalf("validation failure must not create session")
		}
		var count int
		_ = database.QueryRow(context.Background(), `SELECT COUNT(*) FROM user_identities`).Scan(&count)
		if count != 0 {
			t.Fatalf("validation failure must not create identity, count=%d", count)
		}
	}

	t.Run("wrong issuer", func(t *testing.T) {
		run(t, func(c map[string]any) { c["iss"] = "https://evil.example" }, false)
	})
	t.Run("wrong nonce", func(t *testing.T) {
		run(t, func(c map[string]any) { c["nonce"] = "not-the-nonce" }, false)
	})
	t.Run("expired", func(t *testing.T) {
		run(t, func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }, false)
	})
	t.Run("wrong audience", func(t *testing.T) {
		run(t, func(c map[string]any) { c["aud"] = "other-client" }, false)
	})
	t.Run("multi audience missing azp", func(t *testing.T) {
		run(t, func(c map[string]any) {
			c["aud"] = []string{"google-client-id", "other-client"}
			delete(c, "azp")
		}, false)
	})
	t.Run("multi audience wrong azp", func(t *testing.T) {
		run(t, func(c map[string]any) {
			c["aud"] = []string{"google-client-id", "other-client"}
			c["azp"] = "other-client"
		}, false)
	})
	t.Run("bad signature", func(t *testing.T) {
		run(t, nil, true)
	})
}

func TestOIDCLoginNoAutoMergeByEmail(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	insertUser(t, database, "usr-local", "existing@example.com", "user")
	mock.mu.Lock()
	mock.mutate = func(c map[string]any) {
		c["sub"] = "sub-brand-new"
		c["email"] = "existing@example.com"
		c["email_verified"] = true
	}
	mock.mu.Unlock()

	rec, data, sid := doStart(t, mux, "google", "login", "/dashboard", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d", rec.Code)
	}
	u, _ := url.Parse(data.AuthorizeURL)
	q := u.Query()
	mock.setPKCE(q.Get("code_challenge"), q.Get("nonce"))
	cb := doCallback(mux, "/oauth/google/login/callback", q.Get("state"), "code", "", sid.Value, nil)
	if cb.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect, got %d %s", cb.Code, cb.Body.String())
	}
	loc := cb.Header().Get("Location")
	if !strings.Contains(loc, "oauth_error=account_exists_bind_required") {
		t.Fatalf("expected account_exists_bind_required, got %q", loc)
	}
	if auth.sessionCount() != 0 {
		t.Fatal("must not auto-merge or create session for existing email")
	}
	var identityCount int
	_ = database.QueryRow(context.Background(), `SELECT COUNT(*) FROM user_identities`).Scan(&identityCount)
	if identityCount != 0 {
		t.Fatalf("identity must not be linked, count=%d", identityCount)
	}
	var users int
	_ = database.QueryRow(context.Background(), `SELECT COUNT(*) FROM users WHERE email = 'existing@example.com'`).Scan(&users)
	if users != 1 {
		t.Fatalf("existing user affected: %d", users)
	}
}

func TestOIDCExistingIdentityLogin(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	insertUser(t, database, "usr-bound", "bound@example.com", "user")
	now := domain.NowUTC()
	if _, err := database.Exec(context.Background(), `
		INSERT INTO user_identities (id, user_id, provider_key, issuer, subject, email, email_verified, tenant_id, display_name, created_at, updated_at)
		VALUES ('idn-1', 'usr-bound', 'google', 'https://accounts.google.com', 'sub-123', 'bound@example.com', 1, '', 'Bound', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("insert identity: %v", err)
	}
	rec, data, sid := doStart(t, mux, "google", "login", "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d", rec.Code)
	}
	u, _ := url.Parse(data.AuthorizeURL)
	q := u.Query()
	mock.setPKCE(q.Get("code_challenge"), q.Get("nonce"))
	cb := doCallback(mux, "/oauth/google/login/callback", q.Get("state"), "code", "", sid.Value, nil)
	if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/" {
		t.Fatalf("expected success redirect, got %d %q", cb.Code, cb.Header().Get("Location"))
	}
	auth.mu.Lock()
	defer auth.mu.Unlock()
	if len(auth.createCalls) != 1 || auth.createCalls[0] != "usr-bound" {
		t.Fatalf("expected session for usr-bound, got %v", auth.createCalls)
	}
}

func TestOAuthProviderErrorAccessDenied(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	rec, data, sid := doStart(t, mux, "google", "login", "/settings/storage?tab=drive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d", rec.Code)
	}
	u, _ := url.Parse(data.AuthorizeURL)
	state := u.Query().Get("state")
	cb := doCallback(mux, "/oauth/google/login/callback", state, "", "access_denied", sid.Value, nil)
	if cb.Code != http.StatusSeeOther {
		t.Fatalf("expected 303, got %d", cb.Code)
	}
	loc := cb.Header().Get("Location")
	if !strings.Contains(loc, "oauth_error=access_denied") || !strings.Contains(loc, "tab=drive") {
		t.Fatalf("unexpected error redirect: %q", loc)
	}
	// State is consumed even on provider error.
	replay := doCallback(mux, "/oauth/google/login/callback", state, "", "access_denied", sid.Value, nil)
	if replay.Code != http.StatusBadRequest {
		t.Fatalf("expected replay rejection, got %d", replay.Code)
	}
	if auth.sessionCount() != 0 {
		t.Fatal("no session expected on access_denied")
	}
}

func TestBindFlowAndIdentityInUse(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	insertUser(t, database, "usr-a", "a@example.com", "user")
	insertUser(t, database, "usr-b", "b@example.com", "user")
	principalA := &domain.Principal{UserID: "usr-a", Role: domain.RoleUser, SessionID: "session-a"}
	principalB := &domain.Principal{UserID: "usr-b", Role: domain.RoleUser, SessionID: "session-b"}

	rec, data, _ := doStart(t, mux, "google", "bind", "/settings/security", principalA)
	if rec.Code != http.StatusOK {
		t.Fatalf("bind start: %d %s", rec.Code, rec.Body.String())
	}
	u, _ := url.Parse(data.AuthorizeURL)
	q := u.Query()
	if q.Get("state") == "" {
		t.Fatal("missing state")
	}
	mock.mu.Lock()
	mock.mutate = func(c map[string]any) { c["sub"] = "sub-bind"; c["email"] = "bind@example.com" }
	mock.mu.Unlock()
	mock.setPKCE(q.Get("code_challenge"), q.Get("nonce"))
	cb := doCallback(mux, "/oauth/google/login/callback", q.Get("state"), "code", "", "", principalA)
	if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/settings/security" {
		t.Fatalf("bind callback: %d %q body=%s", cb.Code, cb.Header().Get("Location"), cb.Body.String())
	}
	var linkedUser, identityID string
	if err := database.QueryRow(context.Background(), `SELECT user_id, id FROM user_identities WHERE provider_key = 'google' AND subject = 'sub-bind'`).Scan(&linkedUser, &identityID); err != nil {
		t.Fatalf("identity not linked: %v", err)
	}
	if linkedUser != "usr-a" {
		t.Fatalf("expected linked to usr-a got %s", linkedUser)
	}
	var auditCount int
	_ = database.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action = 'oauth.bind' AND actor_id = 'usr-a'`).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("expected bind audit event, got %d", auditCount)
	}

	// Another user attempting to bind the same identity must fail with identity_in_use.
	recB, dataB, _ := doStart(t, mux, "google", "bind", "/settings/security", principalB)
	if recB.Code != http.StatusOK {
		t.Fatalf("bind start B: %d", recB.Code)
	}
	uB, _ := url.Parse(dataB.AuthorizeURL)
	qB := uB.Query()
	mock.setPKCE(qB.Get("code_challenge"), qB.Get("nonce"))
	cbB := doCallback(mux, "/oauth/google/login/callback", qB.Get("state"), "code", "", "", principalB)
	if cbB.Code != http.StatusSeeOther {
		t.Fatalf("bind B expected redirect, got %d", cbB.Code)
	}
	if loc := cbB.Header().Get("Location"); !strings.Contains(loc, "oauth_error=identity_in_use") {
		t.Fatalf("expected identity_in_use, got %q", loc)
	}
	// Session mismatch on bind is rejected.
	recC, dataC, _ := doStart(t, mux, "google", "bind", "/", principalA)
	if recC.Code != http.StatusOK {
		t.Fatalf("bind start C: %d", recC.Code)
	}
	uC, _ := url.Parse(dataC.AuthorizeURL)
	qC := uC.Query()
	otherPrincipal := &domain.Principal{UserID: "usr-a", Role: domain.RoleUser, SessionID: "other-session"}
	cbC := doCallback(mux, "/oauth/google/login/callback", qC.Get("state"), "code", "", "", otherPrincipal)
	if cbC.Code != http.StatusUnauthorized {
		t.Fatalf("session mismatch expected 401 got %d", cbC.Code)
	}
}

func TestDriveConnectFlow(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "drive-client-id", "drive-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	vault, err := NewVault(cfg.MasterKeys, cfg.ActiveKeyVer)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(database, cfg, auth, vault, nil)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	insertUser(t, database, "usr-drive", "driveuser@example.com", "user")
	principal := &domain.Principal{UserID: "usr-drive", Role: domain.RoleAdmin, SessionID: "sess-drive"}

	rec, data, _ := doStart(t, mux, "google_drive", "drive", "/settings/storage", principal)
	if rec.Code != http.StatusOK {
		t.Fatalf("drive start: %d %s", rec.Code, rec.Body.String())
	}
	u, _ := url.Parse(data.AuthorizeURL)
	q := u.Query()
	if q.Get("scope") != "https://www.googleapis.com/auth/drive.file" {
		t.Fatalf("expected drive.file scope, got %q", q.Get("scope"))
	}
	if q.Get("access_type") != "offline" || q.Get("prompt") != "consent" {
		t.Fatalf("expected offline+consent, got access_type=%q prompt=%q", q.Get("access_type"), q.Get("prompt"))
	}
	if q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") != "" {
		t.Fatalf("unexpected drive authorize params: %v", q)
	}
	mock.setPKCE(q.Get("code_challenge"), "")
	// Use the default config redirect path /oauth/google/drive/callback (alias to google_drive).
	cb := doCallback(mux, "/oauth/google/drive/callback", q.Get("state"), "drive-code", "", "", principal)
	if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/settings/storage" {
		t.Fatalf("drive callback: %d %q body=%s", cb.Code, cb.Header().Get("Location"), cb.Body.String())
	}
	var connID, status, subject, ct, nonce, wrapped, kv string
	var version int
	if err := database.QueryRow(context.Background(), `
		SELECT id, status, remote_subject, token_ciphertext, token_nonce, wrapped_dek, key_version, record_version
		FROM cloud_connections WHERE user_id = 'usr-drive'
	`).Scan(&connID, &status, &subject, &ct, &nonce, &wrapped, &kv, &version); err != nil {
		t.Fatalf("connection not found: %v", err)
	}
	if status != domain.ConnConnected || subject != "perm-123" || version != 1 || ct == "" || nonce == "" || wrapped == "" {
		t.Fatalf("unexpected connection row: status=%s subject=%s version=%d", status, subject, version)
	}
	aad := "usr-drive|google_drive|" + connID + "|1"
	plain, err := vault.Decrypt(ct, nonce, wrapped, kv, aad)
	if err != nil {
		t.Fatalf("decrypt drive token: %v", err)
	}
	var stored map[string]any
	if err := json.Unmarshal(plain, &stored); err != nil {
		t.Fatalf("token json: %v", err)
	}
	if stored["access_token"] != "upstream-access-token" || stored["refresh_token"] != "upstream-refresh-token" {
		t.Fatalf("unexpected stored token payload: %v", stored)
	}
	var auditCount int
	_ = database.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action = 'drive.connect' AND target_id = ?`, connID).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("expected drive.connect audit event, got %d", auditCount)
	}
}

func TestDriveConnectRejectsMissingDriveFileScope(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "drive-client-id", "drive-client-secret")
	mock.mu.Lock()
	mock.tokenScope = "openid email profile"
	mock.mu.Unlock()
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	vault, err := NewVault(cfg.MasterKeys, cfg.ActiveKeyVer)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(database, cfg, auth, vault, nil)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	insertUser(t, database, "usr-drive", "driveuser@example.com", "user")
	principal := &domain.Principal{UserID: "usr-drive", Role: domain.RoleAdmin, SessionID: "sess-drive"}

	rec, data, _ := doStart(t, mux, "google_drive", "drive", "/settings/storage", principal)
	if rec.Code != http.StatusOK {
		t.Fatalf("drive start: %d %s", rec.Code, rec.Body.String())
	}
	u, _ := url.Parse(data.AuthorizeURL)
	q := u.Query()
	mock.setPKCE(q.Get("code_challenge"), "")
	cb := doCallback(mux, "/oauth/google/drive/callback", q.Get("state"), "drive-code", "", "", principal)
	if cb.Code != http.StatusSeeOther || !strings.Contains(cb.Header().Get("Location"), "oauth_error=drive_scope_missing") {
		t.Fatalf("missing drive.file scope expected drive_scope_missing redirect, got %d %q", cb.Code, cb.Header().Get("Location"))
	}
	var connCount int
	_ = database.QueryRow(context.Background(), `SELECT COUNT(*) FROM cloud_connections`).Scan(&connCount)
	if connCount != 0 {
		t.Fatalf("connection must not be created without drive.file scope, got %d", connCount)
	}
}

func TestGitHubLoginFlow(t *testing.T) {
	var mu sync.Mutex
	userInfoCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gh/token":
			_ = r.ParseForm()
			if r.Form.Get("code") != "gh-code" || r.Form.Get("code_verifier") == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"bad_verification_code"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"gh-access-token","token_type":"bearer","scope":"read:user,user:email"}`))
		case "/gh/user":
			mu.Lock()
			userInfoCalls++
			mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer gh-access-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":123456789012,"login":"octo","name":"Octo Cat","email":""}`))
		case "/gh/user/emails":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"email":"octo@example.com","primary":true,"verified":true}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := testConfig(t, srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	rec, data, sid := doStart(t, mux, "github", "login", "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("github start: %d %s", rec.Code, rec.Body.String())
	}
	u, _ := url.Parse(data.AuthorizeURL)
	q := u.Query()
	cb := doCallback(mux, "/oauth/github/login/callback", q.Get("state"), "gh-code", "", sid.Value, nil)
	if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/" {
		t.Fatalf("github callback: %d %q body=%s", cb.Code, cb.Header().Get("Location"), cb.Body.String())
	}
	var subject, issuer, email string
	if err := database.QueryRow(context.Background(), `SELECT subject, issuer, email FROM user_identities WHERE provider_key = 'github'`).Scan(&subject, &issuer, &email); err != nil {
		t.Fatalf("github identity missing: %v", err)
	}
	if subject != "123456789012" || issuer != "https://github.com" || email != "octo@example.com" {
		t.Fatalf("unexpected github identity: sub=%s iss=%s email=%s", subject, issuer, email)
	}
	if auth.sessionCount() != 1 {
		t.Fatalf("expected session created, got %d", auth.sessionCount())
	}
	mu.Lock()
	defer mu.Unlock()
	if userInfoCalls == 0 {
		t.Fatal("expected userinfo call")
	}
}

func TestOAuthFirstUserBecomesAdmin(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)

	var count int
	if err := database.QueryRow(context.Background(), `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected empty users table, got %d", count)
	}

	rec, data, sid := doStart(t, mux, "google", "login", "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	u, _ := url.Parse(data.AuthorizeURL)
	q := u.Query()
	mock.setPKCE(q.Get("code_challenge"), q.Get("nonce"))
	cb := doCallback(mux, "/oauth/google/login/callback", q.Get("state"), "first-code", "", sid.Value, nil)
	if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/" {
		t.Fatalf("first callback: %d %q body=%s", cb.Code, cb.Header().Get("Location"), cb.Body.String())
	}

	var firstID, role, groupID, email string
	var quota int64
	if err := database.QueryRow(context.Background(), `
		SELECT id, email, role, group_id, quota_limit_bytes FROM users
	`).Scan(&firstID, &email, &role, &groupID, &quota); err != nil {
		t.Fatalf("query first user: %v", err)
	}
	if email != "newuser@example.com" || role != domain.RoleAdmin || groupID != "grp-admin" || quota != 500_000_000_000 {
		t.Fatalf("first oauth user should be admin/grp-admin: email=%s role=%s group=%s quota=%d", email, role, groupID, quota)
	}

	mock.mu.Lock()
	mock.mutate = func(c map[string]any) {
		c["sub"] = "sub-second"
		c["email"] = "second@example.com"
	}
	mock.mu.Unlock()

	rec2, data2, sid2 := doStart(t, mux, "google", "login", "/", nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second start: %d %s", rec2.Code, rec2.Body.String())
	}
	u2, _ := url.Parse(data2.AuthorizeURL)
	q2 := u2.Query()
	mock.setPKCE(q2.Get("code_challenge"), q2.Get("nonce"))
	cb2 := doCallback(mux, "/oauth/google/login/callback", q2.Get("state"), "second-code", "", sid2.Value, nil)
	if cb2.Code != http.StatusSeeOther || cb2.Header().Get("Location") != "/" {
		t.Fatalf("second callback: %d %q body=%s", cb2.Code, cb2.Header().Get("Location"), cb2.Body.String())
	}

	var secondRole, secondGroup string
	var secondQuota int64
	if err := database.QueryRow(context.Background(), `
		SELECT role, group_id, quota_limit_bytes FROM users WHERE email = 'second@example.com'
	`).Scan(&secondRole, &secondGroup, &secondQuota); err != nil {
		t.Fatalf("query second user: %v", err)
	}
	if secondRole != domain.RoleUser || secondGroup != "grp-user" || secondQuota != 50_000_000_000 {
		t.Fatalf("second oauth user should be user/grp-user: role=%s group=%s quota=%d", secondRole, secondGroup, secondQuota)
	}
	if auth.sessionCount() != 2 {
		t.Fatalf("expected 2 sessions, got %d", auth.sessionCount())
	}
}

func TestMultiCloudDriveConnections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth":
			w.WriteHeader(http.StatusOK)
		case "/token":
			_ = r.ParseForm()
			redirect := r.Form.Get("redirect_uri")
			code := r.Form.Get("code")
			if code == "" || r.Form.Get("grant_type") != "authorization_code" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_request"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.Contains(redirect, "onedrive"):
				if r.Form.Get("client_id") != "onedrive-client-id" || r.Form.Get("client_secret") != "onedrive-secret" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = w.Write([]byte(`{"access_token":"od-access","refresh_token":"od-refresh","token_type":"Bearer","expires_in":3600,"scope":"Files.ReadWrite offline_access User.Read"}`))
			case strings.Contains(redirect, "dropbox"):
				if r.Form.Get("client_id") != "dropbox-client-id" || r.Form.Get("client_secret") != "dropbox-secret" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = w.Write([]byte(`{"access_token":"dbx-access","refresh_token":"dbx-refresh","token_type":"Bearer","expires_in":3600,"scope":"files.metadata.write files.content.write files.content.read account_info.read"}`))
			case strings.Contains(redirect, "box"):
				if r.Form.Get("client_id") != "box-client-id" || r.Form.Get("client_secret") != "box-secret" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = w.Write([]byte(`{"access_token":"box-access","refresh_token":"box-refresh","token_type":"Bearer","expires_in":3600,"scope":"root_readwrite"}`))
			case strings.Contains(redirect, "yandex_disk"):
				if r.Form.Get("client_id") != "yandex-client-id" || r.Form.Get("client_secret") != "yandex-secret" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = w.Write([]byte(`{"access_token":"yandex-access","refresh_token":"yandex-refresh","token_type":"Bearer","expires_in":3600,"scope":"cloud_api:disk.read cloud_api:disk.write cloud_api:disk.info"}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/onedrive/v1.0/me":
			if r.Header.Get("Authorization") != "Bearer od-access" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"od-id","mail":"","userPrincipalName":"od@example.com","displayName":"One Drive User"}`))
		case "/dropbox/2/users/get_current_account":
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer dbx-access" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"account_id":"dbx-id","email":"dbx@example.com","name":{"display_name":"Dropbox User"}}`))
		case "/box/2.0/users/me":
			if r.Header.Get("Authorization") != "Bearer box-access" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"box-id","login":"box@example.com","name":"Box User"}`))
		case "/yandex/disk":
			if r.Header.Get("Authorization") != "Bearer yandex-access" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"uid":"yandex-id","login":"yandex@example.com","display_name":"Yandex User"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	makeConfig := func() *config.Config {
		cfg := testConfig(t, srv.URL)
		cfg.OneDriveDrive = config.OAuthClientConfig{
			Enabled:         true,
			ClientID:        "onedrive-client-id",
			ClientSecret:    "onedrive-secret",
			RedirectURI:     "http://127.0.0.1:9999/oauth/onedrive/drive/callback",
			AuthBaseURL:     srv.URL + "/auth",
			TokenURL:        srv.URL + "/token",
			DriveAPIBaseURL: srv.URL + "/onedrive/v1.0",
		}
		cfg.DropboxDrive = config.OAuthClientConfig{
			Enabled:         true,
			ClientID:        "dropbox-client-id",
			ClientSecret:    "dropbox-secret",
			RedirectURI:     "http://127.0.0.1:9999/oauth/dropbox/drive/callback",
			AuthBaseURL:     srv.URL + "/auth",
			TokenURL:        srv.URL + "/token",
			DriveAPIBaseURL: srv.URL + "/dropbox/2",
		}
		cfg.BoxDrive = config.OAuthClientConfig{
			Enabled:         true,
			ClientID:        "box-client-id",
			ClientSecret:    "box-secret",
			RedirectURI:     "http://127.0.0.1:9999/oauth/box/drive/callback",
			AuthBaseURL:     srv.URL + "/auth",
			TokenURL:        srv.URL + "/token",
			DriveAPIBaseURL: srv.URL + "/box/2.0",
		}
		cfg.YandexDrive = config.OAuthClientConfig{
			Enabled:         true,
			ClientID:        "yandex-client-id",
			ClientSecret:    "yandex-secret",
			RedirectURI:     "http://127.0.0.1:9999/oauth/yandex_disk/drive/callback",
			AuthBaseURL:     srv.URL + "/auth",
			TokenURL:        srv.URL + "/token",
			DriveAPIBaseURL: srv.URL + "/yandex/disk",
		}
		return cfg
	}
	cfg := makeConfig()
	database := setupOAuthDB(t, cfg)
	auth := &fakeAuth{}
	vault, err := NewVault(cfg.MasterKeys, cfg.ActiveKeyVer)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(database, cfg, auth, vault, nil)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	insertUser(t, database, "usr-multi", "multi@example.com", "user")
	principal := &domain.Principal{UserID: "usr-multi", Role: domain.RoleAdmin, SessionID: "sess-multi"}

	cases := []struct {
		provider     string
		subject      string
		email        string
		name         string
		accessToken  string
		refreshToken string
		checkOffline bool
		callbackPath string
	}{
		{"onedrive", "od-id", "od@example.com", "One Drive User", "od-access", "od-refresh", false, "/oauth/onedrive/drive/callback"},
		{"dropbox", "dbx-id", "dbx@example.com", "Dropbox User", "dbx-access", "dbx-refresh", true, "/oauth/dropbox/drive/callback"},
		{"box", "box-id", "box@example.com", "Box User", "box-access", "box-refresh", false, "/oauth/box/drive/callback"},
		{"yandex_disk", "yandex-id", "yandex@example.com", "Yandex User", "yandex-access", "yandex-refresh", false, "/oauth/yandex_disk/drive/callback"},
	}
	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			rec, data, _ := doStart(t, mux, tc.provider, "drive", "/settings/storage", principal)
			if rec.Code != http.StatusOK {
				t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
			}
			u, _ := url.Parse(data.AuthorizeURL)
			q := u.Query()
			if q.Get("state") == "" || q.Get("client_id") == "" || q.Get("code_challenge_method") != "S256" {
				t.Fatalf("unexpected authorize query: %v", q)
			}
			if tc.checkOffline && q.Get("token_access_type") != "offline" {
				t.Fatalf("dropbox start missing token_access_type=offline: %v", q)
			}
			cb := doCallback(mux, tc.callbackPath, q.Get("state"), "code-"+tc.provider, "", "", principal)
			if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/settings/storage" {
				t.Fatalf("callback: %d %q body=%s", cb.Code, cb.Header().Get("Location"), cb.Body.String())
			}
			var connID, status, subject, email, remoteName, ct, nonce, wrapped, kv string
			var version int
			if err := database.QueryRow(context.Background(), `
				SELECT id, status, remote_subject, remote_email, remote_name, token_ciphertext, token_nonce, wrapped_dek, key_version, record_version
				FROM cloud_connections WHERE user_id = 'usr-multi' AND provider_key = ?
			`, tc.provider).Scan(&connID, &status, &subject, &email, &remoteName, &ct, &nonce, &wrapped, &kv, &version); err != nil {
				t.Fatalf("connection not found: %v", err)
			}
			if status != domain.ConnConnected || subject != tc.subject || email != tc.email || remoteName != tc.name || version != 1 {
				t.Fatalf("unexpected connection row: status=%s subject=%s email=%s name=%s version=%d", status, subject, email, remoteName, version)
			}
			if ct == "" || nonce == "" || wrapped == "" || kv == "" {
				t.Fatalf("missing encrypted token envelope")
			}
			plain, err := vault.Decrypt(ct, nonce, wrapped, kv, driveTokenAAD("usr-multi", tc.provider, connID, version))
			if err != nil {
				t.Fatalf("decrypt stored token: %v", err)
			}
			var stored driveTokenPayload
			if err := json.Unmarshal(plain, &stored); err != nil {
				t.Fatalf("unmarshal stored token: %v", err)
			}
			if stored.AccessToken != tc.accessToken || stored.RefreshToken != tc.refreshToken {
				t.Fatalf("stored token mismatch: access=%q refresh=%q", stored.AccessToken, stored.RefreshToken)
			}
		})
	}
}
