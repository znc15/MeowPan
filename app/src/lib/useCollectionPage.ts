import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { formatApiErrorMessage } from './api';

export type CollectionPage<T> = {
  data: T | null;
  error: string | null;
  refresh: (page?: number) => Promise<void>;
};

// A refresh after an edit uses the current page, even when the user has moved
// since opening the dialog. Only a change of account or filters resets it.
export function useCollectionPage<T extends { page: number; all_total: number }>(
  owner: string | undefined,
  params: string,
  fetchPage: (params: string, page: number, signal: AbortSignal) => Promise<T>,
  onTotal: (total: number) => void,
): CollectionPage<T> {
  const [result, setResult] = useState<{
    owner?: string;
    params: string;
    data?: T;
    error?: string;
  }>({ owner, params });
  if (result.owner !== owner || result.params !== params) setResult({ owner, params });
  const current = useRef({ owner, params, page: 1 });
  const pending = useRef<AbortController | null>(null);
  const refresh = useCallback(
    async (page?: number) => {
      const target = current.current;
      if (!target.owner) return;
      pending.current?.abort();
      const controller = new AbortController();
      pending.current = controller;
      if (page !== undefined) {
        target.page = page;
        setResult({ owner: target.owner, params: target.params });
      }
      try {
        const result = await fetchPage(target.params, target.page, controller.signal);
        if (controller.signal.aborted) return;
        target.page = result.page;
        onTotal(result.all_total);
        setResult({ owner: target.owner, params: target.params, data: result });
      } catch (e) {
        if (!controller.signal.aborted)
          setResult({
            owner: target.owner,
            params: target.params,
            error: formatApiErrorMessage(e),
          });
      }
    },
    [fetchPage, onTotal],
  );

  useLayoutEffect(() => {
    current.current = { owner, params, page: 1 };
    if (!owner) return;
    const timer = window.setTimeout(() => void refresh(), params.includes('q=') ? 240 : 0);
    return () => {
      window.clearTimeout(timer);
      pending.current?.abort();
    };
  }, [owner, params, refresh]);
  return { data: result.data ?? null, error: result.error ?? null, refresh };
}
