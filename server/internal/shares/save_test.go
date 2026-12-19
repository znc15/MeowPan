package shares

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/domain"
)

type saveStorage struct {
	*diskStorage
	written    []string
	afterWrite func()
}

func (d *saveStorage) CopyObject(ctx context.Context, src, dst string) (*domain.ObjectMeta, error) {
	f, err := os.Open(d.path(src))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	meta, err := d.PutObject(ctx, dst, "text/plain", f, -1)
	if err == nil {
		d.written = append(d.written, dst)
		if d.afterWrite != nil {
			d.afterWrite()
			d.afterWrite = nil
		}
	}
	return meta, err
}

func (d *saveStorage) DeleteObject(_ context.Context, key string) error {
	return os.Remove(d.path(key))
}

func saveHarness(t *testing.T) (*sharesHarness, domain.ShareDTO, string, *saveStorage) {
	t.Helper()
	h, sh, path := collaborationHarness(t)
	d := &saveStorage{diskStorage: h.driver}
	m := http.NewServeMux()
	NewService(h.db, h.cfg, memberAuth{&fakeAuth{}, auth.NewService(h.db, h.cfg)}, &fakeRegistry{driver: d}).RegisterRoutes(m)
	h.handler = m
	return h, sh, path, d
}

func saveBody(node, parent string, version, access int) string {
	return fmt.Sprintf(`{"node_id":%q,"parent_id":%q,"version":%d,"auth_version":%d}`, node, parent, version, access)
}

func TestSaveShareCollection(t *testing.T) {
	h, _, _, _ := saveHarness(t)
	h.insertFolder("dest", "usr-b", "root", "Received")
	h.insertFolder("empty", "usr-a", "docs", "Empty")
	h.insertFile("doc2", "usr-a", "root", "report.txt", "text/plain", "second")
	h.insertFile("doc3", "usr-a", "root", "report (2).txt", "text/plain", "last")
	execute(h, `UPDATE nodes SET custom_meta_json='{"private":"note"}',starred=1 WHERE id='report'`)
	sh := h.createShare("usr-a", `{"node_ids":["doc2","report","doc3","empty"],"collection_name":"August","password":"Summer88"}`)
	path := "/api/v1/public/shares/" + sh.Token
	body := saveBody(sh.ID, "dest", 1, 1)
	expect(t, h.do("POST", path+"/save", "usr-b", body), 403)
	resp := expect(t, h.do("POST", path+"/unlock", "usr-b", `{"code":"Summer88"}`), 200)
	cookie := map[string]string{"Cookie": cookieFromResponse(t, resp, "meowpan_share_"+sh.ID)}
	save := func(body string, status int) testResponse {
		t.Helper()
		return expect(t, h.do("POST", path+"/save", "usr-b", body, cookie), status)
	}
	save(saveBody("external", "dest", 1, 1), 403)
	save(saveBody("team", "dest", 1, 1), 403)
	save(saveBody(sh.ID, "dest", 2, 1), 412)
	save(saveBody(sh.ID, "dest", 1, 2), 412)
	first := decodeData[domain.NodeDTO](t, save(body, 201))
	if first.DisplayName != "August" || first.Kind != "folder" || first.ParentID != "dest" {
		t.Fatal("wrong collection root")
	}
	again := decodeData[domain.NodeDTO](t, save(body, 201))
	if again.ID == first.ID || again.DisplayName == first.DisplayName {
		t.Fatal("overwrote existing collection")
	}
	focus := decodeData[struct{ Node guestNodeDTO }](t, expect(t, h.do("GET", path+"?node_id=report", "usr-b", "", cookie), 200))
	if focus.Node.DisplayName != "report (3).txt" {
		t.Fatal("focused name differs from listing")
	}
	item := decodeData[domain.NodeDTO](t, save(saveBody("report", "root", 1, 1), 201))
	if item.DisplayName != "report (3).txt" || item.Starred || len(item.CustomMeta) != 0 || item.ID == "report" {
		t.Fatal("saved member name or metadata")
	}
	expect(t, h.do("DELETE", "/api/v1/shares/"+sh.ID, "usr-a", ""), 204)
	save(body, 404)
	execute(h, `DELETE FROM nodes WHERE id='report'`)
	if err := os.Remove(h.driver.path("t/usr-a/report")); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	var used, reserved, children, events, downloads int
	err := h.db.QueryRow(ctx, `SELECT quota_used_bytes,quota_reserved_bytes,
		(SELECT COUNT(*) FROM nodes WHERE owner_id='usr-b' AND parent_id=?),
		(SELECT COUNT(*) FROM audit_logs WHERE actor_id='usr-b' AND action='share.save'),
		(SELECT downloads FROM shares WHERE id=?) FROM users WHERE id='usr-b'`, first.ID, sh.ID).Scan(&used, &reserved, &children, &events, &downloads)
	if err != nil || used != 35 || reserved != 0 || children != 4 || events != 3 || downloads != 0 {
		t.Fatalf("used=%d reserved=%d children=%d events=%d downloads=%d err=%v", used, reserved, children, events, downloads, err)
	}
	for name, want := range map[string]string{"report.txt": "second", "report (2).txt": "last", "report (3).txt": "first"} {
		var key string
		err := h.db.QueryRow(ctx, `SELECT o.storage_key FROM nodes n JOIN objects o ON o.id=n.object_id JOIN node_versions v ON v.node_id=n.id AND v.object_id=o.id
			WHERE n.owner_id='usr-b' AND n.parent_id=? AND n.display_name=? AND v.version_no=1 AND v.author_id='usr-b'`, first.ID, name).Scan(&key)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(h.driver.path(key))
		if err != nil || string(b) != want {
			t.Fatal("independent object missing", name, err)
		}
	}
}

func TestSaveShareAccess(t *testing.T) {
	h, sh, path, d := saveHarness(t)
	body := saveBody("docs", "root", 1, 1)
	save := func(payload string, status int) {
		t.Helper()
		expect(t, h.do("POST", path+"/save", "usr-b", payload), status)
	}
	expect(t, h.do("POST", path+"/save", "", body), 401)
	expect(t, h.do("POST", path+"/save", "usr-b", body, map[string]string{"X-Test-CSRF": ""}), 403)
	save("{}", 400)
	save(saveBody("external", "root", 1, 1), 403)
	save(saveBody("report", "root", 2, 1), 412)
	execute(h, "UPDATE users SET quota_limit_bytes=4 WHERE id='usr-b'")
	save(body, 409)
	execute(h, "UPDATE users SET quota_limit_bytes=100 WHERE id='usr-b'")
	execute(h, `INSERT INTO system_settings(key,value_json,updated_at) VALUES('download_enabled','false','')`)
	save(body, 403)
	execute(h, `DELETE FROM system_settings WHERE key='download_enabled'`)
	rules := groupRule + `,{"node_id":"report","subject_type":"user","subject_id":"b@example.test","deny":["download"]}`
	expect(t, access(h, sh.ID, 1, false, 0, rules), 204)
	for _, node := range []string{"report", "team", "docs"} {
		save(saveBody(node, "root", 1, 2), 403)
	}
	if len(d.written) != 0 {
		t.Fatal("storage accessed before permission and quota checks")
	}
	expect(t, access(h, sh.ID, 2, false, 0, groupRule), 204)
	save(saveBody("docs", "root", 1, 3), 201)
	var count int
	if err := h.db.QueryRow(t.Context(), `SELECT COUNT(*) FROM nodes WHERE owner_id='usr-b' AND deleted_at IS NULL`).Scan(&count); err != nil || count != 3 {
		t.Fatal("incomplete folder save", count, err)
	}
}

func TestSaveShareDelegation(t *testing.T) {
	h, sh, path, _ := saveHarness(t)
	expect(t, access(h, sh.ID, 1, false, 0, groupRule), 204)
	resp := expect(t, h.do("POST", path+"/reshare?node_id=team&auth_version=2", "usr-b", "", map[string]string{"If-Match": "1"}), 201)
	url := decodeData[struct{ URL string }](t, resp).URL
	sub := "/api/v1/public/shares/" + strings.TrimPrefix(url, "/s/") + "/save"
	expect(t, h.do("POST", sub, "usr-b", saveBody("docs", "root", 1, 1)), 403)
	expect(t, h.do("POST", sub, "usr-b", saveBody("team", "root", 1, 1)), 201)
	expect(t, h.do("DELETE", "/api/v1/shares/"+sh.ID, "usr-a", ""), 204)
	expect(t, h.do("POST", sub, "usr-b", saveBody("team", "root", 1, 1)), 404)
}

func TestSaveShareRecheck(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		status    int
	}{
		{"revoked", `UPDATE shares SET revoked_at=created_at`, 404},
		{"removed", `UPDATE nodes SET parent_id='root' WHERE id='report'`, 412},
		{"changed", `UPDATE nodes SET version=version+1 WHERE id='report'`, 412},
		{"expired", `UPDATE shares SET expires_at='2000-01-01T00:00:00Z'`, 404},
		{"refund", `UPDATE orders SET status='refunded'`, 403},
		{"group", `UPDATE groups SET share_enabled=0 WHERE id='grp-user'`, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, sh, path, d := saveHarness(t)
			body := saveBody("docs", "root", 1, 1)
			if tc.name == "refund" {
				expect(t, access(h, sh.ID, 1, true, 125, ""), 204)
				body = saveBody("docs", "root", 1, 2)
				expect(t, h.do("POST", path+"/save", "usr-b", body), 403)
				execute(h, `INSERT INTO orders(id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,quota_bytes,group_id,duration_days,created_at,guest_id)
				 VALUES('sale','sale','usr-b','share',?,'Docs','once',125,'paid',0,'',0,'','')`, sh.ID)
			}
			d.afterWrite = func() { execute(h, tc.sql) }
			expect(t, h.do("POST", path+"/save", "usr-b", body), tc.status)
			if len(d.written) != 1 {
				t.Fatal("did not exercise in-flight mutation")
			}
			if _, err := os.Stat(d.path(d.written[0])); !os.IsNotExist(err) {
				t.Fatal("staged copy retained")
			}
			var used, reserved, count int
			if err := h.db.QueryRow(t.Context(), `SELECT quota_used_bytes,quota_reserved_bytes,
				(SELECT COUNT(*) FROM nodes WHERE owner_id='usr-b') FROM users WHERE id='usr-b'`).Scan(&used, &reserved, &count); err != nil || used != 0 || reserved != 0 || count != 0 {
				t.Fatal("partial save", used, reserved, count, err)
			}
		})
	}
}
