import { Icon } from '../ui/Icon';
import { useApp } from '../../lib/store';
import type { NavKey } from '../../lib/types';

const MOB_MAP: Partial<Record<NavKey, number>> = {
  files: 0,
  images: 0,
  docs: 0,
  media: 0,
  drive: 0,
  admin: 0,
  tasks: 1,
  shares: 2,
  profile: 3,
  settings: 3,
  billing: 3,
  trash: 3,
};

type SlotKey = 'files' | 'tasks' | 'shares' | 'profile' | 'admin';

export default function MobileNav() {
  const { state, set, goNav } = useApp();
  const offlineEnabled = state.features.offline_enabled;
  const idx = MOB_MAP[state.nav] ?? 0;

  const items: Array<{ key: SlotKey; label: string; icon: string }> = [
    { key: 'files', label: '文件', icon: 'hard-drive' },
    {
      key: 'tasks',
      label: offlineEnabled ? '离线' : '传输',
      icon: offlineEnabled ? 'git-branch' : 'arrow-up-down',
    },
    { key: 'shares', label: '分享', icon: 'share-2' },
    { key: 'profile', label: '我的', icon: 'user-round' },
  ];

  if (state.user.role === 'admin') items.push({ key: 'admin', label: '后台管理', icon: 'shield' });
  const handleClick = (item: { key: SlotKey; label: string; icon: string }) => {
    if (item.key === 'tasks' && !offlineEnabled) {
      if (state.transferForceVisible) {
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
      aria-label="Mobile Navigation"
    >
      <div id="mob-nav-track" className={items.length === 5 ? 'with-admin' : undefined}>
        <div id="mob-nav-slider" data-idx={String(idx)} aria-hidden="true" />
        {items.map((item, itemIdx) => {
          const isActive = itemIdx === idx;
          const isTransferSlot = item.key === 'tasks' && !offlineEnabled;
          return (
            <button
              key={item.key}
              data-nav={item.key}
              type="button"
              className={`flex min-h-[52px] min-w-0 flex-col items-center justify-center gap-0.5 px-1 text-[12px] font-medium md-text-variant${
                isActive ? ' active' : ''
              }`}
              aria-label={
                isTransferSlot ? '传输队列' : item.key === 'profile' ? '个人中心' : item.label
              }
              aria-pressed={isTransferSlot ? state.transferForceVisible : undefined}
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
