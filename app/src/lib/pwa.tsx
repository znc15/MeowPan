import { useEffect, useLayoutEffect, useState, useSyncExternalStore } from 'react';
import { Icon } from '../components/ui/Icon';
import { loadPrefs, paint, resolved, savePrefs, scheme } from './appearance';
import {
  ensureLocaleLoaded,
  getLocaleRevision,
  messages,
  onLocaleLoaded,
  type Locale,
} from './i18n';
import { LanguageButton, ThemeSwitch } from './i18n/AppearanceButtons';

interface InstallEvent extends Event {
  prompt(): Promise<void>;
}

let promptEvent: InstallEvent | null = null;
const listeners = new Set<() => void>();

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function setPrompt(value: InstallEvent | null) {
  promptEvent = value;
  listeners.forEach((listener) => listener());
}

export function registerAppShell() {
  if (!import.meta.env.PROD || !window.isSecureContext || !('serviceWorker' in navigator)) return;
  if (!window.matchMedia('(display-mode: standalone)').matches) {
    window.addEventListener('beforeinstallprompt', (event) => {
      event.preventDefault();
      setPrompt(event as InstallEvent);
    });
    window.addEventListener('appinstalled', () => setPrompt(null));
  }

  // Vite emits the entry script, vendor chunks and stylesheet. Their filenames version the shell together.
  const css = document.querySelector<HTMLLinkElement>(
    'link[rel="stylesheet"][href^="/assets/index-"]',
  );
  if (!css) return;
  const entry = new URL(import.meta.url).pathname;
  const assets = new URLSearchParams({
    js: entry,
    css: new URL(css.href).pathname,
  });
  for (const link of document.querySelectorAll<HTMLLinkElement>(
    'link[rel="modulepreload"][href^="/assets/"]',
  )) {
    const path = new URL(link.href).pathname;
    if (path !== entry && /^\/assets\/[\w-]+\.js$/.test(path)) assets.append('chunk', path);
  }
  void navigator.serviceWorker
    .register('/meowpan-sw.js?' + assets, { updateViaCache: 'none' })
    .catch(() => console.warn('MeowPan offline shell unavailable'));
}

export function InstallButton({ locale }: { locale: Locale }) {
  const prompt = useSyncExternalStore(subscribe, () => promptEvent);
  const [failed, setFailed] = useState(false);
  if (!prompt)
    return failed ? (
      <span className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]" role="alert">
        {messages[locale].errors.install}
      </span>
    ) : null;
  return (
    <button
      type="button"
      className="md-btn-tonal md-ripple inline-flex h-11 items-center justify-center gap-2 rounded-full px-5 text-[15px] font-semibold"
      onClick={async () => {
        setPrompt(null);
        setFailed(false);
        try {
          await prompt.prompt();
        } catch {
          setFailed(true);
        }
      }}
    >
      <Icon name="app-window" className="h-4 w-4" />
      {messages[locale].pwa.install}
    </button>
  );
}

function subscribeScheme(listener: () => void) {
  scheme.addEventListener('change', listener);
  return () => scheme.removeEventListener('change', listener);
}

export function OfflineShell() {
  const [prefs, setPrefs] = useState(loadPrefs);
  const [, setLocaleRev] = useState(getLocaleRevision);
  const t = messages[prefs.locale].pwa;
  const dark = useSyncExternalStore(subscribeScheme, () => resolved(prefs.themeMode) === 'dark');
  useLayoutEffect(() => {
    paint(prefs);
  }, [prefs, dark]);
  useEffect(() => {
    savePrefs(prefs);
  }, [prefs]);
  useEffect(() => {
    let active = true;
    const sync = () => {
      if (active) setLocaleRev(getLocaleRevision());
    };
    const off = onLocaleLoaded(sync);
    sync();
    void ensureLocaleLoaded(prefs.locale);
    return () => {
      active = false;
      off();
    };
  }, [prefs.locale]);

  useEffect(() => {
    const reload = () => window.location.reload();
    window.addEventListener('online', reload);
    return () => window.removeEventListener('online', reload);
  }, []);

  return (
    <div id="offline-shell" className="md-shell flex min-h-dvh flex-col p-3">
      <header className="flex h-14 items-center gap-2 px-2">
        <div className="md-ctrl grid h-10 w-10 place-items-center bg-[var(--md-primary)] text-[var(--md-on-primary)]">
          <Icon name="cloud" className="h-5 w-5" />
        </div>
        <span className="md-text mr-auto text-[15px] font-semibold">MeowPan</span>
        <LanguageButton
          locale={prefs.locale}
          onChange={(locale) => setPrefs({ ...prefs, locale })}
        />
        <ThemeSwitch
          id="offline-theme-btn"
          locale={prefs.locale}
          dark={dark}
          onClick={() => setPrefs({ ...prefs, themeMode: dark ? 'light' : 'dark' })}
        />
      </header>
      <main className="md-sheet grid flex-1 place-items-center rounded-[24px] p-6 text-center">
        <div>
          <div className="md-container mx-auto grid h-16 w-16 place-items-center rounded-[20px] text-[var(--md-primary)]">
            <Icon name="cloud-off" className="h-8 w-8" />
          </div>
          <h1 className="md-text mt-5 text-[24px] font-semibold">{t.offline}</h1>
          <p className="md-text-variant mt-2 text-[15px]">{t.resume}</p>
          <button
            type="button"
            onClick={() => window.location.reload()}
            className="md-btn-filled mt-6 inline-flex h-11 items-center gap-2 rounded-full px-5 text-[15px] font-semibold"
          >
            <Icon name="refresh-cw" className="h-4 w-4" />
            {t.retry}
          </button>
        </div>
      </main>
    </div>
  );
}
