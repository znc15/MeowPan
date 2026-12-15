package drive

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/domain"
)

const (
	webdavProbeBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:displayname/></d:prop></d:propfind>`

	webdavListBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:"><d:prop>
<d:resourcetype/><d:displayname/><d:getcontentlength/><d:getlastmodified/><d:getcontenttype/>
</d:prop></d:propfind>`

	webdavQuotaBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:"><d:prop>
<d:quota-used-bytes/><d:quota-available-bytes/><d:quota-total-bytes/>
</d:prop></d:propfind>`
)

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	Propstats []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Prop   davProp `xml:"prop"`
	Status string  `xml:"status"`
}

type davProp struct {
	ResourceType        davResourceType `xml:"resourcetype"`
	DisplayName         string          `xml:"displayname"`
	ContentLength       string          `xml:"getcontentlength"`
	LastModified        string          `xml:"getlastmodified"`
	ContentType         string          `xml:"getcontenttype"`
	QuotaUsedBytes      string          `xml:"quota-used-bytes"`
	QuotaAvailableBytes string          `xml:"quota-available-bytes"`
	QuotaTotalBytes     string          `xml:"quota-total-bytes"`
}

type davResourceType struct {
	Collection *struct{} `xml:"collection"`
}

type webdavCredentials struct {
	EndpointURL string
	Username    string
	Password    string
	RootPath    string
}

type webdavAdapter struct {
	s *Service
}

func (s *Service) probeWebDAVEndpoint(ctx context.Context, endpointURL, username, password string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", endpointURL, strings.NewReader(webdavProbeBody))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("User-Agent", "MeowPan")
	req.SetBasicAuth(username, password)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, nil
}

func (s *Service) webdavCredentials(conn *connection) (*webdavCredentials, *domain.APIError) {
	tp, err := s.decryptConnToken(conn)
	if err != nil || strings.TrimSpace(tp.EndpointURL) == "" {
		return nil, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "WebDAV 连接凭据不可用，请重新连接", false)
	}
	return &webdavCredentials{
		EndpointURL: strings.TrimRight(strings.TrimSpace(tp.EndpointURL), "/"),
		Username:    tp.Username,
		Password:    tp.Password,
		RootPath:    normalizeWebDAVRootPath(tp.RootPath),
	}, nil
}

func (c *webdavCredentials) buildURL(relPath string) (string, error) {
	u, err := url.Parse(c.EndpointURL)
	if err != nil || u.Host == "" {
		return "", err
	}
	basePath := strings.TrimRight(u.Path, "/")
	root := strings.Trim(c.RootPath, "/")
	if root != "" {
		basePath += "/" + root
	}
	rel := strings.Trim(strings.TrimSpace(relPath), "/")
	fullPath := basePath
	if rel != "" {
		fullPath += "/" + rel
	}
	if fullPath == "" {
		fullPath = "/"
	}
	u.Path = fullPath
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func normalizeDAVPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "/" {
		return "/"
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	return path.Clean(raw)
}

func davJoinPath(parent, name string) string {
	parent = normalizeDAVPath(parent)
	name = strings.Trim(strings.TrimSpace(name), "/")
	if parent == "/" {
		return "/" + name
	}
	return strings.TrimRight(parent, "/") + "/" + name
}

func davDirname(p string) string {
	p = normalizeDAVPath(p)
	if p == "/" {
		return "/"
	}
	dir := path.Dir(p)
	if dir == "" {
		return "/"
	}
	return dir
}

func davResponseProps(resp davResponse) davProp {
	var merged davProp
	found := false
	for _, ps := range resp.Propstats {
		if ps.Status != "" && !strings.Contains(ps.Status, " 200") {
			continue
		}
		found = true
		p := ps.Prop
		if merged.ResourceType.Collection == nil && p.ResourceType.Collection != nil {
			merged.ResourceType.Collection = p.ResourceType.Collection
		}
		if merged.DisplayName == "" {
			merged.DisplayName = p.DisplayName
		}
		if merged.ContentLength == "" {
			merged.ContentLength = p.ContentLength
		}
		if merged.LastModified == "" {
			merged.LastModified = p.LastModified
		}
		if merged.ContentType == "" {
			merged.ContentType = p.ContentType
		}
		if merged.QuotaUsedBytes == "" {
			merged.QuotaUsedBytes = p.QuotaUsedBytes
		}
		if merged.QuotaAvailableBytes == "" {
			merged.QuotaAvailableBytes = p.QuotaAvailableBytes
		}
		if merged.QuotaTotalBytes == "" {
			merged.QuotaTotalBytes = p.QuotaTotalBytes
		}
	}
	if found {
		return merged
	}
	if len(resp.Propstats) > 0 {
		return resp.Propstats[0].Prop
	}
	return merged
}

func (c *webdavCredentials) relativePathFromHref(href string, requestURL *url.URL) (string, bool) {
	href = strings.TrimSpace(href)
	if href == "" {
		return "", false
	}
	ref, err := url.Parse(href)
	if err != nil {
		return "", false
	}
	resolved := requestURL.ResolveReference(ref)
	if ref.Scheme == "" && ref.Host == "" && !strings.HasPrefix(href, "/") {
		// Relative hrefs are relative to the collection URL, which may lack a trailing slash.
		joined := strings.TrimRight(requestURL.Path, "/") + "/" + href
		if u, perr := url.Parse(joined); perr == nil {
			resolved = u
		}
	}
	itemPath := strings.TrimRight(resolved.Path, "/")
	if itemPath == "" {
		itemPath = "/"
	}
	rootURLStr, err := c.buildURL("/")
	if err != nil {
		return "", false
	}
	rootU, err := url.Parse(rootURLStr)
	if err != nil {
		return "", false
	}
	rootPrefix := strings.TrimRight(rootU.Path, "/")
	if rootPrefix == "" {
		if itemPath == "/" {
			return "/", true
		}
		if !strings.HasPrefix(itemPath, "/") {
			return "", false
		}
		return itemPath, true
	}
	if itemPath == rootPrefix {
		return "/", true
	}
	if strings.HasPrefix(itemPath, rootPrefix+"/") {
		rel := strings.TrimPrefix(itemPath, rootPrefix)
		if rel == "" {
			return "/", true
		}
		return rel, true
	}
	return "", false
}

func normalizeDAVTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := http.ParseTime(raw); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return raw
}

func parseDAVInt(raw string) (*int64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return nil, false
	}
	return &n, true
}

func (a *webdavAdapter) webdavRequest(ctx context.Context, connID string, creds *webdavCredentials, method, targetURL string, headers map[string]string, body []byte) (*http.Response, *domain.APIError) {
	return a.s.doRawHTTPWithRetry(ctx, connID, "WebDAV", func() (*http.Request, error) {
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, targetURL, rdr)
		if err != nil {
			return nil, err
		}
		req.SetBasicAuth(creds.Username, creds.Password)
		req.Header.Set("User-Agent", "MeowPan")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	})
}

func finishDAVResponse(resp *http.Response, label string) ([]byte, *domain.APIError) {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	status := resp.StatusCode
	hdr := resp.Header
	_ = resp.Body.Close()
	if status < 200 || status >= 300 {
		return nil, mapProviderHTTPError(label, status, raw, hdr)
	}
	return raw, nil
}

func parseDAVMultistatus(raw []byte, label string) (*davMultistatus, *domain.APIError) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return &davMultistatus{}, nil
	}
	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "解析 "+label+" 响应失败", true)
	}
	return &ms, nil
}

func (a *webdavAdapter) ListFiles(ctx context.Context, conn *connection, opts listFilesOptions) (listFilesResult, *domain.APIError) {
	creds, apiErr := a.s.webdavCredentials(conn)
	if apiErr != nil {
		return listFilesResult{}, apiErr
	}
	parent := normalizeDAVPath(opts.parentID)
	targetURL, err := creds.buildURL(parent)
	if err != nil {
		return listFilesResult{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "WebDAV 端点地址无效", false)
	}
	resp, apiErr := a.webdavRequest(ctx, conn.ID, creds, "PROPFIND", targetURL, map[string]string{
		"Depth":        "1",
		"Content-Type": "application/xml; charset=utf-8",
	}, []byte(webdavListBody))
	if apiErr != nil {
		return listFilesResult{}, apiErr
	}
	raw, apiErr := finishDAVResponse(resp, "WebDAV")
	if apiErr != nil {
		return listFilesResult{}, apiErr
	}
	ms, apiErr := parseDAVMultistatus(raw, "WebDAV")
	if apiErr != nil {
		return listFilesResult{}, apiErr
	}
	requestURL, err := url.Parse(targetURL)
	if err != nil {
		return listFilesResult{}, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "WebDAV 请求地址无效", true)
	}
	search := strings.ToLower(strings.TrimSpace(opts.search))
	items := make([]driveItem, 0, len(ms.Responses))
	for _, response := range ms.Responses {
		rel, ok := creds.relativePathFromHref(response.Href, requestURL)
		if !ok {
			continue
		}
		rel = normalizeDAVPath(rel)
		if rel == parent || rel == "/" && parent == "/" {
			continue
		}
		props := davResponseProps(response)
		kind := "file"
		if props.ResourceType.Collection != nil {
			kind = "folder"
		}
		name := strings.TrimSpace(props.DisplayName)
		if name == "" {
			if rel == "/" {
				continue
			}
			name = path.Base(rel)
		}
		if search != "" && !strings.Contains(strings.ToLower(name), search) {
			continue
		}
		size := "0"
		if kind == "file" {
			if n, ok := parseDAVInt(props.ContentLength); ok {
				size = strconv.FormatInt(*n, 10)
			}
		}
		mimeType := strings.TrimSpace(props.ContentType)
		if kind == "folder" {
			mimeType = providerFolderMIME
		} else if mimeType == "" {
			mimeType = mimeTypeByPath(name)
		}
		modified := normalizeDAVTime(props.LastModified)
		parents := []string{parent}
		items = append(items, newProviderItem(rel, name, mimeType, kind, size, modified, parents, false, ""))
	}
	return listFilesResult{
		items:            items,
		incompleteSearch: false,
		scopeLabel:       providerScopeLabel(providerWebDAV),
	}, nil
}

func (a *webdavAdapter) CreateFolder(ctx context.Context, conn *connection, name, parentID string) (*driveItem, *domain.APIError) {
	creds, apiErr := a.s.webdavCredentials(conn)
	if apiErr != nil {
		return nil, apiErr
	}
	parent := normalizeDAVPath(parentID)
	dest := davJoinPath(parent, name)
	targetURL, err := creds.buildURL(dest)
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "WebDAV 端点地址无效", false)
	}
	resp, apiErr := a.webdavRequest(ctx, conn.ID, creds, "MKCOL", targetURL, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	status := resp.StatusCode
	hdr := resp.Header
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if status == http.StatusMethodNotAllowed || status == http.StatusConflict {
		return nil, domain.NewAPIError(http.StatusConflict, domain.CodeNameConflict, "目录已存在或名称冲突", false)
	}
	if status < 200 || status >= 300 {
		return nil, mapProviderHTTPError("WebDAV", status, raw, hdr)
	}
	item := newProviderItem(dest, name, providerFolderMIME, "folder", "0", "", []string{parent}, false, "")
	return &item, nil
}

func (a *webdavAdapter) UploadFile(ctx context.Context, conn *connection, src *uploadSource) (*driveItem, *domain.APIError) {
	creds, apiErr := a.s.webdavCredentials(conn)
	if apiErr != nil {
		return nil, apiErr
	}
	parent := normalizeDAVPath(src.parentID)
	dest := davJoinPath(parent, src.name)
	targetURL, err := creds.buildURL(dest)
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "WebDAV 端点地址无效", false)
	}
	resp, apiErr := a.s.doRawHTTPWithRetry(ctx, conn.ID, "WebDAV", func() (*http.Request, error) {
		if _, err := src.reader.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, src.reader)
		if err != nil {
			return nil, err
		}
		req.SetBasicAuth(creds.Username, creds.Password)
		req.Header.Set("Content-Type", src.mimeType)
		req.Header.Set("User-Agent", "MeowPan")
		req.ContentLength = src.size
		return req, nil
	})
	if apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := finishDAVResponse(resp, "WebDAV"); apiErr != nil {
		return nil, apiErr
	}
	item := newProviderItem(dest, src.name, src.mimeType, "file", strconv.FormatInt(src.size, 10), domain.NowUTC(), []string{parent}, false, "")
	return &item, nil
}

func (a *webdavAdapter) DownloadFile(ctx context.Context, conn *connection, fileID, rangeHeader string) (*providerDownload, *domain.APIError) {
	creds, apiErr := a.s.webdavCredentials(conn)
	if apiErr != nil {
		return nil, apiErr
	}
	filePath := normalizeDAVPath(fileID)
	targetURL, err := creds.buildURL(filePath)
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "WebDAV 端点地址无效", false)
	}
	resp, apiErr := a.s.doRawHTTPWithRetry(ctx, conn.ID, "WebDAV", func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, err
		}
		req.SetBasicAuth(creds.Username, creds.Password)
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
		apiErr := providerResponseError("WebDAV", resp)
		_ = resp.Body.Close()
		return nil, apiErr
	}
	return &providerDownload{status: resp.StatusCode, header: resp.Header.Clone(), body: resp.Body}, nil
}

func (a *webdavAdapter) moveOrCopy(ctx context.Context, conn *connection, method, fileID, name, parentID string) (*driveItem, *domain.APIError) {
	creds, apiErr := a.s.webdavCredentials(conn)
	if apiErr != nil {
		return nil, apiErr
	}
	source := normalizeDAVPath(fileID)
	destName := strings.TrimSpace(name)
	if destName == "" {
		if method == "COPY" {
			destName = "Copy of " + path.Base(source)
		} else {
			destName = path.Base(source)
		}
	}
	destParent := davDirname(source)
	if strings.TrimSpace(parentID) != "" {
		destParent = normalizeDAVPath(parentID)
	}
	dest := davJoinPath(destParent, destName)
	sourceURL, err := creds.buildURL(source)
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "WebDAV 端点地址无效", false)
	}
	destURL, err := creds.buildURL(dest)
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "WebDAV 端点地址无效", false)
	}
	headers := map[string]string{"Destination": destURL, "Overwrite": "T"}
	if method == "COPY" {
		headers["Depth"] = "infinity"
	}
	resp, apiErr := a.webdavRequest(ctx, conn.ID, creds, method, sourceURL, headers, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := finishDAVResponse(resp, "WebDAV"); apiErr != nil {
		return nil, apiErr
	}
	item := newProviderItem(dest, destName, "", "file", "0", "", []string{destParent}, false, "")
	return &item, nil
}

func (a *webdavAdapter) UpdateFile(ctx context.Context, conn *connection, fileID, name, addParentID, removeParentID string) (*driveItem, *domain.APIError) {
	return a.moveOrCopy(ctx, conn, "MOVE", fileID, name, addParentID)
}

func (a *webdavAdapter) CopyFile(ctx context.Context, conn *connection, fileID, name, parentID string) (*driveItem, *domain.APIError) {
	return a.moveOrCopy(ctx, conn, "COPY", fileID, name, parentID)
}

func (a *webdavAdapter) DeleteFile(ctx context.Context, conn *connection, fileID string, restore bool) (*driveItem, *domain.APIError) {
	if restore {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该云盘不支持从回收站恢复", false)
	}
	creds, apiErr := a.s.webdavCredentials(conn)
	if apiErr != nil {
		return nil, apiErr
	}
	source := normalizeDAVPath(fileID)
	targetURL, err := creds.buildURL(source)
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "WebDAV 端点地址无效", false)
	}
	resp, apiErr := a.webdavRequest(ctx, conn.ID, creds, http.MethodDelete, targetURL, nil, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := finishDAVResponse(resp, "WebDAV"); apiErr != nil {
		return nil, apiErr
	}
	item := newProviderItem(source, path.Base(source), "application/octet-stream", "file", "0", "", []string{davDirname(source)}, true, "")
	return &item, nil
}

func (a *webdavAdapter) Quota(ctx context.Context, conn *connection) (*driveQuotaResult, *domain.APIError) {
	creds, apiErr := a.s.webdavCredentials(conn)
	if apiErr != nil {
		return nil, apiErr
	}
	rootURL, err := creds.buildURL("/")
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "WebDAV 端点地址无效", false)
	}
	resp, apiErr := a.webdavRequest(ctx, conn.ID, creds, "PROPFIND", rootURL, map[string]string{
		"Depth":        "0",
		"Content-Type": "application/xml; charset=utf-8",
	}, []byte(webdavQuotaBody))
	if apiErr != nil {
		return nil, apiErr
	}
	raw, apiErr := finishDAVResponse(resp, "WebDAV")
	if apiErr != nil {
		return nil, apiErr
	}
	ms, apiErr := parseDAVMultistatus(raw, "WebDAV")
	if apiErr != nil {
		return nil, apiErr
	}
	var used *int64
	var available *int64
	var totalProp *int64
	if len(ms.Responses) > 0 {
		props := davResponseProps(ms.Responses[0])
		if v, ok := parseDAVInt(props.QuotaUsedBytes); ok {
			used = v
		}
		if v, ok := parseDAVInt(props.QuotaAvailableBytes); ok {
			available = v
		}
		if v, ok := parseDAVInt(props.QuotaTotalBytes); ok {
			totalProp = v
		}
	}
	var total *int64
	if used != nil && available != nil {
		sum := *used + *available
		total = &sum
	} else if totalProp != nil {
		total = totalProp
	}
	usage := formatInt64Ptr(used)
	return &driveQuotaResult{
		usageBytes:        usage,
		usageInDriveBytes: usage,
		limit:             quotaLimitFromTotal(total),
		remoteEmail:       conn.RemoteEmail,
	}, nil
}
