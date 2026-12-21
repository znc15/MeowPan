package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func makeTestAvatarPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestUserAvatarUploadServeETagAndDelete(t *testing.T) {
	env := newTestEnv(t, nil)
	user := register(t, env, "avatar-user@example.com", "Avatar User", "password123")

	// 1. Multipart upload of a rectangular PNG -> center-cropped 256x256 JPEG.
	pngBytes := makeTestAvatarPNG(t, 400, 200, color.RGBA{R: 30, G: 140, B: 220, A: 255})
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(pngBytes); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/me/avatar", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-CSRF-Token", user.csrf)
	req.AddCookie(user.cookie)
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("avatar upload status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var uploadResp struct {
		Data domain.User `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uploadResp); err != nil {
		t.Fatalf("decode upload resp: %v", err)
	}
	expectedPrefix := "/api/v1/avatars/" + user.id + "?v="
	if !strings.HasPrefix(uploadResp.Data.AvatarURL, expectedPrefix) {
		t.Fatalf("avatar_url = %q, want prefix %q", uploadResp.Data.AvatarURL, expectedPrefix)
	}

	// 2. Serve public avatar, check headers & 256x256 JPEG dimensions.
	getReq := httptest.NewRequest(http.MethodGet, uploadResp.Data.AvatarURL, nil)
	getRec := httptest.NewRecorder()
	env.mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET avatar status = %d, want 200", getRec.Code)
	}
	if ct := getRec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("Content-Type = %q, want image/jpeg", ct)
	}
	if cc := getRec.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	if nosniff := getRec.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", nosniff)
	}
	etag := getRec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag header")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(getRec.Body.Bytes()))
	if err != nil || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("served avatar dims = %dx%d (err=%v), want 256x256", cfg.Width, cfg.Height, err)
	}

	// 3. Conditional GET with If-None-Match -> 304.
	condReq := httptest.NewRequest(http.MethodGet, "/api/v1/avatars/"+user.id, nil)
	condReq.Header.Set("If-None-Match", etag)
	condRec := httptest.NewRecorder()
	env.mux.ServeHTTP(condRec, condReq)
	if condRec.Code != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", condRec.Code)
	}

	// 4. Reject non-image payload.
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/me/avatar", strings.NewReader("not an image"))
	badReq.Header.Set("Content-Type", "application/octet-stream")
	badReq.Header.Set("X-CSRF-Token", user.csrf)
	badReq.AddCookie(user.cookie)
	badRec := httptest.NewRecorder()
	env.mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid image status = %d, want 400", badRec.Code)
	}

	// 5. Verify audit record exists.
	var auditCount int
	if err := env.database.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action = 'auth.avatar_update' AND actor_id = ?`, user.id).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("expected 1 auth.avatar_update audit row, got %d (err=%v)", auditCount, err)
	}

	// 6. Delete avatar clears users.avatar_url and makes GET return 404.
	delResp := doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/me/avatar", nil, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf})
	requireStatus(t, delResp, http.StatusOK)
	if got, _ := dataMap(t, delResp)["avatar_url"].(string); got != "" {
		t.Fatalf("expected empty avatar_url after delete, got %q", got)
	}
	afterDelReq := httptest.NewRequest(http.MethodGet, "/api/v1/avatars/"+user.id, nil)
	afterDelRec := httptest.NewRecorder()
	env.mux.ServeHTTP(afterDelRec, afterDelReq)
	if afterDelRec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted avatar status = %d, want 404", afterDelRec.Code)
	}
}

func TestGuidedRegistrationEmailVerificationFlow(t *testing.T) {
	env := newTestEnv(t, nil)
	ctx := context.Background()

	// Existing user triggers 409 NAME_CONFLICT before sending code.
	existing := register(t, env, "taken@example.com", "Taken", "password123")
	conflict := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/registration-code", map[string]string{"email": existing.email}, nil, nil)
	requireStatus(t, conflict, http.StatusConflict)
	requireErrorCode(t, conflict, domain.CodeNameConflict)

	// Without require_email_verification or domain restriction: returns 200 {required:false, sent:false}.
	reqNotNeeded := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/registration-code", map[string]string{"email": "free@example.com"}, nil, nil)
	requireStatus(t, reqNotNeeded, http.StatusOK)
	if data := dataMap(t, reqNotNeeded); data["required"] != false || data["sent"] != false {
		t.Fatalf("unexpected not-required payload: %v", data)
	}
	if required, smtpReady := env.svc.EmailVerificationRequired(ctx); required || smtpReady {
		t.Fatalf("EmailVerificationRequired = (%v, %v), want (false, false)", required, smtpReady)
	}

	// Enable standalone require_email_verification + configure SMTP.
	encPwd, err := env.cfg.Seal("smtp-pass", db.RegistrationKey)
	if err != nil {
		t.Fatal(err)
	}
	err = env.database.WithTx(ctx, func(tx *db.Tx) error {
		if err := db.PutSetting(ctx, tx, "require_email_verification", true, "usr-admin", domain.NowUTC()); err != nil {
			return err
		}
		return db.PutSetting(ctx, tx, db.RegistrationKey, db.RegistrationConfig{
			RegistrationPolicy: db.RegistrationPolicy{
				Allow:    []string{},
				Deny:     []string{},
				Host:     "smtp.example.test",
				Port:     587,
				From:     "noreply@example.test",
				Username: "mailer",
			},
			PasswordEnc: encPwd,
		}, "usr-admin", domain.NowUTC())
	})
	if err != nil {
		t.Fatal(err)
	}
	if required, smtpReady := env.svc.EmailVerificationRequired(ctx); !required || !smtpReady {
		t.Fatalf("EmailVerificationRequired = (%v, %v), want (true, true)", required, smtpReady)
	}

	var sentCode string
	env.svc.sendCode = func(_ context.Context, _ db.RegistrationPolicy, _, email, code string) error {
		sentCode = code
		return nil
	}

	sendResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/registration-code", map[string]string{"email": "newbie@example.com"}, nil, nil)
	requireStatus(t, sendResp, http.StatusOK)
	sendData := dataMap(t, sendResp)
	if sendData["required"] != true || sendData["sent"] != true || sendData["expires_in_seconds"] != float64(600) {
		t.Fatalf("unexpected registration-code response: %v", sendData)
	}
	if len(sentCode) != 6 {
		t.Fatalf("expected 6-digit code, got %q", sentCode)
	}

	// Wrong code fails verify.
	badVerify := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/registration-code/verify", map[string]string{
		"email": "newbie@example.com",
		"code":  "000000",
	}, nil, nil)
	if sentCode == "000000" {
		badVerify = doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/registration-code/verify", map[string]string{
			"email": "newbie@example.com",
			"code":  "999999",
		}, nil, nil)
	}
	requireStatus(t, badVerify, http.StatusBadRequest)
	requireErrorCode(t, badVerify, domain.CodeInvalidArgument)

	// Valid code verifies WITHOUT consuming it.
	okVerify := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/registration-code/verify", map[string]string{
		"email": "newbie@example.com",
		"code":  sentCode,
	}, nil, nil)
	requireStatus(t, okVerify, http.StatusOK)
	if dataMap(t, okVerify)["verified"] != true {
		t.Fatalf("expected verified=true, got %v", okVerify.body)
	}

	// Step 3 /auth/register still validates and consumes the verified code.
	regResp := doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/register", map[string]string{
		"email":             "newbie@example.com",
		"name":              "Newbie",
		"password":          "password123",
		"verification_code": sentCode,
	}, nil, nil)
	requireStatus(t, regResp, http.StatusCreated)
}

func TestPasswordResetSiteURLFallbackAndSixDigitCodeFlow(t *testing.T) {
	env := newPasswordResetEnv(t, true)
	ctx := context.Background()
	user := register(t, env.testEnv, "code-reset@example.com", "Code User", "old-pass-123")

	// Empty cfg.BaseURL falls back to SiteURL in db.Settings.
	env.cfg.BaseURL = ""
	if env.svc.PasswordResetEnabled(ctx) {
		t.Fatal("expected disabled when both cfg.BaseURL and SiteURL are empty")
	}
	err := env.database.WithTx(ctx, func(tx *db.Tx) error {
		return db.PutSetting(ctx, tx, "site_url", "https://site.example.test", "usr-admin", domain.NowUTC())
	})
	if err != nil {
		t.Fatal(err)
	}
	if !env.svc.PasswordResetEnabled(ctx) {
		t.Fatal("expected enabled via SiteURL fallback")
	}

	var capturedCode string
	var capturedURL string
	env.svc.sendReset = func(sendCtx context.Context, _ db.RegistrationPolicy, _, _, resetURL string) error {
		capturedCode = resetCodeFromContext(sendCtx)
		capturedURL = resetURL
		return nil
	}

	reqResp := env.post("/api/v1/auth/password-reset/request", map[string]string{"email": user.email}, "198.51.100.88:1000", "", nil)
	requireStatus(t, reqResp, http.StatusNoContent)
	if !strings.HasPrefix(capturedURL, "https://site.example.test/login#reset=") {
		t.Fatalf("unexpected fallback reset URL: %q", capturedURL)
	}
	if len(capturedCode) != 6 {
		t.Fatalf("expected 6-digit reset code, got %q", capturedCode)
	}

	// Wrong code rejected.
	wrongCode := "000000"
	if capturedCode == wrongCode {
		wrongCode = "999999"
	}
	badResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{
		"email":        user.email,
		"code":         wrongCode,
		"new_password": "new-pass-456",
	}, "198.51.100.88:1001", "", nil)
	requireStatus(t, badResp, http.StatusBadRequest)
	requireFieldError(t, badResp, "code")

	// Correct email + 6-digit code + new_password succeeds and revokes sessions.
	okResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{
		"email":        user.email,
		"code":         capturedCode,
		"new_password": "new-pass-456",
	}, "198.51.100.88:1002", "", nil)
	requireStatus(t, okResp, http.StatusNoContent)

	// Old session revoked and replay fails.
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{user.cookie}, nil), http.StatusUnauthorized)
	replayResp := env.post("/api/v1/auth/password-reset/confirm", map[string]string{
		"email":        user.email,
		"code":         capturedCode,
		"new_password": "another-pass-789",
	}, "198.51.100.88:1003", "", nil)
	requireStatus(t, replayResp, http.StatusBadRequest)

	// New password logs in.
	loginResp, _ := login(t, env.testEnv, user.email, "new-pass-456", false)
	requireStatus(t, loginResp, http.StatusOK)
}
