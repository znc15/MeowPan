package files

import (
	"archive/zip"
	"crypto/rand"
	"encoding/base64"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

func (s *Service) registerExtras(mux *http.ServeMux) {
	secure := func(f http.HandlerFunc) http.Handler { return s.authSvc.RequireAuth(s.authSvc.RequireCSRF(f)) }
	mux.Handle("POST /api/v1/files/archive", secure(s.archive))
	mux.Handle("PUT /api/v1/files/{id}/content", secure(httpwrap.Endpoint(200, s.saveContent)))
	mux.Handle("GET /api/v1/files/{id}/direct-links", secure(httpwrap.Endpoint(200, s.links)))
	mux.Handle("POST /api/v1/files/{id}/direct-links", secure(httpwrap.Endpoint(201, s.links)))
	mux.Handle("DELETE /api/v1/direct-links/{id}", secure(httpwrap.Endpoint(204, s.links)))
	mux.HandleFunc("GET /d/{token}/{filename...}", s.direct)
	mux.Handle("GET /api/v1/webdav/accounts", secure(httpwrap.Endpoint(200, s.accounts)))
	mux.Handle("POST /api/v1/webdav/accounts", secure(httpwrap.Endpoint(201, s.accounts)))
	mux.Handle("PATCH /api/v1/webdav/accounts/{id}", secure(httpwrap.Endpoint(200, s.accounts)))
	mux.Handle("DELETE /api/v1/webdav/accounts/{id}", secure(httpwrap.Endpoint(204, s.accounts)))
	mux.HandleFunc("/dav/", s.dav)
}

func (s *Service) downloads(w http.ResponseWriter, r *http.Request) bool {
	st, e := db.Settings(r.Context(), s.database, s.cfg)
	if e != nil || !st.DownloadEnabled {
		httpwrap.WriteError(w, r, domain.NewAPIError(403, domain.CodePermissionDenied, "下载已关闭", false))
		return false
	}
	return true
}

func randomKey() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Service) links(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	id := r.PathValue("id")
	if r.Method == "DELETE" {
		return nil, db.Changed(s.database.Exec(ctx, "UPDATE direct_links SET revoked_at=? WHERE user_id=? AND id=? AND revoked_at IS NULL", domain.NowUTC(), uid, id))
	}
	n, _, ae := s.loadOwnedNode(ctx, uid, id, false)
	if ae != nil {
		return nil, ae
	}
	if n.Kind != "file" && n.Kind != "folder" {
		return nil, errInvalid("请选择文件或目录")
	}
	query := "SELECT id,node_id,token,downloads,max_downloads,expires_at,created_at FROM direct_links WHERE node_id=? AND user_id=? AND revoked_at IS NULL"
	args := []any{id, uid}
	if r.Method == "POST" {
		st, e := db.Settings(ctx, s.database, s.cfg)
		if e != nil {
			return nil, e
		}
		if !st.PublicShareEnabled || !st.DownloadEnabled || !s.directSharingAllowed(ctx, uid) {
			return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "分享或下载已关闭", false)
		}
		if n.Kind == "folder" {
			if _, ok := s.directFolderPolicy(ctx, uid, id, n.PolicyID, s.directPolicies(ctx, uid)); !ok {
				return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "当前目录的存储策略不支持直链", false)
			}
		}
		var req struct {
			Max    int64  `json:"max_downloads"`
			Expiry string `json:"expires_at"`
		}
		if ae = decodeOptionalJSON(r, &req); ae != nil {
			return nil, ae
		}
		if req.Max < 0 {
			return nil, errInvalid("下载上限无效")
		}
		if n.Kind == "folder" && req.Expiry == "" {
			req.Expiry = time.Now().Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)
		}
		exp, e := db.Expiry(req.Expiry)
		if e != nil {
			return nil, e
		}
		token := randomKey()
		link := config.SecretID("link", token)
		enc, e := s.cfg.Seal(token, link)
		if e != nil {
			return nil, e
		}
		_, e = s.database.Exec(ctx, "INSERT INTO direct_links(id,node_id,user_id,token,max_downloads,expires_at,created_at) VALUES(?,?,?,?,?,?,?)", link, id, uid, enc, req.Max, exp, domain.NowUTC())
		if e != nil {
			return nil, e
		}
		query += " AND id=?"
		args = append(args, link)
	}
	rows, e := db.Project(ctx, s.database, query+" ORDER BY created_at DESC", args...)
	if e != nil {
		return nil, e
	}
	for _, v := range rows {
		token, e := s.cfg.OpenSecret(v["token"].(string), v["id"].(string))
		if e != nil {
			return nil, e
		}
		address := strings.TrimRight(s.cfg.BaseURL, "/") + "/d/" + token + "/"
		if n.Kind == "file" {
			address += url.PathEscape(n.DisplayName)
		}
		v["url"] = address
		delete(v, "token")
	}
	if r.Method == "POST" && len(rows) > 0 {
		return rows[0], nil
	}
	return rows, nil
}

func (s *Service) archive(w http.ResponseWriter, r *http.Request) {
	if !s.downloads(w, r) {
		return
	}
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	var req struct {
		IDs      []string `json:"node_ids"`
		Filename string
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if len(req.IDs) < 1 || len(req.IDs) > 1000 {
		httpwrap.WriteError(w, r, errInvalid("请选择 1 至 1000 项"))
		return
	}
	type entry struct {
		id, name string
		folder   bool
	}
	entries := []entry{}
	seen := map[string]bool{}
	paths := map[string]bool{}
	var walk func(string, string) *domain.APIError
	walk = func(id, prefix string) *domain.APIError {
		if seen[id] {
			return nil
		}
		seen[id] = true
		n, _, ae := s.loadOwnedNode(ctx, uid, id, false)
		if ae != nil {
			return ae
		}
		if !safeName(n.DisplayName) {
			return errInvalid("压缩路径无效")
		}
		name := prefix + n.DisplayName
		if paths[name] {
			return errConflict("存在重复的压缩路径")
		}
		paths[name] = true
		folder := n.Kind == "folder"
		if folder {
			name += "/"
		}
		entries = append(entries, entry{id, name, folder})
		if folder {
			rows, e := db.Project(ctx, s.database, "SELECT id FROM nodes WHERE parent_id=? AND owner_id=? AND deleted_at IS NULL ORDER BY display_name", id, uid)
			if e != nil {
				return errNotFound()
			}
			for _, v := range rows {
				if ae := walk(v["id"].(string), name); ae != nil {
					return ae
				}
			}
		}
		return nil
	}
	for _, id := range req.IDs {
		if ae := walk(id, ""); ae != nil {
			httpwrap.WriteError(w, r, ae)
			return
		}
	}
	if req.Filename == "" {
		req.Filename = "MeowPan.zip"
	}
	if !strings.EqualFold(path.Ext(req.Filename), ".zip") {
		req.Filename += ".zip"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": sanitizeFilename(req.Filename)}))
	z := zip.NewWriter(httpwrap.ThrottleDownload(r, s.database, uid, w))
	for _, v := range entries {
		dst, e := z.Create(v.name)
		if e != nil {
			return
		}
		if v.folder {
			continue
		}
		_, policy, key, size, _, ae := s.loadObjectForNode(ctx, uid, v.id)
		if ae != nil {
			return
		}
		d, _, ae := s.storageReg.DriverForPolicy(ctx, policy)
		if ae != nil {
			return
		}
		rc, _, e := d.OpenRange(ctx, key, 0, size)
		if e != nil {
			return
		}
		_, e = io.CopyN(dst, rc, size)
		rc.Close()
		if e != nil {
			return
		}
	}
	_ = z.Close()
}
