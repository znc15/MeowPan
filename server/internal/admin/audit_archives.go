package admin

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type auditArchive struct {
	ID      string `json:"id"`
	Before  string `json:"before_date"`
	Count   int64  `json:"event_count"`
	Created string `json:"created_at"`
	Creator string `json:"created_by"`
}

func (s *Service) listArchives(r *http.Request) (any, error) {
	return paginate(r.Context(), s.db, r, "SELECT id,before_date,event_count,created_at,created_by FROM audit_archives", filters{}, "created_at", nil,
		func(row scanner) (auditArchive, error) {
			var v auditArchive
			err := row.Scan(&v.ID, &v.Before, &v.Count, &v.Created, &v.Creator)
			return v, err
		})
}

func (s *Service) archiveAudit(r *http.Request) (any, error) {
	var req struct {
		Before string `json:"before_date"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	cutoff, e := time.Parse(time.DateOnly, req.Before)
	if e != nil || cutoff.After(time.Now()) {
		return nil, invalid("before_date", "请选择今天或更早的 UTC 日期")
	}
	ctx := r.Context()
	v := auditArchive{ID: "archive-" + uuid.NewString(), Before: req.Before, Created: domain.NowUTC(), Creator: domain.PrincipalFromContext(ctx).UserID}
	err := s.mutate(r, "audit.archive", "audit_archive", v.ID, func(tx *db.Tx) error {
		rows, e := tx.Exec(ctx, "UPDATE audit_logs SET archive_id=? WHERE archive_id IS NULL AND occurred_at<?", v.ID, req.Before)
		if e != nil {
			return e
		}
		if v.Count, e = rows.RowsAffected(); e != nil {
			return e
		}
		if v.Count == 0 {
			return invalid("before_date", "所选日期之前没有可归档的日志")
		}
		_, e = tx.Exec(ctx, `INSERT INTO audit_archives(id,before_date,created_at,created_by,event_count) VALUES(?,?,?,?,?)`, v.ID, v.Before, v.Created, v.Creator, v.Count)
		return e
	})
	return v, err
}

func (s *Service) exportArchive(w http.ResponseWriter, r *http.Request) {
	id, ctx := r.PathValue("id"), r.Context()
	var before string
	if e := s.db.QueryRow(ctx, "SELECT before_date FROM audit_archives WHERE id=?", id).Scan(&before); e != nil {
		writeError(w, r, e)
		return
	}
	actor := domain.PrincipalFromContext(ctx)
	if e := db.InsertAudit(ctx, s.db, domain.AuditEventDTO{Service: "admin", Action: "audit.export", ActorID: actor.UserID, ActorRole: actor.Role, TargetType: "audit_archive", TargetID: id, RequestID: httpwrap.RequestID(ctx)}); e != nil {
		writeError(w, r, e)
		return
	}
	rows, err := s.db.Query(ctx, `SELECT id,occurred_at,level,service,storage_backend,action,actor_id,actor_role,target_type,target_id,request_id,trace_id,error_code,duration_ms,details_json FROM audit_logs WHERE archive_id=? ORDER BY occurred_at,id`, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	defer rows.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="meowpan-audit-`+before+`.ndjson"`)
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	for rows.Next() {
		var ev domain.AuditEventDTO
		var details string
		if err = rows.Scan(&ev.ID, &ev.OccurredAt, &ev.Level, &ev.Service, &ev.StorageBackend, &ev.Action, &ev.ActorID, &ev.ActorRole, &ev.TargetType, &ev.TargetID, &ev.RequestID, &ev.TraceID, &ev.ErrorCode, &ev.DurationMs, &details); err != nil {
			panic(http.ErrAbortHandler)
		}
		_ = json.Unmarshal([]byte(details), &ev.Details)
		ev.Details = db.RedactDetails(ev.Details)
		if err = enc.Encode(ev); err != nil {
			return
		}
	}
	if rows.Err() != nil {
		panic(http.ErrAbortHandler)
	}
}

func (s *Service) deleteArchive(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "audit.purge", "audit_archive", id, func(tx *db.Tx) error {
		if e := db.Changed(tx.Exec(ctx, "DELETE FROM audit_archives WHERE id=?", id)); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, "DELETE FROM audit_logs WHERE archive_id=?", id)
		return e
	})
	return nil, err
}
