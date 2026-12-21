package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

var dummyPasswordHash = sync.OnceValue(func() string {
	h, _ := HashPassword("meowpan-invalid-credential-timing-equalizer")
	return h
})

func invalidCredentialsError() *domain.APIError {
	return domain.NewAPIError(http.StatusUnauthorized, domain.CodeInvalidArgument, "邮箱或密码错误", false)
}

func writeFieldErrors(w http.ResponseWriter, r *http.Request, fieldErrs map[string]string) {
	apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求参数校验失败", false)
	apiErr.FieldErrors = fieldErrs
	httpwrap.WriteError(w, r, apiErr)
}

func conflictEmailError() *domain.APIError {
	apiErr := domain.NewAPIError(http.StatusConflict, domain.CodeNameConflict, "该邮箱已被注册", false)
	apiErr.FieldErrors = map[string]string{"email": "该邮箱已被注册"}
	return apiErr
}

// RegisterRoutes mounts all auth endpoints on mux using Go 1.22 method patterns.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	secure := func(status int, fn func(*http.Request) (any, error)) http.Handler {
		return s.RequireAuth(s.RequireCSRF(httpwrap.Endpoint(status, fn)))
	}
	mux.Handle("GET /api/v1/auth/me/stats", secure(200, s.stats))
	mux.Handle("GET /api/v1/auth/tokens", secure(200, s.tokens))
	mux.Handle("POST /api/v1/auth/tokens", secure(201, s.tokens))
	mux.Handle("DELETE /api/v1/auth/tokens/{id}", secure(204, s.tokens))
	mux.Handle("DELETE /api/v1/auth/sessions", secure(204, s.revokeOthers))
	mux.Handle("POST /api/v1/auth/2fa/setup", secure(200, s.totp))
	mux.Handle("POST /api/v1/auth/2fa/verify", secure(200, s.totp))
	mux.Handle("POST /api/v1/auth/2fa/disable", secure(200, s.totp))
	if mux == nil {
		return
	}
	var allowedOrigins []string
	if s.cfg != nil {
		allowedOrigins = s.cfg.AllowedOrigins
	}
	requireOrigin := httpwrap.RequireOrigin(allowedOrigins)
	mux.Handle("GET /api/v1/auth/accounts", secure(200, s.accounts))
	mux.Handle("POST /api/v1/auth/accounts/login", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.addAccount))))
	mux.Handle("POST /api/v1/auth/accounts/{id}/switch", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.switchAccount))))
	mux.Handle("DELETE /api/v1/auth/accounts/{id}", secure(204, s.accounts))
	mux.Handle("POST /api/v1/auth/registration-code", requireOrigin(httpwrap.Endpoint(http.StatusOK, s.sendRegistrationCode)))
	mux.Handle("POST /api/v1/auth/registration-code/verify", requireOrigin(httpwrap.Endpoint(http.StatusOK, s.verifyRegistrationCode)))
	mux.Handle("POST /api/v1/auth/password-reset/request", requireOrigin(httpwrap.Endpoint(http.StatusNoContent, s.requestPasswordReset)))
	mux.Handle("POST /api/v1/auth/password-reset/confirm", requireOrigin(httpwrap.Endpoint(http.StatusNoContent, s.confirmPasswordReset)))
	policy := s.RequireAuth(s.RequireRole(domain.RoleAdmin)(s.RequireCSRF(httpwrap.Endpoint(200, s.registrationPolicy))))
	mux.Handle("GET /api/v1/admin/settings/registration-domains", policy)
	mux.Handle("PUT /api/v1/admin/settings/registration-domains", policy)
	mux.Handle("POST /api/v1/auth/register", requireOrigin(http.HandlerFunc(s.handleRegister)))
	mux.Handle("POST /api/v1/auth/login", requireOrigin(http.HandlerFunc(s.handleLogin)))
	mux.Handle("POST /api/v1/auth/logout", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.handleLogout))))
	mux.Handle("GET /api/v1/auth/me", s.RequireAuth(http.HandlerFunc(s.handleMeGet)))
	mux.Handle("POST /api/v1/auth/me/avatar", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.handleAvatarUpload))))
	mux.Handle("DELETE /api/v1/auth/me/avatar", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.handleAvatarDelete))))
	mux.Handle("GET /api/v1/avatars/{user_id}", http.HandlerFunc(s.handleAvatarServe))
	mux.Handle("POST /api/v1/auth/change-password", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.handleMePatch))))
	mux.Handle("PATCH /api/v1/auth/me", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.handleMePatch))))
	mux.Handle("GET /api/v1/auth/sessions", s.RequireAuth(http.HandlerFunc(s.handleSessionsList)))
	mux.Handle("DELETE /api/v1/auth/sessions/{id}", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.handleSessionDelete))))
	mux.Handle("DELETE /api/v1/auth/identities/{id}", s.RequireAuth(s.RequireCSRF(http.HandlerFunc(s.handleIdentityDelete))))
}

func (s *Service) handleRegister(w http.ResponseWriter, r *http.Request) {
	if s.cfg == nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "当前未开放注册", false))
		return
	}
	var req struct {
		Email            string             `json:"email"`
		Name             string             `json:"name"`
		Password         string             `json:"password"`
		VerificationCode string             `json:"verification_code"`
		Captcha          *CaptchaSubmission `json:"captcha"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	email := normalizeEmail(req.Email)
	name := strings.TrimSpace(req.Name)
	fieldErrs := map[string]string{}
	if !isValidEmail(email) {
		fieldErrs["email"] = "邮箱格式无效"
	}
	if name == "" {
		fieldErrs["name"] = "请输入名称"
	} else if utf8.RuneCountInString(name) > 120 {
		fieldErrs["name"] = "名称过长"
	}
	if utf8.RuneCountInString(req.Password) < 8 {
		fieldErrs["password"] = "密码至少需要 8 个字符"
	}
	if len(fieldErrs) > 0 {
		writeFieldErrors(w, r, fieldErrs)
		return
	}

	ctx := r.Context()
	var totalUsersPre int
	if err := s.database.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&totalUsersPre); err != nil {
		httpwrap.WriteError(w, r, internalError())
		return
	}
	if totalUsersPre > 0 {
		stPre, err := db.Settings(ctx, s.database, s.cfg)
		if err != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
		if !stPre.RegistrationEnabled {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "当前未开放注册", false))
			return
		}
		regPre, err := db.Registration(ctx, s.database)
		if err != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
		skipCaptcha := (stPre.RequireEmailVerification || regPre.Restricted()) && strings.TrimSpace(req.VerificationCode) != ""
		if !skipCaptcha {
			if apiErr := s.verifyCaptcha(ctx, r, "register", req.Captcha); apiErr != nil {
				httpwrap.WriteError(w, r, apiErr)
				return
			}
		}
	}

	if req.VerificationCode != "" {
		if ok, _ := s.database.CheckRateLimit(ctx, "registration:verify:"+email, 10, 10*time.Minute); !ok {
			httpwrap.WriteError(w, r, domain.NewAPIError(429, domain.CodeRateLimited, "验证次数过多，请稍后重试", true))
			return
		}
	}
	passwordHash, err := HashPassword(req.Password)
	if err != nil {
		httpwrap.WriteError(w, r, internalError())
		return
	}
	nowStr := formatTime(time.Now())
	userID := "usr-" + uuid.NewString()
	avatarText := avatarTextFor(name, email)
	ipMasked := MaskIP(clientIP(r))

	isFirstAdmin := false
	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		if s.database.Dialect == db.DialectPostgres {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(77656977)`); err != nil {
				return err
			}
		}
		var totalUsers int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&totalUsers); err != nil {
			return err
		}
		st, err := db.Settings(ctx, tx, s.cfg)
		if err != nil {
			return err
		}
		if totalUsers > 0 && !st.RegistrationEnabled {
			return domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "当前未开放注册", false)
		}
		if totalUsers > 0 {
			if e := s.verifyRegistration(ctx, tx, email, req.VerificationCode); e != nil {
				return e
			}
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(email) = ?`, email).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return conflictEmailError()
		}
		isFirstAdmin = totalUsers == 0
		role := domain.RoleUser
		groupID := st.DefaultGroupID
		quotaLimit := int64(50) * 1000 * 1000 * 1000
		if isFirstAdmin {
			role = domain.RoleAdmin
			groupID = "grp-admin"
			quotaLimit = int64(500) * 1000 * 1000 * 1000
		}
		var groupQuota int64
		if err := tx.QueryRow(ctx, `SELECT quota_limit_bytes FROM groups WHERE id = ?`, groupID).Scan(&groupQuota); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		} else {
			quotaLimit = groupQuota
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, two_fa_enabled, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, last_ip, created_at, updated_at)
			VALUES (?, ?, ?, '', ?, '#0B57D0', ?, ?, ?, 'active', 0, ?, 0, 0, '{}', ?, ?, ?)
		`, userID, email, name, avatarText, passwordHash, groupID, role, quotaLimit, ipMasked, nowStr, nowStr)
		return err
	})
	if err != nil {
		var apiErr *domain.APIError
		if errors.As(err, &apiErr) {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate") {
			httpwrap.WriteError(w, r, conflictEmailError())
			return
		}
		httpwrap.WriteError(w, r, internalError())
		return
	}

	user, apiErr := s.GetUserByID(ctx, userID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	_, csrfToken, err := s.CreateSessionForUser(ctx, w, r, userID, false)
	if err != nil {
		httpwrap.WriteError(w, r, internalError())
		return
	}
	s.recordAudit(r, "auth.register", userID, user.Role, "user", userID, map[string]any{
		"channel":        "password",
		"is_first_admin": isFirstAdmin,
	})
	httpwrap.WriteJSON(w, r, http.StatusCreated, map[string]any{
		"user":       user,
		"csrf_token": csrfToken,
	})
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email      string             `json:"email"`
		Password   string             `json:"password"`
		RememberMe bool               `json:"remember_me"`
		TOTP       string             `json:"totp_code"`
		Captcha    *CaptchaSubmission `json:"captcha"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	email := normalizeEmail(req.Email)
	fieldErrs := map[string]string{}
	if email == "" {
		fieldErrs["email"] = "请输入邮箱"
	}
	if req.Password == "" {
		fieldErrs["password"] = "请输入密码"
	}
	if len(fieldErrs) > 0 {
		writeFieldErrors(w, r, fieldErrs)
		return
	}

	ctx := r.Context()
	if apiErr := s.verifyCaptcha(ctx, r, "login", req.Captcha); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	bucketKey := "login:" + clientIP(r) + ":" + email
	allowed, retryAfter := s.checkRateLimit(ctx, bucketKey, loginRateLimit, loginRateWindow)
	if !allowed {
		apiErr := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, "登录尝试过于频繁，请稍后再试", true)
		if retryAfter < 1 {
			retryAfter = 1
		}
		apiErr.RetryAfterSeconds = &retryAfter
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	var (
		userID       string
		passwordHash string
		status       string
	)
	err := s.database.QueryRow(ctx, `SELECT id, password_hash, status FROM users WHERE LOWER(email) = ?`, email).
		Scan(&userID, &passwordHash, &status)
	if errors.Is(err, sql.ErrNoRows) {
		_ = VerifyPassword(dummyPasswordHash(), req.Password)
		httpwrap.WriteError(w, r, invalidCredentialsError())
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, internalError())
		return
	}
	if strings.TrimSpace(passwordHash) == "" {
		_ = VerifyPassword(dummyPasswordHash(), req.Password)
		httpwrap.WriteError(w, r, invalidCredentialsError())
		return
	}
	if !VerifyPassword(passwordHash, req.Password) {
		httpwrap.WriteError(w, r, invalidCredentialsError())
		return
	}
	if status != "active" {
		httpwrap.WriteError(w, r, invalidCredentialsError())
		return
	}

	sessionID, csrfToken, err := s.createSession(ctx, w, r, userID, req.RememberMe, passwordHash, req.TOTP)
	if err != nil {
		httpwrap.WriteError(w, r, apiErrorFrom(err))
		return
	}
	user, apiErr := s.GetUserByID(ctx, userID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r, "auth.login", userID, user.Role, "session", sessionID, map[string]any{"remember_me": req.RememberMe})
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"user":       user,
		"csrf_token": csrfToken,
	})
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, sessionExpiredError())
		return
	}
	nowStr := formatTime(time.Now())
	_, err := s.database.Exec(r.Context(), `UPDATE sessions SET revoked_at = ? WHERE id = ? AND user_id = ? AND revoked_at IS NULL`, nowStr, p.SessionID, p.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, internalError())
		return
	}
	if tok := cookieToken(r); tok != "" {
		s.EvictSession(r.Context(), hashToken(tok))
	}
	s.clearSessionCookie(w)
	s.recordAudit(r, "auth.logout", p.UserID, p.Role, "session", p.SessionID, nil)
	httpwrap.WriteNoContent(w, r)
}

func (s *Service) handleMeGet(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, sessionExpiredError())
		return
	}
	user, apiErr := s.GetUserByID(r.Context(), p.UserID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	identities, apiErr := s.listIdentities(r.Context(), p.UserID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"user":       user,
		"csrf_token": p.CSRFToken,
		"identities": identities,
	})
}

func (s *Service) handleMePatch(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, sessionExpiredError())
		return
	}
	var req struct {
		Name            *string        `json:"name"`
		Bio             *string        `json:"bio"`
		AvatarText      *string        `json:"avatar_text"`
		AvatarBg        *string        `json:"avatar_bg"`
		Preferences     map[string]any `json:"preferences"`
		CurrentPassword *string        `json:"current_password"`
		NewPassword     *string        `json:"new_password"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	ctx := r.Context()
	fieldErrs := map[string]string{}
	var (
		hasName     bool
		nameVal     string
		hasBio      bool
		bioVal      string
		hasAvatar   bool
		avatarVal   string
		hasPrefs    bool
		prefsJSON   string
		passwordReq bool
	)
	if r.Method == http.MethodPost {
		if req.NewPassword == nil {
			fieldErrs["new_password"] = "请输入新密码"
		}
		if req.Name != nil || req.Bio != nil || req.AvatarBg != nil || req.AvatarText != nil || req.Preferences != nil {
			fieldErrs["request"] = "请单独提交密码变更"
		}
	}
	if req.AvatarText != nil {
		*req.AvatarText = strings.TrimSpace(*req.AvatarText)
		if n := utf8.RuneCountInString(*req.AvatarText); n == 0 || n > 4 {
			fieldErrs["avatar_text"] = "请输入 1 到 4 个字符"
		}
	}
	if req.Name != nil {
		hasName = true
		nameVal = strings.TrimSpace(*req.Name)
		if nameVal == "" {
			fieldErrs["name"] = "请输入名称"
		} else if utf8.RuneCountInString(nameVal) > 120 {
			fieldErrs["name"] = "名称过长"
		}
	}
	if req.Bio != nil {
		hasBio = true
		bioVal = *req.Bio
		if utf8.RuneCountInString(bioVal) > 2000 {
			fieldErrs["bio"] = "个人简介过长"
		}
	}
	if req.AvatarBg != nil {
		hasAvatar = true
		avatarVal = strings.TrimSpace(*req.AvatarBg)
		if avatarVal == "" {
			fieldErrs["avatar_bg"] = "请选择头像背景色"
		} else if utf8.RuneCountInString(avatarVal) > 64 {
			fieldErrs["avatar_bg"] = "头像背景色格式无效"
		}
	}
	if req.Preferences != nil {
		hasPrefs = true
		for key, value := range req.Preferences {
			if !validPreference(key, value) {
				fieldErrs["preferences."+key] = "不支持的偏好设置或取值"
			}
		}
		raw, err := json.Marshal(req.Preferences)
		if err != nil {
			fieldErrs["preferences"] = "偏好设置格式无效"
		} else {
			prefsJSON = string(raw)
		}
	}
	if req.NewPassword != nil {
		passwordReq = true
		if utf8.RuneCountInString(*req.NewPassword) < 8 {
			fieldErrs["new_password"] = "新密码至少需要 8 个字符"
		}
		if req.CurrentPassword == nil || *req.CurrentPassword == "" {
			fieldErrs["current_password"] = "请输入当前密码"
		}
	}
	if len(fieldErrs) > 0 {
		writeFieldErrors(w, r, fieldErrs)
		return
	}

	passwordChanged := false
	newHash, currentHash := "", ""
	if passwordReq {
		err := s.database.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = ?`, p.UserID).Scan(&currentHash)
		if errors.Is(err, sql.ErrNoRows) {
			httpwrap.WriteError(w, r, sessionExpiredError())
			return
		}
		if err != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
		if strings.TrimSpace(currentHash) == "" || !VerifyPassword(currentHash, *req.CurrentPassword) {
			writeFieldErrors(w, r, map[string]string{"current_password": "当前密码不正确"})
			return
		}
		hashed, err := HashPassword(*req.NewPassword)
		if err != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
		newHash = hashed
		passwordChanged = true
	}

	setClauses := make([]string, 0, 5)
	args := make([]any, 0, 6)
	profileFields := make([]string, 0, 4)
	if hasName {
		setClauses = append(setClauses, "name = ?")
		args = append(args, nameVal)
		profileFields = append(profileFields, "name")
	}
	if hasBio {
		setClauses = append(setClauses, "bio = ?")
		args = append(args, bioVal)
		profileFields = append(profileFields, "bio")
	}
	if req.AvatarText != nil {
		setClauses = append(setClauses, "avatar_text = ?")
		args = append(args, *req.AvatarText)
		profileFields = append(profileFields, "avatar_text")
	}
	if hasAvatar {
		setClauses = append(setClauses, "avatar_bg = ?")
		args = append(args, avatarVal)
		profileFields = append(profileFields, "avatar_bg")
	}
	if hasPrefs {
		// Merge on the database row to avoid losing another browser's concurrent changes.
		expr := "preferences_json = json_patch(preferences_json, ?)"
		if s.database.Dialect == db.DialectPostgres {
			expr = "preferences_json = (preferences_json::jsonb || ?::jsonb)::text"
		}
		setClauses = append(setClauses, expr)
		args = append(args, prefsJSON)
		profileFields = append(profileFields, "preferences")
	}
	if passwordChanged {
		setClauses = append(setClauses, "password_hash = ?")
		args = append(args, newHash)
	}
	if len(setClauses) > 0 {
		nowStr := formatTime(time.Now())
		setClauses = append(setClauses, "updated_at = ?")
		args = append(args, nowStr, p.UserID)
		query := "UPDATE users SET " + strings.Join(setClauses, ", ") + " WHERE id = ?"
		if passwordChanged {
			query += " AND password_hash=?"
			args = append(args, currentHash)
		}
		err := s.database.WithTx(ctx, func(tx *db.Tx) error {
			res, err := tx.Exec(ctx, query, args...)
			if err != nil {
				return err
			}
			if rows, err := res.RowsAffected(); err == nil && rows == 0 {
				return sessionExpiredError()
			}
			if passwordChanged {
				if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND id <> ? AND revoked_at IS NULL`, nowStr, p.UserID, p.SessionID); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE sessions SET last_auth_at = ? WHERE user_id = ? AND id = ?`, nowStr, p.UserID, p.SessionID); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			httpwrap.WriteError(w, r, apiErrorFrom(err))
			return
		}
		if passwordChanged || hasName {
			s.InvalidateUserAuth(ctx, p.UserID)
		}
	}

	user, apiErr := s.GetUserByID(ctx, p.UserID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if len(profileFields) > 0 || !passwordChanged {
		s.recordAudit(r, "auth.profile_update", p.UserID, p.Role, "user", p.UserID, map[string]any{"fields": profileFields})
	}
	if passwordChanged {
		s.recordAudit(r, "auth.password_change", p.UserID, p.Role, "user", p.UserID, map[string]any{"sessions_revoked": true})
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, user)
}

func (s *Service) handleSessionsList(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, sessionExpiredError())
		return
	}
	sessions, apiErr := s.listActiveSessions(r.Context(), p.UserID, p.SessionID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	total := int64(len(sessions))
	httpwrap.WriteList(w, r, http.StatusOK, sessions, domain.PageMeta{
		NextCursor: nil,
		HasMore:    false,
		Total:      &total,
	})
}

func (s *Service) listActiveSessions(ctx context.Context, userID, currentSessionID string) ([]domain.SessionInfo, *domain.APIError) {
	rows, err := s.database.Query(ctx, `
		SELECT id, device, ip_masked, remember_me, last_seen_at, idle_expires_at, expires_at, created_at
		FROM sessions
		WHERE user_id = ? AND revoked_at IS NULL
		ORDER BY created_at DESC, id DESC
	`, userID)
	if err != nil {
		return nil, internalError()
	}
	defer rows.Close()

	now := time.Now().UTC()
	sessions := make([]domain.SessionInfo, 0)
	for rows.Next() {
		var (
			info         domain.SessionInfo
			rememberInt  int
			lastSeenS    string
			idleExpiresS string
			expiresS     string
		)
		if err := rows.Scan(&info.ID, &info.Device, &info.IPMasked, &rememberInt, &lastSeenS, &idleExpiresS, &expiresS, &info.CreatedAt); err != nil {
			return nil, internalError()
		}
		idleExpiresAt, ok1 := parseTime(idleExpiresS)
		expiresAt, ok2 := parseTime(expiresS)
		if !ok1 || !ok2 || !now.Before(idleExpiresAt) || !now.Before(expiresAt) {
			continue
		}
		info.Current = info.ID == currentSessionID
		info.RememberMe = rememberInt != 0
		info.LastSeenAt = lastSeenS
		info.IdleExpiresAt = idleExpiresS
		info.ExpiresAt = expiresS
		sessions = append(sessions, info)
	}
	if err := rows.Err(); err != nil {
		return nil, internalError()
	}
	return sessions, nil
}

func (s *Service) handleSessionDelete(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, sessionExpiredError())
		return
	}
	sessionID := r.PathValue("id")
	if sessionID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "会话不存在", false))
		return
	}
	var (
		ownerID   string
		tokenHash string
		revoked   sql.NullString
	)
	err := s.database.QueryRow(r.Context(), `SELECT user_id, token_hash, revoked_at FROM sessions WHERE id = ?`, sessionID).Scan(&ownerID, &tokenHash, &revoked)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && ownerID != p.UserID) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "会话不存在", false))
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, internalError())
		return
	}
	if !revoked.Valid || revoked.String == "" {
		nowStr := formatTime(time.Now())
		if _, err := s.database.Exec(r.Context(), `UPDATE sessions SET revoked_at = ? WHERE id = ? AND user_id = ? AND revoked_at IS NULL`, nowStr, sessionID, p.UserID); err != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
	}
	s.EvictSession(r.Context(), tokenHash)
	if sessionID == p.SessionID {
		s.clearSessionCookie(w)
	}
	s.recordAudit(r, "auth.session_revoke", p.UserID, p.Role, "session", sessionID, nil)
	httpwrap.WriteNoContent(w, r)
}

func (s *Service) handleIdentityDelete(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, sessionExpiredError())
		return
	}
	if !s.VerifyRecentAuth(p, 15*time.Minute) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "请重新验证身份后再解绑外部登录方式", false))
		return
	}
	identityID := r.PathValue("id")
	if identityID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "身份不存在", false))
		return
	}
	ctx := r.Context()
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var passwordHash string
		userQuery := s.forUpdate(`SELECT password_hash FROM users WHERE id = ?`)
		if err := tx.QueryRow(ctx, userQuery, p.UserID).Scan(&passwordHash); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "用户不存在", false)
			}
			return err
		}
		var ownerID string
		if err := tx.QueryRow(ctx, `SELECT user_id FROM user_identities WHERE id = ?`, identityID).Scan(&ownerID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "身份不存在", false)
			}
			return err
		}
		if ownerID != p.UserID {
			return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "身份不存在", false)
		}
		var otherCount int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_identities WHERE user_id = ? AND id <> ?`, p.UserID, identityID).Scan(&otherCount); err != nil {
			return err
		}
		if strings.TrimSpace(passwordHash) == "" && otherCount == 0 {
			return domain.NewAPIError(http.StatusConflict, domain.CodeInvalidArgument, "至少保留一种登录方式，无法解除最后一个身份", false)
		}
		_, err := tx.Exec(ctx, `DELETE FROM user_identities WHERE id = ? AND user_id = ?`, identityID, p.UserID)
		return err
	})
	if err != nil {
		httpwrap.WriteError(w, r, apiErrorFrom(err))
		return
	}
	s.recordAudit(r, "auth.identity_unlink", p.UserID, p.Role, "identity", identityID, nil)
	httpwrap.WriteNoContent(w, r)
}

func validPreference(key string, v any) bool {
	text, isString := v.(string)
	switch key {
	case "theme":
		return text == "dark" || text == "light" || text == "system"
	case "seed", "shape", "density", "locale":
		return isString && strings.TrimSpace(text) != "" && len(text) <= 64
	case "default_view":
		return text == "grid" || text == "list"
	case "default_sort":
		return text == "name" || text == "updatedAt" || text == "size"
	case "default_direction":
		return text == "asc" || text == "desc"
	case "page_size":
		return v == 25.0 || v == 50.0 || v == 100.0
	case "download_mode":
		return text == "auto" || text == "browser"
	case "upload_slots":
		return v == 1.0 || v == 2.0 || v == 3.0
	case "share_days":
		return v == 0.0 || v == 1.0 || v == 7.0 || v == 30.0
	case "rail_mode", "compact", "show_details", "minimize_uploads", "share_code", "share_preview", "share_download", "desktop_notifications":
		_, ok := v.(bool)
		return ok
	case "notifications":
		m, ok := v.(map[string]any)
		if !ok {
			return false
		}
		for _, value := range m {
			if _, ok := value.(bool); !ok {
				return false
			}
		}
		return true
	}
	return false
}
