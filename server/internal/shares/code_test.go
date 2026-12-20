package shares

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func assertNoStore(t *testing.T, resp testResponse) {
	t.Helper()
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control=no-store, got %q", cc)
	}
}

func TestShareCodeRevealResetLegacyAndSecurity(t *testing.T) {
	h := newSharesHarness(t)
	h.insertFolder("dir", "usr-a", "root", "Projects")
	h.insertFile("file-1", "usr-a", "dir", "plan.txt", "text/plain", "plan-body")
	h.insertFile("file-2", "usr-a", "root", "notes.txt", "text/plain", "notes-body")

	// 1. Auto-generated code on creation can be retrieved on demand by owner session.
	sh := h.createShare("usr-a", `{"node_id":"file-1","auto_password":true}`)
	if sh.ExtractCode == "" || !sh.HasPassword {
		t.Fatalf("expected extract code on creation: %+v", sh)
	}

	codePath := "/api/v1/shares/" + sh.ID + "/code"
	resp := expect(t, h.do("GET", codePath, "usr-a", ""), http.StatusOK)
	assertNoStore(t, resp)
	got := decodeData[shareCodeDTO](t, resp)
	if !got.Available || !got.HasPassword || got.ID != sh.ID || got.ExtractCode != sh.ExtractCode || got.Reason != "" {
		t.Fatalf("unexpected share code response: %+v", got)
	}

	// Normal endpoints must NEVER return extract_code or password_enc.
	var pwHash, pwEnc string
	if err := h.db.QueryRow(context.Background(), `SELECT password_hash, password_enc FROM shares WHERE id=?`, sh.ID).Scan(&pwHash, &pwEnc); err != nil {
		t.Fatalf("query db: %v", err)
	}
	if pwEnc == "" || strings.Contains(pwEnc, sh.ExtractCode) {
		t.Fatalf("password_enc must be sealed ciphertext")
	}
	for _, check := range []struct {
		method, path, user string
	}{
		{"GET", "/api/v1/shares", "usr-a"},
		{"GET", "/api/v1/shares?page=1&limit=10", "usr-a"},
		{"GET", "/api/v1/shares/" + sh.ID + "/access", "usr-a"},
		{"GET", "/api/v1/public/shares/" + sh.Token, ""},
	} {
		r := expect(t, h.do(check.method, check.path, check.user, ""), http.StatusOK)
		body := string(r.Body)
		if strings.Contains(body, sh.ExtractCode) || strings.Contains(body, pwEnc) || strings.Contains(body, pwHash) {
			t.Fatalf("%s %s leaked secret material", check.method, check.path)
		}
	}

	// Guest unlock works with the revealed code and unlocked payload still never leaks extract_code.
	unlockResp := expect(t, h.do("POST", "/api/v1/public/shares/"+sh.Token+"/unlock", "", fmt.Sprintf(`{"code":%q}`, got.ExtractCode)), http.StatusOK)
	if strings.Contains(string(unlockResp.Body), got.ExtractCode) {
		t.Fatalf("unlock response leaked extract_code")
	}

	// Audit log recorded share.view_code without logging plaintext code.
	var auditDetails string
	if err := h.db.QueryRow(context.Background(), `SELECT details_json FROM audit_logs WHERE action='share.view_code' AND target_id=? ORDER BY id DESC LIMIT 1`, sh.ID).Scan(&auditDetails); err != nil {
		t.Fatalf("missing share.view_code audit: %v", err)
	}
	if strings.Contains(auditDetails, sh.ExtractCode) || strings.Contains(auditDetails, pwEnc) {
		t.Fatalf("audit log leaked extract code: %s", auditDetails)
	}

	// 2. Access control: unauthenticated, other user, non-owner admin, and API tokens are rejected.
	r401 := expect(t, h.do("GET", codePath, "", ""), http.StatusUnauthorized)
	assertNoStore(t, r401)
	r404Other := expect(t, h.do("GET", codePath, "usr-b", ""), http.StatusNotFound)
	assertNoStore(t, r404Other)
	r404Admin := expect(t, h.do("GET", codePath, "usr-b", "", map[string]string{"X-Test-Role": domain.RoleAdmin}), http.StatusNotFound)
	assertNoStore(t, r404Admin)
	for _, scope := range []string{"read", "write", "folder_list", "folder_read"} {
		r403 := expect(t, h.do("GET", codePath, "usr-a", "", map[string]string{"X-Test-Token-Scope": scope}), http.StatusForbidden)
		assertNoStore(t, r403)
		if strings.Contains(string(r403.Body), sh.ExtractCode) {
			t.Fatalf("token scope %s leaked code", scope)
		}
	}

	// 3. Reset code (custom & auto) updates both hash and ciphertext; reveal returns latest code,
	// while normal list & public endpoints remain isolated and never return the updated code.
	assertListIsolated := func(code string) {
		t.Helper()
		var curHash, curEnc string
		if err := h.db.QueryRow(context.Background(), `SELECT password_hash, password_enc FROM shares WHERE id=?`, sh.ID).Scan(&curHash, &curEnc); err != nil {
			t.Fatalf("query db for list isolation: %v", err)
		}
		for _, path := range []string{
			"/api/v1/shares",
			"/api/v1/shares?page=1&limit=10",
			"/api/v1/shares/" + sh.ID + "/access",
			"/api/v1/public/shares/" + sh.Token,
		} {
			user := "usr-a"
			if strings.HasPrefix(path, "/api/v1/public/") {
				user = ""
			}
			r := expect(t, h.do("GET", path, user, ""), http.StatusOK)
			body := string(r.Body)
			if strings.Contains(body, code) || (curEnc != "" && strings.Contains(body, curEnc)) || strings.Contains(body, curHash) {
				t.Fatalf("GET %s leaked secret after update", path)
			}
		}
	}
	resetCustom := expect(t, h.do("POST", "/api/v1/shares/"+sh.ID+"/reset-code", "usr-a", `{"password":"  Custom99  "}`), http.StatusOK)
	assertNoStore(t, resetCustom)
	if decodeData[domain.ShareDTO](t, resetCustom).ExtractCode != "Custom99" {
		t.Fatalf("unexpected custom reset code")
	}
	assertListIsolated("Custom99")
	got = decodeData[shareCodeDTO](t, expect(t, h.do("GET", codePath, "usr-a", ""), http.StatusOK))
	if !got.Available || got.ExtractCode != "Custom99" {
		t.Fatalf("expected updated custom code, got %+v", got)
	}
	expect(t, h.do("POST", "/api/v1/public/shares/"+sh.Token+"/unlock", "", fmt.Sprintf(`{"code":%q}`, sh.ExtractCode)), http.StatusForbidden)
	expect(t, h.do("POST", "/api/v1/public/shares/"+sh.Token+"/unlock", "", `{"code":"Custom99"}`), http.StatusOK)

	resetAuto := expect(t, h.do("POST", "/api/v1/shares/"+sh.ID+"/reset-code", "usr-a", ""), http.StatusOK)
	autoCode := decodeData[domain.ShareDTO](t, resetAuto).ExtractCode
	assertListIsolated(autoCode)
	got = decodeData[shareCodeDTO](t, expect(t, h.do("GET", codePath, "usr-a", ""), http.StatusOK))
	if !got.Available || got.ExtractCode != autoCode || autoCode == "Custom99" {
		t.Fatalf("expected new generated code, got %+v", got)
	}

	// 4. Legacy share without readable ciphertext keeps old access working and does not auto-modify DB.
	var hashBefore string
	var verBefore int
	execute(h, `UPDATE shares SET password_enc='' WHERE id=?`, sh.ID)
	if err := h.db.QueryRow(context.Background(), `SELECT password_hash, auth_version FROM shares WHERE id=?`, sh.ID).Scan(&hashBefore, &verBefore); err != nil {
		t.Fatalf("read legacy share: %v", err)
	}
	// Old code still unlocks.
	expect(t, h.do("POST", "/api/v1/public/shares/"+sh.Token+"/unlock", "", fmt.Sprintf(`{"code":%q}`, autoCode)), http.StatusOK)
	legacyResp := expect(t, h.do("GET", codePath, "usr-a", ""), http.StatusOK)
	assertNoStore(t, legacyResp)
	legacy := decodeData[shareCodeDTO](t, legacyResp)
	if legacy.Available || !legacy.HasPassword || legacy.ExtractCode != "" || legacy.Reason != "unavailable" {
		t.Fatalf("expected unavailable legacy response, got %+v", legacy)
	}
	var hashAfter, encAfter string
	var verAfter int
	if err := h.db.QueryRow(context.Background(), `SELECT password_hash, password_enc, auth_version FROM shares WHERE id=?`, sh.ID).Scan(&hashAfter, &encAfter, &verAfter); err != nil {
		t.Fatalf("re-read legacy share: %v", err)
	}
	if hashAfter != hashBefore || encAfter != "" || verAfter != verBefore {
		t.Fatalf("legacy share was modified on read: hash=%v enc=%q ver=%d->%d", hashAfter == hashBefore, encAfter, verBefore, verAfter)
	}
	// Explicit reset makes the legacy share viewable again.
	resetLegacy := expect(t, h.do("POST", "/api/v1/shares/"+sh.ID+"/reset-code", "usr-a", `{"password":"Fresh2026"}`), http.StatusOK)
	if decodeData[domain.ShareDTO](t, resetLegacy).ExtractCode != "Fresh2026" {
		t.Fatalf("legacy reset failed")
	}
	assertListIsolated("Fresh2026")
	got = decodeData[shareCodeDTO](t, expect(t, h.do("GET", codePath, "usr-a", ""), http.StatusOK))
	if !got.Available || got.ExtractCode != "Fresh2026" {
		t.Fatalf("expected readable code after legacy reset, got %+v", got)
	}
	expect(t, h.do("POST", "/api/v1/public/shares/"+sh.Token+"/unlock", "", fmt.Sprintf(`{"code":%q}`, autoCode)), http.StatusForbidden)
	expect(t, h.do("POST", "/api/v1/public/shares/"+sh.Token+"/unlock", "", `{"code":"Fresh2026"}`), http.StatusOK)

	// 5. Corrupted or mismatched ciphertext fails closed as unavailable (never 500, never wrong code).
	execute(h, `UPDATE shares SET password_enc='v1:not-valid-ciphertext' WHERE id=?`, sh.ID)
	corrupt := decodeData[shareCodeDTO](t, expect(t, h.do("GET", codePath, "usr-a", ""), http.StatusOK))
	if corrupt.Available || corrupt.ExtractCode != "" || corrupt.Reason != "unavailable" {
		t.Fatalf("corrupted ciphertext should report unavailable: %+v", corrupt)
	}
	// Restore valid ciphertext, then transplant it to another share -> AAD mismatch rejects it.
	expect(t, h.do("POST", "/api/v1/shares/"+sh.ID+"/reset-code", "usr-a", `{"password":"BindCheck1"}`), http.StatusOK)
	var validEnc string
	_ = h.db.QueryRow(context.Background(), `SELECT password_enc FROM shares WHERE id=?`, sh.ID).Scan(&validEnc)
	otherSh := h.createShare("usr-a", `{"node_id":"file-2","password":"BindCheck1"}`)
	execute(h, `UPDATE shares SET password_enc=? WHERE id=?`, validEnc, otherSh.ID)
	transplanted := decodeData[shareCodeDTO](t, expect(t, h.do("GET", "/api/v1/shares/"+otherSh.ID+"/code", "usr-a", ""), http.StatusOK))
	if transplanted.Available || transplanted.ExtractCode != "" {
		t.Fatalf("transplanted ciphertext must not decrypt for another share: %+v", transplanted)
	}

	// 6. Key rotation: old v1 ciphertext stays readable when v1 remains in MasterKeys; reset seals under v2.
	keyV2 := sha256.Sum256([]byte("test-shares-master-key-v2"))
	h.cfg.MasterKeys["v2"] = keyV2[:]
	h.cfg.ActiveKeyVer = "v2"
	got = decodeData[shareCodeDTO](t, expect(t, h.do("GET", codePath, "usr-a", ""), http.StatusOK))
	if !got.Available || got.ExtractCode != "BindCheck1" {
		t.Fatalf("expected v1 ciphertext to decrypt after adding v2 key: %+v", got)
	}
	expect(t, h.do("POST", "/api/v1/shares/"+sh.ID+"/reset-code", "usr-a", `{"password":"RotatedV2"}`), http.StatusOK)
	var v2Enc string
	_ = h.db.QueryRow(context.Background(), `SELECT password_enc FROM shares WHERE id=?`, sh.ID).Scan(&v2Enc)
	if !strings.HasPrefix(v2Enc, "v2:") {
		t.Fatalf("expected v2 ciphertext prefix, got %q", v2Enc)
	}
	got = decodeData[shareCodeDTO](t, expect(t, h.do("GET", codePath, "usr-a", ""), http.StatusOK))
	if !got.Available || got.ExtractCode != "RotatedV2" {
		t.Fatalf("expected v2 code decrypt, got %+v", got)
	}
}

func TestShareCodeStatesCollectionUploadOnlyAndDerived(t *testing.T) {
	h, sh, public := collaborationHarness(t)
	h.insertFile("extra", "usr-a", "root", "extra.txt", "text/plain", "extra")

	// Unprotected share returns 404; after adding a code it becomes readable.
	expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/code", "usr-a", ""), http.StatusNotFound)
	expect(t, h.do("POST", "/api/v1/shares/"+sh.ID+"/reset-code", "usr-a", `{"password":"Added123"}`), http.StatusOK)
	added := decodeData[shareCodeDTO](t, expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/code", "usr-a", ""), http.StatusOK))
	if !added.Available || added.ExtractCode != "Added123" {
		t.Fatalf("expected added code, got %+v", added)
	}

	// Expired share returns 404; renewing restores readability without losing the code.
	past := "2020-01-01T00:00:00Z"
	execute(h, `UPDATE shares SET expires_at=? WHERE id=?`, past, sh.ID)
	expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/code", "usr-a", ""), http.StatusNotFound)
	expect(t, h.do("PATCH", "/api/v1/shares/"+sh.ID+"/expiry", "usr-a", `{"current_expires_at":"2020-01-01T00:00:00Z","expires_in_days":7}`), http.StatusOK)
	renewed := decodeData[shareCodeDTO](t, expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/code", "usr-a", ""), http.StatusOK))
	if !renewed.Available || renewed.ExtractCode != "Added123" {
		t.Fatalf("expected code intact after renewal, got %+v", renewed)
	}

	// Upload-only protected share & collection protected share work; collection/access endpoints never leak code.
	drop := h.createShare("usr-a", `{"node_id":"docs","upload_only":true,"password":"Drop2026"}`)
	dropCode := decodeData[shareCodeDTO](t, expect(t, h.do("GET", "/api/v1/shares/"+drop.ID+"/code", "usr-a", ""), http.StatusOK))
	if !dropCode.Available || dropCode.ExtractCode != "Drop2026" {
		t.Fatalf("upload-only code mismatch: %+v", dropCode)
	}
	col := h.createShare("usr-a", `{"node_ids":["extra","docs"],"collection_name":"Pack","password":"Pack2026"}`)
	colResp := expect(t, h.do("GET", "/api/v1/shares/"+col.ID+"/collection", "usr-a", ""), http.StatusOK)
	if strings.Contains(string(colResp.Body), "Pack2026") {
		t.Fatalf("collection endpoint leaked extract code")
	}
	colCode := decodeData[shareCodeDTO](t, expect(t, h.do("GET", "/api/v1/shares/"+col.ID+"/code", "usr-a", ""), http.StatusOK))
	if !colCode.Available || colCode.ExtractCode != "Pack2026" {
		t.Fatalf("collection code mismatch: %+v", colCode)
	}

	// Trashed target node invalidates view-code (404).
	execute(h, `UPDATE nodes SET deleted_at=? WHERE id='extra'`, nowString())
	expect(t, h.do("GET", "/api/v1/shares/"+col.ID+"/code", "usr-a", ""), http.StatusOK) // docs still live
	execute(h, `UPDATE nodes SET deleted_at=? WHERE id='docs'`, nowString())
	expect(t, h.do("GET", "/api/v1/shares/"+drop.ID+"/code", "usr-a", ""), http.StatusNotFound)
	expect(t, h.do("GET", "/api/v1/shares/"+col.ID+"/code", "usr-a", ""), http.StatusNotFound)
	execute(h, `UPDATE nodes SET deleted_at=NULL WHERE id IN ('extra','docs')`)

	// Derived share inherits readable code when source has ciphertext, and invalidates when source is revoked.
	expect(t, access(h, sh.ID, 2, false, 0, groupRule), http.StatusNoContent)
	unlock := expect(t, h.do("POST", public+"/unlock", "usr-b", `{"code":"Added123"}`), http.StatusOK)
	unlockCookie := cookieFromResponse(t, unlock, "meowpan_share_"+sh.ID)
	reshareResp := expect(t, h.do("POST", public+"/reshare?node_id=team&auth_version=3", "usr-b", "", map[string]string{
		"If-Match": "1",
		"Cookie":   unlockCookie,
	}), http.StatusCreated)
	child := decodeData[domain.ShareDTO](t, reshareResp)
	// Incoming list must not leak code.
	inc := expect(t, h.do("GET", "/api/v1/shares/incoming", "usr-b", ""), http.StatusOK)
	if strings.Contains(string(inc.Body), "Added123") {
		t.Fatalf("incoming shares leaked extract code")
	}
	childCode := decodeData[shareCodeDTO](t, expect(t, h.do("GET", "/api/v1/shares/"+child.ID+"/code", "usr-b", ""), http.StatusOK))
	if !childCode.Available || childCode.ExtractCode != "Added123" {
		t.Fatalf("derived share should inherit readable code: %+v", childCode)
	}
	// Source owner cannot read derived owner's code.
	expect(t, h.do("GET", "/api/v1/shares/"+child.ID+"/code", "usr-a", ""), http.StatusNotFound)

	// Revoking source revokes both source and derived share; neither can return code.
	expect(t, h.do("DELETE", "/api/v1/shares/"+sh.ID, "usr-a", ""), http.StatusNoContent)
	expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/code", "usr-a", ""), http.StatusNotFound)
	expect(t, h.do("GET", "/api/v1/shares/"+child.ID+"/code", "usr-b", ""), http.StatusNotFound)
}

func TestShareCodeSessionOnlyWithRealAuthMiddleware(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(sharesTestDB)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tempDir := t.TempDir()
	cfg := config.Load()
	cfg.DataDir = tempDir
	cfg.CookieSecure = false
	cfg.BaseURL = "http://localhost:5183"
	cfg.AllowedOrigins = []string{"http://localhost:5183"}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}

	authSvc := auth.NewService(database, cfg)
	driver := newDiskStorage(filepath.Join(tempDir, "objects"))
	reg := &fakeRegistry{driver: driver}
	sharesSvc := NewService(database, cfg, authSvc, reg)
	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	sharesSvc.RegisterRoutes(mux)

	doReq := func(method, path, body string, headers map[string]string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", "http://localhost:5183")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Register owner (first user becomes admin, owns share) and second user.
	regA := doReq("POST", "/api/v1/auth/register", `{"email":"owner@example.test","name":"Owner","password":"Password#123"}`, nil, nil)
	if regA.Code != http.StatusCreated {
		t.Fatalf("register owner: %d %s", regA.Code, regA.Body.String())
	}
	cookiesA := regA.Result().Cookies()
	var regEnv struct {
		Data struct {
			User      domain.User `json:"user"`
			CSRFToken string      `json:"csrf_token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(regA.Body.Bytes(), &regEnv)
	ownerID := regEnv.Data.User.ID
	csrfA := regEnv.Data.CSRFToken

	// Seed a file and folder for owner.
	now := domain.NowUTC()
	_, err = database.Exec(ctx, `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,media_kind,version,policy_id,size_bytes,sha256,etag,mime_type,tags_json,custom_meta_json,starred,locked,folder_color,folder_emoji,original_parent_id,created_at,updated_at)
		VALUES('fld-1',?,?,'root','Vault','Vault','folder','folder','',1,'pol-local',0,'','etag-fld','','[]','{}',0,0,'','','',?,?)`, ownerID, ownerID, now, now)
	if err != nil {
		t.Fatalf("insert folder: %v", err)
	}

	// Create protected share using real session cookie + CSRF.
	createRec := doReq("POST", "/api/v1/shares", `{"node_id":"fld-1","password":"RealCode8"}`, map[string]string{"X-CSRF-Token": csrfA}, cookiesA)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create share: %d %s", createRec.Code, createRec.Body.String())
	}
	var createEnv struct {
		Data domain.ShareDTO `json:"data"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &createEnv)
	shareID := createEnv.Data.ID

	// Session cookie of owner succeeds with no-store.
	codeRec := doReq("GET", "/api/v1/shares/"+shareID+"/code", "", nil, cookiesA)
	if codeRec.Code != http.StatusOK || codeRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("session get code failed: %d cc=%q body=%s", codeRec.Code, codeRec.Header().Get("Cache-Control"), codeRec.Body.String())
	}
	var codeEnv struct {
		Data shareCodeDTO `json:"data"`
	}
	_ = json.Unmarshal(codeRec.Body.Bytes(), &codeEnv)
	if !codeEnv.Data.Available || codeEnv.Data.ExtractCode != "RealCode8" {
		t.Fatalf("unexpected real session code: %+v", codeEnv.Data)
	}

	// Create real API tokens (read, write, folder_list, folder_read) for the SAME owner.
	tokenPayloads := []struct {
		name, body string
	}{
		{"read", `{"name":"t-read","scope":"read"}`},
		{"write", `{"name":"t-write","scope":"write"}`},
		{"folder_list", `{"name":"t-fl","scope":"folder_list","folder_id":"fld-1"}`},
		{"folder_read", `{"name":"t-fr","scope":"folder_read","folder_id":"fld-1"}`},
	}
	for _, tc := range tokenPayloads {
		tokRec := doReq("POST", "/api/v1/auth/tokens", tc.body, map[string]string{"X-CSRF-Token": csrfA}, cookiesA)
		if tokRec.Code != http.StatusCreated {
			t.Fatalf("create token %s: %d %s", tc.name, tokRec.Code, tokRec.Body.String())
		}
		var tokEnv struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		_ = json.Unmarshal(tokRec.Body.Bytes(), &tokEnv)

		// Even owner's own API tokens MUST be rejected with 403 and never return code.
		denied := doReq("GET", "/api/v1/shares/"+shareID+"/code", "", map[string]string{
			"Authorization": "Bearer " + tokEnv.Data.Token,
		}, nil)
		if denied.Code != http.StatusForbidden || denied.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("token %s expected 403 no-store, got %d cc=%q body=%s", tc.name, denied.Code, denied.Header().Get("Cache-Control"), denied.Body.String())
		}
		if strings.Contains(denied.Body.String(), "RealCode8") {
			t.Fatalf("token %s leaked code", tc.name)
		}

		// And read/write token listing shares must never leak code either.
		if tc.name == "read" || tc.name == "write" {
			listRec := doReq("GET", "/api/v1/shares?page=1", "", map[string]string{
				"Authorization": "Bearer " + tokEnv.Data.Token,
			}, nil)
			if listRec.Code != http.StatusOK {
				t.Fatalf("token %s list shares: %d", tc.name, listRec.Code)
			}
			if strings.Contains(listRec.Body.String(), "RealCode8") {
				t.Fatalf("token %s share list leaked code", tc.name)
			}
		}
	}
}
