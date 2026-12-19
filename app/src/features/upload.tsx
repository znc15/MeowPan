import { classify } from '../lib/categories';
import { useCallback, useEffect, useMemo } from 'react';
import { api, ApiError, formatApiErrorMessage } from '../lib/api';
import { findChildFolder } from '../lib/browse';
import { useApp, type SetState } from '../lib/store';
import type { Transfer } from '../lib/types';

type ToastFn = (message: string, variant?: 'info' | 'error' | 'success') => void;

interface UploadRuntime {
  slots: number;
  refreshCategories: () => Promise<void>;
  set: SetState;
  toast: ToastFn;
  refreshFiles: () => Promise<void>;
  refreshUser: () => Promise<void>;
}

export interface UploadTransfer extends Transfer {
  cancelPending?: boolean;
}

interface UploadRecord {
  categoryId?: string;
  file: File;
  parentId: string;
  policyId?: string;
  resolveParent?: (signal: AbortSignal) => Promise<string>;
  source: string;
  uploadId?: string;
  idemKey?: string;
  queued?: boolean;
  controller?: AbortController;
  reconnect?: boolean;
  cancel?: 'keep' | 'remove';
  releasing?: boolean;
}

let runtime: UploadRuntime | null = null;
let owner = '';
let running = 0;
const uploadRecords = new Map<string, UploadRecord>();

// Only keep the session reference in this tab. A reload still requires the user
// to reselect the source file before sending any bytes.
function readSession(
  source: string,
): Pick<UploadRecord, 'uploadId' | 'idemKey' | 'parentId'> | null {
  try {
    return JSON.parse(sessionStorage.getItem(source) || 'null');
  } catch {
    return null;
  }
}

function saveSession(record: UploadRecord) {
  const { source, parentId, uploadId, idemKey } = record;
  try {
    if (uploadId || idemKey) {
      sessionStorage.setItem(source, JSON.stringify({ parentId, uploadId, idemKey }));
    } else {
      sessionStorage.removeItem(source);
    }
  } catch {
    // The in-memory queue remains resumable when session storage is disabled.
  }
}

function forgetSession(record: UploadRecord) {
  record.uploadId = undefined;
  record.idemKey = undefined;
  saveSession(record);
}

function formatSpeed(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '';
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s'];
  let value = bps;
  let idx = 0;
  while (value >= 1000 && idx < units.length - 1) {
    value /= 1000;
    idx += 1;
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[idx]}`;
}

function patchTransfer(id: string, partial: Partial<UploadTransfer>): void {
  runtime?.set('transfers', (prev) => prev.map((t) => (t.id === id ? { ...t, ...partial } : t)));
}

function removeTransfer(id: string): void {
  uploadRecords.delete(id);
  runtime?.set('transfers', (prev) => prev.filter((t) => t.id !== id));
}

function waitForNetwork(id: string, record: UploadRecord) {
  record.reconnect = true;
  record.queued = false;
  patchTransfer(id, {
    status: 'paused',
    speed: '',
    errorMessage: record.cancel ? '联网后取消上传' : '联网后自动续传',
  });
}

async function release(id: string, record: UploadRecord) {
  if (record.releasing || record.controller) return;
  if ((record.uploadId || record.idemKey) && !navigator.onLine) {
    waitForNetwork(id, record);
    return;
  }
  record.releasing = true;
  record.reconnect = false;
  try {
    if (record.uploadId) await api.uploads.cancel(record.uploadId);
    else if (record.idemKey) await api.uploads.cancelPending(record.idemKey);
  } catch (err) {
    if (!uploadRecords.has(id)) return;
    if (record.uploadId && err instanceof ApiError && err.status === 400) {
      const session = await api.uploads.get(record.uploadId).catch(() => undefined);
      if (session?.status === 'completed') {
        finishTransfer(id, record);
        void runtime?.refreshFiles();
        void runtime?.refreshUser();
        return;
      }
    }
    if (!navigator.onLine) {
      waitForNetwork(id, record);
      return;
    }
    if (!(err instanceof ApiError && err.code === 'RESOURCE_NOT_FOUND')) {
      record.reconnect = err instanceof TypeError;
      patchTransfer(id, {
        status: 'failed',
        errorMessage: err instanceof ApiError ? formatApiErrorMessage(err) : '取消失败，请重试',
      });
      runtime?.set('transferForceVisible', true);
      return;
    }
  } finally {
    record.releasing = false;
  }
  if (!uploadRecords.has(id)) return;
  const hadSession = Boolean(record.uploadId || record.idemKey);
  forgetSession(record);
  if (record.cancel === 'remove') removeTransfer(id);
  else {
    record.cancel = undefined;
    patchTransfer(id, {
      status: 'canceled',
      cancelPending: false,
      progress: 0,
      confirmedBytes: 0,
      uploadId: undefined,
      speed: '',
      errorMessage: undefined,
    });
  }
  if (hadSession && !running) void runtime?.refreshUser();
}

function finishTransfer(id: string, record: UploadRecord) {
  forgetSession(record);
  if (!uploadRecords.has(id)) return;
  if (record.cancel === 'remove') removeTransfer(id);
  else {
    uploadRecords.delete(id);
    patchTransfer(id, {
      status: 'done',
      progress: 100,
      confirmedBytes: record.file.size,
      speed: '',
      errorMessage: undefined,
      uploadId: undefined,
      cancelPending: false,
    });
  }
}

async function runUpload(id: string, record: UploadRecord) {
  record.queued = false;
  record.reconnect = false;
  const controller = new AbortController();
  record.controller = controller;
  const { signal } = controller;
  patchTransfer(id, {
    status: 'uploading',
    speed: record.uploadId ? '正在续传' : '连接中',
    errorMessage: undefined,
  });
  try {
    if (record.resolveParent) {
      record.parentId = await record.resolveParent(signal);
      record.resolveParent = undefined;
    }
    signal.throwIfAborted();
    const node = await api.uploads.uploadFileResumable(record.file, {
      parentId: record.parentId,
      policyId: record.policyId,
      uploadId: record.uploadId,
      idemKey: record.idemKey,
      signal,
      onCreateAttempt(key) {
        record.uploadId = undefined;
        record.idemKey = key;
        saveSession(record);
        patchTransfer(id, { uploadId: undefined, confirmedBytes: 0, progress: 0 });
      },
      onSessionCreated(uploadId) {
        record.uploadId = uploadId;
        record.idemKey = undefined;
        saveSession(record);
        patchTransfer(id, { uploadId });
      },
      onProgress(confirmedBytes, totalBytes, speedBps) {
        if (signal.aborted) return;
        patchTransfer(id, {
          confirmedBytes,
          progress: totalBytes ? Math.min(99, Math.round((confirmedBytes / totalBytes) * 100)) : 0,
          speed: formatSpeed(speedBps),
        });
      },
      onCompleting() {
        patchTransfer(id, { speed: '正在合并' });
      },
    });
    if (record.categoryId && uploadRecords.has(id)) {
      try {
        await classify(record.categoryId, [node.id]);
      } catch (e) {
        runtime?.toast('文件已上传，加入分类失败：' + formatApiErrorMessage(e), 'error');
      }
    }
    finishTransfer(id, record);
  } catch (err) {
    if (!uploadRecords.has(id) || record.cancel) return;
    if (signal.aborted || !navigator.onLine) {
      waitForNetwork(id, record);
      if (navigator.onLine) enqueue(id, record);
      return;
    }
    if (!record.uploadId && err instanceof ApiError && err.status < 500) forgetSession(record);
    record.reconnect = err instanceof TypeError;
    const message = record.reconnect ? '网络连接中断，请重试' : formatApiErrorMessage(err);
    patchTransfer(id, { status: 'failed', speed: '', errorMessage: message });
    runtime?.set('transferForceVisible', true);
  } finally {
    record.controller = undefined;
    if (record.cancel && uploadRecords.has(id)) await release(id, record);
  }
}

// Picks, folder batches and manual retries share the same file slots.
function pump() {
  if (!runtime || !navigator.onLine) return;
  for (const [id, record] of uploadRecords) {
    if (running >= runtime.slots) break;
    if (!record.queued || record.controller || record.cancel) continue;
    running++;
    void runUpload(id, record).finally(() => {
      running--;
      pump();
      if (!running && runtime && navigator.onLine) {
        void Promise.allSettled([
          runtime.refreshFiles(),
          runtime.refreshUser(),
          runtime.refreshCategories(),
        ]);
      }
    });
  }
}

function enqueue(id: string, record: UploadRecord) {
  if (!navigator.onLine) {
    waitForNetwork(id, record);
    return;
  }
  record.queued = true;
  record.reconnect = false;
  patchTransfer(id, { status: 'queued', speed: '', errorMessage: undefined });
}

export function watchUploadConnection() {
  function offline() {
    for (const [id, record] of uploadRecords) {
      if (record.queued || record.controller) {
        record.controller?.abort();
        waitForNetwork(id, record);
      }
    }
  }
  function online() {
    for (const [id, record] of uploadRecords) {
      if (!record.reconnect || record.controller) continue;
      if (record.cancel) void release(id, record);
      else enqueue(id, record);
    }
    pump();
  }
  window.addEventListener('offline', offline);
  window.addEventListener('online', online);
  return () => {
    window.removeEventListener('offline', offline);
    window.removeEventListener('online', online);
  };
}

export function cancelUpload(id: string, remove = false): void {
  const record = uploadRecords.get(id);
  if (!record) {
    if (remove) removeTransfer(id);
    return;
  }
  record.cancel = remove ? 'remove' : 'keep';
  record.queued = false;
  record.controller?.abort();
  patchTransfer(id, { status: 'paused', speed: '', errorMessage: '正在取消', cancelPending: true });
  void release(id, record);
}

export function cancelUploads(ids?: string[]): void {
  for (const id of ids ?? uploadRecords.keys()) cancelUpload(id, !ids);
}

export function cancelOrphanUploads(activeIds: Set<string>): void {
  for (const [id, record] of uploadRecords) {
    if (!activeIds.has(id) && !record.cancel) cancelUpload(id, true);
  }
}

export function retryUpload(id: string): boolean {
  const record = uploadRecords.get(id);
  if (!record) {
    runtime?.toast('请重新选择源文件', 'error');
    return false;
  }
  if (record.cancel) cancelUpload(id, record.cancel === 'remove');
  else if (!record.controller && !record.queued) {
    enqueue(id, record);
    pump();
  }
  return true;
}

export function dismissTransfer(id: string): void {
  cancelUpload(id, true);
}

export function triggerFilePicker(directory = false): void {
  const input = document.getElementById(directory ? 'hidden-directory-input' : 'hidden-file-input');
  if (input instanceof HTMLInputElement) input.click();
}

export function useUploadQueue() {
  const {
    state,
    set,
    toast,
    refreshFiles,
    refreshUser,
    categories: { refresh: refreshCategories },
  } = useApp();

  // Keep the module-level runtime in sync with the latest store callbacks.
  useEffect(() => {
    if (owner && owner !== state.user.id) {
      for (const record of uploadRecords.values()) record.controller?.abort();
      uploadRecords.clear();
      set('transfers', []);
      set('transferForceVisible', false);
    }
    owner = state.user.id ?? '';
    runtime = {
      set,
      toast,
      refreshFiles,
      refreshUser,
      refreshCategories,
      slots: state.workspacePrefs.upload_slots,
    };
    pump();
  }, [
    state.user.id,
    set,
    toast,
    refreshFiles,
    refreshUser,
    refreshCategories,
    state.workspacePrefs.upload_slots,
  ]);

  const startUploads = useCallback(
    (files: File[]): void => {
      if (files.length === 0) return;
      const targetFolderId = state.nav === 'files' ? state.currentFolderId : 'root';
      const policyId = state.manualPolicyId || undefined;
      const startedAt = Date.now();
      const items: Transfer[] = [];

      // A directory is created once, including when siblings start concurrently.
      const directories = new Map<string, Promise<string>>();
      for (const folder of state.files)
        if (folder.type === 'folder')
          directories.set(folder.parentId + '/' + folder.name, Promise.resolve(folder.id));
      async function resolve(parts: string[], signal: AbortSignal) {
        let parent = targetFolderId;
        for (const name of parts) {
          signal.throwIfAborted();
          if (!name || name === '.' || name === '..') throw Error('文件夹路径无效');
          const key = parent + '/' + name;
          let pending = directories.get(key);
          if (!pending) {
            pending = api.files
              .createFolder({ parent_id: parent, display_name: name, policy_id: policyId })
              .then((f) => f.id)
              .catch((e) => {
                directories.delete(key);
                throw e;
              });
            directories.set(key, pending);
          }
          try {
            parent = await pending;
          } catch (err) {
            if (!(err instanceof ApiError && err.code === 'NAME_CONFLICT')) throw err;
            // A sibling directory may be on another page or outside the current filter.
            const folder = await findChildFolder(parent, name, signal);
            if (!folder) throw err;
            directories.set(key, Promise.resolve(folder.id));
            parent = folder.id;
          }
        }
        return parent;
      }
      const existing = new Map(Array.from(uploadRecords, ([id, record]) => [record.source, id]));
      files.forEach((file, idx) => {
        const name = file.webkitRelativePath || file.name;
        const source =
          'meowpan_upload:' +
          JSON.stringify([
            state.user.id,
            targetFolderId,
            policyId,
            name,
            file.size,
            file.lastModified,
          ]);
        const previous = existing.get(source);
        if (previous) {
          const record = uploadRecords.get(previous);
          if (record && !record.controller && !record.queued && !record.cancel) {
            record.file = file;
            enqueue(previous, record);
          }
          return;
        }
        const id = `up-${startedAt}-${idx}-${Math.random().toString(16).slice(2, 6)}`;
        const parts = file.webkitRelativePath?.split('/').slice(0, -1);
        const saved = readSession(source);
        existing.set(source, id);
        uploadRecords.set(id, {
          categoryId: state.category?.id,
          file,
          source,
          queued: navigator.onLine,
          reconnect: !navigator.onLine,
          parentId: saved?.parentId || targetFolderId,
          uploadId: saved?.uploadId,
          idemKey: saved?.idemKey,
          policyId,
          resolveParent: !saved && parts?.length ? (signal) => resolve(parts, signal) : undefined,
        });
        items.push({
          id,
          name,
          uploadId: saved?.uploadId,
          size: file.size,
          confirmedBytes: 0,
          progress: 0,
          speed: '',
          status: navigator.onLine ? 'queued' : 'paused',
          errorMessage: navigator.onLine ? undefined : '联网后自动续传',
        });
      });

      set('transfers', (prev) => [...items, ...prev]);
      set('transferMinimized', state.workspacePrefs.minimize_uploads);
      set('transferForceVisible', true);
      pump();
    },
    [
      state.nav,
      state.files,
      state.currentFolderId,
      state.manualPolicyId,
      state.user.id,
      state.category?.id,
      state.workspacePrefs.minimize_uploads,
      set,
    ],
  );

  return useMemo(() => ({ startUploads }), [startUploads]);
}
