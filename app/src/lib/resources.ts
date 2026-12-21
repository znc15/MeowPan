import { useCallback, useEffect, useState } from 'react';
import { ApiError, formatApiErrorMessage, type AdminQuery } from './api';
import { useApp } from './store';
import { messages, type Locale } from './i18n';
import { formatError } from './i18n/errors';

export function resourceError(locale: Locale, error: unknown) {
  if (locale === 'zh-CN') return formatApiErrorMessage(error);
  if (error instanceof Error && !(error instanceof TypeError || error instanceof ApiError))
    return error.message;
  return formatError(locale, error);
}

export function useResource<T>(load: (params: AdminQuery) => Promise<T>, params?: AdminQuery) {
  const { locale } = useApp().state;
  return useResourceWithLocale(locale, load, params);
}

export function useResourceWithLocale<T>(
  locale: Locale,
  load: (params: AdminQuery) => Promise<T>,
  params?: AdminQuery,
) {
  const [version, setVersion] = useState(0);
  const reload = useCallback(() => setVersion((v) => v + 1), []);
  const [result, setResult] = useState<{ key: string; data?: T; error?: unknown }>();
  const key = JSON.stringify([version, params]);
  useEffect(() => {
    let active = true;
    load(params ?? {})
      .then((data) => {
        if (active) setResult({ key, data });
      })
      .catch((e) => {
        if (active) setResult({ key, error: e });
      });
    return () => {
      active = false;
    };
  }, [key, load, params]);
  return {
    data: key === result?.key ? result.data : undefined,
    error:
      key === result?.key && 'error' in result ? resourceError(locale, result.error) : undefined,
    reload,
  };
}

export function useKeepPrevious<T>(value: T | undefined, resetKey?: string): T | undefined {
  const [cache, setCache] = useState<{ value?: T; resetKey?: string }>({ value, resetKey });
  if (cache.resetKey !== resetKey) {
    setCache({ value, resetKey });
    return value;
  }
  if (value !== undefined && value !== cache.value) {
    setCache({ value, resetKey });
    return value;
  }
  return value ?? cache.value;
}

export function useAction() {
  const {
    toast,
    state: { locale },
  } = useApp();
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
      setError(locale === 'zh-CN' && fields.length ? fields.join(' / ') : resourceError(locale, e));
    } finally {
      setBusy(false);
    }
  }
  return { busy, error, run };
}
function formatters(locale: Locale) {
  return {
    time: new Intl.DateTimeFormat(locale, {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    }),
    size: new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }),
    price: new Intl.NumberFormat(locale, { style: 'currency', currency: 'CNY' }),
  };
}
const formats = new Map<Locale, ReturnType<typeof formatters>>();
function getFmt(locale: Locale) {
  let fmt = formats.get(locale);
  if (!fmt) {
    fmt = formatters(locale);
    formats.set(locale, fmt);
  }
  return fmt;
}

export function when(raw?: string | null, locale: Locale = 'zh-CN') {
  const time = raw ? Date.parse(raw) : NaN;
  return Number.isNaN(time)
    ? (messages[locale] ?? messages['en-US']).noData
    : getFmt(locale).time.format(time);
}
export function bytes(raw?: string | null, locale: Locale = 'zh-CN') {
  if (raw == null || raw === '') return (messages[locale] ?? messages['en-US']).noData;
  let n = Number(raw),
    i = 0;
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB', 'EB'];
  while (n >= 1000 && i < units.length - 1) {
    n /= 1000;
    i++;
  }
  return getFmt(locale).size.format(n) + ' ' + units[i];
}

export const value = (form: FormData, key: string) => String(form.get(key) ?? '').trim();

export const money = (cents: number, locale: Locale = 'zh-CN') =>
  getFmt(locale).price.format(cents / 100);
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
