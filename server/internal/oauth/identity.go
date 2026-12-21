package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
)

func (s *Service) identityClient(prov *providerRow) *http.Client {
	if prov.Mapping == nil && prov.ProviderKey != "qq" && prov.Protocol != "miaomc" && prov.Protocol != "rainbow" && !(prov.Protocol == "oauth2" && prov.ProviderKey != "github") {
		return s.httpClient
	}
	c := *s.httpClient
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

func (s *Service) identityGET(ctx context.Context, prov *providerRow, address, access string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return errors.New("invalid identity endpoint")
	}
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.identityClient(prov).Do(req)
	if err != nil {
		return errors.New("identity lookup failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("identity unavailable")
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func (s *Service) qqIdentity(ctx context.Context, p *providerRow, access string) (*externalIdentity, error) {
	var me struct {
		AppID  string `json:"client_id"`
		OpenID string `json:"openid"`
		Error  int    `json:"error"`
	}
	q := url.Values{"fmt": {"json"}, "access_token": {access}}
	if err := s.identityGET(ctx, p, p.UserInfoURL+"?"+q.Encode(), "", &me); err != nil {
		return nil, err
	}
	if me.Error != 0 || me.AppID != p.ClientID || strings.TrimSpace(me.OpenID) == "" {
		return nil, errors.New("invalid QQ identity")
	}
	q.Set("oauth_consumer_key", p.ClientID)
	q.Set("openid", me.OpenID)
	var user struct {
		Ret      int    `json:"ret"`
		Nickname string `json:"nickname"`
	}
	if err := s.identityGET(ctx, p, p.Issuer+"/user/get_user_info?"+q.Encode(), "", &user); err != nil || user.Ret != 0 {
		return nil, errors.New("QQ profile unavailable")
	}
	return &externalIdentity{Issuer: p.Issuer + "/" + p.ClientID, Subject: me.OpenID, DisplayName: user.Nickname}, nil
}

func (s *Service) mappedIdentity(ctx context.Context, p *providerRow, tok *tokenResponse, claims *idTokenClaims) (*externalIdentity, error) {
	m := p.Mapping
	raw := claims.Raw
	if p.UserInfoURL != "" && (raw[m.Email] == nil || raw[m.Verified] == nil || raw[m.Name] == nil || len(m.Tenants) > 0 && raw[m.Tenant] == nil || len(m.Rules) > 0 && raw[m.Groups] == nil) {
		var info map[string]any
		if e := s.identityGET(ctx, p, p.UserInfoURL, tok.AccessToken, &info); e != nil {
			return nil, e
		}
		if asString(info["sub"]) != claims.Subject {
			return nil, errors.New("userinfo subject mismatch")
		}
		// Keep the email and its proof together, even if the two sources disagree.
		if raw[m.Email] == nil || raw[m.Verified] == nil {
			raw[m.Email], raw[m.Verified] = info[m.Email], info[m.Verified]
		}
		for _, field := range []string{m.Name, m.Tenant, m.Groups} {
			if raw[field] == nil {
				raw[field] = info[field]
			}
		}
	}
	ident := &externalIdentity{Issuer: claims.Issuer, Subject: claims.Subject, DisplayName: strings.TrimSpace(asString(raw[m.Name]))}
	if ident.DisplayName == "" {
		ident.DisplayName = claims.Subject
	}
	email := strings.ToLower(strings.TrimSpace(asString(raw[m.Email])))
	if a, e := mail.ParseAddress(email); e == nil && a.Address == email && (asBool(raw[m.Verified]) || p.TrustEmail) {
		ident.Email = email
		ident.EmailVerified = true
	}
	tenants := asStringSlice(raw[m.Tenant])
	if len(m.Tenants) > 0 {
		for _, allowed := range m.Tenants {
			if slices.Contains(tenants, allowed) {
				ident.TenantID = allowed
				break
			}
		}
		if ident.TenantID == "" {
			return nil, errors.New("tenant not allowed")
		}
	} else if len(tenants) > 0 {
		ident.TenantID = tenants[0]
	}
	groups := asStringSlice(raw[m.Groups])
	for _, rule := range m.Rules {
		if slices.Contains(groups, rule.ClaimValue) {
			ident.InitialGroup = rule.GroupID
			break
		}
	}
	return ident, nil
}
