package storage

import (
	"io"
	"sync"
)

// ioPoolBufferSize is the copy chunk used by every streaming path in this
// package. 256 KiB keeps syscall counts low on local disks and maps cleanly
// onto the cloud transports' socket buffers.
const ioPoolBufferSize = 256 << 10

var ioPool = sync.Pool{New: func() any {
	buf := make([]byte, ioPoolBufferSize)
	return &buf
}}

// copyBuffer streams src into dst through a pooled 256 KiB buffer so a
// concurrent upload or download never allocates its own copy chunk.
func copyBuffer(dst io.Writer, src io.Reader) (int64, error) {
	bufp := ioPool.Get().(*[]byte)
	n, err := io.CopyBuffer(dst, src, *bufp)
	ioPool.Put(bufp)
	return n, err
}

// CopyBuffer streams src into dst through the shared 256 KiB pool. Exported for
// the download and share handlers, whose bodies dominate egress bandwidth.
func CopyBuffer(dst io.Writer, src io.Reader) (int64, error) {
	return copyBuffer(dst, src)
}
