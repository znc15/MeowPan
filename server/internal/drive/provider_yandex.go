package drive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/domain"
)

type yandexResource struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Type     string `json:"type"`
	Size     *int64 `json:"size"`
	Modified string `json:"modified"`
	MimeType string `json:"mime_type"`
}

type yandexAdapter struct {
	s *Service
}

func (s *Service) yandexBaseURL() string {
	if s.cfg != nil {
		if base := strings.TrimRight(strings.TrimSpace(s.cfg.YandexDrive.DriveAPIBaseURL), "/"); base != "" {
			return base
		}
	}
	return "https://cloud-api.yandex.net/v1/disk"
}

func normalizeYandexPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 5 && strings.EqualFold(raw[:5], "disk:") {
		raw = raw[5:]
	}
	if raw == "" {
		return "/"
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	return path.Clean(raw)
}

func yandexAPIPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 5 && strings.EqualFold(raw[:5], "disk:") {
		return "disk:" + normalizeYandexPath(raw)
	}
	norm := normalizeYandexPath(raw)
	if norm == "/" {
		return "disk:/"
	}
	return "disk:" + norm
}

func yandexJoinPath(parent, name string) string {
	parent = normalizeYandexPath(parent)
	name = strings.Trim(strings.TrimSpace(name), "/")
	if parent == "/" {
		return "/" + name
	}
	return strings.TrimRight(parent, "/") + "/" + name
}

func (s *Service) mapYandexResource(r yandexResource, parentID string) driveItem {
	id := normalizeYandexPath(r.Path)
	if strings.TrimSpace(r.Path) == "" && r.Name != "" {
		id = yandexJoinPath(parentID, r.Name)
	}
	kind := "file"
	if r.Type == "dir" || r.Type == "directory" {
		kind = "folder"
	}
	mimeType := r.MimeType
	if kind == "folder" {
		mimeType = providerFolderMIME
	} else if mimeType == "" {
		mimeType = mimeTypeByPath(r.Name)
	}
	size := "0"
	if kind != "folder" && r.Size != nil {
		size = strconv.FormatInt(*r.Size, 10)
	}
	parents := make([]string, 0, 1)
	if parentID != "" {
		parents = append(parents, normalizeYandexPath(parentID))
	} else if id != "/" {
		parents = append(parents, path.Dir(id))
	}
	return newProviderItem(id, r.Name, mimeType, kind, size, r.Modified, parents, false, "")
}

func (a *yandexAdapter) ListFiles(ctx context.Context, conn *connection, opts listFilesOptions) (listFilesResult, *domain.APIError) {
	base := a.s.yandexBaseURL()
	parent := opts.parentID
	if strings.TrimSpace(parent) == "" {
		parent = "/"
	}
	offset := 0
	if strings.TrimSpace(opts.pageToken) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(opts.pageToken)); err == nil && n >= 0 {
			offset = n
		}
	}
	q := url.Values{}
	q.Set("path", yandexAPIPath(parent))
	q.Set("limit", strconv.Itoa(opts.limit))
	q.Set("offset", strconv.Itoa(offset))
	res, apiErr := a.s.providerDo(ctx, conn, "Yandex Disk", base, http.MethodGet, "/resources", q, nil, nil)
	if apiErr != nil {
		return listFilesResult{}, apiErr
	}
	var payload struct {
		Embedded struct {
			Items []yandexResource `json:"items"`
		} `json:"_embedded"`
		Offset int `json:"offset"`
		Limit  int `json:"limit"`
		Total  int `json:"total"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Yandex Disk"); apiErr != nil {
		return listFilesResult{}, apiErr
	}
	normParent := normalizeYandexPath(parent)
	items := make([]driveItem, 0, len(payload.Embedded.Items))
	for _, r := range payload.Embedded.Items {
		items = append(items, a.s.mapYandexResource(r, normParent))
	}
	next := ""
	nextOffset := offset + len(payload.Embedded.Items)
	if payload.Total > nextOffset {
		next = strconv.Itoa(nextOffset)
	}
	return listFilesResult{
		items:            items,
		nextPageToken:    next,
		incompleteSearch: false,
		scopeLabel:       providerScopeLabel(providerYandexDisk),
	}, nil
}

func (a *yandexAdapter) CreateFolder(ctx context.Context, conn *connection, name, parentID string) (*driveItem, *domain.APIError) {
	dest := yandexJoinPath(parentID, name)
	q := url.Values{}
	q.Set("path", yandexAPIPath(dest))
	res, apiErr := a.s.providerDo(ctx, conn, "Yandex Disk", a.s.yandexBaseURL(), http.MethodPut, "/resources", q, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var created yandexResource
	if len(res.body) > 0 {
		_ = json.Unmarshal(res.body, &created)
	}
	if strings.TrimSpace(created.Path) == "" {
		created = yandexResource{Name: name, Path: dest, Type: "dir"}
	}
	if created.Type == "" {
		created.Type = "dir"
	}
	item := a.s.mapYandexResource(created, normalizeYandexPath(parentID))
	item.Kind = "folder"
	item.MimeType = providerFolderMIME
	item.SizeBytes = "0"
	return &item, nil
}

func (a *yandexAdapter) UploadFile(ctx context.Context, conn *connection, src *uploadSource) (*driveItem, *domain.APIError) {
	dest := yandexJoinPath(src.parentID, src.name)
	q := url.Values{}
	q.Set("path", yandexAPIPath(dest))
	q.Set("overwrite", "true")
	res, apiErr := a.s.providerDo(ctx, conn, "Yandex Disk", a.s.yandexBaseURL(), http.MethodGet, "/resources/upload", q, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var link struct {
		Href   string `json:"href"`
		Method string `json:"method"`
	}
	if apiErr := decodeProviderJSON(res.body, &link, "Yandex Disk"); apiErr != nil {
		return nil, apiErr
	}
	if strings.TrimSpace(link.Href) == "" {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Yandex Disk 未返回上传地址", true)
	}
	method := strings.ToUpper(strings.TrimSpace(link.Method))
	if method == "" {
		method = http.MethodPut
	}
	rawBody, apiErr := a.putToHref(ctx, conn.ID, "Yandex Disk", method, link.Href, src)
	if apiErr != nil {
		return nil, apiErr
	}
	var uploaded yandexResource
	if len(rawBody) > 0 {
		_ = json.Unmarshal(rawBody, &uploaded)
	}
	if strings.TrimSpace(uploaded.Path) == "" {
		uploaded = yandexResource{
			Name: src.name, Path: dest, Type: "file", Size: &src.size,
			Modified: domain.NowUTC(), MimeType: src.mimeType,
		}
	}
	item := a.s.mapYandexResource(uploaded, normalizeYandexPath(src.parentID))
	item.Kind = "file"
	if item.SizeBytes == "0" && src.size > 0 {
		item.SizeBytes = strconv.FormatInt(src.size, 10)
	}
	if item.MimeType == "" || item.MimeType == "application/octet-stream" {
		item.MimeType = src.mimeType
	}
	return &item, nil
}

func (a *yandexAdapter) putToHref(ctx context.Context, connID, label, method, href string, src *uploadSource) ([]byte, *domain.APIError) {
	resp, apiErr := a.s.doRawHTTPWithRetry(ctx, connID, label, func() (*http.Request, error) {
		if src != nil {
			if _, err := src.reader.Seek(0, io.SeekStart); err != nil {
				return nil, err
			}
		}
		var body io.Reader
		if src != nil {
			body = src.reader
		}
		req, err := http.NewRequestWithContext(ctx, method, href, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "MeowPan")
		if src != nil {
			req.Header.Set("Content-Type", src.mimeType)
			req.ContentLength = src.size
		}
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
		return nil, mapProviderHTTPError(label, status, raw, hdr)
	}
	return raw, nil
}

func (a *yandexAdapter) DownloadFile(ctx context.Context, conn *connection, fileID, rangeHeader string) (*providerDownload, *domain.APIError) {
	q := url.Values{}
	q.Set("path", yandexAPIPath(fileID))
	res, apiErr := a.s.providerDo(ctx, conn, "Yandex Disk", a.s.yandexBaseURL(), http.MethodGet, "/resources/download", q, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var link struct {
		Href   string `json:"href"`
		Method string `json:"method"`
	}
	if apiErr := decodeProviderJSON(res.body, &link, "Yandex Disk"); apiErr != nil {
		return nil, apiErr
	}
	if strings.TrimSpace(link.Href) == "" {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Yandex Disk 未返回下载地址", true)
	}
	method := strings.ToUpper(strings.TrimSpace(link.Method))
	if method == "" {
		method = http.MethodGet
	}
	resp, apiErr := a.s.doRawHTTPWithRetry(ctx, conn.ID, "Yandex Disk", func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, method, link.Href, nil)
		if err != nil {
			return nil, err
		}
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
		apiErr := providerResponseError("Yandex Disk", resp)
		_ = resp.Body.Close()
		return nil, apiErr
	}
	return &providerDownload{status: resp.StatusCode, header: resp.Header.Clone(), body: resp.Body}, nil
}

func (a *yandexAdapter) moveOrCopy(ctx context.Context, conn *connection, endpointPath string, source, dest string, overwrite bool) (*driveItem, *domain.APIError) {
	q := url.Values{}
	q.Set("from", yandexAPIPath(source))
	q.Set("path", yandexAPIPath(dest))
	q.Set("overwrite", strconv.FormatBool(overwrite))
	res, apiErr := a.s.providerDo(ctx, conn, "Yandex Disk", a.s.yandexBaseURL(), http.MethodPost, endpointPath, q, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var resource yandexResource
	if len(res.body) > 0 {
		_ = json.Unmarshal(res.body, &resource)
	}
	destName := path.Base(dest)
	if strings.TrimSpace(resource.Path) == "" {
		resource = yandexResource{Name: destName, Path: dest, Type: "file"}
	}
	if resource.Name == "" {
		resource.Name = destName
	}
	item := a.s.mapYandexResource(resource, path.Dir(dest))
	if item.ID == "" {
		item.ID = dest
		item.RemoteFileID = dest
	}
	if item.Name == "" {
		item.Name = destName
	}
	return &item, nil
}

func (a *yandexAdapter) UpdateFile(ctx context.Context, conn *connection, fileID, name, addParentID, removeParentID string) (*driveItem, *domain.APIError) {
	source := normalizeYandexPath(fileID)
	destName := strings.TrimSpace(name)
	if destName == "" {
		destName = path.Base(source)
	}
	destParent := path.Dir(source)
	if strings.TrimSpace(addParentID) != "" {
		destParent = normalizeYandexPath(addParentID)
	}
	dest := yandexJoinPath(destParent, destName)
	item, apiErr := a.moveOrCopy(ctx, conn, "/resources/move", source, dest, true)
	if apiErr != nil {
		return nil, apiErr
	}
	item.Name = destName
	return item, nil
}

func (a *yandexAdapter) CopyFile(ctx context.Context, conn *connection, fileID, name, parentID string) (*driveItem, *domain.APIError) {
	source := normalizeYandexPath(fileID)
	destName := strings.TrimSpace(name)
	if destName == "" {
		destName = "Copy of " + path.Base(source)
	}
	destParent := path.Dir(source)
	if strings.TrimSpace(parentID) != "" {
		destParent = normalizeYandexPath(parentID)
	}
	dest := yandexJoinPath(destParent, destName)
	item, apiErr := a.moveOrCopy(ctx, conn, "/resources/copy", source, dest, false)
	if apiErr != nil {
		return nil, apiErr
	}
	item.Name = destName
	return item, nil
}

func (a *yandexAdapter) DeleteFile(ctx context.Context, conn *connection, fileID string, restore bool) (*driveItem, *domain.APIError) {
	if restore {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该云盘不支持从回收站恢复", false)
	}
	source := normalizeYandexPath(fileID)
	q := url.Values{}
	q.Set("path", yandexAPIPath(source))
	q.Set("permanently", "false")
	if _, apiErr := a.s.providerDo(ctx, conn, "Yandex Disk", a.s.yandexBaseURL(), http.MethodDelete, "/resources", q, nil, nil); apiErr != nil {
		return nil, apiErr
	}
	item := newProviderItem(source, path.Base(source), "application/octet-stream", "file", "0", "", []string{path.Dir(source)}, true, "")
	return &item, nil
}

func (a *yandexAdapter) Quota(ctx context.Context, conn *connection) (*driveQuotaResult, *domain.APIError) {
	res, apiErr := a.s.providerDo(ctx, conn, "Yandex Disk", a.s.yandexBaseURL(), http.MethodGet, "/", nil, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var payload struct {
		UsedSpace  *int64 `json:"used_space"`
		TotalSpace *int64 `json:"total_space"`
		TrashSize  *int64 `json:"trash_size"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "Yandex Disk"); apiErr != nil {
		return nil, apiErr
	}
	used := formatInt64Ptr(payload.UsedSpace)
	trash := formatInt64Ptr(payload.TrashSize)
	return &driveQuotaResult{
		usageBytes:             used,
		usageInDriveBytes:      used,
		usageInDriveTrashBytes: trash,
		limit:                  quotaLimitFromTotal(payload.TotalSpace),
		remoteEmail:            conn.RemoteEmail,
	}, nil
}
