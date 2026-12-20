package files

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) registerVersionRoutes(mux *http.ServeMux) {
	auth, csrf := s.authSvc.RequireAuth, s.authSvc.RequireCSRF
	mux.Handle("GET /api/v1/auth/me/version-usage", auth(httpwrap.Endpoint(200, s.versionUsage)))
	mux.Handle("GET /api/v1/auth/me/space-report", auth(httpwrap.Endpoint(200, s.spaceReport)))
	mux.Handle("GET /api/v1/files/{id}/version-policy", auth(httpwrap.Endpoint(200, s.versionPolicy)))
	mux.Handle("PUT /api/v1/files/{id}/version-policy", auth(csrf(httpwrap.Endpoint(200, s.updateVersionPolicy))))
	mux.Handle("GET /api/v1/files/{id}/versions/{version_id}/download", auth(http.HandlerFunc(s.downloadVersion)))
	mux.Handle("POST /api/v1/files/{id}/versions/{version_id}/restore", auth(csrf(httpwrap.Endpoint(200, s.restoreVersion))))
}

func (s *Service) versionUsage(r *http.Request) (any, error) {
	ctx := r.Context()
	var count, used, trashed int64
	err := s.database.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(h.size_bytes),0),
 COALESCE(SUM(CASE WHEN n.deleted_at IS NOT NULL THEN h.size_bytes ELSE 0 END),0)
 FROM nodes n JOIN file_history h ON n.id=h.node_id WHERE n.owner_id=?`, domain.PrincipalFromContext(ctx).UserID).Scan(&count, &used, &trashed)
	return map[string]any{"history_count": count, "history_bytes": domain.FormatBytesString(used), "trash_history_bytes": domain.FormatBytesString(trashed)}, err
}

func (s *Service) versionPolicy(r *http.Request) (any, error) {
	ctx := r.Context()
	uid, id := domain.PrincipalFromContext(ctx).UserID, r.PathValue("id")
	var keep, count, version int
	var used int64
	err := s.database.QueryRow(ctx, `SELECT version, history_limit,
 (SELECT COUNT(*) FROM file_history WHERE node_id=n.id),
 (SELECT COALESCE(SUM(size_bytes),0) FROM file_history WHERE node_id=n.id)
 FROM nodes n WHERE id=? AND owner_id=? AND deleted_at IS NULL`, id, uid).Scan(&version, &keep, &count, &used)
	if err != nil {
		return nil, err
	}
	locks, err := activeDAVLocks(ctx, s.database, uid, id, false)
	if err != nil {
		return nil, err
	}
	var expires any
	for _, l := range locks {
		expires = l.expiry()
	}
	return map[string]any{"version": version, "history_limit": keep, "history_count": count, "history_bytes": domain.FormatBytesString(used), "dav_locked_until": expires}, nil
}

func versionConflict() *domain.APIError {
	return domain.NewAPIError(412, domain.CodeVersionConflict, "文件版本已变化，请刷新后重试", false)
}

func (s *Service) writableVersionNode(r *http.Request) (*domain.NodeDTO, *domain.APIError) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	n, _, ae := s.loadOwnedNode(ctx, uid, r.PathValue("id"), false)
	if ae != nil {
		return nil, ae
	}
	if n.Kind != "file" {
		return nil, errInvalid("请选择文件")
	}
	match := strings.Trim(r.Header.Get("If-Match"), `"`)
	if match == "" || match != n.ETag && match != strconv.Itoa(n.Version) {
		return nil, versionConflict()
	}
	if n.Locked {
		return nil, fileLocked()
	}
	if ae = CheckDAVLock(ctx, s.database, uid, n.ID, false); ae != nil {
		return nil, ae
	}
	return n, nil
}

func (s *Service) updateVersionPolicy(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	n, ae := s.writableVersionNode(r)
	if ae != nil {
		return nil, ae
	}
	var req struct {
		Keep *int `json:"history_limit"`
	}
	if ae = httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	if req.Keep == nil || *req.Keep < 0 || *req.Keep > 100 {
		return nil, errInvalid("请设置 0 至 100 个历史版本")
	}
	now := nowString()
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var owner string
		if err := tx.QueryRow(ctx, s.forUpdate("SELECT id FROM users WHERE id=? AND status='active'"), uid).Scan(&owner); err != nil {
			return err
		}
		if ae := CheckDAVLock(ctx, tx, uid, n.ID, false); ae != nil {
			return ae
		}
		res, err := tx.Exec(ctx, `UPDATE nodes SET history_limit=?,version=version+1,etag=?,updated_at=?
  WHERE id=? AND owner_id=? AND version=? AND deleted_at IS NULL AND locked=0`, *req.Keep, computeETag(n.ID, n.Version+1, now, n.DisplayName), now, n.ID, uid, n.Version)
		if err != nil {
			return err
		}
		if changed, _ := res.RowsAffected(); changed == 0 {
			return versionConflict()
		}
		released, err := pruneVersions(ctx, tx, n.ID, *req.Keep+1, now)
		if err != nil {
			return err
		}
		if released > 0 {
			if _, err = tx.Exec(ctx, "UPDATE users SET quota_used_bytes=quota_used_bytes-?,updated_at=? WHERE id=?", released, now, uid); err != nil {
				return err
			}
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: uid, Action: "file.version_policy", TargetType: "node", TargetID: n.ID, Details: map[string]any{"history_limit": *req.Keep, "released_bytes": domain.FormatBytesString(released)}})
	})
	if err != nil {
		return nil, err
	}
	return s.versionPolicy(r)
}

// The newest content row counts as the current node even after a metadata-only edit.
const expiredVersions = `node_id=? AND version_no NOT IN (
 SELECT version_no FROM node_versions WHERE node_id=? ORDER BY version_no DESC LIMIT ?
)`

// Keep is the total number of rows to retain, including current content.
func pruneVersions(ctx context.Context, tx *db.Tx, id string, keep int, now string) (int64, error) {
	rows, err := tx.Query(ctx, `DELETE FROM node_versions WHERE `+expiredVersions+` RETURNING COALESCE(object_id,''),size_bytes`, id, id, keep)
	if err != nil {
		return 0, err
	}
	objects := map[string]bool{}
	var released int64
	for rows.Next() {
		var obj string
		var size int64
		if err := rows.Scan(&obj, &size); err != nil {
			rows.Close()
			return 0, err
		}
		released += size
		if obj != "" {
			objects[obj] = true
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()
	// A restore can share the same object across snapshots. The worker sweeps zero-ref objects.
	for obj := range objects {
		if _, err = tx.Exec(ctx, `UPDATE objects SET ref_count=ref_count-1,
  purge_after=CASE WHEN ref_count>1 THEN NULL WHEN purge_after>? THEN purge_after ELSE ? END
  WHERE id=? AND ref_count>0 AND NOT EXISTS (SELECT 1 FROM node_versions WHERE node_id=? AND object_id=?)
  AND NOT EXISTS (SELECT 1 FROM nodes WHERE id=? AND object_id=?)`, now, now, obj, id, obj, id, obj); err != nil {
			return 0, err
		}
	}
	return released, nil
}

// HistoryForPurge returns extra logical bytes and distinct non-current (node,object)
// references to release before cascading a node deletion. The caller owns the current rows.
func HistoryForPurge(ctx context.Context, tx *db.Tx, nodeIDs []string) (int64, map[string]int, error) {
	refs := make(map[string]int)
	if len(nodeIDs) == 0 {
		return 0, refs, nil
	}
	args := make([]any, len(nodeIDs))
	for i, id := range nodeIDs {
		args[i] = id
	}
	rows, err := tx.Query(ctx, `SELECT COALESCE(h.object_id,''),COALESCE(n.object_id,''),SUM(h.size_bytes)
 FROM file_history h JOIN nodes n ON n.id=h.node_id WHERE h.node_id IN (`+placeholders(len(args))+`)
 GROUP BY h.node_id,h.object_id,n.object_id`, args...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var released int64
	for rows.Next() {
		var obj, current string
		var size int64
		if err := rows.Scan(&obj, &current, &size); err != nil {
			return 0, nil, err
		}
		released += size
		if obj != "" && obj != current {
			refs[obj]++
		}
	}
	return released, refs, rows.Err()
}

type versionObject struct {
	id, policy, key, mime, sha, name, etag string
	number                                 int
	size                                   int64
}

func (s *Service) loadVersion(r *http.Request, historyOnly bool) (*versionObject, *domain.APIError) {
	ctx := r.Context()
	q := `SELECT o.id,o.policy_id,o.storage_key,o.mime_type,v.sha256,n.display_name,v.etag,v.version_no,v.size_bytes
 FROM nodes n JOIN node_versions v ON v.node_id=n.id JOIN objects o ON o.id=v.object_id
 WHERE n.id=? AND n.owner_id=? AND n.kind='file' AND n.deleted_at IS NULL AND v.id=?`
	if historyOnly {
		q += " AND EXISTS (SELECT 1 FROM node_versions newer WHERE newer.node_id=n.id AND newer.version_no>v.version_no)"
	}
	var v versionObject
	err := s.database.QueryRow(ctx, q, r.PathValue("id"), domain.PrincipalFromContext(ctx).UserID, r.PathValue("version_id")).Scan(&v.id, &v.policy, &v.key, &v.mime, &v.sha, &v.name, &v.etag, &v.number, &v.size)
	if err == sql.ErrNoRows {
		return nil, errNotFound()
	}
	if err != nil {
		return nil, statusErr(500, domain.CodeInternalError, "读取历史版本失败", true)
	}
	return &v, nil
}

func (s *Service) restoreVersion(r *http.Request) (any, error) {
	n, ae := s.writableVersionNode(r)
	if ae != nil {
		return nil, ae
	}
	v, ae := s.loadVersion(r, true)
	if ae != nil {
		return nil, ae
	}
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	_, err := s.StoreStream(ctx, StreamWrite{User: uid, Parent: n.ParentID, Name: n.DisplayName, Policy: n.PolicyID, Existing: n, Mime: v.mime, Size: v.size, Source: "restore_version", restore: v}, nil)
	if err != nil {
		return nil, err
	}
	updated, _, ae := s.loadOwnedNode(ctx, uid, n.ID, false)
	if ae != nil {
		return nil, ae
	}
	return updated, nil
}

func (s *Service) downloadVersion(w http.ResponseWriter, r *http.Request) {
	if !s.downloads(w, r) {
		return
	}
	v, ae := s.loadVersion(r, false)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	d, ae := domain.DriverForIO(r.Context(), s.storageReg, v.policy)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	start, end, partial, invalid := parseRangeHeader(r.Header.Get("Range"), v.size)
	if invalid || partial && v.size == 0 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", v.size))
		httpwrap.WriteError(w, r, statusErr(416, domain.CodeInvalidArgument, "请求范围无效", false))
		return
	}
	length := end - start + 1
	rc, _, err := d.OpenRange(r.Context(), v.key, start, length)
	if err != nil || rc == nil {
		httpwrap.WriteError(w, r, errStorageUnavailable("读取历史版本失败"))
		return
	}
	defer rc.Close()
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", v.mime)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": v.name}))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Cache-Control", "private, no-store")
	if v.etag != "" {
		w.Header().Set("ETag", strconv.Quote(strings.Trim(v.etag, `"`)))
	}
	if partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, v.size))
		w.WriteHeader(http.StatusPartialContent)
	}
	if r.Method != "HEAD" && length > 0 {
		_, _ = io.CopyN(httpwrap.ThrottleDownload(r, s.database, domain.PrincipalFromContext(r.Context()).UserID, w), rc, length)
	}
}
