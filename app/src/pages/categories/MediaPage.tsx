import { selectionClass } from '../../lib/select';
import type {
  CSSProperties,
  KeyboardEvent as ReactKeyboardEvent,
  MouseEvent as ReactMouseEvent,
} from 'react';
import { Icon } from '../../components/ui/Icon';
import { PreviewDialog, ShareDialog, useFileContextMenu } from '../../components/files/FileDialogs';
import { triggerDownload } from '../../components/files/fileUtils';
import { api } from '../../lib/api';
import { formatBytes } from '../../lib/format';
import { getVisibleFiles } from '../../lib/select';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import { triggerFilePicker } from '../../features/upload';

export default function MediaPage() {
  const { state, set, patch, openModal, refreshFiles } = useApp();
  const openFileMenu = useFileContextMenu();
  const openPreview = (file: FileItem) => openModal(<PreviewDialog file={file} />);
  const media = getVisibleFiles(state);
  const animCls = state.animateEntrance ? 'md-stagger' : '';

  const hasFilter =
    state.search.trim() !== '' ||
    state.mediaFilter !== 'all' ||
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
        className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3"
        aria-busy="true"
        aria-label="正在加载影音"
      >
        {[0, 1, 2].map((i) => (
          <div key={i} className="md-container aspect-video animate-pulse rounded-[16px]" />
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
        <p className="text-base font-semibold md-text">影音列表加载失败</p>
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

  if (media.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center py-24 text-center">
        <div className="md-container mb-4 flex h-16 w-16 items-center justify-center rounded-3xl md-text-variant">
          <Icon name={hasFilter ? 'search' : 'film'} className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">
          {hasFilter ? '没有匹配的文件' : '还没有影音'}
        </p>
        {hasFilter ? (
          <button
            type="button"
            id="reset-filter-btn"
            onClick={() =>
              patch({
                search: '',
                mediaFilter: 'all',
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
    <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
      {media.map((f, idx) => {
        const isAudio = f.mediaKind === 'audio' || Boolean(f.mimeType?.startsWith('audio/'));
        const isSelected = state.selectedIds.has(f.id);
        const previewUrl = api.files.previewUrl(f.id);
        const audioCover = 'linear-gradient(135deg, #312e81 0%, #4c1d95 55%, #be185d 100%)';
        return (
          <div
            key={f.id}
            data-file-id={f.id}
            tabIndex={0}
            role="group"
            aria-label={`${f.name} ${isAudio ? '音频' : '视频'}`}
            style={{ '--i': idx } as CSSProperties}
            className={`md-block-card ${animCls} group cursor-pointer overflow-hidden p-3 ${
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
            {isAudio ? (
              <div
                className="md-card-inner relative flex aspect-video flex-col justify-between overflow-hidden p-3.5 text-white"
                style={{ background: audioCover }}
              >
                <div
                  className="relative z-10 flex items-center justify-between"
                  data-no-open="true"
                  onClick={(e) => e.stopPropagation()}
                >
                  <span className="rounded-[7px] bg-black/45 px-2.5 py-0.5 text-[12px] backdrop-blur-sm">
                    音频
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
                <div className="flex items-center justify-center">
                  <div className="flex h-12 w-12 items-center justify-center rounded-[14px] bg-white/20 backdrop-blur-md">
                    <Icon name="music" className="h-6 w-6" />
                  </div>
                </div>
                <audio
                  controls
                  preload="metadata"
                  src={previewUrl}
                  data-no-open="true"
                  className="relative z-10 w-full"
                  onClick={(e) => e.stopPropagation()}
                />
              </div>
            ) : (
              <div
                className="md-card-inner relative aspect-video overflow-hidden bg-black"
                data-no-open="true"
              >
                <video
                  controls
                  preload="metadata"
                  src={previewUrl}
                  className="absolute inset-0 h-full w-full object-cover"
                  onClick={(e) => e.stopPropagation()}
                />
                <div
                  className="pointer-events-none absolute left-2 right-2 top-2 z-10 flex items-center justify-between"
                  data-no-open="true"
                  onClick={(e) => e.stopPropagation()}
                >
                  <span className="pointer-events-auto rounded-[7px] bg-black/55 px-2.5 py-0.5 text-[12px] text-white backdrop-blur-sm">
                    视频
                  </span>
                  <div className="pointer-events-auto flex items-center gap-1">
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
              </div>
            )}
            <div className="mt-3 flex items-center justify-between gap-2 px-1">
              <div className="min-w-0">
                <div className="truncate text-[14px] font-semibold md-text" title={f.name}>
                  {f.name}
                </div>
                <div className="tabular-nums mt-0.5 flex items-center gap-2 text-[12px] md-text-variant">
                  <span>{formatBytes(f.size)}</span>
                  <span className="truncate">{f.updatedAt}</span>
                </div>
              </div>
              <div
                className="flex shrink-0 items-center gap-1"
                data-no-open="true"
                onClick={(e) => e.stopPropagation()}
              >
                <button
                  type="button"
                  data-action="share"
                  data-id={f.id}
                  className="md-btn-text shrink-0 rounded-[10px] p-2"
                  title="分享"
                  aria-label={`分享 ${f.name}`}
                  onClick={() => openModal(<ShareDialog file={f} />)}
                >
                  <Icon name="share-2" className="h-4 w-4" />
                </button>
                <button
                  type="button"
                  data-action="download"
                  data-id={f.id}
                  className="md-btn-text shrink-0 rounded-[10px] p-2"
                  title="下载"
                  aria-label={`下载 ${f.name}`}
                  onClick={() => triggerDownload(f.id)}
                >
                  <Icon name="download" className="h-4 w-4" />
                </button>
                <button
                  type="button"
                  data-action="preview"
                  data-id={f.id}
                  className="md-btn-text shrink-0 rounded-[10px] p-2"
                  title="播放预览"
                  aria-label={`播放预览 ${f.name}`}
                  onClick={() => openPreview(f)}
                >
                  <Icon name="play-circle" className="h-4 w-4" />
                </button>
              </div>
            </div>
          </div>
        );
      })}
    </div>
  );
}
