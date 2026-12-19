package jobs

import (
	"slices"
	"testing"
	"time"

	"github.com/meowpan/server/internal/domain"
)

func TestPurgeHonorsMigrationGrace(t *testing.T) {
	for _, targeted := range []bool{false, true} {
		name := "sweep"
		if targeted {
			name = "explicit"
		}
		t.Run(name, func(t *testing.T) {
			e := newJobsEnv(t)
			future := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339Nano)
			past := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
			ids := []string{"staging", "previous", "expired", "ordinary"}
			for i, deadline := range []any{future, future, past, nil} {
				if _, err := e.db.Exec(e.ctx, `INSERT INTO objects(id,policy_id,storage_key,size_bytes,sha256,ref_count,purge_after,created_at) VALUES(?,'pol-local',?,10,'',0,?,?)`, ids[i], ids[i], deadline, domain.NowUTC()); err != nil {
					t.Fatal(err)
				}
			}
			payload := map[string]any{}
			if targeted {
				payload["object_ids"] = ids
			}
			count, err := e.runner.PurgeObjects(e.ctx, payload)
			if err != nil || count != 2 {
				t.Fatalf("removed %d: %v", count, err)
			}
			keys := slices.Clone(e.driver.deletedKeys)
			slices.Sort(keys)
			if !slices.Equal(keys, []string{"expired", "ordinary"}) {
				t.Fatalf("unexpected physical deletions: %v", keys)
			}
			if _, err = e.db.Exec(e.ctx, `UPDATE objects SET purge_after=? WHERE id='previous'`, past); err != nil {
				t.Fatal(err)
			}
			if _, err = e.db.Exec(e.ctx, `UPDATE objects SET ref_count=1,purge_after=NULL WHERE id='staging'`); err != nil {
				t.Fatal(err)
			}
			count, err = e.runner.PurgeObjects(e.ctx, payload)
			if err != nil || count != 1 || len(e.driver.deletedKeys) != 3 || e.driver.deletedKeys[2] != "previous" {
				t.Fatalf("after migration: removed %d keys %v: %v", count, e.driver.deletedKeys, err)
			}
			var retained string
			if err = e.db.QueryRow(e.ctx, "SELECT id FROM objects").Scan(&retained); err != nil || retained != "staging" {
				t.Fatalf("missing new active object: %v", err)
			}
		})
	}
}
