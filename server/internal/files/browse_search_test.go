package files

import (
	"net/url"
	"testing"
)

func TestBrowseSubtreeAndSearchBounds(t *testing.T) {
	h := newFilesHarness(t)
	parent := h.createFolder("usr-a", "root", "Photos")
	child := h.createFolder("usr-a", parent.ID, "2026")
	leaf := h.createFolder("usr-a", child.ID, "April")
	h.createFolder("usr-a", parent.ID, "Folder.tar.gz")
	for _, item := range []struct{ id, folder, name, updated string }{
		{"earlier", parent.ID, "other.tar.gz", "2026-04-01T15:59:59.999999999Z"},
		{"start", child.ID, "Archive.Tar.GZ", "2026-04-01T16:00:00Z"},
		{"sub", leaf.ID, "A.tar.gz", "2026-04-01T16:00:00.000001Z"},
		{"end", parent.ID, "b.tar.gz", "2026-04-02T16:00:00Z"},
		{"similar", parent.ID, "c.tar.gz.bak", "2026-04-02T00:00:00Z"},
		{"other", "root", "outside.tar.gz", "2026-04-02T00:00:00Z"},
		{"accent", parent.ID, "CAFÉ.x_y", "2026-04-02T00:00:00Z"},
		{"plain", parent.ID, "file.AxY", "2026-04-02T00:00:00Z"},
	} {
		_, err := h.db.Exec(t.Context(), `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,policy_id,created_at,updated_at)
			VALUES (?,'space-a','usr-a',?,?,?,'file','pol-local',?,?)`, item.id, item.folder, item.name, item.name, item.updated, item.updated)
		if err != nil {
			t.Fatal(err)
		}
	}
	tree := "scope=tree&parent_id=" + parent.ID
	rangeQ := "&extension=.TAR.gz&updated_from=2026-04-02T00:00:00%2B08:00&updated_before=2026-04-02T16:00:00.000Z"
	base := tree + rangeQ + "&sort_by=name&sort_dir=asc&limit=1"
	first := browseAsOwner(t, h, base)
	if *first.Page.Total != 2 || len(first.Data) != 1 || first.Data[0].ID != "sub" || first.Page.NextCursor == nil ||
		first.Page.Parents[leaf.ID].ParentID != child.ID || first.Page.Parents[parent.ID].Name != "Photos" {
		t.Fatal(first)
	}
	cursor := url.QueryEscape(*first.Page.NextCursor)
	next := browseAsOwner(t, h, base+"&cursor="+cursor)
	if next.Page.Offset != 1 || next.Data[0].ID != "start" || next.Page.HasMore {
		t.Fatal(next)
	}
	located := browseAsOwner(t, h, base+"&locate_id=start")
	if located.Page.Offset != 1 || located.Data[0].ID != "start" {
		t.Fatal(located)
	}
	for _, changed := range []string{tree + "&extension=gz", tree + "&updated_from=2026-04-01T16:00:00Z", tree + "&updated_before=2026-04-03T00:00:00Z", "scope=folder&parent_id=" + parent.ID + rangeQ} {
		if r := h.do("GET", "/api/v1/browse?"+changed+"&sort_by=name&sort_dir=asc&limit=1&cursor="+cursor, "usr-a", ""); r.Status != 400 {
			t.Fatal("changed query reused cursor", changed, r.Status)
		}
	}
	for query, total := range map[string]int64{
		"scope=folder&parent_id=" + parent.ID + rangeQ:                      0,
		"scope=tree&parent_id=root" + rangeQ:                                3,
		tree + "&q=caf%C3%A9":                                               1,
		tree + "&extension=x_y":                                             1,
		tree + "&extension=gz":                                              4,
		tree + "&extension=tar.gz&updated_from=2026-04-01T16:00:00.000001Z": 2,
		tree + "&extension=tar.gz&updated_before=2026-04-01T16:00:00Z":      1,
		tree + "&type=folder":                                               3,
	} {
		got := browseAsOwner(t, h, query)
		if *got.Page.Total != total || got.Page.Parents[parent.ID].Name != "Photos" {
			t.Errorf("%s: total=%d parents=%v", query, *got.Page.Total, got.Page.Parents)
		}
	}
	for _, bad := range []string{"extension=.", "extension=tar..gz", "extension=*.zip", "extension=a%2Fb", "updated_from=today", "updated_before=2026-01-01", "updated_before=2026-01-01T00:00:00Z&updated_from=2026-01-01T00:00:00Z"} {
		if r := h.do("GET", "/api/v1/browse?"+bad, "usr-a", ""); r.Status != 400 {
			t.Fatal(bad, r.Status)
		}
	}
	path := "/api/v1/browse?" + tree
	if h.do("GET", path, "usr-b", "").Status != 404 || h.do("GET", path+"&locate_id=sub", "usr-b", "").Status != 404 {
		t.Fatal("other account could browse folder")
	}
	if r := h.do("DELETE", "/api/v1/files/"+child.ID, "usr-a", ""); r.Status != 204 {
		t.Fatal(r.Status)
	}
	if got := browseAsOwner(t, h, base); *got.Page.Total != 0 {
		t.Fatal("trashed items present")
	}
	if h.do("GET", "/api/v1/browse?scope=tree&parent_id="+child.ID, "usr-a", "").Status != 404 {
		t.Fatal("trashed folder visible")
	}
}
