package shares

import (
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) submissions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	items, e := db.Project(ctx, s.database, `SELECT d.id,d.display_name,d.created_at,d.share_id,o.size_bytes,COALESCE(n.display_name,'') AS parent_name
 FROM share_submissions d JOIN objects o ON d.object_id=o.id LEFT JOIN nodes n ON n.id=d.parent_id AND n.deleted_at IS NULL
 WHERE d.owner_id=? ORDER BY d.created_at DESC`, domain.PrincipalFromContext(ctx).UserID)
	if e != nil {
		httpwrap.WriteError(w, r, asError(e))
		return
	}
	httpwrap.WriteJSON(w, r, 200, items)
}

func (s *Service) downloadSubmission(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	if !st.DownloadEnabled {
		httpwrap.WriteError(w, r, errForbidden("下载已关闭"))
		return
	}
	var name, key, policy string
	var size int64
	err = s.database.QueryRow(ctx, `SELECT d.display_name,o.storage_key,o.policy_id,o.size_bytes FROM share_submissions d
 JOIN objects o ON o.id=d.object_id WHERE d.id=? AND d.owner_id=?`, r.PathValue("id"), uid).Scan(&name, &key, &policy, &size)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	driver, ae := domain.DriverForIO(ctx, s.storageReg, policy)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	rc, _, err := driver.OpenRange(ctx, key, 0, size)
	if err != nil || rc == nil {
		httpwrap.WriteError(w, r, statusErr(503, domain.CodeStorageUnavailable, "读取投稿失败", true))
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.Copy(httpwrap.ThrottleDownload(r, s.database, uid, w), io.LimitReader(rc, size))
}

func (s *Service) review(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Approve *bool `json:"approve"`
	}
	if ae := httpwrap.DecodeJSON(r, &body); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if body.Approve == nil {
		httpwrap.WriteError(w, r, errInvalid("请选择审核结果"))
		return
	}
	ctx := r.Context()
	uid, id := domain.PrincipalFromContext(ctx).UserID, r.PathValue("id")
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var obj, parent, shareID string
		var size int64
		if e := tx.QueryRow(ctx, `SELECT d.share_id,d.parent_id,d.object_id,o.size_bytes FROM share_submissions d JOIN objects o ON d.object_id=o.id
  WHERE d.id=? AND d.owner_id=?`, id, uid).Scan(&shareID, &parent, &obj, &size); e != nil {
			return e
		}
		action := "reject"
		now := nowString()
		if *body.Approve {
			action = "approve"
			var root string
			if e := tx.QueryRow(ctx, "SELECT node_id FROM shares WHERE id=? AND owner_id=?", shareID, uid).Scan(&root); e != nil {
				return e
			}
			if _, e := inherit(ctx, tx, uid, root, parent, nil, grant{}); e != nil {
				return e
			}
			if ae := files.CheckDAVLock(ctx, tx, uid, parent, false); ae != nil {
				return ae
			}
			if e := db.Changed(tx.Exec(ctx, `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,media_kind,object_id,policy_id,size_bytes,sha256,etag,mime_type,created_at,updated_at)
    SELECT d.id,d.owner_id,d.owner_id,d.parent_id,d.display_name,d.display_name,'file',d.file_type,d.media_kind,d.object_id,o.policy_id,o.size_bytes,o.sha256,d.etag,o.mime_type,?,?
    FROM share_submissions d JOIN objects o ON o.id=d.object_id JOIN nodes n ON n.id=d.parent_id
    WHERE d.id=? AND d.owner_id=? AND n.deleted_at IS NULL AND n.locked=0`, now, now, id, uid)); e != nil {
				if strings.Contains(strings.ToLower(e.Error()), "unique") {
					return statusErr(409, domain.CodeNameConflict, "目录中已有同名文件", false)
				}
				return e
			}
			if _, e := tx.Exec(ctx, `INSERT INTO node_versions(id,node_id,version_no,object_id,size_bytes,sha256,etag,author_id,note,created_at)
   SELECT ?,id,1,object_id,size_bytes,sha256,etag,'anonymous','submission',? FROM nodes WHERE id=?`, newID("ver"), now, id); e != nil {
				return e
			}
		} else {
			if _, e := tx.Exec(ctx, "UPDATE objects SET ref_count=0,purge_after=? WHERE id=?", now, obj); e != nil {
				return e
			}
			if _, e := tx.Exec(ctx, "UPDATE users SET quota_used_bytes=quota_used_bytes-?,updated_at=? WHERE id=?", size, now, uid); e != nil {
				return e
			}
		}
		if e := db.Changed(tx.Exec(ctx, "DELETE FROM share_submissions WHERE id=? AND owner_id=?", id, uid)); e != nil {
			return e
		}
		return auditChange(ctx, tx, shareID, id, action)
	})
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	httpwrap.WriteNoContent(w, r)
}
