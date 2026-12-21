const started = new Set<string>();

interface NetworkInformationLike {
  saveData?: boolean;
}

export function shouldPrefetch(): boolean {
  if (typeof navigator === 'undefined') return false;
  if (navigator.onLine === false) return false;
  const conn = (navigator as Navigator & { connection?: NetworkInformationLike }).connection;
  if (conn?.saveData) return false;
  return true;
}

export function prefetch(key: string, loader: () => Promise<unknown>): void {
  if (started.has(key) || !shouldPrefetch()) return;
  started.add(key);
  void loader().catch(() => {
    started.delete(key);
  });
}

export function prefetchProps(key: string, loader: () => Promise<unknown>) {
  const trigger = () => prefetch(key, loader);
  return {
    onPointerEnter: trigger,
    onFocus: trigger,
  };
}
