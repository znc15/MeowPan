import { cancelArchive, downloadArchive } from '../../features/download';
import {
  cancelDownloads,
  dismissDownloads,
  pauseDownloads,
  resumeDownloads,
  retryDownloads,
} from '../../features/fileDownload';
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import {
  ChevronLeft,
  Download,
  Folder,
  Pause,
  Play,
  RotateCcw,
  Search,
  Trash2,
  X,
  type LucideIcon,
} from 'lucide-react';
import { Icon } from '../ui/Icon';
import Pagination, { usePagination } from '../ui/Pagination';
import { useApp } from '../../lib/store';
import { formatBytes } from '../../lib/format';
import { pickLocale } from '../../lib/appearance';
import { messages } from '../../lib/i18n';
import type { JobDTO } from '../../lib/api';
import { useJobAction } from '../../lib/useJobAction';
import UploadConflictAction from '../../features/UploadConflictAction';
import TransferJobRow from './TransferJobRow';
import TransferDetails from './TransferDetails';
import TransferGroupCard from './TransferGroupCard';
import { groupTransfers, type TransferGroup } from './transferGroups';
import type { Transfer } from '../../lib/types';
import {
  cancelOrphanUploads,
  cancelUpload,
  dismissTransfer,
  dismissUploads,
  pauseUploads,
  resumeUploads,
  retryUpload,
  retryUploads,
  watchUploadConnection,
} from '../../features/upload';
import './transfer-widget.css';
import './transfer-pagination.css';

const zh = {
  status: {
    queued: '排队中',
    uploading: '上传中',
    downloading: '下载中',
    completing: '正在同步至存储...',
    paused: '已暂停',
    waiting: '等待网络',
    canceling: '正在取消',
    done: '完成',
    failed: '失败',
    canceled: '已取消',
  } satisfies Record<Transfer['status'], string>,
  active: '正在传输',
  done: '传输完成',
  expand: '展开传输队列',
  collapse: '折叠传输队列',
  clear: '取消并清空传输队列',
  close: '关闭传输队列',
  cancelAll: '取消全部',
  empty: '暂无传输任务',
  autoResume: '联网后自动续传',
  autoCancel: '联网后取消上传',
  autoCancelDownload: '联网后取消下载',
  cancel: '取消上传',
  cancelDownload: '取消下载',
  pause: '暂停上传',
  pauseDownload: '暂停下载',
  pauseAll: '全部暂停',
  resumeAll: '全部继续',
  retryFailed: '重试失败项',
  clearDone: '清除已完成',
  retryCancel: '重试取消',
  retry: '重试上传',
  retryDownload: '重试下载',
  resume: '继续上传',
  resumeDownload: '继续下载',
  nameConflict: '重名',
  viewLabel: '切换传输视图',
  byBatch: '按批次',
  byFile: '按文件',
  groupBack: '返回批次列表',
  remove: '移除传输项',
  usage: '查看用量',
  filterLabel: '筛选传输任务',
  search: '搜索文件名或路径',
  clearSearch: '清除搜索',
  noMatch: '没有匹配的传输任务',
  clearFilters: '清除筛选条件',
  mixed: {
    pauseAll: '暂停全部传输',
    resumeAll: '继续全部传输',
    retryFailed: '重试失败传输',
    pauseResults: '暂停匹配的传输',
    resumeResults: '继续匹配的传输',
    retryResults: '重试匹配的失败传输',
    cancelAll: '取消全部上传和下载',
    cancelResults: '取消匹配的上传和下载',
  },
  pauseResults: '暂停匹配项',
  resumeResults: '继续匹配项',
  retryResults: '重试失败匹配项',
  clearDoneResults: '清除已完成匹配项',
  cancelResults: '取消匹配项',
  filters: {
    all: '全部',
    active: '进行中',
    paused: '暂停/等待',
    failed: '失败',
    ended: '已结束',
  },
};
const en: typeof zh = {
  status: {
    queued: 'Queued',
    uploading: 'Uploading',
    downloading: 'Downloading',
    completing: 'Syncing to storage...',
    paused: 'Paused',
    waiting: 'Offline',
    canceling: 'Canceling',
    done: 'Done',
    failed: 'Failed',
    canceled: 'Canceled',
  },
  active: 'Transferring',
  done: 'Completed',
  expand: 'Expand transfer queue',
  collapse: 'Collapse transfer queue',
  clear: 'Cancel and clear all transfers',
  close: 'Close transfer queue',
  cancelAll: 'Cancel all',
  empty: 'No transfers in the queue',
  autoResume: 'Resumes when online',
  autoCancel: 'Cancels when online',
  autoCancelDownload: 'Cancels download when online',
  cancel: 'Cancel upload',
  cancelDownload: 'Cancel download',
  pause: 'Pause upload',
  pauseDownload: 'Pause download',
  pauseAll: 'Pause all',
  resumeAll: 'Resume all',
  retryFailed: 'Retry failed',
  clearDone: 'Clear completed',
  retryCancel: 'Retry cancellation',
  retry: 'Retry upload',
  retryDownload: 'Retry download',
  resume: 'Resume upload',
  resumeDownload: 'Resume download',
  nameConflict: 'Name conflict',
  viewLabel: 'Switch transfer view',
  byBatch: 'By batch',
  byFile: 'By file',
  groupBack: 'Back to batches',
  remove: 'Remove transfer',
  usage: 'View usage',
  filterLabel: 'Filter transfers',
  search: 'Search name or path',
  clearSearch: 'Clear search',
  noMatch: 'No matching transfers',
  clearFilters: 'Clear filters',
  mixed: {
    pauseAll: 'Pause all transfers',
    resumeAll: 'Resume all transfers',
    retryFailed: 'Retry failed transfers',
    pauseResults: 'Pause matching transfers',
    resumeResults: 'Resume matching transfers',
    retryResults: 'Retry failed matching transfers',
    cancelAll: 'Cancel uploads and downloads',
    cancelResults: 'Cancel matching uploads and downloads',
  },
  pauseResults: 'Pause matches',
  resumeResults: 'Resume matches',
  retryResults: 'Retry failed matches',
  clearDoneResults: 'Clear completed matches',
  cancelResults: 'Cancel matches',
  filters: {
    all: 'All',
    active: 'Active',
    paused: 'On hold',
    failed: 'Failed',
    ended: 'Finished',
  },
};

function formatSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  return formatBytes(bytes);
}

function remainingTime(bytes: number, speed: number, english: boolean) {
  const seconds = Math.ceil(bytes / speed);
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  const duration = [
    hours && hours + (english ? 'h' : '小时'),
    minutes && minutes + (english ? 'm' : '分'),
    !hours && seconds % 60 && (seconds % 60) + (english ? 's' : '秒'),
  ]
    .filter(Boolean)
    .join(english ? ' ' : '');
  return english ? duration + ' left' : '剩余 ' + duration;
}

function canPause(t: Transfer) {
  if (t.cancelPending) return false;
  if (t.downloadId)
    return t.status === 'queued' || t.status === 'downloading' || t.status === 'waiting';
  return t.status === 'queued' || t.status === 'uploading' || t.status === 'waiting';
}

type QueueFilter = 'all' | 'active' | 'paused' | 'failed' | 'ended';

const queueFilters: QueueFilter[] = ['all', 'active', 'paused', 'failed', 'ended'];

function isJobItem(item: Transfer | JobDTO): item is JobDTO {
  return 'kind' in item;
}

function queueBucket(item: Transfer | JobDTO): Exclude<QueueFilter, 'all'> {
  if (item.status === 'failed') return 'failed';
  if (item.status === 'paused' || item.status === 'waiting') return 'paused';
  if (item.status === 'done' || item.status === 'succeeded' || item.status === 'canceled')
    return 'ended';
  return 'active';
}

function itemName(item: Transfer | JobDTO): string {
  if (!isJobItem(item)) return item.name;
  const raw = (item.status === 'succeeded' && item.result?.display_name) || item.payload?.name;
  return typeof raw === 'string' ? raw : '';
}

// Keep the full relative path as DOM text (directory before file name) while showing the file name first.
function splitTransferName(name: string) {
  const split = name.lastIndexOf('/') + 1;
  return { base: name.slice(split), dir: name.slice(0, split) };
}

function queueSummary(transfers: Transfer[], jobs: JobDTO[], labels: typeof zh, queue: string) {
  const pausable: string[] = [];
  const paused: string[] = [];
  const failed: string[] = [];
  let active = 0;
  let done = 0;
  let canceled = 0;
  let archiveFailures = 0;
  let expiredFailures = 0;
  let conflicts = 0;
  for (const t of transfers) {
    if (canPause(t)) pausable.push(t.id);
    if (t.status === 'paused') paused.push(t.id);
    else if (t.status === 'failed') {
      if (t.archiveIds) archiveFailures++;
      else if (t.conflict) conflicts++;
      else if (t.downloadExpired) expiredFailures++;
      else failed.push(t.id);
    } else if (t.status === 'done') done++;
    else if (t.status === 'canceled') canceled++;
    else if (
      t.status === 'queued' ||
      t.status === 'uploading' ||
      t.status === 'downloading' ||
      t.status === 'completing'
    )
      active++;
  }
  let serverPaused = 0;
  let serverFailed = 0;
  for (const job of jobs) {
    if (job.status === 'paused') serverPaused++;
    else if (job.status === 'failed') serverFailed++;
    else if (job.status === 'succeeded') done++;
    else if (job.status === 'canceled') canceled++;
    else active++;
  }
  const total = transfers.length + jobs.length;
  const pending = total - done - canceled;
  let title = queue;
  if (active) title = labels.active;
  else if (pending) {
    if (failed.length + archiveFailures + expiredFailures + serverFailed + conflicts === pending)
      title =
        conflicts && !failed.length && !archiveFailures && !expiredFailures && !serverFailed
          ? labels.nameConflict
          : labels.status.failed;
    else if (paused.length + serverPaused === pending) title = labels.status.paused;
    else if (pausable.length === pending) title = labels.status.waiting;
  } else if (done && done === total) title = labels.done;
  const count = active || (title === queue ? total : pending || done);
  return { pausable, paused, failed, hasDone: done > 0, pending: pending > 0, title, count };
}

function LiveRate({
  rate,
  remaining,
  english,
}: {
  rate: NonNullable<Transfer['rate']>;
  remaining: number;
  english: boolean;
}) {
  const speed = rate.speedBps;
  if (speed <= 0) return null;
  return (
    <span className="flex gap-3 whitespace-nowrap">
      <span>{formatSize(speed)}/s</span>
      {remaining > 0 ? <span>{remainingTime(remaining, speed, english)}</span> : null}
    </span>
  );
}

const errors: Record<string, string> = {
  NETWORK: 'Connection lost. Retry the upload.',
  CANCEL_FAILED: 'Cancellation failed. Try again.',
  QUOTA_EXCEEDED: 'Not enough storage space.',
  NAME_CONFLICT: 'An item with this name already exists.',
  SESSION_EXPIRED: 'Session expired. Sign in again.',
  STORAGE_UNAVAILABLE: 'Storage unavailable. Try again later.',
  RATE_LIMITED: 'Too many requests. Try again later.',
};

const downloadErrors: Record<string, string> = {
  ...errors,
  NETWORK: 'Connection lost. Retry the download.',
};

function Action({
  label,
  name,
  icon: Glyph,
  onClick,
  downloadAction,
}: {
  label: string;
  name: string;
  icon: LucideIcon;
  onClick: () => void;
  downloadAction?: 'pause' | 'resume' | 'retry' | 'cancel' | 'dismiss';
}) {
  return (
    <button
      type="button"
      className="mp-transfer-action md-btn-text"
      aria-label={label + ' ' + name}
      title={label}
      data-download-action={downloadAction}
      onClick={onClick}
    >
      <Glyph size={17} aria-hidden="true" />
    </button>
  );
}

// Preserve queue order through progress updates while putting new arrivals from either queue first.
function useQueueOrder(transfers: Transfer[], jobs: JobDTO[]) {
  const [ids, setIds] = useState<string[]>([]);
  const all = useMemo(() => {
    const items = new Map<string, Transfer | JobDTO>();
    for (const t of transfers) items.set(t.id, t);
    for (const job of jobs) items.set(job.id, job);
    return items;
  }, [transfers, jobs]);
  const order = useMemo(() => {
    const known = new Set(ids);
    const added = [...all.keys()].filter((id) => !known.has(id));
    return added.length || ids.length !== all.size
      ? [...added, ...ids.filter((id) => all.has(id))]
      : ids;
  }, [all, ids]);
  if (order !== ids) setIds(order);
  return useMemo(() => order.map((id) => all.get(id)!), [all, order]);
}

type QueueEntry = TransferGroup | Transfer | JobDTO;

export default function TransferWidget() {
  const { state, set, goNav, jobFeed } = useApp();
  const jobs = useSyncExternalStore(jobFeed.subscribe, jobFeed.queue);
  const jobAction = useJobAction();
  const hasJobs = jobs.length > 0;
  const ordered = useQueueOrder(state.transfers, jobs);
  const transfersById = useMemo(
    () => new Map(state.transfers.map((t) => [t.id, t])),
    [state.transfers],
  );
  const [filter, setFilter] = useState<QueueFilter>('all');
  const [query, setQuery] = useState('');
  const [view, setView] = useState<'auto' | 'groups' | 'files'>('auto');
  const [activeGroupId, setActiveGroupId] = useState<string | null>(null);
  const transferGroups = useMemo(
    () => groupTransfers(state.transfers, activeGroupId),
    [state.transfers, activeGroupId],
  );
  const activeGroup = activeGroupId
    ? transferGroups.find((g) => g.batchId === activeGroupId)
    : undefined;
  const inGroup = !!activeGroup;
  const groupable = transferGroups.length > 0;
  if (!ordered.length || (activeGroupId && !activeGroup)) {
    if (filter !== 'all') setFilter('all');
    if (query) setQuery('');
    if (!ordered.length && view !== 'auto') setView('auto');
    if (activeGroupId) setActiveGroupId(null);
  }
  const normalizedQuery = query.trim().toLowerCase();
  const scoped = filter !== 'all' || normalizedQuery.length > 0;
  const prevIdsRef = useRef<Set<string>>(new Set());
  useEffect(watchUploadConnection, []);
  const dismiss = (t: Transfer) =>
    t.archiveIds
      ? cancelArchive(t.id, set, true)
      : t.downloadId
        ? dismissDownloads([t.id], set)
        : dismissTransfer(t.id);

  // A detail view and a filtered list share one scope for rows, counters and actions.
  const source = activeGroup?.items ?? ordered;
  const { counts, matched, visibleTransfers, visibleJobs } = useMemo(() => {
    const counts: Record<QueueFilter, number> = {
      all: 0,
      active: 0,
      paused: 0,
      failed: 0,
      ended: 0,
    };
    const matches: (Transfer | JobDTO)[] = [];
    const uploads: Transfer[] = [];
    const serverJobs: JobDTO[] = [];
    for (const item of source) {
      if (normalizedQuery && !itemName(item).toLowerCase().includes(normalizedQuery)) continue;
      const bucket = queueBucket(item);
      counts.all++;
      counts[bucket]++;
      if (!scoped || (filter !== 'all' && filter !== bucket)) continue;
      matches.push(item);
      if (isJobItem(item)) serverJobs.push(item);
      else uploads.push(item);
    }
    return {
      counts,
      matched: scoped ? matches : source,
      visibleTransfers: scoped ? uploads : (activeGroup?.items ?? state.transfers),
      visibleJobs: scoped ? serverJobs : activeGroup ? [] : jobs,
    };
  }, [source, filter, normalizedQuery, scoped, activeGroup, state.transfers, jobs]);

  const grouped =
    view === 'groups' || (view === 'auto' && transferGroups.some((group) => group.folderLike));
  const mode = inGroup ? 'detail' : scoped ? 'scoped' : groupable && grouped ? 'groups' : 'flat';
  const pagedItems = useMemo<QueueEntry[]>(() => {
    if (mode !== 'groups') return matched;
    const groups = new Map(transferGroups.map((group) => [group.batchId, group]));
    const seen = new Set<string>();
    const entries: QueueEntry[] = [];
    for (const item of matched) {
      const group =
        !isJobItem(item) && item.batchId && !item.archiveIds && !item.downloadId
          ? groups.get(item.batchId)
          : undefined;
      if (!group) entries.push(item);
      else if (!seen.has(group.batchId)) {
        seen.add(group.batchId);
        entries.push(group);
      }
    }
    return entries;
  }, [matched, mode, transferGroups]);
  const queuePage = usePagination(
    pagedItems,
    5,
    `${mode}|${activeGroupId ?? ''}|${filter}|${normalizedQuery}|${source[0]?.id ?? ''}`,
  );

  useEffect(() => {
    const prev = prevIdsRef.current;
    const ids = new Set(state.transfers.map((t) => t.id));
    const hasNew = [...ids].some((id) => !prev.has(id));
    prevIdsRef.current = ids;
    if (hasNew) set('transferForceVisible', true);
    if (prev.size && !ids.size && !hasJobs) set('transferForceVisible', false);
    cancelOrphanUploads(ids);
  }, [state.transfers, set, hasJobs]);

  if (!state.transferForceVisible) return null;

  const queueEmpty = ordered.length === 0;
  const multiple = ordered.length > 1;
  const mixed =
    visibleJobs.length > 0 || visibleTransfers.some((t) => t.archiveIds || t.downloadId);
  const english = state.locale !== 'zh-CN' && state.locale !== 'zh-TW';
  const labels = english ? en : zh;
  const actions = mixed ? labels.mixed : labels;
  const i18n = pickLocale(state.locale, messages);
  const queue = i18n.topbar.transfers;
  const tasks = i18n.nav.tasks;
  const summary = queueSummary(state.transfers, jobs, labels, queue);
  const { pending, title, count } = summary;
  const visibleSummary =
    scoped || inGroup ? queueSummary(visibleTransfers, visibleJobs, labels, queue) : summary;
  const scopedOps = scoped || inGroup;
  const toggleLabel = state.transferMinimized ? labels.expand : labels.collapse;
  const closeLabel = pending && !hasJobs && !scopedOps ? labels.clear : labels.close;
  const selectionBarVisible =
    ['files', 'images', 'docs', 'media'].includes(state.nav) && state.selectedIds.size > 0;
  const doneTransfers = visibleTransfers.filter((t) => t.status === 'done');
  const doneJobs = visibleJobs.filter((job) => job.status === 'succeeded');
  const pendingTransfers = visibleTransfers.filter(
    (t) => t.status !== 'done' && t.status !== 'canceled',
  );
  const showCancelBatch = scopedOps
    ? pendingTransfers.length > 0
    : hasJobs &&
      state.transfers.length > 1 &&
      state.transfers.some((t) => t.status !== 'done' && t.status !== 'canceled');
  const showTools =
    !state.transferMinimized &&
    (multiple || (hasJobs && summary.hasDone)) &&
    (visibleSummary.pausable.length > 0 ||
      visibleSummary.paused.length > 0 ||
      visibleSummary.failed.length > 0 ||
      showCancelBatch ||
      doneTransfers.length > 0 ||
      doneJobs.length > 0);

  function pauseTransfers(ids: string[]) {
    const uploads: string[] = [];
    const downloads: string[] = [];
    for (const id of ids) {
      const t = transfersById.get(id);
      if (!t || t.archiveIds) continue;
      if (t.downloadId) downloads.push(id);
      else uploads.push(id);
    }
    if (uploads.length) pauseUploads(uploads);
    if (downloads.length) pauseDownloads(downloads);
  }

  function resumeTransfers(ids: string[]) {
    const uploads: string[] = [];
    const downloads: string[] = [];
    for (const id of ids) {
      const t = transfersById.get(id);
      if (!t || t.archiveIds) continue;
      if (t.downloadId) downloads.push(id);
      else uploads.push(id);
    }
    if (uploads.length) resumeUploads(uploads);
    if (downloads.length) resumeDownloads(downloads);
  }

  function retryTransfers(ids: string[]) {
    const uploads: string[] = [];
    const downloads: string[] = [];
    for (const id of ids) {
      const t = transfersById.get(id);
      if (!t || t.archiveIds) continue;
      if (t.downloadId) {
        if (!t.downloadExpired) downloads.push(id);
      } else uploads.push(id);
    }
    if (uploads.length) retryUploads(uploads);
    if (downloads.length) retryDownloads(downloads);
  }

  function removeTransfers(transfers: Transfer[]) {
    const archives: Transfer[] = [];
    const uploads: string[] = [];
    const downloads: string[] = [];
    for (const t of transfers) {
      if (t.archiveIds) archives.push(t);
      else if (t.downloadId) downloads.push(t.id);
      else uploads.push(t.id);
    }
    for (const t of archives) cancelArchive(t.id, set, true);
    if (uploads.length) dismissUploads(uploads);
    if (downloads.length) dismissDownloads(downloads, set);
  }

  function clearDone(transfers: Transfer[], doneJobList: JobDTO[]) {
    if (doneJobList.length) jobFeed.dismiss(doneJobList.map((job) => job.id));
    if (!transfers.length) return;
    const doneIds = new Set(transfers.map((t) => t.id));
    set('transfers', (prev) => prev.filter((t) => !doneIds.has(t.id)));
  }

  function closeGroup() {
    setActiveGroupId(null);
    setQuery('');
    setFilter('all');
  }

  function renderTransferRow(t: Transfer) {
    const isDownload = Boolean(t.downloadId);
    const conflict = t.status === 'failed' && !!t.conflict;
    const isFailed = t.status === 'failed' || t.status === 'canceled';
    const isDone = t.status === 'done';
    const isDirectory = t.directory === true;
    const expired = isDownload && Boolean(t.downloadExpired);
    const { base, dir } = splitTransferName(t.name);
    const quotaError = t.errorCode === 'QUOTA_EXCEEDED' || t.errorMessage?.includes('空间不足');
    const waiting = t.status === 'waiting';
    const message = waiting
      ? t.cancelPending
        ? isDownload
          ? labels.autoCancelDownload
          : labels.autoCancel
        : labels.autoResume
      : english && t.errorCode
        ? ((isDownload ? downloadErrors : errors)[t.errorCode] ?? t.errorMessage)
        : t.errorMessage;
    const liveBytes = isDone
      ? t.size
      : Math.min(
          t.size,
          (t.confirmedBytes ?? 0) + (t.status === 'uploading' ? (t.inFlightBytes ?? 0) : 0),
        );
    const remaining = Math.max(0, t.size - liveBytes);
    const syncingToStorage = !isDownload && t.status === 'completing';
    return (
      <div
        key={t.id}
        className="mp-transfer-item"
        data-transfer-conflict={conflict ? 'true' : undefined}
        data-download-id={isDownload ? t.downloadId : undefined}
      >
        <div className="flex items-center gap-2">
          <span className="mp-transfer-name min-w-0 flex-1" title={t.name}>
            {dir ? (
              <span className="sr-only" title={t.name}>
                {dir}
              </span>
            ) : null}
            <span className="mp-transfer-base">
              {isDirectory && (
                <Folder size={15} aria-hidden="true" className="mp-transfer-folder" />
              )}
              {isDownload && (
                <Download size={15} aria-hidden="true" className="mp-transfer-folder" />
              )}
              <span className="select-text" title={t.name}>
                {base}
              </span>
            </span>
          </span>
          <span
            role="status"
            className={`shrink-0 rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold${
              isDone
                ? ' mp-status-success'
                : conflict
                  ? ' mp-status-warn'
                  : t.status === 'failed'
                    ? ' mp-status-error'
                    : t.status === 'canceled' || t.status === 'paused' || waiting
                      ? ' mp-status-warn'
                      : ' mp-status-info'
            }`}
          >
            {isDone && t.browserSave
              ? english
                ? 'Sent to browser'
                : '已交给浏览器'
              : conflict
                ? labels.nameConflict
                : isDownload && t.status === 'completing'
                  ? english
                    ? 'Saving'
                    : '保存中'
                  : labels.status[t.status]}
          </span>
          <div className="flex shrink-0 items-center">
            {conflict && <UploadConflictAction item={t} transfers={visibleTransfers} />}
            {isDownload ? (
              <>
                {canPause(t) && (
                  <Action
                    name={t.name}
                    label={labels.pauseDownload}
                    icon={Pause}
                    downloadAction="pause"
                    onClick={() => pauseDownloads([t.id])}
                  />
                )}
                {t.status === 'paused' && (
                  <Action
                    name={t.name}
                    label={labels.resumeDownload}
                    icon={Play}
                    downloadAction="resume"
                    onClick={() => resumeDownloads([t.id])}
                  />
                )}
                {t.status === 'failed' && !expired && !t.cancelPending && (
                  <Action
                    name={t.name}
                    label={labels.retryDownload}
                    icon={RotateCcw}
                    downloadAction="retry"
                    onClick={() => retryDownloads([t.id])}
                  />
                )}
                {isDone || isFailed
                  ? !t.cancelPending && (
                      <Action
                        name={t.name}
                        label={labels.remove}
                        icon={isDone ? X : Trash2}
                        downloadAction="dismiss"
                        onClick={() => dismiss(t)}
                      />
                    )
                  : !t.cancelPending &&
                    t.status !== 'canceling' &&
                    t.status !== 'completing' && (
                      <Action
                        name={t.name}
                        label={labels.cancelDownload}
                        icon={X}
                        downloadAction="cancel"
                        onClick={() => cancelDownloads([t.id])}
                      />
                    )}
              </>
            ) : (
              <>
                {canPause(t) && (
                  <Action
                    name={t.name}
                    label={labels.pause}
                    icon={Pause}
                    onClick={() => pauseUploads([t.id])}
                  />
                )}
                {t.status === 'paused' && (
                  <Action
                    name={t.name}
                    label={labels.resume}
                    icon={Play}
                    onClick={() => resumeUploads([t.id])}
                  />
                )}
                {isFailed && !conflict && (
                  <Action
                    name={t.name}
                    label={
                      t.archiveIds
                        ? english
                          ? 'Retry download'
                          : '重试下载'
                        : t.cancelPending
                          ? labels.retryCancel
                          : labels.retry
                    }
                    icon={RotateCcw}
                    onClick={() =>
                      t.archiveIds
                        ? void downloadArchive(t.archiveIds, t.name, set, english, t.id)
                        : retryUpload(t.id)
                    }
                  />
                )}
                {isDone || isFailed
                  ? !t.cancelPending && (
                      <Action
                        name={t.name}
                        label={labels.remove}
                        icon={isDone ? X : Trash2}
                        onClick={() => dismiss(t)}
                      />
                    )
                  : !t.cancelPending && (
                      <Action
                        name={t.name}
                        label={
                          t.archiveIds ? (english ? 'Cancel download' : '取消下载') : labels.cancel
                        }
                        icon={X}
                        onClick={() =>
                          t.archiveIds ? cancelArchive(t.id, set) : cancelUpload(t.id)
                        }
                      />
                    )}
              </>
            )}
          </div>
        </div>
        {isDirectory ? null : t.archiveIds ? (
          <div className="mt-1 flex items-center gap-2 text-[12px] tabular-nums md-text-variant">
            <Icon name="download-cloud" className="h-4 w-4" />
            {!t.confirmedBytes && !isFailed
              ? english
                ? 'Preparing ZIP…'
                : '正在打包…'
              : formatSize(t.confirmedBytes ?? 0)}
            {t.rate && <span>{formatSize(t.rate.speedBps)}/s</span>}
          </div>
        ) : (
          <>
            <div
              className="md-container-high mt-2 h-1.5 w-full overflow-hidden rounded-full"
              role="progressbar"
              aria-label={t.name}
              aria-valuenow={t.progress}
            >
              <div
                className={`h-full rounded-full${syncingToStorage ? ' md-progress-active' : ''}`}
                style={{
                  width: `${Math.min(100, Math.max(0, t.progress))}%`,
                  backgroundColor: isDone
                    ? 'var(--rx-green-9)'
                    : t.status === 'failed'
                      ? conflict
                        ? 'var(--rx-amber-9)'
                        : 'var(--rx-red-9)'
                      : 'var(--md-primary)',
                }}
              />
            </div>
            <div className="mt-1.5 flex items-center justify-between gap-2 text-[12px] md-text-variant">
              <span className="tabular-nums flex flex-wrap gap-x-3 gap-y-1">
                <span className="whitespace-nowrap">
                  {formatSize(liveBytes)} / {formatSize(t.size)}
                </span>
                {syncingToStorage ? (
                  <span className="whitespace-nowrap text-[var(--rx-blue-11)]">
                    {english ? 'Syncing to storage...' : '正在同步至存储...'}
                  </span>
                ) : (
                  !state.transferMinimized &&
                  t.rate &&
                  t.rate.speedBps > 0 &&
                  remaining > 0 && (
                    <LiveRate rate={t.rate} remaining={remaining} english={english} />
                  )
                )}
              </span>
              <span className="tabular-nums shrink-0 font-mono font-semibold">
                {isDone ? '100%' : `${Math.round(t.progress)}%`}
              </span>
            </div>
          </>
        )}
        <TransferDetails item={t} en={english} />
        {!conflict && message ? (
          <div className="mt-1.5 flex items-center justify-between gap-2">
            <span
              className="min-w-0 flex-1 break-words text-[12px]"
              style={{
                color: quotaError
                  ? 'var(--rx-amber-11)'
                  : waiting
                    ? 'var(--md-on-surface-variant)'
                    : 'var(--rx-red-11)',
              }}
            >
              {message}
            </span>
            {quotaError ? (
              <button
                type="button"
                className="md-btn-tonal min-h-8 shrink-0 rounded-[8px] px-2.5 text-[12px] font-semibold"
                onClick={() => {
                  goNav(state.features.billing_enabled ? 'billing' : 'profile');
                }}
              >
                {labels.usage}
              </button>
            ) : null}
          </div>
        ) : null}
      </div>
    );
  }

  const renderList = () => {
    if (queueEmpty)
      return (
        <div className="mp-transfer-empty">
          <Icon name="upload-cloud" className="h-8 w-8" strokeWidth={1.6} />
          <span>{labels.empty}</span>
        </div>
      );
    if (scoped && !matched.length)
      return (
        <div className="mp-transfer-empty mp-transfer-empty-filter">
          <Search size={24} aria-hidden="true" />
          <span>{labels.noMatch}</span>
          <button
            type="button"
            className="md-btn-tonal rounded-[8px] px-3 text-[12px] font-semibold"
            onClick={() => {
              setFilter('all');
              setQuery('');
            }}
          >
            {labels.clearFilters}
          </button>
        </div>
      );
    return queuePage.items.map((item) => {
      if ('items' in item)
        return (
          <TransferGroupCard
            key={item.batchId}
            group={item}
            english={english}
            onOpen={setActiveGroupId}
            onPause={pauseUploads}
            onResume={resumeUploads}
            onCancel={dismissUploads}
            onRetry={retryUploads}
          />
        );
      if (isJobItem(item))
        return (
          <TransferJobRow
            key={item.id}
            job={item}
            en={english}
            onAction={jobAction}
            dismiss={jobFeed.dismiss}
          />
        );
      return renderTransferRow(item);
    });
  };

  return (
    <div
      id="transfer-widget"
      role="region"
      aria-label={queue}
      className="mp-transfer md-dialog fixed z-30"
      data-selected={selectionBarVisible}
      data-minimized={state.transferMinimized}
    >
      <div className="mp-transfer-heading">
        <div className="flex min-w-0 items-center gap-2 text-[14px] font-semibold">
          {inGroup && activeGroup ? (
            <button
              type="button"
              className="mp-transfer-back"
              data-group-action="back"
              aria-label={`${labels.groupBack} ${activeGroup.label}`}
              title={labels.groupBack}
              onClick={closeGroup}
            >
              <ChevronLeft size={18} aria-hidden="true" />
            </button>
          ) : (
            <Icon name="arrow-up-down" className="h-[18px] w-[18px]" />
          )}
          <span id="transfer-title" className="truncate">
            {inGroup && activeGroup ? (
              <>
                {activeGroup.label}
                {!queueEmpty && ` (${scoped ? matched.length + ' / ' : ''}${activeGroup.total})`}
              </>
            ) : (
              <>
                {scoped ? (english ? 'Matches' : '匹配项') : title}
                {!queueEmpty &&
                  (scoped
                    ? ' (' + matched.length + ' / ' + ordered.length + ')'
                    : ' (' + count + ')')}
              </>
            )}
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {state.nav !== 'tasks' && !state.features.offline_enabled && state.jobCounts.all > 0 && (
            <button
              id="transfer-tasks-btn"
              type="button"
              aria-label={tasks}
              title={tasks}
              onClick={() => {
                set('taskFilter', 'all');
                set('transferForceVisible', false);
                goNav('tasks');
              }}
            >
              <Icon name="git-branch" className="h-4 w-4" />
            </button>
          )}
          <button
            id="transfer-minimize-btn"
            type="button"
            aria-label={toggleLabel}
            title={toggleLabel}
            aria-controls="transfer-list"
            aria-expanded={!state.transferMinimized}
            onClick={() => set('transferMinimized', (prev) => !prev)}
          >
            <Icon
              name="chevron-down"
              className={`md-chevron h-4 w-4${state.transferMinimized ? ' rotated' : ''}`}
            />
          </button>
          {(hasJobs || !pending || multiple || scoped) && (
            <button
              id="transfer-close-btn"
              type="button"
              aria-label={closeLabel}
              title={closeLabel}
              onClick={() => {
                if (scopedOps) {
                  set('transferForceVisible', false);
                  return;
                }
                if (!hasJobs) removeTransfers(state.transfers);
                if (hasJobs || !pending) set('transferForceVisible', false);
              }}
            >
              {pending && !hasJobs && !scopedOps ? (
                labels.cancelAll
              ) : (
                <Icon name="x" className="h-4 w-4" />
              )}
            </button>
          )}
        </div>
      </div>
      {!state.transferMinimized && hasJobs && state.jobsDisconnected && (
        <div className="mp-status-warn px-4 py-1 text-[12px]" role="status">
          {english ? 'Reconnecting' : '正在重新连接'}
        </div>
      )}
      {!state.transferMinimized && (inGroup || multiple || scoped) && (
        <div className="mp-transfer-filterbar" data-transfer-filter-bar>
          <div className="mp-transfer-search">
            <Search size={15} aria-hidden="true" />
            <input
              id="transfer-search"
              type="search"
              value={query}
              aria-label={labels.search}
              placeholder={labels.search}
              onChange={(event) => setQuery(event.target.value)}
            />
            {query && (
              <button
                type="button"
                aria-label={labels.clearSearch}
                title={labels.clearSearch}
                onClick={() => setQuery('')}
              >
                <X size={14} aria-hidden="true" />
              </button>
            )}
          </div>
          {groupable && !scopedOps && (
            <div className="mp-transfer-view-toggle" role="group" aria-label={labels.viewLabel}>
              <button
                type="button"
                data-transfer-view="groups"
                aria-pressed={grouped}
                onClick={() => setView('groups')}
              >
                {labels.byBatch}
              </button>
              <button
                type="button"
                data-transfer-view="files"
                aria-pressed={!grouped}
                onClick={() => setView('files')}
              >
                {labels.byFile}
              </button>
            </div>
          )}
          <div
            className="mp-chip-strip mp-transfer-filters"
            role="group"
            aria-label={labels.filterLabel}
          >
            {queueFilters.map((id) => (
              <button
                key={id}
                type="button"
                className={`md-chip${filter === id ? ' active' : ''}`}
                data-transfer-filter={id}
                aria-pressed={filter === id}
                onClick={() => setFilter(id)}
              >
                <span>{labels.filters[id]}</span>
                <span className="mp-transfer-filter-count tabular-nums">{counts[id]}</span>
              </button>
            ))}
          </div>
        </div>
      )}
      {showTools && (
        <div className="mp-transfer-tools">
          {visibleSummary.pausable.length > 0 && (
            <button type="button" onClick={() => pauseTransfers(visibleSummary.pausable)}>
              {scopedOps ? actions.pauseResults : actions.pauseAll}
            </button>
          )}
          {visibleSummary.paused.length > 0 && (
            <button type="button" onClick={() => resumeTransfers(visibleSummary.paused)}>
              {scopedOps ? actions.resumeResults : actions.resumeAll}
            </button>
          )}
          {visibleSummary.failed.length > 0 && (
            <button type="button" onClick={() => retryTransfers(visibleSummary.failed)}>
              {scopedOps ? actions.retryResults : actions.retryFailed}
            </button>
          )}
          {showCancelBatch && (
            <button
              type="button"
              onClick={() => removeTransfers(scopedOps ? pendingTransfers : state.transfers)}
            >
              {scopedOps
                ? visibleJobs.length
                  ? labels.mixed.cancelResults
                  : labels.cancelResults
                : labels.mixed.cancelAll}
            </button>
          )}
          {(doneTransfers.length > 0 || doneJobs.length > 0) && (
            <button
              type="button"
              data-clear-completed
              onClick={() => clearDone(doneTransfers, doneJobs)}
            >
              {scopedOps ? labels.clearDoneResults : labels.clearDone}
            </button>
          )}
        </div>
      )}
      <div
        key={`${mode}-${queuePage.page}-${activeGroupId ?? ''}`}
        id="transfer-list"
        hidden={state.transferMinimized}
        className="mp-transfer-list"
        data-transfer-list-mode={mode}
      >
        {renderList()}
      </div>
      {!state.transferMinimized && (
        <Pagination page={queuePage.page} pages={queuePage.pages} onChange={queuePage.setPage} />
      )}
    </div>
  );
}
