package files

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/meowpan/server/internal/domain"
)

const fileBatchPath = "/api/v1/files/batch"

func batchInput(n domain.NodeDTO, name string) fileBatchInput {
	return fileBatchInput{ID: n.ID, ETag: n.ETag, Name: name}
}

func (h *filesHarness) runBatch(b fileBatch) fileBatchResult {
	h.t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		h.t.Fatal(err)
	}
	r := h.do(http.MethodPost, fileBatchPath, "usr-a", string(raw))
	if r.Status != 200 {
		h.t.Fatalf("batch status %d: %s", r.Status, r.Body)
	}
	got := decodeData[fileBatchResult](h.t, r)
	if len(got.Items) != len(b.Items) {
		h.t.Fatalf("batch size: %+v", got)
	}
	for i, input := range b.Items {
		if got.Items[i].ID != input.ID {
			h.t.Fatal("response order")
		}
	}
	return got
}

func (h *filesHarness) batchState(id string) domain.NodeDTO {
	h.t.Helper()
	n, _, ae := h.service.loadOwnedNode(context.Background(), "usr-a", id, false)
	if ae != nil {
		h.t.Fatal(ae)
	}
	return *n
}

func TestFileBatchRename(t *testing.T) {
	h := newFilesHarness(t)
	a := h.createMarkdown("usr-a", "root", "A", "alpha")
	b := h.createMarkdown("usr-a", "root", "B", "bravo")
	dir := h.createFolder("usr-a", "root", "D")
	other := h.createFolder("usr-a", dir.ID, "B.md")
	req := fileBatch{Operation: "rename", Preview: true, Items: []fileBatchInput{
		batchInput(a, b.DisplayName), batchInput(b, a.DisplayName), batchInput(dir, dir.DisplayName), batchInput(other, a.DisplayName),
	}}
	if got := h.runBatch(req); got.Applied || !got.Items[0].Changed || got.Items[2].Changed || got.Items[3].Error != nil {
		t.Fatalf("preview: %+v", got)
	}
	if n := h.batchState(a.ID); n.ETag != a.ETag || n.DisplayName != a.DisplayName {
		t.Fatal("preview mutated file")
	}
	var logs int
	count := func() int {
		if err := h.db.QueryRow(context.Background(), "SELECT COUNT(*) FROM audit_logs WHERE action='file.rename'").Scan(&logs); err != nil {
			t.Fatal(err)
		}
		return logs
	}
	if count() != 0 {
		t.Fatal("logged preview as mutation")
	}
	req.Preview = false
	if got := h.runBatch(req); !got.Applied || count() != 3 {
		t.Fatalf("swap: %+v", got)
	}
	aa, bb := h.batchState(a.ID), h.batchState(b.ID)
	if aa.DisplayName != b.DisplayName || bb.DisplayName != a.DisplayName || aa.SHA256 != a.SHA256 || aa.Version != a.Version+1 || h.batchState(dir.ID).ETag != dir.ETag {
		t.Fatalf("identity or version lost: %+v %+v", aa, bb)
	}
	req.Items = []fileBatchInput{batchInput(aa, "X.md"), batchInput(bb, "Y.md")}
	req.Preview = true
	if got := h.runBatch(req); got.Items[0].Error != nil {
		t.Fatal(got)
	}
	h.createFolder("usr-a", "root", "Y.md")
	req.Preview = false
	if got := h.runBatch(req); got.Applied || got.Items[1].Error == nil || got.Items[1].Error.Code != domain.CodeNameConflict {
		t.Fatalf("late collision: %+v", got)
	}
	req.Items[0].Name = "  e\u0301.md"
	req.Items[1].Name = "é.md"
	if got := h.runBatch(req); got.Applied || got.Items[0].Error == nil || got.Items[1].Error == nil {
		t.Fatalf("NFC duplicate: %+v", got)
	}
	req.Items[0].Name = "."
	req.Items[1].Name = "bad/name"
	if got := h.runBatch(req); got.Applied || got.Items[0].Error == nil || got.Items[1].Error == nil {
		t.Fatalf("invalid names: %+v", got)
	}
	req.Items = []fileBatchInput{batchInput(a, "old.md"), batchInput(bb, "new.md")}
	if got := h.runBatch(req); got.Applied || got.Items[0].Error == nil || got.Items[0].Error.Code != domain.CodeVersionConflict {
		t.Fatalf("stale: %+v", got)
	}
	if h.batchState(b.ID).ETag != bb.ETag || h.batchState(a.ID).ETag != aa.ETag || count() != 3 {
		t.Fatal("partially committed conflicting rename")
	}
}

func TestFileBatchMoveAndStar(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()
	dest := h.createFolder("usr-a", "root", "dest")
	other := h.createFolder("usr-b", "root", "other")
	sub := h.createFolder("usr-a", dest.ID, "sub")
	doc := h.createMarkdown("usr-a", sub.ID, "notes", "hello")
	clash := h.createMarkdown("usr-a", dest.ID, "notes", "old")
	h.createFolder("usr-a", dest.ID, "notes (副本).md")
	one := h.createFolder("usr-a", "root", "one")
	b := fileBatch{Operation: "move", Target: dest.ID, Items: []fileBatchInput{
		batchInput(doc, ""), batchInput(one, ""), batchInput(other, ""), batchInput(clash, ""),
	}}
	got := h.runBatch(b)
	if !got.Applied || got.Items[0].Error == nil || got.Items[0].Error.Code != domain.CodeNameConflict || got.Items[2].Error == nil ||
		got.Items[2].Error.Code != domain.CodeResourceNotFound || got.Items[2].Name != "" || got.Items[3].Changed || h.batchState(one.ID).ParentID != dest.ID || h.batchState(doc.ID).ParentID != sub.ID {
		t.Fatalf("partial move: %+v", got)
	}
	b.Target = sub.ID
	b.Items = []fileBatchInput{batchInput(dest, ""), batchInput(sub, "")}
	if got = h.runBatch(b); got.Items[0].Error == nil || got.Items[1].Error == nil {
		t.Fatal("moved folder inside itself")
	}
	b.Target, b.AutoRename = dest.ID, true
	b.Items = []fileBatchInput{batchInput(doc, "")}
	got = h.runBatch(b)
	doc = h.batchState(doc.ID)
	if !got.Applied || got.Items[0].Name != "notes (副本 2).md" || doc.ParentID != dest.ID || doc.DisplayName != got.Items[0].Name || h.batchState(clash.ID).ETag != clash.ETag {
		t.Fatalf("keep both: %+v", got)
	}
	_, err := h.db.Exec(ctx, "INSERT INTO wopi_locks(node_id,lock_value,version,expires_ms) VALUES (?,?,?,?)", doc.ID, "test", doc.Version, time.Now().Add(time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if got = h.runBatch(fileBatch{Operation: "rename", Items: []fileBatchInput{batchInput(dest, "renamed")}}); got.Applied || got.Items[0].Error == nil {
		t.Fatal("rename skipped subtree lock")
	}
	yes := true
	b = fileBatch{Operation: "star", Starred: &yes, Items: []fileBatchInput{batchInput(doc, ""), batchInput(clash, ""), batchInput(other, ""), batchInput(one, "")}}
	got = h.runBatch(b)
	if !got.Applied || got.Items[0].Error == nil || got.Items[3].Error == nil || !got.Items[1].Changed || got.Items[2].Error == nil || h.batchState(doc.ID).Starred || !h.batchState(clash.ID).Starred {
		t.Fatalf("star: %+v", got)
	}
	clash = h.batchState(clash.ID)
	b.Items = []fileBatchInput{batchInput(clash, "")}
	if h.runBatch(b).Items[0].Changed || h.batchState(clash.ID).ETag != clash.ETag {
		t.Fatal("star no-op bumped version")
	}
	yes = false
	if !h.runBatch(b).Items[0].Changed || h.batchState(clash.ID).Starred {
		t.Fatal("unstar")
	}
}

func TestFileBatchLimits(t *testing.T) {
	h := newFilesHarness(t)
	for _, body := range []string{
		`{}`,
		`{"operation":"move","items":[{"id":"a","etag":"1"}]}`,
		`{"operation":"star","items":[{"id":"a","etag":"1"}]}`,
		`{"operation":"rename","items":[{"id":"a","etag":"1"},{"id":"a","etag":"1"}]}`,
		`{"operation":"rename","items":[{"id":"a"}]}`,
		`{"operation":"delete","items":[{"id":"a","etag":"1"}]}`,
	} {
		if r := h.do("POST", fileBatchPath, "usr-a", body); r.Status != 400 {
			t.Fatalf("%s: %d", body, r.Status)
		}
	}
	if r := h.do("POST", fileBatchPath, "", "{}"); r.Status != 401 {
		t.Fatal("anonymous")
	}
	if r := h.do("POST", fileBatchPath, "usr-a", "{}", map[string]string{"X-Test-CSRF": ""}); r.Status != 403 {
		t.Fatal("missing CSRF")
	}
	b := fileBatch{Operation: "rename"}
	for i := 0; i < 100; i++ {
		n := h.createFolder("usr-a", "root", fmt.Sprintf("old-%03d", i))
		b.Items = append(b.Items, batchInput(n, fmt.Sprintf("new-%03d", i)))
	}
	if got := h.runBatch(b); !got.Applied || h.batchState(b.Items[99].ID).DisplayName != "new-099" {
		t.Fatal("full page failed")
	}
	b.Items = append(b.Items, fileBatchInput{ID: "extra", ETag: "1"})
	body, _ := json.Marshal(b)
	if h.do("POST", fileBatchPath, "usr-a", string(body)).Status != 400 {
		t.Fatal("101 items accepted")
	}
}

func BenchmarkFileBatchStar(b *testing.B) {
	for _, batch := range []bool{false, true} {
		label := "100-PATCH"
		if batch {
			label = "one-batch"
		}
		b.Run(label, func(b *testing.B) {
			h := newFilesHarness(b)
			yes := true
			req := fileBatch{Operation: "star", Starred: &yes}
			for i := 0; i < 100; i++ {
				n := h.createFolder("usr-a", "root", strconv.Itoa(i))
				req.Items = append(req.Items, batchInput(n, ""))
			}
			b.ResetTimer()
			for k := 0; k < b.N; k++ {
				yes = k%2 == 0
				version := strconv.Itoa(k + 1)
				if batch {
					for i := range req.Items {
						req.Items[i].ETag = version
					}
					if got := h.runBatch(req); !got.Applied || !got.Items[99].Changed {
						b.Fatal("star failed")
					}
				} else {
					for _, v := range req.Items {
						if r := h.do(http.MethodPatch, "/api/v1/files/"+v.ID, "usr-a", fmt.Sprintf(`{"starred":%v}`, yes), map[string]string{"If-Match": version}); r.Status != 200 {
							b.Fatal(r.Status)
						}
					}
				}
			}
		})
	}
}
