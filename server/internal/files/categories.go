package files

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/text/cases"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) registerCategoryRoutes(mux *http.ServeMux) {
	auth, csrf := s.authSvc.RequireAuth, s.authSvc.RequireCSRF
	mux.Handle("GET /api/v1/categories", auth(httpwrap.Endpoint(200, s.listCategories)))
	mux.Handle("POST /api/v1/categories", auth(csrf(httpwrap.Endpoint(201, s.saveCategory))))
	mux.Handle("PATCH /api/v1/categories/{id}", auth(csrf(httpwrap.Endpoint(200, s.saveCategory))))
	mux.Handle("DELETE /api/v1/categories/{id}", auth(csrf(httpwrap.Endpoint(204, s.deleteCategory))))
	mux.Handle("PATCH /api/v1/categories/{id}/items", auth(csrf(httpwrap.Endpoint(204, s.updateCategoryItems))))
}

func (s *Service) listCategories(r *http.Request) (any, error) {
	ctx := r.Context()
	return db.Project(ctx, s.database, `SELECT c.id, c.name, COUNT(n.id) AS count
		FROM file_categories c
		LEFT JOIN file_category_items i ON i.category_id = c.id
		LEFT JOIN nodes n ON n.id = i.node_id AND n.owner_id = c.owner_id AND n.deleted_at IS NULL
		WHERE c.owner_id = ?
		GROUP BY c.id, c.name, c.normalized_name ORDER BY c.normalized_name`, domain.PrincipalFromContext(ctx).UserID)
}

func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	var sq *sqlite.Error
	return (errors.As(err, &pg) && pg.Code == "23505") || (errors.As(err, &sq) && sq.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE)
}

func (s *Service) saveCategory(r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	name, _ := normalizeName(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 32 || strings.ContainsRune(name, 0) {
		return nil, errInvalid("请输入 1 至 32 个字符的分类名称")
	}
	key := cases.Fold().String(name)
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	id := r.PathValue("id")
	var count int64
	var err error
	action := "category.rename"
	if r.Method == http.MethodPost {
		id = newID("cat")
		action = "category.create"
		_, err = s.database.Exec(ctx, `INSERT INTO file_categories(id, owner_id, name, normalized_name)
			VALUES (?, ?, ?, ?)`, id, p.UserID, name, key)
	} else {
		err = s.database.WithTx(ctx, func(tx *db.Tx) error {
			return tx.QueryRow(ctx, `UPDATE file_categories SET name = ?, normalized_name = ?
				WHERE id = ? AND owner_id = ?
				RETURNING (SELECT COUNT(*) FROM file_category_items i JOIN nodes n ON n.id = i.node_id
					WHERE i.category_id = ? AND n.owner_id = ? AND n.deleted_at IS NULL)`,
				name, key, id, p.UserID, id, p.UserID).Scan(&count)
		})
	}
	if err != nil {
		if uniqueViolation(err) {
			return nil, errConflict("已存在同名分类")
		}
		return nil, err
	}
	s.recordAudit(ctx, r, p, action, "category", id, nil)
	return map[string]any{"id": id, "name": name, "count": count}, nil
}

func (s *Service) deleteCategory(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	id := r.PathValue("id")
	result, err := s.database.Exec(ctx, "DELETE FROM file_categories WHERE id = ? AND owner_id = ?", id, p.UserID)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, errNotFound()
	}
	s.recordAudit(ctx, r, p, "category.delete", "category", id, nil)
	return nil, nil
}

const ownedCategory = "SELECT id FROM file_categories WHERE id = ? AND owner_id = ?"

func (s *Service) updateCategoryItems(r *http.Request) (any, error) {
	var req struct {
		NodeIDs []string `json:"node_ids"`
		Action  string   `json:"action"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	if req.Action != "add" && req.Action != "remove" {
		return nil, errInvalid("action 参数无效")
	}
	if len(req.NodeIDs) == 0 || len(req.NodeIDs) > 100 {
		return nil, errInvalid("请选择 1 至 100 项")
	}
	slices.Sort(req.NodeIDs)
	ids := slices.Compact(req.NodeIDs)
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	id := r.PathValue("id")
	args := make([]any, 0, len(ids))
	for _, nodeID := range ids {
		if strings.TrimSpace(nodeID) == "" {
			return nil, errInvalid("项目 ID 不能为空")
		}
		args = append(args, nodeID)
	}
	marks := placeholders(len(ids))
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var categoryID string
		if err := tx.QueryRow(ctx, s.forUpdate(ownedCategory), id, p.UserID).Scan(&categoryID); err != nil {
			return err
		}
		owned := s.forUpdate(`SELECT id FROM nodes WHERE owner_id = ? AND deleted_at IS NULL AND id IN (` + marks + `) ORDER BY id`)
		var count int
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM ("+owned+") AS selected", append([]any{p.UserID}, args...)...).Scan(&count); err != nil {
			return err
		}
		if count != len(ids) {
			return errNotFound()
		}
		query := `DELETE FROM file_category_items WHERE category_id = ? AND node_id IN (` + marks + `)`
		if req.Action == "add" {
			query = `INSERT INTO file_category_items(category_id, node_id)
				SELECT ?, id FROM nodes WHERE id IN (` + marks + `) ON CONFLICT DO NOTHING`
		}
		_, err := tx.Exec(ctx, query, append([]any{categoryID}, args...)...)
		return err
	})
	if err == nil {
		s.recordAudit(ctx, r, p, "category."+req.Action, "category", id, map[string]any{"count": len(ids)})
	}
	return nil, err
}

func (s *Service) browseCategories(ctx context.Context, uid string, nodes []domain.NodeDTO, out map[string][]string) error {
	args := []any{uid}
	for _, node := range nodes {
		args = append(args, node.ID)
	}
	rows, err := s.database.Query(ctx, `SELECT i.node_id, c.id
		FROM file_category_items i JOIN file_categories c ON c.id = i.category_id
		WHERE c.owner_id = ? AND i.node_id IN (`+placeholders(len(nodes))+`)
		ORDER BY c.normalized_name`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var node, id string
		if err := rows.Scan(&node, &id); err != nil {
			return err
		}
		out[node] = append(out[node], id)
	}
	return rows.Err()
}
