import { useEffect, useRef } from 'react';
import { Icon } from '../ui/Icon';
import { useApp } from '../../lib/store';
import { formatBytes } from '../../lib/format';
import type { Transfer } from '../../lib/types';
import {
  cancelOrphanUploads,
  cancelUpload,
  cancelUploads,
  dismissTransfer,
  retryUpload,
} from '../../features/upload';

const STATUS_LABEL: Record<Transfer['status'], string> = {
  queued: '排队中',
  uploading: '进行中',
  paused: '已暂停',
  done: '已完成',
  failed: '失败',
  canceled: '已取消',
};

function formatSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  return formatBytes(bytes);
}

export default function TransferWidget() {
  const { state, set, goNav } = useApp();
  const prevIdsRef = useRef<Set<string>>(new Set());

  useEffect(() => {
    const prev = prevIdsRef.current;
    const ids = new Set(state.transfers.map((t) => t.id));
    const hasNew = [...ids].some((id) => !prev.has(id));
    prevIdsRef.current = ids;
    if (hasNew) set('transferForceVisible', true);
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
  const title = isEmpty
    ? '传输队列'
    : active > 0
      ? `正在传输 (${active})`
      : allDone
        ? `传输完成 (${state.transfers.length})`
        : `传输队列 (${state.transfers.length})`;
  const selectionBarVisible = state.nav === 'files' && state.selectedIds.size > 0;

  return (
    <div
      id="transfer-widget"
      className={`md-dialog fixed bottom-[86px] left-3 right-3 z-30 overflow-hidden rounded-[18px] sm:left-auto sm:right-5 sm:w-80 lg:bottom-6${
        selectionBarVisible ? ' hidden lg:block lg:bottom-24' : ''
      }`}
    >
      <div
        className="flex items-center justify-between px-4 py-3"
        style={{
          backgroundColor: 'var(--md-primary-container)',
          color: 'var(--md-on-primary-container)',
        }}
      >
        <div className="flex min-w-0 items-center gap-2 text-[13px] font-semibold">
          <Icon name="arrow-up-down" className="h-4 w-4 shrink-0" />
          <span id="transfer-title" className="truncate">
            {title}
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <button
            id="transfer-minimize-btn"
            type="button"
            className="flex h-7 w-7 items-center justify-center rounded-[8px] hover:bg-black/10"
            aria-label={state.transferMinimized ? '展开传输队列' : '折叠传输队列'}
            aria-expanded={!state.transferMinimized}
            onClick={() => set('transferMinimized', (prev) => !prev)}
          >
            <Icon
              name="chevron-down"
              className={`md-chevron h-4 w-4${state.transferMinimized ? ' rotated' : ''}`}
            />
          </button>
          <button
            id="transfer-close-btn"
            type="button"
            className="flex h-7 w-7 items-center justify-center rounded-[8px] hover:bg-black/10"
            aria-label="关闭传输队列"
            onClick={() => {
              cancelUploads();
              set('transfers', []);
              set('transferForceVisible', false);
            }}
          >
            <Icon name="x" className="h-4 w-4" />
          </button>
        </div>
      </div>
      <div
        id="transfer-list"
        aria-live="polite"
        className={`max-h-64 divide-y md-border-subtle overflow-y-auto${state.transferMinimized ? ' hidden' : ''}`}
      >
        {isEmpty ? (
          <div className="px-4 py-6 text-center text-[12px] md-text-variant">
            暂无进行中的上传任务
          </div>
        ) : (
          state.transfers.map((t) => {
            const isActive = t.status === 'queued' || t.status === 'uploading';
            const isFailed = t.status === 'failed' || t.status === 'canceled';
            const isDone = t.status === 'done';
            const quotaError = Boolean(t.errorMessage && t.errorMessage.startsWith('空间不足'));
            return (
              <div key={t.id} className="px-4 py-3 text-[12px]">
                <div className="flex items-center gap-2">
                  <span className="min-w-0 flex-1 truncate font-semibold md-text">{t.name}</span>
                  <span
                    className={`shrink-0 rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold${
                      isDone
                        ? ' mp-status-success'
                        : t.status === 'failed'
                          ? ' mp-status-error'
                          : t.status === 'canceled'
                            ? ' mp-status-warn'
                            : ' mp-status-info'
                    }`}
                  >
                    {isDone ? '完成' : STATUS_LABEL[t.status]}
                  </span>
                  {isActive ? (
                    <button
                      type="button"
                      className="md-btn-text flex h-7 w-7 shrink-0 items-center justify-center rounded-[7px]"
                      aria-label={`取消上传 ${t.name}`}
                      title="取消上传"
                      onClick={() => cancelUpload(t.id)}
                    >
                      <Icon name="x" className="h-3.5 w-3.5" />
                    </button>
                  ) : isFailed ? (
                    <>
                      <button
                        type="button"
                        className="md-btn-text flex h-7 w-7 shrink-0 items-center justify-center rounded-[7px]"
                        aria-label={`重试上传 ${t.name}`}
                        title="重试上传"
                        onClick={() => retryUpload(t.id)}
                      >
                        <Icon name="rotate-ccw" className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        className="md-btn-text flex h-7 w-7 shrink-0 items-center justify-center rounded-[7px]"
                        aria-label={`移除传输项 ${t.name}`}
                        title="移除"
                        onClick={() => dismissTransfer(t.id)}
                      >
                        <Icon name="trash-2" className="h-3.5 w-3.5" />
                      </button>
                    </>
                  ) : (
                    <button
                      type="button"
                      className="md-btn-text flex h-7 w-7 shrink-0 items-center justify-center rounded-[7px]"
                      aria-label={`移除传输项 ${t.name}`}
                      title="移除"
                      onClick={() => dismissTransfer(t.id)}
                    >
                      <Icon name="x" className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
                <div className="md-container-high mt-2 h-1.5 w-full overflow-hidden rounded-full">
                  <div
                    className="h-full rounded-[10px] transition-all duration-200"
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
                  <span className="tabular-nums truncate">
                    {formatSize(t.confirmedBytes ?? 0)} / {formatSize(t.size)}
                    {t.status === 'uploading' && t.speed ? `  ${t.speed}` : ''}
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
                          : t.status === 'canceled'
                            ? 'var(--md-on-surface-variant)'
                            : 'var(--rx-red-11)',
                      }}
                    >
                      {t.errorMessage}
                    </span>
                    {quotaError ? (
                      <button
                        type="button"
                        className="md-btn-tonal shrink-0 rounded-[8px] px-2.5 py-1 text-[12px] font-semibold leading-none"
                        onClick={() => {
                          goNav(state.features.billing_enabled ? 'billing' : 'profile');
                        }}
                      >
                        查看用量
                      </button>
                    ) : null}
                  </div>
                ) : null}
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}
