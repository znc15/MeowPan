package files

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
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
	DirectUpload   bool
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

func (s *Service) checkGroupUploadExtension(ctx context.Context, userID, displayName string) *domain.APIError {
	var raw string
	err := s.database.QueryRow(ctx, `SELECT g.options_json FROM users u JOIN groups g ON g.id = u.group_id WHERE u.id = ?`, userID).Scan(&raw)
	if err != nil {
		return nil
	}
	opts := domain.ParseGroupOptions(raw)
	if len(opts.AllowedExtensions) == 0 && len(opts.BlockedExtensions) == 0 {
		return nil
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(displayName), "."))
	for _, blocked := range opts.BlockedExtensions {
		if ext != "" && strings.EqualFold(strings.TrimPrefix(blocked, "."), ext) {
			return statusErr(http.StatusForbidden, domain.CodePermissionDenied, "当前用户组禁止上传该文件类型", false)
		}
	}
	if len(opts.AllowedExtensions) > 0 {
		allowed := false
		for _, item := range opts.AllowedExtensions {
			if ext != "" && strings.EqualFold(strings.TrimPrefix(item, "."), ext) {
				allowed = true
				break
			}
		}
		if !allowed {
			return statusErr(http.StatusForbidden, domain.CodePermissionDenied, "当前用户组不允许上传该文件类型", false)
		}
	}
	return nil
}

func (s *Service) loadUploadSession(ctx context.Context, userID, uploadID string) (*uploadSession, error) {
	var u uploadSession
	err := s.database.QueryRow(ctx, `
		SELECT id, user_id, parent_id, display_name, normalized_name, policy_id, storage_key, driver_upload_id,
			total_size_bytes, chunk_size_bytes, confirmed_bytes, mime_type, operation_id, status, result_node_id,
			expires_at, created_at, updated_at, direct_upload
		FROM upload_sessions WHERE id = ? AND user_id = ?
	`, uploadID, userID).Scan(
		&u.ID, &u.UserID, &u.ParentID, &u.DisplayName, &u.NormalizedName, &u.PolicyID, &u.StorageKey, &u.DriverUploadID,
		&u.TotalSize, &u.ChunkSize, &u.Confirmed, &u.MimeType, &u.OperationID, &u.Status, &u.ResultNodeID,
		&u.ExpiresAt, &u.CreatedAt, &u.UpdatedAt, &u.DirectUpload,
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
		AllowConflict  bool      `json:"allow_conflict"`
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
	ctx := r.Context()
	parentID, apiErr := s.validateParent(ctx, p.UserID, req.ParentID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if ae := CheckDAVLock(ctx, s.database, p.UserID, parentID, false); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if !req.AllowConflict {
		if ae := s.checkUploadConflict(ctx, s.database, p.UserID, parentID, normName); ae != nil {
			httpwrap.WriteError(w, r, ae)
			return
		}
	}
	if ae := s.checkGroupUploadExtension(ctx, p.UserID, displayName); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	mimeType := sniffMimeByName(displayName, req.MimeType)
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	uploadID, opID := newID("up"), newID("upq")
	storageKey := "u/" + p.UserID + "/" + uploadID
	renderTime := time.Now().UTC()
	var driver domain.StorageDriver
	var policyID, driverUploadID string
	var chunkSize int64
	var direct int
	var uploadOpts storage.UploadOptions
	reserved := false
	// Only initialization can change the destination. Once a session exists,
	// every part (including retries and direct uploads) uses its stored policy.
	tried := make(map[string]bool)
	for {
		rule, reason, ae := s.selectWriteRule(ctx, p.UserID, parentID, req.PolicyID, mimeType, totalSize, tried)
		if ae != nil {
			apiErr = ae
			break
		}
		policyID = rule.ID
		automatic := reason == "folder" || reason == "weighted"
		driver, apiErr = domain.DriverForIO(ctx, s.storageReg, policyID)
		if apiErr != nil {
			if automatic && ctx.Err() == nil && (apiErr.Code == domain.CodeStorageUnavailable || apiErr.Code == domain.CodeResourceNotFound) {
				s.invalidateProbe(ctx, policyID)
				continue
			}
			break
		}
		uploadOpts = storage.ParseUploadOptionsJSON(rule.OptionsJSON)
		if ae := enforceUploadPolicy(uploadOpts, displayName, totalSize); ae != nil {
			apiErr = ae
			break
		}
		storageKey = storage.RenderObjectKey(uploadOpts, p.UserID, uploadID, displayName, renderTime)
		chunkSize, direct = st.DefaultChunkBytes, 0
		if uploadOpts.ChunkSizeMiB > 0 {
			chunkSize = uploadOpts.ChunkSizeMiB << 20
		}
		if _, ok := driver.(directPartDriver); ok && totalSize > 0 {
			// S3-compatible drivers require at least 5 MiB except for the last part.
			if totalSize > 10000*(5<<30) {
				apiErr = errInvalid("文件超过对象存储分片上限")
				break
			}
			chunkSize = min(5<<30, max(chunkSize, 5<<20, (totalSize+9999)/10000))
			if uploadOpts.UploadMode != storage.UploadModeProxy {
				direct = 1
			}
		}
		if !reserved {
			if apiErr = s.authSvc.ReserveQuota(ctx, p.UserID, opID, totalSize); apiErr != nil {
				break
			}
			reserved = true
		}
		if totalSize > 0 {
			driverUploadID, err = driver.InitMultipart(ctx, storageKey, mimeType)
			if err != nil {
				s.invalidateProbe(ctx, policyID)
				if automatic && ctx.Err() == nil {
					continue
				}
				apiErr = errStorageUnavailable("初始化分片上传失败")
				break
			}
		}
		s.recordRoute(ctx, p.UserID, parentID, policyID, reason)
		break
	}
	if apiErr != nil {
		if reserved {
			_ = s.authSvc.ReleaseQuota(context.WithoutCancel(ctx), p.UserID, opID)
		}
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	ttl := 24 * time.Hour
	if s.cfg != nil {
		if s.cfg.UploadSessionTTL > 0 {
			ttl = s.cfg.UploadSessionTTL
		}
	}
	if uploadOpts.SessionTTLHours > 0 {
		ttl = time.Duration(uploadOpts.SessionTTLHours) * time.Hour
	}
	now := time.Now().UTC()
	expiresAt := now.Add(ttl).Format(time.RFC3339Nano)
	nowStr := now.Format(time.RFC3339Nano)
	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		if ae := s.checkWritePolicyTx(ctx, tx, p.UserID, policyID, mimeType, totalSize, ""); ae != nil {
			return ae
		}
		if ae := CheckDAVLock(ctx, tx, p.UserID, parentID, false); ae != nil {
			return ae
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO upload_sessions (id, user_id, parent_id, display_name, normalized_name, policy_id, storage_key,
				driver_upload_id, total_size_bytes, chunk_size_bytes, confirmed_bytes, mime_type, operation_id, status,
				result_node_id, expires_at, created_at, updated_at, direct_upload, create_key)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 'open', '', ?, ?, ?, ?, ?)
		`, uploadID, p.UserID, parentID, displayName, normName, policyID, storageKey,
			driverUploadID, totalSize, chunkSize, mimeType, opID, expiresAt, nowStr, nowStr, direct, idemKey)
		return err
	})
	if err != nil {
		ctx := context.WithoutCancel(r.Context())
		_ = s.authSvc.ReleaseQuota(ctx, p.UserID, opID)
		if driverUploadID != "" {
			_ = driver.AbortMultipart(ctx, storageKey, driverUploadID)
		}
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "创建上传会话失败"))
		return
	}
	result := map[string]any{
		"upload_id":        uploadID,
		"chunk_size_bytes": domain.FormatBytesString(chunkSize),
		"expires_at":       expiresAt,
		"policy_id":        policyID,
		"direct_upload":    direct == 1,
		"parallel_parts":   storage.EffectiveParallelParts(uploadOpts.ParallelParts, st.DefaultParallelParts),
		"confirmed_bytes":  domain.FormatBytesString(0),
	}
	s.recordAudit(r.Context(), r, p, "upload.create", "upload", uploadID, map[string]any{
		"parent_id": parentID, "display_name": displayName, "total_size_bytes": totalSize, "policy_id": policyID,
	})
	s.writeIdempotent(w, r.WithContext(context.WithoutCancel(r.Context())), p.UserID, idemKey, reqBody, http.StatusCreated, result)
}

func enforceUploadPolicy(opts storage.UploadOptions, displayName string, size int64) *domain.APIError {
	if opts.MinFileSizeBytes > 0 && size < opts.MinFileSizeBytes {
		ae := errInvalid(fmt.Sprintf("文件大小不能低于 %d 字节", opts.MinFileSizeBytes))
		ae.FieldErrors = map[string]string{"total_size_bytes": ae.Message}
		return ae
	}
	if opts.ExtFilterMode == "" || len(opts.ExtFilterList) == 0 {
		return nil
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(displayName), "."))
	matched := false
	for _, item := range opts.ExtFilterList {
		if ext != "" && strings.EqualFold(ext, item) {
			matched = true
			break
		}
	}
	denied := opts.ExtFilterMode == "allow" && !matched || opts.ExtFilterMode == "deny" && matched
	if !denied {
		return nil
	}
	ae := errInvalid("当前存储策略不允许上传该文件类型")
	ae.FieldErrors = map[string]string{"display_name": ae.Message}
	return ae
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
	var confirmed int64
	for rows.Next() {
		var partNo int
		var size int64
		var etag, sha string
		if err := rows.Scan(&partNo, &size, &etag, &sha); err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析分片失败", true))
			return
		}
		confirmed += size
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
	var optionsJSON string
	if err := s.database.QueryRow(r.Context(), "SELECT options_json FROM storage_policies WHERE id = ?", u.PolicyID).Scan(&optionsJSON); err != nil && err != sql.ErrNoRows {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取上传策略失败", true))
		return
	}
	st, err := db.Settings(r.Context(), s.database, s.cfg)
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	parallelParts := storage.EffectiveParallelParts(storage.ParseUploadOptionsJSON(optionsJSON).ParallelParts, st.DefaultParallelParts)
	if u.Status == "open" && u.expired() {
		u.Status = "expired"
	}
	w.Header().Set("Cache-Control", "no-store")
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"upload_id":        u.ID,
		"parent_id":        u.ParentID,
		"display_name":     u.DisplayName,
		"total_size_bytes": domain.FormatBytesString(u.TotalSize),
		"chunk_size_bytes": domain.FormatBytesString(u.ChunkSize),
		"confirmed_bytes":  domain.FormatBytesString(confirmed),
		"direct_upload":    u.DirectUpload,
		"parallel_parts":   parallelParts,
		"mime_type":        u.MimeType,
		"policy_id":        u.PolicyID,
		"status":           u.Status,
		"result_node_id":   u.ResultNodeID,
		"expires_at":       u.ExpiresAt,
		"created_at":       u.CreatedAt,
		"parts":            parts,
	})
}

func (u *uploadSession) expired() bool {
	exp, err := time.Parse(time.RFC3339Nano, u.ExpiresAt)
	return err != nil || !time.Now().Before(exp)
}

func (s *Service) openPart(r *http.Request) (*uploadSession, domain.StorageDriver, int, *domain.APIError) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		return nil, nil, 0, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false)
	}
	partNo, err := strconv.Atoi(r.PathValue("part_no"))
	if err != nil || partNo < 1 {
		return nil, nil, 0, errInvalid("分片编号无效")
	}
	u, err := s.loadUploadSession(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		return nil, nil, 0, asAPIError(err, 500, domain.CodeInternalError, "查询上传会话失败")
	}
	if u.Status != "open" || u.expired() {
		return nil, nil, 0, errInvalid("上传会话已结束或过期")
	}
	if u.TotalSize == 0 || (u.DirectUpload && partNo > 10000) {
		return nil, nil, 0, errInvalid("分片编号无效")
	}
	if _, ae := s.folderPolicyID(r.Context(), s.database, u.UserID, u.PolicyID); ae != nil {
		return nil, nil, 0, ae
	}
	driver, ae := domain.DriverForIO(r.Context(), s.storageReg, u.PolicyID)
	return u, driver, partNo, ae
}

func (s *Service) handlePutPart(w http.ResponseWriter, r *http.Request) {
	u, driver, partNo, apiErr := s.openPart(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	maxPart := min(u.ChunkSize, u.TotalSize)
	rejectTooLarge := func() {
		ae := domain.NewAPIError(http.StatusRequestEntityTooLarge, domain.CodeInvalidArgument, "分片大小超过限制", false)
		ae.FieldErrors = map[string]string{"size_bytes": "分片大小超过限制"}
		httpwrap.WriteError(w, r, ae)
	}
	if r.ContentLength > maxPart {
		rejectTooLarge()
		return
	}
	// Browser and API clients with a Content-Length can stream straight to
	// the driver's staging area, without buffering parallel parts in memory.
	size := r.ContentLength
	var body io.Reader = r.Body
	if size < 0 {
		data, err := io.ReadAll(io.LimitReader(r.Body, maxPart+1))
		if err != nil {
			httpwrap.WriteError(w, r, errInvalid("读取分片失败"))
			return
		}
		size = int64(len(data))
		body = bytes.NewReader(data)
	}
	if size > maxPart {
		rejectTooLarge()
		return
	}
	if size == 0 {
		httpwrap.WriteError(w, r, errInvalid("分片内容为空"))
		return
	}
	etag, sha, written, err := driver.PutPart(r.Context(), u.StorageKey, u.DriverUploadID, partNo, body, size)
	if err != nil {
		s.invalidateProbe(r.Context(), u.PolicyID)
		httpwrap.WriteError(w, r, errStorageUnavailable("上传分片失败"))
		return
	}
	if written != size {
		s.invalidateProbe(r.Context(), u.PolicyID)
		httpwrap.WriteError(w, r, errStorageUnavailable("分片写入不完整"))
		return
	}
	s.confirmPart(w, r, u, domain.CompletedPart{PartNo: partNo, SizeBytes: written, ETag: etag, SHA256: sha})
}

func (s *Service) confirmPart(w http.ResponseWriter, r *http.Request, u *uploadSession, part domain.CompletedPart) {
	ctx := r.Context()
	now := nowString()
	var confirmed int64
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		// Serialize metadata changes only. Storage writes run in parallel.
		var status string
		if err := tx.QueryRow(ctx, s.forUpdate(`SELECT status, confirmed_bytes FROM upload_sessions WHERE id = ? AND user_id = ?`), u.ID, u.UserID).Scan(&status, &confirmed); err != nil {
			return err
		}
		if status != "open" || u.expired() {
			return errInvalid("上传会话已结束或过期")
		}
		var previous int64
		err := tx.QueryRow(ctx, `SELECT size_bytes FROM upload_parts WHERE upload_id = ? AND part_no = ?`, u.ID, part.PartNo).Scan(&previous)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		confirmed += part.SizeBytes - previous
		if confirmed > u.TotalSize {
			return errInvalid("分片总大小超过文件大小")
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO upload_parts (upload_id, part_no, size_bytes, etag, sha256, created_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(upload_id, part_no) DO UPDATE SET
				size_bytes = excluded.size_bytes, etag = excluded.etag, sha256 = excluded.sha256, created_at = excluded.created_at
		`, u.ID, part.PartNo, part.SizeBytes, part.ETag, part.SHA256, now); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE upload_sessions SET confirmed_bytes = ?, updated_at = ? WHERE id = ?`, confirmed, now, u.ID)
		return err
	})
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "保存分片记录失败"))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"part_no":         part.PartNo,
		"size_bytes":      domain.FormatBytesString(part.SizeBytes),
		"etag":            part.ETag,
		"sha256":          part.SHA256,
		"confirmed_bytes": domain.FormatBytesString(confirmed),
	})
}

var uploadBatchID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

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
	batch := r.Header.Get("X-Upload-Batch")
	if batch != "" && !uploadBatchID.MatchString(batch) {
		httpwrap.WriteError(w, r, errInvalid("上传批次编号无效"))
		return
	}
	if u.expired() {
		httpwrap.WriteError(w, r, errInvalid("上传会话已过期"))
		return
	}
	choice, apiErr := decodeCompleteUploadRequest(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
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
		if cp.PartNo != len(parts)+1 {
			rows.Close()
			httpwrap.WriteError(w, r, errInvalid("上传分片不完整"))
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
	if _, ae := s.validateParent(r.Context(), p.UserID, u.ParentID); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if ae := CheckDAVLock(r.Context(), s.database, p.UserID, u.ParentID, false); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if ae := s.precheckCompleteConflict(r.Context(), p.UserID, u, choice); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	driver, apiErr := domain.DriverForIO(r.Context(), s.storageReg, u.PolicyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	// Storage completion consumes the staged parts. Finish the commit even if
	// the browser disconnects; a repeated complete will return the same node.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Minute)
	defer cancel()
	r = r.WithContext(ctx)
	var meta *domain.ObjectMeta
	if u.TotalSize == 0 {
		meta, err = driver.PutObject(r.Context(), u.StorageKey, u.MimeType, bytes.NewReader(nil), 0)
	} else {
		meta, err = driver.CompleteMultipart(r.Context(), u.StorageKey, u.DriverUploadID, parts)
		if d, ok := driver.(directPartDriver); ok && err != nil {
			meta, err = d.UploadedObject(ctx, u.StorageKey)
		}
	}
	if err != nil || meta == nil {
		var curStatus, curResult string
		if qerr := s.database.QueryRow(r.Context(), `SELECT status, result_node_id FROM upload_sessions WHERE id = ? AND user_id = ?`, u.ID, p.UserID).Scan(&curStatus, &curResult); qerr == nil && curStatus == "completed" && curResult != "" {
			if node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, curResult, false); apiErr == nil {
				httpwrap.WriteJSON(w, r, http.StatusOK, node)
				return
			}
		}
		s.invalidateProbe(ctx, u.PolicyID)
		httpwrap.WriteError(w, r, errStorageUnavailable("完成分片上传失败"))
		return
	}
	if meta.StorageKey == "" {
		meta.StorageKey = u.StorageKey
	}
	if meta.SizeBytes != u.TotalSize {
		s.invalidateProbe(ctx, u.PolicyID)
		_ = driver.DeleteObject(r.Context(), meta.StorageKey)
		_ = s.cancelSession(r.Context(), u)
		ae := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "实际对象大小与声明大小不一致", false)
		ae.FieldErrors = map[string]string{"total_size_bytes": "实际对象大小与声明大小不一致"}
		httpwrap.WriteError(w, r, ae)
		return
	}
	if meta.SHA256 == "" && len(parts) == 1 {
		meta.SHA256 = parts[0].SHA256
	}
	if meta.ETag == "" {
		meta.ETag = meta.SHA256
	}
	now := nowString()
	if meta.ETag == "" {
		meta.ETag = computeETag(u.StorageKey, 1, now, u.DisplayName)
	}
	var resultNodeID string
	var finalDisplayName string
	var finalVersion int
	var netQuotaBytes int64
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
		if ae := s.checkWritePolicyTx(ctx, tx, p.UserID, u.PolicyID, u.MimeType, meta.SizeBytes, u.ID); ae != nil {
			return ae
		}
		if ae := CheckDAVLock(ctx, tx, p.UserID, u.ParentID, false); ae != nil {
			return ae
		}
		if u.ParentID != "root" {
			parentQuery := `SELECT id FROM nodes WHERE id = ? AND owner_id = ? AND kind = 'folder' AND deleted_at IS NULL`
			if s.database != nil && s.database.Dialect == db.DialectPostgres {
				parentQuery += " FOR SHARE"
			}
			var parentCheck string
			if err := tx.QueryRow(ctx, parentQuery, u.ParentID, p.UserID).Scan(&parentCheck); err != nil {
				if err == sql.ErrNoRows {
					return errInvalid("目标目录无效")
				}
				return err
			}
		}
		var nodeID, displayName string
		var version int
		var released int64
		var txErr error
		if choice.Mode == uploadConflictReplace {
			nodeID, displayName, version, released, txErr = s.replaceUploadedNodeTx(ctx, tx, p.UserID, u, meta, choice, now)
		} else {
			nodeID, displayName, version, txErr = s.insertUploadedNodeTx(ctx, tx, p.UserID, u, meta, now, choice.Mode == uploadConflictKeepBoth)
		}
		if txErr != nil {
			return txErr
		}
		payload, _ := json.Marshal(map[string]any{
			"node_id":        nodeID,
			"owner_id":       p.UserID,
			"parent_id":      u.ParentID,
			"size_bytes":     meta.SizeBytes,
			"sha256":         meta.SHA256,
			"policy_id":      u.PolicyID,
			"upload_id":      u.ID,
			"display_name":   displayName,
			"upload_version": version,
		})
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO outbox_events (id, event_type, aggregate_id, payload_json, published_at, created_at)
			VALUES (?, 'file.uploaded', ?, ?, NULL, ?)
		`, newID("out"), nodeID, string(payload), now); err != nil {
			return err
		}
		// The outbox trigger has already queued per-file deliveries for subscribers.
		// Group only the inbox rows created for users with upload alerts enabled.
		if batch != "" {
			if _, err := tx.Exec(ctx, `UPDATE notify_events SET upload_batch_id=? WHERE user_id=? AND event_key=?`,
				batch, p.UserID, uploadNotifyEventKey(nodeID, version)); err != nil {
				return err
			}
		}
		netBytes := meta.SizeBytes - released
		handled, err := s.commitQuotaInTx(r.Context(), tx, p.UserID, u.OperationID, netBytes, now)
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
		finalDisplayName = displayName
		finalVersion = version
		netQuotaBytes = netBytes
		return nil
	})
	if err != nil {
		// The driver consumed the parts; a retry must start a fresh multipart
		// upload. Check the durable status first in case COMMIT lost its reply.
		if current, loadErr := s.loadUploadSession(context.WithoutCancel(ctx), p.UserID, u.ID); loadErr == nil {
			if current.Status == "completed" {
				if node, _, ae := s.loadOwnedNode(ctx, p.UserID, current.ResultNodeID, false); ae == nil {
					httpwrap.WriteJSON(w, r, http.StatusOK, node)
					return
				}
			} else {
				// The multipart upload is consumed; use the original driver for
				// cleanup even if this policy has since been disabled.
				current.DriverUploadID = ""
				if s.cancelSession(ctx, current) == nil {
					_ = driver.DeleteObject(context.WithoutCancel(ctx), meta.StorageKey)
				}
			}
		}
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
		if netQuotaBytes >= 0 {
			if apiErr := s.authSvc.CommitQuota(r.Context(), p.UserID, u.OperationID, netQuotaBytes); apiErr != nil {
				httpwrap.WriteError(w, r, apiErr)
				return
			}
		} else {
			if apiErr := s.authSvc.CommitQuota(r.Context(), p.UserID, u.OperationID, 0); apiErr != nil {
				httpwrap.WriteError(w, r, apiErr)
				return
			}
			if apiErr := s.authSvc.AdjustUsedQuota(r.Context(), p.UserID, netQuotaBytes); apiErr != nil {
				httpwrap.WriteError(w, r, apiErr)
				return
			}
		}
	}
	node, _, apiErr := s.loadOwnedNode(r.Context(), p.UserID, resultNodeID, false)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r.Context(), r, p, "file.upload", "node", resultNodeID, map[string]any{
		"upload_id": u.ID, "size_bytes": meta.SizeBytes, "policy_id": u.PolicyID, "display_name": finalDisplayName, "version": finalVersion, "parent_id": node.ParentID,
	})
	httpwrap.WriteJSON(w, r, http.StatusCreated, node)
}

func (s *Service) cancelSession(ctx context.Context, u *uploadSession) *domain.APIError {
	ctx = context.WithoutCancel(ctx)
	now := nowString()
	var handled bool
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, s.forUpdate(`SELECT status FROM upload_sessions WHERE id = ? AND user_id = ?`), u.ID, u.UserID).Scan(&status); err != nil {
			return err
		}
		if status == "completed" {
			return errInvalid("上传已完成")
		}
		if status != "open" {
			handled = true
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE upload_sessions SET status = 'canceled', confirmed_bytes = 0, updated_at = ? WHERE id = ?`, now, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM upload_parts WHERE upload_id = ?`, u.ID); err != nil {
			return err
		}
		var reserved int64
		err := tx.QueryRow(ctx, `
			UPDATE quota_reservations SET status = 'released', updated_at = ?
			WHERE operation_id = ? AND user_id = ? AND status = 'reserved' RETURNING bytes
		`, now, u.OperationID, u.UserID).Scan(&reserved)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		handled = true
		_, err = tx.Exec(ctx, `
			UPDATE users SET quota_reserved_bytes = CASE WHEN quota_reserved_bytes >= ? THEN quota_reserved_bytes - ? ELSE 0 END,
				updated_at = ? WHERE id = ?
		`, reserved, reserved, now, u.UserID)
		return err
	})
	if err != nil {
		return asAPIError(err, 500, domain.CodeInternalError, "取消上传失败")
	}
	if !handled {
		if ae := s.authSvc.ReleaseQuota(ctx, u.UserID, u.OperationID); ae != nil {
			return ae
		}
	}
	if u.DriverUploadID != "" {
		driver, ae := domain.DriverForIO(ctx, s.storageReg, u.PolicyID)
		if ae != nil || driver.AbortMultipart(ctx, u.StorageKey, u.DriverUploadID) != nil {
			return errStorageUnavailable("已释放配额，清理临时分片失败")
		}
	}
	return nil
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
	if u.Status == "expired" {
		httpwrap.WriteNoContent(w, r)
		return
	}
	if apiErr := s.cancelSession(r.Context(), u); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if u.Status == "open" {
		s.recordAudit(r.Context(), r, p, "upload.cancel", "upload", id, map[string]any{"display_name": u.DisplayName})
	}
	httpwrap.WriteNoContent(w, r)
}
