import { animateLocale, prefersReducedMotion } from './motion';
import './appearance.css';

export interface Appearance {
  themeMode: 'light' | 'dark' | 'system';
  seed: 'blue' | 'sage' | 'terracotta' | 'violet' | 'amber' | 'rose';
  shape: 'crisp' | 'standard' | 'expressive';
  density: 'comfortable' | 'compact';
  locale: 'zh-CN' | 'en-US';
  railMode: boolean;
}
const defaults: Appearance = {
  themeMode: 'system',
  seed: 'blue',
  shape: 'standard',
  density: 'comfortable',
  railMode: false,
  locale: 'zh-CN',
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
    locale: raw.locale === 'en-US' || raw.locale === 'zh-CN' ? raw.locale : base.locale,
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
