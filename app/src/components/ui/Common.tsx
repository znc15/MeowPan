import { ListSkeleton } from './Skeleton';
import { useState, type ReactNode } from 'react';
import { Check, Copy, X } from 'lucide-react';
import { isNonChineseLocale, normalizeLocale } from '../../lib/appearance';
import { useApp } from '../../lib/store';
import { useAction } from '../../lib/resources';

export function Tabs<T extends string>({
  items,
  current,
  onChange,
}: {
  items: Record<T, string>;
  current: T;
  onChange: (key: T) => void;
}) {
  return (
    <div className="mp-tabs">
      {(Object.keys(items) as T[]).map((key) => (
        <button
          type="button"
          aria-pressed={key === current}
          key={key}
          onClick={() => onChange(key)}
        >
          {items[key]}
        </button>
      ))}
    </div>
  );
}
export function CopyButton({ text, label }: { text: string; label?: string }) {
  const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
  const [result, setResult] = useState<'idle' | 'copied' | 'failed'>('idle');
  const labels = {
    idle: label ?? (en ? 'Copy' : '复制'),
    copied: en ? 'Copied' : '已复制',
    failed: en ? 'Copy manually' : '请手动复制',
  };
  return (
    <button
      type="button"
      className="mp-text"
      aria-live="polite"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setResult('copied');
        } catch {
          setResult('failed');
        }
        window.setTimeout(() => setResult('idle'), 2000);
      }}
    >
      {result === 'copied' ? <Check size={16} /> : <Copy size={16} />}
      {labels[result]}
    </button>
  );
}
export function CopyValue({ text }: { text: string }) {
  return (
    <div className="mp-copy">
      <code>{text}</code>
      <CopyButton text={text} />
    </div>
  );
}
export function Notice({ error }: { error?: string }) {
  return error ? (
    <div className="mp-status-error rounded-xl p-3 text-sm" role="alert">
      {error}
    </div>
  ) : null;
}
export function CollectionError({
  error,
  retry,
  centered = false,
}: {
  error: string;
  retry: () => void | Promise<void>;
  centered?: boolean;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [busy, setBusy] = useState(false);
  return (
    <div
      className={`flex flex-col items-center justify-center gap-3 ${centered ? 'flex-1 py-12' : 'py-16'}`}
    >
      <Notice error={error} />
      <button
        type="button"
        className="mp-button"
        disabled={busy}
        aria-busy={busy}
        onClick={() => {
          setBusy(true);
          void Promise.resolve(retry()).finally(() => setBusy(false));
        }}
      >
        {busy ? (en ? 'Retrying…' : '重试中…') : en ? 'Retry' : '重试'}
      </button>
    </div>
  );
}

export function Popup({ title, children }: { title: string; children: ReactNode }) {
  const {
    closeModal,
    state: { locale },
  } = useApp();
  return (
    <div className="mp-popup">
      <header className="mp-split">
        <h2>{title}</h2>
        <button
          className="md-btn-text rounded-full p-2"
          aria-label={isNonChineseLocale(locale) ? 'Close' : '关闭'}
          type="button"
          onClick={closeModal}
        >
          <X size={18} />
        </button>
      </header>
      {children}
    </div>
  );
}
export function Confirm({
  title,
  detail,
  action,
}: {
  title: string;
  detail: string;
  action: () => Promise<unknown>;
}) {
  const { closeModal } = useApp();
  const a = useAction();
  return (
    <Popup title={title}>
      <p>{detail}</p>
      <Notice error={a.error} />
      <div className="mp-end">
        <button className="mp-text" onClick={closeModal}>
          取消
        </button>
        <button
          className="mp-danger"
          disabled={a.busy}
          onClick={() => void a.run(action, '', closeModal)}
        >
          确认{title}
        </button>
      </div>
    </Popup>
  );
}
export function Expiration({ label = '到期时间（可选）' }: { label?: string }) {
  return (
    <label className="mp-field">
      {label}
      <input type="datetime-local" name="expires_at" />
    </label>
  );
}
export function Readout<T>({
  source,
  children,
  fallback,
}: {
  source: { data?: T; error?: string; reload: () => void };
  children: (data: T) => ReactNode;
  fallback?: ReactNode;
}) {
  if (source.error)
    return (
      <div>
        <Notice error={source.error} />
        <button className="mp-text" onClick={source.reload}>
          {isNonChineseLocale(normalizeLocale(document.documentElement.lang))
            ? 'Reload'
            : '重新加载'}
        </button>
      </div>
    );
  return source.data === undefined
    ? (fallback ?? <ListSkeleton rows={3} />)
    : children(source.data);
}
