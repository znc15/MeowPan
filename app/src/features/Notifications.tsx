import { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  Bell,
  Check,
  CheckCheck,
  CircleAlert,
  Clock,
  Download,
  Inbox,
  RefreshCw,
  ShieldCheck,
  Upload,
  X,
} from 'lucide-react';
import { ApiError, requestData, requestRaw, type PagedEnvelope } from '../lib/api';
import { messages, formatDateTime } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import { Notice } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import NotificationSubscriptions from './NotificationSubscriptions';

const path = '/api/v1/notifications';
interface Item {
  id: string;
  type: string;
  title: string;
  detail: string;
  occurred_at: string;
  read_at: string | null;
}

const titles: Record<string, string> = {
  'file.uploaded': 'Upload complete',
  'offline.succeeded': 'Remote download complete',
  'offline.failed': 'Remote download failed',
  'membership.expiring': 'Membership expires soon',
  'auth.login': 'New device sign-in',
  'oauth.login': 'Third-party sign-in',
  'auth.password_change': 'Password changed',
  'auth.identity_unlink': 'Sign-in account unlinked',
  'oauth.bind': 'Sign-in account linked',
  'totp.verify': 'Two-step verification enabled',
  'totp.disable': 'Two-step verification disabled',
  'token.create': 'API token created',
  'email.failed': 'Email delivery failed',
  'webhook.failed': 'Webhook delivery failed',
};

export default function Notifications() {
  const { state } = useApp();
  return state.authenticated ? <NotificationButton key={state.user.id} /> : null;
}

function NotificationButton() {
  const {
    state: { locale, transfers, backendJobs },
  } = useApp();
  const uploads = transfers.filter((t) => !t.archiveIds && t.status === 'done').length;
  const tasks = backendJobs.filter(
    (j) => j.kind === 'offline_download' && (j.status === 'succeeded' || j.status === 'failed'),
  ).length;
  const [open, setOpen] = useState(false);
  const [count, setCount] = useState<number>();
  const pending = useRef<AbortController | null>(null);
  const refresh = useCallback(() => {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    void requestData<{ unread: number }>(path + '/unread', { signal: controller.signal })
      .then(({ unread }) => {
        if (!controller.signal.aborted) setCount(unread);
      })
      .catch(() => {
        if (!controller.signal.aborted) setCount(undefined);
      });
  }, []);
  useEffect(() => {
    const update = () => {
      if (!document.hidden) refresh();
    };
    // A background polling loop would keep renewing idle sessions.
    const timer = window.setTimeout(update, 250);
    document.addEventListener('visibilitychange', update);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', update);
      pending.current?.abort();
    };
  }, [refresh, uploads, tasks]);
  const label = locale === 'en-US' ? 'Notifications' : '通知';
  const badge = count ? (locale === 'en-US' ? `${count} unread` : `${count} 条未读`) : '';
  return (
    <>
      <button
        type="button"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={[label, badge].filter(Boolean).join(locale === 'en-US' ? ', ' : '，')}
        title={badge || label}
        className="md-btn-organic-sq md-container-high md-text md-ctrl relative flex h-9 w-9 shrink-0 items-center justify-center sm:h-10 sm:w-10"
        onClick={() => setOpen(true)}
      >
        <Bell size={17} />
        {count ? (
          <span
            aria-hidden
            className="absolute -right-1 -top-1 min-w-[18px] rounded-full bg-[var(--rx-red-3)] px-1 text-center text-[12px] font-semibold leading-[18px] text-[var(--rx-red-11)]"
          >
            {count > 99 ? '99+' : count}
          </span>
        ) : null}
      </button>
      {open &&
        createPortal(
          <Center
            close={() => {
              setOpen(false);
              refresh();
            }}
            refresh={refresh}
            count={count}
          />,
          document.body,
        )}
    </>
  );
}

function Center({
  close,
  refresh,
  count,
}: {
  close: () => void;
  refresh: () => void;
  count?: number;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = locale === 'en-US';
  const ref = useRef<HTMLDialogElement>(null);
  const [settings, setSettings] = useState(false);
  const [locked, setLocked] = useState(false);
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    return () => el.close();
  }, []);
  return (
    <dialog
      ref={ref}
      aria-label={en ? 'Notifications' : '通知'}
      className="md-dialog m-auto w-[min(480px,calc(100%_-_24px))] max-w-none rounded-[var(--md-radius-sheet)] p-0 backdrop:bg-black/40"
      onCancel={(e) => {
        e.preventDefault();
        if (!locked) close();
      }}
      onClick={(e) => {
        if (!locked && e.currentTarget === e.target) close();
      }}
    >
      <div className="md-text flex max-h-[min(78dvh,660px)] flex-col text-[14px]">
        <header className="mp-hairline-b flex items-center justify-between gap-1 px-3 py-3 sm:px-5">
          <div className="mp-tabs">
            <button
              type="button"
              aria-pressed={!settings}
              disabled={locked}
              onClick={() => setSettings(false)}
            >
              {en ? 'Inbox' : '收件箱'}
            </button>
            <button
              type="button"
              aria-pressed={settings}
              disabled={locked}
              onClick={() => setSettings(true)}
            >
              {en ? 'Subscriptions' : '订阅设置'}
            </button>
          </div>
          <button
            type="button"
            disabled={locked}
            aria-label={en ? 'Close' : '关闭'}
            className="md-btn-text rounded-full p-2"
            onClick={close}
          >
            <X size={18} />
          </button>
        </header>
        {settings ? (
          <NotificationSubscriptions lock={setLocked} />
        ) : (
          <InboxList refresh={refresh} count={count} />
        )}
      </div>
    </dialog>
  );
}

function InboxList({ refresh, count }: { refresh: () => void; count?: number }) {
  const {
    state: { locale },
  } = useApp();
  const en = locale === 'en-US';
  const [pages, setPages] = useState<Item[][]>([]);
  const [page, setPage] = useState(1);
  const items = pages[page - 1];
  const [cursor, setCursor] = useState<string | null>(null);
  const pageCount = pages.length + (cursor ? 1 : 0);
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const load = useCallback(
    (target: number, cursor: string | null, signal?: AbortSignal) => {
      const first = path + '?limit=10';
      return requestRaw<PagedEnvelope<Item>>(
        first + (cursor ? '&cursor=' + encodeURIComponent(cursor) : ''),
        { signal },
      )
        .catch((e) => {
          if (!cursor || !(e instanceof ApiError) || e.code !== 'CURSOR_EXPIRED') throw e;
          target = 1;
          return requestRaw<PagedEnvelope<Item>>(first, { signal });
        })
        .then(({ data, page }) => {
          if (signal?.aborted) return;
          setError('');
          setCursor(page.next_cursor);
          if (target > 1 && !data.length) return;
          setPages((prev) => (target === 1 ? [data] : [...prev, data]));
          setPage(target);
          if (target === 1) refresh();
        })
        .catch((e) => {
          if (signal?.aborted) return;
          setError(formatError(locale, e));
        })
        .finally(() => {
          if (!signal?.aborted) setBusy(false);
        });
    },
    [locale, refresh],
  );
  useEffect(() => {
    const controller = new AbortController();
    void load(1, null, controller.signal);
    return () => controller.abort();
  }, [load]);
  const reload = (target = 1) => {
    setBusy(true);
    void load(target, target === 1 ? null : cursor);
  };
  const read = async (id?: string) => {
    if (!items?.length || busy) return;
    setError('');
    setBusy(true);
    try {
      await requestRaw<void>(path + '/read', {
        method: 'PUT',
        body: id ? { id } : { through: pages[0][0].id },
      });
      const now = new Date().toISOString();
      setPages(
        pages.map((rows) =>
          rows.map((item) =>
            item.read_at || (id && item.id !== id) ? item : { ...item, read_at: now },
          ),
        ),
      );
      refresh();
    } catch (e) {
      setError(formatError(locale, e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <div className="flex items-center justify-between gap-2 px-4 py-2 sm:px-5">
        <span className="mp-sub" role="status">
          {count === undefined ? '' : en ? `${count} unread` : `${count} 条未读`}
        </span>
        <div className="flex gap-1">
          <button
            type="button"
            className="mp-text disabled:opacity-50"
            disabled={
              busy ||
              !items?.length ||
              (!count && !pages.some((rows) => rows.some((v) => !v.read_at)))
            }
            onClick={() => void read()}
          >
            <CheckCheck size={16} />
            {en ? 'Mark all read' : '全部已读'}
          </button>
          <button
            type="button"
            className="mp-text"
            aria-label={en ? 'Refresh' : '刷新'}
            disabled={busy}
            onClick={() => reload()}
          >
            <RefreshCw size={16} />
          </button>
        </div>
      </div>
      <Notice error={error} />
      <div
        key={page}
        className={`mp-scroll min-h-0 overflow-auto overscroll-contain px-4 sm:px-5 ${pageCount > 1 ? 'h-[480px]' : 'pb-4'}`}
      >
        {items?.length === 0 && (
          <div className="md-text-variant flex flex-col items-center gap-3 py-10">
            <Inbox size={28} />
            {en ? 'No notifications' : '暂无通知'}
          </div>
        )}
        {items?.map((item) => {
          const failed = item.type.endsWith('.failed');
          const Icon = failed
            ? CircleAlert
            : item.type === 'file.uploaded'
              ? Upload
              : item.type === 'offline.succeeded'
                ? Download
                : item.type === 'membership.expiring'
                  ? Clock
                  : ShieldCheck;
          const title = en ? (titles[item.type] ?? item.title) : item.title;
          const detail =
            item.type === 'membership.expiring'
              ? formatDateTime(locale, item.detail)
              : en && failed && item.detail
                ? item.detail.includes('已停用')
                  ? 'Endpoint gone. Webhook disabled.'
                  : 'Check your subscription settings.'
                : item.detail;
          return (
            <div key={item.id} className="mp-hairline-t flex items-start gap-3 py-3">
              <span
                className={`mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-full ${failed ? 'bg-[var(--rx-red-3)] text-[var(--rx-red-11)]' : item.read_at ? 'md-container-high md-text-variant' : 'bg-[var(--rx-blue-3)] text-[var(--rx-blue-11)]'}`}
              >
                <Icon size={17} />
              </span>
              <div className="min-w-0 flex-1">
                <p className={item.read_at ? 'md-text-variant' : 'font-semibold'}>{title}</p>
                {detail && (
                  <p className="md-text-variant mt-0.5 [overflow-wrap:anywhere]">{detail}</p>
                )}
                <time className="mp-sub" dateTime={item.occurred_at}>
                  {formatDateTime(locale, item.occurred_at)}
                </time>
              </div>
              {!item.read_at && (
                <button
                  type="button"
                  className="mp-text"
                  disabled={busy}
                  title={en ? 'Mark read' : '标为已读'}
                  aria-label={(en ? 'Mark read: ' : '标为已读：') + title}
                  onClick={() => void read(item.id)}
                >
                  <Check size={17} />
                </button>
              )}
            </div>
          );
        })}
        {busy && !items && <Spinner label={messages[locale].loading} />}
      </div>
      <Pagination
        page={page}
        pages={pageCount}
        disabled={busy}
        onChange={(next) => {
          if (next > pages.length) reload(next);
          else {
            setError('');
            setPage(next);
          }
        }}
      />
    </>
  );
}
