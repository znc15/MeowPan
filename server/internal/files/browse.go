package files

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) registerBrowseRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/browse", s.authSvc.RequireAuth(http.HandlerFunc(s.handleListFiles)))
}

type BrowseFolder struct {
	ParentID string `json:"parent_id"`
	Name     string `json:"name"`
}

type browsePage struct {
	domain.PageMeta
	Offset      int                     `json:"offset"`
	Cursor      *string                 `json:"cursor"`
	Previous    *string                 `json:"prev_cursor"`
	Parents     map[string]BrowseFolder `json:"parents"`
	ChildCounts map[string]int64        `json:"child_counts"`
	CategoryIDs map[string][]string     `json:"category_ids"`
	Tags        []string                `json:"tags"`
}

func browseError(message string) *domain.APIError {
	return statusErr(http.StatusInternalServerError, domain.CodeInternalError, message, true)
}

func listSortColumn(sortBy string) string {
	switch sortBy {
	case "name":
		return "n.display_name"
	case "size":
		return "n.size_bytes"
	default:
		return "n.updated_at"
	}
}

// A reverse read must invert the folder group and the ID tie-breaker too.
func listOrder(sortBy, sortDir string, reverse bool) string {
	dir := " DESC"
	if (sortDir == "asc") != reverse {
		dir = " ASC"
	}
	field := listSortColumn(sortBy)
	if sortBy == "name" {
		field = "LOWER(" + field + ")"
	}
	order := field + dir + ", n.id" + dir
	if sortBy == "recent" {
		return order
	}
	folders := " ASC"
	if reverse {
		folders = " DESC"
	}
	return "CASE WHEN n.kind = 'folder' THEN 0 ELSE 1 END" + folders + ", " + order
}

// Both dialects expose decoded JSON values so names like "a_b" and tags
// containing quotes or ampersands retain their literal meaning.
func (s *Service) browseValues() (tags, meta string) {
	if s.database.Dialect == db.DialectPostgres {
		return "json_array_elements_text(n.tags_json::json) AS t(value)", "json_each_text(n.custom_meta_json::json) AS m"
	}
	return "json_each(n.tags_json) AS t", "json_each(n.custom_meta_json) AS m"
}

var validExtension = regexp.MustCompile(`^[\pL\pN_+-]+(\.[\pL\pN_+-]+)*$`)

func searchBounds(q url.Values) (ext, from, before string, ae *domain.APIError) {
	if q.Has("extension") {
		_, ext = normalizeName(strings.TrimPrefix(strings.TrimSpace(q.Get("extension")), "."))
		if len([]rune(ext)) > 32 || !validExtension.MatchString(ext) {
			return "", "", "", errInvalid("扩展名无效")
		}
		ext = strings.ToLower(ext)
	}
	for _, key := range []string{"updated_from", "updated_before"} {
		if !q.Has(key) {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, q.Get(key))
		if err != nil {
			return "", "", "", errInvalid("修改时间无效")
		}
		// Nodes use UTC RFC3339Nano. Dropping Z places an exact second
		// before its fractional timestamps in both databases.
		bound := strings.TrimSuffix(t.UTC().Format(time.RFC3339Nano), "Z")
		if key == "updated_from" {
			from = bound
		} else {
			before = bound
		}
	}
	if from != "" && before != "" && from >= before {
		return "", "", "", errInvalid("修改时间区间无效")
	}
	return ext, from, before, nil
}

// SQLite LIKE already ignores ASCII case. Use the registered Unicode fold
// only for terms with non-ASCII case pairs, avoiding a Go call for every row.
func (s *Service) browseLower(term string) string {
	if s.database.Dialect != db.DialectSQLite {
		return "LOWER"
	}
	for _, r := range term {
		if r > unicode.MaxASCII && unicode.ToUpper(r) != unicode.ToLower(r) {
			return "meowpan_lower"
		}
	}
	return ""
}

func (s *Service) browseFilters(q url.Values, search, tag, typ, media string) ([]string, []any, *domain.APIError) {
	var where []string
	var args []any
	switch q.Get("preview_only") {
	case "", "false":
	case "true":
		// Match FilePreview's navigable formats before counting and paging.
		where = append(where, `n.kind='file' AND (n.file_type IN ('image','video','pdf','code') OR
		 (n.file_type='doc' AND (n.mime_type LIKE 'text/%' OR n.mime_type='application/json'
		  OR LOWER(n.display_name) LIKE '%.txt' OR LOWER(n.display_name) LIKE '%.csv' OR LOWER(n.display_name) LIKE '%.log' OR LOWER(n.display_name) LIKE '%.ini' OR LOWER(n.display_name) LIKE '%.rst'
		  OR LOWER(n.display_name) LIKE '%.json' OR LOWER(n.display_name) LIKE '%.conf'
		  OR LOWER(n.display_name) LIKE '%.md' OR LOWER(n.display_name) LIKE '%.markdown')))`)
	default:
		return nil, nil, errInvalid("preview_only 参数无效")
	}
	ext, from, before, ae := searchBounds(q)
	if ae != nil {
		return nil, nil, ae
	}
	if ext != "" {
		lower := s.browseLower(ext)
		where = append(where, "n.kind = 'file' AND "+lower+"(n.normalized_name) LIKE ? ESCAPE '!'")
		args = append(args, "%."+strings.ReplaceAll(ext, "_", "!_"))
	}
	if from != "" {
		where = append(where, "RTRIM(n.updated_at, 'Z') >= ?")
		args = append(args, from)
	}
	if before != "" {
		where = append(where, "RTRIM(n.updated_at, 'Z') < ?")
		args = append(args, before)
	}
	tags, meta := s.browseValues()
	if search != "" {
		_, name := normalizeName(search)
		pattern := db.ContainsPattern(name)
		lower := s.browseLower(name)
		where = append(where, `(`+lower+`(n.normalized_name) LIKE ? ESCAPE '!'
			OR n.policy_id IN (SELECT id FROM storage_policies WHERE `+lower+`(label) LIKE ? ESCAPE '!' OR `+lower+`(name) LIKE ? ESCAPE '!')
			OR (n.tags_json <> '[]' AND EXISTS (SELECT 1 FROM `+tags+` WHERE `+lower+`(t.value) LIKE ? ESCAPE '!'))
			OR (n.custom_meta_json <> '{}' AND EXISTS (SELECT 1 FROM `+meta+` WHERE `+lower+`(m.value) LIKE ? ESCAPE '!')))`)
		args = append(args, pattern, pattern, pattern, pattern, pattern)
	}
	if name := q.Get("name"); name != "" {
		_, normalized := normalizeName(name)
		where = append(where, "n.normalized_name = ?")
		args = append(args, normalized)
	}
	if tag != "" {
		where = append(where, "n.tags_json <> '[]' AND EXISTS (SELECT 1 FROM "+tags+" WHERE t.value = ?)")
		args = append(args, tag)
	}
	if q.Get("category") != "" || (typ != "" && typ != "folder") || q.Get("doc_type") != "" {
		where = append(where, "n.kind = 'file'")
	}
	switch q.Get("category") {
	case "":
	case "docs":
		where = append(where, "n.file_type IN ('pdf', 'doc', 'code')")
	case "images":
		where = append(where, "n.file_type = 'image'")
	case "media":
		where = append(where, "n.file_type = 'video'")
	default:
		return nil, nil, errInvalid("category 参数无效")
	}
	switch typ {
	case "":
	case "folder":
		where = append(where, "n.kind = 'folder'")
	case "office":
		where = append(where, "n.file_type IN ('doc', 'pdf')")
	case "doc", "pdf", "image", "video", "code", "archive":
		where = append(where, "n.file_type = ?")
		args = append(args, typ)
	default:
		return nil, nil, errInvalid("type 参数无效")
	}
	if doc := q.Get("doc_type"); doc != "" {
		if doc != "pdf" && doc != "doc" && doc != "code" {
			return nil, nil, errInvalid("doc_type 参数无效")
		}
		where = append(where, "n.file_type = ?")
		args = append(args, doc)
	}
	if media != "" {
		if media != "video" && media != "audio" {
			return nil, nil, errInvalid("media_kind 参数无效")
		}
		where = append(where, `n.file_type = 'video' AND CASE WHEN n.media_kind = 'audio'
			OR LOWER(n.mime_type) LIKE 'audio/%' THEN 'audio' ELSE 'video' END = ?`)
		args = append(args, media)
	}
	return where, args, nil
}

func (s *Service) writeBrowsePage(w http.ResponseWriter, r *http.Request, uid, parent, scope, binding string, offset, limit int, nodes []domain.NodeDTO, meta domain.PageMeta) {
	page := browsePage{
		PageMeta: meta, Offset: offset, Parents: map[string]BrowseFolder{},
		ChildCounts: map[string]int64{}, CategoryIDs: map[string][]string{}, Tags: []string{},
	}
	if offset > 0 {
		current := httpwrap.EncodeCursor(s.cursorSecret(), uid, binding, offset)
		previous := httpwrap.EncodeCursor(s.cursorSecret(), uid, binding, offset-limit)
		page.Cursor, page.Previous = &current, &previous
	}
	parents := map[string]bool{}
	if scope != "all" {
		parents[parent] = true
	}
	for _, n := range nodes {
		parents[n.ParentID] = true
		if n.Kind == "folder" {
			page.ChildCounts[n.ID] = 0
		}
	}
	delete(parents, "root")
	ctx := r.Context()
	if len(parents) > 0 {
		if err := BrowseParents(ctx, s.database, uid, parents, page.Parents); err != nil {
			httpwrap.WriteError(w, r, browseError("读取目录路径失败"))
			return
		}
		if _, ok := page.Parents[parent]; scope != "all" && !ok && parent != "root" {
			httpwrap.WriteError(w, r, errNotFound())
			return
		}
	}
	if len(page.ChildCounts) > 0 {
		if err := s.browseCounts(ctx, uid, page.ChildCounts); err != nil {
			httpwrap.WriteError(w, r, browseError("统计目录失败"))
			return
		}
	}
	if len(nodes) > 0 {
		if err := s.browseCategories(ctx, uid, nodes, page.CategoryIDs); err != nil {
			httpwrap.WriteError(w, r, browseError("读取分类失败"))
			return
		}
	}
	if scope == "folder" && r.URL.Query().Get("with_tags") == "true" {
		if err := s.browseTags(ctx, uid, parent, &page); err != nil {
			httpwrap.WriteError(w, r, browseError("读取目录标签失败"))
			return
		}
	}
	reqID := httpwrap.RequestID(ctx)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Request-Id", reqID)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": nodes, "page": page, "request_id": reqID})
}

// BrowseParents resolves only ancestors of these folders, including intermediate folders that
// are absent from a filtered result. UNION shares common paths.
func BrowseParents(ctx context.Context, q db.Reader, uid string, ids map[string]bool, out map[string]BrowseFolder) error {
	if len(ids) == 0 {
		return nil
	}
	args := []any{uid}
	for id := range ids {
		args = append(args, id)
	}
	marks := strings.Repeat("?,", len(ids)-1) + "?"
	rows, err := q.Query(ctx, `WITH RECURSIVE ancestors(id, parent_id, display_name) AS (
		SELECT id, parent_id, display_name FROM nodes
		WHERE owner_id = ? AND deleted_at IS NULL AND kind = 'folder' AND id IN (`+marks+`)
		UNION
		SELECT n.id, n.parent_id, n.display_name FROM nodes n JOIN ancestors a ON n.id = a.parent_id
		WHERE n.owner_id = ? AND n.deleted_at IS NULL AND n.kind = 'folder'
	) SELECT id, parent_id, display_name FROM ancestors`, append(args, uid)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var f BrowseFolder
		if err := rows.Scan(&id, &f.ParentID, &f.Name); err != nil {
			return err
		}
		out[id] = f
	}
	return rows.Err()
}

func (s *Service) browseCounts(ctx context.Context, uid string, counts map[string]int64) error {
	args := []any{uid}
	for id := range counts {
		args = append(args, id)
	}
	marks := strings.Repeat("?,", len(counts)-1) + "?"
	rows, err := s.database.Query(ctx, `SELECT parent_id, COUNT(*) FROM nodes
		WHERE owner_id = ? AND deleted_at IS NULL AND parent_id IN (`+marks+`) GROUP BY parent_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count int64
		if err := rows.Scan(&id, &count); err != nil {
			return err
		}
		counts[id] = count
	}
	return rows.Err()
}

func (s *Service) browseTags(ctx context.Context, uid, parent string, page *browsePage) error {
	tags, _ := s.browseValues()
	// Decode each distinct tag set once, even when a whole folder was tagged together.
	rows, err := s.database.Query(ctx, `SELECT DISTINCT t.value FROM (
			SELECT DISTINCT tags_json FROM nodes WHERE owner_id = ? AND parent_id = ?
			AND deleted_at IS NULL AND tags_json <> '[]'
		) n CROSS JOIN `+tags+` WHERE t.value <> '' ORDER BY t.value LIMIT 32`, uid, parent)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return err
		}
		page.Tags = append(page.Tags, tag)
	}
	return rows.Err()
}
