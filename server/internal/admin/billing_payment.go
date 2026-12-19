package admin

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/payments"
)

type billingService struct {
	*Service
	channels map[string]*payments.Gateway
	shareBPS int64
}

func configureBilling(s *Service) *billingService {
	bps, e := strconv.ParseInt(os.Getenv("MEOWPAN_SHARE_BPS"), 10, 64)
	if e != nil || bps < 0 || bps > 10000 {
		bps = 8000
	}
	return &billingService{Service: s, channels: payments.Configured(s.cfg.BaseURL), shareBPS: bps}
}

func (s *billingService) methods(loggedIn bool) []string {
	channels := []string{}
	if loggedIn {
		channels = append(channels, "points")
	}
	for _, name := range []string{"wechat", "alipay", "stripe", "custom"} {
		if s.channels[name] != nil {
			channels = append(channels, name)
		}
	}
	return append(channels, "manual")
}

func (s *billingService) getOrder(r *http.Request) (any, error) {
	o, e := s.orderByID(r.Context(), r.PathValue("id"))
	if e != nil {
		return nil, e
	}
	if o["user_id"] != domain.PrincipalFromContext(r.Context()).UserID {
		return nil, sql.ErrNoRows
	}
	return o, nil
}

func (s *billingService) payOrder(r *http.Request) (any, error) {
	var req struct {
		Method string `json:"payment_method"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	uid := domain.PrincipalFromContext(r.Context()).UserID
	return s.start(r.Context(), r.PathValue("id"), uid, "", req.Method, false)
}

func paymentError() error {
	return domain.NewAPIError(502, "PAYMENT_UNAVAILABLE", "支付渠道暂未确认，请查询订单或重试", true)
}

func (s *billingService) start(ctx context.Context, id, uid, guest, method string, share bool) (map[string]any, error) {
	g := s.channels[method]
	if g == nil && method != "points" && method != "manual" {
		return nil, invalid("payment_method", "支付方式未启用")
	}
	var link string
	var remote payments.Order
	e := s.db.WithTx(ctx, func(tx *db.Tx) error {
		o, e := s.lockedOrder(ctx, tx, id)
		if e != nil {
			return e
		}
		if o.User != uid || o.guest != guest || (uid == "" && guest == "") {
			return sql.ErrNoRows
		}
		if o.Status == "paid" {
			return nil
		}
		if o.Type == "share" && !share {
			return conflict("请从原分享链接继续支付")
		}
		if o.Status != "pending" || o.Payment != "" && o.Payment != method || o.Amount <= 0 || o.item.Group == "grp-admin" || o.Product == "plan-free" {
			return conflict("请检查订单状态和支付方式")
		}
		if method == "points" {
			return o.fulfill(ctx, tx, method, "points:"+o.Number)
		}
		if method == "manual" {
			return db.Changed(tx.Exec(ctx, "UPDATE orders SET payment_method='manual' WHERE id=?", id))
		}
		// Reserve the channel before contacting the provider. Retries use the same merchant order number and expiry.
		until := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
		if o.Until != nil {
			until, e = time.Parse(time.RFC3339Nano, *o.Until)
			if e != nil {
				return e
			}
			if time.Now().After(until) {
				return conflict("付款链接已过期，请重新下单")
			}
		}
		if o.link != "" {
			link, e = s.cfg.OpenSecret(o.link, id)
			return e
		}
		if len(o.Number) > 32 && method == "wechat" {
			return conflict("请重新下单以使用微信支付")
		}
		if method == "stripe" && o.Amount > 99999999 {
			return invalid("payment_method", "超出 Stripe 单笔限额")
		}
		name := o.Name
		if len(name) > 120 {
			name = name[:120]
			for !utf8.ValidString(name) {
				name = name[:len(name)-1]
			}
		}
		remote = payments.Order{Number: o.Number, Name: name, Amount: o.Amount, Until: until}
		return db.Changed(tx.Exec(ctx, "UPDATE orders SET payment_method=?,checkout_until=? WHERE id=?", method, until.Format(time.RFC3339Nano), id))
	})
	if e != nil {
		return nil, e
	}
	if remote.Number != "" {
		link, e = g.Checkout(ctx, remote)
		if e != nil {
			return nil, paymentError()
		}
		sealed, e := s.cfg.Seal(link, id)
		if e != nil {
			return nil, e
		}
		if _, e = s.db.Exec(ctx, "UPDATE orders SET checkout_enc=? WHERE id=? AND status='pending'", sealed, id); e != nil {
			return nil, e
		}
	}
	o, e := s.orderByID(ctx, id)
	if e == nil && o["status"] == "pending" && link != "" {
		o["checkout_url"] = link
	}
	return o, e
}

func (s *billingService) changeOrder(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	id := r.PathValue("id")
	admin := r.Method == "PATCH"
	target := "canceled"
	if admin {
		var req struct {
			Status string
			Method string `json:"payment_method"`
		}
		if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
			return nil, ae
		}
		if req.Method != "" && req.Method != "manual" {
			return nil, invalid("payment_method", "人工操作请选择线下到账")
		}
		target = req.Status
	}
	var refund payments.Order
	var channel string
	fn := func(tx *db.Tx) error {
		o, e := s.lockedOrder(ctx, tx, id)
		if e != nil {
			return e
		}
		if !admin && o.User != uid {
			return sql.ErrNoRows
		}
		if target == o.Status {
			return nil
		}
		switch {
		case target == "canceled" && o.Status == "pending":
			if o.Review != "" && !admin {
				return conflict("订单正在复核")
			}
			if o.Until != nil && *o.Until > domain.NowUTC() {
				return conflict("渠道正在收款，请在付款链接到期后取消")
			}
			return db.Changed(tx.Exec(ctx, "UPDATE orders SET status='canceled',review_by='',checkout_enc='' WHERE id=?", id))
		case admin && target == "refunded" && o.Status == "paid" && o.Payment == "points":
			return o.reverse(ctx, tx, o.Amount)
		case admin && target == "paid" && o.Status == "pending" && (o.Payment == "" || o.Payment == "manual"),
			admin && target == "refunded" && (o.Status == "paid" || o.Status == "expired" && o.Transaction != ""):
			if o.Refunded > 0 {
				return conflict("请在支付渠道完成剩余退款")
			}
			if o.Review == "" {
				return db.Changed(tx.Exec(ctx, `UPDATE orders SET review_by=?,payment_method=CASE WHEN payment_method='' THEN 'manual' ELSE payment_method END WHERE id=?`, uid, id))
			}
			if o.Review == uid {
				return conflict("请另一位管理员复核")
			}
			var active bool
			if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='admin' AND status='active')", o.Review).Scan(&active); e != nil {
				return e
			}
			if !active {
				return db.Changed(tx.Exec(ctx, "UPDATE orders SET review_by=? WHERE id=?", uid, id))
			}
			if target == "paid" {
				return o.fulfill(ctx, tx, "manual", "manual:"+o.Number)
			}
			if o.Payment == "manual" || o.Payment == "mock" {
				return o.reverse(ctx, tx, o.Amount)
			}
			if s.channels[o.Payment] == nil || o.Transaction == "" {
				return conflict("请检查渠道配置及交易号")
			}
			channel = o.Payment
			refund = payments.Order{Number: o.Number, Transaction: o.Transaction, Amount: o.Amount, Name: o.Name}
			return db.Changed(tx.Exec(ctx, "UPDATE orders SET refund_request='processing' WHERE id=?", id))
		case admin && target == "reject" && o.Review != "" && o.Request != "processing":
			return db.Changed(tx.Exec(ctx, "UPDATE orders SET review_by='' WHERE id=?", id))
		}
		return conflict("订单状态无效")
	}
	var e error
	if admin {
		e = s.mutate(r, "order."+target, "order", id, fn)
	} else {
		e = s.db.WithTx(ctx, fn)
	}
	if e != nil {
		return nil, e
	}
	if channel != "" {
		ev, err := s.channels[channel].Refund(ctx, refund)
		if err != nil {
			return nil, paymentError()
		}
		if ev != nil {
			if err = s.accept(ctx, channel, *ev); err != nil {
				return nil, err
			}
		}
	}
	out, e := s.orderByID(ctx, id)
	if e == nil && admin {
		var review string
		if err := s.db.QueryRow(ctx, "SELECT review_by FROM orders WHERE id=?", id).Scan(&review); err != nil {
			return nil, err
		}
		out["review_by"] = review
	}
	return out, e
}

func (s *billingService) notify(w http.ResponseWriter, r *http.Request) {
	channel := r.PathValue("channel")
	g := s.channels[channel]
	if g == nil {
		w.WriteHeader(404)
		return
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if e != nil {
		w.WriteHeader(400)
		return
	}
	ev, e := g.Notify(r.Header, raw)
	if e == nil {
		if err := s.accept(r.Context(), channel, ev); err != nil {
			w.WriteHeader(500)
			return
		}
	} else if !errors.Is(e, payments.ErrIgnored) {
		w.WriteHeader(400)
		return
	}
	if channel == "alipay" {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "success")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *billingService) accept(ctx context.Context, channel string, ev payments.Event) error {
	return s.db.WithTx(ctx, func(tx *db.Tx) error {
		var id string
		if e := tx.QueryRow(ctx, "SELECT id FROM orders WHERE order_no=?", ev.Number).Scan(&id); e != nil {
			return e
		}
		o, e := s.lockedOrder(ctx, tx, id)
		if e != nil {
			return e
		}
		if o.Amount != ev.Amount || o.Payment != channel || ev.Currency != "CNY" || o.Transaction != "" && o.Transaction != ev.Transaction {
			return conflict("支付凭据与订单不符")
		}
		res, e := tx.Exec(ctx, `INSERT INTO payment_events(channel,event_id,order_id,transaction_id,refund_cents,received_at)
 VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`, channel, ev.ID, id, ev.Transaction, ev.Refund, domain.NowUTC())
		if e != nil {
			return e
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			if err != nil {
				return err
			}
			var same bool
			if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM payment_events WHERE channel=? AND event_id=? AND order_id=? AND transaction_id=? AND refund_cents=?)", channel, ev.ID, id, ev.Transaction, ev.Refund).Scan(&same); e != nil {
				return e
			}
			if !same {
				return conflict("渠道通知重复且内容不符")
			}
			return nil
		}
		if o.Status == "refunded" {
			return nil
		}
		// An asynchronous payment may clear after a buyer canceled or replaced
		// the order. Retain the receipt for refund without issuing a second grant.
		if o.Status == "expired" || o.Status == "canceled" {
			refunded := max(o.Refunded, ev.Refund)
			if ev.Incremental {
				refunded = o.Refunded + ev.Refund
			}
			if refunded > o.Amount {
				return conflict("退款超出订单金额")
			}
			status, request := "expired", o.Request
			if request == "" {
				request = "required"
			}
			if refunded == o.Amount {
				status, request = "refunded", ""
			}
			return db.Changed(tx.Exec(ctx, `UPDATE orders SET status=?,paid_at=COALESCE(paid_at,?),transaction_id=?,refunded_cents=?,refund_request=?,checkout_enc='' WHERE id=?`, status, domain.NowUTC(), ev.Transaction, refunded, request, id))
		}
		if o.Status == "pending" {
			if ev.Refund == o.Amount {
				return db.Changed(tx.Exec(ctx, `UPDATE orders SET status='refunded',paid_at=?,transaction_id=?,refunded_cents=amount_cents,checkout_enc='' WHERE id=?`, domain.NowUTC(), ev.Transaction, id))
			}
			if e = o.fulfill(ctx, tx, channel, ev.Transaction); e != nil {
				return e
			}
		}
		total := ev.Refund
		if ev.Incremental {
			total += o.Refunded
		}
		return o.reverse(ctx, tx, total)
	})
}
