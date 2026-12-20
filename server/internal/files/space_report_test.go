package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/domain"
)

type spyStorageRegistry struct {
	domain.StorageRegistry
	calls atomic.Int64
}

func (r *spyStorageRegistry) DriverForPolicy(ctx context.Context, policyID string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	r.calls.Add(1)
	return r.StorageRegistry.DriverForPolicy(ctx, policyID)
}

type spyReadDriver struct {
	domain.StorageDriver
	reads atomic.Int64
}

func (d *spyReadDriver) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	d.reads.Add(1)
	return d.StorageDriver.OpenRange(ctx, storageKey, offset, length)
}

func spaceUploadFile(t *testing.T, h *filesHarness, user, parent, name, mimeType string, content []byte) domain.NodeDTO {
	t.Helper()
	createBody, _ := json.Marshal(map[string]any{
		"parent_id":        parent,
		"display_name":     name,
		"total_size_bytes": strconv.Itoa(len(content)),
		"mime_type":        mimeType,
	})
	upResp := versionStatus(t, h.do(http.MethodPost, "/api/v1/uploads", user, string(createBody)), http.StatusCreated)
	created := decodeData[struct {
		UploadID string `json:"upload_id"`
	}](t, upResp)

	partReq := httptest.NewRequest(http.MethodPut, "/api/v1/uploads/"+created.UploadID+"/parts/1", bytes.NewReader(content))
	partReq.Header.Set("X-Test-User", user)
	partReq.Header.Set("X-Test-CSRF", "ok")
	partReq.Header.Set("Content-Type", "application/octet-stream")
	partRec := httptest.NewRecorder()
	h.handler.ServeHTTP(partRec, partReq)
	if partRec.Code != http.StatusOK {
		t.Fatalf("put part status=%d body=%s", partRec.Code, partRec.Body.String())
	}

	compResp := versionStatus(t, h.do(http.MethodPost, "/api/v1/uploads/"+created.UploadID+"/complete", user, `{}`), http.StatusCreated)
	return decodeData[domain.NodeDTO](t, compResp)
}

func getSpaceReport(t *testing.T, h *filesHarness, userID, query string) (spaceReportResponse, []byte) {
	t.Helper()
	path := "/api/v1/auth/me/space-report"
	if query != "" {
		path += "?" + query
	}
	resp := h.do(http.MethodGet, path, userID, "")
	if resp.Status != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", path, resp.Status, resp.Body)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("GET %s Cache-Control=%q want no-store", path, cc)
	}
	return decodeData[spaceReportResponse](t, resp), resp.Body
}

func TestSpaceReportAuthAndIsolation(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()
	realAuth := auth.NewService(h.db, h.cfg)
	h.service.authSvc = realAuth
	mux := http.NewServeMux()
	h.service.RegisterRoutes(mux)

	doReal := func(uri string, cookies []*http.Cookie, authHeader string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, uri, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := doReal("/api/v1/auth/me/space-report", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d body=%s", rec.Code, rec.Body.String())
	}

	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	if _, _, err := realAuth.CreateSessionForUser(ctx, loginRec, loginReq, "usr-a", false); err != nil {
		t.Fatal(err)
	}
	cookiesA := loginRec.Result().Cookies()
	if len(cookiesA) == 0 {
		t.Fatal("expected session cookie")
	}

	for _, tc := range []struct {
		id, raw, scope string
	}{
		{"tok-read", "mp_space_report_read_token_0001", "read"},
		{"tok-write", "mp_space_report_write_token_001", "write"},
	} {
		sum := sha256.Sum256([]byte(tc.raw))
		if _, err := h.db.Exec(ctx, `
			INSERT INTO api_tokens(id, user_id, name, token_prefix, token_hash, scope, created_at)
			VALUES(?, 'usr-a', ?, ?, ?, ?, '2026-01-01T00:00:00Z')
		`, tc.id, tc.id, tc.raw[:11], hex.EncodeToString(sum[:]), tc.scope); err != nil {
			t.Fatal(err)
		}
		if rec := doReal("/api/v1/auth/me/space-report", nil, "Bearer "+tc.raw); rec.Code != http.StatusForbidden {
			t.Fatalf("bearer %s status=%d body=%s", tc.scope, rec.Code, rec.Body.String())
		}
	}

	bFile := h.createMarkdown("usr-b", "root", "b-secret", "shared-payload-123456")
	_ = h.createMarkdown("usr-b", "root", "b-copy", "shared-payload-123456")
	if resp := h.do(http.MethodPut, "/api/v1/files/"+bFile.ID+"/content", "usr-b", `{"content":"shared-payload-updated"}`); resp.Status != http.StatusOK {
		t.Fatalf("update bFile: %d %s", resp.Status, resp.Body)
	}
	bTrash := h.createMarkdown("usr-b", "root", "b-trash", "deleted-bytes")
	if resp := h.do(http.MethodDelete, "/api/v1/files/"+bTrash.ID, "usr-b", ""); resp.Status != http.StatusNoContent {
		t.Fatalf("trash bTrash: %d %s", resp.Status, resp.Body)
	}
	versionExec(t, h, "UPDATE users SET quota_reserved_bytes=999 WHERE id='usr-b'")

	rec := doReal("/api/v1/auth/me/space-report", cookiesA, "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("session request status=%d cc=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	var env struct {
		Data spaceReportResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	got := env.Data
	if got.Summary.ActiveBytes != "0" || got.Summary.TrashBytes != "0" || got.Summary.HistoryBytes != "0" ||
		got.Summary.ReservedBytes != "0" || got.Summary.QuotaUsedBytes != "0" ||
		got.Summary.DuplicateBytes != "0" || got.Summary.DuplicateGroups != 0 ||
		got.Total != 0 || got.Page != 1 || got.Pages != 1 ||
		got.Items == nil || len(got.Items) != 0 || got.Summary.Types == nil || len(got.Summary.Types) != 0 {
		t.Fatalf("unexpected empty report: %+v", got)
	}
	if strings.Contains(rec.Body.String(), `"types":null`) || strings.Contains(rec.Body.String(), `"items":null`) {
		t.Fatalf("arrays must not encode as null: %s", rec.Body.String())
	}

	aFile := h.createMarkdown("usr-a", "root", "a-only", "shared-payload-123456")
	rec = doReal("/api/v1/auth/me/space-report?view=large", cookiesA, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Summary.DuplicateGroups != 0 || env.Data.Summary.DuplicateBytes != "0" ||
		len(env.Data.Items) != 1 || env.Data.Items[0].ID != aFile.ID ||
		env.Data.Items[0].DuplicateCount != 0 || env.Data.Items[0].DuplicateKey != "" {
		t.Fatalf("cross-user duplicate leak: %+v", env.Data)
	}

	for _, bad := range []string{
		"/api/v1/auth/me/space-report?view=trash",
		"/api/v1/auth/me/space-report?view=LARGE",
		"/api/v1/auth/me/space-report?page=0",
		"/api/v1/auth/me/space-report?page=-2",
		"/api/v1/auth/me/space-report?page=abc",
		"/api/v1/auth/me/space-report?limit=0",
		"/api/v1/auth/me/space-report?limit=-1",
		"/api/v1/auth/me/space-report?limit=xyz",
	} {
		if r := doReal(bad, cookiesA, ""); r.Code != http.StatusBadRequest {
			t.Fatalf("%s expected 400 got %d body=%s", bad, r.Code, r.Body.String())
		}
	}
	if r := doReal("/api/v1/auth/me/space-report?limit=250", cookiesA, ""); r.Code != http.StatusOK {
		t.Fatalf("limit=250 status=%d body=%s", r.Code, r.Body.String())
	}
}

func TestSpaceReportSummaryHistoryTrashAndReserved(t *testing.T) {
	h := versionHarness(t)
	ctx := context.Background()

	docsDir := h.createFolder("usr-a", "root", "项目文档")
	mediaDir := h.createFolder("usr-a", "root", "媒体库")

	doc := h.createMarkdown("usr-a", docsDir.ID, "spec", "v1-old")
	baseDoc := "/api/v1/files/" + doc.ID
	versionStatus(t, h.do(http.MethodPut, baseDoc+"/content", "usr-a", `{"content":"v2-bigger-body"}`, map[string]string{"If-Match": "1"}), 200)
	versionStatus(t, h.do(http.MethodPut, baseDoc+"/content", "usr-a", `{"content":"v3-now"}`, map[string]string{"If-Match": "2"}), 200)
	versionStatus(t, h.do(http.MethodPatch, baseDoc, "usr-a", `{"starred":true}`), 200)

	imgBody := bytes.Repeat([]byte("I"), 50)
	imgNode := spaceUploadFile(t, h, "usr-a", mediaDir.ID, "banner.png", "image/png", imgBody)

	zeroHist := h.createMarkdown("usr-a", "root", "empty-first", "")
	versionStatus(t, h.do(http.MethodPut, "/api/v1/files/"+zeroHist.ID+"/content", "usr-a", `{"content":"four"}`), 200)

	trashed := h.createMarkdown("usr-a", docsDir.ID, "old-draft", "twelve-bytes")
	versionStatus(t, h.do(http.MethodPut, "/api/v1/files/"+trashed.ID+"/content", "usr-a", `{"content":"8-byte!!"}`), 200)
	versionStatus(t, h.do(http.MethodDelete, "/api/v1/files/"+trashed.ID, "usr-a", ""), 204)

	trashedImg := spaceUploadFile(t, h, "usr-a", "root", "deleted.png", "image/png", bytes.Repeat([]byte("D"), 30))
	versionStatus(t, h.do(http.MethodDelete, "/api/v1/files/"+trashedImg.ID, "usr-a", ""), 204)

	createUp := h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"parent_id":"root","display_name":"inflight.bin","total_size_bytes":"77","mime_type":"application/octet-stream"}`)
	versionStatus(t, createUp, http.StatusCreated)

	verUsage := decodeData[map[string]any](t, versionStatus(t, h.do(http.MethodGet, "/api/v1/auth/me/version-usage", "usr-a", ""), 200))
	if verUsage["history_bytes"] != "32" || verUsage["trash_history_bytes"] != "12" {
		t.Fatalf("unexpected versionUsage: %v", verUsage)
	}

	var wantLimit int64
	if err := h.db.QueryRow(ctx, "SELECT quota_limit_bytes FROM users WHERE id='usr-a'").Scan(&wantLimit); err != nil {
		t.Fatal(err)
	}

	large, rawLarge := getSpaceReport(t, h, "usr-a", "view=large&page=1&limit=10")
	sum := large.Summary
	if sum.ActiveBytes != "60" || sum.TrashBytes != "38" || sum.HistoryBytes != "32" ||
		sum.ReservedBytes != "77" || sum.QuotaUsedBytes != "130" ||
		sum.QuotaLimitBytes != strconv.FormatInt(wantLimit, 10) ||
		sum.DuplicateBytes != "0" || sum.DuplicateGroups != 0 {
		t.Fatalf("summary mismatch: %+v", sum)
	}
	if sum.HistoryBytes != verUsage["history_bytes"] {
		t.Fatalf("history_bytes=%s != versionUsage=%v", sum.HistoryBytes, verUsage["history_bytes"])
	}

	if len(sum.Types) != 2 ||
		sum.Types[0].FileType != "image" || sum.Types[0].Count != 1 || sum.Types[0].Bytes != "50" ||
		sum.Types[1].FileType != "doc" || sum.Types[1].Count != 2 || sum.Types[1].Bytes != "10" {
		t.Fatalf("unexpected types: %+v", sum.Types)
	}

	if large.Total != 3 || large.Page != 1 || large.Pages != 1 || len(large.Items) != 3 {
		t.Fatalf("large paging: total=%d page=%d pages=%d len=%d", large.Total, large.Page, large.Pages, len(large.Items))
	}
	if large.Items[0].ID != imgNode.ID || large.Items[0].SizeBytes != "50" || large.Items[0].ParentName != "媒体库" || large.Items[0].HistoryBytes != "0" ||
		large.Items[1].ID != doc.ID || large.Items[1].SizeBytes != "6" || large.Items[1].ParentName != "项目文档" || large.Items[1].HistoryBytes != "20" || large.Items[1].Version != 4 ||
		large.Items[2].ID != zeroHist.ID || large.Items[2].SizeBytes != "4" || large.Items[2].ParentID != "root" || large.Items[2].ParentName != "/" || large.Items[2].HistoryBytes != "0" {
		t.Fatalf("large items mismatch: %+v", large.Items)
	}

	versions, _ := getSpaceReport(t, h, "usr-a", "view=versions&page=1&limit=10")
	if versions.Summary.HistoryBytes != "32" || versions.Total != 2 || versions.Page != 1 || versions.Pages != 1 || len(versions.Items) != 2 {
		t.Fatalf("versions mismatch: %+v", versions)
	}
	if versions.Items[0].ID != doc.ID || versions.Items[0].HistoryBytes != "20" || versions.Items[0].Version != 4 || versions.Items[0].ParentName != "项目文档" ||
		versions.Items[1].ID != zeroHist.ID || versions.Items[1].HistoryBytes != "0" || versions.Items[1].ParentName != "/" {
		t.Fatalf("versions items mismatch: %+v", versions.Items)
	}

	var wire map[string]any
	if err := json.Unmarshal(rawLarge, &wire); err != nil {
		t.Fatal(err)
	}
	dataObj := wire["data"].(map[string]any)
	sumObj := dataObj["summary"].(map[string]any)
	for _, k := range []string{"active_bytes", "trash_bytes", "history_bytes", "reserved_bytes", "quota_used_bytes", "quota_limit_bytes", "duplicate_bytes"} {
		if _, ok := sumObj[k].(string); !ok {
			t.Fatalf("summary.%s must be string, got %T", k, sumObj[k])
		}
	}
	for _, k := range []string{"total", "page", "pages"} {
		if _, ok := dataObj[k].(float64); !ok {
			t.Fatalf("data.%s must be number, got %T", k, dataObj[k])
		}
	}
	if _, ok := sumObj["duplicate_groups"].(float64); !ok {
		t.Fatalf("summary.duplicate_groups must be number, got %T", sumObj["duplicate_groups"])
	}
	firstType := sumObj["types"].([]any)[0].(map[string]any)
	if _, ok := firstType["bytes"].(string); !ok {
		t.Fatalf("types[].bytes must be string, got %T", firstType["bytes"])
	}
	if _, ok := firstType["count"].(float64); !ok {
		t.Fatalf("types[].count must be number, got %T", firstType["count"])
	}
	firstItem := dataObj["items"].([]any)[0].(map[string]any)
	for _, k := range []string{"size_bytes", "history_bytes"} {
		if _, ok := firstItem[k].(string); !ok {
			t.Fatalf("items[].%s must be string, got %T", k, firstItem[k])
		}
	}
	for _, k := range []string{"version", "duplicate_count"} {
		if _, ok := firstItem[k].(float64); !ok {
			t.Fatalf("items[].%s must be number, got %T", k, firstItem[k])
		}
	}
	if _, hasKey := firstItem["duplicate_key"]; hasKey {
		t.Fatalf("non-duplicate item must omit duplicate_key, got %v", firstItem["duplicate_key"])
	}
}

func TestSpaceReportDuplicatesClusteringSearchAndNoObjectReads(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()

	dirA := h.createFolder("usr-a", "root", "AlphaDir")
	dirB := h.createFolder("usr-a", "root", "BetaDir")

	insertNode := func(id, owner, parent, name, fileType string, size int64, sha, updatedAt string, deletedAt any) {
		t.Helper()
		_, err := h.db.Exec(ctx, `
			INSERT INTO nodes(
				id, space_id, owner_id, parent_id, display_name, normalized_name,
				kind, file_type, version, policy_id, size_bytes, sha256, etag,
				mime_type, deleted_at, created_at, updated_at
			) VALUES(?, ?, ?, ?, ?, ?, 'file', ?, 1, 'pol-local', ?, ?, ?, 'application/octet-stream', ?, ?, ?)
		`, id, owner, owner, parent, name, name, fileType, size, sha, "etag-"+id, deletedAt, updatedAt, updatedAt)
		if err != nil {
			t.Fatal(err)
		}
	}

	shaG1 := strings.Repeat("1", 64)
	shaG2 := strings.Repeat("2", 64)
	shaG3 := strings.Repeat("3", 64)
	shaSameName1 := strings.Repeat("4", 64)
	shaSameName2 := strings.Repeat("5", 64)

	insertNode("node-g1-b", "usr-a", "root", "alpha_100%_copy.bin", "doc", 200, shaG1, "2026-01-05T00:00:00Z", nil)
	insertNode("node-g1-a", "usr-a", dirA.ID, "CAFÉ_original.bin", "doc", 200, strings.ToUpper(shaG1), "2026-01-01T00:00:00Z", nil)
	insertNode("node-g1-c", "usr-a", dirB.ID, "gamma_copy.bin", "doc", 200, shaG1, "2026-01-03T00:00:00Z", nil)

	insertNode("node-g1-trash", "usr-a", "root", "trashed_copy.bin", "doc", 200, shaG1, "2026-01-06T00:00:00Z", "2026-01-06T00:00:00Z")
	insertNode("node-g1-other", "usr-b", "root", "other_user.bin", "doc", 200, shaG1, "2026-01-06T00:00:00Z", nil)
	insertNode("node-g1-diffsize", "usr-a", "root", "diffsize.bin", "doc", 201, shaG1, "2026-01-06T00:00:00Z", nil)

	insertNode("node-g2-b", "usr-a", "root", "g2_second.bin", "archive", 300, shaG2, "2026-01-04T00:00:00Z", nil)
	insertNode("node-g2-a", "usr-a", dirA.ID, "g2_first.bin", "archive", 300, shaG2, "2026-01-02T00:00:00Z", nil)

	insertNode("node-g3-b", "usr-a", "root", "g3_second.bin", "archive", 300, shaG3, "2026-01-09T00:00:00Z", nil)
	insertNode("node-g3-a", "usr-a", dirB.ID, "g3_first.bin", "archive", 300, shaG3, "2026-01-02T00:00:00Z", nil)

	insertNode("node-sn-1", "usr-a", dirA.ID, "report.txt", "doc", 150, shaSameName1, "2026-01-08T00:00:00Z", nil)
	insertNode("node-sn-2", "usr-a", dirB.ID, "report.txt", "doc", 150, shaSameName2, "2026-01-08T00:00:00Z", nil)

	insertNode("node-nosha-1", "usr-a", "root", "multipart_1.bin", "video", 500, "", "2026-01-07T00:00:00Z", nil)
	insertNode("node-nosha-2", "usr-a", "root", "multipart_2.bin", "video", 500, "   ", "2026-01-07T00:00:00Z", nil)

	spy := &spyReadDriver{StorageDriver: h.reg.driver}
	h.reg.driver = spy
	spyReg := &spyStorageRegistry{StorageRegistry: h.service.storageReg}
	h.service.storageReg = spyReg

	dups, rawDups := getSpaceReport(t, h, "usr-a", "view=duplicates&page=1&limit=10")
	if spy.reads.Load() != 0 || spyReg.calls.Load() != 0 {
		t.Fatalf("space-report must never access storage, got reads=%d regCalls=%d", spy.reads.Load(), spyReg.calls.Load())
	}

	rawLower := strings.ToLower(string(rawDups))
	for _, digest := range []string{shaG1, shaG2, shaG3, shaSameName1, shaSameName2, `"sha256"`} {
		if strings.Contains(rawLower, digest) {
			t.Fatalf("response must not expose digest %q: %s", digest, rawDups)
		}
	}

	if dups.Summary.DuplicateGroups != 3 || dups.Summary.DuplicateBytes != "1000" {
		t.Fatalf("duplicate summary mismatch: %+v", dups.Summary)
	}
	if dups.Total != 7 || dups.Page != 1 || dups.Pages != 1 || len(dups.Items) != 7 {
		t.Fatalf("duplicates page mismatch: total=%d page=%d pages=%d len=%d", dups.Total, dups.Page, dups.Pages, len(dups.Items))
	}

	wantOrder := []struct {
		id, key, parent string
		count           int
	}{
		{"node-g1-a", "node-g1-a", "AlphaDir", 3},
		{"node-g1-b", "node-g1-a", "/", 3},
		{"node-g1-c", "node-g1-a", "BetaDir", 3},
		{"node-g2-a", "node-g2-a", "AlphaDir", 2},
		{"node-g2-b", "node-g2-a", "/", 2},
		{"node-g3-a", "node-g3-a", "BetaDir", 2},
		{"node-g3-b", "node-g3-a", "/", 2},
	}
	for i, w := range wantOrder {
		it := dups.Items[i]
		if it.ID != w.id || it.DuplicateKey != w.key || it.DuplicateCount != w.count || it.ParentName != w.parent {
			t.Fatalf("item[%d]=%+v want=%+v", i, it, w)
		}
	}

	qGamma, _ := getSpaceReport(t, h, "usr-a", "view=duplicates&q=gamma")
	if qGamma.Summary.DuplicateGroups != 3 || qGamma.Summary.DuplicateBytes != "1000" ||
		qGamma.Total != 1 || qGamma.Page != 1 || qGamma.Pages != 1 || len(qGamma.Items) != 1 ||
		qGamma.Items[0].ID != "node-g1-c" || qGamma.Items[0].DuplicateCount != 3 || qGamma.Items[0].DuplicateKey != "node-g1-a" {
		t.Fatalf("q=gamma mismatch: %+v", qGamma)
	}

	qCafe, _ := getSpaceReport(t, h, "usr-a", "view=duplicates&q="+url.QueryEscape("café"))
	if qCafe.Total != 1 || len(qCafe.Items) != 1 || qCafe.Items[0].ID != "node-g1-a" {
		t.Fatalf("q=café mismatch: %+v", qCafe)
	}
	qWildcard, _ := getSpaceReport(t, h, "usr-a", "view=duplicates&q="+url.QueryEscape("100%_"))
	if qWildcard.Total != 1 || len(qWildcard.Items) != 1 || qWildcard.Items[0].ID != "node-g1-b" {
		t.Fatalf("q=100%%_ mismatch: %+v", qWildcard)
	}
	qNoWildcardMatch, _ := getSpaceReport(t, h, "usr-a", "view=duplicates&q="+url.QueryEscape("_%"))
	if qNoWildcardMatch.Total != 0 || qNoWildcardMatch.Page != 1 || qNoWildcardMatch.Pages != 1 || len(qNoWildcardMatch.Items) != 0 {
		t.Fatalf("literal wildcard should not match everything: %+v", qNoWildcardMatch)
	}

	qReport, rawReport := getSpaceReport(t, h, "usr-a", "view=large&q=report.txt")
	if qReport.Total != 2 || len(qReport.Items) != 2 {
		t.Fatalf("q=report.txt mismatch: %+v", qReport)
	}
	for _, it := range qReport.Items {
		if it.DuplicateCount != 0 || it.DuplicateKey != "" {
			t.Fatalf("same-name different-content must not be duplicate: %+v", it)
		}
	}
	if strings.Contains(string(rawReport), `"duplicate_key"`) {
		t.Fatalf("non-duplicate response should omit duplicate_key: %s", rawReport)
	}

	largeTop, _ := getSpaceReport(t, h, "usr-a", "view=large&limit=5")
	if len(largeTop.Items) != 5 ||
		largeTop.Items[0].SizeBytes != "500" || largeTop.Items[0].DuplicateCount != 0 || largeTop.Items[0].DuplicateKey != "" ||
		largeTop.Items[1].SizeBytes != "500" || largeTop.Items[1].DuplicateCount != 0 || largeTop.Items[1].DuplicateKey != "" ||
		largeTop.Items[2].SizeBytes != "300" || largeTop.Items[2].DuplicateCount != 2 || largeTop.Items[2].DuplicateKey == "" {
		t.Fatalf("large top items mismatch: %+v", largeTop.Items)
	}
	if spy.reads.Load() != 0 || spyReg.calls.Load() != 0 {
		t.Fatalf("space-report must never access storage, got reads=%d regCalls=%d", spy.reads.Load(), spyReg.calls.Load())
	}
}

func TestSpaceReportPaginationAndClamping(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()

	dupSHA := strings.Repeat("6", 64)
	for i := 1; i <= 7; i++ {
		id := "node-p-" + strconv.Itoa(i)
		name := "file-" + strconv.Itoa(i) + ".dat"
		size := int64(i * 100)
		sha := fmt.Sprintf("%064x", i)
		if i <= 5 {
			size = 500
			sha = dupSHA
		}
		updated := "2026-01-0" + strconv.Itoa(i) + "T00:00:00Z"
		if _, err := h.db.Exec(ctx, `
			INSERT INTO nodes(id, space_id, owner_id, parent_id, display_name, normalized_name,
				kind, file_type, version, policy_id, size_bytes, sha256, etag, created_at, updated_at)
			VALUES(?, 'usr-a', 'usr-a', 'root', ?, ?, 'file', 'doc', 2, 'pol-local', ?, ?, ?, ?, ?)
		`, id, name, name, size, sha, "etag-"+id, updated, updated); err != nil {
			t.Fatal(err)
		}
		if i <= 5 {
			if _, err := h.db.Exec(ctx, `
				INSERT INTO node_versions(id, node_id, version_no, size_bytes, sha256, etag, author_id, created_at)
				VALUES(?, ?, 1, ?, '', '', 'usr-a', ?), (?, ?, 2, ?, '', '', 'usr-a', ?)
			`, "v1-"+id, id, int64(i*10), updated, "v2-"+id, id, size, updated); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, tc := range []struct {
		view      string
		wantTotal int
		wantPages int
	}{
		{"large", 7, 4},
		{"duplicates", 5, 3},
		{"versions", 5, 3},
	} {
		seen := map[string]bool{}
		for p := 1; p <= tc.wantPages; p++ {
			got, _ := getSpaceReport(t, h, "usr-a", "view="+tc.view+"&limit=2&page="+strconv.Itoa(p))
			if got.Total != tc.wantTotal || got.Pages != tc.wantPages || got.Page != p {
				t.Fatalf("%s page %d: total=%d page=%d pages=%d", tc.view, p, got.Total, got.Page, got.Pages)
			}
			for _, it := range got.Items {
				if seen[it.ID] {
					t.Fatalf("%s duplicate item across pages: %s", tc.view, it.ID)
				}
				seen[it.ID] = true
			}
		}
		if len(seen) != tc.wantTotal {
			t.Fatalf("%s collected %d unique items, want %d", tc.view, len(seen), tc.wantTotal)
		}

		clamped, _ := getSpaceReport(t, h, "usr-a", "view="+tc.view+"&limit=2&page=99")
		lastPage, _ := getSpaceReport(t, h, "usr-a", "view="+tc.view+"&limit=2&page="+strconv.Itoa(tc.wantPages))
		if clamped.Page != tc.wantPages || clamped.Pages != tc.wantPages || len(clamped.Items) != len(lastPage.Items) ||
			clamped.Items[0].ID != lastPage.Items[0].ID {
			t.Fatalf("%s clamped page mismatch: got=%+v want=%+v", tc.view, clamped, lastPage)
		}

		empty, _ := getSpaceReport(t, h, "usr-a", "view="+tc.view+"&limit=2&page=5&q=nonexistent-needle")
		if empty.Total != 0 || empty.Page != 1 || empty.Pages != 1 || len(empty.Items) != 0 {
			t.Fatalf("%s empty search mismatch: %+v", tc.view, empty)
		}

		clampedQ, _ := getSpaceReport(t, h, "usr-a", "view="+tc.view+"&limit=2&page=9&q=file-")
		if clampedQ.Page != clampedQ.Pages || clampedQ.Total != tc.wantTotal || len(clampedQ.Items) == 0 {
			t.Fatalf("%s clamped search mismatch: %+v", tc.view, clampedQ)
		}
	}
}

func TestSpaceReportLarge64BitSizesAndCrossViewEnrichment(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()

	const gib5 int64 = 5 * 1024 * 1024 * 1024 // 5368709120 (> math.MaxInt32)
	const gib2 int64 = 2 * 1024 * 1024 * 1024 // 2147483648
	dupSHA := strings.Repeat("7", 64)

	for _, row := range []struct {
		id, name, ft, sha string
		size              int64
	}{
		{"nod-iso-a", "disk-a.iso", "archive", dupSHA, gib5},
		{"nod-iso-b", "disk-b.iso", "archive", dupSHA, gib5},
		{"nod-zero", "blank.txt", "doc", strings.Repeat("8", 64), 0},
	} {
		if _, err := h.db.Exec(ctx, `
			INSERT INTO nodes(id, space_id, owner_id, parent_id, display_name, normalized_name,
				kind, file_type, version, policy_id, size_bytes, sha256, etag, created_at, updated_at)
			VALUES(?, 'usr-a', 'usr-a', 'root', ?, ?, 'file', ?, 2, 'pol-local', ?, ?, ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
		`, row.id, row.name, row.name, row.ft, row.size, row.sha, "etag-"+row.id); err != nil {
			t.Fatal(err)
		}
	}
	// Give nod-iso-b a 2 GiB extra history version so both duplicates and versions views cross-enrich it.
	if _, err := h.db.Exec(ctx, `
		INSERT INTO node_versions(id, node_id, version_no, size_bytes, sha256, etag, author_id, created_at)
		VALUES('v1-iso-b', 'nod-iso-b', 1, ?, '', '', 'usr-a', '2026-01-01T00:00:00Z'),
		      ('v2-iso-b', 'nod-iso-b', 2, ?, '', '', 'usr-a', '2026-01-01T00:00:00Z')
	`, gib2, gib5); err != nil {
		t.Fatal(err)
	}
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=?, quota_used_bytes=?, quota_reserved_bytes=? WHERE id='usr-a'",
		int64(100)*1024*1024*1024, gib5*2+gib2, gib2)

	// In view=duplicates, nod-iso-b must carry its 2 GiB history_bytes and nod-iso-a must have "0".
	dups, _ := getSpaceReport(t, h, "usr-a", "view=duplicates")
	if dups.Summary.ActiveBytes != strconv.FormatInt(gib5*2, 10) ||
		dups.Summary.HistoryBytes != strconv.FormatInt(gib2, 10) ||
		dups.Summary.ReservedBytes != strconv.FormatInt(gib2, 10) ||
		dups.Summary.QuotaUsedBytes != strconv.FormatInt(gib5*2+gib2, 10) ||
		dups.Summary.DuplicateBytes != strconv.FormatInt(gib5, 10) ||
		dups.Summary.DuplicateGroups != 1 ||
		len(dups.Items) != 2 ||
		dups.Items[0].ID != "nod-iso-a" || dups.Items[0].HistoryBytes != "0" ||
		dups.Items[1].ID != "nod-iso-b" || dups.Items[1].HistoryBytes != strconv.FormatInt(gib2, 10) {
		t.Fatalf("64-bit duplicates mismatch: %+v", dups)
	}

	// In view=versions, nod-iso-b must also carry its global duplicate_count=2 and duplicate_key="nod-iso-a".
	vers, _ := getSpaceReport(t, h, "usr-a", "view=versions")
	if vers.Total != 1 || len(vers.Items) != 1 ||
		vers.Items[0].ID != "nod-iso-b" || vers.Items[0].HistoryBytes != strconv.FormatInt(gib2, 10) ||
		vers.Items[0].DuplicateCount != 2 || vers.Items[0].DuplicateKey != "nod-iso-a" {
		t.Fatalf("64-bit versions cross-enrichment mismatch: %+v", vers)
	}

	// Active 0-byte file still appears in types breakdown with count=1, bytes="0".
	if len(dups.Summary.Types) != 2 ||
		dups.Summary.Types[0].FileType != "archive" || dups.Summary.Types[0].Count != 2 || dups.Summary.Types[0].Bytes != strconv.FormatInt(gib5*2, 10) ||
		dups.Summary.Types[1].FileType != "doc" || dups.Summary.Types[1].Count != 1 || dups.Summary.Types[1].Bytes != "0" {
		t.Fatalf("types mismatch: %+v", dups.Summary.Types)
	}
}

func BenchmarkSpaceReport20K(b *testing.B) {
	h := newFilesHarness(b)
	ctx := b.Context()
	if _, err := h.db.Exec(ctx, `
		WITH RECURSIVE f(i) AS (
			SELECT 1 UNION ALL SELECT i + 1 FROM f WHERE i < 20
		)
		INSERT INTO nodes(id, space_id, owner_id, parent_id, display_name, normalized_name,
			kind, file_type, policy_id, created_at, updated_at)
		SELECT printf('dir-%02d', i), 'usr-a', 'usr-a', 'root', printf('Folder-%02d', i), printf('Folder-%02d', i),
			'folder', 'folder', 'pol-local', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		FROM f
	`); err != nil {
		b.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `
		WITH RECURSIVE nums(i) AS (
			SELECT 1 UNION ALL SELECT i + 1 FROM nums WHERE i < 20500
		)
		INSERT INTO nodes(id, space_id, owner_id, parent_id, display_name, normalized_name,
			kind, file_type, version, policy_id, size_bytes, sha256, etag, deleted_at, created_at, updated_at)
		SELECT
			printf('nod-%06d', i),
			'usr-a', 'usr-a',
			CASE WHEN i % 5 = 0 THEN 'root' ELSE printf('dir-%02d', (i % 20) + 1) END,
			printf('Asset-%05d.dat', i),
			printf('Asset-%05d.dat', i),
			'file',
			CASE i % 6 WHEN 0 THEN 'image' WHEN 1 THEN 'video' WHEN 2 THEN 'pdf' WHEN 3 THEN 'code' WHEN 4 THEN 'archive' ELSE 'doc' END,
			CASE WHEN i <= 1000 THEN 3 ELSE 1 END,
			'pol-local',
			CASE WHEN i <= 1000 THEN ((i % 500) + 1) * 4096 ELSE ((i * 17) % 10000 + 1) * 512 END,
			CASE WHEN i <= 1000 THEN printf('%064x', (i % 500) + 1) WHEN i % 10 = 0 THEN '' ELSE printf('%064x', i + 100000) END,
			printf('etag-%06d', i),
			CASE WHEN i > 20000 THEN '2026-01-02T00:00:00Z' ELSE NULL END,
			'2026-01-01T00:00:00Z',
			strftime('%Y-%m-%dT%H:%M:%SZ', 1767225600 + (i * 37) % 10000, 'unixepoch')
		FROM nums
	`); err != nil {
		b.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `
		INSERT INTO node_versions(id, node_id, version_no, size_bytes, sha256, etag, author_id, created_at)
		SELECT 'v-cur-' || id, id, version, size_bytes, sha256, etag, 'usr-a', updated_at
		FROM nodes WHERE owner_id = 'usr-a' AND kind = 'file'
	`); err != nil {
		b.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `
		WITH RECURSIVE h(i) AS (
			SELECT 1 UNION ALL SELECT i + 1 FROM h WHERE i < 1000
		)
		INSERT INTO node_versions(id, node_id, version_no, size_bytes, sha256, etag, author_id, created_at)
		SELECT 'v1-' || i, printf('nod-%06d', i), 1, i * 128, '', '', 'usr-a', '2026-01-01T00:00:00Z' FROM h
		UNION ALL
		SELECT 'v2-' || i, printf('nod-%06d', i), 2, i * 256, '', '', 'usr-a', '2026-01-01T00:00:00Z' FROM h
	`); err != nil {
		b.Fatal(err)
	}

	for _, tc := range []struct {
		name, query string
		wantTotal   int
	}{
		{"LargePage1", "view=large&page=1&limit=10", 20000},
		{"LargeSearch", "view=large&page=1&limit=10&q=asset-005", 100},
		{"DuplicatesPage1", "view=duplicates&page=1&limit=10", 1000},
		{"DuplicatesSearch", "view=duplicates&page=1&limit=10&q=asset-001", 100},
		{"VersionsPage1", "view=versions&page=1&limit=10", 1000},
		{"VersionsClamp", "view=versions&page=999&limit=10", 1000},
	} {
		b.Run(tc.name, func(b *testing.B) {
			path := "/api/v1/auth/me/space-report?" + tc.query
			resp := h.do(http.MethodGet, path, "usr-a", "")
			if resp.Status != http.StatusOK {
				b.Fatalf("status=%d body=%s", resp.Status, resp.Body)
			}
			var env struct {
				Data spaceReportResponse `json:"data"`
			}
			if err := json.Unmarshal(resp.Body, &env); err != nil || env.Data.Total != tc.wantTotal {
				b.Fatalf("%s total=%d want=%d err=%v", tc.name, env.Data.Total, tc.wantTotal, err)
			}
			b.ResetTimer()
			for b.Loop() {
				if r := h.do(http.MethodGet, path, "usr-a", ""); r.Status != http.StatusOK {
					b.Fatalf("status=%d body=%s", r.Status, r.Body)
				}
			}
		})
	}

	b.Run("StageBreakdown", func(b *testing.B) {
		b.Run("TypeSummary", func(b *testing.B) {
			for b.Loop() {
				if _, _, _, _, err := h.service.loadSpaceTypeSummary(ctx, "usr-a"); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("HistorySummary", func(b *testing.B) {
			for b.Loop() {
				if _, err := h.service.loadHistorySummaryBytes(ctx, "usr-a"); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("LargePage1", func(b *testing.B) {
			for b.Loop() {
				if _, _, _, _, err := h.service.loadLargeSpacePage(ctx, "usr-a", 20000, "", "", 1, 10); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("DupSummaryNoKeys", func(b *testing.B) {
			for b.Loop() {
				if _, _, _, err := h.service.loadDuplicateSummaryAndPageMeta(ctx, "usr-a", nil); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("DupPage1", func(b *testing.B) {
			for b.Loop() {
				if _, _, _, _, _, _, err := h.service.loadDuplicatesSpacePage(ctx, "usr-a", "", "", 1, 10); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("VersionsPage1", func(b *testing.B) {
			for b.Loop() {
				if _, _, _, _, _, err := h.service.loadVersionsSpacePage(ctx, "usr-a", "", "", 1, 10); err != nil {
					b.Fatal(err)
				}
			}
		})
	})
}

func TestSpaceCleanupRechecksRetainedCopy(t *testing.T) {
	h := newFilesHarness(t)
	keep := h.createMarkdown("usr-a", "root", "keep", "original")
	copy := h.createMarkdown("usr-a", "root", "copy", "original")
	other := h.createMarkdown("usr-b", "root", "foreign", "original")
	del := func(id string) int {
		return h.do("DELETE", "/api/v1/files/"+copy.ID+"?keep_id="+id, "usr-a", "", map[string]string{"If-Match": `"1"`}).Status
	}
	if del(other.ID) != 412 || del(copy.ID) != 412 {
		t.Fatal("invalid retained copy")
	}
	h.do("PATCH", "/api/v1/files/"+copy.ID, "usr-a", `{"display_name":"different.md"}`)
	if del(keep.ID) != 412 {
		t.Fatal("cleanup removed a newer version")
	}
	copy = h.createMarkdown("usr-a", "root", "fresh", "original")
	if h.do("DELETE", "/api/v1/files/"+keep.ID, "usr-a", "").Status != 204 || del(keep.ID) != 412 {
		t.Fatal("lost retained copy")
	}
	if h.batchState(copy.ID).DeletedAt != nil {
		t.Fatal("last copy trashed")
	}
}
