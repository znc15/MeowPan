package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	for _, prefix := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "168.63.129.16/32", "64:ff9b::/96", "2002::/16", "2001::/32"} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return false
		}
	}
	return true
}

func parseWebhook(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	bad := invalid("请输入公网 HTTPS 地址")
	if e != nil || len(raw) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil, bad
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		if !publicIP(ip) {
			return nil, bad
		}
	} else if db.RegistrationDomain(host) == "" || strings.HasSuffix(host, ".localhost") {
		return nil, bad
	}
	if u.Port() != "" {
		n, err := strconv.Atoi(u.Port())
		if err != nil || n < 1 || n > 65535 {
			return nil, bad
		}
	}
	return u, nil
}

func webhookClient() *http.Client {
	// ControlContext sees the actual resolved socket address for each connection.
	dialer := net.Dialer{ControlContext: func(_ context.Context, _, addr string, _ syscall.RawConn) error {
		ip, err := netip.ParseAddrPort(addr)
		if err != nil || !publicIP(ip.Addr()) {
			return errors.New("non-public destination")
		}
		return nil
	}}
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: dialer.DialContext, DisableCompression: true, IdleConnTimeout: 30 * time.Second}}
}

func (s *Service) createWebhook(r *http.Request) (any, error) {
	var in struct {
		URL string `json:"url"`
	}
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	u, e := parseWebhook(strings.TrimSpace(in.URL))
	if e != nil {
		return nil, e
	}
	return s.saveKey(r, u)
}

func (s *Service) rotateWebhook(r *http.Request) (any, error) {
	return s.saveKey(r, nil)
}

func (s *Service) saveKey(r *http.Request, u *url.URL) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	raw := make([]byte, 32)
	if _, e := rand.Read(raw); e != nil {
		return nil, e
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	enc, e := s.cfg.Seal(secret, "notify:key:"+p.UserID)
	if e != nil {
		return nil, e
	}
	var host string
	e = s.db.WithTx(ctx, func(tx *db.Tx) error {
		if u == nil {
			if err := tx.QueryRow(ctx, `UPDATE notify_subscriptions SET secret_enc=? WHERE user_id=? AND channel='webhook' RETURNING destination`, enc, p.UserID).Scan(&host); err != nil {
				return err
			}
			return audit(ctx, tx, "webhook.rotate")
		}
		host = u.Host
		endpoint, err := s.cfg.Seal(u.String(), "notify:url:"+p.UserID)
		if err != nil {
			return err
		}
		if err = db.Changed(tx.Exec(ctx, `INSERT INTO notify_subscriptions(id,user_id,channel,destination,url_enc,secret_enc)
  VALUES(?,?,'webhook',?,?,?) ON CONFLICT(user_id,channel) DO NOTHING`, uuid.NewString(), p.UserID, host, endpoint, enc)); err != nil {
			return err
		}
		return audit(ctx, tx, "webhook.create")
	})
	return map[string]string{"secret": secret, "webhook_host": host}, e
}

type webhookEvent struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Resource string `json:"resource_id"`
	Occurred string `json:"occurred_at"`
}

func (s *Service) postWebhook(ctx context.Context, d *delivery) string {
	endpoint, err := s.cfg.OpenSecret(d.urlEnc, "notify:url:"+d.uid)
	if err != nil {
		return "key_unavailable"
	}
	key, err := s.cfg.OpenSecret(d.keyEnc, "notify:key:"+d.uid)
	if err != nil {
		return "key_unavailable"
	}
	payload, err := json.Marshal(webhookEvent{d.id(), d.kind, d.resource, d.occurred})
	if err != nil {
		return "invalid_payload"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "invalid_endpoint"
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(timestamp + "."))
	mac.Write(payload)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-MeowPan-Timestamp", timestamp)
	req.Header.Set("X-MeowPan-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Idempotency-Key", d.id())
	res, err := s.client.Do(req)
	if err != nil {
		return "network_error"
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "http_" + strconv.Itoa(res.StatusCode)
	}
	return ""
}
