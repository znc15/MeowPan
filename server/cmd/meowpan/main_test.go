package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/config"
)

func doJSON(t *testing.T, client *http.Client, method, url, csrf string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, data
}

func TestWiredFullStackCoreJourney(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Load()
	cfg.DataDir = tmp
	cfg.DatabaseURL = filepath.Join(tmp, "e2e.db")
	cfg.CookieSecure = false
	cfg.AdminPasswordExplicit = false // Fresh install: 0 users; first registered user becomes admin!

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	app, err := BuildApp(ctx, cfg, filepath.Join("..", "..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}
	defer func() { _ = app.DB.Close() }()

	ts := httptest.NewServer(app.Handler)
	defer ts.Close()

	// 1. Health & OpenAPI & Bootstrap unauthenticated (needs_setup=true on fresh DB!)
	resp, body := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/healthz", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/bootstrap", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"needs_setup":true`) {
		t.Fatalf("bootstrap fresh install expected needs_setup=true, status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/openapi.yaml", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "openapi: 3.1.0") {
		t.Fatalf("openapi status=%d", resp.StatusCode)
	}

	// 2. Register User A (FIRST registered user -> automatically becomes admin!)
	jarA, _ := cookiejar.New(nil)
	clientA := &http.Client{Jar: jarA}
	resp, body = doJSON(t, clientA, http.MethodPost, ts.URL+"/api/v1/auth/register", "", map[string]any{
		"email":    "alice@meowpan.local",
		"name":     "Alice",
		"password": "AlicePassword#2026",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register A status=%d body=%s", resp.StatusCode, body)
	}
	var regA struct {
		Data struct {
			CSRFToken string `json:"csrf_token"`
			User      struct {
				Role string `json:"role"`
			} `json:"user"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &regA)
	csrfA := regA.Data.CSRFToken
	if csrfA == "" || regA.Data.User.Role != "admin" {
		t.Fatalf("first registered user must be admin with csrf token, got role=%q", regA.Data.User.Role)
	}

	// 3. Create folder + 2-part resumable upload + idempotent complete
	resp, body = doJSON(t, clientA, http.MethodPost, ts.URL+"/api/v1/folders", csrfA, map[string]any{
		"parent_id":    "root",
		"display_name": "项目文档",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create folder status=%d body=%s", resp.StatusCode, body)
	}
	var folderEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &folderEnv)
	folderID := folderEnv.Data.ID

	part1 := []byte("MeowPan-Part-One-")
	part2 := []byte("MeowPan-Part-Two-End")
	fullContent := append(append([]byte{}, part1...), part2...)

	resp, body = doJSON(t, clientA, http.MethodPost, ts.URL+"/api/v1/uploads", csrfA, map[string]any{
		"parent_id":        folderID,
		"display_name":     "hello.txt",
		"total_size_bytes": len(fullContent),
		"mime_type":        "text/plain",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("init upload status=%d body=%s", resp.StatusCode, body)
	}
	var upEnv struct {
		Data struct {
			UploadID string `json:"upload_id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &upEnv)
	uploadID := upEnv.Data.UploadID

	for i, chunk := range [][]byte{part1, part2} {
		req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/uploads/"+uploadID+"/parts/"+string(rune('1'+i)), bytes.NewReader(chunk))
		req.Header.Set("X-CSRF-Token", csrfA)
		r, err := clientA.Do(req)
		if err != nil {
			t.Fatalf("put part %d: %v", i+1, err)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("put part %d status=%d", i+1, r.StatusCode)
		}
	}

	resp, body = doJSON(t, clientA, http.MethodPost, ts.URL+"/api/v1/uploads/"+uploadID+"/complete", csrfA, nil)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("complete upload status=%d body=%s", resp.StatusCode, body)
	}
	var fileEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &fileEnv)
	fileID := fileEnv.Data.ID

	// Idempotent second complete returns same file ID
	resp2, body2 := doJSON(t, clientA, http.MethodPost, ts.URL+"/api/v1/uploads/"+uploadID+"/complete", csrfA, nil)
	if resp2.StatusCode != http.StatusOK && resp2.StatusCode != http.StatusCreated {
		t.Fatalf("repeat complete status=%d body=%s", resp2.StatusCode, body2)
	}
	var fileEnv2 struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body2, &fileEnv2)
	if fileEnv2.Data.ID != fileID {
		t.Fatalf("idempotent complete returned different node: %s vs %s", fileEnv2.Data.ID, fileID)
	}

	// 4. Range download (206 Partial Content)
	reqRange, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/files/"+fileID+"/download", nil)
	reqRange.Header.Set("Range", "bytes=0-6")
	rRange, err := clientA.Do(reqRange)
	if err != nil {
		t.Fatalf("range download: %v", err)
	}
	rangeBytes, _ := io.ReadAll(rRange.Body)
	_ = rRange.Body.Close()
	if rRange.StatusCode != http.StatusPartialContent || string(rangeBytes) != "MeowPan" {
		t.Fatalf("range download status=%d body=%q", rRange.StatusCode, string(rangeBytes))
	}

	// 5. Cross-user isolation: User B (2nd registered user -> regular "user") cannot access User A's file or admin API
	jarB, _ := cookiejar.New(nil)
	clientB := &http.Client{Jar: jarB}
	resp, bodyB := doJSON(t, clientB, http.MethodPost, ts.URL+"/api/v1/auth/register", "", map[string]any{
		"email":    "bob@meowpan.local",
		"name":     "Bob",
		"password": "BobPassword#2026",
	})
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(bodyB), `"role":"user"`) {
		t.Fatalf("register B expected 201 regular user, status=%d body=%s", resp.StatusCode, bodyB)
	}
	resp, _ = doJSON(t, clientB, http.MethodGet, ts.URL+"/api/v1/files/"+fileID+"/download", "", nil)
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-user download expected 404/403, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, clientB, http.MethodGet, ts.URL+"/api/v1/admin/metrics", "", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("regular user B accessing admin metrics expected 403, got %d", resp.StatusCode)
	}

	// 6. Create protected share -> guest wrong code 403 -> unlock -> download -> revoke -> 404
	resp, body = doJSON(t, clientA, http.MethodPost, ts.URL+"/api/v1/shares", csrfA, map[string]any{
		"node_id":         fileID,
		"password":        "k9m2",
		"expires_in_days": 7,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create share status=%d body=%s", resp.StatusCode, body)
	}
	var shareEnv struct {
		Data struct {
			ID          string `json:"id"`
			Token       string `json:"token"`
			ExtractCode string `json:"extract_code"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &shareEnv)

	jarGuest, _ := cookiejar.New(nil)
	guest := &http.Client{Jar: jarGuest}
	resp, _ = doJSON(t, guest, http.MethodPost, ts.URL+"/api/v1/public/shares/"+shareEnv.Data.Token+"/unlock", "", map[string]any{"code": "0000"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong extract code expected 403, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, guest, http.MethodPost, ts.URL+"/api/v1/public/shares/"+shareEnv.Data.Token+"/unlock", "", map[string]any{"code": "k9m2"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("correct extract code expected 200, got %d", resp.StatusCode)
	}
	resp, dlBody := doJSON(t, guest, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareEnv.Data.Token+"/download", "", nil)
	if resp.StatusCode != http.StatusOK || string(dlBody) != string(fullContent) {
		t.Fatalf("guest download status=%d body=%q", resp.StatusCode, string(dlBody))
	}

	// Revoke immediately blocks guest download
	resp, _ = doJSON(t, clientA, http.MethodDelete, ts.URL+"/api/v1/shares/"+shareEnv.Data.ID, csrfA, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke share expected 204, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, guest, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareEnv.Data.Token+"/download", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("revoked share download expected 404, got %d", resp.StatusCode)
	}

	counts := func(c *http.Client, trash, shares int) {
		t.Helper()
		resp, body := doJSON(t, c, "GET", ts.URL+"/api/v1/workspace/counts", "", nil)
		var got struct{ Data map[string]int }
		if resp.StatusCode != 200 || json.Unmarshal(body, &got) != nil || len(got.Data) != 2 || got.Data["shares"] != shares || got.Data["trash"] != trash {
			t.Fatalf("workspace counts: status=%d counts=%v", resp.StatusCode, got.Data)
		}
	}
	if resp, _ := doJSON(t, ts.Client(), "GET", ts.URL+"/api/v1/workspace/counts", "", nil); resp.StatusCode != 401 {
		t.Fatalf("anonymous counts: %d", resp.StatusCode)
	}
	counts(clientA, 0, 1)
	// 7. Trash -> Restore -> Purge releases quota
	resp, _ = doJSON(t, clientA, http.MethodDelete, ts.URL+"/api/v1/files/"+fileID, csrfA, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("trash file expected 204, got %d", resp.StatusCode)
	}
	counts(clientA, 1, 1)
	counts(clientB, 0, 0)
	// Rows trashed before root IDs were recorded must also appear in profile stats.
	if _, err := app.DB.Exec(ctx, "UPDATE nodes SET deleted_root_id='' WHERE id=?", fileID); err != nil {
		t.Fatal(err)
	}
	counts(clientA, 1, 1)
	resp, body = doJSON(t, clientA, http.MethodGet, ts.URL+"/api/v1/auth/me/stats", "", nil)
	var stats struct {
		Data struct {
			Trash int `json:"trash_count"`
		}
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &stats) != nil || stats.Data.Trash != 1 {
		t.Fatalf("profile trash count: status=%d count=%d", resp.StatusCode, stats.Data.Trash)
	}
	if _, err := app.DB.Exec(ctx, "UPDATE nodes SET deleted_root_id=id WHERE id=?", fileID); err != nil {
		t.Fatal(err)
	}
	resp, _ = doJSON(t, clientA, http.MethodPost, ts.URL+"/api/v1/trash/"+fileID+"/restore", csrfA, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore file expected 200, got %d", resp.StatusCode)
	}
	counts(clientA, 0, 1)
	// Revoked share stays revoked after restore
	resp, _ = doJSON(t, guest, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareEnv.Data.Token, "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("restored file must not reopen revoked share, got %d", resp.StatusCode)
	}

	// 8. First registered user (Alice, admin) accesses admin metrics, 16 storage drivers & 6 cloud drive providers
	resp, body = doJSON(t, clientA, http.MethodGet, ts.URL+"/api/v1/admin/metrics", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "latency_p95_ms") {
		t.Fatalf("admin metrics status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, clientA, http.MethodGet, ts.URL+"/api/v1/storage/drivers", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"upyun"`) || !strings.Contains(string(body), `"webdav"`) {
		t.Fatalf("storage drivers catalog status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, clientA, http.MethodGet, ts.URL+"/api/v1/drive/providers", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"onedrive"`) || !strings.Contains(string(body), `"webdav_drive"`) {
		t.Fatalf("drive providers catalog status=%d body=%s", resp.StatusCode, body)
	}
}

func TestAdminSettingsAcrossRestart(t *testing.T) {
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	cfg.DatabaseURL = filepath.Join(cfg.DataDir, "console.db")
	cfg.CookieSecure = false
	cfg.AdminPasswordExplicit = false
	cfg.Features.DriveEnabled = true
	cfg.GoogleLogin.Enabled = true
	cfg.GoogleLogin.ClientID = "local-test"
	cfg.GoogleLogin.ClientSecret = "local-secret"
	start := func() *httptest.Server {
		app, err := BuildApp(t.Context(), cfg, "")
		if err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewServer(app.Handler)
		t.Cleanup(func() { ts.Close(); app.DB.Close() })
		return ts
	}
	ts := start()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	csrf := ""
	call := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		resp, raw := doJSON(t, client, method, ts.URL+"/api/v1/"+path, csrf, body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d", method, path, resp.StatusCode, want)
		}
		if strings.Contains(string(raw), "local-secret") {
			t.Fatalf("%s disclosed credentials", path)
		}
		if want >= 400 || want == 204 {
			return nil
		}
		var result struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result.Data
	}
	admin := map[string]any{"email": "admin@site.test", "name": "Alice", "password": "Admin-Test-Password"}
	csrf = call("POST", "auth/register", admin, 201)["csrf_token"].(string)
	call("PATCH", "auth/me", map[string]any{"preferences": map[string]any{"theme": "light"}}, 200)
	call("POST", "admin/policies", map[string]any{"id": "new-local", "name": "第二存储", "label": "本地", "driver": "local"}, 201)
	group := call("POST", "admin/groups", map[string]any{"name": "Visitors", "default_policy_id": "new-local", "quota_limit_bytes": "1024"}, 201)
	settings := map[string]any{"site_name": "云盘", "site_subtitle": "资料", "site_announcement": "欢迎", "registration_enabled": false, "default_group_id": group["id"], "default_policy_id": "new-local", "max_upload_bytes": "20", "default_chunk_bytes": "8", "public_share_enabled": false, "offline_enabled": true, "trash_retention_days": 12}
	call("PATCH", "admin/settings", settings, 200)
	call("PATCH", "admin/oauth-providers/webdav_drive", map[string]any{"enabled": false, "display_name": "私有盘", "description": "接入"}, 200)
	call("PATCH", "admin/oauth-providers/google", map[string]any{"enabled": false}, 200)
	ts.Close()
	ts = start()
	boot := call("GET", "bootstrap", nil, 200)
	features := boot["features"].(map[string]any)
	if boot["brand"] != "云盘" || boot["site_subtitle"] != "资料" || boot["site_announcement"] != "欢迎" || features["registration_enabled"] != false || features["offline_enabled"] != true || features["public_share_enabled"] != false {
		t.Fatal("bootstrap settings")
	}
	if boot["user"].(map[string]any)["preferences"].(map[string]any)["theme"] != "light" {
		t.Fatal("bootstrap preferences")
	}
	providers := boot["oauth_providers"].([]any)
	if len(providers) != 3 {
		t.Fatal("connector count")
	}
	for _, raw := range providers {
		p := raw.(map[string]any)
		if p["purpose"] != "login" {
			t.Fatal("non-login provider exposed")
		}
		if p["provider_key"] == "google" && p["enabled"] != false {
			t.Fatal("login override")
		}
	}
	call("POST", "drive/connections/webdav", map[string]any{}, 403)
	call("POST", "oauth/google/start", map[string]any{"purpose": "login"}, 400)
	call("POST", "uploads", map[string]any{"display_name": "too-big", "total_size_bytes": "21"}, 400)
	up := call("POST", "uploads", map[string]any{"display_name": "small", "total_size_bytes": "12"}, 201)
	if up["policy_id"] != "new-local" || up["chunk_size_bytes"] != "8" {
		t.Fatal("upload settings")
	}
	call("POST", "shares", map[string]any{"node_id": "x"}, 403)
	visitor := map[string]any{"email": "visitor@site.test", "password": "Visitor-Test-Password", "name": "V"}
	call("POST", "auth/register", visitor, 403)
	call("PATCH", "admin/settings", map[string]any{"registration_enabled": true}, 200)
	call("DELETE", "admin/groups/"+group["id"].(string), nil, 409)
	st := call("GET", "admin/settings", nil, 200)
	if st["site_name"] != "云盘" || st["default_policy_id"] != "new-local" || st["registration_enabled"] != true {
		t.Fatal("settings merge")
	}

	// Bootstrap exposes sanitized public CAPTCHA config and never leaks secret material.
	bootBefore := call("GET", "bootstrap", nil, 200)
	capBefore, ok := bootBefore["captcha"].(map[string]any)
	if !ok || capBefore["provider"] != "none" || capBefore["site_key"] != "" {
		t.Fatalf("default bootstrap captcha: %+v", bootBefore["captcha"])
	}
	const captchaSecret = "bootstrap-never-leak-secret-999"
	call("PUT", "admin/settings/captcha", map[string]any{
		"provider":            "recaptcha_v3",
		"site_key":            "rc3-public-key",
		"secret":              captchaSecret,
		"scenes":              map[string]any{"login": true, "register": true, "password_reset": false},
		"recaptcha_cn":        true,
		"recaptcha_min_score": 0.6,
	}, 200)
	bootResp, bootRaw := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/bootstrap", "", nil)
	if bootResp.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap after captcha update: %d", bootResp.StatusCode)
	}
	if strings.Contains(string(bootRaw), captchaSecret) || strings.Contains(string(bootRaw), "secret_enc") || strings.Contains(string(bootRaw), "secret_configured") {
		t.Fatalf("bootstrap leaked captcha secret: %s", string(bootRaw))
	}
	var bootEnv struct {
		Data struct {
			Captcha struct {
				Provider    string `json:"provider"`
				SiteKey     string `json:"site_key"`
				RecaptchaCN bool   `json:"recaptcha_cn"`
				Scenes      struct {
					Login         bool `json:"login"`
					Register      bool `json:"register"`
					PasswordReset bool `json:"password_reset"`
				} `json:"scenes"`
			} `json:"captcha"`
		} `json:"data"`
	}
	if err := json.Unmarshal(bootRaw, &bootEnv); err != nil {
		t.Fatal(err)
	}
	if bootEnv.Data.Captcha.Provider != "recaptcha_v3" || bootEnv.Data.Captcha.SiteKey != "rc3-public-key" ||
		!bootEnv.Data.Captcha.RecaptchaCN || !bootEnv.Data.Captcha.Scenes.Login || !bootEnv.Data.Captcha.Scenes.Register || bootEnv.Data.Captcha.Scenes.PasswordReset {
		t.Fatalf("unexpected bootstrap captcha: %+v", bootEnv.Data.Captcha)
	}
	// Reset CAPTCHA to none so the remaining visitor registration test proceeds normally.
	call("PUT", "admin/settings/captcha", map[string]any{
		"provider": "none",
		"scenes":   map[string]any{"login": false, "register": false, "password_reset": false},
	}, 200)

	user := call("POST", "auth/register", visitor, 201)["user"].(map[string]any)
	if user["group_id"] != group["id"] || user["quota_limit_bytes"] != "1024" || user["role"] != "user" {
		t.Fatal("new user defaults")
	}
}
