package admin

import (
	"database/sql"
	"encoding/json"
	"math"
	"math/big"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/jobs"
)

type copyProgress struct {
	CompletedFiles int    `json:"completed_files"`
	TotalFiles     int    `json:"total_files"`
	CopiedBytes    string `json:"copied_bytes"`
	TotalBytes     string `json:"total_bytes"`
}

type job struct {
	Result       any    `json:"result,omitempty"`
	ID           string `json:"id"`
	UserID       string `json:"user_id"`
	UserName     string `json:"user_name"`
	UserEmail    string `json:"user_email"`
	Kind         string `json:"kind"`
	Status       string `json:"status"`
	Stage        string `json:"stage"`
	Attempt      int    `json:"attempt"`
	MaxAttempts  int    `json:"max_attempts"`
	Progress     int    `json:"progress"`
	ErrorCode    string `json:"error_code"`
	ErrorMessage string `json:"error_message"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

const jobQuery = `SELECT j.id,j.user_id,COALESCE(u.name,'') AS user_name,COALESCE(u.email,'') AS user_email,
 j.kind,j.status,j.stage,j.attempt,j.max_attempts,j.progress,j.error_code,j.error_message,j.created_at,j.updated_at, CASE WHEN j.kind IN ('offline_download','file_copy','share_save') THEN j.result_json ELSE NULL END AS execution_result
 FROM jobs j LEFT JOIN users u ON u.id=j.user_id`

func scanJob(sc scanner) (job, error) {
	var j job
	var result *string
	err := sc.Scan(&j.ID, &j.UserID, &j.UserName, &j.UserEmail, &j.Kind, &j.Status, &j.Stage, &j.Attempt, &j.MaxAttempts, &j.Progress, &j.ErrorCode, &j.ErrorMessage, &j.CreatedAt, &j.UpdatedAt, &result)
	if err == nil && result != nil && *result != "" && *result != "{}" {
		if j.Kind == "offline_download" {
			j.Result = &jobs.OfflineExecution{}
		} else {
			j.Result = &copyProgress{}
		}
		err = json.Unmarshal([]byte(*result), j.Result)
	}
	j.ErrorMessage = jobs.SanitizeJobErrorMessage(j.ErrorMessage)
	return j, err
}
func (s *Service) listJobs(r *http.Request) (any, error) {
	q := r.URL.Query()
	switch q.Get("status") {
	case "", domain.JobQueued, domain.JobRunning, domain.JobPaused, domain.JobFailed, domain.JobSucceeded, domain.JobCanceled:
	default:
		return nil, invalid("status", "任务状态无效")
	}
	var f filters
	f.equal("status", q.Get("status"))
	f.equal("kind", q.Get("kind"))
	f.search(q.Get("q"), "id", "kind", "stage", "user_id", "user_name", "user_email", "error_code")
	return paginate(r.Context(), s.db, r, jobQuery, f, "created_at", nil, scanJob)
}

func (s *Service) retryJob(r *http.Request) (any, error)  { return s.changeJob(r, false) }
func (s *Service) cancelJob(r *http.Request) (any, error) { return s.changeJob(r, true) }
func (s *Service) changeJob(r *http.Request, cancel bool) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	action := "retry"
	if cancel {
		action = "cancel"
	}
	var j job
	err := s.mutate(r, "job."+action, "job", id, func(tx *db.Tx) error {
		if err := jobs.ControlTx(ctx, tx, id, action); err != nil {
			return err
		}
		var err error
		j, err = scanJob(tx.QueryRow(ctx, jobQuery+" WHERE j.id=?", id))
		return err
	})
	if err == nil {
		s.runner.NotifyChange(ctx, id, cancel)
	}
	return j, err
}

func (s *Service) deleteJob(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	if s.runner != nil {
		s.runner.SettleOfflineJob(ctx, id)
	}
	err := s.mutate(r, "job.delete", "job", id, func(tx *db.Tx) error {
		return jobs.DeleteTx(ctx, tx, id)
	})
	return nil, err
}

const (
	storageWarningThresholdPercent  = 80
	storageCriticalThresholdPercent = 90
	overviewAlertLimit              = 20
	offlineProbeFreshness           = 3 * time.Minute
)

var (
	bigHundred  = big.NewInt(100)
	bigThousand = big.NewInt(1000)
	bigWarnPct  = big.NewInt(storageWarningThresholdPercent)
	bigCritPct  = big.NewInt(storageCriticalThresholdPercent)
)

type probeObserver interface {
	LastProbe(id, updatedAt string) *domain.ProbeResult
}

type overviewStorageWatermark struct {
	PolicyID            string   `json:"policy_id"`
	Name                string   `json:"name"`
	Label               string   `json:"label"`
	Driver              string   `json:"driver"`
	QuotaTotalBytes     string   `json:"quota_total_bytes"`
	QuotaUsedBytes      string   `json:"quota_used_bytes"`
	QuotaReservedBytes  string   `json:"quota_reserved_bytes"`
	QuotaOccupiedBytes  string   `json:"quota_occupied_bytes"`
	QuotaAvailableBytes string   `json:"quota_available_bytes"`
	OpenUploadCount     int      `json:"open_upload_count"`
	UsagePercent        *float64 `json:"usage_percent"`
	Watermark           string   `json:"watermark"`
}

type overviewStorageCapacity struct {
	QuotaTotalBytes     string                     `json:"quota_total_bytes"`
	QuotaUsedBytes      string                     `json:"quota_used_bytes"`
	QuotaReservedBytes  string                     `json:"quota_reserved_bytes"`
	QuotaOccupiedBytes  string                     `json:"quota_occupied_bytes"`
	QuotaAvailableBytes string                     `json:"quota_available_bytes"`
	OpenUploadCount     int                        `json:"open_upload_count"`
	UsagePercent        *float64                   `json:"usage_percent"`
	HighestUsagePercent *float64                   `json:"highest_usage_percent"`
	Watermark           string                     `json:"watermark"`
	WarningThreshold    int                        `json:"warning_threshold_percent"`
	CriticalThreshold   int                        `json:"critical_threshold_percent"`
	WarningCount        int                        `json:"warning_count"`
	CriticalCount       int                        `json:"critical_count"`
	Alerts              []overviewStorageWatermark `json:"alerts"`
}

type overviewProbeIssue struct {
	Kind      string `json:"kind"`
	TargetID  string `json:"target_id"`
	Name      string `json:"name"`
	Label     string `json:"label"`
	Driver    string `json:"driver"`
	Message   string `json:"message"`
	LatencyMs *int64 `json:"latency_ms,omitempty"`
	CheckedAt string `json:"checked_at"`
}

type overviewProbeHealth struct {
	CheckedCount   int                  `json:"checked_count"`
	HealthyCount   int                  `json:"healthy_count"`
	FailedCount    int                  `json:"failed_count"`
	UncheckedCount int                  `json:"unchecked_count"`
	LastCheckedAt  *string              `json:"last_checked_at"`
	Issues         []overviewProbeIssue `json:"issues"`
}

type overview struct {
	PendingReports         int                     `json:"pending_reports"`
	PendingAppeals         int                     `json:"pending_appeals"`
	ActiveAnnouncements    int                     `json:"active_announcements"`
	ScheduledAnnouncements int                     `json:"scheduled_announcements"`
	Users                  int                     `json:"total_users"`
	Active                 int                     `json:"active_users"`
	Disabled               int                     `json:"disabled_users"`
	Groups                 int                     `json:"total_groups"`
	Policies               int                     `json:"total_policies"`
	Enabled                int                     `json:"enabled_policies"`
	Files                  int                     `json:"total_files"`
	Folders                int                     `json:"total_folders"`
	Used                   int64                   `json:"used_bytes,string"`
	Shares                 int                     `json:"active_shares"`
	Trash                  int                     `json:"trash_count"`
	Reclaimable            int64                   `json:"reclaimable_bytes,string"`
	Jobs                   map[string]int          `json:"jobs"`
	OldestQueuedWaitSec    *float64                `json:"oldest_queued_wait_seconds"`
	StorageCapacity        overviewStorageCapacity `json:"storage_capacity"`
	ProbeHealth            overviewProbeHealth     `json:"probe_health"`
	Audit                  int                     `json:"audit_events_24h"`
	Free                   *string                 `json:"free_disk_bytes"`
	Dialect                db.Dialect              `json:"database_dialect"`
	UpdatedAt              string                  `json:"updated_at"`
}

func safeAddBytes(a, b int64) int64 {
	if a < 0 {
		a = 0
	}
	if b < 0 {
		b = 0
	}
	if b > math.MaxInt64-a {
		return math.MaxInt64
	}
	return a + b
}

func storageWatermark(occupied, total int64) (*float64, string) {
	if occupied < 0 {
		occupied = 0
	}
	if total <= 0 {
		if occupied > 0 {
			return nil, "critical"
		}
		return nil, "unknown"
	}
	occBig := big.NewInt(occupied)
	totBig := big.NewInt(total)
	tenths := new(big.Int).Mul(occBig, bigThousand)
	tenths.Quo(tenths, totBig)
	var pct float64
	if tenths.IsInt64() {
		pct = float64(tenths.Int64()) / 10.0
	} else {
		pct, _ = new(big.Rat).SetFrac(tenths, big.NewInt(10)).Float64()
	}
	occ100 := new(big.Int).Mul(occBig, bigHundred)
	if occ100.Cmp(new(big.Int).Mul(totBig, bigCritPct)) >= 0 {
		return &pct, "critical"
	}
	if occ100.Cmp(new(big.Int).Mul(totBig, bigWarnPct)) >= 0 {
		return &pct, "warning"
	}
	return &pct, "normal"
}

func (s *Service) overview(r *http.Request) (any, error) {
	ctx := r.Context()
	now := time.Now().UTC()
	announcementNow := now.Format(db.AnnouncementTimeLayout)
	o := overview{
		Dialect:   s.db.Dialect,
		UpdatedAt: now.Format(time.RFC3339Nano),
		Jobs:      map[string]int{"queued": 0, "running": 0, "paused": 0, "succeeded": 0, "failed": 0, "canceled": 0},
		StorageCapacity: overviewStorageCapacity{
			QuotaTotalBytes:     "0",
			QuotaUsedBytes:      "0",
			QuotaReservedBytes:  "0",
			QuotaOccupiedBytes:  "0",
			QuotaAvailableBytes: "0",
			Watermark:           "unknown",
			WarningThreshold:    storageWarningThresholdPercent,
			CriticalThreshold:   storageCriticalThresholdPercent,
			Alerts:              []overviewStorageWatermark{},
		},
		ProbeHealth: overviewProbeHealth{
			Issues: []overviewProbeIssue{},
		},
	}
	var oldestQueued sql.NullString
	err := s.db.QueryRow(ctx, `SELECT
 (SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM users WHERE status='active'),(SELECT COUNT(*) FROM users WHERE status='disabled'),
 (SELECT COUNT(*) FROM groups),(SELECT COUNT(*) FROM storage_policies),(SELECT COUNT(*) FROM storage_policies WHERE enabled=1),
 (SELECT COUNT(*) FROM nodes WHERE deleted_at IS NULL AND kind='file'),(SELECT COUNT(*) FROM nodes WHERE deleted_at IS NULL AND kind='folder'),
 (SELECT COALESCE(SUM(size_bytes),0) FROM nodes WHERE kind='file' AND deleted_at IS NULL),
 (SELECT COUNT(*) FROM shares s JOIN nodes n ON n.id=s.node_id WHERE n.deleted_at IS NULL AND s.revoked_at IS NULL AND (s.expires_at IS NULL OR REPLACE(s.expires_at,'Z','')>REPLACE(?,'Z',''))),
 (SELECT COUNT(*) FROM nodes n WHERE `+trashRoots+`),
 (SELECT COALESCE(SUM(size_bytes),0) FROM nodes WHERE kind='file' AND deleted_at IS NOT NULL)
 + (SELECT COALESCE(SUM(h.size_bytes),0) FROM file_history h JOIN nodes n ON n.id=h.node_id WHERE n.deleted_at IS NOT NULL),
 (SELECT COUNT(*) FROM audit_logs WHERE occurred_at>=?),
 (SELECT COUNT(*) FROM abuse_reports WHERE status='pending'),
 (SELECT COUNT(*) FROM report_appeals WHERE status='pending'),
 (SELECT COUNT(*) FROM announcements WHERE status='published' AND (starts_at IS NULL OR starts_at<=?) AND (ends_at IS NULL OR ends_at>?)),
 (SELECT COUNT(*) FROM announcements WHERE status='published' AND starts_at>?),
 (SELECT MIN(created_at) FROM jobs WHERE status='queued' AND created_at<>'')`,
		o.UpdatedAt, now.Add(-24*time.Hour).Format(time.RFC3339Nano),
		announcementNow, announcementNow, announcementNow).Scan(
		&o.Users, &o.Active, &o.Disabled, &o.Groups, &o.Policies, &o.Enabled, &o.Files, &o.Folders, &o.Used, &o.Shares, &o.Trash, &o.Reclaimable, &o.Audit,
		&o.PendingReports, &o.PendingAppeals, &o.ActiveAnnouncements, &o.ScheduledAnnouncements, &oldestQueued)
	if err != nil {
		return nil, err
	}
	if oldestQueued.Valid {
		if t, ok := parseTimeValue(oldestQueued.String); ok {
			waitSec := now.Sub(t).Seconds()
			if waitSec < 0 {
				waitSec = 0
			}
			o.OldestQueuedWaitSec = &waitSec
		}
	}

	rows, err := s.db.Query(ctx, "SELECT status,COUNT(*) FROM jobs GROUP BY status")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			_ = rows.Close()
			return nil, err
		}
		o.Jobs[status] = n
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	var observer probeObserver
	if reg, ok := s.storageReg.(probeObserver); ok {
		observer = reg
	}
	var lastCheckedTime time.Time
	var lastCheckedRaw string

	policyRows, err := s.db.Query(ctx, `SELECT p.id, p.name, p.label, p.driver, p.updated_at, p.quota_total_bytes,
 CAST(COALESCE(o.used_bytes, 0) + COALESCE(n.unbacked_bytes, 0) AS BIGINT),
 CAST(COALESCE(u.reserved_bytes, 0) AS BIGINT),
 COALESCE(u.open_uploads, 0)
FROM storage_policies p
LEFT JOIN (
 SELECT policy_id, SUM(size_bytes) AS used_bytes
 FROM objects
 GROUP BY policy_id
) o ON o.policy_id = p.id
LEFT JOIN (
 SELECT policy_id, SUM(size_bytes) AS unbacked_bytes
 FROM nodes
 WHERE object_id IS NULL AND deleted_at IS NULL AND kind = 'file'
 GROUP BY policy_id
) n ON n.policy_id = p.id
LEFT JOIN (
 SELECT policy_id, SUM(total_size_bytes) AS reserved_bytes, COUNT(*) AS open_uploads
 FROM upload_sessions
 WHERE status = 'open'
 GROUP BY policy_id
) u ON u.policy_id = p.id
WHERE p.enabled = 1
ORDER BY p.is_default DESC, p.id ASC`)
	if err != nil {
		return nil, err
	}
	var sumTotal, sumUsed, sumReserved, sumOccupied, sumAvailable int64
	var sumOpenUploads int
	var highestPct *float64
	for policyRows.Next() {
		var id, name, label, driver, updatedAt string
		var total, used, reserved int64
		var openUploads int
		if err := policyRows.Scan(&id, &name, &label, &driver, &updatedAt, &total, &used, &reserved, &openUploads); err != nil {
			_ = policyRows.Close()
			return nil, err
		}
		if total < 0 {
			total = 0
		}
		if used < 0 {
			used = 0
		}
		if reserved < 0 {
			reserved = 0
		}
		occupied := safeAddBytes(used, reserved)
		available := max(int64(0), total-occupied)
		sumTotal = safeAddBytes(sumTotal, total)
		sumUsed = safeAddBytes(sumUsed, used)
		sumReserved = safeAddBytes(sumReserved, reserved)
		sumOccupied = safeAddBytes(sumOccupied, occupied)
		sumAvailable = safeAddBytes(sumAvailable, available)
		sumOpenUploads += openUploads

		pct, level := storageWatermark(occupied, total)
		if pct != nil && (highestPct == nil || *pct > *highestPct) {
			v := *pct
			highestPct = &v
		}
		switch level {
		case "critical":
			o.StorageCapacity.CriticalCount++
			o.StorageCapacity.Alerts = append(o.StorageCapacity.Alerts, overviewStorageWatermark{
				PolicyID:            id,
				Name:                name,
				Label:               label,
				Driver:              driver,
				QuotaTotalBytes:     domain.FormatBytesString(total),
				QuotaUsedBytes:      domain.FormatBytesString(used),
				QuotaReservedBytes:  domain.FormatBytesString(reserved),
				QuotaOccupiedBytes:  domain.FormatBytesString(occupied),
				QuotaAvailableBytes: domain.FormatBytesString(available),
				OpenUploadCount:     openUploads,
				UsagePercent:        pct,
				Watermark:           level,
			})
		case "warning":
			o.StorageCapacity.WarningCount++
			o.StorageCapacity.Alerts = append(o.StorageCapacity.Alerts, overviewStorageWatermark{
				PolicyID:            id,
				Name:                name,
				Label:               label,
				Driver:              driver,
				QuotaTotalBytes:     domain.FormatBytesString(total),
				QuotaUsedBytes:      domain.FormatBytesString(used),
				QuotaReservedBytes:  domain.FormatBytesString(reserved),
				QuotaOccupiedBytes:  domain.FormatBytesString(occupied),
				QuotaAvailableBytes: domain.FormatBytesString(available),
				OpenUploadCount:     openUploads,
				UsagePercent:        pct,
				Watermark:           level,
			})
		}

		var lp *domain.ProbeResult
		if observer != nil {
			lp = observer.LastProbe(id, updatedAt)
		}
		if lp == nil {
			o.ProbeHealth.UncheckedCount++
		} else {
			o.ProbeHealth.CheckedCount++
			if t, ok := parseTimeValue(lp.CheckedAt); ok && (lastCheckedRaw == "" || t.After(lastCheckedTime)) {
				lastCheckedTime, lastCheckedRaw = t, lp.CheckedAt
			}
			if lp.Healthy {
				o.ProbeHealth.HealthyCount++
			} else {
				o.ProbeHealth.FailedCount++
				msg := strings.TrimSpace(lp.Message)
				if msg == "" {
					msg = "存储探测失败"
				}
				lat := lp.LatencyMs
				o.ProbeHealth.Issues = append(o.ProbeHealth.Issues, overviewProbeIssue{
					Kind:      "storage_policy",
					TargetID:  id,
					Name:      name,
					Label:     label,
					Driver:    driver,
					Message:   msg,
					LatencyMs: &lat,
					CheckedAt: lp.CheckedAt,
				})
			}
		}
	}
	if err := policyRows.Err(); err != nil {
		_ = policyRows.Close()
		return nil, err
	}
	_ = policyRows.Close()

	o.StorageCapacity.QuotaTotalBytes = domain.FormatBytesString(sumTotal)
	o.StorageCapacity.QuotaUsedBytes = domain.FormatBytesString(sumUsed)
	o.StorageCapacity.QuotaReservedBytes = domain.FormatBytesString(sumReserved)
	o.StorageCapacity.QuotaOccupiedBytes = domain.FormatBytesString(sumOccupied)
	o.StorageCapacity.QuotaAvailableBytes = domain.FormatBytesString(sumAvailable)
	o.StorageCapacity.OpenUploadCount = sumOpenUploads
	aggPct, aggLevel := storageWatermark(sumOccupied, sumTotal)
	o.StorageCapacity.UsagePercent = aggPct
	o.StorageCapacity.HighestUsagePercent = highestPct
	switch {
	case o.StorageCapacity.CriticalCount > 0 || aggLevel == "critical":
		o.StorageCapacity.Watermark = "critical"
	case o.StorageCapacity.WarningCount > 0 || aggLevel == "warning":
		o.StorageCapacity.Watermark = "warning"
	case aggPct != nil:
		o.StorageCapacity.Watermark = "normal"
	default:
		o.StorageCapacity.Watermark = "unknown"
	}

	sort.Slice(o.StorageCapacity.Alerts, func(i, j int) bool {
		a, b := o.StorageCapacity.Alerts[i], o.StorageCapacity.Alerts[j]
		if a.Watermark != b.Watermark {
			return a.Watermark == "critical"
		}
		if (a.UsagePercent == nil) != (b.UsagePercent == nil) {
			return a.UsagePercent == nil
		}
		if a.UsagePercent != nil && b.UsagePercent != nil && *a.UsagePercent != *b.UsagePercent {
			return *a.UsagePercent > *b.UsagePercent
		}
		return a.PolicyID < b.PolicyID
	})
	if len(o.StorageCapacity.Alerts) > overviewAlertLimit {
		o.StorageCapacity.Alerts = o.StorageCapacity.Alerts[:overviewAlertLimit]
	}

	nodeRows, err := s.db.Query(ctx, `SELECT id, config_json, checked_at, health,
 CASE WHEN id='legacy-aria2' THEN COALESCE((SELECT MAX(updated_at) FROM system_settings WHERE key IN ('aria2_enabled','aria2_rpc_url','secret:aria2')), '') ELSE '' END,
 CASE WHEN id='legacy-aria2' THEN COALESCE((SELECT value_json FROM system_settings WHERE key='aria2_enabled'), 'false') ELSE 'true' END,
 CASE WHEN id='legacy-aria2' THEN COALESCE((SELECT value_json FROM system_settings WHERE key='aria2_rpc_url'), '""') ELSE '' END
FROM offline_nodes ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for nodeRows.Next() {
		var id, cfgJSON, checkedAt, health, ariaUpdatedAt, ariaEnabledJSON, ariaURLJSON string
		if err := nodeRows.Scan(&id, &cfgJSON, &checkedAt, &health, &ariaUpdatedAt, &ariaEnabledJSON, &ariaURLJSON); err != nil {
			_ = nodeRows.Close()
			return nil, err
		}
		if id == "legacy-aria2" {
			var ariaEnabled bool
			var ariaURL string
			_ = json.Unmarshal([]byte(ariaEnabledJSON), &ariaEnabled)
			_ = json.Unmarshal([]byte(ariaURLJSON), &ariaURL)
			if !ariaEnabled || strings.TrimSpace(ariaURL) == "" {
				continue
			}
		}
		var cfg struct {
			Name    string `json:"name"`
			Engine  string `json:"engine"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil || !cfg.Enabled {
			continue
		}
		checkedTime, ok := parseTimeValue(checkedAt)
		if !ok || now.Sub(checkedTime) > offlineProbeFreshness {
			o.ProbeHealth.UncheckedCount++
			continue
		}
		if changed, ok := parseTimeValue(ariaUpdatedAt); ok && !checkedTime.After(changed) {
			o.ProbeHealth.UncheckedCount++
			continue
		}
		switch health {
		case "online":
			o.ProbeHealth.CheckedCount++
			o.ProbeHealth.HealthyCount++
			if lastCheckedRaw == "" || checkedTime.After(lastCheckedTime) {
				lastCheckedTime, lastCheckedRaw = checkedTime, checkedAt
			}
		case "offline":
			o.ProbeHealth.CheckedCount++
			o.ProbeHealth.FailedCount++
			if lastCheckedRaw == "" || checkedTime.After(lastCheckedTime) {
				lastCheckedTime, lastCheckedRaw = checkedTime, checkedAt
			}
			name := strings.TrimSpace(cfg.Name)
			if name == "" {
				name = id
			}
			o.ProbeHealth.Issues = append(o.ProbeHealth.Issues, overviewProbeIssue{
				Kind:      "offline_node",
				TargetID:  id,
				Name:      name,
				Label:     name,
				Driver:    cfg.Engine,
				Message:   "下载节点离线",
				CheckedAt: checkedAt,
			})
		default:
			o.ProbeHealth.UncheckedCount++
		}
	}
	if err := nodeRows.Err(); err != nil {
		_ = nodeRows.Close()
		return nil, err
	}
	_ = nodeRows.Close()

	if lastCheckedRaw != "" {
		v := lastCheckedRaw
		o.ProbeHealth.LastCheckedAt = &v
	}
	sort.Slice(o.ProbeHealth.Issues, func(i, j int) bool {
		a, b := o.ProbeHealth.Issues[i], o.ProbeHealth.Issues[j]
		ta, oka := parseTimeValue(a.CheckedAt)
		tb, okb := parseTimeValue(b.CheckedAt)
		if oka && okb && !ta.Equal(tb) {
			return ta.After(tb)
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.TargetID < b.TargetID
	})
	if len(o.ProbeHealth.Issues) > overviewAlertLimit {
		o.ProbeHealth.Issues = o.ProbeHealth.Issues[:overviewAlertLimit]
	}

	dir := "."
	if s.cfg != nil {
		dir = s.cfg.DataDir
	}
	if n, err := freeDiskBytes(dir); err == nil {
		v := domain.FormatBytesString(n)
		o.Free = &v
	}
	return o, nil
}
