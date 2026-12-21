import { useId, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Icon } from '../../components/ui/Icon';
import { SUPPORTED_LOCALES } from '../appearance';
import { messages, type Locale } from './index';
import './language.css';

const buttonClass =
  'md-btn-text md-ripple flex h-10 w-10 shrink-0 items-center justify-center rounded-full';

export function LanguageButton({
  locale,
  onChange,
  className = buttonClass,
}: {
  locale: Locale;
  onChange: (locale: Locale) => void;
  className?: string;
}) {
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const [host, setHost] = useState<Element | null>(null);
  const label = messages[locale].appearance.language;

  useLayoutEffect(() => {
    if (!host) return;
    const el = button.current!;
    const box = menu.current!;
    function align() {
      const r = el.getBoundingClientRect();
      const width = Math.min(innerWidth - 16, 208);
      const above = r.top - 12;
      const below = innerHeight - r.bottom - 12;
      const up = below < Math.min(box.scrollHeight, 320) && above > below;
      Object.assign(box.style, {
        width: width + 'px',
        left: Math.max(8, Math.min(r.right - width, innerWidth - width - 8)) + 'px',
        maxHeight: Math.max(40, Math.min(320, up ? above : below)) + 'px',
        top: up ? 'auto' : r.bottom + 6 + 'px',
        bottom: up ? innerHeight - r.top + 6 + 'px' : 'auto',
      });
    }
    function outside(e: Event) {
      if (!box.contains(e.target as Node) && !el.contains(e.target as Node)) setHost(null);
    }
    align();
    document.addEventListener('pointerdown', outside, true);
    document.addEventListener('focusin', outside, true);
    window.addEventListener('scroll', align, true);
    window.addEventListener('resize', align);
    return () => {
      document.removeEventListener('pointerdown', outside, true);
      document.removeEventListener('focusin', outside, true);
      window.removeEventListener('scroll', align, true);
      window.removeEventListener('resize', align);
    };
  }, [host]);

  return (
    <>
      <button
        type="button"
        ref={button}
        data-lang-trigger=""
        className={className}
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={!!host}
        aria-controls={host ? id : undefined}
        title={label}
        onClick={() =>
          setHost(host ? null : (button.current?.closest('dialog[open]') ?? document.body))
        }
      >
        <Icon name="languages" className="h-[18px] w-[18px]" />
      </button>
      {host &&
        createPortal(
          <div id={id} ref={menu} role="menu" aria-label={label} className="lang-menu">
            {SUPPORTED_LOCALES.map((item) => (
              <button
                key={item.code}
                type="button"
                role="menuitemradio"
                data-set-locale={item.code}
                lang={item.htmlLang}
                aria-checked={item.code === locale}
                aria-current={item.code === locale || undefined}
                onClick={() => {
                  setHost(null);
                  if (item.code !== locale) onChange(item.code);
                }}
              >
                <span>{item.nativeLabel}</span>
                <small>{item.shortLabel}</small>
                {item.code === locale && <Icon name="check" className="h-4 w-4" />}
              </button>
            ))}
          </div>,
          host,
        )}
    </>
  );
}

export function ThemeSwitch({
  id,
  locale,
  dark,
  onClick,
  className = buttonClass,
}: {
  id?: string;
  locale: Locale;
  dark: boolean;
  onClick: () => void;
  className?: string;
}) {
  const t = messages[locale].appearance;
  const label = dark ? t.toLight : t.toDark;
  return (
    <button
      type="button"
      id={id}
      className={className}
      aria-label={label}
      title={label}
      aria-pressed={dark}
      onClick={onClick}
    >
      <Icon name={dark ? 'sun' : 'moon'} className="h-4 w-4" />
    </button>
  );
}
