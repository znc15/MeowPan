// Package payments handles merchant protocols. Only verified provider events may settle an order.
package payments

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Order struct {
	Number      string    `json:"order_no"`
	Name        string    `json:"name"`
	Amount      int64     `json:"amount_cents"`
	Transaction string    `json:"transaction_id,omitempty"`
	Until       time.Time `json:"expires_at,omitzero"`
}

type Event struct {
	ID          string `json:"event_id"`
	Number      string `json:"order_no"`
	Transaction string `json:"transaction_id"`
	Amount      int64  `json:"amount_cents"`
	Currency    string `json:"currency"`
	Refund      int64  `json:"refunded_cents"`
	Incremental bool   `json:"-"`
}

type Gateway struct {
	channel, base, returnURL, endpoint, app, merchant, serial, keyID, apiKey, secret string
	private                                                                          *rsa.PrivateKey
	public                                                                           *rsa.PublicKey
	client                                                                           *http.Client
}

var ErrInvalid = errors.New("invalid payment message")
var ErrIgnored = errors.New("unrelated notification")

func secureURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

func pemBytes(raw string) []byte {
	raw = strings.ReplaceAll(raw, `\n`, "\n")
	if block, _ := pem.Decode([]byte(raw)); block != nil {
		return block.Bytes
	}
	b, _ := base64.StdEncoding.DecodeString(raw)
	return b
}

func keyPair(private, public string) (*rsa.PrivateKey, *rsa.PublicKey) {
	raw := pemBytes(private)
	key, _ := x509.ParsePKCS1PrivateKey(raw)
	if key == nil {
		v, _ := x509.ParsePKCS8PrivateKey(raw)
		key, _ = v.(*rsa.PrivateKey)
	}
	v, _ := x509.ParsePKIXPublicKey(pemBytes(public))
	pub, _ := v.(*rsa.PublicKey)
	if key == nil || pub == nil || key.N.BitLen() < 2048 || pub.N.BitLen() < 2048 {
		return nil, nil
	}
	return key, pub
}

func Configured(base string) map[string]*Gateway {
	out := map[string]*Gateway{}
	base = strings.TrimRight(base, "/")
	if !secureURL(base) {
		return out
	}
	for _, ch := range []string{"wechat", "alipay", "stripe", "custom"} {
		get := func(k string) string { return strings.TrimSpace(os.Getenv("MEOWPAN_" + strings.ToUpper(ch) + "_" + k)) }
		g := &Gateway{channel: ch, base: base, returnURL: base + "/billing", client: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
		if u := get("RETURN_URL"); secureURL(u) {
			g.returnURL = u
		}
		switch ch {
		case "wechat", "alipay":
			g.app, g.merchant = get("APP_ID"), get("MERCHANT_ID")
			g.private, g.public = keyPair(get("PRIVATE_KEY"), get("PUBLIC_KEY"))
			if g.app == "" || g.merchant == "" || g.private == nil {
				continue
			}
			if ch == "wechat" {
				g.serial, g.keyID, g.secret = get("SERIAL"), get("PUBLIC_KEY_ID"), get("API_V3_KEY")
				if g.serial == "" || g.keyID == "" || len(g.secret) != 32 {
					continue
				}
			}
		case "stripe":
			g.apiKey, g.secret = get("SECRET_KEY"), get("WEBHOOK_SECRET")
			if !strings.HasPrefix(g.apiKey, "sk_live_") || !strings.HasPrefix(g.secret, "whsec_") || len(g.apiKey) < 24 || len(g.secret) < 24 {
				continue
			}
		case "custom":
			g.endpoint, g.secret = strings.TrimRight(get("URL"), "/"), get("SECRET")
			if !secureURL(g.endpoint) || len(g.secret) < 32 {
				continue
			}
		}
		out[ch] = g
	}
	return out
}

func (g *Gateway) notifyURL() string { return g.base + "/api/v1/billing/notify/" + g.channel }

func (g *Gateway) request(ctx context.Context, endpoint string, body string, headers map[string]string, out any) error {
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, e := g.client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if e != nil || resp.StatusCode/100 != 2 {
		return ErrInvalid
	}
	if g.channel == "wechat" && !g.wechatSignature(resp.Header, raw) {
		return ErrInvalid
	}
	return json.Unmarshal(raw, out)
}

func (g *Gateway) Checkout(ctx context.Context, o Order) (string, error) {
	var link string
	var e error
	switch g.channel {
	case "wechat":
		link, e = g.wechat(ctx, o)
	case "alipay":
		link, e = g.alipay(ctx, o)
	case "stripe":
		v := url.Values{
			"mode": {"payment"}, "success_url": {g.returnURL}, "cancel_url": {g.returnURL},
			"expires_at":              {strconv.FormatInt(o.Until.Unix(), 10)},
			"line_items[0][quantity]": {"1"}, "line_items[0][price_data][currency]": {"cny"},
			"line_items[0][price_data][unit_amount]":        {strconv.FormatInt(o.Amount, 10)},
			"line_items[0][price_data][product_data][name]": {o.Name},
			"payment_intent_data[metadata][order_no]":       {o.Number}, "client_reference_id": {o.Number},
		}
		var res struct {
			URL      string
			ID       string
			Livemode bool
		}
		e = g.stripe(ctx, "checkout/sessions", o.Number, v, &res)
		if !res.Livemode || res.ID == "" {
			return "", ErrInvalid
		}
		link = res.URL
	case "custom":
		var res struct {
			URL    string `json:"checkout_url"`
			Number string `json:"order_no"`
		}
		e = g.custom(ctx, "checkout", o, &res)
		if res.Number != o.Number {
			return "", ErrInvalid
		}
		link = res.URL
	}
	if e != nil {
		return "", e
	}
	if g.channel == "wechat" && strings.HasPrefix(link, "weixin://wxpay/") {
		return link, nil
	}
	if !secureURL(link) {
		return "", ErrInvalid
	}
	return link, nil
}

// Refund requests a full reversal. Asynchronous channels settle only on a signed refund event.
func (g *Gateway) Refund(ctx context.Context, o Order) (*Event, error) {
	switch g.channel {
	case "alipay":
		if _, e := g.alipay(ctx, o); e != nil {
			return nil, e
		}
		return &Event{ID: "refund:" + o.Number, Number: o.Number, Transaction: o.Transaction, Amount: o.Amount, Currency: "CNY", Refund: o.Amount}, nil
	case "wechat":
		_, e := g.wechat(ctx, o)
		return nil, e
	case "stripe":
		var res struct{ ID, Status string }
		e := g.stripe(ctx, "refunds", "refund-"+o.Number, url.Values{"charge": {o.Transaction}, "amount": {strconv.FormatInt(o.Amount, 10)}}, &res)
		if e != nil || res.ID == "" || res.Status == "failed" || res.Status == "canceled" {
			return nil, ErrInvalid
		}
		return nil, nil
	case "custom":
		var res struct{ Accepted bool }
		if e := g.custom(ctx, "refund", o, &res); e != nil || !res.Accepted {
			return nil, ErrInvalid
		}
		return nil, nil
	}
	return nil, ErrInvalid
}

func (g *Gateway) Notify(h http.Header, raw []byte) (Event, error) {
	var ev Event
	var e error
	switch g.channel {
	case "wechat":
		ev, e = g.wechatEvent(h, raw)
	case "alipay":
		ev, e = g.alipayEvent(raw)
	case "stripe":
		ev, e = g.stripeEvent(h, raw)
	case "custom":
		ts := h.Get("X-Meowpan-Timestamp")
		if fresh(ts) && signed(g.secret, ts+"."+string(raw), h.Get("X-Meowpan-Signature")) {
			ev.Refund = -1
			e = json.Unmarshal(raw, &ev)
		} else {
			e = ErrInvalid
		}
	}
	if e != nil {
		return Event{}, e
	}
	if ev.ID == "" || ev.Transaction == "" || ev.Number == "" || ev.Currency != "CNY" || ev.Amount <= 0 || ev.Refund < 0 || ev.Refund > ev.Amount {
		return Event{}, ErrInvalid
	}
	return ev, nil
}

func fresh(ts string) bool {
	n, e := strconv.ParseInt(ts, 10, 64)
	d := time.Now().Unix() - n
	return e == nil && d >= -300 && d <= 300
}
func mac(secret, data string) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(data))
	return h.Sum(nil)
}
func signed(secret, data, sig string) bool {
	b, e := hex.DecodeString(sig)
	return e == nil && hmac.Equal(b, mac(secret, data))
}
func (g *Gateway) custom(ctx context.Context, op string, o Order, out any) error {
	payload, _ := json.Marshal(struct {
		Order
		Currency string `json:"currency"`
		Notify   string `json:"notify_url"`
		Return   string `json:"return_url"`
	}{o, "CNY", g.notifyURL(), g.returnURL})
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	return g.request(ctx, g.endpoint+"/"+op, string(payload), map[string]string{
		"Idempotency-Key": op + "-" + o.Number, "X-Meowpan-Timestamp": ts,
		"X-Meowpan-Signature": hex.EncodeToString(mac(g.secret, ts+"."+string(payload))),
	}, out)
}

func (g *Gateway) stripe(ctx context.Context, path, key string, v url.Values, out any) error {
	return g.request(ctx, "https://api.stripe.com/v1/"+path, v.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Authorization": "Bearer " + g.apiKey, "Idempotency-Key": key}, out)
}

func (g *Gateway) stripeEvent(h http.Header, raw []byte) (Event, error) {
	parts := strings.Split(h.Get("Stripe-Signature"), ",")
	var ts string
	var signatures []string
	for _, part := range parts {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		if k == "t" {
			ts = v
		} else if k == "v1" {
			signatures = append(signatures, v)
		}
	}
	ok := false
	for _, s := range signatures {
		if signed(g.secret, ts+"."+string(raw), s) {
			ok = true
			break
		}
	}
	if !fresh(ts) || !ok {
		return Event{}, ErrInvalid
	}
	var msg struct {
		ID, Type string
		Livemode bool
		Data     struct {
			Object struct {
				ID, Status, Currency string
				Paid, Captured       bool
				Amount               int64
				AmountCaptured       int64 `json:"amount_captured"`
				Refunded             int64 `json:"amount_refunded"`
				Metadata             map[string]string
			}
		}
	}
	if json.Unmarshal(raw, &msg) != nil || !msg.Livemode {
		return Event{}, ErrInvalid
	}
	c := msg.Data.Object
	if (msg.Type != "charge.succeeded" && msg.Type != "charge.refunded") || c.Metadata["order_no"] == "" {
		return Event{}, ErrIgnored
	}
	if !c.Paid || !c.Captured || c.Status != "succeeded" || c.AmountCaptured != c.Amount || (msg.Type == "charge.refunded" && c.Refunded <= 0) {
		return Event{}, ErrInvalid
	}
	return Event{ID: msg.ID, Number: c.Metadata["order_no"], Transaction: c.ID, Amount: c.Amount, Currency: strings.ToUpper(c.Currency), Refund: c.Refunded}, nil
}

func (g *Gateway) sign(data string) (string, error) {
	digest := sha256.Sum256([]byte(data))
	sig, e := rsa.SignPKCS1v15(rand.Reader, g.private, crypto.SHA256, digest[:])
	return base64.StdEncoding.EncodeToString(sig), e
}
func (g *Gateway) verify(data, sig string) bool {
	digest := sha256.Sum256([]byte(data))
	b, e := base64.StdEncoding.DecodeString(sig)
	return e == nil && rsa.VerifyPKCS1v15(g.public, crypto.SHA256, digest[:], b) == nil
}
