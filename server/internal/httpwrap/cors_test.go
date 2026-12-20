package httpwrap

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func headerTokenSet(raw string) map[string]bool {
	out := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		if tok := strings.TrimSpace(part); tok != "" {
			out[tok] = true
		}
	}
	return out
}

func TestMiddlewareCORSDownloadHeaders(t *testing.T) {
	const allowedOrigin = "https://pan.example.test"
	const disallowedOrigin = "https://untrusted.example.test"

	nextCalled := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled++
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("ETag", `"3"`)
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes 0-3/10")
			w.WriteHeader(http.StatusPartialContent)
			if r.Method != http.MethodHead {
				_, _ = w.Write([]byte("abcd"))
			}
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	handler := Middleware(nil, nil, []string{allowedOrigin + "/"}, "")(next)

	// Allowed origin preflight OPTIONS for resumable download headers and HEAD/GET.
	preflight := httptest.NewRequest(http.MethodOptions, "/api/v1/files/node-1/download", nil)
	preflight.Header.Set("Origin", allowedOrigin)
	preflight.Header.Set("Access-Control-Request-Method", http.MethodGet)
	preflight.Header.Set("Access-Control-Request-Headers", "Range, If-Range, If-Match")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, preflight)
	if rec.Code != http.StatusNoContent || nextCalled != 0 {
		t.Fatalf("preflight code=%d nextCalled=%d", rec.Code, nextCalled)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != allowedOrigin || rec.Header().Get("Access-Control-Allow-Credentials") != "true" || rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("unexpected preflight CORS base headers: %v", rec.Header())
	}
	allowHeaders := headerTokenSet(rec.Header().Get("Access-Control-Allow-Headers"))
	for _, want := range []string{"Range", "If-Range", "If-Match", "Authorization", "Content-Type", "X-CSRF-Token", "X-Request-Id", "Idempotency-Key", "X-Upload-Batch"} {
		if !allowHeaders[want] {
			t.Fatalf("Access-Control-Allow-Headers missing %q: %q", want, rec.Header().Get("Access-Control-Allow-Headers"))
		}
	}
	exposeHeaders := headerTokenSet(rec.Header().Get("Access-Control-Expose-Headers"))
	for _, want := range []string{"Content-Range", "Accept-Ranges", "ETag"} {
		if !exposeHeaders[want] {
			t.Fatalf("Access-Control-Expose-Headers missing %q: %q", want, rec.Header().Get("Access-Control-Expose-Headers"))
		}
	}
	allowMethods := headerTokenSet(rec.Header().Get("Access-Control-Allow-Methods"))
	for _, want := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		if !allowMethods[want] {
			t.Fatalf("Access-Control-Allow-Methods missing %q: %q", want, rec.Header().Get("Access-Control-Allow-Methods"))
		}
	}

	// Allowed origin actual GET (206) and HEAD (200) expose Content-Range, Accept-Ranges, ETag.
	for _, tc := range []struct {
		method string
		rng    string
		want   int
	}{
		{http.MethodGet, "bytes=0-3", http.StatusPartialContent},
		{http.MethodHead, "", http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, "/api/v1/files/node-1/download", nil)
		req.Header.Set("Origin", allowedOrigin)
		if tc.rng != "" {
			req.Header.Set("Range", tc.rng)
		}
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, req)
		if r.Code != tc.want {
			t.Fatalf("%s status=%d want=%d", tc.method, r.Code, tc.want)
		}
		if r.Header().Get("Access-Control-Allow-Origin") != allowedOrigin || r.Header().Get("Access-Control-Allow-Credentials") != "true" {
			t.Fatalf("%s missing allow origin/credentials: %v", tc.method, r.Header())
		}
		exposed := headerTokenSet(r.Header().Get("Access-Control-Expose-Headers"))
		for _, want := range []string{"Content-Range", "Accept-Ranges", "ETag"} {
			if !exposed[want] {
				t.Fatalf("%s Access-Control-Expose-Headers missing %q: %q", tc.method, want, r.Header().Get("Access-Control-Expose-Headers"))
			}
		}
	}

	// Disallowed origin and requests without Origin must not receive CORS headers.
	for _, origin := range []string{disallowedOrigin, ""} {
		for _, method := range []string{http.MethodOptions, http.MethodGet, http.MethodHead} {
			req := httptest.NewRequest(method, "/api/v1/files/node-1/download", nil)
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			r := httptest.NewRecorder()
			handler.ServeHTTP(r, req)
			for _, h := range []string{
				"Access-Control-Allow-Origin",
				"Access-Control-Allow-Credentials",
				"Access-Control-Allow-Headers",
				"Access-Control-Expose-Headers",
				"Access-Control-Allow-Methods",
			} {
				if got := r.Header().Get(h); got != "" {
					t.Fatalf("origin=%q method=%s unexpectedly set %s=%q", origin, method, h, got)
				}
			}
		}
	}
}
