package admin

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strconv"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/domain"
)

// The new management handlers are exported for service.go wiring; this mux
// exercises them in isolation so the test does not depend on that wiring order.
func (e *adminEnv) userAdminMux() *http.ServeMux {
	authSvc := &fakeAuth{}
	secure := func(h http.HandlerFunc) http.Handler {
		return authSvc.RequireAuth(authSvc.RequireRole(domain.RoleAdmin)(authSvc.RequireCSRF(h)))
	}
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/admin/users/{id}", secure(e.svc.HandleGetUser))
	mux.Handle("POST /api/v1/admin/users/batch", secure(e.svc.HandleBatchUsers))
	mux.Handle("POST /api/v1/admin/users/{id}/calibrate-quota", secure(e.svc.HandleCalibrateUserQuota))
	mux.Handle("POST /api/v1/admin/users/{id}/revoke-sessions", secure(e.svc.HandleRevokeUserSessions))
	mux.Handle("POST /api/v1/admin/users/{id}/disable-mfa", secure(e.svc.HandleDisableUserMFA))
	mux.Handle("POST /api/v1/admin/users/{id}/avatar", secure(e.svc.HandleUploadUserAvatar))
	mux.Handle("DELETE /api/v1/admin/users/{id}/avatar", secure(e.svc.HandleDeleteUserAvatar))
	return mux
}

// userCall issues one request against the isolated user-management mux.
func (e *adminEnv) userCall(method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("X-Test-User", "usr-admin")
	req.Header.Set("X-Test-Role", domain.RoleAdmin)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	e.userAdminMux().ServeHTTP(rec, req)
	return rec
}

func (e *adminEnv) userJSON(method, target, body string, want int, out any) {
	e.t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	rec := e.userCall(method, target, rdr, "application/json")
	if rec.Code != want {
		e.t.Fatalf("%s %s: %d %s", method, target, rec.Code, rec.Body.String())
	}
	if out != nil {
		decodeData(e.t, rec, out)
	}
}

// insertNode adds one file node owned by uid so counters and quota
// calibration have a real footprint to measure.
func (e *adminEnv) insertNode(id, owner, size string) {
	e.t.Helper()
	now := domain.NowUTC()
	if _, err := e.db.Exec(e.t.Context(), `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,etag,size_bytes,created_at,updated_at)
 VALUES(?,?,?,'root',?,?,'file','document','pol-local','etag',?,?,?)`,
		id, owner, owner, id, id, size, now, now); err != nil {
		e.t.Fatalf("insert node: %v", err)
	}
}

func (e *adminEnv) insertPoints(id, uid, source, reason, from, to string, points int64) {
	e.t.Helper()
	if _, err := e.db.Exec(e.t.Context(), `INSERT INTO point_transfers(id,source_id,reason,debit,credit,points,created_at,release_at)
 VALUES(?,?,?,?,?,?,?,NULL)`, id, source, reason, from, to, points, domain.NowUTC()); err != nil {
		e.t.Fatalf("insert points: %v", err)
	}
}

func TestAdminUserRichFields(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("usr-rich", "rich@example.com", "Rich", "grp-user", domain.RoleUser, "active", 1000, 40)
	e.insertNode("node-1", "usr-rich", "10")
	e.insertNode("node-2", "usr-rich", "6")
	e.insertPoints("pt-1", "usr-rich", "order-1", "topup", "system", account("usr-rich"), 25)
	e.insertPoints("pt-2", "usr-rich", "order-2", "spend", account("usr-rich"), "sales", 4)

	var users page[managedUser]
	e.call("GET", "users?q=rich", "", 200, &users)
	if len(users.Items) != 1 {
		t.Fatalf("users: %+v", users.Items)
	}
	u := users.Items[0]
	if u.FileCount != 2 || u.ShareCount != 0 || u.PointsBalance != 21 {
		t.Fatalf("counters: files=%d shares=%d points=%d", u.FileCount, u.ShareCount, u.PointsBalance)
	}
	if u.AvatarURL != "" || u.Email != "rich@example.com" {
		t.Fatalf("base fields: %+v", u)
	}

	// The PATCH response carries the same enriched shape.
	var patched managedUser
	e.call("PATCH", "users/usr-rich", `{"name":"Rich Two"}`, 200, &patched)
	if patched.Name != "Rich Two" || patched.FileCount != 2 || patched.PointsBalance != 21 {
		t.Fatalf("patch response: %+v", patched)
	}
}

func TestAdminGetUserDetail(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("usr-detail", "detail@example.com", "Detail", "grp-user", domain.RoleUser, "active", 1000, 12)
	e.insertNode("detail-node", "usr-detail", "7")
	e.insertSession("detail-s1", "usr-detail", false)
	e.insertSession("detail-s2", "usr-detail", false)
	e.insertSession("detail-s0", "usr-detail", true)
	e.insertPoints("detail-pt", "usr-detail", "order-9", "topup", "system", account("usr-detail"), 30)
	if _, err := e.db.Exec(t.Context(), `INSERT INTO user_identities(id,user_id,provider_key,issuer,subject,email,email_verified,tenant_id,display_name,created_at,updated_at)
 VALUES('idt-1','usr-detail','google','https://accounts.google.com','sub-1','detail@gmail.com',1,'','Detail G','2024-01-01T00:00:00Z','2024-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	var detail managedUserDetail
	e.userJSON("GET", "/api/v1/admin/users/usr-detail", "", 200, &detail)
	if detail.ID != "usr-detail" || detail.FileCount != 1 || detail.PointsBalance != 30 {
		t.Fatalf("detail: %+v", detail.managedUser)
	}
	if detail.ActiveSessionCount != 2 {
		t.Fatalf("active sessions: %d", detail.ActiveSessionCount)
	}
	if len(detail.Identities) != 1 || detail.Identities[0].ProviderKey != "google" || detail.Identities[0].Email != "detail@gmail.com" {
		t.Fatalf("identities: %+v", detail.Identities)
	}
	// An unknown id is a 404, and a missing user must not leak a partial body.
	rec := e.userCall(http.MethodGet, "/api/v1/admin/users/usr-missing", nil, "")
	if rec.Code != 404 || decodeErr(t, rec).Code != domain.CodeResourceNotFound {
		t.Fatalf("missing user: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminUpdateUserPasswordAndPoints(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("usr-edit", "edit@example.com", "Edit", "grp-user", domain.RoleUser, "active", 1000, 0)
	e.insertSession("edit-s1", "usr-edit", false)
	e.insertPoints("edit-pt", "usr-edit", "seed", "topup", "system", account("usr-edit"), 10)

	// A password change stores a verifiable hash and revokes sessions.
	var u managedUser
	rec := e.do(http.MethodPatch, "/api/v1/admin/users/usr-edit", []byte(`{"password":"brand-new-password"}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != 200 {
		t.Fatalf("password patch: %d %s", rec.Code, rec.Body.String())
	}
	decodeData(t, rec, &u)
	var hash string
	if err := e.db.QueryRow(t.Context(), "SELECT password_hash FROM users WHERE id='usr-edit'").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !auth.VerifyPassword(hash, "brand-new-password") {
		t.Fatalf("password hash not updated: %q", hash)
	}
	e.checkInt(0, "SELECT COUNT(*) FROM sessions WHERE user_id='usr-edit' AND revoked_at IS NULL")

	// Too-short passwords are rejected before anything is written.
	before := hash
	rec = e.do(http.MethodPatch, "/api/v1/admin/users/usr-edit", []byte(`{"password":"short"}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != 400 || decodeErr(t, rec).FieldErrors["password"] == "" {
		t.Fatalf("short password: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.db.QueryRow(t.Context(), "SELECT password_hash FROM users WHERE id='usr-edit'").Scan(&hash); err != nil || hash != before {
		t.Fatalf("password changed on rejection: %v", err)
	}

	// Avatar text and background are editable through the same endpoint.
	e.call("PATCH", "users/usr-edit", `{"avatar_text":"Z","avatar_bg":"#FF0000"}`, 200, &u)
	if u.AvatarText != "Z" || u.AvatarBg != "#FF0000" {
		t.Fatalf("avatar fields: %+v", u)
	}

	// A credit keeps the double-entry ledger balanced and moves the balance.
	e.call("PATCH", "users/usr-edit", `{"points_delta":15,"points_reason":"补偿"}`, 200, &u)
	if u.PointsBalance != 25 {
		t.Fatalf("credited balance: %d", u.PointsBalance)
	}
	var points int64
	var reasonText, debitAcct, creditAcct string
	if err := e.db.QueryRow(t.Context(), `SELECT debit,credit,points,reason FROM point_transfers
 WHERE source_id LIKE 'adm-%' ORDER BY points DESC LIMIT 1`).Scan(&debitAcct, &creditAcct, &points, &reasonText); err != nil {
		t.Fatal(err)
	}
	if points != 15 || reasonText != "补偿" {
		t.Fatalf("transfer: points=%d reason=%q", points, reasonText)
	}
	if creditAcct != account("usr-edit") || debitAcct != "system" {
		t.Fatalf("transfer accounts: debit=%q credit=%q", debitAcct, creditAcct)
	}
	// Both legs exist: the user is credited and the system account debited.
	var legs int
	var systemTotal int64
	if err := e.db.QueryRow(t.Context(), `SELECT COUNT(*), COALESCE(SUM(delta),0) FROM point_entries WHERE source_id=(SELECT source_id FROM point_transfers WHERE source_id LIKE 'adm-%' ORDER BY created_at DESC, id DESC LIMIT 1) AND account='system'`).
		Scan(&legs, &systemTotal); err != nil {
		t.Fatal(err)
	}
	if legs != 1 || systemTotal != -15 {
		t.Fatalf("system leg: rows=%d total=%d", legs, systemTotal)
	}
	var balanced int64
	if err := e.db.QueryRow(t.Context(), `SELECT COALESCE((SELECT SUM(delta) FROM point_entries WHERE account=?),0) + COALESCE((SELECT SUM(delta) FROM point_entries WHERE account='system'),0)`, account("usr-edit")).Scan(&balanced); err != nil {
		t.Fatal(err)
	}
	if balanced != 0 {
		t.Fatalf("ledger not balanced: %d", balanced)
	}

	// A debit beyond the spendable balance is refused and changes nothing.
	rec = e.do(http.MethodPatch, "/api/v1/admin/users/usr-edit", []byte(`{"points_delta":-100}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != 409 {
		t.Fatalf("overdraft: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.db.QueryRow(t.Context(), "SELECT COALESCE(SUM(delta),0) FROM point_entries WHERE account=?", account("usr-edit")).Scan(&balanced); err != nil || balanced != 25 {
		t.Fatalf("balance after refusal: %d %v", balanced, err)
	}

	// A debit within range succeeds and records the debit leg on the user.
	e.call("PATCH", "users/usr-edit", `{"points_delta":-5}`, 200, &u)
	if u.PointsBalance != 20 {
		t.Fatalf("debited balance: %d", u.PointsBalance)
	}
	var defaultReason string
	if err := e.db.QueryRow(t.Context(), `SELECT reason FROM point_transfers WHERE source_id LIKE 'adm-%'
 AND debit=? ORDER BY created_at DESC LIMIT 1`, account("usr-edit")).Scan(&defaultReason); err != nil {
		t.Fatal(err)
	}
	if defaultReason != "admin_adjust" {
		t.Fatalf("default reason: %q", defaultReason)
	}
}

func TestAdminCalibrateUserQuota(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("usr-cal", "cal@example.com", "Cal", "grp-user", domain.RoleUser, "active", 1000, 999)
	e.insertNode("cal-a", "usr-cal", "10")
	e.insertNode("cal-b", "usr-cal", "6")
	// A retained previous version also occupies quota.
	if _, err := e.db.Exec(t.Context(), `INSERT INTO node_versions(id,node_id,version_no,size_bytes,author_id,created_at)
 VALUES('v1','cal-a',1,4,'usr-cal','2024-01-01T00:00:00Z'),('v2','cal-a',2,10,'usr-cal','2024-01-02T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	var out struct {
		UserID  string `json:"user_id"`
		OldUsed string `json:"old_used_bytes"`
		NewUsed string `json:"new_used_bytes"`
	}
	e.userJSON("POST", "/api/v1/admin/users/usr-cal/calibrate-quota", "", 200, &out)
	if out.UserID != "usr-cal" || out.OldUsed != "999" || out.NewUsed != "20" {
		t.Fatalf("calibration: %+v", out)
	}
	var used int64
	if err := e.db.QueryRow(t.Context(), "SELECT quota_used_bytes FROM users WHERE id='usr-cal'").Scan(&used); err != nil || used != 20 {
		t.Fatalf("stored quota: %d %v", used, err)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.user.calibrate_quota' AND target_id='usr-cal'")

	// A second run is idempotent.
	e.userJSON("POST", "/api/v1/admin/users/usr-cal/calibrate-quota", "", 200, &out)
	if out.OldUsed != "20" || out.NewUsed != "20" {
		t.Fatalf("repeat calibration: %+v", out)
	}
	rec := e.userCall(http.MethodPost, "/api/v1/admin/users/usr-missing/calibrate-quota", nil, "")
	if rec.Code != 404 {
		t.Fatalf("missing user calibration: %d", rec.Code)
	}
}

func TestAdminRevokeSessionsAndDisableMFA(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("usr-sec", "sec@example.com", "Sec", "grp-user", domain.RoleUser, "active", 1000, 0)
	e.insertSession("sec-1", "usr-sec", false)
	e.insertSession("sec-2", "usr-sec", false)
	e.insertSession("sec-0", "usr-sec", true)
	if _, err := e.db.Exec(t.Context(), "UPDATE users SET two_fa_enabled=1 WHERE id='usr-sec'"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(t.Context(), `INSERT INTO user_totp(user_id,secret_enc) VALUES('usr-sec','c2VjcmV0')`); err != nil {
		t.Fatal(err)
	}

	var revoked struct{ Revoked int }
	e.userJSON("POST", "/api/v1/admin/users/usr-sec/revoke-sessions", "", 200, &revoked)
	if revoked.Revoked != 2 {
		t.Fatalf("revoked: %d", revoked.Revoked)
	}
	e.checkInt(0, "SELECT COUNT(*) FROM sessions WHERE user_id='usr-sec' AND revoked_at IS NULL")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.user.revoke_sessions' AND target_id='usr-sec'")
	// A repeat revokes nothing but still succeeds.
	e.userJSON("POST", "/api/v1/admin/users/usr-sec/revoke-sessions", "", 200, &revoked)
	if revoked.Revoked != 0 {
		t.Fatalf("second revoke: %d", revoked.Revoked)
	}

	var mfa struct {
		TwoFAEnabled bool `json:"two_fa_enabled"`
	}
	e.userJSON("POST", "/api/v1/admin/users/usr-sec/disable-mfa", "", 200, &mfa)
	if mfa.TwoFAEnabled {
		t.Fatalf("mfa still enabled: %+v", mfa)
	}
	e.checkInt(0, "SELECT COUNT(*) FROM user_totp WHERE user_id='usr-sec'")
	e.checkInt(0, "SELECT two_fa_enabled FROM users WHERE id='usr-sec'")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.user.disable_mfa' AND target_id='usr-sec'")

	rec := e.userCall(http.MethodPost, "/api/v1/admin/users/usr-missing/disable-mfa", nil, "")
	if rec.Code != 404 {
		t.Fatalf("missing user mfa: %d", rec.Code)
	}
}

// pngUpload builds a multipart body holding one PNG of the given size.
func pngUpload(t *testing.T, field string, w, h int) (*bytes.Buffer, string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	head := textproto.MIMEHeader{}
	head.Set("Content-Disposition", `form-data; name="`+field+`"; filename="avatar.png"`)
	head.Set("Content-Type", "image/png")
	part, err := mw.CreatePart(head)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err = mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, mw.FormDataContentType()
}

func TestAdminUserAvatarLifecycle(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("usr-av", "av@example.com", "Av", "grp-user", domain.RoleUser, "active", 1000, 0)

	body, contentType := pngUpload(t, "file", 64, 40)
	rec := e.userCall(http.MethodPost, "/api/v1/admin/users/usr-av/avatar", body, contentType)
	if rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var u managedUser
	decodeData(t, rec, &u)
	if !strings.HasPrefix(u.AvatarURL, "/api/v1/avatars/usr-av?v=") {
		t.Fatalf("avatar url: %q", u.AvatarURL)
	}
	var content string
	var data []byte
	var etag string
	if err := e.db.QueryRow(t.Context(), "SELECT content_type,data,etag FROM user_avatars WHERE user_id='usr-av'").Scan(&content, &data, &etag); err != nil {
		t.Fatal(err)
	}
	if content != "image/jpeg" || len(data) == 0 || etag == "" {
		t.Fatalf("stored avatar: %q %d %q", content, len(data), etag)
	}
	// The stored bytes must be a decodable 256×256 JPEG.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("resized avatar: %v %s %dx%d", err, format, cfg.Width, cfg.Height)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.user.avatar_update' AND target_id='usr-av'")

	// A rejected upload leaves the stored avatar alone.
	rec = e.userCall(http.MethodPost, "/api/v1/admin/users/usr-av/avatar", strings.NewReader("not an image"), "image/png")
	if rec.Code != 400 {
		t.Fatalf("garbage upload: %d %s", rec.Code, rec.Body.String())
	}
	// A field other than "file" is a bad request, not a silent success.
	other, otherType := pngUpload(t, "avatar", 8, 8)
	rec = e.userCall(http.MethodPost, "/api/v1/admin/users/usr-av/avatar", other, otherType)
	if rec.Code != 400 {
		t.Fatalf("wrong field: %d %s", rec.Code, rec.Body.String())
	}

	rec = e.userCall(http.MethodDelete, "/api/v1/admin/users/usr-av/avatar", nil, "")
	if rec.Code != 200 {
		t.Fatalf("delete avatar: %d %s", rec.Code, rec.Body.String())
	}
	u = managedUser{}
	decodeData(t, rec, &u)
	if u.AvatarURL != "" {
		t.Fatalf("avatar url after delete: %q", u.AvatarURL)
	}
	e.checkInt(0, "SELECT COUNT(*) FROM user_avatars WHERE user_id='usr-av'")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.user.avatar_delete' AND target_id='usr-av'")
}

func TestAdminBatchUsers(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("usr-b1", "b1@example.com", "B1", "grp-user", domain.RoleUser, "active", 1000, 0)
	e.insertUser("usr-b2", "b2@example.com", "B2", "grp-user", domain.RoleUser, "active", 1000, 0)
	e.insertSession("b1-session", "usr-b1", false)
	e.insertNode("b1-node", "usr-b1", "9")

	var out struct {
		Affected int      `json:"affected"`
		Failed   []string `json:"failed"`
	}
	e.userJSON("POST", "/api/v1/admin/users/batch", `{"user_ids":["usr-b1","usr-b2","usr-b1",""],"action":"disable"}`, 200, &out)
	if out.Affected != 2 || len(out.Failed) != 0 {
		t.Fatalf("disable: %+v", out)
	}
	e.checkInt(0, "SELECT COUNT(*) FROM sessions WHERE user_id='usr-b1' AND revoked_at IS NULL")
	e.userJSON("POST", "/api/v1/admin/users/batch", `{"user_ids":["usr-b1"],"action":"enable"}`, 200, &out)
	if out.Affected != 1 {
		t.Fatalf("enable: %+v", out)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM users WHERE id='usr-b1' AND status='active'")

	var g group
	e.call("POST", "groups", `{"name":"批量组","default_policy_id":"pol-local"}`, 201, &g)
	e.userJSON("POST", "/api/v1/admin/users/batch", `{"user_ids":["usr-b1","usr-b2"],"action":"set_group","group_id":"`+g.ID+`"}`, 200, &out)
	if out.Affected != 2 {
		t.Fatalf("set_group: %+v", out)
	}
	e.checkInt(2, "SELECT COUNT(*) FROM users WHERE group_id=?", g.ID)

	// Calibration through the batch path uses the same exact recomputation.
	e.userJSON("POST", "/api/v1/admin/users/batch", `{"user_ids":["usr-b1"],"action":"calibrate_quota"}`, 200, &out)
	e.checkInt(9, "SELECT quota_used_bytes FROM users WHERE id='usr-b1'")

	// An unknown id lands in failed, the rest still apply.
	e.userJSON("POST", "/api/v1/admin/users/batch", `{"user_ids":["usr-b1","usr-missing"],"action":"disable"}`, 200, &out)
	if out.Affected != 1 || len(out.Failed) != 1 || out.Failed[0] != "usr-missing" {
		t.Fatalf("partial failure: %+v", out)
	}

	// Self-protection survives the batch path.
	rec := e.userCall(http.MethodPost, "/api/v1/admin/users/batch", strings.NewReader(`{"user_ids":["usr-admin"],"action":"delete"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("self delete: %d %s", rec.Code, rec.Body.String())
	}
	decodeData(t, rec, &out)
	if out.Affected != 0 || len(out.Failed) != 1 {
		t.Fatalf("self delete result: %+v", out)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM users WHERE id='usr-admin'")

	// Invalid payloads never reach the database.
	for _, body := range []string{
		`{"user_ids":[],"action":"disable"}`,
		`{"user_ids":["usr-b1"],"action":"nuke"}`,
		`{"user_ids":["usr-b1"],"action":"set_group","group_id":"grp-missing"}`,
	} {
		rec = e.userCall(http.MethodPost, "/api/v1/admin/users/batch", strings.NewReader(body), "application/json")
		if rec.Code != 400 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}

	// More than 200 ids is rejected outright.
	ids := make([]string, 201)
	for i := range ids {
		ids[i] = "usr-" + strconv.Itoa(i)
	}
	body, err := json.Marshal(map[string]any{"user_ids": ids, "action": "disable"})
	if err != nil {
		t.Fatal(err)
	}
	rec = e.userCall(http.MethodPost, "/api/v1/admin/users/batch", bytes.NewReader(body), "application/json")
	if rec.Code != 400 {
		t.Fatalf("201 ids: %d", rec.Code)
	}

	e.userJSON("POST", "/api/v1/admin/users/batch", `{"user_ids":["usr-b1","usr-b2"],"action":"delete"}`, 200, &out)
	if out.Affected != 2 {
		t.Fatalf("batch delete: %+v", out)
	}
	e.checkInt(0, "SELECT COUNT(*) FROM users WHERE id IN ('usr-b1','usr-b2')")
	e.checkInt(0, "SELECT COUNT(*) FROM nodes WHERE owner_id='usr-b1'")
}
