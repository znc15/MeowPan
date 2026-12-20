package shares

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func httpwrapWriteError(w http.ResponseWriter, r *http.Request, status int, code string) {
	httpwrap.WriteError(w, r, domain.NewAPIError(status, code, "test error", false))
}

type fakeAuth struct {
	mu sync.Mutex
}

func (a *fakeAuth) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := strings.TrimSpace(r.Header.Get("X-Test-User"))
		if userID == "" {
			httpwrapWriteError(w, r, http.StatusUnauthorized, domain.CodeSessionExpired)
			return
		}
		role := strings.TrimSpace(r.Header.Get("X-Test-Role"))
		if role == "" {
			role = domain.RoleUser
		}
		scope := strings.TrimSpace(r.Header.Get("X-Test-Token-Scope"))
		sessionID := ""
		if scope == "" {
			sessionID = "ses-" + userID
		}
		p := &domain.Principal{UserID: userID, Email: userID + "@example.test", Name: userID, Role: role, GroupID: "grp-user", SessionID: sessionID, TokenScope: scope}
		next.ServeHTTP(w, r.WithContext(domain.ContextWithPrincipal(r.Context(), p)))
	})
}

func (a *fakeAuth) OptionalAuth(next http.Handler) http.Handler { return next }

func (a *fakeAuth) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler { return next }
}

func (a *fakeAuth) RequireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Test-CSRF") != "ok" {
			httpwrapWriteError(w, r, http.StatusForbidden, domain.CodePermissionDenied)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *fakeAuth) VerifyRecentAuth(p *domain.Principal, maxAge time.Duration) bool { return true }

func (a *fakeAuth) CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error) {
	return "sess", "csrf", nil
}

func (a *fakeAuth) GetUserByID(ctx context.Context, userID string) (*domain.User, *domain.APIError) {
	return &domain.User{ID: userID}, nil
}

func (a *fakeAuth) ReserveQuota(ctx context.Context, userID, operationID string, bytes int64) *domain.APIError {
	return nil
}

func (a *fakeAuth) CommitQuota(ctx context.Context, userID, operationID string, actualBytes int64) *domain.APIError {
	return nil
}

func (a *fakeAuth) ReleaseQuota(ctx context.Context, userID, operationID string) *domain.APIError {
	return nil
}

func (a *fakeAuth) AdjustUsedQuota(ctx context.Context, userID string, deltaBytes int64) *domain.APIError {
	return nil
}

type diskStorage struct {
	mu   sync.Mutex
	root string
}

func newDiskStorage(root string) *diskStorage {
	_ = os.MkdirAll(root, 0o755)
	return &diskStorage{root: root}
}

func (d *diskStorage) Kind() string { return "local" }

func (d *diskStorage) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{Multipart: true, Range: true, Copy: true, StreamRead: true, Delete: true}
}

func (d *diskStorage) path(key string) string {
	return filepath.Join(d.root, filepath.FromSlash(key))
}

func (d *diskStorage) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
	return "du-" + uuid.NewString(), nil
}

func (d *diskStorage) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", "", 0, err
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	return sha, sha, int64(len(data)), nil
}

func (d *diskStorage) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	return nil, fmt.Errorf("not used")
}

func (d *diskStorage) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
	return nil
}

func (d *diskStorage) PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	full := d.path(storageKey)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	return &domain.ObjectMeta{StorageKey: storageKey, SizeBytes: int64(len(data)), ETag: sha, SHA256: sha}, nil
}

func (d *diskStorage) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	data, err := os.ReadFile(d.path(storageKey))
	if err != nil {
		return nil, 0, err
	}
	total := int64(len(data))
	if offset < 0 || offset > total {
		return nil, total, fmt.Errorf("invalid offset")
	}
	if length < 0 || offset+length > total {
		length = total - offset
	}
	return io.NopCloser(bytes.NewReader(data[offset : offset+length])), total, nil
}

func (d *diskStorage) CopyObject(ctx context.Context, srcKey, dstKey string) (*domain.ObjectMeta, error) {
	return nil, fmt.Errorf("not used")
}

func (d *diskStorage) DeleteObject(ctx context.Context, storageKey string) error { return nil }

func (d *diskStorage) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "", nil
}

func (d *diskStorage) Probe(ctx context.Context) (int64, error) { return 1, nil }

type fakeRegistry struct {
	driver domain.StorageDriver
}

func (r *fakeRegistry) DriverForPolicy(ctx context.Context, policyID string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	return r.driver, &domain.StoragePolicyInfo{ID: policyID, Name: "本地 SSD", Label: "本地存储 NVMe SSD", MaxFileSizeBytes: strconv.FormatInt(1<<30, 10), Enabled: true}, nil
}

func (r *fakeRegistry) ListPolicies(ctx context.Context) ([]domain.StoragePolicyInfo, *domain.APIError) {
	_, info, _ := r.DriverForPolicy(ctx, "pol-local")
	return []domain.StoragePolicyInfo{*info}, nil
}

func (r *fakeRegistry) ProbePolicy(ctx context.Context, policyID string) (*domain.ProbeResult, *domain.APIError) {
	return &domain.ProbeResult{PolicyID: policyID, Healthy: true}, nil
}

type sharesHarness struct {
	t       *testing.T
	db      *db.DB
	cfg     *config.Config
	handler http.Handler
	driver  *diskStorage
}

// A previous copy worker may still hold its connection as the next fixture starts.
const sharesTestDB = "file::memory:?cache=private&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)"

func newSharesHarness(t *testing.T) *sharesHarness {
	t.Helper()
	database, err := db.Open(sharesTestDB)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	ctx := context.Background()
	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tempDir := t.TempDir()
	masterKey := sha256.Sum256([]byte("test-shares-master-key"))
	cfg := &config.Config{
		BaseURL:        "http://localhost:5183",
		AllowedOrigins: []string{"http://localhost:5183"},
		DataDir:        tempDir,
		CursorSecret:   []byte("test-cursor-secret"),
		SessionSecret:  []byte("test-session-secret"),
		MasterKeys:     map[string][]byte{"v1": masterKey[:]},
		ActiveKeyVer:   "v1",
		AdminEmail:     "admin@meowpan.local",
		AdminPassword:  "MeowPan#2026!",
		MaxUploadBytes: 1 << 30,
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	insertTestUser(t, database, "usr-a", "a@example.test", "Alice")
	insertTestUser(t, database, "usr-b", "b@example.test", "Bob")
	driver := newDiskStorage(filepath.Join(tempDir, "objects"))
	reg := &fakeRegistry{driver: driver}
	svc := NewService(database, cfg, &fakeAuth{}, reg)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	return &sharesHarness{t: t, db: database, cfg: cfg, handler: mux, driver: driver}
}

func insertTestUser(t *testing.T, database *db.DB, id, email, name string) {
	t.Helper()
	now := domain.NowUTC()
	_, err := database.Exec(context.Background(), `
		INSERT INTO users (id, email, name, password_hash, group_id, role, status, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, created_at, updated_at)
		VALUES (?, ?, ?, '', 'grp-user', 'user', 'active', ?, 0, 0, '{}', ?, ?)
	`, id, email, name, int64(50)*1000*1000*1000, now, now)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
}

func (h *sharesHarness) insertFolder(id, owner, parent, name string) {
	h.t.Helper()
	now := domain.NowUTC()
	_, err := h.db.Exec(context.Background(), `
		INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
			version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
			starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 'folder', 'folder', '', 1, NULL, 'pol-local', 0, '', ?, '', '[]', '{}', 0, 0, '', '', '', NULL, NULL, ?, ?)
	`, id, owner, owner, parent, name, name, "etag-"+id, now, now)
	if err != nil {
		h.t.Fatalf("insert folder: %v", err)
	}
}

func (h *sharesHarness) insertFile(id, owner, parent, name, mime, content string) {
	h.t.Helper()
	ctx := context.Background()
	key := "t/" + owner + "/" + id
	meta, err := h.driver.PutObject(ctx, key, mime, strings.NewReader(content), int64(len(content)))
	if err != nil {
		h.t.Fatalf("put object: %v", err)
	}
	now := domain.NowUTC()
	objID := "obj-" + id
	_, err = h.db.Exec(ctx, `
		INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
		VALUES (?, 'pol-local', ?, ?, ?, ?, ?, 1, ?)
	`, objID, meta.StorageKey, meta.SizeBytes, meta.SHA256, meta.ETag, mime, now)
	if err != nil {
		h.t.Fatalf("insert object: %v", err)
	}
	_, err = h.db.Exec(ctx, `
		INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
			version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
			starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 'file', 'doc', '', 1, ?, 'pol-local', ?, ?, ?, ?, '[]', '{}', 0, 0, '', '', '', NULL, NULL, ?, ?)
	`, id, owner, owner, parent, name, name, objID, meta.SizeBytes, meta.SHA256, meta.ETag, mime, now, now)
	if err != nil {
		h.t.Fatalf("insert node: %v", err)
	}
	_, err = h.db.Exec(ctx, `
		INSERT INTO node_versions (id, node_id, version_no, object_id, size_bytes, sha256, etag, author_id, note, created_at)
		VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'test', ?)
	`, "ver-"+id, id, objID, meta.SizeBytes, meta.SHA256, meta.ETag, owner, now)
	if err != nil {
		h.t.Fatalf("insert version: %v", err)
	}
}

type testResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

func (h *sharesHarness) do(method, path, user, body string, headers ...map[string]string) testResponse {
	h.t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if user != "" {
		req.Header.Set("X-Test-User", user)
		req.Header.Set("X-Test-CSRF", "ok")
		req.RemoteAddr = "192.0.2.20:5555"
	} else {
		req.RemoteAddr = "198.51.100.7:4444"
	}
	for _, hdr := range headers {
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return testResponse{Status: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes()}
}

func decodeData[T any](t *testing.T, resp testResponse) T {
	t.Helper()
	var env struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		t.Fatalf("decode data: %v body=%s", err, string(resp.Body))
	}
	return env.Data
}

func decodeError(t *testing.T, resp testResponse) domain.APIError {
	t.Helper()
	var env struct {
		Error domain.APIError `json:"error"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		t.Fatalf("decode error: %v body=%s", err, string(resp.Body))
	}
	return env.Error
}

func decodeListNodes(t *testing.T, resp testResponse) []domain.NodeDTO {
	t.Helper()
	var env struct {
		Data []domain.NodeDTO `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		t.Fatalf("decode list: %v body=%s", err, string(resp.Body))
	}
	return env.Data
}

func cookieFromResponse(t *testing.T, resp testResponse, cookieName string) string {
	t.Helper()
	for _, sc := range resp.Header.Values("Set-Cookie") {
		parts := strings.SplitN(sc, ";", 2)
		kv := parts[0]
		if strings.HasPrefix(kv, cookieName+"=") {
			return kv
		}
	}
	t.Fatalf("cookie %s not found in Set-Cookie: %v", cookieName, resp.Header.Values("Set-Cookie"))
	return ""
}

func (h *sharesHarness) createShare(user, body string) domain.ShareDTO {
	h.t.Helper()
	resp := h.do(http.MethodPost, "/api/v1/shares", user, body)
	if resp.Status != http.StatusCreated {
		h.t.Fatalf("create share status=%d body=%s", resp.Status, string(resp.Body))
	}
	return decodeData[domain.ShareDTO](h.t, resp)
}

func TestCreateShareExpiry(t *testing.T) {
	h := newSharesHarness(t)
	h.insertFolder("dir", "usr-a", "root", "Shared")
	const future = "2099-02-03T00:15:00+08:00"
	share := h.createShare("usr-a", `{"node_id":"dir","expires_at":"`+future+`"}`)
	if share.ExpiresAt == nil {
		t.Fatal("missing custom expiry")
	}
	at, err := time.Parse(time.RFC3339Nano, *share.ExpiresAt)
	if err != nil || at.Location() != time.UTC || !at.Equal(time.Date(2099, 2, 2, 16, 15, 0, 0, time.UTC)) {
		t.Fatalf("unexpected UTC expiry %q", *share.ExpiresAt)
	}
	public := h.do(http.MethodGet, "/api/v1/public/shares/"+share.Token, "", "")
	if got := decodeData[domain.ShareDTO](t, public).ExpiresAt; got == nil || *got != *share.ExpiresAt {
		t.Fatal("public share did not retain the custom expiry")
	}

	for _, field := range []string{
		`"expires_at":""`,
		`"expires_at":"2099-02-03T00:15:00"`,
		`"expires_at":"2000-01-01T00:00:00Z"`,
		`"expires_at":"` + future + `","expires_in_days":0`,
		`"expires_in_days":-1`,
	} {
		resp := h.do(http.MethodPost, "/api/v1/shares", "usr-a", `{"node_id":"dir",`+field+`}`)
		if resp.Status != http.StatusBadRequest || decodeError(t, resp).Code != domain.CodeInvalidArgument {
			t.Errorf("%s: expected invalid argument, got status %d", field, resp.Status)
		}
	}
	if s := h.createShare("usr-a", `{"node_id":"dir","expires_in_days":0}`); s.ExpiresAt != nil {
		t.Fatal("zero days should create a permanent link")
	}
	for _, tc := range []struct {
		body string
		days int
	}{
		{`{"node_id":"dir"}`, 7},
		{`{"node_id":"dir","expires_in_days":1}`, 1},
		{`{"node_id":"dir","expires_in_days":30}`, 30},
	} {
		s := h.createShare("usr-a", tc.body)
		created, err := time.Parse(time.RFC3339Nano, s.CreatedAt)
		if err != nil || s.ExpiresAt == nil || *s.ExpiresAt != created.AddDate(0, 0, tc.days).Format(time.RFC3339Nano) {
			t.Errorf("%s: expected %d days from creation", tc.body, tc.days)
		}
	}
}

func TestShareCreateListResetAndOneTimeCode(t *testing.T) {
	h := newSharesHarness(t)
	h.insertFile("file-1", "usr-a", "root", "secret.txt", "text/plain", "classified")

	share := h.createShare("usr-a", `{"node_id":"file-1","auto_password":true}`)
	if share.Token == "" || share.ExtractCode == "" || !share.HasPassword {
		t.Fatalf("expected token+extract_code on creation: %+v", share)
	}
	if share.URL == "" || !strings.Contains(share.URL, share.Token) {
		t.Fatalf("unexpected share URL: %q", share.URL)
	}
	// DB must only store token hash/encrypted token + Argon2id hash + encrypted code, never plaintext.
	var tokenHash, tokenPrefix, tokenEnc, passwordHash, passwordEnc string
	if err := h.db.QueryRow(context.Background(), `SELECT token_hash, token_prefix, token_enc, password_hash, password_enc FROM shares WHERE id = ?`, share.ID).Scan(&tokenHash, &tokenPrefix, &tokenEnc, &passwordHash, &passwordEnc); err != nil {
		t.Fatalf("query share: %v", err)
	}
	if tokenHash == share.Token || tokenHash != hashToken(share.Token) {
		t.Fatalf("token not hashed correctly")
	}
	if tokenEnc == "" || tokenEnc == share.Token {
		t.Fatalf("token_enc must be encrypted at rest")
	}
	if tokenPrefix == "" || len(tokenPrefix) > len(share.Token) {
		t.Fatalf("bad token prefix %q", tokenPrefix)
	}
	if !strings.HasPrefix(passwordHash, "$argon2id$") || strings.Contains(passwordHash, share.ExtractCode) {
		t.Fatalf("password hash invalid or plaintext leaked")
	}
	if passwordEnc == "" || passwordEnc == share.ExtractCode || strings.Contains(passwordEnc, share.ExtractCode) {
		t.Fatalf("password_enc must be encrypted at rest")
	}

	// List must never expose password hash or plaintext extract code, but must decrypt token for owner links.
	resp := h.do(http.MethodGet, "/api/v1/shares", "usr-a", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("list shares status=%d body=%s", resp.Status, string(resp.Body))
	}
	if strings.Contains(string(resp.Body), share.ExtractCode) || strings.Contains(string(resp.Body), passwordHash) {
		t.Fatalf("list leaked secret: %s", string(resp.Body))
	}
	var env struct {
		Data []domain.ShareDTO `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		t.Fatalf("decode share list: %v", err)
	}
	if len(env.Data) != 1 || env.Data[0].ID != share.ID || env.Data[0].NodeName != "secret.txt" || env.Data[0].ExtractCode != "" || !env.Data[0].HasPassword {
		t.Fatalf("unexpected share list: %+v", env.Data)
	}
	if env.Data[0].Token != share.Token || env.Data[0].URL != "/s/"+share.Token {
		t.Fatalf("list should expose decrypted owner link: %+v", env.Data[0])
	}

	// Cross-user isolation.
	resp = h.do(http.MethodGet, "/api/v1/shares", "usr-b", "")
	var envB struct {
		Data []domain.ShareDTO `json:"data"`
	}
	_ = json.Unmarshal(resp.Body, &envB)
	if len(envB.Data) != 0 {
		t.Fatalf("user B saw user A shares")
	}
	resp = h.do(http.MethodPost, "/api/v1/shares", "usr-b", `{"node_id":"file-1"}`)
	if resp.Status != http.StatusNotFound {
		t.Fatalf("user B shared A's node: %d", resp.Status)
	}
	resp = h.do(http.MethodDelete, "/api/v1/shares/"+share.ID, "usr-b", "")
	if resp.Status != http.StatusNotFound {
		t.Fatalf("user B revoked A's share: %d", resp.Status)
	}
	resp = h.do(http.MethodPost, "/api/v1/shares/"+share.ID+"/reset-code", "usr-b", "")
	if resp.Status != http.StatusNotFound {
		t.Fatalf("user B reset A's code: %d", resp.Status)
	}

	// Reset code returns a new plaintext code once and bumps auth_version.
	var beforeVer int
	_ = h.db.QueryRow(context.Background(), `SELECT auth_version FROM shares WHERE id = ?`, share.ID).Scan(&beforeVer)
	resp = h.do(http.MethodPost, "/api/v1/shares/"+share.ID+"/reset-code", "usr-a", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("reset code status=%d body=%s", resp.Status, string(resp.Body))
	}
	reset := decodeData[map[string]any](t, resp)
	newCode := reset["extract_code"].(string)
	if newCode == "" || newCode == share.ExtractCode || reset["has_password"] != true {
		t.Fatalf("unexpected reset: %v", reset)
	}
	var afterVer int
	_ = h.db.QueryRow(context.Background(), `SELECT auth_version FROM shares WHERE id = ?`, share.ID).Scan(&afterVer)
	if afterVer != beforeVer+1 {
		t.Fatalf("expected auth_version increment, got %d -> %d", beforeVer, afterVer)
	}
}

func TestGuestLockedUnlockRateLimitAndSubtreeJail(t *testing.T) {
	h := newSharesHarness(t)
	// Shared folder with nested child and file; sibling outside subtree.
	h.insertFolder("dir-root", "usr-a", "root", "SharedFolder")
	h.insertFolder("dir-child", "usr-a", "dir-root", "Child")
	h.insertFile("file-inside", "usr-a", "dir-child", "inside.txt", "text/plain", "inside-content")
	h.insertFile("file-outside", "usr-a", "root", "outside.txt", "text/plain", "outside-secret")

	share := h.createShare("usr-a", `{"node_id":"dir-root","auto_password":true,"expires_in_days":7}`)
	path := "/api/v1/public/shares/" + share.Token

	// Locked metadata must be minimal.
	resp := h.do(http.MethodGet, path, "", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("locked public share status=%d body=%s", resp.Status, string(resp.Body))
	}
	var locked struct {
		ShareID   string `json:"share_id"`
		Locked    bool   `json:"locked"`
		OwnerName string `json:"owner_name"`
		NodeName  string `json:"node_name"`
		NodeKind  string `json:"node_kind"`
		FileType  string `json:"file_type"`
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(resp.Body, &env)
	if err := json.Unmarshal(env.Data, &locked); err != nil {
		t.Fatalf("decode locked: %v", err)
	}
	if !locked.Locked || locked.ShareID != share.ID || locked.OwnerName != "Alice" || locked.NodeName != "SharedFolder" || locked.NodeKind != "folder" {
		t.Fatalf("unexpected locked payload: %+v", locked)
	}
	if strings.Contains(string(env.Data), "children") || strings.Contains(string(env.Data), "allow_download") || strings.Contains(string(env.Data), "file-inside") {
		t.Fatalf("locked payload leaked restricted metadata: %s", string(env.Data))
	}

	// Without unlock, children/download must be denied.
	resp = h.do(http.MethodGet, path+"/children", "", "")
	if resp.Status != http.StatusForbidden {
		t.Fatalf("children without unlock expected 403, got %d", resp.Status)
	}
	resp = h.do(http.MethodGet, path+"/download?node_id=file-inside", "", "")
	if resp.Status != http.StatusForbidden {
		t.Fatalf("download without unlock expected 403, got %d", resp.Status)
	}

	// Wrong code five times -> 403, sixth -> 429 RATE_LIMITED with retry_after_seconds.
	for i := range 5 {
		r := h.do(http.MethodPost, path+"/unlock", "", `{"code":"WRONG"}`)
		if r.Status != http.StatusForbidden {
			t.Fatalf("wrong code attempt %d expected 403, got %d body=%s", i+1, r.Status, string(r.Body))
		}
	}
	r := h.do(http.MethodPost, path+"/unlock", "", `{"code":"WRONG"}`)
	if r.Status != http.StatusTooManyRequests {
		t.Fatalf("6th wrong attempt expected 429, got %d body=%s", r.Status, string(r.Body))
	}
	ae := decodeError(t, r)
	if ae.Code != domain.CodeRateLimited || ae.RetryAfterSeconds == nil || *ae.RetryAfterSeconds < 1 {
		t.Fatalf("expected RATE_LIMITED with retry_after_seconds, got %+v", ae)
	}

	// New share for successful unlock + cookie + subtree operations.
	share2 := h.createShare("usr-a", `{"node_id":"dir-root","password":"RightCode1"}`)
	path2 := "/api/v1/public/shares/" + share2.Token
	resp = h.do(http.MethodPost, path2+"/unlock", "", `{"code":"WrongCode"}`)
	if resp.Status != http.StatusForbidden {
		t.Fatalf("wrong password expected 403, got %d", resp.Status)
	}
	resp = h.do(http.MethodPost, path2+"/unlock", "", `{"code":"RightCode1"}`)
	if resp.Status != http.StatusOK {
		t.Fatalf("unlock status=%d body=%s", resp.Status, string(resp.Body))
	}
	setCookie := resp.Header.Get("Set-Cookie")
	if !strings.Contains(setCookie, "HttpOnly") || !strings.Contains(strings.ToLower(setCookie), "samesite=lax") || !strings.Contains(setCookie, "meowpan_share_"+share2.ID) {
		t.Fatalf("unexpected unlock cookie: %q", setCookie)
	}
	cookie := cookieFromResponse(t, resp, "meowpan_share_"+share2.ID)
	unlocked := decodeData[map[string]any](t, resp)
	if unlocked["locked"] != false || unlocked["allow_preview"] != true || unlocked["allow_download"] != true {
		t.Fatalf("unexpected unlocked payload: %v", unlocked)
	}
	childrenRaw, ok := unlocked["children"].([]any)
	if !ok || len(childrenRaw) != 1 {
		t.Fatalf("expected 1 root child, got %v", unlocked["children"])
	}

	// Now unlocked GET returns node+children and increments views.
	var viewsBefore int64
	_ = h.db.QueryRow(context.Background(), `SELECT views FROM shares WHERE id = ?`, share2.ID).Scan(&viewsBefore)
	resp = h.do(http.MethodGet, path2, "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusOK || strings.Contains(string(resp.Body), `"locked":true`) {
		t.Fatalf("unlocked GET status=%d body=%s", resp.Status, string(resp.Body))
	}
	var viewsAfter int64
	_ = h.db.QueryRow(context.Background(), `SELECT views FROM shares WHERE id = ?`, share2.ID).Scan(&viewsAfter)
	if viewsAfter <= viewsBefore {
		t.Fatalf("expected views increment %d -> %d", viewsBefore, viewsAfter)
	}

	// Children inside subtree allowed; outside sibling strictly denied 403.
	resp = h.do(http.MethodGet, path2+"/children", "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusOK {
		t.Fatalf("root children status=%d body=%s", resp.Status, string(resp.Body))
	}
	rootChildren := decodeListNodes(t, resp)
	if len(rootChildren) != 1 || rootChildren[0].ID != "dir-child" {
		t.Fatalf("unexpected root children: %+v", rootChildren)
	}
	resp = h.do(http.MethodGet, path2+"/children?parent_id=dir-child", "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusOK {
		t.Fatalf("nested children status=%d body=%s", resp.Status, string(resp.Body))
	}
	nested := decodeListNodes(t, resp)
	if len(nested) != 1 || nested[0].ID != "file-inside" {
		t.Fatalf("unexpected nested children: %+v", nested)
	}
	resp = h.do(http.MethodGet, path2+"/children?parent_id=file-outside", "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusForbidden || decodeError(t, resp).Code != domain.CodePermissionDenied {
		t.Fatalf("subtree escape expected 403, got %d body=%s", resp.Status, string(resp.Body))
	}
	resp = h.do(http.MethodGet, path2+"/children?parent_id=root", "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusForbidden {
		t.Fatalf("root escape expected 403, got %d", resp.Status)
	}
	// Download inside subtree with cookie and Range.
	resp = h.do(http.MethodGet, path2+"/download?node_id=file-inside", "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusOK || string(resp.Body) != "inside-content" {
		t.Fatalf("guest download status=%d body=%q", resp.Status, string(resp.Body))
	}
	resp = h.do(http.MethodGet, path2+"/download?node_id=file-inside", "", "", map[string]string{"Cookie": cookie, "Range": "bytes=0-5"})
	if resp.Status != http.StatusPartialContent || string(resp.Body) != "inside" {
		t.Fatalf("guest range download status=%d body=%q", resp.Status, string(resp.Body))
	}
	var downloads int64
	_ = h.db.QueryRow(context.Background(), `SELECT downloads FROM shares WHERE id = ?`, share2.ID).Scan(&downloads)
	if downloads < 2 {
		t.Fatalf("expected downloads increment, got %d", downloads)
	}
	// Download outside subtree denied.
	resp = h.do(http.MethodGet, path2+"/download?node_id=file-outside", "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusForbidden {
		t.Fatalf("outside download expected 403, got %d body=%s", resp.Status, string(resp.Body))
	}
	// Preview inside subtree (sandbox headers).
	resp = h.do(http.MethodGet, path2+"/preview?node_id=file-inside", "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusOK {
		t.Fatalf("guest preview status=%d body=%s", resp.Status, string(resp.Body))
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing sandbox headers: %v", resp.Header)
	}

	// Reset code invalidates existing guest unlock cookie.
	resp = h.do(http.MethodPost, "/api/v1/shares/"+share2.ID+"/reset-code", "usr-a", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("reset code status=%d", resp.Status)
	}
	resp = h.do(http.MethodGet, path2+"/children", "", "", map[string]string{"Cookie": cookie})
	if resp.Status != http.StatusForbidden {
		t.Fatalf("old cookie should be invalid after reset, got %d body=%s", resp.Status, string(resp.Body))
	}

	// Immediate revoke blocks subsequent public access and download with 404.
	share3 := h.createShare("usr-a", `{"node_id":"file-inside"}`)
	path3 := "/api/v1/public/shares/" + share3.Token
	resp = h.do(http.MethodGet, path3+"/download", "", "")
	if resp.Status != http.StatusOK || string(resp.Body) != "inside-content" {
		t.Fatalf("public no-password download status=%d body=%q", resp.Status, string(resp.Body))
	}
	resp = h.do(http.MethodDelete, "/api/v1/shares/"+share3.ID, "usr-a", "")
	if resp.Status != http.StatusNoContent {
		t.Fatalf("revoke status=%d body=%s", resp.Status, string(resp.Body))
	}
	resp = h.do(http.MethodGet, path3, "", "")
	if resp.Status != http.StatusNotFound {
		t.Fatalf("revoked share GET expected 404, got %d", resp.Status)
	}
	resp = h.do(http.MethodGet, path3+"/download", "", "")
	if resp.Status != http.StatusNotFound {
		t.Fatalf("revoked share download expected 404, got %d", resp.Status)
	}

	// allow_download / allow_preview respected on another share.
	share4 := h.createShare("usr-a", `{"node_id":"file-inside","allow_download":false,"allow_preview":true}`)
	path4 := "/api/v1/public/shares/" + share4.Token
	resp = h.do(http.MethodGet, path4+"/download", "", "")
	if resp.Status != http.StatusForbidden {
		t.Fatalf("allow_download false expected 403, got %d", resp.Status)
	}
	resp = h.do(http.MethodGet, path4+"/preview", "", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("allow_preview true expected 200, got %d", resp.Status)
	}
}
