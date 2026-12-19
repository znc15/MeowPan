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
