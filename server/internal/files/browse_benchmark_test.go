package files

import (
	"encoding/json"
	"net/http"
	"testing"
)

// Run the complete /browse handler against a migrated, in-memory SQLite database.
// The default workspace requests 50 rows, folders first, with directory tags.
func BenchmarkBrowseLargeDirectory(b *testing.B) {
	h := newFilesHarness(b)
	// Permute names independently of insertion order. Repeated timestamps and
	// sizes exercise the ID tie-breaker, including on the partial last page.
	_, err := h.db.Exec(b.Context(), `WITH RECURSIVE nums(i) AS (
		SELECT 1 UNION ALL SELECT i + 1 FROM nums WHERE i < 20012
	), items AS (
		SELECT i, CASE WHEN i > 20000 THEN printf('Folder-%02d', i - 20000)
			ELSE printf('Project-%05d.md', (i * 7919) % 20000) END AS name
		FROM nums
	)
	INSERT INTO nodes(id, space_id, owner_id, parent_id, display_name, normalized_name,
		kind, file_type, size_bytes, policy_id, tags_json, custom_meta_json, created_at, updated_at)
	SELECT printf('nod-00000000-0000-4000-8000-%012d', i), 'space-a', 'usr-a', 'root', name, name,
		CASE WHEN i > 20000 THEN 'folder' ELSE 'file' END,
		CASE WHEN i > 20000 THEN 'folder' ELSE 'doc' END,
		CASE WHEN i > 20000 THEN 0 ELSE (i % 500) * 1024 END, 'pol-local',
		CASE WHEN i % 10 = 0 THEN '["work","draft"]' ELSE '[]' END,
		CASE WHEN i % 20 = 0 THEN '{"author":"Editor"}' ELSE '{}' END,
		'2026-01-01T00:00:00Z', strftime('%Y-%m-%dT%H:%M:%SZ', 1767225600 + (i * 37) % 1000, 'unixepoch')
	FROM items`)
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name, query   string
		total, offset int
	}{
		{"First", "with_tags=true", 20012, 0},
		{"FirstNoTags", "page=1", 20012, 0},
		{"Middle", "with_tags=true&page=201", 20012, 10000},
		{"Last", "with_tags=true&page=401", 20012, 20000},
		{"NameLast", "with_tags=true&sort_by=name&sort_dir=asc&page=401", 20012, 20000},
		{"Search", "scope=all&q=project-012", 100, 0},
		{"SearchAll", "scope=all&q=project", 20000, 0},
		{"Tag", "with_tags=true&tag=work", 2001, 0},
		{"Locate", "with_tags=true&sort_by=name&sort_dir=asc&locate_id=nod-00000000-0000-4000-8000-000000000100", 20012, 11900},
	} {
		b.Run(tc.name, func(b *testing.B) {
			path := "/api/v1/browse?" + tc.query
			var result browseResult
			resp := h.do(http.MethodGet, path, "usr-a", "")
			if err := json.Unmarshal(resp.Body, &result); err != nil || result.Page.Total == nil ||
				*result.Page.Total != int64(tc.total) || result.Page.Offset != tc.offset ||
				len(result.Data) != min(50, tc.total-tc.offset) {
				b.Fatalf("unexpected page for %s: status=%d page=%+v items=%d err=%v", path, resp.Status, result.Page, len(result.Data), err)
			}
			for b.Loop() {
				if r := h.do(http.MethodGet, path, "usr-a", ""); r.Status != http.StatusOK {
					b.Fatalf("status=%d body=%s", r.Status, r.Body)
				}
			}
		})
	}
}
