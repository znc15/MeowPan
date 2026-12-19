package files

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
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
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Test-User", "usr-a")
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
	checkUploadQuota(t, h, 3*3072+9, 0)
	var parent string
	if err := h.db.QueryRow(ctx, "SELECT parent_id FROM nodes WHERE display_name = 'child.txt'").Scan(&parent); err != nil || parent != folder.ID {
		t.Fatalf("existing directory not reused: %q, err=%v", parent, err)
	}
	var sessions int
	if err := h.db.QueryRow(ctx, "SELECT COUNT(*) FROM upload_sessions").Scan(&sessions); err != nil || sessions != 9 {
		t.Fatalf("expected one session per file, got %d, err=%v", sessions, err)
	}
}
