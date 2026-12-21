package files

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	"github.com/meowpan/server/internal/storage"
)

func setPolicyUploadOptions(t *testing.T, h *filesHarness, policyID, raw string) {
	t.Helper()
	if _, err := h.db.Exec(t.Context(), "UPDATE storage_policies SET options_json=? WHERE id=?", raw, policyID); err != nil {
		t.Fatalf("set policy options: %v", err)
	}
}

func requireExpiryWithin(t *testing.T, value any, want time.Duration) {
	t.Helper()
	text, ok := value.(string)
	if !ok {
		t.Fatalf("expires_at = %#v", value)
	}
	expires, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatalf("parse expires_at %q: %v", text, err)
	}
	delta := time.Until(expires)
	if delta < want-2*time.Minute || delta > want+2*time.Minute {
		t.Fatalf("expires in %s, want about %s", delta, want)
	}
}

func TestUploadPolicyOptionsAppliedAndSnapshot(t *testing.T) {
	h := uploadHarness(t)
	setPolicyUploadOptions(t, h, "pol-local", `{"chunk_size_mib":2,"parallel_parts":5,"session_ttl_hours":12}`)

	headers := map[string]string{"Idempotency-Key": "policy-options-1"}
	body := `{"display_name":"policy.bin","total_size_bytes":"1572864"}`
	rec := h.do(http.MethodPost, "/api/v1/uploads", "usr-a", body, headers)
	if rec.Status != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Status, string(rec.Body))
	}
	created := decodeData[map[string]any](t, rec)
	id := created["upload_id"].(string)
	if created["chunk_size_bytes"] != "2097152" || created["parallel_parts"] != float64(5) || created["direct_upload"] != false {
		t.Fatalf("created session: %+v", created)
	}
	requireExpiryWithin(t, created["expires_at"], 12*time.Hour)

	replay := h.do(http.MethodPost, "/api/v1/uploads", "usr-a", body, headers)
	if replay.Status != http.StatusCreated {
		t.Fatalf("idempotent replay: %d %s", replay.Status, string(replay.Body))
	}
	replayed := decodeData[map[string]any](t, replay)
	if replayed["upload_id"] != id || replayed["parallel_parts"] != float64(5) || replayed["chunk_size_bytes"] != "2097152" {
		t.Fatalf("replayed session: %+v", replayed)
	}
	var sessions int
	if err := h.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM upload_sessions").Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("idempotent replay created %d sessions, err=%v", sessions, err)
	}

	// Changing the policy must not alter the open session's chunk or expiry.
	setPolicyUploadOptions(t, h, "pol-local", `{"chunk_size_mib":1,"parallel_parts":2,"session_ttl_hours":48}`)
	got := decodeData[map[string]any](t, h.do(http.MethodGet, "/api/v1/uploads/"+id, "usr-a", ""))
	if got["chunk_size_bytes"] != "2097152" || got["expires_at"] != created["expires_at"] || got["direct_upload"] != false {
		t.Fatalf("snapshot changed: %+v", got)
	}
	if got["parallel_parts"] != float64(2) {
		t.Fatalf("GET parallel_parts = %v, want current policy 2", got["parallel_parts"])
	}
	part := strings.Repeat("x", 1572864)
	if put := h.do(http.MethodPut, "/api/v1/uploads/"+id+"/parts/1", "usr-a", part); put.Status != http.StatusOK {
		t.Fatalf("put old session part under 2 MiB snapshot: %d %s", put.Status, string(put.Body))
	}
	completed := h.do(http.MethodPost, "/api/v1/uploads/"+id+"/complete", "usr-a", "")
	if completed.Status != http.StatusCreated {
		t.Fatalf("complete old session: %d %s", completed.Status, string(completed.Body))
	}
	node := decodeData[domain.NodeDTO](t, completed)
	if node.SizeBytes != "1572864" {
		t.Fatalf("completed size = %s", node.SizeBytes)
	}
	download := h.do(http.MethodGet, "/api/v1/files/"+node.ID+"/download", "usr-a", "")
	if download.Status != http.StatusOK || len(download.Body) != len(part) {
		t.Fatalf("download: status=%d bytes=%d", download.Status, len(download.Body))
	}

	// New sessions use the updated options.
	rec = h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"display_name":"policy-new.bin","total_size_bytes":"1572864"}`)
	if rec.Status != http.StatusCreated {
		t.Fatalf("create with updated options: %d %s", rec.Status, string(rec.Body))
	}
	next := decodeData[map[string]any](t, rec)
	if next["chunk_size_bytes"] != "1048576" || next["parallel_parts"] != float64(2) {
		t.Fatalf("updated session: %+v", next)
	}
	requireExpiryWithin(t, next["expires_at"], 48*time.Hour)
	if put := h.do(http.MethodPut, "/api/v1/uploads/"+next["upload_id"].(string)+"/parts/1", "usr-a", part); put.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("part over 1 MiB policy chunk: %d %s", put.Status, string(put.Body))
	}
	if r := h.do(http.MethodDelete, "/api/v1/uploads/"+next["upload_id"].(string), "usr-a", ""); r.Status != http.StatusNoContent {
		t.Fatalf("cancel new session: %d %s", r.Status, string(r.Body))
	}

	// Null values inherit the site defaults again.
	setPolicyUploadOptions(t, h, "pol-local", `{"chunk_size_mib":null,"parallel_parts":null,"session_ttl_hours":null,"upload_mode":null}`)
	rec = h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"display_name":"policy-default.bin","total_size_bytes":"0"}`)
	if rec.Status != http.StatusCreated {
		t.Fatalf("create inherited: %d %s", rec.Status, string(rec.Body))
	}
	fallback := decodeData[map[string]any](t, rec)
	if fallback["chunk_size_bytes"] != "1024" || fallback["parallel_parts"] != float64(10) {
		t.Fatalf("inherited session: %+v", fallback)
	}
	requireExpiryWithin(t, fallback["expires_at"], 24*time.Hour)
}

func TestUploadModeProxyOnS3PreservesMinimumChunk(t *testing.T) {
	h := uploadHarness(t)
	h.reg.driver = uploadBucket(t, false)
	setPolicyUploadOptions(t, h, "pol-local", `{"upload_mode":"proxy","chunk_size_mib":1}`)

	rec := h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"display_name":"proxy.txt","total_size_bytes":"3"}`)
	if rec.Status != http.StatusCreated {
		t.Fatalf("create proxy: %d %s", rec.Status, string(rec.Body))
	}
	created := decodeData[map[string]any](t, rec)
	id := created["upload_id"].(string)
	if created["direct_upload"] != false || created["chunk_size_bytes"] != "5242880" || created["parallel_parts"] != float64(10) {
		t.Fatalf("proxy session: %+v", created)
	}
	sign := h.do(http.MethodPost, "/api/v1/uploads/"+id+"/parts/1/sign", "usr-a", "")
	if sign.Status != http.StatusBadRequest || bytes.Contains(sign.Body, []byte(`"url"`)) {
		t.Fatalf("proxy sign: %d %s", sign.Status, string(sign.Body))
	}
	if confirm := h.do(http.MethodPost, "/api/v1/uploads/"+id+"/parts/1/confirm", "usr-a", ""); confirm.Status != http.StatusBadRequest {
		t.Fatalf("proxy confirm: %d %s", confirm.Status, string(confirm.Body))
	}
	if put := h.do(http.MethodPut, "/api/v1/uploads/"+id+"/parts/1", "usr-a", "abc"); put.Status != http.StatusOK {
		t.Fatalf("proxy part: %d %s", put.Status, string(put.Body))
	}
	if completed := h.do(http.MethodPost, "/api/v1/uploads/"+id+"/complete", "usr-a", ""); completed.Status != http.StatusCreated {
		t.Fatalf("proxy complete: %d %s", completed.Status, string(completed.Body))
	}

	// Auto mode still offers direct uploads and honors a larger policy chunk.
	setPolicyUploadOptions(t, h, "pol-local", `{"upload_mode":"auto","chunk_size_mib":8}`)
	rec = h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"display_name":"auto.txt","total_size_bytes":"3"}`)
	if rec.Status != http.StatusCreated {
		t.Fatalf("create auto: %d %s", rec.Status, string(rec.Body))
	}
	auto := decodeData[map[string]any](t, rec)
	if auto["direct_upload"] != true || auto["chunk_size_bytes"] != "8388608" {
		t.Fatalf("auto session: %+v", auto)
	}
	if sign := h.do(http.MethodPost, "/api/v1/uploads/"+auto["upload_id"].(string)+"/parts/1/sign", "usr-a", ""); sign.Status != http.StatusOK {
		t.Fatalf("auto sign: %d %s", sign.Status, string(sign.Body))
	}

	// Proxy mode still grows the S3 part size to keep at most 10,000 parts.
	h.cfg.MaxUploadBytes = 100000000000
	if _, err := h.db.Exec(t.Context(), `UPDATE users SET quota_limit_bytes = 100000000000 WHERE id = 'usr-a'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(t.Context(), `UPDATE storage_policies SET max_file_size_bytes = 100000000000 WHERE id = 'pol-local'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(t.Context(), `UPDATE groups SET max_file_size_bytes = 100000000000 WHERE id = 'grp-user'`); err != nil {
		t.Fatal(err)
	}
	setPolicyUploadOptions(t, h, "pol-local", `{"upload_mode":"proxy","chunk_size_mib":1}`)
	rec = h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"display_name":"parts-count.txt","total_size_bytes":"52428800001"}`)
	if rec.Status != http.StatusCreated {
		t.Fatalf("create 10000-part proxy upload: %d %s", rec.Status, string(rec.Body))
	}
	counted := decodeData[map[string]any](t, rec)
	if counted["direct_upload"] != false || counted["chunk_size_bytes"] != "5242881" {
		t.Fatalf("proxy S3 part count adjustment: %+v", counted)
	}
}

func TestUploadModeAndTTLSnapshotSurvivePolicyChange(t *testing.T) {
	h := uploadHarness(t)
	h.reg.driver = uploadBucket(t, false)
	setPolicyUploadOptions(t, h, "pol-local", `{"upload_mode":"auto","parallel_parts":5,"session_ttl_hours":10}`)

	rec := h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"display_name":"snapshot.txt","total_size_bytes":"3"}`)
	if rec.Status != http.StatusCreated {
		t.Fatalf("create snapshot: %d %s", rec.Status, string(rec.Body))
	}
	created := decodeData[map[string]any](t, rec)
	oldID := created["upload_id"].(string)
	if created["direct_upload"] != true || created["parallel_parts"] != float64(5) || created["chunk_size_bytes"] != "5242880" {
		t.Fatalf("initial snapshot: %+v", created)
	}
	requireExpiryWithin(t, created["expires_at"], 10*time.Hour)

	setPolicyUploadOptions(t, h, "pol-local", `{"upload_mode":"proxy","parallel_parts":2,"session_ttl_hours":100}`)
	old := decodeData[map[string]any](t, h.do(http.MethodGet, "/api/v1/uploads/"+oldID, "usr-a", ""))
	if old["direct_upload"] != true || old["chunk_size_bytes"] != "5242880" || old["expires_at"] != created["expires_at"] {
		t.Fatalf("old session snapshot changed: %+v", old)
	}
	if old["parallel_parts"] != float64(2) {
		t.Fatalf("old GET parallel_parts = %v, want current 2", old["parallel_parts"])
	}
	if sign := h.do(http.MethodPost, "/api/v1/uploads/"+oldID+"/parts/1/sign", "usr-a", ""); sign.Status != http.StatusOK {
		t.Fatalf("old direct session lost sign after policy switch: %d %s", sign.Status, string(sign.Body))
	}

	rec = h.do(http.MethodPost, "/api/v1/uploads", "usr-a", `{"display_name":"snapshot-new.txt","total_size_bytes":"3"}`)
	if rec.Status != http.StatusCreated {
		t.Fatalf("create new: %d %s", rec.Status, string(rec.Body))
	}
	next := decodeData[map[string]any](t, rec)
	if next["direct_upload"] != false || next["parallel_parts"] != float64(2) || next["chunk_size_bytes"] != "5242880" {
		t.Fatalf("new policy snapshot: %+v", next)
	}
	requireExpiryWithin(t, next["expires_at"], 100*time.Hour)
	if sign := h.do(http.MethodPost, "/api/v1/uploads/"+next["upload_id"].(string)+"/parts/1/sign", "usr-a", ""); sign.Status != http.StatusBadRequest {
		t.Fatalf("new proxy session signed: %d %s", sign.Status, string(sign.Body))
	}
}

func TestUploadOptionsFollowAssignedPolicy(t *testing.T) {
	h := uploadHarness(t)
	setPolicyUploadOptions(t, h, "pol-local", `{"chunk_size_mib":3,"parallel_parts":6,"session_ttl_hours":6}`)
	setPolicyUploadOptions(t, h, "pol-s3", `{"chunk_size_mib":4,"parallel_parts":4,"session_ttl_hours":8}`)
	ctx := t.Context()
	if _, err := h.db.Exec(ctx, "UPDATE storage_policies SET enabled=1 WHERE id='pol-s3'"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, "INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','pol-s3')"); err != nil {
		t.Fatal(err)
	}
	folder := h.createFolder("usr-a", "root", "routed")
	if _, err := h.db.Exec(ctx, "INSERT INTO folder_policies(node_id,policy_id) VALUES(?, 'pol-s3')", folder.ID); err != nil {
		t.Fatal(err)
	}

	rec := h.do(http.MethodPost, "/api/v1/uploads", "usr-a",
		fmt.Sprintf(`{"parent_id":%q,"display_name":"routed.bin","total_size_bytes":"0"}`, folder.ID))
	if rec.Status != http.StatusCreated {
		t.Fatalf("routed create: %d %s", rec.Status, string(rec.Body))
	}
	routed := decodeData[map[string]any](t, rec)
	if routed["policy_id"] != "pol-s3" || routed["chunk_size_bytes"] != "4194304" || routed["parallel_parts"] != float64(4) {
		t.Fatalf("routed policy options: %+v", routed)
	}
	requireExpiryWithin(t, routed["expires_at"], 8*time.Hour)

	rec = h.do(http.MethodPost, "/api/v1/uploads", "usr-a",
		fmt.Sprintf(`{"parent_id":%q,"policy_id":"pol-local","display_name":"manual.bin","total_size_bytes":"0"}`, folder.ID))
	if rec.Status != http.StatusCreated {
		t.Fatalf("manual create: %d %s", rec.Status, string(rec.Body))
	}
	manual := decodeData[map[string]any](t, rec)
	if manual["policy_id"] != "pol-local" || manual["chunk_size_bytes"] != "3145728" || manual["parallel_parts"] != float64(6) {
		t.Fatalf("manual policy options: %+v", manual)
	}
	requireExpiryWithin(t, manual["expires_at"], 6*time.Hour)
}

func TestUploadOptionsFollowFallbackPolicy(t *testing.T) {
	h := uploadHarness(t)
	ctx := t.Context()
	var initiations atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			if !r.URL.Query().Has("uploads") {
				t.Error("unexpected POST")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			initiations.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()
	h.cfg.S3 = config.S3Config{Endpoint: srv.URL, Region: "east", Bucket: "test", AccessKeyID: "fixture", SecretAccessKey: "test-only", ForcePathStyle: true}
	h.service.storageReg = storage.NewRegistry(h.db, h.cfg)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := h.db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE storage_policies SET enabled=1,endpoint=?,region='east',bucket='test',options_json=? WHERE id='pol-s3'`,
		srv.URL, `{"chunk_size_mib":16,"parallel_parts":2,"session_ttl_hours":2,"upload_mode":"proxy"}`)
	setPolicyUploadOptions(t, h, "pol-local", `{"chunk_size_mib":2,"parallel_parts":6,"session_ttl_hours":6}`)
	exec(`INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','pol-s3')`)
	folder := h.createFolder("usr-a", "root", "incoming")
	exec(`INSERT INTO folder_policies(node_id,policy_id) VALUES(?,'pol-s3')`, folder.ID)

	rec := h.do(http.MethodPost, "/api/v1/uploads", "usr-a",
		fmt.Sprintf(`{"parent_id":%q,"display_name":"fallback.bin","total_size_bytes":"3"}`, folder.ID))
	if rec.Status != http.StatusCreated {
		t.Fatalf("fallback create: %d %s", rec.Status, string(rec.Body))
	}
	created := decodeData[map[string]any](t, rec)
	if initiations.Load() == 0 {
		t.Fatal("S3 policy was not attempted")
	}
	if created["policy_id"] != "pol-local" || created["direct_upload"] != false ||
		created["chunk_size_bytes"] != "2097152" || created["parallel_parts"] != float64(6) {
		t.Fatalf("fallback session did not use local policy options: %+v", created)
	}
	requireExpiryWithin(t, created["expires_at"], 6*time.Hour)
}

func TestStoragePolicyFiltersNamingDownloadAndThumbnailEnforcement(t *testing.T) {
	h := uploadHarness(t)
	createUpload := func(name string, size int64) (string, testResponse) {
		t.Helper()
		rec := h.do(http.MethodPost, "/api/v1/uploads", "usr-a",
			fmt.Sprintf(`{"display_name":%q,"total_size_bytes":"%d"}`, name, size))
		if rec.Status != http.StatusCreated {
			return "", rec
		}
		return decodeData[map[string]any](t, rec)["upload_id"].(string), rec
	}
	complete := func(name string, data []byte) string {
		t.Helper()
		id, rec := createUpload(name, int64(len(data)))
		if id == "" {
			t.Fatalf("create %s: %d %s", name, rec.Status, string(rec.Body))
		}
		if len(data) > 0 {
			if put := h.do(http.MethodPut, "/api/v1/uploads/"+id+"/parts/1", "usr-a", string(data)); put.Status != http.StatusOK {
				t.Fatalf("put %s: %d %s", name, put.Status, string(put.Body))
			}
		}
		done := h.do(http.MethodPost, "/api/v1/uploads/"+id+"/complete", "usr-a", "")
		if done.Status != http.StatusCreated {
			t.Fatalf("complete %s: %d %s", name, done.Status, string(done.Body))
		}
		return decodeData[domain.NodeDTO](t, done).ID
	}

	// Allow-list extension filter, minimum size, and naming rules.
	setPolicyUploadOptions(t, h, "pol-local",
		`{"ext_filter_mode":"allow","ext_filter_list":["JPG","png"],"min_file_size_bytes":4,"dir_name_rule":"uploads/{uid}/{year}","file_name_rule":"{randomkey8}.{ext}"}`)
	id, rec := createUpload("photo.jpg", 4)
	if id == "" {
		t.Fatalf("allowed upload rejected: %d %s", rec.Status, string(rec.Body))
	}
	var storageKey string
	if err := h.db.QueryRow(t.Context(), `SELECT storage_key FROM upload_sessions WHERE id=?`, id).Scan(&storageKey); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(storageKey, "uploads/usr-a/") || !strings.HasSuffix(storageKey, ".jpg") || strings.Contains(storageKey, "..") {
		t.Fatalf("rendered storage key = %q", storageKey)
	}
	if _, rec = createUpload("notes.txt", 4); rec.Status != http.StatusBadRequest || !strings.Contains(string(rec.Body), "display_name") {
		t.Fatalf("extension filter: %d %s", rec.Status, string(rec.Body))
	}
	if _, rec = createUpload("tiny.jpg", 3); rec.Status != http.StatusBadRequest || !strings.Contains(string(rec.Body), "total_size_bytes") {
		t.Fatalf("min size filter: %d %s", rec.Status, string(rec.Body))
	}

	// Deny-list mode allows anything outside the list.
	setPolicyUploadOptions(t, h, "pol-local", `{"ext_filter_mode":"deny","ext_filter_list":["exe"]}`)
	if _, rec = createUpload("app.exe", 4); rec.Status != http.StatusBadRequest || !strings.Contains(string(rec.Body), "display_name") {
		t.Fatalf("deny filter: %d %s", rec.Status, string(rec.Body))
	}
	if okID, okRec := createUpload("notes.txt", 4); okID == "" {
		t.Fatalf("deny filter rejected allowed type: %d %s", okRec.Status, string(okRec.Body))
	}

	// No naming rules keeps the legacy key layout.
	setPolicyUploadOptions(t, h, "pol-local", `{}`)
	plainID, plainRec := createUpload("plain.bin", 0)
	if plainID == "" {
		t.Fatalf("plain upload: %d %s", plainRec.Status, string(plainRec.Body))
	}
	if err := h.db.QueryRow(t.Context(), `SELECT storage_key FROM upload_sessions WHERE id=?`, plainID).Scan(&storageKey); err != nil {
		t.Fatal(err)
	}
	if storageKey != "u/usr-a/"+plainID {
		t.Fatalf("default storage key = %q", storageKey)
	}

	// force_download=false uses inline for safe files and attachment for active types.
	setPolicyUploadOptions(t, h, "pol-local", `{"force_download":false,"thumb_enabled":false}`)
	txtNode := complete("notes.txt", []byte("safe"))
	resp := h.do(http.MethodGet, "/api/v1/files/"+txtNode+"/download", "usr-a", "")
	if resp.Status != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") {
		t.Fatalf("safe download disposition: %d %q", resp.Status, resp.Header.Get("Content-Disposition"))
	}
	htmlNode := complete("page.html", []byte("html"))
	resp = h.do(http.MethodGet, "/api/v1/files/"+htmlNode+"/download", "usr-a", "")
	if resp.Status != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("active download disposition: %d %q", resp.Status, resp.Header.Get("Content-Disposition"))
	}

	// Policy thumbnail switch disables the thumbnail endpoint.
	imgNode := complete("pic.png", []byte("abcd"))
	thumb := h.do(http.MethodGet, "/api/v1/files/"+imgNode+"/thumbnail", "usr-a", "")
	if thumb.Status != http.StatusNotFound || !strings.Contains(string(thumb.Body), "缩略图") {
		t.Fatalf("disabled thumbnail: %d %s", thumb.Status, string(thumb.Body))
	}
}

func TestUploadParallelPartsPrecedenceAndConcurrent10Parts(t *testing.T) {
	h := uploadHarness(t)
	ctx := t.Context()

	setSiteParallel := func(val int) {
		t.Helper()
		err := h.db.WithTx(ctx, func(tx *db.Tx) error {
			return db.PutSetting(ctx, tx, "default_parallel_parts", val, "usr-admin", domain.NowUTC())
		})
		if err != nil {
			t.Fatalf("put default_parallel_parts=%d: %v", val, err)
		}
	}
	createAndGetParallel := func(name string) (float64, float64) {
		t.Helper()
		rec := h.do(http.MethodPost, "/api/v1/uploads", "usr-a", fmt.Sprintf(`{"display_name":%q,"total_size_bytes":"0"}`, name))
		if rec.Status != http.StatusCreated {
			t.Fatalf("create %s: %d %s", name, rec.Status, string(rec.Body))
		}
		created := decodeData[map[string]any](t, rec)
		id := created["upload_id"].(string)
		gotRec := h.do(http.MethodGet, "/api/v1/uploads/"+id, "usr-a", "")
		if gotRec.Status != http.StatusOK {
			t.Fatalf("get %s: %d %s", name, gotRec.Status, string(gotRec.Body))
		}
		got := decodeData[map[string]any](t, gotRec)
		return created["parallel_parts"].(float64), got["parallel_parts"].(float64)
	}

	// 1. Neither site setting nor policy option set -> default 10.
	if c, g := createAndGetParallel("default10.bin"); c != 10 || g != 10 {
		t.Fatalf("default parallel_parts create=%v get=%v, want 10/10", c, g)
	}

	// 2. Site setting updated to 16 -> inherited policy uses 16.
	setSiteParallel(16)
	if c, g := createAndGetParallel("site16.bin"); c != 16 || g != 16 {
		t.Fatalf("site default 16 create=%v get=%v, want 16/16", c, g)
	}

	// 3. Policy override takes precedence over site setting (24 > 16).
	setPolicyUploadOptions(t, h, "pol-local", `{"parallel_parts":24}`)
	if c, g := createAndGetParallel("policy24.bin"); c != 24 || g != 24 {
		t.Fatalf("policy override 24 create=%v get=%v, want 24/24", c, g)
	}

	// 4. Clearing policy override reverts to site default (16).
	setPolicyUploadOptions(t, h, "pol-local", `{"parallel_parts":null}`)
	if c, g := createAndGetParallel("revert16.bin"); c != 16 || g != 16 {
		t.Fatalf("reverted site 16 create=%v get=%v, want 16/16", c, g)
	}

	// 5. Concurrent 10-part upload against real file-backed WAL SQLite + LocalDriver + Registry cache.
	dir := t.TempDir()
	fileDB, err := db.Open(filepath.Join(dir, "concurrent10.db"))
	if err != nil {
		t.Fatalf("open file sqlite: %v", err)
	}
	t.Cleanup(func() { _ = fileDB.Close() })
	cfg := &config.Config{
		DataDir:              dir,
		BaseURL:              "http://localhost:5183",
		SessionSecret:        []byte("concurrent-10-session"),
		CursorSecret:         []byte("concurrent-10-cursor"),
		DefaultChunkBytes:    1024,
		MaxUploadBytes:       10 << 20,
		TrashRetentionDays:   30,
		DefaultParallelParts: 10,
	}
	if err := fileDB.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := fileDB.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	now := domain.NowUTC()
	if _, err := fileDB.Exec(ctx, `
		INSERT INTO users (id, email, name, password_hash, group_id, role, status, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, created_at, updated_at)
		VALUES ('usr-10', 'ten@example.com', 'Ten', 'hash', 'grp-user', 'user', 'active', 10485760, 0, 0, '{}', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	reg := storage.NewRegistry(fileDB, cfg)
	authSvc := auth.NewService(fileDB, cfg)
	svc := NewService(fileDB, cfg, authSvc, reg, nil)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)

	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	_, csrfToken, err := authSvc.CreateSessionForUser(ctx, loginRec, loginReq, "usr-10", false)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	cookies := loginRec.Result().Cookies()

	doReq := func(method, target string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader(body))
		req.Header.Set("X-CSRF-Token", csrfToken)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	const partCount = 10
	const partSize = 1024
	const totalSize = partCount * partSize

	createRec := doReq(http.MethodPost, "/api/v1/uploads", []byte(fmt.Sprintf(`{"display_name":"ten-parts.bin","total_size_bytes":"%d"}`, totalSize)))
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create 10-part upload: %d %s", createRec.Code, createRec.Body.String())
	}
	created := decodeData[map[string]any](t, testResponse{Status: createRec.Code, Body: createRec.Body.Bytes()})
	if created["parallel_parts"] != float64(10) {
		t.Fatalf("10-part upload parallel_parts = %v, want 10", created["parallel_parts"])
	}
	uploadID := created["upload_id"].(string)

	parts := make([][]byte, partCount)
	var expected bytes.Buffer
	for i := range partCount {
		parts[i] = bytes.Repeat([]byte{byte('A' + i)}, partSize)
		expected.Write(parts[i])
	}

	var wg sync.WaitGroup
	errs := make(chan error, partCount)
	for i := range partCount {
		partNo := i + 1
		payload := parts[i]
		wg.Go(func() {
			rec := doReq(http.MethodPut, fmt.Sprintf("/api/v1/uploads/%s/parts/%d", uploadID, partNo), payload)
			if rec.Code != http.StatusOK {
				errs <- fmt.Errorf("part %d: status %d %s", partNo, rec.Code, rec.Body.String())
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	completeRec := doReq(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", nil)
	if completeRec.Code != http.StatusCreated {
		t.Fatalf("complete 10-part upload: %d %s", completeRec.Code, completeRec.Body.String())
	}
	node := decodeData[domain.NodeDTO](t, testResponse{Status: completeRec.Code, Body: completeRec.Body.Bytes()})
	wantSum := sha256.Sum256(expected.Bytes())
	wantSHA := hex.EncodeToString(wantSum[:])
	if node.SizeBytes != fmt.Sprintf("%d", totalSize) || node.SHA256 != wantSHA {
		t.Fatalf("completed node size=%s sha=%s, want size=%d sha=%s", node.SizeBytes, node.SHA256, totalSize, wantSHA)
	}

	dlRec := doReq(http.MethodGet, "/api/v1/files/"+node.ID+"/download", nil)
	if dlRec.Code != http.StatusOK || !bytes.Equal(dlRec.Body.Bytes(), expected.Bytes()) {
		t.Fatalf("download mismatch: status=%d bytes=%d", dlRec.Code, dlRec.Body.Len())
	}
}
