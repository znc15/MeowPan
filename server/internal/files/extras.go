package files

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) registerExtras(mux *http.ServeMux) {
	secure := func(f http.HandlerFunc) http.Handler { return s.authSvc.RequireAuth(s.authSvc.RequireCSRF(f)) }
	mux.Handle("POST /api/v1/files/archive", secure(s.archive))
	mux.Handle("PUT /api/v1/files/{id}/content", secure(httpwrap.Endpoint(200, s.saveContent)))
	mux.Handle("GET /api/v1/direct-links", secure(httpwrap.Endpoint(200, s.listDirectLinks)))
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
		Filename string   `json:"filename"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if len(req.IDs) < 1 || len(req.IDs) > 1000 {
		httpwrap.WriteError(w, r, errInvalid("请选择 1 至 1000 项"))
		return
	}
	ServeArchive(w, r, s.database, s.storageReg, uid, req.IDs, req.Filename)
}

// ServeArchive streams a ZIP for roots already authorized by the calling route.
func ServeArchive(w http.ResponseWriter, r *http.Request, database *db.DB, registry domain.StorageRegistry, uid string, ids []string, filename string) bool {
	ctx := r.Context()
	entries, err := archiveDownloadEntries(ctx, database, uid, ids)
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "查询压缩项目失败"))
		return false
	}
	if filename == "" {
		filename = "MeowPan.zip"
	}
	if !strings.EqualFold(path.Ext(filename), ".zip") {
		filename += ".zip"
	}
	out := &archiveResponse{w: w, filename: sanitizeFilename(filename)}
	if err := writeArchive(ctx, registry, httpwrap.ThrottleDownload(r, database, uid, out), entries); err != nil {
		if out.started {
			// A normal return would terminate the truncated HTTP body successfully.
			panic(http.ErrAbortHandler)
		}
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "生成压缩包失败"))
		return false
	}
	return true
}

// ZIP buffers headers and compressed data. Only the first HTTP write commits the download.
type archiveResponse struct {
	w        http.ResponseWriter
	filename string
	started  bool
}

func (a *archiveResponse) Write(p []byte) (int, error) {
	if !a.started {
		a.w.Header().Set("Content-Type", "application/zip")
		a.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.filename}))
		a.started = true
	}
	return a.w.Write(p)
}

type archiveDownloadEntry struct {
	name, policy, key string
	folder            bool
	size              int64
}

func archiveDownloadEntries(ctx context.Context, database *db.DB, uid string, ids []string) ([]archiveDownloadEntry, error) {
	args := []any{uid}
	for _, id := range ids {
		args = append(args, id)
	}
	// UNION visits overlapping subtrees once, even when a descendant is selected first.
	rows, err := database.Query(ctx, `WITH RECURSIVE tree(id, kind) AS (
		SELECT id, kind FROM nodes WHERE owner_id=? AND deleted_at IS NULL AND id IN (`+placeholders(len(ids))+`)
		UNION
		SELECT n.id, n.kind FROM nodes n JOIN tree t ON n.parent_id=t.id
		WHERE t.kind='folder' AND n.owner_id=? AND n.deleted_at IS NULL
	)
	SELECT n.id, n.parent_id, n.display_name, n.kind='folder', COALESCE(o.policy_id,''),
		COALESCE(o.storage_key,''), COALESCE(NULLIF(o.size_bytes,0),n.size_bytes)
	FROM tree t JOIN nodes n ON n.id=t.id LEFT JOIN objects o ON o.id=n.object_id
	ORDER BY n.parent_id, n.display_name`, append(args, uid)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type node struct {
		id, parent string
		archiveDownloadEntry
	}
	nodes := map[string]*node{}
	children := map[string][]*node{}
	for rows.Next() {
		var n node
		if err := rows.Scan(&n.id, &n.parent, &n.name, &n.folder, &n.policy, &n.key, &n.size); err != nil {
			return nil, err
		}
		if !safeName(n.name) {
			return nil, errInvalid("压缩路径无效")
		}
		if !n.folder && n.policy == "" {
			return nil, errNotFound()
		}
		nodes[n.id] = &n
		children[n.parent] = append(children[n.parent], &n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Only roots share a new directory. Reserve their original names before adding suffixes.
	var roots []*node
	seen := map[string]bool{}
	names := map[string]int{}
	for _, id := range ids {
		n := nodes[id]
		if n == nil {
			return nil, errNotFound()
		}
		if seen[id] || nodes[n.parent] != nil {
			continue
		}
		seen[id] = true
		roots = append(roots, n)
		names[strings.ToLower(n.name)] = 0
	}
	entries := make([]archiveDownloadEntry, 0, len(nodes))
	var walk func(*node, string)
	walk = func(n *node, prefix string) {
		n.name = prefix + n.name
		if n.folder {
			n.name += "/"
		}
		entries = append(entries, n.archiveDownloadEntry)
		for _, child := range children[n.id] {
			walk(child, n.name)
		}
	}
	for _, n := range roots {
		n.name = ArchiveRootName(n.name, n.folder, names)
		walk(n, "")
	}
	return entries, nil
}

// ArchiveRootName assigns unique names for roots sharing a virtual directory.
// Seed names with all original names in lowercase before processing them in order.
func ArchiveRootName(name string, folder bool, names map[string]int) string {
	key := strings.ToLower(name)
	names[key]++
	if names[key] == 1 {
		return name
	}
	ext := path.Ext(name)
	if folder || ext == name {
		ext = ""
	}
	for {
		suffix := " (" + strconv.Itoa(names[key]) + ")"
		if len(ext)+len(suffix) >= 255 {
			ext = ""
		}
		base := strings.TrimSuffix(name, ext)
		if limit := 255 - len(ext) - len(suffix); len(base) > limit {
			base = strings.ToValidUTF8(base[:limit], "")
		}
		candidate := base + suffix + ext
		k := strings.ToLower(candidate)
		if _, reserved := names[k]; !reserved {
			names[k] = 1
			return candidate
		}
		names[key]++
	}
}

func writeArchive(ctx context.Context, registry domain.StorageRegistry, out io.Writer, entries []archiveDownloadEntry) error {
	drivers := map[string]domain.StorageDriver{}
	for _, e := range entries {
		if e.folder || drivers[e.policy] != nil {
			continue
		}
		d, ae := domain.DriverForIO(ctx, registry, e.policy)
		if ae != nil {
			return ae
		}
		drivers[e.policy] = d
	}
	z := zip.NewWriter(out)
	buf := make([]byte, 32<<10)
	for _, e := range entries {
		dst, err := z.Create(e.name)
		if err != nil {
			return err
		}
		if e.folder {
			continue
		}
		rc, total, err := drivers[e.policy].OpenRange(ctx, e.key, 0, e.size)
		if err != nil || rc == nil {
			return errStorageUnavailable("读取存储对象失败")
		}
		if total >= 0 && total != e.size {
			rc.Close()
			return errStorageUnavailable("存储对象大小已变化")
		}
		n, err := io.CopyBuffer(dst, io.LimitReader(rc, e.size), buf)
		closeErr := rc.Close()
		if err != nil || n != e.size || closeErr != nil {
			return errStorageUnavailable("读取文件不完整")
		}
	}
	return z.Close()
}
