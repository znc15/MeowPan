package admin

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type reportAppeal struct {
	Status   string  `json:"status"`
	Reason   string  `json:"reason"`
	Result   string  `json:"result"`
	Created  string  `json:"created_at"`
	Reviewed *string `json:"reviewed_at"`
	Reviewer string  `json:"reviewer_id,omitempty"`
}

const appealColumns = `p.status AS appeal_status,COALESCE(p.reason,'') AS appeal_reason,
    COALESCE(p.result,'') AS appeal_result,COALESCE(p.created_at,'') AS appeal_created_at,p.reviewed_at AS appeal_reviewed_at`

func scanAppeal(row scanner, fields ...any) (*reportAppeal, error) {
	var status *string
	var a reportAppeal
	if err := row.Scan(append(fields, &status, &a.Reason, &a.Result, &a.Created, &a.Reviewed)...); err != nil || status == nil {
		return nil, err
	}
	a.Status = *status
	return &a, nil
}

// The owner view never selects reporter evidence or private review notes.
type ownerReport struct {
	ID           string        `json:"id"`
	Target       string        `json:"target"`
	File         string        `json:"file_name"`
	Status       string        `json:"status"`
	OwnerMessage string        `json:"owner_message"`
	Reviewed     *string       `json:"reviewed_at"`
	Appeal       *reportAppeal `json:"appeal"`
}

func (s *Service) ownerReports(r *http.Request) (any, error) {
	var f filters
	f.add("owner_id=?", domain.PrincipalFromContext(r.Context()).UserID)
	f.equal("id", r.URL.Query().Get("id"))
	return paginate(r.Context(), s.db, r, `SELECT a.id,a.owner_id,a.target,COALESCE(n.display_name,'') AS file_name,
        a.status,a.owner_message,a.reviewed_at,`+appealColumns+`
        FROM abuse_reports a LEFT JOIN shares s ON s.id=a.share_id AND s.owner_id=a.owner_id
        LEFT JOIN nodes n ON n.id=s.node_id AND n.owner_id=a.owner_id
        LEFT JOIN report_appeals p ON p.report_id=a.id
        WHERE a.status IN ('resolved','revoked')`, f, "reviewed_at", nil,
		func(row scanner) (ownerReport, error) {
			var v ownerReport
			var owner string
			var err error
			v.Appeal, err = scanAppeal(row, &v.ID, &owner, &v.Target, &v.File, &v.Status, &v.OwnerMessage, &v.Reviewed)
			return v, err
		})
}

func (s *Service) submitAppeal(r *http.Request) (any, error) {
	var in struct{ Reason string }
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if n := utf8.RuneCountInString(in.Reason); n == 0 || n > 1000 {
		return nil, invalid("reason", "请填写 1 至 1000 字申诉理由")
	}
	ctx, id := r.Context(), r.PathValue("id")
	actor := domain.PrincipalFromContext(ctx)
	err := s.db.WithTx(ctx, func(tx *db.Tx) error {
		const eligible = ` FROM abuse_reports WHERE id=? AND owner_id=? AND status IN ('resolved','revoked')`
		res, err := tx.Exec(ctx, `INSERT INTO report_appeals(report_id,reason,created_at)
            SELECT id,?,?`+eligible+` ON CONFLICT(report_id) DO NOTHING`, in.Reason, domain.NowUTC(), id, actor.UserID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1"+eligible+")", id, actor.UserID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return sql.ErrNoRows
			}
			return conflict("申诉已提交，请刷新查看进度")
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{
			Action: "appeal.submitted", ActorID: actor.UserID, ActorRole: actor.Role,
			TargetType: "report", TargetID: id, RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx),
		})
	})
	return map[string]string{"id": id, "status": "pending"}, err
}

func (s *Service) reviewAppeal(r *http.Request) (any, error) {
	var in struct{ Status, Result string }
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	if in.Status != "accepted" && in.Status != "rejected" {
		return nil, invalid("status", "请选择申诉处理结果")
	}
	in.Result = strings.TrimSpace(in.Result)
	if n := utf8.RuneCountInString(in.Result); n == 0 || n > 1000 {
		return nil, invalid("result", "请填写 1 至 1000 字处理理由")
	}
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "appeal."+in.Status, "report", id, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if err := db.Changed(tx.Exec(ctx, `UPDATE report_appeals SET status=?,result=?,reviewer_id=?,reviewed_at=?
            WHERE report_id=? AND status='pending'`, in.Status, in.Result, domain.PrincipalFromContext(ctx).UserID, now, id)); err != nil {
			return err
		}
		return notifyReportOwner(ctx, tx, id, "appeal.reviewed", in.Status, now)
	})
	return map[string]string{"id": id, "status": in.Status}, err
}

// A report can outlive the sharing account. Only send a status code to the inbox.
func notifyReportOwner(ctx context.Context, tx *db.Tx, id, event, status, now string) error {
	_, err := tx.Exec(ctx, `INSERT INTO notify_events(user_id,event_key,event_type,resource_id,detail,occurred_at)
        SELECT a.owner_id,?,?,a.id,?,? FROM abuse_reports a JOIN users u ON u.id=a.owner_id WHERE a.id=?`,
		event+":"+id, event, status, now, id)
	return err
}
