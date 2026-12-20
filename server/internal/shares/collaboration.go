package shares

import (
	"context"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
)

func stale() *domain.APIError {
	return statusErr(412, domain.CodeVersionConflict, "分享权限或文件版本已变化，请刷新后重试", false)
}

func (s *Service) authorizeWrite(r *http.Request, id string, action mask) (*publicShareContext, *domain.NodeDTO, *domain.APIError) {
	if id == "" {
		return nil, nil, errInvalid("请选择操作目标")
	}
	sc, ae := s.loadPublicShare(r)
	if ae != nil {
		return nil, nil, ae
	}
	if ae = sc.requireUnlocked(); ae != nil {
		return nil, nil, ae
	}
	target, ae := sc.resolve(r.Context(), s.database, id)
	if ae != nil {
		return nil, nil, ae
	}
	if !target.rights().has(action) {
		return nil, nil, errForbidden("无权执行此操作")
	}
	if r.URL.Query().Get("auth_version") != strconv.Itoa(sc.Share.AuthVersion) ||
		strings.Trim(r.Header.Get("If-Match"), `" `) != strconv.Itoa(target.node.Version) {
		return nil, nil, stale()
	}
	return sc, target.node, nil
}

// Called inside the write transaction, after streaming. A moved directory,
// changed group, revoked link or disabled site must abort the commit.
func (s *Service) recheck(ctx context.Context, tx *db.Tx, sc *publicShareContext, n *domain.NodeDTO, action mask, version int) error {
	st, e := db.Settings(ctx, tx, s.cfg)
	if e != nil {
		return e
	}
	query := "SELECT " + shareSelectColumns + " FROM shares WHERE id=?"
	if s.database.Dialect == db.DialectPostgres {
		query += " FOR UPDATE"
	}
	sh, e := scanShare(tx.QueryRow(ctx, query, sc.Share.ID))
	if e != nil {
		return e
	}
	if sh.AuthVersion != sc.Share.AuthVersion {
		return stale()
	}
	live, ae := openShare(ctx, tx, sh, st)
	if ae != nil {
		return ae
	}
	v, ae := live.resolve(ctx, tx, n.ID)
	if ae != nil {
		return ae
	}
	if !v.rights().has(action) {
		return errForbidden("协作授权已失效")
	}
	if v.node.Version != version {
		return stale()
	}
	return nil
}

func validName(name string) bool {
	return name != "" && len(name) <= 255 && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:\x00\r\n")
}

func submissionLimit(siteMax int64) int64 {
	const maxBytes = 100 << 20
	if siteMax <= 0 {
		return maxBytes
	}
	return min(siteMax, maxBytes)
}

func (s *Service) putContent(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), r.URL.Query()
	id, action := q.Get("parent_id"), create
	if file := q.Get("node_id"); file != "" {
		if id != "" {
			httpwrap.WriteError(w, r, errInvalid("请选择上传或替换"))
			return
		}
		id, action = file, update
	}
	sc, n, ae := s.authorizeWrite(r, id, action)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	p := domain.PrincipalFromContext(ctx)
	name := norm.NFC.String(strings.TrimSpace(q.Get("name")))
	in := files.StreamWrite{User: sc.Share.OwnerID, Parent: id, Name: name, Size: r.ContentLength,
		Max: sc.MaxUpload, Source: "collaboration", Mime: r.Header.Get("Content-Type")}
	version := n.Version
	if action == update {
		if n.Kind != "file" {
			httpwrap.WriteError(w, r, errInvalid("请选择要替换的文件"))
			return
		}
		in.Parent, in.Name, in.Existing = n.ParentID, n.DisplayName, n
		in.Policy = n.PolicyID
		version++
	} else if !validName(name) {
		httpwrap.WriteError(w, r, errInvalid("文件名无效"))
		return
	}
	// A retry after a lost response uses the same queue item key. Scope the
	// receipt by share ID, never by a URL containing the private link token.
	var key, receiptPath string
	var params []byte
	if sc.Share.UploadOnly {
		key = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if len(key) > 128 {
			httpwrap.WriteError(w, r, errInvalid("请求标识过长"))
			return
		}
		receiptPath = "/shares/" + sc.Share.ID + "/content"
		params = []byte(strconv.Itoa(sc.Share.AuthVersion) + ":" + strconv.FormatInt(in.Size, 10) + ":" + name)
	}
	replay := func() bool {
		if key == "" {
			return false
		}
		_, _, found, ae := httpwrap.CheckIdempotency(ctx, s.database, in.User, r.Method, receiptPath, key, params)
		if ae != nil {
			httpwrap.WriteError(w, r, ae)
			return true
		}
		if found {
			httpwrap.WriteJSON(w, r, http.StatusOK, map[string]bool{"pending": true})
		}
		return found
	}
	if replay() {
		return
	}
	pending := (p == nil || sc.Share.UploadOnly) && action == create
	if p == nil || sc.Share.UploadOnly {
		if ok, retry := s.database.CheckRateLimit(ctx, "share_write:"+sc.Share.ID+":"+clientIP(r), 20, 10*time.Minute); !ok {
			ae = statusErr(429, domain.CodeRateLimited, "投稿过于频繁", true)
			ae.RetryAfterSeconds = &retry
			httpwrap.WriteError(w, r, ae)
			return
		}
		in.Max = submissionLimit(in.Max)
	}
	if pending {
		// Use a private temporary name so a blind drop cannot probe the owner's filenames.
		in.Name = newID("drop") + path.Ext(name)
		in.Source = "submission"
	}
	in.Progress = func(stage string, _ int64) error {
		if stage != "store" {
			return nil
		}
		// A membership can expire while the request body is streaming.
		if sc.Share.Price == 0 {
			return s.database.ExpireBenefits(ctx, sc.Share.OwnerID)
		}
		fresh, ae := s.loadPublicShare(r)
		if ae != nil {
			return ae
		}
		if fresh.PaymentRequired {
			return errForbidden("购买凭据已失效")
		}
		return nil
	}
	in.Finish = func(tx *db.Tx, nodeID string) error {
		if e := s.recheck(ctx, tx, sc, n, action, version); e != nil {
			return e
		}
		if pending {
			if key != "" {
				if err := httpwrap.SaveIdempotency(ctx, tx, in.User, r.Method, receiptPath, key, params, http.StatusOK, []byte(`{"pending":true}`)); err != nil {
					return err
				}
			}
			var count int
			if e := tx.QueryRow(ctx, "SELECT COUNT(*) FROM share_submissions WHERE owner_id=? AND share_id=?", in.User, sc.Share.ID).Scan(&count); e != nil {
				return e
			}
			if count >= 100 {
				return statusErr(409, domain.CodeQuotaExceeded, "待审核文件已满", false)
			}
			var sender *string
			if p != nil {
				sender = &p.UserID
			}
			if e := db.Changed(tx.Exec(ctx, `INSERT INTO share_submissions(id,owner_id,share_id,parent_id,object_id,display_name,file_type,media_kind,etag,created_at,submitted_by)
    SELECT id,owner_id,?,parent_id,object_id,?,file_type,media_kind,etag,created_at,? FROM nodes WHERE id=?`, sc.Share.ID, name, sender, nodeID)); e != nil {
				return e
			}
			if _, e := tx.Exec(ctx, "DELETE FROM nodes WHERE id=?", nodeID); e != nil {
				return e
			}
			// A batch of files for one link needs only one unread alert.
			if _, e := tx.Exec(ctx, `INSERT INTO notify_events(user_id,event_key,event_type,resource_id,detail,occurred_at)
				SELECT ?,?,'share.submitted',?,?,? WHERE NOT EXISTS (
					SELECT 1 FROM notify_events WHERE user_id=? AND resource_id=? AND event_type='share.submitted' AND read_at IS NULL
				)`, in.User, "submission:"+nodeID, sc.Share.ID, n.DisplayName, nowString(), in.User, sc.Share.ID); e != nil {
				return e
			}
		} else {
			actor := "anonymous"
			if p != nil {
				actor = p.UserID
			}
			authorVersion := 1
			if action == update {
				authorVersion = version
			}
			if _, e := tx.Exec(ctx, "UPDATE node_versions SET author_id=? WHERE node_id=? AND version_no=?", actor, nodeID, authorVersion); e != nil {
				return e
			}
		}
		return auditChange(ctx, tx, sc.Share.ID, nodeID, in.Source)
	}
	_, err := files.NewService(s.database, s.cfg, s.authSvc, s.storageReg, nil).StoreStream(ctx, in, r.Body)
	if err != nil {
		// A concurrent attempt may have committed while we were streaming.
		if replay() {
			return
		}
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	httpwrap.WriteJSON(w, r, 200, map[string]bool{"pending": pending})
}

func auditChange(ctx context.Context, tx *db.Tx, shareID, nodeID, action string) error {
	actor, role := "", "anonymous"
	if p := domain.PrincipalFromContext(ctx); p != nil {
		actor, role = p.UserID, p.Role
	}
	return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: actor, ActorRole: role, Action: "share." + action, TargetType: "share", TargetID: shareID,
		RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx), Details: map[string]any{"node_id": nodeID}})
}

func (s *Service) changeNode(w http.ResponseWriter, r *http.Request) {
	action := update
	if r.Method == http.MethodDelete {
		action = remove
	}
	sc, n, ae := s.authorizeWrite(r, r.PathValue("node"), action)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	ctx := r.Context()
	var req struct {
		Name string `json:"display_name"`
	}
	if action == update {
		if ae = httpwrap.DecodeJSON(r, &req); ae != nil {
			httpwrap.WriteError(w, r, ae)
			return
		}
		req.Name = norm.NFC.String(strings.TrimSpace(req.Name))
		if !validName(req.Name) {
			httpwrap.WriteError(w, r, errInvalid("名称无效"))
			return
		}
	}
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		if e := s.recheck(ctx, tx, sc, n, action, n.Version); e != nil {
			return e
		}
		if ae := files.CheckDAVLock(ctx, tx, sc.Share.OwnerID, n.ID, n.Kind == "folder"); ae != nil {
			return ae
		}
		if ae := files.CheckDAVLock(ctx, tx, sc.Share.OwnerID, n.ParentID, false); ae != nil {
			return ae
		}
		if action == remove {
			return trash(ctx, tx, sc, n)
		}
		if e := db.Changed(tx.Exec(ctx, `UPDATE nodes SET display_name=?,normalized_name=?,version=version+1,etag=?,updated_at=?
   WHERE id=? AND owner_id=? AND deleted_at IS NULL AND version=? AND locked=0`, req.Name, req.Name, newID("etag"), nowString(), n.ID, sc.Share.OwnerID, n.Version)); e != nil {
			if strings.Contains(strings.ToLower(e.Error()), "unique") {
				return statusErr(409, domain.CodeNameConflict, "同名项目已存在", false)
			}
			return e
		}
		return auditChange(ctx, tx, sc.Share.ID, n.ID, "rename")
	})
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	httpwrap.WriteNoContent(w, r)
}

func trash(ctx context.Context, tx *db.Tx, sc *publicShareContext, n *domain.NodeDTO) error {
	uid := sc.Share.OwnerID
	var days int
	if err := tx.QueryRow(ctx, `SELECT g.trash_retention_days FROM users u JOIN groups g ON g.id=u.group_id WHERE u.id=?`, uid).Scan(&days); err != nil {
		return err
	}
	// The root delete grant already covers descendants except explicit refusals.
	rows, e := tx.Query(ctx, `WITH RECURSIVE subtree(id,locked) AS (
 SELECT id,locked FROM nodes WHERE owner_id=? AND id=? AND deleted_at IS NULL AND version=?
 UNION ALL SELECT n.id,n.locked FROM nodes n JOIN subtree p ON n.parent_id=p.id WHERE n.owner_id=? AND n.deleted_at IS NULL)
 SELECT id,locked FROM subtree`, uid, n.ID, n.Version, uid)
	if e != nil {
		return e
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id string
		var locked bool
		if e = rows.Scan(&id, &locked); e != nil {
			return e
		}
		if locked || sc.Rules[id].deny.has(remove) {
			return errForbidden("目录中有受保护的项目")
		}
		count++
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if count == 0 {
		return stale()
	}
	t := time.Now().UTC()
	now := t.Format(time.RFC3339Nano)
	purge := t.AddDate(0, 0, days).Format(time.RFC3339Nano)
	res, e := tx.Exec(ctx, `WITH RECURSIVE subtree(id) AS (
 SELECT id FROM nodes WHERE id=? AND owner_id=? AND version=? AND deleted_at IS NULL
 UNION ALL SELECT n.id FROM nodes n JOIN subtree p ON n.parent_id=p.id WHERE n.owner_id=? AND n.deleted_at IS NULL)
 UPDATE nodes SET deleted_at=?,purge_at=?,original_parent_id=parent_id,deleted_root_id=? WHERE id IN (SELECT id FROM subtree)`,
		n.ID, uid, n.Version, uid, now, purge, n.ID)
	if e != nil {
		return e
	}
	if affected, _ := res.RowsAffected(); affected != int64(count) {
		return stale()
	}
	if _, e = tx.Exec(ctx, `UPDATE shares SET revoked_at=?,updated_at=?,auth_version=auth_version+1 WHERE revoked_at IS NULL AND node_id IN
 (SELECT id FROM nodes WHERE owner_id=? AND deleted_root_id=? AND deleted_at=?)`, now, now, uid, n.ID, now); e != nil {
		return e
	}
	return auditChange(ctx, tx, sc.Share.ID, n.ID, "trash")
}

func (s *Service) reshare(w http.ResponseWriter, r *http.Request) {
	sc, n, ae := s.authorizeWrite(r, r.URL.Query().Get("node_id"), share)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	token, e := generateShareToken()
	if e != nil {
		httpwrap.WriteError(w, r, asError(e))
		return
	}
	enc, e := s.encryptShareToken(token)
	if e != nil {
		httpwrap.WriteError(w, r, asError(e))
		return
	}
	id, now := newID("shr"), nowString()
	sh := sc.Share
	passwordEnc := ""
	if sh.HasPassword {
		if plain, ok := s.openExtractCode(sh); ok {
			if sealed, err := s.sealExtractCode(id, p.UserID, sh.PasswordHash, plain); err == nil {
				passwordEnc = sealed
			}
		}
	}
	e = s.database.WithTx(ctx, func(tx *db.Tx) error {
		if e := s.recheck(ctx, tx, sc, n, share, n.Version); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `INSERT INTO shares(id,owner_id,node_id,token_hash,token_prefix,token_enc,password_hash,password_enc,has_password,allow_preview,allow_download,
   expires_at,source_share_id,source_version,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, p.UserID, n.ID, hashToken(token), token[:8], enc, sh.PasswordHash, passwordEnc, flag(sh.HasPassword), flag(sh.AllowPreview), flag(sh.AllowDownload), sh.ExpiresAt, sh.ID, sh.AuthVersion, now, now); e != nil {
			return e
		}
		return auditChange(ctx, tx, sh.ID, n.ID, "reshare")
	})
	if e != nil {
		httpwrap.WriteError(w, r, asError(e))
		return
	}
	httpwrap.WriteJSON(w, r, 201, map[string]any{"id": id, "url": "/s/" + token, "has_password": sh.HasPassword, "expires_at": sh.ExpiresAt})
}
