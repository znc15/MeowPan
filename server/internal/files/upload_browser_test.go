package files

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/storage"
)

type browserUploadRegistry struct {
	*fakeRegistry
	bucket *storage.S3Driver
}

func (reg browserUploadRegistry) DriverForPolicy(ctx context.Context, id string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	driver, info, ae := reg.fakeRegistry.DriverForPolicy(ctx, id)
	if id == "bucket" {
		driver = reg.bucket
	}
	return driver, info, ae
}

// With the app dev server running: MEOWPAN_UPLOAD_BROWSER_TEST=1 go test ./internal/files -run TestUploadBrowser
func TestUploadBrowser(t *testing.T) {
	if os.Getenv("MEOWPAN_UPLOAD_BROWSER_TEST") == "" {
		t.Skip("requires Vite on localhost:5183 and Chrome")
	}
	h := uploadHarness(t)
	folder := h.createFolder("usr-a", "root", "已有目录")
	h.reg.driver = storage.NewLocalDriver(t.TempDir())
	h.service.storageReg = browserUploadRegistry{h.reg, uploadBucket(t, false)}
	if _, err := h.db.Exec(t.Context(), `
		INSERT INTO storage_policies(id,name,label,driver,quota_total_bytes,max_file_size_bytes,created_at,updated_at)
		VALUES ('bucket','bucket','对象存储','r2',32,32,'','');
		INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','bucket');
	`); err != nil {
		t.Fatal(err)
	}
	vite, _ := url.Parse("http://localhost:5183")
	mux := http.NewServeMux()
	mux.Handle("/", httputil.NewSingleHostReverseProxy(vite))
	var interrupted atomic.Int32
	mux.HandleFunc("GET /test/reserved", func(w http.ResponseWriter, r *http.Request) {
		var reserved int64
		if err := h.db.QueryRow(r.Context(), "SELECT quota_reserved_bytes FROM users WHERE id='usr-a'").Scan(&reserved); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, reserved)
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && r.Header.Get("X-Hold-Part") != "" {
			// Leave this part uncommitted. The browser must close the request on pause.
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				interrupted.Add(1)
			case <-time.After(20 * time.Second):
				t.Error("upload was not interrupted")
			}
			return
		}
		if r.Header.Get("X-Test-User") != "usr-b" {
			r.Header.Set("X-Test-User", "usr-a")
		}
		r.Header.Set("X-Test-CSRF", "ok")
		h.handler.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../../app/tools/upload.test.mjs", ts.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
	if got := interrupted.Load(); got != 5 {
		t.Fatalf("interrupted PUTs = %d, want 5", got)
	}
	checkUploadQuota(t, h, 12*3072+9, 0)
	var count int
	if err := h.db.QueryRow(ctx, `SELECT COUNT(*) FROM notify_events WHERE user_id='usr-a'
		AND detail IN ('reload.txt','sibling.txt') AND upload_batch_id=(
			SELECT upload_batch_id FROM notify_events WHERE user_id='usr-a' AND detail='reload.txt'
		)`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("batch after resuming: %d uploads, err=%v", count, err)
	}
	var parent string
	if err := h.db.QueryRow(ctx, "SELECT parent_id FROM nodes WHERE display_name = 'child.txt'").Scan(&parent); err != nil || parent != folder.ID {
		t.Fatalf("existing directory not reused: %q, err=%v", parent, err)
	}
	var sessions int
	if err := h.db.QueryRow(ctx, "SELECT COUNT(*) FROM upload_sessions").Scan(&sessions); err != nil || sessions != 21 {
		t.Fatalf("expected one session per file, got %d, err=%v", sessions, err)
	}
}
