package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/meowpan/server/internal/domain"
)

// LocalDriver stores finalized objects under <rootDir>/objects and stages
// multipart uploads under <rootDir>/tmp/<driverUploadID>.
type LocalDriver struct {
	rootDir string
}

var _ domain.StorageDriver = (*LocalDriver)(nil)

// NewLocalDriver creates a local filesystem storage driver rooted at rootDir.
func NewLocalDriver(rootDir string) *LocalDriver {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "."
	}
	rootDir = filepath.Clean(rootDir)
	if abs, err := filepath.Abs(rootDir); err == nil {
		rootDir = abs
	}
	return &LocalDriver{rootDir: rootDir}
}

func (d *LocalDriver) Kind() string { return "local" }

func (d *LocalDriver) Capabilities() domain.DriverCapabilities {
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

func (d *LocalDriver) objectsDir() string {
	return filepath.Join(d.rootDir, "objects")
}

func (d *LocalDriver) tmpDir() string {
	return filepath.Join(d.rootDir, "tmp")
}

// sanitizeKey validates and normalizes a relative storage key, rejecting
// absolute paths, traversal segments, and platform-specific path escapes.
func sanitizeKey(key string) (string, error) {
	if key == "" {
		return "", errors.New("storage key is empty")
	}
	if strings.ContainsRune(key, 0) {
		return "", errors.New("storage key contains NUL byte")
	}
	if filepath.IsAbs(key) || filepath.VolumeName(key) != "" {
		return "", fmt.Errorf("storage key must be relative: %q", key)
	}
	norm := strings.ReplaceAll(key, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		return "", fmt.Errorf("storage key must be relative: %q", key)
	}
	if len(norm) >= 2 && norm[1] == ':' {
		return "", fmt.Errorf("storage key must not contain a drive prefix: %q", key)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("storage key contains path traversal: %q", key)
		}
	}
	clean := path.Clean(norm)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("storage key escapes storage root: %q", key)
	}
	return clean, nil
}

// validateUploadSegment ensures driverUploadID is a single safe path segment.
func validateUploadSegment(id string) error {
	if id == "" {
		return errors.New("driver upload id is empty")
	}
	if id == "." || id == ".." {
		return errors.New("invalid driver upload id")
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return errors.New("invalid driver upload id")
	}
	return nil
}

func (d *LocalDriver) safeObjectPath(key string) (clean string, full string, err error) {
	clean, err = sanitizeKey(key)
	if err != nil {
		return "", "", err
	}
	base := d.objectsDir()
	full = filepath.Join(base, filepath.FromSlash(clean))
	rel, relErr := filepath.Rel(base, full)
	if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("storage key escapes storage root: %q", key)
	}
	return clean, full, nil
}

// LocalObjectPath returns the absolute on-disk path of an existing regular
// object so read-only local consumers (such as ffmpeg) can read directly
// without streaming over a loopback proxy.
func (d *LocalDriver) LocalObjectPath(storageKey string) (string, bool) {
	if d == nil {
		return "", false
	}
	_, fullPath, err := d.safeObjectPath(storageKey)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(fullPath)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	abs, err := filepath.Abs(fullPath)
	if err != nil {
		return fullPath, true
	}
	return abs, true
}

func (d *LocalDriver) stagingDirFor(id string) (string, error) {
	if err := validateUploadSegment(id); err != nil {
		return "", err
	}
	base := d.tmpDir()
	dir := filepath.Join(base, id)
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("driver upload id escapes temp root")
	}
	return dir, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failure is unrecoverable; use a time-derived fallback with an atomic suffix.
		now := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(now >> (uint(i%8) * 8))
		}
	}
	return hex.EncodeToString(b)
}

func quotedSHA256ETag(shaHex string) string {
	prefix := shaHex
	if len(prefix) > 32 {
		prefix = prefix[:32]
	}
	return `"` + prefix + `"`
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (cr ctxReader) Read(p []byte) (int, error) {
	if cr.ctx != nil {
		if err := cr.ctx.Err(); err != nil {
			return 0, err
		}
	}
	return cr.r.Read(p)
}

type limitedReadCloser struct {
	io.Reader
	c io.Closer
}

func (l *limitedReadCloser) Close() error { return l.c.Close() }

func (d *LocalDriver) InitMultipart(ctx context.Context, storageKey, mimeType string) (string, error) {
	if _, _, err := d.safeObjectPath(storageKey); err != nil {
		return "", err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	id := randomHex(16)
	dir, err := d.stagingDirFor(id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create multipart staging dir: %w", err)
	}
	return id, nil
}

func (d *LocalDriver) PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (string, string, int64, error) {
	if _, _, err := d.safeObjectPath(storageKey); err != nil {
		return "", "", 0, err
	}
	if partNo < 1 {
		return "", "", 0, errors.New("part number must be >= 1")
	}
	dir, err := d.stagingDirFor(driverUploadID)
	if err != nil {
		return "", "", 0, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", "", 0, fmt.Errorf("multipart upload not found: %w", err)
	}
	if !info.IsDir() {
		return "", "", 0, errors.New("invalid multipart staging path")
	}
	if r == nil {
		return "", "", 0, errors.New("part reader is nil")
	}

	tmp, err := os.CreateTemp(dir, fmt.Sprintf(".part-%d-*.tmp", partNo))
	if err != nil {
		return "", "", 0, fmt.Errorf("create part temp file: %w", err)
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		_ = tmp.Close()
		if !success {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	written, err := copyBuffer(io.MultiWriter(tmp, hasher), ctxReader{ctx: ctx, r: r})
	if err != nil {
		return "", "", 0, fmt.Errorf("write part: %w", err)
	}
	// Part files are staged, not committed: only the merged object is synced.
	if err := tmp.Close(); err != nil {
		return "", "", 0, fmt.Errorf("close part: %w", err)
	}
	finalPart := filepath.Join(dir, fmt.Sprintf("part-%d", partNo))
	if err := os.Rename(tmpName, finalPart); err != nil {
		return "", "", 0, fmt.Errorf("commit part: %w", err)
	}
	success = true
	shaHex := hex.EncodeToString(hasher.Sum(nil))
	return quotedSHA256ETag(shaHex), shaHex, written, nil
}

func (d *LocalDriver) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	cleanKey, finalPath, err := d.safeObjectPath(storageKey)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, errors.New("multipart completion requires at least one part")
	}
	dir, err := d.stagingDirFor(driverUploadID)
	if err != nil {
		return nil, err
	}
	if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
		if statErr != nil {
			return nil, fmt.Errorf("multipart upload not found: %w", statErr)
		}
		return nil, errors.New("invalid multipart staging path")
	}

	ordered := append([]domain.CompletedPart(nil), parts...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].PartNo < ordered[j].PartNo })
	for i := range ordered {
		if ordered[i].PartNo < 1 {
			return nil, errors.New("part number must be >= 1")
		}
		if i > 0 && ordered[i].PartNo == ordered[i-1].PartNo {
			return nil, fmt.Errorf("duplicate part number %d", ordered[i].PartNo)
		}
	}

	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return nil, fmt.Errorf("create object directory: %w", err)
	}
	// A single-part upload already produced the exact bytes and hash. Promote
	// the staged part by rename instead of re-reading and re-hashing it.
	if len(ordered) == 1 && isSHA256Hex(ordered[0].SHA256) {
		if meta, ok := d.commitSinglePart(ctx, dir, ordered[0], cleanKey, finalPath); ok {
			return meta, nil
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(finalPath), ".complete-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create completion temp file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	var total int64
	for _, part := range ordered {
		partPath := filepath.Join(dir, fmt.Sprintf("part-%d", part.PartNo))
		pf, openErr := os.Open(partPath)
		if openErr != nil {
			return nil, fmt.Errorf("open part %d: %w", part.PartNo, openErr)
		}
		pinfo, statErr := pf.Stat()
		if statErr != nil {
			_ = pf.Close()
			return nil, fmt.Errorf("stat part %d: %w", part.PartNo, statErr)
		}
		if !pinfo.Mode().IsRegular() {
			_ = pf.Close()
			return nil, fmt.Errorf("part %d is not a regular file", part.PartNo)
		}
		n, copyErr := copyBuffer(io.MultiWriter(tmp, hasher), ctxReader{ctx: ctx, r: pf})
		closeErr := pf.Close()
		if copyErr != nil {
			return nil, fmt.Errorf("read part %d: %w", part.PartNo, copyErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close part %d: %w", part.PartNo, closeErr)
		}
		total += n
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("sync completed object: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close completed object: %w", err)
	}
	if err := os.Rename(tmpName, finalPath); err != nil {
		return nil, fmt.Errorf("commit completed object: %w", err)
	}
	committed = true

	_ = os.RemoveAll(dir)

	shaHex := hex.EncodeToString(hasher.Sum(nil))
	return &domain.ObjectMeta{
		StorageKey: cleanKey,
		SizeBytes:  total,
		ETag:       quotedSHA256ETag(shaHex),
		SHA256:     shaHex,
	}, nil
}

// isSHA256Hex reports whether raw is a 64-character hexadecimal SHA-256 digest.
func isSHA256Hex(raw string) bool {
	if len(raw) != sha256.Size*2 {
		return false
	}
	for i := range len(raw) {
		c := raw[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// commitSinglePart promotes a one-part upload to its final object with a
// rename. It reports false when that is impossible (for example a cross-device
// staging directory), leaving the caller on the copy-and-rehash path.
func (d *LocalDriver) commitSinglePart(ctx context.Context, dir string, part domain.CompletedPart, cleanKey, finalPath string) (*domain.ObjectMeta, bool) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, false
		}
	}
	partPath := filepath.Join(dir, fmt.Sprintf("part-%d", part.PartNo))
	pf, err := os.OpenFile(partPath, os.O_RDWR, 0)
	if err != nil {
		return nil, false
	}
	info, err := pf.Stat()
	if err != nil || !info.Mode().IsRegular() || (part.SizeBytes > 0 && info.Size() != part.SizeBytes) {
		_ = pf.Close()
		return nil, false
	}
	// Part writes skip fsync; the committed object must not.
	if err := pf.Sync(); err != nil {
		_ = pf.Close()
		return nil, false
	}
	if err := pf.Close(); err != nil {
		return nil, false
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		return nil, false
	}
	_ = os.RemoveAll(dir)
	sum := strings.ToLower(part.SHA256)
	return &domain.ObjectMeta{
		StorageKey: cleanKey,
		SizeBytes:  info.Size(),
		ETag:       quotedSHA256ETag(sum),
		SHA256:     sum,
	}, true
}

func (d *LocalDriver) AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error {
	if _, _, err := d.safeObjectPath(storageKey); err != nil {
		return err
	}
	if _, err := d.stagingDirFor(driverUploadID); err != nil {
		return err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	dir, err := d.stagingDirFor(driverUploadID)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("abort multipart upload: %w", err)
	}
	return nil
}

// Each background write has a unique object key recorded before I/O. Its
// temporary file must also be addressable after a hard worker shutdown.
func objectTemp(key, target, pattern string) (*os.File, error) {
	if strings.HasPrefix(key, "copy-jobs/") {
		return os.OpenFile(target+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	}
	return os.CreateTemp(filepath.Dir(target), pattern)
}

func (d *LocalDriver) PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
	cleanKey, finalPath, err := d.safeObjectPath(storageKey)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New("object reader is nil")
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return nil, fmt.Errorf("create object directory: %w", err)
	}
	tmp, err := objectTemp(cleanKey, finalPath, ".put-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create object temp file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	written, err := copyBuffer(io.MultiWriter(tmp, hasher), ctxReader{ctx: ctx, r: r})
	if err != nil {
		return nil, fmt.Errorf("write object: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("sync object: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close object: %w", err)
	}
	if err := os.Rename(tmpName, finalPath); err != nil {
		return nil, fmt.Errorf("commit object: %w", err)
	}
	committed = true
	shaHex := hex.EncodeToString(hasher.Sum(nil))
	return &domain.ObjectMeta{
		StorageKey: cleanKey,
		SizeBytes:  written,
		ETag:       quotedSHA256ETag(shaHex),
		SHA256:     shaHex,
	}, nil
}

func (d *LocalDriver) OpenRange(ctx context.Context, storageKey string, offset, length int64) (io.ReadCloser, int64, error) {
	if _, _, err := d.safeObjectPath(storageKey); err != nil {
		return nil, 0, err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
	}
	_, fullPath, err := d.safeObjectPath(storageKey)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, 0, errors.New("storage key refers to a directory")
	}
	total := info.Size()
	if offset < 0 {
		_ = f.Close()
		return nil, 0, errors.New("range offset must be >= 0")
	}
	if offset > total {
		_ = f.Close()
		return nil, 0, fmt.Errorf("range offset %d exceeds object size %d", offset, total)
	}
	readLen := length
	remaining := total - offset
	if readLen <= 0 || readLen > remaining {
		readLen = remaining
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return &limitedReadCloser{
		Reader: io.LimitReader(f, readLen),
		c:      f,
	}, total, nil
}

func (d *LocalDriver) CopyObject(ctx context.Context, srcKey, dstKey string) (*domain.ObjectMeta, error) {
	_, srcPath, err := d.safeObjectPath(srcKey)
	if err != nil {
		return nil, err
	}
	cleanDst, dstPath, err := d.safeObjectPath(dstKey)
	if err != nil {
		return nil, err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("source storage key refers to a directory")
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return nil, fmt.Errorf("create object directory: %w", err)
	}
	tmp, err := objectTemp(cleanDst, dstPath, ".copy-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create copy temp file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	written, err := copyBuffer(io.MultiWriter(tmp, hasher), ctxReader{ctx: ctx, r: src})
	if err != nil {
		return nil, fmt.Errorf("copy object: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("sync copied object: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close copied object: %w", err)
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		return nil, fmt.Errorf("commit copied object: %w", err)
	}
	committed = true
	shaHex := hex.EncodeToString(hasher.Sum(nil))
	return &domain.ObjectMeta{
		StorageKey: cleanDst,
		SizeBytes:  written,
		ETag:       quotedSHA256ETag(shaHex),
		SHA256:     shaHex,
	}, nil
}

func (d *LocalDriver) DeleteObject(ctx context.Context, storageKey string) error {
	key, fullPath, err := d.safeObjectPath(storageKey)
	if err != nil {
		return err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if strings.HasPrefix(key, "copy-jobs/") {
		if err := os.Remove(fullPath + ".part"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.Remove(fullPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (d *LocalDriver) PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error) {
	return "", errors.New("presign not supported on local driver")
}

func (d *LocalDriver) Probe(ctx context.Context) (int64, error) {
	start := time.Now()
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return time.Since(start).Milliseconds(), err
		}
	}
	if err := os.MkdirAll(d.rootDir, 0o755); err != nil {
		return time.Since(start).Milliseconds(), fmt.Errorf("storage root not accessible: %w", err)
	}
	f, err := os.CreateTemp(d.rootDir, ".probe-*")
	if err != nil {
		return time.Since(start).Milliseconds(), fmt.Errorf("storage root not writable: %w", err)
	}
	name := f.Name()
	if _, err := f.Write([]byte("ok")); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return time.Since(start).Milliseconds(), fmt.Errorf("storage probe write failed: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return time.Since(start).Milliseconds(), fmt.Errorf("storage probe close failed: %w", err)
	}
	if err := os.Remove(name); err != nil {
		return time.Since(start).Milliseconds(), fmt.Errorf("storage probe cleanup failed: %w", err)
	}
	return time.Since(start).Milliseconds(), nil
}
