package admin

import (
	"strings"
	"testing"
)

func TestReportDisposition(t *testing.T) {
	e := newAdminEnv(t)
	e.seedFiles()
	body := []byte(`{"target":"user","share_id":"share","reason":"privacy","description":"公开了我的电话号码"}`)
	rec := e.do("POST", "/api/v1/public/reports", body, "", "")
	if rec.Code != 201 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if e.do("GET", "/api/v1/admin/reports", nil, "owner", "user").Code != 403 {
		t.Fatal("reports visible to non-admin")
	}
	var p page[abuseReport]
	e.call("GET", "reports?status=pending&target=user&q=Owner", "", 200, &p)
	if len(p.Items) != 1 || p.Items[0].Owner != "owner" {
		t.Fatal("owner must come from the referenced share")
	}
	path := "reports/" + p.Items[0].ID
	checkStatus := func(status string) {
		t.Helper()
		var result map[string]any
		decodeData(t, e.do("GET", "/api/v1/public/"+path, nil, "", ""), &result)
		if len(result) != 3 || result["status"] != status || result["created_at"] == nil || (result["reviewed_at"] == nil) != (status == "pending") {
			t.Fatal("unexpected public receipt", result)
		}
	}
	checkStatus("pending")
	e.call("PATCH", path, `{"status":"revoked","resolution":"已确认"}`, 200, nil)
	checkStatus("revoked")
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='share' AND revoked_at IS NOT NULL")
	e.call("PATCH", path, `{"status":"dismissed","resolution":"撤销处理"}`, 409, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.report.revoked'")
	if e.do("POST", "/api/v1/public/reports", body, "", "").Code != 400 {
		t.Fatal("revoked share accepted")
	}
}

func TestArchiveDownloadAndDelete(t *testing.T) {
	e := newAdminEnv(t)
	e.exec(`INSERT INTO audit_logs(id,occurred_at,action,details_json) VALUES ('old','2025-01-01T12:00:00Z','create','{"password":"sensitive-value"}'), ('new','2025-01-02T00:00:00Z','edit','{}')`)
	var a auditArchive
	e.call("POST", "audit-archives", `{"before_date":"2025-01-02"}`, 201, &a)
	if a.Count != 1 {
		t.Fatal("unexpected cutoff")
	}
	e.call("POST", "audit-archives", `{"before_date":"2025-01-02"}`, 400, nil)
	rec := e.do("GET", "/api/v1/admin/audit-archives/"+a.ID, nil, "usr-admin", "admin")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"id":"old"`) || strings.Contains(rec.Body.String(), "sensitive-value") {
		t.Fatal("missing event or secret in export")
	}
	e.call("DELETE", "audit-archives/"+a.ID, "", 204, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM audit_logs WHERE id='old'")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE id='new'")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.audit.purge'")
}

func TestAnnouncementRevision(t *testing.T) {
	e := newAdminEnv(t)
	get := func() map[string]string {
		var data map[string]string
		decodeData(t, e.do("GET", "/api/v1/announcement", nil, "usr-admin", "admin"), &data)
		return data
	}
	e.call("PATCH", "settings", `{"site_announcement":"欢迎"}`, 200, nil)
	v := get()
	if v["message"] != "欢迎" {
		t.Fatal(v)
	}
	payload := []byte(`{"revision":"` + v["revision"] + `"}`)
	if e.do("POST", "/api/v1/announcement/read", payload, "usr-admin", "admin").Code != 204 || get()["message"] != "" {
		t.Fatal("read state")
	}
	e.call("PATCH", "settings", `{"site_announcement":"维护通知"}`, 200, nil)
	stale := e.do("POST", "/api/v1/announcement/read", payload, "usr-admin", "admin")
	if current := get(); stale.Code != 409 || current["message"] != "维护通知" {
		t.Fatalf("new message hidden by old read: %d %s %v %v", stale.Code, stale.Body.String(), v, current)
	}
}
