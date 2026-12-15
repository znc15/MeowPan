package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/domain"
)

// RemoteConfig configures a MeowPan slave/remote node storage endpoint.
type RemoteConfig struct {
	Endpoint  string
	Bucket    string
	Prefix    string
	AccessKey string
	SecretKey string
}

// RemoteDriver implements domain.StorageDriver over HMAC-SHA256 signed HTTP
// requests to a remote MeowPan slave node.
type RemoteDriver struct {
	cfg     RemoteConfig
	client  *http.Client
	base    *url.URL
	baseErr error
	prefix  string
	bucket  string
}

var _ domain.StorageDriver = (*RemoteDriver)(nil)

// NewRemoteDriver creates a remote slave node storage driver.
func NewRemoteDriver(cfg RemoteConfig, clients ...*http.Client) *RemoteDriver {
	d := &RemoteDriver{cfg: cfg}
	if len(clients) > 0 && clients[0] != nil {
		d.client = clients[0]
	} else {
		d.client = &http.Client{Timeout: 5 * time.Minute}
	}
	d.prefix = normalizePrefix(cfg.Prefix)
	d.bucket = strings.Trim(strings.TrimSpace(cfg.Bucket), "/")
	ep := strings.TrimSpace(cfg.Endpoint)
	if ep != "" && !strings.Contains(ep, "://") {
		ep = "http://" + ep
	}
	if ep == "" {
		d.baseErr = errors.New("remote endpoint is not configured")
	} else if u, err := url.Parse(ep); err != nil {
		d.baseErr = fmt.Errorf("invalid remote endpoint: %w", err)
	} else if u.Scheme == "" || u.Host == "" {
		d.baseErr = errors.New("invalid remote endpoint: missing scheme or host")
	} else {
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawQuery = ""
		u.Fragment = ""
		d.base = u
	}
	return d
}

func (d *RemoteDriver) Kind() string { return "remote" }

func (d *RemoteDriver) Capabilities() domain.DriverCapabilities {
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

func (d *RemoteDriver) fullKey(key string) (clean, full string, err error) {
	clean, err = sanitizeKey(key)
	if err != nil {
		return "", "", err
	}
	return clean, d.prefix + clean, nil
}

func (d *RemoteDriver) objectPath(fullKey string) string {
	if d.bucket != "" {
		return "/objects/" + d.bucket + "/" + fullKey
	}
	return "/objects/" + fullKey
}

func (d *RemoteDriver) newSignedRequest(ctx context.Context, method, reqPath string, headers map[string]string, body io.Reader, contentLength int64, bodyHash string) (*http.Request, error) {
	if d.baseErr != nil {
		return nil, d.baseErr
	}
	if d.base == nil {
		return nil, errors.New("remote endpoint not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	u := *d.base
	u.Path = strings.TrimRight(d.base.Path, "/") + reqPath
	u.RawPath = ""
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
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
	if bodyHash == "" {
		bodyHash = emptyPayloadSHA256
	}
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	canonical := strings.Join([]string{method, req.URL.RequestURI(), timestamp, bodyHash}, "\n")
	mac := hmac.New(sha256.New, []byte(d.cfg.SecretKey))
	_, _ = mac.Write([]byte(canonical))
	req.Header.Set("X-MeowPan-Timestamp", timestamp)
	req.Header.Set("X-MeowPan-Signature", hex.EncodeToString(mac.Sum(nil)))
	if strings.TrimSpace(d.cfg.AccessKey) != "" {
		req.Header.Set("X-MeowPan-Access-Key", strings.TrimSpace(d.cfg.AccessKey))
	}
	return req, nil
}

func (d *RemoteDriver) do(req *http.Request) (*http.Response, error) {
	if d.client == nil {
		return nil, errors.New("remote http client is nil")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("remote request failed: %w", err)
	}
	return resp, nil
}

func (d *RemoteDriver) putFile(ctx context.Context, cleanKey, fullKey, mimeType string, f *os.File, size int64, sha string) (*domain.ObjectMeta, error) {
	headers := map[string]string{}
	if strings.TrimSpace(mimeType) != "" {
		headers["Content-Type"] = mimeType
	}
	req, err := d.newSignedRequest(ctx, http.MethodPut, d.objectPath(fullKey), headers, f, size, sha)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerResponseError("remote", resp)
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

func (d *RemoteDriver) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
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

func (d *RemoteDriver) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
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

func (d *RemoteDriver) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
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

func (d *RemoteDriver) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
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

func (d *RemoteDriver) PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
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

func (d *RemoteDriver) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, 0, err
	}
	if offset < 0 {
		return nil, 0, errors.New("range offset must be >= 0")
	}
	headers := map[string]string{"Range": rangeHeaderValue(offset, length)}
	req, err := d.newSignedRequest(ctx, http.MethodGet, d.objectPath(fullKey), headers, nil, 0, "")
	if err != nil {
		return nil, 0, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, 0, err
	}
	return rangeResultFromResponse("remote", resp, offset, length)
}

func (d *RemoteDriver) CopyObject(ctx context.Context, srcKey, dstKey string) (*domain.ObjectMeta, error) {
	_, srcFull, err := d.fullKey(srcKey)
	if err != nil {
		return nil, err
	}
	cleanDst, dstFull, err := d.fullKey(dstKey)
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]string{
		"source":      srcFull,
		"destination": dstFull,
	})
	payloadHash := sha256HexBytes(payload)
	headers := map[string]string{"Content-Type": "application/json"}
	req, err := d.newSignedRequest(ctx, http.MethodPost, "/copy", headers, bytes.NewReader(payload), int64(len(payload)), payloadHash)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerResponseError("remote", resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return &domain.ObjectMeta{
		StorageKey: cleanDst,
		SizeBytes:  0,
		ETag:       strings.TrimSpace(resp.Header.Get("ETag")),
		SHA256:     "",
	}, nil
}

func (d *RemoteDriver) DeleteObject(ctx context.Context, storageKey string) error {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return err
	}
	req, err := d.newSignedRequest(ctx, http.MethodDelete, d.objectPath(fullKey), nil, nil, 0, "")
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
		return providerResponseError("remote", resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (d *RemoteDriver) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "", errors.New("presign not supported on remote driver")
}

func (d *RemoteDriver) Probe(ctx context.Context) (int64, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := d.newSignedRequest(ctx, http.MethodHead, "/probe", nil, nil, 0, "")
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
		return latency, fmt.Errorf("remote probe failed: status %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return latency, nil
}
