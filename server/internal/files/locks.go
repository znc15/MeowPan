package files

import (
	"context"
	"database/sql"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type davLock struct {
	node, account, token, depth string
	expires                     int64
	distance                    int
}

func (l davLock) expiry() string { return time.Unix(l.expires, 0).UTC().Format(time.RFC3339) }

func activeDAVLocks(ctx context.Context, q db.Reader, uid, id string, subtree bool) ([]davLock, error) {
	if id == "" {
		id = "root"
	}
	// Walk up from the resource, and (for a tree move or deletion) from active locks.
	query := `WITH RECURSIVE locks AS (
 SELECT node_id,account_id,token,depth,expires_at FROM dav_locks
 WHERE user_id=? AND expires_at>?
 ), ancestors(id,distance) AS (
 SELECT CAST(? AS TEXT),0
 UNION ALL SELECT n.parent_id,a.distance+1 FROM nodes n JOIN ancestors a ON n.id=a.id WHERE n.owner_id=?
 )`
	args := []any{uid, time.Now().Unix(), id, uid}
	if subtree {
		query += `, roots(node_id,id) AS (
  SELECT node_id,node_id FROM locks
  UNION ALL SELECT r.node_id,n.parent_id FROM roots r JOIN nodes n ON n.id=r.id WHERE n.owner_id=? AND n.deleted_at IS NULL
  )`
		args = append(args, uid)
	}
	query += ` SELECT l.node_id,l.account_id,l.token,l.depth,l.expires_at,COALESCE(a.distance,-1)
 FROM locks l LEFT JOIN ancestors a ON a.id=l.node_id WHERE a.distance=0 OR (a.distance>0 AND l.depth='infinity')`
	if subtree {
		query += " OR l.node_id IN (SELECT node_id FROM roots WHERE id=?)"
		args = append(args, id)
	}
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []davLock
	for rows.Next() {
		var l davLock
		if err := rows.Scan(&l.node, &l.account, &l.token, &l.depth, &l.expires, &l.distance); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

type davProofKey struct{}
type davProof struct {
	account string
	tokens  map[string]bool
}

func fileLocked() *domain.APIError {
	return domain.NewAPIError(http.StatusLocked, domain.CodePermissionDenied, "文件或目录已锁定", false)
}

// CheckDAVLock accepts the database or the caller's mutation transaction.
// Only authenticated DAV requests can supply evidence of a matching lock.
func CheckDAVLock(ctx context.Context, q db.Reader, ownerID, nodeID string, subtree bool) *domain.APIError {
	locks, err := activeDAVLocks(ctx, q, ownerID, nodeID, subtree)
	if err != nil {
		return statusErr(500, domain.CodeInternalError, "查询锁失败", true)
	}
	proof, _ := ctx.Value(davProofKey{}).(davProof)
	for _, l := range locks {
		if l.account != proof.account || !proof.tokens[l.token] {
			return fileLocked()
		}
	}
	return CheckOfficeLock(ctx, q, ownerID, nodeID, subtree)
}

func davTimeout(raw string) (int64, bool) {
	const maxSeconds = 3600
	if raw == "" {
		return maxSeconds, true
	}
	for _, s := range strings.Split(raw, ",") {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "infinite" {
			return maxSeconds, true
		}
		if seconds, ok := strings.CutPrefix(s, "second-"); ok {
			n, err := strconv.ParseUint(seconds, 10, 32)
			if err == nil && n > 0 {
				return min(int64(n), maxSeconds), true
			}
		}
	}
	return 0, false
}

func (l davLock) writeXML(w io.Writer, href, account string) {
	href = strings.TrimSuffix(href, "/")
	for i := 0; i < l.distance && href != "/dav"; i++ {
		href = path.Dir(href)
	}
	if l.distance > 0 || href == "/dav" {
		href += "/"
	}
	fmt.Fprintf(w, `<D:activelock><D:locktype><D:write/></D:locktype><D:lockscope><D:exclusive/></D:lockscope><D:depth>%s</D:depth><D:timeout>Second-%d</D:timeout>`, l.depth, max(1, l.expires-time.Now().Unix()))
	if l.account == account {
		fmt.Fprintf(w, "<D:locktoken><D:href>%s</D:href></D:locktoken>", l.token)
	}
	fmt.Fprint(w, "<D:lockroot><D:href>")
	xml.EscapeText(w, []byte(href))
	fmt.Fprint(w, "</D:href></D:lockroot></D:activelock>")
}

func (s *Service) davLockRequest(w http.ResponseWriter, r *http.Request, uid, account, id, full, name string) {
	ctx := r.Context()
	seconds, ok := davTimeout(r.Header.Get("Timeout"))
	if !ok {
		w.WriteHeader(400)
		return
	}
	depth := strings.ToLower(r.Header.Get("Depth"))
	if depth == "" {
		depth = "infinity"
	}
	if depth != "0" && depth != "infinity" {
		w.WriteHeader(400)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		w.WriteHeader(400)
		return
	}
	refresh := len(body) == 0
	lock := davLock{node: id, account: account, depth: depth, token: "urn:uuid:" + uuid.NewString(), expires: time.Now().Unix() + seconds}
	if !refresh {
		var info struct {
			XMLName   xml.Name  `xml:"DAV: lockinfo"`
			Exclusive *struct{} `xml:"lockscope>exclusive"`
			Write     *struct{} `xml:"locktype>write"`
		}
		if xml.Unmarshal(body, &info) != nil || info.Exclusive == nil || info.Write == nil {
			w.WriteHeader(400)
			return
		}
	}
	save := func(tx *db.Tx, node string) error {
		lock.node = node
		var owner string
		if err := tx.QueryRow(ctx, s.forUpdate("SELECT id FROM users WHERE id=? AND status='active'"), uid).Scan(&owner); err != nil {
			return err
		}
		if node != "root" {
			var locked bool
			if err := tx.QueryRow(ctx, s.forUpdate("SELECT locked FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL"), node, uid).Scan(&locked); err != nil {
				return errNotFound()
			}
			if locked {
				return fileLocked()
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM dav_locks WHERE user_id=? AND expires_at<=?", uid, time.Now().Unix()); err != nil {
			return err
		}
		locks, err := activeDAVLocks(ctx, tx, uid, node, !refresh && depth == "infinity")
		if err != nil {
			return err
		}
		if refresh {
			proof, _ := ctx.Value(davProofKey{}).(davProof)
			if len(locks) != 1 || locks[0].node != node || locks[0].account != account || !proof.tokens[locks[0].token] {
				return versionConflict()
			}
			lock.token, lock.depth = locks[0].token, locks[0].depth
			return db.Changed(tx.Exec(ctx, "UPDATE dav_locks SET expires_at=? WHERE token=?", lock.expires, lock.token))
		}
		if len(locks) > 0 {
			return fileLocked()
		}
		if ae := CheckOfficeLock(ctx, tx, uid, node, depth == "infinity"); ae != nil {
			return ae
		}
		if _, err := tx.Exec(ctx, `INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at) VALUES(?,?,?,?,?,?)`, uid, node, account, lock.token, depth, lock.expires); err != nil {
			return err
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: uid, TargetID: node, TargetType: "node", Action: "file.dav_lock"})
	}
	status := 200
	if id == "" {
		if refresh {
			w.WriteHeader(412)
			return
		}
		parent, e := s.davFind(ctx, uid, path.Dir(full), true)
		if e != nil {
			w.WriteHeader(409)
			return
		}
		_, err = s.StoreStream(ctx, StreamWrite{User: uid, Parent: parent, Name: name, Source: "webdav", Size: 0, Finish: save}, http.NoBody)
		status = 201
	} else {
		err = s.database.WithTx(ctx, func(tx *db.Tx) error { return save(tx, id) })
	}
	if err != nil {
		httpwrap.WriteError(w, r, asAPIError(err, 500, domain.CodeInternalError, "锁定失败"))
		return
	}
	if !refresh {
		w.Header().Set("Lock-Token", "<"+lock.token+">")
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprint(w, xml.Header+`<D:prop xmlns:D="DAV:"><D:lockdiscovery>`)
	lock.writeXML(w, r.URL.EscapedPath(), account)
	fmt.Fprint(w, "</D:lockdiscovery></D:prop>")
}

func (s *Service) davUnlock(w http.ResponseWriter, r *http.Request, uid, account, id string) {
	raw := strings.TrimSpace(r.Header.Get("Lock-Token"))
	if len(raw) < 3 || raw[0] != '<' || raw[len(raw)-1] != '>' {
		w.WriteHeader(400)
		return
	}
	ctx := r.Context()
	res, err := s.database.Exec(ctx, "DELETE FROM dav_locks WHERE user_id=? AND account_id=? AND node_id=? AND token=? AND expires_at>?", uid, account, id, raw[1:len(raw)-1], time.Now().Unix())
	if err != nil {
		w.WriteHeader(500)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		w.WriteHeader(409)
		return
	}
	s.recordAudit(ctx, r, domain.PrincipalFromContext(ctx), "file.dav_unlock", "node", id, nil)
	w.WriteHeader(204)
}

// Positive tokens only count in a satisfied If list. A negated or stale token
// must not authorize a write, including one tagged for a MOVE destination.
func (s *Service) davIf(r *http.Request, uid, account, id string, resolve func(*url.URL) (string, string, bool)) (davProof, bool) {
	ctx := r.Context()
	proof := davProof{account: account, tokens: map[string]bool{}}
	raw := strings.TrimSpace(r.Header.Get("If"))
	if raw == "" {
		return proof, true
	}
	for raw != "" {
		target := id
		resource := r.URL
		if raw[0] == '<' {
			tag, rest, ok := strings.Cut(raw[1:], ">")
			if !ok {
				return proof, false
			}
			u, err := url.Parse(tag)
			if err != nil {
				return proof, false
			}
			full, _, ok := resolve(u)
			if !ok {
				return proof, false
			}
			target, err = s.davFind(ctx, uid, full, false)
			if err != nil && err != sql.ErrNoRows {
				return proof, false
			}
			resource = u
			raw = strings.TrimSpace(rest)
		}
		scope := target
		if scope == "" {
			full, _, ok := resolve(resource)
			if !ok {
				return proof, false
			}
			var err error
			scope, err = s.davFind(ctx, uid, path.Dir(full), true)
			if err != nil {
				return proof, false
			}
		}
		locks, err := activeDAVLocks(ctx, s.database, uid, scope, false)
		if err != nil {
			return proof, false
		}
		anyMatch := false
		for strings.HasPrefix(raw, "(") {
			list, rest, ok := strings.Cut(raw[1:], ")")
			if !ok || strings.TrimSpace(list) == "" {
				return proof, false
			}
			raw = strings.TrimSpace(rest)
			list = strings.TrimSpace(list)
			match := true
			var tokens []string
			for list != "" {
				neg := strings.HasPrefix(list, "Not ")
				if neg {
					list = strings.TrimSpace(list[4:])
				}
				var valid bool
				switch {
				case strings.HasPrefix(list, "<"):
					token, tail, ok := strings.Cut(list[1:], ">")
					if !ok {
						return proof, false
					}
					list = strings.TrimSpace(tail)
					for _, l := range locks {
						if l.account == account && l.token == token {
							valid = true
							break
						}
					}
					if !neg && valid {
						tokens = append(tokens, token)
					}
				case strings.HasPrefix(list, "["):
					etag, tail, ok := strings.Cut(list[1:], "]")
					if !ok {
						return proof, false
					}
					list = strings.TrimSpace(tail)
					n, _, ae := s.loadOwnedNode(ctx, uid, target, false)
					valid = ae == nil && strings.Trim(etag, `"`) == strings.Trim(n.ETag, `"`)
				default:
					return proof, false
				}
				if valid == neg {
					match = false
				}
			}
			if match {
				anyMatch = true
				for _, token := range tokens {
					proof.tokens[token] = true
				}
			}
		}
		if !anyMatch {
			return proof, false
		}
	}
	return proof, true
}
