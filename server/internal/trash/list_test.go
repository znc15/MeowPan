package trash

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// Each root has a file with one retained version and one current version.
func BenchmarkListTrash(b *testing.B) {
	for _, roots := range []int{1, 100, 1000} {
		b.Run(fmt.Sprintf("roots=%d", roots), func(b *testing.B) {
			h := newTrashHarness(b, false)
			ctx, now := b.Context(), domain.NowUTC()
			err := h.db.WithTx(ctx, func(tx *db.Tx) error {
				for i := range roots {
					dir, file := fmt.Sprintf("dir-%d", i), fmt.Sprintf("file-%d", i)
					if _, err := tx.Exec(ctx, `INSERT INTO nodes
						(id, space_id, owner_id, parent_id, display_name, normalized_name, kind, policy_id,
						 size_bytes, deleted_root_id, deleted_at, created_at, updated_at) VALUES
						(?, 'usr-a', 'usr-a', 'root', ?, ?, 'folder', 'pol-local', 0, ?, ?, ?, ?),
						(?, 'usr-a', 'usr-a', ?, 'doc', 'doc', 'file', 'pol-local', 20, ?, ?, ?, ?)`,
						dir, dir, dir, dir, now, now, now, file, dir, dir, now, now, now); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, `INSERT INTO node_versions
						(id, node_id, version_no, size_bytes, author_id, created_at) VALUES
						(?, ?, 1, 10, 'usr-a', ?), (?, ?, 2, 20, 'usr-a', ?)`,
						file+"-1", file, now, file+"-2", file, now); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				b.Fatal(err)
			}

			resp := h.do(http.MethodGet, "/api/v1/trash", "usr-a", "")
			var result struct{ Data []TrashItemDTO }
			if err := json.Unmarshal(resp.Body, &result); err != nil || len(result.Data) != roots {
				b.Fatalf("status=%d roots=%d err=%v", resp.Status, len(result.Data), err)
			}
			for _, item := range result.Data {
				if item.SubtreeCount != 2 || item.SubtreeBytes != "30" {
					b.Fatalf("unexpected subtree: %+v", item)
				}
			}
			for b.Loop() {
				if r := h.do(http.MethodGet, "/api/v1/trash", "usr-a", ""); r.Status != http.StatusOK {
					b.Fatalf("status=%d body=%s", r.Status, r.Body)
				}
			}
		})
	}
}
