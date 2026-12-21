package db

import (
	"context"
	"math"

	"github.com/meowpan/server/internal/domain"
)

func LockMember(ctx context.Context, tx *Tx, uid string) error {
	// Serialize grants across simultaneous orders, redemptions, refunds and expiry.
	if err := Changed(tx.Exec(ctx, "UPDATE users SET group_id=group_id WHERE id=?", uid)); err != nil {
		return err
	}
	// Admin edits update users directly. Preserve changes from the last applied
	// grant before expiring or refunding it, without adopting the grant as base.
	_, e := tx.Exec(ctx, `INSERT INTO user_memberships(user_id,plan_id,status,starts_at,base_group_id,base_quota_bytes)
 SELECT id,'plan-free','active',?,group_id,quota_limit_bytes FROM users WHERE id=? ON CONFLICT(user_id) DO UPDATE SET
 base_group_id=CASE WHEN excluded.base_group_id<>COALESCE(
   (SELECT group_id FROM billing_grants WHERE user_id=? AND settled=0 AND plan_id<>'' ORDER BY created_at DESC,source_id DESC LIMIT 1),
   user_memberships.base_group_id) THEN excluded.base_group_id ELSE user_memberships.base_group_id END,
 base_quota_bytes=CASE WHEN excluded.base_quota_bytes<>user_memberships.extra_quota_bytes+COALESCE(
   (SELECT quota_bytes FROM billing_grants WHERE user_id=? AND settled=0 AND plan_id<>'' ORDER BY created_at DESC,source_id DESC LIMIT 1),
   user_memberships.base_quota_bytes) THEN excluded.base_quota_bytes ELSE user_memberships.base_quota_bytes END`, domain.NowUTC(), uid, uid, uid)
	return e
}

func Recompute(ctx context.Context, tx *Tx, uid string) error {
	var plan, group, start string
	var limit, extra int64
	var end *string
	now := domain.NowUTC()
	if e := tx.QueryRow(ctx, "SELECT base_group_id,base_quota_bytes,starts_at FROM user_memberships WHERE user_id=?", uid).Scan(&group, &limit, &start); e != nil {
		return e
	}
	rows, e := tx.Query(ctx, "SELECT plan_id,group_id,quota_bytes,created_at,expires_at FROM billing_grants WHERE user_id=? AND (expires_at IS NULL OR expires_at>?) ORDER BY created_at DESC,source_id DESC", uid, now)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, g, created string
		var exp *string
		var n int64
		if e = rows.Scan(&id, &g, &n, &created, &exp); e != nil {
			return e
		}
		if id == "" {
			if n > 1<<62-extra {
				return domain.NewAPIError(400, domain.CodeInvalidArgument, "扩容量超限", false)
			}
			extra += n
		} else if plan == "" {
			plan, group, limit, start, end = id, g, n, created, exp
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if limit > math.MaxInt64-extra {
		return domain.NewAPIError(400, domain.CodeInvalidArgument, "配额超限", false)
	}
	if plan == "" {
		plan = "plan-free"
	}
	if _, e = tx.Exec(ctx, "UPDATE user_memberships SET plan_id=?,starts_at=?,expires_at=?,extra_quota_bytes=? WHERE user_id=?", plan, start, end, extra, uid); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, "UPDATE billing_grants SET settled=1 WHERE user_id=? AND expires_at<=?", uid, now); e != nil {
		return e
	}
	if err := Changed(tx.Exec(ctx, "UPDATE users SET group_id=?,quota_limit_bytes=?,updated_at=? WHERE id=?", group, limit+extra, now, uid)); err != nil {
		return err
	}
	tx.MarkUserAuthDirty(uid)
	return nil
}

func (d *DB) ExpireBenefits(ctx context.Context, uid string) error {
	var due bool
	e := d.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM billing_grants WHERE user_id=? AND settled=0 AND expires_at<=?)", uid, domain.NowUTC()).Scan(&due)
	if e != nil || !due {
		return e
	}
	return d.WithTx(ctx, func(tx *Tx) error {
		if e := LockMember(ctx, tx, uid); e != nil {
			return e
		}
		return Recompute(ctx, tx, uid)
	})
}
