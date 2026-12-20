package files

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// ShareGrant carries the versioned scope of an already authorized save, not
// the URL token, password, session or payment cookie.
type ShareGrant struct {
	ShareID, NodeID, GuestID string
	Version, AuthVersion     int
	UnlockUntil              int64
}

func (s *Service) SetShareReader(fn func(context.Context, db.Reader, ShareGrant) ([]SharedEntry, error)) {
	s.shareReader = fn
}

type copyQueue interface {
	fileAppRunner
	EnqueueTx(context.Context, *db.Tx, string, string, map[string]any, string) (string, error)
}

type copyPlan struct {
	Parent   string
	Name     string
	AutoBase string
	Grant    *ShareGrant `json:",omitempty"`
	Source   []SharedEntry
}

type copyProgress struct {
	TotalFiles int    `json:"total_files"`
	Completed  int    `json:"completed_files"`
	Total      int64  `json:"total_bytes,string"`
	Copied     int64  `json:"copied_bytes,string"`
	Node       string `json:"node_id,omitempty"`
	Parent     string `json:"parent_id,omitempty"`
	Name       string `json:"display_name,omitempty"`
}

func (p *copyPlan) totals() copyProgress {
	var v copyProgress
	for _, item := range p.Source {
		if item.Kind == "file" {
			v.TotalFiles++
			v.Total += item.Object.SizeBytes
		}
	}
	return v
}

// QueueShared returns an empty job ID when the caller should save synchronously.
func (s *Service) QueueShared(r *http.Request, parent string, entries []SharedEntry, grant ShareGrant) (string, error) {
	if len(entries) == 0 {
		return "", errInvalid("分享内容无效")
	}
	return s.queueCopy(r, copyPlan{Parent: parent, Name: entries[0].Name, AutoBase: entries[0].Name, Grant: &grant, Source: entries})
}

func (s *Service) queueCopy(r *http.Request, plan copyPlan) (string, error) {
	if r.Method != http.MethodPost {
		return "", nil
	}
	mode := r.URL.Query().Get("background")
	if mode == "" {
		return "", nil
	}
	count := plan.totals()
	switch mode {
	case "auto":
		if count.TotalFiles < 100 && count.Total < 64<<20 {
			return "", nil
		}
	case "1":
	default:
		return "", errInvalid("无效的后台处理方式")
	}
	runner, ok := s.jobs.(copyQueue)
	if !ok || plan.Grant != nil && s.shareReader == nil {
		return "", errStorageUnavailable("后台任务服务未启用")
	}
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	uid := p.UserID
	kind := "file_copy"
	var grant ShareGrant
	if plan.Grant != nil {
		grant = *plan.Grant
		kind = "share_save"
	}
	if ae := s.checkCopyParent(ctx, s.database, uid, plan.Parent, plan.Grant != nil); ae != nil {
		return "", ae
	}
	if ae := CheckDAVLock(ctx, s.database, uid, plan.Parent, false); ae != nil {
		return "", ae
	}
	for _, entry := range plan.Source {
		if entry.ID == plan.Parent {
			return "", errInvalid("请选择源目录以外的位置")
		}
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return "", err
	}
	payload := map[string]any{"name": plan.Name, "parent_id": plan.Parent, "total_files": count.TotalFiles, "total_bytes": strconv.FormatInt(count.Total, 10)}
	var id string
	op := newID("copy")
	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		if e := auth.ReserveQuotaTx(ctx, tx, uid, op, count.Total); e != nil {
			return e
		}
		var e error
		id, e = runner.EnqueueTx(ctx, tx, uid, kind, payload, httpwrap.RequestID(ctx))
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO copy_plans(job_id,plan_json,operation_id,share_id,auth_version) VALUES (?,?,?,?,?)`, id, string(data), op, grant.ShareID, grant.AuthVersion)
		return e
	})
	if err != nil {
		return "", err
	}
	runner.NotifyChange(ctx, id, false)
	return id, nil
}
