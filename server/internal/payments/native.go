package payments

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (g *Gateway) wechat(ctx context.Context, o Order) (string, error) {
	path := "/v3/pay/transactions/native"
	amount := map[string]any{"total": o.Amount, "currency": "CNY"}
	body := map[string]any{"appid": g.app, "mchid": g.merchant, "description": o.Name, "notify_url": g.notifyURL(), "out_trade_no": o.Number, "amount": amount, "time_expire": o.Until.Format(time.RFC3339)}
	if o.Transaction != "" {
		path = "/v3/refund/domestic/refunds"
		amount["refund"] = o.Amount
		body = map[string]any{"transaction_id": o.Transaction, "out_refund_no": "R" + o.Number, "amount": amount, "notify_url": g.notifyURL()}
	}
	payload, _ := json.Marshal(body)
	nonce := strings.ReplaceAll(uuid.NewString(), "-", "")
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig, e := g.sign("POST\n" + path + "\n" + ts + "\n" + nonce + "\n" + string(payload) + "\n")
	if e != nil {
		return "", e
	}
	auth := fmt.Sprintf(`WECHATPAY2-SHA256-RSA2048 mchid="%s",nonce_str="%s",signature="%s",timestamp="%s",serial_no="%s"`, g.merchant, nonce, sig, ts, g.serial)
	var res struct {
		URL    string `json:"code_url"`
		Status string
		ID     string `json:"refund_id"`
	}
	e = g.request(ctx, "https://api.mch.weixin.qq.com"+path, string(payload), map[string]string{"Authorization": auth, "Wechatpay-Serial": g.keyID}, &res)
	if o.Transaction != "" && (res.ID == "" || (res.Status != "SUCCESS" && res.Status != "PROCESSING")) {
		return "", ErrInvalid
	}
	return res.URL, e
}

func (g *Gateway) wechatSignature(h http.Header, raw []byte) bool {
	ts, nonce := h.Get("Wechatpay-Timestamp"), h.Get("Wechatpay-Nonce")
	return fresh(ts) && nonce != "" && h.Get("Wechatpay-Serial") == g.keyID && g.verify(ts+"\n"+nonce+"\n"+string(raw)+"\n", h.Get("Wechatpay-Signature"))
}
func (g *Gateway) wechatEvent(h http.Header, raw []byte) (Event, error) {
	if !g.wechatSignature(h, raw) {
		return Event{}, ErrInvalid
	}
	var msg struct {
		ID       string
		Type     string `json:"event_type"`
		Resource struct {
			Algorithm, Ciphertext, Nonce string
			AAD                          string `json:"associated_data"`
		}
	}
	if json.Unmarshal(raw, &msg) != nil || msg.ID == "" || msg.Resource.Algorithm != "AEAD_AES_256_GCM" {
		return Event{}, ErrInvalid
	}
	r := msg.Resource
	block, e := aes.NewCipher([]byte(g.secret))
	if e != nil {
		return Event{}, e
	}
	gcm, e := cipher.NewGCM(block)
	if e != nil || len(r.Nonce) != gcm.NonceSize() {
		return Event{}, ErrInvalid
	}
	data, e := base64.StdEncoding.DecodeString(r.Ciphertext)
	if e != nil {
		return Event{}, e
	}
	data, e = gcm.Open(nil, []byte(r.Nonce), data, []byte(r.AAD))
	var v struct {
		Appid, Mchid string
		Number       string `json:"out_trade_no"`
		Transaction  string `json:"transaction_id"`
		Trade        string `json:"trade_state"`
		RefundID     string `json:"refund_id"`
		RefundStatus string `json:"refund_status"`
		Amount       struct {
			Total, Refund int64
			Currency      string
		}
	}
	if e != nil || json.Unmarshal(data, &v) != nil || v.Mchid != g.merchant {
		return Event{}, ErrInvalid
	}
	ev := Event{ID: msg.ID, Transaction: v.Transaction, Number: v.Number, Currency: v.Amount.Currency, Amount: v.Amount.Total}
	switch msg.Type {
	case "TRANSACTION.SUCCESS":
		if v.Appid != g.app || v.Trade != "SUCCESS" {
			return Event{}, ErrInvalid
		}
	case "REFUND.SUCCESS":
		if v.RefundStatus != "SUCCESS" || v.Amount.Refund <= 0 || v.RefundID == "" {
			return Event{}, ErrInvalid
		}
		// The domestic refund callback carries the original CNY order total and a delta per refund_id.
		if ev.Currency == "" {
			ev.Currency = "CNY"
		}
		ev.ID, ev.Incremental, ev.Refund = "refund:"+v.RefundID, true, v.Amount.Refund
	default:
		return Event{}, ErrIgnored
	}
	return ev, nil
}

func canonical(v url.Values) string {
	keys := make([]string, 0, len(v))
	for k := range v {
		if v.Get(k) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for i, k := range keys {
		keys[i] = k + "=" + v.Get(k)
	}
	return strings.Join(keys, "&")
}

func (g *Gateway) alipay(ctx context.Context, o Order) (string, error) {
	method := "alipay.trade.precreate"
	money := fmt.Sprintf("%d.%02d", o.Amount/100, o.Amount%100)
	cn := time.FixedZone("CST", 8*3600)
	biz := map[string]string{"out_trade_no": o.Number, "total_amount": money, "subject": o.Name, "seller_id": g.merchant, "time_expire": o.Until.In(cn).Format("2006-01-02 15:04:05")}
	if o.Transaction != "" {
		method = "alipay.trade.refund"
		biz = map[string]string{"trade_no": o.Transaction, "refund_amount": money, "out_request_no": "R" + o.Number}
	}
	payload, _ := json.Marshal(biz)
	v := url.Values{"method": {method}, "app_id": {g.app}, "format": {"JSON"}, "charset": {"utf-8"}, "sign_type": {"RSA2"}, "timestamp": {time.Now().In(cn).Format("2006-01-02 15:04:05")}, "version": {"1.0"}, "notify_url": {g.notifyURL()}, "biz_content": {string(payload)}}
	sig, e := g.sign(canonical(v))
	if e != nil {
		return "", e
	}
	v.Set("sign", sig)
	var res map[string]json.RawMessage
	if e = g.request(ctx, "https://openapi.alipay.com/gateway.do", v.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded;charset=utf-8"}, &res); e != nil {
		return "", e
	}
	raw := res[strings.ReplaceAll(method, ".", "_")+"_response"]
	var sign string
	var reply struct {
		Code        string
		Number      string `json:"out_trade_no"`
		QR          string `json:"qr_code"`
		Transaction string `json:"trade_no"`
		Refund      string `json:"refund_fee"`
	}
	if json.Unmarshal(res["sign"], &sign) != nil || !g.verify(string(raw), sign) || json.Unmarshal(raw, &reply) != nil || reply.Code != "10000" || reply.Number != o.Number {
		return "", ErrInvalid
	}
	if o.Transaction != "" && (reply.Transaction != o.Transaction || yuan(reply.Refund) != o.Amount) {
		return "", ErrInvalid
	}
	return reply.QR, nil
}

func yuan(v string) int64 {
	whole, part, _ := strings.Cut(v, ".")
	if whole == "" || len(part) > 2 {
		return -1
	}
	n, e := strconv.ParseUint(whole+(part + "00")[:2], 10, 63)
	if e != nil {
		return -1
	}
	return int64(n)
}
func (g *Gateway) alipayEvent(raw []byte) (Event, error) {
	v, e := url.ParseQuery(string(raw))
	if e != nil || v.Get("sign_type") != "RSA2" {
		return Event{}, ErrInvalid
	}
	for _, x := range v {
		if len(x) != 1 {
			return Event{}, ErrInvalid
		}
	}
	sig := v.Get("sign")
	v.Del("sign")
	v.Del("sign_type")
	if !g.verify(canonical(v), sig) || v.Get("app_id") != g.app || v.Get("seller_id") != g.merchant {
		return Event{}, ErrInvalid
	}
	ev := Event{ID: v.Get("notify_id"), Transaction: v.Get("trade_no"), Number: v.Get("out_trade_no"), Amount: yuan(v.Get("total_amount")), Currency: "CNY"}
	state := v.Get("trade_status")
	switch {
	case state == "TRADE_CLOSED" && v.Get("gmt_refund") != "":
		ev.Refund = ev.Amount
	case state == "TRADE_SUCCESS" || state == "TRADE_FINISHED":
		if v.Get("gmt_refund") != "" {
			ev.Refund = yuan(v.Get("refund_fee"))
			if ev.Refund <= 0 {
				return Event{}, ErrInvalid
			}
			if id := v.Get("out_biz_no"); id != "" {
				ev.ID = "refund:" + ev.Transaction + ":" + id
			}
			ev.Incremental = true
		}
	default:
		return Event{}, ErrIgnored
	}
	return ev, nil
}
