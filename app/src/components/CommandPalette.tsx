import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from 'react';
import { Icon } from './ui/Icon';
import { getFileMeta } from '../lib/format';
import { useApp } from '../lib/store';
import { browseFiles, folderPath } from '../lib/browse';
import { formatApiErrorMessage } from '../lib/api';
import type { NavKey } from '../lib/types';
import { NewFolderDialog, NewMarkdownDialog } from '../features/FileCreateDialogs';
import { triggerFilePicker } from '../features/upload';

type QuickActionId = 'upload' | 'new-folder' | 'new-markdown' | 'toggle-theme';

type PaletteItem =
  | { kind: 'nav'; id: NavKey; icon: string; label: string; sub: string }
  | {
      kind: 'file';
      id: string;
      folder: boolean;
      parent: string;
      icon: string;
      label: string;
      sub: string;
    }
  | { kind: 'act'; act: QuickActionId; icon: string; label: string; sub: string; kbd?: string };

export default function CommandPalette() {
  const { state, patch, toggleTheme, toast, openModal, goNav } = useApp();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [activeIdx, setActiveIdx] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const [results, setResults] = useState<{
    query: string;
    owner: string;
    items: PaletteItem[];
    error?: string;
  }>();
  const search = query.trim();
  const owner = state.user.id ?? '';
  const current = results?.owner === owner && results.query === search ? results : undefined;

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(
      async () => {
        const params = new URLSearchParams({
          scope: 'all',
          sort_by: 'recent',
          limit: search ? '6' : '4',
        });
        if (search) params.set('q', search);
        try {
          const { data, page } = await browseFiles(params, signal);
          if (signal.aborted) return;
          const items = data.map<PaletteItem>((f) => ({
            kind: 'file',
            id: f.id,
            parent: f.parent_id,
            folder: f.kind === 'folder',
            icon: f.kind === 'folder' ? 'folder' : getFileMeta(f.file_type).icon,
            label: f.display_name,
            sub: folderPath(f.parent_id, page)
              .map((p) => p.name)
              .join(' / '),
          }));
          setResults({ query: search, owner, items });
        } catch (error) {
          if (!signal.aborted)
            setResults({ query: search, owner, items: [], error: formatApiErrorMessage(error) });
        }
      },
      search ? 180 : 0,
    );
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [open, search, owner]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (document.querySelector('#modal-root:not(.hidden)')) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setOpen((prev) => !prev);
        setResults(undefined);
        setQuery('');
        setActiveIdx(0);
        return;
      }
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  useEffect(() => {
    if (open) inputRef.current?.focus();
  }, [open]);

  const pages = useMemo<Array<{ id: NavKey; icon: string; label: string; sub: string }>>(() => {
    const list: Array<{ id: NavKey; icon: string; label: string; sub: string }> = [
      { id: 'files', icon: 'hard-drive', label: '我的文件', sub: '切换页面' },
      { id: 'images', icon: 'image', label: '图片', sub: '图片相册' },
      { id: 'docs', icon: 'file-text', label: '文档', sub: '文档中心' },
      { id: 'media', icon: 'film', label: '视频与音频', sub: '视频与音频' },
    ];
    list.push({ id: 'shares', icon: 'share-2', label: '我的分享', sub: '外链管理' });
    if (state.features.offline_enabled) {
      list.push({ id: 'tasks', icon: 'git-branch', label: '任务中心', sub: '离线下载任务' });
    }
    if (state.features.billing_enabled) {
      list.push({ id: 'billing', icon: 'crown', label: '会员扩容', sub: '会员与容量扩容' });
    }
    list.push(
      { id: 'trash', icon: 'trash-2', label: '回收站', sub: '还原或清理文件' },
      {
        id: 'profile',
        icon: 'user-round',
        label: '个人中心',
        sub: '账号安全、API Token 与 WebDAV',
      },
      { id: 'settings', icon: 'sliders-horizontal', label: '设置', sub: '存储策略与外观' },
    );
    if (state.user.role === 'admin') {
      list.push({
        id: 'admin',
        icon: 'shield',
        label: '后台管理',
        sub: '管理员视图',
      });
    }
    return list;
  }, [state.features.offline_enabled, state.features.billing_enabled, state.user.role]);

  const quickActions = useMemo<
    Array<{ act: QuickActionId; icon: string; label: string; sub: string; kbd?: string }>
  >(
    () => [
      { act: 'upload', icon: 'upload', label: '上传文件', sub: '上传到当前目录' },
      {
        act: 'new-folder',
        icon: 'folder-plus',
        label: '新建文件夹',
        sub: '在当前目录创建',
        kbd: 'N',
      },
      {
        act: 'new-markdown',
        icon: 'file-plus-2',
        label: '新建 Markdown 文档',
        sub: '在当前目录创建',
      },
      { act: 'toggle-theme', icon: 'contrast', label: '切换明暗主题', sub: '切换浅色 / 深色外观' },
    ],
    [],
  );

  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    const matchedPages = pages.filter(
      (p) => !q || p.label.toLowerCase().includes(q) || p.sub.toLowerCase().includes(q),
    );
    const matchedActs = quickActions
      .filter((a) => !q || a.label.toLowerCase().includes(q) || a.sub.toLowerCase().includes(q))
      .map<PaletteItem>((a) => ({ kind: 'act', ...a }));
    return [
      { title: '页面', items: matchedPages.map<PaletteItem>((p) => ({ kind: 'nav', ...p })) },
      { title: q ? '文件' : '最近文件', items: current?.items ?? [] },
      { title: '快捷操作', items: matchedActs },
    ].filter((g) => g.items.length > 0);
  }, [query, pages, quickActions, current]);

  const flatItems = useMemo(() => groups.flatMap((g) => g.items), [groups]);
  const safeActiveIdx = flatItems.length === 0 ? 0 : Math.min(activeIdx, flatItems.length - 1);
  useEffect(() => {
    if (open)
      document
        .querySelector('[data-cmd-idx="' + safeActiveIdx + '"]')
        ?.scrollIntoView({ block: 'nearest' });
  }, [safeActiveIdx, open]);

  const executeItem = (item: PaletteItem | undefined) => {
    if (!item) return;
    setOpen(false);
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
    if (item.act === 'upload') {
      triggerFilePicker();
      if (!document.getElementById('hidden-file-input')) {
        toast('当前页面无法打开文件选择器', 'error');
      }
    } else if (item.act === 'new-folder') {
      openModal(<NewFolderDialog />);
    } else if (item.act === 'new-markdown') {
      openModal(<NewMarkdownDialog />);
    } else if (item.act === 'toggle-theme') {
      toggleTheme();
    }
  };

  const handleInputKeyDown = (e: ReactKeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing) return;
    const count = flatItems.length;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (count > 0) setActiveIdx((safeActiveIdx + 1) % count);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (count > 0) setActiveIdx((safeActiveIdx - 1 + count) % count);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      executeItem(flatItems[safeActiveIdx]);
    }
  };

  if (!open) return null;

  let runningIdx = -1;

  return (
    <div
      className="mp-backdrop-fade fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-[2px]"
      role="dialog"
      aria-modal="true"
      aria-label="命令面板"
      onClick={() => setOpen(false)}
    >
      <div
        className="md-dialog animate-dialog w-full max-w-lg overflow-hidden rounded-[20px]"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="p-3 sm:p-4">
          <div className="relative flex items-center">
            <Icon
              name="search"
              className="pointer-events-none absolute left-3.5 h-4 w-4 md-text-variant"
            />
            <input
              ref={inputRef}
              id="cmd-input"
              type="text"
              autoComplete="off"
              aria-label="搜索文件、页面或快捷操作"
              placeholder="搜索文件、页面或快捷操作..."
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActiveIdx(0);
              }}
              onKeyDown={handleInputKeyDown}
              className="md-container-high md-text h-11 w-full rounded-[12px] pl-10 pr-16 text-[13px]"
            />
            <kbd className="pointer-events-none absolute right-3 rounded-[6px] md-sheet px-1.5 py-0.5 font-mono text-[12px] md-text-variant">
              ESC
            </kbd>
          </div>
          <div id="cmd-results" className="mt-3 max-h-[55vh] space-y-1 overflow-y-auto pr-0.5">
            {!current ? (
              <div role="status" className="px-2 py-1 text-[12px] md-text-variant">
                正在查找文件…
              </div>
            ) : null}
            {current?.error && (
              <div role="alert" className="mp-status-error rounded-lg px-2 py-1 text-[12px]">
                {current.error}
              </div>
            )}
            {flatItems.length === 0 && current && !current.error ? (
              <div className="py-8 text-center text-[13px] md-text-variant">
                未找到匹配的文件或指令
              </div>
            ) : (
              groups.map((group) => (
                <div key={group.title} className="space-y-1">
                  <div className="px-2 pb-0.5 pt-1 text-[12px] font-semibold md-text-variant">
                    {group.title}
                  </div>
                  {group.items.map((it) => {
                    runningIdx += 1;
                    const idx = runningIdx;
                    return (
                      <button
                        key={`${it.kind}-${it.kind === 'nav' || it.kind === 'file' ? it.id : it.act}`}
                        type="button"
                        data-cmd-idx={idx}
                        onClick={() => executeItem(it)}
                        onMouseEnter={() => setActiveIdx(idx)}
                        className={`flex w-full items-center justify-between gap-3 rounded-[10px] px-3 py-2.5 text-left text-[13px] transition-colors ${
                          idx === safeActiveIdx
                            ? 'bg-[var(--md-secondary-container)] text-[var(--md-on-secondary-container)] font-semibold'
                            : 'md-text hover:bg-[var(--md-surface-container)]'
                        }`}
                      >
                        <span className="flex min-w-0 items-center gap-2.5">
                          <Icon name={it.icon} className="h-4 w-4 shrink-0" />
                          <span className="truncate">{it.label}</span>
                        </span>
                        <span
                          title={it.sub}
                          className="max-w-[45%] shrink-0 truncate text-[12px] opacity-75"
                        >
                          {'kbd' in it && it.kbd ? it.kbd : it.sub}
                        </span>
                      </button>
                    );
                  })}
                </div>
              ))
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
