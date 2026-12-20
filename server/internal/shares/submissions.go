package shares

import (
	"context"
	"database/sql"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
)

type submissionItem struct {
	SubmitterName string `json:"submitter_name"`
	ID            string `json:"id"`
	DisplayName   string `json:"display_name"`
	ParentID      string `json:"parent_id"`
	ParentName    string `json:"parent_name"`
	ShareID       string `json:"share_id"`
	CreatedAt     string `json:"created_at"`
	SizeBytes     int64  `json:"size_bytes,string"`
	CanApprove    bool   `json:"can_approve"`
}

type submissionPage struct {
	httpwrap.ListPage
	Items    []submissionItem `json:"items"`
	AllTotal int              `json:"all_total"`
}

func (s *Service) submissions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var result submissionPage
	if q.Has("page") || q.Has("limit") || q.Has("q") || q.Has("share_id") {
		page, ae := httpwrap.ParseListPage(r)
		if ae != nil {
			httpwrap.WriteError(w, r, ae)
			return
		}
		result.ListPage = page
	}
	uid := domain.PrincipalFromContext(r.Context()).UserID
	if err := s.listSubmissions(r.Context(), uid, strings.TrimSpace(q.Get("share_id")), strings.TrimSpace(q.Get("q")), &result); err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	if result.Limit == 0 {
		httpwrap.WriteJSON(w, r, 200, result.Items)
		return
	}
	httpwrap.WriteJSON(w, r, 200, result)
}

const submissionParent = ` LEFT JOIN nodes n ON n.id=d.parent_id AND n.owner_id=d.owner_id
 AND n.kind='folder' AND n.deleted_at IS NULL`
const submissionOrder = " ORDER BY d.created_at DESC,d.id DESC"

func (s *Service) listSubmissions(ctx context.Context, uid, shareID, term string, result *submissionPage) error {
	query := s.database.SQL.QueryContext
	args := []any{uid}
	suffix := submissionOrder
	result.Items = make([]submissionItem, 0, result.Limit)
	if result.Limit > 0 {
		tx, err := s.database.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		query = tx.QueryContext
		from := " FROM share_submissions d"
		match := "1=1"
		var filters []any
		if shareID != "" {
			match += " AND d.share_id=?"
			filters = append(filters, shareID)
		}
		if term != "" {
			from += submissionParent
			parent := s.database.NameMatch()
			file := strings.Replace(parent, "n.display_name", "d.display_name", 1)
			match += " AND (" + file + " OR " + parent + ")"
			pattern := db.ContainsPattern(term)
			filters = append(filters, pattern, pattern)
		}
		count := "SELECT COUNT(*),COUNT(*) FILTER (WHERE " + match + ")" + from + " WHERE d.owner_id=?"
		if err := tx.QueryRowContext(ctx, s.database.Rebind(count), append(filters, uid)...).Scan(&result.AllTotal, &result.Total); err != nil {
			return err
		}
		result.SetTotal(result.Total)
		if result.Total == 0 {
			return nil
		}
		suffix = " AND " + match + submissionOrder + " LIMIT ? OFFSET ?"
		args = append(args, filters...)
		args = append(args, result.Limit, result.Offset())
	}
	// Trace each distinct destination on this page back to its original share.
	// Stopping the link does not invalidate files already in the inbox.
	stmt := `WITH RECURSIVE inbox AS (
 SELECT d.id,d.display_name,d.parent_id,d.share_id,d.created_at,d.object_id,d.submitted_by,n.display_name AS parent_name,
        n.locked,n.parent_id AS next_id,s.node_id AS root_id
 FROM share_submissions d` + submissionParent + `
 LEFT JOIN shares s ON s.id=d.share_id AND s.owner_id=d.owner_id
 WHERE d.owner_id=?` + suffix + `
 ), paths(parent_id,root_id,id,next_id) AS (
 SELECT parent_id,root_id,parent_id,next_id FROM inbox WHERE locked=0 AND root_id IS NOT NULL
 UNION
 SELECT p.parent_id,p.root_id,n.id,n.parent_id FROM paths p JOIN nodes n ON n.id=p.next_id
 WHERE p.id<>p.root_id AND n.owner_id=? AND n.kind='folder' AND n.deleted_at IS NULL
 )
 SELECT d.id,d.display_name,d.parent_id,COALESCE(d.parent_name,''),d.share_id,d.created_at,o.size_bytes,p.id IS NOT NULL,COALESCE(u.name,'')
 FROM inbox d JOIN objects o ON o.id=d.object_id
 LEFT JOIN users u ON u.id=d.submitted_by
 LEFT JOIN paths p ON p.parent_id=d.parent_id AND p.root_id=d.root_id AND p.id=d.root_id` + submissionOrder
	rows, err := query(ctx, s.database.Rebind(stmt), append(args, uid)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item submissionItem
		if err := rows.Scan(&item.ID, &item.DisplayName, &item.ParentID, &item.ParentName, &item.ShareID, &item.CreatedAt, &item.SizeBytes, &item.CanApprove, &item.SubmitterName); err != nil {
			return err
		}
		result.Items = append(result.Items, item)
	}
	return rows.Err()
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

type pendingSubmission struct {
	shareID, parent, object, name, fileType, mediaKind, etag, author string
}

func (s *Service) review(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Approve     *bool  `json:"approve"`
		Conflict    string `json:"conflict"`
		DisplayName string `json:"display_name"`
	}
	if ae := httpwrap.DecodeJSON(r, &body); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if body.Approve == nil {
		httpwrap.WriteError(w, r, errInvalid("请选择审核结果"))
		return
	}
	if body.Conflict != "" && body.Conflict != "keep_both" {
		httpwrap.WriteError(w, r, errInvalid("无效的重名处理方式"))
		return
	}
	if !*body.Approve && (body.Conflict != "" || body.DisplayName != "") {
		httpwrap.WriteError(w, r, errInvalid("拒绝投稿时无需设置文件名"))
		return
	}
	if body.DisplayName != "" {
		if body.Conflict != "" {
			httpwrap.WriteError(w, r, errInvalid("请在指定文件名和保留两者中选择一项"))
			return
		}
		body.DisplayName = norm.NFC.String(strings.TrimSpace(body.DisplayName))
		if !validName(body.DisplayName) {
			httpwrap.WriteError(w, r, errInvalid("文件名无效"))
			return
		}
	}
	ctx := r.Context()
	uid, id := domain.PrincipalFromContext(ctx).UserID, r.PathValue("id")
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		// Only the reviewer who claimed this row may publish or release it.
		// Any failure rolls the claim back along with the rest of the decision.
		var d pendingSubmission
		if err := tx.QueryRow(ctx, `DELETE FROM share_submissions WHERE id=? AND owner_id=?
 RETURNING share_id,parent_id,object_id,display_name,file_type,media_kind,etag,COALESCE(submitted_by,'anonymous')`, id, uid).
			Scan(&d.shareID, &d.parent, &d.object, &d.name, &d.fileType, &d.mediaKind, &d.etag, &d.author); err != nil {
			return err
		}
		now := nowString()
		if *body.Approve {
			if body.DisplayName != "" {
				if !strings.EqualFold(path.Ext(d.name), path.Ext(body.DisplayName)) {
					return errInvalid("请保留原文件扩展名")
				}
				d.name = body.DisplayName
			}
			if err := s.approveSubmission(ctx, tx, uid, id, now, d, body.Conflict == "keep_both"); err != nil {
				return err
			}
			return auditChange(ctx, tx, d.shareID, id, "approve")
		}
		var size int64
		if err := tx.QueryRow(ctx, `UPDATE objects SET ref_count=ref_count-1,
 purge_after=CASE WHEN ref_count=1 THEN ? ELSE NULL END WHERE id=? AND ref_count>0 RETURNING size_bytes`, now, d.object).Scan(&size); err != nil {
			return err
		}
		if err := db.Changed(tx.Exec(ctx, "UPDATE users SET quota_used_bytes=quota_used_bytes-?,updated_at=? WHERE id=?", size, now, uid)); err != nil {
			return err
		}
		return auditChange(ctx, tx, d.shareID, id, "reject")
	})
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	httpwrap.WriteNoContent(w, r)
}

func (s *Service) approveSubmission(ctx context.Context, tx *db.Tx, uid, id, now string, d pendingSubmission, keepBoth bool) error {
	query := `SELECT s.node_id,n.locked FROM shares s JOIN nodes n ON n.owner_id=s.owner_id
 WHERE s.id=? AND s.owner_id=? AND n.id=? AND n.kind='folder' AND n.deleted_at IS NULL`
	if s.database.Dialect == db.DialectPostgres {
		// Match the upload/DAV lock order but allow other reviewers to publish in parallel.
		if _, err := tx.Exec(ctx, "SELECT id FROM users WHERE id=? FOR KEY SHARE", uid); err != nil {
			return err
		}
		query += " FOR SHARE OF n"
	}
	var root string
	var locked bool
	if err := tx.QueryRow(ctx, query, d.shareID, uid, d.parent).Scan(&root, &locked); err != nil {
		return err
	}
	if locked {
		return statusErr(http.StatusLocked, domain.CodePermissionDenied, "目标目录已锁定", false)
	}
	if d.parent != root {
		if _, err := inherit(ctx, tx, uid, root, d.parent, nil, grant{}); err != nil {
			return err
		}
	}
	if ae := files.CheckDAVLock(ctx, tx, uid, d.parent, false); ae != nil {
		return ae
	}
	// Let the active-name index arbitrate concurrent inserts without aborting
	// the PostgreSQL transaction on a collision.
	name := d.name
	for i := 1; ; i++ {
		res, err := tx.Exec(ctx, `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,media_kind,object_id,policy_id,size_bytes,sha256,etag,mime_type,created_at,updated_at)
 SELECT ?,?,?,?,?,?,'file',?,?,o.id,o.policy_id,o.size_bytes,o.sha256,?,o.mime_type,?,? FROM objects o WHERE o.id=?
 ON CONFLICT (owner_id,parent_id,normalized_name) WHERE deleted_at IS NULL DO NOTHING`,
			id, uid, uid, d.parent, name, name, d.fileType, d.mediaKind, d.etag, now, now, d.object)
		if err != nil {
			return err
		}
		if count, err := res.RowsAffected(); err != nil {
			return err
		} else if count == 1 {
			break
		}
		if !keepBoth || i >= 1000 {
			return statusErr(409, domain.CodeNameConflict, "目录中已有同名文件", false)
		}
		ext := path.Ext(d.name)
		base := strings.TrimSuffix(d.name, ext)
		suffix := " (" + strconv.Itoa(i+1) + ")" + ext
		if len(suffix) > 255 {
			return statusErr(409, domain.CodeNameConflict, "请指定更短的文件名", false)
		}
		base = strings.ToValidUTF8(base[:min(len(base), 255-len(suffix))], "")
		name = strings.TrimSpace(base + suffix)
	}
	_, err := tx.Exec(ctx, `INSERT INTO node_versions(id,node_id,version_no,object_id,size_bytes,sha256,etag,author_id,note,created_at)
 SELECT ?,id,1,object_id,size_bytes,sha256,etag,?,'submission',? FROM nodes WHERE id=?`, newID("ver"), d.author, now, id)
	return err
}
