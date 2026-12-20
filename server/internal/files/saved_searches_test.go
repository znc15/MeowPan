package files_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

type savedSearch struct {
	ID, Name    string
	Filters     map[string]string
	Unavailable bool
}

func readSavedSearch(t *testing.T, body []byte) savedSearch {
	t.Helper()
	var res struct{ Data savedSearch }
	if err := json.Unmarshal(body, &res); err != nil || res.Data.ID == "" || res.Data.Filters == nil {
		t.Fatalf("saved search: %s, %v", body, err)
	}
	return res.Data
}

func (s *syncSite) savedSearches(token string) []savedSearch {
	s.t.Helper()
	body := s.call(token, "GET", "saved-searches", "", "", 200)
	var res struct{ Data []savedSearch }
	if err := json.Unmarshal(body, &res); err != nil || res.Data == nil {
		s.t.Fatalf("saved searches: %s, %v", body, err)
	}
	return res.Data
}

func TestSavedSearchNamesPrivacyAndAudit(t *testing.T) {
	s := newSyncSite(t)
	a, b, ro := s.token("alice", "write"), s.token("bob", "write"), s.token("alice", "read")
	const body = `{"name":"  Cafe\u0301  ","filters":{"scope":"all","q":" private phrase "}}`
	s.call("", "GET", "saved-searches", "", "", 401)
	s.call(ro, "POST", "saved-searches", body, "", 403)
	if got := s.savedSearches(ro); len(got) != 0 {
		t.Fatal(got)
	}

	req := httptest.NewRequest("POST", "/api/v1/saved-searches", strings.NewReader(body))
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

	first := readSavedSearch(t, s.call(a, "POST", "saved-searches", body, "", 201))
	if first.Name != "Café" || first.Unavailable || first.Filters["q"] != "private phrase" {
		t.Fatal(first)
	}
	path := "saved-searches/" + first.ID
	s.call(ro, "PATCH", path, `{"name":"x"}`, "", 403)
	s.call(ro, "DELETE", path, "", "", 403)
	s.call(b, "PATCH", path, `{"name":"x"}`, "", 404)
	s.call(b, "DELETE", path, "", "", 404)
	bob := readSavedSearch(t, s.call(b, "POST", "saved-searches", body, "", 201))
	if got := s.savedSearches(b); len(got) != 1 || got[0].ID != bob.ID || bob.ID == first.ID {
		t.Fatal("searches crossed owners", got)
	}
	const create = `{"name":%q,"filters":{"scope":"folder","parent_id":"root","starred":"true"}}`
	for _, name := range []string{"   ", strings.Repeat("档", 41)} {
		s.call(a, "POST", "saved-searches", fmt.Sprintf(create, name), "", 400)
		s.call(a, "PATCH", path, fmt.Sprintf(`{"name":%q}`, name), "", 400)
	}
	duplicate := s.call(a, "POST", "saved-searches", fmt.Sprintf(create, "CAFÉ"), "", 409)
	if !strings.Contains(string(duplicate), domain.CodeNameConflict) {
		t.Fatal(string(duplicate))
	}
	long := strings.Repeat("档", 40)
	second := readSavedSearch(t, s.call(a, "POST", "saved-searches", fmt.Sprintf(create, long), "", 201))
	s.call(a, "PATCH", path, fmt.Sprintf(`{"name":%q}`, long), "", 409)
	s.call(a, "PATCH", path, fmt.Sprintf(create, "replace"), "", 400)
	s.call(a, "PATCH", path, `{"name":"replace","filters":null}`, "", 400)
	if got := s.savedSearches(ro); len(got) != 2 || got[0].ID != second.ID || got[0].Name != long || got[0].Unavailable || got[1].Name != first.Name {
		t.Fatal(got)
	}
	renamed := readSavedSearch(t, s.call(a, "PATCH", path, `{"name":"  Archive " }`, "", 200))
	if renamed.ID != first.ID || renamed.Name != "Archive" || !maps.Equal(renamed.Filters, first.Filters) {
		t.Fatal(renamed)
	}
	if got := s.savedSearches(ro); len(got) != 2 || got[0].ID != first.ID || got[1].ID != second.ID {
		t.Fatal("rename order", got)
	}
	if out := s.call(a, "DELETE", path, "", "", 204); len(out) != 0 {
		t.Fatalf("unexpected body: %s", out)
	}
	s.call(a, "DELETE", path, "", "", 404)
	if got := s.savedSearches(a); len(got) != 1 || got[0].ID != second.ID {
		t.Fatal(got)
	}
	var events, empty int
	err := s.db.QueryRow(t.Context(), `SELECT COUNT(*), SUM(CASE WHEN details_json = '{}' THEN 1 ELSE 0 END)
		FROM audit_logs WHERE target_type = 'saved_search' AND target_id = ?`, first.ID).Scan(&events, &empty)
	if err != nil || events != 3 || empty != events {
		t.Fatalf("audit events %d, empty details %d: %v", events, empty, err)
	}
}

func TestSavedSearchInvalidFilters(t *testing.T) {
	s := newSyncSite(t)
	a := s.token("alice", "write")
	for _, filters := range []string{
		`null`, `[]`, `{}`, `{"q":"x"}`, `{"scope":"trash","q":"x"}`,
		`{"scope":"folder","q":"x"}`, `{"scope":"tree","q":"x"}`,
		`{"scope":"tree","parent_id":"root"}`, `{"scope":"all","limit":"50","sort_by":"name"}`,
		`{"scope":"all","q":" "}`, `{"scope":"all","q":"x","category_id":null}`,
		`{"scope":"all","q":"x","owner_id":"bob"}`, `{"scope":"all","media_kind":"audio"}`,
		`{"scope":"all","starred":true}`, `{"scope":"all","starred":"false"}`,
		`{"scope":"all","tag":"work","starred":"true"}`,
		`{"scope":"all","tag":"work","category":"docs"}`,
		`{"scope":"all","starred":"true","category":"images"}`,
		`{"scope":"all","category":"all"}`, `{"scope":"all","type":"doc"}`,
		`{"scope":"all","size_bucket":"all"}`, `{"scope":"all","tag":"a\u0000b"}`,
		`{"scope":"all","extension":"tar..gz"}`, `{"scope":"all","extension":"a/b"}`,
		`{"scope":"all","extension":"` + strings.Repeat("a", 33) + `"}`,
		`{"scope":"all","updated_from":"2026-01-01"}`,
		`{"scope":"all","updated_from":"2026-01-02T00:00:00Z","updated_before":"2026-01-02T00:00:00Z"}`,
	} {
		s.call(a, "POST", "saved-searches", `{"name":"bad","filters":`+filters+`}`, "", 400)
	}
	if got := s.savedSearches(a); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestSavedSearchCategoryWithQuickFilters(t *testing.T) {
	s := newSyncSite(t)
	a := s.token("alice", "write")
	c := readCategory(t, s.call(a, "POST", "categories", `{"name":"work"}`, "", 201))
	for key, value := range map[string]string{"tag": "work", "starred": "true", "category": "media"} {
		body := fmt.Sprintf(`{"name":%q,"filters":{"scope":"all","category_id":%q,%q:%q}}`, key, c.ID, key, value)
		got := readSavedSearch(t, s.call(a, "POST", "saved-searches", body, "", 201))
		if got.Unavailable || got.Filters["category_id"] != c.ID || got.Filters[key] != value {
			t.Fatal(got)
		}
	}
}

func TestSavedSearchReplayAndAvailability(t *testing.T) {
	s := newSyncSite(t)
	a, b := s.token("alice", "write"), s.token("bob", "write")
	folder := syncData(t, s.call(a, "POST", "folders", `{"name":"home"}`, "", 201)).ID
	file := syncData(t, s.call(a, "POST", "sync/files?display_name=work.tar.gz&parent_id="+folder, "text", "", 201)).ID
	s.call(a, "PATCH", "files/"+file, `{"tags":["R&D"]}`, "", 200)
	c := readCategory(t, s.call(a, "POST", "categories", `{"name":"active"}`, "", 201))
	s.changeCategory(a, c.ID, "add", 204, file)

	const parent = `{"name":"folder","filters":{"scope":"folder","parent_id":%q,"q":"x"}}`
	const category = `{"name":"cat","filters":{"scope":"all","category_id":%q}}`
	s.call(b, "POST", "saved-searches", fmt.Sprintf(parent, folder), "", 404)
	s.call(b, "POST", "saved-searches", fmt.Sprintf(category, c.ID), "", 404)
	s.call(a, "POST", "saved-searches", fmt.Sprintf(parent, file), "", 404)
	body := fmt.Sprintf(`{"name":"work","filters":{
		"scope":"tree","parent_id":%q,"category_id":%q,"q":"work","type":"archive",
		"tag":"R&D","policy_id":"pol-local","size_bucket":"small","extension":".TAR.GZ",
		"updated_from":"2025-12-01T00:00:00+08:00","updated_before":"2099-01-01T00:00:00Z",
		"with_tags":"true","limit":"50","sort_by":"name","sort_dir":"asc","page":"2","locate_id":"id","cursor":"token"
	}}`, folder, c.ID)
	item := readSavedSearch(t, s.call(a, "POST", "saved-searches", body, "", 201))
	want := map[string]string{
		"scope": "tree", "parent_id": folder, "category_id": c.ID, "q": "work", "type": "archive",
		"tag": "R&D", "policy_id": "pol-local", "size_bucket": "small", "extension": "tar.gz",
		"updated_from": "2025-11-30T16:00:00Z", "updated_before": "2099-01-01T00:00:00Z",
	}
	if item.Unavailable || !maps.Equal(item.Filters, want) {
		t.Fatal(item)
	}
	check := func(unavailable bool) {
		t.Helper()
		got := s.savedSearches(a)
		if len(got) != 1 || got[0].ID != item.ID || got[0].Unavailable != unavailable || !maps.Equal(got[0].Filters, want) {
			t.Fatal(got)
		}
		if !unavailable {
			q := url.Values{}
			for key, value := range got[0].Filters {
				q.Set(key, value)
			}
			if page := s.browse(a, q.Encode()); len(page.Data) != 1 || page.Data[0].ID != file {
				t.Fatal("replay", page)
			}
		}
	}
	check(false)
	s.call(a, "DELETE", "files/"+folder, "", "", 204)
	s.call(a, "POST", "saved-searches", fmt.Sprintf(parent, folder), "", 404)
	check(true)
	renamed := readSavedSearch(t, s.call(a, "PATCH", "saved-searches/"+item.ID, `{"name":"later"}`, "", 200))
	if !renamed.Unavailable {
		t.Fatal(renamed)
	}
	s.call(a, "POST", "trash/"+folder+"/restore", "{}", "", 200)
	check(false)
	s.call(a, "DELETE", "categories/"+c.ID, "", "", 204)
	s.call(a, "POST", "saved-searches", fmt.Sprintf(category, c.ID), "", 404)
	s.call(a, "POST", "categories", `{"name":"active"}`, "", 201)
	check(true)
	s.call(a, "DELETE", "saved-searches/"+item.ID, "", "", 204)
}

func TestSavedSearchLimit(t *testing.T) {
	s := newSyncSite(t)
	a, b := s.token("alice", "write"), s.token("bob", "write")
	const body = `{"name":"search-%d","filters":{"scope":"all","category":"docs"}}`
	for i := range 29 {
		s.call(a, "POST", "saved-searches", fmt.Sprintf(body, i), "", 201)
	}
	results := make(chan int, 2)
	for i := range 2 {
		go func() {
			req := httptest.NewRequest("POST", "/api/v1/saved-searches", strings.NewReader(fmt.Sprintf(body, 29+i)))
			req.Header.Set("Authorization", "Bearer "+a)
			w := httptest.NewRecorder()
			s.mux.ServeHTTP(w, req)
			results <- w.Code
		}()
	}
	if x, y := <-results, <-results; !(x == 201 && y == 409 || x == 409 && y == 201) {
		t.Fatal("last slot", x, y)
	}
	got := s.savedSearches(a)
	if len(got) != 30 {
		t.Fatal(len(got))
	}
	s.call(b, "POST", "saved-searches", fmt.Sprintf(body, 0), "", 201)
	path := "saved-searches/" + got[0].ID
	s.call(a, "PATCH", path, `{"name":"changed"}`, "", 200)
	s.call(a, "DELETE", path, "", "", 204)
	s.call(a, "POST", "saved-searches", fmt.Sprintf(body, 31), "", 201)
}
