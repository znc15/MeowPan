import { useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronDown } from 'lucide-react';
import { useApp } from '../../lib/store';
import type { Locale } from '../../lib/i18n';

const placeholders: Record<Locale, string> = {
  'zh-CN': '请选择',
  'zh-TW': '請選擇',
  'en-US': 'Select',
  'ja-JP': '選択してください',
  'fr-FR': 'Sélectionner',
  'de-DE': 'Auswählen',
  'ko-KR': '선택하세요',
  'es-ES': 'Seleccionar',
};

interface Props {
  id?: string;
  name?: string;
  label: string;
  options: Record<string, string>;
  value?: string;
  defaultValue?: string;
  disabled?: boolean;
  required?: boolean;
  onChange?: (value: string) => void;
}

// Keep focus on the trigger. Portal into the active native dialog when present:
// everything outside a modal dialog is inert, including document.body portals.
export default function Select({
  id,
  name,
  label,
  options,
  value,
  defaultValue,
  disabled,
  required,
  onChange,
}: Props) {
  const listId = useId();
  const button = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [host, setHost] = useState<Element | null>(null);
  const [local, setLocal] = useState(defaultValue);
  const [active, setActive] = useState(0);
  const search = useRef({ at: 0, text: '' });
  const { locale } = useApp().state;
  const entries = Object.entries(options);
  const selected = value ?? local ?? entries[0]?.[0] ?? '';
  useLayoutEffect(() => {
    const form = button.current?.form;
    function reset() {
      setLocal(defaultValue);
      setHost(null);
    }
    form?.addEventListener('reset', reset);
    return () => form?.removeEventListener('reset', reset);
  }, [defaultValue]);
  const index = entries.findIndex(([v]) => v === selected);
  const open = !!host;
  function show(i = Math.max(0, index)) {
    setHost(button.current?.closest('dialog[open]') ?? document.body);
    setActive(i);
  }
  function choose(i: number) {
    const next = entries[i]?.[0];
    if (next === undefined) return;
    setLocal(next);
    setHost(null);
    button.current?.focus({ preventScroll: true });
    if (next !== selected) onChange?.(next);
  }
  useLayoutEffect(() => {
    if (!open) return;
    const el = button.current!,
      menu = list.current!;
    function align() {
      const r = el.getBoundingClientRect();
      const above = r.top - 12,
        below = innerHeight - r.bottom - 12;
      const up = below < Math.min(menu.scrollHeight, 260) && above > below;
      const width = Math.min(innerWidth - 16, Math.max(160, r.width));
      Object.assign(menu.style, {
        width: width + 'px',
        left: Math.max(8, Math.min(r.left, innerWidth - width - 8)) + 'px',
        maxHeight: Math.max(40, Math.min(300, up ? above : below)) + 'px',
        top: up ? 'auto' : r.bottom + 4 + 'px',
        bottom: up ? innerHeight - r.top + 4 + 'px' : 'auto',
      });
    }
    function outside(e: Event) {
      if (!menu.contains(e.target as Node) && !el.contains(e.target as Node)) setHost(null);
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
  }, [open]);
  useLayoutEffect(() => {
    const node = list.current?.children[active] as HTMLElement | undefined;
    if (node && list.current) {
      const box = list.current;
      if (node.offsetTop < box.scrollTop) box.scrollTop = node.offsetTop;
      else if (node.offsetTop + node.offsetHeight > box.scrollTop + box.clientHeight)
        box.scrollTop = node.offsetTop + node.offsetHeight - box.clientHeight;
    }
  }, [active, open]);
  function key(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey) return;
    if (e.key === 'Tab') {
      setHost(null);
      return;
    }
    if (e.key === 'Escape' && !open) return;
    const n = entries.length;
    switch (e.key) {
      case 'Escape':
        setHost(null);
        break;
      case 'Home':
        show(0);
        break;
      case 'End':
        show(n - 1);
        break;
      case 'ArrowDown':
      case 'ArrowUp':
        show(open ? (active + (e.key === 'ArrowDown' ? 1 : -1) + n) % n : Math.max(0, index));
        break;
      case ' ':
      case 'Enter':
        if (open) choose(active);
        else show();
        break;
      default: {
        if (e.key.length !== 1) return;
        const now = performance.now();
        const prefix =
          (now - search.current.at < 600 ? search.current.text : '') + e.key.toLowerCase();
        search.current = { at: now, text: prefix };
        const i = entries.findIndex(([, text]) => text.toLowerCase().startsWith(prefix));
        if (i >= 0) show(i);
      }
    }
    e.preventDefault();
    e.stopPropagation();
  }
  return (
    <>
      <button
        type="button"
        id={id}
        ref={button}
        role="combobox"
        className="mp-select"
        aria-label={label}
        aria-controls={open ? listId : undefined}
        aria-expanded={open}
        aria-activedescendant={open ? listId + '-' + active : undefined}
        aria-required={required}
        disabled={disabled || !entries.length}
        onClick={() => (open ? setHost(null) : show())}
        onKeyDown={key}
      >
        <span>{entries[index]?.[1] ?? placeholders[locale]}</span>
        <ChevronDown size={16} />
      </button>
      {name && (
        <input type="hidden" name={name} value={index < 0 ? '' : selected} disabled={disabled} />
      )}
      {host &&
        createPortal(
          <div
            id={listId}
            ref={list}
            role="listbox"
            aria-label={label}
            className="mp-options"
            onMouseDown={(e) => e.preventDefault()}
          >
            {entries.map(([v, text], i) => (
              <div
                role="option"
                aria-selected={index === i}
                id={listId + '-' + i}
                key={v}
                data-active={i === active}
                onPointerMove={() => setActive(i)}
                onClick={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  choose(i);
                }}
              >
                <span>{text}</span>
                {index === i && <Check size={16} />}
              </div>
            ))}
          </div>,
          host,
        )}
    </>
  );
}
