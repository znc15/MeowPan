package files_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/storage"
	"github.com/meowpan/server/internal/trash"
)

type syncSite struct {
	t    *testing.T
	mux  *http.ServeMux
	auth *auth.Service
	db   *db.DB
}

func newSyncSite(t *testing.T) *syncSite {
	cfg := &config.Config{DataDir: t.TempDir(), MaxUploadBytes: 1 << 30, TrashRetentionDays: 30, CursorSecret: []byte("test-sync")}
	d, err := db.Open(filepath.Join(cfg.DataDir, "server.db"))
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
		if _, err = d.Exec(ctx, `INSERT INTO users(id,email,name,group_id,created_at,updated_at) VALUES(?,?,?,'grp-user',?,?)`, uid, uid+"@example.test", uid, now, now); err != nil {
			t.Fatal(err)
		}
	}
	a := auth.NewService(d, cfg)
	reg := storage.NewRegistry(d, cfg)
	mux := http.NewServeMux()
	a.RegisterRoutes(mux)
	files.NewService(d, cfg, a, reg, nil).RegisterRoutes(mux)
	trash.NewService(d, cfg, a, reg, nil).RegisterRoutes(mux)
	return &syncSite{t, mux, a, d}
}

func (s *syncSite) token(uid, scope string) string {
	req := httptest.NewRequest("POST", "/api/v1/auth/tokens", strings.NewReader(`{"name":"desktop","scope":"`+scope+`"}`))
	login := httptest.NewRecorder()
	_, csrf, err := s.auth.CreateSessionForUser(s.t.Context(), login, req, uid, false)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	for _, c := range login.Result().Cookies() {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	var res struct{ Data struct{ Token string } }
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Data.Token == "" {
		s.t.Fatalf("token status %d", w.Code)
	}
	return res.Data.Token
}

func (s *syncSite) call(token, method, path, body, version string, status int) []byte {
	s.t.Helper()
	r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	if version != "" {
		r.Header.Set("If-Match", version)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != status {
		s.t.Fatalf("%s %s got %d want %d: %s", method, strings.Split(path, "?")[0], w.Code, status, w.Body.String())
	}
	return w.Body.Bytes()
}

type syncResult struct {
	ID, Cursor string
	Content    string `json:"content_id"`
	Items      []struct {
		ID      string
		Removed bool
	}
	More bool `json:"has_more"`
}

func syncData(t *testing.T, b []byte) syncResult {
	var env struct{ Data syncResult }
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}

func TestSyncChangesAndConditionalWrites(t *testing.T) {
	s := newSyncSite(t)
	a, b, ro := s.token("alice", "write"), s.token("bob", "write"), s.token("alice", "read")
	read := func(cursor string) syncResult {
		return syncData(t, s.call(a, "GET", "sync/changes?cursor="+url.QueryEscape(cursor), "", "", 200))
	}
	folder := syncData(t, s.call(a, "POST", "folders", `{"name":"home"}`, "", 201))
	create := "sync/files?display_name=a.bin&parent_id=" + folder.ID
	s.call(ro, "POST", create, "raw", "", 403)
	file := syncData(t, s.call(a, "POST", create, "\x00abc", "", 201))
	s.call(a, "POST", create, "duplicate", "", 409)
	path := "sync/files/" + file.ID
	get := path + "?content_id=" + file.Content
	if !bytes.Equal(s.call(ro, "GET", get, "", "", 200), []byte("\x00abc")) {
		t.Fatal("incorrect binary content")
	}
	s.call(b, "GET", get, "", "", 404)
	page := read("")
	if len(page.Items) != 2 {
		t.Fatal("expected folder and file")
	}
	s.call(b, "GET", "sync/changes?cursor="+page.Cursor, "", "", 400)
	s.call(a, "PUT", path, "changed", "1", 200)
	s.call(a, "GET", get, "", "", 412)
	s.call(a, "PUT", path, "stale", "1", 412)
	del := "sync/files/" + folder.ID + "?cursor="
	s.call(a, "DELETE", del+page.Cursor, "", "1", 412)
	delta := read(page.Cursor)
	if len(delta.Items) != 1 || delta.Items[0].ID != file.ID {
		t.Fatal("wrong delta")
	}
	s.call(a, "DELETE", del+delta.Cursor, "", "1", 204)
	removed := read(delta.Cursor)
	if len(removed.Items) != 2 || !removed.Items[0].Removed || !removed.Items[1].Removed {
		t.Fatal("missing tombstones")
	}
	s.call(a, "POST", "trash/"+folder.ID+"/restore", "{}", "", 200)
	restored := read(removed.Cursor)
	if len(restored.Items) != 2 || restored.Items[0].Removed || restored.Items[1].Removed {
		t.Fatal("missing restore")
	}
	s.call(a, "PATCH", "files/"+file.ID, `{"locked":true}`, "2", 200)
	s.call(a, "PUT", path, "blocked", "3", 423)
	s.call(a, "DELETE", del+read(restored.Cursor).Cursor, "", "2", 423)
	if _, err := s.db.Exec(t.Context(), "UPDATE api_tokens SET revoked_at=? WHERE user_id=?", domain.NowUTC(), "alice"); err != nil {
		t.Fatal(err)
	}
	s.call(a, "GET", "sync/changes", "", "", 401)
}

func TestSyncCursorPages(t *testing.T) {
	s := newSyncSite(t)
	a := s.token("alice", "write")
	now := domain.NowUTC()
	err := s.db.WithTx(t.Context(), func(tx *db.Tx) error {
		for i := 0; i < 502; i++ {
			name := fmt.Sprint(i)
			if _, err := tx.Exec(t.Context(), `INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,policy_id,created_at,updated_at) VALUES(?,'alice','alice',?,?,'folder','pol-local',?,?)`, name, name, name, now, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	first := syncData(t, s.call(a, "GET", "sync/changes", "", "", 200))
	if !first.More || len(first.Items) != 500 {
		t.Fatal("expected full page")
	}
	s.call(a, "PATCH", "files/0", `{"display_name":"renamed"}`, "1", 200)
	last := syncData(t, s.call(a, "GET", "sync/changes?cursor="+first.Cursor, "", "", 200))
	if last.More || len(last.Items) != 3 || last.Items[2].ID != "0" {
		t.Fatal("cursor skipped concurrent rename")
	}
}

func TestSyncWindowsDesktop(t *testing.T) {
	binary := os.Getenv("MEOWPAN_DESKTOP_TEST")
	if binary == "" {
		t.Skip("run desktop/test.ps1 on Windows")
	}
	s := newSyncSite(t)
	var offline atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/test/offline":
			offline.Store(true)
		case "/test/online":
			offline.Store(false)
		default:
			if offline.Load() {
				panic(http.ErrAbortHandler)
			}
			s.mux.ServeHTTP(w, r)
		}
	}))
	defer ts.Close()
	cmd := exec.CommandContext(t.Context(), binary, ts.URL, t.TempDir())
	cmd.Stdin = io.MultiReader(strings.NewReader(s.token("alice", "write")+"\n"), strings.NewReader(s.token("bob", "write")+"\n"), strings.NewReader(s.token("alice", "read")+"\n"))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
