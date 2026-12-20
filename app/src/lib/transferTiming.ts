import type { Transfer } from './types';

// Sum active intervals only. A resumed attempt keeps time already spent transferring.
export function transferTiming(item: Transfer, next: Transfer['status'], now: number) {
  const running = next === 'uploading' || next === 'downloading' || next === 'completing';
  if (running === (item.runningSince !== undefined)) return;
  if (running) return { startedAt: item.startedAt ?? now, runningSince: now };
  return {
    elapsedMs: (item.elapsedMs ?? 0) + Math.max(0, now - item.runningSince!),
    runningSince: undefined,
  };
}
