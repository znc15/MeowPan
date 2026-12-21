package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// SessionCookieName is the HttpOnly cookie carrying the opaque session token.
const SessionCookieName = "meowpan_session"

const (
	defaultSessionIdleTTL     = 30 * time.Minute
	defaultSessionAbsoluteTTL = 12 * time.Hour
	defaultSessionRememberTTL = 7 * 24 * time.Hour
	loginRateLimit            = 10
	loginRateWindow           = 10 * time.Minute
)

// Service implements domain.AuthService and owns password, session, CSRF, and quota accounting.
type Service struct {
	database         *db.DB
	cfg              *config.Config
	cache            *cache.Cache
	sendCode         func(context.Context, db.RegistrationPolicy, string, string, string) error
	sendReset        func(context.Context, db.RegistrationPolicy, string, string, string) error
	now              func() time.Time
	captchaClient    *http.Client
	captchaEndpoints map[string]string
}

var _ domain.AuthService = (*Service)(nil)

// UseCache attaches an optional Two-Tier Cache for session principals, avatars,
// and Redis-accelerated login rate limiting. Passing nil disables caching.
func (s *Service) UseCache(c *cache.Cache) {
	if s == nil {
		return
	}
	s.cache = c
}

func (s *Service) getCache() *cache.Cache {
	if s == nil {
		return nil
	}
	if s.cache != nil {
		return s.cache
	}
	if s.database != nil {
		return s.database.Cache()
	}
	return nil
}

type cachedSession struct {
	Principal     domain.Principal `json:"principal"`
	ExpiresAt     time.Time        `json:"expires_at"`
	IdleExpiresAt time.Time        `json:"idle_expires_at"`
	LastDBTouch   time.Time        `json:"last_db_touch"`
	AuthVersion   string           `json:"auth_version"`
}

func sessionCacheKey(tokenHash string) string {
	return "sess:" + tokenHash
}

func (s *Service) currentUserAuthVersion(ctx context.Context, c *cache.Cache, userID string) string {
	if c == nil || userID == "" {
		return "0"
	}
	if v, ok := c.GetWithL1TTL(ctx, db.UserAuthVersionKey(userID), time.Hour); ok && len(v) > 0 {
		return string(v)
	}
	return "0"
}

// EvictSession removes a single cached session by its SHA-256 token hash.
func (s *Service) EvictSession(ctx context.Context, tokenHash string) {
	if tokenHash == "" {
		return
	}
	if c := s.getCache(); c != nil {
		c.Delete(ctx, sessionCacheKey(tokenHash))
	}
}

// InvalidateUserAuth bumps the per-user auth generation so all cached sessions
// for userID are immediately rejected across L1, Redis L2, and peer instances.
func (s *Service) InvalidateUserAuth(ctx context.Context, userID string) {
	db.InvalidateUserAuthWithCache(ctx, s.getCache(), userID)
}

// InvalidateAvatar evicts a user's cached avatar blob.
func (s *Service) InvalidateAvatar(ctx context.Context, userID string) {
	db.InvalidateAvatarWithCache(ctx, s.getCache(), userID)
}

// checkRateLimit accelerates fixed-window rate limiting via Redis when active,
// seamlessly falling back to the database bucket table otherwise.
func (s *Service) checkRateLimit(ctx context.Context, bucketKey string, limit int, window time.Duration) (bool, int) {
	if c := s.getCache(); c != nil {
		allowed, _, retryAfter, ok := c.AllowRate(ctx, "rl:"+bucketKey, limit, window)
		if ok {
			if allowed {
				return true, 0
			}
			sec := int(math.Ceil(retryAfter.Seconds()))
			if sec < 1 {
				sec = 1
			}
			return false, sec
		}
	}
	return s.database.CheckRateLimit(ctx, bucketKey, limit, window)
}

// NewService constructs an auth Service bound to the shared database and runtime config.
func NewService(database *db.DB, cfg *config.Config) *Service {
	if cfg == nil {
		cfg = &config.Config{}
	}
	return &Service{
		database:  database,
		cfg:       cfg,
		sendCode:  deliverRegistrationCode,
		sendReset: deliverPasswordReset,
	}
}

// IdentityDTO represents a linked external login identity for the current user.
type IdentityDTO struct {
	ID            string `json:"id"`
	ProviderKey   string `json:"provider_key"`
	Issuer        string `json:"issuer"`
	Subject       string `json:"subject"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	TenantID      string `json:"tenant_id"`
	DisplayName   string `json:"display_name"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func (s *Service) idleTTL() time.Duration {
	if s.cfg != nil && s.cfg.SessionIdleTTL > 0 {
		return s.cfg.SessionIdleTTL
	}
	return defaultSessionIdleTTL
}

func (s *Service) absoluteTTL(rememberMe bool) time.Duration {
	if rememberMe {
		if s.cfg != nil && s.cfg.SessionRememberTTL > 0 {
			return s.cfg.SessionRememberTTL
		}
		return defaultSessionRememberTTL
	}
	if s.cfg != nil && s.cfg.SessionAbsoluteTTL > 0 {
		return s.cfg.SessionAbsoluteTTL
	}
	return defaultSessionAbsoluteTTL
}

func (s *Service) forUpdate(query string) string {
	if s.database != nil && s.database.Dialect == db.DialectPostgres {
		return query + " FOR UPDATE"
	}
	return query
}

func sessionExpiredError() *domain.APIError {
	return domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "会话已过期，请重新登录", false)
}

func internalError() *domain.APIError {
	return domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "服务器内部错误", true)
}

func apiErrorFrom(err error) *domain.APIError {
	if err == nil {
		return nil
	}
	var apiErr *domain.APIError
	if errors.As(err, &apiErr) {
		return apiErr
	}
	return internalError()
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomTokenHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// MaskIP masks the client address for storage and session listings.
// IPv4 keeps the first three octets; IPv6 keeps the upper 64 bits.
func MaskIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ""
	}
	if idx := strings.IndexByte(ip, '%'); idx >= 0 {
		ip = ip[:idx]
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ""
	}
	if v4 := parsed.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.%d.*", v4[0], v4[1], v4[2])
	}
	v6 := parsed.To16()
	if v6 == nil {
		return ""
	}
	groups := make([]string, 4)
	for i := range 4 {
		groups[i] = fmt.Sprintf("%x", (uint16(v6[2*i])<<8)|uint16(v6[2*i+1]))
	}
	return strings.Join(groups, ":") + "::*"
}

func clientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return strings.Trim(addr, "[]")
}

func cookieToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c == nil {
		return ""
	}
	return strings.TrimSpace(c.Value)
}

func (s *Service) sessionCookieSameSite() http.SameSite {
	if s.cfg != nil && strings.EqualFold(strings.TrimSpace(s.cfg.CookieSameSite), "none") {
		return http.SameSiteNoneMode
	}
	return http.SameSiteLaxMode
}

func (s *Service) sessionCookieSecure() bool {
	if s.cfg != nil && strings.EqualFold(strings.TrimSpace(s.cfg.CookieSameSite), "none") {
		return true
	}
	return s.cfg != nil && s.cfg.CookieSecure
}

func (s *Service) setSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time, rememberMe bool) {
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.sessionCookieSecure(),
		SameSite: s.sessionCookieSameSite(),
		Expires:  expiresAt.UTC(),
		MaxAge:   maxAge,
	})
}

func (s *Service) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.sessionCookieSecure(),
		SameSite: s.sessionCookieSameSite(),
		Expires:  time.Unix(1, 0).UTC(),
		MaxAge:   -1,
	})
}

// CreateSessionForUser revokes any prior cookie session and issues a fresh rotated session.
func (s *Service) CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error) {
	return s.createSession(ctx, w, r, userID, rememberMe, "", "")
}

// A password login may finish hashing after an administrator resets the password.
// Recheck under the same user lock as session creation and revocation.
func (s *Service) createSession(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool, verifiedHash, totp string) (string, string, error) {
	if s == nil || s.database == nil {
		return "", "", errors.New("auth database not configured")
	}
	token, err := randomTokenHex(32)
	if err != nil {
		return "", "", fmt.Errorf("generate session token: %w", err)
	}
	csrfToken, err := randomTokenHex(32)
	if err != nil {
		return "", "", fmt.Errorf("generate csrf token: %w", err)
	}
	tokenHash := hashToken(token)
	priorHash := ""
	if prior := cookieToken(r); prior != "" {
		priorHash = hashToken(prior)
	}

	now := time.Now().UTC()
	nowStr := formatTime(now)
	rememberTTL := s.absoluteTTL(rememberMe)
	expiresAt := now.Add(rememberTTL)
	idleExpiresAt := now.Add(s.idleTTL())
	if idleExpiresAt.After(expiresAt) {
		idleExpiresAt = expiresAt
	}
	rememberInt := 0
	if rememberMe {
		rememberInt = 1
	}
	ipMasked := MaskIP(clientIP(r))
	device := ""
	if r != nil {
		device = strings.TrimSpace(r.UserAgent())
		if len(device) > 200 {
			device = device[:200]
		}
	}
	sessionID := "ses-" + uuid.NewString()
	var deviceToken, set string
	if ctx.Value(addAccountKey{}) == true {
		deviceToken, err = randomTokenHex(32)
		if err != nil {
			return "", "", err
		}
		set = hashToken(deviceToken)
	}

	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		var status, currentHash string
		var mfa bool
		if err := tx.QueryRow(ctx, s.forUpdate("SELECT status,password_hash,two_fa_enabled FROM users WHERE id=?"), userID).Scan(&status, &currentHash, &mfa); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("user not found")
			}
			return err
		}
		if verifiedHash != "" && currentHash != verifiedHash {
			return invalidCredentialsError()
		}
		if status != "active" {
			return invalidCredentialsError()
		}
		if verifiedHash != "" && mfa && !s.checkCode(ctx, tx, userID, totp) {
			return domain.NewAPIError(401, "MFA_REQUIRED", "请输入有效的六位动态码", false)
		}
		if set != "" {
			p := domain.PrincipalFromContext(ctx)
			if p == nil || p.UserID == userID {
				return domain.NewAPIError(409, domain.CodeInvalidArgument, "当前账号已登录", false)
			}
			var previous string
			if e := tx.QueryRow(ctx, "SELECT account_set FROM sessions WHERE id=?", p.SessionID).Scan(&previous); e != nil {
				return e
			}
			if previous != "" && previous != accountKey(r) {
				return denied()
			}
			if e := s.park(ctx, tx, r, previous, set); e != nil {
				return e
			}
			if previous != "" {
				if _, e := tx.Exec(ctx, `UPDATE sessions SET account_set=?,revoked_at=CASE WHEN user_id=? THEN ? ELSE revoked_at END
     WHERE account_set=? AND parked=1 AND revoked_at IS NULL`, set, userID, nowStr, previous); e != nil {
					return e
				}
			}
		} else if priorHash != "" {
			if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = ? WHERE token_hash = ? AND revoked_at IS NULL`, nowStr, priorHash); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
   INSERT INTO sessions (id, user_id, token_hash, csrf_token, device, ip_masked, remember_me, last_auth_at, last_seen_at, idle_expires_at, expires_at, created_at, account_set)
   VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
  `, sessionID, userID, tokenHash, csrfToken, device, ipMasked, rememberInt, nowStr, nowStr, formatTime(idleExpiresAt), formatTime(expiresAt), nowStr, set); err != nil {
			return err
		}
		if ipMasked != "" {
			if _, err := tx.Exec(ctx, `UPDATE users SET last_ip = ? WHERE id = ?`, ipMasked, userID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}
	if priorHash != "" {
		s.EvictSession(ctx, priorHash)
	}
	if deviceToken != "" {
		http.SetCookie(w, &http.Cookie{Name: accountCookie, Value: deviceToken, Path: "/", HttpOnly: true, Secure: s.sessionCookieSecure(), SameSite: s.sessionCookieSameSite(), MaxAge: int(max(s.absoluteTTL(true), s.absoluteTTL(false)) / time.Second)})
	}
	s.setSessionCookie(w, token, expiresAt, rememberMe)
	return sessionID, csrfToken, nil
}

// authenticate resolves the cookie session, validates idle/absolute TTL and user status,
// and rolls idle_expires_at on successful authenticated requests.
func (s *Service) authenticate(r *http.Request) (*domain.Principal, *domain.APIError) {
	if s == nil || s.database == nil {
		return nil, internalError()
	}
	if h := r.Header.Get("Authorization"); h != "" {
		return s.bearer(r, h)
	}
	token := cookieToken(r)
	if token == "" {
		return nil, sessionExpiredError()
	}
	tokenHash := hashToken(token)
	ctx := r.Context()
	now := time.Now().UTC()
	idleTTL := s.idleTTL()
	sessL1TTL := min(5*time.Second, idleTTL/4)
	touchInterval := min(60*time.Second, idleTTL/4)

	c := s.getCache()
	if c != nil && sessL1TTL > 0 {
		if raw, ok := c.GetWithL1TTL(ctx, sessionCacheKey(tokenHash), sessL1TTL); ok {
			var entry cachedSession
			if json.Unmarshal(raw, &entry) == nil && entry.Principal.UserID != "" {
				curVer := s.currentUserAuthVersion(ctx, c, entry.Principal.UserID)
				if entry.AuthVersion != curVer {
					c.Delete(ctx, sessionCacheKey(tokenHash))
				} else {
					if !now.Before(entry.IdleExpiresAt) || !now.Before(entry.ExpiresAt) {
						c.Delete(ctx, sessionCacheKey(tokenHash))
						return nil, sessionExpiredError()
					}
					if touchInterval <= 0 || now.Sub(entry.LastDBTouch) >= touchInterval {
						newIdle := now.Add(idleTTL)
						if newIdle.After(entry.ExpiresAt) {
							newIdle = entry.ExpiresAt
						}
						res, err := s.database.Exec(ctx, `
							UPDATE sessions SET last_seen_at = ?, idle_expires_at = ?
							WHERE id = ? AND token_hash = ? AND parked = 0 AND revoked_at IS NULL
						`, formatTime(now), formatTime(newIdle), entry.Principal.SessionID, tokenHash)
						if err != nil {
							return nil, internalError()
						}
						affected, err := res.RowsAffected()
						if err != nil {
							return nil, internalError()
						}
						if affected == 0 {
							c.Delete(ctx, sessionCacheKey(tokenHash))
							return nil, sessionExpiredError()
						}
						entry.IdleExpiresAt = newIdle
						entry.LastDBTouch = now
						if remTTL := min(newIdle.Sub(now), entry.ExpiresAt.Sub(now)); remTTL > 0 {
							if encoded, mErr := json.Marshal(entry); mErr == nil {
								c.Set(ctx, sessionCacheKey(tokenHash), encoded, min(sessL1TTL, remTTL), remTTL)
							}
						}
					}
					p := entry.Principal
					return &p, nil
				}
			}
		}
	}

	var (
		p          domain.Principal
		csrfToken  string
		lastAuthS  string
		idleExpS   string
		expiresS   string
		revokedS   sql.NullString
		userStatus string
	)
	err := s.database.QueryRow(ctx, `
		SELECT s.id, s.user_id, s.csrf_token, s.last_auth_at, s.idle_expires_at, s.expires_at, s.revoked_at,
		       u.email, u.name, u.role, u.group_id, u.status
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.parked=0
	`, tokenHash).Scan(
		&p.SessionID, &p.UserID, &csrfToken, &lastAuthS, &idleExpS, &expiresS, &revokedS,
		&p.Email, &p.Name, &p.Role, &p.GroupID, &userStatus,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sessionExpiredError()
	}
	if err != nil {
		return nil, internalError()
	}
	if revokedS.Valid && revokedS.String != "" {
		return nil, sessionExpiredError()
	}
	lastAuthAt, ok1 := parseTime(lastAuthS)
	idleExpiresAt, ok2 := parseTime(idleExpS)
	expiresAt, ok3 := parseTime(expiresS)
	if !ok1 || !ok2 || !ok3 {
		return nil, sessionExpiredError()
	}
	if !now.Before(idleExpiresAt) || !now.Before(expiresAt) {
		return nil, sessionExpiredError()
	}
	if userStatus != "active" {
		_, _ = s.database.Exec(ctx, `UPDATE sessions SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, formatTime(now), p.SessionID)
		s.EvictSession(ctx, tokenHash)
		s.InvalidateUserAuth(ctx, p.UserID)
		return nil, sessionExpiredError()
	}

	newIdleExpiresAt := now.Add(idleTTL)
	if newIdleExpiresAt.After(expiresAt) {
		newIdleExpiresAt = expiresAt
	}
	res, err := s.database.Exec(ctx, `
		UPDATE sessions SET last_seen_at = ?, idle_expires_at = ?
		WHERE id = ? AND token_hash=? AND parked=0 AND revoked_at IS NULL
	`, formatTime(now), formatTime(newIdleExpiresAt), p.SessionID, tokenHash)
	if err != nil {
		return nil, internalError()
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, internalError()
	}
	if affected == 0 {
		return nil, sessionExpiredError()
	}
	p.CSRFToken = csrfToken
	p.LastAuthAt = lastAuthAt

	if c != nil && sessL1TTL > 0 {
		remTTL := min(newIdleExpiresAt.Sub(now), expiresAt.Sub(now))
		if remTTL > 0 {
			entry := cachedSession{
				Principal:     p,
				ExpiresAt:     expiresAt,
				IdleExpiresAt: newIdleExpiresAt,
				LastDBTouch:   now,
				AuthVersion:   s.currentUserAuthVersion(ctx, c, p.UserID),
			}
			if encoded, mErr := json.Marshal(entry); mErr == nil {
				c.Set(ctx, sessionCacheKey(tokenHash), encoded, min(sessL1TTL, remTTL), remTTL)
			}
		}
	}
	return &p, nil
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func isValidEmail(email string) bool {
	if email == "" || len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	if strings.Count(email, "@") != 1 {
		return false
	}
	at := strings.IndexByte(email, '@')
	local := email[:at]
	domainPart := email[at+1:]
	if local == "" || domainPart == "" {
		return false
	}
	if !strings.Contains(domainPart, ".") || strings.HasPrefix(domainPart, ".") || strings.HasSuffix(domainPart, ".") || strings.Contains(domainPart, "..") {
		return false
	}
	return true
}

func avatarTextFor(name, email string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed != "" {
		fields := strings.Fields(trimmed)
		var b strings.Builder
		for _, f := range fields {
			for _, r := range f {
				b.WriteString(strings.ToUpper(string(r)))
				break
			}
			if b.Len() >= 2 || utf8.RuneCountInString(b.String()) >= 2 {
				break
			}
		}
		if s := b.String(); s != "" {
			return s
		}
	}
	if email != "" {
		r, _ := utf8.DecodeRuneInString(email)
		if r != utf8.RuneError {
			return strings.ToUpper(string(r))
		}
	}
	return "MP"
}

func (s *Service) recordAudit(r *http.Request, action, actorID, actorRole, targetType, targetID string, details map[string]any) {
	if s == nil || s.database == nil {
		return
	}
	ctx := context.Background()
	requestID := ""
	traceID := ""
	if r != nil {
		ctx = r.Context()
		requestID = httpwrap.RequestID(ctx)
		traceID = httpwrap.TraceID(ctx)
	}
	s.database.RecordAudit(ctx, domain.AuditEventDTO{
		Level:      "info",
		Service:    "api",
		Action:     action,
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: targetType,
		TargetID:   targetID,
		RequestID:  requestID,
		TraceID:    traceID,
		Details:    details,
	})
}

// GetUserByID loads a full User DTO.
func (s *Service) GetUserByID(ctx context.Context, userID string) (*domain.User, *domain.APIError) {
	if s == nil || s.database == nil {
		return nil, internalError()
	}
	var (
		u             domain.User
		groupName     sql.NullString
		twoFA         int
		limit         int64
		used          int64
		reserved      int64
		preferencesJS string
	)
	err := s.database.QueryRow(ctx, `
		SELECT u.id, u.email, u.name, u.bio, u.avatar_text, u.avatar_bg, u.avatar_url, u.group_id,
		       g.name, u.role, u.status, u.two_fa_enabled,
		       u.quota_limit_bytes, u.quota_used_bytes, u.quota_reserved_bytes,
		       u.preferences_json, u.last_ip, u.created_at, u.updated_at
		FROM users u
		LEFT JOIN groups g ON g.id = u.group_id
		WHERE u.id = ?
	`, userID).Scan(
		&u.ID, &u.Email, &u.Name, &u.Bio, &u.AvatarText, &u.AvatarBg, &u.AvatarURL, &u.GroupID,
		&groupName, &u.Role, &u.Status, &twoFA,
		&limit, &used, &reserved,
		&preferencesJS, &u.LastIP, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "用户不存在", false)
	}
	if err != nil {
		return nil, internalError()
	}
	u.GroupName = groupName.String
	u.TwoFAEnabled = twoFA != 0
	u.QuotaLimitBytes = domain.FormatBytesString(limit)
	u.QuotaUsedBytes = domain.FormatBytesString(used)
	u.QuotaReservedBytes = domain.FormatBytesString(reserved)
	u.Preferences = Preferences(preferencesJS)
	return &u, nil
}

func (s *Service) listIdentities(ctx context.Context, userID string) ([]IdentityDTO, *domain.APIError) {
	rows, err := s.database.Query(ctx, `
		SELECT id, provider_key, issuer, subject, email, email_verified, tenant_id, display_name, created_at, updated_at
		FROM user_identities
		WHERE user_id = ?
		ORDER BY created_at ASC, id ASC
	`, userID)
	if err != nil {
		return nil, internalError()
	}
	defer rows.Close()

	identities := make([]IdentityDTO, 0)
	for rows.Next() {
		var (
			dto           IdentityDTO
			emailVerified int
		)
		if err := rows.Scan(&dto.ID, &dto.ProviderKey, &dto.Issuer, &dto.Subject, &dto.Email, &emailVerified, &dto.TenantID, &dto.DisplayName, &dto.CreatedAt, &dto.UpdatedAt); err != nil {
			return nil, internalError()
		}
		dto.EmailVerified = emailVerified != 0
		identities = append(identities, dto)
	}
	if err := rows.Err(); err != nil {
		return nil, internalError()
	}
	return identities, nil
}

// Preferences filters legacy data on read; stored keys survive partial updates.
func Preferences(raw string) map[string]any {
	var prefs map[string]any
	if json.Unmarshal([]byte(raw), &prefs) != nil || prefs == nil {
		return map[string]any{}
	}
	for k, v := range prefs {
		if !validPreference(k, v) {
			delete(prefs, k)
		}
	}
	return prefs
}
