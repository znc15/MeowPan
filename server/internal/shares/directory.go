package shares

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func pagedDirectory(r *http.Request) bool {
	q := r.URL.Query()
	return q.Has("page") || q.Has("limit")
}

// A name can be listed without either content operation. An explicit listing
// denial and a missing delegation grant take precedence over that exception.
func (sc *publicShareContext) listed(child resource) bool {
	if child.grant.deny.has(list) || (child.derived && !(child.grant.allow &^ child.grant.deny).has(share)) {
		return false
	}
	listOnly := child.node.Kind == "file" && child.grant.deny&(read|download) == 0
	return child.visible() || listOnly || sc.Share.Collection != ""
}

// Permissions inherited from the parent apply to the whole directory except
// for nodes with individual rules. Resolve these exceptions before counting,
// sorting or slicing. Only the requested page needs complete node metadata.
func (sc *publicShareContext) directoryVisibility(parent resource) (string, []any) {
	if sc.Share.Collection != "" {
		return "", nil
	}
	var clauses []string
	var args []any
	for _, group := range []struct {
		kind      string
		locked    bool
		condition string
	}{
		{"folder", false, "n.kind='folder'"},
		{"file", false, "n.kind='file' AND n.locked=0"},
		{"file", true, "n.kind='file' AND n.locked<>0"},
	} {
		shape := domain.NodeDTO{Kind: group.kind, Locked: group.locked}
		inherited := sc.listed(sc.child(parent, &shape))
		var ids []any
		for id := range sc.Rules {
			shape.ID = id
			if sc.listed(sc.child(parent, &shape)) != inherited {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			if inherited {
				clauses = append(clauses, group.condition)
			}
			continue
		}
		op := " IN "
		if inherited {
			op = " NOT IN "
		}
		clauses = append(clauses, group.condition+" AND n.id"+op+"("+strings.Repeat("?,", len(ids)-1)+"?)")
		args = append(args, ids...)
	}
	if len(clauses) == 3 && len(args) == 0 {
		return "", nil
	}
	if len(clauses) == 0 {
		return " AND 1=0", nil
	}
	return " AND (" + strings.Join(clauses, " OR ") + ")", args
}

const directoryOrder = " ORDER BY CASE WHEN n.kind = 'folder' THEN 0 ELSE 1 END, LOWER(n.display_name), n.id"

type directoryQuery struct {
	owner, parent, term string
	restriction         string
	extra               []any
}

func directoryRows[T any](ctx context.Context, database *db.DB, filter directoryQuery, page *httpwrap.ListPage, columns string, scan func(rowScanner) (*T, error)) ([]T, error) {
	args := append([]any{filter.owner, filter.parent}, filter.extra...)
	from := " FROM nodes n WHERE n.owner_id=? AND n.parent_id=? AND n.deleted_at IS NULL" + filter.restriction
	if term := strings.TrimSpace(filter.term); term != "" {
		from += " AND " + database.NameMatch()
		args = append(args, db.ContainsPattern(term))
	}
	tx, err := database.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var total int
	if err := tx.QueryRowContext(ctx, database.Rebind("SELECT COUNT(*)"+from), args...).Scan(&total); err != nil {
		return nil, err
	}
	page.SetTotal(total)
	if total == 0 {
		return []T{}, nil
	}
	query := "SELECT " + columns + from + directoryOrder + " LIMIT ? OFFSET ?"
	rows, err := tx.QueryContext(ctx, database.Rebind(query), append(args, page.Limit, page.Offset())...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]T, 0, page.Limit)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *item)
	}
	return items, rows.Err()
}

type guestPage struct {
	httpwrap.ListPage
	Items []guestNodeDTO `json:"items"`
}

func (s *Service) directoryPage(r *http.Request, sc *publicShareContext, parent resource) (any, error) {
	if parent.node.Kind != "folder" || !parent.rights().has(list) {
		return nil, errForbidden("无权列出该目录")
	}
	page, ae := httpwrap.ParseListPage(r)
	if ae != nil {
		return nil, ae
	}
	ctx := r.Context()
	if sc.Share.Collection != "" && parent.node.ID == sc.Share.ID {
		// Name disambiguation depends on all top-level members, limited to 100.
		roots, ae := s.visibleChildren(ctx, sc, parent)
		if ae != nil {
			return nil, ae
		}
		term := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		matches := roots[:0]
		for _, root := range roots {
			if strings.Contains(strings.ToLower(root.DisplayName), term) {
				matches = append(matches, root)
			}
		}
		page.SetTotal(len(matches))
		return guestPage{page, matches[page.Offset():min(page.Offset()+page.Limit, page.Total)]}, nil
	}
	filter := directoryQuery{owner: sc.Share.OwnerID, parent: parent.node.ID, term: r.URL.Query().Get("q")}
	filter.restriction, filter.extra = sc.directoryVisibility(parent)
	nodes, err := directoryRows(ctx, s.database, filter, &page, nodeSelectColumns, scanNode)
	if err != nil {
		return nil, err
	}
	items := make([]guestNodeDTO, 0, len(nodes))
	for i := range nodes {
		child := sc.child(parent, &nodes[i])
		items = append(items, sc.guestNode(child.node, child.rights()))
	}
	return guestPage{page, items}, nil
}

type accessTarget struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Kind        string `json:"kind"`
}

func (s *Service) targets(w http.ResponseWriter, r *http.Request) {
	sh, ae := s.managed(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if sh.SourceID != "" {
		httpwrap.WriteError(w, r, errForbidden("再分享仅可访问原授权内容"))
		return
	}
	page, ae := httpwrap.ParseListPage(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	ctx := r.Context()
	parent := r.URL.Query().Get("parent_id")
	if _, err := inherit(ctx, s.database, sh.OwnerID, sh.NodeID, parent, nil, grant{}); err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	if !pagedDirectory(r) && !r.URL.Query().Has("q") {
		items, err := db.Project(ctx, s.database, `SELECT n.id,n.display_name,n.kind FROM nodes n
 WHERE n.owner_id=? AND n.parent_id=? AND n.deleted_at IS NULL`+directoryOrder, sh.OwnerID, parent)
		if err != nil {
			httpwrap.WriteError(w, r, asError(err))
			return
		}
		httpwrap.WriteJSON(w, r, 200, items)
		return
	}
	filter := directoryQuery{owner: sh.OwnerID, parent: parent, term: r.URL.Query().Get("q")}
	items, err := directoryRows(ctx, s.database, filter, &page, "n.id, n.display_name, n.kind", func(row rowScanner) (*accessTarget, error) {
		var t accessTarget
		err := row.Scan(&t.ID, &t.DisplayName, &t.Kind)
		return &t, err
	})
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		httpwrap.ListPage
		Items []accessTarget `json:"items"`
	}{page, items})
}
