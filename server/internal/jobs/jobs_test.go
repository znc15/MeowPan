package jobs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// ---------- fakes ----------

type fakeAuth struct{}

func principalFromRequest(r *http.Request) *domain.Principal {
	if p := domain.PrincipalFromContext(r.Context()); p != nil {
		return p
	}
	uid := strings.TrimSpace(r.Header.Get("X-Test-User"))
	if uid == "" {
		return nil
	}
	role := strings.TrimSpace(r.Header.Get("X-Test-Role"))
	if role == "" {
		role = domain.RoleUser
	}
	return &domain.Principal{
		UserID: uid, Email: uid + "@example.com", Name: uid, Role: role,
		SessionID: "sess-" + uid, CSRFToken: "csrf-" + uid,
	}
}

func (f *fakeAuth) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := principalFromRequest(r)
		if p == nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "unauthenticated", false))
			return
		}
		next.ServeHTTP(w, r.WithContext(domain.ContextWithPrincipal(r.Context(), p)))
	})
}
func (f *fakeAuth) OptionalAuth(next http.Handler) http.Handler { return next }
func (f *fakeAuth) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := principalFromRequest(r)
			if p == nil {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "unauthenticated", false))
				return
			}
			for _, role := range roles {
				if p.Role == role {
					next.ServeHTTP(w, r.WithContext(domain.ContextWithPrincipal(r.Context(), p)))
					return
				}
			}
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "forbidden", false))
		})
	}
}
func (f *fakeAuth) RequireCSRF(next http.Handler) http.Handler             { return next }
func (f *fakeAuth) VerifyRecentAuth(*domain.Principal, time.Duration) bool { return true }
func (f *fakeAuth) CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error) {
	return "sess-" + userID, "csrf", nil
}
func (f *fakeAuth) GetUserByID(ctx context.Context, userID string) (*domain.User, *domain.APIError) {
	return &domain.User{ID: userID}, nil
}
func (f *fakeAuth) ReserveQuota(ctx context.Context, userID, operationID string, bytes int64) *domain.APIError {
	return nil
}
func (f *fakeAuth) CommitQuota(ctx context.Context, userID, operationID string, actualBytes int64) *domain.APIError {
	return nil
}
func (f *fakeAuth) ReleaseQuota(ctx context.Context, userID, operationID string) *domain.APIError {
	return nil
}
func (f *fakeAuth) AdjustUsedQuota(ctx context.Context, userID string, deltaBytes int64) *domain.APIError {
	return nil
}

type fakeDriver struct {
	mu          sync.Mutex
	deletedKeys []string
	aborted     [][2]string
}

func (d *fakeDriver) Kind() string { return "local" }
func (d *fakeDriver) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{Multipart: true, Delete: true}
}
func (d *fakeDriver) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
	return "drv-1", nil
}
func (d *fakeDriver) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
	return "etag", "sha", size, nil
}
func (d *fakeDriver) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	return &domain.ObjectMeta{StorageKey: storageKey}, nil
}
func (d *fakeDriver) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.aborted = append(d.aborted, [2]string{storageKey, driverUploadID})
	return nil
}
func (d *fakeDriver) PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
	return &domain.ObjectMeta{StorageKey: storageKey, SizeBytes: size}, nil
}
func (d *fakeDriver) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	return io.NopCloser(strings.NewReader("")), 0, nil
}
func (d *fakeDriver) CopyObject(ctx context.Context, srcKey, dstKey string) (*domain.ObjectMeta, error) {
	return &domain.ObjectMeta{StorageKey: dstKey}, nil
}
func (d *fakeDriver) DeleteObject(ctx context.Context, storageKey string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deletedKeys = append(d.deletedKeys, storageKey)
	return nil
}
func (d *fakeDriver) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "", nil
}
func (d *fakeDriver) Probe(ctx context.Context) (int64, error) { return 1, nil }

type fakeRegistry struct {
	driver   *fakeDriver
	policies []domain.StoragePolicyInfo
}

func (r *fakeRegistry) DriverForPolicy(ctx context.Context, policyID string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	if r.driver == nil {
		return nil, nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "no driver", true)
	}
	info := &domain.StoragePolicyInfo{ID: policyID, Driver: "local", Enabled: true}
	return r.driver, info, nil
}
func (r *fakeRegistry) ListPolicies(ctx context.Context) ([]domain.StoragePolicyInfo, *domain.APIError) {
	return r.policies, nil
}
func (r *fakeRegistry) ProbePolicy(ctx context.Context, policyID string) (*domain.ProbeResult, *domain.APIError) {
	return &domain.ProbeResult{PolicyID: policyID, Healthy: true, CheckedAt: domain.NowUTC()}, nil
}

// ---------- environment helpers ----------

type jobsEnv struct {
	t        *testing.T
	db       *db.DB
	runner   *Runner
	mux      *http.ServeMux
	registry *fakeRegistry
	driver   *fakeDriver
	ctx      context.Context
}

func newJobsEnv(t *testing.T) *jobsEnv {
	t.Helper()
	cfg := &config.Config{
		DataDir:               t.TempDir(),
		MasterKeys:            map[string][]byte{"v1": bytes.Repeat([]byte{1}, 32)},
		ActiveKeyVer:          "v1",
		MaxUploadBytes:        5 << 30,
		TrashRetentionDays:    30,
		AdminEmail:            "admin@test.local",
		AdminPassword:         "Admin#12345",
		AdminPasswordExplicit: true,
	}
	// A worker can still hold its connection while another fixture opens.
	database, err := db.Open("file::memory:?cache=private&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	ctx := t.Context()
	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	driver := &fakeDriver{}
	registry := &fakeRegistry{
		driver: driver,
		policies: []domain.StoragePolicyInfo{
			{ID: "pol-local", Name: "Local", Driver: "local", Enabled: true},
		},
	}
	runner := NewRunner(database, registry, nil)
	runner.PollInterval = 5 * time.Millisecond
	runner.SSEHeartbeat = 25 * time.Millisecond
	mux := http.NewServeMux()
	runner.RegisterRoutes(mux, &fakeAuth{})
	return &jobsEnv{t: t, db: database, runner: runner, mux: mux, registry: registry, driver: driver, ctx: ctx}
}

func (e *jobsEnv) startWorker() {
	var worker sync.WaitGroup
	worker.Go(func() { e.runner.Start(e.ctx) })
	// t.Context is canceled before cleanup. Join before closing the database.
	e.t.Cleanup(worker.Wait)
}

type jobSnapshot struct {
	ID           string
	Status       string
	Stage        string
	Attempt      int
	Progress     int
	ErrorCode    string
	ErrorMessage string
}

func (e *jobsEnv) getJob(id string) (jobSnapshot, error) {
	var s jobSnapshot
	err := e.db.QueryRow(context.Background(), `
		SELECT id, status, stage, attempt, progress, error_code, error_message FROM jobs WHERE id = ?
	`, id).Scan(&s.ID, &s.Status, &s.Stage, &s.Attempt, &s.Progress, &s.ErrorCode, &s.ErrorMessage)
	return s, err
}

func (e *jobsEnv) waitStatus(id, want string, timeout time.Duration) jobSnapshot {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	var last jobSnapshot
	var lastErr error
	for time.Now().Before(deadline) {
		last, lastErr = e.getJob(id)
		if lastErr == nil && last.Status == want {
			return last
		}
		time.Sleep(3 * time.Millisecond)
	}
	e.t.Fatalf("job %s did not reach status %q in %v; last=%+v err=%v", id, want, timeout, last, lastErr)
	return last
}

func (e *jobsEnv) waitCondition(desc string, timeout time.Duration, fn func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(3 * time.Millisecond)
	}
	e.t.Fatalf("condition timed out: %s", desc)
}

func (e *jobsEnv) doReq(method, target string, body []byte, userID, role string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if userID != "" {
		req.Header.Set("X-Test-User", userID)
	}
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder, out any) {
	t.Helper()
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v body=%s", err, rec.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			t.Fatalf("decode data: %v body=%s", err, rec.Body.String())
		}
	}
}

// ---------- tests ----------

func TestRunnerEnqueueExecuteAndOutboxPublished(t *testing.T) {
	env := newJobsEnv(t)
	payloadCh := make(chan map[string]any, 1)
	env.runner.RegisterHandler("test_echo", func(ctx context.Context, payload map[string]any) error {
		payloadCh <- payload
		return nil
	})
	env.startWorker()

	jobID, err := env.runner.Enqueue(context.Background(), "usr-admin", "test_echo", map[string]any{"hello": "world"}, "req-1")
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if jobID == "" {
		t.Fatal("empty job id")
	}
	select {
	case p := <-payloadCh:
		if p["hello"] != "world" {
			t.Fatalf("payload mismatch: %v", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler was not invoked")
	}
	snap := env.waitStatus(jobID, domain.JobSucceeded, 2*time.Second)
	if snap.Progress != 100 || snap.Attempt != 1 || snap.Stage != "completed" {
		t.Fatalf("unexpected succeeded job: %+v", snap)
	}
	// Outbox event inserted by Enqueue must be marked published by the worker loop.
	env.waitCondition("outbox published", 2*time.Second, func() bool {
		var publishedAt *string
		err := env.db.QueryRow(context.Background(), `SELECT published_at FROM outbox_events WHERE aggregate_id = ?`, jobID).Scan(&publishedAt)
		return err == nil && publishedAt != nil && *publishedAt != ""
	})
}

func TestRunnerProgressUpdates(t *testing.T) {
	env := newJobsEnv(t)
	started := make(chan struct{})
	release := make(chan struct{})
	env.runner.RegisterHandler("progress_job", func(ctx context.Context, payload map[string]any) error {
		if err := UpdateProgress(ctx, "uploading", 50); err != nil {
			return err
		}
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	env.startWorker()
	jobID, err := env.runner.Enqueue(context.Background(), "usr-admin", "progress_job", map[string]any{}, "req-2")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("progress handler did not start")
	}
	env.waitCondition("stage/progress updated", 2*time.Second, func() bool {
		s, err := env.getJob(jobID)
		return err == nil && s.Status == domain.JobRunning && s.Stage == "uploading" && s.Progress == 50
	})
	close(release)
	snap := env.waitStatus(jobID, domain.JobSucceeded, 2*time.Second)
	if snap.Progress != 100 || snap.Stage != "completed" {
		t.Fatalf("unexpected final progress: %+v", snap)
	}
}

func TestRunnerFailureRetryAndManualRetry(t *testing.T) {
	env := newJobsEnv(t)
	var shouldFail atomic.Bool
	shouldFail.Store(true)
	env.runner.RegisterHandler("fail_job", func(ctx context.Context, payload map[string]any) error {
		if shouldFail.Load() {
			return errors.New("boom failure")
		}
		return nil
	})
	env.startWorker()

	jobID, err := env.runner.Enqueue(context.Background(), "usr-a", "fail_job", map[string]any{}, "req-fail")
	if err != nil {
		t.Fatal(err)
	}
	snap := env.waitStatus(jobID, domain.JobFailed, 3*time.Second)
	if snap.Attempt != 5 {
		t.Fatalf("expected 5 attempts before failed, got %d", snap.Attempt)
	}
	if snap.ErrorCode != "JOB_FAILED" || !strings.Contains(snap.ErrorMessage, "boom failure") {
		t.Fatalf("unexpected error record: %+v", snap)
	}

	// Cross-user retry is hidden (404).
	rec := env.doReq(http.MethodPost, "/api/v1/jobs/"+jobID+"/retry", nil, "usr-other", domain.RoleUser)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-user retry expected 404 got %d", rec.Code)
	}

	// Fix handler and retry manually.
	shouldFail.Store(false)
	rec = env.doReq(http.MethodPost, "/api/v1/jobs/"+jobID+"/retry", nil, "usr-a", domain.RoleUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry endpoint: %d %s", rec.Code, rec.Body.String())
	}
	var dto domain.JobDTO
	decodeEnvelope(t, rec, &dto)
	if dto.Status != domain.JobQueued || dto.Attempt != 0 {
		t.Fatalf("unexpected retried DTO: %+v", dto)
	}
	snap = env.waitStatus(jobID, domain.JobSucceeded, 2*time.Second)
	if snap.Attempt != 1 || snap.Progress != 100 || snap.ErrorMessage != "" {
		t.Fatalf("unexpected final after manual retry: %+v", snap)
	}
	// Retrying a succeeded job is a conflict.
	rec = env.doReq(http.MethodPost, "/api/v1/jobs/"+jobID+"/retry", nil, "usr-a", domain.RoleUser)
	if rec.Code != http.StatusConflict {
		t.Fatalf("retry succeeded job expected 409 got %d", rec.Code)
	}
}

func TestRunnerCancelQueuedAndRunning(t *testing.T) {
	env := newJobsEnv(t)
	// Cancel a queued job before the worker starts.
	queuedID, err := env.runner.Enqueue(context.Background(), "usr-a", "noop_job", map[string]any{}, "req-c1")
	if err != nil {
		t.Fatal(err)
	}
	rec := env.doReq(http.MethodPost, "/api/v1/jobs/"+queuedID+"/cancel", nil, "usr-a", domain.RoleUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel queued: %d %s", rec.Code, rec.Body.String())
	}
	var dto domain.JobDTO
	decodeEnvelope(t, rec, &dto)
	if dto.Status != domain.JobCanceled {
		t.Fatalf("expected canceled, got %s", dto.Status)
	}
	// Worker must not pick a canceled job.
	env.runner.RegisterHandler("noop_job", func(ctx context.Context, payload map[string]any) error {
		return nil
	})
	env.startWorker()
	time.Sleep(40 * time.Millisecond)
	snap, _ := env.getJob(queuedID)
	if snap.Status != domain.JobCanceled || snap.Attempt != 0 {
		t.Fatalf("canceled job was touched by worker: %+v", snap)
	}

	// Cancel a running job: handler context is canceled, late error must not overwrite status.
	started := make(chan struct{})
	env.runner.RegisterHandler("block_job", func(ctx context.Context, payload map[string]any) error {
		close(started)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
			return nil
		}
	})
	runningID, err := env.runner.Enqueue(context.Background(), "usr-a", "block_job", map[string]any{}, "req-c2")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("block_job did not start")
	}
	rec = env.doReq(http.MethodPost, "/api/v1/jobs/"+runningID+"/cancel", nil, "usr-a", domain.RoleUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel running: %d %s", rec.Code, rec.Body.String())
	}
	decodeEnvelope(t, rec, &dto)
	if dto.Status != domain.JobCanceled {
		t.Fatalf("expected canceled, got %s", dto.Status)
	}
	time.Sleep(50 * time.Millisecond)
	snap, _ = env.getJob(runningID)
	if snap.Status != domain.JobCanceled {
		t.Fatalf("late handler error must not overwrite canceled status: %+v", snap)
	}
	// Cancel terminal job is conflict.
	rec = env.doReq(http.MethodPost, "/api/v1/jobs/"+runningID+"/cancel", nil, "usr-a", domain.RoleUser)
	if rec.Code != http.StatusConflict {
		t.Fatalf("cancel canceled expected 409 got %d", rec.Code)
	}
}

func TestRunnerBuiltinPurgeObjects(t *testing.T) {
	env := newJobsEnv(t)
	now := domain.NowUTC()
	for _, o := range []struct {
		id   string
		key  string
		refs int
	}{
		{"obj-zero", "objects/zero.bin", 0},
		{"obj-one", "objects/one.bin", 1},
	} {
		if _, err := env.db.Exec(context.Background(), `
			INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
			VALUES (?, 'pol-local', ?, 10, '', 'etag', 'application/octet-stream', ?, ?)
		`, o.id, o.key, o.refs, now); err != nil {
			t.Fatalf("insert object: %v", err)
		}
	}
	env.startWorker()
	jobID, err := env.runner.Enqueue(context.Background(), "usr-admin", "purge_objects", map[string]any{}, "req-purge")
	if err != nil {
		t.Fatal(err)
	}
	env.waitStatus(jobID, domain.JobSucceeded, 2*time.Second)
	env.driver.mu.Lock()
	deleted := append([]string(nil), env.driver.deletedKeys...)
	env.driver.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "objects/zero.bin" {
		t.Fatalf("unexpected deleted keys: %v", deleted)
	}
	var countZero, countOne int
	_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM objects WHERE id = 'obj-zero'`).Scan(&countZero)
	_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM objects WHERE id = 'obj-one'`).Scan(&countOne)
	if countZero != 0 || countOne != 1 {
		t.Fatalf("unexpected object rows: zero=%d one=%d", countZero, countOne)
	}
}

func TestRunnerPeriodicSweepCleansZeroRefObjects(t *testing.T) {
	env := newJobsEnv(t)
	now := domain.NowUTC()
	if _, err := env.db.Exec(context.Background(), `
		INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
		VALUES ('obj-sweep', 'pol-local', 'objects/sweep.bin', 10, '', 'etag', 'application/octet-stream', 0, ?)
	`, now); err != nil {
		t.Fatalf("insert object: %v", err)
	}
	env.runner.SweepInterval = 5 * time.Millisecond
	env.startWorker()
	env.waitCondition("periodic sweep purges zero-ref object", 2*time.Second, func() bool {
		var count int
		_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM objects WHERE id = 'obj-sweep'`).Scan(&count)
		return count == 0
	})
	env.driver.mu.Lock()
	deleted := append([]string(nil), env.driver.deletedKeys...)
	env.driver.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "objects/sweep.bin" {
		t.Fatalf("unexpected sweep deleted keys: %v", deleted)
	}
}

func TestRunnerSanitizesStoredErrorMessage(t *testing.T) {
	env := newJobsEnv(t)
	env.runner.RegisterHandler("sanitize_job", func(ctx context.Context, payload map[string]any) error {
		return errors.New(`open C:\data\secret.txt failed: Bearer abc123secret access_token=topsecret&x=1`)
	})
	env.startWorker()
	jobID, err := env.runner.Enqueue(context.Background(), "usr-a", "sanitize_job", map[string]any{}, "req-sanitize")
	if err != nil {
		t.Fatal(err)
	}
	snap := env.waitStatus(jobID, domain.JobFailed, 3*time.Second)
	for _, forbidden := range []string{`C:\data`, "abc123secret", "topsecret"} {
		if strings.Contains(snap.ErrorMessage, forbidden) {
			t.Fatalf("error_message leaked %q: %s", forbidden, snap.ErrorMessage)
		}
	}
	if !strings.Contains(snap.ErrorMessage, "[path]") || !strings.Contains(snap.ErrorMessage, "[redacted]") {
		t.Fatalf("error_message not sanitized: %s", snap.ErrorMessage)
	}
}

func TestRunnerBuiltinCleanupExpiredUploads(t *testing.T) {
	env := newJobsEnv(t)
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	// SeedDefaults admin user usr-admin exists; set reserved quota to 1500.
	if _, err := env.db.Exec(context.Background(), `UPDATE users SET quota_reserved_bytes = 1500 WHERE id = 'usr-admin'`); err != nil {
		t.Fatal(err)
	}
	insertUpload := func(id, op string, bytesReserved int64, expires time.Time, driverUploadID string) {
		t.Helper()
		_, err := env.db.Exec(context.Background(), `
			INSERT INTO upload_sessions (id, user_id, parent_id, display_name, normalized_name, policy_id, storage_key, driver_upload_id, total_size_bytes, chunk_size_bytes, confirmed_bytes, mime_type, operation_id, status, result_node_id, expires_at, created_at, updated_at)
			VALUES (?, 'usr-admin', 'root', ?, ?, 'pol-local', ?, ?, ?, 8388608, 0, 'application/octet-stream', ?, 'open', '', ?, ?, ?)
		`, id, id+".bin", id+".bin", "objects/"+id, driverUploadID, bytesReserved, op, expires.Format(time.RFC3339Nano), nowStr, nowStr)
		if err != nil {
			t.Fatalf("insert upload: %v", err)
		}
		_, err = env.db.Exec(context.Background(), `
			INSERT INTO quota_reservations (operation_id, user_id, bytes, status, created_at, updated_at)
			VALUES (?, 'usr-admin', ?, 'reserved', ?, ?)
		`, op, bytesReserved, nowStr, nowStr)
		if err != nil {
			t.Fatalf("insert reservation: %v", err)
		}
	}
	for key, exp := range map[string]time.Time{"old": now.Add(-time.Hour), "active": now.Add(time.Hour)} {
		if _, err := env.db.Exec(t.Context(), `INSERT INTO idempotency_keys(idem_key,actor_id,method,path,request_hash,status_code,response_body,expires_at,created_at)
		VALUES(?,'usr-admin','PUT','/shares/team/content','',200,'{}',?,?)`, key, exp.Format(time.RFC3339Nano), nowStr); err != nil {
			t.Fatal(err)
		}
	}
	insertUpload("up-old", "op-old", 1000, now.Add(-time.Hour), "drv-up-old")
	insertUpload("up-new", "op-new", 500, now.Add(24*time.Hour), "drv-up-new")
	// Add a stale part row for the expired upload to verify cleanup.
	if _, err := env.db.Exec(context.Background(), `
		INSERT INTO upload_parts (upload_id, part_no, size_bytes, etag, sha256, created_at) VALUES ('up-old', 1, 10, 'e', '', ?)
	`, nowStr); err != nil {
		t.Fatal(err)
	}

	env.startWorker()
	jobID, err := env.runner.Enqueue(context.Background(), "usr-admin", "cleanup_expired_uploads", map[string]any{}, "req-clean")
	if err != nil {
		t.Fatal(err)
	}
	env.waitStatus(jobID, domain.JobSucceeded, 2*time.Second)

	var receipt string
	if err := env.db.QueryRow(t.Context(), "SELECT MIN(idem_key) FROM idempotency_keys HAVING COUNT(*)=1").Scan(&receipt); err != nil || receipt != "active" {
		t.Fatal(receipt, err)
	}
	var oldStatus, newStatus, oldRes, newRes string
	_ = env.db.QueryRow(context.Background(), `SELECT status FROM upload_sessions WHERE id = 'up-old'`).Scan(&oldStatus)
	_ = env.db.QueryRow(context.Background(), `SELECT status FROM upload_sessions WHERE id = 'up-new'`).Scan(&newStatus)
	_ = env.db.QueryRow(context.Background(), `SELECT status FROM quota_reservations WHERE operation_id = 'op-old'`).Scan(&oldRes)
	_ = env.db.QueryRow(context.Background(), `SELECT status FROM quota_reservations WHERE operation_id = 'op-new'`).Scan(&newRes)
	if oldStatus != "expired" || newStatus != "open" {
		t.Fatalf("upload statuses wrong: old=%s new=%s", oldStatus, newStatus)
	}
	if oldRes != "released" || newRes != "reserved" {
		t.Fatalf("reservation statuses wrong: old=%s new=%s", oldRes, newRes)
	}
	var reserved int64
	_ = env.db.QueryRow(context.Background(), `SELECT quota_reserved_bytes FROM users WHERE id = 'usr-admin'`).Scan(&reserved)
	if reserved != 500 {
		t.Fatalf("expected reserved bytes 500, got %d", reserved)
	}
	var parts int
	_ = env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM upload_parts WHERE upload_id = 'up-old'`).Scan(&parts)
	if parts != 0 {
		t.Fatalf("expected upload parts cleaned, got %d", parts)
	}
	env.driver.mu.Lock()
	aborted := append([][2]string(nil), env.driver.aborted...)
	env.driver.mu.Unlock()
	if len(aborted) != 1 || aborted[0][0] != "objects/up-old" || aborted[0][1] != "drv-up-old" {
		t.Fatalf("unexpected abort calls: %v", aborted)
	}
}

func TestJobHistoryPages(t *testing.T) {
	env := newJobsEnv(t)
	// Use the same timestamp across the page boundary to exercise the ID tie-breaker.
	for i := 1; i <= 206; i++ {
		status, owner := "succeeded", "usr-a"
		switch i {
		case 1:
			status = "paused"
		case 2:
			status = "failed"
		case 3:
			status = "canceled"
		case 4:
			status = "running"
		case 5:
			status = "queued"
		case 206:
			owner = "usr-b"
		}
		now := "2026-12-01T00:00:00Z"
		_, err := env.db.Exec(env.ctx, `INSERT INTO jobs (id,user_id,kind,status,created_at,updated_at)
			VALUES (?,?,?,?,?,?)`, fmt.Sprintf("job-%03d", i), owner, "offline_download", status, now, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	get := func(query, role string) *httptest.ResponseRecorder {
		return env.doReq(http.MethodGet, "/api/v1/jobs"+query, nil, "usr-a", role)
	}
	var legacy []domain.JobDTO
	decodeEnvelope(t, get("", domain.RoleUser), &legacy)
	if len(legacy) != 200 || legacy[199].ID != "job-006" {
		t.Fatalf("unexpected legacy history: %d jobs", len(legacy))
	}
	for _, tc := range []struct {
		query                    string
		total, page, pages, size int
		first, last              string
	}{
		{"?page=21&all=true", 205, 21, 21, 5, "job-005", "job-001"},
		{"?filter=active", 3, 1, 1, 3, "job-005", "job-001"},
		{"?filter=failed&limit=1&page=9", 2, 2, 2, 1, "job-002", "job-002"},
		{"?filter=completed&limit=101&page=2", 200, 2, 2, 100, "job-105", "job-006"},
	} {
		var p jobPage
		decodeEnvelope(t, get(tc.query, domain.RoleUser), &p)
		if p.Total != tc.total || p.Page != tc.page || p.TotalPages != tc.pages || len(p.Items) != tc.size ||
			p.Items[0].ID != tc.first || p.Items[len(p.Items)-1].ID != tc.last ||
			p.Counts["all"] != 205 || p.Counts["active"] != 3 || p.Counts["completed"] != 200 || p.Counts["failed"] != 2 {
			t.Fatalf("%s: page=%d/%d, total=%d, size=%d, counts=%v", tc.query, p.Page, p.TotalPages, p.Total, len(p.Items), p.Counts)
		}
	}
	for _, role := range []string{domain.RoleOperator, domain.RoleAdmin} {
		var p jobPage
		decodeEnvelope(t, get("?all=true&limit=1", role), &p)
		if p.Total != 206 || p.Counts["completed"] != 201 || len(p.Items) != 1 || p.Items[0].UserID != "usr-b" {
			t.Fatalf("all jobs as %s: %+v", role, p)
		}
	}
	var empty jobPage
	decodeEnvelope(t, env.doReq(http.MethodGet, "/api/v1/jobs?filter=failed&page=2", nil, "usr-b", domain.RoleUser), &empty)
	if empty.Total != 0 || empty.TotalPages != 0 || empty.Page != 1 || empty.Items == nil || len(empty.Items) != 0 || empty.Counts["all"] != 1 {
		t.Fatalf("empty filter: %+v", empty)
	}
	for _, q := range []string{"?page=0", "?limit=-1", "?filter=unknown"} {
		if rec := get(q, domain.RoleUser); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d", q, rec.Code)
		}
	}
}

func TestJobsListRetryCancelAndSSE(t *testing.T) {
	env := newJobsEnv(t)
	// Create jobs for usr-a and usr-b.
	jobA1, _ := env.runner.Enqueue(context.Background(), "usr-a", "noop_job", map[string]any{"n": 1}, "req-a1")
	jobA2, _ := env.runner.Enqueue(context.Background(), "usr-a", "noop_job", map[string]any{"n": 2}, "req-a2")
	jobB1, err := env.runner.Enqueue(context.Background(), "usr-b", "noop_job", map[string]any{"n": 3}, "req-b1")
	if err != nil {
		t.Fatal(err)
	}

	// Regular user sees only own jobs even with ?all=true.
	rec := env.doReq(http.MethodGet, "/api/v1/jobs", nil, "usr-a", domain.RoleUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("list jobs: %d %s", rec.Code, rec.Body.String())
	}
	var list []domain.JobDTO
	decodeEnvelope(t, rec, &list)
	if len(list) != 2 {
		t.Fatalf("expected 2 jobs for usr-a, got %d", len(list))
	}
	rec = env.doReq(http.MethodGet, "/api/v1/jobs?all=true", nil, "usr-a", domain.RoleUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("list jobs all as user: %d", rec.Code)
	}
	list = nil
	decodeEnvelope(t, rec, &list)
	if len(list) != 2 {
		t.Fatalf("normal user must not see all jobs, got %d", len(list))
	}
	// P0-03: operator cannot retry/cancel jobs (403 PERMISSION_DENIED).
	for _, action := range []string{"retry", "cancel"} {
		recOp := env.doReq(http.MethodPost, "/api/v1/jobs/"+jobB1+"/"+action, nil, "op-1", domain.RoleOperator)
		if recOp.Code != http.StatusForbidden {
			t.Fatalf("operator %s expected 403 got %d %s", action, recOp.Code, recOp.Body.String())
		}
		var errEnv struct {
			Error domain.APIError `json:"error"`
		}
		if err := json.Unmarshal(recOp.Body.Bytes(), &errEnv); err != nil || errEnv.Error.Code != domain.CodePermissionDenied {
			t.Fatalf("operator %s expected PERMISSION_DENIED, body=%s", action, recOp.Body.String())
		}
	}
	snapB, _ := env.getJob(jobB1)
	if snapB.Status != domain.JobQueued {
		t.Fatalf("operator mutation changed job status: %+v", snapB)
	}
	// Operator with ?all=true sees all jobs.
	rec = env.doReq(http.MethodGet, "/api/v1/jobs?all=true", nil, "op-1", domain.RoleOperator)
	if rec.Code != http.StatusOK {
		t.Fatalf("list jobs all as operator: %d %s", rec.Code, rec.Body.String())
	}
	list = nil
	decodeEnvelope(t, rec, &list)
	if len(list) < 3 {
		t.Fatalf("operator should see all jobs, got %d", len(list))
	}
	seen := map[string]bool{}
	for _, j := range list {
		seen[j.ID] = true
	}
	if !seen[jobA1] || !seen[jobA2] || !seen[jobB1] {
		t.Fatalf("operator list missing jobs: %v", seen)
	}

	// SSE stream over a real HTTP server with header-injected principal.
	srv := httptest.NewServer(env.mux)
	defer srv.Close()

	// Use a dedicated queued job we will cancel to trigger a streamed update.
	streamJob, err := env.runner.Enqueue(context.Background(), "usr-a", "noop_job", map[string]any{"stream": true}, "req-sse")
	if err != nil {
		t.Fatal(err)
	}
	reqCtx, reqCancel := context.WithCancel(context.Background())
	defer reqCancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/api/v1/jobs/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Test-User", "usr-a")
	req.Header.Set("X-Test-Role", domain.RoleUser)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("sse connect: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sse status=%d", resp.StatusCode)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected sse content-type: %q", resp.Header.Get("Content-Type"))
	}

	lines := make(chan string, 256)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	readUntil := func(substr string, timeout time.Duration) string {
		t.Helper()
		deadline := time.After(timeout)
		var collected []string
		for {
			select {
			case line := <-lines:
				collected = append(collected, line)
				if strings.Contains(line, substr) {
					return line
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %q in sse lines: %v", substr, collected)
			}
		}
	}
	readUntil("event: snapshot", 2*time.Second)
	readUntil(streamJob, 2*time.Second)

	// Heartbeat arrives on the configured interval.
	readUntil(": heartbeat", 2*time.Second)

	// Cancel the queued job -> broadcast event with canceled status.
	cancelReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/jobs/"+streamJob+"/cancel", nil)
	cancelReq.Header.Set("X-Test-User", "usr-a")
	cancelReq.Header.Set("X-Test-Role", domain.RoleUser)
	cancelResp, err := http.DefaultClient.Do(cancelReq)
	if err != nil {
		t.Fatalf("cancel via http: %v", err)
	}
	_ = cancelResp.Body.Close()
	if cancelResp.StatusCode != http.StatusOK {
		t.Fatalf("cancel via http status=%d", cancelResp.StatusCode)
	}
	// Read lines until a data line carries the canceled job.
	foundCanceled := false
	deadline := time.After(2 * time.Second)
	for !foundCanceled {
		select {
		case line := <-lines:
			if strings.Contains(line, streamJob) && strings.Contains(line, `"status":"canceled"`) {
				foundCanceled = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for canceled job event")
		}
	}

	// Disconnect client; handler must exit cleanly.
	reqCancel()
	_ = resp.Body.Close()
	select {
	case <-readerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("sse reader did not finish after disconnect")
	}
	// Ensure server handler unsubscribed (no lingering subscriber deadlock).
	env.waitCondition("sse subscriber removed", 2*time.Second, func() bool {
		env.runner.subMu.Lock()
		defer env.runner.subMu.Unlock()
		return len(env.runner.subs) == 0
	})
}
