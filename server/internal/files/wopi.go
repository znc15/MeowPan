package files

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type officeGrant struct {
	owner, user, name, id, share string
	version                      int
	write                        bool
}

type officeProofKey struct{}
type officeProof struct {
	node, lock string
	joining    bool
}

// CheckOfficeLock gates writes through the same live node and subtree checks as DAV.
// Only the authenticated WOPI handler may join an editing session or prove a lock.
func CheckOfficeLock(ctx context.Context, q db.Reader, ownerID, nodeID string, subtree bool) *domain.APIError {
	proof, _ := ctx.Value(officeProofKey{}).(officeProof)
	if proof.node == nodeID && proof.joining && !subtree {
		return nil
	}
	var lock string
	var err error
	now := time.Now().UnixMilli()
	if subtree {
		err = q.QueryRow(ctx, `WITH RECURSIVE ancestors(id,parent_id) AS (
 SELECT n.id,n.parent_id FROM wopi_locks l JOIN nodes n ON n.id=l.node_id
 WHERE n.owner_id=? AND n.deleted_at IS NULL AND l.expires_ms>?
 UNION SELECT p.id,p.parent_id FROM nodes p JOIN ancestors a ON p.id=a.parent_id WHERE p.owner_id=?)
 SELECT id FROM ancestors WHERE id=? OR parent_id=? LIMIT 1`, ownerID, now, ownerID, nodeID, nodeID).Scan(&lock)
	} else {
		err = q.QueryRow(ctx, "SELECT lock_value FROM wopi_locks WHERE node_id=? AND expires_ms>?", nodeID, now).Scan(&lock)
	}
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return statusErr(500, domain.CodeInternalError, "查询文档锁失败", true)
	}
	if !subtree && proof.node == nodeID && proof.lock == lock {
		return nil
	}
	return fileLocked()
}

func (s *Service) officeGrant(ctx context.Context, q db.Reader, uid, id, share string) (officeGrant, error) {
	g := officeGrant{user: uid, id: id}
	st, err := db.Settings(ctx, q, s.cfg)
	if err != nil {
		return g, err
	}
	if !st.DownloadEnabled {
		return g, statusErr(403, domain.CodePermissionDenied, "站点已关闭下载", false)
	}
	var locked, canShare bool
	err = q.QueryRow(ctx, `SELECT n.owner_id,n.locked,u.name,og.share_enabled FROM nodes n
 JOIN users o ON o.id=n.owner_id JOIN groups og ON og.id=o.group_id JOIN users u ON u.id=?
 WHERE n.id=? AND n.deleted_at IS NULL AND n.kind='file' AND u.status='active' AND o.status='active'`, uid, id).Scan(&g.owner, &locked, &g.name, &canShare)
	if err != nil {
		return g, err
	}
	g.write = !locked
	if uid == g.owner {
		return g, nil
	}
	if !canShare || !st.PublicShareEnabled {
		return g, errNotFound()
	}
	// Resolve the live ancestor chain for each callback. Grants may be inherited,
	// but never combine rights across different shares.
	rows, err := q.Query(ctx, `WITH RECURSIVE ancestors(id,parent_id,depth) AS (
 SELECT id,parent_id,0 FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL
 UNION ALL SELECT n.id,n.parent_id,p.depth+1 FROM nodes n JOIN ancestors p ON n.id=p.parent_id
 WHERE n.owner_id=? AND n.deleted_at IS NULL)
 SELECT s.id,s.auth_version,s.public_read,a.allow_mask,a.deny_mask FROM shares s
 JOIN ancestors root ON root.id=s.node_id JOIN share_acl a ON a.share_id=s.id
 JOIN ancestors target ON target.id=a.node_id AND target.depth<=root.depth
 JOIN users u ON u.id=? WHERE s.owner_id=? AND s.source_share_id IS NULL
 AND s.revoked_at IS NULL AND s.has_password=0 AND s.allow_download=1 AND s.allow_preview=1
 AND (s.expires_at IS NULL OR s.expires_at>?) AND (s.id=? OR ?='')
 AND NOT EXISTS(SELECT 1 FROM share_prices pr WHERE pr.share_id=s.id AND pr.price_cents>0)
 AND ((a.subject_type='user' AND a.subject_id=u.id) OR (a.subject_type='group' AND a.subject_id=u.group_id)) ORDER BY s.id`, id, g.owner, g.owner, uid, g.owner, domain.NowUTC(), share, share)
	if err != nil {
		return g, err
	}
	defer rows.Close()
	const browse = 2 | 4       // share_acl read, download
	const needed = browse | 16 // update
	var allow, deny int
	for rows.Next() {
		var key string
		var version, a, d int
		var publicRead bool
		if err = rows.Scan(&key, &version, &publicRead, &a, &d); err != nil {
			return g, err
		}
		if key != g.share {
			if allow&^deny&needed == needed {
				break
			}
			g.share, g.version = key, version
			allow, deny = 0, 0
			if publicRead {
				allow = browse
			}
		}
		allow |= a
		deny |= d
	}
	if err = rows.Err(); err != nil {
		return g, err
	}
	if allow&^deny&needed != needed {
		return g, errNotFound()
	}
	return g, nil
}

func (s *Service) officeBase() (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(os.Getenv("MEOWPAN_WOPI_URL")), "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && (u.Scheme != "http" || s.cfg.Env == "production") {
		return nil, errStorageUnavailable("在线 Office 未配置")
	}
	return u, nil
}

var wopiParams = regexp.MustCompile("<[^>]+>")

func (s *Service) officeActions(ctx context.Context, base *url.URL, n *domain.NodeDTO) (map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", base.String()+"/hosting/discovery", nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, errStorageUnavailable("Office 服务连接失败")
	}
	defer res.Body.Close()
	var xmlData struct {
		Actions []struct {
			Name string `xml:"name,attr"`
			Ext  string `xml:"ext,attr"`
			URL  string `xml:"urlsrc,attr"`
		} `xml:"net-zone>app>action"`
	}
	if res.StatusCode != 200 || xml.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&xmlData) != nil {
		return nil, errStorageUnavailable("Office 服务发现失败")
	}
	actions := map[string]string{}
	for _, a := range xmlData.Actions {
		if a.Name != "edit" && a.Name != "view" || !strings.EqualFold("."+a.Ext, path.Ext(n.DisplayName)) {
			continue
		}
		u, err := url.Parse(wopiParams.ReplaceAllString(a.URL, ""))
		if err != nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) || u.User != nil {
			continue
		}
		q := u.Query()
		q.Set("WOPISrc", strings.TrimRight(s.cfg.BaseURL, "/")+"/api/v1/wopi/files/"+url.PathEscape(n.ID))
		u.RawQuery = q.Encode()
		actions[a.Name] = u.String()
	}
	return actions, nil
}

func (s *Service) officeOptions(r *http.Request) (any, error) {
	base, err := s.officeBase()
	if err != nil {
		return map[string]bool{"enabled": false}, nil
	}
	g, err := s.officeGrant(r.Context(), s.database, domain.PrincipalFromContext(r.Context()).UserID, r.PathValue("id"), "")
	if err != nil {
		return nil, err
	}
	n, _, ae := s.loadOwnedNode(r.Context(), g.owner, g.id, false)
	if ae != nil {
		return nil, ae
	}
	actions, err := s.officeActions(r.Context(), base, n)
	if err != nil {
		return nil, err
	}
	canWrite := g.write && actions["edit"] != ""
	canView := actions["view"] != ""
	return map[string]any{"enabled": canView || canWrite, "host": base.Host, "can_write": canWrite, "can_view": canView}, nil
}

func (s *Service) startOffice(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	base, err := s.officeBase()
	if err != nil {
		return nil, err
	}
	var req struct {
		Mode string `json:"mode"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	if req.Mode != "edit" && req.Mode != "view" {
		return nil, errInvalid("打开方式无效")
	}
	g, err := s.officeGrant(ctx, s.database, p.UserID, r.PathValue("id"), "")
	if err != nil {
		return nil, err
	}
	n, _, ae := s.loadOwnedNode(ctx, g.owner, g.id, false)
	if ae != nil {
		return nil, ae
	}
	write := 0
	if req.Mode == "edit" {
		if !g.write {
			return nil, fileLocked()
		}
		join := context.WithValue(ctx, officeProofKey{}, officeProof{node: n.ID, joining: true})
		if ae := CheckDAVLock(join, s.database, g.owner, n.ID, false); ae != nil {
			return nil, ae
		}
		write = 1
	}
	actions, err := s.officeActions(ctx, base, n)
	if err != nil {
		return nil, err
	}
	endpoint := actions[req.Mode]
	if endpoint == "" {
		return nil, errInvalid("Office 服务不支持此打开方式")
	}
	token := randomKey()
	now := time.Now()
	expiry := now.Add(4 * time.Hour).UnixMilli()
	if _, err = s.database.Exec(ctx, "DELETE FROM wopi_sessions WHERE expires_ms<=?", now.UnixMilli()); err != nil {
		return nil, err
	}
	if _, err = s.database.Exec(ctx, `INSERT INTO wopi_sessions(id,node_id,owner_id,user_id,share_id,share_version,can_write,expires_ms)
 VALUES(?,?,?,?,NULLIF(?,''),?,?,?)`, config.SecretID("wopi", token), g.id, g.owner, p.UserID, g.share, g.version, write, expiry); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, r, p, "file.office_"+req.Mode, "node", n.ID, map[string]any{"host": base.Host})
	return map[string]any{"action_url": endpoint, "access_token": token, "access_token_ttl": expiry}, nil
}

func (s *Service) wopiSession(ctx context.Context, q db.Reader, id, token string) (officeGrant, error) {
	var owner, user, share string
	var version int
	var write bool
	if _, err := s.officeBase(); err != nil {
		return officeGrant{}, err
	}
	err := q.QueryRow(ctx, `SELECT owner_id,user_id,COALESCE(share_id,''),share_version,can_write FROM wopi_sessions WHERE id=? AND node_id=? AND expires_ms>?`, config.SecretID("wopi", token), id, time.Now().UnixMilli()).Scan(&owner, &user, &share, &version, &write)
	if err != nil {
		return officeGrant{}, err
	}
	g, err := s.officeGrant(ctx, q, user, id, share)
	if err != nil || owner != g.owner || version != g.version || share != g.share {
		return officeGrant{}, errNotFound()
	}
	g.write = g.write && write
	return g, nil
}

func (s *Service) wopi(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	token := r.URL.Query().Get("access_token")
	g, err := s.wopiSession(ctx, s.database, r.PathValue("id"), token)
	if err != nil {
		w.WriteHeader(401)
		return
	}
	n, _, ae := s.loadOwnedNode(ctx, g.owner, g.id, false)
	if ae != nil {
		w.WriteHeader(404)
		return
	}
	version := strconv.Itoa(n.Version)
	contents := strings.HasSuffix(r.URL.Path, "/contents")
	if r.Method != "POST" {
		if contents {
			s.handleDownloadFile(w, r.WithContext(domain.ContextWithPrincipal(ctx, &domain.Principal{UserID: g.owner})))
			return
		}
		size, _ := domain.ParseBytesString(n.SizeBytes)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"BaseFileName": n.DisplayName, "OwnerId": g.owner, "Size": size, "UserId": g.user, "UserFriendlyName": g.name,
			"Version": version, "LastModifiedTime": n.UpdatedAt, "UserCanWrite": g.write, "ReadOnly": !g.write,
			"SupportsLocks": g.write, "SupportsGetLock": g.write, "SupportsUpdate": g.write, "SupportsExtendedLockLength": true,
			"UserCanNotWriteRelative": true,
		})
		return
	}
	if !g.write {
		w.WriteHeader(403)
		return
	}
	op := r.Header.Get("X-WOPI-Override")
	lock := r.Header.Get("X-WOPI-Lock")
	if len(lock) > 1024 || lock == "" && op != "GET_LOCK" || contents != (op == "PUT") {
		w.WriteHeader(400)
		return
	}
	var current string
	var lockVersion int
	conflict := errors.New("lock conflict")
	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		var v int
		if err := tx.QueryRow(ctx, s.forUpdate("SELECT version FROM nodes WHERE id=? AND owner_id=? AND locked=0 AND deleted_at IS NULL"), g.id, g.owner).Scan(&v); err != nil {
			return err
		}
		now := time.Now()
		e := tx.QueryRow(ctx, "SELECT lock_value,version FROM wopi_locks WHERE node_id=? AND expires_ms>?", g.id, now.UnixMilli()).Scan(&current, &lockVersion)
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		switch op {
		case "GET_LOCK":
			return nil
		case "UNLOCK":
			if current != lock {
				return conflict
			}
			_, e = tx.Exec(ctx, "DELETE FROM wopi_locks WHERE node_id=?", g.id)
			return e
		case "LOCK":
			old := r.Header.Get("X-WOPI-OldLock")
			if old != "" && current != old || old == "" && current != "" && current != lock {
				return conflict
			}
		case "REFRESH_LOCK", "PUT":
			if current != lock {
				return conflict
			}
		default:
			return errInvalid("不支持该操作")
		}
		if v != n.Version || current != "" && v != lockVersion {
			return conflict
		}
		if op == "PUT" {
			return nil
		}
		proven := context.WithValue(ctx, officeProofKey{}, officeProof{node: g.id, lock: current})
		if ae := CheckDAVLock(proven, tx, g.owner, g.id, false); ae != nil {
			return conflict
		}
		_, e = tx.Exec(ctx, `INSERT INTO wopi_locks(node_id,lock_value,version,expires_ms) VALUES(?,?,?,?)
 ON CONFLICT(node_id) DO UPDATE SET lock_value=excluded.lock_value,version=excluded.version,expires_ms=excluded.expires_ms`, g.id, lock, v, now.Add(30*time.Minute).UnixMilli())
		return e
	})
	if err != nil {
		var bad *domain.APIError
		if errors.Is(err, conflict) {
			w.Header().Set("X-WOPI-Lock", current)
			w.WriteHeader(409)
		} else if errors.As(err, &bad) {
			w.WriteHeader(400)
		} else {
			w.WriteHeader(500)
		}
		return
	}
	if op == "GET_LOCK" {
		w.Header().Set("X-WOPI-Lock", current)
	}
	if contents {
		ctx = context.WithValue(ctx, officeProofKey{}, officeProof{node: g.id, lock: lock})
		finish := func(tx *db.Tx, id string) error {
			fresh, err := s.wopiSession(ctx, tx, id, token)
			if err != nil || !fresh.write {
				return statusErr(403, domain.CodePermissionDenied, "编辑权限已失效", false)
			}
			if err = db.Changed(tx.Exec(ctx, `UPDATE wopi_locks SET version=version+1 WHERE node_id=? AND version=? AND lock_value=? AND expires_ms>?`, id, n.Version, lock, time.Now().UnixMilli())); err != nil {
				return statusErr(409, domain.CodeVersionConflict, "编辑锁已变化", false)
			}
			if g.user != g.owner {
				if _, err = tx.Exec(ctx, "UPDATE node_versions SET author_id=? WHERE node_id=? AND version_no=?", g.user, id, n.Version+1); err != nil {
					return err
				}
				return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: g.user, Action: "file.office_save", TargetType: "node", TargetID: id})
			}
			return nil
		}
		_, err = s.StoreStream(ctx, StreamWrite{User: g.owner, Name: n.DisplayName, Parent: n.ParentID, Policy: n.PolicyID, Mime: n.MimeType, Existing: n, Size: r.ContentLength, Source: "wopi", Finish: finish}, r.Body)
		if err != nil {
			ae := asAPIError(err, 500, domain.CodeInternalError, "文档保存失败")
			if ae.Code == domain.CodeQuotaExceeded {
				w.WriteHeader(507)
				return
			}
			if ae.Code == domain.CodeVersionConflict {
				w.Header().Set("X-WOPI-Lock", current)
				w.WriteHeader(409)
				return
			}
			w.WriteHeader(ae.HTTPStatus)
			return
		}
		version = strconv.Itoa(n.Version + 1)
	}
	w.Header().Set("X-WOPI-ItemVersion", version)
	w.WriteHeader(200)
}
