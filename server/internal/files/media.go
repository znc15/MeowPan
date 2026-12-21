package files

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
)

type mediaMetadata struct {
	Format         string   `json:"format"`
	Width          int      `json:"width,omitempty"`
	Height         int      `json:"height,omitempty"`
	Duration       *float64 `json:"duration_seconds,omitempty"`
	Channels       int      `json:"channels,omitempty"`
	SampleRate     int      `json:"sample_rate,omitempty"`
	Codec          string   `json:"codec,omitempty"`
	Title          string   `json:"title,omitempty"`
	Artist         string   `json:"artist,omitempty"`
	Album          string   `json:"album,omitempty"`
	HasCover       bool     `json:"has_cover,omitempty"`
	CoverAttempted bool     `json:"cover_attempted,omitempty"`
}

const imageMax = 32 << 20

var imageSlots = make(chan struct{}, 2)

func imageSlot(ctx context.Context) error {
	select {
	case imageSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func imageHeader(raw []byte) (image.Config, string, error) {
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return cfg, "", errInvalid("仅支持 JPEG、PNG 和 GIF 图片")
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 24000000 {
		return cfg, "", errInvalid("图片尺寸超过 2400 万像素")
	}
	return cfg, kind, nil
}

func makeThumbnail(raw []byte) (mediaMetadata, []byte, error) {
	return makeThumbnailWithOptions(raw, 320, 84)
}

// scaleInto box-averages src into dst (w×h) with transparency composited on
// white. The concrete-type fast paths avoid the per-sample At()/RGBA()
// interface calls that dominate thumbnail CPU on large photos.
func scaleInto(dst *image.RGBA, src image.Image, w, h int) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || w <= 0 || h <= 0 {
		return
	}
	switch typed := src.(type) {
	case *image.RGBA:
		scaleRGBA(dst, typed, w, h)
	case *image.NRGBA:
		scaleNRGBA(dst, typed, w, h)
	case *image.YCbCr:
		scaleYCbCr(dst, typed, w, h)
	default:
		for y := range h {
			sy0, sy1 := y*sh/h, (y+1)*sh/h
			if sy1 == sy0 {
				sy1 = min(sy0+1, sh)
			}
			for x := range w {
				sx0, sx1 := x*sw/w, (x+1)*sw/w
				if sx1 == sx0 {
					sx1 = min(sx0+1, sw)
				}
				var r, g, bb, count uint64
				for sy := sy0; sy < sy1; sy++ {
					for sx := sx0; sx < sx1; sx++ {
						rr, gg, bbb, aa := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
						r += uint64(rr + 65535 - aa)
						g += uint64(gg + 65535 - aa)
						bb += uint64(bbb + 65535 - aa)
						count += 257
					}
				}
				dst.SetRGBA(x, y, color.RGBA{R: uint8(min(r/count, 255)), G: uint8(min(g/count, 255)), B: uint8(min(bb/count, 255)), A: 255})
			}
		}
	}
}

// compositeWhiteStraight averages straight-alpha samples composited on white.
// r/g/b already hold Σ(channel*alpha) and a holds Σalpha, so each channel is
// (Σ(c*a) + 255*(255n - Σa)) / (255n), matching the per-sample RGBA() path.
func compositeWhiteStraight(r, g, b, a, n uint64) color.RGBA {
	if n == 0 {
		return color.RGBA{A: 255}
	}
	scale := n * 255
	opaque := 255 * (scale - a)
	return color.RGBA{
		R: uint8(min((r+opaque)/scale, 255)),
		G: uint8(min((g+opaque)/scale, 255)),
		B: uint8(min((b+opaque)/scale, 255)),
		A: 255,
	}
}

// compositeWhitePremul averages premultiplied 8-bit samples composited on
// white: each sample contributes premul + (255 - alpha).
func compositeWhitePremul(r, g, b, a, n uint64) color.RGBA {
	if n == 0 {
		return color.RGBA{A: 255}
	}
	white := 255 * n
	bg := white - a
	return color.RGBA{
		R: uint8(min((r+bg)/n, 255)),
		G: uint8(min((g+bg)/n, 255)),
		B: uint8(min((b+bg)/n, 255)),
		A: 255,
	}
}

func scaleRGBA(dst *image.RGBA, src *image.RGBA, w, h int) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	for y := range h {
		sy0, sy1 := y*sh/h, (y+1)*sh/h
		if sy1 == sy0 {
			sy1 = min(sy0+1, sh)
		}
		for x := range w {
			sx0, sx1 := x*sw/w, (x+1)*sw/w
			if sx1 == sx0 {
				sx1 = min(sx0+1, sw)
			}
			var r, g, bb, a uint64
			for sy := sy0; sy < sy1; sy++ {
				line := src.Pix[src.PixOffset(b.Min.X+sx0, b.Min.Y+sy):]
				for sx := sx0; sx < sx1; sx++ {
					i := (sx - sx0) * 4
					r += uint64(line[i])
					g += uint64(line[i+1])
					bb += uint64(line[i+2])
					a += uint64(line[i+3])
				}
			}
			n := uint64((sx1 - sx0) * (sy1 - sy0))
			dst.SetRGBA(x, y, compositeWhitePremul(r, g, bb, a, n))
		}
	}
}

// scaleNRGBA averages straight-alpha NRGBA pixels composited on white.
func scaleNRGBA(dst *image.RGBA, src *image.NRGBA, w, h int) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	for y := range h {
		sy0, sy1 := y*sh/h, (y+1)*sh/h
		if sy1 == sy0 {
			sy1 = min(sy0+1, sh)
		}
		for x := range w {
			sx0, sx1 := x*sw/w, (x+1)*sw/w
			if sx1 == sx0 {
				sx1 = min(sx0+1, sw)
			}
			var r, g, bb, a uint64
			for sy := sy0; sy < sy1; sy++ {
				line := src.Pix[src.PixOffset(b.Min.X+sx0, b.Min.Y+sy):]
				for sx := sx0; sx < sx1; sx++ {
					i := (sx - sx0) * 4
					alpha := uint64(line[i+3])
					r += uint64(line[i]) * alpha
					g += uint64(line[i+1]) * alpha
					bb += uint64(line[i+2]) * alpha
					a += alpha
				}
			}
			n := uint64((sx1 - sx0) * (sy1 - sy0))
			dst.SetRGBA(x, y, compositeWhiteStraight(r, g, bb, a, n))
		}
	}
}

func scaleYCbCr(dst *image.RGBA, src *image.YCbCr, w, h int) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	for y := range h {
		sy0, sy1 := y*sh/h, (y+1)*sh/h
		if sy1 == sy0 {
			sy1 = min(sy0+1, sh)
		}
		for x := range w {
			sx0, sx1 := x*sw/w, (x+1)*sw/w
			if sx1 == sx0 {
				sx1 = min(sx0+1, sw)
			}
			var r, g, bb, count uint64
			for sy := sy0; sy < sy1; sy++ {
				py := b.Min.Y + sy
				yRow := src.YOffset(b.Min.X, py)
				for sx := sx0; sx < sx1; sx++ {
					px := b.Min.X + sx
					ci := src.COffset(px, py)
					rr, gg, bbb := color.YCbCrToRGB(src.Y[yRow+sx], src.Cb[ci], src.Cr[ci])
					r += uint64(rr)
					g += uint64(gg)
					bb += uint64(bbb)
					count++
				}
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(r / count), G: uint8(g / count), B: uint8(bb / count), A: 255})
		}
	}
}

func makeThumbnailWithOptions(raw []byte, maxSize, quality int) (mediaMetadata, []byte, error) {
	if maxSize <= 0 {
		maxSize = 320
	}
	if quality < 1 || quality > 100 {
		quality = 84
	}
	cfg, kind, err := imageHeader(raw)
	if err != nil {
		return mediaMetadata{}, nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return mediaMetadata{}, nil, errInvalid("图片内容损坏")
	}
	w, h := cfg.Width, cfg.Height
	longest := max(w, h)
	if longest > maxSize {
		w = max(1, maxSize*w/longest)
		h = max(1, maxSize*h/longest)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	scaleInto(dst, src, w, h)
	var buf bytes.Buffer
	if err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
		return mediaMetadata{}, nil, err
	}
	return mediaMetadata{Format: kind, Width: cfg.Width, Height: cfg.Height}, buf.Bytes(), nil
}

// fetchMedia returns media metadata, thumbnail bytes, and the object id used
// as the thumbnail cache validator.
func (s *Service) fetchMedia(r *http.Request, thumb bool) (mediaMetadata, []byte, string, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	var meta mediaMetadata
	o, ae := s.appObject(ctx, uid, r.PathValue("id"))
	if ae != nil {
		return meta, nil, "", ae
	}
	var policyOptionsJSON string
	if err := s.database.QueryRow(ctx, "SELECT options_json FROM storage_policies WHERE id = ?", o.policy).Scan(&policyOptionsJSON); err != nil && err != sql.ErrNoRows {
		return meta, nil, "", statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取存储策略失败", true)
	}
	policyOpts := storage.ParseUploadOptionsJSON(policyOptionsJSON)
	if thumb && !policyOpts.ThumbEnabled {
		return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "当前存储策略已关闭缩略图", false)
	}
	thumbMaxSize, thumbQuality := int(policyOpts.ThumbMaxSize), int(policyOpts.ThumbQuality)
	isImage := o.node.FileType == "image"
	isAudio := !isImage && (o.node.MediaKind == "audio" || strings.HasPrefix(strings.ToLower(o.node.MimeType), "audio/"))
	isVideo := !isImage && !isAudio && (o.node.FileType == "video" || o.node.MediaKind == "video" || strings.HasPrefix(strings.ToLower(o.node.MimeType), "video/"))
	if !isImage && !isAudio && !isVideo {
		return meta, nil, "", errInvalid("请选择图片或音视频文件")
	}
	var obj string
	if err := s.database.QueryRow(ctx, `SELECT n.object_id FROM nodes n JOIN objects o ON o.id=n.object_id WHERE n.id=? AND n.owner_id=? AND n.deleted_at IS NULL AND o.storage_key=?`, o.node.ID, uid, o.key).Scan(&obj); err != nil {
		return meta, nil, "", errNotFound()
	}
	if thumb {
		data, err := s.loadThumbnailSingleflight(ctx, o, obj, isImage, isAudio, isVideo, thumbMaxSize, thumbQuality)
		if err != nil {
			return meta, nil, "", err
		}
		return meta, data, obj, nil
	}
	return s.fetchMediaDirect(ctx, o, obj, false, isImage, isAudio, isVideo, thumbMaxSize, thumbQuality)
}

const (
	thumbL1TTL = 30 * time.Minute
	thumbL2TTL = 24 * time.Hour
)

func (s *Service) loadThumbnailSingleflight(ctx context.Context, o *appObject, obj string, isImage, isAudio, isVideo bool, thumbMaxSize, thumbQuality int) ([]byte, error) {
	loader := func(loadCtx context.Context) ([]byte, error) {
		_, data, _, err := s.fetchMediaDirect(loadCtx, o, obj, true, isImage, isAudio, isVideo, thumbMaxSize, thumbQuality)
		if err != nil {
			return nil, err
		}
		return data, nil
	}
	if c := s.getCache(); c != nil {
		return c.GetOrLoad(ctx, "thumb:"+obj, thumbL1TTL, thumbL2TTL, loader)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ch := s.thumbSF.DoChan(obj, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		data, err := loader(loadCtx)
		if err != nil {
			return nil, err
		}
		cp := make([]byte, len(data))
		copy(cp, data)
		return cp, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		src := res.Val.([]byte)
		cp := make([]byte, len(src))
		copy(cp, src)
		return cp, nil
	}
}

func (s *Service) fetchMediaDirect(ctx context.Context, o *appObject, obj string, thumb, isImage, isAudio, isVideo bool, thumbMaxSize, thumbQuality int) (mediaMetadata, []byte, string, error) {
	var meta mediaMetadata
	var cached string
	var jpegData []byte
	err := s.database.QueryRow(ctx, "SELECT metadata_json,thumbnail FROM file_media WHERE object_id=?", obj).Scan(&cached, &jpegData)
	if err == nil {
		if err = json.Unmarshal([]byte(cached), &meta); err != nil {
			return meta, nil, "", err
		}
		if thumb && len(jpegData) == 0 {
			if isVideo {
				return s.backfillVideoThumbnail(ctx, o, obj, meta, thumbMaxSize, thumbQuality)
			}
			if isAudio {
				return s.backfillAudioThumbnail(ctx, o, obj, meta, thumbMaxSize, thumbQuality)
			}
			return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "音频未包含封面", false)
		}
		return meta, jpegData, obj, nil
	}
	if err != sql.ErrNoRows {
		return meta, nil, "", err
	}
	if isImage {
		if o.size > imageMax {
			return meta, nil, "", errInvalid("图片超过 32 MiB")
		}
		if err = imageSlot(ctx); err != nil {
			return meta, nil, "", err
		}
		defer func() { <-imageSlots }()
		data, err := o.read(ctx, 0, o.size)
		if err != nil {
			return meta, nil, "", err
		}
		meta, jpegData, err = makeThumbnailWithOptions(data, thumbMaxSize, thumbQuality)
		if err != nil {
			return meta, nil, "", err
		}
	} else if isAudio {
		if probed, probeErr := o.probeMedia(ctx); probeErr == nil {
			meta = probed
		} else {
			meta.Format = strings.TrimPrefix(strings.ToLower(path.Ext(o.node.DisplayName)), ".")
			if meta.Format == "" {
				meta.Format = "audio"
			}
		}
		coverBytes, tags := extractAudioCover(newObjectReadSeeker(ctx, o), o.size, o.node.DisplayName, o.node.MimeType)
		meta.Title = tags.Title
		meta.Artist = tags.Artist
		meta.Album = tags.Album
		if len(coverBytes) > 0 {
			if err = imageSlot(ctx); err != nil {
				return meta, nil, "", err
			}
			func() {
				defer func() { <-imageSlots }()
				if isWebP(coverBytes) {
					if len(coverBytes) <= 4<<20 {
						jpegData = coverBytes
						meta.HasCover = true
					}
					return
				}
				if _, thumbData, thumbErr := makeThumbnailWithOptions(coverBytes, thumbMaxSize, thumbQuality); thumbErr == nil && len(thumbData) > 0 {
					jpegData = thumbData
					meta.HasCover = true
				}
			}()
		}
		if len(jpegData) == 0 {
			meta.CoverAttempted = true
		}
	} else if isVideo {
		if !thumb {
			meta, err = o.probeMedia(ctx)
			if err != nil {
				return meta, nil, "", err
			}
		} else {
			if probed, probeErr := o.probeMedia(ctx); probeErr == nil {
				meta = probed
			} else {
				meta.Format = strings.TrimPrefix(strings.ToLower(path.Ext(o.node.DisplayName)), ".")
				if meta.Format == "" {
					meta.Format = "video"
				}
			}
			res, err := s.extractVideoThumbnail(ctx, o, &meta, thumbMaxSize, thumbQuality)
			if err != nil {
				return meta, nil, "", err
			}
			if len(res.data) > 0 {
				applyVideoThumbMeta(&meta, res)
				jpegData = res.data
				encoded, err := json.Marshal(meta)
				if err != nil {
					return meta, nil, "", err
				}
				if _, err = s.database.Exec(ctx, `INSERT INTO file_media(object_id,metadata_json,thumbnail) VALUES(?,?,?) ON CONFLICT(object_id) DO UPDATE SET metadata_json=excluded.metadata_json,thumbnail=excluded.thumbnail`, obj, string(encoded), jpegData); err != nil {
					return meta, nil, "", err
				}
				return meta, jpegData, obj, nil
			}
			if res.ffmpegMissing {
				return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "当前环境未安装 ffmpeg，暂无法生成视频封面", false)
			}
			if res.attempted {
				meta.CoverAttempted = true
				encoded, err := json.Marshal(meta)
				if err != nil {
					return meta, nil, "", err
				}
				if _, err = s.database.Exec(ctx, `INSERT INTO file_media(object_id,metadata_json,thumbnail) VALUES(?,?,?) ON CONFLICT(object_id) DO UPDATE SET metadata_json=CASE WHEN file_media.thumbnail IS NULL OR length(file_media.thumbnail)=0 THEN excluded.metadata_json ELSE file_media.metadata_json END,thumbnail=CASE WHEN file_media.thumbnail IS NULL OR length(file_media.thumbnail)=0 THEN excluded.thumbnail ELSE file_media.thumbnail END`, obj, string(encoded), nil); err != nil {
					return meta, nil, "", err
				}
			}
			return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "视频暂无法生成封面", false)
		}
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return meta, nil, "", err
	}
	_, err = s.database.Exec(ctx, `INSERT INTO file_media(object_id,metadata_json,thumbnail) VALUES(?,?,?) ON CONFLICT(object_id) DO NOTHING`, obj, string(encoded), jpegData)
	if err != nil {
		return meta, nil, "", err
	}
	if len(jpegData) > 0 {
		if c := s.getCache(); c != nil {
			c.Set(ctx, "thumb:"+obj, jpegData, thumbL1TTL, thumbL2TTL)
		}
	}
	if thumb && len(jpegData) == 0 {
		if isVideo {
			return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "视频暂无法生成封面", false)
		}
		return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "音频未包含封面", false)
	}
	return meta, jpegData, obj, nil
}

func (s *Service) mediaInfo(r *http.Request) (any, error) {
	meta, _, _, err := s.fetchMedia(r, false)
	return meta, err
}

// etagMatches applies RFC 9110 If-None-Match semantics for the single validator
// this handler emits, including the `*` wildcard.
func etagMatches(header, etag string) bool {
	if etag == "" || strings.TrimSpace(header) == "" {
		return false
	}
	for candidate := range strings.SplitSeq(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || candidate == etag || strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

func (s *Service) thumbnail(w http.ResponseWriter, r *http.Request) {
	_, data, objectID, err := s.fetchMedia(r, true)
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "缩略图生成失败"))
		return
	}
	contentType := "image/jpeg"
	if isWebP(data) {
		contentType = "image/webp"
	}
	etag := `"thumb-` + objectID + `"`
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("ETag", etag)
	if etagMatches(strings.Join(r.Header.Values("If-None-Match"), ","), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method != "HEAD" {
		uid := domain.PrincipalFromContext(r.Context()).UserID
		_, _ = httpwrap.ThrottleDownload(r, s.database, uid, w).Write(data)
	}
}

func (s *Service) editImage(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	n, _, ae := s.loadOwnedNode(ctx, uid, r.PathValue("id"), false)
	if ae != nil {
		return nil, ae
	}
	if n.Kind != "file" || n.FileType != "image" {
		return nil, errInvalid("请选择图片")
	}
	if n.Locked {
		return nil, errConflict("图片已锁定")
	}
	if match := strings.Trim(r.Header.Get("If-Match"), "\""); match == "" || match != n.ETag && match != strconv.Itoa(n.Version) {
		return nil, statusErr(412, domain.CodeVersionConflict, "图片版本已变化，请重新打开", false)
	}
	if err := imageSlot(ctx); err != nil {
		return nil, err
	}
	defer func() { <-imageSlots }()
	raw, err := io.ReadAll(io.LimitReader(r.Body, imageMax+1))
	if err != nil || len(raw) > imageMax {
		return nil, errInvalid("图片读取失败或超过 32 MiB")
	}
	_, kind, err := imageHeader(raw)
	if err != nil {
		return nil, err
	}
	name := strings.ToLower(n.DisplayName)
	if !(kind == "png" && strings.HasSuffix(name, ".png") || kind == "jpeg" && (strings.HasSuffix(name, ".jpg") || strings.HasSuffix(name, ".jpeg"))) {
		return nil, errInvalid("请保存为与原图相同的 JPEG 或 PNG 格式")
	}
	if _, _, err = image.Decode(bytes.NewReader(raw)); err != nil {
		return nil, errInvalid("图片内容损坏")
	}
	_, err = s.StoreStream(ctx, StreamWrite{User: uid, Parent: n.ParentID, Policy: n.PolicyID, Existing: n, Name: n.DisplayName, Mime: "image/" + kind, Source: "image_edit", Size: int64(len(raw))}, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	updated, _, ae := s.loadOwnedNode(ctx, uid, n.ID, false)
	if ae != nil {
		return nil, ae
	}
	return updated, nil
}
