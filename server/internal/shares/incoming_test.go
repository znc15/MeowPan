package shares

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const incomingURL = "/api/v1/shares/incoming"

func getIncoming(h *sharesHarness, query string) incomingPage {
	h.t.Helper()
	return decodeData[incomingPage](h.t, expect(h.t, h.do("GET", incomingURL+"?"+query, "usr-b", ""), 200))
}

func TestIncomingPages(t *testing.T) {
	h, _, _ := collaborationHarness(t)
	execute(h, "UPDATE nodes SET display_name='RÉSUMÉ_%!.txt' WHERE id='report'")
	svc := NewService(h.db, h.cfg, &fakeAuth{}, nil)
	for i := 1; i <= 26; i++ {
		id := fmt.Sprintf("link-%02d", i)
		token, err := svc.encryptShareToken("test-" + id)
		if err != nil {
			t.Fatal(err)
		}
		execute(h, `INSERT INTO shares (id,owner_id,node_id,token_hash,token_enc,public_read,created_at,updated_at)
			VALUES (?,'usr-a','docs',?,?,0,'','')`, id, id, token)
		node := "docs"
		if i%2 == 1 {
			node = "report"
		}
		execute(h, `INSERT INTO share_acl (share_id,node_id,subject_type,subject_id,allow_mask,deny_mask,pinned)
			VALUES (?,?,'group','grp-user',?,0,?)`, id, node, browse, flag(i%5 == 0))
	}
	// Neither a denial higher in the tree nor an inactive link leaves a gap.
	execute(h, `INSERT INTO share_acl (share_id,node_id,subject_type,subject_id,allow_mask,deny_mask) VALUES
		('link-05','team','user','usr-b',0,?),
		('link-10','docs','user','usr-b',?,0)`, read|download, create)
	execute(h, "UPDATE shares SET expires_at='2001-01-01T00:00:00Z' WHERE id='link-01'")
	expect(t, h.do("DELETE", "/api/v1/shares/link-02", "usr-a", ""), 204)
	want := []int{10, 15, 20, 25, 3, 4, 6, 7, 8, 9, 11, 12, 13, 14, 16, 17, 18, 19, 21, 22, 23, 24, 26}
	check := func(items []incomingItem, ids []int) {
		t.Helper()
		if len(items) != len(ids) {
			t.Fatalf("items=%d want %d", len(items), len(ids))
		}
		for i, n := range ids {
			id := fmt.Sprintf("link-%02d", n)
			if v := items[i]; v.ShareID != id || v.Token != "test-"+id || v.Pinned != (n%5 == 0) || v.OwnerName != "Alice" {
				t.Fatalf("incorrect shortcut at %d, want %s", i, id)
			}
		}
	}
	check(decodeData[[]incomingItem](t, expect(t, h.do("GET", incomingURL, "usr-b", ""), 200)), want)
	check(decodeData[[]incomingItem](t, expect(t, h.do("GET", incomingURL+"?defaults=true", "usr-b", ""), 200)), want[:4])
	for i := 1; i <= 3; i++ {
		p := getIncoming(h, fmt.Sprintf("page=%d", i))
		if p.Page != i || p.Total != len(want) || p.TotalPages != 3 || p.Limit != 10 {
			t.Fatalf("page %d: %+v", i, p.ListPage)
		}
		check(p.Items, want[p.Offset():min(i*10, len(want))])
	}
	for _, tc := range []struct {
		query       string
		total, page int
	}{
		{"limit=2", 23, 1},
		{"page=100", 23, 3},
		{"q=ALiCe", 23, 1},
		{"kind=folder", 12, 1},
		{"q=résumé_%25!&kind=file", 11, 1},
		{"q=résuméX", 0, 1},
		{"q=%25", 11, 1},
		{"defaults=true&kind=file&q=résumé&page=9&limit=1", 2, 2},
		{"q=&defaults=true", 4, 1},
		{"kind=file&q=docs&page=9", 0, 1},
	} {
		p := getIncoming(h, tc.query)
		if p.Total != tc.total || p.Page != tc.page || p.Items == nil || len(p.Items) != min(p.Limit, p.Total-p.Offset()) {
			t.Errorf("%s: %+v items=%d", tc.query, p.ListPage, len(p.Items))
		}
	}
	for _, q := range []string{"kind=image", "page=0", "limit=-1"} {
		expect(t, h.do("GET", incomingURL+"?"+q, "usr-b", ""), 400)
	}
	// A ciphertext outside the returned page must never be opened.
	execute(h, "UPDATE shares SET token_enc='' WHERE id IN ('link-10','link-26')")
	check(getIncoming(h, "page=2").Items, want[10:20])
}

func TestIncomingLiveAccess(t *testing.T) {
	h, _, _ := collaborationHarness(t)
	sh := h.createShare("usr-a", `{"node_id":"docs","auto_password":true}`)
	rules := groupRule + `,
		{"node_id":"team","subject_type":"user","subject_id":"usr-b","deny":["update","delete","download"]},
		{"node_id":"report","subject_type":"user","subject_id":"usr-b","allow":["read","download","share"]},
		{"node_id":"report","subject_type":"group","subject_id":"grp-user","allow":["update"],"pinned":true}`
	expect(t, access(h, sh.ID, 1, false, 125, rules), 204)
	const query = "defaults=true&kind=file&q=report"
	p := getIncoming(h, query)
	if p.Total != 1 || len(p.Items) != 1 {
		t.Fatalf("expected one pinned child, got %d", p.Total)
	}
	v := p.Items[0]
	if v.NodeID != "report" || v.NodeKind != "file" || v.NodeName != "report.txt" || !v.Pinned ||
		v.Token != sh.Token || !v.HasPassword || v.Price != 125 || v.ExpiresAt == nil || *v.ExpiresAt != *sh.ExpiresAt ||
		!slices.Equal(v.Actions, []string{"read"}) {
		t.Fatalf("wrong protected shortcut, actions=%v", v.Actions)
	}
	url := "/api/v1/public/shares/" + v.Token
	expect(t, h.do("GET", url+"/preview?node_id=report", "usr-b", ""), 403)
	check := func(query string, count int) {
		t.Helper()
		p := getIncoming(h, query)
		if p.Total != count || len(p.Items) != count || p.Items == nil {
			t.Fatalf("%s: total=%d items=%d want %d", query, p.Total, len(p.Items), count)
		}
	}
	execute(h, "UPDATE nodes SET parent_id='root' WHERE id='team'")
	check(query, 0)
	execute(h, "UPDATE nodes SET parent_id='docs',deleted_at='2025-01-01T00:00:00Z' WHERE id='team'")
	check(query, 0)
	execute(h, "UPDATE nodes SET deleted_at=NULL WHERE id='team'")
	execute(h, "UPDATE users SET status='disabled' WHERE id='usr-a'")
	check("q=alice", 0)
	execute(h, "UPDATE users SET status='active' WHERE id='usr-a'")
	execute(h, "UPDATE users SET group_id='grp-admin' WHERE id='usr-b'")
	check(query, 0)
	check("kind=file", 1)
	execute(h, "UPDATE users SET group_id='grp-user' WHERE id='usr-b'")
	expiredPro(h, "usr-b")
	check(query, 1)
	expect(t, access(h, sh.ID, 2, false, 0, groupRule), 204)
	check("q=report", 0)
	check("q=alice", 1)
	execute(h, "UPDATE users SET name='Élodie' WHERE id='usr-a'")
	check("q=élodie", 1)
	expiredPro(h, "usr-a")
	execute(h, "UPDATE groups SET share_enabled=0 WHERE id='grp-user'")
	check("q=élodie", 0)
	execute(h, "UPDATE groups SET share_enabled=1 WHERE id='grp-user'")
	check("q=élodie", 1)
	expect(t, h.do("DELETE", "/api/v1/shares/"+sh.ID, "usr-a", ""), 204)
	check("q=élodie", 0)
}

func TestIncomingActionSwitches(t *testing.T) {
	h, sh, _ := collaborationHarness(t)
	execute(h, "UPDATE users SET group_id='grp-admin' WHERE id='usr-a'")
	execute(h, "UPDATE groups SET share_enabled=0 WHERE id='grp-user'")
	rules := `{"node_id":"report","subject_type":"user","subject_id":"usr-b","allow":["share","update"]}`
	expect(t, access(h, sh.ID, 1, true, 0, rules), 204)
	actions := func(want string) {
		t.Helper()
		p := getIncoming(h, "kind=file")
		if want == "" {
			if p.Total != 0 || len(p.Items) != 0 {
				t.Fatal("invisible shortcut counted")
			}
		} else if p.Total != 1 || len(p.Items) != 1 || strings.Join(p.Items[0].Actions, ",") != want {
			t.Fatalf("expected actions %s", want)
		}
	}
	actions("read,download,update")
	execute(h, "UPDATE nodes SET locked=1 WHERE id='report'")
	execute(h, "UPDATE shares SET allow_preview=0 WHERE id=?", sh.ID)
	actions("download")
	execute(h, "INSERT INTO system_settings(key,value_json,updated_at) VALUES('download_enabled','false','')")
	actions("")
	execute(h, "UPDATE nodes SET locked=0 WHERE id='report'")
	actions("update")
	execute(h, "INSERT INTO system_settings(key,value_json,updated_at) VALUES('public_share_enabled','false','')")
	actions("")
	if items := decodeData[[]incomingItem](t, expect(t, h.do("GET", incomingURL, "usr-b", ""), 200)); items == nil || len(items) != 0 {
		t.Fatal("sharing disabled: expected an empty array")
	}
}
