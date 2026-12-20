export type DroppedEntry = { file: File; path: string } | { directory: string };

const BATCH_LIMIT = 8;

function validateSegment(segment: string): string {
  const trimmed = segment.trim();
  if (!trimmed || trimmed === '.' || trimmed === '..' || /[/\\]/.test(segment)) {
    throw new Error(`Invalid path segment: ${segment}`);
  }
  for (let i = 0; i < segment.length; i++) {
    const code = segment.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) {
      throw new Error(`Invalid path segment: ${segment}`);
    }
  }
  return segment;
}

function fallbackPath(file: File): string {
  const rel = file.webkitRelativePath;
  if (!rel) return validateSegment(file.name);
  if (rel.includes('\\')) throw new Error(`Invalid relative path: ${rel}`);
  return rel.split('/').map(validateSegment).join('/');
}

// Extract handles synchronously before the drop event finishes and the browser clears DataTransfer.
function extractHandles(transfer: DataTransfer): {
  entries: FileSystemEntry[];
  files: File[];
} {
  const entries: FileSystemEntry[] = [];
  const files: File[] = [];
  const items = transfer.items;

  if (!items?.length) {
    files.push(...Array.from(transfer.files ?? []));
    return { entries, files };
  }

  let fileIndex = 0;
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (item.kind !== 'file') continue;
    const index = fileIndex++;
    const entry = item.webkitGetAsEntry?.() ?? null;
    if (entry) {
      if (entry.isFile || entry.isDirectory) entries.push(entry);
      continue;
    }
    const file = item.getAsFile?.() ?? transfer.files?.[index] ?? null;
    if (!file) {
      throw new Error('Failed to read dropped item: file handle is unavailable');
    }
    files.push(file);
  }

  return { entries, files };
}

function withSignal<T>(
  signal: AbortSignal,
  run: (resolve: (value: T) => void, reject: (reason?: unknown) => void) => void,
): Promise<T> {
  signal.throwIfAborted();
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(signal.reason);
    signal.addEventListener('abort', onAbort, { once: true });
    const done =
      <A>(fn: (arg: A) => void) =>
      (arg: A) => {
        signal.removeEventListener('abort', onAbort);
        fn(arg);
      };
    try {
      run(done(resolve), done(reject));
    } catch (err) {
      signal.removeEventListener('abort', onAbort);
      reject(err);
    }
  });
}

async function readDirectory(
  dir: FileSystemDirectoryEntry,
  signal: AbortSignal,
): Promise<FileSystemEntry[]> {
  const reader = dir.createReader();
  const entries: FileSystemEntry[] = [];
  for (;;) {
    signal.throwIfAborted();
    const batch = await withSignal<FileSystemEntry[]>(signal, (resolve, reject) =>
      reader.readEntries(resolve, reject),
    );
    if (batch.length === 0) return entries;
    for (const item of batch) entries.push(item);
  }
}

export async function readDrop(
  transfer: DataTransfer,
  signal: AbortSignal,
  onProgress?: (count: number) => void,
): Promise<DroppedEntry[]> {
  signal.throwIfAborted();
  const { entries, files } = extractHandles(transfer);

  const readyFiles = files.map((file) => ({ file, path: fallbackPath(file) }));
  const pending = entries.map((entry) => ({ entry, path: validateSegment(entry.name) }));

  const results: DroppedEntry[] = [];
  for (const item of readyFiles) {
    signal.throwIfAborted();
    results.push(item);
    onProgress?.(results.length);
  }
  signal.throwIfAborted();

  let failed = false;
  for (let i = 0; i < pending.length;) {
    signal.throwIfAborted();
    const batch = pending.slice(i, i + BATCH_LIMIT);
    i += batch.length;
    await Promise.all(
      batch.map(async ({ entry, path }) => {
        try {
          if (entry.isDirectory) {
            const children = await readDirectory(entry as FileSystemDirectoryEntry, signal);
            if (failed) return;
            signal.throwIfAborted();
            if (children.length === 0) {
              results.push({ directory: path });
              onProgress?.(results.length);
              signal.throwIfAborted();
              return;
            }
            for (const child of children) {
              if (child.isFile || child.isDirectory) {
                pending.push({ entry: child, path: `${path}/${validateSegment(child.name)}` });
              }
            }
          } else if (entry.isFile) {
            const file = await withSignal<File>(signal, (resolve, reject) =>
              (entry as FileSystemFileEntry).file(resolve, reject),
            );
            if (failed) return;
            signal.throwIfAborted();
            results.push({ file, path });
            onProgress?.(results.length);
            signal.throwIfAborted();
          }
        } catch (err) {
          failed = true;
          throw err;
        }
      }),
    );
  }

  return results;
}
