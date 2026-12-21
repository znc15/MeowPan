import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  Check,
  CheckCheck,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Clock,
  Download,
  FolderOpen,
  Inbox,
  Layers,
  MailOpen,
  RefreshCw,
  ShieldCheck,
  Upload,
} from 'lucide-react';
import { ApiError, api, requestRaw, type PagedEnvelope } from '../lib/api';
import { formatDateTime, messages } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { reportLabels } from '../lib/reports';
import { useApp } from '../lib/store';
import { Notice } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import { isNonChineseLocale } from '../lib/appearance';

const path = '/api/v1/notifications';
type Category = 'uploads' | 'tasks' | 'shares' | 'account' | 'membership' | 'delivery';

const categoryLabels: Record<Category | '', { zh: string; en: string }> = {
  '': { zh: '全部', en: 'All' },
  uploads: { zh: '上传', en: 'Uploads' },
  tasks: { zh: '任务', en: 'Tasks' },
  shares: { zh: '分享', en: 'Shares' },
  account: { zh: '账户', en: 'Account' },
  membership: { zh: '会员', en: 'Membership' },
  delivery: { zh: '投递', en: 'Delivery' },
};

interface Item {
  report_id?: string;
  share_id?: string;
  file_id?: string;
  upload_count?: number;
  id: string;
  type: string;
  title: string;
  detail: string;
  occurred_at: string;
  read_at: string | null;
}

interface PagedState {
  key: string;
  pages: Item[][];
  page: number;
  cursor: string | null;
  busy: boolean;
  error: string;
}

const titles: Record<string, string> = {
  'share.submitted': 'New submission',
  'report.reviewed': 'Report decision',
  'appeal.reviewed': 'Appeal decision',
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

function listBase(category: Category | '', unreadOnly: boolean) {
  const params = new URLSearchParams({ limit: '10' });
  if (category) params.set('category', category);
  if (unreadOnly) params.set('unread', '1');
  return path + '?' + params.toString();
}

function batchBase(batchId: string) {
  const params = new URLSearchParams({ limit: '10', batch: batchId });
  return path + '?' + params.toString();
}

function emptyState(key: string): PagedState {
  return { key, pages: [], page: 1, cursor: null, busy: true, error: '' };
}

function usePagedNotifications(base: string, refresh: () => void) {
  const {
    state: { locale },
  } = useApp();
  const [reloadKey, setReloadKey] = useState(0);
  const key = base + '|' + reloadKey + '|' + locale;
  const [stored, setStored] = useState<PagedState>(() => emptyState(key));
  const current = stored.key === key ? stored : emptyState(key);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setStored(emptyState(key));
    void requestRaw<PagedEnvelope<Item>>(base, { signal: controller.signal })
      .then((res) => {
        if (controller.signal.aborted) return;
        setStored((prev) =>
          prev.key === key
            ? { ...prev, pages: [res.data], cursor: res.page.next_cursor, busy: false, error: '' }
            : prev,
        );
        refresh();
      })
      .catch((err) => {
        if (controller.signal.aborted) return;
        setStored((prev) =>
          prev.key === key
            ? { ...prev, pages: [], cursor: null, busy: false, error: formatError(locale, err) }
            : prev,
        );
      });
    return () => {
      abortRef.current?.abort();
      abortRef.current = null;
    };
  }, [base, key, locale, refresh]);

  const setError = useCallback((message: string) => {
    setStored((prev) => ({ ...prev, error: message }));
  }, []);

  const applyRead = useCallback((ids: string[] | null, readAt: string) => {
    setStored((prev) => ({
      ...prev,
      pages: prev.pages.map((rows) =>
        rows.map((item) =>
          (ids === null || ids.includes(item.id)) && !item.read_at
            ? { ...item, read_at: readAt }
            : item,
        ),
      ),
    }));
  }, []);

  const reload = useCallback(() => setReloadKey((n) => n + 1), []);

  const turn = async (target: number) => {
    const { pages, cursor, busy } = current;
    if (busy) return;
    if (target <= pages.length) {
      setStored((prev) => (prev.key === key ? { ...prev, page: target, error: '' } : prev));
      return;
    }
    if (target !== pages.length + 1 || !cursor) return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setStored((prev) => (prev.key === key ? { ...prev, busy: true, error: '' } : prev));
    let res: PagedEnvelope<Item>;
    let reset = false;
    try {
      try {
        res = await requestRaw<PagedEnvelope<Item>>(
          base + '&cursor=' + encodeURIComponent(cursor),
          { signal: controller.signal },
        );
      } catch (err) {
        if (err instanceof ApiError && err.code === 'CURSOR_EXPIRED') {
          reset = true;
          res = await requestRaw<PagedEnvelope<Item>>(base, { signal: controller.signal });
        } else throw err;
      }
    } catch (err) {
      if (controller.signal.aborted) return;
      setStored((prev) =>
        prev.key === key ? { ...prev, busy: false, error: formatError(locale, err) } : prev,
      );
      return;
    }
    if (controller.signal.aborted) return;
    const pageData = res;
    setStored((prev) => {
      if (prev.key !== key) return prev;
      if (reset) {
        return {
          ...prev,
          pages: [pageData.data],
          page: 1,
          cursor: pageData.page.next_cursor,
          busy: false,
          error: '',
        };
      }
      if (!pageData.data.length) {
        return { ...prev, cursor: pageData.page.next_cursor, busy: false, error: '' };
      }
      return {
        ...prev,
        pages: [...prev.pages, pageData.data],
        page: target,
        cursor: pageData.page.next_cursor,
        busy: false,
        error: '',
      };
    });
  };

  return {
    pages: current.pages,
    page: current.page,
    items: current.pages[current.page - 1],
    pageCount: current.pages.length + (current.cursor ? 1 : 0),
    busy: current.busy,
    error: current.error,
    setError,
    applyRead,
    reload,
    turn,
  };
}

function useLocateUpload(close: () => void) {
  const {
    state: { locale },
    toast,
    goNav,
    patch,
  } = useApp();
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const en = isNonChineseLocale(locale);
  return useCallback(
    async (fileId: string) => {
      try {
        const { node } = await api.files.get(fileId);
        if (!mounted.current) return;
        if (!node || node.deleted_at) {
          toast(en ? 'This file is no longer available' : '文件不存在或已删除', 'error');
          return;
        }
        close();
        goNav('files');
        patch({
          currentFolderId: node.parent_id || 'root',
          inspectedId: node.id,
          selectedIds: new Set([node.id]),
        });
      } catch (err) {
        if (!mounted.current) return;
        const missing =
          err instanceof ApiError &&
          (err.status === 404 || err.status === 410 || err.code === 'RESOURCE_NOT_FOUND');
        toast(
          missing
            ? en
              ? 'This file is no longer available'
              : '文件不存在或已删除'
            : formatError(locale, err),
          'error',
        );
      }
    },
    [close, en, goNav, locale, patch, toast],
  );
}

function NotificationRow({
  item,
  busy,
  mode,
  checked,
  onSelect,
  onOpenBatch,
  onRead,
  onSubmission,
  onLocate,
}: {
  item: Item;
  busy: boolean;
  mode: 'list' | 'batch';
  checked?: boolean;
  onSelect?: (id: string, checked: boolean) => void;
  onOpenBatch?: (item: Item) => void;
  onRead?: (id: string) => void;
  onSubmission?: (item: Item) => void;
  onLocate?: (fileId: string) => void;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const labels = reportLabels(en);
  const reportResults: Record<string, string> = { ...labels.statuses, ...labels.appeals };
  const failed = item.type.endsWith('.failed');
  const Icon = failed
    ? CircleAlert
    : item.type === 'share.submitted'
      ? Inbox
      : item.type === 'file.uploaded'
        ? Upload
        : item.type === 'offline.succeeded'
          ? Download
          : item.type === 'membership.expiring'
            ? Clock
            : ShieldCheck;
  const genericTitle = en ? (titles[item.type] ?? item.title) : item.title;
  const detail = item.report_id
    ? reportResults[item.detail]
    : item.type === 'membership.expiring'
      ? formatDateTime(locale, item.detail)
      : en && failed && item.detail
        ? item.detail.includes('已停用')
          ? 'Endpoint gone. Webhook disabled.'
          : 'Check your subscription settings.'
        : item.detail;
  const batchCount =
    mode === 'list' && item.upload_count && item.upload_count > 1 ? item.upload_count : 0;
  const title = mode === 'batch' ? item.detail || genericTitle : genericTitle;
  const detailText = mode === 'batch' ? '' : detail;
  const tone = failed ? 'error' : item.read_at ? 'read' : 'unread';
  const fileId = item.file_id;
  const missing =
    mode === 'batch' ? !fileId : item.type === 'file.uploaded' && !fileId && !batchCount;
  const locateLabel = en ? 'Show file in folder: ' + title : '打开文件所在位置：' + title;
  return (
    <div data-notification-id={item.id} data-mode={mode} className="mp-notify-row mp-hairline-t">
      {mode === 'list' && onSelect && (
        <input
          type="checkbox"
          className="md-checkbox mp-notify-check"
          data-select-notification={item.id}
          checked={!!checked}
          disabled={busy}
          aria-label={(en ? 'Select notification: ' : '选择通知：') + title}
          onChange={(e) => onSelect(item.id, e.target.checked)}
        />
      )}
      <span aria-hidden className="mp-notify-iconbox" data-tone={tone}>
        <Icon size={17} />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <p
            className={`min-w-0 ${mode === 'batch' ? 'truncate' : '[overflow-wrap:anywhere]'} ${item.read_at ? 'md-text-variant' : 'font-semibold'}`}
            title={mode === 'batch' ? title : undefined}
          >
            {title}
          </p>
          {batchCount > 1 && (
            <span className="mp-notify-badge">
              {en ? `${batchCount} files` : `${batchCount} 个文件`}
            </span>
          )}
        </div>
        {detailText && (
          <p className="md-text-variant mt-0.5 text-[13px] [overflow-wrap:anywhere]">
            {detailText}
          </p>
        )}
        <time className="mp-sub" dateTime={item.occurred_at}>
          {formatDateTime(locale, item.occurred_at)}
        </time>
        {mode === 'list' &&
          (batchCount > 1 || fileId || missing || item.report_id || item.share_id) && (
            <div className="mp-notify-row-actions">
              {batchCount > 1 && onOpenBatch && (
                <button
                  type="button"
                  data-open-batch={item.id}
                  className="mp-notify-link"
                  disabled={busy}
                  onClick={() => onOpenBatch(item)}
                >
                  <Layers size={14} aria-hidden />
                  {en ? 'View batch' : '查看本批明细'}
                </button>
              )}
              {fileId && onLocate && (
                <button
                  type="button"
                  data-locate-upload={fileId}
                  className="mp-notify-link"
                  disabled={busy}
                  onClick={() => onLocate(fileId)}
                >
                  <FolderOpen size={14} aria-hidden />
                  {en ? 'Show in folder' : '打开所在位置'}
                </button>
              )}
              {missing && (
                <span className="mp-notify-missing">{en ? 'Unavailable' : '文件已移除'}</span>
              )}
              {(item.report_id || item.share_id) && onSubmission && (
                <button
                  type="button"
                  data-submission-alert={item.share_id}
                  className="mp-notify-link"
                  disabled={busy}
                  onClick={() => onSubmission(item)}
                >
                  <ChevronRight size={14} aria-hidden />
                  {item.share_id
                    ? en
                      ? 'View submissions'
                      : '查看投稿'
                    : en
                      ? 'View decision'
                      : '查看处理记录'}
                </button>
              )}
            </div>
          )}
      </div>
      {mode === 'batch' &&
        (fileId && onLocate ? (
          <button
            type="button"
            data-locate-upload={fileId}
            className="mp-notify-icon-btn md-btn-text"
            disabled={busy}
            aria-label={locateLabel}
            title={en ? 'Show in folder' : '打开所在位置'}
            onClick={() => onLocate(fileId)}
          >
            <FolderOpen size={17} aria-hidden />
          </button>
        ) : missing ? (
          <span className="mp-notify-missing">{en ? 'Unavailable' : '文件已移除'}</span>
        ) : null)}
      {mode === 'list' && onRead && !item.read_at && (
        <button
          type="button"
          className="mp-notify-icon-btn md-btn-text"
          disabled={busy}
          title={en ? 'Mark read' : '标为已读'}
          aria-label={(en ? 'Mark read: ' : '标为已读：') + title}
          onClick={() => onRead(item.id)}
        >
          <Check size={17} aria-hidden />
        </button>
      )}
    </div>
  );
}

function BatchDetail({
  batch,
  close,
  refresh,
  onBack,
  onBatchRead,
}: {
  batch: Item;
  close: () => void;
  refresh: () => void;
  onBack: () => void;
  onBatchRead: (id: string, readAt: string) => void;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const locate = useLocateUpload(close);
  const list = usePagedNotifications(batchBase(batch.id), refresh);
  const [actionBusy, setActionBusy] = useState(false);
  const bodyRef = useRef<HTMLDivElement>(null);
  const busy = list.busy || actionBusy;
  const items = list.items;
  const batchCount = batch.upload_count && batch.upload_count > 1 ? batch.upload_count : 0;

  useEffect(() => {
    bodyRef.current?.scrollTo(0, 0);
  }, [list.page]);

  const readBatch = async () => {
    if (busy || batch.read_at) return;
    setActionBusy(true);
    list.setError('');
    try {
      await requestRaw<void>(path + '/read', { method: 'PUT', body: { id: batch.id } });
      const at = new Date().toISOString();
      list.applyRead(null, at);
      onBatchRead(batch.id, at);
    } catch (err) {
      list.setError(formatError(locale, err));
    } finally {
      setActionBusy(false);
    }
  };

  return (
    <>
      <div className="mp-notify-subhead">
        <button
          type="button"
          className="mp-text mp-notify-back"
          disabled={actionBusy}
          onClick={onBack}
        >
          <ChevronLeft size={17} aria-hidden />
          {en ? 'Back' : '返回'}
        </button>
        <div className="mp-notify-batch-heading">
          <span className="min-w-0 font-semibold [overflow-wrap:anywhere]">
            {en ? 'Upload batch' : '上传批次'}
          </span>
          {batchCount > 1 && (
            <span className="mp-notify-badge">
              {en ? `${batchCount} files` : `${batchCount} 个文件`}
            </span>
          )}
          {batch.read_at && (
            <span className="mp-sub inline-flex items-center gap-1">
              <Check size={13} aria-hidden />
              {en ? 'Read' : '已读'}
            </span>
          )}
        </div>
        <div className="mp-notify-batch-actions">
          {!batch.read_at && (
            <button
              type="button"
              className="mp-text mp-notify-batch-read"
              disabled={busy}
              onClick={() => void readBatch()}
            >
              <Check size={16} aria-hidden />
              {en ? 'Mark read' : '标为已读'}
            </button>
          )}
          <button
            type="button"
            className="mp-notify-icon-btn md-btn-text"
            aria-label={en ? 'Refresh' : '刷新'}
            title={en ? 'Refresh' : '刷新'}
            disabled={busy}
            onClick={() => list.reload()}
          >
            <RefreshCw size={16} aria-hidden />
          </button>
        </div>
      </div>
      {list.error && (
        <div className="mp-notify-notice">
          <Notice error={list.error} />
        </div>
      )}
      <div ref={bodyRef} className="mp-notify-body mp-scroll" aria-busy={busy}>
        {!items && busy ? (
          <Spinner label={messages[locale].loading} />
        ) : !items ? (
          <div className="mp-notify-state">
            <CircleAlert size={26} aria-hidden />
            <span>{en ? 'Couldn’t load upload records' : '上传明细加载失败'}</span>
            <button type="button" className="mp-text" onClick={() => list.reload()}>
              {en ? 'Retry' : '重试'}
            </button>
          </div>
        ) : items.length === 0 ? (
          <div className="mp-notify-state">
            <Inbox size={28} aria-hidden />
            <span>{en ? 'No upload records' : '暂无上传明细'}</span>
          </div>
        ) : (
          items.map((item) => (
            <NotificationRow key={item.id} item={item} busy={busy} mode="batch" onLocate={locate} />
          ))
        )}
      </div>
      <Pagination
        page={list.page}
        pages={list.pageCount}
        disabled={busy}
        onChange={(next) => void list.turn(next)}
      />
    </>
  );
}

export default function InboxList({
  refresh,
  count,
  close,
}: {
  refresh: () => void;
  count?: number;
  close: () => void;
}) {
  const {
    state: { locale },
    goNav,
    patch,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [category, setCategory] = useState<Category | ''>('');
  const [unreadOnly, setUnreadOnly] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [actionBusy, setActionBusy] = useState(false);
  const [batch, setBatch] = useState<Item | null>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const mounted = useRef(true);
  const unreadRef = useRef(unreadOnly);
  const locate = useLocateUpload(close);
  const list = usePagedNotifications(listBase(category, unreadOnly), refresh);
  const busy = list.busy || actionBusy;
  const items = list.items;
  const filtered = !!category || unreadOnly;
  const pageIds = items ? new Set(items.map((item) => item.id)) : null;

  useLayoutEffect(() => {
    unreadRef.current = unreadOnly;
  }, [unreadOnly]);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  useEffect(() => {
    listRef.current?.scrollTo(0, 0);
  }, [list.page, category, unreadOnly]);

  const shownSelected =
    unreadOnly && pageIds
      ? new Set(Array.from(selected).filter((id) => pageIds.has(id)))
      : selected;
  if (unreadOnly && pageIds && shownSelected.size !== selected.size) {
    setSelected(shownSelected);
  }

  const removeSelected = (ids: string[] | null) => {
    setSelected((prev) => {
      if (!prev.size) return prev;
      const next = new Set(prev);
      if (ids === null) next.clear();
      else ids.forEach((id) => next.delete(id));
      return next;
    });
  };

  const runRead = async (
    body: { id?: string; ids?: string[]; through?: string; category?: Category },
    ids: string[] | null,
  ) => {
    if (busy) return;
    setActionBusy(true);
    list.setError('');
    try {
      await requestRaw<void>(path + '/read', { method: 'PUT', body });
      if (unreadRef.current) {
        removeSelected(ids);
        list.reload();
      } else {
        list.applyRead(ids, new Date().toISOString());
        removeSelected(ids);
      }
      refresh();
    } catch (err) {
      list.setError(formatError(locale, err));
    } finally {
      setActionBusy(false);
    }
  };

  const readAll = () => {
    const first = list.pages[0]?.[0];
    if (!first) return;
    void runRead(category ? { through: first.id, category } : { through: first.id }, null);
  };

  const readSelected = () => {
    const ids = Array.from(shownSelected);
    if (!ids.length) return;
    void runRead({ ids }, ids);
  };

  const readOne = (id: string) => {
    void runRead({ id }, [id]);
  };

  const openSubmission = async (item: Item) => {
    if (busy) return;
    if (!item.read_at) {
      setActionBusy(true);
      list.setError('');
      try {
        await requestRaw<void>(path + '/read', { method: 'PUT', body: { id: item.id } });
        refresh();
      } catch (err) {
        list.setError(formatError(locale, err));
        return;
      } finally {
        setActionBusy(false);
      }
      if (!mounted.current) return;
    }
    close();
    goNav('shares');
    if (item.share_id) {
      patch({
        shareTab: 'pending',
        submissionShare: { id: item.share_id, name: item.detail },
      });
    } else patch({ shareTab: 'appeals', appealReportId: item.report_id });
  };

  if (batch) {
    return (
      <BatchDetail
        batch={batch}
        close={close}
        refresh={refresh}
        onBack={() => setBatch(null)}
        onBatchRead={(id, readAt) => {
          setBatch((prev) => (prev && prev.id === id ? { ...prev, read_at: readAt } : prev));
          removeSelected([id]);
          if (unreadRef.current) list.reload();
          else list.applyRead([id], readAt);
          refresh();
        }}
      />
    );
  }

  const hasUnread =
    count === undefined || count > 0 || list.pages.some((rows) => rows.some((v) => !v.read_at));
  const markAllLabel = category
    ? en
      ? `Mark all ${categoryLabels[category].en.toLowerCase()} read`
      : `将全部${categoryLabels[category].zh}标为已读`
    : en
      ? 'Mark all read'
      : '全部已读';

  return (
    <>
      <div className="mp-notify-tools">
        <div className="mp-notify-filters">
          <label className="mp-notify-select-wrap">
            <span className="sr-only">{en ? 'Notification category' : '通知分类'}</span>
            <select
              data-inbox-category
              className="mp-notify-select"
              aria-label={en ? 'Notification category' : '通知分类'}
              value={category}
              onChange={(e) => {
                setCategory(e.target.value as Category | '');
                setSelected(new Set());
              }}
            >
              {(Object.keys(categoryLabels) as (Category | '')[]).map((value) => (
                <option key={value} value={value}>
                  {en ? categoryLabels[value].en : categoryLabels[value].zh}
                </option>
              ))}
            </select>
            <ChevronDown size={15} aria-hidden className="mp-notify-select-icon" />
          </label>
          <button
            type="button"
            data-inbox-unread
            aria-pressed={unreadOnly}
            className={`md-chip mp-notify-chip${unreadOnly ? ' active' : ''}`}
            onClick={() => {
              setUnreadOnly((v) => !v);
              setSelected(new Set());
            }}
          >
            <MailOpen size={15} aria-hidden />
            {en ? 'Unread only' : '只看未读'}
          </button>
          <button
            type="button"
            className="mp-notify-icon-btn md-btn-text"
            aria-label={en ? 'Refresh' : '刷新'}
            title={en ? 'Refresh' : '刷新'}
            disabled={busy}
            onClick={() => {
              setSelected(new Set());
              list.reload();
            }}
          >
            <RefreshCw size={16} aria-hidden />
          </button>
        </div>
        <div className="mp-notify-meta">
          <span className="mp-sub" role="status">
            {count === undefined
              ? ''
              : category
                ? en
                  ? `${count} unread total`
                  : `共 ${count} 条未读`
                : en
                  ? `${count} unread`
                  : `${count} 条未读`}
          </span>
          <button
            type="button"
            className="mp-text mp-notify-all"
            disabled={busy || !items?.length || !hasUnread}
            onClick={readAll}
          >
            <CheckCheck size={16} aria-hidden />
            {markAllLabel}
          </button>
        </div>
      </div>
      {shownSelected.size > 0 && !!items?.length && (
        <div className="mp-notify-selection">
          <span className="mp-sub">
            {en ? `${shownSelected.size} selected` : `已选 ${shownSelected.size} 项`}
          </span>
          <button
            type="button"
            data-read-selected
            className="mp-text mp-notify-selected-read"
            disabled={busy}
            onClick={readSelected}
          >
            <Check size={16} aria-hidden />
            {en ? 'Mark read' : '标为已读'}
          </button>
        </div>
      )}
      {list.error && (
        <div className="mp-notify-notice">
          <Notice error={list.error} />
        </div>
      )}
      <div ref={listRef} className="mp-notify-body mp-scroll" aria-busy={busy}>
        {!items && busy ? (
          <Spinner label={messages[locale].loading} />
        ) : !items ? (
          <div className="mp-notify-state">
            <CircleAlert size={26} aria-hidden />
            <span>{en ? 'Couldn’t load notifications' : '通知加载失败'}</span>
            <button type="button" className="mp-text" onClick={() => list.reload()}>
              {en ? 'Retry' : '重试'}
            </button>
          </div>
        ) : items.length === 0 ? (
          <div className="mp-notify-state">
            <Inbox size={28} aria-hidden />
            <span>
              {filtered
                ? en
                  ? 'No matching notifications'
                  : '没有符合条件的通知'
                : en
                  ? 'No notifications'
                  : '暂无通知'}
            </span>
          </div>
        ) : (
          items.map((item) => (
            <NotificationRow
              key={item.id}
              item={item}
              busy={busy}
              mode="list"
              checked={selected.has(item.id)}
              onSelect={(id, checked) =>
                setSelected((prev) => {
                  const next = new Set(prev);
                  if (checked) next.add(id);
                  else next.delete(id);
                  return next;
                })
              }
              onOpenBatch={(target) => {
                setSelected(new Set());
                setBatch(target);
              }}
              onRead={readOne}
              onSubmission={(item) => void openSubmission(item)}
              onLocate={locate}
            />
          ))
        )}
      </div>
      <Pagination
        page={list.page}
        pages={list.pageCount}
        disabled={busy}
        onChange={(next) => {
          setSelected(new Set());
          void list.turn(next);
        }}
      />
    </>
  );
}
