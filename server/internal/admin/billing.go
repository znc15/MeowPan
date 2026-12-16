package admin

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"net/http"
	"strings"
	"time"
)

func (s *Service) registerBilling(mux *http.ServeMux, secure func(http.HandlerFunc) http.Handler) {
	user := func(status int, h func(*http.Request) (any, error)) http.Handler {
		return s.authSvc.RequireAuth(s.authSvc.RequireCSRF(respond(status, func(r *http.Request) (any, error) {
			st, e := db.Settings(r.Context(), s.db, s.cfg)
			if e != nil {
				return nil, e
			}
			if !st.BillingEnabled {
				return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "会员服务已关闭", false)
			}
			return h(r)
		})))
	}
	mux.Handle("GET /api/v1/billing/catalog", user(200, s.catalog))
	mux.Handle("GET /api/v1/billing/orders", user(200, s.orders))
	mux.Handle("POST /api/v1/billing/orders", user(201, s.createOrder))
	mux.Handle("POST /api/v1/billing/orders/{id}/pay", user(200, s.changeOrder))
	mux.Handle("POST /api/v1/billing/orders/{id}/cancel", user(200, s.changeOrder))
	mux.Handle("POST /api/v1/billing/redeem", user(200, s.redeem))
	mux.Handle("GET /api/v1/admin/billing/orders", secure(respond(200, s.orders)))
	mux.Handle("PATCH /api/v1/admin/billing/orders/{id}", secure(respond(200, s.changeOrder)))
	mux.Handle("GET /api/v1/admin/billing/plans", secure(respond(200, s.products)))
	mux.Handle("POST /api/v1/admin/billing/plans", secure(respond(201, s.products)))
	mux.Handle("PATCH /api/v1/admin/billing/plans/{id}", secure(respond(200, s.products)))
	mux.Handle("DELETE /api/v1/admin/billing/plans/{id}", secure(respond(204, s.products)))
	mux.Handle("GET /api/v1/admin/billing/packs", secure(respond(200, s.products)))
	mux.Handle("POST /api/v1/admin/billing/packs", secure(respond(201, s.products)))
	mux.Handle("PATCH /api/v1/admin/billing/packs/{id}", secure(respond(200, s.products)))
	mux.Handle("DELETE /api/v1/admin/billing/packs/{id}", secure(respond(204, s.products)))
	mux.Handle("GET /api/v1/admin/billing/redeem-codes", secure(respond(200, s.codes)))
	mux.Handle("POST /api/v1/admin/billing/redeem-codes", secure(respond(201, s.codes)))
	mux.Handle("DELETE /api/v1/admin/billing/redeem-codes/{id}", secure(respond(204, s.codes)))
}

const planSQL = "SELECT id,name,group_id,quota_bytes,monthly_price_cents,yearly_price_cents,benefits_json,enabled FROM membership_plans"
const packSQL = "SELECT id,name,quota_bytes,price_cents,duration_days,enabled FROM storage_packs"

func (s *Service) catalog(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	plans, e := db.Project(ctx, s.db, planSQL+" WHERE enabled=1 ORDER BY quota_bytes")
	if e != nil {
		return nil, e
	}
	packs, e := db.Project(ctx, s.db, packSQL+" WHERE enabled=1 ORDER BY quota_bytes")
	if e != nil {
		return nil, e
	}
	rows, e := db.Project(ctx, s.db, `SELECT COALESCE(m.plan_id,'plan-free') AS plan_id,COALESCE(m.status,'active') AS status,COALESCE(m.starts_at,u.created_at) AS starts_at,m.expires_at,COALESCE(m.auto_renew,0) AS auto_renew,COALESCE(m.extra_quota_bytes,0) AS extra_quota_bytes,u.group_id,u.quota_limit_bytes,u.quota_used_bytes,u.quota_reserved_bytes FROM users u LEFT JOIN user_memberships m ON m.user_id=u.id WHERE u.id=?`, uid)
	if e != nil || len(rows) == 0 {
		return nil, conflict("会员状态不可用")
	}
	return map[string]any{"plans": plans, "packs": packs, "membership": rows[0]}, nil
}

type product struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Group    string          `json:"group_id"`
	Quota    int64           `json:"quota_bytes,string"`
	Monthly  int64           `json:"monthly_price_cents"`
	Yearly   int64           `json:"yearly_price_cents"`
	Price    int64           `json:"price_cents"`
	Days     int             `json:"duration_days"`
	Benefits json.RawMessage `json:"benefits"`
	Enabled  bool            `json:"enabled"`
}

func (s *Service) products(r *http.Request) (any, error) {
	ctx := r.Context()
	plan := strings.Contains(r.Pattern, "/plans")
	query, table := packSQL, "storage_packs"
	if plan {
		query, table = planSQL, "membership_plans"
	}
	if r.Method == "GET" {
		return db.Project(ctx, s.db, query+" ORDER BY quota_bytes")
	}
	id := r.PathValue("id")
	if r.Method == "POST" {
		id = uuid.NewString()
	}
	var result any
	e := s.mutate(r, "billing.product", table, id, func(tx *db.Tx) error {
		if r.Method == "DELETE" {
			if id == "plan-free" {
				return conflict("请保留免费版")
			}
			return db.Changed(tx.Exec(ctx, "DELETE FROM "+table+" WHERE id=?", id))
		}
		p := product{Enabled: true, Benefits: json.RawMessage("[]")}
		if r.Method == "PATCH" {
			rows, e := db.Project(ctx, tx, query+" WHERE id=?", id)
			if e != nil {
				return e
			}
			if len(rows) == 0 {
				return invalid("id", "商品不存在")
			}
			b, _ := json.Marshal(rows[0])
			if e = json.Unmarshal(b, &p); e != nil {
				return e
			}
		}
		if ae := httpwrap.DecodeJSON(r, &p); ae != nil {
			return ae
		}
		if r.Method == "POST" && p.ID != "" {
			id = p.ID
		}
		if strings.TrimSpace(p.Name) == "" || p.Quota <= 0 || p.Quota > 1<<60 || min(p.Monthly, p.Yearly, p.Price) < 0 || p.Days < 0 || p.Days > 36500 {
			return invalid("product", "请检查名称、容量、价格和有效期")
		}
		var e error
		if plan {
			var exists bool
			if tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM groups WHERE id=?)", p.Group).Scan(&exists) != nil || !exists {
				return invalid("group_id", "用户组不存在")
			}
			args := []any{p.Name, p.Group, p.Quota, p.Monthly, p.Yearly, string(p.Benefits), boolInt(p.Enabled), id}
			stmt := "INSERT INTO membership_plans(name,group_id,quota_bytes,monthly_price_cents,yearly_price_cents,benefits_json,enabled,id) VALUES(?,?,?,?,?,?,?,?)"
			if r.Method == "PATCH" {
				stmt = "UPDATE membership_plans SET name=?,group_id=?,quota_bytes=?,monthly_price_cents=?,yearly_price_cents=?,benefits_json=?,enabled=? WHERE id=?"
			}
			e = db.Changed(tx.Exec(ctx, stmt, args...))
		} else {
			stmt := "INSERT INTO storage_packs(name,quota_bytes,price_cents,duration_days,enabled,id) VALUES(?,?,?,?,?,?)"
			if r.Method == "PATCH" {
				stmt = "UPDATE storage_packs SET name=?,quota_bytes=?,price_cents=?,duration_days=?,enabled=? WHERE id=?"
			}
			e = db.Changed(tx.Exec(ctx, stmt, p.Name, p.Quota, p.Price, p.Days, boolInt(p.Enabled), id))
		}
		if e != nil {
			return e
		}
		rows, e := db.Project(ctx, tx, query+" WHERE id=?", id)
		if e == nil && len(rows) > 0 {
			result = rows[0]
		}
		return e
	})
	return result, e
}

const orderSQL = "SELECT id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,payment_method,created_at,paid_at,expires_at FROM orders"

type order struct {
	ID      string  `json:"id"`
	Number  string  `json:"order_no"`
	User    string  `json:"user_id"`
	Type    string  `json:"type"`
	Product string  `json:"product_id"`
	Name    string  `json:"product_name"`
	Cycle   string  `json:"cycle"`
	Amount  int64   `json:"amount_cents"`
	Status  string  `json:"status"`
	Payment string  `json:"payment_method"`
	Created string  `json:"created_at"`
	Paid    *string `json:"paid_at"`
	Expires *string `json:"expires_at"`
}

func (s *Service) orders(r *http.Request) (any, error) {
	if !strings.Contains(r.Pattern, "/admin/") {
		return db.Project(r.Context(), s.db, orderSQL+" WHERE user_id=? ORDER BY created_at DESC", domain.PrincipalFromContext(r.Context()).UserID)
	}
	var f filters
	q := r.URL.Query()
	for _, k := range []string{"user_id", "status", "type", "product_id"} {
		f.equal(k, q.Get(k))
	}
	f.search(q.Get("q"), "order_no", "product_name")
	return paginate(r.Context(), s.db, r, orderSQL, f, "created_at", map[string]string{"amount_cents": "amount_cents", "created_at": "created_at"}, func(sc scanner) (order, error) {
		var o order
		e := sc.Scan(&o.ID, &o.Number, &o.User, &o.Type, &o.Product, &o.Name, &o.Cycle, &o.Amount, &o.Status, &o.Payment, &o.Created, &o.Paid, &o.Expires)
		return o, e
	})
}

func (s *Service) orderByID(ctx context.Context, id string) (any, error) {
	rows, e := db.Project(ctx, s.db, orderSQL+" WHERE id=?", id)
	if e != nil || len(rows) == 0 {
		return nil, conflict("订单不存在")
	}
	return rows[0], nil
}

func loadProduct(ctx context.Context, q db.Reader, kind, id string) (product, error) {
	var p product
	var e error
	switch kind {
	case "plan":
		e = q.QueryRow(ctx, "SELECT name,quota_bytes,monthly_price_cents,yearly_price_cents,group_id FROM membership_plans WHERE enabled=1 AND id=?", id).Scan(&p.Name, &p.Quota, &p.Monthly, &p.Yearly, &p.Group)
		p.ID = id
	case "pack":
		e = q.QueryRow(ctx, "SELECT name,quota_bytes,price_cents,duration_days FROM storage_packs WHERE enabled=1 AND id=?", id).Scan(&p.Name, &p.Quota, &p.Price, &p.Days)
	default:
		return p, invalid("type", "商品类型无效")
	}
	if e != nil {
		return p, invalid("product_id", "商品不存在或已停用")
	}
	return p, nil
}

func (s *Service) createOrder(r *http.Request) (any, error) {
	var req struct {
		Type, Cycle string
		Product     string `json:"product_id"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	p, e := loadProduct(ctx, s.db, req.Type, req.Product)
	if e != nil {
		return nil, e
	}
	switch {
	case req.Type == "plan" && req.Cycle == "monthly":
		p.Price = p.Monthly
	case req.Type == "plan" && req.Cycle == "yearly":
		p.Price = p.Yearly
	case req.Type == "pack" && req.Cycle == "once":
		if p.Price == 0 {
			return nil, invalid("price_cents", "扩容包尚未定价")
		}
	default:
		return nil, invalid("cycle", "计费周期无效")
	}
	id := "ord-" + uuid.NewString()
	_, e = s.db.Exec(ctx, `INSERT INTO orders(id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,quota_bytes,group_id,duration_days,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, id, "MP"+strings.ReplaceAll(id[4:], "-", ""), uid, req.Type, req.Product, p.Name, req.Cycle, p.Price, p.Quota, p.Group, p.Days, domain.NowUTC())
	if e != nil {
		return nil, e
	}
	return s.orderByID(ctx, id)
}

// Calendar subscriptions end on the last valid day when the source month is longer.
func termEnd(start time.Time, cycle string, days int) time.Time {
	months := 0
	switch cycle {
	case "monthly":
		months = 1
	case "yearly":
		months = 12
	default:
		return start.AddDate(0, 0, days)
	}
	next := start.AddDate(0, months, 0)
	if next.Day() != start.Day() {
		next = next.AddDate(0, 0, -next.Day())
	}
	return next
}

// A refund of an earlier term must not leave its time inside later renewals.
func rebaseRenewals(ctx context.Context, tx *db.Tx, uid, plan string) error {
	rows, e := db.Project(ctx, tx, "SELECT source_id,created_at,term_cycle,term_days FROM billing_grants WHERE user_id=? AND plan_id=? AND expires_at IS NOT NULL ORDER BY created_at,source_id", uid, plan)
	if e != nil {
		return e
	}
	var end time.Time
	for _, g := range rows {
		start, e := time.Parse(time.RFC3339Nano, g["created_at"].(string))
		if e != nil {
			return e
		}
		if start.After(end) {
			end = start
		}
		end = termEnd(end, g["term_cycle"].(string), int(g["term_days"].(int64)))
		exp := end.Format(time.RFC3339Nano)
		if _, e = tx.Exec(ctx, "UPDATE billing_grants SET expires_at=? WHERE source_id=? AND user_id=?", exp, g["source_id"], uid); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "UPDATE orders SET expires_at=? WHERE id=? AND user_id=?", exp, g["source_id"], uid); e != nil {
			return e
		}
	}
	return nil
}

func grant(ctx context.Context, tx *db.Tx, uid, source, cycle string, p product) (any, error) {
	now := time.Now().UTC()
	var expiry any
	if cycle == "monthly" || cycle == "yearly" || p.Days > 0 {
		end := now
		if p.ID != "" {
			var prev string
			if e := tx.QueryRow(ctx, "SELECT COALESCE(MAX(expires_at),'') FROM billing_grants WHERE user_id=? AND plan_id=?", uid, p.ID).Scan(&prev); e != nil {
				return nil, e
			}
			if t, e := time.Parse(time.RFC3339Nano, prev); e == nil && t.After(now) {
				end = t
			}
		}
		end = termEnd(end, cycle, p.Days)
		expiry = end.Format(time.RFC3339Nano)
	}
	if _, e := tx.Exec(ctx, "INSERT INTO billing_grants(user_id,source_id,plan_id,group_id,quota_bytes,created_at,expires_at,term_cycle,term_days) VALUES(?,?,?,?,?,?,?,?,?)", uid, source, p.ID, p.Group, p.Quota, now.Format(time.RFC3339Nano), expiry, cycle, p.Days); e != nil {
		return nil, e
	}
	return expiry, db.Recompute(ctx, tx, uid)
}

func (s *Service) changeOrder(r *http.Request) (any, error) {
	ctx := r.Context()
	actor := domain.PrincipalFromContext(ctx)
	id := r.PathValue("id")
	target, method := "paid", "mock"
	admin := r.Method == "PATCH"
	if admin {
		var req struct {
			Status string
			Method string `json:"payment_method"`
		}
		if e := httpwrap.DecodeJSON(r, &req); e != nil {
			return nil, e
		}
		target = req.Status
		method = "manual"
		if req.Method != "" {
			method = req.Method
		}
	} else if strings.HasSuffix(r.Pattern, "/cancel") {
		target = "canceled"
	}
	fn := func(tx *db.Tx) error {
		var uid, status, kind, productID, cycle string
		var p product
		if e := tx.QueryRow(ctx, s.lock("SELECT user_id,status,type,product_id,cycle,quota_bytes,group_id,duration_days FROM orders WHERE id=?"), id).Scan(&uid, &status, &kind, &productID, &cycle, &p.Quota, &p.Group, &p.Days); e != nil {
			return e
		}
		if uid != actor.UserID && !admin {
			return domain.NewAPIError(404, domain.CodeResourceNotFound, "订单不存在", false)
		}
		if status == target {
			return nil
		}
		if status == "pending" && target == "canceled" {
			return db.Changed(tx.Exec(ctx, "UPDATE orders SET status='canceled' WHERE id=?", id))
		}
		if e := db.LockMember(ctx, tx, uid); e != nil {
			return e
		}
		if status == "paid" && target == "refunded" && admin {
			if e := db.Changed(tx.Exec(ctx, "DELETE FROM billing_grants WHERE user_id=? AND source_id=?", uid, id)); e != nil {
				return e
			}
			if kind == "plan" {
				if e := rebaseRenewals(ctx, tx, uid, productID); e != nil {
					return e
				}
			}
			if e := db.Recompute(ctx, tx, uid); e != nil {
				return e
			}
			return db.Changed(tx.Exec(ctx, "UPDATE orders SET status='refunded' WHERE id=?", id))
		}
		if status != "pending" || target != "paid" {
			return conflict("订单状态无效")
		}
		if kind == "plan" {
			p.ID = productID
		}
		end, e := grant(ctx, tx, uid, id, cycle, p)
		if e != nil {
			return e
		}
		return db.Changed(tx.Exec(ctx, "UPDATE orders SET status='paid',paid_at=?,payment_method=?,expires_at=? WHERE id=?", domain.NowUTC(), method, end, id))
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
	return s.orderByID(ctx, id)
}

const codeSQL = "SELECT id,code,type,target_id,quota_bytes,duration_days,max_uses,used_count,expires_at,enabled,created_at FROM redeem_codes"

func (s *Service) codes(r *http.Request) (any, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	if r.Method == "GET" {
		rows, e := db.Project(ctx, s.db, codeSQL+" ORDER BY created_at DESC")
		if e != nil {
			return nil, e
		}
		for _, v := range rows {
			v["code"], e = s.cfg.OpenSecret(v["code"].(string), v["id"].(string))
			if e != nil {
				return nil, e
			}
		}
		return rows, nil
	}
	if r.Method == "DELETE" {
		return nil, s.mutate(r, "codes.delete", "redeem_code", id, func(tx *db.Tx) error { return db.Changed(tx.Exec(ctx, "DELETE FROM redeem_codes WHERE id=?", id)) })
	}
	req := struct {
		Count   int
		Type    string
		Target  string `json:"target_id"`
		Quota   int64  `json:"quota_bytes,string"`
		Days    int    `json:"duration_days"`
		Max     int    `json:"max_uses"`
		Expiry  string `json:"expires_at"`
		Enabled bool
	}{Count: 1, Max: 1, Enabled: true}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	if req.Count < 1 || req.Count > 500 || req.Max < 1 || req.Days < 0 || req.Days > 36500 {
		return nil, invalid("count", "请检查生成数量、使用次数及天数")
	}
	end, e := db.Expiry(req.Expiry)
	if e != nil {
		return nil, e
	}
	if req.Type == "quota" {
		if req.Quota <= 0 || req.Quota > 1<<60 {
			return nil, invalid("quota_bytes", "容量无效")
		}
	} else if _, e = loadProduct(ctx, s.db, req.Type, req.Target); e != nil {
		return nil, e
	}
	var out []map[string]any
	e = s.mutate(r, "codes.generate", "redeem_code", "", func(tx *db.Tx) error {
		for range req.Count {
			b := make([]byte, 15)
			rand.Read(b)
			code := base32.StdEncoding.EncodeToString(b)
			id = config.SecretID("rc", code)
			enc, e := s.cfg.Seal(code, id)
			if e != nil {
				return e
			}
			if _, e := tx.Exec(ctx, "INSERT INTO redeem_codes(id,code,type,target_id,quota_bytes,duration_days,max_uses,expires_at,enabled,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)", id, enc, req.Type, req.Target, req.Quota, req.Days, req.Max, end, boolInt(req.Enabled), domain.NowUTC()); e != nil {
				return e
			}
			row, e := db.Project(ctx, tx, codeSQL+" WHERE id=?", id)
			if e != nil {
				return e
			}
			row[0]["code"] = code
			out = append(out, row...)
		}
		return nil
	})
	return out, e
}

func (s *Service) redeem(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	var req struct{ Code string }
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	e := s.db.WithTx(ctx, func(tx *db.Tx) error {
		var id, kind, target string
		var days int
		var p product
		if e := tx.QueryRow(ctx, s.lock("SELECT id,type,target_id,quota_bytes,duration_days FROM redeem_codes WHERE id=? AND enabled=1 AND used_count<max_uses AND (expires_at IS NULL OR expires_at>?)"), config.SecretID("rc", strings.ToUpper(strings.TrimSpace(req.Code))), domain.NowUTC()).Scan(&id, &kind, &target, &p.Quota, &days); e != nil {
			return invalid("code", "兑换码无效或已过期")
		}
		if e := db.LockMember(ctx, tx, uid); e != nil {
			return e
		}
		var used bool
		if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM billing_grants WHERE user_id=? AND source_id=?)", uid, id).Scan(&used); e != nil {
			return e
		}
		if used {
			return conflict("已使用该兑换码")
		}
		if kind != "quota" {
			var e error
			p, e = loadProduct(ctx, tx, kind, target)
			if e != nil {
				return e
			}
		}
		if days > 0 {
			p.Days = days
		}
		if _, e := grant(ctx, tx, uid, id, "once", p); e != nil {
			return e
		}
		return db.Changed(tx.Exec(ctx, "UPDATE redeem_codes SET used_count=used_count+1 WHERE id=? AND used_count<max_uses", id))
	})
	if e != nil {
		return nil, e
	}
	return s.catalog(r)
}
