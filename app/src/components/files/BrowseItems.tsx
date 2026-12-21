import { useOperationFeedback } from './fileUtils';
import { useRef, type DragEvent, type MouseEvent, type KeyboardEvent } from 'react';
import { useApp } from '../../lib/store';
import { api, ApiError } from '../../lib/api';
import { formatError } from '../../lib/i18n/errors';
import { folderPath, isFileSearch, selectionRoots } from '../../lib/browse';
import type { FileItem } from '../../lib/types';
import { Icon } from '../ui/Icon';
import { isNonChineseLocale } from '../../lib/appearance';

export function usePageSelection() {
  const { state, set } = useApp();
  const anchor = useRef<string | null>(null);
  const toggle = (id: string, checked?: boolean, range = false) => {
    const start = range ? state.files.findIndex((f) => f.id === anchor.current) : -1;
    const end = start >= 0 ? state.files.findIndex((f) => f.id === id) : -1;
    const targets =
      start >= 0
        ? state.files.slice(Math.min(start, end), Math.max(start, end) + 1).map((f) => f.id)
        : [id];
    if (start < 0) anchor.current = id;
    set('inspectedId', id);
    set('selectedIds', (prev) => {
      const next = new Set(prev);
      const add = checked ?? (range || !prev.has(id));
      for (const target of targets) {
        if (add) next.add(target);
        else next.delete(target);
      }
      return next;
    });
  };
  const click = (event: MouseEvent, file: FileItem, tap?: (file: FileItem) => void) => {
    if ((event.target as HTMLElement).closest('[data-no-open]')) return;
    if (event.ctrlKey || event.metaKey || event.shiftKey) {
      toggle(file.id, undefined, event.shiftKey);
    } else if (tap) {
      if (state.selectedIds.size) toggle(file.id);
      else tap(file);
    } else {
      anchor.current = file.id;
      set('inspectedId', file.id);
    }
  };
  const keyDown = (event: KeyboardEvent, file: FileItem, open: (file: FileItem) => void) => {
    if (event.target !== event.currentTarget) return;
    if (event.key === ' ' || event.key === 'Spacebar') {
      event.preventDefault();
      toggle(file.id, undefined, event.shiftKey);
    } else if (event.key === 'Enter') {
      event.preventDefault();
      open(file);
    } else if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'a') {
      event.preventDefault();
      set('selectedIds', new Set(state.files.map((f) => f.id)));
    } else if (event.key === 'Escape') {
      set('selectedIds', new Set());
    }
  };
  return { toggle, click, keyDown };
}

export function BrowseName({ file }: { file: FileItem }) {
  const dot = file.name.lastIndexOf('.');
  const extension =
    file.type !== 'folder' && dot > 0 && file.name.length - dot <= 12 ? file.name.slice(dot) : '';
  return (
    <span className="flex min-w-0 overflow-hidden" title={file.name}>
      <span className="truncate">{extension ? file.name.slice(0, dot) : file.name}</span>
      {extension && <span className="shrink-0">{extension}</span>}
    </span>
  );
}

export function FileLocation({ file }: { file: FileItem }) {
  const { state, patch, goNav } = useApp();
  if (state.nav === 'files' && !isFileSearch(state) && state.activeTag === '全部') return null;
  const path = folderPath(file.parentId, state.filePage);
  const en = isNonChineseLocale(state.locale);
  const location = path.map((p) => (en && p.id === 'root' ? 'My files' : p.name));
  const title = en ? 'Show in ' + location.join(' / ') : '在 ' + location.join(' / ') + ' 中显示';
  return (
    <button
      type="button"
      data-no-open="true"
      data-locate-id={file.id}
      title={title}
      aria-label={title}
      className="md-btn-text mt-1 flex max-w-full items-center gap-1 rounded-md text-[12px] font-medium"
      onClick={() => {
        goNav('files');
        patch({
          currentFolderId: file.parentId,
          inspectedId: file.id,
          selectedIds: new Set([file.id]),
        });
      }}
    >
      <Icon name="folder-open" className="h-3.5 w-3.5 shrink-0" />
      <span className="truncate">{location.at(-1)}</span>
    </button>
  );
}

export const dragType = 'application/x-meowpan-file';

export function dragFile(file: FileItem) {
  return {
    draggable: true,
    onDragStart: (event: DragEvent) => {
      event.dataTransfer.effectAllowed = 'copyMove';
      event.dataTransfer.setData(dragType, file.id);
    },
  };
}

export function useFolderDrop() {
  const { state, set, refreshFiles, toast } = useApp();
  const notify = useOperationFeedback();
  const busy = useRef(false);
  async function move(source: string, target: string) {
    if (busy.current || !state.files.some((f) => f.id === source)) return;
    const ids = state.selectedIds.has(source) ? [...state.selectedIds] : [source];
    const en = isNonChineseLocale(state.locale);
    const roots = new Set(selectionRoots(ids, state));
    const ancestors = folderPath(
      state.files.find((f) => f.id === target)?.parentId ?? target,
      state.filePage,
    );
    if (roots.has(target) || ancestors.some((f) => roots.has(f.id))) {
      toast(
        en ? 'Choose a folder outside the selection' : '目标目录位于所选文件夹内，请更换位置',
        'error',
      );
      return;
    }
    const files = state.files.filter((f) => roots.has(f.id) && f.parentId !== target);
    if (!files.length) return;
    busy.current = true;
    try {
      const result = await api.files.batch({
        operation: 'move',
        target_parent_id: target,
        items: files.map((f) => ({ id: f.id, etag: f.etag || String(f.version) })),
      });
      const failed = result.items.filter((item) => item.error);
      const succeeded = new Set(result.items.filter((item) => item.changed).map((item) => item.id));
      if (succeeded.size) {
        set(
          'selectedIds',
          (prev) =>
            new Set(
              [...prev].filter((id) => {
                const f = state.files.find((file) => file.id === id);
                return (
                  !succeeded.has(id) &&
                  (!f || !folderPath(f.parentId, state.filePage).some((p) => succeeded.has(p.id)))
                );
              }),
            ),
        );
      }
      await refreshFiles();
      if (failed[0]?.error) {
        const message = formatError(state.locale, new ApiError(200, failed[0].error));
        notify(
          en
            ? `Moved ${succeeded.size}, failed ${failed.length}: ${message}`
            : `已移动 ${succeeded.size} 项，${failed.length} 项失败：${message}`,
          result.operation_id,
          'error',
        );
      } else {
        notify(en ? `Moved ${succeeded.size}` : `已移动 ${succeeded.size} 项`, result.operation_id);
      }
    } catch (error) {
      toast(formatError(state.locale, error), 'error');
    } finally {
      busy.current = false;
    }
  }
  const clear = (element: Element) =>
    element.classList.remove('ring-2', 'ring-inset', 'ring-[var(--rx-blue-9)]');
  return (id: string) => ({
    onDragEnter(event: DragEvent) {
      if (!event.dataTransfer.types.includes(dragType)) return;
      event.stopPropagation();
      event.preventDefault();
      event.currentTarget.classList.add('ring-2', 'ring-inset', 'ring-[var(--rx-blue-9)]');
    },
    onDragOver(event: DragEvent) {
      if (!event.dataTransfer.types.includes(dragType)) return;
      event.stopPropagation();
      event.preventDefault();
      event.dataTransfer.dropEffect = 'move';
    },
    onDragLeave(event: DragEvent) {
      if (!event.currentTarget.contains(event.relatedTarget as Node | null))
        clear(event.currentTarget);
    },
    onDrop(event: DragEvent) {
      if (!event.dataTransfer.types.includes(dragType)) return;
      event.preventDefault();
      event.stopPropagation();
      clear(event.currentTarget);
      void move(event.dataTransfer.getData(dragType), id);
    },
  });
}
