import assert from 'node:assert/strict';
import test from 'node:test';
import {
  formatRemainingTime,
  groupSpeed,
  groupTransfers,
  GROUP_RATE_WINDOW_MS,
  recentBatchSpeed,
  recordConfirmedSample,
  summarizeGroup,
} from '../src/components/layout/transferGroups.ts';

const file = (id, name, overrides = {}) => ({
  id,
  name,
  size: 1000,
  confirmedBytes: 0,
  progress: 0,
  status: 'queued',
  ...overrides,
});

test('groups multi-item batches and recognizes folder batches', () => {
  const transfers = [
    file('a1', '春季项目/东区/清单.txt', { batchId: 'batch-a', directory: false }),
    file('a2', '春季项目/空白目录', { batchId: 'batch-a', directory: true, size: 0 }),
    file('a4', '交付说明.txt', { batchId: 'batch-a' }),
    file('b1', 'a.txt', { batchId: 'batch-b' }),
    file('b2', 'b.txt', { batchId: 'batch-b' }),
    file('solo', 'solo.txt'),
    file('single-in-batch', 'left.txt', { batchId: 'batch-one' }),
  ];
  const groups = groupTransfers(transfers);
  assert.deepEqual(
    groups.map((g) => g.batchId),
    ['batch-a', 'batch-b'],
  );
  assert.equal(groups[0].label, '春季项目');
  assert.equal(groups[0].folderLike, true);
  assert.equal(groups[0].total, 3);
  assert.equal(groups[1].label, 'a.txt');
  assert.equal(groups[1].folderLike, false);
});

test('byte progress follows confirmed bytes and empty directories do not invent bytes', () => {
  const items = [
    file('a', '目录/一.txt', {
      batchId: 'b',
      status: 'uploading',
      size: 1000,
      confirmedBytes: 250,
      progress: 25,
      rate: { bytes: 250, startedAt: 0, speedBps: 500 },
    }),
    file('b', '目录/二.txt', {
      batchId: 'b',
      status: 'done',
      size: 1000,
      confirmedBytes: 1000,
      progress: 100,
    }),
    file('c', '目录/空', { batchId: 'b', directory: true, size: 0, status: 'waiting' }),
  ];
  const group = summarizeGroup('b', items);
  assert.equal(group.totalBytes, 2000);
  assert.equal(group.confirmedBytes, 1250);
  assert.equal(group.progress, 62.5);
  assert.equal(group.remainingBytes, 750);
  assert.equal(group.done, 1);
  assert.equal(group.unfinished.length, 2);

  const dirs = summarizeGroup('empty', [
    file('d1', '空目录/A', { directory: true, size: 0, status: 'done' }),
    file('d2', '空目录/B', { directory: true, size: 0, status: 'paused' }),
  ]);
  assert.equal(dirs.totalBytes, 0);
  assert.equal(dirs.progress, null);
  assert.equal(dirs.doneRatio, 50);
  assert.equal(dirs.state, 'paused');
});

test('group actions exclude conflicts and completed items', () => {
  const items = [
    file('done', '目录/done.txt', {
      status: 'done',
      confirmedBytes: 1000,
      progress: 100,
    }),
    file('conflict', '目录/dup.txt', {
      status: 'failed',
      conflict: {
        target_id: 'n1',
        target_version: 1,
        can_replace: true,
        history_limit: 0,
      },
    }),
    file('failed', '目录/fail.txt', { status: 'failed', errorCode: 'NETWORK' }),
    file('paused', '目录/paused.txt', { status: 'paused' }),
    file('waiting', '目录/wait.txt', { status: 'waiting' }),
    file('active', '目录/upload.txt', { status: 'uploading' }),
  ];
  const group = summarizeGroup('b', items);
  assert.deepEqual(group.paused, ['paused']);
  assert.deepEqual(group.retryable, ['failed']);
  assert.deepEqual(group.conflictIds, ['conflict']);
  assert.deepEqual(group.pausable.sort(), ['active', 'waiting']);
  assert.deepEqual(group.unfinished.sort(), ['active', 'conflict', 'failed', 'paused', 'waiting']);
  assert.equal(group.done, 1);
  assert.equal(group.state, 'uploading');
  assert.equal(group.failedCount, 1);
  assert.equal(group.conflictCount, 1);
  assert.equal(group.unfinished.includes('done'), false);

  const conflictOnly = summarizeGroup('c', [
    file('c1', '目录/dup1.txt', {
      status: 'failed',
      conflict: {
        target_id: 'n1',
        target_version: 1,
        can_replace: false,
        history_limit: 0,
      },
    }),
    file('c2', '目录/dup2.txt', {
      status: 'failed',
      conflict: {
        target_id: 'n2',
        target_version: 1,
        can_replace: false,
        history_limit: 0,
      },
    }),
  ]);
  assert.equal(conflictOnly.state, 'conflict');
  assert.deepEqual(conflictOnly.retryable, []);
});

test('keep scope when one member remains and reserve 100% for committed groups', () => {
  const merging = file('a', 'project/notes.md', {
    batchId: 'open',
    status: 'completing',
    confirmedBytes: 1000,
  });
  const other = file('b', 'other/docs.md', { batchId: 'other' });
  const [remaining] = groupTransfers([merging, other], 'open');
  assert.equal(remaining.batchId, 'open');
  assert.equal(remaining.progress, 99);
  assert.deepEqual(remaining.unfinished, ['a']);
  assert.equal(groupTransfers([{ ...merging, status: 'done' }], 'open')[0].progress, 100);
});

test('recent batch speed uses confirmed-byte deltas over real time and clears when stale', () => {
  let samples = [];
  samples = recordConfirmedSample(samples, 0, 0);
  samples = recordConfirmedSample(samples, 500, 500);
  samples = recordConfirmedSample(samples, 1500, 1000);
  assert.equal(recentBatchSpeed(samples, 1000), 1500);
  assert.equal(recentBatchSpeed(samples, 2000), 750);
  assert.equal(recentBatchSpeed(samples, 1000 + GROUP_RATE_WINDOW_MS + 1), 0);
  assert.equal(recordConfirmedSample(samples, 1500, 2000).length, samples.length);
  const reset = recordConfirmedSample(samples, 100, 2000);
  assert.deepEqual(reset, [{ at: 2000, bytes: 100 }]);
});

test('initial fallback uses per-item rates and excludes paused items', () => {
  const now = 2000;
  const items = [
    file('a', '目录/a', {
      status: 'uploading',
      size: 2000,
      confirmedBytes: 1000,
      rate: { bytes: 500, startedAt: 1000, speedBps: 500 },
    }),
    file('b', '目录/b', {
      status: 'uploading',
      size: 2000,
      confirmedBytes: 1000,
      rate: { bytes: 1000, startedAt: 0, speedBps: 400 },
    }),
    file('c', '目录/c', {
      status: 'paused',
      size: 2000,
      confirmedBytes: 1000,
      rate: { bytes: 500, startedAt: 1000, speedBps: 900 },
    }),
  ];
  assert.equal(groupSpeed(items, now), 900);
});

test('remaining time is localized', () => {
  assert.equal(formatRemainingTime(90, false), '剩余 1分30秒');
  assert.equal(formatRemainingTime(90, true), '1m 30s left');
  assert.equal(formatRemainingTime(3600, false), '剩余 1小时');
});

test('single-file and ZIP downloads stay outside upload batches', () => {
  const transfers = [
    file('u1', '项目/a.txt', { batchId: 'batch', status: 'uploading' }),
    file('u2', '项目/b.txt', { batchId: 'batch', status: 'queued' }),
    file('dl', '报告.pdf', {
      downloadId: 'node-report',
      batchId: 'batch',
      status: 'downloading',
      size: 4000,
      confirmedBytes: 1000,
      progress: 25,
    }),
    file('zip', '项目', {
      archiveIds: ['node-a', 'node-b'],
      batchId: 'batch',
      status: 'downloading',
    }),
  ];
  const groups = groupTransfers(transfers);
  assert.deepEqual(
    groups.map((group) => group.batchId),
    ['batch'],
  );
  assert.deepEqual(
    groups[0].items.map((item) => item.id),
    ['u1', 'u2'],
  );
  assert.deepEqual(groups[0].pausable, ['u1', 'u2']);
  assert.equal(groups[0].totalBytes, 2000);
  assert.deepEqual(groupTransfers([transfers[2], transfers[3]], 'batch'), []);
});
