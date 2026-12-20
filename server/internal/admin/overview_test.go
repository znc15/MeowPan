package admin

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/storage"
)

type spyProbeRegistry struct {
	*fakeRegistry
	probes      map[string]*domain.ProbeResult
	probeCalled int
}

func (r *spyProbeRegistry) LastProbe(id, updatedAt string) *domain.ProbeResult {
	res := r.probes[id+"|"+updatedAt]
	if res == nil {
		return nil
	}
	cp := *res
	return &cp
}

func (r *spyProbeRegistry) ProbePolicy(ctx context.Context, id string) (*domain.ProbeResult, *domain.APIError) {
	r.probeCalled++
	return r.fakeRegistry.ProbePolicy(ctx, id)
}

func TestOverviewQueueWaitAndEmptyDefaults(t *testing.T) {
	e := newAdminEnv(t)

	// Authorization parity: anonymous 401, user/operator 403, admin 200.
	if rec := e.do(http.MethodGet, "/api/v1/admin/overview", nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous overview: got %d want 401", rec.Code)
	}
	if rec := e.do(http.MethodGet, "/api/v1/admin/overview", nil, "u1", domain.RoleUser); rec.Code != http.StatusForbidden {
		t.Fatalf("user overview: got %d want 403", rec.Code)
	}
	if rec := e.do(http.MethodGet, "/api/v1/admin/overview", nil, "op1", domain.RoleOperator); rec.Code != http.StatusForbidden {
		t.Fatalf("operator overview: got %d want 403", rec.Code)
	}

	var o overview
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.OldestQueuedWaitSec != nil {
		t.Fatalf("expected nil oldest_queued_wait_seconds on empty queue, got %v", *o.OldestQueuedWaitSec)
	}
	if o.StorageCapacity.Watermark != "normal" || o.StorageCapacity.UsagePercent == nil || *o.StorageCapacity.UsagePercent != 0 {
		t.Fatalf("unexpected default storage_capacity: %+v", o.StorageCapacity)
	}
	if o.StorageCapacity.WarningThreshold != 80 || o.StorageCapacity.CriticalThreshold != 90 {
		t.Fatalf("unexpected thresholds: %+v", o.StorageCapacity)
	}
	if o.ProbeHealth.CheckedCount != 0 || o.ProbeHealth.UncheckedCount != 1 || o.ProbeHealth.LastCheckedAt != nil || len(o.ProbeHealth.Issues) != 0 {
		t.Fatalf("unexpected default probe_health: %+v", o.ProbeHealth)
	}

	now := time.Now().UTC()
	// Non-queued jobs do not produce a queue wait duration.
	for _, st := range []string{"running", "paused", "succeeded", "failed", "canceled"} {
		e.exec(`INSERT INTO jobs(id,user_id,kind,status,stage,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
			"job-"+st, "usr-admin", "file_copy", st, st, now.Add(-15*time.Minute).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	}
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.OldestQueuedWaitSec != nil {
		t.Fatalf("non-queued jobs should keep wait nil, got %v", *o.OldestQueuedWaitSec)
	}

	// Queued jobs select the oldest waiting timestamp.
	e.exec(`INSERT INTO jobs(id,user_id,kind,status,stage,created_at,updated_at) VALUES
		('q-new','usr-admin','file_copy','queued','queued',?,?),
		('q-old','usr-admin','file_copy','queued','queued',?,?)`,
		now.Add(-2*time.Minute).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
		now.Add(-8*time.Minute).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.OldestQueuedWaitSec == nil || *o.OldestQueuedWaitSec < 470 {
		t.Fatalf("expected >=470s wait for 8m old job, got %v", o.OldestQueuedWaitSec)
	}

	// Draining the oldest job moves the wait to the remaining queued job.
	e.exec(`UPDATE jobs SET status='running' WHERE id='q-old'`)
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.OldestQueuedWaitSec == nil || *o.OldestQueuedWaitSec < 110 || *o.OldestQueuedWaitSec > 200 {
		t.Fatalf("expected ~120s wait after draining q-old, got %v", o.OldestQueuedWaitSec)
	}

	// Future clock skew clamps to 0 instead of returning negative seconds.
	e.exec(`UPDATE jobs SET status='succeeded' WHERE id='q-new'`)
	e.exec(`INSERT INTO jobs(id,user_id,kind,status,stage,created_at,updated_at) VALUES('q-future','usr-admin','file_copy','queued','queued',?,?)`,
		now.Add(10*time.Minute).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.OldestQueuedWaitSec == nil || *o.OldestQueuedWaitSec != 0 {
		t.Fatalf("expected future timestamp clamped to 0, got %v", o.OldestQueuedWaitSec)
	}
}

func TestOverviewStorageWatermarksIncludingReservations(t *testing.T) {
	e := newAdminEnv(t)
	now := domain.NowUTC()

	// Exact boundary check on pol-local (total = 10000).
	e.exec(`UPDATE storage_policies SET quota_total_bytes=10000 WHERE id='pol-local'`)
	// 3000 physical object + 999 unbacked active file + 4000 open upload reservation = 7999 (79.9%).
	e.exec(`INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES('obj-1','pol-local','k1',3000,?)`, now)
	e.exec(`INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,policy_id,object_id,size_bytes,created_at,updated_at)
		VALUES('node-unbacked','usr-admin','usr-admin','u.bin','u.bin','file','pol-local',NULL,999,?,?)`, now, now)
	e.exec(`INSERT INTO upload_sessions(id,user_id,display_name,normalized_name,policy_id,storage_key,total_size_bytes,confirmed_bytes,operation_id,status,expires_at,created_at,updated_at) VALUES
		('up-open','usr-admin','a','a','pol-local','s1',4000,100,'op-1','open','2099-01-01T00:00:00Z',?,?),
		('up-done','usr-admin','b','b','pol-local','s2',9000,9000,'op-2','completed','2099-01-01T00:00:00Z',?,?),
		('up-cancel','usr-admin','c','c','pol-local','s3',9000,0,'op-3','canceled','2099-01-01T00:00:00Z',?,?)`,
		now, now, now, now, now, now)

	var o overview
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	sc := o.StorageCapacity
	if sc.QuotaUsedBytes != "3999" || sc.QuotaReservedBytes != "4000" || sc.QuotaOccupiedBytes != "7999" || sc.QuotaAvailableBytes != "2001" || sc.OpenUploadCount != 1 {
		t.Fatalf("79.9%% byte accounting mismatch: %+v", sc)
	}
	if sc.UsagePercent == nil || *sc.UsagePercent != 79.9 || sc.Watermark != "normal" || len(sc.Alerts) != 0 {
		t.Fatalf("79.9%% should stay normal without alerts: %+v", sc)
	}

	// Add 1 byte to open reservation -> exact 80.0% -> warning.
	e.exec(`UPDATE upload_sessions SET total_size_bytes=4001 WHERE id='up-open'`)
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	sc = o.StorageCapacity
	if sc.UsagePercent == nil || *sc.UsagePercent != 80.0 || sc.Watermark != "warning" || sc.WarningCount != 1 || sc.CriticalCount != 0 || len(sc.Alerts) != 1 {
		t.Fatalf("80.0%% should trigger warning: %+v", sc)
	}
	if sc.Alerts[0].PolicyID != "pol-local" || sc.Alerts[0].Watermark != "warning" || sc.Alerts[0].QuotaReservedBytes != "4001" {
		t.Fatalf("unexpected 80%% alert item: %+v", sc.Alerts[0])
	}

	// 89.99% (8999/10000) stays warning, floored to 89.9%.
	e.exec(`UPDATE upload_sessions SET total_size_bytes=5000 WHERE id='up-open'`)
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	sc = o.StorageCapacity
	if sc.UsagePercent == nil || *sc.UsagePercent != 89.9 || sc.Watermark != "warning" || sc.CriticalCount != 0 {
		t.Fatalf("89.99%% should stay warning at 89.9: %+v", sc)
	}

	// Exact 90.0% (9000/10000) escalates to critical.
	e.exec(`UPDATE upload_sessions SET total_size_bytes=5001 WHERE id='up-open'`)
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	sc = o.StorageCapacity
	if sc.UsagePercent == nil || *sc.UsagePercent != 90.0 || sc.Watermark != "critical" || sc.CriticalCount != 1 || sc.WarningCount != 0 {
		t.Fatalf("90.0%% should escalate to critical: %+v", sc)
	}

	// Disabled policy over 95% must not pollute enabled capacity or alerts.
	e.exec(`UPDATE storage_policies SET quota_total_bytes=100, enabled=0 WHERE id='pol-s3'`)
	e.exec(`INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES('obj-s3','pol-s3','ks3',96,?)`, now)
	// Add a second enabled healthy policy (total=100000, used=0) and a third enabled warning policy (82%).
	e.exec(`INSERT INTO storage_policies(id,name,label,driver,region,quota_total_bytes,enabled,is_default,created_at,updated_at) VALUES
		('pol-big','大容量','大容量卷','local','local',100000,1,0,?,?),
		('pol-warn','中水位','中水位卷','local','local',1000,1,0,?,?)`, now, now, now, now)
	e.exec(`INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES('obj-warn','pol-warn','kw',820,?)`, now)

	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	sc = o.StorageCapacity
	// Aggregate across enabled policies: occupied = 9000+0+820 = 9820, total = 10000+100000+1000 = 111000 (~8.8%),
	// while highest policy is 90.0% critical so overall watermark must stay critical.
	if sc.Watermark != "critical" || sc.CriticalCount != 1 || sc.WarningCount != 1 || len(sc.Alerts) != 2 {
		t.Fatalf("multi-policy watermark mismatch: %+v", sc)
	}
	if sc.HighestUsagePercent == nil || *sc.HighestUsagePercent != 90.0 {
		t.Fatalf("expected highest_usage_percent 90.0, got %v", sc.HighestUsagePercent)
	}
	if sc.Alerts[0].PolicyID != "pol-local" || sc.Alerts[1].PolicyID != "pol-warn" {
		t.Fatalf("expected alerts sorted critical first then warning: %+v", sc.Alerts)
	}

	// Zero quota with zero occupied yields unknown; zero quota with occupied > 0 yields critical with nil usage_percent.
	e.exec(`DELETE FROM objects; DELETE FROM nodes; DELETE FROM upload_sessions`)
	e.exec(`UPDATE storage_policies SET enabled=0 WHERE id IN ('pol-big','pol-warn','pol-s3')`)
	e.exec(`UPDATE storage_policies SET quota_total_bytes=0, enabled=1 WHERE id='pol-local'`)
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.StorageCapacity.UsagePercent != nil || o.StorageCapacity.Watermark != "unknown" || len(o.StorageCapacity.Alerts) != 0 {
		t.Fatalf("zero quota with zero usage should be unknown: %+v", o.StorageCapacity)
	}
	e.exec(`INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES('obj-over','pol-local','ko',10,?)`, now)
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.StorageCapacity.UsagePercent != nil || o.StorageCapacity.Watermark != "critical" || o.StorageCapacity.CriticalCount != 1 || len(o.StorageCapacity.Alerts) != 1 {
		t.Fatalf("zero quota with occupied bytes should be critical: %+v", o.StorageCapacity)
	}
}

func TestOverviewProbeHealthWithoutNetworkIO(t *testing.T) {
	e := newAdminEnv(t)
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	// 1) Spy registry verifies GET /overview never invokes ProbePolicy (zero network I/O).
	var localUpdated string
	if err := e.db.QueryRow(context.Background(), `SELECT updated_at FROM storage_policies WHERE id='pol-local'`).Scan(&localUpdated); err != nil {
		t.Fatal(err)
	}
	spy := &spyProbeRegistry{
		fakeRegistry: e.registry,
		probes: map[string]*domain.ProbeResult{
			"pol-local|" + localUpdated: {
				PolicyID:  "pol-local",
				Driver:    "local",
				Healthy:   false,
				LatencyMs: 14,
				Message:   "存储目录不可读写",
				CheckedAt: now.Add(-20 * time.Second).Format(time.RFC3339Nano),
			},
		},
	}
	e.svc.storageReg = spy

	// Add offline nodes: one fresh offline, one fresh online, one stale offline (>3m), one disabled offline.
	e.exec(`INSERT INTO offline_nodes(id,config_json,credential,checked_at,health,updated_at) VALUES
		('node-down','{"name":"下载节点A","engine":"aria2","enabled":true,"group_ids":[]}','SUPER_SECRET_CRED',?,'offline',?),
		('node-up','{"name":"下载节点B","engine":"qbittorrent","enabled":true,"group_ids":[]}','SUPER_SECRET_CRED2',?,'online',?),
		('node-stale','{"name":"旧节点","engine":"aria2","enabled":true,"group_ids":[]}','',?,'offline',?),
		('node-off','{"name":"停用节点","engine":"aria2","enabled":false,"group_ids":[]}','',?,'offline',?)`,
		now.Add(-10*time.Second).Format(time.RFC3339Nano), nowStr,
		now.Add(-5*time.Second).Format(time.RFC3339Nano), nowStr,
		now.Add(-5*time.Minute).Format(time.RFC3339Nano), nowStr,
		now.Add(-5*time.Second).Format(time.RFC3339Nano), nowStr)
	// Legacy aria2 is offline in table, but aria2_enabled is false -> must be ignored.
	e.exec(`UPDATE offline_nodes SET checked_at=?, health='offline' WHERE id='legacy-aria2'`, nowStr)

	rec := e.do(http.MethodGet, "/api/v1/admin/overview", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview status %d: %s", rec.Code, rec.Body.String())
	}
	if spy.probeCalled != 0 {
		t.Fatalf("overview must not trigger live probes, ProbePolicy called %d times", spy.probeCalled)
	}
	if strings.Contains(rec.Body.String(), "SUPER_SECRET") {
		t.Fatalf("overview leaked node credential")
	}
	var o overview
	decodeData(t, rec, &o)
	ph := o.ProbeHealth
	if ph.CheckedCount != 3 || ph.HealthyCount != 1 || ph.FailedCount != 2 || ph.UncheckedCount != 1 {
		t.Fatalf("unexpected probe counts: %+v", ph)
	}
	if ph.LastCheckedAt == nil || len(ph.Issues) != 2 {
		t.Fatalf("unexpected probe issues: %+v", ph)
	}
	// Ordered by checked_at DESC: node-down (-10s) before pol-local (-20s).
	if ph.Issues[0].Kind != "offline_node" || ph.Issues[0].TargetID != "node-down" || ph.Issues[0].Driver != "aria2" {
		t.Fatalf("first issue should be newer offline node: %+v", ph.Issues[0])
	}
	if ph.Issues[1].Kind != "storage_policy" || ph.Issues[1].TargetID != "pol-local" || ph.Issues[1].LatencyMs == nil || *ph.Issues[1].LatencyMs != 14 {
		t.Fatalf("second issue should be storage policy: %+v", ph.Issues[1])
	}

	// 2) Real storage.Registry: local probe healthy + broken local path probe failed + config change invalidates stale failure.
	e.exec(`DELETE FROM offline_nodes WHERE id <> 'legacy-aria2'`)
	e.svc.storageReg = storage.NewRegistry(e.db, e.cfg)
	blocker := filepath.Join(e.cfg.DataDir, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO storage_policies(id,name,label,driver,endpoint,quota_total_bytes,enabled,is_default,created_at,updated_at)
		VALUES('pol-bad','故障卷','故障本地卷','local',?,1000,1,0,?,?)`, blocker, nowStr, nowStr)

	e.call(http.MethodPost, "policies/pol-local/probe", "", http.StatusOK, nil)
	e.call(http.MethodPost, "policies/pol-bad/probe", "", http.StatusOK, nil)
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.ProbeHealth.CheckedCount != 2 || o.ProbeHealth.HealthyCount != 1 || o.ProbeHealth.FailedCount != 1 || len(o.ProbeHealth.Issues) != 1 {
		t.Fatalf("real registry probe health mismatch: %+v", o.ProbeHealth)
	}
	if o.ProbeHealth.Issues[0].TargetID != "pol-bad" || o.ProbeHealth.Issues[0].Message == "" {
		t.Fatalf("unexpected real probe issue: %+v", o.ProbeHealth.Issues[0])
	}

	// Updating pol-bad config invalidates the stale probe record.
	e.call(http.MethodPatch, "policies/pol-bad", `{"label":"已修复本地卷"}`, http.StatusOK, nil)
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.ProbeHealth.CheckedCount != 1 || o.ProbeHealth.HealthyCount != 1 || o.ProbeHealth.FailedCount != 0 || o.ProbeHealth.UncheckedCount != 1 || len(o.ProbeHealth.Issues) != 0 {
		t.Fatalf("config update should invalidate stale probe issue: %+v", o.ProbeHealth)
	}

	// 3) Legacy aria2 counts only when enabled with URL and checked after settings update.
	settingTime := now.Add(-40 * time.Second).Format(time.RFC3339Nano)
	e.exec(`INSERT INTO system_settings(key,value_json,updated_at,updated_by) VALUES
		('aria2_enabled','true',?,'usr-admin'),
		('aria2_rpc_url','"http://aria2.local:6800/jsonrpc"',?,'usr-admin')
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`, settingTime, settingTime)
	e.exec(`UPDATE offline_nodes SET checked_at=?, health='offline' WHERE id='legacy-aria2'`,
		now.Add(-50*time.Second).Format(time.RFC3339Nano))
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.ProbeHealth.FailedCount != 0 || o.ProbeHealth.UncheckedCount != 2 {
		t.Fatalf("legacy aria2 checked before setting update should be unchecked: %+v", o.ProbeHealth)
	}
	e.exec(`UPDATE offline_nodes SET checked_at=?, health='offline' WHERE id='legacy-aria2'`,
		now.Add(-15*time.Second).Format(time.RFC3339Nano))
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.ProbeHealth.FailedCount != 1 || len(o.ProbeHealth.Issues) != 1 || o.ProbeHealth.Issues[0].TargetID != "legacy-aria2" {
		t.Fatalf("active legacy aria2 failure expected: %+v", o.ProbeHealth)
	}
}

func TestOverviewAlertListCappedWithExactCounts(t *testing.T) {
	e := newAdminEnv(t)
	now := domain.NowUTC()
	for i := 0; i < 24; i++ {
		id := "pol-cap-" + string(rune('a'+i))
		e.exec(`INSERT INTO storage_policies(id,name,label,driver,region,quota_total_bytes,enabled,is_default,created_at,updated_at)
			VALUES(?,?,?,'local','local',100,1,0,?,?)`, id, id, id, now, now)
		size := int64(85)
		if i < 12 {
			size = 95
		}
		e.exec(`INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES(?,?,?, ?,?)`, "obj-"+id, id, "k-"+id, size, now)
	}
	var o overview
	e.call(http.MethodGet, "overview", "", http.StatusOK, &o)
	if o.StorageCapacity.CriticalCount != 12 || o.StorageCapacity.WarningCount != 12 {
		t.Fatalf("expected exact counts 12/12, got %+v", o.StorageCapacity)
	}
	if len(o.StorageCapacity.Alerts) != overviewAlertLimit {
		t.Fatalf("expected alerts capped at %d, got %d", overviewAlertLimit, len(o.StorageCapacity.Alerts))
	}
	for i := 0; i < 12; i++ {
		if o.StorageCapacity.Alerts[i].Watermark != "critical" {
			t.Fatalf("expected critical items sorted first at index %d: %+v", i, o.StorageCapacity.Alerts[i])
		}
	}
}
