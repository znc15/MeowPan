package storage

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/meowpan/server/internal/domain"
)

// WebDAVConfig configures a WebDAV storage backend.
type WebDAVConfig struct {
	Endpoint string
	Bucket   string
	Prefix   string
	Username string
	Password string
	Token    string
	AuthType string
}

// WebDAVDriver implements domain.StorageDriver against WebDAV servers.
type WebDAVDriver struct {
	cfg       WebDAVConfig
	client    *http.Client
	base      *url.URL
	baseErr   error
	prefix    string
	bucket    string
	useBearer bool
}

var _ domain.StorageDriver = (*WebDAVDriver)(nil)

// NewWebDAVDriver creates a WebDAV storage driver.
func NewWebDAVDriver(cfg WebDAVConfig, clients ...*http.Client) *WebDAVDriver {
	d := &WebDAVDriver{cfg: cfg}
	if len(clients) > 0 && clients[0] != nil {
		d.client = clients[0]
	} else {
		d.client = &http.Client{Timeout: 5 * time.Minute}
	}
	d.prefix = normalizePrefix(cfg.Prefix)
	d.bucket = strings.Trim(strings.TrimSpace(cfg.Bucket), "/")
	ep := strings.TrimSpace(cfg.Endpoint)
	if ep == "" {
		d.baseErr = errors.New("webdav endpoint is not configured")
	} else {
		if !strings.Contains(ep, "://") {
			ep = "https://" + ep
		}
		u, err := url.Parse(ep)
		if err != nil {
			d.baseErr = fmt.Errorf("invalid webdav endpoint: %w", err)
		} else if u.Scheme == "" || u.Host == "" {
			d.baseErr = errors.New("invalid webdav endpoint: missing scheme or host")
		} else {
			u.Path = strings.TrimRight(u.Path, "/")
			u.RawQuery = ""
			u.Fragment = ""
			d.base = u
		}
	}
	authType := strings.ToLower(strings.TrimSpace(cfg.AuthType))
	switch authType {
	case "bearer", "token":
		d.useBearer = true
	case "basic":
		d.useBearer = false
	default:
		if strings.TrimSpace(cfg.Username) != "" || strings.TrimSpace(cfg.Password) != "" {
			d.useBearer = false
		} else if strings.TrimSpace(cfg.Token) != "" {
			d.useBearer = true
		}
	}
	return d
}

func (d *WebDAVDriver) Kind() string { return "webdav" }

func (d *WebDAVDriver) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{
		Multipart:  true,
		Range:      true,
		Copy:       true,
		Presign:    false,
		StreamRead: true,
		Delete:     true,
		Probe:      true,
	}
}

func (d *WebDAVDriver) fullKey(key string) (clean, full string, err error) {
	clean, err = sanitizeKey(key)
	if err != nil {
		return "", "", err
	}
	return clean, d.prefix + clean, nil
}

func (d *WebDAVDriver) partsFor(fullKey string) []string {
	parts := make([]string, 0, 8)
	if d.bucket != "" {
		for _, seg := range strings.Split(d.bucket, "/") {
			if seg = strings.TrimSpace(seg); seg != "" {
				parts = append(parts, seg)
			}
		}
	}
	for _, seg := range strings.Split(fullKey, "/") {
		if seg != "" {
			parts = append(parts, seg)
		}
	}
	return parts
}

func (d *WebDAVDriver) urlForParts(parts []string) (string, error) {
	if d.baseErr != nil {
		return "", d.baseErr
	}
	if d.base == nil {
		return "", errors.New("webdav endpoint not configured")
	}
	u := *d.base
	joined := strings.TrimRight(d.base.Path, "/")
	for _, part := range parts {
		if part == "" {
			continue
		}
		joined += "/" + part
	}
	if joined == "" {
		joined = "/"
	}
	u.Path = joined
	u.RawPath = ""
	return u.String(), nil
}

func (d *WebDAVDriver) newRequest(ctx context.Context, method, rawURL string, headers map[string]string, body io.Reader, contentLength int64) (*http.Request, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if body != nil && contentLength >= 0 {
		req.ContentLength = contentLength
		if contentLength == 0 {
			req.Body = http.NoBody
		}
	} else if body == nil {
		req.ContentLength = 0
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if d.useBearer && strings.TrimSpace(d.cfg.Token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(d.cfg.Token))
	} else if strings.TrimSpace(d.cfg.Username) != "" || strings.TrimSpace(d.cfg.Password) != "" {
		token := base64.StdEncoding.EncodeToString([]byte(d.cfg.Username + ":" + d.cfg.Password))
		req.Header.Set("Authorization", "Basic "+token)
	} else if strings.TrimSpace(d.cfg.Token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(d.cfg.Token))
	}
	return req, nil
}

func (d *WebDAVDriver) do(req *http.Request) (*http.Response, error) {
	if d.client == nil {
		return nil, errors.New("webdav http client is nil")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("webdav request failed: %w", err)
	}
	return resp, nil
}

func (d *WebDAVDriver) ensureParents(ctx context.Context, parts []string) error {
	if len(parts) <= 1 {
		return nil
	}
	for i := 1; i < len(parts); i++ {
		rawURL, err := d.urlForParts(parts[:i])
		if err != nil {
			return err
		}
		req, err := d.newRequest(ctx, "MKCOL", rawURL, nil, nil, 0)
		if err != nil {
			return err
		}
		resp, err := d.do(req)
		if err != nil {
			return err
		}
		status := resp.StatusCode
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		switch status {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent, http.StatusMethodNotAllowed:
			continue
		default:
			return fmt.Errorf("webdav MKCOL failed: status %d", status)
		}
	}
	return nil
}

func (d *WebDAVDriver) putFile(ctx context.Context, cleanKey, fullKey, mimeType string, f *os.File, size int64, sha string) (*domain.ObjectMeta, error) {
	parts := d.partsFor(fullKey)
	if err := d.ensureParents(ctx, parts); err != nil {
		return nil, err
	}
	rawURL, err := d.urlForParts(parts)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{}
	if strings.TrimSpace(mimeType) != "" {
		headers["Content-Type"] = mimeType
	}
	req, err := d.newRequest(ctx, http.MethodPut, rawURL, headers, f, size)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerResponseError("webdav", resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	if etag == "" {
		etag = quotedSHA256ETag(sha)
	}
	return &domain.ObjectMeta{
		StorageKey: cleanKey,
		SizeBytes:  size,
		ETag:       etag,
		SHA256:     sha,
	}, nil
}

func (d *WebDAVDriver) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
	if _, _, err := d.fullKey(storageKey); err != nil {
		return "", err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	return stageInit()
}

func (d *WebDAVDriver) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
	if _, _, err := d.fullKey(storageKey); err != nil {
		return "", "", 0, err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", "", 0, err
		}
	}
	return stagePutPart(driverUploadID, partNo, r)
}

func (d *WebDAVDriver) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	cleanKey, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, err
	}
	tmp, total, sha, cleanup, err := stageAssembleTemp(driverUploadID, parts)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	meta, err := d.putFile(ctx, cleanKey, fullKey, "", tmp, total, sha)
	if err != nil {
		return nil, err
	}
	_ = stageRemove(driverUploadID)
	return meta, nil
}

func (d *WebDAVDriver) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
	if _, _, err := d.fullKey(storageKey); err != nil {
		return err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return stageRemove(driverUploadID)
}

func (d *WebDAVDriver) PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
	cleanKey, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, err
	}
	tmp, written, sha, err := spoolToTemp(ctx, r)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	return d.putFile(ctx, cleanKey, fullKey, mimeType, tmp, written, sha)
}

func (d *WebDAVDriver) objectSize(ctx context.Context, parts []string) (int64, bool) {
	rawURL, err := d.urlForParts(parts)
	if err != nil {
		return 0, false
	}
	req, err := d.newRequest(ctx, http.MethodHead, rawURL, nil, nil, 0)
	if err != nil {
		return 0, false
	}
	resp, err := d.do(req)
	if err != nil {
		return 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.ContentLength < 0 {
		return 0, false
	}
	return resp.ContentLength, true
}

func (d *WebDAVDriver) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, 0, err
	}
	if offset < 0 {
		return nil, 0, errors.New("range offset must be >= 0")
	}
	parts := d.partsFor(fullKey)
	rawURL, err := d.urlForParts(parts)
	if err != nil {
		return nil, 0, err
	}
	headers := map[string]string{"Range": rangeHeaderValue(offset, length)}
	req, err := d.newRequest(ctx, http.MethodGet, rawURL, headers, nil, 0)
	if err != nil {
		return nil, 0, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset == 0 {
		if total, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); !ok || total != 0 {
			_ = resp.Body.Close()
			if size, ok := d.objectSize(ctx, parts); ok && size == 0 {
				return io.NopCloser(strings.NewReader("")), 0, nil
			}
			return nil, 0, errors.New("webdav range not satisfiable")
		}
	}
	return rangeResultFromResponse("webdav", resp, offset, length)
}

func (d *WebDAVDriver) CopyObject(ctx context.Context, srcKey, dstKey string) (*domain.ObjectMeta, error) {
	_, srcFull, err := d.fullKey(srcKey)
	if err != nil {
		return nil, err
	}
	cleanDst, dstFull, err := d.fullKey(dstKey)
	if err != nil {
		return nil, err
	}
	srcParts := d.partsFor(srcFull)
	dstParts := d.partsFor(dstFull)
	if err := d.ensureParents(ctx, dstParts); err != nil {
		return nil, err
	}
	srcURL, err := d.urlForParts(srcParts)
	if err != nil {
		return nil, err
	}
	dstURL, err := d.urlForParts(dstParts)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"Destination": dstURL,
		"Overwrite":   "T",
	}
	req, err := d.newRequest(ctx, "COPY", srcURL, headers, nil, 0)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerResponseError("webdav", resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return &domain.ObjectMeta{
		StorageKey: cleanDst,
		SizeBytes:  0,
		ETag:       strings.TrimSpace(resp.Header.Get("ETag")),
		SHA256:     "",
	}, nil
}

func (d *WebDAVDriver) DeleteObject(ctx context.Context, storageKey string) error {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return err
	}
	rawURL, err := d.urlForParts(d.partsFor(fullKey))
	if err != nil {
		return err
	}
	req, err := d.newRequest(ctx, http.MethodDelete, rawURL, nil, nil, 0)
	if err != nil {
		return err
	}
	resp, err := d.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return providerResponseError("webdav", resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (d *WebDAVDriver) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "", errors.New("presign not supported on webdav driver")
}

func (d *WebDAVDriver) Probe(ctx context.Context) (int64, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	rawURL, err := d.urlForParts(nil)
	if err != nil {
		return time.Since(start).Milliseconds(), err
	}
	propfindBody := `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/></d:prop></d:propfind>`
	headers := map[string]string{
		"Depth":        "0",
		"Content-Type": "application/xml; charset=utf-8",
	}
	req, err := d.newRequest(ctx, "PROPFIND", rawURL, headers, strings.NewReader(propfindBody), int64(len(propfindBody)))
	if err != nil {
		return time.Since(start).Milliseconds(), err
	}
	resp, err := d.do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return latency, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return latency, fmt.Errorf("webdav probe failed: status %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return latency, nil
}
