package shares

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

type directoryDetail struct {
	Page     *guestPage     `json:"children_page"`
	Children []guestNodeDTO `json:"children"`
}

func TestDirectoryVisibilityBeforePagination(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	h.insertFolder("hidden", "usr-a", "team", "Hidden")
	h.insertFolder("public", "usr-a", "team", "Public")
	for id, name := range map[string]string{"a": "a.txt", "b": "b.txt", "c": "c_%.txt", "d": "c12.txt"} {
		h.insertFile(id, "usr-a", "team", name, "text/plain", "contents")
	}
	rules := groupRule + `,{"node_id":"hidden","subject_type":"user","subject_id":"usr-b","deny":["list"]},
 {"node_id":"a","subject_type":"group","subject_id":"grp-user","deny":["list"]},
 {"node_id":"b","subject_type":"user","subject_id":"usr-b","deny":["share"]}`
	expect(t, access(h, sh.ID, 1, false, 0, rules), 204)
	checkPages := func(base, uid string, want int) {
		t.Helper()
		list := base + "/children?parent_id=team"
		legacy := decodeData[[]guestNodeDTO](t, expect(t, h.do("GET", list, uid, ""), 200))
		if len(legacy) != want || legacy[0].ID != "public" {
			t.Fatalf("legacy order or access mismatch: %v", legacy)
		}
		var all []guestNodeDTO
		for i := 1; i <= (want+1)/2; i++ {
			got := decodeData[guestPage](t, expect(t, h.do("GET", fmt.Sprintf("%s&page=%d&limit=2", list, i), uid, ""), 200))
			if got.Total != want || got.Page != i || got.TotalPages != (want+1)/2 || len(got.Items) != min(2, want-len(all)) {
				t.Fatalf("page %d: %+v", i, got.ListPage)
			}
			all = append(all, got.Items...)
		}
		if !reflect.DeepEqual(all, legacy) {
			t.Fatal("paged permissions, order or metadata differ")
		}
		detail := decodeData[directoryDetail](t, expect(t, h.do("GET", base+"?limit=2&node_id=team", uid, ""), 200))
		if detail.Children != nil || detail.Page == nil || detail.Page.Total != want || !reflect.DeepEqual(detail.Page.Items, legacy[:2]) {
			t.Fatal("wrong embedded page")
		}
		found := decodeData[guestPage](t, expect(t, h.do("GET", list+"&page=4&q=C_%25", uid, ""), 200))
		if found.Total != 1 || found.Page != 1 || found.Items[0].ID != "c" {
			t.Fatal("literal search")
		}
		empty := decodeData[guestPage](t, expect(t, h.do("GET", list+"&page=1&q=Hidden", uid, ""), 200))
		if empty.Items == nil || empty.Total != 0 || empty.TotalPages != 0 || len(empty.Items) != 0 {
			t.Fatal("hidden entry counted")
		}
	}
	checkPages(path, "usr-b", 5)
	expect(t, h.do("GET", path+"/children?parent_id=external&page=1", "usr-b", ""), 403)
	expect(t, h.do("GET", path+"?limit=0", "usr-b", ""), 400)
	resp := expect(t, h.do("POST", path+"/reshare?node_id=team&auth_version=2", "usr-b", "", map[string]string{"If-Match": "1"}), 201)
	sub := "/api/v1/public/shares/" + strings.TrimPrefix(decodeData[struct{ URL string }](t, resp).URL, "/s/")
	checkPages(sub, "", 4)
	rules = `{"node_id":"docs","subject_type":"group","subject_id":"grp-user","allow":["list","update"],"deny":["read"]},
 {"node_id":"b","subject_type":"user","subject_id":"usr-b","allow":["download"]}`
	expect(t, access(h, sh.ID, 2, false, 0, rules), 204)
	expect(t, h.do("GET", sub+"/children?page=2", "", ""), 404)
	execute(h, "UPDATE nodes SET locked=1 WHERE id IN ('a','b','public')")
	p := decodeData[guestPage](t, expect(t, h.do("GET", path+"/children?page=1&parent_id=team", "usr-b", ""), 200))
	if p.Total != 6 || p.Items[2].ID != "b" {
		t.Fatal("locked files must have an effective grant")
	}
}

func TestDirectoryUnlockAndTargets(t *testing.T) {
	h, sh, _ := collaborationHarness(t)
	h.insertFile("second", "usr-a", "team", "second.txt", "text/plain", "also")
	protected := h.createShare("usr-a", `{"node_id":"team","password":"Travel99"}`)
	base := "/api/v1/public/shares/" + protected.Token
	locked := expect(t, h.do("GET", base+"?page=1", "", ""), 200)
	if bytes.Contains(locked.Body, []byte("children")) {
		t.Fatal("locked metadata disclosed")
	}
	expect(t, h.do("GET", base+"/children?page=1", "", ""), 403)
	resp := expect(t, h.do("POST", base+"/unlock?limit=1", "", `{"code":"Travel99"}`), 200)
	got := decodeData[directoryDetail](t, resp)
	if got.Children != nil || got.Page == nil || got.Page.Total != 2 || len(got.Page.Items) != 1 || got.Page.Items[0].ID != "report" {
		t.Fatal("wrong unlock page")
	}
	headers := map[string]string{"Cookie": cookieFromResponse(t, resp, "meowpan_share_"+protected.ID)}
	page := decodeData[guestPage](t, expect(t, h.do("GET", base+"/children?limit=1&page=2", "", "", headers), 200))
	if page.Items[0].ID != "second" {
		t.Fatal("unlock cookie not applied to page 2")
	}

	targets := "/api/v1/shares/" + sh.ID + "/targets?parent_id="
	expect(t, h.do("GET", targets+"team&page=1", "usr-b", ""), 404)
	expect(t, h.do("GET", targets+"external&page=1", "usr-a", ""), 403)
	expect(t, h.do("GET", targets+"team&page=0", "usr-a", ""), 400)
	if len(decodeData[[]any](t, expect(t, h.do("GET", targets+"team", "usr-a", ""), 200))) != 2 {
		t.Fatal("legacy target list")
	}
	result := decodeData[struct {
		Items []map[string]any
		Total int
	}](t, expect(t, h.do("GET", targets+"team&q=Second", "usr-a", ""), 200))
	if result.Total != 1 || len(result.Items) != 1 || len(result.Items[0]) != 3 || result.Items[0]["id"] != "second" {
		t.Fatal("target projection")
	}
}

func TestProtectedDirectoryDeepLink(t *testing.T) {
	h, _, _ := collaborationHarness(t)
	sh := h.createShare("usr-a", `{"node_id":"docs","password":"Travel99"}`)
	base := "/api/v1/public/shares/" + sh.Token
	const query = "?page=1&node_id=team"
	for _, target := range []string{query, "?node_id=external"} {
		locked := decodeData[map[string]any](t, expect(t, h.do("GET", base+target, "", ""), 200))
		if locked["locked"] != true || locked["node_name"] != "Docs" || locked["node"] != nil || locked["children_page"] != nil {
			t.Fatal("locked link must only show the root title")
		}
	}
	const code = `{"code":"Travel99"}`
	detail := decodeData[directoryDetail](t, expect(t, h.do("POST", base+"/unlock"+query, "", code), 200))
	if detail.Page == nil || detail.Page.Total != 1 || detail.Page.Items[0].ID != "report" {
		t.Fatal("lost deep link after unlock")
	}
	expect(t, h.do("POST", base+"/unlock?node_id=external", "", code), 403)
	expect(t, access(h, sh.ID, 1, true, 125, ""), 204)
	paid := decodeData[map[string]any](t, expect(t, h.do("POST", base+"/unlock"+query, "", code), 200))
	if paid["payment_required"] != true || paid["node_name"] != "Docs" || paid["children_page"] != nil {
		t.Fatal("paid deep link bypassed purchase screen")
	}
	expect(t, h.do("POST", base+"/unlock?node_id=external", "", code), 403)
}

func TestGuestLargeDirectory(t *testing.T) {
	h, _, path := collaborationHarness(t)
	now := domain.NowUTC()
	execute(h, `WITH RECURSIVE ids(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM ids WHERE i<10000)
 INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,created_at,updated_at)
 SELECT printf('d-%05d',i),'usr-a','usr-a','docs',printf('File-%05d.md',i),printf('File-%05d.md',i),'file','doc','pol-local',?,? FROM ids`, now, now)
	first := expect(t, h.do("GET", path+"?page=1&limit=10", "", ""), 200)
	d := decodeData[directoryDetail](t, first)
	if d.Children != nil || d.Page == nil || d.Page.Total != 10001 || len(d.Page.Items) != 10 || d.Page.Items[0].ID != "team" || d.Page.Items[9].ID != "d-00009" {
		t.Fatal("first page")
	}
	last := decodeData[guestPage](t, expect(t, h.do("GET", path+"/children?page=1002&limit=10", "", ""), 200))
	if last.Page != 1001 || len(last.Items) != 1 || last.Items[0].ID != "d-10000" {
		t.Fatal("last page")
	}
	t.Logf("shared-directory 10001 entries, first 10: %d bytes", len(first.Body))
}
