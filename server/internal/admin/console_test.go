package admin

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/jobs"
	"github.com/meowpan/server/internal/storage"
	"github.com/meowpan/server/migrations"
)

func (e *adminEnv) call(method, path, body string, code int, out any) {
	e.t.Helper()
	var b []byte
	if body != "" {
		b = []byte(body)
	}
	rec := e.do(method, "/api/v1/admin/"+path, b, "usr-admin", "admin")
	if rec.Code != code {
		e.t.Fatalf("%s %s: got %d, want %d (%s)", method, path, rec.Code, code, decodeErr(e.t, rec).Code)
	}
	if code == 400 && len(decodeErr(e.t, rec).FieldErrors) == 0 {
		e.t.Fatalf("%s missing field_errors", path)
	}
	for _, secret := range []string{"sensitive-value", "$argon2id", "private-extract", "private-session"} {
		if strings.Contains(rec.Body.String(), secret) {
			e.t.Fatalf("%s exposed a credential", path)
		}
	}
	if out != nil {
		decodeData(e.t, rec, out)
	}
}
func (e *adminEnv) exec(stmt string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Exec(context.Background(), stmt, args...); err != nil {
		e.t.Fatal(err)
	}
}
func (e *adminEnv) checkInt(want int, query string, args ...any) {
	e.t.Helper()
	var got int
	if err := e.db.QueryRow(context.Background(), query, args...).Scan(&got); err != nil || got != want {
		e.t.Fatalf("%s: %d want %d (%v)", query, got, want, err)
	}
}

func TestAllRoutesEnforceSessionRoleAndCSRF(t *testing.T) {
	e := newAdminEnv(t)
	a := auth.NewService(e.db, e.cfg)
	mux := http.NewServeMux()
	NewService(e.db, e.cfg, a, e.registry, nil).RegisterRoutes(mux)
	routes := []string{
		"GET overview",
		"GET reports",
		"PATCH reports/sample",
		"PATCH reports/sample/appeal",
		"GET announcements",
		"GET announcements/sample",
		"POST announcements",
		"PATCH announcements/sample",
		"DELETE announcements/sample",
		"GET billing/orders",
		"GET billing/orders/export",
		"PATCH billing/orders/sample",
		"GET billing/plans",
		"POST billing/plans",
		"PATCH billing/plans/sample",
		"DELETE billing/plans/sample",
		"GET billing/packs",
		"POST billing/packs",
		"PATCH billing/packs/sample",
		"DELETE billing/packs/sample",
		"GET billing/redeem-codes",
		"POST billing/redeem-codes",
		"DELETE billing/redeem-codes/sample",
		"POST policies/test",
		"POST policies/oauth/start",
		"GET settings/oauth-login",
		"PATCH settings/oauth-login/sample",
		"DELETE settings/oauth-login/sample",

		"GET users",
		"POST users",
		"PATCH users/sample",
		"DELETE users/sample",
		"POST users/sample/reset-password",
		"POST users/quota-preview",
		"POST users/quota-apply",
		"GET groups",
		"POST groups",
		"PATCH groups/sample",
		"DELETE groups/sample",
		"GET policies",
		"POST policies",
		"PATCH policies/sample",
		"DELETE policies/sample",
		"POST policies/sample/probe",
		"GET files",
		"GET files/sample",
		"PATCH files/sample",
		"DELETE files/sample",
		"GET shares",
		"GET shares/sample",
		"PATCH shares/sample",
		"DELETE shares/sample",
		"GET trash",
		"POST trash/sample/restore",
		"DELETE trash/sample",
		"POST trash/purge-expired",
		"GET settings",
		"PATCH settings",
		"GET oauth-providers",
		"PATCH oauth-providers/sample",
		"GET jobs",
		"POST jobs/sample/retry",
		"POST jobs/sample/cancel",
		"DELETE jobs/sample",
		"GET audit-logs",
		"GET metrics",
	}
	for _, role := range []string{"", "user", "operator", "admin"} {
		var cookie *http.Cookie
		var csrf string
		if role != "" {
			uid := "usr-" + role
			if role != "admin" {
				e.insertUser(uid, role+"@test.local", role, "grp-user", role, "active", 100, 0)
			}
			w := httptest.NewRecorder()
			_, token, err := a.CreateSessionForUser(t.Context(), w, httptest.NewRequest("GET", "/", nil), uid, false)
			if err != nil {
				t.Fatal(err)
			}
			cookie = w.Result().Cookies()[0]
			csrf = token
		}
		for _, route := range routes {
			method, path, _ := strings.Cut(route, " ")
			if role == "admin" && method == "GET" {
				continue
			}
			req := httptest.NewRequest(method, "/api/v1/admin/"+path, strings.NewReader(`{"role":"admin"}`))
			req.Header.Set("X-Test-Role", "admin")
			if cookie != nil {
				req.AddCookie(cookie)
			}
			if role != "admin" {
				req.Header.Set("X-CSRF-Token", csrf)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			want := 403
			if role == "" {
				want = 401
			}
			if w.Code != want {
				t.Fatalf("%s as %q: got %d want %d", route, role, w.Code, want)
			}
		}
	}
}

func TestOverviewModerationAndPublicationCounts(t *testing.T) {
	e := newAdminEnv(t)
	e.exec(`INSERT INTO abuse_reports(id,share_id,owner_id,target,reason,description,status,created_at) VALUES
	('one','s','owner','share','other','a','pending','2026-01-01'),
	('two','s2','owner','share','other','b','resolved','2026-01-01'),
	('three','s3','owner','share','other','c','revoked','2026-01-01')`)
	e.exec(`INSERT INTO report_appeals(report_id,status,reason,created_at) VALUES
	('two','pending','text','2026-01-01'),('three','accepted','text','2026-01-01')`)
	e.exec(`INSERT INTO announcements(id,title,content,status,starts_at,ends_at,created_at,updated_at) VALUES
	('active','a','a','published',NULL,NULL,'',''),
	('draft','b','b','draft',NULL,NULL,'',''),
	('expired','c','c','published',NULL,'2001-10-15T10:00:00Z','',''),
	('scheduled','d','d','published','2090-01-01T00:00:00Z',NULL,'','')`)
	var o overview
	e.call("GET", "overview", "", 200, &o)
	if o.ActiveAnnouncements != 1 || o.ScheduledAnnouncements != 1 || o.PendingReports != 1 || o.PendingAppeals != 1 {
		t.Fatalf("published=%d scheduled=%d reports=%d appeals=%d", o.ActiveAnnouncements, o.ScheduledAnnouncements, o.PendingReports, o.PendingAppeals)
	}
}

func TestUserGroupLifecycle(t *testing.T) {
	e := newAdminEnv(t)
	var g group
	e.call("POST", "groups", `{"name":"设计组","default_policy_id":"pol-local","quota_limit_bytes":"1000","drive_enabled":false,"speed_limit_kbps":88}`, 201, &g)
	if g.DriveEnabled || g.SpeedLimit != 88 || g.Quota != 1000 || g.DefaultPolicyName == "" {
		t.Fatal("group fields")
	}
	e.call("POST", "groups", `{"name":"设计组"}`, 409, nil)
	e.call("POST", "groups", `{"name":"x","default_policy_id":"missing"}`, 400, nil)
	e.call("PATCH", "groups/"+g.ID, `{"name":"编辑组","share_enabled":false,"webdav_enabled":false,"max_file_size_bytes":30}`, 200, &g)
	if g.ShareEnabled || g.WebDAVEnabled || g.MaxFile != 30 || g.Name != "编辑组" {
		t.Fatal("group patch")
	}
	e.call("DELETE", "groups/grp-user", "", 409, nil)
	var u managedUser
	e.call("POST", "users", `{"name":"Ana","email":"bad","password":"sensitive-value"}`, 400, nil)
	e.call("POST", "users", `{"name":"Ana","email":"a@test.local","password":"123"}`, 400, nil)
	e.call("POST", "users", fmt.Sprintf(`{"email":"A@test.local","name":"Ana","group_id":%q,"password":"sensitive-value"}`, g.ID), 201, &u)
	if u.Email != "a@test.local" || u.QuotaLimitBytes != "1000" || u.GroupName != g.Name || u.Role != "user" {
		t.Fatal("new user")
	}
	e.call("POST", "users", `{"email":"a@test.local","name":"dup","password":"sensitive-value"}`, 409, nil)
	e.call("DELETE", "groups/"+g.ID, "", 409, nil)
	e.insertSession("active", u.ID, false)
	e.call("PATCH", "users/"+u.ID, `{"email":"admin@test.local"}`, 409, nil)
	e.call("PATCH", "users/"+u.ID, `{"quota_limit_bytes":"-1"}`, 400, nil)
	e.call("PATCH", "users/"+u.ID, `{"email":"updated@test.local","name":"安","bio":"test","quota_limit_bytes":1234,"role":"operator"}`, 200, &u)
	var users page[managedUser]
	e.call("GET", "users?q=updated&role=operator&status=active&group_id="+g.ID+"&sort=last_login_at&order=asc&limit=120", "", 200, &users)
	if len(users.Items) != 1 || users.Items[0].LastLoginAt == "" || users.Items[0].QuotaLimitBytes != "1234" || users.Limit != 100 || users.TotalPages != 1 {
		t.Fatal("user pagination")
	}
	e.call("GET", "users?sort=unknown", "", 400, nil)
	e.call("POST", "users/"+u.ID+"/reset-password", `{"new_password":"short"}`, 400, nil)
	e.call("POST", "users/"+u.ID+"/reset-password", `{"new_password":"new-sensitive-value"}`, 204, nil)
	var hash string
	if err := e.db.QueryRow(t.Context(), "SELECT password_hash FROM users WHERE id=?", u.ID).Scan(&hash); err != nil || !auth.VerifyPassword(hash, "new-sensitive-value") {
		t.Fatal("password hash")
	}
	e.checkInt(0, "SELECT COUNT(*) FROM sessions WHERE user_id=? AND revoked_at IS NULL", u.ID)
	e.call("DELETE", "users/usr-admin", "", 400, nil)
	e.call("DELETE", "users/"+u.ID, "", 204, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM sessions WHERE user_id=?", u.ID)
	e.call("DELETE", "groups/"+g.ID, "", 204, nil)
}

func TestConcurrentAdminChanges(t *testing.T) {
	e := newAdminEnv(t)
	e.insertUser("other", "b@test.local", "b", "grp-admin", "admin", "active", 0, 0)
	results := make(chan int, 2)
	for _, pair := range [][2]string{{"usr-admin", "other"}, {"other", "usr-admin"}} {
		go func() {
			results <- e.do("PATCH", "/api/v1/admin/users/"+pair[1], []byte(`{"status":"disabled"}`), pair[0], "admin").Code
		}()
	}
	a, b := <-results, <-results
	if (a == 200) == (b == 200) {
		t.Fatalf("concurrent disables: %d %d", a, b)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM users WHERE status='active' AND role='admin'")
}

func TestPolicyCapacityAndRecentHealth(t *testing.T) {
	e := newAdminEnv(t)
	e.svc.storageReg = storage.NewRegistry(e.db, e.cfg)
	e.exec("UPDATE storage_policies SET quota_total_bytes=100 WHERE id='pol-local'")
	e.exec(`INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES
	('old','pol-local','old',20,'now'),('current','pol-local','current',10,'now')`)
	e.exec(`INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,policy_id,object_id,size_bytes,created_at,updated_at)
	 VALUES('a','usr-admin','usr-admin','a','a','file','pol-local','current',10,'now','now')`)
	for _, status := range []string{"open", "completed", "expired", "canceled"} {
		e.exec(`INSERT INTO upload_sessions(id,user_id,display_name,normalized_name,policy_id,storage_key,total_size_bytes,confirmed_bytes,operation_id,status,expires_at,created_at,updated_at)
		 VALUES(?,'usr-admin',?,?,'pol-local',?,40,15,?,?,'later','now','now')`, status, status, status, status, status, status)
	}
	get := func() policyView {
		t.Helper()
		var list []policyView
		e.call("GET", "policies", "", 200, &list)
		for _, v := range list {
			if v.ID == "pol-local" {
				return v
			}
		}
		t.Fatal("local policy not listed")
		return policyView{}
	}
	if v := get(); v.QuotaUsedBytes != "30" || v.FileCount != 1 || v.ReservedBytes != "40" || v.AvailableBytes != "30" || v.OpenUploads != 1 || v.LastProbe != nil {
		t.Fatalf("initial capacity: %+v", v)
	}
	e.call("POST", "policies/pol-local/probe", "", 200, nil)
	if p := get().LastProbe; p == nil || !p.Healthy || p.CheckedAt == "" || p.PolicyID != "pol-local" {
		t.Fatalf("recent probe: %+v", p)
	}
	e.call("PATCH", "policies/pol-local", `{"quota_total_bytes":"50"}`, 200, nil)
	if v := get(); v.AvailableBytes != "0" || v.LastProbe != nil {
		t.Fatal("stale health or negative free capacity")
	}
	e.exec("UPDATE upload_sessions SET status='canceled' WHERE id='open'")
	if v := get(); v.ReservedBytes != "0" || v.OpenUploads != 0 || v.AvailableBytes != "20" {
		t.Fatalf("release: %+v", v)
	}
}

func TestPolicyDriversProbeSettingsAndReseed(t *testing.T) {
	e := newAdminEnv(t)
	e.svc.storageReg = storage.NewRegistry(e.db, e.cfg)
	var probe domain.ProbeResult
	e.call("POST", "policies/pol-local/probe", "", 200, &probe)
	if !probe.Healthy || probe.CheckedAt == "" {
		t.Fatal("local probe")
	}
	e.call("POST", "policies/pol-s3/probe", "", 200, &probe)
	if probe.Healthy || probe.Message == "" {
		t.Fatal("disabled probe")
	}
	for _, driver := range storage.SupportedDrivers() {
		var p policyView
		body := fmt.Sprintf(`{"driver":%q,"name":%q,"label":"test","endpoint":"https://example.invalid","bucket":"b","options":{"secret_key":"sensitive-value","access_token":"sensitive-value"}}`, driver, "policy-"+driver)
		e.call("POST", "policies", body, 201, &p)
		e.call("PATCH", "policies/"+p.ID, fmt.Sprintf(`{"name":%q,"options":{"region":"test"}}`, "renamed-"+driver), 200, &p)
		if p.Name != "renamed-"+driver || p.Options["region"] != "test" {
			t.Fatal("policy patch")
		}
	}
	var policies []policyView
	e.call("GET", "policies", "", 200, &policies)
	if len(policies) != 18 {
		t.Fatal("missing policies")
	}
	e.call("PATCH", "settings", `{"default_policy_id":"pol-s3","site_name":"rollback"}`, 400, nil)
	e.call("PATCH", "settings", fmt.Sprintf(`{"default_policy_id":%q,"site_name":"小猫","registration_enabled":true,"max_upload_bytes":"4096","default_chunk_bytes":"64"}`, policies[1].ID), 200, nil)
	e.call("DELETE", "policies/pol-s3", "", 204, nil)
	if err := e.db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SeedDefaults(t.Context(), e.cfg); err != nil {
		t.Fatal(err)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM storage_policies WHERE is_default=1 AND id=?", policies[1].ID)
	versions, err := fs.Glob(migrations.FS, "sqlite/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	e.checkInt(len(versions), "SELECT COUNT(*) FROM schema_migrations")
	e.checkInt(0, "SELECT COUNT(*) FROM storage_policies WHERE id='pol-s3'")
	e.checkInt(1, "SELECT COUNT(*) FROM system_settings WHERE key='site_name' AND updated_by='usr-admin'")
}

func (e *adminEnv) seedFiles() {
	e.insertUser("owner", "owner@test.local", "Owner", "grp-user", "user", "active", 100, 24)
	now := domain.NowUTC()
	e.exec(`INSERT INTO objects(id,policy_id,storage_key,size_bytes,ref_count,created_at) VALUES('obj','pol-local','u/owner/blob',12,2,?)`, now)
	e.exec(`INSERT INTO nodes (id,owner_id,space_id,parent_id,display_name,normalized_name,kind,policy_id,object_id,size_bytes,created_at,updated_at) VALUES
 ('folder','owner','s','root','设计稿','设计稿','folder','pol-local',NULL,0,?,?),
 ('sub','owner','s','folder','sub','sub','folder','pol-local',NULL,0,?,?),
 ('file','owner','s','folder','banner.png','banner.png','file','pol-local','obj',12,?,?),
 ('other','owner','s','root','other','other','file','pol-local','obj',12,?,?),
 ('external','usr-admin','s','root','private','private','folder','pol-local',NULL,0,?,?)`, now, now, now, now, now, now, now, now, now, now)
	e.exec(`INSERT INTO node_versions(id,node_id,version_no,object_id,size_bytes,author_id,created_at) VALUES('ver','file',1,'obj',12,'owner',?)`, now)
	e.exec(`INSERT INTO shares(id,owner_id,node_id,token_hash,token_prefix,token_enc,password_hash,has_password,created_at,updated_at) VALUES('share','owner','file','hash','prefix','private-session','private-extract',1,?,?)`, now, now)
}

func TestGlobalFileShareTrash(t *testing.T) {
	e := newAdminEnv(t)
	e.seedFiles()
	var files page[fileItem]
	e.call("GET", "files?q=设计稿&owner_id=owner&policy_id=pol-local&kind=file&file_type=doc&sort=size_bytes&order=asc&limit=1", "", 200, &files)
	if files.Total != 1 || files.Items[0].Path != "/设计稿/banner.png" || files.Items[0].Size != 12 {
		t.Fatal("path search")
	}
	var d fileDetail
	e.call("GET", "files/file", "", 200, &d)
	if d.Versions != 1 || d.Shares != 1 || d.StorageKey != "u/owner/blob" {
		t.Fatal("file detail")
	}
	e.call("PATCH", "files/folder", `{"parent_id":"sub"}`, 400, nil)
	e.call("PATCH", "files/file", `{"parent_id":"external"}`, 400, nil)
	e.call("PATCH", "files/file", `{"parent_id":"root","display_name":"other"}`, 409, nil)
	e.call("PATCH", "files/file", `{"parent_id":"sub","display_name":"cover","locked":true}`, 200, &d)
	if !d.Locked || d.Path != "/设计稿/sub/cover" {
		t.Fatal("rename and move")
	}
	var shares page[share]
	e.call("GET", "shares?q=prefix&owner_id=owner&status=active&has_password=true", "", 200, &shares)
	if shares.Total != 1 || shares.Items[0].OwnerName != "Owner" {
		t.Fatal("share filter")
	}
	var sh share
	e.call("GET", "shares/share", "", 200, &sh)
	if sh.NodePath != d.Path || sh.Status != "active" {
		t.Fatal("share detail")
	}
	e.call("PATCH", "shares/share", `{"expires_at":"invalid"}`, 400, nil)
	e.call("PATCH", "shares/share", `{"allow_download":false,"allow_preview":false,"expires_at":"2001-01-01T08:00:00+08:00"}`, 200, &sh)
	if sh.Status != "expired" || sh.Preview || sh.Download || *sh.ExpiresAt != "2001-01-01T00:00:00Z" {
		t.Fatal("expiry")
	}
	e.call("PATCH", "shares/share", `{"revoked":true,"expires_at":null}`, 200, &sh)
	if sh.Status != "revoked" || sh.ExpiresAt != nil {
		t.Fatal("share revoke")
	}
	e.call("PATCH", "shares/share", `{"revoked":false}`, 200, &sh)
	if sh.Status != "active" {
		t.Fatal("share restore")
	}
	e.call("DELETE", "files/folder", "", 204, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE revoked_at IS NOT NULL")
	e.checkInt(24, "SELECT quota_used_bytes FROM users WHERE id='owner'")
	e.call("PATCH", "shares/share", `{"revoked":false}`, 409, nil)
	var trash struct {
		Items       []trashItem `json:"items"`
		Reclaimable string      `json:"reclaimable_bytes"`
		Expired     int         `json:"expired_count"`
	}
	e.call("GET", "trash?owner_id=owner&q=设计", "", 200, &trash)
	if len(trash.Items) != 1 || trash.Items[0].SubtreeCount != 3 || trash.Reclaimable != "12" || trash.Expired != 0 {
		t.Fatal("trash totals")
	}
	var stats overview
	e.call("GET", "overview", "", 200, &stats)
	if stats.Reclaimable != 12 || stats.Used != 12 || stats.Trash != 1 || stats.Shares != 0 || stats.Audit == 0 {
		t.Fatal("overview")
	}
	e.exec("UPDATE nodes SET original_parent_id='missing' WHERE id='folder'")
	e.call("PATCH", "files/other", `{"display_name":"设计稿"}`, 200, nil)
	e.call("POST", "trash/folder/restore", "", 200, &d)
	if d.ParentID != "root" || d.DisplayName == "设计稿" || d.Children != 1 {
		t.Fatal("restore fallback/rename")
	}
	e.call("DELETE", "shares/share", "", 204, nil)
	e.call("GET", "shares/share", "", 404, nil)
	e.call("DELETE", "files/folder", "", 204, nil)
	e.call("DELETE", "trash/folder", "", 204, nil)
	e.checkInt(1, "SELECT ref_count FROM objects WHERE id='obj'")
	e.checkInt(12, "SELECT quota_used_bytes FROM users WHERE id='owner'")
	e.call("DELETE", "files/other?permanent=true", "", 204, nil)
	e.checkInt(0, "SELECT quota_used_bytes FROM users WHERE id='owner'")
	e.checkInt(0, "SELECT ref_count FROM objects WHERE id='obj'")
	e.checkInt(1, "SELECT COUNT(*) FROM jobs WHERE kind='purge_objects'")
}

func TestExpiredTrashAndUserCascade(t *testing.T) {
	for _, purge := range []bool{true, false} {
		e := newAdminEnv(t)
		e.seedFiles()
		if purge {
			e.svc.runner = jobs.NewRunner(e.db, storage.NewRegistry(e.db, e.cfg), nil)
			e.call("DELETE", "files/folder", "", 204, nil)
			e.call("DELETE", "files/other", "", 204, nil)
			e.exec("UPDATE nodes SET purge_at='2000-01-01T00:00:00Z' WHERE deleted_at IS NOT NULL")
			var stats map[string]any
			e.call("POST", "trash/purge-expired", "", 200, &stats)
			if stats["released_bytes"] != "24" || stats["purged_count"] != float64(2) || stats["purged_objects"] != float64(1) || stats["cleanup_pending"] != false {
				t.Fatalf("purge stats: %v", stats)
			}
			e.checkInt(0, "SELECT COUNT(*) FROM objects")
		} else {
			now := domain.NowUTC()
			e.insertSession("s", "owner", false)
			e.exec(`INSERT INTO cloud_connections(id,user_id,provider_key,remote_subject,status,created_at,updated_at) VALUES('conn','owner','onedrive','subject','connected',?,?)`, now, now)
			e.exec(`INSERT INTO upload_sessions(id,user_id,display_name,normalized_name,policy_id,storage_key,total_size_bytes,operation_id,expires_at,created_at,updated_at) VALUES('upload','owner','x','x','pol-local','x',10,'op',?,?,?)`, now, now, now)
			e.call("DELETE", "users/owner", "", 204, nil)
			e.checkInt(0, "SELECT ref_count FROM objects WHERE id='obj'")
			for _, table := range []string{"shares", "node_versions", "sessions", "cloud_connections", "upload_sessions"} {
				e.checkInt(0, "SELECT COUNT(*) FROM "+table)
			}
		}
		e.checkInt(0, "SELECT COUNT(*) FROM nodes WHERE owner_id='owner'")
		e.checkInt(1, "SELECT COUNT(*) FROM nodes WHERE owner_id='usr-admin'")
		e.db.Close()
	}
}

func TestAdminJobStateAndAudit(t *testing.T) {
	e := newAdminEnv(t)
	now := domain.NowUTC()
	e.exec(`INSERT INTO jobs(id,user_id,kind,status,attempt,error_message,payload_json,created_at,updated_at)
 VALUES('job','usr-admin','test','failed',5,'password=sensitive-value','{"token":"private-session"}',?,?)`, now, now)
	var result page[job]
	e.call("GET", "jobs?status=failed&kind=test&q=admin", "", 200, &result)
	if result.Total != 1 || result.Items[0].Attempt != 5 {
		t.Fatal("job list")
	}
	var j job
	e.call("POST", "jobs/job/retry", "", 200, &j)
	if j.Status != "queued" || j.Attempt != 0 {
		t.Fatal("job retry")
	}
	e.call("POST", "jobs/job/retry", "", 409, nil)
	e.call("POST", "jobs/job/cancel", "", 200, &j)
	if j.Status != "canceled" {
		t.Fatal("job cancel")
	}
	e.checkInt(2, "SELECT COUNT(*) FROM audit_logs WHERE action IN ('admin.job.retry','admin.job.cancel') AND actor_role='admin'")
}

func TestAdminCopyProgressAndRetry(t *testing.T) {
	e := newAdminEnv(t)
	now := domain.NowUTC()
	for kind, status := range map[string]string{"file_copy": "paused", "share_save": "failed"} {
		e.exec(`INSERT INTO jobs(id,user_id,kind,status,attempt,progress,payload_json,result_json,created_at,updated_at)
			VALUES(?,'owner',?,?,7,50,'{"name":"sensitive-value"}',
			'{"completed_files":2,"total_files":4,"copied_bytes":"9007199254740993","total_bytes":"18014398509481986","node_id":"sensitive-value","parent_id":"private-session","display_name":"private-extract","source":"sensitive-value"}',?,?)`,
			kind, kind, status, now, now)
	}
	var list page[domain.JobDTO]
	e.call("GET", "jobs", "", 200, &list)
	if list.Total != 2 {
		t.Fatalf("jobs: %+v", list)
	}
	for _, j := range list.Items {
		if j.Payload != nil || len(j.Result) != 4 || j.Result["completed_files"] != float64(2) || j.Result["total_files"] != float64(4) ||
			j.Result["copied_bytes"] != "9007199254740993" || j.Result["total_bytes"] != "18014398509481986" {
			t.Fatalf("admin progress: %+v", j)
		}
	}
	var resumed domain.JobDTO
	e.call("POST", "jobs/file_copy/retry", "", 200, &resumed)
	if resumed.Status != "queued" || resumed.Attempt != 7 || resumed.Progress != 50 || len(resumed.Result) != 4 {
		t.Fatalf("resume: %+v", resumed)
	}
	e.exec("UPDATE jobs SET status='running',attempt=8 WHERE id='file_copy'")
	e.call("POST", "jobs/file_copy/cancel", "", 200, nil)
	for id, attempt := range map[string]int{"file_copy": 8, "share_save": 7} {
		var j domain.JobDTO
		e.call("POST", "jobs/"+id+"/retry", "", 200, &j)
		if j.Status != "queued" || j.Progress != 0 || j.Result != nil || j.Attempt != attempt {
			t.Fatalf("retry: %+v", j)
		}
	}
	e.checkInt(4, "SELECT COUNT(*) FROM audit_logs WHERE action IN ('admin.job.retry','admin.job.cancel') AND actor_role='admin'")

	// Active/queued job cannot be deleted (409), canceled/failed job can be deleted (204 + audited)
	e.call("DELETE", "jobs/file_copy", "", 409, nil)
	e.call("POST", "jobs/file_copy/cancel", "", 200, nil)
	e.call("DELETE", "jobs/file_copy", "", 204, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM jobs WHERE id='file_copy'")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.job.delete' AND target_id='file_copy'")
}
