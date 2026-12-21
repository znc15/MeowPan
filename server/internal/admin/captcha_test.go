package admin

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func TestAdminCaptchaSettingsCRUDAndCacheInvalidation(t *testing.T) {
	env := newAdminEnv(t)
	c, err := cache.New(cache.Options{L1MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("init cache: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	env.db.UseCache(c)

	// Role separation: non-admin cannot read or update CAPTCHA settings.
	if rec := env.do(http.MethodGet, "/api/v1/admin/settings/captcha", nil, "op-1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator get captcha expected 403 got %d", rec.Code)
	}
	if rec := env.do(http.MethodPut, "/api/v1/admin/settings/captcha", []byte(`{"provider":"none"}`), "usr-normal", domain.RoleUser); rec.Code != http.StatusForbidden {
		t.Fatalf("user put captcha expected 403 got %d", rec.Code)
	}

	// Default GET returns none / unconfigured / 0.5 score.
	rec := env.do(http.MethodGet, "/api/v1/admin/settings/captcha", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("get default captcha: %d %s", rec.Code, rec.Body.String())
	}
	var view captchaSettingsView
	decodeData(t, rec, &view)
	if view.Provider != "none" || view.SiteKey != "" || view.SecretConfigured || view.Scenes.Login || view.Scenes.Register || view.Scenes.PasswordReset || view.RecaptchaMinScore != 0.5 {
		t.Fatalf("unexpected default captcha view: %+v", view)
	}

	// Prime cache with default config.
	if cached, err := db.Captcha(context.Background(), env.db); err != nil || cached.Provider != "none" {
		t.Fatalf("prime cache failed: %+v err=%v", cached, err)
	}

	// Validation errors.
	for _, bad := range []struct {
		body  string
		field string
	}{
		{`{"provider":"unknown","site_key":"k","secret":"s"}`, "provider"},
		{`{"provider":"turnstile","site_key":"   ","secret":"s"}`, "site_key"},
		{`{"provider":"turnstile","site_key":"` + strings.Repeat("a", 513) + `","secret":"s"}`, "site_key"},
		{`{"provider":"turnstile","site_key":"site-1"}`, "secret"},
		{`{"provider":"recaptcha_v3","site_key":"site-1","secret":"s","recaptcha_min_score":0.05}`, "recaptcha_min_score"},
		{`{"provider":"recaptcha_v3","site_key":"site-1","secret":"s","recaptcha_min_score":0.95}`, "recaptcha_min_score"},
	} {
		rec = env.do(http.MethodPut, "/api/v1/admin/settings/captcha", []byte(bad.body), "usr-admin", domain.RoleAdmin)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d %s", bad.body, rec.Code, rec.Body.String())
		}
		apiErr := decodeErr(t, rec)
		if apiErr.FieldErrors[bad.field] == "" {
			t.Fatalf("expected field_errors[%s] for %s, got %+v", bad.field, bad.body, apiErr.FieldErrors)
		}
	}

	// Save Turnstile configuration.
	const plainSecret = "0x4AAAAAA_SUPER_SECRET_TURNSTILE"
	rec = env.do(http.MethodPut, "/api/v1/admin/settings/captcha", []byte(`{
		"provider":"turnstile",
		"site_key":"0x4AAAAAA_SITE",
		"secret":"`+plainSecret+`",
		"scenes":{"login":true,"register":true,"password_reset":false},
		"recaptcha_min_score":0
	}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("save turnstile: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), plainSecret) || strings.Contains(rec.Body.String(), "secret_enc") {
		t.Fatalf("response leaked secret material: %s", rec.Body.String())
	}
	decodeData(t, rec, &view)
	if view.Provider != "turnstile" || view.SiteKey != "0x4AAAAAA_SITE" || !view.SecretConfigured ||
		!view.Scenes.Login || !view.Scenes.Register || view.Scenes.PasswordReset || view.RecaptchaMinScore != 0.5 {
		t.Fatalf("unexpected saved view: %+v", view)
	}

	// Cache was invalidated on commit: db.Captcha immediately reflects Turnstile.
	stored, err := db.Captcha(context.Background(), env.db)
	if err != nil || stored.Provider != "turnstile" || stored.SecretEnc == "" || strings.Contains(stored.SecretEnc, plainSecret) {
		t.Fatalf("cached captcha not updated or leaked plaintext: %+v err=%v", stored, err)
	}
	opened, err := env.cfg.OpenSecret(stored.SecretEnc, db.CaptchaKey)
	if err != nil || opened != plainSecret {
		t.Fatalf("failed to decrypt stored secret: err=%v", err)
	}

	// Raw DB row must not store plaintext secret and audit log must be recorded.
	var rawJSON string
	if err := env.db.QueryRow(context.Background(), `SELECT value_json FROM system_settings WHERE key=?`, db.CaptchaKey).Scan(&rawJSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rawJSON, plainSecret) {
		t.Fatalf("system_settings leaked plaintext secret: %s", rawJSON)
	}
	var auditCount int
	if err := env.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action='admin.settings.captcha.update' AND target_id=?`, db.CaptchaKey).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("expected 1 audit log row, got %d", auditCount)
	}

	// Keeping the same provider without sending a new secret retains the existing secret.
	rec = env.do(http.MethodPut, "/api/v1/admin/settings/captcha", []byte(`{
		"provider":"turnstile",
		"site_key":"0x4AAAAAA_SITE_V2",
		"scenes":{"login":true,"register":true,"password_reset":true}
	}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("keep secret update: %d %s", rec.Code, rec.Body.String())
	}
	decodeData(t, rec, &view)
	if view.SiteKey != "0x4AAAAAA_SITE_V2" || !view.SecretConfigured || !view.Scenes.PasswordReset {
		t.Fatalf("keep secret view mismatch: %+v", view)
	}
	stored2, err := db.Captcha(context.Background(), env.db)
	if err != nil || stored2.SecretEnc != stored.SecretEnc {
		t.Fatalf("expected existing encrypted secret to be preserved")
	}

	// Switching to a DIFFERENT provider without a new secret MUST fail!
	rec = env.do(http.MethodPut, "/api/v1/admin/settings/captcha", []byte(`{
		"provider":"hcaptcha",
		"site_key":"hc-site",
		"scenes":{"login":true}
	}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("switching provider without secret expected 400 got %d %s", rec.Code, rec.Body.String())
	}
	if decodeErr(t, rec).FieldErrors["secret"] == "" {
		t.Fatalf("expected field_errors.secret on provider switch")
	}

	// Switching to recaptcha_v3 with a new secret, CN mirror, and score 0.7 succeeds.
	rec = env.do(http.MethodPut, "/api/v1/admin/settings/captcha", []byte(`{
		"provider":"recaptcha_v3",
		"site_key":"rc3-site",
		"secret":"rc3-new-secret",
		"scenes":{"login":true,"register":false,"password_reset":true},
		"recaptcha_cn":true,
		"recaptcha_min_score":0.7
	}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("switch to recaptcha_v3: %d %s", rec.Code, rec.Body.String())
	}
	decodeData(t, rec, &view)
	if view.Provider != "recaptcha_v3" || !view.RecaptchaCN || view.RecaptchaMinScore != 0.7 || !view.SecretConfigured {
		t.Fatalf("recaptcha_v3 view mismatch: %+v", view)
	}

	// PublicCaptcha sanitizes active config vs none.
	pub := db.PublicCaptcha(db.CaptchaConfig{
		Provider:    "recaptcha_v3",
		SiteKey:     "rc3-site",
		SecretEnc:   "v1:enc",
		Scenes:      db.CaptchaScenes{Login: true, PasswordReset: true},
		RecaptchaCN: true,
	})
	if pub.Provider != "recaptcha_v3" || pub.SiteKey != "rc3-site" || !pub.Scenes.Login || !pub.RecaptchaCN {
		t.Fatalf("unexpected public captcha: %+v", pub)
	}
	pubMissingSecret := db.PublicCaptcha(db.CaptchaConfig{
		Provider: "turnstile",
		SiteKey:  "site",
		Scenes:   db.CaptchaScenes{Login: true},
	})
	if pubMissingSecret.Provider != "none" || pubMissingSecret.SiteKey != "" || pubMissingSecret.Scenes.Login {
		t.Fatalf("incomplete captcha must collapse to none: %+v", pubMissingSecret)
	}

	// Disabling CAPTCHA clears secret & scenes.
	rec = env.do(http.MethodPut, "/api/v1/admin/settings/captcha", []byte(`{
		"provider":"none",
		"scenes":{"login":true}
	}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable captcha: %d %s", rec.Code, rec.Body.String())
	}
	decodeData(t, rec, &view)
	if view.Provider != "none" || view.SiteKey != "" || view.SecretConfigured || view.Scenes.Login {
		t.Fatalf("disabled captcha view mismatch: %+v", view)
	}
}
