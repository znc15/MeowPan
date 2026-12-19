import { useEffect, useRef, useState } from 'react';
import {
  Cloud,
  PanelLeftClose,
  PanelLeftOpen,
  Menu,
  LogOut,
  ChevronDown,
  ArrowLeft,
  ChevronRight,
  X,
} from 'lucide-react';
import { useApp } from '../../lib/store';
import ThemeButton from '../../components/ui/ThemeButton';
import { groups, modules, route, type Section } from './adminTheme';
import Overview from './Overview';
import Users from './Users';
import Groups from './Groups';
import Storages from './Storages';
import Files from './Files';
import Shares from './Shares';
import Trash from './Trash';
import Settings from './Settings';
import Billing from './Billing';
import Tasks from './Tasks';
import Logs from './Logs';
import Reports from './Reports';
import Announcements from './Announcements';
import './motion.css';

const pages = {
  overview: Overview,
  users: Users,
  groups: Groups,
  storages: Storages,
  files: Files,
  shares: Shares,
  trash: Trash,
  settings: Settings,
  billing: Billing,
  tasks: Tasks,
  logs: Logs,
  reports: Reports,
  announcements: Announcements,
};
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
          <button className="adm-icon ml-auto" onClick={close} aria-label="关闭导航">
            <X size={20} />
          </button>
        )}
      </div>
      <nav aria-label="后台导航">
        {groups.map((g) => {
          const hidden = !rail && folded.includes(g.name);
          return (
            <section key={g.name}>
              <button
                className="adm-group"
                inert={rail}
                aria-expanded={!hidden}
                onClick={() =>
                  setFolded(hidden ? folded.filter((x) => x !== g.name) : [...folded, g.name])
                }
              >
                {g.name}
                <ChevronDown size={15} />
              </button>
              <div className="adm-collapse" inert={hidden}>
                <div>
                  {g.items.map((key) => {
                    const { name, icon: Icon } = modules[key];
                    return (
                      <a
                        key={key}
                        href={route(key)}
                        aria-label={name}
                        title={rail ? name : undefined}
                        aria-current={key === current ? 'page' : undefined}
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
      <button
        className="adm-back mp-hairline-t"
        aria-label="返回网盘"
        title="返回网盘"
        onClick={() => goNav('files')}
      >
        <ArrowLeft size={18} />
        <span>返回网盘</span>
      </button>
    </aside>
  );
}

export default function AdminShell() {
  const { state, logout, goNav } = useApp();
  const [rail, setRail] = useState(false);
  const drawer = useRef<HTMLDialogElement>(null);
  const path = state.adminPath.split('?')[0].split('/')[2];
  const section = Object.hasOwn(modules, path) ? (path as Section) : 'overview';
  const { name, icon: Icon } = modules[section];
  const Page = pages[section];
  useEffect(() => {
    drawer.current?.close();
  }, [section]);
  return (
    <div className="adm adm-shell">
      <div className={rail ? 'adm-desktop rail' : 'adm-desktop'}>
        <Navigation current={section} rail={rail} />
      </div>
      <dialog
        className="adm-drawer"
        aria-label="后台导航"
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
            aria-label={rail ? '展开侧边栏' : '收起侧边栏'}
            aria-expanded={!rail}
            onClick={() => setRail(!rail)}
          >
            {rail ? <PanelLeftOpen size={19} /> : <PanelLeftClose size={19} />}
          </button>
          <button
            className="adm-icon adm-mobile"
            aria-label="打开导航"
            onClick={() => drawer.current?.showModal()}
          >
            <Menu size={20} />
          </button>
          <button className="adm-crumb" onClick={() => goNav('admin')}>
            后台管理
          </button>
          <ChevronRight size={15} className="adm-crumb" />
          <span>{name}</span>
          <span className="flex-1" />
          <button
            className="adm-icon adm-mobile"
            title="返回网盘"
            aria-label="返回网盘"
            onClick={() => goNav('files')}
          >
            <ArrowLeft size={19} />
          </button>
          <ThemeButton id="admin-theme-btn" className="adm-icon" />
          <div className="adm-account" title={state.user.email}>
            <span>{state.user.avatarText}</span>
            <div>
              <strong>{state.user.name}</strong>
              <small>{state.user.email}</small>
            </div>
          </div>
          <button
            className="adm-icon"
            title="退出登录"
            aria-label="退出登录"
            onClick={() => void logout()}
          >
            <LogOut size={18} />
          </button>
        </header>
        <main key={section} className="adm-scroll" data-tone={section}>
          <div className="adm-page">
            <div className="adm-title">
              <Icon size={24} aria-hidden="true" />
              <h1>{name}</h1>
            </div>
            <Page key={state.adminPath} />
          </div>
        </main>
      </div>
    </div>
  );
}
