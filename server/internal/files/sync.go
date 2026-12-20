package files

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) registerSync(mux *http.ServeMux) {
	secure := func(f http.HandlerFunc) http.Handler {
		return s.authSvc.RequireAuth(s.authSvc.RequireCSRF(f))
	}
	mux.Handle("GET /api/v1/sync/changes", secure(httpwrap.Endpoint(200, s.syncChanges)))
	mux.Handle("POST /api/v1/sync/files", secure(httpwrap.Endpoint(201, s.syncWrite)))
	mux.Handle("PUT /api/v1/sync/files/{id}", secure(httpwrap.Endpoint(200, s.syncWrite)))
	mux.Handle("GET /api/v1/sync/files/{id}", secure(s.syncDownload))
	mux.Handle("DELETE /api/v1/sync/files/{id}", secure(httpwrap.Endpoint(204, s.syncTrash)))
}

type syncItem struct {
	ID          string `json:"id"`
	ParentID    string `json:"parent_id,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Version     int    `json:"version,omitempty"`
	ContentID   string `json:"content_id,omitempty"`
	Size        int64  `json:"size_bytes,string"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	Locked      bool   `json:"locked"`
	Removed     bool   `json:"removed"`
}

const syncScope = "sync/changes/v1"
const syncSelect = `SELECT c.seq,c.node_id,COALESCE(n.parent_id,''),COALESCE(n.display_name,''),
 COALESCE(n.kind,''),COALESCE(n.version,0),COALESCE(n.object_id,''),
 COALESCE(n.size_bytes,0),COALESCE(n.updated_at,''),COALESCE(n.locked,0)
 FROM sync_changes c LEFT JOIN nodes n ON n.id=c.node_id AND n.owner_id=c.owner_id AND n.deleted_at IS NULL
 WHERE c.owner_id=?`

func (n *syncItem) scan(sc rowScanner, seq *int) error {
	var locked int
	err := sc.Scan(seq, &n.ID, &n.ParentID, &n.DisplayName, &n.Kind, &n.Version, &n.ContentID, &n.Size, &n.UpdatedAt, &locked)
	n.Locked = locked != 0
	n.Removed = n.Kind == ""
	return err
}

func (s *Service) syncChanges(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	cursor, ae := httpwrap.DecodeCursor(s.cursorSecret(), r.URL.Query().Get("cursor"), p.UserID, syncScope)
	if ae != nil {
		return nil, ae
	}
	const limit = 500
	rows, err := s.database.Query(ctx, syncSelect+" AND c.seq>? ORDER BY c.seq LIMIT ?", p.UserID, cursor, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]syncItem, 0)
	more := false
	for rows.Next() {
		if len(items) == limit {
			more = true
			break
		}
		var n syncItem
		if err := n.scan(rows, &cursor); err != nil {
			return nil, err
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{"user_id": p.UserID, "writable": p.TokenScope != "read", "items": items, "has_more": more,
		"cursor": httpwrap.EncodeCursor(s.cursorSecret(), p.UserID, syncScope, cursor)}, nil
}

func syncPrecondition() *domain.APIError {
	return domain.NewAPIError(412, domain.CodeVersionConflict, "云端内容有变更，请重新同步", false)
}

func (s *Service) syncWrite(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		return nil, err
	}
	in := StreamWrite{User: uid, Source: "sync", Size: r.ContentLength, Max: st.MaxUploadBytes}
	if r.Method == "PUT" {
		n, _, ae := s.loadOwnedNode(ctx, uid, r.PathValue("id"), false)
		if ae != nil {
			return nil, ae
		}
		if strings.Trim(r.Header.Get("If-Match"), `"`) != strconv.Itoa(n.Version) {
			return nil, syncPrecondition()
		}
		in.Parent, in.Name, in.Policy, in.Mime, in.Existing = n.ParentID, n.DisplayName, n.PolicyID, n.MimeType, n
	} else {
		in.Parent = r.URL.Query().Get("parent_id")
		in.Name = r.URL.Query().Get("display_name")
	}
	var saved syncItem
	in.Finish = func(tx *db.Tx, id string) error {
		var seq int
		return saved.scan(tx.QueryRow(ctx, syncSelect+" AND c.node_id=?", uid, id), &seq)
	}
	_, err = s.StoreStream(ctx, in, r.Body)
	return saved, err
}

// Bind every recall to one object, even if a new version is saved while the
// placeholder is offline. Metadata-only edits do not invalidate cached bytes.
func (s *Service) syncDownload(w http.ResponseWriter, r *http.Request) {
	if !s.downloads(w, r) {
		return
	}
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	var policy, key, content string
	var size int64
	err := s.database.QueryRow(ctx, `SELECT o.policy_id,o.storage_key,o.id,o.size_bytes
 FROM nodes n JOIN objects o ON o.id=n.object_id WHERE n.owner_id=? AND n.id=? AND n.deleted_at IS NULL`,
		uid, r.PathValue("id")).Scan(&policy, &key, &content, &size)
	if err == sql.ErrNoRows {
		httpwrap.WriteError(w, r, errNotFound())
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	if content != r.URL.Query().Get("content_id") {
		httpwrap.WriteError(w, r, syncPrecondition())
		return
	}
	driver, ae := domain.DriverForIO(ctx, s.storageReg, policy)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	rc, _, err := driver.OpenRange(ctx, key, 0, size)
	if err != nil || rc == nil {
		httpwrap.WriteError(w, r, errStorageUnavailable("读取存储对象失败"))
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	if r.Method != "HEAD" {
		_, _ = io.CopyN(httpwrap.ThrottleDownload(r, s.database, uid, w), rc, size)
	}
}

func (s *Service) syncTrash(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	uid, id := p.UserID, r.PathValue("id")
	cursor, ae := httpwrap.DecodeCursor(s.cursorSecret(), r.URL.Query().Get("cursor"), uid, syncScope)
	if ae != nil {
		return nil, ae
	}
	now := time.Now().UTC()
	purge := now.AddDate(0, 0, s.retentionDays(ctx, uid)).Format(time.RFC3339Nano)
	stamp := now.Format(time.RFC3339Nano)
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		if ae := CheckDAVLock(ctx, tx, uid, id, true); ae != nil {
			return ae
		}
		ids, e := s.syncTrashIDs(ctx, tx, uid, id, cursor, strings.Trim(r.Header.Get("If-Match"), `"`))
		if e != nil {
			return e
		}
		var parent, name string
		if e = tx.QueryRow(ctx, "SELECT parent_id, display_name FROM nodes WHERE id=? AND owner_id=?", id, uid).Scan(&parent, &name); e != nil {
			return e
		}
		if ae := CheckDAVLock(ctx, tx, uid, parent, false); ae != nil {
			return ae
		}
		ph := placeholders(len(ids))
		if _, e = tx.Exec(ctx, `UPDATE nodes SET deleted_at=?,purge_at=?,original_parent_id=parent_id,deleted_root_id=?
    WHERE owner_id=? AND deleted_at IS NULL AND id IN (`+ph+")", append([]any{stamp, purge, id, uid}, ids...)...); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `UPDATE shares SET revoked_at=?,updated_at=? WHERE revoked_at IS NULL AND node_id IN (`+ph+")",
			append([]any{stamp, stamp}, ids...)...); e != nil {
			return e
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: uid, ActorRole: p.Role, Action: "file.trash", TargetType: "node", TargetID: id,
			Details: map[string]any{"source": "sync", "subtree_count": len(ids), "purge_at": purge, "display_name": name, "original_parent_id": parent, "deleted_at": stamp}})
	})
	return nil, err
}

// A folder's own version does not change when a child is edited.
func (s *Service) syncTrashIDs(ctx context.Context, tx *db.Tx, uid, id string, cursor int, match string) ([]any, error) {
	rows, err := tx.Query(ctx, s.forUpdate(`WITH RECURSIVE sub(id) AS (
  SELECT id FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL
  UNION ALL SELECT n.id FROM nodes n JOIN sub ON n.parent_id=sub.id WHERE n.owner_id=? AND n.deleted_at IS NULL
 ) SELECT n.id,n.version,n.locked,c.seq FROM nodes n JOIN sync_changes c ON c.node_id=n.id AND c.owner_id=n.owner_id
 WHERE n.id IN (SELECT id FROM sub) AND n.deleted_at IS NULL`), id, uid, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []any
	for rows.Next() {
		var node string
		var v, locked, seq int
		if err := rows.Scan(&node, &v, &locked, &seq); err != nil {
			return nil, err
		}
		if locked != 0 {
			return nil, fileLocked()
		}
		if seq > cursor || node == id && strconv.Itoa(v) != match {
			return nil, syncPrecondition()
		}
		ids = append(ids, node)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errNotFound()
	}
	return ids, nil
}
