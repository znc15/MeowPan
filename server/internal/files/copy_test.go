package files

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func TestCopyCandidate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		folder bool
		number int
		want   string
	}{
		{"报告.pdf", false, 1, "报告 (副本).pdf"},
		{"报告.pdf", false, 2, "报告 (副本 2).pdf"},
		{"项目.v2", true, 1, "项目.v2 (副本)"},
		{".env", false, 1, ".env (副本)"},
		{".config.json", false, 3, ".config (副本 3).json"},
		{"a.tar.gz", false, 2, "a.tar (副本 2).gz"},
		{"notes.", false, 1, "notes. (副本)"},
		{"README", false, 1, "README (副本)"},
	} {
		if got := copyCandidate(tc.name, tc.folder, tc.number); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestCopyNamesAndIfMatch(t *testing.T) {
	h := versionHarness(t)
	src := createUploadedFile(t, h, "usr-a", "root", "报告.pdf", "application/pdf", "PDF")
	dest := h.createFolder("usr-a", "root", "资料")
	path := "/api/v1/files/" + src.ID + "/copies"
	for _, tag := range []string{"2", `W/"stale"`, "*"} {
		r := versionStatus(t, h.do("POST", path, "usr-a", "", map[string]string{"If-Match": tag}), 412)
		if decodeError(t, r).Code != domain.CodeVersionConflict {
			t.Fatalf("stale match: %s", r.Body)
		}
	}
	checkVersionQuota(t, h, 3)
	for _, tc := range []struct{ body, match, parent, name string }{
		{"", `W/"` + src.ETag + `"`, "root", "报告 (副本).pdf"},
		{"{}", `"1"`, "root", "报告 (副本 2).pdf"},
		{`{"target_parent_id":"` + dest.ID + `"}`, "1", dest.ID, "报告.pdf"},
		{`{"parent_id":"` + dest.ID + `"}`, "", dest.ID, "报告 (副本).pdf"},
		{`{"display_name":" Cafe\u0301.pdf "}`, src.ETag, "root", "Café.pdf"},
	} {
		r := h.do("POST", path, "usr-a", tc.body, map[string]string{"If-Match": tc.match})
		n := decodeData[domain.NodeDTO](t, versionStatus(t, r, 201))
		if n.DisplayName != tc.name || n.ParentID != tc.parent || n.ID == src.ID || n.SizeBytes != src.SizeBytes || n.FileType != "pdf" {
			t.Fatalf("copy %+v: %+v", tc, n)
		}
	}
	r := versionStatus(t, h.do("POST", path, "usr-a", `{"display_name":"Café.pdf"}`), 409)
	if decodeError(t, r).Code != domain.CodeNameConflict {
		t.Fatalf("explicit name: %s", r.Body)
	}
	checkVersionQuota(t, h, 18)
}

type copyNameReader struct {
	db.Reader
	queries int
}

func (q *copyNameReader) Query(ctx context.Context, stmt string, args ...any) (*sql.Rows, error) {
	q.queries++
	return q.Reader.Query(ctx, stmt, args...)
}

func TestCopyNameLimitAndReserved(t *testing.T) {
	h := versionHarness(t)
	src := h.createMarkdown("usr-a", "root", "a", "abc")
	versionExec(t, h, `WITH RECURSIVE numbers(i) AS (
		SELECT 1 UNION ALL SELECT i+1 FROM numbers WHERE i<1000
	), names(i,name) AS (
		SELECT i,'a (副本' || CASE WHEN i=1 THEN '' ELSE ' ' || i END || ').md' FROM numbers
	)
	INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,created_at,updated_at)
	SELECT 'occupied-' || i,'usr-a','usr-a','root',name,name,'folder','folder',?,'','' FROM names`, src.PolicyID)
	path := "/api/v1/files/" + src.ID + "/copies"
	r := versionStatus(t, h.do("POST", path, "usr-a", ""), 409)
	if decodeError(t, r).Code != domain.CodeNameConflict {
		t.Fatalf("exhausted: %s", r.Body)
	}
	checkVersionQuota(t, h, 3)
	versionExec(t, h, "UPDATE nodes SET deleted_at=? WHERE id IN ('occupied-17','occupied-1000')", nowString())
	q := &copyNameReader{Reader: h.db}
	got, err := nextCopyName(t.Context(), q, "usr-a", "root", src.DisplayName, false, map[string]bool{"a (副本 17).md": true})
	if err != nil || got != "a (副本 1000).md" || q.queries > 5 {
		t.Fatalf("reserved name: %q queries=%d err=%v", got, q.queries, err)
	}
	n := decodeData[domain.NodeDTO](t, versionStatus(t, h.do("POST", path, "usr-a", ""), 201))
	if n.DisplayName != "a (副本 17).md" {
		t.Fatalf("first available name: %q", n.DisplayName)
	}
}

type copyHookDriver struct {
	domain.StorageDriver
	after func(*domain.ObjectMeta) error
}

func (d copyHookDriver) CopyObject(ctx context.Context, src, dst string) (*domain.ObjectMeta, error) {
	meta, err := d.StorageDriver.CopyObject(ctx, src, dst)
	if err == nil {
		err = d.after(meta)
	}
	return meta, err
}

func (d copyHookDriver) DeleteObject(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.StorageDriver.DeleteObject(ctx, key)
}

func checkCopyObjects(t *testing.T, h *filesHarness, want int) {
	t.Helper()
	keys, err := filepath.Glob(h.driver.path("c/usr-a/*"))
	if err != nil || len(keys) != want {
		t.Fatalf("storage keys=%v want=%d err=%v", keys, want, err)
	}
	var objects, versions int
	err = h.db.QueryRow(t.Context(), `SELECT (SELECT COUNT(*) FROM objects WHERE storage_key LIKE 'c/%'),
		(SELECT COUNT(*) FROM node_versions WHERE note='copy')`).Scan(&objects, &versions)
	if err != nil || objects != want || versions != want {
		t.Fatalf("objects=%d versions=%d want=%d err=%v", objects, versions, want, err)
	}
}

func TestCopyNestedQuotaAndRollback(t *testing.T) {
	h := versionHarness(t)
	root := h.createFolder("usr-a", "root", "docs.v1")
	child := h.createFolder("usr-a", root.ID, "child")
	h.createMarkdown("usr-a", root.ID, "a", "one")
	h.createMarkdown("usr-a", child.ID, "b", "three")
	path := "/api/v1/files/" + root.ID + "/copies"
	versionStatus(t, h.do("POST", path, "usr-a", `{"parent_id":"`+child.ID+`"}`), 400)

	// The storage service reports only success, as with a server-side S3 copy.
	calls := 0
	h.reg.driver = copyHookDriver{h.driver, func(meta *domain.ObjectMeta) error {
		calls++
		*meta = domain.ObjectMeta{}
		return nil
	}}
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=15 WHERE id='usr-a'")
	r := versionStatus(t, h.do("POST", path, "usr-a", ""), 409)
	if calls != 0 || decodeError(t, r).Code != domain.CodeQuotaExceeded {
		t.Fatalf("quota preflight: calls=%d body=%s", calls, r.Body)
	}
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=16 WHERE id='usr-a'")
	versionExec(t, h, "UPDATE storage_policies SET quota_total_bytes=15 WHERE id=?", root.PolicyID)
	r = versionStatus(t, h.do("POST", path, "usr-a", ""), 409)
	if decodeError(t, r).Code != domain.CodeQuotaExceeded {
		t.Fatalf("combined policy usage: %s", r.Body)
	}
	checkVersionQuota(t, h, 8)
	checkCopyObjects(t, h, 0)
	versionExec(t, h, "UPDATE storage_policies SET quota_total_bytes=16 WHERE id=?", root.PolicyID)
	versionExec(t, h, `CREATE TRIGGER reject_copy AFTER UPDATE OF quota_used_bytes ON users
		WHEN NEW.quota_used_bytes > OLD.quota_used_bytes BEGIN SELECT RAISE(ABORT,'copy rejected'); END`)
	versionStatus(t, h.do("POST", path, "usr-a", ""), 500)
	checkVersionQuota(t, h, 8)
	checkCopyObjects(t, h, 0)
	versionExec(t, h, "DROP TRIGGER reject_copy")

	n := decodeData[domain.NodeDTO](t, versionStatus(t, h.do("POST", path, "usr-a", ""), 201))
	if n.DisplayName != "docs.v1 (副本)" || n.Kind != "folder" {
		t.Fatalf("root: %+v", n)
	}
	for rel, body := range map[string]string{"/a.md": "one", "/child/b.md": "three"} {
		id, err := h.service.davFind(t.Context(), "usr-a", n.DisplayName+rel, false)
		if err != nil {
			t.Fatal(err)
		}
		resp := versionStatus(t, h.do("GET", "/api/v1/files/"+id+"/download", "usr-a", ""), 200)
		if string(resp.Body) != body {
			t.Fatalf("%s: %q", rel, resp.Body)
		}
	}
	checkVersionQuota(t, h, 16)
	checkCopyObjects(t, h, 2)
}

func TestCopyCancellationAndSourceChange(t *testing.T) {
	h := versionHarness(t)
	folder := h.createFolder("usr-a", "root", "docs")
	h.createMarkdown("usr-a", folder.ID, "a", "one")
	h.createMarkdown("usr-a", folder.ID, "b", "two")
	path := "/api/v1/files/" + folder.ID
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	h.reg.driver = copyHookDriver{h.driver, func(meta *domain.ObjectMeta) error {
		calls++
		if calls == 2 {
			cancel()
		}
		return ctx.Err()
	}}
	req := httptest.NewRequestWithContext(ctx, "POST", path+"/copies", nil)
	req.Header.Set("X-Test-User", "usr-a")
	req.Header.Set("X-Test-CSRF", "ok")
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	if calls != 2 || rec.Code != 503 {
		t.Fatalf("cancellation: calls=%d response=%d %s", calls, rec.Code, rec.Body)
	}
	checkVersionQuota(t, h, 6)
	checkCopyObjects(t, h, 0)

	calls = 0
	h.reg.driver = copyHookDriver{h.driver, func(meta *domain.ObjectMeta) error {
		calls++
		if calls == 1 {
			versionStatus(t, h.do("PATCH", path, "usr-a", `{"starred":true}`), 200)
		}
		return nil
	}}
	r := versionStatus(t, h.do("POST", path+"/copies", "usr-a", "", map[string]string{"If-Match": folder.ETag}), 412)
	if decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("source changed: %s", r.Body)
	}
	checkVersionQuota(t, h, 6)
	checkCopyObjects(t, h, 0)
}

func TestCopyConcurrentNames(t *testing.T) {
	h := versionHarness(t)
	dir := h.createFolder("usr-a", "root", "dir")
	a := h.createMarkdown("usr-a", dir.ID, "report", "one")
	b := h.createMarkdown("usr-a", "root", "report", "two")
	target := h.createFolder("usr-a", "root", "dest")
	// Both requests choose a name and write the object before either can commit.
	pair := func(body string) (testResponse, testResponse) {
		t.Helper()
		ready, release := make(chan struct{}, 2), make(chan struct{})
		h.reg.driver = copyHookDriver{h.driver, func(*domain.ObjectMeta) error {
			ready <- struct{}{}
			<-release
			return nil
		}}
		results := make(chan testResponse, 2)
		for _, id := range []string{a.ID, b.ID} {
			go func() {
				results <- h.do("POST", "/api/v1/files/"+id+"/copies", "usr-a", body)
			}()
		}
		for range 2 {
			select {
			case <-ready:
			case r := <-results:
				close(release)
				t.Fatalf("copy failed before staging: %d %s", r.Status, r.Body)
			}
		}
		close(release)
		return <-results, <-results
	}
	names := map[string]bool{}
	for range 2 {
		first, second := pair(`{"target_parent_id":"` + target.ID + `"}`)
		for _, r := range []testResponse{first, second} {
			n := decodeData[domain.NodeDTO](t, versionStatus(t, r, 201))
			names[n.DisplayName] = true
		}
	}
	if !names["report.md"] || !names["report (副本).md"] || !names["report (副本 2).md"] || !names["report (副本 3).md"] {
		t.Fatalf("concurrent names: %v", names)
	}
	first, second := pair(`{"target_parent_id":"` + target.ID + `","display_name":"fixed.md"}`)
	if second.Status == 201 {
		first, second = second, first
	}
	versionStatus(t, first, 201)
	if decodeError(t, versionStatus(t, second, 409)).Code != domain.CodeNameConflict {
		t.Fatalf("explicit collision: %s", second.Body)
	}
	checkVersionQuota(t, h, 21)
	checkCopyObjects(t, h, 5)
}

func TestCopyDAVDestination(t *testing.T) {
	h := versionHarness(t)
	h.createMarkdown("usr-a", "root", "note", "abc")
	client := davClient(t, h, "copier")
	client("COPY", "note.md", "", 201, "Destination", "/dav/other.md", "If-Match", "*")
	client("COPY", "note.md", "", 412, "Destination", "/dav/other.md")
	checkVersionQuota(t, h, 6)
	checkCopyObjects(t, h, 1)
}
