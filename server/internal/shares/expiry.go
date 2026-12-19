package shares

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type expiryFields struct {
	ExpiresAt     json.RawMessage `json:"expires_at"`
	ExpiresInDays json.RawMessage `json:"expires_in_days"`
}

func (f expiryFields) resolve(now time.Time) (*string, *domain.APIError) {
	if (f.ExpiresAt == nil) == (f.ExpiresInDays == nil) {
		return nil, errInvalid("请指定到期时间或有效天数，二选一")
	}
	var at time.Time
	if f.ExpiresAt != nil {
		if json.Unmarshal(f.ExpiresAt, &at) != nil || !at.After(now) || at.UTC().Year() > 9999 {
			return nil, errInvalid("请选择晚于当前时间的到期时间")
		}
	} else {
		var days *int
		// Use calendar days in UTC; multiplying a day count by time.Hour can overflow.
		end := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
		if json.Unmarshal(f.ExpiresInDays, &days) != nil || days == nil || *days < 0 || int64(*days) > (end.Unix()-now.Unix()-1)/86400 {
			return nil, errInvalid("有效天数超出范围")
		}
		if *days == 0 {
			return nil, nil
		}
		at = now.UTC().AddDate(0, 0, *days)
	}
	stamp := at.UTC().Format(time.RFC3339Nano)
	return &stamp, nil
}

func (s *Service) editableLink(r *http.Request, renew bool) (*shareRow, *domain.APIError) {
	ctx := r.Context()
	sh, ae := s.loadOwnedShare(ctx, domain.PrincipalFromContext(ctx).UserID, r.PathValue("id"))
	if ae != nil {
		return nil, ae
	}
	if sh.RevokedAt != nil || (!renew && !sh.active()) {
		return nil, errNotFound()
	}
	// Authentication refreshes the caller's benefits. The source owner may be offline.
	if sh.SourceID != "" {
		var owner string
		if err := s.database.QueryRow(ctx, "SELECT owner_id FROM shares WHERE id=?", sh.SourceID).Scan(&owner); err != nil {
			return nil, asError(err)
		}
		if err := s.database.ExpireBenefits(ctx, owner); err != nil {
			return nil, asError(err)
		}
	}
	return sh, nil
}

func (s *Service) checkLinkEdit(ctx context.Context, tx *db.Tx, sh *shareRow, next *string) error {
	var limit *string
	if sh.SourceID != "" {
		// Lock the source before its child, in the same order as shortening a source.
		query := "SELECT expires_at FROM shares WHERE id=?"
		if s.database.Dialect == db.DialectPostgres {
			query += " FOR UPDATE"
		}
		if err := tx.QueryRow(ctx, query, sh.SourceID).Scan(&limit); err != nil {
			return err
		}
	}
	st, err := db.Settings(ctx, tx, s.cfg)
	if err != nil {
		return err
	}
	// openShare resolves the original node owner for delegated links. Keep the
	// editing owner and the previous expiry intact for the conditional write.
	candidate := *sh
	candidate.ExpiresAt = next
	sc, ae := openShare(ctx, tx, &candidate, st)
	if ae != nil {
		return ae
	}
	if sh.Collection != "" {
		var live bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM share_items i JOIN nodes n ON n.id=i.node_id
			WHERE i.share_id=? AND n.owner_id=? AND n.deleted_at IS NULL)`, sh.ID, sh.OwnerID).Scan(&live); err != nil {
			return err
		}
		if !live {
			return errNotFound()
		}
	}
	if sh.SourceID != "" && !sc.Root.visible() {
		return errNotFound()
	}
	if limit != nil && laterExpiry(next, limit) {
		ae := errInvalid("有效期超出原分享的到期时间")
		ae.Params = map[string]any{"source_expires_at": *limit}
		return ae
	}
	return nil
}

func laterExpiry(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b != nil
	}
	x, _ := time.Parse(time.RFC3339Nano, *a)
	y, _ := time.Parse(time.RFC3339Nano, *b)
	return x.After(y)
}

func (s *Service) updateExpiry(r *http.Request) (any, error) {
	var req struct {
		Current json.RawMessage `json:"current_expires_at"`
		expiryFields
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	var current *time.Time
	if json.Unmarshal(req.Current, &current) != nil {
		return nil, errInvalid("请提供当前到期时间或 null")
	}
	sh, ae := s.editableLink(r, true)
	if ae != nil {
		return nil, ae
	}
	var previous time.Time
	if sh.ExpiresAt != nil {
		previous, _ = time.Parse(time.RFC3339Nano, *sh.ExpiresAt)
	}
	if (sh.ExpiresAt == nil) != (current == nil) || current != nil && !current.Equal(previous) {
		return nil, stale()
	}
	now := time.Now().UTC()
	next, ae := req.resolve(now)
	if ae != nil {
		return nil, ae
	}
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		if err := s.checkLinkEdit(ctx, tx, sh, next); err != nil {
			return err
		}
		stamp := now.Format(time.RFC3339Nano)
		res, err := tx.Exec(ctx, `UPDATE shares SET expires_at=?,updated_at=?
			WHERE id=? AND owner_id=? AND revoked_at IS NULL AND auth_version=?
			AND expires_at IS NOT DISTINCT FROM ?`, next, stamp, sh.ID, p.UserID, sh.AuthVersion, sh.ExpiresAt)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return stale()
		}
		// Extending or renewing a source never extends an existing delegation.
		if sh.SourceID == "" && laterExpiry(sh.ExpiresAt, next) {
			later := "julianday(expires_at)>julianday(?)"
			if s.database.Dialect == db.DialectPostgres {
				later = "expires_at::timestamptz > ?::timestamptz"
			}
			if _, err := tx.Exec(ctx, `UPDATE shares SET expires_at=?,updated_at=?
				WHERE source_share_id=? AND revoked_at IS NULL AND (expires_at IS NULL OR `+later+")", next, stamp, sh.ID, next); err != nil {
				return err
			}
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{
			ActorID: p.UserID, ActorRole: p.Role, Action: "share.expiry.update", TargetType: "share", TargetID: sh.ID,
			RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx),
			Details: map[string]any{"previous_expires_at": sh.ExpiresAt, "expires_at": next},
		})
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"expires_at": next}, nil
}
