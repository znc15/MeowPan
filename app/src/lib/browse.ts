import { ApiError, requestRaw, type NodeDTO, type PageMeta } from './api';
import type { AppState } from './store';

export const emptyFileFilters = {
  search: '',
  category: null,
  activeTag: '全部',
  advType: 'all',
  advPolicy: 'all',
  advSize: 'all',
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

interface BrowseResult {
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
  if (scope === 'folder') {
    query.set('parent_id', state.currentFolderId);
    query.set('with_tags', 'true');
  }
  if (nav !== 'files') query.set('category', nav);
  else if (activeTag === '★ 星标') query.set('starred', 'true');
  else if (Object.hasOwn(quickTypes, activeTag)) query.set('category', quickTypes[activeTag]);
  else if (activeTag !== '全部') query.set('tag', activeTag);

  if (nav === 'files' && state.category) query.set('category_id', state.category.id);
  if (state.search.trim()) query.set('q', state.search.trim());
  if (advType !== 'all') query.set('type', advType === 'doc' ? 'office' : advType);
  if (nav === 'docs' && docFilter !== 'all') query.set('doc_type', docFilter);
  if (nav === 'media' && mediaFilter !== 'all') query.set('media_kind', mediaFilter);
  if (advSize !== 'all') query.set('size_bucket', advSize);
  if (advPolicy !== 'all') {
    const policy = state.policies.find((p) => p.value === advPolicy);
    query.set('policy_id', policy?.id ?? advPolicy);
  }
  return query.toString();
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
