package files

import (
	"testing"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/storage"
)

// Resolve a single part against a populated policy. No file data is transferred.
func BenchmarkPolicyLookups(b *testing.B) {
	h := newFilesHarness(b)
	ctx := b.Context()
	_, err := h.db.Exec(ctx, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000)
	INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at)
	SELECT 'o-'||i,'pol-local','key-'||i,1000,'now' FROM n;
	INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,policy_id,object_id,size_bytes,created_at,updated_at)
	SELECT 'f-'||id,'usr-a','usr-a',storage_key,storage_key,'file',policy_id,id,size_bytes,'now','now' FROM objects;`)
	if err != nil {
		b.Fatal(err)
	}
	reg := storage.NewRegistry(h.db, h.cfg)
	h.service.storageReg = reg
	b.Run("WithUsage", func(b *testing.B) {
		for b.Loop() {
			_, p, ae := reg.DriverForPolicy(ctx, "pol-local")
			if ae != nil || p.QuotaUsedBytes != "100000000" {
				b.Fatal(ae)
			}
		}
	})
	b.Run("PartDriver", func(b *testing.B) {
		for b.Loop() {
			d, ae := domain.DriverForIO(ctx, reg, "pol-local")
			if ae != nil || d.Kind() != "local" {
				b.Fatal(ae)
			}
		}
	})
	b.Run("Admission", func(b *testing.B) {
		for b.Loop() {
			rules, ae := h.service.writeRules(ctx, h.db, "usr-a", "pol-local", "", false)
			if ae != nil || len(rules) != 1 {
				b.Fatal(ae)
			}
		}
	})
}
