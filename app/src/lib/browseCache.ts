import type { BrowseResult } from './browse';

const MAX_ENTRIES = 24;
const TTL_MS = 30_000;

interface CacheEntry {
  value: BrowseResult;
  storedAt: number;
}

const cache = new Map<string, CacheEntry>();
let epoch = 0;

function makeKey(userId: string, queryKey: string): string {
  return `${userId}\0${queryKey}`;
}

export function getBrowseCacheEpoch(): number {
  return epoch;
}

export function getBrowseCache(userId: string, queryKey: string): BrowseResult | null {
  if (!userId || !queryKey) return null;
  const key = makeKey(userId, queryKey);
  const entry = cache.get(key);
  if (!entry) return null;
  if (Date.now() - entry.storedAt > TTL_MS) {
    cache.delete(key);
    return null;
  }
  // Refresh LRU recency.
  cache.delete(key);
  cache.set(key, entry);
  return entry.value;
}

export function setBrowseCache(
  userId: string,
  queryKey: string,
  value: BrowseResult,
  expectedEpoch: number,
): void {
  if (!userId || !queryKey || expectedEpoch !== epoch) return;
  const key = makeKey(userId, queryKey);
  cache.delete(key);
  cache.set(key, { value, storedAt: Date.now() });
  while (cache.size > MAX_ENTRIES) {
    const oldest = cache.keys().next().value;
    if (oldest === undefined) break;
    cache.delete(oldest);
  }
}

export function invalidateBrowseCache(): void {
  epoch++;
  cache.clear();
}
