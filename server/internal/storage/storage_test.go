package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func mustSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func mustMD5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

func readAllFrom(t *testing.T, rc io.ReadCloser) string {
	t.Helper()
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read range: %v", err)
	}
	return string(b)
}

func TestLocalDriverBasics(t *testing.T) {
	root := t.TempDir()
	drv := NewLocalDriver(root)
	ctx := context.Background()

	if got := drv.Kind(); got != "local" {
		t.Fatalf("Kind = %q, want local", got)
	}
	caps := drv.Capabilities()
	if !caps.Multipart || !caps.Range || !caps.Copy || caps.Presign || !caps.StreamRead || !caps.Delete || !caps.Probe {
		t.Fatalf("unexpected local capabilities: %+v", caps)
	}

	if latency, err := drv.Probe(ctx); err != nil || latency < 0 {
		t.Fatalf("Probe = (%d, %v), want success", latency, err)
	}
	if _, err := drv.PresignGet(ctx, "a.txt", time.Minute); err == nil || err.Error() != "presign not supported on local driver" {
		t.Fatalf("PresignGet err = %v", err)
	}

	// Zero-byte object.
	emptyMeta, err := drv.PutObject(ctx, "empty.bin", "application/octet-stream", bytes.NewReader(nil), 0)
	if err != nil {
		t.Fatalf("PutObject empty: %v", err)
	}
	if emptyMeta.SizeBytes != 0 || emptyMeta.SHA256 != mustSHA256Hex(nil) {
		t.Fatalf("empty meta = %+v", emptyMeta)
	}
	if !strings.HasPrefix(emptyMeta.ETag, `"`) || !strings.HasSuffix(emptyMeta.ETag, `"`) {
		t.Fatalf("ETag not quoted: %q", emptyMeta.ETag)
	}
	diskEmpty, err := os.ReadFile(filepath.Join(root, "objects", "empty.bin"))
	if err != nil || len(diskEmpty) != 0 {
		t.Fatalf("empty object on disk: len=%d err=%v", len(diskEmpty), err)
	}
	rc, total, err := drv.OpenRange(ctx, "empty.bin", 0, 0)
	if err != nil {
		t.Fatalf("OpenRange empty: %v", err)
	}
	if total != 0 || readAllFrom(t, rc) != "" {
		t.Fatalf("empty range total=%d", total)
	}

	// Small object, full write, range reads, copy, delete.
	data := []byte("0123456789abcdef")
	meta, err := drv.PutObject(ctx, "dir/small.txt", "text/plain", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("PutObject small: %v", err)
	}
	if meta.StorageKey != "dir/small.txt" || meta.SizeBytes != int64(len(data)) || meta.SHA256 != mustSHA256Hex(data) {
		t.Fatalf("small meta = %+v", meta)
	}
	if _, err := os.Stat(filepath.Join(root, "objects", "dir", "small.txt")); err != nil {
		t.Fatalf("object file missing: %v", err)
	}
	localPath, ok := drv.LocalObjectPath("dir/small.txt")
	if !ok || !filepath.IsAbs(localPath) {
		t.Fatalf("LocalObjectPath(dir/small.txt) = (%q, %v), want absolute path", localPath, ok)
	}
	if gotBytes, err := os.ReadFile(localPath); err != nil || string(gotBytes) != string(data) {
		t.Fatalf("read LocalObjectPath = (%q, %v)", string(gotBytes), err)
	}
	if _, ok := drv.LocalObjectPath("dir"); ok {
		t.Fatal("LocalObjectPath should reject directory")
	}
	if _, ok := drv.LocalObjectPath("../escape.txt"); ok {
		t.Fatal("LocalObjectPath should reject path traversal")
	}
	if _, ok := drv.LocalObjectPath("does/not/exist.bin"); ok {
		t.Fatal("LocalObjectPath should reject missing file")
	}

	cases := []struct {
		name   string
		offset int64
		length int64
		want   string
	}{
		{name: "start", offset: 0, length: 4, want: "0123"},
		{name: "middle", offset: 4, length: 4, want: "4567"},
		{name: "end bounded", offset: 12, length: 100, want: "cdef"},
		{name: "to EOF", offset: 14, length: 0, want: "ef"},
		{name: "negative length to EOF", offset: 10, length: -5, want: "abcdef"},
		{name: "at EOF", offset: int64(len(data)), length: 0, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rc, totalSize, err := drv.OpenRange(ctx, "dir/small.txt", tc.offset, tc.length)
			if err != nil {
				t.Fatalf("OpenRange: %v", err)
			}
			if totalSize != int64(len(data)) {
				t.Fatalf("totalSize = %d, want %d", totalSize, len(data))
			}
			if got := readAllFrom(t, rc); got != tc.want {
				t.Fatalf("range = %q, want %q", got, tc.want)
			}
		})
	}
	if _, _, err := drv.OpenRange(ctx, "dir/small.txt", -1, 2); err == nil {
		t.Fatal("expected error for negative offset")
	}
	if _, _, err := drv.OpenRange(ctx, "dir/small.txt", int64(len(data))+1, 2); err == nil {
		t.Fatal("expected error for offset past EOF")
	}

	copyMeta, err := drv.CopyObject(ctx, "dir/small.txt", "copy/small-copy.txt")
	if err != nil {
		t.Fatalf("CopyObject: %v", err)
	}
	if copyMeta.StorageKey != "copy/small-copy.txt" || copyMeta.SizeBytes != int64(len(data)) || copyMeta.SHA256 != mustSHA256Hex(data) {
		t.Fatalf("copy meta = %+v", copyMeta)
	}
	rc, total, err = drv.OpenRange(ctx, "copy/small-copy.txt", 0, 0)
	if err != nil || total != int64(len(data)) {
		t.Fatalf("OpenRange copied total=%d err=%v", total, err)
	}
	if got := readAllFrom(t, rc); got != string(data) {
		t.Fatalf("copied content = %q", got)
	}
	if _, err := drv.CopyObject(ctx, "missing.txt", "copy/x.txt"); err == nil {
		t.Fatal("expected copy of missing source to fail")
	}

	if err := drv.DeleteObject(ctx, "dir/small.txt"); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if err := drv.DeleteObject(ctx, "dir/small.txt"); err != nil {
		t.Fatalf("DeleteObject idempotent: %v", err)
	}
	if _, _, err := drv.OpenRange(ctx, "dir/small.txt", 0, 1); err == nil {
		t.Fatal("expected deleted object OpenRange to fail")
	}
	if err := drv.DeleteObject(ctx, "copy/small-copy.txt"); err != nil {
		t.Fatalf("DeleteObject copy: %v", err)
	}
}

func TestLocalDriverMultipart(t *testing.T) {
	root := t.TempDir()
	drv := NewLocalDriver(root)
	ctx := context.Background()
	key := "uploads/big.dat"

	uploadID, err := drv.InitMultipart(ctx, key, "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart: %v", err)
	}
	if uploadID == "" {
		t.Fatal("empty upload id")
	}
	stageDir := filepath.Join(root, "tmp", uploadID)
	if info, err := os.Stat(stageDir); err != nil || !info.IsDir() {
		t.Fatalf("staging dir missing: %v", err)
	}
	secondID, err := drv.InitMultipart(ctx, key, "application/octet-stream")
	if err != nil || secondID == uploadID {
		t.Fatalf("second InitMultipart = (%q, %v)", secondID, err)
	}
	if err := drv.AbortMultipart(ctx, key, secondID); err != nil {
		t.Fatalf("AbortMultipart empty: %v", err)
	}

	part1 := []byte("hello ")
	part2 := []byte("multipart world!")

	// Upload part 2 before part 1 to verify out-of-order part uploads.
	etag2, sha2, n2, err := drv.PutPart(ctx, key, uploadID, 2, bytes.NewReader(part2), int64(len(part2)))
	if err != nil {
		t.Fatalf("PutPart 2: %v", err)
	}
	if sha2 != mustSHA256Hex(part2) || n2 != int64(len(part2)) || !strings.HasPrefix(etag2, `"`) {
		t.Fatalf("part 2 result etag=%q sha=%q n=%d", etag2, sha2, n2)
	}
	etag1, sha1, n1, err := drv.PutPart(ctx, key, uploadID, 1, bytes.NewReader(part1), int64(len(part1)))
	if err != nil {
		t.Fatalf("PutPart 1: %v", err)
	}
	if sha1 != mustSHA256Hex(part1) || n1 != int64(len(part1)) || !strings.HasPrefix(etag1, `"`) {
		t.Fatalf("part 1 result etag=%q sha=%q n=%d", etag1, sha1, n1)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "part-1")); err != nil {
		t.Fatalf("part-1 staging file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "part-2")); err != nil {
		t.Fatalf("part-2 staging file missing: %v", err)
	}
	if _, _, _, err := drv.PutPart(ctx, key, uploadID, 0, bytes.NewReader(part1), int64(len(part1))); err == nil {
		t.Fatal("expected partNo 0 to fail")
	}
	if _, _, _, err := drv.PutPart(ctx, key, uploadID, 3, bytes.NewReader(part1), int64(len(part1))); err != nil {
		t.Fatalf("unused part put: %v", err)
	}

	// Missing part must fail without deleting staging.
	if _, err := drv.CompleteMultipart(ctx, key, uploadID, []domain.CompletedPart{
		{PartNo: 1, ETag: etag1, SizeBytes: n1},
		{PartNo: 4, ETag: `"missing"`, SizeBytes: 1},
	}); err == nil {
		t.Fatal("expected completion with missing part to fail")
	}
	if _, err := os.Stat(stageDir); err != nil {
		t.Fatalf("staging dir should remain after failed completion: %v", err)
	}

	// Provide completion parts out of order as well; driver must concatenate ascending.
	meta, err := drv.CompleteMultipart(ctx, key, uploadID, []domain.CompletedPart{
		{PartNo: 2, ETag: etag2, SizeBytes: n2},
		{PartNo: 1, ETag: etag1, SizeBytes: n1},
	})
	if err != nil {
		t.Fatalf("CompleteMultipart: %v", err)
	}
	combined := append(append([]byte{}, part1...), part2...)
	if meta.StorageKey != key || meta.SizeBytes != int64(len(combined)) || meta.SHA256 != mustSHA256Hex(combined) {
		t.Fatalf("completed meta = %+v", meta)
	}
	if !strings.HasPrefix(meta.ETag, `"`) || !strings.HasSuffix(meta.ETag, `"`) {
		t.Fatalf("completed ETag not quoted: %q", meta.ETag)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("staging dir should be removed after completion, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "objects", "uploads", "big.dat")); err != nil {
		t.Fatalf("completed object missing: %v", err)
	}
	rc, total, err := drv.OpenRange(ctx, key, 0, 0)
	if err != nil {
		t.Fatalf("OpenRange completed: %v", err)
	}
	if total != int64(len(combined)) {
		t.Fatalf("completed total = %d, want %d", total, len(combined))
	}
	if got := readAllFrom(t, rc); got != string(combined) {
		t.Fatalf("completed content = %q", got)
	}

	// Abort removes staging and is idempotent.
	abortID, err := drv.InitMultipart(ctx, "uploads/aborted.dat", "text/plain")
	if err != nil {
		t.Fatalf("InitMultipart abort: %v", err)
	}
	if _, _, _, err := drv.PutPart(ctx, "uploads/aborted.dat", abortID, 1, bytes.NewReader(part1), int64(len(part1))); err != nil {
		t.Fatalf("PutPart abort: %v", err)
	}
	abortStage := filepath.Join(root, "tmp", abortID)
	if err := drv.AbortMultipart(ctx, "uploads/aborted.dat", abortID); err != nil {
		t.Fatalf("AbortMultipart: %v", err)
	}
	if _, err := os.Stat(abortStage); !os.IsNotExist(err) {
		t.Fatalf("abort staging dir still exists: %v", err)
	}
	if err := drv.AbortMultipart(ctx, "uploads/aborted.dat", abortID); err != nil {
		t.Fatalf("second AbortMultipart: %v", err)
	}
}

func TestLocalDriverPathTraversalRejected(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "storage-root")
	drv := NewLocalDriver(root)
	ctx := context.Background()

	badKeys := []string{
		"../escape.txt",
		"/abs.txt",
		"a/../../escape.txt",
		`..\escape.txt`,
		`C:\Windows\evil.txt`,
		"a/..",
		"",
	}
	for _, key := range badKeys {
		if _, err := drv.PutObject(ctx, key, "text/plain", strings.NewReader("x"), 1); err == nil {
			t.Fatalf("PutObject accepted traversal key %q", key)
		}
		if _, err := drv.InitMultipart(ctx, key, "text/plain"); err == nil {
			t.Fatalf("InitMultipart accepted traversal key %q", key)
		}
		if _, _, _, err := drv.PutPart(ctx, key, "valid-id", 1, strings.NewReader("x"), 1); err == nil {
			t.Fatalf("PutPart accepted traversal key %q", key)
		}
		if err := drv.DeleteObject(ctx, key); err == nil {
			t.Fatalf("DeleteObject accepted traversal key %q", key)
		}
	}

	if _, err := os.Stat(filepath.Join(parent, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("file escaped storage root: %v", err)
	}

	uploadID, err := drv.InitMultipart(ctx, "ok/file.txt", "text/plain")
	if err != nil {
		t.Fatalf("InitMultipart: %v", err)
	}
	for _, badID := range []string{"../outside", "a/b", `..\x`, "", ".", ".."} {
		if _, _, _, err := drv.PutPart(ctx, "ok/file.txt", badID, 1, strings.NewReader("x"), 1); err == nil {
			t.Fatalf("PutPart accepted traversal upload id %q", badID)
		}
		if err := drv.AbortMultipart(ctx, "ok/file.txt", badID); err == nil {
			t.Fatalf("AbortMultipart accepted traversal upload id %q", badID)
		}
	}
	if err := drv.AbortMultipart(ctx, "ok/file.txt", uploadID); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
}

// --- S3 mock server ---

type mockS3 struct {
	mu             sync.Mutex
	bucket         string
	objects        map[string][]byte
	uploads        map[string]map[int][]byte
	uploadSeq      int
	authHeaders    []string
	copySources    []string
	headBucketHits int
	objectPutHits  int
}

func newMockS3(bucket string) *mockS3 {
	return &mockS3{
		bucket:  bucket,
		objects: make(map[string][]byte),
		uploads: make(map[string]map[int][]byte),
	}
}

func (m *mockS3) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") || !strings.Contains(auth, "Credential=AKIAEXAMPLE/") ||
		!strings.Contains(auth, "/us-east-1/s3/aws4_request") {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<Error><Code>AccessDenied</Code><Message>bad auth</Message></Error>`))
		return false
	}
	if r.Header.Get("X-Amz-Date") == "" || len(r.Header.Get("X-Amz-Content-Sha256")) != 64 {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	m.mu.Lock()
	m.authHeaders = append(m.authHeaders, auth)
	m.mu.Unlock()
	return true
}

func (m *mockS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(w, r) {
		return
	}
	path := r.URL.Path
	if path == "/"+m.bucket || path == "/"+m.bucket+"/" {
		if r.Method == http.MethodHead {
			m.mu.Lock()
			m.headBucketHits++
			m.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
	}
	prefix := "/" + m.bucket + "/"
	if !strings.HasPrefix(path, prefix) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	key := strings.TrimPrefix(path, prefix)
	q := r.URL.Query()

	switch {
	case r.Method == http.MethodPost && q.Has("uploads"):
		body, _ := io.ReadAll(r.Body)
		if string(body) != "" || r.Header.Get("X-Amz-Content-Sha256") != emptyPayloadSHA256 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.uploadSeq++
		id := fmt.Sprintf("upload-%d", m.uploadSeq)
		m.uploads[id] = make(map[int][]byte)
		m.mu.Unlock()
		type initiateResult struct {
			XMLName  xml.Name `xml:"InitiateMultipartUploadResult"`
			Bucket   string   `xml:"Bucket"`
			Key      string   `xml:"Key"`
			UploadID string   `xml:"UploadId"`
		}
		out, _ := xml.Marshal(initiateResult{Bucket: m.bucket, Key: key, UploadID: id})
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)

	case r.Method == http.MethodPut && q.Get("uploadId") != "" && q.Get("partNumber") != "":
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Amz-Content-Sha256") != mustSHA256Hex(body) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		partNo, err := strconv.Atoi(q.Get("partNumber"))
		if err != nil || partNo < 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		uploadID := q.Get("uploadId")
		m.mu.Lock()
		parts, ok := m.uploads[uploadID]
		if !ok {
			m.mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<Error><Code>NoSuchUpload</Code><Message>missing</Message></Error>`))
			return
		}
		parts[partNo] = append([]byte(nil), body...)
		m.mu.Unlock()
		w.Header().Set("ETag", `"`+mustMD5Hex(body)+`"`)
		w.WriteHeader(http.StatusOK)

	case r.Method == http.MethodPost && q.Get("uploadId") != "":
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Amz-Content-Sha256") != mustSHA256Hex(body) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var req struct {
			Parts []struct {
				PartNumber int    `xml:"PartNumber"`
				ETag       string `xml:"ETag"`
			} `xml:"Part"`
		}
		if err := xml.Unmarshal(body, &req); err != nil || len(req.Parts) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		uploadID := q.Get("uploadId")
		m.mu.Lock()
		parts, ok := m.uploads[uploadID]
		if !ok {
			m.mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var combined []byte
		prev := 0
		for _, p := range req.Parts {
			if p.PartNumber <= prev {
				m.mu.Unlock()
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`<Error><Code>InvalidPartOrder</Code><Message>not ascending</Message></Error>`))
				return
			}
			prev = p.PartNumber
			data, found := parts[p.PartNumber]
			if !found {
				m.mu.Unlock()
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`<Error><Code>InvalidPart</Code><Message>missing part</Message></Error>`))
				return
			}
			combined = append(combined, data...)
		}
		etag := fmt.Sprintf(`"%s-%d"`, mustMD5Hex(combined), len(req.Parts))
		m.objects[key] = append([]byte(nil), combined...)
		delete(m.uploads, uploadID)
		m.mu.Unlock()
		type completeResult struct {
			XMLName xml.Name `xml:"CompleteMultipartUploadResult"`
			Key     string   `xml:"Key"`
			ETag    string   `xml:"ETag"`
		}
		out, _ := xml.Marshal(completeResult{Key: key, ETag: etag})
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)

	case r.Method == http.MethodDelete && q.Get("uploadId") != "":
		m.mu.Lock()
		delete(m.uploads, q.Get("uploadId"))
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "":
		srcHeader := r.Header.Get("X-Amz-Copy-Source")
		m.mu.Lock()
		m.copySources = append(m.copySources, srcHeader)
		srcKey := strings.TrimPrefix(srcHeader, "/"+m.bucket+"/")
		if unescaped, err := url.PathUnescape(srcKey); err == nil {
			srcKey = unescaped
		}
		src, ok := m.objects[srcKey]
		if !ok {
			delete(m.uploads, "")
			m.mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`))
			return
		}
		m.objects[key] = append([]byte(nil), src...)
		m.mu.Unlock()
		type copyResult struct {
			XMLName xml.Name `xml:"CopyObjectResult"`
			ETag    string   `xml:"ETag"`
		}
		out, _ := xml.Marshal(copyResult{ETag: `"copied-etag"`})
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)

	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Amz-Content-Sha256") != mustSHA256Hex(body) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.objects[key] = append([]byte(nil), body...)
		m.objectPutHits++
		m.mu.Unlock()
		w.Header().Set("ETag", `"`+mustMD5Hex(body)+`"`)
		w.WriteHeader(http.StatusOK)

	case r.Method == http.MethodGet:
		m.mu.Lock()
		obj, ok := m.objects[key]
		if !ok {
			m.mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`))
			return
		}
		data := append([]byte(nil), obj...)
		m.mu.Unlock()
		rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
		if rangeHeader == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		if r.Header.Get("X-Amz-Content-Sha256") != emptyPayloadSHA256 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		spec := strings.TrimPrefix(rangeHeader, "bytes=")
		bounds := strings.SplitN(spec, "-", 2)
		if len(bounds) != 2 {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start, err := strconv.Atoi(bounds[0])
		if err != nil || start < 0 || start >= len(data) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		end := len(data) - 1
		if bounds[1] != "" {
			end, err = strconv.Atoi(bounds[1])
			if err != nil {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			if end >= len(data) {
				end = len(data) - 1
			}
		}
		if end < start {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		partial := data[start : end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(partial)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(partial)

	case r.Method == http.MethodDelete:
		m.mu.Lock()
		delete(m.objects, key)
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (m *mockS3) object(key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), b...), true
}

func (m *mockS3) uploadCount(uploadID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.uploads[uploadID])
}

func (m *mockS3) authSnapshot() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.authHeaders...)
}

func TestS3Driver(t *testing.T) {
	ctx := context.Background()
	mock := newMockS3("test-bucket")
	srv := httptest.NewServer(mock)
	defer srv.Close()

	cfg := config.S3Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		Region:          "us-east-1",
		Bucket:          "test-bucket",
		Prefix:          "tenant/",
		AccessKeyID:     "AKIAEXAMPLE",
		SecretAccessKey: "secret-example-key",
		ForcePathStyle:  true,
	}
	drv := NewS3Driver(cfg, srv.Client())

	if got := drv.Kind(); got != "s3" {
		t.Fatalf("Kind = %q, want s3", got)
	}
	caps := drv.Capabilities()
	if !caps.Multipart || !caps.Range || !caps.Copy || !caps.Presign || !caps.StreamRead || !caps.Delete || !caps.Probe {
		t.Fatalf("unexpected s3 capabilities: %+v", caps)
	}

	// Probe (HEAD /{bucket}).
	if latency, err := drv.Probe(ctx); err != nil || latency < 0 {
		t.Fatalf("Probe = (%d, %v)", latency, err)
	}
	if mock.headBucketHits != 1 {
		t.Fatalf("headBucketHits = %d, want 1", mock.headBucketHits)
	}

	// Multipart lifecycle.
	key := "docs/object.bin"
	uploadID, err := drv.InitMultipart(ctx, key, "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart: %v", err)
	}
	if uploadID == "" {
		t.Fatal("empty upload id")
	}
	part1 := []byte("first-part-")
	part2 := []byte("second-part")
	etag1, sha1, n1, err := drv.PutPart(ctx, key, uploadID, 1, bytes.NewReader(part1), int64(len(part1)))
	if err != nil {
		t.Fatalf("PutPart 1: %v", err)
	}
	if sha1 != mustSHA256Hex(part1) || n1 != int64(len(part1)) || etag1 != `"`+mustMD5Hex(part1)+`"` {
		t.Fatalf("part1 etag=%q sha=%q n=%d", etag1, sha1, n1)
	}
	etag2, sha2, n2, err := drv.PutPart(ctx, key, uploadID, 2, bytes.NewReader(part2), int64(len(part2)))
	if err != nil {
		t.Fatalf("PutPart 2: %v", err)
	}
	if sha2 != mustSHA256Hex(part2) || n2 != int64(len(part2)) || etag2 != `"`+mustMD5Hex(part2)+`"` {
		t.Fatalf("part2 etag=%q sha=%q n=%d", etag2, sha2, n2)
	}
	if mock.uploadCount(uploadID) != 2 {
		t.Fatalf("upload parts = %d, want 2", mock.uploadCount(uploadID))
	}
	if _, err := drv.CompleteMultipart(ctx, key, uploadID, nil); err == nil {
		t.Fatal("expected empty parts completion to fail")
	}
	if _, err := drv.CompleteMultipart(ctx, key, uploadID, []domain.CompletedPart{{PartNo: 1, ETag: "", SizeBytes: n1}}); err == nil {
		t.Fatal("expected empty ETag completion to fail")
	}
	meta, err := drv.CompleteMultipart(ctx, key, uploadID, []domain.CompletedPart{
		{PartNo: 2, ETag: etag2, SizeBytes: n2},
		{PartNo: 1, ETag: etag1, SizeBytes: n1},
	})
	if err != nil {
		t.Fatalf("CompleteMultipart: %v", err)
	}
	combined := append(append([]byte{}, part1...), part2...)
	if meta.StorageKey != key || meta.SizeBytes != int64(len(combined)) {
		t.Fatalf("complete meta = %+v", meta)
	}
	wantETag := fmt.Sprintf(`"%s-2"`, mustMD5Hex(combined))
	if meta.ETag != wantETag {
		t.Fatalf("complete ETag = %q, want %q", meta.ETag, wantETag)
	}
	if got, ok := mock.object("tenant/" + key); !ok || string(got) != string(combined) {
		t.Fatalf("mock stored object = %q ok=%v", got, ok)
	}
	if mock.uploadCount(uploadID) != 0 {
		t.Fatalf("upload not cleared after complete")
	}

	// Abort multipart.
	abortID, err := drv.InitMultipart(ctx, "docs/aborted.bin", "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart abort: %v", err)
	}
	if _, _, _, err := drv.PutPart(ctx, "docs/aborted.bin", abortID, 1, bytes.NewReader(part1), int64(len(part1))); err != nil {
		t.Fatalf("PutPart abort: %v", err)
	}
	if mock.uploadCount(abortID) != 1 {
		t.Fatalf("abort upload parts = %d, want 1", mock.uploadCount(abortID))
	}
	if err := drv.AbortMultipart(ctx, "docs/aborted.bin", abortID); err != nil {
		t.Fatalf("AbortMultipart: %v", err)
	}
	if mock.uploadCount(abortID) != 0 {
		t.Fatalf("abort did not clear upload")
	}
	if err := drv.AbortMultipart(ctx, "docs/aborted.bin", abortID); err != nil {
		t.Fatalf("AbortMultipart idempotent: %v", err)
	}

	// PutObject, zero-byte PutObject, OpenRange, CopyObject, DeleteObject.
	rangeData := []byte("0123456789")
	putMeta, err := drv.PutObject(ctx, "range/data.bin", "application/octet-stream", bytes.NewReader(rangeData), int64(len(rangeData)))
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if putMeta.SHA256 != mustSHA256Hex(rangeData) || putMeta.SizeBytes != int64(len(rangeData)) ||
		putMeta.ETag != `"`+mustMD5Hex(rangeData)+`"` {
		t.Fatalf("PutObject meta = %+v", putMeta)
	}
	if _, err := drv.PutObject(ctx, "range/empty.bin", "application/octet-stream", bytes.NewReader(nil), 0); err != nil {
		t.Fatalf("PutObject empty: %v", err)
	}
	if got, ok := mock.object("tenant/range/empty.bin"); !ok || len(got) != 0 {
		t.Fatalf("empty S3 object missing/len=%d ok=%v", len(got), ok)
	}
	emptyRC, emptyTotal, emptyErr := drv.OpenRange(ctx, "range/empty.bin", 0, 0)
	if emptyErr != nil || emptyTotal != 0 || readAllFrom(t, emptyRC) != "" {
		t.Fatalf("OpenRange empty object = total %d err %v", emptyTotal, emptyErr)
	}

	rangeCases := []struct {
		name   string
		offset int64
		length int64
		want   string
	}{
		{name: "start", offset: 0, length: 4, want: "0123"},
		{name: "middle", offset: 2, length: 4, want: "2345"},
		{name: "end", offset: 7, length: 100, want: "789"},
		{name: "to EOF", offset: 2, length: 0, want: "23456789"},
		{name: "negative length to EOF", offset: 5, length: -1, want: "56789"},
	}
	for _, tc := range rangeCases {
		t.Run("range-"+tc.name, func(t *testing.T) {
			rc, totalSize, err := drv.OpenRange(ctx, "range/data.bin", tc.offset, tc.length)
			if err != nil {
				t.Fatalf("OpenRange: %v", err)
			}
			if totalSize != int64(len(rangeData)) {
				t.Fatalf("totalSize = %d, want %d", totalSize, len(rangeData))
			}
			if got := readAllFrom(t, rc); got != tc.want {
				t.Fatalf("range = %q, want %q", got, tc.want)
			}
		})
	}
	if _, _, err := drv.OpenRange(ctx, "range/data.bin", 50, 5); err == nil {
		t.Fatal("expected out-of-range request to fail")
	}

	copyMeta, err := drv.CopyObject(ctx, "range/data.bin", "range/copied.bin")
	if err != nil {
		t.Fatalf("CopyObject: %v", err)
	}
	if copyMeta.StorageKey != "range/copied.bin" || copyMeta.ETag != `"copied-etag"` {
		t.Fatalf("copy meta = %+v", copyMeta)
	}
	if got, ok := mock.object("tenant/range/copied.bin"); !ok || string(got) != string(rangeData) {
		t.Fatalf("copied object = %q ok=%v", got, ok)
	}
	if len(mock.copySources) != 1 || mock.copySources[0] != "/test-bucket/tenant/range/data.bin" {
		t.Fatalf("copy source headers = %v", mock.copySources)
	}
	rc, total, err := drv.OpenRange(ctx, "range/copied.bin", 0, 0)
	if err != nil || total != int64(len(rangeData)) {
		t.Fatalf("OpenRange copied total=%d err=%v", total, err)
	}
	if got := readAllFrom(t, rc); got != string(rangeData) {
		t.Fatalf("copied content = %q", got)
	}

	if err := drv.DeleteObject(ctx, "range/copied.bin"); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if _, ok := mock.object("tenant/range/copied.bin"); ok {
		t.Fatal("object still present after delete")
	}
	if err := drv.DeleteObject(ctx, "range/copied.bin"); err != nil {
		t.Fatalf("DeleteObject idempotent: %v", err)
	}

	// Presigned GET URLs.
	presigned, err := drv.PresignGet(ctx, "range/data.bin", 10*time.Second)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	pu, err := url.Parse(presigned)
	if err != nil {
		t.Fatalf("parse presigned URL: %v", err)
	}
	if pu.Host != strings.TrimPrefix(srv.URL, "http://") || pu.Path != "/test-bucket/tenant/range/data.bin" {
		t.Fatalf("presigned host/path = %q %q", pu.Host, pu.Path)
	}
	pq := pu.Query()
	if pq.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" {
		t.Fatalf("algorithm = %q", pq.Get("X-Amz-Algorithm"))
	}
	cred := pq.Get("X-Amz-Credential")
	if !strings.HasPrefix(cred, "AKIAEXAMPLE/") || !strings.HasSuffix(cred, "/us-east-1/s3/aws4_request") {
		t.Fatalf("credential = %q", cred)
	}
	if len(pq.Get("X-Amz-Date")) != 16 || pq.Get("X-Amz-Expires") != "60" || pq.Get("X-Amz-SignedHeaders") != "host" {
		t.Fatalf("presigned query = %v", pq)
	}
	if sig := pq.Get("X-Amz-Signature"); len(sig) != 64 {
		t.Fatalf("signature = %q", sig)
	}
	presignedMax, err := drv.PresignGet(ctx, "range/data.bin", 10*time.Hour)
	if err != nil {
		t.Fatalf("PresignGet max: %v", err)
	}
	puMax, _ := url.Parse(presignedMax)
	if got := puMax.Query().Get("X-Amz-Expires"); got != "3600" {
		t.Fatalf("max expires = %q, want 3600", got)
	}
	if _, err := drv.PresignGet(ctx, "range/data.bin", 0); err == nil {
		t.Fatal("expected zero PresignGet TTL to fail")
	}
	if _, err := drv.PresignGet(ctx, "range/data.bin", -time.Second); err == nil {
		t.Fatal("expected negative PresignGet TTL to fail")
	}
	presignedMid, err := drv.PresignGet(ctx, "range/data.bin", 90*time.Second)
	if err != nil {
		t.Fatalf("PresignGet mid: %v", err)
	}
	puMid, _ := url.Parse(presignedMid)
	if got := puMid.Query().Get("X-Amz-Expires"); got != "90" {
		t.Fatalf("mid expires = %q, want 90", got)
	}

	// Virtual-hosted style URL construction.
	vcfg := cfg
	vcfg.ForcePathStyle = false
	vdrv := NewS3Driver(vcfg, srv.Client())
	vpresigned, err := vdrv.PresignGet(ctx, "range/data.bin", time.Minute)
	if err != nil {
		t.Fatalf("virtual PresignGet: %v", err)
	}
	vu, err := url.Parse(vpresigned)
	if err != nil {
		t.Fatalf("parse virtual presigned URL: %v", err)
	}
	endpointHost := strings.TrimPrefix(srv.URL, "http://")
	if vu.Host != "test-bucket."+endpointHost || vu.Path != "/tenant/range/data.bin" {
		t.Fatalf("virtual presigned host/path = %q %q", vu.Host, vu.Path)
	}

	// Every captured Authorization header must be a well-formed SigV4 header.
	auths := mock.authSnapshot()
	if len(auths) == 0 {
		t.Fatal("no Authorization headers captured")
	}
	for _, auth := range auths {
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/") ||
			!strings.Contains(auth, "SignedHeaders=") || !strings.Contains(auth, "Signature=") {
			t.Fatalf("malformed Authorization header: %q", auth)
		}
	}
}

// --- Registry tests ---

type fakeAuthService struct {
	authCalls int
	csrfCalls int
}

func (f *fakeAuthService) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.authCalls++
		next.ServeHTTP(w, r)
	})
}

func (f *fakeAuthService) OptionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
	})
}

func (f *fakeAuthService) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler { return next }
}

func (f *fakeAuthService) RequireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.csrfCalls++
		next.ServeHTTP(w, r)
	})
}

func (f *fakeAuthService) VerifyRecentAuth(p *domain.Principal, maxAge time.Duration) bool {
	return true
}

func (f *fakeAuthService) CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error) {
	return "", "", nil
}

func (f *fakeAuthService) GetUserByID(ctx context.Context, userID string) (*domain.User, *domain.APIError) {
	return nil, nil
}

func (f *fakeAuthService) ReserveQuota(ctx context.Context, userID, operationID string, bytes int64) *domain.APIError {
	return nil
}

func (f *fakeAuthService) CommitQuota(ctx context.Context, userID, operationID string, actualBytes int64) *domain.APIError {
	return nil
}

func (f *fakeAuthService) ReleaseQuota(ctx context.Context, userID, operationID string) *domain.APIError {
	return nil
}

func (f *fakeAuthService) AdjustUsedQuota(ctx context.Context, userID string, deltaBytes int64) *domain.APIError {
	return nil
}

func TestRegistryPoliciesAndDrivers(t *testing.T) {
	ctx := context.Background()
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	cfg.DatabaseURL = ":memory:"
	cfg.AdminPasswordExplicit = true
	cfg.S3 = config.S3Config{Region: "auto", Prefix: "meowpan/", ForcePathStyle: true}
	cfg.MaxUploadBytes = 1024 * 1024 * 1024

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = database.Close() }()
	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}

	now := domain.NowUTC()
	nodes := []struct {
		id      string
		policy  string
		size    int64
		deleted any
	}{
		{id: "node-1", policy: "pol-local", size: 100, deleted: nil},
		{id: "node-2", policy: "pol-local", size: 250, deleted: nil},
		{id: "node-3", policy: "pol-local", size: 999, deleted: "2026-12-01T00:00:00Z"},
		{id: "node-4", policy: "pol-s3", size: 50, deleted: nil},
	}
	for _, n := range nodes {
		_, err := database.Exec(ctx, `
			INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, policy_id, size_bytes, deleted_at, created_at, updated_at)
			VALUES (?, 'space-1', 'usr-admin', 'root', ?, ?, 'file', 'doc', ?, ?, ?, ?, ?)
		`, n.id, n.id, strings.ToLower(n.id), n.policy, n.size, n.deleted, now, now)
		if err != nil {
			t.Fatalf("insert node %s: %v", n.id, err)
		}
	}

	reg := NewRegistry(database, cfg)

	policies, apiErr := reg.ListPolicies(ctx)
	if apiErr != nil {
		t.Fatalf("ListPolicies: %v", apiErr)
	}
	if len(policies) != 2 {
		t.Fatalf("policies len = %d, want 2", len(policies))
	}
	byID := map[string]domain.StoragePolicyInfo{}
	for _, p := range policies {
		byID[p.ID] = p
	}
	local, ok := byID["pol-local"]
	if !ok {
		t.Fatal("pol-local missing from ListPolicies")
	}
	if !local.IsDefault || !local.Enabled || local.Driver != "local" {
		t.Fatalf("local policy flags = %+v", local)
	}
	if local.QuotaUsedBytes != "350" {
		t.Fatalf("local quota_used = %q, want 350", local.QuotaUsedBytes)
	}
	if local.QuotaTotalBytes != domain.FormatBytesString(500*1024*1024*1024) ||
		local.MaxFileSizeBytes != domain.FormatBytesString(cfg.MaxUploadBytes) {
		t.Fatalf("local quota/max fields = %+v", local)
	}
	if !local.Capabilities["multipart"] || !local.Capabilities["range"] || !local.Capabilities["copy"] ||
		local.Capabilities["presign"] || !local.Capabilities["stream_read"] || !local.Capabilities["delete"] || !local.Capabilities["probe"] {
		t.Fatalf("local capabilities = %+v", local.Capabilities)
	}
	s3Policy, ok := byID["pol-s3"]
	if !ok {
		t.Fatal("pol-s3 missing from ListPolicies")
	}
	if s3Policy.QuotaUsedBytes != "50" || s3Policy.IsDefault || s3Policy.Enabled {
		t.Fatalf("s3 policy = %+v", s3Policy)
	}
	if !s3Policy.Capabilities["presign"] {
		t.Fatalf("s3 capabilities = %+v", s3Policy.Capabilities)
	}

	// Enabled local driver resolves and stores under <DataDir>/objects.
	localDrv, localInfo, apiErr := reg.DriverForPolicy(ctx, "pol-local")
	if apiErr != nil {
		t.Fatalf("DriverForPolicy pol-local: %v", apiErr)
	}
	if localDrv == nil || localDrv.Kind() != "local" || localInfo == nil || localInfo.ID != "pol-local" || !localInfo.Enabled {
		t.Fatalf("local driver/info = %v %+v", localDrv, localInfo)
	}
	if _, err := localDrv.PutObject(ctx, "registry-check.txt", "text/plain", strings.NewReader("ok"), 2); err != nil {
		t.Fatalf("put through registry local driver: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(cfg.DataDir, "objects", "registry-check.txt")); err != nil || string(data) != "ok" {
		t.Fatalf("registry local object file = %q err=%v", data, err)
	}
	if _, _, apiErr := reg.DriverForPolicy(ctx, "pol-local"); apiErr != nil {
		t.Fatalf("DriverForPolicy local second call: %v", apiErr)
	}

	// Disabled S3 policy returns storage unavailable.
	if drv, info, apiErr := reg.DriverForPolicy(ctx, "pol-s3"); apiErr == nil || apiErr.HTTPStatus != http.StatusServiceUnavailable || apiErr.Code != domain.CodeStorageUnavailable || drv != nil || info != nil {
		t.Fatalf("DriverForPolicy disabled s3 = (%v, %v, %v)", drv, info, apiErr)
	}
	if _, _, apiErr := reg.DriverForPolicy(ctx, "does-not-exist"); apiErr == nil || apiErr.HTTPStatus != http.StatusNotFound || apiErr.Code != domain.CodeResourceNotFound {
		t.Fatalf("DriverForPolicy missing = %v", apiErr)
	}

	// Custom local policy uses its configured endpoint directory.
	customRoot := t.TempDir()
	_, err = database.Exec(ctx, `
		INSERT INTO storage_policies (id, name, label, driver, region, endpoint, bucket, prefix, secret_ref, max_file_size_bytes, allowed_mime_types, capabilities_json, is_default, enabled, quota_total_bytes, created_at, updated_at)
		VALUES ('pol-local-custom', '自定义本地', '自定义本地存储', 'local', 'local', ?, '', '', '', ?, '[]', '{"multipart":true,"range":true,"copy":true,"presign":false,"stream_read":true,"delete":true,"probe":true}', 0, 1, ?, ?, ?)
	`, filepath.Join(customRoot, "objects"), int64(1024), int64(4096), now, now)
	if err != nil {
		t.Fatalf("insert custom local policy: %v", err)
	}
	customDrv, _, apiErr := reg.DriverForPolicy(ctx, "pol-local-custom")
	if apiErr != nil {
		t.Fatalf("DriverForPolicy custom local: %v", apiErr)
	}
	if _, err := customDrv.PutObject(ctx, "custom.txt", "text/plain", strings.NewReader("custom"), 6); err != nil {
		t.Fatalf("put custom local: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(customRoot, "objects", "custom.txt")); err != nil || string(data) != "custom" {
		t.Fatalf("custom local object = %q err=%v", data, err)
	}

	// Probe enabled local and disabled S3.
	probeLocal, apiErr := reg.ProbePolicy(ctx, "pol-local")
	if apiErr != nil || probeLocal == nil || !probeLocal.Healthy || probeLocal.PolicyID != "pol-local" ||
		probeLocal.Driver != "local" || probeLocal.CheckedAt == "" || probeLocal.LatencyMs < 0 {
		t.Fatalf("ProbePolicy local = (%+v, %v)", probeLocal, apiErr)
	}
	probeS3, apiErr := reg.ProbePolicy(ctx, "pol-s3")
	if apiErr != nil || probeS3 == nil || probeS3.Healthy || probeS3.Message != "存储策略已停用" ||
		probeS3.PolicyID != "pol-s3" || probeS3.Driver != "s3" || probeS3.CheckedAt == "" {
		t.Fatalf("ProbePolicy disabled s3 = (%+v, %v)", probeS3, apiErr)
	}
	if probeMissing, apiErr := reg.ProbePolicy(ctx, "missing-policy"); apiErr == nil || probeMissing != nil ||
		apiErr.HTTPStatus != http.StatusNotFound || apiErr.Code != domain.CodeResourceNotFound {
		t.Fatalf("ProbePolicy missing = (%+v, %v)", probeMissing, apiErr)
	}

	// Enabled S3 policy picks up credentials via secret_ref env lookup.
	t.Setenv("MEOWPAN_TEST_S3_CREDS", `{"access_key_id":"ENVKEY","secret_access_key":"ENVSECRET"}`)
	_, err = database.Exec(ctx, `
		UPDATE storage_policies
		SET enabled = 1, endpoint = 'http://127.0.0.1:9000', bucket = 'env-bucket', region = 'us-east-1', prefix = 'env/', secret_ref = 'env:MEOWPAN_TEST_S3_CREDS'
		WHERE id = 'pol-s3'
	`)
	if err != nil {
		t.Fatalf("enable s3 policy: %v", err)
	}
	cfg.S3.AccessKeyID = "CFGKEY"
	cfg.S3.SecretAccessKey = "CFGSECRET"
	s3Drv, s3Info, apiErr := reg.DriverForPolicy(ctx, "pol-s3")
	if apiErr != nil {
		t.Fatalf("DriverForPolicy enabled s3: %v", apiErr)
	}
	s3Concrete, ok := s3Drv.(*S3Driver)
	if !ok || s3Drv.Kind() != "s3" {
		t.Fatalf("enabled s3 driver type = %T", s3Drv)
	}
	if s3Info == nil || !s3Info.Enabled || s3Info.Endpoint != "http://127.0.0.1:9000" || s3Info.Bucket != "env-bucket" {
		t.Fatalf("s3 policy info = %+v", s3Info)
	}
	if s3Concrete.cfg.AccessKeyID != "ENVKEY" || s3Concrete.cfg.SecretAccessKey != "ENVSECRET" {
		t.Fatalf("s3 env credentials = %q/%q", s3Concrete.cfg.AccessKeyID, s3Concrete.cfg.SecretAccessKey)
	}
	if s3Concrete.cfg.Endpoint != "http://127.0.0.1:9000" || s3Concrete.cfg.Bucket != "env-bucket" ||
		s3Concrete.cfg.Region != "us-east-1" || s3Concrete.cfg.Prefix != "env/" {
		t.Fatalf("s3 config from policy = %+v", s3Concrete.cfg)
	}

	// Enabled but unreachable S3 policy reports unhealthy without an API error.
	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()
	_, err = database.Exec(ctx, `UPDATE storage_policies SET endpoint = ? WHERE id = 'pol-s3'`, closedURL)
	if err != nil {
		t.Fatalf("update s3 endpoint: %v", err)
	}
	unreachable, apiErr := reg.ProbePolicy(ctx, "pol-s3")
	if apiErr != nil || unreachable == nil || unreachable.Healthy || unreachable.Message != "对象存储连接失败" {
		t.Fatalf("ProbePolicy unreachable s3 = (%+v, %v)", unreachable, apiErr)
	}
	if strings.Contains(unreachable.Message, "127.0.0.1") || strings.Contains(unreachable.Message, "http") {
		t.Fatalf("ProbePolicy leaked endpoint details: %q", unreachable.Message)
	}

	// HTTP routes with auth middleware.
	auth := &fakeAuthService{}
	mux := http.NewServeMux()
	reg.RegisterRoutes(mux, auth)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/policies", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /policies status = %d body=%s", rec.Code, rec.Body.String())
	}
	if auth.authCalls != 1 || auth.csrfCalls != 0 {
		t.Fatalf("GET middleware calls auth=%d csrf=%d", auth.authCalls, auth.csrfCalls)
	}
	var listEnv struct {
		Data      []domain.StoragePolicyInfo `json:"data"`
		RequestID string                     `json:"request_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listEnv); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(listEnv.Data) < 2 {
		t.Fatalf("GET /policies data len = %d", len(listEnv.Data))
	}
	if _, ok := rec.Header()["X-Request-Id"]; !ok {
		t.Fatal("missing X-Request-Id header")
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/policies/pol-local/probe", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST probe status = %d body=%s", rec.Code, rec.Body.String())
	}
	if auth.authCalls != 2 || auth.csrfCalls != 1 {
		t.Fatalf("POST middleware calls auth=%d csrf=%d", auth.authCalls, auth.csrfCalls)
	}
	var probeEnv struct {
		Data domain.ProbeResult `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probeEnv); err != nil {
		t.Fatalf("decode probe response: %v", err)
	}
	if !probeEnv.Data.Healthy || probeEnv.Data.PolicyID != "pol-local" {
		t.Fatalf("POST probe data = %+v", probeEnv.Data)
	}

	_, err = database.Exec(ctx, `UPDATE storage_policies SET enabled = 0 WHERE id = 'pol-s3'`)
	if err != nil {
		t.Fatalf("disable s3 policy: %v", err)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/policies/pol-s3/probe", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST disabled probe status = %d body=%s", rec.Code, rec.Body.String())
	}
	probeEnv = struct {
		Data domain.ProbeResult `json:"data"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &probeEnv); err != nil {
		t.Fatalf("decode disabled probe response: %v", err)
	}
	if probeEnv.Data.Healthy || probeEnv.Data.Message != "存储策略已停用" {
		t.Fatalf("POST disabled probe data = %+v", probeEnv.Data)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/policies/missing/probe", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST missing probe status = %d body=%s", rec.Code, rec.Body.String())
	}
	var errEnv struct {
		Error *domain.APIError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if errEnv.Error == nil || errEnv.Error.Code != domain.CodeResourceNotFound {
		t.Fatalf("POST missing probe error = %+v", errEnv.Error)
	}
}

// --- Cloudreve 16-driver matrix tests ---

func writeMockRange(w http.ResponseWriter, r *http.Request, data []byte) {
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	if rangeHeader == "" {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	spec := strings.TrimPrefix(rangeHeader, "bytes=")
	bounds := strings.SplitN(spec, "-", 2)
	if len(bounds) != 2 {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	start, err := strconv.Atoi(bounds[0])
	if err != nil || start < 0 || start >= len(data) {
		if len(data) == 0 && start == 0 {
			w.Header().Set("Content-Range", "bytes */0")
		}
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	end := len(data) - 1
	if bounds[1] != "" {
		end, err = strconv.Atoi(bounds[1])
		if err != nil {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if end >= len(data) {
			end = len(data) - 1
		}
	}
	if end < start {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	partial := data[start : end+1]
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
	w.Header().Set("Content-Length", strconv.Itoa(len(partial)))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(partial)
}

func TestDriverCatalogHasAllSixteenDrivers(t *testing.T) {
	catalog := DriverCatalog()
	if len(catalog) != 16 {
		t.Fatalf("DriverCatalog len = %d, want 16", len(catalog))
	}
	byDriver := map[string]DriverCatalogItem{}
	for _, item := range catalog {
		if item.SetupGuide == "" || item.Driver == "" || item.Name == "" || item.Description == "" || item.Category == "" {
			t.Fatalf("incomplete catalog item: %+v", item)
		}
		if len(item.Fields) == 0 || len(item.Capabilities) == 0 {
			t.Fatalf("catalog item missing fields/capabilities: %+v", item)
		}
		byDriver[item.Driver] = item
	}
	want := []string{"local", "s3", "oss", "cos", "obs", "r2", "b2", "qiniu", "upyun", "remote", "webdav", "onedrive", "google_drive", "dropbox", "box", "yandex_disk"}
	for _, driver := range want {
		item, ok := byDriver[driver]
		if !ok {
			t.Fatalf("catalog missing driver %q", driver)
		}
		if !IsSupportedDriver(driver) {
			t.Fatalf("IsSupportedDriver(%q) = false", driver)
		}
		switch item.Category {
		case DriverCategoryLocal, DriverCategoryS3Compatible, DriverCategoryCloudNative:
		default:
			t.Fatalf("driver %s has invalid category %q", driver, item.Category)
		}
	}
	if IsSupportedDriver("bogus") {
		t.Fatal("bogus driver reported supported")
	}
	if byDriver["local"].Category != DriverCategoryLocal || byDriver["remote"].Category != DriverCategoryRemote ||
		byDriver["webdav"].Category != DriverCategoryCloudNative || byDriver["oss"].Category != DriverCategoryS3Compatible {
		t.Fatalf("unexpected categories: %+v", byDriver)
	}
	if byDriver["s3"].OCIHint == "" || !strings.Contains(strings.ToLower(byDriver["s3"].OCIHint), "oraclecloud") {
		t.Fatalf("s3 oci_hint missing: %q", byDriver["s3"].OCIHint)
	}
}

func TestRegistryResolvesPresetsAndNativeDrivers(t *testing.T) {
	ctx := context.Background()
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	cfg.DatabaseURL = ":memory:"
	cfg.S3 = config.S3Config{}
	cfg.MaxUploadBytes = 1 << 30
	cfg.MasterKeys = map[string][]byte{"v1": bytes.Repeat([]byte{9}, 32)}
	cfg.ActiveKeyVer = "v1"

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = database.Close() }()
	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}
	now := domain.NowUTC()
	insertPolicy := func(id, driver, region, endpoint, bucket, prefix, secretRef, optionsJSON string) {
		t.Helper()
		_, err := database.Exec(ctx, `
			INSERT INTO storage_policies (id, name, label, driver, region, endpoint, bucket, prefix, secret_ref,
				max_file_size_bytes, allowed_mime_types, capabilities_json, options_json, is_default, enabled, quota_total_bytes, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', '{}', ?, 0, 1, ?, ?, ?)
		`, id, id+"-name", id+"-label", driver, region, endpoint, bucket, prefix, secretRef, int64(1<<30), optionsJSON, int64(1<<30), now, now)
		if err != nil {
			t.Fatalf("insert policy %s: %v", id, err)
		}
	}

	insertPolicy("pol-oss", "oss", "cn-hangzhou", "", "oss-bucket", "oss/", "", `{"access_key":"OSS_AK","secret_key":"OSS_SK"}`)
	insertPolicy("pol-cos", "cos", "ap-guangzhou", "", "cos-bucket", "cos/", "", `{}`)
	insertPolicy("pol-obs", "obs", "cn-north-4", "", "obs-bucket", "obs/", "", `{}`)
	insertPolicy("pol-r2", "r2", "", "", "r2-bucket", "r2/", "", `{"account_id":"acc123","access_key":"R2_AK","secret_key":"R2_SK"}`)
	insertPolicy("pol-b2", "b2", "us-west-004", "", "b2-bucket", "b2/", "", `{}`)
	insertPolicy("pol-qiniu", "qiniu", "cn-east-1", "", "qiniu-bucket", "qiniu/", "", `{}`)
	insertPolicy("pol-oss-enc", "oss", "cn-hangzhou", "", "enc-bucket", "enc/", "", func() string {
		raw, _ := json.Marshal(EncryptOptionSecrets(map[string]any{
			"force_path_style": true,
			"access_key":       "ENC_AK",
			"secret_key":       "ENC_SK",
		}, cfg))
		return string(raw)
	}())

	t.Setenv("TEST_POL_UPYUN_OPERATOR", "upop")
	t.Setenv("TEST_POL_UPYUN_PASSWORD", "uppass")
	insertPolicy("pol-upyun", "upyun", "", "http://127.0.0.1:1", "up-bucket", "up/", "env:TEST_POL_UPYUN", `{}`)

	t.Setenv("TEST_POL_REMOTE_ACCESS_KEY", "rmak")
	t.Setenv("TEST_POL_REMOTE_SECRET_KEY", "rmsk")
	insertPolicy("pol-remote", "remote", "", "http://127.0.0.1:1", "", "rm/", "env:TEST_POL_REMOTE", `{}`)

	insertPolicy("pol-webdav", "webdav", "", "http://127.0.0.1:1/dav", "root", "dav/", "", `{"username":"davuser","password":"davpass","token":"davtok"}`)
	insertPolicy("pol-onedrive", "onedrive", "", "http://127.0.0.1:1/v1.0", "", "od/", "", `{"access_token":"ODTOKEN","drive_id":"drive-9"}`)

	reg := NewRegistry(database, cfg)

	presetChecks := []struct {
		id        string
		driver    string
		endpoint  string
		region    string
		pathStyle bool
		accessKey string
		secretKey string
	}{
		{id: "pol-oss", driver: "oss", endpoint: "https://oss-cn-hangzhou.aliyuncs.com", region: "cn-hangzhou", pathStyle: false, accessKey: "OSS_AK", secretKey: "OSS_SK"},
		{id: "pol-cos", driver: "cos", endpoint: "https://cos.ap-guangzhou.myqcloud.com", region: "ap-guangzhou", pathStyle: false},
		{id: "pol-obs", driver: "obs", endpoint: "https://obs.cn-north-4.myhuaweicloud.com", region: "cn-north-4", pathStyle: false},
		{id: "pol-r2", driver: "r2", endpoint: "https://acc123.r2.cloudflarestorage.com", region: "auto", pathStyle: true, accessKey: "R2_AK", secretKey: "R2_SK"},
		{id: "pol-b2", driver: "b2", endpoint: "https://s3.us-west-004.backblazeb2.com", region: "us-west-004", pathStyle: false},
		{id: "pol-qiniu", driver: "qiniu", endpoint: "https://s3-cn-east-1.qiniucs.com", region: "cn-east-1", pathStyle: false},
		{id: "pol-oss-enc", driver: "oss", endpoint: "https://oss-cn-hangzhou.aliyuncs.com", region: "cn-hangzhou", pathStyle: true, accessKey: "ENC_AK", secretKey: "ENC_SK"},
	}
	for _, tc := range presetChecks {
		drv, info, apiErr := reg.DriverForPolicy(ctx, tc.id)
		if apiErr != nil {
			t.Fatalf("DriverForPolicy %s: %v", tc.id, apiErr)
		}
		s3drv, ok := drv.(*S3Driver)
		if !ok || drv.Kind() != tc.driver {
			t.Fatalf("driver %s type=%T kind=%q", tc.id, drv, drv.Kind())
		}
		if s3drv.cfg.Endpoint != tc.endpoint || s3drv.cfg.Region != tc.region || s3drv.cfg.ForcePathStyle != tc.pathStyle {
			t.Fatalf("preset %s cfg = %+v", tc.id, s3drv.cfg)
		}
		if tc.accessKey != "" && (s3drv.cfg.AccessKeyID != tc.accessKey || s3drv.cfg.SecretAccessKey != tc.secretKey) {
			t.Fatalf("preset %s credentials = %q/%q", tc.id, s3drv.cfg.AccessKeyID, s3drv.cfg.SecretAccessKey)
		}
		if info == nil || info.Prefix == "" {
			t.Fatalf("preset %s info = %+v", tc.id, info)
		}
		if info.Options != nil {
			if _, ok := info.Options["access_key"]; ok {
				t.Fatalf("preset %s leaked access_key", tc.id)
			}
			if _, ok := info.Options["secret_key"]; ok {
				t.Fatalf("preset %s leaked secret_key", tc.id)
			}
		}
	}

	// Encrypted option secrets must not appear in ListPolicies or JSON output.
	policies, apiErr := reg.ListPolicies(ctx)
	if apiErr != nil {
		t.Fatalf("ListPolicies: %v", apiErr)
	}
	var ossInfo *domain.StoragePolicyInfo
	for i := range policies {
		if policies[i].ID == "pol-oss" {
			ossInfo = &policies[i]
		}
		if policies[i].ID == "pol-oss-enc" {
			raw, _ := json.Marshal(policies[i])
			if strings.Contains(string(raw), "ENC_AK") || strings.Contains(string(raw), "ENC_SK") || strings.Contains(string(raw), "access_key") {
				t.Fatalf("encrypted policy info leaked secrets: %s", raw)
			}
			if v, ok := policies[i].Options["force_path_style"]; !ok || v != true {
				t.Fatalf("encrypted policy non-secret option missing: %+v", policies[i].Options)
			}
		}
	}
	if ossInfo == nil {
		t.Fatal("pol-oss missing from ListPolicies")
	}
	if ossInfo.Prefix != "oss/" {
		t.Fatalf("pol-oss prefix = %q", ossInfo.Prefix)
	}
	rawOSS, _ := json.Marshal(ossInfo)
	if strings.Contains(string(rawOSS), "OSS_AK") || strings.Contains(string(rawOSS), "OSS_SK") {
		t.Fatalf("ListPolicies leaked secret values: %s", rawOSS)
	}

	// Native drivers resolve with credentials from env secret_ref / options_json.
	upDrv, _, apiErr := reg.DriverForPolicy(ctx, "pol-upyun")
	if apiErr != nil {
		t.Fatalf("pol-upyun: %v", apiErr)
	}
	up, ok := upDrv.(*UpyunDriver)
	if !ok || up.Kind() != "upyun" || up.cfg.Operator != "upop" || up.cfg.Password != "uppass" || up.cfg.Bucket != "up-bucket" || up.prefix != "up/" {
		t.Fatalf("upyun driver = %T %+v", upDrv, up)
	}
	rmDrv, _, apiErr := reg.DriverForPolicy(ctx, "pol-remote")
	if apiErr != nil {
		t.Fatalf("pol-remote: %v", apiErr)
	}
	rm, ok := rmDrv.(*RemoteDriver)
	if !ok || rm.Kind() != "remote" || rm.cfg.AccessKey != "rmak" || rm.cfg.SecretKey != "rmsk" || rm.prefix != "rm/" {
		t.Fatalf("remote driver = %T %+v", rmDrv, rm)
	}
	wdDrv, _, apiErr := reg.DriverForPolicy(ctx, "pol-webdav")
	if apiErr != nil {
		t.Fatalf("pol-webdav: %v", apiErr)
	}
	wd, ok := wdDrv.(*WebDAVDriver)
	if !ok || wd.Kind() != "webdav" || wd.cfg.Username != "davuser" || wd.cfg.Password != "davpass" || wd.cfg.Token != "davtok" || wd.bucket != "root" {
		t.Fatalf("webdav driver = %T %+v", wdDrv, wd)
	}
	odDrv, _, apiErr := reg.DriverForPolicy(ctx, "pol-onedrive")
	if apiErr != nil {
		t.Fatalf("pol-onedrive: %v", apiErr)
	}
	od, ok := odDrv.(*OneDriveStorageDriver)
	if !ok || od.Kind() != "onedrive" || od.cfg.AccessToken != "ODTOKEN" || od.cfg.DriveID != "drive-9" || od.prefix != "od/" {
		t.Fatalf("onedrive driver = %T %+v", odDrv, od)
	}

	// Probe failure messages are sanitized for all drivers.
	probeCases := map[string]string{
		"pol-upyun":    "又拍云存储连接失败",
		"pol-remote":   "远程存储节点连接失败",
		"pol-webdav":   "WebDAV 存储连接失败",
		"pol-onedrive": "OneDrive 存储连接失败",
	}
	for id, wantMsg := range probeCases {
		res, apiErr := reg.ProbePolicy(ctx, id)
		if apiErr != nil || res == nil || res.Healthy || res.Message != wantMsg {
			t.Fatalf("ProbePolicy %s = (%+v, %v), want message %q", id, res, apiErr, wantMsg)
		}
		if strings.Contains(res.Message, "127.0.0.1") || strings.Contains(res.Message, "http") {
			t.Fatalf("ProbePolicy %s leaked endpoint: %q", id, res.Message)
		}
	}

	// GET /api/v1/storage/drivers route requires auth and returns all 16 drivers.
	auth := &fakeAuthService{}
	mux := http.NewServeMux()
	reg.RegisterRoutes(mux, auth)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/storage/drivers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /storage/drivers status = %d body=%s", rec.Code, rec.Body.String())
	}
	if auth.authCalls != 1 || auth.csrfCalls != 0 {
		t.Fatalf("drivers middleware calls auth=%d csrf=%d", auth.authCalls, auth.csrfCalls)
	}
	var driversEnv struct {
		Data []DriverCatalogItem `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &driversEnv); err != nil {
		t.Fatalf("decode drivers response: %v", err)
	}
	if len(driversEnv.Data) != 16 {
		t.Fatalf("GET /storage/drivers data len = %d, want 16", len(driversEnv.Data))
	}
}

// --- Upyun mock and lifecycle test ---

type upyunMock struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
}

func (m *upyunMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("op:pass"))
	if r.Header.Get("Authorization") != wantAuth {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	prefix := "/" + m.bucket
	p := r.URL.Path
	if r.Method == http.MethodHead && (p == prefix || p == prefix+"/") {
		w.WriteHeader(http.StatusOK)
		return
	}
	if !strings.HasPrefix(p, prefix+"/") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	key := strings.TrimPrefix(p, prefix+"/")
	switch r.Method {
	case http.MethodPut:
		if src := r.Header.Get("X-Upyun-Copy-Source"); src != "" {
			srcKey := strings.TrimPrefix(src, prefix+"/")
			m.mu.Lock()
			data, ok := m.objects[srcKey]
			if ok {
				m.objects[key] = append([]byte(nil), data...)
			}
			m.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.objects[key] = append([]byte(nil), body...)
		m.mu.Unlock()
		w.Header().Set("ETag", `"upyun-`+mustMD5Hex(body)+`"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		m.mu.Lock()
		data, ok := m.objects[key]
		cp := append([]byte(nil), data...)
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeMockRange(w, r, cp)
	case http.MethodDelete:
		m.mu.Lock()
		_, ok := m.objects[key]
		delete(m.objects, key)
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestUpyunDriverLifecycle(t *testing.T) {
	ctx := context.Background()
	mock := &upyunMock{bucket: "up-bucket", objects: map[string][]byte{}}
	srv := httptest.NewServer(mock)
	defer srv.Close()
	drv := NewUpyunDriver(UpyunConfig{Endpoint: srv.URL, Bucket: "up-bucket", Prefix: "pre/", Operator: "op", Password: "pass"}, srv.Client())
	if drv.Kind() != "upyun" {
		t.Fatalf("Kind = %q", drv.Kind())
	}
	caps := drv.Capabilities()
	if !caps.Multipart || !caps.Range || !caps.Copy || caps.Presign || !caps.StreamRead || !caps.Delete || !caps.Probe {
		t.Fatalf("unexpected upyun capabilities: %+v", caps)
	}
	if latency, err := drv.Probe(ctx); err != nil || latency < 0 {
		t.Fatalf("Probe = (%d, %v)", latency, err)
	}
	data := []byte("0123456789")
	meta, err := drv.PutObject(ctx, "dir/a.txt", "text/plain", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if meta.StorageKey != "dir/a.txt" || meta.SizeBytes != 10 || meta.SHA256 != mustSHA256Hex(data) {
		t.Fatalf("PutObject meta = %+v", meta)
	}
	mock.mu.Lock()
	stored := string(mock.objects["pre/dir/a.txt"])
	mock.mu.Unlock()
	if stored != "0123456789" {
		t.Fatalf("stored upyun object = %q", stored)
	}
	rc, total, err := drv.OpenRange(ctx, "dir/a.txt", 2, 4)
	if err != nil || total != 10 || readAllFrom(t, rc) != "2345" {
		t.Fatalf("OpenRange = total %d err %v", total, err)
	}
	rc, total, err = drv.OpenRange(ctx, "dir/a.txt", 6, 0)
	if err != nil || total != 10 || readAllFrom(t, rc) != "6789" {
		t.Fatalf("OpenRange to EOF = total %d err %v", total, err)
	}
	emptyMeta, err := drv.PutObject(ctx, "empty.bin", "application/octet-stream", bytes.NewReader(nil), 0)
	if err != nil || emptyMeta.SizeBytes != 0 {
		t.Fatalf("PutObject empty = %+v err=%v", emptyMeta, err)
	}
	rc, total, err = drv.OpenRange(ctx, "empty.bin", 0, 0)
	if err != nil || total != 0 || readAllFrom(t, rc) != "" {
		t.Fatalf("OpenRange empty = total %d err %v", total, err)
	}
	copyMeta, err := drv.CopyObject(ctx, "dir/a.txt", "dir/copy.txt")
	if err != nil || copyMeta.StorageKey != "dir/copy.txt" {
		t.Fatalf("CopyObject = %+v err=%v", copyMeta, err)
	}
	mock.mu.Lock()
	copied := string(mock.objects["pre/dir/copy.txt"])
	mock.mu.Unlock()
	if copied != "0123456789" {
		t.Fatalf("copied upyun object = %q", copied)
	}
	if err := drv.DeleteObject(ctx, "dir/a.txt"); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if err := drv.DeleteObject(ctx, "dir/a.txt"); err != nil {
		t.Fatalf("DeleteObject idempotent: %v", err)
	}
	uploadID, err := drv.InitMultipart(ctx, "multi.bin", "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart: %v", err)
	}
	part1 := []byte("hello ")
	part2 := []byte("world")
	etag1, sha1, n1, err := drv.PutPart(ctx, "multi.bin", uploadID, 1, bytes.NewReader(part1), int64(len(part1)))
	if err != nil || sha1 != mustSHA256Hex(part1) || n1 != int64(len(part1)) || etag1 == "" {
		t.Fatalf("PutPart 1 = (%q,%q,%d,%v)", etag1, sha1, n1, err)
	}
	etag2, sha2, n2, err := drv.PutPart(ctx, "multi.bin", uploadID, 2, bytes.NewReader(part2), int64(len(part2)))
	if err != nil || sha2 != mustSHA256Hex(part2) || n2 != int64(len(part2)) || etag2 == "" {
		t.Fatalf("PutPart 2 = (%q,%q,%d,%v)", etag2, sha2, n2, err)
	}
	combined := append(append([]byte(nil), part1...), part2...)
	multiMeta, err := drv.CompleteMultipart(ctx, "multi.bin", uploadID, []domain.CompletedPart{
		{PartNo: 2, ETag: etag2, SizeBytes: n2},
		{PartNo: 1, ETag: etag1, SizeBytes: n1},
	})
	if err != nil || multiMeta.SizeBytes != int64(len(combined)) || multiMeta.SHA256 != mustSHA256Hex(combined) {
		t.Fatalf("CompleteMultipart = %+v err=%v", multiMeta, err)
	}
	mock.mu.Lock()
	multiStored := string(mock.objects["pre/multi.bin"])
	mock.mu.Unlock()
	if multiStored != "hello world" {
		t.Fatalf("completed upyun object = %q", multiStored)
	}
	abortID, err := drv.InitMultipart(ctx, "abort.bin", "text/plain")
	if err != nil {
		t.Fatalf("InitMultipart abort: %v", err)
	}
	if _, _, _, err := drv.PutPart(ctx, "abort.bin", abortID, 1, bytes.NewReader(part1), int64(len(part1))); err != nil {
		t.Fatalf("PutPart abort: %v", err)
	}
	if err := drv.AbortMultipart(ctx, "abort.bin", abortID); err != nil {
		t.Fatalf("AbortMultipart: %v", err)
	}
	if _, err := drv.PresignGet(ctx, "dir/copy.txt", time.Minute); err == nil {
		t.Fatal("expected upyun PresignGet to fail")
	}
}

// --- Remote mock and lifecycle test ---

type remoteMock struct {
	mu         sync.Mutex
	secret     string
	accessKey  string
	objects    map[string][]byte
	signatures int
}

func (m *remoteMock) verify(r *http.Request) ([]byte, bool) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	ts := r.Header.Get("X-MeowPan-Timestamp")
	sig := r.Header.Get("X-MeowPan-Signature")
	if ts == "" || sig == "" {
		return body, false
	}
	if m.accessKey != "" && r.Header.Get("X-MeowPan-Access-Key") != m.accessKey {
		return body, false
	}
	canonical := strings.Join([]string{r.Method, r.URL.RequestURI(), ts, mustSHA256Hex(body)}, "\n")
	mac := hmac.New(sha256.New, []byte(m.secret))
	_, _ = mac.Write([]byte(canonical))
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return body, false
	}
	m.mu.Lock()
	m.signatures++
	m.mu.Unlock()
	return body, true
}

func (m *remoteMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, ok := m.verify(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == http.MethodHead && r.URL.Path == "/probe":
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodPost && r.URL.Path == "/copy":
		var req struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		data, found := m.objects[req.Source]
		if found {
			m.objects[req.Destination] = append([]byte(nil), data...)
		}
		m.mu.Unlock()
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	case strings.HasPrefix(r.URL.Path, "/objects/"):
		key := strings.TrimPrefix(r.URL.Path, "/objects/")
		switch r.Method {
		case http.MethodPut:
			m.mu.Lock()
			m.objects[key] = append([]byte(nil), body...)
			m.mu.Unlock()
			w.Header().Set("ETag", `"remote-`+mustMD5Hex(body)+`"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			m.mu.Lock()
			data, exists := m.objects[key]
			cp := append([]byte(nil), data...)
			m.mu.Unlock()
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			writeMockRange(w, r, cp)
		case http.MethodDelete:
			m.mu.Lock()
			delete(m.objects, key)
			m.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestRemoteDriverLifecycle(t *testing.T) {
	ctx := context.Background()
	mock := &remoteMock{secret: "remote-secret", accessKey: "remote-ak", objects: map[string][]byte{}}
	srv := httptest.NewServer(mock)
	defer srv.Close()
	drv := NewRemoteDriver(RemoteConfig{Endpoint: srv.URL, Prefix: "pre/", AccessKey: "remote-ak", SecretKey: "remote-secret"}, srv.Client())
	if drv.Kind() != "remote" {
		t.Fatalf("Kind = %q", drv.Kind())
	}
	caps := drv.Capabilities()
	if !caps.Multipart || !caps.Range || !caps.Copy || caps.Presign || !caps.StreamRead || !caps.Delete || !caps.Probe {
		t.Fatalf("unexpected remote capabilities: %+v", caps)
	}
	if latency, err := drv.Probe(ctx); err != nil || latency < 0 {
		t.Fatalf("Probe = (%d, %v)", latency, err)
	}
	data := []byte("abcdefghij")
	meta, err := drv.PutObject(ctx, "dir/a.txt", "text/plain", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if meta.StorageKey != "dir/a.txt" || meta.SizeBytes != 10 || meta.SHA256 != mustSHA256Hex(data) {
		t.Fatalf("PutObject meta = %+v", meta)
	}
	mock.mu.Lock()
	stored := string(mock.objects["pre/dir/a.txt"])
	mock.mu.Unlock()
	if stored != "abcdefghij" {
		t.Fatalf("stored remote object = %q", stored)
	}
	rc, total, err := drv.OpenRange(ctx, "dir/a.txt", 3, 4)
	if err != nil || total != 10 || readAllFrom(t, rc) != "defg" {
		t.Fatalf("OpenRange = total %d err %v", total, err)
	}
	copyMeta, err := drv.CopyObject(ctx, "dir/a.txt", "dir/copy.txt")
	if err != nil || copyMeta.StorageKey != "dir/copy.txt" {
		t.Fatalf("CopyObject = %+v err=%v", copyMeta, err)
	}
	mock.mu.Lock()
	copied := string(mock.objects["pre/dir/copy.txt"])
	mock.mu.Unlock()
	if copied != "abcdefghij" {
		t.Fatalf("copied remote object = %q", copied)
	}
	if err := drv.DeleteObject(ctx, "dir/a.txt"); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if err := drv.DeleteObject(ctx, "dir/a.txt"); err != nil {
		t.Fatalf("DeleteObject idempotent: %v", err)
	}
	uploadID, err := drv.InitMultipart(ctx, "multi.bin", "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart: %v", err)
	}
	part1 := []byte("hello ")
	part2 := []byte("world")
	etag1, sha1, n1, err := drv.PutPart(ctx, "multi.bin", uploadID, 1, bytes.NewReader(part1), int64(len(part1)))
	if err != nil || sha1 != mustSHA256Hex(part1) || n1 != int64(len(part1)) || etag1 == "" {
		t.Fatalf("PutPart 1 = (%q,%q,%d,%v)", etag1, sha1, n1, err)
	}
	etag2, sha2, n2, err := drv.PutPart(ctx, "multi.bin", uploadID, 2, bytes.NewReader(part2), int64(len(part2)))
	if err != nil || sha2 != mustSHA256Hex(part2) || n2 != int64(len(part2)) || etag2 == "" {
		t.Fatalf("PutPart 2 = (%q,%q,%d,%v)", etag2, sha2, n2, err)
	}
	combined := append(append([]byte(nil), part1...), part2...)
	multiMeta, err := drv.CompleteMultipart(ctx, "multi.bin", uploadID, []domain.CompletedPart{
		{PartNo: 2, ETag: etag2, SizeBytes: n2},
		{PartNo: 1, ETag: etag1, SizeBytes: n1},
	})
	if err != nil || multiMeta.SizeBytes != int64(len(combined)) || multiMeta.SHA256 != mustSHA256Hex(combined) {
		t.Fatalf("CompleteMultipart = %+v err=%v", multiMeta, err)
	}
	mock.mu.Lock()
	multiStored := string(mock.objects["pre/multi.bin"])
	sigCount := mock.signatures
	mock.mu.Unlock()
	if multiStored != "hello world" {
		t.Fatalf("completed remote object = %q", multiStored)
	}
	if sigCount < 7 {
		t.Fatalf("expected signed requests for all operations, got %d", sigCount)
	}
	if _, err := drv.PresignGet(ctx, "dir/copy.txt", time.Minute); err == nil {
		t.Fatal("expected remote PresignGet to fail")
	}
}

// --- WebDAV mock and lifecycle test ---

type webdavMock struct {
	mu         sync.Mutex
	rootPrefix string
	auth       string
	objects    map[string][]byte
	mkcol      []string
	propfind   int
	copies     int
}

func (m *webdavMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != m.auth {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	p := r.URL.Path
	key := strings.TrimPrefix(p, m.rootPrefix+"/")
	switch r.Method {
	case "PROPFIND":
		if r.Header.Get("Depth") != "0" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.propfind++
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"></d:multistatus>`))
	case "MKCOL":
		m.mu.Lock()
		m.mkcol = append(m.mkcol, p)
		m.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.objects[key] = append([]byte(nil), body...)
		m.mu.Unlock()
		w.Header().Set("ETag", `"dav-`+mustMD5Hex(body)+`"`)
		w.WriteHeader(http.StatusCreated)
	case http.MethodGet:
		m.mu.Lock()
		data, ok := m.objects[key]
		cp := append([]byte(nil), data...)
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeMockRange(w, r, cp)
	case "COPY":
		dest := r.Header.Get("Destination")
		du, err := url.Parse(dest)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		dstKey := strings.TrimPrefix(du.Path, m.rootPrefix+"/")
		m.mu.Lock()
		data, ok := m.objects[key]
		if ok {
			m.objects[dstKey] = append([]byte(nil), data...)
		}
		m.copies++
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusCreated)
	case http.MethodDelete:
		m.mu.Lock()
		_, ok := m.objects[key]
		delete(m.objects, key)
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestWebDAVDriverLifecycle(t *testing.T) {
	ctx := context.Background()
	basicAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:pass"))
	mock := &webdavMock{rootPrefix: "/dav", auth: basicAuth, objects: map[string][]byte{}}
	srv := httptest.NewServer(mock)
	defer srv.Close()
	drv := NewWebDAVDriver(WebDAVConfig{Endpoint: srv.URL + "/dav", Bucket: "root", Prefix: "pre/", Username: "user", Password: "pass"}, srv.Client())
	if drv.Kind() != "webdav" {
		t.Fatalf("Kind = %q", drv.Kind())
	}
	caps := drv.Capabilities()
	if !caps.Multipart || !caps.Range || !caps.Copy || caps.Presign || !caps.StreamRead || !caps.Delete || !caps.Probe {
		t.Fatalf("unexpected webdav capabilities: %+v", caps)
	}
	if latency, err := drv.Probe(ctx); err != nil || latency < 0 {
		t.Fatalf("Probe = (%d, %v)", latency, err)
	}
	mock.mu.Lock()
	if mock.propfind != 1 {
		mock.mu.Unlock()
		t.Fatalf("expected PROPFIND probe call")
	}
	mock.mu.Unlock()

	data := []byte("0123456789")
	meta, err := drv.PutObject(ctx, "a/b/c.txt", "text/plain", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if meta.StorageKey != "a/b/c.txt" || meta.SizeBytes != 10 || meta.SHA256 != mustSHA256Hex(data) {
		t.Fatalf("PutObject meta = %+v", meta)
	}
	mock.mu.Lock()
	mkcolSeen := false
	for _, p := range mock.mkcol {
		if p == "/dav/root/pre/a/b" {
			mkcolSeen = true
		}
	}
	stored := string(mock.objects["root/pre/a/b/c.txt"])
	mock.mu.Unlock()
	if !mkcolSeen {
		t.Fatalf("expected recursive MKCOL for parent dirs, got %v", mock.mkcol)
	}
	if stored != "0123456789" {
		t.Fatalf("stored webdav object = %q", stored)
	}
	rc, total, err := drv.OpenRange(ctx, "a/b/c.txt", 4, 3)
	if err != nil || total != 10 || readAllFrom(t, rc) != "456" {
		t.Fatalf("OpenRange = total %d err %v", total, err)
	}
	copyMeta, err := drv.CopyObject(ctx, "a/b/c.txt", "a/b/d.txt")
	if err != nil || copyMeta.StorageKey != "a/b/d.txt" {
		t.Fatalf("CopyObject = %+v err=%v", copyMeta, err)
	}
	mock.mu.Lock()
	copied := string(mock.objects["root/pre/a/b/d.txt"])
	copies := mock.copies
	mock.mu.Unlock()
	if copied != "0123456789" || copies != 1 {
		t.Fatalf("copied webdav object = %q copies=%d", copied, copies)
	}
	if err := drv.DeleteObject(ctx, "a/b/c.txt"); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if err := drv.DeleteObject(ctx, "a/b/c.txt"); err != nil {
		t.Fatalf("DeleteObject idempotent: %v", err)
	}
	uploadID, err := drv.InitMultipart(ctx, "multi.bin", "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart: %v", err)
	}
	part1 := []byte("hello ")
	part2 := []byte("world")
	etag1, sha1, n1, err := drv.PutPart(ctx, "multi.bin", uploadID, 1, bytes.NewReader(part1), int64(len(part1)))
	if err != nil || sha1 != mustSHA256Hex(part1) || n1 != int64(len(part1)) || etag1 == "" {
		t.Fatalf("PutPart 1 = (%q,%q,%d,%v)", etag1, sha1, n1, err)
	}
	etag2, sha2, n2, err := drv.PutPart(ctx, "multi.bin", uploadID, 2, bytes.NewReader(part2), int64(len(part2)))
	if err != nil || sha2 != mustSHA256Hex(part2) || n2 != int64(len(part2)) || etag2 == "" {
		t.Fatalf("PutPart 2 = (%q,%q,%d,%v)", etag2, sha2, n2, err)
	}
	combined := append(append([]byte(nil), part1...), part2...)
	multiMeta, err := drv.CompleteMultipart(ctx, "multi.bin", uploadID, []domain.CompletedPart{
		{PartNo: 2, ETag: etag2, SizeBytes: n2},
		{PartNo: 1, ETag: etag1, SizeBytes: n1},
	})
	if err != nil || multiMeta.SizeBytes != int64(len(combined)) || multiMeta.SHA256 != mustSHA256Hex(combined) {
		t.Fatalf("CompleteMultipart = %+v err=%v", multiMeta, err)
	}
	mock.mu.Lock()
	multiStored := string(mock.objects["root/pre/multi.bin"])
	mock.mu.Unlock()
	if multiStored != "hello world" {
		t.Fatalf("completed webdav object = %q", multiStored)
	}
	if _, err := drv.PresignGet(ctx, "a/b/d.txt", time.Minute); err == nil {
		t.Fatal("expected webdav PresignGet to fail")
	}

	// Bearer token authentication variant.
	bearerMock := &webdavMock{rootPrefix: "/dav", auth: "Bearer tok", objects: map[string][]byte{}}
	bearerSrv := httptest.NewServer(bearerMock)
	defer bearerSrv.Close()
	bearerDrv := NewWebDAVDriver(WebDAVConfig{Endpoint: bearerSrv.URL + "/dav", Token: "tok"}, bearerSrv.Client())
	if _, err := bearerDrv.Probe(ctx); err != nil {
		t.Fatalf("bearer Probe: %v", err)
	}
}

// --- OneDrive mock and lifecycle test ---

type onedriveMockSession struct {
	key   string
	data  []byte
	total int64
}

type onedriveMock struct {
	mu             sync.Mutex
	token          string
	serverURL      string
	objects        map[string][]byte
	sessions       map[string]*onedriveMockSession
	seq            int
	createSessions int
	chunkPuts      int
	copyCalls      int
	deletes        int
	probeHits      int
	tokenRefreshes int
	lastRanges     []string
}

func (m *onedriveMock) parseRootKey(p, suffix string) (string, bool) {
	const rootPrefix = "/v1.0/me/drive/root:/"
	if !strings.HasPrefix(p, rootPrefix) || !strings.HasSuffix(p, suffix) {
		return "", false
	}
	key := strings.TrimSuffix(strings.TrimPrefix(p, rootPrefix), suffix)
	if unescaped, err := url.PathUnescape(key); err == nil {
		key = unescaped
	}
	return key, true
}

func (m *onedriveMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/token" && r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "rt" ||
			r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "csec" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.tokenRefreshes++
		token := m.token
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"expires_in":3600}`, token)
		return
	}
	m.mu.Lock()
	token := m.token
	m.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	p := r.URL.Path
	if p == "/v1.0/me/drive" && r.Method == http.MethodGet {
		m.mu.Lock()
		m.probeHits++
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"drive-1"}`))
		return
	}
	if strings.HasPrefix(p, "/upload/") && r.Method == http.MethodPut {
		sid := strings.TrimPrefix(p, "/upload/")
		body, _ := io.ReadAll(r.Body)
		rangeHeader := strings.TrimSpace(r.Header.Get("Content-Range"))
		var start, end, total int64
		if _, err := fmt.Sscanf(rangeHeader, "bytes %d-%d/%d", &start, &end, &total); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		session, ok := m.sessions[sid]
		if !ok {
			m.mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if int64(len(session.data)) != total {
			session.data = make([]byte, total)
		}
		copy(session.data[start:end+1], body)
		m.chunkPuts++
		m.lastRanges = append(m.lastRanges, rangeHeader)
		if end+1 == total {
			m.objects[session.key] = append([]byte(nil), session.data...)
			delete(m.sessions, sid)
			m.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"id":"item","size":%d,"eTag":"\"od-etag\""}`, total)
			return
		}
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"expirationDateTime":"2026-12-16T00:00:00Z"}`))
		return
	}
	if r.Method == http.MethodPost {
		if key, ok := m.parseRootKey(p, ":/createUploadSession"); ok {
			m.mu.Lock()
			m.seq++
			sid := fmt.Sprintf("sess-%d", m.seq)
			m.sessions[sid] = &onedriveMockSession{key: key}
			m.createSessions++
			serverURL := m.serverURL
			m.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `{"uploadUrl":%q}`, serverURL+"/upload/"+sid)
			return
		}
		if key, ok := m.parseRootKey(p, ":/copy"); ok {
			var req struct {
				ParentReference struct {
					Path string `json:"path"`
				} `json:"parentReference"`
				Name string `json:"name"`
			}
			body, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(body, &req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			dir := strings.TrimPrefix(req.ParentReference.Path, "/drive/root:/")
			dst := req.Name
			if dir != "" {
				dst = dir + "/" + req.Name
			}
			m.mu.Lock()
			data, found := m.objects[key]
			if found {
				m.objects[dst] = append([]byte(nil), data...)
			}
			m.copyCalls++
			m.mu.Unlock()
			if !found {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprintf(w, `{"id":"copy","size":%d,"eTag":"\"copy-etag\""}`, len(data))
			return
		}
	}
	if r.Method == http.MethodPut {
		if key, ok := m.parseRootKey(p, ":/content"); ok {
			body, _ := io.ReadAll(r.Body)
			m.mu.Lock()
			m.objects[key] = append([]byte(nil), body...)
			m.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"id":"item","size":%d,"eTag":"\"od-put-etag\""}`, len(body))
			return
		}
	}
	if r.Method == http.MethodGet {
		if key, ok := m.parseRootKey(p, ":/content"); ok {
			m.mu.Lock()
			data, found := m.objects[key]
			cp := append([]byte(nil), data...)
			m.mu.Unlock()
			if !found {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			writeMockRange(w, r, cp)
			return
		}
	}
	if r.Method == http.MethodDelete {
		const rootPrefix = "/v1.0/me/drive/root:/"
		if strings.HasPrefix(p, rootPrefix) && strings.HasSuffix(p, ":") {
			key := strings.TrimSuffix(strings.TrimPrefix(p, rootPrefix), ":")
			if unescaped, err := url.PathUnescape(key); err == nil {
				key = unescaped
			}
			m.mu.Lock()
			delete(m.objects, key)
			m.deletes++
			m.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
}

func TestOneDriveStorageDriverLifecycle(t *testing.T) {
	ctx := context.Background()
	mock := &onedriveMock{
		token:    "token123",
		objects:  map[string][]byte{},
		sessions: map[string]*onedriveMockSession{},
	}
	srv := httptest.NewServer(mock)
	defer srv.Close()
	mock.serverURL = srv.URL
	drv := NewOneDriveStorageDriver(OneDriveConfig{
		Endpoint:    srv.URL + "/v1.0",
		Prefix:      "pre/",
		AccessToken: "token123",
	}, srv.Client())
	if drv.Kind() != "onedrive" {
		t.Fatalf("Kind = %q", drv.Kind())
	}
	caps := drv.Capabilities()
	if !caps.Multipart || !caps.Range || !caps.Copy || caps.Presign || !caps.StreamRead || !caps.Delete || !caps.Probe {
		t.Fatalf("unexpected onedrive capabilities: %+v", caps)
	}
	if latency, err := drv.Probe(ctx); err != nil || latency < 0 {
		t.Fatalf("Probe = (%d, %v)", latency, err)
	}
	data := []byte("0123456789")
	meta, err := drv.PutObject(ctx, "docs/small.txt", "text/plain", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if meta.StorageKey != "docs/small.txt" || meta.SizeBytes != 10 || meta.SHA256 != mustSHA256Hex(data) {
		t.Fatalf("PutObject meta = %+v", meta)
	}
	mock.mu.Lock()
	stored := string(mock.objects["pre/docs/small.txt"])
	probeHits := mock.probeHits
	mock.mu.Unlock()
	if stored != "0123456789" || probeHits != 1 {
		t.Fatalf("stored onedrive object = %q probeHits=%d", stored, probeHits)
	}

	uploadID, err := drv.InitMultipart(ctx, "docs/big.bin", "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart: %v", err)
	}
	part1 := []byte("hello ")
	part2 := []byte("world")
	etag1, sha1, n1, err := drv.PutPart(ctx, "docs/big.bin", uploadID, 1, bytes.NewReader(part1), int64(len(part1)))
	if err != nil || sha1 != mustSHA256Hex(part1) || n1 != int64(len(part1)) || etag1 == "" {
		t.Fatalf("PutPart 1 = (%q,%q,%d,%v)", etag1, sha1, n1, err)
	}
	etag2, sha2, n2, err := drv.PutPart(ctx, "docs/big.bin", uploadID, 2, bytes.NewReader(part2), int64(len(part2)))
	if err != nil || sha2 != mustSHA256Hex(part2) || n2 != int64(len(part2)) || etag2 == "" {
		t.Fatalf("PutPart 2 = (%q,%q,%d,%v)", etag2, sha2, n2, err)
	}
	combined := append(append([]byte(nil), part1...), part2...)
	multiMeta, err := drv.CompleteMultipart(ctx, "docs/big.bin", uploadID, []domain.CompletedPart{
		{PartNo: 2, ETag: etag2, SizeBytes: n2},
		{PartNo: 1, ETag: etag1, SizeBytes: n1},
	})
	if err != nil || multiMeta.SizeBytes != int64(len(combined)) || multiMeta.SHA256 != mustSHA256Hex(combined) {
		t.Fatalf("CompleteMultipart = %+v err=%v", multiMeta, err)
	}
	mock.mu.Lock()
	multiStored := string(mock.objects["pre/docs/big.bin"])
	createSessions := mock.createSessions
	chunkPuts := mock.chunkPuts
	ranges := append([]string(nil), mock.lastRanges...)
	mock.mu.Unlock()
	if multiStored != "hello world" || createSessions != 1 || chunkPuts != 2 {
		t.Fatalf("onedrive multipart stored=%q create=%d chunks=%d", multiStored, createSessions, chunkPuts)
	}
	if len(ranges) < 2 || !strings.Contains(strings.Join(ranges, "|"), "bytes 0-5/11") || !strings.Contains(strings.Join(ranges, "|"), "bytes 6-10/11") {
		t.Fatalf("unexpected upload ranges: %v", ranges)
	}
	rc, total, err := drv.OpenRange(ctx, "docs/big.bin", 3, 5)
	if err != nil || total != 11 || readAllFrom(t, rc) != "lo wo" {
		t.Fatalf("OpenRange = total %d err %v", total, err)
	}
	copyMeta, err := drv.CopyObject(ctx, "docs/small.txt", "docs/copy.txt")
	if err != nil || copyMeta.StorageKey != "docs/copy.txt" {
		t.Fatalf("CopyObject = %+v err=%v", copyMeta, err)
	}
	mock.mu.Lock()
	copied := string(mock.objects["pre/docs/copy.txt"])
	copyCalls := mock.copyCalls
	mock.mu.Unlock()
	if copied != "0123456789" || copyCalls != 1 {
		t.Fatalf("copied onedrive object = %q copyCalls=%d", copied, copyCalls)
	}
	if err := drv.DeleteObject(ctx, "docs/copy.txt"); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if err := drv.DeleteObject(ctx, "docs/copy.txt"); err != nil {
		t.Fatalf("DeleteObject idempotent: %v", err)
	}
	mock.mu.Lock()
	deletes := mock.deletes
	mock.mu.Unlock()
	if deletes < 2 {
		t.Fatalf("expected delete requests, got %d", deletes)
	}
	abortID, err := drv.InitMultipart(ctx, "docs/abort.bin", "text/plain")
	if err != nil {
		t.Fatalf("InitMultipart abort: %v", err)
	}
	if _, _, _, err := drv.PutPart(ctx, "docs/abort.bin", abortID, 1, bytes.NewReader(part1), int64(len(part1))); err != nil {
		t.Fatalf("PutPart abort: %v", err)
	}
	if err := drv.AbortMultipart(ctx, "docs/abort.bin", abortID); err != nil {
		t.Fatalf("AbortMultipart: %v", err)
	}
	if _, err := drv.PresignGet(ctx, "docs/small.txt", time.Minute); err == nil {
		t.Fatal("expected onedrive PresignGet to fail")
	}

	// Refresh token flow: static access token absent, exchange refresh token at token URL.
	refreshMock := &onedriveMock{
		token:    "refreshed-token",
		objects:  map[string][]byte{},
		sessions: map[string]*onedriveMockSession{},
	}
	refreshSrv := httptest.NewServer(refreshMock)
	defer refreshSrv.Close()
	refreshMock.serverURL = refreshSrv.URL
	refreshDrv := NewOneDriveStorageDriver(OneDriveConfig{
		Endpoint:     refreshSrv.URL + "/v1.0",
		RefreshToken: "rt",
		ClientID:     "cid",
		ClientSecret: "csec",
		TokenURL:     refreshSrv.URL + "/token",
	}, refreshSrv.Client())
	if _, err := refreshDrv.Probe(ctx); err != nil {
		t.Fatalf("refresh Probe: %v", err)
	}
	refreshMock.mu.Lock()
	refreshes := refreshMock.tokenRefreshes
	refreshMock.mu.Unlock()
	if refreshes != 1 {
		t.Fatalf("expected 1 token refresh, got %d", refreshes)
	}
}
