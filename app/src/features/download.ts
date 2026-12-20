import { api, ApiError, formatApiErrorMessage } from '../lib/api';
import type { SetState } from '../lib/store';
import type { Transfer } from '../lib/types';

type SavePicker = (options: { suggestedName: string }) => Promise<{
  name: string;
  createWritable: () => Promise<WritableStream<Uint8Array>>;
}>;

let nextId = 0;
const active = new Map<string, AbortController>();

export function abortArchives() {
  for (const request of active.values()) request.abort();
}

export function cancelArchive(id: string, set: SetState, remove = false) {
  active.get(id)?.abort();
  if (remove) set('transfers', (rows) => rows.filter((t) => t.id !== id));
}

// ZIP size is unknown until the final directory has been received. Report bytes
// while streaming; a successful HTTP status alone does not complete a transfer.
export async function downloadArchive(
  ids: string[],
  name: string,
  set: SetState,
  en: boolean,
  retryId?: string,
) {
  const id = retryId ?? 'archive-' + ++nextId;
  if (!ids.length || active.has(id)) return;
  const request = new AbortController();
  const { signal } = request;
  active.set(id, request);
  const transfer: Transfer = {
    id,
    name,
    size: 0,
    progress: 0,
    status: 'downloading',
    archiveIds: ids,
  };
  function update(patch: Partial<Transfer>) {
    set('transfers', (rows) => rows.map((t) => (t.id === id ? { ...t, ...patch } : t)));
  }
  const picker = (window as Window & { showSaveFilePicker?: SavePicker }).showSaveFilePicker;
  let started = false;
  try {
    const destination = await picker?.call(window, { suggestedName: name });
    signal.throwIfAborted();
    transfer.destination = destination?.name;
    transfer.startedAt = transfer.runningSince = Date.now();
    started = true;
    set('transfers', (rows) => [transfer, ...rows.filter((t) => t.id !== id)]);
    set('transferMinimized', false);
    set('transferForceVisible', true);
    const response = await api.files.downloadArchive(ids, name, signal);
    if (!response.body || !response.headers.get('Content-Type')?.startsWith('application/zip'))
      throw new Error('Invalid ZIP response');
    let bytes = 0;
    let last = performance.now();
    const start = last;
    const body = response.body.pipeThrough(
      new TransformStream<Uint8Array, Uint8Array>({
        transform(chunk, controller) {
          bytes += chunk.byteLength;
          const now = performance.now();
          if (now - last >= 300) {
            last = now;
            update({
              confirmedBytes: bytes,
              rate: { bytes, startedAt: start, speedBps: (bytes * 1000) / (now - start) },
            });
          }
          controller.enqueue(chunk);
        },
      }),
    );
    if (destination) {
      const file = await destination.createWritable();
      await body.pipeTo(file, { signal });
    } else {
      const blob = await new Response(body, {
        headers: { 'Content-Type': 'application/zip' },
      }).blob();
      signal.throwIfAborted();
      const href = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = href;
      anchor.download = name;
      anchor.click();
      window.setTimeout(() => URL.revokeObjectURL(href), 60000);
    }
    update({
      status: 'done',
      elapsedMs: Date.now() - transfer.startedAt,
      runningSince: undefined,
      confirmedBytes: bytes,
      size: bytes,
      progress: 100,
      rate: undefined,
      browserSave: !destination,
    });
  } catch (e) {
    if (!started && (signal.aborted || (e instanceof DOMException && e.name === 'AbortError')))
      return;
    const canceled = signal.aborted;
    request.abort();
    const errorMessage = canceled
      ? undefined
      : e instanceof ApiError
        ? formatApiErrorMessage(e)
        : en
          ? 'Could not save ZIP. Try again.'
          : '压缩包未保存，请重试';
    const patch: Partial<Transfer> = {
      elapsedMs: transfer.startedAt ? Date.now() - transfer.startedAt : undefined,
      runningSince: undefined,
      status: canceled ? 'canceled' : 'failed',
      errorMessage,
      rate: undefined,
    };
    if (started || retryId) update(patch);
    else set('transfers', (rows) => [{ ...transfer, ...patch }, ...rows]);
  } finally {
    active.delete(id);
  }
}
