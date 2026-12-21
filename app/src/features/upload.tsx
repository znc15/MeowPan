import type { DroppedEntry } from './dropEntries';
import { formatError } from '../lib/i18n/errors';
import type { Locale } from '../lib/i18n';
import { classify } from '../lib/categories';
import { useCallback, useEffect, useMemo } from 'react';
import { api, ApiError, formatApiErrorMessage, type UploadResolution } from '../lib/api';
import { findChildFolder, folderPath } from '../lib/browse';
import { transferTiming } from '../lib/transferTiming';
import { sendDesktopNotification } from '../lib/desktopNotify';
import { useApp, type SetState } from '../lib/store';
import type { Transfer } from '../lib/types';
import { isNonChineseLocale } from '../lib/appearance';

type ToastFn = (message: string, variant?: 'info' | 'error' | 'success') => void;

interface UploadRuntime {
  locale: Locale;
  slots: number;
  refreshCategories: () => Promise<void>;
  set: SetState;
  toast: ToastFn;
  refreshFiles: () => Promise<void>;
  refreshUser: () => Promise<void>;
}

interface UploadRecord {
  categoryId?: string;
  // Empty directories use the same scheduler but have no upload session.
  file: File | null;
  parentId: string;
  policyId?: string;
  resolveParent?: (signal: AbortSignal) => Promise<string>;
  source: string;
  uploadId?: string;
  batchId?: string;
  resolution?: UploadResolution;
  conflict?: Transfer['conflict'];
  idemKey?: string;
  status: Transfer['status'];
  controller?: AbortController;
  retryOnReconnect?: boolean;
  cancel?: 'keep' | 'remove';
  releasing?: boolean;
}

let runtime: UploadRuntime | null = null;
let owner = '';
const running = new Set<UploadRecord>();
const uploadRecords = new Map<string, UploadRecord>();
let batchDoneCount = 0;
let batchFailedCount = 0;
let lastDoneName = '';
let lastFailedName = '';

// Keep session and batch references in this tab. A reload still requires the user
// to reselect the source file before sending any bytes.
function readSession(
  source: string,
): Pick<UploadRecord, 'uploadId' | 'batchId' | 'idemKey' | 'parentId' | 'resolution'> | null {
  try {
    return JSON.parse(sessionStorage.getItem(source) || 'null');
  } catch {
    return null;
  }
}

function saveSession(record: UploadRecord) {
  const { source, parentId, uploadId, batchId, idemKey, resolution } = record;
  try {
    if (uploadId || idemKey) {
      sessionStorage.setItem(
        source,
        JSON.stringify({ parentId, uploadId, batchId, idemKey, resolution }),
      );
    } else {
      sessionStorage.removeItem(source);
    }
  } catch {
    // The in-memory queue remains resumable when session storage is disabled.
  }
}

function forgetSession(record: UploadRecord) {
  if (!record.file) return;
  record.uploadId = undefined;
  record.idemKey = undefined;
  saveSession(record);
}

function patchTransfer(id: string, partial: Partial<Transfer>): void {
  runtime?.set('transfers', (prev) => prev.map((t) => (t.id === id ? { ...t, ...partial } : t)));
}

// Update the scheduler synchronously, then publish the whole batch in one store update.
function transition(ids: string[], status: Transfer['status'], patch?: Partial<Transfer>) {
  if (!ids.length) return;
  const now = Date.now();
  const changed = new Set(ids);
  for (const id of changed) {
    const record = uploadRecords.get(id);
    if (record) record.status = status;
  }
  runtime?.set('transfers', (prev) =>
    prev.map((t) =>
      changed.has(t.id)
        ? {
            ...t,
            ...transferTiming(t, status, now),
            status,
            inFlightBytes: 0,
            rate: undefined,
            errorMessage: undefined,
            errorCode: undefined,
            conflict: undefined,
            ...patch,
          }
        : t,
    ),
  );
}

function removeTransfer(id: string): void {
  uploadRecords.delete(id);
  runtime?.set('transfers', (prev) => prev.filter((t) => t.id !== id));
}

async function release(id: string, record: UploadRecord) {
  if (record.releasing || record.controller) return;
  if ((record.uploadId || record.idemKey) && !navigator.onLine) {
    transition([id], 'waiting');
    return;
  }
  record.releasing = true;
  record.retryOnReconnect = false;
  try {
    if (record.uploadId) await api.uploads.cancel(record.uploadId);
    else if (record.idemKey) await api.uploads.cancelPending(record.idemKey);
  } catch (err) {
    if (!uploadRecords.has(id)) return;
    if (record.uploadId && err instanceof ApiError && err.status === 400) {
      const session = await api.uploads.get(record.uploadId).catch(() => undefined);
      if (!uploadRecords.has(id)) return;
      if (session?.status === 'completed') {
        finishTransfer(id, record, session.result_node_id);
        void runtime?.refreshFiles();
        void runtime?.refreshUser();
        return;
      }
    }
    if (!navigator.onLine) {
      transition([id], 'waiting');
      return;
    }
    if (!(err instanceof ApiError && err.code === 'RESOURCE_NOT_FOUND')) {
      record.retryOnReconnect = err instanceof TypeError;
      transition([id], 'failed', {
        errorCode: err instanceof ApiError ? err.code : 'CANCEL_FAILED',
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
    transition([id], 'canceled', {
      cancelPending: false,
      progress: 0,
      confirmedBytes: 0,
      inFlightBytes: 0,
      uploadId: undefined,
      upload: undefined,
      elapsedMs: undefined,
      startedAt: undefined,
    });
  }
  if (hadSession && !running.size) void runtime?.refreshUser();
}

function finishTransfer(id: string, record: UploadRecord, nodeId?: string) {
  if (!uploadRecords.has(id)) return;
  forgetSession(record);
  if (record.cancel === 'remove') removeTransfer(id);
  else {
    uploadRecords.delete(id);
    batchDoneCount++;
    lastDoneName = record.file?.name ?? '';
    transition([id], 'done', {
      nodeId,
      progress: 100,
      confirmedBytes: record.file?.size ?? 0,
      inFlightBytes: 0,
      uploadId: undefined,
      cancelPending: false,
    });
  }
}

async function runUpload(id: string, record: UploadRecord) {
  record.retryOnReconnect = false;
  const controller = new AbortController();
  record.controller = controller;
  const { signal } = controller;
  let baseline: { bytes: number; at: number } | undefined;
  transition([id], 'uploading');
  try {
    if (record.resolveParent) {
      record.parentId = await record.resolveParent(signal);
      record.resolveParent = undefined;
    }
    signal.throwIfAborted();
    const node = record.file
      ? await api.uploads.uploadFileResumable(record.file, {
          parentId: record.parentId,
          policyId: record.policyId,
          uploadId: record.uploadId,
          idemKey: record.idemKey,
          batchId: record.batchId,
          resolution: record.resolution,
          signal,
          onCreateAttempt(key) {
            record.uploadId = undefined;
            record.idemKey = key;
            saveSession(record);
            patchTransfer(id, {
              uploadId: undefined,
              upload: undefined,
              confirmedBytes: 0,
              progress: 0,
            });
          },
          onSessionCreated(uploadId) {
            if (!uploadRecords.has(id)) return;
            record.uploadId = uploadId;
            record.idemKey = undefined;
            saveSession(record);
            patchTransfer(id, { uploadId });
          },
          onProgress(confirmedBytes, totalBytes, speedBps, upload, inFlightBytes) {
            if (signal.aborted) return;
            const inFlight = Math.max(0, inFlightBytes ?? 0);
            const liveBytes = totalBytes
              ? Math.min(totalBytes, confirmedBytes + inFlight)
              : confirmedBytes + inFlight;
            // The first receipt describes the parts already present before this attempt.
            baseline ??= { bytes: confirmedBytes, at: performance.now() };
            const computedProgress = totalBytes
              ? Math.min(99, Math.round((liveBytes / totalBytes) * 100))
              : 0;
            runtime?.set('transfers', (prev) =>
              prev.map((t) =>
                t.id === id
                  ? {
                      ...t,
                      upload,
                      confirmedBytes,
                      inFlightBytes: inFlight,
                      progress:
                        t.status === 'uploading'
                          ? Math.max(t.progress, computedProgress)
                          : computedProgress,
                      rate: {
                        bytes: Math.max(0, liveBytes - baseline!.bytes),
                        startedAt: baseline!.at,
                        speedBps,
                      },
                    }
                  : t,
              ),
            );
          },
          onCompleting() {
            transition([id], 'completing', {
              inFlightBytes: 0,
              confirmedBytes: record.file?.size ?? 0,
              progress: 99,
            });
          },
        })
      : { id: record.parentId };
    if (record.file && 'display_name' in node && node.display_name !== record.file.name) {
      const actual = node.display_name;
      runtime?.set('transfers', (prev) =>
        prev.map((t) =>
          t.id === id ? { ...t, name: t.name.slice(0, t.name.lastIndexOf('/') + 1) + actual } : t,
        ),
      );
    }
    if (record.categoryId && uploadRecords.has(id)) {
      try {
        await classify(record.categoryId, [node.id]);
      } catch (e) {
        if (uploadRecords.has(id) && runtime) {
          const message = isNonChineseLocale(runtime.locale)
            ? (record.file ? 'File uploaded' : 'Folder created') +
              ', but adding it to the category failed: '
            : (record.file ? '文件已上传' : '已创建文件夹') + '，加入分类失败：';
          runtime.toast(message + formatError(runtime.locale, e), 'error');
        }
      }
    }
    finishTransfer(id, record, node.id);
  } catch (err) {
    // Pause, resume and offline events already chose the next state, even if
    // the aborted request settles after the user has pressed Resume.
    if (!uploadRecords.has(id) || record.cancel || signal.aborted) return;
    if (!navigator.onLine) {
      transition([id], 'waiting');
      return;
    }
    if (!record.uploadId && err instanceof ApiError && err.status < 500) forgetSession(record);
    if (
      err instanceof ApiError &&
      (err.code === 'NAME_CONFLICT' || err.code === 'VERSION_CONFLICT')
    ) {
      const changed = record.resolution?.conflict === 'replace';
      record.resolution = undefined;
      if (record.uploadId) saveSession(record);
      const target = err.params;
      if (
        err.code === 'NAME_CONFLICT' &&
        record.file &&
        !record.resolveParent &&
        typeof target?.target_id === 'string' &&
        typeof target.target_version === 'number'
      ) {
        record.conflict = {
          changed,
          target_id: target.target_id,
          target_version: target.target_version,
          can_replace: target.can_replace === true,
          history_limit: typeof target.history_limit === 'number' ? target.history_limit : 0,
        };
      }
    }
    record.retryOnReconnect = err instanceof TypeError;
    batchFailedCount++;
    lastFailedName = record.file?.name ?? '';
    transition([id], 'failed', {
      conflict: record.conflict,
      errorCode:
        err instanceof ApiError ? err.code : record.retryOnReconnect ? 'NETWORK' : undefined,
      errorMessage: record.conflict
        ? undefined
        : record.retryOnReconnect
          ? '网络连接中断，请重试'
          : formatApiErrorMessage(err),
    });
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
    if (running.size >= runtime.slots) break;
    if (record.status !== 'queued' || record.controller || record.cancel) continue;
    running.add(record);
    void runUpload(id, record).finally(() => {
      if (!running.delete(record)) return;
      pump();
      if (!running.size && runtime && navigator.onLine) {
        const done = batchDoneCount;
        const failed = batchFailedCount;
        const doneName = lastDoneName;
        const failedName = lastFailedName;
        batchDoneCount = 0;
        batchFailedCount = 0;
        lastDoneName = '';
        lastFailedName = '';
        if (done > 0 || failed > 0) {
          const en = runtime.locale !== 'zh-CN' && runtime.locale !== 'zh-TW';
          if (failed > 0 && done === 0) {
            sendDesktopNotification({
              title: en ? 'Upload failed' : '上传失败',
              body:
                failed === 1 && failedName
                  ? failedName
                  : en
                    ? `${failed} upload${failed === 1 ? '' : 's'} failed`
                    : `${failed} 个文件上传失败`,
              tag: 'meowpan-upload-batch',
            });
          } else if (failed > 0) {
            sendDesktopNotification({
              title: en ? 'Upload batch finished with errors' : '上传任务已完成（含失败项）',
              body: en
                ? `${done} succeeded / ${failed} failed`
                : `成功 ${done} 项 / 失败 ${failed} 项`,
              tag: 'meowpan-upload-batch',
            });
          } else {
            sendDesktopNotification({
              title: en ? 'Upload complete' : '上传完成',
              body:
                done === 1 && doneName
                  ? doneName
                  : en
                    ? `${done} file${done === 1 ? '' : 's'} uploaded`
                    : `已完成 ${done} 个文件上传`,
              tag: 'meowpan-upload-batch',
            });
          }
        }
        void Promise.allSettled([
          runtime.refreshFiles(),
          runtime.refreshUser(),
          runtime.refreshCategories(),
        ]);
      }
    });
  }
}

function enqueue(ids: string[]) {
  transition(ids, navigator.onLine ? 'queued' : 'waiting');
}

function interrupt(ids: string[], status: 'paused' | 'waiting') {
  const targets = ids.filter((id) => {
    const record = uploadRecords.get(id);
    return (
      record &&
      !record.cancel &&
      (record.status === 'queued' ||
        record.status === 'uploading' ||
        (status === 'paused' && record.status === 'waiting'))
    );
  });
  transition(targets, status);
  for (const id of targets) uploadRecords.get(id)?.controller?.abort();
}

export function pauseUploads(ids: string[]) {
  interrupt(ids, 'paused');
}

export function resumeUploads(ids: string[]) {
  enqueue(ids.filter((id) => uploadRecords.get(id)?.status === 'paused'));
  pump();
}

export function watchUploadConnection() {
  function offline() {
    interrupt([...uploadRecords.keys()], 'waiting');
  }
  function online(event?: Event) {
    const ready: string[] = [];
    for (const [id, record] of uploadRecords) {
      if (
        record.status !== 'waiting' &&
        !(event && record.status === 'failed' && record.retryOnReconnect)
      )
        continue;
      if (record.cancel) cancelUpload(id, record.cancel === 'remove');
      else ready.push(id);
    }
    enqueue(ready);
    pump();
  }
  window.addEventListener('offline', offline);
  window.addEventListener('online', online);
  // The workspace may have been closed when the connection changed.
  if (navigator.onLine) online();
  else offline();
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
  record.conflict = undefined;
  if (record.resolution) {
    record.resolution = undefined;
    saveSession(record);
  }
  record.controller?.abort();
  transition([id], 'canceling', { cancelPending: true });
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

export function resolveUploadConflicts(
  items: Transfer[],
  choice: UploadResolution['conflict'] | 'skip',
) {
  const ids: string[] = [];
  for (const { id, conflict } of items) {
    const record = uploadRecords.get(id);
    if (
      !record ||
      !conflict ||
      record.conflict !== conflict ||
      record.status !== 'failed' ||
      record.cancel
    )
      continue;
    if (choice === 'replace' && !conflict.can_replace) continue;
    ids.push(id);
    if (choice === 'skip') continue;
    record.resolution =
      choice === 'keep_both'
        ? { conflict: choice }
        : {
            conflict: choice,
            target_id: conflict.target_id,
            target_version: conflict.target_version,
          };
    record.conflict = undefined;
    if (record.uploadId) saveSession(record);
  }
  if (choice === 'skip') dismissUploads(ids);
  else {
    enqueue(ids);
    pump();
  }
}

export function retryUploads(ids: string[]) {
  const ready: string[] = [];
  for (const id of ids) {
    const record = uploadRecords.get(id);
    if (!record || record.conflict || (record.status !== 'failed' && record.status !== 'canceled'))
      continue;
    if (record.cancel) cancelUpload(id, record.cancel === 'remove');
    else ready.push(id);
  }
  enqueue(ready);
  pump();
}

export function retryUpload(id: string): boolean {
  if (!uploadRecords.has(id)) {
    runtime?.toast(
      isNonChineseLocale(runtime.locale) ? 'Choose the source file again.' : '请重新选择源文件',
      'error',
    );
    return false;
  }
  if (uploadRecords.get(id)?.status === 'paused') resumeUploads([id]);
  else retryUploads([id]);
  return true;
}

export function dismissUploads(ids: string[]): void {
  const removed = new Set<string>();
  for (const id of ids) {
    const record = uploadRecords.get(id);
    if (record && (record.controller || record.uploadId || record.idemKey)) {
      cancelUpload(id, true);
    } else {
      uploadRecords.delete(id);
      removed.add(id);
    }
  }
  if (removed.size) runtime?.set('transfers', (prev) => prev.filter((t) => !removed.has(t.id)));
}

export function dismissTransfer(id: string): void {
  dismissUploads([id]);
}

export function triggerFilePicker(directory = false): void {
  const input = document.getElementById(directory ? 'hidden-directory-input' : 'hidden-file-input');
  if (input instanceof HTMLInputElement) input.click();
}

export type UploadSource = File | DroppedEntry;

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
      running.clear();
      set('transfers', []);
      set('transferForceVisible', false);
    }
    owner = state.user.id ?? '';
    runtime = {
      locale: state.locale,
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
    state.locale,
    set,
    toast,
    refreshFiles,
    refreshUser,
    refreshCategories,
    state.workspacePrefs.upload_slots,
  ]);

  const startUploads = useCallback(
    (files: UploadSource[]): void => {
      if (!files.length || state.user.id !== owner) return;
      const targetFolderId = state.nav === 'files' ? state.currentFolderId : 'root';
      const folders = folderPath(targetFolderId, state.filePage);
      const destination =
        folders.at(-1)?.id === targetFolderId
          ? folders
              .slice(1)
              .map((folder) => folder.name)
              .join('/')
          : undefined;
      const policyId = state.manualPolicyId || undefined;
      const startedAt = Date.now();
      const batchId =
        files.length > 1 ? crypto.getRandomValues(new Uint32Array(4)).join('-') : undefined;
      const items: Transfer[] = [];

      // A directory is created once, including when siblings start concurrently.
      const directories = new Map<string, Promise<string>>();
      for (const folder of state.files)
        if (folder.type === 'folder')
          directories.set(folder.parentId + '/' + folder.name, Promise.resolve(folder.id));
      async function createChild(parent: string, name: string) {
        const folderIdemKey = `fld-${startedAt}-${parent}-${encodeURIComponent(name).slice(0, 64)}`;
        try {
          const folder = await api.files.createFolder(
            {
              parent_id: parent,
              display_name: name,
              policy_id: policyId,
            },
            folderIdemKey,
          );
          return folder.id;
        } catch (err) {
          if (!(err instanceof ApiError && err.code === 'NAME_CONFLICT') || state.user.id !== owner)
            throw err;
          // Siblings share this lookup if the folder is on a different page.
          const folder = await findChildFolder(parent, name);
          if (!folder) throw err;
          return folder.id;
        }
      }
      async function resolve(parts: string[], signal: AbortSignal) {
        let parent = targetFolderId;
        for (const name of parts) {
          signal.throwIfAborted();
          if (!name || name === '.' || name === '..') throw Error('文件夹路径无效');
          const key = parent + '/' + name;
          let pending = directories.get(key);
          if (!pending) {
            pending = createChild(parent, name).catch((err) => {
              directories.delete(key);
              throw err;
            });
            directories.set(key, pending);
          }
          parent = await pending;
        }
        return parent;
      }
      const existing = new Map(Array.from(uploadRecords, ([id, record]) => [record.source, id]));
      files.forEach((entry, idx) => {
        const file = 'directory' in entry ? null : 'file' in entry ? entry.file : entry;
        const name =
          'directory' in entry
            ? entry.directory
            : 'file' in entry
              ? entry.path
              : entry.webkitRelativePath || entry.name;
        const source = file
          ? 'meowpan_upload:' +
            JSON.stringify([
              state.user.id,
              targetFolderId,
              policyId,
              name,
              file.size,
              file.lastModified,
            ])
          : 'folder:' + JSON.stringify([state.user.id, targetFolderId, policyId, name]);
        const previous = existing.get(source);
        if (previous) {
          const record = uploadRecords.get(previous);
          if (
            record &&
            !record.controller &&
            !record.cancel &&
            !record.conflict &&
            (record.status === 'failed' || record.status === 'canceled')
          ) {
            record.file = file;
            enqueue([previous]);
          }
          return;
        }
        const id = `up-${startedAt}-${idx}-${Math.random().toString(16).slice(2, 6)}`;
        const parts = name.split('/');
        if (file) parts.pop();
        const saved = file ? readSession(source) : null;
        existing.set(source, id);
        const status = navigator.onLine ? 'queued' : 'waiting';
        const group = saved?.batchId ?? batchId;
        uploadRecords.set(id, {
          categoryId: state.category?.id,
          file,
          source,
          status,
          parentId: saved?.parentId || targetFolderId,
          uploadId: saved?.uploadId,
          idemKey: saved?.idemKey,
          batchId: group,
          resolution: saved?.resolution,
          policyId,
          resolveParent: !saved && parts.length ? (signal) => resolve(parts, signal) : undefined,
        });
        items.push({
          id,
          name,
          destination,
          policyId,
          batchId: group,
          uploadId: saved?.uploadId,
          directory: !file,
          size: file?.size ?? 0,
          confirmedBytes: 0,
          progress: 0,
          status,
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
      state.filePage,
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
