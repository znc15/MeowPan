import { useCallback, useEffect, useMemo } from 'react';
import { api, ApiError, formatApiErrorMessage } from '../lib/api';
import { useApp, type SetState } from '../lib/store';
import type { Transfer } from '../lib/types';

type ToastFn = (message: string, variant?: 'info' | 'error' | 'success') => void;

interface UploadRuntime {
  set: SetState;
  toast: ToastFn;
  refreshFiles: () => Promise<void>;
  refreshUser: () => Promise<void>;
}

interface UploadRecord {
  file: File;
  parentId: string;
  policyId?: string;
}

let runtime: UploadRuntime | null = null;

const uploadRecords = new Map<string, UploadRecord>();
const uploadControllers = new Map<string, AbortController>();
const uploadSessionIds = new Map<string, string>();

function formatSpeed(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '0 B/s';
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s'];
  let value = bps;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  return `${value >= 100 ? value.toFixed(0) : value >= 10 ? value.toFixed(1) : value.toFixed(2)} ${units[idx]}`;
}

function patchTransfer(id: string, partial: Partial<Transfer>): void {
  if (!runtime) return;
  runtime.set('transfers', (prev) => prev.map((t) => (t.id === id ? { ...t, ...partial } : t)));
}

async function runUpload(id: string): Promise<void> {
  const record = uploadRecords.get(id);
  if (!record || !runtime) return;
  const rt = runtime;

  const previousController = uploadControllers.get(id);
  if (previousController) previousController.abort();
  const oldSession = uploadSessionIds.get(id);
  if (oldSession) {
    uploadSessionIds.delete(id);
    void api.uploads.cancel(oldSession).catch(() => undefined);
  }

  const controller = new AbortController();
  uploadControllers.set(id, controller);
  patchTransfer(id, {
    status: 'uploading',
    progress: 0,
    confirmedBytes: 0,
    speed: '连接中...',
    errorMessage: undefined,
    uploadId: undefined,
  });

  try {
    await api.uploads.uploadFileResumable(record.file, {
      parentId: record.parentId,
      policyId: record.policyId,
      signal: controller.signal,
      onSessionCreated: (uploadId) => {
        uploadSessionIds.set(id, uploadId);
        patchTransfer(id, { uploadId });
      },
      onProgress: (confirmedBytes, totalBytes, speedBps) => {
        if (controller.signal.aborted || uploadControllers.get(id) !== controller) return;
        const pct =
          totalBytes > 0
            ? Math.min(99, Math.max(1, Math.round((confirmedBytes / totalBytes) * 100)))
            : 50;
        patchTransfer(id, {
          confirmedBytes,
          progress: pct,
          speed: formatSpeed(speedBps),
          status: 'uploading',
        });
      },
    });

    if (controller.signal.aborted || uploadControllers.get(id) !== controller) return;
    uploadControllers.delete(id);
    uploadSessionIds.delete(id);
    patchTransfer(id, {
      status: 'done',
      progress: 100,
      confirmedBytes: record.file.size,
      speed: '—',
      errorMessage: undefined,
      uploadId: undefined,
    });
    rt.toast(`上传完成：${record.file.name}`, 'success');
    await Promise.allSettled([rt.refreshFiles(), rt.refreshUser()]);
  } catch (err) {
    // A newer retry may already own this transfer id; ignore stale failures.
    if (uploadControllers.get(id) !== controller) return;
    const sessionId = uploadSessionIds.get(id);
    if (controller.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
      uploadControllers.delete(id);
      uploadSessionIds.delete(id);
      if (sessionId) void api.uploads.cancel(sessionId).catch(() => undefined);
      patchTransfer(id, {
        status: 'canceled',
        speed: '—',
        errorMessage: '已取消上传',
        uploadId: undefined,
      });
      return;
    }
    uploadControllers.delete(id);
    uploadSessionIds.delete(id);
    const message = formatApiErrorMessage(err);
    patchTransfer(id, {
      status: 'failed',
      speed: '—',
      errorMessage: message,
      uploadId: undefined,
    });
    rt.toast(`上传失败：${record.file.name}，${message}`, 'error');
    if (err instanceof ApiError && err.code === 'QUOTA_EXCEEDED') {
      void rt.refreshUser();
    }
  }
}

export function cancelUpload(id: string): void {
  const controller = uploadControllers.get(id);
  const sessionId = uploadSessionIds.get(id);
  if (controller) controller.abort();
  if (sessionId) {
    uploadSessionIds.delete(id);
    void api.uploads.cancel(sessionId).catch(() => undefined);
  }
  uploadControllers.delete(id);
  patchTransfer(id, {
    status: 'canceled',
    speed: '—',
    errorMessage: '已取消上传',
    uploadId: undefined,
  });
}

export function cancelUploads(ids?: string[]): void {
  if (ids) {
    ids.forEach((id) => cancelUpload(id));
    return;
  }
  [...uploadControllers.keys()].forEach((id) => cancelUpload(id));
  uploadRecords.clear();
}

export function cancelOrphanUploads(activeIds: Set<string>): void {
  [...uploadControllers.keys()].forEach((id) => {
    if (!activeIds.has(id)) cancelUpload(id);
  });
}

export function retryUpload(id: string): boolean {
  if (!uploadRecords.has(id)) {
    runtime?.toast('源文件已不可用，请重新选择文件上传', 'error');
    return false;
  }
  void runUpload(id);
  return true;
}

export function dismissTransfer(id: string): void {
  if (uploadControllers.has(id)) cancelUpload(id);
  uploadRecords.delete(id);
  uploadSessionIds.delete(id);
  if (runtime) runtime.set('transfers', (prev) => prev.filter((t) => t.id !== id));
}

export function triggerFilePicker(): void {
  const input = document.getElementById('hidden-file-input');
  if (input instanceof HTMLInputElement) input.click();
}

export function useUploadQueue() {
  const { state, set, toast, refreshFiles, refreshUser } = useApp();

  // Keep the module-level runtime in sync with the latest store callbacks.
  useEffect(() => {
    runtime = { set, toast, refreshFiles, refreshUser };
  }, [set, toast, refreshFiles, refreshUser]);

  const startUploads = useCallback(
    (files: File[]): void => {
      if (files.length === 0) return;
      const targetFolderId = state.nav === 'files' ? state.currentFolderId : 'root';
      const policyId = state.defaultPolicyId || undefined;
      const startedAt = Date.now();
      const items: Transfer[] = [];

      files.forEach((file, idx) => {
        const id = `up-${startedAt}-${idx}-${Math.random().toString(16).slice(2, 6)}`;
        uploadRecords.set(id, { file, parentId: targetFolderId, policyId });
        items.push({
          id,
          name: file.name,
          size: file.size,
          confirmedBytes: 0,
          progress: 0,
          speed: '等待中',
          status: 'queued',
        });
      });

      set('transfers', (prev) => [...items, ...prev]);
      set('transferMinimized', false);
      set('transferForceVisible', true);
      toast(`已添加 ${items.length} 项上传任务`);
      items.forEach((item) => {
        void runUpload(item.id);
      });
    },
    [state.nav, state.currentFolderId, state.defaultPolicyId, set, toast],
  );

  return useMemo(() => ({ startUploads }), [startUploads]);
}
