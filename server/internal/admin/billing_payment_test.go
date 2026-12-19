package admin

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/payments"
)

type billingJSON map[string]any

func billingCall(e *adminEnv, method, path, body, uid string, status int) billingJSON {
	e.t.Helper()
	role := "user"
	if uid == "usr-admin" {
		role = "admin"
	}
	w := e.do(method, "/api/v1/"+path, []byte(body), uid, role)
	if w.Code != status {
		e.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	var v struct{ Data billingJSON }
	if status < 300 && status != 204 {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			e.t.Fatal(err)
		}
	}
	return v.Data
}

func TestBillingGrantLedger(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("buyer", "buyer@example.com", "Buyer", "grp-user", "user", "active", 100, 0)
	call := func(m, p, b string, n int) billingJSON { return billingCall(e, m, "billing/"+p, b, "buyer", n) }
	admin := func(m, p, b string, n int) billingJSON {
		return billingCall(e, m, "admin/billing/"+p, b, "usr-admin", n)
	}
	admin("PATCH", "plans/plan-pro", `{"group_id":"grp-admin"}`, 400)
	call("POST", "orders", `{"type":"plan","product_id":"plan-free","cycle":"monthly"}`, 400)
	o := call("POST", "orders", `{"type":"plan","product_id":"plan-pro","cycle":"monthly"}`, 201)
	id := o["id"].(string)
	path := "orders/" + id
	call("POST", path+"/pay", "", 400)
	call("POST", path+"/pay", `{"payment_method":"mock"}`, 400)
	call("POST", path+"/pay", `{"payment_method":"points"}`, 409)
	if call("GET", path, "", 200)["status"] != "pending" {
		t.Fatal("unfunded order")
	}
	w := e.do("POST", "/api/v1/admin/billing/redeem-codes", []byte(`{"type":"points","points":5000,"max_uses":2}`), "usr-admin", "admin")
	var codes []billingJSON
	decodeData(t, w, &codes)
	if len(codes) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	code := codes[0]["code"].(string)
	if bytes.Contains(e.do("GET", "/api/v1/admin/billing/redeem-codes", nil, "usr-admin", "admin").Body.Bytes(), []byte(code)) {
		t.Fatal("redeem code exposed")
	}
	body := fmt.Sprintf(`{"code":%q}`, code)
	call("POST", "redeem", body, 200)
	call("POST", "redeem", body, 409)
	admin("PATCH", "plans/plan-pro", `{"quota_bytes":"700000000000","monthly_price_cents":2500}`, 200)
	for range 2 {
		if call("POST", path+"/pay", `{"payment_method":"points"}`, 200)["status"] != "paid" {
			t.Fatal("points not settled")
		}
	}
	if call("GET", "wallet", "", 200)["available"] != float64(3100) {
		t.Fatal("duplicate payment")
	}
	if call("GET", "catalog", "", 200)["membership"].(map[string]any)["quota_limit_bytes"] != "500000000000" {
		t.Fatal("order lost snapshot")
	}
	next := call("POST", "orders", `{"type":"plan","product_id":"plan-pro","cycle":"monthly"}`, 201)
	renewed := "orders/" + next["id"].(string)
	until := call("POST", renewed+"/pay", `{"payment_method":"points"}`, 200)["expires_at"].(string)
	admin("PATCH", path, `{"status":"refunded"}`, 200)
	if call("GET", renewed, "", 200)["expires_at"].(string) >= until {
		t.Fatal("renewal did not rebase")
	}
	if _, err := e.db.Exec(t.Context(), "UPDATE users SET quota_limit_bytes=721 WHERE id='buyer'"); err != nil {
		t.Fatal(err)
	}
	admin("PATCH", renewed, `{"status":"refunded"}`, 200)
	m := call("GET", "catalog", "", 200)["membership"].(map[string]any)
	if m["group_id"] != "grp-user" || m["quota_limit_bytes"] != "721" {
		t.Fatal("base membership lost", m)
	}
	if call("GET", "wallet", "", 200)["available"] != float64(5000) {
		t.Fatal("refund imbalance")
	}
	if len(admin("GET", "reconciliation", "", 200)["discrepancies"].([]any)) != 0 {
		t.Fatal("ledger discrepancies")
	}
	page := admin("GET", "orders?status=refunded", "", 200)
	if page["total"] != float64(2) {
		t.Fatal(page)
	}
}

func TestAdminOrderCustomer(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("customer", "customer@example.com", "松树", "grp-user", "user", "active", 100, 0)
	o := billingCall(e, "POST", "billing/orders", `{"type":"points","product_id":"500","cycle":"once"}`, "customer", 201)
	if _, ok := o["user_name"]; ok {
		t.Fatal("customer details should only be in the admin list")
	}
	find := func(q string) billingJSON {
		t.Helper()
		page := billingCall(e, "GET", "admin/billing/orders?q="+q, "", "usr-admin", 200)
		items := page["items"].([]any)
		if len(items) != 1 {
			t.Fatal("order not found", q)
		}
		return items[0].(map[string]any)
	}
	if item := find("松树"); item["user_name"] != "松树" || item["user_id"] != "customer" {
		t.Fatal("wrong customer", item)
	}
	if _, err := e.db.Exec(t.Context(), `DELETE FROM users WHERE id='customer'`); err != nil {
		t.Fatal(err)
	}
	if item := find("customer"); item["user_name"] != nil || item["user_id"] != "customer" {
		t.Fatal("missing order after account deletion", item)
	}
}

func TestBillingManualOrder(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("buyer", "buyer@example.com", "Buyer", "grp-user", "user", "active", 100, 0)
	create := func() string {
		o := billingCall(e, "POST", "billing/orders", `{"type":"plan","product_id":"plan-pro","cycle":"monthly"}`, "buyer", 201)
		return "billing/orders/" + o["id"].(string)
	}
	path := create()
	action := func(status string, code int) billingJSON {
		return billingCall(e, "PATCH", "admin/"+path, fmt.Sprintf(`{"status":%q}`, status), "usr-admin", code)
	}
	quota := func() string {
		m := billingCall(e, "GET", "billing/catalog", "", "buyer", 200)["membership"].(map[string]any)
		return m["quota_limit_bytes"].(string)
	}
	before := quota()
	action("reject", 400)
	for range 2 {
		if paid := action("paid", 200); paid["status"] != "paid" || paid["payment_method"] != "manual" || quota() == before {
			t.Fatal("manual payment did not grant membership")
		}
	}
	billingCall(e, "POST", path+"/cancel", "", "buyer", 409)
	if action("refunded", 200)["status"] != "refunded" || quota() != before {
		t.Fatal("manual refund did not revoke membership")
	}
	path = create()
	billingCall(e, "POST", path+"/pay", `{"payment_method":"manual"}`, "buyer", 200)
	if billingCall(e, "POST", path+"/cancel", "", "buyer", 200)["status"] != "canceled" {
		t.Fatal("unpaid manual order should be cancelable")
	}
	action("paid", 409)
}

func TestBillingNotificationRoute(t *testing.T) {
	secret := strings.Repeat("s", 32)
	t.Setenv("MEOWPAN_CUSTOM_URL", "https://checkout.example.test")
	t.Setenv("MEOWPAN_CUSTOM_SECRET", secret)
	e := newAdminEnv(t)
	e.cfg.BaseURL = "https://meow.example.test"
	e.mux = http.NewServeMux()
	e.svc.RegisterRoutes(e.mux)
	create := func(points, expected int) billingJSON {
		req := httptest.NewRequest("POST", "/api/v1/billing/orders", strings.NewReader(fmt.Sprintf(`{"type":"points","cycle":"once","product_id":"%d"}`, points)))
		req.Header.Set("X-Test-User", "usr-admin")
		req.Header.Set("Idempotency-Key", "topup")
		w := httptest.NewRecorder()
		e.mux.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatal(w.Code, w.Body.String())
		}
		var result billingJSON
		if w.Code == 201 {
			decodeData(t, w, &result)
		}
		return result
	}
	o := create(1500, 201)
	if create(1500, 201)["id"] != o["id"] {
		t.Fatal("duplicate order")
	}
	create(1900, 409)
	ctx := t.Context()
	if _, err := e.db.Exec(ctx, "UPDATE orders SET payment_method='custom' WHERE id=?", o["id"]); err != nil {
		t.Fatal(err)
	}
	send := func(refund int, valid bool, want int) {
		body := fmt.Sprintf(`{"event_id":"evt%d","transaction_id":"t","order_no":%q,"amount_cents":1500,"currency":"CNY","refunded_cents":%d}`, refund, o["order_no"], refund)
		req := httptest.NewRequest("POST", "/api/v1/billing/notify/custom", strings.NewReader(body))
		ts := fmt.Sprint(time.Now().Unix())
		req.Header.Set("X-Meowpan-Timestamp", ts)
		if valid {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(ts + "." + body))
			req.Header.Set("X-Meowpan-Signature", fmt.Sprintf("%x", mac.Sum(nil)))
		}
		w := httptest.NewRecorder()
		e.mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatal(w.Code)
		}
	}
	send(0, false, 400)
	if n, _, err := balance(ctx, e.db, "usr-admin"); err != nil || n != 0 {
		t.Fatal("unsigned payment", n, err)
	}
	send(0, true, 204)
	send(0, true, 204)
	if n, _, err := balance(ctx, e.db, "usr-admin"); err != nil || n != 1500 {
		t.Fatal(n, err)
	}
	send(500, true, 204)
	send(1500, true, 204)
	if n, _, err := balance(ctx, e.db, "usr-admin"); err != nil || n != 0 {
		t.Fatal("wrong refund", n, err)
	}
}

func TestBillingEvents(t *testing.T) {
	e := newAdminEnv(t)
	ctx := t.Context()
	b := configureBilling(e.svc)
	for _, early := range []bool{false, true} {
		o := billingCall(e, "POST", "billing/orders", `{"type":"points","product_id":"500","cycle":"once"}`, "usr-admin", 201)
		id := o["id"].(string)
		billingCall(e, "POST", "billing/orders/"+id+"/pay", `{"payment_method":"points"}`, "usr-admin", 400)
		if _, err := e.db.Exec(ctx, "UPDATE orders SET payment_method='custom' WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		ev := payments.Event{ID: "payment" + id, Number: o["order_no"].(string), Transaction: "txn" + id, Currency: "CNY", Amount: 500}
		tampered := ev
		tampered.Amount = 499
		if b.accept(ctx, "custom", tampered) == nil {
			t.Fatal("wrong amount")
		}
		refund := ev
		refund.ID = "refund" + id
		refund.Refund = 500
		if early {
			if err := b.accept(ctx, "custom", refund); err != nil {
				t.Fatal(err)
			}
		} else {
			for range 2 {
				if err := b.accept(ctx, "custom", ev); err != nil {
					t.Fatal(err)
				}
			}
			partial := ev
			partial.ID = "partial" + id
			partial.Refund = 100
			if err := b.accept(ctx, "custom", partial); err != nil {
				t.Fatal(err)
			}
			if n, _, err := balance(ctx, e.db, "usr-admin"); err != nil || n != 400 {
				t.Fatal(n, err)
			}
		}
		for _, event := range []payments.Event{refund, ev, refund} {
			if err := b.accept(ctx, "custom", event); err != nil {
				t.Fatal(err)
			}
		}
		if n, _, err := balance(ctx, e.db, "usr-admin"); err != nil || n != 0 {
			t.Fatal(n, err)
		}
	}
}

func TestBillingLateSettlement(t *testing.T) {
	e := newAdminEnv(t)
	ctx := t.Context()
	b := configureBilling(e.svc)
	o := billingCall(e, "POST", "billing/orders", `{"type":"points","product_id":"750","cycle":"once"}`, "usr-admin", 201)
	id := o["id"].(string)
	if _, err := e.db.Exec(ctx, "UPDATE orders SET payment_method='custom',checkout_until='2020-01-01T00:00:00Z' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	billingCall(e, "POST", "billing/orders/"+id+"/cancel", "", "usr-admin", 200)
	ev := payments.Event{ID: "checkout", Number: o["order_no"].(string), Transaction: "late", Currency: "CNY", Amount: 750}
	if err := b.accept(ctx, "custom", ev); err != nil {
		t.Fatal(err)
	}
	pending := billingCall(e, "GET", "billing/orders/"+id, "", "usr-admin", 200)
	if pending["refund_request"] != "required" || pending["status"] != "expired" {
		t.Fatal("late payment lost", pending)
	}
	if n, _, err := balance(ctx, e.db, "usr-admin"); err != nil || n != 0 {
		t.Fatal("late payment credited", n, err)
	}
	ev.ID, ev.Refund = "refund", 750
	if err := b.accept(ctx, "custom", ev); err != nil {
		t.Fatal(err)
	}
	if billingCall(e, "GET", "billing/orders/"+id, "", "usr-admin", 200)["status"] != "refunded" {
		t.Fatal("refund not applied")
	}
}

func newBillingShareEnv(t *testing.T) *adminEnv {
	t.Helper()
	t.Setenv("MEOWPAN_SHARE_BPS", "8000")
	e := newAdminEnv(t)
	ctx := t.Context()
	e.insertUser("buyer", "buyer@test.local", "buyer", "grp-user", "user", "active", 100, 0)
	if _, err := e.db.Exec(ctx, `INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,policy_id,created_at,updated_at) VALUES('node','space','usr-admin','Doc','doc','file','pol-local','now','now')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO shares(id,owner_id,node_id,token_hash,created_at,updated_at) VALUES('share','usr-admin','node',?,'now','now')`, fmt.Sprintf("%x", sha256.Sum256([]byte("test-link")))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO share_prices VALUES('share',500)`); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestBillingGuestShare(t *testing.T) {
	e := newBillingShareEnv(t)
	ctx := t.Context()
	path := "/api/v1/public/shares/test-link/checkout"
	var cookie *http.Cookie
	checkout := func(m, body, uid string) billingJSON {
		t.Helper()
		req := httptest.NewRequest(m, path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if uid != "" {
			req = req.WithContext(domain.ContextWithPrincipal(ctx, &domain.Principal{UserID: uid}))
		}
		w := httptest.NewRecorder()
		e.mux.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		if m == "GET" && cookie == nil {
			cookie = w.Result().Cookies()[0]
		}
		var v billingJSON
		decodeData(t, w, &v)
		return v
	}
	checkout("GET", "", "")
	if cookie.Name != receiptCookie || !cookie.HttpOnly {
		t.Fatal("guest credential")
	}
	body := `{"price_cents":500,"payment_method":"manual"}`
	id := checkout("POST", body, "")["order"].(map[string]any)["id"].(string)
	if checkout("POST", body, "")["order"].(map[string]any)["id"] != id {
		t.Fatal("duplicate share order")
	}
	change := func(status string) {
		t.Helper()
		path := "admin/billing/orders/" + id
		req := fmt.Sprintf(`{"status":%q}`, status)
		billingCall(e, "PATCH", path, req, "buyer", 403)
		for range 2 {
			if billingCall(e, "PATCH", path, req, "usr-admin", 200)["status"] != status {
				t.Fatalf("expected %s", status)
			}
		}
	}
	change("paid")
	if checkout("GET", "", "")["paid"] != true {
		t.Fatal("purchase unavailable")
	}
	if paid, err := e.db.SharePurchased(ctx, "share", "buyer", ""); err != nil || paid {
		t.Fatal("guest right leaked")
	}
	if n, f, err := balance(ctx, e.db, "usr-admin"); err != nil || n != 0 || f != 400 {
		t.Fatal(n, f, err)
	}
	change("refunded")
	if paid, err := e.db.SharePurchased(ctx, "share", "", cookie.Value); err != nil || paid {
		t.Fatal("right not revoked")
	}
	if n, f, err := balance(ctx, e.db, "usr-admin"); err != nil || n+f != 0 {
		t.Fatal("commission reversal", n, f, err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO redeem_codes(id,code,type,points,max_uses,created_at) VALUES(?,'index','points',500,1,'now')`, config.SecretID("rc", "TEST")); err != nil {
		t.Fatal(err)
	}
	billingCall(e, "POST", "billing/redeem", `{"code":"TEST"}`, "buyer", 200)
	if checkout("POST", `{"price_cents":500,"payment_method":"points"}`, "buyer")["paid"] != true {
		t.Fatal("account purchase")
	}
	if paid, err := e.db.SharePurchased(ctx, "share", "buyer", ""); err != nil || !paid {
		t.Fatal("account not recognized")
	}
	if paid, err := e.db.SharePurchased(ctx, "share", "", cookie.Value); err != nil || paid {
		t.Fatal("account right leaked")
	}
}

func TestBillingShareReprice(t *testing.T) {
	for _, state := range []string{"manual", "unreserved", "paid", "channel"} {
		t.Run(state, func(t *testing.T) {
			e := newBillingShareEnv(t)
			ctx := t.Context()
			checkout := func(method string, price, want int) billingJSON {
				t.Helper()
				verb, body := "GET", ""
				if method != "" {
					verb = "POST"
					body = fmt.Sprintf(`{"price_cents":%d,"payment_method":%q}`, price, method)
				}
				req := httptest.NewRequest(verb, "/api/v1/public/shares/test-link/checkout", strings.NewReader(body))
				if state == "manual" {
					req.AddCookie(&http.Cookie{Name: receiptCookie, Value: "guest-reprice"})
				} else {
					req = req.WithContext(domain.ContextWithPrincipal(ctx, &domain.Principal{UserID: "buyer"}))
				}
				w := httptest.NewRecorder()
				e.mux.ServeHTTP(w, req)
				if w.Code != want {
					t.Fatalf("%s at %d: %d %s", verb, price, w.Code, w.Body.String())
				}
				var data billingJSON
				if want == 200 {
					decodeData(t, w, &data)
				}
				return data
			}
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := e.db.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			if state == "unreserved" {
				checkout("points", 500, 409) // Insufficient balance leaves an order without a reserved channel.
			} else {
				checkout("manual", 500, 200)
			}
			old := checkout("", 0, 200)["order"].(map[string]any)["id"].(string)
			switch state {
			case "paid":
				billingCall(e, "PATCH", "admin/billing/orders/"+old, `{"status":"paid"}`, "usr-admin", 200)
			case "channel":
				exec("UPDATE orders SET payment_method='wechat',checkout_until=?,checkout_enc='reserved' WHERE id=?", time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano), old)
			}
			exec("UPDATE share_prices SET price_cents=750 WHERE share_id='share'")
			if state == "paid" {
				if checkout("manual", 750, 200)["paid"] != true {
					t.Fatal("paid entitlement lost after reprice")
				}
				if _, frozen, err := balance(ctx, e.db, "usr-admin"); err != nil || frozen != 400 {
					t.Fatal("wrong commission after reprice", frozen, err)
				}
				return
			}
			view := checkout("", 0, 200)
			if view["price_cents"] != float64(750) {
				t.Fatalf("stale listing price: %v", view)
			}
			if state == "manual" {
				req := httptest.NewRequest("HEAD", "/api/v1/public/shares/test-link/checkout", nil)
				req.AddCookie(&http.Cookie{Name: receiptCookie, Value: "guest-reprice"})
				w := httptest.NewRecorder()
				e.mux.ServeHTTP(w, req)
				var status string
				if err := e.db.QueryRow(ctx, "SELECT status FROM orders WHERE id=?", old).Scan(&status); err != nil || status != "pending" || w.Code != 200 {
					t.Fatal("read request changed checkout", status, w.Code, err)
				}
			}
			checkout("manual", 500, 409)
			if state == "channel" {
				locked := view["order"].(map[string]any)
				if locked["id"] != old || locked["amount_cents"] != float64(500) {
					t.Fatal("reserved snapshot changed", locked)
				}
				checkout("manual", 750, 409)
				var count int
				if err := e.db.QueryRow(ctx, "SELECT COUNT(*) FROM orders WHERE type='share'").Scan(&count); err != nil || count != 1 {
					t.Fatal("duplicate checkout", count, err)
				}
				var link string
				if err := e.db.QueryRow(ctx, "SELECT checkout_enc FROM orders WHERE id=? AND status='pending'", old).Scan(&link); err != nil || link != "reserved" {
					t.Fatal("active checkout invalidated", err)
				}
				exec("UPDATE orders SET checkout_until='2020-01-01T00:00:00Z' WHERE id=?", old)
				view = checkout("", 0, 200)
			}
			if view["order"] != nil {
				t.Fatal("stale order still offered", view)
			}
			fresh := checkout("manual", 750, 200)["order"].(map[string]any)
			if fresh["id"] == old || fresh["amount_cents"] != float64(750) ||
				checkout("manual", 750, 200)["order"].(map[string]any)["id"] != fresh["id"] {
				t.Fatal("replacement order", fresh)
			}
			var ok bool
			if err := e.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE id=? AND status='expired' AND amount_cents=500)
 AND EXISTS(SELECT 1 FROM orders WHERE id=? AND status='pending' AND seller_points=600)`, old, fresh["id"]).Scan(&ok); err != nil || !ok {
				t.Fatal("invalid replacement snapshots", err)
			}
		})
	}
}
