package admin

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

var tenantPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,199}$`)

func (s *Service) logins(r *http.Request) (any, error) {
	all, e := db.Providers(r.Context(), s.db, s.cfg, true, "")
	if e != nil {
		return nil, e
	}
	out := []db.Provider{}
	for _, p := range all {
		if p.Purpose == "login" {
			out = append(out, p)
		}
	}
	return out, nil
}

type loginChange struct {
	Protocol      *string           `json:"protocol"`
	BaseURL       *string           `json:"base_url"`
	AuthURL       *string           `json:"auth_url"`
	TokenURL      *string           `json:"token_url"`
	UserInfoURL   *string           `json:"userinfo_url"`
	JWKSURL       *string           `json:"jwks_url"`
	Scopes        []string          `json:"scopes"`
	PKCEEnabled   *bool             `json:"pkce_enabled"`
	BasicAuth     *bool             `json:"basic_auth"`
	RainbowType   *string           `json:"rainbow_type"`
	RainbowTypes  []string          `json:"rainbow_types"`
	MIAOMCHeaders *db.MIAOMCHeaders `json:"miaomc_headers"`
	RequireEmail  *bool             `json:"require_email"`
	TrustEmail    *bool             `json:"trust_email"`
	Description   *string           `json:"description"`
	Issuer        *string           `json:"issuer"`
	Mapping       *db.LoginMapping  `json:"mapping"`
	Enabled       *bool             `json:"enabled"`
	Name          *string           `json:"display_name"`
	ID            *string           `json:"client_id"`
	Secret        string            `json:"client_secret"`
	Tenant        *string           `json:"tenant_id"`
}

func (s *Service) changeLogin(r *http.Request) (any, error) {
	var req loginChange
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	ctx, key := r.Context(), r.PathValue("provider_key")
	if key != "google" && key != "entra" && key != "github" {
		return s.saveInstance(r, key, req)
	}
	if req.Issuer != nil || req.Mapping != nil || req.Protocol != nil || req.BaseURL != nil ||
		req.AuthURL != nil || req.TokenURL != nil || req.UserInfoURL != nil || req.JWKSURL != nil ||
		req.Scopes != nil || req.PKCEEnabled != nil || req.BasicAuth != nil || req.RainbowType != nil ||
		req.RainbowTypes != nil || req.MIAOMCHeaders != nil {
		return nil, invalid("provider_key", "内置服务使用固定配置")
	}
	var result db.Provider
	err := s.mutate(r, "login.update", "oauth_provider", key, func(tx *db.Tx) error {
		list, e := db.Providers(ctx, tx, s.cfg, true, "")
		if e != nil {
			return e
		}
		for _, p := range list {
			if p.ProviderKey == key {
				apply(&p.Enabled, req.Enabled)
				apply(&p.DisplayName, req.Name)
				apply(&p.Description, req.Description)
				if strings.TrimSpace(p.DisplayName) == "" {
					return invalid("display_name", "请填写显示名称")
				}
				uid := domain.PrincipalFromContext(ctx).UserID
				if e = db.PutSetting(ctx, tx, "provider:"+key, p.ProviderConfig, uid, domain.NowUTC()); e != nil {
					return e
				}
				c, e := db.Login(ctx, tx, key)
				if e != nil {
					return e
				}
				if req.ID != nil {
					c.ClientID = strings.TrimSpace(*req.ID)
					if c.ClientID == "" {
						return invalid("client_id", "请填写客户端 ID")
					}
				}
				if req.Tenant != nil && *req.Tenant != "" {
					if key != "entra" || !tenantPattern.MatchString(*req.Tenant) {
						return invalid("tenant_id", "租户无效")
					}
					c.TenantID = *req.Tenant
				}
				if strings.TrimSpace(req.Secret) != "" {
					c.SecretEnc, e = s.cfg.Seal(req.Secret, "login:"+key)
					if e != nil {
						return e
					}
				}
				if e = db.PutSetting(ctx, tx, "login:"+key, c, uid, domain.NowUTC()); e != nil {
					return e
				}
				list, e = db.Providers(ctx, tx, s.cfg, true, "")
				for _, v := range list {
					if v.ProviderKey == key {
						result = v
					}
				}
				return e
			}
		}
		return invalid("provider_key", "无效的登录服务")
	})
	return result, err
}
