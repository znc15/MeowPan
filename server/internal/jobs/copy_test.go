package jobs

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

const partialCopy = `{"completed_files":1,"total_files":2,"copied_bytes":"5","total_bytes":"10"}`

func (e *jobsEnv) control(id, action, user, role string, want int) domain.JobDTO {
	e.t.Helper()
	rec := e.doReq("POST", "/api/v1/jobs/"+id+"/"+action, nil, user, role)
	if rec.Code != want {
		e.t.Fatalf("%s as %s: %d %s", action, role, rec.Code, rec.Body.String())
	}
	var j domain.JobDTO
	if want == 200 {
		decodeEnvelope(e.t, rec, &j)
	}
	return j
}

func TestCopyControlsAndPublication(t *testing.T) {
	e := newJobsEnv(t)
	id, err := e.runner.Enqueue(e.ctx, "owner", "share_save", map[string]any{"name": "photos"}, "req")
	if err != nil {
		t.Fatal(err)
	}
	old := make(chan struct{})
	started := make(chan context.Context, 2)
	e.runner.RegisterCopyHandler(func(ctx context.Context, gotID string, attempt int) error {
		if gotID != id || ctx.Value(ctxKeyJobID) != gotID || ctx.Value(ctxKeyAttempt) != attempt {
			t.Errorf("wrong execution identity %q/%d", gotID, attempt)
		}
		if err := db.Changed(e.db.Exec(ctx, `UPDATE jobs SET stage='copy',progress=50,result_json=?
			WHERE id=? AND attempt=? AND status='running'`, partialCopy, id, attempt)); err != nil {
			return err
		}
		switch attempt {
		case 1, 2:
			started <- ctx
			<-ctx.Done()
			if attempt == 1 {
				select {
				case <-old:
				case <-e.ctx.Done():
				}
			}
			return errors.New("late error")
		case 3:
			return fmt.Errorf("private details: %w", domain.NewAPIError(409, domain.CodeQuotaExceeded, "空间不足 password=hidden", true))
		case 4:
			return errors.New("upstream https://example.invalid/private?token=hidden")
		}
		err := db.Changed(e.db.Exec(ctx, `UPDATE jobs SET status='succeeded',stage='completed',progress=100,
			lease_until=NULL,result_json='{"completed_files":2,"total_files":2,"copied_bytes":"10","total_bytes":"10","node_id":"saved","parent_id":"root","display_name":"photos (2)"}',updated_at=?
			WHERE id=? AND attempt=? AND status='running'`, domain.NowUTC(), id, attempt))
		if err == nil {
			e.runner.NotifyChange(ctx, id, false)
		}
		return err
	}, nil)
	next := func() context.Context {
		t.Helper()
		select {
		case ctx := <-started:
			return ctx
		case <-time.After(2 * time.Second):
			t.Fatal("copy did not start")
			return nil
		}
	}
	for _, action := range []string{"pause", "cancel", "retry"} {
		e.control(id, action, "other", domain.RoleUser, 404)
		e.control(id, action, "other", domain.RoleOperator, 403)
	}
	e.startWorker()
	first := next()
	paused := e.control(id, "pause", "owner", domain.RoleOperator, 200)
	if paused.Status != "paused" || paused.Progress != 50 || first.Err() == nil {
		t.Fatalf("pause: %+v, ctx=%v", paused, first.Err())
	}
	resumed := e.control(id, "retry", "owner", domain.RoleOperator, 200)
	if resumed.Status != "queued" || resumed.Attempt != 1 || resumed.Progress != 50 || resumed.Result["copied_bytes"] != "5" {
		t.Fatalf("resume: %+v", resumed)
	}
	second := next()
	close(old)
	e.waitCondition("old attempt exited", time.Second, func() bool {
		e.runner.mu.RLock()
		defer e.runner.mu.RUnlock()
		return e.runner.running[execution{id, 1}] == nil
	})
	e.runner.NotifyChange(e.ctx, id, true)
	if second.Err() != nil {
		t.Fatal("delayed notification stopped current attempt")
	}
	canceled := e.control(id, "cancel", "admin", domain.RoleAdmin, 200)
	if canceled.Status != "canceled" || canceled.Attempt != 2 || second.Err() == nil {
		t.Fatalf("cancel: %+v, ctx=%v", canceled, second.Err())
	}
	for attempt := 2; attempt <= 4; attempt++ {
		j := e.control(id, "retry", "owner", domain.RoleOperator, 200)
		if j.Status != "queued" || j.Stage != "queued" || j.Attempt != attempt || j.Progress != 0 || j.Result != nil || j.ErrorCode != "" || j.ErrorMessage != "" {
			t.Fatalf("retry: %+v", j)
		}
		if attempt == 4 {
			break
		}
		failed := e.waitStatus(id, "failed", 2*time.Second)
		wantCode := domain.CodeQuotaExceeded
		if attempt == 3 {
			wantCode = "JOB_FAILED"
		}
		if failed.Attempt != attempt+1 || failed.Stage != "failed" || failed.ErrorCode != wantCode || failed.ErrorMessage == "" || strings.Contains(failed.ErrorMessage, "hidden") || strings.Contains(failed.ErrorMessage, "private") {
			t.Fatalf("failure: %+v", failed)
		}
	}
	e.waitStatus(id, "succeeded", 2*time.Second)
	j, err := e.runner.loadJobRow(e.ctx, id)
	if err != nil || j.Attempt != 5 || j.Stage != "completed" || j.toDTO().Result["display_name"] != "photos (2)" {
		t.Fatalf("published: %+v %v", j, err)
	}
	e.control(id, "cancel", "owner", domain.RoleOperator, 409)
}

func TestCopyLeaseTakeoverAndShutdown(t *testing.T) {
	e := newJobsEnv(t)
	e.runner.LeaseDuration = 600 * time.Millisecond
	now := domain.NowUTC()
	_, err := e.db.Exec(e.ctx, `INSERT INTO jobs(id,user_id,kind,status,stage,attempt,progress,result_json,lease_until,created_at,updated_at)
		VALUES('transfer','owner','file_copy','running','copy',5,50,?,'2020-01-01T00:00:00Z',?,?)`, partialCopy, now, now)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan context.Context, 2)
	e.runner.RegisterCopyHandler(func(ctx context.Context, id string, attempt int) error {
		started <- ctx
		<-ctx.Done()
		return ctx.Err()
	}, nil)
	ctx, cancel := context.WithCancel(e.ctx)
	var worker sync.WaitGroup
	worker.Go(func() { e.runner.Start(ctx) })
	defer func() { cancel(); worker.Wait() }()
	next := func(attempt int) context.Context {
		t.Helper()
		select {
		case ctx := <-started:
			if ctx.Value(ctxKeyAttempt) != attempt {
				t.Fatalf("attempt: %v", ctx.Value(ctxKeyAttempt))
			}
			return ctx
		case <-time.After(2 * time.Second):
			t.Fatalf("missing attempt %d", attempt)
			return nil
		}
	}
	first := next(6)
	row, err := e.runner.loadJobRow(e.ctx, "transfer")
	if err != nil {
		t.Fatal(err)
	}
	e.waitCondition("renewed running lease", 2*time.Second, func() bool {
		j, err := e.runner.loadJobRow(e.ctx, "transfer")
		return err == nil && j.Attempt == 6 && j.LeaseUntil != row.LeaseUntil && first.Err() == nil
	})
	if _, err = e.db.Exec(e.ctx, "UPDATE jobs SET lease_until='2020-01-01T00:00:00Z' WHERE id='transfer'"); err != nil {
		t.Fatal(err)
	}
	second := next(7)
	e.waitCondition("lost lease canceled old handler", time.Second, func() bool { return first.Err() != nil })
	if second.Err() != nil {
		t.Fatal("lost the new lease")
	}
	cancel()
	worker.Wait()
	j, err := e.runner.loadJobRow(e.ctx, "transfer")
	if err != nil || j.Attempt != 7 || j.Status != "queued" || j.Stage != "queued" || j.LeaseUntil != "" || j.Progress != 50 || j.ResultJSON != partialCopy {
		t.Fatalf("shutdown: %+v %v", j, err)
	}
}

func TestCopyDiscardIsAtomic(t *testing.T) {
	e := newJobsEnv(t)
	ctx := e.ctx
	id, err := e.runner.Enqueue(ctx, "usr-admin", "file_copy", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	reserve := func(op string, attempt int) {
		t.Helper()
		if err := e.db.WithTx(ctx, func(tx *db.Tx) error {
			if err := auth.ReserveQuotaTx(ctx, tx, "usr-admin", op, 100); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO copy_plans(job_id,plan_json,operation_id) VALUES(?,'{}',?)
				ON CONFLICT(job_id) DO UPDATE SET operation_id=excluded.operation_id`, id, op); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO copy_stages(job_id,attempt,position,policy_id,storage_key,object_json)
				VALUES(?,?,0,'pol-local',?,'{}')`, id, attempt, op)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(status string, reserved, live int) {
		t.Helper()
		var got string
		var bytes, objects int
		err := e.db.QueryRow(ctx, `SELECT j.status,u.quota_reserved_bytes,
			(SELECT COUNT(*) FROM copy_stages WHERE job_id=j.id AND discarded=0)
			FROM jobs j JOIN users u ON u.id=j.user_id WHERE j.id=?`, id).Scan(&got, &bytes, &objects)
		if err != nil || got != status || bytes != reserved || objects != live {
			t.Fatalf("status=%s reserved=%d live=%d err=%v", got, bytes, objects, err)
		}
	}
	reserve("initial", 1)
	e.control(id, "pause", "usr-admin", domain.RoleAdmin, 200)
	check("paused", 100, 1)
	e.control(id, "retry", "usr-admin", domain.RoleAdmin, 200)
	// Fail the last part of discard after the quota update.
	exec(`CREATE TRIGGER block_discard BEFORE UPDATE OF discarded ON copy_stages BEGIN SELECT RAISE(ABORT,'discard failed'); END`)
	e.control(id, "cancel", "usr-admin", domain.RoleAdmin, 500)
	check("queued", 100, 1)
	exec("DROP TRIGGER block_discard")
	e.control(id, "cancel", "usr-admin", domain.RoleAdmin, 200)
	check("canceled", 0, 0)
	e.control(id, "retry", "usr-admin", domain.RoleAdmin, 200)
	reserve("new", 2)
	exec("UPDATE jobs SET status='running',attempt=2,lease_until=? WHERE id=?", time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano), id)
	e.runner.finishCopy(ctx, ctx, &jobRow{ID: id, Attempt: 1}, errors.New("late failure"))
	check("running", 100, 1)
	e.runner.finishCopy(ctx, ctx, &jobRow{ID: id, Attempt: 2}, errors.New("current failure"))
	check("failed", 0, 0)
}

func TestCopySlotsAndCleanup(t *testing.T) {
	t.Parallel()
	e := newJobsEnv(t)
	cleanup := make(chan struct{}, 1)
	unblock := make(chan struct{})
	e.runner.RegisterCopyHandler(func(ctx context.Context, _ string, _ int) error {
		<-ctx.Done()
		return ctx.Err()
	}, func(ctx context.Context) error {
		cleanup <- struct{}{}
		select {
		case <-unblock:
		case <-ctx.Done():
		}
		return nil
	})
	// Fill a whole claim window with leases held by other workers first.
	lease := time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)
	for i := 0; i < 50; i++ {
		if _, err := e.db.Exec(e.ctx, `INSERT INTO jobs(id,user_id,kind,status,lease_until,created_at,updated_at)
			VALUES(?,'other','file_copy','running',?,'2020-01-01T00:00:00Z',?)`, fmt.Sprint(i), lease, domain.NowUTC()); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 60; i++ {
		if _, err := e.runner.Enqueue(e.ctx, "owner", []string{"file_copy", "share_save"}[i%2], nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	e.startWorker()
	select {
	case <-cleanup:
	case <-time.After(2 * time.Second):
		t.Fatal("startup cleanup missing")
	}
	for _, kind := range []string{"maintenance", "offline_download"} {
		e.runner.RegisterHandler(kind, func(context.Context, map[string]any) error { return nil })
		id, err := e.runner.Enqueue(e.ctx, "owner", kind, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		e.waitStatus(id, "succeeded", 2*time.Second)
	}
	var n int
	if err := e.db.QueryRow(e.ctx, "SELECT COUNT(*) FROM jobs WHERE status='running' AND user_id='owner'").Scan(&n); err != nil || n != 2 {
		t.Fatalf("concurrent transfers=%d, err=%v", n, err)
	}
	close(unblock)
	select {
	case <-cleanup:
	case <-time.After(7 * time.Second):
		t.Fatal("periodic cleanup missing")
	}
}

func TestCopySplitWorkerAndStream(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "jobs.db")
	open := func() *db.DB {
		t.Helper()
		d, err := db.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		return d
	}
	api, workerDB := open(), open()
	if err := api.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	worker := NewRunner(workerDB, nil, nil)
	worker.PollInterval = 50 * time.Millisecond
	worker.LeaseDuration = 900 * time.Millisecond
	stopped := make(chan int, 2)
	worker.RegisterCopyHandler(func(ctx context.Context, id string, attempt int) error {
		if err := db.Changed(workerDB.Exec(ctx, `UPDATE jobs SET stage='copy',progress=50,result_json=?,updated_at=? WHERE id=? AND status='running' AND attempt=?`, partialCopy, domain.NowUTC(), id, attempt)); err != nil {
			return err
		}
		worker.NotifyChange(ctx, id, false)
		<-ctx.Done()
		stopped <- attempt
		return ctx.Err()
	}, nil)
	var streams []*bufio.Scanner
	var e *jobsEnv
	for _, role := range []string{"api", "all"} {
		r := NewRunner(api, nil, nil)
		r.ConfigureOffline(&config.Config{Role: role}, nil, nil)
		e = &jobsEnv{t: t, runner: r, db: api, ctx: t.Context(), mux: http.NewServeMux()}
		r.RegisterRoutes(e.mux, &fakeAuth{})
		srv := httptest.NewServer(e.mux)
		defer srv.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/jobs/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Test-User", "owner")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() && !strings.HasPrefix(sc.Text(), "data: ") {
		}
		if sc.Text() != "data: []" {
			t.Fatalf("%s snapshot: %s, %v", role, sc.Text(), sc.Err())
		}
		streams = append(streams, sc)
	}
	var id string
	payload := map[string]any{"name": "photos", "parent_id": "root", "total_files": 2, "total_bytes": "10"}
	if err := api.WithTx(t.Context(), func(tx *db.Tx) error {
		var err error
		id, err = worker.EnqueueTx(t.Context(), tx, "owner", "file_copy", payload, "req")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { worker.Start(ctx) })
	defer func() { cancel(); wg.Wait() }()
	awaitProgress := func(attempt int) {
		t.Helper()
		for i, sc := range streams {
			var dto domain.JobDTO
			for sc.Scan() {
				if line, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
					dto = domain.JobDTO{}
					if err := json.Unmarshal([]byte(line), &dto); err != nil {
						t.Fatal(err)
					}
					if dto.ID == id && dto.Attempt == attempt && dto.Stage == "copy" {
						break
					}
				}
			}
			if dto.ID != id || dto.Stage != "copy" || dto.Attempt != attempt || dto.Payload["name"] != "photos" || dto.Result["copied_bytes"] != "5" {
				t.Fatalf("stream %d: %+v, %v", i, dto, sc.Err())
			}
		}
	}
	for i, action := range []string{"pause", "cancel"} {
		awaitProgress(i + 1)
		e.control(id, action, "owner", domain.RoleUser, 200)
		select {
		case attempt := <-stopped:
			if attempt != i+1 {
				t.Fatalf("stopped %d", attempt)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not stop remote handler", action)
		}
		if action == "pause" {
			e.control(id, "retry", "owner", domain.RoleUser, 200)
		}
	}
}

func TestTransferPagesAndVisibility(t *testing.T) {
	e := newJobsEnv(t)
	now := domain.NowUTC()
	for i, row := range []struct{ kind, status, owner string }{
		{"file_copy", "paused", "owner"}, {"share_save", "running", "owner"}, {"file_copy", "canceled", "owner"},
		{"share_save", "succeeded", "owner"}, {"offline_download", "running", "owner"}, {"file_copy", "running", "other"},
	} {
		if _, err := e.db.Exec(e.ctx, `INSERT INTO jobs(id,user_id,kind,status,created_at,updated_at,payload_json,result_json)
			VALUES(?,?,?,?,?,?,'{"name":"private"}','{"completed_files":1,"total_files":1,"copied_bytes":"12","total_bytes":"12","node_id":"saved","parent_id":"root","display_name":"private"}')`,
			fmt.Sprint(i), row.owner, row.kind, row.status, now, now); err != nil {
			t.Fatal(err)
		}
	}
	var p jobPage
	decodeEnvelope(t, e.doReq("GET", "/api/v1/jobs?page=2&limit=1&transfers=1&filter=active&all=true", nil, "owner", domain.RoleUser), &p)
	if len(p.Items) != 1 || p.Items[0].ID != "0" || p.Total != 2 || p.Counts["all"] != 4 || p.Counts["active"] != 2 || p.Counts["completed"] != 1 || p.Counts["failed"] != 1 {
		t.Fatalf("filtered page: %+v", p)
	}
	var all []domain.JobDTO
	decodeEnvelope(t, e.doReq("GET", "/api/v1/jobs?transfers=1&all=true", nil, "other", domain.RoleOperator), &all)
	if len(all) != 5 || all[0].Payload["name"] != "private" || all[1].Payload != nil || len(all[1].Result) != 4 || all[1].Result["total_bytes"] != "12" {
		t.Fatalf("operator view: %+v", all)
	}
}
