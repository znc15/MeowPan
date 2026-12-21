package admin

import (
	"math"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type captchaSettingsView struct {
	Provider          string           `json:"provider"`
	SiteKey           string           `json:"site_key"`
	SecretConfigured  bool             `json:"secret_configured"`
	Scenes            db.CaptchaScenes `json:"scenes"`
	RecaptchaCN       bool             `json:"recaptcha_cn"`
	RecaptchaMinScore float64          `json:"recaptcha_min_score"`
}

func captchaView(c db.CaptchaConfig) captchaSettingsView {
	return captchaSettingsView{
		Provider:          c.Provider,
		SiteKey:           c.SiteKey,
		SecretConfigured:  strings.TrimSpace(c.SecretEnc) != "",
		Scenes:            c.Scenes,
		RecaptchaCN:       c.RecaptchaCN,
		RecaptchaMinScore: db.NormalizeCaptchaMinScore(c.RecaptchaMinScore),
	}
}

func (s *Service) getCaptcha(r *http.Request) (any, error) {
	c, err := db.Captcha(r.Context(), s.db)
	if err != nil {
		return nil, err
	}
	return captchaView(c), nil
}

func (s *Service) updateCaptcha(r *http.Request) (any, error) {
	var req struct {
		Provider          string           `json:"provider"`
		SiteKey           string           `json:"site_key"`
		Secret            string           `json:"secret"`
		Scenes            db.CaptchaScenes `json:"scenes"`
		RecaptchaCN       bool             `json:"recaptcha_cn"`
		RecaptchaMinScore *float64         `json:"recaptcha_min_score"`
	}
	if err := httpwrap.DecodeJSON(r, &req); err != nil {
		return nil, err
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if !db.ValidCaptchaProvider(provider) {
		return nil, invalid("provider", "不支持的验证码平台")
	}
	siteKey := strings.TrimSpace(req.SiteKey)
	secret := strings.TrimSpace(req.Secret)
	if strings.ContainsFunc(siteKey, unicode.IsControl) || utf8.RuneCountInString(siteKey) > 512 {
		return nil, invalid("site_key", "站点密钥格式无效或超过 512 个字符")
	}
	if strings.ContainsFunc(secret, unicode.IsControl) || utf8.RuneCountInString(secret) > 1024 {
		return nil, invalid("secret", "服务端密钥格式无效或超过 1024 个字符")
	}

	minScore := 0.5
	if req.RecaptchaMinScore != nil {
		v := *req.RecaptchaMinScore
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, invalid("recaptcha_min_score", "reCAPTCHA v3 最低分数格式无效")
		}
		if v <= 0 {
			minScore = 0.5
		} else if v < 0.1 || v > 0.9 {
			return nil, invalid("recaptcha_min_score", "reCAPTCHA v3 最低分数应在 0.1 至 0.9 之间")
		} else {
			minScore = v
		}
	}

	if provider != "none" && siteKey == "" {
		return nil, invalid("site_key", "请填写站点密钥")
	}

	ctx := r.Context()
	actor := domain.PrincipalFromContext(ctx)
	var result captchaSettingsView
	err := s.mutate(r, "settings.captcha.update", "settings", db.CaptchaKey, func(tx *db.Tx) error {
		existing, err := db.Captcha(ctx, tx)
		if err != nil {
			return err
		}
		next := db.CaptchaConfig{
			Provider:          provider,
			RecaptchaCN:       req.RecaptchaCN,
			RecaptchaMinScore: minScore,
		}
		if provider != "none" {
			next.SiteKey = siteKey
			next.Scenes = req.Scenes
			if secret != "" {
				enc, err := s.cfg.Seal(secret, db.CaptchaKey)
				if err != nil {
					return err
				}
				next.SecretEnc = enc
			} else if existing.Provider == provider && strings.TrimSpace(existing.SecretEnc) != "" {
				next.SecretEnc = existing.SecretEnc
			} else {
				return invalid("secret", "请填写服务端密钥")
			}
		}
		if err := db.PutSetting(ctx, tx, db.CaptchaKey, next, actor.UserID, domain.NowUTC()); err != nil {
			return err
		}
		result = captchaView(next)
		return nil
	})
	return result, err
}
