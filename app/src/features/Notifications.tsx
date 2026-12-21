import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Bell, X } from 'lucide-react';
import { requestData } from '../lib/api';
import { isNonChineseLocale } from '../lib/appearance';
import { sendDesktopNotification } from '../lib/desktopNotify';
import { prefetchProps } from '../lib/prefetch';
import { useApp } from '../lib/store';
import { ListSkeleton } from '../components/ui/Skeleton';
import type { AnnouncementSummary } from './Announcement';
import './notifications.css';

const loadAnnouncement = () => import('./Announcement');
const loadInboxList = () => import('./InboxList');
const loadNotificationSubs = () => import('./NotificationSubscriptions');
const Announcement = lazy(loadAnnouncement);
const AnnouncementList = lazy(() =>
  loadAnnouncement().then((m) => ({ default: m.AnnouncementList })),
);
const InboxList = lazy(loadInboxList);
const NotificationSubscriptions = lazy(loadNotificationSubs);

const path = '/api/v1/notifications';
interface Summary {
  unread: number;
  announcements?: AnnouncementSummary;
  server_time?: string;
}

export default function Notifications() {
  const { state } = useApp();
  return state.authenticated ? <NotificationButton key={state.user.id} /> : null;
}

function NotificationButton() {
  const {
    state: { locale, transfers, backendJobs, overlay, siteAnnouncement },
  } = useApp();
  const uploads = transfers.filter(
    (t) => !t.archiveIds && !t.downloadId && t.status === 'done',
  ).length;
  const tasks = backendJobs.filter(
    (j) => j.kind === 'offline_download' && (j.status === 'succeeded' || j.status === 'failed'),
  ).length;
  const [open, setOpen] = useState(false);
  const [summary, setSummary] = useState<Summary>();
  const pending = useRef<AbortController | null>(null);
  const prevUnreadRef = useRef<number | undefined>(undefined);
  const en = isNonChineseLocale(locale);
  const refresh = useCallback(() => {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    void requestData<Summary>(path + '/unread?announcements=1', { signal: controller.signal })
      .then((data) => {
        if (!controller.signal.aborted) setSummary(data);
      })
      .catch(() => {
        if (!controller.signal.aborted) setSummary(undefined);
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
  // Wake once at a known publication or expiry, using the server's clock.
  useEffect(() => {
    const next = summary?.announcements?.next_change_at;
    if (!next || !summary.server_time) return;
    const delay = Date.parse(next) - Date.parse(summary.server_time);
    if (!Number.isFinite(delay)) return;
    const timer = window.setTimeout(
      () => {
        if (!document.hidden) refresh();
      },
      Math.min(2147483647, Math.max(250, delay + 50)),
    );
    return () => window.clearTimeout(timer);
  }, [summary, refresh]);
  const count =
    summary?.unread === undefined
      ? undefined
      : summary.unread + (summary.announcements?.unread ?? 0);

  useEffect(() => {
    if (count === undefined) return;
    const prev = prevUnreadRef.current;
    prevUnreadRef.current = count;
    if (prev !== undefined && count > prev) {
      const added = count - prev;
      sendDesktopNotification({
        title: en ? 'New notifications' : '收到新通知',
        body: en
          ? `${added} new notification${added === 1 ? '' : 's'} (${count} unread)`
          : `新增 ${added} 条消息（共 ${count} 条未读）`,
        tag: 'meowpan-inbox-unread',
        onClick: () => setOpen(true),
      });
    }
  }, [count, en]);

  const label = en ? 'Notifications' : '通知';
  const badge = count ? (en ? `${count} unread` : `${count} 条未读`) : '';
  return (
    <>
      <button
        type="button"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={[label, badge].filter(Boolean).join(en ? ', ' : '，')}
        title={badge || label}
        className="md-btn-organic-sq md-container-high md-text md-ctrl relative flex h-9 w-9 shrink-0 items-center justify-center sm:h-10 sm:w-10"
        {...prefetchProps('workspace:notifications', () =>
          Promise.all([loadInboxList(), loadAnnouncement()]),
        )}
        onClick={() => setOpen(true)}
      >
        <Bell size={17} />
        {count ? (
          <span
            aria-hidden
            className="pointer-events-none absolute -right-1 -top-1 inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[var(--rx-red-9)] px-1 text-[12px] font-semibold leading-none tabular-nums text-white ring-[1.5px] ring-[var(--md-surface)]"
          >
            {count > 99 ? '99+' : count}
          </span>
        ) : null}
      </button>
      {(siteAnnouncement || summary?.announcements?.popup) &&
        createPortal(
          <Suspense fallback={null}>
            <Announcement
              key={siteAnnouncement}
              popup={summary?.announcements?.popup}
              refresh={refresh}
              blocked={open || !!overlay}
            />
          </Suspense>,
          document.body,
        )}
      {open &&
        createPortal(
          <Center
            close={() => {
              setOpen(false);
              refresh();
            }}
            refresh={refresh}
            summary={summary}
          />,
          document.body,
        )}
    </>
  );
}

function Center({
  close,
  refresh,
  summary,
}: {
  close: () => void;
  refresh: () => void;
  summary?: Summary;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const ref = useRef<HTMLDialogElement>(null);
  const notices = summary?.announcements?.unread ?? 0;
  const [tab, select] = useState<'inbox' | 'notices' | 'settings'>(
    notices && !summary?.unread ? 'notices' : 'inbox',
  );
  const tabs = [
    ['inbox', en ? 'Inbox' : '收件箱', summary?.unread],
    ['notices', en ? 'Notices' : '公告', notices],
    ['settings', en ? 'Subscriptions' : '订阅设置', 0],
  ] as const;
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
      className="mp-dialog-anim mp-notify-dialog md-dialog mp-hairline m-auto w-[min(540px,calc(100%_-_24px))] max-w-none rounded-[var(--md-radius-sheet)] p-0"
      onCancel={(e) => {
        e.preventDefault();
        if (!locked) close();
      }}
      onClick={(e) => {
        if (!locked && e.currentTarget === e.target) close();
      }}
    >
      <div className="mp-notify-panel md-text flex max-h-[min(78dvh,660px)] flex-col overflow-hidden text-[14px]">
        <header className="mp-hairline-b flex shrink-0 items-center justify-between gap-1 px-3 py-3 sm:px-5">
          <div className="mp-tabs mp-notify-tabs">
            {tabs.map(([id, label, n]) => (
              <button
                type="button"
                key={id}
                aria-pressed={tab === id}
                disabled={locked}
                onClick={() => select(id)}
              >
                {label}
                {n ? <span className="mp-notify-count">{n > 99 ? '99+' : n}</span> : null}
              </button>
            ))}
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
        <Suspense
          fallback={
            <div className="p-4">
              <ListSkeleton rows={5} />
            </div>
          }
        >
          {tab === 'settings' ? (
            <NotificationSubscriptions lock={setLocked} />
          ) : tab === 'notices' ? (
            <AnnouncementList refresh={refresh} stamp={summary?.server_time} />
          ) : (
            <InboxList refresh={refresh} count={summary?.unread} close={close} />
          )}
        </Suspense>
      </div>
    </dialog>
  );
}
