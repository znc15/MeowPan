package jobs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
)

type offlineEngine struct {
	cfg    *config.Config
	store  *files.Service
	client *http.Client
}

func (r *Runner) ConfigureOffline(c *config.Config, f *files.Service, transport http.RoundTripper) {
	if transport == nil {
		transport = &http.Transport{DialContext: publicDial, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 20 * time.Second, IdleConnTimeout: 30 * time.Second, DisableCompression: true}
	}
	r.offline = &offlineEngine{c, f, &http.Client{Timeout: 2 * time.Hour, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 || !webURL(req.URL) {
			return errors.New("重定向无效")
		}
		return nil
	}}}
	r.RegisterHandler("offline_download", r.download)
}

func webURL(u *url.URL) bool {
	return (u.Scheme == "https" || u.Scheme == "http") && u.User == nil && u.Hostname() != ""
}

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.Zone() != "" {
		return false
	}
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "168.63.129.16/32", "64:ff9b::/96", "2002::/16", "2001::/32"} {
		if netip.MustParsePrefix(s).Contains(ip) {
			return false
		}
	}
	return true
}

// Resolve and dial the same checked IP, including on each redirect. No ambient proxy.
func publicDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil || len(ips) == 0 {
		return nil, errors.New("域名解析失败")
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, errors.New("禁止访问内网地址")
		}
	}
	for _, ip := range ips {
		var d net.Dialer
		c, e := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if e == nil {
			return c, nil
		}
	}
	return nil, errors.New("连接失败")
}

func (r *Runner) offlineSettings(ctx context.Context, uid string) (db.SiteSettings, error) {
	if r.offline == nil {
		return db.SiteSettings{}, errors.New("下载服务未启用")
	}
	if e := r.db.ExpireBenefits(ctx, uid); e != nil {
		return db.SiteSettings{}, e
	}
	st, e := db.Settings(ctx, r.db, r.offline.cfg)
	var allowed bool
	if e != nil || !st.OfflineEnabled || r.db.QueryRow(ctx, "SELECT g.allow_remote_download FROM groups g JOIN users u ON g.id=u.group_id WHERE u.id=? AND u.status='active'", uid).Scan(&allowed) != nil || !allowed {
		return st, domain.NewAPIError(403, domain.CodePermissionDenied, "离线下载未启用", false)
	}
	return st, nil
}

type offlineRequest struct {
	URL      string `json:"url"`
	Torrent  string `json:"torrent_base64"`
	Filename string `json:"filename"`
	Parent   string `json:"parent_id"`
	Policy   string `json:"policy_id"`
	Node     string `json:"node_id"`
	Mode     string `json:"mode"`
}

func (r *Runner) destination(ctx context.Context, uid, parent, policy string) error {
	var check int
	if parent != "" && parent != "root" {
		if e := r.db.QueryRow(ctx, "SELECT 1 FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL", parent, uid).Scan(&check); e != nil {
			return invalidOffline("目标文件夹不可用")
		}
	}
	if policy != "" {
		if e := r.db.QueryRow(ctx, "SELECT 1"+storage.PolicyGrantSQL+" AND p.id=?", uid, policy).Scan(&check); e != nil {
			return invalidOffline("目标存储策略不可用")
		}
	}
	return nil
}

func (r *Runner) createOffline(req *http.Request) (any, error) {
	ctx := req.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	st, e := r.offlineSettings(ctx, uid)
	if e != nil {
		return nil, e
	}
	var in offlineRequest
	if ae := httpwrap.DecodeJSON(req, &in); ae != nil {
		return nil, ae
	}
	if in.Mode != "" && in.Mode != "drive" && in.Mode != "node" {
		return nil, invalidOffline("请选择有效的保存位置")
	}
	in.Filename = strings.TrimSpace(in.Filename)
	raw, source, mode := in.URL, "http", "drive"
	if in.Torrent != "" {
		data, err := base64.StdEncoding.DecodeString(in.Torrent)
		if in.URL != "" || err != nil || len(data) < 2 || len(data) > 1<<20 || data[0] != 'd' || data[len(data)-1] != 'e' {
			return nil, invalidOffline("请选择 1 MiB 以内的种子文件")
		}
		raw, source = in.Torrent, "torrent"
		if in.Filename == "" {
			in.Filename = "种子下载"
		}
	} else {
		u, err := url.Parse(in.URL)
		if err != nil || len(in.URL) > 8192 || strings.ContainsAny(raw, "\r\n") {
			return nil, invalidOffline("下载链接无效")
		}
		switch {
		case webURL(u):
			if in.Node != "" || in.Mode == "node" {
				return nil, invalidOffline("HTTP 下载请使用本站节点")
			}
			if in.Filename == "" {
				in.Filename = path.Base(u.Path)
				if in.Filename == "." || in.Filename == "/" {
					in.Filename = "download"
				}
			}
		case strings.HasPrefix(raw, "magnet:?") && strings.HasPrefix(u.Query().Get("xt"), "urn:bt"):
			source = "magnet"
			if in.Filename == "" {
				in.Filename = "磁力下载"
			}
		default:
			return nil, invalidOffline("请填写有效的 HTTP、HTTPS 或磁力链接")
		}
	}
	if in.Filename == "" || len(in.Filename) > 255 || strings.ContainsAny(in.Filename, "/\\:\x00\r\n") || in.Filename == "." || in.Filename == ".." {
		return nil, invalidOffline("文件名无效")
	}
	preferredName := ""
	if source != "http" {
		list, _, err := r.allowedNodes(ctx, uid, st)
		if err != nil {
			return nil, err
		}
		if in.Node != "" {
			index := slices.IndexFunc(list, func(n taskNode) bool { return n.ID == in.Node })
			if index < 0 {
				return nil, nodeDenied()
			}
			mode = list[index].mode()
			if in.Mode != "" && in.Mode != mode {
				return nil, invalidOffline("节点保存位置已变更，请刷新节点")
			}
			preferredName = list[index].Name
		} else {
			// Older clients leave mode unset and prefer importing to the drive.
			mode = in.Mode
			if mode == "" {
				mode = "node"
				if slices.ContainsFunc(list, func(n taskNode) bool { return n.mode() == "drive" }) {
					mode = "drive"
				}
			}
			if !slices.ContainsFunc(list, func(n taskNode) bool { return n.mode() == mode }) {
				return nil, nodeDenied()
			}
		}
	}
	if mode == "drive" {
		if e = r.destination(ctx, uid, in.Parent, in.Policy); e != nil {
			return nil, e
		}
	}
	enc, e := r.offline.cfg.Seal(raw, "offline:"+uid)
	if e != nil {
		return nil, e
	}
	payload := map[string]any{"filename": in.Filename, "parent_id": in.Parent, "policy_id": in.Policy, "node_id": in.Node, "source": source, "mode": mode}
	if preferredName != "" {
		payload["preferred_name"] = preferredName
	}
	var id string
	if source == "torrent" {
		// Keep binary payloads out of job lists, SSE snapshots and the outbox.
		e = r.db.WithTx(ctx, func(tx *db.Tx) error {
			var err error
			id, err = EnqueueTx(ctx, tx, uid, "offline_download", payload, httpwrap.RequestID(ctx))
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "INSERT INTO offline_seeds(job_id,sealed_torrent) VALUES(?,?)", id, enc)
			return err
		})
		if e == nil {
			r.NotifyChange(ctx, id, false)
		}
	} else {
		payload["signed_url"] = enc
		id, e = r.Enqueue(ctx, uid, "offline_download", payload, httpwrap.RequestID(ctx))
	}
	if e != nil {
		return nil, e
	}
	j, e := r.loadJobRow(ctx, id)
	if e != nil {
		return nil, e
	}
	return j.toDTO(), nil
}

func (r *Runner) download(ctx context.Context, p map[string]any) error {
	id := ctx.Value(ctxKeyJobID).(string)
	j, e := r.loadJobRow(ctx, id)
	if e != nil || j.Status != "running" || j.Attempt != ctx.Value(ctxKeyAttempt) {
		return errors.New("任务读取失败")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		tick := time.NewTicker(min(3*time.Second, r.leaseDuration()/3))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if db.Changed(r.db.Exec(ctx, "UPDATE jobs SET lease_until=? WHERE id=? AND status='running' AND attempt=?", time.Now().UTC().Add(r.leaseDuration()).Format(time.RFC3339Nano), id, j.Attempt)) != nil {
					stop()
					return
				}
			}
		}
	}()
	if err := UpdateProgress(ctx, "parse", 1); err != nil {
		return errors.New("任务已取消")
	}
	st, e := r.offlineSettings(ctx, j.UserID)
	if e != nil {
		return errors.New("离线下载未启用")
	}
	sealed, _ := p["signed_url"].(string)
	if p["source"] == "torrent" {
		if e = r.db.QueryRow(ctx, "SELECT sealed_torrent FROM offline_seeds WHERE job_id=?", id).Scan(&sealed); e != nil {
			return errors.New("无法读取种子文件")
		}
	}
	raw, e := r.offline.cfg.OpenSecret(sealed, "offline:"+j.UserID)
	if e != nil {
		return errors.New("下载链接已失效")
	}
	list, speed, e := r.allowedNodes(ctx, j.UserID, st)
	if e != nil {
		return errors.New("用户组下载权限已变更")
	}
	if p["mode"] != "node" {
		if e = r.destination(ctx, j.UserID, p["parent_id"].(string), p["policy_id"].(string)); e != nil {
			return errors.New("目标目录或存储策略不可用")
		}
	}
	if strings.HasPrefix(raw, "magnet:?") || p["source"] == "torrent" {
		return r.bitTorrent(ctx, j, p, raw, list, st.OfflineMaxSize)
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil || !webURL(req.URL) {
		return errors.New("下载地址无效")
	}
	resp, e := r.offline.client.Do(req)
	if e != nil {
		return errors.New("连接失败，请检查公网地址、重定向或网络限制")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("源站返回 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > st.OfflineMaxSize {
		return errors.New("超过离线下载大小上限")
	}
	execution := OfflineExecution{ExecutorName: "本站", ExecutorID: "local", Mode: "drive"}
	execution.bytes(0, resp.ContentLength)
	if e = updateProgress(ctx, "fetch", 5, &execution); e != nil {
		return e
	}
	last, lastUpdate := 5, time.Now()
	in := files.StreamWrite{User: j.UserID, Source: "offline", Policy: p["policy_id"].(string), Parent: p["parent_id"].(string), Name: p["filename"].(string), Mime: resp.Header.Get("Content-Type"), Max: st.OfflineMaxSize, Size: resp.ContentLength}
	in.Progress = func(stage string, n int64) error {
		v, total := 95, n
		switch stage {
		case "fetch":
			total = in.Size
			v = 5
			if total > 0 {
				v += int(80 * float64(n) / float64(total))
			}
			// Unknown-length streams have a byte counter, not an invented percentage.
			elapsed := time.Since(lastUpdate)
			if elapsed < 500*time.Millisecond || v == last && elapsed < 5*time.Second {
				return nil
			}
		case "verify":
			v = 90
			if in.Size >= 0 {
				total = in.Size
			}
		}
		execution.bytes(n, total)
		last, lastUpdate = v, time.Now()
		return updateProgress(ctx, stage, v, &execution)
	}
	in.Finish = func(tx *db.Tx, node string) error {
		execution.Node = node
		result, _ := json.Marshal(execution)
		return db.Changed(tx.Exec(ctx, "UPDATE jobs SET result_json=?,status='succeeded',stage='completed',progress=100,lease_until=NULL,updated_at=? WHERE id=? AND status='running' AND attempt=?", string(result), domain.NowUTC(), id, j.Attempt))
	}
	var body io.Reader = resp.Body
	if speed > 0 {
		body = &pacedReader{ctx: ctx, reader: body, rate: speed * 125, start: time.Now()}
	}
	_, e = r.offline.store.StoreStream(ctx, in, body)
	if e != nil {
		var ae *domain.APIError
		if errors.As(e, &ae) {
			return errors.New(ae.Message)
		}
		return errors.New("离线文件保存失败")
	}
	r.broadcastJob(ctx, id)
	return nil
}

type pacedReader struct {
	ctx        context.Context
	reader     io.Reader
	rate, read int64
	start      time.Time
}

func (p *pacedReader) Read(b []byte) (int, error) {
	n, e := p.reader.Read(b[:min(int64(len(b)), p.rate)])
	p.read += int64(n)
	if delay := time.Duration(float64(p.read)/float64(p.rate)*float64(time.Second)) - time.Since(p.start); delay > 0 {
		select {
		case <-p.ctx.Done():
			return 0, p.ctx.Err()
		case <-time.After(delay):
		}
	}
	return n, e
}
