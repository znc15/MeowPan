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
export function paint(prefs: Appearance) {
  const root = document.documentElement;
  const theme = resolved(prefs.themeMode);
  cancelAnimationFrame(unlock);
  root.classList.add('theme-switching');
  root.classList.toggle('dark', theme === 'dark');
  root.style.colorScheme = theme;
  root.style.removeProperty('background-color');
  root.dataset.seed = prefs.seed;
  root.dataset.shape = prefs.shape;
  root.dataset.density = prefs.density;
  root.lang = prefs.locale;
  unlock = requestAnimationFrame(() => {
    unlock = requestAnimationFrame(() => {
      delete root.dataset.themeInit;
      root.classList.remove('theme-switching');
    });
  });
  return theme;
}
