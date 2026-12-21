package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/sync/singleflight"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	maxPrecompressedAssetBytes = 16 << 20
	maxPreloadLinkHeaders      = 12
)

var (
	titleTagPattern        = regexp.MustCompile(`(?is)<title>.*?</title>`)
	htmlTagPattern         = regexp.MustCompile(`(?is)<(script|link)\b[^>]*>`)
	htmlAttrPattern        = regexp.MustCompile(`(?is)\b([a-zA-Z0-9_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+))`)
	crossoriginAttrPattern = regexp.MustCompile(`(?i)\bcrossorigin(?:\s*=|\s|>|/)`)
	precompressExtSet      = map[string]string{
		".js":          "text/javascript; charset=utf-8",
		".css":         "text/css; charset=utf-8",
		".svg":         "image/svg+xml",
		".json":        "application/json; charset=utf-8",
		".webmanifest": "application/manifest+json",
	}
)

func injectSiteMeta(raw []byte, st db.SiteSettings) []byte {
	doc := string(raw)
	title := strings.TrimSpace(st.SiteSEOTitle)
	if title == "" {
		name := strings.TrimSpace(st.SiteName)
		if name == "" {
			name = "MeowPan"
		}
		if sub := strings.TrimSpace(st.SiteSubtitle); sub != "" {
			title = name + " - " + sub
		} else {
			title = name
		}
	}
	escapedTitle := html.EscapeString(title)
	if titleTagPattern.MatchString(doc) {
		doc = titleTagPattern.ReplaceAllString(doc, "<title>"+escapedTitle+"</title>")
	}
	var headTags strings.Builder
	desc := strings.TrimSpace(st.SiteSEODescription)
	if desc == "" {
		desc = strings.TrimSpace(st.SiteSubtitle)
	}
	if desc != "" {
		headTags.WriteString(`<meta name="description" content="` + html.EscapeString(desc) + `">`)
	}
	if kw := strings.TrimSpace(st.SiteSEOKeywords); kw != "" {
		headTags.WriteString(`<meta name="keywords" content="` + html.EscapeString(kw) + `">`)
	}
	if fav := strings.TrimSpace(st.SiteFavicon); fav != "" {
		headTags.WriteString(`<link rel="icon" href="` + html.EscapeString(fav) + `">`)
	}
	if icon192 := strings.TrimSpace(st.SiteIcon192); icon192 != "" {
		headTags.WriteString(`<link rel="apple-touch-icon" href="` + html.EscapeString(icon192) + `">`)
	}
	if headTags.Len() > 0 {
		if idx := strings.Index(strings.ToLower(doc), "</head>"); idx >= 0 {
			doc = doc[:idx] + headTags.String() + doc[idx:]
		}
	}
	return []byte(doc)
}

func isSafePreloadTarget(target string) bool {
	if target == "" || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
		return false
	}
	if strings.ContainsAny(target, " \t\r\n<>;,") {
		return false
	}
	return true
}

func parseTagAttrs(tag string) map[string]string {
	attrs := make(map[string]string, 4)
	for _, m := range htmlAttrPattern.FindAllStringSubmatch(tag, -1) {
		key := strings.ToLower(m[1])
		val := m[2]
		if val == "" {
			val = m[3]
		}
		if val == "" {
			val = m[4]
		}
		attrs[key] = html.UnescapeString(strings.TrimSpace(val))
	}
	return attrs
}

// extractPreloadLinks scans index.html once and builds HTTP Link preload hints
// for module scripts and stylesheets.
func extractPreloadLinks(raw []byte) string {
	matches := htmlTagPattern.FindAllStringSubmatch(string(raw), -1)
	if len(matches) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, 8)
	links := make([]string, 0, 8)
	addLink := func(entry string) {
		if len(links) >= maxPreloadLinkHeaders {
			return
		}
		if _, dup := seen[entry]; dup {
			return
		}
		seen[entry] = struct{}{}
		links = append(links, entry)
	}
	for _, m := range matches {
		tagName := strings.ToLower(m[1])
		attrs := parseTagAttrs(m[0])
		switch tagName {
		case "script":
			if strings.EqualFold(attrs["type"], "module") && isSafePreloadTarget(attrs["src"]) {
				addLink("<" + attrs["src"] + ">; rel=modulepreload; crossorigin")
			}
		case "link":
			rel := strings.ToLower(attrs["rel"])
			href := attrs["href"]
			if !isSafePreloadTarget(href) {
				continue
			}
			switch rel {
			case "modulepreload":
				addLink("<" + href + ">; rel=modulepreload; crossorigin")
			case "stylesheet":
				entry := "<" + href + ">; rel=preload; as=style"
				if crossoriginAttrPattern.MatchString(m[0]) {
					entry += "; crossorigin"
				}
				addLink(entry)
			}
		}
	}
	return strings.Join(links, ", ")
}

type precompressedAsset struct {
	contentType string
	etag        string
	modTime     time.Time
	raw         []byte
	gzip        []byte
	br          []byte
	zstd        []byte
}

type spaServer struct {
	staticFS    fs.FS
	database    *db.DB
	cfg         *config.Config
	immutableFS bool

	rawMu       sync.RWMutex
	rawLoaded   bool
	rawHTML     []byte
	rawHash     string
	rawModTime  time.Time
	rawSize     int64
	preloadLink string

	renderMu   sync.RWMutex
	renderKey  string
	rendered   []byte
	renderETag string

	assetsMu sync.RWMutex
	assets   map[string]*precompressedAsset
	assetSF  singleflight.Group
}

func newSPAServer(staticFS fs.FS, database *db.DB, cfg *config.Config, immutableFS bool) *spaServer {
	return &spaServer{
		staticFS:    staticFS,
		database:    database,
		cfg:         cfg,
		immutableFS: immutableFS,
		assets:      make(map[string]*precompressedAsset),
	}
}

func strongETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func spaETagMatches(headers []string, etag string) bool {
	if etag == "" || len(headers) == 0 {
		return false
	}
	for _, hdr := range headers {
		for _, part := range strings.Split(hdr, ",") {
			tag := strings.TrimSpace(part)
			if tag == "*" || tag == etag || strings.TrimPrefix(tag, "W/") == etag {
				return true
			}
		}
	}
	return false
}

func addVaryHeader(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, item := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(item), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

func (s *spaServer) loadRawIndex() ([]byte, string, string, error) {
	if s.immutableFS {
		s.rawMu.RLock()
		if s.rawLoaded {
			raw, hash, link := s.rawHTML, s.rawHash, s.preloadLink
			s.rawMu.RUnlock()
			return raw, hash, link, nil
		}
		s.rawMu.RUnlock()
	}

	idx, err := s.staticFS.Open("index.html")
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = idx.Close() }()

	var modTime time.Time
	var size int64 = -1
	if info, statErr := idx.Stat(); statErr == nil {
		modTime = info.ModTime()
		size = info.Size()
		s.rawMu.RLock()
		if s.rawLoaded && s.rawSize == size && s.rawModTime.Equal(modTime) {
			raw, hash, link := s.rawHTML, s.rawHash, s.preloadLink
			s.rawMu.RUnlock()
			return raw, hash, link, nil
		}
		s.rawMu.RUnlock()
	}

	data, err := io.ReadAll(idx)
	if err != nil {
		return nil, "", "", err
	}
	sum := sha256.Sum256(data)
	rawHash := hex.EncodeToString(sum[:16])
	link := extractPreloadLinks(data)

	s.rawMu.Lock()
	s.rawHTML = data
	s.rawHash = rawHash
	s.rawModTime = modTime
	s.rawSize = size
	s.preloadLink = link
	s.rawLoaded = true
	s.rawMu.Unlock()
	return data, rawHash, link, nil
}

func metaSettingsKey(rawHash string, st db.SiteSettings) string {
	var b strings.Builder
	b.Grow(len(rawHash) + 128)
	b.WriteString(rawHash)
	for _, field := range []string{
		st.SiteSEOTitle,
		st.SiteName,
		st.SiteSubtitle,
		st.SiteSEODescription,
		st.SiteSEOKeywords,
		st.SiteFavicon,
		st.SiteIcon192,
	} {
		b.WriteByte(0)
		b.WriteString(field)
	}
	return b.String()
}

func (s *spaServer) renderIndex(ctx context.Context) (data []byte, etag string, linkHeader string, err error) {
	raw, rawHash, link, err := s.loadRawIndex()
	if err != nil {
		return nil, "", "", err
	}
	var st db.SiteSettings
	hasSettings := false
	if s.database != nil {
		if loaded, sErr := db.Settings(ctx, s.database, s.cfg); sErr == nil {
			st = loaded
			hasSettings = true
		}
	}
	key := rawHash
	if hasSettings {
		key = metaSettingsKey(rawHash, st)
	}

	s.renderMu.RLock()
	if s.renderKey == key && len(s.rendered) > 0 {
		data, etag = s.rendered, s.renderETag
		s.renderMu.RUnlock()
		return data, etag, link, nil
	}
	s.renderMu.RUnlock()

	rendered := raw
	if hasSettings {
		rendered = injectSiteMeta(raw, st)
	}
	tag := strongETag(rendered)

	s.renderMu.Lock()
	s.renderKey = key
	s.rendered = rendered
	s.renderETag = tag
	s.renderMu.Unlock()
	return rendered, tag, link, nil
}

func (s *spaServer) serveIndex(w http.ResponseWriter, r *http.Request) {
	data, etag, linkHeader, err := s.renderIndex(r.Context())
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "前端静态资源未就绪", false))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etag)
	if linkHeader != "" {
		w.Header().Set("Link", linkHeader)
	}
	if spaETagMatches(r.Header.Values("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func compressAllCodecs(raw []byte) (gzOut, brOut, zstdOut []byte) {
	var gzBuf bytes.Buffer
	if gw, err := gzip.NewWriterLevel(&gzBuf, 6); err == nil {
		_, _ = gw.Write(raw)
		if gw.Close() == nil {
			gzOut = gzBuf.Bytes()
		}
	}

	var brBuf bytes.Buffer
	bw := brotli.NewWriterLevel(&brBuf, 6)
	_, _ = bw.Write(raw)
	if bw.Close() == nil {
		brOut = brBuf.Bytes()
	}

	var zBuf bytes.Buffer
	if zw, err := zstd.NewWriter(&zBuf,
		zstd.WithEncoderLevel(zstd.SpeedBetterCompression),
		zstd.WithEncoderConcurrency(1),
	); err == nil {
		_, _ = zw.Write(raw)
		if zw.Close() == nil {
			zstdOut = zBuf.Bytes()
		}
	}
	return gzOut, brOut, zstdOut
}

func (s *spaServer) getOrLoadPrecompressedAsset(clean string) (*precompressedAsset, bool) {
	if !strings.HasPrefix(clean, "assets/") {
		return nil, false
	}
	ext := strings.ToLower(path.Ext(clean))
	fallbackCT, eligible := precompressExtSet[ext]
	if !eligible {
		return nil, false
	}

	s.assetsMu.RLock()
	cached, ok := s.assets[clean]
	s.assetsMu.RUnlock()
	if ok {
		return cached, true
	}

	val, err, _ := s.assetSF.Do(clean, func() (any, error) {
		s.assetsMu.RLock()
		if existing, exists := s.assets[clean]; exists {
			s.assetsMu.RUnlock()
			return existing, nil
		}
		s.assetsMu.RUnlock()

		f, err := s.staticFS.Open(clean)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		info, err := f.Stat()
		if err != nil || info.IsDir() || info.Size() > maxPrecompressedAssetBytes {
			return nil, fs.ErrInvalid
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxPrecompressedAssetBytes+1))
		if err != nil || int64(len(raw)) > maxPrecompressedAssetBytes {
			return nil, fs.ErrInvalid
		}
		ct := mime.TypeByExtension(ext)
		if ct == "" {
			ct = fallbackCT
		}
		gzData, brData, zstdData := compressAllCodecs(raw)
		entry := &precompressedAsset{
			contentType: ct,
			etag:        strongETag(raw),
			modTime:     info.ModTime(),
			raw:         raw,
			gzip:        gzData,
			br:          brData,
			zstd:        zstdData,
		}
		s.assetsMu.Lock()
		s.assets[clean] = entry
		s.assetsMu.Unlock()
		return entry, nil
	})
	if err != nil || val == nil {
		return nil, false
	}
	return val.(*precompressedAsset), true
}

func (s *spaServer) servePrecompressedAsset(w http.ResponseWriter, r *http.Request, clean string, asset *precompressedAsset) {
	h := w.Header()
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("ETag", asset.etag)
	addVaryHeader(h, "Accept-Encoding")
	h.Set("Content-Type", asset.contentType)

	if spaETagMatches(r.Header.Values("If-None-Match"), asset.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Header.Get("Range") != "" {
		http.ServeContent(w, r, path.Base(clean), asset.modTime, bytes.NewReader(asset.raw))
		return
	}

	payload := asset.raw
	switch httpwrap.NegotiateEncoding(strings.Join(r.Header.Values("Accept-Encoding"), ",")) {
	case "zstd":
		if len(asset.zstd) > 0 {
			payload = asset.zstd
			h.Set("Content-Encoding", "zstd")
		}
	case "br":
		if len(asset.br) > 0 {
			payload = asset.br
			h.Set("Content-Encoding", "br")
		}
	case "gzip":
		if len(asset.gzip) > 0 {
			payload = asset.gzip
			h.Set("Content-Encoding", "gzip")
		}
	}

	h.Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(payload)
	}
}

// registerSPAFS serves either embedded or external Vite dist assets with
// pre-compressed /assets/* caching, cached meta-injected index.html, and SPA
// history fallback.
func registerSPAFS(mux *http.ServeMux, staticFS fs.FS, database *db.DB, cfg *config.Config, immutableFS bool) {
	spa := newSPAServer(staticFS, database, cfg, immutableFS)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/oauth/") || r.URL.Path == "/metrics" {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "接口不存在", false))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusMethodNotAllowed, domain.CodeInvalidArgument, "不支持的请求方法", false))
			return
		}

		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" || clean == "." || clean == "index.html" {
			spa.serveIndex(w, r)
			return
		}

		// Fast path: immutable /assets/* served directly from pre-compressed memory cache.
		if asset, ok := spa.getOrLoadPrecompressedAsset(clean); ok {
			spa.servePrecompressedAsset(w, r, clean, asset)
			return
		}

		// Try exact static asset from FS
		if f, err := staticFS.Open(clean); err == nil {
			defer func() { _ = f.Close() }()
			if info, statErr := f.Stat(); statErr == nil && !info.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				if ct := mime.TypeByExtension(path.Ext(clean)); ct != "" {
					w.Header().Set("Content-Type", ct)
				}
				if rs, ok := f.(io.ReadSeeker); ok {
					http.ServeContent(w, r, info.Name(), info.ModTime(), rs)
					return
				}
				data, _ := io.ReadAll(f)
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write(data)
				}
				return
			}
		}

		// SPA history fallback -> serve index.html
		spa.serveIndex(w, r)
	})
}
