package db

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/meowpan/server/internal/config"
)

func TestOpenSQLiteFilePragmasAndPool(t *testing.T) {
	ctx := t.Context()

	mem, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	defer func() { _ = mem.Close() }()
	if got := mem.SQL.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("memory MaxOpenConnections = %d, want 1", got)
	}

	path := filepath.Join(t.TempDir(), "tuned.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("open file sqlite: %v", err)
	}
	defer func() { _ = d.Close() }()

	if got := d.SQL.Stats().MaxOpenConnections; got != 8 {
		t.Fatalf("file MaxOpenConnections = %d, want 8", got)
	}

	var journalMode string
	if err := d.QueryRow(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("pragma journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var busyTimeout, synchronous, foreignKeys, tempStore, cacheSize int
	if err := d.QueryRow(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil || busyTimeout != 15000 {
		t.Fatalf("busy_timeout = %d (err=%v), want 15000", busyTimeout, err)
	}
	if err := d.QueryRow(ctx, "PRAGMA synchronous").Scan(&synchronous); err != nil || synchronous != 1 {
		t.Fatalf("synchronous = %d (err=%v), want 1 (NORMAL)", synchronous, err)
	}
	if err := d.QueryRow(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil || foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d (err=%v), want 1", foreignKeys, err)
	}
	if err := d.QueryRow(ctx, "PRAGMA temp_store").Scan(&tempStore); err != nil || tempStore != 2 {
		t.Fatalf("temp_store = %d (err=%v), want 2 (MEMORY)", tempStore, err)
	}
	if err := d.QueryRow(ctx, "PRAGMA cache_size").Scan(&cacheSize); err != nil || cacheSize != -32768 {
		t.Fatalf("cache_size = %d (err=%v), want -32768", cacheSize, err)
	}
	var mmapSize int64
	if err := d.QueryRow(ctx, "PRAGMA mmap_size").Scan(&mmapSize); err != nil {
		t.Fatalf("pragma mmap_size: %v", err)
	}
	if mmapSize < 0 {
		t.Fatalf("mmap_size = %d, want >= 0", mmapSize)
	}

	// Two independent *DB handles (split api + worker) running concurrent
	// read-then-write WithTx transactions must never hit instant SQLITE_BUSY.
	if _, err := d.Exec(ctx, `CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO counter(id, n) VALUES(1, 0)`); err != nil {
		t.Fatal(err)
	}
	d2, err := Open(path)
	if err != nil {
		t.Fatalf("open second sqlite handle: %v", err)
	}
	defer func() { _ = d2.Close() }()

	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for _, handle := range []*DB{d, d2} {
		h := handle
		wg.Go(func() {
			for range 20 {
				if err := h.WithTx(ctx, func(tx *Tx) error {
					var n int
					if err := tx.QueryRow(ctx, `SELECT n FROM counter WHERE id=1`).Scan(&n); err != nil {
						return err
					}
					_, err := tx.Exec(ctx, `UPDATE counter SET n=? WHERE id=1`, n+1)
					return err
				}); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent dual-handle WithTx failed: %v", err)
	}
	var total int
	if err := d.QueryRow(ctx, `SELECT n FROM counter WHERE id=1`).Scan(&total); err != nil || total != 40 {
		t.Fatalf("counter = %d (err=%v), want 40", total, err)
	}
}

func TestSettingsDefaultParallelPartsFallback(t *testing.T) {
	ctx := t.Context()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	// Nil cfg -> 10.
	st, err := Settings(ctx, d, nil)
	if err != nil || st.DefaultParallelParts != 10 {
		t.Fatalf("nil cfg settings = %d (err=%v), want 10", st.DefaultParallelParts, err)
	}

	// Valid cfg override -> 20.
	st, err = Settings(ctx, d, &config.Config{DefaultParallelParts: 20})
	if err != nil || st.DefaultParallelParts != 20 {
		t.Fatalf("cfg 20 settings = %d (err=%v), want 20", st.DefaultParallelParts, err)
	}

	// Invalid cfg value ignored -> 10.
	st, err = Settings(ctx, d, &config.Config{DefaultParallelParts: 99})
	if err != nil || st.DefaultParallelParts != 10 {
		t.Fatalf("cfg 99 settings = %d (err=%v), want 10", st.DefaultParallelParts, err)
	}

	// Stored out-of-range row falls back to 10.
	if _, err := d.Exec(ctx, `INSERT INTO system_settings(key,value_json,updated_at,updated_by) VALUES('default_parallel_parts','0','2026-01-01T00:00:00Z','test')`); err != nil {
		t.Fatal(err)
	}
	st, err = Settings(ctx, d, &config.Config{DefaultParallelParts: 16})
	if err != nil || st.DefaultParallelParts != 10 {
		t.Fatalf("stored 0 settings = %d (err=%v), want fallback 10", st.DefaultParallelParts, err)
	}
}
