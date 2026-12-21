package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strings"
)

const (
	CaptchaKey      = "captcha:config"
	captchaCacheKey = "captcha:v1"
)

// CaptchaScenes controls which authentication entry points require CAPTCHA verification.
type CaptchaScenes struct {
	Login         bool `json:"login"`
	Register      bool `json:"register"`
	PasswordReset bool `json:"password_reset"`
}

// CaptchaConfig persists the site's human verification configuration under system_settings.
type CaptchaConfig struct {
	Provider          string        `json:"provider"`
	SiteKey           string        `json:"site_key"`
	SecretEnc         string        `json:"secret_enc"`
	Scenes            CaptchaScenes `json:"scenes"`
	RecaptchaCN       bool          `json:"recaptcha_cn"`
	RecaptchaMinScore float64       `json:"recaptcha_min_score"`
}

// PublicCaptchaConfig is the sanitized CAPTCHA configuration exposed via /api/v1/bootstrap.
type PublicCaptchaConfig struct {
	Provider    string        `json:"provider"`
	SiteKey     string        `json:"site_key"`
	Scenes      CaptchaScenes `json:"scenes"`
	RecaptchaCN bool          `json:"recaptcha_cn"`
}

// ValidCaptchaProvider reports whether provider is a supported CAPTCHA platform identifier.
func ValidCaptchaProvider(provider string) bool {
	switch provider {
	case "none", "turnstile", "geetest", "recaptcha", "recaptcha_v3", "hcaptcha":
		return true
	default:
		return false
	}
}

// NormalizeCaptchaMinScore clamps or defaults the reCAPTCHA v3 score threshold to [0.1, 0.9].
func NormalizeCaptchaMinScore(score float64) float64 {
	if math.IsNaN(score) || math.IsInf(score, 0) || score <= 0 {
		return 0.5
	}
	if score < 0.1 {
		return 0.1
	}
	if score > 0.9 {
		return 0.9
	}
	return score
}

// PublicCaptcha strips secrets and disables inactive/incomplete CAPTCHA configurations for clients.
func PublicCaptcha(c CaptchaConfig) PublicCaptchaConfig {
	provider := strings.ToLower(strings.TrimSpace(c.Provider))
	siteKey := strings.TrimSpace(c.SiteKey)
	if !ValidCaptchaProvider(provider) || provider == "none" || siteKey == "" || strings.TrimSpace(c.SecretEnc) == "" {
		return PublicCaptchaConfig{Provider: "none"}
	}
	return PublicCaptchaConfig{
		Provider:    provider,
		SiteKey:     siteKey,
		Scenes:      c.Scenes,
		RecaptchaCN: c.RecaptchaCN,
	}
}

// Captcha loads the stored CAPTCHA configuration, leveraging the shared settings cache when available.
func Captcha(ctx context.Context, q Reader) (CaptchaConfig, error) {
	if database, ok := q.(*DB); ok && database != nil {
		if c := database.Cache(); c != nil {
			raw, err := c.GetOrLoad(ctx, captchaCacheKey, settingsL1TTL, settingsL2TTL, func(loadCtx context.Context) ([]byte, error) {
				cfg, err := loadCaptcha(loadCtx, database)
				if err != nil {
					return nil, err
				}
				return json.Marshal(cfg)
			})
			if err != nil {
				return CaptchaConfig{}, err
			}
			var cfg CaptchaConfig
			if err := json.Unmarshal(raw, &cfg); err == nil {
				return normalizeCaptchaConfig(cfg), nil
			}
		}
	}
	return loadCaptcha(ctx, q)
}

func loadCaptcha(ctx context.Context, q Reader) (CaptchaConfig, error) {
	cfg := CaptchaConfig{
		Provider:          "none",
		RecaptchaMinScore: 0.5,
	}
	var raw string
	err := q.QueryRow(ctx, "SELECT value_json FROM system_settings WHERE key=?", CaptchaKey).Scan(&raw)
	if err == sql.ErrNoRows {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return cfg, err
	}
	return normalizeCaptchaConfig(cfg), nil
}

func normalizeCaptchaConfig(cfg CaptchaConfig) CaptchaConfig {
	cfg.Provider = strings.ToLower(strings.TrimSpace(cfg.Provider))
	if !ValidCaptchaProvider(cfg.Provider) {
		cfg.Provider = "none"
	}
	cfg.SiteKey = strings.TrimSpace(cfg.SiteKey)
	cfg.RecaptchaMinScore = NormalizeCaptchaMinScore(cfg.RecaptchaMinScore)
	return cfg
}
