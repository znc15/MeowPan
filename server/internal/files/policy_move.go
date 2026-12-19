package files

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/storage"
)

// A restored revision can reference the same object more than once. Copy that
// node/object pair once and switch its current and historical references together.
func (s *Service) previewMoves(ctx context.Context, b *policyBatch, nodes []string, source string, target storage.WriteRule, after policyItem) error {
	query := `WITH selected AS (SELECT n.id,n.display_name,n.version,n.locked,n.object_id FROM nodes n
 WHERE n.owner_id=? AND n.kind='file' AND n.deleted_at IS NULL`
	args := []any{b.Owner}
	if len(nodes) > 0 {
		query += " AND n.id IN (" + placeholders(len(nodes)) + ")"
		for _, node := range nodes {
			args = append(args, node)
		}
	}
	query += `), refs AS (
 SELECT id,object_id,0 AS version_no FROM selected UNION ALL
 SELECT v.node_id,v.object_id,v.version_no FROM node_versions v JOIN selected n ON n.id=v.node_id)
 SELECT n.id,n.display_name,n.version,n.locked,o.id,o.size_bytes,o.mime_type,r.version_no FROM
 (SELECT id,object_id,MAX(version_no) AS version_no FROM refs GROUP BY id,object_id) r
 JOIN selected n ON n.id=r.id JOIN objects o ON o.id=r.object_id WHERE o.policy_id<>?`
	args = append(args, b.Target)
	if source != "" {
		query += " AND o.policy_id=?"
		args = append(args, source)
	}
	if after.Node != "" {
		query += " AND (n.id>? OR (n.id=? AND r.version_no<?))"
		args = append(args, after.Node, after.Node, after.Version)
	}
	args = append(args, batchSize)
	rows, err := s.database.Query(ctx, query+" ORDER BY n.id,r.version_no DESC LIMIT ?", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var it policyItem
		var locked bool
		var mime string
		if err = rows.Scan(&it.Node, &it.Name, &it.Revision, &locked, &it.Source, &it.Size, &mime, &it.Version); err != nil {
			return err
		}
		if locked {
			it.Message = "文件已锁定"
		} else if ae := target.Check(mime, it.Size); ae != nil {
			it.Message = ae.Message
		} else {
			target.Free -= it.Size
		}
		b.Items = append(b.Items, it)
	}
	return rows.Err()
}

func openPolicyObject(ctx context.Context, d domain.StorageDriver, key string, size int64) (io.ReadCloser, error) {
	r, n, err := d.OpenRange(ctx, key, 0, 0)
	if err != nil || r == nil {
		return nil, errStorageUnavailable("读取存储对象失败")
	}
	if n >= 0 && n != size {
		r.Close()
		return nil, errStorageUnavailable("存储对象大小已变化")
	}
	return r, nil
}

func verifyPolicyCopy(ctx context.Context, src, dst domain.StorageDriver, oldKey, newKey string, size int64) error {
	a, e := openPolicyObject(ctx, src, oldKey, size)
	if e != nil {
		return e
	}
	defer a.Close()
	b, e := openPolicyObject(ctx, dst, newKey, size)
	if e != nil {
		return e
	}
	defer b.Close()
	left, right := make([]byte, 64<<10), make([]byte, 64<<10)
	var read int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, ea := io.ReadFull(a, left)
		m, eb := io.ReadFull(b, right)
		read += int64(n)
		if n != m || !bytes.Equal(left[:n], right[:m]) || ea != eb {
			break
		}
		if ea != nil {
			if (ea == io.EOF || ea == io.ErrUnexpectedEOF) && read == size {
				return nil
			}
			break
		}
	}
	return errStorageUnavailable("目标对象回读校验失败")
}

func (s *Service) movePolicyObject(ctx context.Context, b policyBatch, it policyItem, admin bool) error {
	var oldPolicy, key, mime, sha string
	err := s.database.QueryRow(ctx, `SELECT o.policy_id,o.storage_key,o.mime_type,o.sha256
 FROM objects o JOIN nodes n ON n.id=? AND n.owner_id=? AND n.version=? AND n.locked=0 AND n.deleted_at IS NULL
 WHERE o.id=? AND o.size_bytes=? AND (n.object_id=o.id OR EXISTS(SELECT 1 FROM node_versions WHERE node_id=n.id AND object_id=o.id))`, it.Node, b.Owner, it.Revision, it.Source, it.Size).Scan(&oldPolicy, &key, &mime, &sha)
	if err == sql.ErrNoRows {
		return versionConflict()
	}
	if err != nil {
		return err
	}
	if ae := CheckDAVLock(ctx, s.database, b.Owner, it.Node, false); ae != nil {
		return ae
	}
	src, ae := domain.DriverForIO(ctx, s.storageReg, oldPolicy)
	if ae != nil {
		return ae
	}
	dst, ae := domain.DriverForIO(ctx, s.storageReg, b.Target)
	if ae != nil {
		return ae
	}
	body, err := openPolicyObject(ctx, src, key, it.Size)
	if err != nil {
		return err
	}
	defer body.Close()
	obj := newID("obj")
	newKey := "m/" + b.Owner + "/" + obj
	// An interrupted copy remains discoverable by the normal object sweeper.
	grace := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339Nano)
	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		if ae := s.checkTargetTx(ctx, tx, b.Owner, b.Target, mime, it.Size, "", admin); ae != nil {
			return ae
		}
		_, e := tx.Exec(ctx, `INSERT INTO objects(id,policy_id,storage_key,size_bytes,sha256,mime_type,ref_count,purge_after,created_at) VALUES(?,?,?,?,?,?,0,?,?)`, obj, b.Target, newKey, it.Size, sha, mime, grace, nowString())
		return e
	})
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			clean := context.WithoutCancel(ctx)
			// A lost commit response must not result in deleting a live target.
			if db.Changed(s.database.Exec(clean, "UPDATE objects SET purge_after=? WHERE id=? AND ref_count=0", nowString(), obj)) != nil {
				return
			}
			if dst.DeleteObject(clean, newKey) == nil {
				_, _ = s.database.Exec(clean, "DELETE FROM objects WHERE id=? AND ref_count=0", obj)
			}
		}
	}()
	meta, e := dst.PutObject(ctx, newKey, mime, body, it.Size)
	if e != nil || meta == nil || meta.SizeBytes != it.Size {
		s.invalidateProbe(ctx, b.Target)
		return errStorageUnavailable("目标存储写入失败")
	}
	if sha != "" && meta.SHA256 != "" && sha != meta.SHA256 {
		return errStorageUnavailable("复制内容与原版本不符")
	}
	if e = verifyPolicyCopy(ctx, src, dst, key, newKey, it.Size); e != nil {
		return e
	}
	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		var current string
		e := tx.QueryRow(ctx, s.forUpdate("SELECT object_id FROM nodes WHERE id=? AND owner_id=? AND version=? AND locked=0 AND deleted_at IS NULL"), it.Node, b.Owner, it.Revision).Scan(&current)
		if e == sql.ErrNoRows {
			return versionConflict()
		}
		if e != nil {
			return e
		}
		if ae := CheckDAVLock(ctx, tx, b.Owner, it.Node, false); ae != nil {
			return ae
		}
		// Credit the staged bytes while rechecking limits under the policy lock.
		if e = db.Changed(tx.Exec(ctx, "UPDATE objects SET size_bytes=0 WHERE id=? AND ref_count=0", obj)); e != nil {
			return e
		}
		if ae := s.checkTargetTx(ctx, tx, b.Owner, b.Target, mime, it.Size, "", admin); ae != nil {
			return ae
		}
		if _, e = tx.Exec(ctx, "UPDATE objects SET size_bytes=?,ref_count=1,purge_after=NULL,etag=? WHERE id=?", it.Size, meta.ETag, obj); e != nil {
			return e
		}
		if it.Version > 0 {
			var version string
			if e = tx.QueryRow(ctx, "SELECT id FROM node_versions WHERE node_id=? AND version_no=? AND object_id=?", it.Node, it.Version, it.Source).Scan(&version); e != nil {
				return versionConflict()
			}
		} else if current != it.Source {
			return versionConflict()
		}
		if _, e = tx.Exec(ctx, "UPDATE node_versions SET object_id=? WHERE node_id=? AND object_id=?", obj, it.Node, it.Source); e != nil {
			return e
		}
		if current == it.Source {
			if _, e = tx.Exec(ctx, "UPDATE nodes SET object_id=?,policy_id=? WHERE id=?", obj, b.Target, it.Node); e != nil {
				return e
			}
		}
		if e = db.Changed(tx.Exec(ctx, `UPDATE objects SET ref_count=ref_count-1,purge_after=CASE WHEN ref_count=1 THEN ? ELSE NULL END WHERE id=? AND ref_count>0`, time.Now().UTC().Add(24*time.Hour).Format(time.RFC3339Nano), it.Source)); e != nil {
			return e
		}
		return b.finishItem(ctx, tx, it, it.Node)
	})
	committed = err == nil
	return err
}
