package trash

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
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func httpwrapWriteError(w http.ResponseWriter, r *http.Request, status int, code string) {
	httpwrap.WriteError(w, r, domain.NewAPIError(status, code, "test error", false))
}

type fakeAuth struct {
	mu   sync.Mutex
	used map[string]int64
}

func newFakeAuth() *fakeAuth {
	return &fakeAuth{used: map[string]int64{}}
}

func (a *fakeAuth) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := strings.TrimSpace(r.Header.Get("X-Test-User"))
		if userID == "" {
			httpwrapWriteError(w, r, http.StatusUnauthorized, domain.CodeSessionExpired)
			return
		}
		p := &domain.Principal{UserID: userID, Email: userID + "@example.test", Name: userID, Role: domain.RoleUser, GroupID: "grp-user"}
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
	a.mu.Lock()
	defer a.mu.Unlock()
	a.used[userID] += deltaBytes
	if a.used[userID] < 0 {
		a.used[userID] = 0
	}
	return nil
}

func (a *fakeAuth) addUsed(userID string, bytes int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.used[userID] += bytes
}

func (a *fakeAuth) usedBytes(userID string) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used[userID]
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
	return "du", nil
}

func (d *diskStorage) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
	return "", "", 0, fmt.Errorf("not used")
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

func (d *diskStorage) DeleteObject(ctx context.Context, storageKey string) error {
	err := os.Remove(d.path(storageKey))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (d *diskStorage) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "", nil
}

func (d *diskStorage) Probe(ctx context.Context) (int64, error) { return 1, nil }

type fakeRegistry struct {
	driver domain.StorageDriver
}

func (r *fakeRegistry) DriverForPolicy(ctx context.Context, policyID string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	return r.driver, &domain.StoragePolicyInfo{ID: policyID, Label: "本地存储 NVMe SSD", MaxFileSizeBytes: strconv.FormatInt(1<<30, 10), Enabled: true}, nil
}

func (r *fakeRegistry) ListPolicies(ctx context.Context) ([]domain.StoragePolicyInfo, *domain.APIError) {
	return nil, nil
}

func (r *fakeRegistry) ProbePolicy(ctx context.Context, policyID string) (*domain.ProbeResult, *domain.APIError) {
	return &domain.ProbeResult{PolicyID: policyID, Healthy: true}, nil
}

type jobCall struct {
	UserID  string
	Kind    string
	Payload map[string]any
}

type fakeJobs struct {
	mu   sync.Mutex
	jobs []jobCall
}

func (j *fakeJobs) Enqueue(ctx context.Context, userID, kind string, payload map[string]any, requestID string) (string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.jobs = append(j.jobs, jobCall{UserID: userID, Kind: kind, Payload: payload})
	return "job-1", nil
}

func (j *fakeJobs) list() []jobCall {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]jobCall, len(j.jobs))
	copy(out, j.jobs)
	return out
}

type trashHarness struct {
	t       testing.TB
	db      *db.DB
	cfg     *config.Config
	handler http.Handler
	auth    *fakeAuth
	driver  *diskStorage
	jobs    *fakeJobs
	service *Service
}

func newTrashHarness(t testing.TB, withJobs bool) *trashHarness {
	t.Helper()
	tempDir := t.TempDir()
	database, err := db.Open(filepath.Join(tempDir, "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	ctx := context.Background()
	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cfg := &config.Config{
		BaseURL:            "http://localhost:5183",
		DataDir:            tempDir,
		SessionSecret:      []byte("test-session"),
		AdminEmail:         "admin@meowpan.local",
		AdminPassword:      "MeowPan#2026!",
		TrashRetentionDays: 30,
		MaxUploadBytes:     1 << 30,
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	insertTestUser(t, database, "usr-a", "a@example.test", "Alice")
	insertTestUser(t, database, "usr-b", "b@example.test", "Bob")
	auth := newFakeAuth()
	driver := newDiskStorage(filepath.Join(tempDir, "objects"))
	reg := &fakeRegistry{driver: driver}
	var jobsIf domain.JobEnqueuer
	var jobs *fakeJobs
	if withJobs {
		jobs = &fakeJobs{}
		jobsIf = jobs
	}
	svc := NewService(database, cfg, auth, reg, jobsIf)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	return &trashHarness{t: t, db: database, cfg: cfg, handler: mux, auth: auth, driver: driver, jobs: jobs, service: svc}
}

func insertTestUser(t testing.TB, database *db.DB, id, email, name string) {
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

func (h *trashHarness) insertFolder(id, owner, parent, name string, deleted bool, origParent string) {
	h.t.Helper()
	now := domain.NowUTC()
	var del, purge any
	if deleted {
		del = now
		purge = time.Now().UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339Nano)
	}
	_, err := h.db.Exec(context.Background(), `
		INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
			version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
			starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 'folder', 'folder', '', 1, NULL, 'pol-local', 0, '', ?, '', '[]', '{}', 0, 0, '', '', ?, ?, ?, ?, ?)
	`, id, owner, owner, parent, name, name, "etag-"+id, origParent, del, purge, now, now)
	if err != nil {
		h.t.Fatalf("insert folder: %v", err)
	}
}

func (h *trashHarness) insertFile(id, owner, parent, name, content string, deleted bool, origParent string) (string, string) {
	h.t.Helper()
	ctx := context.Background()
	key := "t/" + owner + "/" + id
	meta, err := h.driver.PutObject(ctx, key, "text/plain", strings.NewReader(content), int64(len(content)))
	if err != nil {
		h.t.Fatalf("put object: %v", err)
	}
	now := domain.NowUTC()
	objID := "obj-" + id
	_, err = h.db.Exec(ctx, `
		INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
		VALUES (?, 'pol-local', ?, ?, ?, ?, 'text/plain', 1, ?)
	`, objID, meta.StorageKey, meta.SizeBytes, meta.SHA256, meta.ETag, now)
	if err != nil {
		h.t.Fatalf("insert object: %v", err)
	}
	var del, purge any
	if deleted {
		del = now
		purge = time.Now().UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339Nano)
	}
	_, err = h.db.Exec(ctx, `
		INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
			version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
			starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 'file', 'doc', '', 1, ?, 'pol-local', ?, ?, ?, 'text/plain', '[]', '{}', 0, 0, '', '', ?, ?, ?, ?, ?)
	`, id, owner, owner, parent, name, name, objID, meta.SizeBytes, meta.SHA256, meta.ETag, origParent, del, purge, now, now)
	if err != nil {
		h.t.Fatalf("insert file node: %v", err)
	}
	h.auth.addUsed(owner, meta.SizeBytes)
	return objID, meta.StorageKey
}

type testResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

func (h *trashHarness) do(method, path, user, body string) testResponse {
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

func TestListTrashMixedRoots(t *testing.T) {
	h := newTrashHarness(t, false)
	ctx := t.Context()
	h.insertFolder("parent", "usr-a", "root", "Parent", true, "root")
	h.insertFolder("legacy", "usr-a", "parent", "Legacy", true, "parent")
	h.insertFile("doc", "usr-a", "legacy", "doc.txt", "abc", true, "legacy")
	h.insertFolder("nested", "usr-a", "legacy", "Nested", true, "legacy")
	h.insertFile("earlier", "usr-a", "nested", "earlier.txt", "xy", true, "nested")
	h.insertFolder("active", "usr-a", "root", "Active", false, "")
	h.insertFile("old", "usr-a", "active", "old.txt", "z", true, "active")
	h.insertFolder("other", "usr-b", "root", "Other", true, "root")

	// A legacy branch can contain an independently deleted root and its own legacy descendants.
	if _, err := h.db.Exec(ctx, `UPDATE nodes SET
		deleted_root_id = CASE WHEN id IN ('parent', 'doc') THEN 'parent' WHEN id = 'nested' THEN id ELSE '' END,
		deleted_at = CASE WHEN id = 'old' THEN '2026-01-02T00:00:00Z' ELSE '2026-01-01T00:00:00Z' END
		WHERE owner_id = 'usr-a' AND deleted_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	now := domain.NowUTC()
	if _, err := h.db.Exec(ctx, `INSERT INTO node_versions
		(id, node_id, version_no, size_bytes, author_id, created_at) VALUES
		('v1', 'doc', 1, 4294967296, 'usr-a', ?), ('v2', 'doc', 2, 5, 'usr-a', ?),
		('v3', 'doc', 3, 3, 'usr-a', ?)`, now, now, now); err != nil {
		t.Fatal(err)
	}

	resp := h.do(http.MethodGet, "/api/v1/trash", "usr-a", "")
	var result struct {
		Data []TrashItemDTO
		Page domain.PageMeta
	}
	if err := json.Unmarshal(resp.Body, &result); err != nil || resp.Status != http.StatusOK {
		t.Fatalf("list status=%d err=%v body=%s", resp.Status, err, resp.Body)
	}
	want := []struct {
		id    string
		count int
		bytes string
	}{
		{"old", 1, "1"},
		{"parent", 3, "4294967304"},
		{"nested", 2, "2"},
	}
	count, err := h.service.CountRoots(ctx, "usr-a")
	if err != nil || count != len(want) || len(result.Data) != count || result.Page.Total == nil || *result.Page.Total != int64(count) {
		t.Fatalf("roots=%d items=%d page=%+v err=%v", count, len(result.Data), result.Page, err)
	}
	for i, w := range want {
		got := result.Data[i]
		if got.ID != w.id || got.SubtreeCount != w.count || got.SubtreeBytes != w.bytes {
			t.Fatalf("item %d: got %s (%d, %s bytes), want %+v", i, got.ID, got.SubtreeCount, got.SubtreeBytes, w)
		}
	}

	// Keep the independent root separate at the page boundary, even when
	// its deletion time matches its ancestor's and the requested page is gone.
	for _, tc := range []struct {
		query string
		page  int
		items []TrashItemDTO
	}{
		{"limit=2", 1, result.Data[:2]},
		{"limit=2&page=99", 2, result.Data[2:]},
	} {
		got := h.listPage(t, "usr-a", tc.query)
		if got.Page != tc.page || got.Limit != 2 || got.TotalPages != 2 || got.Total != 3 ||
			got.AllTotal != 3 || got.TotalBytes != "4294967307" || got.RetentionDays != 30 ||
			!reflect.DeepEqual(got.Items, tc.items) {
			t.Fatalf("%s: %+v", tc.query, got)
		}
	}
}

func TestTrashListRestoreMissingParentAndSharesStayRevoked(t *testing.T) {
	h := newTrashHarness(t, true)
	// Trashed subtree: folder "Project" at root -> child "Sub" -> file "doc.txt" (7 bytes).
	h.insertFolder("dir-proj", "usr-a", "root", "Project", true, "root")
	h.insertFolder("dir-sub", "usr-a", "dir-proj", "Sub", true, "dir-proj")
	objID, _ := h.insertFile("file-doc", "usr-a", "dir-sub", "doc.txt", "content", true, "dir-sub")
	// Active sibling where shares were revoked when soft-deleted (simulate users delete).
	h.insertFolder("dir-other", "usr-a", "root", "Other", false, "")
	h.insertFile("file-other", "usr-a", "dir-other", "sibling.txt", "sib", false, "")
	// Simulate an active share that was revoked by soft-delete.
	now := domain.NowUTC()
	_, err := h.db.Exec(context.Background(), `
		INSERT INTO shares (id, owner_id, node_id, token_hash, token_prefix, password_hash, has_password,
			allow_preview, allow_download, expires_at, revoked_at, views, downloads, auth_version, created_at, updated_at)
		VALUES ('shr-doc', 'usr-a', 'file-doc', 'th', 'tp', '', 0, 1, 1, NULL, ?, 0, 0, 1, ?, ?)
	`, now, now, now)
	if err != nil {
		t.Fatalf("insert share: %v", err)
	}

	// Trash list only top-level trashed item with subtree stats.
	resp := h.do(http.MethodGet, "/api/v1/trash", "usr-a", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("trash list status=%d body=%s", resp.Status, string(resp.Body))
	}
	items := decodeData[[]TrashItemDTO](t, resp)
	if len(items) != 1 || items[0].ID != "dir-proj" {
		t.Fatalf("expected only top-level trashed folder, got %+v", items)
	}
	if items[0].SubtreeCount != 3 || items[0].SubtreeBytes != "7" || items[0].RetentionDays != 30 || items[0].OriginalParentID != "root" || items[0].PurgeAt == nil {
		t.Fatalf("unexpected trash item stats: %+v", items[0])
	}
	// User B sees empty trash and cannot restore/purge A's item.
	resp = h.do(http.MethodGet, "/api/v1/trash", "usr-b", "")
	itemsB := decodeData[[]TrashItemDTO](t, resp)
	if itemsB == nil || len(itemsB) != 0 {
		t.Fatalf("user B saw A's trash: %+v", itemsB)
	}
	if count, err := h.service.CountRoots(t.Context(), "usr-b"); err != nil || count != 0 {
		t.Fatalf("empty trash count=%d err=%v", count, err)
	}
	resp = h.do(http.MethodPost, "/api/v1/trash/dir-proj/restore", "usr-b", "")
	if resp.Status != http.StatusNotFound {
		t.Fatalf("user B restore expected 404, got %d", resp.Status)
	}
	resp = h.do(http.MethodDelete, "/api/v1/trash/dir-proj", "usr-b", "")
	if resp.Status != http.StatusNotFound {
		t.Fatalf("user B purge expected 404, got %d", resp.Status)
	}

	// Name conflict in root blocks restore; auto_rename suffixes " (恢复)".
	h.insertFile("file-conflict", "usr-a", "root", "Project", "x", false, "")
	resp = h.do(http.MethodPost, "/api/v1/trash/dir-proj/restore", "usr-a", "")
	if resp.Status != http.StatusConflict || decodeError(t, resp).Code != domain.CodeNameConflict {
		t.Fatalf("expected restore name conflict 409, got %d body=%s", resp.Status, string(resp.Body))
	}
	resp = h.do(http.MethodPost, "/api/v1/trash/dir-proj/restore", "usr-a", `{"auto_rename":true}`)
	if resp.Status != http.StatusOK {
		t.Fatalf("restore auto_rename status=%d body=%s", resp.Status, string(resp.Body))
	}
	restored := decodeData[domain.NodeDTO](t, resp)
	if restored.ID != "dir-proj" || restored.ParentID != "root" || restored.DisplayName != "Project (恢复)" {
		t.Fatalf("unexpected restored root: %+v", restored)
	}
	// Entire subtree restored (deleted_at/purge_at NULL).
	var stillDeleted int
	if err := h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM nodes WHERE id IN ('dir-proj','dir-sub','file-doc') AND (deleted_at IS NOT NULL OR purge_at IS NOT NULL)`).Scan(&stillDeleted); err != nil {
		t.Fatalf("check restored subtree: %v", err)
	}
	if stillDeleted != 0 {
		t.Fatalf("expected whole subtree restored, still deleted=%d", stillDeleted)
	}
	// Previously revoked share MUST stay revoked after restore.
	var revokedAt *string
	if err := h.db.QueryRow(context.Background(), `SELECT revoked_at FROM shares WHERE id = 'shr-doc'`).Scan(&revokedAt); err != nil {
		t.Fatalf("query share: %v", err)
	}
	if revokedAt == nil {
		t.Fatalf("restore must NOT reopen old share")
	}

	// Missing parent handling: original parent deleted/missing.
	h.insertFile("file-orphan", "usr-a", "missing-parent", "orphan.txt", "o", true, "missing-parent")
	resp = h.do(http.MethodPost, "/api/v1/trash/file-orphan/restore", "usr-a", "")
	if resp.Status != http.StatusConflict {
		t.Fatalf("missing parent expected 409, got %d body=%s", resp.Status, string(resp.Body))
	}
	ae := decodeError(t, resp)
	if ae.Code != domain.CodeResourceNotFound || ae.Params["missing_parent"] != true {
		t.Fatalf("expected RESOURCE_NOT_FOUND missing_parent param, got %+v", ae)
	}
	// fallback_root: true restores to root.
	resp = h.do(http.MethodPost, "/api/v1/trash/file-orphan/restore", "usr-a", `{"fallback_root":true}`)
	if resp.Status != http.StatusOK {
		t.Fatalf("fallback root restore status=%d body=%s", resp.Status, string(resp.Body))
	}
	orphan := decodeData[domain.NodeDTO](t, resp)
	if orphan.ParentID != "root" {
		t.Fatalf("expected fallback root, got parent=%s", orphan.ParentID)
	}
	// Explicit target_parent_id.
	h.insertFile("file-explicit", "usr-a", "missing-parent2", "explicit.txt", "e", true, "missing-parent2")
	resp = h.do(http.MethodPost, "/api/v1/trash/file-explicit/restore", "usr-a", `{"target_parent_id":"dir-other"}`)
	if resp.Status != http.StatusOK {
		t.Fatalf("explicit restore status=%d body=%s", resp.Status, string(resp.Body))
	}
	explicit := decodeData[domain.NodeDTO](t, resp)
	if explicit.ParentID != "dir-other" {
		t.Fatalf("expected parent dir-other, got %s", explicit.ParentID)
	}
	_ = objID
}

func TestTrashPermanentPurgeReleasesQuotaAndCleanup(t *testing.T) {
	h := newTrashHarness(t, true)
	// Top-level trashed file 11 bytes with object.
	objID, storageKey := h.insertFile("file-purge", "usr-a", "root", "purge.txt", "hello world", true, "root")
	// Active file retained to prove isolation.
	h.insertFile("file-active", "usr-a", "root", "active.txt", "keep", false, "")
	result := h.driver.path(storageKey)
	if _, err := os.Stat(result); err != nil {
		t.Fatalf("blob should exist before purge: %v", err)
	}
	usedBefore := h.auth.usedBytes("usr-a")

	resp := h.do(http.MethodDelete, "/api/v1/trash/file-purge", "usr-a", "")
	if resp.Status != http.StatusNoContent {
		t.Fatalf("purge status=%d body=%s", resp.Status, string(resp.Body))
	}
	if h.auth.usedBytes("usr-a") != usedBefore-11 {
		t.Fatalf("expected quota released 11: %d -> %d", usedBefore, h.auth.usedBytes("usr-a"))
	}
	var objCount int
	if err := h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM objects WHERE id = ?`, objID).Scan(&objCount); err != nil {
		t.Fatalf("count objects: %v", err)
	}
	if objCount != 1 {
		t.Fatalf("expected object tombstone retained for purge_objects worker, got %d", objCount)
	}
	var objRef int
	var objPurgeAfter *string
	if err := h.db.QueryRow(context.Background(), `SELECT ref_count, purge_after FROM objects WHERE id = ?`, objID).Scan(&objRef, &objPurgeAfter); err != nil {
		t.Fatalf("query object tombstone: %v", err)
	}
	if objRef != 0 || objPurgeAfter == nil {
		t.Fatalf("expected zero ref_count and purge_after tombstone, got ref=%d purge_after=%v", objRef, objPurgeAfter)
	}
	var nodeCount int
	if err := h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM nodes WHERE id = 'file-purge'`).Scan(&nodeCount); err != nil {
		t.Fatalf("count nodes: %v", err)
	}
	if nodeCount != 0 {
		t.Fatalf("expected node permanently deleted")
	}
	jobs := h.jobs.list()
	if len(jobs) != 1 || jobs[0].Kind != "purge_objects" || jobs[0].UserID != "usr-a" {
		t.Fatalf("expected purge_objects job, got %+v", jobs)
	}
	var queuedObjIDs []string
	switch raw := jobs[0].Payload["object_ids"].(type) {
	case []string:
		queuedObjIDs = raw
	case []any:
		for _, v := range raw {
			if s, ok := v.(string); ok {
				queuedObjIDs = append(queuedObjIDs, s)
			}
		}
	}
	if len(queuedObjIDs) != 1 || queuedObjIDs[0] != objID {
		t.Fatalf("expected purge_objects object_ids [%s], got %+v", objID, jobs[0].Payload)
	}
	// Active node untouched.
	var activeCount int
	_ = h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM nodes WHERE id = 'file-active' AND deleted_at IS NULL`).Scan(&activeCount)
	if activeCount != 1 {
		t.Fatalf("active node affected by purge")
	}

	// Purge without JobEnqueuer deletes blob directly via storage driver.
	h2 := newTrashHarness(t, false)
	_, key2 := h2.insertFile("file-direct", "usr-b", "root", "direct.txt", "abc", true, "root")
	usedB := h2.auth.usedBytes("usr-b")
	resp = h2.do(http.MethodDelete, "/api/v1/trash/file-direct", "usr-b", "")
	if resp.Status != http.StatusNoContent {
		t.Fatalf("direct purge status=%d body=%s", resp.Status, string(resp.Body))
	}
	if h2.auth.usedBytes("usr-b") != usedB-3 {
		t.Fatalf("expected quota released 3, got %d -> %d", usedB, h2.auth.usedBytes("usr-b"))
	}
	if _, err := os.Stat(h2.driver.path(key2)); !os.IsNotExist(err) {
		t.Fatalf("expected blob deleted when jobs nil, stat err=%v", err)
	}

	// Shared object referenced by active + trashed nodes: purge only decrements ref_count.
	_, key3 := h.insertFile("file-shared-active", "usr-a", "root", "shared.txt", "shared", false, "")
	// Manually create second deleted node referencing the same object with ref_count 2.
	now := domain.NowUTC()
	_, err := h.db.Exec(context.Background(), `UPDATE objects SET ref_count = 2 WHERE id = 'obj-file-shared-active'`)
	if err != nil {
		t.Fatalf("update refcount: %v", err)
	}
	_, err = h.db.Exec(context.Background(), `
		INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
			version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
			starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
		VALUES ('file-shared-trash', 'usr-a', 'usr-a', 'root', 'shared-dup.txt', 'shared-dup.txt', 'file', 'doc', '', 1,
			'obj-file-shared-active', 'pol-local', 6, '', '', 'text/plain', '[]', '{}', 0, 0, '', '', 'root', ?, ?, ?, ?)
	`, now, now, now, now)
	if err != nil {
		t.Fatalf("insert shared trashed node: %v", err)
	}
	resp = h.do(http.MethodDelete, "/api/v1/trash/file-shared-trash", "usr-a", "")
	if resp.Status != http.StatusNoContent {
		t.Fatalf("shared purge status=%d", resp.Status)
	}
	var refCount int
	if err := h.db.QueryRow(context.Background(), `SELECT ref_count FROM objects WHERE id = 'obj-file-shared-active'`).Scan(&refCount); err != nil {
		t.Fatalf("shared object should remain: %v", err)
	}
	if refCount != 1 {
		t.Fatalf("expected ref_count 1, got %d", refCount)
	}
	if _, err := os.Stat(h.driver.path(key3)); err != nil {
		t.Fatalf("shared blob must remain: %v", err)
	}
}

func TestEmptyTrashSafelyReleasesQuota(t *testing.T) {
	h := newTrashHarness(t, true)
	h.insertFolder("a-dir", "usr-a", "root", "TrashDir", true, "root")
	_, _ = h.insertFile("a-file1", "usr-a", "a-dir", "one.txt", "12345", true, "a-dir")
	_, _ = h.insertFile("a-file2", "usr-a", "root", "two.txt", "abcd", true, "root")
	h.insertFile("a-active", "usr-a", "root", "alive.txt", "keep", false, "")
	// User B trashed file untouched.
	_, _ = h.insertFile("b-trash", "usr-b", "root", "b.txt", "zz", true, "root")
	usedA := h.auth.usedBytes("usr-a")
	usedB := h.auth.usedBytes("usr-b")

	resp := h.do(http.MethodDelete, "/api/v1/trash", "usr-a", "")
	if resp.Status != http.StatusNoContent {
		t.Fatalf("empty trash status=%d body=%s", resp.Status, string(resp.Body))
	}
	if h.auth.usedBytes("usr-a") != usedA-(5+4) {
		t.Fatalf("expected released 9 bytes, got %d -> %d", usedA, h.auth.usedBytes("usr-a"))
	}
	var remainingA int
	_ = h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM nodes WHERE owner_id = 'usr-a' AND deleted_at IS NOT NULL`).Scan(&remainingA)
	if remainingA != 0 {
		t.Fatalf("expected A trash empty, remaining=%d", remainingA)
	}
	var activeA int
	_ = h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM nodes WHERE id = 'a-active' AND deleted_at IS NULL`).Scan(&activeA)
	if activeA != 1 {
		t.Fatalf("active node must survive empty trash")
	}
	var bTrash int
	_ = h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM nodes WHERE id = 'b-trash' AND deleted_at IS NOT NULL`).Scan(&bTrash)
	if bTrash != 1 {
		t.Fatalf("user B trash must survive A's empty trash")
	}
	if h.auth.usedBytes("usr-b") != usedB {
		t.Fatalf("user B quota must not change")
	}
	if len(h.jobs.list()) != 1 {
		t.Fatalf("expected one purge_objects job, got %d", len(h.jobs.list()))
	}
}
