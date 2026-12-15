package trash

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// Service implements trash listing, restore, purge and empty endpoints.
type Service struct {
	database   *db.DB
	cfg        *config.Config
	authSvc    domain.AuthService
	storageReg domain.StorageRegistry
	jobs       domain.JobEnqueuer
}

func NewService(database *db.DB, cfg *config.Config, authSvc domain.AuthService, storageReg domain.StorageRegistry, jobs domain.JobEnqueuer) *Service {
	return &Service{database: database, cfg: cfg, authSvc: authSvc, storageReg: storageReg, jobs: jobs}
}

func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	auth := s.authSvc.RequireAuth
	csrf := s.authSvc.RequireCSRF
	mux.Handle("GET /api/v1/trash", auth(http.HandlerFunc(s.handleListTrash)))
	mux.Handle("POST /api/v1/trash/{id}/restore", auth(csrf(http.HandlerFunc(s.handleRestoreTrash))))
	mux.Handle("DELETE /api/v1/trash/{id}", auth(csrf(http.HandlerFunc(s.handlePurgeTrash))))
	mux.Handle("DELETE /api/v1/trash", auth(csrf(http.HandlerFunc(s.handleEmptyTrash))))
}

// TrashItemDTO flattens NodeDTO plus retention/subtree metadata.
type TrashItemDTO struct {
	domain.NodeDTO
	SubtreeCount     int    `json:"subtree_count"`
	SubtreeBytes     string `json:"subtree_bytes"`
	RetentionDays    int    `json:"retention_days"`
	OriginalParentID string `json:"original_parent_id"`
}

const nodeSelectColumns = `n.id, n.parent_id, n.display_name, n.kind, n.file_type, n.media_kind,
	n.version, n.policy_id, COALESCE((SELECT sp.label FROM storage_policies sp WHERE sp.id = n.policy_id), '') AS policy_name,
	n.size_bytes, n.sha256, n.etag, n.mime_type, n.tags_json, n.custom_meta_json,
	n.starred, n.locked, n.folder_color, n.folder_emoji, n.original_parent_id,
	n.deleted_at, n.purge_at, n.created_at, n.updated_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanNode(sc rowScanner) (*domain.NodeDTO, string, error) {
	var n domain.NodeDTO
	var tagsJSON, metaJSON string
	var starred, locked int
	var deletedAt, purgeAt sql.NullString
	var originalParentID string
	var size int64
	err := sc.Scan(
		&n.ID, &n.ParentID, &n.DisplayName, &n.Kind, &n.FileType, &n.MediaKind,
		&n.Version, &n.PolicyID, &n.PolicyName,
		&size, &n.SHA256, &n.ETag, &n.MimeType, &tagsJSON, &metaJSON,
		&starred, &locked, &n.FolderColor, &n.FolderEmoji, &originalParentID,
		&deletedAt, &purgeAt, &n.CreatedAt, &n.UpdatedAt,
	)
	if err != nil {
		return nil, "", err
	}
	n.SizeBytes = domain.FormatBytesString(size)
	n.Tags = []string{}
	if strings.TrimSpace(tagsJSON) != "" {
		_ = json.Unmarshal([]byte(tagsJSON), &n.Tags)
	}
	if n.Tags == nil {
		n.Tags = []string{}
	}
	n.CustomMeta = map[string]string{}
	if strings.TrimSpace(metaJSON) != "" {
		_ = json.Unmarshal([]byte(metaJSON), &n.CustomMeta)
	}
	if n.CustomMeta == nil {
		n.CustomMeta = map[string]string{}
	}
	n.Starred = starred != 0
	n.Locked = locked != 0
	if deletedAt.Valid {
		v := deletedAt.String
		n.DeletedAt = &v
	}
	if purgeAt.Valid {
		v := purgeAt.String
		n.PurgeAt = &v
	}
	return &n, originalParentID, nil
}

func errNotFound() *domain.APIError {
	return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "资源不存在或无权访问", false)
}

func errInvalid(msg string) *domain.APIError {
	return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, msg, false)
}

func errConflict(msg string) *domain.APIError {
	return domain.NewAPIError(http.StatusConflict, domain.CodeNameConflict, msg, false)
}

func statusErr(status int, code, msg string, retryable bool) *domain.APIError {
	return domain.NewAPIError(status, code, msg, retryable)
}

func newID(prefix string) string {
	return prefix + "-" + uuid.NewString()
}

func nowString() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "?"
	}
	return strings.Join(parts, ",")
}

func (s *Service) retentionDays(ctx context.Context, ownerID string) int {
	var days int
	err := s.database.QueryRow(ctx, `
		SELECT g.trash_retention_days FROM users u JOIN groups g ON g.id = u.group_id WHERE u.id = ?
	`, ownerID).Scan(&days)
	if err == nil && days >= 0 {
		return days
	}
	if s.cfg != nil && s.cfg.TrashRetentionDays >= 0 {
		return s.cfg.TrashRetentionDays
	}
	return 30
}

func (s *Service) loadOwnedNode(ctx context.Context, ownerID, nodeID string, onlyDeleted bool) (*domain.NodeDTO, string, *domain.APIError) {
	q := `SELECT ` + nodeSelectColumns + ` FROM nodes n WHERE n.id = ? AND n.owner_id = ?`
	if onlyDeleted {
		q += ` AND n.deleted_at IS NOT NULL`
	} else {
		q += ` AND n.deleted_at IS NULL`
	}
	node, orig, err := scanNode(s.database.QueryRow(ctx, q, nodeID, ownerID))
	if err == sql.ErrNoRows {
		return nil, "", errNotFound()
	}
	if err != nil {
		return nil, "", statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询节点失败", true)
	}
	return node, orig, nil
}

func (s *Service) recordAudit(r *http.Request, p *domain.Principal, action, targetID string, details map[string]any) {
	if s.database == nil || p == nil {
		return
	}
	s.database.RecordAudit(r.Context(), domain.AuditEventDTO{
		Level:      "info",
		Service:    "api",
		Action:     action,
		ActorID:    p.UserID,
		ActorRole:  p.Role,
		TargetType: "node",
		TargetID:   targetID,
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		Details:    details,
	})
}

func (s *Service) handleListTrash(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	retention := s.retentionDays(r.Context(), p.UserID)
	rows, err := s.database.Query(r.Context(), `
		SELECT `+nodeSelectColumns+`
		FROM nodes n
		WHERE n.owner_id = ? AND n.deleted_at IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM nodes p WHERE p.id = n.parent_id AND p.deleted_at IS NOT NULL)
		ORDER BY n.deleted_at DESC, n.id DESC
	`, p.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询回收站失败", true))
		return
	}
	type rawItem struct {
		node *domain.NodeDTO
		orig string
	}
	var raws []rawItem
	for rows.Next() {
		node, orig, err := scanNode(rows)
		if err != nil {
			rows.Close()
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析回收站项失败", true))
			return
		}
		raws = append(raws, rawItem{node: node, orig: orig})
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取回收站失败", true))
		return
	}
	items := make([]TrashItemDTO, 0, len(raws))
	for _, raw := range raws {
		var count int64
		var bytes int64
		if err := s.database.QueryRow(r.Context(), `
			WITH RECURSIVE sub(id, kind, size_bytes) AS (
				SELECT id, kind, size_bytes FROM nodes WHERE id = ? AND owner_id = ?
				UNION ALL
				SELECT n.id, n.kind, n.size_bytes FROM nodes n JOIN sub ON n.parent_id = sub.id
				WHERE n.owner_id = ? AND n.deleted_at IS NOT NULL
			)
			SELECT COUNT(*), COALESCE(SUM(CASE WHEN kind = 'file' THEN size_bytes ELSE 0 END), 0) FROM sub
		`, raw.node.ID, p.UserID, p.UserID).Scan(&count, &bytes); err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "统计回收站项失败", true))
			return
		}
		items = append(items, TrashItemDTO{
			NodeDTO:          *raw.node,
			SubtreeCount:     int(count),
			SubtreeBytes:     domain.FormatBytesString(bytes),
			RetentionDays:    retention,
			OriginalParentID: raw.orig,
		})
	}
	total := int64(len(items))
	httpwrap.WriteList(w, r, http.StatusOK, items, domain.PageMeta{Total: &total})
}

func decodeOptionalJSON(r *http.Request, dst any) *domain.APIError {
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		return errInvalid("请求体读取失败")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errInvalid("请求体格式无效: " + err.Error())
	}
	return nil
}

func (s *Service) activeParentExists(ctx context.Context, ownerID, parentID string) bool {
	if parentID == "" || parentID == "root" {
		return true
	}
	var kind string
	err := s.database.QueryRow(ctx, `
		SELECT kind FROM nodes WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
	`, parentID, ownerID).Scan(&kind)
	return err == nil && kind == "folder"
}

func (s *Service) nameConflict(ctx context.Context, ownerID, parentID, normalizedName, excludeID string) (bool, error) {
	q := `SELECT COUNT(*) FROM nodes WHERE owner_id = ? AND parent_id = ? AND normalized_name = ? AND deleted_at IS NULL`
	args := []any{ownerID, parentID, normalizedName}
	if excludeID != "" {
		q += ` AND id <> ?`
		args = append(args, excludeID)
	}
	var count int
	if err := s.database.QueryRow(ctx, q, args...).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Service) deletedSubtreeIDs(ctx context.Context, ownerID, rootID string) ([]string, error) {
	rows, err := s.database.Query(ctx, `
		WITH RECURSIVE sub(id) AS (
			SELECT id FROM nodes WHERE id = ? AND owner_id = ? AND deleted_at IS NOT NULL
			UNION ALL
			SELECT n.id FROM nodes n JOIN sub ON n.parent_id = sub.id
			WHERE n.owner_id = ? AND n.deleted_at IS NOT NULL AND (n.deleted_root_id = ? OR n.deleted_root_id = '')
		)
		SELECT id FROM sub
	`, rootID, ownerID, ownerID, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) handleRestoreTrash(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	node, orig, apiErr := s.loadOwnedNode(r.Context(), p.UserID, id, true)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	var req struct {
		TargetParentID string `json:"target_parent_id"`
		AutoRename     bool   `json:"auto_rename"`
		FallbackRoot   bool   `json:"fallback_root"`
	}
	if apiErr := decodeOptionalJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	var targetParent string
	if strings.TrimSpace(req.TargetParentID) != "" {
		targetParent = strings.TrimSpace(req.TargetParentID)
		if !s.activeParentExists(r.Context(), p.UserID, targetParent) {
			httpwrap.WriteError(w, r, errNotFound())
			return
		}
		if targetParent == "" {
			targetParent = "root"
		}
	} else {
		original := orig
		if strings.TrimSpace(original) == "" {
			original = node.ParentID
		}
		if s.activeParentExists(r.Context(), p.UserID, original) {
			targetParent = original
			if targetParent == "" {
				targetParent = "root"
			}
		} else if req.FallbackRoot {
			targetParent = "root"
		} else {
			ae := domain.NewAPIError(http.StatusConflict, domain.CodeResourceNotFound, "原目录已不存在，请指定目标目录", false)
			ae.Params = map[string]any{"missing_parent": true}
			httpwrap.WriteError(w, r, ae)
			return
		}
	}
	displayName := node.DisplayName
	normName := norm.NFC.String(strings.TrimSpace(displayName))
	conflict, err := s.nameConflict(r.Context(), p.UserID, targetParent, normName, id)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true))
		return
	}
	if conflict {
		if !req.AutoRename {
			httpwrap.WriteError(w, r, errConflict("目标目录下已存在同名项目"))
			return
		}
		base := node.DisplayName
		candidate := base + " (恢复)"
		for i := 0; i < 1000; i++ {
			normName = norm.NFC.String(strings.TrimSpace(candidate))
			conflict, err = s.nameConflict(r.Context(), p.UserID, targetParent, normName, id)
			if err != nil {
				httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true))
				return
			}
			if !conflict {
				break
			}
			candidate = fmt.Sprintf("%s (恢复 %d)", base, i+2)
		}
		displayName = candidate
	}
	ids, err := s.deletedSubtreeIDs(r.Context(), p.UserID, id)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询回收站子树失败", true))
		return
	}
	newVersion := node.Version + 1
	now := nowString()
	etagSum := sha256Hex(fmt.Sprintf("%s|%d|%s|%s", node.ID, newVersion, now, displayName))
	err = s.database.WithTx(r.Context(), func(tx *db.Tx) error {
		if _, err := tx.Exec(r.Context(), `
			UPDATE nodes SET parent_id = ?, display_name = ?, normalized_name = ?, version = ?, etag = ?,
				deleted_at = NULL, purge_at = NULL, original_parent_id = '', deleted_root_id = '', updated_at = ?
			WHERE id = ? AND owner_id = ? AND deleted_at IS NOT NULL
		`, targetParent, displayName, normName, newVersion, etagSum, now, id, p.UserID); err != nil {
			return err
		}
		var descIDs []string
		for _, subID := range ids {
			if subID != id {
				descIDs = append(descIDs, subID)
			}
		}
		if len(descIDs) > 0 {
			args := make([]any, 0, len(descIDs)+2)
			args = append(args, now, p.UserID)
			for _, subID := range descIDs {
				args = append(args, subID)
			}
			if _, err := tx.Exec(r.Context(), `
				UPDATE nodes SET deleted_at = NULL, purge_at = NULL, deleted_root_id = '', updated_at = ?
				WHERE owner_id = ? AND id IN (`+placeholders(len(descIDs))+`)
			`, args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "还原失败", true))
		return
	}
	restored, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, id, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r, p, "trash.restore", id, map[string]any{
		"target_parent_id": targetParent, "subtree_count": len(ids), "auto_renamed": displayName != node.DisplayName,
	})
	httpwrap.WriteJSON(w, r, http.StatusOK, restored)
}

type objectCleanup struct {
	ObjectID   string
	PolicyID   string
	StorageKey string
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// purgeDeletedNodes removes the deleted subtree rooted at rootID (or all trashed nodes when all is true).
func (s *Service) purgeNodes(ctx context.Context, r *http.Request, p *domain.Principal, rootID string, all bool, action string) *domain.APIError {
	type nodeRow struct {
		ID       string
		Kind     string
		Size     int64
		ObjectID string
	}
	type objectRef struct {
		ObjectID   string
		PolicyID   string
		StorageKey string
	}
	now := nowString()
	var ids []string
	var totalBytes int64
	var zeroRefObjectIDs []string
	var zeroRefObjects []objectRef
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var rows *sql.Rows
		var err error
		if all {
			rows, err = tx.Query(ctx, `
				SELECT id, kind, size_bytes, COALESCE(object_id, '') FROM nodes
				WHERE owner_id = ? AND deleted_at IS NOT NULL
			`, p.UserID)
		} else {
			rows, err = tx.Query(ctx, `
				WITH RECURSIVE sub(id) AS (
					SELECT id FROM nodes WHERE id = ? AND owner_id = ? AND deleted_at IS NOT NULL
					UNION ALL
					SELECT n.id FROM nodes n JOIN sub ON n.parent_id = sub.id
					WHERE n.owner_id = ? AND n.deleted_at IS NOT NULL AND (n.deleted_root_id = ? OR n.deleted_root_id = '')
				)
				SELECT n.id, n.kind, n.size_bytes, COALESCE(n.object_id, '')
				FROM nodes n WHERE n.owner_id = ? AND n.deleted_at IS NOT NULL AND n.id IN (SELECT id FROM sub)
			`, rootID, p.UserID, p.UserID, rootID, p.UserID)
		}
		if err != nil {
			return err
		}
		var nodes []nodeRow
		for rows.Next() {
			var nr nodeRow
			if err := rows.Scan(&nr.ID, &nr.Kind, &nr.Size, &nr.ObjectID); err != nil {
				rows.Close()
				return err
			}
			nodes = append(nodes, nr)
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			return rowsErr
		}
		if len(nodes) == 0 {
			if all {
				return nil
			}
			return errNotFound()
		}
		objCounts := make(map[string]int)
		for _, nr := range nodes {
			ids = append(ids, nr.ID)
			if nr.Kind == "file" {
				totalBytes += nr.Size
			}
			if nr.ObjectID != "" {
				objCounts[nr.ObjectID]++
			}
		}
		deleteArgs := make([]any, 0, len(ids)+1)
		deleteArgs = append(deleteArgs, p.UserID)
		for _, id := range ids {
			deleteArgs = append(deleteArgs, id)
		}
		res, err := tx.Exec(ctx, `
			DELETE FROM nodes WHERE owner_id = ? AND deleted_at IS NOT NULL AND id IN (`+placeholders(len(ids))+`)
		`, deleteArgs...)
		if err != nil {
			return err
		}
		if affected, _ := res.RowsAffected(); int(affected) != len(ids) {
			return domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "回收站状态已变化，请重试", false)
		}
		for objID, dec := range objCounts {
			var refCount int
			err := tx.QueryRow(ctx, `SELECT ref_count FROM objects WHERE id = ?`, objID).Scan(&refCount)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
			remaining := refCount - dec
			if remaining < 0 {
				remaining = 0
			}
			if _, err := tx.Exec(ctx, `
				UPDATE objects SET
					ref_count = CASE WHEN ref_count > ? THEN ref_count - ? ELSE 0 END,
					purge_after = ?
				WHERE id = ?
			`, dec, dec, now, objID); err != nil {
				return err
			}
			if remaining <= 0 {
				zeroRefObjectIDs = append(zeroRefObjectIDs, objID)
				if s.jobs == nil {
					var policyID, storageKey string
					if err := tx.QueryRow(ctx, `SELECT policy_id, storage_key FROM objects WHERE id = ?`, objID).Scan(&policyID, &storageKey); err == nil {
						zeroRefObjects = append(zeroRefObjects, objectRef{ObjectID: objID, PolicyID: policyID, StorageKey: storageKey})
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		if ae, ok := err.(*domain.APIError); ok {
			return ae
		}
		return statusErr(http.StatusInternalServerError, domain.CodeInternalError, "彻底删除失败", true)
	}
	if len(ids) == 0 {
		return nil
	}
	if apiErr := s.authSvc.AdjustUsedQuota(ctx, p.UserID, -totalBytes); apiErr != nil {
		return apiErr
	}
	if s.jobs != nil {
		if len(zeroRefObjectIDs) > 0 {
			_, _ = s.jobs.Enqueue(ctx, p.UserID, "purge_objects", map[string]any{"object_ids": zeroRefObjectIDs}, httpwrap.RequestID(ctx))
		}
	} else {
		for _, obj := range zeroRefObjects {
			driver, _, apiErr := s.storageReg.DriverForPolicy(ctx, obj.PolicyID)
			if apiErr != nil {
				return apiErr
			}
			if driver == nil {
				return statusErr(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "存储驱动不可用", true)
			}
			if err := driver.DeleteObject(ctx, obj.StorageKey); err != nil {
				return statusErr(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "清理存储对象失败", true)
			}
			if _, err := s.database.Exec(ctx, `DELETE FROM objects WHERE id = ? AND ref_count <= 0`, obj.ObjectID); err != nil {
				return statusErr(http.StatusInternalServerError, domain.CodeInternalError, "删除对象记录失败", true)
			}
		}
	}
	s.recordAudit(r, p, action, rootID, map[string]any{
		"node_count": len(ids), "released_bytes": totalBytes, "purged_objects": len(zeroRefObjectIDs),
	})
	return nil
}

func (s *Service) handlePurgeTrash(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	if _, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, id, true); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.purgeNodes(r.Context(), r, p, id, false, "trash.purge"); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteNoContent(w, r)
}

func (s *Service) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	if apiErr := s.purgeNodes(r.Context(), r, p, "", true, "trash.empty"); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteNoContent(w, r)
}
