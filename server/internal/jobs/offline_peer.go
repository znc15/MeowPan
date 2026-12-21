package jobs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type btPeer struct {
	n        taskNode
	client   http.Client
	loggedIn bool
}

type remoteFile struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Completed int64  `json:"completed,omitempty"`
}

type remoteStatus struct {
	ID                    string
	Done, Paused, Stopped bool
	Total, Completed      int64
	DownloadSpeed         int64
	UploadSpeed           int64
	Connections           int
	NumSeeders            int
	ErrorCode             string
	ErrorMessage          string
	MetaGIDs              []string
	Files                 []remoteFile
}

var (
	errNoTask    = errors.New("节点未找到该下载，请检查重复种子或节点记录")
	errAria      = errors.New("Aria2 调用失败，请检查 RPC 地址与密钥")
	errQB        = errors.New("qBittorrent 调用失败，请检查 Web API 与授权")
	errOwnership = errors.New("下载目录与任务目录不一致，已停止转存")
)

func newPeer(n taskNode) *btPeer {
	jar, _ := cookiejar.New(nil)
	return &btPeer{n: n, client: http.Client{Jar: jar, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (p *btPeer) probe(ctx context.Context) error {
	if p.n.Engine == "aria2" {
		var v struct{ Version string }
		if e := p.rpc(ctx, "getVersion", &v); e != nil || v.Version == "" {
			return errAria
		}
		return nil
	}
	b, e := p.qb(ctx, "app/version", "", nil)
	if e != nil {
		return e
	}
	if !strings.HasPrefix(strings.TrimSpace(string(b)), "v") {
		return errQB
	}
	return nil
}

func (p *btPeer) rpc(ctx context.Context, method string, out any, args ...any) error {
	if p.n.secret != "" {
		args = append([]any{"token:" + p.n.secret}, args...)
	}
	if args == nil {
		args = []any{}
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "mp", "method": "aria2." + method, "params": args})
	req, e := http.NewRequestWithContext(ctx, "POST", p.n.Endpoint, bytes.NewReader(body))
	if e != nil {
		return errAria
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := p.client.Do(req)
	if e != nil {
		return errors.New("无法连接 Aria2 节点")
	}
	defer res.Body.Close()
	var msg struct {
		Result json.RawMessage
		Error  *struct{ Message string }
	}
	if json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&msg) != nil {
		return errAria
	}
	if msg.Error != nil {
		if strings.Contains(strings.ToLower(msg.Error.Message), "not found") &&
			(method == "tellStatus" || method == "forceRemove" || method == "removeDownloadResult") {
			return errNoTask
		}
		return errAria
	}
	if res.StatusCode != 200 || json.Unmarshal(msg.Result, out) != nil {
		return errAria
	}
	return nil
}

var errQBMethod = errors.New("qBittorrent 接口版本不匹配")

func (p *btPeer) qb(ctx context.Context, route, content string, body io.Reader) ([]byte, error) {
	if !p.loggedIn && p.n.Username != "" && route != "auth/login" {
		b, e := p.qbForm(ctx, "auth/login", url.Values{"username": {p.n.Username}, "password": {p.n.secret}})
		if e != nil || strings.TrimSpace(string(b)) != "Ok." {
			return nil, errors.New("qBittorrent 登录失败，请检查账号和密码")
		}
		p.loggedIn = true
	}
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, e := http.NewRequestWithContext(ctx, method, p.n.Endpoint+"/api/v2/"+route, body)
	if e != nil {
		return nil, errQB
	}
	req.Header.Set("Referer", p.n.Endpoint+"/")
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	resp, e := p.client.Do(req)
	if e != nil {
		return nil, errors.New("无法连接 qBittorrent 节点")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, errQBMethod
	}
	if resp.StatusCode != 200 {
		return nil, errQB
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if e != nil || strings.TrimSpace(string(b)) == "Fails." {
		return nil, errQB
	}
	return b, nil
}

func (p *btPeer) qbForm(ctx context.Context, route string, form url.Values) ([]byte, error) {
	return p.qb(ctx, route, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
}

func (p *btPeer) dir(run string) string {
	if p.n.RemoteDir == "" {
		return ""
	}
	return path.Join(p.n.RemoteDir, run)
}

func (p *btPeer) add(ctx context.Context, run, raw string, torrent bool) (string, error) {
	if p.n.Engine == "aria2" {
		opts := map[string]string{"seed-time": "0", "gid": ariaID(run)}
		if dir := p.dir(run); dir != "" {
			opts["dir"] = dir
		}
		if p.n.Speed > 0 {
			opts["max-download-limit"] = strconv.FormatInt(p.n.Speed*125, 10)
		}
		var gid string
		var e error
		if torrent {
			e = p.rpc(ctx, "addTorrent", &gid, raw, []string{}, opts)
		} else {
			e = p.rpc(ctx, "addUri", &gid, []string{raw}, opts)
		}
		if e != nil {
			return "", e
		}
		if gid == "" {
			return "", errAria
		}
		return gid, nil
	}
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	fields := map[string]string{"tags": run, "savepath": p.dir(run), "autoTMM": "false", "useDownloadPath": "false", "paused": "false", "stopped": "false"}
	if p.n.Speed > 0 {
		fields["dlLimit"] = strconv.FormatInt(p.n.Speed*125, 10)
	}
	if torrent {
		data, e := base64.StdEncoding.DecodeString(raw)
		if e != nil {
			return "", errors.New("种子文件不可读")
		}
		part, e := form.CreateFormFile("torrents", "download.torrent")
		if e != nil {
			return "", e
		}
		_, _ = part.Write(data)
	} else {
		fields["urls"] = raw
	}
	for k, v := range fields {
		_ = form.WriteField(k, v)
	}
	_ = form.Close()
	_, e := p.qb(ctx, "torrents/add", form.FormDataContentType(), &buf)
	return run, e
}

// The remote handle exists before submission, including if a worker exits
// between the RPC response and the next database write.
func ariaID(run string) string {
	return strings.ReplaceAll(strings.TrimPrefix(run, "mp-"), "-", "")[:16]
}

func (p *btPeer) status(ctx context.Context, run, id string) (remoteStatus, error) {
	if p.n.Engine == "qbittorrent" {
		return p.qbStatus(ctx, run)
	}
	if id == "" {
		id = ariaID(run)
	}
	var metaGIDs []string
	visited := map[string]bool{}
	for {
		if visited[id] {
			return remoteStatus{}, errAria
		}
		visited[id] = true
		var v struct {
			Status          string   `json:"status"`
			TotalLength     string   `json:"totalLength"`
			CompletedLength string   `json:"completedLength"`
			DownloadSpeed   string   `json:"downloadSpeed"`
			UploadSpeed     string   `json:"uploadSpeed"`
			Connections     string   `json:"connections"`
			NumSeeders      string   `json:"numSeeders"`
			ErrorCode       string   `json:"errorCode"`
			ErrorMessage    string   `json:"errorMessage"`
			FollowedBy      []string `json:"followedBy"`
			Files           []struct {
				Path            string `json:"path"`
				Length          string `json:"length"`
				CompletedLength string `json:"completedLength"`
				Selected        string `json:"selected"`
			} `json:"files"`
		}
		if e := p.rpc(ctx, "tellStatus", &v, id, []string{
			"status", "totalLength", "completedLength",
			"downloadSpeed", "uploadSpeed", "connections", "numSeeders",
			"errorCode", "errorMessage", "followedBy", "files",
		}); e != nil {
			return remoteStatus{}, e
		}
		if len(v.FollowedBy) > 0 && v.FollowedBy[0] != "" && v.FollowedBy[0] != id {
			metaGIDs = append(metaGIDs, id)
			id = v.FollowedBy[0]
			continue
		}
		s := remoteStatus{
			ID:           id,
			Paused:       v.Status == "paused",
			Done:         v.Status == "complete",
			Stopped:      v.Status == "error" || v.Status == "removed",
			ErrorCode:    v.ErrorCode,
			ErrorMessage: v.ErrorMessage,
			MetaGIDs:     metaGIDs,
		}
		if !s.Done && !s.Stopped && !s.Paused && v.Status != "waiting" && v.Status != "active" {
			return s, errAria
		}
		s.Total, _ = strconv.ParseInt(v.TotalLength, 10, 64)
		s.Completed, _ = strconv.ParseInt(v.CompletedLength, 10, 64)
		s.DownloadSpeed, _ = strconv.ParseInt(v.DownloadSpeed, 10, 64)
		s.UploadSpeed, _ = strconv.ParseInt(v.UploadSpeed, 10, 64)
		s.Connections, _ = strconv.Atoi(v.Connections)
		s.NumSeeders, _ = strconv.Atoi(v.NumSeeders)
		prefix := ""
		if d := p.dir(run); d != "" {
			prefix = d + "/"
		}
		if s.Done && p.n.Mount != "" {
			for _, f := range v.Files {
				if f.Selected == "false" {
					continue
				}
				name := strings.ReplaceAll(f.Path, "\\", "/")
				if !strings.HasPrefix(name, prefix) {
					return s, errOwnership
				}
				size, e := strconv.ParseInt(f.Length, 10, 64)
				if e != nil {
					return s, errAria
				}
				comp, _ := strconv.ParseInt(f.CompletedLength, 10, 64)
				if comp == 0 && s.Done {
					comp = size
				}
				s.Files = append(s.Files, remoteFile{Name: strings.TrimPrefix(name, prefix), Size: size, Completed: comp})
			}
		} else {
			for _, f := range v.Files {
				if f.Selected == "false" || strings.TrimSpace(f.Path) == "" {
					continue
				}
				name := strings.ReplaceAll(f.Path, "\\", "/")
				if prefix != "" && strings.HasPrefix(name, prefix) {
					name = strings.TrimPrefix(name, prefix)
				} else {
					name = path.Base(name)
				}
				size, _ := strconv.ParseInt(f.Length, 10, 64)
				comp, _ := strconv.ParseInt(f.CompletedLength, 10, 64)
				s.Files = append(s.Files, remoteFile{Name: name, Size: size, Completed: comp})
			}
		}
		return s, nil
	}
}

func (p *btPeer) qbStatus(ctx context.Context, run string) (remoteStatus, error) {
	var s remoteStatus
	b, e := p.qb(ctx, "torrents/info?tag="+url.QueryEscape(run), "", nil)
	if e != nil {
		return s, e
	}
	var list []struct {
		Hash, State, Tags string
		SavePath          string `json:"save_path"`
		Total             int64  `json:"total_size"`
		Size              int64
		Completed         int64
		Progress          float64
		DLSpeed           int64 `json:"dlspeed"`
		UPSpeed           int64 `json:"upspeed"`
		NumLeechs         int   `json:"num_leechs"`
		NumSeeds          int   `json:"num_seeds"`
		NumComplete       int   `json:"num_complete"`
	}
	if json.Unmarshal(b, &list) != nil {
		return s, errQB
	}
	if len(list) == 0 {
		return s, errNoTask
	}
	v := list[0]
	if len(list) != 1 || v.Hash == "" || v.Hash == "all" || strings.Contains(v.Hash, "|") || path.Clean(strings.ReplaceAll(v.SavePath, "\\", "/")) != p.dir(run) {
		return s, errOwnership
	}
	tagged := false
	for _, tag := range strings.Split(v.Tags, ",") {
		if strings.TrimSpace(tag) == run {
			tagged = true
		}
	}
	if !tagged {
		return s, errOwnership
	}
	s.ID = v.Hash
	s.Total = max(v.Total, v.Size)
	s.Completed = v.Completed
	s.DownloadSpeed = v.DLSpeed
	s.UploadSpeed = v.UPSpeed
	s.Connections = v.NumLeechs + v.NumSeeds
	if v.NumSeeds > 0 {
		s.NumSeeders = v.NumSeeds
	} else {
		s.NumSeeders = v.NumComplete
	}
	s.Paused = strings.HasPrefix(v.State, "paused") || strings.HasPrefix(v.State, "stopped")
	s.Stopped = v.State == "error" || v.State == "missingFiles" || v.State == "unknown"
	s.Done = !s.Stopped && v.Progress >= 1 && v.State != "moving" && !strings.HasPrefix(v.State, "checking")
	return s, nil
}

func (p *btPeer) qbFiles(ctx context.Context, id string) ([]remoteFile, error) {
	b, e := p.qb(ctx, "torrents/files?hash="+url.QueryEscape(id), "", nil)
	if e != nil {
		return nil, e
	}
	var list []remoteFile
	if json.Unmarshal(b, &list) != nil {
		return nil, errQB
	}
	return list, nil
}

func (p *btPeer) ariaRemoveGID(ctx context.Context, gid string) error {
	gid = strings.TrimSpace(gid)
	if gid == "" {
		return nil
	}
	var result string
	errForce := p.rpc(ctx, "forceRemove", &result, gid)
	// Always follow forceRemove with removeDownloadResult so removed/completed/errored
	// GIDs do not remain stuck in Aria2's stopped queue.
	errResult := p.rpc(ctx, "removeDownloadResult", &result, gid)
	if errResult == nil || errors.Is(errResult, errNoTask) {
		return nil
	}
	if errForce == nil {
		return errResult
	}
	return errResult
}

func (p *btPeer) removeAriaAll(ctx context.Context, gids ...string) error {
	seen := make(map[string]struct{}, len(gids))
	var firstErr error
	for _, gid := range gids {
		gid = strings.TrimSpace(gid)
		if gid == "" {
			continue
		}
		if _, dup := seen[gid]; dup {
			continue
		}
		seen[gid] = struct{}{}
		if err := p.ariaRemoveGID(ctx, gid); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (p *btPeer) control(ctx context.Context, id, action string) error {
	if p.n.Engine == "aria2" {
		if action == "remove" {
			return p.ariaRemoveGID(ctx, id)
		}
		var result string
		return p.rpc(ctx, map[string]string{"pause": "forcePause", "resume": "unpause"}[action], &result, id)
	}
	values := url.Values{"hashes": {id}}
	method := map[string]string{"pause": "stop", "resume": "start", "remove": "delete"}[action]
	if action == "remove" {
		values.Set("deleteFiles", "false")
	}
	_, e := p.qbForm(ctx, "torrents/"+method, values)
	if errors.Is(e, errQBMethod) && action != "remove" {
		_, e = p.qbForm(ctx, "torrents/"+action, values)
	}
	return e
}

// ---------- Aria2 management RPC ----------

// ariaTaskKeys is the field list requested for every task projection so one
// shape maps to both the job executor and the admin panel.
var ariaTaskKeys = []string{"gid", "status", "totalLength", "completedLength", "uploadLength",
	"downloadSpeed", "uploadSpeed", "connections", "numSeeders", "errorCode", "errorMessage", "dir", "infoHash", "files", "bittorrent"}

// ariaTask is the admin panel projection. Aria2 already reports byte counts as
// decimal strings, so they pass through unchanged.
type ariaTask struct {
	GID       string `json:"gid"`
	Status    string `json:"status"`
	Name      string `json:"name"`
	Total     string `json:"total_length"`
	Completed string `json:"completed_length"`
	Uploaded  string `json:"upload_length"`
	DownSpeed string `json:"download_speed"`
	UpSpeed   string `json:"upload_speed"`
	Conn      int    `json:"connections"`
	Seeders   int    `json:"num_seeders"`
	ErrorCode string `json:"error_code"`
	ErrorMsg  string `json:"error_message"`
	Dir       string `json:"dir"`
	InfoHash  string `json:"info_hash"`
}

// ariaRawTask is the JSON-RPC wire shape: every numeric field arrives as a string.
type ariaRawTask struct {
	GID           string `json:"gid"`
	Status        string `json:"status"`
	TotalLength   string `json:"totalLength"`
	Completed     string `json:"completedLength"`
	UploadLength  string `json:"uploadLength"`
	DownloadSpeed string `json:"downloadSpeed"`
	UploadSpeed   string `json:"uploadSpeed"`
	Connections   string `json:"connections"`
	NumSeeders    string `json:"numSeeders"`
	ErrorCode     string `json:"errorCode"`
	ErrorMessage  string `json:"errorMessage"`
	Dir           string `json:"dir"`
	InfoHash      string `json:"infoHash"`
	Files         []struct {
		Path string                 `json:"path"`
		URIs []struct{ URI string } `json:"uris"`
	} `json:"files"`
	BitTorrent *struct {
		Info *struct{ Name string } `json:"info"`
	} `json:"bittorrent"`
}

func (t ariaRawTask) task() ariaTask {
	out := ariaTask{GID: t.GID, Status: t.Status, ErrorCode: t.ErrorCode, ErrorMsg: t.ErrorMessage,
		Dir: t.Dir, InfoHash: t.InfoHash,
		Total: orZero(t.TotalLength), Completed: orZero(t.Completed), Uploaded: orZero(t.UploadLength),
		DownSpeed: orZero(t.DownloadSpeed), UpSpeed: orZero(t.UploadSpeed)}
	out.Conn, _ = strconv.Atoi(t.Connections)
	out.Seeders, _ = strconv.Atoi(t.NumSeeders)
	if t.BitTorrent != nil && t.BitTorrent.Info != nil {
		out.Name = t.BitTorrent.Info.Name
	}
	if out.Name == "" {
		for _, f := range t.Files {
			if f.Path != "" {
				out.Name = path.Base(strings.ReplaceAll(f.Path, "\\", "/"))
				break
			}
		}
	}
	if out.Name == "" && len(t.Files) > 0 && len(t.Files[0].URIs) > 0 {
		out.Name = t.Files[0].URIs[0].URI
	}
	if out.Name == "" {
		out.Name = out.GID
	}
	return out
}

func (p *btPeer) ariaTasks(ctx context.Context, method string) ([]ariaTask, error) {
	var raw []ariaRawTask
	// tellWaiting/tellStopped need an offset and a count before the key list.
	args := []any{ariaTaskKeys}
	if method == "tellWaiting" || method == "tellStopped" {
		args = []any{0, 200, ariaTaskKeys}
	}
	if e := p.rpc(ctx, method, &raw, args...); e != nil {
		return nil, e
	}
	out := make([]ariaTask, len(raw))
	for i := range raw {
		out[i] = raw[i].task()
	}
	return out, nil
}

func orZero(value string) string {
	if value == "" {
		return "0"
	}
	return value
}

type ariaGlobalStat struct {
	DownSpeed  int64
	UpSpeed    int64
	NumActive  int
	NumWaiting int
	NumStopped int
	NumTotal   int
}

func (p *btPeer) ariaStat(ctx context.Context) (ariaGlobalStat, error) {
	var raw struct {
		DownloadSpeed   string `json:"downloadSpeed"`
		UploadSpeed     string `json:"uploadSpeed"`
		NumActive       string `json:"numActive"`
		NumWaiting      string `json:"numWaiting"`
		NumStopped      string `json:"numStopped"`
		NumStoppedTotal string `json:"numStoppedTotal"`
	}
	if e := p.rpc(ctx, "getGlobalStat", &raw); e != nil {
		return ariaGlobalStat{}, e
	}
	out := ariaGlobalStat{}
	out.DownSpeed, _ = strconv.ParseInt(raw.DownloadSpeed, 10, 64)
	out.UpSpeed, _ = strconv.ParseInt(raw.UploadSpeed, 10, 64)
	out.NumActive, _ = strconv.Atoi(raw.NumActive)
	out.NumWaiting, _ = strconv.Atoi(raw.NumWaiting)
	out.NumStopped, _ = strconv.Atoi(raw.NumStopped)
	out.NumTotal, _ = strconv.Atoi(raw.NumStoppedTotal)
	return out, nil
}

func (p *btPeer) ariaVersion(ctx context.Context) (string, []string, error) {
	var raw struct {
		Version         string   `json:"version"`
		EnabledFeatures []string `json:"enabledFeatures"`
	}
	if e := p.rpc(ctx, "getVersion", &raw); e != nil {
		return "", nil, e
	}
	return raw.Version, raw.EnabledFeatures, nil
}

func (p *btPeer) ariaGlobalOptions(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	if e := p.rpc(ctx, "getGlobalOption", &out); e != nil {
		return nil, e
	}
	return out, nil
}

func (p *btPeer) ariaChangeGlobalOptions(ctx context.Context, options map[string]string) error {
	var ignored any
	return p.rpc(ctx, "changeGlobalOption", &ignored, options)
}

func (p *btPeer) ariaPurge(ctx context.Context) error {
	var ignored any
	return p.rpc(ctx, "purgeDownloadResult", &ignored)
}

// ariaAdd queues an HTTP(S) URI, a magnet link, or a base64 torrent.
func (p *btPeer) ariaAdd(ctx context.Context, uri, torrent, dir string, options map[string]string) (string, error) {
	opts := map[string]string{}
	for k, v := range options {
		opts[k] = v
	}
	if dir != "" {
		opts["dir"] = dir
	}
	var gid string
	var e error
	switch {
	case torrent != "":
		e = p.rpc(ctx, "addTorrent", &gid, torrent, []string{}, opts)
	case uri != "":
		e = p.rpc(ctx, "addUri", &gid, []string{uri}, opts)
	default:
		return "", errors.New("请提供下载地址或种子文件")
	}
	if e != nil {
		return "", e
	}
	if gid == "" {
		return "", errAria
	}
	return gid, nil
}

// ariaControl maps the admin actions onto aria2 methods.
func (p *btPeer) ariaControl(ctx context.Context, gid, action string) error {
	method := map[string]string{"pause": "forcePause", "unpause": "unpause", "remove": "forceRemove"}[action]
	if method == "" {
		return errors.New("下载任务操作无效")
	}
	var result string
	err := p.rpc(ctx, method, &result, gid)
	if err != nil && action == "remove" {
		// Aria2 rejects forceRemove on stopped (complete/error/removed) tasks;
		// fall back to removeDownloadResult to remove stopped download results cleanly.
		return p.rpc(ctx, "removeDownloadResult", &result, gid)
	}
	return err
}
