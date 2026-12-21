import { useCallback, useLayoutEffect, useRef, type Dispatch, type SetStateAction } from 'react';
import { formatApiErrorMessage, type NodeDTO } from './api';
import { browseFiles, fileQuery, type BrowsePage } from './browse';
import { getBrowseCache, getBrowseCacheEpoch, setBrowseCache } from './browseCache';
import type { AppState } from './store';
import type { FileItem, StoragePolicy } from './types';

type Change = 'query' | 'page' | 'refresh';

function browseContextKey(s: AppState): string {
  return `${s.user.id ?? ''}\0${s.nav}\0${s.currentFolderId}\0${s.category?.id ?? ''}`;
}

export function useFileListing(
  state: AppState,
  setState: Dispatch<SetStateAction<AppState>>,
  mapNode: (node: NodeDTO, policies: StoragePolicy[]) => FileItem,
) {
  const current = useRef(state);
  const pending = useRef<AbortController | null>(null);
  const lastContext = useRef<string>('');
  const location = useRef<{ page: BrowsePage; id: string; query: string; select: boolean } | null>(
    null,
  );
  const query = fileQuery(state);
  const owner = state.user.id;
  const target = state.fileTarget;
  useLayoutEffect(() => {
    current.current = state;
  }, [state]);

  const load = useCallback(
    async (change: Change, position?: number | string | null) => {
      const snapshot = current.current;
      const params = fileQuery(snapshot);
      if (!params) return;
      const requested = snapshot.fileTarget;
      const controller = new AbortController();
      pending.current?.abort();
      pending.current = controller;
      const { signal } = controller;
      const search = new URLSearchParams(params);
      if (requested) search.set('locate_id', requested.id);
      else if (typeof position === 'number') search.set('page', String(position));
      else if (position) search.set('cursor', position);

      const userId = snapshot.user.id ?? '';
      const cacheKey = !requested ? search.toString() : '';
      const nextContext = browseContextKey(snapshot);
      const contextChanged = Boolean(lastContext.current && lastContext.current !== nextContext);
      lastContext.current = nextContext;

      // Instant 0ms paint from bounded SWR cache when returning to a recently visited folder/query.
      const cached = change === 'query' && cacheKey ? getBrowseCache(userId, cacheKey) : null;
      if (cached) {
        const cachedFiles = cached.data.map((node) => mapNode(node, current.current.policies));
        const visible = new Set(cachedFiles.map((file) => file.id));
        setState((prev) => {
          if (prev.user.id !== snapshot.user.id || fileQuery(prev) !== params) return prev;
          const inspected = prev.inspectedId;
          return {
            ...prev,
            files: cachedFiles,
            filePage: cached.page,
            loadingFiles: false,
            filesError: null,
            selectedIds: new Set([...prev.selectedIds].filter((id) => visible.has(id))),
            inspectedId:
              inspected && visible.has(inspected) ? inspected : (cachedFiles[0]?.id ?? null),
          };
        });
      } else if (change === 'query' && contextChanged) {
        // Switching folders/views on cache miss shows the target skeleton immediately without stale-folder bleed.
        setState((prev) => ({
          ...prev,
          files: [],
          filePage: null,
          loadingFiles: true,
          filesError: null,
          selectedIds: new Set<string>(),
          inspectedId: null,
        }));
      } else {
        setState((prev) => ({ ...prev, loadingFiles: true, filesError: null }));
      }

      const cacheEpoch = getBrowseCacheEpoch();
      try {
        const result = await browseFiles(search, signal);
        if (signal.aborted) return;
        pending.current = null;
        if (cacheKey) {
          setBrowseCache(userId, cacheKey, result, cacheEpoch);
        }
        if (requested)
          location.current = {
            page: result.page,
            id: requested.id,
            query: params,
            select: requested.select,
          };
        const files = result.data.map((node) => mapNode(node, current.current.policies));
        const visible = new Set(files.map((file) => file.id));
        const changedPage = snapshot.filePage?.offset !== result.page.offset;
        setState((prev) => {
          if (signal.aborted || prev.user.id !== snapshot.user.id || fileQuery(prev) !== params)
            return prev;
          const inspected = requested?.id ?? prev.inspectedId;
          return {
            ...prev,
            files,
            filePage: result.page,
            fileTarget: null,
            loadingFiles: false,
            filesError: null,
            selectedIds:
              requested?.select && visible.has(requested.id)
                ? new Set([requested.id])
                : change === 'page'
                  ? new Set<string>()
                  : new Set([...prev.selectedIds].filter((id) => visible.has(id))),
            inspectedId: inspected && visible.has(inspected) ? inspected : (files[0]?.id ?? null),
          };
        });
        if (!requested && !cached && (change !== 'refresh' || changedPage)) {
          document.getElementById('content-scroll')?.scrollTo(0, 0);
        }
      } catch (err) {
        if (!signal.aborted)
          setState((prev) => ({
            ...prev,
            loadingFiles: false,
            filesError: formatApiErrorMessage(err),
          }));
      }
    },
    [setState, mapNode],
  );

  useLayoutEffect(() => {
    // Clearing the target after a successful lookup commits the requested page.
    const located = location.current;
    location.current = null;
    if (!target && located?.query === query && located.page === current.current.filePage) {
      const card = document.querySelector<HTMLElement>(
        '#main-content [data-file-id="' + CSS.escape(located.id) + '"]',
      );
      card?.scrollIntoView({ block: 'center' });
      if (located.select && !document.querySelector('#modal-root:not(.hidden)')) {
        card?.focus({ preventScroll: true });
      }
      return;
    }
    if (!query) {
      lastContext.current = '';
      if (current.current.filePage || current.current.loadingFiles || current.current.fileTarget) {
        setState((prev) => ({
          ...prev,
          files: [],
          filePage: null,
          fileTarget: null,
          loadingFiles: false,
          filesError: null,
          inspectedId: null,
          selectedIds: new Set<string>(),
        }));
      }
      return;
    }
    setState((prev) => ({
      ...prev,
      filesError: null,
    }));
    const timer = window.setTimeout(
      () => void load('query'),
      current.current.search.trim() ? 220 : 0,
    );
    return () => {
      window.clearTimeout(timer);
    };
  }, [query, owner, target, load, setState]);
  useLayoutEffect(() => () => pending.current?.abort(), [query, owner, target]);

  const refreshFiles = useCallback(() => load('refresh', current.current.filePage?.cursor), [load]);
  const turnFilePage = useCallback((page: number) => load('page', page), [load]);
  return { refreshFiles, turnFilePage };
}
