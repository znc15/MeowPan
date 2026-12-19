package admin

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
)

type fileItem struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Path        string `json:"path"`
	Kind        string `json:"kind"`
	FileType    string `json:"file_type"`
	MimeType    string `json:"mime_type"`
	Size        int64  `json:"size_bytes,string"`
	OwnerID     string `json:"owner_id"`
	OwnerName   string `json:"owner_name"`
	OwnerEmail  string `json:"owner_email"`
	PolicyID    string `json:"policy_id"`
	PolicyName  string `json:"policy_name"`
	ParentID    string `json:"parent_id"`
	Starred     bool   `json:"starred"`
	Locked      bool   `json:"locked"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type fileDetail struct {
	fileItem
	ObjectID   string `json:"object_id"`
	StorageKey string `json:"storage_key"`
	SHA256     string `json:"sha256"`
	Versions   int    `json:"version_count"`
	Shares     int    `json:"share_count"`
	Children   int    `json:"child_count"`
}

// Anchor detached trash roots too. Never cross owners when following a parent.
const pathsCTE = `WITH RECURSIVE paths(id,owner_id,path) AS (
 SELECT n.id,n.owner_id,'/' || n.display_name FROM nodes n
 WHERE n.parent_id='root' OR NOT EXISTS(SELECT 1 FROM nodes parent WHERE parent.id=n.parent_id AND parent.owner_id=n.owner_id)
 UNION ALL
 SELECT n.id,n.owner_id,paths.path || '/' || n.display_name FROM nodes n
 JOIN paths ON n.parent_id=paths.id AND n.owner_id=paths.owner_id
) `
const fileColumns = `n.id,n.display_name,paths.path,n.kind,n.file_type,n.mime_type,n.size_bytes,
 n.owner_id,u.name AS owner_name,u.email AS owner_email,n.policy_id,p.name AS policy_name,
 n.parent_id,n.starred,n.locked,n.created_at,n.updated_at`
const fileFrom = ` FROM nodes n JOIN paths ON paths.id=n.id JOIN users u ON u.id=n.owner_id JOIN storage_policies p ON p.id=n.policy_id `

func (f *fileItem) fields() []any {
	return []any{&f.ID, &f.DisplayName, &f.Path, &f.Kind, &f.FileType, &f.MimeType, &f.Size, &f.OwnerID, &f.OwnerName, &f.OwnerEmail, &f.PolicyID, &f.PolicyName, &f.ParentID, &f.Starred, &f.Locked, &f.CreatedAt, &f.UpdatedAt}
}

func (s *Service) listFiles(r *http.Request) (any, error) {
	q := r.URL.Query()
	var f filters
	f.search(q.Get("q"), "path", "display_name")
	if k := q.Get("kind"); k != "" && k != "file" && k != "folder" {
		return nil, invalid("kind", "请选择文件或目录")
	}
	for _, key := range []string{"owner_id", "policy_id", "kind", "file_type"} {
		f.equal(key, q.Get(key))
	}
	return paginate(r.Context(), s.db, r, pathsCTE+"SELECT "+fileColumns+fileFrom+"WHERE n.deleted_at IS NULL", f, "updated_at",
		map[string]string{"updated_at": "updated_at", "size_bytes": "size_bytes", "display_name": "display_name", "created_at": "created_at"}, func(sc scanner) (fileItem, error) {
			var n fileItem
			err := sc.Scan(n.fields()...)
			return n, err
		})
}

func (s *Service) getFile(r *http.Request) (any, error) {
	var d fileDetail
	row := s.db.QueryRow(r.Context(), pathsCTE+"SELECT "+fileColumns+`,COALESCE(n.object_id,''),COALESCE(o.storage_key,''),COALESCE(NULLIF(n.sha256,''),o.sha256,''),
 (SELECT COUNT(*) FROM node_versions WHERE node_id=n.id),
 (SELECT COUNT(*) FROM shares WHERE node_id=n.id AND collection_name='')
 + (SELECT COUNT(*) FROM share_items WHERE node_id=n.id),
 (SELECT COUNT(*) FROM nodes c WHERE c.parent_id=n.id AND c.owner_id=n.owner_id AND c.deleted_at IS NULL)`+
		fileFrom+" LEFT JOIN objects o ON n.object_id=o.id WHERE n.id=? AND n.deleted_at IS NULL", r.PathValue("id"))
	err := row.Scan(append(d.fields(), &d.ObjectID, &d.StorageKey, &d.SHA256, &d.Versions, &d.Shares, &d.Children)...)
	return d, err
}

func (s *Service) updateFile(r *http.Request) (any, error) {
	var req struct {
		Name   *string `json:"display_name"`
		Parent *string `json:"parent_id"`
		Locked *bool   `json:"locked"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if req.Name == nil && req.Parent == nil && req.Locked == nil {
		return nil, invalid("request", "请提供文件修改项")
	}
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "file.update", "node", id, func(tx *db.Tx) error {
		var name, parent, owner string
		var locked bool
		if err := tx.QueryRow(ctx, s.lock(`SELECT display_name,parent_id,owner_id,locked FROM nodes WHERE id=? AND deleted_at IS NULL`), id).Scan(&name, &parent, &owner, &locked); err != nil {
			return err
		}
		apply(&locked, req.Locked)
		if req.Name != nil || req.Parent != nil {
			if ae := files.CheckDAVLock(ctx, tx, owner, parent, false); ae != nil {
				return ae
			}
		}
		if ae := files.CheckDAVLock(ctx, tx, owner, id, true); ae != nil {
			return ae
		}
		if req.Name != nil {
			name = norm.NFC.String(strings.TrimSpace(*req.Name))
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || utf8.RuneCountInString(name) > 255 {
				return invalid("display_name", "文件名称无效")
			}
		}
		if req.Parent != nil {
			parent = strings.TrimSpace(*req.Parent)
			if ae := files.CheckDAVLock(ctx, tx, owner, parent, false); ae != nil {
				return ae
			}
			if parent != "root" {
				var target string
				err := tx.QueryRow(ctx, s.lock(`SELECT id FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL AND kind='folder'`), parent, owner).Scan(&target)
				if errors.Is(err, sql.ErrNoRows) {
					return invalid("parent_id", "请选择同一用户的有效目录")
				}
				if err != nil {
					return err
				}
				var cycle bool
				err = tx.QueryRow(ctx, `WITH RECURSIVE ancestors(id,parent_id) AS (
 SELECT id,parent_id FROM nodes WHERE id=? AND owner_id=? UNION
 SELECT n.id,n.parent_id FROM nodes n JOIN ancestors a ON n.id=a.parent_id WHERE n.owner_id=?)
 SELECT EXISTS(SELECT 1 FROM ancestors WHERE id=?)`, parent, owner, owner, id).Scan(&cycle)
				if err != nil {
					return err
				}
				if cycle {
					return invalid("parent_id", "目标目录位于当前目录内")
				}
			}
		}
		_, err := tx.Exec(ctx, `UPDATE nodes SET display_name=?,normalized_name=?,parent_id=?,locked=?,version=version+1,etag=?,updated_at=? WHERE id=?`,
			name, name, parent, boolInt(locked), uuid.NewString(), domain.NowUTC(), id)
		if isUniqueConstraintError(err) {
			return domain.NewAPIError(409, domain.CodeNameConflict, "目标目录已存在同名项目", false)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.getFile(r)
}

const activeTree = `WITH RECURSIVE subtree(id) AS (
 SELECT id FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL
 UNION SELECT n.id FROM nodes n JOIN subtree t ON n.parent_id=t.id WHERE n.owner_id=? AND n.deleted_at IS NULL
) `

func (s *Service) deleteFile(r *http.Request) (any, error) {
	mode := r.URL.Query().Get("permanent")
	if mode != "" && mode != "true" && mode != "false" {
		return nil, invalid("permanent", "请输入 true 或 false")
	}
	ctx, id := r.Context(), r.PathValue("id")
	action := "file.trash"
	if mode == "true" {
		action = "file.delete"
	}
	return nil, s.mutate(r, action, "node", id, func(tx *db.Tx) error {
		var owner, parent string
		if err := tx.QueryRow(ctx, s.lock("SELECT owner_id,parent_id FROM nodes WHERE id=? AND deleted_at IS NULL"), id).Scan(&owner, &parent); err != nil {
			return err
		}
		if ae := files.CheckDAVLock(ctx, tx, owner, parent, false); ae != nil {
			return ae
		}
		if ae := files.CheckDAVLock(ctx, tx, owner, id, true); ae != nil {
			return ae
		}
		if mode == "true" {
			_, err := purgeNodes(ctx, tx, owner, id, false)
			return err
		}
		var days int
		if err := tx.QueryRow(ctx, "SELECT g.trash_retention_days FROM groups g JOIN users u ON u.group_id=g.id WHERE u.id=?", owner).Scan(&days); err != nil {
			return err
		}
		now := time.Now().UTC()
		stamp := now.Format(time.RFC3339Nano)
		_, err := tx.Exec(ctx, activeTree+`UPDATE nodes SET deleted_root_id=?,deleted_at=?,original_parent_id=parent_id,purge_at=?,updated_at=?
 WHERE id IN (SELECT id FROM subtree)`, id, owner, owner, id, stamp, now.AddDate(0, 0, days).Format(time.RFC3339Nano), stamp)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE shares SET revoked_at=?,updated_at=?,auth_version=auth_version+1 WHERE revoked_at IS NULL AND node_id IN
 (SELECT id FROM nodes WHERE deleted_root_id=? AND owner_id=?)`, stamp, stamp, id, owner)
		return err
	})
}
