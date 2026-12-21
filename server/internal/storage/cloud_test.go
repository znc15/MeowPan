package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func TestCloudObjects(t *testing.T) {
	for _, kind := range []string{"google_drive", "dropbox", "box", "yandex_disk"} {
		t.Run(kind, func(t *testing.T) {
			var put, del, prefix atomic.Bool

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/transfer" && r.Header.Get("Authorization") == "" {
					w.WriteHeader(401)
					return
				}
				data, _ := io.ReadAll(r.Body)
				p := r.URL.Path
				if strings.Contains(r.URL.RawQuery+r.Header.Get("Dropbox-API-Arg")+string(data), "home") || p == "/folders/0/items" {
					prefix.Store(true)
				}
				switch {
				case r.Method == "DELETE" || p == "/files/delete_v2":
					del.Store(true)
					fmt.Fprint(w, "{}")
				case p == "/files" && r.Method == "GET":
					fmt.Fprint(w, `{"files":[{"name":"home","id":"home","mimeType":"application/vnd.google-apps.folder"},{"name":"blob","id":"f"}]}`)
				case strings.HasSuffix(p, "/items"):
					fmt.Fprint(w, `{"entries":[{"name":"home","id":"home","type":"folder"},{"name":"blob","id":"f","type":"file"}]}`)
				case p == "/resources/upload" || p == "/resources/download":
					fmt.Fprintf(w, `{"href":"%s/transfer"}`, "http://"+r.Host)
				case p == "/resources":
					w.WriteHeader(201)
				case p == "/files/download" || p == "/files/f" || p == "/files/f/content" || p == "/transfer" && r.Method == "GET":
					fmt.Fprint(w, "payload")
				case strings.Contains(string(data), "payload"):
					put.Store(true)
					fmt.Fprint(w, "{}")
				default:
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			api := srv.URL
			d, ae := NewRegistry(nil, nil).buildDriver(&policyRow{Driver: kind, Endpoint: api, Prefix: "home", OptionsJSON: `{"access_token":"mock"}`})
			if ae != nil {
				t.Fatal(ae)
			}
			ctx := t.Context()
			if _, e := d.PutObject(ctx, "blob", "text/plain", strings.NewReader("payload"), 7); e != nil || !put.Load() || !prefix.Load() {
				t.Fatal("write", e)
			}
			rc, n, e := d.OpenRange(ctx, "blob", 1, 3)
			if e != nil || n != 7 || readAllFrom(t, rc) != "ayl" {
				t.Fatal("range", e)
			}
			if e = d.DeleteObject(ctx, "blob"); e != nil || !del.Load() {
				t.Fatal("delete", e)
			}
		})
	}
}

func TestCloudRefreshSingleFlight(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"access_token":"refreshed","refresh_token":"rotated","expires_in":3600}`)
	}))
	defer srv.Close()
	c := &config.Config{MasterKeys: map[string][]byte{"v1": make([]byte, 32)}, ActiveKeyVer: "v1"}
	d, e := db.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	ctx := context.Background()
	if e = d.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	raw, e := SecureOptions(map[string]any{"client_id": "id", "refresh_token": "old", "token_url": srv.URL}, c)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = d.Exec(ctx, "INSERT INTO storage_policies(id,name,label,driver,options_json,created_at,updated_at) VALUES('box','box','box','box',?,'','')", raw); e != nil {
		t.Fatal(e)
	}
	reg := NewRegistry(d, c)
	var wg sync.WaitGroup
	for range 12 {
		drv, ae := reg.buildDriver(&policyRow{ID: "box", Driver: "box", OptionsJSON: raw})
		if ae != nil {
			t.Fatal(ae)
		}
		wg.Go(func() {
			v, e := drv.(*cloudDriver).token(ctx, "")
			if v != "refreshed" || e != nil {
				t.Error("refresh failed", e)
			}
		})
	}
	wg.Wait()
	var enc string
	if hits.Load() != 1 || d.QueryRow(ctx, "SELECT options_json FROM storage_policies WHERE id='box'").Scan(&enc) != nil || strings.Contains(enc, "rotated") || decryptOptionsMap(parseOptionsJSON(enc), c)["refresh_token"] != "rotated" {
		t.Fatal("refresh rotation", hits.Load())
	}
}

func TestGoogleDriveResumableUploadAndRetry(t *testing.T) {
	origDelay := googleRetryBaseDelay
	googleRetryBaseDelay = time.Millisecond
	t.Cleanup(func() { googleRetryBaseDelay = origDelay })

	// 10 MiB payload -> 8 MiB chunk + 2 MiB chunk.
	const payloadSize = 10 << 20
	payload := make([]byte, payloadSize)
	for i := range payload {
		payload[i] = byte((i*31 + 17) & 0xff)
	}
	wantSum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(wantSum[:])

	var (
		mu             sync.Mutex
		received       bytes.Buffer
		initCount      int
		putAttempts    int
		chunkRanges    []string
		simulatedRetry bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/files":
			fmt.Fprint(w, `{"files":[{"id":"fld-root","name":"uploads","mimeType":"application/vnd.google-apps.folder"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/files" && r.URL.Query().Get("uploadType") == "resumable":
			mu.Lock()
			initCount++
			mu.Unlock()
			if r.Header.Get("X-Upload-Content-Length") != fmt.Sprintf("%d", payloadSize) {
				t.Errorf("unexpected X-Upload-Content-Length: %q", r.Header.Get("X-Upload-Content-Length"))
			}
			w.Header().Set("Location", "http://"+r.Host+"/resumable-session/abc")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/resumable-session/abc":
			chunk, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			putAttempts++
			// Inject a transient 503 on the second PUT attempt to verify bounded retry without duplicating SHA-256.
			if putAttempts == 2 && !simulatedRetry {
				simulatedRetry = true
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			cr := r.Header.Get("Content-Range")
			chunkRanges = append(chunkRanges, cr)
			received.Write(chunk)
			if received.Len() < payloadSize {
				w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", received.Len()-1))
				w.WriteHeader(http.StatusPermanentRedirect)
				return
			}
			w.Header().Set("ETag", `"gd-resumable-etag"`)
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, `{"id":"file-big"}`)
		default:
			t.Errorf("unexpected request %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	reg := NewRegistry(nil, nil)
	d, ae := reg.buildDriver(&policyRow{
		ID:          "pol-gd-resumable",
		Driver:      "google_drive",
		Endpoint:    srv.URL,
		Prefix:      "uploads",
		OptionsJSON: `{"access_token":"mock-token"}`,
	})
	if ae != nil {
		t.Fatal(ae)
	}
	cd := d.(*cloudDriver)
	if cd.client.Transport != reg.httpTransport() {
		t.Fatal("expected cloudDriver to reuse pooled registry transport")
	}

	meta, err := d.PutObject(t.Context(), "large.bin", "application/octet-stream", bytes.NewReader(payload), payloadSize)
	if err != nil {
		t.Fatalf("resumable PutObject failed: %v", err)
	}
	if meta.SizeBytes != payloadSize || meta.SHA256 != wantSHA || meta.ETag != `"gd-resumable-etag"` {
		t.Fatalf("unexpected meta: %+v (want sha=%s)", meta, wantSHA)
	}
	mu.Lock()
	defer mu.Unlock()
	if initCount != 1 {
		t.Fatalf("initCount = %d, want 1", initCount)
	}
	if !simulatedRetry || putAttempts != 3 {
		t.Fatalf("expected 3 PUT attempts (including 1 retry), got %d (simulatedRetry=%v)", putAttempts, simulatedRetry)
	}
	if len(chunkRanges) != 2 || chunkRanges[0] != "bytes 0-8388607/10485760" || chunkRanges[1] != "bytes 8388608-10485759/10485760" {
		t.Fatalf("unexpected Content-Range sequence: %v", chunkRanges)
	}
	if !bytes.Equal(received.Bytes(), payload) {
		t.Fatalf("uploaded payload mismatch: got %d bytes", received.Len())
	}
}

func TestGoogleDriveFolderCacheAndInvalidation(t *testing.T) {
	var folderLookups atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/files":
			q := r.URL.Query().Get("q")
			if strings.Contains(q, "name = 'nested'") || strings.Contains(q, "name = 'rootdir'") {
				folderLookups.Add(1)
				if strings.Contains(q, "name = 'rootdir'") {
					fmt.Fprint(w, `{"files":[{"id":"fld-1","name":"rootdir","mimeType":"application/vnd.google-apps.folder"}]}`)
				} else {
					fmt.Fprint(w, `{"files":[{"id":"fld-2","name":"nested","mimeType":"application/vnd.google-apps.folder"}]}`)
				}
				return
			}
			fmt.Fprint(w, `{"files":[{"id":"file-1","name":"a.txt","mimeType":"text/plain"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/files":
			_, _ = io.Copy(io.Discard, r.Body)
			fmt.Fprint(w, `{"id":"file-1"}`)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/files/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	reg := NewRegistry(nil, nil)
	d, ae := reg.buildDriver(&policyRow{
		ID:          "pol-gd-cache",
		Driver:      "google_drive",
		Endpoint:    srv.URL,
		Prefix:      "rootdir/nested",
		OptionsJSON: `{"access_token":"mock-token"}`,
	})
	if ae != nil {
		t.Fatal(ae)
	}
	ctx := t.Context()

	// First upload resolves 2 folder levels (2 GETs).
	if _, err := d.PutObject(ctx, "a.txt", "text/plain", strings.NewReader("hello"), 5); err != nil {
		t.Fatalf("first PutObject: %v", err)
	}
	if got := folderLookups.Load(); got != 2 {
		t.Fatalf("after first upload folderLookups = %d, want 2", got)
	}

	// Second and third uploads must hit the folder cache (still 2 GETs).
	if _, err := d.PutObject(ctx, "b.txt", "text/plain", strings.NewReader("world"), 5); err != nil {
		t.Fatalf("second PutObject: %v", err)
	}
	if _, err := d.PutObject(ctx, "c.txt", "text/plain", strings.NewReader("again"), 5); err != nil {
		t.Fatalf("third PutObject: %v", err)
	}
	if got := folderLookups.Load(); got != 2 {
		t.Fatalf("expected cached folder lookups to stay 2, got %d", got)
	}

	// Delete clears policy folder cache, so a subsequent upload re-queries folders.
	if err := d.DeleteObject(ctx, "a.txt"); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if _, err := d.PutObject(ctx, "d.txt", "text/plain", strings.NewReader("fresh"), 5); err != nil {
		t.Fatalf("fourth PutObject: %v", err)
	}
	if got := folderLookups.Load(); got != 4 {
		t.Fatalf("after delete invalidation folderLookups = %d, want 4", got)
	}
}

func TestCloudCompleteMultipartZeroCopyStagedReader(t *testing.T) {
	origDelay := googleRetryBaseDelay
	googleRetryBaseDelay = time.Millisecond
	t.Cleanup(func() { googleRetryBaseDelay = origDelay })

	var (
		mu       sync.Mutex
		uploaded bytes.Buffer
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/files":
			fmt.Fprint(w, `{"files":[{"id":"fld-stage","name":"stage","mimeType":"application/vnd.google-apps.folder"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/files" && r.URL.Query().Get("uploadType") == "resumable":
			w.Header().Set("Location", "http://"+r.Host+"/session/mp")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/session/mp":
			chunk, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploaded.Write(chunk)
			n := uploaded.Len()
			mu.Unlock()
			if n < 6<<20 {
				w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", n-1))
				w.WriteHeader(http.StatusPermanentRedirect)
				return
			}
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, `{"id":"mp-file"}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	reg := NewRegistry(nil, nil)
	d, ae := reg.buildDriver(&policyRow{
		ID:          "pol-gd-mp",
		Driver:      "google_drive",
		Endpoint:    srv.URL,
		Prefix:      "stage",
		OptionsJSON: `{"access_token":"mock-token"}`,
	})
	if ae != nil {
		t.Fatal(ae)
	}

	ctx := t.Context()
	uploadID, err := d.InitMultipart(ctx, "big-staged.bin", "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart: %v", err)
	}
	stageDir, err := stageDirFor(uploadID)
	if err != nil {
		t.Fatalf("stageDirFor: %v", err)
	}

	// Stage 3 parts of 2 MiB each (6 MiB total -> triggers Google Drive resumable upload),
	// passed out of order to CompleteMultipart to verify sorting.
	partSize := 2 << 20
	p1 := bytes.Repeat([]byte("A"), partSize)
	p2 := bytes.Repeat([]byte("B"), partSize)
	p3 := bytes.Repeat([]byte("C"), partSize)

	e1, _, _, err := d.PutPart(ctx, "big-staged.bin", uploadID, 1, bytes.NewReader(p1), int64(len(p1)))
	if err != nil {
		t.Fatalf("PutPart 1: %v", err)
	}
	e2, _, _, err := d.PutPart(ctx, "big-staged.bin", uploadID, 2, bytes.NewReader(p2), int64(len(p2)))
	if err != nil {
		t.Fatalf("PutPart 2: %v", err)
	}
	e3, _, _, err := d.PutPart(ctx, "big-staged.bin", uploadID, 3, bytes.NewReader(p3), int64(len(p3)))
	if err != nil {
		t.Fatalf("PutPart 3: %v", err)
	}

	meta, err := d.CompleteMultipart(ctx, "big-staged.bin", uploadID, []domain.CompletedPart{
		{PartNo: 3, ETag: e3},
		{PartNo: 1, ETag: e1},
		{PartNo: 2, ETag: e2},
	})
	if err != nil {
		t.Fatalf("CompleteMultipart: %v", err)
	}

	expected := append(append(append([]byte(nil), p1...), p2...), p3...)
	wantSum := sha256.Sum256(expected)
	wantSHA := hex.EncodeToString(wantSum[:])
	if meta.SizeBytes != int64(len(expected)) || meta.SHA256 != wantSHA {
		t.Fatalf("meta mismatch: got size=%d sha=%s, want size=%d sha=%s", meta.SizeBytes, meta.SHA256, len(expected), wantSHA)
	}
	if !bytes.Equal(uploaded.Bytes(), expected) {
		t.Fatalf("assembled payload mismatch: len=%d", uploaded.Len())
	}
	if _, statErr := os.Stat(stageDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected stageDir %s to be removed, statErr=%v", stageDir, statErr)
	}
}
