import { Fragment, useEffect } from 'react';
import { Icon } from '../ui/Icon';
import { useApp, type AppState } from '../../lib/store';
import { messages } from '../../lib/i18n';
import { getCountLabel, getBreadcrumbPath } from '../../lib/select';
import { isFileSearch } from '../../lib/browse';
import { useFolderDrop } from '../files/BrowseItems';
import OfflineTaskDialog from '../../features/OfflineTaskDialog';

const SETTINGS_TABS: Array<{ id: AppState['settingsTab']; icon: string }> = [
  { id: 'account', icon: 'user-cog' },
  { id: 'notifications', icon: 'bell' },
  { id: 'policies', icon: 'database' },
  { id: 'appearance', icon: 'palette' },
];

export default function SheetHeader() {
  const { state, set, patch, openModal, goNav, turnFilePage, refreshFiles } = useApp();
  const drop = useFolderDrop();
  const { locale } = state;
  const { sort, tabs, topbar, sidebar } = messages[locale];
  const en = locale === 'en-US';
  const sortOpen = state.activePopover === 'sort';
  const offlineEnabled = state.features.offline_enabled;

  useEffect(() => {
    const close = () => {
      if (state.activePopover === 'sort') set('activePopover', null);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    document.addEventListener('click', close);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('click', close);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [state.activePopover, set]);

  const showSort = ['files', 'images', 'docs', 'media'].includes(state.nav);
  const isFiles = state.nav === 'files';
  const searching = isFiles && isFileSearch(state);
  const page = state.filePage;
  useEffect(() => {
    const bar = document.getElementById('breadcrumb-bar');
    if (bar) bar.scrollLeft = bar.scrollWidth;
  }, [page, state.nav, locale]);
  useEffect(() => {
    document
      .querySelector('#tag-filter-bar .active[data-settings-tab]')
      ?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [state.nav, state.settingsTab, locale]);
  const path = getBreadcrumbPath(state);
  const paged = page && (page.prev_cursor || page.next_cursor);
  const countLabel = showSort && !page ? '' : getCountLabel(state);
  const checkGlyph = state.sortDir === 'asc' ? '↑' : '↓';

  const builtInTags = new Map([
    ['全部', topbar.types.all],
    ['★ 星标', en ? '★ Starred' : '★ 星标'],
    ['图片', topbar.types.image],
    ['文档', topbar.types.doc],
    ['影音', en ? 'Media' : '影音'],
  ]);
  const dynamicTags = Array.from(
    new Set([state.activeTag, ...(page?.tags ?? []), ...state.files.flatMap((f) => f.tags)]),
  )
    .filter((t) => !builtInTags.has(t))
    .sort((a, b) => a.localeCompare(b, locale));
  const quickFilters = [...builtInTags.keys(), ...dynamicTags];

  const docTabs: Array<{ id: AppState['docFilter']; label: string }> = [
    { id: 'all', label: en ? 'All documents' : '全部文档' },
    { id: 'pdf', label: 'PDF' },
    { id: 'doc', label: en ? 'Sheets and documents' : '表格与文档' },
    { id: 'code', label: en ? 'Code and config' : '代码与配置' },
  ];

  const mediaTabs: Array<{ id: AppState['mediaFilter']; label: string }> = [
    { id: 'all', label: en ? 'All media' : '全部影音' },
    { id: 'video', label: en ? 'Video' : '视频' },
    { id: 'audio', label: en ? 'Audio' : '音频' },
  ];

  const shareTabs: Array<{ id: AppState['shareFilter']; label: string }> = [
    { id: 'all', label: en ? 'All links' : '全部外链' },
    { id: 'private', label: en ? 'Access code required' : '提取码保护' },
    { id: 'public', label: en ? 'No access code' : '无提取码' },
  ];

  const jobs = state.backendJobs;
  const cntAll = jobs.length;
  const cntAct = jobs.filter(
    (j) => j.status === 'queued' || j.status === 'running' || j.status === 'paused',
  ).length;
  const cntDone = jobs.filter((j) => j.status === 'succeeded').length;
  const cntFail = jobs.filter((j) => j.status === 'failed' || j.status === 'canceled').length;

  const taskTabs: Array<{ id: AppState['taskFilter']; label: string; count: number }> = [
    { id: 'all', label: en ? 'All tasks' : '全部任务', count: cntAll },
    { id: 'active', label: en ? 'In progress' : '未完成', count: cntAct },
    { id: 'completed', label: en ? 'Completed' : '已完成', count: cntDone },
    { id: 'failed', label: en ? 'Failed / Canceled' : '失败 / 已取消', count: cntFail },
  ];

  const handleSortPick = (field: AppState['sortBy']) => {
    const nextDir: AppState['sortDir'] =
      state.sortBy === field
        ? state.sortDir === 'asc'
          ? 'desc'
          : 'asc'
        : field === 'name'
          ? 'asc'
          : 'desc';
    patch({ sortBy: field, sortDir: nextDir, activePopover: null });
  };

  const hasFilterStrip =
    state.nav === 'files' ||
    state.nav === 'docs' ||
    state.nav === 'media' ||
    state.nav === 'shares' ||
    state.nav === 'settings';

  return (
    <div className="shrink-0 px-3.5 pt-3.5 pb-2.5 sm:px-5 sm:pt-5 sm:pb-3">
      <div className="flex min-h-[36px] flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 max-w-full items-center gap-1.5">
          <div
            id="breadcrumb-bar"
            className="no-scrollbar flex min-w-0 items-center gap-1 overflow-x-auto whitespace-nowrap"
          >
            {path.map((seg, idx) => {
              const isLast = idx === path.length - 1;
              return (
                <Fragment key={`${seg.id}-${idx}`}>
                  {idx > 0 ? (
                    <Icon name="chevron-right" className="h-4 w-4 shrink-0 md-text-variant" />
                  ) : null}
                  {isLast ? (
                    <span
                      title={seg.name}
                      className="max-w-[55vw] shrink-0 truncate text-[20px] font-semibold tracking-tight md-text"
                    >
                      {seg.name}
                    </span>
                  ) : (
                    <button
                      type="button"
                      data-crumb={seg.id}
                      {...drop(seg.id)}
                      title={seg.name}
                      className="md-btn-text md-ripple max-w-36 shrink-0 truncate rounded-[9px] px-2 py-2 text-[13px] font-medium"
                      onClick={() =>
                        patch({
                          nav: 'files',
                          overlay: null,
                          currentFolderId: seg.id,
                          selectedIds: new Set<string>(),
                        })
                      }
                    >
                      {seg.name}
                    </button>
                  )}
                </Fragment>
              );
            })}
          </div>
        </div>
        <div className="ml-auto flex flex-wrap items-center justify-end gap-1 sm:gap-1.5">
          {paged && (
            <button
              type="button"
              aria-label={en ? 'Previous page' : '上一页'}
              title={en ? 'Previous page' : '上一页'}
              disabled={state.loadingFiles || !page.prev_cursor}
              className="md-btn-text grid h-8 w-8 place-items-center rounded-lg disabled:opacity-40"
              onClick={() => page.prev_cursor && void turnFilePage(page.prev_cursor)}
            >
              <Icon name="chevron-left" className="h-4 w-4" />
            </button>
          )}
          <span
            id="item-count-label"
            aria-live="polite"
            className="tabular-nums text-[12px] font-medium md-text-variant"
          >
            {countLabel}
          </span>
          {paged && (
            <button
              type="button"
              aria-label={en ? 'Next page' : '下一页'}
              title={en ? 'Next page' : '下一页'}
              disabled={state.loadingFiles || !page.next_cursor}
              className="md-btn-text grid h-8 w-8 place-items-center rounded-lg disabled:opacity-40"
              onClick={() => page.next_cursor && void turnFilePage(page.next_cursor)}
            >
              <Icon name="chevron-right" className="h-4 w-4" />
            </button>
          )}
          {isFiles ? (
            <button
              id="mobile-view-toggle-btn"
              type="button"
              className="md-container md-text md-ripple md-btn-organic-sq flex h-9 w-9 items-center justify-center sm:hidden"
              aria-label={state.viewMode === 'grid' ? topbar.list : topbar.grid}
              title={topbar.view}
              onClick={() => set('viewMode', state.viewMode === 'grid' ? 'list' : 'grid')}
            >
              <Icon name={state.viewMode === 'grid' ? 'list' : 'layout-grid'} className="h-4 w-4" />
            </button>
          ) : null}
          <div id="sort-wrapper" className={`relative${showSort ? '' : ' hidden'}`}>
            <button
              id="sort-btn"
              aria-expanded={sortOpen}
              type="button"
              className="md-container md-text md-ripple flex h-9 items-center gap-1.5 rounded-[10px] px-2 sm:px-3 text-[12px] font-semibold leading-none"
              aria-haspopup="listbox"
              onClick={(e) => {
                e.stopPropagation();
                set('activePopover', state.activePopover === 'sort' ? null : 'sort');
              }}
            >
              <Icon name="arrow-up-down" className="hidden h-3.5 w-3.5 sm:block" />
              <span id="sort-label">{`${sort[state.sortBy]} ${checkGlyph}`}</span>
              <Icon
                name="chevron-down"
                className={`md-chevron h-3.5 w-3.5 md-text-variant${sortOpen ? ' rotated' : ''}`}
              />
            </button>
            <div
              id="sort-menu"
              className={`md-dropdown-menu absolute right-0 top-11 z-40 w-44 rounded-[14px] p-1.5${sortOpen ? ' open' : ''}`}
              onClick={(e) => e.stopPropagation()}
            >
              <button
                data-sort="name"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center justify-between rounded-[9px] px-3 py-2 text-[13px]"
                onClick={() => handleSortPick('name')}
              >
                <span>{en ? 'By name' : '按名称'}</span>
                <span
                  data-sort-check="name"
                  className="text-xs font-semibold"
                  style={{ color: 'var(--md-primary)' }}
                >
                  {state.sortBy === 'name' ? checkGlyph : ''}
                </span>
              </button>
              <button
                data-sort="updatedAt"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center justify-between rounded-[9px] px-3 py-2 text-[13px]"
                onClick={() => handleSortPick('updatedAt')}
              >
                <span>{en ? 'By date modified' : '按修改时间'}</span>
                <span
                  data-sort-check="updatedAt"
                  className="text-xs font-semibold"
                  style={{ color: 'var(--md-primary)' }}
                >
                  {state.sortBy === 'updatedAt' ? checkGlyph : ''}
                </span>
              </button>
              <button
                data-sort="size"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center justify-between rounded-[9px] px-3 py-2 text-[13px]"
                onClick={() => handleSortPick('size')}
              >
                <span>{en ? 'By size' : '按文件大小'}</span>
                <span
                  data-sort-check="size"
                  className="text-xs font-semibold"
                  style={{ color: 'var(--md-primary)' }}
                >
                  {state.sortBy === 'size' ? checkGlyph : ''}
                </span>
              </button>
            </div>
          </div>
        </div>
      </div>

      {/* Subpage Filter / Tab Bar — single-line horizontal chip strip (R2) */}
      <div id="sub-toolbar" className="mt-3 flex min-w-0 flex-col gap-2">
        {hasFilterStrip ? (
          <div id="tag-filter-bar" className="mp-chip-strip py-0.5">
            {searching &&
              (['all', 'folder'] as const).map((scope) => {
                const active = scope === (state.fileScope ?? 'all');
                return (
                  <button
                    key={scope}
                    type="button"
                    data-file-scope={scope}
                    aria-pressed={active}
                    className={`md-chip flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-[10px] px-3 text-[12px] font-medium${active ? ' active' : ''}`}
                    onClick={() => set('fileScope', scope)}
                  >
                    {scope === 'all'
                      ? en
                        ? 'All files'
                        : '全盘'
                      : en
                        ? 'This folder'
                        : '当前目录'}
                  </button>
                );
              })}
            {searching && (
              <span
                className="mx-1 h-4 w-[0.5px] shrink-0 bg-[var(--md-outline-variant)]"
                aria-hidden="true"
              />
            )}
            {state.nav === 'files'
              ? quickFilters.map((tag) => {
                  const active = state.activeTag === tag;
                  return (
                    <button
                      key={tag}
                      type="button"
                      data-tag-filter={tag}
                      aria-pressed={active}
                      className={`md-chip md-ripple flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-[10px] px-3 text-[12px] font-medium${
                        active ? ' active' : ''
                      }`}
                      onClick={() => set('activeTag', tag)}
                    >
                      {active ? <Icon name="check" className="h-3.5 w-3.5" /> : null}
                      {builtInTags.get(tag) ?? tag}
                    </button>
                  );
                })
              : null}
            {state.nav === 'files' ? (
              <>
                <span
                  className="mx-1 h-4 w-[0.5px] shrink-0"
                  style={{ backgroundColor: 'var(--md-outline-variant)' }}
                  aria-hidden="true"
                />
                <button
                  type="button"
                  data-category-nav="images"
                  className="md-chip md-ripple flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-[10px] px-3 text-[12px] font-medium"
                  onClick={() => goNav('images')}
                >
                  <Icon name="image" className="h-3.5 w-3.5" />
                  {en ? 'Photos' : '图片相册'}
                </button>
                <button
                  type="button"
                  data-category-nav="docs"
                  className="md-chip md-ripple flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-[10px] px-3 text-[12px] font-medium"
                  onClick={() => goNav('docs')}
                >
                  <Icon name="file-text" className="h-3.5 w-3.5" />
                  {en ? 'Document library' : '文档中心'}
                </button>
                <button
                  type="button"
                  data-category-nav="media"
                  className="md-chip md-ripple flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-[10px] px-3 text-[12px] font-medium"
                  onClick={() => goNav('media')}
                >
                  <Icon name="film" className="h-3.5 w-3.5" />
                  {en ? 'Media' : '影音'}
                </button>
              </>
            ) : null}
            {state.nav === 'docs'
              ? docTabs.map((t) => {
                  const active = state.docFilter === t.id;
                  return (
                    <button
                      key={t.id}
                      type="button"
                      data-doc-filter={t.id}
                      aria-pressed={active}
                      className={`md-chip md-ripple flex h-8 items-center gap-1.5 rounded-lg px-3 text-[12px] font-medium${
                        active ? ' active' : ''
                      }`}
                      onClick={() => set('docFilter', t.id)}
                    >
                      {active ? <Icon name="check" className="h-3.5 w-3.5" /> : null}
                      {t.label}
                    </button>
                  );
                })
              : null}
            {state.nav === 'media'
              ? mediaTabs.map((t) => {
                  const active = state.mediaFilter === t.id;
                  return (
                    <button
                      key={t.id}
                      type="button"
                      data-media-filter={t.id}
                      aria-pressed={active}
                      className={`md-chip md-ripple flex h-8 items-center gap-1.5 rounded-lg px-3 text-[12px] font-medium${
                        active ? ' active' : ''
                      }`}
                      onClick={() => set('mediaFilter', t.id)}
                    >
                      {active ? <Icon name="check" className="h-3.5 w-3.5" /> : null}
                      {t.label}
                    </button>
                  );
                })
              : null}
            {state.nav === 'shares'
              ? shareTabs.map((t) => {
                  const active = state.shareFilter === t.id;
                  return (
                    <button
                      key={t.id}
                      type="button"
                      data-share-filter={t.id}
                      aria-pressed={active}
                      className={`md-chip md-ripple flex h-8 items-center gap-1.5 rounded-lg px-3 text-[12px] font-medium${
                        active ? ' active' : ''
                      }`}
                      onClick={() => set('shareFilter', t.id)}
                    >
                      {active ? <Icon name="check" className="h-3.5 w-3.5" /> : null}
                      {t.label}
                    </button>
                  );
                })
              : null}
            {state.nav === 'settings'
              ? SETTINGS_TABS.map((tb) => {
                  const active = state.settingsTab === tb.id;
                  return (
                    <button
                      key={tb.id}
                      type="button"
                      data-settings-tab={tb.id}
                      aria-pressed={active}
                      className={`md-chip md-ripple flex h-9 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-medium leading-none${
                        active ? ' active' : ''
                      }`}
                      onClick={() => set('settingsTab', tb.id)}
                    >
                      <Icon name={tb.icon} className="h-3.5 w-3.5" />
                      {tabs[tb.id]}
                    </button>
                  );
                })
              : null}
          </div>
        ) : null}
        {showSort && state.files.length > 0 && state.filesError && (
          <div
            role="alert"
            className="mp-status-error flex items-center justify-between gap-2 rounded-[10px] px-3 py-2 text-[12px]"
          >
            <span className="min-w-0 break-words">{state.filesError}</span>
            <button
              type="button"
              onClick={() => void refreshFiles()}
              className="shrink-0 font-semibold underline"
            >
              {en ? 'Refresh page' : '刷新本页'}
            </button>
          </div>
        )}
        {state.nav === 'tasks' ? (
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="md-container no-scrollbar inline-flex max-w-full items-center gap-1 overflow-x-auto rounded-[12px] p-1">
              {taskTabs.map((tb) => {
                const act = state.taskFilter === tb.id;
                return (
                  <button
                    key={tb.id}
                    type="button"
                    data-task-filter={tb.id}
                    aria-pressed={act}
                    className={`md-ripple flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-[9px] px-3 text-[12px] font-semibold ${
                      act
                        ? 'bg-[var(--md-secondary-container)] text-[var(--md-on-secondary-container)] shadow-sm'
                        : 'md-text-variant hover:text-[var(--md-on-surface)]'
                    }`}
                    onClick={() => set('taskFilter', tb.id)}
                  >
                    <span>{tb.label}</span>
                    <span
                      className={`tabular-nums rounded-[6px] px-1.5 py-0.5 text-[12px] ${
                        act
                          ? 'bg-[var(--md-primary-container)] text-[var(--md-on-primary-container)]'
                          : 'bg-black/5 dark:bg-white/10'
                      }`}
                    >
                      {tb.count}
                    </span>
                  </button>
                );
              })}
            </div>
            {offlineEnabled ? (
              <button
                type="button"
                id="inline-new-task-btn"
                className="md-btn-filled md-ripple flex h-9 shrink-0 items-center gap-1.5 rounded-[10px] px-3.5 text-[12px] font-semibold leading-none"
                onClick={() => openModal(<OfflineTaskDialog />)}
              >
                <Icon name="plus" className="h-4 w-4" />
                {sidebar.offline}
              </button>
            ) : null}
          </div>
        ) : null}
      </div>
    </div>
  );
}
