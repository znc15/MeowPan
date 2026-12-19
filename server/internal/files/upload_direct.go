package files

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// Only drivers that can independently verify the remote part can offer direct PUTs.
type directPartDriver interface {
	PresignPart(key, uploadID string, partNo int, size int64, ttl time.Duration) (string, error)
	UploadedPart(ctx context.Context, key, uploadID string, partNo int) (domain.CompletedPart, error)
	UploadedObject(ctx context.Context, key string) (*domain.ObjectMeta, error)
}

func (s *Service) registerUploadRoutes(mux *http.ServeMux) {
	auth, csrf := s.authSvc.RequireAuth, s.authSvc.RequireCSRF
	mux.Handle("POST /api/v1/uploads/{id}/parts/{part_no}/sign", auth(csrf(http.HandlerFunc(s.handleSignPart))))
	mux.Handle("POST /api/v1/uploads/{id}/parts/{part_no}/confirm", auth(csrf(http.HandlerFunc(s.handleConfirmPart))))
	mux.Handle("DELETE /api/v1/uploads/pending", auth(csrf(http.HandlerFunc(s.handleCancelPendingUpload))))
}

func (s *Service) directPart(r *http.Request) (*uploadSession, directPartDriver, int, int64, *domain.APIError) {
	u, driver, partNo, ae := s.openPart(r)
	if ae != nil {
		return nil, nil, 0, 0, ae
	}
	d, ok := driver.(directPartDriver)
	if !ok || !u.DirectUpload {
		return nil, nil, 0, 0, errInvalid("当前存储不支持直传")
	}
	size := min(u.ChunkSize, u.TotalSize-int64(partNo-1)*u.ChunkSize)
	if size <= 0 {
		return nil, nil, 0, 0, errInvalid("分片编号无效")
	}
	return u, d, partNo, size, nil
}

func (s *Service) handleSignPart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u, d, partNo, size, ae := s.directPart(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	exp, _ := time.Parse(time.RFC3339Nano, u.ExpiresAt)
	ttl := min(10*time.Minute, time.Until(exp)).Truncate(time.Second)
	if ttl < time.Second {
		httpwrap.WriteError(w, r, errInvalid("上传会话即将过期"))
		return
	}
	signed, err := d.PresignPart(u.StorageKey, u.DriverUploadID, partNo, size, ttl)
	if err != nil {
		httpwrap.WriteError(w, r, errStorageUnavailable("创建分片直传地址失败"))
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"url": signed, "expires_in": int(ttl.Seconds()), "size_bytes": domain.FormatBytesString(size),
	})
}

func (s *Service) handleConfirmPart(w http.ResponseWriter, r *http.Request) {
	u, d, partNo, size, ae := s.directPart(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	part, err := d.UploadedPart(r.Context(), u.StorageKey, u.DriverUploadID, partNo)
	if err != nil {
		s.invalidateProbe(r.Context(), u.PolicyID)
		httpwrap.WriteError(w, r, errStorageUnavailable("查询直传分片失败"))
		return
	}
	if part.PartNo != partNo || part.SizeBytes != size || part.ETag == "" {
		httpwrap.WriteError(w, r, errInvalid("直传分片与上传会话不符"))
		return
	}
	s.confirmPart(w, r, u, part)
}

// The client may lose the creation response before learning its upload ID.
func (s *Service) handleCancelPendingUpload(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		httpwrap.WriteError(w, r, errInvalid("缺少上传请求标识"))
		return
	}
	var id string
	err := s.database.QueryRow(r.Context(), `
		SELECT id FROM upload_sessions WHERE user_id = ? AND create_key = ? AND status = 'open'
	`, p.UserID, key).Scan(&id)
	if err == sql.ErrNoRows {
		httpwrap.WriteNoContent(w, r)
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(500, domain.CodeInternalError, "查询上传会话失败", true))
		return
	}
	r.SetPathValue("id", id)
	s.handleCancelUpload(w, r)
}
