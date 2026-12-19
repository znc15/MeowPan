package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const legacyAria = "legacy-aria2"

type nodeConfig struct {
	Name      string   `json:"name"`
	Region    string   `json:"region"`
	Engine    string   `json:"engine"`
	Endpoint  string   `json:"endpoint"`
	Username  string   `json:"username"`
	RemoteDir string   `json:"remote_dir"`
	Mount     string   `json:"mount_path"`
	Groups    []string `json:"group_ids"`
	Speed     int64    `json:"speed_limit_kbps"`
	Enabled   bool     `json:"enabled"`
}

type taskNode struct {
	nodeConfig
	ID         string `json:"id"`
	Configured bool   `json:"secret_configured"`
	Checked    string `json:"checked_at,omitempty"`
	Health     string `json:"health"`
	secret     string
}

func invalidOffline(msg string) error {
	return domain.NewAPIError(400, domain.CodeInvalidArgument, msg, false)
}
func nodeDenied() error {
	return domain.NewAPIError(403, domain.CodePermissionDenied, "当前用户组无可用的下载节点", false)
}

func (n taskNode) mode() string {
	if n.Mount != "" {
		return "drive"
	}
	return "node"
}

func (n taskNode) online() string {
	t, ok := parseTimeStr(n.Checked)
	if !ok || time.Since(t) > 3*time.Minute {
		return "unknown"
	}
	return n.Health
}

func (r *Runner) taskNodes(ctx context.Context, st db.SiteSettings) ([]taskNode, error) {
	rows, e := r.db.Query(ctx, "SELECT id,config_json,credential,checked_at,health FROM offline_nodes ORDER BY id")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []taskNode{}
	for rows.Next() {
		var n taskNode
		var raw string
		if e = rows.Scan(&n.ID, &raw, &n.secret, &n.Checked, &n.Health); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(raw), &n.nodeConfig); e != nil {
			return nil, e
		}
		n.Configured = n.secret != ""
		if n.ID == legacyAria {
			if !st.Aria2Enabled || st.Aria2URL == "" {
				continue
			}
			n.Endpoint = st.Aria2URL
			n.Configured = st.Aria2Configured
		}
		n.Health = n.online()
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r *Runner) unlockNode(ctx context.Context, n *taskNode) error {
	key := "offline-node:" + n.ID
	if n.ID == legacyAria {
		key = "aria2"
		var v string
		e := r.db.QueryRow(ctx, "SELECT value_json FROM system_settings WHERE key='secret:aria2'").Scan(&v)
		if e == sql.ErrNoRows {
			return nil
		}
		if e != nil || json.Unmarshal([]byte(v), &n.secret) != nil {
			return errors.New("节点配置读取失败")
		}
	}
	if n.secret != "" {
		plain, e := r.offline.cfg.OpenSecret(n.secret, key)
		if e != nil {
			return errors.New("下载节点凭据不可用")
		}
		n.secret = plain
	}
	return nil
}

func (r *Runner) allowedNodes(ctx context.Context, uid string, st db.SiteSettings) ([]taskNode, int64, error) {
	var group string
	var speed int64
	if e := r.db.QueryRow(ctx, "SELECT g.id,g.speed_limit_kbps FROM groups g JOIN users u ON g.id=u.group_id WHERE u.id=? AND u.status='active' AND g.allow_remote_download=1", uid).Scan(&group, &speed); e != nil {
		return nil, 0, nodeDenied()
	}
	list, e := r.taskNodes(ctx, st)
	if e != nil {
		return nil, 0, e
	}
	allowed := list[:0]
	for _, n := range list {
		if !n.Enabled || len(n.Groups) > 0 && !slices.Contains(n.Groups, group) {
			continue
		}
		if speed > 0 && (n.Speed == 0 || speed < n.Speed) {
			n.Speed = speed
		}
		allowed = append(allowed, n)
	}
	return allowed, speed, nil
}

func (r *Runner) listOfflineNodes(req *http.Request) (any, error) {
	ctx := req.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	st, e := r.offlineSettings(ctx, uid)
	if e != nil {
		return nil, e
	}
	nodes, _, e := r.allowedNodes(ctx, uid, st)
	if e != nil {
		return nil, e
	}
	list := []map[string]any{}
	for _, n := range nodes {
		list = append(list, map[string]any{"id": n.ID, "name": n.Name, "region": n.Region, "engine": n.Engine, "mode": n.mode(), "health": n.Health, "speed_limit_kbps": n.Speed, "capabilities": []string{"magnet", "torrent"}})
	}
	return list, nil
}

func (r *Runner) adminNodes(req *http.Request) (any, error) {
	ctx := req.Context()
	st, e := db.Settings(ctx, r.db, r.offline.cfg)
	if e != nil {
		return nil, e
	}
	return r.taskNodes(ctx, st)
}

func (r *Runner) saveNode(req *http.Request) (any, error) {
	ctx, id := req.Context(), req.PathValue("id")
	var in struct {
		nodeConfig
		Secret *string `json:"secret"`
	}
	if e := httpwrap.DecodeJSON(req, &in); e != nil {
		return nil, e
	}
	n := in.nodeConfig
	n.Name = strings.TrimSpace(n.Name)
	n.Endpoint = strings.TrimSpace(n.Endpoint)
	n.RemoteDir = strings.ReplaceAll(strings.TrimSpace(n.RemoteDir), "\\", "/")
	n.Mount = strings.TrimSpace(n.Mount)
	if n.Name == "" || len(n.Name) > 120 || len(n.Region) > 120 || n.Speed < 0 || n.Speed > 2147483647 {
		return nil, invalidOffline("请检查节点名称、地区和限速")
	}
	if id == legacyAria {
		n.Engine, n.Endpoint, n.Username = "aria2", "", ""
		in.Secret = nil
	} else {
		u, e := url.Parse(n.Endpoint)
		if e != nil || !webURL(u) || u.RawQuery != "" || u.Fragment != "" {
			return nil, invalidOffline("请填写有效的节点接口地址")
		}
		switch n.Engine {
		case "aria2":
			n.Username = ""
		case "qbittorrent":
			n.Endpoint = strings.TrimRight(n.Endpoint, "/")
		default:
			return nil, invalidOffline("下载引擎无效")
		}
	}
	if n.RemoteDir != "" {
		n.RemoteDir = path.Clean(n.RemoteDir)
		if !path.IsAbs(n.RemoteDir) && !(len(n.RemoteDir) > 2 && n.RemoteDir[1:3] == ":/") {
			return nil, invalidOffline("下载目录需使用绝对路径")
		}
	}
	if n.Mount != "" && (!filepath.IsAbs(n.Mount) || n.RemoteDir == "") || n.Engine == "qbittorrent" && n.RemoteDir == "" {
		return nil, invalidOffline("请填写下载目录和对应的绝对挂载路径")
	}
	if n.Groups == nil {
		n.Groups = []string{}
	}
	create := id == ""
	if create {
		id = "exec-" + uuid.NewString()
	}
	var cipher string
	if in.Secret != nil && *in.Secret != "" {
		var err error
		cipher, err = r.offline.cfg.Seal(*in.Secret, "offline-node:"+id)
		if err != nil {
			return nil, err
		}
	}
	raw, _ := json.Marshal(n)
	err := r.db.WithTx(ctx, func(tx *db.Tx) error {
		for _, g := range n.Groups {
			var v int
			if e := tx.QueryRow(ctx, "SELECT 1 FROM groups WHERE id=?", g).Scan(&v); e != nil {
				return invalidOffline("用户组已变更，请刷新后重试")
			}
		}
		if create {
			if _, e := tx.Exec(ctx, "INSERT INTO offline_nodes(id,config_json,credential,updated_at) VALUES(?,?,?,?)", id, string(raw), cipher, domain.NowUTC()); e != nil {
				return e
			}
		} else {
			var old, prev string
			if e := tx.QueryRow(ctx, "SELECT config_json,credential FROM offline_nodes WHERE id=?", id).Scan(&old, &prev); e != nil {
				return e
			}
			if in.Secret == nil {
				var cfg nodeConfig
				if e := json.Unmarshal([]byte(old), &cfg); e != nil {
					return e
				}
				if prev != "" && (cfg.Endpoint != n.Endpoint || cfg.Engine != n.Engine) {
					return invalidOffline("更换接口或引擎后，请重新输入凭据")
				}
				cipher = prev
			}
			if e := db.Changed(tx.Exec(ctx, "UPDATE offline_nodes SET config_json=?,credential=?,checked_at='',health='',updated_at=? WHERE id=?", string(raw), cipher, domain.NowUTC(), id)); e != nil {
				return e
			}
		}
		return nodeAudit(req, tx, id, "save")
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{"id": id}, nil
}

func nodeAudit(req *http.Request, tx *db.Tx, id, action string) error {
	ctx := req.Context()
	p := domain.PrincipalFromContext(ctx)
	return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: p.UserID, ActorRole: p.Role, Action: "offline.node." + action, TargetType: "offline_node", TargetID: id, RequestID: httpwrap.RequestID(ctx)})
}

func (r *Runner) deleteNode(req *http.Request) (any, error) {
	ctx, id := req.Context(), req.PathValue("id")
	if id == legacyAria {
		return nil, invalidOffline("请在系统设置中关闭 Aria2")
	}
	return nil, r.db.WithTx(ctx, func(tx *db.Tx) error {
		if e := db.Changed(tx.Exec(ctx, "DELETE FROM offline_nodes WHERE id=?", id)); e != nil {
			return e
		}
		return nodeAudit(req, tx, id, "delete")
	})
}

func (r *Runner) probeNode(req *http.Request) (any, error) {
	ctx := req.Context()
	st, e := db.Settings(ctx, r.db, r.offline.cfg)
	if e != nil {
		return nil, e
	}
	nodes, e := r.taskNodes(ctx, st)
	if e != nil {
		return nil, e
	}
	for _, n := range nodes {
		if n.ID == req.PathValue("id") {
			if e = r.checkNode(ctx, n); e != nil {
				return nil, domain.NewAPIError(503, domain.CodeStorageUnavailable, e.Error(), true)
			}
			return map[string]string{"health": "online"}, nil
		}
	}
	return nil, sql.ErrNoRows
}

func (r *Runner) checkNode(ctx context.Context, n taskNode) error {
	if e := r.unlockNode(ctx, &n); e != nil {
		return e
	}
	return r.checkNodeUnlocked(ctx, n)
}

func (r *Runner) checkNodeUnlocked(ctx context.Context, n taskNode) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	e := newPeer(n).probe(ctx)
	health := "online"
	if e != nil {
		health = "offline"
	}
	_, _ = r.db.Exec(context.WithoutCancel(ctx), "UPDATE offline_nodes SET checked_at=?,health=? WHERE id=?", domain.NowUTC(), health, n.ID)
	return e
}

func (r *Runner) heartbeat(ctx context.Context) {
	st, e := db.Settings(ctx, r.db, r.offline.cfg)
	if e != nil || !st.OfflineEnabled {
		return
	}
	nodes, e := r.taskNodes(ctx, st)
	if e != nil {
		return
	}
	for _, n := range nodes {
		if ctx.Err() != nil {
			return
		}
		if n.Enabled {
			_ = r.checkNode(ctx, n)
		}
	}
}
