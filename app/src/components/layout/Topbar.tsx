import { useEffect } from 'react';
import { Icon } from '../ui/Icon';
import { useApp, type AppState } from '../../lib/store';
import { driveProviderLabel } from '../../lib/connectors';
import { MobileCreatePanel } from '../../features/FileCreateDialogs';

type PopoverKey = 'search-filter' | 'policy' | 'palette' | 'account';

const SEED_OPTIONS: Array<{ value: AppState['seed']; label: string; bgClass: string }> = [
  { value: 'blue', label: '海蓝', bgClass: 'bg-[#0b57d0]' },
  { value: 'sage', label: '森绿', bgClass: 'bg-[#146c2e]' },
  { value: 'terracotta', label: '陶棕', bgClass: 'bg-[#9c4221]' },
  { value: 'violet', label: '丁香', bgClass: 'bg-[#6750a4]' },
  { value: 'amber', label: '琥珀', bgClass: 'bg-[#825500]' },
  { value: 'rose', label: '玫瑰', bgClass: 'bg-[#984061]' },
];

const SHAPE_OPTIONS: Array<{ value: AppState['shape']; label: string }> = [
  { value: 'crisp', label: '利落' },
  { value: 'standard', label: '标准圆角' },
  { value: 'expressive', label: '柔和圆角' },
];

const DENSITY_OPTIONS: Array<{ value: AppState['density']; label: string }> = [
  { value: 'comfortable', label: '舒适大块' },
  { value: 'compact', label: '紧凑高密' },
];

const ADV_TYPES: Array<{ value: AppState['advType']; label: string }> = [
  { value: 'all', label: '全部' },
  { value: 'image', label: '图片' },
  { value: 'doc', label: '文档' },
  { value: 'video', label: '音视频' },
  { value: 'archive', label: '压缩包' },
  { value: 'code', label: '代码' },
];

const ADV_SIZES: Array<{ value: AppState['advSize']; label: string }> = [
  { value: 'all', label: '不限大小' },
  { value: 'small', label: '< 10 MB' },
  { value: 'medium', label: '10 – 100 MB' },
  { value: 'large', label: '> 100 MB' },
];

const ROLE_LABEL: Record<string, string> = {
  admin: '管理员',
  operator: '运维审计',
  user: '标准用户',
};

export default function Topbar() {
  const { state, set, patch, toggleTheme, toast, openOverlay, goNav, openModal, logout } = useApp();

  useEffect(() => {
    const close = () => {
      const active = state.activePopover;
      if (
        active === 'search-filter' ||
        active === 'policy' ||
        active === 'palette' ||
        active === 'account'
      ) {
        set('activePopover', null);
      }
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

  const togglePopover = (key: PopoverKey) => {
    set('activePopover', state.activePopover === key ? null : key);
  };

  const hasAdv = state.advType !== 'all' || state.advPolicy !== 'all' || state.advSize !== 'all';
  const curPolicy =
    state.policies.find((p) => p.value === state.defaultPolicy) ?? state.policies[0];
  const activeTransferCount = state.transfers.filter(
    (t) => t.status === 'queued' || t.status === 'uploading',
  ).length;
  const isAdmin = state.user.role === 'admin' || state.user.role === 'operator';
  const driveConns = state.driveConnections.filter(
    (c) => c.status === 'connected' || c.status === 'reauth_required',
  );
  const roleLabel = ROLE_LABEL[state.user.role ?? 'user'] ?? state.user.group;

  const handlePolicyPick = (value: string) => {
    const policy = state.policies.find((p) => p.value === value);
    patch({
      defaultPolicy: value,
      defaultPolicyId: policy?.id || state.defaultPolicyId,
      activePopover: null,
    });
    toast(`默认存储策略已切换为 ${value}`);
  };

  return (
    <header className="relative flex h-14 sm:h-16 shrink-0 items-center justify-between gap-1.5 sm:gap-2.5 px-2.5 sm:px-3 lg:px-0">
      <div className="flex min-w-0 flex-1 items-center gap-2">
        <button
          id="mobile-new-btn"
          type="button"
          className="md-btn-filled md-ripple flex h-9 w-9 sm:h-10 sm:w-10 shrink-0 items-center justify-center rounded-[11px] lg:hidden"
          aria-label="新建或上传"
          title="新建 / 上传"
          onClick={() => openModal(<MobileCreatePanel />)}
        >
          <Icon name="plus" className="h-5 w-5" />
        </button>

        {/* Search Bar: expands cleanly on <lg focus so text keeps >=120px width (R1) */}
        <div className="relative min-w-0 flex-1 max-w-xl max-lg:focus-within:absolute max-lg:focus-within:inset-x-2.5 max-lg:focus-within:top-2 max-lg:focus-within:z-30 max-lg:focus-within:max-w-none">
          <Icon
            name="search"
            className="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 md-text-variant"
          />
          <input
            id="search-input"
            type="search"
            aria-label="搜索文件、标签或存储节点"
            placeholder="搜索文件、标签或存储节点..."
            className="md-container-high md-text md-ctrl h-9 sm:h-10 w-full pl-9 sm:pl-10 pr-10 text-[13px] placeholder:opacity-70 transition-all focus:shadow-sm"
            value={state.search}
            onChange={(e) => set('search', e.target.value)}
          />
          <div className="absolute right-1.5 top-1/2 flex -translate-y-1/2 items-center gap-1">
            <button
              id="search-filter-btn"
              type="button"
              className="md-btn-text md-ripple relative flex h-7 w-7 items-center justify-center rounded-[7px]"
              title="高级搜索筛选"
              aria-label="高级搜索筛选"
              aria-expanded={state.activePopover === 'search-filter'}
              onClick={(e) => {
                e.stopPropagation();
                togglePopover('search-filter');
              }}
            >
              <Icon name="sliders-horizontal" className="h-3.5 w-3.5" />
              <span
                id="search-filter-dot"
                className={`${
                  hasAdv ? '' : 'hidden '
                }absolute right-1 top-1 h-1.5 w-1.5 rounded-full`}
                style={{ backgroundColor: 'var(--md-primary)' }}
              />
            </button>
          </div>
          {/* Advanced Search Filter Popover */}
          <div
            id="search-filter-menu"
            className={`md-dropdown-menu absolute left-0 top-11 sm:top-12 z-50 w-[min(20rem,calc(100vw-24px))] rounded-[16px] p-4${
              state.activePopover === 'search-filter' ? ' open' : ''
            }`}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mb-3 flex items-center justify-between">
              <span className="text-[13px] font-semibold md-text">高级筛选</span>
              <button
                id="reset-adv-filter-btn"
                type="button"
                className="text-[12px] font-semibold hover:underline"
                style={{ color: 'var(--md-primary)' }}
                onClick={() => {
                  patch({ advType: 'all', advPolicy: 'all', advSize: 'all' });
                  toast('已重置高级筛选');
                }}
              >
                重置条件
              </button>
            </div>
            <div className="mb-3">
              <div className="mb-1.5 text-[12px] font-medium md-text-variant">文件类型</div>
              <div className="grid grid-cols-3 gap-1.5" id="adv-type-group">
                {ADV_TYPES.map((t) => (
                  <button
                    key={t.value}
                    type="button"
                    data-adv-type={t.value}
                    className={`md-chip rounded-[8px] py-1.5 text-[12px] font-medium${
                      state.advType === t.value ? ' active' : ''
                    }`}
                    onClick={() => set('advType', t.value)}
                  >
                    {t.label}
                  </button>
                ))}
              </div>
            </div>
            <div className="mb-3">
              <div className="mb-1.5 text-[12px] font-medium md-text-variant">存储策略</div>
              <div className="grid grid-cols-2 gap-1.5" id="adv-policy-group">
                <button
                  type="button"
                  data-adv-policy="all"
                  className={`md-chip rounded-[8px] py-1.5 text-[12px] font-medium${
                    state.advPolicy === 'all' ? ' active' : ''
                  }`}
                  onClick={() => set('advPolicy', 'all')}
                >
                  全部节点
                </button>
                {state.policies.map((p) => (
                  <button
                    key={p.id || p.value}
                    type="button"
                    data-adv-policy={p.value}
                    className={`md-chip rounded-[8px] py-1.5 text-[12px] font-medium${
                      state.advPolicy === p.value ? ' active' : ''
                    }`}
                    onClick={() => set('advPolicy', p.value)}
                  >
                    {p.label || p.value}
                  </button>
                ))}
              </div>
            </div>
            <div>
              <div className="mb-1.5 text-[12px] font-medium md-text-variant">文件大小</div>
              <div className="grid grid-cols-2 gap-1.5" id="adv-size-group">
                {ADV_SIZES.map((s) => (
                  <button
                    key={s.value}
                    type="button"
                    data-adv-size={s.value}
                    className={`md-chip rounded-[8px] py-1.5 text-[12px] font-medium${
                      state.advSize === s.value ? ' active' : ''
                    }`}
                    onClick={() => set('advSize', s.value)}
                  >
                    {s.label}
                  </button>
                ))}
              </div>
            </div>
          </div>
        </div>
      </div>

      {/* Right Controls */}
      <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
        {/* Storage Policy Switcher (live policies + connected cloud drives) */}
        <div className="relative hidden lg:block">
          <button
            id="policy-dropdown-btn"
            type="button"
            className="md-container-high md-text md-ripple md-ctrl hidden lg:flex h-10 items-center gap-2 px-3 text-[13px] font-medium leading-none"
            aria-haspopup="listbox"
            aria-expanded={state.activePopover === 'policy'}
            title="切换默认存储策略"
            onClick={(e) => {
              e.stopPropagation();
              togglePopover('policy');
            }}
          >
            <span
              id="policy-dot"
              className={`h-2.5 w-2.5 shrink-0 rounded-full ${curPolicy?.dot ?? 'bg-blue-500'}`}
            />
            <span id="policy-current-label" className="hidden max-w-[144px] truncate xl:inline">
              {curPolicy?.label || state.defaultPolicy || '默认存储'}
            </span>
            <Icon
              name="chevron-down"
              className={`md-chevron h-4 w-4 shrink-0 md-text-variant${
                state.activePopover === 'policy' ? ' rotated' : ''
              }`}
            />
          </button>
          <div
            id="policy-dropdown-menu"
            className={`md-dropdown-menu absolute right-0 top-12 z-50 w-72 rounded-[16px] p-1.5${
              state.activePopover === 'policy' ? ' open' : ''
            }`}
            role="listbox"
            onClick={(e) => e.stopPropagation()}
          >
            {state.policies.map((p) => {
              const active = p.value === state.defaultPolicy;
              return (
                <button
                  key={p.id || p.value}
                  type="button"
                  data-policy-option={p.value}
                  disabled={p.enabled === false}
                  className="md-btn-text md-ripple flex w-full items-center justify-between gap-2 rounded-xl px-3 py-2 text-left disabled:opacity-50"
                  style={
                    active
                      ? {
                          backgroundColor: 'var(--md-secondary-container)',
                          color: 'var(--md-on-secondary-container)',
                        }
                      : undefined
                  }
                  onClick={() => handlePolicyPick(p.value)}
                >
                  <div className="min-w-0">
                    <div className="flex items-center gap-2 text-[13px] font-semibold">
                      <span className={`h-2.5 w-2.5 shrink-0 rounded-full ${p.dot}`} />
                      <span className="truncate">{p.label || p.value}</span>
                    </div>
                    <div className="mt-0.5 pl-4 text-[12px] md-text-variant">{p.meta}</div>
                  </div>
                  {active ? <Icon name="check" className="h-4 w-4 shrink-0" /> : null}
                </button>
              );
            })}
            {state.features.drive_enabled ? (
              <>
                <div className="my-1 mp-hairline-t" />
                <div className="px-3 pb-1 pt-1 text-[12px] font-semibold md-text-variant">
                  已连接的云盘
                </div>
                {driveConns.length > 0 ? (
                  driveConns.map((conn) => (
                    <button
                      key={conn.id}
                      type="button"
                      data-drive-option={conn.id}
                      className="md-btn-text md-ripple flex w-full items-center justify-between gap-2 rounded-xl px-3 py-2 text-left"
                      onClick={() => {
                        set('activeDriveConnectionId', conn.id);
                        set('activePopover', null);
                        goNav('drive');
                      }}
                    >
                      <span className="flex min-w-0 items-center gap-2 text-[13px] font-semibold">
                        <Icon name="cloud" className="h-4 w-4 shrink-0" />
                        <span className="truncate">
                          {driveProviderLabel(conn.provider_key)}
                          {conn.remote_email || conn.remote_name
                            ? ` / ${conn.remote_email || conn.remote_name}`
                            : ''}
                        </span>
                      </span>
                      <span
                        className={`shrink-0 rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold ${
                          conn.status === 'connected' ? 'mp-status-success' : 'mp-status-warn'
                        }`}
                      >
                        {conn.status === 'connected' ? '已连接' : '需重新授权'}
                      </span>
                    </button>
                  ))
                ) : (
                  <button
                    type="button"
                    data-drive-option="connect"
                    className="md-btn-text md-ripple flex w-full items-center gap-2 rounded-xl px-3 py-2 text-left text-[13px] font-semibold"
                    onClick={() => {
                      set('activePopover', null);
                      goNav('drive');
                    }}
                  >
                    <Icon name="cloud" className="h-4 w-4 shrink-0" />
                    <span>连接云盘</span>
                  </button>
                )}
              </>
            ) : null}
          </div>
        </div>

        {/* Segmented View Toggle — hidden on <sm (R2), only SheetHeader shows on phones */}
        {state.nav === 'files' ? (
          <div
            id="view-toggle-group"
            className="md-container-high md-ctrl hidden sm:flex h-10 items-center gap-0.5 p-1"
            role="group"
            aria-label="视图切换"
          >
            <button
              id="view-grid-btn"
              type="button"
              className="md-ripple md-ctrl-sm flex h-full items-center gap-1.5 px-2.5 text-[12px] font-semibold leading-none transition-all"
              aria-label="大块网格视图"
              title="大块网格视图"
              style={
                state.viewMode === 'grid'
                  ? {
                      backgroundColor: 'var(--md-secondary-container)',
                      color: 'var(--md-on-secondary-container)',
                    }
                  : { backgroundColor: 'transparent', color: 'var(--md-on-surface-variant)' }
              }
              onClick={() => set('viewMode', 'grid')}
            >
              <Icon name="layout-grid" className="h-3.5 w-3.5" />
              <span className="hidden md:inline">大块</span>
            </button>
            <button
              id="view-list-btn"
              type="button"
              className="md-ripple md-ctrl-sm flex h-full items-center gap-1.5 px-2.5 text-[12px] font-semibold leading-none transition-all"
              aria-label="列表视图"
              title="列表视图"
              style={
                state.viewMode === 'list'
                  ? {
                      backgroundColor: 'var(--md-secondary-container)',
                      color: 'var(--md-on-secondary-container)',
                    }
                  : { backgroundColor: 'transparent', color: 'var(--md-on-surface-variant)' }
              }
              onClick={() => set('viewMode', 'list')}
            >
              <Icon name="list" className="h-3.5 w-3.5" />
              <span className="hidden md:inline">列表</span>
            </button>
          </div>
        ) : null}

        {/* Appearance Popover (collapsed below lg to protect search width) */}
        <div className="relative hidden lg:block">
          <button
            id="palette-btn"
            type="button"
            className="md-container-high md-text md-ripple md-ctrl hidden lg:flex h-10 items-center gap-1.5 px-3 text-[13px] font-medium leading-none"
            aria-label="外观与设计定制"
            title="外观与设计定制"
            onClick={(e) => {
              e.stopPropagation();
              togglePopover('palette');
            }}
          >
            <Icon name="palette" className="h-4 w-4" style={{ color: 'var(--md-primary)' }} />
            <span className="hidden xl:inline">外观</span>
          </button>
          <div
            id="palette-menu"
            className={`md-dropdown-menu absolute right-0 top-12 z-50 w-72 rounded-[16px] p-4${
              state.activePopover === 'palette' ? ' open' : ''
            }`}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mb-2.5 text-[12px] font-semibold md-text">Material You 莫奈取色</div>
            <div className="mb-4 grid grid-cols-3 gap-1.5">
              {SEED_OPTIONS.map((s) => {
                const active = state.seed === s.value;
                return (
                  <button
                    key={s.value}
                    data-seed-pick={s.value}
                    type="button"
                    className="md-btn-text md-ripple flex items-center gap-2 rounded-[10px] px-2.5 py-2 text-[12px] font-medium"
                    style={
                      active
                        ? {
                            backgroundColor: 'var(--md-secondary-container)',
                            color: 'var(--md-on-secondary-container)',
                          }
                        : undefined
                    }
                    onClick={() => {
                      set('seed', s.value);
                      toast('已切换 Material You 主题色');
                    }}
                  >
                    <span className={`h-3.5 w-3.5 shrink-0 rounded-[4px] ${s.bgClass}`} />
                    <span>{s.label}</span>
                  </button>
                );
              })}
            </div>

            <div className="mb-2 text-[12px] font-semibold md-text">圆角风格</div>
            <div className="md-container mb-4 grid grid-cols-3 gap-1 rounded-[10px] p-1">
              {SHAPE_OPTIONS.map((s) => {
                const active = state.shape === s.value;
                return (
                  <button
                    key={s.value}
                    data-shape-pick={s.value}
                    type="button"
                    className="rounded-[7px] py-1.5 text-[12px] font-semibold transition-all"
                    style={{
                      backgroundColor: active ? 'var(--md-primary)' : 'transparent',
                      color: active ? 'var(--md-on-primary)' : 'var(--md-on-primary-container)',
                    }}
                    onClick={() => set('shape', s.value)}
                  >
                    {s.label}
                  </button>
                );
              })}
            </div>

            <div className="mb-2 text-[12px] font-semibold md-text">卡片空间密度</div>
            <div className="md-container grid grid-cols-2 gap-1 rounded-[10px] p-1">
              {DENSITY_OPTIONS.map((d) => {
                const active = state.density === d.value;
                return (
                  <button
                    key={d.value}
                    data-density-pick={d.value}
                    type="button"
                    className="rounded-[7px] py-1.5 text-[12px] font-semibold transition-all"
                    style={{
                      backgroundColor: active ? 'var(--md-secondary-container)' : 'transparent',
                      color: active
                        ? 'var(--md-on-secondary-container)'
                        : 'var(--md-on-surface-variant)',
                    }}
                    onClick={() => set('density', d.value)}
                  >
                    {d.label}
                  </button>
                );
              })}
            </div>
          </div>
        </div>

        {/* Transfer Queue Toggle */}
        <button
          id="header-transfer-btn"
          type="button"
          className="md-btn-organic-sq md-container-high md-text md-ripple md-ctrl relative hidden h-10 w-10 items-center justify-center sm:flex"
          aria-label="传输队列"
          title="传输队列"
          onClick={() => {
            if (state.transferForceVisible) {
              set('transferForceVisible', false);
            } else {
              set('transferForceVisible', true);
              set('transferMinimized', false);
            }
          }}
        >
          <Icon name="arrow-up-down" className="h-4 w-4" />
          <span
            id="header-transfer-dot"
            className={`${
              activeTransferCount > 0 ? '' : 'hidden '
            }absolute right-2 top-2 h-2 w-2 rounded-full`}
            style={{ backgroundColor: 'var(--rx-green-9)' }}
          />
        </button>

        {/* Inspector Toggle (opens slide-over drawer below 1280px) */}
        <button
          id="toggle-inspector-btn"
          type="button"
          className="md-btn-organic-sq md-container-high md-text md-ripple md-ctrl hidden h-10 w-10 items-center justify-center md:flex"
          aria-label="切换详情面板"
          title="文件详情面板"
          onClick={() => set('inspectorOpen', !state.inspectorOpen)}
        >
          <Icon name="panel-right" className="h-4 w-4" />
        </button>

        {/* Theme Toggle */}
        <button
          id="theme-toggle-btn"
          type="button"
          className="md-btn-organic-sq md-container-high md-text md-ripple md-ctrl flex h-9 w-9 sm:h-10 sm:w-10 shrink-0 items-center justify-center"
          aria-label="切换明暗主题"
          title="切换明暗主题"
          onClick={() => toggleTheme()}
        >
          <Icon name={state.theme === 'dark' ? 'sun' : 'moon'} className="h-4 w-4" />
        </button>

        {/* User Avatar & Account Popover */}
        <div className="relative shrink-0">
          <button
            id="account-btn"
            type="button"
            className="md-avatar-organic relative flex h-9 w-9 sm:h-10 sm:w-10 shrink-0 items-center justify-center text-[13px] font-bold text-white shadow-sm active:scale-95"
            style={{ backgroundColor: state.user.avatarBg }}
            aria-label="个人账号菜单"
            title="个人中心"
            aria-haspopup="menu"
            aria-expanded={state.activePopover === 'account'}
            onClick={(e) => {
              e.stopPropagation();
              togglePopover('account');
            }}
          >
            <span id="header-avatar-text" className="leading-none select-none">
              {state.user.avatarText}
            </span>
            <span
              className="pointer-events-none absolute -bottom-0.5 -right-0.5 h-2.5 w-2.5 rounded-full border-2 border-[var(--md-surface)]"
              style={{ backgroundColor: 'var(--rx-green-9)' }}
            />
          </button>
          <div
            id="account-menu"
            className={`md-dropdown-menu absolute right-0 top-12 z-50 w-64 rounded-[16px] p-2.5${
              state.activePopover === 'account' ? ' open' : ''
            }`}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="md-container mb-2 rounded-[12px] p-2.5">
              <div className="flex items-center gap-3">
                <div
                  id="menu-avatar-circle"
                  className="md-avatar-organic flex h-10 w-10 shrink-0 items-center justify-center text-sm font-bold text-white"
                  style={{ backgroundColor: state.user.avatarBg }}
                >
                  {state.user.avatarText}
                </div>
                <div className="min-w-0">
                  <div
                    id="menu-user-name"
                    className="truncate text-[15px] font-semibold leading-tight md-text"
                  >
                    {state.user.name}
                  </div>
                  <div
                    id="menu-user-email"
                    className="mt-0.5 truncate text-[12px] leading-tight md-text-variant"
                  >
                    {state.user.email || '未绑定邮箱'}
                  </div>
                </div>
              </div>
              <div className="mt-2 flex items-center gap-1.5">
                <span className="mp-status-info rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                  {roleLabel}
                </span>
                <span className="truncate text-[12px] md-text-variant">{state.user.group}</span>
              </div>
            </div>
            <div className="space-y-0.5">
              <button
                id="acc-go-home"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                onClick={() => {
                  set('activePopover', null);
                  openOverlay('home');
                }}
              >
                <Icon name="home" className="h-4 w-4" />
                <span>产品首页</span>
              </button>
              {state.features.download_enabled ? (
                <button
                  data-open-page="download"
                  type="button"
                  className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                  onClick={() => {
                    set('activePopover', null);
                    openOverlay('download');
                  }}
                >
                  <Icon name="download" className="h-4 w-4" />
                  <span>客户端下载</span>
                </button>
              ) : null}
              <button
                data-open-page="docs"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                onClick={() => {
                  set('activePopover', null);
                  openOverlay('docs');
                }}
              >
                <Icon name="book-open-text" className="h-4 w-4" />
                <span>二次开发文档</span>
              </button>
              <button
                id="acc-go-profile"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                onClick={() => {
                  set('activePopover', null);
                  goNav('profile');
                }}
              >
                <Icon name="user-round" className="h-4 w-4" />
                <span>个人中心</span>
              </button>
              <button
                id="acc-go-settings"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                onClick={() => {
                  set('activePopover', null);
                  goNav('settings');
                }}
              >
                <Icon name="sliders-horizontal" className="h-4 w-4" />
                <span>存储与设置</span>
              </button>
              {isAdmin ? (
                <button
                  id="acc-go-admin"
                  type="button"
                  className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                  onClick={() => {
                    set('activePopover', null);
                    goNav('admin');
                  }}
                >
                  <Icon name="shield" className="h-4 w-4" />
                  <span>后台管理</span>
                </button>
              ) : null}
              <button
                id="acc-go-trash"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                onClick={() => {
                  set('activePopover', null);
                  goNav('trash');
                }}
              >
                <Icon name="trash-2" className="h-4 w-4" />
                <span>回收站</span>
              </button>
              {state.features.drive_enabled ? (
                <button
                  id="acc-go-drive"
                  type="button"
                  className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                  onClick={() => {
                    set('activePopover', null);
                    goNav('drive');
                  }}
                >
                  <Icon name="cloud" className="h-4 w-4" />
                  <span>云盘连接</span>
                </button>
              ) : null}
              <div className="my-1 mp-hairline-t" />
              <button
                id="acc-logout"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                style={{ color: 'var(--rx-red-11)' }}
                onClick={() => {
                  set('activePopover', null);
                  void logout();
                }}
              >
                <Icon name="log-out" className="h-4 w-4" />
                <span>退出登录</span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </header>
  );
}
