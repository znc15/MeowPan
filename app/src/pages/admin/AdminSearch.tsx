import { useEffect, useRef, useState } from 'react';
import { ArrowRight, CornerDownLeft, Search, X } from 'lucide-react';
import { useApp } from '../../lib/store';
import {
  groupName,
  groups,
  isEnglish,
  moduleName,
  modules,
  route,
  type Section,
} from './adminTheme';
import './adminSearch.css';

const keywords: Partial<Record<Section, string>> = {
  oauth: 'oauth oidc sso logto qq miaomc passport rainbow 聚合登录 第三方登录 自定义',
  settings:
    'smtp email registration uploads seo branding logo favicon captcha turnstile geetest recaptcha hcaptcha 邮箱 域名 注册 上传 站点 图标 验证码 人机验证',
  groups: 'permissions quota 权限 配额 用户组',
  billing: 'orders payments refunds points 订单 退款 支付 积分',
  storages: 'policies s3 oss webdav migration 策略 迁移 导入 存储',
  tasks: 'aria2 qbittorrent queue offline downloads nodes 节点 离线 队列 下载',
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
  const en = isEnglish(state.locale);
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
        <Search size={16} aria-hidden="true" />
        <span>{label}</span>
        <kbd>{mac ? '⌘K' : 'Ctrl K'}</kbd>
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
        <div className="adm-jump-box">
          <div className="adm-jump-query">
            <Search size={17} aria-hidden="true" />
            <input
              autoFocus
              type="text"
              role="combobox"
              aria-label={label}
              placeholder={en ? 'Search settings, users, storage' : '搜索设置、用户、存储'}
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
              className="adm-jump-close"
              aria-label={en ? 'Close' : '关闭'}
              onClick={() => dialog.current?.close()}
            >
              <X size={15} />
            </button>
          </div>
          <div id="adm-sections" role="listbox" aria-label={en ? 'Admin pages' : '后台页面'}>
            {matches.map(({ key, group }, index) => {
              const item = modules[key];
              const Icon = item.icon;
              const previous = matches[index - 1];
              const heading = previous?.group.name !== group.name;
              return (
                <div key={key} className="adm-jump-group">
                  {heading && (
                    <div className="adm-jump-label" aria-hidden="true">
                      {groupName(group, state.locale) || (en ? 'Start' : '起始')}
                    </div>
                  )}
                  <button
                    type="button"
                    id={'adm-result-' + key}
                    role="option"
                    aria-selected={key === selected}
                    tabIndex={-1}
                    onPointerMove={() => setActive(index)}
                    onClick={() => jump(key)}
                  >
                    <span className="adm-jump-icon" aria-hidden="true">
                      <Icon size={16} />
                    </span>
                    <span>{moduleName(key, state.locale)}</span>
                    <ArrowRight size={15} aria-hidden="true" />
                  </button>
                </div>
              );
            })}
          </div>
          {!matches.length && (
            <p className="adm-jump-empty">{en ? 'No matching pages' : '未找到匹配页面'}</p>
          )}
          <div className="adm-jump-legend" aria-hidden="true">
            <span>
              <kbd>↑</kbd>
              <kbd>↓</kbd>
              {en ? 'Move' : '移动'}
            </span>
            <span>
              <kbd>
                <CornerDownLeft size={11} />
              </kbd>
              {en ? 'Open' : '打开'}
            </span>
            <span>
              <kbd>Esc</kbd>
              {en ? 'Close' : '关闭'}
            </span>
          </div>
        </div>
      </dialog>
    </>
  );
}
