package httpwrap

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/meowpan/server/internal/db"
)

// ThrottleDownload applies the owner's group rate per response, including Range and WebDAV.
func ThrottleDownload(r *http.Request, database *db.DB, owner string, out io.Writer) io.Writer {
	var kbps int64
	err := database.QueryRow(r.Context(), "SELECT g.speed_limit_kbps FROM users u JOIN groups g ON u.group_id=g.id WHERE u.id=?", owner).Scan(&kbps)
	if err == nil && kbps == 0 {
		return out
	}
	return &pacedWriter{ctx: r.Context(), dst: out, rate: kbps * 125, err: err}
}

type pacedWriter struct {
	ctx  context.Context
	dst  io.Writer
	rate int64
	next time.Time
	err  error
}

func (p *pacedWriter) Write(data []byte) (int, error) {
	if p.err != nil {
		return 0, p.err
	}
	written := 0
	for len(data) > 0 {
		if err := p.ctx.Err(); err != nil {
			return written, err
		}
		size := min(len(data), max(1, int(p.rate/10)))
		now := time.Now()
		if p.next.Before(now) {
			p.next = now
		}
		p.next = p.next.Add(time.Duration(size) * time.Second / time.Duration(p.rate))
		if wait := time.Until(p.next); wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-t.C:
			case <-p.ctx.Done():
				t.Stop()
				return written, p.ctx.Err()
			}
		}
		n, err := p.dst.Write(data[:size])
		written += n
		if err != nil {
			return written, err
		}
		if n != size {
			return written, io.ErrShortWrite
		}
		data = data[n:]
	}
	return written, nil
}
