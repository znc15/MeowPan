import { useCallback, useEffect, useState } from 'react';
import { api, formatApiErrorMessage, type AdminQuery } from '../../lib/api';
import { useApp } from '../../lib/store';

export const admin = api.admin;
export type Query = Record<string, string>;
export function useQuery(initial: Query = {}) {
  const [params, setParams] = useState<Query>(initial);
  const change = (name: string, value: string) =>
    setParams((prev) => {
      const next = { ...prev, [name]: value };
      if (name !== 'page') delete next.page;
      return next;
    });
  return { params, change, reset: () => setParams(initial) };
}
export type Filters = ReturnType<typeof useQuery>;
export function useResource<T>(load: (params: AdminQuery) => Promise<T>, params?: AdminQuery) {
  const [version, setVersion] = useState(0);
  const reload = useCallback(() => setVersion((v) => v + 1), []);
  const [result, setResult] = useState<{ key: string; data?: T; error?: string }>();
  const key = JSON.stringify([version, params]);
  useEffect(() => {
    let active = true;
    load(params ?? {})
      .then((data) => {
        if (active) setResult({ key, data });
      })
      .catch((e) => {
        if (active) setResult({ key, error: formatApiErrorMessage(e) });
      });
    return () => {
      active = false;
    };
  }, [key, load, params]);
  return {
    data: key === result?.key ? result.data : undefined,
    error: key === result?.key ? result.error : undefined,
    reload,
  };
}

export function useAction() {
  const { toast } = useApp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function run(action: () => Promise<unknown>, message: string, done?: () => void) {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await action();
      if (message) toast(message, 'success');
      done?.();
    } catch (e) {
      setError(formatApiErrorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return { busy, error, run };
}
export function when(raw?: string | null) {
  if (!raw) return '暂无数据';
  return new Date(raw).toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}
export function bytes(raw?: string | null) {
  if (raw == null || raw === '') return '暂无数据';
  let n = Number(raw),
    i = 0;
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB', 'EB'];
  while (n >= 1000 && i < units.length - 1) {
    n /= 1000;
    i++;
  }
  return n.toLocaleString('zh-CN', { maximumFractionDigits: 2 }) + ' ' + units[i];
}
export function changed<T extends object>(before: T, after: Partial<T>): Partial<T> {
  const delta: Partial<T> = {};
  for (const key in after) if (before[key] !== after[key]) delta[key] = after[key];
  return delta;
}
export const value = (form: FormData, key: string) => String(form.get(key) ?? '').trim();
