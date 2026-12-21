import { memo, useCallback, useEffect, useReducer, useRef, useState, type MouseEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import TaskBulkConfirm from '../features/TaskBulkConfirm';
import TaskDetailModal, { formatSpeedMetric } from '../features/TaskDetailModal';
import {
  TaskBulkBar,
  TaskBulkFailures,
  sendTaskBulkAction,
  syncTaskSelection,
  taskBulkSelectable,
  taskBulkSuccessMessage,
  taskBulkSupport,
  taskSingleSuccessMessage,
  type TaskBulkAction,
  type TaskBulkFailure,
} from '../features/TaskBulk';
import { CollectionError } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import { TableSkeleton, type TableSkeletonColumn } from '../components/ui/Skeleton';
import { api, type JobDTO, type JobFilter, type JobPage } from '../lib/api';
import { formatDateTime, messages, type Locale } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { bytes, taskNames, useKeepPrevious } from '../lib/resources';
import { useApp } from '../lib/store';
import { jobGroup as group, moveJobCount, newer, transferInfo } from '../lib/transferJob';
import { useJobAction, type JobAction as Action } from '../lib/useJobAction';
import './tasks-page.css';
import { isNonChineseLocale } from '../lib/appearance';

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

const TaskRow = memo(function TaskRow({
  job,
  owner,
  role,
  locale,
  en,
  selected,
  selectable,
  locked,
  onSelect,
  onAction,
  onDelete,
  onOpenDetail,
}: {
  job: JobDTO;
  owner: string;
  role?: string;
  locale: Locale;
  en: boolean;
  selected: boolean;
  selectable: boolean;
  locked: boolean;
  onSelect: (job: JobDTO, checked: boolean) => void;
  onAction: (job: JobDTO, action: Action) => Promise<void>;
  onDelete: (job: JobDTO) => Promise<void>;
  onOpenDetail: (job: JobDTO) => void;
}) {
  const [pending, setPending] = useState<Action | 'delete'>();
  const { payload, result, status } = job;
  const meta = JOB_STATUS_META[status];
  const offline = job.kind === 'offline_download';
  const transfer = transferInfo(job, en);
  const own = (offline || !!transfer) && job.user_id === owner;
  const support = taskBulkSupport(job, owner, role);
  const done = status === 'succeeded';
  const active = status === 'running' || status === 'queued';
  const paused = status === 'paused';
  const title = transfer?.kind ?? (en ? taskNamesEn : taskNames)[job.kind] ?? job.kind;
  const name = transfer?.name ?? (offline ? field(payload?.filename) : field(payload?.name));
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
  const progress =
    transfer?.progress ??
    (done
      ? 100
      : (status === 'queued' || job.stage === 'running') && !(job.progress > 0)
        ? 0
        : Math.min(100, Math.max(0, job.progress || 0)));
  const failure = transfer?.failure ?? failureReason(job, en);
  const source = sources[field(payload?.source)];
  const unknownTotal = job.stage === 'fetch' && !!size && !field(execution?.total_bytes);
  const locate = fileId && !direct && (!transfer || (done && own));

  const isFetchingLive = status === 'running' && job.stage === 'fetch' && !!execution;
  const isStoringLive = status === 'running' && job.stage === 'store' && !!execution;
  const dlSpeed = isFetchingLive ? formatSpeedMetric(execution?.download_speed_bps, locale) : null;
  const liveSeeders =
    isFetchingLive && typeof execution?.num_seeders === 'number' ? execution.num_seeders : null;
  const liveConns =
    isFetchingLive && typeof execution?.connections === 'number' ? execution.connections : null;
  const liveCurrentFile = isStoringLive ? field(execution?.current_file) : '';
  const liveImportSpeed = isStoringLive
    ? formatSpeedMetric(execution?.import_speed_bps, locale)
    : null;
  const liveTotalFiles =
    isStoringLive && typeof execution?.total_files === 'number' ? execution.total_files : null;
  const liveSavedCount =
    isStoringLive && typeof execution?.saved_count === 'number' ? execution.saved_count : 0;
  const hasLivePills =
    dlSpeed !== null ||
    liveSeeders !== null ||
    liveConns !== null ||
    Boolean(liveCurrentFile) ||
    liveImportSpeed !== null ||
    liveTotalFiles !== null;

  const action = async (kind: Action) => {
    setPending(kind);
    try {
      await onAction(job, kind);
    } finally {
      setPending(undefined);
    }
  };

  const remove = async () => {
    setPending('delete');
    try {
      await onDelete(job);
    } finally {
      setPending(undefined);
    }
  };

  const handleCardClick = (event: MouseEvent<HTMLElement>) => {
    const target = event.target as HTMLElement | null;
    if (target?.closest('button, a, input, label, select, textarea, summary')) return;
    if (window.getSelection()?.toString()) return;
    onOpenDetail(job);
  };

  return (
    <article
      className="mp-task mp-task-clickable"
      data-status={status}
      data-job-kind={job.kind}
      data-job-stage={job.stage}
      data-job-id={job.id}
      data-selected={selected ? 'true' : undefined}
      aria-busy={!!pending}
      onClick={handleCardClick}
    >
      <header className="mp-task-heading">
        <label className="mp-task-select">
          <input
            type="checkbox"
            className="md-checkbox"
            data-task-select={job.id}
            checked={selected}
            disabled={!selectable || locked}
            aria-label={
              selectable
                ? (en ? 'Select ' : '选择 ') + (name || title)
                : (en ? 'Not selectable: ' : '不可选择：') + (name || title)
            }
            onChange={(event) => onSelect(job, event.target.checked)}
          />
        </label>
        <span className={`mp-pill ${meta.cls}`}>
          {done && transfer ? transfer.stage : en ? meta.en : meta.zh}
        </span>
        <h3 className="select-text font-semibold md-text" title={name || title}>
          {name && !offline ? title + (en ? ': ' : '：') : ''}
          {name || title}
        </h3>
      </header>
      {transfer && (
        <div className="mp-task-details tabular-nums">
          {!done && transfer.stage && <span className="font-medium md-text">{transfer.stage}</span>}
          {transfer.files && <span>{transfer.files}</span>}
          {transfer.size && <span title={transfer.exact}>{transfer.size}</span>}
        </div>
      )}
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
      {hasLivePills && (
        <div className="mp-task-live tabular-nums" data-task-live={job.id}>
          {dlSpeed !== null && (
            <span className="mp-task-live-pill mp-status-info">
              <Icon name="download" />
              {dlSpeed}
            </span>
          )}
          {liveSeeders !== null && (
            <span className="mp-task-live-pill">
              {en ? `Seeders ${liveSeeders}` : `做种 ${liveSeeders}`}
            </span>
          )}
          {liveConns !== null && (
            <span className="mp-task-live-pill">
              {en ? `Peers ${liveConns}` : `连接 ${liveConns}`}
            </span>
          )}
          {liveCurrentFile && (
            <span className="mp-task-live-pill mp-task-live-file" title={liveCurrentFile}>
              {en ? `Saving ${liveCurrentFile}` : `正在转存 ${liveCurrentFile}`}
            </span>
          )}
          {liveImportSpeed !== null && (
            <span className="mp-task-live-pill mp-status-info">
              <Icon name="upload" />
              {liveImportSpeed}
            </span>
          )}
          {liveTotalFiles !== null && (
            <span className="mp-task-live-pill mp-status-success">
              {en
                ? `Saved ${liveSavedCount} / ${liveTotalFiles} files`
                : `已转存 ${liveSavedCount} / ${liveTotalFiles} 个文件`}
            </span>
          )}
        </div>
      )}
      {failure && (
        <div className="mp-task-error select-text">
          <Icon name="alert-circle" />
          {failure}
        </div>
      )}
      {!done && (transfer ? active || paused : status !== 'queued' && progress > 0) && (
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
        {offline || transfer ? (
          job.attempt > 1 && <span>{en ? `Runs: ${job.attempt}` : `执行 ${job.attempt} 次`}</span>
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
      <div className="mp-task-actions">
        <button
          type="button"
          className="mp-text"
          data-detail-job={job.id}
          disabled={!!pending || locked}
          onClick={() => onOpenDetail(job)}
        >
          <Icon name="activity" />
          {en ? 'Details' : '详情'}
        </button>
        {locate && (
          <button
            type="button"
            className="mp-tonal"
            data-locate-job={job.id}
            disabled={!!pending || locked}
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
        {support.pause && (
          <button
            type="button"
            className="mp-tonal"
            data-pause-job={job.id}
            disabled={!!pending || locked}
            onClick={() => void action('pause')}
          >
            {pending === 'pause' ? (en ? 'Pausing…' : '暂停中…') : en ? 'Pause' : '暂停'}
          </button>
        )}
        {support.retry && (
          <button
            type="button"
            className="mp-button"
            data-retry-job={job.id}
            disabled={!!pending || locked}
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
        {support.cancel && (
          <button
            type="button"
            className="mp-text"
            data-cancel-job={job.id}
            disabled={!!pending || locked}
            onClick={() => void action('cancel')}
          >
            {pending === 'cancel' ? (en ? 'Canceling…' : '取消中…') : en ? 'Cancel' : '取消'}
          </button>
        )}
        {support.delete && (
          <button
            type="button"
            className="mp-text mp-task-delete-btn"
            data-delete-job={job.id}
            disabled={!!pending || locked}
            aria-label={en ? 'Delete task' : '删除任务'}
            title={en ? 'Delete' : '删除'}
            onClick={() => void remove()}
          >
            <Icon name="trash-2" />
            {pending === 'delete' ? (en ? 'Deleting…' : '删除中…') : en ? 'Delete' : '删除'}
          </button>
        )}
      </div>
    </article>
  );
});

type Query = { filter: JobFilter; page: number };
type PageResult = { query: Query; version: number; data?: JobPage; error?: unknown };

function TaskHistory() {
  const { state, set, jobFeed, patch, openModal, toast } = useApp();
  const { taskFilter, backendJobs } = state;
  const owner = state.user.id ?? '';
  const role = state.user.role;
  const en = isNonChineseLocale(state.locale);
  const disconnected = state.jobsDisconnected;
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
  const lastHistory = useKeepPrevious(history, owner);
  const activeHistory = history ?? lastHistory;
  const refreshing = result?.query !== query || result.version !== version;
  const error = !refreshing && result?.error ? formatError(state.locale, result.error) : '';
  const currentPage = useRef(1);
  const totalJobs = useRef<number | undefined>(undefined);
  const latest = useRef(new Map<string, JobDTO>());
  const timer = useRef<number | undefined>(undefined);
  const [selected, setSelected] = useState<Map<string, JobDTO>>(() => new Map());
  const [bulkBusy, setBulkBusy] = useState<{
    action: TaskBulkAction;
    done: number;
    total: number;
  }>();
  const [failures, setFailures] = useState<TaskBulkFailure[]>([]);
  const [retryingId, setRetryingId] = useState<string>();
  const [detailTarget, setDetailTarget] = useState<{ id: string; snapshot: JobDTO } | null>(null);
  const [, bumpDetail] = useReducer((n: number) => n + 1, 0);
  const detailIdRef = useRef<string | null>(null);
  const alive = useRef(true);
  const busyRef = useRef(false);
  useEffect(() => {
    detailIdRef.current = detailTarget?.id ?? null;
  }, [detailTarget]);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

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
        let counts = data.counts;
        const items = data.items.map((job) => {
          const live = latest.current.get(job.id);
          if (live && newer(live, job)) {
            if (initial && group(live.status) !== group(job.status)) scheduleRefresh();
            counts = moveJobCount(counts, job, live);
            return live;
          }
          latest.current.set(job.id, job);
          return job;
        });
        jobFeed.merge(items);
        setResult({ query, version, data: { ...data, counts, items } });
        setSelected((prev) => syncTaskSelection(prev, items, owner, role));
        totalJobs.current = data.counts.all;
        set('jobCounts', counts);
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
  }, [query, version, set, scheduleRefresh, jobFeed, state.jobsReconnect, owner, role]);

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
      if (changes.size) {
        setSelected((prev) => syncTaskSelection(prev, [...changes.values()], owner, role));
        if (detailIdRef.current && changes.has(detailIdRef.current)) {
          const live = changes.get(detailIdRef.current)!;
          setDetailTarget((prev) =>
            prev && prev.id === live.id ? { id: live.id, snapshot: live } : prev,
          );
          bumpDetail();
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
        let counts = prev.data.counts;
        const items = prev.data.items.map((item) => {
          const next = changes.get(item.id);
          if (!next) return item;
          counts = moveJobCount(counts, item, next);
          return next;
        });
        return { ...prev, data: { ...prev.data, counts, items } };
      });
    },
    [set, scheduleRefresh, owner, role],
  );

  useEffect(() => {
    const unsubscribe = jobFeed.listen(receive);
    return () => {
      unsubscribe();
      window.clearTimeout(timer.current);
      timer.current = undefined;
    };
  }, [jobFeed, receive]);

  const onAction = useJobAction(scheduleRefresh);
  const refreshLabel = refreshing ? (en ? 'Refreshing…' : '刷新中…') : en ? 'Refresh' : '刷新';
  const counts = activeHistory?.counts ?? state.jobCounts;
  const pageItems = activeHistory
    ? activeHistory === history
      ? taskFilter === 'all'
        ? activeHistory.items
        : activeHistory.items.filter((job) => group(job.status) === taskFilter)
      : activeHistory.items
    : [];
  const pageSelectable = pageItems.filter((job) => taskBulkSelectable(job, owner, role));
  const pageSelected = pageSelectable.filter((job) => selected.has(job.id)).length;
  const selectedJobs = Array.from(selected.values()).flatMap((item) => {
    const live = latest.current.get(item.id);
    const job = live && newer(live, item) ? live : item;
    return taskBulkSelectable(job, owner, role) ? [job] : [];
  });
  const actionCounts: Record<TaskBulkAction, number> = {
    pause: 0,
    retry: 0,
    cancel: 0,
    delete: 0,
  };
  for (const job of selectedJobs) {
    const support = taskBulkSupport(job, owner, role);
    if (support.pause) actionCounts.pause++;
    if (support.retry) actionCounts.retry++;
    if (support.cancel) actionCounts.cancel++;
    if (support.delete) actionCounts.delete++;
  }

  const removeJobsLocally = useCallback(
    (deletedJobs: JobDTO[]) => {
      if (!deletedJobs.length) return;
      const idSet = new Set(deletedJobs.map((j) => j.id));
      for (const job of deletedJobs) {
        latest.current.delete(job.id);
      }
      setDetailTarget((prev) => (prev && idSet.has(prev.id) ? null : prev));
      setSelected((prev) => {
        let next: Map<string, JobDTO> | undefined;
        for (const id of idSet) {
          if ((next ?? prev).has(id)) {
            next ??= new Map(prev);
            next.delete(id);
          }
        }
        return next ?? prev;
      });
      set('backendJobs', (items) => items.filter((item) => !idSet.has(item.id)));
      setResult((prev) => {
        if (!prev?.data) return prev;
        const removedOnPage = prev.data.items.filter((item) => idSet.has(item.id));
        const items = prev.data.items.filter((item) => !idSet.has(item.id));
        const counts = { ...prev.data.counts };
        for (const job of deletedJobs) {
          const g = group(job.status);
          counts.all = Math.max(0, counts.all - 1);
          counts[g] = Math.max(0, counts[g] - 1);
        }
        const total = Math.max(0, prev.data.total - removedOnPage.length);
        set('jobCounts', counts);
        return { ...prev, data: { ...prev.data, items, counts, total } };
      });
      scheduleRefresh();
    },
    [set, scheduleRefresh],
  );

  const handleDeleteJob = useCallback(
    async (job: JobDTO) => {
      if (!alive.current) return;
      try {
        await api.jobs.delete(job.id);
        if (!alive.current || !jobFeed.current()) return;
        removeJobsLocally([job]);
        toast(en ? 'Task deleted' : '已删除任务', 'success');
      } catch (err) {
        if (!alive.current || !jobFeed.current()) return;
        toast(formatError(state.locale, err), 'error');
      }
    },
    [en, jobFeed, removeJobsLocally, state.locale, toast],
  );

  const handleOpenDetail = useCallback((job: JobDTO) => {
    setDetailTarget({ id: job.id, snapshot: job });
  }, []);

  const toggleSelect = useCallback(
    (job: JobDTO, checked: boolean) => {
      setSelected((prev) => {
        if (busyRef.current) return prev;
        if (checked && taskBulkSelectable(job, owner, role)) {
          const next = new Map(prev);
          next.set(job.id, job);
          return next;
        }
        if (!prev.has(job.id)) return prev;
        const next = new Map(prev);
        next.delete(job.id);
        return next;
      });
    },
    [owner, role],
  );

  const selectPage = (checked: boolean) => {
    if (busyRef.current) return;
    setSelected((prev) => {
      const next = new Map(prev);
      for (const job of pageSelectable) {
        if (checked) next.set(job.id, job);
        else next.delete(job.id);
      }
      return next;
    });
  };

  const clearSelection = () => {
    if (busyRef.current) return;
    setSelected(new Map());
    setFailures([]);
  };

  const runBulk = async (action: TaskBulkAction, targets: JobDTO[]) => {
    if (!targets.length || busyRef.current || !alive.current) return;
    busyRef.current = true;
    const total = targets.length;
    let done = 0;
    setBulkBusy({ action, done, total });
    setFailures([]);
    type BulkResult =
      { job: JobDTO; ok: true; updated?: JobDTO } | { job: JobDTO; ok: false; error: unknown };
    const results: BulkResult[] = new Array(total);
    try {
      let cursor = 0;
      const worker = async () => {
        while (true) {
          const index = cursor++;
          if (index >= total) return;
          const job = targets[index];
          try {
            const updated = await sendTaskBulkAction(job.id, action);
            results[index] = { job, ok: true, updated: updated ?? undefined };
          } catch (error) {
            results[index] = { job, ok: false, error };
          }
          done++;
          if (alive.current && jobFeed.current()) setBulkBusy({ action, done, total });
        }
      };
      await Promise.all(Array.from({ length: Math.min(4, total) }, () => worker()));
      if (!alive.current || !jobFeed.current()) return;
      const succeeded = results.filter(
        (result): result is { job: JobDTO; ok: true; updated?: JobDTO } => result.ok,
      );
      const failed: TaskBulkFailure[] = results
        .filter((result): result is { job: JobDTO; ok: false; error: unknown } => !result.ok)
        .map((result) => ({ job: result.job, action, error: result.error }));
      if (succeeded.length) {
        if (action === 'delete') {
          removeJobsLocally(succeeded.map((r) => r.job));
        } else {
          const updatedList = succeeded
            .map((r) => r.updated)
            .filter((item): item is JobDTO => Boolean(item));
          if (updatedList.length) jobFeed.receive(updatedList, false, true);
          setSelected((prev) => {
            let next: Map<string, JobDTO> | undefined;
            for (const result of succeeded) {
              const current = next ?? prev;
              if (!current.has(result.job.id)) continue;
              next ??= new Map(prev);
              next.delete(result.job.id);
            }
            return next ?? prev;
          });
        }
      }
      setFailures(failed);
      if (!failed.length) {
        toast(
          taskBulkSuccessMessage(
            action,
            succeeded.map((result) => result.job),
            en,
          ),
          'success',
        );
      } else if (succeeded.length) {
        toast(
          en
            ? `${succeeded.length} done, ${failed.length} failed`
            : `已处理 ${succeeded.length} 个，${failed.length} 个失败`,
          'error',
        );
      } else {
        toast(
          en
            ? `${failed.length} ${failed.length === 1 ? 'task' : 'tasks'} failed`
            : `${failed.length} 个任务失败`,
          'error',
        );
      }
    } finally {
      busyRef.current = false;
      if (alive.current) setBulkBusy(undefined);
    }
  };

  const handleBulkAction = (action: TaskBulkAction) => {
    if (busyRef.current || !alive.current) return;
    const targets = selectedJobs.filter((job) => taskBulkSupport(job, owner, role)[action]);
    if (!targets.length) return;
    if (action === 'retry') {
      void runBulk(action, targets);
      return;
    }
    openModal(
      <TaskBulkConfirm
        action={action}
        count={targets.length}
        owner={owner}
        onConfirm={() => runBulk(action, targets)}
      />,
    );
  };

  const retryFailure = async (failure: TaskBulkFailure) => {
    if (retryingId || busyRef.current || !alive.current) return;
    setRetryingId(failure.job.id);
    try {
      const updated = await sendTaskBulkAction(failure.job.id, failure.action);
      if (!alive.current || !jobFeed.current()) return;
      if (failure.action === 'delete') {
        removeJobsLocally([failure.job]);
      } else if (updated) {
        jobFeed.receive([updated], false, true);
        setSelected((prev) => {
          if (!prev.has(failure.job.id)) return prev;
          const next = new Map(prev);
          next.delete(failure.job.id);
          return next;
        });
      }
      setFailures((prev) => {
        const next = prev.filter((item) => item.job.id !== failure.job.id);
        return next.length === prev.length ? prev : next;
      });
      toast(taskSingleSuccessMessage(failure.action, failure.job, en), 'success');
    } catch (error) {
      if (!alive.current || !jobFeed.current()) return;
      setFailures((prev) =>
        prev.map((item) => (item.job.id === failure.job.id ? { ...item, error } : item)),
      );
    } finally {
      if (alive.current) setRetryingId(undefined);
    }
  };
  if (!activeHistory) {
    if (error) {
      return <CollectionError centered error={error} retry={refresh} />;
    }
    const taskSkeletonColumns: TableSkeletonColumn[] = en
      ? [
          { kind: 'check', width: '44px' },
          { label: 'Task', kind: 'avatar-text' },
          { label: 'Progress', kind: 'progress', width: '180px' },
          { label: 'Updated', kind: 'text', width: '150px' },
          { label: 'Actions', kind: 'actions', width: '96px', align: 'right' },
        ]
      : [
          { kind: 'check', width: '44px' },
          { label: '任务名称', kind: 'avatar-text' },
          { label: '状态 / 进度', kind: 'progress', width: '180px' },
          { label: '更新时间', kind: 'text', width: '150px' },
          { label: '操作', kind: 'actions', width: '96px', align: 'right' },
        ];
    return (
      <div className="mp-tasks">
        <TableSkeleton variant="workspace" toolbar rows={8} columns={taskSkeletonColumns} />
      </div>
    );
  }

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
        {state.features.offline_enabled && (
          <button
            id="tasks-transfer-btn"
            type="button"
            aria-label={messages[state.locale].topbar.transfers}
            aria-pressed={state.transferForceVisible && !state.transferMinimized}
            className="md-btn-text flex h-10 w-10 shrink-0 items-center justify-center sm:!hidden"
            onClick={() =>
              patch({
                transferForceVisible: !state.transferForceVisible || state.transferMinimized,
                transferMinimized: false,
              })
            }
          >
            <Icon name="arrow-up-down" className="h-4 w-4" />
          </button>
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
      <div
        aria-busy={!history}
        className={
          !history
            ? 'pointer-events-none opacity-60 transition-opacity duration-200 ease-out motion-reduce:transition-none'
            : undefined
        }
      >
        {activeHistory.counts.all === 0 ? (
          <div className="mp-empty">{en ? 'No tasks yet' : '暂无任务'}</div>
        ) : (
          <>
            {(activeHistory.total > 0 || selectedJobs.length > 0) && (
              <TaskBulkBar
                en={en}
                pageSelectable={pageSelectable.length}
                pageSelected={pageSelected}
                selectedCount={selectedJobs.length}
                counts={actionCounts}
                busy={bulkBusy}
                onSelectPage={selectPage}
                onAction={handleBulkAction}
                onClear={clearSelection}
              />
            )}
            {failures.length > 0 && (
              <TaskBulkFailures
                locale={state.locale}
                failures={failures}
                retryingId={retryingId}
                busy={!!bulkBusy}
                onRetry={(failure) => void retryFailure(failure)}
                onDismiss={() => setFailures([])}
              />
            )}
            {activeHistory.total === 0 ? (
              <div className="mp-empty">
                <div>{en ? 'No matching tasks' : '没有匹配的任务'}</div>
                <button
                  type="button"
                  onClick={() => set('taskFilter', 'all')}
                  className="mp-tonal mt-3"
                >
                  {en ? 'Clear filter' : '清除筛选'}
                </button>
              </div>
            ) : (
              <>
                {pageItems.map((job) => (
                  <TaskRow
                    key={job.id}
                    job={job}
                    locale={state.locale}
                    en={en}
                    owner={owner}
                    role={role}
                    selected={selected.has(job.id)}
                    selectable={taskBulkSelectable(job, owner, role)}
                    locked={!!bulkBusy}
                    onSelect={toggleSelect}
                    onAction={onAction}
                    onDelete={handleDeleteJob}
                    onOpenDetail={handleOpenDetail}
                  />
                ))}
                <Pagination
                  page={activeHistory.page}
                  pages={activeHistory.total_pages}
                  total={activeHistory.total}
                  disabled={refreshing}
                  onChange={(page) => setQuery({ ...query, page })}
                />
              </>
            )}
          </>
        )}
      </div>
      {detailTarget &&
        (() => {
          const liveJob =
            pageItems.find((item) => item.id === detailTarget.id) ??
            latest.current.get(detailTarget.id) ??
            backendJobs.find((item) => item.id === detailTarget.id) ??
            detailTarget.snapshot;
          const offline = liveJob.kind === 'offline_download';
          const done = liveJob.status === 'succeeded';
          const fileId = field(liveJob.result?.node_id);
          const mode = liveJob.result?.mode ?? liveJob.payload?.mode;
          const direct =
            offline &&
            (mode === 'node' || (!mode && done && !fileId && liveJob.payload?.source !== 'http'));
          const waiting =
            liveJob.status === 'queued' ||
            ['queued', 'running', 'parse'].includes(liveJob.stage) ||
            (liveJob.status === 'canceled' && !liveJob.progress);
          const execution = waiting ? undefined : liveJob.result;
          const transfer = transferInfo(liveJob, en);
          return (
            <TaskDetailModal
              job={liveJob}
              owner={owner}
              role={role}
              locale={state.locale}
              en={en}
              executorLabel={offline ? executionLabel(liveJob, execution, en) : ''}
              destinationLabel={
                offline ? destination(direct, done, liveJob.result?.saved_count, en) : ''
              }
              failureMessage={transfer?.failure ?? failureReason(liveJob, en)}
              locked={!!bulkBusy}
              onClose={() => setDetailTarget(null)}
              onAction={onAction}
              onDelete={handleDeleteJob}
            />
          );
        })()}
    </div>
  );
}

export default function TasksPage() {
  const { state } = useApp();
  return <TaskHistory key={state.user.id} />;
}
