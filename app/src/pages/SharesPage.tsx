import { useEffect, useState, type CSSProperties } from 'react';
import ShareAccess from '../features/ShareAccess';
import ShareExpiry from '../features/ShareExpiry';
import { SharedInbox, SubmissionInbox } from '../features/SharedInbox';
import { CollectionError, Popup, Tabs } from '../components/ui/Common';
import { Icon } from '../components/ui/Icon';
import Pagination, { usePagination } from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import { api, formatApiErrorMessage } from '../lib/api';
import { formatBytes, getFileMeta } from '../lib/format';
import { getFilteredShares } from '../lib/select';
import { useApp } from '../lib/store';
import type { Share } from '../lib/types';

function copyFallback(text: string): boolean {
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.appendChild(ta);
  ta.select();
  let ok: boolean;
  try {
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }
  document.body.removeChild(ta);
  return ok;
}

function ResetCodeDialog({ share }: { share: Share }) {
  const { toast, closeModal, refreshShares } = useApp();
  const [phase, setPhase] = useState<'confirm' | 'loading' | 'result'>('confirm');
  const [code, setCode] = useState('');
  const [error, setError] = useState('');

  const confirmReset = async () => {
    setPhase('loading');
    setError('');
    try {
      const res = await api.shares.resetCode(share.id);
      setCode(res.extract_code);
      setPhase('result');
      void refreshShares();
    } catch (err) {
      setError(formatApiErrorMessage(err));
      setPhase('confirm');
    }
  };

  const copyCode = () => {
    const fallback = () => {
      if (copyFallback(code)) toast('已复制提取码');
      else toast('复制失败，请手动选择输入框中的提取码', 'error');
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(code).then(() => toast('已复制提取码'), fallback);
    } else {
      fallback();
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">
          {phase === 'result' ? '新提取码' : '重置提取码'}
        </h2>
        <button
          type="button"
          aria-label="关闭"
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      {phase === 'result' ? (
        <div className="space-y-4 px-6 pb-6 pt-2 text-[15px]">
          <div className="mp-status-info flex items-center gap-2.5 rounded-[12px] px-3.5 py-3 text-[12px]">
            <Icon name="key-round" className="h-4 w-4 shrink-0" />
            <span>提取码仅显示一次，请立即保存。</span>
          </div>
          <div>
            <label htmlFor="reset-code-value" className="mb-1.5 block text-[12px] md-text-variant">
              提取码
            </label>
            <input
              id="reset-code-value"
              readOnly
              value={code}
              onFocus={(e) => e.currentTarget.select()}
              className="md-sheet mp-hairline md-text w-full rounded-[10px] px-3 py-2.5 text-[15px] font-semibold"
            />
          </div>
          <div className="flex items-center justify-end gap-2">
            <button
              type="button"
              onClick={copyCode}
              className="md-btn-tonal md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
            >
              复制提取码
            </button>
            <button
              type="button"
              onClick={closeModal}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
            >
              我已保存
            </button>
          </div>
        </div>
      ) : (
        <div className="space-y-4 px-6 pb-6 pt-2 text-[15px]">
          <div className="md-container rounded-[12px] px-3.5 py-3">
            <div className="truncate font-semibold md-text">{share.fileName}</div>
            <div className="mt-0.5 text-[12px] md-text-variant">旧提取码将立即失效</div>
          </div>
          {error ? (
            <div className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]">
              <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
              <span>{error}</span>
            </div>
          ) : null}
          <div className="flex items-center justify-end gap-2">
            <button
              type="button"
              onClick={closeModal}
              disabled={phase === 'loading'}
              className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              取消
            </button>
            <button
              type="button"
              onClick={() => void confirmReset()}
              disabled={phase === 'loading'}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              {phase === 'loading' ? '重置中...' : '确认重置'}
            </button>
          </div>
        </div>
      )}
    </>
  );
}

function RevokeDialog({ share }: { share: Share }) {
  const { toast, closeModal, refreshShares } = useApp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const confirmRevoke = async () => {
    setBusy(true);
    setError('');
    let closed = false;
    try {
      await api.shares.revoke(share.id);
      await refreshShares();
      closed = true;
      closeModal();
      toast('已撤销分享');
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">撤销分享</h2>
        <button
          type="button"
          aria-label="关闭"
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[15px]">
        <div className="md-container rounded-[12px] px-3.5 py-3">
          <div className="truncate font-semibold md-text">{share.fileName}</div>
          <div className="mt-0.5 text-[12px] md-text-variant">撤销后新访客访问与下载立即失效</div>
        </div>
        {error ? (
          <div className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]">
            <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{error}</span>
          </div>
        ) : null}
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            onClick={closeModal}
            disabled={busy}
            className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="button"
            onClick={() => void confirmRevoke()}
            disabled={busy}
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? '撤销中...' : '确认撤销'}
          </button>
        </div>
      </div>
    </>
  );
}

export default function SharesPage() {
  const {
    state,
    set,
    patch,
    toast,
    openModal,
    closeModal,
    openOverlay,
    navigatePath,
    goNav,
    refreshShares,
  } = useApp();
  const animCls = state.animateEntrance ? 'md-stagger' : '';
  const en = state.locale === 'en-US';
  const [loadedUser, setLoadedUser] = useState<string>();

  useEffect(() => {
    let active = true;
    void refreshShares().then(() => {
      if (active) setLoadedUser(state.user.id);
    });
    return () => {
      active = false;
    };
  }, [refreshShares, state.user.id]);

  const [tab, setTab] = useState<'mine' | 'incoming' | 'pending'>('mine');
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setTimeout(() => setNow(Date.now()), 60_000 - (Date.now() % 60_000));
    return () => window.clearTimeout(timer);
  }, [now]);
  const shares = state.shares;
  const list = usePagination(
    getFilteredShares(state),
    10,
    `${state.user.id}:${tab}:${state.shareFilter}`,
  );
  useEffect(() => {
    if (tab === 'mine') document.getElementById('content-scroll')?.scrollTo(0, 0);
  }, [tab, list.page, state.shareFilter]);
  const activeCount = shares.filter(
    (s) => !s.revokedAt && (!s.expiresAt || Date.parse(s.expiresAt) > now),
  ).length;
  const totalViews = shares.reduce((sum, s) => sum + (s.views || 0), 0);
  const totalDownloads = shares.reduce((sum, s) => sum + (s.downloads || 0), 0);

  const openManualCopyModal = (url: string) => {
    openModal(
      <div>
        <div className="flex items-center justify-between px-6 pt-5 pb-2">
          <h2 className="text-[15px] font-semibold md-text">手动复制链接</h2>
          <button
            type="button"
            aria-label="关闭"
            onClick={closeModal}
            className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          >
            <Icon name="x" className="h-5 w-5" />
          </button>
        </div>
        <div className="space-y-4 px-6 pb-6 pt-2 text-[15px]">
          <input
            readOnly
            value={url}
            aria-label="分享链接"
            onFocus={(e) => e.currentTarget.select()}
            className="md-sheet mp-hairline md-text w-full rounded-[10px] px-3 py-2.5 font-mono text-[12px]"
          />
          <div className="flex justify-end">
            <button
              type="button"
              onClick={closeModal}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
            >
              关闭
            </button>
          </div>
        </div>
      </div>,
    );
  };

  const copyText = (text: string, okMessage: string, onManual?: () => void) => {
    const fallback = () => {
      if (copyFallback(text)) {
        toast(okMessage);
      } else {
        toast('复制失败，请手动复制', 'error');
        onManual?.();
      }
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(text).then(() => toast(okMessage), fallback);
    } else {
      fallback();
    }
  };

  const openPreview = (share: Share) => {
    const token = share.token || share.url.split('/s/')[1]?.split('?')[0] || '';
    patch({ guestShareToken: token || null, activeShareOverlayId: share.id });
    openOverlay('share');
    if (token) navigatePath(`/s/${encodeURIComponent(token)}`);
  };

  return (
    <>
      <div className="mb-4">
        <Tabs
          items={
            en
              ? { mine: 'Created by me', incoming: 'Shared with me', pending: 'Submissions' }
              : { mine: '我创建的', incoming: '与我共享', pending: '投稿审核' }
          }
          current={tab}
          onChange={setTab}
        />
      </div>
      {tab === 'incoming' ? (
        <SharedInbox key={state.user.id} />
      ) : tab === 'pending' ? (
        <SubmissionInbox key={state.user.id} />
      ) : loadedUser !== state.user.id ? (
        <Spinner />
      ) : state.sharesError ? (
        <CollectionError error={state.sharesError} retry={refreshShares} />
      ) : (
        <>
          <div className="mb-5 grid grid-cols-3 gap-3">
            <div className="md-container rounded-[16px] p-4">
              <div className="text-[12px] font-medium md-text-variant">
                {en ? 'Active links' : '有效分享'}
              </div>
              <div className="tabular-nums mt-1 text-[20px] font-semibold md-text">
                {activeCount}
              </div>
            </div>
            <div className="md-container rounded-[16px] p-4">
              <div className="text-[12px] font-medium md-text-variant">
                {en ? 'Total views' : '累计浏览'}
              </div>
              <div className="tabular-nums mt-1 text-[20px] font-semibold md-text">
                {totalViews}
              </div>
            </div>
            <div className="md-container rounded-[16px] p-4">
              <div className="text-[12px] font-medium md-text-variant">
                {en ? 'Total downloads' : '累计下载'}
              </div>
              <div className="tabular-nums mt-1 text-[20px] font-semibold md-text">
                {totalDownloads}
              </div>
            </div>
          </div>

          {list.total === 0 ? (
            <div className="md-container rounded-[16px] p-10 text-center">
              <div className="text-[15px] font-semibold md-text">
                {shares.length === 0
                  ? en
                    ? 'No links yet'
                    : '还没有创建分享'
                  : en
                    ? 'No links match this filter'
                    : '当前筛选条件下没有匹配的分享'}
              </div>
              {shares.length > 0 ? (
                <button
                  type="button"
                  onClick={() => set('shareFilter', 'all')}
                  className="md-btn-tonal md-ripple mt-4 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
                >
                  {en ? 'Show all' : '查看全部'}
                </button>
              ) : (
                <button
                  type="button"
                  onClick={() => goNav('files')}
                  className="md-btn-tonal md-ripple mt-4 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
                >
                  {en ? 'Go to My files' : '前往我的文件'}
                </button>
              )}
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2">
              {list.items.map((share, idx) => {
                const meta = getFileMeta(share.fileType);
                const revoked = Boolean(share.revokedAt);
                const expired = !!share.expiresAt && Date.parse(share.expiresAt) <= now;
                return (
                  <div
                    key={share.id}
                    style={{ '--i': idx } as CSSProperties}
                    className={`md-block-card ${animCls} flex flex-col justify-between gap-3 p-4`}
                  >
                    <div className="flex items-start gap-3">
                      <div
                        className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-[12px] ${meta.bg} ${meta.text}`}
                      >
                        <Icon name={meta.icon} className="h-5 w-5" />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[15px] font-semibold md-text">
                          {share.fileName}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-1.5">
                          <span
                            className={`rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${
                              share.hasPassword ? 'mp-status-info' : 'mp-status-success'
                            }`}
                          >
                            {share.hasPassword
                              ? en
                                ? 'Code required'
                                : '提取码保护'
                              : en
                                ? 'Share link'
                                : '链接分享'}
                          </span>
                          {revoked || expired ? (
                            <span className="mp-status-error rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                              {revoked ? (en ? 'Revoked' : '已撤销') : en ? 'Expired' : '已过期'}
                            </span>
                          ) : null}
                        </div>
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] md-text-variant">
                      <span className="inline-flex items-center gap-1">
                        <Icon name="history" className="h-3.5 w-3.5" />
                        <ShareExpiry at={share.expiresAt} />
                      </span>
                      <span className="tabular-nums">
                        {en ? 'Views' : '浏览'} {share.views}
                      </span>
                      <span className="tabular-nums">
                        {en ? 'Downloads' : '下载'} {share.downloads}
                      </span>
                      {share.sizeBytes && share.sizeBytes > 0 ? (
                        <span className="tabular-nums">{formatBytes(share.sizeBytes)}</span>
                      ) : null}
                    </div>

                    <div className="md-sheet mp-hairline flex items-center justify-between gap-2 rounded-[12px] px-3.5 py-2">
                      <span
                        className="truncate font-mono text-[12px]"
                        style={{ color: 'var(--md-primary)' }}
                      >
                        {share.url}
                      </span>
                      {share.hasPassword ? (
                        <span className="md-container shrink-0 rounded-[7px] px-2.5 py-1 text-[12px] font-medium md-text">
                          {en ? 'Code set' : '已设提取码'}
                        </span>
                      ) : (
                        <span className="shrink-0 text-[12px] md-text-variant">
                          {en ? 'No code' : '无提取码'}
                        </span>
                      )}
                    </div>

                    {!revoked ? (
                      <div className="flex flex-wrap items-center justify-end gap-2">
                        {!expired && (
                          <button
                            type="button"
                            className="md-btn-text md-ripple rounded-[10px] px-3 py-1.5 text-[12px] font-semibold"
                            onClick={() =>
                              openModal(
                                <Popup title="权限与定价">
                                  <ShareAccess
                                    id={share.id}
                                    url={share.url}
                                    root={{
                                      id: share.fileId,
                                      display_name: share.fileName,
                                      kind: share.nodeKind ?? 'file',
                                    }}
                                    done={() => {
                                      closeModal();
                                      void refreshShares();
                                    }}
                                  />
                                </Popup>,
                              )
                            }
                          >
                            {en ? 'Access and pricing' : '权限与定价'}
                          </button>
                        )}
                        <button
                          type="button"
                          data-revoke-share={share.id}
                          onClick={() => openModal(<RevokeDialog share={share} />)}
                          className="md-ripple rounded-[10px] px-3 py-1.5 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)]"
                        >
                          {en ? 'Revoke' : '撤销分享'}
                        </button>
                        {share.hasPassword ? (
                          <button
                            type="button"
                            data-reset-code={share.id}
                            onClick={() => openModal(<ResetCodeDialog share={share} />)}
                            className="md-btn-text md-ripple rounded-[10px] px-3 py-1.5 text-[12px] font-semibold"
                          >
                            {en ? 'Reset code' : '重置提取码'}
                          </button>
                        ) : null}
                        <button
                          type="button"
                          data-preview-share-page={share.id}
                          onClick={() => openPreview(share)}
                          className="md-btn-text md-ripple flex items-center gap-1 rounded-[10px] mp-hairline px-3 py-1.5 text-[12px] font-semibold"
                        >
                          <Icon name="external-link" className="h-3.5 w-3.5" />
                          {en ? 'Preview' : '预览分享页'}
                        </button>
                        <button
                          type="button"
                          data-copy-share={share.id}
                          onClick={() =>
                            copyText(share.url, '已复制分享链接', () =>
                              openManualCopyModal(share.url),
                            )
                          }
                          className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold"
                        >
                          {en ? 'Copy link' : '复制链接'}
                        </button>
                      </div>
                    ) : null}
                  </div>
                );
              })}
            </div>
          )}
          <Pagination
            page={list.page}
            pages={list.pages}
            total={list.total}
            onChange={list.setPage}
          />
        </>
      )}
    </>
  );
}
