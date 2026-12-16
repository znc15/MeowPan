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
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if strings.HasPrefix(s, "\"") {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		n, err := strconv.ParseInt(strings.TrimSpace(str), 10, 64)
		if err != nil {
			return fmt.Errorf("invalid byte string: %w", err)
		}
		*f = flexInt64(n)
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid byte number: %w", err)
	}
	*f = flexInt64(n)
	return nil
}

type uploadSession struct {
	ID             string
	UserID         string
	ParentID       string
	DisplayName    string
	NormalizedName string
	PolicyID       string
	StorageKey     string
	DriverUploadID string
	TotalSize      int64
	ChunkSize      int64
	Confirmed      int64
	MimeType       string
	OperationID    string
	Status         string
	ResultNodeID   string
	ExpiresAt      string
	CreatedAt      string
	UpdatedAt      string
}

func (s *Service) loadUploadSession(ctx context.Context, userID, uploadID string) (*uploadSession, error) {
	var u uploadSession
	err := s.database.QueryRow(ctx, `
		SELECT id, user_id, parent_id, display_name, normalized_name, policy_id, storage_key, driver_upload_id,
			total_size_bytes, chunk_size_bytes, confirmed_bytes, mime_type, operation_id, status, result_node_id,
			expires_at, created_at, updated_at
		FROM upload_sessions WHERE id = ? AND user_id = ?
	`, uploadID, userID).Scan(
		&u.ID, &u.UserID, &u.ParentID, &u.DisplayName, &u.NormalizedName, &u.PolicyID, &u.StorageKey, &u.DriverUploadID,
		&u.TotalSize, &u.ChunkSize, &u.Confirmed, &u.MimeType, &u.OperationID, &u.Status, &u.ResultNodeID,
		&u.ExpiresAt, &u.CreatedAt, &u.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, errNotFound()
	}
	if err != nil {
		return nil, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询上传会话失败", true)
	}
	return &u, nil
}

func (s *Service) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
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
		ParentID       string    `json:"parent_id"`
		DisplayName    string    `json:"display_name"`
		TotalSizeBytes flexInt64 `json:"total_size_bytes"`
		MimeType       string    `json:"mime_type"`
		PolicyID       string    `json:"policy_id"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	displayName, normName := normalizeName(req.DisplayName)
	if displayName == "" {
		httpwrap.WriteError(w, r, errInvalid("文件名不能为空"))
		return
	}
	totalSize := int64(req.TotalSizeBytes)
	if totalSize < 0 {
		httpwrap.WriteError(w, r, errInvalid("文件大小无效"))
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
	policyID, driver, policyInfo, apiErr := s.resolvePolicy(r.Context(), p.UserID, req.PolicyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	st, err := db.Settings(r.Context(), s.database, s.cfg)
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	var groupMax int64
	if err := s.database.QueryRow(r.Context(), `SELECT g.max_file_size_bytes FROM groups g JOIN users u ON u.group_id=g.id WHERE u.id=?`, p.UserID).Scan(&groupMax); err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	if totalSize > st.MaxUploadBytes || (groupMax > 0 && totalSize > groupMax) || totalSize > s.policyMaxFileSize(policyInfo) {
		ae := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "文件大小超过存储策略上限", false)
		ae.FieldErrors = map[string]string{"total_size_bytes": "超过策略允许的最大文件大小"}
		httpwrap.WriteError(w, r, ae)
		return
	}
	mimeType := strings.TrimSpace(req.MimeType)
	if mimeType == "" {
		mimeType = sniffMimeByName(displayName, "")
	}
	uploadID := newID("up")
	opID := newID("upq")
	if apiErr := s.authSvc.ReserveQuota(r.Context(), p.UserID, opID, totalSize); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	storageKey := "u/" + p.UserID + "/" + uploadID
	driverUploadID, err := driver.InitMultipart(r.Context(), storageKey, mimeType)
	if err != nil {
		_ = s.authSvc.ReleaseQuota(r.Context(), p.UserID, opID)
		httpwrap.WriteError(w, r, errStorageUnavailable("初始化分片上传失败"))
		return
	}
	chunkSize := st.DefaultChunkBytes
	ttl := 24 * time.Hour
	if s.cfg != nil {
		if s.cfg.UploadSessionTTL > 0 {
			ttl = s.cfg.UploadSessionTTL
		}
	}
	now := time.Now().UTC()
	expiresAt := now.Add(ttl).Format(time.RFC3339Nano)
	nowStr := now.Format(time.RFC3339Nano)
	_, err = s.database.Exec(r.Context(), `
		INSERT INTO upload_sessions (id, user_id, parent_id, display_name, normalized_name, policy_id, storage_key,
			driver_upload_id, total_size_bytes, chunk_size_bytes, confirmed_bytes, mime_type, operation_id, status,
			result_node_id, expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 'open', '', ?, ?, ?)
	`, uploadID, p.UserID, parentID, displayName, normName, policyID, storageKey,
		driverUploadID, totalSize, chunkSize, mimeType, opID, expiresAt, nowStr, nowStr)
	if err != nil {
		_ = driver.AbortMultipart(r.Context(), storageKey, driverUploadID)
		_ = s.authSvc.ReleaseQuota(r.Context(), p.UserID, opID)
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "创建上传会话失败", true))
		return
	}
	result := map[string]any{
		"upload_id":        uploadID,
		"chunk_size_bytes": domain.FormatBytesString(chunkSize),
		"expires_at":       expiresAt,
		"policy_id":        policyID,
		"confirmed_bytes":  domain.FormatBytesString(0),
	}
	s.recordAudit(r.Context(), r, p, "upload.create", "upload", uploadID, map[string]any{
		"parent_id": parentID, "display_name": displayName, "total_size_bytes": totalSize, "policy_id": policyID,
	})
	s.writeIdempotent(w, r, p.UserID, idemKey, reqBody, http.StatusCreated, result)
}

func (s *Service) handleGetUpload(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	u, err := s.loadUploadSession(r.Context(), p.UserID, id)
	if err != nil {
		if ae, ok := err.(*domain.APIError); ok {
			httpwrap.WriteError(w, r, ae)
		} else {
			httpwrap.WriteError(w, r, errNotFound())
		}
		return
	}
	rows, err := s.database.Query(r.Context(), `
		SELECT part_no, size_bytes, etag, sha256 FROM upload_parts WHERE upload_id = ? ORDER BY part_no ASC
	`, id)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询分片失败", true))
		return
	}
	defer rows.Close()
	parts := make([]map[string]any, 0)
	for rows.Next() {
		var partNo int
		var size int64
		var etag, sha string
		if err := rows.Scan(&partNo, &size, &etag, &sha); err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析分片失败", true))
			return
		}
		parts = append(parts, map[string]any{
			"part_no":    partNo,
			"size_bytes": domain.FormatBytesString(size),
			"etag":       etag,
			"sha256":     sha,
		})
	}
	if err := rows.Err(); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取分片失败", true))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"upload_id":        u.ID,
		"parent_id":        u.ParentID,
		"display_name":     u.DisplayName,
		"total_size_bytes": domain.FormatBytesString(u.TotalSize),
		"chunk_size_bytes": domain.FormatBytesString(u.ChunkSize),
		"confirmed_bytes":  domain.FormatBytesString(u.Confirmed),
		"mime_type":        u.MimeType,
		"policy_id":        u.PolicyID,
		"status":           u.Status,
		"result_node_id":   u.ResultNodeID,
		"expires_at":       u.ExpiresAt,
		"created_at":       u.CreatedAt,
		"parts":            parts,
	})
}

func (s *Service) handlePutPart(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	partNo, err := strconv.Atoi(r.PathValue("part_no"))
	if err != nil || partNo < 1 {
		httpwrap.WriteError(w, r, errInvalid("分片编号无效"))
		return
	}
	u, err := s.loadUploadSession(r.Context(), p.UserID, id)
	if err != nil {
		if ae, ok := err.(*domain.APIError); ok {
			httpwrap.WriteError(w, r, ae)
		} else {
			httpwrap.WriteError(w, r, errNotFound())
		}
		return
	}
	if u.Status != "open" {
		httpwrap.WriteError(w, r, errInvalid("上传会话已结束"))
		return
	}
	if exp, parseErr := time.Parse(time.RFC3339Nano, u.ExpiresAt); parseErr == nil && time.Now().UTC().After(exp) {
		httpwrap.WriteError(w, r, errInvalid("上传会话已过期"))
		return
	}
	driver, _, apiErr := s.storageReg.DriverForPolicy(r.Context(), u.PolicyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	maxPart := u.ChunkSize
	if maxPart <= 0 || (u.TotalSize >= 0 && u.TotalSize < maxPart) {
		maxPart = u.TotalSize
	}
	if maxPart < 0 {
		maxPart = 0
	}
	rejectTooLarge := func() {
		ae := domain.NewAPIError(http.StatusRequestEntityTooLarge, domain.CodeInvalidArgument, "分片大小超过限制", false)
		ae.FieldErrors = map[string]string{"size_bytes": "分片大小超过限制"}
		httpwrap.WriteError(w, r, ae)
	}
	if r.ContentLength > maxPart {
		rejectTooLarge()
		return
	}
	data, readErr := io.ReadAll(io.LimitReader(r.Body, maxPart+1))
	if readErr != nil {
		httpwrap.WriteError(w, r, errInvalid("读取分片失败"))
		return
	}
	if int64(len(data)) > maxPart {
		rejectTooLarge()
		return
	}
	etag, sha, written, err := driver.PutPart(r.Context(), u.StorageKey, u.DriverUploadID, partNo, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		httpwrap.WriteError(w, r, errStorageUnavailable("上传分片失败"))
		return
	}
	now := nowString()
	_, err = s.database.Exec(r.Context(), `
		INSERT INTO upload_parts (upload_id, part_no, size_bytes, etag, sha256, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(upload_id, part_no) DO UPDATE SET
			size_bytes = excluded.size_bytes, etag = excluded.etag, sha256 = excluded.sha256, created_at = excluded.created_at
	`, id, partNo, written, etag, sha, now)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "保存分片记录失败", true))
		return
	}
	var confirmed int64
	if err := s.database.QueryRow(r.Context(), `SELECT COALESCE(SUM(size_bytes), 0) FROM upload_parts WHERE upload_id = ?`, id).Scan(&confirmed); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "统计已上传大小失败", true))
		return
	}
	if _, err := s.database.Exec(r.Context(), `UPDATE upload_sessions SET confirmed_bytes = ?, updated_at = ? WHERE id = ?`, confirmed, now, id); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "更新上传进度失败", true))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"part_no":         partNo,
		"size_bytes":      domain.FormatBytesString(written),
		"etag":            etag,
		"sha256":          sha,
		"confirmed_bytes": domain.FormatBytesString(confirmed),
	})
}

func (s *Service) handleCompleteUpload(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	u, err := s.loadUploadSession(r.Context(), p.UserID, id)
	if err != nil {
		if ae, ok := err.(*domain.APIError); ok {
			httpwrap.WriteError(w, r, ae)
		} else {
			httpwrap.WriteError(w, r, errNotFound())
		}
		return
	}
	if u.Status == "completed" {
		if u.ResultNodeID == "" {
			httpwrap.WriteError(w, r, errNotFound())
			return
		}
		node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, u.ResultNodeID, false)
		if apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		httpwrap.WriteJSON(w, r, http.StatusOK, node)
		return
	}
	if u.Status != "open" {
		httpwrap.WriteError(w, r, errInvalid("上传会话已结束"))
		return
	}
	if exp, parseErr := time.Parse(time.RFC3339Nano, u.ExpiresAt); parseErr == nil && time.Now().UTC().After(exp) {
		httpwrap.WriteError(w, r, errInvalid("上传会话已过期"))
		return
	}
	rows, err := s.database.Query(r.Context(), `
		SELECT part_no, size_bytes, etag, sha256 FROM upload_parts WHERE upload_id = ? ORDER BY part_no ASC
	`, id)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询分片失败", true))
		return
	}
	var parts []domain.CompletedPart
	var sum int64
	for rows.Next() {
		var cp domain.CompletedPart
		if err := rows.Scan(&cp.PartNo, &cp.SizeBytes, &cp.ETag, &cp.SHA256); err != nil {
			rows.Close()
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析分片失败", true))
			return
		}
		sum += cp.SizeBytes
		parts = append(parts, cp)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取分片失败", true))
		return
	}
	if sum != u.TotalSize {
		ae := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "已上传大小与声明大小不一致", false)
		ae.FieldErrors = map[string]string{"total_size_bytes": "已上传分片大小总和不等于文件总大小"}
		httpwrap.WriteError(w, r, ae)
		return
	}
	conflict, err := s.nameConflict(r.Context(), p.UserID, u.ParentID, u.NormalizedName, "")
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true))
		return
	}
	if conflict {
		httpwrap.WriteError(w, r, errConflict("同一目录下已存在同名项目"))
		return
	}
	driver, _, apiErr := s.storageReg.DriverForPolicy(r.Context(), u.PolicyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	var meta *domain.ObjectMeta
	if u.TotalSize == 0 {
		meta, err = driver.PutObject(r.Context(), u.StorageKey, u.MimeType, bytes.NewReader(nil), 0)
	} else {
		meta, err = driver.CompleteMultipart(r.Context(), u.StorageKey, u.DriverUploadID, parts)
	}
	if err != nil || meta == nil {
		var curStatus, curResult string
		if qerr := s.database.QueryRow(r.Context(), `SELECT status, result_node_id FROM upload_sessions WHERE id = ? AND user_id = ?`, u.ID, p.UserID).Scan(&curStatus, &curResult); qerr == nil && curStatus == "completed" && curResult != "" {
			if node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, curResult, false); apiErr == nil {
				httpwrap.WriteJSON(w, r, http.StatusOK, node)
				return
			}
		}
		httpwrap.WriteError(w, r, errStorageUnavailable("完成分片上传失败"))
		return
	}
	if meta.StorageKey == "" {
		meta.StorageKey = u.StorageKey
	}
	if meta.SizeBytes != u.TotalSize {
		_ = driver.DeleteObject(r.Context(), meta.StorageKey)
		ae := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "实际对象大小与声明大小不一致", false)
		ae.FieldErrors = map[string]string{"total_size_bytes": "实际对象大小与声明大小不一致"}
		httpwrap.WriteError(w, r, ae)
		return
	}
	if meta.SHA256 == "" {
		meta.SHA256 = hashFromParts(parts)
	}
	if meta.ETag == "" {
		meta.ETag = meta.SHA256
	}
	if meta.ETag == "" {
		meta.ETag = computeETag(u.StorageKey, 1, nowString(), u.DisplayName)
	}
	objectID := newID("obj")
	nodeID := newID("node")
	now := nowString()
	fileType, mediaKind := classifyFileType(u.DisplayName, u.MimeType)
	payload, _ := json.Marshal(map[string]any{
		"node_id":      nodeID,
		"owner_id":     p.UserID,
		"parent_id":    u.ParentID,
		"size_bytes":   meta.SizeBytes,
		"sha256":       meta.SHA256,
		"policy_id":    u.PolicyID,
		"upload_id":    u.ID,
		"display_name": u.DisplayName,
	})
	var resultNodeID string
	var idempotent bool
	var dbQuotaHandled bool
	err = s.database.WithTx(r.Context(), func(tx *db.Tx) error {
		var curStatus, curResult string
		if err := tx.QueryRow(r.Context(), s.forUpdate(`SELECT status, result_node_id FROM upload_sessions WHERE id = ? AND user_id = ?`), u.ID, p.UserID).Scan(&curStatus, &curResult); err != nil {
			if err == sql.ErrNoRows {
				return errNotFound()
			}
			return err
		}
		if curStatus == "completed" {
			if curResult == "" {
				return errNotFound()
			}
			resultNodeID = curResult
			idempotent = true
			return nil
		}
		if curStatus != "open" {
			return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "上传会话已结束", false)
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)
		`, objectID, u.PolicyID, meta.StorageKey, meta.SizeBytes, meta.SHA256, meta.ETag, u.MimeType, now); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
				version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
				starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 'file', ?, ?, 1, ?, ?, ?, ?, ?, ?, '[]', '{}', 0, 0, '', '', '', NULL, NULL, ?, ?)
		`, nodeID, p.UserID, p.UserID, u.ParentID, u.DisplayName, u.NormalizedName, fileType, mediaKind,
			objectID, u.PolicyID, meta.SizeBytes, meta.SHA256, meta.ETag, u.MimeType, now, now); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO node_versions (id, node_id, version_no, object_id, size_bytes, sha256, etag, author_id, note, created_at)
			VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'upload', ?)
		`, newID("ver"), nodeID, objectID, meta.SizeBytes, meta.SHA256, meta.ETag, p.UserID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO outbox_events (id, event_type, aggregate_id, payload_json, published_at, created_at)
			VALUES (?, 'file.uploaded', ?, ?, NULL, ?)
		`, newID("out"), nodeID, string(payload), now); err != nil {
			return err
		}
		handled, err := s.commitQuotaInTx(r.Context(), tx, p.UserID, u.OperationID, meta.SizeBytes, now)
		if err != nil {
			return err
		}
		dbQuotaHandled = handled
		res, err := tx.Exec(r.Context(), `
			UPDATE upload_sessions SET status = 'completed', result_node_id = ?, confirmed_bytes = ?, updated_at = ?
			WHERE id = ? AND user_id = ? AND status = 'open'
		`, nodeID, meta.SizeBytes, now, u.ID, p.UserID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "上传会话状态已变化", false)
		}
		resultNodeID = nodeID
		return nil
	})
	if err != nil {
		_ = driver.DeleteObject(r.Context(), meta.StorageKey)
		if ae, ok := err.(*domain.APIError); ok {
			httpwrap.WriteError(w, r, ae)
		} else {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "提交上传失败", true))
		}
		return
	}
	if idempotent {
		node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, resultNodeID, false)
		if apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		httpwrap.WriteJSON(w, r, http.StatusOK, node)
		return
	}
	if !dbQuotaHandled {
		if apiErr := s.authSvc.CommitQuota(r.Context(), p.UserID, u.OperationID, meta.SizeBytes); apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
	}
	node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, resultNodeID, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r.Context(), r, p, "file.upload", "node", resultNodeID, map[string]any{
		"upload_id": u.ID, "size_bytes": meta.SizeBytes, "policy_id": u.PolicyID, "display_name": u.DisplayName,
	})
	httpwrap.WriteJSON(w, r, http.StatusCreated, node)
}

func hashFromParts(parts []domain.CompletedPart) string {
	if len(parts) == 0 {
		return ""
	}
	if len(parts) == 1 && parts[0].SHA256 != "" {
		return parts[0].SHA256
	}
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p.SHA256))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) handleCancelUpload(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	u, err := s.loadUploadSession(r.Context(), p.UserID, id)
	if err != nil {
		if ae, ok := err.(*domain.APIError); ok {
			httpwrap.WriteError(w, r, ae)
		} else {
			httpwrap.WriteError(w, r, errNotFound())
		}
		return
	}
	if u.Status == "completed" {
		httpwrap.WriteError(w, r, errInvalid("已完成的上传会话不能取消"))
		return
	}
	if u.Status == "canceled" {
		httpwrap.WriteNoContent(w, r)
		return
	}
	driver, _, apiErr := s.storageReg.DriverForPolicy(r.Context(), u.PolicyID)
	if apiErr == nil && driver != nil {
		_ = driver.AbortMultipart(r.Context(), u.StorageKey, u.DriverUploadID)
	}
	if apiErr := s.authSvc.ReleaseQuota(r.Context(), p.UserID, u.OperationID); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	now := nowString()
	if _, err := s.database.Exec(r.Context(), `
		UPDATE upload_sessions SET status = 'canceled', updated_at = ? WHERE id = ? AND user_id = ?
	`, now, id, p.UserID); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "取消上传失败", true))
		return
	}
	s.recordAudit(r.Context(), r, p, "upload.cancel", "upload", id, map[string]any{"display_name": u.DisplayName})
	httpwrap.WriteNoContent(w, r)
}
