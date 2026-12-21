import type { AppState } from './store';
import type { FileItem, NavKey } from './types';
import { isNonChineseLocale, pickLocale } from './appearance';
import { messages } from './i18n';
import { displayBounds, emptyFileFilters, folderPath, isFileSearch } from './browse';

export const NAV_TITLES: Record<NavKey, string> = {
  ...messages['zh-CN'].nav,
  admin: '后台管理与监控',
};

export function getAdvancedFilters(state: AppState) {
  const { advType, advPolicy, advSize, advExtension } = state;
  const { from, to } = displayBounds(state);
  const bar = pickLocale(state.locale, messages).topbar;
  const filters: Array<{ key: string; label: string; clear: Partial<AppState> }> = [];
  if (advType !== 'all')
    filters.push({ key: 'type', label: bar.types[advType], clear: { advType: 'all' } });
  if (advExtension)
    filters.push({ key: 'extension', label: '.' + advExtension, clear: { advExtension: '' } });
  if (from || to)
    filters.push({
      key: 'modified',
      label: bar.modified(from, to),
      clear: { advFrom: '', advTo: '' },
    });
  if (advSize !== 'all')
    filters.push({ key: 'size', label: bar.sizes[advSize], clear: { advSize: 'all' } });
  if (advPolicy !== 'all')
    filters.push({
      key: 'policy',
      label: state.policies.find((p) => p.value === advPolicy)?.label || advPolicy,
      clear: { advPolicy: 'all' },
    });
  return filters;
}

export function clearedFileFilters(state: AppState): Partial<AppState> {
  return { ...emptyFileFilters, category: state.category, docFilter: 'all', mediaFilter: 'all' };
}

export function getFileScope(state: AppState) {
  return isFileSearch(state) ? (state.fileScope ?? 'all') : 'folder';
}

export function getVisibleFiles(state: AppState): FileItem[] {
  let list = state.files.slice();

  if (state.nav === 'files') {
    const scope = getFileScope(state);
    if (scope === 'folder') list = list.filter((f) => f.parentId === state.currentFolderId);
    if (scope === 'tree' && state.currentFolderId !== 'root') {
      const parents =
        state.filePage?.parents ??
        Object.fromEntries(
          list
            .filter((f) => f.type === 'folder')
            .map((f) => [f.id, { name: f.name, parent_id: f.parentId }]),
        );
      list = list.filter((f) =>
        folderPath(f.parentId, { parents }).some((folder) => folder.id === state.currentFolderId),
      );
    }
    const query = state.search.trim().toLowerCase();
    if (query) {
      list = list.filter(
        (f) =>
          f.name.toLowerCase().includes(query) ||
          f.tags.some((tag) => tag.toLowerCase().includes(query)) ||
          Object.values(f.customMeta ?? {}).some((value) => value.toLowerCase().includes(query)) ||
          f.policy.toLowerCase().includes(query),
      );
    }
    const { activeTag } = state;
    if (typeof activeTag === 'object') list = list.filter((f) => f.tags.includes(activeTag.tag));
    else if (activeTag === '★ 星标') list = list.filter((f) => Boolean(f.starred));
    else if (activeTag === '图片') list = list.filter((f) => f.type === 'image');
    else if (activeTag === '文档')
      list = list.filter((f) => ['pdf', 'doc', 'code'].includes(f.type));
    else if (activeTag === '影音') list = list.filter((f) => f.type === 'video');
    else if (activeTag !== '全部') list = list.filter((f) => f.tags.includes(activeTag));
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
  if (state.advExtension) {
    const suffix = '.' + state.advExtension.toLowerCase();
    list = list.filter((f) => f.type !== 'folder' && f.name.toLowerCase().endsWith(suffix));
  }
  if (state.advFrom || state.advTo) {
    list = list.filter((f) => {
      const day = f.updatedAt.slice(0, 10);
      return (
        day && (!state.advFrom || day >= state.advFrom) && (!state.advTo || day <= state.advTo)
      );
    });
  }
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
  const titles = state.locale === 'zh-CN' ? NAV_TITLES : pickLocale(state.locale, messages).nav;
  if (state.nav !== 'files') return [{ id: state.nav, name: titles[state.nav] }];
  const root = { id: 'root', name: titles.files };
  if (state.category) return [root, { id: state.category.id, name: state.category.name }];
  const scope = getFileScope(state);
  if (scope !== 'folder') {
    const en = isNonChineseLocale(state.locale);
    const name = state.search.trim()
      ? en
        ? 'Search results'
        : '搜索结果'
      : en
        ? 'Results'
        : '筛选结果';
    const path = scope === 'tree' ? folderPath(state.currentFolderId, state.filePage) : [root];
    path[0] = root;
    return [...path, { id: 'search', name }];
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

export function getCountLabel(state: AppState, collectionTotal?: number): string {
  const en = isNonChineseLocale(state.locale);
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
      return collectionTotal === undefined ? '' : count(collectionTotal, '条分享', 'share');
    case 'tasks':
      return count(state.jobCounts.all, '个任务', 'task');
    case 'trash':
      return collectionTotal === undefined ? '' : count(collectionTotal, '项', 'item');
    case 'settings':
      if (state.settingsTab !== 'policies') return '';
      return pickLocale(state.locale, messages).availablePolicies(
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
    'md-checkbox mp-select-item transition-opacity duration-[250ms] ease-out ' +
    (selected || count > 0
      ? 'opacity-100 pointer-events-auto'
      : 'opacity-0 pointer-events-none group-hover:opacity-100 group-hover:pointer-events-auto focus-visible:opacity-100 focus-visible:pointer-events-auto')
  );
}
