package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

func providerResponseError(provider string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(body))
	if len(msg) > 200 {
		msg = msg[:200]
	}
	if msg != "" {
		return fmt.Errorf("%s request failed: status %d: %s", provider, resp.StatusCode, msg)
	}
	return fmt.Errorf("%s request failed: status %d", provider, resp.StatusCode)
}

// rangeResultFromResponse converts a Range-capable HTTP response into the
// StorageDriver OpenRange contract. The caller owns the returned ReadCloser.
func rangeResultFromResponse(provider string, resp *http.Response, offset, length int64) (io.ReadCloser, int64, error) {
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		total, totalOK := parseContentRangeTotal(resp.Header.Get("Content-Range"))
		_ = resp.Body.Close()
		if totalOK && total == 0 && offset == 0 {
			return io.NopCloser(bytes.NewReader(nil)), 0, nil
		}
		return nil, 0, errors.New(provider + " range not satisfiable")
	}
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		err := providerResponseError(provider, resp)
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
		return nil, 0, fmt.Errorf("%s range offset %d exceeds object size %d", provider, offset, totalSize)
	}
	if totalSize == 0 && offset == 0 {
		_ = resp.Body.Close()
		return io.NopCloser(bytes.NewReader(nil)), 0, nil
	}
	if resp.StatusCode == http.StatusOK && offset > 0 {
		if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
			_ = resp.Body.Close()
			return nil, 0, fmt.Errorf("%s seek response body: %w", provider, err)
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

func rangeHeaderValue(offset, length int64) string {
	if length <= 0 {
		return fmt.Sprintf("bytes=%d-", offset)
	}
	return fmt.Sprintf("bytes=%d-%d", offset, offset+length-1)
}
