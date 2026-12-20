import { useEffect, useState } from 'react';
import EditShareExpiry from '../features/EditShareExpiry';
import ShareAccess from '../features/ShareAccess';
import ShareAppeals from '../features/ShareAppeals';
import { EditShareCollection, ViewSubmissions } from '../features/ShareCollection';
import ShareExpiry from '../features/ShareExpiry';
import { SharedInbox, SubmissionInbox } from '../features/SharedInbox';
import { CollectionError, Popup, Tabs } from '../components/ui/Common';
import { Icon } from '../components/ui/Icon';
import Pagination from '../components/ui/Pagination';
import CollectionSearch from '../components/ui/CollectionSearch';
import Select from '../components/ui/Select';
import Spinner from '../components/ui/Spinner';
import { api, ApiError, formatApiErrorMessage } from '../lib/api';
import { formatBytes, getFileMeta } from '../lib/format';
import { formatError } from '../lib/i18n/errors';
import { mapShareDTO, useApp, type AppState } from '../lib/store';
import type { MenuItem, Share } from '../lib/types';
import './shares-page.css';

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

function codeAction(share: Share, en: boolean) {
  return share.hasPassword ? (en ? 'Reset code' : '重置提取码') : en ? 'Add code' : '添加提取码';
}

function ResetCodeDialog({ share }: { share: Share }) {
  const { state, toast, closeModal, refreshShares } = useApp();
  const en = state.locale === 'en-US';
  const [phase, setPhase] = useState<'confirm' | 'loading' | 'result'>('confirm');
  const [custom, setCustom] = useState('');
  const [code, setCode] = useState('');
  const [error, setError] = useState('');

  const confirmReset = async () => {
    const password = custom.trim();
    const length = Array.from(password).length;
    if (custom && (length < 4 || length > 32)) {
      setError(
        en
          ? 'Use 4 to 32 characters or leave the field empty.'
          : '请输入 4 至 32 个字符，或留空自动生成',
      );
      return;
    }
    setPhase('loading');
    setError('');
    try {
      const res = await api.shares.resetCode(share.id, password);
      setCustom('');
      setCode(res.extract_code);
      setPhase('result');
      void refreshShares();
    } catch (err) {
      if (err instanceof ApiError && (err.status === 404 || err.code === 'VERSION_CONFLICT')) {
        closeModal();
        toast(
          en
            ? 'Link changed or expired. Check the latest status.'
            : '分享已变更或过期，请查看最新状态',
          'error',
        );
        void refreshShares();
        return;
      }
      setError(formatError(state.locale, err));
      setPhase('confirm');
    }
  };

  const copyCode = () => {
    const fallback = () => {
      if (copyFallback(code)) toast(en ? 'Code copied' : '已复制提取码');
      else toast(en ? 'Select and copy the code manually' : '请手动选择并复制提取码', 'error');
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard
        .writeText(code)
        .then(() => toast(en ? 'Code copied' : '已复制提取码'), fallback);
    } else {
      fallback();
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">
          {phase === 'result' ? (en ? 'New access code' : '新提取码') : codeAction(share, en)}
        </h2>
        <button
          type="button"
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
          disabled={phase === 'loading'}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      {phase === 'result' ? (
        <div className="space-y-4 px-6 pb-6 pt-2 text-[15px]">
          <div className="mp-status-info flex items-center gap-2.5 rounded-[12px] px-3.5 py-3 text-[12px]">
            <Icon name="key-round" className="h-4 w-4 shrink-0" />
            <span>
              {en ? 'Save this code now. It is shown only once.' : '提取码仅显示一次，请立即保存。'}
            </span>
          </div>
          <div>
            <label htmlFor="reset-code-value" className="mb-1.5 block text-[12px] md-text-variant">
              {en ? 'Access code' : '提取码'}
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
              {en ? 'Copy code' : '复制提取码'}
            </button>
            <button
              type="button"
              onClick={closeModal}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
            >
              {en ? 'Saved' : '我已保存'}
            </button>
          </div>
        </div>
      ) : (
        <div className="space-y-4 px-6 pb-6 pt-2 text-[15px]">
          <div className="md-container rounded-[12px] px-3.5 py-3">
            <div className="truncate font-semibold md-text">{share.fileName}</div>
            <div className="mt-0.5 text-[12px] md-text-variant">
              {share.hasPassword
                ? en
                  ? 'The previous code will expire immediately.'
                  : '旧提取码将立即失效'
                : en
                  ? 'Visitors will need the code to open this link.'
                  : '访客需输入提取码才能打开此分享'}
            </div>
          </div>
          <label className="mp-field">
            {en ? 'Custom code (optional)' : '自定义提取码（可选）'}
            <input
              id="reset-code-input"
              type="text"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              disabled={phase === 'loading'}
              placeholder={en ? 'Leave blank to generate a code' : '留空则自动生成'}
              value={custom}
              onChange={(e) => {
                setCustom(e.target.value);
                setError('');
              }}
            />
          </label>
          {error ? (
            <div
              role="alert"
              className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]"
            >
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
              {en ? 'Cancel' : '取消'}
            </button>
            <button
              type="button"
              id="reset-code-confirm"
              onClick={() => void confirmReset()}
              disabled={phase === 'loading'}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              {phase === 'loading'
                ? en
                  ? 'Saving…'
                  : '保存中…'
                : en
                  ? codeAction(share, en)
                  : share.hasPassword
                    ? '确认重置'
                    : '确认添加'}
            </button>
          </div>
        </div>
      )}
    </>
  );
}

function RevokeDialog({ share }: { share: Share }) {
  const { state, toast, closeModal, refreshShares } = useApp();
  const en = state.locale === 'en-US';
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
      toast(en ? 'Link revoked' : '已撤销分享');
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">{en ? 'Revoke link' : '撤销分享'}</h2>
        <button
          type="button"
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[15px]">
        <div className="md-container rounded-[12px] px-3.5 py-3">
          <div className="truncate font-semibold md-text">{share.fileName}</div>
          <div className="mt-0.5 text-[12px] md-text-variant">
            {share.uploadOnly
              ? en
                ? 'Visitors will no longer be able to submit files with this link.'
                : '撤销后，访客将无法通过此链接投稿。'
              : en
                ? 'Visitors will lose access to the link and downloads.'
                : '撤销后新访客访问与下载立即失效'}
          </div>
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
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="button"
            onClick={() => void confirmRevoke()}
            disabled={busy}
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? (en ? 'Revoking…' : '撤销中…') : en ? 'Revoke' : '确认撤销'}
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
    shareList,
    openMenu,
    refreshShares,
  } = useApp();
  const en = state.locale === 'en-US';
  const tab = state.shareTab;
  const list = shareList.data;
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const expiry = list?.next_expiry ? Date.parse(list.next_expiry) : 0;
    const minute = 60_000 - (Date.now() % 60_000);
    const timer = window.setTimeout(
      () => setNow(Date.now()),
      expiry > now ? Math.min(minute, expiry - Date.now()) : minute,
    );
    return () => window.clearTimeout(timer);
  }, [now, list?.next_expiry]);
  useEffect(() => {
    if (list?.next_expiry && Date.parse(list.next_expiry) <= now) void refreshShares();
  }, [list?.next_expiry, now, refreshShares]);
  useEffect(() => {
    if (tab === 'mine' || tab === 'pending')
      document.getElementById('content-scroll')?.scrollTo(0, 0);
  }, [tab, list?.page, state.shareFilter, state.shareStatus]);

  const openManualCopyModal = (url: string) => {
    openModal(
      <div>
        <div className="flex items-center justify-between px-6 pt-5 pb-2">
          <h2 className="text-[15px] font-semibold md-text">
            {en ? 'Copy link manually' : '手动复制链接'}
          </h2>
          <button
            type="button"
            aria-label={en ? 'Close' : '关闭'}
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
            aria-label={en ? 'Share link' : '分享链接'}
            onFocus={(e) => e.currentTarget.select()}
            className="md-sheet mp-hairline md-text w-full rounded-[10px] px-3 py-2.5 font-mono text-[12px]"
          />
          <div className="flex justify-end">
            <button
              type="button"
              onClick={closeModal}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
            >
              {en ? 'Close' : '关闭'}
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
        toast(en ? 'Copy the link manually' : '请手动复制链接', 'error');
        onManual?.();
      }
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(text).then(() => toast(okMessage), fallback);
    } else {
      fallback();
    }
  };

  const manage = (trigger: HTMLButtonElement, share: Share, expired: boolean) => {
    const items: MenuItem[] = [];
    if (!expired && !share.uploadOnly) {
      if (share.isCollection) {
        items.push({
          label: en ? 'Manage contents' : '管理内容',
          icon: 'layers',
          onClick: () => openModal(<EditShareCollection share={share} />),
        });
      } else {
        const title = en ? 'Access and pricing' : '权限与定价';
        items.push({
          label: title,
          icon: 'shield',
          onClick: () =>
            openModal(
              <Popup title={title}>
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
            ),
        });
      }
    }
    items.push({
      label: expired ? (en ? 'Renew link' : '续期分享') : en ? 'Edit expiry' : '修改有效期',
      icon: 'history',
      onClick: () => openModal(<EditShareExpiry share={share} />),
    });
    if (!expired) {
      items.push({
        label: codeAction(share, en),
        icon: 'key-round',
        onClick: () => openModal(<ResetCodeDialog share={share} />),
      });
    }
    items.push({
      label: en ? 'Revoke link' : '撤销分享',
      icon: 'unlink',
      danger: true,
      onClick: () => openModal(<RevokeDialog share={share} />),
    });
    const rect = trigger.getBoundingClientRect();
    openMenu(rect.right - 208, rect.bottom + 4, items);
  };
  const openPreview = (share: Share) => {
    const token = share.token || share.url.split('/s/')[1]?.split('?')[0] || '';
    patch({ guestShareToken: token || null, activeShareOverlayId: share.id });
    openOverlay('share');
    if (token) navigatePath(`/s/${encodeURIComponent(token)}`);
  };

  return (
    <>
      <div className="mp-share-tabs mb-4">
        <Tabs
          items={
            en
              ? {
                  mine: 'Created by me',
                  incoming: 'Shared with me',
                  pending: 'Submissions',
                  appeals: 'Decisions',
                }
              : { mine: '我创建的', incoming: '与我共享', pending: '投稿审核', appeals: '处理记录' }
          }
          current={tab}
          onChange={(next) =>
            patch({ shareTab: next, submissionShare: undefined, appealReportId: undefined })
          }
        />
      </div>
      {tab === 'incoming' ? (
        <SharedInbox key={state.user.id} />
      ) : tab === 'pending' ? (
        <SubmissionInbox key={state.user.id + ':' + (state.submissionShare?.id ?? '')} />
      ) : tab === 'appeals' ? (
        <ShareAppeals
          key={state.user.id + ':' + (state.appealReportId ?? '')}
          reportId={state.appealReportId}
        />
      ) : (
        <>
          <div className="mp-share-tools mb-4">
            <CollectionSearch
              label={en ? 'Search shared files' : '搜索分享文件名'}
              value={state.shareSearch}
              onChange={(value) => set('shareSearch', value)}
            />
            <div className="mp-share-filters">
              <Select
                label={en ? 'Access code' : '提取码'}
                value={state.shareFilter}
                options={
                  en
                    ? { all: 'All links', private: 'With code', public: 'No code' }
                    : { all: '全部外链', private: '提取码保护', public: '无提取码' }
                }
                onChange={(v) => set('shareFilter', v as AppState['shareFilter'])}
              />
              <Select
                label={en ? 'Link status' : '分享状态'}
                value={state.shareStatus}
                options={
                  en
                    ? {
                        all: 'All statuses',
                        active: 'Active',
                        expired: 'Expired',
                        revoked: 'Revoked',
                      }
                    : { all: '全部状态', active: '有效', expired: '已过期', revoked: '已撤销' }
                }
                onChange={(value) => set('shareStatus', value as AppState['shareStatus'])}
              />
            </div>
          </div>
          {shareList.error ? (
            <CollectionError error={shareList.error} retry={refreshShares} />
          ) : !list ? (
            <Spinner />
          ) : (
            <>
              <dl className="md-container mb-4 grid grid-cols-3 gap-1 rounded-[14px] px-2 py-3 text-center">
                {[
                  [en ? 'Active links' : '有效分享', list.active_count],
                  [en ? 'Views' : '累计浏览', list.total_views],
                  [en ? 'Downloads' : '累计下载', list.total_downloads],
                ].map(([title, n]) => (
                  <div key={title}>
                    <dt className="text-[12px] font-medium md-text-variant">{title}</dt>
                    <dd className="mt-1 break-words text-[18px] font-semibold tabular-nums md-text">
                      {n.toLocaleString(state.locale)}
                    </dd>
                  </div>
                ))}
              </dl>
              {list.total === 0 ? (
                <div className="md-container rounded-[16px] p-10 text-center">
                  <div className="text-[15px] font-semibold md-text">
                    {list.all_total === 0
                      ? en
                        ? 'No links yet'
                        : '还没有创建分享'
                      : en
                        ? 'No links match this filter'
                        : '当前筛选条件下没有匹配的分享'}
                  </div>
                  {list.all_total > 0 ? (
                    <button
                      type="button"
                      onClick={() =>
                        patch({ shareFilter: 'all', shareStatus: 'all', shareSearch: '' })
                      }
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
                <div className="mp-share-grid">
                  {list.items.map((dto) => {
                    const share = mapShareDTO(dto);
                    const meta = getFileMeta(share.fileType);
                    const revoked = Boolean(share.revokedAt);
                    const expired = !!share.expiresAt && Date.parse(share.expiresAt) <= now;
                    const canCopy = !revoked && !expired && !!share.url;
                    return (
                      <div
                        key={share.id}
                        data-share-id={share.id}
                        data-share-upload-only={share.uploadOnly || undefined}
                        data-share-collection={share.isCollection || undefined}
                        className="md-container flex min-w-0 flex-col gap-3 rounded-[16px] p-4"
                      >
                        <div className="flex items-start gap-3">
                          <div
                            className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-[12px] ${meta.bg} ${meta.text}`}
                          >
                            <Icon
                              name={
                                share.uploadOnly
                                  ? 'upload-cloud'
                                  : share.isCollection
                                    ? 'layers'
                                    : meta.icon
                              }
                              className="h-5 w-5"
                            />
                          </div>
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-[15px] font-semibold md-text">
                              {share.fileName}
                            </div>
                            <div className="mt-1 flex flex-wrap items-center gap-1.5">
                              {share.uploadOnly && (
                                <span className="text-[12px] font-semibold md-text">
                                  {en ? 'File request' : '收集文件'}
                                </span>
                              )}
                              {share.isCollection && (
                                <span className="text-[12px] font-medium tabular-nums md-text-variant">
                                  {en ? 'Collection' : '合集'}
                                  {share.itemCount != null &&
                                    (en
                                      ? ` (${share.itemCount} item${share.itemCount === 1 ? '' : 's'})`
                                      : ` ${share.itemCount} 项`)}
                                </span>
                              )}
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
                                    ? 'No code'
                                    : '无提取码'}
                              </span>
                              {revoked || expired ? (
                                <span className="mp-status-error rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                                  {revoked
                                    ? en
                                      ? 'Revoked'
                                      : '已撤销'
                                    : en
                                      ? 'Expired'
                                      : '已过期'}
                                </span>
                              ) : null}
                            </div>
                          </div>
                          {!revoked && (
                            <button
                              type="button"
                              data-share-actions={share.id}
                              aria-label={
                                (share.uploadOnly
                                  ? en
                                    ? 'Manage file request for '
                                    : '管理收集链接 '
                                  : en
                                    ? 'Manage link for '
                                    : '管理分享 ') + share.fileName
                              }
                              aria-haspopup="menu"
                              className="md-btn-text grid h-10 w-10 shrink-0 place-items-center rounded-full"
                              onClick={(event) => manage(event.currentTarget, share, expired)}
                            >
                              <Icon name="more-vertical" className="h-5 w-5" />
                            </button>
                          )}
                        </div>

                        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] md-text-variant">
                          <span className="inline-flex items-center gap-1">
                            <Icon name="history" className="h-3.5 w-3.5" />
                            <ShareExpiry at={share.expiresAt} />
                          </span>
                          <span className="tabular-nums">
                            {en ? 'Views' : '浏览'} {share.views}
                          </span>
                          {!share.uploadOnly && (
                            <span className="tabular-nums">
                              {en ? 'Downloads' : '下载'} {share.downloads}
                            </span>
                          )}
                          {!share.uploadOnly && share.sizeBytes && share.sizeBytes > 0 ? (
                            <span className="tabular-nums">{formatBytes(share.sizeBytes)}</span>
                          ) : null}
                        </div>

                        {canCopy || share.uploadOnly ? (
                          <div className="mt-auto flex flex-wrap items-center justify-end gap-2">
                            {share.uploadOnly ? (
                              <ViewSubmissions share={share} />
                            ) : (
                              <button
                                type="button"
                                data-preview-share-page={share.id}
                                onClick={() => openPreview(share)}
                                className="md-btn-text md-ripple flex items-center gap-1 rounded-[10px] mp-hairline px-3 py-1.5 text-[12px] font-semibold"
                              >
                                <Icon name="external-link" className="h-3.5 w-3.5" />
                                {en ? 'Preview' : '预览分享页'}
                              </button>
                            )}
                            {canCopy && (
                              <button
                                type="button"
                                data-copy-share={share.id}
                                onClick={() =>
                                  copyText(share.url, en ? 'Link copied' : '已复制分享链接', () =>
                                    openManualCopyModal(share.url),
                                  )
                                }
                                className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold"
                              >
                                {en ? 'Copy link' : '复制链接'}
                              </button>
                            )}
                          </div>
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              )}
              <Pagination
                page={list.page}
                pages={list.total_pages}
                total={list.total}
                onChange={shareList.refresh}
              />
            </>
          )}
        </>
      )}
    </>
  );
}
