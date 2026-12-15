package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/domain"
)

const oneDriveChunkUnit = 320 * 1024

type oneDriveFileFacet struct {
	MimeType string `json:"mimeType"`
}

type oneDriveParentRef struct {
	ID    string `json:"id"`
	Path  string `json:"path,omitempty"`
	Drive string `json:"driveId,omitempty"`
}

type oneDriveDriveItem struct {
	ID                   string             `json:"id"`
	Name                 string             `json:"name"`
	Size                 *int64             `json:"size"`
	LastModifiedDateTime string             `json:"lastModifiedDateTime"`
	WebURL               string             `json:"webUrl"`
	File                 *oneDriveFileFacet `json:"file"`
	Folder               map[string]any     `json:"folder"`
	ParentReference      *oneDriveParentRef `json:"parentReference"`
}

type oneDriveAdapter struct {
	s *Service
}

func (s *Service) oneDriveBaseURL() string {
	if s.cfg != nil {
		if base := strings.TrimRight(strings.TrimSpace(s.cfg.OneDriveDrive.DriveAPIBaseURL), "/"); base != "" {
			return base
		}
	}
	return "https://graph.microsoft.com/v1.0"
}

func escapeOneDriveSearch(v string) string {
	return strings.ReplaceAll(v, "'", "''")
}

func (s *Service) mapOneDriveItem(d oneDriveDriveItem, parentID string) driveItem {
	kind := "file"
	mimeType := ""
	if d.File != nil {
		mimeType = d.File.MimeType
	}
	if d.Folder != nil {
		kind = "folder"
		mimeType = providerFolderMIME
	}
	size := "0"
	if kind != "folder" && d.Size != nil {
		size = strconv.FormatInt(*d.Size, 10)
	}
	parents := make([]string, 0, 1)
	if d.ParentReference != nil && d.ParentReference.ID != "" {
		parents = append(parents, d.ParentReference.ID)
	} else if parentID != "" {
		parents = append(parents, parentID)
	}
	return newProviderItem(d.ID, d.Name, mimeType, kind, size, d.LastModifiedDateTime, parents, false, d.WebURL)
}

func (a *oneDriveAdapter) ListFiles(ctx context.Context, conn *connection, opts listFilesOptions) (listFilesResult, *domain.APIError) {
	base := a.s.oneDriveBaseURL()
	q := url.Values{}
	q.Set("$top", strconv.Itoa(opts.limit))
	if opts.pageToken != "" && !strings.HasPrefix(opts.pageToken, "http") {
		q.Set("$skiptoken", opts.pageToken)
	}
	var endpointPath string
	switch {
	case strings.TrimSpace(opts.search) != "":
		escaped := escapeOneDriveSearch(strings.TrimSpace(opts.search))
		endpointPath = "/me/drive/root/search(q='" + url.PathEscape(escaped) + "')"
	case opts.parentID == "" || opts.parentID == "root":
		endpointPath = "/me/drive/root/children"
	default:
		endpointPath = "/me/drive/items/" + url.PathEscape(opts.parentID) + "/children"
	}
	var res *providerHTTPResult
	var apiErr *domain.APIError
	if strings.HasPrefix(opts.pageToken, "http") {
		// Next link from Graph is a full URL; strip base prefix for reuse.
		link := opts.pageToken
		if strings.HasPrefix(link, strings.TrimRight(base, "/")) {
			link = strings.TrimPrefix(link, strings.TrimRight(base, "/"))
		}
		if strings.HasPrefix(link, "/me/") {
			if idx := strings.Index(link, "?"); idx >= 0 {
				parsed, _ := url.ParseQuery(link[idx+1:])
				for k, vals := range parsed {
					q[k] = vals
				}
				link = link[:idx]
				res, apiErr = a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodGet, link, q, nil, nil)
			} else {
				res, apiErr = a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodGet, link, q, nil, nil)
			}
		} else {
			res, apiErr = a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodGet, endpointPath, q, nil, nil)
		}
	} else {
		res, apiErr = a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodGet, endpointPath, q, nil, nil)
	}
	if apiErr != nil {
		return listFilesResult{}, apiErr
	}
	var payload struct {
		Value    []oneDriveDriveItem `json:"value"`
		NextLink string              `json:"@odata.nextLink"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "OneDrive"); apiErr != nil {
		return listFilesResult{}, apiErr
	}
	parentContext := opts.parentID
	if parentContext == "root" {
		parentContext = ""
	}
	if strings.TrimSpace(opts.search) != "" {
		parentContext = ""
	}
	items := make([]driveItem, 0, len(payload.Value))
	for _, d := range payload.Value {
		items = append(items, a.s.mapOneDriveItem(d, parentContext))
	}
	next := ""
	if payload.NextLink != "" {
		if u, err := url.Parse(payload.NextLink); err == nil {
			next = u.Query().Get("$skiptoken")
			if next == "" {
				next = u.Query().Get("$skip")
			}
		}
		if next == "" {
			next = payload.NextLink
		}
	}
	return listFilesResult{
		items:            items,
		nextPageToken:    next,
		incompleteSearch: false,
		scopeLabel:       providerScopeLabel(providerOneDrive),
	}, nil
}

func (a *oneDriveAdapter) CreateFolder(ctx context.Context, conn *connection, name, parentID string) (*driveItem, *domain.APIError) {
	base := a.s.oneDriveBaseURL()
	var endpointPath string
	parent := strings.TrimSpace(parentID)
	if parent == "" || parent == "root" {
		endpointPath = "/me/drive/root/children"
		parent = ""
	} else {
		endpointPath = "/me/drive/items/" + url.PathEscape(parent) + "/children"
	}
	body := map[string]any{
		"name":                              name,
		"folder":                            map[string]any{},
		"@microsoft.graph.conflictBehavior": "rename",
	}
	res, apiErr := a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodPost, endpointPath, nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var created oneDriveDriveItem
	if apiErr := decodeProviderJSON(res.body, &created, "OneDrive"); apiErr != nil {
		return nil, apiErr
	}
	if created.ID == "" {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "OneDrive 创建目录响应无效", true)
	}
	item := a.s.mapOneDriveItem(created, parent)
	if item.Kind == "" || created.Folder == nil {
		item.Kind = "folder"
		item.MimeType = providerFolderMIME
	}
	if parent != "" && len(item.Parents) == 0 {
		item.Parents = []string{parent}
	}
	return &item, nil
}

func (a *oneDriveAdapter) UploadFile(ctx context.Context, conn *connection, src *uploadSource) (*driveItem, *domain.APIError) {
	base := a.s.oneDriveBaseURL()
	parent := strings.TrimSpace(src.parentID)
	if parent == "root" {
		parent = ""
	}
	var contentPath string
	if parent != "" {
		contentPath = "/me/drive/items/" + url.PathEscape(parent) + ":/" + url.PathEscape(src.name) + ":/content"
	} else {
		contentPath = "/me/drive/root:/" + url.PathEscape(src.name) + ":/content"
	}
	if src.size <= 0 {
		if _, err := src.reader.Seek(0, io.SeekStart); err != nil {
			return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取上传文件失败", true)
		}
		resp, _, apiErr := a.s.doAuthed(ctx, conn.ID, func(token string) (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, base+contentPath, bytes.NewReader(nil))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", src.mimeType)
			req.ContentLength = 0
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
			return nil, mapProviderHTTPError("OneDrive", status, raw, hdr)
		}
		var d oneDriveDriveItem
		if apiErr := decodeProviderJSON(raw, &d, "OneDrive"); apiErr != nil {
			return nil, apiErr
		}
		item := a.s.mapOneDriveItem(d, parent)
		return &item, nil
	}

	sessionPath := "/me/drive/root:/" + url.PathEscape(src.name) + ":/createUploadSession"
	if parent != "" {
		sessionPath = "/me/drive/items/" + url.PathEscape(parent) + ":/" + url.PathEscape(src.name) + ":/createUploadSession"
	}
	sessionBody := map[string]any{
		"item": map[string]any{"@microsoft.graph.conflictBehavior": "replace"},
	}
	res, apiErr := a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodPost, sessionPath, nil, sessionBody, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var session struct {
		UploadURL string `json:"uploadUrl"`
	}
	if apiErr := decodeProviderJSON(res.body, &session, "OneDrive"); apiErr != nil {
		return nil, apiErr
	}
	if strings.TrimSpace(session.UploadURL) == "" {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "OneDrive 未返回上传会话地址", true)
	}

	chunkSize := a.s.effectiveUploadChunkSize()
	if chunkSize < oneDriveChunkUnit {
		chunkSize = oneDriveChunkUnit
	}
	chunkSize = (chunkSize / oneDriveChunkUnit) * oneDriveChunkUnit
	if chunkSize <= 0 {
		chunkSize = oneDriveChunkUnit
	}
	offset := int64(0)
	attempts := 0
	for offset < src.size {
		if ctx.Err() != nil {
			return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "上传已取消", true)
		}
		attempts++
		if attempts > 100000 {
			return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "上传会话未能收敛", true)
		}
		n := chunkSize
		if src.size-offset < n {
			n = src.size - offset
		}
		if _, err := src.reader.Seek(offset, io.SeekStart); err != nil {
			return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取上传文件失败", true)
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(src.reader, data); err != nil {
			return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取上传分片失败", true)
		}
		contentRange := fmt.Sprintf("bytes %d-%d/%d", offset, offset+n-1, src.size)
		resp, _, apiErr := a.s.doAuthedN(ctx, conn.ID, 0, func(token string) (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, session.UploadURL, bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("Content-Range", contentRange)
			req.ContentLength = int64(len(data))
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
		if status == http.StatusAccepted {
			offset += n
			continue
		}
		if status == http.StatusOK || status == http.StatusCreated {
			var d oneDriveDriveItem
			if apiErr := decodeProviderJSON(raw, &d, "OneDrive"); apiErr != nil {
				return nil, apiErr
			}
			if d.ID == "" {
				return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "OneDrive 上传结果无效", true)
			}
			item := a.s.mapOneDriveItem(d, parent)
			if item.SizeBytes == "0" {
				item.SizeBytes = strconv.FormatInt(src.size, 10)
			}
			if parent != "" && len(item.Parents) == 0 {
				item.Parents = []string{parent}
			}
			return &item, nil
		}
		return nil, mapProviderHTTPError("OneDrive", status, raw, hdr)
	}
	return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "OneDrive 上传未完成", true)
}

func (a *oneDriveAdapter) DownloadFile(ctx context.Context, conn *connection, fileID, rangeHeader string) (*providerDownload, *domain.APIError) {
	base := a.s.oneDriveBaseURL()
	urlStr := base + "/me/drive/items/" + url.PathEscape(fileID) + "/content"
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
		apiErr := providerResponseError("OneDrive", resp)
		_ = resp.Body.Close()
		return nil, apiErr
	}
	return &providerDownload{status: resp.StatusCode, header: resp.Header.Clone(), body: resp.Body}, nil
}

func (a *oneDriveAdapter) UpdateFile(ctx context.Context, conn *connection, fileID, name, addParentID, removeParentID string) (*driveItem, *domain.APIError) {
	body := map[string]any{}
	if name != "" {
		body["name"] = name
	}
	if addParentID != "" {
		parent := addParentID
		if parent == "root" {
			body["parentReference"] = map[string]any{}
		} else {
			body["parentReference"] = map[string]any{"id": parent}
		}
	}
	if len(body) == 0 {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "未提供可更新字段", false)
	}
	base := a.s.oneDriveBaseURL()
	res, apiErr := a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodPatch, "/me/drive/items/"+url.PathEscape(fileID), nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var updated oneDriveDriveItem
	if apiErr := decodeProviderJSON(res.body, &updated, "OneDrive"); apiErr != nil {
		return nil, apiErr
	}
	if updated.ID == "" {
		updated.ID = fileID
	}
	item := a.s.mapOneDriveItem(updated, "")
	if addParentID != "" {
		if addParentID == "root" {
			item.Parents = []string{}
		} else {
			item.Parents = []string{addParentID}
		}
	}
	if name != "" && item.Name == "" {
		item.Name = name
	}
	return &item, nil
}

func (a *oneDriveAdapter) CopyFile(ctx context.Context, conn *connection, fileID, name, parentID string) (*driveItem, *domain.APIError) {
	body := map[string]any{}
	if name != "" {
		body["name"] = name
	}
	if parentID != "" {
		body["parentReference"] = map[string]any{"id": parentID}
	}
	base := a.s.oneDriveBaseURL()
	res, apiErr := a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodPost, "/me/drive/items/"+url.PathEscape(fileID)+"/copy", nil, body, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	if res.status == http.StatusOK || res.status == http.StatusCreated {
		var copied oneDriveDriveItem
		if apiErr := decodeProviderJSON(res.body, &copied, "OneDrive"); apiErr != nil {
			return nil, apiErr
		}
		if copied.ID != "" {
			item := a.s.mapOneDriveItem(copied, parentID)
			return &item, nil
		}
	}
	if res.status == http.StatusAccepted {
		var copied oneDriveDriveItem
		if len(bytes.TrimSpace(res.body)) > 0 && json.Unmarshal(res.body, &copied) == nil && copied.ID != "" {
			item := a.s.mapOneDriveItem(copied, parentID)
			return &item, nil
		}
		location := res.header.Get("Location")
		if location == "" {
			return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "OneDrive 复制请求已受理但未返回状态地址", true)
		}
		for range 10 {
			if ctx.Err() != nil {
				return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "复制已取消", true)
			}
			resp, _, apiErr := a.s.doAuthed(ctx, conn.ID, func(token string) (*http.Request, error) {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
				if err != nil {
					return nil, err
				}
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("User-Agent", "MeowPan")
				return req, nil
			})
			if apiErr != nil {
				return nil, apiErr
			}
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			status := resp.StatusCode
			hdr := resp.Header
			_ = resp.Body.Close()
			if status == http.StatusAccepted || status == http.StatusFound || status == http.StatusSeeOther {
				if sleepCtx(ctx, 50*time.Millisecond) != nil {
					return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "复制已取消", true)
				}
				continue
			}
			if status == http.StatusOK || status == http.StatusCreated {
				var copied oneDriveDriveItem
				if apiErr := decodeProviderJSON(raw, &copied, "OneDrive"); apiErr != nil {
					return nil, apiErr
				}
				item := a.s.mapOneDriveItem(copied, parentID)
				return &item, nil
			}
			return nil, mapProviderHTTPError("OneDrive", status, raw, hdr)
		}
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "OneDrive 复制未完成", true)
	}
	return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "OneDrive 复制响应无效", true)
}

func (a *oneDriveAdapter) DeleteFile(ctx context.Context, conn *connection, fileID string, restore bool) (*driveItem, *domain.APIError) {
	if restore {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该云盘不支持从回收站恢复", false)
	}
	base := a.s.oneDriveBaseURL()
	res, apiErr := a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodDelete, "/me/drive/items/"+url.PathEscape(fileID), nil, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var deleted oneDriveDriveItem
	if len(bytes.TrimSpace(res.body)) > 0 {
		_ = json.Unmarshal(res.body, &deleted)
	}
	if deleted.ID != "" {
		item := a.s.mapOneDriveItem(deleted, "")
		item.Trashed = true
		return &item, nil
	}
	item := newProviderItem(fileID, "", "application/octet-stream", "file", "0", "", nil, true, "")
	return &item, nil
}

func (a *oneDriveAdapter) Quota(ctx context.Context, conn *connection) (*driveQuotaResult, *domain.APIError) {
	base := a.s.oneDriveBaseURL()
	res, apiErr := a.s.providerDo(ctx, conn, "OneDrive", base, http.MethodGet, "/me/drive", nil, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var payload struct {
		Quota struct {
			Used  *int64 `json:"used"`
			Total *int64 `json:"total"`
		} `json:"quota"`
	}
	if apiErr := decodeProviderJSON(res.body, &payload, "OneDrive"); apiErr != nil {
		return nil, apiErr
	}
	used := formatInt64Ptr(payload.Quota.Used)
	return &driveQuotaResult{
		usageBytes:        used,
		usageInDriveBytes: used,
		limit:             quotaLimitFromTotal(payload.Quota.Total),
		remoteEmail:       conn.RemoteEmail,
	}, nil
}
