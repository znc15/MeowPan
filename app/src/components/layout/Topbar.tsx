import ThemeButton from '../ui/ThemeButton';
import Notifications from '../../features/Notifications';
import { useEffect, useRef } from 'react';
import { Icon } from '../ui/Icon';
import { useApp, type AppState } from '../../lib/store';
import { MobileCreatePanel } from '../../features/FileCreateDialogs';
import { usePolicyHint } from '../../features/policyApi';
import { messages } from '../../lib/i18n';
import { LanguageButton } from '../../lib/i18n/AppearanceButtons';
import { driverName } from '../../lib/i18n/errors';
import './Topbar.css';

type PopoverKey = 'search-filter' | 'policy' | 'palette' | 'account';

const SEED_OPTIONS: Array<{ value: AppState['seed']; bgClass: string }> = [
  { value: 'blue', bgClass: 'bg-[#0b57d0]' },
  { value: 'sage', bgClass: 'bg-[#146c2e]' },
  { value: 'terracotta', bgClass: 'bg-[#9c4221]' },
  { value: 'violet', bgClass: 'bg-[#6750a4]' },
  { value: 'amber', bgClass: 'bg-[#825500]' },
  { value: 'rose', bgClass: 'bg-[#984061]' },
];

const SHAPE_OPTIONS = ['crisp', 'standard', 'expressive'] as const;
const DENSITY_OPTIONS = ['comfortable', 'compact'] as const;
const ADV_TYPES = ['all', 'image', 'doc', 'video', 'archive', 'code'] as const;
const ADV_SIZES = ['all', 'small', 'medium', 'large'] as const;

export default function Topbar() {
  const { state, set, patch, toast, openOverlay, goNav, openModal, logout } = useApp();
  const { locale } = state;
  const { topbar: bar, appearance, tabs, nav } = messages[locale];
  const en = locale === 'en-US';
  const sizes: Record<AppState['advSize'], string> = {
    all: bar.allSizes,
    small: '< 10 MiB',
    medium: en ? '10 to under 100 MiB' : '10 至不足 100 MiB',
    large: '≥ 100 MiB',
  };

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

  const searchInput = useRef<HTMLInputElement>(null);
  const filterButton = useRef<HTMLButtonElement>(null);
  const filterMenu = useRef<HTMLDivElement>(null);
  const filterOpen = state.activePopover === 'search-filter';
  const fileView = ['files', 'images', 'docs', 'media'].includes(state.nav);
  const commandLabel = en ? 'Search files, pages or actions' : '搜索文件、页面或操作';
  const filters = [
    state.advType !== 'all' && bar.types[state.advType],
    state.advPolicy !== 'all' &&
      (state.policies.find((p) => p.value === state.advPolicy)?.label || state.advPolicy),
    state.advSize !== 'all' && sizes[state.advSize],
  ].filter(Boolean);
  const filterLabel = [bar.filters, ...filters].join(' / ');
  const clearLabel = state.search ? (en ? 'Clear search' : '清除搜索') : bar.reset;
  const resetFilters = () => {
    patch({ advType: 'all', advPolicy: 'all', advSize: 'all' });
    toast(bar.resetDone);
  };
  const uploadFolder = state.nav === 'files' ? state.currentFolderId : 'root';
  const { hint, error } = usePolicyHint(state.authenticated ? uploadFolder : '');
  const manual = state.policies.find((p) => p.id === state.manualPolicyId && p.enabled);
  const policyLabel = manual ? manual.label || manual.value : bar.automatic;
  const suggested = state.policies.find((p) => p.id === hint?.effective_policy_id);
  const source =
    hint &&
    {
      ancestor: bar.inherited(hint.folder_name),
      folder: bar.folderPolicy,
      default: bar.groupPolicy,
      weighted: bar.weighted,
      file: '',
    }[hint.source];
  const automatic =
    error || [suggested?.label || suggested?.value, source].filter(Boolean).join(' / ');
  const policyButton = useRef<HTMLButtonElement>(null);
  const policyOpen = state.activePopover === 'policy';
  const activeTransferCount = state.transfers.filter(
    (t) =>
      t.status === 'queued' ||
      t.status === 'uploading' ||
      t.status === 'downloading' ||
      t.status === 'completing',
  ).length;
  const isAdmin = state.user.role === 'admin';

  const role = state.user.role ?? 'user';
  const roleLabel = bar.roles[role];
  const group = state.user.group;

  const handlePolicyPick = (id: string) => {
    const policy = state.policies.find((p) => p.id === id);
    patch({
      manualPolicyId: id,
      activePopover: null,
    });
    policyButton.current?.focus({ preventScroll: true });
    toast(policy ? bar.policyChanged(policy.label || policy.value) : bar.automaticRestored);
  };

  return (
    <header className="group/workspace-header relative flex shrink-0 flex-col gap-1.5 px-2 py-2 sm:px-3 md:h-16 md:flex-row md:items-center md:justify-between lg:px-0 xl:gap-2.5">
      <div className="flex min-w-0 flex-1 items-center gap-1.5 sm:gap-2 md:min-w-[292px] lg:min-w-[244px]">
        <button
          id="mobile-new-btn"
          type="button"
          className="md-btn-filled md-ripple flex h-9 w-9 sm:h-10 sm:w-10 shrink-0 items-center justify-center rounded-[11px] md:group-has-[input:focus]/workspace-header:hidden lg:hidden"
          aria-label={bar.create}
          title={bar.create}
          onClick={() => openModal(<MobileCreatePanel />)}
        >
          <Icon name="plus" className="h-5 w-5" />
        </button>

        <div
          className="relative min-w-0 flex-1 md:max-w-xl md:max-xl:has-[input:focus]:max-w-none"
          onBlur={(e) => {
            if (filterOpen && e.relatedTarget && !e.currentTarget.contains(e.relatedTarget)) {
              set('activePopover', null);
            }
          }}
          onKeyDown={(e) => {
            if (e.key !== 'Escape') return;
            if (e.nativeEvent.isComposing) {
              e.stopPropagation();
              return;
            }
            if (filterOpen) {
              e.preventDefault();
              e.stopPropagation();
              set('activePopover', null);
              filterButton.current?.focus();
            } else if (e.target === searchInput.current && state.search) {
              e.preventDefault();
              e.stopPropagation();
              set('search', '');
            }
          }}
        >
          <button
            type="button"
            aria-label={commandLabel}
            aria-haspopup="dialog"
            aria-keyshortcuts="Control+k Meta+k"
            title={commandLabel + ' (Ctrl / ⌘ K)'}
            onClick={(e) => {
              e.stopPropagation();
              set('activePopover', 'command');
            }}
            className={
              fileView
                ? 'md-btn-text md-ctrl-sm absolute left-1 top-1/2 grid h-8 w-8 -translate-y-1/2 place-items-center'
                : 'md-container-high md-ctrl flex h-9 w-full items-center gap-2 px-3 text-[13px] md-text-variant sm:h-10'
            }
          >
            <Icon name="search" className="h-4 w-4" />
            {!fileView && <span className="truncate">{commandLabel}</span>}
          </button>
          {fileView && (
            <>
              <input
                ref={searchInput}
                id="search-input"
                type="search"
                autoComplete="off"
                aria-label={bar.search}
                title={bar.search}
                placeholder={en ? 'Search files' : '搜索文件'}
                className={`md-container-high md-text md-ctrl h-9 sm:h-10 w-full pl-10 text-[13px] placeholder:opacity-70 ${filters.length ? 'pr-[84px]' : state.search ? 'pr-[72px]' : 'pr-10'}`}
                value={state.search}
                onChange={(e) => set('search', e.target.value)}
              />
              <div className="absolute right-1 top-1/2 flex -translate-y-1/2 items-center">
                {(state.search || filters.length > 0) && (
                  <button
                    type="button"
                    aria-label={clearLabel}
                    title={clearLabel}
                    className="md-btn-text md-ctrl-sm grid h-8 w-8 place-items-center"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => {
                      if (state.search) set('search', '');
                      else resetFilters();
                      searchInput.current?.focus();
                    }}
                  >
                    <Icon name={state.search ? 'x' : 'rotate-ccw'} className="h-4 w-4" />
                  </button>
                )}
                <button
                  ref={filterButton}
                  id="search-filter-btn"
                  type="button"
                  className="md-btn-text md-ctrl-sm flex h-8 min-w-8 items-center justify-center gap-1 px-1"
                  title={filterLabel}
                  aria-label={filterLabel}
                  aria-controls="search-filter-menu"
                  aria-expanded={filterOpen}
                  onKeyDown={(e) => {
                    if (e.key !== 'ArrowDown') return;
                    e.preventDefault();
                    set('activePopover', 'search-filter');
                    requestAnimationFrame(() =>
                      filterMenu.current
                        ?.querySelector<HTMLButtonElement>('[aria-pressed="true"]')
                        ?.focus(),
                    );
                  }}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={(e) => {
                    e.stopPropagation();
                    e.currentTarget.focus();
                    togglePopover('search-filter');
                  }}
                >
                  <Icon name="sliders-horizontal" className="h-4 w-4" />
                  <span
                    id="search-filter-dot"
                    aria-hidden="true"
                    className={`${filters.length ? '' : 'hidden '}h-4 min-w-4 rounded-full bg-[var(--md-primary)] text-[12px] font-semibold leading-4 text-[var(--md-on-primary)]`}
                  >
                    {filters.length}
                  </span>
                </button>
              </div>
              <div
                ref={filterMenu}
                id="search-filter-menu"
                role="group"
                aria-label={bar.filters}
                inert={!filterOpen}
                className={`md-dropdown-menu fixed inset-x-3 top-14 max-h-[calc(100dvh-72px)] overflow-y-auto overscroll-contain sm:absolute sm:left-0 sm:right-auto sm:top-12 z-50 sm:w-80 rounded-[16px] p-4${filterOpen ? ' open' : ''}`}
                onClick={(e) => e.stopPropagation()}
              >
                <div className="mb-3 flex items-center justify-between">
                  <span className="text-[13px] font-semibold md-text">{bar.filters}</span>
                  <button
                    id="reset-adv-filter-btn"
                    type="button"
                    className="text-[12px] font-semibold enabled:hover:underline disabled:opacity-50"
                    style={{ color: 'var(--md-primary)' }}
                    disabled={!filters.length}
                    onClick={() => {
                      resetFilters();
                      filterButton.current?.focus();
                    }}
                  >
                    {bar.reset}
                  </button>
                </div>
                <div className="mb-3">
                  <div className="mb-1.5 text-[12px] font-medium md-text-variant">
                    {bar.fileType}
                  </div>
                  <div
                    className="grid grid-cols-3 gap-1.5"
                    id="adv-type-group"
                    role="group"
                    aria-label={bar.fileType}
                  >
                    {ADV_TYPES.map((type) => (
                      <button
                        key={type}
                        type="button"
                        data-adv-type={type}
                        aria-pressed={state.advType === type}
                        className={`md-chip rounded-[8px] py-1.5 text-[12px] font-medium${
                          state.advType === type ? ' active' : ''
                        }`}
                        onClick={() => set('advType', state.advType === type ? 'all' : type)}
                      >
                        {bar.types[type]}
                      </button>
                    ))}
                  </div>
                </div>
                <div className="mb-3">
                  <div className="mb-1.5 text-[12px] font-medium md-text-variant">
                    {tabs.policies}
                  </div>
                  <div
                    className="grid grid-cols-2 gap-1.5"
                    id="adv-policy-group"
                    role="group"
                    aria-label={tabs.policies}
                  >
                    <button
                      type="button"
                      data-adv-policy="all"
                      aria-pressed={state.advPolicy === 'all'}
                      className={`md-chip truncate rounded-[8px] px-1 py-1.5 text-[12px] font-medium${
                        state.advPolicy === 'all' ? ' active' : ''
                      }`}
                      onClick={() => set('advPolicy', 'all')}
                    >
                      {bar.allNodes}
                    </button>
                    {state.policies.map((p) => (
                      <button
                        key={p.id || p.value}
                        type="button"
                        data-adv-policy={p.value}
                        aria-pressed={state.advPolicy === p.value}
                        title={p.label || p.value}
                        className={`md-chip truncate rounded-[8px] px-1 py-1.5 text-[12px] font-medium${
                          state.advPolicy === p.value ? ' active' : ''
                        }`}
                        onClick={() =>
                          set('advPolicy', state.advPolicy === p.value ? 'all' : p.value)
                        }
                      >
                        {p.label || p.value}
                      </button>
                    ))}
                  </div>
                </div>
                <div>
                  <div className="mb-1.5 text-[12px] font-medium md-text-variant">
                    {bar.fileSize}
                  </div>
                  <div
                    className="grid grid-cols-2 gap-1.5"
                    id="adv-size-group"
                    role="group"
                    aria-label={bar.fileSize}
                  >
                    {ADV_SIZES.map((size) => (
                      <button
                        key={size}
                        type="button"
                        data-adv-size={size}
                        aria-pressed={state.advSize === size}
                        className={`md-chip rounded-[8px] py-1.5 text-[12px] font-medium${
                          state.advSize === size ? ' active' : ''
                        }`}
                        onClick={() => set('advSize', state.advSize === size ? 'all' : size)}
                      >
                        {sizes[size]}
                      </button>
                    ))}
                  </div>
                </div>
              </div>
            </>
          )}
        </div>
      </div>

      <div className="flex min-w-0 items-center gap-1 md:max-xl:group-has-[input:focus]/workspace-header:hidden xl:gap-2 [&>*:not(:first-child)]:shrink-0">
        <div
          className="relative mr-auto min-w-0 md:max-w-[172px] xl:max-w-[208px]"
          onKeyDown={(e) => {
            if (policyOpen && (e.key === 'Escape' || e.key === 'Tab')) {
              policyButton.current?.focus();
              set('activePopover', null);
              return;
            }
            if (!['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return;
            e.preventDefault();
            const options = Array.from(
              e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="option"]:enabled'),
            );
            if (!policyOpen) set('activePopover', 'policy');
            const index = options.indexOf(e.target as HTMLButtonElement);
            const next =
              index < 0
                ? options.find((option) => option.getAttribute('aria-selected') === 'true')
                : options[
                    (index + (e.key === 'ArrowUp' ? -1 : 1) + options.length) % options.length
                  ];
            const target = e.key === 'Home' ? options[0] : e.key === 'End' ? options.at(-1) : next;
            requestAnimationFrame(() => target?.focus());
          }}
        >
          <button
            id="policy-dropdown-btn"
            ref={policyButton}
            type="button"
            className="md-container-high md-text md-ripple md-ctrl flex h-9 max-w-full items-center gap-1.5 px-2.5 text-[13px] font-medium leading-none sm:h-10"
            aria-label={`${bar.switchPolicy}: ${policyLabel}`}
            aria-haspopup="listbox"
            aria-controls="policy-dropdown-menu"
            aria-expanded={policyOpen}
            title={policyLabel}
            onClick={(e) => {
              e.stopPropagation();
              togglePopover('policy');
            }}
          >
            {manual ? (
              <span id="policy-dot" className={`h-2 w-2 shrink-0 rounded-full ${manual.dot}`} />
            ) : (
              <Icon name="database" className="h-4 w-4 text-[var(--md-primary)]" />
            )}
            <span id="policy-current-label" className="truncate">
              {policyLabel}
            </span>
            <Icon
              name="chevron-down"
              className={`md-chevron h-4 w-4 shrink-0 md-text-variant${
                policyOpen ? ' rotated' : ''
              }`}
            />
          </button>
          <div
            id="policy-dropdown-menu"
            className={`md-dropdown-menu absolute left-0 top-11 z-50 w-[min(19rem,calc(100vw-16px))] overflow-y-auto overscroll-contain p-1.5 sm:top-12${
              policyOpen ? ' open' : ''
            }`}
            role="listbox"
            aria-label={bar.switchPolicy}
            onClick={(e) => e.stopPropagation()}
          >
            <button
              role="option"
              aria-selected={!manual}
              type="button"
              className="md-btn-text md-ripple"
              tabIndex={-1}
              onClick={() => handlePolicyPick('')}
            >
              <Icon name="database" className="h-4 w-4 text-[var(--md-primary)]" />
              <span className="min-w-0 flex-1">
                <span className="block text-[13px] font-semibold">{bar.automatic}</span>
                {automatic && (
                  <span className="mt-0.5 block text-[12px] md-text-variant">{automatic}</span>
                )}
              </span>
              {!manual && <Icon name="check" className="h-4 w-4 shrink-0" />}
            </button>
            {state.policies.map((p) => {
              const active = p.id === manual?.id;
              return (
                <button
                  key={p.id || p.value}
                  type="button"
                  role="option"
                  aria-selected={active}
                  data-policy-option={p.value}
                  disabled={p.enabled === false}
                  className="md-btn-text md-ripple disabled:opacity-50"
                  tabIndex={-1}
                  onClick={() => handlePolicyPick(p.id ?? '')}
                >
                  <span className={`mx-1 h-2 w-2 shrink-0 rounded-full ${p.dot}`} />
                  <span className="min-w-0 flex-1">
                    <span className="block text-[13px] font-semibold">{p.label || p.value}</span>
                    <span className="mt-0.5 block text-[12px] md-text-variant">
                      {en
                        ? [driverName(locale, p.driver), p.region].filter(Boolean).join(' ')
                        : p.meta}
                    </span>
                  </span>
                  {active ? <Icon name="check" className="h-4 w-4 shrink-0" /> : null}
                </button>
              );
            })}
          </div>
        </div>

        {/* Segmented View Toggle — hidden on <sm (R2), only SheetHeader shows on phones */}
        {state.nav === 'files' ? (
          <div
            id="view-toggle-group"
            className="md-container-high md-ctrl hidden sm:flex h-10 items-center gap-0.5 p-1"
            role="group"
            aria-label={bar.view}
          >
            <button
              id="view-grid-btn"
              type="button"
              className="md-ripple md-ctrl-sm flex h-full items-center gap-1.5 px-2.5 text-[12px] font-semibold leading-none"
              aria-label={bar.grid}
              aria-pressed={state.viewMode === 'grid'}
              title={bar.grid}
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
              <span className="hidden xl:inline">{bar.grid}</span>
            </button>
            <button
              id="view-list-btn"
              type="button"
              className="md-ripple md-ctrl-sm flex h-full items-center gap-1.5 px-2.5 text-[12px] font-semibold leading-none"
              aria-label={bar.list}
              aria-pressed={state.viewMode === 'list'}
              title={bar.list}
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
              <span className="hidden xl:inline">{bar.list}</span>
            </button>
          </div>
        ) : null}

        {/* Appearance Popover (collapsed below lg to protect search width) */}
        <div className="relative hidden lg:block">
          <button
            id="palette-btn"
            aria-expanded={state.activePopover === 'palette'}
            type="button"
            className="md-container-high md-text md-ripple md-ctrl hidden lg:flex h-10 items-center gap-1.5 px-3 text-[13px] font-medium leading-none"
            aria-label={bar.appearance}
            title={bar.appearance}
            onClick={(e) => {
              e.stopPropagation();
              togglePopover('palette');
            }}
          >
            <Icon name="palette" className="h-4 w-4" style={{ color: 'var(--md-primary)' }} />
            <span className="hidden xl:inline">{bar.appearance}</span>
          </button>
          <div
            id="palette-menu"
            className={`md-dropdown-menu absolute right-0 top-12 z-50 w-72 rounded-[16px] p-4${
              state.activePopover === 'palette' ? ' open' : ''
            }`}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mb-2.5 text-[12px] font-semibold md-text">{appearance.color}</div>
            <div className="mb-4 grid grid-cols-3 gap-1.5">
              {SEED_OPTIONS.map((s) => {
                const active = state.seed === s.value;
                return (
                  <button
                    key={s.value}
                    data-seed-pick={s.value}
                    aria-pressed={active}
                    type="button"
                    className="md-btn-text md-ripple flex items-center gap-1.5 rounded-[10px] px-1.5 py-2 text-[12px] font-medium"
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
                      toast(bar.colorChanged);
                    }}
                  >
                    <span className={`h-3.5 w-3.5 shrink-0 rounded-[4px] ${s.bgClass}`} />
                    <span>{appearance.seed[s.value]}</span>
                  </button>
                );
              })}
            </div>

            <div className="mb-2 text-[12px] font-semibold md-text">{appearance.shape}</div>
            <div className="md-container mb-4 grid grid-cols-3 gap-1 rounded-[10px] p-1">
              {SHAPE_OPTIONS.map((shape) => {
                const active = state.shape === shape;
                return (
                  <button
                    key={shape}
                    data-shape-pick={shape}
                    aria-pressed={active}
                    type="button"
                    className="rounded-[7px] py-1.5 text-[12px] font-semibold"
                    style={{
                      backgroundColor: active ? 'var(--md-primary)' : 'transparent',
                      color: active ? 'var(--md-on-primary)' : 'var(--md-on-primary-container)',
                    }}
                    onClick={() => set('shape', shape)}
                  >
                    {appearance.shapes[shape]}
                  </button>
                );
              })}
            </div>

            <div className="mb-2 text-[12px] font-semibold md-text">{appearance.density}</div>
            <div className="md-container grid grid-cols-2 gap-1 rounded-[10px] p-1">
              {DENSITY_OPTIONS.map((density) => {
                const active = state.density === density;
                return (
                  <button
                    key={density}
                    data-density-pick={density}
                    aria-pressed={active}
                    type="button"
                    className="rounded-[7px] py-1.5 text-[12px] font-semibold"
                    style={{
                      backgroundColor: active ? 'var(--md-secondary-container)' : 'transparent',
                      color: active
                        ? 'var(--md-on-secondary-container)'
                        : 'var(--md-on-surface-variant)',
                    }}
                    onClick={() => set('density', density)}
                  >
                    {appearance.densities[density]}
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
          aria-label={bar.transfers}
          title={bar.transfers}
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
          aria-label={bar.details}
          title={bar.details}
          onClick={() => set('inspectorOpen', !state.inspectorOpen)}
        >
          <Icon name="panel-right" className="h-4 w-4" />
        </button>

        <Notifications />

        <LanguageButton
          locale={locale}
          onChange={(next) => set('locale', next)}
          className="md-btn-organic-sq md-container-high md-text md-ripple md-ctrl flex h-9 w-9 shrink-0 items-center justify-center sm:h-10 sm:w-10"
        />
        <ThemeButton
          id="mobile-theme-toggle-btn"
          className="md-btn-organic-sq md-container-high md-text md-ripple md-ctrl flex h-9 w-9 shrink-0 items-center justify-center sm:hidden"
        />
        <ThemeButton
          id="theme-toggle-btn"
          className="md-btn-organic-sq md-container-high md-text md-ripple md-ctrl hidden sm:flex h-10 w-10 shrink-0 items-center justify-center"
        />

        {/* User Avatar & Account Popover */}
        <div className="relative shrink-0">
          <button
            id="account-btn"
            type="button"
            className="md-avatar-organic relative flex h-9 w-9 sm:h-10 sm:w-10 shrink-0 items-center justify-center text-[13px] font-bold text-white shadow-sm active:scale-95"
            style={{ backgroundColor: state.user.avatarBg }}
            aria-label={bar.account}
            title={bar.account}
            aria-controls="account-menu"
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
              className="pointer-events-none absolute bottom-0 right-0 h-2 w-2 rounded-full border-[0.5px] border-[var(--md-surface)]"
              style={{ backgroundColor: 'var(--rx-green-9)' }}
            />
          </button>
          <div
            id="account-menu"
            className={`md-dropdown-menu absolute right-0 top-11 z-50 w-64 overscroll-contain rounded-[16px] p-1.5 sm:top-12${
              state.activePopover === 'account' ? ' open' : ''
            }`}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="md-container mb-1 rounded-[10px] p-2.5">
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
                    {state.user.email || bar.noEmail}
                  </div>
                </div>
              </div>
              <div className="mt-2 flex items-center gap-1.5">
                <span className="mp-status-info shrink-0 rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                  {roleLabel}
                </span>
                {group && group !== roleLabel && group !== messages['zh-CN'].topbar.roles[role] && (
                  <span className="truncate text-[12px] md-text-variant" title={group}>
                    {group}
                  </span>
                )}
              </div>
            </div>
            <div className="space-y-0.5">
              <button
                id="acc-go-profile"
                data-nav="profile"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                onClick={() => goNav('profile')}
              >
                <Icon name="user-round" className="h-4 w-4" />
                <span>{nav.profile}</span>
              </button>
              <button
                id="acc-go-settings"
                data-nav="settings"
                type="button"
                className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                onClick={() => goNav('settings')}
              >
                <Icon name="sliders-horizontal" className="h-4 w-4" />
                <span>{nav.settings}</span>
              </button>
              {isAdmin && (
                <button
                  id="acc-go-admin"
                  data-nav="admin"
                  type="button"
                  className="md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                  onClick={() => goNav('admin')}
                >
                  <Icon name="shield" className="h-4 w-4" />
                  <span>{nav.admin}</span>
                </button>
              )}
              <div className="my-1 mp-hairline-t" />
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
                <span>{bar.home}</span>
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
                  <span>{bar.download}</span>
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
                <span>{bar.docs}</span>
              </button>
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
                <span>{nav.trash}</span>
              </button>
              {state.features.billing_enabled && (
                <button
                  id="acc-go-billing"
                  className="md-btn-text flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-[13px] font-medium"
                  onClick={() => goNav('billing')}
                >
                  <Icon name="crown" className="h-4 w-4" />
                  {nav.billing}
                </button>
              )}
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
                <span>{bar.logout}</span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </header>
  );
}
