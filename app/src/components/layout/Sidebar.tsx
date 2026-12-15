import { useEffect, useRef, type ChangeEvent } from 'react';
import { Icon } from '../ui/Icon';
import { useApp } from '../../lib/store';
import { NewFolderDialog, NewMarkdownDialog } from '../../features/FileCreateDialogs';
import OfflineTaskDialog from '../../features/OfflineTaskDialog';
import { useUploadQueue } from '../../features/upload';

const NAV_ITEMS = [
  { key: 'shares', label: '我的分享', icon: 'share-2' },
  { key: 'trash', label: '回收站', icon: 'trash-2' },
] as const;

function formatNumber(n: number, digits = 1): string {
  return new Intl.NumberFormat('zh-CN', { maximumFractionDigits: digits }).format(n);
}

export default function Sidebar() {
  const { state, set, patch, toast, goNav, openModal } = useApp();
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

  const isAdmin = state.user.role === 'admin' || state.user.role === 'operator';
  const offlineEnabled = state.features.offline_enabled;
  const driveEnabled = state.features.drive_enabled;
  const billingEnabled = state.features.billing_enabled;

  const badgeShares = state.shares.length;
  const badgeTasks = state.backendJobs.length;
  const badgeTrash = state.trash.length;

  const connectedDrives = state.driveConnections.filter((c) => c.status === 'connected');
  const reauthDrives = state.driveConnections.filter((c) => c.status === 'reauth_required');
  const driveStatusLabel =
    connectedDrives.length > 0 ? '已连接' : reauthDrives.length > 0 ? '需重新授权' : '去连接';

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

  const handlePolicyChange = (value: string) => {
    const policy = state.policies.find((p) => p.value === value);
    if (!policy) return;
    patch({
      defaultPolicy: policy.value,
      defaultPolicyId: policy.id || state.defaultPolicyId,
    });
    toast(`默认存储策略已切换为 ${policy.value}`);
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
            className="md-ctrl flex h-10 w-10 shrink-0 items-center justify-center shadow-sm transition-transform hover:scale-[1.03]"
            style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
          >
            <Icon name="cloud" className="h-5 w-5" />
          </div>
          <div className="rail-hide min-w-0">
            <div className="truncate text-[15px] font-semibold leading-none tracking-tight md-text">
              MeowPan
            </div>
            <div className="mt-1 text-[12px] leading-none md-text-variant">私有云存储</div>
          </div>
        </button>
        <button
          id="rail-toggle-btn"
          type="button"
          className="md-btn-text md-ripple md-ctrl-sm hidden h-9 w-9 items-center justify-center lg:flex"
          aria-label={state.railMode ? '展开侧边栏' : '折叠侧边栏'}
          aria-expanded={!state.railMode}
          title="折叠 / 展开侧边栏"
          onClick={() => {
            const next = !state.railMode;
            set('railMode', next);
            toast(next ? '侧边栏已折叠' : '侧边栏已展开');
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
          title="新建 / 上传"
          onClick={(e) => {
            e.stopPropagation();
            set('activePopover', state.activePopover === 'new-action' ? null : 'new-action');
          }}
        >
          <Icon name="plus" className="h-[18px] w-[18px] shrink-0" />
          <span className="rail-hide whitespace-nowrap">新建 / 上传</span>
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
              <div className="font-semibold leading-tight md-text">上传文件</div>
              <div className="mt-0.5 text-[12px] leading-tight md-text-variant">直传至当前目录</div>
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
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] bg-amber-500/15 text-amber-600 dark:text-amber-400">
              <Icon name="folder-plus" className="h-4 w-4" />
            </div>
            <div className="min-w-0">
              <div className="font-semibold leading-tight md-text">新建文件夹</div>
              <div className="mt-0.5 text-[12px] leading-tight md-text-variant">在当前目录创建</div>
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
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] bg-indigo-500/15 text-indigo-600 dark:text-indigo-400">
              <Icon name="file-plus-2" className="h-4 w-4" />
            </div>
            <div className="min-w-0">
              <div className="font-semibold leading-tight md-text">新建 Markdown 文档</div>
              <div className="mt-0.5 text-[12px] leading-tight md-text-variant">在线编写并保存</div>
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
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] bg-emerald-500/15 text-emerald-600 dark:text-emerald-400">
                <Icon name="magnet" className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="font-semibold leading-tight md-text">离线下载</div>
                <div className="mt-0.5 text-[12px] leading-tight md-text-variant">
                  磁力链 / HTTP
                </div>
              </div>
            </button>
          ) : null}
        </div>
        <input
          ref={fileInputRef}
          id="hidden-file-input"
          type="file"
          multiple
          className="hidden"
          onChange={handleUploadFiles}
        />
      </div>

      <nav className="flex-1 space-y-4 overflow-y-auto px-0.5 pb-3" aria-label="Main Navigation">
        <div className="space-y-1">
          <button
            data-nav="files"
            type="button"
            className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
              state.nav === 'files' ? ' active' : ''
            }`}
            title="我的文件"
            onClick={() => {
              goNav('files');
              set('selectedIds', new Set<string>());
            }}
          >
            <span className="flex items-center gap-3">
              <Icon name="hard-drive" className="h-[18px] w-[18px]" />
              <span className="rail-hide">我的文件</span>
            </span>
          </button>
        </div>

        <div className="space-y-1">
          <div className="rail-hide px-3 pb-1 text-[12px] font-semibold tracking-wide md-text-variant">
            流转与管理
          </div>
          <button
            data-nav="shares"
            type="button"
            className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
              state.nav === 'shares' ? ' active' : ''
            }`}
            title="我的分享"
            onClick={() => {
              goNav('shares');
              set('selectedIds', new Set<string>());
            }}
          >
            <span className="flex items-center gap-3">
              <Icon name="share-2" className="h-[18px] w-[18px]" />
              <span className="rail-hide">我的分享</span>
            </span>
            <span
              id="badge-shares"
              className="rail-hide tabular-nums rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold md-container-high"
            >
              {badgeShares}
            </span>
          </button>
          {offlineEnabled || badgeTasks > 0 ? (
            <button
              data-nav="tasks"
              type="button"
              className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
                state.nav === 'tasks' ? ' active' : ''
              }`}
              title={offlineEnabled ? '离线下载' : '任务中心'}
              onClick={() => {
                goNav('tasks');
                set('selectedIds', new Set<string>());
              }}
            >
              <span className="flex items-center gap-3">
                <Icon name="git-branch" className="h-[18px] w-[18px]" />
                <span className="rail-hide">{offlineEnabled ? '离线下载' : '任务中心'}</span>
              </span>
              <span
                id="badge-tasks"
                className="rail-hide tabular-nums rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold md-container-high"
              >
                {badgeTasks}
              </span>
            </button>
          ) : null}
          {NAV_ITEMS.filter((item) => item.key === 'trash').map((item) => (
            <button
              key={item.key}
              data-nav={item.key}
              type="button"
              className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
                state.nav === item.key ? ' active' : ''
              }`}
              title={item.label}
              onClick={() => {
                goNav(item.key);
                set('selectedIds', new Set<string>());
              }}
            >
              <span className="flex items-center gap-3">
                <Icon name={item.icon} className="h-[18px] w-[18px]" />
                <span className="rail-hide">{item.label}</span>
              </span>
              <span
                id={`badge-${item.key}`}
                className="rail-hide tabular-nums rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold md-container-high"
              >
                {item.key === 'trash' ? badgeTrash : 0}
              </span>
            </button>
          ))}
        </div>

        {driveEnabled ? (
          <div className="space-y-1">
            <div className="rail-hide px-3 pb-1 text-[12px] font-semibold tracking-wide md-text-variant">
              已连接的云盘
            </div>
            <button
              data-nav="drive"
              type="button"
              className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
                state.nav === 'drive' ? ' active' : ''
              }`}
              title="多云云盘与已授权文件"
              onClick={() => {
                goNav('drive');
                set('selectedIds', new Set<string>());
              }}
            >
              <span className="flex min-w-0 items-center gap-3">
                <Icon name="cloud" className="h-[18px] w-[18px]" />
                <span className="rail-hide min-w-0 truncate">云盘连接</span>
              </span>
              <span className="rail-hide flex shrink-0 items-center gap-1.5 text-[12px] font-medium">
                <span
                  className="h-2 w-2 rounded-full"
                  style={{
                    backgroundColor:
                      connectedDrives.length > 0
                        ? 'var(--rx-green-9)'
                        : reauthDrives.length > 0
                          ? 'var(--rx-amber-9)'
                          : 'var(--md-outline)',
                  }}
                />
                {driveStatusLabel}
              </span>
            </button>
          </div>
        ) : null}

        <div className="space-y-1">
          <div className="rail-hide px-3 pb-1 text-[12px] font-semibold tracking-wide md-text-variant">
            系统
          </div>
          <button
            data-nav="settings"
            type="button"
            className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
              state.nav === 'settings' ? ' active' : ''
            }`}
            title="存储与设置"
            onClick={() => {
              goNav('settings');
              set('selectedIds', new Set<string>());
            }}
          >
            <span className="flex items-center gap-3">
              <Icon name="sliders-horizontal" className="h-[18px] w-[18px]" />
              <span className="rail-hide">存储与设置</span>
            </span>
          </button>
          {isAdmin ? (
            <button
              data-nav="admin"
              type="button"
              className={`md-nav-pill md-ripple flex h-10 w-full items-center justify-between px-3 text-[13px] leading-none${
                state.nav === 'admin' ? ' active' : ''
              }`}
              title="后台管理与监控"
              onClick={() => {
                goNav('admin');
                set('selectedIds', new Set<string>());
              }}
            >
              <span className="flex items-center gap-3">
                <Icon name="shield" className="h-[18px] w-[18px]" />
                <span className="rail-hide">后台管理</span>
              </span>
            </button>
          ) : null}
        </div>
      </nav>

      {/* Default Storage Policy Selector (live state.policies) */}
      <div className="rail-hide md-container mb-2 rounded-[14px] p-3">
        <label
          htmlFor="sidebar-policy-select"
          className="mb-1.5 block text-[12px] font-semibold md-text-variant"
        >
          默认存储策略
        </label>
        <select
          id="sidebar-policy-select"
          className="md-sheet md-text h-9 w-full rounded-[9px] px-2.5 text-[12px] font-semibold"
          value={state.defaultPolicy}
          onChange={(e) => handlePolicyChange(e.target.value)}
        >
          {state.policies.map((p) => (
            <option key={p.id || p.value} value={p.value} disabled={p.enabled === false}>
              {p.label || p.value}
            </option>
          ))}
        </select>
      </div>

      {/* Storage Quota Tonal Block (GB = 1e9 bytes per Section 4.3) */}
      <div className="rail-hide md-container mt-2 rounded-[16px] p-3.5">
        <div className="mb-2 flex items-baseline justify-between gap-2">
          <span className="flex items-center gap-1.5 text-[13px] font-semibold md-text">
            存储空间
          </span>
          <span
            id="quota-percent"
            className="font-mono text-[12px] font-semibold"
            style={{ color: 'var(--md-primary)' }}
          >
            {hasLimit ? `${pct.toFixed(1)}%` : '暂无数据'}
          </span>
        </div>
        <div
          className="md-sheet mb-2 flex h-2 w-full overflow-hidden rounded-[6px]"
          role="progressbar"
          aria-label="存储空间用量"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(pct)}
        >
          <div
            id="quota-bar-img"
            className="h-full rounded-[6px] transition-all duration-700"
            style={{ width: `${pct.toFixed(1)}%`, backgroundColor: 'var(--md-primary)' }}
          />
        </div>
        <div id="quota-text" className="tabular-nums mb-3 text-[12px] md-text-variant">
          {hasLimit
            ? `已用 ${formatNumber(usedGB, 2)} GB / 共 ${formatNumber(limitGB, 2)} GB`
            : `已用 ${formatNumber(usedGB, 2)} GB / 容量暂无数据`}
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
              <span>会员扩容</span>
            </button>
          ) : null}
          <button
            id="webdav-btn"
            type="button"
            className="md-btn-tonal md-ripple flex h-9 items-center justify-center gap-1 rounded-[10px] text-[12px] font-semibold leading-none"
            onClick={() => {
              goNav('settings');
              set('settingsTab', 'policies');
            }}
          >
            <Icon name="network" className="h-3.5 w-3.5" />
            <span>存储与连接</span>
          </button>
        </div>
      </div>
    </aside>
  );
}
