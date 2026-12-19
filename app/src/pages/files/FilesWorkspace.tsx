import { selectionClass } from '../../lib/select';
import type { CSSProperties, MouseEvent as ReactMouseEvent } from 'react';
import { useApp } from '../../lib/store';
import {
  BrowseName,
  dragFile,
  FileLocation,
  usePageSelection,
  useFolderDrop,
} from '../../components/files/BrowseItems';
import { formatBytes, getFileMeta } from '../../lib/format';
import type { FileItem } from '../../lib/types';
import { Icon } from '../../components/ui/Icon';
import { getFolderVisual, triggerDownload, useFileActions } from '../../components/files/fileUtils';
import {
  FileImagePreview,
  PreviewDialog,
  ShareDialog,
  useFileContextMenu,
} from '../../components/files/FileDialogs';
import { triggerFilePicker } from '../../features/upload';

type CustomStyle = CSSProperties & { '--i'?: number };

function FilesSkeleton() {
  return (
    <div aria-busy="true" aria-label="正在加载文件" className="space-y-5">
      <div className="md-folders-grid">
        {[0, 1, 2].map((i) => (
          <div key={i} className="md-container h-[74px] animate-pulse rounded-[16px]" />
        ))}
      </div>
      <div className="md-files-grid">
        {[0, 1, 2, 3, 4, 5].map((i) => (
          <div key={i} className="md-container h-[180px] animate-pulse rounded-[16px]" />
        ))}
      </div>
    </div>
  );
}

export default function FilesWorkspace() {
  const { state, set, patch, openModal, refreshFiles } = useApp();
  const { toggleStar } = useFileActions();
  const openFileMenu = useFileContextMenu();
  const files = state.files;
  const selection = usePageSelection();
  const drop = useFolderDrop();
  const animCls =
    state.animateEntrance && !state.filePage?.next_cursor && !state.filePage?.prev_cursor
      ? 'md-stagger'
      : '';

  const hasFilter =
    state.search.trim() !== '' ||
    state.activeTag !== '全部' ||
    state.advType !== 'all' ||
    state.advPolicy !== 'all' ||
    state.advSize !== 'all';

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

  const handleCardDoubleClick = (e: ReactMouseEvent, file: FileItem) => {
    if ((e.target as HTMLElement).closest('[data-no-open]')) return;
    openItem(file);
  };

  const handleContextMenu = (e: ReactMouseEvent, file: FileItem) => {
    e.preventDefault();
    openFileMenu(file, e.clientX, e.clientY);
  };

  const openMoreMenu = (e: ReactMouseEvent, file: FileItem) => {
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    openFileMenu(file, rect.right, rect.bottom + 4);
  };

  const handleWorkspaceClick = (e: ReactMouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement;
    if (
      target.closest('[data-file-id]') ||
      target.closest('button') ||
      target.closest('input') ||
      target.closest('select')
    ) {
      return;
    }
    if (state.selectedIds.size > 0) set('selectedIds', new Set<string>());
  };

  const clearFilters = () => {
    patch({
      search: '',
      activeTag: '全部',
      advType: 'all',
      advPolicy: 'all',
      advSize: 'all',
    });
  };

  if (state.loadingFiles && state.files.length === 0) {
    return <FilesSkeleton />;
  }

  if (state.filesError && state.files.length === 0) {
    return (
      <div role="alert" className="flex flex-col items-center justify-center py-24 text-center">
        <div className="mp-status-error mb-4 flex h-16 w-16 items-center justify-center rounded-3xl">
          <Icon name="alert-circle" className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">文件列表加载失败</p>
        <p className="mt-1 max-w-md text-sm md-text-variant">{state.filesError}</p>
        <button
          type="button"
          onClick={() => void refreshFiles()}
          className="md-btn-filled md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
        >
          重试
        </button>
        {state.fileTarget || state.currentFolderId !== 'root' ? (
          <button
            type="button"
            className="md-btn-text mt-2 rounded-lg px-4 py-2 text-[12px]"
            onClick={() => goIntoFolder(state.fileTarget ? state.currentFolderId : 'root')}
          >
            {state.fileTarget ? '查看目录' : '返回我的文件'}
          </button>
        ) : null}
      </div>
    );
  }

  if (files.length === 0 && state.category && !hasFilter) {
    const en = state.locale === 'en-US';
    return (
      <div className="grid justify-items-center gap-3 py-24 text-center">
        <Icon name="tags" className="h-9 w-9 md-text-variant" />
        <p className="text-[15px] font-semibold md-text">
          {en ? 'This category is empty' : '这个分类还没有文件'}
        </p>
        <p className="text-[13px] md-text-variant">
          {en
            ? 'Add existing items or upload files here.'
            : '从网盘添加已有文件，或直接上传到此分类。'}
        </p>
        <button type="button" className="mp-tonal" onClick={() => triggerFilePicker()}>
          {en ? 'Upload files' : '上传文件'}
        </button>
      </div>
    );
  }
  if (files.length === 0) {
    return (
      <div
        className="flex flex-col items-center justify-center py-24 text-center"
        onClick={handleWorkspaceClick}
      >
        <div className="md-container mb-4 flex h-16 w-16 items-center justify-center rounded-3xl md-text-variant">
          <Icon name={hasFilter ? 'search' : 'folder-open'} className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">
          {hasFilter ? '没有匹配的文件' : '还没有文件'}
        </p>
        {hasFilter ? (
          <button
            type="button"
            id="reset-filter-btn"
            onClick={clearFilters}
            className="md-btn-tonal md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            清除筛选
          </button>
        ) : (
          <button
            type="button"
            id="upload-empty-btn"
            onClick={() => triggerFilePicker()}
            className="md-btn-filled md-ripple mt-5 flex items-center gap-1.5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            <Icon name="upload" className="h-3.5 w-3.5" />
            <span>上传文件</span>
          </button>
        )}
      </div>
    );
  }

  if (state.viewMode === 'grid') {
    const folders = files.filter((f) => f.type === 'folder');
    const regularFiles = files.filter((f) => f.type !== 'folder');
    const fileStart = folders.length;

    return (
      <div onClick={handleWorkspaceClick} aria-busy={state.loadingFiles}>
        {folders.length ? (
          <section className="mb-6">
            <div className="mb-3 text-[12px] font-semibold tracking-wide md-text-variant">
              文件夹
            </div>
            <div className="md-folders-grid">
              {folders.map((f, idx) => {
                const isSelected = state.selectedIds.has(f.id);
                const fv = getFolderVisual(f);
                const subCount = state.filePage?.child_counts[f.id];
                const cardStyle: CustomStyle = {
                  '--i': Math.min(idx, 10),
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
                    aria-label={`${f.name} 文件夹`}
                    style={cardStyle}
                    className={`md-block-card md-ripple ${animCls} group relative flex cursor-pointer items-center gap-3 pr-2 ${
                      isSelected ? 'selected' : ''
                    }`}
                    onClick={(e) => selection.click(e, f)}
                    onDoubleClick={(e) => handleCardDoubleClick(e, f)}
                    onContextMenu={(e) => handleContextMenu(e, f)}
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
                        {subCount !== undefined && <span className="shrink-0">{subCount} 项</span>}
                        <span className="truncate">{f.policy}</span>
                      </div>
                      <FileLocation file={f} />
                    </div>
                    <div className="flex shrink-0 items-center gap-1" data-no-open="true">
                      <input
                        type="checkbox"
                        data-select-id={f.id}
                        checked={isSelected}
                        aria-label={`选择 ${f.name}`}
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
                        aria-label="更多操作"
                        title="更多操作"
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
            <div className="mb-3 text-[12px] font-semibold tracking-wide md-text-variant">文件</div>
            <div className="md-files-grid">
              {regularFiles.map((f, idx) => {
                const meta = getFileMeta(f.type);
                const isSelected = state.selectedIds.has(f.id);
                const cardStyle: CustomStyle = {
                  '--i': Math.min(fileStart + idx, 10),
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
                    aria-label={`${f.name} ${meta.label}`}
                    style={cardStyle}
                    className={`md-block-card md-ripple ${animCls} group relative flex cursor-pointer flex-col overflow-hidden ${
                      isSelected ? 'selected' : ''
                    }`}
                    onClick={(e) => selection.click(e, f)}
                    onDoubleClick={(e) => handleCardDoubleClick(e, f)}
                    onContextMenu={(e) => handleContextMenu(e, f)}
                    onKeyDown={(e) => selection.keyDown(e, f, openItem)}
                  >
                    <div className="mb-2.5 flex items-center justify-between gap-2 px-1">
                      <div className="flex min-w-0 items-center gap-2">
                        <div
                          className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-lg ${meta.bg} ${meta.text}`}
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
                        <input
                          type="checkbox"
                          data-select-id={f.id}
                          checked={isSelected}
                          aria-label={`选择 ${f.name}`}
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
                          aria-label="更多操作"
                          title="更多操作"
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
                        className="md-sheet absolute bottom-2 right-2 hidden items-center gap-0.5 rounded-[10px] p-1 opacity-0 mp-hairline pointer-events-none transition-opacity duration-150 group-hover:pointer-events-auto group-focus-within:pointer-events-auto group-hover:opacity-100 group-focus-within:opacity-100 sm:flex"
                        data-no-open="true"
                      >
                        <button
                          type="button"
                          data-action="star"
                          data-id={f.id}
                          title={f.starred ? '取消星标' : '加星标'}
                          aria-label={f.starred ? `取消星标 ${f.name}` : `加星标 ${f.name}`}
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
                          title="预览"
                          aria-label={`预览 ${f.name}`}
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
                          title="分享"
                          aria-label={`分享 ${f.name}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            openShare(f);
                          }}
                          className="md-btn-text flex h-7 w-7 items-center justify-center rounded-[7px]"
                        >
                          <Icon name="share-2" className="h-3.5 w-3.5" />
                        </button>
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
                          className="md-btn-text flex h-7 w-7 items-center justify-center rounded-[7px]"
                        >
                          <Icon name="download" className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>

                    <div className="mt-2.5 flex items-center justify-between gap-2 px-1 text-[12px] md-text-variant">
                      <span className="tabular-nums truncate font-medium">
                        {f.size === 0 ? '0 B' : formatBytes(f.size)}
                      </span>
                      <span className="md-sheet shrink-0 rounded-[7px] px-2 py-0.5 text-[12px] font-medium md-text">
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
  const colDefs: Array<{ key: keyof typeof cols; label: string }> = [
    { key: 'policy', label: '存储节点' },
    { key: 'size', label: '大小' },
    { key: 'updated', label: '修改时间' },
    { key: 'hash', label: 'SHA-256' },
    { key: 'meta', label: '自定义属性' },
  ];

  return (
    <div onClick={handleWorkspaceClick} aria-busy={state.loadingFiles}>
      <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
        <span className="text-[12px] md-text-variant">显示列</span>
        <div className="mp-chip-strip">
          {colDefs.map((c) => (
            <button
              key={c.key}
              type="button"
              data-toggle-col={c.key}
              onClick={() => set('listCols', (prev) => ({ ...prev, [c.key]: !prev[c.key] }))}
              className={`md-chip md-ripple inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-[8px] px-2.5 text-[12px] font-medium ${
                cols[c.key] ? 'active' : ''
              }`}
            >
              {cols[c.key] ? <Icon name="check" className="h-3 w-3" /> : null}
              {c.label}
            </button>
          ))}
        </div>
      </div>
      <div
        className="overflow-x-auto md-container-low"
        style={{ borderRadius: 'var(--md-radius-card)' }}
      >
        <table className="w-full min-w-[640px] border-collapse text-left text-[13px]">
          <thead>
            <tr className="mp-hairline-b text-[12px] font-semibold md-text-variant">
              <th className="w-12 py-3.5 pl-4 pr-1 align-middle">
                <input
                  type="checkbox"
                  id="select-all-cb"
                  checked={allSelected}
                  aria-label="全选本页"
                  title="全选本页"
                  className="md-checkbox"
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
              </th>
              <th className="py-3.5 pr-3">名称</th>
              {cols.policy ? <th className="whitespace-nowrap py-3.5 pr-3">存储节点</th> : null}
              {cols.size ? (
                <th className="w-28 whitespace-nowrap py-3.5 pr-3 text-right">大小</th>
              ) : null}
              {cols.updated ? (
                <th className="w-40 whitespace-nowrap py-3.5 pr-3 text-right">修改时间</th>
              ) : null}
              {cols.hash ? (
                <th className="w-36 whitespace-nowrap py-3.5 pr-3 font-mono">SHA-256</th>
              ) : null}
              {cols.meta ? <th className="whitespace-nowrap py-3.5 pr-3">自定义属性</th> : null}
              <th className="w-40 whitespace-nowrap py-3.5 pr-4 text-right">操作</th>
            </tr>
          </thead>
          <tbody className="divide-y-[0.5px] divide-[var(--md-outline-variant)]">
            {files.map((f, idx) => {
              const meta = getFileMeta(f.type);
              const isSelected = state.selectedIds.has(f.id);
              const customMeta = f.customMeta || {};
              const rowStyle: CustomStyle = { '--i': Math.min(idx, 10) };
              return (
                <tr
                  key={f.id}
                  data-file-id={f.id}
                  {...dragFile(f)}
                  {...(f.type === 'folder' ? drop(f.id) : {})}
                  tabIndex={0}
                  aria-label={`${f.name} ${meta.label}`}
                  style={rowStyle}
                  className={`md-list-row ${animCls} group cursor-pointer ${isSelected ? 'selected' : ''}`}
                  onClick={(e) => selection.click(e, f)}
                  onDoubleClick={(e) => handleCardDoubleClick(e, f)}
                  onContextMenu={(e) => handleContextMenu(e, f)}
                  onKeyDown={(e) => selection.keyDown(e, f, openItem)}
                >
                  <td className="py-3 pl-4 pr-1 align-middle" data-no-open="true">
                    <input
                      type="checkbox"
                      data-select-id={f.id}
                      checked={isSelected}
                      aria-label={`选择 ${f.name}`}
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
                  </td>
                  <td className="py-3 pr-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <div
                        className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl ${meta.bg} ${meta.text}`}
                      >
                        <Icon name={meta.icon} className="h-4 w-4" />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <span className="min-w-0 max-w-[22rem] font-semibold md-text">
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
                          <div className="hidden shrink-0 items-center gap-1 sm:flex">
                            {f.tags.map((t) => (
                              <span
                                key={t}
                                className="md-container-high rounded-[6px] px-2 py-0.5 text-[12px] font-medium md-text"
                              >
                                {t}
                              </span>
                            ))}
                          </div>
                        </div>
                        <FileLocation file={f} />
                      </div>
                    </div>
                  </td>
                  {cols.policy ? (
                    <td className="whitespace-nowrap py-3 pr-3">
                      <span className="md-sheet inline-flex items-center whitespace-nowrap rounded-[7px] px-2.5 py-0.5 text-[12px] font-medium md-text">
                        {f.policy}
                      </span>
                    </td>
                  ) : null}
                  {cols.size ? (
                    <td className="tabular-nums whitespace-nowrap py-3 pr-3 text-right font-medium md-text-variant">
                      {f.type === 'folder' ? '—' : f.size === 0 ? '0 B' : formatBytes(f.size)}
                    </td>
                  ) : null}
                  {cols.updated ? (
                    <td className="tabular-nums whitespace-nowrap py-3 pr-3 text-right md-text-variant">
                      {f.updatedAt}
                    </td>
                  ) : null}
                  {cols.hash ? (
                    <td
                      className="whitespace-nowrap py-3 pr-3 font-mono text-[12px] md-text-variant"
                      title={f.hash && f.hash !== '—' ? f.hash : '待计算'}
                    >
                      {f.hash && f.hash !== '—' ? `${f.hash.slice(0, 12)}…` : '—'}
                    </td>
                  ) : null}
                  {cols.meta ? (
                    <td className="whitespace-nowrap py-3 pr-3">
                      {Object.entries(customMeta).length ? (
                        <>
                          {Object.entries(customMeta)
                            .slice(0, 2)
                            .map(([k, v], i) => (
                              <span key={k}>
                                {i > 0 ? ' ' : null}
                                <span className="md-sheet rounded-[6px] px-1.5 py-0.5 font-mono text-[12px] md-text-variant">
                                  {k}:{v}
                                </span>
                              </span>
                            ))}
                        </>
                      ) : (
                        <span className="text-[12px] md-text-variant">—</span>
                      )}
                    </td>
                  ) : null}
                  <td className="whitespace-nowrap py-3 pr-4 text-right" data-no-open="true">
                    <div className="inline-flex items-center justify-end gap-0.5">
                      <button
                        type="button"
                        data-action="star"
                        data-id={f.id}
                        title={f.starred ? '取消星标' : '加星标'}
                        aria-label={f.starred ? `取消星标 ${f.name}` : `加星标 ${f.name}`}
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
                      {f.type !== 'folder' ? (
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
                          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
                        >
                          <Icon name="download" className="h-4 w-4" />
                        </button>
                      ) : null}
                      <button
                        type="button"
                        data-action="share"
                        data-id={f.id}
                        title="创建分享"
                        aria-label={`创建分享 ${f.name}`}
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
                        title="更多操作"
                        aria-label="更多操作"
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
    </div>
  );
}
