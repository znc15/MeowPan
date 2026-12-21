package oauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	oauthSIDCookieName      = "meowpan_oauth_sid"
	oauthStateTTL           = 10 * time.Minute
	callbackFlightRetention = 60 * time.Second
	callbackWorkTimeout     = 30 * time.Second
)

type oauthExchangeError struct {
	stage  string
	reason string
	err    error
}

func (e *oauthExchangeError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return e.stage + ":" + e.reason
}

func (e *oauthExchangeError) Unwrap() error { return e.err }

func classifyExchangeError(defaultStage string, err error) (string, string) {
	if err == nil {
		return defaultStage, "unknown"
	}
	var ex *oauthExchangeError
	if errors.As(err, &ex) {
		return ex.stage, ex.reason
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return defaultStage, "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return defaultStage, "canceled"
	}
	return defaultStage, "exchange_failed"
}

type callbackFlight struct {
	providerKey string
	purpose     string
	sessionID   string
	userID      string
	origin      string

	done chan struct{}

	// Populated before closing done.
	redirectTo  string
	loginUserID string
	loginRole   string
	apiErr      *domain.APIError

	loginAuditOnce sync.Once

	// Guarded by Service.callbacksMu.
	completed bool
	expiresAt time.Time
}

type callbackOutcome struct {
	redirectTo  string
	loginUserID string
	loginRole   string
	apiErr      *domain.APIError
}

// Service implements the OAuth2/OIDC provider registry and callback flows.
type Service struct {
	db          *db.DB
	cfg         *config.Config
	authSvc     domain.AuthService
	vault       *Vault
	httpClient  *http.Client
	jwks        *jwksCache
	callbacksMu sync.Mutex
	callbacks   map[string]*callbackFlight
}

// NewService constructs an OAuth service.
func NewService(database *db.DB, cfg *config.Config, authSvc domain.AuthService, vault *Vault, httpClient *http.Client) *Service {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Service{
		db:         database,
		cfg:        cfg,
		authSvc:    authSvc,
		vault:      vault,
		httpClient: httpClient,
		jwks:       newJWKSCache(),
		callbacks:  make(map[string]*callbackFlight),
	}
}

// RegisterRoutes registers provider listing, start, and callback endpoints.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/oauth/providers", s.handleProviders)
	var start http.Handler = http.HandlerFunc(s.handleStart)
	if s.cfg != nil {
		start = httpwrap.RequireOrigin(s.cfg.AllowedOrigins)(start)
	}
	mux.Handle("POST /api/v1/oauth/{provider}/start", start)
	var cb http.Handler = http.HandlerFunc(s.handleCallback)
	if s.authSvc != nil {
		cb = s.authSvc.OptionalAuth(cb)
	}
	mux.Handle("GET /oauth/{provider}/{purpose}/callback", cb)
}

type providerRow struct {
	Mapping             *db.LoginMapping
	BasicAuth           bool
	LoginSecret, Tenant string
	BaseURL             string
	RainbowType         string
	RainbowTypes        []string
	MIAOMCHeaders       *db.MIAOMCHeaders
	RequireEmail        *bool
	TrustEmail          bool
	ProviderKey         string
	DisplayName         string
	Purpose             string
	Protocol            string
	Issuer              string
	AuthURL             string
	TokenURL            string
	UserInfoURL         string
	JWKSURL             string
	RevokeURL           string
	ClientID            string
	SecretRef           string
	RedirectURI         string
	ScopesJSON          string
	PKCEEnabled         bool
	NonceEnabled        bool
	TenantWhitelistJSON string
	Enabled             bool
}

func (p *providerRow) scopes() []string {
	var out []string
	if err := json.Unmarshal([]byte(p.ScopesJSON), &out); err != nil {
		return nil
	}
	return out
}

func (p *providerRow) tenantWhitelist() []string {
	var out []string
	if err := json.Unmarshal([]byte(p.TenantWhitelistJSON), &out); err != nil {
		return nil
	}
	return out
}

func (s *Service) loadProvider(ctx context.Context, key string) (*providerRow, *domain.APIError) {
	var p providerRow
	var pkce, nonce, enabled int
	err := s.db.QueryRow(ctx, `
		SELECT provider_key, display_name, purpose, protocol, issuer, auth_url, token_url,
		       userinfo_url, jwks_url, revoke_url, client_id, secret_ref, redirect_uri,
		       scopes_json, pkce_enabled, nonce_enabled, tenant_whitelist_json, enabled
		FROM oauth_providers WHERE provider_key = ?
	`, key).Scan(
		&p.ProviderKey, &p.DisplayName, &p.Purpose, &p.Protocol, &p.Issuer, &p.AuthURL, &p.TokenURL,
		&p.UserInfoURL, &p.JWKSURL, &p.RevokeURL, &p.ClientID, &p.SecretRef, &p.RedirectURI,
		&p.ScopesJSON, &pkce, &nonce, &p.TenantWhitelistJSON, &enabled,
	)
	if err == sql.ErrNoRows {
		return nil, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "未找到该认证提供商", false)
	}
	if err != nil {
		return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取认证提供商失败", true)
	}
	p.PKCEEnabled = pkce != 0
	p.NonceEnabled = nonce != 0
	p.Enabled = enabled != 0
	if p.Purpose == "login" {
		c, e := db.Login(ctx, s.db, key)
		p.Mapping = c.Mapping
		p.BasicAuth = c.BasicAuth
		p.BaseURL = c.BaseURL
		p.RainbowTypes = db.NormalizeRainbowTypes(c.RainbowTypes, c.RainbowType)
		if len(p.RainbowTypes) > 0 {
			p.RainbowType = p.RainbowTypes[0]
		} else {
			p.RainbowType = c.RainbowType
		}
		p.MIAOMCHeaders = c.MIAOMCHeaders
		p.RequireEmail = c.RequireEmail
		p.TrustEmail = c.TrustEmail
		if c.ClientID != "" {
			p.ClientID = c.ClientID
		}
		if c.SecretEnc != "" {
			p.LoginSecret, e = s.cfg.OpenSecret(c.SecretEnc, "login:"+key)
		}
		if e != nil {
			return nil, domain.NewAPIError(500, domain.CodeInternalError, "读取登录配置失败", false)
		}
		if key == "entra" {
			if s.cfg != nil {
				p.Tenant = s.cfg.EntraLogin.TenantID
			}
			if c.TenantID != "" {
				p.Tenant = c.TenantID
				base := "https://login.microsoftonline.com/" + p.Tenant
				p.Issuer = base + "/v2.0"
				p.AuthURL = base + "/oauth2/v2.0/authorize"
				p.TokenURL = base + "/oauth2/v2.0/token"
				p.JWKSURL = base + "/discovery/v2.0/keys"
			}
		}
	}
	return &p, nil
}

func (s *Service) fallbackClientSecret(providerKey string) string {
	if s.cfg == nil {
		return ""
	}
	switch providerKey {
	case "google":
		return s.cfg.GoogleLogin.ClientSecret
	case "google_drive":
		return s.cfg.GoogleDrive.ClientSecret
	case "entra":
		return s.cfg.EntraLogin.ClientSecret
	case "github":
		return s.cfg.GitHubLogin.ClientSecret
	case "onedrive":
		return s.cfg.OneDriveDrive.ClientSecret
	case "dropbox":
		return s.cfg.DropboxDrive.ClientSecret
	case "box":
		return s.cfg.BoxDrive.ClientSecret
	case "yandex_disk":
		return s.cfg.YandexDrive.ClientSecret
	}
	return ""
}

func (s *Service) resolveClientSecret(prov *providerRow) string {
	if prov.LoginSecret != "" {
		return prov.LoginSecret
	}
	if strings.HasPrefix(prov.SecretRef, "env:") {
		name := strings.TrimPrefix(prov.SecretRef, "env:")
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return s.fallbackClientSecret(prov.ProviderKey)
}

func (s *Service) handleProviders(w http.ResponseWriter, r *http.Request) {
	out, err := db.PublicProviders(r.Context(), s.db, s.cfg, "")
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, out)
}

type startRequest struct {
	Purpose  string `json:"purpose"`
	ReturnTo string `json:"return_to"`
	Channel  string `json:"channel"`
}

func validPurposeForProvider(prov *providerRow, purpose string) bool {
	switch purpose {
	case "login", "bind", "add":
		return prov.Purpose == "login"
	case "drive":
		return prov.Purpose == "drive"
	default:
		return false
	}
}

func validateReturnTo(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/", true
	}
	if len(raw) > 2048 {
		return "", false
	}
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "", false
	}
	if strings.ContainsAny(raw, "\\\r\n\t\x00") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "", false
	}
	if u.Path == "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "", false
	}
	if strings.Contains(u.EscapedPath(), "%5c") || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f%2f") {
		return "", false
	}
	return raw, true
}

func decodeOptionalJSON(r *http.Request, dst any) *domain.APIError {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "读取请求体失败", false)
	}
	_ = r.Body.Close()
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体格式无效: "+err.Error(), false)
	}
	return nil
}

func (s *Service) handleStart(w http.ResponseWriter, r *http.Request) {
	// Read body first so we can decide whether auth/CSRF middleware applies.
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "读取请求体失败", false))
		return
	}
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(raw))

	var req startRequest
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体格式无效: "+err.Error(), false))
			return
		}
	}

	providerKey := r.PathValue("provider")
	prov, apiErr := s.loadProvider(r.Context(), providerKey)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	purpose := strings.TrimSpace(req.Purpose)
	if purpose == "" {
		purpose = prov.Purpose
	}
	if !validPurposeForProvider(prov, purpose) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该提供商不支持请求的授权用途", false))
		return
	}

	if purpose == "bind" || purpose == "drive" || purpose == "add" {
		if s.authSvc == nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "需要登录", false))
			return
		}
		inner := http.HandlerFunc(func(w2 http.ResponseWriter, r2 *http.Request) {
			s.doStart(w2, r2, prov, purpose, req)
		})
		s.authSvc.RequireAuth(s.authSvc.RequireCSRF(inner)).ServeHTTP(w, r)
		return
	}
	s.doStart(w, r, prov, purpose, req)
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

type sealedValue struct {
	Ciphertext string `json:"ciphertext"`
	Nonce      string `json:"nonce"`
	WrappedDEK string `json:"wrapped_dek"`
	KeyVersion string `json:"key_version"`
}

func (s *Service) sealStateValue(plaintext, aad string) (string, error) {
	if s.vault == nil {
		return "", errors.New("vault not configured")
	}
	ct, nonce, wrapped, kv, err := s.vault.Encrypt([]byte(plaintext), aad)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(sealedValue{Ciphertext: ct, Nonce: nonce, WrappedDEK: wrapped, KeyVersion: kv})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (s *Service) openStateValue(enc, aad string) (string, error) {
	if s.vault == nil {
		return "", errors.New("vault not configured")
	}
	var sv sealedValue
	if err := json.Unmarshal([]byte(enc), &sv); err != nil {
		return "", err
	}
	pt, err := s.vault.Decrypt(sv.Ciphertext, sv.Nonce, sv.WrappedDEK, sv.KeyVersion, aad)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

func (s *Service) doStart(w http.ResponseWriter, r *http.Request, prov *providerRow, purpose string, req startRequest) {
	uid := ""
	if p := domain.PrincipalFromContext(r.Context()); p != nil {
		uid = p.UserID
		if (purpose == "bind" || purpose == "add") && (p.TokenScope != "" || purpose == "bind" && !s.authSvc.VerifyRecentAuth(p, 15*time.Minute)) {
			httpwrap.WriteError(w, r, domain.NewAPIError(403, domain.CodePermissionDenied, "请重新登录后继续", false))
			return
		}
		if purpose == "drive" && p.Role != domain.RoleAdmin {
			httpwrap.WriteError(w, r, domain.NewAPIError(403, domain.CodePermissionDenied, "仅限管理员使用存储授权", false))
			return
		}
	}
	available, checkErr := db.ProviderAvailable(r.Context(), s.db, s.cfg, prov.ProviderKey, uid)
	if checkErr != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	if !available {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该认证提供商未启用", false))
		return
	}
	if prov.AuthURL == "" || prov.ClientID == "" || prov.RedirectURI == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该认证提供商配置不完整", false))
		return
	}
	if s.vault == nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "凭据保险库未配置", true))
		return
	}
	returnTo, ok := validateReturnTo(req.ReturnTo)
	if !ok {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "返回路径无效", false)
		apiErr.FieldErrors = map[string]string{"return_to": "必须是站内相对路径"}
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	if purpose != "drive" && s.cfg != nil && s.cfg.WebMode == "api-only" {
		if origin := s.frontendOrigin(r.Header.Get("Origin")); origin != "" {
			returnTo = origin + returnTo
		}
	}
	var sessionID, userID string
	if purpose == "login" {
		if c, err := r.Cookie(oauthSIDCookieName); err == nil && len(c.Value) >= 16 {
			sessionID = c.Value
		} else {
			sid, err := randomToken(32)
			if err != nil {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "生成会话标识失败", true))
				return
			}
			sessionID = sid
			sameSite := http.SameSiteLaxMode
			if s.cfg != nil && strings.EqualFold(s.cfg.CookieSameSite, "none") {
				sameSite = http.SameSiteNoneMode
			}
			http.SetCookie(w, &http.Cookie{
				Name:     oauthSIDCookieName,
				Value:    sid,
				Path:     "/",
				HttpOnly: true,
				SameSite: sameSite,
				Secure:   sameSite == http.SameSiteNoneMode || s.cfg != nil && s.cfg.CookieSecure,
				MaxAge:   int(oauthStateTTL / time.Second),
			})
		}
	} else {
		principal := domain.PrincipalFromContext(r.Context())
		if principal == nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "需要登录后继续", false))
			return
		}
		sessionID = principal.SessionID
		userID = principal.UserID
		if sessionID == "" || userID == "" {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "会话无效，请重新登录", false))
			return
		}
	}

	if prov.Protocol == "miaomc" {
		s.startMIAOMC(w, r, prov, purpose, sessionID, userID, returnTo)
		return
	}
	if prov.Protocol == "rainbow" {
		s.startRainbow(w, r, prov, purpose, sessionID, userID, returnTo, req.Channel)
		return
	}

	state, err := randomToken(32)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "生成授权状态失败", true))
		return
	}
	stateHash := sha256Hex(state)
	verifier, err := randomToken(32) // 43 chars, within RFC 7636 43..128 range
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "生成 PKCE 校验值失败", true))
		return
	}
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	sealed, err := s.sealStateValue(verifier, "oauth_state|"+stateHash)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "加密 PKCE 校验值失败", true))
		return
	}
	nonce := ""
	if prov.NonceEnabled && prov.Protocol == "oidc" {
		nonce, err = randomToken(32)
		if err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "生成 OIDC nonce 失败", true))
			return
		}
	}

	now := time.Now().UTC()
	expiresAt := now.Add(oauthStateTTL)
	_, err = s.db.Exec(r.Context(), `
		INSERT INTO oauth_states (state_hash, session_id, user_id, provider_key, purpose, redirect_uri, return_to, code_verifier_enc, nonce, expires_at, consumed_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?)
	`, stateHash, sessionID, userID, prov.ProviderKey, purpose, prov.RedirectURI, returnTo, sealed, nonce, expiresAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "保存授权状态失败", true))
		return
	}

	authURL, err := url.Parse(prov.AuthURL)
	if err != nil || authURL.Scheme == "" || authURL.Host == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "认证地址配置无效", true))
		return
	}
	scopes := prov.scopes()
	if prov.ProviderKey == "google_drive" && !containsString(scopes, "https://www.googleapis.com/auth/drive.file") {
		scopes = append(scopes, "https://www.googleapis.com/auth/drive.file")
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", prov.ClientID)
	q.Set("redirect_uri", prov.RedirectURI)
	q.Set("scope", strings.Join(scopes, " "))
	q.Set("state", state)
	if prov.PKCEEnabled {
		q.Set("code_challenge", challenge)
		q.Set("code_challenge_method", "S256")
	}
	if nonce != "" {
		q.Set("nonce", nonce)
	}
	if purpose == "add" && prov.Protocol == "oidc" {
		q.Set("prompt", "select_account")
	}
	if prov.ProviderKey == "google_drive" {
		q.Set("access_type", "offline")
		q.Set("prompt", "consent")
	}
	if prov.ProviderKey == "dropbox" {
		q.Set("token_access_type", "offline")
	}
	authURL.RawQuery = q.Encode()

	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		AuthorizeURL   string `json:"authorize_url"`
		StateExpiresAt string `json:"state_expires_at"`
	}{
		AuthorizeURL:   authURL.String(),
		StateExpiresAt: expiresAt.Format(time.RFC3339Nano),
	})
}

func (s *Service) cleanupCallbacksLocked(now time.Time) {
	for k, f := range s.callbacks {
		if now.After(f.expiresAt) {
			delete(s.callbacks, k)
		}
	}
}

func (s *Service) lookupCallbackFlight(stateHash string) *callbackFlight {
	now := time.Now()
	s.callbacksMu.Lock()
	defer s.callbacksMu.Unlock()
	if s.callbacks == nil {
		return nil
	}
	s.cleanupCallbacksLocked(now)
	return s.callbacks[stateHash]
}

func (s *Service) acquireOrJoinCallbackFlight(stateHash string, candidate *callbackFlight) (*callbackFlight, bool) {
	now := time.Now()
	s.callbacksMu.Lock()
	defer s.callbacksMu.Unlock()
	if s.callbacks == nil {
		s.callbacks = make(map[string]*callbackFlight)
	}
	s.cleanupCallbacksLocked(now)
	if existing, ok := s.callbacks[stateHash]; ok {
		return existing, false
	}
	candidate.expiresAt = now.Add(callbackWorkTimeout + callbackFlightRetention)
	s.callbacks[stateHash] = candidate
	return candidate, true
}

func (s *Service) finishCallbackFlight(stateHash string, f *callbackFlight, retain bool) {
	now := time.Now()
	s.callbacksMu.Lock()
	defer s.callbacksMu.Unlock()
	f.completed = true
	if retain {
		f.expiresAt = now.Add(callbackFlightRetention)
	} else if s.callbacks[stateHash] == f {
		delete(s.callbacks, stateHash)
	}
	s.cleanupCallbacksLocked(now)
}

func (s *Service) consumeCallbackFlight(stateHash string, f *callbackFlight) {
	s.callbacksMu.Lock()
	defer s.callbacksMu.Unlock()
	if s.callbacks[stateHash] == f {
		delete(s.callbacks, stateHash)
	}
}

func (s *Service) callbackSessionMatches(r *http.Request, f *callbackFlight, providerKey, routePurpose string) bool {
	if f == nil || f.providerKey != providerKey {
		return false
	}
	if f.purpose != routePurpose && !(routePurpose == "login" && (f.purpose == "bind" || f.purpose == "add")) {
		return false
	}
	if f.purpose == "login" {
		c, err := r.Cookie(oauthSIDCookieName)
		if err != nil || c.Value == "" || len(c.Value) != len(f.sessionID) {
			return false
		}
		return subtle.ConstantTimeCompare([]byte(c.Value), []byte(f.sessionID)) == 1
	}
	principal := domain.PrincipalFromContext(r.Context())
	if principal == nil || principal.UserID == "" || principal.UserID != f.userID ||
		principal.SessionID == "" || len(principal.SessionID) != len(f.sessionID) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(principal.SessionID), []byte(f.sessionID)) == 1
}

func (s *Service) deliverCallbackFlight(w http.ResponseWriter, r *http.Request, f *callbackFlight) bool {
	if r.Context().Err() != nil {
		return false
	}
	if f.origin != "" {
		r = r.WithContext(context.WithValue(r.Context(), frontendOriginKey{}, f.origin))
	}
	if f.redirectTo != "" && f.loginUserID != "" {
		if s.authSvc == nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "认证服务不可用", true))
			return r.Context().Err() == nil
		}
		ctx := r.Context()
		if f.purpose == "add" {
			ctx = auth.WithAccountAddition(ctx)
			r = r.WithContext(ctx)
		}
		if _, _, err := s.authSvc.CreateSessionForUser(ctx, w, r, f.loginUserID, false); err != nil {
			redirectOAuthError(w, r, f.redirectTo, "session_failed")
			return r.Context().Err() == nil
		}
		f.loginAuditOnce.Do(func() {
			s.audit(context.WithoutCancel(ctx), "oauth.login", f.loginUserID, f.loginRole, "user", f.loginUserID, "", map[string]any{
				"provider_key": f.providerKey,
			})
		})
		redirectSuccess(w, r, f.redirectTo)
		return r.Context().Err() == nil
	}
	if f.redirectTo != "" {
		redirectSuccess(w, r, f.redirectTo)
		return r.Context().Err() == nil
	}
	if f.apiErr != nil {
		httpwrap.WriteError(w, r, f.apiErr)
		return r.Context().Err() == nil
	}
	httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "授权处理失败", true))
	return r.Context().Err() == nil
}

func (s *Service) replayCallbackFlight(w http.ResponseWriter, r *http.Request, stateHash string, f *callbackFlight) {
	select {
	case <-f.done:
	case <-r.Context().Done():
		return
	}
	if s.deliverCallbackFlight(w, r, f) {
		s.consumeCallbackFlight(stateHash, f)
	}
}

func (s *Service) handleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	providerKey := r.PathValue("provider")
	routePurpose := r.PathValue("purpose")
	purpose := routePurpose
	if p := domain.PrincipalFromContext(r.Context()); purpose == "drive" && (p == nil || p.Role != domain.RoleAdmin) {
		httpwrap.WriteError(w, r, domain.NewAPIError(403, domain.CodePermissionDenied, "仅限管理员使用存储授权", false))
		return
	}
	if providerKey == "google" && purpose == "drive" {
		// Compatibility with the default redirect URI /oauth/google/drive/callback.
		providerKey = "google_drive"
	}
	if purpose != "login" && purpose != "bind" && purpose != "drive" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "无效的授权回调用途", false))
		return
	}

	prov, apiErr := s.loadProvider(r.Context(), providerKey)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	q := r.URL.Query()
	var stateParam string
	switch prov.Protocol {
	case "miaomc":
		stateParam = strings.TrimSpace(q.Get("passport-ticket"))
		if stateParam == "" {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少授权票据参数", false))
			return
		}
	case "rainbow":
		c, cookieErr := r.Cookie(rainbowStateCookieName)
		s.clearRainbowStateCookie(w)
		if cookieErr != nil || strings.TrimSpace(c.Value) == "" {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少授权状态参数", false))
			return
		}
		stateParam = c.Value
	default:
		stateParam = q.Get("state")
		if stateParam == "" {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少授权状态参数", false))
			return
		}
	}
	stateHash := sha256Hex(stateParam)

	var (
		sessionID, stateUserID, stateProvider, statePurpose, stateRedirect, returnTo string
		verifierEnc, nonce, expiresStr                                               string
		consumedNull                                                                 sql.NullString
	)
	err := s.db.QueryRow(r.Context(), `
		SELECT session_id, user_id, provider_key, purpose, redirect_uri, return_to,
		       code_verifier_enc, nonce, expires_at, consumed_at
		FROM oauth_states WHERE state_hash = ?
	`, stateHash).Scan(&sessionID, &stateUserID, &stateProvider, &statePurpose, &stateRedirect, &returnTo, &verifierEnc, &nonce, &expiresStr, &consumedNull)
	if err == sql.ErrNoRows {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "授权状态无效或已过期", false))
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取授权状态失败", true))
		return
	}
	if consumedNull.Valid && consumedNull.String != "" {
		if flight := s.lookupCallbackFlight(stateHash); s.callbackSessionMatches(r, flight, providerKey, routePurpose) {
			s.replayCallbackFlight(w, r, stateHash, flight)
			return
		}
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "授权状态已被使用，请重新发起授权", false))
		return
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, expiresStr)
	if err != nil || time.Now().UTC().After(expiresAt) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "授权状态已过期，请重新发起授权", false))
		return
	}

	if stateProvider != providerKey || (statePurpose != purpose && !(purpose == "login" && (statePurpose == "bind" || statePurpose == "add"))) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "授权状态与请求不匹配", false))
		return
	}
	// Account addition and binding share the registered login callback.
	purpose = statePurpose
	available, checkErr := db.ProviderAvailable(r.Context(), s.db, s.cfg, prov.ProviderKey, stateUserID)
	if checkErr != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	if !available {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该认证提供商未启用", false))
		return
	}
	if stateRedirect != prov.RedirectURI {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "回调地址不匹配", false))
		return
	}
	if prov.RedirectURI != "" {
		if u, err := url.Parse(prov.RedirectURI); err == nil && u.Path != "" && u.Path != r.URL.Path {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "回调路径不匹配", false))
			return
		}
	}

	var principal *domain.Principal
	if purpose == "login" {
		c, err := r.Cookie(oauthSIDCookieName)
		if err != nil || c.Value == "" || (len(c.Value) != len(sessionID) || subtle.ConstantTimeCompare([]byte(c.Value), []byte(sessionID)) != 1) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "浏览器会话与授权状态不匹配", false))
			return
		}
	} else {
		principal = domain.PrincipalFromContext(r.Context())
		if principal == nil || principal.UserID == "" || principal.UserID != stateUserID ||
			principal.SessionID == "" || (len(principal.SessionID) != len(sessionID) || subtle.ConstantTimeCompare([]byte(principal.SessionID), []byte(sessionID)) != 1) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "登录会话与授权状态不匹配", false))
			return
		}
	}

	var origin string
	if target, e := url.Parse(returnTo); e == nil && target.IsAbs() && target.User == nil {
		if o := s.frontendOrigin(target.Scheme + "://" + target.Host); o != "" {
			origin = o
			r = r.WithContext(context.WithValue(r.Context(), frontendOriginKey{}, origin))
			returnTo = strings.TrimPrefix(returnTo, origin)
		}
	}
	safeReturn, ok := validateReturnTo(returnTo)
	if !ok {
		safeReturn = "/"
	}

	// Register the flight before atomically consuming oauth_states so concurrent
	// same-session callbacks never observe consumed_at != NULL without an active flight.
	flight, leader := s.acquireOrJoinCallbackFlight(stateHash, &callbackFlight{
		providerKey: providerKey,
		purpose:     purpose,
		sessionID:   sessionID,
		userID:      stateUserID,
		origin:      origin,
		done:        make(chan struct{}),
	})
	if !leader {
		if s.callbackSessionMatches(r, flight, providerKey, routePurpose) {
			s.replayCallbackFlight(w, r, stateHash, flight)
			return
		}
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "授权状态已被使用，请重新发起授权", false))
		return
	}

	delivered := false
	retainOnCancel := true
	defer func() {
		s.finishCallbackFlight(stateHash, flight, retainOnCancel && !delivered)
		close(flight.done)
	}()

	// Atomically consume the state exactly once.
	res, err := s.db.Exec(r.Context(), `
		UPDATE oauth_states SET consumed_at = ? WHERE state_hash = ? AND consumed_at IS NULL
	`, time.Now().UTC().Format(time.RFC3339Nano), stateHash)
	if err != nil {
		retainOnCancel = false
		flight.apiErr = domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "消费授权状态失败", true)
		delivered = s.deliverCallbackFlight(w, r, flight)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		retainOnCancel = false
		flight.apiErr = domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "授权状态已被使用，请重新发起授权", false)
		delivered = s.deliverCallbackFlight(w, r, flight)
		return
	}

	// Detach upstream redemption and DB completion from request cancellation so a
	// premature browser disconnect or duplicate navigation never aborts mid-flight.
	workCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), callbackWorkTimeout)
	defer cancel()

	outcome := s.executeCallbackWork(workCtx, prov, providerKey, purpose, stateParam, stateHash, verifierEnc, nonce, safeReturn, q, principal)
	flight.redirectTo = outcome.redirectTo
	flight.loginUserID = outcome.loginUserID
	flight.loginRole = outcome.loginRole
	flight.apiErr = outcome.apiErr

	delivered = s.deliverCallbackFlight(w, r, flight)
}

func (s *Service) executeCallbackWork(
	workCtx context.Context,
	prov *providerRow,
	providerKey, purpose, stateParam, stateHash, verifierEnc, nonce, safeReturn string,
	q url.Values,
	principal *domain.Principal,
) callbackOutcome {
	if prov.Protocol == "miaomc" {
		ident, err := s.completeMIAOMCCallback(workCtx, prov, stateParam)
		if err != nil {
			stage, reason := classifyExchangeError("token_exchange", err)
			s.audit(workCtx, "oauth.token_exchange_failed", "", "", "", "", "warn", map[string]any{
				"provider_key": providerKey, "purpose": purpose, "stage": stage, "reason": reason,
			})
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "token_exchange_failed")}
		}
		switch purpose {
		case "add", "login":
			return s.resolveLoginWithIdentity(workCtx, prov, ident, safeReturn)
		case "bind":
			return s.resolveBindWithIdentity(workCtx, prov, ident, safeReturn, principal)
		}
		return callbackOutcome{redirectTo: safeReturn}
	}

	if prov.Protocol == "rainbow" {
		code := strings.TrimSpace(q.Get("code"))
		if code == "" {
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "invalid_request")}
		}
		expectedChannel := strings.ToLower(strings.TrimSpace(nonce))
		queryType := strings.ToLower(strings.TrimSpace(q.Get("type")))
		if queryType != "" && expectedChannel != "" && queryType != expectedChannel {
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "invalid_request")}
		}
		allowed := prov.rainbowTypes()
		loginType := firstNonEmptyStr(expectedChannel, queryType, allowed[0])
		if !slices.Contains(allowed, loginType) {
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "invalid_request")}
		}
		ident, err := s.completeRainbowCallback(workCtx, prov, loginType, code)
		if err != nil {
			stage, reason := classifyExchangeError("rainbow_callback", err)
			s.audit(workCtx, "oauth.token_exchange_failed", "", "", "", "", "warn", map[string]any{
				"provider_key": providerKey, "purpose": purpose, "stage": stage, "reason": reason,
			})
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "token_exchange_failed")}
		}
		switch purpose {
		case "add", "login":
			return s.resolveLoginWithIdentity(workCtx, prov, ident, safeReturn)
		case "bind":
			return s.resolveBindWithIdentity(workCtx, prov, ident, safeReturn, principal)
		}
		return callbackOutcome{redirectTo: safeReturn}
	}

	if providerErr := q.Get("error"); providerErr != "" {
		errCode := "access_denied"
		if providerErr != "access_denied" {
			errCode = "provider_error"
		}
		s.audit(workCtx, "oauth.callback_denied", "", "", "", "", "", map[string]any{
			"provider_key": providerKey, "purpose": purpose, "error": errCode,
		})
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, errCode)}
	}
	code := q.Get("code")
	if code == "" {
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "invalid_request")}
	}
	verifier, err := s.openStateValue(verifierEnc, "oauth_state|"+stateHash)
	if err != nil {
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "无法解密授权校验值", true)}
	}

	secret := s.resolveClientSecret(prov)
	tok, err := s.exchangeCode(workCtx, prov, code, verifier, secret)
	if err != nil {
		stage, reason := classifyExchangeError("token_exchange", err)
		s.audit(workCtx, "oauth.token_exchange_failed", "", "", "", "", "", map[string]any{
			"provider_key": providerKey, "purpose": purpose, "stage": stage, "reason": reason,
		})
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "token_exchange_failed")}
	}

	switch purpose {
	case "add", "login":
		return s.resolveLogin(workCtx, prov, tok, nonce, safeReturn)
	case "bind":
		return s.resolveBind(workCtx, prov, tok, nonce, safeReturn, principal)
	case "drive":
		return s.resolveDrive(workCtx, prov, tok, safeReturn, principal)
	}
	return callbackOutcome{redirectTo: safeReturn}
}

type frontendOriginKey struct{}

// Only server-approved SPA origins can qualify a relative callback destination.
func (s *Service) frontendOrigin(origin string) string {
	if s.cfg == nil || s.cfg.WebMode != "api-only" || !strings.HasPrefix(origin, "https://") {
		return ""
	}
	for _, allowed := range s.cfg.AllowedOrigins {
		if strings.TrimSuffix(allowed, "/") == origin {
			return origin
		}
	}
	return ""
}

func oauthErrorRedirectTarget(returnTo, code string) string {
	u, err := url.Parse(returnTo)
	if err != nil || u.Scheme != "" || u.Host != "" {
		u = &url.URL{Path: "/"}
	}
	q := u.Query()
	q.Set("oauth_error", code)
	u.RawQuery = q.Encode()
	return u.String()
}

func redirectOAuthError(w http.ResponseWriter, r *http.Request, returnTo, code string) {
	redirectSuccess(w, r, oauthErrorRedirectTarget(returnTo, code))
}

func redirectSuccess(w http.ResponseWriter, r *http.Request, returnTo string) {
	if safe, ok := validateReturnTo(returnTo); ok {
		origin, _ := r.Context().Value(frontendOriginKey{}).(string)
		http.Redirect(w, r, origin+safe, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Service) audit(ctx context.Context, action, actorID, actorRole, targetType, targetID, level string, details map[string]any) {
	if level == "" {
		level = "info"
	}
	s.db.RecordAudit(ctx, domain.AuditEventDTO{
		Level:      level,
		Service:    "oauth",
		Action:     action,
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: targetType,
		TargetID:   targetID,
		RequestID:  httpwrap.RequestID(ctx),
		TraceID:    httpwrap.TraceID(ctx),
		Details:    details,
	})
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

func (s *Service) exchangeCode(ctx context.Context, prov *providerRow, code, verifier, secret string) (*tokenResponse, error) {
	if prov.TokenURL == "" {
		return nil, errors.New("token url not configured")
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", prov.RedirectURI)
	form.Set("client_id", prov.ClientID)
	if secret != "" && !prov.BasicAuth {
		form.Set("client_secret", secret)
	}
	if prov.ProviderKey == "qq" {
		form.Set("fmt", "json")
	}
	if verifier != "" && prov.PKCEEnabled {
		form.Set("code_verifier", verifier)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, prov.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	if prov.BasicAuth {
		req.SetBasicAuth(url.QueryEscape(prov.ClientID), url.QueryEscape(secret))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	resp, err := s.identityClient(prov).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	tok := &tokenResponse{}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		if prov.ProviderKey == "qq" {
			var qq struct {
				AccessToken string `json:"access_token"`
			}
			if err := json.Unmarshal(trimmed, &qq); err != nil {
				return nil, err
			}
			tok.AccessToken = qq.AccessToken
		} else if err := json.Unmarshal(trimmed, tok); err != nil {
			return nil, fmt.Errorf("decode token response: %w", err)
		}
	} else if vals, err := url.ParseQuery(string(body)); err == nil && len(vals) > 0 {
		tok.AccessToken = vals.Get("access_token")
		tok.TokenType = vals.Get("token_type")
		tok.RefreshToken = vals.Get("refresh_token")
		tok.IDToken = vals.Get("id_token")
		tok.Scope = vals.Get("scope")
		tok.Error = vals.Get("error")
		if v := vals.Get("expires_in"); v != "" {
			_, _ = fmt.Sscan(v, &tok.ExpiresIn)
		}
	}
	if resp.StatusCode >= 300 {
		if tok.Error != "" {
			return nil, fmt.Errorf("token endpoint error: %s", tok.Error)
		}
		return nil, fmt.Errorf("token endpoint status %d", resp.StatusCode)
	}
	if tok.Error != "" {
		return nil, fmt.Errorf("token endpoint error: %s", tok.Error)
	}
	if tok.AccessToken == "" {
		return nil, errors.New("token response missing access_token")
	}
	if tok.TokenType == "" {
		tok.TokenType = "Bearer"
	}
	return tok, nil
}

type externalIdentity struct {
	InitialGroup   string
	Issuer         string
	Subject        string
	Email          string
	EmailVerified  bool
	SyntheticEmail bool
	DisplayName    string
	TenantID       string
}

func (s *Service) resolveIdentity(ctx context.Context, prov *providerRow, tok *tokenResponse, nonce string) (*externalIdentity, error) {
	if prov.Protocol == "oidc" {
		if tok.IDToken == "" {
			return nil, errors.New("missing id_token")
		}
		opts := oidcVerifyOptions{
			Issuer:   prov.Issuer,
			ClientID: prov.ClientID,
			Nonce:    nonce,
		}
		if prov.ProviderKey == "entra" {
			switch prov.Tenant {
			case "", "common", "organizations", "consumers":
				opts.EntraAuthority = prov.Tenant
				if opts.EntraAuthority == "" {
					opts.EntraAuthority = "common"
				}
			default:
				opts.TenantID = prov.Tenant
			}
		}
		opts.TenantWhitelist = prov.tenantWhitelist()
		claims, err := verifyIDToken(ctx, s.identityClient(prov), s.jwks, prov.JWKSURL, tok.IDToken, opts)
		if err != nil {
			return nil, err
		}
		if prov.Mapping != nil {
			return s.mappedIdentity(ctx, prov, tok, claims)
		}
		email := ""
		if claims.EmailVerified && claims.Email != "" {
			email = strings.ToLower(strings.TrimSpace(claims.Email))
		}
		name := claims.Name
		if name == "" && email != "" {
			name = strings.SplitN(email, "@", 2)[0]
		}
		if name == "" {
			name = claims.Subject
		}
		return &externalIdentity{
			Issuer:        claims.Issuer,
			Subject:       claims.Subject,
			Email:         email,
			EmailVerified: claims.EmailVerified,
			DisplayName:   name,
			TenantID:      claims.TenantID,
		}, nil
	}
	if prov.ProviderKey == "qq" {
		return s.qqIdentity(ctx, prov, tok.AccessToken)
	}
	if prov.ProviderKey == "github" {
		return s.fetchGitHubIdentity(ctx, prov, tok.AccessToken)
	}
	if prov.Protocol == "oauth2" {
		return s.customOAuth2Identity(ctx, prov, tok.AccessToken)
	}
	return nil, errors.New("unsupported provider protocol")
}

func (s *Service) fetchGitHubIdentity(ctx context.Context, prov *providerRow, accessToken string) (*externalIdentity, error) {
	if prov.UserInfoURL == "" {
		return nil, errors.New("github userinfo url not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, prov.UserInfoURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github userinfo status %d", resp.StatusCode)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	id := ""
	switch v := raw["id"].(type) {
	case json.Number:
		id = v.String()
	case float64:
		id = fmt.Sprintf("%.0f", v)
	case string:
		id = v
	}
	if id == "" {
		return nil, errors.New("github userinfo missing id")
	}
	login := asString(raw["login"])
	name := asString(raw["name"])
	if name == "" {
		name = login
	}
	if name == "" {
		name = "GitHub " + id
	}
	email, verified := s.fetchGitHubVerifiedEmail(ctx, prov, accessToken)
	issuer := prov.Issuer
	if issuer == "" {
		issuer = "https://github.com"
	}
	return &externalIdentity{
		Issuer:        issuer,
		Subject:       id,
		Email:         email,
		EmailVerified: verified,
		DisplayName:   name,
	}, nil
}

func (s *Service) fetchGitHubVerifiedEmail(ctx context.Context, prov *providerRow, accessToken string) (string, bool) {
	emailsURL := strings.TrimRight(prov.UserInfoURL, "/") + "/emails"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, emailsURL, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.Unmarshal(body, &emails); err != nil {
		return "", false
	}
	var fallback string
	for _, e := range emails {
		if !e.Verified || e.Email == "" {
			continue
		}
		if e.Primary {
			return strings.ToLower(e.Email), true
		}
		if fallback == "" {
			fallback = e.Email
		}
	}
	if fallback != "" {
		return strings.ToLower(fallback), true
	}
	return "", false
}

func (s *Service) resolveLogin(ctx context.Context, prov *providerRow, tok *tokenResponse, nonce, safeReturn string) callbackOutcome {
	ident, err := s.resolveIdentity(ctx, prov, tok, nonce)
	if err != nil {
		s.audit(ctx, "oauth.oidc_validation_failed", "", "", "", "", "warn", map[string]any{
			"provider_key": prov.ProviderKey, "purpose": "login",
		})
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "oidc_validation_failed")}
	}
	tok.AccessToken = ""
	return s.resolveLoginWithIdentity(ctx, prov, ident, safeReturn)
}

func sanitizeKey(key string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(key)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_-")
	if out == "" {
		return "ext"
	}
	return out
}

func (s *Service) resolveLoginWithIdentity(ctx context.Context, prov *providerRow, ident *externalIdentity, safeReturn string) callbackOutcome {
	var userID string
	err := s.db.QueryRow(ctx, `
		SELECT user_id FROM user_identities WHERE provider_key = ? AND issuer = ? AND subject = ?
	`, prov.ProviderKey, ident.Issuer, ident.Subject).Scan(&userID)
	if err != nil && err != sql.ErrNoRows {
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "查询绑定身份失败", true)}
	}
	if err == sql.ErrNoRows {
		// Never auto-merge with an existing local account by email.
		if ident.Email != "" {
			var existingID string
			err := s.db.QueryRow(ctx, `SELECT id FROM users WHERE lower(email) = ?`, strings.ToLower(ident.Email)).Scan(&existingID)
			if err == nil {
				return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "account_exists_bind_required")}
			}
			if err != sql.ErrNoRows {
				return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "查询账户失败", true)}
			}
		}
		if prov.ProviderKey == "qq" {
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "qq_bind_required")}
		}
		if ident.Email == "" {
			requireEmail := true
			if prov.RequireEmail != nil {
				requireEmail = *prov.RequireEmail
			} else if prov.Protocol == "rainbow" || prov.Protocol == "miaomc" {
				requireEmail = false
			}
			if requireEmail {
				return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "email_required")}
			}
			ident.Email = fmt.Sprintf("%s_%s@oauth.meowpan.local", sanitizeKey(prov.ProviderKey), sha256Hex(ident.Issuer + "|" + ident.Subject)[:16])
			ident.SyntheticEmail = true
			ident.EmailVerified = false
		}
		newUserID, err := s.createExternalUser(ctx, prov, ident)
		if err != nil {
			if errors.Is(err, errDomainDenied) {
				return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "registration_domain_denied")}
			}
			if errors.Is(err, errRegistrationDisabled) {
				return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "registration_disabled")}
			}
			if errors.Is(err, errEmailExists) {
				return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "account_exists_bind_required")}
			}
			s.audit(ctx, "oauth.register_failed", "", "", "", "", "error", map[string]any{"provider_key": prov.ProviderKey})
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "oauth_failed")}
		}
		userID = newUserID
	}

	var status, role string
	if err := s.db.QueryRow(ctx, `SELECT status, role FROM users WHERE id = ?`, userID).Scan(&status, &role); err != nil {
		if err == sql.ErrNoRows {
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "oauth_failed")}
		}
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取用户失败", true)}
	}
	if status != "active" {
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "account_disabled")}
	}
	return callbackOutcome{
		redirectTo:  safeReturn,
		loginUserID: userID,
		loginRole:   role,
	}
}

var errDomainDenied = errors.New("email domain denied")
var errRegistrationDisabled = errors.New("registration disabled")
var errEmailExists = errors.New("email exists")

func (s *Service) createExternalUser(ctx context.Context, prov *providerRow, ident *externalIdentity) (string, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	userID := "usr-" + uuid.NewString()
	identityID := "idn-" + uuid.NewString()
	email := strings.ToLower(strings.TrimSpace(ident.Email))
	name := strings.TrimSpace(ident.DisplayName)
	if name == "" {
		name = strings.SplitN(email, "@", 2)[0]
	}
	avatar := "MP"
	if r := []rune(strings.ToUpper(name)); len(r) > 0 {
		if len(r) >= 2 {
			avatar = string(r[:2])
		} else {
			avatar = string(r[:1])
		}
	}
	err := s.db.WithTx(ctx, func(tx *db.Tx) error {
		if s.db.Dialect == db.DialectPostgres {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(77656977)`); err != nil {
				return err
			}
		}
		var existing string
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE lower(email) = ?`, email).Scan(&existing)
		if err == nil {
			return errEmailExists
		}
		if err != sql.ErrNoRows {
			return err
		}
		var totalUsers int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&totalUsers); err != nil {
			return err
		}
		role := domain.RoleUser
		st, err := db.Settings(ctx, tx, s.cfg)
		if err != nil {
			return err
		}
		if !st.RegistrationEnabled {
			return errRegistrationDisabled
		}
		policy, err := db.Registration(ctx, tx)
		if err != nil {
			return err
		}
		if ident.SyntheticEmail {
			if len(policy.Allow) > 0 {
				return errDomainDenied
			}
		} else if !policy.Permits(email, ident.EmailVerified) {
			return errDomainDenied
		}
		groupID := st.DefaultGroupID
		if prov.Mapping != nil {
			if groupID == "grp-admin" {
				groupID = "grp-user"
			}
			if ident.InitialGroup != "" && ident.InitialGroup != "grp-admin" {
				groupID = ident.InitialGroup
			}
		}
		var quota int64 = 50_000_000_000
		if totalUsers == 0 {
			role = domain.RoleAdmin
			groupID = "grp-admin"
			quota = 500_000_000_000
		}
		var groupQuota int64
		if err := tx.QueryRow(ctx, `SELECT quota_limit_bytes FROM groups WHERE id = ?`, groupID).Scan(&groupQuota); err != nil {
			return err
		}
		quota = groupQuota
		_, err = tx.Exec(ctx, `
			INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, two_fa_enabled, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, last_ip, created_at, updated_at)
			VALUES (?, ?, ?, '', ?, '#0B57D0', '', ?, ?, 'active', 0, ?, 0, 0, '{}', '', ?, ?)
		`, userID, email, name, avatar, groupID, role, quota, now, now)
		if err != nil {
			if isUniqueConstraintError(err) {
				return errEmailExists
			}
			return err
		}
		verified := 0
		if ident.EmailVerified {
			verified = 1
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO user_identities (id, user_id, provider_key, issuer, subject, email, email_verified, tenant_id, display_name, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, identityID, userID, prov.ProviderKey, ident.Issuer, ident.Subject, email, verified, ident.TenantID, name, now, now)
		if err != nil {
			if isUniqueConstraintError(err) {
				return errIdentityExists
			}
			return err
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return userID, nil
}

var errIdentityExists = errors.New("identity exists")

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate key") || strings.Contains(msg, "constraint")
}

func (s *Service) resolveBind(ctx context.Context, prov *providerRow, tok *tokenResponse, nonce, safeReturn string, principal *domain.Principal) callbackOutcome {
	ident, err := s.resolveIdentity(ctx, prov, tok, nonce)
	if err != nil {
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "oidc_validation_failed")}
	}
	tok.AccessToken = ""
	return s.resolveBindWithIdentity(ctx, prov, ident, safeReturn, principal)
}

func (s *Service) resolveBindWithIdentity(ctx context.Context, prov *providerRow, ident *externalIdentity, safeReturn string, principal *domain.Principal) callbackOutcome {
	if principal == nil {
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "session_expired")}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var existingUserID, existingIdentityID string
	err := s.db.QueryRow(ctx, `
		SELECT id, user_id FROM user_identities WHERE provider_key = ? AND issuer = ? AND subject = ?
	`, prov.ProviderKey, ident.Issuer, ident.Subject).Scan(&existingIdentityID, &existingUserID)
	if err == nil {
		if existingUserID != principal.UserID {
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "identity_in_use")}
		}
		s.audit(ctx, "oauth.bind", principal.UserID, principal.Role, "user_identity", existingIdentityID, "", map[string]any{
			"provider_key": prov.ProviderKey, "already_bound": true,
		})
		return callbackOutcome{redirectTo: safeReturn}
	}
	if err != sql.ErrNoRows {
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "查询绑定身份失败", true)}
	}
	verified := 0
	if ident.EmailVerified {
		verified = 1
	}
	identityID := "idn-" + uuid.NewString()
	_, err = s.db.Exec(ctx, `
		INSERT INTO user_identities (id, user_id, provider_key, issuer, subject, email, email_verified, tenant_id, display_name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, identityID, principal.UserID, prov.ProviderKey, ident.Issuer, ident.Subject, ident.Email, verified, ident.TenantID, ident.DisplayName, now, now)
	if err != nil {
		if isUniqueConstraintError(err) {
			return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "identity_in_use")}
		}
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "绑定身份失败", true)}
	}
	s.audit(ctx, "oauth.bind", principal.UserID, principal.Role, "user_identity", identityID, "", map[string]any{
		"provider_key": prov.ProviderKey, "issuer": ident.Issuer,
	})
	return callbackOutcome{redirectTo: safeReturn}
}

type driveTokenPayload struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

func driveTokenAAD(userID, providerKey, connID string, version int) string {
	return fmt.Sprintf("%s|%s|%s|%d", userID, providerKey, connID, version)
}

type driveProfile struct {
	Subject string
	Email   string
	Name    string
}

func (s *Service) driveAPIBase(providerKey string) string {
	base := ""
	if s.cfg != nil {
		switch providerKey {
		case "google_drive":
			base = s.cfg.GoogleDrive.DriveAPIBaseURL
		case "onedrive":
			base = s.cfg.OneDriveDrive.DriveAPIBaseURL
		case "dropbox":
			base = s.cfg.DropboxDrive.DriveAPIBaseURL
		case "box":
			base = s.cfg.BoxDrive.DriveAPIBaseURL
		case "yandex_disk":
			base = s.cfg.YandexDrive.DriveAPIBaseURL
		}
	}
	if base = strings.TrimRight(strings.TrimSpace(base), "/"); base != "" {
		return base
	}
	switch providerKey {
	case "google_drive":
		return "https://www.googleapis.com/drive/v3"
	case "onedrive":
		return "https://graph.microsoft.com/v1.0"
	case "dropbox":
		return "https://api.dropboxapi.com/2"
	case "box":
		return "https://api.box.com/2.0"
	case "yandex_disk":
		return "https://cloud-api.yandex.net/v1/disk"
	}
	return ""
}

func driveValueString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		return fmt.Sprintf("%.0f", t)
	default:
		return ""
	}
}

func (s *Service) driveJSON(ctx context.Context, method, endpoint, accessToken string, body []byte) (map[string]any, error) {
	var reader io.Reader
	if method == http.MethodPost {
		if len(body) == 0 {
			body = []byte("null")
		}
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("drive profile status %d", resp.StatusCode)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) fetchDriveProfile(ctx context.Context, prov *providerRow, accessToken string) (*driveProfile, error) {
	base := s.driveAPIBase(prov.ProviderKey)
	if base == "" {
		return nil, fmt.Errorf("drive api base not configured for %s", prov.ProviderKey)
	}
	switch prov.ProviderKey {
	case "google_drive":
		raw, err := s.driveJSON(ctx, http.MethodGet, base+"/about?fields=user(permissionId,emailAddress,displayName)", accessToken, nil)
		if err != nil {
			return nil, err
		}
		user, _ := raw["user"].(map[string]any)
		subject := driveValueString(user["permissionId"])
		if subject == "" {
			return nil, errors.New("google drive profile missing permissionId")
		}
		return &driveProfile{
			Subject: subject,
			Email:   driveValueString(user["emailAddress"]),
			Name:    driveValueString(user["displayName"]),
		}, nil
	case "onedrive":
		raw, err := s.driveJSON(ctx, http.MethodGet, base+"/me", accessToken, nil)
		if err != nil {
			return nil, err
		}
		subject := driveValueString(raw["id"])
		if subject == "" {
			return nil, errors.New("onedrive profile missing id")
		}
		email := driveValueString(raw["mail"])
		if email == "" {
			email = driveValueString(raw["userPrincipalName"])
		}
		return &driveProfile{
			Subject: subject,
			Email:   email,
			Name:    driveValueString(raw["displayName"]),
		}, nil
	case "dropbox":
		raw, err := s.driveJSON(ctx, http.MethodPost, base+"/users/get_current_account", accessToken, nil)
		if err != nil {
			return nil, err
		}
		subject := driveValueString(raw["account_id"])
		if subject == "" {
			return nil, errors.New("dropbox profile missing account_id")
		}
		name := ""
		if nm, ok := raw["name"].(map[string]any); ok {
			name = driveValueString(nm["display_name"])
		}
		return &driveProfile{
			Subject: subject,
			Email:   driveValueString(raw["email"]),
			Name:    name,
		}, nil
	case "box":
		raw, err := s.driveJSON(ctx, http.MethodGet, base+"/users/me", accessToken, nil)
		if err != nil {
			return nil, err
		}
		subject := driveValueString(raw["id"])
		if subject == "" {
			return nil, errors.New("box profile missing id")
		}
		return &driveProfile{
			Subject: subject,
			Email:   driveValueString(raw["login"]),
			Name:    driveValueString(raw["name"]),
		}, nil
	case "yandex_disk":
		raw, err := s.driveJSON(ctx, http.MethodGet, base, accessToken, nil)
		if err != nil {
			return nil, err
		}
		user, _ := raw["user"].(map[string]any)
		subject := driveValueString(user["uid"])
		if subject == "" {
			return nil, errors.New("yandex disk profile missing user.uid")
		}
		return &driveProfile{
			Subject: subject,
			Email:   driveValueString(user["login"]),
			Name:    driveValueString(user["display_name"]),
		}, nil
	default:
		return nil, fmt.Errorf("unsupported drive provider %q", prov.ProviderKey)
	}
}

func (s *Service) resolveDrive(ctx context.Context, prov *providerRow, tok *tokenResponse, safeReturn string, principal *domain.Principal) callbackOutcome {
	if principal == nil {
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "session_expired")}
	}
	if prov.ProviderKey == "google_drive" && strings.TrimSpace(tok.Scope) != "" && !containsString(strings.Fields(tok.Scope), "https://www.googleapis.com/auth/drive.file") {
		s.audit(ctx, "oauth.drive_scope_missing", principal.UserID, principal.Role, "oauth_provider", prov.ProviderKey, "warn", map[string]any{
			"provider_key": prov.ProviderKey,
		})
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "drive_scope_missing")}
	}
	profile, err := s.fetchDriveProfile(ctx, prov, tok.AccessToken)
	if err != nil {
		return callbackOutcome{redirectTo: oauthErrorRedirectTarget(safeReturn, "drive_profile_failed")}
	}
	remoteSubject := profile.Subject

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	var connID string
	var oldVersion int
	var oldCiphertext, oldNonce, oldWrapped, oldKeyVersion string
	existing := false
	err = s.db.QueryRow(ctx, `
		SELECT id, record_version, token_ciphertext, token_nonce, wrapped_dek, key_version
		FROM cloud_connections WHERE user_id = ? AND provider_key = ? AND remote_subject = ?
	`, principal.UserID, prov.ProviderKey, remoteSubject).Scan(&connID, &oldVersion, &oldCiphertext, &oldNonce, &oldWrapped, &oldKeyVersion)
	if err == nil {
		existing = true
	} else if err == sql.ErrNoRows {
		connID = "conn-" + uuid.NewString()
	} else {
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "查询云盘连接失败", true)}
	}

	refreshToken := tok.RefreshToken
	if existing && refreshToken == "" && oldCiphertext != "" && s.vault != nil {
		if pt, err := s.vault.Decrypt(oldCiphertext, oldNonce, oldWrapped, oldKeyVersion, driveTokenAAD(principal.UserID, prov.ProviderKey, connID, oldVersion)); err == nil {
			var old driveTokenPayload
			if json.Unmarshal(pt, &old) == nil {
				refreshToken = old.RefreshToken
			}
		}
	}

	newVersion := oldVersion + 1
	if !existing {
		newVersion = 1
	}
	scopes := prov.scopes()
	if strings.TrimSpace(tok.Scope) != "" {
		scopes = strings.Fields(tok.Scope)
	}
	payload, _ := json.Marshal(driveTokenPayload{
		AccessToken:  tok.AccessToken,
		RefreshToken: refreshToken,
		TokenType:    tok.TokenType,
		Scope:        strings.Join(scopes, " "),
	})
	if s.vault == nil {
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "凭据保险库未配置", true)}
	}
	aad := driveTokenAAD(principal.UserID, prov.ProviderKey, connID, newVersion)
	ct, nonce, wrapped, kv, err := s.vault.Encrypt(payload, aad)
	if err != nil {
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "加密云盘凭据失败", true)}
	}
	expiresIn := tok.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	accessExp := now.Add(time.Duration(expiresIn) * time.Second).Format(time.RFC3339Nano)
	scopesJSON, _ := json.Marshal(scopes)

	if existing {
		_, err = s.db.Exec(ctx, `
			UPDATE cloud_connections SET
				remote_email = ?, remote_name = ?, scopes_json = ?, status = 'connected',
				token_ciphertext = ?, token_nonce = ?, wrapped_dek = ?, key_version = ?, record_version = ?,
				access_expires_at = ?, refresh_lease_until = NULL, revoke_attempts = 0, last_error_code = ?, updated_at = ?
			WHERE id = ?
		`, profile.Email, profile.Name, string(scopesJSON), ct, nonce, wrapped, kv, newVersion, accessExp, "", nowStr, connID)
	} else {
		_, err = s.db.Exec(ctx, `
			INSERT INTO cloud_connections (id, user_id, provider_key, remote_subject, remote_email, remote_name, scopes_json, status, token_ciphertext, token_nonce, wrapped_dek, key_version, record_version, access_expires_at, refresh_lease_until, revoke_attempts, last_error_code, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'connected', ?, ?, ?, ?, ?, ?, NULL, 0, '', ?, ?)
		`, connID, principal.UserID, prov.ProviderKey, remoteSubject, profile.Email, profile.Name, string(scopesJSON), ct, nonce, wrapped, kv, newVersion, accessExp, nowStr, nowStr)
	}
	if err != nil {
		return callbackOutcome{apiErr: domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "保存云盘连接失败", true)}
	}
	s.audit(ctx, "drive.connect", principal.UserID, principal.Role, "cloud_connection", connID, "", map[string]any{
		"provider_key":   prov.ProviderKey,
		"remote_subject": remoteSubject,
		"remote_email":   profile.Email,
	})
	return callbackOutcome{redirectTo: safeReturn}
}
