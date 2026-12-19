package payments

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

type localTransport func(*http.Request) (*http.Response, error)

func (f localTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHostedPayments(t *testing.T) {
	o := Order{Number: "MP101", Name: "会员", Amount: 1900, Until: time.Now().Add(time.Hour)}
	for _, name := range []string{"stripe", "custom"} {
		t.Run(name, func(t *testing.T) {
			g := Gateway{channel: name, secret: strings.Repeat("s", 32), base: "https://meow.test", returnURL: "https://meow.test/billing"}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				ts := r.Header.Get("X-Meowpan-Timestamp")
				if !signed(g.secret, ts+"."+string(b), r.Header.Get("X-Meowpan-Signature")) {
					t.Error("custom signature")
				}
				if r.URL.Path == "/refund" {
					fmt.Fprint(w, `{"accepted":true}`)
					return
				}
				if r.URL.Path != "/checkout" || !strings.Contains(string(b), `"amount_cents":1900`) {
					t.Error("custom order")
				}
				fmt.Fprint(w, `{"checkout_url":"https://pay.test/1","order_no":"MP101"}`)
			}))
			defer server.Close()
			g.client = server.Client()
			g.endpoint = server.URL
			if name == "stripe" {
				g.client = &http.Client{Transport: localTransport(func(r *http.Request) (*http.Response, error) {
					if r.Header.Get("Idempotency-Key") == "" {
						t.Fatal("missing idempotency")
					}
					body := `{"livemode":true,"url":"https://pay.test/1","id":"cs_1"}`
					if r.URL.Path == "/v1/refunds" {
						body = `{"id":"re_1","status":"pending"}`
					} else if r.FormValue("payment_intent_data[metadata][order_no]") != "MP101" || r.FormValue("line_items[0][price_data][unit_amount]") != "1900" {
						t.Fatal("wrong stripe form")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
				})}
			}
			if link, e := g.Checkout(t.Context(), o); e != nil || link != "https://pay.test/1" {
				t.Fatalf("checkout: %v", e)
			}
			refund := o
			refund.Transaction = "ch_1"
			if ev, e := g.Refund(t.Context(), refund); e != nil || ev != nil {
				t.Fatal(e)
			}
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			raw := `{"event_id":"n","order_no":"MP101","transaction_id":"ch_1","amount_cents":1900,"currency":"CNY","refunded_cents":300}`
			h := http.Header{}
			if name == "stripe" {
				raw = `{"id":"evt_1","type":"charge.refunded","livemode":true,"data":{"object":{"id":"ch_1","status":"succeeded","paid":true,"captured":true,"currency":"cny","amount":1900,"amount_captured":1900,"amount_refunded":300,"metadata":{"order_no":"MP101"}}}}`
				h.Set("Stripe-Signature", "t="+ts+",v1=00,v1="+hex.EncodeToString(mac(g.secret, ts+"."+raw)))
			} else {
				h.Set("X-Meowpan-Timestamp", ts)
				h.Set("X-Meowpan-Signature", hex.EncodeToString(mac(g.secret, ts+"."+raw)))
			}
			if ev, e := g.Notify(h, []byte(raw)); e != nil || ev.Number != o.Number || ev.Refund != 300 {
				t.Fatalf("notify: %+v %v", ev, e)
			}
			if _, e := g.Notify(h, []byte(raw+" ")); e == nil {
				t.Fatal("tampering accepted")
			}
		})
	}
}

func TestNativePayments(t *testing.T) {
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	g := Gateway{app: "app", merchant: "m", keyID: "key", serial: "serial", secret: strings.Repeat("a", 32), private: key, public: &key.PublicKey, base: "https://meow.test"}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	wxHeaders := func(body string) http.Header {
		h := http.Header{}
		h.Set("Wechatpay-Serial", g.keyID)
		h.Set("Wechatpay-Timestamp", ts)
		h.Set("Wechatpay-Nonce", "nonce")
		sig, _ := g.sign(ts + "\nnonce\n" + body + "\n")
		h.Set("Wechatpay-Signature", sig)
		return h
	}
	g.client = &http.Client{Transport: localTransport(func(r *http.Request) (*http.Response, error) {
		h := http.Header{}
		var body string
		if g.channel == "wechat" {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "WECHATPAY2-SHA256-RSA2048 ") {
				t.Fatal("wechat authorization")
			}
			switch r.URL.Path {
			case "/v3/pay/transactions/native":
				body = `{"code_url":"weixin://wxpay/bizpayurl?pr=abc"}`
			case "/v3/refund/domestic/refunds":
				payload, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(payload), `"out_refund_no":"Rord"`) {
					t.Fatal("refund identity")
				}
				body = `{"refund_id":"wx-r","status":"PROCESSING"}`
			default:
				t.Fatal(r.URL.Path)
			}
			h = wxHeaders(body)
		} else {
			if e := r.ParseForm(); e != nil {
				t.Fatal(e)
			}
			sig := r.Form.Get("sign")
			r.Form.Del("sign")
			if !g.verify(canonical(r.Form), sig) {
				t.Fatal("alipay signature")
			}
			reply := `{"code":"10000","out_trade_no":"ord","qr_code":"https://qr.alipay.com/a"}`
			method := r.Form.Get("method")
			if method == "alipay.trade.refund" {
				reply = `{"code":"10000","out_trade_no":"ord","trade_no":"t","refund_fee":"19.00"}`
			}
			sig, _ = g.sign(reply)
			body = fmt.Sprintf(`{"%s_response":%s,"sign":"%s"}`, strings.ReplaceAll(method, ".", "_"), reply, sig)
		}
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	for _, ch := range []string{"alipay", "wechat"} {
		g.channel = ch
		o := Order{Number: "ord", Name: "会员", Amount: 1900, Until: time.Now().Add(time.Hour)}
		if link, e := g.Checkout(context.Background(), o); e != nil || link == "" {
			t.Fatalf("%s: %v", ch, e)
		}
		var raw []byte
		var h http.Header
		if ch == "alipay" {
			v := url.Values{"app_id": {"app"}, "seller_id": {"m"}, "trade_no": {"t"}, "out_trade_no": {"ord"}, "notify_id": {"n"}, "trade_status": {"TRADE_SUCCESS"}, "total_amount": {"19.00"}}
			sig, _ := g.sign(canonical(v))
			v.Set("sign", sig)
			v.Set("sign_type", "RSA2")
			raw = []byte(v.Encode())
		} else {
			block, _ := aes.NewCipher([]byte(g.secret))
			aead, _ := cipher.NewGCM(block)
			nonce := "123456789012"
			msg := `{"mchid":"m","appid":"app","trade_state":"SUCCESS","out_trade_no":"ord","transaction_id":"t","amount":{"total":1900,"currency":"CNY"}}`
			ct := aead.Seal(nil, []byte(nonce), []byte(msg), []byte("transaction"))
			raw, _ = json.Marshal(map[string]any{"id": "n", "event_type": "TRANSACTION.SUCCESS", "resource": map[string]string{"algorithm": "AEAD_AES_256_GCM", "associated_data": "transaction", "nonce": nonce, "ciphertext": base64.StdEncoding.EncodeToString(ct)}})
			h = wxHeaders(string(raw))
		}
		if ev, e := g.Notify(h, raw); e != nil || ev.Amount != 1900 || ev.Number != "ord" {
			t.Fatalf("%s notify: %+v %v", ch, ev, e)
		}
		if _, e := g.Notify(h, append(raw, '!')); e == nil {
			t.Fatal("modified notification accepted")
		}
		o.Transaction = "t"
		refund, err := g.Refund(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		if ch == "alipay" {
			if refund == nil || refund.Refund != o.Amount {
				t.Fatal("alipay signed refund")
			}
			continue
		}
		if refund != nil {
			t.Fatal("processing refund settled early")
		}
		block, _ := aes.NewCipher([]byte(g.secret))
		aead, _ := cipher.NewGCM(block)
		nonce := "abcdefgh1234"
		msg := `{"mchid":"m","transaction_id":"t","out_trade_no":"ord","refund_id":"wx-r","refund_status":"SUCCESS","amount":{"total":1900,"refund":500}}`
		ct := aead.Seal(nil, []byte(nonce), []byte(msg), []byte("refund"))
		raw, _ = json.Marshal(map[string]any{"id": "refund-notification", "event_type": "REFUND.SUCCESS", "resource": map[string]string{"algorithm": "AEAD_AES_256_GCM", "associated_data": "refund", "nonce": nonce, "ciphertext": base64.StdEncoding.EncodeToString(ct)}})
		if ev, err := g.Notify(wxHeaders(string(raw)), raw); err != nil || !ev.Incremental || ev.Refund != 500 || ev.ID != "refund:wx-r" {
			t.Fatal("wechat partial refund", err)
		}
	}
}
