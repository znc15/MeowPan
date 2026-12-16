package jobs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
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

func (r *Runner) createOffline(req *http.Request) (any, error) {
	ctx := req.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	if _, e := r.offlineSettings(ctx, uid); e != nil {
		return nil, e
	}
	var in struct {
		URL, Filename string
		Parent        string `json:"parent_id"`
		Policy        string `json:"policy_id"`
	}
	if e := httpwrap.DecodeJSON(req, &in); e != nil {
		return nil, e
	}
	u, e := url.Parse(in.URL)
	if e != nil || len(in.URL) > 8192 || !webURL(u) && !(strings.HasPrefix(in.URL, "magnet:?") && strings.HasPrefix(u.Query().Get("xt"), "urn:bt")) {
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "请填写有效的 HTTP、HTTPS 或磁力链接", false)
	}
	if in.Filename == "" {
		in.Filename = path.Base(u.Path)
		if in.Filename == "." || in.Filename == "/" {
			in.Filename = "download"
		}
	}
	if strings.ContainsAny(in.Filename, "/\\\r\n") || in.Filename == ".." {
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "文件名无效", false)
	}
	enc, e := r.offline.cfg.Seal(in.URL, "offline:"+uid)
	if e != nil {
		return nil, e
	}
	id, e := r.Enqueue(ctx, uid, "offline_download", map[string]any{"signed_url": enc, "filename": in.Filename, "parent_id": in.Parent, "policy_id": in.Policy}, httpwrap.RequestID(ctx))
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
		tick := time.NewTicker(r.leaseDuration() / 3)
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
	raw, e := r.offline.cfg.OpenSecret(p["signed_url"].(string), "offline:"+j.UserID)
	if e != nil {
		return errors.New("下载链接已失效")
	}
	if strings.HasPrefix(raw, "magnet:?") {
		return r.magnet(ctx, st, raw)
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
	_ = UpdateProgress(ctx, "fetch", 5)
	last := 5
	in := files.StreamWrite{User: j.UserID, Source: "offline", Policy: p["policy_id"].(string), Parent: p["parent_id"].(string), Name: p["filename"].(string), Mime: resp.Header.Get("Content-Type"), Max: st.OfflineMaxSize, Size: resp.ContentLength}
	in.Progress = func(stage string, n int64) error {
		v := 95
		switch stage {
		case "fetch":
			v = 5 + int(80*float64(n)/float64(max(in.Size, 1)))
			if in.Size < 0 {
				v = min(84, 5+int(n>>20))
			}
		case "verify":
			v = 90
		}
		if v <= last {
			return nil
		}
		last = v
		return UpdateProgress(ctx, stage, v)
	}
	in.Finish = func(tx *db.Tx, node string) error {
		result, _ := json.Marshal(map[string]string{"node_id": node})
		return db.Changed(tx.Exec(ctx, "UPDATE jobs SET result_json=?,status='succeeded',stage='completed',progress=100,lease_until=NULL,updated_at=? WHERE id=? AND status='running' AND attempt=?", string(result), domain.NowUTC(), id, j.Attempt))
	}
	_, e = r.offline.store.StoreStream(ctx, in, resp.Body)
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

func (r *Runner) magnet(ctx context.Context, st db.SiteSettings, raw string) error {
	if !st.Aria2Enabled || st.Aria2URL == "" {
		return errors.New("请联系管理员在系统设置中配置并启用 Aria2 RPC 节点")
	}
	var enc, secret string
	e := r.db.QueryRow(ctx, "SELECT value_json FROM system_settings WHERE key='secret:aria2'").Scan(&enc)
	if e == nil {
		var s string
		if json.Unmarshal([]byte(enc), &s) != nil {
			return errors.New("节点配置错误")
		}
		secret, e = r.offline.cfg.OpenSecret(s, "aria2")
	}
	if e != nil && e != sql.ErrNoRows {
		return errors.New("节点配置读取失败")
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	rpc := func(ctx context.Context, method string, out any, args ...any) error {
		if secret != "" {
			args = append([]any{"token:" + secret}, args...)
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "mp", "method": "aria2." + method, "params": args})
		req, e := http.NewRequestWithContext(ctx, "POST", st.Aria2URL, bytes.NewReader(b))
		if e != nil {
			return errors.New("RPC 地址无效")
		}
		req.Header.Set("Content-Type", "application/json")
		res, e := client.Do(req)
		if e != nil {
			return errors.New("无法连接 Aria2 节点")
		}
		defer res.Body.Close()
		var msg struct{ Result json.RawMessage }
		if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&msg) != nil || json.Unmarshal(msg.Result, out) != nil {
			return errors.New("Aria2 RPC 调用失败，请检查节点与授权")
		}
		return nil
	}
	var gid string
	if e = rpc(ctx, "addUri", &gid, []string{raw}, map[string]string{"seed-time": "0"}); e != nil {
		return e
	}
	done := false
	defer func() {
		if !done {
			var result string
			_ = rpc(context.WithoutCancel(ctx), "forceRemove", &result, gid)
		}
	}()
	for {
		var item struct {
			Status, TotalLength, CompletedLength string
			FollowedBy                           []string
		}
		if e = rpc(ctx, "tellStatus", &item, gid, []string{"status", "totalLength", "completedLength", "followedBy"}); e != nil {
			return e
		}
		total, _ := strconv.ParseInt(item.TotalLength, 10, 64)
		n, _ := strconv.ParseInt(item.CompletedLength, 10, 64)
		if total > st.OfflineMaxSize || n > st.OfflineMaxSize {
			return errors.New("超过离线下载大小上限")
		}
		switch item.Status {
		case "complete":
			if len(item.FollowedBy) > 0 {
				gid = item.FollowedBy[0]
				continue
			}
			done = true
			return nil
		case "error", "removed":
			return errors.New("Aria2 下载失败或任务已移除")
		}
		if e := UpdateProgress(ctx, "fetch", int(99*float64(n)/float64(max(1, total)))); e != nil {
			return errors.New("任务已取消")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
