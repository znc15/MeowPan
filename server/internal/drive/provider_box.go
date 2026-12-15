package drive

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/domain"
)

type boxItem struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	Size       *int64 `json:"size"`
	ModifiedAt string `json:"modified_at"`
	CreatedAt  string `json:"created_at"`
	Parent     *struct {
		ID string `json:"id"`
	} `json:"parent"`
}

type boxAdapter struct {
	s *Service
}

func (s *Service) boxAPIBaseURL() string {
	if s.cfg != nil {
		if base := strings.TrimRight(strings.TrimSpace(s.cfg.BoxDrive.DriveAPIBaseURL), "/"); base != "" {
			return base
		}
	}
	return "https://api.box.com/2.0"
}

func (s *Service) boxUploadBaseURL() string {
	if s.cfg != nil {
		if base := strings.TrimRight(strings.TrimSpace(s.cfg.BoxDrive.DriveUploadBaseURL), "/"); base != "" {
			return base
		}
	}
	return "https://upload.box.com/api/2.0"
}

func (s *Service) mapBoxItem(it boxItem, parentID string) driveItem {
	kind := "file"
	if it.Type == "folder" {
		kind = "folder"
	}
	mimeType := ""
	if kind == "folder" {
		mimeType = providerFolderMIME
	} else {
		mimeType = mimeTypeByPath(it.Name)
	}
	size := "0"
	if kind != "folder" && it.Size != nil {
		size = strconv.FormatInt(*it.Size, 10)
	}
	modified := it.ModifiedAt
	if modified == "" {
		modified = it.CreatedAt
	}
	parents := make([]string, 0, 1)
	if it.Parent != nil && it.Parent.ID != "" {
		parents = append(parents, it.Parent.ID)
	} else if parentID != "" {
		parents = append(parents, parentID)
	}
	webView := ""
	if kind == "file" && it.ID != "" {
		webView = "https://app.box.com/file/" + it.ID
	}
	return newProviderItem(it.ID, it.Name, mimeType, kind, size, modified, parents, false, webView)
}

func boxFolderID(parentID string) string {
	p := strings.TrimSpace(parentID)
	if p == "" || p == "root" {
		return "0"
	}
	return p
}

func (a *boxAdapter) ListFiles(ctx context.Context, conn *connection, opts listFilesOptions) (listFilesResult, *domain.APIError) {
	base := a.s.boxAPIBaseURL()
	offset := 0
	if strings.TrimSpace(opts.pageToken) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(opts.pageToken)); err == nil && n >= 0 {
			offset = n
		}
	}
	if strings.TrimSpace(opts.search) != "" {
		q := url.Values{}
		q.Set("query", strings.TrimSpace(opts.search))
		q.Set("type", "file,folder")
		q.Set("limit", strconv.Itoa(opts.limit))
		if offset > 0 {
			q.Set("offset", strconv.Itoa(offset))
		}
		res, apiErr := a.s.providerDo(ctx, conn, "Box", base, http.MethodGet, "/search", q, nil, nil)
		if apiErr != nil {
			return listFilesResult{}, apiErr
		}
		var payload struct {
			Entries    []boxItem `json:"entries"`
			TotalCount int       `json:"total_count"`
		}
		if apiErr := decodeProviderJSON(res.body, &payload, "Box"); apiErr != nil {
			return listFilesResult{}, apiErr
		}
		items := make([]driveItem, 0, len(payload.Entries))
		for _, it := range payload.Entries {
			items = append(items, a.s.mapBoxItem(it, ""))
		}
		next := ""
		nextOffset := offset + len(payload.Entries)
		if payload.TotalCount > nextOffset || (payload.TotalCount == 0 && len(payload.Entries) == opts.limit) {
			next = strconv.Itoa(nextOffset)
		}
		return listFilesResult{
			items:            items,
			nextPageToken:    next,
			incompleteSearch: false,
			scopeLabel:       providerScopeLabel(providerBox),
		}, nil
	}

	folderID := boxFolderID(opts.parentID)
	q := url.Values{}
	q.Set("limit", strconv.Itoa(opts.limit))
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	res, apiErr := a.s.providerDo(ctx, conn, "Box", base, http.MethodGet, "/folders/"+url.PathEscape(folderID)+"/items", q, nil, nil)
	if apiErr != nil {
		return listFilesResult{}, apiErr
	}
	var payload struct {
		Entries    []boxItem `json:"entries"`
		TotalCount int       `json:"total_count"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Box"); apiErr != nil {
		return listFilesResult{}, apiErr
	}
	parentContext := opts.parentID
	if parentContext == "" || parentContext == "root" {
		parentContext = "0"
	}
	items := make([]driveItem, 0, len(payload.Entries))
	for _, it := range payload.Entries {
		items = append(items, a.s.mapBoxItem(it, parentContext))
	}
	next := ""
	nextOffset := offset + len(payload.Entries)
	if payload.TotalCount > nextOffset || (payload.TotalCount == 0 && len(payload.Entries) == opts.limit) {
		next = strconv.Itoa(nextOffset)
	}
	return listFilesResult{
		items:            items,
		nextPageToken:    next,
		incompleteSearch: false,
		scopeLabel:       providerScopeLabel(providerBox),
	}, nil
}

func (a *boxAdapter) CreateFolder(ctx context.Context, conn *connection, name, parentID string) (*driveItem, *domain.APIError) {
	parent := boxFolderID(parentID)
	body := map[string]any{
		"name":   name,
		"parent": map[string]any{"id": parent},
	}
	res, apiErr := a.s.providerDo(ctx, conn, "Box", a.s.boxAPIBaseURL(), http.MethodPost, "/folders", nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var created boxItem
	if apiErr := decodeProviderJSON(res.body, &created, "Box"); apiErr != nil {
		return nil, apiErr
	}
	if created.ID == "" {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Box 创建目录响应无效", true)
	}
	created.Type = "folder"
	item := a.s.mapBoxItem(created, parent)
	item.Kind = "folder"
	item.MimeType = providerFolderMIME
	if parent != "" && len(item.Parents) == 0 {
		item.Parents = []string{parent}
	}
	return &item, nil
}

func (a *boxAdapter) UploadFile(ctx context.Context, conn *connection, src *uploadSource) (*driveItem, *domain.APIError) {
	parent := boxFolderID(src.parentID)
	attributes, _ := json.Marshal(map[string]any{
		"name":   src.name,
		"parent": map[string]any{"id": parent},
	})
	boundary := "meowpan-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	contentDisposition := mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": src.name})
	if contentDisposition == "" {
		contentDisposition = `form-data; name="file"; filename="upload.bin"`
	}
	mimeType := src.mimeType
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	part1 := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"attributes\"\r\n\r\n" + string(attributes) + "\r\n"
	part2Header := "--" + boundary + "\r\nContent-Disposition: " + contentDisposition + "\r\nContent-Type: " + mimeType + "\r\n\r\n"
	tail := "\r\n--" + boundary + "--\r\n"
	contentLength := int64(len(part1)+len(part2Header)) + src.size + int64(len(tail))
	urlStr := a.s.boxUploadBaseURL() + "/files/content"
	resp, _, apiErr := a.s.doAuthed(ctx, conn.ID, func(token string) (*http.Request, error) {
		if _, err := src.reader.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		body := io.MultiReader(strings.NewReader(part1), strings.NewReader(part2Header), src.reader, strings.NewReader(tail))
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		req.ContentLength = contentLength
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
		return nil, mapProviderHTTPError("Box", status, raw, hdr)
	}
	var uploaded boxItem
	var wrapper struct {
		Entries []boxItem `json:"entries"`
	}
	if apiErr := decodeProviderJSON(raw, &wrapper, "Box"); apiErr != nil {
		return nil, apiErr
	}
	if len(wrapper.Entries) > 0 {
		uploaded = wrapper.Entries[0]
	} else if err := json.Unmarshal(raw, &uploaded); err != nil || uploaded.ID == "" {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Box 上传响应无效", true)
	}
	item := a.s.mapBoxItem(uploaded, parent)
	if item.SizeBytes == "0" && src.size > 0 {
		item.SizeBytes = strconv.FormatInt(src.size, 10)
	}
	return &item, nil
}

func (a *boxAdapter) DownloadFile(ctx context.Context, conn *connection, fileID, rangeHeader string) (*providerDownload, *domain.APIError) {
	urlStr := a.s.boxAPIBaseURL() + "/files/" + url.PathEscape(fileID) + "/content"
	resp, _, apiErr := a.s.doAuthed(ctx, conn.ID, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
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
		apiErr := providerResponseError("Box", resp)
		_ = resp.Body.Close()
		return nil, apiErr
	}
	return &providerDownload{status: resp.StatusCode, header: resp.Header.Clone(), body: resp.Body}, nil
}

func (a *boxAdapter) UpdateFile(ctx context.Context, conn *connection, fileID, name, addParentID, removeParentID string) (*driveItem, *domain.APIError) {
	body := map[string]any{}
	if name != "" {
		body["name"] = name
	}
	if addParentID != "" {
		body["parent"] = map[string]any{"id": boxFolderID(addParentID)}
	}
	if len(body) == 0 {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "未提供可更新字段", false)
	}
	base := a.s.boxAPIBaseURL()
	res, apiErr := a.s.providerDo(ctx, conn, "Box", base, http.MethodPut, "/files/"+url.PathEscape(fileID), nil, body, nil)
	if apiErr != nil {
		if apiErr.HTTPStatus == http.StatusNotFound || apiErr.HTTPStatus == http.StatusMethodNotAllowed {
			res, apiErr = a.s.providerDo(ctx, conn, "Box", base, http.MethodPut, "/folders/"+url.PathEscape(fileID), nil, body, nil)
		}
		if apiErr != nil {
			return nil, apiErr
		}
	}
	var updated boxItem
	if apiErr := decodeProviderJSON(res.body, &updated, "Box"); apiErr != nil {
		return nil, apiErr
	}
	if updated.ID == "" {
		updated.ID = fileID
	}

	item := a.s.mapBoxItem(updated, "")
	if name != "" && item.Name == "" {
		item.Name = name
	}
	if addParentID != "" {
		item.Parents = []string{boxFolderID(addParentID)}
	}
	return &item, nil
}

func (a *boxAdapter) CopyFile(ctx context.Context, conn *connection, fileID, name, parentID string) (*driveItem, *domain.APIError) {
	base := a.s.boxAPIBaseURL()
	if name == "" || parentID == "" {
		res, apiErr := a.s.providerDo(ctx, conn, "Box", base, http.MethodGet, "/files/"+url.PathEscape(fileID), nil, nil, nil)
		if apiErr != nil {
			return nil, apiErr
		}
		var meta boxItem
		if apiErr := decodeProviderJSON(res.body, &meta, "Box"); apiErr != nil {
			return nil, apiErr
		}
		if name == "" {
			if meta.Name == "" {
				name = "Copy of " + fileID
			} else {
				name = "Copy of " + meta.Name
			}
		}
		if parentID == "" {
			if meta.Parent != nil && meta.Parent.ID != "" {
				parentID = meta.Parent.ID
			} else {
				parentID = "0"
			}
		}
	}
	body := map[string]any{
		"name":   name,
		"parent": map[string]any{"id": boxFolderID(parentID)},
	}
	res, apiErr := a.s.providerDo(ctx, conn, "Box", base, http.MethodPost, "/files/"+url.PathEscape(fileID)+"/copy", nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var copied boxItem
	if apiErr := decodeProviderJSON(res.body, &copied, "Box"); apiErr != nil {
		return nil, apiErr
	}
	if copied.ID == "" {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Box 复制响应无效", true)
	}
	item := a.s.mapBoxItem(copied, boxFolderID(parentID))
	if item.Name == "" {
		item.Name = name
	}
	return &item, nil
}

func (a *boxAdapter) DeleteFile(ctx context.Context, conn *connection, fileID string, restore bool) (*driveItem, *domain.APIError) {
	base := a.s.boxAPIBaseURL()
	if restore {
		res, apiErr := a.s.providerDo(ctx, conn, "Box", base, http.MethodPost, "/files/"+url.PathEscape(fileID), nil, nil, nil)
		if apiErr != nil && apiErr.HTTPStatus == http.StatusNotFound {
			res, apiErr = a.s.providerDo(ctx, conn, "Box", base, http.MethodPost, "/folders/"+url.PathEscape(fileID), nil, nil, nil)
		}
		if apiErr != nil {
			return nil, apiErr
		}
		var restored boxItem
		if len(res.body) > 0 {
			_ = json.Unmarshal(res.body, &restored)
		}
		if restored.ID == "" {
			restored.ID = fileID
		}
		item := a.s.mapBoxItem(restored, "")
		item.Trashed = false
		return &item, nil
	}
	res, apiErr := a.s.providerDo(ctx, conn, "Box", base, http.MethodDelete, "/files/"+url.PathEscape(fileID), nil, nil, nil)
	if apiErr != nil && (apiErr.HTTPStatus == http.StatusNotFound || apiErr.HTTPStatus == http.StatusMethodNotAllowed) {
		res, apiErr = a.s.providerDo(ctx, conn, "Box", base, http.MethodDelete, "/folders/"+url.PathEscape(fileID), nil, nil, nil)
	}
	if apiErr != nil {
		return nil, apiErr
	}
	var deleted boxItem
	if len(res.body) > 0 {
		_ = json.Unmarshal(res.body, &deleted)
	}
	if deleted.ID != "" {
		item := a.s.mapBoxItem(deleted, "")
		item.Trashed = true
		return &item, nil
	}
	item := newProviderItem(fileID, "", "application/octet-stream", "file", "0", "", nil, true, "")
	return &item, nil
}

func (a *boxAdapter) Quota(ctx context.Context, conn *connection) (*driveQuotaResult, *domain.APIError) {
	res, apiErr := a.s.providerDo(ctx, conn, "Box", a.s.boxAPIBaseURL(), http.MethodGet, "/users/me", nil, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var payload struct {
		SpaceUsed   *int64 `json:"space_used"`
		SpaceAmount *int64 `json:"space_amount"`
		Login       string `json:"login"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Box"); apiErr != nil {
		return nil, apiErr
	}
	used := formatInt64Ptr(payload.SpaceUsed)
	email := conn.RemoteEmail
	if strings.TrimSpace(payload.Login) != "" {
		email = payload.Login
	}
	return &driveQuotaResult{
		usageBytes:        used,
		usageInDriveBytes: used,
		limit:             quotaLimitFromTotal(payload.SpaceAmount),
		remoteEmail:       email,
	}, nil
}
