package files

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

// ---- fake AuthService ----

type reservation struct {
	userID string
	bytes  int64
	status string // reserved | committed | released
}

type fakeAuth struct {
	mu           sync.Mutex
	limit        int64
	used         map[string]int64
	reservations map[string]*reservation
	commitCalls  map[string]int
}

func newFakeAuth() *fakeAuth {
	return &fakeAuth{
		limit:        1 << 40,
		used:         map[string]int64{},
		reservations: map[string]*reservation{},
		commitCalls:  map[string]int{},
	}
}

func (a *fakeAuth) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := strings.TrimSpace(r.Header.Get("X-Test-User"))
		if userID == "" {
			httpwrapWriteError(w, r, http.StatusUnauthorized, domain.CodeSessionExpired)
			return
		}
		role := r.Header.Get("X-Test-Role")
		if role == "" {
			role = domain.RoleUser
		}
		p := &domain.Principal{UserID: userID, Email: userID + "@example.test", Name: userID, Role: role, GroupID: "grp-user"}
		next.ServeHTTP(w, r.WithContext(domain.ContextWithPrincipal(r.Context(), p)))
	})
}

func (a *fakeAuth) OptionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if userID := strings.TrimSpace(r.Header.Get("X-Test-User")); userID != "" {
			p := &domain.Principal{UserID: userID, Email: userID + "@example.test", Name: userID, Role: domain.RoleUser, GroupID: "grp-user"}
			r = r.WithContext(domain.ContextWithPrincipal(r.Context(), p))
		}
		next.ServeHTTP(w, r)
	})
}

func (a *fakeAuth) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := domain.PrincipalFromContext(r.Context())
			if p == nil {
				httpwrapWriteError(w, r, http.StatusUnauthorized, domain.CodeSessionExpired)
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
				httpwrapWriteError(w, r, http.StatusForbidden, domain.CodePermissionDenied)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (a *fakeAuth) RequireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Test-CSRF") != "ok" {
				httpwrapWriteError(w, r, http.StatusForbidden, domain.CodePermissionDenied)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *fakeAuth) VerifyRecentAuth(p *domain.Principal, maxAge time.Duration) bool { return true }

func (a *fakeAuth) CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error) {
	return "sess-test", "csrf-test", nil
}

func (a *fakeAuth) GetUserByID(ctx context.Context, userID string) (*domain.User, *domain.APIError) {
	return &domain.User{ID: userID}, nil
}

func (a *fakeAuth) totalReservedLocked() int64 {
	var total int64
	for _, res := range a.reservations {
		if res.status == "reserved" {
			total += res.bytes
		}
	}
	return total
}

func quotaExceeded() *domain.APIError {
	return domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, "存储空间不足", false)
}

func (a *fakeAuth) ReserveQuota(ctx context.Context, userID, operationID string, bytes int64) *domain.APIError {
	a.mu.Lock()
	defer a.mu.Unlock()
	if existing, ok := a.reservations[operationID]; ok {
		if existing.status == "released" {
			// allow re-reserve after release
		} else {
			return nil
		}
	}
	if a.used[userID]+a.totalReservedLocked()+bytes > a.limit {
		return quotaExceeded()
	}
	a.reservations[operationID] = &reservation{userID: userID, bytes: bytes, status: "reserved"}
	return nil
}

func (a *fakeAuth) CommitQuota(ctx context.Context, userID, operationID string, actualBytes int64) *domain.APIError {
	a.mu.Lock()
	defer a.mu.Unlock()
	res, ok := a.reservations[operationID]
	if !ok {
		a.reservations[operationID] = &reservation{userID: userID, bytes: actualBytes, status: "committed"}
		a.used[userID] += actualBytes
		a.commitCalls[operationID]++
		return nil
	}
	if res.status == "committed" {
		return nil
	}
	res.status = "committed"
	res.bytes = actualBytes
	a.used[userID] += actualBytes
	a.commitCalls[operationID]++
	return nil
}

func (a *fakeAuth) ReleaseQuota(ctx context.Context, userID, operationID string) *domain.APIError {
	a.mu.Lock()
	defer a.mu.Unlock()
	if res, ok := a.reservations[operationID]; ok && res.status == "reserved" {
		res.status = "released"
	}
	return nil
}

func (a *fakeAuth) AdjustUsedQuota(ctx context.Context, userID string, deltaBytes int64) *domain.APIError {
	a.mu.Lock()
	defer a.mu.Unlock()
	if deltaBytes > 0 && a.used[userID]+a.totalReservedLocked()+deltaBytes > a.limit {
		return quotaExceeded()
	}
	a.used[userID] += deltaBytes
	if a.used[userID] < 0 {
		a.used[userID] = 0
	}
	return nil
}

func (a *fakeAuth) setLimit(limit int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.limit = limit
}

func (a *fakeAuth) usedBytes(userID string) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used[userID]
}

func (a *fakeAuth) reservedBytes() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.totalReservedLocked()
}

func (a *fakeAuth) commitCount(opID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.commitCalls[opID]
}

// ---- disk storage driver + registry ----

type partData struct {
	data []byte
	etag string
	sha  string
}

type multipartUpload struct {
	storageKey string
	mimeType   string
	parts      map[int]partData
}

type diskStorage struct {
	mu    sync.Mutex
	root  string
	multi map[string]*multipartUpload
	seq   int
}

func newDiskStorage(root string) *diskStorage {
	_ = os.MkdirAll(root, 0o755)
	return &diskStorage{root: root, multi: map[string]*multipartUpload{}}
}

func (d *diskStorage) Kind() string { return "local" }

func (d *diskStorage) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{Multipart: true, Range: true, Copy: true, StreamRead: true, Delete: true, Probe: true}
}

func (d *diskStorage) path(key string) string {
	return filepath.Join(d.root, filepath.FromSlash(key))
}

func (d *diskStorage) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seq++
	id := fmt.Sprintf("du-%d-%s", d.seq, uuid.NewString())
	d.multi[id] = &multipartUpload{storageKey: storageKey, mimeType: mimeType, parts: map[int]partData{}}
	return id, nil
}

func (d *diskStorage) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", "", 0, err
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	d.mu.Lock()
	defer d.mu.Unlock()
	up, ok := d.multi[driverUploadID]
	if !ok {
		return "", "", 0, fmt.Errorf("unknown multipart upload")
	}
	up.parts[partNo] = partData{data: data, etag: sha, sha: sha}
	return sha, sha, int64(len(data)), nil
}

func (d *diskStorage) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	up, ok := d.multi[driverUploadID]
	if !ok {
		return nil, fmt.Errorf("unknown multipart upload")
	}
	var buf bytes.Buffer
	for _, p := range parts {
		pd, ok := up.parts[p.PartNo]
		if !ok {
			return nil, fmt.Errorf("missing part %d", p.PartNo)
		}
		buf.Write(pd.data)
	}
	data := buf.Bytes()
	full := d.path(storageKey)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return nil, err
	}
	delete(d.multi, driverUploadID)
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	return &domain.ObjectMeta{StorageKey: storageKey, SizeBytes: int64(len(data)), ETag: sha, SHA256: sha}, nil
}

func (d *diskStorage) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.multi, driverUploadID)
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
	data, err := os.ReadFile(d.path(srcKey))
	if err != nil {
		return nil, err
	}
	full := d.path(dstKey)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	return &domain.ObjectMeta{StorageKey: dstKey, SizeBytes: int64(len(data)), ETag: sha, SHA256: sha}, nil
}

func (d *diskStorage) DeleteObject(ctx context.Context, storageKey string) error {
	err := os.Remove(d.path(storageKey))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (d *diskStorage) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "https://example.test/" + storageKey, nil
}

func (d *diskStorage) Probe(ctx context.Context) (int64, error) { return 1, nil }

type fakeRegistry struct {
	driver  domain.StorageDriver
	maxFile int64
}

func (r *fakeRegistry) DriverForPolicy(ctx context.Context, policyID string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	info := &domain.StoragePolicyInfo{
		ID:               policyID,
		Name:             "本地 SSD",
		Label:            "本地存储 NVMe SSD",
		Driver:           "local",
		MaxFileSizeBytes: strconv.FormatInt(r.maxFile, 10),
		IsDefault:        true,
		Enabled:          true,
	}
	return r.driver, info, nil
}

func (r *fakeRegistry) ListPolicies(ctx context.Context) ([]domain.StoragePolicyInfo, *domain.APIError) {
	_, info, _ := r.DriverForPolicy(ctx, "pol-local")
	return []domain.StoragePolicyInfo{*info}, nil
}

func (r *fakeRegistry) ProbePolicy(ctx context.Context, policyID string) (*domain.ProbeResult, *domain.APIError) {
	return &domain.ProbeResult{PolicyID: policyID, Healthy: true}, nil
}

// ---- fake job enqueuer ----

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
	return "job-test", nil
}

// ---- test harness ----

type filesHarness struct {
	t       *testing.T
	db      *db.DB
	cfg     *config.Config
	handler http.Handler
	auth    *fakeAuth
	driver  *diskStorage
	reg     *fakeRegistry
	jobs    *fakeJobs
	service *Service
	tempDir string
}

func newFilesHarness(t *testing.T) *filesHarness {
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
	tempDir := t.TempDir()
	cfg := &config.Config{
		BaseURL:            "http://localhost:5183",
		AllowedOrigins:     []string{"http://localhost:5183"},
		DataDir:            tempDir,
		CursorSecret:       []byte("test-cursor-secret"),
		SessionSecret:      []byte("test-session-secret"),
		UploadSessionTTL:   24 * time.Hour,
		DefaultChunkBytes:  1024,
		MaxUploadBytes:     1 << 30,
		TrashRetentionDays: 30,
		AdminEmail:         "admin@meowpan.local",
		AdminPassword:      "MeowPan#2026!",
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	insertTestUser(t, database, "usr-a", "a@example.test", "User A")
	insertTestUser(t, database, "usr-b", "b@example.test", "User B")
	auth := newFakeAuth()
	driver := newDiskStorage(filepath.Join(tempDir, "objects"))
	reg := &fakeRegistry{driver: driver, maxFile: 1 << 30}
	jobs := &fakeJobs{}
	svc := NewService(database, cfg, auth, reg, jobs)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)
	return &filesHarness{
		t: t, db: database, cfg: cfg, handler: mux, auth: auth, driver: driver, reg: reg, jobs: jobs,
		service: svc, tempDir: tempDir,
	}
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

type testResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

func (h *filesHarness) do(method, path, user, body string, headers ...map[string]string) testResponse {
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
		req.RemoteAddr = "192.0.2.10:12345"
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
		t.Fatalf("decode data failed: %v body=%s", err, string(resp.Body))
	}
	return env.Data
}

func decodeError(t *testing.T, resp testResponse) domain.APIError {
	t.Helper()
	var env struct {
		Error domain.APIError `json:"error"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		t.Fatalf("decode error failed: %v body=%s", err, string(resp.Body))
	}
	return env.Error
}

func decodeListNodes(t *testing.T, resp testResponse) ([]domain.NodeDTO, domain.PageMeta) {
	t.Helper()
	var env struct {
		Data []domain.NodeDTO `json:"data"`
		Page domain.PageMeta  `json:"page"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		t.Fatalf("decode list failed: %v body=%s", err, string(resp.Body))
	}
	return env.Data, env.Page
}

func (h *filesHarness) createFolder(user, parent, name string) domain.NodeDTO {
	h.t.Helper()
	payload, _ := json.Marshal(map[string]any{"parent_id": parent, "name": name})
	resp := h.do(http.MethodPost, "/api/v1/folders", user, string(payload))
	if resp.Status != http.StatusCreated {
		h.t.Fatalf("create folder status=%d body=%s", resp.Status, string(resp.Body))
	}
	return decodeData[domain.NodeDTO](h.t, resp)
}

func (h *filesHarness) createMarkdown(user, parent, name, content string) domain.NodeDTO {
	h.t.Helper()
	payload, _ := json.Marshal(map[string]any{"parent_id": parent, "name": name, "content": content})
	resp := h.do(http.MethodPost, "/api/v1/files/markdown", user, string(payload))
	if resp.Status != http.StatusCreated {
		h.t.Fatalf("create markdown status=%d body=%s", resp.Status, string(resp.Body))
	}
	return decodeData[domain.NodeDTO](h.t, resp)
}

// ---- tests ----

func TestFoldersNFCIdempotencyAndDetail(t *testing.T) {
	h := newFilesHarness(t)

	folder := h.createFolder("usr-a", "root", "Cafe\u0301")
	if folder.ID == "" || folder.Kind != "folder" || folder.FileType != "folder" {
		t.Fatalf("unexpected folder: %+v", folder)
	}
	// Canonically equivalent NFC name must conflict.
	resp := h.do(http.MethodPost, "/api/v1/folders", "usr-a", `{"parent_id":"root","name":"Caf\u00e9"}`)
	if resp.Status != http.StatusConflict {
		t.Fatalf("expected 409 NFC conflict, got %d body=%s", resp.Status, string(resp.Body))
	}
	if e := decodeError(t, resp); e.Code != domain.CodeNameConflict {
		t.Fatalf("expected NAME_CONFLICT, got %+v", e)
	}

	// Idempotency-Key dedup + conflict on different body.
	body := `{"parent_id":"root","name":"Idem"}`
	hdr := map[string]string{"Idempotency-Key": "key-1"}
	r1 := h.do(http.MethodPost, "/api/v1/folders", "usr-a", body, hdr)
	if r1.Status != http.StatusCreated {
		t.Fatalf("idem first status=%d body=%s", r1.Status, string(r1.Body))
	}
	r2 := h.do(http.MethodPost, "/api/v1/folders", "usr-a", body, hdr)
	if r2.Status != http.StatusCreated || string(r1.Body) != string(r2.Body) {
		t.Fatalf("idempotent replay mismatch: %d %s vs %s", r2.Status, string(r1.Body), string(r2.Body))
	}
	r3 := h.do(http.MethodPost, "/api/v1/folders", "usr-a", `{"parent_id":"root","name":"Other"}`, hdr)
	if r3.Status != http.StatusConflict {
		t.Fatalf("expected idempotency clash 409, got %d", r3.Status)
	}

	// Markdown creation appends .md and populates metadata.
	md := h.createMarkdown("usr-a", folder.ID, "note", "# Hello")
	if md.DisplayName != "note.md" || md.FileType != "doc" {
		t.Fatalf("unexpected markdown node: %+v", md)
	}
	if md.SizeBytes != "7" || md.SHA256 == "" || md.ETag == "" || md.MimeType == "" {
		t.Fatalf("markdown metadata incomplete: %+v", md)
	}

	// Detail includes versions and activities.
	resp = h.do(http.MethodGet, "/api/v1/files/"+md.ID, "usr-a", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("detail status=%d body=%s", resp.Status, string(resp.Body))
	}
	var detail struct {
		Node       domain.NodeDTO         `json:"node"`
		Versions   []map[string]any       `json:"versions"`
		Activities []domain.AuditEventDTO `json:"activities"`
	}
	// WriteJSON envelope wraps under data.
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(resp.Body, &env)
	if err := json.Unmarshal(env.Data, &detail); err != nil {
		t.Fatalf("decode detail data: %v", err)
	}
	if detail.Node.ID != md.ID || len(detail.Versions) != 1 || len(detail.Activities) == 0 {
		t.Fatalf("unexpected detail: %+v", detail)
	}
}

func TestFilesListPaginationAndFilters(t *testing.T) {
	h := newFilesHarness(t)
	folder := h.createFolder("usr-a", "root", "Docs")
	a := h.createMarkdown("usr-a", folder.ID, "alpha", "aaa")
	b := h.createMarkdown("usr-a", folder.ID, "beta", "bbbb")
	c := h.createMarkdown("usr-a", folder.ID, "gamma", "ccccc")
	_ = a

	resp := h.do(http.MethodGet, "/api/v1/files?parent_id="+folder.ID+"&limit=2&sort_by=name&sort_dir=asc", "usr-a", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("list status=%d body=%s", resp.Status, string(resp.Body))
	}
	nodes, page := decodeListNodes(t, resp)
	if len(nodes) != 2 || page.Total == nil || *page.Total != 3 || !page.HasMore || page.NextCursor == nil {
		t.Fatalf("unexpected page: nodes=%d page=%+v", len(nodes), page)
	}
	if nodes[0].DisplayName != "alpha.md" || nodes[1].DisplayName != "beta.md" {
		t.Fatalf("unexpected order: %v %v", nodes[0].DisplayName, nodes[1].DisplayName)
	}
	// Second page with cursor.
	resp2 := h.do(http.MethodGet, "/api/v1/files?parent_id="+folder.ID+"&limit=2&sort_by=name&sort_dir=asc&cursor="+*page.NextCursor, "usr-a", "")
	if resp2.Status != http.StatusOK {
		t.Fatalf("page2 status=%d body=%s", resp2.Status, string(resp2.Body))
	}
	nodes2, page2 := decodeListNodes(t, resp2)
	if len(nodes2) != 1 || nodes2[0].DisplayName != "gamma.md" || page2.HasMore {
		t.Fatalf("unexpected page2: %v page=%+v", nodes2, page2)
	}
	// Tampered cursor.
	resp3 := h.do(http.MethodGet, "/api/v1/files?parent_id="+folder.ID+"&limit=2&sort_by=name&sort_dir=asc&cursor=bogus.cursor", "usr-a", "")
	if resp3.Status != http.StatusBadRequest {
		t.Fatalf("tampered cursor status=%d", resp3.Status)
	}
	if e := decodeError(t, resp3); e.Code != domain.CodeCursorExpired {
		t.Fatalf("expected CURSOR_EXPIRED, got %+v", e)
	}
	// Filter change invalidates cursor (scope mismatch).
	resp4 := h.do(http.MethodGet, "/api/v1/files?parent_id="+folder.ID+"&limit=2&sort_by=name&sort_dir=asc&q=gamma&cursor="+*page.NextCursor, "usr-a", "")
	if resp4.Status != http.StatusBadRequest {
		t.Fatalf("scope-change cursor status=%d body=%s", resp4.Status, string(resp4.Body))
	}
	// Query filter search.
	resp5 := h.do(http.MethodGet, "/api/v1/files?parent_id="+folder.ID+"&q=et", "usr-a", "")
	filtered, _ := decodeListNodes(t, resp5)
	if len(filtered) != 1 || filtered[0].ID != b.ID {
		t.Fatalf("expected beta only, got %+v", filtered)
	}
	// type=folder filter at root.
	resp6 := h.do(http.MethodGet, "/api/v1/files?parent_id=root&type=folder", "usr-a", "")
	roots, _ := decodeListNodes(t, resp6)
	if len(roots) != 1 || roots[0].ID != folder.ID {
		t.Fatalf("expected folder root only, got %+v", roots)
	}
	// scope=all returns all active nodes for user A, excludes user B's view.
	resp7 := h.do(http.MethodGet, "/api/v1/files?scope=all", "usr-a", "")
	all, pageAll := decodeListNodes(t, resp7)
	if len(all) != 4 || pageAll.Total == nil || *pageAll.Total != 4 {
		t.Fatalf("expected 4 active nodes, got %d", len(all))
	}
	_ = c
}

func TestPatchIfMatchMoveCycleAndCopyQuota(t *testing.T) {
	h := newFilesHarness(t)
	f1 := h.createFolder("usr-a", "root", "F1")
	f2 := h.createFolder("usr-a", f1.ID, "F2")
	md := h.createMarkdown("usr-a", "root", "doc", "hello world") // 11 bytes? "hello world"=11
	_ = md

	// If-Match mismatch -> 412.
	resp := h.do(http.MethodPatch, "/api/v1/files/"+md.ID, "usr-a", `{"display_name":"x.md"}`, map[string]string{"If-Match": "999"})
	if resp.Status != http.StatusPreconditionFailed {
		t.Fatalf("expected 412, got %d body=%s", resp.Status, string(resp.Body))
	}
	if e := decodeError(t, resp); e.Code != domain.CodeVersionConflict {
		t.Fatalf("expected VERSION_CONFLICT, got %+v", e)
	}
	// If-Match matching version string works and increments version.
	resp = h.do(http.MethodPatch, "/api/v1/files/"+md.ID, "usr-a", `{"display_name":"renamed","tags":["work"],"starred":true,"custom_meta":{"k":"v"},"locked":true}`, map[string]string{"If-Match": "1"})
	if resp.Status != http.StatusOK {
		t.Fatalf("patch status=%d body=%s", resp.Status, string(resp.Body))
	}
	updated := decodeData[domain.NodeDTO](t, resp)
	if updated.DisplayName != "renamed" || updated.Version != 2 || updated.ETag == md.ETag || !updated.Starred || !updated.Locked {
		t.Fatalf("unexpected updated node: %+v", updated)
	}
	if len(updated.Tags) != 1 || updated.Tags[0] != "work" || updated.CustomMeta["k"] != "v" {
		t.Fatalf("unexpected metadata: %+v", updated)
	}
	// Rename conflict under same parent.
	other := h.createMarkdown("usr-a", "root", "other", "x")
	resp = h.do(http.MethodPatch, "/api/v1/files/"+md.ID, "usr-a", `{"display_name":"other.md"}`, map[string]string{"If-Match": strconv.Itoa(updated.Version)})
	if resp.Status != http.StatusConflict {
		t.Fatalf("expected rename conflict 409, got %d", resp.Status)
	}
	// Cycle prevention: move F1 into its child F2 -> 400.
	resp = h.do(http.MethodPatch, "/api/v1/files/"+f1.ID, "usr-a", `{"parent_id":"`+f2.ID+`"}`)
	if resp.Status != http.StatusBadRequest {
		t.Fatalf("expected cycle 400, got %d body=%s", resp.Status, string(resp.Body))
	}
	// Move into self -> 400.
	resp = h.do(http.MethodPatch, "/api/v1/files/"+f1.ID, "usr-a", `{"parent_id":"`+f1.ID+`"}`)
	if resp.Status != http.StatusBadRequest {
		t.Fatalf("expected self-move 400, got %d", resp.Status)
	}
	// Move F2 to root succeeds.
	resp = h.do(http.MethodPatch, "/api/v1/files/"+f2.ID, "usr-a", `{"parent_id":"root"}`)
	if resp.Status != http.StatusOK {
		t.Fatalf("move status=%d body=%s", resp.Status, string(resp.Body))
	}
	// Copy file into same parent auto-suffix, quota enforcement.
	usedBefore := h.auth.usedBytes("usr-a")
	h.auth.setLimit(usedBefore) // no headroom
	resp = h.do(http.MethodPost, "/api/v1/files/"+md.ID+"/copies", "usr-a", "")
	if resp.Status != http.StatusConflict {
		t.Fatalf("expected copy quota 409, got %d body=%s", resp.Status, string(resp.Body))
	}
	if e := decodeError(t, resp); e.Code != domain.CodeQuotaExceeded {
		t.Fatalf("expected QUOTA_EXCEEDED, got %+v", e)
	}
	h.auth.setLimit(1 << 40)
	resp = h.do(http.MethodPost, "/api/v1/files/"+md.ID+"/copies", "usr-a", "")
	if resp.Status != http.StatusCreated {
		t.Fatalf("copy status=%d body=%s", resp.Status, string(resp.Body))
	}
	copied := decodeData[domain.NodeDTO](t, resp)
	if copied.ID == md.ID || !strings.Contains(copied.DisplayName, "(副本)") {
		t.Fatalf("unexpected copy: %+v", copied)
	}
	if copied.SizeBytes != updated.SizeBytes || copied.SHA256 != updated.SHA256 {
		t.Fatalf("copy metadata mismatch: %+v vs %+v", copied, updated)
	}
	if h.auth.usedBytes("usr-a") != usedBefore+11 {
		t.Fatalf("expected quota used +11, got %d before=%d", h.auth.usedBytes("usr-a"), usedBefore)
	}
	// Copy folder subtree.
	resp = h.do(http.MethodPost, "/api/v1/files/"+f1.ID+"/copies", "usr-a", `{"target_parent_id":"root"}`)
	if resp.Status != http.StatusCreated {
		t.Fatalf("folder copy status=%d body=%s", resp.Status, string(resp.Body))
	}
	copiedFolder := decodeData[domain.NodeDTO](t, resp)
	if copiedFolder.Kind != "folder" || copiedFolder.ParentID != "root" {
		t.Fatalf("unexpected folder copy: %+v", copiedFolder)
	}
	_ = other
}

func TestDownloadRangeAndPreviewSanitization(t *testing.T) {
	h := newFilesHarness(t)
	folder := h.createFolder("usr-a", "root", "Box")
	md := h.createMarkdown("usr-a", folder.ID, "doc", "Hello Range!")

	// Range download.
	resp := h.do(http.MethodGet, "/api/v1/files/"+md.ID+"/download", "usr-a", "", map[string]string{"Range": "bytes=0-4"})
	if resp.Status != http.StatusPartialContent {
		t.Fatalf("range status=%d body=%s", resp.Status, string(resp.Body))
	}
	if string(resp.Body) != "Hello" || resp.Header.Get("Content-Range") != "bytes 0-4/12" || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("unexpected range response: body=%q headers=%v", string(resp.Body), resp.Header)
	}
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("missing attachment disposition: %v", resp.Header)
	}
	// Full download.
	resp = h.do(http.MethodGet, "/api/v1/files/"+md.ID+"/download", "usr-a", "")
	if resp.Status != http.StatusOK || string(resp.Body) != "Hello Range!" {
		t.Fatalf("download status=%d body=%q", resp.Status, string(resp.Body))
	}
	// Preview of safe markdown text.
	resp = h.do(http.MethodGet, "/api/v1/files/"+md.ID+"/preview", "usr-a", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("preview status=%d", resp.Status)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("unexpected CSP: %q", csp)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff")
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") {
		t.Fatalf("expected inline disposition, got %q", resp.Header.Get("Content-Disposition"))
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("expected text/plain, got %q", resp.Header.Get("Content-Type"))
	}

	// Upload HTML and SVG and verify preview downgrades them to text/plain.
	htmlUpload := createUploadedFile(t, h, "usr-a", folder.ID, "evil.html", "text/html", "<html><body><script>alert(1)</script></body></html>")
	resp = h.do(http.MethodGet, "/api/v1/files/"+htmlUpload.ID+"/preview", "usr-a", "")
	if resp.Status != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("html preview content-type=%q status=%d", resp.Header.Get("Content-Type"), resp.Status)
	}
	svgUpload := createUploadedFile(t, h, "usr-a", folder.ID, "evil.svg", "image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	resp = h.do(http.MethodGet, "/api/v1/files/"+svgUpload.ID+"/preview", "usr-a", "")
	if resp.Status != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("svg preview content-type=%q status=%d", resp.Header.Get("Content-Type"), resp.Status)
	}
}

func createUploadedFile(t *testing.T, h *filesHarness, user, parent, name, mime, content string) domain.NodeDTO {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"parent_id": parent, "display_name": name, "total_size_bytes": strconv.Itoa(len(content)), "mime_type": mime,
	})
	resp := h.do(http.MethodPost, "/api/v1/uploads", user, string(payload))
	if resp.Status != http.StatusCreated {
		t.Fatalf("create upload status=%d body=%s", resp.Status, string(resp.Body))
	}
	created := decodeData[map[string]any](t, resp)
	uploadID := created["upload_id"].(string)
	if len(content) > 0 {
		resp = h.do(http.MethodPut, "/api/v1/uploads/"+uploadID+"/parts/1", user, content)
		if resp.Status != http.StatusOK {
			t.Fatalf("put part status=%d body=%s", resp.Status, string(resp.Body))
		}
	}
	resp = h.do(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", user, "")
	if resp.Status != http.StatusCreated {
		t.Fatalf("complete status=%d body=%s", resp.Status, string(resp.Body))
	}
	return decodeData[domain.NodeDTO](t, resp)
}

func TestUploadsLifecycleAndIdempotency(t *testing.T) {
	h := newFilesHarness(t)
	// 0-byte upload.
	payload := `{"parent_id":"root","display_name":"empty.txt","total_size_bytes":"0","mime_type":"text/plain"}`
	resp := h.do(http.MethodPost, "/api/v1/uploads", "usr-a", payload)
	if resp.Status != http.StatusCreated {
		t.Fatalf("0B upload create status=%d body=%s", resp.Status, string(resp.Body))
	}
	created := decodeData[map[string]any](t, resp)
	uploadID := created["upload_id"].(string)
	if created["confirmed_bytes"] != "0" {
		t.Fatalf("expected confirmed 0, got %v", created["confirmed_bytes"])
	}
	resp = h.do(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", "usr-a", "")
	if resp.Status != http.StatusCreated {
		t.Fatalf("0B complete status=%d body=%s", resp.Status, string(resp.Body))
	}
	node := decodeData[domain.NodeDTO](t, resp)
	if node.SizeBytes != "0" || node.Kind != "file" {
		t.Fatalf("unexpected 0B node: %+v", node)
	}
	// Duplicate complete is idempotent: 200 same node, no duplicate version/commit.
	resp2 := h.do(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", "usr-a", "")
	if resp2.Status != http.StatusOK {
		t.Fatalf("duplicate complete status=%d body=%s", resp2.Status, string(resp2.Body))
	}
	node2 := decodeData[domain.NodeDTO](t, resp2)
	if node2.ID != node.ID {
		t.Fatalf("duplicate complete returned different node: %s vs %s", node2.ID, node.ID)
	}
	var versionCount int
	if err := h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM node_versions WHERE node_id = ?`, node.ID).Scan(&versionCount); err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if versionCount != 1 {
		t.Fatalf("expected 1 version, got %d", versionCount)
	}
	var opID string
	if err := h.db.QueryRow(context.Background(), `SELECT operation_id FROM upload_sessions WHERE id = ?`, uploadID).Scan(&opID); err != nil {
		t.Fatalf("query op id: %v", err)
	}
	if h.auth.commitCount(opID) != 1 {
		t.Fatalf("expected 1 quota commit, got %d", h.auth.commitCount(opID))
	}

	// Multipart small file with two parts + resume metadata.
	payload = `{"parent_id":"root","display_name":"hello.txt","total_size_bytes":11,"mime_type":"text/plain"}`
	resp = h.do(http.MethodPost, "/api/v1/uploads", "usr-b", payload)
	if resp.Status != http.StatusCreated {
		t.Fatalf("multipart create status=%d body=%s", resp.Status, string(resp.Body))
	}
	created = decodeData[map[string]any](t, resp)
	uploadID = created["upload_id"].(string)
	resp = h.do(http.MethodPut, "/api/v1/uploads/"+uploadID+"/parts/1", "usr-b", "hello ")
	if resp.Status != http.StatusOK {
		t.Fatalf("put part1 status=%d body=%s", resp.Status, string(resp.Body))
	}
	partResp := decodeData[map[string]any](t, resp)
	if partResp["confirmed_bytes"] != "6" || partResp["part_no"].(float64) != 1 {
		t.Fatalf("unexpected part1 resp: %+v", partResp)
	}
	// Resume query shows confirmed part.
	resp = h.do(http.MethodGet, "/api/v1/uploads/"+uploadID, "usr-b", "")
	if resp.Status != http.StatusOK {
		t.Fatalf("get upload status=%d body=%s", resp.Status, string(resp.Body))
	}
	session := decodeData[map[string]any](t, resp)
	parts := session["parts"].([]any)
	if len(parts) != 1 || session["confirmed_bytes"] != "6" {
		t.Fatalf("unexpected resume session: %+v", session)
	}
	// Missing part complete -> 400 size mismatch.
	resp = h.do(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", "usr-b", "")
	if resp.Status != http.StatusBadRequest {
		t.Fatalf("expected 400 incomplete, got %d body=%s", resp.Status, string(resp.Body))
	}
	resp = h.do(http.MethodPut, "/api/v1/uploads/"+uploadID+"/parts/2", "usr-b", "world")
	if resp.Status != http.StatusOK {
		t.Fatalf("put part2 status=%d body=%s", resp.Status, string(resp.Body))
	}
	resp = h.do(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", "usr-b", "")
	if resp.Status != http.StatusCreated {
		t.Fatalf("complete multipart status=%d body=%s", resp.Status, string(resp.Body))
	}
	nodeB := decodeData[domain.NodeDTO](t, resp)
	if nodeB.SizeBytes != "11" || nodeB.MimeType != "text/plain" {
		t.Fatalf("unexpected uploaded node: %+v", nodeB)
	}
	// outbox event emitted.
	var outboxCount int
	if err := h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM outbox_events WHERE aggregate_id = ? AND event_type = 'file.uploaded'`, nodeB.ID).Scan(&outboxCount); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if outboxCount != 1 {
		t.Fatalf("expected 1 outbox event, got %d", outboxCount)
	}
	// download content.
	resp = h.do(http.MethodGet, "/api/v1/files/"+nodeB.ID+"/download", "usr-b", "")
	if resp.Status != http.StatusOK || string(resp.Body) != "hello world" {
		t.Fatalf("download uploaded: status=%d body=%q", resp.Status, string(resp.Body))
	}
	// duplicate complete on multipart also idempotent.
	resp2 = h.do(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", "usr-b", "")
	if resp2.Status != http.StatusOK {
		t.Fatalf("duplicate multipart complete status=%d body=%s", resp2.Status, string(resp2.Body))
	}
	nodeB2 := decodeData[domain.NodeDTO](t, resp2)
	if nodeB2.ID != nodeB.ID {
		t.Fatalf("duplicate multipart complete different node")
	}

	// Cancel releases quota reservation.
	resp = h.do(http.MethodPost, "/api/v1/uploads", "usr-b", `{"parent_id":"root","display_name":"big.bin","total_size_bytes":100,"mime_type":"application/octet-stream"}`)
	if resp.Status != http.StatusCreated {
		t.Fatalf("cancel upload create status=%d body=%s", resp.Status, string(resp.Body))
	}
	created = decodeData[map[string]any](t, resp)
	cancelID := created["upload_id"].(string)
	// GET upload shows operation? Query DB to get opID for assertion.
	var cancelOp string
	_ = h.db.QueryRow(context.Background(), `SELECT operation_id FROM upload_sessions WHERE id = ?`, cancelID).Scan(&cancelOp)
	if h.auth.reservedBytes() < 100 {
		t.Fatalf("expected reservation of 100 bytes, got %d", h.auth.reservedBytes())
	}
	resp = h.do(http.MethodDelete, "/api/v1/uploads/"+cancelID, "usr-b", "")
	if resp.Status != http.StatusNoContent {
		t.Fatalf("cancel status=%d body=%s", resp.Status, string(resp.Body))
	}
	if h.auth.reservedBytes() != 0 {
		t.Fatalf("expected reservation released, got %d", h.auth.reservedBytes())
	}
	resp = h.do(http.MethodGet, "/api/v1/uploads/"+cancelID, "usr-b", "")
	statusMap := decodeData[map[string]any](t, resp)
	if statusMap["status"] != "canceled" {
		t.Fatalf("expected canceled status, got %v", statusMap["status"])
	}

	// Quota exceeded on upload creation.
	h.auth.setLimit(h.auth.usedBytes("usr-b"))
	resp = h.do(http.MethodPost, "/api/v1/uploads", "usr-b", `{"parent_id":"root","display_name":"nope.bin","total_size_bytes":10,"mime_type":"application/octet-stream"}`)
	if resp.Status != http.StatusConflict || decodeError(t, resp).Code != domain.CodeQuotaExceeded {
		t.Fatalf("expected quota exceeded, got %d body=%s", resp.Status, string(resp.Body))
	}
	h.auth.setLimit(1 << 40)

	// Name conflict on upload create.
	resp = h.do(http.MethodPost, "/api/v1/uploads", "usr-b", `{"parent_id":"root","display_name":"hello.txt","total_size_bytes":1,"mime_type":"text/plain"}`)
	if resp.Status != http.StatusConflict {
		t.Fatalf("expected upload name conflict 409, got %d", resp.Status)
	}
}

func TestCrossUserIsolation(t *testing.T) {
	h := newFilesHarness(t)
	folder := h.createFolder("usr-a", "root", "Secret")
	md := h.createMarkdown("usr-a", folder.ID, "private", "top secret")
	uploadNode := createUploadedFile(t, h, "usr-a", folder.ID, "hidden.txt", "text/plain", "hidden")

	// User B cannot see A's items anywhere.
	resp := h.do(http.MethodGet, "/api/v1/files?parent_id="+folder.ID, "usr-b", "")
	nodes, page := decodeListNodes(t, resp)
	if len(nodes) != 0 || page.Total == nil || *page.Total != 0 {
		t.Fatalf("user B saw user A's list: %+v", nodes)
	}
	resp = h.do(http.MethodGet, "/api/v1/files?scope=all", "usr-b", "")
	nodes, _ = decodeListNodes(t, resp)
	if len(nodes) != 0 {
		t.Fatalf("user B scope=all saw items: %+v", nodes)
	}
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/v1/files/" + md.ID, ""},
		{http.MethodGet, "/api/v1/files/" + md.ID + "/download", ""},
		{http.MethodGet, "/api/v1/files/" + md.ID + "/preview", ""},
		{http.MethodPatch, "/api/v1/files/" + md.ID, `{"display_name":"pwn"}`},
		{http.MethodDelete, "/api/v1/files/" + md.ID, ""},
		{http.MethodPost, "/api/v1/files/" + md.ID + "/copies", ""},
		{http.MethodGet, "/api/v1/files/" + uploadNode.ID + "/download", ""},
	} {
		r := h.do(tc.method, tc.path, "usr-b", tc.body)
		if r.Status != http.StatusNotFound {
			t.Fatalf("%s %s as user B: expected 404, got %d body=%s", tc.method, tc.path, r.Status, string(r.Body))
		}
	}
	// Upload session from A is invisible to B.
	resp = h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"parent_id":"root","display_name":"u.bin","total_size_bytes":5,"mime_type":"text/plain"}`)
	upID := decodeData[map[string]any](t, resp)["upload_id"].(string)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/uploads/" + upID},
		{http.MethodPut, "/api/v1/uploads/" + upID + "/parts/1"},
		{http.MethodPost, "/api/v1/uploads/" + upID + "/complete"},
		{http.MethodDelete, "/api/v1/uploads/" + upID},
	} {
		r := h.do(tc.method, tc.path, "usr-b", "data")
		if r.Status != http.StatusNotFound {
			t.Fatalf("%s %s upload as user B: expected 404, got %d", tc.method, tc.path, r.Status)
		}
	}
	// A's data still intact.
	resp = h.do(http.MethodGet, "/api/v1/files/"+md.ID+"/download", "usr-a", "")
	if resp.Status != http.StatusOK || string(resp.Body) != "top secret" {
		t.Fatalf("user A data damaged: %d %q", resp.Status, string(resp.Body))
	}
}

func TestDeleteSoftDeletesSubtreeAndRevokesShares(t *testing.T) {
	h := newFilesHarness(t)
	root := h.createFolder("usr-a", "root", "Top")
	child := h.createFolder("usr-a", root.ID, "Child")
	md := h.createMarkdown("usr-a", child.ID, "deep", "content")
	// Insert an active share directly to verify revocation on delete.
	now := domain.NowUTC()
	_, err := h.db.Exec(context.Background(), `
		INSERT INTO shares (id, owner_id, node_id, token_hash, token_prefix, password_hash, has_password, allow_preview, allow_download, expires_at, revoked_at, views, downloads, auth_version, created_at, updated_at)
		VALUES ('shr-test', 'usr-a', ?, 'hash', 'pref', '', 0, 1, 1, NULL, NULL, 0, 0, 1, ?, ?)
	`, md.ID, now, now)
	if err != nil {
		t.Fatalf("insert share: %v", err)
	}

	resp := h.do(http.MethodDelete, "/api/v1/files/"+root.ID, "usr-a", "")
	if resp.Status != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", resp.Status, string(resp.Body))
	}
	// All subtree nodes soft deleted with purge_at and original_parent_id on root.
	var deletedCount int
	if err := h.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM nodes WHERE owner_id = 'usr-a' AND deleted_at IS NOT NULL AND purge_at IS NOT NULL`).Scan(&deletedCount); err != nil {
		t.Fatalf("count deleted: %v", err)
	}
	if deletedCount != 3 {
		t.Fatalf("expected 3 soft-deleted nodes, got %d", deletedCount)
	}
	var origParent string
	if err := h.db.QueryRow(context.Background(), `SELECT original_parent_id FROM nodes WHERE id = ?`, root.ID).Scan(&origParent); err != nil || origParent != "root" {
		t.Fatalf("expected root original_parent_id=root, got %q err=%v", origParent, err)
	}
	// Share revoked immediately.
	var revokedAt *string
	if err := h.db.QueryRow(context.Background(), `SELECT revoked_at FROM shares WHERE id = 'shr-test'`).Scan(&revokedAt); err != nil || revokedAt == nil {
		t.Fatalf("expected share revoked_at set, got %v err=%v", revokedAt, err)
	}
	// Deleted node is not accessible / not visible in list.
	resp = h.do(http.MethodGet, "/api/v1/files/"+md.ID, "usr-a", "")
	if resp.Status != http.StatusNotFound {
		t.Fatalf("expected deleted node 404, got %d", resp.Status)
	}
	resp = h.do(http.MethodGet, "/api/v1/files?scope=all", "usr-a", "")
	list, _ := decodeListNodes(t, resp)
	if len(list) != 0 {
		t.Fatalf("expected empty active list, got %d", len(list))
	}
}
