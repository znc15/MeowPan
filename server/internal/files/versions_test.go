package files

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/migrations"
)

func versionHarness(t *testing.T) *filesHarness {
	t.Helper()
	h := newFilesHarness(t)
	// Registered routes keep the test identity middleware; quota uses the production transaction.
	h.service.authSvc = auth.NewService(h.db, h.cfg)
	return h
}

func versionExec(t *testing.T, h *filesHarness, stmt string, args ...any) {
	t.Helper()
	if _, err := h.db.Exec(context.Background(), stmt, args...); err != nil {
		t.Fatal(err)
	}
}

func versionStatus(t *testing.T, resp testResponse, want int) testResponse {
	t.Helper()
	if resp.Status != want {
		t.Fatalf("status=%d want=%d: %s", resp.Status, want, resp.Body)
	}
	return resp
}

func checkVersionQuota(t *testing.T, h *filesHarness, want int64) {
	t.Helper()
	var used, reserved int64
	if err := h.db.QueryRow(context.Background(), "SELECT quota_used_bytes,quota_reserved_bytes FROM users WHERE id='usr-a'").Scan(&used, &reserved); err != nil || used != want || reserved != 0 {
		t.Fatalf("used=%d reserved=%d want=%d err=%v", used, reserved, want, err)
	}
}

func TestVersionRestoreRetentionAndUsage(t *testing.T) {
	h := versionHarness(t)
	ctx := context.Background()
	n := h.createMarkdown("usr-a", "root", "version", "old")
	base := "/api/v1/files/" + n.ID
	match := func(n int) map[string]string { return map[string]string{"If-Match": strconv.Itoa(n)} }
	var vid, obj string
	if err := h.db.QueryRow(ctx, "SELECT id,object_id FROM node_versions WHERE node_id=?", n.ID).Scan(&vid, &obj); err != nil {
		t.Fatal(err)
	}
	history := base + "/versions/" + vid
	versionStatus(t, h.do("PUT", base+"/content", "usr-a", `{"content":"hello"}`, match(1)), 200)
	checkVersionQuota(t, h, 8)
	versionStatus(t, h.do("GET", history+"/download", "usr-b", ""), 404)
	versionStatus(t, h.do("POST", history+"/restore", "usr-b", "", match(2)), 404)
	versionStatus(t, h.do("POST", history+"/restore", "usr-a", "", match(1)), 412)
	got := versionStatus(t, h.do("GET", history+"/download", "usr-a", "", map[string]string{"Range": "bytes=1-2"}), 206)
	if string(got.Body) != "ld" {
		t.Fatalf("download %q", got.Body)
	}
	versionStatus(t, h.do("GET", history+"/download", "usr-a", "", map[string]string{"Range": "bytes=3-"}), 416)
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=10 WHERE id='usr-a'")
	versionStatus(t, h.do("POST", history+"/restore", "usr-a", "", match(2)), 409)
	checkVersionQuota(t, h, 8)
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=11 WHERE id='usr-a'")
	versionExec(t, h, "UPDATE storage_policies SET quota_total_bytes=8 WHERE id=?", n.PolicyID)
	versionStatus(t, h.do("PUT", base+"/content", "usr-a", `{"content":"x"}`, match(2)), 409)
	restored := decodeData[domain.NodeDTO](t, versionStatus(t, h.do("POST", history+"/restore", "usr-a", "", match(2)), 200))
	if restored.Version != 3 || restored.SizeBytes != "3" || restored.SHA256 != n.SHA256 {
		t.Fatalf("restored %+v", restored)
	}
	checkVersionQuota(t, h, 11)
	if b := h.do("GET", base+"/download", "usr-a", ""); string(b.Body) != "old" {
		t.Fatalf("current: %q", b.Body)
	}
	versionStatus(t, h.do("POST", history+"/restore", "usr-a", "", match(2)), 412)
	versionStatus(t, h.do("PATCH", base, "usr-a", `{"starred":true}`), 200)
	usage := decodeData[map[string]any](t, versionStatus(t, h.do("GET", base+"/version-policy", "usr-a", ""), 200))
	if usage["history_bytes"] != "8" || usage["history_count"] != float64(2) || usage["history_limit"] != float64(10) {
		t.Fatalf("policy %v", usage)
	}
	if err := h.db.WithTx(ctx, func(tx *db.Tx) error {
		used, refs, err := HistoryForPurge(ctx, tx, []string{n.ID})
		if used != 8 || len(refs) != 1 || refs[obj] != 0 {
			return fmt.Errorf("purge %v %d", refs, used)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	versionStatus(t, h.do("PUT", base+"/version-policy", "usr-a", `{"history_limit":101}`, match(4)), 400)
	versionStatus(t, h.do("PUT", base+"/version-policy", "usr-a", `{"history_limit":1}`, match(4)), 200)
	checkVersionQuota(t, h, 8)
	versionStatus(t, h.do("GET", history+"/download", "usr-a", ""), 404)
	// The oldest version is gone, but its object is still the restored current file.
	var refs int
	if err := h.db.QueryRow(ctx, "SELECT ref_count FROM objects WHERE id=?", obj).Scan(&refs); err != nil || refs != 1 {
		t.Fatalf("current refs=%d err=%v", refs, err)
	}
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=8 WHERE id='usr-a'")
	versionExec(t, h, "UPDATE storage_policies SET quota_total_bytes=13 WHERE id=?", n.PolicyID)
	versionStatus(t, h.do("PUT", base+"/content", "usr-a", `{"content":"12345"}`, match(5)), 200)
	checkVersionQuota(t, h, 8)
	var garbage int
	if err := h.db.QueryRow(ctx, "SELECT COUNT(*) FROM objects WHERE ref_count=0 AND purge_after IS NOT NULL").Scan(&garbage); err != nil || garbage != 1 {
		t.Fatalf("garbage=%d err=%v", garbage, err)
	}
	versionStatus(t, h.do("DELETE", base, "usr-a", ""), 204)
	versionStatus(t, h.do("GET", base+"/version-policy", "usr-a", ""), 404)
	usage = decodeData[map[string]any](t, versionStatus(t, h.do("GET", "/api/v1/auth/me/version-usage", "usr-a", ""), 200))
	if usage["history_bytes"] != "3" || usage["trash_history_bytes"] != "3" || usage["history_count"] != float64(1) {
		t.Fatalf("trash %v", usage)
	}
}

func TestVersionPolicyZeroAndFailedWriteRollback(t *testing.T) {
	h := versionHarness(t)
	n := h.createMarkdown("usr-a", "root", "draft", "hello")
	base := "/api/v1/files/" + n.ID
	versionStatus(t, h.do("PUT", base+"/version-policy", "usr-a", `{"history_limit":0}`, map[string]string{"If-Match": "1"}), 200)
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=5 WHERE id='usr-a'")
	versionExec(t, h, "UPDATE objects SET purge_after='2099-01-01T00:00:00Z' WHERE id=(SELECT object_id FROM nodes WHERE id=?)", n.ID)
	n = decodeData[domain.NodeDTO](t, versionStatus(t, h.do("PUT", base+"/content", "usr-a", `{"content":"ok"}`), 200))
	checkVersionQuota(t, h, 2)
	var deadline string
	if err := h.db.QueryRow(t.Context(), "SELECT purge_after FROM objects WHERE ref_count=0").Scan(&deadline); err != nil || deadline != "2099-01-01T00:00:00Z" {
		t.Fatalf("pruned object deadline=%s err=%v", deadline, err)
	}
	_, err := h.service.StoreStream(context.Background(), StreamWrite{User: "usr-a", Parent: "root", Existing: &n, Name: n.DisplayName, Source: "edit", Size: 3, Finish: func(*db.Tx, string) error { return fmt.Errorf("cancel") }}, strings.NewReader("new"))
	if err == nil || err.Error() != "cancel" {
		t.Fatalf("finish %v", err)
	}
	checkVersionQuota(t, h, 2)
	if b := h.do("GET", base+"/download", "usr-a", ""); string(b.Body) != "ok" {
		t.Fatalf("rollback: %q", b.Body)
	}
	versionExec(t, h, "UPDATE nodes SET locked=1 WHERE id=?", n.ID)
	versionStatus(t, h.do("PUT", base+"/version-policy", "usr-a", `{"history_limit":5}`, map[string]string{"If-Match": "3"}), 423)
}

func TestVersionLegacyUpgrade(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, name := range []string{"001_init", "002_admin_console", "003_complete_netdisk"} {
		raw, err := migrations.FS.ReadFile("sqlite/" + name + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(ctx, `
 INSERT INTO groups(id,name,default_policy_id,created_at) VALUES('g','g','p','');
 INSERT INTO storage_policies(id,name,label,driver,created_at,updated_at) VALUES('p','p','p','local','','');
 INSERT INTO users(id,email,name,group_id,quota_used_bytes,created_at,updated_at) VALUES('u','u@example.org','u','g',4,'','');
 INSERT INTO objects(id,policy_id,storage_key,size_bytes,ref_count,created_at) VALUES('old','p','a',3,0,''),('now','p','b',4,1,'');
 INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,version,object_id,policy_id,size_bytes,created_at,updated_at)
 VALUES('n','u','u','x','x','file',3,'now','p',4,'','');
 INSERT INTO node_versions(id,node_id,version_no,object_id,size_bytes,author_id,created_at) VALUES('a','n',1,'old',3,'u',''),('b','n',2,'now',4,'u','');
 `); err != nil {
		t.Fatal(err)
	}
	raw, err := migrations.FS.ReadFile("sqlite/011_versions_locks.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(ctx, string(raw)); err != nil {
		t.Fatal(err)
	}
	var used, refs int
	if err = d.QueryRow(ctx, "SELECT quota_used_bytes,(SELECT ref_count FROM objects WHERE id='old') FROM users WHERE id='u'").Scan(&used, &refs); err != nil || used != 7 || refs != 1 {
		t.Fatalf("legacy used=%d refs=%d err=%v", used, refs, err)
	}
}
