import { Suspense, lazy, useEffect, useRef, useState } from 'react';
import {
  Cloud,
  PanelLeftClose,
  PanelLeftOpen,
  Menu,
  LogOut,
  Settings,
  ChevronDown,
  ArrowLeft,
  ChevronRight,
  X,
} from 'lucide-react';
import { useApp } from '../../lib/store';
import ThemeButton from '../../components/ui/ThemeButton';
import {
  groupName,
  groups,
  isEnglish,
  moduleName,
  modules,
  route,
  type Section,
} from './adminTheme';
import { messages } from '../../lib/i18n';
import { LanguageButton } from '../../lib/i18n/AppearanceButtons';
import { PageSkeleton, type PageSkeletonVariant } from '../../components/ui/Skeleton';
import { prefetchProps } from '../../lib/prefetch';
import { adminSectionLoaders } from '../../lib/routeLoaders';
import AdminSearch from './AdminSearch';
import '../../styles/admin-mdui3.css';
import './motion.css';

const pages = {
  overview: lazy(adminSectionLoaders.overview),
  users: lazy(adminSectionLoaders.users),
  groups: lazy(adminSectionLoaders.groups),
  oauth: lazy(adminSectionLoaders.oauth),
  storages: lazy(adminSectionLoaders.storages),
  files: lazy(adminSectionLoaders.files),
  shares: lazy(adminSectionLoaders.shares),
  reports: lazy(adminSectionLoaders.reports),
  announcements: lazy(adminSectionLoaders.announcements),
  trash: lazy(adminSectionLoaders.trash),
  settings: lazy(adminSectionLoaders.settings),
  billing: lazy(adminSectionLoaders.billing),
  tasks: lazy(adminSectionLoaders.tasks),
  logs: lazy(adminSectionLoaders.logs),
} satisfies Record<Section, React.ComponentType>;

function sectionSkeletonVariant(section: Section): PageSkeletonVariant {
  if (section === 'overview') return 'overview';
  if (section === 'storages') return 'storages';
  if (section === 'settings') return 'settings';
  if (section === 'shares') return 'admin-shares';
  if (section === 'oauth') return 'table';
  return 'table';
}

function Navigation({
  current,
  rail,
  close,
}: {
  current: Section;
  rail: boolean;
  close?: () => void;
}) {
  const { state, goAdmin, goNav } = useApp();
  const en = isEnglish(state.locale);
  const activeLink = useRef<HTMLAnchorElement>(null);
  useEffect(() => {
    activeLink.current?.scrollIntoView({ block: 'nearest' });
  }, [current]);
  const [folded, setFolded] = useState<string[]>([]);
  const [last, setLast] = useState(current);
  if (last !== current) {
    setLast(current);
    setFolded(
      folded.filter((name) => !groups.some((g) => g.name === name && g.items.includes(current))),
    );
  }
  return (
    <aside className="adm-sidebar">
      <div className="adm-brand">
        <Cloud size={26} aria-hidden="true" />
        <strong aria-hidden={rail}>{state.brand}</strong>
        {close && (
          <button
            className="adm-icon ml-auto"
            onClick={close}
            aria-label={en ? 'Close navigation' : '关闭导航'}
          >
            <X size={20} />
          </button>
        )}
      </div>
      <nav aria-label={en ? 'Admin navigation' : '后台导航'}>
        {groups.map((g) => {
          const hidden = !rail && folded.includes(g.name);
          return (
            <section key={g.name}>
              {g.name && (
                <button
                  className="adm-group"
                  inert={rail}
                  aria-expanded={!hidden}
                  onClick={() =>
                    setFolded(hidden ? folded.filter((x) => x !== g.name) : [...folded, g.name])
                  }
                >
                  {groupName(g, state.locale)}
                  <ChevronDown size={15} />
                </button>
              )}
              <div className="adm-collapse" inert={hidden}>
                <div>
                  {g.items.map((key) => {
                    const { icon: Icon } = modules[key];
                    const name = moduleName(key, state.locale);
                    return (
                      <a
                        key={key}
                        ref={key === current ? activeLink : undefined}
                        href={route(key)}
                        aria-label={name}
                        title={rail ? name : undefined}
                        aria-current={key === current ? 'page' : undefined}
                        {...prefetchProps('admin:' + key, adminSectionLoaders[key])}
                        onClick={(e) => {
                          if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
                          e.preventDefault();
                          goAdmin(route(key));
                          close?.();
                        }}
                      >
                        <Icon size={18} />
                        <span>{name}</span>
                      </a>
                    );
                  })}
                </div>
              </div>
            </section>
          );
        })}
      </nav>
      <div className="adm-sidebar-foot mp-hairline-t">
        <button
          type="button"
          className="adm-back"
          aria-label={en ? 'Back to drive' : '返回网盘'}
          title={en ? 'Back to drive' : '返回网盘'}
          onClick={() => goNav('files')}
        >
          <ArrowLeft size={18} />
          <span>{en ? 'Back to drive' : '返回网盘'}</span>
        </button>
      </div>
    </aside>
  );
}

export default function AdminShell() {
  const { state, logout, goNav, set } = useApp();
  const en = isEnglish(state.locale);
  const [rail, setRail] = useState(false);
  const drawer = useRef<HTMLDialogElement>(null);
  const path = state.adminPath.split('?')[0].split('/')[2];
  const section = Object.hasOwn(modules, path) ? (path as Section) : 'overview';
  const { icon: Icon } = modules[section];
  const name = moduleName(section, state.locale);
  const Page = pages[section];
  const nav = messages[state.locale].nav;
  const group = groups.find((g) => g.items.includes(section));
  const category = group && groupName(group, state.locale);
  const { avatarUrl, avatarText, avatarBg } = state.user;
  useEffect(() => {
    drawer.current?.close();
  }, [section]);
  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 1000px)');
    const resize = () => {
      if (desktop.matches) drawer.current?.close();
    };
    desktop.addEventListener('change', resize);
    return () => desktop.removeEventListener('change', resize);
  }, []);
  return (
    <div className="adm adm-shell">
      <div className={rail ? 'adm-desktop rail' : 'adm-desktop'}>
        <Navigation current={section} rail={rail} />
      </div>
      <dialog
        className="adm-drawer"
        aria-label={en ? 'Admin navigation' : '后台导航'}
        ref={drawer}
        onClick={(e) => {
          if (e.target === e.currentTarget) drawer.current?.close();
        }}
      >
        <Navigation current={section} rail={false} close={() => drawer.current?.close()} />
      </dialog>
      <div className="adm-main">
        <header className="adm-top">
          <button
            className="adm-icon adm-desktop"
            aria-label={
              en
                ? rail
                  ? 'Expand sidebar'
                  : 'Collapse sidebar'
                : rail
                  ? '展开侧边栏'
                  : '收起侧边栏'
            }
            aria-expanded={!rail}
            onClick={() => setRail(!rail)}
          >
            {rail ? <PanelLeftOpen size={19} /> : <PanelLeftClose size={19} />}
          </button>
          <button
            className="adm-icon adm-mobile"
            aria-label={en ? 'Open navigation' : '打开导航'}
            onClick={() => drawer.current?.showModal()}
          >
            <Menu size={20} />
          </button>
          <button className="adm-home" onClick={() => goNav('admin')}>
            {nav.admin}
          </button>
          {category && (
            <>
              <ChevronRight size={15} className="adm-crumb" />
              <span className="adm-crumb">{category}</span>
            </>
          )}
          <span className="flex-1" />
          <AdminSearch />
          <button
            className="adm-icon adm-mobile"
            title={en ? 'Back to drive' : '返回网盘'}
            aria-label={en ? 'Back to drive' : '返回网盘'}
            onClick={() => goNav('files')}
          >
            <ArrowLeft size={19} />
          </button>
          <LanguageButton
            locale={state.locale}
            onChange={(locale) => set('locale', locale)}
            className="adm-icon"
          />
          <ThemeButton id="admin-theme-btn" className="adm-icon" />
          <button
            type="button"
            className="adm-avatar"
            aria-label={en ? 'Account menu' : '账号菜单'}
            title={state.user.name}
            popoverTarget="admin-account-menu"
            style={avatarUrl ? undefined : { background: avatarBg }}
          >
            {avatarUrl ? (
              <img src={avatarUrl} alt="" width={36} height={36} decoding="async" />
            ) : (
              avatarText
            )}
          </button>
          <div id="admin-account-menu" popover="auto" className="adm-account-menu">
            <div className="mp-hairline-b">
              <strong>{state.user.name}</strong>
              <small>{state.user.email}</small>
            </div>
            <button type="button" onClick={() => goNav('files')}>
              <ArrowLeft size={17} />
              {en ? 'Back to drive' : '返回网盘'}
            </button>
            <button type="button" onClick={() => goNav('settings')}>
              <Settings size={17} />
              {nav.settings}
            </button>
            <button
              type="button"
              onClick={(e) => {
                e.currentTarget.parentElement?.hidePopover();
                void logout();
              }}
            >
              <LogOut size={17} />
              {en ? 'Sign out' : '退出登录'}
            </button>
          </div>
        </header>
        <main className="adm-scroll" data-tone={section}>
          <div className="adm-page">
            <div className="adm-title">
              <Icon size={24} aria-hidden="true" />
              <h1>{name}</h1>
            </div>
            <Suspense
              fallback={
                <PageSkeleton
                  variant={sectionSkeletonVariant(section)}
                  label={en ? 'Loading' : '加载中'}
                />
              }
            >
              <Page />
            </Suspense>
          </div>
        </main>
      </div>
    </div>
  );
}
