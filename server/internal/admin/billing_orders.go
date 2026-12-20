package admin

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const orderListingSQL = orderColumns + `,transaction_id,buyer.user_name FROM orders
	LEFT JOIN (SELECT id AS buyer_id, name AS user_name FROM users) buyer ON buyer.buyer_id=orders.user_id`

var orderSorts = map[string]string{
	"amount_cents": "amount_cents",
	"created_at":   "created_at",
}

var validOrderStatuses = map[string]bool{
	"pending":  true,
	"paid":     true,
	"refunded": true,
	"canceled": true,
	"expired":  true,
}

var validOrderChannels = map[string]bool{
	"points": true,
	"wechat": true,
	"alipay": true,
	"stripe": true,
	"custom": true,
	"manual": true,
	"mock":   true,
}

type orderStatusSummary struct {
	Count         int64 `json:"count"`
	AmountCents   int64 `json:"amount_cents"`
	RefundedCents int64 `json:"refunded_cents"`
}

type orderSummary struct {
	OrderCount    int64                         `json:"order_count"`
	AmountCents   int64                         `json:"amount_cents"`
	RefundedCents int64                         `json:"refunded_cents"`
	NetCents      int64                         `json:"net_cents"`
	ByStatus      map[string]orderStatusSummary `json:"by_status"`
}

type adminOrderPage struct {
	*page[order]
	Summary orderSummary `json:"summary"`
}

func parseOrderFilters(q url.Values) (filters, error) {
	var f filters
	if status := strings.TrimSpace(q.Get("status")); status != "" {
		if !validOrderStatuses[status] {
			return f, invalid("status", "订单状态无效")
		}
		f.equal("status", status)
	}
	if method := strings.TrimSpace(q.Get("payment_method")); method != "" {
		if method == "unselected" {
			f.add("payment_method = ''")
		} else if validOrderChannels[method] {
			f.equal("payment_method", method)
		} else {
			return f, invalid("payment_method", "支付渠道无效")
		}
	}
	for _, k := range []string{"user_id", "type", "product_id"} {
		f.equal(k, q.Get(k))
	}
	f.search(q.Get("q"), "order_no", "product_name", "user_name", "user_id")

	var fromBound, beforeBound string
	if raw := strings.TrimSpace(q.Get("created_from")); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return f, invalid("created_from", "开始时间格式无效")
		}
		fromBound = strings.TrimSuffix(t.UTC().Format(time.RFC3339Nano), "Z")
	}
	if raw := strings.TrimSpace(q.Get("created_before")); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return f, invalid("created_before", "结束时间格式无效")
		}
		beforeBound = strings.TrimSuffix(t.UTC().Format(time.RFC3339Nano), "Z")
	}
	if fromBound != "" && beforeBound != "" && fromBound >= beforeBound {
		return f, invalid("created_before", "结束时间须晚于开始时间")
	}
	if fromBound != "" {
		f.add("RTRIM(created_at, 'Z') >= ?", fromBound)
	}
	if beforeBound != "" {
		f.add("RTRIM(created_at, 'Z') < ?", beforeBound)
	}
	return f, nil
}

func parseOrderSort(q url.Values) (string, string, error) {
	sortCol := "created_at"
	if name := q.Get("sort"); name != "" {
		sortCol = orderSorts[name]
		if sortCol == "" {
			return "", "", invalid("sort", "排序字段无效")
		}
	}
	dir := strings.ToUpper(q.Get("order"))
	if dir == "" {
		dir = "DESC"
	}
	if dir != "DESC" && dir != "ASC" {
		return "", "", invalid("order", "排序方向无效")
	}
	return sortCol, dir, nil
}

func scanOrder(sc scanner) (order, error) {
	var o order
	e := sc.Scan(
		&o.ID, &o.Number, &o.User, &o.Type, &o.Product, &o.Name, &o.Cycle,
		&o.Amount, &o.Status, &o.Payment, &o.Created, &o.Paid, &o.Expires,
		&o.Version, &o.Refunded, &o.Until, &o.Request, &o.Transaction, &o.UserName,
	)
	return o, e
}

func (s *Service) adminOrders(r *http.Request) (any, error) {
	f, err := parseOrderFilters(r.URL.Query())
	if err != nil {
		return nil, err
	}
	p, err := paginate(r.Context(), s.db, r, orderListingSQL, f, "created_at", orderSorts, scanOrder)
	if err != nil {
		return nil, err
	}
	sum, err := s.summarizeOrders(r.Context(), f)
	if err != nil {
		return nil, err
	}
	return adminOrderPage{page: p, Summary: sum}, nil
}

func (s *Service) summarizeOrders(ctx context.Context, f filters) (orderSummary, error) {
	sum := orderSummary{
		ByStatus: map[string]orderStatusSummary{
			"pending":  {},
			"paid":     {},
			"refunded": {},
			"canceled": {},
			"expired":  {},
		},
	}
	query := `SELECT status,
		COUNT(*) AS order_count,
		CAST(COALESCE(SUM(amount_cents), 0) AS BIGINT) AS amount_cents,
		CAST(COALESCE(SUM(refunded_cents), 0) AS BIGINT) AS refunded_cents,
		CAST(COALESCE(SUM(CASE WHEN status IN ('paid','refunded') OR refund_request <> '' THEN amount_cents - refunded_cents ELSE 0 END), 0) AS BIGINT) AS net_cents
		FROM (` + orderListingSQL + `) listing` + f.where() + ` GROUP BY status`
	rows, err := s.db.Query(ctx, query, f.args...)
	if err != nil {
		return sum, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var st orderStatusSummary
		var net int64
		if err := rows.Scan(&status, &st.Count, &st.AmountCents, &st.RefundedCents, &net); err != nil {
			return sum, err
		}
		sum.OrderCount += st.Count
		sum.AmountCents += st.AmountCents
		sum.RefundedCents += st.RefundedCents
		sum.NetCents += net
		sum.ByStatus[status] = st
	}
	return sum, rows.Err()
}

func (s *Service) exportOrders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := parseOrderFilters(q)
	if err != nil {
		writeError(w, r, err)
		return
	}
	sortCol, dir, err := parseOrderSort(q)
	if err != nil {
		writeError(w, r, err)
		return
	}
	ctx := r.Context()
	actor := domain.PrincipalFromContext(ctx)
	if err := db.InsertAudit(ctx, s.db, domain.AuditEventDTO{
		Service:    "admin",
		Action:     "billing.orders.export",
		ActorID:    actor.UserID,
		ActorRole:  actor.Role,
		TargetType: "billing_orders",
		RequestID:  httpwrap.RequestID(ctx),
		TraceID:    httpwrap.TraceID(ctx),
		Details: map[string]any{
			"status":         strings.TrimSpace(q.Get("status")),
			"payment_method": strings.TrimSpace(q.Get("payment_method")),
			"created_from":   strings.TrimSpace(q.Get("created_from")),
			"created_before": strings.TrimSpace(q.Get("created_before")),
			"has_query":      strings.TrimSpace(q.Get("q")) != "",
		},
	}); err != nil {
		writeError(w, r, err)
		return
	}

	// Only select reconciliation-safe fields; never read payment secrets, raw callbacks,
	// checkout URLs, guest receipts, or unrelated user privacy columns.
	stmt := `SELECT order_no,user_id,user_name,type,product_name,cycle,payment_method,status,refund_request,amount_cents,refunded_cents,transaction_id,created_at,paid_at
		FROM (` + orderListingSQL + `) listing` + f.where() + ` ORDER BY ` + sortCol + ` ` + dir + `, id ` + dir
	rows, err := s.db.Query(ctx, stmt, f.args...)
	if err != nil {
		writeError(w, r, err)
		return
	}
	defer rows.Close()

	en := strings.EqualFold(strings.TrimSpace(q.Get("locale")), "en-US")
	filename := "meowpan-orders-" + time.Now().UTC().Format("20060102") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// Prefix UTF-8 BOM so spreadsheet software opens Chinese headers and values without mojibake.
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	headers := []string{
		"订单号", "用户名", "商品名称", "商品类型", "计费周期", "支付渠道",
		"订单状态", "订单金额（元）", "已退金额（元）", "实收净额（元）",
		"渠道交易号", "创建时间（UTC）", "支付时间（UTC）",
	}
	if en {
		headers = []string{
			"Order No.", "User", "Product", "Type", "Cycle", "Payment Method",
			"Status", "Amount (CNY)", "Refunded (CNY)", "Net Received (CNY)",
			"Transaction ID", "Created (UTC)", "Paid (UTC)",
		}
	}
	if err := cw.Write(headers); err != nil {
		return
	}

	for rows.Next() {
		var orderNo, userID, kind, productName, cycle, method, status, refundReq, txnID, createdAt string
		var userName, paidAt *string
		var amountCents, refundedCents int64
		if err := rows.Scan(
			&orderNo, &userID, &userName, &kind, &productName, &cycle,
			&method, &status, &refundReq, &amountCents, &refundedCents,
			&txnID, &createdAt, &paidAt,
		); err != nil {
			panic(http.ErrAbortHandler)
		}
		paidStr := ""
		if paidAt != nil {
			paidStr = *paidAt
		}
		netCents := orderNetCents(status, refundReq, amountCents, refundedCents)
		record := []string{
			orderNo,
			csvSafeText(csvCustomerName(userID, userName, en)),
			csvSafeText(csvProductName(kind, productName, amountCents, en)),
			csvTypeLabel(kind, en),
			csvCycleLabel(cycle, en),
			csvChannelLabel(method, en),
			csvStatusLabel(status, refundReq, en),
			formatCentsDecimal(amountCents),
			formatCentsDecimal(refundedCents),
			formatCentsDecimal(netCents),
			csvSafeText(txnID),
			createdAt,
			paidStr,
		}
		if err := cw.Write(record); err != nil {
			return
		}
	}
	if rows.Err() != nil {
		panic(http.ErrAbortHandler)
	}
	cw.Flush()
	if cw.Error() != nil {
		panic(http.ErrAbortHandler)
	}
}

func orderNetCents(status, refundRequest string, amountCents, refundedCents int64) int64 {
	if status == "paid" || status == "refunded" || refundRequest != "" {
		return amountCents - refundedCents
	}
	return 0
}

func formatCentsDecimal(cents int64) string {
	if cents < 0 {
		abs := uint64(-(cents + 1)) + 1
		return fmt.Sprintf("-%d.%02d", abs/100, abs%100)
	}
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

func csvSafeText(s string) string {
	if s == "" {
		return ""
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	default:
		return s
	}
}

func csvCustomerName(userID string, userName *string, en bool) string {
	if userID == "" {
		if en {
			return "Guest"
		}
		return "访客"
	}
	if userName == nil {
		if en {
			return "Deleted user"
		}
		return "已删除用户"
	}
	if trimmed := strings.TrimSpace(*userName); trimmed != "" {
		return trimmed
	}
	if en {
		return "Unnamed user"
	}
	return "未命名用户"
}

func csvProductName(kind, name string, amountCents int64, en bool) string {
	if en && kind == "points" {
		if amountCents == 1 {
			return "1 point"
		}
		return fmt.Sprintf("%d points", amountCents)
	}
	return name
}

func csvTypeLabel(kind string, en bool) string {
	if en {
		switch kind {
		case "plan":
			return "Membership plan"
		case "pack":
			return "Storage pack"
		case "points":
			return "Points"
		case "share":
			return "Paid share"
		default:
			return kind
		}
	}
	switch kind {
	case "plan":
		return "会员套餐"
	case "pack":
		return "容量扩容包"
	case "points":
		return "积分充值"
	case "share":
		return "付费分享"
	default:
		return kind
	}
}

func csvCycleLabel(cycle string, en bool) string {
	if en {
		switch cycle {
		case "monthly":
			return "Monthly"
		case "yearly":
			return "Yearly"
		case "once":
			return "One-time"
		default:
			return cycle
		}
	}
	switch cycle {
	case "monthly":
		return "月付"
	case "yearly":
		return "年付"
	case "once":
		return "一次性"
	default:
		return cycle
	}
}

func csvChannelLabel(method string, en bool) string {
	if en {
		switch method {
		case "points":
			return "Points"
		case "wechat":
			return "WeChat Pay"
		case "alipay":
			return "Alipay"
		case "stripe":
			return "Stripe"
		case "custom":
			return "Online payment"
		case "manual":
			return "Offline payment"
		case "mock":
			return "Test channel"
		case "":
			return "Not selected"
		default:
			return method
		}
	}
	switch method {
	case "points":
		return "积分"
	case "wechat":
		return "微信支付"
	case "alipay":
		return "支付宝"
	case "stripe":
		return "Stripe"
	case "custom":
		return "在线支付"
	case "manual":
		return "线下付款"
	case "mock":
		return "测试渠道"
	case "":
		return "未选择渠道"
	default:
		return method
	}
}

func csvStatusLabel(status, refundRequest string, en bool) string {
	if refundRequest == "required" {
		if en {
			return "Late payment, refund due"
		}
		return "逾期到账，待退款"
	}
	if refundRequest == "processing" {
		if en {
			return "Refund in progress"
		}
		return "退款处理中"
	}
	if en {
		switch status {
		case "pending":
			return "Pending"
		case "paid":
			return "Paid"
		case "refunded":
			return "Refunded"
		case "canceled":
			return "Canceled"
		case "expired":
			return "Expired"
		default:
			return status
		}
	}
	switch status {
	case "pending":
		return "待支付"
	case "paid":
		return "已支付"
	case "refunded":
		return "已退款"
	case "canceled":
		return "已取消"
	case "expired":
		return "已过期"
	default:
		return status
	}
}
