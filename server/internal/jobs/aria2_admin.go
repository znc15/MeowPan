package jobs

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// managedNodeID addresses the built-in aria2c that MeowPan starts itself.
const managedNodeID = "managed"

// aria2StatusDTO is the panel contract: byte rates travel as decimal strings
// and the managed controller state rides along so one call fills the card.
type aria2StatusDTO struct {
	NodeID          string             `json:"node_id"`
	NodeName        string             `json:"node_name"`
	Endpoint        string             `json:"endpoint"`
	Connected       bool               `json:"connected"`
	Version         string             `json:"version,omitempty"`
	EnabledFeatures []string           `json:"enabled_features,omitempty"`
	DownloadSpeed   string             `json:"download_speed_bps"`
	UploadSpeed     string             `json:"upload_speed_bps"`
	NumActive       int                `json:"num_active"`
	NumWaiting      int                `json:"num_waiting"`
	NumStopped      int                `json:"num_stopped"`
	NumStoppedTotal int                `json:"num_stopped_total"`
	Error           string             `json:"error,omitempty"`
	Managed         ManagedAria2Status `json:"managed"`
}

// aria2AdminPeer resolves the admin node id into a peer. The RPC secret is
// unlocked for this process only and never leaves it.
func (r *Runner) aria2AdminPeer(ctx context.Context, id string) (*btPeer, taskNode, error) {
	if id == managedNodeID {
		peer, err := r.ManagedAria2().Peer()
		if err != nil {
			return nil, taskNode{}, err
		}
		return peer, peer.n, nil
	}
	st, err := db.Settings(ctx, r.db, r.offline.cfg)
	if err != nil {
		return nil, taskNode{}, err
	}
	nodes, err := r.taskNodes(ctx, st)
	if err != nil {
		return nil, taskNode{}, err
	}
	for _, n := range nodes {
		if n.ID != id {
			continue
		}
		if n.Engine != "aria2" {
			return nil, taskNode{}, domain.NewAPIError(400, domain.CodeInvalidArgument, "仅 Aria2 节点提供下载管理", false)
		}
		if n.Endpoint == "" || !n.Configured {
			return nil, taskNode{}, domain.NewAPIError(400, domain.CodeInvalidArgument, "该节点尚未配置 RPC 地址与密钥", false)
		}
		if err = r.unlockNode(ctx, &n); err != nil {
			return nil, taskNode{}, err
		}
		return newPeer(n), n, nil
	}
	if id == legacyAria {
		if peer, perr := r.ManagedAria2().Peer(); perr == nil {
			return peer, peer.n, nil
		}
	}
	return nil, taskNode{}, sql.ErrNoRows
}

func (r *Runner) adminAria2Status(req *http.Request) (any, error) {
	ctx := req.Context()
	reqID := req.PathValue("node_id")
	peer, node, err := r.aria2AdminPeer(ctx, reqID)
	out := aria2StatusDTO{
		NodeID: node.ID, NodeName: node.Name, Endpoint: node.Endpoint,
		DownloadSpeed: "0", UploadSpeed: "0", Managed: r.ManagedAria2().Status(),
	}
	if out.NodeID == "" {
		out.NodeID = reqID
	}
	if out.NodeName == "" && (reqID == managedNodeID || reqID == legacyAria) {
		out.NodeName = "Built-in Aria2"
	}
	if err != nil {
		if reqID == managedNodeID {
			// Built-in managed daemon not started yet: return 200 with managed status so UI can start it.
			return out, nil
		}
		// Lookup and validation failures are the caller's problem; an
		// unreachable node still answers 200 so the panel can show why.
		var apiErr *domain.APIError
		if errors.Is(err, sql.ErrNoRows) || errors.As(err, &apiErr) {
			return nil, err
		}
		out.Error = err.Error()
		return out, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	version, features, err := peer.ariaVersion(probeCtx)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	stat, err := peer.ariaStat(probeCtx)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	out.Connected = true
	out.Version = version
	out.EnabledFeatures = features
	out.DownloadSpeed = strconv.FormatInt(stat.DownSpeed, 10)
	out.UploadSpeed = strconv.FormatInt(stat.UpSpeed, 10)
	out.NumActive, out.NumWaiting = stat.NumActive, stat.NumWaiting
	out.NumStopped, out.NumStoppedTotal = stat.NumStopped, stat.NumTotal
	return out, nil
}

func (r *Runner) adminAria2Tasks(req *http.Request) (any, error) {
	ctx := req.Context()
	reqID := req.PathValue("node_id")
	peer, _, err := r.aria2AdminPeer(ctx, reqID)
	if err != nil {
		if reqID == managedNodeID {
			return map[string][]ariaTask{"active": {}, "waiting": {}, "stopped": {}}, nil
		}
		return nil, err
	}
	state := req.URL.Query().Get("state")
	switch state {
	case "", "all", "active", "waiting", "stopped":
	default:
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "任务状态参数无效", false)
	}
	if state == "" {
		state = "all"
	}
	out := map[string][]ariaTask{"active": {}, "waiting": {}, "stopped": {}}
	for _, item := range []struct{ key, method string }{
		{"active", "tellActive"}, {"waiting", "tellWaiting"}, {"stopped", "tellStopped"},
	} {
		if state != "all" && state != item.key {
			continue
		}
		tasks, err := peer.ariaTasks(ctx, item.method)
		if err != nil {
			return nil, err
		}
		out[item.key] = tasks
	}
	return out, nil
}

func (r *Runner) adminAria2Add(req *http.Request) (any, error) {
	ctx := req.Context()
	peer, _, err := r.aria2AdminPeer(ctx, req.PathValue("node_id"))
	if err != nil {
		return nil, err
	}
	var in struct {
		URI           string            `json:"uri"`
		TorrentBase64 string            `json:"torrent_base64"`
		Dir           string            `json:"dir"`
		Options       map[string]string `json:"options"`
	}
	if apiErr := httpwrap.DecodeJSON(req, &in); apiErr != nil {
		return nil, apiErr
	}
	in.URI = strings.TrimSpace(in.URI)
	in.TorrentBase64 = strings.TrimSpace(in.TorrentBase64)
	in.Dir = strings.TrimSpace(in.Dir)
	switch {
	case in.URI != "" && in.TorrentBase64 != "":
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "请只提供下载地址或种子文件之一", false)
	case in.URI == "" && in.TorrentBase64 == "":
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "请提供下载地址或种子文件", false)
	}
	if in.URI != "" {
		parsed, perr := url.Parse(in.URI)
		if perr != nil || (parsed.Scheme != "magnet" && !webURL(parsed)) {
			return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "仅支持 HTTP、HTTPS 或磁力链接", false)
		}
	}
	if len(in.Options) > 32 {
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "下载参数过多", false)
	}
	gid, err := peer.ariaAdd(ctx, in.URI, in.TorrentBase64, in.Dir, in.Options)
	if err != nil {
		return nil, err
	}
	return map[string]string{"gid": gid}, nil
}

func (r *Runner) adminAria2Control(req *http.Request) (any, error) {
	ctx := req.Context()
	gid, action := req.PathValue("gid"), req.PathValue("action")
	switch action {
	case "pause", "unpause", "remove":
	default:
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "任务操作无效", false)
	}
	if strings.TrimSpace(gid) == "" {
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "缺少任务标识", false)
	}
	peer, _, err := r.aria2AdminPeer(ctx, req.PathValue("node_id"))
	if err != nil {
		return nil, err
	}
	if err = peer.ariaControl(ctx, gid, action); err != nil {
		return nil, err
	}
	return map[string]string{"gid": gid, "action": action}, nil
}

func (r *Runner) adminAria2Purge(req *http.Request) (any, error) {
	peer, _, err := r.aria2AdminPeer(req.Context(), req.PathValue("node_id"))
	if err != nil {
		return nil, err
	}
	if err = peer.ariaPurge(req.Context()); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

func (r *Runner) adminAria2Options(req *http.Request) (any, error) {
	reqID := req.PathValue("node_id")
	peer, _, err := r.aria2AdminPeer(req.Context(), reqID)
	if err != nil {
		if reqID == managedNodeID {
			return map[string]string{}, nil
		}
		return nil, err
	}
	return peer.ariaGlobalOptions(req.Context())
}

// ariaOptionNumeric is the integer global option allowlist.
var ariaOptionNumeric = map[string][2]int64{
	"max-concurrent-downloads":  {1, 64},
	"max-connection-per-server": {1, 64},
	"split":                     {1, 64},
	"bt-max-peers":              {0, 1000},
	"seed-time":                 {0, 1 << 20},
}

var (
	ariaOptionRate = map[string]bool{
		"max-overall-download-limit": true,
		"max-download-limit":         true,
		"max-overall-upload-limit":   true,
		"max-upload-limit":           true,
		"min-split-size":             true,
		"disk-cache":                 true,
	}
	ariaOptionBool = map[string]bool{
		"continue":          true,
		"follow-torrent":    true,
		"check-certificate": true,
	}
	ariaRatePattern     = regexp.MustCompile(`^\d+[KMGkmg]?$`)
	ariaSeedRatioRegexp = regexp.MustCompile(`^\d+(\.\d+)?$`)
)

func validateAria2Dir(value string) error {
	if value == "" || utf8.RuneCountInString(value) > 512 {
		return errors.New("下载目录无效")
	}
	if strings.ContainsFunc(value, unicode.IsControl) || !filepath.IsAbs(value) {
		return errors.New("下载目录需使用绝对路径")
	}
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return errors.New("下载目录不能包含 ..")
		}
	}
	return nil
}

func normalizeAria2Trackers(value string) (string, error) {
	if utf8.RuneCountInString(value) > 16384 {
		return "", errors.New("Tracker 列表过长")
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t' {
			return "", errors.New("Tracker 列表包含控制字符")
		}
	}
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
	return strings.Join(parts, ","), nil
}

func (r *Runner) adminAria2ChangeOptions(req *http.Request) (any, error) {
	ctx := req.Context()
	var in struct {
		Options map[string]string `json:"options"`
	}
	if apiErr := httpwrap.DecodeJSON(req, &in); apiErr != nil {
		return nil, apiErr
	}
	if len(in.Options) == 0 {
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "请至少提供一个全局参数", false)
	}
	change := make(map[string]string, len(in.Options))
	for key, value := range in.Options {
		rawKey, rawValue := key, value
		key = strings.TrimSpace(key)
		if len(rawKey) > 64 || strings.ContainsFunc(rawKey, unicode.IsControl) || len(key) > 64 {
			return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "不支持的 Aria2 全局参数："+key, false)
		}
		if key != "bt-tracker" && strings.ContainsFunc(rawValue, unicode.IsControl) {
			return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "参数 "+key+" 包含控制字符", false)
		}
		if limits, ok := ariaOptionNumeric[key]; ok {
			value = strings.TrimSpace(value)
			n, convErr := strconv.ParseInt(value, 10, 64)
			if convErr != nil || n < limits[0] || n > limits[1] {
				return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "参数 "+key+" 超出允许范围", false)
			}
			change[key] = value
			continue
		}
		if ariaOptionRate[key] {
			value = strings.TrimSpace(value)
			if len(value) > 32 || !ariaRatePattern.MatchString(value) {
				return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "参数 "+key+" 格式无效", false)
			}
			change[key] = value
			continue
		}
		if key == "seed-ratio" {
			value = strings.TrimSpace(value)
			if !ariaSeedRatioRegexp.MatchString(value) {
				return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "参数 seed-ratio 格式无效", false)
			}
			f, convErr := strconv.ParseFloat(value, 64)
			if convErr != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1000 {
				return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "参数 seed-ratio 超出允许范围", false)
			}
			change[key] = value
			continue
		}
		if ariaOptionBool[key] {
			value = strings.TrimSpace(value)
			switch value {
			case "true", "false":
				change[key] = value
			case "1":
				change[key] = "true"
			case "0":
				change[key] = "false"
			default:
				return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "参数 "+key+" 只能为 true 或 false", false)
			}
			continue
		}
		switch key {
		case "dir":
			value = strings.TrimSpace(value)
			if err := validateAria2Dir(value); err != nil {
				return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, err.Error(), false)
			}
			change[key] = value
		case "bt-tracker":
			normalized, err := normalizeAria2Trackers(strings.TrimSpace(value))
			if err != nil {
				return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, err.Error(), false)
			}
			change[key] = normalized
		default:
			return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "不支持的 Aria2 全局参数："+key, false)
		}
	}
	peer, _, err := r.aria2AdminPeer(ctx, req.PathValue("node_id"))
	if err != nil {
		return nil, err
	}
	if err = peer.ariaChangeGlobalOptions(ctx, change); err != nil {
		return nil, err
	}
	return peer.ariaGlobalOptions(ctx)
}

// adminAria2Managed starts, stops, or restarts the built-in aria2c.
func (r *Runner) adminAria2Managed(req *http.Request) (any, error) {
	ctx := req.Context()
	action := strings.TrimPrefix(strings.TrimPrefix(req.URL.Path, "/api/v1/admin/aria2/managed/"), "/")
	switch action {
	case "start", "stop", "restart":
	default:
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "内置 Aria2 操作无效", false)
	}
	m := r.ManagedAria2()
	if action == "stop" {
		if err := m.Stop(); err != nil {
			return nil, err
		}
		return m.Status(), nil
	}
	var in ManagedAria2Settings
	if apiErr := httpwrap.DecodeJSON(req, &in); apiErr != nil {
		return nil, apiErr
	}
	var status ManagedAria2Status
	var err error
	if action == "restart" {
		status, err = m.Restart(ctx, in)
	} else {
		status, err = m.Start(ctx, in)
	}
	if err != nil {
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, err.Error(), false)
	}
	return status, nil
}
