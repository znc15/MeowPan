package admin

import (
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) registerGovernance(mux *http.ServeMux, secure func(http.HandlerFunc) http.Handler) {
	mux.Handle("POST /api/v1/public/reports", httpwrap.RequireOrigin(s.cfg.AllowedOrigins)(respond(201, s.fileReport)))
	mux.Handle("GET /api/v1/public/reports/{id}", respond(200, s.reportStatus))
	mux.Handle("GET /api/v1/reports", s.authSvc.RequireAuth(respond(200, s.ownerReports)))
	mux.Handle("POST /api/v1/reports/{id}/appeal", s.authSvc.RequireAuth(s.authSvc.RequireCSRF(respond(201, s.submitAppeal))))
	mux.Handle("GET /api/v1/admin/reports", secure(respond(200, s.listReports)))
	mux.Handle("PATCH /api/v1/admin/reports/{id}", secure(respond(200, s.reviewReport)))
	mux.Handle("PATCH /api/v1/admin/reports/{id}/appeal", secure(respond(200, s.reviewAppeal)))
	mux.Handle("GET /api/v1/admin/audit-archives", secure(respond(200, s.listArchives)))
	mux.Handle("POST /api/v1/admin/audit-archives", secure(respond(201, s.archiveAudit)))
	mux.Handle("GET /api/v1/admin/audit-archives/{id}", secure(s.exportArchive))
	mux.Handle("DELETE /api/v1/admin/audit-archives/{id}", secure(respond(204, s.deleteArchive)))
	mux.Handle("GET /api/v1/announcement", s.authSvc.RequireAuth(respond(200, s.readAnnouncement)))
	mux.Handle("POST /api/v1/announcement/read", s.authSvc.RequireAuth(s.authSvc.RequireCSRF(respond(204, s.markAnnouncement))))
}

func (s *Service) readAnnouncement(r *http.Request) (any, error) {
	uid := domain.PrincipalFromContext(r.Context()).UserID
	var content, version string
	err := s.db.QueryRow(r.Context(), `SELECT value_json,CAST(revision AS TEXT) FROM system_settings
        WHERE key='site_announcement' AND NOT EXISTS (SELECT 1 FROM announcement_reads WHERE user_id=? AND revision=CAST(system_settings.revision AS TEXT))`, uid).Scan(&content, &version)
	if err == sql.ErrNoRows {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"message": json.RawMessage(content), "revision": version}, nil
}

func (s *Service) markAnnouncement(r *http.Request) (any, error) {
	var req struct{ Revision string }
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	uid := domain.PrincipalFromContext(r.Context()).UserID
	return nil, db.Changed(s.db.Exec(r.Context(), `INSERT INTO announcement_reads(user_id,revision)
        SELECT ?,CAST(revision AS TEXT) FROM system_settings WHERE key='site_announcement' AND CAST(revision AS TEXT)=?
        ON CONFLICT(user_id) DO UPDATE SET revision=excluded.revision`, uid, req.Revision))
}

type abuseReport struct {
	ID           string        `json:"id"`
	Target       string        `json:"target"`
	Share        string        `json:"share_id"`
	Owner        string        `json:"owner_id"`
	OwnerName    string        `json:"owner_name"`
	File         string        `json:"file_name"`
	IsCollection bool          `json:"is_collection,omitempty"`
	ItemCount    *int          `json:"item_count,omitempty"`
	Reason       string        `json:"reason"`
	Description  string        `json:"description"`
	Status       string        `json:"status"`
	Resolution   string        `json:"resolution"`
	OwnerMessage string        `json:"owner_message"`
	Appeal       *reportAppeal `json:"appeal"`
	Reviewer     string        `json:"reviewer_id"`
	Created      string        `json:"created_at"`
	Reviewed     *string       `json:"reviewed_at"`
}

func (s *Service) fileReport(r *http.Request) (any, error) {
	var in struct {
		Share       string `json:"share_id"`
		Target      string
		Reason      string
		Description string
	}
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	if in.Target != "share" && in.Target != "user" {
		return nil, invalid("target", "请选择举报对象")
	}
	switch in.Reason {
	case "spam", "infringement", "privacy", "inappropriate", "other":
	default:
		return nil, invalid("reason", "请选择举报原因")
	}
	in.Description = strings.TrimSpace(in.Description)
	if n := utf8.RuneCountInString(in.Description); n > 1000 || n == 0 {
		return nil, invalid("description", "请填写 1 至 1000 字的情况说明")
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ok, _ := s.db.CheckRateLimit(r.Context(), "report:"+host, 12, 10*time.Minute); !ok {
		return nil, domain.NewAPIError(429, domain.CodeRateLimited, "提交过于频繁，请稍后重试", true)
	}
	id, now := "report-"+uuid.NewString(), domain.NowUTC()
	// Derive the account from the link rather than accepting an arbitrary user identifier.
	res, e := s.db.Exec(r.Context(), `INSERT INTO abuse_reports(id,share_id,owner_id,target,reason,description,created_at)
        SELECT ?,id,owner_id,?,?,?,? FROM shares WHERE id=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>?)`,
		id, in.Target, in.Reason, in.Description, now, in.Share, now)
	if e != nil {
		return nil, e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, invalid("share_id", "分享已失效")
	}
	return map[string]string{"id": id, "status": "pending"}, nil
}

func (s *Service) reportStatus(r *http.Request) (any, error) {
	var status, created string
	var reviewed *string
	err := s.db.QueryRow(r.Context(), "SELECT status,created_at,reviewed_at FROM abuse_reports WHERE id=?", r.PathValue("id")).Scan(&status, &created, &reviewed)
	if err != nil {
		return nil, err
	}
	return map[string]any{"status": status, "created_at": created, "reviewed_at": reviewed}, nil
}

func (s *Service) listReports(r *http.Request) (any, error) {
	var f filters
	q := r.URL.Query()
	f.equal("status", q.Get("status"))
	f.equal("target", q.Get("target"))
	s.searchShareTargets(&f, q.Get("q"), "share_id", "id", "share_id", "owner_id", "owner_name", "file_name")
	order := "created_at"
	if status := q.Get("appeal_status"); status != "" {
		f.equal("appeal_status", status)
		order = "appeal_created_at"
	}
	return paginate(r.Context(), s.db, r, `SELECT a.id,a.target,a.share_id,a.owner_id,COALESCE(u.name,'') AS owner_name,
        `+shareTitle+` AS file_name,`+shareItemCount+`,a.reason,a.description,a.status,a.resolution,a.reviewer_id,a.created_at,a.reviewed_at,
        a.owner_message,COALESCE(p.reviewer_id,'') AS appeal_reviewer_id,`+appealColumns+`
        FROM abuse_reports a LEFT JOIN users u ON a.owner_id=u.id LEFT JOIN shares s ON a.share_id=s.id LEFT JOIN nodes n ON n.id=s.node_id
        LEFT JOIN report_appeals p ON p.report_id=a.id`, f, order, nil,
		func(row scanner) (abuseReport, error) {
			var v abuseReport
			var reviewer string
			var err error
			v.Appeal, err = scanAppeal(row, &v.ID, &v.Target, &v.Share, &v.Owner, &v.OwnerName, &v.File, &v.ItemCount, &v.Reason, &v.Description, &v.Status, &v.Resolution, &v.Reviewer, &v.Created, &v.Reviewed, &v.OwnerMessage, &reviewer)
			v.IsCollection = v.ItemCount != nil
			if v.Appeal != nil {
				v.Appeal.Reviewer = reviewer
			}
			return v, err
		})
}

func (s *Service) reviewReport(r *http.Request) (any, error) {
	var in struct {
		Status, Resolution string
		OwnerMessage       string `json:"owner_message"`
	}
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	switch in.Status {
	case "resolved", "dismissed", "revoked":
	default:
		return nil, invalid("status", "请选择处理结果")
	}
	in.Resolution = strings.TrimSpace(in.Resolution)
	if n := utf8.RuneCountInString(in.Resolution); n == 0 || n > 1000 {
		return nil, invalid("resolution", "请填写 1 至 1000 字处理意见")
	}
	in.OwnerMessage = strings.TrimSpace(in.OwnerMessage)
	if in.Status == "dismissed" {
		in.OwnerMessage = ""
	} else if utf8.RuneCountInString(in.OwnerMessage) > 1000 {
		return nil, invalid("owner_message", "给分享者的结论请控制在 1000 字以内")
	}
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "report."+in.Status, "report", id, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if e := db.Changed(tx.Exec(ctx, `UPDATE abuse_reports SET status=?,resolution=?,owner_message=?,reviewer_id=?,reviewed_at=? WHERE id=? AND status='pending'`,
			in.Status, in.Resolution, in.OwnerMessage, domain.PrincipalFromContext(ctx).UserID, now, id)); e != nil {
			return e
		}
		if in.Status == "dismissed" {
			return nil
		}
		if in.Status == "revoked" {
			if err := db.Changed(tx.Exec(ctx, `UPDATE shares SET revoked_at=?,updated_at=?,auth_version=auth_version+1
                WHERE id=(SELECT share_id FROM abuse_reports WHERE id=?) AND revoked_at IS NULL`, now, now, id)); err != nil {
				return err
			}
		}
		return notifyReportOwner(ctx, tx, id, "report.reviewed", in.Status, now)
	})
	return map[string]string{"id": id, "status": in.Status}, err
}
