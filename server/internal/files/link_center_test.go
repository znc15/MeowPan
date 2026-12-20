package files

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func TestDirectLinkCenterAuthAndIsolation(t *testing.T) {
	h := newDirectHarness(t)
	fileA := h.createMarkdown("usr-a", "root", "alpha", "hello")
	fileB := h.createMarkdown("usr-b", "root", "beta", "world")
	linkA := h.makeLink(fileA.ID, "")
	rB := h.do("POST", "/api/v1/files/"+fileB.ID+"/direct-links", "usr-b", "")
	if rB.Status != 201 {
		t.Fatalf("create link for usr-b: %d %s", rB.Status, rB.Body)
	}
	linkB := decodeData[directResult](t, rB)

	if r := h.do("GET", "/api/v1/direct-links", "", ""); r.Status != 401 {
		t.Fatalf("unauthenticated: got %d, want 401", r.Status)
	}
	for _, scope := range []string{"read", "write"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/direct-links", nil)
		ctx := domain.ContextWithPrincipal(context.Background(), &domain.Principal{UserID: "usr-a", TokenScope: scope})
		httpwrap.Endpoint(200, h.service.listDirectLinks)(rec, req.WithContext(ctx))
		if rec.Code != 403 {
			t.Fatalf("token scope %q: got %d, want 403", scope, rec.Code)
		}
	}

	resp := h.do("GET", "/api/v1/direct-links", "usr-a", "")
	if resp.Status != 200 {
		t.Fatalf("list usr-a: %d %s", resp.Status, resp.Body)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", resp.Header.Get("Cache-Control"))
	}
	if strings.Contains(string(resp.Body), `"token"`) || strings.Contains(string(resp.Body), linkB.ID) {
		t.Fatalf("unexpected token or foreign link leaked: %s", resp.Body)
	}
	page := decodeData[directLinkPage](t, resp)
	if page.Total != 1 || page.AllTotal != 1 || len(page.Items) != 1 || page.Items[0].ID != linkA.ID {
		t.Fatalf("usr-a page: %+v", page)
	}
	if page.Items[0].URL != linkA.URL || !page.Items[0].NodeAvailable || page.Items[0].Status != "active" {
		t.Fatalf("usr-a item: %+v", page.Items[0])
	}
}

func TestDirectLinkCenterFiltersSearchAndPagination(t *testing.T) {
	h := newDirectHarness(t)
	ctx := t.Context()

	folderActive := h.createFolder("usr-a", "root", "站点素材")
	fileActive := h.createMarkdown("usr-a", folderActive.ID, "Report_100%", "ok")
	fileExpired := h.createMarkdown("usr-a", "root", "旧版方案", "expired")
	fileExhausted := h.createMarkdown("usr-a", "root", "限量安装包", "exhausted")
	fileBoth := h.createMarkdown("usr-a", "root", "过期且耗尽", "both")
	fileRevoked := h.createMarkdown("usr-a", "root", "已撤销文档", "revoked")
	fileTrashed := h.createMarkdown("usr-a", "root", "回收站文件", "trashed")

	linkFolder := h.makeLink(folderActive.ID, `{"max_downloads":10}`)
	linkFile := h.makeLink(fileActive.ID, "")
	linkExpired := h.makeLink(fileExpired.ID, "")
	linkExhausted := h.makeLink(fileExhausted.ID, `{"max_downloads":1}`)
	linkBoth := h.makeLink(fileBoth.ID, `{"max_downloads":1}`)
	linkRevoked := h.makeLink(fileRevoked.ID, "")
	linkTrashed := h.makeLink(fileTrashed.ID, "")

	// Deterministic timestamps so ordering is strictly predictable.
	ordered := []string{linkFolder.ID, linkFile.ID, linkExpired.ID, linkExhausted.ID, linkBoth.ID, linkRevoked.ID, linkTrashed.ID}
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i, id := range ordered {
		ts := base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		if _, err := h.db.Exec(ctx, "UPDATE direct_links SET created_at=? WHERE id=?", ts, id); err != nil {
			t.Fatal(err)
		}
	}

	// Exhaust linkExhausted through a real public download.
	if r := h.do("GET", linkExhausted.URL, "", ""); r.Status != 200 {
		t.Fatalf("exhaust download: %d", r.Status)
	}
	// Mark linkExpired as expired, and linkBoth as both expired and exhausted.
	if _, err := h.db.Exec(ctx, "UPDATE direct_links SET expires_at='2020-01-01T00:00:00Z' WHERE id=?", linkExpired.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, "UPDATE direct_links SET expires_at='2020-01-01T00:00:00Z', downloads=1 WHERE id=?", linkBoth.ID); err != nil {
		t.Fatal(err)
	}
	// Revoke linkRevoked using existing DELETE endpoint.
	if r := h.do("DELETE", "/api/v1/direct-links/"+linkRevoked.ID, "usr-a", ""); r.Status != 204 {
		t.Fatalf("revoke: %d %s", r.Status, r.Body)
	}
	// Trash fileTrashed to trigger automatic revocation.
	if r := h.do("DELETE", "/api/v1/files/"+fileTrashed.ID, "usr-a", ""); r.Status != 204 {
		t.Fatalf("trash: %d %s", r.Status, r.Body)
	}

	get := func(query string) directLinkPage {
		t.Helper()
		resp := h.do("GET", "/api/v1/direct-links"+query, "usr-a", "")
		if resp.Status != 200 {
			t.Fatalf("GET %s: %d %s", query, resp.Status, resp.Body)
		}
		var env struct {
			Data directLinkPage `json:"data"`
		}
		if err := json.Unmarshal(resp.Body, &env); err != nil {
			t.Fatalf("decode %s: %v", query, err)
		}
		return env.Data
	}

	all := get("?page=1&limit=10")
	if all.AllTotal != 7 || all.Total != 7 || all.TotalPages != 1 || !all.DownloadEnabled || !all.PublicShareEnabled || !all.SharingAllowed {
		t.Fatalf("summary: %+v", all)
	}
	wantCounts := directLinkCounts{Active: 2, Expired: 2, Exhausted: 1, Revoked: 2}
	if all.Counts != wantCounts {
		t.Fatalf("counts: got %+v, want %+v", all.Counts, wantCounts)
	}
	byID := map[string]directLinkItem{}
	for _, item := range all.Items {
		byID[item.ID] = item
	}
	if byID[linkFolder.ID].NodeKind != "folder" || !strings.HasSuffix(byID[linkFolder.ID].URL, "/") || byID[linkFolder.ID].MaxDownloads != 10 {
		t.Fatalf("folder item: %+v", byID[linkFolder.ID])
	}
	if byID[linkFile.ID].NodeKind != "file" || byID[linkFile.ID].URL != linkFile.URL || byID[linkFile.ID].ExpiresAt != nil {
		t.Fatalf("file item: %+v", byID[linkFile.ID])
	}
	if byID[linkExpired.ID].Status != "expired" || byID[linkExpired.ID].URL != "" {
		t.Fatalf("expired item: %+v", byID[linkExpired.ID])
	}
	if byID[linkBoth.ID].Status != "expired" || byID[linkBoth.ID].URL != "" {
		t.Fatalf("expired+exhausted item: %+v", byID[linkBoth.ID])
	}
	if byID[linkExhausted.ID].Status != "exhausted" || byID[linkExhausted.ID].Downloads != 1 || byID[linkExhausted.ID].MaxDownloads != 1 || byID[linkExhausted.ID].URL != "" {
		t.Fatalf("exhausted item: %+v", byID[linkExhausted.ID])
	}
	if byID[linkRevoked.ID].Status != "revoked" || byID[linkRevoked.ID].RevokedAt == nil || !byID[linkRevoked.ID].NodeAvailable || byID[linkRevoked.ID].URL != "" {
		t.Fatalf("revoked item: %+v", byID[linkRevoked.ID])
	}
	if byID[linkTrashed.ID].Status != "revoked" || byID[linkTrashed.ID].NodeAvailable || byID[linkTrashed.ID].URL != "" {
		t.Fatalf("trashed item: %+v", byID[linkTrashed.ID])
	}

	// Status filters keep global counts intact.
	if p := get("?status=active"); p.Total != 2 || len(p.Items) != 2 || p.Counts != wantCounts {
		t.Fatalf("status=active: %+v", p)
	}
	if p := get("?status=expired"); p.Total != 2 || len(p.Items) != 2 {
		t.Fatalf("status=expired: %+v", p)
	}
	if p := get("?status=exhausted"); p.Total != 1 || p.Items[0].ID != linkExhausted.ID {
		t.Fatalf("status=exhausted: %+v", p)
	}
	if p := get("?status=revoked"); p.Total != 2 || len(p.Items) != 2 {
		t.Fatalf("status=revoked: %+v", p)
	}

	// Kind filters.
	if p := get("?kind=folder"); p.Total != 1 || p.Items[0].ID != linkFolder.ID {
		t.Fatalf("kind=folder: %+v", p)
	}
	if p := get("?kind=file&status=active"); p.Total != 1 || p.Items[0].ID != linkFile.ID {
		t.Fatalf("kind=file&status=active: %+v", p)
	}

	// Case-insensitive literal search (escaping _ and %).
	if p := get("?q=" + url.QueryEscape("report_100%")); p.Total != 1 || p.Items[0].ID != linkFile.ID {
		t.Fatalf("literal search: %+v", p)
	}
	if p := get("?q=" + url.QueryEscape("report_100%x")); p.Total != 0 || len(p.Items) != 0 || p.Page != 1 || p.TotalPages != 0 {
		t.Fatalf("miss search: %+v", p)
	}
	if p := get("?q=" + url.QueryEscape("_%")); p.Total != 0 {
		t.Fatalf("wildcard search should be literal: %+v", p)
	}

	// Numbered pagination & clamping.
	p1 := get("?page=1&limit=3")
	p2 := get("?page=2&limit=3")
	p3 := get("?page=99&limit=3")
	if p1.Total != 7 || p1.TotalPages != 3 || len(p1.Items) != 3 || p1.Items[0].ID != linkTrashed.ID {
		t.Fatalf("page 1: %+v", p1)
	}
	if p2.Page != 2 || len(p2.Items) != 3 || p2.Items[0].ID == p1.Items[0].ID {
		t.Fatalf("page 2: %+v", p2)
	}
	if p3.Page != 3 || len(p3.Items) != 1 || p3.Items[0].ID != linkFolder.ID {
		t.Fatalf("clamped page: %+v", p3)
	}

	// Invalid parameters rejected with 400.
	for _, bad := range []string{"?status=unknown", "?kind=video", "?page=0", "?page=abc", "?limit=0", "?limit=-5", "?limit="} {
		if r := h.do("GET", "/api/v1/direct-links"+bad, "usr-a", ""); r.Status != 400 {
			t.Fatalf("invalid query %s: got %d, want 400 (%s)", bad, r.Status, r.Body)
		}
	}
}

func TestDirectLinkCenterMissingURLAndDisabledDownloadRevoke(t *testing.T) {
	h := newDirectHarness(t)
	ctx := t.Context()

	f1 := h.createMarkdown("usr-a", "root", "sealed", "one")
	f2 := h.createMarkdown("usr-a", "root", "download-off", "two")
	f3 := h.createMarkdown("usr-a", "root", "expired-revoke", "three")

	l1 := h.makeLink(f1.ID, "")
	l2 := h.makeLink(f2.ID, "")
	l3 := h.makeLink(f3.ID, "")

	// Simulate an active link whose key version is unavailable (key rotated or unsealable).
	if _, err := h.db.Exec(ctx, "UPDATE direct_links SET token=? WHERE id=?", "retired-ver:invalid", l1.ID); err != nil {
		t.Fatal(err)
	}
	// Mark l3 expired so we also verify expired links remain revocable.
	if _, err := h.db.Exec(ctx, "UPDATE direct_links SET expires_at='2020-01-01T00:00:00Z' WHERE id=?", l3.ID); err != nil {
		t.Fatal(err)
	}
	// Disable site downloads.
	if _, err := h.db.Exec(ctx, "INSERT INTO system_settings(key,value_json,updated_at) VALUES('download_enabled','false','')"); err != nil {
		t.Fatal(err)
	}

	resp := h.do("GET", "/api/v1/direct-links", "usr-a", "")
	if resp.Status != 200 {
		t.Fatalf("list with missing key & download disabled: %d %s", resp.Status, resp.Body)
	}
	page := decodeData[directLinkPage](t, resp)
	if page.DownloadEnabled || !page.PublicShareEnabled || !page.SharingAllowed {
		t.Fatalf("flags: %+v", page)
	}
	byID := map[string]directLinkItem{}
	for _, item := range page.Items {
		byID[item.ID] = item
	}
	if byID[l1.ID].Status != "active" || byID[l1.ID].URL != "" {
		t.Fatalf("missing key item should remain active with empty url: %+v", byID[l1.ID])
	}
	if byID[l2.ID].Status != "active" || byID[l2.ID].URL != l2.URL {
		t.Fatalf("openable item: %+v", byID[l2.ID])
	}
	if byID[l3.ID].Status != "expired" || byID[l3.ID].URL != "" {
		t.Fatalf("expired item: %+v", byID[l3.ID])
	}

	// Revoking all three (unsealable, normal active, expired) still succeeds while downloads are disabled.
	for _, id := range []string{l1.ID, l2.ID, l3.ID} {
		if r := h.do("DELETE", "/api/v1/direct-links/"+id, "usr-a", ""); r.Status != 204 {
			t.Fatalf("revoke %s while downloads disabled: %d %s", id, r.Status, r.Body)
		}
	}
	// Second revoke returns 409 conflict.
	if r := h.do("DELETE", "/api/v1/direct-links/"+l2.ID, "usr-a", ""); r.Status != 409 {
		t.Fatalf("duplicate revoke: got %d, want 409", r.Status)
	}

	after := decodeData[directLinkPage](t, h.do("GET", "/api/v1/direct-links?status=revoked", "usr-a", ""))
	if after.Total != 3 || after.Counts.Active != 0 || after.Counts.Expired != 0 || after.Counts.Revoked != 3 {
		t.Fatalf("after revoke: %+v", after)
	}

	// Empty user returns clean zeroed pagination and non-nil empty items slice.
	emptyResp := h.do("GET", "/api/v1/direct-links?page=2", "usr-b", "")
	if emptyResp.Status != 200 || !strings.Contains(string(emptyResp.Body), `"items":[]`) {
		t.Fatalf("empty list: %d %s", emptyResp.Status, emptyResp.Body)
	}
	empty := decodeData[directLinkPage](t, emptyResp)
	if empty.Page != 1 || empty.Limit != 10 || empty.Total != 0 || empty.TotalPages != 0 || empty.AllTotal != 0 {
		t.Fatalf("empty page: %+v", empty)
	}

	// Public share disabled and group sharing disabled still allow listing and revoking.
	if _, err := h.db.Exec(ctx, "DELETE FROM system_settings WHERE key='download_enabled'"); err != nil {
		t.Fatal(err)
	}
	l4 := h.makeLink(f2.ID, "")
	if _, err := h.db.Exec(ctx, "INSERT INTO system_settings(key,value_json,updated_at) VALUES('public_share_enabled','false','')"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, "UPDATE groups SET share_enabled=0 WHERE id='grp-user'"); err != nil {
		t.Fatal(err)
	}
	disabled := decodeData[directLinkPage](t, h.do("GET", "/api/v1/direct-links?status=active", "usr-a", ""))
	if !disabled.DownloadEnabled || disabled.PublicShareEnabled || disabled.SharingAllowed || disabled.Total != 1 || disabled.Items[0].ID != l4.ID {
		t.Fatalf("disabled sharing flags: %+v", disabled)
	}
	if r := h.do("DELETE", "/api/v1/direct-links/"+l4.ID, "usr-a", ""); r.Status != 204 {
		t.Fatalf("revoke while sharing disabled: %d %s", r.Status, r.Body)
	}
}
