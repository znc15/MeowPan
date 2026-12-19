package notify

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type mailer struct {
	cfg   *config.Config
	roots *x509.CertPool
}

func mailbox(addr string) bool {
	a, err := mail.ParseAddress(addr)
	return err == nil && a.Address == addr && !strings.ContainsAny(addr, "\r\n")
}

func mailAvailable(c db.RegistrationConfig, to string) bool {
	return c.Host != "" && c.Port > 0 && mailbox(c.From) && mailbox(to) && (c.Username == "" || c.PasswordEnc != "")
}

// Use the site's live SMTP settings and the same TLS policy as registration.
func (m mailer) send(ctx context.Context, c db.RegistrationConfig, to, id, subject, body string) error {
	if !mailAvailable(c, to) {
		return errors.New("SMTP unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	tlsCfg := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, RootCAs: m.roots}
	var stream net.Conn = conn
	if c.Port == 465 {
		stream = tls.Client(conn, tlsCfg)
	}
	client, err := smtp.NewClient(stream, c.Host)
	if err != nil {
		return err
	}
	defer client.Close()
	if c.Port != 465 {
		if err = client.StartTLS(tlsCfg); err != nil {
			return err
		}
	}
	if c.Username != "" {
		password, e := m.cfg.OpenSecret(c.PasswordEnc, db.RegistrationKey)
		if e != nil {
			return e
		}
		if e = client.Auth(smtp.PlainAuth("", c.Username, password, c.Host)); e != nil {
			return e
		}
	}
	if err = client.Mail(c.From); err != nil {
		return err
	}
	if err = client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	_, host, _ := strings.Cut(c.From, "@")
	if _, err = fmt.Fprintf(w, "From: MeowPan <%s>\r\nTo: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", c.From, to, time.Now().UTC().Format(time.RFC1123Z), id, host, mime.BEncoding.Encode("UTF-8", "MeowPan "+subject)); err != nil {
		return err
	}
	data := base64.StdEncoding.EncodeToString([]byte(body))
	for len(data) > 0 {
		n := min(76, len(data))
		if _, err = fmt.Fprintln(w, data[:n]); err != nil {
			return err
		}
		data = data[n:]
	}
	if err = w.Close(); err != nil {
		return err
	}
	_ = client.Quit()
	return nil
}

func (s *Service) limit(ctx context.Context, bucket string, n int) error {
	if ok, retry := s.db.CheckRateLimit(ctx, "notify:"+bucket, n, time.Minute); !ok {
		e := domain.NewAPIError(429, domain.CodeRateLimited, "请求频繁，请稍后重试", true)
		e.RetryAfterSeconds = &retry
		return e
	}
	return nil
}

func (s *Service) sendCode(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	c, e := db.Registration(ctx, s.db)
	if e != nil {
		return nil, e
	}
	if !mailAvailable(c, p.Email) {
		return nil, domain.NewAPIError(503, domain.CodeProviderError, "邮件服务暂不可用", false)
	}
	if e = s.limit(ctx, "send:"+p.UserID, 1); e != nil {
		return nil, e
	}
	n, e := rand.Int(rand.Reader, big.NewInt(1000000))
	if e != nil {
		return nil, e
	}
	code := fmt.Sprintf("%06d", n.Int64())
	enc, e := s.cfg.Seal(code, "notify:"+p.UserID+":"+p.Email)
	if e != nil {
		return nil, e
	}
	if e = s.mail.send(ctx, c, p.Email, uuid.NewString(), "确认邮件订阅", "订阅验证码："+code+"，10 分钟内有效。\r\n如非本人操作，请忽略此邮件。"); e != nil {
		return nil, domain.NewAPIError(502, domain.CodeProviderError, "验证码发送失败，请稍后重试", true)
	}
	_, e = s.db.Exec(ctx, `INSERT INTO notify_codes(user_id,email,code_enc,expires_at) VALUES(?,?,?,?)
 ON CONFLICT(user_id) DO UPDATE SET email=excluded.email,code_enc=excluded.code_enc,expires_at=excluded.expires_at`, p.UserID, p.Email, enc, time.Now().Add(10*time.Minute).Unix())
	return nil, e
}

func (s *Service) confirmEmail(r *http.Request) (any, error) {
	var in struct {
		Code string `json:"code"`
	}
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if e := s.limit(ctx, "confirm:"+p.UserID, 6); e != nil {
		return nil, e
	}
	return nil, s.db.WithTx(ctx, func(tx *db.Tx) error {
		var enc string
		e := tx.QueryRow(ctx, `DELETE FROM notify_codes WHERE user_id=? AND email=? AND expires_at>? RETURNING code_enc`, p.UserID, p.Email, time.Now().Unix()).Scan(&enc)
		if e == sql.ErrNoRows {
			return invalid("验证码错误或已过期")
		}
		if e != nil {
			return e
		}
		expected, e := s.cfg.OpenSecret(enc, "notify:"+p.UserID+":"+p.Email)
		if e != nil {
			return e
		}
		if expected != in.Code {
			return invalid("验证码错误或已过期")
		}
		if _, e = tx.Exec(ctx, "DELETE FROM notify_subscriptions WHERE user_id=? AND channel='email' AND destination<>?", p.UserID, p.Email); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `INSERT INTO notify_subscriptions(id,user_id,channel,destination) VALUES(?,?,'email',?)
  ON CONFLICT(user_id,channel) DO NOTHING`, uuid.NewString(), p.UserID, p.Email); e != nil {
			return e
		}
		return audit(ctx, tx, "email.subscribe")
	})
}
