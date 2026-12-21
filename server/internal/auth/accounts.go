package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const accountCookie = "meowpan_accounts"

type addAccountKey struct{}

// WithAccountAddition marks an explicit, CSRF-checked login on an existing device.
func WithAccountAddition(ctx context.Context) context.Context {
	return context.WithValue(ctx, addAccountKey{}, true)
}

func (s *Service) addAccount(w http.ResponseWriter, r *http.Request) {
	if domain.PrincipalFromContext(r.Context()).TokenScope != "" {
		httpwrap.WriteError(w, r, denied())
		return
	}
	s.handleLogin(w, r.WithContext(WithAccountAddition(r.Context())))
}

func accountKey(r *http.Request) string {
	c, err := r.Cookie(accountCookie)
	if err != nil || c.Value == "" {
		return ""
	}
	return hashToken(c.Value)
}

// A second HttpOnly credential is required in addition to the active session.
// Keep the original idle, absolute and recent-auth timestamps of parked sessions.
func (s *Service) park(ctx context.Context, tx *db.Tx, r *http.Request, previous, set string) error {
	p := domain.PrincipalFromContext(ctx)
	if p == nil || p.SessionID == "" || set == "" {
		return denied()
	}
	res, e := tx.Exec(ctx, `UPDATE sessions SET parked=1,account_set=?
 WHERE id=? AND token_hash=? AND parked=0 AND revoked_at IS NULL
 AND account_set=?`, set, p.SessionID, hashToken(cookieToken(r)), previous)
	if e != nil {
		return e
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return accountUnavailable()
	}
	return nil
}

func (s *Service) accounts(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if p.TokenScope != "" {
		return nil, denied()
	}
	set := accountKey(r)
	if r.Method == "DELETE" {
		targetID := r.PathValue("id")
		var targetHash string
		_ = s.database.QueryRow(ctx, `SELECT token_hash FROM sessions WHERE id=? AND parked=1 AND account_set=?`, targetID, set).Scan(&targetHash)
		res, e := s.database.Exec(ctx, `UPDATE sessions SET revoked_at=? WHERE id=? AND parked=1 AND revoked_at IS NULL AND account_set=? AND account_set<>''
    AND EXISTS (SELECT 1 FROM sessions WHERE id=? AND account_set=? AND parked=0 AND revoked_at IS NULL)`, domain.NowUTC(), targetID, set, p.SessionID, set)
		if e != nil {
			return nil, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, accountUnavailable()
		}
		s.EvictSession(ctx, targetHash)
		s.recordAudit(r, "auth.account_remove", p.UserID, p.Role, "session", targetID, nil)
		return nil, nil
	}
	rows, e := s.database.Query(ctx, `SELECT s.id,u.name,u.email,s.id=?,s.idle_expires_at,s.expires_at
 FROM sessions s JOIN users u ON s.user_id=u.id WHERE u.status='active' AND s.revoked_at IS NULL
 AND (s.id=? OR (s.parked=1 AND s.account_set<>'' AND s.account_set=?
 AND EXISTS (SELECT 1 FROM sessions WHERE id=? AND account_set=? AND parked=0 AND revoked_at IS NULL)))
 ORDER BY s.parked,s.last_seen_at DESC`, p.SessionID, p.SessionID, set, p.SessionID, set)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, email, idle, expires string
		var current bool
		if e = rows.Scan(&id, &name, &email, &current, &idle, &expires); e != nil {
			return nil, e
		}
		if _, ok := sessionLive(idle, expires); ok {
			out = append(out, map[string]any{"id": id, "name": name, "email": email, "current": current})
		}
	}
	return out, rows.Err()
}

func sessionLive(idle, expires string) (time.Time, bool) {
	a, ok := parseTime(idle)
	b, valid := parseTime(expires)
	now := time.Now()
	return b, ok && valid && a.After(now) && b.After(now)
}

func accountUnavailable() *domain.APIError {
	return domain.NewAPIError(404, domain.CodeResourceNotFound, "账号已下线，请重新添加", false)
}

func (s *Service) switchAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	set := accountKey(r)
	if p.TokenScope != "" || set == "" {
		httpwrap.WriteError(w, r, denied())
		return
	}
	token, e := randomTokenHex(32)
	if e != nil {
		httpwrap.WriteError(w, r, internalError())
		return
	}
	csrf, e := randomTokenHex(32)
	if e != nil {
		httpwrap.WriteError(w, r, internalError())
		return
	}
	id := r.PathValue("id")
	var expiresAt time.Time
	var uid, role string
	e = s.database.WithTx(ctx, func(tx *db.Tx) error {
		if err := s.park(ctx, tx, r, set, set); err != nil {
			return err
		}
		var idle, expires string
		err := tx.QueryRow(ctx, s.forUpdate(`SELECT s.idle_expires_at,s.expires_at,u.id,u.role
  FROM sessions s JOIN users u ON s.user_id=u.id WHERE s.id=? AND s.id<>? AND s.parked=1
  AND s.account_set=? AND s.revoked_at IS NULL AND u.status='active'`), id, p.SessionID, set).Scan(&idle, &expires, &uid, &role)
		if errors.Is(err, sql.ErrNoRows) {
			return accountUnavailable()
		}
		if err != nil {
			return err
		}
		var live bool
		expiresAt, live = sessionLive(idle, expires)
		if !live {
			return accountUnavailable()
		}
		now := time.Now().UTC()
		next := now.Add(s.idleTTL())
		if next.After(expiresAt) {
			next = expiresAt
		}
		_, err = tx.Exec(ctx, `UPDATE sessions SET parked=0,token_hash=?,csrf_token=?,last_seen_at=?,idle_expires_at=? WHERE id=?`, hashToken(token), csrf, formatTime(now), formatTime(next), id)
		return err
	})
	if e != nil {
		httpwrap.WriteError(w, r, apiErrorFrom(e))
		return
	}
	if tok := cookieToken(r); tok != "" {
		s.EvictSession(ctx, hashToken(tok))
	}
	s.setSessionCookie(w, token, expiresAt, false)
	s.recordAudit(r, "auth.account_switch", uid, role, "session", id, nil)
	httpwrap.WriteJSON(w, r, 200, map[string]string{"csrf_token": csrf})
}
