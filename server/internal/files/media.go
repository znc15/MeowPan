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
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type mediaMetadata struct {
	Format     string   `json:"format"`
	Width      int      `json:"width,omitempty"`
	Height     int      `json:"height,omitempty"`
	Duration   *float64 `json:"duration_seconds,omitempty"`
	Channels   int      `json:"channels,omitempty"`
	SampleRate int      `json:"sample_rate,omitempty"`
	Codec      string   `json:"codec,omitempty"`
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
	if longest > 320 {
		w = max(1, 320*w/longest)
		h = max(1, 320*h/longest)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	bounds := src.Bounds()
	// Average the source area of each pixel, compositing transparency on white.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, b, count uint64
			for sy := y * cfg.Height / h; sy < (y+1)*cfg.Height/h; sy++ {
				for sx := x * cfg.Width / w; sx < (x+1)*cfg.Width/w; sx++ {
					rr, gg, bb, aa := src.At(bounds.Min.X+sx, bounds.Min.Y+sy).RGBA()
					r += uint64(rr + 65535 - aa)
					g += uint64(gg + 65535 - aa)
					b += uint64(bb + 65535 - aa)
					count += 257
				}
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(r / count), G: uint8(g / count), B: uint8(b / count), A: 255})
		}
	}
	var buf bytes.Buffer
	if err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 84}); err != nil {
		return mediaMetadata{}, nil, err
	}
	return mediaMetadata{Format: kind, Width: cfg.Width, Height: cfg.Height}, buf.Bytes(), nil
}

func (s *Service) fetchMedia(r *http.Request, thumb bool) (mediaMetadata, []byte, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	var meta mediaMetadata
	o, ae := s.appObject(ctx, uid, r.PathValue("id"))
	if ae != nil {
		return meta, nil, ae
	}
	isImage := o.node.FileType == "image"
	if !isImage && (thumb || o.node.FileType != "video") {
		return meta, nil, errInvalid("请选择图片或音视频文件")
	}
	var obj string
	if err := s.database.QueryRow(ctx, `SELECT n.object_id FROM nodes n JOIN objects o ON o.id=n.object_id WHERE n.id=? AND n.owner_id=? AND n.deleted_at IS NULL AND o.storage_key=?`, o.node.ID, uid, o.key).Scan(&obj); err != nil {
		return meta, nil, errNotFound()
	}
	var cached string
	var jpegData []byte
	err := s.database.QueryRow(ctx, "SELECT metadata_json,thumbnail FROM file_media WHERE object_id=?", obj).Scan(&cached, &jpegData)
	if err == nil {
		err = json.Unmarshal([]byte(cached), &meta)
		return meta, jpegData, err
	}
	if err != sql.ErrNoRows {
		return meta, nil, err
	}
	if isImage {
		if o.size > imageMax {
			return meta, nil, errInvalid("图片超过 32 MiB")
		}
		if err = imageSlot(ctx); err != nil {
			return meta, nil, err
		}
		defer func() { <-imageSlots }()
		data, err := o.read(ctx, 0, o.size)
		if err != nil {
			return meta, nil, err
		}
		meta, jpegData, err = makeThumbnail(data)
		if err != nil {
			return meta, nil, err
		}
	} else {
		meta, err = o.probeMedia(ctx)
		if err != nil {
			return meta, nil, err
		}
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return meta, nil, err
	}
	_, err = s.database.Exec(ctx, `INSERT INTO file_media(object_id,metadata_json,thumbnail) VALUES(?,?,?) ON CONFLICT(object_id) DO NOTHING`, obj, string(encoded), jpegData)
	return meta, jpegData, err
}

func (s *Service) mediaInfo(r *http.Request) (any, error) {
	meta, _, err := s.fetchMedia(r, false)
	return meta, err
}

func (s *Service) thumbnail(w http.ResponseWriter, r *http.Request) {
	_, data, err := s.fetchMedia(r, true)
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "缩略图生成失败"))
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Type", "image/jpeg")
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
