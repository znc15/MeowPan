import Picker from '../../components/ui/Select';
import Pagination, { usePagination } from '../../components/ui/Pagination';
import { ListSkeleton, TableSkeleton } from '../../components/ui/Skeleton';
import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { AlertCircle, ArrowRight, Inbox, RefreshCw, Search, X } from 'lucide-react';
import { useApp } from '../../lib/store';
import type { AdminPage } from '../../lib/api';
import { type Filters, bytes, useAction, admin, useQuery, useResource } from './data';
import { isEnglish } from './adminTheme';

export function ErrorBar({ message, retry }: { message?: string; retry?: () => void }) {
  const en = isEnglish(useApp().state.locale);
  return message ? (
    <div className="adm-error mp-status-error" role="alert">
      <AlertCircle size={17} />
      <span>{message}</span>
      {retry && (
        <button onClick={retry} type="button">
          {en ? 'Retry' : '重试'}
        </button>
      )}
    </div>
  ) : null;
}
export function Resource<T>({
  source,
  children,
  keepPrevious = false,
  fallback,
}: {
  source: { data?: T; error?: string; reload: () => void };
  children: (data: T) => ReactNode;
  keepPrevious?: boolean;
  centered?: boolean;
  fallback?: ReactNode;
}) {
  // Retain the last successful payload so filters, sorting and paging never blank the table.
  const [cache, setCache] = useState<{ data?: T }>({});
  if (keepPrevious && source.data !== undefined && source.data !== cache.data) {
    setCache({ data: source.data });
  }
  if (source.error) return <ErrorBar message={source.error} retry={source.reload} />;
  const refreshing = source.data === undefined;
  const data = keepPrevious ? (source.data ?? cache.data) : source.data;
  if (data === undefined) return fallback ?? <TableSkeleton variant="admin" bordered={false} />;
  if (!keepPrevious) return children(data);
  return (
    <div
      className="adm-results"
      inert={refreshing}
      aria-busy={refreshing}
      aria-live={refreshing ? 'off' : 'polite'}
    >
      {children(data)}
    </div>
  );
}
export function Empty({ label }: { label?: string }) {
  const en = isEnglish(useApp().state.locale);
  return (
    <div className="adm-center adm-empty">
      <div className="adm-art">
        <Inbox size={32} />
      </div>
      {label ?? (en ? 'No data' : '暂无数据')}
    </div>
  );
}
export function Badge({
  children,
  tone = 'info',
}: {
  children: ReactNode;
  tone?: 'info' | 'success' | 'warn' | 'error';
}) {
  return <span className={'adm-badge mp-status-' + tone}>{children}</span>;
}
export function Table({
  head,
  children,
  page,
}: {
  head: ReactNode[];
  children: ReactNode;
  page?: number;
}) {
  const header = useRef<HTMLTableSectionElement>(null);
  const previous = useRef(page);
  useEffect(() => {
    if (page !== previous.current) {
      header.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      previous.current = page;
    }
  }, [page]);
  return (
    <div className="adm-table">
      <table>
        <thead ref={header}>
          <tr>
            {head.map((h, i) => (
              <th key={i}>{h}</th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}
export function PagedTable<T>({
  head,
  items,
  children,
  pageSize,
}: {
  head: ReactNode[];
  items: T[];
  children: (item: T) => ReactNode;
  pageSize?: number;
}) {
  const list = usePagination(items, pageSize);
  return (
    <>
      <Table head={head} page={list.page}>
        {list.items.map(children)}
      </Table>
      <Pagination page={list.page} pages={list.pages} total={list.total} onChange={list.setPage} />
    </>
  );
}
export function Meter({ used, total }: { used: string; total: string }) {
  const { locale } = useApp().state;
  const pct = Number(total) > 0 ? Math.min(100, (Number(used) / Number(total)) * 100) : 0;
  return (
    <div className="adm-meter">
      <span title={used + ' / ' + total + ' B'}>
        {bytes(used, locale)} / {bytes(total, locale)}
      </span>
      <progress
        value={pct}
        max={100}
        aria-label={isEnglish(locale) ? 'Storage usage' : '容量用量'}
      />
    </div>
  );
}
function PageJump({ max, onJump }: { max: number; onJump: (page: number) => void }) {
  const en = isEnglish(useApp().state.locale);
  const [value, setValue] = useState('');
  const page = Number(value);
  const valid = /^[0-9]+$/.test(value) && page >= 1 && page <= max;
  const label = en ? 'Go to page' : '跳转到页码';
  return (
    <div className="adm-jump-page">
      <input
        aria-label={label}
        inputMode="numeric"
        autoComplete="off"
        value={value}
        placeholder={en ? 'Page' : '页码'}
        onChange={(e) => setValue(e.currentTarget.value)}
        aria-invalid={!!value && !valid}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
            e.preventDefault();
            if (valid) onJump(page);
          }
        }}
      />
      <button
        type="button"
        aria-label={label}
        title={label}
        className="adm-icon"
        disabled={!valid}
        onClick={() => onJump(page)}
      >
        <ArrowRight size={16} />
      </button>
    </div>
  );
}
function Pager({ page, filters }: { page: AdminPage<unknown>; filters: Filters }) {
  const en = isEnglish(useApp().state.locale);
  return (
    <div className="adm-pager mp-hairline-t">
      <span aria-live="polite">
        {en ? (page.total === 1 ? '1 item' : page.total + ' items') : '共 ' + page.total + ' 条'}
      </span>
      <Picker
        label={en ? 'Items per page' : '每页条数'}
        value={String(page.limit)}
        options={Object.fromEntries(
          [10, 20, 50, 100].map((n) => [n, n + (en ? ' per page' : ' 条 / 页')]),
        )}
        onChange={(v) => filters.change('limit', v)}
      />
      <Pagination
        page={page.page}
        pages={page.total_pages}
        onChange={(n) => filters.change('page', String(n))}
      />
      {page.total_pages > 5 && (
        <PageJump
          key={page.page}
          max={page.total_pages}
          onJump={(n) => filters.change('page', String(n))}
        />
      )}
    </div>
  );
}
export function Results<T extends AdminPage<unknown>>({
  source,
  filters,
  children,
  summary,
  fallback,
}: {
  source: { data?: T; error?: string; reload: () => void };
  filters: Filters;
  children: (data: T) => ReactNode;
  summary?: (data: T) => ReactNode;
  fallback?: ReactNode;
}) {
  const last = Math.max(1, source.data?.total_pages ?? 1);
  const pastEnd = (source.data?.page ?? 1) > last;
  useEffect(() => {
    if (pastEnd) filters.change('page', String(last));
  }, [filters, last, pastEnd]);
  if (pastEnd) return fallback ?? <TableSkeleton variant="admin" bordered={false} />;
  return (
    <Resource source={source} keepPrevious fallback={fallback}>
      {(page) => (
        <>
          {summary?.(page)}
          {page.items.length ? children(page) : <Empty />}
          <Pager page={page} filters={filters} />
        </>
      )}
    </Resource>
  );
}
export function Reload({ reload }: { reload: () => void }) {
  const label = isEnglish(useApp().state.locale) ? 'Refresh' : '刷新';
  return (
    <button type="button" className="adm-icon" aria-label={label} title={label} onClick={reload}>
      <RefreshCw size={16} />
    </button>
  );
}
export function SearchBox({
  filters,
  name = 'q',
  label,
}: {
  filters: Filters;
  name?: string;
  label?: string;
}) {
  const en = isEnglish(useApp().state.locale);
  return (
    <form
      className="adm-search"
      role="search"
      onSubmit={(e) => {
        e.preventDefault();
        filters.change(name, String(new FormData(e.currentTarget).get(name)).trim());
      }}
    >
      <input
        key={filters.params[name] ?? ''}
        type="search"
        name={name}
        aria-label={label ?? (en ? 'Search' : '搜索')}
        placeholder={label ?? (en ? 'Search' : '搜索')}
        defaultValue={filters.params[name]}
        onChange={(e) => {
          if (!e.target.value) filters.change(name, '');
        }}
      />
      <button type="submit" aria-label={en ? 'Search' : '搜索'}>
        <Search size={16} />
      </button>
    </form>
  );
}
export function Select({
  filters,
  name,
  label,
  items,
  required = false,
}: {
  filters: Filters;
  name: string;
  label: string;
  items: Record<string, string>;
  required?: boolean;
}) {
  return (
    <Picker
      label={label}
      value={filters.params[name] ?? ''}
      onChange={(v) => filters.change(name, v)}
      options={{ ...(!required ? { '': label } : {}), ...items }}
    />
  );
}
export function Sort({ filters, items }: { filters: Filters; items: Record<string, string> }) {
  const en = isEnglish(useApp().state.locale);
  return (
    <>
      <Select
        filters={filters}
        name="sort"
        label={en ? 'Sort by' : '排序字段'}
        required
        items={items}
      />
      <Select
        filters={filters}
        name="order"
        label={en ? 'Sort order' : '排序方向'}
        required
        items={en ? { desc: 'Descending', asc: 'Ascending' } : { desc: '降序', asc: '升序' }}
      />
    </>
  );
}
export function Modal({
  title,
  close,
  children,
  busy = false,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
  busy?: boolean;
}) {
  const { locale } = useApp().state;
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    return () => el.close();
  }, []);
  return (
    <dialog
      className="adm-dialog"
      ref={ref}
      aria-labelledby={id}
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) close();
      }}
      onClick={(e) => {
        if (!busy && e.target === e.currentTarget) close();
      }}
    >
      <div>
        <header className="mp-hairline-b">
          <h2 id={id}>{title}</h2>
          <button
            className="adm-icon"
            type="button"
            aria-label={isEnglish(locale) ? 'Close' : '关闭'}
            disabled={busy}
            onClick={close}
          >
            <X size={18} />
          </button>
        </header>
        <div className="adm-dialog-body">{children}</div>
      </div>
    </dialog>
  );
}
export function ConfirmDialog({
  title,
  detail,
  action,
  done,
  message,
  close,
  danger = true,
}: {
  title: string;
  danger?: boolean;
  detail: ReactNode;
  action: () => Promise<unknown>;
  done: () => void;
  message: string;
  close: () => void;
}) {
  const en = isEnglish(useApp().state.locale);
  const { busy, error, run } = useAction();
  return (
    <Modal title={title} close={close} busy={busy}>
      <p>{detail}</p>
      <ErrorBar message={error} />
      <footer>
        <button className="adm-secondary" disabled={busy} onClick={close}>
          {en ? 'Cancel' : '取消'}
        </button>
        <button
          className={danger ? 'adm-danger' : 'adm-primary'}
          disabled={busy}
          onClick={() =>
            void run(action, message, () => {
              close();
              done();
            })
          }
        >
          {busy
            ? en
              ? 'Working…'
              : '处理中…'
            : en
              ? title
              : title.startsWith('确认')
                ? title
                : '确认' + title}
        </button>
      </footer>
    </Modal>
  );
}
export function Action({
  label,
  confirm,
  danger = !!confirm,
  action,
  done,
  message,
  disabled = false,
}: {
  label: string;
  confirm?: ReactNode;
  danger?: boolean;
  action: () => Promise<unknown>;
  done: () => void;
  message: string;
  disabled?: boolean;
}) {
  const en = isEnglish(useApp().state.locale);
  const [open, setOpen] = useState(false);
  const { busy, error, run } = useAction();
  return (
    <>
      <button
        type="button"
        className={danger ? 'adm-link danger' : 'adm-link'}
        disabled={disabled || busy}
        onClick={() => (confirm ? setOpen(true) : void run(action, message, done))}
      >
        {busy ? (en ? 'Working…' : '处理中…') : label}
      </button>
      {open && (
        <ConfirmDialog
          title={label}
          close={() => setOpen(false)}
          action={action}
          done={done}
          detail={confirm}
          danger={danger}
          message={message}
        />
      )}
      {error && <ErrorBar message={error} retry={() => void run(action, message, done)} />}
    </>
  );
}

export function OwnerFilter({ filters }: { filters: Filters }) {
  const en = isEnglish(useApp().state.locale);
  const [open, setOpen] = useState(false);
  const [label, setLabel] = useState('');
  return (
    <>
      <button className="adm-secondary" onClick={() => setOpen(true)}>
        {filters.params.owner_id ? label : en ? 'All owners' : '全部所有者'}
      </button>
      {open && (
        <Modal title={en ? 'Choose owner' : '选择所有者'} close={() => setOpen(false)}>
          <OwnerPicker
            pick={(id, name) => {
              filters.change('owner_id', id);
              setLabel(name);
              setOpen(false);
            }}
          />
        </Modal>
      )}
    </>
  );
}
export function OwnerPicker({
  pick,
  self,
}: {
  pick: (id: string, name: string) => void;
  self?: { id?: string; email: string };
}) {
  const en = isEnglish(useApp().state.locale);
  const filters = useQuery(self ? { limit: '10', status: 'active' } : { limit: '10' });
  const users = useResource(admin.listUsers, filters.params);
  return (
    <>
      <div className="adm-tools">
        <SearchBox filters={filters} label={en ? 'Search by name or email' : '搜索姓名或邮箱'} />
        <button className="adm-link" onClick={() => pick('', '')}>
          {en ? (self ? 'Me' : 'All owners') : self ? '本人' : '全部所有者'}
        </button>
      </div>
      <Results source={users} filters={filters} fallback={<ListSkeleton rows={5} />}>
        {(page) =>
          page.items.map((u) => (
            <button
              className="adm-pick"
              key={u.id}
              onClick={() =>
                u.id === self?.id
                  ? pick('', '')
                  : pick(u.id, self ? u.name + ' / ' + u.email : u.name)
              }
            >
              {u.name}
              <small>{u.email}</small>
            </button>
          ))
        }
      </Results>
    </>
  );
}
