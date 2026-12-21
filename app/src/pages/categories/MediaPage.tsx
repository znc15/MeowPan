import { CardGridSkeleton } from '../../components/ui/Skeleton';
import { selectionClass } from '../../lib/select';
import {
  useState,
  type CSSProperties,
  type MouseEvent as ReactMouseEvent,
  type ReactNode,
} from 'react';
import { Icon } from '../../components/ui/Icon';
import { PreviewDialog, ShareDialog, useFileContextMenu } from '../../components/files/FileDialogs';
import { useFileActions } from '../../components/files/fileUtils';
import { api, apiUrl } from '../../lib/api';
import { formatBytes, isAudioFile } from '../../lib/format';
import { BrowseName, FileLocation, usePageSelection } from '../../components/files/BrowseItems';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import EmptyFileList from '../../components/files/EmptyFileList';
import { categoryMessages, errorDetailText } from './locale';

function mediaThumbnailUrl(file: Pick<FileItem, 'id' | 'version'>) {
  return apiUrl(
    '/api/v1/files/' +
      encodeURIComponent(file.id) +
      '/thumbnail?v=' +
      encodeURIComponent(String(file.version ?? 1)),
  );
}

function AudioMediaStage({
  file,
  header,
  player,
}: {
  file: FileItem;
  header: ReactNode;
  player: ReactNode;
}) {
  const coverKey = `${file.id}:${file.version ?? 1}`;
  const [cover, setCover] = useState<{ key: string; status: 'loaded' | 'error' } | null>(null);
  const status = cover?.key === coverKey ? cover.status : 'loading';
  const loaded = status === 'loaded';

  return (
    <div
      className="md-card-inner relative flex aspect-video flex-col justify-between overflow-hidden p-3.5 text-white"
      style={{ background: 'var(--rx-blue-12)', color: 'var(--rx-blue-2)' }}
    >
      {status !== 'error' && (
        <img
          key={coverKey}
          src={mediaThumbnailUrl(file)}
          alt=""
          loading="lazy"
          decoding="async"
          draggable={false}
          className={`pointer-events-none absolute inset-0 h-full w-full object-cover transition-opacity duration-[200ms] ease-out motion-reduce:transition-none ${
            loaded ? 'opacity-100' : 'opacity-0'
          }`}
          onLoad={() => setCover({ key: coverKey, status: 'loaded' })}
          onError={() => setCover({ key: coverKey, status: 'error' })}
        />
      )}
      {loaded && (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 bg-gradient-to-b from-black/45 via-black/15 to-black/55"
        />
      )}
      {header}
      {!loaded ? (
        <div className="relative z-10 flex items-center justify-center">
          <div className="flex h-12 w-12 items-center justify-center rounded-[14px] bg-white/20 backdrop-blur-md">
            <Icon name="music" className="h-6 w-6" />
          </div>
        </div>
      ) : (
        <div className="flex-1" />
      )}
      {player}
    </div>
  );
}

export default function MediaPage() {
  const { state, openModal, refreshFiles } = useApp();
  const locale = state.locale;
  const t = categoryMessages[locale];
  const { downloadFile } = useFileActions();
  const selection = usePageSelection();
  const openFileMenu = useFileContextMenu();
  const openPreview = (file: FileItem) => openModal(<PreviewDialog file={file} />);
  const media = state.files;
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
    return <CardGridSkeleton variant="media" />;
  }

  if (state.filesError && state.files.length === 0) {
    return (
      <div role="alert" className="flex flex-col items-center justify-center py-24 text-center">
        <div className="mp-status-error mb-4 flex h-16 w-16 items-center justify-center rounded-3xl">
          <Icon name="alert-circle" className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">{t.media.loadError}</p>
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

  if (media.length === 0) return <EmptyFileList />;

  return (
    <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
      {media.map((f, idx) => {
        const isAudio = isAudioFile(f);
        const isSelected = state.selectedIds.has(f.id);
        const previewUrl = api.files.previewUrl(f.id);
        const thumbnailUrl = mediaThumbnailUrl(f);
        const controlsList = state.features.download_enabled ? undefined : 'nodownload';
        return (
          <div
            key={f.id}
            data-file-id={f.id}
            tabIndex={0}
            role="group"
            aria-label={isAudio ? t.media.audioFile(f.name) : t.media.videoFile(f.name)}
            style={{ '--i': Math.min(idx, 10) } as CSSProperties}
            className={`md-block-card ${animCls} group cursor-pointer overflow-hidden p-3 ${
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
            {isAudio ? (
              <AudioMediaStage
                file={f}
                header={
                  <div
                    className="relative z-10 flex items-center justify-between"
                    data-no-open="true"
                    onClick={(e) => e.stopPropagation()}
                  >
                    <span className="shrink-0 rounded-[7px] bg-black/45 px-2.5 py-0.5 text-[12px] backdrop-blur-sm">
                      {t.media.audio}
                    </span>
                    <div className="flex shrink-0 items-center gap-1">
                      <label className="mp-check-wrap flex h-8 w-8 cursor-pointer items-center justify-center rounded-[8px] bg-black/55">
                        <input
                          type="checkbox"
                          data-select-id={f.id}
                          checked={isSelected}
                          aria-label={t.media.select(f.name)}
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
                      <button
                        type="button"
                        data-action="more"
                        data-id={f.id}
                        title={t.media.more}
                        aria-label={t.media.more}
                        onClick={(e) => openMoreMenu(e, f)}
                        className="flex h-8 w-8 items-center justify-center rounded-[8px] bg-black/55 text-white hover:bg-black/70"
                      >
                        <Icon name="more-vertical" className="h-4 w-4" />
                      </button>
                    </div>
                  </div>
                }
                player={
                  <audio
                    controls
                    preload="none"
                    src={previewUrl}
                    data-no-open="true"
                    aria-label={f.name}
                    controlsList={controlsList}
                    className="relative z-10 w-full"
                    onClick={(e) => e.stopPropagation()}
                  />
                }
              />
            ) : (
              <div
                className="md-card-inner relative aspect-video overflow-hidden bg-black"
                data-no-open="true"
              >
                <video
                  controls
                  preload="none"
                  poster={thumbnailUrl}
                  src={previewUrl}
                  aria-label={f.name}
                  controlsList={controlsList}
                  className="absolute inset-0 h-full w-full object-cover"
                  onClick={(e) => e.stopPropagation()}
                />
                <div
                  className="pointer-events-none absolute left-2 right-2 top-2 z-10 flex items-center justify-between gap-2"
                  data-no-open="true"
                  onClick={(e) => e.stopPropagation()}
                >
                  <span className="pointer-events-auto shrink-0 rounded-[7px] bg-black/55 px-2.5 py-0.5 text-[12px] text-white backdrop-blur-sm">
                    {t.media.video}
                  </span>
                  <div className="pointer-events-auto flex shrink-0 items-center gap-1">
                    <label className="mp-check-wrap flex h-8 w-8 cursor-pointer items-center justify-center rounded-[8px] bg-black/55">
                      <input
                        type="checkbox"
                        data-select-id={f.id}
                        checked={isSelected}
                        aria-label={t.media.select(f.name)}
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
                    <button
                      type="button"
                      data-action="more"
                      data-id={f.id}
                      title={t.media.more}
                      aria-label={t.media.more}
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
              <div className="min-w-0 flex-1">
                <div className="text-[13px] font-semibold md-text">
                  <BrowseName file={f} />
                </div>
                <FileLocation file={f} />
                <div className="tabular-nums mt-0.5 flex items-center gap-2 text-[12px] md-text-variant">
                  <span className="shrink-0 whitespace-nowrap">
                    {f.size === 0 ? '0 B' : formatBytes(f.size)}
                  </span>
                  <span className="min-w-0 truncate">{f.updatedAt || '—'}</span>
                </div>
              </div>
              <div
                className="flex shrink-0 items-center gap-1"
                data-no-open="true"
                onClick={(e) => e.stopPropagation()}
              >
                {state.features.public_share_enabled !== false && (
                  <button
                    type="button"
                    data-action="share"
                    data-id={f.id}
                    className="md-btn-text shrink-0 rounded-[10px] p-2"
                    title={t.media.share}
                    aria-label={t.media.shareFile(f.name)}
                    onClick={() => openModal(<ShareDialog file={f} />)}
                  >
                    <Icon name="share-2" className="h-4 w-4" />
                  </button>
                )}
                {state.features.download_enabled && (
                  <button
                    type="button"
                    data-action="download"
                    data-id={f.id}
                    className="md-btn-text shrink-0 rounded-[10px] p-2"
                    title={t.media.download}
                    aria-label={t.media.downloadFile(f.name)}
                    onClick={() => downloadFile(f)}
                  >
                    <Icon name="download" className="h-4 w-4" />
                  </button>
                )}
                <button
                  type="button"
                  data-action="preview"
                  data-id={f.id}
                  className="md-btn-text shrink-0 rounded-[10px] p-2"
                  title={t.media.play}
                  aria-label={t.media.playFile(f.name)}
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
