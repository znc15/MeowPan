package storage

import (
	"fmt"
	"math"
)

const UploadModeProxy = "proxy"

// Zero size and lifetime inherit site settings. ParallelParts is a browser hint.
type UploadOptions struct {
	ChunkSizeMiB    int64
	ParallelParts   int
	SessionTTLHours int64
	UploadMode      string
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
	integer := func(key string, max, fallback int64) int64 {
		if opts[key] == nil {
			return fallback
		}
		n, ok := opts[key].(float64)
		if !ok || n < 1 || n > float64(max) || n != math.Trunc(n) {
			invalid(key, fmt.Sprintf("必须是 1 至 %d 的整数", max))
			return fallback
		}
		return int64(n)
	}
	mode := "auto"
	if v := opts["upload_mode"]; v != nil {
		if s, ok := v.(string); ok && (s == "auto" || s == UploadModeProxy) {
			mode = s
		} else {
			invalid("upload_mode", "只能为 auto 或 proxy")
		}
	}
	return UploadOptions{
		ChunkSizeMiB:    integer("chunk_size_mib", 1024, 0),
		ParallelParts:   int(integer("parallel_parts", 6, 3)),
		SessionTTLHours: integer("session_ttl_hours", 168, 0),
		UploadMode:      mode,
	}, errs
}

func ValidateUploadOptions(opts map[string]any) map[string]string {
	_, errs := readUploadOptions(opts)
	return errs
}

func ParseUploadOptionsJSON(raw string) UploadOptions {
	options, _ := readUploadOptions(parseOptionsJSON(raw))
	return options
}
