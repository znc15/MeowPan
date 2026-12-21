package jobs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// aria2Mock is a minimal Aria2 JSON-RPC endpoint that records calls so the
// admin handlers can be exercised without a real aria2c.
type aria2Mock struct {
	mu                 sync.Mutex
	calls              []string
	args               []any
	options            map[string]string
	added              []string
	removed            []string
	removedResults     []string
	failForceRemoveGID map[string]bool
	purged             int
	secret             string
}

func (m *aria2Mock) record(method string, params []any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, strings.TrimPrefix(method, "aria2."))
	m.args = params
}

func (m *aria2Mock) Server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		params := call.Params
		if len(params) > 0 {
			if token, ok := params[0].(string); ok && strings.HasPrefix(token, "token:") {
				if m.secret != "" && token != "token:"+m.secret {
					fmt.Fprint(w, `{"error":{"message":"Unauthorized"}}`)
					return
				}
				params = params[1:]
			}
		}
		m.record(call.Method, params)
		switch strings.TrimPrefix(call.Method, "aria2.") {
		case "getVersion":
			fmt.Fprint(w, `{"result":{"version":"1.37.0","enabledFeatures":["BitTorrent","Async DNS"]}}`)
		case "getGlobalStat":
			fmt.Fprint(w, `{"result":{"downloadSpeed":"2048","uploadSpeed":"512","numActive":"1","numWaiting":"2","numStopped":"3","numStoppedTotal":"7"}}`)
		case "tellActive":
			fmt.Fprint(w, `{"result":[{"gid":"g1","status":"active","totalLength":"100","completedLength":"40","uploadLength":"5","downloadSpeed":"64","uploadSpeed":"8","connections":"4","numSeeders":"2","errorCode":"0","errorMessage":"","dir":"/data","infoHash":"abc","files":[{"path":"/data/a.bin"}]}]}`)
		case "tellWaiting":
			fmt.Fprint(w, `{"result":[{"gid":"g2","status":"waiting","totalLength":"10","files":[{"uris":[{"uri":"http://example.com/x"}]}]}]}`)
		case "tellStopped":
			fmt.Fprint(w, `{"result":[{"gid":"g3","status":"complete","files":[{"path":"/data/b.bin"}]}]}`)
		case "addUri":
			if len(params) > 0 {
				if uris, ok := params[0].([]any); ok && len(uris) > 0 {
					m.mu.Lock()
					m.added = append(m.added, uris[0].(string))
					m.mu.Unlock()
				}
			}
			fmt.Fprint(w, `{"result":"newgid"}`)
		case "addTorrent":
			fmt.Fprint(w, `{"result":"torrentgid"}`)
		case "forcePause", "unpause", "forceRemove":
			methodName := strings.TrimPrefix(call.Method, "aria2.")
			if methodName == "forceRemove" && len(params) > 0 {
				gid := fmt.Sprint(params[0])
				m.mu.Lock()
				shouldFail := m.failForceRemoveGID[gid]
				m.mu.Unlock()
				if shouldFail {
					fmt.Fprintf(w, `{"error":{"code":1,"message":"Active Download not found for GID#%s"}}`, gid)
					return
				}
			}
			if len(params) > 0 {
				m.mu.Lock()
				m.removed = append(m.removed, params[0].(string))
				m.mu.Unlock()
			}
			if methodName == "forceRemove" {
				fmt.Fprint(w, `{"result":""}`)
			} else {
				fmt.Fprint(w, `{"result":"g1"}`)
			}
		case "removeDownloadResult":
			if len(params) > 0 {
				m.mu.Lock()
				m.removedResults = append(m.removedResults, fmt.Sprint(params[0]))
				m.mu.Unlock()
			}
			fmt.Fprint(w, `{"result":"OK"}`)
		case "purgeDownloadResult":
			m.mu.Lock()
			m.purged++
			m.mu.Unlock()
			fmt.Fprint(w, `{"result":"OK"}`)
		case "getGlobalOption":
			m.mu.Lock()
			defer m.mu.Unlock()
			b, _ := json.Marshal(m.options)
			fmt.Fprintf(w, `{"result":%s}`, b)
		case "changeGlobalOption":
			m.mu.Lock()
			if len(params) > 0 {
				if opts, ok := params[0].(map[string]any); ok {
					for k, v := range opts {
						m.options[k] = fmt.Sprint(v)
					}
				}
			}
			m.mu.Unlock()
			fmt.Fprint(w, `{"result":"OK"}`)
		default:
			fmt.Fprint(w, `{"error":{"message":"unsupported method"}}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// aria2Env seeds one aria2 node pointed at the mock and returns its id.
func aria2Env(t *testing.T, mock *aria2Mock, endpoint string) (*offlineEnv, string) {
	t.Helper()
	e := newOfflineEnv(t)
	var v struct{ ID string }
	e.call("POST", "admin/offline-nodes", map[string]any{
		"engine": "aria2", "name": "Aria 节点", "region": "华南", "endpoint": endpoint,
		"secret": "s3cr3t", "enabled": true, "group_ids": []string{"grp-admin"},
	}, 201, &v)
	mock.secret = "s3cr3t"
	return e, v.ID
}

func TestAria2AdminStatus(t *testing.T) {
	mock := &aria2Mock{options: map[string]string{"max-concurrent-downloads": "5"}}
	srv := mock.Server(t)
	e, id := aria2Env(t, mock, srv.URL)

	var out aria2StatusDTO
	e.call("GET", "admin/aria2/"+id+"/status", nil, 200, &out)
	if !out.Connected || out.Version != "1.37.0" || out.DownloadSpeed != "2048" || out.UploadSpeed != "512" {
		t.Fatalf("status: %+v", out)
	}
	if out.NumActive != 1 || out.NumWaiting != 2 || out.NumStopped != 3 || out.NumStoppedTotal != 7 {
		t.Fatalf("counters: %+v", out)
	}
	if out.NodeID != id || out.Endpoint != srv.URL || out.Managed.Running {
		t.Fatalf("identity: %+v", out)
	}
	if len(out.EnabledFeatures) != 2 {
		t.Fatalf("features: %v", out.EnabledFeatures)
	}

	// An unknown node is a 404, not an empty status.
	rec := e.doReq("GET", "/api/v1/admin/aria2/exec-missing/status", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 404 {
		t.Fatalf("unknown node: %d %s", rec.Code, rec.Body.String())
	}
	// A non-aria2 node cannot serve the aria2 admin API.
	qb := e.node("qbittorrent", "https://example.com")
	rec = e.doReq("GET", "/api/v1/admin/aria2/"+qb+"/status", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 400 {
		t.Fatalf("qbittorrent node: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAria2AdminTasksAndActions(t *testing.T) {
	mock := &aria2Mock{options: map[string]string{}}
	srv := mock.Server(t)
	e, id := aria2Env(t, mock, srv.URL)

	var tasks struct {
		Active  []ariaTask `json:"active"`
		Waiting []ariaTask `json:"waiting"`
		Stopped []ariaTask `json:"stopped"`
	}
	e.call("GET", "admin/aria2/"+id+"/tasks", nil, 200, &tasks)
	if len(tasks.Active) != 1 || len(tasks.Waiting) != 1 || len(tasks.Stopped) != 1 {
		t.Fatalf("tasks: %+v", tasks)
	}
	active := tasks.Active[0]
	if active.GID != "g1" || active.Name != "a.bin" || active.Total != "100" || active.Completed != "40" || active.DownSpeed != "64" || active.Conn != 4 || active.Seeders != 2 || active.InfoHash != "abc" {
		t.Fatalf("active task: %+v", active)
	}
	if tasks.Waiting[0].Name != "http://example.com/x" || tasks.Stopped[0].Name != "b.bin" {
		t.Fatalf("fallback names: %+v %+v", tasks.Waiting[0], tasks.Stopped[0])
	}

	// A state filter must fetch only that collection.
	mock.calls = nil
	e.call("GET", "admin/aria2/"+id+"/tasks?state=waiting", nil, 200, &tasks)
	if len(tasks.Active) != 0 || len(tasks.Waiting) != 1 || len(tasks.Stopped) != 0 {
		t.Fatalf("filtered tasks: %+v", tasks)
	}
	for _, call := range mock.calls {
		if call != "tellWaiting" {
			t.Fatalf("unexpected RPC on filtered read: %v", mock.calls)
		}
	}
	rec := e.doReq("GET", "/api/v1/admin/aria2/"+id+"/tasks?state=bogus", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 400 {
		t.Fatalf("bad state: %d", rec.Code)
	}

	var added struct{ GID string }
	e.call("POST", "admin/aria2/"+id+"/tasks", map[string]any{"uri": "https://example.com/f.bin", "dir": "/data", "options": map[string]string{"max-download-limit": "1024"}}, 201, &added)
	if added.GID != "newgid" || len(mock.added) != 1 || mock.added[0] != "https://example.com/f.bin" {
		t.Fatalf("add uri: %+v %v", added, mock.added)
	}
	e.call("POST", "admin/aria2/"+id+"/tasks", map[string]any{"torrent_base64": "ZDRpbmZv"}, 201, &added)
	if added.GID != "torrentgid" {
		t.Fatalf("add torrent: %+v", added)
	}
	for _, bad := range []map[string]any{
		{},
		{"uri": "ftp://example.com/x"},
		{"uri": "https://a/x", "torrent_base64": "ZDRp"},
	} {
		rec = e.doReq("POST", "/api/v1/admin/aria2/"+id+"/tasks", mustJSON(t, bad), "usr-admin", domain.RoleAdmin)
		if rec.Code != 400 {
			t.Fatalf("invalid add %v: %d %s", bad, rec.Code, rec.Body.String())
		}
	}

	mock.removed = nil
	for _, action := range []string{"pause", "unpause", "remove"} {
		var out map[string]string
		e.call("POST", "admin/aria2/"+id+"/tasks/g1/"+action, nil, 200, &out)
		if out["gid"] != "g1" || out["action"] != action {
			t.Fatalf("%s: %v", action, out)
		}
	}
	if len(mock.removed) != 3 {
		t.Fatalf("control calls: %v", mock.removed)
	}
	rec = e.doReq("POST", "/api/v1/admin/aria2/"+id+"/tasks/g1/explode", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 400 {
		t.Fatalf("bad action: %d", rec.Code)
	}

	e.call("POST", "admin/aria2/"+id+"/purge", nil, 200, nil)
	if mock.purged != 1 {
		t.Fatalf("purge calls: %d", mock.purged)
	}
}

func TestAria2AdminRemoveStoppedTaskFallsBackToRemoveDownloadResult(t *testing.T) {
	mock := &aria2Mock{
		options:            map[string]string{},
		failForceRemoveGID: map[string]bool{"g3": true},
	}
	srv := mock.Server(t)
	e, id := aria2Env(t, mock, srv.URL)

	var out map[string]string
	e.call("POST", "admin/aria2/"+id+"/tasks/g3/remove", nil, 200, &out)
	if out["gid"] != "g3" || out["action"] != "remove" {
		t.Fatalf("unexpected remove response: %v", out)
	}
	mock.mu.Lock()
	calls := append([]string(nil), mock.calls...)
	removedResults := append([]string(nil), mock.removedResults...)
	mock.mu.Unlock()
	if len(removedResults) != 1 || removedResults[0] != "g3" {
		t.Fatalf("expected removeDownloadResult for g3, got %v (calls=%v)", removedResults, calls)
	}
	// Verify forceRemove was tried first, then removeDownloadResult.
	var sawForce, sawFallback bool
	for _, c := range calls {
		if c == "forceRemove" {
			sawForce = true
		}
		if c == "removeDownloadResult" && sawForce {
			sawFallback = true
		}
	}
	if !sawForce || !sawFallback {
		t.Fatalf("expected forceRemove -> removeDownloadResult fallback sequence, got %v", calls)
	}
}

func TestAria2AdminGlobalOptions(t *testing.T) {
	mock := &aria2Mock{options: map[string]string{"max-concurrent-downloads": "5", "max-overall-download-limit": "0"}}
	srv := mock.Server(t)
	e, id := aria2Env(t, mock, srv.URL)

	var options map[string]string
	e.call("GET", "admin/aria2/"+id+"/options", nil, 200, &options)
	if options["max-concurrent-downloads"] != "5" {
		t.Fatalf("options: %v", options)
	}

	e.call("PATCH", "admin/aria2/"+id+"/options", map[string]any{
		"options": map[string]string{"max-concurrent-downloads": "8", "max-overall-download-limit": "1048576"},
	}, 200, &options)
	if options["max-concurrent-downloads"] != "8" || options["max-overall-download-limit"] != "1048576" {
		t.Fatalf("updated options: %v", options)
	}

	for _, bad := range []map[string]any{
		{"options": map[string]string{}},
		{"options": map[string]string{"rpc-secret": "hijack"}},
		{"options": map[string]string{"max-concurrent-downloads": "999"}},
		{"options": map[string]string{"split": "many"}},
	} {
		rec := e.doReq("PATCH", "/api/v1/admin/aria2/"+id+"/options", mustJSON(t, bad), "usr-admin", domain.RoleAdmin)
		if rec.Code != 400 {
			t.Fatalf("invalid options %v: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
}

func TestAria2AdminManagedUnavailable(t *testing.T) {
	e := newOfflineEnv(t)
	// The managed path must fail closed when aria2c is absent instead of
	// reporting a running process.
	orig := aria2FallbackPaths
	aria2FallbackPaths = nil
	t.Cleanup(func() { aria2FallbackPaths = orig })
	t.Setenv("PATH", t.TempDir())
	var out ManagedAria2Status
	rec := e.doReq("POST", "/api/v1/admin/aria2/managed/start", []byte(`{"rpc_port":6800}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "aria2c") {
		t.Fatalf("managed start: %d %s", rec.Code, rec.Body.String())
	}
	missingBin := filepath.Join(t.TempDir(), "missing-aria2c")
	recExplicit := e.doReq("POST", "/api/v1/admin/aria2/managed/start", mustJSON(t, map[string]any{"rpc_port": 6800, "binary_path": missingBin}), "usr-admin", domain.RoleAdmin)
	if recExplicit.Code != 400 || !strings.Contains(recExplicit.Body.String(), "aria2c") {
		t.Fatalf("managed start explicit missing binary: %d %s", recExplicit.Code, recExplicit.Body.String())
	}
	e.call("POST", "admin/aria2/managed/stop", nil, 200, &out)
	if out.Running {
		t.Fatalf("stop: %+v", out)
	}
	// No RPC secret may ever appear in a managed response.
	if strings.Contains(strings.ToLower(rec.Body.String()), "secret") && strings.Contains(rec.Body.String(), "token:") {
		t.Fatalf("managed response leaks credentials: %s", rec.Body.String())
	}
}

func TestAria2AdminChangeOptionsExtended(t *testing.T) {
	mock := &aria2Mock{options: map[string]string{}}
	srv := mock.Server(t)
	e, id := aria2Env(t, mock, srv.URL)

	downloadDir := filepath.Join(t.TempDir(), "downloads")
	var options map[string]string
	e.call("PATCH", "admin/aria2/"+id+"/options", map[string]any{
		"options": map[string]string{
			"max-concurrent-downloads":   "8",
			"bt-max-peers":               "0",
			"seed-time":                  "120",
			"max-overall-download-limit": "2M",
			"max-download-limit":         "512K",
			"min-split-size":             "1M",
			"disk-cache":                 "64M",
			"seed-ratio":                 "2.5",
			"continue":                   "1",
			"follow-torrent":             "false",
			"check-certificate":          "true",
			"dir":                        downloadDir,
			"bt-tracker":                 "udp://a:80/announce\nudp://b:80/announce, http://c/announce",
		},
	}, 200, &options)
	if options["max-concurrent-downloads"] != "8" || options["bt-max-peers"] != "0" || options["seed-time"] != "120" ||
		options["max-overall-download-limit"] != "2M" || options["max-download-limit"] != "512K" ||
		options["min-split-size"] != "1M" || options["disk-cache"] != "64M" || options["seed-ratio"] != "2.5" {
		t.Fatalf("numeric/rate options: %v", options)
	}
	if options["continue"] != "true" || options["follow-torrent"] != "false" || options["check-certificate"] != "true" {
		t.Fatalf("bool options: %v", options)
	}
	if options["dir"] != downloadDir || options["bt-tracker"] != "udp://a:80/announce,udp://b:80/announce,http://c/announce" {
		t.Fatalf("dir/tracker options: %v", options)
	}
	e.call("PATCH", "admin/aria2/"+id+"/options", map[string]any{
		"options": map[string]string{"seed-ratio": "0", "bt-tracker": "", "continue": "0"},
	}, 200, &options)
	if options["seed-ratio"] != "0" || options["bt-tracker"] != "" || options["continue"] != "false" {
		t.Fatalf("boundary options: %v", options)
	}

	bad := []map[string]string{
		{"continue": "yes"},
		{"seed-ratio": "1e2"},
		{"seed-ratio": "1000.1"},
		{"max-overall-download-limit": "100MB"},
		{"disk-cache": "-1"},
		{"dir": "relative/path"},
		{"dir": filepath.Join(t.TempDir(), "a") + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "etc"},
		{"dir": filepath.Join(t.TempDir(), "bad\x00name")},
		{"bt-tracker": "udp://a\x00"},
		{"bt-tracker": strings.Repeat("a", 16385)},
		{"split": "65"},
		{"split": "0"},
		{"dir\r\n": filepath.Join(t.TempDir(), "x")},
		{"unknown": "x"},
	}
	for _, opts := range bad {
		rec := e.doReq("PATCH", "/api/v1/admin/aria2/"+id+"/options", mustJSON(t, map[string]any{"options": opts}), "usr-admin", domain.RoleAdmin)
		if rec.Code != 400 {
			t.Fatalf("invalid options %v: %d %s", opts, rec.Code, rec.Body.String())
		}
	}
}

func TestAria2ManagedPersistedConfig(t *testing.T) {
	e := newOfflineEnv(t)
	sealed, err := e.cfg.Seal("saved-secret", "aria2_managed")
	if err != nil {
		t.Fatal(err)
	}
	raw := mustJSON(t, map[string]any{
		"binary_path":  "/opt/custom/aria2c",
		"rpc_port":     16800,
		"download_dir": "/var/lib/meowpan/dl",
		"auto_start":   true,
		"secret_enc":   sealed,
	})
	if _, err = e.db.Exec(e.ctx, `INSERT INTO system_settings(key,value_json,updated_at,updated_by) VALUES('aria2_managed',?,?,?)`, string(raw), domain.NowUTC(), ""); err != nil {
		t.Fatal(err)
	}
	m := e.runner.ManagedAria2()
	st := m.Status()
	if st.Running || st.RPCPort != 16800 || st.RPCURL != "http://127.0.0.1:16800/jsonrpc" ||
		st.DownloadDir != "/var/lib/meowpan/dl" || st.BinaryPath != "/opt/custom/aria2c" {
		t.Fatalf("status from persisted config: %+v", st)
	}
	readStored := func() map[string]any {
		t.Helper()
		var value string
		if err := e.db.QueryRow(e.ctx, `SELECT value_json FROM system_settings WHERE key='aria2_managed'`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(value, "saved-secret") {
			t.Fatalf("stored managed config leaks plaintext secret: %s", value)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(value), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Server shutdown must not clear auto_start.
	if err = m.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if readStored()["auto_start"] != true {
		t.Fatalf("shutdown cleared auto_start: %v", readStored())
	}

	// Explicit stop clears auto_start and persists the sealed secret.
	if err = m.Stop(); err != nil {
		t.Fatal(err)
	}
	stored := readStored()
	if stored["auto_start"] != false || stored["rpc_port"] != float64(16800) || stored["download_dir"] != "/var/lib/meowpan/dl" {
		t.Fatalf("stop persisted config: %v", stored)
	}
	if enc, _ := stored["secret_enc"].(string); enc == "" {
		t.Fatalf("stop lost sealed secret: %v", stored)
	}
}

func TestLocateAria2BinaryExplicit(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "aria2c")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := locateAria2Binary(bin)
	if err != nil || filepath.Clean(got) != filepath.Clean(bin) {
		t.Fatalf("explicit binary: got %q err %v", got, err)
	}
	if _, err = locateAria2Binary(filepath.Join(dir, "missing-aria2c")); err == nil {
		t.Fatal("missing explicit binary accepted")
	}
	if _, err = locateAria2Binary(dir); err == nil {
		t.Fatal("directory accepted as binary")
	}
}

// aria2EnvWithSettings seeds system settings so the legacy node resolves.
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var _ = db.PutSetting
