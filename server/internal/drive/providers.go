package drive

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/meowpan/server/internal/db"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	providerGoogleDrive = "google_drive"
	providerOneDrive    = "onedrive"
	providerDropbox     = "dropbox"
	providerBox         = "box"
	providerYandexDisk  = "yandex_disk"
	providerWebDAV      = "webdav_drive"

	providerFolderMIME = "inode/directory"
)

type listFilesOptions struct {
	parentID  string
	search    string
	pageToken string
	limit     int
}

type listFilesResult struct {
	items            []driveItem
	nextPageToken    string
	incompleteSearch bool
	scopeLabel       string
}

type providerDownload struct {
	status int
	header http.Header
	body   io.ReadCloser
}

type driveQuotaResult struct {
	usageBytes             *string
	usageInDriveBytes      *string
	usageInDriveTrashBytes *string
	limit                  domain.NullableMetric
	remoteEmail            string
}

type cloudDriveAdapter interface {
	ListFiles(ctx context.Context, conn *connection, opts listFilesOptions) (listFilesResult, *domain.APIError)
	CreateFolder(ctx context.Context, conn *connection, name, parentID string) (*driveItem, *domain.APIError)
	UploadFile(ctx context.Context, conn *connection, src *uploadSource) (*driveItem, *domain.APIError)
	DownloadFile(ctx context.Context, conn *connection, fileID, rangeHeader string) (*providerDownload, *domain.APIError)
	UpdateFile(ctx context.Context, conn *connection, fileID, name, addParentID, removeParentID string) (*driveItem, *domain.APIError)
	CopyFile(ctx context.Context, conn *connection, fileID, name, parentID string) (*driveItem, *domain.APIError)
	DeleteFile(ctx context.Context, conn *connection, fileID string, restore bool) (*driveItem, *domain.APIError)
	Quota(ctx context.Context, conn *connection) (*driveQuotaResult, *domain.APIError)
}

func (s *Service) providerAdapter(conn *connection) cloudDriveAdapter {
	switch conn.ProviderKey {
	case providerOneDrive:
		return &oneDriveAdapter{s: s}
	case providerDropbox:
		return &dropboxAdapter{s: s}
	case providerBox:
		return &boxAdapter{s: s}
	case providerYandexDisk:
		return &yandexAdapter{s: s}
	case providerWebDAV:
		return &webdavAdapter{s: s}
	default:
		return nil
	}
}

func (s *Service) adapterFor(conn *connection) (cloudDriveAdapter, *domain.APIError) {
	adapter := s.providerAdapter(conn)
	if adapter == nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "不支持的云盘提供商", false)
	}
	return adapter, nil
}

func providerDisplayName(key string) string {
	switch key {
	case providerGoogleDrive:
		return "Google Drive"
	case providerOneDrive:
		return "OneDrive"
	case providerDropbox:
		return "Dropbox"
	case providerBox:
		return "Box"
	case providerYandexDisk:
		return "Yandex Disk"
	case providerWebDAV:
		return "WebDAV"
	default:
		return "云盘"
	}
}

func providerManageURL(key string) string {
	switch key {
	case providerGoogleDrive:
		return driveManagePermissionsURL
	case providerOneDrive:
		return "https://account.microsoft.com/services"
	case providerDropbox:
		return "https://www.dropbox.com/account/connected_apps"
	case providerBox:
		return "https://app.box.com/settings/security"
	case providerYandexDisk:
		return "https://id.yandex.ru/security/apps"
	case providerWebDAV:
		return ""
	default:
		return ""
	}
}

func providerScopeLabel(key string) string {
	switch key {
	case providerGoogleDrive:
		return "已授权文件"
	case providerOneDrive:
		return "OneDrive 文件"
	case providerDropbox:
		return "Dropbox 文件"
	case providerBox:
		return "Box 文件"
	case providerYandexDisk:
		return "Yandex Disk 文件"
	case providerWebDAV:
		return "个人网盘"
	default:
		return "云盘文件"
	}
}

type driveProviderCatalogEntry struct {
	ProviderKey string `json:"provider_key"`
	DisplayName string `json:"display_name"`
	AuthType    string `json:"auth_type"`
	Enabled     bool   `json:"enabled"`
	ScopeLabel  string `json:"scope_label"`
	Description string `json:"description"`
}

func providerCatalog() []driveProviderCatalogEntry {
	return []driveProviderCatalogEntry{
		{
			ProviderKey: providerGoogleDrive, DisplayName: "Google Drive", AuthType: "oauth2",
			ScopeLabel:  providerScopeLabel(providerGoogleDrive),
			Description: "通过 Google Picker 仅访问你明确授权的文件（drive.file）",
		},
		{
			ProviderKey: providerOneDrive, DisplayName: "Microsoft OneDrive", AuthType: "oauth2",
			ScopeLabel:  providerScopeLabel(providerOneDrive),
			Description: "连接 Microsoft OneDrive 云端文件与目录",
		},
		{
			ProviderKey: providerDropbox, DisplayName: "Dropbox", AuthType: "oauth2",
			ScopeLabel:  providerScopeLabel(providerDropbox),
			Description: "连接 Dropbox 账户并管理文件",
		},
		{
			ProviderKey: providerBox, DisplayName: "Box", AuthType: "oauth2",
			ScopeLabel:  providerScopeLabel(providerBox),
			Description: "连接 Box 企业网盘并管理文件",
		},
		{
			ProviderKey: providerYandexDisk, DisplayName: "Yandex Disk", AuthType: "oauth2",
			ScopeLabel:  providerScopeLabel(providerYandexDisk),
			Description: "连接 Yandex Disk 网盘并管理文件",
		},
		{
			ProviderKey: providerWebDAV, DisplayName: "WebDAV 个人网盘", AuthType: "webdav",
			ScopeLabel:  providerScopeLabel(providerWebDAV),
			Description: "连接坚果云、Nextcloud、Alist 或自建 NAS 等 WebDAV 服务",
		},
	}
}

func (s *Service) handleListProviders(w http.ResponseWriter, r *http.Request) {
	user := domain.PrincipalFromContext(r.Context())
	if user == nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(401, domain.CodeSessionExpired, "请先登录", false))
		return
	}
	providers, err := db.Providers(r.Context(), s.db, s.cfg, false, user.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	entries := providerCatalog()
	for i, entry := range entries {
		for _, p := range providers {
			if entry.ProviderKey == p.ProviderKey {
				entries[i].Enabled = p.Available
				entries[i].DisplayName = p.DisplayName
				if p.Description != "" {
					entries[i].Description = p.Description
				}
			}
		}
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, entries)
}

type createWebDAVRequest struct {
	DisplayName string `json:"display_name"`
	EndpointURL string `json:"endpoint_url"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	RootPath    string `json:"root_path"`
}

func webdavFieldError(field, msg string) *domain.APIError {
	apiErr := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, msg, false)
	apiErr.FieldErrors = map[string]string{field: msg}
	return apiErr
}

func isBlockedSSRFIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		// 169.254.0.0/16 (AWS/GCP/Azure metadata) and 100.100.100.200 (Alibaba).
		if v4[0] == 169 && v4[1] == 254 {
			return true
		}
		if v4[0] == 100 && v4[1] == 100 && v4[2] == 100 && v4[3] == 200 {
			return true
		}
	}
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

func validateWebDAVEndpointURL(raw string) (string, *domain.APIError) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", webdavFieldError("endpoint_url", "WebDAV 端点地址不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", webdavFieldError("endpoint_url", "WebDAV 端点地址格式无效")
	}
	if u.User != nil {
		return "", webdavFieldError("endpoint_url", "端点地址中不能包含账号密码")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", webdavFieldError("endpoint_url", "WebDAV 端点地址不能包含查询参数或片段")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", webdavFieldError("endpoint_url", "WebDAV 端点地址缺少主机名")
	}
	isLocal := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme == "http" && !isLocal {
		return "", webdavFieldError("endpoint_url", "WebDAV 端点必须使用 HTTPS（本地测试仅允许 localhost/127.0.0.1）")
	}
	if host == "metadata.google.internal" || host == "metadata" || host == "instance-data" {
		return "", webdavFieldError("endpoint_url", "WebDAV 端点地址不允许访问云元数据服务")
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedSSRFIP(ip) {
		return "", webdavFieldError("endpoint_url", "WebDAV 端点地址不允许访问该 IP")
	}
	normalized := strings.TrimRight(u.String(), "/")
	if normalized == "" {
		return "", webdavFieldError("endpoint_url", "WebDAV 端点地址格式无效")
	}
	return normalized, nil
}

func normalizeWebDAVRootPath(raw string) string {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" {
		return "/"
	}
	return path.Clean("/" + raw)
}

func (s *Service) handleCreateWebDAVConnection(w http.ResponseWriter, r *http.Request) {
	principal := domain.PrincipalFromContext(r.Context())
	if principal == nil || principal.UserID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "请先登录", false))
		return
	}
	available, err := db.ProviderAvailable(r.Context(), s.db, s.cfg, providerWebDAV, principal.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	if !available {
		httpwrap.WriteError(w, r, domain.NewAPIError(403, domain.CodePermissionDenied, "WebDAV 连接已停用", false))
		return
	}
	var req createWebDAVRequest
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	req.EndpointURL = strings.TrimSpace(req.EndpointURL)
	req.Username = strings.TrimSpace(req.Username)
	req.RootPath = normalizeWebDAVRootPath(req.RootPath)
	if req.DisplayName == "" {
		httpwrap.WriteError(w, r, webdavFieldError("display_name", "连接名称不能为空"))
		return
	}
	endpointURL, apiErr := validateWebDAVEndpointURL(req.EndpointURL)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if req.Username == "" {
		httpwrap.WriteError(w, r, webdavFieldError("username", "用户名不能为空"))
		return
	}
	if req.Password == "" {
		httpwrap.WriteError(w, r, webdavFieldError("password", "密码不能为空"))
		return
	}
	if s.vault == nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "凭据保险库未配置", true))
		return
	}

	status, probeErr := s.probeWebDAVEndpoint(r.Context(), endpointURL, req.Username, req.Password)
	if probeErr != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "无法连接 WebDAV 服务，请检查端点地址", true))
		return
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		httpwrap.WriteError(w, r, webdavFieldError("password", "WebDAV 认证失败，请检查用户名和密码"))
		return
	}
	if status < 200 || status >= 300 {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "WebDAV 端点探测失败", true))
		return
	}

	creds := tokenPayload{
		EndpointURL: endpointURL,
		Username:    req.Username,
		Password:    req.Password,
		RootPath:    req.RootPath,
	}
	remoteSubject := endpointURL + "|" + req.RootPath

	var existingID string
	var oldVersion int
	err = s.db.QueryRow(r.Context(), `
		SELECT id, record_version FROM cloud_connections
		WHERE user_id = ? AND provider_key = ? AND remote_subject = ?
	`, principal.UserID, providerWebDAV, remoteSubject).Scan(&existingID, &oldVersion)
	connID := "conn-" + uuid.NewString()
	version := 1
	existing := false
	switch {
	case err == nil:
		connID = existingID
		version = oldVersion + 1
		existing = true
	case err == sql.ErrNoRows:
	default:
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "查询云盘连接失败", true))
		return
	}

	tmpConn := &connection{ID: connID, UserID: principal.UserID, ProviderKey: providerWebDAV}
	ct, nonce, wrapped, kv, encErr := s.encryptConnToken(tmpConn, version, &creds)
	if encErr != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "加密 WebDAV 凭据失败", true))
		return
	}
	now := domain.NowUTC()
	scopesJSON := `["webdav"]`
	if existing {
		_, err = s.db.Exec(r.Context(), `
			UPDATE cloud_connections SET
				remote_email = ?, remote_name = ?, scopes_json = ?, status = 'connected',
				token_ciphertext = ?, token_nonce = ?, wrapped_dek = ?, key_version = ?, record_version = ?,
				access_expires_at = NULL, refresh_lease_until = NULL, revoke_attempts = 0, last_error_code = '',
				updated_at = ?
			WHERE id = ? AND user_id = ?
		`, req.Username, req.DisplayName, scopesJSON, ct, nonce, wrapped, kv, version, now, connID, principal.UserID)
	} else {
		_, err = s.db.Exec(r.Context(), `
			INSERT INTO cloud_connections (id, user_id, provider_key, remote_subject, remote_email, remote_name, scopes_json, status,
				token_ciphertext, token_nonce, wrapped_dek, key_version, record_version, access_expires_at,
				refresh_lease_until, revoke_attempts, last_error_code, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'connected', ?, ?, ?, ?, ?, NULL, NULL, 0, '', ?, ?)
		`, connID, principal.UserID, providerWebDAV, remoteSubject, req.Username, req.DisplayName, scopesJSON, ct, nonce, wrapped, kv, version, now, now)
	}
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "保存 WebDAV 连接失败", true))
		return
	}
	conn := &connection{
		ID:              connID,
		UserID:          principal.UserID,
		ProviderKey:     providerWebDAV,
		RemoteSubject:   remoteSubject,
		RemoteEmail:     req.Username,
		RemoteName:      req.DisplayName,
		ScopesJSON:      scopesJSON,
		Status:          domain.ConnConnected,
		TokenCiphertext: ct,
		TokenNonce:      nonce,
		WrappedDEK:      wrapped,
		KeyVersion:      kv,
		RecordVersion:   version,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	s.audit(r.Context(), "drive.webdav_connect", principal.UserID, principal.Role, "cloud_connection", connID, "", map[string]any{
		"provider_key": providerWebDAV,
		"endpoint_url": endpointURL,
		"root_path":    req.RootPath,
	})
	httpwrap.WriteJSON(w, r, http.StatusCreated, conn.toDTO())
}

func parseProviderListOptions(r *http.Request) (listFilesOptions, *domain.APIError) {
	qp := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(qp.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return listFilesOptions{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "limit 参数无效", false)
		}
		limit = n
	}
	if limit > 100 {
		limit = 100
	}
	return listFilesOptions{
		parentID:  strings.TrimSpace(qp.Get("parent_id")),
		search:    qp.Get("q"),
		pageToken: qp.Get("page_token"),
		limit:     limit,
	}, nil
}

func (s *Service) handleProviderListFiles(w http.ResponseWriter, r *http.Request, conn *connection) {
	adapter, apiErr := s.adapterFor(conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	opts, apiErr := parseProviderListOptions(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	res, apiErr := adapter.ListFiles(r.Context(), conn, opts)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if res.items == nil {
		res.items = []driveItem{}
	}
	if res.scopeLabel == "" {
		res.scopeLabel = providerScopeLabel(conn.ProviderKey)
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		Items            []driveItem `json:"items"`
		NextPageToken    string      `json:"next_page_token"`
		IncompleteSearch bool        `json:"incomplete_search"`
		ScopeLabel       string      `json:"scope_label"`
	}{
		Items:            res.items,
		NextPageToken:    res.nextPageToken,
		IncompleteSearch: res.incompleteSearch,
		ScopeLabel:       res.scopeLabel,
	})
}

func (s *Service) handleProviderCreateFolder(w http.ResponseWriter, r *http.Request, conn *connection, name, parentID string) {
	adapter, apiErr := s.adapterFor(conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	item, apiErr := adapter.CreateFolder(r.Context(), conn, name, parentID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusCreated, item)
}

func (s *Service) handleProviderUpdateFile(w http.ResponseWriter, r *http.Request, conn *connection, fileID string, req updateFileRequest) {
	adapter, apiErr := s.adapterFor(conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	item, apiErr := adapter.UpdateFile(r.Context(), conn, fileID, req.Name, req.AddParentID, req.RemoveParentID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, item)
}

func (s *Service) handleProviderCopyFile(w http.ResponseWriter, r *http.Request, conn *connection, fileID, name, parentID string) {
	adapter, apiErr := s.adapterFor(conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	item, apiErr := adapter.CopyFile(r.Context(), conn, fileID, name, parentID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusCreated, item)
}

func (s *Service) handleProviderDeleteFile(w http.ResponseWriter, r *http.Request, conn *connection, fileID string, restore bool) {
	adapter, apiErr := s.adapterFor(conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	item, apiErr := adapter.DeleteFile(r.Context(), conn, fileID, restore)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, item)
}

func (s *Service) handleProviderQuota(w http.ResponseWriter, r *http.Request, conn *connection) {
	adapter, apiErr := s.adapterFor(conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	quota, apiErr := adapter.Quota(r.Context(), conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	limit := quota.limit
	if limit.Value == nil && limit.Reason == "" {
		limit.Reason = "unknown"
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		UsageBytes             *string               `json:"usage_bytes"`
		UsageInDriveBytes      *string               `json:"usage_in_drive_bytes"`
		UsageInDriveTrashBytes *string               `json:"usage_in_drive_trash_bytes"`
		Limit                  domain.NullableMetric `json:"limit"`
		RemoteEmail            string                `json:"remote_email"`
	}{
		UsageBytes:             quota.usageBytes,
		UsageInDriveBytes:      quota.usageInDriveBytes,
		UsageInDriveTrashBytes: quota.usageInDriveTrashBytes,
		Limit:                  limit,
		RemoteEmail:            quota.remoteEmail,
	})
}

func (s *Service) handleProviderUpload(w http.ResponseWriter, r *http.Request, conn *connection) {
	adapter, apiErr := s.adapterFor(conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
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
	item, apiErr := adapter.UploadFile(r.Context(), conn, src)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	fresh, ferr := s.loadConnectionByID(r.Context(), conn.ID)
	if ferr != nil || fresh.Status != domain.ConnConnected {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "连接已断开，上传结果已丢弃", false))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusCreated, item)
}

func (s *Service) handleProviderDownload(w http.ResponseWriter, r *http.Request, conn *connection, fileID string) {
	adapter, apiErr := s.adapterFor(conn)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	dl, apiErr := adapter.DownloadFile(r.Context(), conn, fileID, strings.TrimSpace(r.Header.Get("Range")))
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	defer dl.body.Close()
	ct := dl.header.Get("Content-Type")
	if ct == "" {
		ct = mimeTypeByPath(fileID)
	}
	w.Header().Set("Content-Type", ct)
	if cl := dl.header.Get("Content-Length"); cl != "" {
		w.Header().Set("Content-Length", cl)
	}
	for _, h := range []string{"Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := dl.header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	status := dl.status
	if status != http.StatusOK && status != http.StatusPartialContent {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = io.Copy(w, dl.body)
}

func providerCapabilities(kind string) map[string]bool {
	if kind == "folder" {
		return map[string]bool{
			"canRename": true, "canMoveItemWithinDrive": true, "canCopy": true,
			"canTrash": true, "canUntrash": true, "canAddChildren": true, "canDownload": false,
		}
	}
	return map[string]bool{
		"canRename": true, "canMoveItemWithinDrive": true, "canCopy": true,
		"canTrash": true, "canUntrash": true, "canDownload": true,
	}
}

func newProviderItem(id, name, mimeType, kind, sizeBytes, modified string, parents []string, trashed bool, webViewLink string) driveItem {
	if kind == "" {
		kind = "file"
	}
	if kind == "folder" {
		if mimeType == "" || mimeType == "application/octet-stream" {
			mimeType = providerFolderMIME
		}
	} else if mimeType == "" {
		mimeType = mimeTypeByPath(name)
	}
	if sizeBytes == "" {
		sizeBytes = "0"
	}
	if parents == nil {
		parents = []string{}
	}
	return driveItem{
		ID:           id,
		RemoteFileID: id,
		Name:         name,
		MimeType:     mimeType,
		Kind:         kind,
		SizeBytes:    sizeBytes,
		ModifiedTime: modified,
		Parents:      parents,
		Capabilities: providerCapabilities(kind),
		Trashed:      trashed,
		WebViewLink:  webViewLink,
	}
}

func mimeTypeByPath(name string) string {
	ext := path.Ext(name)
	if ext == "" {
		return "application/octet-stream"
	}
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	return "application/octet-stream"
}

func stringPtrValue(v string) *string {
	out := v
	return &out
}

func formatInt64Ptr(v *int64) *string {
	if v == nil {
		return nil
	}
	return stringPtrValue(strconv.FormatInt(*v, 10))
}

func quotaLimitFromTotal(total *int64) domain.NullableMetric {
	if total == nil {
		return domain.NullableMetric{Value: nil, Reason: "unknown"}
	}
	return domain.NullableMetric{Value: stringPtrValue(strconv.FormatInt(*total, 10))}
}

type providerHTTPResult struct {
	status int
	header http.Header
	body   []byte
}

func (s *Service) providerDo(ctx context.Context, conn *connection, label, baseURL, method, endpointPath string, query url.Values, body any, headers map[string]string) (*providerHTTPResult, *domain.APIError) {
	urlStr := strings.TrimRight(baseURL, "/") + endpointPath
	if len(query) > 0 {
		if strings.Contains(urlStr, "?") {
			urlStr += "&" + query.Encode()
		} else {
			urlStr += "?" + query.Encode()
		}
	}
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "序列化请求失败", false)
		}
	}
	resp, _, apiErr := s.doAuthed(ctx, conn.ID, func(token string) (*http.Request, error) {
		var rdr io.Reader
		if bodyBytes != nil {
			rdr = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, urlStr, rdr)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "MeowPan")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if bodyBytes != nil && req.Header.Get("Content-Type") == "" {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, nil
	})
	if apiErr != nil {
		return nil, apiErr
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "读取 "+label+" 响应失败", true)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, mapProviderHTTPError(label, resp.StatusCode, raw, resp.Header)
	}
	return &providerHTTPResult{status: resp.StatusCode, header: resp.Header.Clone(), body: raw}, nil
}

func decodeProviderJSON(raw []byte, out any, label string) *domain.APIError {
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), out); err != nil {
		return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "解析 "+label+" 响应失败", true)
	}
	return nil
}

func providerResponseError(label string, resp *http.Response) *domain.APIError {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	return mapProviderHTTPError(label, resp.StatusCode, body, resp.Header)
}

func mapProviderHTTPError(label string, status int, body []byte, header http.Header) *domain.APIError {
	lower := strings.ToLower(string(body))
	retryAfter := ""
	if header != nil {
		retryAfter = header.Get("Retry-After")
	}
	switch status {
	case http.StatusUnauthorized:
		return domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, label+" 授权已失效，请重新连接", false)
	case http.StatusForbidden:
		if strings.Contains(lower, "quota") || strings.Contains(lower, "insufficient") ||
			strings.Contains(lower, "storage") || strings.Contains(lower, "space") {
			return domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, label+" 空间不足或已达配额上限", false)
		}
		return domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权执行该 "+label+" 操作", false)
	case http.StatusNotFound:
		return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, label+" 文件不存在或无权访问", false)
	case http.StatusConflict:
		if strings.Contains(lower, "not_found") || strings.Contains(lower, "path/not_found") ||
			strings.Contains(lower, "item_not_found") || strings.Contains(lower, "not found") {
			return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, label+" 文件不存在或无权访问", false)
		}
		if strings.Contains(lower, "insufficient_space") || strings.Contains(lower, "no_space") ||
			strings.Contains(lower, "quota") || strings.Contains(lower, "storage") {
			return domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, label+" 空间不足或已达配额上限", false)
		}
		return domain.NewAPIError(http.StatusConflict, domain.CodeNameConflict, "名称冲突，请重命名后重试", false)
	case http.StatusRequestedRangeNotSatisfiable:
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求的 Range 无效", false)
	case http.StatusTooManyRequests:
		apiErr := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, label+" 请求过于频繁，请稍后重试", true)
		apiErr.RetryAfterSeconds = retryAfterSecondsPtr(retryAfter)
		return apiErr
	case http.StatusInsufficientStorage:
		return domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, label+" 空间不足或已达配额上限", false)
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, label+" 请求参数无效", false)
	default:
		if status >= 500 {
			return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, label+" 服务暂时不可用", true)
		}
		return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, label+" 请求失败", true)
	}
}

// doRawHTTPWithRetry executes a non-OAuth provider request (WebDAV Basic
// auth or pre-signed href) with rate limiting, concurrency slots, and 429/5xx retries.
func (s *Service) doRawHTTPWithRetry(ctx context.Context, connID, label string, build func() (*http.Request, error)) (*http.Response, *domain.APIError) {
	maxRetries := s.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	var netErr *domain.APIError
	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, err := build()
		if err != nil {
			return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "构造 "+label+" 请求失败", false)
		}
		s.bucket.syncRate(s.RateLimitPerSec, s.RateBurst)
		if werr := s.bucket.wait(ctx); werr != nil {
			return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "请求已取消或超时", true)
		}
		release, apiErr := s.acquireConnSlot(ctx, connID)
		if apiErr != nil {
			return nil, apiErr
		}
		resp, doErr := s.httpClient.Do(req)
		if doErr != nil {
			release()
			netErr = domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, label+" 网络请求失败", true)
			if attempt < maxRetries && ctx.Err() == nil {
				if sleepCtx(ctx, s.backoffDelay(attempt, "")) != nil {
					return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "请求已取消或超时", true)
				}
				continue
			}
			return nil, netErr
		}
		resp.Body = &releaseCloser{ReadCloser: resp.Body, release: release}
		status := resp.StatusCode
		retryable := status == http.StatusTooManyRequests || status >= 500
		if retryable && attempt < maxRetries {
			ra := resp.Header.Get("Retry-After")
			_ = resp.Body.Close()
			if sleepCtx(ctx, s.backoffDelay(attempt, ra)) != nil {
				return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "请求已取消或超时", true)
			}
			continue
		}
		return resp, nil
	}
	if netErr != nil {
		return nil, netErr
	}
	return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, label+" 请求失败", true)
}
