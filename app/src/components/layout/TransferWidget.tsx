import { cancelArchive, downloadArchive } from '../../features/download';
import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { Pause, Play, RotateCcw, Trash2, X, type LucideIcon } from 'lucide-react';
import { Icon } from '../ui/Icon';
import Pagination, { usePagination } from '../ui/Pagination';
import { useApp } from '../../lib/store';
import { formatBytes } from '../../lib/format';
import { messages } from '../../lib/i18n';
import type { JobDTO } from '../../lib/api';
import { useJobAction } from '../../lib/useJobAction';
import TransferJobRow from './TransferJobRow';
import type { Transfer } from '../../lib/types';
import {
  cancelOrphanUploads,
  cancelUpload,
  dismissTransfer,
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
    completing: '正在合并',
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
  cancel: '取消上传',
  pause: '暂停上传',
  pauseAll: '全部暂停',
  resumeAll: '全部继续',
  retryFailed: '重试失败项',
  clearDone: '清除已完成',
  retryCancel: '重试取消',
  retry: '重试上传',
  resume: '继续上传',
  remove: '移除传输项',
  usage: '查看用量',
};
const en: typeof zh = {
  status: {
    queued: 'Queued',
    uploading: 'Uploading',
    downloading: 'Downloading',
    completing: 'Finalizing',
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
  cancel: 'Cancel upload',
  pause: 'Pause upload',
  pauseAll: 'Pause all',
  resumeAll: 'Resume all',
  retryFailed: 'Retry failed',
  clearDone: 'Clear completed',
  retryCancel: 'Retry cancellation',
  retry: 'Retry upload',
  resume: 'Resume upload',
  remove: 'Remove transfer',
  usage: 'View usage',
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
  return (
    !t.cancelPending &&
    (t.status === 'queued' || t.status === 'uploading' || t.status === 'waiting')
  );
}

function queueSummary(transfers: Transfer[], jobs: JobDTO[], labels: typeof zh, queue: string) {
  const pausable: string[] = [];
  const paused: string[] = [];
  const failed: string[] = [];
  let active = 0;
  let done = 0;
  let canceled = 0;
  let archiveFailures = 0;
  for (const t of transfers) {
    if (canPause(t)) pausable.push(t.id);
    if (t.status === 'paused') paused.push(t.id);
    else if (t.status === 'failed') {
      if (t.archiveIds) archiveFailures++;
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
    if (failed.length + archiveFailures + serverFailed === pending) title = labels.status.failed;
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
  // Between receipts the average falls as we wait. Only redraw the visible rate.
  const [now, setNow] = useState(() => performance.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(performance.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const elapsed = Math.max(0.1, (now - rate.startedAt) / 1000);
  const speed = Math.min(rate.speedBps, rate.bytes / elapsed);
  return (
    <span className="flex gap-3 whitespace-nowrap">
      <span>{formatSize(speed)}/s</span>
      <span>{remainingTime(remaining, speed, english)}</span>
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

function Action({
  label,
  name,
  icon: Glyph,
  onClick,
}: {
  label: string;
  name: string;
  icon: LucideIcon;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      className="mp-transfer-action md-btn-text"
      aria-label={label + ' ' + name}
      title={label}
      onClick={onClick}
    >
      <Glyph size={17} aria-hidden="true" />
    </button>
  );
}

// Preserve page order through progress updates while putting new arrivals from either queue first.
function useQueuePage(transfers: Transfer[], jobs: JobDTO[]) {
  const all = new Map<string, Transfer | JobDTO>();
  for (const t of transfers) all.set(t.id, t);
  for (const job of jobs) all.set(job.id, job);
  const [ids, setIds] = useState<string[]>([]);
  const known = new Set(ids);
  const added = [...all.keys()].filter((id) => !known.has(id));
  const order =
    added.length || ids.length !== all.size ? [...added, ...ids.filter((id) => all.has(id))] : ids;
  if (order !== ids) setIds(order);
  return usePagination(
    order.map((id) => all.get(id)!),
    5,
    order[0],
  );
}

export default function TransferWidget() {
  const { state, set, goNav, jobFeed } = useApp();
  const jobs = useSyncExternalStore(jobFeed.subscribe, jobFeed.queue);
  const jobAction = useJobAction();
  const hasJobs = jobs.length > 0;
  const queuePage = useQueuePage(state.transfers, jobs);
  const prevIdsRef = useRef<Set<string>>(new Set());
  useEffect(watchUploadConnection, []);
  const dismiss = (t: Transfer) =>
    t.archiveIds ? cancelArchive(t.id, set, true) : dismissTransfer(t.id);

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

  const isEmpty = queuePage.total === 0;
  const multiple = queuePage.total > 1;
  const mixed = hasJobs || state.transfers.some((t) => t.archiveIds);
  const english = state.locale === 'en-US';
  const labels = english ? en : zh;
  const queue = messages[state.locale].topbar.transfers;
  const tasks = messages[state.locale].nav.tasks;
  const { pausable, paused, failed, hasDone, pending, title, count } = queueSummary(
    state.transfers,
    jobs,
    labels,
    queue,
  );
  const toggleLabel = state.transferMinimized ? labels.expand : labels.collapse;
  const closeLabel = pending && !hasJobs ? labels.clear : labels.close;
  const selectionBarVisible =
    ['files', 'images', 'docs', 'media'].includes(state.nav) && state.selectedIds.size > 0;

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
          <Icon name="arrow-up-down" className="h-[18px] w-[18px]" />
          <span id="transfer-title" className="truncate">
            {title}
            {!isEmpty && ' (' + count + ')'}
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
          {(hasJobs || !pending || multiple) && (
            <button
              id="transfer-close-btn"
              type="button"
              aria-label={closeLabel}
              title={closeLabel}
              onClick={() => {
                if (!hasJobs) state.transfers.forEach(dismiss);
                if (hasJobs || !pending) set('transferForceVisible', false);
              }}
            >
              {pending && !hasJobs ? labels.cancelAll : <Icon name="x" className="h-4 w-4" />}
            </button>
          )}
        </div>
      </div>
      {!state.transferMinimized && hasJobs && state.jobsDisconnected && (
        <div className="mp-status-warn px-4 py-1 text-[12px]" role="status">
          {english ? 'Reconnecting' : '正在重新连接'}
        </div>
      )}
      {!state.transferMinimized && (multiple || (hasJobs && hasDone)) && (
        <div className="mp-transfer-tools">
          {pausable.length > 0 && (
            <button type="button" onClick={() => pauseUploads(pausable)}>
              {mixed ? (english ? 'Pause uploads' : '暂停全部上传') : labels.pauseAll}
            </button>
          )}
          {paused.length > 0 && (
            <button type="button" onClick={() => resumeUploads(paused)}>
              {mixed ? (english ? 'Resume uploads' : '继续全部上传') : labels.resumeAll}
            </button>
          )}
          {failed.length > 0 && (
            <button type="button" onClick={() => retryUploads(failed)}>
              {mixed ? (english ? 'Retry failed uploads' : '重试失败上传') : labels.retryFailed}
            </button>
          )}
          {hasJobs &&
            state.transfers.length > 1 &&
            state.transfers.some((t) => t.status !== 'done' && t.status !== 'canceled') && (
              <button type="button" onClick={() => state.transfers.forEach(dismiss)}>
                {english ? 'Cancel uploads and downloads' : '取消全部上传和下载'}
              </button>
            )}
          {hasDone && (
            <button
              type="button"
              data-clear-completed
              onClick={() => {
                jobFeed.dismiss(jobs.filter((j) => j.status === 'succeeded').map((j) => j.id));
                set('transfers', (prev) => prev.filter((t) => t.status !== 'done'));
              }}
            >
              {labels.clearDone}
            </button>
          )}
        </div>
      )}
      <div
        key={queuePage.page}
        id="transfer-list"
        hidden={state.transferMinimized}
        className="mp-transfer-list"
      >
        {isEmpty ? (
          <div className="mp-transfer-empty">
            <Icon name="upload-cloud" className="h-8 w-8" strokeWidth={1.6} />
            <span>{labels.empty}</span>
          </div>
        ) : (
          queuePage.items.map((t) => {
            if ('kind' in t)
              return (
                <TransferJobRow
                  key={t.id}
                  job={t}
                  en={english}
                  onAction={jobAction}
                  dismiss={jobFeed.dismiss}
                />
              );
            const isFailed = t.status === 'failed' || t.status === 'canceled';
            const isDone = t.status === 'done';
            const quotaError =
              t.errorCode === 'QUOTA_EXCEEDED' || t.errorMessage?.includes('空间不足');
            const waiting = t.status === 'waiting';
            const message = waiting
              ? t.cancelPending
                ? labels.autoCancel
                : labels.autoResume
              : english && t.errorCode
                ? (errors[t.errorCode] ?? t.errorMessage)
                : t.errorMessage;
            const remaining = t.size - (t.confirmedBytes ?? 0);
            return (
              <div key={t.id} className="mp-transfer-item">
                <div className="flex items-center gap-2">
                  <span
                    className="line-clamp-2 min-w-0 flex-1 select-text text-[13px] font-semibold md-text"
                    title={t.name}
                  >
                    {t.name}
                  </span>
                  <span
                    role="status"
                    className={`shrink-0 rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold${
                      isDone
                        ? ' mp-status-success'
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
                      : labels.status[t.status]}
                  </span>
                  <div className="flex shrink-0">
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
                    {isFailed && (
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
                              t.archiveIds
                                ? english
                                  ? 'Cancel download'
                                  : '取消下载'
                                : labels.cancel
                            }
                            icon={X}
                            onClick={() =>
                              t.archiveIds ? cancelArchive(t.id, set) : cancelUpload(t.id)
                            }
                          />
                        )}
                  </div>
                </div>
                {t.archiveIds ? (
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
                        className="h-full rounded-full"
                        style={{
                          width: `${Math.min(100, Math.max(0, t.progress))}%`,
                          backgroundColor: isDone
                            ? 'var(--rx-green-9)'
                            : t.status === 'failed'
                              ? 'var(--rx-red-9)'
                              : 'var(--md-primary)',
                        }}
                      />
                    </div>
                    <div className="mt-1.5 flex items-center justify-between gap-2 text-[12px] md-text-variant">
                      <span className="tabular-nums flex flex-wrap gap-x-3 gap-y-1">
                        <span className="whitespace-nowrap">
                          {formatSize(t.confirmedBytes ?? 0)} / {formatSize(t.size)}
                        </span>
                        {!state.transferMinimized &&
                          t.rate &&
                          t.rate.speedBps > 0 &&
                          remaining > 0 && (
                            <LiveRate rate={t.rate} remaining={remaining} english={english} />
                          )}
                      </span>
                      <span className="tabular-nums shrink-0 font-mono font-semibold">
                        {isDone ? '100%' : `${Math.round(t.progress)}%`}
                      </span>
                    </div>
                  </>
                )}
                {message ? (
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
          })
        )}
      </div>
      {!state.transferMinimized && (
        <Pagination page={queuePage.page} pages={queuePage.pages} onChange={queuePage.setPage} />
      )}
    </div>
  );
}
