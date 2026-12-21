package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func TestIdentityDiscoveryAndSettings(t *testing.T) {
	e := newAdminEnv(t)
	e.cfg.BaseURL = "https://drive.example"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimSuffix(r.URL.Path, "/.well-known/openid-configuration")
		base := "https://" + r.Host
		d := discovery{Issuer: base + path, Auth: base + "/auth", Token: base + "/token", JWKS: base + "/keys"}
		if path == "/wrong" {
			d.Issuer = base
		}
		if path == "/remote" {
			d.Token = "https://other.example/token"
		}
		json.NewEncoder(w).Encode(d)
	}))
	defer server.Close()
	previous := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previous })
	const base = "settings/oauth-login/"
	save := func(key, path, group string, code int) db.Provider {
		body := map[string]any{"client_id": "client", "display_name": key, "enabled": true, "client_secret": "sensitive-value"}
		if key != "qq" {
			body["issuer"] = server.URL + path
			body["mapping"] = map[string]any{"tenant_claim": "organizations", "allowed_tenants": []string{"tenant"}, "groups_claim": "roles", "group_rules": []db.GroupRule{{ClaimValue: "team", GroupID: group}}}
		}
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		var p db.Provider
		if code == 200 {
			e.call("PATCH", base+key, string(data), code, &p)
		} else {
			e.call("PATCH", base+key, string(data), code, nil)
		}
		return p
	}
	save("oidc-one", "/wrong", "grp-user", 400)
	save("oidc-one", "/remote", "grp-user", 400)
	save("oidc-one", "/work", "grp-admin", 400)
	for _, key := range []string{"logto-team", "oidc-one", "oidc-two", "qq"} {
		p := save(key, "/work", "grp-user", 200)
		if !p.Available || !p.SecretConfigured || p.RedirectURI != e.cfg.BaseURL+"/oauth/"+key+"/login/callback" {
			t.Fatalf("provider not ready: %+v", p)
		}
		if key != "qq" && (p.Mapping == nil || p.Mapping.Tenant != "organizations") {
			t.Fatal("missing mapping")
		}
	}
	save("oidc-one", "/other", "grp-user", 400)
	var q db.Provider
	e.call("PATCH", base+"oidc-one", `{"enabled":false,"client_secret":""}`, 200, &q)
	if q.Available || !q.SecretConfigured {
		t.Fatal("switch did not preserve configuration")
	}
	e.checkInt(1, "SELECT COUNT(*) FROM oauth_providers WHERE provider_key='logto-team' AND scopes_json LIKE '%roles%' AND scopes_json LIKE '%organizations%'")
	e.call("PATCH", base+"logto-team", `{"mapping":{"groups_claim":"organization_roles","group_rules":[{"value":"org:staff","group_id":"grp-user"}]}}`, 200, &q)
	e.checkInt(1, "SELECT COUNT(*) FROM oauth_providers WHERE provider_key='logto-team' AND scopes_json LIKE '%urn:logto:scope:organization_roles%' AND scopes_json NOT LIKE '%scope:organizations%'")
	e.checkInt(0, "SELECT COUNT(*) FROM system_settings WHERE value_json LIKE '%sensitive-value%'")
}

func TestCustomOAuth2MIAOMCRainbowAndDelete(t *testing.T) {
	e := newAdminEnv(t)
	e.cfg.BaseURL = "https://drive.example"
	const base = "settings/oauth-login/"

	// 1. MIAOMC Passport with default base_url & custom headers
	var miaomc db.Provider
	e.call("PATCH", base+"miaomc-main", `{
		"display_name": "MIAOMC 通行证",
		"description": "游戏通行证登录",
		"enabled": true,
		"client_id": "app-miaomc-1",
		"client_secret": "sensitive-value",
		"miaomc_headers": {"app_id": "x-custom-app-id"}
	}`, 200, &miaomc)
	if miaomc.Protocol != "miaomc" || !miaomc.Custom || !miaomc.Available || !miaomc.SecretConfigured ||
		miaomc.BaseURL != "https://passport.miaomc.cn/api/v1" ||
		miaomc.AuthURL != "https://passport.miaomc.cn/api/v1/oauth/ticket/generate" ||
		miaomc.TokenURL != "https://passport.miaomc.cn/api/v1/oauth/ticket/redeem" ||
		miaomc.UserInfoURL != "https://passport.miaomc.cn/api/v1/oauth/introspect/redeem" ||
		miaomc.Issuer != "https://passport.miaomc.cn/api/v1/app-miaomc-1" ||
		miaomc.PKCEEnabled || miaomc.RequireEmail == nil || *miaomc.RequireEmail ||
		miaomc.MIAOMCHeaders == nil || miaomc.MIAOMCHeaders.AppID != "x-custom-app-id" {
		t.Fatalf("unexpected miaomc provider: %+v", miaomc)
	}

	// Reject non-HTTPS or query in MIAOMC base_url
	e.call("PATCH", base+"miaomc-bad", `{"display_name":"Bad","client_id":"a","client_secret":"s","base_url":"http://passport.example/api"}`, 400, nil)
	e.call("PATCH", base+"miaomc-bad", `{"display_name":"Bad","client_id":"a","client_secret":"s","base_url":"https://passport.example/api?x=1"}`, 400, nil)

	// 2. Rainbow Aggregate Login (strips trailing /connect.php, supports legacy rainbow_type & multi-channel rainbow_types)
	var rainbow db.Provider
	e.call("PATCH", base+"rainbow-wx", `{
		"display_name": "微信快捷登录",
		"enabled": true,
		"client_id": "10086",
		"client_secret": "sensitive-value",
		"base_url": "https://login.example.com/connect.php",
		"rainbow_type": "wx"
	}`, 200, &rainbow)
	if rainbow.Protocol != "rainbow" || !rainbow.Custom || !rainbow.Configured || !rainbow.Available ||
		rainbow.BaseURL != "https://login.example.com" ||
		rainbow.RainbowType != "wx" ||
		len(rainbow.RainbowTypes) != 1 || rainbow.RainbowTypes[0] != "wx" ||
		rainbow.AuthURL != "https://login.example.com/connect.php" ||
		rainbow.Issuer != "https://login.example.com/rainbow/10086" ||
		rainbow.RequireEmail == nil || *rainbow.RequireEmail {
		t.Fatalf("unexpected rainbow provider: %+v", rainbow)
	}
	e.call("PATCH", base+"rainbow-bad", `{"display_name":"Bad","client_id":"1","client_secret":"s","rainbow_type":"bad/type"}`, 400, nil)
	e.call("PATCH", base+"rainbow-bad", `{"display_name":"Bad","client_id":"1","client_secret":"s","rainbow_types":[]}`, 400, nil)
	e.call("PATCH", base+"rainbow-bad", `{"display_name":"Bad","client_id":"1","client_secret":"s","rainbow_types":["qq","bad/type"]}`, 400, nil)
	e.call("PATCH", base+"rainbow-bad", `{"display_name":"Bad","client_id":"1","client_secret":"s","rainbow_types":["c1","c2","c3","c4","c5","c6","c7","c8","c9","c10","c11","c12","c13","c14","c15","c16","c17"]}`, 400, nil)
	e.call("PATCH", base+"github", `{"rainbow_types":["qq"]}`, 400, nil)

	// Multi-channel Rainbow deduplicates & lowercases, preserves order, and persists single site issuer
	var rainbowMulti db.Provider
	e.call("PATCH", base+"rainbow-multi", `{
		"display_name": "彩虹聚合登录",
		"enabled": true,
		"client_id": "10099",
		"client_secret": "sensitive-value",
		"base_url": "https://login.example.com",
		"rainbow_types": ["QQ", "wx", "alipay", "qq"]
	}`, 200, &rainbowMulti)
	if rainbowMulti.RainbowType != "qq" ||
		len(rainbowMulti.RainbowTypes) != 3 ||
		rainbowMulti.RainbowTypes[0] != "qq" || rainbowMulti.RainbowTypes[1] != "wx" || rainbowMulti.RainbowTypes[2] != "alipay" ||
		rainbowMulti.Issuer != "https://login.example.com/rainbow/10099" || !rainbowMulti.Configured || !rainbowMulti.Available {
		t.Fatalf("unexpected multi-channel rainbow provider: %+v", rainbowMulti)
	}
	// Updating enabled flag preserves existing rainbow_types
	e.call("PATCH", base+"rainbow-multi", `{"enabled": false}`, 200, &rainbowMulti)
	if rainbowMulti.Available || len(rainbowMulti.RainbowTypes) != 3 || rainbowMulti.RainbowTypes[1] != "wx" {
		t.Fatalf("expected rainbow_types preserved on toggle: %+v", rainbowMulti)
	}
	// Re-enable for PublicProviders check
	e.call("PATCH", base+"rainbow-multi", `{"enabled": true}`, 200, &rainbowMulti)
	// Brand-new Rainbow with neither rainbow_types nor rainbow_type defaults to ["qq"]
	var rainbowDefault db.Provider
	e.call("PATCH", base+"rainbow-def", `{"display_name":"默认彩虹","enabled":true,"client_id":"10100","client_secret":"sensitive-value"}`, 200, &rainbowDefault)
	if rainbowDefault.RainbowType != "qq" || len(rainbowDefault.RainbowTypes) != 1 || rainbowDefault.RainbowTypes[0] != "qq" {
		t.Fatalf("unexpected default rainbow channels: %+v", rainbowDefault)
	}

	// 3. Custom OAuth2 with explicit endpoints, scopes, mapping, trust_email
	var oauth2Prov db.Provider
	e.call("PATCH", base+"oauth2-corp", `{
		"display_name": "企业 OAuth2",
		"enabled": true,
		"client_id": "corp-id",
		"client_secret": "sensitive-value",
		"auth_url": "https://auth.corp.example/oauth/authorize",
		"token_url": "https://auth.corp.example/oauth/token",
		"userinfo_url": "https://auth.corp.example/api/userinfo",
		"scopes": ["read:user", "read:email"],
		"pkce_enabled": true,
		"basic_auth": true,
		"trust_email": true,
		"require_email": false,
		"mapping": {
			"subject_claim": "data.uid",
			"name_claim": "data.nickname",
			"email_claim": "data.email",
			"groups_claim": "data.roles",
			"group_rules": [{"value": "member", "group_id": "grp-user"}]
		}
	}`, 200, &oauth2Prov)
	if oauth2Prov.Protocol != "oauth2" || !oauth2Prov.Custom || !oauth2Prov.Available ||
		!oauth2Prov.PKCEEnabled || !oauth2Prov.BasicAuth || !oauth2Prov.TrustEmail ||
		oauth2Prov.Issuer != "https://auth.corp.example" ||
		len(oauth2Prov.Scopes) != 2 || oauth2Prov.Scopes[0] != "read:user" ||
		oauth2Prov.Mapping == nil || oauth2Prov.Mapping.Subject != "data.uid" {
		t.Fatalf("unexpected custom oauth2 provider: %+v", oauth2Prov)
	}

	// Verify PublicProviders exposes protocol, rainbow_type, and rainbow_types (only for rainbow)
	pub, err := db.PublicProviders(t.Context(), e.db, e.cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	foundRainbow, foundMulti, foundMIAOMC := false, false, false
	for _, item := range pub {
		switch item["provider_key"] {
		case "rainbow-wx":
			foundRainbow = true
			rts, ok := item["rainbow_types"].([]string)
			if item["protocol"] != "rainbow" || item["rainbow_type"] != "wx" || !ok || len(rts) != 1 || rts[0] != "wx" || item["enabled"] != true {
				t.Fatalf("public rainbow mismatch: %+v", item)
			}
		case "rainbow-multi":
			foundMulti = true
			rts, ok := item["rainbow_types"].([]string)
			if item["protocol"] != "rainbow" || item["rainbow_type"] != "qq" || !ok || len(rts) != 3 || rts[0] != "qq" || rts[1] != "wx" || rts[2] != "alipay" || item["enabled"] != true {
				t.Fatalf("public multi rainbow mismatch: %+v", item)
			}
		case "miaomc-main":
			foundMIAOMC = true
			if item["protocol"] != "miaomc" || item["rainbow_type"] != nil || item["rainbow_types"] != nil || item["enabled"] != true {
				t.Fatalf("public miaomc mismatch: %+v", item)
			}
		}
	}
	if !foundRainbow || !foundMulti || !foundMIAOMC {
		t.Fatalf("missing custom providers in PublicProviders: %+v", pub)
	}

	// Missing provider and non-login provider return 404
	e.call("DELETE", base+"custom-missing", "", 404, nil)
	e.call("DELETE", base+"google_drive", "", 404, nil)

	// Insert dependent oauth_states and user_identities to verify full transactional cleanup for custom provider
	e.exec(`INSERT INTO oauth_states(state_hash,session_id,user_id,provider_key,purpose,redirect_uri,return_to,code_verifier_enc,nonce,expires_at,created_at) VALUES('h1','s1','','miaomc-main','login','https://drive.example/oauth/miaomc-main/login/callback','/','','','2099-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	e.exec(`INSERT INTO user_identities(id,user_id,provider_key,issuer,subject,email,email_verified,tenant_id,display_name,created_at,updated_at) VALUES('idn-m1','usr-admin','miaomc-main','iss','sub','','0','','n','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)

	e.call("DELETE", base+"miaomc-main", "", 204, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM oauth_providers WHERE provider_key='miaomc-main'")
	e.checkInt(0, "SELECT COUNT(*) FROM oauth_states WHERE provider_key='miaomc-main'")
	e.checkInt(0, "SELECT COUNT(*) FROM user_identities WHERE provider_key='miaomc-main'")
	e.checkInt(0, "SELECT COUNT(*) FROM system_settings WHERE key IN ('provider:miaomc-main','login:miaomc-main')")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.login.delete' AND target_id='miaomc-main'")
	e.checkInt(0, "SELECT COUNT(*) FROM system_settings WHERE value_json LIKE '%sensitive-value%'")
}

func TestBuiltinAndQQDeleteAndReconfigure(t *testing.T) {
	e := newAdminEnv(t)
	e.cfg.BaseURL = "https://drive.example"
	e.cfg.GitHubLogin.RedirectURI = e.cfg.BaseURL + "/oauth/github/login/callback"
	const base = "settings/oauth-login/"

	findProvider := func(key string) (db.Provider, bool) {
		var list []db.Provider
		e.call("GET", "settings/oauth-login", "", 200, &list)
		for _, p := range list {
			if p.ProviderKey == key {
				return p, true
			}
		}
		return db.Provider{}, false
	}

	// Unconfigured built-ins start with configured=false, enabled=false, available=false
	for _, key := range []string{"google", "entra", "github"} {
		p, ok := findProvider(key)
		if !ok {
			t.Fatalf("missing seeded built-in %s", key)
		}
		if p.Configured || p.Enabled || p.Ready || p.Available {
			t.Fatalf("expected unconfigured built-in %s: %+v", key, p)
		}
	}

	// Configure GitHub via PATCH
	var gh db.Provider
	e.call("PATCH", base+"github", `{
		"display_name": "GitHub",
		"enabled": true,
		"client_id": "gh-client-1",
		"client_secret": "sensitive-value"
	}`, 200, &gh)
	if !gh.Configured || !gh.Enabled || !gh.Ready || !gh.Available || !gh.SecretConfigured || gh.ClientID != "gh-client-1" {
		t.Fatalf("expected configured github: %+v", gh)
	}

	// Insert dependent states and identities, then DELETE github
	e.exec(`INSERT INTO oauth_states(state_hash,session_id,user_id,provider_key,purpose,redirect_uri,return_to,code_verifier_enc,nonce,expires_at,created_at) VALUES('h-gh','s-gh','','github','login','https://drive.example/oauth/github/login/callback','/','','','2099-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	e.exec(`INSERT INTO user_identities(id,user_id,provider_key,issuer,subject,email,email_verified,tenant_id,display_name,created_at,updated_at) VALUES('idn-gh1','usr-admin','github','https://github.com','gh-42','','0','','gh','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)

	e.call("DELETE", base+"github", "", 204, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM oauth_providers WHERE provider_key='github' AND enabled=0")
	e.checkInt(0, "SELECT COUNT(*) FROM oauth_states WHERE provider_key='github'")
	e.checkInt(0, "SELECT COUNT(*) FROM user_identities WHERE provider_key='github'")
	e.checkInt(0, "SELECT COUNT(*) FROM system_settings WHERE key IN ('provider:github','login:github')")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.login.delete' AND target_id='github'")

	clearedGH, ok := findProvider("github")
	if !ok {
		t.Fatal("seeded github row should remain")
	}
	if clearedGH.Configured || clearedGH.Enabled || clearedGH.Ready || clearedGH.Available || clearedGH.SecretConfigured || clearedGH.ClientID != "" {
		t.Fatalf("expected cleared github after delete: %+v", clearedGH)
	}

	// Re-configuring GitHub via PATCH restores configured, ready, and available
	var restoredGH db.Provider
	e.call("PATCH", base+"github", `{
		"display_name": "GitHub",
		"enabled": true,
		"client_id": "gh-client-2",
		"client_secret": "sensitive-value"
	}`, 200, &restoredGH)
	if !restoredGH.Configured || !restoredGH.Enabled || !restoredGH.Ready || !restoredGH.Available || !restoredGH.SecretConfigured || restoredGH.ClientID != "gh-client-2" {
		t.Fatalf("expected restored github: %+v", restoredGH)
	}

	// Configure QQ, delete it (removes oauth_providers row), verify 404 on second delete, then re-configure
	var qq db.Provider
	e.call("PATCH", base+"qq", `{
		"display_name": "QQ 互联",
		"enabled": true,
		"client_id": "qq-app-1",
		"client_secret": "sensitive-value"
	}`, 200, &qq)
	if !qq.Configured || !qq.Enabled || !qq.Ready || !qq.Available {
		t.Fatalf("expected configured qq: %+v", qq)
	}
	e.exec(`INSERT INTO oauth_states(state_hash,session_id,user_id,provider_key,purpose,redirect_uri,return_to,code_verifier_enc,nonce,expires_at,created_at) VALUES('h-qq','s-qq','','qq','login','https://drive.example/oauth/qq/login/callback','/','','','2099-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	e.exec(`INSERT INTO user_identities(id,user_id,provider_key,issuer,subject,email,email_verified,tenant_id,display_name,created_at,updated_at) VALUES('idn-qq1','usr-admin','qq','https://graph.qq.com','qq-42','','0','','qq','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)

	e.call("DELETE", base+"qq", "", 204, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM oauth_providers WHERE provider_key='qq'")
	e.checkInt(0, "SELECT COUNT(*) FROM oauth_states WHERE provider_key='qq'")
	e.checkInt(0, "SELECT COUNT(*) FROM user_identities WHERE provider_key='qq'")
	e.checkInt(0, "SELECT COUNT(*) FROM system_settings WHERE key IN ('provider:qq','login:qq')")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.login.delete' AND target_id='qq'")
	if _, ok := findProvider("qq"); ok {
		t.Fatal("qq should be absent from login providers after delete")
	}
	e.call("DELETE", base+"qq", "", 404, nil)

	var restoredQQ db.Provider
	e.call("PATCH", base+"qq", `{
		"display_name": "QQ 互联",
		"enabled": true,
		"client_id": "qq-app-2",
		"client_secret": "sensitive-value"
	}`, 200, &restoredQQ)
	if !restoredQQ.Configured || !restoredQQ.Enabled || !restoredQQ.Ready || !restoredQQ.Available || restoredQQ.ClientID != "qq-app-2" {
		t.Fatalf("expected restored qq: %+v", restoredQQ)
	}
}

func TestIdentityInstanceSaveAndDeleteAuthPolicy(t *testing.T) {
	e := newAdminEnv(t)
	e.cfg.BaseURL = "https://drive.example"
	e.auth.denyRecentAuth = true

	const target = "/api/v1/admin/settings/oauth-login/miaomc-stale"
	payload := `{
		"display_name": "MIAOMC 通行证",
		"enabled": true,
		"client_id": "app-miaomc-stale",
		"client_secret": "sensitive-value"
	}`

	// Browser admin session without recent auth (>15m) can save and delete.
	var created db.Provider
	e.call("PATCH", "settings/oauth-login/miaomc-stale", payload, http.StatusOK, &created)
	if created.ProviderKey != "miaomc-stale" || created.Protocol != "miaomc" || !created.Available {
		t.Fatalf("unexpected miaomc provider: %+v", created)
	}

	// API token principal is still rejected with 403 on both PATCH and DELETE.
	tokenPrincipal := &domain.Principal{
		UserID:     "usr-admin",
		Email:      "admin@test.local",
		Role:       domain.RoleAdmin,
		TokenScope: "admin:write",
	}
	doWithToken := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req = req.WithContext(domain.ContextWithPrincipal(req.Context(), tokenPrincipal))
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := doWithToken(http.MethodPatch, payload); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for API token PATCH, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doWithToken(http.MethodDelete, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for API token DELETE, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Browser admin session without recent auth can delete the provider.
	e.call("DELETE", "settings/oauth-login/miaomc-stale", "", http.StatusNoContent, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM oauth_providers WHERE provider_key='miaomc-stale'")
}
