package files

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type openRangeCall struct {
	key    string
	offset int64
	length int64
}

type countingStorage struct {
	*diskStorage
	mu    sync.Mutex
	calls []openRangeCall
}

func (c *countingStorage) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	c.mu.Lock()
	c.calls = append(c.calls, openRangeCall{key: storageKey, offset: offset, length: length})
	c.mu.Unlock()
	return c.diskStorage.OpenRange(ctx, storageKey, offset, length)
}

func (c *countingStorage) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

func (c *countingStorage) last() openRangeCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) == 0 {
		return openRangeCall{}
	}
	return c.calls[len(c.calls)-1]
}

func newDownloadHarness(t *testing.T) (*filesHarness, *countingStorage) {
	t.Helper()
	h := newDirectHarness(t)
	h.service.authSvc = auth.NewService(h.db, h.cfg)
	cs := &countingStorage{diskStorage: h.driver}
	h.reg.driver = cs
	return h, cs
}

func replaceUploadedFile(t *testing.T, h *filesHarness, user string, target domain.NodeDTO, mimeType, content string) domain.NodeDTO {
	t.Helper()
	createPayload, _ := json.Marshal(map[string]any{
		"parent_id":        target.ParentID,
		"display_name":     target.DisplayName,
		"total_size_bytes": strconv.Itoa(len(content)),
		"mime_type":        mimeType,
		"allow_conflict":   true,
	})
	resp := h.do(http.MethodPost, "/api/v1/uploads", user, string(createPayload))
	if resp.Status != http.StatusCreated {
		t.Fatalf("create replace upload status=%d body=%s", resp.Status, string(resp.Body))
	}
	uploadID := decodeData[map[string]any](t, resp)["upload_id"].(string)
	if len(content) > 0 {
		resp = h.do(http.MethodPut, "/api/v1/uploads/"+uploadID+"/parts/1", user, content)
		if resp.Status != http.StatusOK {
			t.Fatalf("put replace part status=%d body=%s", resp.Status, string(resp.Body))
		}
	}
	completePayload, _ := json.Marshal(map[string]any{
		"conflict":       "replace",
		"target_id":      target.ID,
		"target_version": target.Version,
	})
	resp = h.do(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", user, string(completePayload))
	if resp.Status != http.StatusOK && resp.Status != http.StatusCreated {
		t.Fatalf("complete replace upload status=%d body=%s", resp.Status, string(resp.Body))
	}
	return decodeData[domain.NodeDTO](t, resp)
}

func doRawRequest(t *testing.T, h *filesHarness, req *http.Request) testResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return testResponse{Status: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes()}
}

func TestDownloadSameSizeReplacementResumeAndPreconditions(t *testing.T) {
	h, storage := newDownloadHarness(t)
	v1Body := "AAAAAAAAAA1111111111"
	v2Body := "BBBBBBBBBB2222222222"
	if len(v1Body) != len(v2Body) {
		t.Fatalf("test fixture sizes must match")
	}

	v1 := createUploadedFile(t, h, "usr-a", "root", "same-size.bin", "application/octet-stream", v1Body)
	if v1.Version != 1 || v1.SizeBytes != "20" {
		t.Fatalf("unexpected v1 node: %+v", v1)
	}
	path := "/api/v1/files/" + v1.ID + "/download"

	// Ensure response ETag uses quoted node version, never underlying node/object etag.
	head1 := h.do(http.MethodHead, path, "usr-a", "")
	if head1.Status != http.StatusOK || len(head1.Body) != 0 {
		t.Fatalf("v1 HEAD status=%d len=%d", head1.Status, len(head1.Body))
	}
	if head1.Header.Get("ETag") != `"1"` || head1.Header.Get("Content-Length") != "20" || head1.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("v1 HEAD headers=%v", head1.Header)
	}
	if storage.last().length != 1 {
		t.Fatalf("HEAD should probe at most 1 byte, got %+v", storage.last())
	}

	// Underlying storage/node hash ETag must NOT satisfy If-Match.
	beforeCalls := storage.count()
	rawETag := `"` + strings.Trim(v1.ETag, `"`) + `"`
	resp := h.do(http.MethodGet, path, "usr-a", "", map[string]string{"If-Match": rawETag})
	if resp.Status != http.StatusPreconditionFailed || decodeError(t, resp).Code != domain.CodeVersionConflict {
		t.Fatalf("underlying etag must fail 412, got %d body=%s", resp.Status, string(resp.Body))
	}
	if storage.count() != beforeCalls {
		t.Fatalf("412 must not open storage: before=%d after=%d", beforeCalls, storage.count())
	}

	// Start chunked download of v1.
	chunk1 := h.do(http.MethodGet, path, "usr-a", "", map[string]string{
		"If-Match": `"1"`,
		"Range":    "bytes=0-9",
	})
	if chunk1.Status != http.StatusPartialContent || string(chunk1.Body) != "AAAAAAAAAA" {
		t.Fatalf("v1 chunk1 status=%d body=%q", chunk1.Status, string(chunk1.Body))
	}
	if chunk1.Header.Get("ETag") != `"1"` || chunk1.Header.Get("Content-Range") != "bytes 0-9/20" || chunk1.Header.Get("Content-Length") != "10" {
		t.Fatalf("v1 chunk1 headers=%v", chunk1.Header)
	}

	// Replace file in place with identical byte length and different content.
	v2 := replaceUploadedFile(t, h, "usr-a", v1, "application/octet-stream", v2Body)
	if v2.ID != v1.ID || v2.Version != 2 || v2.SizeBytes != "20" {
		t.Fatalf("unexpected v2 node: %+v", v2)
	}

	// Stale v1 requests (Range GET, full GET, HEAD) must be rejected with 412 before opening storage.
	beforeCalls = storage.count()
	for _, tc := range []struct {
		name    string
		method  string
		headers map[string]string
	}{
		{"stale range GET", http.MethodGet, map[string]string{"If-Match": `"1"`, "Range": "bytes=10-19"}},
		{"stale full GET", http.MethodGet, map[string]string{"If-Match": `"1"`}},
		{"stale HEAD", http.MethodHead, map[string]string{"If-Match": `"1"`}},
		{"If-Match priority over matching If-Range", http.MethodGet, map[string]string{"If-Match": `"1"`, "If-Range": `"2"`, "Range": "bytes=10-19"}},
		{"If-Match priority over mismatched If-Range", http.MethodGet, map[string]string{"If-Match": `"1"`, "If-Range": `"1"`, "Range": "bytes=10-19"}},
	} {
		r := h.do(tc.method, path, "usr-a", "", tc.headers)
		if r.Status != http.StatusPreconditionFailed {
			t.Fatalf("%s: status=%d body=%s", tc.name, r.Status, string(r.Body))
		}
		if errBody := decodeError(t, r); errBody.Code != domain.CodeVersionConflict {
			t.Fatalf("%s: expected VERSION_CONFLICT, got %+v", tc.name, errBody)
		}
		if storage.count() != beforeCalls {
			t.Fatalf("%s: storage opened on 412 (before=%d after=%d)", tc.name, beforeCalls, storage.count())
		}
	}

	// Mismatched If-Range without If-Match ignores Range and returns full v2 with 200.
	fallback := h.do(http.MethodGet, path, "usr-a", "", map[string]string{
		"If-Range": `"1"`,
		"Range":    "bytes=10-19",
	})
	if fallback.Status != http.StatusOK || string(fallback.Body) != v2Body {
		t.Fatalf("If-Range mismatch status=%d body=%q", fallback.Status, string(fallback.Body))
	}
	if fallback.Header.Get("ETag") != `"2"` || fallback.Header.Get("Content-Range") != "" || fallback.Header.Get("Content-Length") != "20" {
		t.Fatalf("If-Range mismatch headers=%v", fallback.Header)
	}

	// Mismatched If-Range with out-of-bounds Range also ignores Range (200, not 416).
	fallbackOOB := h.do(http.MethodGet, path, "usr-a", "", map[string]string{
		"If-Range": `"1"`,
		"Range":    "bytes=999-",
	})
	if fallbackOOB.Status != http.StatusOK || string(fallbackOOB.Body) != v2Body || fallbackOOB.Header.Get("ETag") != `"2"` {
		t.Fatalf("If-Range mismatch OOB status=%d body=%q headers=%v", fallbackOOB.Status, string(fallbackOOB.Body), fallbackOOB.Header)
	}

	// Matching If-Match + mismatched If-Range falls back to full 200.
	both := h.do(http.MethodGet, path, "usr-a", "", map[string]string{
		"If-Match": `"2"`,
		"If-Range": `"1"`,
		"Range":    "bytes=10-19",
	})
	if both.Status != http.StatusOK || string(both.Body) != v2Body || both.Header.Get("Content-Range") != "" || both.Header.Get("ETag") != `"2"` {
		t.Fatalf("matching If-Match + mismatched If-Range status=%d body=%q headers=%v", both.Status, string(both.Body), both.Header)
	}

	// Resume download on new version v2 across two Range requests.
	head2 := h.do(http.MethodHead, path, "usr-a", "", map[string]string{"If-Match": `"2"`})
	if head2.Status != http.StatusOK || head2.Header.Get("ETag") != `"2"` || head2.Header.Get("Content-Length") != "20" || len(head2.Body) != 0 {
		t.Fatalf("v2 HEAD status=%d headers=%v len=%d", head2.Status, head2.Header, len(head2.Body))
	}
	partA := h.do(http.MethodGet, path, "usr-a", "", map[string]string{
		"If-Match": `"2"`,
		"If-Range": `"2"`,
		"Range":    "bytes=0-9",
	})
	partB := h.do(http.MethodGet, path, "usr-a", "", map[string]string{
		"If-Match": `"2"`,
		"If-Range": `"2"`,
		"Range":    "bytes=10-",
	})
	if partA.Status != http.StatusPartialContent || partB.Status != http.StatusPartialContent {
		t.Fatalf("v2 resume status: partA=%d partB=%d", partA.Status, partB.Status)
	}
	if partA.Header.Get("ETag") != `"2"` || partB.Header.Get("ETag") != `"2"` {
		t.Fatalf("v2 resume ETag: partA=%q partB=%q", partA.Header.Get("ETag"), partB.Header.Get("ETag"))
	}
	if partA.Header.Get("Content-Range") != "bytes 0-9/20" || partB.Header.Get("Content-Range") != "bytes 10-19/20" {
		t.Fatalf("v2 resume ranges: partA=%q partB=%q", partA.Header.Get("Content-Range"), partB.Header.Get("Content-Range"))
	}
	if got := string(partA.Body) + string(partB.Body); got != v2Body {
		t.Fatalf("v2 reassembled body=%q, want %q", got, v2Body)
	}

	// Restoring version 1 bumps node version to 3 and serves v1 bytes under ETag "3".
	detailResp := h.do(http.MethodGet, "/api/v1/files/"+v1.ID, "usr-a", "")
	var detail struct {
		Versions []struct {
			ID        string `json:"id"`
			VersionNo int    `json:"version_no"`
		} `json:"versions"`
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(detailResp.Body, &env)
	_ = json.Unmarshal(env.Data, &detail)
	var ver1ID string
	for _, ver := range detail.Versions {
		if ver.VersionNo == 1 {
			ver1ID = ver.ID
		}
	}
	if ver1ID == "" {
		t.Fatalf("missing version 1 record: %+v", detail.Versions)
	}
	restore := h.do(http.MethodPost, "/api/v1/files/"+v1.ID+"/versions/"+ver1ID+"/restore", "usr-a", "", map[string]string{"If-Match": `"2"`})
	if restore.Status != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", restore.Status, string(restore.Body))
	}
	if stale := h.do(http.MethodGet, path, "usr-a", "", map[string]string{"If-Match": `"2"`}); stale.Status != http.StatusPreconditionFailed {
		t.Fatalf("expected 412 after restore, got %d", stale.Status)
	}
	restored := h.do(http.MethodGet, path, "usr-a", "", map[string]string{"If-Match": `"3"`})
	if restored.Status != http.StatusOK || restored.Header.Get("ETag") != `"3"` || string(restored.Body) != v1Body {
		t.Fatalf("restored download status=%d etag=%q body=%q", restored.Status, restored.Header.Get("ETag"), string(restored.Body))
	}
}

func TestDownloadStrongETagValidation(t *testing.T) {
	h, storage := newDownloadHarness(t)
	v1 := createUploadedFile(t, h, "usr-a", "root", "etag.txt", "text/plain", "0123456789")
	v2 := replaceUploadedFile(t, h, "usr-a", v1, "text/plain", "abcdefghij")
	if v2.Version != 2 {
		t.Fatalf("expected version 2, got %d", v2.Version)
	}
	path := "/api/v1/files/" + v2.ID + "/download"

	for _, tc := range []struct {
		name   string
		values []string
		want   int
	}{
		{"wildcard", []string{"*"}, http.StatusOK},
		{"wildcard with spaces", []string{" \t*\t "}, http.StatusOK},
		{"exact strong tag", []string{`"2"`}, http.StatusOK},
		{"standard list match", []string{`"1", "2", "3"`}, http.StatusOK},
		{"list with weak and strong match", []string{`W/"2", "2"`}, http.StatusOK},
		{"list with comma inside opaque tag", []string{`"a,b", "2"`}, http.StatusOK},
		{"list with empty elements", []string{`, "2" ,`}, http.StatusOK},
		{"multiple If-Match header lines", []string{`"1"`, `"2"`}, http.StatusOK},
		{"wrong strong tag", []string{`"1"`}, http.StatusPreconditionFailed},
		{"weak tag rejected", []string{`W/"2"`}, http.StatusPreconditionFailed},
		{"lowercase weak prefix rejected", []string{`w/"2"`}, http.StatusPreconditionFailed},
		{"unquoted version rejected", []string{`2`}, http.StatusPreconditionFailed},
		{"leading zero rejected", []string{`"02"`}, http.StatusPreconditionFailed},
		{"quoted asterisk is literal etag", []string{`"*"`}, http.StatusPreconditionFailed},
		{"empty quoted tag rejected", []string{`""`}, http.StatusPreconditionFailed},
		{"blank header value rejected", []string{"   "}, http.StatusPreconditionFailed},
		{"commas only rejected", []string{",,,"}, http.StatusPreconditionFailed},
		{"trailing garbage rejected", []string{`"2"junk`}, http.StatusPreconditionFailed},
		{"malformed second element rejected", []string{`"2", bogus`}, http.StatusPreconditionFailed},
		{"wildcard mixed in list rejected", []string{`*, "2"`}, http.StatusPreconditionFailed},
		{"missing comma between tags rejected", []string{`"2" "3"`}, http.StatusPreconditionFailed},
	} {
		before := storage.count()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Test-User", "usr-a")
		for _, v := range tc.values {
			req.Header.Add("If-Match", v)
		}
		resp := doRawRequest(t, h, req)
		if resp.Status != tc.want {
			t.Fatalf("If-Match %s (%v): status=%d want=%d body=%s", tc.name, tc.values, resp.Status, tc.want, string(resp.Body))
		}
		if tc.want == http.StatusPreconditionFailed {
			if errBody := decodeError(t, resp); errBody.Code != domain.CodeVersionConflict {
				t.Fatalf("If-Match %s: code=%s want VERSION_CONFLICT", tc.name, errBody.Code)
			}
			if storage.count() != before {
				t.Fatalf("If-Match %s: storage opened on 412", tc.name)
			}
		} else if resp.Header.Get("ETag") != `"2"` || string(resp.Body) != "abcdefghij" {
			t.Fatalf("If-Match %s: etag=%q body=%q", tc.name, resp.Header.Get("ETag"), string(resp.Body))
		}
	}

	for _, tc := range []struct {
		name     string
		values   []string
		wantCode int
		wantBody string
	}{
		{"matching strong tag keeps range", []string{`"2"`}, http.StatusPartialContent, "abcd"},
		{"mismatched strong tag falls back to 200", []string{`"1"`}, http.StatusOK, "abcdefghij"},
		{"weak tag falls back to 200", []string{`W/"2"`}, http.StatusOK, "abcdefghij"},
		{"unquoted version falls back to 200", []string{`2`}, http.StatusOK, "abcdefghij"},
		{"wildcard falls back to 200", []string{`*`}, http.StatusOK, "abcdefghij"},
		{"etag list falls back to 200", []string{`"2", "3"`}, http.StatusOK, "abcdefghij"},
		{"http-date falls back to 200", []string{"Wed, 21 Oct 2015 07:28:00 GMT"}, http.StatusOK, "abcdefghij"},
		{"blank value falls back to 200", []string{""}, http.StatusOK, "abcdefghij"},
		{"duplicate If-Range headers fall back to 200", []string{`"2"`, `"2"`}, http.StatusOK, "abcdefghij"},
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Test-User", "usr-a")
		req.Header.Set("Range", "bytes=0-3")
		for _, v := range tc.values {
			req.Header.Add("If-Range", v)
		}
		resp := doRawRequest(t, h, req)
		if resp.Status != tc.wantCode || string(resp.Body) != tc.wantBody || resp.Header.Get("ETag") != `"2"` {
			t.Fatalf("If-Range %s: status=%d want=%d body=%q etag=%q", tc.name, resp.Status, tc.wantCode, string(resp.Body), resp.Header.Get("ETag"))
		}
		if tc.wantCode == http.StatusPartialContent && resp.Header.Get("Content-Range") != "bytes 0-3/10" {
			t.Fatalf("If-Range %s: Content-Range=%q", tc.name, resp.Header.Get("Content-Range"))
		}
		if tc.wantCode == http.StatusOK && resp.Header.Get("Content-Range") != "" {
			t.Fatalf("If-Range %s: unexpected Content-Range=%q", tc.name, resp.Header.Get("Content-Range"))
		}
	}
}

func TestDownloadHeadRange416ZeroByteAndUnconditional(t *testing.T) {
	h, storage := newDownloadHarness(t)
	folder := h.createFolder("usr-a", "root", "Docs")
	file := createUploadedFile(t, h, "usr-a", folder.ID, "hello.txt", "text/plain", "Hello World!")
	empty := createUploadedFile(t, h, "usr-a", folder.ID, "empty.txt", "text/plain", "")

	// Folder cannot be downloaded.
	before := storage.count()
	folderResp := h.do(http.MethodGet, "/api/v1/files/"+folder.ID+"/download", "usr-a", "")
	if folderResp.Status != http.StatusBadRequest || storage.count() != before {
		t.Fatalf("folder download status=%d calls=%d", folderResp.Status, storage.count()-before)
	}

	path := "/api/v1/files/" + file.ID + "/download"

	// Existing unconditional full and Range downloads.
	full := h.do(http.MethodGet, path, "usr-a", "")
	if full.Status != http.StatusOK || string(full.Body) != "Hello World!" || full.Header.Get("ETag") != `"1"` || full.Header.Get("Accept-Ranges") != "bytes" || full.Header.Get("Content-Length") != "12" {
		t.Fatalf("unconditional full status=%d body=%q headers=%v", full.Status, string(full.Body), full.Header)
	}
	for _, tc := range []struct {
		rng, wantCR, wantBody string
	}{
		{"bytes=0-4", "bytes 0-4/12", "Hello"},
		{"bytes=6-", "bytes 6-11/12", "World!"},
		{"bytes=-6", "bytes 6-11/12", "World!"},
	} {
		r := h.do(http.MethodGet, path, "usr-a", "", map[string]string{"Range": tc.rng})
		if r.Status != http.StatusPartialContent || string(r.Body) != tc.wantBody || r.Header.Get("Content-Range") != tc.wantCR || r.Header.Get("ETag") != `"1"` {
			t.Fatalf("unconditional range %s: status=%d body=%q headers=%v", tc.rng, r.Status, string(r.Body), r.Header)
		}
	}

	// HEAD with Range + If-Range match / mismatch.
	headRange := h.do(http.MethodHead, path, "usr-a", "", map[string]string{"Range": "bytes=0-4", "If-Range": `"1"`})
	if headRange.Status != http.StatusPartialContent || len(headRange.Body) != 0 || headRange.Header.Get("Content-Range") != "bytes 0-4/12" || headRange.Header.Get("Content-Length") != "5" || headRange.Header.Get("ETag") != `"1"` {
		t.Fatalf("HEAD range match status=%d len=%d headers=%v", headRange.Status, len(headRange.Body), headRange.Header)
	}
	headFallback := h.do(http.MethodHead, path, "usr-a", "", map[string]string{"Range": "bytes=0-4", "If-Range": `"9"`})
	if headFallback.Status != http.StatusOK || len(headFallback.Body) != 0 || headFallback.Header.Get("Content-Range") != "" || headFallback.Header.Get("Content-Length") != "12" || headFallback.Header.Get("ETag") != `"1"` {
		t.Fatalf("HEAD range mismatch status=%d len=%d headers=%v", headFallback.Status, len(headFallback.Body), headFallback.Header)
	}

	// 416 cases (GET and HEAD, plus matching If-Range) must not read storage.
	before = storage.count()
	for _, tc := range []struct {
		method  string
		headers map[string]string
	}{
		{http.MethodGet, map[string]string{"Range": "bytes=12-"}},
		{http.MethodGet, map[string]string{"Range": "bytes=999-"}},
		{http.MethodGet, map[string]string{"Range": "bytes=5-2"}},
		{http.MethodGet, map[string]string{"Range": "items=0-1"}},
		{http.MethodGet, map[string]string{"Range": "bytes=999-", "If-Range": `"1"`}},
		{http.MethodHead, map[string]string{"Range": "bytes=999-"}},
	} {
		r := h.do(tc.method, path, "usr-a", "", tc.headers)
		if r.Status != http.StatusRequestedRangeNotSatisfiable || r.Header.Get("Content-Range") != "bytes */12" {
			t.Fatalf("416 %s %v: status=%d headers=%v", tc.method, tc.headers, r.Status, r.Header)
		}
		if storage.count() != before {
			t.Fatalf("416 %s %v opened storage", tc.method, tc.headers)
		}
	}

	// 412 takes precedence over 416.
	before = storage.count()
	r412 := h.do(http.MethodGet, path, "usr-a", "", map[string]string{"If-Match": `"9"`, "Range": "bytes=999-"})
	if r412.Status != http.StatusPreconditionFailed || decodeError(t, r412).Code != domain.CodeVersionConflict || storage.count() != before {
		t.Fatalf("If-Match should precede 416: status=%d calls=%d body=%s", r412.Status, storage.count()-before, string(r412.Body))
	}

	// Zero-byte file cases.
	emptyPath := "/api/v1/files/" + empty.ID + "/download"
	for _, tc := range []struct {
		name    string
		method  string
		headers map[string]string
	}{
		{"zero GET", http.MethodGet, nil},
		{"zero HEAD", http.MethodHead, nil},
		{"zero GET with If-Match", http.MethodGet, map[string]string{"If-Match": `"1"`}},
		{"zero HEAD with If-Match", http.MethodHead, map[string]string{"If-Match": `"1"`}},
		{"zero GET Range + mismatched If-Range", http.MethodGet, map[string]string{"Range": "bytes=0-0", "If-Range": `"2"`}},
	} {
		r := h.do(tc.method, emptyPath, "usr-a", "", tc.headers)
		if r.Status != http.StatusOK || len(r.Body) != 0 || r.Header.Get("Content-Length") != "0" || r.Header.Get("ETag") != `"1"` || r.Header.Get("Accept-Ranges") != "bytes" || r.Header.Get("Content-Range") != "" {
			t.Fatalf("%s: status=%d len=%d headers=%v", tc.name, r.Status, len(r.Body), r.Header)
		}
	}

	before = storage.count()
	if r := h.do(http.MethodGet, emptyPath, "usr-a", "", map[string]string{"If-Match": `"2"`}); r.Status != http.StatusPreconditionFailed || decodeError(t, r).Code != domain.CodeVersionConflict || storage.count() != before {
		t.Fatalf("zero file stale If-Match: status=%d calls=%d", r.Status, storage.count()-before)
	}
	for _, hdr := range []map[string]string{
		{"Range": "bytes=0-0"},
		{"Range": "bytes=0-"},
		{"Range": "bytes=-1"},
		{"Range": "bytes=0-0", "If-Range": `"1"`},
	} {
		r := h.do(http.MethodGet, emptyPath, "usr-a", "", hdr)
		if r.Status != http.StatusRequestedRangeNotSatisfiable || r.Header.Get("Content-Range") != "bytes */0" || storage.count() != before {
			t.Fatalf("zero file range %v: status=%d headers=%v calls=%d", hdr, r.Status, r.Header, storage.count()-before)
		}
	}

	// Real HTTP/1.1 server wire check (HEAD responses have empty wire body; CORS headers exposed).
	srv := httptest.NewServer(httpwrap.Middleware(nil, nil, []string{"https://app.example.test"}, "")(h.handler))
	defer srv.Close()

	wireReq := func(method string, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Test-User", "usr-a")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, body
	}

	res, body := wireReq(http.MethodHead, map[string]string{"Origin": "https://app.example.test", "If-Match": `"1"`})
	if res.StatusCode != http.StatusOK || len(body) != 0 || res.Header.Get("ETag") != `"1"` || res.Header.Get("Access-Control-Expose-Headers") != "Content-Range, Accept-Ranges, ETag" {
		t.Fatalf("wire HEAD 200: status=%d len=%d headers=%v", res.StatusCode, len(body), res.Header)
	}
	res, body = wireReq(http.MethodHead, map[string]string{"Origin": "https://app.example.test", "If-Match": `"9"`})
	if res.StatusCode != http.StatusPreconditionFailed || len(body) != 0 || res.Header.Get("Access-Control-Allow-Origin") != "https://app.example.test" {
		t.Fatalf("wire HEAD 412: status=%d len=%d headers=%v", res.StatusCode, len(body), res.Header)
	}
	res, body = wireReq(http.MethodGet, map[string]string{"Origin": "https://app.example.test", "If-Match": `"1"`, "Range": "bytes=0-4"})
	if res.StatusCode != http.StatusPartialContent || string(body) != "Hello" || res.Header.Get("Content-Range") != "bytes 0-4/12" || res.Header.Get("ETag") != `"1"` {
		t.Fatalf("wire GET 206: status=%d body=%q headers=%v", res.StatusCode, string(body), res.Header)
	}
}

func TestDownloadDirectLinkCountToggleAndThrottle(t *testing.T) {
	h, storage := newDownloadHarness(t)
	file := createUploadedFile(t, h, "usr-a", "root", "public.bin", "application/octet-stream", "0123456789ABCDEF")
	link := h.makeLink(file.ID, `{"max_downloads":1}`)

	directCount := func() int {
		t.Helper()
		var n int
		if err := h.db.QueryRow(context.Background(), `SELECT downloads FROM direct_links WHERE id = ?`, link.ID).Scan(&n); err != nil {
			t.Fatalf("query direct_links downloads: %v", err)
		}
		return n
	}

	// HEAD does not increment downloads and returns version ETag.
	if r := h.do(http.MethodHead, link.URL, "", ""); r.Status != http.StatusOK || r.Header.Get("ETag") != `"1"` || len(r.Body) != 0 {
		t.Fatalf("direct HEAD status=%d headers=%v len=%d", r.Status, r.Header, len(r.Body))
	}
	if got := directCount(); got != 0 {
		t.Fatalf("direct HEAD incremented count: %d", got)
	}

	// If-Match mismatch returns 412 BEFORE opening storage AND BEFORE incrementing direct link count.
	before := storage.count()
	r412 := h.do(http.MethodGet, link.URL, "", "", map[string]string{"If-Match": `"9"`, "Range": "bytes=0-3"})
	if r412.Status != http.StatusPreconditionFailed || decodeError(t, r412).Code != domain.CodeVersionConflict {
		t.Fatalf("direct 412 status=%d body=%s", r412.Status, string(r412.Body))
	}
	if storage.count() != before || directCount() != 0 {
		t.Fatalf("direct 412 touched storage (%d->%d) or count (%d)", before, storage.count(), directCount())
	}

	// 416 does not open storage or increment direct link count.
	r416 := h.do(http.MethodGet, link.URL, "", "", map[string]string{"Range": "bytes=999-"})
	if r416.Status != http.StatusRequestedRangeNotSatisfiable || storage.count() != before || directCount() != 0 {
		t.Fatalf("direct 416 status=%d calls=%d count=%d", r416.Status, storage.count()-before, directCount())
	}

	// Download toggle disabled blocks both API and direct link before storage/count.
	if _, err := h.db.Exec(context.Background(), `INSERT INTO system_settings(key, value_json, updated_at) VALUES('download_enabled', 'false', '')`); err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct{ url, user string }{
		{"/api/v1/files/" + file.ID + "/download", "usr-a"},
		{link.URL, ""},
	} {
		r := h.do(http.MethodGet, target.url, target.user, "", map[string]string{"If-Match": `"1"`})
		if r.Status != http.StatusForbidden || storage.count() != before || directCount() != 0 {
			t.Fatalf("disabled download %s: status=%d calls=%d count=%d", target.url, r.Status, storage.count()-before, directCount())
		}
	}
	if _, err := h.db.Exec(context.Background(), `DELETE FROM system_settings WHERE key = 'download_enabled'`); err != nil {
		t.Fatal(err)
	}

	// Matching conditional Range GET consumes the single allowed download and returns 206.
	ok := h.do(http.MethodGet, link.URL, "", "", map[string]string{"If-Match": `"1"`, "Range": "bytes=0-3"})
	if ok.Status != http.StatusPartialContent || string(ok.Body) != "0123" || ok.Header.Get("ETag") != `"1"` || directCount() != 1 {
		t.Fatalf("direct 206 status=%d body=%q count=%d", ok.Status, string(ok.Body), directCount())
	}
	if exhausted := h.do(http.MethodGet, link.URL, "", ""); exhausted.Status != http.StatusNotFound {
		t.Fatalf("expected exhausted link 404, got %d", exhausted.Status)
	}

	// Group transfer speed limit remains compatible with conditional Range download.
	if _, err := h.db.Exec(context.Background(), `UPDATE groups SET speed_limit_kbps = 10000 WHERE id = 'grp-user'`); err != nil {
		t.Fatal(err)
	}
	throttled := h.do(http.MethodGet, "/api/v1/files/"+file.ID+"/download", "usr-a", "", map[string]string{
		"If-Match": `"1"`,
		"If-Range": `"1"`,
		"Range":    "bytes=4-11",
	})
	if throttled.Status != http.StatusPartialContent || string(throttled.Body) != "456789AB" || throttled.Header.Get("ETag") != `"1"` || throttled.Header.Get("Content-Range") != "bytes 4-11/16" {
		t.Fatalf("throttled download status=%d body=%q headers=%v", throttled.Status, string(throttled.Body), throttled.Header)
	}
}

func TestDAVReadSharesWriteValidator(t *testing.T) {
	h := versionHarness(t)
	n := h.createMarkdown("usr-a", "root", "draft", "abc")
	client := davClient(t, h, "reader")
	tag := `"` + strings.Trim(n.ETag, `"`) + `"`
	got := client("GET", "draft.md", "", 206, "If-Match", tag, "Range", "bytes=1-")
	if string(got.Body) != "bc" || got.Header.Get("ETag") != tag {
		t.Fatal("inconsistent GET validator")
	}
	client("PUT", "draft.md", "def", 204, "If-Match", tag)
	client("GET", "draft.md", "", 412, "If-Match", tag)
}
