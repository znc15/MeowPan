package httpwrap

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// gzipWriterPool reuses compressors across requests; a gzip.Writer allocates a
// large window state and requests here are short.
var gzipWriterPool = sync.Pool{New: func() any {
	return gzip.NewWriter(io.Discard)
}}

// streamPathPrefixes are route prefixes whose bodies are downloads, WebDAV,
// or binary media that must bypass response compression.
var streamPathPrefixes = []string{
	"/dav/",
	"/d/",
	"/api/v1/desktop/windows",
	"/api/v1/avatars/",
	"/avatars/",
}

// streamPathSegments are trailing or intermediate route segments for downloads,
// previews, thumbnails, raw content, SSE streams, and avatars.
var streamPathSegments = []string{
	"/download",
	"/preview",
	"/thumbnail",
	"/content",
	"/stream",
	"/avatar",
}

// compressibleTypes is matched against the base media type of the response.
var compressibleTypes = map[string]struct{}{
	"application/json":          {},
	"text/html":                 {},
	"text/css":                  {},
	"application/javascript":    {},
	"text/javascript":           {},
	"text/plain":                {},
	"application/yaml":          {},
	"text/yaml":                 {},
	"image/svg+xml":             {},
	"application/manifest+json": {},
	"application/xml":           {},
}

// acceptsGzip reports whether the client offered gzip with a non-zero weight.
func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(part, ";")
		if !strings.EqualFold(strings.TrimSpace(fields[0]), "gzip") {
			continue
		}
		for _, param := range fields[1:] {
			key, value, hasEq := strings.Cut(strings.TrimSpace(param), "=")
			if !hasEq || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil || q <= 0 {
				return false
			}
		}
		return true
	}
	return false
}

func isStreamPath(path string) bool {
	for _, prefix := range streamPathPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	for _, seg := range streamPathSegments {
		if strings.HasSuffix(path, seg) || strings.Contains(path, seg+"/") {
			return true
		}
	}
	return false
}

func compressible(contentType string) bool {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(contentType)), ";")
	_, ok := compressibleTypes[strings.TrimSpace(base)]
	return ok
}

// gzipResponseWriter defers every header decision until the handler writes its
// first byte, so it can decide from the final status and Content-Type.
type gzipResponseWriter struct {
	http.ResponseWriter
	status     int
	wroteHead  bool
	gz         *gzip.Writer
	compressed bool
	skip       bool
}

func (w *gzipResponseWriter) Header() http.Header {
	return w.ResponseWriter.Header()
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.wroteHead {
		return
	}
	w.status = code
	w.wroteHead = true
	if !w.shouldCompress() {
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *gzipResponseWriter) shouldCompress() bool {
	if w.skip || w.compressed {
		return w.compressed
	}
	h := w.ResponseWriter.Header()
	if h.Get("Content-Encoding") != "" {
		w.skip = true
		return false
	}
	switch {
	case w.status >= 100 && w.status < 200, w.status == http.StatusNoContent,
		w.status == http.StatusPartialContent, w.status == http.StatusNotModified:
		w.skip = true
		return false
	}
	if !compressible(h.Get("Content-Type")) {
		w.skip = true
		return false
	}
	h.Del("Content-Length")
	h.Del("Accept-Ranges")
	h.Set("Content-Encoding", "gzip")
	appendVary(h, "Accept-Encoding")
	w.compressed = true
	w.gz = gzipWriterPool.Get().(*gzip.Writer)
	w.gz.Reset(w.ResponseWriter)
	w.ResponseWriter.WriteHeader(w.status)
	return true
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHead {
		w.WriteHeader(http.StatusOK)
	} else {
		w.shouldCompress()
	}
	if w.compressed {
		return w.gz.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// Flush forwards partial output so SSE and long-poll handlers still stream.
func (w *gzipResponseWriter) Flush() {
	if w.compressed {
		_ = w.gz.Flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// close finishes the compressed stream and returns the writer to the pool.
func (w *gzipResponseWriter) close() {
	if !w.compressed {
		return
	}
	_ = w.gz.Close()
	w.gz.Reset(io.Discard)
	gzipWriterPool.Put(w.gz)
	w.gz = nil
}

func appendVary(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, item := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(item), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

// Gzip compresses eligible text responses. Streamed, ranged, and already
// encoded responses pass through untouched.
func Gzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.Header.Get("Range") != "" ||
			isStreamPath(r.URL.Path) || !acceptsGzip(strings.Join(r.Header.Values("Accept-Encoding"), ",")) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w, status: http.StatusOK}
		defer gw.close()
		next.ServeHTTP(gw, r)
	})
}
