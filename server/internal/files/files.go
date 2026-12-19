package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) handleListFiles(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	q := r.URL.Query()
	browse := r.Pattern == "GET /api/v1/browse"
	parentID := strings.TrimSpace(q.Get("parent_id"))
	if parentID == "" {
		parentID = "root"
	}
	scope := strings.TrimSpace(q.Get("scope"))
	if scope == "" {
		scope = "folder"
	}
	if scope != "folder" && scope != "all" {
		httpwrap.WriteError(w, r, errInvalid("scope 参数无效"))
		return
	}
	searchQ := strings.TrimSpace(q.Get("q"))
	fileType := strings.TrimSpace(q.Get("type"))
	mediaKind := strings.TrimSpace(q.Get("media_kind"))
	tag := strings.TrimSpace(q.Get("tag"))
	policyID := strings.TrimSpace(q.Get("policy_id"))
	sizeBucket := strings.TrimSpace(q.Get("size_bucket"))
	if sizeBucket == "" {
		sizeBucket = "all"
	}
	if sizeBucket != "all" && sizeBucket != "small" && sizeBucket != "medium" && sizeBucket != "large" {
		httpwrap.WriteError(w, r, errInvalid("size_bucket 参数无效"))
		return
	}
	starred := strings.EqualFold(strings.TrimSpace(q.Get("starred")), "true")
	sortBy := strings.TrimSpace(q.Get("sort_by"))
	if sortBy == "" {
		sortBy = "updated_at"
	}
	if sortBy != "updated_at" && sortBy != "name" && sortBy != "size" && !(browse && sortBy == "recent") {
		httpwrap.WriteError(w, r, errInvalid("sort_by 参数无效"))
		return
	}
	sortDir := strings.ToLower(strings.TrimSpace(q.Get("sort_dir")))
	if sortDir == "" {
		sortDir = "desc"
	}
	if sortDir != "asc" && sortDir != "desc" {
		httpwrap.WriteError(w, r, errInvalid("sort_dir 参数无效"))
		return
	}
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			httpwrap.WriteError(w, r, errInvalid("limit 参数无效"))
			return
		}
		if v > 100 {
			v = 100
		}
		limit = v
	}

	where := []string{"n.owner_id = ?", "n.deleted_at IS NULL"}
	args := []any{p.UserID}
	var categoryID string
	if scope == "folder" {
		where = append(where, "n.parent_id = ?")
		args = append(args, parentID)
	}
	if browse {
		extra, values, apiErr := s.browseFilters(q, searchQ, tag, fileType, mediaKind)
		if apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		where = append(where, extra...)
		args = append(args, values...)
		if id := strings.TrimSpace(q.Get("category_id")); id != "" {
			err := s.database.QueryRow(r.Context(), ownedCategory, id, p.UserID).Scan(&categoryID)
			if err == sql.ErrNoRows {
				httpwrap.WriteError(w, r, errNotFound())
				return
			}
			if err != nil {
				httpwrap.WriteError(w, r, browseError("查询分类失败"))
				return
			}
			where = append(where, "n.id IN (SELECT node_id FROM file_category_items WHERE category_id = ?)")
			args = append(args, categoryID)
		}
	} else {
		if searchQ != "" {
			where = append(where, "LOWER(n.display_name) LIKE ?")
			args = append(args, "%"+strings.ToLower(searchQ)+"%")
		}
		if fileType != "" {
			if fileType == "folder" {
				where = append(where, "n.kind = 'folder'")
			} else {
				where = append(where, "n.file_type = ?")
				args = append(args, fileType)
			}
		}
		if mediaKind != "" {
			where = append(where, "n.media_kind = ?")
			args = append(args, mediaKind)
		}
		if tag != "" {
			where = append(where, "n.tags_json LIKE ?")
			args = append(args, `%"`+tag+`"%`)
		}
	}
	if policyID != "" {
		where = append(where, "n.policy_id = ?")
		args = append(args, policyID)
	}
	switch sizeBucket {
	case "small":
		where = append(where, "n.kind = 'file' AND n.size_bytes < ?")
		args = append(args, int64(10*1024*1024))
	case "medium":
		where = append(where, "n.kind = 'file' AND n.size_bytes >= ? AND n.size_bytes < ?")
		args = append(args, int64(10*1024*1024), int64(100*1024*1024))
	case "large":
		where = append(where, "n.kind = 'file' AND n.size_bytes >= ?")
		args = append(args, int64(100*1024*1024))
	}
	if starred {
		where = append(where, "n.starred = 1")
	}

	whereSQL := strings.Join(where, " AND ")
	binding := []string{
		p.UserID, parentID, scope, searchQ, fileType, mediaKind, tag, policyID,
		sizeBucket, strconv.FormatBool(starred), sortBy, sortDir, strconv.Itoa(limit),
	}
	if browse {
		binding = append(binding, "browse", q.Get("category"), q.Get("name"), q.Get("doc_type"))
		if categoryID != "" {
			binding = append(binding, categoryID)
		}
	}
	scopeHash := httpwrap.HashScope(binding...)
	offset, apiErr := httpwrap.DecodeCursor(s.cursorSecret(), strings.TrimSpace(q.Get("cursor")), p.UserID, scopeHash)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	pageIndex := offset / limit
	var locateID string
	if browse {
		locateID = q.Get("locate_id")
		if q.Has("page") {
			page, err := strconv.Atoi(q.Get("page"))
			if err != nil || page < 1 || q.Get("cursor") != "" || locateID != "" {
				httpwrap.WriteError(w, r, errInvalid("页码必须为正整数，并与游标、定位参数分开使用"))
				return
			}
			pageIndex = page - 1
		} else if locateID != "" && q.Get("cursor") != "" {
			httpwrap.WriteError(w, r, errInvalid("定位和翻页请分开请求"))
			return
		}
	}

	ctx := r.Context()
	orderSQL := listOrder(sortBy, sortDir, false)
	var total int64
	var pageSQL string
	var queryArgs []any
	query := s.database.Query
	sqlite := s.database.Dialect == db.DialectSQLite
	// Recent items can already stream in index order without a temporary sort.
	searchPage := browse && sqlite && sortBy != "recent" && (searchQ != "" || tag != "")
	var snapshot *sql.Tx
	switch {
	case locateID != "":
		// Reuse the ranked IDs for the target, page and total. Only the final
		// page needs the full node columns.
		pageSQL = `WITH ranked AS (
			SELECT n.id, (ROW_NUMBER() OVER (ORDER BY ` + orderSQL + `) - 1) / ? AS page_no
			FROM nodes n WHERE ` + whereSQL + `
		)
		SELECT id, page_no, (SELECT COUNT(*) FROM ranked) AS total FROM ranked
		WHERE page_no = (SELECT page_no FROM ranked WHERE id = ?)`
		queryArgs = append(append([]any{limit}, args...), locateID)
	case searchPage:
		// Evaluate JSON and substring filters once. Keep the sort keys, not node metadata.
		pageSQL = `WITH matches AS MATERIALIZED (
			SELECT n.id, n.kind, ` + listSortColumn(sortBy) + ` FROM nodes n WHERE ` + whereSQL + `
		), bounds AS (
			SELECT COUNT(*) AS total, MIN(?, MAX(0, COUNT(*) - 1) / ?) AS page_no FROM matches
		)
		SELECT n.id, b.total, b.page_no FROM bounds b CROSS JOIN matches n
		ORDER BY ` + orderSQL + ` LIMIT ? OFFSET (SELECT page_no * ? FROM bounds)`
		queryArgs = append(args, pageIndex, limit, limit, limit)
	default:
		count := s.database.QueryRow
		// Reverse offsets depend on the exact size of the sorted set. Take
		// both reads from one snapshot, even during concurrent uploads.
		if browse && sqlite && pageIndex > 0 {
			var err error
			snapshot, err = s.database.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			if err != nil {
				httpwrap.WriteError(w, r, browseError("查询文件列表失败"))
				return
			}
			defer snapshot.Rollback()
			count, query = snapshot.QueryRowContext, snapshot.QueryContext
		}
		if err := count(ctx, `SELECT COUNT(*) FROM nodes n WHERE `+whereSQL, args...).Scan(&total); err != nil {
			httpwrap.WriteError(w, r, browseError("统计文件数量失败"))
			return
		}
		readOrder, take, skip := orderSQL, limit+1, offset
		if browse {
			// A mutation may have removed the last page.
			pageIndex = min(pageIndex, max(0, int(total)-1)/limit)
			skip = pageIndex * limit
			remaining := int(total) - skip
			if snapshot != nil && remaining < skip {
				readOrder = listOrder(sortBy, sortDir, true)
				take = min(limit+1, remaining)
				skip = remaining - take
			}
		}
		pageSQL = `SELECT n.id FROM nodes n WHERE ` + whereSQL + `
			ORDER BY ` + readOrder + ` LIMIT ? OFFSET ?`
		queryArgs = append(args, take, skip)
	}
	columns := nodeSelectColumns
	var extra []any
	if locateID != "" || searchPage {
		columns += ", page_ids.total, page_ids.page_no"
		pageIndex = 0 // No matches return no rows, even for an out-of-range page.
		extra = []any{&total, &pageIndex}
	}
	rows, err := query(ctx, `
		SELECT `+columns+`
		FROM nodes n JOIN (`+pageSQL+`) page_ids ON n.id = page_ids.id
		ORDER BY `+orderSQL, queryArgs...)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询文件列表失败", true))
		return
	}
	defer rows.Close()

	nodes := make([]domain.NodeDTO, 0, limit)
	hasMore := false
	for rows.Next() {
		if len(nodes) == limit {
			// The extra ID only signals that the next page exists.
			hasMore = true
			continue
		}
		n, _, err := scanNode(rows, extra...)
		if err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析文件列表失败", true))
			return
		}
		nodes = append(nodes, *n)
	}
	if err := rows.Err(); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取文件列表失败", true))
		return
	}
	if snapshot != nil {
		// Release the connection before reading the page's directory metadata.
		if err := snapshot.Commit(); err != nil {
			httpwrap.WriteError(w, r, browseError("读取文件列表失败"))
			return
		}
	}
	if locateID != "" && len(nodes) == 0 {
		httpwrap.WriteError(w, r, errNotFound())
		return
	}
	if browse {
		offset = pageIndex * limit
	}
	if extra != nil {
		hasMore = int64(offset+limit) < total
	}
	page := domain.PageMeta{HasMore: hasMore, Total: &total}
	if hasMore {
		next := httpwrap.EncodeCursor(s.cursorSecret(), p.UserID, scopeHash, offset+limit)
		page.NextCursor = &next
	}
	if browse {
		s.writeBrowsePage(w, r, p.UserID, parentID, scope, scopeHash, offset, limit, nodes, page)
		return
	}
	httpwrap.WriteList(w, r, http.StatusOK, nodes, page)
}

func (s *Service) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	reqBody, idemKey, done := s.checkIdempotency(w, r, p.UserID)
	if done {
		return
	}
	var req struct {
		ParentID    string `json:"parent_id"`
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		PolicyID    string `json:"policy_id"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	rawName := req.Name
	if strings.TrimSpace(rawName) == "" {
		rawName = req.DisplayName
	}
	displayName, normName := normalizeName(rawName)
	if displayName == "" {
		httpwrap.WriteError(w, r, errInvalid("目录名称不能为空"))
		return
	}
	parentID, apiErr := s.validateParent(r.Context(), p.UserID, req.ParentID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	conflict, err := s.nameConflict(r.Context(), p.UserID, parentID, normName, "")
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true))
		return
	}
	if conflict {
		httpwrap.WriteError(w, r, errConflict("同一目录下已存在同名项目"))
		return
	}
	policyID, apiErr := s.resolveFolderPolicy(r.Context(), p.UserID, req.PolicyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	now := nowString()
	nodeID := newID("node")
	etag := computeETag(nodeID, 1, now, displayName)
	err = s.database.WithTx(r.Context(), func(tx *db.Tx) error {
		if ae := CheckDAVLock(r.Context(), tx, p.UserID, parentID, false); ae != nil {
			return ae
		}
		_, err := tx.Exec(r.Context(), `
		INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
			version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
			starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 'folder', 'folder', '', 1, NULL, ?, 0, '', ?, '', '[]', '{}', 0, 0, '', '', '', NULL, NULL, ?, ?)
	`, nodeID, p.UserID, p.UserID, parentID, displayName, normName, policyID, etag, now, now)
		if err != nil || strings.TrimSpace(req.PolicyID) == "" {
			return err
		}
		return s.setFolderPolicyTx(r.Context(), tx, nodeID, policyID)
	})
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "创建目录失败"))
		return
	}
	node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, nodeID, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r.Context(), r, p, "folder.create", "node", nodeID, map[string]any{"parent_id": parentID, "name": displayName})
	s.writeIdempotent(w, r, p.UserID, idemKey, reqBody, http.StatusCreated, node)
}

func (s *Service) handleCreateMarkdown(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	var req struct {
		ParentID string `json:"parent_id"`
		Name     string `json:"name"`
		Content  string `json:"content"`
		PolicyID string `json:"policy_id"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	displayName, normName := normalizeName(req.Name)
	if displayName == "" {
		httpwrap.WriteError(w, r, errInvalid("文件名不能为空"))
		return
	}
	if !strings.HasSuffix(strings.ToLower(displayName), ".md") {
		displayName += ".md"
		normName = norm.NFC.String(displayName)
	}
	parentID, apiErr := s.validateParent(r.Context(), p.UserID, req.ParentID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	conflict, err := s.nameConflict(r.Context(), p.UserID, parentID, normName, "")
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true))
		return
	}
	if conflict {
		httpwrap.WriteError(w, r, errConflict("同一目录下已存在同名项目"))
		return
	}
	const mimeType = "text/markdown; charset=utf-8"
	contentBytes := []byte(req.Content)
	size := int64(len(contentBytes))
	policyID, driver, policyInfo, apiErr := s.resolveWritePolicy(r.Context(), p.UserID, parentID, req.PolicyID, mimeType, size)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if size > s.policyMaxFileSize(policyInfo) {
		httpwrap.WriteError(w, r, errInvalid("文件大小超过存储策略上限"))
		return
	}
	opID := newID("mdq")
	if apiErr := s.authSvc.ReserveQuota(r.Context(), p.UserID, opID, size); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	nodeID := newID("node")
	objectID := newID("obj")
	storageKey := "m/" + p.UserID + "/" + nodeID
	meta, err := driver.PutObject(r.Context(), storageKey, mimeType, bytes.NewReader(contentBytes), size)
	if err != nil || meta == nil {
		s.invalidateProbe(r.Context(), policyID)
		_ = s.authSvc.ReleaseQuota(context.WithoutCancel(r.Context()), p.UserID, opID)
		httpwrap.WriteError(w, r, errStorageUnavailable("写入存储失败"))
		return
	}
	sum := sha256.Sum256(contentBytes)
	sha := meta.SHA256
	if sha == "" {
		sha = hex.EncodeToString(sum[:])
	}
	etag := meta.ETag
	if etag == "" {
		etag = sha
	}
	now := nowString()
	dbQuotaHandled := false
	err = s.database.WithTx(r.Context(), func(tx *db.Tx) error {
		if ae := CheckDAVLock(r.Context(), tx, p.UserID, parentID, false); ae != nil {
			return ae
		}
		if ae := s.checkWritePolicyTx(r.Context(), tx, p.UserID, policyID, mimeType, size, ""); ae != nil {
			return ae
		}
		_, err := tx.Exec(r.Context(), `
			INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)
		`, objectID, policyID, storageKey, meta.SizeBytes, sha, etag, mimeType, now)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
				version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
				starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 'file', 'doc', '', 1, ?, ?, ?, ?, ?, ?, '[]', '{}', 0, 0, '', '', '', NULL, NULL, ?, ?)
		`, nodeID, p.UserID, p.UserID, parentID, displayName, normName, objectID, policyID, meta.SizeBytes, sha, etag, mimeType, now, now)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO node_versions (id, node_id, version_no, object_id, size_bytes, sha256, etag, author_id, note, created_at)
			VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'markdown', ?)
		`, newID("ver"), nodeID, objectID, meta.SizeBytes, sha, etag, p.UserID, now)
		if err != nil {
			return err
		}
		handled, err := s.commitQuotaInTx(r.Context(), tx, p.UserID, opID, size, now)
		if err != nil {
			return err
		}
		dbQuotaHandled = handled
		return nil
	})
	if err != nil {
		_ = s.authSvc.ReleaseQuota(r.Context(), p.UserID, opID)
		_ = driver.DeleteObject(r.Context(), storageKey)
		if ae, ok := err.(*domain.APIError); ok {
			httpwrap.WriteError(w, r, ae)
		} else {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "保存 Markdown 文档失败", true))
		}
		return
	}
	if !dbQuotaHandled {
		if apiErr := s.authSvc.CommitQuota(r.Context(), p.UserID, opID, size); apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
	}
	node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, nodeID, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r.Context(), r, p, "file.markdown.create", "node", nodeID, map[string]any{"parent_id": parentID, "name": displayName, "size_bytes": size})
	httpwrap.WriteJSON(w, r, http.StatusCreated, node)
}

func (s *Service) handleGetFile(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, id, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	rows, err := s.database.Query(r.Context(), `
		SELECT id, version_no, COALESCE(object_id, ''), size_bytes, sha256, etag, author_id, note, created_at
		FROM node_versions WHERE node_id = ? ORDER BY version_no DESC, id DESC
	`, id)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询文件版本失败", true))
		return
	}
	defer rows.Close()
	versions := make([]map[string]any, 0)
	for rows.Next() {
		var vid, oid, sha, etag, author, note, created string
		var versionNo int
		var size int64
		if err := rows.Scan(&vid, &versionNo, &oid, &size, &sha, &etag, &author, &note, &created); err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析文件版本失败", true))
			return
		}
		versions = append(versions, map[string]any{
			"id":         vid,
			"node_id":    id,
			"version_no": versionNo,
			"object_id":  oid,
			"size_bytes": domain.FormatBytesString(size),
			"sha256":     sha,
			"etag":       etag,
			"author_id":  author,
			"note":       note,
			"created_at": created,
		})
	}
	if err := rows.Err(); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取文件版本失败", true))
		return
	}
	page, err := httpwrap.History(r, s.database, 100, "SELECT COUNT(*) FROM audit_logs WHERE target_id=?", id)
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "读取文件动态失败"))
		return
	}
	activities := make([]domain.AuditEventDTO, 0)
	arows, err := s.database.Query(r.Context(), `
		SELECT id, occurred_at, level, service, storage_backend, action, actor_id, actor_role,
			target_type, target_id, request_id, trace_id, error_code, duration_ms, details_json
		FROM audit_logs WHERE target_id = ? ORDER BY occurred_at DESC, id DESC LIMIT ? OFFSET ?
	`, id, page.Limit, page.Offset)
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "读取文件动态失败"))
		return
	}
	defer arows.Close()
	for arows.Next() {
		var ev domain.AuditEventDTO
		var details string
		if err := arows.Scan(&ev.ID, &ev.OccurredAt, &ev.Level, &ev.Service, &ev.StorageBackend, &ev.Action,
			&ev.ActorID, &ev.ActorRole, &ev.TargetType, &ev.TargetID, &ev.RequestID, &ev.TraceID,
			&ev.ErrorCode, &ev.DurationMs, &details); err != nil {
			httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "读取文件动态失败"))
			return
		}
		ev.Details = map[string]any{}
		if strings.TrimSpace(details) != "" {
			_ = json.Unmarshal([]byte(details), &ev.Details)
		}
		activities = append(activities, ev)
	}
	if err := arows.Err(); err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "读取文件动态失败"))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, page.Result(map[string]any{
		"node":       node,
		"versions":   versions,
		"activities": activities,
	}))
}

func (s *Service) isDescendantOrSelf(ctx context.Context, ownerID, candidateParentID, ancestorID string) (bool, error) {
	cur := candidateParentID
	for i := 0; i < 1000 && cur != "" && cur != "root"; i++ {
		if cur == ancestorID {
			return true, nil
		}
		var next string
		err := s.database.QueryRow(ctx, `SELECT parent_id FROM nodes WHERE id = ? AND owner_id = ?`, cur, ownerID).Scan(&next)
		if err == sql.ErrNoRows {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		cur = next
	}
	return cur == ancestorID, nil
}

func (s *Service) handlePatchFile(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, id, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if ifMatch := strings.TrimSpace(r.Header.Get("If-Match")); ifMatch != "" {
		h := strings.Trim(strings.TrimPrefix(ifMatch, "W/"), "\" ")
		storedETag := strings.Trim(node.ETag, "\" ")
		if h != storedETag && h != strconv.Itoa(node.Version) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusPreconditionFailed, domain.CodeVersionConflict, "文件版本已变化，请刷新后重试", false))
			return
		}
	}
	var req struct {
		DisplayName *string            `json:"display_name"`
		ParentID    *string            `json:"parent_id"`
		Tags        *[]string          `json:"tags"`
		Starred     *bool              `json:"starred"`
		Locked      *bool              `json:"locked"`
		CustomMeta  *map[string]string `json:"custom_meta"`
		FolderColor *string            `json:"folder_color"`
		FolderEmoji *string            `json:"folder_emoji"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	displayName := node.DisplayName
	normName := norm.NFC.String(strings.TrimSpace(displayName))
	if req.DisplayName != nil {
		displayName, normName = normalizeName(*req.DisplayName)
		if displayName == "" {
			httpwrap.WriteError(w, r, errInvalid("名称不能为空"))
			return
		}
	}
	parentID := node.ParentID
	if req.ParentID != nil {
		parentID = strings.TrimSpace(*req.ParentID)
		if parentID == "" {
			httpwrap.WriteError(w, r, errInvalid("目标目录无效"))
			return
		}
		var errAPI *domain.APIError
		parentID, errAPI = s.validateParent(r.Context(), p.UserID, parentID)
		if errAPI != nil {
			httpwrap.WriteError(w, r, errAPI)
			return
		}
	}
	if ae := CheckDAVLock(r.Context(), s.database, p.UserID, id, node.Kind == "folder" && (parentID != node.ParentID || displayName != node.DisplayName)); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if parentID != node.ParentID || displayName != node.DisplayName {
		if ae := CheckDAVLock(r.Context(), s.database, p.UserID, node.ParentID, false); ae != nil {
			httpwrap.WriteError(w, r, ae)
			return
		}
	}
	if parentID != node.ParentID {
		if ae := CheckDAVLock(r.Context(), s.database, p.UserID, parentID, false); ae != nil {
			httpwrap.WriteError(w, r, ae)
			return
		}
	}
	if parentID != node.ParentID && node.Kind == "folder" {
		inside, err := s.isDescendantOrSelf(r.Context(), p.UserID, parentID, node.ID)
		if err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查目标目录失败", true))
			return
		}
		if inside {
			httpwrap.WriteError(w, r, errInvalid("不能将目录移动到自身或其子目录"))
			return
		}
	}
	if displayName != node.DisplayName || parentID != node.ParentID {
		conflict, err := s.nameConflict(r.Context(), p.UserID, parentID, normName, node.ID)
		if err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true))
			return
		}
		if conflict {
			httpwrap.WriteError(w, r, errConflict("同一目录下已存在同名项目"))
			return
		}
	}
	tags := node.Tags
	if req.Tags != nil {
		tags = *req.Tags
		if tags == nil {
			tags = []string{}
		}
	}
	tagsJSON, _ := json.Marshal(tags)
	meta := node.CustomMeta
	if req.CustomMeta != nil && *req.CustomMeta != nil {
		meta = *req.CustomMeta
	}
	if meta == nil {
		meta = map[string]string{}
	}
	metaJSON, _ := json.Marshal(meta)
	starred := node.Starred
	if req.Starred != nil {
		starred = *req.Starred
	}
	locked := node.Locked
	if req.Locked != nil {
		locked = *req.Locked
	}
	folderColor := node.FolderColor
	if req.FolderColor != nil {
		folderColor = *req.FolderColor
	}
	folderEmoji := node.FolderEmoji
	if req.FolderEmoji != nil {
		folderEmoji = *req.FolderEmoji
	}
	newVersion := node.Version + 1
	now := nowString()
	etag := computeETag(node.ID, newVersion, now, displayName)
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	res, err := s.database.Exec(r.Context(), `
		UPDATE nodes SET parent_id = ?, display_name = ?, normalized_name = ?, version = version + 1, etag = ?,
			tags_json = ?, custom_meta_json = ?, starred = ?, locked = ?, folder_color = ?, folder_emoji = ?, updated_at = ?
		WHERE id = ? AND owner_id = ? AND version = ? AND deleted_at IS NULL
	`, parentID, displayName, normName, etag, string(tagsJSON), string(metaJSON),
		b2i(starred), b2i(locked), folderColor, folderEmoji, now, node.ID, p.UserID, node.Version)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "更新文件失败", true))
		return
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusPreconditionFailed, domain.CodeVersionConflict, "文件版本已变化，请刷新后重试", false))
		return
	}
	updated, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, node.ID, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	action := "file.update"
	if parentID != node.ParentID {
		action = "file.move"
	} else if displayName != node.DisplayName {
		action = "file.rename"
	}
	s.recordAudit(r.Context(), r, p, action, "node", node.ID, map[string]any{
		"parent_id": parentID, "display_name": displayName, "version": newVersion,
	})
	httpwrap.WriteJSON(w, r, http.StatusOK, updated)
}

func (s *Service) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, id, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	ids, err := s.recursiveSubtreeIDs(r.Context(), p.UserID, id)
	if err != nil || len(ids) == 0 {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询子目录失败", true))
		return
	}
	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339Nano)
	days := s.retentionDays(r.Context(), p.UserID)
	purgeAt := nowTime.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339Nano)
	ph := placeholders(len(ids))
	updateArgs := make([]any, 0, len(ids)+4)
	updateArgs = append(updateArgs, now, purgeAt, id, p.UserID)
	for _, v := range ids {
		updateArgs = append(updateArgs, v)
	}
	err = s.database.WithTx(r.Context(), func(tx *db.Tx) error {
		if ae := CheckDAVLock(r.Context(), tx, p.UserID, node.ParentID, false); ae != nil {
			return ae
		}
		if ae := CheckDAVLock(r.Context(), tx, p.UserID, id, true); ae != nil {
			return ae
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE nodes SET deleted_at = ?, purge_at = ?, original_parent_id = parent_id, deleted_root_id = ?
			WHERE owner_id = ? AND deleted_at IS NULL AND id IN (`+ph+`)
		`, updateArgs...); err != nil {
			return err
		}
		shareArgs := make([]any, 0, len(ids)+2)
		shareArgs = append(shareArgs, now, now)
		for _, v := range ids {
			shareArgs = append(shareArgs, v)
		}
		_, err := tx.Exec(r.Context(), `
			UPDATE shares SET revoked_at = ?, updated_at = ? WHERE node_id IN (`+ph+`) AND revoked_at IS NULL
		`, shareArgs...)
		return err
	})
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "移入回收站失败"))
		return
	}
	s.recordAudit(r.Context(), r, p, "file.trash", "node", id, map[string]any{"subtree_count": len(ids), "purge_at": purgeAt, "original_parent_id": node.ParentID})
	httpwrap.WriteNoContent(w, r)
}

type copyNodeRow struct {
	Node     *domain.NodeDTO
	ObjectID string
}

func (s *Service) handleCopyFile(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	source, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, id, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	var req struct {
		TargetParentID string  `json:"target_parent_id"`
		ParentID       string  `json:"parent_id"`
		DisplayName    *string `json:"display_name"`
	}
	if apiErr := decodeOptionalJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	targetParent := strings.TrimSpace(req.TargetParentID)
	if targetParent == "" {
		targetParent = strings.TrimSpace(req.ParentID)
	}
	if targetParent == "" {
		targetParent = source.ParentID
	}
	targetParent, apiErr = s.validateParent(r.Context(), p.UserID, targetParent)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if ae := CheckDAVLock(r.Context(), s.database, p.UserID, targetParent, false); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if source.Kind == "folder" {
		inside, err := s.isDescendantOrSelf(r.Context(), p.UserID, targetParent, source.ID)
		if err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查目标目录失败", true))
			return
		}
		if inside {
			httpwrap.WriteError(w, r, errInvalid("不能将目录复制到自身或其子目录"))
			return
		}
	}

	rows, err := s.database.Query(r.Context(), `
		WITH RECURSIVE sub(id) AS (
			SELECT id FROM nodes WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT n.id FROM nodes n JOIN sub ON n.parent_id = sub.id
			WHERE n.owner_id = ? AND n.deleted_at IS NULL
		)
		SELECT `+nodeSelectColumns+`, COALESCE(n.object_id, '')
		FROM nodes n WHERE n.id IN (SELECT id FROM sub)
		ORDER BY n.kind DESC, n.created_at ASC
	`, id, p.UserID, p.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询复制范围失败", true))
		return
	}
	byID := make(map[string]*copyNodeRow)
	var rootRow *copyNodeRow
	for rows.Next() {
		var raw struct {
			Node       domain.NodeDTO
			Original   string
			DeletedAt  sql.NullString
			PurgeAt    sql.NullString
			ObjectID   string
			sizeRaw    int64
			tagsRaw    string
			metaRaw    string
			starredInt int
			lockedInt  int
		}
		if err := rows.Scan(
			&raw.Node.ID, &raw.Node.ParentID, &raw.Node.DisplayName, &raw.Node.Kind, &raw.Node.FileType, &raw.Node.MediaKind,
			&raw.Node.Version, &raw.Node.PolicyID, &raw.Node.PolicyName,
			&raw.sizeRaw, &raw.Node.SHA256, &raw.Node.ETag, &raw.Node.MimeType, &raw.tagsRaw, &raw.metaRaw,
			&raw.starredInt, &raw.lockedInt, &raw.Node.FolderColor, &raw.Node.FolderEmoji, &raw.Original,
			&raw.DeletedAt, &raw.PurgeAt, &raw.Node.CreatedAt, &raw.Node.UpdatedAt, &raw.ObjectID,
		); err != nil {
			rows.Close()
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析复制节点失败", true))
			return
		}
		raw.Node.SizeBytes = domain.FormatBytesString(raw.sizeRaw)
		raw.Node.Tags = []string{}
		raw.Node.CustomMeta = map[string]string{}
		raw.Node.Starred = raw.starredInt != 0
		raw.Node.Locked = raw.lockedInt != 0
		row := &copyNodeRow{Node: &raw.Node, ObjectID: raw.ObjectID}
		byID[raw.Node.ID] = row
		if raw.Node.ID == id {
			rootRow = row
		}
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil || rootRow == nil || byID[id] == nil {
		httpwrap.WriteError(w, r, errNotFound())
		return
	}
	children := make(map[string][]*copyNodeRow)
	for _, row := range byID {
		if row.Node.ID != id {
			children[row.Node.ParentID] = append(children[row.Node.ParentID], row)
		}
	}

	var copyRootName string
	if req.DisplayName != nil && strings.TrimSpace(*req.DisplayName) != "" {
		copyRootName, _ = normalizeName(*req.DisplayName)
		conflict, err := s.nameConflict(r.Context(), p.UserID, targetParent, copyRootName, "")
		if err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true))
			return
		}
		if conflict {
			httpwrap.WriteError(w, r, errConflict("目标目录下已存在同名项目"))
			return
		}
	} else {
		base := source.DisplayName
		candidate := base
		if targetParent == source.ParentID {
			candidate = base + " (副本)"
		}
		for i := 0; i < 1000; i++ {
			conflict, err := s.nameConflict(r.Context(), p.UserID, targetParent, norm.NFC.String(candidate), "")
			if err != nil {
				httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true))
				return
			}
			if !conflict {
				break
			}
			if i == 0 && targetParent != source.ParentID {
				candidate = base + " (副本)"
			} else {
				candidate = fmt.Sprintf("%s (副本 %d)", base, i+1)
			}
		}
		copyRootName = candidate
	}

	type stagedCopy struct {
		old          *copyNodeRow
		newID        string
		parentNewID  string
		displayName  string
		normName     string
		isFolder     bool
		policyID     string
		nodePolicyID string
		storageKey   string
		mimeType     string
		sha256       string
		etag         string
		sizeBytes    int64
	}
	rootDisplay, rootNorm := normalizeName(copyRootName)
	rootSrc := &stagedCopy{
		old: rootRow, newID: newID("node"), parentNewID: targetParent,
		displayName: rootDisplay, normName: rootNorm,
		isFolder: rootRow.Node.Kind == "folder" || rootRow.Node.FileType == "folder",
	}
	order := []*stagedCopy{rootSrc}
	bySource := map[string]*stagedCopy{id: rootSrc}
	queueIDs := []string{id}
	for len(queueIDs) > 0 {
		oldID := queueIDs[0]
		queueIDs = queueIDs[1:]
		parentSrc := bySource[oldID]
		for _, ch := range children[oldID] {
			disp, normName := normalizeName(ch.Node.DisplayName)
			src := &stagedCopy{
				old: ch, newID: newID("node"), parentNewID: parentSrc.newID,
				displayName: disp, normName: normName,
				isFolder: ch.Node.Kind == "folder" || ch.Node.FileType == "folder",
			}
			bySource[ch.Node.ID] = src
			order = append(order, src)
			queueIDs = append(queueIDs, ch.Node.ID)
		}
	}

	type copiedBlobRef struct{ policyID, storageKey string }
	var copiedBlobs []copiedBlobRef
	cleanupCopied := func() {
		for _, b := range copiedBlobs {
			driver, apiErr := domain.DriverForIO(r.Context(), s.storageReg, b.policyID)
			if apiErr == nil && driver != nil {
				_ = driver.DeleteObject(r.Context(), b.storageKey)
			}
		}
	}

	now := nowString()
	var totalBytes int64
	for _, src := range order {
		src.nodePolicyID = src.old.Node.PolicyID
		if src.isFolder {
			continue
		}
		var policyID, storageKey, mimeType, sha, etag string
		var size int64
		if err := s.database.QueryRow(r.Context(), `
			SELECT policy_id, storage_key, size_bytes, sha256, etag, mime_type FROM objects WHERE id = ?
		`, src.old.ObjectID).Scan(&policyID, &storageKey, &size, &sha, &etag, &mimeType); err != nil {
			cleanupCopied()
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "复制失败", true))
			return
		}
		driver, apiErr := domain.DriverForIO(r.Context(), s.storageReg, policyID)
		if apiErr != nil {
			cleanupCopied()
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		if driver == nil {
			cleanupCopied()
			httpwrap.WriteError(w, r, errStorageUnavailable("复制存储对象失败"))
			return
		}
		dstKey := "c/" + p.UserID + "/" + src.newID
		copiedBlobs = append(copiedBlobs, copiedBlobRef{policyID: policyID, storageKey: dstKey})
		meta, err := driver.CopyObject(r.Context(), storageKey, dstKey)
		if err != nil || meta == nil {
			cleanupCopied()
			httpwrap.WriteError(w, r, errStorageUnavailable("复制存储对象失败"))
			return
		}
		if meta.SizeBytes == 0 && size != 0 {
			meta.SizeBytes = size
		}
		if meta.SHA256 == "" {
			meta.SHA256 = sha
		}
		if meta.ETag == "" {
			meta.ETag = etag
		}
		if meta.StorageKey == "" {
			meta.StorageKey = dstKey
		}
		src.policyID = policyID
		src.storageKey = meta.StorageKey
		src.mimeType = mimeType
		src.sha256 = meta.SHA256
		src.etag = meta.ETag
		src.sizeBytes = meta.SizeBytes
		totalBytes += meta.SizeBytes
	}

	if apiErr := s.authSvc.AdjustUsedQuota(r.Context(), p.UserID, totalBytes); apiErr != nil {
		cleanupCopied()
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	err = s.database.WithTx(r.Context(), func(tx *db.Tx) error {
		if ae := CheckDAVLock(r.Context(), tx, p.UserID, targetParent, false); ae != nil {
			return ae
		}
		for _, src := range order {
			if src.isFolder {
				etag := computeETag(src.newID, 1, now, src.displayName)
				if _, err := tx.Exec(r.Context(), `
					INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
						version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
						starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, 'folder', 'folder', '', 1, NULL, ?, 0, '', ?, '', '[]', '{}', 0, 0, ?, ?, '', NULL, NULL, ?, ?)
				`, src.newID, p.UserID, p.UserID, src.parentNewID, src.displayName, src.normName, src.nodePolicyID, etag,
					src.old.Node.FolderColor, src.old.Node.FolderEmoji, now, now); err != nil {
					return err
				}
				continue
			}
			newObjID := newID("obj")
			if ae := s.checkWritePolicyTx(r.Context(), tx, p.UserID, src.policyID, src.mimeType, src.sizeBytes, ""); ae != nil {
				return ae
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)
			`, newObjID, src.policyID, src.storageKey, src.sizeBytes, src.sha256, src.etag, src.mimeType, now); err != nil {
				return err
			}
			nodeETag := src.etag
			if nodeETag == "" {
				nodeETag = computeETag(src.newID, 1, now, src.displayName)
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
					version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
					starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, 'file', ?, ?, 1, ?, ?, ?, ?, ?, ?, '[]', '{}', 0, 0, '', '', '', NULL, NULL, ?, ?)
			`, src.newID, p.UserID, p.UserID, src.parentNewID, src.displayName, src.normName,
				normalizeFileType(src.old.Node.FileType), src.old.Node.MediaKind, newObjID, src.nodePolicyID,
				src.sizeBytes, src.sha256, nodeETag, src.mimeType, now, now); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO node_versions (id, node_id, version_no, object_id, size_bytes, sha256, etag, author_id, note, created_at)
				VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'copy', ?)
			`, newID("ver"), src.newID, newObjID, src.sizeBytes, src.sha256, nodeETag, p.UserID, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		cleanupCopied()
		if totalBytes > 0 {
			_ = s.authSvc.AdjustUsedQuota(r.Context(), p.UserID, -totalBytes)
		}
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "复制失败"))
		return
	}
	newRootID := rootSrc.newID
	copied, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, newRootID, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r.Context(), r, p, "file.copy", "node", newRootID, map[string]any{
		"source_node_id": id, "target_parent_id": targetParent, "size_bytes": totalBytes,
	})
	httpwrap.WriteJSON(w, r, http.StatusCreated, copied)
}

func normalizeFileType(ft string) string {
	switch ft {
	case "folder", "image", "pdf", "doc", "code", "video", "archive":
		return ft
	default:
		return "doc"
	}
}

func (s *Service) loadObjectForNode(ctx context.Context, ownerID, nodeID string) (*domain.NodeDTO, string, string, int64, string, *domain.APIError) {
	node, _, apiErr := s.loadOwnedNode(ctx, ownerID, nodeID, false)
	if apiErr != nil {
		return nil, "", "", 0, "", apiErr
	}
	var objectID string
	if err := s.database.QueryRow(ctx, `SELECT COALESCE(object_id, '') FROM nodes WHERE id = ? AND owner_id = ?`, nodeID, ownerID).Scan(&objectID); err != nil || objectID == "" {
		return nil, "", "", 0, "", errNotFound()
	}
	var policyID, storageKey, mimeType string
	var size int64
	err := s.database.QueryRow(ctx, `SELECT policy_id, storage_key, size_bytes, mime_type FROM objects WHERE id = ?`, objectID).Scan(&policyID, &storageKey, &size, &mimeType)
	if err == sql.ErrNoRows {
		return nil, "", "", 0, "", errNotFound()
	}
	if err != nil {
		return nil, "", "", 0, "", statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询对象失败", true)
	}
	if size == 0 {
		if n, err := domain.ParseBytesString(node.SizeBytes); err == nil {
			size = n
		}
	}
	return node, policyID, storageKey, size, mimeType, nil
}

func (s *Service) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	if !s.downloads(w, r) {
		return
	}
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	node, policyID, storageKey, total, mimeType, apiErr := s.loadObjectForNode(r.Context(), p.UserID, r.PathValue("id"))
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if node.Kind == "folder" {
		httpwrap.WriteError(w, r, errInvalid("目录不能下载"))
		return
	}
	driver, apiErr := domain.DriverForIO(r.Context(), s.storageReg, policyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	start, end, isRange, invalid := parseRangeHeader(r.Header.Get("Range"), total)
	if invalid || (total == 0 && isRange) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusRequestedRangeNotSatisfiable, domain.CodeInvalidArgument, "请求范围无效", false))
		return
	}
	length := int64(0)
	if total > 0 {
		length = end - start + 1
	}
	rc, _, err := driver.OpenRange(r.Context(), storageKey, start, length)
	if err != nil || rc == nil {
		httpwrap.WriteError(w, r, errStorageUnavailable("读取存储对象失败"))
		return
	}
	defer rc.Close()
	if linkID := r.PathValue("link_id"); linkID != "" && r.Method != "HEAD" {
		if db.Changed(s.database.Exec(r.Context(), `UPDATE direct_links SET downloads=downloads+1 WHERE id=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>?) AND (max_downloads=0 OR downloads<max_downloads)`, linkID, domain.NowUTC())) != nil {
			httpwrap.WriteError(w, r, errNotFound())
			return
		}
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": sanitizeFilename(node.DisplayName)}))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	status := http.StatusOK
	if isRange {
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}
	w.WriteHeader(status)
	if length > 0 && r.Method != "HEAD" {
		_, _ = io.Copy(httpwrap.ThrottleDownload(r, s.database, p.UserID, w), io.LimitReader(rc, length))
	}
}

func previewContentType(head []byte, declared string) string {
	sniffed := strings.ToLower(http.DetectContentType(head))
	decl := strings.ToLower(strings.TrimSpace(declared))
	headLower := strings.ToLower(string(head))
	active := strings.HasPrefix(sniffed, "text/html") ||
		strings.Contains(sniffed, "svg") ||
		strings.Contains(decl, "svg") ||
		strings.Contains(sniffed, "javascript") ||
		strings.Contains(decl, "javascript") ||
		strings.Contains(headLower, "<svg") ||
		strings.Contains(headLower, "<!doctype html") ||
		strings.Contains(headLower, "<html")
	if active {
		return "text/plain; charset=utf-8"
	}
	if sniffed == "" {
		return "application/octet-stream"
	}
	return sniffed
}

func (s *Service) handlePreviewFile(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	node, policyID, storageKey, total, mimeType, apiErr := s.loadObjectForNode(r.Context(), p.UserID, r.PathValue("id"))
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if node.Kind == "folder" {
		httpwrap.WriteError(w, r, errInvalid("目录不能预览"))
		return
	}
	driver, apiErr := domain.DriverForIO(r.Context(), s.storageReg, policyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	sniffLen := int64(512)
	if total < sniffLen {
		sniffLen = total
	}
	var head []byte
	if sniffLen > 0 {
		rc, _, err := driver.OpenRange(r.Context(), storageKey, 0, sniffLen)
		if err != nil || rc == nil {
			httpwrap.WriteError(w, r, errStorageUnavailable("读取存储对象失败"))
			return
		}
		head = make([]byte, sniffLen)
		nread, _ := io.ReadFull(rc, head)
		head = head[:nread]
		_ = rc.Close()
	}
	contentType := previewContentType(head, mimeType)
	start, end, isRange, invalid := parseRangeHeader(r.Header.Get("Range"), total)
	if invalid || (total == 0 && isRange) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusRequestedRangeNotSatisfiable, domain.CodeInvalidArgument, "请求范围无效", false))
		return
	}
	length := int64(0)
	if total > 0 {
		length = end - start + 1
	}
	rc, _, err := driver.OpenRange(r.Context(), storageKey, start, length)
	if err != nil || rc == nil {
		httpwrap.WriteError(w, r, errStorageUnavailable("读取存储对象失败"))
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": sanitizeFilename(node.DisplayName)}))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	status := http.StatusOK
	if isRange {
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}
	w.WriteHeader(status)
	if length > 0 && r.Method != "HEAD" {
		_, _ = io.Copy(httpwrap.ThrottleDownload(r, s.database, p.UserID, w), io.LimitReader(rc, length))
	}
}
