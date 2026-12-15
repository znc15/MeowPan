package drive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/domain"
)

type dropboxMetadata struct {
	Tag            string `json:".tag"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	PathLower      string `json:"path_lower"`
	PathDisplay    string `json:"path_display"`
	Size           *int64 `json:"size"`
	ServerModified string `json:"server_modified"`
	ClientModified string `json:"client_modified"`
}

type dropboxAdapter struct {
	s *Service
}

func (s *Service) dropboxAPIBaseURL() string {
	if s.cfg != nil {
		if base := strings.TrimRight(strings.TrimSpace(s.cfg.DropboxDrive.DriveAPIBaseURL), "/"); base != "" {
			return base
		}
	}
	return "https://api.dropboxapi.com/2"
}

func (s *Service) dropboxContentBaseURL() string {
	if s.cfg != nil {
		if base := strings.TrimRight(strings.TrimSpace(s.cfg.DropboxDrive.DriveUploadBaseURL), "/"); base != "" {
			return base
		}
	}
	return "https://content.dropboxapi.com/2"
}

func dropboxJoinPath(parent, name string) string {
	name = strings.Trim(strings.TrimSpace(name), "/")
	if parent == "" || parent == "/" {
		return "/" + name
	}
	if !strings.HasPrefix(parent, "/") {
		parent = "/" + parent
	}
	return strings.TrimRight(parent, "/") + "/" + name
}

func dropboxDirname(p string) string {
	p = strings.TrimRight(strings.TrimSpace(p), "/")
	if p == "" || p == "/" {
		return "/"
	}
	idx := strings.LastIndex(p, "/")
	if idx <= 0 {
		return "/"
	}
	return p[:idx]
}

func dropboxBaseName(p string) string {
	p = strings.TrimRight(strings.TrimSpace(p), "/")
	if p == "" || p == "/" {
		return ""
	}
	idx := strings.LastIndex(p, "/")
	if idx < 0 {
		return p
	}
	return p[idx+1:]
}

func (s *Service) mapDropboxMetadata(m dropboxMetadata, parentID string) driveItem {
	id := strings.TrimSpace(m.PathLower)
	if id == "" {
		id = strings.TrimSpace(m.PathDisplay)
	}
	if id == "" {
		id = strings.TrimSpace(m.ID)
	}
	kind := "file"
	if m.Tag == "folder" {
		kind = "folder"
	}
	mimeType := ""
	if kind == "folder" {
		mimeType = providerFolderMIME
	} else {
		mimeType = mimeTypeByPath(m.Name)
	}
	size := "0"
	if kind != "folder" && m.Size != nil {
		size = strconv.FormatInt(*m.Size, 10)
	}
	modified := m.ServerModified
	if modified == "" {
		modified = m.ClientModified
	}
	parents := make([]string, 0, 1)
	if parentID != "" {
		parents = append(parents, parentID)
	} else if strings.HasPrefix(id, "/") && id != "/" {
		parents = append(parents, dropboxDirname(id))
	}
	return newProviderItem(id, m.Name, mimeType, kind, size, modified, parents, false, "")
}

func (a *dropboxAdapter) resolveDirPath(ctx context.Context, conn *connection, idOrPath string) (string, *domain.APIError) {
	idOrPath = strings.TrimSpace(idOrPath)
	if idOrPath == "" || idOrPath == "/" {
		return "", nil
	}
	if strings.HasPrefix(idOrPath, "/") {
		return strings.TrimRight(idOrPath, "/"), nil
	}
	meta, apiErr := a.getMetadata(ctx, conn, idOrPath)
	if apiErr != nil {
		return "", apiErr
	}
	p := strings.TrimSpace(meta.PathLower)
	if p == "" {
		p = strings.TrimSpace(meta.PathDisplay)
	}
	if p == "" {
		return "", domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Dropbox 未返回目录路径", true)
	}
	return strings.TrimRight(p, "/"), nil
}

func (a *dropboxAdapter) resolveFilePath(ctx context.Context, conn *connection, idOrPath string) (string, *domain.APIError) {
	idOrPath = strings.TrimSpace(idOrPath)
	if strings.HasPrefix(idOrPath, "/") {
		return idOrPath, nil
	}
	meta, apiErr := a.getMetadata(ctx, conn, idOrPath)
	if apiErr != nil {
		return "", apiErr
	}
	p := strings.TrimSpace(meta.PathLower)
	if p == "" {
		p = strings.TrimSpace(meta.PathDisplay)
	}
	if p == "" {
		return "", domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Dropbox 未返回文件路径", true)
	}
	return p, nil
}

func (a *dropboxAdapter) getMetadata(ctx context.Context, conn *connection, idOrPath string) (*dropboxMetadata, *domain.APIError) {
	body := map[string]any{"path": idOrPath}
	res, apiErr := a.s.providerDo(ctx, conn, "Dropbox", a.s.dropboxAPIBaseURL(), http.MethodPost, "/files/get_metadata", nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var meta dropboxMetadata
	if apiErr := decodeProviderJSON(res.body, &meta, "Dropbox"); apiErr != nil {
		return nil, apiErr
	}
	return &meta, nil
}

func (a *dropboxAdapter) ListFiles(ctx context.Context, conn *connection, opts listFilesOptions) (listFilesResult, *domain.APIError) {
	base := a.s.dropboxAPIBaseURL()
	if strings.TrimSpace(opts.search) != "" {
		body := map[string]any{
			"query": strings.TrimSpace(opts.search),
			"options": map[string]any{
				"max_results": opts.limit,
				"file_status": "active",
			},
		}
		res, apiErr := a.s.providerDo(ctx, conn, "Dropbox", base, http.MethodPost, "/files/search_v2", nil, body, nil)
		if apiErr != nil {
			return listFilesResult{}, apiErr
		}
		var payload struct {
			Matches []struct {
				Metadata dropboxMetadata `json:"metadata"`
			} `json:"matches"`
		}
		if apiErr := decodeProviderJSON(res.body, &payload, "Dropbox"); apiErr != nil {
			return listFilesResult{}, apiErr
		}
		items := make([]driveItem, 0, len(payload.Matches))
		for _, match := range payload.Matches {
			items = append(items, a.s.mapDropboxMetadata(match.Metadata, ""))
		}
		return listFilesResult{
			items:            items,
			incompleteSearch: false,
			scopeLabel:       providerScopeLabel(providerDropbox),
		}, nil
	}

	parent := strings.TrimSpace(opts.parentID)
	if parent == "/" {
		parent = ""
	}
	var res *providerHTTPResult
	var apiErr *domain.APIError
	if opts.pageToken != "" {
		body := map[string]any{"cursor": opts.pageToken}
		res, apiErr = a.s.providerDo(ctx, conn, "Dropbox", base, http.MethodPost, "/files/list_folder/continue", nil, body, nil)
	} else {
		body := map[string]any{
			"path":      parent,
			"limit":     opts.limit,
			"recursive": false,
		}
		res, apiErr = a.s.providerDo(ctx, conn, "Dropbox", base, http.MethodPost, "/files/list_folder", nil, body, nil)
	}
	if apiErr != nil {
		return listFilesResult{}, apiErr
	}
	var payload struct {
		Entries []dropboxMetadata `json:"entries"`
		Cursor  string            `json:"cursor"`
		HasMore bool              `json:"has_more"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Dropbox"); apiErr != nil {
		return listFilesResult{}, apiErr
	}
	items := make([]driveItem, 0, len(payload.Entries))
	for _, entry := range payload.Entries {
		items = append(items, a.s.mapDropboxMetadata(entry, parent))
	}
	next := ""
	if payload.HasMore {
		next = payload.Cursor
	}
	return listFilesResult{
		items:            items,
		nextPageToken:    next,
		incompleteSearch: false,
		scopeLabel:       providerScopeLabel(providerDropbox),
	}, nil
}

func (a *dropboxAdapter) CreateFolder(ctx context.Context, conn *connection, name, parentID string) (*driveItem, *domain.APIError) {
	parent, apiErr := a.resolveDirPath(ctx, conn, parentID)
	if apiErr != nil {
		return nil, apiErr
	}
	folderPath := dropboxJoinPath(parent, name)
	body := map[string]any{"path": folderPath, "autorename": false}
	res, apiErr := a.s.providerDo(ctx, conn, "Dropbox", a.s.dropboxAPIBaseURL(), http.MethodPost, "/files/create_folder_v2", nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var payload struct {
		Metadata dropboxMetadata `json:"metadata"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Dropbox"); apiErr != nil {
		return nil, apiErr
	}
	meta := payload.Metadata
	if meta.PathLower == "" && meta.PathDisplay == "" && meta.ID == "" {
		meta = dropboxMetadata{Tag: "folder", Name: name, PathLower: folderPath, PathDisplay: folderPath}
	}
	if meta.Tag == "" {
		meta.Tag = "folder"
	}
	item := a.s.mapDropboxMetadata(meta, parent)
	item.Kind = "folder"
	item.MimeType = providerFolderMIME
	return &item, nil
}

func (a *dropboxAdapter) UploadFile(ctx context.Context, conn *connection, src *uploadSource) (*driveItem, *domain.APIError) {
	parent, apiErr := a.resolveDirPath(ctx, conn, src.parentID)
	if apiErr != nil {
		return nil, apiErr
	}
	fullPath := dropboxJoinPath(parent, src.name)
	arg := map[string]any{
		"path":            fullPath,
		"mode":            "add",
		"autorename":      true,
		"mute":            false,
		"strict_conflict": false,
	}
	argJSON, _ := json.Marshal(arg)
	urlStr := a.s.dropboxContentBaseURL() + "/files/upload"
	resp, _, apiErr := a.s.doAuthed(ctx, conn.ID, func(token string) (*http.Request, error) {
		if _, err := src.reader.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, src.reader)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Dropbox-API-Arg", string(argJSON))
		req.Header.Set("Content-Type", "application/octet-stream")
		req.ContentLength = src.size
		req.Header.Set("User-Agent", "MeowPan")
		return req, nil
	})
	if apiErr != nil {
		return nil, apiErr
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	status := resp.StatusCode
	hdr := resp.Header
	_ = resp.Body.Close()
	if status < 200 || status >= 300 {
		return nil, mapProviderHTTPError("Dropbox", status, raw, hdr)
	}
	var meta dropboxMetadata
	if apiErr := decodeProviderJSON(raw, &meta, "Dropbox"); apiErr != nil {
		return nil, apiErr
	}
	if meta.PathLower == "" && meta.PathDisplay == "" && meta.ID == "" {
		meta = dropboxMetadata{
			Tag: "file", Name: src.name, PathLower: fullPath, PathDisplay: fullPath,
			Size: &src.size, ServerModified: domain.NowUTC(),
		}
	}
	item := a.s.mapDropboxMetadata(meta, parent)
	if item.SizeBytes == "0" && src.size > 0 {
		item.SizeBytes = strconv.FormatInt(src.size, 10)
	}
	if item.MimeType == "" || item.MimeType == "application/octet-stream" {
		item.MimeType = src.mimeType
	}
	return &item, nil
}

func (a *dropboxAdapter) DownloadFile(ctx context.Context, conn *connection, fileID, rangeHeader string) (*providerDownload, *domain.APIError) {
	argJSON, _ := json.Marshal(map[string]any{"path": fileID})
	urlStr := a.s.dropboxContentBaseURL() + "/files/download"
	resp, _, apiErr := a.s.doAuthed(ctx, conn.ID, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Dropbox-API-Arg", string(argJSON))
		req.Header.Set("User-Agent", "MeowPan")
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		return req, nil
	})
	if apiErr != nil {
		return nil, apiErr
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		apiErr := providerResponseError("Dropbox", resp)
		_ = resp.Body.Close()
		return nil, apiErr
	}
	return &providerDownload{status: resp.StatusCode, header: resp.Header.Clone(), body: resp.Body}, nil
}

func (a *dropboxAdapter) UpdateFile(ctx context.Context, conn *connection, fileID, name, addParentID, removeParentID string) (*driveItem, *domain.APIError) {
	sourcePath, apiErr := a.resolveFilePath(ctx, conn, fileID)
	if apiErr != nil {
		return nil, apiErr
	}
	destName := name
	if destName == "" {
		destName = dropboxBaseName(sourcePath)
	}
	var destParent string
	if addParentID != "" {
		destParent, apiErr = a.resolveDirPath(ctx, conn, addParentID)
		if apiErr != nil {
			return nil, apiErr
		}
	} else {
		destParent = dropboxDirname(sourcePath)
	}
	destPath := dropboxJoinPath(destParent, destName)
	body := map[string]any{
		"from_path":  sourcePath,
		"to_path":    destPath,
		"autorename": false,
	}
	res, apiErr := a.s.providerDo(ctx, conn, "Dropbox", a.s.dropboxAPIBaseURL(), http.MethodPost, "/files/move_v2", nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var payload struct {
		Metadata dropboxMetadata `json:"metadata"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Dropbox"); apiErr != nil {
		return nil, apiErr
	}
	meta := payload.Metadata
	if meta.PathLower == "" && meta.PathDisplay == "" && meta.ID == "" {
		meta = dropboxMetadata{Name: destName, PathLower: destPath, PathDisplay: destPath}
		if strings.HasPrefix(destPath, "/") {
			if p := dropboxDirname(destPath); p != "/" {
				meta.Tag = ""
			}
		}
	}
	item := a.s.mapDropboxMetadata(meta, "")
	if item.ID == "" {
		item.ID = destPath
		item.RemoteFileID = destPath
	}
	if item.Name == "" {
		item.Name = destName
	}
	if parent := dropboxDirname(destPath); parent != "/" {
		item.Parents = []string{parent}
	} else {
		item.Parents = []string{"/"}
	}
	return &item, nil
}

func (a *dropboxAdapter) CopyFile(ctx context.Context, conn *connection, fileID, name, parentID string) (*driveItem, *domain.APIError) {
	sourcePath, apiErr := a.resolveFilePath(ctx, conn, fileID)
	if apiErr != nil {
		return nil, apiErr
	}
	destName := name
	if destName == "" {
		destName = "Copy of " + dropboxBaseName(sourcePath)
	}
	var destParent string
	if parentID != "" {
		destParent, apiErr = a.resolveDirPath(ctx, conn, parentID)
		if apiErr != nil {
			return nil, apiErr
		}
	} else {
		destParent = dropboxDirname(sourcePath)
	}
	destPath := dropboxJoinPath(destParent, destName)
	body := map[string]any{
		"from_path":  sourcePath,
		"to_path":    destPath,
		"autorename": false,
	}
	res, apiErr := a.s.providerDo(ctx, conn, "Dropbox", a.s.dropboxAPIBaseURL(), http.MethodPost, "/files/copy_v2", nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var payload struct {
		Metadata dropboxMetadata `json:"metadata"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Dropbox"); apiErr != nil {
		return nil, apiErr
	}
	meta := payload.Metadata
	if meta.PathLower == "" && meta.PathDisplay == "" && meta.ID == "" {
		meta = dropboxMetadata{Name: destName, PathLower: destPath, PathDisplay: destPath}
	}
	item := a.s.mapDropboxMetadata(meta, "")
	if item.ID == "" {
		item.ID = destPath
		item.RemoteFileID = destPath
	}
	if item.Name == "" {
		item.Name = destName
	}
	parent := dropboxDirname(destPath)
	if parent == "" {
		parent = "/"
	}
	item.Parents = []string{parent}
	return &item, nil
}

func (a *dropboxAdapter) DeleteFile(ctx context.Context, conn *connection, fileID string, restore bool) (*driveItem, *domain.APIError) {
	if restore {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该云盘不支持从回收站恢复", false)
	}
	body := map[string]any{"path": fileID}
	res, apiErr := a.s.providerDo(ctx, conn, "Dropbox", a.s.dropboxAPIBaseURL(), http.MethodPost, "/files/delete_v2", nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var payload struct {
		Metadata dropboxMetadata `json:"metadata"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Dropbox"); apiErr != nil {
		return nil, apiErr
	}
	meta := payload.Metadata
	if meta.PathLower != "" || meta.PathDisplay != "" || meta.ID != "" {
		item := a.s.mapDropboxMetadata(meta, "")
		item.Trashed = true
		return &item, nil
	}
	item := newProviderItem(fileID, dropboxBaseName(fileID), "application/octet-stream", "file", "0", "", nil, true, "")
	return &item, nil
}

func (a *dropboxAdapter) Quota(ctx context.Context, conn *connection) (*driveQuotaResult, *domain.APIError) {
	res, apiErr := a.s.providerDo(ctx, conn, "Dropbox", a.s.dropboxAPIBaseURL(), http.MethodPost, "/users/get_space_usage", nil, json.RawMessage("null"), nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var payload struct {
		Used       *int64 `json:"used"`
		Allocation *struct {
			Tag       string `json:".tag"`
			Allocated *int64 `json:"allocated"`
		} `json:"allocation"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Dropbox"); apiErr != nil {
		return nil, apiErr
	}
	used := formatInt64Ptr(payload.Used)
	var allocated *int64
	if payload.Allocation != nil {
		allocated = payload.Allocation.Allocated
	}
	return &driveQuotaResult{
		usageBytes:        used,
		usageInDriveBytes: used,
		limit:             quotaLimitFromTotal(allocated),
		remoteEmail:       conn.RemoteEmail,
	}, nil
}
