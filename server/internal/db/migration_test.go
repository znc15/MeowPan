package db

import (
	"testing"

	"github.com/meowpan/server/migrations"
)

func TestUpgradeLegacyDatabase(t *testing.T) {
	ctx := t.Context()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	raw, err := migrations.FS.ReadFile("sqlite/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.SQL.ExecContext(ctx, string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(ctx, `INSERT INTO groups(id,name,default_policy_id,created_at) VALUES('old','old group','pol-local','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(ctx, `INSERT INTO users(id,email,name,group_id,created_at,updated_at,preferences_json) VALUES('old','legacy@example.test','A','old','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','{"theme":"dark"}')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = d.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = d.QueryRow(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("migration history %d, %v", count, err)
	}
	var prefs string
	if err = d.QueryRow(ctx, `SELECT u.preferences_json FROM users u JOIN groups g ON g.id=u.group_id WHERE g.drive_enabled=1 AND g.webdav_enabled=1 AND g.speed_limit_kbps=0 AND g.allow_remote_download=1`).Scan(&prefs); err != nil || prefs != `{"theme":"dark"}` {
		t.Fatalf("legacy data: %v", err)
	}
}
