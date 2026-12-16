import { selectionClass } from '../../lib/select';
import type {
  CSSProperties,
  KeyboardEvent as ReactKeyboardEvent,
  MouseEvent as ReactMouseEvent,
} from 'react';
import { Icon } from '../../components/ui/Icon';
import {
  FileImagePreview,
  PreviewDialog,
  useFileContextMenu,
} from '../../components/files/FileDialogs';
import { triggerDownload } from '../../components/files/fileUtils';
import { formatBytes } from '../../lib/format';
import { getVisibleFiles } from '../../lib/select';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import { triggerFilePicker } from '../../features/upload';

export default function ImagesPage() {
  const { state, set, patch, openModal, refreshFiles } = useApp();
  const openFileMenu = useFileContextMenu();
  const openPreview = (file: FileItem) => openModal(<PreviewDialog file={file} />);
  const imgs = getVisibleFiles(state);
  const animCls = state.animateEntrance ? 'md-stagger' : '';

  const hasFilter =
    state.search.trim() !== '' ||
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

  const goOpen = (file: FileItem) => {
    set('inspectedId', file.id);
  };

  const handleCardClick = (e: ReactMouseEvent, file: FileItem) => {
    if ((e.target as HTMLElement).closest('[data-no-open]')) return;
    goOpen(file);
  };

  const handleCardKeyDown = (e: ReactKeyboardEvent, file: FileItem) => {
    if (e.target !== e.currentTarget) return;
    if (e.key === ' ' || e.key === 'Spacebar') {
      e.preventDefault();
      toggleSelected(file.id);
      goOpen(file);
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
        className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3"
        aria-busy="true"
        aria-label="正在加载图片"
      >
        {[0, 1, 2, 3].map((i) => (
          <div key={i} className="md-container aspect-[16/10] animate-pulse rounded-[16px]" />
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
        <p className="text-base font-semibold md-text">图片列表加载失败</p>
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

  if (imgs.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center py-24 text-center">
        <div className="md-container mb-4 flex h-16 w-16 items-center justify-center rounded-3xl md-text-variant">
          <Icon name={hasFilter ? 'search' : 'image'} className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">
          {hasFilter ? '没有匹配的文件' : '还没有图片'}
        </p>
        {hasFilter ? (
          <button
            type="button"
            id="reset-filter-btn"
            onClick={() => patch({ search: '', advType: 'all', advPolicy: 'all', advSize: 'all' })}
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

  const groups = new Map<string, FileItem[]>();
  imgs.forEach((img) => {
    const stamp = img.updatedAt || img.createdAt || '';
    const m = /^(\d{4})-(\d{2})/.exec(stamp);
    const ym = m ? `${m[1]} 年 ${m[2]} 月` : '未知月份';
    const bucket = groups.get(ym);
    if (bucket) bucket.push(img);
    else groups.set(ym, [img]);
  });

  let idx = 0;

  return (
    <>
      {Array.from(groups.entries()).map(([month, items]) => (
        <section key={month} className="mb-7">
          <div className="mb-3 flex items-center justify-between">
            <h2 className="text-[15px] font-semibold md-text">{month}</h2>
            <span className="text-[12px] md-text-variant">{items.length} 张</span>
          </div>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {items.map((f) => {
              const i = Math.min(idx++, 10);
              const isSelected = state.selectedIds.has(f.id);
              return (
                <div
                  key={f.id}
                  data-file-id={f.id}
                  tabIndex={0}
                  role="group"
                  aria-label={`${f.name} 图片`}
                  style={{ '--i': i } as CSSProperties}
                  className={`md-block-card ${animCls} group relative cursor-pointer overflow-hidden p-2.5 ${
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
                  <div className="md-card-inner relative flex aspect-[16/10] flex-col justify-between overflow-hidden bg-black/5">
                    <FileImagePreview
                      file={f}
                      className="absolute inset-0 h-full w-full object-cover"
                      fallback={
                        <div className="flex h-full w-full items-center justify-center md-sheet">
                          <div className="flex h-14 w-14 items-center justify-center rounded-2xl bg-sky-500/15 text-sky-700 dark:text-sky-300">
                            <Icon name="image" className="h-7 w-7" />
                          </div>
                        </div>
                      }
                    />
                    <div
                      className="relative z-10 flex items-start justify-between p-2"
                      data-no-open="true"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <span className="rounded-[7px] bg-black/55 px-2.5 py-0.5 text-[12px] text-white backdrop-blur-sm">
                        {formatBytes(f.size)}
                      </span>
                      <div className="flex items-center gap-1">
                        <label className="mp-check-wrap flex h-8 w-8 cursor-pointer items-center justify-center rounded-[8px] bg-black/55">
                          <input
                            type="checkbox"
                            data-select-id={f.id}
                            checked={isSelected}
                            aria-label={`选择 ${f.name}`}
                            className={selectionClass(isSelected, state.selectedIds.size)}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => toggleSelected(f.id, e.target.checked)}
                          />
                        </label>
                        <button
                          type="button"
                          data-action="download"
                          data-id={f.id}
                          title="下载"
                          aria-label={`下载 ${f.name}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            triggerDownload(f.id);
                          }}
                          className="flex h-8 w-8 items-center justify-center rounded-[8px] bg-black/55 text-white hover:bg-black/70"
                        >
                          <Icon name="download" className="h-4 w-4" />
                        </button>
                        <button
                          type="button"
                          data-action="more"
                          data-id={f.id}
                          title="更多操作"
                          aria-label="更多操作"
                          onClick={(e) => openMoreMenu(e, f)}
                          className="flex h-8 w-8 items-center justify-center rounded-[8px] bg-black/55 text-white hover:bg-black/70"
                        >
                          <Icon name="more-vertical" className="h-4 w-4" />
                        </button>
                      </div>
                    </div>
                    <div
                      className="relative z-10 flex items-end justify-between p-2"
                      data-no-open="true"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <span className="truncate rounded-[7px] bg-black/55 px-2.5 py-0.5 text-[12px] text-white backdrop-blur-sm">
                        {f.policy}
                      </span>
                      <button
                        type="button"
                        data-action="preview"
                        data-id={f.id}
                        className="flex h-8 w-8 items-center justify-center rounded-[8px] bg-black/55 text-white hover:bg-black/70"
                        title="大图预览"
                        aria-label={`大图预览 ${f.name}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          openPreview(f);
                        }}
                      >
                        <Icon name="maximize-2" className="h-4 w-4" />
                      </button>
                    </div>
                  </div>
                  <div className="mt-2.5 flex items-center justify-between gap-2 px-1">
                    <span className="truncate text-[13px] font-semibold md-text" title={f.name}>
                      {f.name}
                    </span>
                    <span className="tabular-nums shrink-0 text-[12px] md-text-variant">
                      {formatBytes(f.size)}
                    </span>
                  </div>
                </div>
              );
            })}
          </div>
        </section>
      ))}
    </>
  );
}
