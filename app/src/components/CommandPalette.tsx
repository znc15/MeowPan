import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from 'react';
import { Icon } from './ui/Icon';
import Pagination from './ui/Pagination';
import { getItemVisualMeta } from '../lib/format';
import { pickLocale } from '../lib/appearance';
import { useApp } from '../lib/store';
import { browseFiles, folderPath } from '../lib/browse';
import { messages } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import type { NavKey } from '../lib/types';
import { NewFolderDialog, NewMarkdownDialog } from '../features/FileCreateDialogs';
import { triggerFilePicker } from '../features/upload';

type QuickActionId = 'upload' | 'new-folder' | 'new-markdown' | 'toggle-theme';

type PaletteItem = { icon: string; label: string; sub: string } & (
  | { kind: 'nav'; id: NavKey }
  | { kind: 'file'; id: string; folder: boolean; parent: string }
  | { kind: 'act'; id: QuickActionId; kbd?: string }
);

const pageSize = 6;
const itemKey = (item: PaletteItem) => item.kind + '-' + item.id;
const shortcut = (e: KeyboardEvent) => (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k';

export default function CommandPalette() {
  const { state, set, closeMenu } = useApp();

  useEffect(() => {
    if (state.overlay) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (!shortcut(e) || e.isComposing || e.defaultPrevented) return;
      if (document.querySelector('#modal-root:not(.hidden), dialog[open]')) return;
      e.preventDefault();
      if (e.repeat) return;
      closeMenu();
      set('activePopover', 'command');
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [state.overlay, set, closeMenu]);

  return state.activePopover === 'command' ? <SearchDialog key={state.user.id} /> : null;
}

function SearchDialog() {
  const { state, set, patch, toggleTheme, toast, openModal, goNav } = useApp();
  const { locale } = state;
  const { nav, sidebar } = pickLocale(locale, messages);
  const en = locale !== 'zh-CN' && locale !== 'zh-TW';
  const label = en ? 'Search files, pages or actions' : '搜索文件、页面或操作';
  const clear = en ? 'Clear search' : '清除搜索';
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [query, setQuery] = useState('');
  const [request, setRequest] = useState({ search: '', page: 1 });
  const [activeKey, setActiveKey] = useState<string>();
  const [results, setResults] = useState<{
    request: typeof request;
    items: PaletteItem[];
    total: number;
    page: number;
    error?: string;
  }>();
  // A repeated query after a change must still wait for its own response.
  const current = results?.request === request ? results : undefined;
  const { search } = request;
  const pages = search && current ? Math.ceil(current.total / pageSize) : 0;

  useLayoutEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(
      async () => {
        const params = new URLSearchParams({
          scope: 'all',
          sort_by: 'recent',
          limit: search ? String(pageSize) : '4',
        });
        if (search) {
          params.set('q', search);
          params.set('page', String(request.page));
        }
        try {
          const { data, page } = await browseFiles(params, signal);
          if (signal.aborted) return;
          const items = data.map<PaletteItem>((f) => ({
            kind: 'file',
            id: f.id,
            parent: f.parent_id || 'root',
            folder: f.kind === 'folder',
            icon:
              f.kind === 'folder'
                ? 'folder'
                : getItemVisualMeta({
                    type: f.file_type,
                    mediaKind: f.media_kind,
                    mimeType: f.mime_type,
                    name: f.display_name,
                  }).icon,
            label: f.display_name,
            sub: folderPath(f.parent_id, page)
              .map((p) => (p.id === 'root' ? nav.files : p.name))
              .join(' / '),
          }));
          setResults({
            request,
            items,
            total: page.total,
            page: Math.floor(page.offset / pageSize) + 1,
          });
        } catch (error) {
          if (!signal.aborted)
            setResults({
              request,
              items: [],
              total: 0,
              page: request.page,
              error: formatError(locale, error),
            });
        }
      },
      search && request.page === 1 ? 180 : 0,
    );
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [request, search, locale, nav.files]);

  const destinations: PaletteItem[] = [];
  const addPage = (id: NavKey, icon: string, sub: string) =>
    destinations.push({ kind: 'nav', id, icon, label: nav[id], sub });
  addPage('files', 'hard-drive', en ? 'Browse files' : '切换页面');
  addPage('images', 'image', en ? 'Photo albums' : '图片相册');
  addPage('docs', 'file-text', en ? 'Library' : '文档中心');
  addPage('media', 'film', en ? 'Media library' : '媒体库');
  addPage('shares', 'share-2', en ? 'Manage links' : '外链管理');
  if (state.features.offline_enabled) addPage('tasks', 'git-branch', sidebar.offline);
  if (state.features.billing_enabled)
    addPage('billing', 'crown', en ? 'Plans and storage' : '会员与容量扩容');
  addPage('trash', 'trash-2', en ? 'Restore or delete' : '还原或清理文件');
  addPage(
    'settings',
    'sliders-horizontal',
    en ? 'Account, security, storage and appearance' : '账户、安全、WebDAV、存储与外观',
  );
  if (state.user.role === 'admin') addPage('admin', 'shield', en ? 'Administration' : '管理员视图');

  const actions: PaletteItem[] = [
    { kind: 'act', id: 'upload', icon: 'upload', label: sidebar.upload, sub: sidebar.uploadHere },
    {
      kind: 'act',
      id: 'new-folder',
      icon: 'folder-plus',
      label: sidebar.folder,
      sub: sidebar.here,
      kbd: state.nav === 'files' ? 'N' : undefined,
    },
    {
      kind: 'act',
      id: 'new-markdown',
      icon: 'file-plus-2',
      label: sidebar.markdown,
      sub: sidebar.here,
    },
    {
      kind: 'act',
      id: 'toggle-theme',
      icon: 'contrast',
      label: en ? 'Toggle theme' : '切换明暗主题',
      sub: en ? 'Light / dark' : '浅色 / 深色外观',
    },
  ];

  const q = search.toLowerCase();
  const matches = (item: PaletteItem) =>
    !q || item.label.toLowerCase().includes(q) || item.sub.toLowerCase().includes(q);
  const fileGroup = {
    title: search ? (en ? 'Files' : '文件') : en ? 'Recent files' : '最近文件',
    items: current?.items ?? [],
  };
  const localGroups = [
    { title: en ? 'Pages' : '页面', items: destinations.filter(matches) },
    { title: en ? 'Quick actions' : '快捷操作', items: actions.filter(matches) },
  ];
  const groups = (
    request.page > 1
      ? [fileGroup]
      : search
        ? [...localGroups, fileGroup]
        : [localGroups[0], fileGroup, localGroups[1]]
  ).filter((g) => g.items.length);
  const items = groups.flatMap((g) => g.items);
  const activeIdx = Math.max(
    0,
    items.findIndex((item) => itemKey(item) === activeKey),
  );
  const active = items[activeIdx];

  useLayoutEffect(() => {
    if (!list.current) return;
    if (!activeKey || activeIdx === 0) list.current.scrollTop = 0;
    else list.current.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' });
  }, [activeKey, activeIdx, current, request]);

  const changeQuery = (value: string) => {
    setQuery(value);
    if (value.trim() !== search) {
      setActiveKey(undefined);
      setRequest({ search: value.trim(), page: 1 });
    }
  };

  const changePage = (page: number) => {
    setActiveKey(undefined);
    setRequest({ search, page });
    input.current?.focus();
  };

  const close = () => {
    dialog.current?.close();
    set('activePopover', null);
  };

  const executeItem = (item: PaletteItem) => {
    close();
    if (item.kind === 'nav') {
      goNav(item.id);
      return;
    }
    if (item.kind === 'file') {
      goNav('files');
      patch({
        currentFolderId: item.folder ? item.id : item.parent,
        inspectedId: item.folder ? null : item.id,
        selectedIds: new Set(item.folder ? [] : [item.id]),
        ...(!item.folder && { inspectorOpen: true }),
      });
      return;
    }
    if (item.id === 'upload') {
      triggerFilePicker();
      if (!document.getElementById('hidden-file-input')) {
        toast(en ? 'File picker unavailable on this page' : '当前页面无法打开文件选择器', 'error');
      }
    } else if (item.id === 'new-folder') {
      openModal(<NewFolderDialog />);
    } else if (item.id === 'new-markdown') {
      openModal(<NewMarkdownDialog />);
    } else if (item.id === 'toggle-theme') {
      toggleTheme();
    }
  };

  const handleInputKeyDown = (e: ReactKeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const step = e.key === 'ArrowDown' ? 1 : -1;
      if (items.length)
        setActiveKey(itemKey(items[(activeIdx + step + items.length) % items.length]));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (active) executeItem(active);
    } else if (current && pages > 1 && (e.key === 'PageDown' || e.key === 'PageUp')) {
      e.preventDefault();
      const next = current.page + (e.key === 'PageDown' ? 1 : -1);
      if (next >= 1 && next <= pages) changePage(next);
    }
  };

  let idx = 0;
  return (
    <dialog
      ref={dialog}
      id="command-palette"
      aria-modal="true"
      className="mp-dialog-anim md-dialog md-text mp-hairline mx-auto mb-auto mt-[6dvh] w-[calc(100%_-_24px)] max-w-lg overflow-hidden rounded-[var(--md-radius-sheet)] p-0 sm:mt-[14dvh]"
      aria-label={en ? 'Command palette' : '命令面板'}
      onClick={(e) => {
        if (e.target === e.currentTarget) close();
      }}
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.nativeEvent.isComposing) return;
        if (e.key === 'Escape' || shortcut(e.nativeEvent)) {
          e.preventDefault();
          if (!e.repeat) close();
        }
      }}
    >
      <div className="flex max-h-[80dvh] flex-col">
        <div className="mp-hairline-b relative flex shrink-0 items-center px-3 py-2.5 sm:px-4">
          <Icon
            name="search"
            className="pointer-events-none ml-1 h-4 w-4 shrink-0 md-text-variant"
          />
          <input
            ref={input}
            id="cmd-input"
            type="text"
            autoComplete="off"
            role="combobox"
            aria-label={label}
            aria-controls="cmd-results"
            aria-expanded="true"
            aria-autocomplete="list"
            aria-activedescendant={active ? 'cmd-option-' + activeIdx : undefined}
            placeholder={label}
            value={query}
            onChange={(e) => changeQuery(e.target.value)}
            onKeyDown={handleInputKeyDown}
            className="md-text h-10 min-w-0 flex-1 bg-transparent px-3 text-[14px] focus:outline-none focus-visible:outline-none"
          />
          <div className="flex shrink-0 items-center gap-1">
            {query && (
              <button
                type="button"
                aria-label={clear}
                title={clear}
                className="md-btn-text md-ctrl-sm grid h-8 w-8 place-items-center"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  changeQuery('');
                  input.current?.focus();
                }}
              >
                <Icon name="x-circle" className="h-4 w-4" />
              </button>
            )}
            <button
              type="button"
              aria-label={en ? 'Close' : '关闭'}
              onClick={close}
              className="md-btn-text mp-hairline md-ctrl-sm grid h-7 min-w-9 place-items-center px-2 text-[12px] font-medium"
            >
              <span className="hidden sm:inline">Esc</span>
              <span className="sm:hidden">{en ? 'Close' : '关闭'}</span>
            </button>
          </div>
        </div>
        <div
          ref={list}
          id="cmd-results"
          role="listbox"
          aria-label={en ? 'Results' : '搜索结果'}
          aria-busy={!current}
          className="mp-scroll max-h-[54dvh] space-y-1.5 overflow-y-auto overscroll-contain p-2.5 sm:p-3"
        >
          {groups.map((group) => (
            <div key={group.title} role="group" aria-label={group.title} className="space-y-1">
              <div
                aria-hidden="true"
                className="px-2 pb-0.5 pt-1 text-[12px] font-semibold md-text-variant"
              >
                {group.title}
                {group === fileGroup && search && current && (
                  <span className="ml-2 tabular-nums">{current.total}</span>
                )}
              </div>
              {group.items.map((item) => {
                const index = idx++;
                const selected = index === activeIdx;
                return (
                  <button
                    key={itemKey(item)}
                    id={'cmd-option-' + index}
                    type="button"
                    role="option"
                    tabIndex={-1}
                    data-cmd-idx={index}
                    aria-selected={selected}
                    onClick={() => executeItem(item)}
                    onMouseDown={(e) => e.preventDefault()}
                    onPointerMove={(e) => {
                      if (e.pointerType === 'mouse' && !selected) setActiveKey(itemKey(item));
                    }}
                    className={`flex w-full items-center gap-2.5 rounded-[var(--md-radius-inner)] px-3 py-2.5 text-left text-[13px] ${
                      selected
                        ? 'bg-[var(--md-secondary-container)] text-[var(--md-on-secondary-container)] font-semibold'
                        : 'md-text'
                    }`}
                  >
                    <Icon name={item.icon} className="h-4 w-4 shrink-0" />
                    <span
                      className={`flex min-w-0 flex-1 ${item.kind === 'file' ? 'flex-col' : 'items-center justify-between gap-2'}`}
                    >
                      <span title={item.label} className="truncate">
                        {item.label}
                      </span>
                      <span
                        title={item.sub}
                        className={`truncate text-[12px] font-normal opacity-80 ${item.kind !== 'file' ? 'max-w-[45%]' : ''}`}
                      >
                        {item.kind === 'act' && item.kbd ? item.kbd : item.sub}
                      </span>
                    </span>
                  </button>
                );
              })}
            </div>
          ))}
        </div>
        {!current ? (
          <div role="status" className="px-4 py-3 text-[13px] md-text-variant">
            {en ? 'Searching files…' : '正在查找文件…'}
          </div>
        ) : current.error ? (
          <div
            role="alert"
            className="mp-status-error mx-3 mb-2 flex items-center justify-between gap-2 rounded-lg px-3 py-1 text-[13px]"
          >
            <span className="break-words min-w-0">{current.error}</span>
            <button
              type="button"
              className="shrink-0 p-2 font-semibold"
              onClick={() => changePage(request.page)}
            >
              {en ? 'Retry' : '重试'}
            </button>
          </div>
        ) : !items.length ? (
          <div role="status" className="py-8 text-center text-[13px] md-text-variant">
            {en ? 'No matching files, pages or actions' : '没有匹配的文件、页面或操作'}
          </div>
        ) : null}
        {current && pages > 1 && (
          <div className="mp-hairline-t shrink-0 px-3">
            <Pagination page={current.page} pages={pages} onChange={changePage} />
          </div>
        )}
        <div className="mp-hairline-t hidden shrink-0 items-center justify-between px-4 py-2 text-[12px] md-text-variant sm:flex">
          <div className="flex items-center gap-3">
            <span>↑↓ {en ? 'Navigate' : '选择'}</span>
            <span>Enter {en ? 'Open' : '打开'}</span>
          </div>
          <span>Esc {en ? 'Close' : '关闭'}</span>
        </div>
      </div>
    </dialog>
  );
}
