package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func account(uid string) string { return "user:" + uid }

func transfer(ctx context.Context, tx *db.Tx, source, reason, from, to string, n int64, release *string) error {
	if n == 0 {
		return nil
	}
	_, e := tx.Exec(ctx, `INSERT INTO point_transfers(id,source_id,reason,debit,credit,points,created_at,release_at)
 VALUES(?,?,?,?,?,?,?,?)`, uuid.NewString(), source, reason, from, to, n, domain.NowUTC(), release)
	return e
}

func balance(ctx context.Context, q db.Reader, uid string) (available, frozen int64, err error) {
	now := domain.NowUTC()
	err = q.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN release_at IS NULL OR release_at<=? THEN delta ELSE 0 END),0),
 COALESCE(SUM(CASE WHEN release_at>? THEN delta ELSE 0 END),0) FROM point_entries WHERE account=?`, now, now, account(uid)).Scan(&available, &frozen)
	return
}

func (s *billingService) wallet(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	var result any
	err := s.db.WithTx(ctx, func(tx *db.Tx) error {
		available, frozen, e := balance(ctx, tx, uid)
		if e != nil {
			return e
		}
		page, e := httpwrap.History(r, tx, 50, "SELECT COUNT(*) FROM point_entries WHERE account=?", account(uid))
		if e != nil {
			return e
		}
		entries, e := db.Project(ctx, tx, `SELECT id,source_id,reason,delta,created_at,release_at FROM point_entries WHERE account=? ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?`, account(uid), page.Limit, page.Offset)
		if e != nil {
			return e
		}
		result = page.Result(map[string]any{"available": available, "frozen": frozen, "entries": entries, "channels": s.methods(true), "share_bps": s.shareBPS})
		return nil
	})
	return result, err
}

func (s *billingService) reconcile(r *http.Request) (any, error) {
	ctx := r.Context()
	groups, e := db.Project(ctx, s.db, `SELECT payment_method,COUNT(*) AS order_count,
 CAST(SUM(amount_cents) AS BIGINT) AS gross_cents,CAST(SUM(refunded_cents) AS BIGINT) AS refunded_cents
 FROM orders WHERE payment_method<>'mock' AND (status IN ('paid','refunded') OR refund_request<>'') GROUP BY payment_method ORDER BY payment_method`)
	if e != nil {
		return nil, e
	}
	totals, e := db.Project(ctx, s.db, `SELECT CAST(COALESCE(SUM(delta),0) AS BIGINT) AS net_points,
 CAST(COALESCE(SUM(CASE WHEN release_at>? THEN delta ELSE 0 END),0) AS BIGINT) AS frozen_points
 FROM point_entries WHERE account LIKE 'user:%'`, domain.NowUTC())
	if e != nil {
		return nil, e
	}
	const discrepancyFrom = ` FROM orders o
 WHERE (o.status='expired' AND o.refund_request<>'') OR o.status IN ('paid','refunded') AND (
 (o.payment_method IN ('alipay','wechat','stripe','custom') AND NOT EXISTS(SELECT 1 FROM payment_events e WHERE e.order_id=o.id AND e.transaction_id=o.transaction_id))
 OR (o.payment_method='points' AND o.amount_cents-o.refunded_cents<>COALESCE((SELECT SUM(delta) FROM point_entries p WHERE p.account='sales' AND p.source_id=o.id),0))
 OR (o.type='points' AND o.amount_cents-o.refunded_cents<>COALESCE((SELECT SUM(delta) FROM point_entries p WHERE p.account='user:'||o.user_id AND p.source_id=o.id),0))
 OR (o.type='share' AND o.seller_points-CAST(o.seller_points*o.refunded_cents/o.amount_cents AS BIGINT)<>COALESCE((SELECT SUM(delta) FROM point_entries p WHERE p.account='user:'||o.seller_id AND p.source_id=o.id),0))
 OR (o.status='paid' AND o.type IN ('plan','pack') AND NOT EXISTS(SELECT 1 FROM billing_grants g WHERE g.source_id=o.id AND g.user_id=o.user_id)))
`
	page, e := httpwrap.History(r, s.db, 100, "SELECT COUNT(*)"+discrepancyFrom)
	if e != nil {
		return nil, e
	}
	discrepancies, e := db.Project(ctx, s.db, "SELECT o.id,o.order_no,o.payment_method,o.transaction_id"+discrepancyFrom+
		" ORDER BY o.created_at DESC, o.id DESC LIMIT ? OFFSET ?", page.Limit, page.Offset)
	if e != nil {
		return nil, e
	}
	return page.Result(map[string]any{"channels": s.methods(true), "groups": groups, "wallets": totals[0], "discrepancies": discrepancies, "share_bps": s.shareBPS}), nil
}

type settlement struct {
	order
	guest, seller, link string
	share               int64
	release             *string
	item                product
}

func (s *billingService) lockedOrder(ctx context.Context, tx *db.Tx, id string) (*settlement, error) {
	o := &settlement{}
	e := tx.QueryRow(ctx, s.lock(`SELECT id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,payment_method,transaction_id,
 quota_bytes,group_id,duration_days,refunded_cents,guest_id,seller_id,seller_points,release_at,checkout_until,checkout_enc,refund_request FROM orders WHERE id=?`), id).
		Scan(&o.ID, &o.Number, &o.User, &o.Type, &o.Product, &o.Name, &o.Cycle, &o.Amount, &o.Status, &o.Payment, &o.Transaction, &o.item.Quota, &o.item.Group, &o.item.Days, &o.Refunded, &o.guest, &o.seller, &o.share, &o.release, &o.Until, &o.link, &o.Request)
	if o.Type == "plan" {
		o.item.ID = o.Product
	}
	return o, e
}

func (o *settlement) fulfill(ctx context.Context, tx *db.Tx, method, reference string) error {
	if o.Status != "pending" || o.Amount < 1 || o.item.Group == "grp-admin" || o.Product == "plan-free" {
		return conflict("订单不符合付款条件")
	}
	if method == "points" {
		if o.Type == "points" || o.User == "" {
			return invalid("payment_method", "请选择其他支付方式")
		}
		// All spends and chargebacks lock the account before reading its spendable balance.
		if e := db.Changed(tx.Exec(ctx, "UPDATE users SET group_id=group_id WHERE id=?", o.User)); e != nil {
			return e
		}
		n, _, e := balance(ctx, tx, o.User)
		if e != nil {
			return e
		}
		if n < o.Amount {
			return conflict("可用积分不足")
		}
		if e = transfer(ctx, tx, o.ID, "purchase", account(o.User), "sales", o.Amount, nil); e != nil {
			return e
		}
	}
	var end any
	switch o.Type {
	case "plan", "pack":
		if e := db.LockMember(ctx, tx, o.User); e != nil {
			return e
		}
		var err error
		end, err = grant(ctx, tx, o.User, o.ID, o.Cycle, o.item)
		if err != nil {
			return err
		}
	case "points":
		if e := transfer(ctx, tx, o.ID, "topup", "issuance", account(o.User), o.Amount, nil); e != nil {
			return e
		}
	case "share":
		at := time.Now().UTC().Add(7 * 24 * time.Hour).Format(time.RFC3339Nano)
		o.release = &at
		if e := transfer(ctx, tx, o.ID, "share", "commission", account(o.seller), o.share, o.release); e != nil {
			return e
		}
	default:
		return conflict("订单类型无效")
	}
	o.Status, o.Payment, o.Transaction = "paid", method, reference
	return db.Changed(tx.Exec(ctx, `UPDATE orders SET status='paid',payment_method=?,transaction_id=?,paid_at=?,expires_at=?,release_at=?,checkout_enc='' WHERE id=? AND status='pending'`, method, reference, domain.NowUTC(), end, o.release, o.ID))
}

// Indivisible access and capacity grants run until the entire purchase is reversed.
// Reverse a proportion of divisible credits using cumulative totals to avoid rounding drift.
func (o *settlement) reverse(ctx context.Context, tx *db.Tx, total int64) error {
	if total <= o.Refunded {
		return nil
	}
	if o.Status != "paid" || total > o.Amount {
		return conflict("退款金额与订单不符")
	}
	delta := total - o.Refunded
	if o.Payment == "points" {
		if e := transfer(ctx, tx, o.ID, "refund", "sales", account(o.User), delta, nil); e != nil {
			return e
		}
	}
	switch o.Type {
	case "points", "share":
		uid, n, reason, dest := o.User, delta, "topup_refund", "issuance"
		if o.Type == "share" {
			uid, n, reason, dest = o.seller, o.share*total/o.Amount-o.share*o.Refunded/o.Amount, "share_refund", "commission"
		}
		if _, e := tx.Exec(ctx, "UPDATE users SET group_id=group_id WHERE id=?", uid); e != nil {
			return e
		}
		if e := transfer(ctx, tx, o.ID, reason, account(uid), dest, n, o.release); e != nil {
			return e
		}
	case "plan", "pack":
		if total == o.Amount {
			if e := db.LockMember(ctx, tx, o.User); e != nil {
				return e
			}
			if _, e := tx.Exec(ctx, "DELETE FROM billing_grants WHERE user_id=? AND source_id=?", o.User, o.ID); e != nil {
				return e
			}
			if o.Type == "plan" {
				if e := rebaseRenewals(ctx, tx, o.User, o.Product); e != nil {
					return e
				}
			}
			if e := db.Recompute(ctx, tx, o.User); e != nil {
				return e
			}
		}
	}
	if total == o.Amount {
		o.Status = "refunded"
	}
	return db.Changed(tx.Exec(ctx, "UPDATE orders SET status=?,refunded_cents=?,refund_request='' WHERE id=?", o.Status, total, o.ID))
}
