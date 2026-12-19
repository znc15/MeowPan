import { useCallback, useMemo } from 'react';
import { api, formatApiErrorMessage } from '../../lib/api';
import { useApp } from '../../lib/store';
import { FOLDER_COLORS } from '../../lib/fixtures';
import type { FileItem } from '../../lib/types';

export function getFolderVisual(file: FileItem): { bg: string; text: string; emoji: string } {
  const color = FOLDER_COLORS.find((x) => x.id === file.folderColor) || FOLDER_COLORS[0];
  return { bg: color.bg, text: color.text, emoji: file.folderEmoji || '' };
}

export function triggerDownload(fileId: string): void {
  const anchor = document.createElement('a');
  anchor.href = api.files.downloadUrl(fileId);
  anchor.download = '';
  anchor.rel = 'noopener';
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  document.body.removeChild(anchor);
}

export function useFileActions() {
  const { state, set, toast, refreshFiles, refreshAfterTrash, refreshUser, goNav } = useApp();
  const en = state.locale === 'en-US';
  const owner = state.user.id;

  const toggleStar = useCallback(
    async (file: FileItem) => {
      const next = !file.starred;
      try {
        await api.files.patch(file.id, { starred: next }, file.etag);
        await refreshFiles();
        toast(next ? `已加星标：${file.name}` : `已取消星标：${file.name}`);
      } catch (err) {
        toast(formatApiErrorMessage(err), 'error');
      }
    },
    [refreshFiles, toast],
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

  const copyItems = useCallback(
    async (ids: string[]): Promise<Array<{ name: string; message: string }>> => {
      if (ids.length === 0) return [];
      const failed: Array<{ name: string; message: string }> = [];
      const succeededIds: string[] = [];
      for (const id of ids) {
        const file = state.files.find((f) => f.id === id);
        if (!file) continue;
        try {
          await api.files.copy(id, { target_parent_id: file.parentId || 'root' });
          succeededIds.push(id);
        } catch (err) {
          failed.push({ name: file.name, message: formatApiErrorMessage(err) });
        }
      }
      if (succeededIds.length > 0) {
        set('selectedIds', (prev) => {
          if (prev.size === 0) return prev;
          const next = new Set(prev);
          succeededIds.forEach((id) => next.delete(id));
          return next;
        });
        await Promise.allSettled([refreshFiles(), refreshUser()]);
        toast(`已复制 ${succeededIds.length} 项`, 'success');
      }
      if (failed.length > 0) {
        toast(
          `以下项目复制失败：${failed.map((f) => `${f.name}（${f.message}）`).join('、')}`,
          'error',
        );
      }
      return failed;
    },
    [state.files, refreshFiles, refreshUser, set, toast],
  );

  const downloadItems = useCallback(
    (ids: string[]) => {
      if (ids.length === 0) return;
      const files = ids
        .map((id) => state.files.find((f) => f.id === id))
        .filter((f): f is FileItem => Boolean(f));
      const downloadable = files.filter((f) => f.type !== 'folder');
      downloadable.forEach((f) => triggerDownload(f.id));
      if (downloadable.length > 0) {
        toast(`已开始下载 ${downloadable.length} 个文件`);
      }
      if (files.length > downloadable.length) {
        toast('文件夹暂不支持直接下载，请进入目录选择文件', 'info');
      }
    },
    [state.files, toast],
  );

  return useMemo(
    () => ({ toggleStar, trashItems, copyItems, downloadItems }),
    [toggleStar, trashItems, copyItems, downloadItems],
  );
}
