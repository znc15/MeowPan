package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func saveTestCaptcha(t *testing.T, env *testEnv, cfg db.CaptchaConfig, plainSecret string) {
	t.Helper()
	if plainSecret != "" {
		enc, err := env.cfg.Seal(plainSecret, db.CaptchaKey)
		if err != nil {
			t.Fatalf("seal captcha secret: %v", err)
		}
		cfg.SecretEnc = enc
	}
	err := env.database.WithTx(context.Background(), func(tx *db.Tx) error {
		return db.PutSetting(context.Background(), tx, db.CaptchaKey, cfg, "usr-admin", domain.NowUTC())
	})
	if err != nil {
		t.Fatalf("put captcha setting: %v", err)
	}
}

func TestCaptchaTurnstileVerification(t *testing.T) {
	var (
		gotSecret   string
		gotResponse string
		gotRemoteIP string
		respStatus  = http.StatusOK
		respBody    = `{"success":true,"action":"login","hostname":"pan.example.test"}`
	)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotSecret = r.FormValue("secret")
		gotResponse = r.FormValue("response")
		gotRemoteIP = r.FormValue("remoteip")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(respStatus)
		_, _ = w.Write([]byte(respBody))
	}))
	defer mock.Close()

	env := newTestEnv(t, func(c *config.Config) {
		c.BaseURL = "https://pan.example.test"
	})
	env.svc.captchaEndpoints = map[string]string{"turnstile": mock.URL}
	env.svc.captchaClient = mock.Client()

	user := register(t, env, "ts-user@example.com", "TS User", "ValidPass#2026")
	saveTestCaptcha(t, env, db.CaptchaConfig{
		Provider: "turnstile",
		SiteKey:  "0x4AAAAAA_sitekey",
		Scenes:   db.CaptchaScenes{Login: true},
	}, "turnstile-secret-123")

	// Missing captcha fails closed with 400 INVALID_ARGUMENT + field_errors.captcha
	resp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireErrorCode(t, resp, domain.CodeInvalidArgument)
	requireFieldError(t, resp, "captcha")

	// Overlong token (>2048) rejected without hitting upstream
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": strings.Repeat("a", 2049)},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")

	// Valid submission succeeds and sends expected form values
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "ts-valid-token"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusOK)
	if gotSecret != "turnstile-secret-123" || gotResponse != "ts-valid-token" || gotRemoteIP != "192.168.1.10" {
		t.Fatalf("unexpected siteverify form: secret=%q response=%q ip=%q", gotSecret, gotResponse, gotRemoteIP)
	}

	// Action mismatch fails closed
	respBody = `{"success":true,"action":"register","hostname":"pan.example.test"}`
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "ts-wrong-action"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")

	// Hostname mismatch fails closed when BaseURL is non-loopback
	respBody = `{"success":true,"action":"login","hostname":"evil.attacker.test"}`
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "ts-wrong-host"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")

	// When BaseURL is loopback and SiteURL is empty, hostname check is relaxed
	env.cfg.BaseURL = "http://127.0.0.1:8080"
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "ts-loopback-ok"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusOK)

	// Non-2xx status fails closed
	respStatus = http.StatusBadGateway
	respBody = `{"success":true}`
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "ts-502"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")
}

func TestCaptchaGeeTestV4HMACVerification(t *testing.T) {
	const (
		captchaID  = "gt4-id-9988"
		captchaKey = "gt4-secret-key-xyz"
	)
	var resultState = "success"
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("captcha_id") != captchaID {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		lot := r.FormValue("lot_number")
		mac := hmac.New(sha256.New, []byte(captchaKey))
		_, _ = mac.Write([]byte(lot))
		wantSig := hex.EncodeToString(mac.Sum(nil))
		if r.FormValue("sign_token") != wantSig ||
			r.FormValue("captcha_output") == "" ||
			r.FormValue("pass_token") == "" ||
			r.FormValue("gen_time") == "" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":"fail","reason":"bad_signature"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"` + resultState + `"}`))
	}))
	defer mock.Close()

	env := newTestEnv(t, nil)
	env.svc.captchaEndpoints = map[string]string{"geetest": mock.URL}
	env.svc.captchaClient = mock.Client()

	user := register(t, env, "gt-user@example.com", "GT User", "ValidPass#2026")
	saveTestCaptcha(t, env, db.CaptchaConfig{
		Provider: "geetest",
		SiteKey:  captchaID,
		Scenes:   db.CaptchaScenes{Login: true},
	}, captchaKey)

	// Missing fields fail closed
	resp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha": map[string]any{
			"lot_number": "lot-1",
		},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")

	// Valid GeeTest v4 payload with verified HMAC passes
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha": map[string]any{
			"lot_number":     "lot-2026-abc",
			"captcha_output": "out-payload",
			"pass_token":     "pass-payload",
			"gen_time":       "1734789000",
		},
	}, nil, nil)
	requireStatus(t, resp, http.StatusOK)

	// Upstream result != "success" fails closed
	resultState = "fail"
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha": map[string]any{
			"lot_number":     "lot-2026-abc",
			"captcha_output": "out-payload",
			"pass_token":     "pass-payload",
			"gen_time":       "1734789000",
		},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")
}

func TestCaptchaRecaptchaV2V3CNMirrorAndHCaptcha(t *testing.T) {
	var (
		globalHits atomic.Int32
		cnHits     atomic.Int32
		hcapHits   atomic.Int32
		rcScore    = 0.8
		rcAction   = "login"
		rcSuccess  = true
		hcSuccess  = true
		gotHCSite  string
	)
	globalMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		globalHits.Add(1)
		_ = r.ParseForm()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": rcSuccess,
			"score":   rcScore,
			"action":  rcAction,
		})
	}))
	defer globalMock.Close()

	cnMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cnHits.Add(1)
		_ = r.ParseForm()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": rcSuccess,
			"score":   rcScore,
			"action":  rcAction,
		})
	}))
	defer cnMock.Close()

	hcMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hcapHits.Add(1)
		_ = r.ParseForm()
		gotHCSite = r.FormValue("sitekey")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": hcSuccess})
	}))
	defer hcMock.Close()

	env := newTestEnv(t, nil)
	env.svc.captchaEndpoints = map[string]string{
		"recaptcha":    globalMock.URL,
		"recaptcha_cn": cnMock.URL,
		"hcaptcha":     hcMock.URL,
	}
	env.svc.captchaClient = globalMock.Client()

	user := register(t, env, "rc-user@example.com", "RC User", "ValidPass#2026")

	// 1. reCAPTCHA v2 global endpoint
	saveTestCaptcha(t, env, db.CaptchaConfig{
		Provider:    "recaptcha",
		SiteKey:     "rc2-site",
		Scenes:      db.CaptchaScenes{Login: true},
		RecaptchaCN: false,
	}, "rc2-secret")
	resp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "rc2-tok"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusOK)
	if globalHits.Load() != 1 || cnHits.Load() != 0 {
		t.Fatalf("expected global recaptcha hit, got global=%d cn=%d", globalHits.Load(), cnHits.Load())
	}

	// 2. reCAPTCHA v3 with CN mirror + score threshold + action check
	saveTestCaptcha(t, env, db.CaptchaConfig{
		Provider:          "recaptcha_v3",
		SiteKey:           "rc3-site",
		Scenes:            db.CaptchaScenes{Login: true},
		RecaptchaCN:       true,
		RecaptchaMinScore: 0.7,
	}, "rc3-secret")
	rcScore = 0.65
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "rc3-low-score"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")
	if cnHits.Load() != 1 {
		t.Fatalf("expected CN mirror hit, got %d", cnHits.Load())
	}

	rcScore = 0.85
	rcAction = "register" // mismatch with "login"
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "rc3-wrong-action"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")

	rcAction = "login"
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "rc3-good"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusOK)

	// 3. hCaptcha sends sitekey and checks success
	saveTestCaptcha(t, env, db.CaptchaConfig{
		Provider: "hcaptcha",
		SiteKey:  "hc-site-001",
		Scenes:   db.CaptchaScenes{Login: true},
	}, "hc-secret")
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "hc-ok"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusOK)
	if hcapHits.Load() != 1 || gotHCSite != "hc-site-001" {
		t.Fatalf("hcaptcha check failed: hits=%d sitekey=%q", hcapHits.Load(), gotHCSite)
	}

	hcSuccess = false
	resp = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "hc-fail"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusBadRequest)
	requireFieldError(t, resp, "captcha")
}

func TestCaptchaFailClosedOnNetworkErrorAndNoRateLimitBurn(t *testing.T) {
	// Closed server simulates immediate network failure
	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	env := newTestEnv(t, nil)
	user := register(t, env, "neterr@example.com", "Net User", "ValidPass#2026")
	saveTestCaptcha(t, env, db.CaptchaConfig{
		Provider: "turnstile",
		SiteKey:  "site-key",
		Scenes:   db.CaptchaScenes{Login: true},
	}, "secret-key")
	env.svc.captchaEndpoints = map[string]string{"turnstile": closedURL}

	// Even more than loginRateLimit (10) failed CAPTCHA requests must fail with 400
	// and never burn the login rate-limit bucket.
	for range loginRateLimit + 2 {
		resp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"email":    user.email,
			"password": "ValidPass#2026",
			"captcha":  map[string]any{"token": "tok"},
		}, nil, nil)
		requireStatus(t, resp, http.StatusBadRequest)
		requireFieldError(t, resp, "captcha")
	}

	// Switch to healthy mock: login must succeed immediately without 429
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"action":"login"}`))
	}))
	defer okSrv.Close()
	env.svc.captchaEndpoints = map[string]string{"turnstile": okSrv.URL}
	env.svc.captchaClient = okSrv.Client()

	resp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    user.email,
		"password": "ValidPass#2026",
		"captcha":  map[string]any{"token": "good-tok"},
	}, nil, nil)
	requireStatus(t, resp, http.StatusOK)
}

func TestCaptchaHooksRegistrationAndPasswordReset(t *testing.T) {
	var verifyCalls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		verifyCalls.Add(1)
		_ = r.ParseForm()
		tok := r.FormValue("response")
		if tok == "pass-register" {
			_, _ = w.Write([]byte(`{"success":true,"action":"register"}`))
			return
		}
		if tok == "pass-reset" {
			_, _ = w.Write([]byte(`{"success":true,"action":"password_reset"}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":false}`))
	}))
	defer mock.Close()

	// 1. Fresh DB (0 users): initial admin creation skips CAPTCHA even if configured!
	freshEnv := newTestEnv(t, func(c *config.Config) {
		c.AdminPasswordExplicit = false
	})
	freshEnv.svc.captchaEndpoints = map[string]string{"turnstile": mock.URL}
	freshEnv.svc.captchaClient = mock.Client()
	saveTestCaptcha(t, freshEnv, db.CaptchaConfig{
		Provider: "turnstile",
		SiteKey:  "site-1",
		Scenes:   db.CaptchaScenes{Login: true, Register: true, PasswordReset: true},
	}, "sec-1")

	firstReg := doRequest(t, freshEnv.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email":    "first-admin@example.com",
		"name":     "First Admin",
		"password": "AdminPassword#2026",
	}, nil, nil)
	requireStatus(t, firstReg, http.StatusCreated)
	if verifyCalls.Load() != 0 {
		t.Fatalf("first admin registration must skip captcha, got %d calls", verifyCalls.Load())
	}

	// Second user registration without email verification requires CAPTCHA
	noCapReg := doRequest(t, freshEnv.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email":    "second@example.com",
		"name":     "Second",
		"password": "UserPassword#2026",
	}, nil, nil)
	requireStatus(t, noCapReg, http.StatusBadRequest)
	requireFieldError(t, noCapReg, "captcha")

	okReg := doRequest(t, freshEnv.mux, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email":    "second@example.com",
		"name":     "Second",
		"password": "UserPassword#2026",
		"captcha":  map[string]any{"token": "pass-register"},
	}, nil, nil)
	requireStatus(t, okReg, http.StatusCreated)

	// 2. Email verification enabled: Step 1 (/registration-code) requires CAPTCHA,
	// Step 3 (/register with verification_code) skips CAPTCHA!
	prEnv := newPasswordResetEnv(t, true)
	prEnv.svc.captchaEndpoints = map[string]string{"turnstile": mock.URL}
	prEnv.svc.captchaClient = mock.Client()
	saveTestCaptcha(t, prEnv.testEnv, db.CaptchaConfig{
		Provider: "turnstile",
		SiteKey:  "site-2",
		Scenes:   db.CaptchaScenes{Register: true, PasswordReset: true},
	}, "sec-2")
	if err := prEnv.database.WithTx(context.Background(), func(tx *db.Tx) error {
		return db.PutSetting(context.Background(), tx, "require_email_verification", true, "usr-admin", domain.NowUTC())
	}); err != nil {
		t.Fatal(err)
	}
	var capturedCode string
	var regMailCount atomic.Int32
	prEnv.svc.sendCode = func(_ context.Context, _ db.RegistrationPolicy, _, _, code string) error {
		regMailCount.Add(1)
		capturedCode = code
		return nil
	}

	// Step 1 without captcha -> 400 and no email sent
	codeFail := prEnv.post("/api/v1/auth/registration-code", map[string]any{"email": "wizard@example.com"}, "", "", nil)
	requireStatus(t, codeFail, http.StatusBadRequest)
	requireFieldError(t, codeFail, "captcha")
	if regMailCount.Load() != 0 {
		t.Fatalf("expected 0 registration emails before captcha, got %d", regMailCount.Load())
	}

	// Step 1 with valid captcha -> 200 and email sent
	codeOK := prEnv.post("/api/v1/auth/registration-code", map[string]any{
		"email":   "wizard@example.com",
		"captcha": map[string]any{"token": "pass-register"},
	}, "", "", nil)
	requireStatus(t, codeOK, http.StatusOK)
	if regMailCount.Load() != 1 || capturedCode == "" {
		t.Fatalf("expected 1 registration email with code, got count=%d", regMailCount.Load())
	}

	// Step 3 with verification_code and NO captcha succeeds without extra verify call
	callsBeforeStep3 := verifyCalls.Load()
	wizardReg := prEnv.post("/api/v1/auth/register", map[string]any{
		"email":             "wizard@example.com",
		"name":              "Wizard",
		"password":          "WizardPass#2026",
		"verification_code": capturedCode,
	}, "", "", nil)
	requireStatus(t, wizardReg, http.StatusCreated)
	if verifyCalls.Load() != callsBeforeStep3 {
		t.Fatalf("step 3 with email verification code should skip captcha")
	}

	// 3. Password reset request requires CAPTCHA before sending email
	resetFail := prEnv.post("/api/v1/auth/password-reset/request", map[string]any{
		"email": "wizard@example.com",
	}, "", "", nil)
	requireStatus(t, resetFail, http.StatusBadRequest)
	requireFieldError(t, resetFail, "captcha")
	if prEnv.sentCount() != 0 {
		t.Fatalf("expected 0 reset emails on failed captcha, got %d", prEnv.sentCount())
	}

	resetOK := prEnv.post("/api/v1/auth/password-reset/request", map[string]any{
		"email":   "wizard@example.com",
		"captcha": map[string]any{"token": "pass-reset"},
	}, "", "", nil)
	requireStatus(t, resetOK, http.StatusNoContent)
	if prEnv.sentCount() != 1 {
		t.Fatalf("expected 1 reset email after passing captcha, got %d", prEnv.sentCount())
	}
}
