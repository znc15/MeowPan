package files

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// Keep execution under test control so a driver can interrupt a specific write.
type copyTestQueue struct{ fakeJobs }

func (*copyTestQueue) RegisterHandler(string, func(context.Context, map[string]any) error) {}
func (*copyTestQueue) NotifyChange(context.Context, string, bool)                          {}
func (*copyTestQueue) EnqueueTx(ctx context.Context, tx *db.Tx, uid, kind string, payload map[string]any, request string) (string, error) {
	id := newID("job")
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	now := nowString()
	_, err = tx.Exec(ctx, `INSERT INTO jobs(id,user_id,kind,status,payload_json,created_at,updated_at) VALUES(?,?,?,'queued',?,?,?)`, id, uid, kind, string(raw), now, now)
	return id, err
}

func submitCopy(t *testing.T, h *filesHarness, root string) string {
	t.Helper()
	h.service.jobs = &copyTestQueue{}
	r := h.do("POST", "/api/v1/files/"+root+"/copies?background=1", "usr-a", "", map[string]string{"If-Match": "1"})
	job := decodeData[map[string]string](t, versionStatus(t, r, 202))
	if job["job_id"] == "" || len(job) != 1 {
		t.Fatal("expected job ID")
	}
	return job["job_id"]
}

func TestBackgroundCopyResumesCheckpoints(t *testing.T) {
	h := versionHarness(t)
	root := h.createFolder("usr-a", "root", "Album")
	h.createMarkdown("usr-a", root.ID, "a", "one")
	h.createMarkdown("usr-a", root.ID, "b", "two")
	h.createMarkdown("usr-a", root.ID, "c", "three")
	job := submitCopy(t, h, root.ID)
	ctx := t.Context()
	claim := func() { versionExec(t, h, "UPDATE jobs SET status='running',attempt=attempt+1 WHERE id=?", job) }
	claim()
	calls := 0
	var keys []string
	h.reg.driver = copyHookDriver{h.driver, func(meta *domain.ObjectMeta) error {
		calls++
		keys = append(keys, meta.StorageKey)
		if calls == 2 {
			versionExec(t, h, "UPDATE jobs SET status='paused',lease_until=NULL WHERE id=?", job)
			// Model a remote write becoming visible after the first cleanup.
			if err := h.service.ReconcileCopies(ctx); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(h.driver.path(meta.StorageKey), []byte("two"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}}
	if err := h.service.RunCopyJob(ctx, job, 1); err == nil {
		t.Fatal("paused worker published output")
	}
	if err := h.service.ReconcileCopies(ctx); err != nil {
		t.Fatal(err)
	}
	var count, reserved, stages int
	err := h.db.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM nodes WHERE parent_id='root'),quota_reserved_bytes,
		(SELECT COUNT(*) FROM copy_stages) FROM users WHERE id='usr-a'`).Scan(&count, &reserved, &stages)
	if err != nil || count != 1 || reserved != 11 || stages != 1 {
		t.Fatalf("roots=%d reserved=%d stages=%d err=%v", count, reserved, stages, err)
	}
	if _, err = os.Stat(h.driver.path(keys[1])); !os.IsNotExist(err) {
		t.Fatal("unfinished write retained")
	}
	claim()
	if err = h.service.RunCopyJob(ctx, job, 1); err == nil {
		t.Fatal("superseded worker accepted")
	}
	if err = h.service.RunCopyJob(ctx, job, 2); err != nil {
		t.Fatal(err)
	}
	if calls != 4 {
		t.Fatal("checkpoint not reused", calls)
	}
	var status, raw string
	err = h.db.QueryRow(ctx, `SELECT status,result_json,(SELECT COUNT(*) FROM copy_stages),(SELECT COUNT(*) FROM copy_plans) FROM jobs WHERE id=?`, job).Scan(&status, &raw, &stages, &count)
	var result copyProgress
	if err != nil || status != "succeeded" || stages != 0 || count != 0 || json.Unmarshal([]byte(raw), &result) != nil || result.Completed != 3 || result.TotalFiles != 3 || result.Copied != 11 || result.Total != 11 || result.Name != "Album (副本)" || result.Node == "" || result.Parent != "root" {
		t.Fatal("missing receipt or leaked checkpoints", raw, err)
	}
	if err = h.db.QueryRow(ctx, "SELECT COUNT(*) FROM objects WHERE storage_key=?", keys[0]).Scan(&count); err != nil || count != 1 {
		t.Fatal("checkpoint not linked", count, err)
	}
	if err = h.service.RunCopyJob(ctx, job, 2); err == nil {
		t.Fatal("republished a completed task")
	}
	checkVersionQuota(t, h, 22)
}

func TestBackgroundCopyStaleSnapshot(t *testing.T) {
	h := versionHarness(t)
	ctx := t.Context()
	root := h.createFolder("usr-a", "root", "demo")
	child := h.createMarkdown("usr-a", root.ID, "readme", "draft")
	path := "/api/v1/files/" + root.ID + "/copies?background=1"
	versionStatus(t, h.do("POST", path, "usr-a", ""), 503)
	versionStatus(t, h.do("POST", path, "usr-a", "", map[string]string{"If-Match": "2"}), 412)
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=8 WHERE id='usr-a'")
	h.service.jobs = &copyTestQueue{}
	versionStatus(t, h.do("POST", path, "usr-a", ""), 409)
	checkVersionQuota(t, h, 5)
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=20 WHERE id='usr-a'")
	job := submitCopy(t, h, root.ID)
	versionExec(t, h, "UPDATE jobs SET status='running',attempt=1 WHERE id=?", job)
	var key string
	h.reg.driver = copyHookDriver{h.driver, func(m *domain.ObjectMeta) error {
		key = m.StorageKey
		versionExec(t, h, "UPDATE nodes SET version=version+1 WHERE id=?", child.ID)
		return nil
	}}
	var ae *domain.APIError
	err := h.service.RunCopyJob(ctx, job, 1)
	if !errors.As(err, &ae) || ae.Code != domain.CodeVersionConflict || key == "" {
		t.Fatal("stale child not detected", err)
	}
	if err = h.db.WithTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE jobs SET status='failed' WHERE id=?", job); err != nil {
			return err
		}
		return DiscardCopyTx(ctx, tx, job)
	}); err != nil {
		t.Fatal(err)
	}
	checkVersionQuota(t, h, 5)
	if err = h.service.ReconcileCopies(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(h.driver.path(key)); !os.IsNotExist(err) {
		t.Fatal("failed copy leaked")
	}
	var n int
	if err = h.db.QueryRow(ctx, "SELECT COUNT(*) FROM nodes WHERE owner_id='usr-a'").Scan(&n); err != nil || n != 2 {
		t.Fatal("partial output", n, err)
	}
	versionStatus(t, h.do("POST", "/api/v1/files/"+root.ID+"/copies?background=auto", "usr-a", ""), 201)
	checkVersionQuota(t, h, 10)
}
