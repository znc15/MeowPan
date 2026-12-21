import { useState, type ReactNode } from 'react';
import { useApp } from '../lib/store';
import { useAction } from '../lib/resources';
import { Notice, Popup } from '../components/ui/Common';
import CollectionSearch from '../components/ui/CollectionSearch';
import Select from '../components/ui/Select';
import { ListSkeleton } from '../components/ui/Skeleton';
import { isNonChineseLocale } from '../lib/appearance';

export function usePagedList<T>(
  items: T[] | undefined,
  size: number,
  resetKey: string,
  anchor?: { current: HTMLElement | null },
) {
  const [last, setLast] = useState<T[]>([]);
  if (items && items !== last) setLast(items);
  const source = items ?? last;
  const pages = Math.max(1, Math.ceil(source.length / size));
  const [state, setState] = useState({ key: resetKey, page: 1 });
  const page = state.key === resetKey ? Math.min(state.page, pages) : 1;
  if (state.key !== resetKey || state.page !== page) setState({ key: resetKey, page });
  const start = (page - 1) * size;
  return {
    page,
    pages,
    total: source.length,
    items: source.slice(start, start + size),
    setPage: (next: number) => {
      setState({ key: resetKey, page: Math.min(pages, Math.max(1, next)) });
      anchor?.current?.scrollIntoView({ block: 'nearest' });
    },
  };
}

export function ProfileTools({
  searchLabel,
  search,
  onSearch,
  statusLabel,
  status,
  statusOptions,
  onStatus,
  disabled,
}: {
  searchLabel: string;
  search: string;
  onSearch: (value: string) => void;
  statusLabel: string;
  status: string;
  statusOptions: Record<string, string>;
  onStatus: (value: string) => void;
  disabled?: boolean;
}) {
  return (
    <div className="profile-tools">
      <CollectionSearch
        label={searchLabel}
        value={search}
        onChange={onSearch}
        disabled={disabled}
      />
      <div className="profile-filters">
        <Select
          label={statusLabel}
          value={status}
          options={statusOptions}
          onChange={onStatus}
          disabled={disabled}
        />
      </div>
    </div>
  );
}

export function ProfileReadout<T>({
  source,
  children,
  fallback,
}: {
  source: { data?: T; error?: string; reload: () => void };
  children: (data: T) => ReactNode;
  fallback?: ReactNode;
}) {
  const { state } = useApp();
  if (source.error)
    return (
      <div className="mp-stack !gap-2">
        <Notice error={source.error} />
        <button type="button" className="mp-text self-start" onClick={source.reload}>
          {isNonChineseLocale(state.locale) ? 'Reload' : '重新加载'}
        </button>
      </div>
    );
  return source.data === undefined ? (
    (fallback ?? <ListSkeleton rows={3} />)
  ) : (
    <>{children(source.data)}</>
  );
}

export function ProfileEmpty({
  title,
  hint,
  action,
}: {
  title: string;
  hint?: string;
  action?: ReactNode;
}) {
  return (
    <div className="profile-empty">
      <p>{title}</p>
      {hint ? <small>{hint}</small> : null}
      {action}
    </div>
  );
}

export function ProfileConfirm({
  title,
  detail,
  action,
  confirmLabel,
  danger = true,
  doneMessage,
}: {
  title: string;
  detail: string;
  action: () => Promise<unknown>;
  confirmLabel?: string;
  danger?: boolean;
  doneMessage?: string;
}) {
  const { state, closeModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  const a = useAction();
  return (
    <Popup title={title}>
      <p>{detail}</p>
      <Notice error={a.error} />
      <div className="mp-end">
        <button type="button" className="mp-text" disabled={a.busy} onClick={closeModal}>
          {en ? 'Cancel' : '取消'}
        </button>
        <button
          type="button"
          className={danger ? 'mp-danger' : 'mp-button'}
          disabled={a.busy}
          onClick={() => void a.run(action, doneMessage ?? '', closeModal)}
        >
          {confirmLabel ?? (en ? 'Confirm' : '确认')}
        </button>
      </div>
    </Popup>
  );
}
