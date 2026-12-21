import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import EditShareExpiry from '../features/EditShareExpiry';
import {
  BULK_CONCURRENCY,
  bulkFailureMessage,
  bulkLinkUrl,
  isShareCopyable,
  isShareExpired,
  updateShareExpiry,
  type BulkExpiryBody,
  type BulkFailure,
  type BulkJobView,
  type BulkKind,
} from '../features/ShareBulk';
import {
  ShareBulkExpiryDialog,
  ShareBulkPanel,
  ShareBulkRevokeDialog,
  ShareBulkToolbar,
} from '../features/ShareBulkUi';
import ShareAccess from '../features/ShareAccess';
import ShareAppeals from '../features/ShareAppeals';
import { EditShareCollection, ViewSubmissions } from '../features/ShareCollection';
import ShareExpiry from '../features/ShareExpiry';
import ShareExtractCode from '../features/ShareExtractCode';
import { SharedInbox, SubmissionInbox } from '../features/SharedInbox';
import { CollectionError, Popup, Tabs } from '../components/ui/Common';
import { Icon } from '../components/ui/Icon';
import Pagination from '../components/ui/Pagination';
import CollectionSearch from '../components/ui/CollectionSearch';
import Select from '../components/ui/Select';
import { DialogSkeleton, TableSkeleton, type TableSkeletonColumn } from '../components/ui/Skeleton';
import { api, ApiError, formatApiErrorMessage } from '../lib/api';
import { formatBytes, getFileMeta } from '../lib/format';
import { formatError } from '../lib/i18n/errors';
import { useKeepPrevious } from '../lib/resources';
import { mapShareDTO, useApp, type AppState } from '../lib/store';
import type { MenuItem, Share } from '../lib/types';
import './shares-page.css';
import { isNonChineseLocale } from '../lib/appearance';

const LinkCenter = lazy(() => import('../features/LinkCenter'));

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

function ResetCodeDialog({ share, onReset }: { share: Share; onReset?: () => void }) {
  const { state, toast, closeModal, refreshShares } = useApp();
  const en = isNonChineseLocale(state.locale);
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
      onReset?.();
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
              {en
                ? 'Code saved. You can view it anytime in Created by me.'
                : '新提取码已生效，后续可在「我创建的」列表中按需查看。'}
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
  const en = isNonChineseLocale(state.locale);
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
  const en = isNonChineseLocale(state.locale);
  const tab = state.shareTab;
  const list = shareList.data;
  const lastList = useKeepPrevious(list ?? undefined, state.user.id);
  const activeList = list ?? lastList ?? null;
  const scopeKey = `${state.user.id}|${tab}|${state.shareFilter}|${state.shareStatus}|${state.shareSearch}`;
  const [now, setNow] = useState(() => Date.now());
  const [selected, setSelected] = useState<Map<string, Share>>(() => new Map());
  const [bulkJob, setBulkJob] = useState<BulkJobView | null>(null);
  const [selectionScope, setSelectionScope] = useState(scopeKey);
  const [selectionOwner, setSelectionOwner] = useState(state.user.id);
  const [syncedList, setSyncedList] = useState<typeof list>(null);
  const [codeRevisions, setCodeRevisions] = useState<Record<string, number>>({});
  const bulkActiveRef = useRef(false);
  const jobEpoch = useRef(0);
  const pausedRef = useRef(false);
  const waitersRef = useRef<(() => void)[]>([]);
  const localeRef = useRef(state.locale);
  const pageShares = activeList ? activeList.items.map(mapShareDTO) : [];
  const selectableOnPage = pageShares.filter((share) => !share.revokedAt);
  const selectedOnPage = selectableOnPage.filter((share) => selected.has(share.id)).length;
  const selectedShares = Array.from(selected.values());
  const copyableCount = selectedShares.filter((share) => isShareCopyable(share, now)).length;
  const bulkRunning = !!bulkJob?.running;
  if (selectionScope !== scopeKey) {
    setSelectionScope(scopeKey);
    if (selected.size) setSelected(new Map());
  }
  if (selectionOwner !== state.user.id) {
    setSelectionOwner(state.user.id);
    if (bulkJob) setBulkJob(null);
    if (selected.size) setSelected(new Map());
    if (Object.keys(codeRevisions).length) setCodeRevisions({});
  }
  if (list && list !== syncedList && !bulkRunning) {
    setSyncedList(list);
    if (selected.size) {
      let next: Map<string, Share> | null = null;
      for (const share of pageShares) {
        const current = (next ?? selected).get(share.id);
        if (!current) continue;
        if (share.revokedAt) {
          if (!next) next = new Map(selected);
          next.delete(share.id);
          continue;
        }
        if (
          current.expiresAt !== (share.expiresAt ?? null) ||
          current.url !== share.url ||
          current.fileName !== share.fileName ||
          current.revokedAt !== (share.revokedAt ?? null)
        ) {
          if (!next) next = new Map(selected);
          next.set(share.id, share);
        }
      }
      if (next) setSelected(next);
    }
  }
  useEffect(() => {
    localeRef.current = state.locale;
  }, [state.locale]);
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
  useEffect(() => {
    jobEpoch.current += 1;
    bulkActiveRef.current = false;
    pausedRef.current = false;
    const waiters = waitersRef.current;
    waitersRef.current = [];
    waiters.forEach((resolve) => resolve());
  }, [state.user.id]);
  useEffect(
    () => () => {
      jobEpoch.current += 1;
      const waiters = waitersRef.current;
      waitersRef.current = [];
      waiters.forEach((resolve) => resolve());
    },
    [],
  );

  const openManualCopyModal = (text: string, multi = false) => {
    openModal(
      <div>
        <div className="flex items-center justify-between px-6 pt-5 pb-2">
          <h2 className="text-[15px] font-semibold md-text">
            {multi
              ? en
                ? 'Copy links manually'
                : '手动复制链接'
              : en
                ? 'Copy link manually'
                : '手动复制链接'}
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
          {multi ? (
            <textarea
              readOnly
              rows={Math.min(8, Math.max(2, text.split('\n').length))}
              value={text}
              aria-label={en ? 'Share links' : '分享链接'}
              onFocus={(e) => e.currentTarget.select()}
              className="md-sheet mp-hairline md-text w-full resize-none rounded-[10px] px-3 py-2.5 font-mono text-[12px]"
            />
          ) : (
            <input
              readOnly
              value={text}
              aria-label={en ? 'Share link' : '分享链接'}
              onFocus={(e) => e.currentTarget.select()}
              className="md-sheet mp-hairline md-text w-full rounded-[10px] px-3 py-2.5 font-mono text-[12px]"
            />
          )}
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

  const copyText = (
    text: string,
    okMessage: string,
    onManual?: () => void,
    manualMessage?: string,
  ) => {
    const fallback = () => {
      if (copyFallback(text)) {
        toast(okMessage);
      } else {
        toast(manualMessage ?? (en ? 'Copy the link manually' : '请手动复制链接'), 'error');
        onManual?.();
      }
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(text).then(() => toast(okMessage), fallback);
    } else {
      fallback();
    }
  };

  const toggleShareSelection = (share: Share, checked: boolean) => {
    if (share.revokedAt || bulkRunning) return;
    setSelected((prev) => {
      const next = new Map(prev);
      if (checked) next.set(share.id, share);
      else next.delete(share.id);
      return next;
    });
  };

  const togglePageSelection = (checked: boolean) => {
    if (bulkRunning) return;
    setSelected((prev) => {
      const next = new Map(prev);
      if (checked) {
        for (const share of selectableOnPage) next.set(share.id, share);
      } else {
        for (const share of selectableOnPage) next.delete(share.id);
      }
      return next;
    });
  };

  const clearSelection = () => {
    if (!bulkRunning) setSelected(new Map());
  };

  const resumePausedWorkers = () => {
    const waiters = waitersRef.current;
    waitersRef.current = [];
    waiters.forEach((resolve) => resolve());
  };

  const runBulkJob = async (
    kind: BulkKind,
    targets: Share[],
    payload: BulkExpiryBody | undefined,
    retrying: boolean,
  ) => {
    if (!targets.length || bulkActiveRef.current) return;
    bulkActiveRef.current = true;
    const epoch = ++jobEpoch.current;
    pausedRef.current = false;
    resumePausedWorkers();
    setBulkJob({
      kind,
      retrying,
      payload,
      total: targets.length,
      done: 0,
      succeeded: 0,
      failures: [],
      running: true,
      paused: false,
    });
    const isCurrent = () => jobEpoch.current === epoch;
    try {
      let tasks = targets;
      if (kind === 'expiry' && retrying) {
        try {
          const all = await api.shares.list();
          if (!isCurrent()) return;
          const fresh = new Map<string, Share>();
          for (const dto of all) {
            const share = mapShareDTO(dto);
            fresh.set(share.id, share);
          }
          tasks = targets.map((share) => fresh.get(share.id) ?? share);
          setSelected((prev) => {
            if (!prev.size) return prev;
            let next: Map<string, Share> | null = null;
            for (const share of tasks) {
              if (!prev.has(share.id)) continue;
              if (!next) next = new Map(prev);
              if (share.revokedAt) next.delete(share.id);
              else next.set(share.id, share);
            }
            return next ?? prev;
          });
        } catch {
          // Fall back to the snapshots shown in the failure list.
        }
      }
      if (!isCurrent()) return;
      const base = { kind, retrying, payload };
      let cursor = 0;
      let done = 0;
      let succeeded = 0;
      const failures: BulkFailure[] = [];
      const updatedExpiry = new Map<string, string | null>();
      const waitIfPaused = async () => {
        while (pausedRef.current && isCurrent()) {
          await new Promise<void>((resolve) => {
            waitersRef.current.push(resolve);
          });
        }
      };
      const worker = async () => {
        while (isCurrent()) {
          if (cursor >= tasks.length) return;
          if (pausedRef.current) {
            await waitIfPaused();
            continue;
          }
          const share = tasks[cursor++];
          let failure: string | null = null;
          try {
            if (kind === 'expiry') {
              updatedExpiry.set(share.id, await updateShareExpiry(share, payload!));
            } else {
              await api.shares.revoke(share.id);
            }
          } catch (error) {
            failure = bulkFailureMessage(localeRef.current, error);
          }
          if (!isCurrent()) return;
          done += 1;
          if (failure) failures.push({ share, error: failure });
          else succeeded += 1;
          setBulkJob({
            ...base,
            total: tasks.length,
            done,
            succeeded,
            failures: [...failures],
            running: true,
            paused: pausedRef.current,
          });
        }
      };
      await Promise.all(
        Array.from({ length: Math.min(BULK_CONCURRENCY, tasks.length) }, () => worker()),
      );
      if (!isCurrent()) return;
      pausedRef.current = false;
      resumePausedWorkers();
      setBulkJob({
        ...base,
        total: tasks.length,
        done,
        succeeded,
        failures: [...failures],
        running: false,
        paused: false,
      });
      if (kind === 'expiry') {
        if (updatedExpiry.size) {
          setSelected((prev) => {
            if (!prev.size) return prev;
            let next: Map<string, Share> | null = null;
            for (const [id, expiresAt] of updatedExpiry) {
              const current = (next ?? prev).get(id);
              if (!current) continue;
              if (!next) next = new Map(prev);
              next.set(id, { ...current, expiresAt });
            }
            return next ?? prev;
          });
        }
      } else {
        const failedIds = new Set(failures.map(({ share }) => share.id));
        const succeededIds = new Set(
          tasks.filter((share) => !failedIds.has(share.id)).map((share) => share.id),
        );
        if (succeededIds.size) {
          setSelected((prev) => {
            if (!prev.size) return prev;
            let changed = false;
            const next = new Map(prev);
            for (const id of succeededIds) {
              if (next.delete(id)) changed = true;
            }
            return changed ? next : prev;
          });
        }
      }
      void refreshShares();
      const zh = !isNonChineseLocale(localeRef.current);
      if (failures.length) {
        toast(
          zh
            ? `成功 ${succeeded} 项，失败 ${failures.length} 项`
            : `${succeeded} succeeded, ${failures.length} failed`,
          'error',
        );
      } else if (kind === 'expiry') {
        toast(
          zh
            ? `已更新 ${succeeded} 个分享的有效期`
            : `Updated expiry for ${succeeded} ${succeeded === 1 ? 'link' : 'links'}`,
        );
      } else {
        toast(
          zh
            ? `已撤销 ${succeeded} 个分享`
            : `Revoked ${succeeded} ${succeeded === 1 ? 'link' : 'links'}`,
        );
      }
    } finally {
      if (isCurrent()) bulkActiveRef.current = false;
    }
  };

  const toggleBulkPause = () => {
    if (!bulkJob?.running) return;
    const next = !pausedRef.current;
    pausedRef.current = next;
    if (!next) resumePausedWorkers();
    setBulkJob((prev) => (prev && prev.running ? { ...prev, paused: next } : prev));
  };

  const retryBulkFailures = () => {
    if (!bulkJob || bulkJob.running || !bulkJob.failures.length) return;
    void runBulkJob(
      bulkJob.kind,
      bulkJob.failures.map(({ share }) => share),
      bulkJob.payload,
      true,
    );
  };

  const dismissBulkResult = () => {
    if (!bulkRunning) setBulkJob(null);
  };

  const bulkCopy = () => {
    if (!selectedShares.length || bulkRunning) return;
    const links: string[] = [];
    for (const share of selectedShares) {
      if (!isShareCopyable(share, Date.now())) continue;
      const link = bulkLinkUrl(share);
      if (link) links.push(link);
    }
    if (!links.length) {
      toast(en ? 'No valid links selected' : '所选分享中没有有效链接', 'error');
      return;
    }
    const text = links.join('\n');
    const skipped = selectedShares.length - links.length;
    const okMessage = en
      ? `Copied ${links.length} valid ${links.length === 1 ? 'link' : 'links'}${skipped ? `, skipped ${skipped} invalid` : ''}`
      : `已复制 ${links.length} 条有效链接${skipped ? `，跳过 ${skipped} 条失效链接` : ''}`;
    copyText(
      text,
      okMessage,
      () => openManualCopyModal(text, true),
      en ? 'Copy the links manually' : '请手动复制链接',
    );
  };

  const openBulkExpiry = () => {
    if (bulkRunning || !selectedShares.length) return;
    const targets = selectedShares;
    openModal(
      <ShareBulkExpiryDialog
        shares={targets}
        onConfirm={(body) => {
          closeModal();
          void runBulkJob('expiry', targets, body, false);
        }}
      />,
    );
  };

  const openBulkRevoke = () => {
    if (bulkRunning || !selectedShares.length) return;
    const targets = selectedShares;
    openModal(
      <ShareBulkRevokeDialog
        shares={targets}
        onConfirm={() => {
          closeModal();
          void runBulkJob('revoke', targets, undefined, false);
        }}
      />,
    );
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
        onClick: () =>
          openModal(
            <ResetCodeDialog
              share={share}
              onReset={() =>
                setCodeRevisions((prev) => ({ ...prev, [share.id]: (prev[share.id] ?? 0) + 1 }))
              }
            />,
          ),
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

  const shareHead = (
    <div className="mp-share-head">
      <div className="mp-share-tabs">
        <Tabs
          items={
            en
              ? {
                  mine: 'Created by me',
                  incoming: 'Shared with me',
                  pending: 'Submissions',
                  appeals: 'Decisions',
                }
              : {
                  mine: '我创建的',
                  incoming: '与我共享',
                  pending: '投稿审核',
                  appeals: '处理记录',
                }
          }
          current={tab}
          onChange={(next) =>
            patch({ shareTab: next, submissionShare: undefined, appealReportId: undefined })
          }
        />
      </div>
      <button
        id="share-direct-links"
        data-open-links
        type="button"
        className="mp-tonal shrink-0"
        onClick={() =>
          openModal(
            <Suspense fallback={<DialogSkeleton />}>
              <LinkCenter />
            </Suspense>,
          )
        }
      >
        <Icon name="link-2" className="h-4 w-4" />
        <span>{en ? 'Direct links' : '直链管理'}</span>
      </button>
    </div>
  );

  if (tab === 'mine' && !activeList) {
    if (shareList.error) {
      return (
        <>
          {shareHead}
          <CollectionError centered error={shareList.error} retry={refreshShares} />
        </>
      );
    }
    const shareSkeletonColumns: TableSkeletonColumn[] = en
      ? [
          { kind: 'check', width: '44px' },
          { label: 'File / Link', kind: 'avatar-text' },
          { label: 'Views', kind: 'short', width: '88px' },
          { label: 'Downloads', kind: 'short', width: '96px' },
          { label: 'Expiry', kind: 'text', width: '150px' },
          { label: 'Status', kind: 'badge', width: '96px' },
          { label: 'Actions', kind: 'actions', width: '104px', align: 'right' },
        ]
      : [
          { kind: 'check', width: '44px' },
          { label: '源文件 / 链接', kind: 'avatar-text' },
          { label: '浏览', kind: 'short', width: '88px' },
          { label: '下载', kind: 'short', width: '96px' },
          { label: '有效期', kind: 'text', width: '150px' },
          { label: '状态', kind: 'badge', width: '96px' },
          { label: '操作', kind: 'actions', width: '104px', align: 'right' },
        ];
    return (
      <>
        {shareHead}
        <TableSkeleton variant="workspace" toolbar rows={8} columns={shareSkeletonColumns} />
      </>
    );
  }

  return (
    <>
      {shareHead}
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
              disabled={bulkRunning}
              onChange={(value) => set('shareSearch', value)}
            />
            <div className="mp-share-filters">
              <Select
                label={en ? 'Access code' : '提取码'}
                value={state.shareFilter}
                disabled={bulkRunning}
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
                disabled={bulkRunning}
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
          {bulkJob && (
            <ShareBulkPanel
              job={bulkJob}
              onPause={toggleBulkPause}
              onDismiss={dismissBulkResult}
              onRetry={retryBulkFailures}
            />
          )}
          {shareList.error ? (
            <CollectionError error={shareList.error} retry={refreshShares} />
          ) : (
            <div
              aria-busy={!list}
              className={
                !list
                  ? 'pointer-events-none opacity-60 transition-opacity duration-200 ease-out motion-reduce:transition-none'
                  : undefined
              }
            >
              <dl className="md-container mb-4 grid grid-cols-3 gap-1 rounded-[14px] px-2 py-3 text-center">
                {[
                  [en ? 'Active links' : '有效分享', activeList!.active_count],
                  [en ? 'Views' : '累计浏览', activeList!.total_views],
                  [en ? 'Downloads' : '累计下载', activeList!.total_downloads],
                ].map(([title, n]) => (
                  <div key={title}>
                    <dt className="text-[12px] font-medium md-text-variant">{title}</dt>
                    <dd className="mt-1 break-words text-[18px] font-semibold tabular-nums md-text">
                      {n.toLocaleString(state.locale)}
                    </dd>
                  </div>
                ))}
              </dl>
              {activeList!.total === 0 ? (
                <div className="md-container rounded-[16px] p-10 text-center">
                  <div className="text-[15px] font-semibold md-text">
                    {activeList!.all_total === 0
                      ? en
                        ? 'No links yet'
                        : '还没有创建分享'
                      : en
                        ? 'No links match this filter'
                        : '当前筛选条件下没有匹配的分享'}
                  </div>
                  {activeList!.all_total > 0 ? (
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
                <>
                  {(selectableOnPage.length > 0 || selectedShares.length > 0) && (
                    <ShareBulkToolbar
                      selectedCount={selectedShares.length}
                      selectableOnPage={selectableOnPage.length}
                      selectedOnPage={selectedOnPage}
                      copyableCount={copyableCount}
                      disabled={bulkRunning}
                      onTogglePage={togglePageSelection}
                      onClear={clearSelection}
                      onCopy={bulkCopy}
                      onExpiry={openBulkExpiry}
                      onRevoke={openBulkRevoke}
                    />
                  )}
                  <div className="mp-share-grid">
                    {pageShares.map((share) => {
                      const meta = getFileMeta(share.fileType);
                      const revoked = Boolean(share.revokedAt);
                      const expired = isShareExpired(share, now);
                      const canCopy = !revoked && !expired && !!share.url;
                      const isSelected = selected.has(share.id);
                      return (
                        <div
                          key={share.id}
                          data-share-id={share.id}
                          data-share-selected={isSelected || undefined}
                          data-share-upload-only={share.uploadOnly || undefined}
                          data-share-collection={share.isCollection || undefined}
                          className="mp-share-card md-container flex min-w-0 flex-col gap-3 rounded-[16px] p-4"
                        >
                          <div className="flex items-start gap-3">
                            <input
                              type="checkbox"
                              className="md-checkbox mp-share-select"
                              data-share-select={share.id}
                              aria-label={(en ? 'Select ' : '选择 ') + share.fileName}
                              checked={isSelected}
                              disabled={revoked || bulkRunning}
                              onChange={(event) =>
                                toggleShareSelection(share, event.target.checked)
                              }
                            />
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
                                disabled={bulkRunning}
                                className="md-btn-text grid h-10 w-10 shrink-0 place-items-center rounded-full disabled:cursor-not-allowed disabled:opacity-40"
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

                          {share.hasPassword && !revoked && !expired ? (
                            <ShareExtractCode
                              share={share}
                              revision={codeRevisions[share.id] ?? 0}
                              disabled={bulkRunning}
                              onRequestReset={() =>
                                openModal(
                                  <ResetCodeDialog
                                    share={share}
                                    onReset={() =>
                                      setCodeRevisions((prev) => ({
                                        ...prev,
                                        [share.id]: (prev[share.id] ?? 0) + 1,
                                      }))
                                    }
                                  />,
                                )
                              }
                              onRefresh={() => void refreshShares()}
                            />
                          ) : null}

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
                </>
              )}
              <Pagination
                page={activeList!.page}
                pages={activeList!.total_pages}
                total={activeList!.total}
                disabled={bulkRunning || !list}
                onChange={shareList.refresh}
              />
            </div>
          )}
        </>
      )}
    </>
  );
}
