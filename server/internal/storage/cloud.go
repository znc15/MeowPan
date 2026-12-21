package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/domain"
)

type cloudDriver struct {
	reg                   *Registry
	row                   *policyRow
	api, upload, tokenURL string
	mu                    sync.Mutex
	opts                  map[string]any
	creds                 map[string]string
	client                *http.Client
}

func CloudConfig(cfg *config.Config, driver, tenant string) config.OAuthClientConfig {
	var c config.OAuthClientConfig
	if cfg == nil {
		cfg = &config.Config{}
	}
	switch driver {
	case "google_drive":
		c = cfg.GoogleDrive
		c.TokenURL = firstNonEmpty(c.TokenURL, "https://oauth2.googleapis.com/token")
		c.DriveAPIBaseURL = firstNonEmpty(c.DriveAPIBaseURL, "https://www.googleapis.com/drive/v3")
		c.DriveUploadBaseURL = firstNonEmpty(c.DriveUploadBaseURL, "https://www.googleapis.com/upload/drive/v3")
	case "dropbox":
		c = cfg.DropboxDrive
		c.TokenURL = firstNonEmpty(c.TokenURL, "https://api.dropboxapi.com/oauth2/token")
		c.DriveAPIBaseURL = firstNonEmpty(c.DriveAPIBaseURL, "https://api.dropboxapi.com/2")
		c.DriveUploadBaseURL = firstNonEmpty(c.DriveUploadBaseURL, "https://content.dropboxapi.com/2")
	case "box":
		c = cfg.BoxDrive
		c.TokenURL = firstNonEmpty(c.TokenURL, "https://api.box.com/oauth2/token")
		c.DriveAPIBaseURL = firstNonEmpty(c.DriveAPIBaseURL, "https://api.box.com/2.0")
		c.DriveUploadBaseURL = firstNonEmpty(c.DriveUploadBaseURL, "https://upload.box.com/api/2.0")
	case "yandex_disk":
		c = cfg.YandexDrive
		c.TokenURL = firstNonEmpty(c.TokenURL, "https://oauth.yandex.com/token")
		c.DriveAPIBaseURL = firstNonEmpty(c.DriveAPIBaseURL, "https://cloud-api.yandex.net/v1/disk")
	case "onedrive":
		c = cfg.OneDriveDrive
		if tenant != "" || c.TokenURL == "" {
			base := "https://login.microsoftonline.com/" + url.PathEscape(firstNonEmpty(tenant, "common")) + "/oauth2/v2.0/"
			c.AuthBaseURL = base + "authorize"
			c.TokenURL = base + "token"
		}
	}
	return c
}

const (
	googleResumableThreshold = 5 << 20
	googleResumableChunkSize = 8 << 20
	googleMaxRetryAttempts   = 5
)

var googleRetryBaseDelay = 200 * time.Millisecond

func (r *Registry) cloud(row *policyRow, opts map[string]any, creds map[string]string) *cloudDriver {
	c := CloudConfig(r.cfg, row.Driver, optionString(opts, "tenant_id"))
	return &cloudDriver{
		reg:      r,
		row:      row,
		opts:     opts,
		creds:    creds,
		api:      strings.TrimRight(firstNonEmpty(row.Endpoint, c.DriveAPIBaseURL), "/"),
		upload:   strings.TrimRight(firstNonEmpty(optionString(opts, "upload_url"), row.Endpoint, c.DriveUploadBaseURL), "/"),
		tokenURL: firstNonEmpty(optionString(opts, "token_url"), c.TokenURL),
		client:   &http.Client{Transport: r.httpTransport(), Timeout: 30 * time.Minute},
	}
}

func (d *cloudDriver) cacheScope() string {
	if d.row != nil && d.row.ID != "" {
		return d.row.ID
	}
	return d.Kind() + ":" + d.api
}

func (d *cloudDriver) Kind() string { return d.row.Driver }
func (d *cloudDriver) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{Multipart: true, Range: true, Copy: true, StreamRead: true, Delete: true, Probe: true}
}

type CloudTokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int64  `json:"expires_in"`
}

func Exchange(ctx context.Context, endpoint string, form url.Values) (CloudTokens, error) {
	var tokens CloudTokens
	req, e := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	if e != nil {
		return tokens, errors.New("授权地址无效")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := c.Do(req)
	if e != nil {
		return tokens, errors.New("授权服务连接失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tokens) != nil || tokens.Access == "" {
		return tokens, errors.New("云盘授权失败，请重新授权")
	}
	return tokens, nil
}

func (t CloudTokens) Apply(o map[string]any) {
	o["access_token"] = t.Access
	if t.Refresh != "" {
		o["refresh_token"] = t.Refresh
	}
	if t.Expires <= 0 {
		t.Expires = 3600
	}
	o["expires_at"] = time.Now().UTC().Add(time.Duration(t.Expires) * time.Second).Format(time.RFC3339)
}

func (d *cloudDriver) token(ctx context.Context, rejected string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	valid := func(opts map[string]any, creds map[string]string) string {
		t := credValue(creds, "access_token", "token", "accesstoken")
		exp, _ := time.Parse(time.RFC3339, optionString(opts, "expires_at"))
		if exp.IsZero() && credValue(creds, "refresh_token", "refreshtoken") != "" {
			return ""
		}
		if t == rejected || !exp.IsZero() && time.Until(exp) < time.Minute {
			return ""
		}
		return t
	}
	if t := valid(d.opts, d.creds); t != "" {
		return t, nil
	}
	refresh := func() (any, error) {
		opts, c := d.opts, d.creds
		raw := d.row.OptionsJSON
		if d.row.ID != "" && d.reg.database != nil {
			if e := d.reg.database.QueryRow(ctx, "SELECT options_json FROM storage_policies WHERE id=? AND driver=?", d.row.ID, d.Kind()).Scan(&raw); e != nil {
				return nil, e
			}
			opts = decryptOptionsMap(parseOptionsJSON(raw), d.reg.cfg)
			c = d.reg.resolveCredentials(d.row, opts)
			if t := valid(opts, c); t != "" {
				return opts, nil
			}
		}
		rt := credValue(c, "refresh_token", "refreshtoken")
		if rt == "" {
			return nil, errors.New("云盘凭据缺失或已过期")
		}
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}, "client_id": {firstNonEmpty(optionString(opts, "client_id"), credValue(c, "client_id"))}, "client_secret": {credValue(c, "client_secret")}}
		tok, e := Exchange(ctx, d.tokenURL, form)
		if e != nil {
			return nil, e
		}
		tok.Apply(opts)
		if d.row.ID != "" && d.reg.database != nil {
			b, e := SecureOptions(opts, d.reg.cfg)
			if e != nil {
				return nil, e
			}
			res, e := d.reg.database.Exec(ctx, "UPDATE storage_policies SET options_json=?,updated_at=? WHERE id=? AND options_json=?", b, domain.NowUTC(), d.row.ID, raw)
			if e != nil {
				return nil, e
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return nil, errors.New("存储配置已更新")
			}
		}
		return opts, nil
	}
	var v any
	var e error
	if d.row.ID == "" {
		v, e = refresh()
	} else {
		v, e, _ = d.reg.refresh.Do(d.row.ID, refresh)
	}
	if e != nil {
		return "", e
	}
	d.opts = v.(map[string]any)
	d.creds = d.reg.resolveCredentials(d.row, d.opts)
	return optionString(d.opts, "access_token"), nil
}

// PolicyClientSecret reuses a stored secret only for the same OAuth client.
func PolicyClientSecret(raw, clientID string, cfg *config.Config) (string, error) {
	var opts map[string]any
	if err := json.Unmarshal([]byte(raw), &opts); err != nil {
		return "", err
	}
	if optionString(opts, "client_id") != clientID {
		return "", nil
	}
	secret := decryptSecretString(optionString(opts, "client_secret"), cfg)
	if strings.HasPrefix(secret, encryptedOptionPrefix) {
		return "", errors.New("存储凭据读取失败")
	}
	return secret, nil
}

func SecureOptions(opts map[string]any, cfg *config.Config) (string, error) {
	out := EncryptOptionSecrets(opts, cfg)
	for k, v := range out {
		if IsSecretOptionKey(k) {
			s, ok := v.(string)
			if !ok || !strings.HasPrefix(s, encryptedOptionPrefix) || decryptSecretString(s, cfg) == s {
				return "", errors.New("存储密钥加密失败")
			}
		} else if arr, ok := v.([]any); ok {
			for _, item := range arr {
				switch item.(type) {
				case string, float64, bool, nil:
				default:
					return "", errors.New("存储选项列表只能包含标量")
				}
			}
		} else if m, ok := v.(map[string]any); ok {
			if _, e := SecureOptions(m, cfg); e != nil {
				return "", e
			}
		}
	}
	b, e := json.Marshal(out)
	return string(b), e
}

func (d *cloudDriver) request(ctx context.Context, method, uri string, h http.Header, body io.Reader, n int64, auth bool) (*http.Response, error) {
	var rejected string
	for attempt := 0; attempt < 2; attempt++ {
		req, e := http.NewRequestWithContext(ctx, method, uri, body)
		if e != nil {
			return nil, errors.New("云盘地址无效")
		}
		for k, v := range h {
			req.Header[k] = v
		}
		req.ContentLength = n
		var token string
		if auth {
			token, e = d.token(ctx, rejected)
			if e != nil {
				return nil, e
			}
			scheme := "Bearer "
			if d.Kind() == "yandex_disk" {
				scheme = "OAuth "
			}
			req.Header.Set("Authorization", scheme+token)
		}
		res, e := d.client.Do(req)
		if e != nil {
			return nil, errors.New("云盘请求失败")
		}
		if res.StatusCode == 401 && auth && attempt == 0 && body == nil {
			res.Body.Close()
			rejected = token
			continue
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			res.Body.Close()
			return nil, cloudStatus(res.StatusCode)
		}
		return res, nil
	}
	return nil, errors.New("云盘授权失效")
}

type cloudStatus int

func (c cloudStatus) Error() string { return fmt.Sprintf("云盘返回 HTTP %d", c) }
func (d *cloudDriver) json(ctx context.Context, method, uri string, data, out any) error {
	var body io.Reader
	var n int64
	h := http.Header{}
	if data != nil {
		b, _ := json.Marshal(data)
		body = bytes.NewReader(b)
		n = int64(len(b))
		h.Set("Content-Type", "application/json")
	}
	res, e := d.request(ctx, method, uri, h, body, n, true)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
	}
	return nil
}

func (d *cloudDriver) full(key string) (string, error) {
	for _, p := range strings.Split(d.row.Prefix+"/"+key, "/") {
		if p == ".." || p == "." || strings.ContainsAny(p, "\\\x00\r\n") {
			return "", errors.New("无效存储路径")
		}
	}
	return path.Join("/", d.row.Prefix, key), nil
}

type cloudEntry struct{ ID, Name, Type, MimeType string }

func (d *cloudDriver) lookup(ctx context.Context, parent, name string, folder, create bool) (string, bool, error) {
	scope := d.cacheScope()
	if folder && d.reg != nil {
		if cached, ok := d.reg.getFolderID(scope, parent, name); ok {
			return cached, true, nil
		}
	}
	google := d.Kind() == "google_drive"
	query := url.Values{}
	endpoint := d.api + "/folders/" + url.PathEscape(parent) + "/items"
	if google {
		endpoint = d.api + "/files"
		query.Set("q", "'"+strings.ReplaceAll(parent, "'", "\\'")+"' in parents and name = '"+strings.ReplaceAll(name, "'", "\\'")+"' and trashed = false")
		query.Set("fields", "files(id,name,mimeType),nextPageToken")
	} else {
		query.Set("limit", "1000")
		query.Set("usemarker", "true")
	}
	for {
		var list struct {
			Files, Entries []cloudEntry
			NextPageToken  string
			Next           string `json:"next_marker"`
		}
		if e := d.json(ctx, "GET", endpoint+"?"+query.Encode(), nil, &list); e != nil {
			if e == cloudStatus(404) && d.reg != nil {
				d.reg.deleteFolderID(scope, parent, name)
			}
			return "", false, e
		}
		for _, item := range append(list.Files, list.Entries...) {
			if item.Name == name && (item.Type == "folder" || item.MimeType == "application/vnd.google-apps.folder") == folder {
				if folder && d.reg != nil {
					d.reg.setFolderID(scope, parent, name, item.ID)
				}
				return item.ID, false, nil
			}
		}
		if list.NextPageToken != "" {
			query.Set("pageToken", list.NextPageToken)
		} else if list.Next != "" {
			query.Set("marker", list.Next)
		} else {
			break
		}
	}
	if !create {
		if d.reg != nil {
			d.reg.deleteFolderID(scope, parent, name)
		}
		return "", false, cloudStatus(404)
	}
	data := map[string]any{"name": name}
	endpoint = d.api + "/folders"
	if google {
		endpoint = d.api + "/files"
		data["parents"] = []string{parent}
		data["mimeType"] = "application/vnd.google-apps.folder"
	} else {
		data["parent"] = map[string]string{"id": parent}
	}
	var result cloudEntry
	e := d.json(ctx, "POST", endpoint, data, &result)
	if e == nil && result.ID == "" {
		e = errors.New("未返回云盘目录 ID")
	}
	if e == nil && folder && d.reg != nil {
		d.reg.setFolderID(scope, parent, name, result.ID)
	}
	return result.ID, false, e
}

func (d *cloudDriver) locate(ctx context.Context, full string, write bool) (string, error) {
	for attempt := 0; attempt < 2; attempt++ {
		parent := "root"
		if d.Kind() == "box" {
			parent = "0"
		}
		if d.Kind() == "google_drive" {
			if root := strings.TrimSpace(optionString(d.opts, "root_folder_id")); root != "" {
				parent = root
			}
		}
		usedCache := false
		parts := strings.Split(strings.Trim(full, "/"), "/")
		var lookupErr error
		for i, name := range parts {
			last := i == len(parts)-1
			if write && last {
				break
			}
			var fromCache bool
			parent, fromCache, lookupErr = d.lookup(ctx, parent, name, !last, write)
			if fromCache {
				usedCache = true
			}
			if lookupErr != nil {
				break
			}
		}
		if lookupErr == nil {
			return parent, nil
		}
		if lookupErr == cloudStatus(404) && usedCache && attempt == 0 && d.reg != nil {
			d.reg.clearPolicyFolders(d.cacheScope())
			continue
		}
		return "", lookupErr
	}
	return "", cloudStatus(404)
}

func (d *cloudDriver) diskURL(ctx context.Context, full, op string) (string, error) {
	var link struct{ Href string }
	e := d.json(ctx, "GET", d.api+"/resources/"+op+"?overwrite=true&path="+url.QueryEscape(full), nil, &link)
	if e != nil {
		return "", e
	}
	if !strings.HasPrefix(link.Href, "https://") && !strings.HasPrefix(link.Href, "http://") {
		return "", errors.New("云盘未返回传输地址")
	}
	return link.Href, nil
}

func (d *cloudDriver) PutObject(ctx context.Context, key, mime string, r io.Reader, size int64) (*domain.ObjectMeta, error) {
	full, e := d.full(key)
	if e != nil {
		return nil, e
	}
	h := http.Header{}
	method, uri, auth := "POST", "", true
	sum := sha256.New()
	var body io.Reader = io.TeeReader(r, sum)
	n := size
	switch d.Kind() {
	case "google_drive", "box":
		parent, e := d.locate(ctx, full, true)
		if e != nil {
			return nil, e
		}
		name := path.Base(full)
		if d.Kind() == "google_drive" && (size > googleResumableThreshold || size < 0) {
			written, etag, e := d.googleDriveResumableUpload(ctx, full, parent, name, firstNonEmpty(mime, "application/octet-stream"), body, size)
			if e != nil {
				return nil, e
			}
			return &domain.ObjectMeta{StorageKey: key, SizeBytes: written, SHA256: fmt.Sprintf("%x", sum.Sum(nil)), ETag: etag}, nil
		}
		var prefix bytes.Buffer
		mw := multipart.NewWriter(&prefix)
		if d.Kind() == "google_drive" {
			uri = d.upload + "/files?uploadType=multipart"
			h.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())
			part, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}})
			_ = json.NewEncoder(part).Encode(map[string]any{"name": name, "parents": []string{parent}})
			_, _ = mw.CreatePart(textproto.MIMEHeader{"Content-Type": {firstNonEmpty(mime, "application/octet-stream")}})
		} else {
			uri = d.upload + "/files/content"
			h.Set("Content-Type", mw.FormDataContentType())
			b, _ := json.Marshal(map[string]any{"name": name, "parent": map[string]string{"id": parent}})
			_ = mw.WriteField("attributes", string(b))
			_, _ = mw.CreateFormFile("file", name)
		}
		i := prefix.Len()
		_ = mw.Close()
		b := prefix.Bytes()
		body = io.MultiReader(bytes.NewReader(b[:i]), body, bytes.NewReader(b[i:]))
		n += int64(len(b))
	case "dropbox":
		uri = d.upload + "/files/upload"
		h.Set("Content-Type", "application/octet-stream")
		args := map[string]any{"path": full, "mode": "overwrite"}
		if size > 128<<20 {
			if e := d.dropboxUpload(ctx, body, size, args); e != nil {
				return nil, e
			}
			return &domain.ObjectMeta{StorageKey: key, SizeBytes: size, SHA256: fmt.Sprintf("%x", sum.Sum(nil))}, nil
		}
		h.Set("Dropbox-API-Arg", dropboxHeader(args))
	case "yandex_disk":
		dir := ""
		for _, p := range strings.Split(strings.Trim(path.Dir(full), "/"), "/") {
			if p == "" {
				continue
			}
			dir += "/" + p
			if e = d.json(ctx, "PUT", d.api+"/resources?path="+url.QueryEscape(dir), nil, nil); e != nil && e != cloudStatus(409) {
				return nil, e
			}
		}
		uri, e = d.diskURL(ctx, full, "upload")
		if e != nil {
			return nil, e
		}
		method = "PUT"
		auth = false
	}
	res, e := d.request(ctx, method, uri, h, body, n, auth)
	if e != nil {
		return nil, e
	}
	res.Body.Close()
	return &domain.ObjectMeta{StorageKey: key, SizeBytes: size, SHA256: fmt.Sprintf("%x", sum.Sum(nil)), ETag: res.Header.Get("ETag")}, nil
}

func (d *cloudDriver) OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, int64, error) {
	full, e := d.full(key)
	if e != nil {
		return nil, 0, e
	}
	method, uri, auth := "GET", "", true
	h := http.Header{}
	if offset != 0 || length > 0 {
		h.Set("Range", rangeHeaderValue(offset, length))
	}
	switch d.Kind() {
	case "google_drive", "box":
		id, e := d.locate(ctx, full, false)
		if e != nil {
			return nil, 0, e
		}
		uri = d.api + "/files/" + url.PathEscape(id)
		if d.Kind() == "box" {
			uri += "/content"
		} else {
			uri += "?alt=media"
		}
	case "dropbox":
		method = "POST"
		uri = d.upload + "/files/download"
		h.Set("Dropbox-API-Arg", dropboxHeader(map[string]string{"path": full}))
	case "yandex_disk":
		uri, e = d.diskURL(ctx, full, "download")
		if e != nil {
			return nil, 0, e
		}
		auth = false
	}
	res, e := d.request(ctx, method, uri, h, nil, 0, auth)
	if e != nil {
		return nil, 0, e
	}
	return rangeResultFromResponse(d.Kind(), res, offset, length)
}

func (d *cloudDriver) DeleteObject(ctx context.Context, key string) error {
	full, e := d.full(key)
	if e != nil {
		return e
	}
	switch d.Kind() {
	case "google_drive", "box":
		var id string
		id, e = d.locate(ctx, full, false)
		if e == nil {
			e = d.json(ctx, "DELETE", d.api+"/files/"+url.PathEscape(id), nil, nil)
		}
		if d.reg != nil {
			d.reg.clearPolicyFolders(d.cacheScope())
		}
	case "dropbox":
		e = d.json(ctx, "POST", d.api+"/files/delete_v2", map[string]string{"path": full}, nil)
	case "yandex_disk":
		e = d.json(ctx, "DELETE", d.api+"/resources?permanently=true&path="+url.QueryEscape(full), nil, nil)
	}
	if e == cloudStatus(404) {
		return nil
	}
	return e
}

func (d *cloudDriver) Probe(ctx context.Context) (int64, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	key := "meowpan-probe-" + strconv.FormatInt(start.UnixNano(), 36)
	_, e := d.PutObject(ctx, key, "text/plain", strings.NewReader("ok"), 2)
	if e == nil {
		rc, _, er := d.OpenRange(ctx, key, 0, 2)
		if er == nil {
			b, _ := io.ReadAll(io.LimitReader(rc, 3))
			rc.Close()
			if string(b) != "ok" {
				er = errors.New("读回校验失败")
			}
		}
		e = d.DeleteObject(ctx, key)
		if er != nil {
			e = er
		}
	}
	return time.Since(start).Milliseconds(), e
}

func (d *cloudDriver) CopyObject(ctx context.Context, src, dst string) (*domain.ObjectMeta, error) {
	rc, n, e := d.OpenRange(ctx, src, 0, 0)
	if e != nil {
		return nil, e
	}
	defer rc.Close()
	return d.PutObject(ctx, dst, "application/octet-stream", rc, n)
}

func (d *cloudDriver) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", errors.New("云盘不支持预签名")
}

func (d *cloudDriver) InitMultipart(context.Context, string, string) (string, error) {
	return stageInit()
}

func (d *cloudDriver) PutPart(ctx context.Context, key, id string, num int, r io.Reader, n int64) (string, string, int64, error) {
	return stagePutPart(id, num, r)
}

func (d *cloudDriver) AbortMultipart(ctx context.Context, key, id string) error {
	return stageRemove(id)
}

func (d *cloudDriver) CompleteMultipart(ctx context.Context, key, id string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	rc, n, e := stageOpenOrderedReader(id, parts)
	if e != nil {
		return nil, e
	}
	meta, e := d.PutObject(ctx, key, "application/octet-stream", rc, n)
	_ = rc.Close()
	if e == nil {
		_ = stageRemove(id)
	}
	return meta, e
}

func isRetryableGoogleStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusInternalServerError ||
		code == http.StatusBadGateway ||
		code == http.StatusServiceUnavailable ||
		code == http.StatusGatewayTimeout
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func parseGoogleRangeEnd(header string) (int64, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	header = strings.TrimPrefix(header, "bytes=")
	_, endStr, ok := strings.Cut(header, "-")
	if !ok {
		return 0, false
	}
	end, err := strconv.ParseInt(strings.TrimSpace(endStr), 10, 64)
	if err != nil || end < 0 {
		return 0, false
	}
	return end, true
}

func (d *cloudDriver) startGoogleResumableSession(ctx context.Context, parent, name, mime string, size int64) (string, error) {
	metaBytes, err := json.Marshal(map[string]any{"name": name, "parents": []string{parent}})
	if err != nil {
		return "", err
	}
	initURI := d.upload + "/files?uploadType=resumable"
	var rejected string
	for attempt := 0; attempt < googleMaxRetryAttempts; attempt++ {
		tok, err := d.token(ctx, rejected)
		if err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, initURI, bytes.NewReader(metaBytes))
		if err != nil {
			return "", errors.New("云盘地址无效")
		}
		req.ContentLength = int64(len(metaBytes))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		req.Header.Set("X-Upload-Content-Type", mime)
		if size >= 0 {
			req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
		}
		resp, err := d.client.Do(req)
		if err != nil {
			if attempt+1 < googleMaxRetryAttempts && ctx.Err() == nil {
				if sleepErr := sleepWithContext(ctx, googleRetryBaseDelay<<attempt); sleepErr != nil {
					return "", sleepErr
				}
				continue
			}
			return "", errors.New("云盘请求失败")
		}
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		status := resp.StatusCode
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()

		if status == http.StatusUnauthorized && rejected == "" {
			rejected = tok
			continue
		}
		if isRetryableGoogleStatus(status) && attempt+1 < googleMaxRetryAttempts {
			if sleepErr := sleepWithContext(ctx, googleRetryBaseDelay<<attempt); sleepErr != nil {
				return "", sleepErr
			}
			continue
		}
		if status < 200 || status >= 300 {
			return "", cloudStatus(status)
		}
		if loc == "" {
			return "", errors.New("云盘未返回续传会话地址")
		}
		if baseURL, parseErr := url.Parse(initURI); parseErr == nil {
			if ref, refErr := url.Parse(loc); refErr == nil {
				loc = baseURL.ResolveReference(ref).String()
			}
		}
		return loc, nil
	}
	return "", errors.New("云盘续传会话创建失败")
}

func (d *cloudDriver) putGoogleResumableChunk(ctx context.Context, sessionURL, mime string, chunk []byte, start, total int64) (status int, rangeHeader, etag string, err error) {
	var contentRange string
	if len(chunk) == 0 {
		contentRange = fmt.Sprintf("bytes */%d", total)
	} else {
		end := start + int64(len(chunk)) - 1
		if total >= 0 {
			contentRange = fmt.Sprintf("bytes %d-%d/%d", start, end, total)
		} else {
			contentRange = fmt.Sprintf("bytes %d-%d/*", start, end)
		}
	}
	var rejected string
	for attempt := 0; attempt < googleMaxRetryAttempts; attempt++ {
		tok, tokErr := d.token(ctx, rejected)
		if tokErr != nil {
			return 0, "", "", tokErr
		}
		var body io.Reader
		if len(chunk) > 0 {
			body = bytes.NewReader(chunk)
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPut, sessionURL, body)
		if reqErr != nil {
			return 0, "", "", errors.New("云盘续传地址无效")
		}
		req.ContentLength = int64(len(chunk))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", mime)
		req.Header.Set("Content-Range", contentRange)

		resp, doErr := d.client.Do(req)
		if doErr != nil {
			if attempt+1 < googleMaxRetryAttempts && ctx.Err() == nil {
				if sleepErr := sleepWithContext(ctx, googleRetryBaseDelay<<attempt); sleepErr != nil {
					return 0, "", "", sleepErr
				}
				continue
			}
			return 0, "", "", errors.New("云盘续传请求失败")
		}
		code := resp.StatusCode
		rHdr := resp.Header.Get("Range")
		eHdr := resp.Header.Get("ETag")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()

		if code == http.StatusUnauthorized && rejected == "" {
			rejected = tok
			continue
		}
		if isRetryableGoogleStatus(code) && attempt+1 < googleMaxRetryAttempts {
			if sleepErr := sleepWithContext(ctx, googleRetryBaseDelay<<attempt); sleepErr != nil {
				return 0, "", "", sleepErr
			}
			continue
		}
		return code, rHdr, eHdr, nil
	}
	return 0, "", "", errors.New("云盘分片上传重试耗尽")
}

func (d *cloudDriver) googleDriveResumableUpload(ctx context.Context, full, parent, name, mime string, body io.Reader, size int64) (int64, string, error) {
	sessionURL, err := d.startGoogleResumableSession(ctx, parent, name, mime, size)
	if err == cloudStatus(404) && d.reg != nil {
		// Cached parent folder may have been deleted remotely; refresh folder hierarchy once.
		d.reg.clearPolicyFolders(d.cacheScope())
		parent, err = d.locate(ctx, full, true)
		if err != nil {
			return 0, "", err
		}
		sessionURL, err = d.startGoogleResumableSession(ctx, parent, name, mime, size)
	}
	if err != nil {
		return 0, "", err
	}

	buf := make([]byte, googleResumableChunkSize)
	var offset int64
	var etag string
	for {
		n, readErr := io.ReadFull(body, buf)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return 0, "", readErr
		}
		if n == 0 {
			if size >= 0 && offset != size {
				return 0, "", errors.New("云盘上传内容长度不匹配")
			}
			// Finalize empty file or unknown-size stream whose previous chunk ended on an exact chunk boundary.
			code, _, eHdr, putErr := d.putGoogleResumableChunk(ctx, sessionURL, mime, nil, offset, offset)
			if putErr != nil {
				return 0, "", putErr
			}
			if code != http.StatusOK && code != http.StatusCreated {
				return 0, "", cloudStatus(code)
			}
			etag = eHdr
			return offset, etag, nil
		}

		isLast := readErr == io.ErrUnexpectedEOF || (size >= 0 && offset+int64(n) >= size)
		total := size
		if size < 0 && isLast {
			total = offset + int64(n)
		}

		chunk := buf[:n]
		chunkStart := offset
		for len(chunk) > 0 {
			code, rangeHdr, eHdr, putErr := d.putGoogleResumableChunk(ctx, sessionURL, mime, chunk, chunkStart, total)
			if putErr != nil {
				return 0, "", putErr
			}
			switch code {
			case http.StatusOK, http.StatusCreated:
				offset = chunkStart + int64(len(chunk))
				etag = eHdr
				return offset, etag, nil
			case http.StatusPermanentRedirect: // 308 Resume Incomplete
				nextOffset := chunkStart + int64(len(chunk))
				if end, ok := parseGoogleRangeEnd(rangeHdr); ok && end+1 > chunkStart && end+1 < nextOffset {
					advance := (end + 1) - chunkStart
					chunk = chunk[advance:]
					chunkStart = end + 1
					continue
				}
				offset = nextOffset
				chunk = nil
			default:
				return 0, "", cloudStatus(code)
			}
		}
		if isLast {
			return offset, etag, nil
		}
	}
}

// The Dropbox RPC header requires non-ASCII paths to be JSON escaped.
func dropboxHeader(v any) string {
	data, _ := json.Marshal(v)
	var out strings.Builder
	for _, r := range utf16.Encode([]rune(string(data))) {
		if r >= 127 {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.WriteByte(byte(r))
		}
	}
	return out.String()
}

func (d *cloudDriver) dropboxUpload(ctx context.Context, body io.Reader, size int64, commit map[string]any) error {
	const chunk = 8 << 20
	var session struct {
		ID string `json:"session_id"`
	}
	for offset := int64(0); offset < size; {
		n := min(int64(chunk), size-offset)
		op := "start"
		params := map[string]any{}
		if offset != 0 {
			op = "append_v2"
			params["cursor"] = map[string]any{"session_id": session.ID, "offset": offset}
			if n == size-offset {
				op = "finish"
				params["commit"] = commit
			}
		}
		headers := http.Header{"Content-Type": {"application/octet-stream"}}
		headers.Set("Dropbox-API-Arg", dropboxHeader(params))
		res, e := d.request(ctx, "POST", d.upload+"/files/upload_session/"+op, headers, io.LimitReader(body, n), n, true)
		if e != nil {
			return e
		}
		if offset == 0 {
			e = json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&session)
		}
		res.Body.Close()
		if e != nil || session.ID == "" {
			return errors.New("Dropbox 上传会话无效")
		}
		offset += n
	}
	return nil
}
