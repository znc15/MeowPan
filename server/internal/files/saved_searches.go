package files

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/cases"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) registerSavedSearchRoutes(mux *http.ServeMux) {
	auth, csrf := s.authSvc.RequireAuth, s.authSvc.RequireCSRF
	mux.Handle("GET /api/v1/saved-searches", auth(httpwrap.Endpoint(200, s.listSavedSearches)))
	mux.Handle("POST /api/v1/saved-searches", auth(csrf(httpwrap.Endpoint(201, s.saveSearch))))
	mux.Handle("PATCH /api/v1/saved-searches/{id}", auth(csrf(httpwrap.Endpoint(200, s.saveSearch))))
	mux.Handle("DELETE /api/v1/saved-searches/{id}", auth(csrf(httpwrap.Endpoint(204, s.deleteSavedSearch))))
}

type savedSearch struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Filters     json.RawMessage `json:"filters"`
	Unavailable bool            `json:"unavailable"`
}

// Keep the original references so restoring a folder reactivates the search.
const savedSearchQuery = `SELECT s.id, s.name, s.filters_json,
	(COALESCE(s.filters_json ->> 'parent_id', 'root') <> 'root' AND n.id IS NULL)
	OR ((s.filters_json ->> 'category_id') IS NOT NULL AND c.id IS NULL)
	FROM saved_searches s
	LEFT JOIN nodes n ON n.id = (s.filters_json ->> 'parent_id') AND n.owner_id = s.owner_id
		AND n.kind = 'folder' AND n.deleted_at IS NULL
	LEFT JOIN file_categories c ON c.id = (s.filters_json ->> 'category_id') AND c.owner_id = s.owner_id
	WHERE s.owner_id = ?`

func (item *savedSearch) scan(row rowScanner) error {
	var filters []byte
	err := row.Scan(&item.ID, &item.Name, &filters, &item.Unavailable)
	item.Filters = filters
	return err
}

func (s *Service) listSavedSearches(r *http.Request) (any, error) {
	ctx := r.Context()
	rows, err := s.database.Query(ctx, savedSearchQuery+" ORDER BY s.updated_at DESC, s.id DESC", domain.PrincipalFromContext(ctx).UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []savedSearch{}
	for rows.Next() {
		var item savedSearch
		if err := item.scan(rows); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

var savedSearchOptions = map[string][]string{
	"starred":        {"true"},
	"category":       {"images", "docs", "media"},
	"type":           {"image", "office", "video", "archive", "code", "folder", "pdf"},
	"size_bucket":    {"small", "medium", "large"},
	"q":              nil,
	"tag":            nil,
	"category_id":    nil,
	"policy_id":      nil,
	"extension":      nil,
	"updated_from":   nil,
	"updated_before": nil,
}

func savedSearchFilters(raw json.RawMessage) ([]byte, *domain.APIError) {
	var filters map[string]string
	if err := json.Unmarshal(raw, &filters); err != nil {
		return nil, errInvalid("搜索条件格式无效")
	}
	q := url.Values{}
	quickFilters := 0
	for key, value := range filters {
		value = strings.TrimSpace(value)
		if value == "" || strings.ContainsRune(value, 0) {
			return nil, errInvalid("搜索条件无效")
		}
		filters[key] = value
		switch key {
		case "limit", "with_tags", "sort_by", "sort_dir", "locate_id", "cursor", "page":
			delete(filters, key)
			continue
		case "scope", "parent_id":
			continue
		case "tag", "starred", "category":
			quickFilters++
		}
		options, ok := savedSearchOptions[key]
		if !ok || options != nil && !slices.Contains(options, value) {
			return nil, errInvalid("搜索条件无效")
		}
		q.Set(key, value)
	}
	switch filters["scope"] {
	case "all":
		delete(filters, "parent_id")
	case "folder", "tree":
		if filters["parent_id"] == "" {
			return nil, errInvalid("请选择搜索目录")
		}
	default:
		return nil, errInvalid("搜索范围无效")
	}
	if len(q) == 0 {
		return nil, errInvalid("请至少选择一个搜索条件")
	}
	if quickFilters > 1 {
		return nil, errInvalid("标签、星标和文件分类只能选择一项")
	}
	ext, from, before, ae := searchBounds(q)
	if ae != nil {
		return nil, ae
	}
	if ext != "" {
		filters["extension"] = ext
	}
	if from != "" {
		filters["updated_from"] = from + "Z"
	}
	if before != "" {
		filters["updated_before"] = before + "Z"
	}
	data, _ := json.Marshal(filters)
	return data, nil
}

func (s *Service) saveSearch(r *http.Request) (any, error) {
	var req struct {
		Name    string          `json:"name"`
		Filters json.RawMessage `json:"filters"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	name, _ := normalizeName(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsRune(name, 0) {
		return nil, errInvalid("请输入 1 至 40 个字符的搜索名称")
	}
	key := cases.Fold().String(name)
	id := r.PathValue("id")
	create := r.Method == http.MethodPost
	action := "saved_search.rename"
	if create {
		filters, ae := savedSearchFilters(req.Filters)
		if ae != nil {
			return nil, ae
		}
		req.Filters = filters
		id = newID("search")
		action = "saved_search.create"
	} else if req.Filters != nil {
		return nil, errInvalid("仅可修改搜索名称")
	}

	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	var item savedSearch
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		if create {
			// SQLite serializes writes in WithTx. Lock this owner before counting on PostgreSQL.
			if s.database.Dialect == db.DialectPostgres {
				if _, err := tx.Exec(ctx, "SELECT id FROM users WHERE id = ? FOR UPDATE", p.UserID); err != nil {
					return err
				}
			}
			var count int
			if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM saved_searches WHERE owner_id = ?", p.UserID).Scan(&count); err != nil {
				return err
			}
			if count >= 30 {
				return statusErr(http.StatusConflict, domain.CodeInvalidArgument, "最多保存 30 个搜索，请先删除一个", false)
			}
		}
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
		var err error
		if create {
			_, err = tx.Exec(ctx, `INSERT INTO saved_searches(id, owner_id, name, normalized_name, filters_json, updated_at)
				VALUES (?, ?, ?, ?, ?, ?)`, id, p.UserID, name, key, string(req.Filters), now)
		} else {
			_, err = tx.Exec(ctx, `UPDATE saved_searches SET name = ?, normalized_name = ?, updated_at = ?
				WHERE id = ? AND owner_id = ?`, name, key, now, id, p.UserID)
		}
		if err != nil {
			if uniqueViolation(err) {
				return errConflict("已存在同名搜索")
			}
			return err
		}
		if err := item.scan(tx.QueryRow(ctx, savedSearchQuery+" AND s.id = ?", p.UserID, id)); err != nil {
			return err
		}
		if create && item.Unavailable {
			return errNotFound()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.recordAudit(ctx, r, p, action, "saved_search", id, nil)
	return item, nil
}

func (s *Service) deleteSavedSearch(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	id := r.PathValue("id")
	result, err := s.database.Exec(ctx, "DELETE FROM saved_searches WHERE id = ? AND owner_id = ?", id, p.UserID)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, errNotFound()
	}
	s.recordAudit(ctx, r, p, "saved_search.delete", "saved_search", id, nil)
	return nil, nil
}
