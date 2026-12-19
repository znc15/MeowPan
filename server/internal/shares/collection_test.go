package shares

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

func zipContents(t *testing.T, r testResponse) map[string]string {
	t.Helper()
	if r.Status != 200 || r.Header.Get("Content-Type") != "application/zip" || !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("zip status=%d", r.Status)
	}
	z, err := zip.NewReader(bytes.NewReader(r.Body), int64(len(r.Body)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		if _, ok := files[f.Name]; ok {
			t.Fatal("duplicate entry", f.Name)
		}
		rd, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rd)
		rd.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(data)
	}
	return files
}

func TestShareCollectionTree(t *testing.T) {
	h := newSharesHarness(t)
	h.insertFolder("private-parent", "usr-a", "root", "Private")
	h.insertFolder("trip", "usr-a", "private-parent", "Trip")
	h.insertFolder("sub", "usr-a", "trip", "Maps")
	h.insertFile("covered", "usr-a", "sub", "track.txt", "text/plain", "trail")
	h.insertFile("doc1", "usr-a", "private-parent", "doc.txt", "text/plain", "one")
	h.insertFile("doc2", "usr-a", "root", "doc.txt", "text/plain", "two")
	h.insertFile("outside", "usr-a", "private-parent", "notes.txt", "text/plain", "private")
	execute(h, `UPDATE nodes SET custom_meta_json='{"private-key":"private-value"}',tags_json='["private-tag"]' WHERE id='doc1'`)
	sh := h.createShare("usr-a", `{"collection_name":"  旅行日志  ","node_ids":["doc2","covered","trip","doc1"],"password":"Travel99"}`)
	if !sh.IsCollection || sh.ItemCount == nil || *sh.ItemCount != 3 || sh.NodeID != sh.ID || sh.NodeKind != "folder" || sh.NodeName != "旅行日志" {
		t.Fatal("unexpected collection description")
	}
	own := "/api/v1/shares/" + sh.ID
	public := "/api/v1/public/shares/" + sh.Token
	expect(t, h.do("GET", own+"/collection", "usr-b", ""), 404)
	members := decodeData[collectionDTO](t, expect(t, h.do("GET", own+"/collection", "usr-a", ""), 200))
	if members.Parents["private-parent"].Name != "Private" || len(members.Items) != 3 || members.Items[0].ID != "doc2" || members.Items[1].ID != "trip" || members.Items[2].ID != "doc1" || members.Version != 1 {
		t.Fatal("unexpected order or subtree overlap")
	}
	for _, term := range []string{"旅行日志", "DOC.TXT", "Trip"} {
		page := decodeData[sharePage](t, expect(t, h.do("GET", "/api/v1/shares?page=1&q="+url.QueryEscape(term), "usr-a", ""), 200))
		if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != sh.ID || page.Items[0].ItemCount == nil || *page.Items[0].ItemCount != 3 || page.Items[0].NodeName != "旅行日志" {
			t.Fatal("owner search", term)
		}
	}
	locked := expect(t, h.do("GET", public+"?node_id=doc2", "", ""), 200)
	if bytes.Contains(locked.Body, []byte("doc.txt")) || bytes.Contains(locked.Body, []byte("children")) || bytes.Contains(locked.Body, []byte("item_count")) {
		t.Fatal("locked collection disclosed contents")
	}
	for _, suffix := range []string{"/preview?node_id=covered", "/archive", "/children", "/download?node_id=doc2"} {
		expect(t, h.do("GET", public+suffix, "", ""), 403)
	}
	r := expect(t, h.do("POST", public+"/unlock", "", `{"code":"Travel99"}`), 200)
	cookie := map[string]string{"Cookie": cookieFromResponse(t, r, "meowpan_share_"+sh.ID)}
	for _, private := range []string{"private-parent", "private-value", "private-tag", "outside", "track.txt"} {
		if bytes.Contains(r.Body, []byte(private)) {
			t.Fatalf("leaked %s", private)
		}
	}
	var root struct {
		Count    int            `json:"item_count"`
		Node     guestNodeDTO   `json:"node"`
		Children []guestNodeDTO `json:"children"`
	}
	if err := json.Unmarshal(decodeData[json.RawMessage](t, r), &root); err != nil {
		t.Fatal(err)
	}
	if root.Count != 3 || len(root.Children) != 3 || root.Node.ID != sh.ID || root.Children[2].ParentID != sh.ID || root.Children[2].DisplayName != "doc (2).txt" {
		t.Fatal("missing virtual root")
	}
	get := func(path string, code int) testResponse {
		return expect(t, h.do("GET", public+path, "", "", cookie), code)
	}
	if string(get("/preview?node_id=covered", 200).Body) != "trail" {
		t.Fatal("preview bytes")
	}
	download := get("/download?node_id=doc1", 200)
	if !strings.Contains(download.Header.Get("Content-Disposition"), "doc (2).txt") || string(download.Body) != "one" {
		t.Fatal("download bytes")
	}
	for _, p := range []string{"/children?parent_id=private-parent", "/children?parent_id=private-parent&page=1", "/download?node_id=outside", "/preview?node_id=outside", "?node_id=outside"} {
		get(p, 403)
	}
	get("/download", 400)
	get("/archive?node_id=outside", 400)
	entries := zipContents(t, get("/archive", 200))
	listed := decodeData[[]domain.ShareDTO](t, h.do("GET", "/api/v1/shares", "usr-a", ""))
	if len(listed) != 1 || listed[0].Downloads != 2 {
		t.Fatal("a preview must not count as a download")
	}
	if !reflect.DeepEqual(entries, map[string]string{"doc.txt": "two", "doc (2).txt": "one", "Trip/": "", "Trip/Maps/": "", "Trip/Maps/track.txt": "trail"}) {
		t.Fatal(entries)
	}
	execute(h, "UPDATE nodes SET parent_id='root' WHERE id='covered'")
	get("/download?node_id=covered", 403)
	get("/preview?node_id=covered", 403)
	h.insertFile("today", "usr-a", "trip", "today.txt", "text/plain", "live")
	if string(get("/download?node_id=today", 200).Body) != "live" {
		t.Fatal("new child not accessible")
	}
	entries = zipContents(t, get("/archive", 200))
	if len(entries) != 5 || entries["Trip/today.txt"] != "live" {
		t.Fatal(entries)
	}
	expect(t, h.do("GET", own+"/access", "usr-a", ""), 403)
	expect(t, access(h, sh.ID, 1, true, 0, ""), 403)
	expect(t, h.do("POST", public+"/reshare?node_id=trip", "usr-b", "", cookie), 403)

	body := `{"collection_name":"更新版","auth_version":1,"node_ids":["trip","doc1"],"allow_preview":true,"allow_download":false}`
	expect(t, h.do("PUT", own+"/collection", "usr-b", body), 404)
	edited := decodeData[collectionDTO](t, expect(t, h.do("PUT", own+"/collection", "usr-a", body), 200))
	if edited.Version != 2 || edited.Name != "更新版" || len(edited.Items) != 2 || edited.Download {
		t.Fatal("edit not committed")
	}
	expect(t, h.do("PUT", own+"/collection", "usr-a", body), 412)
	get("/children", 403)
	r = expect(t, h.do("POST", public+"/unlock", "", `{"code":"Travel99"}`), 200)
	cookie["Cookie"] = cookieFromResponse(t, r, "meowpan_share_"+sh.ID)
	get("/preview?node_id=doc2", 403)
	get("/preview?node_id=doc1", 200)
	get("/download?node_id=doc1", 403)
	get("/archive", 403)
	expect(t, h.do("DELETE", own, "usr-a", ""), 204)
	for _, path := range []string{"", "/children", "/preview?node_id=doc1", "/archive", "/download?node_id=today"} {
		get(path, 404)
	}
}

func TestShareCollectionValidationAndPaging(t *testing.T) {
	h := newSharesHarness(t)
	h.insertFolder("album", "usr-a", "root", "Album")
	h.insertFolder("other", "usr-b", "root", "Hidden")
	h.insertFolder("gone", "usr-a", "root", "Gone")
	execute(h, "UPDATE nodes SET deleted_at=? WHERE id='gone'", domain.NowUTC())
	for _, tt := range []struct {
		body   string
		status int
	}{
		{`{"node_ids":[]}`, 400}, {`{"node_id":"album","node_ids":["album"]}`, 400},
		{`{"node_ids":["album","album"]}`, 400},
		{`{"node_ids":["album","gone"]}`, 404}, {`{"node_ids":["album","other"]}`, 404},
		{`{"node_ids":["album"],"collection_name":"../test"}`, 400},
		{`{"node_ids":["album"],"collection_name":"` + strings.Repeat("字", 81) + `"}`, 400},
	} {
		expect(t, h.do("POST", "/api/v1/shares", "usr-a", tt.body), tt.status)
	}
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = fmt.Sprintf("f%03d", i)
		h.insertFolder(ids[i], "usr-a", "album", fmt.Sprintf("Set_%03d", i))
	}
	body, _ := json.Marshal(map[string]any{"node_ids": ids})
	expect(t, h.do("POST", "/api/v1/shares", "usr-a", string(body)), 400)
	body, _ = json.Marshal(map[string]any{"node_ids": ids[:100]})
	if sh := h.createShare("usr-a", string(body)); sh.ItemCount == nil || *sh.ItemCount != 100 {
		t.Fatal("100-member collection")
	}
	sh := h.createShare("usr-a", `{"node_ids":["album"],"allow_preview":false}`)
	public := "/api/v1/public/shares/" + sh.Token
	type page struct {
		Items []guestNodeDTO `json:"items"`
		Total int            `json:"total"`
		Page  int            `json:"page"`
		Pages int            `json:"total_pages"`
	}
	getPage := func(q string) page {
		return decodeData[page](t, expect(t, h.do("GET", public+"/children?"+q, "", ""), 200))
	}
	if p := getPage("page=99&parent_id=album"); p.Page != 11 || p.Total != 101 || len(p.Items) != 1 || p.Items[0].ID != "f100" {
		t.Fatal(p)
	}
	if p := getPage("page=1&parent_id=album&q=set_09"); p.Total != 10 || p.Items[0].ID != "f090" {
		t.Fatal(p)
	}
	if p := getPage("page=1&q=album"); p.Total != 1 || p.Items[0].ParentID != sh.ID {
		t.Fatal(p)
	}
	h.insertFile("child", "usr-a", "album", "a.txt", "text/plain", "a")
	expect(t, h.do("GET", public+"/preview?node_id=child", "", ""), 403)
	expect(t, h.do("GET", public+"/download?node_id=child", "", ""), 200)
	expect(t, h.do("GET", public+"/children?parent_id=album&page=0", "", ""), 400)
	execute(h, "UPDATE groups SET share_enabled=0 WHERE id='grp-user'")
	expect(t, h.do("GET", public+"/archive", "", ""), 403)
	execute(h, "UPDATE groups SET share_enabled=1 WHERE id='grp-user'")
	execute(h, "UPDATE shares SET expires_at='2000-01-01T00:00:00Z' WHERE id=?", sh.ID)
	expect(t, h.do("GET", public+"/archive", "", ""), 404)
}

func TestShareCollectionDetach(t *testing.T) {
	h := newSharesHarness(t)
	h.insertFolder("a", "usr-a", "root", "A")
	h.insertFolder("b", "usr-a", "root", "B")
	sh := h.createShare("usr-a", `{"node_ids":["a","b"]}`)
	own := "/api/v1/shares/" + sh.ID + "/collection"
	public := "/api/v1/public/shares/" + sh.Token
	expect(t, h.do("PUT", own, "usr-a", `{"node_ids":["b","missing"],"collection_name":"Test","auth_version":1,"allow_preview":true,"allow_download":true}`), 404)
	before := decodeData[collectionDTO](t, expect(t, h.do("GET", own, "usr-a", ""), 200))
	if before.Version != 1 || len(before.Items) != 2 {
		t.Fatal("invalid edit replaced members")
	}
	execute(h, "UPDATE nodes SET deleted_at=? WHERE id='a'", domain.NowUTC())
	execute(h, "UPDATE nodes SET deleted_at=NULL WHERE id='a'")
	expect(t, h.do("GET", public+"/children?parent_id=a", "", ""), 403)
	execute(h, "DELETE FROM nodes WHERE id='a'")
	members := decodeData[collectionDTO](t, expect(t, h.do("GET", own, "usr-a", ""), 200))
	if len(members.Items) != 1 || members.Items[0].ID != "b" || members.Version != 2 {
		t.Fatal("anchor not rotated")
	}
	execute(h, "UPDATE nodes SET deleted_at=? WHERE id='b'", domain.NowUTC())
	execute(h, "UPDATE nodes SET deleted_at=NULL WHERE id='b'")
	expect(t, h.do("GET", public, "", ""), 404)
	expect(t, h.do("GET", public+"/archive", "", ""), 404)
	page := decodeData[sharePage](t, expect(t, h.do("GET", "/api/v1/shares?page=1&status=revoked", "usr-a", ""), 200))
	if len(page.Items) != 1 || page.Items[0].ItemCount == nil || *page.Items[0].ItemCount != 0 {
		t.Fatal("revoked empty collection lost its count")
	}
}
