import type { Locale, Messages } from '../index';
import type { BillingCopy } from '../billing';

export type ExtraLocale = Exclude<Locale, 'zh-CN' | 'en-US'>;

export interface LocalePack {
  ui: Messages;
  billing: BillingCopy;
}

const loaders: Record<ExtraLocale, () => Promise<LocalePack>> = {
  'zh-TW': () => import('./zhTW').then((m) => ({ ui: m.zhTW, billing: m.zhTWBilling })),
  'ja-JP': () => import('./ja').then((m) => ({ ui: m.ja, billing: m.jaBilling })),
  'fr-FR': () => import('./fr').then((m) => ({ ui: m.fr, billing: m.frBilling })),
  'de-DE': () => import('./de').then((m) => ({ ui: m.de, billing: m.deBilling })),
  'ko-KR': () => import('./ko').then((m) => ({ ui: m.ko, billing: m.koBilling })),
  'es-ES': () => import('./es').then((m) => ({ ui: m.es, billing: m.esBilling })),
};

const loaded = new Map<ExtraLocale, LocalePack>();
const pending = new Map<ExtraLocale, Promise<boolean>>();
const listeners = new Set<(locale: ExtraLocale, pack: LocalePack) => void>();
let revision = 0;

export function isExtraLocale(locale: Locale): locale is ExtraLocale {
  return Object.hasOwn(loaders, locale);
}

export function getLoadedLocalePack(locale: Locale): LocalePack | undefined {
  return isExtraLocale(locale) ? loaded.get(locale) : undefined;
}

export function getLocaleRevision(): number {
  return revision;
}

export function onLocaleLoaded(
  listener: (locale: ExtraLocale, pack: LocalePack) => void,
): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function ensureLocaleLoaded(locale: Locale): Promise<boolean> {
  if (!isExtraLocale(locale) || loaded.has(locale)) {
    return Promise.resolve(false);
  }
  const existing = pending.get(locale);
  if (existing) return existing;
  const task = Promise.all([loaders[locale](), import('../billing')])
    .then(([pack, billingMod]) => {
      loaded.set(locale, pack);
      billingMod.setBillingMessages(locale, pack.billing);
      revision += 1;
      for (const listener of listeners) {
        listener(locale, pack);
      }
      return true;
    })
    .catch(() => false)
    .finally(() => {
      pending.delete(locale);
    });
  pending.set(locale, task);
  return task;
}
