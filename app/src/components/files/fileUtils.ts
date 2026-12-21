import { startDownload } from '../../features/fileDownload';
import { downloadArchive } from '../../features/download';
import { useCallback, useMemo, useRef } from 'react';
import { api, formatApiErrorMessage } from '../../lib/api';
import { useApp } from '../../lib/store';
import { formatError } from '../../lib/i18n/errors';
import { FOLDER_COLORS } from '../../lib/fixtures';
import type { FileItem } from '../../lib/types';
import { isNonChineseLocale } from '../../lib/appearance';

export function getFolderVisual(file: FileItem): { bg: string; text: string; emoji: string } {
  const color = FOLDER_COLORS.find((x) => x.id === file.folderColor) || FOLDER_COLORS[0];
  return { bg: color.bg, text: color.text, emoji: file.folderEmoji || '' };
}

export function useCopyTasks() {
  const { state, patch, refreshJobs, toast, goNav } = useApp();
  const showQueue = useCallback(() => {
    patch({ transferForceVisible: true, transferMinimized: false });
    void refreshJobs();
  }, [patch, refreshJobs]);
  const notifySubmitted = useCallback(
    (message: string) => {
      toast(message, 'info', {
        owner: state.user.id,
        label: isNonChineseLocale(state.locale) ? 'View tasks' : '查看任务',
        run: () => {
          patch({ taskFilter: 'all' });
          goNav('tasks');
        },
      });
    },
    [goNav, patch, state.locale, state.user.id, toast],
  );
  return { showQueue, notifySubmitted };
}

export function useOperationFeedback() {
  const { state, refreshFiles, toast } = useApp();
  const owner = state.user.id;
  const locale = state.locale;
  const en = isNonChineseLocale(locale);
  return useCallback(
    (message: string, operationId?: string, variant: 'success' | 'error' = 'success') => {
      if (!operationId) {
        toast(message, variant);
        return;
      }
      toast(message, variant, {
        owner,
        label: en ? 'Undo' : '撤销',
        run: async () => {
          try {
            const { count } = await api.files.undo(operationId);
            await refreshFiles();
            toast(
              en
                ? `Undid changes to ${count} item${count === 1 ? '' : 's'}`
                : `已撤销 ${count} 项更改`,
              'success',
            );
          } catch (err) {
            toast(formatError(locale, err), 'error');
          }
        },
      });
    },
    [en, locale, owner, refreshFiles, toast],
  );
}

export function useFileActions() {
  const notify = useOperationFeedback();
  const { state, set, toast, refreshFiles, refreshAfterTrash, refreshUser, goNav } = useApp();
  const en = isNonChineseLocale(state.locale);
  const owner = state.user.id;
  const { showQueue, notifySubmitted } = useCopyTasks();
  const duplicating = useRef(new Set<string>());

  const toggleStar = useCallback(
    async (file: FileItem) => {
      const next = !file.starred;
      try {
        const updated = await api.files.patch(file.id, { starred: next }, file.etag);
        await refreshFiles();
        notify(
          en
            ? (next ? 'Starred ' : 'Unstarred ') + file.name
            : next
              ? `已加星标：${file.name}`
              : `已取消星标：${file.name}`,
          updated.operation_id,
        );
      } catch (err) {
        toast(formatApiErrorMessage(err), 'error');
      }
    },
    [refreshFiles, toast, en, notify],
  );

  const trashItems = useCallback(
    async (ids: string[]): Promise<Array<{ name: string; message: string }>> => {
      if (ids.length === 0) return [];
      const failed: Array<{ name: string; message: string }> = [];
      const succeededIds: string[] = [];
      for (const id of ids) {
        const file = state.files.find((f) => f.id === id);
        try {
          await api.files.trash(id);
          succeededIds.push(id);
        } catch (err) {
          failed.push({ name: file?.name ?? id, message: formatApiErrorMessage(err) });
        }
      }
      if (succeededIds.length > 0) {
        set('selectedIds', (prev) => {
          if (prev.size === 0) return prev;
          const next = new Set(prev);
          succeededIds.forEach((id) => next.delete(id));
          return next;
        });
        if (state.inspectedId && succeededIds.includes(state.inspectedId)) {
          set('inspectedId', null);
        }
        const n = succeededIds.length;
        const undo = async () => {
          let restored = 0;
          for (const id of succeededIds) {
            try {
              await api.trash.restore(id);
              restored++;
            } catch {
              // Conflicts stay in Trash for explicit resolution.
            }
          }
          await refreshAfterTrash();
          if (restored === n) {
            toast(en ? `Restored ${n} item${n === 1 ? '' : 's'}` : `已还原 ${n} 项`, 'success');
          } else {
            toast(
              en
                ? `Restored ${restored} of ${n}. Check Trash.`
                : `已还原 ${restored} 项，另有 ${n - restored} 项需在回收站处理`,
              'error',
              { owner, label: en ? 'View trash' : '查看回收站', run: () => goNav('trash') },
            );
          }
        };
        await refreshAfterTrash();
        toast(
          en ? `Moved ${n} item${n === 1 ? '' : 's'} to trash` : `已将 ${n} 项移至回收站`,
          'success',
          { owner, label: en ? 'Undo' : '撤销', run: undo },
        );
      }
      if (failed.length > 0) {
        toast(
          `以下项目移至回收站失败：${failed.map((f) => `${f.name}（${f.message}）`).join('、')}`,
          'error',
        );
      }
      return failed;
    },
    [state.files, state.inspectedId, refreshAfterTrash, en, owner, goNav, set, toast],
  );

  const duplicateFile = useCallback(
    async (file: FileItem) => {
      if (duplicating.current.has(file.id)) return;
      duplicating.current.add(file.id);
      try {
        const created = await api.files.copy(
          file.id,
          { target_parent_id: file.parentId || 'root' },
          file.etag || String(file.version),
          'auto',
        );
        set('selectedIds', (prev) => {
          if (!prev.has(file.id)) return prev;
          const next = new Set(prev);
          next.delete(file.id);
          return next;
        });
        if ('job_id' in created) {
          showQueue();
          notifySubmitted(en ? 'Copy task submitted' : '已提交复制任务');
          return;
        }
        await Promise.allSettled([refreshFiles(), refreshUser()]);
        toast(en ? 'Created ' + created.display_name : '已创建 ' + created.display_name, 'success');
      } catch (err) {
        toast(formatError(state.locale, err), 'error');
      } finally {
        duplicating.current.delete(file.id);
      }
    },
    [en, notifySubmitted, refreshFiles, refreshUser, set, showQueue, state.locale, toast],
  );

  const downloadFile = useCallback(
    (file: FileItem) => {
      if (!state.features.download_enabled || file.type === 'folder') return;
      void startDownload(file, set, en, state.workspacePrefs.download_mode === 'browser');
    },
    [state.features.download_enabled, state.workspacePrefs.download_mode, set, en],
  );

  const downloadZip = useCallback(
    (items: FileItem[]) => {
      if (!state.features.download_enabled || !items.length) return;
      const name = items.length === 1 ? items[0].name + '.zip' : 'MeowPan.zip';
      void downloadArchive(
        items.map((item) => item.id),
        name,
        set,
        en,
      );
    },
    [state.features.download_enabled, set, en],
  );

  return useMemo(
    () => ({ toggleStar, trashItems, duplicateFile, downloadFile, downloadZip }),
    [toggleStar, trashItems, duplicateFile, downloadFile, downloadZip],
  );
}
