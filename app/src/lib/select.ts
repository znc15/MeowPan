import type { AppState } from './store';
import type { FileItem, NavKey } from './types';
import { messages } from './i18n';
import { folderPath, isFileSearch } from './browse';

export const NAV_TITLES: Record<NavKey, string> = {
  ...messages['zh-CN'].nav,
  admin: '后台管理与监控',
};

/** Port of the prototype's getVisibleFiles(): search, tag, type and advanced filters plus sorting. */
export function getVisibleFiles(state: AppState): FileItem[] {
  let list = state.files.slice();
  const hasAdv = state.advType !== 'all' || state.advPolicy !== 'all' || state.advSize !== 'all';

  if (state.nav === 'files') {
    const query = state.search.trim().toLowerCase();
    if (query) {
      list = list.filter(
        (f) =>
          f.name.toLowerCase().includes(query) ||
          f.tags.some((tag) => tag.toLowerCase().includes(query)) ||
          Object.values(f.customMeta ?? {}).some((value) => value.toLowerCase().includes(query)) ||
          f.policy.toLowerCase().includes(query),
      );
    } else if (!hasAdv) {
      list = list.filter((f) => f.parentId === state.currentFolderId);
    }
    if (state.activeTag === '★ 星标') list = list.filter((f) => Boolean(f.starred));
    else if (state.activeTag === '图片') list = list.filter((f) => f.type === 'image');
    else if (state.activeTag === '文档')
      list = list.filter((f) => ['pdf', 'doc', 'code'].includes(f.type));
    else if (state.activeTag === '影音') list = list.filter((f) => f.type === 'video');
    else if (state.activeTag !== '全部')
      list = list.filter((f) => f.tags.includes(state.activeTag));
  } else if (state.nav === 'images') {
    list = list.filter((f) => f.type === 'image');
  } else if (state.nav === 'docs') {
    list = list.filter((f) => ['pdf', 'doc', 'code'].includes(f.type));
    if (state.docFilter !== 'all') list = list.filter((f) => f.type === state.docFilter);
  } else if (state.nav === 'media') {
    list = list.filter((f) => f.type === 'video');
    if (state.mediaFilter !== 'all')
      list = list.filter((f) => (f.mediaKind ?? 'video') === state.mediaFilter);
  }

  if (state.search.trim() && state.nav !== 'files') {
    const query = state.search.trim().toLowerCase();
    list = list.filter(
      (f) => f.name.toLowerCase().includes(query) || f.policy.toLowerCase().includes(query),
    );
  }

  if (state.advType !== 'all') {
    list = list.filter((f) =>
      state.advType === 'doc' ? f.type === 'pdf' || f.type === 'doc' : f.type === state.advType,
    );
  }
  if (state.advPolicy !== 'all') list = list.filter((f) => f.policy === state.advPolicy);
  if (state.advSize !== 'all') {
    const MiB = 1024 * 1024;
    list = list.filter((f) => {
      if (f.type === 'folder') return false;
      if (state.advSize === 'small') return f.size < 10 * MiB;
      if (state.advSize === 'medium') return f.size >= 10 * MiB && f.size < 100 * MiB;
      return f.size >= 100 * MiB;
    });
  }

  list.sort((a, b) => {
    if (a.type === 'folder' && b.type !== 'folder') return -1;
    if (a.type !== 'folder' && b.type === 'folder') return 1;
    let cmp: number;
    if (state.sortBy === 'name') cmp = a.name.localeCompare(b.name, state.locale);
    else if (state.sortBy === 'size') cmp = (a.size || 0) - (b.size || 0);
    else cmp = (a.updatedAt || '').localeCompare(b.updatedAt || '');
    return state.sortDir === 'asc' ? cmp : -cmp;
  });
  return list;
}

export function getBreadcrumbPath(state: AppState): Array<{ id: string; name: string }> {
  const titles = state.locale === 'zh-CN' ? NAV_TITLES : messages[state.locale].nav;
  if (state.nav !== 'files') return [{ id: state.nav, name: titles[state.nav] }];
  const root = { id: 'root', name: titles.files };
  if (state.category) return [root, { id: state.category.id, name: state.category.name }];
  if (isFileSearch(state) && state.fileScope !== 'folder') {
    const en = state.locale === 'en-US';
    const name = state.search.trim()
      ? en
        ? 'Search results'
        : '搜索结果'
      : en
        ? 'Filtered results'
        : '筛选结果';
    return [root, { id: 'search', name }];
  }
  if (state.filePage) {
    const path = folderPath(state.currentFolderId, state.filePage);
    path[0] = root;
    return path;
  }
  const chain: Array<{ id: string; name: string }> = [];
  let cursor = state.currentFolderId;
  while (cursor && cursor !== 'root') {
    const folder = state.files.find((f) => f.id === cursor);
    if (!folder) break;
    chain.unshift({ id: folder.id, name: folder.name });
    cursor = folder.parentId;
  }
  chain.unshift(root);
  return chain;
}

export function getFilteredShares(state: AppState) {
  return state.shares.filter((s) => {
    const isPrivate = Boolean(s.hasPassword || s.password);
    return state.shareFilter === 'all'
      ? true
      : state.shareFilter === 'private'
        ? isPrivate
        : !isPrivate;
  });
}

export function getCountLabel(state: AppState): string {
  const en = state.locale === 'en-US';
  const count = (n: number, unit: string, noun: string) =>
    en ? `${n.toLocaleString(state.locale)} ${noun}${n === 1 ? '' : 's'}` : `共 ${n} ${unit}`;
  switch (state.nav) {
    case 'files':
    case 'images':
    case 'docs':
    case 'media': {
      const page = state.filePage;
      if (page && !Number.isFinite(page.total)) return '';
      if (page?.prev_cursor || page?.next_cursor) {
        return `${page.offset + 1}–${page.offset + state.files.length} / ${page.total}`;
      }
      if (page) return count(page.total, '项', 'item');
      const n = getVisibleFiles(state).length;
      if (state.nav === 'images') return count(n, '张图片', 'photo');
      if (state.nav === 'docs') return count(n, '份文档', 'document');
      if (state.nav === 'media') return count(n, '个影音', 'media file');
      return count(n, '项', 'item');
    }
    case 'shares':
      if (state.shareCount === null || state.sharesError) return '';
      return count(
        state.shareFilter === 'all' ? state.shareCount : getFilteredShares(state).length,
        '条分享',
        'share',
      );
    case 'tasks':
      return count(state.jobCounts.all, '个任务', 'task');
    case 'trash':
      return state.trashCount === null || state.trashError
        ? ''
        : count(state.trashCount, '项', 'item');
    case 'settings':
      if (state.settingsTab !== 'policies') return '';
      return messages[state.locale].availablePolicies(
        state.policies.filter((p) => p.enabled !== false).length,
      );
    case 'admin':
      return en ? 'Admin view' : '管理员视图';
    case 'billing':
    case 'profile':
      return '';
  }
}

export function selectionClass(selected: boolean, count: number) {
  return (
    'md-checkbox mp-select-item transition-opacity duration-150 ease-out ' +
    (selected || count > 0
      ? 'opacity-100 pointer-events-auto'
      : 'opacity-0 pointer-events-none group-hover:opacity-100 group-hover:pointer-events-auto group-focus-within:opacity-100 group-focus-within:pointer-events-auto')
  );
}
