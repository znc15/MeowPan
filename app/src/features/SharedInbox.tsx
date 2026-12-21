import { lazy, useEffect, useState } from 'react';
import { ChevronLeft, ChevronRight, File, Folder, Pin, RefreshCw } from 'lucide-react';
import CollectionSearch from '../components/ui/CollectionSearch';
import { Readout } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import Select from '../components/ui/Select';
import { query, requestData, type AdminPage } from '../lib/api';
import { formatError } from '../lib/i18n/errors';
import { money } from '../lib/resources';
import { useApp } from '../lib/store';
import type { UserProfile } from '../lib/types';
import ShareExpiry from './ShareExpiry';
import './SharedInbox.css';
import { isNonChineseLocale } from '../lib/appearance';

type Entry = {
  share_id: string;
  node_id: string;
  node_name: string;
  node_kind: 'file' | 'folder';
  token: string;
  owner_name: string;
  pinned: boolean;
  price_cents: number;
  expires_at: string | null;
  has_password: boolean;
};
type View = { page: number; q: string; kind: string; defaults: boolean };
const initial: View = { page: 1, q: '', kind: '', defaults: false };
// Opening a guest link unmounts the workspace. Keep only the view, never its contents.
const positions = {
  inbox: new WeakMap<UserProfile, View>(),
  sidebar: new WeakMap<UserProfile, View>(),
};
const refreshEvent = 'meowpan:incoming-refresh';
const reload = () => window.dispatchEvent(new Event(refreshEvent));

function useIncoming(scope: keyof typeof positions) {
  const { user, locale } = useApp().state;
  const sidebar = scope === 'sidebar';
  const [view, setView] = useState(
    () => positions[scope].get(user) ?? { ...initial, defaults: sidebar },
  );
  const [result, setResult] = useState<{ view: View; data?: AdminPage<Entry>; error?: unknown }>();
  const [loading, setLoading] = useState(true);
  const current = result?.view === view ? result : undefined;

  useEffect(() => {
    if (current?.data) positions[scope].set(user, { ...view, page: current.data.page });
  }, [scope, user, view, current]);

  useEffect(() => {
    const { q, kind, defaults } = view;
    let page = view.page;
    const controller = new AbortController();
    const { signal } = controller;
    let pending = false;
    let timer: number;
    async function load() {
      if (document.hidden || pending) return;
      window.clearTimeout(timer);
      pending = true;
      setLoading(true);
      try {
        const params = query({
          page,
          limit: sidebar ? 4 : 10,
          q: q.trim(),
          kind,
          defaults: defaults || undefined,
        });
        const data = await requestData<AdminPage<Entry>>('/api/v1/shares/incoming' + params, {
          signal,
        });
        if (signal.aborted) return;
        const last = Math.max(1, data.total_pages);
        if (!data.items.length && page > last) {
          setView({ ...view, page: last });
          return;
        }
        page = data.page;
        const now = Date.now();
        const items = data.items.filter((v) => !v.expires_at || Date.parse(v.expires_at) > now);
        setResult({ view, data: { ...data, items } });
        const next = Math.min(
          ...items.map((v) => (v.expires_at ? Date.parse(v.expires_at) : Infinity)),
        );
        if (Number.isFinite(next)) {
          timer = window.setTimeout(
            () => {
              setResult(undefined);
              void load();
            },
            Math.min(next - now, 2_147_483_647),
          );
        }
      } catch (error) {
        if (!signal.aborted) setResult({ view, error });
      } finally {
        pending = false;
        if (!signal.aborted) setLoading(false);
      }
    }
    timer = window.setTimeout(load, q.trim() && page === 1 ? 240 : 0);
    window.addEventListener('focus', load, { signal });
    window.addEventListener(refreshEvent, load, { signal });
    document.addEventListener('visibilitychange', load, { signal });
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [sidebar, view]);

  return {
    view,
    setView,
    setPage: (page: number) => setView({ ...view, page }),
    data: sidebar ? result?.data : current?.data,
    error: current?.error ? formatError(locale, current.error) : undefined,
    loading: loading || !current,
  };
}

function useOpenEntry() {
  const { patch, navigatePath, openOverlay } = useApp();
  return (v: Entry) => {
    patch({ guestShareToken: v.token, activeShareOverlayId: null });
    openOverlay('share');
    navigatePath('/s/' + encodeURIComponent(v.token) + '?node_id=' + encodeURIComponent(v.node_id));
  };
}

function PinnedLinks() {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const open = useOpenEntry();
  const { data, error, loading, setPage } = useIncoming('sidebar');
  const label = en ? 'Group defaults' : '默认分享';
  if (error) {
    const retry = en ? 'Reload group defaults' : '重新加载默认分享';
    return (
      <button
        type="button"
        className="md-nav-pill flex h-10 w-full items-center gap-3 px-3 text-[13px]"
        id="default-shares-retry"
        aria-label={retry}
        title={retry}
        onClick={reload}
        disabled={loading}
      >
        <RefreshCw size={18} />
        <span className="rail-hide">{retry}</span>
      </button>
    );
  }
  if (!data?.items.length) return null;
  const prev = en ? 'Previous group defaults' : '上一页默认分享';
  const next = en ? 'Next group defaults' : '下一页默认分享';
  return (
    <div
      id="default-shares"
      role="group"
      aria-label={label}
      aria-busy={loading}
      data-page={data.page}
    >
      {data.total_pages > 1 && (
        <div className="rail-hide flex items-center gap-1 pl-3 text-xs md-text-variant">
          <span className="mr-auto truncate font-medium">{label}</span>
          <button
            type="button"
            id="default-shares-prev"
            className="md-btn-text grid h-8 w-8 place-items-center rounded-full disabled:opacity-40"
            aria-label={prev}
            title={prev}
            disabled={loading || data.page === 1}
            onClick={() => setPage(data.page - 1)}
          >
            <ChevronLeft size={16} />
          </button>
          <span className="tabular-nums" aria-live="polite">
            {data.page}/{data.total_pages}
          </span>
          <button
            type="button"
            id="default-shares-next"
            className="md-btn-text grid h-8 w-8 place-items-center rounded-full disabled:opacity-40"
            aria-label={next}
            title={next}
            disabled={loading || data.page === data.total_pages}
            onClick={() => setPage(data.page + 1)}
          >
            <ChevronRight size={16} />
          </button>
        </div>
      )}
      {data.items.map((v) => (
        <button
          key={v.share_id + ':' + v.node_id}
          type="button"
          data-default-share-id={v.share_id}
          data-node-id={v.node_id}
          title={v.node_name}
          aria-label={v.node_name + ' / ' + v.owner_name}
          disabled={loading}
          className="md-nav-pill md-ripple flex h-10 w-full min-w-0 items-center gap-3 px-3 text-[13px] leading-none"
          onClick={() => open(v)}
        >
          <Pin size={18} className="shrink-0" />
          <span className="rail-hide truncate">{v.node_name}</span>
        </button>
      ))}
    </div>
  );
}

export function DefaultShareLinks() {
  const { state } = useApp();
  const [desktop, setDesktop] = useState(() => window.matchMedia('(min-width: 1024px)').matches);
  useEffect(() => {
    const media = window.matchMedia('(min-width: 1024px)');
    const update = () => setDesktop(media.matches);
    media.addEventListener('change', update);
    return () => media.removeEventListener('change', update);
  }, []);
  return desktop &&
    state.authenticated &&
    state.user.id &&
    state.features.public_share_enabled !== false ? (
    <PinnedLinks key={state.user.id + ':' + state.user.group} />
  ) : null;
}

export function SharedInbox() {
  const en = isNonChineseLocale(useApp().state.locale);
  const open = useOpenEntry();
  const { data, error, loading, view, setView, setPage } = useIncoming('inbox');
  const { q, kind, defaults } = view;
  const filter = (change: Partial<View>) => setView({ ...view, ...change, page: 1 });
  const filtered = q.trim() || kind || defaults;
  const refresh = en ? 'Refresh' : '刷新';
  const pinned = en ? 'Group defaults' : '默认分享';
  useEffect(() => {
    document.getElementById('content-scroll')?.scrollTo(0, 0);
  }, [view]);

  return (
    <section id="shared-inbox" className="mp-stack" aria-busy={loading} data-page={data?.page}>
      <div className="incoming-tools">
        <CollectionSearch
          label={en ? 'Search by name or owner' : '搜索文件名或共享者'}
          value={q}
          onChange={(q) => filter({ q })}
        />
        <Select
          id="incoming-kind"
          label={en ? 'Item type' : '类型'}
          value={kind}
          options={
            en
              ? { '': 'All types', folder: 'Folders', file: 'Files' }
              : { '': '全部类型', folder: '文件夹', file: '文件' }
          }
          onChange={(kind) => filter({ kind })}
        />
        <button
          type="button"
          id="incoming-defaults"
          aria-pressed={defaults}
          onClick={() => filter({ defaults: !defaults })}
        >
          <Pin size={16} />
          {pinned}
        </button>
        <span className="mp-sub tabular-nums" id="incoming-total" aria-live="polite">
          {data &&
            (en ? (data.total === 1 ? '1 item' : `${data.total} items`) : `共 ${data.total} 项`)}
        </span>
        <button
          type="button"
          id="incoming-refresh"
          className="mp-text"
          aria-label={refresh}
          title={refresh}
          disabled={loading}
          onClick={reload}
        >
          <RefreshCw size={16} />
          <span>{refresh}</span>
        </button>
      </div>
      <Readout source={{ data, error, reload }}>
        {(list) =>
          !list.items.length ? (
            <div className="mp-empty">
              {filtered ? (
                <>
                  <p>{en ? 'No matching shares' : '没有匹配的分享'}</p>
                  <button
                    type="button"
                    id="incoming-clear"
                    className="mp-text mt-2"
                    onClick={() => setView(initial)}
                  >
                    {en ? 'Clear filters' : '清除筛选'}
                  </button>
                </>
              ) : en ? (
                'Nothing shared with you yet'
              ) : (
                '暂无共享内容'
              )}
            </div>
          ) : (
            <div>
              {list.items.map((v) => (
                <button
                  key={v.share_id + ':' + v.node_id}
                  type="button"
                  data-incoming-id={v.share_id}
                  data-node-id={v.node_id}
                  data-kind={v.node_kind}
                  data-pinned={v.pinned}
                  className="incoming-row"
                  onClick={() => open(v)}
                >
                  <span className="incoming-icon">
                    {v.node_kind === 'folder' ? <Folder size={20} /> : <File size={20} />}
                  </span>
                  <strong className="truncate font-semibold" title={v.node_name}>
                    {v.node_name}
                  </strong>
                  <small className="incoming-owner truncate" title={v.owner_name}>
                    {v.owner_name}
                  </small>
                  <span className="incoming-access">
                    {v.pinned && (
                      <span className="mp-pill mp-status-info inline-flex items-center gap-1">
                        <Pin size={12} />
                        {en ? 'Default' : '默认分享'}
                      </span>
                    )}
                    {v.has_password && <small>{en ? 'Code required' : '需提取码'}</small>}
                    {v.price_cents > 0 && <small>{money(v.price_cents)}</small>}
                  </span>
                  <small className="incoming-expiry">
                    <ShareExpiry at={v.expires_at} />
                  </small>
                </button>
              ))}
              <Pagination
                page={list.page}
                pages={list.total_pages}
                onChange={setPage}
                disabled={loading}
              />
            </div>
          )
        }
      </Readout>
    </section>
  );
}

export const SubmissionInbox = lazy(() => import('./SubmissionInbox'));
