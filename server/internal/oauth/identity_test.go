package oauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func TestOAuthAddAccountSplitOrigin(t *testing.T) {
	mock := newOIDCMock(t, "https://accounts.google.com", "google-client-id", "google-client-secret")
	cfg := testConfig(t, mock.srv.URL)
	cfg.WebMode = "api-only"
	cfg.AllowedOrigins = []string{"https://spa.example"}
	cfg.CookieSameSite = "none"
	database := setupOAuthDB(t, cfg)
	insertUser(t, database, "old", "old@example.org", "user")
	a := auth.NewService(database, cfg)
	v, e := NewVault(cfg.MasterKeys, cfg.ActiveKeyVer)
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	a.RegisterRoutes(mux)
	NewService(database, cfg, a, v, nil).RegisterRoutes(mux)
	start := httptest.NewRecorder()
	_, csrf, e := a.CreateSessionForUser(t.Context(), start, httptest.NewRequest("GET", "/", nil), "old", false)
	if e != nil {
		t.Fatal(e)
	}
	original := start.Result().Cookies()[0]
	begin := func() *http.Request {
		req := httptest.NewRequest("POST", "/api/v1/oauth/google/start", strings.NewReader(`{"purpose":"add","return_to":"/profile?account_added=1"}`))
		req.Header.Set("Origin", cfg.AllowedOrigins[0])
		req.AddCookie(original)
		return req
	}
	denied := httptest.NewRecorder()
	mux.ServeHTTP(denied, begin())
	if denied.Code != 403 {
		t.Fatalf("missing csrf: %d", denied.Code)
	}
	req := begin()
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	var response struct {
		Data startData `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	target, _ := url.Parse(response.Data.AuthorizeURL)
	q := target.Query()
	if q.Get("prompt") != "select_account" {
		t.Fatal("missing account chooser")
	}
	mock.setPKCE(q.Get("code_challenge"), q.Get("nonce"))
	callback := httptest.NewRequest("GET", "/oauth/google/login/callback?state="+q.Get("state")+"&code=valid", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, callback)
	if w.Code != 401 {
		t.Fatalf("unbound state: %d", w.Code)
	}
	callback.AddCookie(original)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, callback)
	if w.Code != 303 || w.Header().Get("Location") != "https://spa.example/profile?account_added=1" {
		t.Fatalf("unexpected redirect %d %s", w.Code, w.Header().Get("Location"))
	}
	list := httptest.NewRequest("GET", "/api/v1/auth/accounts", nil)
	for _, cookie := range w.Result().Cookies() {
		list.AddCookie(cookie)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, list)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "old@example.org") || !strings.Contains(w.Body.String(), "newuser@example.com") {
		t.Fatal("not both sessions listed")
	}
}

func TestLogtoSigningKey(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	input := []byte("header.payload")
	digest := sha512.Sum384(input)
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 96)
	r.FillBytes(sig[:48])
	s.FillBytes(sig[48:])
	enc := base64.RawURLEncoding.EncodeToString
	public := jwk{Kty: "EC", Crv: "P-384", Alg: "ES384", Use: "sig", X: enc(key.X.FillBytes(make([]byte, 48))), Y: enc(key.Y.FillBytes(make([]byte, 48)))}
	if err = verifyJWSSignature("ES384", public, input, sig); err != nil {
		t.Fatal(err)
	}
	if verifyJWSSignature("ES384", public, []byte("other"), sig) == nil {
		t.Fatal("invalid signature accepted")
	}
}

func TestLogtoMappedLogin(t *testing.T) {
	idp := newOIDCMock(t, "https://login.example/oidc", "app", "secret")
	cfg := testConfig(t, idp.srv.URL)
	database := setupOAuthDB(t, cfg)
	insertUser(t, database, "usr-owner", "owner@example.org", "admin")
	ctx := context.Background()
	secret, err := cfg.Seal("secret", "login:logto-work")
	if err != nil {
		t.Fatal(err)
	}
	err = database.WithTx(ctx, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if _, e := tx.Exec(ctx, `INSERT INTO groups(id,name,default_policy_id,quota_limit_bytes,created_at) VALUES('grp-team','Team','pol-local',123456,?)`, now); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,jwks_url,redirect_uri,enabled,updated_at)
 VALUES('logto-work','Work','login','oidc',?,?,?,?,?,1,?)`, idp.issuer, idp.srv.URL+"/auth", idp.srv.URL+"/token", idp.srv.URL+"/jwks", cfg.BaseURL+"/oauth/logto-work/login/callback", now); e != nil {
			return e
		}
		return db.PutSetting(ctx, tx, "login:logto-work", db.LoginConfig{ClientID: "app", SecretEnc: secret, Mapping: &db.LoginMapping{
			Name: "display", Email: "mail", Verified: "mail_verified", Tenant: "organizations", Tenants: []string{"tenant-a"}, Groups: "roles",
			Rules: []db.GroupRule{{ClaimValue: "staff", GroupID: "grp-team"}},
		}}, "usr-owner", now)
	})
	if err != nil {
		t.Fatal(err)
	}
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)
	callback := func(sub, tenant string) string {
		idp.mu.Lock()
		idp.mutate = func(m map[string]any) {
			m["sub"] = sub
			m["display"] = "Staff"
			m["mail"] = sub + "@example.org"
			m["mail_verified"] = true
			m["roles"] = []string{"admin", "staff"}
			m["organizations"] = []string{"other", tenant}
		}
		idp.mu.Unlock()
		rec, data, sid := doStart(t, mux, "logto-work", "login", "/profile", nil)
		if rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
		u, _ := url.Parse(data.AuthorizeURL)
		q := u.Query()
		if q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" {
			t.Fatal("missing PKCE or nonce")
		}
		idp.setPKCE(q.Get("code_challenge"), q.Get("nonce"))
		res := doCallback(mux, "/oauth/logto-work/login/callback", q.Get("state"), "code", "", sid.Value, nil)
		return res.Header().Get("Location")
	}
	if !strings.Contains(callback("person", "wrong"), "oidc_validation_failed") {
		t.Fatal("disallowed tenant")
	}
	if loc := callback("person", "tenant-a"); loc != "/profile" {
		t.Fatal(loc)
	}
	var group, role, tenant, name string
	var quota int64
	if err := database.QueryRow(ctx, `SELECT u.group_id,u.role,i.tenant_id,u.name,u.quota_limit_bytes FROM users u JOIN user_identities i ON u.id=i.user_id WHERE u.email='person@example.org'`).Scan(&group, &role, &tenant, &name, &quota); err != nil || group != "grp-team" || role != "user" || name != "Staff" || tenant != "tenant-a" || quota != 123456 {
		t.Fatalf("group=%s role=%s tenant=%s name=%s quota=%d err=%v", group, role, tenant, name, quota, err)
	}
	err = database.WithTx(ctx, func(tx *db.Tx) error {
		if _, e := tx.Exec(ctx, "UPDATE users SET group_id='grp-user' WHERE email='person@example.org'"); e != nil {
			return e
		}
		return db.PutSetting(ctx, tx, db.RegistrationKey, db.RegistrationPolicy{Deny: []string{"example.org"}}, "usr-owner", domain.NowUTC())
	})
	if err != nil {
		t.Fatal(err)
	}
	if loc := callback("person", "tenant-a"); loc != "/profile" {
		t.Fatal(loc)
	}
	if err := database.QueryRow(ctx, "SELECT group_id FROM users WHERE email='person@example.org'").Scan(&group); err != nil || group != "grp-user" {
		t.Fatal("overrode local group")
	}
	if loc := callback("new", "tenant-a"); !strings.Contains(loc, "registration_domain_denied") {
		t.Fatal(loc)
	}
	if auth.sessionCount() != 2 {
		t.Fatal("unexpected sessions")
	}
}

func TestQQBindThenLogin(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/token":
			if r.FormValue("client_secret") != "key" || r.FormValue("fmt") != "json" || r.FormValue("code_verifier") != "" {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"access_token": r.FormValue("code"), "expires_in": "3600"})
		case "/me":
			id := "app"
			if q.Get("access_token") == "bad" {
				id = "foreign"
			}
			json.NewEncoder(w).Encode(map[string]string{"client_id": id, "openid": "stable"})
		case "/user/get_user_info":
			if q.Get("openid") != "stable" || q.Get("oauth_consumer_key") != "app" {
				w.WriteHeader(400)
				return
			}
			w.Write([]byte(`{"ret":0,"nickname":"QQ Name"}`))
		}
	}))
	defer server.Close()
	cfg := testConfig(t, server.URL)
	database := setupOAuthDB(t, cfg)
	insertUser(t, database, "usr-qq", "qq@example.org", "user")
	ctx := context.Background()
	secret, e := cfg.Seal("key", "login:qq")
	if e != nil {
		t.Fatal(e)
	}
	e = database.WithTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,userinfo_url,redirect_uri,pkce_enabled,nonce_enabled,enabled,updated_at)
   VALUES('qq','QQ','login','oauth2',?,?,?,?,?,0,0,1,?)`, server.URL, server.URL+"/auth", server.URL+"/token", server.URL+"/me", cfg.BaseURL+"/oauth/qq/login/callback", domain.NowUTC()); err != nil {
			return err
		}
		return db.PutSetting(ctx, tx, "login:qq", db.LoginConfig{ClientID: "app", SecretEnc: secret}, "usr-qq", domain.NowUTC())
	})
	if e != nil {
		t.Fatal(e)
	}
	auth := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, auth)
	run := func(purpose, code string, p *domain.Principal) string {
		rec, data, cookie := doStart(t, mux, "qq", purpose, "/profile", p)
		if rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
		u, _ := url.Parse(data.AuthorizeURL)
		if u.Query().Get("nonce") != "" || u.Query().Get("code_challenge") != "" {
			t.Fatal("unexpected QQ parameters")
		}
		sid := ""
		if cookie != nil {
			sid = cookie.Value
		}
		result := doCallback(mux, "/oauth/qq/login/callback", u.Query().Get("state"), code, "", sid, p)
		return result.Header().Get("Location")
	}
	if !strings.Contains(run("login", "good", nil), "qq_bind_required") {
		t.Fatal("unbound QQ login")
	}
	p := &domain.Principal{UserID: "usr-qq", SessionID: "sid"}
	if !strings.Contains(run("bind", "bad", p), "oidc_validation_failed") {
		t.Fatal("foreign app accepted")
	}
	if loc := run("bind", "good", p); loc != "/profile" {
		t.Fatal(loc)
	}
	if loc := run("login", "good", nil); loc != "/profile" || auth.sessionCount() != 1 || auth.createCalls[0] != "usr-qq" {
		t.Fatal("wrong QQ login", loc)
	}
}
