package shares

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/meowpan/server/internal/domain"
)

const submissionURL = "/api/v1/share-submissions"
const dropRule = `{"node_id":"docs","subject_type":"anonymous","allow":["create"]}`

func submissionHarness(t *testing.T) (*sharesHarness, string, string) {
	t.Helper()
	h, sh, path := collaborationHarness(t)
	expect(t, access(h, sh.ID, 1, false, 0, dropRule), 204)
	return h, sh.ID, path
}

func dropFile(h *sharesHarness, path, parent, name, content string) {
	h.t.Helper()
	target := path + "/content?auth_version=2&parent_id=" + parent + "&name=" + url.QueryEscape(name)
	resp := expect(h.t, h.do("PUT", target, "", content, map[string]string{"If-Match": "1", "Content-Type": "text/plain"}), 200)
	if !decodeData[map[string]bool](h.t, resp)["pending"] {
		h.t.Fatal("submission published before review")
	}
}

func inboxPage(h *sharesHarness, query string) submissionPage {
	h.t.Helper()
	return decodeData[submissionPage](h.t, expect(h.t, h.do("GET", submissionURL+"?"+query, "usr-a", ""), 200))
}

func TestSubmissionInboxPages(t *testing.T) {
	h, shareID, path := submissionHarness(t)
	dropFile(h, path, "team", "CAFÉ_%!.txt", "alpha")
	dropFile(h, path, "team", "CAFÉab!.txt", "beta")
	dropFile(h, path, "docs", "notes.txt", "docs")
	other := h.createShare("usr-a", `{"node_id":"docs"}`)
	expect(t, access(h, other.ID, 1, false, 0, dropRule), 204)
	dropFile(h, "/api/v1/public/shares/"+other.Token, "team", "notes.txt", "other")
	execute(h, "UPDATE share_submissions SET created_at='2026-01-01T00:00:00Z'")

	old := decodeData[[]submissionItem](t, expect(t, h.do("GET", submissionURL, "usr-a", ""), 200))
	if len(old) != 4 {
		t.Fatalf("legacy list: %+v", old)
	}
	for i, q := range []string{"limit=2", "page=9&limit=2"} {
		p := inboxPage(h, q)
		if p.Page != i+1 || p.Limit != 2 || p.TotalPages != 2 || p.Total != 4 || p.AllTotal != 4 || len(p.Items) != 2 {
			t.Fatalf("page %s: %+v", q, p)
		}
		for j, item := range p.Items {
			k := 2*i + j
			if item != old[k] || !item.CanApprove || k > 0 && old[k-1].ID <= item.ID {
				t.Fatalf("unstable item %d: %+v", k, item)
			}
		}
	}
	p := inboxPage(h, "q="+url.QueryEscape("café_%!"))
	if p.Limit != 10 || p.Total != 1 || p.AllTotal != 4 || len(p.Items) != 1 {
		t.Fatalf("literal name filter: %+v", p)
	}
	item := p.Items[0]
	if item.DisplayName != "CAFÉ_%!.txt" || item.SizeBytes != 5 || item.ParentID != "team" || item.ParentName != "Team" || item.ShareID != shareID || item.CreatedAt == "" {
		t.Fatalf("submission fields: %+v", item)
	}
	p = inboxPage(h, "share_id="+shareID+"&q=TEAM")
	if p.Total != 2 || p.AllTotal != 4 || len(p.Items) != 2 {
		t.Fatalf("parent and link filter: %+v", p)
	}
	p = inboxPage(h, "share_id=missing")
	if p.Total != 0 || p.AllTotal != 4 || p.Page != 1 || p.TotalPages != 0 || p.Items == nil || len(p.Items) != 0 {
		t.Fatalf("empty link: %+v", p)
	}
	foreign := decodeData[submissionPage](t, expect(t, h.do("GET", submissionURL+"?share_id="+shareID, "usr-b", ""), 200))
	if foreign.Total != 0 || foreign.AllTotal != 0 || len(foreign.Items) != 0 {
		t.Fatalf("foreign list: %+v", foreign)
	}
	expect(t, h.do("GET", submissionURL+"?page=0", "usr-a", ""), 400)
	expect(t, h.do("GET", submissionURL+"?limit=-1", "usr-a", ""), 400)
}

func TestSubmissionReviewDestination(t *testing.T) {
	h, shareID, path := submissionHarness(t)
	dropFile(h, path, "team", "incoming.txt", "note")
	check := func(canApprove bool) string {
		t.Helper()
		p := inboxPage(h, "page=1")
		if len(p.Items) != 1 || p.Items[0].CanApprove != canApprove {
			t.Fatalf("expected can_approve=%t: %+v", canApprove, p)
		}
		return submissionURL + "/" + p.Items[0].ID
	}
	const accept = `{"approve":true}`
	execute(h, "UPDATE nodes SET parent_id='root' WHERE id='team'")
	expect(t, h.do("POST", check(false), "usr-a", accept), 403)
	execute(h, "UPDATE nodes SET parent_id='docs',locked=1 WHERE id='team'")
	expect(t, h.do("POST", check(false), "usr-a", accept), 423)
	execute(h, "UPDATE nodes SET locked=0,deleted_at=? WHERE id='team'", domain.NowUTC())
	expect(t, h.do("POST", check(false), "usr-a", accept), 404)
	execute(h, "UPDATE nodes SET deleted_at=NULL WHERE id='team'")
	endpoint := check(true)
	execute(h, `INSERT INTO webdav_accounts(id,user_id,name,username,password_hash,root_path,read_only,created_at)
 VALUES('dav','usr-a','test','test','','/',0,?)`, domain.NowUTC())
	execute(h, `INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at)
 VALUES('usr-a','docs','dav','test','infinity',4102444800)`)
	expect(t, h.do("POST", endpoint, "usr-a", accept), 423)
	execute(h, "DELETE FROM dav_locks WHERE account_id='dav'")
	expect(t, h.do("DELETE", "/api/v1/shares/"+shareID, "usr-a", ""), 204)
	expect(t, h.do("POST", check(true), "usr-a", accept), 204)
	expect(t, h.do("POST", endpoint, "usr-a", `{"approve":false}`), 404)
}

func TestSubmissionReviewConflict(t *testing.T) {
	h, shareID, path := submissionHarness(t)
	dropFile(h, path, "team", "report.txt", "incoming")
	item := inboxPage(h, "page=1").Items[0]
	endpoint := submissionURL + "/" + item.ID
	expect(t, h.do("POST", endpoint, "usr-b", `{"approve":false}`), 404)
	expect(t, h.do("POST", endpoint, "usr-b", `{"approve":true}`), 404)
	for _, body := range []string{
		`{}`, `{"approve":true,"conflict":"overwrite"}`, `{"approve":false,"conflict":"keep_both"}`,
		`{"approve":true,"display_name":"new.txt","conflict":"keep_both"}`,
		`{"approve":true,"display_name":"../report.txt"}`, `{"approve":true,"display_name":"  "}`,
		`{"approve":true,"display_name":"new.pdf"}`, `{"approve":true,"display_name":"new"}`,
		`{"approve":true,"display_name":"` + strings.Repeat("x", 252) + `.txt"}`,
	} {
		expect(t, h.do("POST", endpoint, "usr-a", body), 400)
	}
	conflict := expect(t, h.do("POST", endpoint, "usr-a", `{"approve":true}`), 409)
	if decodeError(t, conflict).Code != domain.CodeNameConflict || string(expect(t, h.do("GET", endpoint, "usr-a", ""), 200).Body) != "incoming" {
		t.Fatal("conflict did not preserve pending content")
	}
	expect(t, h.do("POST", endpoint, "usr-a", `{"approve":true,"display_name":"  cafe\u0301.TXT  "}`), 204)
	var name, normalized, parent string
	var size, used, audits int
	err := h.db.QueryRow(t.Context(), `SELECT n.display_name,n.normalized_name,n.parent_id,v.size_bytes,u.quota_used_bytes,
 (SELECT COUNT(*) FROM audit_logs WHERE action='share.approve' AND actor_id='usr-a' AND target_id=?)
 FROM nodes n JOIN users u ON u.id=n.owner_id JOIN node_versions v ON v.node_id=n.id AND v.object_id=n.object_id
 WHERE n.id=? AND v.version_no=1 AND v.etag=n.etag`, shareID, item.ID).Scan(&name, &normalized, &parent, &size, &used, &audits)
	if err != nil || name != "café.TXT" || normalized != name || parent != "team" || size != 8 || used != 8 || audits != 1 {
		t.Fatalf("accepted file: %q %q %s %d %d %d %v", name, normalized, parent, size, used, audits, err)
	}
}

func TestSubmissionConcurrentKeepBoth(t *testing.T) {
	h, shareID, path := submissionHarness(t)
	long := strings.Repeat("文", 83) + "ab.txt"
	for _, name := range []string{"report.txt", "report.txt", long, long} {
		dropFile(h, path, "team", name, "incoming")
	}
	p := inboxPage(h, "page=1")
	if len(p.Items) != 4 {
		t.Fatalf("pending: %+v", p)
	}
	responses := make(chan testResponse, len(p.Items))
	for _, item := range p.Items {
		go func() {
			responses <- h.do("POST", submissionURL+"/"+item.ID, "usr-a", `{"approve":true,"conflict":"keep_both"}`)
		}()
	}
	for range p.Items {
		expect(t, <-responses, 204)
	}
	names := map[string]bool{}
	for _, item := range p.Items {
		var name string
		err := h.db.QueryRow(t.Context(), "SELECT display_name FROM nodes WHERE id=? AND parent_id='team' AND display_name=normalized_name", item.ID).Scan(&name)
		if err != nil || len(name) > 255 || !utf8.ValidString(name) || !strings.HasSuffix(name, ".txt") || names[name] {
			t.Fatalf("kept name %q: %v", name, err)
		}
		names[name] = true
	}
	if !names[long] || !names["report (2).txt"] || !names["report (3).txt"] || inboxPage(h, "page=1").Total != 0 {
		t.Fatalf("kept names: %v", names)
	}
	expect(t, access(h, shareID, 2, true, 0, ""), 204)
	if string(expect(t, h.do("GET", path+"/download?node_id=report", "", ""), 200).Body) != "first" {
		t.Fatal("overwrote existing file")
	}
}

func TestSubmissionRejectAfterPurge(t *testing.T) {
	h, shareID, path := submissionHarness(t)
	dropFile(h, path, "docs", "incoming.txt", "rejected")
	execute(h, "DELETE FROM nodes WHERE id IN ('docs','team','report')")
	p := inboxPage(h, "share_id="+shareID)
	if len(p.Items) != 1 || p.Items[0].ParentName != "" || p.Items[0].CanApprove {
		t.Fatalf("purged destination: %+v", p)
	}
	endpoint := submissionURL + "/" + p.Items[0].ID
	expect(t, h.do("POST", endpoint, "usr-a", `{"approve":true}`), 404)
	responses := make(chan testResponse, 2)
	for range 2 {
		go func() { responses <- h.do("POST", endpoint, "usr-a", `{"approve":false}`) }()
	}
	a, b := <-responses, <-responses
	if min(a.Status, b.Status) != 204 || max(a.Status, b.Status) != 404 {
		t.Fatalf("concurrent rejection: %d, %d", a.Status, b.Status)
	}
	var used, garbage, audits int
	err := h.db.QueryRow(t.Context(), `SELECT quota_used_bytes,
 (SELECT COUNT(*) FROM objects WHERE ref_count=0 AND purge_after IS NOT NULL),
 (SELECT COUNT(*) FROM audit_logs WHERE action='share.reject' AND actor_id='usr-a' AND target_id=?)
 FROM users WHERE id='usr-a'`, shareID).Scan(&used, &garbage, &audits)
	if err != nil || used != 0 || garbage != 1 || audits != 1 {
		t.Fatalf("used=%d garbage=%d audits=%d err=%v", used, garbage, audits, err)
	}
}
