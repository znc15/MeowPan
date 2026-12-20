import { api, ApiError } from '../lib/api';
import type { SetState } from '../lib/store';
import type { FileItem, Transfer } from '../lib/types';
import { formatError } from '../lib/i18n/errors';
import { transferTiming } from '../lib/transferTiming';

type Picker = (opts: { suggestedName: string }) => Promise<FileSystemFileHandle>;
type Status = Transfer['status'];
const records = new Map<string, FileDownload>();
const bufferLimit = 32 * 1024 * 1024;
let sequence = 0;
let account = 0;

export function browserDownload(id: string) {
  const a = document.createElement('a');
  a.href = api.files.downloadUrl(id);
  a.download = '';
  a.rel = 'noopener';
  a.click();
}

export async function startDownload(file: FileItem, set: SetState, en: boolean, native: boolean) {
  const picker = (window as Window & { showSaveFilePicker?: Picker }).showSaveFilePicker;
  // Browsers without a writable file stream must not buffer arbitrary large files.
  if (native || !file.version || (!picker && file.size > bufferLimit)) {
    browserDownload(file.id);
    return;
  }
  const session = account;
  let target: FileSystemFileHandle | undefined;
  if (picker) {
    try {
      target = await picker.call(window, { suggestedName: file.name });
    } catch (err) {
      if (session !== account || (err instanceof DOMException && err.name === 'AbortError')) return;
      browserDownload(file.id);
      return;
    }
  }
  if (session !== account) return;
  const item = new FileDownload(file, file.version, set, en, target);
  records.set(item.id, item);
  item.start();
}

class FileDownload {
  readonly id = 'download-' + ++sequence;
  status: Status = 'queued';
  private offset = 0;
  private request?: AbortController;
  private writer?: WritableStreamDefaultWriter<Uint8Array>;
  private parts: Blob[] = [];
  private saving = false;
  constructor(
    private readonly file: FileItem,
    private readonly version: number,
    private readonly set: SetState,
    private readonly en: boolean,
    private readonly target?: FileSystemFileHandle,
  ) {}

  start() {
    const { id: downloadId, name, size } = this.file;
    const row: Transfer = {
      id: this.id,
      name,
      size,
      downloadId,
      destination: this.target?.name,
      policyId: this.file.policyId,
      version: this.version,
      nodeId: downloadId,
      status: 'queued',
      confirmedBytes: 0,
      progress: 0,
    };
    this.set('transfers', (prev) => [row, ...prev]);
    this.set('transferMinimized', false);
    this.set('transferForceVisible', true);
    this.resume();
  }

  private update(status: Status, fields: Partial<Transfer> = {}) {
    const now = Date.now();
    this.status = status;
    const confirmedBytes = this.offset;
    const progress =
      status === 'done'
        ? 100
        : Math.min(99, Math.floor((100 * confirmedBytes) / Math.max(1, this.file.size)));
    this.set('transfers', (rows) =>
      rows.map((t) =>
        t.id === this.id
          ? {
              ...t,
              ...transferTiming(t, status, now),
              status,
              confirmedBytes,
              progress,
              rate: undefined,
              errorCode: undefined,
              errorMessage: undefined,
              ...fields,
            }
          : t,
      ),
    );
  }

  interrupt(status: 'paused' | 'waiting') {
    if (
      this.saving ||
      !(this.status === 'downloading' || this.status === 'waiting' || this.status === 'queued')
    )
      return;
    this.update(status);
    this.request?.abort();
  }

  private discard() {
    this.request?.abort();
    this.parts = [];
    if (this.writer) void this.writer.abort().catch(() => {});
    records.delete(this.id);
  }

  cancel() {
    if (this.saving) return;
    this.discard();
    this.update('canceled');
  }

  resume() {
    this.update(navigator.onLine ? 'downloading' : 'waiting');
    if (this.status === 'downloading' && !this.request) void this.read();
  }

  private async read() {
    const request = new AbortController();
    this.request = request;
    const { signal } = request;
    const { id, size, name } = this.file;
    let writing = false;
    try {
      if (this.target && !this.writer) {
        writing = true;
        const output = await this.target.createWritable();
        this.writer = output.getWriter();
        if (!records.has(this.id)) {
          await this.writer.abort();
          return;
        }
        writing = false;
      }
      signal.throwIfAborted();
      if (size > 0 && this.offset === size) {
        await this.finish(name);
        return;
      }
      const start = this.offset;
      const response = await api.files.downloadStream(id, this.version, start, size, signal);
      const range = response.headers.get('Content-Range');
      if (
        !response.body ||
        response.headers.get('ETag') !== `"${this.version}"` ||
        (response.status === 206
          ? range !== `bytes ${start}-${size - 1}/${size}`
          : response.status !== 200 || start !== 0)
      ) {
        throw new ApiError(412, {
          code: 'VERSION_CONFLICT',
          message: '下载版本不一致',
          retryable: false,
        });
      }

      const reader = response.body.getReader();
      const startedAt = performance.now();
      let last = startedAt;
      while (true) {
        const { value, done } = await reader.read();
        signal.throwIfAborted();
        if (done) break;
        if (this.offset + value.byteLength > size) throw new Error('Unexpected download length');
        writing = true;
        if (this.writer) await this.writer.write(value);
        else this.parts.push(new Blob([value]));
        // A pause may arrive during write(). Advance only after that write
        // succeeds; the next request waits for this reader to release its slot.
        this.offset += value.byteLength;
        writing = false;
        signal.throwIfAborted();
        const now = performance.now();
        if (now - last >= 250) {
          last = now;
          this.update('downloading', {
            rate: {
              bytes: this.offset,
              startedAt,
              speedBps: (1000 * (this.offset - start)) / (now - startedAt),
            },
          });
        }
      }
      if (this.offset !== size) throw new Error('Incomplete download');
      await this.finish(name);
    } catch (err) {
      if (!records.has(this.id)) return;
      if (writing || this.saving) {
        this.update('failed', {
          downloadExpired: true,
          errorMessage: this.en
            ? 'Could not save. Choose a different location.'
            : '保存失败，请另选位置重新下载',
        });
        this.discard();
      } else if (signal.aborted) {
        this.update(this.status);
      } else if (err instanceof ApiError && [403, 404, 410, 412, 416].includes(err.status)) {
        const changed = err.status === 412 || err.status === 416;
        this.update('failed', {
          downloadExpired: true,
          errorMessage: changed
            ? this.en
              ? 'File changed. Refresh and download again.'
              : '文件已变化，请刷新后重新下载'
            : formatError(this.en ? 'en-US' : 'zh-CN', err),
        });
        this.discard();
      } else if (this.offset === size && size > 0) {
        this.update('failed', {
          downloadExpired: true,
          errorMessage: this.en
            ? 'Incomplete response. Download again.'
            : '响应未正常结束，请重新下载',
        });
        this.discard();
      } else if (!navigator.onLine) {
        this.update('waiting');
      } else {
        this.update('failed', {
          errorMessage:
            err instanceof ApiError
              ? formatError(this.en ? 'en-US' : 'zh-CN', err)
              : this.en
                ? 'Download interrupted. Retry to resume.'
                : '下载中断，重试可继续',
        });
      }
    } finally {
      request.abort();
      this.request = undefined;
      if (this.status === 'downloading' && records.has(this.id)) void this.read();
    }
  }

  private async finish(name: string) {
    this.saving = true;
    this.update('completing');
    if (this.writer) {
      await this.writer.close();
    } else {
      const url = URL.createObjectURL(new Blob(this.parts, { type: 'application/octet-stream' }));
      const a = document.createElement('a');
      a.href = url;
      a.download = name;
      a.click();
      window.setTimeout(() => URL.revokeObjectURL(url), 60000);
    }
    this.parts = [];
    if (records.delete(this.id)) this.update('done', { browserSave: !this.writer });
  }
}

export function pauseDownloads(ids: string[]) {
  for (const id of ids) records.get(id)?.interrupt('paused');
}

export function resumeDownloads(ids: string[]) {
  for (const id of ids) {
    const item = records.get(id);
    if (item?.status === 'paused') item.resume();
  }
}

export function retryDownloads(ids: string[]) {
  for (const id of ids) {
    const item = records.get(id);
    if (item?.status === 'failed') item.resume();
  }
}

export function cancelDownloads(ids: string[]) {
  for (const id of ids) records.get(id)?.cancel();
}

export function dismissDownloads(ids: string[], set: SetState) {
  cancelDownloads(ids);
  const removing = new Set(ids);
  set('transfers', (rows) => rows.filter((t) => !removing.has(t.id)));
}

export function watchDownloads() {
  const offline = () => {
    for (const item of records.values())
      if (item.status === 'downloading') item.interrupt('waiting');
  };
  const online = () => {
    for (const item of records.values()) if (item.status === 'waiting') item.resume();
  };
  window.addEventListener('offline', offline);
  window.addEventListener('online', online);
  return () => {
    account++;
    window.removeEventListener('offline', offline);
    window.removeEventListener('online', online);
    cancelDownloads([...records.keys()]);
    records.clear();
  };
}
