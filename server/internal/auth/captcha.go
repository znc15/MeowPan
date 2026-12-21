package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

const (
	turnstileVerifyURL   = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	geetestVerifyURL     = "https://gcaptcha4.geetest.com/validate"
	recaptchaVerifyURL   = "https://www.google.com/recaptcha/api/siteverify"
	recaptchaCNVerifyURL = "https://www.recaptcha.net/recaptcha/api/siteverify"
	hcaptchaVerifyURL    = "https://api.hcaptcha.com/siteverify"

	captchaVerifyTimeout = 10 * time.Second
	maxCaptchaRespBytes  = 1 << 20
)

var defaultCaptchaHTTPClient = &http.Client{
	Timeout: captchaVerifyTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// CaptchaSubmission holds the client-side challenge proof submitted alongside
// login, registration, or password reset requests.
type CaptchaSubmission struct {
	Token         string `json:"token"`
	LotNumber     string `json:"lot_number"`
	CaptchaOutput string `json:"captcha_output"`
	PassToken     string `json:"pass_token"`
	GenTime       string `json:"gen_time"`
}

func captchaError(msg string) *domain.APIError {
	e := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, msg, false)
	e.FieldErrors = map[string]string{"captcha": msg}
	return e
}

func sceneActive(scenes db.CaptchaScenes, scene string) bool {
	switch scene {
	case "login":
		return scenes.Login
	case "register":
		return scenes.Register
	case "password_reset":
		return scenes.PasswordReset
	default:
		return false
	}
}

func (s *Service) captchaHTTPClient() *http.Client {
	if s != nil && s.captchaClient != nil {
		return s.captchaClient
	}
	return defaultCaptchaHTTPClient
}

func (s *Service) captchaEndpoint(key, fallback string) string {
	if s != nil && s.captchaEndpoints != nil {
		if override := strings.TrimSpace(s.captchaEndpoints[key]); override != "" {
			return override
		}
	}
	return fallback
}

func isLoopbackHost(host string) bool {
	h := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func (s *Service) expectedCaptchaHost(ctx context.Context) string {
	candidates := make([]string, 0, 2)
	if s.cfg != nil && strings.TrimSpace(s.cfg.BaseURL) != "" {
		candidates = append(candidates, s.cfg.BaseURL)
	}
	if s.database != nil {
		if st, err := db.Settings(ctx, s.database, s.cfg); err == nil && strings.TrimSpace(st.SiteURL) != "" {
			candidates = append(candidates, st.SiteURL)
		}
	}
	for _, raw := range candidates {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		h := strings.TrimSpace(u.Hostname())
		if h != "" && !isLoopbackHost(h) {
			return h
		}
	}
	return ""
}

func (s *Service) postCaptchaForm(ctx context.Context, endpoint string, form url.Values, requireExact200 bool, out any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := s.captchaHTTPClient().Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()

	if requireExact200 {
		if resp.StatusCode != http.StatusOK {
			return false
		}
	} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCaptchaRespBytes))
	if err != nil {
		return false
	}
	return json.Unmarshal(raw, out) == nil
}

func (s *Service) verifyCaptcha(ctx context.Context, r *http.Request, scene string, sub *CaptchaSubmission) *domain.APIError {
	if s == nil || s.database == nil {
		return nil
	}
	c, err := db.Captcha(ctx, s.database)
	if err != nil {
		return captchaError("人机验证配置读取失败，请重试")
	}
	if !db.ValidCaptchaProvider(c.Provider) || c.Provider == "none" || !sceneActive(c.Scenes, scene) || strings.TrimSpace(c.SiteKey) == "" || strings.TrimSpace(c.SecretEnc) == "" {
		return nil
	}
	if sub == nil {
		return captchaError("请先完成人机验证")
	}
	secret, err := s.cfg.OpenSecret(c.SecretEnc, db.CaptchaKey)
	if err != nil || strings.TrimSpace(secret) == "" {
		return captchaError("人机验证服务暂不可用，请联系管理员")
	}

	remoteIP := clientIP(r)
	verifyCtx, cancel := context.WithTimeout(ctx, captchaVerifyTimeout)
	defer cancel()

	switch c.Provider {
	case "turnstile":
		token := strings.TrimSpace(sub.Token)
		if len(token) == 0 || len(token) > 2048 {
			return captchaError("请先完成人机验证")
		}
		form := url.Values{
			"secret":   {secret},
			"response": {token},
		}
		if remoteIP != "" {
			form.Set("remoteip", remoteIP)
		}
		var result struct {
			Success  bool   `json:"success"`
			Action   string `json:"action"`
			Hostname string `json:"hostname"`
		}
		if !s.postCaptchaForm(verifyCtx, s.captchaEndpoint("turnstile", turnstileVerifyURL), form, false, &result) {
			return captchaError("人机验证失败，请重试")
		}
		if !result.Success {
			return captchaError("人机验证未通过，请重试")
		}
		if result.Action != "" && result.Action != scene {
			return captchaError("人机验证场景不匹配，请重试")
		}
		if expectedHost := s.expectedCaptchaHost(ctx); expectedHost != "" && result.Hostname != "" && !strings.EqualFold(result.Hostname, expectedHost) {
			return captchaError("人机验证域名不匹配，请重试")
		}
		return nil

	case "geetest":
		lotNumber := strings.TrimSpace(sub.LotNumber)
		captchaOutput := strings.TrimSpace(sub.CaptchaOutput)
		passToken := strings.TrimSpace(sub.PassToken)
		genTime := strings.TrimSpace(sub.GenTime)
		if lotNumber == "" || captchaOutput == "" || passToken == "" || genTime == "" ||
			len(lotNumber) > 4096 || len(captchaOutput) > 4096 || len(passToken) > 4096 || len(genTime) > 128 {
			return captchaError("请先完成人机验证")
		}
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(lotNumber))
		signToken := hex.EncodeToString(mac.Sum(nil))

		endpoint := s.captchaEndpoint("geetest", geetestVerifyURL)
		sep := "?"
		if strings.Contains(endpoint, "?") {
			sep = "&"
		}
		targetURL := endpoint + sep + "captcha_id=" + url.QueryEscape(c.SiteKey)
		form := url.Values{
			"lot_number":     {lotNumber},
			"captcha_output": {captchaOutput},
			"pass_token":     {passToken},
			"gen_time":       {genTime},
			"sign_token":     {signToken},
		}
		var result struct {
			Result string `json:"result"`
		}
		if !s.postCaptchaForm(verifyCtx, targetURL, form, true, &result) || result.Result != "success" {
			return captchaError("人机验证未通过，请重试")
		}
		return nil

	case "recaptcha", "recaptcha_v3":
		token := strings.TrimSpace(sub.Token)
		if len(token) == 0 || len(token) > 4096 {
			return captchaError("请先完成人机验证")
		}
		endpoint := s.captchaEndpoint("recaptcha", recaptchaVerifyURL)
		if c.RecaptchaCN {
			endpoint = s.captchaEndpoint("recaptcha_cn", recaptchaCNVerifyURL)
		}
		form := url.Values{
			"secret":   {secret},
			"response": {token},
		}
		if remoteIP != "" {
			form.Set("remoteip", remoteIP)
		}
		var result struct {
			Success bool    `json:"success"`
			Score   float64 `json:"score"`
			Action  string  `json:"action"`
		}
		if !s.postCaptchaForm(verifyCtx, endpoint, form, false, &result) || !result.Success {
			return captchaError("人机验证未通过，请重试")
		}
		if c.Provider == "recaptcha_v3" {
			minScore := db.NormalizeCaptchaMinScore(c.RecaptchaMinScore)
			if result.Score < minScore {
				return captchaError("人机验证风险评分未通过，请重试")
			}
			if result.Action != "" && result.Action != scene {
				return captchaError("人机验证场景不匹配，请重试")
			}
		}
		return nil

	case "hcaptcha":
		token := strings.TrimSpace(sub.Token)
		if len(token) == 0 || len(token) > 4096 {
			return captchaError("请先完成人机验证")
		}
		form := url.Values{
			"secret":   {secret},
			"response": {token},
			"sitekey":  {c.SiteKey},
		}
		if remoteIP != "" {
			form.Set("remoteip", remoteIP)
		}
		var result struct {
			Success bool `json:"success"`
		}
		if !s.postCaptchaForm(verifyCtx, s.captchaEndpoint("hcaptcha", hcaptchaVerifyURL), form, false, &result) || !result.Success {
			return captchaError("人机验证未通过，请重试")
		}
		return nil

	default:
		return captchaError("人机验证配置无效，请联系管理员")
	}
}
