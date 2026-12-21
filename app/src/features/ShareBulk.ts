import { ApiError, requestData } from '../lib/api';
import { formatDateTime, type Locale } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import type { Share } from '../lib/types';
import { isNonChineseLocale } from '../lib/appearance';

export const BULK_CONCURRENCY = 3;

export type BulkKind = 'expiry' | 'revoke';
export type BulkExpiryBody = { expires_in_days: number } | { expires_at: string };

export interface BulkFailure {
  share: Share;
  error: string;
}

export interface BulkJobView {
  kind: BulkKind;
  retrying: boolean;
  total: number;
  done: number;
  succeeded: number;
  failures: BulkFailure[];
  running: boolean;
  paused: boolean;
  payload?: BulkExpiryBody;
}

export function isShareExpired(share: Share, at: number): boolean {
  if (!share.expiresAt) return false;
  const expires = Date.parse(share.expiresAt);
  return Number.isFinite(expires) && expires <= at;
}

const CODE_QUERY_KEYS = ['code', 'pwd', 'password', 'extract_code'];

export function bulkLinkUrl(share: Share): string | null {
  if (!share.url) return null;
  try {
    const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost';
    const url = new URL(share.url, origin);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
    for (const key of CODE_QUERY_KEYS) url.searchParams.delete(key);
    url.hash = '';
    return url.toString();
  } catch {
    return null;
  }
}

export function isShareCopyable(share: Share, at: number): boolean {
  return !share.revokedAt && !isShareExpired(share, at) && !!bulkLinkUrl(share);
}

export function bulkFailureMessage(locale: Locale, error: unknown): string {
  const en = isNonChineseLocale(locale);
  if (error instanceof ApiError) {
    if (error.status === 404) {
      return en ? 'Link was revoked or no longer exists' : '分享已撤销或不存在';
    }
    const limit = error.params?.source_expires_at;
    if (typeof limit === 'string') {
      const time = formatDateTime(locale, limit);
      return en
        ? `Choose a time no later than the original link’s expiry: ${time}`
        : `请将到期时间设在原分享期限内（最晚 ${time}）`;
    }
    if (error.code === 'VERSION_CONFLICT' || error.status === 409) {
      return en ? 'Link changed. Retry again.' : '分享已变更，请重试';
    }
  }
  return formatError(locale, error);
}

export async function updateShareExpiry(
  share: Share,
  body: BulkExpiryBody,
): Promise<string | null> {
  const result = await requestData<{ expires_at: string | null }>(
    `/api/v1/shares/${encodeURIComponent(share.id)}/expiry`,
    {
      method: 'PATCH',
      body: {
        current_expires_at: share.expiresAt ?? null,
        ...body,
      },
    },
  );
  return result.expires_at ?? null;
}

export function localMinuteValue(date: Date): string {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}
