import { useEffect, useRef } from 'react';
import { Icon } from '../ui/Icon';
import Pagination, { usePagination } from '../ui/Pagination';
import { useApp } from '../../lib/store';
import { formatBytes } from '../../lib/format';
import { messages } from '../../lib/i18n';
import type { Transfer } from '../../lib/types';
import {
  cancelOrphanUploads,
  cancelUpload,
  dismissTransfer,
  retryUpload,
  watchUploadConnection,
  type UploadTransfer,
} from '../../features/upload';
import './transfer-widget.css';
import './transfer-pagination.css';

const zh = {
  status: {
    queued: '排队中',
    uploading: '进行中',
    paused: '已暂停',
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
  empty: '暂无上传任务',
  canceling: '待取消',
  cancel: '取消上传',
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
    paused: 'Paused',
    done: 'Done',
    failed: 'Failed',
    canceled: 'Canceled',
  },
  active: 'Uploading',
  done: 'Completed',
  expand: 'Expand transfer queue',
  collapse: 'Collapse transfer queue',
  clear: 'Cancel and clear all transfers',
  close: 'Close transfer queue',
  cancelAll: 'Cancel all',
  empty: 'No uploads in the queue',
  canceling: 'Canceling',
  cancel: 'Cancel upload',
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

export default function TransferWidget() {
  const { state, set, goNav } = useApp();
  const queuePage = usePagination(state.transfers, 5, state.transfers[0]?.id);
  const prevIdsRef = useRef<Set<string>>(new Set());
  useEffect(watchUploadConnection, []);

  useEffect(() => {
    const prev = prevIdsRef.current;
    const ids = new Set(state.transfers.map((t) => t.id));
    const hasNew = [...ids].some((id) => !prev.has(id));
    prevIdsRef.current = ids;
    if (hasNew) set('transferForceVisible', true);
    if (prev.size && !ids.size) set('transferForceVisible', false);
  }, [state.transfers, set]);

  useEffect(() => {
    cancelOrphanUploads(new Set(state.transfers.map((t) => t.id)));
  }, [state.transfers]);

  if (!state.transferForceVisible) return null;

  const isEmpty = state.transfers.length === 0;
  const active = state.transfers.filter(
    (t) => t.status === 'queued' || t.status === 'uploading',
  ).length;
  const allDone = !isEmpty && state.transfers.every((t) => t.status === 'done');
  const pending = state.transfers.some((t) => !['done', 'canceled'].includes(t.status));
  const labels = state.locale === 'en-US' ? en : zh;
  const queue = messages[state.locale].topbar.transfers;
  const title = active ? labels.active : allDone ? labels.done : queue;
  const toggleLabel = state.transferMinimized ? labels.expand : labels.collapse;
  const closeLabel = pending ? labels.clear : labels.close;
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
            {!isEmpty && ' (' + (active || state.transfers.length) + ')'}
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-1">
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
          {(!pending || state.transfers.length > 1) && (
            <button
              id="transfer-close-btn"
              type="button"
              aria-label={closeLabel}
              title={closeLabel}
              onClick={() => {
                state.transfers.forEach((t) => dismissTransfer(t.id));
                if (!pending) set('transferForceVisible', false);
              }}
            >
              {pending ? labels.cancelAll : <Icon name="x" className="h-4 w-4" />}
            </button>
          )}
        </div>
      </div>
      <div
        key={queuePage.page}
        id="transfer-list"
        aria-live="polite"
        hidden={state.transferMinimized}
        className="mp-transfer-list"
      >
        {isEmpty ? (
          <div className="mp-transfer-empty">
            <Icon name="upload-cloud" className="h-8 w-8" strokeWidth={1.6} />
            <span>{labels.empty}</span>
          </div>
        ) : (
          queuePage.items.map((t: UploadTransfer) => {
            const isActive =
              t.status === 'queued' || t.status === 'uploading' || t.status === 'paused';
            const isFailed = t.status === 'failed' || t.status === 'canceled';
            const isDone = t.status === 'done';
            const quotaError = Boolean(t.errorMessage?.includes('空间不足'));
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
                    className={`shrink-0 rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold${
                      isDone
                        ? ' mp-status-success'
                        : t.status === 'failed'
                          ? ' mp-status-error'
                          : t.status === 'canceled' || t.status === 'paused'
                            ? ' mp-status-warn'
                            : ' mp-status-info'
                    }`}
                  >
                    {t.cancelPending && !isFailed ? labels.canceling : labels.status[t.status]}
                  </span>
                  {isActive ? (
                    !t.cancelPending && (
                      <button
                        type="button"
                        className="mp-transfer-action md-btn-text"
                        aria-label={labels.cancel + ' ' + t.name}
                        title={labels.cancel}
                        onClick={() => cancelUpload(t.id)}
                      >
                        <Icon name="x" className="h-4 w-4" />
                      </button>
                    )
                  ) : isFailed ? (
                    <>
                      <button
                        type="button"
                        className="mp-transfer-action md-btn-text"
                        aria-label={
                          (t.cancelPending ? labels.retryCancel : labels.retry) + ' ' + t.name
                        }
                        title={
                          t.cancelPending
                            ? labels.retryCancel
                            : t.uploadId
                              ? labels.resume
                              : labels.retry
                        }
                        onClick={() => retryUpload(t.id)}
                      >
                        <Icon name="rotate-ccw" className="h-4 w-4" />
                      </button>
                      {!t.cancelPending && (
                        <button
                          type="button"
                          className="mp-transfer-action md-btn-text"
                          aria-label={labels.remove + ' ' + t.name}
                          title={labels.remove}
                          onClick={() => dismissTransfer(t.id)}
                        >
                          <Icon name="trash-2" className="h-4 w-4" />
                        </button>
                      )}
                    </>
                  ) : (
                    <button
                      type="button"
                      className="mp-transfer-action md-btn-text"
                      aria-label={labels.remove + ' ' + t.name}
                      title={labels.remove}
                      onClick={() => dismissTransfer(t.id)}
                    >
                      <Icon name="x" className="h-4 w-4" />
                    </button>
                  )}
                </div>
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
                  <span className="tabular-nums flex flex-wrap gap-x-3">
                    <span>
                      {formatSize(t.confirmedBytes ?? 0)} / {formatSize(t.size)}
                    </span>
                    {t.status === 'uploading' && t.speed && <span>{t.speed}</span>}
                  </span>
                  <span className="tabular-nums shrink-0 font-mono font-semibold">
                    {isDone ? '100%' : `${Math.round(t.progress)}%`}
                  </span>
                </div>
                {t.errorMessage ? (
                  <div className="mt-1.5 flex items-center justify-between gap-2">
                    <span
                      className="min-w-0 flex-1 break-words text-[12px]"
                      style={{
                        color: quotaError
                          ? 'var(--rx-amber-11)'
                          : t.status === 'canceled' || t.status === 'paused'
                            ? 'var(--md-on-surface-variant)'
                            : 'var(--rx-red-11)',
                      }}
                    >
                      {t.errorMessage}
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
