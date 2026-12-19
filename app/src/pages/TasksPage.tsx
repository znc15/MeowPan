import { useEffect, useReducer, useRef, useState } from 'react';
import { Icon } from '../components/ui/Icon';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import { api, formatApiErrorMessage, requestData, type JobDTO, type JobPage } from '../lib/api';
import { useApp } from '../lib/store';
import { taskNames } from '../lib/resources';

const JOB_STATUS_META = {
  queued: { zh: '排队中', en: 'Queued', cls: 'mp-status-info' },
  running: { zh: '进行中', en: 'Running', cls: 'mp-status-info' },
  paused: { zh: '已暂停', en: 'Paused', cls: 'mp-status-warn' },
  succeeded: { zh: '已完成', en: 'Completed', cls: 'mp-status-success' },
  failed: { zh: '失败', en: 'Failed', cls: 'mp-status-error' },
  canceled: { zh: '已取消', en: 'Canceled', cls: 'mp-hairline md-container md-text-variant' },
};

const taskNamesEn: Record<string, string> = {
  offline_download: 'Remote download',
  compress: 'Compress files',
  extract: 'Extract files',
  policy_batch: 'Storage migration and import',
};

const PIPELINE_STAGES = [
  { key: 'parse', zh: '解析来源', en: 'Resolve', icon: 'link-2' },
  { key: 'fetch', zh: '节点拉取', en: 'Download', icon: 'server' },
  { key: 'verify', zh: '校验转存', en: 'Verify', icon: 'shield-check' },
  { key: 'store', zh: '写入网盘', en: 'Save', icon: 'folder-check' },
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

function JobStatusPill({ status, en }: { status: JobDTO['status']; en: boolean }) {
  const meta = JOB_STATUS_META[status] ?? {
    en: status,
    zh: status,
    cls: 'mp-hairline md-container md-text-variant',
  };
  return (
    <span
      className={`inline-flex shrink-0 items-center rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${meta.cls}`}
    >
      {en ? meta.en : meta.zh}
    </span>
  );
}

function JobPipeline({ job, direct, en }: { job: JobDTO; direct: boolean; en: boolean }) {
  const stages = direct ? PIPELINE_STAGES.slice(0, 2) : PIPELINE_STAGES;
  const current = Math.min(stages.length - 1, getJobStageIndex(job));
  const track = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = track.current;
    const step = el?.querySelector<HTMLElement>('[aria-current="step"]');
    if (el && step && el.scrollWidth > el.clientWidth)
      el.scrollLeft = step.offsetLeft - (el.clientWidth - step.offsetWidth) / 2;
  }, [current]);
  return (
    <div ref={track} className="relative overflow-x-auto pb-1">
      <div
        className={`flex items-center gap-1 rounded-[12px] md-sheet p-2 ${direct ? '' : 'min-w-[460px]'}`}
      >
        {stages.map((stage, idx) => {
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
            <div
              key={stage.key}
              aria-current={idx === current ? 'step' : undefined}
              className="flex flex-1 items-center last:flex-none"
            >
              <div
                className={`flex shrink-0 flex-col sm:flex-row items-center gap-1.5 rounded-[10px] px-1 sm:px-2.5 py-1.5 text-[12px] font-semibold ${nodeCls}`}
              >
                <Icon name={iconName} className="h-3.5 w-3.5" />
                <span>{en ? stage.en : stage.zh}</span>
              </div>
              {idx < stages.length - 1 ? (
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
  const { state, set, toast, goNav, patch, refreshUser } = useApp();
  const { taskFilter, user } = state;
  const en = state.locale === 'en-US';
  const names = en ? taskNamesEn : taskNames;
  const [disconnected, offline] = useState(false);
  const [actionId, setActionId] = useState<string | null>(null);
  const newest = state.backendJobs[0]?.id;
  const [query, setQuery] = useState({ filter: taskFilter, owner: user.id, newest, page: 1 });
  if (query.filter !== taskFilter || query.owner !== user.id || query.newest !== newest)
    setQuery({ filter: taskFilter, owner: user.id, newest, page: 1 });
  const [version, refresh] = useReducer((n: number) => n + 1, 0);
  const [result, setResult] = useState<{
    query: typeof query;
    version: number;
    data?: JobPage;
    error?: string;
  }>();
  const history = result?.query === query ? result.data : undefined;
  const refreshing = result?.query !== query || result.version !== version;
  const error = !refreshing && result?.error;

  const currentPage = useRef(1);
  useEffect(() => {
    currentPage.current = query.page;
    document.getElementById('content-scroll')?.scrollTo(0, 0);
  }, [query]);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    void api.jobs
      .page(currentPage.current, query.filter, signal)
      .then((data) => {
        if (signal.aborted) return;
        currentPage.current = data.page;
        setResult({ query, version, data });
        set('jobCounts', data.counts);
      })
      .catch((err) => {
        if (!signal.aborted)
          setResult((prev) => ({
            query,
            version,
            data: prev?.query === query ? prev.data : undefined,
            error: formatApiErrorMessage(err),
          }));
      });
    return () => controller.abort();
  }, [query, version, set]);

  useEffect(() => {
    const es = new EventSource(api.jobs.streamUrl(), { withCredentials: true });
    es.onopen = () => offline(false);
    es.onerror = () => offline(true);
    let connected = false;
    let timer: number | undefined;
    const statuses = new Map<string, JobDTO['status']>();
    const scheduleRefresh = () => {
      if (timer !== undefined) return;
      timer = window.setTimeout(() => {
        timer = undefined;
        refresh();
      }, 250);
    };
    const onSnapshot = (event: Event) => {
      const raw = (event as MessageEvent<string>).data;
      try {
        const parsed: unknown = JSON.parse(raw);
        if (!Array.isArray(parsed)) return;
        const jobs = parsed as JobDTO[];
        statuses.clear();
        for (const job of jobs) statuses.set(job.id, job.status);
        set('backendJobs', jobs);
        if (connected) scheduleRefresh();
        connected = true;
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
            : [...prev, job],
        );
        // A progress event can update a row in place. A status change can move it across pages.
        if (statuses.get(job.id) !== job.status) scheduleRefresh();
        statuses.set(job.id, job.status);
        setResult((prev) =>
          prev?.data?.items.some((j) => j.id === job.id && j.status === job.status)
            ? {
                ...prev,
                data: {
                  ...prev.data,
                  items: prev.data.items.map((j) => (j.id === job.id ? job : j)),
                },
              }
            : prev,
        );
      } catch {
        // Ignore malformed stream events
      }
    };
    es.addEventListener('snapshot', onSnapshot);
    es.addEventListener('job', onJob);
    return () => {
      window.clearTimeout(timer);
      es.removeEventListener('snapshot', onSnapshot);
      es.removeEventListener('job', onJob);
      es.close();
    };
  }, [set, user.id]);
  async function locate(id: string) {
    try {
      const { node } = await api.files.get(id);
      await refreshUser();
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
    } catch (e) {
      toast(formatApiErrorMessage(e), 'error');
    }
  }

  const retryJob = async (job: JobDTO) => {
    setActionId(job.id);
    try {
      await api.jobs.retry(job.id);
      toast(
        job.status === 'paused'
          ? en
            ? 'Task resumed'
            : '已继续任务'
          : en
            ? 'Task resubmitted'
            : '已重新提交任务',
      );
      refresh();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  const stopJob = async (job: JobDTO, pause: boolean) => {
    setActionId(job.id);
    try {
      if (pause)
        await requestData('/api/v1/jobs/' + encodeURIComponent(job.id) + '/pause', {
          method: 'POST',
        });
      else await api.jobs.cancel(job.id);
      toast(pause ? (en ? 'Task paused' : '已暂停任务') : en ? 'Task canceled' : '已取消任务');
      refresh();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  return (
    <div className="space-y-4 pb-8">
      <div className="mp-row justify-end">
        {disconnected && (
          <span role="status" className="mp-status-warn mp-pill">
            {en ? 'Reconnecting' : '正在重新连接'}
          </span>
        )}{' '}
        <button
          type="button"
          id="refresh-jobs-btn"
          disabled={refreshing}
          onClick={refresh}
          className="md-btn-tonal md-ripple flex shrink-0 items-center gap-1.5 rounded-[10px] px-3.5 py-2 text-[12px] font-semibold disabled:opacity-50"
        >
          <Icon name="refresh-cw" className="h-3.5 w-3.5" />
          {refreshing ? (en ? 'Refreshing…' : '刷新中…') : en ? 'Refresh' : '刷新'}
        </button>
      </div>

      {error && (
        <div role="alert" className="mp-status-error rounded-[12px] p-3 text-[13px]">
          {error}
        </div>
      )}
      {!history ? (
        !error && <Spinner />
      ) : history.counts.all === 0 ? (
        <div className="md-container rounded-[16px] p-10 text-center text-[13px] md-text-variant">
          {en ? 'No tasks yet' : '暂无任务'}
        </div>
      ) : history.total === 0 ? (
        <div className="md-container rounded-[16px] p-10 text-center">
          <div className="text-[13px] md-text-variant">
            {en ? 'No matching tasks' : '没有匹配的任务'}
          </div>
          <button
            type="button"
            onClick={() => set('taskFilter', 'all')}
            className="md-btn-tonal md-ripple mt-3 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            {en ? 'Clear filter' : '清除筛选'}
          </button>
        </div>
      ) : (
        <div className="space-y-3">
          {history.items.map((job) => {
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
            const direct =
              (job.result?.mode ?? job.payload?.mode) === 'node' ||
              (own && job.status === 'succeeded' && !node);
            const executor = job.result?.executor_name;
            const count = job.result?.saved_count;
            return (
              <div key={job.id} className="md-card rounded-[16px] p-4">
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
                          ? String(job.payload?.filename || names.offline_download)
                          : (names[job.kind] ?? job.kind)}
                      </span>
                      <JobStatusPill status={job.status} en={en} />
                    </div>
                    <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] md-text-variant">
                      <span className="tabular-nums">
                        {en
                          ? own
                            ? `Runs: ${job.attempt}`
                            : `Attempt ${job.attempt}/${job.max_attempts}`
                          : own
                            ? `执行 ${job.attempt} 次`
                            : `尝试 ${job.attempt}/${job.max_attempts}`}
                      </span>
                      <span className="tabular-nums">
                        {en ? 'Progress' : '进度'} {progress}%
                      </span>
                      <span>
                        {en ? 'Updated' : '更新于'} {formatDateTime(job.updated_at)}
                      </span>
                      {typeof executor === 'string' && (
                        <span>{[executor, job.result?.region].filter(Boolean).join(' / ')}</span>
                      )}
                      {typeof count === 'number' && (
                        <span>{en ? `Files saved: ${count}` : `已转存 ${count} 个文件`}</span>
                      )}
                    </div>
                  </div>
                  <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                    {typeof node === 'string' && (
                      <button className="mp-tonal" onClick={() => void locate(node)}>
                        {en ? 'Show in folder' : '打开所在位置'}
                      </button>
                    )}
                    {own && ['failed', 'canceled', 'paused'].includes(job.status) ? (
                      <button
                        type="button"
                        data-retry-job={job.id}
                        disabled={busy}
                        onClick={() => void retryJob(job)}
                        className="md-btn-filled md-ripple rounded-[8px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                      >
                        {busy
                          ? en
                            ? 'Submitting…'
                            : '提交中…'
                          : job.status === 'paused'
                            ? en
                              ? 'Resume'
                              : '继续'
                            : en
                              ? 'Retry'
                              : '重试'}
                      </button>
                    ) : null}
                    {own && ['queued', 'running'].includes(job.status) && (
                      <button
                        type="button"
                        className="mp-tonal"
                        disabled={busy}
                        onClick={() => void stopJob(job, true)}
                      >
                        {en ? 'Pause' : '暂停'}
                      </button>
                    )}
                    {own && ['queued', 'running', 'paused'].includes(job.status) ? (
                      <button
                        type="button"
                        data-cancel-job={job.id}
                        disabled={busy}
                        onClick={() => void stopJob(job, false)}
                        className="md-btn-tonal md-ripple rounded-[8px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                      >
                        {en ? 'Cancel' : '取消'}
                      </button>
                    ) : null}
                  </div>
                </div>

                <div
                  role="progressbar"
                  aria-label={en ? 'Download progress' : '下载进度'}
                  aria-valuenow={progress}
                  className="md-sheet mt-3 h-2 w-full overflow-hidden rounded-[6px]"
                >
                  <div
                    className={`h-full ${job.status === 'running' ? 'md-progress-active' : ''}`}
                    style={{ width: `${progress}%`, backgroundColor: barColor }}
                  />
                </div>

                <div className="mt-3">
                  {own && <JobPipeline job={job} direct={direct} en={en} />}
                  {own && direct && (
                    <p className="mp-sub">
                      {job.status === 'succeeded'
                        ? en
                          ? 'Saved to the download node only'
                          : '文件已保存在下载节点，未转存网盘'
                        : en
                          ? 'Save to the download node only'
                          : '仅保存到下载节点'}
                    </p>
                  )}
                  {own && job.status === 'failed' && (
                    <p className="mp-sub">
                      {PIPELINE_STAGES[getJobStageIndex(job)]?.[en ? 'en' : 'zh']}
                      {en ? ' failed' : '失败'}
                    </p>
                  )}
                </div>

                {job.error_message || job.error_code ? (
                  <div className="mp-status-error mt-2.5 flex items-start gap-2 rounded-[10px] px-3 py-2 text-[12px]">
                    <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
                    <span className="break-all">{job.error_message || job.error_code}</span>
                  </div>
                ) : null}
              </div>
            );
          })}
          <Pagination
            page={history.page}
            pages={history.total_pages}
            total={history.total}
            disabled={refreshing}
            onChange={(page) => setQuery({ ...query, page })}
          />
        </div>
      )}
    </div>
  );
}
