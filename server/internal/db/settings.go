package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/meowpan/server/internal/config"
)

const (
	settingsCacheKey        = "settings:v1"
	publicProvidersCacheKey = "providers:v1"
	settingsL1TTL           = 10 * time.Second
	settingsL2TTL           = 60 * time.Second
)

type Reader interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
	QueryRow(context.Context, string, ...any) *sql.Row
}

// SiteSettings overlays explicitly saved keys on the process defaults.
type SiteSettings struct {
	SiteName                 string `json:"site_name"`
	SiteSubtitle             string `json:"site_subtitle"`
	SiteAnnouncement         string `json:"site_announcement"`
	SiteURL                  string `json:"site_url"`
	SiteSEOTitle             string `json:"site_seo_title"`
	SiteSEODescription       string `json:"site_seo_description"`
	SiteSEOKeywords          string `json:"site_seo_keywords"`
	SiteFooterHTML           string `json:"site_footer_html"`
	SiteTermsURL             string `json:"site_terms_url"`
	SitePrivacyURL           string `json:"site_privacy_url"`
	SiteLogoLight            string `json:"site_logo_light"`
	SiteLogoDark             string `json:"site_logo_dark"`
	SiteFavicon              string `json:"site_favicon"`
	SiteIcon192              string `json:"site_icon_192"`
	SiteIcon512              string `json:"site_icon_512"`
	RequireEmailVerification bool   `json:"require_email_verification"`
	RegistrationEnabled      bool   `json:"registration_enabled"`
	DefaultGroupID           string `json:"default_group_id"`
	DefaultPolicyID          string `json:"default_policy_id"`
	MaxUploadBytes           int64  `json:"max_upload_bytes,string"`
	DefaultChunkBytes        int64  `json:"default_chunk_bytes,string"`
	DefaultParallelParts     int    `json:"default_parallel_parts"`
	TrashRetentionDays       int    `json:"trash_retention_days"`
	PublicShareEnabled       bool   `json:"public_share_enabled"`
	DriveEnabled             bool   `json:"drive_enabled"`
	BillingEnabled           bool   `json:"billing_enabled"`
	DownloadEnabled          bool   `json:"download_enabled"`
	OfflineMaxSize           int64  `json:"offline_max_size_bytes,string"`
	Aria2Enabled             bool   `json:"aria2_enabled"`
	Aria2URL                 string `json:"aria2_rpc_url"`
	Aria2Configured          bool   `json:"aria2_secret_configured"`
	OfflineEnabled           bool   `json:"offline_enabled"`
}

func Settings(ctx context.Context, q Reader, cfg *config.Config) (SiteSettings, error) {
	if database, ok := q.(*DB); ok && database != nil {
		if c := database.Cache(); c != nil {
			raw, err := c.GetOrLoad(ctx, settingsCacheKey, settingsL1TTL, settingsL2TTL, func(loadCtx context.Context) ([]byte, error) {
				st, err := loadSettings(loadCtx, database, cfg)
				if err != nil {
					return nil, err
				}
				return json.Marshal(st)
			})
			if err != nil {
				return SiteSettings{}, err
			}
			var st SiteSettings
			if err := json.Unmarshal(raw, &st); err == nil {
				return st, nil
			}
		}
	}
	return loadSettings(ctx, q, cfg)
}

func loadSettings(ctx context.Context, q Reader, cfg *config.Config) (SiteSettings, error) {
	st := SiteSettings{OfflineMaxSize: 5 << 30, BillingEnabled: true, DownloadEnabled: true, OfflineEnabled: true, SiteName: "MeowPan", DefaultGroupID: "grp-user", PublicShareEnabled: true, MaxUploadBytes: 5 << 30, DefaultChunkBytes: 8 << 20, TrashRetentionDays: 30, DefaultParallelParts: 10}
	if cfg != nil {
		st.RegistrationEnabled = cfg.Features.RegistrationEnabled
		st.DriveEnabled = cfg.Features.DriveEnabled
		if cfg.FeatureDefaultsLoaded {
			st.OfflineEnabled = cfg.Features.OfflineEnabled
			st.BillingEnabled = cfg.Features.BillingEnabled
			st.DownloadEnabled = cfg.Features.DownloadEnabled
		}
		st.TrashRetentionDays = cfg.TrashRetentionDays
		if cfg.MaxUploadBytes > 0 {
			st.MaxUploadBytes = cfg.MaxUploadBytes
		}
		if cfg.DefaultChunkBytes > 0 {
			st.DefaultChunkBytes = cfg.DefaultChunkBytes
		}
		if cfg.DefaultParallelParts >= 1 && cfg.DefaultParallelParts <= 32 {
			st.DefaultParallelParts = cfg.DefaultParallelParts
		}
	}
	rows, err := q.Query(ctx, `SELECT key,value_json FROM system_settings WHERE key NOT LIKE '%:%'`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	values := map[string]json.RawMessage{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return st, err
		}
		values[key] = json.RawMessage(value)
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return st, err
	}
	if err = json.Unmarshal(raw, &st); err != nil {
		return st, err
	}
	// Stored values from an older build or a direct SQL edit must never leave
	// the range the upload client and the drivers rely on.
	if st.DefaultParallelParts < 1 || st.DefaultParallelParts > 32 {
		st.DefaultParallelParts = 10
	}
	// The policy flags remain authoritative for upgraded databases.
	err = q.QueryRow(ctx, `SELECT id FROM storage_policies WHERE is_default=1 AND enabled=1`).Scan(&st.DefaultPolicyID)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return st, err
}

func PutSetting(ctx context.Context, tx *Tx, key string, value any, actor, now string) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO system_settings(key,value_json,updated_at,updated_by) VALUES(?,?,?,?)
 ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at,updated_by=excluded.updated_by,
 revision=system_settings.revision+CASE WHEN system_settings.value_json<>excluded.value_json THEN 1 ELSE 0 END`, key, string(raw), now, actor)
	if err == nil {
		tx.MarkSettingsDirty()
	}
	return err
}

type ProviderConfig struct {
	Enabled     bool   `json:"enabled"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
}

type GroupRule struct {
	ClaimValue string `json:"value"`
	GroupID    string `json:"group_id"`
}
type LoginMapping struct {
	Subject  string      `json:"subject_claim,omitempty"`
	Name     string      `json:"name_claim"`
	Email    string      `json:"email_claim"`
	Verified string      `json:"verified_claim"`
	Tenant   string      `json:"tenant_claim"`
	Tenants  []string    `json:"allowed_tenants"`
	Groups   string      `json:"groups_claim"`
	Rules    []GroupRule `json:"group_rules"`
}
type MIAOMCHeaders struct {
	AppID      string `json:"app_id,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
	Signature  string `json:"signature,omitempty"`
	ExpiredAt  string `json:"expired_at,omitempty"`
	Introspect string `json:"introspect,omitempty"`
}
type LoginConfig struct {
	Mapping       *LoginMapping  `json:"mapping,omitempty"`
	BasicAuth     bool           `json:"basic_auth,omitempty"`
	ClientID      string         `json:"client_id"`
	TenantID      string         `json:"tenant_id"`
	SecretEnc     string         `json:"secret_enc"`
	BaseURL       string         `json:"base_url,omitempty"`
	RainbowType   string         `json:"rainbow_type,omitempty"`
	RainbowTypes  []string       `json:"rainbow_types,omitempty"`
	MIAOMCHeaders *MIAOMCHeaders `json:"miaomc_headers,omitempty"`
	RequireEmail  *bool          `json:"require_email,omitempty"`
	TrustEmail    bool           `json:"trust_email,omitempty"`
}

// NormalizeRainbowTypes trims, lowercases, and deduplicates Rainbow login channels
// preserving order, falling back to single when types is empty, capped at 16 entries.
func NormalizeRainbowTypes(types []string, single string) []string {
	const maxRainbowTypes = 16
	out := make([]string, 0, len(types))
	seen := make(map[string]struct{}, len(types))
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || len(out) >= maxRainbowTypes {
			return
		}
		if _, dup := seen[v]; dup {
			return
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	for _, item := range types {
		add(item)
	}
	if len(out) == 0 && single != "" {
		add(single)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func Login(ctx context.Context, q Reader, key string) (LoginConfig, error) {
	var c LoginConfig
	var raw string
	e := q.QueryRow(ctx, "SELECT value_json FROM system_settings WHERE key=?", "login:"+key).Scan(&raw)
	if e == sql.ErrNoRows {
		return c, nil
	}
	if e != nil {
		return c, e
	}
	return c, json.Unmarshal([]byte(raw), &c)
}

type Provider struct {
	Issuer           string         `json:"issuer,omitempty"`
	AuthURL          string         `json:"auth_url,omitempty"`
	TokenURL         string         `json:"token_url,omitempty"`
	UserInfoURL      string         `json:"userinfo_url,omitempty"`
	JWKSURL          string         `json:"jwks_url,omitempty"`
	Scopes           []string       `json:"scopes,omitempty"`
	PKCEEnabled      bool           `json:"pkce_enabled"`
	BasicAuth        bool           `json:"basic_auth"`
	BaseURL          string         `json:"base_url,omitempty"`
	RainbowType      string         `json:"rainbow_type,omitempty"`
	RainbowTypes     []string       `json:"rainbow_types,omitempty"`
	MIAOMCHeaders    *MIAOMCHeaders `json:"miaomc_headers,omitempty"`
	RequireEmail     *bool          `json:"require_email,omitempty"`
	TrustEmail       bool           `json:"trust_email"`
	Custom           bool           `json:"custom"`
	Configured       bool           `json:"configured"`
	Mapping          *LoginMapping  `json:"mapping,omitempty"`
	ClientID         string         `json:"client_id"`
	TenantID         string         `json:"tenant_id"`
	SecretConfigured bool           `json:"secret_configured"`
	allowed          bool
	ProviderConfig
	ProviderKey    string `json:"provider_key"`
	Purpose        string `json:"purpose"`
	Protocol       string `json:"protocol"`
	Ready          bool   `json:"credentials_ready"`
	Available      bool   `json:"available"`
	RedirectURI    string `json:"redirect_uri"`
	ConnectedCount int    `json:"connected_count"`
}

func Providers(ctx context.Context, q Reader, cfg *config.Config, admin bool, userID string) ([]Provider, error) {
	st, err := Settings(ctx, q, cfg)
	if err != nil {
		return nil, err
	}
	drive, webdav := 1, 1
	if userID != "" {
		if err = q.QueryRow(ctx, `SELECT g.drive_enabled,g.webdav_enabled FROM users u JOIN groups g ON g.id=u.group_id WHERE u.id=?`, userID).Scan(&drive, &webdav); err != nil {
			return nil, err
		}
	}
	var clients map[string]*config.OAuthClientConfig
	if cfg != nil {
		clients = map[string]*config.OAuthClientConfig{
			"google": &cfg.GoogleLogin, "entra": &cfg.EntraLogin, "github": &cfg.GitHubLogin,
			"google_drive": &cfg.GoogleDrive, "onedrive": &cfg.OneDriveDrive, "dropbox": &cfg.DropboxDrive,
			"box": &cfg.BoxDrive, "yandex_disk": &cfg.YandexDrive,
		}
	}
	counts := "0"
	if admin {
		counts = `CASE WHEN p.purpose='drive' THEN (SELECT COUNT(*) FROM cloud_connections c WHERE c.provider_key=p.provider_key AND c.status='connected')
 ELSE (SELECT COUNT(*) FROM user_identities i WHERE i.provider_key=p.provider_key) END`
	}
	rows, err := q.Query(ctx, `SELECT p.issuer,p.auth_url,p.token_url,p.userinfo_url,p.jwks_url,p.scopes_json,p.pkce_enabled,p.provider_key,p.display_name,p.purpose,p.protocol,p.enabled,p.redirect_uri,COALESCE(s.value_json,'{}'),COALESCE(l.value_json,'{}'),`+counts+`
 FROM oauth_providers p LEFT JOIN system_settings s ON s.key='provider:' || p.provider_key LEFT JOIN system_settings l ON l.key='login:' || p.provider_key ORDER BY p.provider_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		var p Provider
		var pkce, ready int
		var scopesJSON, raw, login string
		if err := rows.Scan(&p.Issuer, &p.AuthURL, &p.TokenURL, &p.UserInfoURL, &p.JWKSURL, &scopesJSON, &pkce, &p.ProviderKey, &p.DisplayName, &p.Purpose, &p.Protocol, &ready, &p.RedirectURI, &raw, &login, &p.ConnectedCount); err != nil {
			return nil, err
		}
		p.PKCEEnabled = pkce != 0
		if scopesJSON != "" {
			var scopes []string
			if json.Unmarshal([]byte(scopesJSON), &scopes) == nil && len(scopes) > 0 {
				p.Scopes = scopes
			}
		}
		p.Custom = p.Purpose == "login" && p.ProviderKey != "google" && p.ProviderKey != "entra" && p.ProviderKey != "github" && p.ProviderKey != "qq"
		if p.Purpose == "login" {
			p.Enabled = ready == 1
		} else {
			p.Enabled = true
		}
		if err := json.Unmarshal([]byte(raw), &p.ProviderConfig); err != nil {
			return nil, err
		}
		p.Ready = ready == 1
		// Providers may use PKCE without a secret. The runtime Enabled flag is
		// derived from client_id, except WebDAV which uses per-account credentials.
		c := clients[p.ProviderKey]
		if c == nil && p.Purpose == "login" && login != "{}" {
			c = &config.OAuthClientConfig{RedirectURI: p.RedirectURI}
		}
		if c != nil {
			if p.RedirectURI == "" && c.RedirectURI != "" {
				p.RedirectURI = c.RedirectURI
			}
			p.ClientID = c.ClientID
			p.TenantID = c.TenantID
			p.SecretConfigured = c.ClientSecret != ""
			var stored LoginConfig
			if err = json.Unmarshal([]byte(login), &stored); err != nil {
				return nil, err
			}
			p.RainbowTypes = NormalizeRainbowTypes(stored.RainbowTypes, stored.RainbowType)
			if len(p.RainbowTypes) > 0 {
				p.RainbowType = p.RainbowTypes[0]
			}
			if admin {
				p.Mapping = stored.Mapping
				p.BasicAuth = stored.BasicAuth
				p.BaseURL = stored.BaseURL
				p.MIAOMCHeaders = stored.MIAOMCHeaders
				p.RequireEmail = stored.RequireEmail
				p.TrustEmail = stored.TrustEmail
			}
			if stored.ClientID != "" {
				p.ClientID = stored.ClientID
			}
			if stored.TenantID != "" {
				p.TenantID = stored.TenantID
			}
			if stored.SecretEnc != "" {
				p.SecretConfigured = true
			}
			p.Ready = p.ClientID != "" && c.RedirectURI != "" && p.SecretConfigured
			if login != "{}" {
				ready = 0
				if p.Ready {
					ready = 1
				}
			}
		}
		p.Configured = (p.ProviderKey != "google" && p.ProviderKey != "entra" && p.ProviderKey != "github") ||
			p.Ready || p.ClientID != "" || p.SecretConfigured || p.ConnectedCount > 0
		p.allowed = p.Enabled && (p.Purpose != "drive" || (st.DriveEnabled && drive == 1 && (p.Protocol != "webdav" || webdav == 1)))

		p.Available = ready == 1 && p.allowed
		out = append(out, p)
	}
	return out, rows.Err()
}

func PublicProviders(ctx context.Context, q Reader, cfg *config.Config, userID string) ([]map[string]any, error) {
	if database, ok := q.(*DB); ok && database != nil {
		if c := database.Cache(); c != nil {
			raw, err := c.GetOrLoad(ctx, publicProvidersCacheKey, settingsL1TTL, settingsL2TTL, func(loadCtx context.Context) ([]byte, error) {
				out, err := loadPublicProviders(loadCtx, database, cfg, "")
				if err != nil {
					return nil, err
				}
				return json.Marshal(out)
			})
			if err != nil {
				return nil, err
			}
			var out []map[string]any
			if err := json.Unmarshal(raw, &out); err == nil {
				return out, nil
			}
		}
	}
	return loadPublicProviders(ctx, q, cfg, userID)
}

func loadPublicProviders(ctx context.Context, q Reader, cfg *config.Config, userID string) ([]map[string]any, error) {
	providers, err := Providers(ctx, q, cfg, false, userID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(providers))
	for _, p := range providers {
		if p.Purpose != "login" {
			continue
		}
		item := map[string]any{
			"provider_key": p.ProviderKey,
			"display_name": p.DisplayName,
			"description":  p.Description,
			"purpose":      p.Purpose,
			"protocol":     p.Protocol,
			"enabled":      p.Available,
		}
		if p.Protocol == "rainbow" {
			if p.RainbowType != "" {
				item["rainbow_type"] = p.RainbowType
			}
			if len(p.RainbowTypes) > 0 {
				item["rainbow_types"] = p.RainbowTypes
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func ProviderAvailable(ctx context.Context, q Reader, cfg *config.Config, key, userID string) (bool, error) {
	providers, err := Providers(ctx, q, cfg, false, userID)
	if err != nil {
		return false, err
	}
	for _, p := range providers {
		if p.ProviderKey == key {
			return p.Available, nil
		}
	}
	return false, nil
}

// Existing connections can use a valid stored authorization without starting
// OAuth again. Administrative and group restrictions still apply.
func DriveAllowed(ctx context.Context, q Reader, cfg *config.Config, key, userID string) (bool, error) {
	list, err := Providers(ctx, q, cfg, false, userID)
	if err != nil {
		return false, err
	}
	for _, p := range list {
		if p.ProviderKey == key && p.Purpose == "drive" {
			return p.allowed, nil
		}
	}
	return false, nil
}
