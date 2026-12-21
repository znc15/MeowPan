package jobs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	maxQBTorrentBytes  = 8 * 1024 * 1024
	maxQBAddBodyBytes  = 12 * 1024 * 1024
	maxQBTrackersBytes = 64 * 1024
	maxQBLimitBytesSec = int64(1) << 50
	qbProbeTimeout     = 8 * time.Second
)

var (
	qbHashPattern = regexp.MustCompile(`^[a-fA-F0-9]{40,64}$`)

	// Strict allowlist of safe qBittorrent preferences exposed to or editable by admins.
	// Never expose or accept web_ui_*, autorun_*, bypass_*, proxy_*, or credentials.
	qbAllowedPreferenceKeys = map[string]bool{
		"save_path":                true,
		"listen_port":              true,
		"bittorrent_protocol":      true,
		"dht":                      true,
		"pex":                      true,
		"lsd":                      true,
		"encryption":               true,
		"dl_limit":                 true,
		"up_limit":                 true,
		"max_connec":               true,
		"max_connec_per_torrent":   true,
		"max_uploads":              true,
		"max_active_downloads":     true,
		"max_active_uploads":       true,
		"max_active_torrents":      true,
		"max_ratio_enabled":        true,
		"max_ratio":                true,
		"max_seeding_time_enabled": true,
		"max_seeding_time":         true,
		"add_trackers_enabled":     true,
		"add_trackers":             true,
	}

	qbPrefBoolKeys = map[string]bool{
		"dht":                      true,
		"pex":                      true,
		"lsd":                      true,
		"max_ratio_enabled":        true,
		"max_seeding_time_enabled": true,
		"add_trackers_enabled":     true,
	}

	qbPrefIntRanges = map[string][2]int64{
		"listen_port":            {1024, 65535},
		"bittorrent_protocol":    {0, 2},
		"encryption":             {0, 2},
		"dl_limit":               {0, maxQBLimitBytesSec},
		"up_limit":               {0, maxQBLimitBytesSec},
		"max_connec":             {0, 100000},
		"max_connec_per_torrent": {0, 100000},
		"max_uploads":            {0, 100000},
		"max_active_downloads":   {0, 10000},
		"max_active_uploads":     {0, 10000},
		"max_active_torrents":    {0, 10000},
		"max_seeding_time":       {0, 5256000},
	}
)

type qbTaskCounts struct {
	All         int `json:"all"`
	Downloading int `json:"downloading"`
	Seeding     int `json:"seeding"`
	Completed   int `json:"completed"`
	Paused      int `json:"paused"`
	Errored     int `json:"errored"`
}

type qbStatusDTO struct {
	NodeID           string       `json:"node_id"`
	NodeName         string       `json:"node_name"`
	Endpoint         string       `json:"endpoint"`
	Connected        bool         `json:"connected"`
	Version          string       `json:"version,omitempty"`
	APIVersion       string       `json:"api_version,omitempty"`
	ConnectionStatus string       `json:"connection_status,omitempty"`
	DHTNodes         int          `json:"dht_nodes"`
	DownloadSpeed    string       `json:"download_speed_bps"`
	UploadSpeed      string       `json:"upload_speed_bps"`
	SessionDownBytes string       `json:"session_downloaded_bytes"`
	SessionUpBytes   string       `json:"session_uploaded_bytes"`
	DownloadLimit    string       `json:"download_limit_bps"`
	UploadLimit      string       `json:"upload_limit_bps"`
	Counts           qbTaskCounts `json:"counts"`
	Error            string       `json:"error,omitempty"`
}

type qbTaskDTO struct {
	Hash          string  `json:"hash"`
	Name          string  `json:"name"`
	State         string  `json:"state"`
	Progress      float64 `json:"progress"`
	Size          string  `json:"size"`
	Completed     string  `json:"completed"`
	Downloaded    string  `json:"downloaded"`
	Uploaded      string  `json:"uploaded"`
	DownloadSpeed string  `json:"download_speed_bps"`
	UploadSpeed   string  `json:"upload_speed_bps"`
	NumSeeds      int     `json:"num_seeds"`
	NumComplete   int     `json:"num_complete"`
	NumLeechs     int     `json:"num_leechs"`
	NumIncomplete int     `json:"num_incomplete"`
	Ratio         float64 `json:"ratio"`
	ETA           int64   `json:"eta"`
	SavePath      string  `json:"save_path"`
	Category      string  `json:"category"`
	Tags          string  `json:"tags"`
	AddedOn       int64   `json:"added_on"`
	CompletionOn  int64   `json:"completion_on"`
}

type qbTaskListDTO struct {
	Items  []qbTaskDTO  `json:"items"`
	Counts qbTaskCounts `json:"counts"`
}

type qbRawTorrent struct {
	Hash          string  `json:"hash"`
	Name          string  `json:"name"`
	State         string  `json:"state"`
	Progress      float64 `json:"progress"`
	Size          int64   `json:"size"`
	TotalSize     int64   `json:"total_size"`
	Completed     int64   `json:"completed"`
	Downloaded    int64   `json:"downloaded"`
	Uploaded      int64   `json:"uploaded"`
	DLSpeed       int64   `json:"dlspeed"`
	UPSpeed       int64   `json:"upspeed"`
	NumSeeds      int     `json:"num_seeds"`
	NumComplete   int     `json:"num_complete"`
	NumLeechs     int     `json:"num_leechs"`
	NumIncomplete int     `json:"num_incomplete"`
	Ratio         float64 `json:"ratio"`
	ETA           int64   `json:"eta"`
	SavePath      string  `json:"save_path"`
	Category      string  `json:"category"`
	Tags          string  `json:"tags"`
	AddedOn       int64   `json:"added_on"`
	CompletionOn  int64   `json:"completion_on"`
}

type qbTransferInfo struct {
	DLInfoSpeed      int64  `json:"dl_info_speed"`
	DLInfoData       int64  `json:"dl_info_data"`
	UPInfoSpeed      int64  `json:"up_info_speed"`
	UPInfoData       int64  `json:"up_info_data"`
	DLRateLimit      int64  `json:"dl_rate_limit"`
	UPRateLimit      int64  `json:"up_rate_limit"`
	DHTNodes         int    `json:"dht_nodes"`
	ConnectionStatus string `json:"connection_status"`
}

func qbInvalid(field, msg string) *domain.APIError {
	e := domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, msg, false)
	if field != "" {
		e.FieldErrors = map[string]string{field: msg}
	}
	return e
}

func qbProviderError(err error) error {
	var apiErr *domain.APIError
	if errors.As(err, &apiErr) || errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, err.Error(), true)
}

func (r *Runner) qbAudit(req *http.Request, nodeID, action string, details map[string]any) {
	ctx := req.Context()
	p := domain.PrincipalFromContext(ctx)
	actorID, actorRole := "", ""
	if p != nil {
		actorID, actorRole = p.UserID, p.Role
	}
	r.db.RecordAudit(ctx, domain.AuditEventDTO{
		Level:      "info",
		Service:    "admin",
		Action:     action,
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: "offline_node",
		TargetID:   nodeID,
		RequestID:  httpwrap.RequestID(ctx),
		TraceID:    httpwrap.TraceID(ctx),
		Details:    details,
	})
}

// qbAdminPeer resolves node_id to a qBittorrent peer. Unlocked secrets stay in process memory only.
func (r *Runner) qbAdminPeer(ctx context.Context, id string) (*btPeer, taskNode, error) {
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
		if n.Engine != "qbittorrent" {
			return nil, taskNode{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "仅 qBittorrent 节点提供此管理接口", false)
		}
		if strings.TrimSpace(n.Endpoint) == "" {
			return nil, taskNode{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "该节点尚未配置 Web UI 地址", false)
		}
		if err = r.unlockNode(ctx, &n); err != nil {
			return nil, taskNode{}, err
		}
		return newPeer(n), n, nil
	}
	return nil, taskNode{}, sql.ErrNoRows
}

func normalizeQBState(rawState string, progress float64) string {
	switch rawState {
	case "error", "missingFiles":
		return "errored"
	case "stoppedDL", "stoppedUP", "pausedDL", "pausedUP":
		return "paused"
	case "uploading", "stalledUP", "queuedUP", "forcedUP", "checkingUP":
		return "seeding"
	case "downloading", "metaDL", "forcedMetaDL", "forcedDL", "stalledDL", "queuedDL", "checkingDL", "allocating":
		return "downloading"
	default:
		if progress >= 1 {
			return "completed"
		}
		return "downloading"
	}
}

func clampNonNegative(n int64) int64 {
	if n < 0 {
		return 0
	}
	return n
}

func sanitizeFloat(v float64, clampUnit bool) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if clampUnit && v > 1 {
		return 1
	}
	return v
}

func projectQBTorrents(raw []qbRawTorrent, filter string) ([]qbTaskDTO, qbTaskCounts) {
	items := make([]qbTaskDTO, 0, len(raw))
	var counts qbTaskCounts
	for _, t := range raw {
		progress := sanitizeFloat(t.Progress, true)
		norm := normalizeQBState(t.State, progress)
		isCompleted := norm != "errored" && (norm == "completed" || progress >= 1)

		counts.All++
		switch norm {
		case "downloading":
			counts.Downloading++
		case "seeding":
			counts.Seeding++
		case "paused":
			counts.Paused++
		case "errored":
			counts.Errored++
		}
		if isCompleted {
			counts.Completed++
		}

		include := false
		switch filter {
		case "", "all":
			include = true
		case "completed":
			include = isCompleted
		default:
			include = norm == filter
		}
		if !include {
			continue
		}

		size := t.Size
		if size <= 0 && t.TotalSize > 0 {
			size = t.TotalSize
		}
		items = append(items, qbTaskDTO{
			Hash:          t.Hash,
			Name:          t.Name,
			State:         norm,
			Progress:      progress,
			Size:          strconv.FormatInt(clampNonNegative(size), 10),
			Completed:     strconv.FormatInt(clampNonNegative(t.Completed), 10),
			Downloaded:    strconv.FormatInt(clampNonNegative(t.Downloaded), 10),
			Uploaded:      strconv.FormatInt(clampNonNegative(t.Uploaded), 10),
			DownloadSpeed: strconv.FormatInt(clampNonNegative(t.DLSpeed), 10),
			UploadSpeed:   strconv.FormatInt(clampNonNegative(t.UPSpeed), 10),
			NumSeeds:      t.NumSeeds,
			NumComplete:   t.NumComplete,
			NumLeechs:     t.NumLeechs,
			NumIncomplete: t.NumIncomplete,
			Ratio:         sanitizeFloat(t.Ratio, false),
			ETA:           t.ETA,
			SavePath:      t.SavePath,
			Category:      t.Category,
			Tags:          t.Tags,
			AddedOn:       t.AddedOn,
			CompletionOn:  t.CompletionOn,
		})
	}
	return items, counts
}

func (p *btPeer) qbAllTorrents(ctx context.Context) ([]qbRawTorrent, error) {
	b, err := p.qb(ctx, "torrents/info", "", nil)
	if err != nil {
		return nil, err
	}
	var list []qbRawTorrent
	if json.Unmarshal(b, &list) != nil {
		return nil, errQB
	}
	return list, nil
}

func (p *btPeer) qbTransferInfo(ctx context.Context) (qbTransferInfo, error) {
	b, err := p.qb(ctx, "transfer/info", "", nil)
	if err != nil {
		return qbTransferInfo{}, err
	}
	var info qbTransferInfo
	if json.Unmarshal(b, &info) != nil {
		return qbTransferInfo{}, errQB
	}
	return info, nil
}

func (p *btPeer) qbPreferences(ctx context.Context) (map[string]any, error) {
	b, err := p.qb(ctx, "app/preferences", "", nil)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil {
		return nil, errQB
	}
	out := make(map[string]any, len(qbAllowedPreferenceKeys))
	for key := range qbAllowedPreferenceKeys {
		if val, ok := raw[key]; ok {
			out[key] = val
		}
	}
	return out, nil
}

func (r *Runner) adminQBStatus(req *http.Request) (any, error) {
	ctx := req.Context()
	reqID := req.PathValue("node_id")
	peer, node, err := r.qbAdminPeer(ctx, reqID)
	out := qbStatusDTO{
		NodeID:           node.ID,
		NodeName:         node.Name,
		Endpoint:         node.Endpoint,
		DownloadSpeed:    "0",
		UploadSpeed:      "0",
		SessionDownBytes: "0",
		SessionUpBytes:   "0",
		DownloadLimit:    "0",
		UploadLimit:      "0",
	}
	if out.NodeID == "" {
		out.NodeID = reqID
	}
	if err != nil {
		var apiErr *domain.APIError
		if errors.Is(err, sql.ErrNoRows) || errors.As(err, &apiErr) {
			return nil, err
		}
		out.Error = err.Error()
		return out, nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, qbProbeTimeout)
	defer cancel()

	verBytes, err := peer.qb(probeCtx, "app/version", "", nil)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	apiVerBytes, err := peer.qb(probeCtx, "app/webapiVersion", "", nil)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	info, err := peer.qbTransferInfo(probeCtx)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	torrents, err := peer.qbAllTorrents(probeCtx)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}

	_, counts := projectQBTorrents(torrents, "all")
	out.Connected = true
	out.Version = strings.TrimSpace(string(verBytes))
	out.APIVersion = strings.TrimSpace(string(apiVerBytes))
	out.ConnectionStatus = info.ConnectionStatus
	out.DHTNodes = info.DHTNodes
	out.DownloadSpeed = strconv.FormatInt(clampNonNegative(info.DLInfoSpeed), 10)
	out.UploadSpeed = strconv.FormatInt(clampNonNegative(info.UPInfoSpeed), 10)
	out.SessionDownBytes = strconv.FormatInt(clampNonNegative(info.DLInfoData), 10)
	out.SessionUpBytes = strconv.FormatInt(clampNonNegative(info.UPInfoData), 10)
	out.DownloadLimit = strconv.FormatInt(clampNonNegative(info.DLRateLimit), 10)
	out.UploadLimit = strconv.FormatInt(clampNonNegative(info.UPRateLimit), 10)
	out.Counts = counts
	return out, nil
}

func (r *Runner) adminQBTasks(req *http.Request) (any, error) {
	ctx := req.Context()
	filter := strings.TrimSpace(req.URL.Query().Get("filter"))
	switch filter {
	case "", "all", "downloading", "seeding", "completed", "paused", "errored":
	default:
		return nil, qbInvalid("filter", "任务筛选条件无效")
	}
	if filter == "" {
		filter = "all"
	}
	peer, _, err := r.qbAdminPeer(ctx, req.PathValue("node_id"))
	if err != nil {
		return nil, qbProviderError(err)
	}
	torrents, err := peer.qbAllTorrents(ctx)
	if err != nil {
		return nil, qbProviderError(err)
	}
	items, counts := projectQBTorrents(torrents, filter)
	return qbTaskListDTO{Items: items, Counts: counts}, nil
}

func validateQBSavePath(value string) error {
	if value == "" || utf8.RuneCountInString(value) > 512 {
		return errors.New("保存路径无效")
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return errors.New("保存路径包含控制字符")
	}
	isWinAbs := len(value) >= 3 &&
		((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) &&
		value[1] == ':' && (value[2] == '/' || value[2] == '\\')
	isUnixAbs := strings.HasPrefix(value, "/")
	if !isUnixAbs && !isWinAbs {
		return errors.New("保存路径需使用绝对路径")
	}
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return errors.New("保存路径不能包含 ..")
		}
	}
	return nil
}

func decodeJSONWithLimit(r *http.Request, dst any, maxBody int64, allowEmpty bool) *domain.APIError {
	if r.Body == nil {
		if allowEmpty {
			return nil
		}
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体不能为空", false)
	}
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体读取失败", false)
	}
	if int64(len(raw)) > maxBody {
		return domain.NewAPIError(http.StatusRequestEntityTooLarge, domain.CodeInvalidArgument, "请求体超出大小限制", false)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		if allowEmpty {
			return nil
		}
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体不能为空", false)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求参数格式无效", false)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体包含多余内容", false)
	}
	return nil
}

func (r *Runner) adminQBAdd(req *http.Request) (any, error) {
	ctx := req.Context()
	peer, node, err := r.qbAdminPeer(ctx, req.PathValue("node_id"))
	if err != nil {
		return nil, qbProviderError(err)
	}

	var in struct {
		URI      string `json:"uri"`
		Torrent  string `json:"torrent"`
		SavePath string `json:"savepath"`
		Category string `json:"category"`
		Tags     string `json:"tags"`
		Paused   bool   `json:"paused"`
		DLLimit  *int64 `json:"dl_limit"`
		UPLimit  *int64 `json:"up_limit"`
	}
	if apiErr := decodeJSONWithLimit(req, &in, maxQBAddBodyBytes, false); apiErr != nil {
		return nil, apiErr
	}

	in.URI = strings.TrimSpace(in.URI)
	in.Torrent = strings.TrimSpace(in.Torrent)
	in.SavePath = strings.TrimSpace(in.SavePath)
	in.Category = strings.TrimSpace(in.Category)
	in.Tags = strings.TrimSpace(in.Tags)

	switch {
	case in.URI != "" && in.Torrent != "":
		return nil, qbInvalid("uri", "请只提供下载地址或种子文件之一")
	case in.URI == "" && in.Torrent == "":
		return nil, qbInvalid("uri", "请提供下载地址或种子文件")
	}

	var torrentBytes []byte
	source := "uri"
	if in.URI != "" {
		if len(in.URI) > 16384 || strings.ContainsFunc(in.URI, unicode.IsControl) {
			return nil, qbInvalid("uri", "下载地址无效")
		}
		parsed, perr := url.Parse(in.URI)
		if perr != nil || (parsed.Scheme != "magnet" && !webURL(parsed)) {
			return nil, qbInvalid("uri", "仅支持 HTTP、HTTPS 或磁力链接")
		}
	} else {
		source = "torrent"
		decoded, derr := base64.StdEncoding.DecodeString(in.Torrent)
		if derr != nil || len(decoded) == 0 {
			return nil, qbInvalid("torrent", "种子文件 Base64 格式无效")
		}
		if len(decoded) > maxQBTorrentBytes {
			return nil, qbInvalid("torrent", "种子文件不能超过 8 MiB")
		}
		torrentBytes = decoded
	}

	if in.SavePath != "" {
		if err := validateQBSavePath(in.SavePath); err != nil {
			return nil, qbInvalid("savepath", err.Error())
		}
	}
	if in.Category != "" && (utf8.RuneCountInString(in.Category) > 128 || strings.ContainsFunc(in.Category, unicode.IsControl) || strings.Contains(in.Category, "..")) {
		return nil, qbInvalid("category", "分类名称无效")
	}
	if in.Tags != "" && (utf8.RuneCountInString(in.Tags) > 512 || strings.ContainsFunc(in.Tags, unicode.IsControl)) {
		return nil, qbInvalid("tags", "标签格式无效")
	}
	if in.DLLimit != nil && (*in.DLLimit < 0 || *in.DLLimit > maxQBLimitBytesSec) {
		return nil, qbInvalid("dl_limit", "下载限速不能为负数")
	}
	if in.UPLimit != nil && (*in.UPLimit < 0 || *in.UPLimit > maxQBLimitBytesSec) {
		return nil, qbInvalid("up_limit", "上传限速不能为负数")
	}

	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	if source == "torrent" {
		part, err := form.CreateFormFile("torrents", "upload.torrent")
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(torrentBytes); err != nil {
			return nil, err
		}
	} else {
		_ = form.WriteField("urls", in.URI)
	}
	if in.SavePath != "" {
		_ = form.WriteField("savepath", in.SavePath)
		_ = form.WriteField("autoTMM", "false")
	}
	if in.Category != "" {
		_ = form.WriteField("category", in.Category)
	}
	if in.Tags != "" {
		_ = form.WriteField("tags", in.Tags)
	}
	pausedStr := "false"
	if in.Paused {
		pausedStr = "true"
	}
	_ = form.WriteField("paused", pausedStr)
	_ = form.WriteField("stopped", pausedStr)
	if in.DLLimit != nil {
		_ = form.WriteField("dlLimit", strconv.FormatInt(*in.DLLimit, 10))
	}
	if in.UPLimit != nil {
		_ = form.WriteField("upLimit", strconv.FormatInt(*in.UPLimit, 10))
	}
	_ = form.Close()

	if _, err := peer.qb(ctx, "torrents/add", form.FormDataContentType(), &buf); err != nil {
		return nil, qbProviderError(err)
	}

	r.qbAudit(req, node.ID, "qbittorrent.add", map[string]any{
		"source":   source,
		"paused":   in.Paused,
		"category": in.Category,
	})
	return map[string]bool{"ok": true}, nil
}

func (r *Runner) adminQBControl(req *http.Request) (any, error) {
	ctx := req.Context()
	hash := strings.TrimSpace(req.PathValue("hash"))
	action := strings.TrimSpace(req.PathValue("action"))
	if !qbHashPattern.MatchString(hash) {
		return nil, qbInvalid("hash", "种子哈希格式无效")
	}
	switch action {
	case "pause", "resume", "recheck", "reannounce", "remove":
	default:
		return nil, qbInvalid("action", "任务操作无效")
	}

	deleteFiles := false
	if action == "remove" {
		var body struct {
			DeleteFiles bool `json:"delete_files"`
		}
		if apiErr := decodeJSONWithLimit(req, &body, 64*1024, true); apiErr != nil {
			return nil, apiErr
		}
		deleteFiles = body.DeleteFiles
	}

	peer, node, err := r.qbAdminPeer(ctx, req.PathValue("node_id"))
	if err != nil {
		return nil, qbProviderError(err)
	}

	values := url.Values{"hashes": {hash}}
	switch action {
	case "pause":
		_, err = peer.qbForm(ctx, "torrents/stop", values)
		if errors.Is(err, errQBMethod) {
			_, err = peer.qbForm(ctx, "torrents/pause", values)
		}
	case "resume":
		_, err = peer.qbForm(ctx, "torrents/start", values)
		if errors.Is(err, errQBMethod) {
			_, err = peer.qbForm(ctx, "torrents/resume", values)
		}
	case "recheck":
		_, err = peer.qbForm(ctx, "torrents/recheck", values)
	case "reannounce":
		_, err = peer.qbForm(ctx, "torrents/reannounce", values)
	case "remove":
		values.Set("deleteFiles", strconv.FormatBool(deleteFiles))
		_, err = peer.qbForm(ctx, "torrents/delete", values)
	}
	if err != nil {
		return nil, qbProviderError(err)
	}

	details := map[string]any{"hash": hash}
	if action == "remove" {
		details["delete_files"] = deleteFiles
	}
	r.qbAudit(req, node.ID, "qbittorrent."+action, details)
	return map[string]any{"hash": hash, "action": action, "ok": true}, nil
}

func (r *Runner) adminQBPreferences(req *http.Request) (any, error) {
	ctx := req.Context()
	peer, _, err := r.qbAdminPeer(ctx, req.PathValue("node_id"))
	if err != nil {
		return nil, qbProviderError(err)
	}
	prefs, err := peer.qbPreferences(ctx)
	if err != nil {
		return nil, qbProviderError(err)
	}
	return prefs, nil
}

func decodeStrictInt64(raw json.RawMessage) (int64, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (r *Runner) adminQBUpdatePreferences(req *http.Request) (any, error) {
	ctx := req.Context()
	var patch map[string]json.RawMessage
	if apiErr := httpwrap.DecodeJSON(req, &patch); apiErr != nil {
		return nil, apiErr
	}
	// Support both flat PATCH body and {"preferences": {...}} wrapper.
	if len(patch) == 1 {
		if wrapped, ok := patch["preferences"]; ok {
			var inner map[string]json.RawMessage
			if err := json.Unmarshal(wrapped, &inner); err != nil || inner == nil {
				return nil, qbInvalid("preferences", "参数对象格式无效")
			}
			patch = inner
		}
	}
	if len(patch) == 0 {
		return nil, qbInvalid("request", "请至少提供一个配置项")
	}

	validated := make(map[string]any, len(patch))
	updatedKeys := make([]string, 0, len(patch))
	for key, rawVal := range patch {
		if !qbAllowedPreferenceKeys[key] {
			return nil, qbInvalid(key, "不支持或禁止修改的 qBittorrent 参数："+key)
		}
		trimmed := bytes.TrimSpace(rawVal)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return nil, qbInvalid(key, "参数 "+key+" 不能为空")
		}

		if qbPrefBoolKeys[key] {
			var b bool
			if err := json.Unmarshal(trimmed, &b); err != nil {
				return nil, qbInvalid(key, "参数 "+key+" 必须为布尔值")
			}
			validated[key] = b
			updatedKeys = append(updatedKeys, key)
			continue
		}
		if limits, ok := qbPrefIntRanges[key]; ok {
			n, ok := decodeStrictInt64(trimmed)
			if !ok || n < limits[0] || n > limits[1] {
				return nil, qbInvalid(key, "参数 "+key+" 必须为允许范围内的整数")
			}
			validated[key] = n
			updatedKeys = append(updatedKeys, key)
			continue
		}
		switch key {
		case "save_path":
			var s string
			if err := json.Unmarshal(trimmed, &s); err != nil {
				return nil, qbInvalid(key, "保存路径必须为文本")
			}
			s = strings.TrimSpace(s)
			if err := validateQBSavePath(s); err != nil {
				return nil, qbInvalid(key, err.Error())
			}
			validated[key] = s
		case "max_ratio":
			var f float64
			if err := json.Unmarshal(trimmed, &f); err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1000 {
				return nil, qbInvalid(key, "参数 max_ratio 必须为 0 至 1000 之间的数字")
			}
			validated[key] = f
		case "add_trackers":
			var s string
			if err := json.Unmarshal(trimmed, &s); err != nil {
				return nil, qbInvalid(key, "Tracker 列表必须为文本")
			}
			if len(s) > maxQBTrackersBytes {
				return nil, qbInvalid(key, "Tracker 列表不能超过 64 KiB")
			}
			for _, ch := range s {
				if unicode.IsControl(ch) && ch != '\r' && ch != '\n' && ch != '\t' {
					return nil, qbInvalid(key, "Tracker 列表包含控制字符")
				}
			}
			validated[key] = s
		default:
			return nil, qbInvalid(key, "不支持的 qBittorrent 参数："+key)
		}
		updatedKeys = append(updatedKeys, key)
	}
	sort.Strings(updatedKeys)

	peer, node, err := r.qbAdminPeer(ctx, req.PathValue("node_id"))
	if err != nil {
		return nil, qbProviderError(err)
	}
	encoded, err := json.Marshal(validated)
	if err != nil {
		return nil, err
	}
	if _, err := peer.qbForm(ctx, "app/setPreferences", url.Values{"json": {string(encoded)}}); err != nil {
		return nil, qbProviderError(err)
	}
	r.qbAudit(req, node.ID, "qbittorrent.preferences.update", map[string]any{"keys": updatedKeys})

	prefs, err := peer.qbPreferences(ctx)
	if err != nil {
		return nil, qbProviderError(err)
	}
	return prefs, nil
}
