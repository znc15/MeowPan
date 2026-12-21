import { ApiError, requestRaw, type NodeDTO, type PageMeta } from './api';
import type { Category } from './categories';
import type { AppState } from './store';

export const emptyFileFilters = {
  search: '',
  category: null,
  activeTag: '全部',
  advType: 'all',
  advPolicy: 'all',
  advSize: 'all',
  advExtension: '',
  advFrom: '',
  advTo: '',
  savedBounds: null,
  fileScope: null,
} as const;

export interface BrowsePage extends PageMeta {
  offset: number;
  total: number;
  cursor: string | null;
  prev_cursor: string | null;
  parents: Record<string, { name: string; parent_id: string }>;
  child_counts: Record<string, number>;
  tags: string[];
  category_ids?: Record<string, string[]>;
}

export interface BrowseResult {
  data: NodeDTO[];
  page: BrowsePage;
}

const quickTypes: Record<string, string> = { 图片: 'images', 文档: 'docs', 影音: 'media' };

export function isFileSearch(state: AppState) {
  return (
    !!state.category ||
    !!state.search.trim() ||
    state.advType !== 'all' ||
    state.advSize !== 'all' ||
    state.advPolicy !== 'all' ||
    !!state.advExtension ||
    !!state.advFrom ||
    !!state.advTo ||
    (state.fileScope !== null && state.activeTag !== '全部') ||
    state.activeTag === '★ 星标'
  );
}

export function fileQuery(state: AppState) {
  const { nav, activeTag, advType, advPolicy, advSize, mediaFilter, docFilter } = state;
  if (
    !state.authenticated ||
    state.overlay === 'share' ||
    !['files', 'images', 'docs', 'media'].includes(nav)
  )
    return '';
  const scope =
    nav !== 'files' ? 'all' : isFileSearch(state) ? (state.fileScope ?? 'all') : 'folder';
  const query = new URLSearchParams({
    scope,
    limit: String(state.workspacePrefs.page_size),
    sort_by: state.sortBy === 'updatedAt' ? 'updated_at' : state.sortBy,
    sort_dir: state.sortDir,
  });
  if (scope !== 'all') query.set('parent_id', state.currentFolderId);
  if (scope === 'folder') {
    query.set('with_tags', 'true');
  }
  if (nav !== 'files') query.set('category', nav);
  else if (typeof activeTag === 'object') query.set('tag', activeTag.tag);
  else if (activeTag === '★ 星标') query.set('starred', 'true');
  else if (Object.hasOwn(quickTypes, activeTag)) query.set('category', quickTypes[activeTag]);
  else if (activeTag !== '全部') query.set('tag', activeTag);

  if (nav === 'files' && state.category) query.set('category_id', state.category.id);
  if (state.search.trim()) query.set('q', state.search.trim());
  if (advType !== 'all') query.set('type', advType === 'doc' ? 'office' : advType);
  if (nav === 'docs' && docFilter !== 'all') query.set('doc_type', docFilter);
  if (nav === 'media' && mediaFilter !== 'all') query.set('media_kind', mediaFilter);
  if (state.advExtension) query.set('extension', state.advExtension);
  if (state.advFrom)
    query.set('updated_from', state.savedBounds?.from ?? dayBoundary(state.advFrom, 0));
  if (state.advTo)
    query.set('updated_before', state.savedBounds?.before ?? dayBoundary(state.advTo, 1));
  if (advSize !== 'all') query.set('size_bucket', advSize);
  if (advPolicy !== 'all') {
    const policy = state.policies.find((p) => p.value === advPolicy);
    query.set('policy_id', policy?.id ?? advPolicy);
  }
  return query.toString();
}

// Advance by calendar day, not 24 hours: local midnight can move at DST boundaries.
function dayBoundary(day: string, offset: number) {
  const date = new Date(day + 'T00:00:00');
  date.setDate(date.getDate() + offset);
  return date.toISOString();
}

function localDay(boundary: string | undefined, end = false) {
  if (!boundary) return '';
  const d = new Date(Date.parse(boundary) - Number(end));
  return [
    String(d.getFullYear()).padStart(4, '0'),
    String(d.getMonth() + 1).padStart(2, '0'),
    String(d.getDate()).padStart(2, '0'),
  ].join('-');
}

export function displayBounds(state: AppState) {
  function format(day: string, instant?: string, end = false) {
    if (!instant || Date.parse(instant) === Date.parse(dayBoundary(day, end ? 1 : 0))) return day;
    return localDay(instant) + ' ' + new Date(instant).toTimeString().slice(0, 5);
  }
  const from = format(state.advFrom, state.savedBounds?.from);
  let to = format(state.advTo, state.savedBounds?.before, true);
  if (to.includes(':') && from.slice(0, 4) === to.slice(0, 4)) {
    to = to.slice(from.slice(0, 10) === to.slice(0, 10) ? 11 : 5);
  }
  return { from, to };
}

export function savedFilters(state: AppState): Record<string, string> | null {
  if (state.nav !== 'files') return null;
  const params = new URLSearchParams(fileQuery(state));
  for (const key of ['limit', 'sort_by', 'sort_dir', 'with_tags']) params.delete(key);
  if (!Array.from(params.keys()).some((key) => key !== 'scope' && key !== 'parent_id')) return null;
  return Object.fromEntries(params);
}

export function restoreFilters(
  state: AppState,
  f: Record<string, string>,
  categories: Category[] = [],
): Partial<AppState> | null {
  const category = categories.find((item) => item.id === f.category_id) ?? null;
  const policy = state.policies.find((item) => item.id === f.policy_id);
  if ((f.category_id && !category) || (f.policy_id && !policy)) return null;
  const quick = Object.keys(quickTypes).find((key) => quickTypes[key] === f.category);
  return {
    ...emptyFileFilters,
    currentFolderId: f.parent_id ?? 'root',
    fileScope: f.scope as AppState['fileScope'],
    category,
    search: f.q ?? '',
    activeTag: f.tag ? { tag: f.tag } : f.starred === 'true' ? '★ 星标' : (quick ?? '全部'),
    // When a search crosses time zones, keep its original instants until the dates are edited.
    savedBounds: { from: f.updated_from, before: f.updated_before },
    advType: (f.type === 'office' ? 'doc' : (f.type ?? 'all')) as AppState['advType'],
    advPolicy: policy?.value ?? 'all',
    advSize: (f.size_bucket ?? 'all') as AppState['advSize'],
    advExtension: f.extension ?? '',
    advFrom: localDay(f.updated_from),
    advTo: localDay(f.updated_before, true),
  };
}

export async function browseFiles(query: URLSearchParams, signal?: AbortSignal) {
  const read = () => requestRaw<BrowseResult>('/api/v1/browse?' + query.toString(), { signal });
  try {
    return await read();
  } catch (err) {
    if (!(err instanceof ApiError && err.code === 'CURSOR_EXPIRED' && query.has('cursor')))
      throw err;
    query.delete('cursor');
    return read();
  }
}

export const folderPageSize = 10;

export function listChildFolders(parentId: string, page: number, signal?: AbortSignal) {
  const query = new URLSearchParams({
    parent_id: parentId,
    page: String(page),
    limit: String(folderPageSize),
    type: 'folder',
    sort_by: 'name',
    sort_dir: 'asc',
  });
  return browseFiles(query, signal);
}

export async function findChildFolder(
  parentId: string,
  name: string,
  signal?: AbortSignal,
): Promise<NodeDTO | null> {
  const query = new URLSearchParams({ parent_id: parentId, type: 'folder', name, limit: '1' });
  const { data } = await browseFiles(query, signal);
  return data[0] ?? null;
}

export function folderPath(id: string, page: Pick<BrowsePage, 'parents'> | null) {
  const path: Array<{ id: string; name: string }> = [];
  while (id !== 'root' && page?.parents[id]) {
    const folder = page.parents[id];
    path.push({ id, name: folder.name });
    id = folder.parent_id;
  }
  path.push({ id: 'root', name: '我的文件' });
  return path.reverse();
}

export function selectionRoots(ids: string[], state: AppState): string[] {
  const selected = new Set(ids);
  const parents = new Map(state.files.map((file) => [file.id, file.parentId]));
  return ids.filter(
    (id) => !folderPath(parents.get(id) ?? 'root', state.filePage).some((p) => selected.has(p.id)),
  );
}
