package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"database/sql"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func policyError(field, msg string) *domain.APIError {
	e := domain.NewAPIError(400, domain.CodeInvalidArgument, msg, false)
	e.FieldErrors = map[string]string{field: msg}
	return e
}

func mailbox(email string) bool {
	a, err := mail.ParseAddress(email)
	return err == nil && a.Address == email && isValidEmail(email)
}

func (s *Service) registrationPolicy(r *http.Request) (any, error) {
	ctx := r.Context()
	actor := domain.PrincipalFromContext(ctx)
	if actor.TokenScope != "" {
		return nil, denied()
	}
	c, e := db.Registration(ctx, s.database)
	if e != nil {
		return nil, e
	}
	if r.Method == "PUT" {
		if !s.VerifyRecentAuth(actor, 15*time.Minute) {
			return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "请重新登录后修改邮箱设置", false)
		}
		var req struct {
			db.RegistrationPolicy
			Password string `json:"smtp_password"`
		}
		if e := httpwrap.DecodeJSON(r, &req); e != nil {
			return nil, e
		}
		for field, list := range map[string][]string{"allow": req.Allow, "deny": req.Deny} {
			for i, v := range list {
				d := db.RegistrationDomain(v)
				if d == "" {
					return nil, policyError(field, "请填写完整域名，例如 example.com")
				}
				list[i] = d
			}
		}
		if req.Allow == nil {
			req.Allow = []string{}
		}
		if req.Deny == nil {
			req.Deny = []string{}
		}
		req.Host = strings.TrimSpace(req.Host)
		req.From = strings.TrimSpace(req.From)
		req.Username = strings.TrimSpace(req.Username)
		if req.Port == 0 {
			req.Port = 587
		}
		if req.Restricted() || req.Host != "" {
			if req.Host == "" || strings.ContainsAny(req.Host, " /\\:@\r\n") {
				return nil, policyError("smtp_host", "请填写 SMTP 主机名")
			}
			if req.Port < 1 || req.Port > 65535 {
				return nil, policyError("smtp_port", "端口无效")
			}
			if !mailbox(req.From) {
				return nil, policyError("smtp_from", "发件邮箱无效")
			}
		}
		if req.Username == "" || req.Host != c.Host || req.Username != c.Username {
			c.PasswordEnc = ""
		}
		if req.Password != "" && req.Username != "" {
			c.PasswordEnc, e = s.cfg.Seal(req.Password, db.RegistrationKey)
			if e != nil {
				return nil, e
			}
		}
		if req.Username != "" && c.PasswordEnc == "" {
			return nil, policyError("smtp_password", "请填写 SMTP 密码")
		}
		c.RegistrationPolicy = req.RegistrationPolicy
		e = s.database.WithTx(ctx, func(tx *db.Tx) error {
			if e := db.PutSetting(ctx, tx, db.RegistrationKey, c, actor.UserID, domain.NowUTC()); e != nil {
				return e
			}
			return db.InsertAudit(ctx, tx, domain.AuditEventDTO{Service: "admin", Action: "admin.registration_domains.update", ActorID: actor.UserID, ActorRole: actor.Role, TargetType: "settings", TargetID: db.RegistrationKey})
		})
		if e != nil {
			return nil, e
		}
	}
	return struct {
		db.RegistrationPolicy
		Configured bool `json:"smtp_password_configured"`
	}{c.RegistrationPolicy, c.PasswordEnc != ""}, nil
}

// EmailVerificationRequired reports whether new registrations require email
// verification and whether SMTP delivery is configured.
func (s *Service) EmailVerificationRequired(ctx context.Context) (required bool, smtpReady bool) {
	if s == nil || s.database == nil {
		return false, false
	}
	c, err := db.Registration(ctx, s.database)
	if err != nil {
		return false, false
	}
	smtpReady = smtpConfigured(c)
	var totalUsers int
	if err := s.database.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&totalUsers); err != nil || totalUsers == 0 {
		return false, smtpReady
	}
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		return c.Restricted(), smtpReady
	}
	if c.Restricted() || st.RequireEmailVerification {
		return true, smtpReady
	}
	return false, smtpReady
}

func (s *Service) sendRegistrationCode(r *http.Request) (any, error) {
	var req struct {
		Email   string             `json:"email"`
		Captcha *CaptchaSubmission `json:"captcha"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	email := normalizeEmail(req.Email)
	if !mailbox(email) {
		return nil, policyError("email", "邮箱格式无效")
	}
	ctx := r.Context()
	var totalUsers int
	if e := s.database.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&totalUsers); e != nil {
		return nil, e
	}
	st, e := db.Settings(ctx, s.database, s.cfg)
	if e != nil {
		return nil, e
	}
	if totalUsers > 0 && !st.RegistrationEnabled {
		return nil, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "当前未开放注册", false)
	}
	if totalUsers > 0 {
		if apiErr := s.verifyCaptcha(ctx, r, "register", req.Captcha); apiErr != nil {
			return nil, apiErr
		}
	}
	var existing int
	if e = s.database.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(email) = ?`, email).Scan(&existing); e != nil {
		return nil, e
	}
	if existing > 0 {
		apiErr := domain.NewAPIError(http.StatusConflict, domain.CodeNameConflict, "该邮箱已注册", false)
		apiErr.FieldErrors = map[string]string{"email": "该邮箱已注册"}
		return nil, apiErr
	}
	c, e := db.Registration(ctx, s.database)
	if e != nil {
		return nil, e
	}
	needVerify := totalUsers > 0 && (st.RequireEmailVerification || c.Restricted())
	if !needVerify {
		return map[string]any{"required": false, "sent": false}, nil
	}
	if !smtpConfigured(c) {
		if !c.Restricted() && !st.RequireEmailVerification {
			return map[string]any{"required": false, "sent": false}, nil
		}
		return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeProviderError, "邮件服务暂不可用，请联系管理员配置 SMTP", false)
	}
	for key, n := range map[string]int{"registration:send:" + email: 1, "registration:ip:" + clientIP(r): 8} {
		if ok, retry := s.database.CheckRateLimit(ctx, key, n, time.Minute); !ok {
			err := domain.NewAPIError(429, domain.CodeRateLimited, "发送频繁，请稍后重试", true)
			err.RetryAfterSeconds = &retry
			return nil, err
		}
	}
	password := ""
	if c.PasswordEnc != "" {
		password, e = s.cfg.OpenSecret(c.PasswordEnc, db.RegistrationKey)
		if e != nil {
			return nil, e
		}
	}
	number, e := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if e != nil {
		return nil, e
	}
	code := fmt.Sprintf("%06d", number.Int64())
	enc, e := s.cfg.Seal(code, "registration:"+email)
	if e != nil {
		return nil, e
	}
	if e = s.sendCode(ctx, c.RegistrationPolicy, password, email, code); e != nil {
		return nil, domain.NewAPIError(502, domain.CodeProviderError, "验证码发送失败，请稍后重试或联系管理员", true)
	}
	e = s.database.WithTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM registration_codes WHERE expires_at<=?", domain.NowUTC()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO registration_codes(email,code_enc,expires_at) VALUES(?,?,?)
   ON CONFLICT(email) DO UPDATE SET code_enc=excluded.code_enc,expires_at=excluded.expires_at`, email, enc, formatTime(time.Now().Add(10*time.Minute)))
		return err
	})
	if e != nil {
		return nil, e
	}
	return map[string]any{"required": true, "sent": true, "expires_in_seconds": 600}, nil
}

func (s *Service) verifyRegistrationCode(r *http.Request) (any, error) {
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	email := normalizeEmail(req.Email)
	code := strings.TrimSpace(req.Code)
	if !mailbox(email) {
		return nil, policyError("email", "邮箱格式无效")
	}
	if code == "" {
		return nil, policyError("code", "请输入验证码")
	}
	ctx := r.Context()
	for key, n := range map[string]int{
		"registration:verify:" + email:          10,
		"registration:verify:ip:" + clientIP(r): 20,
	} {
		if ok, retry := s.database.CheckRateLimit(ctx, key, n, 10*time.Minute); !ok {
			if retry < 1 {
				retry = 1
			}
			err := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, "验证次数过多，请稍后重试", true)
			err.RetryAfterSeconds = &retry
			return nil, err
		}
	}
	var enc string
	err := s.database.QueryRow(ctx, "SELECT code_enc FROM registration_codes WHERE email=? AND expires_at>?", email, domain.NowUTC()).Scan(&enc)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	expected, decErr := s.cfg.OpenSecret(enc, "registration:"+email)
	if err == sql.ErrNoRows || decErr != nil || subtle.ConstantTimeCompare([]byte(code), []byte(expected)) != 1 {
		return nil, policyError("code", "验证码错误或已过期")
	}
	return map[string]any{"verified": true}, nil
}

func (s *Service) verifyRegistration(ctx context.Context, tx *db.Tx, email, code string) error {
	st, e := db.Settings(ctx, tx, s.cfg)
	if e != nil {
		return e
	}
	c, e := db.Registration(ctx, tx)
	if e != nil {
		return e
	}
	if !c.Restricted() && !st.RequireEmailVerification {
		return nil
	}
	if code == "" {
		return domain.NewAPIError(400, "EMAIL_VERIFICATION_REQUIRED", "请验证注册邮箱", false)
	}
	var enc string
	e = tx.QueryRow(ctx, "SELECT code_enc FROM registration_codes WHERE email=? AND expires_at>?", email, domain.NowUTC()).Scan(&enc)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	expected, err := s.cfg.OpenSecret(enc, "registration:"+email)
	if e == sql.ErrNoRows || err != nil || subtle.ConstantTimeCompare([]byte(code), []byte(expected)) != 1 {
		return policyError("verification_code", "验证码错误或已过期")
	}
	if !c.Permits(email, true) {
		return domain.NewAPIError(403, domain.CodePermissionDenied, "该邮箱域名未开放注册", false)
	}
	_, e = tx.Exec(ctx, "DELETE FROM registration_codes WHERE email=? AND code_enc=?", email, enc)
	return e
}

func deliverRegistrationCode(ctx context.Context, c db.RegistrationPolicy, password, email, code string) error {
	return deliverMail(
		ctx, c, password, email,
		"MeowPan verification code",
		fmt.Sprintf("MeowPan 注册验证码：%s，10 分钟内有效。", code),
	)
}

func deliverMail(ctx context.Context, c db.RegistrationPolicy, password, email, subject, body string) error {
	c.Host = strings.TrimSpace(c.Host)
	c.From = strings.TrimSpace(c.From)
	c.Username = strings.TrimSpace(c.Username)
	if strings.ContainsAny(c.From, "\r\n") || strings.ContainsAny(email, "\r\n") || strings.ContainsAny(subject, "\r\n") {
		return fmt.Errorf("invalid email header")
	}
	conn, e := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
	if e != nil {
		return e
	}
	defer conn.Close()
	if e = conn.SetDeadline(time.Now().Add(15 * time.Second)); e != nil {
		return e
	}
	cfg := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	if c.Port == 465 {
		conn = tls.Client(conn, cfg)
	}
	client, e := smtp.NewClient(conn, c.Host)
	if e != nil {
		return e
	}
	defer client.Close()
	if c.Port != 465 {
		if e = client.StartTLS(cfg); e != nil {
			return e
		}
	}
	if c.Username != "" {
		if e = client.Auth(smtp.PlainAuth("", c.Username, password, c.Host)); e != nil {
			return e
		}
	}
	if e = client.Mail(c.From); e != nil {
		return e
	}
	if e = client.Rcpt(email); e != nil {
		return e
	}
	w, e := client.Data()
	if e != nil {
		return e
	}
	if _, e = fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n", c.From, email, subject, body); e != nil {
		return e
	}
	if e = w.Close(); e != nil {
		return e
	}
	_ = client.Quit()
	return nil
}
