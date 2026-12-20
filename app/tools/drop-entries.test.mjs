import assert from 'node:assert/strict';
import test from 'node:test';
import { readDrop } from '../src/features/dropEntries.ts';

function trackedFile(name, webkitRelativePath) {
  const file = new File(['sample'], name, { type: 'text/plain', lastModified: 1728000000000 });
  if (webkitRelativePath !== undefined) {
    Object.defineProperty(file, 'webkitRelativePath', { value: webkitRelativePath });
  }
  for (const method of ['arrayBuffer', 'text', 'stream', 'slice', 'bytes']) {
    if (method in file) {
      Object.defineProperty(file, method, {
        value() {
          throw new Error(`Unexpected file content read via ${method}() for ${name}`);
        },
      });
    }
  }
  return file;
}

function fileEntry(name, opts = {}) {
  const file = opts.file ?? trackedFile(name);
  return {
    isFile: true,
    isDirectory: false,
    name,
    fullPath: `/${name}`,
    file(onSuccess, onError) {
      opts.onStart?.();
      if (opts.tracker) {
        opts.tracker.active++;
        opts.tracker.peak = Math.max(opts.tracker.peak, opts.tracker.active);
      }
      if (opts.hang) return;
      const done = () => {
        if (opts.tracker) opts.tracker.active--;
        if (opts.error) onError?.(opts.error);
        else onSuccess(file);
      };
      if (opts.delayMs) setTimeout(done, opts.delayMs);
      else queueMicrotask(done);
    },
  };
}

function dirEntry(name, children, opts = {}) {
  const batchSize = opts.batchSize ?? 100;
  const batches =
    opts.batches ??
    (() => {
      const list = [];
      for (let i = 0; i < children.length; i += batchSize)
        list.push(children.slice(i, i + batchSize));
      list.push([]);
      return list;
    })();
  const stats = opts.stats ?? { readCalls: 0, readers: 0 };
  return {
    isFile: false,
    isDirectory: true,
    name,
    fullPath: `/${name}`,
    stats,
    createReader() {
      stats.readers++;
      if (opts.createError) throw opts.createError;
      let cursor = 0;
      return {
        readEntries(onSuccess, onError) {
          const index = cursor++;
          stats.readCalls++;
          opts.onBatch?.(index);
          if (opts.tracker) {
            opts.tracker.active++;
            opts.tracker.peak = Math.max(opts.tracker.peak, opts.tracker.active);
          }
          if (opts.hangBatch === index) return;
          const done = () => {
            if (opts.tracker) opts.tracker.active--;
            if (opts.errorBatch === index) {
              onError?.(
                opts.error ?? new DOMException('Directory read failed', 'NotReadableError'),
              );
            } else {
              onSuccess(batches[index] ?? []);
            }
          };
          if (opts.delayMs) setTimeout(done, opts.delayMs);
          else queueMicrotask(done);
        },
      };
    },
  };
}

function transferOf({ items = [], files = [] } = {}) {
  const itemList = [...items];
  const fileList = [...files];
  return {
    items: itemList,
    files: fileList,
    clear() {
      itemList.length = 0;
      fileList.length = 0;
    },
  };
}

function entryItem(entry) {
  return { kind: 'file', type: '', webkitGetAsEntry: () => entry, getAsFile: () => null };
}

function sortEntries(entries) {
  return [...entries].sort((a, b) => {
    const keyA = 'path' in a ? `f:${a.path}` : `d:${a.directory}`;
    const keyB = 'path' in b ? `f:${b.path}` : `d:${b.directory}`;
    return keyA < keyB ? -1 : keyA > keyB ? 1 : 0;
  });
}

test('reads 200+ items across multiple batches with bounded concurrency and no content reads', async () => {
  const tracker = { active: 0, peak: 0 };
  const rootStats = { readCalls: 0, readers: 0 };
  const subStats = { readCalls: 0, readers: 0 };

  const files = Array.from({ length: 235 }, (_, i) =>
    fileEntry(`file-${String(i).padStart(3, '0')}.txt`, { delayMs: 2, tracker }),
  );
  const subFiles = Array.from({ length: 80 }, (_, i) =>
    fileEntry(`sub-${String(i).padStart(2, '0')}.bin`, { delayMs: 1, tracker }),
  );
  const uneven = dirEntry('uneven', [], {
    batches: [subFiles.slice(0, 35), subFiles.slice(35, 70), subFiles.slice(70), []],
    delayMs: 2,
    tracker,
    stats: subStats,
  });
  const root = dirEntry('bulk', [...files, uneven], { delayMs: 2, tracker, stats: rootStats });

  const transfer = transferOf({ items: [entryItem(root)] });
  const progress = [];
  const pending = readDrop(transfer, new AbortController().signal, (n) => progress.push(n));
  transfer.clear();

  const entries = await pending;
  const total = 235 + 80;
  assert.equal(entries.length, total);
  assert.equal(rootStats.readers, 1);
  assert.equal(rootStats.readCalls, 4);
  assert.equal(subStats.readers, 1);
  assert.equal(subStats.readCalls, 4);
  assert.deepEqual(
    progress,
    Array.from({ length: total }, (_, i) => i + 1),
  );
  assert.ok(tracker.peak > 1 && tracker.peak <= 8, `peak concurrency=${tracker.peak}`);

  const paths = new Set(entries.map((e) => ('path' in e ? e.path : '')));
  assert.equal(paths.size, total);
  assert.ok(paths.has('bulk/file-000.txt'));
  assert.ok(paths.has('bulk/file-100.txt'));
  assert.ok(paths.has('bulk/file-234.txt'));
  assert.ok(paths.has('bulk/uneven/sub-79.bin'));
});

test('reads a single root directory with 1 to 7 children without skipping dynamic queue items', async () => {
  for (const count of [1, 3, 7]) {
    const childFiles = Array.from({ length: count }, (_, i) => trackedFile(`c-${i}.txt`));
    const root = dirEntry(
      'single',
      childFiles.map((file, i) => fileEntry(`c-${i}.txt`, { file })),
    );
    const transfer = transferOf({ items: [entryItem(root)] });
    const progress = [];
    const entries = sortEntries(
      await readDrop(transfer, new AbortController().signal, (n) => progress.push(n)),
    );
    assert.deepEqual(
      entries,
      childFiles.map((file, i) => ({ file, path: `single/c-${i}.txt` })),
    );
    assert.deepEqual(
      progress,
      Array.from({ length: count }, (_, i) => i + 1),
    );
  }

  // Single root directory expanding through multiple small levels (< BATCH_LIMIT)
  const leafFile = trackedFile('deep.txt');
  const nested = dirEntry('root', [
    dirEntry('sub', [fileEntry('deep.txt', { file: leafFile }), dirEntry('empty', [])]),
  ]);
  const entries = sortEntries(
    await readDrop(transferOf({ items: [entryItem(nested)] }), new AbortController().signal),
  );
  assert.deepEqual(entries, [
    { directory: 'root/sub/empty' },
    { file: leafFile, path: 'root/sub/deep.txt' },
  ]);
});

test('handles mixed root, non-file items, and synchronous DataTransfer extraction', async () => {
  const rootFile = trackedFile('readme.md');
  const nestedA = trackedFile('a.txt');
  const nestedB = trackedFile('b.txt');

  const transfer = transferOf({
    items: [
      {
        kind: 'string',
        type: 'text/plain',
        webkitGetAsEntry() {
          throw new Error('non-file item must be ignored');
        },
        getAsFile: () => null,
      },
      entryItem(fileEntry('readme.md', { file: rootFile })),
      entryItem(
        dirEntry('docs', [
          fileEntry('a.txt', { file: nestedA }),
          dirEntry('nested', [fileEntry('b.txt', { file: nestedB })]),
        ]),
      ),
      entryItem(dirEntry('empty-root', [])),
    ],
    files: [trackedFile('unused.bin')],
  });

  const progress = [];
  const pending = readDrop(transfer, new AbortController().signal, (n) => progress.push(n));
  transfer.clear();

  assert.deepEqual(sortEntries(await pending), [
    { directory: 'empty-root' },
    { file: nestedA, path: 'docs/a.txt' },
    { file: nestedB, path: 'docs/nested/b.txt' },
    { file: rootFile, path: 'readme.md' },
  ]);
  assert.deepEqual(progress, [1, 2, 3, 4]);
});

test('preserves same-name nesting and sibling duplicate names', async () => {
  const deep = trackedFile('dup.txt');
  const same = trackedFile('dup');
  const rootIdx = trackedFile('index.ts');
  const aIdx = trackedFile('index.ts');
  const bIdx = trackedFile('index.ts');

  const transfer = transferOf({
    items: [
      entryItem(
        dirEntry('dup', [
          dirEntry('dup', [fileEntry('dup.txt', { file: deep }), fileEntry('dup', { file: same })]),
          dirEntry('empty', [dirEntry('empty', [])]),
        ]),
      ),
      entryItem(fileEntry('index.ts', { file: rootIdx })),
      entryItem(dirEntry('pkg-a', [fileEntry('index.ts', { file: aIdx })])),
      entryItem(dirEntry('pkg-b', [fileEntry('index.ts', { file: bIdx })])),
    ],
  });

  assert.deepEqual(sortEntries(await readDrop(transfer, new AbortController().signal)), [
    { directory: 'dup/empty/empty' },
    { file: same, path: 'dup/dup/dup' },
    { file: deep, path: 'dup/dup/dup.txt' },
    { file: rootIdx, path: 'index.ts' },
    { file: aIdx, path: 'pkg-a/index.ts' },
    { file: bIdx, path: 'pkg-b/index.ts' },
  ]);
});

test('emits directory entries only for leaf empty directories without trailing slashes', async () => {
  const keep = trackedFile('keep.txt');
  const transfer = transferOf({
    items: [
      entryItem(dirEntry('alone', [])),
      entryItem(dirEntry('chain', [dirEntry('mid', [dirEntry('leaf', [])])])),
      entryItem(dirEntry('mixed', [fileEntry('keep.txt', { file: keep }), dirEntry('empty', [])])),
    ],
  });

  const progress = [];
  const entries = sortEntries(
    await readDrop(transfer, new AbortController().signal, (n) => progress.push(n)),
  );
  assert.deepEqual(progress, [1, 2, 3, 4]);
  assert.deepEqual(entries, [
    { directory: 'alone' },
    { directory: 'chain/mid/leaf' },
    { directory: 'mixed/empty' },
    { file: keep, path: 'mixed/keep.txt' },
  ]);
});

test('falls back to getAsFile and transfer.files when webkitGetAsEntry is unavailable', async () => {
  // 1. No webkitGetAsEntry -> getAsFile()
  {
    const f1 = trackedFile('one.txt');
    const f2 = trackedFile('two.txt', 'rel/sub/two.txt');
    const transfer = transferOf({
      items: [
        { kind: 'string', type: 'text/plain', getAsFile: () => null },
        { kind: 'file', type: 'text/plain', getAsFile: () => f1 },
        { kind: 'file', type: 'text/plain', getAsFile: () => f2 },
      ],
      files: [trackedFile('unused.txt')],
    });
    const progress = [];
    const pending = readDrop(transfer, new AbortController().signal, (n) => progress.push(n));
    transfer.clear();
    assert.deepEqual(await pending, [
      { file: f1, path: 'one.txt' },
      { file: f2, path: 'rel/sub/two.txt' },
    ]);
    assert.deepEqual(progress, [1, 2]);
  }

  // 2. Mixed: entry + null entry falling back to getAsFile without reading folder placeholder in files
  {
    const inside = trackedFile('inside.txt');
    const loose = trackedFile('loose.txt');
    const transfer = transferOf({
      items: [
        entryItem(dirEntry('folder', [fileEntry('inside.txt', { file: inside })])),
        { kind: 'file', type: 'text/plain', webkitGetAsEntry: () => null, getAsFile: () => loose },
      ],
      files: [trackedFile('folder'), loose],
    });
    const pending = readDrop(transfer, new AbortController().signal);
    transfer.clear();
    assert.deepEqual(sortEntries(await pending), [
      { file: inside, path: 'folder/inside.txt' },
      { file: loose, path: 'loose.txt' },
    ]);
  }

  // 3. Mixed: entry + item with null entry & null getAsFile -> falls back by file index in transfer.files
  {
    const inside = trackedFile('inside.txt');
    const second = trackedFile('second.txt');
    const transfer = transferOf({
      items: [
        { kind: 'string', type: 'text/plain', getAsFile: () => null },
        entryItem(dirEntry('folder', [fileEntry('inside.txt', { file: inside })])),
        { kind: 'file', type: 'text/plain', webkitGetAsEntry: () => null, getAsFile: () => null },
      ],
      files: [trackedFile('folder'), second],
    });
    const pending = readDrop(transfer, new AbortController().signal);
    transfer.clear();
    assert.deepEqual(sortEntries(await pending), [
      { file: inside, path: 'folder/inside.txt' },
      { file: second, path: 'second.txt' },
    ]);
  }

  // 4. Mixed: item with null entry, null getAsFile, and no aligned transfer.files slot -> throws instead of dropping
  {
    const inside = trackedFile('inside.txt');
    const transfer = transferOf({
      items: [
        entryItem(dirEntry('folder', [fileEntry('inside.txt', { file: inside })])),
        { kind: 'file', type: 'text/plain', webkitGetAsEntry: () => null, getAsFile: () => null },
      ],
      files: [trackedFile('folder')],
    });
    await assert.rejects(
      () => readDrop(transfer, new AbortController().signal),
      /file handle is unavailable/,
    );
  }

  // 5. Empty items -> transfer.files
  {
    const a = trackedFile('a.pdf');
    const b = trackedFile('b.png');
    const transfer = transferOf({ items: [], files: [a, b] });
    const pending = readDrop(transfer, new AbortController().signal);
    transfer.clear();
    assert.deepEqual(await pending, [
      { file: a, path: 'a.pdf' },
      { file: b, path: 'b.png' },
    ]);
  }

  // 6. String items only -> empty result without touching transfer.files
  {
    const transfer = transferOf({
      items: [{ kind: 'string', type: 'text/uri-list', getAsFile: () => null }],
      files: [],
    });
    const progress = [];
    assert.deepEqual(
      await readDrop(transfer, new AbortController().signal, (n) => progress.push(n)),
      [],
    );
    assert.deepEqual(progress, []);
  }
});

test('throws explicitly on directory and file read failures', async () => {
  // Batch 1 readEntries error -> must throw, never emit fake empty directory
  {
    const err = new DOMException('Permission denied', 'NotReadableError');
    const transfer = transferOf({
      items: [entryItem(dirEntry('locked', [], { errorBatch: 0, error: err }))],
    });
    const progress = [];
    await assert.rejects(
      () => readDrop(transfer, new AbortController().signal, (n) => progress.push(n)),
      (actual) => actual === err,
    );
    assert.deepEqual(progress, []);
  }

  // Batch 2 readEntries error after 100 items -> must throw, never truncate silently
  {
    const batch1 = Array.from({ length: 100 }, (_, i) => fileEntry(`f-${i}.txt`));
    const err = new DOMException('Batch 2 failed', 'NotReadableError');
    const dir = dirEntry('partial', [], { batches: [batch1, []], errorBatch: 1, error: err });
    await assert.rejects(
      () => readDrop(transferOf({ items: [entryItem(dir)] }), new AbortController().signal),
      (actual) => actual === err,
    );
  }

  // Single fileEntry.file() failure -> must throw, never skip silently
  {
    const err = new DOMException('Unreadable file', 'NotReadableError');
    const dir = dirEntry('mixed-err', [
      fileEntry('good-1.txt'),
      fileEntry('broken.txt', { error: err, delayMs: 2 }),
      fileEntry('good-2.txt', { delayMs: 5 }),
    ]);
    await assert.rejects(
      () => readDrop(transferOf({ items: [entryItem(dir)] }), new AbortController().signal),
      (actual) => actual === err,
    );
  }

  // createReader synchronous error
  {
    const err = new Error('createReader failed');
    const dir = dirEntry('bad-open', [], { createError: err });
    await assert.rejects(
      () => readDrop(transferOf({ items: [entryItem(dir)] }), new AbortController().signal),
      (actual) => actual === err,
    );
  }
});

test('supports abort before start, while hanging, and mid-traversal', async () => {
  // Pre-aborted signal
  {
    const controller = new AbortController();
    controller.abort();
    let touched = false;
    const transfer = transferOf({
      items: [
        {
          kind: 'file',
          webkitGetAsEntry() {
            touched = true;
            return null;
          },
          getAsFile: () => null,
        },
      ],
    });
    await assert.rejects(
      () => readDrop(transfer, controller.signal),
      (err) => err instanceof DOMException && err.name === 'AbortError',
    );
    assert.equal(touched, false);
  }

  // Abort while readEntries or file() hangs
  {
    const controller = new AbortController();
    const hanging = dirEntry('hanging', [], {
      hangBatch: 0,
      onBatch: () => setTimeout(() => controller.abort(), 10),
    });
    await assert.rejects(
      () => readDrop(transferOf({ items: [entryItem(hanging)] }), controller.signal),
      (err) => err instanceof DOMException && err.name === 'AbortError',
    );
  }
  {
    const controller = new AbortController();
    const hanging = fileEntry('hanging.bin', {
      hang: true,
      onStart: () => setTimeout(() => controller.abort(), 10),
    });
    await assert.rejects(
      () => readDrop(transferOf({ items: [entryItem(hanging)] }), controller.signal),
      (err) => err instanceof DOMException && err.name === 'AbortError',
    );
  }

  // Abort mid-traversal in onProgress with custom reason -> skips remaining batches
  {
    const controller = new AbortController();
    const reason = new Error('user canceled');
    let started = 0;
    const children = Array.from({ length: 40 }, (_, i) =>
      fileEntry(`item-${i}.txt`, { delayMs: 5, onStart: () => started++ }),
    );
    const progress = [];
    await assert.rejects(
      () =>
        readDrop(
          transferOf({ items: [entryItem(dirEntry('cancel', children))] }),
          controller.signal,
          (n) => {
            progress.push(n);
            if (n === 3) controller.abort(reason);
          },
        ),
      (err) => err === reason,
    );
    const startedAtAbort = started;
    const progressAtAbort = progress.length;
    await new Promise((r) => setTimeout(r, 30));
    assert.equal(started, startedAtAbort);
    assert.equal(progress.length, progressAtAbort);
    assert.ok(started < 40, `expected remaining files skipped, started=${started}`);
  }

  // Abort between multi-batch readEntries calls
  {
    const controller = new AbortController();
    const stats = { readCalls: 0, readers: 0 };
    const batch1 = Array.from({ length: 100 }, (_, i) => fileEntry(`b1-${i}.txt`));
    const batch2 = Array.from({ length: 100 }, (_, i) => fileEntry(`b2-${i}.txt`));
    const dir = dirEntry('cancel-batch', [], {
      batches: [batch1, batch2, []],
      delayMs: 10,
      stats,
      onBatch: (index) => {
        if (index === 0) setTimeout(() => controller.abort(), 5);
      },
    });
    await assert.rejects(
      () => readDrop(transferOf({ items: [entryItem(dir)] }), controller.signal),
      (err) => err instanceof DOMException && err.name === 'AbortError',
    );
    await new Promise((r) => setTimeout(r, 25));
    assert.equal(stats.readCalls, 1);
  }
});

test('validates path segments while allowing valid dotfiles and Unicode names', async () => {
  for (const bad of [
    '',
    '   ',
    '.',
    '..',
    ' . ',
    ' .. ',
    'a/b',
    'a\\b',
    'nul\0.txt',
    'line\n.txt',
  ]) {
    await assert.rejects(
      () =>
        readDrop(transferOf({ items: [entryItem(fileEntry(bad))] }), new AbortController().signal),
      /Invalid path segment/,
    );
    await assert.rejects(
      () =>
        readDrop(
          transferOf({ items: [entryItem(dirEntry('ok', [fileEntry(bad)]))] }),
          new AbortController().signal,
        ),
      /Invalid path segment/,
    );
  }

  for (const badRel of [
    '../escape.txt',
    'dir//double.txt',
    '/leading.txt',
    'trailing/',
    'a\\b.txt',
  ]) {
    const f = trackedFile('ok.txt', badRel);
    await assert.rejects(
      () => readDrop(transferOf({ items: [], files: [f] }), new AbortController().signal),
      /Invalid (path segment|relative path)/,
    );
  }

  const dotfile = trackedFile('.gitignore');
  const doubleDot = trackedFile('v1..2.txt');
  const unicode = trackedFile('报告 (1).pdf');
  const entries = sortEntries(
    await readDrop(
      transferOf({
        items: [
          entryItem(fileEntry('.gitignore', { file: dotfile })),
          entryItem(fileEntry('v1..2.txt', { file: doubleDot })),
          entryItem(dirEntry('中文 目录', [fileEntry('报告 (1).pdf', { file: unicode })])),
        ],
      }),
      new AbortController().signal,
    ),
  );
  assert.deepEqual(entries, [
    { file: dotfile, path: '.gitignore' },
    { file: doubleDot, path: 'v1..2.txt' },
    { file: unicode, path: '中文 目录/报告 (1).pdf' },
  ]);
});
