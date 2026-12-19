package admin

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/jobs"
)

type job struct {
	Result       *jobs.OfflineExecution `json:"result,omitempty"`
	ID           string                 `json:"id"`
	UserID       string                 `json:"user_id"`
	UserName     string                 `json:"user_name"`
	UserEmail    string                 `json:"user_email"`
	Kind         string                 `json:"kind"`
	Status       string                 `json:"status"`
	Stage        string                 `json:"stage"`
	Attempt      int                    `json:"attempt"`
	MaxAttempts  int                    `json:"max_attempts"`
	Progress     int                    `json:"progress"`
	ErrorCode    string                 `json:"error_code"`
	ErrorMessage string                 `json:"error_message"`
	CreatedAt    string                 `json:"created_at"`
	UpdatedAt    string                 `json:"updated_at"`
}

const jobQuery = `SELECT j.id,j.user_id,COALESCE(u.name,'') AS user_name,COALESCE(u.email,'') AS user_email,
 j.kind,j.status,j.stage,j.attempt,j.max_attempts,j.progress,j.error_code,j.error_message,j.created_at,j.updated_at, CASE WHEN j.kind='offline_download' THEN j.result_json ELSE NULL END AS execution_result
 FROM jobs j LEFT JOIN users u ON u.id=j.user_id`

func scanJob(sc scanner) (job, error) {
	var j job
	var result *string
	err := sc.Scan(&j.ID, &j.UserID, &j.UserName, &j.UserEmail, &j.Kind, &j.Status, &j.Stage, &j.Attempt, &j.MaxAttempts, &j.Progress, &j.ErrorCode, &j.ErrorMessage, &j.CreatedAt, &j.UpdatedAt, &result)
	if err == nil && result != nil && *result != "" && *result != "{}" {
		err = json.Unmarshal([]byte(*result), &j.Result)
	}
	j.ErrorMessage = jobs.SanitizeJobErrorMessage(j.ErrorMessage)
	return j, err
}
func (s *Service) listJobs(r *http.Request) (any, error) {
	q := r.URL.Query()
	switch q.Get("status") {
	case "", domain.JobQueued, domain.JobRunning, domain.JobPaused, domain.JobFailed, domain.JobSucceeded, domain.JobCanceled:
	default:
		return nil, invalid("status", "任务状态无效")
	}
	var f filters
	f.equal("status", q.Get("status"))
	f.equal("kind", q.Get("kind"))
	f.search(q.Get("q"), "id", "kind", "stage", "user_id", "user_name", "user_email", "error_code")
	return paginate(r.Context(), s.db, r, jobQuery, f, "created_at", nil, scanJob)
}

func (s *Service) retryJob(r *http.Request) (any, error)  { return s.changeJob(r, false) }
func (s *Service) cancelJob(r *http.Request) (any, error) { return s.changeJob(r, true) }
func (s *Service) changeJob(r *http.Request, cancel bool) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	action := "job.retry"
	query := `UPDATE jobs SET status='queued',stage='queued',attempt=CASE WHEN kind='offline_download' THEN attempt ELSE 0 END,progress=0,lease_until=NULL,error_message='',error_code='',updated_at=? WHERE id=? AND status IN ('failed','paused','canceled')`
	if cancel {
		action = "job.cancel"
		query = `UPDATE jobs SET status='canceled',stage='canceled',lease_until=NULL,updated_at=? WHERE id=? AND status IN ('queued','paused','running')`
	}
	var j job
	err := s.mutate(r, action, "job", id, func(tx *db.Tx) error {
		res, err := tx.Exec(ctx, query, domain.NowUTC(), id)
		if err != nil {
			return err
		}
		j, err = scanJob(tx.QueryRow(ctx, jobQuery+" WHERE j.id=?", id))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return domain.NewAPIError(409, domain.CodeVersionConflict, "当前任务状态不支持此操作", false)
		}
		return nil
	})
	if err == nil {
		s.runner.NotifyChange(ctx, id, cancel)
	}
	return j, err
}

type overview struct {
	PendingReports         int            `json:"pending_reports"`
	PendingAppeals         int            `json:"pending_appeals"`
	ActiveAnnouncements    int            `json:"active_announcements"`
	ScheduledAnnouncements int            `json:"scheduled_announcements"`
	Users                  int            `json:"total_users"`
	Active                 int            `json:"active_users"`
	Disabled               int            `json:"disabled_users"`
	Groups                 int            `json:"total_groups"`
	Policies               int            `json:"total_policies"`
	Enabled                int            `json:"enabled_policies"`
	Files                  int            `json:"total_files"`
	Folders                int            `json:"total_folders"`
	Used                   int64          `json:"used_bytes,string"`
	Shares                 int            `json:"active_shares"`
	Trash                  int            `json:"trash_count"`
	Reclaimable            int64          `json:"reclaimable_bytes,string"`
	Jobs                   map[string]int `json:"jobs"`
	Audit                  int            `json:"audit_events_24h"`
	Free                   *string        `json:"free_disk_bytes"`
	Dialect                db.Dialect     `json:"database_dialect"`
	UpdatedAt              string         `json:"updated_at"`
}

func (s *Service) overview(r *http.Request) (any, error) {
	ctx := r.Context()
	now := time.Now().UTC()
	announcementNow := now.Format(db.AnnouncementTimeLayout)
	o := overview{Dialect: s.db.Dialect, UpdatedAt: now.Format(time.RFC3339Nano), Jobs: map[string]int{"queued": 0, "running": 0, "paused": 0, "succeeded": 0, "failed": 0, "canceled": 0}}
	err := s.db.QueryRow(ctx, `SELECT
 (SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM users WHERE status='active'),(SELECT COUNT(*) FROM users WHERE status='disabled'),
 (SELECT COUNT(*) FROM groups),(SELECT COUNT(*) FROM storage_policies),(SELECT COUNT(*) FROM storage_policies WHERE enabled=1),
 (SELECT COUNT(*) FROM nodes WHERE deleted_at IS NULL AND kind='file'),(SELECT COUNT(*) FROM nodes WHERE deleted_at IS NULL AND kind='folder'),
 (SELECT COALESCE(SUM(size_bytes),0) FROM nodes WHERE kind='file' AND deleted_at IS NULL),
 (SELECT COUNT(*) FROM shares s JOIN nodes n ON n.id=s.node_id WHERE n.deleted_at IS NULL AND s.revoked_at IS NULL AND (s.expires_at IS NULL OR REPLACE(s.expires_at,'Z','')>REPLACE(?,'Z',''))),
 (SELECT COUNT(*) FROM nodes n WHERE `+trashRoots+`),
 (SELECT COALESCE(SUM(size_bytes),0) FROM nodes WHERE kind='file' AND deleted_at IS NOT NULL)
 + (SELECT COALESCE(SUM(h.size_bytes),0) FROM file_history h JOIN nodes n ON n.id=h.node_id WHERE n.deleted_at IS NOT NULL),
 (SELECT COUNT(*) FROM audit_logs WHERE occurred_at>=?),
 (SELECT COUNT(*) FROM abuse_reports WHERE status='pending'),
 (SELECT COUNT(*) FROM report_appeals WHERE status='pending'),
 (SELECT COUNT(*) FROM announcements WHERE status='published' AND (starts_at IS NULL OR starts_at<=?) AND (ends_at IS NULL OR ends_at>?)),
 (SELECT COUNT(*) FROM announcements WHERE status='published' AND starts_at>?)`,
		o.UpdatedAt, now.Add(-24*time.Hour).Format(time.RFC3339Nano),
		announcementNow, announcementNow, announcementNow).Scan(
		&o.Users, &o.Active, &o.Disabled, &o.Groups, &o.Policies, &o.Enabled, &o.Files, &o.Folders, &o.Used, &o.Shares, &o.Trash, &o.Reclaimable, &o.Audit,
		&o.PendingReports, &o.PendingAppeals, &o.ActiveAnnouncements, &o.ScheduledAnnouncements)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, "SELECT status,COUNT(*) FROM jobs GROUP BY status")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		o.Jobs[status] = n
	}
	dir := "."
	if s.cfg != nil {
		dir = s.cfg.DataDir
	}
	if n, err := freeDiskBytes(dir); err == nil {
		v := domain.FormatBytesString(n)
		o.Free = &v
	}
	return o, rows.Err()
}
