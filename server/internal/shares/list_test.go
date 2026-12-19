package shares

import (
	"fmt"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

func TestSharePagesAndMetrics(t *testing.T) {
	h := newSharesHarness(t)
	h.insertFolder("doc", "usr-a", "root", "Archive_%!2026 CAFÉ")
	h.insertFolder("other", "usr-a", "root", "Archived2026")
	h.insertFolder("outside", "usr-b", "root", "Archive_%!2026")
	for i := 1; i <= 24; i++ {
		id := fmt.Sprintf("link-%02d", i)
		user, node := "usr-a", "doc"
		if i > 12 {
			node = "other"
		}
		if i == 24 {
			user, node = "usr-b", "outside"
		}
		execute(h, `INSERT INTO shares (id, owner_id, node_id, token_hash, has_password, views, downloads, created_at, updated_at)
			VALUES (?,?,?,?,?,2,1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`, id, user, node, id, i%2)
	}
	execute(h, "UPDATE shares SET expires_at='2001-01-01T00:00:00Z' WHERE id IN ('link-01','link-02')")
	execute(h, "UPDATE shares SET revoked_at='2002-01-01T00:00:00Z' WHERE id='link-02'")
	execute(h, "UPDATE shares SET expires_at='2099-02-01T00:00:00Z' WHERE id='link-03'")
	path := "/api/v1/shares"
	get := func(q string) sharePage {
		t.Helper()
		p := decodeData[sharePage](t, expect(t, h.do("GET", path+"?"+q, "usr-a", ""), 200))
		if p.AllTotal != 23 || p.TotalViews != 46 || p.TotalDownloads != 23 || p.ActiveCount != 21 || p.NextExpiry == nil || *p.NextExpiry != "2099-02-01T00:00:00Z" {
			t.Fatalf("incorrect unfiltered stats %s total=%d active=%d views=%d downloads=%d", q, p.AllTotal, p.ActiveCount, p.TotalViews, p.TotalDownloads)
		}
		return p
	}
	full := decodeData[[]domain.ShareDTO](t, expect(t, h.do("GET", path, "usr-a", ""), 200))
	if len(full) != 23 {
		t.Fatalf("legacy response %d", len(full))
	}
	for i := 1; i <= 3; i++ {
		page := get(fmt.Sprintf("page=%d", i))
		if page.Page != i || page.Total != 23 || page.Limit != 10 || page.TotalPages != 3 || len(page.Items) != min(10, 23-10*(i-1)) {
			t.Fatalf("page %d", i)
		}
		for j, dto := range page.Items {
			if dto.ID != full[(i-1)*10+j].ID {
				t.Fatalf("out of order %s", dto.ID)
			}
		}
	}
	for _, tc := range []struct {
		query       string
		total, page int
		first       string
	}{
		{"page=4", 23, 3, "link-03"},
		{"q=ARCHIVE_%25!", 12, 1, "link-12"},
		{"q=café", 12, 1, "link-12"},
		{"q=ARCHIVE_%25!&filter=private&status=active&limit=3&page=3", 5, 2, "link-05"},
		{"filter=public", 11, 1, "link-22"},
		{"status=expired", 1, 1, "link-01"},
		{"status=revoked", 1, 1, "link-02"},
		{"status=expired&filter=public", 0, 1, ""},
		{"page=300&q=absent", 0, 1, ""},
	} {
		p := get(tc.query)
		if p.Total != tc.total || p.Page != tc.page || p.Items == nil || len(p.Items) != min(p.Limit, p.Total-p.Offset()) || (len(p.Items) > 0 && p.Items[0].ID != tc.first) {
			t.Errorf("%s total=%d page=%d length=%d", tc.query, p.Total, p.Page, len(p.Items))
		}
	}
	for _, q := range []string{"page=0", "limit=-1", "filter=bad", "status=bad"} {
		expect(t, h.do("GET", path+"?"+q, "usr-a", ""), 400)
	}
}

func TestRevokedDelegationDoesNotMatchOriginalName(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	expect(t, access(h, sh.ID, 1, false, 0, groupRule), 204)
	expect(t, h.do("POST", path+"/reshare?node_id=team&auth_version=2", "usr-b", "", map[string]string{"If-Match": "1"}), 201)
	expect(t, access(h, sh.ID, 2, false, 0, groupRule), 204)
	p := decodeData[sharePage](t, expect(t, h.do("GET", "/api/v1/shares?status=revoked", "usr-b", ""), 200))
	if p.AllTotal != 1 || len(p.Items) != 1 || p.Items[0].NodeName != "原授权已失效" || p.Items[0].URL != "" || p.Items[0].Token != "" {
		t.Fatal("revoked link not redacted")
	}
	p = decodeData[sharePage](t, expect(t, h.do("GET", "/api/v1/shares?q=Team", "usr-b", ""), 200))
	if p.AllTotal != 1 || p.Total != 0 || len(p.Items) != 0 {
		t.Fatal("matched original name after revocation")
	}
}
