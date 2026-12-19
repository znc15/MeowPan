package httpwrap

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestPacedWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var out bytes.Buffer
		w := &pacedWriter{ctx: ctx, dst: &out, rate: 1000}
		start := time.Now()
		if n, e := w.Write(make([]byte, 250)); n != 250 || e != nil || out.Len() != 250 || time.Since(start) != 250*time.Millisecond {
			t.Fatalf("rate: %d %v %v", n, e, time.Since(start))
		}
		time.AfterFunc(20*time.Millisecond, cancel)
		if n, e := w.Write(make([]byte, 2000)); n != 0 || !errors.Is(e, context.Canceled) {
			t.Fatalf("cancel: %d %v", n, e)
		}
	})
}
