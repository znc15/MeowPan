import { CardGridSkeleton } from '../../components/ui/Skeleton';
import { selectionClass } from '../../lib/select';
import type { CSSProperties, MouseEvent as ReactMouseEvent } from 'react';
import { Icon } from '../../components/ui/Icon';
import {
  FileImagePreview,
  PreviewDialog,
  useFileContextMenu,
} from '../../components/files/FileDialogs';
import { useFileActions } from '../../components/files/fileUtils';
import { formatBytes } from '../../lib/format';
import { BrowseName, FileLocation, usePageSelection } from '../../components/files/BrowseItems';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import EmptyFileList from '../../components/files/EmptyFileList';
import { categoryMessages, errorDetailText, monthLabel } from './locale';

export default function ImagesPage() {
  const { state, openModal, refreshFiles } = useApp();
  const locale = state.locale;
  const t = categoryMessages[locale];
  const { downloadFile } = useFileActions();
  const selection = usePageSelection();
  const openFileMenu = useFileContextMenu();
  const openPreview = (file: FileItem) => openModal(<PreviewDialog file={file} />);
  const imgs = state.files;
  const animCls =
    state.animateEntrance && !state.filePage?.next_cursor && !state.filePage?.prev_cursor
      ? 'md-stagger'
      : '';

  const openMoreMenu = (e: ReactMouseEvent, file: FileItem) => {
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    openFileMenu(file, rect.right, rect.bottom + 4);
  };

  if ((state.loadingFiles || (!state.filePage && !state.filesError)) && state.files.length === 0) {
    return <CardGridSkeleton variant="images" />;
  }

  if (state.filesError && state.files.length === 0) {
    return (
      <div role="alert" className="flex flex-col items-center justify-center py-24 text-center">
        <div className="mp-status-error mb-4 flex h-16 w-16 items-center justify-center rounded-3xl">
          <Icon name="alert-circle" className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">{t.images.loadError}</p>
        <p className="mt-1 max-w-md break-words text-sm md-text-variant">
          {errorDetailText(locale, state.filesError, t.common.errorDetail)}
        </p>
        <button
          type="button"
          onClick={() => void refreshFiles()}
          className="md-btn-filled md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold whitespace-nowrap"
        >
          {t.common.retry}
        </button>
      </div>
    );
  }

  if (imgs.length === 0) return <EmptyFileList />;

  const groups = new Map<string, { label: string; items: FileItem[] }>();
  imgs.forEach((img) => {
    const stamp = img.updatedAt || img.createdAt || '';
    const m = /^(\d{4})-(\d{2})/.exec(stamp);
    const key = state.sortBy !== 'updatedAt' ? '' : m ? `${m[1]}-${m[2]}` : 'unknown';
    const label = !key ? '' : m ? monthLabel(locale, m[1], m[2]) : t.images.unknownMonth;
    const group = groups.get(key);
    if (group) group.items.push(img);
    else groups.set(key, { label, items: [img] });
  });

  let idx = 0;

  return (
    <>
      {Array.from(groups.entries()).map(([key, { label, items }]) => (
        <section key={key} className="mb-7">
          {label && (
            <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
              <h2 className="min-w-0 text-[15px] font-semibold break-words md-text">{label}</h2>
              <span className="shrink-0 text-[12px] md-text-variant tabular-nums">
                {t.images.photos(items.length)}
              </span>
            </div>
          )}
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
                  aria-label={`${f.name} ${t.images.image}`}
                  style={{ '--i': i } as CSSProperties}
                  className={`md-block-card ${animCls} group relative cursor-pointer overflow-hidden p-2.5 ${
                    isSelected ? 'selected' : ''
                  }`}
                  onClick={(e) => selection.click(e, f)}
                  onDoubleClick={(e) => {
                    if ((e.target as HTMLElement).closest('[data-no-open]')) return;
                    openPreview(f);
                  }}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    openFileMenu(f, e.clientX, e.clientY);
                  }}
                  onKeyDown={(e) => selection.keyDown(e, f, openPreview)}
                >
                  <div className="md-card-inner relative flex aspect-[16/10] flex-col justify-between overflow-hidden bg-black/5">
                    <FileImagePreview
                      file={f}
                      className="absolute inset-0 h-full w-full object-cover"
                      fallback={
                        <div className="flex h-full w-full items-center justify-center md-sheet">
                          <div className="flex h-14 w-14 items-center justify-center rounded-2xl bg-[var(--rx-blue-3)] text-[var(--rx-blue-11)]">
                            <Icon name="image" className="h-7 w-7" />
                          </div>
                        </div>
                      }
                    />
                    <div
                      className="relative z-10 flex items-start justify-between gap-2 p-2"
                      data-no-open="true"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <span className="min-w-0 truncate rounded-[7px] bg-black/55 px-2.5 py-0.5 text-[12px] text-white backdrop-blur-sm">
                        {f.size === 0 ? '0 B' : formatBytes(f.size)}
                      </span>
                      <div className="flex shrink-0 items-center gap-1">
                        <label className="mp-check-wrap flex h-8 w-8 cursor-pointer items-center justify-center rounded-[8px] bg-black/55">
                          <input
                            type="checkbox"
                            data-select-id={f.id}
                            checked={isSelected}
                            aria-label={t.images.select(f.name)}
                            className={selectionClass(isSelected, state.selectedIds.size)}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) =>
                              selection.toggle(
                                f.id,
                                e.target.checked,
                                (e.nativeEvent as MouseEvent).shiftKey,
                              )
                            }
                          />
                        </label>
                        {state.features.download_enabled && (
                          <button
                            type="button"
                            data-action="download"
                            data-id={f.id}
                            title={t.images.download}
                            aria-label={t.images.downloadFile(f.name)}
                            onClick={(e) => {
                              e.stopPropagation();
                              downloadFile(f);
                            }}
                            className="flex h-8 w-8 items-center justify-center rounded-[8px] bg-black/55 text-white hover:bg-black/70"
                          >
                            <Icon name="download" className="h-4 w-4" />
                          </button>
                        )}
                        <button
                          type="button"
                          data-action="more"
                          data-id={f.id}
                          title={t.images.more}
                          aria-label={t.images.more}
                          onClick={(e) => openMoreMenu(e, f)}
                          className="flex h-8 w-8 items-center justify-center rounded-[8px] bg-black/55 text-white hover:bg-black/70"
                        >
                          <Icon name="more-vertical" className="h-4 w-4" />
                        </button>
                      </div>
                    </div>
                    <div
                      className="relative z-10 flex items-end justify-between gap-2 p-2"
                      data-no-open="true"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <span
                        className="min-w-0 truncate rounded-[7px] bg-black/55 px-2.5 py-0.5 text-[12px] text-white backdrop-blur-sm"
                        title={f.policy}
                      >
                        {f.policy}
                      </span>
                      <button
                        type="button"
                        data-action="preview"
                        data-id={f.id}
                        className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[8px] bg-black/55 text-white hover:bg-black/70"
                        title={t.images.preview}
                        aria-label={t.images.previewFile(f.name)}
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
                    <span className="flex min-w-0 flex-1 text-[13px] font-semibold md-text">
                      <BrowseName file={f} />
                    </span>
                    <span className="tabular-nums shrink-0 text-[12px] md-text-variant">
                      {f.size === 0 ? '0 B' : formatBytes(f.size)}
                    </span>
                  </div>
                  <FileLocation file={f} />
                </div>
              );
            })}
          </div>
        </section>
      ))}
    </>
  );
}
