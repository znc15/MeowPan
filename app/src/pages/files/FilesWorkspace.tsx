import {
  CardGridSkeleton,
  TableSkeleton,
  type TableSkeletonColumn,
} from '../../components/ui/Skeleton';
import { selectionClass } from '../../lib/select';
import {
  useRef,
  useState,
  type CSSProperties,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent,
} from 'react';
import { Columns3 } from 'lucide-react';
import { apiUrl } from '../../lib/api';
import { isNonChineseLocale, pickLocale } from '../../lib/appearance';
import { messages } from '../../lib/i18n';
import { useApp } from '../../lib/store';
import {
  BrowseName,
  dragFile,
  FileLocation,
  usePageSelection,
  useFolderDrop,
} from '../../components/files/BrowseItems';
import { formatBytes, getItemVisualMeta, isAudioFile, type FileMeta } from '../../lib/format';
import type { FileItem } from '../../lib/types';
import { Icon } from '../../components/ui/Icon';
import { getFolderVisual, useFileActions } from '../../components/files/fileUtils';
import {
  FileImagePreview,
  PreviewDialog,
  ShareDialog,
  useFileContextMenu,
} from '../../components/files/FileDialogs';
import EmptyFileList from '../../components/files/EmptyFileList';
import './files-workspace.css';

function mediaThumbnailUrl(file: Pick<FileItem, 'id' | 'version'>) {
  return apiUrl(
    '/api/v1/files/' +
      encodeURIComponent(file.id) +
      '/thumbnail?v=' +
      encodeURIComponent(String(file.version ?? 1)),
  );
}

function AudioCoverPreview({ file, meta }: { file: FileItem; meta: FileMeta }) {
  const coverKey = `${file.id}:${file.version ?? 1}`;
  const [cover, setCover] = useState<{ key: string; status: 'loaded' | 'error' } | null>(null);
  const status = cover?.key === coverKey ? cover.status : 'loading';

  const fallback = (
    <div className="flex h-full w-full flex-col items-center justify-center gap-1.5 bg-[var(--rx-purple-2)]">
      <div
        className={`flex h-14 w-14 items-center justify-center rounded-2xl border-[0.5px] border-[var(--rx-purple-6)] ${meta.bg} ${meta.text}`}
      >
        <Icon name="music" className="h-7 w-7" />
      </div>
    </div>
  );

  if (status === 'error') return fallback;

  return (
    <div className="relative h-full w-full">
      {status !== 'loaded' && fallback}
      <img
        key={coverKey}
        src={mediaThumbnailUrl(file)}
        alt={file.name}
        loading="lazy"
        decoding="async"
        draggable={false}
        className={`absolute inset-0 h-full w-full object-cover transition-opacity duration-[200ms] ease-out motion-reduce:transition-none ${
          status === 'loaded' ? 'opacity-100' : 'opacity-0'
        }`}
        onLoad={() => setCover({ key: coverKey, status: 'loaded' })}
        onError={() => setCover({ key: coverKey, status: 'error' })}
      />
    </div>
  );
}

function VideoCoverPreview({ file, meta }: { file: FileItem; meta: FileMeta }) {
  const coverKey = `${file.id}:${file.version ?? 1}`;
  const [cover, setCover] = useState<{ key: string; status: 'loaded' | 'error' } | null>(null);
  const status = cover?.key === coverKey ? cover.status : 'loading';

  const fallback = (
    <div
      className={`flex h-14 w-14 items-center justify-center rounded-2xl ${meta.bg} ${meta.text}`}
    >
      <Icon name={meta.icon} className="h-7 w-7" />
    </div>
  );

  if (status === 'error') return fallback;

  return (
    <div className="relative flex h-full w-full items-center justify-center">
      {status !== 'loaded' && fallback}
      <img
        key={coverKey}
        src={mediaThumbnailUrl(file)}
        alt={file.name}
        loading="lazy"
        decoding="async"
        draggable={false}
        className={`absolute inset-0 h-full w-full object-cover transition-opacity duration-[200ms] ease-out motion-reduce:transition-none ${
          status === 'loaded' ? 'opacity-100' : 'opacity-0'
        }`}
        onLoad={() => setCover({ key: coverKey, status: 'loaded' })}
        onError={() => setCover({ key: coverKey, status: 'error' })}
      />
      {status === 'loaded' && (
        <span
          aria-hidden="true"
          data-video-play-badge
          className="pointer-events-none absolute left-2 top-2 z-[1] flex h-7 w-7 items-center justify-center rounded-full border-[0.5px] border-white/25 bg-black/60 text-white backdrop-blur-[2px]"
        >
          <Icon name="play" className="h-3.5 w-3.5 translate-x-[0.5px] fill-current" />
        </span>
      )}
    </div>
  );
}

export default function FilesWorkspace() {
  const { state, set, patch, openModal, refreshFiles } = useApp();
  const { toggleStar, downloadFile, downloadZip } = useFileActions();
  const openFileMenu = useFileContextMenu();
  const files = state.files;
  const selection = usePageSelection();
  const drop = useFolderDrop();
  const pointer = useRef<'mouse' | 'tap' | 'menu'>('mouse');
  const en = isNonChineseLocale(state.locale);
  const sort = pickLocale(state.locale, messages).sort;
  const more = en ? 'More actions' : '更多操作';
  const download = en ? 'Download' : '下载';
  const share = en ? 'Share' : '分享';
  const preview = en ? 'Preview' : '预览';
  const starLabel = (file: FileItem) =>
    file.starred ? (en ? 'Unstar' : '取消星标') : en ? 'Star' : '加星标';
  const itemCount = (count: number) =>
    en ? `${count} item${count === 1 ? '' : 's'}` : `${count} 项`;

  const goIntoFolder = (folderId: string) => {
    patch({
      currentFolderId: folderId,
      selectedIds: new Set<string>(),
      inspectedId: null,
    });
  };

  const openPreview = (file: FileItem) => openModal(<PreviewDialog file={file} />);
  const openShare = (file: FileItem) => openModal(<ShareDialog file={file} />);

  const openItem = (file: FileItem) => {
    if (file.type === 'folder') goIntoFolder(file.id);
    else openPreview(file);
  };

  const itemEvents = (file: FileItem) => ({
    // Use the browser's click after a tap, so scrolling never opens an item.
    onPointerDown: (event: PointerEvent) => {
      if (event.pointerType !== 'touch') pointer.current = 'mouse';
      else if (state.activePopover || document.querySelector('#context-menu.open, :popover-open'))
        pointer.current = 'menu';
      else pointer.current = 'tap';
    },
    onClick: (event: ReactMouseEvent) => {
      if (pointer.current !== 'menu')
        selection.click(event, file, pointer.current === 'tap' ? openItem : undefined);
    },
    onDoubleClick: (event: ReactMouseEvent) => {
      if (pointer.current !== 'mouse') return;
      if (!(event.target as Element).closest('[data-no-open]')) openItem(file);
    },
    onContextMenu: (event: ReactMouseEvent) => {
      event.preventDefault();
      pointer.current = 'menu';
      openFileMenu(file, event.clientX, event.clientY);
    },
  });

  const selectItem = (file: FileItem, checked: boolean) => (
    <label className="mp-file-check" data-no-open="true">
      <input
        type="checkbox"
        data-select-id={file.id}
        checked={checked}
        aria-label={`${en ? 'Select' : '选择'} ${file.name}`}
        className={selectionClass(checked, state.selectedIds.size)}
        onChange={(e) =>
          selection.toggle(file.id, e.target.checked, (e.nativeEvent as MouseEvent).shiftKey)
        }
      />
    </label>
  );

  const openMoreMenu = (e: ReactMouseEvent, file: FileItem) => {
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    openFileMenu(file, rect.right, rect.bottom + 4);
  };

  const handleWorkspaceClick = (e: ReactMouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement;
    if (
      target.closest('[data-file-id], [data-no-open]') ||
      target.closest('button') ||
      target.closest('input') ||
      target.closest('select')
    ) {
      return;
    }
    if (state.selectedIds.size > 0) set('selectedIds', new Set<string>());
  };

  if ((state.loadingFiles || (!state.filePage && !state.filesError)) && state.files.length === 0) {
    if (state.viewMode === 'grid') {
      return <CardGridSkeleton variant="files" />;
    }
    const cols = state.listCols;
    const skeletonColumns: TableSkeletonColumn[] = [
      { kind: 'check', width: '44px' },
      { label: sort.name, kind: 'avatar-text' },
      ...(cols.policy
        ? [{ label: en ? 'Storage' : '存储节点', kind: 'badge' as const, width: '96px' }]
        : []),
      ...(cols.size
        ? [{ label: sort.size, kind: 'short' as const, width: '84px', align: 'right' as const }]
        : []),
      ...(cols.updated
        ? [
            {
              label: sort.updatedAt,
              kind: 'text' as const,
              width: '144px',
              align: 'right' as const,
            },
          ]
        : []),
      ...(cols.hash ? [{ label: 'SHA-256', kind: 'short' as const, width: '112px' }] : []),
      ...(cols.meta
        ? [{ label: en ? 'Properties' : '自定义属性', kind: 'text' as const, width: '13%' }]
        : []),
      { label: '', kind: 'actions', width: '116px', align: 'right' },
    ];
    return <TableSkeleton variant="workspace" rows={10} columns={skeletonColumns} />;
  }

  if (state.filesError && state.files.length === 0) {
    return (
      <div role="alert" className="flex flex-col items-center justify-center py-24 text-center">
        <div className="mp-status-error mb-4 flex h-16 w-16 items-center justify-center rounded-3xl">
          <Icon name="alert-circle" className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">
          {en ? 'Could not load files' : '文件列表加载失败'}
        </p>
        <p className="mt-1 max-w-md text-sm md-text-variant">{state.filesError}</p>
        <button
          type="button"
          onClick={() => void refreshFiles()}
          className="md-btn-filled md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
        >
          {en ? 'Retry' : '重试'}
        </button>
        {state.fileTarget || state.currentFolderId !== 'root' ? (
          <button
            type="button"
            className="md-btn-text mt-2 rounded-lg px-4 py-2 text-[12px]"
            onClick={() => goIntoFolder(state.fileTarget ? state.currentFolderId : 'root')}
          >
            {state.fileTarget
              ? en
                ? 'View folder'
                : '查看目录'
              : en
                ? 'Back to My files'
                : '返回我的文件'}
          </button>
        ) : null}
      </div>
    );
  }

  if (files.length === 0) return <EmptyFileList onClick={handleWorkspaceClick} />;

  if (state.viewMode === 'grid') {
    const folders = files.filter((f) => f.type === 'folder');
    const regularFiles = files.filter((f) => f.type !== 'folder');

    return (
      <div className="mp-file-grid" onClick={handleWorkspaceClick} aria-busy={state.loadingFiles}>
        {folders.length ? (
          <section className="mb-6">
            <div className="mb-3 text-[12px] font-semibold tracking-wide md-text-variant">
              {en ? 'Folders' : '文件夹'}
            </div>
            <div className="md-folders-grid">
              {folders.map((f) => {
                const isSelected = state.selectedIds.has(f.id);
                const fv = getFolderVisual(f);
                const subCount = state.filePage?.child_counts[f.id];
                const cardStyle: CSSProperties = {
                  padding: 'var(--md-card-pad)',
                };
                return (
                  <div
                    key={f.id}
                    data-file-id={f.id}
                    {...dragFile(f)}
                    {...(f.type === 'folder' ? drop(f.id) : {})}
                    tabIndex={0}
                    role="group"
                    aria-label={`${f.name} ${en ? 'folder' : '文件夹'}`}
                    style={cardStyle}
                    className={`md-block-card md-ripple group relative flex cursor-pointer items-center gap-3 pr-2 ${
                      isSelected ? 'selected' : ''
                    }`}
                    {...itemEvents(f)}
                    onKeyDown={(e) => selection.keyDown(e, f, openItem)}
                  >
                    <div
                      className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-[12px] ${fv.bg} ${fv.text}`}
                    >
                      {fv.emoji ? (
                        <span className="text-[20px] leading-none">{fv.emoji}</span>
                      ) : (
                        <Icon name="folder" className="h-5 w-5" />
                      )}
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="flex min-w-0 items-center gap-1.5 text-[13px] font-semibold md-text">
                        <BrowseName file={f} />
                        {f.starred && (
                          <Icon
                            name="star"
                            className="h-3.5 w-3.5 shrink-0 fill-[var(--rx-amber-9)] text-[var(--rx-amber-11)]"
                          />
                        )}
                      </div>
                      <div className="mt-1 flex items-center gap-2 whitespace-nowrap text-[12px] font-medium md-text-variant">
                        {subCount !== undefined && (
                          <span className="shrink-0">{itemCount(subCount)}</span>
                        )}
                        <span className="truncate">{f.policy}</span>
                      </div>
                      <FileLocation file={f} />
                    </div>
                    <div className="flex shrink-0 items-center gap-1" data-no-open="true">
                      {selectItem(f, isSelected)}
                      <button
                        type="button"
                        data-action="more"
                        data-id={f.id}
                        aria-label={more}
                        title={more}
                        onClick={(e) => openMoreMenu(e, f)}
                        className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                      >
                        <Icon name="more-vertical" className="h-4 w-4" />
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          </section>
        ) : null}

        {regularFiles.length ? (
          <section>
            <div className="mb-3 text-[12px] font-semibold tracking-wide md-text-variant">
              {en ? 'Files' : '文件'}
            </div>
            <div className="md-files-grid">
              {regularFiles.map((f) => {
                const meta = getItemVisualMeta(f);
                const audio = isAudioFile(f);
                const isSelected = state.selectedIds.has(f.id);
                const cardStyle: CSSProperties = {
                  padding: 'var(--md-card-pad)',
                };
                const thumbStyle: CSSProperties = { height: 'var(--md-thumb-h)' };
                return (
                  <div
                    key={f.id}
                    data-file-id={f.id}
                    {...dragFile(f)}
                    {...(f.type === 'folder' ? drop(f.id) : {})}
                    tabIndex={0}
                    role="group"
                    aria-label={en ? f.name : `${f.name} ${meta.label}`}
                    style={cardStyle}
                    className={`md-block-card md-ripple group relative flex cursor-pointer flex-col overflow-hidden ${
                      isSelected ? 'selected' : ''
                    }`}
                    {...itemEvents(f)}
                    onKeyDown={(e) => selection.keyDown(e, f, openItem)}
                  >
                    <div className="mp-grid-heading mb-2.5 flex items-center justify-between gap-2 px-1">
                      <div className="flex min-w-0 items-center gap-2">
                        <div
                          className={`mp-grid-file-icon flex h-7 w-7 shrink-0 items-center justify-center rounded-lg ${meta.bg} ${meta.text}`}
                        >
                          <Icon name={meta.icon} className="h-4 w-4" />
                        </div>
                        <span className="min-w-0 text-[13px] font-semibold md-text">
                          <BrowseName file={f} />
                        </span>
                        {f.starred ? (
                          <Icon
                            name="star"
                            className="h-3.5 w-3.5 shrink-0 fill-[var(--rx-amber-9)] text-[var(--rx-amber-11)]"
                          />
                        ) : null}
                        {f.locked ? (
                          <Icon
                            name="lock"
                            className="h-3.5 w-3.5 shrink-0 text-[var(--rx-amber-11)]"
                          />
                        ) : null}
                      </div>
                      <div className="flex shrink-0 items-center gap-1" data-no-open="true">
                        {selectItem(f, isSelected)}
                        <button
                          type="button"
                          data-action="more"
                          data-id={f.id}
                          aria-label={more}
                          title={more}
                          onClick={(e) => openMoreMenu(e, f)}
                          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                        >
                          <Icon name="more-vertical" className="h-4 w-4" />
                        </button>
                      </div>
                    </div>

                    <div
                      className="md-card-inner relative flex items-center justify-center overflow-hidden md-sheet"
                      style={thumbStyle}
                    >
                      {f.type === 'image' ? (
                        <FileImagePreview
                          file={f}
                          className="h-full w-full object-cover"
                          fallback={
                            <div
                              className={`flex h-14 w-14 items-center justify-center rounded-2xl ${meta.bg} ${meta.text}`}
                            >
                              <Icon name={meta.icon} className="h-7 w-7" />
                            </div>
                          }
                        />
                      ) : audio ? (
                        <AudioCoverPreview file={f} meta={meta} />
                      ) : f.type === 'video' ? (
                        <VideoCoverPreview file={f} meta={meta} />
                      ) : f.type === 'code' && f.previewCode ? (
                        <pre className="h-full w-full overflow-hidden p-3 font-mono text-[12px] leading-relaxed md-text-variant opacity-80">
                          {f.previewCode.slice(0, 180)}
                        </pre>
                      ) : (
                        <div
                          className={`flex h-14 w-14 items-center justify-center rounded-2xl ${meta.bg} ${meta.text}`}
                        >
                          <Icon name={meta.icon} className="h-7 w-7" />
                        </div>
                      )}
                      <div
                        className="md-sheet absolute bottom-2 right-2 hidden items-center gap-0.5 rounded-[10px] p-1 opacity-0 mp-hairline pointer-events-none transition-opacity duration-[250ms] ease-out group-hover:pointer-events-auto focus-within:pointer-events-auto group-hover:opacity-100 focus-within:opacity-100 sm:flex"
                        data-no-open="true"
                      >
                        <button
                          type="button"
                          data-action="star"
                          data-id={f.id}
                          title={starLabel(f)}
                          aria-label={`${starLabel(f)} ${f.name}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            void toggleStar(f);
                          }}
                          className={`md-btn-text flex h-7 w-7 items-center justify-center rounded-[7px] ${
                            f.starred ? 'text-[var(--rx-amber-11)]' : ''
                          }`}
                        >
                          <Icon
                            name="star"
                            className={`h-3.5 w-3.5 ${f.starred ? 'fill-[var(--rx-amber-9)] text-[var(--rx-amber-11)]' : ''}`}
                          />
                        </button>
                        <button
                          type="button"
                          data-action="preview"
                          data-id={f.id}
                          title={preview}
                          aria-label={`${preview} ${f.name}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            openPreview(f);
                          }}
                          className="md-btn-text flex h-7 w-7 items-center justify-center rounded-[7px]"
                        >
                          <Icon name="eye" className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          data-action="share"
                          data-id={f.id}
                          title={share}
                          aria-label={`${share} ${f.name}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            openShare(f);
                          }}
                          className="md-btn-text flex h-7 w-7 items-center justify-center rounded-[7px]"
                        >
                          <Icon name="share-2" className="h-3.5 w-3.5" />
                        </button>
                        {state.features.download_enabled && (
                          <button
                            type="button"
                            data-action="download"
                            data-id={f.id}
                            title={download}
                            aria-label={`${download} ${f.name}`}
                            onClick={(e) => {
                              e.stopPropagation();
                              downloadFile(f);
                            }}
                            className="md-btn-text flex h-7 w-7 items-center justify-center rounded-[7px]"
                          >
                            <Icon name="download" className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                    </div>

                    <div className="mt-2.5 flex items-center justify-between gap-2 px-1 text-[12px] md-text-variant">
                      <span className="tabular-nums truncate font-medium">
                        {f.size === 0 ? '0 B' : formatBytes(f.size)}
                      </span>
                      <span className="md-sheet max-w-[65%] truncate rounded-[7px] px-2 py-0.5 text-[12px] font-medium md-text">
                        {f.policy}
                      </span>
                    </div>
                    <FileLocation file={f} />
                  </div>
                );
              })}
            </div>
          </section>
        ) : null}
      </div>
    );
  }

  const allSelected = files.length > 0 && files.every((f) => state.selectedIds.has(f.id));
  const cols = state.listCols;
  const selectPage = en ? 'Select this page' : '全选本页';
  const columnsLabel = en ? 'Columns' : '显示列';
  const colLabels = {
    policy: en ? 'Storage' : '存储节点',
    size: sort.size,
    updated: sort.updatedAt,
    hash: 'SHA-256',
    meta: en ? 'Properties' : '自定义属性',
  };

  return (
    <div
      className="mp-file-table md-container-low"
      onClick={handleWorkspaceClick}
      aria-busy={state.loadingFiles}
    >
      <table className="mp-file-list w-full table-fixed border-collapse text-left text-[13px]">
        <thead data-no-open="true">
          <tr className="group mp-hairline-b text-[12px] font-semibold md-text-variant">
            <th scope="col" className="w-11">
              <label className="mp-file-check" title={selectPage}>
                <input
                  type="checkbox"
                  id="select-all-cb"
                  checked={allSelected}
                  ref={(el) => {
                    if (el)
                      el.indeterminate =
                        !allSelected && files.some((file) => state.selectedIds.has(file.id));
                  }}
                  aria-label={selectPage}
                  className={selectionClass(
                    allSelected || state.selectedIds.size > 0,
                    state.selectedIds.size,
                  )}
                  onChange={(e) => {
                    const checked = e.target.checked;
                    set('selectedIds', (prev) => {
                      if (!checked) return new Set<string>();
                      const next = new Set(prev);
                      files.forEach((f) => next.add(f.id));
                      return next;
                    });
                  }}
                />
              </label>
            </th>
            <th scope="col">{sort.name}</th>
            {cols.policy && (
              <th scope="col" className="mp-file-field w-24">
                {colLabels.policy}
              </th>
            )}
            {cols.size && (
              <th scope="col" className="mp-file-field w-[84px] pr-3 text-right">
                {colLabels.size}
              </th>
            )}
            {cols.updated && (
              <th scope="col" className="mp-file-field w-36 pr-3 text-right">
                {colLabels.updated}
              </th>
            )}
            {cols.hash && (
              <th scope="col" className="mp-file-extra w-28">
                {colLabels.hash}
              </th>
            )}
            {cols.meta && (
              <th scope="col" className="mp-file-extra w-[13%]">
                {colLabels.meta}
              </th>
            )}
            <th
              scope="col"
              className="mp-file-actions text-right"
              aria-label={en ? 'Actions' : '操作'}
            >
              <button
                type="button"
                className="md-btn-text inline-flex h-11 items-center gap-1.5 rounded-xl px-3"
                popoverTarget="mp-file-columns"
              >
                <Columns3 size={16} aria-hidden="true" />
                {columnsLabel}
              </button>
              <div id="mp-file-columns" popover="auto" role="group" aria-label={columnsLabel}>
                {(Object.keys(colLabels) as (keyof typeof cols)[]).map((key) => (
                  <label key={key}>
                    <input
                      type="checkbox"
                      className="md-checkbox"
                      data-toggle-col={key}
                      checked={cols[key]}
                      onChange={() => set('listCols', (prev) => ({ ...prev, [key]: !prev[key] }))}
                    />
                    {colLabels[key]}
                  </label>
                ))}
              </div>
            </th>
          </tr>
        </thead>
        <tbody className="divide-y-[0.5px] divide-[var(--md-outline-variant)]">
          {files.map((f) => {
            const meta = getItemVisualMeta(f);
            const isSelected = state.selectedIds.has(f.id);
            const children = state.filePage?.child_counts[f.id];
            const size =
              f.type === 'folder'
                ? children === undefined
                  ? '—'
                  : itemCount(children)
                : f.size === 0
                  ? '0 B'
                  : formatBytes(f.size);
            const hash = cols.hash && f.hash && f.hash !== '—' ? `${f.hash.slice(0, 12)}…` : '';
            const tags = f.tags.join(en ? ', ' : '、');
            const properties =
              cols.meta && f.customMeta
                ? Object.entries(f.customMeta)
                    .slice(0, 2)
                    .map(([k, v]) => `${k}: ${v}`)
                    .join('  ')
                : '';
            return (
              <tr
                key={f.id}
                data-file-id={f.id}
                {...dragFile(f)}
                {...(f.type === 'folder' ? drop(f.id) : {})}
                tabIndex={0}
                aria-label={en ? f.name : `${f.name} ${meta.label}`}
                className={`md-list-row group cursor-pointer ${isSelected ? 'selected' : ''}`}
                {...itemEvents(f)}
                onKeyDown={(e) => selection.keyDown(e, f, openItem)}
              >
                <td className="align-middle" data-no-open="true">
                  {selectItem(f, isSelected)}
                </td>
                <td className="mp-file-name py-3">
                  <div className="flex min-w-0 items-center gap-2">
                    <div
                      className={`mp-file-icon flex h-9 w-9 shrink-0 items-center justify-center rounded-xl ${meta.bg} ${meta.text}`}
                    >
                      <Icon name={meta.icon} className="h-4 w-4" />
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="min-w-0 font-medium md-text">
                          <BrowseName file={f} />
                        </span>
                        {f.locked ? (
                          <Icon
                            name="lock"
                            className="h-3.5 w-3.5 shrink-0 text-[var(--rx-amber-11)]"
                          />
                        ) : null}
                        {tags && (
                          <span
                            className="mp-file-tags md-container-high max-w-[35%] truncate rounded-[6px] px-2 py-0.5 text-[12px] font-medium md-text"
                            title={tags}
                          >
                            {tags}
                          </span>
                        )}
                      </div>
                      <div className="mp-file-summary tabular-nums md-text-variant text-[12px]">
                        {cols.size && <span>{size}</span>}
                        {cols.updated && f.updatedAt && (
                          <span title={f.updatedAt}>
                            {f.updatedAt.slice(0, 10)}
                            <span className="mp-file-time">{f.updatedAt.slice(10)}</span>
                          </span>
                        )}
                        {cols.policy && (
                          <span className="mp-file-storage truncate" title={f.policy}>
                            {f.policy}
                          </span>
                        )}
                      </div>
                      {(hash || properties) && (
                        <div className="mp-file-details md-text-variant text-[12px]">
                          {hash && (
                            <span className="font-mono" title={f.hash}>
                              {hash}
                            </span>
                          )}
                          {properties && (
                            <span className="truncate" title={properties}>
                              {properties}
                            </span>
                          )}
                        </div>
                      )}
                      <FileLocation file={f} />
                    </div>
                  </div>
                </td>
                {cols.policy && (
                  <td className="mp-file-field pr-2">
                    <span
                      className="md-sheet block w-fit max-w-full truncate rounded-[7px] px-2 py-0.5 text-[12px] font-medium md-text"
                      title={f.policy}
                    >
                      {f.policy}
                    </span>
                  </td>
                )}
                {cols.size && (
                  <td
                    className="mp-file-field tabular-nums truncate pr-3 text-right font-medium md-text-variant"
                    title={size}
                  >
                    {size}
                  </td>
                )}
                {cols.updated && (
                  <td
                    className="mp-file-field tabular-nums truncate pr-3 text-right md-text-variant"
                    title={f.updatedAt}
                  >
                    {f.updatedAt}
                  </td>
                )}
                {cols.hash && (
                  <td
                    className="mp-file-extra truncate pr-2 font-mono text-[12px] md-text-variant"
                    title={f.hash || (en ? 'Pending' : '待计算')}
                  >
                    {hash || '—'}
                  </td>
                )}
                {cols.meta && (
                  <td
                    className="mp-file-extra truncate pr-2 text-[12px] md-text-variant"
                    title={properties}
                  >
                    {properties || '—'}
                  </td>
                )}
                <td data-no-open="true">
                  <div className="mp-file-buttons flex items-center justify-end">
                    <button
                      type="button"
                      data-action="star"
                      data-id={f.id}
                      title={starLabel(f)}
                      aria-label={`${starLabel(f)} ${f.name}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        void toggleStar(f);
                      }}
                      className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                    >
                      <Icon
                        name="star"
                        className={`h-4 w-4 ${f.starred ? 'fill-[var(--rx-amber-9)] text-[var(--rx-amber-11)]' : ''}`}
                      />
                    </button>
                    {state.features.download_enabled ? (
                      <button
                        type="button"
                        data-action="download"
                        data-id={f.id}
                        title={f.type === 'folder' ? (en ? 'Download ZIP' : '打包下载') : download}
                        aria-label={`${f.type === 'folder' ? (en ? 'Download ZIP' : '打包下载') : download} ${f.name}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          if (f.type === 'folder') downloadZip([f]);
                          else downloadFile(f);
                        }}
                        className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                      >
                        <Icon name="download" className="h-4 w-4" />
                      </button>
                    ) : null}
                    <button
                      type="button"
                      data-action="share"
                      data-id={f.id}
                      title={share}
                      aria-label={`${share} ${f.name}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        openShare(f);
                      }}
                      className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                    >
                      <Icon name="share-2" className="h-4 w-4" />
                    </button>
                    <button
                      type="button"
                      data-action="more"
                      data-id={f.id}
                      title={more}
                      aria-label={more}
                      onClick={(e) => openMoreMenu(e, f)}
                      className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                    >
                      <Icon name="more-vertical" className="h-4 w-4" />
                    </button>
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
