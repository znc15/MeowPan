package admin

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/shares"
)

const receiptCookie = "mp_share_receipt"

// Unsubmitted orders follow the listing price. A reserved channel keeps
// its snapshot until checkout expires; manual review keeps it until resolved.
func staleShareOrder(o order, price int64, now string) bool {
	if o.Status != "pending" || o.Review != "" {
		return false
	}
	if o.Until != nil {
		return *o.Until <= now
	}
	return o.Amount != price && (o.Payment == "" || o.Payment == "manual")
}

func (s *billingService) shareCheckout(w http.ResponseWriter, r *http.Request) {
	handler := respond(200, func(r *http.Request) (any, error) {
		ctx := r.Context()
		st, e := db.Settings(ctx, s.db, s.cfg)
		if e != nil {
			return nil, e
		}
		if !st.BillingEnabled {
			return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "支付服务已关闭", false)
		}
		shareID, e := shares.NewService(s.db, s.cfg, s.authSvc, s.storageReg).CheckoutShare(r)
		if e != nil {
			return nil, e
		}

		var uid, receipt, guest string
		if p := domain.PrincipalFromContext(ctx); p != nil {
			uid = p.UserID
		}
		if c, err := r.Cookie(receiptCookie); err == nil {
			receipt = c.Value
		}
		if uid == "" {
			if receipt == "" {
				if r.Method == "POST" {
					return nil, conflict("请允许浏览器保存购买凭据后刷新")
				}
				b := make([]byte, 32)
				rand.Read(b)
				receipt = base64.RawURLEncoding.EncodeToString(b)
				same, secure := http.SameSiteLaxMode, s.cfg.CookieSecure
				if s.cfg.CookieSameSite == "none" {
					same, secure = http.SameSiteNoneMode, true
				}
				http.SetCookie(w, &http.Cookie{Name: receiptCookie, Value: receipt, Path: "/api/v1/public/shares", HttpOnly: true, Secure: secure, SameSite: same, MaxAge: 365 * 86400})
			}
			guest = config.SecretID("guest", receipt)
		}
		purchased, e := s.db.SharePurchased(ctx, shareID, uid, receipt)
		if e != nil {
			return nil, e
		}
		if purchased {
			return map[string]any{"paid": true}, nil
		}
		var req struct {
			Method string `json:"payment_method"`
			Price  int64  `json:"price_cents"`
		}
		if r.Method == "POST" {
			if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
				return nil, ae
			}
			if req.Method != "manual" && (req.Method != "points" || uid == "") && s.channels[req.Method] == nil {
				return nil, invalid("payment_method", "支付方式未启用")
			}
		}
		var price int64
		var owner, id string
		e = s.db.WithTx(ctx, func(tx *db.Tx) error {
			if e := tx.QueryRow(ctx, s.lock(`SELECT s.owner_id,p.price_cents FROM shares s JOIN share_prices p ON p.share_id=s.id
 WHERE s.id=? AND s.revoked_at IS NULL AND (s.expires_at IS NULL OR s.expires_at>?)`), shareID, domain.NowUTC()).Scan(&owner, &price); e != nil {
				return e
			}
			if owner == uid || price <= 0 {
				return conflict("该分享无需购买")
			}
			if r.Method == "POST" && req.Price != price {
				return conflict("分享价格已更新，请刷新")
			}

			var prior order
			e := tx.QueryRow(ctx, s.lock(`SELECT id,status,amount_cents,payment_method,review_by,checkout_until
 FROM orders WHERE type='share' AND product_id=? AND user_id=? AND guest_id=? AND status IN ('pending','paid')`),
				shareID, uid, guest).Scan(&prior.ID, &prior.Status, &prior.Amount, &prior.Payment, &prior.Review, &prior.Until)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			now := domain.NowUTC()
			if e == nil && !staleShareOrder(prior, price, now) {
				if r.Method == "POST" && prior.Status == "pending" && prior.Amount != price {
					return conflict("原订单正在收款或复核，请等待确认")
				}
				id = prior.ID
				return nil
			}
			if r.Method != http.MethodPost {
				return nil
			}
			if prior.ID != "" {
				if err := db.Changed(tx.Exec(ctx, "UPDATE orders SET status='expired',checkout_enc='' WHERE id=? AND status='pending'", prior.ID)); err != nil {
					return err
				}
			}
			var no string
			id, no = newOrderID()
			_, e = tx.Exec(ctx, `INSERT INTO orders(id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,quota_bytes,group_id,duration_days,created_at,guest_id,seller_id,seller_points)
 VALUES(?,?,?,'share',?,'分享访问权限','once',?,0,'',0,?,?,?,?)`, id, no, uid, shareID, price, now, guest, owner, price*s.shareBPS/10000)
			return e
		})
		if e != nil {
			return nil, e
		}
		out := map[string]any{"paid": false, "channels": s.methods(uid != ""), "price_cents": price}
		if uid != "" {
			available, _, e := balance(ctx, s.db, uid)
			if e != nil {
				return nil, e
			}
			out["available"] = available
		}
		if id != "" {
			var o map[string]any
			if r.Method == "POST" {
				o, e = s.start(ctx, id, uid, guest, req.Method, true)
			} else {
				o, e = s.orderByID(ctx, id)
			}
			if e != nil {
				return nil, e
			}
			out["paid"] = o["status"] == "paid"
			out["order"] = o
		}
		return out, nil
	})
	if domain.PrincipalFromContext(r.Context()) != nil && r.Method == "POST" {
		s.authSvc.RequireCSRF(handler).ServeHTTP(w, r)
		return
	}
	handler.ServeHTTP(w, r)
}
