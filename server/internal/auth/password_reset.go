package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

func (s *Service) resetBaseURL() (string, bool) {
	if s == nil || s.cfg == nil {
		return "", false
	}
	raw := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	return raw, true
}

// PasswordResetEnabled reports whether SMTP and BaseURL are configured for password reset links.
func (s *Service) PasswordResetEnabled(ctx context.Context) bool {
	if s == nil || s.database == nil {
		return false
	}
	if _, ok := s.resetBaseURL(); !ok {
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

func deliverPasswordReset(ctx context.Context, c db.RegistrationPolicy, password, email, resetURL string) error {
	return deliverMail(
		ctx, c, password, email,
		"MeowPan password reset",
		fmt.Sprintf("请打开以下链接重置 MeowPan 登录密码（15 分钟内有效，仅可使用一次）：\r\n%s\r\n如非本人操作，请忽略此邮件。", resetURL),
	)
}

func (s *Service) requestPasswordReset(r *http.Request) (any, error) {
	if s == nil || s.database == nil {
		return nil, internalError()
	}
	var req struct {
		Email string `json:"email"`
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
	baseURL, baseOK := s.resetBaseURL()
	if !smtpConfigured(c) || !baseOK {
		return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeProviderError, "邮件服务暂不可用", false)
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
	resetURL := baseURL + "/login#reset=" + token

	sender := s.sendReset
	if sender == nil {
		sender = deliverPasswordReset
	}
	if err = sender(ctx, c.RegistrationPolicy, smtpPassword, email, resetURL); err != nil {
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
			INSERT INTO password_reset_tokens (user_id, token_hash, expires_at, created_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET
				token_hash = excluded.token_hash,
				expires_at = excluded.expires_at,
				created_at = excluded.created_at
		`, userID, tokenHash, expiresStr, nowStr); err != nil {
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
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := httpwrap.DecodeJSON(r, &req); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(req.Token)
	fieldErrs := map[string]string{}
	if token == "" {
		fieldErrs["token"] = "重置链接无效或已过期"
	}
	if utf8.RuneCountInString(req.Password) < 8 {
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

	tokenHash := hashToken(token)
	var (
		expectedUserID string
		expiresStr     string
		status         string
		currentHash    string
	)
	err := s.database.QueryRow(ctx, `
		SELECT t.user_id, t.expires_at, u.status, u.password_hash
		FROM password_reset_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ?
	`, tokenHash).Scan(&expectedUserID, &expiresStr, &status, &currentHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalidResetTokenError()
	}
	if err != nil {
		return nil, err
	}
	exp, ok := parseTime(expiresStr)
	if !ok || !s.utcNow().Before(exp) || status != "active" || strings.TrimSpace(currentHash) == "" {
		return nil, invalidResetTokenError()
	}

	newHash, err := HashPassword(req.Password)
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
				return invalidResetTokenError()
			}
			return err
		}
		if userStatus != "active" || strings.TrimSpace(userHash) == "" {
			return invalidResetTokenError()
		}
		var txExpiresStr string
		err := tx.QueryRow(ctx, `
			DELETE FROM password_reset_tokens
			WHERE token_hash = ? AND user_id = ?
			RETURNING expires_at
		`, tokenHash, expectedUserID).Scan(&txExpiresStr)
		if errors.Is(err, sql.ErrNoRows) {
			return invalidResetTokenError()
		}
		if err != nil {
			return err
		}
		now := s.utcNow()
		txExp, ok := parseTime(txExpiresStr)
		if !ok || !now.Before(txExp) {
			return invalidResetTokenError()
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
			return invalidResetTokenError()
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
	return nil, err
}
