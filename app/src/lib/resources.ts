import { useCallback, useEffect, useState } from 'react';
import { ApiError, formatApiErrorMessage, type AdminQuery } from './api';
import { useApp } from './store';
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
      const fields = e instanceof ApiError ? Object.values(e.fieldErrors ?? {}) : [];
      setError(fields.length ? fields.join(' / ') : formatApiErrorMessage(e));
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

export const value = (form: FormData, key: string) => String(form.get(key) ?? '').trim();

export const money = (cents: number) =>
  new Intl.NumberFormat('zh-CN', { style: 'currency', currency: 'CNY' }).format(cents / 100);
export const taskNames: Record<string, string> = {
  file_copy: '文件复制',
  share_save: '分享转存',
  offline_download: '离线下载',
  compress: '在线压缩',
  extract: '在线解压',
  policy_batch: '存储迁移与导入',
};
export const orderLabels = {
  pending: '待支付',
  paid: '已支付',
  refunded: '已退款',
  canceled: '已取消',
  expired: '已过期',
};
export const cycleLabels = { monthly: '月付', yearly: '年付', once: '一次性' };
export const expiry = (data: FormData) => {
  const date = value(data, 'expires_at');
  return date ? new Date(date).toISOString() : undefined;
};
