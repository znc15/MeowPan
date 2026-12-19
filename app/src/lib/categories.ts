import { useCallback, useEffect, useRef, useState } from 'react';
import { requestData, requestRaw, formatApiErrorMessage } from './api';

export type Category = { id: string; name: string; count: number };
const base = '/api/v1/categories';

export function saveCategory(name: string, id?: string) {
  return requestData<Category>(id ? base + '/' + id : base, {
    method: id ? 'PATCH' : 'POST',
    body: { name },
  });
}
export function deleteCategory(id: string) {
  return requestRaw<void>(base + '/' + id, { method: 'DELETE' });
}
export function classify(id: string, nodeIds: string[], action: 'add' | 'remove' = 'add') {
  return requestRaw<void>(base + '/' + id + '/items', {
    method: 'PATCH',
    body: { node_ids: nodeIds, action },
  });
}

export function useCategories(owner: string, trashCount: number) {
  const [result, setResult] = useState<{ owner: string; items: Category[]; error?: string }>();
  const active = useRef<AbortController | null>(null);
  const refresh = useCallback(async () => {
    if (!owner) return;
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    try {
      const items = await requestData<Category[]>(base, { signal: controller.signal });
      if (!controller.signal.aborted) setResult({ owner, items });
    } catch (e) {
      if (!controller.signal.aborted)
        setResult((prev) => ({
          owner,
          items: prev?.owner === owner ? prev.items : [],
          error: formatApiErrorMessage(e),
        }));
    }
  }, [owner]);
  useEffect(() => {
    void refresh();
    return () => active.current?.abort();
  }, [refresh, trashCount]);
  return {
    items: result?.owner === owner ? result.items : [],
    error: result?.owner === owner ? result.error : undefined,
    refresh,
  };
}
