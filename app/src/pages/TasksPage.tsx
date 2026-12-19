import { memo, useCallback, useEffect, useReducer, useRef, useState } from 'react';
import { Icon } from '../components/ui/Icon';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import { api, ApiError, requestData, type JobDTO, type JobFilter, type JobPage } from '../lib/api';
import { formatDateTime } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { bytes, taskNames } from '../lib/resources';
import { useApp } from '../lib/store';
import './tasks-page.css';

const JOB_STATUS_META = {
  queued: { zh: '排队中', en: 'Queued', cls: 'mp-status-info' },
  running: { zh: '进行中', en: 'Running', cls: 'mp-status-info' },
  paused: { zh: '已暂停', en: 'Paused', cls: 'mp-status-warn' },
  succeeded: { zh: '已完成', en: 'Completed', cls: 'mp-status-success' },
  failed: { zh: '失败', en: 'Failed', cls: 'mp-status-error' },
  canceled: { zh: '已取消', en: 'Canceled', cls: 'mp-hairline md-container md-text-variant' },
};

const filters = [
  { id: 'all', zh: '全部任务', en: 'All tasks', short: 'All' },
  { id: 'active', zh: '未完成', en: 'In progress', short: 'Active' },
  { id: 'completed', zh: '已完成', en: 'Completed', short: 'Done' },
  { id: 'failed', zh: '失败 / 已取消', en: 'Failed / Canceled', short: '' },
] as const;

const sources: Record<string, { zh: string; en: string; icon: string }> = {
  magnet: { zh: '磁力链接', en: 'Magnet', icon: 'magnet' },
  torrent: { zh: '种子', en: 'Torrent', icon: 'file' },
  http: { zh: 'HTTP', en: 'HTTP', icon: 'link-2' },
};

const taskNamesEn: Record<string, string> = {
  offline_download: 'Remote download',
  compress: 'Compress files',
  extract: 'Extract files',
  policy_batch: 'Storage migration and import',
};

const failureMessages: Record<string, string> = {
  可用空间不足: 'Not enough storage space.',
  超过离线下载大小上限: 'This file exceeds the remote download size limit.',
  下载链接已失效: 'The download link has expired.',
  离线下载未启用: 'Remote downloads are disabled.',
  无法读取种子文件: 'Could not read the torrent file.',
  目标目录或存储策略不可用: 'The destination folder or storage policy is unavailable.',
  原节点已停用或用户组权限已变更:
    'The original node is disabled or your group no longer has access.',
  '所选节点已停用、保存位置或用户组权限已变更':
    'The selected node is disabled, its destination changed or your group lost access.',
  节点未启用或用户组无使用权限: 'No download node is available to your group.',
  '连接失败，请检查公网地址、重定向或网络限制':
    'Connection failed. Check the public URL, redirects and network restrictions.',
  '节点下载失败，请检查种子、磁盘或任务状态':
    'Download failed on the node. Check the torrent, disk and task status.',
  离线文件保存失败: 'Could not save the downloaded file.',
  节点文件转存失败: 'Could not save files from the node to your drive.',
};

function field(value: unknown) {
  return typeof value === 'string' ? value.trim() : '';
}

function failureReason(job: JobDTO, en: boolean) {
  if (job.status !== 'failed') return '';
  const message = field(job.error_message) || field(job.error_code);
  if (!en) return message;
  return (
    failureMessages[message] ?? message.replace(/^源站返回 HTTP (\d+)$/, 'Source returned HTTP $1')
  );
}

function byteSize(value: unknown) {
  const raw = field(value);
  return /^\d+$/.test(raw) ? bytes(raw) : '';
}

function transferSize(result: JobDTO['result'], en: boolean) {
  const done = byteSize(result?.downloaded_bytes);
  const total = byteSize(result?.total_bytes);
  if (!done) return total && (en ? 'Total: ' + total : '共 ' + total);
  const showTotal = total && result?.downloaded_bytes !== result?.total_bytes;
  return (en ? 'Downloaded: ' : '已下载 ') + (showTotal ? done + ' / ' + total : done);
}

function executionLabel(job: JobDTO, result: JobDTO['result'], en: boolean) {
  const { payload } = job;
  if (payload?.source === 'http' || result?.executor_id === 'local')
    return en ? 'This server' : '本站';
  const preferred = field(result?.preferred_name) || field(payload?.preferred_name);
  const selected = field(payload?.node_id);
  const executor = field(result?.executor_name) || field(result?.executor_id);
  if (!executor) {
    if (preferred) return en ? 'Preferred: ' + preferred : '首选节点：' + preferred;
    if (selected) return en ? 'Selected node' : '已指定节点';
    return payload?.source ? (en ? 'Automatic selection' : '自动选择节点') : '';
  }
  const engine = field(result?.engine);
  const details = [
    executor,
    field(result?.region),
    engine === 'aria2' ? 'Aria2' : engine === 'qbittorrent' ? 'qBittorrent' : engine,
  ]
    .filter(Boolean)
    .join(' / ');
  if (result?.reassigned === true)
    return (
      (en ? 'Switched to backup before start: ' : '执行前已切换备用节点：') +
      (preferred ? preferred + ' → ' : '') +
      details
    );
  if (!selected && (payload?.source === 'torrent' || payload?.source === 'magnet'))
    return (en ? 'Auto-selected: ' : '自动选择：') + details;
  return details;
}

function destination(direct: boolean, done: boolean, saved: unknown, en: boolean) {
  if (direct) {
    if (done) return en ? 'Saved to node only' : '仅存于下载节点';
    return en ? 'Node only' : '仅保存到节点';
  }
  if (typeof saved === 'number')
    return en
      ? `Saved to drive: ${saved} ${saved === 1 ? 'file' : 'files'}`
      : `已转存 ${saved} 个文件到网盘`;
  if (done) return en ? 'Saved to drive' : '已存入网盘';
  return en ? 'Save to drive' : '转存网盘';
}

const stages = [
  { key: 'parse', zh: '解析', en: 'Resolve' },
  { key: 'fetch', zh: '下载', en: 'Download' },
  { key: 'verify', zh: '校验', en: 'Verify' },
  { key: 'store', zh: '转存', en: 'Save' },
];

function Pipeline({ job, direct, en }: { job: JobDTO; direct: boolean; en: boolean }) {
  const steps = direct ? stages.slice(0, 2) : stages;
  const current = steps.findIndex(({ key }) => key === job.stage);
  if (current < 0) return null;
  return (
    <ol className="mp-task-steps" aria-label={en ? 'Download stages' : '下载阶段'}>
      {steps.map((stage, index) => (
        <li key={stage.key} aria-current={index === current ? 'step' : undefined}>
          {index < current && <Icon name="check" className="h-3.5 w-3.5" />}
          {en ? stage.en : stage.zh}
        </li>
      ))}
    </ol>
  );
}

type Action = 'pause' | 'retry' | 'cancel' | 'locate';

const TaskRow = memo(function TaskRow({
  job,
  owner,
  en,
  onAction,
}: {
  job: JobDTO;
  owner?: string;
  en: boolean;
  onAction: (job: JobDTO, action: Action) => Promise<void>;
}) {
  const [pending, setPending] = useState<Action>();
  const { payload, result, status } = job;
  const meta = JOB_STATUS_META[status];
  const offline = job.kind === 'offline_download';
  const own = offline && !!owner && job.user_id === owner;
  const done = status === 'succeeded';
  const active = status === 'running' || status === 'queued';
  const paused = status === 'paused';
  const title = (en ? taskNamesEn : taskNames)[job.kind] ?? job.kind;
  const name = offline ? field(payload?.filename) : field(payload?.name);
  const fileId = field(result?.node_id);
  const mode = result?.mode ?? payload?.mode;
  const direct =
    offline && (mode === 'node' || (!mode && done && !fileId && payload?.source !== 'http'));
  // Retry resets the stage before the previous execution result is replaced.
  const waiting =
    status === 'queued' ||
    ['queued', 'running', 'parse'].includes(job.stage) ||
    (status === 'canceled' && !job.progress);
  const execution = waiting ? undefined : result;
  const executor = offline ? executionLabel(job, execution, en) : '';
  const size = offline ? transferSize(execution, en) : '';
  const progress = done
    ? 100
    : status === 'queued' || job.stage === 'running'
      ? 0
      : Math.min(100, Math.max(0, job.progress || 0));
  const failure = failureReason(job, en);
  const source = sources[field(payload?.source)];
  const unknownTotal = job.stage === 'fetch' && !!size && !field(execution?.total_bytes);
  const locate = fileId && !direct;
  const action = async (kind: Action) => {
    setPending(kind);
    try {
      await onAction(job, kind);
    } finally {
      setPending(undefined);
    }
  };

  return (
    <article className="mp-task" data-status={status} data-job-id={job.id} aria-busy={!!pending}>
      <header className="mp-task-heading">
        <span className={`mp-pill ${meta.cls}`}>{en ? meta.en : meta.zh}</span>
        <h3 className="select-text font-semibold md-text" title={name || title}>
          {name && !offline ? title + (en ? ': ' : '：') : ''}
          {name || title}
        </h3>
      </header>
      {offline && (
        <div className="mp-task-details">
          {source && (
            <span>
              <Icon name={source.icon} />
              {en ? source.en : source.zh}
            </span>
          )}
          {executor && (
            <span className="mp-task-executor">
              <Icon name="server" />
              {executor}
            </span>
          )}
          <span>
            <Icon name={direct ? 'hard-drive' : 'folder'} />
            {destination(direct, done, result?.saved_count, en)}
          </span>
        </div>
      )}
      {failure && (
        <div className="mp-task-error select-text">
          <Icon name="alert-circle" />
          {failure}
        </div>
      )}
      {!done && status !== 'queued' && progress > 0 && (
        <div className="mp-task-progress">
          {offline && <Pipeline job={job} direct={direct} en={en} />}
          {!unknownTotal && (
            <div className="mp-task-meter">
              <div
                role="progressbar"
                aria-label={en ? 'Task progress' : '任务进度'}
                aria-valuenow={progress}
              >
                <div style={{ width: progress + '%' }} />
              </div>
              <strong>
                {en ? 'Overall ' : '总进度 '}
                {progress}%
              </strong>
            </div>
          )}
        </div>
      )}
      <footer className="mp-task-meta tabular-nums">
        {size && (
          <span
            className="font-medium md-text"
            title={
              [execution?.downloaded_bytes, execution?.total_bytes].filter(Boolean).join(' / ') +
              ' B'
            }
          >
            {size}
          </span>
        )}
        {done && <span>100%</span>}
        {offline ? (
          job.attempt > 0 && <span>{en ? `Runs: ${job.attempt}` : `执行 ${job.attempt} 次`}</span>
        ) : (
          <span>
            {en
              ? `Attempt ${job.attempt}/${job.max_attempts}`
              : `尝试 ${job.attempt}/${job.max_attempts}`}
          </span>
        )}
        <time dateTime={job.updated_at}>
          {en ? 'Updated ' : '更新于 '}
          {formatDateTime(en ? 'en-US' : 'zh-CN', job.updated_at)}
        </time>
      </footer>
      {(locate || (own && !done)) && (
        <div className="mp-task-actions">
          {locate && (
            <button
              type="button"
              className="mp-tonal"
              disabled={!!pending}
              onClick={() => void action('locate')}
            >
              <Icon name="folder-open" />
              {pending === 'locate'
                ? en
                  ? 'Locating…'
                  : '定位中…'
                : en
                  ? 'Show in folder'
                  : '打开所在位置'}
            </button>
          )}
          {own && active && (
            <button
              type="button"
              className="mp-tonal"
              data-pause-job={job.id}
              disabled={!!pending}
              onClick={() => void action('pause')}
            >
              {pending === 'pause' ? (en ? 'Pausing…' : '暂停中…') : en ? 'Pause' : '暂停'}
            </button>
          )}
          {own && (paused || status === 'failed' || status === 'canceled') && (
            <button
              type="button"
              className="mp-button"
              data-retry-job={job.id}
              disabled={!!pending}
              onClick={() => void action('retry')}
            >
              <Icon name={paused ? 'play' : 'rotate-ccw'} />
              {pending === 'retry'
                ? en
                  ? 'Submitting…'
                  : '提交中…'
                : paused
                  ? en
                    ? 'Resume'
                    : '继续'
                  : en
                    ? 'Retry'
                    : '重试'}
            </button>
          )}
          {own && (active || paused) && (
            <button
              type="button"
              className="mp-text"
              data-cancel-job={job.id}
              disabled={!!pending}
              onClick={() => void action('cancel')}
            >
              {pending === 'cancel' ? (en ? 'Canceling…' : '取消中…') : en ? 'Cancel' : '取消'}
            </button>
          )}
        </div>
      )}
    </article>
  );
});

function group(status: JobDTO['status']): JobFilter {
  if (status === 'succeeded') return 'completed';
  return status === 'failed' || status === 'canceled' ? 'failed' : 'active';
}

// The API returns UTC times with variable fractional precision.
function newer(a: JobDTO, b: JobDTO) {
  return a.updated_at.replace(/Z$/, '') > b.updated_at.replace(/Z$/, '');
}

type Query = { filter: JobFilter; page: number };
type PageResult = { query: Query; version: number; data?: JobPage; error?: unknown };

function TaskHistory() {
  const { state, set, toast, goNav, patch, refreshUser } = useApp();
  const { taskFilter, backendJobs } = state;
  const owner = state.user.id;
  const en = state.locale === 'en-US';
  const [disconnected, setDisconnected] = useState(false);
  const [query, setQuery] = useState<Query>({ filter: taskFilter, page: 1 });
  // Creating a task from the dialog prepends it to the store. A stream snapshot
  // also replaces that list but must preserve the page the user is reading.
  const newest = backendJobs[0]?.id;
  const [head, setHead] = useState(newest);
  if (head !== newest) setHead(newest);
  if (query.filter !== taskFilter || (head !== newest && taskFilter === 'all'))
    setQuery({ filter: taskFilter, page: 1 });

  const [version, refresh] = useReducer((n: number) => n + 1, 0);
  const [result, setResult] = useState<PageResult>();
  const history = result?.query === query ? result.data : undefined;
  const refreshing = result?.query !== query || result.version !== version;
  const error = !refreshing && result?.error ? formatError(state.locale, result.error) : '';
  const currentPage = useRef(1);
  const totalJobs = useRef<number | undefined>(undefined);
  const latest = useRef(new Map<string, JobDTO>());
  const timer = useRef<number | undefined>(undefined);
  const mounted = useRef(false);

  const scheduleRefresh = useCallback(() => {
    if (timer.current !== undefined) return;
    timer.current = window.setTimeout(() => {
      timer.current = undefined;
      refresh();
    }, 250);
  }, []);

  useEffect(() => {
    currentPage.current = query.page;
    document.getElementById('content-scroll')?.scrollTo(0, 0);
  }, [query]);

  useEffect(() => {
    window.clearTimeout(timer.current);
    timer.current = undefined;
    const controller = new AbortController();
    const { signal } = controller;
    void api.jobs
      .page(currentPage.current, query.filter, signal)
      .then((data) => {
        if (signal.aborted) return;
        if (data.page !== currentPage.current)
          document.getElementById('content-scroll')?.scrollTo(0, 0);
        currentPage.current = data.page;
        // The page read and the initial stream snapshot can arrive in either order.
        const initial = totalJobs.current === undefined;
        if (initial && latest.current.size > data.counts.all) scheduleRefresh();
        const items = data.items.map((job) => {
          const live = latest.current.get(job.id);
          if (live && newer(live, job)) {
            if (initial && group(live.status) !== group(job.status)) scheduleRefresh();
            return live;
          }
          latest.current.set(job.id, job);
          return job;
        });
        setResult({ query, version, data: { ...data, items } });
        totalJobs.current = data.counts.all;
        set('jobCounts', data.counts);
      })
      .catch((err) => {
        if (!signal.aborted)
          setResult((prev) => ({
            query,
            version,
            data: prev?.query === query ? prev.data : undefined,
            error: err,
          }));
      });
    return () => controller.abort();
  }, [query, version, set, scheduleRefresh]);

  const receive = useCallback(
    (jobs: JobDTO[], snapshot = false) => {
      const changes = new Map<string, JobDTO>();
      for (const job of jobs) {
        const previous = latest.current.get(job.id);
        if (previous && newer(previous, job)) continue;
        latest.current.set(job.id, job);
        changes.set(job.id, job);
        // Created-at ordering and all four totals are stable within a filter group.
        if (previous ? group(previous.status) !== group(job.status) : !snapshot) scheduleRefresh();
        // The notification menu consumes statuses, not individual progress ticks.
        if (!snapshot && previous?.status !== job.status) {
          set('backendJobs', (items) =>
            items.some((item) => item.id === job.id)
              ? items.map((item) => (item.id === job.id ? job : item))
              : [...items, job],
          );
        }
      }
      if (snapshot) {
        if (totalJobs.current !== undefined && jobs.length > totalJobs.current) scheduleRefresh();
        setHead(jobs[0]?.id);
        set(
          'backendJobs',
          jobs.map((job) => latest.current.get(job.id) ?? job),
        );
      }
      setResult((prev) => {
        if (!prev?.data?.items.some((item) => changes.has(item.id))) return prev;
        const items = prev.data.items.map((item) => changes.get(item.id) ?? item);
        return { ...prev, data: { ...prev.data, items } };
      });
    },
    [set, scheduleRefresh],
  );

  useEffect(() => {
    mounted.current = true;
    const es = new EventSource(api.jobs.streamUrl(), { withCredentials: true });
    let connected = false;
    es.onopen = () => {
      setDisconnected(false);
      // A reconnect can miss changes to history outside the latest 200 rows.
      if (connected) scheduleRefresh();
      connected = true;
    };
    es.onerror = () => setDisconnected(true);
    const onEvent = (event: MessageEvent<string>) => {
      let data;
      try {
        data = JSON.parse(event.data);
      } catch {
        return;
      }
      if (event.type === 'snapshot' && Array.isArray(data)) {
        receive(data, true);
      } else if (event.type === 'job' && typeof data?.id === 'string') {
        receive([data]);
      }
    };
    es.addEventListener('snapshot', onEvent);
    es.addEventListener('job', onEvent);
    return () => {
      mounted.current = false;
      window.clearTimeout(timer.current);
      es.close();
    };
  }, [receive, scheduleRefresh]);

  const onAction = useCallback(
    async (job: JobDTO, action: Action) => {
      try {
        if (action === 'locate') {
          const id = field(job.result?.node_id);
          const { node } = await api.files.get(id);
          if (!mounted.current) return;
          goNav('files');
          patch({
            currentFolderId: node.parent_id || 'root',
            selectedIds: new Set([id]),
            inspectedId: id,
          });
          void refreshUser();
          return;
        }

        const updated =
          action === 'pause'
            ? await requestData<JobDTO>('/api/v1/jobs/' + encodeURIComponent(job.id) + '/pause', {
                method: 'POST',
              })
            : await api.jobs[action](job.id);
        if (!mounted.current) return;
        receive([updated]);
        if (action === 'pause') toast(en ? 'Task paused' : '已暂停任务');
        else if (action === 'cancel') toast(en ? 'Task canceled' : '已取消任务');
        else if (job.status === 'paused') toast(en ? 'Task resumed' : '已继续任务');
        else toast(en ? 'Task resubmitted' : '已重新提交任务');
      } catch (err) {
        if (!mounted.current) return;
        if (err instanceof ApiError && err.status === 409) scheduleRefresh();
        toast(formatError(state.locale, err), 'error');
      }
    },
    [en, goNav, patch, receive, refreshUser, scheduleRefresh, state.locale, toast],
  );

  const refreshLabel = refreshing ? (en ? 'Refreshing…' : '刷新中…') : en ? 'Refresh' : '刷新';
  const counts = history?.counts ?? state.jobCounts;
  return (
    <div className="mp-tasks">
      <div className="mp-task-tools">
        <div role="group" aria-label={en ? 'Task status' : '任务状态'} className="mp-task-filters">
          {filters.map(({ id, zh, en: english, short }) => (
            <button
              key={id}
              type="button"
              data-task-filter={id}
              aria-pressed={taskFilter === id}
              onClick={() => set('taskFilter', id)}
            >
              {en && short ? (
                <>
                  <span className="mp-task-wide">{english}</span>
                  <span className="mp-task-short">{short}</span>
                </>
              ) : (
                <span>{en ? english : zh}</span>
              )}
              <span className="tabular-nums">{counts[id]}</span>
            </button>
          ))}
        </div>
        {disconnected && (
          <span role="status" className="mp-status-warn mp-pill">
            {en ? 'Reconnecting' : '正在重新连接'}
          </span>
        )}
        <button
          type="button"
          id="refresh-jobs-btn"
          disabled={refreshing}
          aria-label={refreshLabel}
          title={refreshLabel}
          onClick={refresh}
          className="mp-text"
        >
          <Icon name="refresh-cw" className="h-4 w-4" />
          <span>{refreshLabel}</span>
        </button>
      </div>
      {error && (
        <div role="alert" className="mp-status-error rounded-[12px] p-3">
          {error}
        </div>
      )}
      {!history ? (
        !error && <Spinner />
      ) : history.counts.all === 0 ? (
        <div className="mp-empty">{en ? 'No tasks yet' : '暂无任务'}</div>
      ) : history.total === 0 ? (
        <div className="mp-empty">
          <div>{en ? 'No matching tasks' : '没有匹配的任务'}</div>
          <button type="button" onClick={() => set('taskFilter', 'all')} className="mp-tonal mt-3">
            {en ? 'Clear filter' : '清除筛选'}
          </button>
        </div>
      ) : (
        <>
          {history.items
            .filter((job) => taskFilter === 'all' || group(job.status) === taskFilter)
            .map((job) => (
              <TaskRow key={job.id} job={job} en={en} owner={owner} onAction={onAction} />
            ))}
          <Pagination
            page={history.page}
            pages={history.total_pages}
            total={history.total}
            disabled={refreshing}
            onChange={(page) => setQuery({ ...query, page })}
          />
        </>
      )}
    </div>
  );
}

export default function TasksPage() {
  const { state } = useApp();
  return <TaskHistory key={state.user.id} />;
}
