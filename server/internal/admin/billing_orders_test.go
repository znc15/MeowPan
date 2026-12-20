package admin

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func seedOrderRow(t *testing.T, e *adminEnv, id, orderNo, userID, kind, productID, productName, cycle string, amount, refunded int64, status, method, createdAt string, paidAt any, txnID, refundReq string) {
	t.Helper()
	_, err := e.db.Exec(t.Context(), `INSERT INTO orders(
		id,order_no,user_id,type,product_id,product_name,cycle,
		amount_cents,status,payment_method,quota_bytes,group_id,duration_days,
		created_at,paid_at,transaction_id,refunded_cents,refund_request,
		checkout_enc,request_key,guest_id,seller_id,review_by
	) VALUES(?,?,?,?,?,?,?,?,?,?,0,'',0,?,?,?,?,?,'secret-checkout-url',?,'secret-guest-hash','secret-seller','secret-reviewer')`,
		id, orderNo, userID, kind, productID, productName, cycle,
		amount, status, method, createdAt, paidAt, txnID, refunded, refundReq, "secret-req-key-"+id,
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAdminOrdersFilterAndSummary(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("u-alice", "alice-private@example.com", "林青", "grp-user", "user", "active", 100, 0)
	e.insertUser("u-bob", "bob-private@example.com", "周明", "grp-user", "user", "active", 100, 0)
	e.insertUser("u-gone", "gone-private@example.com", "已删账号", "grp-user", "user", "active", 100, 0)

	// Local date 2026-04-02 in +08:00 corresponds to [2026-04-01T16:00:00Z, 2026-04-02T16:00:00Z).
	seedOrderRow(t, e, "ord-before", "no-before", "u-alice", "plan", "plan-pro", "专业版", "monthly",
		1999, 0, "paid", "wechat", "2026-04-01T15:59:59.999999Z", "2026-04-01T15:59:59.999999Z", "wx-before", "")
	seedOrderRow(t, e, "ord-1", "no-0001", "u-alice", "plan", "plan-pro", "专业版", "monthly",
		1999, 0, "paid", "wechat", "2026-04-01T16:00:00Z", "2026-04-01T16:01:00Z", "wx-0001", "")
	seedOrderRow(t, e, "ord-2", "no-0002", "u-alice", "pack", "pack-100", "100GB 扩容包", "once",
		505, 105, "paid", "wechat", "2026-04-01T16:00:00.000001Z", "2026-04-01T16:02:00Z", "wx-0002", "")
	seedOrderRow(t, e, "ord-3", "no-0003", "u-bob", "points", "500", "500 积分", "once",
		500, 0, "pending", "", "2026-04-02T03:30:00Z", nil, "", "")
	seedOrderRow(t, e, "ord-4", "no-0004", "u-gone", "plan", "plan-pro", "专业版", "yearly",
		19900, 19900, "refunded", "alipay", "2026-04-02T08:00:00Z", "2026-04-02T08:01:00Z", "ali-0004", "")
	seedOrderRow(t, e, "ord-5", "no-0005", "", "share", "shr-1", "分享访问权限", "once",
		1, 0, "canceled", "manual", "2026-04-02T12:00:00Z", nil, "", "")
	seedOrderRow(t, e, "ord-6", "no-0006", "u-bob", "points", "750", "750 积分", "once",
		750, 0, "expired", "custom", "2026-04-02T15:59:59.999999Z", "2026-04-02T16:05:00Z", "late-0006", "required")
	seedOrderRow(t, e, "ord-after", "no-after", "u-bob", "plan", "plan-pro", "专业版", "monthly",
		3000, 0, "paid", "wechat", "2026-04-02T16:00:00Z", "2026-04-02T16:00:00Z", "wx-after", "")

	if _, err := e.db.Exec(t.Context(), `DELETE FROM users WHERE id='u-gone'`); err != nil {
		t.Fatal(err)
	}

	// 1. Date range filter with pagination: limit=2 should still summarize ALL 6 matching orders on 2026-04-02 (+08:00).
	rangeParams := url.Values{
		"created_from":   {"2026-04-02T00:00:00+08:00"},
		"created_before": {"2026-04-03T00:00:00+08:00"},
		"limit":          {"2"},
		"page":           {"1"},
	}
	page1 := billingCall(e, "GET", "admin/billing/orders?"+rangeParams.Encode(), "", "usr-admin", 200)
	if page1["total"] != float64(6) || len(page1["items"].([]any)) != 2 || page1["total_pages"] != float64(3) {
		t.Fatalf("unexpected pagination: %+v", page1)
	}
	sum1 := page1["summary"].(map[string]any)
	// amount: 1999 + 505 + 500 + 19900 + 1 + 750 = 23655
	// refunded: 105 (partial) + 19900 (full) = 20005
	// net: 1999 + (505-105) + (19900-19900) + 750 (expired with refund_request=required) = 3149
	if sum1["order_count"] != float64(6) || sum1["amount_cents"] != float64(23655) ||
		sum1["refunded_cents"] != float64(20005) || sum1["net_cents"] != float64(3149) {
		t.Fatalf("unexpected summary: %+v", sum1)
	}
	byStatus := sum1["by_status"].(map[string]any)
	checkStatus := func(k string, count, amount, refunded int64) {
		t.Helper()
		st := byStatus[k].(map[string]any)
		if st["count"] != float64(count) || st["amount_cents"] != float64(amount) || st["refunded_cents"] != float64(refunded) {
			t.Fatalf("status %s mismatch: got %+v want (%d,%d,%d)", k, st, count, amount, refunded)
		}
	}
	checkStatus("paid", 2, 2504, 105)
	checkStatus("pending", 1, 500, 0)
	checkStatus("refunded", 1, 19900, 19900)
	checkStatus("canceled", 1, 1, 0)
	checkStatus("expired", 1, 750, 0)

	// Page 2 returns identical full-match summary.
	rangeParams.Set("page", "2")
	page2 := billingCall(e, "GET", "admin/billing/orders?"+rangeParams.Encode(), "", "usr-admin", 200)
	if len(page2["items"].([]any)) != 2 {
		t.Fatalf("expected 2 items on page 2: %+v", page2)
	}
	b1, _ := json.Marshal(sum1)
	b2, _ := json.Marshal(page2["summary"])
	if !bytes.Equal(b1, b2) {
		t.Fatalf("summary drifted across pages: %s vs %s", b1, b2)
	}

	// 2. Combined filter: status + payment_method + q + date range.
	combo := url.Values{
		"status":         {"paid"},
		"payment_method": {"wechat"},
		"q":              {"林青"},
		"created_from":   {"2026-04-02T00:00:00+08:00"},
		"created_before": {"2026-04-03T00:00:00+08:00"},
	}
	filtered := billingCall(e, "GET", "admin/billing/orders?"+combo.Encode(), "", "usr-admin", 200)
	if filtered["total"] != float64(2) {
		t.Fatalf("expected 2 combined matches: %+v", filtered)
	}
	fsum := filtered["summary"].(map[string]any)
	if fsum["order_count"] != float64(2) || fsum["amount_cents"] != float64(2504) ||
		fsum["refunded_cents"] != float64(105) || fsum["net_cents"] != float64(2399) {
		t.Fatalf("unexpected combined summary: %+v", fsum)
	}

	// 3. Unselected channel filter matches empty payment_method.
	unselected := billingCall(e, "GET", "admin/billing/orders?payment_method=unselected", "", "usr-admin", 200)
	if unselected["total"] != float64(1) {
		t.Fatalf("expected 1 unselected order: %+v", unselected)
	}
	if unselected["items"].([]any)[0].(map[string]any)["order_no"] != "no-0003" {
		t.Fatalf("unexpected unselected order: %+v", unselected["items"])
	}

	// 4. Empty result still returns all 5 statuses zeroed.
	empty := billingCall(e, "GET", "admin/billing/orders?status=refunded&payment_method=wechat", "", "usr-admin", 200)
	if empty["total"] != float64(0) || len(empty["items"].([]any)) != 0 {
		t.Fatalf("expected empty result: %+v", empty)
	}
	esum := empty["summary"].(map[string]any)
	if esum["order_count"] != float64(0) || esum["amount_cents"] != float64(0) || esum["net_cents"] != float64(0) {
		t.Fatalf("expected zero summary: %+v", esum)
	}
	if len(esum["by_status"].(map[string]any)) != 5 {
		t.Fatalf("expected all 5 status keys: %+v", esum["by_status"])
	}

	// 5. Validation errors return 400 with field_errors on both listing and export.
	badQueries := []struct {
		query string
		field string
	}{
		{"status=invalid", "status"},
		{"payment_method=crypto", "payment_method"},
		{"created_from=2026-04-02", "created_from"},
		{"created_before=not-a-time", "created_before"},
		{"created_from=2026-04-03T00:00:00Z&created_before=2026-04-02T00:00:00Z", "created_before"},
		{"created_from=2026-04-02T00:00:00Z&created_before=2026-04-02T00:00:00Z", "created_before"},
		{"sort=user_id", "sort"},
		{"order=sideways", "order"},
	}
	for _, tc := range badQueries {
		for _, ep := range []string{"/api/v1/admin/billing/orders?", "/api/v1/admin/billing/orders/export?"} {
			rec := e.do(http.MethodGet, ep+tc.query, nil, "usr-admin", "admin")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s%s: got %d want 400 (%s)", ep, tc.query, rec.Code, rec.Body.String())
			}
			ae := decodeErr(t, rec)
			if ae.FieldErrors[tc.field] == "" {
				t.Fatalf("%s%s: missing field_error %q in %+v", ep, tc.query, tc.field, ae.FieldErrors)
			}
		}
	}
}

func TestAdminOrdersExportCSV(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("u-formula", "formula-secret@example.com", "=HYPERLINK(\"http://evil\")", "grp-user", "user", "active", 100, 0)
	e.insertUser("u-zh", "zh-secret@example.com", "陈小雨", "grp-user", "user", "active", 100, 0)
	e.insertUser("u-del", "del-secret@example.com", "已删客户", "grp-user", "user", "active", 100, 0)
	if _, err := e.db.Exec(t.Context(), `UPDATE users SET last_ip='203.0.113.99', bio='private-bio' WHERE id='u-zh'`); err != nil {
		t.Fatal(err)
	}

	seedOrderRow(t, e, "exp-1", "ordno001", "u-zh", "plan", "plan-pro", "专业版套餐", "monthly",
		99999999, 0, "paid", "wechat", "2026-04-02T01:00:00Z", "2026-04-02T01:02:00Z", "wx-tx-001", "")
	seedOrderRow(t, e, "exp-2", "ordno002", "u-formula", "pack", "pack-1", "+扩容包", "once",
		5, 2, "paid", "alipay", "2026-04-02T02:00:00Z", "2026-04-02T02:01:00Z", "@txn-002", "")
	seedOrderRow(t, e, "exp-3", "ordno003", "", "share", "shr-1", "付费资料", "once",
		1200, 0, "pending", "", "2026-04-02T03:00:00Z", nil, "", "")
	seedOrderRow(t, e, "exp-4", "ordno004", "u-del", "points", "100", "100 积分", "once",
		100, 100, "refunded", "manual", "2026-04-02T04:00:00Z", "2026-04-02T04:01:00Z", "manual:ordno004", "")
	seedOrderRow(t, e, "exp-outside", "ordno999", "u-zh", "plan", "plan-pro", "跨日订单", "monthly",
		500, 0, "paid", "wechat", "2026-04-05T00:00:00Z", "2026-04-05T00:01:00Z", "wx-outside", "")

	if _, err := e.db.Exec(t.Context(), `DELETE FROM users WHERE id='u-del'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(t.Context(), `INSERT INTO payment_events(channel,event_id,order_id,transaction_id,refund_cents,received_at) VALUES('wechat','raw-callback-evt-secret','exp-1','wx-tx-001',0,'2026-04-02T01:02:00Z')`); err != nil {
		t.Fatal(err)
	}

	// Non-admin and unauthenticated callers must be rejected.
	if rec := e.do(http.MethodGet, "/api/v1/admin/billing/orders/export", nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated export got %d want 401", rec.Code)
	}
	if rec := e.do(http.MethodGet, "/api/v1/admin/billing/orders/export", nil, "u-zh", "user"); rec.Code != http.StatusForbidden {
		t.Fatalf("regular user export got %d want 403", rec.Code)
	}
	if rec := e.do(http.MethodGet, "/api/v1/admin/billing/orders/export", nil, "u-zh", "operator"); rec.Code != http.StatusForbidden {
		t.Fatalf("operator export got %d want 403", rec.Code)
	}

	// Admin CSV export with date range ignores page/limit and exports all 4 matching orders.
	q := url.Values{
		"created_from":   {"2026-04-02T00:00:00Z"},
		"created_before": {"2026-04-03T00:00:00Z"},
		"limit":          {"1"},
		"page":           {"2"},
	}
	rec := e.do(http.MethodGet, "/api/v1/admin/billing/orders/export?"+q.Encode(), nil, "usr-admin", "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin export got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="meowpan-orders-`) || !strings.HasSuffix(cd, `.csv"`) {
		t.Fatalf("unexpected Content-Disposition: %q", cd)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers: %+v", rec.Header())
	}
	raw := rec.Body.Bytes()
	if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("missing UTF-8 BOM")
	}

	// Ensure private config, credentials, raw callback identifiers, and unrelated user privacy never appear.
	bodyText := string(raw)
	for _, forbidden := range []string{
		"secret-checkout-url",
		"secret-req-key",
		"secret-guest-hash",
		"secret-seller",
		"secret-reviewer",
		"zh-secret@example.com",
		"formula-secret@example.com",
		"del-secret@example.com",
		"203.0.113.99",
		"private-bio",
		"raw-callback-evt-secret",
		"u-zh",
		"u-formula",
		"u-del",
		"ordno999",
	} {
		if strings.Contains(bodyText, forbidden) {
			t.Fatalf("CSV leaked forbidden value %q", forbidden)
		}
	}

	rows, err := csv.NewReader(bytes.NewReader(raw[3:])).ReadAll()
	if err != nil {
		t.Fatalf("csv parse failed: %v", err)
	}
	if len(rows) != 5 {
		t.Fatalf("expected header + 4 rows, got %d: %+v", len(rows), rows)
	}
	if rows[0][0] != "订单号" || rows[0][1] != "用户名" || rows[0][6] != "订单状态" || rows[0][7] != "订单金额（元）" {
		t.Fatalf("unexpected Chinese header: %+v", rows[0])
	}
	// Default sort is created_at DESC: exp-4, exp-3, exp-2, exp-1.
	if rows[1][0] != "ordno004" || rows[1][1] != "已删除用户" || rows[1][6] != "已退款" || rows[1][7] != "1.00" || rows[1][8] != "1.00" || rows[1][9] != "0.00" {
		t.Fatalf("unexpected row 1 (deleted/refunded): %+v", rows[1])
	}
	if rows[2][0] != "ordno003" || rows[2][1] != "访客" || rows[2][5] != "未选择渠道" || rows[2][6] != "待支付" || rows[2][7] != "12.00" || rows[2][9] != "0.00" {
		t.Fatalf("unexpected row 2 (guest/pending): %+v", rows[2])
	}
	if rows[3][0] != "ordno002" || rows[3][1] != "'=HYPERLINK(\"http://evil\")" || rows[3][2] != "'+扩容包" || rows[3][7] != "0.05" || rows[3][8] != "0.02" || rows[3][9] != "0.03" || rows[3][10] != "'@txn-002" {
		t.Fatalf("unexpected row 3 (formula guard & cent precision): %+v", rows[3])
	}
	if rows[4][0] != "ordno001" || rows[4][1] != "陈小雨" || rows[4][5] != "微信支付" || rows[4][6] != "已支付" || rows[4][7] != "999999.99" || rows[4][8] != "0.00" || rows[4][9] != "999999.99" {
		t.Fatalf("unexpected row 4 (max precision & Chinese): %+v", rows[4])
	}

	// English locale CSV export.
	q.Set("locale", "en-US")
	q.Set("status", "refunded")
	recEN := e.do(http.MethodGet, "/api/v1/admin/billing/orders/export?"+q.Encode(), nil, "usr-admin", "admin")
	if recEN.Code != http.StatusOK {
		t.Fatalf("en-US export got %d", recEN.Code)
	}
	rowsEN, err := csv.NewReader(bytes.NewReader(recEN.Body.Bytes()[3:])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rowsEN) != 2 || rowsEN[0][0] != "Order No." || rowsEN[1][1] != "Deleted user" || rowsEN[1][2] != "100 points" || rowsEN[1][6] != "Refunded" {
		t.Fatalf("unexpected en-US CSV: %+v", rowsEN)
	}

	// Audit event recorded without leaking query strings or sensitive fields.
	var auditCount int
	if err := e.db.QueryRow(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE action='billing.orders.export' AND actor_id='usr-admin'`).Scan(&auditCount); err != nil || auditCount != 2 {
		t.Fatalf("expected 2 export audit logs, got %d (%v)", auditCount, err)
	}
}
