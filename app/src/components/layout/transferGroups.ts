import type { Transfer } from '../../lib/types';

export type TransferGroupState =
  | 'uploading'
  | 'queued'
  | 'paused'
  | 'waiting'
  | 'canceling'
  | 'conflict'
  | 'failed'
  | 'canceled'
  | 'done';

export interface TransferGroup {
  batchId: string;
  items: Transfer[];
  label: string;
  folderLike: boolean;
  total: number;
  done: number;
  canceled: number;
  pausedCount: number;
  waitingCount: number;
  failedCount: number;
  conflictCount: number;
  activeCount: number;
  cancelingCount: number;
  pausable: string[];
  paused: string[];
  retryable: string[];
  conflictIds: string[];
  unfinished: string[];
  totalBytes: number;
  confirmedBytes: number;
  progress: number | null;
  doneRatio: number;
  remainingBytes: number;
  state: TransferGroupState;
}

export function transferBaseName(name: string): string {
  const clean = name.replace(/[\\/]+$/, '');
  const split = Math.max(clean.lastIndexOf('/'), clean.lastIndexOf('\\'));
  return split >= 0 ? clean.slice(split + 1) : clean;
}

export function isFolderBatch(items: readonly Transfer[]): boolean {
  return (
    items.length > 1 && items.some((item) => item.directory === true || /[\\/]/.test(item.name))
  );
}

export function groupLabel(items: readonly Transfer[]): string {
  const roots = new Map<string, number>();
  for (const item of items) {
    const clean = item.name.replace(/^[\\/]+/, '').replace(/[\\/]+$/, '');
    const split = clean.search(/[\\/]/);
    const root = split > 0 ? clean.slice(0, split) : item.directory === true ? clean : '';
    if (root) roots.set(root, (roots.get(root) ?? 0) + 1);
  }
  let label = '';
  let best = 0;
  for (const [root, count] of roots) {
    if (count > best) {
      best = count;
      label = root;
    }
  }
  return label || transferBaseName(items[0]?.name ?? '');
}

export function summarizeGroup(batchId: string, items: Transfer[]): TransferGroup {
  const pausable: string[] = [];
  const paused: string[] = [];
  const retryable: string[] = [];
  const conflictIds: string[] = [];
  const unfinished: string[] = [];
  let done = 0;
  let canceled = 0;
  let pausedCount = 0;
  let waitingCount = 0;
  let failedCount = 0;
  let conflictCount = 0;
  let activeCount = 0;
  let cancelingCount = 0;
  let totalBytes = 0;
  let confirmedBytes = 0;
  let remainingBytes = 0;

  for (const item of items) {
    if (!item.directory && item.size > 0) {
      const liveInFlight = item.status === 'uploading' ? Math.max(0, item.inFlightBytes ?? 0) : 0;
      const confirmed = Math.min(item.size, Math.max(0, (item.confirmedBytes ?? 0) + liveInFlight));
      totalBytes += item.size;
      confirmedBytes += confirmed;
      if (item.status !== 'done' && item.status !== 'canceled' && item.status !== 'failed') {
        remainingBytes += Math.max(0, item.size - confirmed);
      }
    }

    if (
      !item.cancelPending &&
      (item.status === 'queued' || item.status === 'uploading' || item.status === 'waiting')
    ) {
      pausable.push(item.id);
    }
    if (item.status === 'paused' && !item.cancelPending) paused.push(item.id);

    if (item.status === 'failed' && item.conflict) {
      conflictCount++;
      conflictIds.push(item.id);
    } else if (item.status === 'failed') {
      failedCount++;
      if (!item.cancelPending && !item.archiveIds) retryable.push(item.id);
    } else if (item.status === 'done') {
      done++;
    } else if (item.status === 'canceled') {
      canceled++;
    } else if (item.status === 'paused') {
      pausedCount++;
    } else if (item.status === 'waiting') {
      waitingCount++;
    } else if (item.status === 'canceling') {
      cancelingCount++;
    } else {
      activeCount++;
    }

    if (item.status !== 'done' && item.status !== 'canceled' && !item.cancelPending) {
      unfinished.push(item.id);
    }
  }

  const total = items.length;
  const progress =
    totalBytes > 0
      ? Math.min(done === total ? 100 : 99, (confirmedBytes / totalBytes) * 100)
      : null;
  const doneRatio = total > 0 ? (done / total) * 100 : 0;
  let state: TransferGroupState;
  if (done === total && total > 0) state = 'done';
  else if (activeCount > 0) state = 'uploading';
  else if (pausedCount > 0) state = 'paused';
  else if (waitingCount > 0) state = 'waiting';
  else if (cancelingCount > 0) state = 'canceling';
  else if (conflictCount > 0) state = 'conflict';
  else if (failedCount > 0) state = 'failed';
  else if (canceled > 0) state = 'canceled';
  else state = 'queued';

  return {
    batchId,
    items,
    label: groupLabel(items),
    folderLike: isFolderBatch(items),
    total,
    done,
    canceled,
    pausedCount,
    waitingCount,
    failedCount,
    conflictCount,
    activeCount,
    cancelingCount,
    pausable,
    paused,
    retryable,
    conflictIds,
    unfinished,
    totalBytes,
    confirmedBytes,
    progress,
    doneRatio,
    remainingBytes,
    state,
  };
}

export function groupTransfers(
  transfers: readonly Transfer[],
  opened?: string | null,
): TransferGroup[] {
  const buckets = new Map<string, Transfer[]>();
  for (const transfer of transfers) {
    if (!transfer.batchId || transfer.archiveIds || transfer.downloadId) continue;
    const bucket = buckets.get(transfer.batchId);
    if (bucket) bucket.push(transfer);
    else buckets.set(transfer.batchId, [transfer]);
  }
  return [...buckets]
    .filter(([batch, items]) => items.length > 1 || batch === opened)
    .map(([batchId, items]) => summarizeGroup(batchId, items));
}

// Aggregate the live rate of active items; between receipts the average falls as we wait.
export const GROUP_RATE_WINDOW_MS = 3000;

export interface ConfirmedSample {
  at: number;
  bytes: number;
}

export function recordConfirmedSample(
  samples: readonly ConfirmedSample[],
  bytes: number,
  at: number,
  windowMs = GROUP_RATE_WINDOW_MS,
): ConfirmedSample[] {
  const last = samples[samples.length - 1];
  if (!last || bytes < last.bytes) return [{ at, bytes }];
  if (bytes === last.bytes) return samples as ConfirmedSample[];
  const cutoff = at - windowMs * 2;
  let keepFrom = 0;
  while (keepFrom + 1 < samples.length && samples[keepFrom + 1].at <= cutoff) keepFrom++;
  const kept = samples.slice(keepFrom);
  if (kept.length >= 120) return [...kept.slice(-119), { at, bytes }];
  return [...kept, { at, bytes }];
}

export function recentBatchSpeed(
  samples: readonly ConfirmedSample[],
  now: number,
  windowMs = GROUP_RATE_WINDOW_MS,
): number {
  if (samples.length < 2) return 0;
  const last = samples[samples.length - 1];
  const cutoff = now - windowMs;
  if (last.at <= cutoff) return 0;
  let baseline = samples[0];
  for (const sample of samples) {
    if (sample.at <= cutoff) baseline = sample;
    else break;
  }
  const delta = last.bytes - baseline.bytes;
  if (delta <= 0) return 0;
  return delta / Math.max(0.1, (now - baseline.at) / 1000);
}

export function groupSpeed(items: readonly Transfer[], _now?: number): number {
  let speed = 0;
  for (const item of items) {
    const rate = item.rate;
    if (!rate || rate.speedBps <= 0) continue;
    if (
      item.status !== 'uploading' &&
      item.status !== 'queued' &&
      item.status !== 'completing' &&
      item.status !== 'downloading'
    )
      continue;
    const live =
      (item.confirmedBytes ?? 0) + (item.status === 'uploading' ? (item.inFlightBytes ?? 0) : 0);
    const remaining = item.size - live;
    if (remaining <= 0) continue;
    speed += rate.speedBps;
  }
  return speed;
}

export function formatRemainingTime(seconds: number, english: boolean): string {
  const total = Math.max(1, Math.ceil(seconds));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const rest = total % 60;
  const duration = [
    hours && hours + (english ? 'h' : '小时'),
    minutes && minutes + (english ? 'm' : '分'),
    !hours && rest && rest + (english ? 's' : '秒'),
  ]
    .filter(Boolean)
    .join(english ? ' ' : '');
  return english ? duration + ' left' : '剩余 ' + duration;
}
