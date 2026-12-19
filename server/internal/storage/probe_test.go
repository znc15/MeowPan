package storage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func probeRegistry(t testing.TB, endpoint string) *Registry {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := NewRegistry(d, &config.Config{MasterKeys: map[string][]byte{"v1": make([]byte, 32)}, ActiveKeyVer: "v1"})
	probeExec(t, r, `INSERT INTO storage_policies(id,name,label,driver,endpoint,created_at,updated_at)
		VALUES('dav','dav','dav','webdav',?,'','v1')`, endpoint)
	return r
}

func probeExec(t testing.TB, r *Registry, sql string, args ...any) {
	t.Helper()
	if _, err := r.database.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestProbeRequestCounts(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "PROPFIND" || req.Header.Get("Depth") != "0" {
			t.Errorf("unexpected %s request, depth %q", req.Method, req.Header.Get("Depth"))
		}
		hits.Add(1)
		w.WriteHeader(http.StatusMultiStatus)
	}))
	defer s.Close()
	r := probeRegistry(t, s.URL)
	const n = 16
	for _, parallel := range []bool{false, true} {
		for _, manual := range []bool{true, false} {
			r.InvalidateProbe("dav")
			hits.Store(0)
			probe, want := r.ProbeWritePolicy, int32(1)
			if manual {
				probe, want = r.ProbePolicy, n
			}
			check := func() {
				p, ae := probe(t.Context(), "dav")
				if ae != nil || p == nil || !p.Healthy || p.Message != "ok" {
					t.Errorf("probe = %+v, %v", p, ae)
				}
			}
			var wg sync.WaitGroup
			for range n {
				if parallel {
					wg.Go(check)
				} else {
					check()
				}
			}
			wg.Wait()
			t.Logf("parallel=%t manual=%t: %d calls, %d PROPFIND", parallel, manual, n, hits.Load())
			if hits.Load() != want {
				t.Fatalf("want %d requests", want)
			}
		}
	}
}

func TestProbeTTLAndManualOverride(t *testing.T) {
	var hits atomic.Int32
	var fail atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		if fail.Load() {
			http.Error(w, "internal details", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
	}))
	defer s.Close()
	r := probeRegistry(t, s.URL)
	ctx := t.Context()
	if r.LastProbe("dav", "v1") != nil {
		t.Fatal("never checked")
	}
	for _, healthy := range []bool{true, false} {
		fail.Store(!healthy)
		before, count := time.Now(), hits.Load()
		manual, ae := r.ProbePolicy(ctx, "dav")
		if ae != nil || manual == nil || manual.Healthy != healthy || hits.Load() != count+1 {
			t.Fatalf("manual = %+v, %v, hits=%d", manual, ae, hits.Load())
		}
		ttl := 30 * time.Second
		if !healthy {
			ttl = 5 * time.Second
			if manual.Message != "WebDAV 存储连接失败" {
				t.Fatalf("failure message = %q", manual.Message)
			}
		}
		want := *manual
		manual.Message = "caller mutation"
		last := r.LastProbe("dav", "v1")
		if last == nil || *last != want || r.LastProbe("dav", "v2") != nil {
			t.Fatalf("last = %+v, want %+v", last, want)
		}
		last.Healthy = !healthy
		fail.Store(healthy)
		reused, ae := r.ProbeWritePolicy(ctx, "dav")
		if ae != nil || reused == nil || *reused != want || hits.Load() != count+1 {
			t.Fatalf("cached = %+v, %v, hits=%d", reused, ae, hits.Load())
		}
		// Move only the routing deadline; the observation must remain visible.
		r.probeMu.Lock()
		deadline := r.probes["dav"].expires
		r.probes["dav"].expires = time.Now().Add(-time.Second)
		r.probeMu.Unlock()
		if deadline.Before(before.Add(ttl)) || deadline.After(time.Now().Add(ttl)) {
			t.Fatalf("deadline %s outside %s TTL", deadline, ttl)
		}
		if p := r.LastProbe("dav", "v1"); p == nil || *p != want {
			t.Fatalf("expired observation = %+v", p)
		}
		fresh, ae := r.ProbeWritePolicy(ctx, "dav")
		if ae != nil || fresh == nil || fresh.Healthy == healthy || hits.Load() != count+2 {
			t.Fatalf("after expiry = %+v, %v, hits=%d", fresh, ae, hits.Load())
		}
	}
}

func TestProbeAndIOUseLiveConfiguration(t *testing.T) {
	var hits, rotated atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		if req.URL.Path == "/new" {
			if req.Header.Get("Authorization") != "Bearer rotated" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			rotated.Add(1)
		}
		w.WriteHeader(http.StatusMultiStatus)
	}))
	defer s.Close()
	ctx := t.Context()
	r := probeRegistry(t, s.URL)
	// Neither path should depend on the usage tables.
	probeExec(t, r, "ALTER TABLE objects RENAME TO unused_objects")
	for _, version := range []string{"v1", "v2"} {
		if version == "v2" {
			probeExec(t, r, `UPDATE storage_policies SET endpoint=?,options_json='{"token":"rotated"}',updated_at='v2'`, s.URL+"/new")
		}
		if r.LastProbe("dav", version) != nil {
			t.Fatal("different configuration reused")
		}
		d, ae := r.DriverForIO(ctx, "dav")
		if ae != nil {
			t.Fatal(ae)
		}
		if _, err := d.Probe(ctx); err != nil {
			t.Fatal(err)
		}
		if p, ae := r.ProbeWritePolicy(ctx, "dav"); ae != nil || p == nil || !p.Healthy {
			t.Fatalf("%s probe = %+v, %v", version, p, ae)
		}
	}
	if rotated.Load() != 2 {
		t.Fatalf("new endpoint and credentials: got %d requests, want 2", rotated.Load())
	}
	probeExec(t, r, "UPDATE storage_policies SET enabled=0")
	if d, ae := r.DriverForIO(ctx, "dav"); d != nil || ae == nil || ae.Code != domain.CodeStorageUnavailable {
		t.Fatalf("disabled driver = %T, %v", d, ae)
	}
	p, ae := r.ProbeWritePolicy(ctx, "dav")
	if ae != nil || p == nil || p.Healthy || p.Message != "存储策略已停用" || r.LastProbe("dav", "v2") != nil || hits.Load() != 4 {
		t.Fatalf("disabled probe = %+v, %v, hits=%d", p, ae, hits.Load())
	}
	probeExec(t, r, "DELETE FROM storage_policies")
	if d, ae := r.DriverForIO(ctx, "dav"); d != nil || ae == nil || ae.Code != domain.CodeResourceNotFound {
		t.Fatalf("missing driver = %T, %v", d, ae)
	}
	if p, ae := r.ProbeWritePolicy(ctx, "dav"); p != nil || ae == nil || ae.Code != domain.CodeResourceNotFound {
		t.Fatalf("missing probe = %+v, %v", p, ae)
	}
}

func TestProbeSharedCancellation(t *testing.T) {
	var hits atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	restarted, stopped := make(chan struct{}), make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		io.Copy(io.Discard, req.Body)
		if req.URL.Path == "/other" {
			w.WriteHeader(http.StatusMultiStatus)
			return
		}
		switch hits.Add(1) {
		case 1:
			close(started)
			select {
			case <-release:
			case <-req.Context().Done():
			}
		case 2:
			close(restarted)
			<-req.Context().Done()
			close(stopped)
		}
	}))
	defer s.Close()
	r := probeRegistry(t, s.URL)
	probeExec(t, r, `INSERT INTO storage_policies(id,name,label,driver,endpoint,created_at,updated_at)
		VALUES('other','other','other','webdav',?,'','v1')`, s.URL+"/other")
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	async := func(ctx context.Context, manual bool) <-chan *domain.ProbeResult {
		result := make(chan *domain.ProbeResult, 1)
		go func() {
			p, _ := r.probePolicy(ctx, "dav", manual)
			result <- p
		}()
		return result
	}
	leader, cancel := context.WithCancel(ctx)
	first := async(leader, false)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("probe did not start")
	}
	waiter, leave := context.WithCancel(ctx)
	second, third := async(waiter, false), async(ctx, false)
	for {
		r.probeMu.Lock()
		pending := r.probes["dav"].pending
		joined := pending != nil && pending.waiters == 3
		r.probeMu.Unlock()
		if joined {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("requests did not coalesce")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	leave()
	if <-first != nil || <-second != nil || r.LastProbe("dav", "v1") != nil {
		t.Fatal("canceled requests published a result")
	}
	if p, ae := r.ProbeWritePolicy(ctx, "other"); ae != nil || p == nil || !p.Healthy {
		t.Fatalf("independent probe = %+v, %v", p, ae)
	}
	close(release)
	saved := <-third
	if saved == nil || !saved.Healthy || hits.Load() != 1 {
		t.Fatalf("surviving request = %+v, hits=%d", saved, hits.Load())
	}
	manual, abort := context.WithCancel(ctx)
	fourth := async(manual, true)
	select {
	case <-restarted:
	case <-ctx.Done():
		t.Fatal("manual check did not start")
	}
	abort()
	if <-fourth != nil {
		t.Fatal("aborted check returned a result")
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("last cancellation left request running")
	}
	if p := r.LastProbe("dav", "v1"); p == nil || *p != *saved {
		t.Fatalf("aborted check replaced last observation: %+v", p)
	}
}

func TestProbeSuperseded(t *testing.T) {
	for _, action := range []string{"manual", "edit", "invalidate"} {
		t.Run(action, func(t *testing.T) {
			var hits atomic.Int32
			started, release := make(chan struct{}), make(chan struct{})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if hits.Add(1) == 1 {
					close(started)
					<-release
					w.WriteHeader(http.StatusMultiStatus)
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer s.Close()
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			r := probeRegistry(t, s.URL)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			old := make(chan *domain.ProbeResult, 1)
			go func() {
				p, _ := r.ProbeWritePolicy(ctx, "dav")
				old <- p
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("initial probe did not start")
			}
			version := "v1"
			switch action {
			case "manual":
				if p, ae := r.ProbePolicy(ctx, "dav"); ae != nil || p == nil || p.Healthy {
					t.Fatalf("manual = %+v, %v", p, ae)
				}
			case "edit":
				version = "v2"
				probeExec(t, r, "UPDATE storage_policies SET updated_at='v2'")
				if p, ae := r.ProbeWritePolicy(ctx, "dav"); ae != nil || p == nil || p.Healthy {
					t.Fatalf("new version = %+v, %v", p, ae)
				}
			case "invalidate":
				r.InvalidateProbe("dav")
			}
			unblock()
			if p := <-old; p != nil && p.Healthy {
				t.Fatalf("obsolete success returned: %+v", p)
			}
			last := r.LastProbe("dav", version)
			if action == "invalidate" && last != nil || action != "invalidate" && (last == nil || last.Healthy) {
				t.Fatalf("obsolete success published: %+v", last)
			}
			if p, ae := r.ProbeWritePolicy(ctx, "dav"); ae != nil || p == nil || p.Healthy || hits.Load() != 2 {
				t.Fatalf("after %s: %+v, %v, hits=%d", action, p, ae, hits.Load())
			}
		})
	}
}

func TestProbeCloudTokenRotation(t *testing.T) {
	var refreshes, probes atomic.Int32
	r := probeRegistry(t, "")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == "POST" && req.URL.Path == "/token":
			refreshes.Add(1)
			fmt.Fprint(w, `{"access_token":"fresh","refresh_token":"rotated","expires_in":3600}`)
		case req.Method == "GET" && req.URL.Path == "/me/drive" && req.Header.Get("Authorization") == "Bearer fresh":
			if probes.Add(1) == 2 {
				// The administrator changed drives after the refresh but before the response.
				if _, err := r.database.Exec(req.Context(), `UPDATE storage_policies
					SET options_json=json_set(options_json,'$.drive_id','other'),updated_at='v4'`); err != nil {
					t.Error(err)
				}
			}
			fmt.Fprint(w, "{}")
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer s.Close()
	raw, err := SecureOptions(map[string]any{"client_id": "test", "refresh_token": "old", "token_url": s.URL + "/token"}, r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	probeExec(t, r, "UPDATE storage_policies SET driver='onedrive', endpoint=?, options_json=?", s.URL, raw)
	for range 2 {
		if p, ae := r.ProbeWritePolicy(t.Context(), "dav"); ae != nil || p == nil || !p.Healthy {
			t.Fatalf("cloud probe = %+v, %v", p, ae)
		}
	}
	var updated string
	if err := r.database.QueryRow(t.Context(), "SELECT updated_at FROM storage_policies WHERE id='dav'").Scan(&updated); err != nil {
		t.Fatal(err)
	}
	last := r.LastProbe("dav", updated)
	if updated == "v1" || last == nil || !last.Healthy || r.LastProbe("dav", "v1") != nil || probes.Load() != 1 || refreshes.Load() != 1 {
		t.Fatalf("last = %+v, probes=%d refreshes=%d", last, probes.Load(), refreshes.Load())
	}
	probeExec(t, r, "UPDATE storage_policies SET options_json=?,updated_at='v3'", raw)
	p, ae := r.ProbePolicy(t.Context(), "dav")
	if p != nil || ae == nil || ae.Code != domain.CodeVersionConflict || r.LastProbe("dav", "v4") != nil {
		t.Fatalf("drive change treated as token rotation: %+v, %v", p, ae)
	}
}
