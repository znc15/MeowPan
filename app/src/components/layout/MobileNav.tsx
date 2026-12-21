import { Icon } from '../ui/Icon';
import { useApp } from '../../lib/store';
import { messages } from '../../lib/i18n';
import { prefetchProps } from '../../lib/prefetch';
import { workspaceLoaders } from '../../lib/routeLoaders';
import type { NavKey } from '../../lib/types';

const MOB_MAP: Partial<Record<NavKey, number>> = {
  files: 0,
  images: 0,
  docs: 0,
  media: 0,
  admin: 0,
  tasks: 1,
  shares: 2,
  profile: 3,
  settings: 3,
  billing: 3,
  trash: 3,
};

type SlotKey = 'files' | 'tasks' | 'shares' | 'profile';

export default function MobileNav() {
  const { state, set, goNav } = useApp();
  const t = messages[state.locale];
  const offlineEnabled = state.features.offline_enabled;
  const idx = MOB_MAP[state.nav] ?? 0;

  const items: Array<{ key: SlotKey; label: string; icon: string }> = [
    { key: 'files', label: t.mobile.files, icon: 'hard-drive' },
    {
      key: 'tasks',
      label: offlineEnabled ? t.mobile.tasks : t.mobile.transfers,
      icon: offlineEnabled ? 'git-branch' : 'arrow-up-down',
    },
    { key: 'shares', label: t.mobile.shares, icon: 'share-2' },
    { key: 'profile', label: t.mobile.profile, icon: 'user-round' },
  ];

  const handleClick = (item: { key: SlotKey; label: string; icon: string }) => {
    if (item.key === 'tasks' && !offlineEnabled) {
      if (state.transferForceVisible && !state.transferMinimized) {
        set('transferForceVisible', false);
      } else {
        set('transferForceVisible', true);
        set('transferMinimized', false);
      }
      return;
    }
    goNav(item.key);
    set('selectedIds', new Set<string>());
  };

  return (
    <nav
      id="mobile-bottom-nav"
      className="fixed bottom-3 left-3 right-3 z-40 mx-auto max-w-md rounded-[20px] p-1.5 lg:hidden"
      style={{ paddingBottom: 'calc(6px + env(safe-area-inset-bottom))' }}
      aria-label={t.mobile.nav}
    >
      <div id="mob-nav-track">
        <div id="mob-nav-slider" data-idx={String(idx)} aria-hidden="true" />
        {items.map((item, itemIdx) => {
          const isActive = itemIdx === idx;
          const isTransferSlot = item.key === 'tasks' && !offlineEnabled;
          const prefetchHandlers =
            item.key === 'tasks'
              ? isTransferSlot
                ? prefetchProps('workspace:transferWidget', workspaceLoaders.transferWidget)
                : prefetchProps('workspace:tasks', workspaceLoaders.tasks)
              : item.key === 'shares'
                ? prefetchProps('workspace:shares', workspaceLoaders.shares)
                : item.key === 'profile'
                  ? prefetchProps('workspace:settings', workspaceLoaders.settings)
                  : {};
          return (
            <button
              key={item.key}
              data-nav={item.key}
              type="button"
              {...prefetchHandlers}
              className={`flex min-h-[52px] min-w-0 flex-col items-center justify-center gap-0.5 px-1 text-[12px] font-medium md-text-variant${
                isActive ? ' active' : ''
              }`}
              aria-label={
                isTransferSlot
                  ? t.topbar.transfers
                  : item.key === 'profile'
                    ? t.nav.settings
                    : item.label
              }
              aria-current={isActive && !isTransferSlot ? 'page' : undefined}
              aria-pressed={
                isTransferSlot ? state.transferForceVisible && !state.transferMinimized : undefined
              }
              onClick={() => handleClick(item)}
            >
              <Icon name={item.icon} className="h-[19px] w-[19px]" />
              <span className="max-w-full truncate">{item.label}</span>
            </button>
          );
        })}
      </div>
    </nav>
  );
}
