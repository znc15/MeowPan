import { lazy, useEffect, useState } from 'react';
import { File, Folder, Pin, RefreshCw } from 'lucide-react';
import { Readout } from '../components/ui/Common';
import Pagination, { usePagination } from '../components/ui/Pagination';
import { requestData } from '../lib/api';
import { useResource, money } from '../lib/resources';
import { useApp } from '../lib/store';
import ShareExpiry from './ShareExpiry';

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
const incoming = () => requestData<Entry[]>('/api/v1/shares/incoming');

function useOpenEntry() {
  const { patch, navigatePath, openOverlay } = useApp();
  return (v: Entry) => {
    patch({ guestShareToken: v.token, activeShareOverlayId: null });
    openOverlay('share');
    navigatePath('/s/' + encodeURIComponent(v.token) + '?node_id=' + encodeURIComponent(v.node_id));
  };
}

const shortcuts = () => requestData<Entry[]>('/api/v1/shares/incoming?defaults=true');
function PinnedLinks() {
  const open = useOpenEntry();
  const { data, reload } = useResource(shortcuts);
  useEffect(() => {
    window.addEventListener('focus', reload);
    return () => window.removeEventListener('focus', reload);
  }, [reload]);
  return data?.map((v) => (
    <button
      key={v.share_id + ':' + v.node_id}
      type="button"
      title={v.node_name}
      className="md-nav-pill md-ripple flex h-10 w-full min-w-0 items-center gap-3 px-3 text-[13px] leading-none"
      onClick={() => open(v)}
    >
      <Pin size={18} className="shrink-0" />
      <span className="rail-hide truncate">{v.node_name}</span>
    </button>
  ));
}

export function DefaultShareLinks() {
  const { state } = useApp();
  return state.authenticated ? <PinnedLinks key={state.user.id} /> : null;
}

function useInbox<T>(load: () => Promise<T[]>) {
  const source = useResource(load);
  // Keep the current page during reload; clamp only after the new list arrives.
  const [last, setLast] = useState<T[]>([]);
  if (source.data && source.data !== last) setLast(source.data);
  const list = usePagination(source.data ?? last);
  useEffect(() => {
    document.getElementById('content-scroll')?.scrollTo(0, 0);
  }, [list.page]);
  return { source, list };
}

export function SharedInbox() {
  const en = useApp().state.locale === 'en-US';
  const open = useOpenEntry();
  const { source, list } = useInbox(incoming);
  return (
    <div className="mp-stack">
      <div className="mp-split">
        <span className="mp-sub">
          {source.data && (en ? `${list.total} items` : `共 ${list.total} 项`)}
        </span>
        <button type="button" className="mp-text" onClick={source.reload}>
          <RefreshCw size={16} />
          {en ? 'Refresh' : '刷新'}
        </button>
      </div>
      <Readout source={source}>
        {(items) =>
          items.length === 0 ? (
            <div className="mp-empty">
              {en ? 'No files shared with you yet' : '还没有人与你共享文件'}
            </div>
          ) : (
            <div className="mp-grid">
              {list.items.map((v) => (
                <button
                  key={v.share_id + ':' + v.node_id}
                  type="button"
                  className="md-block-card flex min-w-0 items-center gap-3 p-4 text-left"
                  onClick={() => open(v)}
                >
                  <span className="mp-tonal shrink-0">
                    {v.node_kind === 'folder' ? <Folder size={20} /> : <File size={20} />}
                  </span>
                  <span className="grid min-w-0 flex-1 gap-1">
                    <strong className="truncate">{v.node_name}</strong>
                    <small className="break-words">
                      {v.owner_name} / <ShareExpiry at={v.expires_at} />
                    </small>
                    <span className="mp-row">
                      {v.pinned && (
                        <span className="mp-pill mp-status-info inline-flex items-center gap-1">
                          <Pin size={12} />
                          {en ? 'Pinned' : '默认分享'}
                        </span>
                      )}
                      {v.has_password && <small>{en ? 'Code required' : '需提取码'}</small>}
                      {v.price_cents > 0 && <small>{money(v.price_cents)}</small>}
                    </span>
                  </span>
                </button>
              ))}
            </div>
          )
        }
      </Readout>
      {source.data && <Pagination page={list.page} pages={list.pages} onChange={list.setPage} />}
    </div>
  );
}

export const SubmissionInbox = lazy(() => import('./SubmissionInbox'));
