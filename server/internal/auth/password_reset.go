package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	passwordResetTokenBytes         = 32
	passwordResetTokenTTL           = 15 * time.Minute
	passwordResetRateWindow         = 15 * time.Minute
	passwordResetEmailRateLimit     = 3
	passwordResetIPRateLimit        = 10
	passwordResetConfirmRateWindow  = 10 * time.Minute
	passwordResetConfirmIPRateLimit = 10
	passwordResetTimeLayout         = "2006-01-02T15:04:05.000000000Z"
)

func (s *Service) utcNow() time.Time {
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func smtpConfigured(c db.RegistrationConfig) bool {
	host := strings.TrimSpace(c.Host)
	from := strings.TrimSpace(c.From)
	return host != "" && !strings.ContainsAny(host, " /\\:@\r\n") &&
		c.Port >= 1 && c.Port <= 65535 &&
		mailbox(from) &&
		(strings.TrimSpace(c.Username) == "" || c.PasswordEnc != "")
}

type resetCodeCtxKey struct{}

func resetCodeFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	code, _ := ctx.Value(resetCodeCtxKey{}).(string)
	return code
}

func parseValidBaseURL(raw string) (string, bool) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	return raw, true
}

func (s *Service) resetBaseURL(ctx context.Context) (string, bool) {
	if s == nil {
		return "", false
	}
	if s.cfg != nil {
		if raw, ok := parseValidBaseURL(s.cfg.BaseURL); ok {
			return raw, true
		}
	}
	if s.database != nil {
		if st, err := db.Settings(ctx, s.database, s.cfg); err == nil {
			if raw, ok := parseValidBaseURL(st.SiteURL); ok {
				return raw, true
			}
		}
	}
	return "", false
}

// PasswordResetEnabled reports whether SMTP and BaseURL (or SiteURL) are configured for password reset.
func (s *Service) PasswordResetEnabled(ctx context.Context) bool {
	if s == nil || s.database == nil {
		return false
	}
	if _, ok := s.resetBaseURL(ctx); !ok {
		return false
	}
	c, err := db.Registration(ctx, s.database)
	if err != nil {
		return false
	}
	return smtpConfigured(c)
}

func invalidResetTokenError() *domain.APIError {
	return policyError("token", "重置链接无效或已过期")
}

func invalidResetCodeError() *domain.APIError {
	return policyError("code", "验证码无效或已过期")
}

func hashResetCode(email, code string) string {
	return hashToken(normalizeEmail(email) + ":" + strings.TrimSpace(code))
}

func deliverPasswordReset(ctx context.Context, c db.RegistrationPolicy, password, email, resetURL string) error {
	body := fmt.Sprintf("请打开以下链接重置 MeowPan 登录密码（15 分钟内有效，仅可使用一次）：\r\n%s\r\n", resetURL)
	if code := resetCodeFromContext(ctx); code != "" {
		body += fmt.Sprintf("或者在密码重置页面输入 6 位验证码：%s\r\n", code)
	}
	body += "如非本人操作，请忽略此邮件。"
	return deliverMail(
		ctx, c, password, email,
		"MeowPan password reset",
		body,
	)
}

func (s *Service) requestPasswordReset(r *http.Request) (any, error) {
	if s == nil || s.database == nil {
		return nil, internalError()
	}
	var req struct {
		Email   string             `json:"email"`
		Captcha *CaptchaSubmission `json:"captcha"`
	}
	if err := httpwrap.DecodeJSON(r, &req); err != nil {
		return nil, err
	}
	email := normalizeEmail(req.Email)
	if !mailbox(email) {
		return nil, policyError("email", "邮箱格式无效")
	}
	ctx := r.Context()
	c, err := db.Registration(ctx, s.database)
	if err != nil {
		return nil, err
	}
	baseURL, baseOK := s.resetBaseURL(ctx)
	if !smtpConfigured(c) || !baseOK {
		return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeProviderError, "邮件服务暂不可用", false)
	}
	if apiErr := s.verifyCaptcha(ctx, r, "password_reset", req.Captcha); apiErr != nil {
		return nil, apiErr
	}
	for _, rule := range []struct {
		key    string
		limit  int
		window time.Duration
	}{
		{key: "password_reset:req:ip:" + clientIP(r), limit: passwordResetIPRateLimit, window: passwordResetRateWindow},
		{key: "password_reset:req:email:" + email, limit: passwordResetEmailRateLimit, window: passwordResetRateWindow},
	} {
		if ok, retry := s.database.CheckRateLimit(ctx, rule.key, rule.limit, rule.window); !ok {
			if retry < 1 {
				retry = 1
			}
			apiErr := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, "请求过于频繁，请稍后再试", true)
			apiErr.RetryAfterSeconds = &retry
			return nil, apiErr
		}
	}
	smtpPassword := ""
	if strings.TrimSpace(c.Username) != "" {
		smtpPassword, err = s.cfg.OpenSecret(c.PasswordEnc, db.RegistrationKey)
		if err != nil {
			return nil, err
		}
	}

	var (
		userID       string
		userRole     string
		passwordHash string
		status       string
	)
	err = s.database.QueryRow(ctx, `SELECT id, role, password_hash, status FROM users WHERE LOWER(email) = ?`, email).
		Scan(&userID, &userRole, &passwordHash, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if status != "active" || strings.TrimSpace(passwordHash) == "" {
		return nil, nil
	}

	token, err := randomTokenHex(passwordResetTokenBytes)
	if err != nil {
		return nil, err
	}
	tokenHash := hashToken(token)
	codeNum, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return nil, err
	}
	resetCode := fmt.Sprintf("%06d", codeNum.Int64())
	codeHash := hashResetCode(email, resetCode)
	resetURL := baseURL + "/login#reset=" + token

	sender := s.sendReset
	if sender == nil {
		sender = deliverPasswordReset
	}
	sendCtx := context.WithValue(ctx, resetCodeCtxKey{}, resetCode)
	if err = sender(sendCtx, c.RegistrationPolicy, smtpPassword, email, resetURL); err != nil {
		s.database.RecordAudit(ctx, domain.AuditEventDTO{
			Level:      "warn",
			Service:    "api",
			Action:     "auth.password_reset_request",
			ActorID:    userID,
			ActorRole:  userRole,
			TargetType: "user",
			TargetID:   userID,
			RequestID:  httpwrap.RequestID(ctx),
			TraceID:    httpwrap.TraceID(ctx),
			ErrorCode:  domain.CodeProviderError,
			Details:    map[string]any{"delivery_failed": true},
		})
		return nil, nil
	}

	now := s.utcNow()
	nowStr := now.Format(passwordResetTimeLayout)
	expiresStr := now.Add(passwordResetTokenTTL).Format(passwordResetTimeLayout)

	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		var (
			curRole   string
			curStatus string
			curHash   string
			curEmail  string
		)
		if err := tx.QueryRow(ctx, s.forUpdate(`SELECT role, status, password_hash, LOWER(email) FROM users WHERE id = ?`), userID).
			Scan(&curRole, &curStatus, &curHash, &curEmail); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if curStatus != "active" || curHash != passwordHash || curEmail != email {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM password_reset_tokens WHERE expires_at <= ?`, nowStr); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO password_reset_tokens (user_id, token_hash, code_hash, expires_at, created_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET
				token_hash = excluded.token_hash,
				code_hash = excluded.code_hash,
				expires_at = excluded.expires_at,
				created_at = excluded.created_at
		`, userID, tokenHash, codeHash, expiresStr, nowStr); err != nil {
			return err
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{
			Level:      "info",
			Service:    "api",
			Action:     "auth.password_reset_request",
			ActorID:    userID,
			ActorRole:  curRole,
			TargetType: "user",
			TargetID:   userID,
			RequestID:  httpwrap.RequestID(ctx),
			TraceID:    httpwrap.TraceID(ctx),
		})
	})
	return nil, err
}

func (s *Service) confirmPasswordReset(r *http.Request) (any, error) {
	if s == nil || s.database == nil {
		return nil, internalError()
	}
	var req struct {
		Token       string `json:"token"`
		Email       string `json:"email"`
		Code        string `json:"code"`
		Password    string `json:"password"`
		NewPassword string `json:"new_password"`
	}
	if err := httpwrap.DecodeJSON(r, &req); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(req.Token)
	email := normalizeEmail(req.Email)
	code := strings.TrimSpace(req.Code)
	newPass := req.Password
	if newPass == "" {
		newPass = req.NewPassword
	}
	useCodeFlow := token == "" && (email != "" || code != "")

	fieldErrs := map[string]string{}
	if useCodeFlow {
		if !mailbox(email) {
			fieldErrs["email"] = "邮箱格式无效"
		}
		if len(code) != 6 {
			fieldErrs["code"] = "请输入 6 位验证码"
		}
	} else if token == "" {
		fieldErrs["token"] = "重置链接无效或已过期"
	}
	if utf8.RuneCountInString(newPass) < 8 {
		fieldErrs["password"] = "密码至少需要 8 个字符"
	}
	if len(fieldErrs) > 0 {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求参数校验失败", false)
		apiErr.FieldErrors = fieldErrs
		return nil, apiErr
	}

	ctx := r.Context()
	if ok, retry := s.database.CheckRateLimit(ctx, "password_reset:confirm:ip:"+clientIP(r), passwordResetConfirmIPRateLimit, passwordResetConfirmRateWindow); !ok {
		if retry < 1 {
			retry = 1
		}
		apiErr := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, "请求过于频繁，请稍后再试", true)
		apiErr.RetryAfterSeconds = &retry
		return nil, apiErr
	}

	var (
		expectedUserID string
		expiresStr     string
		status         string
		currentHash    string
		lookupHash     string
		err            error
	)
	invalidErr := invalidResetTokenError
	if useCodeFlow {
		invalidErr = invalidResetCodeError
		lookupHash = hashResetCode(email, code)
		err = s.database.QueryRow(ctx, `
			SELECT t.user_id, t.expires_at, u.status, u.password_hash
			FROM password_reset_tokens t
			JOIN users u ON u.id = t.user_id
			WHERE t.code_hash = ? AND t.code_hash <> '' AND LOWER(u.email) = ?
		`, lookupHash, email).Scan(&expectedUserID, &expiresStr, &status, &currentHash)
	} else {
		lookupHash = hashToken(token)
		err = s.database.QueryRow(ctx, `
			SELECT t.user_id, t.expires_at, u.status, u.password_hash
			FROM password_reset_tokens t
			JOIN users u ON u.id = t.user_id
			WHERE t.token_hash = ?
		`, lookupHash).Scan(&expectedUserID, &expiresStr, &status, &currentHash)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalidErr()
	}
	if err != nil {
		return nil, err
	}
	exp, ok := parseTime(expiresStr)
	if !ok || !s.utcNow().Before(exp) || status != "active" || strings.TrimSpace(currentHash) == "" {
		return nil, invalidErr()
	}

	newHash, err := HashPassword(newPass)
	if err != nil {
		return nil, err
	}

	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		var (
			userRole   string
			userStatus string
			userHash   string
		)
		if err := tx.QueryRow(ctx, s.forUpdate(`SELECT role, status, password_hash FROM users WHERE id = ?`), expectedUserID).
			Scan(&userRole, &userStatus, &userHash); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return invalidErr()
			}
			return err
		}
		if userStatus != "active" || strings.TrimSpace(userHash) == "" {
			return invalidErr()
		}
		var txExpiresStr string
		if useCodeFlow {
			err = tx.QueryRow(ctx, `
				DELETE FROM password_reset_tokens
				WHERE code_hash = ? AND user_id = ?
				RETURNING expires_at
			`, lookupHash, expectedUserID).Scan(&txExpiresStr)
		} else {
			err = tx.QueryRow(ctx, `
				DELETE FROM password_reset_tokens
				WHERE token_hash = ? AND user_id = ?
				RETURNING expires_at
			`, lookupHash, expectedUserID).Scan(&txExpiresStr)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return invalidErr()
		}
		if err != nil {
			return err
		}
		now := s.utcNow()
		txExp, ok := parseTime(txExpiresStr)
		if !ok || !now.Before(txExp) {
			return invalidErr()
		}
		nowStr := formatTime(now)
		res, err := tx.Exec(ctx, `
			UPDATE users
			SET password_hash = ?, updated_at = ?
			WHERE id = ? AND status = 'active' AND TRIM(password_hash) <> ''
		`, newHash, nowStr, expectedUserID)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return invalidErr()
		}
		if _, err := tx.Exec(ctx, `
			UPDATE sessions
			SET revoked_at = ?
			WHERE user_id = ? AND revoked_at IS NULL
		`, nowStr, expectedUserID); err != nil {
			return err
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{
			Level:      "info",
			Service:    "api",
			Action:     "auth.password_reset",
			ActorID:    expectedUserID,
			ActorRole:  userRole,
			TargetType: "user",
			TargetID:   expectedUserID,
			RequestID:  httpwrap.RequestID(ctx),
			TraceID:    httpwrap.TraceID(ctx),
			Details:    map[string]any{"sessions_revoked": true},
		})
	})
	if err == nil {
		s.InvalidateUserAuth(ctx, expectedUserID)
	}
	return nil, err
}
