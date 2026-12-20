package files

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) accounts(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	uid := p.UserID
	id := r.PathValue("id")
	const query = "SELECT id,name,username,root_path,read_only,enabled,last_used_at,created_at FROM webdav_accounts WHERE user_id=?"
	if r.Method == "GET" {
		return db.Project(ctx, s.database, query+" ORDER BY created_at DESC", uid)
	}
	if p.TokenScope != "" {
		return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "请使用登录会话", false)
	}
	if r.Method == "DELETE" {
		return nil, db.Changed(s.database.Exec(ctx, "DELETE FROM webdav_accounts WHERE id=? AND user_id=?", id, uid))
	}
	var req struct {
		Name, Username, Password string
		Root                     string `json:"root_path"`
		ReadOnly                 *bool  `json:"read_only"`
		Enabled                  *bool
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	name, user, root, hash := strings.TrimSpace(req.Name), req.Username, req.Root, ""
	ro, on := 0, 1
	if r.Method == "PATCH" {
		if req.Password != "" || user != "" {
			return nil, errInvalid("更换凭据请创建新账号")
		}
		if e := s.database.QueryRow(ctx, "SELECT name,username,root_path,read_only,enabled FROM webdav_accounts WHERE id=? AND user_id=?", id, uid).Scan(&name, &user, &root, &ro, &on); e != nil {
			return nil, e
		}
		if req.Name != "" {
			name = strings.TrimSpace(req.Name)
		}
		if req.Root != "" {
			root = req.Root
		}
	} else {
		id = newID("dav")
		if user == "" {
			user = "dav_" + randomKey()[:12]
		}
		if req.Password == "" {
			req.Password = randomKey()
		}
		classes := 0
		for _, test := range []func(rune) bool{unicode.IsUpper, unicode.IsLower, unicode.IsNumber, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }} {
			if strings.IndexFunc(req.Password, test) >= 0 {
				classes++
			}
		}
		if len(req.Password) < 12 || len(req.Password) > 256 || classes < 3 {
			return nil, errInvalid("密码至少 12 位，需包含大小写字母、数字和符号中的三类")
		}
		var e error
		hash, e = auth.HashPassword(req.Password)
		if e != nil {
			return nil, e
		}
	}
	if name == "" || strings.ContainsAny(user, ":/ \\\t\r\n") {
		return nil, errInvalid("账号名称无效")
	}
	if root == "" {
		root = "/"
	}
	root = path.Clean("/" + root)
	if _, e := s.davFind(ctx, uid, root, true); e != nil {
		return nil, errInvalid("根目录无效")
	}
	if req.ReadOnly != nil {
		ro = 0
		if *req.ReadOnly {
			ro = 1
		}
	}
	if req.Enabled != nil {
		on = 0
		if *req.Enabled {
			on = 1
		}
	}
	var e error
	if r.Method == "POST" {
		_, e = s.database.Exec(ctx, "INSERT INTO webdav_accounts(id,user_id,name,username,password_hash,root_path,read_only,enabled,created_at) VALUES(?,?,?,?,?,?,?,?,?)", id, uid, name, user, hash, root, ro, on, domain.NowUTC())
		if e != nil {
			return nil, errConflict("账号创建失败，请更换用户名")
		}
	} else {
		e = s.database.WithTx(ctx, func(tx *db.Tx) error {
			if _, err := tx.Exec(ctx, `DELETE FROM dav_locks WHERE account_id=? AND user_id=? AND EXISTS (
 SELECT 1 FROM webdav_accounts WHERE id=? AND (root_path<>? OR ?=1 OR ?=0))`, id, uid, id, root, ro, on); err != nil {
				return err
			}
			return db.Changed(tx.Exec(ctx, "UPDATE webdav_accounts SET name=?,root_path=?,read_only=?,enabled=? WHERE user_id=? AND id=?", name, root, ro, on, uid, id))
		})
	}
	if e != nil {
		return nil, e
	}
	rows, e := db.Project(ctx, s.database, query+" AND id=?", uid, id)
	if e != nil || len(rows) == 0 {
		return nil, errNotFound()
	}
	if r.Method == "POST" {
		rows[0]["password"] = req.Password
	}
	return rows[0], nil
}

func (s *Service) davFind(ctx context.Context, uid, raw string, folder bool) (string, error) {
	id := "root"
	kind := "folder"
	for _, part := range strings.Split(strings.Trim(raw, "/"), "/") {
		if part == "" {
			continue
		}
		_, name := normalizeName(part)
		if !safeName(name) || kind != "folder" {
			return "", errNotFound()
		}
		if e := s.database.QueryRow(ctx, "SELECT id,kind FROM nodes WHERE owner_id=? AND parent_id=? AND normalized_name=? AND deleted_at IS NULL", uid, id, name).Scan(&id, &kind); e != nil {
			return "", e
		}
	}
	if folder && kind != "folder" {
		return "", errNotFound()
	}
	return id, nil
}

const davMethods = "OPTIONS, PROPFIND, GET, HEAD, PUT, MKCOL, DELETE, MOVE, COPY, LOCK, UNLOCK"

func (s *Service) dav(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("DAV", "1, 2")
	w.Header().Set("Allow", davMethods)
	if r.Method == "OPTIONS" {
		w.WriteHeader(200)
		return
	}
	user, pw, ok := r.BasicAuth()
	ctx := r.Context()
	var account, hash, root string
	var ro bool
	var p domain.Principal
	if !ok || s.database.QueryRow(ctx, `SELECT a.id,a.password_hash,a.root_path,a.read_only,u.id,u.role,u.group_id FROM webdav_accounts a JOIN users u ON u.id=a.user_id WHERE a.username=? AND a.enabled=1 AND u.status='active'`, user).Scan(&account, &hash, &root, &ro, &p.UserID, &p.Role, &p.GroupID) != nil || !auth.VerifyPassword(hash, pw) {
		w.Header().Set("WWW-Authenticate", `Basic realm="MeowPan"`)
		w.WriteHeader(401)
		return
	}
	if ro && r.Method != "GET" && r.Method != "HEAD" && r.Method != "PROPFIND" {
		w.WriteHeader(403)
		return
	}
	if err := s.database.ExpireBenefits(ctx, p.UserID); err != nil {
		w.WriteHeader(503)
		return
	}
	var allowed bool
	if s.database.QueryRow(ctx, "SELECT g.webdav_enabled FROM users u JOIN groups g ON u.group_id=g.id WHERE u.id=?", p.UserID).Scan(&allowed) != nil || !allowed {
		w.WriteHeader(403)
		return
	}
	_, _ = s.database.Exec(ctx, "UPDATE webdav_accounts SET last_used_at=? WHERE id=?", domain.NowUTC(), account)
	uid := p.UserID
	r = r.WithContext(domain.ContextWithPrincipal(ctx, &p))
	resolve := func(u *url.URL) (string, string, bool) {
		if !strings.HasPrefix(u.Path, "/dav/") || u.Host != "" && !strings.EqualFold(u.Host, r.Host) {
			return "", "", false
		}
		rel := strings.Trim(strings.TrimPrefix(u.Path, "/dav/"), "/")
		if rel == "" {
			return root, "", true
		}
		for _, v := range strings.Split(rel, "/") {
			if !safeName(strings.TrimSpace(v)) {
				return "", "", false
			}
		}
		return path.Join(root, rel), path.Base(rel), true
	}
	full, name, ok := resolve(r.URL)
	if !ok {
		w.WriteHeader(403)
		return
	}
	id, e := s.davFind(ctx, uid, full, false)
	if e != nil && e != sql.ErrNoRows {
		if _, ok := e.(*domain.APIError); ok {
			w.WriteHeader(404)
		} else {
			w.WriteHeader(500)
		}
		return
	}
	if e != nil && r.Method != "PUT" && r.Method != "MKCOL" && r.Method != "LOCK" {
		w.WriteHeader(404)
		return
	}
	if name == "" && r.Method != "PROPFIND" && r.Method != "LOCK" && r.Method != "UNLOCK" {
		w.WriteHeader(403)
		return
	}
	proof, ok := s.davIf(r, uid, account, id, resolve)
	if !ok {
		w.WriteHeader(412)
		return
	}
	ctx = context.WithValue(r.Context(), davProofKey{}, proof)
	r = r.WithContext(ctx)
	r.SetPathValue("id", id)
	allowedWrite := func(target string, subtree bool) bool {
		if ae := CheckDAVLock(ctx, s.database, uid, target, subtree); ae != nil {
			httpwrap.WriteError(w, r, ae)
			return false
		}
		return true
	}
	if r.Method == "MOVE" || r.Method == "DELETE" {
		n, _, ae := s.loadOwnedNode(ctx, uid, id, false)
		if ae != nil {
			httpwrap.WriteError(w, r, ae)
			return
		}
		if n.Locked {
			w.WriteHeader(423)
			return
		}
		if !allowedWrite(id, true) || !allowedWrite(n.ParentID, false) {
			return
		}
		if len(proof.tokens) > 0 {
			w = davRemoveWriter{ResponseWriter: w, onSuccess: func() {
				_, _ = s.database.Exec(ctx, `WITH RECURSIVE tree(id) AS (
      SELECT CAST(? AS TEXT) UNION ALL SELECT n.id FROM nodes n JOIN tree t ON n.parent_id=t.id WHERE n.owner_id=?
     ) DELETE FROM dav_locks WHERE user_id=? AND node_id IN (SELECT id FROM tree)`, id, uid, uid)
			}}
		}
	}
	switch r.Method {
	case "PROPFIND":
		s.davList(w, r, uid, id, account)
	case "LOCK":
		s.davLockRequest(w, r, uid, account, id, full, name)
	case "UNLOCK":
		s.davUnlock(w, r, uid, account, id)
	case "GET", "HEAD":
		s.serveDownload(w, r, true)
	case "DELETE":
		s.handleDeleteFile(w, r)
	case "PUT", "MKCOL":
		parent, pe := s.davFind(ctx, uid, path.Dir(full), true)
		if pe != nil {
			w.WriteHeader(409)
			return
		}
		if r.Method == "MKCOL" {
			if e == nil {
				w.WriteHeader(405)
				return
			}
			if !allowedWrite(parent, false) {
				return
			}
			s.handleCreateFolder(w, davBody(r, parent, name))
			return
		}
		in := StreamWrite{User: uid, Parent: parent, Name: name, Source: "webdav", Mime: r.Header.Get("Content-Type"), Size: r.ContentLength}
		status := 201
		if e == nil {
			n, _, ae := s.loadOwnedNode(ctx, uid, id, false)
			if ae != nil || n.Kind != "file" {
				w.WriteHeader(409)
				return
			}
			if match := strings.Trim(r.Header.Get("If-Match"), `"`); match != "" && match != "*" && match != strings.Trim(n.ETag, `"`) {
				w.WriteHeader(412)
				return
			}
			if r.Header.Get("If-None-Match") == "*" {
				w.WriteHeader(412)
				return
			}
			in.Existing = n
			in.Policy = n.PolicyID
			status = 204
		} else if r.Header.Get("If-Match") != "" {
			w.WriteHeader(412)
			return
		}
		if _, e = s.StoreStream(ctx, in, r.Body); e != nil {
			httpwrap.WriteError(w, r, asAPIError(e, 500, domain.CodeInternalError, "写入失败"))
			return
		}
		w.WriteHeader(status)
	case "MOVE", "COPY":
		u, er := url.Parse(r.Header.Get("Destination"))
		if er != nil {
			w.WriteHeader(400)
			return
		}
		dst, leaf, ok := resolve(u)
		if !ok || leaf == "" {
			w.WriteHeader(403)
			return
		}
		parent, er := s.davFind(ctx, uid, path.Dir(dst), true)
		if er != nil {
			w.WriteHeader(409)
			return
		}
		if !allowedWrite(parent, false) {
			return
		}
		if destID, err := s.davFind(ctx, uid, dst, false); err == nil {
			if !allowedWrite(destID, true) {
				return
			}
			w.WriteHeader(412)
			return
		}
		if r.Method == "MOVE" {
			s.handlePatchFile(davMoveWriter{w}, davBody(r, parent, leaf))
		} else {
			s.handleCopyFile(w, davBody(r, parent, leaf))
		}
	default:
		w.WriteHeader(405)
	}
}

type davRemoveWriter struct {
	http.ResponseWriter
	onSuccess func()
}

func (w davRemoveWriter) WriteHeader(code int) {
	if code >= 200 && code < 300 {
		w.onSuccess()
	}
	w.ResponseWriter.WriteHeader(code)
}

type davMoveWriter struct{ http.ResponseWriter }

func (w davMoveWriter) WriteHeader(code int) {
	if code == 200 {
		code = 201
	}
	w.ResponseWriter.WriteHeader(code)
}

func davBody(r *http.Request, parent, name string) *http.Request {
	b, _ := json.Marshal(map[string]string{"parent_id": parent, "display_name": name})
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.ContentLength = int64(len(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Del("Idempotency-Key")
	return r
}

func (s *Service) davList(w http.ResponseWriter, r *http.Request, uid, id, account string) {
	depth := r.Header.Get("Depth")
	if depth != "" && depth != "0" && depth != "1" {
		w.WriteHeader(403)
		return
	}
	ctx := r.Context()
	n := &domain.NodeDTO{ID: id, Kind: "folder", DisplayName: "/", SizeBytes: "0"}
	if id != "root" {
		var ae *domain.APIError
		n, _, ae = s.loadOwnedNode(ctx, uid, id, false)
		if ae != nil {
			w.WriteHeader(404)
			return
		}
	}
	list := []*domain.NodeDTO{n}
	if depth != "0" && n.Kind == "folder" {
		rows, e := s.database.Query(ctx, "SELECT "+nodeSelectColumns+" FROM nodes n WHERE n.owner_id=? AND n.parent_id=? AND n.deleted_at IS NULL", uid, id)
		if e != nil {
			w.WriteHeader(500)
			return
		}
		defer rows.Close()
		for rows.Next() {
			child, _, e := scanNode(rows)
			if e != nil {
				w.WriteHeader(500)
				return
			}
			list = append(list, child)
		}
		if rows.Err() != nil {
			w.WriteHeader(500)
			return
		}
	}
	locks, err := activeDAVLocks(ctx, s.database, uid, id, false)
	if err != nil {
		w.WriteHeader(500)
		return
	}
	childLocks := map[string]davLock{}
	if len(list) > 1 {
		rows, err := s.database.Query(ctx, `SELECT l.node_id,l.account_id,l.token,l.depth,l.expires_at FROM dav_locks l JOIN nodes n ON n.id=l.node_id
  WHERE l.user_id=? AND l.expires_at>? AND n.parent_id=? AND n.deleted_at IS NULL`, uid, time.Now().Unix(), id)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var l davLock
			if rows.Scan(&l.node, &l.account, &l.token, &l.depth, &l.expires) != nil {
				w.WriteHeader(500)
				return
			}
			childLocks[l.node] = l
		}
		if rows.Err() != nil {
			w.WriteHeader(500)
			return
		}
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(207)
	fmt.Fprint(w, xml.Header+`<D:multistatus xmlns:D="DAV:">`)
	for i, v := range list {
		href := strings.TrimRight(r.URL.EscapedPath(), "/")
		if i > 0 {
			href += "/" + url.PathEscape(v.DisplayName)
		}
		kind := ""
		if v.Kind == "folder" {
			href += "/"
			kind = "<D:collection/>"
		}
		t, _ := time.Parse(time.RFC3339Nano, v.UpdatedAt)
		fmt.Fprint(w, "<D:response><D:href>")
		xml.EscapeText(w, []byte(href))
		fmt.Fprint(w, "</D:href><D:propstat><D:prop><D:displayname>")
		xml.EscapeText(w, []byte(v.DisplayName))
		fmt.Fprintf(w, "</D:displayname><D:resourcetype>%s</D:resourcetype><D:getcontentlength>%s</D:getcontentlength><D:getlastmodified>%s</D:getlastmodified><D:getetag>", kind, v.SizeBytes, t.UTC().Format(http.TimeFormat))
		if v.ETag != "" {
			xml.EscapeText(w, []byte(`"`+strings.Trim(v.ETag, `"`)+`"`))
		}
		fmt.Fprint(w, `</D:getetag><D:supportedlock><D:lockentry><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype></D:lockentry></D:supportedlock><D:lockdiscovery>`)
		for _, l := range locks {
			if i > 0 {
				if l.depth == "0" {
					continue
				}
				l.distance++
			}
			l.writeXML(w, href, account)
		}
		if l, ok := childLocks[v.ID]; ok {
			l.writeXML(w, href, account)
		}
		fmt.Fprint(w, "</D:lockdiscovery></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>")
	}
	fmt.Fprint(w, "</D:multistatus>")
}
