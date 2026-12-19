package files_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type category struct {
	ID, Name string
	Count    int
}

func readCategory(t *testing.T, body []byte) category {
	t.Helper()
	var result struct{ Data category }
	if err := json.Unmarshal(body, &result); err != nil || result.Data.ID == "" {
		t.Fatalf("category: %s, %v", body, err)
	}
	return result.Data
}

func (s *syncSite) categories(token string) []category {
	s.t.Helper()
	body := s.call(token, "GET", "categories", "", "", 200)
	var result struct{ Data []category }
	if err := json.Unmarshal(body, &result); err != nil || result.Data == nil {
		s.t.Fatalf("category list: %s, %v", body, err)
	}
	return result.Data
}

func (s *syncSite) changeCategory(token, id, action string, status int, ids ...string) {
	s.t.Helper()
	body, _ := json.Marshal(map[string]any{"action": action, "node_ids": ids})
	out := s.call(token, "PATCH", "categories/"+id+"/items", string(body), "", status)
	if status == 204 && len(out) != 0 {
		s.t.Fatalf("unexpected body: %s", out)
	}
}

type categoryPage struct {
	Data []domain.NodeDTO
	Page struct {
		Total       int
		Next        string              `json:"next_cursor"`
		CategoryIDs map[string][]string `json:"category_ids"`
	}
}

func (s *syncSite) browse(token, query string) categoryPage {
	s.t.Helper()
	body := s.call(token, "GET", "browse?"+query, "", "", 200)
	var result categoryPage
	if err := json.Unmarshal(body, &result); err != nil || result.Page.CategoryIDs == nil {
		s.t.Fatalf("browse: %s, %v", body, err)
	}
	return result
}

func TestCategoryNamesAndPrivacy(t *testing.T) {
	s := newSyncSite(t)
	a, b, ro := s.token("alice", "write"), s.token("bob", "write"), s.token("alice", "read")
	s.call("", "GET", "categories", "", "", 401)
	s.call(ro, "POST", "categories", `{"name":"work"}`, "", 403)
	if got := s.categories(ro); len(got) != 0 {
		t.Fatal(got)
	}
	// A session cookie alone does not authorize mutations.
	req := httptest.NewRequest("POST", "/api/v1/categories", strings.NewReader(`{"name":"work"}`))
	login := httptest.NewRecorder()
	if _, _, err := s.auth.CreateSessionForUser(t.Context(), login, req, "alice", false); err != nil {
		t.Fatal(err)
	}
	for _, c := range login.Result().Cookies() {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("missing CSRF: %d", w.Code)
	}

	for _, name := range []string{"   ", strings.Repeat("档", 33)} {
		s.call(a, "POST", "categories", fmt.Sprintf(`{"name":%q}`, name), "", 400)
	}
	work := readCategory(t, s.call(a, "POST", "categories", `{"name":"  Cafe\u0301  "}`, "", 201))
	if work.Name != "Café" || work.Count != 0 || !slices.Equal(s.categories(ro), []category{work}) {
		t.Fatal(work)
	}
	duplicate := s.call(a, "POST", "categories", `{"name":"CAFÉ"}`, "", 409)
	if !strings.Contains(string(duplicate), domain.CodeNameConflict) {
		t.Fatal(string(duplicate))
	}
	long := strings.Repeat("档", 32)
	other := readCategory(t, s.call(a, "POST", "categories", fmt.Sprintf(`{"name":%q}`, long), "", 201))
	s.call(a, "PATCH", "categories/"+other.ID, `{"name":" café "}`, "", 409)
	s.call(a, "PATCH", "categories/"+other.ID, `{"name":" "}`, "", 400)
	if !slices.Contains(s.categories(a), other) {
		t.Fatal("failed rename changed category")
	}
	path := "categories/" + work.ID
	renamed := readCategory(t, s.call(a, "PATCH", path, `{"name":" CAFÉ "}`, "", 200))
	if renamed.ID != work.ID || renamed.Name != "CAFÉ" {
		t.Fatal(renamed)
	}
	bob := readCategory(t, s.call(b, "POST", "categories", `{"name":"café"}`, "", 201))
	if !slices.Equal(s.categories(b), []category{bob}) {
		t.Fatal("category list crosses owners")
	}
	s.call(b, "PATCH", path, `{"name":"other"}`, "", 404)
	s.call(b, "DELETE", path, "", "", 404)
	s.call(b, "GET", "browse?scope=all&category_id="+work.ID, "", "", 404)
	if got := s.browse(ro, "scope=all&category_id="+work.ID); len(got.Data) != 0 || len(got.Page.CategoryIDs) != 0 {
		t.Fatal(got)
	}
}

func TestCategoryBatchAtomicity(t *testing.T) {
	s := newSyncSite(t)
	a, b := s.token("alice", "write"), s.token("bob", "write")
	c := readCategory(t, s.call(a, "POST", "categories", `{"name":"work"}`, "", 201))
	foreign := syncData(t, s.call(b, "POST", "folders", `{"name":"private"}`, "", 201)).ID
	ids := make([]string, 100)
	now := domain.NowUTC()
	if err := s.db.WithTx(t.Context(), func(tx *db.Tx) error {
		for i := range ids {
			ids[i] = fmt.Sprintf("folder-%d", i)
			if _, err := tx.Exec(t.Context(), `INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,policy_id,created_at,updated_at)
				VALUES(?,'alice','alice',?,?,'folder','pol-local',?,?)`, ids[i], ids[i], ids[i], now, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.changeCategory(b, c.ID, "add", 404, foreign)
	s.changeCategory(a, c.ID, "add", 400)
	s.changeCategory(a, c.ID, "add", 400, "")
	s.changeCategory(a, c.ID, "replace", 400, ids[0])
	s.changeCategory(a, c.ID, "add", 400, append(ids, ids[0])...)
	s.changeCategory(a, c.ID, "add", 404, ids[0], foreign)
	if got := s.categories(a); !slices.Equal(got, []category{c}) {
		t.Fatal("partial add", got)
	}
	s.changeCategory(a, c.ID, "add", 204, ids...)
	s.changeCategory(a, c.ID, "add", 204, ids[0], ids[0])
	s.changeCategory(a, c.ID, "remove", 404, ids[1], foreign)
	c.Count = 100
	if got := s.categories(a); !slices.Equal(got, []category{c}) {
		t.Fatal("partial removal or duplicate add", got)
	}
	s.changeCategory(a, c.ID, "remove", 204, ids...)
	s.changeCategory(a, c.ID, "remove", 204, ids...)
	c.Count = 0
	if got := s.categories(a); !slices.Equal(got, []category{c}) {
		t.Fatal(got)
	}
}

func TestCategoryBrowseAndTrash(t *testing.T) {
	s := newSyncSite(t)
	a := s.token("alice", "write")
	folder := syncData(t, s.call(a, "POST", "folders", `{"name":"home"}`, "", 201)).ID
	file := syncData(t, s.call(a, "POST", "sync/files?display_name=work.md&parent_id="+folder, "text", "", 201)).ID
	s.call(a, "POST", "folders", `{"name":"sibling","parent_id":"`+folder+`"}`, "", 201)
	s.call(a, "PATCH", "files/"+file, `{"tags":["blue"],"starred":true}`, "", 200)
	c := readCategory(t, s.call(a, "POST", "categories", `{"name":"alpha"}`, "", 201))
	d := readCategory(t, s.call(a, "POST", "categories", `{"name":"blue"}`, "", 201))
	s.changeCategory(a, c.ID, "add", 204, folder, file)
	if got := s.browse(a, "scope=all&category_id="+d.ID); len(got.Data) != 0 {
		t.Fatal("a matching tag must not assign the category", got)
	}
	s.changeCategory(a, d.ID, "add", 204, file)
	renamed := readCategory(t, s.call(a, "PATCH", "categories/"+c.ID, `{"name":"archive"}`, "", 200))
	if renamed.ID != c.ID || renamed.Count != 2 || renamed.Name != "archive" {
		t.Fatal(renamed)
	}
	query := "scope=all&category_id=" + c.ID
	first := s.browse(a, query+"&limit=1")
	if first.Page.Total != 2 || len(first.Data) != 1 || first.Data[0].ID != folder || first.Page.Next == "" ||
		len(first.Page.CategoryIDs) != 1 || !slices.Equal(first.Page.CategoryIDs[folder], []string{c.ID}) {
		t.Fatal(first)
	}
	next := "&limit=1&cursor=" + first.Page.Next
	second := s.browse(a, query+next)
	if len(second.Data) != 1 || second.Data[0].ID != file || len(second.Page.CategoryIDs) != 1 ||
		!slices.Equal(second.Page.CategoryIDs[file], []string{c.ID, d.ID}) {
		t.Fatal(second)
	}
	for _, q := range []string{"scope=all", "scope=all&category_id=" + d.ID} {
		out := s.call(a, "GET", "browse?"+q+next, "", "", 400)
		if !strings.Contains(string(out), domain.CodeCursorExpired) {
			t.Fatal(string(out))
		}
	}
	located := s.browse(a, query+"&limit=1&locate_id="+file)
	if len(located.Data) != 1 || located.Data[0].ID != file {
		t.Fatal(located)
	}
	filtered := s.browse(a, query+"&category=docs&tag=blue&starred=true&q=work")
	if filtered.Page.Total != 1 || len(filtered.Data) != 1 || filtered.Data[0].ID != file {
		t.Fatal(filtered)
	}
	plain := s.browse(a, "parent_id="+folder)
	if len(plain.Data) != 2 || len(plain.Page.CategoryIDs) != 1 || !slices.Equal(plain.Page.CategoryIDs[file], []string{c.ID, d.ID}) {
		t.Fatal(plain)
	}

	s.call(a, "DELETE", "files/"+folder, "", "", 204)
	s.changeCategory(a, c.ID, "remove", 404, file)
	s.changeCategory(a, d.ID, "add", 404, folder)
	if got := s.categories(a); len(got) != 2 || got[0].Count != 0 || got[1].Count != 0 {
		t.Fatal(got)
	}
	if got := s.browse(a, query); got.Page.Total != 0 || len(got.Data) != 0 || len(got.Page.CategoryIDs) != 0 {
		t.Fatal(got)
	}
	s.call(a, "POST", "trash/"+folder+"/restore", "{}", "", 200)
	if got := s.browse(a, query); got.Page.Total != 2 || !slices.Equal(got.Page.CategoryIDs[file], []string{c.ID, d.ID}) {
		t.Fatal(got)
	}
	s.call(a, "DELETE", "categories/"+c.ID, "", "", 204)
	s.call(a, "GET", "browse?"+query, "", "", 404)
	var count int
	if err := s.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM file_category_items WHERE category_id = ?", c.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("deleted category retained items", count, err)
	}
	if got := s.browse(a, "scope=all&tag=blue"); len(got.Data) != 1 || got.Data[0].ID != file ||
		!slices.Equal(got.Page.CategoryIDs[file], []string{d.ID}) {
		t.Fatal(got)
	}
	s.call(a, "DELETE", "files/"+folder, "", "", 204)
	s.call(a, "DELETE", "trash/"+folder, "", "", 204)
	if err := s.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM file_category_items").Scan(&count); err != nil || count != 0 {
		t.Fatal("remaining category items", count, err)
	}
	if got := s.categories(a); !slices.Equal(got, []category{d}) {
		t.Fatal(got)
	}
}
