package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
)

const copyKinds = "('file_copy','share_save')"

func isCopyJob(kind string) bool {
	return kind == "file_copy" || kind == "share_save"
}

// RegisterCopyHandler binds both transfer kinds. The handler publishes the new
// root and the successful job result in the same transaction.
func (r *Runner) RegisterCopyHandler(fn func(context.Context, string, int) error, cleanup func(context.Context) error) {
	handle := func(ctx context.Context, _ map[string]any) error {
		return fn(ctx, ctx.Value(ctxKeyJobID).(string), ctx.Value(ctxKeyAttempt).(int))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers["file_copy"] = handle
	r.handlers["share_save"] = handle
	r.copyCleanup = cleanup
}

// Poll for controls independently of the renewal cadence. The local deadline
// also stops object I/O if a database call stalls past the end of the lease.
func (r *Runner) watchCopy(ctx context.Context, cancel context.CancelFunc, job *jobRow) func() {
	lease := job.LeaseUntil
	expires, _ := parseTimeStr(lease)
	deadline := time.AfterFunc(time.Until(expires), cancel)
	check := func() error {
		var current string
		err := r.db.QueryRow(ctx, `SELECT lease_until FROM jobs WHERE id=? AND status='running' AND attempt=?`,
			job.ID, job.Attempt).Scan(&current)
		if err != nil || current != lease || !time.Now().Before(expires) {
			return context.Canceled
		}
		if time.Until(expires) > 2*r.leaseDuration()/3 {
			return nil
		}
		next := time.Now().UTC().Add(r.leaseDuration())
		value := next.Format(time.RFC3339Nano)
		if err := db.Changed(r.db.Exec(ctx, `UPDATE jobs SET lease_until=?
			WHERE id=? AND status='running' AND attempt=? AND lease_until=?`,
			value, job.ID, job.Attempt, lease)); err != nil {
			return err
		}
		lease, expires = value, next
		deadline.Reset(time.Until(next))
		r.recordJobLease(ctx, job.ID, r.leaseDuration())
		return nil
	}
	if check() != nil {
		cancel()
		return func() { deadline.Stop() }
	}
	ctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer deadline.Stop()
		tick := time.NewTicker(min(time.Second, r.leaseDuration()/3))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if check() != nil {
					cancel()
					return
				}
			}
		}
	}()
	return func() { stop(); <-done }
}

func (r *Runner) finishCopy(parent, ctx context.Context, job *jobRow, err error) {
	status, code, message := domain.JobFailed, "JOB_FAILED", "文件复制失败"
	switch {
	case parent.Err() != nil:
		status, code, message = domain.JobQueued, "", ""
	case err == nil || ctx.Err() != nil:
		// The handler committed success, or this attempt no longer owns the job.
		return
	default:
		var apiErr *domain.APIError
		if errors.As(err, &apiErr) {
			code, message = apiErr.Code, SanitizeJobErrorMessage(apiErr.Message)
		}
	}
	ctx = context.WithoutCancel(parent)
	var changed bool
	updateErr := r.db.WithTx(ctx, func(tx *db.Tx) error {
		now := domain.NowUTC()
		res, err := tx.Exec(ctx, `UPDATE jobs SET status=?,stage=?,error_code=?,error_message=?,lease_until=NULL,updated_at=?
			WHERE id=? AND status='running' AND attempt=? AND REPLACE(lease_until,'Z','')>REPLACE(?,'Z','')`,
			status, status, code, message, now, job.ID, job.Attempt, now)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		changed = true
		if status == domain.JobFailed {
			return files.DiscardCopyTx(ctx, tx, job.ID)
		}
		return nil
	})
	if updateErr != nil {
		r.logger.Error("copy status update failed", "job_id", job.ID)
	} else if changed {
		r.broadcastJob(ctx, job.ID)
	}
}
