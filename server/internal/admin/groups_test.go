package admin

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

// groupOptions decodes the options block of a group response.
func groupOptionsOf(t *testing.T, raw []byte) domain.GroupOptions {
	t.Helper()
	var v struct {
		Options domain.GroupOptions `json:"options"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode options: %v (%s)", err, raw)
	}
	return v.Options
}

func TestGroupOptionsCreateAndRead(t *testing.T) {
	e := newAdminEnv(t)
	body := `{"name":"豪华组","default_policy_id":"pol-local","options":{
		"allow_view_shares":false,
		"share_free_paid":true,
		"allow_anonymous_write_share":true,
		"max_share_count":12,
		"max_share_expiry_days":30,
		"allow_archive_compress":false,
		"allow_archive_extract":false,
		"allow_select_offline_node":true,
		"allowed_offline_node_ids":["legacy-aria2"," exec-1 ","legacy-aria2",""],
		"max_walk_files":500,
		"max_versions":10,
		"server_archive_download":false,
		"direct_link_enabled":true,
		"direct_link_batch_limit":25,
		"direct_link_redirect":false,
		"direct_link_reuse":false,
		"allow_dir_direct_link":true,
		"upload_speed_limit_kbps":2048,
		"max_concurrent_uploads":8,
		"allowed_extensions":[".JPG"," png ","jpg","","zip"],
		"blocked_extensions":["EXE",".Iso","iso"],
		"allow_advanced_delete":true,
		"custom_note":"仅限内部团队"
	}}`
	var g group
	if rec := e.do(http.MethodPost, "/api/v1/admin/groups", []byte(body), "usr-admin", domain.RoleAdmin); rec.Code != 201 {
		t.Fatalf("POST groups: %d %s", rec.Code, rec.Body.String())
	} else if err := json.Unmarshal(rec.Body.Bytes(), &struct{}{}); err == nil {
		decodeData(t, rec, &g)
	}
	opts := g.Options
	if opts.AllowViewShares == nil || *opts.AllowViewShares {
		t.Fatalf("allow_view_shares: %v", opts.AllowViewShares)
	}
	if !opts.ShareFreePaid || !opts.AllowAnonymousWriteShare || opts.AllowArchiveCompress == nil || *opts.AllowArchiveCompress {
		t.Fatalf("bool options: %+v", opts)
	}
	if opts.MaxShareCount != 12 || opts.MaxShareExpiryDays != 30 || opts.MaxWalkFiles != 500 || opts.MaxVersions != 10 {
		t.Fatalf("numeric options: %+v", opts)
	}
	if opts.DirectLinkBatchLimit != 25 || opts.UploadSpeedLimitKBPS != 2048 || opts.MaxConcurrentUploads != 8 {
		t.Fatalf("limit options: %+v", opts)
	}
	if !opts.AllowDirDirectLink || !opts.AllowAdvancedDelete || opts.DirectLinkRedirect == nil || *opts.DirectLinkRedirect {
		t.Fatalf("direct link options: %+v", opts)
	}
	// Extensions are lowercased, dot-trimmed, deduplicated and space-stripped.
	if strings.Join(opts.AllowedExtensions, ",") != "jpg,png,zip" {
		t.Fatalf("allowed extensions: %v", opts.AllowedExtensions)
	}
	if strings.Join(opts.BlockedExtensions, ",") != "exe,iso" {
		t.Fatalf("blocked extensions: %v", opts.BlockedExtensions)
	}
	// Node ids keep a single copy of each non-empty value.
	if strings.Join(opts.AllowedOfflineNodeIDs, ",") != "legacy-aria2,exec-1" {
		t.Fatalf("node ids: %v", opts.AllowedOfflineNodeIDs)
	}
	if opts.CustomNote != "仅限内部团队" {
		t.Fatalf("custom note: %q", opts.CustomNote)
	}

	// The list endpoint must project the same options.
	rec := e.do(http.MethodGet, "/api/v1/admin/groups", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 200 {
		t.Fatalf("list groups: %d %s", rec.Code, rec.Body.String())
	}
	var list []json.RawMessage
	decodeData(t, rec, &list)
	found := false
	for _, item := range list {
		var head struct{ ID string }
		if err := json.Unmarshal(item, &head); err != nil {
			t.Fatal(err)
		}
		if head.ID != g.ID {
			continue
		}
		found = true
		if got := groupOptionsOf(t, item); strings.Join(got.AllowedExtensions, ",") != "jpg,png,zip" || got.MaxConcurrentUploads != 8 {
			t.Fatalf("listed options: %+v", got)
		}
	}
	if !found {
		t.Fatalf("group %s missing from list", g.ID)
	}
}

func TestGroupOptionsBackwardCompatibility(t *testing.T) {
	e := newAdminEnv(t)
	// A legacy payload without options still creates a usable group.
	var g group
	e.call("POST", "groups", `{"name":"旧客户端组","default_policy_id":"pol-local"}`, 201, &g)
	if g.Options.AllowViewShares == nil || !*g.Options.AllowViewShares {
		t.Fatalf("default options missing: %+v", g.Options)
	}
	if g.Options.MaxWalkFiles != 100000 || g.Options.MaxConcurrentUploads != 3 || g.Options.DirectLinkBatchLimit != 10 {
		t.Fatalf("default numbers: %+v", g.Options)
	}
	if len(g.Options.AllowedExtensions)+len(g.Options.BlockedExtensions)+len(g.Options.AllowedOfflineNodeIDs) != 0 {
		t.Fatalf("default lists must be empty: %+v", g.Options)
	}

	// Rich options first, then a legacy PATCH must preserve them untouched.
	e.call("PATCH", "groups/"+g.ID, `{"options":{"max_share_count":9,"allowed_extensions":[".tar"],"custom_note":"保留我"}}`, 200, &g)
	if g.Options.MaxShareCount != 9 || g.Options.CustomNote != "保留我" {
		t.Fatalf("options patch: %+v", g.Options)
	}
	e.call("PATCH", "groups/"+g.ID, `{"name":"改名组","speed_limit_kbps":64}`, 200, &g)
	if g.Options.MaxShareCount != 9 || g.Options.CustomNote != "保留我" || strings.Join(g.Options.AllowedExtensions, ",") != "tar" {
		t.Fatalf("legacy patch dropped options: %+v", g.Options)
	}
	if g.Name != "改名组" || g.SpeedLimit != 64 {
		t.Fatalf("legacy patch fields: %+v", g)
	}

	// Rows written before options_json existed read back as defaults.
	if _, err := e.db.Exec(t.Context(), `UPDATE groups SET options_json='' WHERE id=?`, g.ID); err != nil {
		t.Fatal(err)
	}
	var reread group
	rec := e.do(http.MethodGet, "/api/v1/admin/groups", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 200 {
		t.Fatalf("list: %d", rec.Code)
	}
	var list []group
	decodeData(t, rec, &list)
	for _, item := range list {
		if item.ID == g.ID {
			reread = item
		}
	}
	if reread.ID == "" || reread.Options.MaxWalkFiles != 100000 || len(reread.Options.AllowedExtensions) != 0 {
		t.Fatalf("empty options_json: %+v", reread.Options)
	}
}

func TestGroupOptionsValidation(t *testing.T) {
	e := newAdminEnv(t)
	var g group
	e.call("POST", "groups", `{"name":"校验组","default_policy_id":"pol-local"}`, 201, &g)
	for _, body := range []string{
		`{"options":{"max_share_count":-1}}`,
		`{"options":{"max_share_expiry_days":-1}}`,
		`{"options":{"max_walk_files":99}}`,
		`{"options":{"max_walk_files":10000001}}`,
		`{"options":{"max_versions":1001}}`,
		`{"options":{"direct_link_batch_limit":1001}}`,
		`{"options":{"upload_speed_limit_kbps":-1}}`,
		`{"options":{"max_concurrent_uploads":0}}`,
		`{"options":{"max_concurrent_uploads":17}}`,
		`{"options":{"allowed_extensions":["a/b"]}}`,
		`{"options":{"blocked_extensions":["a b"]}}`,
		`{"options":{"custom_note":"` + strings.Repeat("注", 501) + `"}}`,
		`{"options":{"blocked_extensions":["jpg"],"allowed_extensions":["JPG"]}}`,
		`{"options":{"nope":true}}`,
		`{"options":"not-an-object"}`,
	} {
		rec := e.do(http.MethodPost, "/api/v1/admin/groups", []byte(`{"name":"坏组","default_policy_id":"pol-local",`+strings.TrimPrefix(body, "{")), "usr-admin", domain.RoleAdmin)
		if rec.Code != 400 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
		rec = e.do(http.MethodPatch, "/api/v1/admin/groups/"+g.ID, []byte(body), "usr-admin", domain.RoleAdmin)
		if rec.Code != 400 {
			t.Fatalf("patch %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}

	// Boundary values are accepted.
	rec := e.do(http.MethodPatch, "/api/v1/admin/groups/"+g.ID, []byte(`{"options":{"max_walk_files":100,"max_versions":1000,"direct_link_batch_limit":1000,"max_concurrent_uploads":16,"custom_note":"`+strings.Repeat("注", 500)+`"}}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != 200 {
		t.Fatalf("boundary options: %d %s", rec.Code, rec.Body.String())
	}
	var patched group
	decodeData(t, rec, &patched)
	if patched.Options.MaxWalkFiles != 100 || patched.Options.MaxVersions != 1000 || patched.Options.MaxConcurrentUploads != 16 {
		t.Fatalf("boundary values: %+v", patched.Options)
	}
}

func TestGroupOptionsExtensionLimit(t *testing.T) {
	e := newAdminEnv(t)
	items := make([]string, maxGroupExtensionItems+1)
	for i := range items {
		items[i] = "e" + strings.Repeat("x", i%5) + string(rune('a'+i%26))
	}
	// Distinct 201 entries must be rejected by count, not by duplicate folding.
	seen := map[string]bool{}
	list := make([]string, 0, len(items))
	for i := 0; len(list) <= maxGroupExtensionItems; i++ {
		ext := "x" + strings.Repeat("y", i%3) + string(rune('a'+i%26)) + strconv.Itoa(i)
		if seen[ext] {
			continue
		}
		seen[ext] = true
		list = append(list, ext)
	}
	body, err := json.Marshal(map[string]any{
		"name": "超限组", "default_policy_id": "pol-local",
		"options": map[string]any{"allowed_extensions": list},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := e.do(http.MethodPost, "/api/v1/admin/groups", body, "usr-admin", domain.RoleAdmin)
	if rec.Code != 400 {
		t.Fatalf("201 extensions: %d %s", rec.Code, rec.Body.String())
	}
}
