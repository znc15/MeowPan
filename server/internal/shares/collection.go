package shares

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
)

type collectionDTO struct {
	Name     string                        `json:"collection_name"`
	Version  int                           `json:"auth_version"`
	Preview  bool                          `json:"allow_preview"`
	Download bool                          `json:"allow_download"`
	Items    []domain.NodeDTO              `json:"items"`
	Parents  map[string]files.BrowseFolder `json:"parents,omitempty"`
}

func markCollection(dto *domain.ShareDTO, name string, count int) {
	dto.IsCollection = true
	dto.ItemCount = &count
	dto.NodeID, dto.NodeName, dto.NodeKind, dto.FileType = dto.ID, name, "folder", "folder"
	dto.PolicyName, dto.SizeBytes = "", "0"
}

func collectionName(name string, ids []string) (string, *domain.APIError) {
	name = norm.NFC.String(strings.TrimSpace(name))
	if name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsAny(name, "/\\\r\n\x00") {
		return "", errInvalid("请输入有效的合集名称，最多 80 个字符")
	}
	if len(ids) == 0 || len(ids) > 100 {
		return "", errInvalid("请选择 1 至 100 个项目")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			return "", errInvalid("请选择不同的文件或文件夹")
		}
		seen[id] = true
	}
	return name, nil
}

// Lock the requested nodes in a stable order, then retain the outermost
// selections in the order chosen by the owner. A folder includes future children.
func (s *Service) selectedRoots(ctx context.Context, tx *db.Tx, uid string, ids []string) ([]domain.NodeDTO, error) {
	args := []any{uid}
	for _, id := range ids {
		args = append(args, id)
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	query := `SELECT ` + nodeSelectColumns + ` FROM nodes n
 WHERE n.owner_id=? AND n.deleted_at IS NULL AND n.id IN (` + in + `) ORDER BY n.id`
	if s.database.Dialect == db.DialectPostgres {
		query += " FOR UPDATE OF n"
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	selected, err := readNodes(rows)
	if err != nil {
		return nil, err
	}
	if len(selected) != len(ids) {
		return nil, errNotFound()
	}
	byID := make(map[string]domain.NodeDTO, len(selected))
	hasFolder := false
	for _, n := range selected {
		byID[n.ID] = n
		hasFolder = hasFolder || n.Kind == "folder"
	}
	if hasFolder && len(ids) > 1 {
		rows, err = tx.Query(ctx, `WITH RECURSIVE ancestors(source,id) AS (
    SELECT id,parent_id FROM nodes WHERE owner_id=? AND id IN (`+in+`)
    UNION ALL SELECT a.source,n.parent_id FROM ancestors a JOIN nodes n ON n.id=a.id
    WHERE n.owner_id=? AND n.deleted_at IS NULL
  ) SELECT source FROM ancestors WHERE id IN (`+in+`)`, append(args, args...)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var covered string
			if err := rows.Scan(&covered); err != nil {
				return nil, err
			}
			delete(byID, covered)
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	roots := make([]domain.NodeDTO, 0, len(byID))
	for _, id := range ids {
		if n, ok := byID[id]; ok {
			roots = append(roots, n)
		}
	}
	return roots, nil
}

func insertMembers(ctx context.Context, tx *db.Tx, id string, nodes []domain.NodeDTO) error {
	args := make([]any, 0, len(nodes)*3)
	for i, n := range nodes {
		args = append(args, id, n.ID, i)
	}
	values := strings.TrimSuffix(strings.Repeat("(?,?,?),", len(nodes)), ",")
	_, err := tx.Exec(ctx, "INSERT INTO share_items(share_id,node_id,position) VALUES "+values, args...)
	return err
}

func collectionMembers(ctx context.Context, q db.Reader, sh *shareRow) ([]domain.NodeDTO, error) {
	rows, err := q.Query(ctx, `SELECT `+nodeSelectColumns+` FROM share_items i
 JOIN shares s ON s.id=i.share_id JOIN nodes n ON n.id=i.node_id AND n.owner_id=s.owner_id
 WHERE s.id=? AND s.auth_version=? AND s.revoked_at IS NULL AND n.deleted_at IS NULL ORDER BY i.position`, sh.ID, sh.AuthVersion)
	if err != nil {
		return nil, err
	}
	items, err := readNodes(rows)
	if err == nil && len(items) == 0 {
		return nil, stale()
	}
	return items, err
}

func (s *Service) collection(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	sh, ae := s.loadOwnedShare(ctx, p.UserID, r.PathValue("id"))
	if ae != nil {
		return nil, ae
	}
	if sh.Collection == "" || !sh.active() {
		return nil, errNotFound()
	}
	if r.Method == http.MethodGet {
		nodes, err := collectionMembers(ctx, s.database, sh)
		if err != nil {
			return nil, err
		}
		folders := map[string]bool{}
		for _, n := range nodes {
			if n.ParentID != "root" {
				folders[n.ParentID] = true
			}
		}
		parents := map[string]files.BrowseFolder{}
		if err := files.BrowseParents(ctx, s.database, p.UserID, folders, parents); err != nil {
			return nil, err
		}
		return collectionDTO{Name: sh.Collection, Version: sh.AuthVersion, Preview: sh.AllowPreview, Download: sh.AllowDownload, Items: nodes, Parents: parents}, nil
	}
	var req struct {
		Name     string   `json:"collection_name"`
		IDs      []string `json:"node_ids"`
		Version  int      `json:"auth_version"`
		Preview  *bool    `json:"allow_preview"`
		Download *bool    `json:"allow_download"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	name, ae := collectionName(req.Name, req.IDs)
	if ae != nil {
		return nil, ae
	}
	if req.Download == nil || req.Preview == nil || req.Version < 1 {
		return nil, errInvalid("请提供合集版本和访问权限")
	}
	if req.Version != sh.AuthVersion {
		return nil, stale()
	}
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		return nil, err
	}
	if _, ae := openShare(ctx, s.database, sh, st); ae != nil {
		return nil, ae
	}
	var items []domain.NodeDTO
	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		var err error
		items, err = s.selectedRoots(ctx, tx, p.UserID, req.IDs)
		if err != nil {
			return err
		}
		res, err := tx.Exec(ctx, `UPDATE shares SET collection_name=?,node_id=?,allow_preview=?,allow_download=?,
   auth_version=auth_version+1,updated_at=? WHERE id=? AND owner_id=? AND auth_version=? AND revoked_at IS NULL`,
			name, items[0].ID, flag(*req.Preview), flag(*req.Download), nowString(), sh.ID, p.UserID, req.Version)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return stale()
		}
		if _, err = tx.Exec(ctx, "DELETE FROM share_items WHERE share_id=?", sh.ID); err != nil {
			return err
		}
		if err = insertMembers(ctx, tx, sh.ID, items); err != nil {
			return err
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{
			ActorID: p.UserID, ActorRole: p.Role, Action: "share.collection.update", TargetType: "share", TargetID: sh.ID,
			RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx),
			Details: map[string]any{"item_count": len(items), "allow_preview": *req.Preview, "allow_download": *req.Download},
		})
	})
	if err != nil {
		return nil, err
	}
	return collectionDTO{Name: name, Version: req.Version + 1, Preview: *req.Preview, Download: *req.Download, Items: items}, nil
}

// A direct request may name any descendant of a selected folder. Only a live
// path to a member of this collection grants access, never a common parent.
func collectionNode(ctx context.Context, q db.Reader, sh *shareRow, id string) (*domain.NodeDTO, error) {
	node, err := scanNode(q.QueryRow(ctx, `WITH RECURSIVE path(id,parent_id) AS (
  SELECT id,parent_id FROM nodes WHERE owner_id=? AND id=? AND deleted_at IS NULL
  UNION ALL SELECT p.id,p.parent_id FROM nodes p JOIN path a ON p.id=a.parent_id WHERE p.owner_id=? AND p.deleted_at IS NULL
 ) SELECT `+nodeSelectColumns+` FROM nodes n WHERE n.id=? AND EXISTS (
 SELECT 1 FROM path a JOIN share_items i ON i.node_id=a.id JOIN shares s ON s.id=i.share_id
 WHERE i.share_id=? AND s.auth_version=? AND s.revoked_at IS NULL)`, sh.OwnerID, id, sh.OwnerID, id, sh.ID, sh.AuthVersion))
	if err == sql.ErrNoRows {
		return nil, errForbidden("该项目不在合集内")
	}
	return node, err
}

// Use the ZIP entry names in the guest listing without exposing the original directories.
func nameCollectionRoots(items []domain.NodeDTO) {
	names := make(map[string]int, len(items))
	for _, n := range items {
		names[strings.ToLower(n.DisplayName)] = 0
	}
	for i, n := range items {
		items[i].DisplayName = files.ArchiveRootName(n.DisplayName, n.Kind == "folder", names)
	}
}

func collectionDownloadName(ctx context.Context, q db.Reader, sh *shareRow, n *domain.NodeDTO) (string, error) {
	rows, err := q.Query(ctx, `SELECT n.id,n.display_name,n.kind FROM share_items i JOIN nodes n ON i.node_id=n.id
  WHERE i.share_id=? AND n.deleted_at IS NULL AND EXISTS (
    SELECT 1 FROM share_items m WHERE m.share_id=? AND m.node_id=?
  ) ORDER BY i.position`, sh.ID, sh.ID, n.ID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var items []domain.NodeDTO
	for rows.Next() {
		var item domain.NodeDTO
		if err = rows.Scan(&item.ID, &item.DisplayName, &item.Kind); err != nil {
			return "", err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	nameCollectionRoots(items)
	for _, item := range items {
		if item.ID == n.ID {
			return item.DisplayName, nil
		}
	}
	return n.DisplayName, nil
}

type guestPage struct {
	httpwrap.ListPage
	Items []guestNodeDTO `json:"items"`
}

func (s *Service) collectionPage(r *http.Request, sc *publicShareContext, parent resource) (any, error) {
	if parent.node.Kind != "folder" || !parent.rights().has(list) {
		return nil, errForbidden("无权列出该目录")
	}
	page, ae := httpwrap.ParseListPage(r)
	if ae != nil {
		return nil, ae
	}
	ctx := r.Context()
	if parent.node.ID == sc.Share.ID {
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
	var total int
	args := []any{sc.Share.OwnerID, parent.node.ID}
	from := " FROM nodes n"
	where := " WHERE n.owner_id=? AND n.parent_id=? AND n.deleted_at IS NULL"
	order := " ORDER BY n.kind DESC,LOWER(n.display_name),n.id"
	if term := strings.TrimSpace(r.URL.Query().Get("q")); term != "" {
		where += " AND " + s.database.NameMatch()
		args = append(args, db.ContainsPattern(term))
	}
	if err := s.database.QueryRow(ctx, "SELECT COUNT(*)"+from+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	page.SetTotal(total)
	rows, err := s.database.Query(ctx, "SELECT "+nodeSelectColumns+from+where+order+" LIMIT ? OFFSET ?", append(args, page.Limit, page.Offset())...)
	if err != nil {
		return nil, err
	}
	nodes, err := readNodes(rows)
	if err != nil {
		return nil, err
	}
	items := make([]guestNodeDTO, 0, len(nodes))
	for i := range nodes {
		nodes[i].ParentID = parent.node.ID
		child := sc.child(parent, &nodes[i])
		items = append(items, sc.guestNode(child.node, child.rights()))
	}
	return guestPage{page, items}, nil
}

func (s *Service) downloadCollection(w http.ResponseWriter, r *http.Request) {
	sc, ae := s.loadPublicShare(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if ae = s.requireUnlocked(r, sc); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if sc.Share.Collection == "" || !sc.Root.rights().has(list|download) {
		httpwrap.WriteError(w, r, errForbidden("该链接不允许打包下载"))
		return
	}
	if r.URL.Query().Has("node_id") {
		httpwrap.WriteError(w, r, errInvalid("请选择下载整个合集"))
		return
	}
	ctx := r.Context()
	items, err := collectionMembers(ctx, s.database, sc.Share)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if files.ServeArchive(w, r, s.database, s.storageReg, sc.Share.OwnerID, ids, sc.Share.Collection) {
		_, _ = s.database.Exec(ctx, "UPDATE shares SET downloads=downloads+1 WHERE id=?", sc.Share.ID)
	}
}
