package oauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	rainbowStateCookieName = "meowpan_oauth_st"
	defaultRainbowBaseURL  = "https://u.xiaobaixuan.com"
)

var rainbowTypeValidRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

func (p *providerRow) rainbowTypes() []string {
	if types := db.NormalizeRainbowTypes(p.RainbowTypes, p.RainbowType); len(types) > 0 {
		return types
	}
	return []string{"qq"}
}

func (p *providerRow) rainbowBaseURL() string {
	if base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/"); base != "" {
		return base
	}
	if auth := strings.TrimSpace(p.AuthURL); auth != "" {
		if idx := strings.Index(strings.ToLower(auth), "/connect.php"); idx > 0 {
			return strings.TrimRight(auth[:idx], "/")
		}
	}
	return defaultRainbowBaseURL
}

func (s *Service) rainbowCookieSameSite() (http.SameSite, bool) {
	sameSite := http.SameSiteLaxMode
	if s.cfg != nil && strings.EqualFold(s.cfg.CookieSameSite, "none") {
		sameSite = http.SameSiteNoneMode
	}
	secure := sameSite == http.SameSiteNoneMode || (s.cfg != nil && s.cfg.CookieSecure)
	return sameSite, secure
}

func (s *Service) clearRainbowStateCookie(w http.ResponseWriter) {
	sameSite, secure := s.rainbowCookieSameSite()
	http.SetCookie(w, &http.Cookie{
		Name:     rainbowStateCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: sameSite,
		Secure:   secure,
		MaxAge:   -1,
	})
}

func rainbowCodeOK(code any) bool {
	switch v := code.(type) {
	case json.Number:
		i, err := v.Int64()
		return err == nil && i == 0
	case float64:
		return v == 0
	case int:
		return v == 0
	case int64:
		return v == 0
	case string:
		return strings.TrimSpace(v) == "0"
	default:
		return false
	}
}

func (s *Service) rainbowGET(ctx context.Context, prov *providerRow, q url.Values, out any) error {
	endpoint := prov.rainbowBaseURL() + "/connect.php?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("rainbow request invalid")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	resp, err := s.identityClient(prov).Do(req)
	if err != nil {
		return errors.New("rainbow request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errors.New("rainbow response read failed")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("rainbow status %d", resp.StatusCode)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return errors.New("rainbow response decode failed")
	}
	return nil
}

func (s *Service) startRainbow(w http.ResponseWriter, r *http.Request, prov *providerRow, purpose, sessionID, userID, returnTo, channel string) {
	secret := s.resolveClientSecret(prov)
	if prov.ClientID == "" || secret == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "彩虹聚合登录凭据未配置", false))
		return
	}
	allowed := prov.rainbowTypes()
	loginType := strings.ToLower(strings.TrimSpace(channel))
	if loginType == "" {
		loginType = allowed[0]
	} else if !slices.Contains(allowed, loginType) {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该彩虹登录渠道未启用", false)
		apiErr.FieldErrors = map[string]string{"channel": "该彩虹登录渠道未启用"}
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	q := url.Values{}
	q.Set("act", "login")
	q.Set("appid", prov.ClientID)
	q.Set("appkey", secret)
	q.Set("type", loginType)
	q.Set("redirect_uri", prov.RedirectURI)

	var resp struct {
		Code any    `json:"code"`
		Msg  string `json:"msg"`
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	if err := s.rainbowGET(r.Context(), prov, q, &resp); err != nil || !rainbowCodeOK(resp.Code) || !isValidHTTPURL(resp.URL) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "无法获取彩虹聚合登录授权地址", true))
		return
	}

	state, err := randomToken(32)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "生成授权状态失败", true))
		return
	}
	stateHash := sha256Hex(state)
	now := time.Now().UTC()
	expiresAt := now.Add(oauthStateTTL)
	_, err = s.db.Exec(r.Context(), `
		INSERT INTO oauth_states (state_hash, session_id, user_id, provider_key, purpose, redirect_uri, return_to, code_verifier_enc, nonce, expires_at, consumed_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?, NULL, ?)
	`, stateHash, sessionID, userID, prov.ProviderKey, purpose, prov.RedirectURI, returnTo, loginType, expiresAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "保存授权状态失败", true))
		return
	}

	sameSite, secure := s.rainbowCookieSameSite()
	http.SetCookie(w, &http.Cookie{
		Name:     rainbowStateCookieName,
		Value:    state,
		Path:     "/",
		HttpOnly: true,
		SameSite: sameSite,
		Secure:   secure,
		MaxAge:   int(oauthStateTTL / time.Second),
	})

	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		AuthorizeURL   string `json:"authorize_url"`
		StateExpiresAt string `json:"state_expires_at"`
	}{
		AuthorizeURL:   strings.TrimSpace(resp.URL),
		StateExpiresAt: expiresAt.Format(time.RFC3339Nano),
	})
}

func (s *Service) completeRainbowCallback(ctx context.Context, prov *providerRow, loginType, code string) (*externalIdentity, error) {
	secret := s.resolveClientSecret(prov)
	if prov.ClientID == "" || secret == "" {
		return nil, errors.New("rainbow credentials missing")
	}
	allowed := prov.rainbowTypes()
	loginType = strings.ToLower(strings.TrimSpace(loginType))
	if !rainbowTypeValidRe.MatchString(loginType) {
		loginType = allowed[0]
		if !rainbowTypeValidRe.MatchString(loginType) {
			loginType = "qq"
		}
	}

	q := url.Values{}
	q.Set("act", "callback")
	q.Set("appid", prov.ClientID)
	q.Set("appkey", secret)
	q.Set("type", loginType)
	q.Set("code", code)

	var resp struct {
		Code        any        `json:"code"`
		Msg         string     `json:"msg"`
		Type        string     `json:"type"`
		AccessToken string     `json:"access_token"`
		SocialUID   flexString `json:"social_uid"`
		FaceImg     string     `json:"faceimg"`
		Nickname    string     `json:"nickname"`
	}
	if err := s.rainbowGET(ctx, prov, q, &resp); err != nil {
		return nil, err
	}
	socialUID := strings.TrimSpace(string(resp.SocialUID))
	if !rainbowCodeOK(resp.Code) || socialUID == "" {
		return nil, errors.New("rainbow callback failed")
	}
	displayName := firstNonEmptyStr(resp.Nickname, loginType+"_"+sha256Hex(socialUID)[:8])
	return &externalIdentity{
		Issuer:      prov.rainbowBaseURL() + "/rainbow/" + prov.ClientID + "/" + loginType,
		Subject:     socialUID,
		DisplayName: displayName,
	}, nil
}
