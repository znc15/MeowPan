import { animateLocale, prefersReducedMotion } from './motion';
import './appearance.css';

export type SupportedLocale =
  'zh-CN' | 'zh-TW' | 'en-US' | 'ja-JP' | 'fr-FR' | 'de-DE' | 'ko-KR' | 'es-ES';

export interface LocaleOption {
  code: SupportedLocale;
  nativeLabel: string;
  shortLabel: string;
  htmlLang: string;
}

export const SUPPORTED_LOCALES: readonly LocaleOption[] = [
  { code: 'zh-CN', nativeLabel: '简体中文', shortLabel: '简中', htmlLang: 'zh-CN' },
  { code: 'zh-TW', nativeLabel: '繁體中文', shortLabel: '繁中', htmlLang: 'zh-TW' },
  { code: 'en-US', nativeLabel: 'English', shortLabel: 'EN', htmlLang: 'en' },
  { code: 'ja-JP', nativeLabel: '日本語', shortLabel: '日本語', htmlLang: 'ja' },
  { code: 'fr-FR', nativeLabel: 'Français', shortLabel: 'FR', htmlLang: 'fr' },
  { code: 'de-DE', nativeLabel: 'Deutsch', shortLabel: 'DE', htmlLang: 'de' },
  { code: 'ko-KR', nativeLabel: '한국어', shortLabel: '한국어', htmlLang: 'ko' },
  { code: 'es-ES', nativeLabel: 'Español', shortLabel: 'ES', htmlLang: 'es' },
] as const;

const LOCALE_SET = new Set<string>(SUPPORTED_LOCALES.map((item) => item.code));

export function isSupportedLocale(value: unknown): value is SupportedLocale {
  return typeof value === 'string' && LOCALE_SET.has(value);
}

export function isNonChineseLocale(locale: SupportedLocale): boolean {
  return locale !== 'zh-CN' && locale !== 'zh-TW';
}

export function pickLocale<T>(
  locale: SupportedLocale,
  table: Partial<Record<SupportedLocale, T>> & { 'zh-CN': T; 'en-US': T },
): T {
  return table[locale] ?? (locale === 'zh-TW' ? table['zh-CN'] : table['en-US']);
}

export function normalizeLocale(
  value: unknown,
  fallback: SupportedLocale = 'zh-CN',
): SupportedLocale {
  if (isSupportedLocale(value)) return value;
  if (typeof value !== 'string') return fallback;
  const lower = value.trim().toLowerCase();
  if (!lower) return fallback;
  if (lower.startsWith('zh-tw') || lower.startsWith('zh-hk') || lower.startsWith('zh-hant'))
    return 'zh-TW';
  if (lower.startsWith('zh')) return 'zh-CN';
  if (lower.startsWith('ja')) return 'ja-JP';
  if (lower.startsWith('fr')) return 'fr-FR';
  if (lower.startsWith('de')) return 'de-DE';
  if (lower.startsWith('ko')) return 'ko-KR';
  if (lower.startsWith('es')) return 'es-ES';
  if (lower.startsWith('en')) return 'en-US';
  return fallback;
}

export interface Appearance {
  themeMode: 'light' | 'dark' | 'system';
  seed: 'blue' | 'sage' | 'terracotta' | 'violet' | 'amber' | 'rose';
  shape: 'crisp' | 'standard' | 'expressive';
  density: 'comfortable' | 'compact';
  locale: SupportedLocale;
  railMode: boolean;
  desktopNotifications: boolean;
}
const defaults: Appearance = {
  themeMode: 'system',
  seed: 'blue',
  shape: 'standard',
  density: 'comfortable',
  railMode: false,
  locale: 'zh-CN',
  desktopNotifications: false,
};
export const prefKey = 'meowpan_prefs_v1';
export const legacyKey = 'meowpan_ui_prefs_v1';
export const scheme = window.matchMedia('(prefers-color-scheme: dark)');
export function resolved(mode: Appearance['themeMode']) {
  return mode === 'system' ? (scheme.matches ? 'dark' : 'light') : mode;
}

export function parsePrefs(raw: Record<string, unknown> = {}, base = defaults): Appearance {
  const theme = raw.themeMode ?? raw.theme;
  const rail = raw.rail_mode ?? raw.railMode;
  const desktopNotif = raw.desktop_notifications ?? raw.desktopNotifications;
  return {
    themeMode: theme === 'light' || theme === 'dark' || theme === 'system' ? theme : base.themeMode,
    seed:
      typeof raw.seed === 'string' &&
      ['blue', 'sage', 'terracotta', 'violet', 'amber', 'rose'].includes(raw.seed)
        ? (raw.seed as Appearance['seed'])
        : base.seed,
    shape:
      raw.shape === 'standard' || raw.shape === 'crisp' || raw.shape === 'expressive'
        ? raw.shape
        : base.shape,
    density:
      raw.density === 'compact' || raw.density === 'comfortable' ? raw.density : base.density,
    railMode: typeof rail === 'boolean' ? rail : base.railMode,
    locale: normalizeLocale(raw.locale, base.locale),
    desktopNotifications:
      typeof desktopNotif === 'boolean' ? desktopNotif : base.desktopNotifications,
  };
}

export function loadPrefs(): Appearance {
  try {
    return parsePrefs(
      JSON.parse(localStorage.getItem(prefKey) || localStorage.getItem(legacyKey) || '{}') ?? {},
    );
  } catch {
    return defaults;
  }
}

export function savePrefs(prefs: Appearance) {
  try {
    localStorage.setItem(prefKey, JSON.stringify({ ...prefs, theme: prefs.themeMode }));
  } catch {
    /* Private browsing can disable local storage. */
  }
}

let unlock = 0;
let clearColors = 0;
let requestedTheme: 'light' | 'dark' | undefined;

function paintTheme(theme: 'light' | 'dark', instant: boolean) {
  const root = document.documentElement;
  cancelAnimationFrame(unlock);
  clearTimeout(clearColors);
  root.classList.toggle('theme-switching', instant);
  root.classList.toggle('mp-theme-colors', !instant);
  if (!instant)
    clearColors = window.setTimeout(() => root.classList.remove('mp-theme-colors'), 250);
  root.classList.toggle('dark', theme === 'dark');
  root.style.colorScheme = theme;
  root.style.removeProperty('background-color');
  unlock = requestAnimationFrame(() => {
    unlock = requestAnimationFrame(() => {
      delete root.dataset.themeInit;
      root.classList.remove('theme-switching');
    });
  });
}

export function paint(prefs: Appearance) {
  const root = document.documentElement;
  const theme = resolved(prefs.themeMode);
  const changed = theme !== requestedTheme;
  const initializing =
    !requestedTheme ||
    root.dataset.themeInit ||
    document.querySelector('.adm-gate[aria-busy="true"]');
  const animate = !initializing && !document.hidden && !prefersReducedMotion();
  requestedTheme = theme;

  if (changed) root.classList.remove('mp-theme-fade');
  if (changed && animate && document.startViewTransition) {
    // Fade only the old snapshot so the live controls stay interactive.
    const transition = document.startViewTransition(() => {
      if (requestedTheme !== theme) return;
      paintTheme(theme, true);
      root.classList.add('mp-theme-fade');
    });
    void transition.finished.then(() => {
      if (requestedTheme === theme) root.classList.remove('mp-theme-fade');
    });
  } else if (changed || initializing || root.dataset.seed !== prefs.seed) {
    paintTheme(theme, !changed || !animate);
  }
  if (animate && root.lang !== prefs.locale) animateLocale();
  root.dataset.seed = prefs.seed;
  root.dataset.shape = prefs.shape;
  root.dataset.density = prefs.density;
  root.lang = prefs.locale;
  return theme;
}
