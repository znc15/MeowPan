package admin

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/jobs"
)

type trashItem struct {
	fileItem
	DeletedAt        string  `json:"deleted_at"`
	PurgeAt          *string `json:"purge_at"`
	OriginalParentID string  `json:"original_parent_id"`
	SubtreeCount     int     `json:"subtree_count"`
	SubtreeBytes     int64   `json:"subtree_bytes,string"`
}

const trashRoots = `n.deleted_at IS NOT NULL AND (n.deleted_root_id=n.id OR n.deleted_root_id='')`
const trashQuery = pathsCTE + `, totals AS (
 SELECT owner_id,COALESCE(NULLIF(deleted_root_id,''),id) AS root_id,COUNT(*) AS subtree_count,
 CAST(SUM(CASE WHEN kind='file' THEN size_bytes + COALESCE((
 SELECT SUM(h.size_bytes) FROM file_history h WHERE h.node_id=t.id),0) ELSE 0 END) AS BIGINT) AS subtree_bytes
 FROM nodes t WHERE deleted_at IS NOT NULL GROUP BY owner_id,COALESCE(NULLIF(deleted_root_id,''),id)
)
 SELECT ` + fileColumns + `,n.deleted_at,n.purge_at,n.original_parent_id,t.subtree_count,t.subtree_bytes` +
	fileFrom + ` JOIN totals t ON t.root_id=n.id AND t.owner_id=n.owner_id WHERE ` + trashRoots

func (s *Service) listTrash(r *http.Request) (any, error) {
	q := r.URL.Query()
	var f filters
	f.equal("owner_id", q.Get("owner_id"))
	f.search(q.Get("q"), "display_name", "path", "owner_name", "owner_email")
	p, err := paginate(r.Context(), s.db, r, trashQuery, f, "deleted_at", nil, func(sc scanner) (trashItem, error) {
		var t trashItem
		err := sc.Scan(append(t.fields(), &t.DeletedAt, &t.PurgeAt, &t.OriginalParentID, &t.SubtreeCount, &t.SubtreeBytes)...)
		return t, err
	})
	if err != nil {
		return nil, err
	}
	type trashPage struct {
		*page[trashItem]
		Reclaimable int64 `json:"reclaimable_bytes,string"`
		Expired     int   `json:"expired_count"`
	}
	result := trashPage{page: p}
	err = s.db.QueryRow(r.Context(), `SELECT COALESCE(SUM(subtree_bytes),0),COUNT(CASE WHEN REPLACE(purge_at,'Z','')<=REPLACE(?,'Z','') THEN 1 END) FROM (`+trashQuery+") listing"+f.where(), append([]any{domain.NowUTC()}, f.args...)...).Scan(&result.Reclaimable, &result.Expired)
	return result, err
}

func (s *Service) restoreTrash(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "trash.restore", "node", id, func(tx *db.Tx) error {
		var owner, parent, name string
		if err := tx.QueryRow(ctx, s.lock(`SELECT n.owner_id,COALESCE(NULLIF(n.original_parent_id,''),n.parent_id),n.display_name FROM nodes n WHERE n.id=? AND `+trashRoots), id).Scan(&owner, &parent, &name); err != nil {
			return err
		}
		if parent != "root" {
			var locked bool
			err := tx.QueryRow(ctx, s.lock(`SELECT locked FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL`), parent, owner).Scan(&locked)
			switch {
			case err == sql.ErrNoRows:
				parent = "root"
			case err != nil:
				return err
			case locked:
				return domain.NewAPIError(http.StatusLocked, domain.CodePermissionDenied, "目标目录已锁定", false)
			}
		}
		if ae := files.CheckDAVLock(ctx, tx, owner, parent, false); ae != nil {
			return ae
		}
		base := norm.NFC.String(name)
		for i := 1; ; i++ {
			var taken bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE parent_id=? AND owner_id=? AND normalized_name=? AND deleted_at IS NULL)`, parent, owner, norm.NFC.String(name)).Scan(&taken); err != nil {
				return err
			}
			if !taken {
				break
			}
			if i > 1000 {
				return conflict("目标目录同名项目过多")
			}
			name = fmt.Sprintf("%s (恢复 %d)", base, i)
		}
		_, err := tx.Exec(ctx, `UPDATE nodes SET parent_id=?,display_name=?,normalized_name=?,etag=?,version=version+1 WHERE id=?`, parent, name, norm.NFC.String(name), uuid.NewString(), id)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE nodes SET deleted_at=NULL,purge_at=NULL,original_parent_id='',deleted_root_id='',updated_at=?
 WHERE owner_id=? AND deleted_at IS NOT NULL AND (id=? OR deleted_root_id=?)`, domain.NowUTC(), owner, id, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.getFile(r)
}

func (s *Service) purgeTrash(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	return nil, s.mutate(r, "trash.purge", "node", id, func(tx *db.Tx) error {
		var owner string
		if err := tx.QueryRow(ctx, s.lock("SELECT n.owner_id FROM nodes n WHERE n.id=? AND "+trashRoots), id).Scan(&owner); err != nil {
			return err
		}
		_, err := purgeNodes(ctx, tx, owner, id, true)
		return err
	})
}

// The initial version and the node point at the same object: count each
// (node, object) pair once. Deleting nodes cascades to versions and shares.
// An empty root selects all nodes of an account being removed.
func purgeNodes(ctx context.Context, tx *db.Tx, owner, root string, trashed bool) (int64, error) {
	scope := "SELECT id FROM nodes WHERE owner_id=?"
	args := []any{owner}
	if root != "" {
		if trashed {
			scope += ` AND deleted_at IS NOT NULL AND (id=? OR deleted_root_id=?)`
			args = append(args, root, root)
		} else {
			scope = activeTree + "SELECT id FROM subtree"
			args = []any{root, owner, owner}
		}
	}
	now := domain.NowUTC()
	var released int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(size_bytes),0) FROM file_history WHERE node_id IN (`+scope+`)`, args...).Scan(&released); err != nil {
		return 0, err
	}
	rows, err := tx.Query(ctx, `WITH selected AS (`+scope+`), refs AS (
 SELECT id AS node_id,object_id FROM nodes WHERE id IN (SELECT id FROM selected)
 UNION SELECT node_id,object_id FROM node_versions WHERE node_id IN (SELECT id FROM selected)
 ), counts AS (SELECT object_id,COUNT(*) AS refs FROM refs WHERE object_id IS NOT NULL GROUP BY object_id)
 UPDATE objects SET ref_count=CASE WHEN ref_count>counts.refs THEN ref_count-counts.refs ELSE 0 END,
 purge_after=CASE WHEN ref_count>counts.refs THEN NULL WHEN purge_after>? THEN purge_after ELSE ? END
 FROM counts WHERE objects.id=counts.object_id RETURNING id,ref_count,purge_after`, append(args, now, now)...)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		var count int
		var after sql.NullString
		if err := rows.Scan(&id, &count, &after); err != nil {
			rows.Close()
			return 0, err
		}
		if count == 0 && after.String <= now {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()
	rows, err = tx.Query(ctx, `DELETE FROM nodes WHERE id IN (`+scope+`) RETURNING kind,size_bytes`, args...)
	if err != nil {
		return 0, err
	}
	found := false
	for rows.Next() {
		var kind string
		var size int64
		if err := rows.Scan(&kind, &size); err != nil {
			rows.Close()
			return 0, err
		}
		found = true
		if kind == "file" {
			released += size
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()
	if !found && root != "" {
		return 0, sql.ErrNoRows
	}
	if released > 0 {
		if _, err := tx.Exec(ctx, `UPDATE users SET quota_used_bytes=CASE WHEN quota_used_bytes>=? THEN quota_used_bytes-? ELSE 0 END,updated_at=? WHERE id=?`, released, released, now, owner); err != nil {
			return 0, err
		}
	}
	if len(ids) > 0 {
		if _, err := jobs.EnqueueTx(ctx, tx, owner, "purge_objects", map[string]any{"object_ids": ids}, httpwrap.RequestID(ctx)); err != nil {
			return 0, err
		}
	}
	return released, nil
}

func (s *Service) purgeExpired(r *http.Request) (any, error) {
	ctx := r.Context()
	var count, removed int
	var released int64
	err := s.mutate(r, "trash.purge_expired", "trash", "", func(tx *db.Tx) error {
		rows, err := tx.Query(ctx, s.lock(`SELECT n.id,n.owner_id FROM nodes n WHERE `+trashRoots+` AND REPLACE(n.purge_at,'Z','')<=REPLACE(?,'Z','')`), domain.NowUTC())
		if err != nil {
			return err
		}
		type root struct{ id, owner string }
		roots, err := collect(rows, func(sc scanner) (root, error) {
			var v root
			err := sc.Scan(&v.id, &v.owner)
			return v, err
		})
		if err != nil {
			return err
		}
		for _, v := range roots {
			n, err := purgeNodes(ctx, tx, v.owner, v.id, true)
			if err != nil {
				return err
			}
			count++
			released += n
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Object I/O happens only after commit. The queued jobs also cover interruptions.
	for {
		n, purgeErr := s.runner.PurgeObjects(ctx, nil)
		removed += n
		if purgeErr != nil || n < 500 {
			err = purgeErr
			break
		}
	}
	return map[string]any{"purged_count": count, "released_bytes": domain.FormatBytesString(released), "purged_objects": removed, "cleanup_pending": err != nil}, nil
}
