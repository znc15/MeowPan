package files

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

type browseResult struct {
	Data []domain.NodeDTO `json:"data"`
	Page browsePage       `json:"page"`
}

func browseAsOwner(t *testing.T, h *filesHarness, query string) browseResult {
	t.Helper()
	resp := h.do(http.MethodGet, "/api/v1/browse?"+query, "usr-a", "")
	var result browseResult
	if resp.Status != http.StatusOK || json.Unmarshal(resp.Body, &result) != nil || result.Page.Total == nil {
		t.Fatalf("browse %q: status=%d body=%s", query, resp.Status, resp.Body)
	}
	return result
}

func TestBrowseLargeDirectory(t *testing.T) {
	h := newFilesHarness(t)
	top := h.createFolder("usr-a", "root", "2026")
	folder := h.createFolder("usr-a", top.ID, "资料")
	_, err := h.db.Exec(t.Context(), `WITH RECURSIVE nums(i) AS (
		SELECT 1 UNION ALL SELECT i+1 FROM nums WHERE i < 10000
	) INSERT INTO nodes(id, space_id, owner_id, parent_id, display_name, normalized_name, kind, policy_id, created_at, updated_at)
	SELECT printf('doc-%05d', i), 'space-a', 'usr-a', ?, printf('%05d.md', i), printf('%05d.md', i),
	'file', 'pol-local', ?, ? FROM nums`, folder.ID, domain.NowUTC(), domain.NowUTC())
	if err != nil {
		t.Fatal(err)
	}
	query := "parent_id=" + folder.ID + "&sort_by=name&sort_dir=asc"
	first := browseAsOwner(t, h, query)
	if len(first.Data) != 50 || first.Data[0].ID != "doc-00001" || *first.Page.Total != 10000 || first.Page.NextCursor == nil || first.Page.Previous != nil {
		t.Fatalf("first page %d items %+v", len(first.Data), first.Page)
	}
	if len(first.Page.Parents) != 2 || first.Page.Parents[folder.ID].ParentID != top.ID || first.Page.Parents[top.ID].Name != "2026" {
		t.Fatal(first.Page.Parents)
	}
	second := browseAsOwner(t, h, query+"&cursor="+*first.Page.NextCursor)
	if len(second.Data) != 50 || second.Data[0].ID != "doc-00051" || second.Page.Offset != 50 {
		t.Fatal(second.Page)
	}
	middle := browseAsOwner(t, h, query+"&page=100")
	if middle.Page.Offset != 4950 || len(middle.Data) != 50 || middle.Data[0].ID != "doc-04951" || middle.Page.Previous == nil || middle.Page.NextCursor == nil {
		t.Fatal(middle.Page)
	}
	for _, page := range []string{"", "0", "-2", "x", "2&cursor=" + *first.Page.NextCursor, "2&locate_id=doc-09999"} {
		if r := h.do("GET", "/api/v1/browse?"+query+"&page="+page, "usr-a", ""); r.Status != http.StatusBadRequest {
			t.Fatalf("page=%q: %d", page, r.Status)
		}
	}
	last := browseAsOwner(t, h, query+"&locate_id=doc-09999")
	if len(last.Data) != 50 || last.Data[48].ID != "doc-09999" || last.Page.HasMore || last.Page.Previous == nil || last.Page.Cursor == nil || last.Page.Offset != 9950 {
		t.Fatal(last.Page)
	}
	prev := browseAsOwner(t, h, query+"&cursor="+*last.Page.Previous)
	if prev.Data[0].ID != "doc-09901" || prev.Data[49].ID != "doc-09950" {
		t.Fatal(prev.Page)
	}
	for _, change := range []string{"&category=docs", "&tag=blue", "&name=00051.md", "&q=xx", "&limit=12"} {
		resp := h.do("GET", "/api/v1/browse?"+query+"&cursor="+*first.Page.NextCursor+change, "usr-a", "")
		if resp.Status != 400 || decodeError(t, resp).Code != domain.CodeCursorExpired {
			t.Fatalf("accepted cursor after %s", change)
		}
	}
	if _, err := h.db.Exec(t.Context(), "DELETE FROM nodes WHERE parent_id = ? AND id > 'doc-09950'", folder.ID); err != nil {
		t.Fatal(err)
	}
	clamped := browseAsOwner(t, h, query+"&page=200")
	if clamped.Page.Offset != 9900 || clamped.Page.HasMore {
		t.Fatal(clamped.Page)
	}
	back := browseAsOwner(t, h, query+"&cursor="+*last.Page.Cursor)
	if len(back.Data) != 50 || back.Page.Offset != 9900 || back.Page.HasMore {
		t.Fatal(back.Page)
	}
}

func TestBrowsePageOrderAndLocation(t *testing.T) {
	h := newFilesHarness(t)
	// All timestamps tie. The penultimate page spans folders and files,
	// and the last page has a single row.
	_, err := h.db.Exec(t.Context(), `WITH items(id, name, kind, size) AS (VALUES
		('a','item-A','file',20), ('b','item-a','file',20), ('c','item-b','file',10),
		('d','item-D','folder',0), ('e','item-E','folder',0), ('f','item-F','folder',0),
		('g','item-G','folder',0), ('h','item-H','folder',0), ('i','item-I','folder',0),
		('j','item-J','folder',0)
	) INSERT INTO nodes(id, space_id, owner_id, display_name, normalized_name, kind, size_bytes,
		policy_id, tags_json, created_at, updated_at)
	SELECT id, 'space-a', 'usr-a', name, name, kind, size, 'pol-local', '["team"]', ?, ? FROM items`,
		domain.NowUTC(), domain.NowUTC())
	if err != nil {
		t.Fatal(err)
	}
	check := func(query, ids string, offset int) browsePage {
		t.Helper()
		r := browseAsOwner(t, h, query)
		var got strings.Builder
		for _, n := range r.Data {
			got.WriteString(n.ID)
		}
		p := r.Page
		if got.String() != ids || *p.Total != 10 || p.Offset != offset || p.HasMore != (offset < 9) ||
			(p.NextCursor != nil) != p.HasMore || (p.Previous != nil) != (offset > 0) {
			t.Fatalf("%s: ids=%s page=%+v", query, got.String(), p)
		}
		return p
	}
	for _, tc := range []struct{ query, penultimate, last string }{
		{"sort_by=updated_at", "dcb", "a"},
		{"sort_by=name&sort_dir=asc", "jab", "c"},
		{"sort_by=size&sort_dir=asc", "jca", "b"},
		{"sort_by=recent&sort_dir=asc", "ghi", "j"},
		{"sort_by=name&sort_dir=asc&q=item", "jab", "c"},
		{"sort_by=size&tag=team", "dba", "c"},
	} {
		base := "limit=3&" + tc.query
		page := check(base+"&page=3", tc.penultimate, 6)
		check(base+"&cursor="+*page.NextCursor, tc.last, 9)
		check(base+"&page=999", tc.last, 9)
		check(base+"&locate_id="+tc.penultimate[1:2], tc.penultimate, 6)
	}
	empty := browseAsOwner(t, h, "q=absent&page=999")
	if *empty.Page.Total != 0 || empty.Page.Offset != 0 || empty.Page.Previous != nil || empty.Page.HasMore {
		t.Fatal(empty.Page)
	}
	if r := h.do("GET", "/api/v1/browse?tag=absent&locate_id=a", "usr-a", ""); r.Status != http.StatusNotFound {
		t.Fatalf("located filtered node: %d", r.Status)
	}
}

func TestFileActivityPages(t *testing.T) {
	h := newFilesHarness(t)
	doc := h.createMarkdown("usr-a", "root", "notes.md", "text")
	if _, err := h.db.Exec(t.Context(), `WITH RECURSIVE n(i) AS (
		SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<105
	) INSERT INTO audit_logs(id,occurred_at,action,target_id) SELECT printf('event-%03d',i),?,'file.update',? FROM n`, domain.NowUTC(), doc.ID); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/files/" + doc.ID
	if r := h.do("GET", path+"?page=0", "usr-a", ""); r.Status != http.StatusBadRequest {
		t.Fatalf("invalid page: %d", r.Status)
	}
	for _, q := range []string{"", "?page=1", "?page=99"} {
		var body struct {
			Data struct {
				Page, Pages, Total int
				Activities         []domain.AuditEventDTO
			}
		}
		r := h.do("GET", path+q, "usr-a", "")
		if r.Status != 200 || json.Unmarshal(r.Body, &body) != nil {
			t.Fatalf("%s: %d", q, r.Status)
		}
		d := body.Data
		switch q {
		case "":
			if len(d.Activities) != 100 || d.Page != 0 {
				t.Fatal("default history limit")
			}
		case "?page=1":
			if len(d.Activities) != 10 || d.Page != 1 || d.Total < 105 || d.Pages != 11 {
				t.Fatal("first page")
			}
		default:
			if d.Page != 11 || len(d.Activities) != d.Total-100 {
				t.Fatal("last page")
			}
		}
	}
}

func TestBrowseScopeAndFilters(t *testing.T) {
	h := newFilesHarness(t)
	parent := h.createFolder("usr-a", "root", "100%")
	leaf := h.createFolder("usr-a", parent.ID, "照片")
	file := h.createMarkdown("usr-a", leaf.ID, "work_a.md", "text")
	h.createMarkdown("usr-a", leaf.ID, "workBa.md", "text")
	h.createMarkdown("usr-b", "root", "work_a.md", "other")
	tags := []string{`A_"B&`, "收藏"}
	body, _ := json.Marshal(map[string]any{"starred": true, "tags": tags, "custom_meta": map[string]string{"author": "Z&Q"}})
	if resp := h.do("PATCH", "/api/v1/files/"+file.ID, "usr-a", string(body)); resp.Status != 200 {
		t.Fatal(string(resp.Body))
	}
	for _, q := range []string{"q=work_a", "q=z%26q", "q=" + url.QueryEscape(tags[0]), "tag=" + url.QueryEscape(tags[0]), "category=docs&type=office&size_bucket=small&policy_id=pol-local&starred=true"} {
		page := browseAsOwner(t, h, "scope=all&"+q)
		if len(page.Data) != 1 || page.Data[0].ID != file.ID || page.Page.Parents[leaf.ID].ParentID != parent.ID {
			t.Fatal(q, page)
		}
	}
	for q, n := range map[string]int64{"q=work_a": 0, "q=%25": 1, "scope=all&category=docs&type=image": 0, "scope=all&q=NVMe": 4, "scope=all&size_bucket=large": 0, "scope=all&tag=A": 0} {
		page := browseAsOwner(t, h, q)
		if *page.Page.Total != n {
			t.Fatalf("%s expected %d got %d", q, n, *page.Page.Total)
		}
	}
	sub := browseAsOwner(t, h, "parent_id="+parent.ID+"&type=folder&name="+url.QueryEscape("照片"))
	if len(sub.Data) != 1 || sub.Data[0].ID != leaf.ID || sub.Page.ChildCounts[leaf.ID] != 2 {
		t.Fatal(sub)
	}
	tagged := browseAsOwner(t, h, "parent_id="+leaf.ID+"&with_tags=true&limit=1")
	if len(tagged.Page.Tags) != 2 {
		t.Fatal(tagged.Page)
	}
	for path, status := range map[string]int{"parent_id=" + parent.ID: 404, "scope=all&locate_id=" + file.ID: 404, "category=invalid": 400} {
		if resp := h.do("GET", "/api/v1/browse?"+path, "usr-b", ""); resp.Status != status {
			t.Fatal(path, resp.Status)
		}
	}
	if resp := h.do("GET", "/api/v1/browse", "", ""); resp.Status != 401 {
		t.Fatal(resp.Status)
	}
	if resp := h.do("DELETE", "/api/v1/files/"+leaf.ID, "usr-a", ""); resp.Status != 204 {
		t.Fatal(string(resp.Body))
	}
	gone := browseAsOwner(t, h, "scope=all&q=work")
	if len(gone.Data) != 0 || *gone.Page.Total != 0 || len(gone.Page.Parents) != 0 {
		t.Fatal(gone)
	}
}

func TestBrowseMediaAndSize(t *testing.T) {
	h := newFilesHarness(t)
	for _, row := range []struct {
		name, typ, kind string
		size            int64
	}{
		{"song", "video", "audio", 10 << 20}, {"movie", "video", "video", 100 << 20}, {"paper", "pdf", "", 500}, {"app", "code", "", 1}, {"img", "image", "", 10},
	} {
		_, err := h.db.Exec(t.Context(), `INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,file_type,media_kind,size_bytes,policy_id,created_at,updated_at)
			VALUES(?,'personal','usr-a',?,?,'file',?,?,?,'pol-local',?,?)`, row.name, row.name, row.name, row.typ, row.kind, row.size, domain.NowUTC(), domain.NowUTC())
		if err != nil {
			t.Fatal(err)
		}
	}
	for q, id := range map[string]string{"category=media&media_kind=audio&size_bucket=medium": "song", "category=media&media_kind=video&size_bucket=large": "movie", "category=docs&type=office": "paper", "category=docs&type=code": "app", "category=images": "img"} {
		got := browseAsOwner(t, h, "scope=all&"+q)
		if len(got.Data) != 1 || got.Data[0].ID != id {
			t.Fatal(q, got)
		}
	}
}

func TestBrowsePreviewOnly(t *testing.T) {
	h := newFilesHarness(t)
	dir := h.createFolder("usr-a", "root", "docs")
	h.createFolder("usr-a", dir.ID, "not-a-file.txt")
	for _, v := range []struct{ name, kind string }{
		{"a.md", "doc"}, {"b.zip", "archive"}, {"c.MARKDOWN", "doc"}, {"d.docx", "doc"}, {"e.json", "code"}, {"f.mp4", "video"}, {"g.jpg", "image"}, {"h.pdf", "pdf"},
	} {
		if _, err := h.db.Exec(t.Context(), `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,created_at,updated_at)
 VALUES(?,'personal','usr-a',?,?,?,'file',?,'pol-local',?,?)`, v.name, dir.ID, v.name, v.name, v.kind, domain.NowUTC(), domain.NowUTC()); err != nil {
			t.Fatal(err)
		}
	}
	base := "parent_id=" + dir.ID + "&limit=2&sort_by=name&sort_dir=asc"
	page := browseAsOwner(t, h, base+"&preview_only=true&locate_id=e.json")
	if *page.Page.Total != 6 || page.Page.Offset != 2 || len(page.Data) != 2 || page.Data[0].ID != "e.json" || page.Data[1].ID != "f.mp4" || page.Page.NextCursor == nil {
		t.Fatal(page)
	}
	r := h.do("GET", "/api/v1/browse?"+base+"&cursor="+url.QueryEscape(*page.Page.NextCursor), "usr-a", "")
	if r.Status != 400 {
		t.Fatalf("cursor changed scope: %d", r.Status)
	}
	images := browseAsOwner(t, h, base+"&preview_only=true&category=images")
	if *images.Page.Total != 1 || images.Data[0].ID != "g.jpg" {
		t.Fatal(images)
	}
}
