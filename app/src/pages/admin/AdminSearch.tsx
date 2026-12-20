import { useEffect, useRef, useState } from 'react';
import { ArrowRight, Search, X } from 'lucide-react';
import { useApp } from '../../lib/store';
import { groups, modules, route, type Section } from './adminTheme';
import './adminSearch.css';

const keywords: Partial<Record<Section, string>> = {
  settings: 'oauth oidc logto qq smtp email sign-in registration uploads 登录 邮箱 域名 注册 上传',
  groups: 'permissions quota 权限 配额',
  billing: 'orders payments refunds points 订单 退款 支付 积分',
  storages: 'policies s3 oss webdav migration 策略 迁移 导入',
  tasks: 'aria2 queue offline downloads nodes 节点 离线 队列',
};
const routes = groups.flatMap((group) =>
  group.items.map((key) => ({
    key,
    group,
    match: [modules[key].name, modules[key].en, key, keywords[key]].join(' ').toLowerCase(),
  })),
);

export default function AdminSearch() {
  const { state, goAdmin } = useApp();
  const en = state.locale === 'en-US';
  const dialog = useRef<HTMLDialogElement>(null);
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const label = en ? 'Find admin page' : '查找后台页面';
  const term = query.trim().toLowerCase();
  const matches = term ? routes.filter((r) => r.match.includes(term)) : routes;
  const selected = matches[active]?.key;
  const mac = /Mac|iPad|iPhone/.test(navigator.platform);

  useEffect(() => {
    function open(e: KeyboardEvent) {
      if (
        !(e.ctrlKey || e.metaKey) ||
        e.altKey ||
        e.isComposing ||
        e.key.toLowerCase() !== 'k' ||
        document.querySelector('dialog[open]')
      )
        return;
      e.preventDefault();
      dialog.current?.showModal();
    }
    window.addEventListener('keydown', open);
    return () => window.removeEventListener('keydown', open);
  }, []);
  useEffect(() => {
    if (dialog.current?.open)
      dialog.current.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' });
  }, [active, query]);
  useEffect(() => {
    dialog.current?.close();
  }, [state.adminPath]);

  function jump(key: Section) {
    dialog.current?.close();
    goAdmin(route(key));
  }

  return (
    <>
      <button
        className="adm-find"
        type="button"
        title={label}
        aria-label={label}
        aria-keyshortcuts={mac ? 'Meta+K' : 'Control+K'}
        aria-haspopup="dialog"
        onClick={() => dialog.current?.showModal()}
      >
        <Search size={17} />
        <span>{label}</span>
        <kbd>{mac ? '⌘ K' : 'Ctrl K'}</kbd>
      </button>
      <dialog
        ref={dialog}
        className="adm-jump"
        aria-label={label}
        onClose={() => {
          setQuery('');
          setActive(0);
        }}
        onClick={(e) => {
          if (e.target === e.currentTarget) dialog.current?.close();
        }}
      >
        <div>
          <div className="adm-jump-query">
            <Search size={18} />
            <input
              autoFocus
              type="text"
              role="combobox"
              aria-label={label}
              placeholder={label}
              aria-expanded="true"
              aria-controls="adm-sections"
              aria-activedescendant={selected ? 'adm-result-' + selected : undefined}
              autoComplete="off"
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActive(0);
              }}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || !matches.length) return;
                if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                  e.preventDefault();
                  setActive(
                    (active + (e.key === 'ArrowDown' ? 1 : -1) + matches.length) % matches.length,
                  );
                }
                if (e.key === 'Enter' && selected) {
                  e.preventDefault();
                  jump(selected);
                }
              }}
            />
            <button
              type="button"
              className="adm-icon"
              aria-label={en ? 'Close' : '关闭'}
              onClick={() => dialog.current?.close()}
            >
              <X size={18} />
            </button>
          </div>
          <div id="adm-sections" role="listbox" aria-label={en ? 'Admin pages' : '后台页面'}>
            {matches.map(({ key, group }) => {
              const item = modules[key];
              return (
                <button
                  key={key}
                  type="button"
                  id={'adm-result-' + key}
                  role="option"
                  aria-selected={key === selected}
                  tabIndex={-1}
                  onClick={() => jump(key)}
                >
                  <item.icon size={18} />
                  <span>{en ? item.en : item.name}</span>
                  <small>{en ? group.en : group.name}</small>
                  <ArrowRight size={16} />
                </button>
              );
            })}
          </div>
          {!matches.length && (
            <div role="status">{en ? 'No matching pages' : '未找到匹配页面'}</div>
          )}
        </div>
      </dialog>
    </>
  );
}
