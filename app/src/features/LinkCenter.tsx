import { useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  Check,
  ChevronDown,
  Copy,
  FileText,
  Folder,
  Link2,
  LocateFixed,
  RefreshCw,
  Search,
  Trash2,
} from 'lucide-react';
import { api, apiUrl, ApiError, requestData } from '../lib/api';
import { formatDateTime } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import { Notice, Popup } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import './link-center.css';
import { isNonChineseLocale } from '../lib/appearance';

type LinkStatus = 'active' | 'expired' | 'exhausted' | 'revoked';
type StatusFilter = 'all' | LinkStatus;
type KindFilter = 'all' | 'file' | 'folder';

interface DirectLinkCounts {
  active: number;
  expired: number;
  exhausted: number;
  revoked: number;
}

interface DirectLinkCenterItem {
  id: string;
  node_id: string;
  node_name: string;
  node_kind: 'file' | 'folder';
  file_type?: string;
  node_available: boolean;
  url: string;
  status: LinkStatus;
  downloads: number;
  max_downloads: number;
  expires_at: string | null;
  revoked_at?: string | null;
  created_at: string;
}

interface DirectLinkCenterPage {
  items: DirectLinkCenterItem[];
  total: number;
  page: number;
  limit: number;
  total_pages: number;
  all_total: number;
  counts: DirectLinkCounts;
  download_enabled: boolean;
  public_share_enabled: boolean;
  sharing_allowed: boolean;
}

interface FailedRevoke {
  id: string;
  name: string;
  error: string;
}

const STATUSES: StatusFilter[] = ['all', 'active', 'expired', 'exhausted', 'revoked'];

const STATUS_LABELS: Record<StatusFilter, { zh: string; en: string }> = {
  all: { zh: '全部', en: 'All' },
  active: { zh: '有效', en: 'Active' },
  expired: { zh: '已过期', en: 'Expired' },
  exhausted: { zh: '已耗尽', en: 'Limit reached' },
  revoked: { zh: '已撤销', en: 'Revoked' },
};

const KIND_LABELS: Record<KindFilter, { zh: string; en: string }> = {
  all: { zh: '全部类型', en: 'All types' },
  file: { zh: '文件', en: 'Files' },
  folder: { zh: '目录', en: 'Folders' },
};

function resolveDirectUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  try {
    const parsed = new URL(trimmed, location.origin);
    return new URL(apiUrl(parsed.pathname), location.origin).href;
  } catch {
    return '';
  }
}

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

async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      return copyFallback(text);
    }
  }
  return copyFallback(text);
}

export default function LinkCenter() {
  const { state, closeModal, goNav, patch, toast, refreshFiles } = useApp();
  const { locale, features } = state;
  const en = isNonChineseLocale(locale);

  const [query, setQuery] = useState('');
  const [appliedQuery, setAppliedQuery] = useState('');
  const [status, setStatus] = useState<StatusFilter>('all');
  const [kind, setKind] = useState<KindFilter>('all');
  const [page, setPage] = useState(1);
  const [tick, setTick] = useState(0);

  const [result, setResult] = useState<{
    key: string;
    data?: DirectLinkCenterPage;
    error?: string;
  }>();
  const [loading, setLoading] = useState(true);
  const [selected, setSelected] = useState<Record<string, string>>({});
  const [confirmSingleId, setConfirmSingleId] = useState<string | null>(null);
  const [confirmBatch, setConfirmBatch] = useState(false);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [failedState, setFailedState] = useState<{
    succeeded: number;
    items: FailedRevoke[];
  } | null>(null);

  const alive = useRef(true);
  const listRef = useRef<HTMLUListElement>(null);
  const selectAllRef = useRef<HTMLInputElement>(null);
  const copyTimerRef = useRef<number | null>(null);

  const filterKey = `${status}\u0000${kind}\u0000${appliedQuery}`;
  const [trackedFilter, setTrackedFilter] = useState(filterKey);
  if (trackedFilter !== filterKey) {
    setTrackedFilter(filterKey);
    setPage(1);
    setSelected({});
    setConfirmSingleId(null);
    setConfirmBatch(false);
    setFailedState(null);
  }

  const effectivePage = trackedFilter === filterKey ? page : 1;
  const requestKey = `${filterKey}|${effectivePage}`;
  const current = result?.key === requestKey ? result : undefined;
  const data = current?.data;
  const rows = data?.items ?? [];
  const filtered = status !== 'all' || kind !== 'all' || appliedQuery !== '';

  const downloadEnabled = data ? data.download_enabled : features.download_enabled;
  const publicShareEnabled = data
    ? data.public_share_enabled
    : features.public_share_enabled !== false;
  const sharingAllowed = data ? data.sharing_allowed : true;
  const canDownload = downloadEnabled && publicShareEnabled && sharingAllowed;

  const revocableOnPage = rows.filter((item) => item.status !== 'revoked');
  const selectedIds = Object.keys(selected);
  const selectedCount = selectedIds.length;
  const selectedOnPage = revocableOnPage.filter((item) => Boolean(selected[item.id])).length;
  const allOnPageSelected = revocableOnPage.length > 0 && selectedOnPage === revocableOnPage.length;
  const someOnPageSelected = selectedOnPage > 0 && selectedOnPage < revocableOnPage.length;
  const showBatchBar = Boolean(
    data && !current?.error && (revocableOnPage.length > 0 || selectedCount > 0),
  );

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  useEffect(() => {
    if (selectAllRef.current) {
      selectAllRef.current.indeterminate = someOnPageSelected;
    }
  }, [someOnPageSelected, showBatchBar]);

  useEffect(() => {
    const timer = window.setTimeout(() => setAppliedQuery(query.trim()), 220);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    const controller = new AbortController();
    const params = new URLSearchParams({
      page: String(effectivePage),
      limit: '10',
    });
    if (status !== 'all') params.set('status', status);
    if (kind !== 'all') params.set('kind', kind);
    if (appliedQuery) params.set('q', appliedQuery);

    async function load() {
      setLoading(true);
      try {
        const res = await requestData<DirectLinkCenterPage>(`/api/v1/direct-links?${params}`, {
          signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        const resolvedKey = `${filterKey}|${res.page}`;
        setResult({ key: resolvedKey, data: res });
        if (res.page !== effectivePage) {
          setPage(res.page);
        }
        setSelected((prev) => {
          let changed = false;
          const next = { ...prev };
          for (const item of res.items) {
            if (item.status === 'revoked' && next[item.id]) {
              delete next[item.id];
              changed = true;
            }
          }
          return changed ? next : prev;
        });
      } catch (err) {
        if (controller.signal.aborted) return;
        setResult({ key: requestKey, error: formatError(locale, err) });
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    }

    void load();
    return () => controller.abort();
  }, [effectivePage, status, kind, appliedQuery, locale, tick, filterKey, requestKey]);

  useEffect(() => {
    listRef.current?.scrollTo(0, 0);
  }, [effectivePage, filterKey]);

  function changePage(next: number) {
    if (next === effectivePage || next < 1) return;
    setConfirmSingleId(null);
    setPage(next);
  }

  function toggleRow(item: DirectLinkCenterItem, checked: boolean) {
    if (item.status === 'revoked') return;
    setSelected((prev) => {
      const next = { ...prev };
      if (checked) next[item.id] = item.node_name;
      else delete next[item.id];
      return next;
    });
    if (!checked) setConfirmBatch(false);
  }

  function togglePageSelection(checked: boolean) {
    if (!revocableOnPage.length) return;
    setSelected((prev) => {
      const next = { ...prev };
      for (const item of revocableOnPage) {
        if (checked) next[item.id] = item.node_name;
        else delete next[item.id];
      }
      return next;
    });
    if (!checked) setConfirmBatch(false);
  }

  async function handleCopy(item: DirectLinkCenterItem) {
    const address = resolveDirectUrl(item.url);
    if (!address) return;
    const ok = await copyText(address);
    if (!alive.current) return;
    if (!ok) {
      toast(en ? 'Could not copy link' : '复制失败，请手动复制', 'error');
      return;
    }
    setCopiedId(item.id);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => {
      if (alive.current) setCopiedId((prev) => (prev === item.id ? null : prev));
    }, 2000);
    toast(
      item.node_kind === 'folder'
        ? en
          ? 'Folder prefix copied'
          : '已复制目录前缀'
        : en
          ? 'Direct link copied'
          : '已复制直链',
      'success',
    );
  }

  async function handleLocate(item: DirectLinkCenterItem) {
    if (busyKey) return;
    setBusyKey(`locate:${item.id}`);
    try {
      const { node } = await api.files.get(item.node_id);
      if (!alive.current) return;
      if (!node || node.deleted_at) {
        toast(en ? 'This item is no longer available' : '项目不存在或已在回收站', 'error');
        setTick((v) => v + 1);
        void refreshFiles();
        return;
      }
      closeModal();
      goNav('files');
      patch({
        currentFolderId: node.parent_id || 'root',
        selectedIds: new Set([node.id]),
        inspectedId: node.id,
        transferMinimized: true,
      });
    } catch (err) {
      if (!alive.current) return;
      const missing =
        err instanceof ApiError &&
        (err.status === 404 || err.status === 410 || err.code === 'RESOURCE_NOT_FOUND');
      toast(
        missing
          ? en
            ? 'This item is no longer available'
            : '项目不存在或已删除'
          : formatError(locale, err),
        'error',
      );
      if (missing) {
        setTick((v) => v + 1);
        void refreshFiles();
      }
    } finally {
      if (alive.current) setBusyKey(null);
    }
  }

  async function runRevoke(targets: Array<{ id: string; name: string }>, mode: string) {
    if (!targets.length || busyKey) return;
    setBusyKey(mode);
    let succeeded = 0;
    let alreadyRevoked = 0;
    const completedIds = new Set<string>();
    const failed: FailedRevoke[] = [];

    for (const target of targets) {
      try {
        await api.files.directLinks.revoke(target.id);
        succeeded++;
        completedIds.add(target.id);
      } catch (err) {
        if (err instanceof ApiError && (err.status === 409 || err.code === 'VERSION_CONFLICT')) {
          alreadyRevoked++;
          completedIds.add(target.id);
        } else {
          failed.push({
            id: target.id,
            name: target.name,
            error: formatError(locale, err),
          });
        }
      }
    }

    if (!alive.current) return;
    setBusyKey(null);
    setConfirmSingleId(null);
    setConfirmBatch(false);

    if (completedIds.size > 0) {
      setSelected((prev) => {
        const next = { ...prev };
        for (const id of completedIds) delete next[id];
        return next;
      });
      setTick((v) => v + 1);
    }

    if (failed.length > 0) {
      setFailedState({ succeeded, items: failed });
      return;
    }

    setFailedState(null);
    if (succeeded > 0) {
      toast(
        succeeded === 1
          ? en
            ? 'Direct link revoked'
            : '直链已撤销'
          : en
            ? `Revoked ${succeeded} direct links`
            : `已撤销 ${succeeded} 条直链`,
        'success',
      );
    } else if (alreadyRevoked > 0) {
      toast(en ? 'Already revoked or changed' : '所选直链已撤销或状态已变更', 'info');
    }
  }

  function statusCount(key: StatusFilter): number | undefined {
    if (!data) return undefined;
    if (key === 'all') return data.all_total;
    return data.counts[key];
  }

  function disabledNoticeText(): string {
    if (!downloadEnabled) {
      return en
        ? 'Downloads are disabled. Links cannot be accessed, but can still be revoked.'
        : '下载功能已关闭，直链暂不可访问，仍可撤销';
    }
    if (!publicShareEnabled) {
      return en
        ? 'Public sharing is disabled. Links cannot be accessed, but can still be revoked.'
        : '公开分享已关闭，直链暂不可访问，仍可撤销';
    }
    return en
      ? 'Sharing is disabled for your group. Links cannot be accessed, but can still be revoked.'
      : '当前用户组未开启分享权限，直链暂不可访问，仍可撤销';
  }

  function failedSummary(): string {
    if (!failedState || failedState.items.length === 0) return '';
    const first = failedState.items[0];
    if (failedState.items.length === 1 && failedState.succeeded === 0) {
      return en
        ? `Failed to revoke “${first.name}”: ${first.error}`
        : `撤销「${first.name}」失败：${first.error}`;
    }
    if (failedState.succeeded > 0) {
      return en
        ? `Revoked ${failedState.succeeded}, ${failedState.items.length} failed: ${first.error}`
        : `已撤销 ${failedState.succeeded} 条，${failedState.items.length} 条失败：${first.error}`;
    }
    return en
      ? `${failedState.items.length} links failed to revoke: ${first.error}`
      : `${failedState.items.length} 条撤销失败：${first.error}`;
  }

  function resetFilters() {
    setQuery('');
    setAppliedQuery('');
    setStatus('all');
    setKind('all');
    setPage(1);
  }

  return (
    <Popup title={en ? 'Direct links' : '直链管理'}>
      <div data-link-center className="mp-links">
        <div className="lc-head">
          <div className="lc-tools">
            <div className="lc-search-wrap">
              <Search size={15} aria-hidden="true" />
              <input
                data-link-search
                type="search"
                className="lc-input"
                aria-label={en ? 'Search direct links' : '搜索直链名称'}
                placeholder={en ? 'Search by name' : '搜索名称'}
                autoComplete="off"
                spellCheck={false}
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') setAppliedQuery(query.trim());
                }}
              />
            </div>
            <div className="lc-select-wrap">
              <select
                data-link-kind
                className="lc-select"
                aria-label={en ? 'Filter by type' : '按类型筛选'}
                value={kind}
                onChange={(event) => setKind(event.target.value as KindFilter)}
              >
                {(['all', 'file', 'folder'] as KindFilter[]).map((key) => (
                  <option key={key} value={key}>
                    {en ? KIND_LABELS[key].en : KIND_LABELS[key].zh}
                  </option>
                ))}
              </select>
              <ChevronDown size={14} aria-hidden="true" />
            </div>
            <button
              type="button"
              data-link-refresh
              className="lc-icon-btn"
              aria-label={en ? 'Refresh links' : '刷新直链'}
              title={en ? 'Refresh links' : '刷新直链'}
              disabled={loading || !!busyKey}
              onClick={() => setTick((v) => v + 1)}
            >
              <RefreshCw size={15} aria-hidden="true" className={loading ? 'lc-spin' : undefined} />
            </button>
          </div>

          <div
            className="mp-chip-strip lc-statuses"
            role="group"
            aria-label={en ? 'Filter by status' : '按状态筛选'}
          >
            {STATUSES.map((key) => {
              const count = statusCount(key);
              return (
                <button
                  key={key}
                  type="button"
                  data-link-status={key}
                  className="lc-chip"
                  aria-pressed={status === key}
                  disabled={!!busyKey}
                  onClick={() => setStatus(key)}
                >
                  <span>{en ? STATUS_LABELS[key].en : STATUS_LABELS[key].zh}</span>
                  {count !== undefined && <span className="lc-chip-count">{count}</span>}
                </button>
              );
            })}
          </div>

          {data && !canDownload && (
            <div data-link-disabled-notice className="mp-status-warn lc-notice" role="status">
              <span className="lc-notice-text">
                <AlertTriangle size={15} aria-hidden="true" />
                <span>{disabledNoticeText()}</span>
              </span>
            </div>
          )}

          {failedState && failedState.items.length > 0 && (
            <div data-link-revoke-errors className="mp-status-error lc-notice" role="alert">
              <span className="lc-notice-text">{failedSummary()}</span>
              <div className="lc-notice-actions">
                <button
                  type="button"
                  data-link-retry-failed
                  className="lc-btn lc-btn-danger"
                  disabled={!!busyKey}
                  onClick={() =>
                    void runRevoke(
                      failedState.items.map(({ id, name }) => ({ id, name })),
                      'retry-revoke',
                    )
                  }
                >
                  {busyKey === 'retry-revoke'
                    ? en
                      ? 'Retrying…'
                      : '重试中…'
                    : failedState.items.length > 1
                      ? en
                        ? `Retry failed (${failedState.items.length})`
                        : `重试失败项 (${failedState.items.length})`
                      : en
                        ? 'Retry'
                        : '重试'}
                </button>
                <button
                  type="button"
                  className="lc-btn lc-btn-plain"
                  disabled={!!busyKey}
                  onClick={() => setFailedState(null)}
                >
                  {en ? 'Dismiss' : '关闭'}
                </button>
              </div>
            </div>
          )}

          {showBatchBar && (
            <div data-link-batch-bar className="lc-batch">
              <label className="lc-select-all">
                <input
                  ref={selectAllRef}
                  data-link-select-all
                  type="checkbox"
                  className="lc-check"
                  checked={allOnPageSelected}
                  disabled={!!busyKey || revocableOnPage.length === 0}
                  onChange={(event) => togglePageSelection(event.target.checked)}
                />
                <span>
                  {selectedCount > 0
                    ? en
                      ? `${selectedCount} selected`
                      : `已选 ${selectedCount} 条`
                    : en
                      ? 'Select page'
                      : '全选本页'}
                </span>
              </label>

              {selectedCount > 0 && !confirmBatch && (
                <div className="lc-batch-actions">
                  <button
                    type="button"
                    className="lc-btn lc-btn-plain"
                    disabled={!!busyKey}
                    onClick={() => setSelected({})}
                  >
                    {en ? 'Clear' : '取消选择'}
                  </button>
                  <button
                    type="button"
                    data-link-batch-revoke
                    className="lc-btn lc-btn-danger"
                    disabled={!!busyKey}
                    onClick={() => {
                      setConfirmSingleId(null);
                      setConfirmBatch(true);
                    }}
                  >
                    <Trash2 size={13} aria-hidden="true" />
                    {en ? `Revoke selected (${selectedCount})` : `撤销所选 (${selectedCount})`}
                  </button>
                </div>
              )}

              {selectedCount > 0 && confirmBatch && (
                <div
                  data-link-batch-confirm
                  className="lc-batch-actions"
                  role="group"
                  aria-label={en ? 'Confirm batch revoke' : '确认批量撤销'}
                >
                  <span className="lc-batch-label">
                    {en ? `Revoke ${selectedCount} links?` : `确认撤销 ${selectedCount} 条直链？`}
                  </span>
                  <button
                    type="button"
                    data-link-batch-confirm-ok
                    className="lc-btn lc-btn-danger"
                    disabled={!!busyKey}
                    onClick={() =>
                      void runRevoke(
                        selectedIds.map((id) => ({ id, name: selected[id] })),
                        'batch-revoke',
                      )
                    }
                  >
                    {busyKey === 'batch-revoke'
                      ? en
                        ? 'Revoking…'
                        : '撤销中…'
                      : en
                        ? 'Confirm revoke'
                        : '确认撤销'}
                  </button>
                  <button
                    type="button"
                    data-link-batch-confirm-cancel
                    className="lc-btn lc-btn-plain"
                    disabled={!!busyKey}
                    onClick={() => setConfirmBatch(false)}
                  >
                    {en ? 'Cancel' : '取消'}
                  </button>
                </div>
              )}
            </div>
          )}
        </div>

        {current?.error ? (
          <div className="lc-state">
            <Notice error={current.error} />
            <button
              type="button"
              data-link-list-retry
              className="lc-btn lc-btn-plain"
              disabled={loading}
              onClick={() => {
                setResult(undefined);
                setTick((v) => v + 1);
              }}
            >
              {en ? 'Retry' : '重试'}
            </button>
          </div>
        ) : !current ? (
          <Spinner label={en ? 'Loading direct links' : '正在加载直链'} />
        ) : rows.length === 0 ? (
          <div className="lc-empty">
            <Link2 size={22} aria-hidden="true" />
            <p>
              {filtered || (data && data.all_total > 0)
                ? en
                  ? 'No matching direct links'
                  : '没有符合条件的直链'
                : en
                  ? 'No direct links yet'
                  : '暂无直链'}
            </p>
            {filtered && (
              <button
                type="button"
                data-link-reset-filters
                className="lc-btn lc-btn-plain"
                onClick={resetFilters}
              >
                {en ? 'Reset filters' : '重置筛选'}
              </button>
            )}
          </div>
        ) : (
          <ul
            ref={listRef}
            className="lc-list"
            aria-label={en ? 'Direct links' : '直链列表'}
            aria-busy={loading}
          >
            {rows.map((item) => {
              const revocable = item.status !== 'revoked';
              const checked = revocable && Boolean(selected[item.id]);
              const resolvedUrl = item.status === 'active' ? resolveDirectUrl(item.url) : '';
              const showCopy = item.status === 'active' && Boolean(resolvedUrl) && canDownload;
              const missingUrl = item.status === 'active' && !resolvedUrl;
              const confirming = confirmSingleId === item.id && revocable;
              const revokingThis = busyKey === `revoke:${item.id}`;
              const locatingThis = busyKey === `locate:${item.id}`;
              const copied = copiedId === item.id;
              const RowIcon = item.node_kind === 'folder' ? Folder : FileText;

              const usageText =
                item.max_downloads > 0
                  ? en
                    ? `${item.downloads} / ${item.max_downloads} downloads`
                    : `已下载 ${item.downloads} / ${item.max_downloads} 次`
                  : en
                    ? `${item.downloads} / Unlimited`
                    : `已下载 ${item.downloads} 次 / 不限`;

              const expiryText = item.expires_at
                ? item.status === 'expired'
                  ? en
                    ? `Expired ${formatDateTime(locale, item.expires_at)}`
                    : `${formatDateTime(locale, item.expires_at)} 已过期`
                  : en
                    ? `Expires ${formatDateTime(locale, item.expires_at)}`
                    : `${formatDateTime(locale, item.expires_at)} 到期`
                : en
                  ? 'No expiry'
                  : '长期有效';

              return (
                <li
                  key={item.id}
                  className="lc-row"
                  data-link-item={item.id}
                  data-status={item.status}
                  data-kind={item.node_kind}
                >
                  <input
                    type="checkbox"
                    className="lc-check lc-row-check"
                    data-link-select={item.id}
                    checked={checked}
                    disabled={!revocable || !!busyKey}
                    aria-label={(en ? 'Select link: ' : '选择直链：') + item.node_name}
                    onChange={(event) => toggleRow(item, event.target.checked)}
                  />
                  <span className="lc-icon" aria-hidden="true">
                    <RowIcon size={15} />
                  </span>
                  <div className="lc-main">
                    <div className="lc-title">
                      <span className="lc-name">{item.node_name}</span>
                      <span className="lc-badge" data-tone={item.status}>
                        {en ? STATUS_LABELS[item.status].en : STATUS_LABELS[item.status].zh}
                      </span>
                      <span className="lc-kind">
                        {item.node_kind === 'folder'
                          ? en
                            ? 'Folder'
                            : '目录'
                          : en
                            ? 'File'
                            : '文件'}
                      </span>
                    </div>
                    <div className="lc-meta">
                      <span>{usageText}</span>
                      <span>{expiryText}</span>
                      {item.status === 'revoked' && item.revoked_at && (
                        <span>
                          {en
                            ? `Revoked ${formatDateTime(locale, item.revoked_at)}`
                            : `${formatDateTime(locale, item.revoked_at)} 撤销`}
                        </span>
                      )}
                      {missingUrl && (
                        <span className="lc-missing" data-link-no-url={item.id}>
                          {en ? 'Address unavailable' : '地址不可用'}
                        </span>
                      )}
                      {!item.node_available && (
                        <span className="lc-missing">{en ? 'In trash' : '原项目在回收站'}</span>
                      )}
                    </div>
                  </div>
                  <div className="lc-actions">
                    {showCopy && (
                      <button
                        type="button"
                        className="lc-btn lc-btn-copy"
                        data-link-copy={item.id}
                        data-copied={copied || undefined}
                        disabled={!!busyKey}
                        onClick={() => void handleCopy(item)}
                      >
                        {copied ? (
                          <Check size={13} aria-hidden="true" />
                        ) : (
                          <Copy size={13} aria-hidden="true" />
                        )}
                        {copied
                          ? en
                            ? 'Copied'
                            : '已复制'
                          : item.node_kind === 'folder'
                            ? en
                              ? 'Copy prefix'
                              : '复制前缀'
                            : en
                              ? 'Copy link'
                              : '复制链接'}
                      </button>
                    )}
                    {item.node_available && (
                      <button
                        type="button"
                        className="lc-btn lc-btn-locate"
                        data-link-locate={item.node_id}
                        disabled={!!busyKey}
                        onClick={() => void handleLocate(item)}
                      >
                        <LocateFixed size={13} aria-hidden="true" />
                        {locatingThis ? (en ? 'Locating…' : '定位中…') : en ? 'Locate' : '定位'}
                      </button>
                    )}
                    {revocable && !confirming && (
                      <button
                        type="button"
                        className="lc-btn lc-btn-danger"
                        data-link-revoke={item.id}
                        disabled={!!busyKey}
                        onClick={() => {
                          setConfirmBatch(false);
                          setConfirmSingleId(item.id);
                        }}
                      >
                        <Trash2 size={13} aria-hidden="true" />
                        {en ? 'Revoke' : '撤销'}
                      </button>
                    )}
                  </div>

                  {confirming && (
                    <div
                      className="lc-confirm"
                      data-link-confirm={item.id}
                      role="group"
                      aria-label={en ? 'Confirm revoke' : '确认撤销直链'}
                    >
                      <span>
                        {en
                          ? `Revoke direct link for “${item.node_name}”?`
                          : `确认撤销「${item.node_name}」的直链？`}
                      </span>
                      <div className="lc-confirm-actions">
                        <button
                          type="button"
                          className="lc-btn lc-btn-danger"
                          data-link-confirm-ok={item.id}
                          disabled={!!busyKey}
                          onClick={() =>
                            void runRevoke(
                              [{ id: item.id, name: item.node_name }],
                              `revoke:${item.id}`,
                            )
                          }
                        >
                          {revokingThis
                            ? en
                              ? 'Revoking…'
                              : '撤销中…'
                            : en
                              ? 'Confirm revoke'
                              : '确认撤销'}
                        </button>
                        <button
                          type="button"
                          className="lc-btn lc-btn-plain"
                          data-link-confirm-cancel={item.id}
                          disabled={!!busyKey}
                          onClick={() => setConfirmSingleId(null)}
                        >
                          {en ? 'Cancel' : '取消'}
                        </button>
                      </div>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}

        {data && !current?.error && rows.length > 0 && (
          <Pagination
            page={data.page}
            pages={data.total_pages}
            total={data.total}
            onChange={changePage}
            disabled={loading || !!busyKey}
          />
        )}
      </div>
    </Popup>
  );
}
