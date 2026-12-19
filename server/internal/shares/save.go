package shares

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
)

type saveRequest struct {
	NodeID      string `json:"node_id"`
	ParentID    string `json:"parent_id"`
	Version     int    `json:"version"`
	AuthVersion int    `json:"auth_version"`
}

func (s *Service) saveShare(r *http.Request) (any, error) {
	var req saveRequest
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	req.ParentID = strings.TrimSpace(req.ParentID)
	if req.NodeID == "" || req.ParentID == "" || req.Version < 1 || req.AuthVersion < 1 {
		return nil, errInvalid("请选择分享内容和保存位置，并提供当前版本")
	}
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	source, err := s.saveSnapshot(r, s.database, req)
	if err != nil {
		return nil, err
	}
	svc := files.NewService(s.database, s.cfg, s.authSvc, s.storageReg, nil)
	return svc.SaveShared(ctx, p.UserID, req.ParentID, source, func(tx *db.Tx, id string) error {
		// Object I/O runs outside the transaction. Recheck the full tree, not just
		// the folder version: a child can be moved, replaced or denied independently.
		current, err := s.saveSnapshot(r, tx, req)
		if err != nil {
			return err
		}
		if !slices.Equal(current, source) {
			return stale()
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{
			ActorID: p.UserID, ActorRole: p.Role, Action: "share.save", TargetType: "node", TargetID: id,
			RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx),
			Details: map[string]any{"parent_id": req.ParentID, "node_count": len(source)},
		})
	})
}

func canSave(v resource) bool {
	rights := v.rights()
	return rights.has(download) && (v.node.Kind == "file" || rights.has(list))
}

func (s *Service) saveSnapshot(r *http.Request, q db.Reader, req saveRequest) ([]files.SharedEntry, error) {
	sc, ae := s.readPublicShare(r, q)
	if ae != nil {
		return nil, ae
	}
	if ae = s.requireUnlocked(r, sc); ae != nil {
		return nil, ae
	}
	ctx := r.Context()
	target, ae := sc.resolve(ctx, q, req.NodeID)
	if ae != nil {
		return nil, ae
	}
	if !canSave(target) {
		return nil, errForbidden("无权保存此项目")
	}
	if req.AuthVersion != sc.Share.AuthVersion || req.Version != target.node.Version {
		return nil, stale()
	}

	roots := []domain.NodeDTO{*target.node}
	collection := sc.Share.Collection != "" && target.node.ID == sc.Share.ID
	if collection {
		var err error
		roots, err = collectionMembers(ctx, q, sc.Share)
		if err != nil {
			return nil, err
		}
		nameCollectionRoots(roots)
	} else if sc.Share.Collection != "" {
		name, err := collectionDownloadName(ctx, q, sc.Share, target.node)
		if err != nil {
			return nil, err
		}
		roots[0].DisplayName = name
	}
	tree, err := s.saveTree(ctx, q, sc.Share.OwnerID, roots)
	if err != nil {
		return nil, err
	}

	entries := make([]files.SharedEntry, 0, len(tree)+1)
	var parent string
	if collection {
		name := strings.ReplaceAll(sc.Share.Collection, ":", "：")
		if name == "." || name == ".." {
			name = "分享合集"
		}
		if len(name) > 255 {
			name = strings.ToValidUTF8(name[:255], "")
		}
		parent = sc.Share.ID
		entries = append(entries, files.SharedEntry{ID: parent, Name: name, Kind: "folder", FileType: "folder", Version: req.AuthVersion})
	}
	var add func(*saveNode, resource) error
	add = func(n *saveNode, v resource) error {
		if !canSave(v) || v.grant.deny.has(list) {
			return errForbidden("目录中包含无权保存的项目，请单独选择可下载的文件")
		}
		entries = append(entries, n.SharedEntry)
		for _, child := range n.children {
			item := &domain.NodeDTO{ID: child.ID, Kind: child.Kind}
			if err := add(child, sc.child(v, item)); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range roots {
		n := tree[root.ID]
		if n == nil || n.Version != root.Version {
			return nil, stale()
		}
		// A member moved inside another selected folder is already in its tree.
		if tree[n.ParentID] != nil {
			continue
		}
		n.ParentID = parent
		n.Name = root.DisplayName
		v := target
		if collection {
			v = sc.child(target, &root)
		}
		if err := add(n, v); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

type saveNode struct {
	files.SharedEntry
	children []*saveNode
}

// UNION visits overlapping collection members once. Stable sibling order makes
// the two snapshots comparable without per-file queries or reading object bytes.
func (s *Service) saveTree(ctx context.Context, q db.Reader, owner string, roots []domain.NodeDTO) (map[string]*saveNode, error) {
	args := []any{owner}
	for _, root := range roots {
		args = append(args, root.ID)
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(roots)), ",")
	query := `WITH RECURSIVE selected(id) AS (
		SELECT id FROM nodes WHERE owner_id=? AND deleted_at IS NULL AND id IN (` + in + `)
		UNION
		SELECT n.id FROM nodes n JOIN selected f ON f.id=n.parent_id
		WHERE n.owner_id=? AND n.deleted_at IS NULL
	)
	SELECT n.id,n.parent_id,n.display_name,n.kind,n.file_type,n.media_kind,n.version,
		COALESCE(o.policy_id,''),COALESCE(o.storage_key,''),COALESCE(o.mime_type,n.mime_type),
		COALESCE(NULLIF(o.size_bytes,0),n.size_bytes),COALESCE(o.sha256,''),COALESCE(o.etag,'')
	FROM selected f JOIN nodes n ON n.id=f.id LEFT JOIN objects o ON o.id=n.object_id ORDER BY n.id`
	if _, ok := q.(*db.Tx); ok && s.database.Dialect == db.DialectPostgres {
		query += " FOR SHARE OF n"
	}
	rows, err := q.Query(ctx, query, append(args, owner)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tree := make(map[string]*saveNode)
	var ordered []*saveNode
	for rows.Next() {
		n := new(saveNode)
		if err := rows.Scan(&n.ID, &n.ParentID, &n.Name, &n.Kind, &n.FileType, &n.MediaKind, &n.Version,
			&n.Policy, &n.Object.StorageKey, &n.Mime, &n.Object.SizeBytes, &n.Object.SHA256, &n.Object.ETag); err != nil {
			return nil, err
		}
		if n.Kind == "file" && n.Object.StorageKey == "" {
			return nil, errNotFound()
		}
		tree[n.ID] = n
		ordered = append(ordered, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, n := range ordered {
		if p := tree[n.ParentID]; p != nil {
			p.children = append(p.children, n)
		}
	}
	return tree, nil
}
