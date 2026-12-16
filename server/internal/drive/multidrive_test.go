package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	"github.com/meowpan/server/internal/oauth"
)

type multiDriveTestEnv struct {
	t     *testing.T
	db    *db.DB
	cfg   *config.Config
	vault *oauth.Vault
	svc   *Service
	mux   *http.ServeMux
	auth  *fakeAuth
	jobs  *fakeJobs
	userA string
	userB string
}

func newMultiDriveTestEnv(t *testing.T, setup func(*config.Config)) *multiDriveTestEnv {
	t.Helper()
	key := [32]byte{}
	for i := range key {
		key[i] = byte(i + 1)
	}
	cfg := &config.Config{
		BaseURL:            "http://127.0.0.1:9999",
		DataDir:            t.TempDir(),
		MasterKeys:         map[string][]byte{"v1": key[:]},
		ActiveKeyVer:       "v1",
		CursorSecret:       []byte("multi-drive-test-cursor-secret"),
		MaxUploadBytes:     5 << 30,
		DefaultChunkBytes:  8 * 1024 * 1024,
		TrashRetentionDays: 30,
		AdminEmail:         "admin@test.local",
		AdminPassword:      "Admin#12345",
		Features:           config.FeatureFlags{RegistrationEnabled: true, DriveEnabled: true},
	}
	if setup != nil {
		setup(cfg)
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
	vault, err := oauth.NewVault(cfg.MasterKeys, cfg.ActiveKeyVer)
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	now := domain.NowUTC()
	for _, u := range []struct{ id, email string }{{"usr-a", "a@example.com"}, {"usr-b", "b@example.com"}} {
		_, err := database.Exec(ctx, `
			INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, two_fa_enabled, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, last_ip, created_at, updated_at)
			VALUES (?, ?, ?, '', 'U', '#0B57D0', '', 'grp-user', 'user', 'active', 0, 50000000000, 0, 0, '{}', '', ?, ?)
		`, u.id, u.email, u.id, now, now)
		if err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	env := &multiDriveTestEnv{
		t: t, db: database, cfg: cfg, vault: vault,
		auth: &fakeAuth{}, jobs: &fakeJobs{},
		userA: "usr-a", userB: "usr-b",
	}
	env.svc = NewService(database, cfg, env.auth, vault, env.jobs, nil)
	env.svc.RetryBase = time.Millisecond
	env.svc.RetryMax = 5 * time.Millisecond
	env.svc.MaxRetries = 3
	env.svc.RateLimitPerSec = 100000
	env.svc.RateBurst = 100000
	env.mux = http.NewServeMux()
	env.svc.RegisterRoutes(env.mux)
	return env
}

func (e *multiDriveTestEnv) ctx() context.Context { return context.Background() }

func (e *multiDriveTestEnv) insertConnection(userID, connID, providerKey, accessToken, refreshToken string, expiry time.Time) {
	e.t.Helper()
	tp := tokenPayload{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		Scope:        "drive",
	}
	raw, _ := json.Marshal(tp)
	aad := fmtAAD(userID, providerKey, connID, 1)
	ct, nonce, wrapped, kv, err := e.vault.Encrypt(raw, aad)
	if err != nil {
		e.t.Fatalf("encrypt token: %v", err)
	}
	now := domain.NowUTC()
	_, err = e.db.Exec(e.ctx(), `
		INSERT INTO cloud_connections (id, user_id, provider_key, remote_subject, remote_email, remote_name, scopes_json, status,
			token_ciphertext, token_nonce, wrapped_dek, key_version, record_version, access_expires_at,
			refresh_lease_until, revoke_attempts, last_error_code, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'connected', ?, ?, ?, ?, 1, ?, NULL, 0, '', ?, ?)
	`, connID, userID, providerKey, userID+"-"+providerKey+"-subject", userID+"-"+providerKey+"@example.com", "User "+providerKey,
		`["drive"]`, ct, nonce, wrapped, kv, expiry.UTC().Format(time.RFC3339Nano), now, now)
	if err != nil {
		e.t.Fatalf("insert connection: %v", err)
	}
}

func (e *multiDriveTestEnv) principalA() *domain.Principal {
	return &domain.Principal{UserID: e.userA, Email: "a@example.com", Role: domain.RoleAdmin, SessionID: "sess-a"}
}

func (e *multiDriveTestEnv) principalB() *domain.Principal {
	return &domain.Principal{UserID: e.userB, Email: "b@example.com", Role: domain.RoleAdmin, SessionID: "sess-b"}
}

func (e *multiDriveTestEnv) do(method, target string, body []byte, contentType string, p *domain.Principal) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if p != nil {
		req = req.WithContext(domain.ContextWithPrincipal(req.Context(), p))
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *multiDriveTestEnv) doWithRange(method, target string, rangeHeader string, p *domain.Principal) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Range", rangeHeader)
	req = req.WithContext(domain.ContextWithPrincipal(req.Context(), p))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func TestDriveProvidersCatalog(t *testing.T) {
	env := newMultiDriveTestEnv(t, func(cfg *config.Config) {
		cfg.GoogleDrive.Enabled = true
		cfg.OneDriveDrive.Enabled = true
		cfg.DropboxDrive.Enabled = true
		cfg.BoxDrive.Enabled = true
		cfg.YandexDrive.Enabled = true
	})
	rec := env.do(http.MethodGet, "/api/v1/drive/providers", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("providers status=%d body=%s", rec.Code, rec.Body.String())
	}
	var providers []driveProviderCatalogEntry
	decodeEnvelopeData(t, rec, &providers)
	if len(providers) != 6 {
		t.Fatalf("expected 6 providers, got %d: %+v", len(providers), providers)
	}
	byKey := map[string]driveProviderCatalogEntry{}
	for _, p := range providers {
		if p.ProviderKey == "" || p.DisplayName == "" || p.AuthType == "" || p.ScopeLabel == "" || p.Description == "" {
			t.Fatalf("provider missing required field: %+v", p)
		}
		if !p.Enabled {
			t.Fatalf("provider should be enabled in test config: %+v", p)
		}
		byKey[p.ProviderKey] = p
	}
	for _, key := range []string{providerGoogleDrive, providerOneDrive, providerDropbox, providerBox, providerYandexDisk, providerWebDAV} {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("providers catalog missing %q", key)
		}
	}
	if byKey[providerGoogleDrive].AuthType != "oauth2" || byKey[providerWebDAV].AuthType != "webdav" {
		t.Fatalf("unexpected auth types: %+v", byKey)
	}
	// Unauthenticated request must be rejected.
	recUnauth := env.do(http.MethodGet, "/api/v1/drive/providers", nil, "", nil)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated providers request, got %d", recUnauth.Code)
	}
}

// ---------- OneDrive ----------

func TestOneDriveMultiDrive(t *testing.T) {
	var mu sync.Mutex
	lastAuth := ""
	listPathSeen := ""
	searchPathSeen := ""
	createFolderPathSeen := ""
	var createFolderBody map[string]any
	uploadChunks := []string{}
	uploadBody := []byte{}
	uploadSessionCalls := 0
	deleteCalls := 0
	lastPatchPath := ""
	lastPatchBody := map[string]any{}
	lastCopyPath := ""
	lastCopyBody := map[string]any{}
	quotaMissing := false
	downloadRangeSeen := ""

	fileItem := map[string]any{
		"id": "od-file-1", "name": "Report.pdf", "size": 321,
		"lastModifiedDateTime": "2026-12-15T00:00:00Z",
		"file":                 map[string]any{"mimeType": "application/pdf"},
		"parentReference":      map[string]any{"id": "od-root"},
		"webUrl":               "https://onedrive.example/report",
	}
	folderItem := map[string]any{
		"id": "od-folder-1", "name": "Docs", "folder": map[string]any{"childCount": 1},
		"lastModifiedDateTime": "2026-12-15T00:00:00Z",
		"parentReference":      map[string]any{"id": "od-root"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/me/") || r.URL.Path == "/me/drive" {
			if r.URL.Path == "/upload-session/1" {
				// handled below
			} else if r.URL.Path == "/me/drive" {
				mu.Lock()
				missing := quotaMissing
				auth := r.Header.Get("Authorization")
				mu.Unlock()
				lastAuth = auth
				w.Header().Set("Content-Type", "application/json")
				if missing {
					_ = json.NewEncoder(w).Encode(map[string]any{"quota": map[string]any{}})
				} else {
					_ = json.NewEncoder(w).Encode(map[string]any{"quota": map[string]any{"used": 1000, "total": 5000}})
				}
				return
			}
		}
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/me/drive/root/search"):
			mu.Lock()
			searchPathSeen = path
			auth := r.Header.Get("Authorization")
			mu.Unlock()
			lastAuth = auth
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"value": []any{fileItem}})
		case r.Method == http.MethodGet && (path == "/me/drive/root/children" || strings.Contains(path, "/children")):
			mu.Lock()
			listPathSeen = path
			auth := r.Header.Get("Authorization")
			mu.Unlock()
			lastAuth = auth
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value":           []any{fileItem, folderItem},
				"@odata.nextLink": "",
			})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/children"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			createFolderPathSeen = path
			createFolderBody = body
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "od-folder-new", "name": body["name"], "folder": map[string]any{},
				"parentReference": map[string]any{"id": "od-folder-root"},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/createUploadSession"):
			mu.Lock()
			uploadSessionCalls++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"uploadUrl": "http://" + r.Host + "/upload-session/1"})
		case r.Method == http.MethodPut && path == "/upload-session/1":
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploadChunks = append(uploadChunks, r.Header.Get("Content-Range"))
			uploadBody = append(uploadBody, data...)
			mu.Unlock()
			var start, end, total int64
			if _, err := fmt.Sscanf(r.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if end+1 < total {
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]any{"nextExpectedRanges": []string{fmt.Sprintf("%d-", end+1)}})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "od-up-1", "name": "upload.txt", "size": total,
				"file":            map[string]any{"mimeType": "text/plain"},
				"parentReference": map[string]any{"id": "od-folder-root"},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/content"):
			mu.Lock()
			downloadRangeSeen = r.Header.Get("Range")
			mu.Unlock()
			if r.Header.Get("Range") == "bytes=2-5" {
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("Content-Range", "bytes 2-5/10")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte("2345"))
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("0123456789"))
		case r.Method == http.MethodPatch && strings.HasPrefix(path, "/me/drive/items/"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastPatchPath = path
			lastPatchBody = body
			mu.Unlock()
			name, _ := body["name"].(string)
			if name == "" {
				name = "Report.pdf"
			}
			parents := []string{}
			if pr, ok := body["parentReference"].(map[string]any); ok {
				if id, ok := pr["id"].(string); ok {
					parents = []string{id}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "od-file-1", "name": name, "size": 321,
				"lastModifiedDateTime": "2026-12-15T00:00:00Z",
				"file":                 map[string]any{"mimeType": "application/pdf"},
				"parentReference":      map[string]any{"id": strings.Join(parents, "")},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/copy"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastCopyPath = path
			lastCopyBody = body
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "od-copy-1", "name": "copy.txt", "size": 321,
				"file":            map[string]any{"mimeType": "text/plain"},
				"parentReference": map[string]any{"id": "od-dest"},
			})
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/me/drive/items/"):
			mu.Lock()
			deleteCalls++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := newMultiDriveTestEnv(t, func(cfg *config.Config) {
		cfg.DefaultChunkBytes = 320 * 1024
		cfg.OneDriveDrive = config.OAuthClientConfig{
			Enabled:         true,
			ClientID:        "od-client",
			ClientSecret:    "od-secret",
			DriveAPIBaseURL: srv.URL,
			TokenURL:        srv.URL + "/token",
		}
	})
	env.insertConnection(env.userA, "conn-od", providerOneDrive, "od-token", "od-refresh", time.Now().UTC().Add(time.Hour))

	// List root.
	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-od/files", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("onedrive list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Items      []driveItem `json:"items"`
		ScopeLabel string      `json:"scope_label"`
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 2 || listResp.Items[0].ID != "od-file-1" || listResp.Items[0].Kind != "file" ||
		listResp.Items[0].SizeBytes != "321" || listResp.Items[1].Kind != "folder" || listResp.ScopeLabel == "" {
		t.Fatalf("unexpected onedrive items: %+v scope=%q", listResp.Items, listResp.ScopeLabel)
	}
	mu.Lock()
	gotListPath, gotAuth := listPathSeen, lastAuth
	mu.Unlock()
	if gotListPath != "/me/drive/root/children" || gotAuth != "Bearer od-token" {
		t.Fatalf("wrong onedrive list call path=%q auth=%q", gotListPath, gotAuth)
	}

	// Search.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-od/files?q=report", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("onedrive search status=%d body=%s", rec.Code, rec.Body.String())
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].Name != "Report.pdf" {
		t.Fatalf("unexpected onedrive search items: %+v", listResp.Items)
	}
	mu.Lock()
	gotSearchPath := searchPathSeen
	mu.Unlock()
	if !strings.Contains(gotSearchPath, "/me/drive/root/search(q='report')") {
		t.Fatalf("unexpected onedrive search path: %q", gotSearchPath)
	}

	// Create folder.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-od/folders", []byte(`{"name":"Projects","parent_id":"od-folder-root"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("onedrive create folder status=%d body=%s", rec.Code, rec.Body.String())
	}
	var folder driveItem
	decodeEnvelopeData(t, rec, &folder)
	if folder.ID != "od-folder-new" || folder.Kind != "folder" || folder.Name != "Projects" {
		t.Fatalf("unexpected onedrive folder: %+v", folder)
	}
	mu.Lock()
	gotCreatePath, gotCreateBody := createFolderPathSeen, createFolderBody
	mu.Unlock()
	if gotCreatePath != "/me/drive/items/od-folder-root/children" {
		t.Fatalf("unexpected create folder path: %q", gotCreatePath)
	}
	if _, ok := gotCreateBody["folder"]; !ok || gotCreateBody["name"] != "Projects" {
		t.Fatalf("unexpected create folder body: %v", gotCreateBody)
	}

	// Chunked resumable upload.
	uploadData := bytes.Repeat([]byte("a"), 400*1024)
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-od/upload?name=upload.txt&parent_id=od-folder-root", uploadData, "text/plain", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("onedrive upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var uploaded driveItem
	decodeEnvelopeData(t, rec, &uploaded)
	if uploaded.ID != "od-up-1" || uploaded.Name != "upload.txt" || uploaded.SizeBytes != fmt.Sprint(len(uploadData)) {
		t.Fatalf("unexpected onedrive uploaded item: %+v", uploaded)
	}
	mu.Lock()
	gotChunks := append([]string(nil), uploadChunks...)
	gotUploadBody := append([]byte(nil), uploadBody...)
	gotSessionCalls := uploadSessionCalls
	mu.Unlock()
	if gotSessionCalls != 1 {
		t.Fatalf("expected 1 upload session call, got %d", gotSessionCalls)
	}
	if len(gotChunks) < 2 {
		t.Fatalf("expected chunked upload PUTs, got %v", gotChunks)
	}
	if !strings.HasPrefix(gotChunks[0], "bytes 0-327679/") {
		t.Fatalf("unexpected first chunk Content-Range: %s", gotChunks[0])
	}
	if !bytes.Equal(gotUploadBody, uploadData) {
		t.Fatalf("uploaded bytes mismatch: got %d want %d", len(gotUploadBody), len(uploadData))
	}

	// Range download.
	target := "/api/v1/drive/connections/conn-od/files/" + url.PathEscape("od-file-1") + "/download"
	rec = env.doWithRange(http.MethodGet, target, "bytes=2-5", env.principalA())
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "2345" || rec.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("onedrive range download: code=%d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	mu.Lock()
	gotRange := downloadRangeSeen
	mu.Unlock()
	if gotRange != "bytes=2-5" {
		t.Fatalf("onedrive download Range not forwarded: %q", gotRange)
	}

	// Rename + move.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-od/files/od-file-1",
		[]byte(`{"name":"renamed.pdf","add_parent_id":"od-dest"}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("onedrive patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	var patched driveItem
	decodeEnvelopeData(t, rec, &patched)
	if patched.Name != "renamed.pdf" {
		t.Fatalf("unexpected onedrive patched item: %+v", patched)
	}
	mu.Lock()
	gotPatchPath, gotPatchBody := lastPatchPath, lastPatchBody
	mu.Unlock()
	if gotPatchPath != "/me/drive/items/od-file-1" || gotPatchBody["name"] != "renamed.pdf" {
		t.Fatalf("unexpected onedrive patch call path=%q body=%v", gotPatchPath, gotPatchBody)
	}
	if pr, ok := gotPatchBody["parentReference"].(map[string]any); !ok || pr["id"] != "od-dest" {
		t.Fatalf("unexpected onedrive patch parentReference: %v", gotPatchBody)
	}

	// Copy.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-od/files/od-file-1/copy",
		[]byte(`{"name":"copy.txt","parent_id":"od-dest"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("onedrive copy status=%d body=%s", rec.Code, rec.Body.String())
	}
	var copied driveItem
	decodeEnvelopeData(t, rec, &copied)
	if copied.ID != "od-copy-1" || copied.Name != "copy.txt" {
		t.Fatalf("unexpected onedrive copy item: %+v", copied)
	}
	mu.Lock()
	gotCopyPath, gotCopyBody := lastCopyPath, lastCopyBody
	mu.Unlock()
	if gotCopyPath != "/me/drive/items/od-file-1/copy" || gotCopyBody["name"] != "copy.txt" {
		t.Fatalf("unexpected onedrive copy call path=%q body=%v", gotCopyPath, gotCopyBody)
	}

	// Delete.
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/conn-od/files/od-file-1", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("onedrive delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	var deleted driveItem
	decodeEnvelopeData(t, rec, &deleted)
	if !deleted.Trashed || deleted.ID != "od-file-1" {
		t.Fatalf("unexpected onedrive deleted item: %+v", deleted)
	}
	mu.Lock()
	gotDeleteCalls := deleteCalls
	mu.Unlock()
	if gotDeleteCalls != 1 {
		t.Fatalf("expected 1 onedrive delete call, got %d", gotDeleteCalls)
	}

	// Quota with values, then missing quota fields must be null.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-od/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("onedrive quota status=%d body=%s", rec.Code, rec.Body.String())
	}
	var quotaResp struct {
		UsageBytes *string               `json:"usage_bytes"`
		Limit      domain.NullableMetric `json:"limit"`
	}
	decodeEnvelopeData(t, rec, &quotaResp)
	if quotaResp.UsageBytes == nil || *quotaResp.UsageBytes != "1000" || quotaResp.Limit.Value == nil || *quotaResp.Limit.Value != "5000" {
		t.Fatalf("unexpected onedrive quota: %+v", quotaResp)
	}
	mu.Lock()
	quotaMissing = true
	mu.Unlock()
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-od/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("onedrive missing quota status=%d body=%s", rec.Code, rec.Body.String())
	}
	decodeEnvelopeData(t, rec, &quotaResp)
	if quotaResp.UsageBytes != nil || quotaResp.Limit.Value != nil || quotaResp.Limit.Reason != "unknown" {
		t.Fatalf("missing onedrive quota must be null with reason unknown: %+v", quotaResp)
	}
}

// ---------- Dropbox ----------

func TestDropboxMultiDrive(t *testing.T) {
	var mu sync.Mutex
	listBodySeen := map[string]any{}
	searchBodySeen := map[string]any{}
	createFolderBodySeen := map[string]any{}
	uploadArgSeen := ""
	uploadBodySeen := []byte{}
	downloadArgSeen := ""
	downloadRangeSeen := ""
	moveBodySeen := map[string]any{}
	copyBodySeen := map[string]any{}
	deleteBodySeen := map[string]any{}
	revokeCalls := 0
	revokeAuth := ""

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/files/list_folder":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			listBodySeen = body
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entries": []any{
					map[string]any{
						".tag": "file", "id": "id:f1", "name": "report.txt",
						"path_lower": "/report.txt", "path_display": "/report.txt",
						"size": 123, "server_modified": "2026-12-15T00:00:00Z",
					},
					map[string]any{
						".tag": "folder", "id": "id:d1", "name": "docs",
						"path_lower": "/docs", "path_display": "/docs",
					},
				},
				"cursor": "cursor-1", "has_more": false,
			})
		case "/files/search_v2":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			searchBodySeen = body
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"matches": []any{
					map[string]any{"metadata": map[string]any{
						".tag": "file", "id": "id:f1", "name": "report.txt",
						"path_lower": "/report.txt", "path_display": "/report.txt", "size": 123,
					}},
				},
			})
		case "/files/create_folder_v2":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			createFolderBodySeen = body
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{
				".tag": "folder", "id": "id:new", "name": "Projects",
				"path_lower": "/Projects", "path_display": "/Projects",
			}})
		case "/files/upload":
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploadArgSeen = r.Header.Get("Dropbox-API-Arg")
			uploadBodySeen = append([]byte(nil), data...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				".tag": "file", "id": "id:up", "name": "upload.txt",
				"path_lower": "/upload.txt", "path_display": "/upload.txt",
				"size": len(data), "server_modified": "2026-12-15T00:00:00Z",
			})
		case "/files/download":
			mu.Lock()
			downloadArgSeen = r.Header.Get("Dropbox-API-Arg")
			downloadRangeSeen = r.Header.Get("Range")
			mu.Unlock()
			if r.Header.Get("Range") == "bytes=0-3" {
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("Content-Range", "bytes 0-3/10")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte("0123"))
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("0123456789"))
		case "/files/move_v2":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			moveBodySeen = body
			mu.Unlock()
			toPath, _ := body["to_path"].(string)
			name := toPath
			if idx := strings.LastIndex(toPath, "/"); idx >= 0 {
				name = toPath[idx+1:]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{
				".tag": "file", "id": "id:f1", "name": name,
				"path_lower": toPath, "path_display": toPath, "size": 123,
			}})
		case "/files/copy_v2":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			copyBodySeen = body
			mu.Unlock()
			toPath, _ := body["to_path"].(string)
			name := toPath
			if idx := strings.LastIndex(toPath, "/"); idx >= 0 {
				name = toPath[idx+1:]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{
				".tag": "file", "id": "id:copy", "name": name,
				"path_lower": toPath, "path_display": toPath, "size": 123,
			}})
		case "/files/delete_v2":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			deleteBodySeen = body
			mu.Unlock()
			path, _ := body["path"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{
				".tag": "file", "id": "id:f1", "name": "report.txt",
				"path_lower": path, "path_display": path, "size": 123,
			}})
		case "/users/get_space_usage":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"used":       1000,
				"allocation": map[string]any{".tag": "individual", "allocated": 5000},
			})
		case "/auth/token/revoke":
			mu.Lock()
			revokeCalls++
			revokeAuth = r.Header.Get("Authorization")
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := newMultiDriveTestEnv(t, func(cfg *config.Config) {
		cfg.DropboxDrive = config.OAuthClientConfig{
			Enabled:            true,
			ClientID:           "db-client",
			ClientSecret:       "db-secret",
			DriveAPIBaseURL:    srv.URL,
			DriveUploadBaseURL: srv.URL,
			TokenURL:           srv.URL + "/token",
			RevokeURL:          srv.URL + "/auth/token/revoke",
		}
	})
	env.insertConnection(env.userA, "conn-db", providerDropbox, "db-token", "db-refresh", time.Now().UTC().Add(time.Hour))

	// List root.
	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-db/files", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("dropbox list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Items []driveItem `json:"items"`
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 2 || listResp.Items[0].ID != "/report.txt" || listResp.Items[0].Kind != "file" ||
		listResp.Items[0].SizeBytes != "123" || listResp.Items[1].Kind != "folder" || listResp.Items[1].ID != "/docs" {
		t.Fatalf("unexpected dropbox items: %+v", listResp.Items)
	}
	mu.Lock()
	gotListBody := listBodySeen
	mu.Unlock()
	if gotListBody["path"] != "" {
		t.Fatalf("dropbox root list path should be empty: %v", gotListBody)
	}

	// Search.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-db/files?q=report", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("dropbox search status=%d body=%s", rec.Code, rec.Body.String())
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].Name != "report.txt" {
		t.Fatalf("unexpected dropbox search items: %+v", listResp.Items)
	}
	mu.Lock()
	gotSearchBody := searchBodySeen
	mu.Unlock()
	if gotSearchBody["query"] != "report" {
		t.Fatalf("unexpected dropbox search body: %v", gotSearchBody)
	}

	// Create folder.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-db/folders", []byte(`{"name":"Projects"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("dropbox folder status=%d body=%s", rec.Code, rec.Body.String())
	}
	var folder driveItem
	decodeEnvelopeData(t, rec, &folder)
	if folder.ID != "/Projects" || folder.Kind != "folder" || folder.Name != "Projects" {
		t.Fatalf("unexpected dropbox folder: %+v", folder)
	}
	mu.Lock()
	gotCreateBody := createFolderBodySeen
	mu.Unlock()
	if gotCreateBody["path"] != "/Projects" {
		t.Fatalf("unexpected dropbox create folder path: %v", gotCreateBody)
	}

	// Upload with Dropbox-API-Arg.
	payload := []byte("hello dropbox")
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-db/upload?name=upload.txt", payload, "text/plain", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("dropbox upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var uploaded driveItem
	decodeEnvelopeData(t, rec, &uploaded)
	if uploaded.ID != "/upload.txt" || uploaded.Name != "upload.txt" || uploaded.SizeBytes != fmt.Sprint(len(payload)) {
		t.Fatalf("unexpected dropbox uploaded: %+v", uploaded)
	}
	mu.Lock()
	gotUploadArg, gotUploadBody := uploadArgSeen, append([]byte(nil), uploadBodySeen...)
	mu.Unlock()
	var arg map[string]any
	if err := json.Unmarshal([]byte(gotUploadArg), &arg); err != nil || arg["path"] != "/upload.txt" {
		t.Fatalf("unexpected dropbox upload arg: %q err=%v", gotUploadArg, err)
	}
	if !bytes.Equal(gotUploadBody, payload) {
		t.Fatalf("dropbox upload body mismatch: %q", gotUploadBody)
	}

	// Download with Range.
	target := "/api/v1/drive/connections/conn-db/files/" + url.PathEscape("/report.txt") + "/download"
	rec = env.doWithRange(http.MethodGet, target, "bytes=0-3", env.principalA())
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123" || rec.Header().Get("Content-Range") != "bytes 0-3/10" {
		t.Fatalf("dropbox range download code=%d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	mu.Lock()
	gotDownloadArg, gotDownloadRange := downloadArgSeen, downloadRangeSeen
	mu.Unlock()
	var darg map[string]any
	if err := json.Unmarshal([]byte(gotDownloadArg), &darg); err != nil || darg["path"] != "/report.txt" {
		t.Fatalf("unexpected dropbox download arg: %q err=%v", gotDownloadArg, err)
	}
	if gotDownloadRange != "bytes=0-3" {
		t.Fatalf("dropbox download Range not forwarded: %q", gotDownloadRange)
	}

	// Rename via move_v2.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-db/files/"+url.PathEscape("/report.txt"),
		[]byte(`{"name":"renamed.txt"}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("dropbox rename status=%d body=%s", rec.Code, rec.Body.String())
	}
	var renamed driveItem
	decodeEnvelopeData(t, rec, &renamed)
	if renamed.ID != "/renamed.txt" || renamed.Name != "renamed.txt" {
		t.Fatalf("unexpected dropbox renamed item: %+v", renamed)
	}
	mu.Lock()
	gotMoveBody := moveBodySeen
	mu.Unlock()
	if gotMoveBody["from_path"] != "/report.txt" || gotMoveBody["to_path"] != "/renamed.txt" {
		t.Fatalf("unexpected dropbox move body: %v", gotMoveBody)
	}

	// Copy via copy_v2.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-db/files/"+url.PathEscape("/report.txt")+"/copy",
		[]byte(`{"name":"copy.txt"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("dropbox copy status=%d body=%s", rec.Code, rec.Body.String())
	}
	var copied driveItem
	decodeEnvelopeData(t, rec, &copied)
	if copied.ID != "/copy.txt" || copied.Name != "copy.txt" {
		t.Fatalf("unexpected dropbox copy item: %+v", copied)
	}
	mu.Lock()
	gotCopyBody := copyBodySeen
	mu.Unlock()
	if gotCopyBody["from_path"] != "/report.txt" || gotCopyBody["to_path"] != "/copy.txt" {
		t.Fatalf("unexpected dropbox copy body: %v", gotCopyBody)
	}

	// Delete via delete_v2.
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/conn-db/files/"+url.PathEscape("/report.txt"), nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("dropbox delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	var deleted driveItem
	decodeEnvelopeData(t, rec, &deleted)
	if !deleted.Trashed || deleted.Name != "report.txt" {
		t.Fatalf("unexpected dropbox delete item: %+v", deleted)
	}
	mu.Lock()
	gotDeleteBody := deleteBodySeen
	mu.Unlock()
	if gotDeleteBody["path"] != "/report.txt" {
		t.Fatalf("unexpected dropbox delete body: %v", gotDeleteBody)
	}

	// Quota.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-db/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("dropbox quota status=%d body=%s", rec.Code, rec.Body.String())
	}
	var quotaResp struct {
		UsageBytes *string               `json:"usage_bytes"`
		Limit      domain.NullableMetric `json:"limit"`
	}
	decodeEnvelopeData(t, rec, &quotaResp)
	if quotaResp.UsageBytes == nil || *quotaResp.UsageBytes != "1000" || quotaResp.Limit.Value == nil || *quotaResp.Limit.Value != "5000" {
		t.Fatalf("unexpected dropbox quota: %+v", quotaResp)
	}

	// Disconnect calls Dropbox revoke and wipes ciphertext.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-db/disconnect", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("dropbox disconnect status=%d body=%s", rec.Code, rec.Body.String())
	}
	var disc disconnectResponse
	decodeEnvelopeData(t, rec, &disc)
	if disc.Status != domain.ConnDisconnected || !disc.LocalDisconnected || !disc.RemoteRevoked {
		t.Fatalf("unexpected dropbox disconnect: %+v", disc)
	}
	mu.Lock()
	gotRevokeCalls, gotRevokeAuth := revokeCalls, revokeAuth
	mu.Unlock()
	if gotRevokeCalls != 1 || gotRevokeAuth != "Bearer db-token" {
		t.Fatalf("dropbox revoke not called correctly: calls=%d auth=%q", gotRevokeCalls, gotRevokeAuth)
	}
	var ct, nonce, wrapped string
	var status string
	_ = env.db.QueryRow(env.ctx(), `SELECT status, token_ciphertext, token_nonce, wrapped_dek FROM cloud_connections WHERE id='conn-db'`).Scan(&status, &ct, &nonce, &wrapped)
	if status != domain.ConnDisconnected || ct != "" || nonce != "" || wrapped != "" {
		t.Fatalf("dropbox connection not wiped: %s %q %q %q", status, ct, nonce, wrapped)
	}
}

// ---------- Box ----------

func TestBoxMultiDrive(t *testing.T) {
	var mu sync.Mutex
	listPathSeen := ""
	searchQuerySeen := ""
	createFolderBodySeen := map[string]any{}
	uploadAttributesSeen := ""
	uploadFileBytes := []byte{}
	downloadRangeSeen := ""
	updatePathSeen := ""
	updateBodySeen := map[string]any{}
	copyPathSeen := ""
	copyBodySeen := map[string]any{}
	deleteCalls := 0

	boxFile := map[string]any{
		"id": "bx-file-1", "type": "file", "name": "doc.pdf",
		"size": 42, "modified_at": "2026-12-15T00:00:00Z", "parent": map[string]any{"id": "0"},
	}
	boxFolder := map[string]any{
		"id": "bx-folder-1", "type": "folder", "name": "Docs",
		"modified_at": "2026-12-15T00:00:00Z", "parent": map[string]any{"id": "0"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/folders/") && strings.HasSuffix(path, "/items"):
			mu.Lock()
			listPathSeen = path
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"entries": []any{boxFile, boxFolder}, "total_count": 2})
		case r.Method == http.MethodGet && path == "/search":
			mu.Lock()
			searchQuerySeen = r.URL.Query().Get("query")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"entries": []any{boxFile}, "total_count": 1})
		case r.Method == http.MethodPost && path == "/folders":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			createFolderBodySeen = body
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "bx-new-folder", "type": "folder", "name": body["name"],
				"parent": map[string]any{"id": "0"},
			})
		case r.Method == http.MethodPost && path == "/files/content":
			if err := r.ParseMultipartForm(16 << 20); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			attrs := r.FormValue("attributes")
			var fileBytes []byte
			if f, _, err := r.FormFile("file"); err == nil {
				fileBytes, _ = io.ReadAll(f)
				_ = f.Close()
			}
			mu.Lock()
			uploadAttributesSeen = attrs
			uploadFileBytes = fileBytes
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"entries": []any{map[string]any{
				"id": "bx-up-1", "type": "file", "name": "upload.txt",
				"size": len(fileBytes), "parent": map[string]any{"id": "0"},
			}}})
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/content"):
			mu.Lock()
			downloadRangeSeen = r.Header.Get("Range")
			mu.Unlock()
			if r.Header.Get("Range") == "bytes=2-5" {
				w.Header().Set("Content-Type", "application/pdf")
				w.Header().Set("Content-Range", "bytes 2-5/10")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte("2345"))
				return
			}
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("0123456789"))
		case r.Method == http.MethodGet && path == "/files/bx-file-1":
			_ = json.NewEncoder(w).Encode(boxFile)
		case r.Method == http.MethodPut && strings.HasPrefix(path, "/files/"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			updatePathSeen = path
			updateBodySeen = body
			mu.Unlock()
			name, _ := body["name"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "bx-file-1", "type": "file", "name": name, "size": 42,
				"parent": map[string]any{"id": "0"},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/copy"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			copyPathSeen = path
			copyBodySeen = body
			mu.Unlock()
			name, _ := body["name"].(string)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "bx-copy-1", "type": "file", "name": name, "size": 42,
				"parent": map[string]any{"id": "bx-folder-1"},
			})
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/files/"):
			mu.Lock()
			deleteCalls++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && path == "/users/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"space_used": 1000, "space_amount": 5000, "login": "box@example.com",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := newMultiDriveTestEnv(t, func(cfg *config.Config) {
		cfg.BoxDrive = config.OAuthClientConfig{
			Enabled:            true,
			ClientID:           "bx-client",
			ClientSecret:       "bx-secret",
			DriveAPIBaseURL:    srv.URL,
			DriveUploadBaseURL: srv.URL,
			TokenURL:           srv.URL + "/token",
		}
	})
	env.insertConnection(env.userA, "conn-bx", providerBox, "bx-token", "bx-refresh", time.Now().UTC().Add(time.Hour))

	// List root (folder "0").
	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-bx/files", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("box list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Items []driveItem `json:"items"`
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 2 || listResp.Items[0].ID != "bx-file-1" || listResp.Items[0].Kind != "file" ||
		listResp.Items[0].SizeBytes != "42" || listResp.Items[1].Kind != "folder" {
		t.Fatalf("unexpected box items: %+v", listResp.Items)
	}
	mu.Lock()
	gotListPath := listPathSeen
	mu.Unlock()
	if gotListPath != "/folders/0/items" {
		t.Fatalf("unexpected box list path: %q", gotListPath)
	}

	// Search.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-bx/files?q=doc", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("box search status=%d body=%s", rec.Code, rec.Body.String())
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].Name != "doc.pdf" {
		t.Fatalf("unexpected box search items: %+v", listResp.Items)
	}
	mu.Lock()
	gotQuery := searchQuerySeen
	mu.Unlock()
	if gotQuery != "doc" {
		t.Fatalf("unexpected box search query: %q", gotQuery)
	}

	// Create folder.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-bx/folders", []byte(`{"name":"Projects"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("box create folder status=%d body=%s", rec.Code, rec.Body.String())
	}
	var folder driveItem
	decodeEnvelopeData(t, rec, &folder)
	if folder.ID != "bx-new-folder" || folder.Kind != "folder" {
		t.Fatalf("unexpected box folder: %+v", folder)
	}
	mu.Lock()
	gotFolderBody := createFolderBodySeen
	mu.Unlock()
	if gotFolderBody["name"] != "Projects" {
		t.Fatalf("unexpected box folder body: %v", gotFolderBody)
	}
	if parent, ok := gotFolderBody["parent"].(map[string]any); !ok || parent["id"] != "0" {
		t.Fatalf("unexpected box folder parent: %v", gotFolderBody)
	}

	// Upload multipart.
	payload := []byte("hello box")
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-bx/upload?name=upload.txt", payload, "text/plain", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("box upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var uploaded driveItem
	decodeEnvelopeData(t, rec, &uploaded)
	if uploaded.ID != "bx-up-1" || uploaded.SizeBytes != fmt.Sprint(len(payload)) {
		t.Fatalf("unexpected box uploaded: %+v", uploaded)
	}
	mu.Lock()
	gotAttrs, gotFile := uploadAttributesSeen, append([]byte(nil), uploadFileBytes...)
	mu.Unlock()
	var attrs map[string]any
	if err := json.Unmarshal([]byte(gotAttrs), &attrs); err != nil || attrs["name"] != "upload.txt" {
		t.Fatalf("unexpected box upload attributes: %q err=%v", gotAttrs, err)
	}
	if !bytes.Equal(gotFile, payload) {
		t.Fatalf("box upload file mismatch: %q", gotFile)
	}

	// Download with Range.
	target := "/api/v1/drive/connections/conn-bx/files/bx-file-1/download"
	rec = env.doWithRange(http.MethodGet, target, "bytes=2-5", env.principalA())
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "2345" {
		t.Fatalf("box range download code=%d body=%q", rec.Code, rec.Body.String())
	}
	mu.Lock()
	gotRange := downloadRangeSeen
	mu.Unlock()
	if gotRange != "bytes=2-5" {
		t.Fatalf("box Range not forwarded: %q", gotRange)
	}

	// Rename.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-bx/files/bx-file-1",
		[]byte(`{"name":"renamed.pdf"}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("box rename status=%d body=%s", rec.Code, rec.Body.String())
	}
	var patched driveItem
	decodeEnvelopeData(t, rec, &patched)
	if patched.Name != "renamed.pdf" {
		t.Fatalf("unexpected box patched item: %+v", patched)
	}
	mu.Lock()
	gotUpdatePath, gotUpdateBody := updatePathSeen, updateBodySeen
	mu.Unlock()
	if gotUpdatePath != "/files/bx-file-1" || gotUpdateBody["name"] != "renamed.pdf" {
		t.Fatalf("unexpected box update call path=%q body=%v", gotUpdatePath, gotUpdateBody)
	}

	// Copy.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-bx/files/bx-file-1/copy",
		[]byte(`{"name":"copy.pdf","parent_id":"bx-folder-1"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("box copy status=%d body=%s", rec.Code, rec.Body.String())
	}
	var copied driveItem
	decodeEnvelopeData(t, rec, &copied)
	if copied.ID != "bx-copy-1" || copied.Name != "copy.pdf" {
		t.Fatalf("unexpected box copy item: %+v", copied)
	}
	mu.Lock()
	gotCopyPath, gotCopyBody := copyPathSeen, copyBodySeen
	mu.Unlock()
	if gotCopyPath != "/files/bx-file-1/copy" || gotCopyBody["name"] != "copy.pdf" {
		t.Fatalf("unexpected box copy call path=%q body=%v", gotCopyPath, gotCopyBody)
	}

	// Delete (trash).
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/conn-bx/files/bx-file-1", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("box delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	var deleted driveItem
	decodeEnvelopeData(t, rec, &deleted)
	if !deleted.Trashed || deleted.ID != "bx-file-1" {
		t.Fatalf("unexpected box delete item: %+v", deleted)
	}
	mu.Lock()
	gotDeletes := deleteCalls
	mu.Unlock()
	if gotDeletes != 1 {
		t.Fatalf("expected 1 box delete, got %d", gotDeletes)
	}

	// Quota.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-bx/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("box quota status=%d body=%s", rec.Code, rec.Body.String())
	}
	var quotaResp struct {
		UsageBytes  *string               `json:"usage_bytes"`
		Limit       domain.NullableMetric `json:"limit"`
		RemoteEmail string                `json:"remote_email"`
	}
	decodeEnvelopeData(t, rec, &quotaResp)
	if quotaResp.UsageBytes == nil || *quotaResp.UsageBytes != "1000" || quotaResp.Limit.Value == nil || *quotaResp.Limit.Value != "5000" {
		t.Fatalf("unexpected box quota: %+v", quotaResp)
	}
	if quotaResp.RemoteEmail != "box@example.com" {
		t.Fatalf("unexpected box email: %q", quotaResp.RemoteEmail)
	}
}

// ---------- Yandex Disk ----------

func TestYandexDiskMultiDrive(t *testing.T) {
	var mu sync.Mutex
	listPathSeen := ""
	createPathSeen := ""
	uploadPathSeen := ""
	uploadBodySeen := []byte{}
	downloadPathSeen := ""
	downloadRangeSeen := ""
	moveQuerySeen := url.Values{}
	copyQuerySeen := url.Values{}
	deleteQuerySeen := url.Values{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && path == "/resources":
			mu.Lock()
			listPathSeen = r.URL.Query().Get("path")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"_embedded": map[string]any{"items": []any{
					map[string]any{
						"name": "report.txt", "path": "disk:/report.txt", "type": "file",
						"size": 321, "modified": "2026-12-15T00:00:00Z", "mime_type": "text/plain",
					},
					map[string]any{
						"name": "docs", "path": "disk:/docs", "type": "dir",
					},
				}},
				"offset": 0, "limit": 50, "total": 2,
			})
		case r.Method == http.MethodPut && path == "/resources":
			mu.Lock()
			createPathSeen = r.URL.Query().Get("path")
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "Projects", "path": "disk:/Projects", "type": "dir",
			})
		case r.Method == http.MethodGet && path == "/resources/upload":
			mu.Lock()
			uploadPathSeen = r.URL.Query().Get("path")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"href": "http://" + r.Host + "/yandex-upload", "method": "PUT",
			})
		case r.Method == http.MethodPut && path == "/yandex-upload":
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploadBodySeen = append([]byte(nil), data...)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && path == "/resources/download":
			mu.Lock()
			downloadPathSeen = r.URL.Query().Get("path")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"href": "http://" + r.Host + "/yandex-download", "method": "GET",
			})
		case r.Method == http.MethodGet && path == "/yandex-download":
			mu.Lock()
			downloadRangeSeen = r.Header.Get("Range")
			mu.Unlock()
			if r.Header.Get("Range") == "bytes=0-3" {
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("Content-Range", "bytes 0-3/10")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte("0123"))
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("0123456789"))
		case r.Method == http.MethodPost && path == "/resources/move":
			mu.Lock()
			moveQuerySeen = r.URL.Query()
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "renamed.txt", "path": r.URL.Query().Get("path"), "type": "file",
			})
		case r.Method == http.MethodPost && path == "/resources/copy":
			mu.Lock()
			copyQuerySeen = r.URL.Query()
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			name := r.URL.Query().Get("path")
			if idx := strings.LastIndex(name, "/"); idx >= 0 {
				name = name[idx+1:]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": name, "path": r.URL.Query().Get("path"), "type": "file",
			})
		case r.Method == http.MethodDelete && path == "/resources":
			mu.Lock()
			deleteQuerySeen = r.URL.Query()
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodGet && path == "/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"used_space": 1000, "total_space": 5000, "trash_size": 100,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := newMultiDriveTestEnv(t, func(cfg *config.Config) {
		cfg.YandexDrive = config.OAuthClientConfig{
			Enabled:         true,
			ClientID:        "yx-client",
			ClientSecret:    "yx-secret",
			DriveAPIBaseURL: srv.URL,
			TokenURL:        srv.URL + "/token",
		}
	})
	env.insertConnection(env.userA, "conn-yx", providerYandexDisk, "yx-token", "yx-refresh", time.Now().UTC().Add(time.Hour))

	// List root.
	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-yx/files", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("yandex list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Items []driveItem `json:"items"`
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 2 || listResp.Items[0].ID != "/report.txt" || listResp.Items[0].Kind != "file" ||
		listResp.Items[0].SizeBytes != "321" || listResp.Items[1].Kind != "folder" || listResp.Items[1].ID != "/docs" {
		t.Fatalf("unexpected yandex items: %+v", listResp.Items)
	}
	mu.Lock()
	gotListPath := listPathSeen
	mu.Unlock()
	if gotListPath != "disk:/" {
		t.Fatalf("unexpected yandex list path: %q", gotListPath)
	}

	// Mkdir.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-yx/folders", []byte(`{"name":"Projects"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("yandex mkdir status=%d body=%s", rec.Code, rec.Body.String())
	}
	var folder driveItem
	decodeEnvelopeData(t, rec, &folder)
	if folder.ID != "/Projects" || folder.Kind != "folder" {
		t.Fatalf("unexpected yandex folder: %+v", folder)
	}
	mu.Lock()
	gotCreatePath := createPathSeen
	mu.Unlock()
	if gotCreatePath != "disk:/Projects" {
		t.Fatalf("unexpected yandex mkdir path: %q", gotCreatePath)
	}

	// Upload via href.
	payload := []byte("hello yandex")
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-yx/upload?name=upload.txt", payload, "text/plain", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("yandex upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var uploaded driveItem
	decodeEnvelopeData(t, rec, &uploaded)
	if uploaded.ID != "/upload.txt" || uploaded.SizeBytes != fmt.Sprint(len(payload)) {
		t.Fatalf("unexpected yandex uploaded: %+v", uploaded)
	}
	mu.Lock()
	gotUploadPath, gotUploadBody := uploadPathSeen, append([]byte(nil), uploadBodySeen...)
	mu.Unlock()
	if gotUploadPath != "disk:/upload.txt" || !bytes.Equal(gotUploadBody, payload) {
		t.Fatalf("unexpected yandex upload path=%q body=%q", gotUploadPath, gotUploadBody)
	}

	// Download via href with Range.
	target := "/api/v1/drive/connections/conn-yx/files/" + url.PathEscape("/report.txt") + "/download"
	rec = env.doWithRange(http.MethodGet, target, "bytes=0-3", env.principalA())
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123" {
		t.Fatalf("yandex range download code=%d body=%q", rec.Code, rec.Body.String())
	}
	mu.Lock()
	gotDownloadPath, gotDownloadRange := downloadPathSeen, downloadRangeSeen
	mu.Unlock()
	if gotDownloadPath != "disk:/report.txt" || gotDownloadRange != "bytes=0-3" {
		t.Fatalf("unexpected yandex download path=%q range=%q", gotDownloadPath, gotDownloadRange)
	}

	// Rename/move.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-yx/files/"+url.PathEscape("/report.txt"),
		[]byte(`{"name":"renamed.txt"}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("yandex move status=%d body=%s", rec.Code, rec.Body.String())
	}
	var moved driveItem
	decodeEnvelopeData(t, rec, &moved)
	if moved.ID != "/renamed.txt" || moved.Name != "renamed.txt" {
		t.Fatalf("unexpected yandex moved item: %+v", moved)
	}
	mu.Lock()
	gotMoveQuery := url.Values{}
	for k, v := range moveQuerySeen {
		gotMoveQuery[k] = append([]string(nil), v...)
	}
	mu.Unlock()
	if gotMoveQuery.Get("from") != "disk:/report.txt" || gotMoveQuery.Get("path") != "disk:/renamed.txt" {
		t.Fatalf("unexpected yandex move query: %v", gotMoveQuery)
	}

	// Copy.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-yx/files/"+url.PathEscape("/report.txt")+"/copy",
		[]byte(`{"name":"copy.txt"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("yandex copy status=%d body=%s", rec.Code, rec.Body.String())
	}
	var copied driveItem
	decodeEnvelopeData(t, rec, &copied)
	if copied.ID != "/copy.txt" || copied.Name != "copy.txt" {
		t.Fatalf("unexpected yandex copy item: %+v", copied)
	}
	mu.Lock()
	gotCopyQuery := url.Values{}
	for k, v := range copyQuerySeen {
		gotCopyQuery[k] = append([]string(nil), v...)
	}
	mu.Unlock()
	if gotCopyQuery.Get("from") != "disk:/report.txt" || gotCopyQuery.Get("path") != "disk:/copy.txt" {
		t.Fatalf("unexpected yandex copy query: %v", gotCopyQuery)
	}

	// Trash.
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/conn-yx/files/"+url.PathEscape("/report.txt"), nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("yandex delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	var deleted driveItem
	decodeEnvelopeData(t, rec, &deleted)
	if !deleted.Trashed || deleted.ID != "/report.txt" {
		t.Fatalf("unexpected yandex delete item: %+v", deleted)
	}
	mu.Lock()
	gotDeleteQuery := url.Values{}
	for k, v := range deleteQuerySeen {
		gotDeleteQuery[k] = append([]string(nil), v...)
	}
	mu.Unlock()
	if gotDeleteQuery.Get("path") != "disk:/report.txt" || gotDeleteQuery.Get("permanently") != "false" {
		t.Fatalf("unexpected yandex delete query: %v", gotDeleteQuery)
	}

	// Quota.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-yx/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("yandex quota status=%d body=%s", rec.Code, rec.Body.String())
	}
	var quotaResp struct {
		UsageBytes             *string               `json:"usage_bytes"`
		UsageInDriveTrashBytes *string               `json:"usage_in_drive_trash_bytes"`
		Limit                  domain.NullableMetric `json:"limit"`
	}
	decodeEnvelopeData(t, rec, &quotaResp)
	if quotaResp.UsageBytes == nil || *quotaResp.UsageBytes != "1000" ||
		quotaResp.UsageInDriveTrashBytes == nil || *quotaResp.UsageInDriveTrashBytes != "100" ||
		quotaResp.Limit.Value == nil || *quotaResp.Limit.Value != "5000" {
		t.Fatalf("unexpected yandex quota: %+v", quotaResp)
	}
}

// ---------- WebDAV Drive ----------

type mockWebDAVState struct {
	t           *testing.T
	mu          sync.Mutex
	files       map[string]string // relative path (e.g. /hello.txt) -> content
	folders     map[string]bool
	omitQuota   bool
	probeCalls  int
	listCalls   int
	mkcolCalls  int
	putCalls    int
	getCalls    int
	moveCalls   int
	copyCalls   int
	deleteCalls int
	lastDepth   string
	lastRange   string
	lastDest    string
}

func newMockWebDAV(t *testing.T) (*httptest.Server, *mockWebDAVState) {
	state := &mockWebDAVState{
		t:       t,
		files:   map[string]string{"/hello.txt": "0123456789"},
		folders: map[string]bool{"/docs": true},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "davuser" || pass != "davpass" {
			w.Header().Set("WWW-Authenticate", `Basic realm="webdav"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		state.mu.Lock()
		omitQuota := state.omitQuota
		state.mu.Unlock()

		const endpointPrefix = "/dav"
		if !strings.HasPrefix(r.URL.Path, endpointPrefix) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		pathAfterEndpoint := strings.TrimPrefix(r.URL.Path, endpointPrefix)
		// Probe may target endpoint root "/dav" itself.
		if r.Method == "PROPFIND" && pathAfterEndpoint == "" {
			state.mu.Lock()
			state.probeCalls++
			state.lastDepth = r.Header.Get("Depth")
			state.mu.Unlock()
			if r.Header.Get("Depth") == "0" {
				w.Header().Set("Content-Type", "application/xml; charset=utf-8")
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
				return
			}
		}
		const rootPrefix = "/dav/workspace"
		if !strings.HasPrefix(r.URL.Path, rootPrefix) && r.URL.Path != rootPrefix {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, rootPrefix)
		if rel == "" {
			rel = "/"
		}
		switch r.Method {
		case "PROPFIND":
			state.mu.Lock()
			state.probeCalls++
			state.listCalls++
			state.lastDepth = r.Header.Get("Depth")
			files := map[string]string{}
			for k, v := range state.files {
				files[k] = v
			}
			folders := map[string]bool{}
			for k, v := range state.folders {
				folders[k] = v
			}
			state.mu.Unlock()
			body, _ := io.ReadAll(r.Body)
			var xml strings.Builder
			xml.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
			if r.Header.Get("Depth") == "1" {
				xml.WriteString(`<d:response><d:href>` + rootPrefix + `/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
				if rel == "/" {
					for folder := range folders {
						xml.WriteString(`<d:response><d:href>` + rootPrefix + folder + `/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype><d:displayname>` + strings.TrimPrefix(folder, "/") + `</d:displayname></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
					}
					for file, content := range files {
						xml.WriteString(fmt.Sprintf(`<d:response><d:href>%s%s</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>Tue, 15 Dec 2026 00:00:00 GMT</d:getlastmodified><d:getcontenttype>text/plain</d:getcontenttype><d:displayname>%s</d:displayname></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
							rootPrefix, file, len(content), strings.TrimPrefix(file, "/")))
					}
				}
			} else {
				quotaProps := ""
				if !omitQuota && strings.Contains(string(body), "quota-used-bytes") {
					quotaProps = `<d:quota-used-bytes>100</d:quota-used-bytes><d:quota-available-bytes>900</d:quota-available-bytes>`
				}
				xml.WriteString(`<d:response><d:href>` + rootPrefix + `/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype>` + quotaProps + `</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
			}
			xml.WriteString(`</d:multistatus>`)
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, xml.String())
		case "MKCOL":
			state.mu.Lock()
			state.mkcolCalls++
			state.folders[rel] = true
			state.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			state.mu.Lock()
			state.putCalls++
			state.files[rel] = string(data)
			state.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			state.mu.Lock()
			state.getCalls++
			state.lastRange = r.Header.Get("Range")
			content, ok := state.files[rel]
			state.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if r.Header.Get("Range") == "bytes=2-5" {
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 2-5/%d", len(content)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte(content[2:6]))
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, content)
		case "MOVE", "COPY":
			state.mu.Lock()
			if r.Method == "MOVE" {
				state.moveCalls++
			} else {
				state.copyCalls++
			}
			state.lastDest = r.Header.Get("Destination")
			source := rel
			dest := ""
			if du, err := url.Parse(r.Header.Get("Destination")); err == nil {
				if strings.HasPrefix(du.Path, rootPrefix) {
					dest = strings.TrimPrefix(du.Path, rootPrefix)
				}
			}
			if content, ok := state.files[source]; ok && dest != "" {
				state.files[dest] = content
				if r.Method == "MOVE" {
					delete(state.files, source)
				}
			}
			state.mu.Unlock()
			if dest == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			state.mu.Lock()
			state.deleteCalls++
			delete(state.files, rel)
			delete(state.folders, rel)
			state.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, state
}

func TestWebDAVDriveLifecycle(t *testing.T) {
	srv, state := newMockWebDAV(t)
	env := newMultiDriveTestEnv(t, nil)

	// SSRF metadata IP and non-HTTPS remote endpoints must be rejected.
	bad := []string{
		`{"display_name":"Meta","endpoint_url":"http://169.254.169.254/latest","username":"u","password":"p"}`,
		`{"display_name":"MetaTLS","endpoint_url":"https://169.254.169.254/latest","username":"u","password":"p"}`,
		`{"display_name":"RemoteHTTP","endpoint_url":"http://example.com/dav","username":"u","password":"p"}`,
	}
	for _, body := range bad {
		rec := env.do(http.MethodPost, "/api/v1/drive/connections/webdav", []byte(body), "application/json", env.principalA())
		if rec.Code != http.StatusBadRequest || decodeEnvelopeError(t, rec).Code != domain.CodeInvalidArgument {
			t.Fatalf("expected 400 INVALID_ARGUMENT for %s, got %d %s", body, rec.Code, rec.Body.String())
		}
	}
	var count int
	_ = env.db.QueryRow(env.ctx(), `SELECT COUNT(*) FROM cloud_connections WHERE provider_key = 'webdav_drive'`).Scan(&count)
	if count != 0 {
		t.Fatalf("invalid WebDAV requests must not create connections, count=%d", count)
	}

	// Wrong credentials fail the PROPFIND probe.
	rec := env.do(http.MethodPost, "/api/v1/drive/connections/webdav",
		[]byte(fmt.Sprintf(`{"display_name":"Local DAV","endpoint_url":"%s/dav","username":"davuser","password":"wrongpass","root_path":"/workspace"}`, srv.URL)),
		"application/json", env.principalA())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad WebDAV credentials, got %d %s", rec.Code, rec.Body.String())
	}

	// Create WebDAV connection with root_path.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/webdav",
		[]byte(fmt.Sprintf(`{"display_name":"Local DAV","endpoint_url":"%s/dav","username":"davuser","password":"davpass","root_path":"/workspace"}`, srv.URL)),
		"application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("webdav create status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created domain.CloudConnectionDTO
	decodeEnvelopeData(t, rec, &created)
	if created.ProviderKey != providerWebDAV || created.Status != domain.ConnConnected || created.RemoteName != "Local DAV" || created.ID == "" {
		t.Fatalf("unexpected webdav connection DTO: %+v", created)
	}
	connID := created.ID

	// Vault ciphertext check: must decrypt with AAD and contain credentials, never plaintext in DB.
	var ct, nonce, wrapped, kv, status string
	var version int
	if err := env.db.QueryRow(env.ctx(), `
		SELECT token_ciphertext, token_nonce, wrapped_dek, key_version, record_version, status
		FROM cloud_connections WHERE id = ?
	`, connID).Scan(&ct, &nonce, &wrapped, &kv, &version, &status); err != nil {
		t.Fatalf("read webdav connection: %v", err)
	}
	if ct == "" || nonce == "" || wrapped == "" || status != domain.ConnConnected || version != 1 {
		t.Fatalf("webdav connection not stored correctly: status=%s version=%d ctEmpty=%v", status, version, ct == "")
	}
	if strings.Contains(ct, "davpass") {
		t.Fatalf("webdav ciphertext leaked password")
	}
	plain, err := env.vault.Decrypt(ct, nonce, wrapped, kv, fmtAAD(env.userA, providerWebDAV, connID, version))
	if err != nil {
		t.Fatalf("decrypt webdav credentials: %v", err)
	}
	var creds tokenPayload
	if err := json.Unmarshal(plain, &creds); err != nil {
		t.Fatalf("unmarshal webdav credentials: %v", err)
	}
	if creds.EndpointURL != srv.URL+"/dav" || creds.Username != "davuser" || creds.Password != "davpass" || creds.RootPath != "/workspace" {
		t.Fatalf("unexpected decrypted webdav credentials: %+v", creds)
	}

	// Cross-user isolation: user B cannot list, read, or disconnect A's WebDAV connection.
	for _, ep := range []struct {
		method, path string
	}{
		{http.MethodGet, "/api/v1/drive/connections/" + connID + "/files"},
		{http.MethodGet, "/api/v1/drive/connections/" + connID + "/quota"},
		{http.MethodPost, "/api/v1/drive/connections/" + connID + "/disconnect"},
	} {
		recB := env.do(ep.method, ep.path, nil, "", env.principalB())
		if recB.Code != http.StatusNotFound {
			t.Fatalf("user B %s %s expected 404, got %d %s", ep.method, ep.path, recB.Code, recB.Body.String())
		}
	}
	var listA []domain.CloudConnectionDTO
	recA := env.do(http.MethodGet, "/api/v1/drive/connections", nil, "", env.principalB())
	decodeEnvelopeData(t, recA, &listA)
	if len(listA) != 0 {
		t.Fatalf("user B should not see A's webdav connection: %+v", listA)
	}

	// Browse root via PROPFIND Depth: 1.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/"+connID+"/files", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("webdav list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Items      []driveItem `json:"items"`
		ScopeLabel string      `json:"scope_label"`
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 2 {
		t.Fatalf("webdav expected 2 items, got %+v", listResp.Items)
	}
	byPath := map[string]driveItem{}
	for _, it := range listResp.Items {
		byPath[it.ID] = it
	}
	if f, ok := byPath["/hello.txt"]; !ok || f.Kind != "file" || f.SizeBytes != "10" || f.MimeType != "text/plain" {
		t.Fatalf("webdav file item wrong: %+v", byPath)
	}
	if d, ok := byPath["/docs"]; !ok || d.Kind != "folder" {
		t.Fatalf("webdav folder item wrong: %+v", byPath)
	}
	state.mu.Lock()
	gotDepth, gotListCalls := state.lastDepth, state.listCalls
	state.mu.Unlock()
	if gotDepth != "1" || gotListCalls == 0 {
		t.Fatalf("webdav PROPFIND Depth:1 not used: depth=%q calls=%d", gotDepth, gotListCalls)
	}

	// Create folder with MKCOL.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/"+connID+"/folders",
		[]byte(`{"name":"Projects"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("webdav mkdir status=%d body=%s", rec.Code, rec.Body.String())
	}
	var folder driveItem
	decodeEnvelopeData(t, rec, &folder)
	if folder.ID != "/Projects" || folder.Kind != "folder" {
		t.Fatalf("unexpected webdav folder: %+v", folder)
	}
	state.mu.Lock()
	gotMKCOL := state.mkcolCalls
	state.mu.Unlock()
	if gotMKCOL != 1 {
		t.Fatalf("expected 1 MKCOL call, got %d", gotMKCOL)
	}

	// Upload with PUT.
	payload := []byte("hello webdav")
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/"+connID+"/upload?name=upload.txt&parent_id="+url.QueryEscape("/Projects"),
		payload, "text/plain", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("webdav upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var uploaded driveItem
	decodeEnvelopeData(t, rec, &uploaded)
	if uploaded.ID != "/Projects/upload.txt" || uploaded.SizeBytes != fmt.Sprint(len(payload)) {
		t.Fatalf("unexpected webdav uploaded item: %+v", uploaded)
	}
	state.mu.Lock()
	gotPutCalls, uploadedStored := state.putCalls, state.files["/Projects/upload.txt"]
	state.mu.Unlock()
	if gotPutCalls != 1 || uploadedStored != string(payload) {
		t.Fatalf("webdav PUT not stored correctly: calls=%d content=%q", gotPutCalls, uploadedStored)
	}

	// Download GET with Range.
	target := "/api/v1/drive/connections/" + connID + "/files/" + url.PathEscape("/hello.txt") + "/download"
	rec = env.doWithRange(http.MethodGet, target, "bytes=2-5", env.principalA())
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "2345" || rec.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("webdav range download code=%d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	state.mu.Lock()
	gotGetCalls, gotRange := state.getCalls, state.lastRange
	state.mu.Unlock()
	if gotGetCalls == 0 || gotRange != "bytes=2-5" {
		t.Fatalf("webdav GET Range not forwarded: calls=%d range=%q", gotGetCalls, gotRange)
	}

	// Rename with MOVE.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/"+connID+"/files/"+url.PathEscape("/hello.txt"),
		[]byte(`{"name":"renamed.txt"}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("webdav rename status=%d body=%s", rec.Code, rec.Body.String())
	}
	var renamed driveItem
	decodeEnvelopeData(t, rec, &renamed)
	if renamed.ID != "/renamed.txt" || renamed.Name != "renamed.txt" {
		t.Fatalf("unexpected webdav renamed item: %+v", renamed)
	}
	state.mu.Lock()
	gotMoveCalls, gotDest := state.moveCalls, state.lastDest
	movedContent, movedExists := state.files["/renamed.txt"]
	state.mu.Unlock()
	if gotMoveCalls != 1 || !strings.HasSuffix(gotDest, "/dav/workspace/renamed.txt") || !movedExists || movedContent != "0123456789" {
		t.Fatalf("webdav MOVE failed: calls=%d dest=%q exists=%v content=%q", gotMoveCalls, gotDest, movedExists, movedContent)
	}

	// Copy with COPY.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/"+connID+"/files/"+url.PathEscape("/renamed.txt")+"/copy",
		[]byte(`{"name":"copy.txt"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("webdav copy status=%d body=%s", rec.Code, rec.Body.String())
	}
	var copied driveItem
	decodeEnvelopeData(t, rec, &copied)
	if copied.ID != "/copy.txt" || copied.Name != "copy.txt" {
		t.Fatalf("unexpected webdav copy item: %+v", copied)
	}
	state.mu.Lock()
	gotCopyCalls := state.copyCalls
	_, copyExists := state.files["/copy.txt"]
	state.mu.Unlock()
	if gotCopyCalls != 1 || !copyExists {
		t.Fatalf("webdav COPY failed: calls=%d exists=%v", gotCopyCalls, copyExists)
	}

	// Delete with DELETE.
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/"+connID+"/files/"+url.PathEscape("/renamed.txt"), nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("webdav delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	var deleted driveItem
	decodeEnvelopeData(t, rec, &deleted)
	if !deleted.Trashed || deleted.ID != "/renamed.txt" {
		t.Fatalf("unexpected webdav delete item: %+v", deleted)
	}
	state.mu.Lock()
	gotDeleteCalls := state.deleteCalls
	_, stillExists := state.files["/renamed.txt"]
	state.mu.Unlock()
	if gotDeleteCalls != 1 || stillExists {
		t.Fatalf("webdav DELETE failed: calls=%d exists=%v", gotDeleteCalls, stillExists)
	}

	// Quota with values, then omitted quota must be null/unknown.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/"+connID+"/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("webdav quota status=%d body=%s", rec.Code, rec.Body.String())
	}
	var quotaResp struct {
		UsageBytes *string               `json:"usage_bytes"`
		Limit      domain.NullableMetric `json:"limit"`
	}
	decodeEnvelopeData(t, rec, &quotaResp)
	if quotaResp.UsageBytes == nil || *quotaResp.UsageBytes != "100" || quotaResp.Limit.Value == nil || *quotaResp.Limit.Value != "1000" {
		t.Fatalf("unexpected webdav quota: %+v", quotaResp)
	}
	state.mu.Lock()
	state.omitQuota = true
	state.mu.Unlock()
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/"+connID+"/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("webdav quota omitted status=%d body=%s", rec.Code, rec.Body.String())
	}
	decodeEnvelopeData(t, rec, &quotaResp)
	if quotaResp.UsageBytes != nil || quotaResp.Limit.Value != nil || quotaResp.Limit.Reason != "unknown" {
		t.Fatalf("webdav omitted quota must be null/unknown: %+v", quotaResp)
	}

	// Disconnect wipes encrypted credentials cleanly.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/"+connID+"/disconnect", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("webdav disconnect status=%d body=%s", rec.Code, rec.Body.String())
	}
	var disc disconnectResponse
	decodeEnvelopeData(t, rec, &disc)
	if disc.Status != domain.ConnDisconnected || !disc.LocalDisconnected || !disc.RemoteRevoked {
		t.Fatalf("unexpected webdav disconnect: %+v", disc)
	}
	var afterStatus, afterCT, afterNonce, afterWrapped string
	_ = env.db.QueryRow(env.ctx(), `
		SELECT status, token_ciphertext, token_nonce, wrapped_dek FROM cloud_connections WHERE id = ?
	`, connID).Scan(&afterStatus, &afterCT, &afterNonce, &afterWrapped)
	if afterStatus != domain.ConnDisconnected || afterCT != "" || afterNonce != "" || afterWrapped != "" {
		t.Fatalf("webdav credentials not wiped: status=%s ct=%q nonce=%q wrapped=%q", afterStatus, afterCT, afterNonce, afterWrapped)
	}
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/"+connID+"/files", nil, "", env.principalA())
	if rec.Code != http.StatusConflict || decodeEnvelopeError(t, rec).Code != domain.CodeDriveReauthReq {
		t.Fatalf("webdav operations must be blocked after disconnect, got %d %s", rec.Code, rec.Body.String())
	}
}
