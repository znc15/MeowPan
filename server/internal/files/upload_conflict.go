package files

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type uploadConflictMode string

const (
	uploadConflictFail     uploadConflictMode = ""
	uploadConflictKeepBoth uploadConflictMode = "keep_both"
	uploadConflictReplace  uploadConflictMode = "replace"
)

type uploadConflictChoice struct {
	Mode          uploadConflictMode
	TargetID      string
	TargetVersion int
}

type uploadConflictTarget struct {
	ID           string
	DisplayName  string
	Kind         string
	Version      int
	HistoryLimit int
	CanReplace   bool
}

func decodeCompleteUploadRequest(r *http.Request) (uploadConflictChoice, *domain.APIError) {
	var choice uploadConflictChoice
	if r.Body == nil {
		return choice, nil
	}
	defer func() { _ = r.Body.Close() }()
	const maxBody = 2 * 1024 * 1024
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return choice, errInvalid("请求体读取失败")
	}
	if len(raw) > maxBody {
		return choice, domain.NewAPIError(http.StatusRequestEntityTooLarge, domain.CodeInvalidArgument, "请求体超出大小限制", false)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return choice, nil
	}
	if trimmed[0] != '{' {
		return choice, errInvalid("请求参数格式无效")
	}
	var req struct {
		Conflict      string `json:"conflict"`
		TargetID      string `json:"target_id"`
		TargetVersion *int   `json:"target_version"`
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return choice, errInvalid("请求参数格式无效")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return choice, errInvalid("请求体包含多余内容")
	}
	mode := uploadConflictMode(strings.TrimSpace(req.Conflict))
	targetID := strings.TrimSpace(req.TargetID)
	switch mode {
	case uploadConflictFail:
		if targetID != "" || req.TargetVersion != nil {
			return choice, errInvalid("未指定覆盖方式时无需传递目标参数")
		}
		return choice, nil
	case uploadConflictKeepBoth:
		if targetID != "" || req.TargetVersion != nil {
			return choice, errInvalid("保留两者时无需传递目标参数")
		}
		return uploadConflictChoice{Mode: uploadConflictKeepBoth}, nil
	case uploadConflictReplace:
		if targetID == "" {
			return choice, errInvalid("覆盖文件必须指定目标文件标识")
		}
		if req.TargetVersion == nil || *req.TargetVersion < 1 {
			return choice, errInvalid("覆盖文件必须指定有效的目标版本号")
		}
		return uploadConflictChoice{
			Mode:          uploadConflictReplace,
			TargetID:      targetID,
			TargetVersion: *req.TargetVersion,
		}, nil
	default:
		return choice, errInvalid("无效的重名处理方式")
	}
}

func uploadConflictError(target *uploadConflictTarget, msg string) *domain.APIError {
	ae := errConflict(msg)
	ae.Params = map[string]any{
		"target_id":      target.ID,
		"target_version": target.Version,
		"can_replace":    target.CanReplace,
		"history_limit":  target.HistoryLimit,
	}
	return ae
}

func (s *Service) findUploadConflictTarget(ctx context.Context, q db.Reader, ownerID, parentID, normName string, lockForUpdate bool) (*uploadConflictTarget, *domain.APIError) {
	query := `SELECT id, display_name, kind, version, locked, history_limit
		FROM nodes
		WHERE owner_id = ? AND parent_id = ? AND normalized_name = ? AND deleted_at IS NULL`
	if lockForUpdate {
		query = s.forUpdate(query)
	}
	var target uploadConflictTarget
	var locked int
	err := q.QueryRow(ctx, query, ownerID, parentID, normName).Scan(
		&target.ID, &target.DisplayName, &target.Kind, &target.Version, &locked, &target.HistoryLimit,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true)
	}
	target.CanReplace = target.Kind == "file" && locked == 0
	if target.CanReplace {
		if ae := CheckDAVLock(ctx, q, ownerID, target.ID, false); ae != nil {
			if ae.HTTPStatus == http.StatusLocked {
				target.CanReplace = false
			} else {
				return nil, ae
			}
		}
	}
	return &target, nil
}

func (s *Service) checkUploadConflict(ctx context.Context, q db.Reader, ownerID, parentID, normName string) *domain.APIError {
	target, ae := s.findUploadConflictTarget(ctx, q, ownerID, parentID, normName, false)
	if ae != nil {
		return ae
	}
	if target != nil {
		return uploadConflictError(target, "同一目录下已存在同名项目")
	}
	return nil
}

func (s *Service) validateReplaceTarget(ctx context.Context, q db.Reader, ownerID, parentID, normName string, choice uploadConflictChoice, lockForUpdate bool) (*uploadConflictTarget, *domain.APIError) {
	cur, ae := s.findUploadConflictTarget(ctx, q, ownerID, parentID, normName, lockForUpdate)
	if ae != nil {
		return nil, ae
	}
	if cur == nil {
		return nil, versionConflict()
	}
	if cur.ID != choice.TargetID || cur.Version != choice.TargetVersion {
		return nil, uploadConflictError(cur, "同名项目已变化，请重新选择处理方式")
	}
	if cur.Kind != "file" {
		return nil, errInvalid("目录不支持覆盖")
	}
	if !cur.CanReplace {
		return nil, fileLocked()
	}
	return cur, nil
}

func (s *Service) precheckCompleteConflict(ctx context.Context, ownerID string, u *uploadSession, choice uploadConflictChoice) *domain.APIError {
	switch choice.Mode {
	case uploadConflictFail:
		return s.checkUploadConflict(ctx, s.database, ownerID, u.ParentID, u.NormalizedName)
	case uploadConflictKeepBoth:
		conflict, err := s.nameConflict(ctx, ownerID, u.ParentID, u.NormalizedName, "")
		if err != nil {
			return statusErr(http.StatusInternalServerError, domain.CodeInternalError, "检查名称失败", true)
		}
		if conflict {
			if _, err := nextCopyName(ctx, s.database, ownerID, u.ParentID, u.DisplayName, false, nil); err != nil {
				return asAPIError(err, http.StatusInternalServerError, domain.CodeInternalError, "检查副本名称失败")
			}
		}
		return nil
	case uploadConflictReplace:
		_, ae := s.validateReplaceTarget(ctx, s.database, ownerID, u.ParentID, u.NormalizedName, choice, false)
		return ae
	default:
		return errInvalid("无效的重名处理方式")
	}
}

func uploadNotifyEventKey(nodeID string, version int) string {
	if version > 1 {
		return "upload:" + nodeID + ":v" + strconv.Itoa(version)
	}
	return "upload:" + nodeID
}

func (s *Service) insertUploadedNodeTx(ctx context.Context, tx *db.Tx, ownerID string, u *uploadSession, meta *domain.ObjectMeta, now string, keepBoth bool) (nodeID, displayName string, version int, err error) {
	objectID := newID("obj")
	nodeID = newID("node")
	if _, err = tx.Exec(ctx, `
		INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)
	`, objectID, u.PolicyID, meta.StorageKey, meta.SizeBytes, meta.SHA256, meta.ETag, u.MimeType, now); err != nil {
		return "", "", 0, err
	}
	displayName, normName := u.DisplayName, u.NormalizedName
	const maxAttempts = 16
	for attempt := 0; ; attempt++ {
		fileType, mediaKind := classifyFileType(displayName, u.MimeType)
		res, execErr := tx.Exec(ctx, `
			INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
				version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json,
				starred, locked, folder_color, folder_emoji, original_parent_id, deleted_at, purge_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 'file', ?, ?, 1, ?, ?, ?, ?, ?, ?, '[]', '{}', 0, 0, '', '', '', NULL, NULL, ?, ?)
			ON CONFLICT (owner_id, parent_id, normalized_name) WHERE deleted_at IS NULL DO NOTHING
		`, nodeID, ownerID, ownerID, u.ParentID, displayName, normName, fileType, mediaKind,
			objectID, u.PolicyID, meta.SizeBytes, meta.SHA256, meta.ETag, u.MimeType, now, now)
		if execErr != nil {
			return "", "", 0, execErr
		}
		changed, affErr := res.RowsAffected()
		if affErr != nil {
			return "", "", 0, affErr
		}
		if changed == 1 {
			break
		}
		if !keepBoth {
			cur, ae := s.findUploadConflictTarget(ctx, tx, ownerID, u.ParentID, u.NormalizedName, false)
			if ae != nil {
				return "", "", 0, ae
			}
			if cur != nil {
				return "", "", 0, uploadConflictError(cur, "同一目录下已存在同名项目")
			}
			if attempt >= 1 {
				return "", "", 0, errConflict("同一目录下已存在同名项目")
			}
			continue
		}
		if attempt >= maxAttempts {
			return "", "", 0, errConflict("副本名称冲突，请重试")
		}
		nextName, nextErr := nextCopyName(ctx, tx, ownerID, u.ParentID, u.DisplayName, false, nil)
		if nextErr != nil {
			return "", "", 0, nextErr
		}
		displayName, normName = normalizeName(nextName)
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO node_versions (id, node_id, version_no, object_id, size_bytes, sha256, etag, author_id, note, created_at)
		VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'upload', ?)
	`, newID("ver"), nodeID, objectID, meta.SizeBytes, meta.SHA256, meta.ETag, ownerID, now); err != nil {
		return "", "", 0, err
	}
	return nodeID, displayName, 1, nil
}

func (s *Service) replaceUploadedNodeTx(ctx context.Context, tx *db.Tx, ownerID string, u *uploadSession, meta *domain.ObjectMeta, choice uploadConflictChoice, now string) (nodeID, displayName string, version int, released int64, err error) {
	target, ae := s.validateReplaceTarget(ctx, tx, ownerID, u.ParentID, u.NormalizedName, choice, true)
	if ae != nil {
		return "", "", 0, 0, ae
	}
	objectID := newID("obj")
	if _, err = tx.Exec(ctx, `
		INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)
	`, objectID, u.PolicyID, meta.StorageKey, meta.SizeBytes, meta.SHA256, meta.ETag, u.MimeType, now); err != nil {
		return "", "", 0, 0, err
	}
	newVersion := target.Version + 1
	displayName = target.DisplayName
	if displayName == "" {
		displayName = u.DisplayName
	}
	fileType, mediaKind := classifyFileType(displayName, u.MimeType)
	nodeETag := computeETag(target.ID, newVersion, now, displayName)
	res, err := tx.Exec(ctx, `
		UPDATE nodes
		SET version = ?, object_id = ?, policy_id = ?, size_bytes = ?, sha256 = ?, etag = ?, mime_type = ?, file_type = ?, media_kind = ?, updated_at = ?
		WHERE owner_id = ? AND id = ? AND parent_id = ? AND normalized_name = ? AND kind = 'file' AND deleted_at IS NULL AND version = ? AND locked = 0 AND history_limit = ?
	`, newVersion, objectID, u.PolicyID, meta.SizeBytes, meta.SHA256, nodeETag, u.MimeType, fileType, mediaKind, now,
		ownerID, target.ID, u.ParentID, u.NormalizedName, target.Version, target.HistoryLimit)
	if err != nil {
		return "", "", 0, 0, err
	}
	if changed, affErr := res.RowsAffected(); affErr != nil {
		return "", "", 0, 0, affErr
	} else if changed == 0 {
		cur, findErr := s.findUploadConflictTarget(ctx, tx, ownerID, u.ParentID, u.NormalizedName, false)
		if findErr != nil {
			return "", "", 0, 0, findErr
		}
		if cur != nil {
			return "", "", 0, 0, uploadConflictError(cur, "同名项目已变化，请重新选择处理方式")
		}
		return "", "", 0, 0, versionConflict()
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO node_versions (id, node_id, version_no, object_id, size_bytes, sha256, etag, author_id, note, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'upload', ?)
	`, newID("ver"), target.ID, newVersion, objectID, meta.SizeBytes, meta.SHA256, nodeETag, ownerID, now); err != nil {
		return "", "", 0, 0, err
	}
	released, err = pruneVersions(ctx, tx, target.ID, target.HistoryLimit+1, now)
	if err != nil {
		return "", "", 0, 0, err
	}
	return target.ID, displayName, newVersion, released, nil
}
