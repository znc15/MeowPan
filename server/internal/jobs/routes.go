package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (r *Runner) requireAuth(authSvc domain.AuthService, h http.HandlerFunc) http.Handler {
	if authSvc == nil {
		return h
	}
	return authSvc.RequireAuth(h)
}

func (r *Runner) requireCSRF(authSvc domain.AuthService, h http.HandlerFunc) http.Handler {
	if authSvc == nil {
		return h
	}
	return authSvc.RequireAuth(authSvc.RequireCSRF(h))
}

// RegisterRoutes registers job list, retry, cancel, and SSE stream endpoints.
func (r *Runner) RegisterRoutes(mux *http.ServeMux, authSvc domain.AuthService) {
	admin := func(status int, fn func(*http.Request) (any, error)) http.Handler {
		return r.requireCSRF(authSvc, httpwrap.Endpoint(status, func(req *http.Request) (any, error) {
			p := domain.PrincipalFromContext(req.Context())
			if p == nil || p.Role != domain.RoleAdmin {
				return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "仅管理员可管理下载节点", false)
			}
			if r.offline == nil {
				return nil, domain.NewAPIError(503, domain.CodeStorageUnavailable, "下载服务未配置", false)
			}
			return fn(req)
		}))
	}
	mux.Handle("GET /api/v1/admin/offline-nodes", admin(200, r.adminNodes))
	mux.Handle("POST /api/v1/admin/offline-nodes", admin(201, r.saveNode))
	mux.Handle("PUT /api/v1/admin/offline-nodes/{id}", admin(200, r.saveNode))
	mux.Handle("DELETE /api/v1/admin/offline-nodes/{id}", admin(204, r.deleteNode))
	mux.Handle("POST /api/v1/admin/offline-nodes/{id}/probe", admin(200, r.probeNode))
	mux.Handle("GET /api/v1/jobs/offline-nodes", r.requireAuth(authSvc, httpwrap.Endpoint(200, r.listOfflineNodes)))
	mux.Handle("POST /api/v1/jobs/{id}/pause", r.requireCSRF(authSvc, httpwrap.Endpoint(200, r.pauseJob)))
	mux.Handle("POST /api/v1/jobs/offline", r.requireCSRF(authSvc, httpwrap.Endpoint(201, r.createOffline)))
	mux.Handle("GET /api/v1/jobs", r.requireAuth(authSvc, r.handleListJobs))
	mux.Handle("POST /api/v1/jobs/{id}/retry", r.requireCSRF(authSvc, r.handleRetryJob))
	mux.Handle("POST /api/v1/jobs/{id}/cancel", r.requireCSRF(authSvc, r.handleCancelJob))
	mux.Handle("GET /api/v1/jobs/stream", r.requireAuth(authSvc, r.handleStreamJobs))
}

func jobScope(principal *domain.Principal, all bool) (where string, args []any, includeOthers bool) {
	if all && (principal.Role == domain.RoleAdmin || principal.Role == domain.RoleOperator) {
		return " WHERE 1=1", nil, true
	}
	return " WHERE user_id = ?", []any{principal.UserID}, false
}

const jobOrder = " ORDER BY created_at DESC, id DESC"

func (r *Runner) queryJobs(ctx context.Context, clause string, args ...any) ([]domain.JobDTO, error) {
	rows, err := r.db.Query(ctx, `SELECT `+jobColumns+` FROM jobs`+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.JobDTO, 0)
	for rows.Next() {
		j, scanErr := scanJob(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, j.toDTO())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

type jobPage struct {
	Items      []domain.JobDTO `json:"items"`
	Total      int             `json:"total"`
	Page       int             `json:"page"`
	Limit      int             `json:"limit"`
	TotalPages int             `json:"total_pages"`
	Counts     map[string]int  `json:"counts"`
}

func (r *Runner) listJobPage(req *http.Request, scope string, args []any) (jobPage, error) {
	ctx, params := req.Context(), req.URL.Query()
	p := jobPage{Page: 1, Limit: 10}
	for key, dst := range map[string]*int{"page": &p.Page, "limit": &p.Limit} {
		if params.Has(key) {
			n, err := strconv.ParseInt(params.Get(key), 10, 32)
			if err != nil || n < 1 {
				return p, domain.NewAPIError(400, domain.CodeInvalidArgument, key+" 必须为正整数", false)
			}
			*dst = int(n)
		}
	}
	p.Limit = min(p.Limit, 100)
	const (
		active    = "status IN ('queued','running','paused')"
		completed = "status = 'succeeded'"
		failed    = "status IN ('failed','canceled')"
	)
	filter := params.Get("filter")
	if !params.Has("filter") {
		filter = "all"
	}
	condition, ok := map[string]string{"all": "", "active": active, "completed": completed, "failed": failed}[filter]
	if !ok {
		return p, domain.NewAPIError(400, domain.CodeInvalidArgument, "任务筛选条件无效", false)
	}
	var total, pending, done, unsuccessful int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE `+active+`),
		COUNT(*) FILTER (WHERE `+completed+`), COUNT(*) FILTER (WHERE `+failed+`) FROM jobs`+scope, args...).
		Scan(&total, &pending, &done, &unsuccessful)
	if err != nil {
		return p, err
	}
	p.Counts = map[string]int{"all": total, "active": pending, "completed": done, "failed": unsuccessful}
	p.Total = p.Counts[filter]
	p.TotalPages = (p.Total + p.Limit - 1) / p.Limit
	p.Page = min(p.Page, max(1, p.TotalPages))
	if condition != "" {
		scope += " AND " + condition
	}
	p.Items, err = r.queryJobs(ctx, scope+jobOrder+" LIMIT ? OFFSET ?", append(args, p.Limit, (p.Page-1)*p.Limit)...)
	return p, err
}

func (r *Runner) handleListJobs(w http.ResponseWriter, req *http.Request) {
	principal := domain.PrincipalFromContext(req.Context())
	if principal == nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "请先登录", false))
		return
	}
	params := req.URL.Query()
	scope, args, _ := jobScope(principal, params.Get("all") == "true")
	var list any
	var err error
	if params.Has("page") || params.Has("limit") || params.Has("filter") {
		list, err = r.listJobPage(req, scope, args)
	} else {
		list, err = r.queryJobs(req.Context(), scope+jobOrder+" LIMIT 200", args...)
	}
	if err != nil {
		var apiErr *domain.APIError
		if errors.As(err, &apiErr) {
			httpwrap.WriteError(w, req, apiErr)
			return
		}
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取任务列表失败", true))
		return
	}
	httpwrap.WriteJSON(w, req, http.StatusOK, list)
}

func (r *Runner) canAccessJob(principal *domain.Principal, job *jobRow) bool {
	if principal == nil || job == nil {
		return false
	}
	if job.UserID == principal.UserID {
		return true
	}
	return principal.Role == domain.RoleAdmin
}

func (r *Runner) pauseJob(req *http.Request) (any, error) {
	ctx := req.Context()
	j, e := r.loadJobRow(ctx, req.PathValue("id"))
	if e != nil {
		return nil, e
	}
	if !r.canAccessJob(domain.PrincipalFromContext(ctx), j) {
		return nil, sql.ErrNoRows
	}
	if j.Kind != "offline_download" {
		return nil, invalidOffline("该任务不支持暂停")
	}
	if e = db.Changed(r.db.Exec(ctx, "UPDATE jobs SET status='paused',lease_until=NULL,updated_at=? WHERE id=? AND status IN ('queued','running')", domain.NowUTC(), j.ID)); e != nil {
		return nil, e
	}
	r.NotifyChange(ctx, j.ID, true)
	j, e = r.loadJobRow(ctx, j.ID)
	if e != nil {
		return nil, e
	}
	return j.toDTO(), nil
}

func (r *Runner) handleRetryJob(w http.ResponseWriter, req *http.Request) {
	principal := domain.PrincipalFromContext(req.Context())
	if principal == nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "请先登录", false))
		return
	}
	jobID := req.PathValue("id")
	job, err := r.loadJobRow(req.Context(), jobID)
	if err == sql.ErrNoRows {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "任务不存在", false))
		return
	}
	if err != nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取任务失败", true))
		return
	}
	if principal.Role == domain.RoleOperator && (job.Kind != "offline_download" || job.UserID != principal.UserID) {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权限执行此操作", false))
		return
	}
	if !r.canAccessJob(principal, job) {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "任务不存在", false))
		return
	}
	switch job.Status {
	case domain.JobFailed, domain.JobCanceled, domain.JobPaused:
	default:
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "当前任务状态不可重试", false))
		return
	}
	// Return the requeue transition even if a worker claims the job as soon
	// as the transaction commits.
	var updated *jobRow
	err = r.db.WithTx(req.Context(), func(tx *db.Tx) error {
		var scanErr error
		updated, scanErr = scanJob(tx.QueryRow(req.Context(), `
			UPDATE jobs SET status = 'queued', stage = 'queued', attempt = CASE WHEN kind='offline_download' THEN attempt ELSE 0 END, progress = 0,
				lease_until = NULL, error_code = '', error_message = '', updated_at = ?
			WHERE id = ? AND status = ? RETURNING `+jobColumns, domain.NowUTC(), job.ID, job.Status))
		return scanErr
	})
	if err == sql.ErrNoRows {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "任务状态已变更，请刷新后重试", false))
		return
	}
	if err != nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "重试任务失败", true))
		return
	}
	r.broadcastJob(req.Context(), job.ID)
	r.signal()
	httpwrap.WriteJSON(w, req, http.StatusOK, updated.toDTO())
}

func (r *Runner) handleCancelJob(w http.ResponseWriter, req *http.Request) {
	principal := domain.PrincipalFromContext(req.Context())
	if principal == nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "请先登录", false))
		return
	}
	jobID := req.PathValue("id")
	job, err := r.loadJobRow(req.Context(), jobID)
	if err == sql.ErrNoRows {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "任务不存在", false))
		return
	}
	if err != nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取任务失败", true))
		return
	}
	if principal.Role == domain.RoleOperator && (job.Kind != "offline_download" || job.UserID != principal.UserID) {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权限执行此操作", false))
		return
	}
	if !r.canAccessJob(principal, job) {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "任务不存在", false))
		return
	}
	switch job.Status {
	case domain.JobQueued, domain.JobRunning, domain.JobPaused:
	default:
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "当前任务状态不可取消", false))
		return
	}
	nowStr := domain.NowUTC()
	res, err := r.db.Exec(req.Context(), `
		UPDATE jobs SET status = 'canceled', stage = 'canceled', lease_until = NULL, updated_at = ?
		WHERE id = ? AND status IN ('queued', 'running', 'paused')
	`, nowStr, job.ID)
	if err != nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "取消任务失败", true))
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "任务状态已变更，请刷新后重试", false))
		return
	}
	// Cancel any in-flight handler context; late results are discarded by the status guard.
	r.cancelRunning(job.ID)
	updated, err := r.loadJobRow(req.Context(), job.ID)
	if err != nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取任务失败", true))
		return
	}
	r.broadcastJob(req.Context(), job.ID)
	httpwrap.WriteJSON(w, req, http.StatusOK, updated.toDTO())
}

func (r *Runner) handleStreamJobs(w http.ResponseWriter, req *http.Request) {
	principal := domain.PrincipalFromContext(req.Context())
	if principal == nil {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "请先登录", false))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpwrap.WriteError(w, req, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "流式响应不受支持", false))
		return
	}
	scope, args, all := jobScope(principal, req.URL.Query().Get("all") == "true")

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	sub := &subscriber{userID: principal.UserID, all: all, ch: make(chan []byte, 32)}
	r.subscribe(sub)
	defer r.unsubscribe(sub)
	list, err := r.queryJobs(req.Context(), scope+jobOrder+" LIMIT 200", args...)
	if err != nil {
		list = []domain.JobDTO{}
	}
	raw, _ := json.Marshal(list)
	if _, err := fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", raw); err != nil {
		return
	}
	flusher.Flush()

	heartbeat := r.SSEHeartbeat
	if heartbeat <= 0 {
		heartbeat = 15 * time.Second
	}
	// An API-only process has no local worker broadcasts. Pull committed updates
	// from the common database and use the same SSE event shape.
	var changes <-chan time.Time
	seen := make(map[string]string)
	if r.offline != nil && r.offline.cfg.Role == "api" {
		for _, job := range list {
			seen[job.ID] = job.UpdatedAt
		}
		poll := time.NewTicker(time.Second)
		defer poll.Stop()
		changes = poll.C
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-req.Context().Done():
			return
		case msg := <-sub.ch:
			if _, err := w.Write(msg); err != nil {
				return
			}
			flusher.Flush()
		case <-changes:
			// Retrying an older job changes updated_at, not its position in the history.
			jobs, e := r.queryJobs(req.Context(), scope+" ORDER BY updated_at DESC, id DESC LIMIT 200", args...)
			if e != nil {
				return
			}
			next := make(map[string]string, len(jobs))
			for _, job := range jobs {
				next[job.ID] = job.UpdatedAt
				if seen[job.ID] != job.UpdatedAt {
					data, _ := json.Marshal(job)
					if _, e = fmt.Fprintf(w, "event: job\ndata: %s\n\n", data); e != nil {
						return
					}
				}
			}
			seen = next
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// Staged and migrated objects can have zero references during their grace period.
const purgeEligible = `ref_count <= 0 AND (purge_after IS NULL OR purge_after <= ?)
	AND NOT EXISTS(SELECT 1 FROM nodes WHERE object_id=objects.id)
	AND NOT EXISTS(SELECT 1 FROM node_versions WHERE object_id=objects.id)`

func (r *Runner) handlePurgeObjects(ctx context.Context, payload map[string]any) error {
	_, err := r.PurgeObjects(ctx, payload)
	return err
}

// PurgeObjects returns the number actually removed, including partial success.
func (r *Runner) PurgeObjects(ctx context.Context, payload map[string]any) (int, error) {
	now := domain.NowUTC()
	removed := 0
	type objRef struct {
		ID         string
		PolicyID   string
		StorageKey string
	}
	var refs []objRef
	objectIDs := make([]string, 0)
	for _, key := range []string{"object_ids", "objects"} {
		switch raw := payload[key].(type) {
		case []any:
			for _, item := range raw {
				if id, ok := item.(string); ok && id != "" {
					objectIDs = append(objectIDs, id)
				}
			}
		case []string:
			for _, id := range raw {
				if id != "" {
					objectIDs = append(objectIDs, id)
				}
			}
		}
		if len(objectIDs) > 0 {
			break
		}
	}
	if len(objectIDs) > 0 {
		for _, id := range objectIDs {
			var o objRef
			err := r.db.QueryRow(ctx, `SELECT id, policy_id, storage_key FROM objects WHERE id = ? AND `+purgeEligible, id, now).Scan(&o.ID, &o.PolicyID, &o.StorageKey)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return removed, err
			}
			refs = append(refs, o)
		}
	} else {
		rows, err := r.db.Query(ctx, `SELECT id, policy_id, storage_key FROM objects WHERE `+purgeEligible+` ORDER BY created_at ASC LIMIT 500`, now)
		if err != nil {
			return removed, err
		}
		for rows.Next() {
			var o objRef
			if err := rows.Scan(&o.ID, &o.PolicyID, &o.StorageKey); err != nil {
				_ = rows.Close()
				return removed, err
			}
			refs = append(refs, o)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return removed, err
		}
		_ = rows.Close()
	}
	if len(refs) == 0 {
		return removed, nil
	}
	if r.storageReg == nil {
		return removed, errors.New("storage registry unavailable")
	}
	var cleanupErr error
	for _, ref := range refs {
		driver, _, apiErr := r.storageReg.DriverForPolicy(ctx, ref.PolicyID)
		if apiErr != nil {
			cleanupErr = fmt.Errorf("resolve policy %s: %s", ref.PolicyID, apiErr.Code)
			continue
		}
		if driver == nil {
			cleanupErr = fmt.Errorf("storage driver unavailable for policy %s", ref.PolicyID)
			continue
		}
		if err := driver.DeleteObject(ctx, ref.StorageKey); err != nil {
			cleanupErr = errors.New("storage object deletion failed")
			continue
		}
		res, err := r.db.Exec(ctx, `DELETE FROM objects WHERE id = ? AND `+purgeEligible, ref.ID, now)
		if err != nil {
			return removed, err
		}
		n, _ := res.RowsAffected()
		removed += int(n)
	}
	return removed, cleanupErr
}

// handleCleanupExpiredUploads marks expired open uploads, aborts multipart
// sessions, and releases reserved quota.
func (r *Runner) handleCleanupExpiredUploads(ctx context.Context, payload map[string]any) error {
	type uploadRow struct {
		ID             string
		UserID         string
		PolicyID       string
		StorageKey     string
		DriverUploadID string
		OperationID    string
		ExpiresAt      string
	}
	rows, err := r.db.Query(ctx, `
		SELECT id, user_id, policy_id, storage_key, driver_upload_id, operation_id, expires_at
		FROM upload_sessions WHERE status = 'open'
	`)
	if err != nil {
		return err
	}
	var uploads []uploadRow
	for rows.Next() {
		var u uploadRow
		if err := rows.Scan(&u.ID, &u.UserID, &u.PolicyID, &u.StorageKey, &u.DriverUploadID, &u.OperationID, &u.ExpiresAt); err != nil {
			_ = rows.Close()
			return err
		}
		uploads = append(uploads, u)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	for _, u := range uploads {
		exp, ok := parseTimeStr(u.ExpiresAt)
		if !ok || exp.After(now) {
			continue
		}
		if u.DriverUploadID != "" && r.storageReg != nil {
			if driver, _, apiErr := r.storageReg.DriverForPolicy(ctx, u.PolicyID); apiErr == nil && driver != nil {
				if err := driver.AbortMultipart(ctx, u.StorageKey, u.DriverUploadID); err != nil {
					r.logger.Warn("abort multipart failed", "upload_id", u.ID)
				}
			}
		}
		err := r.db.WithTx(ctx, func(tx *db.Tx) error {
			res, err := tx.Exec(ctx, `
				UPDATE upload_sessions SET status = 'expired', updated_at = ?
				WHERE id = ? AND status = 'open'
			`, nowStr, u.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return nil
			}
			if _, err := tx.Exec(ctx, `DELETE FROM upload_parts WHERE upload_id = ?`, u.ID); err != nil {
				return err
			}
			var reservedUserID string
			var bytes int64
			err = tx.QueryRow(ctx, `
				SELECT user_id, bytes FROM quota_reservations WHERE operation_id = ? AND status = 'reserved'
			`, u.OperationID).Scan(&reservedUserID, &bytes)
			if err == sql.ErrNoRows {
				return nil
			}
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE quota_reservations SET status = 'released', updated_at = ?
				WHERE operation_id = ? AND status = 'reserved'
			`, nowStr, u.OperationID); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `
				UPDATE users SET quota_reserved_bytes = CASE WHEN quota_reserved_bytes >= ? THEN quota_reserved_bytes - ? ELSE 0 END,
					updated_at = ?
				WHERE id = ?
			`, bytes, bytes, nowStr, reservedUserID)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
