package jobs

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

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func TestOfflineHeartbeatRound(t *testing.T) {
	e := newOfflineEnv(t)
	const delay = 100 * time.Millisecond
	var mu sync.Mutex
	var active, peak int
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		active++
		peak = max(peak, active)
		hits[r.URL.Path]++
		mu.Unlock()
		time.Sleep(delay)
		mu.Lock()
		active--
		mu.Unlock()
		if r.URL.Path == "/0" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"result":{"version":"1.37"}}`)
	}))
	defer srv.Close()
	var failed string
	for i := range 8 {
		id := e.node("aria2", fmt.Sprintf("%s/%d", srv.URL, i))
		if i == 0 {
			failed = id
		}
	}
	e.call("POST", "admin/offline-nodes", nodeConfig{Name: "disabled", Engine: "aria2", Endpoint: srv.URL + "/disabled"}, 201, nil)

	start := time.Now()
	e.runner.heartbeat(e.ctx)
	elapsed := time.Since(start)
	mu.Lock()
	t.Logf("8 nodes, delay %s, peak %d, round %s", delay, peak, elapsed)
	if peak != 4 || active != 0 || len(hits) != 8 {
		t.Errorf("peak=%d active=%d requests=%v", peak, active, hits)
	}
	for i := range 8 {
		if hits[fmt.Sprintf("/%d", i)] != 1 {
			t.Errorf("requests=%v", hits)
			break
		}
	}
	mu.Unlock()

	rec := e.doReq("GET", "/api/v1/jobs/offline-nodes", nil, "usr-admin", domain.RoleUser)
	var nodes []map[string]any
	decodeEnvelope(t, rec, &nodes)
	if rec.Code != 200 || len(nodes) != 8 {
		t.Fatalf("node list: status=%d count=%d", rec.Code, len(nodes))
	}
	for _, n := range nodes {
		want := "online"
		if n["id"] == failed {
			want = "offline"
		}
		checked, _ := n["checked_at"].(string)
		if _, ok := parseTimeStr(checked); !ok || n["health"] != want {
			t.Fatalf("health=%v checked_at=%q, want %s and a timestamp", n["health"], checked, want)
		}
		for field := range n {
			switch field {
			case "id", "name", "region", "mode", "engine", "health", "checked_at", "speed_limit_kbps", "capabilities":
			default:
				t.Fatalf("unexpected member field %q", field)
			}
		}
	}
}

func (e *offlineEnv) startHeartbeat(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.runner.heartbeat(ctx)
	}()
	return done
}

func TestOfflineHeartbeatCancel(t *testing.T) {
	e := newOfflineEnv(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		<-r.Context().Done()
	}))
	defer srv.Close()
	for range 6 {
		e.node("aria2", srv.URL)
	}
	checked := domain.NowUTC()
	if _, err := e.db.Exec(e.ctx, "UPDATE offline_nodes SET checked_at=?,health='online' WHERE id<>?", checked, legacyAria); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	done := e.startHeartbeat(ctx)
	e.waitCondition("four slow probes", 2*time.Second, func() bool { return calls.Load() >= 4 })
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("heartbeat did not stop on cancellation")
	}
	var unchanged int
	err := e.db.QueryRow(e.ctx, "SELECT COUNT(*) FROM offline_nodes WHERE checked_at=? AND health='online'", checked).Scan(&unchanged)
	if err != nil || calls.Load() != 4 || unchanged != 6 {
		t.Fatalf("requests=%d unchanged=%d err=%v", calls.Load(), unchanged, err)
	}
}

func TestOfflineHeartbeatConcurrentChanges(t *testing.T) {
	e := newOfflineEnv(t)
	var calls atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 4 {
			<-release
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"result":{"version":"1.37"}}`)
	}))
	defer srv.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	edited := e.node("aria2", srv.URL)
	disabled := e.node("aria2", srv.URL)
	manual := e.node("aria2", srv.URL)
	put := func(key string, value any, at string) {
		t.Helper()
		if err := e.db.WithTx(e.ctx, func(tx *db.Tx) error {
			return db.PutSetting(e.ctx, tx, key, value, "usr-admin", at)
		}); err != nil {
			t.Fatal(err)
		}
	}
	put("aria2_enabled", true, domain.NowUTC())
	put("aria2_rpc_url", srv.URL+"/legacy", domain.NowUTC())

	done := e.startHeartbeat(e.ctx)
	e.waitCondition("pending probes", 2*time.Second, func() bool { return calls.Load() == 4 })
	cfg := nodeConfig{Name: "edited", Engine: "aria2", Endpoint: srv.URL, Enabled: true, RemoteDir: `D:\`, Mount: e.mount}
	e.call("PUT", "admin/offline-nodes/"+edited, cfg, 200, nil)
	cfg.Enabled = false
	e.call("PUT", "admin/offline-nodes/"+disabled, cfg, 200, nil)
	e.call("POST", "admin/offline-nodes/"+manual+"/probe", nil, 200, nil)
	put("aria2_rpc_url", srv.URL+"/new", domain.NowUTC())
	unblock()
	<-done

	var nodes []taskNode
	e.call("GET", "admin/offline-nodes", nil, 200, &nodes)
	if len(nodes) != 4 || calls.Load() != 5 {
		t.Fatalf("nodes=%d requests=%d", len(nodes), calls.Load())
	}
	for _, n := range nodes {
		if n.ID == manual {
			if n.Health != "online" || n.Checked == "" {
				t.Fatalf("manual probe overwritten: %s %q", n.Health, n.Checked)
			}
			continue
		}
		if n.Checked != "" || n.Health != "unknown" {
			t.Fatalf("stale heartbeat for %s: %s %q", n.ID, n.Health, n.Checked)
		}
		if n.ID == edited && (n.RemoteDir != "D:/" || newPeer(n).dir("run") != "D:/run") {
			t.Fatalf("drive root lost: %q", n.RemoteDir)
		}
	}

	// The new credential and the preceding check can share a clock tick.
	e.call("POST", "admin/offline-nodes/"+legacyAria+"/probe", nil, 200, nil)
	var checked string
	if err := e.db.QueryRow(e.ctx, "SELECT checked_at FROM offline_nodes WHERE id=?", legacyAria).Scan(&checked); err != nil || checked == "" {
		t.Fatalf("legacy probe: %q %v", checked, err)
	}
	key, err := e.cfg.Seal("new-key", "aria2")
	if err != nil {
		t.Fatal(err)
	}
	put("secret:aria2", key, checked)
	var members []taskNode
	e.call("GET", "jobs/offline-nodes", nil, 200, &members)
	if len(members) != 3 {
		t.Fatalf("member nodes=%d", len(members))
	}
	for _, n := range members {
		if n.ID == legacyAria && (n.Checked != checked || n.Health != "unknown") {
			t.Fatalf("legacy check after key change: %s %q", n.Health, n.Checked)
		}
	}
}

func TestOfflineProbeDispatchSnapshot(t *testing.T) {
	e := newOfflineEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"result":{"version":"1.37"}}`)
	}))
	defer srv.Close()
	id := e.node("aria2", srv.URL)
	nodes, err := e.runner.taskNodes(e.ctx, db.SiteSettings{})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("snapshot: nodes=%d err=%v", len(nodes), err)
	}
	e.call("POST", "admin/offline-nodes/"+id+"/probe", nil, 200, nil)
	if _, err := e.runner.chooseNode(e.ctx, nodes, id, "drive"); err != nil {
		t.Fatalf("newer health blocked dispatch: %v", err)
	}
	cfg := nodes[0].nodeConfig
	cfg.Enabled = false
	e.call("PUT", "admin/offline-nodes/"+id, cfg, 200, nil)
	if _, err := e.runner.chooseNode(e.ctx, nodes, id, "drive"); err == nil {
		t.Fatal("successful probe dispatched to a disabled node")
	}
}
