package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	googleFolderMIME       = "application/vnd.google-apps.folder"
	maxExportBytes         = 10 * 1024 * 1024
	minDriveChunk          = 256 * 1024
	driveFileFields        = "id,name,mimeType,size,modifiedTime,parents,version,capabilities,trashed,webViewLink,resourceKey"
	statusResumeIncomplete = 308
)

type driveFile struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	MimeType     string          `json:"mimeType"`
	Size         string          `json:"size"`
	ModifiedTime string          `json:"modifiedTime"`
	Parents      []string        `json:"parents"`
	Version      string          `json:"version"`
	Capabilities map[string]bool `json:"capabilities"`
	Trashed      bool            `json:"trashed"`
	WebViewLink  string          `json:"webViewLink"`
	ResourceKey  string          `json:"resourceKey"`
}

type driveItem struct {
	ID           string          `json:"id"`
	RemoteFileID string          `json:"remote_file_id"`
	ProxyID      string          `json:"proxy_id,omitempty"`
	Name         string          `json:"name"`
	MimeType     string          `json:"mime_type"`
	Kind         string          `json:"kind"`
	SizeBytes    string          `json:"size_bytes"`
	ModifiedTime string          `json:"modified_time,omitempty"`
	Version      string          `json:"version,omitempty"`
	Parents      []string        `json:"parents"`
	Capabilities map[string]bool `json:"capabilities"`
	Trashed      bool            `json:"trashed"`
	ResourceKey  string          `json:"resource_key,omitempty"`
	WebViewLink  string          `json:"web_view_link,omitempty"`
}

func (f *driveFile) toItem() driveItem {
	parents := f.Parents
	if parents == nil {
		parents = []string{}
	}
	caps := f.Capabilities
	if caps == nil {
		caps = map[string]bool{}
	}
	size := f.Size
	if size == "" {
		size = "0"
	}
	kind := "file"
	if f.MimeType == googleFolderMIME {
		kind = "folder"
	}
	return driveItem{
		ID:           f.ID,
		RemoteFileID: f.ID,
		Name:         f.Name,
		MimeType:     f.MimeType,
		Kind:         kind,
		SizeBytes:    size,
		ModifiedTime: f.ModifiedTime,
		Version:      f.Version,
		Parents:      parents,
		Capabilities: caps,
		Trashed:      f.Trashed,
		ResourceKey:  f.ResourceKey,
		WebViewLink:  f.WebViewLink,
	}
}

func (s *Service) handleListConnections(w http.ResponseWriter, r *http.Request) {
	principal := domain.PrincipalFromContext(r.Context())
	if principal == nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "请先登录", false))
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT `+connectionColumns+` FROM cloud_connections WHERE user_id = ? ORDER BY created_at DESC`, principal.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true))
		return
	}
	defer rows.Close()
	out := make([]domain.CloudConnectionDTO, 0)
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true))
			return
		}
		out = append(out, c.toDTO())
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, out)
}

func (s *Service) handlePickerToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if conn.ProviderKey != providerGoogleDrive {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该云盘连接不支持 Google Picker", false))
		return
	}
	token, updated, apiErr := s.ensureAccessToken(r.Context(), conn.ID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	expiresAt := time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
	if updated != nil && updated.AccessExpiresAt.Valid && updated.AccessExpiresAt.String != "" {
		expiresAt = updated.AccessExpiresAt.String
	}
	pickerKey, pickerAppID := "", ""
	if s.cfg != nil {
		pickerKey = s.cfg.GoogleDrive.PickerAPIKey
		pickerAppID = s.cfg.GoogleDrive.PickerAppID
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		AccessToken  string `json:"access_token"`
		ExpiresAt    string `json:"expires_at"`
		PickerAPIKey string `json:"picker_api_key"`
		PickerAppID  string `json:"picker_app_id"`
	}{
		AccessToken:  token,
		ExpiresAt:    expiresAt,
		PickerAPIKey: pickerKey,
		PickerAppID:  pickerAppID,
	})
}

type pickerItemsRequest struct {
	Items []struct {
		FileID      string `json:"file_id"`
		ResourceKey string `json:"resource_key"`
	} `json:"items"`
}

func (s *Service) handlePickerItems(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if conn.ProviderKey != providerGoogleDrive {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该云盘连接不支持 Google Picker", false))
		return
	}
	var req pickerItemsRequest
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if len(req.Items) == 0 {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请选择至少一个文件", false))
		return
	}
	principal := domain.PrincipalFromContext(r.Context())
	registered := make([]driveItem, 0, len(req.Items))
	for _, input := range req.Items {
		fileID := strings.TrimSpace(input.FileID)
		if fileID == "" {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "文件 ID 不能为空", false))
			return
		}
		meta, apiErr := s.getFileMeta(r.Context(), conn, fileID, input.ResourceKey)
		if apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		// Disconnect fence: discard successful remote results once connection leaves connected.
		fresh, err := s.loadConnectionByID(r.Context(), conn.ID)
		if err != nil || fresh.Status != domain.ConnConnected {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "连接已断开，结果已丢弃", false))
			return
		}
		resKey := input.ResourceKey
		if resKey == "" {
			resKey = meta.ResourceKey
		}
		sizeBytes := int64(0)
		if meta.Size != "" {
			if n, err := strconv.ParseInt(meta.Size, 10, 64); err == nil {
				sizeBytes = n
			}
		}
		parent := ""
		if len(meta.Parents) > 0 {
			parent = meta.Parents[0]
		}
		caps := meta.Capabilities
		if caps == nil {
			caps = map[string]bool{}
		}
		capsJSON, _ := json.Marshal(caps)
		now := domain.NowUTC()
		proxyID := "rit-" + uuid.NewString()
		_, err = s.db.Exec(r.Context(), `
			INSERT INTO remote_items (proxy_id, connection_id, user_id, remote_file_id, resource_key, parent_remote_id, name, mime_type, size_bytes, modified_time, remote_version, capabilities_json, trashed, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(connection_id, remote_file_id) DO UPDATE SET
				resource_key = excluded.resource_key,
				parent_remote_id = excluded.parent_remote_id,
				name = excluded.name,
				mime_type = excluded.mime_type,
				size_bytes = excluded.size_bytes,
				modified_time = excluded.modified_time,
				remote_version = excluded.remote_version,
				capabilities_json = excluded.capabilities_json,
				trashed = excluded.trashed,
				updated_at = excluded.updated_at
		`, proxyID, conn.ID, principal.UserID, fileID, resKey, parent, meta.Name, meta.MimeType, sizeBytes, meta.ModifiedTime, meta.Version, string(capsJSON), boolInt(meta.Trashed), now, now)
		if err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "保存授权文件失败", true))
			return
		}
		var storedProxyID string
		_ = s.db.QueryRow(r.Context(), `SELECT proxy_id FROM remote_items WHERE connection_id = ? AND remote_file_id = ?`, conn.ID, fileID).Scan(&storedProxyID)
		item := meta.toItem()
		item.ProxyID = storedProxyID
		item.ResourceKey = resKey
		registered = append(registered, item)
	}
	s.audit(r.Context(), "drive.picker_items", principal.UserID, principal.Role, "cloud_connection", conn.ID, "", map[string]any{
		"count": len(registered),
	})
	httpwrap.WriteJSON(w, r, http.StatusOK, registered)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Service) getFileMeta(ctx context.Context, conn *connection, fileID, resourceKey string) (*driveFile, *domain.APIError) {
	q := url.Values{}
	q.Set("fields", driveFileFields)
	q.Set("supportsAllDrives", "true")
	headers := map[string]string{}
	if resourceKey != "" {
		headers["X-Goog-Drive-Resource-Keys"] = fileID + "/" + resourceKey
	}
	var meta driveFile
	if apiErr := s.driveJSONHeaders(ctx, conn, http.MethodGet, "/files/"+url.PathEscape(fileID), q, nil, headers, &meta); apiErr != nil {
		return nil, apiErr
	}
	return &meta, nil
}

func (s *Service) handleListFiles(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if conn.ProviderKey != providerGoogleDrive {
		s.handleProviderListFiles(w, r, conn)
		return
	}
	qp := r.URL.Query()
	parentID := strings.TrimSpace(qp.Get("parent_id"))
	search := qp.Get("q")
	pageToken := qp.Get("page_token")
	limit := 50
	if raw := strings.TrimSpace(qp.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "limit 参数无效", false))
			return
		}
		limit = n
	}
	if limit > 100 {
		limit = 100
	}
	parts := []string{"trashed = false"}
	if parentID != "" {
		parts = append(parts, "'"+escapeDriveQueryValue(parentID)+"' in parents")
	}
	if strings.TrimSpace(search) != "" {
		parts = append(parts, "name contains '"+escapeDriveQueryValue(search)+"'")
	}
	driveQ := strings.Join(parts, " and ")
	q := url.Values{}
	q.Set("q", driveQ)
	q.Set("pageSize", strconv.Itoa(limit))
	q.Set("spaces", "drive")
	q.Set("supportsAllDrives", "true")
	q.Set("includeItemsFromAllDrives", "true")
	q.Set("fields", "nextPageToken,incompleteSearch,files(id,name,mimeType,size,modifiedTime,parents,version,capabilities,trashed,webViewLink,resourceKey)")
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	var resp struct {
		NextPageToken    string      `json:"nextPageToken"`
		IncompleteSearch bool        `json:"incompleteSearch"`
		Files            []driveFile `json:"files"`
	}
	if apiErr := s.driveJSON(r.Context(), conn, http.MethodGet, "/files", q, nil, &resp); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	items := make([]driveItem, 0, len(resp.Files))
	for i := range resp.Files {
		items = append(items, resp.Files[i].toItem())
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		Items            []driveItem `json:"items"`
		NextPageToken    string      `json:"next_page_token"`
		IncompleteSearch bool        `json:"incomplete_search"`
		ScopeLabel       string      `json:"scope_label"`
	}{
		Items:            items,
		NextPageToken:    resp.NextPageToken,
		IncompleteSearch: resp.IncompleteSearch,
		ScopeLabel:       "已授权文件",
	})
}

func (s *Service) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	var req struct {
		Name     string `json:"name"`
		ParentID string `json:"parent_id"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "目录名称不能为空", false)
		apiErr.FieldErrors = map[string]string{"name": "目录名称不能为空"}
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if conn.ProviderKey != providerGoogleDrive {
		s.handleProviderCreateFolder(w, r, conn, req.Name, strings.TrimSpace(req.ParentID))
		return
	}
	body := map[string]any{
		"name":     req.Name,
		"mimeType": googleFolderMIME,
	}
	if strings.TrimSpace(req.ParentID) != "" {
		body["parents"] = []string{strings.TrimSpace(req.ParentID)}
	}
	q := url.Values{}
	q.Set("supportsAllDrives", "true")
	q.Set("fields", driveFileFields)
	var created driveFile
	if apiErr := s.driveJSON(r.Context(), conn, http.MethodPost, "/files", q, body, &created); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusCreated, created.toItem())
}

type updateFileRequest struct {
	Name           string `json:"name"`
	AddParentID    string `json:"add_parent_id"`
	RemoveParentID string `json:"remove_parent_id"`
}

func (s *Service) handleUpdateFile(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	fileID := r.PathValue("file_id")
	if fileID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少文件 ID", false))
		return
	}
	var req updateFileRequest
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.AddParentID = strings.TrimSpace(req.AddParentID)
	req.RemoveParentID = strings.TrimSpace(req.RemoveParentID)
	if req.Name == "" && req.AddParentID == "" && req.RemoveParentID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "未提供可更新字段", false))
		return
	}
	if conn.ProviderKey != providerGoogleDrive {
		if req.Name == "" && req.AddParentID == "" {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "未提供可更新字段", false))
			return
		}
		s.handleProviderUpdateFile(w, r, conn, fileID, req)
		return
	}
	meta, apiErr := s.getFileMeta(r.Context(), conn, fileID, "")
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	body := map[string]any{}
	if req.Name != "" {
		if !meta.Capabilities["canRename"] {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权重命名该 Google Drive 文件", false))
			return
		}
		body["name"] = req.Name
	}
	addParent := req.AddParentID
	removeParent := req.RemoveParentID
	if addParent != "" || removeParent != "" {
		if !meta.Capabilities["canMoveItemWithinDrive"] {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权移动该 Google Drive 文件", false))
			return
		}
		if addParent != "" && addParent == fileID {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "不能将文件夹移动到其自身", false))
			return
		}
		if addParent != "" && removeParent == "" && len(meta.Parents) > 0 {
			removeParent = strings.Join(meta.Parents, ",")
		}
	}
	q := url.Values{}
	q.Set("supportsAllDrives", "true")
	q.Set("fields", driveFileFields)
	if addParent != "" {
		q.Set("addParents", addParent)
	}
	if removeParent != "" {
		q.Set("removeParents", removeParent)
	}
	var updated driveFile
	if apiErr := s.driveJSON(r.Context(), conn, http.MethodPatch, "/files/"+url.PathEscape(fileID), q, body, &updated); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, updated.toItem())
}

func (s *Service) handleCopyFile(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	fileID := r.PathValue("file_id")
	if fileID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少文件 ID", false))
		return
	}
	var req struct {
		Name     string `json:"name"`
		ParentID string `json:"parent_id"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	_ = r.Body.Close()
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "读取请求体失败", false))
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体格式无效", false))
			return
		}
	}
	if conn.ProviderKey != providerGoogleDrive {
		s.handleProviderCopyFile(w, r, conn, fileID, strings.TrimSpace(req.Name), strings.TrimSpace(req.ParentID))
		return
	}
	meta, apiErr := s.getFileMeta(r.Context(), conn, fileID, "")
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if !meta.Capabilities["canCopy"] {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权复制该 Google Drive 文件", false))
		return
	}
	parentID := strings.TrimSpace(req.ParentID)
	if parentID == "" && len(meta.Parents) > 0 {
		parentID = meta.Parents[0]
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Copy of " + meta.Name
	}
	body := map[string]any{"name": name}
	if parentID != "" {
		body["parents"] = []string{parentID}
	}
	q := url.Values{}
	q.Set("supportsAllDrives", "true")
	q.Set("fields", driveFileFields)
	var copied driveFile
	if apiErr := s.driveJSON(r.Context(), conn, http.MethodPost, "/files/"+url.PathEscape(fileID)+"/copy", q, body, &copied); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusCreated, copied.toItem())
}

func (s *Service) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	fileID := r.PathValue("file_id")
	if fileID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少文件 ID", false))
		return
	}
	restore := strings.EqualFold(r.URL.Query().Get("restore"), "true") || r.URL.Query().Get("restore") == "1"
	if conn.ProviderKey != providerGoogleDrive {
		s.handleProviderDeleteFile(w, r, conn, fileID, restore)
		return
	}
	meta, apiErr := s.getFileMeta(r.Context(), conn, fileID, "")
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if restore {
		if !meta.Capabilities["canUntrash"] {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权恢复该 Google Drive 文件", false))
			return
		}
	} else if !meta.Capabilities["canTrash"] {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权将该 Google Drive 文件移入回收站", false))
		return
	}
	q := url.Values{}
	q.Set("supportsAllDrives", "true")
	q.Set("fields", driveFileFields)
	// M3 only trashes/untrashes via files.update; permanent files.delete is never invoked.
	body := map[string]any{"trashed": !restore}
	var updated driveFile
	if apiErr := s.driveJSON(r.Context(), conn, http.MethodPatch, "/files/"+url.PathEscape(fileID), q, body, &updated); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, updated.toItem())
}

func (s *Service) handleQuota(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if conn.ProviderKey != providerGoogleDrive {
		s.handleProviderQuota(w, r, conn)
		return
	}
	q := url.Values{}
	q.Set("fields", "storageQuota,user")
	var about struct {
		StorageQuota struct {
			Limit             string `json:"limit"`
			Usage             string `json:"usage"`
			UsageInDrive      string `json:"usageInDrive"`
			UsageInDriveTrash string `json:"usageInDriveTrash"`
		} `json:"storageQuota"`
		User struct {
			PermissionID string `json:"permissionId"`
			EmailAddress string `json:"emailAddress"`
			DisplayName  string `json:"displayName"`
		} `json:"user"`
	}
	if apiErr := s.driveJSON(r.Context(), conn, http.MethodGet, "/about", q, nil, &about); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	metricString := func(raw string) *string {
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		v := raw
		return &v
	}
	usage := metricString(about.StorageQuota.Usage)
	usageDrive := metricString(about.StorageQuota.UsageInDrive)
	usageTrash := metricString(about.StorageQuota.UsageInDriveTrash)
	limitMetric := domain.NullableMetric{}
	if strings.TrimSpace(about.StorageQuota.Limit) == "" {
		limitMetric = domain.NullableMetric{Value: nil, Reason: "unknown"}
	} else if n, err := strconv.ParseInt(strings.TrimSpace(about.StorageQuota.Limit), 10, 64); err == nil {
		v := domain.FormatBytesString(n)
		limitMetric = domain.NullableMetric{Value: &v}
	} else {
		limitMetric = domain.NullableMetric{Value: nil, Reason: "unknown"}
	}
	remoteEmail := about.User.EmailAddress
	if remoteEmail == "" {
		remoteEmail = conn.RemoteEmail
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		UsageBytes             *string               `json:"usage_bytes"`
		UsageInDriveBytes      *string               `json:"usage_in_drive_bytes"`
		UsageInDriveTrashBytes *string               `json:"usage_in_drive_trash_bytes"`
		Limit                  domain.NullableMetric `json:"limit"`
		RemoteEmail            string                `json:"remote_email"`
	}{
		UsageBytes:             usage,
		UsageInDriveBytes:      usageDrive,
		UsageInDriveTrashBytes: usageTrash,
		Limit:                  limitMetric,
		RemoteEmail:            remoteEmail,
	})
}

type uploadSource struct {
	reader   io.ReadSeeker
	size     int64
	name     string
	parentID string
	mimeType string
}

func (s *Service) parseUploadRequest(r *http.Request) (*uploadSource, func(), *domain.APIError) {
	maxBytes := int64(0)
	if s.cfg != nil && s.cfg.MaxUploadBytes > 0 {
		maxBytes = s.cfg.MaxUploadBytes
	}
	tooLarge := func() *domain.APIError {
		return domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, "文件超过允许的最大上传大小", false)
	}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if maxBytes > 0 {
			// Allow a bounded multipart envelope overhead on top of the file limit.
			r.Body = http.MaxBytesReader(nil, r.Body, maxBytes+1<<20)
		}
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			if maxBytes > 0 && strings.Contains(err.Error(), "request body too large") {
				return nil, nil, tooLarge()
			}
			return nil, nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "解析上传表单失败", false)
		}
		name := strings.TrimSpace(r.FormValue("name"))
		parentID := strings.TrimSpace(r.FormValue("parent_id"))
		mimeType := strings.TrimSpace(r.FormValue("mime_type"))
		var file multipart.File
		var header *multipart.FileHeader
		var err error
		if f, h, ferr := r.FormFile("file"); ferr == nil {
			file, header, err = f, h, nil
		} else if r.MultipartForm != nil {
			for _, fl := range r.MultipartForm.File {
				if len(fl) > 0 {
					header = fl[0]
					file, err = header.Open()
					break
				}
			}
		}
		if file == nil || err != nil || header == nil {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
			return nil, nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少上传文件", false)
		}
		cleanup := func() {
			_ = file.Close()
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}
		if name == "" {
			name = header.Filename
		}
		if mimeType == "" {
			mimeType = header.Header.Get("Content-Type")
		}
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			cleanup()
			return nil, nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "无法读取上传文件", true)
		}
		if maxBytes > 0 && header.Size > maxBytes {
			cleanup()
			return nil, nil, tooLarge()
		}
		if strings.TrimSpace(name) == "" {
			cleanup()
			apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "文件名不能为空", false)
			apiErr.FieldErrors = map[string]string{"name": "文件名不能为空"}
			return nil, nil, apiErr
		}
		return &uploadSource{
			reader:   file,
			size:     header.Size,
			name:     name,
			parentID: parentID,
			mimeType: mimeType,
		}, cleanup, nil
	}

	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		name = strings.TrimSpace(r.Header.Get("X-File-Name"))
	}
	parentID := strings.TrimSpace(r.URL.Query().Get("parent_id"))
	mimeType := strings.TrimSpace(r.URL.Query().Get("mime_type"))
	if mimeType == "" {
		rawCT := strings.TrimSpace(r.Header.Get("Content-Type"))
		if idx := strings.Index(rawCT, ";"); idx >= 0 {
			rawCT = strings.TrimSpace(rawCT[:idx])
		}
		if rawCT != "" {
			mimeType = rawCT
		}
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	if name == "" {
		apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "文件名不能为空", false)
		apiErr.FieldErrors = map[string]string{"name": "文件名不能为空"}
		return nil, nil, apiErr
	}
	tmp, err := os.CreateTemp("", "meowpan-drive-upload-*")
	if err != nil {
		return nil, nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "创建临时上传文件失败", true)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	var n int64
	var copyErr error
	if maxBytes > 0 {
		n, copyErr = io.Copy(tmp, io.LimitReader(r.Body, maxBytes+1))
	} else {
		n, copyErr = io.Copy(tmp, r.Body)
	}
	_ = r.Body.Close()
	if copyErr != nil {
		cleanup()
		return nil, nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "读取上传内容失败", false)
	}
	if maxBytes > 0 && n > maxBytes {
		cleanup()
		return nil, nil, tooLarge()
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取临时上传文件失败", true)
	}
	return &uploadSource{
		reader:   tmp,
		size:     n,
		name:     name,
		parentID: parentID,
		mimeType: mimeType,
	}, cleanup, nil
}

func (s *Service) effectiveUploadChunkSize() int64 {
	chunk := s.UploadChunkSize
	if chunk <= 0 && s.cfg != nil {
		chunk = s.cfg.DefaultChunkBytes
	}
	if chunk <= 0 {
		chunk = 8 * 1024 * 1024
	}
	if chunk < minDriveChunk {
		chunk = minDriveChunk
	}
	// Must be a multiple of 256 KiB.
	chunk = (chunk / minDriveChunk) * minDriveChunk
	if chunk <= 0 {
		chunk = minDriveChunk
	}
	return chunk
}

func (s *Service) handleUpload(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if conn.ProviderKey != providerGoogleDrive {
		s.handleProviderUpload(w, r, conn)
		return
	}
	src, cleanup, apiErr := s.parseUploadRequest(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	defer cleanup()
	if s.cfg != nil && s.cfg.MaxUploadBytes > 0 && src.size > s.cfg.MaxUploadBytes {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, "文件超过允许的最大上传大小", false))
		return
	}

	metadata := map[string]any{
		"name":     src.name,
		"mimeType": src.mimeType,
	}
	if src.parentID != "" {
		metadata["parents"] = []string{src.parentID}
	}
	initBody, _ := json.Marshal(metadata)
	q := url.Values{}
	q.Set("uploadType", "resumable")
	q.Set("supportsAllDrives", "true")
	q.Set("fields", driveFileFields)
	initURL := s.uploadBaseURL() + "/files?" + q.Encode()
	resp, _, apiErr := s.doAuthed(r.Context(), conn.ID, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, initURL, bytes.NewReader(initBody))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		req.Header.Set("X-Upload-Content-Type", src.mimeType)
		req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(src.size, 10))
		req.Header.Set("User-Agent", "MeowPan")
		return req, nil
	})
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errCopy := mapDriveResponse(resp)
		_ = resp.Body.Close()
		httpwrap.WriteError(w, r, errCopy)
		return
	}
	sessionURI := resp.Header.Get("Location")
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if sessionURI == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Google Drive 未返回上传会话地址", true))
		return
	}

	uploaded, apiErr := s.uploadResumable(r.Context(), conn, src, sessionURI)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	// Disconnect fence: discard the success response if the connection left connected.
	fresh, ferr := s.loadConnectionByID(r.Context(), conn.ID)
	if ferr != nil || fresh.Status != domain.ConnConnected {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "连接已断开，上传结果已丢弃", false))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusCreated, uploaded.toItem())
}

func (s *Service) putUploadOnce(ctx context.Context, connID, sessionURI, contentRange string, data []byte) (*http.Response, *domain.APIError) {
	resp, _, apiErr := s.doAuthedN(ctx, connID, 0, func(token string) (*http.Request, error) {
		var rdr io.Reader
		if data != nil {
			rdr = bytes.NewReader(data)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURI, rdr)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Range", contentRange)
		if data != nil {
			req.ContentLength = int64(len(data))
		} else {
			req.ContentLength = 0
		}
		req.Header.Set("User-Agent", "MeowPan")
		return req, nil
	})
	return resp, apiErr
}

func parse308NextOffset(resp *http.Response) int64 {
	rangeHdr := strings.TrimSpace(resp.Header.Get("Range"))
	if rangeHdr == "" {
		return 0
	}
	rangeHdr = strings.TrimPrefix(rangeHdr, "bytes=")
	parts := strings.SplitN(rangeHdr, "-", 2)
	if len(parts) != 2 {
		return 0
	}
	end, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || end < 0 {
		return 0
	}
	return end + 1
}

func parseUploadedFile(resp *http.Response) (*driveFile, *domain.APIError) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "读取上传结果失败", true)
	}
	var f driveFile
	if err := json.Unmarshal(bytes.TrimSpace(raw), &f); err != nil || f.ID == "" {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "解析上传结果失败", true)
	}
	return &f, nil
}

func (s *Service) uploadResumable(ctx context.Context, conn *connection, src *uploadSource, sessionURI string) (*driveFile, *domain.APIError) {
	total := src.size
	chunkSize := s.effectiveUploadChunkSize()
	maxRetries := s.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	offset := int64(0)
	attempt := 0
	inFlightAttempts := 0

	finalize := func(resp *http.Response) (*driveFile, *domain.APIError, bool) {
		// Returns (file, apiErr, retryable)
		switch resp.StatusCode {
		case http.StatusOK, http.StatusCreated:
			f, apiErr := parseUploadedFile(resp)
			_ = resp.Body.Close()
			return f, apiErr, false
		case statusResumeIncomplete:
			next := parse308NextOffset(resp)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			offset = next
			return nil, nil, false
		default:
			apiErr := mapDriveResponse(resp)
			_ = resp.Body.Close()
			return nil, apiErr, apiErr.Retryable
		}
	}

	for {
		if ctx.Err() != nil {
			return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "上传已取消", true)
		}
		if inFlightAttempts > 100000 {
			return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "上传会话未能收敛", true)
		}
		inFlightAttempts++

		var contentRange string
		var data []byte
		if total == 0 {
			contentRange = "bytes */0"
		} else if offset >= total {
			contentRange = fmt.Sprintf("bytes */%d", total)
		} else {
			n := chunkSize
			if total-offset < n {
				n = total - offset
			}
			if _, err := src.reader.Seek(offset, io.SeekStart); err != nil {
				return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取上传文件失败", true)
			}
			data = make([]byte, n)
			if _, err := io.ReadFull(src.reader, data); err != nil {
				return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取上传分片失败", true)
			}
			contentRange = fmt.Sprintf("bytes %d-%d/%d", offset, offset+n-1, total)
		}

		resp, apiErr := s.putUploadOnce(ctx, conn.ID, sessionURI, contentRange, data)
		if apiErr != nil {
			if apiErr.Retryable && attempt < maxRetries {
				if sleepCtx(ctx, s.backoffDelay(attempt, "")) != nil {
					return nil, apiErr
				}
				attempt++
				continue
			}
			return nil, apiErr
		}
		if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
			f, apiErr := parseUploadedFile(resp)
			_ = resp.Body.Close()
			return f, apiErr
		}
		if resp.StatusCode == statusResumeIncomplete {
			next := parse308NextOffset(resp)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			if next == offset && next == 0 && total > 0 && parse308NextOffset(resp) == 0 {
				// No Range header: per protocol restart from 0.
				offset = 0
				attempt++
				if attempt > maxRetries+5 {
					return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "上传未取得进展", true)
				}
				continue
			}
			offset = next
			attempt = 0
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized {
			apiErr := mapDriveResponse(resp)
			_ = resp.Body.Close()
			return nil, apiErr
		}
		if isRetryableUploadStatus(resp) {
			if attempt < maxRetries {
				retryAfter := resp.Header.Get("Retry-After")
				_ = resp.Body.Close()
				if sleepCtx(ctx, s.backoffDelay(attempt, retryAfter)) != nil {
					return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "上传已取消", true)
				}
				attempt++
				// Query upload status to learn server offset after the failure.
				probeRange := fmt.Sprintf("bytes */%d", total)
				probeResp, probeErr := s.putUploadOnce(ctx, conn.ID, sessionURI, probeRange, nil)
				if probeErr != nil {
					if probeErr.Retryable {
						continue
					}
					return nil, probeErr
				}
				file, apiErr, retryableProbe := finalize(probeResp)
				if file != nil {
					return file, apiErr
				}
				if apiErr != nil {
					if retryableProbe && attempt < maxRetries {
						continue
					}
					return nil, apiErr
				}
				continue
			}
			apiErr := mapDriveResponse(resp)
			_ = resp.Body.Close()
			return nil, apiErr
		}
		apiErr = mapDriveResponse(resp)
		_ = resp.Body.Close()
		return nil, apiErr
	}
}

func isRetryableUploadStatus(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return true
	}
	if resp.StatusCode == http.StatusForbidden {
		return true
	}
	return false
}

func (s *Service) handleDownload(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.ensureConnected(conn); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	fileID := r.PathValue("file_id")
	if fileID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少文件 ID", false))
		return
	}
	if conn.ProviderKey != providerGoogleDrive {
		s.handleProviderDownload(w, r, conn, fileID)
		return
	}
	meta, apiErr := s.getFileMeta(r.Context(), conn, fileID, "")
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if meta.MimeType == googleFolderMIME {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "文件夹不支持直接下载", false))
		return
	}
	if !meta.Capabilities["canDownload"] {
		apiErr := domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "该文件禁止下载，请在 Google Drive 中打开", false)
		if meta.WebViewLink != "" {
			apiErr.Params = map[string]any{"web_view_link": meta.WebViewLink}
		}
		httpwrap.WriteError(w, r, apiErr)
		return
	}

	if strings.HasPrefix(meta.MimeType, "application/vnd.google-apps.") {
		s.downloadExport(w, r, conn, meta)
		return
	}
	s.downloadBinary(w, r, conn, meta)
}

func exportTooLargeError(meta *driveFile) *domain.APIError {
	apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "导出内容超过 10 MB 上限，请在 Google Drive 中打开原文档", false)
	params := map[string]any{
		"reason":      "export_too_large",
		"limit_bytes": domain.FormatBytesString(maxExportBytes),
	}
	if meta.WebViewLink != "" {
		params["web_view_link"] = meta.WebViewLink
	}
	apiErr.Params = params
	return apiErr
}

func (s *Service) downloadExport(w http.ResponseWriter, r *http.Request, conn *connection, meta *driveFile) {
	q := url.Values{}
	q.Set("mimeType", "application/pdf")
	exportURL := s.driveBaseURL() + "/files/" + url.PathEscape(meta.ID) + "/export?" + q.Encode()
	resp, _, apiErr := s.doAuthed(r.Context(), conn.ID, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, exportURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/pdf")
		req.Header.Set("User-Agent", "MeowPan")
		return req, nil
	})
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		httpwrap.WriteError(w, r, mapDriveResponse(resp))
		return
	}
	if resp.ContentLength > maxExportBytes {
		httpwrap.WriteError(w, r, exportTooLargeError(meta))
		return
	}
	// Buffer up to limit+1 so the size violation returns a clean JSON error.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxExportBytes+1))
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "读取导出内容失败", true))
		return
	}
	if len(raw) > maxExportBytes {
		httpwrap.WriteError(w, r, exportTooLargeError(meta))
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Service) downloadBinary(w http.ResponseWriter, r *http.Request, conn *connection, meta *driveFile) {
	q := url.Values{}
	q.Set("alt", "media")
	q.Set("supportsAllDrives", "true")
	downloadURL := s.driveBaseURL() + "/files/" + url.PathEscape(meta.ID) + "?" + q.Encode()
	reqRange := strings.TrimSpace(r.Header.Get("Range"))
	resp, _, apiErr := s.doAuthed(r.Context(), conn.ID, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, downloadURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("User-Agent", "MeowPan")
		if reqRange != "" {
			req.Header.Set("Range", reqRange)
		}
		return req, nil
	})
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求的 Range 无效", false))
		return
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		httpwrap.WriteError(w, r, mapDriveResponse(resp))
		return
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = meta.MimeType
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	if resp.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	for _, h := range []string{"Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
