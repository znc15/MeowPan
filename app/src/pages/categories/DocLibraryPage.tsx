import { selectionClass } from '../../lib/select';
import type {
  CSSProperties,
  KeyboardEvent as ReactKeyboardEvent,
  MouseEvent as ReactMouseEvent,
} from 'react';
import { Icon } from '../../components/ui/Icon';
import { PreviewDialog, ShareDialog, useFileContextMenu } from '../../components/files/FileDialogs';
import { api } from '../../lib/api';
import { formatBytes, getFileMeta } from '../../lib/format';
import { getVisibleFiles } from '../../lib/select';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import { triggerFilePicker } from '../../features/upload';

export default function DocLibraryPage() {
  const { state, set, patch, openModal, refreshFiles } = useApp();
  const openFileMenu = useFileContextMenu();
  const openPreview = (file: FileItem) => openModal(<PreviewDialog file={file} />);
  const docs = getVisibleFiles(state);
  const animCls = state.animateEntrance ? 'md-stagger' : '';

  const hasFilter =
    state.search.trim() !== '' ||
    state.docFilter !== 'all' ||
    state.advType !== 'all' ||
    state.advPolicy !== 'all' ||
    state.advSize !== 'all';

  const toggleSelected = (id: string, checked?: boolean) => {
    set('selectedIds', (prev) => {
      const next = new Set(prev);
      const shouldAdd = checked === undefined ? !next.has(id) : checked;
      if (shouldAdd) next.add(id);
      else next.delete(id);
      return next;
    });
  };

  const handleCardClick = (e: ReactMouseEvent, file: FileItem) => {
    if ((e.target as HTMLElement).closest('[data-no-open]')) return;
    set('inspectedId', file.id);
  };

  const handleCardKeyDown = (e: ReactKeyboardEvent, file: FileItem) => {
    if (e.target !== e.currentTarget) return;
    if (e.key === ' ' || e.key === 'Spacebar') {
      e.preventDefault();
      toggleSelected(file.id);
      set('inspectedId', file.id);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      openPreview(file);
    }
  };

  const openMoreMenu = (e: ReactMouseEvent, file: FileItem) => {
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    openFileMenu(file, rect.right, rect.bottom + 4);
  };

  if (state.loadingFiles && state.files.length === 0) {
    return (
      <div
        className="grid grid-cols-1 gap-4 md:grid-cols-2"
        aria-busy="true"
        aria-label="正在加载文档"
      >
        {[0, 1, 2, 3].map((i) => (
          <div key={i} className="md-container h-40 animate-pulse rounded-[16px]" />
        ))}
      </div>
    );
  }

  if (state.filesError && state.files.length === 0) {
    return (
      <div role="alert" className="flex flex-col items-center justify-center py-24 text-center">
        <div className="mp-status-error mb-4 flex h-16 w-16 items-center justify-center rounded-3xl">
          <Icon name="alert-circle" className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">文档列表加载失败</p>
        <p className="mt-1 max-w-md text-sm md-text-variant">{state.filesError}</p>
        <button
          type="button"
          onClick={() => void refreshFiles()}
          className="md-btn-filled md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
        >
          重试
        </button>
      </div>
    );
  }

  if (docs.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center py-24 text-center">
        <div className="md-container mb-4 flex h-16 w-16 items-center justify-center rounded-3xl md-text-variant">
          <Icon name={hasFilter ? 'search' : 'file-text'} className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">
          {hasFilter ? '没有匹配的文件' : '还没有文档'}
        </p>
        {hasFilter ? (
          <button
            type="button"
            id="reset-filter-btn"
            onClick={() =>
              patch({
                search: '',
                docFilter: 'all',
                advType: 'all',
                advPolicy: 'all',
                advSize: 'all',
              })
            }
            className="md-btn-tonal md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            清除筛选
          </button>
        ) : (
          <button
            type="button"
            onClick={() => triggerFilePicker()}
            className="md-btn-filled md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            上传文件
          </button>
        )}
      </div>
    );
  }

  return (
    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
      {docs.map((f, idx) => {
        const meta = getFileMeta(f.type);
        const isSelected = state.selectedIds.has(f.id);
        return (
          <div
            key={f.id}
            data-file-id={f.id}
            tabIndex={0}
            role="group"
            aria-label={`${f.name} ${meta.label}`}
            style={{ '--i': idx } as CSSProperties}
            className={`md-block-card md-ripple ${animCls} group relative flex cursor-pointer flex-col justify-between p-4 ${
              isSelected ? 'selected' : ''
            }`}
            onClick={(e) => handleCardClick(e, f)}
            onDoubleClick={(e) => {
              if ((e.target as HTMLElement).closest('[data-no-open]')) return;
              openPreview(f);
            }}
            onContextMenu={(e) => {
              e.preventDefault();
              openFileMenu(f, e.clientX, e.clientY);
            }}
            onKeyDown={(e) => handleCardKeyDown(e, f)}
          >
            <div>
              <div className="flex items-start justify-between gap-3">
                <div className="flex min-w-0 items-center gap-3">
                  <div
                    className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl ${meta.bg} ${meta.text}`}
                  >
                    <Icon name={meta.icon} className="h-5 w-5" />
                  </div>
                  <div className="min-w-0">
                    <div className="truncate text-[14px] font-semibold md-text" title={f.name}>
                      {f.name}
                    </div>
                    <div className="tabular-nums mt-0.5 flex items-center gap-2 text-[12px] md-text-variant">
                      <span>{meta.label}</span>
                      <span>{formatBytes(f.size)}</span>
                      <span className="truncate">{f.policy}</span>
                    </div>
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1" data-no-open="true">
                  <input
                    type="checkbox"
                    data-select-id={f.id}
                    checked={isSelected}
                    aria-label={`选择 ${f.name}`}
                    className={selectionClass(isSelected, state.selectedIds.size)}
                    onClick={(e) => e.stopPropagation()}
                    onChange={(e) => toggleSelected(f.id, e.target.checked)}
                  />
                  <button
                    type="button"
                    data-action="more"
                    data-id={f.id}
                    title="更多操作"
                    aria-label="更多操作"
                    onClick={(e) => openMoreMenu(e, f)}
                    className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                  >
                    <Icon name="more-vertical" className="h-4 w-4" />
                  </button>
                </div>
              </div>
              <div className="md-sheet mt-3 flex items-center justify-between gap-2 rounded-2xl px-3.5 py-3 text-[12px] md-text-variant">
                <span className="md-container-high rounded-[7px] px-2 py-1 font-medium md-text">
                  {meta.label}
                </span>
                <span className="tabular-nums truncate">更新于 {f.updatedAt}</span>
              </div>
            </div>
            <div
              className="mt-3.5 flex items-center justify-between gap-2 pt-1"
              data-no-open="true"
              onClick={(e) => e.stopPropagation()}
            >
              <button
                type="button"
                data-action="share"
                data-id={f.id}
                aria-label={`分享 ${f.name}`}
                className="md-btn-text md-ripple rounded-[10px] px-3 py-1 text-[12px] font-semibold"
                onClick={() => openModal(<ShareDialog file={f} />)}
              >
                分享
              </button>
              <div className="flex items-center gap-1.5">
                <a
                  href={api.files.downloadUrl(f.id)}
                  download={f.name}
                  aria-label={`下载 ${f.name}`}
                  className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1 text-[12px] font-semibold no-underline"
                >
                  下载
                </a>
                <button
                  type="button"
                  data-action="preview"
                  data-id={f.id}
                  aria-label={`打开阅读 ${f.name}`}
                  className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1 text-[12px] font-semibold"
                  onClick={() => openPreview(f)}
                >
                  打开阅读
                </button>
              </div>
            </div>
          </div>
        );
      })}
    </div>
  );
}
