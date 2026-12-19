package trash

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type listPageData struct {
	Items         []TrashItemDTO `json:"items"`
	Page          int            `json:"page"`
	Limit         int            `json:"limit"`
	Total         int            `json:"total"`
	TotalPages    int            `json:"total_pages"`
	AllTotal      int            `json:"all_total"`
	TotalBytes    string         `json:"total_bytes"`
	RetentionDays int            `json:"retention_days"`
}

func (h *trashHarness) listPage(t *testing.T, user, query string) listPageData {
	t.Helper()
	resp := h.do(http.MethodGet, "/api/v1/trash?"+query, user, "")
	if resp.Status != http.StatusOK {
		t.Fatalf("%s: status=%d body=%s", query, resp.Status, resp.Body)
	}
	page := decodeData[listPageData](t, resp)
	if page.Items == nil {
		t.Fatalf("%s: expected items array, got %s", query, resp.Body)
	}
	return page
}

func TestListTrashSearch(t *testing.T) {
	h := newTrashHarness(t, false)
	ctx := t.Context()
	h.insertFolder("dir", "usr-a", "root", "项目A%_!Beta", true, "root")
	h.insertFile("child", "usr-a", "dir", "inner.txt", "abc", true, "dir")
	h.insertFile("file", "usr-a", "root", "项目A12_!beta.txt", "de", true, "root")
	h.insertFile("other", "usr-a", "root", "CAFÉ A%X!BETA.txt", "f", true, "root")
	h.insertFile("active", "usr-a", "root", "项目A%_!Beta.txt", "active", false, "")
	h.insertFile("foreign", "usr-b", "root", "项目A%_!Beta", "foreign", true, "root")
	if _, err := h.db.Exec(ctx, `UPDATE nodes SET deleted_at='2026-01-01T00:00:00Z' WHERE deleted_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `UPDATE groups SET trash_retention_days=7 WHERE id='grp-user'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `INSERT INTO node_versions
		(id, node_id, version_no, size_bytes, author_id, created_at) VALUES
		('v1', 'child', 1, 12, 'usr-a', ?), ('v2', 'child', 2, 3, 'usr-a', ?)`, domain.NowUTC(), domain.NowUTC()); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		query                     string
		page, limit, total, pages int
		ids                       []string
	}{
		{"q=", 1, 10, 3, 1, []string{"other", "file", "dir"}},
		{"q=" + url.QueryEscape(" a%_!bE "), 1, 10, 1, 1, []string{"dir"}},
		{"q=" + url.QueryEscape("café"), 1, 10, 1, 1, []string{"other"}},
		{"q=" + url.QueryEscape("项目") + "&limit=1&page=99", 2, 1, 2, 2, []string{"dir"}},
		{"q=inner&page=2", 1, 10, 0, 0, nil},
	} {
		got := h.listPage(t, "usr-a", tc.query)
		var ids []string
		for _, item := range got.Items {
			ids = append(ids, item.ID)
			if item.RetentionDays != 7 || (item.ID == "dir" && (item.SubtreeCount != 2 || item.SubtreeBytes != "15")) {
				t.Fatalf("%s: %+v", tc.query, item)
			}
		}
		if !slices.Equal(ids, tc.ids) || got.Page != tc.page || got.Limit != tc.limit || got.Total != tc.total ||
			got.TotalPages != tc.pages || got.AllTotal != 3 || got.TotalBytes != "18" || got.RetentionDays != 7 {
			t.Fatalf("%s: %+v", tc.query, got)
		}
	}
}

func TestListTrashEmptyPageAndInvalidParams(t *testing.T) {
	h := newTrashHarness(t, false)
	got := h.listPage(t, "usr-a", "page=2")
	if got.Page != 1 || got.Limit != 10 || got.TotalPages != 0 || got.Total != 0 || got.AllTotal != 0 ||
		got.TotalBytes != "0" || got.RetentionDays != 30 || len(got.Items) != 0 {
		t.Fatalf("empty trash: %+v", got)
	}
	for _, query := range []string{"page=0", "limit=-1", "limit=", "page=abc"} {
		resp := h.do(http.MethodGet, "/api/v1/trash?"+query, "usr-a", "")
		if resp.Status != http.StatusBadRequest || decodeError(t, resp).Code != domain.CodeInvalidArgument {
			t.Fatalf("%s: status=%d body=%s", query, resp.Status, resp.Body)
		}
	}
}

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
			for _, mode := range []struct{ name, query string }{
				{"all", ""},
				{"limit=10", "?page=1&limit=10"},
				{"search", "?q=DIR-&limit=10"},
			} {
				b.Run(mode.name, func(b *testing.B) {
					path := "/api/v1/trash" + mode.query
					var r testResponse
					for b.Loop() {
						r = h.do(http.MethodGet, path, "usr-a", "")
						if r.Status != http.StatusOK {
							b.Fatalf("status=%d body=%s", r.Status, r.Body)
						}
					}
					b.ReportMetric(float64(len(r.Body)), "response-B/op")
					if mode.query != "" {
						var page struct{ Data listPageData }
						if err := json.Unmarshal(r.Body, &page); err != nil || len(page.Data.Items) != min(roots, 10) ||
							page.Data.Total != roots || page.Data.TotalBytes != fmt.Sprint(30*roots) {
							b.Fatalf("page=%+v err=%v", page.Data, err)
						}
					}
				})
			}
		})
	}
}
