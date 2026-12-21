package storage

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const UploadModeProxy = "proxy"

// UploadOptions is the validated view of the upload/storage policy options
// persisted in storage_policies.options_json.
type UploadOptions struct {
	// Upload session options.
	ChunkSizeMiB    int64
	ParallelParts   int
	SessionTTLHours int64
	UploadMode      string

	// Path & naming.
	DirNameRule  string
	FileNameRule string
	AutoRename   bool

	// Upload filtering & limits.
	ExtFilterMode    string
	ExtFilterList    []string
	MinFileSizeBytes int64
	VerifyChecksum   bool

	// Download, CDN & direct links.
	CustomDomain      string
	DownloadProxy     bool
	ForceDownload     bool
	IsPrivate         bool
	DownloadURLTTLSec int64
	EnableDirectLink  bool

	// Thumbnails & maintenance.
	ThumbEnabled        bool
	ThumbMaxSize        int64
	ThumbQuality        int64
	ExtractMediaMeta    bool
	QuotaWarnPercent    int64
	DeleteRemoteOnPurge bool
}

// Policy requests and stored options both use json.Unmarshal into map[string]any.
func readUploadOptions(opts map[string]any) (UploadOptions, map[string]string) {
	var errs map[string]string
	invalid := func(key, reason string) {
		if errs == nil {
			errs = make(map[string]string)
		}
		errs[key] = reason
	}
	integer := func(key string, min, max, fallback int64) int64 {
		v, ok := opts[key]
		if !ok || v == nil {
			return fallback
		}
		n, ok := v.(float64)
		if !ok || n != math.Trunc(n) || n < float64(min) || n > float64(max) {
			invalid(key, fmt.Sprintf("必须是 %d 至 %d 的整数", min, max))
			return fallback
		}
		return int64(n)
	}
	boolean := func(key string, fallback bool) bool {
		v, ok := opts[key]
		if !ok || v == nil {
			return fallback
		}
		b, ok := v.(bool)
		if !ok {
			invalid(key, "必须是布尔值")
			return fallback
		}
		return b
	}
	mode := "auto"
	if v := opts["upload_mode"]; v != nil {
		if s, ok := v.(string); ok && (s == "auto" || s == UploadModeProxy) {
			mode = s
		} else {
			invalid("upload_mode", "只能为 auto 或 proxy")
		}
	}

	var dirRule string
	if v, ok := opts["dir_name_rule"]; ok && v != nil {
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if utf8.RuneCountInString(s) > 180 {
				invalid("dir_name_rule", "长度不能超过 180 个字符")
			} else if strings.Contains(s, "..") {
				invalid("dir_name_rule", "不能包含 .. 路径片段")
			} else if strings.ContainsFunc(s, unicode.IsControl) {
				invalid("dir_name_rule", "不能包含控制字符")
			} else {
				dirRule = s
			}
		} else {
			invalid("dir_name_rule", "必须是文本")
		}
	}

	var fileRule string
	if v, ok := opts["file_name_rule"]; ok && v != nil {
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if utf8.RuneCountInString(s) > 180 {
				invalid("file_name_rule", "长度不能超过 180 个字符")
			} else if strings.Contains(s, "/") || strings.Contains(s, "\\") || strings.Contains(s, "..") {
				invalid("file_name_rule", "不能包含路径分隔符或 ..")
			} else if strings.ContainsFunc(s, unicode.IsControl) {
				invalid("file_name_rule", "不能包含控制字符")
			} else {
				fileRule = s
			}
		} else {
			invalid("file_name_rule", "必须是文本")
		}
	}

	extMode := ""
	if v, ok := opts["ext_filter_mode"]; ok && v != nil {
		s, ok := v.(string)
		if !ok || (s != "" && s != "allow" && s != "deny") {
			invalid("ext_filter_mode", "只能为 allow 或 deny")
		} else {
			extMode = s
		}
	}

	var extList []string
	if v, ok := opts["ext_filter_list"]; ok && v != nil {
		var items []any
		switch tv := v.(type) {
		case []any:
			items = tv
		case []string:
			items = make([]any, len(tv))
			for i := range tv {
				items[i] = tv[i]
			}
		default:
			invalid("ext_filter_list", "必须是扩展名列表")
		}
		if len(items) > 128 {
			invalid("ext_filter_list", "最多包含 128 个扩展名")
		} else if errs["ext_filter_list"] == "" {
			normalized := make([]string, 0, len(items))
			for _, item := range items {
				raw, ok := item.(string)
				if !ok {
					invalid("ext_filter_list", "扩展名必须是文本")
					break
				}
				ext := strings.ToLower(strings.TrimSpace(raw))
				ext = strings.Trim(ext, ".")
				valid := ext != "" && len(ext) <= 32 && !strings.Contains(ext, "..")
				for _, r := range ext {
					if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.') {
						valid = false
						break
					}
				}
				if !valid {
					invalid("ext_filter_list", "扩展名只能包含字母、数字与点")
					break
				}
				normalized = append(normalized, ext)
			}
			if errs["ext_filter_list"] == "" {
				extList = normalized
			}
		}
	}

	customDomain := ""
	if v, ok := opts["custom_domain"]; ok && v != nil {
		s, ok := v.(string)
		if !ok {
			invalid("custom_domain", "必须是文本")
		} else {
			s = strings.TrimSpace(s)
			if s != "" && !validCustomDomain(s) {
				invalid("custom_domain", "请填写有效的 http(s) 域名，不含凭据、查询参数或片段")
			} else {
				customDomain = s
			}
		}
	}

	return UploadOptions{
		ChunkSizeMiB:        integer("chunk_size_mib", 1, 1024, 0),
		ParallelParts:       int(integer("parallel_parts", 1, 32, 0)),
		SessionTTLHours:     integer("session_ttl_hours", 1, 168, 0),
		UploadMode:          mode,
		DirNameRule:         dirRule,
		FileNameRule:        fileRule,
		AutoRename:          boolean("auto_rename", false),
		ExtFilterMode:       extMode,
		ExtFilterList:       extList,
		MinFileSizeBytes:    integer("min_file_size_bytes", 0, 1<<50, 0),
		VerifyChecksum:      boolean("verify_checksum", false),
		CustomDomain:        customDomain,
		DownloadProxy:       boolean("download_proxy", false),
		ForceDownload:       boolean("force_download", true),
		IsPrivate:           boolean("is_private", true),
		DownloadURLTTLSec:   integer("download_url_ttl_sec", 60, 86400, 3600),
		EnableDirectLink:    boolean("enable_direct_link", true),
		ThumbEnabled:        boolean("thumb_enabled", true),
		ThumbMaxSize:        integer("thumb_max_size", 64, 2048, 320),
		ThumbQuality:        integer("thumb_quality", 40, 95, 84),
		ExtractMediaMeta:    boolean("extract_media_meta", true),
		QuotaWarnPercent:    integer("quota_warn_percent", 0, 100, 85),
		DeleteRemoteOnPurge: boolean("delete_remote_on_purge", true),
	}, errs
}

func validCustomDomain(s string) bool {
	if len(s) > 512 || strings.ContainsFunc(s, unicode.IsControl) || strings.ContainsAny(s, " \t@") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(s, "?#") {
		return false
	}
	return true
}

// EffectiveParallelParts resolves the multipart concurrency for one upload.
// A policy value overrides the site default; zero means "inherit". Both are
// clamped to 1..32 so a stale or hand-edited row cannot starve or flood the
// driver with goroutines.
func EffectiveParallelParts(policyParallelParts, siteDefault int) int {
	if policyParallelParts > 0 {
		return min(policyParallelParts, 32)
	}
	if siteDefault > 0 {
		return min(siteDefault, 32)
	}
	return 10
}

func ValidateUploadOptions(opts map[string]any) map[string]string {
	_, errs := readUploadOptions(opts)
	return errs
}

func ParseUploadOptionsJSON(raw string) UploadOptions {
	options, _ := readUploadOptions(parseOptionsJSON(raw))
	return options
}

// RenderObjectKey renders the object storage key for a new upload. With no
// custom naming rules it preserves the historical "u/{user}/{upload}" key.
func RenderObjectKey(opts UploadOptions, userID, uploadID, displayName string, now time.Time) string {
	dirRule := strings.TrimSpace(opts.DirNameRule)
	fileRule := strings.TrimSpace(opts.FileNameRule)
	uid := sanitizeKeySegment(userID)
	if uid == "" {
		uid = "user"
	}
	if uploadID = sanitizeKeySegment(uploadID); uploadID == "" {
		uploadID = "upload"
	}
	if dirRule == "" && fileRule == "" {
		return "u/" + uid + "/" + uploadID
	}

	dir := ""
	if dirRule == "" {
		dir = "u/" + uid
	} else {
		replacer := strings.NewReplacer(
			"{uid}", uid,
			"{year}", now.UTC().Format("2006"),
			"{month}", now.UTC().Format("01"),
			"{day}", now.UTC().Format("02"),
			"{path}", uploadID,
		)
		dir = sanitizeKeyPath(replacer.Replace(dirRule))
		if dir == "" {
			dir = "u/" + uid
		}
	}

	name := ""
	if fileRule == "" {
		name = uploadID
	} else {
		origin := displayName
		if i := strings.LastIndexAny(origin, `/\`); i >= 0 {
			origin = origin[i+1:]
		}
		origin = sanitizeKeySegment(origin)
		if origin == "" {
			origin = "file"
		}
		ext := strings.TrimPrefix(path.Ext(origin), ".")
		ext = sanitizeKeySegment(ext)
		replacer := strings.NewReplacer(
			"{uuid}", newUUIDString(),
			"{upload_id}", uploadID,
			"{randomkey8}", randomKey8(uploadID),
			"{originname}", origin,
			"{ext}", ext,
		)
		name = sanitizeKeySegment(replacer.Replace(fileRule))
		if name == "" {
			name = uploadID
		}
	}
	return dir + "/" + name
}

func sanitizeKeyPath(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == '/' || r == '\\' })
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		if seg := sanitizeKeySegment(part); seg != "" {
			clean = append(clean, seg)
		}
	}
	return strings.Join(clean, "/")
}

func sanitizeKeySegment(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r == 0 || unicode.IsControl(r) {
			continue
		}
		if r == '/' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	s = strings.Trim(s, ".")
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", ".")
	}
	s = strings.Trim(s, ".")
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) > 180 {
		runes := []rune(s)
		s = string(runes[:180])
		s = strings.Trim(s, ".")
	}
	return s
}

func randomKey8(seed string) string {
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return hex.EncodeToString(raw[:])
	}
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:4])
}

func newUUIDString() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return randomKey8("uuid") + randomKey8("fallback")
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
