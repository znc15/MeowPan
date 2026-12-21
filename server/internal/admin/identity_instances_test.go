package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/db"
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

	// 2. Rainbow Aggregate Login (strips trailing /connect.php, validates rainbow_type)
	var rainbow db.Provider
	e.call("PATCH", base+"rainbow-wx", `{
		"display_name": "微信快捷登录",
		"enabled": true,
		"client_id": "10086",
		"client_secret": "sensitive-value",
		"base_url": "https://login.example.com/connect.php",
		"rainbow_type": "wx"
	}`, 200, &rainbow)
	if rainbow.Protocol != "rainbow" || !rainbow.Custom || !rainbow.Available ||
		rainbow.BaseURL != "https://login.example.com" ||
		rainbow.RainbowType != "wx" ||
		rainbow.AuthURL != "https://login.example.com/connect.php" ||
		rainbow.Issuer != "https://login.example.com/rainbow/10086/wx" ||
		rainbow.RequireEmail == nil || *rainbow.RequireEmail {
		t.Fatalf("unexpected rainbow provider: %+v", rainbow)
	}
	e.call("PATCH", base+"rainbow-bad", `{"display_name":"Bad","client_id":"1","client_secret":"s","rainbow_type":"bad/type"}`, 400, nil)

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

	// Verify PublicProviders exposes protocol and rainbow_type (only for rainbow)
	pub, err := db.PublicProviders(t.Context(), e.db, e.cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	foundRainbow, foundMIAOMC := false, false
	for _, item := range pub {
		switch item["provider_key"] {
		case "rainbow-wx":
			foundRainbow = true
			if item["protocol"] != "rainbow" || item["rainbow_type"] != "wx" || item["enabled"] != true {
				t.Fatalf("public rainbow mismatch: %+v", item)
			}
		case "miaomc-main":
			foundMIAOMC = true
			if item["protocol"] != "miaomc" || item["rainbow_type"] != nil || item["enabled"] != true {
				t.Fatalf("public miaomc mismatch: %+v", item)
			}
		}
	}
	if !foundRainbow || !foundMIAOMC {
		t.Fatalf("missing custom providers in PublicProviders: %+v", pub)
	}

	// Built-in providers cannot be deleted
	for _, builtin := range []string{"google", "entra", "github", "qq"} {
		e.call("DELETE", base+builtin, "", 400, nil)
	}
	// Missing custom provider returns 404
	e.call("DELETE", base+"custom-missing", "", 404, nil)

	// Insert dependent oauth_states and user_identities to verify full transactional cleanup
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
