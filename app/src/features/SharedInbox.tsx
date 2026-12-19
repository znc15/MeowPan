import { useEffect, useState } from 'react';
import { File, Folder, Pin, RefreshCw } from 'lucide-react';
import { Notice, Readout } from '../components/ui/Common';
import { apiUrl, requestData, requestRaw } from '../lib/api';
import { useAction, useResource, bytes, money, when } from '../lib/resources';
import { useApp } from '../lib/store';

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
type Submission = {
  id: string;
  display_name: string;
  parent_name: string;
  size_bytes: string;
  created_at: string;
};
const base = '/api/v1/share-submissions';
const incoming = () => requestData<Entry[]>('/api/v1/shares/incoming');
const submissions = () => requestData<Submission[]>(base);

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

export function SharedInbox() {
  const open = useOpenEntry();
  const source = useResource(incoming);
  return (
    <div className="mp-stack">
      <div className="mp-split">
        <span className="mp-sub">{source.data ? '共 ' + source.data.length + ' 项' : ''}</span>
        <button type="button" className="mp-text" onClick={source.reload}>
          <RefreshCw size={16} />
          刷新
        </button>
      </div>
      <Readout source={source}>
        {(items) =>
          items.length === 0 ? (
            <div className="mp-empty">还没有人与你共享文件</div>
          ) : (
            <div className="mp-grid">
              {items.map((v) => (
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
                    <small className="truncate">
                      {v.owner_name} / {v.expires_at ? when(v.expires_at) + ' 到期' : '长期有效'}
                    </small>
                    <span className="mp-row">
                      {v.pinned && (
                        <span className="mp-pill mp-status-info inline-flex items-center gap-1">
                          <Pin size={12} />
                          默认分享
                        </span>
                      )}
                      {v.has_password && <small>需提取码</small>}
                      {v.price_cents > 0 && <small>{money(v.price_cents)}</small>}
                    </span>
                  </span>
                </button>
              ))}
            </div>
          )
        }
      </Readout>
    </div>
  );
}

export function SubmissionInbox() {
  const source = useResource(submissions);
  const a = useAction();
  const [reject, setReject] = useState('');
  function decide(id: string, approve: boolean) {
    void a.run(
      () =>
        requestRaw<void>(base + '/' + encodeURIComponent(id), {
          method: 'POST',
          body: { approve },
        }),
      approve ? '已接收到目录' : '已拒绝投稿',
      source.reload,
    );
  }
  return (
    <div className="mp-stack">
      <div className="mp-split">
        <span className="mp-sub">{source.data ? '待审核 ' + source.data.length + ' 项' : ''}</span>
        <button type="button" className="mp-text" onClick={source.reload}>
          <RefreshCw size={16} />
          刷新
        </button>
      </div>
      <Notice error={a.error} />
      <Readout source={source}>
        {(items) =>
          items.length === 0 ? (
            <div className="mp-empty">暂无待审核的投稿</div>
          ) : (
            items.map((v) => (
              <div key={v.id} className="mp-split mp-line">
                <div className="min-w-0">
                  <h3 className="truncate">{v.display_name}</h3>
                  <small>
                    {bytes(v.size_bytes)} / {v.parent_name || '目标目录已删除'} /{' '}
                    {when(v.created_at)}
                  </small>
                </div>
                <div className="mp-row">
                  {reject === v.id ? (
                    <>
                      <button className="mp-text" onClick={() => setReject('')}>
                        取消
                      </button>
                      <button
                        className="mp-danger"
                        disabled={a.busy}
                        onClick={() => decide(v.id, false)}
                      >
                        确认拒绝并删除
                      </button>
                    </>
                  ) : (
                    <>
                      <a className="mp-text" href={apiUrl(base + '/' + encodeURIComponent(v.id))}>
                        下载检查
                      </a>
                      <button className="mp-text" onClick={() => setReject(v.id)}>
                        拒绝
                      </button>
                      <button
                        className="mp-tonal"
                        disabled={a.busy || !v.parent_name}
                        onClick={() => decide(v.id, true)}
                      >
                        接收
                      </button>
                    </>
                  )}
                </div>
              </div>
            ))
          )
        }
      </Readout>
    </div>
  );
}
