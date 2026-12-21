import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ChangeEvent,
} from 'react';
import { createPortal } from 'react-dom';
import { Categories } from '../../features/Categories';
import { Icon } from '../ui/Icon';
import { useApp } from '../../lib/store';
import { isNonChineseLocale, pickLocale } from '../../lib/appearance';
import { emptyFileFilters } from '../../lib/browse';
import {
  NewFolderDialog,
  NewMarkdownDialog,
  OfflineTaskDialog,
} from '../../features/LazyWorkspaceDialogs';
import { DefaultShareLinks } from '../../features/SharedInbox';
import { formatCapacityGB, messages } from '../../lib/i18n';
import { prefetchProps } from '../../lib/prefetch';
import { workspaceLoaders } from '../../lib/routeLoaders';
import { DialogSkeleton } from '../ui/Skeleton';

const SpaceReport = lazy(workspaceLoaders.spaceReport);

export default function Sidebar({ startUploads }: { startUploads: (files: File[]) => void }) {
  const { state, set, patch, toast, goNav, openModal } = useApp();
  const { locale } = state;
  const t = pickLocale(locale, messages);
  const side = t.sidebar;
  const newMenuOpen = state.activePopover === 'new-action';
  const fileInputRef = useRef<HTMLInputElement>(null);
  const newBtnRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const [menuPos, setMenuPos] = useState<{ top: number; left: number }>({ top: 120, left: 16 });

  const updateMenuPosition = useCallback(() => {
    const btn = newBtnRef.current;
    if (!btn) return;
    const rect = btn.getBoundingClientRect();
    const menuWidth = 256;
    const menuHeight = menuRef.current?.offsetHeight || 290;
    const pad = 12;
    let left = state.railMode ? rect.right + 10 : rect.left;
    let top = state.railMode ? rect.top : rect.bottom + 8;
    if (left + menuWidth > window.innerWidth - pad) {
      left = Math.max(pad, window.innerWidth - menuWidth - pad);
    }
    if (top + menuHeight > window.innerHeight - pad) {
      top = Math.max(pad, window.innerHeight - menuHeight - pad);
    }
    setMenuPos({ top: Math.round(top), left: Math.round(Math.max(pad, left)) });
  }, [state.railMode]);

  useLayoutEffect(() => {
    if (!newMenuOpen) return;
    updateMenuPosition();
    const onViewport = () => updateMenuPosition();
    window.addEventListener('resize', onViewport);
    window.addEventListener('scroll', onViewport, true);
    return () => {
      window.removeEventListener('resize', onViewport);
      window.removeEventListener('scroll', onViewport, true);
    };
  }, [newMenuOpen, updateMenuPosition]);

  useEffect(() => {
    const close = () => {
      if (state.activePopover === 'new-action') set('activePopover', null);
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

  const offlineEnabled = state.features.offline_enabled;
  const billingEnabled = state.features.billing_enabled;

  const badgeShares = state.shareCount ?? '—';
  const badgeTasks = state.jobCounts.all;
  const badgeTrash = state.trashCount ?? '—';

  const hasLimit = state.quotaLimitBytes > 0;
  const usedGB = state.quotaUsedBytes / 1e9;
  const limitGB = state.quotaLimitBytes / 1e9;
  const pct = hasLimit ? Math.min(100, (usedGB / limitGB) * 100) : 0;

  const handleUploadFiles = (event: ChangeEvent<HTMLInputElement>) => {
    const arr = Array.from(event.target.files ?? []);
    event.target.value = '';
    if (arr.length === 0) return;
    startUploads(arr);
  };

  return (
    <aside
      id="sidebar"
      className={`md-shell hidden lg:flex lg:static lg:translate-x-0 lg:w-[256px] shrink-0 flex-col px-3 pb-4${
        state.railMode ? ' rail-mode' : ''
      }`}
    >
      {/* Brand Header + Rail Toggle (64px height optically aligned with top bar) */}
      <div className="flex h-16 shrink-0 items-center justify-between px-1">
        <button
          id="brand-home-btn"
          aria-label={state.brand}
          type="button"
          className="md-ctrl flex min-w-0 items-center gap-2.5 text-left"
          onClick={() =>
            patch({
              nav: 'files',
              overlay: null,
              currentFolderId: 'root',
              ...emptyFileFilters,
              selectedIds: new Set(),
            })
          }
        >
          <div
            className="md-ctrl flex h-10 w-10 shrink-0 items-center justify-center"
            style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
          >
            <Icon name="cloud" className="h-5 w-5" />
          </div>
          <div className="rail-hide min-w-0">
            <div className="truncate text-[15px] font-semibold leading-none tracking-tight md-text">
              {state.brand}
            </div>
            <div className="mt-1 truncate text-[12px] leading-none md-text-variant">
              {state.siteSubtitle || t.home.product}
            </div>
          </div>
        </button>
        <button
          id="rail-toggle-btn"
          type="button"
          className="md-btn-text md-ripple md-ctrl-sm hidden h-9 w-9 items-center justify-center lg:flex"
          aria-label={state.railMode ? side.expand : side.collapse}
          aria-expanded={!state.railMode}
          title={state.railMode ? side.expand : side.collapse}
          onClick={() => {
            const next = !state.railMode;
            set('railMode', next);
            toast(next ? side.collapsed : side.expanded);
          }}
        >
          <Icon
            name={state.railMode ? 'panel-left-open' : 'panel-left-close'}
            className="h-4 w-4"
          />
        </button>
      </div>

      {/* Rounded-Rect Extended FAB */}
      <div className="relative mb-3 px-0.5">
        <button
          ref={newBtnRef}
          id="new-action-btn"
          type="button"
          className="md-fab md-ripple flex h-11 w-full items-center justify-center gap-2 px-4 text-[13px] font-semibold leading-none"
          title={t.topbar.create}
          aria-label={t.topbar.create}
          aria-controls="new-action-menu"
          aria-expanded={newMenuOpen}
          onClick={(e) => {
            e.stopPropagation();
            set('activePopover', state.activePopover === 'new-action' ? null : 'new-action');
          }}
        >
          <Icon name="plus" className="h-[18px] w-[18px] shrink-0" />
          <span className="rail-hide whitespace-nowrap">{t.topbar.create}</span>
        </button>
        {createPortal(
          <div
            ref={menuRef}
            id="new-action-menu"
            role="menu"
            aria-hidden={!newMenuOpen}
            className={`md-dropdown-menu mp-hairline fixed z-[120] w-64 rounded-[16px] p-1.5 transition-[opacity,transform,visibility] duration-[250ms] ease-out${newMenuOpen ? ' open' : ''}`}
            style={{
              top: menuPos.top,
              left: menuPos.left,
              transformOrigin: state.railMode ? 'top left' : 'top center',
            }}
            onClick={(e) => e.stopPropagation()}
          >
            <button
              id="menu-upload-file"
              type="button"
              role="menuitem"
              className="md-btn-text md-ripple flex w-full items-center gap-3 rounded-[10px] px-3 py-2.5 text-left text-[13px]"
              onClick={() => {
                set('activePopover', null);
                fileInputRef.current?.click();
              }}
            >
              <div
                className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px]"
                style={{
                  backgroundColor: 'var(--md-primary-container)',
                  color: 'var(--md-on-primary-container)',
                }}
              >
                <Icon name="upload" className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="font-semibold leading-tight md-text">{side.upload}</div>
                <div className="mt-0.5 text-[12px] leading-tight md-text-variant">
                  {side.uploadHere}
                </div>
              </div>
            </button>
            <button
              id="menu-upload-directory"
              type="button"
              role="menuitem"
              className="md-btn-text md-ripple flex w-full items-center gap-3 rounded-[10px] px-3 py-2.5 text-left text-[13px]"
              onClick={() => {
                set('activePopover', null);
                document.getElementById('hidden-directory-input')?.click();
              }}
            >
              <div
                className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px]"
                style={{
                  backgroundColor: 'var(--md-primary-container)',
                  color: 'var(--md-on-primary-container)',
                }}
              >
                <Icon name="folder" className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="font-semibold leading-tight md-text">{side.directory}</div>
                <div className="mt-0.5 text-[12px] leading-tight md-text-variant">
                  {side.preserve}
                </div>
              </div>
            </button>
            <button
              id="menu-new-folder"
              type="button"
              role="menuitem"
              className="md-btn-text md-ripple flex w-full items-center gap-3 rounded-[10px] px-3 py-2.5 text-left text-[13px]"
              onClick={() => {
                set('activePopover', null);
                openModal(<NewFolderDialog />);
              }}
            >
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] bg-[var(--rx-amber-3)] text-[var(--rx-amber-11)]">
                <Icon name="folder-plus" className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="font-semibold leading-tight md-text">{side.folder}</div>
                <div className="mt-0.5 text-[12px] leading-tight md-text-variant">{side.here}</div>
              </div>
            </button>
            <button
              id="menu-new-markdown"
              type="button"
              role="menuitem"
              className="md-btn-text md-ripple flex w-full items-center gap-3 rounded-[10px] px-3 py-2.5 text-left text-[13px]"
              onClick={() => {
                set('activePopover', null);
                openModal(<NewMarkdownDialog />);
              }}
            >
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] md-container-high md-text-variant">
                <Icon name="file-plus-2" className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="font-semibold leading-tight md-text">{side.markdown}</div>
                <div className="mt-0.5 text-[12px] leading-tight md-text-variant">{side.edit}</div>
              </div>
            </button>
            {offlineEnabled ? (
              <button
                id="menu-offline-download"
                type="button"
                role="menuitem"
                className="md-btn-text md-ripple flex w-full items-center gap-3 rounded-[10px] px-3 py-2.5 text-left text-[13px]"
                onClick={() => {
                  set('activePopover', null);
                  openModal(<OfflineTaskDialog />);
                }}
              >
                <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] bg-[var(--rx-green-3)] text-[var(--rx-green-11)]">
                  <Icon name="magnet" className="h-4 w-4" />
                </div>
                <div className="min-w-0">
                  <div className="font-semibold leading-tight md-text">{side.offline}</div>
                  <div className="mt-0.5 text-[12px] leading-tight md-text-variant">
                    HTTP / HTTPS / Magnet
                  </div>
                </div>
              </button>
            ) : null}
          </div>,
          document.body,
        )}
        <input
          id="hidden-directory-input"
          type="file"
          multiple
          className="hidden"
          {...{ webkitdirectory: '' }}
          onChange={handleUploadFiles}
        />
        <input
          ref={fileInputRef}
          id="hidden-file-input"
          type="file"
          multiple
          className="hidden"
          onChange={handleUploadFiles}
        />
      </div>

      <nav className="min-h-0 flex-1 space-y-4 overflow-y-auto px-0.5 pb-3" aria-label={side.nav}>
        <div className="space-y-1">
          <button
            data-nav="files"
            type="button"
            className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
              state.nav === 'files' && !state.category ? ' active' : ''
            }`}
            title={t.nav.files}
            onClick={() => {
              goNav('files');
              patch(emptyFileFilters);
            }}
          >
            <span className="flex items-center gap-3">
              <Icon name="hard-drive" className="h-[18px] w-[18px]" />
              <span className="rail-hide">{t.nav.files}</span>
            </span>
          </button>
        </div>

        <Categories />
        <div className="space-y-1">
          <div className="rail-hide px-3 pb-1 text-[12px] font-semibold tracking-wide md-text-variant">
            {side.manage}
          </div>
          <button
            data-nav="shares"
            type="button"
            className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
              state.nav === 'shares' ? ' active' : ''
            }`}
            title={t.nav.shares}
            {...prefetchProps('workspace:shares', workspaceLoaders.shares)}
            onClick={() => {
              goNav('shares');
              set('selectedIds', new Set<string>());
            }}
          >
            <span className="flex items-center gap-3">
              <Icon name="share-2" className="h-[18px] w-[18px]" />
              <span className="rail-hide">{t.nav.shares}</span>
            </span>
            <span
              id="badge-shares"
              className="rail-hide tabular-nums rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold md-container-high"
            >
              {badgeShares}
            </span>
          </button>
          <DefaultShareLinks />
          {offlineEnabled ? (
            <button
              data-nav="tasks"
              type="button"
              className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
                state.nav === 'tasks' ? ' active' : ''
              }`}
              title={t.nav.tasks}
              {...prefetchProps('workspace:tasks', workspaceLoaders.tasks)}
              onClick={() => {
                goNav('tasks');
                set('selectedIds', new Set<string>());
              }}
            >
              <span className="flex items-center gap-3">
                <Icon name="git-branch" className="h-[18px] w-[18px]" />
                <span className="rail-hide">{t.nav.tasks}</span>
              </span>
              <span
                id="badge-tasks"
                className="rail-hide tabular-nums rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold md-container-high"
              >
                {badgeTasks}
              </span>
            </button>
          ) : null}
          <button
            data-nav="trash"
            type="button"
            className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
              state.nav === 'trash' ? ' active' : ''
            }`}
            title={t.nav.trash}
            {...prefetchProps('workspace:trash', workspaceLoaders.trash)}
            onClick={() => {
              goNav('trash');
              set('selectedIds', new Set<string>());
            }}
          >
            <span className="flex items-center gap-3">
              <Icon name="trash-2" className="h-[18px] w-[18px]" />
              <span className="rail-hide">{t.nav.trash}</span>
            </span>
            <span
              id="badge-trash"
              className="rail-hide tabular-nums rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold md-container-high"
            >
              {badgeTrash}
            </span>
          </button>
        </div>
      </nav>

      {/* Storage Quota Tonal Block (GB = 1e9 bytes per Section 4.3) */}
      <div className="rail-hide md-container mt-2 shrink-0 rounded-[16px] p-3.5">
        <div className="mb-2 flex items-baseline justify-between gap-2">
          <button
            type="button"
            data-sidebar-space
            aria-label={isNonChineseLocale(locale) ? 'Storage analysis' : '空间分析'}
            {...prefetchProps('workspace:spaceReport', workspaceLoaders.spaceReport)}
            onClick={() =>
              openModal(
                <Suspense fallback={<DialogSkeleton />}>
                  <SpaceReport />
                </Suspense>,
              )
            }
            className="flex items-center gap-1 text-[13px] font-semibold md-text hover:underline"
          >
            {isNonChineseLocale(locale) ? 'Storage analysis' : '空间分析'}
            <Icon name="chevron-right" className="h-3.5 w-3.5" />
          </button>
          <span
            id="quota-percent"
            className="font-mono text-[12px] font-semibold"
            style={{ color: 'var(--md-primary)' }}
          >
            {hasLimit
              ? pct > 0 && pct < 0.1
                ? '<0.1%'
                : pct.toLocaleString(locale, {
                    minimumFractionDigits: 1,
                    maximumFractionDigits: 1,
                  }) + '%'
              : t.noData}
          </span>
        </div>
        <div
          className="md-sheet mb-2 flex h-2 w-full overflow-hidden rounded-[6px]"
          role="progressbar"
          aria-label={side.usage}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={hasLimit ? Math.round(pct) : undefined}
        >
          <div
            id="quota-bar-img"
            className="h-full rounded-[6px] mp-transition"
            style={{ width: `${pct.toFixed(1)}%`, backgroundColor: 'var(--md-primary)' }}
          />
        </div>
        <div id="quota-text" className="tabular-nums mb-3 text-[12px] md-text-variant">
          {side.used(
            formatCapacityGB(locale, usedGB),
            hasLimit ? formatCapacityGB(locale, limitGB) : null,
          )}
        </div>
        <div className={billingEnabled ? 'grid grid-cols-2 gap-1.5' : 'grid grid-cols-1 gap-1.5'}>
          {billingEnabled ? (
            <button
              id="sidebar-upgrade-btn"
              type="button"
              className="md-btn-filled md-ripple flex h-9 items-center justify-center gap-1.5 rounded-[10px] px-2 text-[12px] font-semibold leading-none"
              {...prefetchProps('workspace:billing', workspaceLoaders.billing)}
              onClick={() => goNav('billing')}
            >
              <Icon name="crown" className="h-3.5 w-3.5" />
              <span>{t.nav.billing}</span>
            </button>
          ) : null}
          <button
            id="webdav-btn"
            type="button"
            className="md-btn-tonal md-ripple flex h-9 items-center justify-center gap-1 rounded-[10px] text-[12px] font-semibold leading-none"
            {...prefetchProps('workspace:settings', workspaceLoaders.settings)}
            onClick={() => {
              set('settingsTab', 'files');
              goNav('settings');
            }}
          >
            <Icon name="network" className="h-3.5 w-3.5" />
            <span>WebDAV</span>
          </button>
        </div>
      </div>
    </aside>
  );
}
