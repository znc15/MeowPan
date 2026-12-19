package admin

import (
	"net/url"
	"testing"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
)

func (e *adminEnv) seedCollection() {
	e.t.Helper()
	e.seedFiles()
	now := domain.NowUTC()
	e.exec(`INSERT INTO shares(id,owner_id,node_id,collection_name,token_hash,created_at,updated_at)
 VALUES('bundle','owner','file','交付_Été','bundle-hash',?,?)`, now, now)
	e.exec(`INSERT INTO share_items(share_id,node_id,position) VALUES
 ('bundle','file',0),('bundle','other',2),('bundle','sub',1)`)
}

func TestAdminCollectionSearchAndReports(t *testing.T) {
	e := newAdminEnv(t)
	e.seedCollection()
	for _, term := range []string{"交付_été", "other", "3"} {
		var p page[share]
		e.call("GET", "shares?owner_id=owner&status=active&q="+url.QueryEscape(term), "", 200, &p)
		if p.Total != 1 || len(p.Items) != 1 {
			t.Fatalf("search %q returned %d shares", term, p.Total)
		}
		v := p.Items[0]
		if !v.IsCollection || v.ItemCount == nil || *v.ItemCount != 3 || v.NodeName != "交付_Été" ||
			v.NodeID != "bundle" || v.NodeKind != "folder" || v.NodePath != v.NodeName {
			t.Fatalf("collection projection: %+v", v)
		}
	}
	for id, want := range map[string]int{"file": 2, "sub": 1, "other": 1, "folder": 0} {
		var d fileDetail
		e.call("GET", "files/"+id, "", 200, &d)
		if d.Shares != want {
			t.Fatalf("file %s has %d shares, want %d", id, d.Shares, want)
		}
	}
	var edited share
	e.call("PATCH", "shares/bundle", `{"allow_preview":false,"allow_download":false,"expires_at":"2099-01-01T00:00:00Z"}`, 200, &edited)
	if !edited.IsCollection || edited.Preview || edited.Download || edited.ExpiresAt == nil {
		t.Fatalf("collection settings: %+v", edited)
	}
	var receipt struct{ ID string }
	decodeData(t, e.do("POST", "/api/v1/public/reports", []byte(`{"share_id":"bundle","target":"share","reason":"other","description":"举报合集"}`), "", ""), &receipt)
	for _, term := range []string{"交付", "other"} {
		var p page[abuseReport]
		e.call("GET", "reports?status=pending&q="+url.QueryEscape(term), "", 200, &p)
		if p.Total != 1 || len(p.Items) != 1 || !p.Items[0].IsCollection || p.Items[0].File != edited.NodeName || p.Items[0].ItemCount == nil || *p.Items[0].ItemCount != 3 {
			t.Fatalf("report search %q: %+v", term, p)
		}
	}
	e.call("PATCH", "reports/"+receipt.ID, `{"status":"revoked","resolution":"撤销合集"}`, 200, nil)
	var owner page[ownerReport]
	decodeData(t, e.do("GET", reportsPath, nil, "owner", "user"), &owner)
	if len(owner.Items) != 1 || owner.Items[0].File != edited.NodeName || owner.Items[0].Status != "revoked" {
		t.Fatalf("owner report: %+v", owner)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='share' AND revoked_at IS NULL")
	e.call("PATCH", "shares/bundle", `{"revoked":false}`, 200, &edited)
	if edited.Status != "active" {
		t.Fatal("nonempty collection was not restored")
	}
}

func TestCollectionTrashAndRestore(t *testing.T) {
	e := newAdminEnv(t)
	e.seedCollection()
	files.NewService(e.db, e.cfg, &fakeAuth{}, e.registry, nil).RegisterRoutes(e.mux)
	if rec := e.do("DELETE", "/api/v1/files/file", nil, "owner", "user"); rec.Code != 204 {
		t.Fatal("owner trash", rec.Code)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='bundle' AND node_id='sub' AND auth_version=2 AND revoked_at IS NULL")
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='share' AND revoked_at IS NOT NULL")
	e.call("POST", "trash/file/restore", "", 200, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM share_items WHERE node_id='file'")
	e.call("PATCH", "shares/share", `{"revoked":false}`, 200, nil)
	e.call("DELETE", "files/other", "", 204, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='bundle' AND node_id='sub' AND auth_version=3 AND revoked_at IS NULL")
	e.call("DELETE", "files/folder", "", 204, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='bundle' AND auth_version=4 AND revoked_at IS NOT NULL")
	e.call("POST", "trash/folder/restore", "", 200, nil)
	e.call("PATCH", "shares/bundle", `{"revoked":false}`, 409, nil)
	var v share
	e.call("GET", "shares/bundle", "", 200, &v)
	if !v.IsCollection || v.ItemCount == nil || *v.ItemCount != 0 || v.Status != "revoked" {
		t.Fatalf("empty collection: %+v", v)
	}
	var d fileDetail
	e.call("GET", "files/sub", "", 200, &d)
	if d.Shares != 0 {
		t.Fatal("empty collection counted against restored node")
	}
}

func TestCollectionPurgeAndPermanentDelete(t *testing.T) {
	e := newAdminEnv(t)
	e.seedCollection()
	e.call("DELETE", "files/folder", "", 204, nil)
	e.call("DELETE", "trash/folder", "", 204, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='bundle' AND node_id='other' AND auth_version=3 AND revoked_at IS NULL")
	e.checkInt(0, "SELECT COUNT(*) FROM shares WHERE id='share'")
	e.checkInt(1, "SELECT COUNT(*) FROM share_items WHERE share_id='bundle'")
	e.call("DELETE", "files/other?permanent=true", "", 204, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM shares")
	e.checkInt(0, "SELECT COUNT(*) FROM share_items")
}

func TestCollectionPermanentAnchorSwitchAndPriorRevocation(t *testing.T) {
	e := newAdminEnv(t)
	e.seedCollection()
	e.call("DELETE", "files/file?permanent=true", "", 204, nil)
	e.checkInt(0, "SELECT COUNT(*) FROM shares WHERE id='share'")
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='bundle' AND node_id='sub' AND auth_version=2 AND revoked_at IS NULL")
	e.exec("UPDATE shares SET revoked_at='2026-01-01T00:00:00Z' WHERE id='bundle'")
	e.call("DELETE", "files/other?permanent=true", "", 204, nil)
	e.call("DELETE", "files/sub", "", 204, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='bundle' AND auth_version=4 AND revoked_at='2026-01-01T00:00:00Z'")
	e.checkInt(0, "SELECT COUNT(*) FROM share_items")
}
