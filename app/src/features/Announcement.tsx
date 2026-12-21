import { useCallback, useEffect, useRef, useState, useMemo } from 'react';
import { Check, ChevronDown, Megaphone, Pin, RefreshCw } from 'lucide-react';
import { requestData, requestRaw, type AdminPage } from '../lib/api';
import { formatDateTime } from '../lib/i18n';
import { useApp } from '../lib/store';
import { useResource, useAction } from '../lib/resources';
import { Notice } from '../components/ui/Common';
import Spinner from '../components/ui/Spinner';
import Pagination from '../components/ui/Pagination';
import { isNonChineseLocale } from '../lib/appearance';

const base = '/api/v1/announcements';
interface Bulletin {
  id: string;
  title: string;
  content: string;
  revision: number;
  pinned: boolean;
  starts_at: string | null;
  ends_at: string | null;
  updated_at: string;
  read_at: string | null;
}

export interface AnnouncementSummary {
  unread: number;
  popup: Bulletin | null;
  next_change_at: string | null;
}

const markRead = (item: Bulletin) =>
  requestRaw<void>(base + '/' + encodeURIComponent(item.id) + '/read', {
    method: 'POST',
    body: { revision: item.revision },
  });

type LoginMessage = { message?: string; revision?: string };

// The site-wide login message predates scheduled announcements. Show at most
// one dialog per visit and keep the remaining notices in the notification center.
export default function Announcement({
  popup,
  refresh,
  blocked,
}: {
  popup?: Bulletin | null;
  refresh: () => void;
  blocked: boolean;
}) {
  const {
    state: { siteAnnouncement, locale },
  } = useApp();
  const load = useCallback(
    () =>
      siteAnnouncement
        ? requestData<LoginMessage>('/api/v1/announcement')
        : Promise.resolve<LoginMessage>({}),
    [siteAnnouncement],
  );
  const legacy = useResource(load);
  const [dismissed, setDismissed] = useState(false);
  if (dismissed || blocked || (!legacy.data && !legacy.error)) return null;
  const { message, revision } = legacy.data ?? {};
  const dismiss = () => setDismissed(true);
  if (message)
    return (
      <Prompt
        key={revision}
        title={isNonChineseLocale(locale) ? 'Site announcement' : '站点公告'}
        content={message}
        dismiss={dismiss}
        confirm={() =>
          requestRaw<void>('/api/v1/announcement/read', { method: 'POST', body: { revision } })
        }
      />
    );
  if (!popup) return null;
  return (
    <Prompt
      key={popup.id + ':' + popup.revision}
      title={popup.title}
      content={popup.content}
      dismiss={dismiss}
      confirm={async () => {
        await markRead(popup);
        refresh();
      }}
    />
  );
}

function Prompt({
  title,
  content,
  dismiss,
  confirm,
}: {
  title: string;
  content: string;
  dismiss: () => void;
  confirm: () => Promise<void>;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const ref = useRef<HTMLDialogElement>(null);
  const action = useAction();
  useEffect(() => {
    const dialog = ref.current!;
    if (document.querySelector('dialog[open],#modal-root:not(.hidden)')) return;
    dialog.showModal();
    return () => dialog.close();
  }, []);
  return (
    <dialog
      ref={ref}
      className="mp-dialog-anim mp-announce-dialog md-dialog mp-hairline m-auto w-[min(92vw,440px)] rounded-[var(--md-radius-sheet)] p-0"
      aria-labelledby="announcement-heading"
      onCancel={(e) => {
        e.preventDefault();
        dismiss();
      }}
      onClick={(e) => {
        if (e.currentTarget === e.target && !action.busy) dismiss();
      }}
    >
      <div className="mp-popup">
        <header className="flex items-center gap-3">
          <Megaphone className="shrink-0 text-[var(--md-primary)]" size={20} />
          <h2 id="announcement-heading" className="[overflow-wrap:anywhere]">
            {title}
          </h2>
        </header>
        <p className="max-h-[48dvh] overflow-auto whitespace-pre-wrap text-[14px] leading-relaxed [overflow-wrap:anywhere]">
          {content}
        </p>
        <Notice error={action.error} />
        <div className="mp-end">
          <button type="button" className="mp-text" disabled={action.busy} onClick={dismiss}>
            {en ? 'Later' : '稍后'}
          </button>
          <button
            type="button"
            className="mp-button"
            disabled={action.busy}
            onClick={() => void action.run(confirm, '', dismiss)}
          >
            {en ? 'Got it' : '知道了'}
          </button>
        </div>
      </div>
    </dialog>
  );
}

type Page = AdminPage<Bulletin> & { unread: number; next_change_at: string | null };
const loadPage = ({ page }: { page?: number | string | boolean }) =>
  requestData<Page>(base + '?page=' + page + '&limit=10');

export function AnnouncementList({ refresh, stamp }: { refresh: () => void; stamp?: string }) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [page, turn] = useState(1);
  const [expanded, expand] = useState<string>();
  const params = useMemo(() => ({ page, stamp }), [page, stamp]);
  const source = useResource(loadPage, params);
  const data = source.data;
  if (data && page > Math.max(1, data.total_pages)) turn(Math.max(1, data.total_pages));
  const change = (n: number) => {
    expand(undefined);
    turn(n);
  };
  return (
    <>
      <div className="flex items-center justify-between px-4 py-2 sm:px-5">
        <span className="mp-sub" role="status">
          {data && (en ? data.unread + ' unread' : data.unread + ' 条未读')}
        </span>
        <button
          type="button"
          className="mp-text"
          aria-label={en ? 'Refresh' : '刷新'}
          onClick={() => {
            if (!stamp) source.reload();
            refresh();
          }}
        >
          <RefreshCw size={16} />
        </button>
      </div>
      {source.error ? (
        <div className="px-4 pb-4">
          <Notice error={source.error} />
        </div>
      ) : !data ? (
        <Spinner />
      ) : (
        <>
          <div
            className="mp-scroll min-h-0 overflow-auto overscroll-contain px-4 pb-4 sm:px-5"
            key={data.page}
          >
            {data.total === 0 ? (
              <div className="md-text-variant flex flex-col items-center gap-3 py-10">
                <Megaphone size={26} />
                {en ? 'No announcements' : '暂无公告'}
              </div>
            ) : null}
            {data.items.map((item) => (
              <AnnouncementRow
                key={item.id + ':' + item.revision}
                item={item}
                open={expanded === item.id}
                toggle={() => expand(expanded === item.id ? undefined : item.id)}
                refresh={refresh}
              />
            ))}
          </div>
          <Pagination page={data.page} pages={data.total_pages} onChange={change} />
        </>
      )}
    </>
  );
}

function AnnouncementRow({
  item,
  open,
  toggle,
  refresh,
}: {
  item: Bulletin;
  open: boolean;
  toggle: () => void;
  refresh: () => void;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const action = useAction();
  const when =
    item.starts_at && item.starts_at > item.updated_at ? item.starts_at : item.updated_at;
  return (
    <article className="mp-hairline-t">
      <button
        type="button"
        className="flex w-full items-center gap-3 py-3 text-left"
        aria-expanded={open}
        onClick={toggle}
      >
        <span className="min-w-0 flex-1">
          <span className="flex items-center gap-2">
            {!item.read_at && (
              <span
                className="size-2 shrink-0 rounded-full bg-[var(--md-primary)]"
                aria-label={en ? 'Unread' : '未读'}
              />
            )}
            <span
              className={`${open ? '[overflow-wrap:anywhere]' : 'truncate'} ${item.read_at ? 'md-text-variant' : 'font-semibold'}`}
            >
              {item.title}
            </span>
          </span>
          <span className="mp-sub mt-1 flex flex-wrap items-center gap-2">
            {item.pinned && (
              <span className="inline-flex items-center gap-1 text-[var(--md-primary)]">
                <Pin size={13} />
                {en ? 'Pinned' : '置顶'}
              </span>
            )}
            <time dateTime={when}>{formatDateTime(locale, when)}</time>
          </span>
        </span>
        <ChevronDown
          size={16}
          className={`shrink-0 transition-transform duration-[250ms] ease-out ${open ? 'rotate-180' : 'rotate-0'}`}
        />
      </button>
      <div
        inert={!open}
        aria-hidden={!open || undefined}
        className="mp-announce-collapse"
        data-open={open ? 'true' : 'false'}
      >
        <div className="overflow-hidden">
          <div className="space-y-3 pb-4">
            <p className="whitespace-pre-wrap leading-relaxed [overflow-wrap:anywhere]">
              {item.content}
            </p>
            <Notice error={action.error} />
            <div className="flex flex-wrap items-center justify-between gap-1">
              <span className="mp-sub">
                {item.ends_at && (en ? 'Ends ' : '截止 ') + formatDateTime(locale, item.ends_at)}
              </span>
              {item.read_at ? (
                <span className="mp-sub inline-flex items-center gap-1">
                  <Check size={14} />
                  {en ? 'Read' : '已读'}
                </span>
              ) : (
                <button
                  className="mp-tonal"
                  type="button"
                  disabled={action.busy}
                  onClick={() => void action.run(() => markRead(item), '', refresh)}
                >
                  <Check size={16} />
                  {en ? 'Mark read' : '标为已读'}
                </button>
              )}
            </div>
          </div>
        </div>
      </div>
    </article>
  );
}
