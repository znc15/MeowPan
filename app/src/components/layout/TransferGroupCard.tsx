import { useEffect, useState } from 'react';
import { ChevronRight, FolderOpen, Layers, Pause, Play, RotateCcw, Trash2 } from 'lucide-react';
import { formatBytes } from '../../lib/format';
import type { Transfer } from '../../lib/types';
import {
  formatRemainingTime,
  groupSpeed,
  recentBatchSpeed,
  recordConfirmedSample,
  type ConfirmedSample,
  type TransferGroup,
  type TransferGroupState,
} from './transferGroups';
import './transfer-groups.css';

interface Props {
  group: TransferGroup;
  english: boolean;
  onOpen: (batchId: string) => void;
  onPause: (ids: string[]) => void;
  onResume: (ids: string[]) => void;
  onCancel: (ids: string[]) => void;
  onRetry: (ids: string[]) => void;
}

const zh = {
  open: '打开批次',
  progress: '批次进度',
  pause: '暂停',
  pauseTitle: '暂停本批上传',
  resume: '继续',
  resumeTitle: '继续本批上传',
  retry: '重试',
  retryTitle: '重试本批失败项',
  cancel: '取消未完成',
  cancelTitle: '取消本批未完成项，保留已完成项',
  items: (n: number) => `共 ${n} 项`,
  doneOf: (done: number, total: number) => `已完成 ${done}/${total} 项`,
  conflicts: (n: number) => `重名 ${n}`,
  failed: (n: number) => `失败 ${n}`,
  paused: (n: number) => `暂停 ${n}`,
  waiting: (n: number) => `等待网络 ${n}`,
  canceled: (n: number) => `已取消 ${n}`,
  status: {
    uploading: '上传中',
    queued: '排队中',
    paused: '已暂停',
    waiting: '等待网络',
    canceling: '正在取消',
    conflict: '重名',
    failed: '失败',
    canceled: '已取消',
    done: '完成',
  } satisfies Record<TransferGroupState, string>,
};

const en: typeof zh = {
  open: 'Open batch',
  progress: 'Batch progress',
  pause: 'Pause',
  pauseTitle: 'Pause batch uploads',
  resume: 'Resume',
  resumeTitle: 'Resume batch uploads',
  retry: 'Retry',
  retryTitle: 'Retry failed items in this batch',
  cancel: 'Cancel',
  cancelTitle: 'Cancel unfinished items, keeping completed ones',
  items: (n: number) => `${n} item${n === 1 ? '' : 's'}`,
  doneOf: (done: number, total: number) => `${done}/${total} done`,
  conflicts: (n: number) => `Name conflict ${n}`,
  failed: (n: number) => `Failed ${n}`,
  paused: (n: number) => `Paused ${n}`,
  waiting: (n: number) => `Offline ${n}`,
  canceled: (n: number) => `Canceled ${n}`,
  status: {
    uploading: 'Uploading',
    queued: 'Queued',
    paused: 'Paused',
    waiting: 'Offline',
    canceling: 'Canceling',
    conflict: 'Name conflict',
    failed: 'Failed',
    canceled: 'Canceled',
    done: 'Done',
  },
};

function formatSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  return formatBytes(bytes);
}

function GroupRate({
  items,
  confirmedBytes,
  remaining,
  english,
}: {
  items: Transfer[];
  confirmedBytes: number;
  remaining: number;
  english: boolean;
}) {
  const [samples, setSamples] = useState<ConfirmedSample[]>(() => [
    { at: performance.now(), bytes: confirmedBytes },
  ]);
  const [now, setNow] = useState(() => samples[0].at);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(performance.now()), 500);
    return () => window.clearInterval(timer);
  }, []);
  const last = samples[samples.length - 1];
  if (last && confirmedBytes < last.bytes) {
    setSamples([{ at: now, bytes: confirmedBytes }]);
  } else if (last && confirmedBytes > last.bytes && now > last.at) {
    setSamples(recordConfirmedSample(samples, confirmedBytes, now));
  }
  const live = groupSpeed(items, now);
  const speed = live > 0 ? live : recentBatchSpeed(samples, now);
  if (speed <= 0 || remaining <= 0) return null;
  return (
    <span className="mp-transfer-group-rate tabular-nums" data-transfer-rate>
      <span>{formatSize(speed)}/s</span>
      <span>{formatRemainingTime(remaining / speed, english)}</span>
    </span>
  );
}

function stateTone(state: TransferGroupState): string {
  if (state === 'done') return ' mp-status-success';
  if (state === 'failed') return ' mp-status-error';
  if (state === 'paused' || state === 'waiting' || state === 'conflict' || state === 'canceled')
    return ' mp-status-warn';
  return ' mp-status-info';
}

function barColor(state: TransferGroupState): string {
  if (state === 'done') return 'var(--rx-green-9)';
  if (state === 'failed') return 'var(--rx-red-9)';
  if (state === 'conflict') return 'var(--rx-amber-9)';
  return 'var(--md-primary)';
}

export default function TransferGroupCard({
  group,
  english,
  onOpen,
  onPause,
  onResume,
  onCancel,
  onRetry,
}: Props) {
  const labels = english ? en : zh;
  const syncing =
    group.state === 'uploading' &&
    group.items.some((item) => item.status === 'completing') &&
    group.remainingBytes === 0;
  const progress = group.progress;
  const percent = Math.max(0, Math.min(100, progress ?? group.doneRatio));
  const ariaValue = Math.round(percent);
  const ariaText =
    group.totalBytes > 0
      ? `${formatSize(group.confirmedBytes)} / ${formatSize(group.totalBytes)}, ${labels.doneOf(group.done, group.total)}`
      : labels.doneOf(group.done, group.total);
  const notes: { text: string; warn: boolean }[] = [];
  if (group.conflictCount && group.state !== 'conflict')
    notes.push({ text: labels.conflicts(group.conflictCount), warn: false });
  if (group.failedCount && group.state !== 'failed')
    notes.push({ text: labels.failed(group.failedCount), warn: false });
  if (group.pausedCount && group.state !== 'paused')
    notes.push({ text: labels.paused(group.pausedCount), warn: true });
  if (group.waitingCount && group.state !== 'waiting')
    notes.push({ text: labels.waiting(group.waitingCount), warn: true });
  if (group.canceled && group.state !== 'canceled')
    notes.push({ text: labels.canceled(group.canceled), warn: true });

  return (
    <article
      className="mp-transfer-group"
      data-transfer-group={group.batchId}
      data-group-state={group.state}
    >
      <div className="mp-transfer-group-head">
        <button
          type="button"
          className="mp-transfer-group-open"
          data-group-action="open"
          aria-label={`${labels.open} ${group.label}`}
          title={labels.open}
          onClick={() => onOpen(group.batchId)}
        >
          {group.folderLike ? (
            <FolderOpen size={16} aria-hidden="true" className="mp-transfer-group-icon" />
          ) : (
            <Layers size={16} aria-hidden="true" className="mp-transfer-group-icon" />
          )}
          <span className="mp-transfer-group-name">{group.label}</span>
          <span className="mp-transfer-group-items tabular-nums">{labels.items(group.total)}</span>
          <ChevronRight size={15} aria-hidden="true" className="mp-transfer-group-chevron" />
        </button>
        <span
          role="status"
          className={`mp-transfer-group-status shrink-0 rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold${stateTone(group.state)}`}
        >
          {labels.status[group.state]}
        </span>
      </div>
      <div
        className="mp-transfer-group-progress md-container-high mt-2 h-1.5 w-full overflow-hidden rounded-full"
        data-transfer-progress
        role="progressbar"
        aria-label={`${labels.progress} ${group.label}`}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={ariaValue}
        aria-valuetext={ariaText}
      >
        <div
          className={`h-full rounded-full${syncing ? ' md-progress-active' : ''}`}
          style={{ width: `${percent}%`, backgroundColor: barColor(group.state) }}
        />
      </div>
      <div className="mp-transfer-group-meta">
        {group.totalBytes > 0 ? (
          <span className="tabular-nums">
            {formatSize(group.confirmedBytes)} / {formatSize(group.totalBytes)}
          </span>
        ) : null}
        <span className="tabular-nums">{labels.doneOf(group.done, group.total)}</span>
        {group.totalBytes > 0 ? (
          <span className="mp-transfer-group-percent tabular-nums">{Math.round(percent)}%</span>
        ) : null}
      </div>
      {syncing ? (
        <span className="mp-transfer-group-rate text-[var(--rx-blue-11)]" data-transfer-rate>
          {english ? 'Syncing to storage...' : '正在同步至存储...'}
        </span>
      ) : group.state === 'uploading' && group.remainingBytes > 0 ? (
        <GroupRate
          items={group.items}
          confirmedBytes={group.confirmedBytes}
          remaining={group.remainingBytes}
          english={english}
        />
      ) : null}
      {notes.length > 0 ? (
        <div className="mp-transfer-group-notes">
          {notes.map((note) => (
            <span
              key={note.text}
              className={note.warn ? 'mp-transfer-group-note-warn' : 'mp-transfer-group-note-error'}
            >
              {note.text}
            </span>
          ))}
        </div>
      ) : null}
      {group.pausable.length > 0 ||
      group.paused.length > 0 ||
      group.retryable.length > 0 ||
      group.unfinished.length > 0 ? (
        <div className="mp-transfer-group-actions">
          {group.pausable.length > 0 && (
            <button
              type="button"
              data-group-action="pause"
              title={labels.pauseTitle}
              onClick={() => onPause(group.pausable)}
            >
              <Pause size={14} aria-hidden="true" />
              {labels.pause}
            </button>
          )}
          {group.paused.length > 0 && (
            <button
              type="button"
              data-group-action="resume"
              title={labels.resumeTitle}
              onClick={() => onResume(group.paused)}
            >
              <Play size={14} aria-hidden="true" />
              {labels.resume}
            </button>
          )}
          {group.retryable.length > 0 && (
            <button
              type="button"
              data-group-action="retry"
              title={labels.retryTitle}
              onClick={() => onRetry(group.retryable)}
            >
              <RotateCcw size={14} aria-hidden="true" />
              {labels.retry}
            </button>
          )}
          {group.unfinished.length > 0 && (
            <button
              type="button"
              className="mp-transfer-group-cancel"
              data-group-action="cancel"
              title={labels.cancelTitle}
              onClick={() => onCancel(group.unfinished)}
            >
              <Trash2 size={14} aria-hidden="true" />
              {labels.cancel}
            </button>
          )}
        </div>
      ) : null}
    </article>
  );
}
