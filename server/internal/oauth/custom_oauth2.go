package oauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
)

func getClaimPath(raw map[string]any, key string) any {
	key = strings.TrimSpace(key)
	if key == "" || raw == nil {
		return nil
	}
	if v, ok := raw[key]; ok {
		return v
	}
	cur := any(raw)
	for _, part := range strings.Split(key, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		v, exists := m[part]
		if !exists {
			return nil
		}
		cur = v
	}
	return cur
}

func claimAsString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		return fmt.Sprintf("%.0f", t)
	case int64:
		return fmt.Sprintf("%d", t)
	case int:
		return fmt.Sprintf("%d", t)
	default:
		return ""
	}
}

func firstClaimString(raw map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := claimAsString(getClaimPath(raw, k)); v != "" {
			return v
		}
	}
	return ""
}

func (s *Service) customOAuth2Identity(ctx context.Context, prov *providerRow, accessToken string) (*externalIdentity, error) {
	if strings.TrimSpace(prov.UserInfoURL) == "" {
		return nil, errors.New("userinfo url not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, prov.UserInfoURL, nil)
	if err != nil {
		return nil, errors.New("invalid userinfo endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	resp, err := s.identityClient(prov).Do(req)
	if err != nil {
		return nil, errors.New("userinfo request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, errors.New("userinfo read failed")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("userinfo status %d", resp.StatusCode)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, errors.New("userinfo decode failed")
	}

	m := prov.Mapping
	var subject string
	if m != nil && m.Subject != "" {
		subject = claimAsString(getClaimPath(raw, m.Subject))
	} else {
		subject = firstClaimString(raw, "sub", "id", "uid", "user_id", "openid")
	}
	if subject == "" {
		return nil, errors.New("userinfo missing subject")
	}

	var name string
	if m != nil && m.Name != "" {
		name = claimAsString(getClaimPath(raw, m.Name))
	} else {
		name = firstClaimString(raw, "name", "nickname", "username", "preferred_username", "login")
	}
	if name == "" {
		name = subject
	}

	emailKey := "email"
	verifiedKey := "email_verified"
	if m != nil {
		if m.Email != "" {
			emailKey = m.Email
		}
		if m.Verified != "" {
			verifiedKey = m.Verified
		}
	}
	email := strings.ToLower(strings.TrimSpace(claimAsString(getClaimPath(raw, emailKey))))
	verified := asBool(getClaimPath(raw, verifiedKey))
	if prov.TrustEmail && email != "" {
		verified = true
	}

	issuer := strings.TrimSpace(prov.Issuer)
	if issuer == "" {
		if u, e := url.Parse(prov.AuthURL); e == nil && u.Scheme != "" && u.Host != "" {
			issuer = u.Scheme + "://" + u.Host
		} else if u, e := url.Parse(prov.UserInfoURL); e == nil && u.Scheme != "" && u.Host != "" {
			issuer = u.Scheme + "://" + u.Host
		} else {
			issuer = prov.ProviderKey
		}
	}

	ident := &externalIdentity{
		Issuer:      issuer,
		Subject:     subject,
		DisplayName: name,
	}
	if email != "" && verified {
		if a, e := mail.ParseAddress(email); e == nil && a.Address == email {
			ident.Email = email
			ident.EmailVerified = true
		}
	}

	if m != nil {
		if len(m.Tenants) > 0 {
			tenantKey := m.Tenant
			if tenantKey == "" {
				tenantKey = "tid"
			}
			tenants := asStringSlice(getClaimPath(raw, tenantKey))
			for _, allowed := range m.Tenants {
				if slices.Contains(tenants, allowed) {
					ident.TenantID = allowed
					break
				}
			}
			if ident.TenantID == "" {
				return nil, errors.New("tenant not allowed")
			}
		}
		if len(m.Rules) > 0 {
			groupsKey := m.Groups
			if groupsKey == "" {
				groupsKey = "groups"
			}
			groups := asStringSlice(getClaimPath(raw, groupsKey))
			for _, rule := range m.Rules {
				if slices.Contains(groups, rule.ClaimValue) {
					ident.InitialGroup = rule.GroupID
					break
				}
			}
		}
	}
	return ident, nil
}
