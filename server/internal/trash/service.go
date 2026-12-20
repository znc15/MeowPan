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

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/jobs"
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

func scanNode(sc rowScanner, extra ...any) (*domain.NodeDTO, string, error) {
	var n domain.NodeDTO
	var tagsJSON, metaJSON string
	var starred, locked int
	var deletedAt, purgeAt sql.NullString
	var originalParentID string
	var size int64
	columns := []any{
		&n.ID, &n.ParentID, &n.DisplayName, &n.Kind, &n.FileType, &n.MediaKind,
		&n.Version, &n.PolicyID, &n.PolicyName,
		&size, &n.SHA256, &n.ETag, &n.MimeType, &tagsJSON, &metaJSON,
		&starred, &locked, &n.FolderColor, &n.FolderEmoji, &originalParentID,
		&deletedAt, &purgeAt, &n.CreatedAt, &n.UpdatedAt,
	}
	if err := sc.Scan(append(columns, extra...)...); err != nil {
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

func (s *Service) retentionDays(row *sql.Row) int {
	var days int
	if err := row.Scan(&days); err == nil && days >= 0 {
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

// CountRoots counts the entries visible in the user's trash list.
func (s *Service) CountRoots(ctx context.Context, uid string) (int, error) {
	var count int
	err := s.database.QueryRow(ctx, `SELECT COUNT(*) FROM nodes n WHERE `+db.TrashRootWhere, uid).Scan(&count)
	return count, err
}

type trashPage struct {
	httpwrap.ListPage
	Items         []*TrashItemDTO `json:"items"`
	AllTotal      int             `json:"all_total"`
	TotalBytes    int64           `json:"total_bytes,string"`
	RetentionDays int             `json:"retention_days"`
}

const trashOrder = ` ORDER BY n.deleted_at DESC, n.id DESC`

// Count roots, but charge every deleted file and its retained versions exactly once.
func trashSummarySQL(filter string) string {
	return `WITH deleted AS (
		SELECT n.id, n.display_name, n.kind, n.size_bytes, (` + db.TrashRootWhere + `) AS is_root
		FROM nodes n WHERE n.owner_id = ? AND n.deleted_at IS NOT NULL
	)
	SELECT COUNT(*) FILTER (WHERE is_root), COUNT(*) FILTER (WHERE is_root` + filter + `),
		CAST(COALESCE(SUM(CASE WHEN n.kind = 'file' THEN n.size_bytes + COALESCE((
			SELECT SUM(h.size_bytes) FROM file_history h WHERE h.node_id = n.id
		), 0) ELSE 0 END), 0) AS BIGINT)
	FROM deleted n`
}

// Limit the roots before walking any subtrees. CROSS JOIN keeps SQLite looking up
// children and versions by index. Separate aggregates avoid multiplying current bytes.
func listTrashSQL(rootSuffix string) string {
	return `WITH RECURSIVE roots AS (
		SELECT n.id, n.kind, n.size_bytes FROM nodes n WHERE ` + db.TrashRootWhere + rootSuffix + `
	), subtree(root_id, id, kind, size_bytes) AS (
		SELECT id, id, kind, size_bytes FROM roots
		UNION ALL
		SELECT s.root_id, n.id, n.kind, n.size_bytes
		FROM subtree s CROSS JOIN nodes n
		WHERE n.owner_id = ? AND n.parent_id = s.id AND n.deleted_at IS NOT NULL
			AND (n.deleted_root_id = s.root_id OR n.deleted_root_id = '')
	), totals AS (
		SELECT root_id, COUNT(*) AS item_count,
			SUM(CASE WHEN kind = 'file' THEN size_bytes ELSE 0 END) AS current_bytes
		FROM subtree GROUP BY root_id
	), history AS (
		SELECT s.root_id, SUM(h.size_bytes) AS history_bytes
		FROM subtree s CROSS JOIN file_history h
		WHERE h.node_id = s.id
		GROUP BY s.root_id
	)
	SELECT ` + nodeSelectColumns + `, t.item_count, CAST(t.current_bytes + COALESCE(h.history_bytes, 0) AS BIGINT)
	FROM totals t JOIN nodes n ON n.id = t.root_id
	LEFT JOIN history h ON h.root_id = t.root_id` + trashOrder
}

func (s *Service) handleListTrash(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	params := r.URL.Query()
	paged := params.Has("page") || params.Has("limit") || params.Has("q")
	var result trashPage
	if paged {
		page, apiErr := httpwrap.ParseListPage(r)
		if apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		result.ListPage = page
	}
	if apiErr := s.listTrash(r.Context(), p.UserID, params.Get("q"), &result); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if paged {
		httpwrap.WriteJSON(w, r, http.StatusOK, result)
		return
	}
	total := int64(len(result.Items))
	httpwrap.WriteList(w, r, http.StatusOK, result.Items, domain.PageMeta{Total: &total})
}

func (s *Service) listTrash(ctx context.Context, uid, q string, result *trashPage) *domain.APIError {
	queryRow, query := s.database.SQL.QueryRowContext, s.database.SQL.QueryContext
	rebind := s.database.Rebind
	args := []any{uid}
	suffix := ""
	if result.Limit > 0 {
		// A concurrent restore or purge must not shift the page after we clamp it.
		tx, err := s.database.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			return statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询回收站失败", true)
		}
		defer tx.Rollback()
		queryRow, query = tx.QueryRowContext, tx.QueryContext
		if strings.TrimSpace(q) != "" {
			suffix = " AND " + s.database.NameMatch()
			args = append(args, db.ContainsPattern(q))
		}
		var total int
		err = queryRow(ctx, rebind(trashSummarySQL(suffix)), append([]any{uid}, args...)...).
			Scan(&result.AllTotal, &total, &result.TotalBytes)
		if err != nil {
			return statusErr(http.StatusInternalServerError, domain.CodeInternalError, "统计回收站失败", true)
		}
		result.SetTotal(total)
		suffix += trashOrder + " LIMIT ? OFFSET ?"
		args = append(args, result.Limit, result.Offset())
	}
	result.RetentionDays = s.retentionDays(queryRow(ctx, rebind(`
		SELECT g.trash_retention_days FROM users u JOIN groups g ON g.id = u.group_id WHERE u.id = ?
	`), uid))
	result.Items = make([]*TrashItemDTO, 0, result.Limit)
	if result.Limit > 0 && result.Total == 0 {
		return nil
	}
	rows, err := query(ctx, rebind(listTrashSQL(suffix)), append(args, uid)...)
	if err != nil {
		return statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询回收站失败", true)
	}
	defer rows.Close()
	for rows.Next() {
		var count int
		var bytes int64
		node, orig, err := scanNode(rows, &count, &bytes)
		if err != nil {
			return statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析回收站项失败", true)
		}
		result.Items = append(result.Items, &TrashItemDTO{
			NodeDTO:          *node,
			SubtreeCount:     count,
			SubtreeBytes:     domain.FormatBytesString(bytes),
			RetentionDays:    result.RetentionDays,
			OriginalParentID: orig,
		})
	}
	if err := rows.Err(); err != nil {
		return statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取回收站失败", true)
	}
	return nil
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
		IfDeletedAt    string `json:"if_deleted_at"`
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
		if ae := files.CheckDAVLock(r.Context(), tx, p.UserID, targetParent, false); ae != nil {
			return ae
		}
		if targetParent != "root" {
			var locked bool
			if err := tx.QueryRow(r.Context(), "SELECT locked FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL", targetParent, p.UserID).Scan(&locked); err != nil {
				if err == sql.ErrNoRows {
					return errNotFound()
				}
				return err
			}
			if locked {
				return statusErr(http.StatusLocked, domain.CodePermissionDenied, "目标目录已锁定", false)
			}
		}
		res, err := tx.Exec(r.Context(), `
			UPDATE nodes SET parent_id = ?, display_name = ?, normalized_name = ?, version = ?, etag = ?,
				deleted_at = NULL, purge_at = NULL, original_parent_id = '', deleted_root_id = '', updated_at = ?
			WHERE id = ? AND owner_id = ? AND deleted_at IS NOT NULL
			AND (? = '' OR (deleted_at = ? AND deleted_root_id = ?))
		`, targetParent, displayName, normName, newVersion, etagSum, now, id, p.UserID, req.IfDeletedAt, req.IfDeletedAt, id)
		if err != nil {
			return err
		}
		if changed, _ := res.RowsAffected(); changed == 0 {
			if req.IfDeletedAt != "" {
				return domain.NewAPIError(http.StatusPreconditionFailed, domain.CodeVersionConflict, "回收站记录已变化，请刷新后重试", false)
			}
			return errNotFound()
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
				UPDATE nodes SET deleted_at = NULL, purge_at = NULL, original_parent_id = '', deleted_root_id = '', updated_at = ?
				WHERE owner_id = ? AND id IN (`+placeholders(len(descIDs))+`)
			`, args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if ae, ok := err.(*domain.APIError); ok {
			httpwrap.WriteError(w, r, ae)
		} else {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "还原失败", true))
		}
		return
	}
	restored, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, id, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r, p, "trash.restore", id, map[string]any{
		"target_parent_id": targetParent, "subtree_count": len(ids), "auto_renamed": displayName != node.DisplayName, "display_name": displayName,
	})
	httpwrap.WriteJSON(w, r, http.StatusOK, restored)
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
	// Database-backed quota and cleanup jobs commit with the deletion.
	_, dbQuota := s.authSvc.(*auth.Service)
	_, dbJobs := s.jobs.(*jobs.Runner)
	now := nowString()
	var ids []string
	var totalBytes int64
	var zeroRefObjectIDs []string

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
		history, refs, err := files.HistoryForPurge(ctx, tx, ids)
		if err != nil {
			return err
		}
		totalBytes += history
		for object, count := range refs {
			objCounts[object] += count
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
			var remaining int
			var after sql.NullString
			if err := tx.QueryRow(ctx, `UPDATE objects SET
   ref_count=CASE WHEN ref_count>? THEN ref_count-? ELSE 0 END,
   purge_after=CASE WHEN ref_count>? THEN NULL WHEN purge_after>? THEN purge_after ELSE ? END
   WHERE id=? RETURNING ref_count,purge_after`, dec, dec, dec, now, now, objID).Scan(&remaining, &after); err != nil {
				return err
			}
			if remaining == 0 && after.String <= now {
				zeroRefObjectIDs = append(zeroRefObjectIDs, objID)
			}
		}
		if dbQuota && totalBytes > 0 {
			if _, err := tx.Exec(ctx, `UPDATE users SET quota_used_bytes=CASE WHEN quota_used_bytes>=? THEN quota_used_bytes-? ELSE 0 END,updated_at=? WHERE id=?`, totalBytes, totalBytes, now, p.UserID); err != nil {
				return err
			}
		}
		if dbJobs && len(zeroRefObjectIDs) > 0 {
			_, err := jobs.EnqueueTx(ctx, tx, p.UserID, "purge_objects", map[string]any{"object_ids": zeroRefObjectIDs}, httpwrap.RequestID(ctx))
			return err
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
	if !dbQuota {
		if apiErr := s.authSvc.AdjustUsedQuota(context.WithoutCancel(ctx), p.UserID, -totalBytes); apiErr != nil {
			return apiErr
		}
	}
	if !dbJobs && len(zeroRefObjectIDs) > 0 {
		payload := map[string]any{"object_ids": zeroRefObjectIDs}
		if s.jobs != nil {
			if _, err := s.jobs.Enqueue(ctx, p.UserID, "purge_objects", payload, httpwrap.RequestID(ctx)); err != nil {
				return statusErr(503, domain.CodeStorageUnavailable, "清理任务入队失败", true)
			}
		} else if _, err := jobs.NewRunner(s.database, s.storageReg, nil).PurgeObjects(ctx, payload); err != nil {
			return statusErr(503, domain.CodeStorageUnavailable, "清理存储对象失败", true)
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
