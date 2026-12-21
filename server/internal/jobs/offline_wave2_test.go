package jobs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meowpan/server/internal/domain"
)

func TestOfflineFailedRetryAllocatesCleanDownloadAndSucceeds(t *testing.T) {
	e := newOfflineEnv(t)
	var mu sync.Mutex
	var firstGID, secondGID string
	var secondDir string
	pollCount := 0
	removedResults := map[string]int{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var rpc struct {
			Method string
			Params []any
		}
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
			w.WriteHeader(400)
			return
		}
		switch rpc.Method {
		case "aria2.getVersion":
			fmt.Fprint(w, `{"result":{"version":"1.37.0"}}`)
		case "aria2.addUri":
			opts := rpc.Params[len(rpc.Params)-1].(map[string]any)
			gid := opts["gid"].(string)
			dir := opts["dir"].(string)
			if firstGID == "" {
				firstGID = gid
			} else {
				secondGID = gid
				secondDir = dir
				if err := e.stage(filepath.Base(dir)); err != nil {
					t.Error(err)
				}
			}
			fmt.Fprintf(w, `{"result":%q}`, gid)
		case "aria2.tellStatus":
			gid := rpc.Params[1].(string)
			if gid == firstGID {
				fmt.Fprint(w, `{"result":{"status":"error","errorCode":"1","errorMessage":"tracker timeout","totalLength":"10","completedLength":"0"}}`)
				return
			}
			if gid == secondGID {
				pollCount++
				if pollCount == 1 {
					fmt.Fprintf(w, `{"result":{"status":"active","totalLength":"10","completedLength":"4","downloadSpeed":"2048","uploadSpeed":"512","connections":"6","numSeeders":"3","files":[{"path":"%s/dir/a.txt","length":"5","completedLength":"4","selected":"true"},{"path":"%s/dir/b.txt","length":"5","completedLength":"0","selected":"true"}]}}`, secondDir, secondDir)
					return
				}
				fmt.Fprintf(w, `{"result":{"status":"complete","totalLength":"10","completedLength":"10","downloadSpeed":"0","uploadSpeed":"0","connections":"0","numSeeders":"0","files":[{"path":"%s/dir/a.txt","length":"5","completedLength":"5","selected":"true"},{"path":"%s/dir/b.txt","length":"5","completedLength":"5","selected":"true"}]}}`, secondDir, secondDir)
				return
			}
			fmt.Fprint(w, `{"error":{"code":1,"message":"GID is not found"}}`)
		case "aria2.forceRemove":
			gid := rpc.Params[1].(string)
			if gid == firstGID {
				fmt.Fprint(w, `{"error":{"code":1,"message":"Active Download not found for GID"}}`)
				return
			}
			fmt.Fprintf(w, `{"result":%q}`, gid)
		case "aria2.removeDownloadResult":
			gid := rpc.Params[1].(string)
			removedResults[gid]++
			fmt.Fprint(w, `{"result":"OK"}`)
		default:
			t.Errorf("unexpected aria2 method: %s", rpc.Method)
		}
	}))
	defer srv.Close()

	nodeID := e.node("aria2", srv.URL)
	job := e.submit(nodeID, false)

	// Run 1: execute without settleRun so the stale dead offline_runs row remains when user retries.
	j1, err := e.runner.claimNext(e.ctx, true, true)
	if err != nil || j1 == nil {
		t.Fatalf("claim first: %v", err)
	}
	e.runner.executeJob(e.ctx, j1)
	failedRow, err := e.runner.loadJobRow(e.ctx, job.ID)
	if err != nil || failedRow.Status != domain.JobFailed {
		t.Fatalf("expected failed after attempt 1, got %+v %v", failedRow, err)
	}
	if !strings.Contains(failedRow.ErrorMessage, "tracker timeout") {
		t.Fatalf("expected remote error in job error_message, got %q", failedRow.ErrorMessage)
	}
	if failedRow.toDTO().Result["remote_error"] != "tracker timeout" {
		t.Fatalf("expected remote_error in result_json, got %+v", failedRow.toDTO().Result)
	}

	// Retry via HTTP API: clears remote_id and result_json, leaves offline_runs row with stale GID.
	e.call("POST", "jobs/"+job.ID+"/retry", nil, 200, nil)
	var remoteID string
	if err := e.db.QueryRow(e.ctx, "SELECT remote_id FROM offline_runs WHERE job_id=?", job.ID).Scan(&remoteID); err != nil || remoteID != "" {
		t.Fatalf("expected cleared remote_id after retry, got %q %v", remoteID, err)
	}

	// Run 2: detects dead Aria2 GID, cleans it, allocates a fresh run_id/GID, and succeeds!
	e.run()

	mu.Lock()
	g1, g2 := firstGID, secondGID
	cleanedFirst := removedResults[firstGID]
	cleanedSecond := removedResults[secondGID]
	mu.Unlock()
	if g1 == "" || g2 == "" || g1 == g2 {
		t.Fatalf("expected distinct fresh GID on retry: first=%q second=%q", g1, g2)
	}
	if cleanedFirst == 0 || cleanedSecond == 0 {
		t.Fatalf("expected both GIDs cleaned from Aria2: first=%d second=%d", cleanedFirst, cleanedSecond)
	}
	e.assertBytes(job.ID, nodeID)
}

func TestDeleteJobEndpointAndCleanup(t *testing.T) {
	e := newOfflineEnv(t)
	var mu sync.Mutex
	removedGIDs := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var rpc struct {
			Method string
			Params []any
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		switch rpc.Method {
		case "aria2.getVersion":
			fmt.Fprint(w, `{"result":{"version":"1.37.0"}}`)
		case "aria2.tellStatus":
			fmt.Fprint(w, `{"result":{"status":"error","errorCode":"1","errorMessage":"failed"}}`)
		case "aria2.forceRemove":
			fmt.Fprint(w, `{"error":{"code":1,"message":"Active Download not found"}}`)
		case "aria2.removeDownloadResult":
			removedGIDs[rpc.Params[1].(string)] = true
			fmt.Fprint(w, `{"result":"OK"}`)
		default:
			fmt.Fprint(w, `{"result":"OK"}`)
		}
	}))
	defer srv.Close()

	nodeID := e.node("aria2", srv.URL)
	j := e.submit(nodeID, true)

	// Queued job cannot be deleted -> 409 VERSION_CONFLICT
	e.call("DELETE", "jobs/"+j.ID, nil, 409, nil)

	// Paused job cannot be deleted -> 409 VERSION_CONFLICT
	e.call("POST", "jobs/"+j.ID+"/pause", nil, 200, nil)
	e.call("DELETE", "jobs/"+j.ID, nil, 409, nil)

	// Attach an unsettled offline_runs + offline_saved + temp dir on disk, then cancel
	runID := "mp-11111111-2222-3333-4444-555555555555"
	if err := e.stage(runID); err != nil {
		t.Fatal(err)
	}
	snapRaw, _ := json.Marshal(nodeSnapshot{
		Node:   taskNode{ID: nodeID, nodeConfig: nodeConfig{Engine: "aria2", Endpoint: srv.URL, RemoteDir: "/downloads", Mount: e.mount}},
		Secret: "fixture-key",
	})
	sealed, err := e.cfg.Seal(string(snapRaw), runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(e.ctx, "INSERT INTO offline_runs(job_id,run_id,node_id,sealed_node,remote_id) VALUES(?,?,?,?,?)", j.ID, runID, nodeID, sealed, "stale-gid-99"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(e.ctx, "INSERT INTO offline_saved(job_id,relative_path,node_id) VALUES(?,?,?)", j.ID, "dir/a.txt", "n1"); err != nil {
		t.Fatal(err)
	}
	e.call("POST", "jobs/"+j.ID+"/cancel", nil, 200, nil)

	// Another non-admin user gets 404
	recOther := e.doReq("DELETE", "/api/v1/jobs/"+j.ID, nil, "usr-other", domain.RoleUser)
	if recOther.Code != 404 {
		t.Fatalf("other user delete expected 404, got %d %s", recOther.Code, recOther.Body.String())
	}

	// Owner deletes canceled job -> 204, settles Aria2 + temp dir + deletes all DB rows
	e.call("DELETE", "jobs/"+j.ID, nil, 204, nil)

	for _, table := range []string{"jobs", "offline_runs", "offline_saved", "offline_seeds"} {
		col := "job_id"
		if table == "jobs" {
			col = "id"
		}
		var n int
		if err := e.db.QueryRow(e.ctx, "SELECT COUNT(*) FROM "+table+" WHERE "+col+"=?", j.ID).Scan(&n); err != nil || n != 0 {
			t.Fatalf("expected 0 rows in %s after delete, got %d %v", table, n, err)
		}
	}
	mu.Lock()
	cleaned := removedGIDs["stale-gid-99"] && removedGIDs[ariaID(runID)]
	mu.Unlock()
	if !cleaned {
		t.Fatalf("expected stale Aria2 GIDs cleaned before delete, got %v", removedGIDs)
	}
	if _, err := os.Stat(filepath.Join(e.mount, runID)); !os.IsNotExist(err) {
		t.Fatalf("expected temp dir removed, stat err=%v", err)
	}
}

func TestOfflineLiveProgressDownloadAndImport(t *testing.T) {
	e := newOfflineEnv(t)
	var mu sync.Mutex
	var dir string
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var rpc struct {
			Method string
			Params []any
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		switch rpc.Method {
		case "aria2.getVersion":
			fmt.Fprint(w, `{"result":{"version":"1.37.0"}}`)
		case "aria2.addUri":
			opts := rpc.Params[len(rpc.Params)-1].(map[string]any)
			dir = opts["dir"].(string)
			if err := e.stage(filepath.Base(dir)); err != nil {
				t.Error(err)
			}
			fmt.Fprintf(w, `{"result":%q}`, opts["gid"])
		case "aria2.tellStatus":
			polls++
			if polls == 1 {
				fmt.Fprintf(w, `{"result":{"status":"active","totalLength":"10","completedLength":"5","downloadSpeed":"1048576","uploadSpeed":"65536","connections":"12","numSeeders":"7","files":[{"path":"%s/dir/a.txt","length":"5","completedLength":"5","selected":"true"},{"path":"%s/dir/b.txt","length":"5","completedLength":"0","selected":"true"}]}}`, dir, dir)
				return
			}
			fmt.Fprintf(w, `{"result":{"status":"complete","totalLength":"10","completedLength":"10","downloadSpeed":"0","uploadSpeed":"0","connections":"0","numSeeders":"0","files":[{"path":"%s/dir/a.txt","length":"5","completedLength":"5","selected":"true"},{"path":"%s/dir/b.txt","length":"5","completedLength":"5","selected":"true"}]}}`, dir, dir)
		case "aria2.forceRemove", "aria2.removeDownloadResult":
			fmt.Fprint(w, `{"result":"OK"}`)
		default:
			t.Errorf("unexpected method: %s", rpc.Method)
		}
	}))
	defer srv.Close()

	sub := &subscriber{userID: "usr-admin", ch: make(chan domain.JobDTO, 64)}
	e.runner.subscribe(sub)
	defer e.runner.unsubscribe(sub)

	nodeID := e.node("aria2", srv.URL)
	j := e.submit(nodeID, false)
	e.run()

	var sawDownloadTelemetry, sawImportingTelemetry bool
	for len(sub.ch) > 0 {
		frame := <-sub.ch
		res := frame.Result
		if res == nil {
			continue
		}
		if frame.Stage == "fetch" && res["download_speed_bps"] == "1048576" && res["upload_speed_bps"] == "65536" &&
			res["connections"] == float64(12) && res["num_seeders"] == float64(7) && res["phase"] == "downloading" {
			if filesList, ok := res["files"].([]any); ok && len(filesList) == 2 {
				sawDownloadTelemetry = true
			}
		}
		if frame.Stage == "store" && res["phase"] == "importing" && res["current_file"] != "" &&
			res["imported_bytes"] != nil && res["import_speed_bps"] != nil {
			if filesList, ok := res["files"].([]any); ok && len(filesList) == 2 {
				sawImportingTelemetry = true
			}
		}
	}
	if !sawDownloadTelemetry {
		t.Fatal("missing live download telemetry (speed/seeders/connections/files) in SSE frames")
	}
	if !sawImportingTelemetry {
		t.Fatal("missing live import (转存) telemetry (current_file/imported_bytes/import_speed_bps/files) in SSE frames")
	}

	finished, err := e.runner.loadJobRow(e.ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	finalRes := finished.toDTO().Result
	if finalRes["phase"] != "completed" || finalRes["imported_bytes"] != "10" || finalRes["total_files"] != float64(2) {
		t.Fatalf("unexpected final result_json: %+v", finalRes)
	}
	filesList, ok := finalRes["files"].([]any)
	if !ok || len(filesList) != 2 {
		t.Fatalf("expected 2 saved files in final result, got %+v", finalRes["files"])
	}
	for _, rawItem := range filesList {
		item := rawItem.(map[string]any)
		if item["status"] != "saved" || item["completed"] != item["size"] {
			t.Fatalf("expected file marked saved, got %+v", item)
		}
	}
}

func TestSettleRunCleansMainAndMetadataGIDsAndTempDir(t *testing.T) {
	for _, status := range []string{domain.JobSucceeded, domain.JobFailed, domain.JobCanceled} {
		t.Run(status, func(t *testing.T) {
			e := newOfflineEnv(t)
			var mu sync.Mutex
			var forceRemoved, resultRemoved []string
			metaGID := "meta000011112222"
			mainGID := "main999988887777"

			ariaStatus := "complete"
			if status == domain.JobFailed {
				ariaStatus = "error"
			} else if status == domain.JobCanceled {
				ariaStatus = "removed"
			}

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				var rpc struct {
					Method string
					Params []any
				}
				_ = json.NewDecoder(r.Body).Decode(&rpc)
				switch rpc.Method {
				case "aria2.tellStatus":
					gid := rpc.Params[1].(string)
					if gid == metaGID {
						fmt.Fprintf(w, `{"result":{"status":"complete","followedBy":[%q]}}`, mainGID)
						return
					}
					fmt.Fprintf(w, `{"result":{"status":%q,"totalLength":"10","completedLength":"10"}}`, ariaStatus)
				case "aria2.forceRemove":
					gid := rpc.Params[1].(string)
					forceRemoved = append(forceRemoved, gid)
					// Stopped tasks return error on forceRemove in real Aria2
					fmt.Fprint(w, `{"error":{"code":1,"message":"Active Download not found"}}`)
				case "aria2.removeDownloadResult":
					gid := rpc.Params[1].(string)
					resultRemoved = append(resultRemoved, gid)
					fmt.Fprint(w, `{"result":"OK"}`)
				default:
					t.Errorf("unexpected method %s", rpc.Method)
				}
			}))
			defer srv.Close()

			runID := "mp-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
			if err := e.stage(runID); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Format(time.RFC3339Nano)
			jobID := "job-settle-" + status
			if _, err := e.db.Exec(e.ctx, `INSERT INTO jobs(id,user_id,kind,status,stage,attempt,max_attempts,progress,payload_json,result_json,error_code,error_message,request_id,created_at,updated_at)
				VALUES(?,'usr-admin','offline_download',?,'done',1,5,100,'{}','{}','','','',?,?)`, jobID, status, now, now); err != nil {
				t.Fatal(err)
			}
			snapRaw, _ := json.Marshal(nodeSnapshot{
				Node:   taskNode{ID: "node-1", nodeConfig: nodeConfig{Engine: "aria2", Endpoint: srv.URL, RemoteDir: "/downloads", Mount: e.mount}},
				Secret: "fixture-key",
			})
			sealed, err := e.cfg.Seal(string(snapRaw), runID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.db.Exec(e.ctx, "INSERT INTO offline_runs(job_id,run_id,node_id,sealed_node,remote_id) VALUES(?,?,?,?,?)", jobID, runID, "node-1", sealed, metaGID); err != nil {
				t.Fatal(err)
			}

			if err := e.runner.settleRun(e.ctx, jobID); err != nil {
				t.Fatalf("settleRun failed for %s: %v", status, err)
			}

			mu.Lock()
			gotForce := slices.Clone(forceRemoved)
			gotResult := slices.Clone(resultRemoved)
			mu.Unlock()

			for _, wantGID := range []string{mainGID, metaGID, ariaID(runID)} {
				if !slices.Contains(gotForce, wantGID) || !slices.Contains(gotResult, wantGID) {
					t.Fatalf("status=%s missing cleanup for GID %q: force=%v result=%v", status, wantGID, gotForce, gotResult)
				}
			}
			if _, err := os.Stat(filepath.Join(e.mount, runID)); !os.IsNotExist(err) {
				t.Fatalf("status=%s temp dir not deleted: %v", status, err)
			}
			var runs int
			if err := e.db.QueryRow(e.ctx, "SELECT COUNT(*) FROM offline_runs WHERE job_id=?", jobID).Scan(&runs); err != nil || runs != 0 {
				t.Fatalf("status=%s offline_runs row not deleted: %d %v", status, runs, err)
			}
		})
	}
}
