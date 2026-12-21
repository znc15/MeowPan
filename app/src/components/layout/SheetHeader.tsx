import { CategoryPicker, PickCategoryItems } from '../../features/Categories';
import { Fragment, useEffect } from 'react';
import { Icon } from '../ui/Icon';
import { useApp, type AppState } from '../../lib/store';
import { pickLocale } from '../../lib/appearance';
import { messages } from '../../lib/i18n';
import {
  clearedFileFilters,
  getAdvancedFilters,
  getBreadcrumbPath,
  getCountLabel,
  getFileScope,
} from '../../lib/select';
import { isFileSearch } from '../../lib/browse';
import { useFolderDrop } from '../files/BrowseItems';
import { OfflineTaskDialog } from '../../features/LazyWorkspaceDialogs';

type UnifiedSettingsTab =
  | 'account'
  | 'security'
  | 'files'
  | 'sharing'
  | 'policies'
  | 'notifications'
  | 'appearance'
  | 'events';

const SETTINGS_TABS: Array<{ id: UnifiedSettingsTab; icon: string }> = [
  { id: 'account', icon: 'user-round' },
  { id: 'security', icon: 'shield-check' },
  { id: 'files', icon: 'folder' },
  { id: 'sharing', icon: 'share-2' },
  { id: 'policies', icon: 'database' },
  { id: 'notifications', icon: 'bell' },
  { id: 'appearance', icon: 'palette' },
  { id: 'events', icon: 'activity' },
];

function resolveSettingsTab(state: AppState): UnifiedSettingsTab {
  if (state.nav === 'profile') {
    if (state.profileTab === 'security') return 'security';
    if (state.profileTab === 'dav' || state.profileTab === 'tokens') return 'files';
    if (state.profileTab === 'events') return 'events';
    return 'account';
  }
  if (state.settingsTab === 'account') {
    if (state.profileTab === 'security') return 'security';
    if (state.profileTab === 'events') return 'events';
  }
  return state.settingsTab;
}

export default function SheetHeader() {
  const { state, set, patch, goNav, openModal, refreshFiles, shareList, trashList } = useApp();
  const drop = useFolderDrop();
  const { locale } = state;
  const { sort, tabs, topbar, sidebar } = pickLocale(locale, messages);
  const en = locale !== 'zh-CN' && locale !== 'zh-TW';
  const sortOpen = state.activePopover === 'sort';
  const offlineEnabled = state.features.offline_enabled;
  const isSettingsNav = state.nav === 'settings' || state.nav === 'profile';
  const activeSettingsTab = resolveSettingsTab(state);

  const settingsTabLabel = (id: UnifiedSettingsTab): string => {
    if (id === 'security') return en ? 'Security' : '安全与会话';
    if (id === 'events') return en ? 'Activity' : '操作动态';
    if (id === 'account') return en ? 'Account' : '账户资料';
    return tabs[id];
  };

  const pickSettingsTab = (id: UnifiedSettingsTab) => {
    if (state.nav === 'profile') goNav('settings');
    if (id === 'security') patch({ settingsTab: 'account', profileTab: 'security' });
    else if (id === 'events') patch({ settingsTab: 'account', profileTab: 'events' });
    else patch({ settingsTab: id, profileTab: 'overview' });
    document.getElementById('content-scroll')?.scrollTo(0, 0);
  };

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
  const searching =
    isFiles && !state.category && (isFileSearch(state) || state.activeTag !== '全部');
  const scope = getFileScope(state);
  const filters = showSort ? getAdvancedFilters(state) : [];
  const page = state.filePage;
  useEffect(() => {
    if (searching) document.getElementById('tag-filter-bar')?.scrollTo(0, 0);
  }, [searching]);
  useEffect(() => {
    const bar = document.getElementById('breadcrumb-bar');
    if (bar) bar.scrollLeft = bar.scrollWidth;
  }, [page, state.nav, locale]);
  useEffect(() => {
    document
      .querySelector('#tag-filter-bar .active[data-settings-tab]')
      ?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [state.nav, activeSettingsTab, locale]);
  const path = getBreadcrumbPath(state);
  const nestedResults = path.length > 2 && path.at(-1)?.id === 'search';
  const countLabel =
    showSort && !page
      ? ''
      : getCountLabel(
          state,
          state.nav === 'shares' ? shareList.data?.total : trashList.data?.total,
        );
  const checkGlyph = state.sortDir === 'asc' ? '↑' : '↓';

  const builtInTags = new Map([
    ['全部', topbar.types.all],
    ['★ 星标', en ? '★ Starred' : '★ 星标'],
    ['图片', topbar.types.image],
    ['文档', topbar.types.doc],
    ['影音', en ? 'Media' : '影音'],
  ]);
  const { activeTag } = state;
  const selectedTag = typeof activeTag === 'object' ? activeTag.tag : null;
  const dynamicTags = new Set([...(page?.tags ?? []), ...state.files.flatMap((f) => f.tags)]);
  if (selectedTag !== null) dynamicTags.delete(selectedTag);
  const quickFilters: AppState['activeTag'][] = [
    ...(typeof activeTag === 'object' ? [activeTag] : []),
    '全部',
    '★ 星标',
    ...(typeof activeTag === 'string' && ['图片', '文档', '影音'].includes(activeTag)
      ? [activeTag]
      : []),
    ...Array.from(dynamicTags)
      .sort((a, b) => a.localeCompare(b, locale))
      .map((tag) => ({ tag })),
  ];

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
    state.nav === 'files' || state.nav === 'docs' || state.nav === 'media' || isSettingsNav;

  return (
    <div className="shrink-0 px-3.5 pt-3.5 pb-2.5 sm:px-5 sm:pt-5 sm:pb-3">
      <div className="flex min-h-[36px] flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 max-w-full items-center gap-1.5">
          {showSort && (
            <button
              type="button"
              className="md-btn-text flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] lg:hidden"
              aria-label={en ? 'Categories' : '分类'}
              onClick={() => openModal(<CategoryPicker />)}
            >
              <Icon name="layers" className="h-5 w-5" />
            </button>
          )}
          <div
            id="breadcrumb-bar"
            className="no-scrollbar flex min-w-0 items-center gap-1 overflow-x-auto whitespace-nowrap"
          >
            {path.map((seg, idx) => {
              const isLast = idx === path.length - 1;
              const compactRoot = nestedResults && idx === 0;
              const hideAncestor = nestedResults && idx > 0 && idx < path.length - 2;
              return (
                <Fragment key={`${seg.id}-${idx}`}>
                  {idx > 0 ? (
                    <Icon
                      name="chevron-right"
                      className={`h-4 w-4 shrink-0 md-text-variant${hideAncestor ? ' max-sm:hidden' : ''}`}
                    />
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
                      aria-label={seg.name}
                      className={`md-btn-text md-ripple max-w-36 truncate rounded-[9px] px-2 py-2 text-[13px] font-medium ${
                        nestedResults && !compactRoot ? 'min-w-0 sm:shrink-0' : 'shrink-0'
                      }${hideAncestor ? ' max-sm:hidden' : ''}`}
                      onClick={() =>
                        patch({
                          nav: 'files',
                          overlay: null,
                          currentFolderId: seg.id,
                          selectedIds: new Set<string>(),
                        })
                      }
                    >
                      {compactRoot ? (
                        <>
                          <Icon name="hard-drive" className="h-4 w-4 sm:hidden" />
                          <span className="hidden sm:inline">{seg.name}</span>
                        </>
                      ) : (
                        seg.name
                      )}
                    </button>
                  )}
                </Fragment>
              );
            })}
          </div>
        </div>
        <div className="ml-auto flex flex-wrap items-center justify-end gap-1 sm:gap-1.5">
          {state.category && isFiles && (
            <button
              id="add-category-items"
              type="button"
              className="md-btn-tonal inline-flex h-9 items-center gap-1.5 rounded-[10px] px-3 text-xs font-semibold"
              onClick={() => openModal(<PickCategoryItems category={state.category!} />)}
            >
              <Icon name="plus" className="h-4 w-4" />
              {en ? 'Add items' : '添加到分类'}
            </button>
          )}
          <span
            id="item-count-label"
            aria-live="polite"
            className={`tabular-nums text-[12px] font-medium md-text-variant ${state.nav === 'tasks' ? 'hidden sm:inline' : ''}`}
          >
            {countLabel}
          </span>
          {state.nav === 'tasks' && offlineEnabled && (
            <button
              type="button"
              id="inline-new-task-btn"
              className="md-btn-filled md-ripple ml-2 flex h-9 shrink-0 items-center gap-1.5 rounded-[10px] px-3.5 text-[12px] font-semibold leading-none"
              onClick={() => openModal(<OfflineTaskDialog />)}
            >
              <Icon name="plus" className="h-4 w-4" />
              {sidebar.offline}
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
      <div id="sub-toolbar" className="mt-3 flex min-w-0 flex-col gap-2 empty:hidden">
        {hasFilterStrip ? (
          <div
            id="tag-filter-bar"
            className={isSettingsNav ? 'mp-settings-tabs py-0.5' : 'mp-chip-strip py-0.5'}
          >
            {searching && (
              <div
                role="group"
                aria-label={topbar.scope}
                className="md-container mr-1 flex gap-0.5 rounded-[10px] p-0.5"
              >
                {(['all', 'folder', 'tree'] as const).map((value) => (
                  <button
                    key={value}
                    type="button"
                    data-file-scope={value}
                    aria-pressed={scope === value}
                    className={`h-8 rounded-lg px-2 text-[12px] font-medium sm:px-3${
                      scope === value
                        ? ' bg-[var(--md-secondary-container)] font-semibold text-[var(--md-on-secondary-container)]'
                        : ' md-text-variant hover:text-[var(--md-on-surface)]'
                    }`}
                    onClick={() => set('fileScope', value)}
                  >
                    {topbar.scopes[value]}
                  </button>
                ))}
              </div>
            )}
            {state.nav === 'files'
              ? quickFilters.map((item) => {
                  const custom = typeof item === 'object';
                  const value = custom ? item.tag : item;
                  const active = custom ? selectedTag === value : activeTag === value;
                  return (
                    <button
                      key={custom ? 'tag:' + value : 'quick:' + value}
                      type="button"
                      data-tag-filter={value}
                      data-custom-tag={custom || undefined}
                      aria-label={custom ? (en ? 'Tag: ' : '标签：') + value : undefined}
                      aria-pressed={active}
                      className={`md-chip md-ripple flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-[10px] px-3 text-[12px] font-medium${
                        active ? ' active' : ''
                      }`}
                      onClick={() => set('activeTag', item)}
                    >
                      {custom ? (
                        <Icon name="tag" className="h-3.5 w-3.5" />
                      ) : active ? (
                        <Icon name="check" className="h-3.5 w-3.5" />
                      ) : null}
                      {custom ? value : builtInTags.get(value)}
                    </button>
                  );
                })
              : null}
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
                      onClick={() => patch({ docFilter: t.id, advType: 'all' })}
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
            {isSettingsNav
              ? SETTINGS_TABS.map((tb) => {
                  const active = activeSettingsTab === tb.id;
                  return (
                    <button
                      key={tb.id}
                      type="button"
                      data-settings-tab={tb.id}
                      aria-pressed={active}
                      className={`md-chip md-ripple flex h-9 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-medium leading-none${
                        active ? ' active' : ''
                      }`}
                      onClick={() => pickSettingsTab(tb.id)}
                    >
                      <Icon name={tb.icon} className="h-3.5 w-3.5 shrink-0" />
                      {settingsTabLabel(tb.id)}
                    </button>
                  );
                })
              : null}
          </div>
        ) : null}
        {filters.length > 0 && (
          <div
            id="active-file-filters"
            role="group"
            aria-label={topbar.filters}
            className="mp-scroll flex max-h-[min(30dvh,8rem)] min-w-0 flex-wrap items-center gap-1.5 overflow-y-auto py-0.5"
          >
            {filters.map(({ key, label, clear }) => (
              <button
                key={key}
                type="button"
                data-clear-filter={key}
                title={topbar.removeFilter(label)}
                aria-label={topbar.removeFilter(label)}
                className="md-chip active flex min-h-8 max-w-full items-center gap-2 px-2.5 py-1 text-left text-[12px]"
                onClick={() => patch(clear)}
              >
                <span className={key === 'modified' ? 'text-balance' : 'truncate'}>{label}</span>
                <Icon name="x" className="h-3.5 w-3.5 shrink-0" />
              </button>
            ))}
            {state.files.length > 0 && (
              <button
                type="button"
                id="clear-file-filters"
                className="md-btn-text h-8 shrink-0 rounded-lg px-2 text-[12px] font-semibold"
                onClick={() => patch(clearedFileFilters(state))}
              >
                {topbar.clearFilters}
              </button>
            )}
          </div>
        )}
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
      </div>
    </div>
  );
}
