package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"

	"github.com/meowpan/server/internal/config"
)

func decompressSPA(t *testing.T, encoding string, raw []byte) string {
	t.Helper()
	switch encoding {
	case "zstd":
		dec, err := zstd.NewReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("zstd.NewReader: %v", err)
		}
		defer dec.Close()
		out, err := io.ReadAll(dec)
		if err != nil {
			t.Fatalf("zstd read: %v", err)
		}
		return string(out)
	case "br":
		out, err := io.ReadAll(brotli.NewReader(bytes.NewReader(raw)))
		if err != nil {
			t.Fatalf("brotli read: %v", err)
		}
		return string(out)
	case "gzip":
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("gzip.NewReader: %v", err)
		}
		defer func() { _ = gr.Close() }()
		out, err := io.ReadAll(gr)
		if err != nil {
			t.Fatalf("gzip read: %v", err)
		}
		return string(out)
	default:
		return string(raw)
	}
}

func TestSPACachedIndexPreloadLinksPrecompressedAssetsAndObservability(t *testing.T) {
	tmp := t.TempDir()
	distDir := filepath.Join(tmp, "dist")
	assetsDir := filepath.Join(distDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	indexHTML := `<!doctype html><html><head><title>Default</title>` +
		`<script type="module" crossorigin src="/assets/index-abc123.js"></script>` +
		`<link rel="modulepreload" crossorigin href="/assets/vendor-def456.js">` +
		`<link rel="stylesheet" crossorigin href="/assets/index-abc123.css">` +
		`</head><body><div id="root"></div></body></html>`
	jsBody := strings.Repeat("export const meowpan = 'hello-world-asset-payload';\n", 40)
	cssBody := strings.Repeat(".meowpan-card { border-radius: 12px; padding: 16px; }\n", 40)
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte(indexHTML), 0o644); err != nil {
		t.Fatal(err)
	}
	jsPath := filepath.Join(assetsDir, "index-abc123.js")
	if err := os.WriteFile(jsPath, []byte(jsBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "index-abc123.css"), []byte(cssBody), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Load()
	cfg.DataDir = tmp
	cfg.DatabaseURL = filepath.Join(tmp, "spa.db")
	cfg.WebMode = "external"
	cfg.WebDistDir = distDir
	cfg.CookieSecure = false
	cfg.AdminPasswordExplicit = false

	app, err := BuildApp(t.Context(), cfg, "")
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}
	defer func() { _ = app.Cache.Close() }()
	defer func() { _ = app.DB.Close() }()

	// 1. /healthz exposes cache status
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status=%d", rec.Code)
	}
	var hz struct {
		Data struct {
			Cache struct {
				Backend string `json:"backend"`
				RedisOK bool   `json:"redis_ok"`
			} `json:"cache"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &hz); err != nil {
		t.Fatalf("decode healthz: %v", err)
	}
	if hz.Data.Cache.Backend != "memory" || hz.Data.Cache.RedisOK {
		t.Fatalf("unexpected healthz cache: %+v", hz.Data.Cache)
	}

	// 2. index.html renders meta, strong ETag, Link preload headers, and supports 304 Not Modified
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || strings.HasPrefix(etag, "W/") {
		t.Fatalf("expected strong ETag on index.html, got %q", etag)
	}
	linkHdr := rec.Header().Get("Link")
	for _, want := range []string{
		"</assets/index-abc123.js>; rel=modulepreload; crossorigin",
		"</assets/vendor-def456.js>; rel=modulepreload; crossorigin",
		"</assets/index-abc123.css>; rel=preload; as=style; crossorigin",
	} {
		if !strings.Contains(linkHdr, want) {
			t.Fatalf("Link header %q missing %q", linkHdr, want)
		}
	}
	if !strings.Contains(rec.Body.String(), "<title>MeowPan</title>") {
		t.Fatalf("expected injected title, got %s", rec.Body.String())
	}

	// Conditional GET -> 304 Not Modified
	req304 := httptest.NewRequest(http.MethodGet, "/files", nil) // SPA fallback route
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("expected 304 empty body, got status=%d len=%d", rec304.Code, rec304.Body.Len())
	}

	// 3. Pre-compressed /assets/* served directly from memory for zstd, br, gzip, raw + 304
	var wg sync.WaitGroup
	for _, tc := range []struct {
		ae       string
		wantEnc  string
		wantBody string
		path     string
	}{
		{"gzip, deflate, br, zstd", "zstd", jsBody, "/assets/index-abc123.js"},
		{"gzip, br", "br", jsBody, "/assets/index-abc123.js"},
		{"gzip", "gzip", jsBody, "/assets/index-abc123.js"},
		{"", "", jsBody, "/assets/index-abc123.js"},
		{"zstd, br", "zstd", cssBody, "/assets/index-abc123.css"},
	} {
		tc := tc
		wg.Go(func() {
			r := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.ae != "" {
				r.Header.Set("Accept-Encoding", tc.ae)
			}
			w := httptest.NewRecorder()
			app.Handler.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Errorf("%s (%s): status=%d", tc.path, tc.ae, w.Code)
				return
			}
			if got := w.Header().Get("Content-Encoding"); got != tc.wantEnc {
				t.Errorf("%s (%s): Content-Encoding=%q want %q", tc.path, tc.ae, got, tc.wantEnc)
				return
			}
			if got := w.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
				t.Errorf("%s: Cache-Control=%q", tc.path, got)
			}
			if w.Header().Get("Content-Length") == "" {
				t.Errorf("%s (%s): missing Content-Length on pre-compressed asset", tc.path, tc.ae)
			}
			if !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Accept-Encoding") {
				t.Errorf("%s: Vary missing Accept-Encoding: %v", tc.path, w.Header().Values("Vary"))
			}
			if got := decompressSPA(t, tc.wantEnc, w.Body.Bytes()); got != tc.wantBody {
				t.Errorf("%s (%s): decompressed body mismatch", tc.path, tc.ae)
			}
		})
	}
	wg.Wait()

	// Remove the JS file from disk: cached asset must STILL serve from memory with zero disk I/O!
	if err := os.Remove(jsPath); err != nil {
		t.Fatal(err)
	}
	reqMem := httptest.NewRequest(http.MethodGet, "/assets/index-abc123.js", nil)
	reqMem.Header.Set("Accept-Encoding", "br")
	recMem := httptest.NewRecorder()
	app.Handler.ServeHTTP(recMem, reqMem)
	if recMem.Code != http.StatusOK || recMem.Header().Get("Content-Encoding") != "br" {
		t.Fatalf("expected memory-served br asset after disk delete, status=%d enc=%q", recMem.Code, recMem.Header().Get("Content-Encoding"))
	}
	assetETag := recMem.Header().Get("ETag")
	reqAsset304 := httptest.NewRequest(http.MethodGet, "/assets/index-abc123.js", nil)
	reqAsset304.Header.Set("If-None-Match", assetETag)
	recAsset304 := httptest.NewRecorder()
	app.Handler.ServeHTTP(recAsset304, reqAsset304)
	if recAsset304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 for asset ETag, got %d", recAsset304.Code)
	}

	// 4. /metrics exports cache Prometheus series
	reqMetrics := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	recMetrics := httptest.NewRecorder()
	app.Handler.ServeHTTP(recMetrics, reqMetrics)
	if recMetrics.Code != http.StatusOK {
		t.Fatalf("metrics status=%d", recMetrics.Code)
	}
	mBody := recMetrics.Body.String()
	for _, metric := range []string{
		`meowpan_cache_hits_total{tier="l1"}`,
		`meowpan_cache_hits_total{tier="l2"}`,
		`meowpan_cache_misses_total`,
		`meowpan_cache_redis_errors_total`,
	} {
		if !strings.Contains(mBody, metric) {
			t.Fatalf("/metrics missing %q:\n%s", metric, mBody)
		}
	}
}
