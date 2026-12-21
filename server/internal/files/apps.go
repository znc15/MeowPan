package files

import (
	"context"
	"io"
	"net/http"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// The job runner imports files for stream writes.
type fileAppRunner interface {
	RegisterHandler(string, func(context.Context, map[string]any) error)
	NotifyChange(context.Context, string, bool)
}

func (s *Service) registerFileApps(mux *http.ServeMux) {
	if runner, ok := s.jobs.(fileAppRunner); ok {
		runner.RegisterHandler("compress", s.archiveJob)
		runner.RegisterHandler("extract", s.archiveJob)
	}
	read := s.authSvc.RequireAuth
	write := func(f http.HandlerFunc) http.Handler { return read(s.authSvc.RequireCSRF(f)) }
	mux.Handle("POST /api/v1/files/compress", write(httpwrap.Endpoint(202, s.queueArchive)))
	mux.Handle("POST /api/v1/files/extract", write(httpwrap.Endpoint(202, s.queueArchive)))
	mux.Handle("GET /api/v1/files/{id}/archive", read(httpwrap.Endpoint(200, s.listArchive)))
	mux.Handle("GET /api/v1/files/{id}/ebook", read(httpwrap.Endpoint(200, s.ebook)))
	mux.Handle("GET /api/v1/files/{id}/media", read(httpwrap.Endpoint(200, s.mediaInfo)))
	mux.Handle("GET /api/v1/files/{id}/thumbnail", read(http.HandlerFunc(s.thumbnail)))
	mux.Handle("POST /api/v1/files/{id}/image", write(httpwrap.Endpoint(200, s.editImage)))
	mux.Handle("GET /api/v1/files/{id}/office", read(httpwrap.Endpoint(200, s.officeOptions)))
	mux.Handle("POST /api/v1/files/{id}/office", write(httpwrap.Endpoint(201, s.startOffice)))
	mux.HandleFunc("GET /api/v1/wopi/files/{id}", s.wopi)
	mux.HandleFunc("POST /api/v1/wopi/files/{id}", s.wopi)
	mux.HandleFunc("GET /api/v1/wopi/files/{id}/contents", s.wopi)
	mux.HandleFunc("POST /api/v1/wopi/files/{id}/contents", s.wopi)
}

type appObject struct {
	node   *domain.NodeDTO
	driver domain.StorageDriver
	key    string
	size   int64
	policy string
}

func (s *Service) appObject(ctx context.Context, uid, id string) (*appObject, *domain.APIError) {
	n, policy, key, size, _, ae := s.loadObjectForNode(ctx, uid, id)
	if ae != nil {
		return nil, ae
	}
	d, ae := domain.DriverForIO(ctx, s.storageReg, policy)
	if ae != nil {
		return nil, ae
	}
	return &appObject{node: n, driver: d, key: key, size: size, policy: policy}, nil
}
func (o *appObject) open(ctx context.Context, offset, length int64) (io.ReadCloser, error) {
	rc, _, err := o.driver.OpenRange(ctx, o.key, offset, length)
	if err != nil || rc == nil {
		return nil, errStorageUnavailable("读取文件失败")
	}
	return rc, nil
}
func (o *appObject) read(ctx context.Context, offset, length int64) ([]byte, error) {
	rc, err := o.open(ctx, offset, length)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b := make([]byte, length)
	if _, err = io.ReadFull(rc, b); err != nil {
		return nil, errStorageUnavailable("读取文件不完整")
	}
	return b, nil
}
