import { useEffect, useState, type CSSProperties } from 'react';
import { Icon } from '../components/ui/Icon';
import { api, formatApiErrorMessage, type JobDTO } from '../lib/api';
import { useApp } from '../lib/store';

const JOB_STATUS_META: Record<JobDTO['status'], { label: string; cls: string }> = {
  queued: { label: '排队中', cls: 'mp-status-info' },
  running: { label: '进行中', cls: 'mp-status-info' },
  paused: { label: '已暂停', cls: 'mp-status-warn' },
  succeeded: { label: '已完成', cls: 'mp-status-success' },
  failed: { label: '失败', cls: 'mp-status-error' },
  canceled: { label: '已取消', cls: 'mp-hairline md-container md-text-variant' },
};

const PIPELINE_STAGES: Array<{ key: string; label: string; icon: string }> = [
  { key: 'parse', label: '解析来源', icon: 'link-2' },
  { key: 'fetch', label: '节点拉取', icon: 'server' },
  { key: 'verify', label: '校验转存', icon: 'shield-check' },
  { key: 'store', label: '入库完成', icon: 'folder-check' },
];

function formatDateTime(iso?: string | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function getJobStageIndex(job: JobDTO): number {
  const stage = job.stage.toLowerCase();
  if (job.status === 'succeeded' || stage === 'completed' || stage === 'done') return 3;
  if (/verify|checksum|validate/.test(stage)) return 2;
  if (/store|save|persist|commit|complete/.test(stage)) return 3;
  if (/fetch|download|pull|transfer|copy|upload/.test(stage)) return 1;
  if (/parse|resolve|init|queue|start/.test(stage)) return 0;
  const progress = Math.max(0, Math.min(100, job.progress || 0));
  if (progress >= 75) return 3;
  if (progress >= 50) return 2;
  if (progress >= 25) return 1;
  return 0;
}

function JobStatusPill({ status }: { status: JobDTO['status'] }) {
  const meta = JOB_STATUS_META[status] ?? {
    label: status,
    cls: 'mp-hairline md-container md-text-variant',
  };
  return (
    <span
      className={`inline-flex shrink-0 items-center rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${meta.cls}`}
    >
      {meta.label}
    </span>
  );
}

function JobPipeline({ job }: { job: JobDTO }) {
  const current = getJobStageIndex(job);
  return (
    <div className="overflow-x-auto pb-1">
      <div className="flex items-center gap-1 rounded-[12px] md-sheet p-2">
        {PIPELINE_STAGES.map((stage, idx) => {
          const passed = job.status === 'succeeded' ? true : idx < current;
          const isCurrent = job.status !== 'succeeded' && idx === current;
          let nodeCls = 'md-container md-text-variant';
          let iconName = stage.icon;
          if (passed) {
            nodeCls = 'mp-status-success';
            iconName = 'check';
          } else if (isCurrent && job.status === 'failed') {
            nodeCls = 'mp-status-error';
            iconName = 'alert-triangle';
          } else if (isCurrent && job.status === 'paused') {
            nodeCls = 'mp-status-warn';
          } else if (isCurrent && job.status === 'canceled') {
            nodeCls = 'mp-hairline md-container md-text-variant';
          } else if (isCurrent && (job.status === 'running' || job.status === 'queued')) {
            nodeCls = 'mp-status-info';
          }
          return (
            <div key={stage.key} className="flex flex-1 items-center">
              <div
                className={`flex shrink-0 flex-col sm:flex-row items-center gap-1.5 rounded-[10px] px-1 sm:px-2.5 py-1.5 text-[12px] font-semibold ${nodeCls}`}
              >
                <Icon name={iconName} className="h-3.5 w-3.5" />
                <span>{stage.label}</span>
              </div>
              {idx < PIPELINE_STAGES.length - 1 ? (
                <div
                  className="sm:mx-1 h-[2px] min-w-[3px] flex-1 rounded-full"
                  style={{
                    backgroundColor:
                      idx < current ? 'var(--rx-green-8)' : 'var(--md-outline-variant)',
                  }}
                />
              ) : null}
            </div>
          );
        })}
      </div>
    </div>
  );
}

export default function TasksPage() {
  const { state, set, toast, refreshJobs, goNav, patch, refreshUser, refreshFiles } = useApp();
  const animCls = state.animateEntrance ? 'md-stagger' : '';
  const [disconnected, offline] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [actionId, setActionId] = useState<string | null>(null);

  useEffect(() => {
    const es = new EventSource(api.jobs.streamUrl(), { withCredentials: true });
    es.onopen = () => offline(false);
    es.onerror = () => offline(true);
    const onSnapshot = (event: Event) => {
      const raw = (event as MessageEvent<string>).data;
      try {
        const parsed: unknown = JSON.parse(raw);
        if (Array.isArray(parsed)) set('backendJobs', parsed as JobDTO[]);
      } catch {
        // Ignore malformed stream events
      }
    };
    const onJob = (event: Event) => {
      const raw = (event as MessageEvent<string>).data;
      try {
        const parsed: unknown = JSON.parse(raw);
        if (!parsed || typeof parsed !== 'object') return;
        const job = parsed as JobDTO;
        if (typeof job.id !== 'string') return;
        set('backendJobs', (prev) =>
          prev.some((j) => j.id === job.id)
            ? prev.map((j) => (j.id === job.id ? job : j))
            : [job, ...prev],
        );
      } catch {
        // Ignore malformed stream events
      }
    };
    es.addEventListener('snapshot', onSnapshot);
    es.addEventListener('job', onJob);
    return () => {
      es.removeEventListener('snapshot', onSnapshot);
      es.removeEventListener('job', onJob);
      es.close();
    };
  }, [set]);
  async function locate(id: string) {
    try {
      const { node } = await api.files.get(id);
      await Promise.all([refreshFiles(), refreshUser()]);
      goNav('files');
      patch({
        currentFolderId: node.parent_id || 'root',
        selectedIds: new Set([id]),
        inspectedId: id,
        search: '',
        activeTag: '全部',
        advType: 'all',
        advSize: 'all',
        advPolicy: 'all',
      });
      requestAnimationFrame(() =>
        document.querySelector<HTMLElement>('[data-file-id="' + CSS.escape(id) + '"]')?.focus(),
      );
    } catch (e) {
      toast(formatApiErrorMessage(e), 'error');
    }
  }

  const jobs = state.backendJobs;
  const visibleJobs = jobs.filter((job) => {
    if (state.taskFilter === 'active') {
      return job.status === 'queued' || job.status === 'running' || job.status === 'paused';
    }
    if (state.taskFilter === 'completed') return job.status === 'succeeded';
    if (state.taskFilter === 'failed') return job.status === 'failed' || job.status === 'canceled';
    return true;
  });
  const handleRefresh = async () => {
    setRefreshing(true);
    try {
      await refreshJobs();
    } finally {
      setRefreshing(false);
    }
  };

  const retryJob = async (job: JobDTO) => {
    setActionId(job.id);
    try {
      await api.jobs.retry(job.id);
      toast('已重新提交任务');
      await refreshJobs();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  const cancelJob = async (job: JobDTO) => {
    setActionId(job.id);
    try {
      await api.jobs.cancel(job.id);
      toast('已取消任务');
      await refreshJobs();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  return (
    <div className={`${animCls} md-view-enter space-y-4 pb-8`}>
      <div className="mp-row justify-end">
        {disconnected && (
          <span role="status" className="mp-status-warn mp-pill">
            正在重新连接
          </span>
        )}{' '}
        <button
          type="button"
          id="refresh-jobs-btn"
          disabled={refreshing}
          onClick={() => void handleRefresh()}
          className="md-btn-tonal md-ripple flex shrink-0 items-center gap-1.5 rounded-[10px] px-3.5 py-2 text-[12px] font-semibold disabled:opacity-50"
        >
          <Icon name="refresh-cw" className="h-3.5 w-3.5" />
          {refreshing ? '刷新中...' : '刷新'}
        </button>
      </div>

      {jobs.length === 0 ? (
        <div className="md-container rounded-[16px] p-10 text-center text-[13px] md-text-variant">
          暂无下载任务
        </div>
      ) : visibleJobs.length === 0 ? (
        <div className="md-container rounded-[16px] p-10 text-center">
          <div className="text-[13px] md-text-variant">没有匹配的任务</div>
          <button
            type="button"
            onClick={() => set('taskFilter', 'all')}
            className="md-btn-tonal md-ripple mt-3 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            清除筛选
          </button>
        </div>
      ) : (
        <div className="space-y-3">
          {visibleJobs.map((job, idx) => {
            const meta = JOB_STATUS_META[job.status] ?? {
              label: job.status,
              cls: 'mp-hairline md-container md-text-variant',
            };
            const progress = Math.max(0, Math.min(100, job.progress || 0));
            const barColor =
              job.status === 'failed'
                ? 'var(--rx-red-9)'
                : job.status === 'succeeded'
                  ? 'var(--rx-green-9)'
                  : job.status === 'paused'
                    ? 'var(--rx-amber-9)'
                    : job.status === 'canceled'
                      ? 'var(--md-outline)'
                      : 'var(--md-primary)';
            const busy = actionId === job.id;
            const own = job.kind === 'offline_download' && job.user_id === state.user.id;
            const node = job.result?.node_id;
            return (
              <div
                key={job.id}
                style={{ '--i': idx } as CSSProperties}
                className={`md-card rounded-[16px] p-4 ${animCls}`}
              >
                <div className="flex flex-col gap-2.5 sm:flex-row sm:items-start sm:justify-between">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span
                        className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[10px]"
                        style={{
                          backgroundColor: 'var(--md-primary-container)',
                          color: 'var(--md-on-primary-container)',
                        }}
                      >
                        <Icon name="git-branch" className="h-4 w-4" />
                      </span>
                      <span className="truncate text-[15px] font-semibold md-text">
                        {job.kind === 'offline_download'
                          ? String(job.payload?.filename || '离线下载')
                          : job.kind}
                      </span>
                      <JobStatusPill status={job.status} />
                    </div>
                    <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] md-text-variant">
                      <span className="tabular-nums">
                        尝试 {job.attempt}/{job.max_attempts}
                      </span>
                      <span className="tabular-nums">进度 {progress}%</span>
                      <span>更新于 {formatDateTime(job.updated_at)}</span>
                    </div>
                  </div>
                  <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                    {job.status === 'succeeded' && typeof node === 'string' && (
                      <button className="mp-tonal" onClick={() => void locate(node)}>
                        打开所在位置
                      </button>
                    )}
                    {own && (job.status === 'failed' || job.status === 'canceled') ? (
                      <button
                        type="button"
                        data-retry-job={job.id}
                        disabled={busy}
                        onClick={() => void retryJob(job)}
                        className="md-btn-filled md-ripple rounded-[8px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                      >
                        {busy ? '提交中...' : '重试'}
                      </button>
                    ) : null}
                    {own && (job.status === 'queued' || job.status === 'running') ? (
                      <button
                        type="button"
                        data-cancel-job={job.id}
                        disabled={busy}
                        onClick={() => void cancelJob(job)}
                        className="md-btn-tonal md-ripple rounded-[8px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                      >
                        {busy ? '取消中...' : '取消'}
                      </button>
                    ) : null}
                  </div>
                </div>

                <div
                  role="progressbar"
                  aria-label="下载进度"
                  aria-valuenow={progress}
                  className="md-sheet mt-3 h-2 w-full overflow-hidden rounded-[6px]"
                >
                  <div
                    className={`h-full ${job.status === 'running' ? 'md-progress-active' : ''}`}
                    style={{ width: `${progress}%`, backgroundColor: barColor }}
                  />
                </div>

                <div className="mt-3">
                  {own && <JobPipeline job={job} />}
                  {own && job.status === 'succeeded' && !node && (
                    <p className="mp-sub">文件已保存到 Aria2 节点</p>
                  )}
                </div>

                {job.error_message || job.error_code ? (
                  <div className="mp-status-error mt-2.5 flex items-start gap-2 rounded-[10px] px-3 py-2 text-[12px]">
                    <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
                    <span className="break-all">
                      {job.error_message || job.error_code || meta.label}
                    </span>
                  </div>
                ) : null}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
