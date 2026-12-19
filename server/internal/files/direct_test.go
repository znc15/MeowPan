package files

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

type directResult struct {
	ID        string
	URL       string
	ExpiresAt *time.Time `json:"expires_at"`
	Downloads int
}

func newDirectHarness(t *testing.T) *filesHarness {
	t.Helper()
	h := newFilesHarness(t)
	h.cfg.ActiveKeyVer = "test"
	h.cfg.MasterKeys = map[string][]byte{"test": make([]byte, 32)}
	return h
}

func (h *filesHarness) makeLink(id, body string) directResult {
	h.t.Helper()
	r := h.do("POST", "/api/v1/files/"+id+"/direct-links", "usr-a", body)
	if r.Status != 201 {
		h.t.Fatalf("create link: %d %s", r.Status, r.Body)
	}
	return decodeData[directResult](h.t, r)
}

func TestDirectoryLinkRelativePaths(t *testing.T) {
	h := newDirectHarness(t)
	root := h.createFolder("usr-a", "root", "站点")
	dir := h.createFolder("usr-a", root.ID, "资源")
	createUploadedFile(t, h, "usr-a", dir.ID, "café #1%.html", "text/html", "<script>1</script>")
	createUploadedFile(t, h, "usr-a", "root", "outside.txt", "text/plain", "private")
	l := h.makeLink(root.ID, `{"max_downloads":2}`)
	if !strings.HasSuffix(l.URL, "/") || l.ExpiresAt == nil || time.Until(*l.ExpiresAt) < 6*24*time.Hour {
		t.Fatal("directory links need a stable prefix and a default expiry")
	}
	sub := url.PathEscape(dir.DisplayName)
	name := url.PathEscape("cafe\u0301 #1%.html")
	for _, suffix := range []string{"", sub, sub + "/", "outside.txt", "%2e%2e/outside.txt", sub + "%2F" + name,
		sub + "/%2e/" + name, sub + "%5C" + name, name + "/other", "missing"} {
		if got := h.do("GET", l.URL+suffix, "", "").Status; got != 404 {
			t.Fatalf("invalid relative path %q: %d", suffix, got)
		}
	}
	path := l.URL + sub + "/" + name
	if r := h.do("HEAD", path, "", ""); r.Status != 200 || len(r.Body) != 0 {
		t.Fatalf("HEAD: %d (%d bytes)", r.Status, len(r.Body))
	}
	if got := h.do("GET", path, "", "", map[string]string{"Range": "bytes=999-"}).Status; got != 416 {
		t.Fatalf("invalid range: %d", got)
	}
	r := h.do("GET", path, "", "", map[string]string{"Range": "bytes=1-6"})
	if r.Status != 206 || string(r.Body) != "script" || r.Header.Get("Content-Range") != "bytes 1-6/18" {
		t.Fatalf("partial: %d %q %q", r.Status, r.Body, r.Header.Get("Content-Range"))
	}
	r = h.do("GET", path, "", "")
	if r.Status != 200 || string(r.Body) != "<script>1</script>" ||
		!strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") ||
		!strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") ||
		r.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("HTML download: %d %v", r.Status, r.Header)
	}
	if got := h.do("HEAD", path, "", "").Status; got != 404 {
		t.Fatalf("exhausted link: %d", got)
	}
}

func TestDirectoryLinkMovesAndRevocation(t *testing.T) {
	h := newDirectHarness(t)
	container := h.createFolder("usr-a", "root", "projects")
	root := h.createFolder("usr-a", "root", "photos")
	dir := h.createFolder("usr-a", root.ID, "old")
	f := h.createMarkdown("usr-a", dir.ID, "note", "hello")
	l := h.makeLink(root.ID, "")
	assert := func(method, path, user, body string, want int) {
		t.Helper()
		if r := h.do(method, path, user, body); r.Status != want {
			t.Fatalf("%s: got %d, want %d", method, r.Status, want)
		}
	}
	list := "/api/v1/files/" + root.ID + "/direct-links"
	assert("GET", list, "usr-b", "", 404)
	assert("POST", list, "usr-b", "", 404)
	assert("POST", list, "usr-a", `{"expires_at":"2020-01-01T00:00:00Z"}`, 400)
	assert("POST", list, "usr-a", `{"max_downloads":-1}`, 400)
	assert("PATCH", "/api/v1/files/"+root.ID, "usr-a", `{"parent_id":"`+container.ID+`","display_name":"new"}`, 200)
	assert("GET", l.URL+"old/"+f.DisplayName, "", "", 200)
	assert("PATCH", "/api/v1/files/"+dir.ID, "usr-a", `{"display_name":"docs"}`, 200)
	assert("GET", l.URL+"old/"+f.DisplayName, "", "", 404)
	assert("GET", l.URL+"docs/"+f.DisplayName, "", "", 200)
	assert("PATCH", "/api/v1/files/"+f.ID, "usr-a", `{"parent_id":"root"}`, 200)
	assert("GET", l.URL+"docs/"+f.DisplayName, "", "", 404)
	assert("PATCH", "/api/v1/files/"+f.ID, "usr-a", `{"parent_id":"`+root.ID+`"}`, 200)
	assert("GET", l.URL+f.DisplayName, "", "", 200)
	links := decodeData[[]directResult](t, h.do("GET", list, "usr-a", ""))
	if len(links) != 1 || links[0].URL != l.URL || links[0].Downloads != 3 {
		t.Fatal("link list did not retain the same base URL and successful GET count")
	}
	remove := "/api/v1/direct-links/" + l.ID
	assert("DELETE", remove, "usr-b", "", 409)
	assert("DELETE", remove, "usr-a", "", 204)
	assert("GET", l.URL+f.DisplayName, "", "", 404)
}

func TestDirectoryLinkLivePermissions(t *testing.T) {
	h := newDirectHarness(t)
	root := h.createFolder("usr-a", "root", "files")
	dir := h.createFolder("usr-a", root.ID, "docs")
	f := h.createMarkdown("usr-a", dir.ID, "note", "hello")
	l := h.makeLink(root.ID, "")
	path := l.URL + "docs/" + f.DisplayName
	change := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.db.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(status int) {
		t.Helper()
		if r := h.do("GET", path, "", ""); r.Status != status {
			t.Fatalf("public link: got %d, want %d", r.Status, status)
		}
	}
	change("UPDATE groups SET share_enabled=0 WHERE id='grp-user'")
	check(404)
	if got := h.do("POST", "/api/v1/files/"+root.ID+"/direct-links", "usr-a", "").Status; got != 403 {
		t.Fatalf("sharing disabled: %d", got)
	}
	change("UPDATE groups SET share_enabled=1 WHERE id='grp-user'")
	change("UPDATE users SET status='disabled' WHERE id='usr-a'")
	check(404)
	change("UPDATE users SET status='active' WHERE id='usr-a'")
	change("INSERT INTO system_settings(key,value_json,updated_at) VALUES('public_share_enabled','false','')")
	check(404)
	change("UPDATE system_settings SET key='download_enabled' WHERE key='public_share_enabled'")
	check(403)
	change("DELETE FROM system_settings WHERE key='download_enabled'")
	change("INSERT INTO storage_policies(id,name,label,driver,created_at,updated_at) VALUES('other','other','other','google_drive','','')")
	change("INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','other')")
	change("UPDATE nodes SET policy_id='other' WHERE id=?", dir.ID)
	check(404)
	if got := h.do("POST", "/api/v1/files/"+dir.ID+"/direct-links", "usr-a", "").Status; got != 403 {
		t.Fatalf("cloud drive: %d", got)
	}
	change("UPDATE nodes SET policy_id='pol-local' WHERE id=?", dir.ID)
	change("UPDATE objects SET policy_id='other' WHERE id=(SELECT object_id FROM nodes WHERE id=?)", f.ID)
	check(404)
	change("UPDATE storage_policies SET driver='s3' WHERE id='other'")
	check(200)
	change("DELETE FROM group_policies WHERE policy_id='other'")
	check(404)
	change("UPDATE objects SET policy_id='pol-local' WHERE policy_id='other'")
	change("UPDATE nodes SET deleted_at='2026-01-01T00:00:00Z' WHERE id=?", dir.ID)
	check(404)
	change("UPDATE nodes SET deleted_at=NULL WHERE id=?", dir.ID)
	check(200)
	change("UPDATE direct_links SET expires_at='2020-01-01T00:00:00Z' WHERE id=?", l.ID)
	check(404)
}

func TestDirectoryLinkInheritedPreference(t *testing.T) {
	h := newDirectHarness(t)
	for _, stmt := range []string{
		"INSERT INTO storage_policies(id,name,label,driver,created_at,updated_at) VALUES('cloud','cloud','cloud','webdav','','')",
		"INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','pol-local')",
		"UPDATE groups SET default_policy_id='cloud' WHERE id='grp-user'",
	} {
		if _, err := h.db.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	root := h.createFolder("usr-a", "root", "site")
	dir := h.createFolder("usr-a", root.ID, "docs")
	set := func(id, policy string) {
		t.Helper()
		if r := h.do("PUT", "/api/v1/files/"+id+"/policy", "usr-a", `{"policy_id":"`+policy+`"}`); r.Status != 200 {
			t.Fatalf("set preference: %d %s", r.Status, r.Body)
		}
	}
	set(root.ID, "pol-local")
	f := h.createMarkdown("usr-a", dir.ID, "note", "hello")
	rootURL := h.makeLink(root.ID, "").URL + "docs/" + f.DisplayName
	childURL := h.makeLink(dir.ID, "").URL + f.DisplayName
	check := func(status int) {
		t.Helper()
		for _, path := range []string{rootURL, childURL} {
			if r := h.do("GET", path, "", ""); r.Status != status {
				t.Fatalf("directory link: got %d, want %d", r.Status, status)
			}
		}
	}
	check(200)
	set(dir.ID, "cloud")
	check(404)
	set(dir.ID, "")
	check(200)
	set(root.ID, "")
	check(404)
}

func TestDirectoryLinkConcurrentLimit(t *testing.T) {
	h := newDirectHarness(t)
	root := h.createFolder("usr-a", "root", "files")
	a := h.createMarkdown("usr-a", root.ID, "first", "A")
	b := h.createMarkdown("usr-a", root.ID, "second", "B")
	l := h.makeLink(root.ID, `{"max_downloads":1}`)
	results := make(chan int, 8)
	for i := range cap(results) {
		name := []string{a.DisplayName, b.DisplayName}[i%2]
		go func() { results <- h.do("GET", l.URL+name, "", "").Status }()
	}
	counts := map[int]int{}
	for range cap(results) {
		counts[<-results]++
	}
	if counts[200] != 1 || counts[404] != cap(results)-1 {
		t.Fatal(counts)
	}
}

func TestDirectLinksTrashAndRestore(t *testing.T) {
	h := newDirectHarness(t)
	top := h.createFolder("usr-a", "root", "top")
	root := h.createFolder("usr-a", top.ID, "files")
	f := h.createMarkdown("usr-a", root.ID, "文档", "original")
	single, dir := h.makeLink(f.ID, ""), h.makeLink(root.ID, "")
	if single.ExpiresAt != nil || !strings.HasSuffix(single.URL, "/"+url.PathEscape(f.DisplayName)) {
		t.Fatal("single file name or expiry changed")
	}
	if r := h.do("GET", single.URL, "", ""); r.Status != 200 || string(r.Body) != "original" {
		t.Fatalf("single file download: %d", r.Status)
	}
	if r := h.do("GET", single.URL+"/unused", "", ""); r.Status != 404 {
		t.Fatalf("single file accepted a subtree: %d", r.Status)
	}
	if r := h.do("DELETE", "/api/v1/files/"+top.ID, "usr-a", ""); r.Status != 204 {
		t.Fatalf("trash: %d", r.Status)
	}
	if _, err := h.db.Exec(t.Context(), "UPDATE nodes SET deleted_at=NULL,purge_at=NULL,deleted_root_id='' WHERE deleted_root_id=?", top.ID); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{single.URL, dir.URL + url.PathEscape(f.DisplayName)} {
		if r := h.do("GET", link, "", ""); r.Status != 404 {
			t.Fatalf("restored an old link: %d", r.Status)
		}
	}
}
