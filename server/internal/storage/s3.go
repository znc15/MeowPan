package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/domain"
)

// S3Driver implements domain.StorageDriver against an S3-compatible endpoint
// using pure standard library AWS Signature Version 4 signing.
type S3Driver struct {
	cfg         config.S3Config
	client      *http.Client
	endpoint    *url.URL
	endpointErr error
	region      string
	prefix      string
	kind        string
}

var _ domain.StorageDriver = (*S3Driver)(nil)

var emptyPayloadSHA256 = func() string {
	sum := sha256.Sum256(nil)
	return hex.EncodeToString(sum[:])
}()

// NewS3Driver creates an S3-compatible storage driver.
func NewS3Driver(cfg config.S3Config, httpClient *http.Client) *S3Driver {
	return newS3Driver("s3", cfg, httpClient)
}

// NewPresetS3Driver creates an S3-compatible driver tagged with a Cloudreve
// preset provider kind (oss, cos, obs, r2, b2, qiniu).
func NewPresetS3Driver(kind string, cfg config.S3Config, httpClient *http.Client) *S3Driver {
	kind = normalizeDriver(kind)
	if kind == "" {
		kind = "s3"
	}
	return newS3Driver(kind, cfg, httpClient)
}

func newS3Driver(kind string, cfg config.S3Config, httpClient *http.Client) *S3Driver {
	s := &S3Driver{cfg: cfg, kind: kind}
	if httpClient == nil {
		s.client = &http.Client{Timeout: 5 * time.Minute}
	} else {
		s.client = httpClient
	}
	if strings.TrimSpace(cfg.Region) == "" {
		s.region = "us-east-1"
	} else {
		s.region = strings.TrimSpace(cfg.Region)
	}
	prefix := strings.TrimLeft(strings.TrimSpace(cfg.Prefix), "/")
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	s.prefix = prefix

	ep := strings.TrimSpace(cfg.Endpoint)
	if ep == "" {
		ep = "https://s3.amazonaws.com"
	} else if !strings.Contains(ep, "://") {
		ep = "https://" + ep
	}
	u, err := url.Parse(ep)
	if err != nil {
		s.endpointErr = fmt.Errorf("invalid s3 endpoint: %w", err)
	} else if u.Scheme == "" || u.Host == "" {
		s.endpointErr = errors.New("invalid s3 endpoint: missing scheme or host")
	} else {
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawQuery = ""
		u.Fragment = ""
		s.endpoint = u
	}
	return s
}

func (d *S3Driver) Kind() string {
	if d.kind != "" {
		return d.kind
	}
	return "s3"
}

func (d *S3Driver) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{
		Multipart:  true,
		Range:      true,
		Copy:       true,
		Presign:    true,
		StreamRead: true,
		Delete:     true,
		Probe:      true,
	}
}

func (d *S3Driver) fullKey(key string) (clean string, full string, err error) {
	clean, err = sanitizeKey(key)
	if err != nil {
		return "", "", err
	}
	return clean, d.prefix + clean, nil
}

func (d *S3Driver) target(fullKey string) (scheme, host, canonicalPath string, err error) {
	if d.endpointErr != nil {
		return "", "", "", d.endpointErr
	}
	if d.endpoint == nil {
		return "", "", "", errors.New("s3 endpoint not configured")
	}
	scheme = d.endpoint.Scheme
	basePath := strings.TrimRight(d.endpoint.Path, "/")
	bucket := strings.TrimSpace(d.cfg.Bucket)
	if d.cfg.ForcePathStyle {
		host = d.endpoint.Host
		pathPart := basePath + "/" + awsURIEncode(bucket, true)
		if fullKey != "" {
			pathPart += "/" + awsURIEncode(fullKey, false)
		}
		if pathPart == "" {
			pathPart = "/"
		}
		canonicalPath = pathPart
		return scheme, host, canonicalPath, nil
	}
	if bucket != "" {
		host = bucket + "." + d.endpoint.Host
	} else {
		host = d.endpoint.Host
	}
	if fullKey == "" {
		canonicalPath = basePath + "/"
	} else {
		canonicalPath = basePath + "/" + awsURIEncode(fullKey, false)
	}
	return scheme, host, canonicalPath, nil
}

const upperHex = "0123456789ABCDEF"

// awsURIEncode implements AWS RFC 3986 URI encoding.
func awsURIEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := range len(s) {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' || (c == '/' && !encodeSlash) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex[c>>4])
		b.WriteByte(upperHex[c&0x0F])
	}
	return b.String()
}

func encodeQuery(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	parts := make([]string, 0, len(values))
	for k, vals := range values {
		ek := awsURIEncode(k, true)
		if len(vals) == 0 {
			parts = append(parts, ek+"=")
			continue
		}
		for _, v := range vals {
			parts = append(parts, ek+"="+awsURIEncode(v, true))
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "&")
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(data))
	return h.Sum(nil)
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (d *S3Driver) scopeFor(date string) string {
	return date + "/" + d.region + "/s3/aws4_request"
}

func (d *S3Driver) signingKey(date string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+d.cfg.SecretAccessKey), date)
	kRegion := hmacSHA256(kDate, d.region)
	kService := hmacSHA256(kRegion, "s3")
	return hmacSHA256(kService, "aws4_request")
}

func normalizeHeaderValue(v string) string {
	return strings.Join(strings.Fields(v), " ")
}

func (d *S3Driver) newSignedRequest(ctx context.Context, method, fullKey string, query url.Values, headers map[string]string, body io.Reader, contentLength int64, payloadHash string) (*http.Request, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if payloadHash == "" {
		payloadHash = emptyPayloadSHA256
	}
	scheme, host, canonicalPath, err := d.target(fullKey)
	if err != nil {
		return nil, err
	}
	canonicalQuery := encodeQuery(query)
	rawURL := scheme + "://" + host + canonicalPath
	if canonicalQuery != "" {
		rawURL += "?" + canonicalQuery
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

	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")

	canon := make(map[string]string, len(headers)+3)
	for k, v := range headers {
		if strings.EqualFold(k, "host") {
			continue
		}
		canon[strings.ToLower(k)] = normalizeHeaderValue(v)
		req.Header.Set(k, v)
	}
	canon["host"] = host
	canon["x-amz-content-sha256"] = payloadHash
	canon["x-amz-date"] = amzDate
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	names := make([]string, 0, len(canon))
	for k := range canon {
		names = append(names, k)
	}
	sort.Strings(names)

	var canonicalHeaders strings.Builder
	for _, k := range names {
		canonicalHeaders.WriteString(k)
		canonicalHeaders.WriteByte(':')
		canonicalHeaders.WriteString(canon[k])
		canonicalHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(names, ";")

	canonicalRequest := strings.Join([]string{
		method,
		canonicalPath,
		canonicalQuery,
		canonicalHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")
	scope := d.scopeFor(date)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256HexBytes([]byte(canonicalRequest)),
	}, "\n")
	signature := hex.EncodeToString(hmacSHA256(d.signingKey(date), stringToSign))
	req.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		d.cfg.AccessKeyID, scope, signedHeaders, signature,
	))
	return req, nil
}

func (d *S3Driver) do(req *http.Request) (*http.Response, error) {
	if d.client == nil {
		return nil, errors.New("s3 http client is nil")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("s3 request failed: %w", err)
	}
	return resp, nil
}

type s3ErrorXML struct {
	XMLName xml.Name `xml:"Error"`
	Code    string   `xml:"Code"`
	Message string   `xml:"Message"`
}

func s3ResponseError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var e s3ErrorXML
	if err := xml.Unmarshal(body, &e); err == nil && e.XMLName.Local == "Error" && e.Code != "" {
		return fmt.Errorf("s3 request failed: status %d (%s: %s)", resp.StatusCode, e.Code, e.Message)
	}
	msg := strings.TrimSpace(string(body))
	if len(msg) > 200 {
		msg = msg[:200]
	}
	if msg != "" {
		return fmt.Errorf("s3 request failed: status %d: %s", resp.StatusCode, msg)
	}
	return fmt.Errorf("s3 request failed: status %d", resp.StatusCode)
}

func checkS3EmbeddedError(body []byte) error {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	var e s3ErrorXML
	if err := xml.Unmarshal(body, &e); err == nil && e.XMLName.Local == "Error" {
		if e.Code == "" {
			e.Code = "Error"
		}
		return fmt.Errorf("s3 error (%s): %s", e.Code, e.Message)
	}
	return nil
}

func spoolToTemp(ctx context.Context, r io.Reader) (*os.File, int64, string, error) {
	if r == nil {
		return nil, 0, "", errors.New("reader is nil")
	}
	tmp, err := os.CreateTemp("", "meowpan-s3-*.tmp")
	if err != nil {
		return nil, 0, "", fmt.Errorf("create s3 spool file: %w", err)
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}
	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), ctxReader{ctx: ctx, r: r})
	if err != nil {
		cleanup()
		return nil, 0, "", fmt.Errorf("spool upload body: %w", err)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, 0, "", fmt.Errorf("rewind s3 spool file: %w", err)
	}
	return tmp, written, hex.EncodeToString(hasher.Sum(nil)), nil
}

func (d *S3Driver) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return "", err
	}
	query := url.Values{"uploads": {""}}
	headers := map[string]string{}
	if strings.TrimSpace(mimeType) != "" {
		headers["Content-Type"] = mimeType
	}
	req, err := d.newSignedRequest(ctx, http.MethodPost, fullKey, query, headers, nil, 0, emptyPayloadSHA256)
	if err != nil {
		return "", err
	}
	resp, err := d.do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", s3ResponseError(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read initiate multipart response: %w", err)
	}
	var result struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("decode initiate multipart response: %w", err)
	}
	if strings.TrimSpace(result.UploadID) == "" {
		return "", errors.New("s3 initiate multipart response missing UploadId")
	}
	return strings.TrimSpace(result.UploadID), nil
}

func (d *S3Driver) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
	if _, fullKey, err := d.fullKey(storageKey); err != nil {
		return "", "", 0, err
	} else {
		if partNo < 1 {
			return "", "", 0, errors.New("part number must be >= 1")
		}
		if strings.TrimSpace(driverUploadID) == "" {
			return "", "", 0, errors.New("driver upload id is empty")
		}
		tmp, written, shaHex, err := spoolToTemp(ctx, r)
		if err != nil {
			return "", "", 0, err
		}
		defer func() {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}()
		query := url.Values{
			"partNumber": {strconv.Itoa(partNo)},
			"uploadId":   {driverUploadID},
		}
		req, err := d.newSignedRequest(ctx, http.MethodPut, fullKey, query, nil, tmp, written, shaHex)
		if err != nil {
			return "", "", 0, err
		}
		resp, err := d.do(req)
		if err != nil {
			return "", "", 0, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", "", 0, s3ResponseError(resp)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		etag := strings.TrimSpace(resp.Header.Get("ETag"))
		if etag == "" {
			etag = quotedSHA256ETag(shaHex)
		}
		return etag, shaHex, written, nil
	}
}

type s3CompletePartXML struct {
	PartNumber int    `xml:"PartNumber"`
	ETag       string `xml:"ETag"`
}

type s3CompleteRequestXML struct {
	XMLName xml.Name            `xml:"CompleteMultipartUpload"`
	Parts   []s3CompletePartXML `xml:"Part"`
}

type s3CompleteResultXML struct {
	XMLName  xml.Name `xml:"CompleteMultipartUploadResult"`
	Location string   `xml:"Location"`
	Bucket   string   `xml:"Bucket"`
	Key      string   `xml:"Key"`
	ETag     string   `xml:"ETag"`
}

func computeMultipartETag(parts []domain.CompletedPart) string {
	if len(parts) == 0 {
		return ""
	}
	h := md5.New()
	for _, p := range parts {
		raw := strings.Trim(strings.TrimSpace(p.ETag), `"`)
		decoded, err := hex.DecodeString(raw)
		if err != nil || len(decoded) != md5.Size {
			return ""
		}
		_, _ = h.Write(decoded)
	}
	return fmt.Sprintf(`"%s-%d"`, hex.EncodeToString(h.Sum(nil)), len(parts))
}

func (d *S3Driver) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	cleanKey, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(driverUploadID) == "" {
		return nil, errors.New("driver upload id is empty")
	}
	if len(parts) == 0 {
		return nil, errors.New("multipart completion requires at least one part")
	}
	ordered := append([]domain.CompletedPart(nil), parts...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].PartNo < ordered[j].PartNo })
	var total int64
	xmlParts := make([]s3CompletePartXML, 0, len(ordered))
	for i := range ordered {
		if ordered[i].PartNo < 1 {
			return nil, errors.New("part number must be >= 1")
		}
		if i > 0 && ordered[i].PartNo == ordered[i-1].PartNo {
			return nil, fmt.Errorf("duplicate part number %d", ordered[i].PartNo)
		}
		if strings.TrimSpace(ordered[i].ETag) == "" {
			return nil, fmt.Errorf("part %d etag is empty", ordered[i].PartNo)
		}
		if ordered[i].SizeBytes > 0 {
			total += ordered[i].SizeBytes
		}
		xmlParts = append(xmlParts, s3CompletePartXML{
			PartNumber: ordered[i].PartNo,
			ETag:       ordered[i].ETag,
		})
	}
	bodyBytes, err := xml.Marshal(s3CompleteRequestXML{Parts: xmlParts})
	if err != nil {
		return nil, fmt.Errorf("encode complete multipart request: %w", err)
	}
	payloadHash := sha256HexBytes(bodyBytes)
	headers := map[string]string{"Content-Type": "application/xml"}
	query := url.Values{"uploadId": {driverUploadID}}
	req, err := d.newSignedRequest(ctx, http.MethodPost, fullKey, query, headers, bytes.NewReader(bodyBytes), int64(len(bodyBytes)), payloadHash)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, s3ResponseError(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("read complete multipart response: %w", err)
	}
	if err := checkS3EmbeddedError(body); err != nil {
		return nil, err
	}
	var result s3CompleteResultXML
	if len(bytes.TrimSpace(body)) > 0 {
		_ = xml.Unmarshal(body, &result)
	}
	etag := strings.TrimSpace(result.ETag)
	if etag == "" {
		etag = strings.TrimSpace(resp.Header.Get("ETag"))
	}
	if etag == "" {
		etag = computeMultipartETag(ordered)
	}
	return &domain.ObjectMeta{
		StorageKey: cleanKey,
		SizeBytes:  total,
		ETag:       etag,
		SHA256:     "",
	}, nil
}

func (d *S3Driver) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
	if _, fullKey, err := d.fullKey(storageKey); err != nil {
		return err
	} else {
		if strings.TrimSpace(driverUploadID) == "" {
			return errors.New("driver upload id is empty")
		}
		query := url.Values{"uploadId": {driverUploadID}}
		req, err := d.newSignedRequest(ctx, http.MethodDelete, fullKey, query, nil, nil, 0, emptyPayloadSHA256)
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
			return s3ResponseError(resp)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
}

func (d *S3Driver) PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
	cleanKey, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return nil, err
	}
	tmp, written, shaHex, err := spoolToTemp(ctx, r)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	headers := map[string]string{}
	if strings.TrimSpace(mimeType) != "" {
		headers["Content-Type"] = mimeType
	}
	req, err := d.newSignedRequest(ctx, http.MethodPut, fullKey, nil, headers, tmp, written, shaHex)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, s3ResponseError(resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	if etag == "" {
		etag = quotedSHA256ETag(shaHex)
	}
	return &domain.ObjectMeta{
		StorageKey: cleanKey,
		SizeBytes:  written,
		ETag:       etag,
		SHA256:     shaHex,
	}, nil
}

func parseContentRangeTotal(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	slash := strings.LastIndex(v, "/")
	if slash < 0 || slash == len(v)-1 {
		return 0, false
	}
	totalStr := strings.TrimSpace(v[slash+1:])
	if totalStr == "*" {
		return 0, false
	}
	total, err := strconv.ParseInt(totalStr, 10, 64)
	if err != nil || total < 0 {
		return 0, false
	}
	return total, true
}

func (d *S3Driver) objectSize(ctx context.Context, fullKey string) (int64, bool) {
	req, err := d.newSignedRequest(ctx, http.MethodHead, fullKey, nil, nil, nil, 0, emptyPayloadSHA256)
	if err == nil {
		resp, err := d.do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 && resp.ContentLength >= 0 {
				return resp.ContentLength, true
			}
			if resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotImplemented {
				return 0, false
			}
		}
	}
	req, err = d.newSignedRequest(ctx, http.MethodGet, fullKey, nil, nil, nil, 0, emptyPayloadSHA256)
	if err != nil {
		return 0, false
	}
	resp, err := d.do(req)
	if err != nil {
		return 0, false
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.ContentLength < 0 {
		return 0, false
	}
	return resp.ContentLength, true
}

func (d *S3Driver) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	if _, fullKey, err := d.fullKey(storageKey); err != nil {
		return nil, 0, err
	} else {
		if offset < 0 {
			return nil, 0, errors.New("range offset must be >= 0")
		}
		var rangeHeader string
		if length <= 0 {
			rangeHeader = fmt.Sprintf("bytes=%d-", offset)
		} else {
			rangeHeader = fmt.Sprintf("bytes=%d-%d", offset, offset+length-1)
		}
		headers := map[string]string{"Range": rangeHeader}
		req, err := d.newSignedRequest(ctx, http.MethodGet, fullKey, nil, headers, nil, 0, emptyPayloadSHA256)
		if err != nil {
			return nil, 0, err
		}
		resp, err := d.do(req)
		if err != nil {
			return nil, 0, err
		}
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			total, totalOK := parseContentRangeTotal(resp.Header.Get("Content-Range"))
			_ = resp.Body.Close()
			if totalOK && total == 0 && offset == 0 {
				return io.NopCloser(bytes.NewReader(nil)), 0, nil
			}
			if !totalOK && offset == 0 {
				if size, ok := d.objectSize(ctx, fullKey); ok && size == 0 {
					return io.NopCloser(bytes.NewReader(nil)), 0, nil
				}
			}
			return nil, 0, errors.New("s3 range not satisfiable")
		}
		if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
			err := s3ResponseError(resp)
			_ = resp.Body.Close()
			return nil, 0, err
		}
		var totalSize int64
		if resp.StatusCode == http.StatusPartialContent {
			if total, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); ok {
				totalSize = total
			} else if resp.ContentLength >= 0 {
				totalSize = offset + resp.ContentLength
			}
		} else if resp.ContentLength >= 0 {
			totalSize = resp.ContentLength
		}
		if offset > totalSize {
			_ = resp.Body.Close()
			return nil, 0, fmt.Errorf("range offset %d exceeds object size %d", offset, totalSize)
		}
		if totalSize == 0 && offset == 0 {
			_ = resp.Body.Close()
			return io.NopCloser(bytes.NewReader(nil)), 0, nil
		}
		if resp.StatusCode == http.StatusOK && offset > 0 {
			if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
				_ = resp.Body.Close()
				return nil, 0, fmt.Errorf("seek s3 response body: %w", err)
			}
		}
		if offset == totalSize && length <= 0 {
			_ = resp.Body.Close()
			return io.NopCloser(bytes.NewReader(nil)), totalSize, nil
		}
		var rc io.ReadCloser = resp.Body
		if length > 0 {
			rc = &limitedReadCloser{Reader: io.LimitReader(resp.Body, length), c: resp.Body}
		}
		return rc, totalSize, nil
	}
}

type s3CopyResultXML struct {
	XMLName xml.Name `xml:"CopyObjectResult"`
	ETag    string   `xml:"ETag"`
}

func (d *S3Driver) CopyObject(ctx context.Context, srcKey, dstKey string) (*domain.ObjectMeta, error) {
	_, srcFull, err := d.fullKey(srcKey)
	if err != nil {
		return nil, err
	}
	cleanDst, dstFull, err := d.fullKey(dstKey)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"x-amz-copy-source": "/" + awsURIEncode(strings.TrimSpace(d.cfg.Bucket), true) + "/" + awsURIEncode(srcFull, false),
	}
	req, err := d.newSignedRequest(ctx, http.MethodPut, dstFull, nil, headers, nil, 0, emptyPayloadSHA256)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, s3ResponseError(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read copy response: %w", err)
	}
	if err := checkS3EmbeddedError(body); err != nil {
		return nil, err
	}
	var result s3CopyResultXML
	if len(bytes.TrimSpace(body)) > 0 {
		_ = xml.Unmarshal(body, &result)
	}
	etag := strings.TrimSpace(result.ETag)
	if etag == "" {
		etag = strings.TrimSpace(resp.Header.Get("ETag"))
	}
	return &domain.ObjectMeta{
		StorageKey: cleanDst,
		SizeBytes:  0,
		ETag:       etag,
		SHA256:     "",
	}, nil
}

func (d *S3Driver) DeleteObject(ctx context.Context, storageKey string) error {
	if _, fullKey, err := d.fullKey(storageKey); err != nil {
		return err
	} else {
		req, err := d.newSignedRequest(ctx, http.MethodDelete, fullKey, nil, nil, nil, 0, emptyPayloadSHA256)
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
			return s3ResponseError(resp)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
}

func (d *S3Driver) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	if ttl > 0 {
		ttl = max(ttl, time.Minute)
	}
	return d.presign(http.MethodGet, storageKey, url.Values{}, 0, ttl)
}

// PresignPart binds a browser PUT to one multipart upload, part and exact length.
func (d *S3Driver) PresignPart(storageKey, uploadID string, partNo int, size int64, ttl time.Duration) (string, error) {
	if uploadID == "" || partNo < 1 || partNo > 10000 || size < 1 || size > 5<<30 {
		return "", errors.New("invalid multipart upload part")
	}
	query := url.Values{"uploadId": {uploadID}, "partNumber": {strconv.Itoa(partNo)}}
	return d.presign(http.MethodPut, storageKey, query, size, ttl)
}

// UploadedPart reads the provider's own metadata, including when bucket CORS
// does not expose ETag to JavaScript.
func (d *S3Driver) UploadedPart(ctx context.Context, storageKey, uploadID string, partNo int) (domain.CompletedPart, error) {
	var part domain.CompletedPart
	_, key, err := d.fullKey(storageKey)
	if err != nil {
		return part, err
	}
	query := url.Values{
		"uploadId": {uploadID}, "max-parts": {"1"},
		"part-number-marker": {strconv.Itoa(partNo - 1)},
	}
	req, err := d.newSignedRequest(ctx, http.MethodGet, key, query, nil, nil, 0, emptyPayloadSHA256)
	if err != nil {
		return part, err
	}
	resp, err := d.do(req)
	if err != nil {
		return part, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return part, s3ResponseError(resp)
	}
	var result struct {
		UploadID string `xml:"UploadId"`
		Part     struct {
			Number int    `xml:"PartNumber"`
			Size   int64  `xml:"Size"`
			ETag   string `xml:"ETag"`
		} `xml:"Part"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return part, err
	}
	p := result.Part
	if result.UploadID != uploadID || p.Number != partNo || strings.TrimSpace(p.ETag) == "" {
		return part, errors.New("multipart upload part not found")
	}
	return domain.CompletedPart{PartNo: p.Number, SizeBytes: p.Size, ETag: p.ETag}, nil
}

// UploadedObject checks a session's unique destination if the completion reply was lost.
func (d *S3Driver) UploadedObject(ctx context.Context, storageKey string) (*domain.ObjectMeta, error) {
	clean, key, err := d.fullKey(storageKey)
	if err != nil {
		return nil, err
	}
	req, err := d.newSignedRequest(ctx, http.MethodHead, key, nil, nil, nil, 0, emptyPayloadSHA256)
	if err != nil {
		return nil, err
	}
	resp, err := d.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength < 0 || resp.Header.Get("ETag") == "" {
		return nil, errors.New("completed object not found")
	}
	return &domain.ObjectMeta{StorageKey: clean, SizeBytes: resp.ContentLength, ETag: resp.Header.Get("ETag")}, nil
}

func (d *S3Driver) presign(method, storageKey string, query url.Values, size int64, ttl time.Duration) (string, error) {
	if ttl < time.Second {
		return "", errors.New("presign ttl must be positive")
	}
	_, fullKey, err := d.fullKey(storageKey)
	if err != nil {
		return "", err
	}
	scheme, host, canonicalPath, err := d.target(fullKey)
	if err != nil {
		return "", err
	}
	seconds := int64(ttl / time.Second)
	if seconds > 3600 {
		seconds = 3600
	}
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	scope := d.scopeFor(date)
	signedHeaders := "host"
	canonicalHeaders := "host:" + host + "\n"
	if method == http.MethodPut {
		signedHeaders = "content-length;host"
		canonicalHeaders = "content-length:" + strconv.FormatInt(size, 10) + "\n" + canonicalHeaders
	}
	query.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	query.Set("X-Amz-Credential", d.cfg.AccessKeyID+"/"+scope)
	query.Set("X-Amz-Date", amzDate)
	query.Set("X-Amz-Expires", strconv.FormatInt(seconds, 10))
	query.Set("X-Amz-SignedHeaders", signedHeaders)
	canonicalQuery := encodeQuery(query)
	canonicalRequest := strings.Join([]string{
		method,
		canonicalPath,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		"UNSIGNED-PAYLOAD",
	}, "\n")
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256HexBytes([]byte(canonicalRequest)),
	}, "\n")
	signature := hex.EncodeToString(hmacSHA256(d.signingKey(date), stringToSign))
	finalQuery := canonicalQuery + "&X-Amz-Signature=" + signature
	return scheme + "://" + host + canonicalPath + "?" + finalQuery, nil
}

func (d *S3Driver) Probe(ctx context.Context) (int64, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := d.newSignedRequest(ctx, http.MethodHead, "", nil, nil, nil, 0, emptyPayloadSHA256)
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
		return latency, fmt.Errorf("s3 bucket probe failed: status %d", resp.StatusCode)
	}
	return latency, nil
}
