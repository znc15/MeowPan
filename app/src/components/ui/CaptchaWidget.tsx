import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react';
import { RefreshCw, ShieldCheck } from 'lucide-react';
import type {
  CaptchaProvider,
  CaptchaScene,
  CaptchaSubmission,
  PublicCaptchaConfig,
} from '../../lib/api';
import { isNonChineseLocale, normalizeLocale } from '../../lib/appearance';
import { SkeletonBox } from './Skeleton';
import './captcha-widget.css';

interface TurnstileApi {
  render: (
    container: HTMLElement,
    options: {
      sitekey: string;
      theme?: 'light' | 'dark' | 'auto';
      action?: string;
      language?: string;
      callback?: (token: string) => void;
      'expired-callback'?: () => void;
      'error-callback'?: () => void;
    },
  ) => string;
  reset: (widgetId?: string) => void;
  remove: (widgetId?: string) => void;
}

interface GeeTestInstance {
  appendTo: (container: HTMLElement | string) => void;
  getValidate: () =>
    | {
        lot_number?: string;
        captcha_output?: string;
        pass_token?: string;
        gen_time?: string;
      }
    | false
    | undefined;
  onReady?: (cb: () => void) => void;
  onSuccess: (cb: () => void) => void;
  onError?: (cb: () => void) => void;
  onClose?: (cb: () => void) => void;
  reset?: () => void;
  destroy?: () => void;
}

interface GrecaptchaApi {
  ready: (cb: () => void) => void;
  render: (
    container: HTMLElement,
    options: {
      sitekey: string;
      theme?: 'light' | 'dark';
      callback?: (token: string) => void;
      'expired-callback'?: () => void;
      'error-callback'?: () => void;
    },
  ) => number;
  reset: (widgetId?: number) => void;
  execute: (sitekey: string, options: { action: string }) => Promise<string>;
}

interface HCaptchaApi {
  render: (
    container: HTMLElement,
    options: {
      sitekey: string;
      theme?: 'light' | 'dark';
      callback?: (token: string) => void;
      'expired-callback'?: () => void;
      'error-callback'?: () => void;
    },
  ) => string | number;
  reset: (widgetId?: string | number) => void;
  remove?: (widgetId?: string | number) => void;
}

declare global {
  interface Window {
    turnstile?: TurnstileApi;
    initGeetest4?: (
      config: {
        captchaId: string;
        product?: string;
        language?: string;
      },
      handler: (captchaObj: GeeTestInstance) => void,
    ) => void;
    grecaptcha?: GrecaptchaApi;
    hcaptcha?: HCaptchaApi;
  }
}

export interface CaptchaWidgetHandle {
  reset: () => void;
  execute: () => Promise<CaptchaSubmission | null>;
}

export interface CaptchaWidgetProps {
  config?: PublicCaptchaConfig;
  scene: CaptchaScene;
  theme: 'light' | 'dark';
  locale: string;
  onChange: (value: CaptchaSubmission | null) => void;
  error?: string;
  id?: string;
}

export function isCaptchaRequired(
  config: PublicCaptchaConfig | undefined,
  scene: CaptchaScene,
): boolean {
  return Boolean(
    config &&
    config.provider &&
    config.provider !== 'none' &&
    config.site_key?.trim() &&
    config.scenes?.[scene],
  );
}

const scriptCache = new Map<string, Promise<void>>();

function loadExternalScript(src: string): Promise<void> {
  const cached = scriptCache.get(src);
  if (cached) return cached;
  const existing = document.querySelector<HTMLScriptElement>(`script[src="${src}"]`);
  if (existing?.dataset.mpLoaded === '1') {
    const resolved = Promise.resolve();
    scriptCache.set(src, resolved);
    return resolved;
  }
  const promise = new Promise<void>((resolve, reject) => {
    const script = existing ?? document.createElement('script');
    const cleanup = () => {
      script.removeEventListener('load', onLoad);
      script.removeEventListener('error', onError);
    };
    const onLoad = () => {
      script.dataset.mpLoaded = '1';
      cleanup();
      resolve();
    };
    const onError = () => {
      cleanup();
      scriptCache.delete(src);
      if (!existing) script.remove();
      reject(new Error('Failed to load CAPTCHA script'));
    };
    script.addEventListener('load', onLoad);
    script.addEventListener('error', onError);
    if (!existing) {
      script.src = src;
      script.async = true;
      script.defer = true;
      document.head.appendChild(script);
    }
  });
  scriptCache.set(src, promise);
  return promise;
}

function geetestLanguage(locale: string): string {
  switch (normalizeLocale(locale)) {
    case 'zh-CN':
      return 'zho';
    case 'zh-TW':
      return 'zho-hk';
    case 'ja-JP':
      return 'jpn';
    case 'ko-KR':
      return 'kor';
    case 'fr-FR':
      return 'fra';
    case 'de-DE':
      return 'deu';
    case 'es-ES':
      return 'spa';
    default:
      return 'eng';
  }
}

function turnstileLanguage(locale: string): string {
  switch (normalizeLocale(locale)) {
    case 'zh-CN':
      return 'zh-CN';
    case 'zh-TW':
      return 'zh-TW';
    case 'ja-JP':
      return 'ja';
    case 'ko-KR':
      return 'ko';
    case 'fr-FR':
      return 'fr';
    case 'de-DE':
      return 'de';
    case 'es-ES':
      return 'es';
    default:
      return 'en';
  }
}

function scriptUrlFor(
  provider: CaptchaProvider,
  siteKey: string,
  recaptchaCN: boolean,
): string | null {
  const recaptchaHost = recaptchaCN ? 'www.recaptcha.net' : 'www.google.com';
  switch (provider) {
    case 'turnstile':
      return 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';
    case 'geetest':
      return 'https://static.geetest.com/v4/gt4.js';
    case 'recaptcha':
      return `https://${recaptchaHost}/recaptcha/api.js?render=explicit`;
    case 'recaptcha_v3':
      return `https://${recaptchaHost}/recaptcha/api.js?render=${encodeURIComponent(siteKey)}`;
    case 'hcaptcha':
      return 'https://js.hcaptcha.com/1/api.js?render=explicit';
    default:
      return null;
  }
}

function hasProviderGlobal(provider: CaptchaProvider): boolean {
  switch (provider) {
    case 'turnstile':
      return typeof window.turnstile?.render === 'function';
    case 'geetest':
      return typeof window.initGeetest4 === 'function';
    case 'recaptcha':
      return (
        typeof window.grecaptcha?.ready === 'function' &&
        typeof window.grecaptcha?.render === 'function'
      );
    case 'recaptcha_v3':
      return (
        typeof window.grecaptcha?.ready === 'function' &&
        typeof window.grecaptcha?.execute === 'function'
      );
    case 'hcaptcha':
      return typeof window.hcaptcha?.render === 'function';
    default:
      return false;
  }
}

export const CaptchaWidget = forwardRef<CaptchaWidgetHandle, CaptchaWidgetProps>(
  function CaptchaWidget({ config, scene, theme, locale, onChange, error, id }, ref) {
    const active = isCaptchaRequired(config, scene);
    const provider: CaptchaProvider = active && config ? config.provider : 'none';
    const siteKey = active && config ? (config.site_key?.trim() ?? '') : '';
    const recaptchaCN = Boolean(config?.recaptcha_cn);
    const en = isNonChineseLocale(normalizeLocale(locale));

    const mountRef = useRef<HTMLDivElement>(null);
    const onChangeRef = useRef(onChange);
    useEffect(() => {
      onChangeRef.current = onChange;
    }, [onChange]);

    const valueRef = useRef<CaptchaSubmission | null>(null);
    const resetFnRef = useRef<() => void>(() => {
      valueRef.current = null;
      onChangeRef.current(null);
    });
    const loadPromiseRef = useRef<Promise<void>>(Promise.resolve());

    const [retrySeed, setRetrySeed] = useState(0);
    const mountKey = `${provider}|${siteKey}|${recaptchaCN}|${scene}|${theme}|${locale}|${retrySeed}`;
    const [loadState, setLoadState] = useState<{ key: string; state: 'ready' | 'failed' }>();
    const status: 'loading' | 'ready' | 'failed' =
      loadState?.key === mountKey ? loadState.state : 'loading';

    useImperativeHandle(
      ref,
      () => ({
        reset() {
          valueRef.current = null;
          onChangeRef.current(null);
          resetFnRef.current();
        },
        async execute() {
          if (!active || provider === 'none' || !siteKey) return null;
          if (provider !== 'recaptcha_v3') {
            return valueRef.current;
          }
          try {
            await loadPromiseRef.current;
          } catch {
            return null;
          }
          return new Promise<CaptchaSubmission | null>((resolve) => {
            const api = window.grecaptcha;
            if (!api || typeof api.execute !== 'function') {
              resolve(null);
              return;
            }
            const run = () => {
              api
                .execute(siteKey, { action: scene })
                .then((token) => {
                  const sub = token ? { token } : null;
                  valueRef.current = sub;
                  onChangeRef.current(sub);
                  resolve(sub);
                })
                .catch(() => {
                  valueRef.current = null;
                  onChangeRef.current(null);
                  resolve(null);
                });
            };
            if (typeof api.ready === 'function') api.ready(run);
            else run();
          });
        },
      }),
      [active, provider, siteKey, scene],
    );

    useEffect(() => {
      if (!active || provider === 'none' || !siteKey) {
        valueRef.current = null;
        return;
      }

      let disposed = false;
      let cleanupWidget = () => {};

      valueRef.current = null;
      onChangeRef.current(null);
      resetFnRef.current = () => {
        valueRef.current = null;
        onChangeRef.current(null);
      };

      const mark = (state: 'ready' | 'failed') => {
        if (!disposed) setLoadState({ key: mountKey, state });
      };

      const src = scriptUrlFor(provider, siteKey, recaptchaCN);
      const loader = hasProviderGlobal(provider)
        ? Promise.resolve()
        : src
          ? loadExternalScript(src)
          : Promise.reject(new Error('Unsupported CAPTCHA provider'));
      loadPromiseRef.current = loader;

      loader
        .then(() => {
          if (disposed) return;

          if (provider === 'recaptcha_v3') {
            if (!window.grecaptcha) {
              mark('failed');
              return;
            }
            mark('ready');
            return;
          }

          const container = mountRef.current;
          if (!container) return;
          container.innerHTML = '';

          const emit = (sub: CaptchaSubmission | null) => {
            if (disposed) return;
            valueRef.current = sub;
            onChangeRef.current(sub);
          };

          if (provider === 'turnstile') {
            const api = window.turnstile;
            if (!api) {
              mark('failed');
              return;
            }
            const widgetId = api.render(container, {
              sitekey: siteKey,
              theme,
              action: scene,
              language: turnstileLanguage(locale),
              callback: (token) => emit(token ? { token } : null),
              'expired-callback': () => emit(null),
              'error-callback': () => emit(null),
            });
            resetFnRef.current = () => {
              try {
                api.reset(widgetId);
              } catch {
                // Ignore provider reset error after teardown.
              }
            };
            cleanupWidget = () => {
              try {
                api.remove(widgetId);
              } catch {
                // Ignore provider cleanup error.
              }
              container.innerHTML = '';
            };
            mark('ready');
            return;
          }

          if (provider === 'geetest') {
            const init = window.initGeetest4;
            if (!init) {
              mark('failed');
              return;
            }
            let instance: GeeTestInstance | null = null;
            init(
              {
                captchaId: siteKey,
                product: 'float',
                language: geetestLanguage(locale),
              },
              (obj) => {
                if (disposed) {
                  try {
                    obj.destroy?.();
                  } catch {
                    // Ignore late teardown errors.
                  }
                  return;
                }
                instance = obj;
                obj.appendTo(container);
                obj.onReady?.(() => mark('ready'));
                obj.onSuccess(() => {
                  const validated = obj.getValidate();
                  if (
                    validated &&
                    validated.lot_number &&
                    validated.captcha_output &&
                    validated.pass_token &&
                    validated.gen_time
                  ) {
                    emit({
                      lot_number: validated.lot_number,
                      captcha_output: validated.captcha_output,
                      pass_token: validated.pass_token,
                      gen_time: validated.gen_time,
                    });
                  } else {
                    emit(null);
                  }
                });
                obj.onError?.(() => emit(null));
                resetFnRef.current = () => {
                  try {
                    instance?.reset?.();
                  } catch {
                    // Ignore reset error.
                  }
                };
                mark('ready');
              },
            );
            cleanupWidget = () => {
              try {
                instance?.destroy?.();
              } catch {
                // Ignore cleanup error.
              }
              container.innerHTML = '';
            };
            return;
          }

          if (provider === 'recaptcha') {
            const api = window.grecaptcha;
            if (!api) {
              mark('failed');
              return;
            }
            const mount = () => {
              if (disposed) return;
              const widgetId = api.render(container, {
                sitekey: siteKey,
                theme,
                callback: (token) => emit(token ? { token } : null),
                'expired-callback': () => emit(null),
                'error-callback': () => emit(null),
              });
              resetFnRef.current = () => {
                try {
                  api.reset(widgetId);
                } catch {
                  // Ignore reset error.
                }
              };
              cleanupWidget = () => {
                try {
                  api.reset(widgetId);
                } catch {
                  // Ignore cleanup error.
                }
                container.innerHTML = '';
              };
              mark('ready');
            };
            if (typeof api.ready === 'function') api.ready(mount);
            else mount();
            return;
          }

          if (provider === 'hcaptcha') {
            const api = window.hcaptcha;
            if (!api) {
              mark('failed');
              return;
            }
            const widgetId = api.render(container, {
              sitekey: siteKey,
              theme,
              callback: (token) => emit(token ? { token } : null),
              'expired-callback': () => emit(null),
              'error-callback': () => emit(null),
            });
            resetFnRef.current = () => {
              try {
                api.reset(widgetId);
              } catch {
                // Ignore reset error.
              }
            };
            cleanupWidget = () => {
              try {
                api.remove?.(widgetId);
              } catch {
                // Ignore cleanup error.
              }
              container.innerHTML = '';
            };
            mark('ready');
          }
        })
        .catch(() => mark('failed'));

      return () => {
        disposed = true;
        cleanupWidget();
      };
    }, [active, provider, siteKey, recaptchaCN, scene, theme, locale, mountKey]);

    if (!active) return null;

    const errorId = id ? `${id}-error` : undefined;

    if (provider === 'recaptcha_v3') {
      return (
        <div
          id={id}
          className="mp-captcha-wrap"
          data-captcha-widget
          data-captcha-provider={provider}
          data-captcha-scene={scene}
        >
          <div className="mp-captcha-v3" data-invalid={error ? 'true' : undefined}>
            <ShieldCheck size={15} aria-hidden="true" />
            <span>
              {status === 'failed'
                ? en
                  ? 'Could not load reCAPTCHA v3'
                  : 'reCAPTCHA v3 加载失败'
                : en
                  ? 'Protected by Google reCAPTCHA v3'
                  : '已启用 Google reCAPTCHA v3 无感验证'}
            </span>
            {status === 'failed' && (
              <button
                type="button"
                className="mp-captcha-retry ml-auto"
                onClick={() => setRetrySeed((n) => n + 1)}
              >
                <RefreshCw size={12} />
                {en ? 'Retry' : '重试'}
              </button>
            )}
          </div>
          {error ? (
            <p id={errorId} role="alert" className="mp-captcha-error">
              {error}
            </p>
          ) : null}
        </div>
      );
    }

    return (
      <div
        id={id}
        className="mp-captcha-wrap"
        data-captcha-widget
        data-captcha-provider={provider}
        data-captcha-scene={scene}
      >
        <div className="mp-captcha-stage" data-invalid={error ? 'true' : undefined}>
          {status === 'failed' ? (
            <div className="mp-captcha-failed">
              <span>{en ? 'Failed to load verification widget' : '人机验证组件加载失败'}</span>
              <button
                type="button"
                className="mp-captcha-retry"
                onClick={() => setRetrySeed((n) => n + 1)}
              >
                <RefreshCw size={12} />
                {en ? 'Retry' : '重试'}
              </button>
            </div>
          ) : (
            <>
              {status === 'loading' && (
                <div className="mp-captcha-skeleton" aria-hidden="true">
                  <SkeletonBox width="100%" height={54} radius={8} />
                </div>
              )}
              <div ref={mountRef} className="mp-captcha-mount" />
            </>
          )}
        </div>
        {error ? (
          <p id={errorId} role="alert" className="mp-captcha-error">
            {error}
          </p>
        ) : null}
      </div>
    );
  },
);
