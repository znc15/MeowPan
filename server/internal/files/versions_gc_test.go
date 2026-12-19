package files_test

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/jobs"
	"github.com/meowpan/server/internal/storage"
)

func TestVersionSweepRetainsLiveObjects(t *testing.T) {
	ctx := t.Context()
	cfg := &config.Config{DataDir: t.TempDir(), MaxUploadBytes: 1 << 30}
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err = d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = d.SeedDefaults(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	now := domain.NowUTC()
	if _, err = d.Exec(ctx, `INSERT INTO users(id,email,name,group_id,created_at,updated_at) VALUES('reader','reader@example.test','Reader','grp-user',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	reg := storage.NewRegistry(d, cfg)
	runner := jobs.NewRunner(d, reg, nil)
	svc := files.NewService(d, cfg, auth.NewService(d, cfg), reg, runner)
	in := files.StreamWrite{User: "reader", Parent: "root", Name: "revision.txt", Source: "edit", Size: 2}
	var keys []string
	for i := 1; i <= 12; i++ {
		id, err := svc.StoreStream(ctx, in, strings.NewReader(fmt.Sprintf("%02d", i)))
		if err != nil {
			t.Fatal(err)
		}
		var key string
		if err = d.QueryRow(ctx, `SELECT o.storage_key,n.policy_id FROM objects o JOIN nodes n ON n.object_id=o.id WHERE n.id=?`, id).Scan(&key, &in.Policy); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
		in.Existing = &domain.NodeDTO{ID: id, Version: i, Kind: "file", PolicyID: in.Policy}
	}
	count, err := runner.PurgeObjects(ctx, nil)
	if err != nil || count != 1 {
		t.Fatalf("purged=%d error=%v", count, err)
	}
	driver, _, ae := reg.DriverForPolicy(ctx, in.Policy)
	if ae != nil {
		t.Fatal(ae)
	}
	if rc, _, err := driver.OpenRange(ctx, keys[0], 0, 2); err == nil {
		rc.Close()
		t.Fatal("expired object still readable")
	}
	for _, i := range []int{1, 11} {
		rc, _, err := driver.OpenRange(ctx, keys[i], 0, 2)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil || string(b) != fmt.Sprintf("%02d", i+1) {
			t.Fatalf("retained version %d: %q, %v", i+1, b, err)
		}
	}
	var used int64
	if err = d.QueryRow(ctx, "SELECT quota_used_bytes FROM users WHERE id='reader'").Scan(&used); err != nil || used != 22 {
		t.Fatalf("used=%d error=%v", used, err)
	}
}
