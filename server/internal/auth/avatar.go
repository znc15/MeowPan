package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	maxAvatarUploadBytes = 4 << 20
	maxAvatarDimension   = 4096
	avatarOutputSize     = 256
	avatarJPEGQuality    = 86
)

func hasAllowedAvatarMagic(raw []byte) bool {
	if len(raw) < 8 {
		return false
	}
	switch {
	case raw[0] == 0xFF && raw[1] == 0xD8 && raw[2] == 0xFF: // JPEG
		return true
	case bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}): // PNG
		return true
	case bytes.HasPrefix(raw, []byte("GIF87a")) || bytes.HasPrefix(raw, []byte("GIF89a")): // GIF
		return true
	default:
		return false
	}
}

func processAvatarImage(raw []byte) ([]byte, *domain.APIError) {
	if len(raw) == 0 {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请上传头像图片", false)
	}
	if len(raw) > maxAvatarUploadBytes {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "头像文件不能超过 4 MiB", false)
	}
	if !hasAllowedAvatarMagic(raw) {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "仅支持 JPEG、PNG 或 GIF 格式的头像", false)
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (kind != "jpeg" && kind != "png" && kind != "gif") {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "仅支持 JPEG、PNG 或 GIF 格式的头像", false)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxAvatarDimension || cfg.Height > maxAvatarDimension {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "头像尺寸不能超过 4096×4096 像素", false)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "头像图片内容损坏", false)
	}

	bounds := src.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	side := min(srcW, srcH)
	cropX := bounds.Min.X + (srcW-side)/2
	cropY := bounds.Min.Y + (srcH-side)/2

	dst := image.NewRGBA(image.Rect(0, 0, avatarOutputSize, avatarOutputSize))
	for y := 0; y < avatarOutputSize; y++ {
		sy0 := y * side / avatarOutputSize
		sy1 := (y + 1) * side / avatarOutputSize
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > side {
			sy1 = side
		}
		for x := 0; x < avatarOutputSize; x++ {
			sx0 := x * side / avatarOutputSize
			sx1 := (x + 1) * side / avatarOutputSize
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > side {
				sx1 = side
			}
			var rSum, gSum, bSum, count uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					rr, gg, bb, aa := src.At(cropX+sx, cropY+sy).RGBA()
					// Composite transparency over white background for JPEG output.
					rSum += uint64(rr + 65535 - aa)
					gSum += uint64(gg + 65535 - aa)
					bSum += uint64(bb + 65535 - aa)
					count += 257
				}
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8(rSum / count),
				G: uint8(gSum / count),
				B: uint8(bSum / count),
				A: 255,
			})
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: avatarJPEGQuality}); err != nil {
		return nil, internalError()
	}
	return buf.Bytes(), nil
}

// SaveUserAvatar validates, crops/resizes to 256x256 JPEG, persists into user_avatars,
// and updates users.avatar_url and users.avatar_updated_at.
func SaveUserAvatar(ctx context.Context, database *db.DB, userID string, rawBytes []byte) (string, *domain.APIError) {
	if database == nil {
		return "", internalError()
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "用户标识无效", false)
	}
	processed, apiErr := processAvatarImage(rawBytes)
	if apiErr != nil {
		return "", apiErr
	}
	sum := sha256.Sum256(processed)
	etag := hex.EncodeToString(sum[:])
	avatarURL := "/api/v1/avatars/" + userID + "?v=" + etag[:12]
	nowStr := formatTime(time.Now())

	err := database.WithTx(ctx, func(tx *db.Tx) error {
		res, err := tx.Exec(ctx, `
			UPDATE users
			SET avatar_url = ?, avatar_updated_at = ?, updated_at = ?
			WHERE id = ?
		`, avatarURL, nowStr, nowStr, userID)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "用户不存在", false)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO user_avatars (user_id, content_type, data, etag, updated_at)
			VALUES (?, 'image/jpeg', ?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET
				content_type = excluded.content_type,
				data = excluded.data,
				etag = excluded.etag,
				updated_at = excluded.updated_at
		`, userID, processed, etag, nowStr)
		return err
	})
	if err != nil {
		return "", apiErrorFrom(err)
	}
	database.InvalidateAvatar(ctx, userID)
	return avatarURL, nil
}

// DeleteUserAvatar removes the stored user avatar and clears users.avatar_url.
func DeleteUserAvatar(ctx context.Context, database *db.DB, userID string) *domain.APIError {
	if database == nil {
		return internalError()
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "用户标识无效", false)
	}
	nowStr := formatTime(time.Now())
	err := database.WithTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM user_avatars WHERE user_id = ?`, userID); err != nil {
			return err
		}
		res, err := tx.Exec(ctx, `
			UPDATE users
			SET avatar_url = '', avatar_updated_at = '', updated_at = ?
			WHERE id = ?
		`, nowStr, userID)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "用户不存在", false)
		}
		return nil
	})
	if err == nil {
		database.InvalidateAvatar(ctx, userID)
	}
	return apiErrorFrom(err)
}

func readUploadedImageBytes(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, *domain.APIError) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(128<<10))
		if err := r.ParseMultipartForm(maxBytes); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "头像文件不能超过 4 MiB", false)
			}
			return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "表单解析失败", false)
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "缺少上传文件字段 file", false)
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
		if err != nil {
			return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "读取头像文件失败", false)
		}
		if int64(len(raw)) > maxBytes {
			return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "头像文件不能超过 4 MiB", false)
		}
		return raw, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "读取头像文件失败", false)
	}
	if int64(len(raw)) > maxBytes {
		return nil, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "头像文件不能超过 4 MiB", false)
	}
	return raw, nil
}

func (s *Service) handleAvatarUpload(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, sessionExpiredError())
		return
	}
	raw, apiErr := readUploadedImageBytes(w, r, maxAvatarUploadBytes)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	avatarURL, apiErr := SaveUserAvatar(r.Context(), s.database, p.UserID, raw)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.InvalidateAvatar(r.Context(), p.UserID)
	user, apiErr := s.GetUserByID(r.Context(), p.UserID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r, "auth.avatar_update", p.UserID, p.Role, "user", p.UserID, map[string]any{"avatar_url": avatarURL})
	httpwrap.WriteJSON(w, r, http.StatusOK, user)
}

func (s *Service) handleAvatarDelete(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, sessionExpiredError())
		return
	}
	if apiErr := DeleteUserAvatar(r.Context(), s.database, p.UserID); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.InvalidateAvatar(r.Context(), p.UserID)
	user, apiErr := s.GetUserByID(r.Context(), p.UserID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.recordAudit(r, "auth.avatar_delete", p.UserID, p.Role, "user", p.UserID, nil)
	httpwrap.WriteJSON(w, r, http.StatusOK, user)
}

func etagMatches(header, etag string) bool {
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

var errAvatarNotFound = errors.New("avatar not found")

func encodeAvatarBlob(contentType, etag string, data []byte) []byte {
	buf := make([]byte, 0, len(contentType)+len(etag)+2+len(data))
	buf = append(buf, contentType...)
	buf = append(buf, '\n')
	buf = append(buf, etag...)
	buf = append(buf, '\n')
	buf = append(buf, data...)
	return buf
}

func decodeAvatarBlob(raw []byte) (contentType, etag string, data []byte, ok bool) {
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

func (s *Service) handleAvatarServe(w http.ResponseWriter, r *http.Request) {
	userID := strings.TrimSpace(r.PathValue("user_id"))
	if userID == "" {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "头像不存在", false))
		return
	}
	var (
		contentType string
		data        []byte
		etag        string
	)
	loadFromDB := func(ctx context.Context) (string, string, []byte, error) {
		var ct, tag string
		var blob []byte
		err := s.database.QueryRow(ctx, `
			SELECT content_type, data, etag
			FROM user_avatars
			WHERE user_id = ?
		`, userID).Scan(&ct, &blob, &tag)
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", nil, errAvatarNotFound
		}
		if err != nil {
			return "", "", nil, err
		}
		return ct, tag, blob, nil
	}

	if c := s.getCache(); c != nil {
		raw, err := c.GetOrLoad(r.Context(), db.AvatarCacheKey(userID), 15*time.Minute, time.Hour, func(loadCtx context.Context) ([]byte, error) {
			ct, tag, blob, err := loadFromDB(loadCtx)
			if err != nil {
				return nil, err
			}
			return encodeAvatarBlob(ct, tag, blob), nil
		})
		if errors.Is(err, errAvatarNotFound) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "头像不存在", false))
			return
		}
		if err != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
		var ok bool
		contentType, etag, data, ok = decodeAvatarBlob(raw)
		if !ok {
			c.Delete(r.Context(), db.AvatarCacheKey(userID))
			var dbErr error
			contentType, etag, data, dbErr = loadFromDB(r.Context())
			if errors.Is(dbErr, errAvatarNotFound) {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "头像不存在", false))
				return
			}
			if dbErr != nil {
				httpwrap.WriteError(w, r, internalError())
				return
			}
		}
	} else {
		var err error
		contentType, etag, data, err = loadFromDB(r.Context())
		if errors.Is(err, errAvatarNotFound) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "头像不存在", false))
			return
		}
		if err != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
	}
	w.Header().Set("ETag", `"`+etag+`"`)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", contentType)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
