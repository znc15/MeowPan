package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/storage"
)

type data = map[string]any

func TestUpgradeJourney(t *testing.T) {
	ctx := t.Context()
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rpc" {
			var rpc struct {
				Method string
				Params []any
			}
			_ = json.NewDecoder(r.Body).Decode(&rpc)
			if len(rpc.Params) < 2 || rpc.Params[0] != "token:rpc-test" {
				w.WriteHeader(401)
				return
			}
			if rpc.Method == "aria2.addUri" {
				fmt.Fprint(w, `{"result":"gid"}`)
			} else {
				fmt.Fprint(w, `{"result":{"status":"complete","totalLength":"9","completedLength":"9"}}`)
			}
			return
		}
		if r.URL.Path == "/token" {
			if r.FormValue("code_verifier") == "" || r.FormValue("client_secret") != "stored-secret" {
				w.WriteHeader(400)
				return
			}
			fmt.Fprint(w, `{"access_token":"external-access","refresh_token":"external-refresh","expires_in":3600}`)
			return
		}
		fmt.Fprint(w, "offline file")
	}))
	defer remote.Close()
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	cfg.DatabaseURL = filepath.Join(cfg.DataDir, "v2.db")
	cfg.CookieSecure = false
	cfg.AdminPasswordExplicit = false
	cfg.GoogleDrive.TokenURL = remote.URL + "/token"
	app, e := BuildApp(ctx, cfg, "")
	if e != nil {
		t.Fatal(e)
	}
	defer app.DB.Close()
	ts := httptest.NewServer(app.Handler)
	defer ts.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var csrf, bearer, davLogin, davPassword string
	raw := func(method, target string, body any, status int, headers ...string) []byte {
		t.Helper()
		var b []byte
		if txt, ok := body.(string); ok {
			b = []byte(txt)
		} else if body != nil {
			b, _ = json.Marshal(body)
		}
		req, e := http.NewRequest(method, ts.URL+target, bytes.NewReader(b))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(target, "/dav/") {
			req.SetBasicAuth(davLogin, davPassword)
			req.Header.Set("Content-Type", "text/plain")
		} else if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		} else if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		for i := 0; i < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		out, e := io.ReadAll(res.Body)
		if e != nil {
			t.Fatal(e)
		}
		if res.StatusCode != status {
			var env struct{ Error struct{ Message string } }
			_ = json.Unmarshal(out, &env)
			t.Fatalf("%s %s status %d want %d: %s", method, strings.Split(target, "?")[0], res.StatusCode, status, env.Error.Message)
		}
		if status == 303 {
			return []byte(res.Header.Get("Location"))
		}
		return out
	}
	call := func(m, path string, b any, code int) data {
		t.Helper()
		out := raw(m, "/api/v1/"+path, b, code)
		var env struct{ Data data }
		if code < 300 && code != 204 {
			if e := json.Unmarshal(out, &env); e != nil {
				t.Fatal(e)
			}
		}
		return env.Data
	}
	creds := data{"email": "upgrade@example.test", "name": "Tom", "password": "Test-Password-8765"}
	csrf = call("POST", "auth/register", creds, 201)["csrf_token"].(string)
	draft := data{"driver": "local", "name": "test", "label": "test", "group_ids": []string{"grp-user"}}
	if call("POST", "admin/policies/test", draft, 200)["healthy"] != true {
		t.Fatal("local probe")
	}
	policy := call("POST", "admin/policies", draft, 201)
	var check string
	if app.DB.QueryRow(ctx, "SELECT default_policy_id FROM groups WHERE id='grp-user'").Scan(&check) != nil || check != policy["id"] {
		t.Fatal("assignment")
	}
	for _, k := range []string{"google", "entra", "github"} {
		v := call("PATCH", "admin/settings/oauth-login/"+k, data{"enabled": true, "client_id": "app-client", "client_secret": "stored-secret"}, 200)
		if v["available"] != true || v["secret_configured"] != true || v["client_secret"] != nil {
			t.Fatal("provider")
		}
		if app.DB.QueryRow(ctx, "SELECT value_json FROM system_settings WHERE key=?", "login:"+k).Scan(&check) != nil || strings.Contains(check, "stored-secret") {
			t.Fatal("secret persisted")
		}
	}
	call("PATCH", "admin/settings/oauth-login/google", data{"client_secret": ""}, 200)
	if !bytes.Contains(raw("POST", "/api/v1/oauth/google/start", data{"purpose": "login"}, 200), []byte("app-client")) {
		t.Fatal("hot reload")
	}
	flow := call("POST", "admin/policies/oauth/start", data{"driver": "google_drive", "client_id": "example", "client_secret": "stored-secret"}, 200)
	callback := "/oauth/admin/storage/google_drive/callback?code=temporary&state=" + url.QueryEscape(flow["state"].(string))
	redirect, _ := url.Parse(string(raw("GET", callback, nil, 303)))
	ticket := redirect.Query().Get("oauth_ticket")
	if ticket == "" || bytes.Contains(raw("GET", callback, nil, 303), []byte("oauth_status=ok")) {
		t.Fatal("state not consumed")
	}
	drive := data{"name": "cloud", "label": "cloud", "driver": "google_drive", "oauth_ticket": ticket}
	pol := call("POST", "admin/policies", drive, 201)
	if app.DB.QueryRow(ctx, "SELECT options_json FROM storage_policies WHERE id=?", pol["id"]).Scan(&check) != nil || strings.Contains(check, "external-") || strings.Contains(check, "stored-secret") {
		t.Fatal("storage encryption")
	}
	drive["name"] = "replay"
	call("POST", "admin/policies", drive, 400)
	reauth := call("POST", "admin/policies/oauth/start", data{"driver": "google_drive", "client_id": "example", "client_secret": "", "policy_id": pol["id"]}, 200)
	redirect, _ = url.Parse(string(raw("GET", "/oauth/admin/storage/google_drive/callback?code=renew&state="+url.QueryEscape(reauth["state"].(string)), nil, 303)))
	if redirect.Query().Get("oauth_status") != "ok" || redirect.Query().Get("policy_id") != pol["id"] || redirect.Query().Has("oauth_ticket") {
		t.Fatal("policy reauthorization with unchanged secret")
	}
	for _, scope := range []string{"read", "write"} {
		v := call("POST", "auth/tokens", data{"name": "test", "scope": scope}, 201)
		bearer = v["token"].(string)
		call("GET", "auth/me", nil, 200)
		status := 403
		if scope == "write" {
			status = 201
		}
		call("POST", "folders", data{"name": "token-folder"}, status)
		token := bearer
		bearer = ""
		call("DELETE", "auth/tokens/"+v["id"].(string), nil, 204)
		bearer = token
		call("GET", "auth/me", nil, 401)
		bearer = ""
	}
	md := call("POST", "files/markdown", data{"name": "note.md", "content": "old"}, 201)
	id := md["id"].(string)
	if call("PUT", "files/"+id+"/content", data{"content": "hello"}, 200)["version"] != float64(2) {
		t.Fatal("version")
	}
	var count int
	if app.DB.QueryRow(ctx, "SELECT COUNT(*) FROM node_versions WHERE node_id=?", id).Scan(&count) != nil || count != 2 {
		t.Fatal("versions")
	}
	z := raw("POST", "/api/v1/files/archive", data{"node_ids": []string{id}}, 200)
	zr, e := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if e != nil || len(zr.File) != 1 || zr.File[0].Name != "note.md" {
		t.Fatal("zip", e)
	}
	link := call("POST", "files/"+id+"/direct-links", data{"max_downloads": 1}, 201)
	u, _ := url.Parse(link["url"].(string))
	if string(raw("GET", u.Path, nil, 206, "Range", "bytes=1-3")) != "ell" {
		t.Fatal("range")
	}
	raw("GET", u.Path, nil, 404)
	if app.DB.QueryRow(ctx, "SELECT token FROM direct_links WHERE id=?", link["id"]).Scan(&check) != nil || strings.Contains(u.Path, check) {
		t.Fatal("direct link encryption")
	}
	call("DELETE", "direct-links/"+link["id"].(string), nil, 204)
	t.Run("folder credentials", func(t *testing.T) {
		root := call("POST", "folders", data{"name": "exports"}, 201)["id"].(string)
		child := call("POST", "folders", data{"name": "docs", "parent_id": root}, 201)["id"].(string)
		doc := call("POST", "files/markdown", data{"name": "shared", "parent_id": child, "content": "report"}, 201)["id"].(string)
		call("POST", "auth/tokens", data{"name": "bad", "scope": "folder_read", "folder_id": doc}, 400)
		call("POST", "auth/tokens", data{"name": "bad", "scope": "write", "folder_id": root}, 400)
		for _, scope := range []string{"folder_list", "folder_read"} {
			v := call("POST", "auth/tokens", data{"name": scope, "scope": scope, "folder_id": root}, 201)
			if v["folder_name"] != "exports" {
				t.Fatal("missing bound folder")
			}
			bearer = v["token"].(string)
			for _, path := range []string{"files?parent_id=root", "files?scope=all&parent_id=" + root, "browse?parent_id=" + child, "auth/me", "files/" + id + "/preview", "files/" + id + "/download", "auth/me/space-report", "admin/overview"} {
				raw("GET", "/api/v1/"+path, nil, 403)
			}
			raw("POST", "/api/v1/folders", data{"name": "no", "parent_id": child}, 403)
			if !bytes.Contains(raw("GET", "/api/v1/files?parent_id="+root, nil, 200), []byte(child)) || !bytes.Contains(raw("GET", "/api/v1/files?parent_id="+child, nil, 200), []byte(doc)) {
				t.Fatal("missing children")
			}
			want := 403
			if scope == "folder_read" {
				want = 200
			}
			raw("GET", "/api/v1/files/"+doc+"/preview", nil, want)
			raw("HEAD", "/api/v1/files/"+doc+"/download", nil, want)
			raw("GET", "/api/v1/files/"+doc+"/download", nil, want)
			bearer = ""
			if scope == "folder_read" {
				call("PATCH", "files/"+child, data{"parent_id": "root"}, 200)
				bearer = v["token"].(string)
				raw("GET", "/api/v1/files?parent_id="+child, nil, 403)
				raw("GET", "/api/v1/files/"+doc+"/download", nil, 403)
				bearer = ""
			}
			call("DELETE", "auth/tokens/"+v["id"].(string), nil, 204)
			bearer = v["token"].(string)
			raw("GET", "/api/v1/files?parent_id="+root, nil, 401)
			bearer = ""
		}
	})
	account := call("POST", "webdav/accounts", data{"name": "client"}, 201)
	davLogin = account["username"].(string)
	davPassword = account["password"].(string)
	raw("OPTIONS", "/dav/", nil, 200)
	raw("MKCOL", "/dav/a", nil, 201)
	raw("PUT", "/dav/a/file", "dav text", 201)
	if !bytes.Contains(raw("PROPFIND", "/dav/a", nil, 207, "Depth", "1"), []byte("/dav/a/file")) {
		t.Fatal("listing")
	}
	if string(raw("GET", "/dav/a/file", nil, 200)) != "dav text" {
		t.Fatal("dav")
	}
	raw("HEAD", "/dav/a/file", nil, 200)
	raw("COPY", "/dav/a/file", nil, 201, "Destination", ts.URL+"/dav/a/copy")
	raw("MOVE", "/dav/a/copy", nil, 201, "Destination", ts.URL+"/dav/a/new")
	raw("DELETE", "/dav/a/new", nil, 204)
	call("PATCH", "webdav/accounts/"+account["id"].(string), data{"read_only": true}, 200)
	raw("PUT", "/dav/b", "read only", 403)
	if call("GET", "auth/me/stats", nil, 200)["webdav_account_count"] != float64(1) {
		t.Fatal("stats")
	}
	v := call("POST", "billing/orders", data{"type": "plan", "product_id": "plan-pro", "cycle": "monthly"}, 201)
	order := "billing/orders/" + v["id"].(string)
	call("POST", order+"/pay", nil, 400)
	call("POST", order+"/pay", data{"payment_method": "mock"}, 400)
	if call("GET", order, nil, 200)["status"] != "pending" {
		t.Fatal("unverified order received benefits")
	}
	var credit struct{ Data []data }
	json.Unmarshal(raw("POST", "/api/v1/admin/billing/redeem-codes", data{"type": "points", "points": 5000, "count": 1}, 201), &credit)
	if len(credit.Data) != 1 {
		t.Fatal("points redemption code")
	}
	call("POST", "billing/redeem", data{"code": credit.Data[0]["code"]}, 200)
	points := data{"payment_method": "points"}
	paid := call("POST", order+"/pay", points, 200)
	if paid["status"] != "paid" || paid["amount_cents"] != float64(1900) || paid["expires_at"] != call("POST", order+"/pay", points, 200)["expires_at"] {
		t.Fatal("order")
	}
	var codes struct{ Data []data }
	json.Unmarshal(raw("POST", "/api/v1/admin/billing/redeem-codes", data{"type": "quota", "quota_bytes": "2000", "count": 2, "max_uses": 2}, 201), &codes)
	if len(codes.Data) != 2 {
		t.Fatal("codes")
	}
	code := data{"code": codes.Data[0]["code"]}
	if app.DB.QueryRow(ctx, "SELECT code FROM redeem_codes WHERE id=?", codes.Data[0]["id"]).Scan(&check) != nil || check == code["code"] {
		t.Fatal("unencrypted code")
	}
	if bytes.Contains(raw("GET", "/api/v1/admin/billing/redeem-codes", nil, 200), []byte(code["code"].(string))) {
		t.Fatal("redeem code exposed after creation")
	}
	if call("POST", "billing/redeem", code, 200)["membership"].(data)["quota_limit_bytes"] != "500000002000" {
		t.Fatal("quota")
	}
	call("POST", "billing/redeem", code, 409)
	renew := call("POST", "billing/orders", data{"type": "plan", "product_id": "plan-pro", "cycle": "monthly"}, 201)
	renewalPath := "billing/orders/" + renew["id"].(string)
	second := call("POST", renewalPath+"/pay", points, 200)
	call("PATCH", "admin/"+order, data{"status": "refunded"}, 200)
	remaining := call("GET", "billing/catalog", nil, 200)["membership"].(data)
	if remaining["plan_id"] != "plan-pro" || remaining["expires_at"].(string) >= second["expires_at"].(string) {
		t.Fatal("renewal refund")
	}
	call("PATCH", "admin/"+renewalPath, data{"status": "refunded"}, 200)
	remaining = call("GET", "billing/catalog", nil, 200)["membership"].(data)
	if remaining["group_id"] != "grp-admin" || remaining["extra_quota_bytes"] != "2000" {
		t.Fatal("refund must restore initial group without dropping quota grants")
	}
	plan := call("POST", "admin/billing/plans", data{"name": "test", "quota_bytes": "99999", "group_id": "grp-user", "benefits": []string{"test"}}, 201)
	planPath := "admin/billing/plans/" + plan["id"].(string)
	call("PATCH", planPath, data{"name": "new"}, 200)
	call("DELETE", planPath, nil, 204)
	if call("GET", "admin/billing/orders?status=refunded&page=1&limit=5", nil, 200)["total"] != float64(2) {
		t.Fatal("admin refund filter")
	}
	pack := call("POST", "admin/billing/packs", data{"name": "test", "price_cents": 10, "quota_bytes": "100", "duration_days": 1}, 201)
	v = call("POST", "billing/orders", data{"type": "pack", "product_id": pack["id"], "cycle": "once"}, 201)
	for range 2 {
		call("POST", "billing/orders/"+v["id"].(string)+"/pay", points, 200)
	}
	if call("GET", "billing/catalog", nil, 200)["membership"].(data)["extra_quota_bytes"] != "2100" {
		t.Fatal("duplicate pack")
	}
	if _, e = app.DB.Exec(ctx, "UPDATE billing_grants SET expires_at='2020-01-01T00:00:00Z' WHERE source_id=?", v["id"]); e != nil {
		t.Fatal(e)
	}
	if call("GET", "billing/catalog", nil, 200)["membership"].(data)["extra_quota_bytes"] != "2000" {
		t.Fatal("pack expiry")
	}
	service := files.NewService(app.DB, cfg, auth.NewService(app.DB, cfg), storage.NewRegistry(app.DB, cfg), app.JobRunner)
	run := func(allow bool, want string) {
		app.JobRunner.ConfigureOffline(cfg, service, nil)
		if allow {
			app.JobRunner.ConfigureOffline(cfg, service, http.DefaultTransport)
		}
		j := call("POST", "jobs/offline", data{"url": remote.URL + "/file.txt"}, 201)
		c, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); app.JobRunner.Start(c) }()
		defer func() { cancel(); <-done }()
		for range 200 {
			var status, result string
			if app.DB.QueryRow(ctx, "SELECT status,result_json FROM jobs WHERE id=?", j["id"]).Scan(&status, &result) == nil && status == want {
				if allow {
					var res data
					json.Unmarshal([]byte(result), &res)
					if string(raw("GET", "/api/v1/files/"+res["node_id"].(string)+"/download", nil, 200)) != "offline file" {
						t.Fatal("offline bytes")
					}
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("offline", want)
	}
	run(false, "failed")
	run(true, "succeeded")
	settings := call("PATCH", "admin/settings", data{"aria2_enabled": true, "aria2_rpc_url": remote.URL + "/rpc", "aria2_rpc_secret": "rpc-test", "offline_max_size_bytes": "1000"}, 200)
	if settings["aria2_secret_configured"] != true || settings["aria2_rpc_secret"] != nil {
		t.Fatal("RPC config")
	}
	if app.DB.QueryRow(ctx, "SELECT value_json FROM system_settings WHERE key='secret:aria2'").Scan(&check) != nil || strings.Contains(check, "rpc-test") {
		t.Fatal("rpc plaintext")
	}
	j := call("POST", "jobs/offline", data{"url": "magnet:?xt=urn:btih:0123456789012345678901234567890123456789"}, 201)
	jobPath := "jobs/" + j["id"].(string)
	call("POST", jobPath+"/cancel", nil, 200)
	call("POST", jobPath+"/retry", nil, 200)
	c, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); app.JobRunner.Start(c) }()
	var status string
	for range 100 {
		if app.DB.QueryRow(ctx, "SELECT status FROM jobs WHERE id=?", j["id"]).Scan(&status) == nil && status == "succeeded" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if status != "succeeded" {
		t.Fatal("aria2", status)
	}
	call("PATCH", "admin/settings", data{"download_enabled": false, "billing_enabled": false, "offline_enabled": false}, 200)
	call("GET", "billing/catalog", nil, 403)
	call("POST", "jobs/offline", data{"url": remote.URL}, 403)
	call("GET", "files/"+id+"/download", nil, 403)
	call("PATCH", "admin/settings", data{"download_enabled": true, "billing_enabled": true, "offline_enabled": true}, 200)

	setup := call("POST", "auth/2fa/setup", nil, 200)
	if app.DB.QueryRow(ctx, "SELECT secret_enc FROM user_totp").Scan(&check) != nil || strings.Contains(check, setup["secret"].(string)) {
		t.Fatal("totp encryption")
	}
	key, e := base32.StdEncoding.DecodeString(setup["secret"].(string))
	if e != nil {
		t.Fatal(e)
	}
	mac := hmac.New(sha1.New, key)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(time.Now().Unix()/30)))
	b := mac.Sum(nil)
	otp := fmt.Sprintf("%06d", (binary.BigEndian.Uint32(b[b[19]&15:])&0x7fffffff)%1000000)
	call("POST", "auth/2fa/verify", data{"code": otp}, 200)
	delete(creds, "name")
	if !bytes.Contains(raw("POST", "/api/v1/auth/login", creds, 401), []byte("MFA_REQUIRED")) {
		t.Fatal("challenge")
	}
	creds["totp_code"] = otp
	csrf = call("POST", "auth/login", creds, 200)["csrf_token"].(string)
	call("POST", "auth/2fa/disable", data{"password": creds["password"]}, 200)
	call("DELETE", "auth/sessions", nil, 204)
	csrf = call("POST", "auth/register", data{"email": "regular@example.test", "password": "Regular-User-876", "name": "Regular"}, 201)["csrf_token"].(string)
	catalog := call("GET", "billing/catalog", nil, 200)
	if catalog["membership"].(data)["quota_limit_bytes"] != catalog["plans"].([]any)[0].(data)["quota_bytes"] {
		t.Fatal("free quota differs from new user baseline")
	}
	call("GET", "drive/providers", nil, 403)
	call("GET", "admin/settings/oauth-login", nil, 403)
	call("POST", order+"/pay", points, 404)

}
