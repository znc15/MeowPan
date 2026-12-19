package jobs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/storage"
)

const testMagnet = "magnet:?xt=urn:btih:0123456789012345678901234567890123456789"
const torrentData = "d4:infod6:lengthi5e4:name5:a.txt12:piece lengthi16384e6:pieces20:01234567890123456789ee"

type offlineEnv struct {
	*jobsEnv
	cfg   *config.Config
	mount string
}

func newOfflineEnv(t *testing.T) *offlineEnv {
	env := newJobsEnv(t)
	cfg := &config.Config{DataDir: t.TempDir(), MasterKeys: map[string][]byte{"v1": bytes.Repeat([]byte{1}, 32)}, ActiveKeyVer: "v1", MaxUploadBytes: 5 << 30}
	local := storage.NewRegistry(env.db, cfg)
	env.runner.storageReg = local
	env.runner.ConfigureOffline(cfg, files.NewService(env.db, cfg, auth.NewService(env.db, cfg), local, env.runner), nil)
	if _, e := env.db.Exec(env.ctx, `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,etag,created_at,updated_at)
 VALUES('dest','usr-admin','usr-admin','root','target','target','folder','folder','pol-local','test','now','now')`); e != nil {
		t.Fatal(e)
	}
	return &offlineEnv{env, cfg, t.TempDir()}
}
func (e *offlineEnv) call(method, route string, body any, want int, out any) {
	e.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	rec := e.doReq(method, "/api/v1/"+route, b, "usr-admin", domain.RoleAdmin)
	if rec.Code != want {
		e.t.Fatalf("%s %s: %d %s", method, route, rec.Code, rec.Body.String())
	}
	if out != nil {
		decodeEnvelope(e.t, rec, out)
	}
}
func (e *offlineEnv) node(engine, endpoint string) string {
	e.t.Helper()
	var v struct{ ID string }
	e.call("POST", "admin/offline-nodes", map[string]any{"engine": engine, "name": "测试节点", "region": "华南", "endpoint": endpoint, "username": "test", "secret": "fixture-key", "enabled": true, "group_ids": []string{"grp-admin"}, "remote_dir": "/downloads", "mount_path": e.mount, "speed_limit_kbps": 80}, 201, &v)
	return v.ID
}
func (e *offlineEnv) submit(node string, torrent bool) domain.JobDTO {
	e.t.Helper()
	in := map[string]any{"node_id": node, "parent_id": "dest"}
	if torrent {
		in["torrent_base64"] = base64.StdEncoding.EncodeToString([]byte(torrentData))
	} else {
		in["url"] = testMagnet
	}
	var j domain.JobDTO
	e.call("POST", "jobs/offline", in, 201, &j)
	return j
}
func (e *offlineEnv) run() {
	e.t.Helper()
	j, err := e.runner.claimNext(e.ctx, true)
	if err != nil || j == nil {
		e.t.Fatalf("no queued job: %v", err)
	}
	e.runner.executeJob(e.ctx, j)
	if err = e.runner.settleRun(e.ctx, j.ID); err != nil {
		e.t.Fatal(err)
	}
}
func (e *offlineEnv) assertBytes(job, executor string) {
	e.t.Helper()
	row, err := e.runner.loadJobRow(e.ctx, job)
	if err != nil || row.Status != "succeeded" || row.Progress != 100 {
		e.t.Fatalf("job: %+v %v", row, err)
	}
	result := row.toDTO().Result
	if result["mode"] != "drive" || result["executor_id"] != executor || result["saved_count"] != float64(2) {
		e.t.Fatalf("unexpected result: %v", result)
	}
	for name, want := range map[string]string{"a.txt": "hello", "b.txt": "world"} {
		var key string
		err = e.db.QueryRow(e.ctx, `SELECT o.storage_key FROM nodes n JOIN objects o ON n.object_id=o.id JOIN nodes d ON d.id=n.parent_id
   WHERE n.owner_id='usr-admin' AND d.parent_id='dest' AND d.display_name='dir' AND n.display_name=?`, name).Scan(&key)
		if err != nil {
			e.t.Fatal(err)
		}
		driver, _, ae := e.runner.storageReg.DriverForPolicy(e.ctx, "pol-local")
		if ae != nil {
			e.t.Fatal(ae)
		}
		f, _, err := driver.OpenRange(e.ctx, key, 0, 5)
		if err != nil {
			e.t.Fatal(err)
		}
		buf, err := io.ReadAll(f)
		f.Close()
		if err != nil || string(buf) != want {
			e.t.Fatalf("%s: %q %v", name, buf, err)
		}
	}
	var used, reserved int64
	if err = e.db.QueryRow(e.ctx, "SELECT quota_used_bytes,quota_reserved_bytes FROM users WHERE id='usr-admin'").Scan(&used, &reserved); err != nil || used != 10 || reserved != 0 {
		e.t.Fatalf("quota %d %d %v", used, reserved, err)
	}
	entries, err := os.ReadDir(e.mount)
	if err != nil || len(entries) != 1 || entries[0].Name() != "unrelated" {
		e.t.Fatalf("temporary directory cleanup: %v %v", entries, err)
	}
}
func (e *offlineEnv) stage(run string) error {
	if err := os.MkdirAll(filepath.Join(e.mount, run, "dir"), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(e.mount, run, "dir", "a.txt"), []byte("hello"), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(e.mount, run, "dir", "b.txt"), []byte("world"), 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(e.mount, "unrelated"), []byte("keep"), 0600)
}

func TestOfflineImportPeers(t *testing.T) {
	for _, engine := range []string{"aria2", "qbittorrent"} {
		for _, torrent := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/torrent=%t", engine, torrent), func(t *testing.T) {
				env := newOfflineEnv(t)
				var mu sync.Mutex
				var dir, tag string
				var deleted bool
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					if engine == "aria2" {
						var rpc struct {
							Method string
							Params []any
						}
						if json.NewDecoder(r.Body).Decode(&rpc) != nil || len(rpc.Params) < 1 || rpc.Params[0] != "token:fixture-key" {
							t.Error("RPC credentials")
							w.WriteHeader(400)
							return
						}
						switch rpc.Method {
						case "aria2.getVersion":
							fmt.Fprint(w, `{"result":{"version":"1.37.0"}}`)
						case "aria2.addUri", "aria2.addTorrent":
							if torrent && (rpc.Method != "aria2.addTorrent" || rpc.Params[1] != base64.StdEncoding.EncodeToString([]byte(torrentData))) || !torrent && (rpc.Method != "aria2.addUri" || rpc.Params[1].([]any)[0] != testMagnet) {
								t.Error("incorrect aria2 input")
							}
							opts := rpc.Params[len(rpc.Params)-1].(map[string]any)
							if opts["max-download-limit"] != "10000" {
								t.Error("aria2 speed")
							}
							dir = opts["dir"].(string)
							if err := env.stage(filepath.Base(dir)); err != nil {
								t.Error(err)
							}
							fmt.Fprint(w, `{"result":"metadata"}`)
						case "aria2.tellStatus":
							if rpc.Params[1] == "metadata" {
								fmt.Fprint(w, `{"result":{"status":"complete","followedBy":["payload"]}}`)
								return
							}
							fmt.Fprintf(w, `{"result":{"status":"complete","totalLength":"10","completedLength":"10","files":[{"path":"%s/dir/a.txt","length":"5"},{"path":"%s/dir/b.txt","length":"5"}]}}`, dir, dir)
						default:
							t.Error(rpc.Method)
						}
						return
					}
					route := strings.TrimPrefix(r.URL.Path, "/api/v2/")
					if route != "auth/login" {
						cookie, err := r.Cookie("SID")
						if err != nil || cookie.Value != "sid" || r.Referer() == "" {
							t.Error("qBittorrent session missing")
							w.WriteHeader(401)
							return
						}
					}
					switch route {
					case "auth/login":
						if r.FormValue("username") != "test" || r.FormValue("password") != "fixture-key" {
							t.Error("invalid credentials")
						}
						http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid", Path: "/"})
						fmt.Fprint(w, "Ok.")
					case "app/version":
						fmt.Fprint(w, "v5.0.2")
					case "torrents/add":
						tag, dir = r.FormValue("tags"), r.FormValue("savepath")
						if tag == "" || dir != "/downloads/"+tag || r.FormValue("dlLimit") != "10000" {
							t.Error("invalid qb options")
						}
						if torrent {
							f, _, err := r.FormFile("torrents")
							if err != nil {
								t.Error(err)
								return
							}
							data, _ := io.ReadAll(f)
							f.Close()
							if string(data) != torrentData {
								t.Error("invalid torrent")
							}
						} else if r.FormValue("urls") != testMagnet {
							t.Error("invalid magnet")
						}
						if err := env.stage(tag); err != nil {
							t.Error(err)
						}
						fmt.Fprint(w, "Ok.")
					case "torrents/info":
						if r.URL.Query().Get("tag") != tag {
							t.Error("wrong tag")
						}
						fmt.Fprintf(w, `[{"hash":"owned","tags":"%s","save_path":"%s","progress":1,"total_size":10,"completed":10,"state":"uploading"}]`, tag, dir)
					case "torrents/files":
						if r.URL.Query().Get("hash") != "owned" {
							t.Error("wrong torrent")
						}
						fmt.Fprint(w, `[{"name":"dir/a.txt","size":5},{"name":"dir/b.txt","size":5}]`)
					case "torrents/delete":
						if r.FormValue("hashes") != "owned" || r.FormValue("deleteFiles") != "false" {
							t.Error("unsafe removal")
						}
						deleted = true
					default:
						t.Error(route)
					}
				}))
				defer srv.Close()
				id := env.node(engine, srv.URL)
				requested := id
				if engine == "aria2" && !torrent {
					requested = env.node("aria2", "http://127.0.0.1:0")
				}
				j := env.submit(requested, torrent)
				env.run()
				env.assertBytes(j.ID, id)
				mu.Lock()
				defer mu.Unlock()
				if engine == "qbittorrent" && !deleted {
					t.Error("remote task retained")
				}
			})
		}
	}
}

func TestOfflinePermissionsAndNodeCRUD(t *testing.T) {
	e := newOfflineEnv(t)
	endpoint := "http://127.0.0.1:0/rpc"
	id := e.node("aria2", endpoint)
	rec := e.doReq("GET", "/api/v1/admin/offline-nodes", nil, "usr-admin", domain.RoleUser)
	if rec.Code != 403 {
		t.Fatal(rec.Code)
	}
	rec = e.doReq("GET", "/api/v1/jobs/offline-nodes", nil, "usr-admin", domain.RoleUser)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), id) || strings.Contains(rec.Body.String(), endpoint) || strings.Contains(rec.Body.String(), e.mount) || strings.Contains(rec.Body.String(), "fixture-key") {
		t.Fatal("wrong node projection")
	}
	var cfg, secret string
	if e.db.QueryRow(e.ctx, "SELECT config_json,credential FROM offline_nodes WHERE id=?", id).Scan(&cfg, &secret) != nil || secret == "" || strings.Contains(cfg+secret, "fixture-key") {
		t.Fatal("node secret storage")
	}
	e.call("POST", "jobs/offline", map[string]any{"url": testMagnet, "parent_id": "missing"}, 400, nil)
	j := e.submit(id, false)
	var n nodeConfig
	if err := json.Unmarshal([]byte(cfg), &n); err != nil {
		t.Fatal(err)
	}
	n.Groups = []string{"grp-user"}
	e.call("PUT", "admin/offline-nodes/"+id, n, 200, nil)
	e.call("POST", "jobs/offline", map[string]any{"url": testMagnet, "node_id": id}, 403, nil)
	e.run()
	s, err := e.getJob(j.ID)
	if err != nil || s.Status != "failed" || s.Stage != "parse" || !strings.Contains(s.ErrorMessage, "权限") {
		t.Fatalf("permission check %+v %v", s, err)
	}
	e.call("DELETE", "admin/offline-nodes/"+id, nil, 204, nil)
}

func TestOfflineForeignTorrentIsUntouched(t *testing.T) {
	e := newOfflineEnv(t)
	var modified atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			fmt.Fprint(w, "Ok.")
		case "/api/v2/app/version":
			fmt.Fprint(w, "v5.0.0")
		case "/api/v2/torrents/add":
			fmt.Fprint(w, "Ok.")
		case "/api/v2/torrents/info":
			fmt.Fprintf(w, `[{"hash":"other","tags":"%s","save_path":"/downloads/other","progress":1,"state":"uploading"}]`, r.URL.Query().Get("tag"))
		default:
			modified.Store(true)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	id := e.node("qbittorrent", srv.URL)
	e.call("POST", "admin/offline-nodes/"+id+"/probe", nil, 200, nil)
	j := e.submit(id, true)
	e.run()
	row, err := e.runner.loadJobRow(e.ctx, j.ID)
	if err != nil || row.Status != "failed" || row.ErrorMessage != errOwnership.Error() || modified.Load() {
		t.Fatalf("foreign torrent: %+v %v", row, err)
	}
	var runs int
	if err = e.db.QueryRow(e.ctx, "SELECT COUNT(*) FROM offline_runs WHERE job_id=?", j.ID).Scan(&runs); err != nil || runs != 0 {
		t.Fatalf("blocked retry %d %v", runs, err)
	}
}

func TestOfflineLegacyAriaDirect(t *testing.T) {
	e := newOfflineEnv(t)
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Method string
			Params []any
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil || call.Params[0] != "token:legacy-test" {
			t.Error("legacy credentials missing")
			w.WriteHeader(401)
			return
		}
		switch call.Method {
		case "aria2.addUri":
			if _, ok := call.Params[2].(map[string]any)["dir"]; ok {
				t.Error("legacy save path overridden")
			}
			fmt.Fprint(w, `{"result":"legacy-gid"}`)
		case "aria2.tellStatus":
			fmt.Fprint(w, `{"result":{"status":"complete","completedLength":"8","totalLength":"8"}}`)
		default:
			t.Error(call.Method)
		}
	}))
	defer rpc.Close()
	key, err := e.cfg.Seal("legacy-test", "aria2")
	if err != nil {
		t.Fatal(err)
	}
	if err = e.db.WithTx(e.ctx, func(tx *db.Tx) error {
		for k, v := range map[string]any{"aria2_enabled": true, "aria2_rpc_url": rpc.URL, "secret:aria2": key} {
			if err := db.PutSetting(e.ctx, tx, k, v, "usr-admin", domain.NowUTC()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var j domain.JobDTO
	e.call("POST", "jobs/offline", map[string]string{"url": testMagnet}, 201, &j)
	e.run()
	row, err := e.runner.loadJobRow(e.ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	dto := row.toDTO()
	if dto.Status != "succeeded" || dto.Result["mode"] != "node" || dto.Result["executor_id"] != legacyAria || dto.Result["node_id"] != nil {
		t.Fatalf("legacy result: %+v", dto)
	}
}

func TestOfflineCheckpointAndInvalidManifest(t *testing.T) {
	e := newOfflineEnv(t)
	job := e.submit(e.node("aria2", "http://127.0.0.1:0"), false)
	j, err := e.runner.claimNext(e.ctx, true)
	if err != nil || j == nil {
		t.Fatal(err)
	}
	n := taskNode{ID: "test", nodeConfig: nodeConfig{Mount: e.mount, Engine: "aria2"}}
	b, err := e.runner.startRun(e.ctx, j, n)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.stage(b.Run); err != nil {
		t.Fatal(err)
	}
	list := []remoteFile{{Name: "dir/a.txt", Size: 5}, {Name: "dir/b.txt", Size: 5}}
	for _, bad := range [][]remoteFile{{{Name: "../unrelated", Size: 4}}, {{Name: "dir/a.txt", Size: 3}}, {{Name: "dir/a.txt", Size: 5}, {Name: "dir/b.txt", Size: 5}}} {
		if err = e.runner.importFiles(e.ctx, j, job.Payload, b, bad, 9); err == nil {
			t.Fatal("invalid manifest accepted")
		}
	}
	// A pre-existing file blocks only the second write. Retrying must not
	// duplicate the first committed node, version or quota charge.
	folder, err := e.runner.offlineFolder(e.ctx, j, "dest", "pol-local", "dir")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.runner.offlineFolder(e.ctx, j, folder, "pol-local", "b.txt"); err != nil {
		t.Fatal(err)
	}
	if err = e.runner.importFiles(e.ctx, j, job.Payload, b, list, 10); err == nil {
		t.Fatal("conflict silently overwritten")
	}
	var count int
	if err = e.db.QueryRow(e.ctx, "SELECT COUNT(*) FROM offline_saved WHERE job_id=?", job.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("checkpoint count %d %v", count, err)
	}
	if _, err = e.db.Exec(e.ctx, "UPDATE nodes SET normalized_name='other',display_name='other' WHERE parent_id=? AND kind='folder'", folder); err != nil {
		t.Fatal(err)
	}
	if err = e.runner.importFiles(e.ctx, j, job.Payload, b, list, 10); err != nil {
		t.Fatal(err)
	}
	if err = e.db.QueryRow(e.ctx, "SELECT COUNT(*) FROM node_versions").Scan(&count); err != nil || count != 2 {
		t.Fatalf("versions %d %v", count, err)
	}
}

func TestOfflineRestartPauseCancel(t *testing.T) {
	e := newOfflineEnv(t)
	var adds, stops, pauses, resumes atomic.Int32
	var paused atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc struct {
			Method string
			Params []any
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		switch rpc.Method {
		case "aria2.getVersion":
			fmt.Fprint(w, `{"result":{"version":"1.37"}}`)
		case "aria2.addUri":
			adds.Add(1)
			if err := e.stage(filepath.Base(rpc.Params[2].(map[string]any)["dir"].(string))); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"result":"gid"}`)
		case "aria2.tellStatus":
			if paused.Load() {
				fmt.Fprint(w, `{"result":{"status":"paused"}}`)
			} else {
				fmt.Fprint(w, `{"result":{"status":"active","completedLength":"5","totalLength":"10"}}`)
			}
		case "aria2.forcePause":
			pauses.Add(1)
			paused.Store(true)
			fmt.Fprint(w, `{"result":"gid"}`)
		case "aria2.unpause":
			resumes.Add(1)
			paused.Store(false)
			fmt.Fprint(w, `{"result":"gid"}`)
		case "aria2.forceRemove":
			stops.Add(1)
			fmt.Fprint(w, `{"result":"gid"}`)
		default:
			t.Error(rpc.Method)
		}
	}))
	defer srv.Close()
	j := e.submit(e.node("aria2", srv.URL), false)
	run := func() func() {
		ctx, cancel := context.WithCancel(e.ctx)
		done := make(chan struct{})
		go func() { defer close(done); e.runner.Start(ctx) }()
		return func() { cancel(); <-done }
	}
	stop := run()
	e.waitCondition("fetching", 2*time.Second, func() bool { s, _ := e.getJob(j.ID); return s.Progress > 2 })
	stop()
	stop = run()
	e.waitCondition("resumed", 2*time.Second, func() bool { s, _ := e.getJob(j.ID); return s.Attempt == 2 && s.Progress > 2 && s.Stage == "fetch" })
	e.call("POST", "jobs/"+j.ID+"/pause", nil, 200, nil)
	e.waitCondition("peer paused", 2*time.Second, func() bool { return pauses.Load() > 0 })
	stop()
	stop = run()
	defer stop()
	if s, _ := e.getJob(j.ID); s.Status != "paused" {
		t.Fatal(s)
	}
	e.call("POST", "jobs/"+j.ID+"/retry", nil, 200, nil)
	e.waitCondition("peer resumed", 2*time.Second, func() bool { return resumes.Load() > 0 })
	e.call("POST", "jobs/"+j.ID+"/cancel", nil, 200, nil)
	e.waitCondition("peer removed", 2*time.Second, func() bool { entries, _ := os.ReadDir(e.mount); return stops.Load() > 0 && len(entries) == 1 })
	if adds.Load() != 1 {
		t.Fatalf("resubmitted %d", adds.Load())
	}
}
