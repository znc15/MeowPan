package trash

import (
	"os"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

func TestTrashIndependentVersionedChild(t *testing.T) {
	h := newTrashHarness(t, false)
	ctx := t.Context()
	h.insertFolder("dir", "usr-a", "root", "project", true, "root")
	obj, key := h.insertFile("child", "usr-a", "dir", "earlier.txt", "abc", true, "dir")
	h.insertFile("later", "usr-a", "dir", "later.txt", "xy", true, "dir")
	if _, err := h.db.Exec(ctx, `UPDATE nodes SET deleted_root_id=CASE WHEN id='child' THEN 'child' ELSE 'dir' END WHERE owner_id='usr-a'`); err != nil {
		t.Fatal(err)
	}
	now := domain.NowUTC()
	if _, err := h.db.Exec(ctx, `INSERT INTO node_versions(id,node_id,version_no,object_id,size_bytes,author_id,created_at)
 VALUES('v1','child',1,?,3,'usr-a',?),('v2','child',2,?,3,'usr-a',?)`, obj, now, obj, now); err != nil {
		t.Fatal(err)
	}
	h.auth.addUsed("usr-a", 3)
	items := decodeData[[]TrashItemDTO](t, h.do("GET", "/api/v1/trash", "usr-a", ""))
	sizes := map[string]string{}
	for _, item := range items {
		sizes[item.ID] = item.SubtreeBytes
	}
	if len(items) != 2 || sizes["dir"] != "2" || sizes["child"] != "6" {
		t.Fatalf("separate roots: %v", sizes)
	}
	if r := h.do("DELETE", "/api/v1/trash/dir", "usr-a", ""); r.Status != 204 || h.auth.usedBytes("usr-a") != 6 {
		t.Fatalf("purge folder %d: %s", r.Status, r.Body)
	}
	if _, err := os.Stat(h.driver.path(key)); err != nil {
		t.Fatal(err)
	}
	if r := h.do("DELETE", "/api/v1/trash", "usr-a", ""); r.Status != 204 || h.auth.usedBytes("usr-a") != 0 {
		t.Fatalf("empty trash %d: %s", r.Status, r.Body)
	}
	if _, err := os.Stat(h.driver.path(key)); !os.IsNotExist(err) {
		t.Fatalf("final reference not removed: %v", err)
	}
}
