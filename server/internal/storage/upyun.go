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

// UpyunConfig configures the Upyun USS REST API driver.
type UpyunConfig struct {
	Endpoint string
	Bucket   string
	Prefix   string
	Operator string
	Password string
}

// UpyunDriver implements domain.StorageDriver using the Upyun USS REST API.
type UpyunDriver struct {
	cfg     UpyunConfig
	client  *http.Client
	base    *url.URL
	baseErr error
	prefix  string
	bucket  string
}

var _ domain.StorageDriver = (*UpyunDriver)(nil)

// NewUpyunDriver creates an Upyun USS storage driver.
func NewUpyunDriver(cfg UpyunConfig, clients ...*http.Client) *UpyunDriver {
	d := &UpyunDriver{cfg: cfg}
	if len(clients) > 0 && clients[0] != nil {
		d.client = clients[0]
	} else {
		d.client = &http.Client{Timeout: 5 * time.Minute}
	}
	d.prefix = normalizePrefix(cfg.Prefix)
	d.bucket = strings.Trim(strings.TrimSpace(cfg.Bucket), "/")
	ep := strings.TrimSpace(cfg.Endpoint)
	if ep == "" {
		ep = "https://v0.api.upyun.com"
	}
	if !strings.Contains(ep, "://") {
		ep = "https://" + ep
	}
	u, err := url.Parse(ep)
	if err != nil {
		d.baseErr = fmt.Errorf("invalid upyun endpoint: %w", err)
	} else if u.Scheme == "" || u.Host == "" {
		d.baseErr = errors.New("invalid upyun endpoint: missing scheme or host")
	} else {
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawQuery = ""
		u.Fragment = ""
		d.base = u
	}
	return d
}

func (d *UpyunDriver) Kind() string { return "upyun" }

func (d *UpyunDriver) Capabilities() domain.DriverCapabilities {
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

func (d *UpyunDriver) fullKey(key string) (clean, full string, err error) {
	clean, err = sanitizeKey(key)
	if err != nil {
		return "", "", err
	}
	if d.bucket == "" {
		return "", "", errors.New("upyun bucket is not configured")
	}
	return clean, d.prefix + clean, nil
}

func (d *UpyunDriver) objectURL(fullKey string) (string, error) {
	if d.baseErr != nil {
		return "", d.baseErr
	}
	if d.base == nil {
		return "", errors.New("upyun endpoint not configured")
	}
	u := *d.base
	basePath := strings.TrimRight(d.base.Path, "/")
	u.Path = basePath + "/" + d.bucket
	if fullKey == "" {
		u.Path += "/"
	} else {
		u.Path += "/" + fullKey
	}
	u.RawPath = ""
	return u.String(), nil
}

func (d *UpyunDriver) newRequest(ctx context.Context, method, fullKey string, headers map[string]string, body io.Reader, contentLength int64) (*http.Request, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rawURL, err := d.objectURL(fullKey)
	if err != nil {
		return nil, err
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
	if d.cfg.Operator != "" || d.cfg.Password != "" {
		token := base64.StdEncoding.EncodeToString([]byte(d.cfg.Operator + ":" + d.cfg.Password))
		req.Header.Set("Authorization", "Basic "+token)
	}
	return req, nil
}

func (d *UpyunDriver) do(req *http.Request) (*http.Response, error) {
	if d.client == nil {
		return nil, errors.New("upyun http client is nil")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upyun request failed: %w", err)
	}
	return resp, nil
}

func (d *UpyunDriver) putFile(ctx context.Context, cleanKey, fullKey, mimeType string, f *os.File, size int64, sha string) (*domain.ObjectMeta, error) {
	headers := map[string]string{}
	if strings.TrimSpace(mimeType) != "" {
		headers["Content-Type"] = mimeType
	}
	req, err := d.newRequest(ctx, http.MethodPut, fullKey, headers, f, size)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerResponseError("upyun", resp)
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

func (d *UpyunDriver) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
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

func (d *UpyunDriver) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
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

func (d *UpyunDriver) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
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

func (d *UpyunDriver) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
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

func (d *UpyunDriver) PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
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

func (d *UpyunDriver) objectSize(ctx context.Context, fullKey string) (int64, bool) {
	req, err := d.newRequest(ctx, http.MethodHead, fullKey, nil, nil, 0)
	if err != nil {
		return 0, false
	}
	resp, err := d.do(req)
	if err != nil {
		return 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, false
	}
	if resp.ContentLength >= 0 {
		return resp.ContentLength, true
	}
	if v := strings.TrimSpace(resp.Header.Get("X-Upyun-File-Size")); v != "" {
		var n int64
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n, true
		}
	}
	return 0, false
}

func (d *UpyunDriver) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, 0, err
	}
	if offset < 0 {
		return nil, 0, errors.New("range offset must be >= 0")
	}
	headers := map[string]string{"Range": rangeHeaderValue(offset, length)}
	req, err := d.newRequest(ctx, http.MethodGet, fullKey, headers, nil, 0)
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
			if size, ok := d.objectSize(ctx, fullKey); ok && size == 0 {
				return io.NopCloser(strings.NewReader("")), 0, nil
			}
			return nil, 0, errors.New("upyun range not satisfiable")
		}
	}
	return rangeResultFromResponse("upyun", resp, offset, length)
}

func (d *UpyunDriver) CopyObject(ctx context.Context, srcKey, dstKey string) (*domain.ObjectMeta, error) {
	_, srcFull, err := d.fullKey(srcKey)
	if err != nil {
		return nil, err
	}
	cleanDst, dstFull, err := d.fullKey(dstKey)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"X-Upyun-Copy-Source": "/" + d.bucket + "/" + srcFull,
	}
	req, err := d.newRequest(ctx, http.MethodPut, dstFull, headers, nil, 0)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Length", "0")
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerResponseError("upyun", resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return &domain.ObjectMeta{
		StorageKey: cleanDst,
		SizeBytes:  0,
		ETag:       strings.TrimSpace(resp.Header.Get("ETag")),
		SHA256:     "",
	}, nil
}

func (d *UpyunDriver) DeleteObject(ctx context.Context, storageKey string) error {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return err
	}
	req, err := d.newRequest(ctx, http.MethodDelete, fullKey, nil, nil, 0)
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
		return providerResponseError("upyun", resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (d *UpyunDriver) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "", errors.New("presign not supported on upyun driver")
}

func (d *UpyunDriver) Probe(ctx context.Context) (int64, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := d.newRequest(ctx, http.MethodHead, "", nil, nil, 0)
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
		return latency, fmt.Errorf("upyun probe failed: status %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return latency, nil
}
