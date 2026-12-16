package files

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// Service implements file, folder and upload endpoints.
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

// RegisterRoutes registers file-related routes on mux.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	s.registerExtras(mux)
	auth := s.authSvc.RequireAuth
	csrf := s.authSvc.RequireCSRF
	mux.Handle("GET /api/v1/files", auth(http.HandlerFunc(s.handleListFiles)))
	mux.Handle("POST /api/v1/folders", auth(csrf(http.HandlerFunc(s.handleCreateFolder))))
	mux.Handle("POST /api/v1/files/markdown", auth(csrf(http.HandlerFunc(s.handleCreateMarkdown))))
	mux.Handle("GET /api/v1/files/{id}", auth(http.HandlerFunc(s.handleGetFile)))
	mux.Handle("PATCH /api/v1/files/{id}", auth(csrf(http.HandlerFunc(s.handlePatchFile))))
	mux.Handle("DELETE /api/v1/files/{id}", auth(csrf(http.HandlerFunc(s.handleDeleteFile))))
	mux.Handle("POST /api/v1/files/{id}/copies", auth(csrf(http.HandlerFunc(s.handleCopyFile))))
	mux.Handle("GET /api/v1/files/{id}/download", auth(http.HandlerFunc(s.handleDownloadFile)))
	mux.Handle("GET /api/v1/files/{id}/preview", auth(http.HandlerFunc(s.handlePreviewFile)))

	mux.Handle("POST /api/v1/uploads", auth(csrf(http.HandlerFunc(s.handleCreateUpload))))
	mux.Handle("GET /api/v1/uploads/{id}", auth(http.HandlerFunc(s.handleGetUpload)))
	mux.Handle("PUT /api/v1/uploads/{id}/parts/{part_no}", auth(csrf(http.HandlerFunc(s.handlePutPart))))
	mux.Handle("POST /api/v1/uploads/{id}/complete", auth(csrf(http.HandlerFunc(s.handleCompleteUpload))))
	mux.Handle("DELETE /api/v1/uploads/{id}", auth(csrf(http.HandlerFunc(s.handleCancelUpload))))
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

func (s *Service) loadOwnedNode(ctx context.Context, ownerID, nodeID string, includeDeleted bool) (*domain.NodeDTO, string, *domain.APIError) {
	q := `SELECT ` + nodeSelectColumns + ` FROM nodes n WHERE n.id = ? AND n.owner_id = ?`
	if !includeDeleted {
		q += ` AND n.deleted_at IS NULL`
	}
	n, orig, err := scanNode(s.database.QueryRow(ctx, q, nodeID, ownerID))
	if err == sql.ErrNoRows {
		return nil, "", errNotFound()
	}
	if err != nil {
		return nil, "", statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询文件失败", true)
	}
	return n, orig, nil
}

func (s *Service) loadNodeByID(ctx context.Context, nodeID string) (*domain.NodeDTO, string, *domain.APIError) {
	n, orig, err := scanNode(s.database.QueryRow(ctx, `SELECT `+nodeSelectColumns+` FROM nodes n WHERE n.id = ?`, nodeID))
	if err == sql.ErrNoRows {
		return nil, "", errNotFound()
	}
	if err != nil {
		return nil, "", statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询文件失败", true)
	}
	return n, orig, nil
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

func errQuota(msg string) *domain.APIError {
	return domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, msg, false)
}

func errStorageUnavailable(msg string) *domain.APIError {
	return domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, msg, true)
}

func statusErr(status int, code, msg string, retryable bool) *domain.APIError {
	return domain.NewAPIError(status, code, msg, retryable)
}

func asAPIError(err error, status int, code, msg string) *domain.APIError {
	if ae, ok := err.(*domain.APIError); ok {
		return ae
	}
	return domain.NewAPIError(status, code, msg, status >= 500)
}

func normalizeName(name string) (display, normalized string) {
	display = norm.NFC.String(strings.TrimSpace(name))
	return display, display
}

func computeETag(nodeID string, version int, updatedAt, name string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s|%s", nodeID, version, updatedAt, name)))
	return hex.EncodeToString(sum[:])
}

func classifyFileType(name, mimeType string) (fileType, mediaKind string) {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if i := strings.Index(mt, ";"); i >= 0 {
		mt = strings.TrimSpace(mt[:i])
	}
	switch {
	case strings.HasPrefix(mt, "image/"):
		return "image", ""
	case mt == "application/pdf":
		return "pdf", ""
	case strings.HasPrefix(mt, "video/"):
		return "video", "video"
	case strings.HasPrefix(mt, "audio/"):
		return "video", "audio"
	case strings.Contains(mt, "zip") || strings.Contains(mt, "tar") || strings.Contains(mt, "gzip") || strings.Contains(mt, "rar") || strings.Contains(mt, "7z"):
		return "archive", ""
	}
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg", ".ico", ".avif":
		return "image", ""
	case ".pdf":
		return "pdf", ""
	case ".mp4", ".mkv", ".mov", ".webm", ".avi", ".m4v":
		return "video", "video"
	case ".mp3", ".wav", ".flac", ".aac", ".ogg", ".m4a":
		return "video", "audio"
	case ".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar":
		return "archive", ""
	case ".go", ".js", ".jsx", ".ts", ".tsx", ".py", ".rs", ".java", ".c", ".cpp", ".h", ".hpp",
		".css", ".scss", ".html", ".htm", ".sh", ".sql", ".yaml", ".yml", ".toml", ".json", ".xml":
		return "code", ""
	default:
		return "doc", ""
	}
}

func sniffMimeByName(name string, declared string) string {
	if strings.TrimSpace(declared) != "" {
		return declared
	}
	if ext := path.Ext(name); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			return mt
		}
	}
	return "application/octet-stream"
}

func (s *Service) resolvePolicy(ctx context.Context, ownerID, requested string) (string, domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	policyID := strings.TrimSpace(requested)
	if policyID == "" {
		var def string
		err := s.database.QueryRow(ctx, `
			SELECT g.default_policy_id
			FROM users u JOIN groups g ON g.id = u.group_id
			WHERE u.id = ?
		`, ownerID).Scan(&def)
		if err == nil && strings.TrimSpace(def) != "" {
			policyID = def
		}
	}
	if policyID == "" {
		var def string
		err := s.database.QueryRow(ctx, `SELECT id FROM storage_policies WHERE is_default = 1 AND enabled = 1 LIMIT 1`).Scan(&def)
		if err == nil {
			policyID = def
		}
	}
	if policyID == "" {
		policyID = "pol-local"
	}
	driver, info, apiErr := s.storageReg.DriverForPolicy(ctx, policyID)
	if apiErr != nil {
		return "", nil, nil, apiErr
	}
	if info == nil {
		info = &domain.StoragePolicyInfo{ID: policyID}
	}
	return policyID, driver, info, nil
}

func (s *Service) forUpdate(query string) string {
	if s.database != nil && s.database.Dialect == db.DialectPostgres {
		return query + " FOR UPDATE"
	}
	return query
}

func (s *Service) resolveFolderPolicy(ctx context.Context, ownerID, requested string) (string, *domain.APIError) {
	isEnabled := func(policyID string) bool {
		policyID = strings.TrimSpace(policyID)
		if policyID == "" {
			return false
		}
		var id string
		err := s.database.QueryRow(ctx, `SELECT id FROM storage_policies WHERE id = ? AND enabled = 1`, policyID).Scan(&id)
		return err == nil && id != ""
	}
	requested = strings.TrimSpace(requested)
	if requested != "" {
		if isEnabled(requested) {
			return requested, nil
		}
	}
	var groupDefault string
	if err := s.database.QueryRow(ctx, `
		SELECT g.default_policy_id FROM users u JOIN groups g ON g.id = u.group_id WHERE u.id = ?
	`, ownerID).Scan(&groupDefault); err == nil && isEnabled(groupDefault) {
		return groupDefault, nil
	}
	var defaultPolicy string
	if err := s.database.QueryRow(ctx, `SELECT id FROM storage_policies WHERE is_default = 1 AND enabled = 1 LIMIT 1`).Scan(&defaultPolicy); err == nil && defaultPolicy != "" {
		return defaultPolicy, nil
	}
	return "pol-local", nil
}

// commitQuotaInTx transitions a DB-backed quota reservation to committed in the
// current transaction and updates users quota counters atomically. It returns
// true when a DB reservation existed (so callers must not call authSvc.CommitQuota).
func (s *Service) commitQuotaInTx(ctx context.Context, tx *db.Tx, userID, operationID string, actualBytes int64, now string) (bool, error) {
	var resUserID, resStatus string
	var resBytes int64
	err := tx.QueryRow(ctx, `SELECT user_id, bytes, status FROM quota_reservations WHERE operation_id = ?`, operationID).
		Scan(&resUserID, &resBytes, &resStatus)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if resUserID != userID {
		return true, domain.NewAPIError(http.StatusConflict, domain.CodeIdempotencyClash, "配额预留不属于当前用户", false)
	}
	switch resStatus {
	case "committed":
		return true, nil
	case "released":
		return true, domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "配额预留已释放，无法提交", false)
	case "reserved":
		if _, err := tx.Exec(ctx, `
			UPDATE quota_reservations SET status = 'committed', updated_at = ?
			WHERE operation_id = ? AND user_id = ? AND status = 'reserved'
		`, now, operationID, userID); err != nil {
			return true, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE users SET
				quota_reserved_bytes = CASE WHEN quota_reserved_bytes > ? THEN quota_reserved_bytes - ? ELSE 0 END,
				quota_used_bytes = quota_used_bytes + ?,
				updated_at = ?
			WHERE id = ?
		`, resBytes, resBytes, actualBytes, now, userID); err != nil {
			return true, err
		}
		return true, nil
	default:
		return true, fmt.Errorf("unknown quota reservation status: %s", resStatus)
	}
}

func (s *Service) policyMaxFileSize(info *domain.StoragePolicyInfo) int64 {
	if info != nil && info.MaxFileSizeBytes != "" {
		if n, err := domain.ParseBytesString(info.MaxFileSizeBytes); err == nil && n > 0 {
			return n
		}
	}
	if s.cfg != nil && s.cfg.MaxUploadBytes > 0 {
		return s.cfg.MaxUploadBytes
	}
	return 5 * 1024 * 1024 * 1024
}

func (s *Service) retentionDays(ctx context.Context, ownerID string) int {
	var days int
	err := s.database.QueryRow(ctx, `
		SELECT g.trash_retention_days
		FROM users u JOIN groups g ON g.id = u.group_id
		WHERE u.id = ?
	`, ownerID).Scan(&days)
	if err == nil && days >= 0 {
		return days
	}
	if s.cfg != nil && s.cfg.TrashRetentionDays >= 0 {
		return s.cfg.TrashRetentionDays
	}
	return 30
}

func (s *Service) cursorSecret() []byte {
	if s.cfg != nil && len(s.cfg.CursorSecret) > 0 {
		return s.cfg.CursorSecret
	}
	if s.cfg != nil {
		return s.cfg.SessionSecret
	}
	return []byte("meowpan-cursor")
}

func (s *Service) validateParent(ctx context.Context, ownerID, parentID string) (string, *domain.APIError) {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" || parentID == "root" {
		return "root", nil
	}
	var kind string
	err := s.database.QueryRow(ctx, `
		SELECT n.kind FROM nodes n
		WHERE n.id = ? AND n.owner_id = ? AND n.deleted_at IS NULL
	`, parentID, ownerID).Scan(&kind)
	if err == sql.ErrNoRows || kind != "folder" {
		return "", errInvalid("目标目录无效")
	}
	if err != nil {
		return "", statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询目标目录失败", true)
	}
	return parentID, nil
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

func (s *Service) recordAudit(ctx context.Context, r *http.Request, p *domain.Principal, action, targetType, targetID string, details map[string]any) {
	durMs := int64(0)
	if s.database == nil {
		return
	}
	ev := domain.AuditEventDTO{
		Level:      "info",
		Service:    "api",
		Action:     action,
		ActorID:    p.UserID,
		ActorRole:  p.Role,
		TargetType: targetType,
		TargetID:   targetID,
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		DurationMs: durMs,
		Details:    details,
	}
	s.database.RecordAudit(ctx, ev)
}

func (s *Service) recursiveSubtreeIDs(ctx context.Context, ownerID, rootID string) ([]string, error) {
	rows, err := s.database.Query(ctx, `
		WITH RECURSIVE sub(id) AS (
			SELECT id FROM nodes WHERE id = ? AND owner_id = ?
			UNION ALL
			SELECT n.id FROM nodes n JOIN sub ON n.parent_id = sub.id
			WHERE n.owner_id = ? AND n.deleted_at IS NULL
		)
		SELECT id FROM sub
	`, rootID, ownerID, ownerID)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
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

func parseRangeHeader(header string, total int64) (start, end int64, isRange bool, invalid bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, total - 1, false, false
	}
	if !strings.HasPrefix(header, "bytes=") {
		return 0, 0, true, true
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if strings.Contains(spec, ",") {
		spec = strings.Split(spec, ",")[0]
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, true, true
	}
	a, b := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if a == "" {
		// suffix range: last N bytes
		var n int64
		if _, err := fmt.Sscanf(b, "%d", &n); err != nil || n <= 0 {
			return 0, 0, true, true
		}
		if n > total {
			n = total
		}
		if total == 0 {
			return 0, 0, true, true
		}
		return total - n, total - 1, true, false
	}
	var st int64
	if _, err := fmt.Sscanf(a, "%d", &st); err != nil || st < 0 || (total > 0 && st >= total) {
		return 0, 0, true, true
	}
	if total == 0 && st != 0 {
		return 0, 0, true, true
	}
	if b == "" {
		return st, total - 1, true, false
	}
	var en int64
	if _, err := fmt.Sscanf(b, "%d", &en); err != nil || en < st {
		return 0, 0, true, true
	}
	if total > 0 && en >= total {
		en = total - 1
	}
	return st, en, true, false
}

func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\r", "")
	name = strings.ReplaceAll(name, "\n", "")
	name = strings.ReplaceAll(name, `"`, "'")
	if strings.TrimSpace(name) == "" {
		return "download"
	}
	return name
}

func newID(prefix string) string {
	return prefix + "-" + uuid.NewString()
}

func nowString() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func (s *Service) writeIdempotent(w http.ResponseWriter, r *http.Request, actorID, idemKey string, reqBody []byte, status int, data any) {
	reqID := httpwrap.RequestID(r.Context())
	payload, _ := json.Marshal(map[string]any{"data": data, "request_id": reqID})
	httpwrap.SaveIdempotency(r.Context(), s.database, actorID, r.Method, r.URL.Path, idemKey, reqBody, status, payload)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Request-Id", reqID)
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

func writeCachedIdempotent(w http.ResponseWriter, r *http.Request, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Request-Id", httpwrap.RequestID(r.Context()))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Service) checkIdempotency(w http.ResponseWriter, r *http.Request, actorID string) ([]byte, string, bool) {
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idemKey == "" {
		return nil, "", false
	}
	body, err := httpwrap.ReadBodyAndRestore(r)
	if err != nil {
		httpwrap.WriteError(w, r, errInvalid("请求体读取失败"))
		return nil, "", true
	}
	cachedStatus, cachedBody, found, apiErr := httpwrap.CheckIdempotency(r.Context(), s.database, actorID, r.Method, r.URL.Path, idemKey, body)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return nil, "", true
	}
	if found {
		writeCachedIdempotent(w, r, cachedStatus, cachedBody)
		return nil, "", true
	}
	return body, idemKey, false
}
