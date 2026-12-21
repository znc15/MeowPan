package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/meowpan/server/internal/domain"
)

func stageBaseDir() string {
	return filepath.Join(os.TempDir(), "meowpan-storage-stage")
}

func stageDirFor(id string) (string, error) {
	if err := validateUploadSegment(id); err != nil {
		return "", err
	}
	base := stageBaseDir()
	dir := filepath.Join(base, id)
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("invalid staging upload id")
	}
	return dir, nil
}

func stageInit() (string, error) {
	id := randomHex(16)
	dir, err := stageDirFor(id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create multipart staging dir: %w", err)
	}
	return id, nil
}

func stagePutPart(driverUploadID string, partNo int, r io.Reader) (string, string, int64, error) {
	if partNo < 1 {
		return "", "", 0, errors.New("part number must be >= 1")
	}
	dir, err := stageDirFor(driverUploadID)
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
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	hasher := sha256.New()
	written, err := copyBuffer(io.MultiWriter(tmp, hasher), r)
	if err != nil {
		return "", "", 0, fmt.Errorf("write part: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", 0, fmt.Errorf("close part: %w", err)
	}
	finalPath := filepath.Join(dir, fmt.Sprintf("part-%d", partNo))
	if err := os.Rename(tmpName, finalPath); err != nil {
		return "", "", 0, fmt.Errorf("commit part: %w", err)
	}
	committed = true
	shaHex := hex.EncodeToString(hasher.Sum(nil))
	return quotedSHA256ETag(shaHex), shaHex, written, nil
}

type stagedPartFile struct {
	PartNo int
	Path   string
	Size   int64
}

func stageOrderedPartFiles(driverUploadID string, parts []domain.CompletedPart) ([]stagedPartFile, error) {
	if len(parts) == 0 {
		return nil, errors.New("multipart completion requires at least one part")
	}
	dir, err := stageDirFor(driverUploadID)
	if err != nil {
		return nil, err
	}
	ordered := append([]domain.CompletedPart(nil), parts...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].PartNo < ordered[j].PartNo })
	out := make([]stagedPartFile, 0, len(ordered))
	for i, p := range ordered {
		if p.PartNo < 1 {
			return nil, errors.New("part number must be >= 1")
		}
		if i > 0 && ordered[i].PartNo == ordered[i-1].PartNo {
			return nil, fmt.Errorf("duplicate part number %d", p.PartNo)
		}
		partPath := filepath.Join(dir, fmt.Sprintf("part-%d", p.PartNo))
		info, err := os.Stat(partPath)
		if err != nil {
			return nil, fmt.Errorf("open part %d: %w", p.PartNo, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("part %d is not a regular file", p.PartNo)
		}
		out = append(out, stagedPartFile{PartNo: p.PartNo, Path: partPath, Size: info.Size()})
	}
	return out, nil
}

type stagedMultiReader struct {
	files  []stagedPartFile
	index  int
	cur    *os.File
	closed bool
}

func (r *stagedMultiReader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	for {
		if r.cur == nil {
			if r.index >= len(r.files) {
				return 0, io.EOF
			}
			part := r.files[r.index]
			f, err := os.Open(part.Path)
			if err != nil {
				return 0, fmt.Errorf("open part %d: %w", part.PartNo, err)
			}
			r.cur = f
		}
		n, err := r.cur.Read(p)
		if err == io.EOF {
			closeErr := r.cur.Close()
			r.cur = nil
			r.index++
			if closeErr != nil {
				return n, closeErr
			}
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (r *stagedMultiReader) Close() error {
	r.closed = true
	if r.cur != nil {
		err := r.cur.Close()
		r.cur = nil
		return err
	}
	return nil
}

// stageOpenOrderedReader streams staged part files in part-number order without
// copying them into an intermediate assembled temporary file.
func stageOpenOrderedReader(driverUploadID string, parts []domain.CompletedPart) (io.ReadCloser, int64, error) {
	files, err := stageOrderedPartFiles(driverUploadID, parts)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	return &stagedMultiReader{files: files}, total, nil
}

func stageAssembleTemp(driverUploadID string, parts []domain.CompletedPart) (*os.File, int64, string, func(), error) {
	files, err := stageOrderedPartFiles(driverUploadID, parts)
	if err != nil {
		return nil, 0, "", nil, err
	}
	tmp, err := os.CreateTemp("", "meowpan-stage-complete-*.tmp")
	if err != nil {
		return nil, 0, "", nil, fmt.Errorf("create completion temp file: %w", err)
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}
	hasher := sha256.New()
	var total int64
	for _, part := range files {
		pf, openErr := os.Open(part.Path)
		if openErr != nil {
			cleanup()
			return nil, 0, "", nil, fmt.Errorf("open part %d: %w", part.PartNo, openErr)
		}
		n, copyErr := copyBuffer(io.MultiWriter(tmp, hasher), pf)
		closeErr := pf.Close()
		if copyErr != nil {
			cleanup()
			return nil, 0, "", nil, fmt.Errorf("read part %d: %w", part.PartNo, copyErr)
		}
		if closeErr != nil {
			cleanup()
			return nil, 0, "", nil, fmt.Errorf("close part %d: %w", part.PartNo, closeErr)
		}
		total += n
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, 0, "", nil, fmt.Errorf("rewind completion temp file: %w", err)
	}
	return tmp, total, hex.EncodeToString(hasher.Sum(nil)), cleanup, nil
}

func stageRemove(driverUploadID string) error {
	dir, err := stageDirFor(driverUploadID)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove multipart staging dir: %w", err)
	}
	return nil
}
