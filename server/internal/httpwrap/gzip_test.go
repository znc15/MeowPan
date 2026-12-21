package httpwrap

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

func gunzipBody(t *testing.T, data []byte) string {
	t.Helper()
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer func() { _ = gr.Close() }()
	raw, err := io.ReadAll(gr)
	if err != nil {
		t.Fatalf("read gunzipped body: %v", err)
	}
	return string(raw)
}

func TestGzipCompressesEligibleTypesAndSetsHeaders(t *testing.T) {
	payload := strings.Repeat(`{"key":"meowpan-gzip-payload"}`, 64)
	types := []string{
		"application/json; charset=utf-8",
		"text/html; charset=utf-8",
		"text/css",
		"application/javascript",
		"text/javascript",
		"text/plain; charset=utf-8",
		"application/yaml",
		"text/yaml",
		"image/svg+xml",
		"application/manifest+json",
		"application/xml",
	}
	for _, ct := range types {
		t.Run(ct, func(t *testing.T) {
			h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", ct)
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
				w.Header().Set("Accept-Ranges", "bytes")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, payload)
			}))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/files", nil)
			req.Header.Set("Accept-Encoding", "br, gzip;q=0.9")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
				t.Fatalf("Content-Encoding = %q, want gzip", got)
			}
			if got := rec.Header().Get("Content-Length"); got != "" {
				t.Fatalf("Content-Length should be stripped, got %q", got)
			}
			if got := rec.Header().Get("Accept-Ranges"); got != "" {
				t.Fatalf("Accept-Ranges should be stripped, got %q", got)
			}
			vary := headerTokenSet(strings.Join(rec.Header().Values("Vary"), ","))
			if !vary["Accept-Encoding"] {
				t.Fatalf("Vary missing Accept-Encoding: %v", rec.Header().Values("Vary"))
			}
			if got := gunzipBody(t, rec.Body.Bytes()); got != payload {
				t.Fatalf("gunzipped body mismatch: len=%d want=%d", len(got), len(payload))
			}
		})
	}
}

func TestGzipSkipRulesAndSafePathMatching(t *testing.T) {
	body := strings.Repeat("hello world ", 64)

	t.Run("skips HEAD, Range, missing/zero-q Accept-Encoding, pre-encoded, non-text, 204/206/304", func(t *testing.T) {
		cases := []struct {
			name     string
			method   string
			path     string
			ae       string
			rng      string
			ct       string
			preEnc   string
			status   int
			wantGzip bool
		}{
			{name: "no accept-encoding", method: http.MethodGet, path: "/api/v1/files", ae: "", ct: "application/json", status: 200, wantGzip: false},
			{name: "gzip q=0", method: http.MethodGet, path: "/api/v1/files", ae: "gzip;q=0", ct: "application/json", status: 200, wantGzip: false},
			{name: "gzip q=0.0", method: http.MethodGet, path: "/api/v1/files", ae: "br, gzip; q=0.0", ct: "application/json", status: 200, wantGzip: false},
			{name: "HEAD", method: http.MethodHead, path: "/api/v1/files", ae: "gzip", ct: "application/json", status: 200, wantGzip: false},
			{name: "Range request", method: http.MethodGet, path: "/api/v1/files", ae: "gzip", rng: "bytes=0-10", ct: "text/plain", status: 200, wantGzip: false},
			{name: "pre-encoded", method: http.MethodGet, path: "/api/v1/files", ae: "gzip", ct: "application/json", preEnc: "br", status: 200, wantGzip: false},
			{name: "binary octet-stream", method: http.MethodGet, path: "/api/v1/files", ae: "gzip", ct: "application/octet-stream", status: 200, wantGzip: false},
			{name: "image jpeg", method: http.MethodGet, path: "/api/v1/files", ae: "gzip", ct: "image/jpeg", status: 200, wantGzip: false},
			{name: "204 no content", method: http.MethodGet, path: "/api/v1/files", ae: "gzip", ct: "application/json", status: 204, wantGzip: false},
			{name: "206 partial", method: http.MethodGet, path: "/api/v1/files", ae: "gzip", ct: "text/plain", status: 206, wantGzip: false},
			{name: "304 not modified", method: http.MethodGet, path: "/api/v1/files", ae: "gzip", ct: "application/json", status: 304, wantGzip: false},
			{name: "skip /dav/", method: http.MethodGet, path: "/dav/docs/a.txt", ae: "gzip", ct: "text/plain", status: 200, wantGzip: false},
			{name: "skip /d/", method: http.MethodGet, path: "/d/token123", ae: "gzip", ct: "text/plain", status: 200, wantGzip: false},
			{name: "skip desktop windows", method: http.MethodGet, path: "/api/v1/desktop/windows", ae: "gzip", ct: "text/plain", status: 200, wantGzip: false},
			{name: "skip /download", method: http.MethodGet, path: "/api/v1/files/n1/download", ae: "gzip", ct: "text/plain", status: 200, wantGzip: false},
			{name: "skip /preview", method: http.MethodGet, path: "/api/v1/files/n1/preview", ae: "gzip", ct: "text/plain", status: 200, wantGzip: false},
			{name: "skip /thumbnail", method: http.MethodGet, path: "/api/v1/files/n1/thumbnail", ae: "gzip", ct: "text/plain", status: 200, wantGzip: false},
			{name: "skip /content", method: http.MethodPut, path: "/api/v1/files/n1/content", ae: "gzip", ct: "application/json", status: 200, wantGzip: false},
			{name: "skip /stream", method: http.MethodGet, path: "/api/v1/jobs/stream", ae: "gzip", ct: "text/plain", status: 200, wantGzip: false},
			{name: "skip /avatar", method: http.MethodPost, path: "/api/v1/auth/me/avatar", ae: "gzip", ct: "application/json", status: 200, wantGzip: false},
			{name: "skip /api/v1/avatars/{id}", method: http.MethodGet, path: "/api/v1/avatars/usr-1", ae: "gzip", ct: "image/svg+xml", status: 200, wantGzip: false},
			{name: "compress quota-preview JSON", method: http.MethodPost, path: "/api/v1/admin/users/quota-preview", ae: "gzip", ct: "application/json", status: 200, wantGzip: true},
			{name: "compress download-url JSON", method: http.MethodGet, path: "/api/v1/files/n1/download-url", ae: "gzip", ct: "application/json", status: 200, wantGzip: true},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if tc.ct != "" {
						w.Header().Set("Content-Type", tc.ct)
					}
					if tc.preEnc != "" {
						w.Header().Set("Content-Encoding", tc.preEnc)
					}
					w.WriteHeader(tc.status)
					if tc.status != http.StatusNoContent && tc.status != http.StatusNotModified && r.Method != http.MethodHead {
						_, _ = io.WriteString(w, body)
					}
				}))
				req := httptest.NewRequest(tc.method, tc.path, nil)
				if tc.ae != "" {
					req.Header.Set("Accept-Encoding", tc.ae)
				}
				if tc.rng != "" {
					req.Header.Set("Range", tc.rng)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)

				gotEnc := rec.Header().Get("Content-Encoding")
				if tc.wantGzip {
					if gotEnc != "gzip" {
						t.Fatalf("expected gzip, got Content-Encoding=%q", gotEnc)
					}
					if gunzipBody(t, rec.Body.Bytes()) != body {
						t.Fatalf("gunzipped body mismatch")
					}
				} else {
					if gotEnc == "gzip" {
						t.Fatalf("unexpected gzip compression for %s", tc.name)
					}
					if tc.status == 200 && tc.method != http.MethodHead && rec.Body.String() != body {
						t.Fatalf("plain body altered")
					}
				}
			})
		}
	})
}

func TestGzipMiddlewareFlushUnwrapVaryAndConcurrency(t *testing.T) {
	const origin = "https://pan.example.test"
	handler := Middleware(nil, nil, []string{origin}, "")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"id":%q,"pad":%q}`, r.URL.Query().Get("i"), strings.Repeat("x", 256))
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("ResponseController.Flush failed: %v", err)
		}
	}))

	var wg sync.WaitGroup
	for i := range 20 {
		idx := i
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/files?i=%d", idx), nil)
			req.Header.Set("Origin", origin)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
				t.Errorf("req %d: status=%d enc=%q", idx, rec.Code, rec.Header().Get("Content-Encoding"))
				return
			}
			vary := headerTokenSet(strings.Join(rec.Header().Values("Vary"), ","))
			if !vary["Origin"] || !vary["Accept-Encoding"] {
				t.Errorf("req %d: Vary=%v missing Origin or Accept-Encoding", idx, rec.Header().Values("Vary"))
			}
			want := fmt.Sprintf(`{"id":"%d","pad":"%s"}`, idx, strings.Repeat("x", 256))
			if got := gunzipBody(t, rec.Body.Bytes()); got != want {
				t.Errorf("req %d: body mismatch", idx)
			}
		})
	}
	wg.Wait()
}

func decodeBody(t *testing.T, encoding string, data []byte) string {
	t.Helper()
	switch encoding {
	case "gzip":
		return gunzipBody(t, data)
	case "br":
		raw, err := io.ReadAll(brotli.NewReader(bytes.NewReader(data)))
		if err != nil {
			t.Fatalf("brotli read: %v", err)
		}
		return string(raw)
	case "zstd":
		dec, err := zstd.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("zstd.NewReader: %v", err)
		}
		defer dec.Close()
		raw, err := io.ReadAll(dec)
		if err != nil {
			t.Fatalf("zstd read: %v", err)
		}
		return string(raw)
	default:
		return string(data)
	}
}

func TestNegotiateEncodingQValuesAndTieBreak(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{"", ""},
		{"identity", ""},
		{"*;q=0", ""},
		{"gzip, deflate, br, zstd", "zstd"},
		{"gzip, deflate, br", "br"},
		{"gzip, deflate", "gzip"},
		{"x-gzip", "gzip"},
		{"zstd;q=0.5, br;q=0.8, gzip;q=0.9", "gzip"},
		{"zstd;q=0.8, br;q=0.8, gzip;q=0.5", "zstd"},
		{"zstd;q=0, br;q=0.6, gzip;q=0.6", "br"},
		{"zstd;q=0, br;q=0, *;q=0.5", "gzip"},
		{"br;q=0, *;q=0.5", "zstd"},
		{"zstd;q=invalid, br;q=0.7", "br"},
		{"zstd;q=1.5, gzip;q=0.4", "gzip"},
	}
	for _, tc := range cases {
		if got := NegotiateEncoding(tc.header); got != tc.want {
			t.Errorf("NegotiateEncoding(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

func TestCompressMultiCodecRoundTripAndSkipRules(t *testing.T) {
	payload := strings.Repeat(`{"meow":"pan","items":[1,2,3,4,5],"status":"ok"}`, 48)
	baseHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, payload)
	})
	h := Compress(baseHandler)

	for _, tc := range []struct {
		ae   string
		want string
	}{
		{"gzip, br, zstd", "zstd"},
		{"gzip, br", "br"},
		{"gzip", "gzip"},
		{"zstd;q=0.3, br;q=0.9, gzip;q=0.5", "br"},
		{"zstd;q=0, br;q=0, gzip;q=0", ""},
	} {
		t.Run("ae="+tc.ae, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/files", nil)
			req.Header.Set("Accept-Encoding", tc.ae)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if got := rec.Header().Get("Content-Encoding"); got != tc.want {
				t.Fatalf("Content-Encoding = %q, want %q", got, tc.want)
			}
			if tc.want != "" {
				vary := headerTokenSet(strings.Join(rec.Header().Values("Vary"), ","))
				if !vary["Accept-Encoding"] {
					t.Fatalf("Vary missing Accept-Encoding: %v", rec.Header().Values("Vary"))
				}
				if rec.Header().Get("Content-Length") != "" {
					t.Fatalf("Content-Length should be stripped")
				}
			}
			if got := decodeBody(t, tc.want, rec.Body.Bytes()); got != payload {
				t.Fatalf("decoded body mismatch for %q", tc.want)
			}
		})
	}

	// Verify Range, streaming path, 204, and 304 bypasses under Compress.
	for _, tc := range []struct {
		name   string
		path   string
		rng    string
		status int
	}{
		{"range", "/api/v1/files", "bytes=0-10", http.StatusOK},
		{"stream", "/api/v1/jobs/stream", "", http.StatusOK},
		{"download", "/api/v1/files/n1/download", "", http.StatusOK},
		{"204", "/api/v1/files", "", http.StatusNoContent},
		{"304", "/api/v1/files", "", http.StatusNotModified},
	} {
		t.Run("bypass_"+tc.name, func(t *testing.T) {
			bh := Compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				if tc.status == http.StatusOK {
					_, _ = io.WriteString(w, payload)
				}
			}))
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Accept-Encoding", "zstd, br, gzip")
			if tc.rng != "" {
				req.Header.Set("Range", tc.rng)
			}
			rec := httptest.NewRecorder()
			bh.ServeHTTP(rec, req)
			if got := rec.Header().Get("Content-Encoding"); got != "" {
				t.Fatalf("expected bypass, got Content-Encoding=%q", got)
			}
		})
	}
}

func TestCompressConcurrentMultiCodecFlushAndUnwrap(t *testing.T) {
	handler := Middleware(nil, nil, []string{"https://pan.example.test"}, "")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"codec":%q,"i":%q,"pad":%q}`, r.URL.Query().Get("c"), r.URL.Query().Get("i"), strings.Repeat("meow", 64))
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush failed: %v", err)
		}
	}))

	codecs := []string{"zstd", "br", "gzip"}
	var wg sync.WaitGroup
	for i := range 30 {
		idx := i
		codec := codecs[idx%len(codecs)]
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/files?c=%s&i=%d", codec, idx), nil)
			req.Header.Set("Accept-Encoding", codec)
			req.Header.Set("Origin", "https://pan.example.test")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != codec {
				t.Errorf("req %d (%s): status=%d enc=%q", idx, codec, rec.Code, rec.Header().Get("Content-Encoding"))
				return
			}
			want := fmt.Sprintf(`{"codec":%q,"i":"%d","pad":%q}`, codec, idx, strings.Repeat("meow", 64))
			if got := decodeBody(t, codec, rec.Body.Bytes()); got != want {
				t.Errorf("req %d (%s): decoded mismatch", idx, codec)
			}
		})
	}
	wg.Wait()
}
