package notify

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// Run is called by the worker role. A lease covers a single, bounded network attempt.
func (s *Service) Run(ctx context.Context) {
	var workers sync.WaitGroup
	for range 3 {
		workers.Go(func() {
			timer := time.NewTimer(0)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
					worked, e := s.dispatch(ctx)
					if e != nil && ctx.Err() == nil {
						slog.Error("notify: delivery queue unavailable")
					}
					if worked && e == nil {
						timer.Reset(0)
					} else {
						timer.Reset(3 * time.Second)
					}
				}
			}
		})
	}
	defer workers.Wait()
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		if e := s.remind(ctx, time.Now().UTC()); e != nil && ctx.Err() == nil {
			slog.Error("notify: membership reminders unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) remind(ctx context.Context, now time.Time) error {
	st, e := db.Settings(ctx, s.db, s.cfg)
	if e != nil || !st.BillingEnabled {
		return e
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	_, e = s.db.Exec(ctx, `INSERT INTO notify_events(user_id,event_key,event_type,detail,occurred_at)
 SELECT m.user_id,'membership:' || m.expires_at,'membership.expiring',m.expires_at,?
 FROM user_memberships m JOIN notify_recipients u ON u.id=m.user_id
 WHERE u.membership AND m.status='active' AND m.plan_id<>'plan-free' AND m.expires_at>? AND m.expires_at<=?
 ON CONFLICT(user_id,event_key) DO NOTHING`, stamp, stamp, now.UTC().AddDate(0, 0, 15).Format(time.RFC3339Nano))
	return e
}

type delivery struct {
	seq                                            int64
	sub, uid, channel, destination, urlEnc, keyEnc string
	kind, resource, occurred, detail               string
	attempts                                       int
	allowed                                        bool
}

func (d *delivery) id() string { return d.sub + "-" + strconv.FormatInt(d.seq, 10) }

func (s *Service) claim(ctx context.Context) (*delivery, error) {
	var d delivery
	now := time.Now().Unix()
	err := s.db.WithTx(ctx, func(tx *db.Tx) error {
		// Recheck the user, address and current topic on every attempt, including retries.
		stmt := `SELECT d.event_seq,d.subscription_id,d.attempts,s.user_id,s.channel,s.destination,s.url_enc,s.secret_enc,
    e.event_type,e.resource_id,e.occurred_at,e.detail,
    (u.id IS NOT NULL AND (s.channel<>'email' OR s.destination=u.email) AND
    CASE WHEN e.event_type='file.uploaded' THEN u.uploads
         WHEN e.event_type IN ('offline.succeeded','offline.failed') THEN u.tasks
         WHEN e.event_type='membership.expiring' THEN u.membership AND EXISTS
          (SELECT 1 FROM user_memberships m WHERE m.user_id=s.user_id AND m.status='active' AND m.expires_at=e.detail AND m.expires_at>?)
         ELSE u.security_alerts END)
   FROM notify_deliveries d JOIN notify_events e ON d.event_seq=e.seq
   JOIN notify_subscriptions s ON s.id=d.subscription_id AND s.user_id=e.user_id
   LEFT JOIN notify_recipients u ON u.id=s.user_id
   WHERE d.state='pending' AND d.due_at<=? ORDER BY d.due_at,d.event_seq LIMIT 1`
		if s.db.Dialect == db.DialectPostgres {
			stmt += " FOR UPDATE OF d SKIP LOCKED"
		}
		e := tx.QueryRow(ctx, stmt, domain.NowUTC(), now).Scan(&d.seq, &d.sub, &d.attempts, &d.uid, &d.channel, &d.destination, &d.urlEnc, &d.keyEnc, &d.kind, &d.resource, &d.occurred, &d.detail, &d.allowed)
		if e != nil {
			return e
		}
		d.attempts++
		return db.Changed(tx.Exec(ctx, `UPDATE notify_deliveries SET attempts=?,due_at=? WHERE event_seq=? AND subscription_id=? AND state='pending' AND due_at<=?`, d.attempts, now+60, d.seq, d.sub, now))
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

var backoff = [...]time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

func (s *Service) dispatch(ctx context.Context) (bool, error) {
	d, e := s.claim(ctx)
	if e != nil || d == nil {
		return false, e
	}
	state, reason := "sent", ""
	var next int64
	switch {
	case !d.allowed:
		state = "skipped"
	case d.attempts > len(backoff)+1:
		reason = "lease_expired"
	case d.channel == "email":
		c, err := db.Registration(ctx, s.db)
		if err != nil || !mailAvailable(c, d.destination) {
			reason = "smtp_unavailable"
		} else {
			body := titles[d.kind] + "\r\n"
			if d.detail != "" {
				body += d.detail + "\r\n"
			}
			body += d.occurred + "\r\n\r\n可在 MeowPan 的通知订阅中退订。"
			if err = s.mail.send(ctx, c, d.destination, d.id(), titles[d.kind], body); err != nil {
				reason = "smtp_error"
			}
		}
	case d.channel == "webhook":
		reason = s.postWebhook(ctx, d)
	}
	if reason != "" {
		state = "failed"
		if d.attempts <= len(backoff) && retryable(reason) {
			state = "pending"
			next = time.Now().Add(backoff[d.attempts-1]).Unix()
		}
	}
	return true, s.db.WithTx(ctx, func(tx *db.Tx) error {
		res, err := tx.Exec(ctx, `UPDATE notify_deliveries SET state=?,due_at=?,last_error=?
  WHERE event_seq=? AND subscription_id=? AND attempts=? AND state='pending'`, state, next, reason, d.seq, d.sub, d.attempts)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 || state != "failed" {
			return err
		}
		if reason == "http_410" {
			if _, err = tx.Exec(ctx, "DELETE FROM notify_subscriptions WHERE id=?", d.sub); err != nil {
				return err
			}
		}
		if err = db.InsertAudit(ctx, tx, domain.AuditEventDTO{Action: "notify.delivery_failed", Level: "warn", Service: "worker", TargetType: "user", TargetID: d.uid, ErrorCode: reason, Details: map[string]any{"channel": d.channel, "attempts": d.attempts}}); err != nil {
			return err
		}
		detail := titles[d.kind] + "，请检查订阅设置"
		if reason == "http_410" {
			detail = "接收地址已失效，Webhook 已停用"
		}
		_, err = tx.Exec(ctx, `INSERT INTO notify_events(user_id,event_key,event_type,detail,occurred_at)
   VALUES(?,?,?,?,?) ON CONFLICT(user_id,event_key) DO NOTHING`, d.uid, "failed:"+d.id(), d.channel+".failed", detail, domain.NowUTC())
		return err
	})
}

func retryable(code string) bool {
	if !strings.HasPrefix(code, "http_") {
		return true
	}
	return strings.HasPrefix(code, "http_5") || code == "http_408" || code == "http_425" || code == "http_429"
}
