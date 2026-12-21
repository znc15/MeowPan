package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const maxSiteAssetBytes = 2 << 20

var siteAssetSettingKeys = map[string]string{
	"logo_light": "site_logo_light",
	"logo_dark":  "site_logo_dark",
	"favicon":    "site_favicon",
	"icon_192":   "site_icon_192",
	"icon_512":   "site_icon_512",
}

var svgEventAttrRe = regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)

func allowSVGForSlot(slot string) bool {
	return slot == "logo_light" || slot == "logo_dark" || slot == "favicon"
}

func detectSiteAssetContentType(slot string, raw []byte) (string, *domain.APIError) {
	if len(raw) == 0 {
		return "", invalid("file", "请上传有效的资源文件")
	}
	if len(raw) > maxSiteAssetBytes {
		return "", invalid("file", "资源文件不能超过 2 MiB")
	}
	switch {
	case len(raw) >= 8 && bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "image/png", nil
	case len(raw) >= 3 && raw[0] == 0xFF && raw[1] == 0xD8 && raw[2] == 0xFF:
		return "image/jpeg", nil
	case len(raw) >= 6 && (bytes.HasPrefix(raw, []byte("GIF87a")) || bytes.HasPrefix(raw, []byte("GIF89a"))):
		return "image/gif", nil
	case len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP":
		return "image/webp", nil
	case len(raw) >= 4 && raw[0] == 0x00 && raw[1] == 0x00 && (raw[2] == 0x01 || raw[2] == 0x02) && raw[3] == 0x00:
		return "image/x-icon", nil
	}
	if allowSVGForSlot(slot) && looksLikeSVG(raw) {
		if !isSafeSVG(raw) {
			return "", invalid("file", "SVG 包含不安全的脚本或事件处理器")
		}
		return "image/svg+xml", nil
	}
	return "", invalid("file", "仅支持 PNG、JPEG、GIF、WEBP、ICO 或安全 SVG 文件")
}

func looksLikeSVG(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 4 || trimmed[0] != '<' {
		return false
	}
	head := strings.ToLower(string(trimmed[:min(len(trimmed), 1024)]))
	return strings.Contains(head, "<svg")
}

func isSafeSVG(raw []byte) bool {
	lower := strings.ToLower(string(raw))
	for _, forbidden := range []string{
		"<script",
		"<foreignobject",
		"<iframe",
		"<object",
		"<embed",
		"javascript:",
		"vbscript:",
		"data:text/html",
	} {
		if strings.Contains(lower, forbidden) {
			return false
		}
	}
	return !svgEventAttrRe.Match(raw)
}

func readSiteAssetPayload(w http.ResponseWriter, r *http.Request) ([]byte, *domain.APIError) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxSiteAssetBytes+(128<<10))
		if err := r.ParseMultipartForm(maxSiteAssetBytes); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, invalid("file", "资源文件不能超过 2 MiB")
			}
			return nil, invalid("file", "表单解析失败")
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, invalid("file", "缺少上传文件字段 file")
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, maxSiteAssetBytes+1))
		if err != nil {
			return nil, invalid("file", "读取文件失败")
		}
		if len(raw) > maxSiteAssetBytes {
			return nil, invalid("file", "资源文件不能超过 2 MiB")
		}
		return raw, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxSiteAssetBytes+1))
	if err != nil {
		return nil, invalid("file", "读取文件失败")
	}
	if len(raw) > maxSiteAssetBytes {
		return nil, invalid("file", "资源文件不能超过 2 MiB")
	}
	return raw, nil
}

// HandleUploadSiteAsset handles POST /api/v1/admin/settings/assets/{slot}.
func (s *Service) HandleUploadSiteAsset(w http.ResponseWriter, r *http.Request) {
	slot := strings.TrimSpace(r.PathValue("slot"))
	settingKey, ok := siteAssetSettingKeys[slot]
	if !ok {
		httpwrap.WriteError(w, r, invalid("slot", "不支持的站点资源槽位"))
		return
	}
	raw, apiErr := readSiteAssetPayload(w, r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	contentType, apiErr := detectSiteAssetContentType(slot, raw)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	sum := sha256.Sum256(raw)
	etag := hex.EncodeToString(sum[:])
	assetURL := "/api/v1/public/site-assets/" + slot + "?v=" + etag[:12]
	now := domain.NowUTC()

	err := s.mutate(r, "site_asset.upload", "site_asset", slot, func(tx *db.Tx) error {
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO site_assets (slot, content_type, data, etag, updated_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(slot) DO UPDATE SET
				content_type = excluded.content_type,
				data = excluded.data,
				etag = excluded.etag,
				updated_at = excluded.updated_at
		`, slot, contentType, raw, etag, now); err != nil {
			return err
		}
		actorID := domain.PrincipalFromContext(r.Context()).UserID
		return db.PutSetting(r.Context(), tx, settingKey, assetURL, actorID, now)
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	if c := s.getCache(); c != nil {
		c.Delete(r.Context(), siteAssetCacheKey(slot))
	}
	w.Header().Set("Cache-Control", "no-store")
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"slot":         slot,
		"url":          assetURL,
		"content_type": contentType,
	})
}

// HandleDeleteSiteAsset handles DELETE /api/v1/admin/settings/assets/{slot}.
func (s *Service) HandleDeleteSiteAsset(w http.ResponseWriter, r *http.Request) {
	slot := strings.TrimSpace(r.PathValue("slot"))
	settingKey, ok := siteAssetSettingKeys[slot]
	if !ok {
		httpwrap.WriteError(w, r, invalid("slot", "不支持的站点资源槽位"))
		return
	}
	now := domain.NowUTC()
	err := s.mutate(r, "site_asset.delete", "site_asset", slot, func(tx *db.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM site_assets WHERE slot = ?`, slot); err != nil {
			return err
		}
		actorID := domain.PrincipalFromContext(r.Context()).UserID
		return db.PutSetting(r.Context(), tx, settingKey, "", actorID, now)
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	if c := s.getCache(); c != nil {
		c.Delete(r.Context(), siteAssetCacheKey(slot))
	}
	httpwrap.WriteNoContent(w, r)
}

func siteAssetETagMatches(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(part)
		tag = strings.TrimPrefix(tag, "W/")
		tag = strings.Trim(tag, "\"")
		if tag != "" && tag == etag {
			return true
		}
	}
	return false
}

var errSiteAssetNotFound = errors.New("site asset not found")

func siteAssetCacheKey(slot string) string {
	return "sasset:" + slot
}

func encodeSiteAssetBlob(contentType, etag string, data []byte) []byte {
	buf := make([]byte, 0, len(contentType)+len(etag)+2+len(data))
	buf = append(buf, contentType...)
	buf = append(buf, '\n')
	buf = append(buf, etag...)
	buf = append(buf, '\n')
	buf = append(buf, data...)
	return buf
}

func decodeSiteAssetBlob(raw []byte) (contentType, etag string, data []byte, ok bool) {
	i1 := bytes.IndexByte(raw, '\n')
	if i1 <= 0 || i1+1 >= len(raw) {
		return "", "", nil, false
	}
	rest := raw[i1+1:]
	i2 := bytes.IndexByte(rest, '\n')
	if i2 <= 0 {
		return "", "", nil, false
	}
	return string(raw[:i1]), string(rest[:i2]), rest[i2+1:], true
}

// HandleServeSiteAsset handles GET /api/v1/public/site-assets/{slot}.
func (s *Service) HandleServeSiteAsset(w http.ResponseWriter, r *http.Request) {
	slot := strings.TrimSpace(r.PathValue("slot"))
	if _, ok := siteAssetSettingKeys[slot]; !ok {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "站点资源不存在", false))
		return
	}
	loadFromDB := func(ctx context.Context) (string, string, []byte, error) {
		var ct, tag string
		var blob []byte
		err := s.db.QueryRow(ctx, `
			SELECT content_type, data, etag
			FROM site_assets
			WHERE slot = ?
		`, slot).Scan(&ct, &blob, &tag)
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", nil, errSiteAssetNotFound
		}
		if err != nil {
			return "", "", nil, err
		}
		return ct, tag, blob, nil
	}

	var (
		contentType string
		data        []byte
		etag        string
	)
	if c := s.getCache(); c != nil {
		raw, err := c.GetOrLoad(r.Context(), siteAssetCacheKey(slot), 15*time.Minute, time.Hour, func(loadCtx context.Context) ([]byte, error) {
			ct, tag, blob, err := loadFromDB(loadCtx)
			if err != nil {
				return nil, err
			}
			return encodeSiteAssetBlob(ct, tag, blob), nil
		})
		if errors.Is(err, errSiteAssetNotFound) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "站点资源不存在", false))
			return
		}
		if err != nil {
			writeError(w, r, err)
			return
		}
		var ok bool
		contentType, etag, data, ok = decodeSiteAssetBlob(raw)
		if !ok {
			c.Delete(r.Context(), siteAssetCacheKey(slot))
			var dbErr error
			contentType, etag, data, dbErr = loadFromDB(r.Context())
			if errors.Is(dbErr, errSiteAssetNotFound) {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "站点资源不存在", false))
				return
			}
			if dbErr != nil {
				writeError(w, r, dbErr)
				return
			}
		}
	} else {
		var err error
		contentType, etag, data, err = loadFromDB(r.Context())
		if errors.Is(err, errSiteAssetNotFound) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "站点资源不存在", false))
			return
		}
		if err != nil {
			writeError(w, r, err)
			return
		}
	}
	w.Header().Set("ETag", `"`+etag+`"`)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Content-Type", contentType)
	if siteAssetETagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
