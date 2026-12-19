package admin

import (
	"context"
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

var instanceKey = regexp.MustCompile(`^(oidc|logto)(-[a-z0-9][a-z0-9_-]{0,47})?$`)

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

func validateMapping(ctx context.Context, tx *db.Tx, m *db.LoginMapping) error {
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

func (s *Service) saveInstance(r *http.Request, key string, req loginChange) (any, error) {
	ctx := r.Context()
	actor := domain.PrincipalFromContext(ctx)
	if key != "qq" && !instanceKey.MatchString(key) {
		return nil, invalid("provider_key", "实例标识无效")
	}
	if actor.TokenScope != "" || !s.authSvc.VerifyRecentAuth(actor, 15*time.Minute) {
		return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "请重新登录后修改身份服务", false)
	}
	var d *discovery
	if key != "qq" && req.Issuer != nil {
		var e error
		d, e = discover(ctx, strings.TrimSpace(*req.Issuer), &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
		if e != nil {
			return nil, e
		}
	}
	var result db.Provider
	err := s.mutate(r, "login.update", "oauth_provider", key, func(tx *db.Tx) error {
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
		if key == "qq" {
			if req.Mapping != nil || req.Issuer != nil {
				return invalid("provider_key", "QQ 互联使用固定认证端点")
			}
			d = &discovery{Issuer: "https://graph.qq.com", Auth: "https://graph.qq.com/oauth2.0/authorize", Token: "https://graph.qq.com/oauth2.0/token", UserInfo: "https://graph.qq.com/oauth2.0/me"}
		} else {
			if newInstance && d == nil {
				return invalid("issuer", "请填写签发者地址")
			}
			if d != nil {
				if !newInstance && p.Issuer != d.Issuer {
					return invalid("issuer", "请为其他签发者新建实例")
				}
				c.BasicAuth = !slices.Contains(d.Methods, "client_secret_post")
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
		}
		now := domain.NowUTC()
		if d == nil && req.Mapping != nil {
			_, e = tx.Exec(ctx, "UPDATE oauth_providers SET scopes_json=?,updated_at=? WHERE provider_key=?", instanceScopes(key, c.Mapping), now, key)
		} else if d != nil {
			protocol, pkce := "oidc", 1
			if key == "qq" {
				protocol, pkce = "oauth2", 0
			}
			callback := strings.TrimRight(s.cfg.BaseURL, "/") + "/oauth/" + key + "/login/callback"
			if u, err := url.Parse(callback); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "/oauth/"+key+"/login/callback" || u.RawQuery != "" || u.Fragment != "" {
				return invalid("redirect_uri", "请先配置 HTTPS 站点地址 MEOWPAN_BASE_URL")
			}
			_, e = tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,userinfo_url,jwks_url,redirect_uri,scopes_json,pkce_enabled,nonce_enabled,enabled,updated_at)
    VALUES(?,?,'login',?,?,?,?,?,?,?,?,?,?,1,?)
    ON CONFLICT(provider_key) DO UPDATE SET display_name=excluded.display_name,auth_url=excluded.auth_url,token_url=excluded.token_url,userinfo_url=excluded.userinfo_url,jwks_url=excluded.jwks_url,redirect_uri=excluded.redirect_uri,scopes_json=excluded.scopes_json,updated_at=excluded.updated_at`, key, p.DisplayName, protocol, d.Issuer, d.Auth, d.Token, d.UserInfo, d.JWKS, callback, instanceScopes(key, c.Mapping), pkce, pkce, now)
		}
		if e != nil {
			return e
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
