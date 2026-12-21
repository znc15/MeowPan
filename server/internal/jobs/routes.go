package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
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
	mux.Handle("GET /api/v1/admin/aria2/{node_id}/status", admin(200, r.adminAria2Status))
	mux.Handle("GET /api/v1/admin/aria2/{node_id}/tasks", admin(200, r.adminAria2Tasks))
	mux.Handle("POST /api/v1/admin/aria2/{node_id}/tasks", admin(201, r.adminAria2Add))
	mux.Handle("POST /api/v1/admin/aria2/{node_id}/tasks/{gid}/{action}", admin(200, r.adminAria2Control))
	mux.Handle("POST /api/v1/admin/aria2/{node_id}/purge", admin(200, r.adminAria2Purge))
	mux.Handle("GET /api/v1/admin/aria2/{node_id}/options", admin(200, r.adminAria2Options))
	mux.Handle("PATCH /api/v1/admin/aria2/{node_id}/options", admin(200, r.adminAria2ChangeOptions))
	// Literal paths: {node_id}/{suffix} wildcards would overlap with {node_id}/tasks.
	mux.Handle("POST /api/v1/admin/aria2/managed/start", admin(200, r.adminAria2Managed))
	mux.Handle("POST /api/v1/admin/aria2/managed/stop", admin(200, r.adminAria2Managed))
	mux.Handle("POST /api/v1/admin/aria2/managed/restart", admin(200, r.adminAria2Managed))
	mux.Handle("GET /api/v1/admin/qbittorrent/{node_id}/status", admin(200, r.adminQBStatus))
	mux.Handle("GET /api/v1/admin/qbittorrent/{node_id}/tasks", admin(200, r.adminQBTasks))
	mux.Handle("POST /api/v1/admin/qbittorrent/{node_id}/tasks", admin(201, r.adminQBAdd))
	mux.Handle("POST /api/v1/admin/qbittorrent/{node_id}/tasks/{hash}/{action}", admin(200, r.adminQBControl))
	mux.Handle("GET /api/v1/admin/qbittorrent/{node_id}/preferences", admin(200, r.adminQBPreferences))
	mux.Handle("PATCH /api/v1/admin/qbittorrent/{node_id}/preferences", admin(200, r.adminQBUpdatePreferences))
	mux.Handle("GET /api/v1/jobs/offline-nodes", r.requireAuth(authSvc, httpwrap.Endpoint(200, r.listOfflineNodes)))
	mux.Handle("POST /api/v1/jobs/{id}/pause", r.requireCSRF(authSvc, r.jobAction("pause")))
	mux.Handle("POST /api/v1/jobs/offline", r.requireCSRF(authSvc, httpwrap.Endpoint(201, r.createOffline)))
	mux.Handle("GET /api/v1/jobs", r.requireAuth(authSvc, r.handleListJobs))
	mux.Handle("POST /api/v1/jobs/{id}/retry", r.requireCSRF(authSvc, r.jobAction("retry")))
	mux.Handle("POST /api/v1/jobs/{id}/cancel", r.requireCSRF(authSvc, r.jobAction("cancel")))
	mux.Handle("DELETE /api/v1/jobs/{id}", r.requireCSRF(authSvc, httpwrap.Endpoint(204, r.deleteJob)))
	mux.Handle("GET /api/v1/jobs/stream", r.requireAuth(authSvc, r.handleStreamJobs))
}

func jobScope(principal *domain.Principal, all bool) (where string, args []any, includeOthers bool) {
	if all && (principal.Role == domain.RoleAdmin || principal.Role == domain.RoleOperator) {
		return " WHERE 1=1", nil, true
	}
	return " WHERE user_id = ?", []any{principal.UserID}, false
}

const jobOrder = " ORDER BY created_at DESC, id DESC"

// An all-users view exposes transfer progress, not another user's filenames
// or destination identifiers.
func forViewer(job domain.JobDTO, userID string) domain.JobDTO {
	if isCopyJob(job.Kind) && job.UserID != userID {
		job.Payload = nil
		if job.Result != nil {
			progress := make(map[string]any, 4)
			for _, field := range []string{"completed_files", "total_files", "copied_bytes", "total_bytes"} {
				if value, ok := job.Result[field]; ok {
					progress[field] = value
				}
			}
			job.Result = progress
		}
	}
	return job
}

func (r *Runner) queryJobs(ctx context.Context, clause string, args ...any) ([]domain.JobDTO, error) {
	rows, err := r.db.Query(ctx, `SELECT `+jobColumns+` FROM jobs`+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.JobDTO, 0)
	viewer := domain.PrincipalFromContext(ctx).UserID
	for rows.Next() {
		j, scanErr := scanJob(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, forViewer(j.toDTO(), viewer))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

type jobPage struct {
	Items []domain.JobDTO `json:"items"`
	httpwrap.ListPage
	Counts map[string]int `json:"counts"`
}

func (r *Runner) listJobPage(req *http.Request, scope string, args []any) (jobPage, error) {
	ctx, params := req.Context(), req.URL.Query()
	page, pageErr := httpwrap.ParseListPage(req)
	p := jobPage{ListPage: page}
	if pageErr != nil {
		return p, pageErr
	}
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
	p.SetTotal(p.Counts[filter])
	if condition != "" {
		scope += " AND " + condition
	}
	p.Items, err = r.queryJobs(ctx, scope+jobOrder+" LIMIT ? OFFSET ?", append(args, p.Limit, p.Offset())...)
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
	if params.Get("transfers") == "1" {
		scope += " AND kind IN " + copyKinds
	}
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

// ControlTx applies the same transition to user and audited admin requests.
// A control may race with a worker in another process, so bind it to the
// status and attempt observed when checking access.
func ControlTx(ctx context.Context, tx *db.Tx, id, action string) error {
	p := domain.PrincipalFromContext(ctx)
	if p == nil {
		return domain.NewAPIError(401, domain.CodeSessionExpired, "请先登录", false)
	}
	var owner, kind, status string
	var attempt int
	if err := tx.QueryRow(ctx, "SELECT user_id,kind,status,attempt FROM jobs WHERE id=?", id).
		Scan(&owner, &kind, &status, &attempt); err != nil {
		return err
	}
	resumable := kind == "offline_download" || isCopyJob(kind)
	if p.Role == domain.RoleOperator && (!resumable || owner != p.UserID) {
		return domain.NewAPIError(403, domain.CodePermissionDenied, "无权限执行此操作", false)
	}
	if owner != p.UserID && p.Role != domain.RoleAdmin {
		return sql.ErrNoRows
	}
	var set string
	switch action {
	case "pause":
		if !resumable {
			return domain.NewAPIError(400, domain.CodeInvalidArgument, "该任务不支持暂停", false)
		}
		if status == domain.JobQueued || status == domain.JobRunning {
			set = "status='paused'"
		}
	case "cancel":
		if status == domain.JobQueued || status == domain.JobRunning || status == domain.JobPaused {
			set = "status='canceled',stage='canceled'"
		}
	case "retry":
		if status == domain.JobFailed || status == domain.JobCanceled || status == domain.JobPaused {
			set = "status='queued',stage='queued',error_code='',error_message=''"
			if !resumable {
				set += ",attempt=0"
			}
			if !isCopyJob(kind) || status != domain.JobPaused {
				set += ",progress=0"
			}
			if (isCopyJob(kind) || kind == "offline_download") && status != domain.JobPaused {
				set += ",result_json='{}'"
			}
		}
	}
	if set == "" {
		return domain.NewAPIError(409, domain.CodeVersionConflict, "当前任务状态不支持此操作", false)
	}
	if err := db.Changed(tx.Exec(ctx, "UPDATE jobs SET "+set+",lease_until=NULL,updated_at=? WHERE id=? AND status=? AND attempt=?",
		domain.NowUTC(), id, status, attempt)); err != nil {
		return err
	}
	if action == "retry" && kind == "offline_download" && status != domain.JobPaused {
		if _, err := tx.Exec(ctx, "UPDATE offline_runs SET remote_id='',suspended=0 WHERE job_id=?", id); err != nil {
			return err
		}
	}
	if action == "cancel" && isCopyJob(kind) {
		return files.DiscardCopyTx(ctx, tx, id)
	}
	return nil
}

// DeleteTx removes a terminal job and its associated offline/copy tracking rows.
func DeleteTx(ctx context.Context, tx *db.Tx, id string) error {
	p := domain.PrincipalFromContext(ctx)
	if p == nil {
		return domain.NewAPIError(401, domain.CodeSessionExpired, "请先登录", false)
	}
	var owner, kind, status string
	if err := tx.QueryRow(ctx, "SELECT user_id,kind,status FROM jobs WHERE id=?", id).
		Scan(&owner, &kind, &status); err != nil {
		return err
	}
	resumable := kind == "offline_download" || isCopyJob(kind)
	if p.Role == domain.RoleOperator && (!resumable || owner != p.UserID) {
		return domain.NewAPIError(403, domain.CodePermissionDenied, "无权限执行此操作", false)
	}
	if owner != p.UserID && p.Role != domain.RoleAdmin {
		return sql.ErrNoRows
	}
	if status == domain.JobQueued || status == domain.JobRunning || status == domain.JobPaused {
		return domain.NewAPIError(409, domain.CodeVersionConflict, "进行中的任务请先取消后再删除", false)
	}
	for _, stmt := range []string{
		"DELETE FROM offline_runs WHERE job_id=?",
		"DELETE FROM offline_saved WHERE job_id=?",
		"DELETE FROM offline_seeds WHERE job_id=?",
		"DELETE FROM copy_stages WHERE job_id=?",
		"DELETE FROM copy_plans WHERE job_id=?",
	} {
		if _, err := tx.Exec(ctx, stmt, id); err != nil {
			return err
		}
	}
	return db.Changed(tx.Exec(ctx, "DELETE FROM jobs WHERE id=? AND status IN ('succeeded','failed','canceled')", id))
}

func (r *Runner) deleteJob(req *http.Request) (any, error) {
	ctx, id := req.Context(), req.PathValue("id")
	p := domain.PrincipalFromContext(ctx)
	if p == nil {
		return nil, domain.NewAPIError(401, domain.CodeSessionExpired, "请先登录", false)
	}
	var owner, kind, status string
	if err := r.db.QueryRow(ctx, "SELECT user_id,kind,status FROM jobs WHERE id=?", id).Scan(&owner, &kind, &status); err != nil {
		return nil, err
	}
	resumable := kind == "offline_download" || isCopyJob(kind)
	if p.Role == domain.RoleOperator && (!resumable || owner != p.UserID) {
		return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "无权限执行此操作", false)
	}
	if owner != p.UserID && p.Role != domain.RoleAdmin {
		return nil, sql.ErrNoRows
	}
	if status == domain.JobQueued || status == domain.JobRunning || status == domain.JobPaused {
		return nil, domain.NewAPIError(409, domain.CodeVersionConflict, "进行中的任务请先取消后再删除", false)
	}
	if kind == "offline_download" {
		r.SettleOfflineJob(ctx, id)
	}
	err := r.db.WithTx(ctx, func(tx *db.Tx) error {
		return DeleteTx(ctx, tx, id)
	})
	return nil, err
}

func (r *Runner) jobAction(action string) http.HandlerFunc {
	return httpwrap.Endpoint(200, func(req *http.Request) (any, error) {
		ctx, id := req.Context(), req.PathValue("id")
		var job *jobRow
		// Capture the response before a worker can claim a requeued job.
		err := r.db.WithTx(ctx, func(tx *db.Tx) error {
			if err := ControlTx(ctx, tx, id, action); err != nil {
				return err
			}
			var err error
			job, err = scanJob(tx.QueryRow(ctx, "SELECT "+jobColumns+" FROM jobs WHERE id=?", id))
			return err
		})
		if err != nil {
			return nil, err
		}
		r.NotifyChange(ctx, id, action != "retry")
		return forViewer(job.toDTO(), domain.PrincipalFromContext(ctx).UserID), nil
	})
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
	sub := &subscriber{userID: principal.UserID, all: all, ch: make(chan domain.JobDTO, 32)}
	r.subscribe(sub)
	defer r.unsubscribe(sub)
	// Overlap polls by one second so an update made just before a transaction
	// commits is not lost. Use a UTC second prefix for RFC3339Nano text columns.
	cutoff := func() string { return time.Now().UTC().Add(-time.Second).Format("2006-01-02T15:04:05") }
	since := cutoff()
	list, err := r.queryJobs(req.Context(), scope+jobOrder+" LIMIT 200", args...)
	if err != nil {
		return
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
	seen := make(map[string]string)
	for _, job := range list {
		seen[job.ID] = strings.TrimSuffix(job.UpdatedAt, "Z")
	}
	send := func(job domain.JobDTO) error {
		updated := strings.TrimSuffix(job.UpdatedAt, "Z")
		if seen[job.ID] >= updated {
			return nil
		}
		seen[job.ID] = updated
		raw, _ := json.Marshal(job)
		_, err := fmt.Fprintf(w, "event: job\ndata: %s\n\n", raw)
		return err
	}
	// Both API-only and combined servers can share a database with other workers.
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-req.Context().Done():
			return
		case job := <-sub.ch:
			if send(forViewer(job, principal.UserID)) != nil {
				return
			}
			flusher.Flush()
		case <-poll.C:
			next := cutoff()
			jobs, err := r.queryJobs(req.Context(), scope+" AND updated_at>=?", append(args, since)...)
			if err != nil {
				return
			}
			for _, job := range jobs {
				if send(job) != nil {
					return
				}
			}
			since = next
			for id, updated := range seen {
				if updated < since {
					delete(seen, id)
				}
			}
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
		driver, apiErr := domain.DriverForIO(ctx, r.storageReg, ref.PolicyID)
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
	if _, err := r.db.Exec(ctx, "DELETE FROM idempotency_keys WHERE expires_at < ?", nowStr); err != nil {
		return err
	}
	for _, u := range uploads {
		exp, ok := parseTimeStr(u.ExpiresAt)
		if !ok || exp.After(now) {
			continue
		}
		if u.DriverUploadID != "" && r.storageReg != nil {
			if driver, apiErr := domain.DriverForIO(ctx, r.storageReg, u.PolicyID); apiErr == nil && driver != nil {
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
