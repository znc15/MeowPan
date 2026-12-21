package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

var (
	instanceKey        = regexp.MustCompile(`^(oidc|logto|oauth2|custom|miaomc|rainbow)(-[a-z0-9][a-z0-9_-]{0,47})?$`)
	rainbowTypePattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	headerNamePattern  = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

const (
	defaultMIAOMCBaseURL  = "https://passport.miaomc.cn/api/v1"
	defaultRainbowBaseURL = "https://u.xiaobaixuan.com"
)

type discovery struct {
	Issuer   string   `json:"issuer"`
	Auth     string   `json:"authorization_endpoint"`
	Token    string   `json:"token_endpoint"`
	JWKS     string   `json:"jwks_uri"`
	UserInfo string   `json:"userinfo_endpoint"`
	Methods  []string `json:"token_endpoint_auth_methods_supported"`
}

func discover(ctx context.Context, issuer string, client *http.Client) (*discovery, error) {
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return nil, invalid("issuer", "请填写 HTTPS 签发者地址")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, invalid("issuer", "发现地址无效")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, invalid("issuer", "无法连接 OIDC 发现服务")
	}
	defer res.Body.Close()
	var d discovery
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&d) != nil || d.Issuer != issuer {
		return nil, invalid("issuer", "发现配置无效或签发者不匹配")
	}
	endpoints := []string{d.Auth, d.Token, d.JWKS}
	if d.UserInfo != "" {
		endpoints = append(endpoints, d.UserInfo)
	}
	for _, v := range endpoints {
		ep, e := url.Parse(v)
		if e != nil || ep.Scheme != "https" || ep.Host != u.Host || ep.User != nil || ep.Fragment != "" {
			return nil, invalid("issuer", "认证端点必须使用签发者的 HTTPS 主机")
		}
	}
	if len(d.Methods) > 0 && !slices.Contains(d.Methods, "client_secret_basic") && !slices.Contains(d.Methods, "client_secret_post") {
		return nil, invalid("issuer", "该实例不支持客户端密钥认证")
	}
	return &d, nil
}

func validateHTTPSBaseURL(raw, field, msg string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", invalid(field, msg)
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func validateHTTPSEndpoint(raw, field, msg string) (string, *url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return "", nil, invalid(field, msg)
	}
	return trimmed, u, nil
}

func sanitizeMIAOMCHeaders(h *db.MIAOMCHeaders) (*db.MIAOMCHeaders, error) {
	if h == nil {
		return nil, nil
	}
	out := &db.MIAOMCHeaders{
		AppID:      strings.TrimSpace(h.AppID),
		Nonce:      strings.TrimSpace(h.Nonce),
		Signature:  strings.TrimSpace(h.Signature),
		ExpiredAt:  strings.TrimSpace(h.ExpiredAt),
		Introspect: strings.TrimSpace(h.Introspect),
	}
	for _, val := range []string{out.AppID, out.Nonce, out.Signature, out.ExpiredAt, out.Introspect} {
		if val != "" && !headerNamePattern.MatchString(val) {
			return nil, invalid("miaomc_headers", "自定义请求头名称无效")
		}
	}
	if out.AppID == "" && out.Nonce == "" && out.Signature == "" && out.ExpiredAt == "" && out.Introspect == "" {
		return nil, nil
	}
	return out, nil
}

func validateMappingGroups(ctx context.Context, tx *db.Tx, m *db.LoginMapping) error {
	for _, v := range m.Tenants {
		if strings.TrimSpace(v) == "" {
			return invalid("mapping", "租户标识不能为空")
		}
	}
	seen := map[string]bool{}
	for _, rule := range m.Rules {
		if strings.TrimSpace(rule.ClaimValue) == "" || seen[rule.ClaimValue] {
			return invalid("mapping", "请填写唯一的外部组标识")
		}
		seen[rule.ClaimValue] = true
		var exists bool
		if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM groups WHERE id=? AND id<>'grp-admin')", rule.GroupID).Scan(&exists); e != nil {
			return e
		}
		if !exists {
			return invalid("mapping", "请选择有效的非管理员用户组")
		}
	}
	return nil
}

func validateMapping(ctx context.Context, tx *db.Tx, m *db.LoginMapping) error {
	m.Subject = strings.TrimSpace(m.Subject)
	if m.Name == "" {
		m.Name = "name"
	}
	if m.Email == "" {
		m.Email = "email"
	}
	if m.Verified == "" {
		m.Verified = m.Email + "_verified"
	}
	if m.Email != "email" && m.Verified == "email_verified" || m.Email == m.Verified {
		return invalid("mapping", "请为邮箱字段指定对应的验证声明")
	}
	if m.Tenant == "" {
		m.Tenant = "tid"
	}
	if m.Groups == "" {
		m.Groups = "groups"
	}
	return validateMappingGroups(ctx, tx, m)
}

func validateOAuth2Mapping(ctx context.Context, tx *db.Tx, m *db.LoginMapping) error {
	m.Subject = strings.TrimSpace(m.Subject)
	m.Name = strings.TrimSpace(m.Name)
	m.Email = strings.TrimSpace(m.Email)
	m.Verified = strings.TrimSpace(m.Verified)
	m.Tenant = strings.TrimSpace(m.Tenant)
	m.Groups = strings.TrimSpace(m.Groups)
	if m.Email != "" && m.Verified != "" && m.Email == m.Verified {
		return invalid("mapping", "邮箱声明与验证声明不能相同")
	}
	return validateMappingGroups(ctx, tx, m)
}

func resolveInstanceFamily(key, protoReq, existingProto string, req loginChange) (string, error) {
	if protoReq != "" && protoReq != "oidc" && protoReq != "oauth2" && protoReq != "miaomc" && protoReq != "rainbow" {
		return "", invalid("protocol", "不支持的登录协议")
	}
	if existingProto != "" && protoReq != "" && protoReq != existingProto {
		return "", invalid("protocol", "请为其他协议新建实例")
	}
	switch {
	case key == "qq":
		if protoReq != "" && protoReq != "oauth2" {
			return "", invalid("protocol", "QQ 互联仅支持 OAuth2 协议")
		}
		return "qq", nil
	case key == "miaomc" || strings.HasPrefix(key, "miaomc-"):
		if protoReq != "" && protoReq != "miaomc" {
			return "", invalid("protocol", "MIAOMC 实例仅支持 miaomc 协议")
		}
		return "miaomc", nil
	case key == "rainbow" || strings.HasPrefix(key, "rainbow-"):
		if protoReq != "" && protoReq != "rainbow" {
			return "", invalid("protocol", "彩虹聚合登录实例仅支持 rainbow 协议")
		}
		return "rainbow", nil
	case protoReq == "miaomc" || (protoReq == "" && existingProto == "miaomc"):
		return "miaomc", nil
	case protoReq == "rainbow" || (protoReq == "" && existingProto == "rainbow"):
		return "rainbow", nil
	case key == "oidc" || strings.HasPrefix(key, "oidc-") || key == "logto" || strings.HasPrefix(key, "logto-"):
		if protoReq != "" && protoReq != "oidc" {
			return "", invalid("protocol", "OIDC/Logto 实例仅支持 oidc 协议")
		}
		return "oidc", nil
	default:
		// custom-* or oauth2-*
		if protoReq == "oidc" {
			return "oidc", nil
		}
		if protoReq == "oauth2" {
			return "oauth2", nil
		}
		if existingProto == "oidc" || existingProto == "oauth2" {
			return existingProto, nil
		}
		hasIssuer := req.Issuer != nil && strings.TrimSpace(*req.Issuer) != ""
		hasAuthURL := req.AuthURL != nil && strings.TrimSpace(*req.AuthURL) != ""
		if hasIssuer && !hasAuthURL {
			return "oidc", nil
		}
		return "oauth2", nil
	}
}

func (s *Service) validateCallbackURI(key string) (string, error) {
	callback := strings.TrimRight(s.cfg.BaseURL, "/") + "/oauth/" + key + "/login/callback"
	if u, err := url.Parse(callback); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "/oauth/"+key+"/login/callback" || u.RawQuery != "" || u.Fragment != "" {
		return "", invalid("redirect_uri", "请先配置 HTTPS 站点地址 MEOWPAN_BASE_URL")
	}
	return callback, nil
}

func (s *Service) saveInstance(r *http.Request, key string, req loginChange) (any, error) {
	ctx := r.Context()
	actor := domain.PrincipalFromContext(ctx)
	if key != "qq" && !instanceKey.MatchString(key) {
		return nil, invalid("provider_key", "实例标识无效")
	}
	if actor.TokenScope != "" || !s.authSvc.VerifyRecentAuth(actor, 15*time.Minute) {
		return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "请重新登录后修改身份服务", false)
	}

	protoReq := ""
	if req.Protocol != nil {
		protoReq = strings.ToLower(strings.TrimSpace(*req.Protocol))
	}
	var existingProto string
	_ = s.db.QueryRow(ctx, "SELECT protocol FROM oauth_providers WHERE provider_key=? AND purpose='login'", key).Scan(&existingProto)
	family, err := resolveInstanceFamily(key, protoReq, existingProto, req)
	if err != nil {
		return nil, err
	}

	var d *discovery
	if family == "oidc" && req.Issuer != nil {
		var e error
		d, e = discover(ctx, strings.TrimSpace(*req.Issuer), &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
		if e != nil {
			return nil, e
		}
	}

	var result db.Provider
	err = s.mutate(r, "login.update", "oauth_provider", key, func(tx *db.Tx) error {
		list, e := db.Providers(ctx, tx, s.cfg, true, "")
		if e != nil {
			return e
		}
		p := db.Provider{ProviderKey: key}
		for _, item := range list {
			if item.ProviderKey == key {
				p = item
				break
			}
		}
		newInstance := p.Purpose == ""
		apply(&p.Enabled, req.Enabled)
		apply(&p.DisplayName, req.Name)
		apply(&p.Description, req.Description)
		if strings.TrimSpace(p.DisplayName) == "" {
			return invalid("display_name", "请填写显示名称")
		}
		c, e := db.Login(ctx, tx, key)
		if e != nil {
			return e
		}
		if req.ID != nil {
			c.ClientID = strings.TrimSpace(*req.ID)
		}
		if c.ClientID == "" {
			return invalid("client_id", "请填写客户端 ID")
		}
		if strings.TrimSpace(req.Secret) != "" {
			c.SecretEnc, e = s.cfg.Seal(req.Secret, "login:"+key)
			if e != nil {
				return e
			}
		}
		if c.SecretEnc == "" {
			return invalid("client_secret", "请填写客户端密钥")
		}
		if req.RequireEmail != nil {
			v := *req.RequireEmail
			c.RequireEmail = &v
		}
		if req.TrustEmail != nil {
			c.TrustEmail = *req.TrustEmail
		}

		now := domain.NowUTC()
		upsertProvider := func(protocol, issuer, authURL, tokenURL, userInfoURL, jwksURL, callback, scopesJSON string, pkce, nonce int) error {
			_, e := tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,userinfo_url,jwks_url,redirect_uri,scopes_json,pkce_enabled,nonce_enabled,enabled,updated_at)
    VALUES(?,?,'login',?,?,?,?,?,?,?,?,?,?,1,?)
    ON CONFLICT(provider_key) DO UPDATE SET display_name=excluded.display_name,protocol=excluded.protocol,issuer=excluded.issuer,auth_url=excluded.auth_url,token_url=excluded.token_url,userinfo_url=excluded.userinfo_url,jwks_url=excluded.jwks_url,redirect_uri=excluded.redirect_uri,scopes_json=excluded.scopes_json,pkce_enabled=excluded.pkce_enabled,nonce_enabled=excluded.nonce_enabled,updated_at=excluded.updated_at`,
				key, p.DisplayName, protocol, issuer, authURL, tokenURL, userInfoURL, jwksURL, callback, scopesJSON, pkce, nonce, now)
			return e
		}

		switch family {
		case "qq":
			if req.Mapping != nil || req.Issuer != nil {
				return invalid("provider_key", "QQ 互联使用固定认证端点")
			}
			callback, e := s.validateCallbackURI(key)
			if e != nil {
				return e
			}
			if e = upsertProvider("oauth2", "https://graph.qq.com", "https://graph.qq.com/oauth2.0/authorize", "https://graph.qq.com/oauth2.0/token", "https://graph.qq.com/oauth2.0/me", "", callback, `["get_user_info"]`, 0, 0); e != nil {
				return e
			}

		case "miaomc":
			baseURL := c.BaseURL
			if req.BaseURL != nil {
				baseURL = strings.TrimSpace(*req.BaseURL)
			}
			if baseURL == "" {
				baseURL = defaultMIAOMCBaseURL
			}
			baseURL, e = validateHTTPSBaseURL(baseURL, "base_url", "请填写有效的 HTTPS MIAOMC Passport 地址")
			if e != nil {
				return e
			}
			c.BaseURL = baseURL
			if req.MIAOMCHeaders != nil {
				hdrs, herr := sanitizeMIAOMCHeaders(req.MIAOMCHeaders)
				if herr != nil {
					return herr
				}
				c.MIAOMCHeaders = hdrs
			}
			if newInstance && c.RequireEmail == nil {
				v := false
				c.RequireEmail = &v
			}
			callback, e := s.validateCallbackURI(key)
			if e != nil {
				return e
			}
			if e = upsertProvider(
				"miaomc",
				baseURL+"/"+c.ClientID,
				baseURL+"/oauth/ticket/generate",
				baseURL+"/oauth/ticket/redeem",
				baseURL+"/oauth/introspect/redeem",
				"",
				callback,
				"[]",
				0,
				0,
			); e != nil {
				return e
			}

		case "rainbow":
			baseURL := c.BaseURL
			if req.BaseURL != nil {
				baseURL = strings.TrimSpace(*req.BaseURL)
			}
			if baseURL == "" {
				baseURL = defaultRainbowBaseURL
			}
			baseURL, e = validateHTTPSBaseURL(baseURL, "base_url", "请填写有效的 HTTPS 彩虹聚合登录地址")
			if e != nil {
				return e
			}
			if strings.HasSuffix(strings.ToLower(baseURL), "/connect.php") {
				baseURL = strings.TrimRight(baseURL[:len(baseURL)-len("/connect.php")], "/")
			}
			c.BaseURL = baseURL
			var channels []string
			switch {
			case req.RainbowTypes != nil:
				seen := make(map[string]struct{}, len(req.RainbowTypes))
				channels = make([]string, 0, len(req.RainbowTypes))
				for _, raw := range req.RainbowTypes {
					ch := strings.ToLower(strings.TrimSpace(raw))
					if !rainbowTypePattern.MatchString(ch) {
						return invalid("rainbow_types", "登录渠道标识无效")
					}
					if _, dup := seen[ch]; dup {
						continue
					}
					seen[ch] = struct{}{}
					channels = append(channels, ch)
				}
				if len(channels) < 1 || len(channels) > 16 {
					return invalid("rainbow_types", "请至少选择 1 个且不超过 16 个登录渠道")
				}
			case req.RainbowType != nil:
				ch := strings.ToLower(strings.TrimSpace(*req.RainbowType))
				if ch == "" {
					ch = "qq"
				}
				if !rainbowTypePattern.MatchString(ch) {
					return invalid("rainbow_type", "登录渠道标识无效")
				}
				channels = []string{ch}
			default:
				channels = db.NormalizeRainbowTypes(c.RainbowTypes, c.RainbowType)
				if len(channels) == 0 {
					channels = []string{"qq"}
				}
				for _, ch := range channels {
					if !rainbowTypePattern.MatchString(ch) {
						return invalid("rainbow_types", "登录渠道标识无效")
					}
				}
			}
			c.RainbowTypes = channels
			c.RainbowType = channels[0]
			if newInstance && c.RequireEmail == nil {
				v := false
				c.RequireEmail = &v
			}
			callback, e := s.validateCallbackURI(key)
			if e != nil {
				return e
			}
			connectURL := baseURL + "/connect.php"
			if e = upsertProvider(
				"rainbow",
				baseURL+"/rainbow/"+c.ClientID,
				connectURL,
				connectURL,
				connectURL,
				"",
				callback,
				"[]",
				0,
				0,
			); e != nil {
				return e
			}

		case "oauth2":
			authURL := p.AuthURL
			if req.AuthURL != nil {
				authURL = strings.TrimSpace(*req.AuthURL)
			}
			authURL, parsedAuth, e := validateHTTPSEndpoint(authURL, "auth_url", "请填写有效的 HTTPS 授权端点")
			if e != nil {
				return e
			}
			tokenURL := p.TokenURL
			if req.TokenURL != nil {
				tokenURL = strings.TrimSpace(*req.TokenURL)
			}
			tokenURL, _, e = validateHTTPSEndpoint(tokenURL, "token_url", "请填写有效的 HTTPS 令牌端点")
			if e != nil {
				return e
			}
			userInfoURL := p.UserInfoURL
			if req.UserInfoURL != nil {
				userInfoURL = strings.TrimSpace(*req.UserInfoURL)
			}
			userInfoURL, _, e = validateHTTPSEndpoint(userInfoURL, "userinfo_url", "请填写有效的 HTTPS 用户信息端点")
			if e != nil {
				return e
			}
			jwksURL := p.JWKSURL
			if req.JWKSURL != nil {
				jwksURL = strings.TrimSpace(*req.JWKSURL)
			}
			if jwksURL != "" {
				jwksURL, _, e = validateHTTPSEndpoint(jwksURL, "jwks_url", "请填写有效的 HTTPS JWKS 端点")
				if e != nil {
					return e
				}
			}
			issuer := p.Issuer
			if req.Issuer != nil {
				issuer = strings.TrimSpace(*req.Issuer)
			}
			if issuer == "" {
				issuer = parsedAuth.Scheme + "://" + parsedAuth.Host
			}
			scopes := p.Scopes
			if req.Scopes != nil {
				cleaned := make([]string, 0, len(req.Scopes))
				for _, sc := range req.Scopes {
					if sc = strings.TrimSpace(sc); sc != "" {
						cleaned = append(cleaned, sc)
					}
				}
				scopes = cleaned
			}
			if len(scopes) == 0 {
				scopes = []string{"openid", "profile", "email"}
			}
			scopesRaw, _ := json.Marshal(scopes)
			pkce := true
			if !newInstance {
				pkce = p.PKCEEnabled
			}
			if req.PKCEEnabled != nil {
				pkce = *req.PKCEEnabled
			}
			if req.BasicAuth != nil {
				c.BasicAuth = *req.BasicAuth
			}
			if req.Mapping != nil {
				c.Mapping = req.Mapping
			}
			if c.Mapping != nil {
				if e = validateOAuth2Mapping(ctx, tx, c.Mapping); e != nil {
					return e
				}
			}
			callback, e := s.validateCallbackURI(key)
			if e != nil {
				return e
			}
			if e = upsertProvider("oauth2", issuer, authURL, tokenURL, userInfoURL, jwksURL, callback, string(scopesRaw), boolInt(pkce), 0); e != nil {
				return e
			}

		default: // oidc
			if newInstance && d == nil {
				return invalid("issuer", "请填写签发者地址")
			}
			if d != nil {
				if !newInstance && p.Issuer != d.Issuer {
					return invalid("issuer", "请为其他签发者新建实例")
				}
				c.BasicAuth = !slices.Contains(d.Methods, "client_secret_post")
			}
			if req.BasicAuth != nil {
				c.BasicAuth = *req.BasicAuth
			}
			if req.Mapping != nil {
				c.Mapping = req.Mapping
			}
			if c.Mapping == nil {
				c.Mapping = &db.LoginMapping{}
			}
			if newInstance || req.Mapping != nil || p.Enabled {
				if e := validateMapping(ctx, tx, c.Mapping); e != nil {
					return e
				}
			}
			scopesJSON := instanceScopes(key, c.Mapping)
			if req.Scopes != nil && len(req.Scopes) > 0 {
				cleaned := make([]string, 0, len(req.Scopes))
				for _, sc := range req.Scopes {
					if sc = strings.TrimSpace(sc); sc != "" {
						cleaned = append(cleaned, sc)
					}
				}
				if len(cleaned) > 0 {
					raw, _ := json.Marshal(cleaned)
					scopesJSON = string(raw)
				}
			}
			if d == nil {
				if req.Mapping != nil || req.Scopes != nil {
					if _, e = tx.Exec(ctx, "UPDATE oauth_providers SET scopes_json=?,updated_at=? WHERE provider_key=?", scopesJSON, now, key); e != nil {
						return e
					}
				}
				if req.PKCEEnabled != nil {
					if _, e = tx.Exec(ctx, "UPDATE oauth_providers SET pkce_enabled=?,updated_at=? WHERE provider_key=?", boolInt(*req.PKCEEnabled), now, key); e != nil {
						return e
					}
				}
			} else {
				pkce := 1
				if req.PKCEEnabled != nil {
					pkce = boolInt(*req.PKCEEnabled)
				}
				callback, e := s.validateCallbackURI(key)
				if e != nil {
					return e
				}
				if e = upsertProvider("oidc", d.Issuer, d.Auth, d.Token, d.UserInfo, d.JWKS, callback, scopesJSON, pkce, 1); e != nil {
					return e
				}
			}
		}

		if e = db.PutSetting(ctx, tx, "provider:"+key, p.ProviderConfig, actor.UserID, now); e != nil {
			return e
		}
		if e = db.PutSetting(ctx, tx, "login:"+key, c, actor.UserID, now); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "DELETE FROM oauth_states WHERE provider_key=? AND consumed_at IS NULL", key); e != nil {
			return e
		}
		list, e = db.Providers(ctx, tx, s.cfg, true, "")
		if e != nil {
			return e
		}
		for _, item := range list {
			if item.ProviderKey == key {
				result = item
				return nil
			}
		}
		return invalid("provider_key", "找不到实例")
	})
	return result, err
}

func (s *Service) deleteLogin(r *http.Request) (any, error) {
	ctx, key := r.Context(), r.PathValue("provider_key")
	actor := domain.PrincipalFromContext(ctx)
	if actor == nil || actor.TokenScope != "" || !s.authSvc.VerifyRecentAuth(actor, 15*time.Minute) {
		return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "请重新登录后删除身份服务", false)
	}
	isSeededBuiltin := key == "google" || key == "entra" || key == "github"
	err := s.mutate(r, "login.delete", "oauth_provider", key, func(tx *db.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM oauth_providers WHERE provider_key=? AND purpose='login')", key).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return sql.ErrNoRows
		}
		if _, err := tx.Exec(ctx, "DELETE FROM oauth_states WHERE provider_key=?", key); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM user_identities WHERE provider_key=?", key); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM system_settings WHERE key IN (?, ?)", "provider:"+key, "login:"+key); err != nil {
			return err
		}
		if isSeededBuiltin {
			if _, err := tx.Exec(ctx, "UPDATE oauth_providers SET enabled=0, updated_at=? WHERE provider_key=? AND purpose='login'", domain.NowUTC(), key); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, "DELETE FROM oauth_providers WHERE provider_key=? AND purpose='login'", key); err != nil {
				return err
			}
		}
		tx.MarkSettingsDirty()
		return nil
	})
	return nil, err
}

func instanceScopes(key string, m *db.LoginMapping) string {
	if key == "qq" {
		return `["get_user_info"]`
	}
	scopes := []string{"openid", "profile", "email"}
	if strings.HasPrefix(key, "logto") {
		if len(m.Tenants) > 0 || (len(m.Rules) > 0 && m.Groups == "organizations") {
			scopes = append(scopes, "urn:logto:scope:organizations")
		}
		if len(m.Rules) > 0 {
			switch m.Groups {
			case "roles":
				scopes = append(scopes, "roles")
			case "organization_roles":
				scopes = append(scopes, "urn:logto:scope:organization_roles")
			}
		}
	}
	raw, _ := json.Marshal(scopes)
	return string(raw)
}
