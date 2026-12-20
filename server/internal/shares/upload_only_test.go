package shares

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/domain"
)

func TestUploadOnlyFolder(t *testing.T) {
	h, _, _ := collaborationHarness(t)
	execute(h, `UPDATE nodes SET custom_meta_json='{"internal":"private"}',tags_json='["hidden"]' WHERE id='docs'`)
	for _, body := range []string{`{"node_id":"report","upload_only":true}`, `{"node_ids":["docs"],"upload_only":true}`} {
		expect(t, h.do("POST", "/api/v1/shares", "usr-a", body), 400)
	}
	execute(h, "UPDATE nodes SET locked=1 WHERE id='team'")
	expect(t, h.do("POST", "/api/v1/shares", "usr-a", `{"node_id":"team","upload_only":true}`), 400)
	execute(h, "UPDATE nodes SET locked=0 WHERE id='team'")
	expect(t, h.do("POST", "/api/v1/shares", "usr-b", `{"node_id":"docs","upload_only":true}`), 404)
	sh := h.createShare("usr-a", `{"node_id":"docs","upload_only":true,"allow_download":true,"allow_preview":true}`)
	if !sh.UploadOnly || sh.AllowDownload || sh.AllowPreview || sh.IsCollection {
		t.Fatal("incorrect request flags")
	}
	owner := "/api/v1/shares/" + sh.ID
	expect(t, h.do("GET", owner+"/access", "usr-a", ""), 403)
	expect(t, access(h, sh.ID, 1, true, 50, groupRule), 403)
	list := decodeData[sharePage](t, expect(t, h.do("GET", "/api/v1/shares?page=1", "usr-a", ""), 200))
	var found bool
	for _, item := range list.Items {
		if item.ID == sh.ID {
			found = item.UploadOnly
		}
	}
	if !found {
		t.Fatal("missing upload-only flag in owner list")
	}
	root := "/api/v1/public/shares/" + sh.Token
	headers := map[string]string{"If-Match": "1", "Content-Type": "text/plain"}
	upload := root + "/content?parent_id=docs&auth_version=1&name=report.txt"
	execute(h, `INSERT INTO notify_subscriptions(id,user_id,channel,destination) SELECT 'sub',id,'email',email FROM users WHERE id='usr-a'`)
	for _, uid := range []string{"", "usr-b", "usr-a"} {
		resp := expect(t, h.do("GET", root, uid, ""), 200)
		data := decodeData[map[string]any](t, resp)
		if data["upload_only"] != true || data["max_upload_bytes"] != "104857600" || data["children"] != nil ||
			data["allow_preview"] != false || data["allow_download"] != false || strings.Contains(string(resp.Body), "private") || strings.Contains(string(resp.Body), "hidden") {
			t.Fatal("unexpected request metadata")
		}
		node := decodeData[struct {
			Node guestNodeDTO `json:"node"`
		}](t, resp).Node
		if len(node.Actions) != 1 || node.Actions[0] != "create" || node.ID != "docs" {
			t.Fatal("wrong request capabilities")
		}
		for _, path := range []string{"?node_id=team", "/children", "/children?parent_id=team", "/archive", "/preview?node_id=report", "/download?node_id=report"} {
			expect(t, h.do("GET", root+path, uid, ""), 403)
		}
		expect(t, h.do("PUT", root+"/content?parent_id=team&auth_version=1&name=x", uid, "x", headers), 403)
		expect(t, h.do("PUT", root+"/content?node_id=report&auth_version=1", uid, "x", headers), 403)
		for _, m := range []string{"PATCH", "DELETE"} {
			expect(t, h.do(m, root+"/nodes/docs?auth_version=1", uid, `{"display_name":"move"}`, headers), 403)
		}
		if uid != "" {
			expect(t, h.do("POST", root+"/reshare?node_id=docs&auth_version=1", uid, "{}", headers), 403)
			expect(t, h.do("POST", root+"/save?background=1", uid, saveBody("docs", "root", 1, 1)), 403)
		}
		expect(t, h.do("PUT", upload, uid, "x", map[string]string{"If-Match": "3"}), 412)
		result := decodeData[map[string]bool](t, expect(t, h.do("PUT", upload, uid, "sent", headers), 200))
		if !result["pending"] {
			t.Fatal("upload published without recipient approval")
		}
	}
	assertCount := func(query string, want int) {
		t.Helper()
		var got int
		if err := h.db.QueryRow(t.Context(), query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s got %d want %d: %v", query, got, want, err)
		}
	}
	assertCount("SELECT count(*) FROM nodes WHERE display_name='report.txt'", 1)
	assertCount("SELECT count(*) FROM share_submissions WHERE owner_id='usr-a'", 3)
	assertCount("SELECT count(*) FROM share_submissions WHERE submitted_by IS NULL", 1)
	assertCount("SELECT count(*) FROM share_submissions WHERE submitted_by='usr-b'", 1)
	assertCount("SELECT quota_used_bytes FROM users WHERE id='usr-a'", 12)
	assertCount("SELECT quota_used_bytes FROM users WHERE id='usr-b'", 0)
	assertCount("SELECT count(*) FROM notify_events WHERE event_type='share.submitted' AND user_id='usr-a' AND detail='Docs'", 1)
	assertCount("SELECT count(*) FROM notify_deliveries", 0)
	execute(h, "UPDATE notify_events SET read_at=occurred_at")
	expect(t, h.do("PUT", upload, "", "another", headers), 200)
	assertCount("SELECT count(*) FROM notify_events WHERE event_type='share.submitted'", 2)
	expect(t, h.do("DELETE", owner, "usr-a", ""), 204)
	expect(t, h.do("PUT", upload, "", "late", headers), 404)
	assertCount("SELECT count(*) FROM share_submissions", 4)
	var memberID string
	if err := h.db.QueryRow(t.Context(), "SELECT id FROM share_submissions WHERE submitted_by='usr-b'").Scan(&memberID); err != nil {
		t.Fatal(err)
	}
	expect(t, h.do("POST", "/api/v1/share-submissions/"+memberID, "usr-a", `{"approve":true}`), 204)
	assertCount("SELECT count(*) FROM node_versions WHERE author_id='usr-b' AND note='submission'", 1)
}

type requestStorage struct {
	*saveStorage
	stop func()
	key  string
}

func (d *requestStorage) PutObject(ctx context.Context, key, mime string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
	meta, err := d.diskStorage.PutObject(ctx, key, mime, r, size)
	if err == nil {
		d.key = key
		d.stop()
	}
	return meta, err
}

func TestFileRequestRecheck(t *testing.T) {
	h, _, _ := collaborationHarness(t)
	sh := h.createShare("usr-a", `{"node_id":"docs","upload_only":true,"password":"Box2026"}`)
	root := "/api/v1/public/shares/" + sh.Token
	path := root + "/content?parent_id=docs&name=invoice.txt&auth_version=1"
	headers := map[string]string{"If-Match": "1"}
	expect(t, h.do("PUT", path, "", "1", headers), 403)
	gate := decodeData[map[string]any](t, expect(t, h.do("GET", root, "", ""), 200))
	if gate["node"] != nil || gate["locked"] != true || gate["upload_only"] != true {
		t.Fatal("missing gate")
	}
	res := expect(t, h.do("POST", root+"/unlock", "", `{"code":"Box2026"}`), 200)
	headers["Cookie"] = cookieFromResponse(t, res, "meowpan_share_"+sh.ID)
	driver := &requestStorage{saveStorage: &saveStorage{diskStorage: h.driver}, stop: func() { execute(h, "UPDATE shares SET revoked_at=created_at WHERE id=?", sh.ID) }}
	mux := http.NewServeMux()
	NewService(h.db, h.cfg, memberAuth{&fakeAuth{}, auth.NewService(h.db, h.cfg)}, &fakeRegistry{driver: driver}).RegisterRoutes(mux)
	h.handler = mux
	expect(t, h.do("PUT", path, "", "invoice", headers), 404)
	var used, reserved, pending, alerts int
	err := h.db.QueryRow(t.Context(), `SELECT quota_used_bytes,quota_reserved_bytes,(SELECT COUNT(*) FROM share_submissions),
		(SELECT COUNT(*) FROM notify_events WHERE event_type='share.submitted') FROM users WHERE id='usr-a'`).Scan(&used, &reserved, &pending, &alerts)
	if err != nil || used+reserved+pending+alerts != 0 || driver.key == "" {
		t.Fatal("revoked submission leaked", err, used, reserved, pending, alerts)
	}
	if _, err := os.Stat(driver.path(driver.key)); !os.IsNotExist(err) {
		t.Fatal("object leaked", err)
	}
}

func TestRequestRetryAfterLostResponse(t *testing.T) {
	h, _, _ := collaborationHarness(t)
	sh := h.createShare("usr-a", `{"node_id":"docs","upload_only":true}`)
	path := "/api/v1/public/shares/" + sh.Token + "/content?parent_id=docs&auth_version=1&name=data.txt"
	headers := map[string]string{"If-Match": "1", "Content-Type": "text/plain", "Idempotency-Key": "retry-1"}
	execute(h, "UPDATE users SET quota_limit_bytes=4 WHERE id='usr-a'")
	submit := func() {
		t.Helper()
		got := decodeData[map[string]bool](t, expect(t, h.do("PUT", path, "", "text", headers), 200))
		if !got["pending"] {
			t.Fatal("missing submission receipt")
		}
	}
	submit()
	submit()
	expect(t, h.do("PUT", path, "", "longer", headers), 409)
	expect(t, h.do("PUT", path+"x", "", "text", headers), 409)
	var id string
	if err := h.db.QueryRow(t.Context(), "SELECT id FROM share_submissions").Scan(&id); err != nil {
		t.Fatal(err)
	}
	expect(t, h.do("POST", "/api/v1/share-submissions/"+id, "usr-a", `{"approve":true}`), 204)
	submit()
	var remaining, used, receipts int
	err := h.db.QueryRow(t.Context(), `SELECT (SELECT COUNT(*) FROM share_submissions),quota_used_bytes,
	(SELECT COUNT(*) FROM idempotency_keys WHERE path=? AND status_code=200) FROM users WHERE id='usr-a'`, "/shares/"+sh.ID+"/content").Scan(&remaining, &used, &receipts)
	if err != nil || remaining != 0 || used != 4 || receipts != 1 {
		t.Fatal(remaining, used, receipts, err)
	}
	expect(t, h.do("DELETE", "/api/v1/shares/"+sh.ID, "usr-a", ""), 204)
	expect(t, h.do("PUT", path, "", "text", headers), 404)
}
