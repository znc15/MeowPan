package admin

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func testSitePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	img.SetRGBA(0, 0, color.RGBA{R: 12, G: 96, B: 210, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func multipartSiteFile(t *testing.T, filename string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

func TestSiteAssetUploadServeDeleteAndValidation(t *testing.T) {
	env := newAdminEnv(t)
	mux := http.NewServeMux()
	authWrap := func(h http.HandlerFunc) http.Handler {
		return env.svc.authSvc.RequireAuth(env.svc.authSvc.RequireRole(domain.RoleAdmin)(h))
	}
	mux.Handle("POST /api/v1/admin/settings/assets/{slot}", authWrap(env.svc.HandleUploadSiteAsset))
	mux.Handle("DELETE /api/v1/admin/settings/assets/{slot}", authWrap(env.svc.HandleDeleteSiteAsset))
	mux.Handle("GET /api/v1/public/site-assets/{slot}", http.HandlerFunc(env.svc.HandleServeSiteAsset))
	mux.Handle("PATCH /api/v1/admin/settings", authWrap(respond(200, env.svc.updateSettings)))

	// 1. Upload safe SVG to logo_light.
	safeSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><circle cx="16" cy="16" r="14" fill="#0B57D0"/></svg>`)
	body, ct := multipartSiteFile(t, "logo.svg", safeSVG)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/settings/assets/logo_light", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("X-Test-User", "usr-admin")
	req.Header.Set("X-Test-Role", domain.RoleAdmin)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload svg status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var upResp struct {
		Data struct {
			Slot        string `json:"slot"`
			URL         string `json:"url"`
			ContentType string `json:"content_type"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &upResp); err != nil {
		t.Fatalf("decode upload resp: %v", err)
	}
	if upResp.Data.Slot != "logo_light" || upResp.Data.ContentType != "image/svg+xml" || !strings.HasPrefix(upResp.Data.URL, "/api/v1/public/site-assets/logo_light?v=") {
		t.Fatalf("unexpected upload data: %+v", upResp.Data)
	}

	// Verify system_settings was updated.
	st, err := db.Settings(t.Context(), env.db, env.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if st.SiteLogoLight != upResp.Data.URL {
		t.Fatalf("SiteLogoLight = %q, want %q", st.SiteLogoLight, upResp.Data.URL)
	}

	// 2. Public GET returns SVG with sandbox CSP + ETag + 304 support.
	getReq := httptest.NewRequest(http.MethodGet, upResp.Data.URL, nil)
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET asset status = %d, want 200", getRec.Code)
	}
	if getRec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("CSP = %q, want sandbox", getRec.Header().Get("Content-Security-Policy"))
	}
	if getRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("nosniff missing")
	}
	etag := getRec.Header().Get("ETag")
	if etag == "" || !bytes.Equal(getRec.Body.Bytes(), safeSVG) {
		t.Fatalf("unexpected served svg or missing etag %q", etag)
	}

	condReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/site-assets/logo_light", nil)
	condReq.Header.Set("If-None-Match", etag)
	condRec := httptest.NewRecorder()
	mux.ServeHTTP(condRec, condReq)
	if condRec.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d, want 304", condRec.Code)
	}

	// 3. Reject dangerous SVG with <script> or on*= handler.
	for _, bad := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><rect width="10" height="10"/></svg>`,
	} {
		b, cType := multipartSiteFile(t, "evil.svg", []byte(bad))
		r := httptest.NewRequest(http.MethodPost, "/api/v1/admin/settings/assets/logo_dark", b)
		r.Header.Set("Content-Type", cType)
		r.Header.Set("X-Test-User", "usr-admin")
		r.Header.Set("X-Test-Role", domain.RoleAdmin)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("unsafe SVG status = %d, want 400; payload=%s", w.Code, bad)
		}
	}

	// 4. Reject SVG for icon_192, accept PNG for icon_192.
	svgBody, svgCT := multipartSiteFile(t, "icon.svg", safeSVG)
	svgIconReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/settings/assets/icon_192", svgBody)
	svgIconReq.Header.Set("Content-Type", svgCT)
	svgIconReq.Header.Set("X-Test-User", "usr-admin")
	svgIconReq.Header.Set("X-Test-Role", domain.RoleAdmin)
	svgIconRec := httptest.NewRecorder()
	mux.ServeHTTP(svgIconRec, svgIconReq)
	if svgIconRec.Code != http.StatusBadRequest {
		t.Fatalf("SVG on icon_192 status = %d, want 400", svgIconRec.Code)
	}

	pngBody, pngCT := multipartSiteFile(t, "icon.png", testSitePNG(t))
	pngIconReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/settings/assets/icon_192", pngBody)
	pngIconReq.Header.Set("Content-Type", pngCT)
	pngIconReq.Header.Set("X-Test-User", "usr-admin")
	pngIconReq.Header.Set("X-Test-Role", domain.RoleAdmin)
	pngIconRec := httptest.NewRecorder()
	mux.ServeHTTP(pngIconRec, pngIconReq)
	if pngIconRec.Code != http.StatusOK {
		t.Fatalf("PNG on icon_192 status = %d, want 200; body=%s", pngIconRec.Code, pngIconRec.Body.String())
	}

	// 5. Delete asset removes row and clears setting.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/settings/assets/logo_light", nil)
	delReq.Header.Set("X-Test-User", "usr-admin")
	delReq.Header.Set("X-Test-Role", domain.RoleAdmin)
	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE asset status = %d, want 204", delRec.Code)
	}
	st, err = db.Settings(t.Context(), env.db, env.cfg)
	if err != nil || st.SiteLogoLight != "" {
		t.Fatalf("expected SiteLogoLight cleared, got %q (err=%v)", st.SiteLogoLight, err)
	}
	goneRec := httptest.NewRecorder()
	mux.ServeHTTP(goneRec, httptest.NewRequest(http.MethodGet, "/api/v1/public/site-assets/logo_light", nil))
	if goneRec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted asset status = %d, want 404", goneRec.Code)
	}

	// 6. Settings PATCH accepts new branding/SEO/email verification keys and rejects javascript: URLs.
	patchGood := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/settings", strings.NewReader(`{
		"site_url":"https://pan.mewoo.us/",
		"site_seo_title":"MeowPan Cloud",
		"site_seo_description":"Fast self-hosted drive",
		"site_seo_keywords":"cloud,drive",
		"site_footer_html":"<a href=\"https://pan.mewoo.us\">MeowPan</a>",
		"site_terms_url":"/terms",
		"site_privacy_url":"https://pan.mewoo.us/privacy",
		"require_email_verification":true
	}`))
	patchGood.Header.Set("Content-Type", "application/json")
	patchGood.Header.Set("X-Test-User", "usr-admin")
	patchGood.Header.Set("X-Test-Role", domain.RoleAdmin)
	patchGoodRec := httptest.NewRecorder()
	mux.ServeHTTP(patchGoodRec, patchGood)
	if patchGoodRec.Code != http.StatusOK {
		t.Fatalf("PATCH settings status = %d, want 200; body=%s", patchGoodRec.Code, patchGoodRec.Body.String())
	}
	st, err = db.Settings(t.Context(), env.db, env.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if st.SiteURL != "https://pan.mewoo.us" || st.SiteSEOTitle != "MeowPan Cloud" || !st.RequireEmailVerification || st.SiteTermsURL != "/terms" {
		t.Fatalf("unexpected updated settings: %+v", st)
	}

	patchBadURL := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/settings", strings.NewReader(`{"site_terms_url":"javascript:alert(1)"}`))
	patchBadURL.Header.Set("Content-Type", "application/json")
	patchBadURL.Header.Set("X-Test-User", "usr-admin")
	patchBadURL.Header.Set("X-Test-Role", domain.RoleAdmin)
	patchBadURLRec := httptest.NewRecorder()
	mux.ServeHTTP(patchBadURLRec, patchBadURL)
	if patchBadURLRec.Code != http.StatusBadRequest {
		t.Fatalf("javascript: URL status = %d, want 400", patchBadURLRec.Code)
	}
}
