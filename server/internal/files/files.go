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
	"maps"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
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
	if scope != "folder" && scope != "all" && !(browse && scope == "tree") {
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
	} else if scope == "tree" && parentID != "root" {
		// Traverse folders only. A nonmatching folder can have matching files.
		where = append(where, `n.parent_id IN (
			WITH RECURSIVE folders(id) AS (
				SELECT id FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL
				UNION ALL
				SELECT c.id FROM nodes c JOIN folders f ON c.parent_id=f.id
				WHERE c.owner_id=? AND c.kind='folder' AND c.deleted_at IS NULL
			) SELECT id FROM folders)`)
		args = append(args, parentID, p.UserID, p.UserID)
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
		for _, key := range []string{"extension", "updated_from", "updated_before", "preview_only"} {
			if q.Has(key) {
				binding = append(binding, key, q.Get(key))
			}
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
	ctx := r.Context()
	action := "file.update"
	if parentID != node.ParentID {
		action = "file.move"
	} else if displayName != node.DisplayName {
		action = "file.rename"
	}
	details := map[string]any{"parent_id": parentID, "display_name": displayName, "version": newVersion}
	operationID := ""
	metadata := req.Tags != nil || req.Locked != nil || req.CustomMeta != nil || req.FolderColor != nil || req.FolderEmoji != nil
	starOnly := action == "file.update" && starred != node.Starred
	relocated := action != "file.update" && starred == node.Starred
	if !metadata && (starOnly || relocated) {
		operationID = newID("op")
		details = operationDetails(node.DisplayName, node.ParentID, node.Starred, displayName, parentID, starred, newVersion, 1)
	}
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		res, err := tx.Exec(ctx, `
		UPDATE nodes SET parent_id = ?, display_name = ?, normalized_name = ?, version = version + 1, etag = ?,
			tags_json = ?, custom_meta_json = ?, starred = ?, locked = ?, folder_color = ?, folder_emoji = ?, updated_at = ?
		WHERE id = ? AND owner_id = ? AND version = ? AND deleted_at IS NULL
	`, parentID, displayName, normName, etag, string(tagsJSON), string(metaJSON),
			b2i(starred), b2i(locked), folderColor, folderEmoji, now, node.ID, p.UserID, node.Version)
		if err != nil {
			if uniqueViolation(err) {
				return errConflict("同一目录下已存在同名项目")
			}
			return err
		}
		if affected, err := res.RowsAffected(); err != nil {
			return err
		} else if affected == 0 {
			return versionConflict()
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{
			ActorID: p.UserID, ActorRole: p.Role, TargetType: "node", TargetID: node.ID, Action: action,
			RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx), Details: details,
			FileOperationID: operationID, OccurredAt: now,
		})
	})
	if err != nil {
		if ae, ok := err.(*domain.APIError); ok {
			httpwrap.WriteError(w, r, ae)
		} else {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "更新文件失败", true))
		}
		return
	}
	updated, _, apiErr := s.loadOwnedNode(ctx, p.UserID, node.ID, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		*domain.NodeDTO
		OperationID string `json:"operation_id,omitempty"`
	}{updated, operationID})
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
	keepID := r.URL.Query().Get("keep_id")
	guarded := r.Pattern == "DELETE /api/v1/files/{id}" && (keepID != "" || r.Header.Get("If-Match") != "")
	if guarded && (!matchIfMatch(r.Header.Values("If-Match"), formatVersionETag(node.Version)) || keepID == id) {
		httpwrap.WriteError(w, r, versionConflict())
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
		if guarded {
			// Space cleanup must not trash a newer revision or the last
			// remaining copy if the chosen original has changed since listing.
			var current string
			query := `SELECT n.id FROM nodes n WHERE n.owner_id=? AND n.id=? AND n.deleted_at IS NULL AND n.version=?`
			args := []any{p.UserID, id, node.Version}
			if keepID != "" {
				query += ` AND n.kind='file' AND TRIM(n.sha256)<>'' AND EXISTS (
					SELECT 1 FROM nodes k WHERE k.id=? AND k.owner_id=n.owner_id AND k.kind='file'
					AND k.deleted_at IS NULL AND k.size_bytes=n.size_bytes AND LOWER(TRIM(k.sha256))=LOWER(TRIM(n.sha256)))`
				args = append(args, keepID)
			}
			if err := tx.QueryRow(r.Context(), tx.ForUpdate(query), args...).Scan(&current); err != nil {
				if err == sql.ErrNoRows {
					return versionConflict()
				}
				return err
			}
		}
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
	s.recordAudit(r.Context(), r, p, "file.trash", "node", id, map[string]any{"subtree_count": len(ids), "purge_at": purgeAt, "original_parent_id": node.ParentID, "display_name": node.DisplayName, "deleted_at": now})
	httpwrap.WriteNoContent(w, r)
}

func (s *Service) handleCopyFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	source, _, apiErr := s.loadOwnedNode(ctx, p.UserID, id, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	value := strings.TrimSpace(r.Header.Get("If-Match"))
	ifMatch := r.Method == http.MethodPost && value != ""
	if ifMatch {
		h := strings.Trim(strings.TrimPrefix(value, "W/"), "\" ")
		if h != strings.Trim(source.ETag, "\" ") && h != strconv.Itoa(source.Version) {
			httpwrap.WriteError(w, r, versionConflict())
			return
		}
	}
	var req struct {
		TargetParentID string `json:"target_parent_id"`
		ParentID       string `json:"parent_id"`
		DisplayName    string `json:"display_name"`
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
	targetParent, apiErr = s.validateParent(ctx, p.UserID, targetParent)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if ae := CheckDAVLock(ctx, s.database, p.UserID, targetParent, false); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if source.Kind == "folder" {
		inside, err := s.isDescendantOrSelf(ctx, p.UserID, targetParent, source.ID)
		if err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查目标目录失败", true))
			return
		}
		if inside {
			httpwrap.WriteError(w, r, errInvalid("不能将目录复制到自身或其子目录"))
			return
		}
	}

	plan, err := s.ownCopyPlan(ctx, p.UserID, source, targetParent, strings.TrimSpace(req.DisplayName))
	var b copyBatch
	if err == nil {
		jobID, e := s.queueCopy(r, plan)
		if e != nil {
			httpwrap.WriteError(w, r, asAPIError(e, 500, domain.CodeInternalError, "提交复制任务失败"))
			return
		}
		if jobID != "" {
			httpwrap.WriteJSON(w, r, 202, map[string]string{"job_id": jobID})
			return
		}
		b, err = s.planBatch(ctx, p.UserID, plan, false, nil)
		if err == nil {
			if ifMatch {
				b.match = source
			}
			err = s.publishCopy(ctx, p.UserID, b)
		}
	}
	if err != nil {
		ae := asAPIError(err, 500, domain.CodeInternalError, "复制失败")
		if r.Method == "COPY" && ae.Code == domain.CodeNameConflict {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		httpwrap.WriteError(w, r, ae)
		return
	}
	copiedID, total := b.tree[0].id, b.total
	copied, _, apiErr := s.loadOwnedNode(ctx, p.UserID, copiedID, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(ctx, r, p, "file.copy", "node", copiedID, map[string]any{
		"source_node_id": id, "target_parent_id": targetParent, "size_bytes": total, "display_name": copied.DisplayName,
	})
	httpwrap.WriteJSON(w, r, http.StatusCreated, copied)
}

func copyCandidate(name string, folder bool, number int) string {
	suffix := " (副本)"
	if number > 1 {
		suffix = fmt.Sprintf(" (副本 %d)", number)
	}
	if dot := strings.LastIndexByte(name, '.'); !folder && dot > 0 && dot < len(name)-1 {
		return name[:dot] + suffix + name[dot:]
	}
	return name + suffix
}

func (s *Service) copyRootName(ctx context.Context, uid, parent string, source *domain.NodeDTO, requested string) (string, error) {
	base, _ := normalizeName(source.DisplayName)
	if requested != "" {
		base, _ = normalizeName(requested)
	}
	if requested != "" || parent != source.ParentID {
		exists, err := s.nameConflict(ctx, uid, parent, base, "")
		if err != nil || !exists {
			return base, err
		}
		if requested != "" {
			return "", errConflict("目标目录下已存在同名项目")
		}
	}

	return nextCopyName(ctx, s.database, uid, parent, base, source.Kind == "folder", nil)
}

// Probe the active-name index in growing batches, in candidate order.
func nextCopyName(ctx context.Context, q db.Reader, uid, parent, base string, folder bool, reserved map[string]bool) (string, error) {
	const limit = 1000
	for first, batch := 1, 8; first <= limit; batch *= 4 {
		count := min(batch, limit-first+1)
		names := make([]string, 0, count)
		args := []any{uid, parent}
		for first <= limit && len(names) < count {
			name := copyCandidate(base, folder, first)
			first++
			if !reserved[name] {
				names = append(names, name)
				args = append(args, name)
			}
		}
		if len(names) == 0 {
			break
		}
		rows, err := q.Query(ctx, `
			SELECT normalized_name FROM nodes WHERE owner_id = ? AND parent_id = ?
			AND deleted_at IS NULL AND normalized_name IN (`+placeholders(len(names))+`)`, args...)
		if err != nil {
			return "", err
		}
		taken := make(map[string]bool, count)
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return "", err
			}
			taken[name] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return "", err
		}
		for _, name := range names {
			if !taken[name] {
				return name, nil
			}
		}
	}
	return "", errConflict("副本名称已用尽，请指定其他名称")
}

type copyNodeRow struct {
	id, parent, name, normalized          string
	kind, fileType, mediaKind             string
	nodePolicy, color, emoji              string
	policy, sourcePolicy, sourceKey, mime string
	object                                domain.ObjectMeta
}

// A stable parent-first order lets a resumed task match checkpoints by position.
func (s *Service) copyTree(ctx context.Context, q db.Reader, uid, id string) ([]SharedEntry, error) {
	query := `
		WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM nodes WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT n.id, sub.depth + 1 FROM nodes n JOIN sub ON n.parent_id = sub.id
			WHERE n.owner_id = ? AND n.deleted_at IS NULL
		)
		SELECT n.id, n.parent_id, n.display_name, n.kind, n.file_type, n.media_kind,
			n.version,n.policy_id, n.folder_color, n.folder_emoji, COALESCE(o.policy_id, ''), COALESCE(o.storage_key, ''),
			COALESCE(o.mime_type, ''), COALESCE(NULLIF(o.size_bytes, 0), n.size_bytes), COALESCE(o.sha256, ''), COALESCE(o.etag, '')
		FROM sub JOIN nodes n ON n.id = sub.id LEFT JOIN objects o ON o.id = n.object_id
		ORDER BY sub.depth,n.id`
	if _, ok := q.(*db.Tx); ok && s.database.Dialect == db.DialectPostgres {
		query += " FOR SHARE OF n"
	}
	rows, err := q.Query(ctx, query, id, uid, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []SharedEntry
	for rows.Next() {
		var n SharedEntry
		if err := rows.Scan(&n.ID, &n.ParentID, &n.Name, &n.Kind, &n.FileType, &n.MediaKind,
			&n.Version, &n.NodePolicy, &n.Color, &n.Emoji, &n.Policy, &n.Object.StorageKey, &n.Mime,
			&n.Object.SizeBytes, &n.Object.SHA256, &n.Object.ETag); err != nil {
			return nil, err
		}
		if n.Kind == "folder" || n.FileType == "folder" {
			n.Kind, n.FileType, n.MediaKind = "folder", "folder", ""
			n.Object, n.Mime = domain.ObjectMeta{}, ""
		} else if n.Object.StorageKey == "" {
			return nil, errStorageUnavailable("源文件存储对象不可用")
		}
		entries = append(entries, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errNotFound()
	}
	return entries, nil
}

func (n *copyNodeRow) insert(ctx context.Context, tx *db.Tx, uid, now, autoBase string) error {
	var objectID any
	if n.kind == "file" {
		objectID = newID("obj")
		if _, err := tx.Exec(ctx, `
			INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)
		`, objectID, n.policy, n.object.StorageKey, n.object.SizeBytes, n.object.SHA256, n.object.ETag, n.mime, now); err != nil {
			return err
		}
	}
	var etag string
	for {
		etag = n.object.ETag
		if etag == "" {
			etag = computeETag(n.id, 1, now, n.name)
		}
		res, err := tx.Exec(ctx, `
			INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
				object_id, policy_id, size_bytes, sha256, etag, mime_type, folder_color, folder_emoji, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (owner_id, parent_id, normalized_name) WHERE deleted_at IS NULL DO NOTHING
		`, n.id, uid, uid, n.parent, n.name, n.normalized, n.kind, n.fileType, n.mediaKind, objectID, n.nodePolicy,
			n.object.SizeBytes, n.object.SHA256, etag, n.mime, n.color, n.emoji, now, now)
		if err != nil {
			return err
		}
		if changed, err := res.RowsAffected(); err != nil {
			return err
		} else if changed == 1 {
			break
		}
		// Another copy may have claimed the name while the blobs were in flight.
		if autoBase == "" {
			return errConflict("目标目录下已存在同名项目")
		}
		name, err := nextCopyName(ctx, tx, uid, n.parent, autoBase, n.kind == "folder", nil)
		if err != nil {
			return err
		}
		n.name, n.normalized = normalizeName(name)
		autoBase = ""
	}
	if objectID != nil {
		_, err := tx.Exec(ctx, `
			INSERT INTO node_versions (id, node_id, version_no, object_id, size_bytes, sha256, etag, author_id, note, created_at)
			VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'copy', ?)
		`, newID("ver"), n.id, objectID, n.object.SizeBytes, n.object.SHA256, etag, uid, now)
		return err
	}
	return nil
}

// A policy lock protects the capacity snapshot for all files using that policy.
func (s *Service) checkCopyPolicies(ctx context.Context, tx *db.Tx, uid string, files map[string][]*copyNodeRow) error {
	for _, policy := range slices.Sorted(maps.Keys(files)) {
		var locked string
		err := tx.QueryRow(ctx, s.forUpdate("SELECT id FROM storage_policies WHERE id=? AND enabled=1"), policy).Scan(&locked)
		if err == sql.ErrNoRows {
			return policyDenied()
		}
		if err != nil {
			return errStorageUnavailable("锁定存储策略失败")
		}
		rules, ae := s.writeRules(ctx, tx, uid, policy, "", false)
		if ae != nil {
			return ae
		}
		for _, n := range files[policy] {
			if ae := rules[0].Check(n.mime, n.object.SizeBytes); ae != nil {
				return ae
			}
			rules[0].Free -= n.object.SizeBytes
		}
	}
	return nil
}

func (s *Service) ownCopyPlan(ctx context.Context, uid string, source *domain.NodeDTO, parent, requested string) (copyPlan, error) {
	var plan copyPlan
	name, err := s.copyRootName(ctx, uid, parent, source, requested)
	if err != nil {
		return plan, err
	}
	entries, err := s.copyTree(ctx, s.database, uid, source.ID)
	if err != nil {
		return plan, err
	}
	if entries[0].Version != source.Version {
		return plan, versionConflict()
	}
	plan = copyPlan{Parent: parent, Name: name, Source: entries}
	if requested == "" {
		plan.AutoBase, _ = normalizeName(source.DisplayName)
	}
	return plan, nil
}

type copyBatch struct {
	job      *copyWork
	tree     []*copyNodeRow
	total    int64
	autoBase string
	match    *domain.NodeDTO
	shared   bool
	finish   func(*db.Tx, string) error
}

func (s *Service) checkCopyParent(ctx context.Context, q db.Reader, uid, parent string, shared bool) *domain.APIError {
	if parent == "root" {
		return nil
	}
	query := "SELECT locked FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL"
	if _, ok := q.(*db.Tx); ok {
		query = s.forUpdate(query)
	}
	var locked bool
	err := q.QueryRow(ctx, query, parent, uid).Scan(&locked)
	if err == sql.ErrNoRows {
		return errInvalid("目标目录已变化")
	}
	if err != nil {
		return statusErr(500, domain.CodeInternalError, "查询目标目录失败", true)
	}
	if shared && locked {
		return fileLocked()
	}
	return nil
}

func (n *copyNodeRow) transfer(ctx context.Context, src, dst domain.StorageDriver) error {
	var meta *domain.ObjectMeta
	var err error
	samePolicy := n.sourcePolicy == n.policy
	if samePolicy {
		meta, err = dst.CopyObject(ctx, n.sourceKey, n.object.StorageKey)
	} else {
		body, e := openPolicyObject(ctx, src, n.sourceKey, n.object.SizeBytes)
		if e != nil {
			return e
		}
		defer body.Close()
		meta, err = dst.PutObject(ctx, n.object.StorageKey, n.mime, body, n.object.SizeBytes)
	}
	if meta != nil && meta.StorageKey != "" {
		n.object.StorageKey = meta.StorageKey
	}
	if err != nil || meta == nil {
		return errStorageUnavailable("复制存储对象失败")
	}
	// Server-side copies on S3 and WebDAV omit the size. PutObject reports it.
	if (!samePolicy || meta.SizeBytes != 0) && meta.SizeBytes != n.object.SizeBytes {
		return errStorageUnavailable("复制对象大小不一致")
	}
	if meta.SHA256 != "" {
		n.object.SHA256 = meta.SHA256
	}
	if meta.ETag != "" || !samePolicy {
		n.object.ETag = meta.ETag
	}
	return nil
}

func (s *Service) publishCopy(ctx context.Context, uid string, b copyBatch) error {
	root := b.tree[0]
	op := newID("copy")
	reserve := b.total > 0 || b.shared || b.job != nil
	if b.job != nil {
		op = b.job.op
	} else if reserve {
		if ae := s.authSvc.ReserveQuota(ctx, uid, op, b.total); ae != nil {
			return ae
		}
	}

	drivers := make(map[string]domain.StorageDriver)
	driverFor := func(policy string) (domain.StorageDriver, error) {
		if d := drivers[policy]; d != nil {
			return d, nil
		}
		d, ae := domain.DriverForIO(ctx, s.storageReg, policy)
		if ae != nil {
			return nil, ae
		}
		if d == nil {
			return nil, errStorageUnavailable("复制存储对象失败")
		}
		drivers[policy] = d
		return d, nil
	}
	staged := make(map[string][]*copyNodeRow)
	committed := false
	defer func() {
		if committed || b.job != nil {
			return
		}
		cleanup := context.WithoutCancel(ctx)
		if reserve {
			_ = s.authSvc.ReleaseQuota(cleanup, uid, op)
		}
		for policy, files := range staged {
			for _, n := range files {
				_ = drivers[policy].DeleteObject(cleanup, n.object.StorageKey)
			}
		}
	}()

	for pos, n := range b.tree {
		if n.kind == "folder" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if b.job != nil {
			if saved, ok := b.job.done[pos]; ok {
				n.object = saved.object
				staged[n.policy] = append(staged[n.policy], n)
				continue
			}
		}
		src, err := driverFor(n.sourcePolicy)
		if err != nil {
			return err
		}
		dst, err := driverFor(n.policy)
		if err != nil {
			return err
		}
		// A failed or canceled copy may already have written the destination.
		staged[n.policy] = append(staged[n.policy], n)
		if b.job != nil {
			n.object.StorageKey = "copy-jobs/" + uid + "/" + n.id
			err = b.job.write(ctx, pos, n, src, dst)
		} else {
			n.object.StorageKey = "c/" + uid + "/" + n.id
			err = n.transfer(ctx, src, dst)
		}
		if err != nil {
			return err
		}
	}
	if b.job != nil {
		if err := b.job.report(ctx, "publish"); err != nil {
			return err
		}
	}

	now := nowString()
	var quotaHandled bool
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var free int64
		if err := tx.QueryRow(ctx, s.forUpdate("SELECT quota_limit_bytes-quota_used_bytes-quota_reserved_bytes FROM users WHERE id=? AND status='active'"), uid).Scan(&free); err != nil {
			return err
		}
		if reserve && free < 0 {
			return errQuota("可用空间不足")
		}
		if ae := CheckDAVLock(ctx, tx, uid, root.parent, false); ae != nil {
			return ae
		}
		if err := s.checkCopyPolicies(ctx, tx, uid, staged); err != nil {
			return err
		}
		if source := b.match; source != nil {
			var version int
			err := tx.QueryRow(ctx, s.forUpdate("SELECT version FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL"), source.ID, uid).Scan(&version)
			if err == sql.ErrNoRows || err == nil && version != source.Version {
				return versionConflict()
			}
			if err != nil {
				return err
			}
		}
		if ae := s.checkCopyParent(ctx, tx, uid, root.parent, b.shared); ae != nil {
			return ae
		}
		if b.shared && root.kind == "folder" && len(staged[root.nodePolicy]) == 0 {
			if _, ae := s.folderPolicyID(ctx, tx, uid, root.nodePolicy); ae != nil {
				return ae
			}
		}
		for _, n := range b.tree {
			var autoBase string
			if n == root {
				autoBase = b.autoBase
			}
			if err := n.insert(ctx, tx, uid, now, autoBase); err != nil {
				return err
			}
		}
		if reserve {
			var err error
			quotaHandled, err = s.commitQuotaInTx(ctx, tx, uid, op, b.total, now)
			if err != nil {
				return err
			}
			if (b.shared || b.job != nil) && !quotaHandled {
				return errQuota("配额预留失效")
			}
		}
		if b.job != nil {
			return b.job.finish(ctx, tx, root)
		}
		if b.finish != nil {
			return b.finish(tx, root.id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	committed = true
	if reserve && !quotaHandled {
		if ae := s.authSvc.CommitQuota(context.WithoutCancel(ctx), uid, op, b.total); ae != nil {
			return ae
		}
	}
	return nil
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

type downloadSnapshot struct {
	nodeTag     string
	kind        string
	displayName string
	version     int
	policyID    string
	storageKey  string
	size        int64
	mimeType    string
}

func (s *Service) loadDownloadSnapshot(ctx context.Context, ownerID, nodeID string) (*downloadSnapshot, *domain.APIError) {
	var snap downloadSnapshot
	var objectID string
	var objSize, nodeSize int64
	err := s.database.QueryRow(ctx, `
		SELECT n.kind, n.display_name, n.version, n.size_bytes,n.etag,
			COALESCE(o.id, ''), COALESCE(o.policy_id, ''), COALESCE(o.storage_key, ''), COALESCE(o.size_bytes, 0), COALESCE(o.mime_type, '')
		FROM nodes n
		LEFT JOIN objects o ON o.id = n.object_id
		WHERE n.id = ? AND n.owner_id = ? AND n.deleted_at IS NULL
	`, nodeID, ownerID).Scan(
		&snap.kind, &snap.displayName, &snap.version, &nodeSize, &snap.nodeTag,
		&objectID, &snap.policyID, &snap.storageKey, &objSize, &snap.mimeType,
	)
	if err == sql.ErrNoRows {
		return nil, errNotFound()
	}
	if err != nil {
		return nil, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询对象失败", true)
	}
	if snap.kind == "folder" {
		return nil, errInvalid("目录不能下载")
	}
	if objectID == "" || snap.policyID == "" || snap.storageKey == "" {
		return nil, errNotFound()
	}
	snap.size = objSize
	if snap.size == 0 {
		snap.size = nodeSize
	}
	return &snap, nil
}

func formatVersionETag(version int) string {
	return `"` + strconv.Itoa(version) + `"`
}

func trimOWS(s string) string {
	return strings.Trim(s, " \t")
}

// scanEntityTag parses one RFC 9110 entity-tag at the start of s.
func scanEntityTag(s string) (opaque string, weak bool, rest string, ok bool) {
	if strings.HasPrefix(s, "W/") {
		weak = true
		s = s[2:]
	}
	if len(s) < 2 || s[0] != '"' {
		return "", false, "", false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if b == '"' {
			return s[:i+1], weak, s[i+1:], true
		}
		if !(b == 0x21 || (b >= 0x23 && b <= 0x7E) || b >= 0x80) {
			return "", false, "", false
		}
	}
	return "", false, "", false
}

// matchIfMatch evaluates RFC 9110 If-Match using strong comparison.
func matchIfMatch(values []string, currentETag string) bool {
	if len(values) == 0 {
		return true
	}
	raw := trimOWS(strings.Join(values, ","))
	if raw == "" {
		return false
	}
	if raw == "*" {
		return true
	}
	matched := false
	hasElement := false
	s := raw
	for len(s) > 0 {
		s = trimOWS(s)
		if len(s) == 0 {
			break
		}
		if s[0] == ',' {
			s = s[1:]
			continue
		}
		opaque, weak, rest, ok := scanEntityTag(s)
		if !ok {
			return false
		}
		hasElement = true
		if !weak && opaque == currentETag {
			matched = true
		}
		rest = trimOWS(rest)
		if len(rest) == 0 {
			break
		}
		if rest[0] != ',' {
			return false
		}
		s = rest[1:]
	}
	return hasElement && matched
}

// matchIfRange evaluates RFC 9110 If-Range using strong entity-tag comparison.
func matchIfRange(values []string, currentETag string) bool {
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		return false
	}
	raw := trimOWS(values[0])
	opaque, weak, rest, ok := scanEntityTag(raw)
	return ok && !weak && trimOWS(rest) == "" && opaque == currentETag
}

func (s *Service) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	s.serveDownload(w, r, false)
}

// Paths can resolve to different nodes with the same version number. WebDAV
// clients also reuse the entity tag from PROPFIND for both GET and PUT.
func (s *Service) serveDownload(w http.ResponseWriter, r *http.Request, byPath bool) {
	if !s.downloads(w, r) {
		return
	}
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	snap, apiErr := s.loadDownloadSnapshot(r.Context(), p.UserID, r.PathValue("id"))
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	etag := formatVersionETag(snap.version)
	if byPath && snap.nodeTag != "" {
		etag = `"` + strings.Trim(snap.nodeTag, `"`) + `"`
	}
	w.Header().Set("Cache-Control", "private, no-store, no-transform")
	if !matchIfMatch(r.Header.Values("If-Match"), etag) {
		httpwrap.WriteError(w, r, versionConflict())
		return
	}
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	if rangeHeader != "" && !matchIfRange(r.Header.Values("If-Range"), etag) {
		rangeHeader = ""
	}
	start, end, isRange, invalid := parseRangeHeader(rangeHeader, snap.size)
	if invalid || (snap.size == 0 && isRange) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", snap.size))
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusRequestedRangeNotSatisfiable, domain.CodeInvalidArgument, "请求范围无效", false))
		return
	}
	var policyOptionsJSON string
	if err := s.database.QueryRow(r.Context(), "SELECT options_json FROM storage_policies WHERE id = ?", snap.policyID).Scan(&policyOptionsJSON); err != nil && err != sql.ErrNoRows {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取存储策略失败", true))
		return
	}
	policyOpts := storage.ParseUploadOptionsJSON(policyOptionsJSON)
	linkID := r.PathValue("link_id")
	if linkID != "" && !policyOpts.EnableDirectLink {
		httpwrap.WriteError(w, r, statusErr(http.StatusForbidden, domain.CodePermissionDenied, "当前存储策略已禁用直链访问", false))
		return
	}
	driver, apiErr := domain.DriverForIO(r.Context(), s.storageReg, snap.policyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	mimeType := snap.mimeType
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	length := int64(0)
	if snap.size > 0 {
		length = end - start + 1
	}
	openLen := length
	if r.Method == http.MethodHead && openLen > 1 {
		openLen = 1
	}
	rc, _, err := driver.OpenRange(r.Context(), snap.storageKey, start, openLen)
	if err != nil || rc == nil {
		httpwrap.WriteError(w, r, errStorageUnavailable("读取存储对象失败"))
		return
	}
	defer rc.Close()
	if linkID != "" && r.Method != http.MethodHead {
		if db.Changed(s.database.Exec(r.Context(), `UPDATE direct_links SET downloads=downloads+1 WHERE id=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>?) AND (max_downloads=0 OR downloads<max_downloads)`, linkID, domain.NowUTC())) != nil {
			httpwrap.WriteError(w, r, errNotFound())
			return
		}
	}
	disposition := "attachment"
	if !policyOpts.ForceDownload && !activeDownloadType(mimeType, snap.displayName) {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": sanitizeFilename(snap.displayName)}))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	status := http.StatusOK
	if isRange {
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, snap.size))
	}
	w.WriteHeader(status)
	if length > 0 && r.Method != http.MethodHead {
		_, _ = storage.CopyBuffer(httpwrap.ThrottleDownload(r, s.database, p.UserID, w), io.LimitReader(rc, length))
	}
}

func activeDownloadType(mimeType, name string) bool {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if i := strings.Index(mt, ";"); i >= 0 {
		mt = strings.TrimSpace(mt[:i])
	}
	switch mt {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"application/javascript", "text/javascript", "application/ecmascript", "text/ecmascript":
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".xhtml", ".svg", ".js", ".mjs", ".cjs":
		return true
	}
	return false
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
		_, _ = storage.CopyBuffer(httpwrap.ThrottleDownload(r, s.database, p.UserID, w), io.LimitReader(rc, length))
	}
}
