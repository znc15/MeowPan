import { useRef } from 'react';
import { Search, X } from 'lucide-react';
import { useApp } from '../../lib/store';
import { isNonChineseLocale } from '../../lib/appearance';

export default function CollectionSearch({
  label,
  value,
  onChange,
  disabled,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
}) {
  const input = useRef<HTMLInputElement>(null);
  const { state } = useApp();
  function clear() {
    onChange('');
    input.current?.focus();
  }
  return (
    <div className="flex min-h-10 min-w-0 flex-1 items-center gap-2 rounded-[var(--md-radius-inner)] border-[0.5px] border-[var(--md-outline-variant)] bg-[var(--md-surface-container-low)] pl-3 pr-1 md-text-variant focus-within:border-[var(--md-primary)]">
      <Search aria-hidden="true" size={16} className="shrink-0" />
      <input
        ref={input}
        type="text"
        role="searchbox"
        aria-label={label}
        placeholder={label}
        autoComplete="off"
        value={value}
        disabled={disabled}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && value && !e.nativeEvent.isComposing) {
            e.stopPropagation();
            clear();
          }
        }}
        className="min-w-0 flex-1 bg-transparent text-[14px] focus-visible:outline-none md-text"
      />
      {value && (
        <button
          type="button"
          className="md-btn-text grid h-8 w-8 shrink-0 place-items-center rounded-full"
          disabled={disabled}
          aria-label={isNonChineseLocale(state.locale) ? 'Clear search' : '清除搜索'}
          onClick={clear}
        >
          <X size={16} />
        </button>
      )}
    </div>
  );
}
