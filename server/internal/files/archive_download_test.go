package files_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"math/rand"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (f *appFixture) archiveServer() *httptest.Server {
	ts := httptest.NewServer(httpwrap.Middleware(nil, httpwrap.NewMetrics(), nil, "")(f.mux))
	f.t.Cleanup(ts.Close)
	return ts
}

func (f *appFixture) downloadArchive(ts *httptest.Server, uid, filename string, ids ...string) *http.Response {
	f.t.Helper()
	body, err := json.Marshal(map[string]any{"node_ids": ids, "filename": filename})
	if err != nil {
		f.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(f.t.Context(), "POST", ts.URL+"/api/v1/files/archive", bytes.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if uid != "" {
		login := httptest.NewRecorder()
		_, csrf, err := f.auth.CreateSessionForUser(f.t.Context(), login, req, uid, false)
		if err != nil {
			f.t.Fatal(err)
		}
		req.Header.Set("X-CSRF-Token", csrf)
		for _, c := range login.Result().Cookies() {
			req.AddCookie(c)
		}
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func checkArchiveError(t *testing.T, res *http.Response, status int, code string) {
	t.Helper()
	defer res.Body.Close()
	if res.StatusCode != status || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") || res.Header.Get("Content-Disposition") != "" {
		t.Fatalf("want JSON %d, got %s %v", status, res.Status, res.Header)
	}
	var env struct {
		RequestID string `json:"request_id"`
		Error     domain.APIError
	}
	if err := json.NewDecoder(res.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if env.RequestID == "" || env.RequestID != res.Header.Get("X-Request-Id") || env.Error.Code != code {
		t.Fatalf("want %s and matching request ID, got %+v", code, env)
	}
}

func TestArchiveDownloadSelection(t *testing.T) {
	f := appSite(t)
	folder := func(parent, name string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"parent_id": parent, "name": name})
		w := f.call("alice", "POST", "folders", string(body), 201)
		var env struct{ Data domain.NodeDTO }
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		return env.Data.ID
	}
	left, right := folder("root", "左"), folder("root", "右")
	a, b := folder(left, "相册"), folder(right, "相册")
	nested := folder(folder(a, "2026"), "冬")
	child := f.put(nested, "一.txt", []byte("雪"))
	folder(a, "空目录")
	f.put(b, "一.txt", []byte("雨"))
	f.put(b, "empty.txt", nil)
	deleted := f.put(b, "deleted.txt", []byte("gone"))
	f.call("alice", "DELETE", "files/"+deleted, "", 204)
	same := f.put("root", "相册", []byte("file"))
	first := f.put(left, "note.txt", []byte("left"))
	second := f.put(right, "note.txt", []byte("right"))
	numbered := f.put(left, "note (2).txt", []byte("original"))
	res := f.downloadArchive(f.archiveServer(), "alice", "选中项目", child, nested, a, b, a, same, first, second, numbered, first)
	defer res.Body.Close()
	disposition, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
	if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/zip" || disposition != "attachment" || params["filename"] != "选中项目.zip" {
		t.Fatalf("archive: %s %v", res.Status, res.Header)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"相册/": "", "相册/2026/": "", "相册/2026/冬/": "", "相册/2026/冬/一.txt": "雪", "相册/空目录/": "",
		"相册 (2)/": "", "相册 (2)/一.txt": "雨", "相册 (2)/empty.txt": "", "相册 (3)": "file",
		"note.txt": "left", "note (3).txt": "right", "note (2).txt": "original",
	}
	for _, file := range z.File {
		content, ok := want[file.Name]
		if !ok || file.FileInfo().IsDir() != strings.HasSuffix(file.Name, "/") {
			t.Fatalf("unexpected or duplicate entry %q", file.Name)
		}
		delete(want, file.Name)
		rc, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil || string(b) != content {
			t.Fatalf("%s: got %q, %v; want %q", file.Name, b, err, content)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing entries: %v", want)
	}
}

func TestArchiveDownloadReadFailures(t *testing.T) {
	f := appSite(t)
	ts := f.archiveServer()
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/changed":
			// A full response longer than the stored size must not be silently clipped.
			w.Write([]byte("abcdefg"))
		case "/short":
			// The provider reports the expected object size but ends the stream early.
			w.Header().Set("Content-Range", "bytes 0-5/6")
			w.WriteHeader(206)
			w.Write([]byte("abc"))
		default:
			t.Errorf("unexpected object path: %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	if _, err := f.d.Exec(t.Context(), `INSERT INTO storage_policies(id,name,label,driver,endpoint,created_at,updated_at)
		VALUES('dav','dav','dav','webdav',?,'','')`, remote.URL); err != nil {
		t.Fatal(err)
	}
	// Use incompressible bytes so both ZIP and net/http have flushed before the next object.
	data := make([]byte, 128<<10)
	rand.New(rand.NewSource(1)).Read(data)
	large := f.put("root", "large.bin", data)
	small := f.put("root", "small.txt", []byte("ok"))
	for _, key := range []string{"missing", "changed", "short"} {
		id := f.put("root", key, []byte("abcdef"))
		if _, err := f.d.Exec(t.Context(), `UPDATE objects SET policy_id='dav',storage_key=? WHERE id=(SELECT object_id FROM nodes WHERE id=?)`, key, id); err != nil {
			t.Fatal(err)
		}
		checkArchiveError(t, f.downloadArchive(ts, "alice", "", small, id), 503, domain.CodeStorageUnavailable)
		res := f.downloadArchive(ts, "alice", "", large, id)
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || !bytes.HasPrefix(body, []byte("PK\x03\x04")) || err == nil {
			t.Fatalf("%s: expected interrupted ZIP, got %s, %d bytes, %v", key, res.Status, len(body), err)
		}
	}
}

func TestArchiveDownloadAccess(t *testing.T) {
	f := appSite(t)
	ts := f.archiveServer()
	id := f.put("root", "private.txt", []byte("private"))
	checkArchiveError(t, f.downloadArchive(ts, "", "", id), 401, domain.CodeSessionExpired)
	f.call("alice", "POST", "files/archive", `{"node_ids":["`+id+`"]}`, 403, "X-CSRF-Token", "")
	checkArchiveError(t, f.downloadArchive(ts, "bob", "", id), 404, domain.CodeResourceNotFound)
	trashed := f.put("root", "trashed.txt", nil)
	f.call("alice", "DELETE", "files/"+trashed, "", 204)
	checkArchiveError(t, f.downloadArchive(ts, "alice", "", id, trashed), 404, domain.CodeResourceNotFound)
	missing := f.put("root", "missing.txt", []byte("missing"))
	if _, err := f.d.Exec(t.Context(), "UPDATE nodes SET object_id=NULL WHERE id=?", missing); err != nil {
		t.Fatal(err)
	}
	checkArchiveError(t, f.downloadArchive(ts, "alice", "", id, missing), 404, domain.CodeResourceNotFound)
	if _, err := f.d.Exec(t.Context(), "UPDATE storage_policies SET enabled=0 WHERE id='pol-local'"); err != nil {
		t.Fatal(err)
	}
	checkArchiveError(t, f.downloadArchive(ts, "alice", "", id), 503, domain.CodeStorageUnavailable)
	if _, err := f.d.Exec(t.Context(), "INSERT INTO system_settings(key,value_json,updated_at) VALUES('download_enabled','false','')"); err != nil {
		t.Fatal(err)
	}
	checkArchiveError(t, f.downloadArchive(ts, "alice", "", id), 403, domain.CodePermissionDenied)
}
