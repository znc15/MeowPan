package httpwrap

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

type compressWriter interface {
	Write([]byte) (int, error)
	Flush() error
	Close() error
	Reset(io.Writer)
}

// Pooled compressors for dynamic responses. Zstd uses concurrency=1 to avoid
// spawning background goroutines per pooled encoder.
var (
	gzipWriterPool = sync.Pool{New: func() any {
		return gzip.NewWriter(io.Discard)
	}}
	brotliWriterPool = sync.Pool{New: func() any {
		return brotli.NewWriterLevel(io.Discard, 4)
	}}
	zstdWriterPool = sync.Pool{New: func() any {
		enc, _ := zstd.NewWriter(io.Discard,
			zstd.WithEncoderLevel(zstd.SpeedDefault),
			zstd.WithEncoderConcurrency(1),
		)
		return enc
	}}
)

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

// NegotiateEncoding selects the best supported content-coding ("zstd", "br", or
// "gzip") from an RFC 9110 Accept-Encoding header value using q-values and the
// tie-break preference zstd > br > gzip. Returns "" when none is acceptable.
func NegotiateEncoding(header string) string {
	return negotiateFrom(header, []string{"zstd", "br", "gzip"})
}

func negotiateFrom(header string, preferred []string) string {
	if strings.TrimSpace(header) == "" {
		return ""
	}
	explicit := make(map[string]float64, 4)
	hasWildcard := false
	wildcardQ := 0.0

	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(part, ";")
		coding := strings.ToLower(strings.TrimSpace(fields[0]))
		if coding == "" {
			continue
		}
		if coding == "x-gzip" {
			coding = "gzip"
		}
		q := 1.0
		valid := true
		for _, param := range fields[1:] {
			key, value, hasEq := strings.Cut(strings.TrimSpace(param), "=")
			if !hasEq || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil || parsed < 0 || parsed > 1 {
				valid = false
				break
			}
			q = parsed
		}
		if !valid {
			continue
		}
		if coding == "*" {
			if !hasWildcard || q > wildcardQ {
				hasWildcard = true
				wildcardQ = q
			}
			continue
		}
		if prev, exists := explicit[coding]; !exists || q > prev {
			explicit[coding] = q
		}
	}

	bestCodec := ""
	bestQ := 0.0
	for _, codec := range preferred {
		q := 0.0
		if v, ok := explicit[codec]; ok {
			q = v
		} else if hasWildcard {
			q = wildcardQ
		}
		if q > bestQ {
			bestQ = q
			bestCodec = codec
		}
	}
	return bestCodec
}

// acceptsGzip reports whether the client offered gzip with a non-zero weight.
func acceptsGzip(header string) bool {
	return negotiateFrom(header, []string{"gzip"}) == "gzip"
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

func getCompressor(encoding string, dst io.Writer) compressWriter {
	switch encoding {
	case "zstd":
		w := zstdWriterPool.Get().(*zstd.Encoder)
		w.Reset(dst)
		return w
	case "br":
		w := brotliWriterPool.Get().(*brotli.Writer)
		w.Reset(dst)
		return w
	case "gzip":
		w := gzipWriterPool.Get().(*gzip.Writer)
		w.Reset(dst)
		return w
	default:
		return nil
	}
}

func putCompressor(encoding string, w compressWriter) {
	if w == nil {
		return
	}
	w.Reset(io.Discard)
	switch encoding {
	case "zstd":
		zstdWriterPool.Put(w)
	case "br":
		brotliWriterPool.Put(w)
	case "gzip":
		gzipWriterPool.Put(w)
	}
}

// compressResponseWriter defers header finalization until status/Content-Type
// are known, negotiating zstd, br, or gzip transparently.
type compressResponseWriter struct {
	http.ResponseWriter
	encoding   string
	status     int
	wroteHead  bool
	cw         compressWriter
	compressed bool
	skip       bool
}

func (w *compressResponseWriter) Header() http.Header {
	return w.ResponseWriter.Header()
}

func (w *compressResponseWriter) WriteHeader(code int) {
	if w.wroteHead {
		return
	}
	w.status = code
	w.wroteHead = true
	if !w.shouldCompress() {
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *compressResponseWriter) shouldCompress() bool {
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
	cw := getCompressor(w.encoding, w.ResponseWriter)
	if cw == nil {
		w.skip = true
		return false
	}
	h.Del("Content-Length")
	h.Del("Accept-Ranges")
	h.Set("Content-Encoding", w.encoding)
	appendVary(h, "Accept-Encoding")
	w.compressed = true
	w.cw = cw
	w.ResponseWriter.WriteHeader(w.status)
	return true
}

func (w *compressResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHead {
		w.WriteHeader(http.StatusOK)
	} else {
		w.shouldCompress()
	}
	if w.compressed {
		return w.cw.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// Flush forwards partial output so SSE and long-poll handlers still stream.
func (w *compressResponseWriter) Flush() {
	if w.compressed && w.cw != nil {
		_ = w.cw.Flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (w *compressResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// close finishes the compressed stream and returns the writer to its pool.
func (w *compressResponseWriter) close() {
	if !w.compressed || w.cw == nil {
		return
	}
	_ = w.cw.Close()
	putCompressor(w.encoding, w.cw)
	w.cw = nil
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

func wrapEncoding(next http.Handler, selectEncoding func(string) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.Header.Get("Range") != "" || isStreamPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		enc := selectEncoding(strings.Join(r.Header.Values("Accept-Encoding"), ","))
		if enc == "" {
			next.ServeHTTP(w, r)
			return
		}
		cw := &compressResponseWriter{
			ResponseWriter: w,
			encoding:       enc,
			status:         http.StatusOK,
		}
		defer cw.close()
		next.ServeHTTP(cw, r)
	})
}

// Compress negotiates zstd > br > gzip compression for eligible text responses.
// Streamed, ranged, and already encoded responses pass through untouched.
func Compress(next http.Handler) http.Handler {
	return wrapEncoding(next, NegotiateEncoding)
}

// Gzip compresses eligible text responses using gzip. Streamed, ranged, and
// already encoded responses pass through untouched.
func Gzip(next http.Handler) http.Handler {
	return wrapEncoding(next, func(header string) string {
		if acceptsGzip(header) {
			return "gzip"
		}
		return ""
	})
}
