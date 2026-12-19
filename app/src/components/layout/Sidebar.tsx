import { useEffect, useRef, type ChangeEvent } from 'react';
import { Icon } from '../ui/Icon';
import { useApp } from '../../lib/store';
import { NewFolderDialog, NewMarkdownDialog } from '../../features/FileCreateDialogs';
import OfflineTaskDialog from '../../features/OfflineTaskDialog';
import { DefaultShareLinks } from '../../features/SharedInbox';
import { useUploadQueue } from '../../features/upload';
import { formatCapacityGB, messages } from '../../lib/i18n';

export default function Sidebar() {
  const { state, set, patch, toast, goNav, openModal } = useApp();
  const { locale } = state;
  const t = messages[locale];
  const side = t.sidebar;
  const { startUploads } = useUploadQueue();
  const newMenuOpen = state.activePopover === 'new-action';
  const fileInputRef = useRef<HTMLInputElement>(null);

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

  const isAdmin = state.user.role === 'admin';
  const offlineEnabled = state.features.offline_enabled;
  const billingEnabled = state.features.billing_enabled;

  const badgeShares = state.shares.length;
  const badgeTasks = state.backendJobs.length;
  const badgeTrash = state.trash.length;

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
              activeTag: '全部',
              search: '',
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
        <div
          id="new-action-menu"
          className={`md-dropdown-menu absolute left-0 z-50 w-64 rounded-[16px] p-1.5${newMenuOpen ? ' open' : ''}`}
          style={{ top: '52px' }}
          onClick={(e) => e.stopPropagation()}
        >
          <button
            id="menu-upload-file"
            type="button"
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
        </div>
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
              state.nav === 'files' ? ' active' : ''
            }`}
            title={t.nav.files}
            onClick={() => {
              goNav('files');
              set('selectedIds', new Set<string>());
            }}
          >
            <span className="flex items-center gap-3">
              <Icon name="hard-drive" className="h-[18px] w-[18px]" />
              <span className="rail-hide">{t.nav.files}</span>
            </span>
          </button>
        </div>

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

        <div className="space-y-1">
          <div className="rail-hide px-3 pb-1 text-[12px] font-semibold tracking-wide md-text-variant">
            {side.system}
          </div>
          <button
            className={
              'md-nav-pill flex h-10 w-full items-center gap-3 px-3 text-[13px]' +
              (state.nav === 'profile' ? ' active' : '')
            }
            title={t.nav.profile}
            data-nav="profile"
            onClick={() => goNav('profile')}
          >
            <Icon name="user-round" className="h-[18px] w-[18px]" />
            <span className="rail-hide">{t.nav.profile}</span>
          </button>
          <button
            data-nav="settings"
            type="button"
            className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
              state.nav === 'settings' ? ' active' : ''
            }`}
            title={t.nav.settings}
            onClick={() => {
              goNav('settings');
              set('selectedIds', new Set<string>());
            }}
          >
            <span className="flex items-center gap-3">
              <Icon name="sliders-horizontal" className="h-[18px] w-[18px]" />
              <span className="rail-hide">{t.nav.settings}</span>
            </span>
          </button>
          {isAdmin ? (
            <button
              data-nav="admin"
              type="button"
              className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
                state.nav === 'admin' ? ' active' : ''
              }`}
              title={t.nav.admin}
              onClick={() => {
                goNav('admin');
                set('selectedIds', new Set<string>());
              }}
            >
              <span className="flex items-center gap-3">
                <Icon name="shield" className="h-[18px] w-[18px]" />
                <span className="rail-hide">{t.nav.admin}</span>
              </span>
            </button>
          ) : null}
        </div>
      </nav>

      {/* Storage Quota Tonal Block (GB = 1e9 bytes per Section 4.3) */}
      <div className="rail-hide md-container mt-2 shrink-0 rounded-[16px] p-3.5">
        <div className="mb-2 flex items-baseline justify-between gap-2">
          <span className="flex items-center gap-1.5 text-[13px] font-semibold md-text">
            {side.storage}
          </span>
          <span
            id="quota-percent"
            className="font-mono text-[12px] font-semibold"
            style={{ color: 'var(--md-primary)' }}
          >
            {hasLimit
              ? pct.toLocaleString(locale, { minimumFractionDigits: 1, maximumFractionDigits: 1 }) +
                '%'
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
            onClick={() => {
              set('profileTab', 'dav');
              goNav('profile');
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
