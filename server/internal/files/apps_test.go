package files_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/jobs"
	"github.com/meowpan/server/internal/storage"
)

type appFixture struct {
	t    *testing.T
	d    *db.DB
	s    *files.Service
	mux  *http.ServeMux
	auth *auth.Service
}

func appSite(t *testing.T) *appFixture {
	t.Helper()
	cfg := &config.Config{DataDir: t.TempDir(), BaseURL: "http://host.test", MaxUploadBytes: 1 << 30, SessionSecret: []byte("file-apps-test")}
	d, err := db.Open(filepath.Join(cfg.DataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := t.Context()
	if err = d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = d.SeedDefaults(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{"alice", "bob"} {
		now := domain.NowUTC()
		if _, err = d.Exec(ctx, `INSERT INTO users(id,email,name,group_id,created_at,updated_at,quota_limit_bytes) VALUES(?,?,?,'grp-user',?,?,?)`, uid, uid+"@example.test", uid, now, now, 1<<30); err != nil {
			t.Fatal(err)
		}
	}
	a := auth.NewService(d, cfg)
	reg := storage.NewRegistry(d, cfg)
	runner := jobs.NewRunner(d, reg, nil)
	s := files.NewService(d, cfg, a, reg, runner)
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); runner.Start(run) }()
	t.Cleanup(func() { cancel(); <-done })
	return &appFixture{t, d, s, mux, a}
}
func (f *appFixture) call(uid, method, endpoint, body string, status int, headers ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, "/api/v1/"+endpoint, strings.NewReader(body))
	if uid != "" {
		login := httptest.NewRecorder()
		_, csrf, err := f.auth.CreateSessionForUser(f.t.Context(), login, r, uid, false)
		if err != nil {
			f.t.Fatal(err)
		}
		r.Header.Set("X-CSRF-Token", csrf)
		for _, c := range login.Result().Cookies() {
			r.AddCookie(c)
		}
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != status {
		f.t.Fatalf("%s %s: %d want %d (%s)", method, strings.Split(endpoint, "?")[0], w.Code, status, w.Body.String())
	}
	return w
}
func (f *appFixture) put(parent, name string, b []byte) string {
	f.t.Helper()
	id, err := f.s.StoreStream(f.t.Context(), files.StreamWrite{User: "alice", Parent: parent, Name: name, Source: "upload", Size: int64(len(b))}, bytes.NewReader(b))
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}
func (f *appFixture) run(kind, name, node, expected string, other ...string) string {
	f.t.Helper()
	req, _ := json.Marshal(map[string]any{"name": name, "node_ids": append([]string{node}, other...)})
	w := f.call("alice", "POST", "files/"+kind, string(req), 202)
	var job struct {
		Data struct {
			ID string `json:"job_id"`
		}
	}
	if json.Unmarshal(w.Body.Bytes(), &job) != nil || job.Data.ID == "" {
		f.t.Fatal("missing job")
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		var status, raw, msg string
		if err := f.d.QueryRow(f.t.Context(), "SELECT status,result_json,error_message FROM jobs WHERE id=?", job.Data.ID).Scan(&status, &raw, &msg); err != nil {
			f.t.Fatal(err)
		}
		if status == "failed" || status == "succeeded" {
			if status != expected {
				f.t.Fatalf("%s: %s %s", kind, status, msg)
			}
			var res map[string]string
			if err := json.Unmarshal([]byte(raw), &res); err != nil {
				f.t.Fatal(err)
			}
			return res["node_id"]
		}
		time.Sleep(15 * time.Millisecond)
	}
	f.t.Fatal("worker timeout")
	return ""
}

func zipData(t *testing.T, items map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for k, v := range items {
		w, err := z.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestFileAppsArchive(t *testing.T) {
	f := appSite(t)
	ctx := t.Context()
	w := f.call("alice", "POST", "folders", `{"name":"相册"}`, 201)
	var folder struct{ Data domain.NodeDTO }
	if err := json.Unmarshal(w.Body.Bytes(), &folder); err != nil {
		t.Fatal(err)
	}
	content := "hello 网盘"
	inside := f.put(folder.Data.ID, "中文.txt", []byte(content))
	f.put(folder.Data.ID, "empty.txt", nil)
	id := f.run("compress", "bundle", inside, "succeeded", folder.Data.ID)
	w = f.call("alice", "GET", "files/"+id+"/archive", "", 200)
	if !strings.Contains(w.Body.String(), "相册/中文.txt") {
		t.Fatal(w.Body.String())
	}
	f.call("bob", "GET", "files/"+id+"/archive", "", 404)
	f.call("bob", "POST", "files/extract", `{"name":"secret","node_ids":["`+id+`"]}`, 404)
	root := f.run("extract", "解压", id, "succeeded")
	var child string
	if err := f.d.QueryRow(ctx, `SELECT n.id FROM nodes n JOIN nodes p ON n.parent_id=p.id WHERE p.parent_id=? AND n.display_name='中文.txt'`, root).Scan(&child); err != nil {
		t.Fatal(err)
	}
	if actual := f.call("alice", "GET", "files/"+child+"/download", "", 200).Body.String(); actual != content {
		t.Fatalf("content: %q", actual)
	}
	other := f.put("root", "more.zip", zipData(t, map[string]string{"other.txt": "abc"}))
	multi := f.run("extract", "多个压缩包", other, "succeeded", id)
	var children int
	if err := f.d.QueryRow(ctx, "SELECT COUNT(*) FROM nodes WHERE kind='folder' AND parent_id=?", multi).Scan(&children); err != nil || children != 2 {
		t.Fatalf("batch folders %d, %v", children, err)
	}
	bad := f.put("root", "escape.zip", zipData(t, map[string]string{"valid": "data", "../oops": "bad"}))
	f.call("alice", "GET", "files/"+bad+"/archive", "", 400)
	f.run("extract", "未完成", bad, "failed")
	quota := f.put("root", "quota.zip", zipData(t, map[string]string{"folder/one": "abc", "two": "def"}))
	if _, err := f.d.Exec(ctx, "UPDATE users SET quota_limit_bytes=quota_used_bytes+4 WHERE id='alice'"); err != nil {
		t.Fatal(err)
	}
	f.run("extract", "超额", quota, "failed")
	var count, reserved, delta int64
	if err := f.d.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM nodes WHERE display_name IN ('未完成','超额')),quota_reserved_bytes,quota_used_bytes-(SELECT SUM(size_bytes) FROM nodes WHERE owner_id='alice') FROM users WHERE id='alice'`).Scan(&count, &reserved, &delta); err != nil || count != 0 || reserved != 0 || delta != 0 {
		t.Fatalf("partial=%d reserved=%d delta=%d %v", count, reserved, delta, err)
	}
}

func TestFileAppsMedia(t *testing.T) {
	f := appSite(t)
	pic := func(w, h int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	id := f.put("root", "one.png", pic(640, 320))
	base := "files/" + id
	w := f.call("alice", "GET", base+"/thumbnail", "", 200)
	cfg, err := jpeg.DecodeConfig(w.Body)
	if err != nil || cfg.Width != 320 || cfg.Height != 160 {
		t.Fatal("thumbnail", cfg, err)
	}
	f.call("bob", "GET", base+"/thumbnail", "", 404)
	f.call("alice", "POST", base+"/image", string(pic(100, 200)), 200, "If-Match", "1")
	f.call("alice", "POST", base+"/image", string(pic(150, 250)), 412, "If-Match", "1")
	if !strings.Contains(f.call("alice", "GET", base+"/media", "", 200).Body.String(), `"height":200`) {
		t.Fatal("stale metadata")
	}
	wav := make([]byte, 8044)
	copy(wav, "RIFF")
	copy(wav[8:], "WAVEfmt ")
	copy(wav[36:], "data")
	for i, v := range map[int]uint32{4: 8036, 16: 16, 20: 65537, 24: 8000, 28: 8000, 32: 524289, 40: 8000} {
		binary.LittleEndian.PutUint32(wav[i:], v)
	}
	id = f.put("root", "audio.wav", wav)
	if !strings.Contains(f.call("alice", "GET", "files/"+id+"/media", "", 200).Body.String(), `"duration_seconds":1`) {
		t.Fatal("wrong duration")
	}
	// A camera recording can place its metadata after a large mdat box.
	box := func(kind string, data []byte) []byte {
		header := make([]byte, 8)
		binary.BigEndian.PutUint32(header, uint32(8+len(data)))
		copy(header[4:], kind)
		return append(header, data...)
	}
	mvhd, tkhd := make([]byte, 100), make([]byte, 84)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)
	binary.BigEndian.PutUint32(mvhd[16:], 3250)
	binary.BigEndian.PutUint16(tkhd[76:], 1920)
	binary.BigEndian.PutUint16(tkhd[80:], 1080)
	movie := append(box("ftyp", []byte("isom0000")), box("mdat", make([]byte, 300<<10))...)
	movie = append(movie, box("moov", append(box("mvhd", mvhd), box("trak", box("tkhd", tkhd))...))...)
	id = f.put("root", "clip.mp4", movie)
	var video struct {
		Data struct {
			Width, Height int
			Duration      float64 `json:"duration_seconds"`
		}
	}
	if err := json.Unmarshal(f.call("alice", "GET", "files/"+id+"/media", "", 200).Body.Bytes(), &video); err != nil || video.Data.Width != 1920 || video.Data.Height != 1080 || video.Data.Duration != 3.25 {
		t.Fatalf("movie metadata %+v: %v", video, err)
	}
	id = f.put("root", "book.epub", zipData(t, map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`,
		"OPS/book.opf":           `<package><metadata><title>书名</title></metadata><manifest><item id="a" href="a.xhtml"/></manifest><spine><itemref idref="a"/></spine></package>`,
		"OPS/a.xhtml":            `<html><body><p>章节内容</p><script>unsafe()</script></body></html>`,
	}))
	text := f.call("alice", "GET", "files/"+id+"/ebook", "", 200).Body.String()
	if !strings.Contains(text, "章节内容") || strings.Contains(text, "unsafe") {
		t.Fatal(text)
	}
}

func TestFileAppsArchiveLimits(t *testing.T) {
	f := appSite(t)
	ctx := t.Context()
	oversized := zipData(t, map[string]string{"unused": "x"})
	dir := bytes.Index(oversized, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(oversized[dir+24:], 513<<20)
	large := f.put("root", "expanded.zip", oversized)
	f.call("alice", "GET", "files/"+large+"/archive", "", 400)
	var raw bytes.Buffer
	z := zip.NewWriter(&raw)
	for _, entry := range []string{"first.txt", "second.txt"} {
		w, err := z.CreateHeader(&zip.FileHeader{Name: entry, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte("payload-" + entry)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Replace(raw.Bytes(), []byte("payload-second"), []byte("damaged-second"), 1)
	id := f.put("root", "corrupt.zip", damaged)
	f.run("extract", "corrupt", id, "failed")
	good := f.put("root", "valid.zip", raw.Bytes())
	if _, err := f.d.Exec(ctx, `INSERT INTO webdav_accounts(id,user_id,name,username,password_hash,root_path,read_only,created_at)
 VALUES('dav','alice','test','alice-apps','','/',0,?)`, domain.NowUTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Exec(ctx, `INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at)
 VALUES('alice','root','dav','test','infinity',?)`, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	f.run("extract", "locked", good, "failed")
	if _, err := f.d.Exec(ctx, "DELETE FROM dav_locks WHERE account_id='dav'"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Exec(ctx, `UPDATE storage_policies SET allowed_mime_types='["image/png"]'`); err != nil {
		t.Fatal(err)
	}
	f.run("extract", "denied", good, "failed")
	f.run("compress", "denied-zip", good, "failed")
	var count, objects, reserved int64
	if err := f.d.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM nodes),(SELECT COUNT(*) FROM objects),quota_reserved_bytes FROM users WHERE id='alice'`).Scan(&count, &objects, &reserved); err != nil || count != 3 || objects != 3 || reserved != 0 {
		t.Fatalf("nodes=%d objects=%d reserved=%d: %v", count, objects, reserved, err)
	}
}

func TestFileAppsWOPI(t *testing.T) {
	f := appSite(t)
	var folder struct{ Data domain.NodeDTO }
	if err := json.Unmarshal(f.call("alice", "POST", "folders", `{"name":"design"}`, 201).Body.Bytes(), &folder); err != nil {
		t.Fatal(err)
	}
	id := f.put(folder.Data.ID, "draft.docx", []byte("first"))
	doc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hosting/discovery" {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(`<wopi-discovery><net-zone><app><action name="edit" ext="docx" urlsrc="http://` + r.Host + `/editor?&lt;ui=UI_LLCC&amp;&gt;"/><action name="view" ext="docx" urlsrc="http://` + r.Host + `/view?"/></app></net-zone></wopi-discovery>`))
	}))
	defer doc.Close()
	t.Setenv("MEOWPAN_WOPI_URL", doc.URL)
	endpoint := "files/" + id + "/office"
	if !strings.Contains(f.call("alice", "GET", endpoint, "", 200).Body.String(), `"can_write":true`) {
		t.Fatal("missing edit capability")
	}
	start := func(uid, mode string) string {
		w := f.call(uid, "POST", endpoint, `{"mode":"`+mode+`"}`, 201)
		var res struct {
			Data struct {
				Token  string `json:"access_token"`
				Action string `json:"action_url"`
			}
		}
		if json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Data.Token == "" {
			t.Fatal("missing office session")
		}
		u, err := url.Parse(res.Data.Action)
		if err != nil || u.Query().Get("WOPISrc") != "http://host.test/api/v1/wopi/files/"+id {
			t.Fatal("bad WOPISrc")
		}
		return "?access_token=" + url.QueryEscape(res.Data.Token)
	}
	base := "wopi/files/" + id
	view := start("alice", "view")
	f.call("", "POST", base+view, "", 403, "X-WOPI-Override", "LOCK", "X-WOPI-Lock", "a")
	f.call("bob", "POST", endpoint, `{"mode":"edit"}`, 404)
	token := start("alice", "edit")
	f.call("", "GET", base, "", 401)
	f.call("", "GET", base+token, "", 200)
	f.call("", "POST", base+token, "", 200, "X-WOPI-Override", "LOCK", "X-WOPI-Lock", "a")
	if ae := files.CheckOfficeLock(t.Context(), f.d, "alice", id, false); ae == nil || ae.HTTPStatus != 423 {
		t.Fatal("missing Office lock")
	}
	if ae := files.CheckOfficeLock(t.Context(), f.d, "alice", "root", true); ae == nil || ae.HTTPStatus != 423 {
		t.Fatal("missing subtree lock")
	}
	f.call("alice", "PATCH", "files/"+id, `{"display_name":"conflict.docx"}`, 423)
	f.call("", "POST", base+token, "", 200, "X-WOPI-Override", "REFRESH_LOCK", "X-WOPI-Lock", "a")
	w := f.call("", "POST", base+token, "", 409, "X-WOPI-Override", "LOCK", "X-WOPI-Lock", "b")
	if w.Header().Get("X-WOPI-Lock") != "a" {
		t.Fatal("missing current lock")
	}
	f.call("", "POST", base+"/contents"+token, "second", 200, "X-WOPI-Override", "PUT", "X-WOPI-Lock", "a")
	if got := f.call("", "GET", base+"/contents"+view, "", 200).Body.String(); got != "second" {
		t.Fatal(got)
	}
	ctx := t.Context()
	if _, err := f.d.Exec(ctx, `INSERT INTO shares(id,owner_id,node_id,token_hash,created_at,updated_at) VALUES('collab','alice',?,'test',?,?)`, id, domain.NowUTC(), domain.NowUTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Exec(ctx, `INSERT INTO share_acl(share_id,node_id,subject_type,subject_id,allow_mask,deny_mask) VALUES('collab',?,'user','bob',22,0)`, id); err != nil {
		t.Fatal(err)
	}
	member := start("bob", "edit")
	f.call("", "POST", base+"/contents"+member, "third", 200, "X-WOPI-Override", "PUT", "X-WOPI-Lock", "a")
	if _, err := f.d.Exec(ctx, `UPDATE share_acl SET deny_mask=16 WHERE share_id='collab'`); err != nil {
		t.Fatal(err)
	}
	f.call("", "GET", base+"/contents"+member, "", 401)
	if _, err := f.d.Exec(ctx, "UPDATE shares SET node_id=? WHERE id='collab'", folder.Data.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Exec(ctx, `INSERT INTO share_acl(share_id,node_id,subject_type,subject_id,allow_mask,deny_mask) VALUES('collab',?,'group','grp-user',16,0)`, folder.Data.ID); err != nil {
		t.Fatal(err)
	}
	f.call("bob", "POST", endpoint, `{"mode":"edit"}`, 404)
	if _, err := f.d.Exec(ctx, "DELETE FROM share_acl WHERE node_id=?", id); err != nil {
		t.Fatal(err)
	}
	inherited := start("bob", "edit")
	f.call("", "GET", base+"/contents"+inherited, "", 200)
	if _, err := f.d.Exec(ctx, "UPDATE shares SET revoked_at=? WHERE id='collab'", domain.NowUTC()); err != nil {
		t.Fatal(err)
	}
	f.call("", "GET", base+"/contents"+inherited, "", 401)
	f.call("", "POST", base+token, "", 200, "X-WOPI-Override", "UNLOCK", "X-WOPI-Lock", "a")
	if ae := files.CheckOfficeLock(t.Context(), f.d, "alice", id, false); ae != nil {
		t.Fatal(ae)
	}
	f.call("", "POST", base+"/contents"+token, "lost", 409, "X-WOPI-Override", "PUT", "X-WOPI-Lock", "a")
}
