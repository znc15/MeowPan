package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/jobs"
	"github.com/meowpan/server/internal/storage"
	"github.com/meowpan/server/internal/trash"
)

func TestVersionedTrashRestoreAndPurge(t *testing.T) {
	for _, mode := range []string{"user", "admin", "expired"} {
		t.Run(mode, func(t *testing.T) {
			e := newAdminEnv(t)
			ctx := t.Context()
			e.insertUser("owner", "owner@example.org", "Owner", "grp-user", "user", "active", 100, 0)
			a := auth.NewService(e.db, e.cfg)
			reg := storage.NewRegistry(e.db, e.cfg)
			runner := jobs.NewRunner(e.db, reg, nil)
			e.svc.UseRunner(runner)
			mux := http.NewServeMux()
			files.NewService(e.db, e.cfg, a, reg, runner).RegisterRoutes(mux)
			trash.NewService(e.db, e.cfg, a, reg, runner).RegisterRoutes(mux)
			session := httptest.NewRecorder()
			_, csrf, err := a.CreateSessionForUser(ctx, session, httptest.NewRequest("GET", "/", nil), "owner", false)
			if err != nil {
				t.Fatal(err)
			}
			owner := func(method, endpoint, body, match string, code int) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(method, "/api/v1/"+endpoint, strings.NewReader(body))
				for _, cookie := range session.Result().Cookies() {
					req.AddCookie(cookie)
				}
				req.Header.Set("X-CSRF-Token", csrf)
				req.Header.Set("Content-Type", "application/json")
				if match != "" {
					req.Header.Set("If-Match", match)
				}
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				if rec.Code != code {
					t.Fatalf("%s %s: got %d want %d: %s", method, endpoint, rec.Code, code, rec.Body.String())
				}
				return rec
			}
			var parent, folder, n domain.NodeDTO
			decodeData(t, owner("POST", "folders", `{"name":"parent"}`, "", 201), &parent)
			decodeData(t, owner("POST", "folders", fmt.Sprintf(`{"parent_id":%q,"name":"review"}`, parent.ID), "", 201), &folder)
			decodeData(t, owner("POST", "files/markdown", fmt.Sprintf(`{"parent_id":%q,"name":"draft","content":"abc"}`, folder.ID), "", 201), &n)
			base := "files/" + n.ID
			var v1, objA string
			if err := e.db.QueryRow(ctx, "SELECT id,object_id FROM node_versions WHERE node_id=?", n.ID).Scan(&v1, &objA); err != nil {
				t.Fatal(err)
			}
			owner("PUT", base+"/content", `{"content":"12345"}`, "1", 200)
			owner("POST", base+"/versions/"+v1+"/restore", "", "2", 200)
			owner("PUT", base+"/content", `{"content":"ok"}`, "3", 200)
			var objB, objC string
			if err := e.db.QueryRow(ctx, "SELECT object_id FROM node_versions WHERE node_id=? AND version_no=2", n.ID).Scan(&objB); err != nil {
				t.Fatal(err)
			}
			if err := e.db.QueryRow(ctx, "SELECT object_id FROM nodes WHERE id=?", n.ID).Scan(&objC); err != nil {
				t.Fatal(err)
			}
			// A has two history rows on the draft and one live reference elsewhere.
			now := domain.NowUTC()
			e.exec(`INSERT INTO nodes (id,owner_id,space_id,parent_id,display_name,normalized_name,kind,policy_id,object_id,size_bytes,created_at,updated_at)
 VALUES('other','owner','owner','root','other','other','file','pol-local',?,3,?,?)`, objA, now, now)
			e.exec("UPDATE users SET quota_used_bytes=quota_used_bytes+3 WHERE id='owner'")
			e.exec("UPDATE objects SET ref_count=ref_count+1 WHERE id=?", objA)
			e.checkInt(16, "SELECT quota_used_bytes FROM users WHERE id='owner'")
			endpoint := "trash/" + folder.ID
			owner("DELETE", "files/"+folder.ID, "", "", 204)
			var items []trash.TrashItemDTO
			decodeData(t, owner("GET", "trash", "", "", 200), &items)
			if len(items) != 1 || items[0].SubtreeBytes != "13" || items[0].SubtreeCount != 2 {
				t.Fatalf("owner totals %+v", items)
			}
			var listed struct {
				Items       []trashItem `json:"items"`
				Reclaimable string      `json:"reclaimable_bytes"`
			}
			e.call("GET", "trash?owner_id=owner", "", 200, &listed)
			var summary overview
			e.call("GET", "overview", "", 200, &summary)
			if summary.Reclaimable != 13 {
				t.Fatalf("overview excludes retained versions: %d", summary.Reclaimable)
			}
			if listed.Reclaimable != "13" || len(listed.Items) != 1 || listed.Items[0].SubtreeBytes != 13 {
				t.Fatalf("admin totals %+v", listed)
			}
			restore := func(status int) {
				t.Helper()
				if mode == "user" {
					owner("POST", endpoint+"/restore", fmt.Sprintf(`{"target_parent_id":%q}`, parent.ID), "", status)
				} else {
					e.call("POST", endpoint+"/restore", "", status, nil)
				}
			}
			e.exec(`INSERT INTO webdav_accounts(id,user_id,name,username,password_hash,root_path,read_only,created_at) VALUES('dav','owner','desk','desk','','/',0,?)`, now)
			e.exec(`INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at) VALUES('owner',?,'dav','lock','0',?)`, parent.ID, time.Now().Add(time.Minute).Unix())
			restore(423)
			e.checkInt(2, "SELECT COUNT(*) FROM nodes WHERE deleted_at IS NOT NULL")
			e.exec("UPDATE dav_locks SET expires_at=0")
			restore(200)
			e.checkInt(16, "SELECT quota_used_bytes FROM users WHERE id='owner'")
			if body := owner("GET", base+"/versions/"+v1+"/download", "", "", 200).Body.String(); body != "abc" {
				t.Fatal(body)
			}
			if body := owner("GET", base+"/download", "", "", 200).Body.String(); body != "ok" {
				t.Fatal(body)
			}
			owner("DELETE", "files/"+folder.ID, "", "", 204)
			future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
			e.exec("UPDATE objects SET purge_after=? WHERE id=?", future, objB)
			switch mode {
			case "user":
				owner("DELETE", endpoint, "", "", 204)
			case "admin":
				e.call("DELETE", endpoint, "", 204, nil)
			case "expired":
				e.exec("UPDATE nodes SET purge_at='2000-01-01T00:00:00Z' WHERE deleted_at IS NOT NULL")
				var result map[string]any
				e.call("POST", "trash/purge-expired", "", 200, &result)
				if result["released_bytes"] != "13" || result["purged_objects"] != float64(1) {
					t.Fatal(result)
				}
			}
			e.checkInt(3, "SELECT quota_used_bytes FROM users WHERE id='owner'")
			e.checkInt(0, "SELECT COUNT(*) FROM node_versions WHERE node_id=?", n.ID)
			e.checkInt(1, "SELECT COUNT(*) FROM objects WHERE id=? AND ref_count=1 AND purge_after IS NULL", objA)
			e.checkInt(1, "SELECT COUNT(*) FROM objects WHERE id=? AND ref_count=0 AND purge_after=?", objB, future)
			var payload string
			if err := e.db.QueryRow(ctx, "SELECT payload_json FROM jobs WHERE kind='purge_objects'").Scan(&payload); err != nil {
				t.Fatal(err)
			}
			var job map[string]any
			if err = json.Unmarshal([]byte(payload), &job); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(job["object_ids"]) != "["+objC+"]" {
				t.Fatalf("queued %v", job["object_ids"])
			}
			if _, err = runner.PurgeObjects(ctx, job); err != nil {
				t.Fatal(err)
			}
			e.checkInt(0, "SELECT COUNT(*) FROM objects WHERE id=?", objC)
			if b := owner("GET", "files/other/download", "", "", 200).Body.String(); b != "abc" {
				t.Fatal(b)
			}
			e.exec("UPDATE objects SET purge_after='2000-01-01T00:00:00Z' WHERE id=?", objB)
			if removed, err := runner.PurgeObjects(ctx, nil); err != nil || removed != 1 {
				t.Fatalf("sweep %d %v", removed, err)
			}
			e.checkInt(1, "SELECT COUNT(*) FROM objects")
		})
	}
}
