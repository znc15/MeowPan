import { useFileActions } from '../../components/files/fileUtils';
import { CardGridSkeleton } from '../../components/ui/Skeleton';
import { selectionClass } from '../../lib/select';
import type { CSSProperties, MouseEvent as ReactMouseEvent } from 'react';
import { Icon } from '../../components/ui/Icon';
import { PreviewDialog, ShareDialog, useFileContextMenu } from '../../components/files/FileDialogs';
import { api } from '../../lib/api';
import { formatBytes, getFileMeta } from '../../lib/format';
import { BrowseName, FileLocation, usePageSelection } from '../../components/files/BrowseItems';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import EmptyFileList from '../../components/files/EmptyFileList';
import { categoryMessages, errorDetailText, fileTypeLabel } from './locale';

export default function DocLibraryPage() {
  const { state, openModal, refreshFiles } = useApp();
  const locale = state.locale;
  const t = categoryMessages[locale];
  const { downloadFile } = useFileActions();
  const selection = usePageSelection();
  const openFileMenu = useFileContextMenu();
  const openPreview = (file: FileItem) => openModal(<PreviewDialog file={file} />);
  const docs = state.files;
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
    return <CardGridSkeleton variant="docs" />;
  }

  if (state.filesError && state.files.length === 0) {
    return (
      <div role="alert" className="flex flex-col items-center justify-center py-24 text-center">
        <div className="mp-status-error mb-4 flex h-16 w-16 items-center justify-center rounded-3xl">
          <Icon name="alert-circle" className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">{t.docs.loadError}</p>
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

  if (docs.length === 0) return <EmptyFileList />;

  return (
    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
      {docs.map((f, idx) => {
        const meta = getFileMeta(f.type);
        const typeLabel = fileTypeLabel(locale, f.type);
        const isSelected = state.selectedIds.has(f.id);
        return (
          <div
            key={f.id}
            data-file-id={f.id}
            tabIndex={0}
            role="group"
            aria-label={`${f.name} ${typeLabel}`}
            style={{ '--i': Math.min(idx, 10) } as CSSProperties}
            className={`md-block-card md-ripple ${animCls} group relative flex cursor-pointer flex-col justify-between p-4 ${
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
            <div>
              <div className="flex items-start justify-between gap-3">
                <div className="flex min-w-0 flex-1 items-center gap-3">
                  <div
                    className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl ${meta.bg} ${meta.text}`}
                  >
                    <Icon name={meta.icon} className="h-5 w-5" />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="text-[13px] font-semibold md-text">
                      <BrowseName file={f} />
                    </div>
                    <FileLocation file={f} />
                    <div className="tabular-nums mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px] md-text-variant">
                      <span className="whitespace-nowrap">{typeLabel}</span>
                      <span className="whitespace-nowrap">
                        {f.size === 0 ? '0 B' : formatBytes(f.size)}
                      </span>
                      <span className="min-w-0 truncate">{f.policy}</span>
                    </div>
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1" data-no-open="true">
                  <input
                    type="checkbox"
                    data-select-id={f.id}
                    checked={isSelected}
                    aria-label={t.docs.select(f.name)}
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
                  <button
                    type="button"
                    data-action="more"
                    data-id={f.id}
                    title={t.docs.more}
                    aria-label={t.docs.more}
                    onClick={(e) => openMoreMenu(e, f)}
                    className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                  >
                    <Icon name="more-vertical" className="h-4 w-4" />
                  </button>
                </div>
              </div>
              <div className="md-sheet mt-3 flex min-w-0 items-center justify-between gap-2 rounded-2xl px-3.5 py-3 text-[12px] md-text-variant">
                <span className="shrink-0 whitespace-nowrap rounded-[7px] px-2 py-1 font-medium md-text md-container-high">
                  {typeLabel}
                </span>
                <span className="tabular-nums min-w-0 truncate">
                  {t.docs.updated(f.updatedAt || '—')}
                </span>
              </div>
            </div>
            <div
              className="mt-3.5 flex flex-wrap items-center justify-between gap-2 pt-1"
              data-no-open="true"
              onClick={(e) => e.stopPropagation()}
            >
              {state.features.public_share_enabled !== false && (
                <button
                  type="button"
                  data-action="share"
                  data-id={f.id}
                  title={t.docs.share}
                  aria-label={t.docs.shareFile(f.name)}
                  className="md-btn-text md-ripple rounded-[10px] px-3 py-1 text-[12px] font-semibold whitespace-nowrap"
                  onClick={() => openModal(<ShareDialog file={f} />)}
                >
                  {t.docs.share}
                </button>
              )}
              <div className="ml-auto flex flex-wrap items-center gap-1.5">
                {state.features.download_enabled && (
                  <a
                    href={api.files.downloadUrl(f.id)}
                    download={f.name}
                    onClick={(event) => {
                      event.preventDefault();
                      downloadFile(f);
                    }}
                    title={t.docs.download}
                    aria-label={t.docs.downloadFile(f.name)}
                    className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1 text-[12px] font-semibold whitespace-nowrap no-underline"
                  >
                    {t.docs.download}
                  </a>
                )}
                <button
                  type="button"
                  data-action="preview"
                  data-id={f.id}
                  title={t.docs.open}
                  aria-label={t.docs.openFile(f.name)}
                  className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1 text-[12px] font-semibold whitespace-nowrap"
                  onClick={() => openPreview(f)}
                >
                  {t.docs.open}
                </button>
              </div>
            </div>
          </div>
        );
      })}
    </div>
  );
}
