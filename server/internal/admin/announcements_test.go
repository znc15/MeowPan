package admin

import (
	"fmt"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

const announcementsPath = "/api/v1/announcements"

func (e *adminEnv) memberPage(uid, query string) db.AnnouncementPageDTO {
	e.t.Helper()
	rec := e.do("GET", announcementsPath+query, nil, uid, "user")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "group_ids") {
		e.t.Fatal(rec.Code, rec.Body.String())
	}
	var p db.AnnouncementPageDTO
	decodeData(e.t, rec, &p)
	return p
}

func (e *adminEnv) confirm(uid string, a announcement, want int) {
	e.t.Helper()
	rec := e.do("POST", announcementsPath+"/"+a.ID+"/read", []byte(fmt.Sprintf(`{"revision":%d}`, a.Revision)), uid, "user")
	if rec.Code != want || want == 409 && decodeErr(e.t, rec).Code != domain.CodeVersionConflict {
		e.t.Fatalf("%s read: got %d want %d (%s)", a.Title, rec.Code, want, rec.Body.String())
	}
}

func TestAnnouncementsAudienceAndSchedule(t *testing.T) {
	e := newAdminEnv(t)
	const uid = "member"
	e.insertUser(uid, "member@example.test", "成员", "grp-user", "user", "active", 100, 0)
	create := func(body string) announcement {
		t.Helper()
		var a announcement
		e.call("POST", "announcements", body, 201, &a)
		return a
	}
	draft := create(`{"title":"草稿","content":"第一行\n第二行"}`)
	if draft.Popup || draft.State != "draft" || draft.Revision != 1 || draft.Content != "第一行\n第二行" {
		t.Fatal(draft)
	}
	scheduled := create(`{"title":"未来","content":"提醒","status":"published","starts_at":"2090-01-01T08:00:00+08:00","popup":true}`)
	expired := create(`{"title":"历史","content":"已结束","status":"published","ends_at":"2001-08-09T11:00:00Z"}`)
	private := create(`{"title":"仅管理组","content":"内部","group_ids":["grp-admin"],"status":"published","ends_at":"2080-06-06T00:00:00Z","popup":true}`)
	if p := e.memberPage(uid, ""); p.Total != 0 || p.Unread != 0 || p.Items == nil || p.Limit != 10 || p.NextChangeAt == nil || *p.NextChangeAt != "2090-01-01T00:00:00.000000000Z" {
		t.Fatal(p)
	}
	for _, a := range []announcement{draft, scheduled, expired, private} {
		e.confirm(uid, a, 409)
	}
	pin := create(`{"title":"维护","content":"优先","status":"published","group_ids":["grp-user","grp-user"],"ends_at":"2088-01-02T00:00:00Z","pinned":true,"popup":true}`)
	all := create(`{"title":"更新","content":"次要","status":"published","popup":true}`)
	create(`{"title":"普通","content":"无需弹窗","status":"published"}`)
	if p := e.memberPage(uid, "?page=1&limit=1"); p.Total != 3 || p.TotalPages != 3 || p.Unread != 3 || len(p.Items) != 1 || p.Items[0].ID != pin.ID || p.NextChangeAt == nil || *p.NextChangeAt != *pin.EndsAt {
		t.Fatal(p)
	}
	checkSummary := func(unread int, popup string, next string) {
		t.Helper()
		s, err := db.AnnouncementSummary(t.Context(), e.db, uid)
		if err != nil || s.Unread != unread || s.NextChangeAt == nil || *s.NextChangeAt != next ||
			(popup == "") != (s.Popup == nil) || s.Popup != nil && (s.Popup.ID != popup || s.Popup.ReadAt != nil) {
			t.Fatal(s, err)
		}
	}
	checkSummary(3, pin.ID, *pin.EndsAt)
	e.confirm(uid, pin, 204)
	checkSummary(2, all.ID, *pin.EndsAt)
	e.confirm(uid, all, 204)
	checkSummary(1, "", *pin.EndsAt)
	if p := e.memberPage(uid, "?page=4&limit=1"); p.Total != 3 || p.Unread != 1 || len(p.Items) != 0 {
		t.Fatal(p)
	}
	e.exec("UPDATE users SET group_id='grp-admin' WHERE id=?", uid)
	e.confirm(uid, pin, 409)
	checkSummary(2, private.ID, *private.EndsAt)
	for _, a := range e.memberPage(uid, "").Items {
		if a.ID == pin.ID {
			t.Fatal("previous group visible")
		}
	}
	e.exec("UPDATE announcements SET ends_at='2000-01-01T00:00:00.000000000Z' WHERE id=?", all.ID)
	e.confirm(uid, all, 409)
	e.checkInt(2, "SELECT COUNT(*) FROM announcement_receipts")
}

func TestAnnouncementsReceiptsAndConflicts(t *testing.T) {
	e := newAdminEnv(t)
	const uid = "usr-admin"
	var a announcement
	e.call("POST", "announcements", `{"title":"公告","content":"100%","status":"published","group_ids":["grp-admin","grp-user"],"popup":true}`, 201, &a)
	path := "announcements/" + a.ID
	e.confirm(uid, a, 204)
	first := e.memberPage(uid, "").Items[0].ReadAt
	e.confirm(uid, a, 204)
	p := e.memberPage(uid, "")
	if p.Unread != 0 || first == nil || p.Items[0].ReadAt == nil || *first != *p.Items[0].ReadAt {
		t.Fatal(p)
	}
	var list page[announcement]
	e.call("GET", "announcements?status=active&q=%25&page=1&limit=1", "", 200, &list)
	if list.Total != 1 || list.Items[0].ReadCount != 1 {
		t.Fatal(list)
	}
	e.call("PATCH", path, `{"revision":1,"title":"公告","group_ids":["grp-user","grp-admin"]}`, 200, &a)
	if a.Revision != 1 || a.ReadCount != 1 {
		t.Fatal(a)
	}
	var next announcement
	e.call("PATCH", path, `{"revision":1,"content":"新内容","group_ids":[]}`, 200, &next)
	if next.Revision != 2 || next.ReadCount != 0 || !next.Popup || next.State != "active" {
		t.Fatal(next)
	}
	e.call("PATCH", path, `{"revision":1,"title":"覆盖"}`, 409, nil)
	e.call("DELETE", path+"?revision=1", "", 409, nil)
	e.confirm(uid, a, 409)
	if p := e.memberPage(uid, ""); p.Unread != 1 || p.Items[0].ReadAt != nil {
		t.Fatal(p)
	}
	e.confirm(uid, next, 204)
	e.call("GET", path, "", 200, &next)
	if next.ReadCount != 1 || next.Content != "新内容" {
		t.Fatal(next)
	}
	e.checkInt(2, "SELECT COUNT(*) FROM announcement_receipts")
	var offline announcement
	e.call("PATCH", path, `{"revision":2,"status":"withdrawn"}`, 200, &offline)
	e.confirm(uid, offline, 409)
	if s, err := db.AnnouncementSummary(t.Context(), e.db, uid); err != nil || s.Unread != 0 || s.Popup != nil || s.NextChangeAt != nil {
		t.Fatal(s, err)
	}
	e.call("DELETE", path+"?revision=3", "", 204, nil)
	e.call("GET", path, "", 404, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM announcement_receipts")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.announcement.create' AND target_id=?", a.ID)
	e.checkInt(3, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.announcement.update' AND target_id=?", a.ID)
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.announcement.delete' AND target_id=?", a.ID)
}

func TestAnnouncementsValidationAndPermissions(t *testing.T) {
	e := newAdminEnv(t)
	for _, body := range []string{
		`{"title":"公告","content":"<img src=x onerror=alert(1)>"}`,
		`{"title":"<SCRIPT>alert(1)</SCRIPT>","content":"内容"}`,
		`{"title":" ","content":"内容"}`,
		`{"title":"公告","content":"内容","group_ids":["missing"]}`,
		`{"title":"公告","content":"内容","status":"active"}`,
		`{"title":"公告","content":"内容","starts_at":"2026-05-15T08:00:00+08:00","ends_at":"2026-05-15T00:00:00Z"}`,
	} {
		e.call("POST", "announcements", body, 400, nil)
	}
	e.checkInt(0, "SELECT COUNT(*) FROM announcements")
	if e.do("GET", announcementsPath, nil, "", "").Code != 401 || e.do("GET", announcementsPath+"?page=0", nil, "usr-admin", "admin").Code != 400 {
		t.Fatal("member access or page")
	}
	for _, method := range []string{"GET", "POST", "PATCH", "DELETE"} {
		path := "/api/v1/admin/announcements"
		if method == "PATCH" || method == "DELETE" {
			path += "/sample"
		}
		if e.do(method, path, nil, "member", "user").Code != 403 {
			t.Fatal(method)
		}
	}
	var a announcement
	e.call("POST", "announcements", `{"title":"定时","content":"1 < 2 & 3 > 2","starts_at":"2090-01-01T00:00:00Z","status":"published"}`, 201, &a)
	var list page[announcement]
	e.call("GET", "announcements?status=scheduled", "", 200, &list)
	if list.Total != 1 || list.Items[0].State != "scheduled" {
		t.Fatal(list)
	}
	e.call("PATCH", "announcements/"+a.ID, `{"revision":1,"starts_at":null}`, 200, &a)
	if a.State != "active" || a.StartsAt != nil {
		t.Fatal(a)
	}
}
