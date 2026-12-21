import { useCallback, useEffect, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  ArrowUpRight,
  Database,
  Flag,
  Gauge,
  HardDrive,
  Megaphone,
  MessagesSquare,
  RefreshCw,
  Server,
  Timer,
} from 'lucide-react';
import type {
  AdminMetricsDTO,
  AdminOverview,
  OverviewStorageCapacity,
  OverviewProbeIssue,
  OverviewProbeHealth,
} from '../../lib/api';
import Pagination, { usePagination } from '../../components/ui/Pagination';
import Spinner from '../../components/ui/Spinner';
import { messages, type Locale } from '../../lib/i18n';
import { driverName, probeMessage } from '../../lib/i18n/errors';
import { resourceError } from '../../lib/resources';
import { useApp } from '../../lib/store';
import { modules, route, jobLabels, type Section } from './adminTheme';
import { admin, bytes, when } from './data';
import { policyLabel } from './storageLabels';
import { Badge, ErrorBar } from './ui';
import './overview.css';
import { isNonChineseLocale } from '../../lib/appearance';

const QUEUE_WAIT_ALERT_SECONDS = 300;
const CARD_PAGE_SIZE = 4;
const SLOW_LOAD_MS = 10_000;

interface OverviewSnapshot {
  overview: AdminOverview;
  metrics: AdminMetricsDTO | null;
  refreshedAt: string | null;
}

const jobKeys = Object.keys(jobLabels) as (keyof typeof jobLabels)[];
const jobLabelsEn: typeof jobLabels = {
  queued: 'Queued',
  running: 'Running',
  paused: 'Paused',
  succeeded: 'Completed',
  failed: 'Failed',
  canceled: 'Canceled',
};

const extraProbeMessagesEn: Record<string, string> = {
  下载节点离线: 'Download node offline.',
  '驱动不可用，请检查策略配置和服务连接':
    'Driver unavailable. Check policy configuration and connectivity.',
  驱动连接失败: 'Storage connection failed.',
};

function latestValidTime(...values: (string | null | undefined)[]) {
  let bestRaw: string | null = null;
  let bestMs = -Infinity;
  for (const raw of values) {
    if (!raw) continue;
    const ms = Date.parse(raw);
    if (!Number.isNaN(ms) && ms > bestMs) {
      bestMs = ms;
      bestRaw = raw;
    }
  }
  return bestRaw;
}

function formatDuration(seconds: number, locale: Locale) {
  const en = isNonChineseLocale(locale);
  const total = Math.max(0, Math.floor(seconds));
  if (total < 60) return total.toLocaleString(locale) + (en ? ' s' : ' 秒');
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  if (days > 0) {
    return en
      ? hours > 0
        ? `${days}d ${hours}h`
        : `${days}d`
      : hours > 0
        ? `${days} 天 ${hours} 小时`
        : `${days} 天`;
  }
  if (hours > 0) {
    return en
      ? mins > 0
        ? `${hours}h ${mins}m`
        : `${hours}h`
      : mins > 0
        ? `${hours} 小时 ${mins} 分`
        : `${hours} 小时`;
  }
  return en
    ? secs > 0
      ? `${mins}m ${secs}s`
      : `${mins}m`
    : secs > 0
      ? `${mins} 分 ${secs} 秒`
      : `${mins} 分`;
}

function formatPercent(value: number, locale: Locale) {
  return (
    new Intl.NumberFormat(locale, {
      minimumFractionDigits: Number.isInteger(value) ? 0 : 1,
      maximumFractionDigits: 1,
    }).format(value) + '%'
  );
}

function formatDialect(dialect: string | undefined, missing: string) {
  if (!dialect) return missing;
  const lower = dialect.toLowerCase();
  if (lower === 'sqlite') return 'SQLite';
  if (lower === 'postgres' || lower === 'postgresql') return 'PostgreSQL';
  return dialect;
}

function formatIssueDriver(locale: Locale, issue: OverviewProbeIssue) {
  if (issue.kind === 'offline_node') {
    if (issue.driver === 'aria2') return 'Aria2';
    if (issue.driver === 'qbittorrent') return 'qBittorrent';
    return issue.driver || (isNonChineseLocale(locale) ? 'Download node' : '下载节点');
  }
  return driverName(locale, issue.driver);
}

function formatIssueMessage(locale: Locale, message: string) {
  if (!isNonChineseLocale(locale)) return message;
  return extraProbeMessagesEn[message] ?? probeMessage(locale, message);
}

function useNumbers() {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const missing = messages[locale].noData;
  const count = (n?: number | null) => (n == null ? missing : n.toLocaleString(locale));
  const items = (n: number, word: string) => count(n) + ' ' + word + (n === 1 ? '' : 's');
  return { locale, en, count, missing, items };
}

function useOverviewData() {
  const [version, setVersion] = useState(0);
  const [state, setState] = useState<{
    completed: number;
    snapshot: OverviewSnapshot | null;
    error?: unknown;
  }>({ completed: -1, snapshot: null });
  const [slowVersion, setSlowVersion] = useState(-1);

  const loading = state.completed !== version;
  const slow = loading && !state.snapshot && slowVersion === version;

  const reload = useCallback(() => {
    setVersion((v) => v + 1);
  }, []);

  useEffect(() => {
    let active = true;
    void Promise.allSettled([admin.overview(), admin.getMetrics()]).then(([ovRes, mRes]) => {
      if (!active) return;
      if (ovRes.status === 'fulfilled') {
        const ov = ovRes.value;
        const m = mRes.status === 'fulfilled' ? mRes.value : null;
        setState({
          completed: version,
          snapshot: {
            overview: ov,
            metrics: m,
            refreshedAt: latestValidTime(ov.updated_at, m?.updated_at),
          },
          error: mRes.status === 'rejected' ? mRes.reason : undefined,
        });
      } else {
        setState((prev) => ({
          completed: version,
          snapshot: prev.snapshot,
          error: ovRes.reason,
        }));
      }
    });
    return () => {
      active = false;
    };
  }, [version]);

  useEffect(() => {
    if (!loading || state.snapshot) return;
    const timer = window.setTimeout(() => setSlowVersion(version), SLOW_LOAD_MS);
    return () => window.clearTimeout(timer);
  }, [loading, state.snapshot, version]);

  return { snapshot: state.snapshot, loading, slow, error: state.error, reload };
}

function Stat({
  section,
  label,
  main,
  sub,
}: {
  section: Section;
  label: string;
  main: string;
  sub: string;
}) {
  const { goAdmin } = useApp();
  const Icon = modules[section].icon;
  return (
    <button
      type="button"
      data-tone={section}
      className="adm-stat"
      onClick={() => goAdmin(route(section))}
    >
      <span className="adm-row">
        <span className="adm-shape">
          <Icon size={20} aria-hidden="true" />
        </span>
        <span>{label}</span>
        <ArrowUpRight size={16} className="ml-auto" aria-hidden="true" />
      </span>
      <strong>{main}</strong>
      <small>{sub}</small>
    </button>
  );
}

export function Metrics({ metrics: m }: { metrics?: AdminMetricsDTO | null }) {
  const { en, count, missing } = useNumbers();
  const errorAlert = !!m && m.total_requests >= 100 && m.error_rate > 0.01;
  return (
    <div className="adm-metrics">
      <div data-tone="logs">
        <Activity size={19} aria-hidden="true" />
        {en ? 'Requests' : '请求总量'}
        <strong>{count(m?.total_requests)}</strong>
      </div>
      <div data-tone="billing">
        <Gauge size={19} aria-hidden="true" />
        {en ? 'P95 latency' : 'P95 延迟'}
        <strong>
          {m?.latency_p95_ms == null ? missing : count(Math.round(m.latency_p95_ms)) + ' ms'}
        </strong>
      </div>
      <div data-tone="trash">
        <AlertTriangle size={19} aria-hidden="true" />
        {en ? '5xx error rate' : '5xx 错误率'}
        <strong data-alert={errorAlert ? 'error' : undefined}>
          {m?.error_rate == null ? missing : (100 * m.error_rate).toFixed(2) + '%'}
        </strong>
      </div>
    </div>
  );
}

function StorageCapacityCard({ capacity }: { capacity?: OverviewStorageCapacity | null }) {
  const { locale, en, count, missing } = useNumbers();
  const { goAdmin } = useApp();
  const alerts = capacity?.alerts ?? [];
  const list = usePagination(
    alerts,
    CARD_PAGE_SIZE,
    alerts.map((a) => a.policy_id + ':' + a.watermark).join(','),
  );
  const totalNum = capacity ? Number(capacity.quota_total_bytes) : 0;
  const usedNum = capacity ? Number(capacity.quota_used_bytes) : 0;
  const reservedNum = capacity ? Number(capacity.quota_reserved_bytes) : 0;
  const scale = Math.max(totalNum, usedNum + reservedNum, 1);
  const hasBytes = !!capacity && (totalNum > 0 || usedNum + reservedNum > 0);
  const usedWidth = hasBytes ? Math.min(100, (usedNum / scale) * 100) : 0;
  const reservedWidth = hasBytes
    ? Math.min(Math.max(0, 100 - usedWidth), (reservedNum / scale) * 100)
    : 0;
  const warnPct = capacity?.warning_threshold_percent ?? 80;
  const critPct = capacity?.critical_threshold_percent ?? 90;
  const watermark = capacity?.watermark ?? 'unknown';
  const headlineAlert =
    watermark === 'critical' &&
    (capacity?.usage_percent == null || capacity.usage_percent >= critPct)
      ? 'error'
      : capacity?.usage_percent != null && capacity.usage_percent >= warnPct
        ? 'warn'
        : undefined;
  const peakAlert =
    watermark === 'critical' ? 'error' : watermark === 'warning' ? 'warn' : undefined;
  const barWatermark =
    capacity?.usage_percent == null
      ? watermark === 'critical'
        ? 'critical'
        : 'normal'
      : capacity.usage_percent >= critPct
        ? 'critical'
        : capacity.usage_percent >= warnPct
          ? 'warning'
          : 'normal';
  const badgeTone =
    watermark === 'critical'
      ? 'error'
      : watermark === 'warning'
        ? 'warn'
        : watermark === 'normal'
          ? 'success'
          : 'info';
  const badgeLabel =
    watermark === 'critical'
      ? en
        ? `${critPct}%+ critical`
        : `${critPct}% 升级处置`
      : watermark === 'warning'
        ? en
          ? `${warnPct}%+ warning`
          : `${warnPct}% 告警`
        : watermark === 'normal'
          ? en
            ? 'Normal'
            : '水位正常'
          : missing;
  const headlinePercent =
    capacity == null
      ? missing
      : capacity.usage_percent != null
        ? formatPercent(capacity.usage_percent, locale)
        : watermark === 'critical'
          ? en
            ? 'Over quota'
            : '已超额'
          : missing;
  const peakValue =
    capacity == null
      ? missing
      : capacity.highest_usage_percent != null
        ? formatPercent(capacity.highest_usage_percent, locale)
        : capacity.critical_count > 0
          ? en
            ? 'Over quota'
            : '已超额'
          : missing;
  const alertSummary =
    capacity && (capacity.critical_count > 0 || capacity.warning_count > 0)
      ? [
          capacity.critical_count > 0
            ? en
              ? `${critPct}%+ ${count(capacity.critical_count)}`
              : `${critPct}%+ ${count(capacity.critical_count)} 项`
            : '',
          capacity.warning_count > 0
            ? en
              ? `${warnPct}%+ ${count(capacity.warning_count)}`
              : `${warnPct}%+ ${count(capacity.warning_count)} 项`
            : '',
        ]
          .filter(Boolean)
          .join(' / ')
      : '';

  return (
    <section className="adm-panel adm-box" data-ov-card="capacity" data-watermark={watermark}>
      <div className="adm-row ov-card-head">
        <h2>{en ? 'Storage capacity' : '存储水位'}</h2>
        <Badge tone={badgeTone}>{badgeLabel}</Badge>
        <button
          type="button"
          className="adm-link ml-auto"
          onClick={() => goAdmin('/admin/storages')}
        >
          {en ? 'Storage' : '存储管理'}
          <ArrowUpRight size={16} aria-hidden="true" />
        </button>
      </div>
      <div className="ov-cap-summary">
        <div className="ov-cap-head">
          <strong className="ov-cap-pct" data-alert={headlineAlert}>
            {headlinePercent}
          </strong>
          <span className="ov-cap-ratio">
            {capacity
              ? `${bytes(capacity.quota_occupied_bytes, locale)} / ${bytes(capacity.quota_total_bytes, locale)}`
              : missing}
          </span>
        </div>
        <div
          className="ov-cap-bar"
          data-watermark={barWatermark}
          role="img"
          aria-label={
            en ? `Storage occupancy ${headlinePercent}` : `存储占用含预留 ${headlinePercent}`
          }
        >
          <span className="ov-cap-used" style={{ width: usedWidth + '%' }} />
          <span className="ov-cap-reserved" style={{ width: reservedWidth + '%' }} />
          <i className="ov-cap-mark" style={{ left: warnPct + '%' }} aria-hidden="true" />
          <i className="ov-cap-mark" style={{ left: critPct + '%' }} aria-hidden="true" />
        </div>
        <div className="ov-cap-breakdown">
          <span>
            {en ? 'Used' : '已用'} <strong>{bytes(capacity?.quota_used_bytes, locale)}</strong>
          </span>
          <span>
            {en ? 'Reserved' : '预留'}{' '}
            <strong>{bytes(capacity?.quota_reserved_bytes, locale)}</strong>
            {capacity && capacity.open_upload_count > 0
              ? ` (${count(capacity.open_upload_count)})`
              : ''}
          </span>
          <span>
            {en ? 'Available' : '可用'}{' '}
            <strong>{bytes(capacity?.quota_available_bytes, locale)}</strong>
          </span>
        </div>
      </div>
      {alerts.length > 0 && (
        <div className="ov-list">
          <div className="ov-list-head">
            <span>{en ? 'High-usage policies' : '高水位策略'}</span>
            {alertSummary && <small>{alertSummary}</small>}
          </div>
          {list.items.map((a) => {
            const label = policyLabel(a.policy_id, a.label || a.name, en);
            const pctText =
              a.usage_percent == null
                ? en
                  ? 'Over quota'
                  : '已超额'
                : formatPercent(a.usage_percent, locale);
            const reservedTag =
              a.quota_reserved_bytes !== '0'
                ? en
                  ? `incl. ${bytes(a.quota_reserved_bytes, locale)} reserved`
                  : `含预留 ${bytes(a.quota_reserved_bytes, locale)}`
                : '';
            return (
              <button
                key={a.policy_id}
                type="button"
                className="ov-item"
                data-policy-alert={a.policy_id}
                data-watermark={a.watermark}
                onClick={() => goAdmin('/admin/storages')}
              >
                <span className="ov-item-main">
                  <strong>{label}</strong>
                  <small>
                    {[
                      driverName(locale, a.driver),
                      `${bytes(a.quota_occupied_bytes, locale)} / ${bytes(a.quota_total_bytes, locale)}`,
                      reservedTag,
                    ]
                      .filter(Boolean)
                      .join(' / ')}
                  </small>
                </span>
                <span className="ov-item-end">
                  <Badge tone={a.watermark === 'critical' ? 'error' : 'warn'}>{pctText}</Badge>
                  <ArrowUpRight size={15} aria-hidden="true" />
                </span>
              </button>
            );
          })}
          <Pagination
            page={list.page}
            pages={list.pages}
            total={list.total}
            onChange={list.setPage}
          />
        </div>
      )}
      <div className="adm-row mp-hairline-t pt-3 ov-metric-row">
        <HardDrive size={16} aria-hidden="true" />
        <span>{en ? 'Peak policy usage' : '最高策略水位'}</span>
        <strong className="ml-auto" data-alert={peakAlert}>
          {peakValue}
        </strong>
      </div>
    </section>
  );
}

function ProbeHealthCard({ probe }: { probe?: OverviewProbeHealth | null }) {
  const { locale, en, count, missing } = useNumbers();
  const { goAdmin } = useApp();
  const issues = probe?.issues ?? [];
  const list = usePagination(
    issues,
    CARD_PAGE_SIZE,
    issues.map((i) => i.kind + ':' + i.target_id + ':' + i.checked_at).join(','),
  );
  const hasChecks = !!probe && probe.checked_count > 0;
  const badgeTone = !hasChecks ? 'info' : probe.failed_count > 0 ? 'error' : 'success';
  const badgeLabel = !hasChecks
    ? missing
    : probe.failed_count > 0
      ? en
        ? `${count(probe.failed_count)} failed`
        : `${count(probe.failed_count)} 项异常`
      : en
        ? 'Healthy'
        : '正常';

  return (
    <section className="adm-panel adm-box" data-ov-card="probes">
      <div className="adm-row ov-card-head">
        <h2>{en ? 'Probe status' : '探测状态'}</h2>
        <Badge tone={badgeTone}>{badgeLabel}</Badge>
        <button
          type="button"
          className="adm-link ml-auto"
          onClick={() => goAdmin('/admin/storages')}
        >
          {en ? 'Storage' : '存储管理'}
          <ArrowUpRight size={16} aria-hidden="true" />
        </button>
      </div>
      <div className="ov-probe-stats">
        <div>
          <span>{en ? 'Healthy' : '正常'}</span>
          <strong>{hasChecks ? count(probe.healthy_count) : missing}</strong>
        </div>
        <div>
          <span>{en ? 'Failed' : '异常'}</span>
          <strong data-alert={hasChecks && probe.failed_count > 0 ? 'error' : undefined}>
            {hasChecks ? count(probe.failed_count) : missing}
          </strong>
        </div>
        <div>
          <span>{en ? 'Unchecked' : '待探测'}</span>
          <strong>{probe ? count(probe.unchecked_count) : missing}</strong>
        </div>
      </div>
      {issues.length > 0 ? (
        <div className="ov-list">
          <div className="ov-list-head">
            <span>{en ? 'Recent failures' : '最近探测异常'}</span>
            {probe && probe.failed_count > issues.length && (
              <small>
                {en
                  ? `${count(issues.length)} of ${count(probe.failed_count)}`
                  : `显示 ${count(issues.length)} / ${count(probe.failed_count)} 项`}
              </small>
            )}
          </div>
          {list.items.map((issue) => {
            const targetRoute = issue.kind === 'offline_node' ? '/admin/tasks' : '/admin/storages';
            const title =
              issue.kind === 'storage_policy'
                ? policyLabel(issue.target_id, issue.label || issue.name, en)
                : issue.name;
            const kindLabel =
              issue.kind === 'offline_node'
                ? en
                  ? 'Download node'
                  : '下载节点'
                : en
                  ? 'Storage'
                  : '存储策略';
            return (
              <button
                key={`${issue.kind}:${issue.target_id}`}
                type="button"
                className="ov-item"
                data-probe-issue={issue.target_id}
                data-issue-kind={issue.kind}
                onClick={() => goAdmin(targetRoute)}
              >
                <span className="ov-item-main">
                  <strong>{title}</strong>
                  <small>
                    {[
                      `${kindLabel} / ${formatIssueDriver(locale, issue)}`,
                      formatIssueMessage(locale, issue.message),
                      when(issue.checked_at, locale),
                    ]
                      .filter(Boolean)
                      .join(' / ')}
                  </small>
                </span>
                <span className="ov-item-end">
                  <Badge tone="error">{en ? 'Failed' : '异常'}</Badge>
                  <ArrowUpRight size={15} aria-hidden="true" />
                </span>
              </button>
            );
          })}
          <Pagination
            page={list.page}
            pages={list.pages}
            total={list.total}
            onChange={list.setPage}
          />
        </div>
      ) : (
        <div className="ov-empty-row">
          <span>
            {hasChecks
              ? en
                ? 'No recent probe failures'
                : '最近探测无异常'
              : en
                ? 'No probe results yet'
                : '暂无探测记录'}
          </span>
          {!hasChecks && (
            <button type="button" className="adm-link" onClick={() => goAdmin('/admin/storages')}>
              {en ? 'Open storage' : '前往探测'}
            </button>
          )}
        </div>
      )}
      <div className="adm-row mp-hairline-t pt-3 ov-metric-row">
        <Server size={16} aria-hidden="true" />
        <span>{en ? 'Last probe' : '最近探测时刻'}</span>
        <strong className="ml-auto">
          <time dateTime={probe?.last_checked_at ?? undefined}>
            {when(probe?.last_checked_at, locale)}
          </time>
        </strong>
      </div>
    </section>
  );
}

export default function Overview() {
  const { locale, en, count, missing, items } = useNumbers();
  const { snapshot, loading, slow, error, reload } = useOverviewData();
  const { goAdmin } = useApp();
  const errorMessage = error ? resourceError(locale, error) : undefined;
  const refreshLabel = en ? 'Refresh' : '刷新';

  const headerActions = (
    <div className="adm-actions ov-actions">
      <small className="ov-refresh-meta" data-last-refresh={snapshot?.refreshedAt ?? ''}>
        <span>{en ? 'Last refreshed' : '最后成功刷新'}</span>{' '}
        <time dateTime={snapshot?.refreshedAt ?? undefined}>
          {when(snapshot?.refreshedAt, locale)}
        </time>
        {loading && snapshot && (
          <span className="ov-refreshing" role="status" aria-live="polite">
            {en ? 'Refreshing…' : '更新中…'}
          </span>
        )}
      </small>
      <button
        type="button"
        className="adm-icon"
        aria-label={refreshLabel}
        title={refreshLabel}
        aria-busy={loading || undefined}
        disabled={loading}
        onClick={reload}
      >
        <RefreshCw size={16} aria-hidden="true" />
      </button>
    </div>
  );

  if (!snapshot) {
    if (errorMessage) {
      return (
        <>
          {headerActions}
          <ErrorBar message={errorMessage} retry={reload} />
        </>
      );
    }
    if (!slow) return <Spinner centered label={en ? 'Loading overview' : '加载总览'} />;
    return (
      <div className="mp-page-spinner">
        <div className="flex flex-col items-center gap-3">
          <Spinner label={en ? 'Loading overview' : '加载总览'} className="!min-h-12" />
          <button type="button" className="adm-secondary" onClick={reload}>
            {en ? 'Retry' : '重试'}
          </button>
        </div>
      </div>
    );
  }

  const { overview: o, metrics: m } = snapshot;
  const total = jobKeys.reduce((n, k) => n + (o.jobs[k] ?? 0), 0);
  const oldestWait = o.oldest_queued_wait_seconds ?? m?.oldest_queued_wait_seconds ?? null;
  const waitFloor = oldestWait == null ? null : Math.max(0, Math.floor(oldestWait));
  const waitAlert = waitFloor != null && waitFloor >= QUEUE_WAIT_ALERT_SECONDS;

  return (
    <div className="ov-page">
      {headerActions}
      {errorMessage && <ErrorBar message={errorMessage} retry={reload} />}
      <div className="adm-stats">
        <Stat
          section="users"
          label={en ? 'Users' : '用户总数'}
          main={count(o.total_users)}
          sub={
            en
              ? count(o.active_users) + ' active / ' + count(o.disabled_users) + ' disabled'
              : count(o.active_users) + ' 已启用 / ' + count(o.disabled_users) + ' 已禁用'
          }
        />
        <Stat
          section="storages"
          label={en ? 'Storage policies' : '存储策略'}
          main={count(o.total_policies)}
          sub={count(o.enabled_policies) + (en ? ' enabled' : ' 个已启用')}
        />
        <Stat
          section="files"
          label={en ? 'File usage' : '文件占用'}
          main={bytes(o.used_bytes, locale)}
          sub={
            en
              ? items(o.total_files, 'file') + ' / ' + items(o.total_folders, 'folder')
              : count(o.total_files) + ' 个文件 / ' + count(o.total_folders) + ' 个目录'
          }
        />
        <Stat
          section="shares"
          label={en ? 'Active shares' : '有效分享'}
          main={count(o.active_shares)}
          sub={en ? 'View all shares' : '查看全部分享'}
        />
      </div>
      <nav className="adm-panel adm-worklist" aria-label={en ? 'Site activity' : '站点运营'}>
        <button type="button" onClick={() => goAdmin('/admin/reports?status=pending')}>
          <Flag size={17} aria-hidden="true" />
          <span>{en ? 'Open reports' : '待处理举报'}</span>
          <strong data-pending={o.pending_reports > 0}>{count(o.pending_reports)}</strong>
          <ArrowUpRight size={15} aria-hidden="true" />
        </button>
        <button type="button" onClick={() => goAdmin('/admin/reports?appeal_status=pending')}>
          <MessagesSquare size={17} aria-hidden="true" />
          <span>{en ? 'Open appeals' : '待处理申诉'}</span>
          <strong data-pending={o.pending_appeals > 0}>{count(o.pending_appeals)}</strong>
          <ArrowUpRight size={15} aria-hidden="true" />
        </button>
        <button type="button" onClick={() => goAdmin('/admin/announcements')}>
          <Megaphone size={17} aria-hidden="true" />
          <span>{en ? 'Announcements' : '站点公告'}</span>
          <span className="ov-worklist-meta">
            {en ? 'Live' : '展示中'} {count(o.active_announcements)} / {en ? 'Scheduled' : '待发布'}{' '}
            {count(o.scheduled_announcements)}
          </span>
          <ArrowUpRight size={15} aria-hidden="true" />
        </button>
      </nav>
      <div className="adm-grid">
        <section className="adm-panel adm-box" data-ov-card="queue">
          <div className="adm-row ov-card-head">
            <h2>{en ? 'Job queue' : '任务队列'}</h2>
            {waitAlert && <Badge tone="warn">{en ? 'Over 5m' : '超 5 分钟'}</Badge>}
            <button
              type="button"
              className="adm-link ml-auto"
              onClick={() => goAdmin('/admin/tasks')}
            >
              {en ? 'View jobs' : '查看任务'}
              <ArrowUpRight size={16} aria-hidden="true" />
            </button>
          </div>
          <div className="adm-jobs">
            <div className="adm-ring">
              <svg viewBox="0 0 120 120" aria-hidden="true">
                <circle cx="60" cy="60" r="51" />
                {total > 0 &&
                  jobKeys.map((k, i) => {
                    const start = jobKeys.slice(0, i).reduce((n, key) => n + (o.jobs[key] ?? 0), 0);
                    return (
                      <circle
                        key={k}
                        data-job={k}
                        cx="60"
                        cy="60"
                        r="51"
                        pathLength="100"
                        strokeDasharray={((o.jobs[k] ?? 0) * 100) / total + ' 100'}
                        strokeDashoffset={(-start * 100) / total}
                      />
                    );
                  })}
              </svg>
              <div>
                <strong>{count(total)}</strong>
                <small>{en ? 'All jobs' : '全部任务'}</small>
              </div>
            </div>
            <div className="adm-legend">
              {jobKeys.map((k) => (
                <div key={k}>
                  <i data-job={k} />
                  {(en ? jobLabelsEn : jobLabels)[k]}
                  <b>{count(o.jobs[k] ?? 0)}</b>
                </div>
              ))}
            </div>
          </div>
          <div className="adm-row mp-hairline-t pt-3 ov-metric-row">
            <Timer size={16} aria-hidden="true" />
            <span>{en ? 'Oldest queued wait' : '队列最老等待'}</span>
            <strong
              className="ml-auto"
              data-wait-seconds={waitFloor ?? ''}
              data-alert={waitAlert ? 'warn' : undefined}
              title={
                waitFloor == null
                  ? undefined
                  : `${waitFloor.toLocaleString(locale)}${en ? ' s' : ' 秒'}`
              }
            >
              {waitFloor == null ? missing : formatDuration(waitFloor, locale)}
            </strong>
          </div>
        </section>
        <section className="adm-panel adm-box" data-ov-card="system">
          <div className="adm-row ov-card-head">
            <h2>{en ? 'System health' : '系统监控'}</h2>
            <button
              type="button"
              className="adm-link ml-auto"
              onClick={() => goAdmin('/admin/logs')}
            >
              {en ? 'Audit log' : '审计日志'}
              <ArrowUpRight size={16} aria-hidden="true" />
            </button>
          </div>
          <Metrics metrics={m} />
          <div className="adm-row ov-metric-row">
            <HardDrive size={16} aria-hidden="true" />
            <span>{en ? 'Free disk space' : '可用磁盘空间'}</span>
            <strong className="ml-auto">
              {bytes(m?.free_disk_bytes ?? o.free_disk_bytes, locale)}
            </strong>
          </div>
          <div className="adm-row mp-hairline-t pt-3 ov-metric-row">
            <Database size={16} aria-hidden="true" />
            <span>{en ? 'Database' : '数据库'}</span>
            <strong className="ml-auto">{formatDialect(o.database_dialect, missing)}</strong>
          </div>
        </section>
        <StorageCapacityCard capacity={o.storage_capacity} />
        <ProbeHealthCard probe={o.probe_health} />
      </div>
      <div className="adm-shortcuts">
        {(
          [
            [
              'groups',
              en ? 'Group policies' : '用户组策略',
              en ? items(o.total_groups, 'group') : count(o.total_groups) + ' 个用户组',
            ],
            [
              'trash',
              en ? 'Trash' : '回收站',
              en
                ? items(o.trash_count, 'item') +
                  ' / ' +
                  bytes(o.reclaimable_bytes, locale) +
                  ' reclaimable'
                : count(o.trash_count) + ' 项 / 可回收 ' + bytes(o.reclaimable_bytes, locale),
            ],
            [
              'logs',
              en ? 'Audit, last 24 hours' : '近 24 小时审计',
              en ? items(o.audit_events_24h, 'event') : count(o.audit_events_24h) + ' 条记录',
            ],
          ] as const
        ).map(([key, name, value]) => {
          const Icon = modules[key].icon;
          return (
            <button type="button" data-tone={key} key={key} onClick={() => goAdmin(route(key))}>
              <span className="adm-shape">
                <Icon size={19} aria-hidden="true" />
              </span>
              <span>
                {name}
                <small>{value}</small>
              </span>
              <ArrowUpRight size={16} className="ml-auto" aria-hidden="true" />
            </button>
          );
        })}
      </div>
    </div>
  );
}
