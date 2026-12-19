package files

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/storage"
)

func uploadHarness(t *testing.T) *filesHarness {
	h := newFilesHarness(t)
	// Keep the harness identity middleware and use the production quota service.
	h.service.authSvc = auth.NewService(h.db, h.cfg)
	return h
}

func checkUploadQuota(t *testing.T, h *filesHarness, used, reserved int64) {
	t.Helper()
	var gotUsed, gotReserved int64
	err := h.db.QueryRow(context.Background(), "SELECT quota_used_bytes, quota_reserved_bytes FROM users WHERE id = 'usr-a'").Scan(&gotUsed, &gotReserved)
	if err != nil || gotUsed != used || gotReserved != reserved {
		t.Fatalf("used=%d reserved=%d, want %d/%d, err=%v", gotUsed, gotReserved, used, reserved, err)
	}
}

func TestUploadRecoveryConcurrentParts(t *testing.T) {
	h := uploadHarness(t)
	ctx := context.Background()
	if _, err := h.db.Exec(ctx, "UPDATE users SET quota_limit_bytes = 9 WHERE id = 'usr-a'"); err != nil {
		t.Fatal(err)
	}
	body := `{"display_name":"parts.txt","total_size_bytes":"9"}`
	headers := map[string]string{"Idempotency-Key": "parts-retry"}
	create := func() string {
		r := h.do("POST", "/api/v1/uploads", "usr-a", body, headers)
		if r.Status != 201 {
			t.Fatalf("create %d %s", r.Status, r.Body)
		}
		return decodeData[map[string]any](t, r)["upload_id"].(string)
	}
	id := create()
	if create() != id {
		t.Fatal("create replay returned a different session")
	}
	path := "/api/v1/uploads/" + id
	if r := h.do("POST", path+"/parts/1/sign", "usr-a", ""); r.Status != 400 {
		t.Fatalf("local storage returned %d", r.Status)
	}
	var wg sync.WaitGroup
	for i, data := range []string{"abc", "def", "ghi"} {
		wg.Go(func() {
			r := h.do("PUT", fmt.Sprintf("%s/parts/%d", path, i+1), "usr-a", data)
			if r.Status != 200 {
				t.Errorf("part %d: %d %s", i+1, r.Status, r.Body)
			}
		})
	}
	wg.Wait()
	var n int
	if err := h.db.QueryRow(ctx, "SELECT confirmed_bytes FROM upload_sessions WHERE id = ?", id).Scan(&n); err != nil || n != 9 {
		t.Fatalf("stored progress %d, err=%v", n, err)
	}
	for _, data := range []string{"d", "def", "def"} {
		r := h.do("PUT", path+"/parts/2", "usr-a", data)
		if got := decodeData[map[string]any](t, r)["confirmed_bytes"]; got != fmt.Sprint(6+len(data)) {
			t.Fatalf("replaced part: %v", got)
		}
	}
	checkUploadQuota(t, h, 0, 9)
	get := decodeData[map[string]any](t, h.do("GET", path, "usr-a", ""))
	if get["confirmed_bytes"] != "9" || len(get["parts"].([]any)) != 3 || get["direct_upload"] != false {
		t.Fatalf("resume metadata: %v", get)
	}
	r := h.do("POST", path+"/complete", "usr-a", "")
	if r.Status != 201 {
		t.Fatalf("complete: %s", r.Body)
	}
	node := decodeData[map[string]any](t, r)["id"].(string)
	if data := h.do("GET", "/api/v1/files/"+node+"/download", "usr-a", ""); string(data.Body) != "abcdefghi" {
		t.Fatalf("assembled %q", data.Body)
	}
	if r := h.do("DELETE", path, "usr-a", ""); r.Status != 400 {
		t.Fatalf("cancel completed upload: %d", r.Status)
	}
	checkUploadQuota(t, h, 9, 0)
}

func TestUploadRecoveryCancelPendingAndExpired(t *testing.T) {
	h := uploadHarness(t)
	headers := map[string]string{"Idempotency-Key": "lost-create"}
	r := h.do("POST", "/api/v1/uploads", "usr-a", `{"display_name":"cancel.txt","total_size_bytes":"3"}`, headers)
	id := decodeData[map[string]any](t, r)["upload_id"].(string)
	path := "/api/v1/uploads/" + id
	if r := h.do("PUT", path+"/parts/1", "usr-a", "abc"); r.Status != 200 {
		t.Fatal(r.Status)
	}
	stale, err := h.service.loadUploadSession(context.Background(), "usr-a", id)
	if err != nil {
		t.Fatal(err)
	}
	if r := h.do("DELETE", "/api/v1/uploads/pending", "usr-b", "", headers); r.Status != 204 {
		t.Fatal(r.Status)
	}
	checkUploadQuota(t, h, 0, 3)
	if _, err := h.db.Exec(context.Background(), "UPDATE upload_sessions SET expires_at = ? WHERE id = ?", time.Now().Add(-time.Minute).Format(time.RFC3339Nano), id); err != nil {
		t.Fatal(err)
	}
	if data := decodeData[map[string]any](t, h.do("GET", path, "usr-a", "")); data["status"] != "expired" {
		t.Fatal(data["status"])
	}
	if r := h.do("DELETE", "/api/v1/uploads/pending", "usr-a", "", headers); r.Status != 204 {
		t.Fatalf("pending cancel: %d %s", r.Status, r.Body)
	}
	if r := h.do("DELETE", path, "usr-a", ""); r.Status != 204 {
		t.Fatal(r.Status)
	}
	checkUploadQuota(t, h, 0, 0)
	rec := httptest.NewRecorder()
	h.service.confirmPart(rec, httptest.NewRequest("PUT", path+"/parts/1", nil), stale, domain.CompletedPart{PartNo: 1, SizeBytes: 3})
	if rec.Code != 400 {
		t.Fatalf("late confirmation: %d", rec.Code)
	}
	get := decodeData[map[string]any](t, h.do("GET", path, "usr-a", ""))
	if get["status"] != "canceled" || get["confirmed_bytes"] != "0" || len(get["parts"].([]any)) != 0 || len(h.driver.multi) != 0 {
		t.Fatalf("cancel failed: %v", get)
	}
}

func uploadBucket(t *testing.T, loseReply bool) *storage.S3Driver {
	t.Helper()
	var mu sync.Mutex
	var object string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		q := r.URL.Query()
		if !strings.HasPrefix(r.URL.Path, "/test/tenant/u/usr-a/up") {
			t.Error("wrong object path")
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "PUT")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if q.Has("uploads") {
			object = ""
			io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>a+/=b</UploadId></InitiateMultipartUploadResult>")
			return
		}
		if r.Method == http.MethodHead && loseReply && object == "abc" {
			w.Header().Set("ETag", `"complete-tag"`)
			w.Header().Set("Content-Length", "3")
			return
		}
		if q.Get("uploadId") != "a+/=b" {
			t.Error("wrong provider upload id")
		}
		switch r.Method {
		case "PUT":
			if q.Get("partNumber") != "1" || r.ContentLength != 3 {
				t.Error("wrong part number or length")
			}
			if r.Header.Get("Authorization") == "" && (q.Get("X-Amz-SignedHeaders") != "content-length;host" || q.Get("X-Amz-Expires") != "600" || len(q.Get("X-Amz-Signature")) != 64) {
				t.Error("invalid signed part scope")
			}
			if r.Header.Get("Cookie") != "" || r.Header.Get("X-CSRF-Token") != "" {
				t.Error("site credentials on object storage request")
			}
			w.Header().Set("ETag", `"remote-tag"`)
			data, _ := io.ReadAll(r.Body)
			object = string(data)
		case "GET":
			if q.Get("max-parts") != "1" || q.Get("part-number-marker") != "0" || r.Header.Get("Authorization") == "" {
				t.Error("invalid ListParts")
			}
			fmt.Fprintf(w, `<ListPartsResult><UploadId>a+/=b</UploadId><Part><PartNumber>1</PartNumber><ETag>"remote-tag"</ETag><Size>%d</Size></Part></ListPartsResult>`, len(object))
		case "POST":
			data, _ := io.ReadAll(r.Body)
			if object != "abc" || !strings.Contains(string(data), "remote-tag") {
				t.Error("completed with unverified data")
			}
			if loseReply {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			io.WriteString(w, `<CompleteMultipartUploadResult><ETag>"complete-tag"</ETag></CompleteMultipartUploadResult>`)
		default:
			t.Errorf("unexpected %s", r.Method)
		}
	}))
	t.Cleanup(srv.Close)
	return storage.NewPresetS3Driver("r2", config.S3Config{Endpoint: srv.URL, Region: "auto", Bucket: "test", Prefix: "tenant/", AccessKeyID: "example", SecretAccessKey: "example-secret", ForcePathStyle: true}, srv.Client())
}

func TestUploadDirectS3(t *testing.T) {
	h := uploadHarness(t)
	h.reg.driver = uploadBucket(t, true)
	r := h.do("POST", "/api/v1/uploads", "usr-a", `{"display_name":"direct.txt","total_size_bytes":"3"}`)
	created := decodeData[map[string]any](t, r)
	if created["direct_upload"] != true || created["chunk_size_bytes"] != "5242880" {
		t.Fatalf("direct session: %v", created)
	}
	path := "/api/v1/uploads/" + created["upload_id"].(string)
	part := path + "/parts/1"
	for _, tc := range []struct {
		route, user string
		status      int
	}{
		{part + "/sign", "usr-b", 404}, {part + "/confirm", "usr-b", 404}, {part + "/sign", "", 401}, {path + "/parts/2/sign", "usr-a", 400}, {part + "/confirm", "usr-a", 400},
	} {
		if r := h.do("POST", tc.route, tc.user, `{"size_bytes":"3","etag":"forged"}`); r.Status != tc.status {
			t.Errorf("%s: %d", tc.route, r.Status)
		}
	}
	get := decodeData[map[string]any](t, h.do("GET", path, "usr-a", ""))
	if get["confirmed_bytes"] != "0" || get["direct_upload"] != true {
		t.Fatal("premature confirmation or missing direct capability")
	}
	r = h.do("POST", part+"/sign", "usr-a", "")
	if r.Status != 200 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("sign: %d", r.Status)
	}
	signed := decodeData[map[string]any](t, r)["url"].(string)
	req, err := http.NewRequest("PUT", signed, strings.NewReader("abc"))
	if err != nil {
		t.Fatal("invalid URL")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal("direct PUT failed")
	}
	res.Body.Close()
	for range 2 {
		r = h.do("POST", part+"/confirm", "usr-a", "")
		receipt := decodeData[map[string]any](t, r)
		if receipt["confirmed_bytes"] != "3" || receipt["etag"] != `"remote-tag"` {
			t.Fatalf("confirmation %v", receipt)
		}
	}
	r = h.do("POST", path+"/complete", "usr-a", "")
	if r.Status != 201 {
		t.Fatalf("complete %d %s", r.Status, r.Body)
	}
	if r := h.do("POST", part+"/sign", "usr-a", ""); r.Status != 400 {
		t.Fatal("signed completed upload")
	}
	checkUploadQuota(t, h, 3, 0)
}

func TestUploadWriteRulesAndFolderLocks(t *testing.T) {
	h := uploadHarness(t)
	folder := h.createFolder("usr-a", "root", "inbox")
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := h.db.Exec(t.Context(), stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO storage_policies(id,name,label,driver,quota_total_bytes,max_file_size_bytes,allowed_mime_types,created_at,updated_at)
		VALUES ('incoming','incoming','收件','local',3,3,'["text/plain"]','','')`)
	exec(`INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','incoming')`)
	exec(`INSERT INTO folder_policies(node_id, policy_id) VALUES (?, 'incoming')`, folder.ID)
	exec(`INSERT INTO webdav_accounts(id,user_id,name,username,password_hash,root_path,read_only,created_at)
		VALUES('editor','usr-a','editor','editor','','/',0,'')`)
	lock := func() {
		exec(`INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at)
			VALUES('usr-a',?,'editor','token','0',?)`, folder.ID, time.Now().Unix()+60)
	}
	body := fmt.Sprintf(`{"parent_id":%q,"display_name":"message.txt","total_size_bytes":"3"}`, folder.ID)
	lock()
	if r := h.do("POST", "/api/v1/uploads", "usr-a", body); r.Status != 423 {
		t.Fatalf("locked create: %d", r.Status)
	}
	checkUploadQuota(t, h, 0, 0)
	exec("DELETE FROM dav_locks")
	r := h.do("POST", "/api/v1/uploads", "usr-a", body)
	created := decodeData[map[string]any](t, r)
	if created["policy_id"] != "incoming" {
		t.Fatalf("directory policy: %s", r.Body)
	}
	path := "/api/v1/uploads/" + created["upload_id"].(string)
	if r := h.do("PUT", path+"/parts/1", "usr-a", "abc"); r.Status != 200 {
		t.Fatal(r.Status)
	}
	lock()
	if r := h.do("POST", path+"/complete", "usr-a", ""); r.Status != 423 {
		t.Fatalf("locked completion: %d", r.Status)
	}
	checkUploadQuota(t, h, 0, 3)
	exec("DELETE FROM dav_locks")
	exec("DELETE FROM group_policies WHERE policy_id='incoming'")
	if r := h.do("PUT", path+"/parts/1", "usr-a", "abc"); r.Status != 403 {
		t.Fatalf("revoked part: %d", r.Status)
	}
	if r := h.do("POST", path+"/complete", "usr-a", ""); r.Status != 403 {
		t.Fatalf("revoked commit: %d %s", r.Status, r.Body)
	}
	checkUploadQuota(t, h, 0, 0)
	var n int
	if err := h.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM nodes WHERE parent_id=?", folder.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("unauthorized files=%d, err=%v", n, err)
	}
}

func TestUploadRoutingFallbackBeforeSession(t *testing.T) {
	h := uploadHarness(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := h.db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	var heads, initiations, parts atomic.Int32
	var failInit, failProbe atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "HEAD":
			heads.Add(1)
			if failProbe.Load() {
				w.WriteHeader(503)
			}
		case "POST":
			if !r.URL.Query().Has("uploads") {
				t.Error("unexpected POST")
			}
			initiations.Add(1)
			if failInit.Load() {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, "<InitiateMultipartUploadResult><UploadId>store-id</UploadId></InitiateMultipartUploadResult>")
		case "PUT":
			parts.Add(1)
			w.WriteHeader(503)
		case "DELETE":
			w.WriteHeader(204)
		default:
			t.Error(r.Method)
		}
	}))
	defer srv.Close()
	h.cfg.S3 = config.S3Config{Endpoint: srv.URL, Region: "east", Bucket: "test", AccessKeyID: "fixture", SecretAccessKey: "test-only", ForcePathStyle: true}
	reg := storage.NewRegistry(h.db, h.cfg)
	h.service.storageReg = reg
	exec("UPDATE storage_policies SET enabled=1,endpoint=?,region='east',bucket='test' WHERE id='pol-s3'", srv.URL)
	exec("INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','pol-s3')")
	folder := h.createFolder("usr-a", "root", "incoming")
	exec("INSERT INTO folder_policies(node_id,policy_id) VALUES(?,'pol-s3')", folder.ID)
	create := func(name, policy string, want int) map[string]any {
		t.Helper()
		body := fmt.Sprintf(`{"parent_id":%q,"policy_id":%q,"display_name":%q,"total_size_bytes":"3"}`, folder.ID, policy, name)
		r := h.do("POST", "/api/v1/uploads", "usr-a", body)
		if r.Status != want {
			t.Fatalf("create %s: %d %s", name, r.Status, r.Body)
		}
		if want != 201 {
			return nil
		}
		return decodeData[map[string]any](t, r)
	}
	cancel := func(v map[string]any) {
		t.Helper()
		if r := h.do("DELETE", "/api/v1/uploads/"+v["upload_id"].(string), "usr-a", ""); r.Status != 204 {
			t.Fatal(r.Status, string(r.Body))
		}
	}
	for i := range 8 {
		s := create(fmt.Sprintf("batch-%d.txt", i), "", 201)
		if s["policy_id"] != "pol-s3" || s["direct_upload"] != true {
			t.Fatalf("folder not used: %v", s)
		}
		cancel(s)
	}
	if heads.Load() != 1 || initiations.Load() != 8 {
		t.Fatalf("8 uploads: probes=%d initiations=%d", heads.Load(), initiations.Load())
	}
	t.Logf("8 multipart sessions: probes=%d initiations=%d", heads.Load(), initiations.Load())
	failInit.Store(true)
	fallback := create("failover.txt", "", 201)
	if fallback["policy_id"] != "pol-local" || fallback["direct_upload"] != false || initiations.Load() != 9 {
		t.Fatalf("failed multipart setup did not switch to local: %v", fallback)
	}
	checkUploadQuota(t, h, 0, 3)
	cancel(fallback)
	create("manual.txt", "pol-s3", 503)
	checkUploadQuota(t, h, 0, 0)

	// An established remote upload stays on its chosen driver if a part fails.
	failInit.Store(false)
	current := create("active.txt", "", 201)
	if heads.Load() != 2 || current["policy_id"] != "pol-s3" {
		t.Fatal("failed init did not expire prior health", heads.Load())
	}
	path := "/api/v1/uploads/" + current["upload_id"].(string)
	if r := h.do("PUT", path+"/parts/1", "usr-a", "abc"); r.Status != 503 {
		t.Fatal(r.Status)
	}
	stored, err := h.service.loadUploadSession(ctx, "usr-a", current["upload_id"].(string))
	if err != nil || stored.PolicyID != "pol-s3" || stored.Status != "open" || parts.Load() != 1 {
		t.Fatal("part failure changed session", err)
	}
	checkUploadQuota(t, h, 0, 3)
	cancel(current)
	failProbe.Store(true)
	down := create("unavailable.txt", "", 201)
	if down["policy_id"] != "pol-local" || heads.Load() != 3 {
		t.Fatalf("failed part did not invalidate health, %v, probes=%d", down, heads.Load())
	}
	cancel(down)
	failProbe.Store(false)
	if probe, ae := reg.ProbePolicy(ctx, "pol-s3"); ae != nil || !probe.Healthy {
		t.Fatal(probe, ae)
	}
	recovered := create("recovered.txt", "", 201)
	if recovered["policy_id"] != "pol-s3" || heads.Load() != 4 {
		t.Fatal("manual probe did not restore routing")
	}
	cancel(recovered)
	exec("UPDATE storage_policies SET quota_total_bytes=2 WHERE id='pol-s3'")
	full := create("full.txt", "", 201)
	if full["policy_id"] != "pol-local" {
		t.Fatal("cached health bypassed quota")
	}
	cancel(full)
	exec("UPDATE storage_policies SET quota_total_bytes=32 WHERE id='pol-s3'")
	exec("UPDATE group_policies SET weight=1 WHERE policy_id='pol-s3'")
	exec("INSERT INTO group_policies(group_id,policy_id,weight) VALUES('grp-user','pol-local',0)")
	failInit.Store(true)
	previous := initiations.Load()
	create("zero-weight.txt", "", 503)
	if initiations.Load() != previous+1 {
		t.Fatal("retried the failed folder as a weighted candidate")
	}
	checkUploadQuota(t, h, 0, 0)
}
