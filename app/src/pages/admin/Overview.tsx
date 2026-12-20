import {
  ArrowUpRight,
  Database,
  HardDrive,
  Timer,
  Activity,
  Gauge,
  AlertTriangle,
  Flag,
  MessagesSquare,
  Megaphone,
} from 'lucide-react';
import type { AdminMetricsDTO } from '../../lib/api';
import { messages } from '../../lib/i18n';
import { useApp } from '../../lib/store';
import { admin, bytes, useResource, when } from './data';
import { modules, route, jobLabels, type Section } from './adminTheme';
import { Reload, Resource } from './ui';
import './overview.css';

const load = () => Promise.all([admin.overview(), admin.getMetrics()]);
const jobKeys = Object.keys(jobLabels) as (keyof typeof jobLabels)[];
const jobLabelsEn: typeof jobLabels = {
  queued: 'Queued',
  running: 'Running',
  paused: 'Paused',
  succeeded: 'Completed',
  failed: 'Failed',
  canceled: 'Canceled',
};
function useNumbers() {
  const { locale } = useApp().state;
  const en = locale === 'en-US';
  const missing = messages[locale].noData;
  const count = (n: number) => n?.toLocaleString(locale) ?? missing;
  const items = (n: number, word: string) => count(n) + ' ' + word + (n === 1 ? '' : 's');
  return { locale, en, count, missing, items };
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
    <button data-tone={section} className="adm-stat" onClick={() => goAdmin(route(section))}>
      <span className="adm-row">
        <span className="adm-shape">
          <Icon size={20} />
        </span>
        {label}
        <ArrowUpRight size={16} className="ml-auto" />
      </span>
      <strong>{main}</strong>
      <small>{sub}</small>
    </button>
  );
}
export function Metrics({ metrics: m }: { metrics: AdminMetricsDTO }) {
  const { en, count, missing } = useNumbers();
  return (
    <div className="adm-metrics">
      <div data-tone="logs">
        <Activity size={19} />
        {en ? 'Requests' : '请求总量'}
        <strong>{count(m.total_requests)}</strong>
      </div>
      <div data-tone="billing">
        <Gauge size={19} />
        {en ? 'P95 latency' : 'P95 延迟'}
        <strong>{m.latency_p95_ms == null ? missing : count(m.latency_p95_ms) + ' ms'}</strong>
      </div>
      <div data-tone="trash">
        <AlertTriangle size={19} />
        {en ? '5xx error rate' : '5xx 错误率'}
        <strong>{m.error_rate == null ? missing : (100 * m.error_rate).toFixed(2) + '%'}</strong>
      </div>
    </div>
  );
}
export default function Overview() {
  const { locale, en, count, missing, items } = useNumbers();
  const source = useResource(load);
  const { goAdmin } = useApp();
  return (
    <Resource source={source} keepPrevious>
      {([o, m]) => {
        const total = jobKeys.reduce((n, k) => n + o.jobs[k], 0);
        return (
          <>
            <div className="adm-actions">
              <small>
                {en ? 'Updated' : '更新于'} {when(o.updated_at, locale)}
              </small>
              <Reload reload={source.reload} />
            </div>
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
                label={en ? 'Storage used' : '文件占用'}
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
                <Flag size={17} />
                <span>{en ? 'Open reports' : '待处理举报'}</span>
                <strong data-pending={o.pending_reports > 0}>{count(o.pending_reports)}</strong>
                <ArrowUpRight size={15} />
              </button>
              <button type="button" onClick={() => goAdmin('/admin/reports?appeal_status=pending')}>
                <MessagesSquare size={17} />
                <span>{en ? 'Open appeals' : '待处理申诉'}</span>
                <strong data-pending={o.pending_appeals > 0}>{count(o.pending_appeals)}</strong>
                <ArrowUpRight size={15} />
              </button>
              <button type="button" onClick={() => goAdmin('/admin/announcements')}>
                <Megaphone size={17} />
                <span>{en ? 'Announcements' : '站点公告'}</span>
                <span className="ml-auto text-[13px]">
                  {en ? 'Live' : '展示中'} {count(o.active_announcements)} /{' '}
                  {en ? 'Scheduled' : '待发布'} {count(o.scheduled_announcements)}
                </span>
                <ArrowUpRight size={15} />
              </button>
            </nav>
            <div className="adm-grid">
              <section className="adm-panel adm-box">
                <div className="adm-row">
                  <h2>{en ? 'Job queue' : '任务队列'}</h2>
                  <button className="adm-link ml-auto" onClick={() => goAdmin('/admin/tasks')}>
                    {en ? 'View jobs' : '查看任务'}
                    <ArrowUpRight size={16} />
                  </button>
                </div>
                <div className="adm-jobs">
                  <div className="adm-ring">
                    <svg viewBox="0 0 120 120" aria-hidden="true">
                      <circle cx="60" cy="60" r="51" />
                      {total > 0 &&
                        jobKeys.map((k, i) => {
                          const start = jobKeys.slice(0, i).reduce((n, key) => n + o.jobs[key], 0);
                          return (
                            <circle
                              key={k}
                              data-job={k}
                              cx="60"
                              cy="60"
                              r="51"
                              pathLength="100"
                              strokeDasharray={(o.jobs[k] * 100) / total + ' 100'}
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
                        <b>{count(o.jobs[k])}</b>
                      </div>
                    ))}
                  </div>
                </div>
                <div className="adm-row mp-hairline-t pt-3">
                  <Timer size={16} />
                  {en ? 'Longest wait' : '最长排队时间'}
                  <strong className="ml-auto">
                    {m.oldest_queued_wait_seconds == null
                      ? missing
                      : count(Math.round(m.oldest_queued_wait_seconds)) + (en ? ' s' : ' 秒')}
                  </strong>
                </div>
              </section>
              <section className="adm-panel adm-box">
                <div className="adm-row">
                  <h2>{en ? 'System health' : '系统监控'}</h2>
                  <button className="adm-link ml-auto" onClick={() => goAdmin('/admin/logs')}>
                    {en ? 'Audit log' : '审计日志'}
                    <ArrowUpRight size={16} />
                  </button>
                </div>
                <Metrics metrics={m} />
                <div className="adm-row">
                  <HardDrive size={16} />
                  {en ? 'Free disk space' : '可用磁盘空间'}
                  <strong className="ml-auto">
                    {bytes(m.free_disk_bytes ?? o.free_disk_bytes, locale)}
                  </strong>
                </div>
                <div className="adm-row mp-hairline-t pt-3">
                  <Database size={16} />
                  {en ? 'Database' : '数据库'}
                  <strong className="ml-auto">{o.database_dialect || missing}</strong>
                </div>
              </section>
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
                  <button data-tone={key} key={key} onClick={() => goAdmin(route(key))}>
                    <span className="adm-shape">
                      <Icon size={19} />
                    </span>
                    <span>
                      {name}
                      <small>{value}</small>
                    </span>
                    <ArrowUpRight size={16} className="ml-auto" />
                  </button>
                );
              })}
            </div>
          </>
        );
      }}
    </Resource>
  );
}
