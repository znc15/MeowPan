package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type ctxKey string

const ctxKeyJobID ctxKey = "job_id"
const ctxKeyAttempt ctxKey = "attempt"

// HandlerFunc executes a job payload. Returning an error requeues the job
// until max_attempts is reached, then marks it failed.
type HandlerFunc func(ctx context.Context, payload map[string]any) error

// Runner implements domain.JobEnqueuer plus a polling worker loop with short
// transaction claiming, leases, outbox publishing, and SSE notifications.
type Runner struct {
	offline     *offlineEngine
	copyCleanup func(context.Context) error
	db          *db.DB
	cache       *cache.Cache
	workerID    string
	storageReg  domain.StorageRegistry
	logger      *slog.Logger

	PollInterval  time.Duration
	LeaseDuration time.Duration
	SSEHeartbeat  time.Duration
	SweepInterval time.Duration

	mu       sync.RWMutex
	handlers map[string]HandlerFunc
	running  map[execution]context.CancelFunc

	subMu sync.Mutex
	subs  map[*subscriber]struct{}

	notify chan struct{}
}

var _ domain.JobEnqueuer = (*Runner)(nil)

type execution struct {
	id      string
	attempt int
}

type subscriber struct {
	userID string
	all    bool
	ch     chan domain.JobDTO
}

// NewRunner creates a job runner with built-in purge_objects and
// cleanup_expired_uploads handlers registered.
func NewRunner(database *db.DB, storageReg domain.StorageRegistry, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	r := &Runner{
		db:            database,
		workerID:      "wrk-" + uuid.NewString(),
		storageReg:    storageReg,
		logger:        logger,
		PollInterval:  100 * time.Millisecond,
		LeaseDuration: 60 * time.Second,
		SSEHeartbeat:  15 * time.Second,
		SweepInterval: 5 * time.Minute,
		handlers:      make(map[string]HandlerFunc),
		running:       make(map[execution]context.CancelFunc),
		subs:          make(map[*subscriber]struct{}),
		notify:        make(chan struct{}, 1),
	}
	r.RegisterHandler("purge_objects", r.handlePurgeObjects)
	r.RegisterHandler("cleanup_expired_uploads", r.handleCleanupExpiredUploads)
	return r
}

// UseCache attaches an optional Two-Tier Cache for live worker heartbeats and
// instant startup crash recovery when Redis is active.
func (r *Runner) UseCache(c *cache.Cache) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.cache = c
	r.mu.Unlock()
}

// WorkerID returns this runner's unique worker identifier.
func (r *Runner) WorkerID() string {
	if r == nil {
		return ""
	}
	return r.workerID
}

func (r *Runner) getCache() *cache.Cache {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	c := r.cache
	r.mu.RUnlock()
	if c != nil {
		return c
	}
	if r.db != nil {
		return r.db.Cache()
	}
	return nil
}

const (
	workerHeartbeatTTL      = 15 * time.Second
	workerHeartbeatInterval = 5 * time.Second
)

func workerHeartbeatKey(workerID string) string {
	return "worker:" + workerID
}

func jobLeaseKey(jobID string) string {
	return "joblease:" + jobID
}

func (r *Runner) heartbeatWorker(ctx context.Context) {
	if c := r.getCache(); c != nil {
		c.SetL2(ctx, workerHeartbeatKey(r.workerID), []byte("1"), workerHeartbeatTTL)
	}
}

func (r *Runner) clearWorkerHeartbeat() {
	if c := r.getCache(); c != nil {
		c.DeleteL2(context.Background(), workerHeartbeatKey(r.workerID))
	}
}

func (r *Runner) recordJobLease(ctx context.Context, jobID string, ttl time.Duration) {
	if jobID == "" || ttl <= 0 {
		return
	}
	if c := r.getCache(); c != nil {
		c.SetL2(ctx, jobLeaseKey(jobID), []byte(r.workerID), ttl)
	}
}

func (r *Runner) clearJobLease(ctx context.Context, jobID string) {
	if jobID == "" {
		return
	}
	if c := r.getCache(); c != nil {
		c.DeleteL2(ctx, jobLeaseKey(jobID))
	}
}

// reclaimOrphanedJobs inspects DB running jobs at startup when Redis is active
// and immediately releases leases owned by crashed workers whose heartbeat key
// is gone, preserving stage, progress, and result_json.
func (r *Runner) reclaimOrphanedJobs(ctx context.Context) {
	c := r.getCache()
	if c == nil || c.Backend() != "redis" {
		return
	}
	rows, err := r.db.Query(ctx, `SELECT id, kind, attempt, COALESCE(lease_until, '') FROM jobs WHERE status = 'running'`)
	if err != nil {
		return
	}
	type runningRef struct {
		id         string
		kind       string
		attempt    int
		leaseUntil string
	}
	var active []runningRef
	for rows.Next() {
		var item runningRef
		if err := rows.Scan(&item.id, &item.kind, &item.attempt, &item.leaseUntil); err == nil {
			active = append(active, item)
		}
	}
	_ = rows.Close()
	if len(active) == 0 {
		return
	}

	nowStr := domain.NowUTC()
	for _, item := range active {
		if ctx.Err() != nil {
			return
		}
		ownerBytes, found, ok := c.GetL2(ctx, jobLeaseKey(item.id))
		if !ok {
			// Redis unavailable: fail safe and fall back to DB lease_until expiry.
			return
		}
		if !found {
			continue
		}
		ownerID := string(ownerBytes)
		if ownerID == "" || ownerID == r.workerID {
			continue
		}
		_, alive, ok := c.GetL2(ctx, workerHeartbeatKey(ownerID))
		if !ok {
			return
		}
		if alive {
			continue
		}
		res, err := r.db.Exec(ctx, `
			UPDATE jobs
			SET status = 'queued',
			    lease_until = NULL,
			    attempt = CASE
			        WHEN kind IN ('file_copy', 'share_save', 'offline_download') THEN attempt
			        WHEN attempt > 0 THEN attempt - 1
			        ELSE 0
			    END,
			    error_code = '',
			    error_message = '',
			    updated_at = ?
			WHERE id = ? AND status = 'running' AND attempt = ? AND COALESCE(lease_until, '') = ?
		`, nowStr, item.id, item.attempt, item.leaseUntil)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 1 {
				c.DeleteL2(ctx, jobLeaseKey(item.id))
				r.signal()
			}
		}
	}
}

// RegisterHandler binds a job kind to a handler function.
func (r *Runner) RegisterHandler(kind string, fn func(ctx context.Context, payload map[string]any) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[kind] = fn
}

func (r *Runner) lookupHandler(kind string) HandlerFunc {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.handlers[kind]
}

func (r *Runner) signal() {
	select {
	case r.notify <- struct{}{}:
	default:
	}
}

// Enqueue inserts a queued job (and its outbox event) and wakes workers.
func (r *Runner) Enqueue(ctx context.Context, userID, kind string, payload map[string]any, requestID string) (string, error) {
	var id string
	err := r.db.WithTx(ctx, func(tx *db.Tx) error {
		var err error
		id, err = EnqueueTx(ctx, tx, userID, kind, payload, requestID)
		return err
	})
	if err == nil {
		r.signal()
		if kind == "offline_download" || isCopyJob(kind) {
			r.broadcastJob(ctx, id)
		}
	}
	return id, err
}

// EnqueueTx lets the caller commit private job state alongside the public payload.
// Call NotifyChange after the transaction commits.
func (r *Runner) EnqueueTx(ctx context.Context, tx *db.Tx, userID, kind string, payload map[string]any, requestID string) (string, error) {
	return EnqueueTx(ctx, tx, userID, kind, payload, requestID)
}

// EnqueueTx includes the job and its outbox notification in the caller's commit.
func EnqueueTx(ctx context.Context, tx *db.Tx, userID, kind string, payload map[string]any, requestID string) (string, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	jobID := "job-" + uuid.NewString()
	now := domain.NowUTC()
	if _, err := tx.Exec(ctx, `
			INSERT INTO jobs (id, user_id, kind, status, stage, attempt, max_attempts, lease_until, progress, payload_json, result_json, error_code, error_message, request_id, created_at, updated_at)
			VALUES (?, ?, ?, 'queued', 'queued', 0, 5, NULL, 0, ?, '{}', '', '', ?, ?, ?)
		`, jobID, userID, kind, string(raw), requestID, now, now); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `
			INSERT INTO outbox_events (id, event_type, aggregate_id, payload_json, published_at, created_at)
			VALUES (?, 'job.enqueued', ?, ?, NULL, ?)
		`, "evt-"+uuid.NewString(), jobID, string(raw), now)
	return jobID, err
}

// NotifyChange broadcasts a committed job change.
func (r *Runner) NotifyChange(ctx context.Context, id string, cancel bool) {
	if cancel {
		// A retry may already have started before the notification arrives.
		job, err := r.loadJobRow(context.WithoutCancel(ctx), id)
		if err != nil {
			return
		}
		if job.Status == domain.JobCanceled || job.Status == domain.JobPaused || job.Status == domain.JobFailed {
			r.mu.RLock()
			stop := r.running[execution{job.ID, job.Attempt}]
			r.mu.RUnlock()
			if stop != nil {
				stop()
			}
		}
		r.broadcast(job)
		return
	}
	r.signal()
	r.broadcastJob(ctx, id)
}

type jobRow struct {
	ID           string
	UserID       string
	Kind         string
	Status       string
	Stage        string
	Attempt      int
	MaxAttempts  int
	Progress     int
	LeaseUntil   string
	PayloadJSON  string
	ResultJSON   string
	ErrorCode    string
	ErrorMessage string
	RequestID    string
	CreatedAt    string
	UpdatedAt    string
}

const jobColumns = `id, user_id, kind, status, stage, attempt, max_attempts, progress,
	COALESCE(lease_until, ''), payload_json, result_json, error_code, error_message, request_id, created_at, updated_at`

func scanJob(scanner interface{ Scan(dest ...any) error }) (*jobRow, error) {
	var j jobRow
	err := scanner.Scan(&j.ID, &j.UserID, &j.Kind, &j.Status, &j.Stage, &j.Attempt, &j.MaxAttempts, &j.Progress,
		&j.LeaseUntil, &j.PayloadJSON, &j.ResultJSON, &j.ErrorCode, &j.ErrorMessage, &j.RequestID, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (j *jobRow) toDTO() domain.JobDTO {
	dto := domain.JobDTO{
		ID:           j.ID,
		UserID:       j.UserID,
		Kind:         j.Kind,
		Status:       j.Status,
		Stage:        j.Stage,
		Attempt:      j.Attempt,
		MaxAttempts:  j.MaxAttempts,
		Progress:     j.Progress,
		ErrorCode:    j.ErrorCode,
		ErrorMessage: SanitizeJobErrorMessage(j.ErrorMessage),
		RequestID:    j.RequestID,
		CreatedAt:    j.CreatedAt,
		UpdatedAt:    j.UpdatedAt,
	}
	if strings.TrimSpace(j.PayloadJSON) != "" {
		var p map[string]any
		if json.Unmarshal([]byte(j.PayloadJSON), &p) == nil {
			dto.Payload = db.RedactDetails(p)
		}
	}
	if strings.TrimSpace(j.ResultJSON) != "" {
		var res map[string]any
		if json.Unmarshal([]byte(j.ResultJSON), &res) == nil && len(res) > 0 {
			dto.Result = db.RedactDetails(res)
		}
	}
	return dto
}

func (r *Runner) loadJobRow(ctx context.Context, id string) (*jobRow, error) {
	row := r.db.QueryRow(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id)
	return scanJob(row)
}

func parseTimeStr(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// Start runs the worker loop until ctx is canceled.
func (r *Runner) Start(ctx context.Context) {
	if c := r.getCache(); c != nil && c.Backend() == "redis" {
		r.heartbeatWorker(ctx)
		// Clear worker heartbeat AFTER in-flight workers finish returning their leases.
		defer r.clearWorkerHeartbeat()
	}
	var workers sync.WaitGroup
	defer workers.Wait()
	if c := r.getCache(); c != nil && c.Backend() == "redis" {
		workers.Go(func() { runPeriodic(ctx, workerHeartbeatInterval, r.heartbeatWorker) })
		r.reclaimOrphanedJobs(ctx)
	}
	if r.offline != nil {
		// Slow peers must not delay pause/cancel cleanup, or vice versa.
		workers.Go(func() { runPeriodic(ctx, time.Minute, r.heartbeat) })
		workers.Go(func() { runPeriodic(ctx, 10*time.Second, r.reconcileOffline) })
		workers.Go(func() {
			if err := r.ManagedAria2().maybeAutoStart(ctx); err != nil && ctx.Err() == nil {
				r.logger.Warn("managed aria2 autostart failed", "error", err)
			}
		})
	}
	r.mu.RLock()
	cleanup := r.copyCleanup
	r.mu.RUnlock()
	if cleanup != nil {
		workers.Go(func() {
			runPeriodic(ctx, 5*time.Second, func(ctx context.Context) {
				if err := cleanup(ctx); err != nil && ctx.Err() == nil {
					r.logger.Warn("copy cleanup pending")
				}
			})
		})
	}
	downloads := make(chan struct{}, 2)
	copies := make(chan struct{}, 2)
	poll := r.PollInterval
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}
	sweepEvery := r.SweepInterval
	if sweepEvery <= 0 {
		sweepEvery = 5 * time.Minute
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	sweepTicker := time.NewTicker(sweepEvery)
	defer sweepTicker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		r.markOutboxPublished(ctx)
		for {
			if ctx.Err() != nil {
				return
			}
			job, err := r.claimNext(ctx, len(downloads) < cap(downloads), len(copies) < cap(copies))
			if err != nil {
				r.logger.Error("claim job failed", "error", err)
				break
			}
			if job == nil {
				break
			}
			var slots chan struct{}
			switch {
			case job.Kind == "offline_download":
				slots = downloads
			case isCopyJob(job.Kind):
				slots = copies
			}
			if slots != nil {
				slots <- struct{}{}
				workers.Go(func() {
					defer func() { <-slots; r.signal() }()
					r.executeJob(ctx, job)
					if job.Kind == "offline_download" && ctx.Err() == nil && r.offline != nil {
						if e := r.settleRun(ctx, job.ID); e != nil {
							r.logger.Warn("offline cleanup pending", "job", job.ID, "err", e)
						}
					}
				})
			} else {
				r.executeJob(ctx, job)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-sweepTicker.C:
			r.runSweep(ctx)
		case <-r.notify:
		}
	}
}

// runSweep periodically reclaims expired upload sessions and zero-ref objects.
func (r *Runner) runSweep(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if err := r.handleCleanupExpiredUploads(ctx, map[string]any{}); err != nil {
		r.logger.Warn("periodic upload cleanup failed", "error", err)
	}
	if err := r.handlePurgeObjects(ctx, map[string]any{}); err != nil {
		r.logger.Warn("periodic object purge failed")
	}
}

func (r *Runner) markOutboxPublished(ctx context.Context) {
	now := domain.NowUTC()
	_, _ = r.db.Exec(ctx, `UPDATE outbox_events SET published_at = ? WHERE published_at IS NULL`, now)
}

func (r *Runner) leaseDuration() time.Duration {
	if r.LeaseDuration <= 0 {
		return 60 * time.Second
	}
	return r.LeaseDuration
}

func (r *Runner) claimNext(ctx context.Context, allowDownloads, allowCopies bool) (*jobRow, error) {
	var claimed *jobRow
	err := r.db.WithTx(ctx, func(tx *db.Tx) error {
		filter := ""
		if !allowDownloads {
			filter = " AND kind <> 'offline_download'"
		}
		if !allowCopies {
			filter += " AND kind NOT IN " + copyKinds
		}
		// Apply lease and capacity filters before the limit: active transfers
		// held by other workers must not hide queued maintenance jobs.
		rows, err := tx.Query(ctx, `SELECT `+jobColumns+` FROM jobs
			WHERE (status='queued' OR (status='running' AND COALESCE(REPLACE(lease_until,'Z',''),'') <= REPLACE(?,'Z','')))`+
			filter+` ORDER BY created_at ASC, id ASC LIMIT 50`, domain.NowUTC())
		if err != nil {
			return err
		}
		var candidates []*jobRow
		for rows.Next() {
			j, scanErr := scanJob(rows)
			if scanErr != nil {
				_ = rows.Close()
				return scanErr
			}
			candidates = append(candidates, j)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()

		now := time.Now().UTC()
		nowStr := now.Format(time.RFC3339Nano)
		for _, c := range candidates {
			if c.Status == domain.JobRunning && c.Attempt >= c.MaxAttempts && c.Kind != "offline_download" && !isCopyJob(c.Kind) {
				_, err := tx.Exec(ctx, `
					UPDATE jobs SET status = 'failed', stage = 'failed', lease_until = NULL,
						error_code = 'LEASE_EXPIRED', error_message = '任务执行租约已过期', updated_at = ?
					WHERE id = ? AND status = 'running' AND attempt = ? AND updated_at = ? AND COALESCE(lease_until,'') = ?
				`, nowStr, c.ID, c.Attempt, c.UpdatedAt, c.LeaseUntil)
				if err != nil {
					return err
				}
				continue
			}
			nextStage := strings.TrimSpace(c.Stage)
			if nextStage == "" || nextStage == "queued" || nextStage == "failed" {
				nextStage = "running"
			}
			lease := now.Add(r.leaseDuration()).Format(time.RFC3339Nano)
			res, err := tx.Exec(ctx, `
				UPDATE jobs SET status = 'running', stage = ?, attempt = attempt + 1,
					lease_until = ?, updated_at = ?, error_code = '', error_message = ''
				WHERE id = ? AND status = ? AND attempt = ? AND updated_at = ? AND COALESCE(lease_until,'') = ?
			`, nextStage, lease, nowStr, c.ID, c.Status, c.Attempt, c.UpdatedAt, c.LeaseUntil)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				c.Status = domain.JobRunning
				c.Stage = nextStage
				c.Attempt++
				c.LeaseUntil = lease
				c.UpdatedAt = nowStr
				c.ErrorCode = ""
				c.ErrorMessage = ""
				claimed = c
				return nil
			}
		}
		return nil
	})
	if err == nil && claimed != nil {
		r.recordJobLease(ctx, claimed.ID, r.leaseDuration())
	}
	return claimed, err
}

func (r *Runner) executeJob(parent context.Context, job *jobRow) {
	ctx, cancel := context.WithCancel(parent)
	key := execution{job.ID, job.Attempt}
	r.mu.Lock()
	r.running[key] = cancel
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		delete(r.running, key)
		r.mu.Unlock()
	}()
	ctx = context.WithValue(ctx, ctxKeyJobID, job.ID)
	ctx = context.WithValue(ctx, ctxKeyAttempt, job.Attempt)
	ctx = context.WithValue(ctx, runnerCtxKey{}, r)

	var stopLease func()
	if isCopyJob(job.Kind) {
		defer r.watchCopy(ctx, cancel, job)()
		if ctx.Err() != nil {
			r.finishCopy(parent, ctx, job, ctx.Err())
			r.clearJobLease(context.WithoutCancel(parent), job.ID)
			return
		}
		r.broadcastJob(ctx, job.ID)
	} else {
		leaseCtx, cancelLease := context.WithCancel(ctx)
		leaseDone := make(chan struct{})
		go func() {
			defer close(leaseDone)
			interval := r.leaseDuration() / 3
			if interval < 10*time.Millisecond {
				interval = 10 * time.Millisecond
			}
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-leaseCtx.Done():
					return
				case <-ticker.C:
					leaseDur := r.leaseDuration()
					nextLease := time.Now().UTC().Add(leaseDur).Format(time.RFC3339Nano)
					res, uerr := r.db.Exec(leaseCtx, `
						UPDATE jobs SET lease_until = ?
						WHERE id = ? AND status = 'running' AND attempt = ?
					`, nextLease, job.ID, job.Attempt)
					if uerr != nil {
						continue
					}
					if n, _ := res.RowsAffected(); n == 0 {
						return
					}
					r.recordJobLease(leaseCtx, job.ID, leaseDur)
				}
			}
		}()
		var stopOnce sync.Once
		stopLease = func() {
			stopOnce.Do(func() {
				cancelLease()
				<-leaseDone
			})
		}
		defer stopLease()
	}
	payload := map[string]any{}
	if strings.TrimSpace(job.PayloadJSON) != "" {
		_ = json.Unmarshal([]byte(job.PayloadJSON), &payload)
	}
	handler := r.lookupHandler(job.Kind)
	var err error
	if handler == nil {
		err = fmt.Errorf("未知任务类型: %s", job.Kind)
	} else {
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					err = fmt.Errorf("任务执行异常")
				}
			}()
			err = handler(ctx, payload)
		}()
	}

	if stopLease != nil {
		stopLease()
	}

	if isCopyJob(job.Kind) {
		r.finishCopy(parent, ctx, job, err)
		r.clearJobLease(context.WithoutCancel(parent), job.ID)
		return
	}
	if parent.Err() != nil {
		bgCtx := context.WithoutCancel(parent)
		if job.Kind == "offline_download" {
			_, _ = r.db.Exec(bgCtx, `
				UPDATE jobs
				SET status = 'queued', lease_until = NULL, error_code = '', error_message = '', updated_at = ?
				WHERE id = ? AND status = 'running' AND attempt = ?
			`, domain.NowUTC(), job.ID, job.Attempt)
		} else {
			_, _ = r.db.Exec(bgCtx, `
				UPDATE jobs
				SET status = 'queued',
				    lease_until = NULL,
				    attempt = CASE WHEN attempt > 0 THEN attempt - 1 ELSE 0 END,
				    error_code = '',
				    error_message = '',
				    updated_at = ?
				WHERE id = ? AND status = 'running' AND attempt = ?
			`, domain.NowUTC(), job.ID, job.Attempt)
		}
		r.clearJobLease(bgCtx, job.ID)
		return
	}
	nowStr := domain.NowUTC()
	if err == nil {
		res, uerr := r.db.Exec(ctx, `
			UPDATE jobs SET status = 'succeeded', stage = 'completed', progress = 100,
				lease_until = NULL, error_code = '', error_message = '', updated_at = ?
			WHERE id = ? AND status = 'running' AND attempt = ?
		`, nowStr, job.ID, job.Attempt)
		if uerr != nil {
			r.logger.Error("update job succeeded failed", "job_id", job.ID, "error", uerr)
		} else if n, _ := res.RowsAffected(); n == 1 {
			r.broadcastJob(ctx, job.ID)
		}
		r.clearJobLease(context.WithoutCancel(ctx), job.ID)
		r.markOutboxPublished(context.WithoutCancel(ctx))
		return
	}

	// Canceled/reclaimed jobs must not be overwritten by a late error/result.
	msg := SanitizeJobErrorMessage(err.Error())
	if job.Attempt < job.MaxAttempts && job.Kind != "offline_download" {
		res, uerr := r.db.Exec(context.WithoutCancel(ctx), `
			UPDATE jobs SET status = 'queued', stage = 'failed', lease_until = NULL,
				error_code = 'JOB_FAILED', error_message = ?, updated_at = ?
			WHERE id = ? AND status = 'running' AND attempt = ?
		`, msg, domain.NowUTC(), job.ID, job.Attempt)
		if uerr == nil {
			if n, _ := res.RowsAffected(); n == 1 {
				r.broadcastJob(context.WithoutCancel(ctx), job.ID)
				r.signal()
			}
		}
		r.clearJobLease(context.WithoutCancel(ctx), job.ID)
		return
	}
	res, uerr := r.db.Exec(context.WithoutCancel(ctx), `
		UPDATE jobs SET status = 'failed', stage = CASE WHEN kind='offline_download' THEN stage ELSE 'failed' END, lease_until = NULL,
			error_code = 'JOB_FAILED', error_message = ?, updated_at = ?
		WHERE id = ? AND status = 'running' AND attempt = ?
	`, msg, domain.NowUTC(), job.ID, job.Attempt)
	if uerr == nil {
		if n, _ := res.RowsAffected(); n == 1 {
			r.broadcastJob(context.WithoutCancel(ctx), job.ID)
		}
	}
	r.clearJobLease(context.WithoutCancel(ctx), job.ID)
}

var (
	jobErrCredentialRe = regexp.MustCompile(`(?i)(password|passwd|cookie|session[_-]?token|secret[_-]?(access[_-]?)?key|access[_-]?key(_id)?|api[_-]?key|extract[_-]?code|authorization|client[_-]?secret|refresh[_-]?token|access[_-]?token|signature)["']?\s*[:=]`)
	jobErrBearerRe     = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	jobErrSecretRe     = regexp.MustCompile(`(?i)\b(password|cookie|secret_key|access_key|extract_code|access_token|refresh_token|id_token|client_secret|token|code|state|verifier|signature|sig)=([^&\s"'<>]+)`)
	jobErrWinPathRe    = regexp.MustCompile(`[A-Za-z]:\\[^\s"'<>]+`)
	jobErrUnixPath     = regexp.MustCompile(`(^|[\s("'])/[^\s"'<>]+`)
)

// SanitizeJobErrorMessage keeps a bounded, operator-safe error summary without
// raw filesystem paths or upstream credential material.
func SanitizeJobErrorMessage(raw string) string {
	msg := strings.TrimSpace(raw)
	msg = jobErrBearerRe.ReplaceAllString(msg, "Bearer [redacted]")
	msg = jobErrSecretRe.ReplaceAllString(msg, "$1=[redacted]")
	msg = jobErrWinPathRe.ReplaceAllString(msg, "[path]")
	msg = jobErrUnixPath.ReplaceAllString(msg, "$1[path]")
	if loc := jobErrCredentialRe.FindStringIndex(msg); loc != nil {
		msg = msg[:loc[0]] + "[redacted]"
	}
	runes := []rune(msg)
	if len(runes) > 500 {
		msg = string(runes[:500])
	}
	return msg
}

// UpdateProgress updates stage/progress for the currently executing job.
func UpdateProgress(ctx context.Context, stage string, progress int) error {
	return updateProgress(ctx, stage, progress, nil)
}

// Commit bytes and stage together so a subscriber never sees a mixed snapshot.
func updateProgress(ctx context.Context, stage string, progress int, result *OfflineExecution) error {
	r, ok := ctx.Value(runnerCtxKey{}).(*Runner)
	if !ok || r == nil {
		return nil
	}
	jobID, _ := ctx.Value(ctxKeyJobID).(string)
	if jobID == "" {
		return nil
	}
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	attempt, _ := ctx.Value(ctxKeyAttempt).(int)
	var raw any
	if result != nil {
		b, err := json.Marshal(result)
		if err != nil {
			return err
		}
		raw = string(b)
	}
	err := db.Changed(r.db.Exec(ctx, `UPDATE jobs SET stage=?,progress=?,result_json=COALESCE(?, result_json),updated_at=? WHERE id=? AND status='running' AND attempt=?`, stage, progress, raw, domain.NowUTC(), jobID, attempt))
	if err == nil {
		r.broadcastJob(ctx, jobID)
	}
	return err
}

type runnerCtxKey struct{}

func (r *Runner) broadcastJob(ctx context.Context, jobID string) {
	r.subMu.Lock()
	listening := len(r.subs) > 0
	r.subMu.Unlock()
	if !listening {
		return
	}
	job, err := r.loadJobRow(ctx, jobID)
	if err != nil {
		return
	}
	r.broadcast(job)
}

func (r *Runner) broadcast(job *jobRow) {
	dto := job.toDTO()
	r.subMu.Lock()
	defer r.subMu.Unlock()
	for sub := range r.subs {
		if sub.all || sub.userID == job.UserID {
			select {
			case sub.ch <- dto:
			default:
			}
		}
	}
}

func (r *Runner) subscribe(sub *subscriber) {
	r.subMu.Lock()
	r.subs[sub] = struct{}{}
	r.subMu.Unlock()
}

func (r *Runner) unsubscribe(sub *subscriber) {
	r.subMu.Lock()
	delete(r.subs, sub)
	r.subMu.Unlock()
}
