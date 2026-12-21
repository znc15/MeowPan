import { useEffect, useRef, useState } from 'react';
import {
  ChevronDown,
  Copy,
  Edit3,
  FilePlus2,
  FolderInput,
  History,
  LocateFixed,
  Pencil,
  RefreshCw,
  RotateCcw,
  Search,
  Star,
  Trash2,
  Undo2,
  Upload,
  type LucideIcon,
} from 'lucide-react';
import { api, ApiError, requestRaw, type FileOperationDTO, type PagedEnvelope } from '../lib/api';
import { formatDateTime } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import { Notice, Popup } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import './file-history.css';
import { isNonChineseLocale } from '../lib/appearance';

type Action = FileOperationDTO['action'];

const ACTIONS: Action[] = [
  'rename',
  'move',
  'star',
  'upload',
  'create',
  'copy',
  'trash',
  'restore',
  'update',
  'undo',
];

const ACTION_LABELS: Record<Action, { zh: string; en: string }> = {
  rename: { zh: '重命名', en: 'Rename' },
  move: { zh: '移动', en: 'Move' },
  star: { zh: '星标', en: 'Star' },
  upload: { zh: '上传', en: 'Upload' },
  create: { zh: '新建', en: 'Create' },
  copy: { zh: '复制', en: 'Copy' },
  trash: { zh: '移至回收站', en: 'Moved to trash' },
  restore: { zh: '还原', en: 'Restored' },
  update: { zh: '更新', en: 'Updated' },
  undo: { zh: '撤销', en: 'Undo' },
};

const ACTION_ICONS: Record<Action, LucideIcon> = {
  rename: Pencil,
  move: FolderInput,
  star: Star,
  upload: Upload,
  create: FilePlus2,
  copy: Copy,
  trash: Trash2,
  restore: RotateCcw,
  update: Edit3,
  undo: Undo2,
};

function dayBoundary(day: string, offset: number) {
  const date = new Date(day + 'T00:00:00');
  if (Number.isNaN(date.getTime())) return '';
  date.setDate(date.getDate() + offset);
  return date.toISOString();
}

function actionLabel(item: FileOperationDTO, en: boolean) {
  if (item.action === 'star' && typeof item.starred === 'boolean') {
    if (en) return item.starred ? 'Added star' : 'Removed star';
    return item.starred ? '加星标' : '取消星标';
  }
  const label = ACTION_LABELS[item.action];
  return en ? label.en : label.zh;
}

function itemName(item: FileOperationDTO, en: boolean) {
  if (item.display_name) return item.display_name;
  if (item.action === 'trash' || item.deleted_at) return en ? 'Deleted item' : '已删除项目';
  return en ? 'Untitled item' : '未命名项目';
}

export default function FileHistoryDialog() {
  const { state, closeModal, goNav, patch, toast, refreshAfterTrash, refreshFiles } = useApp();
  const { locale, user } = state;
  const en = isNonChineseLocale(locale);
  const [query, setQuery] = useState('');
  const [appliedQuery, setAppliedQuery] = useState('');
  const [action, setAction] = useState('');
  const [fromDate, setFromDate] = useState('');
  const [untilDate, setUntilDate] = useState('');
  const [tick, setTick] = useState(0);
  const [view, setView] = useState(() => ({
    key: ['', '', '', ''].join('\u0000'),
    page: 0,
    cursors: [null] as (string | null)[],
  }));
  const [result, setResult] = useState<{
    key: string;
    data?: PagedEnvelope<FileOperationDTO>;
    error?: string;
  }>();
  const [loading, setLoading] = useState(true);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [confirmOp, setConfirmOp] = useState<string | null>(null);
  const alive = useRef(true);

  const dateInvalid = Boolean(fromDate && untilDate && fromDate > untilDate);
  const filterKey = [appliedQuery, action, fromDate, untilDate].join('\u0000');
  if (view.key !== filterKey) {
    setConfirmOp(null);
    setView({ key: filterKey, page: 0, cursors: [null] });
  }
  const cursor = view.cursors[view.page] ?? null;
  const requestKey = `${filterKey}|${cursor ?? ''}`;
  const current = result?.key === requestKey ? result : undefined;
  const rows = current?.data?.data ?? [];
  const meta = current?.data?.page;
  const nextCursor = meta?.has_more && meta.next_cursor ? meta.next_cursor : null;
  const pages = view.page + 1 + (nextCursor ? 1 : 0);
  const filtered = Boolean(appliedQuery || action || fromDate || untilDate);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  useEffect(() => {
    const timer = window.setTimeout(() => setAppliedQuery(query.trim()), 240);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    if (dateInvalid) return;
    const controller = new AbortController();
    const params = new URLSearchParams({ limit: '10' });
    if (cursor) params.set('cursor', cursor);
    if (action) params.set('action', action);
    if (appliedQuery) params.set('q', appliedQuery);
    const from = fromDate ? dayBoundary(fromDate, 0) : '';
    const until = untilDate ? dayBoundary(untilDate, 1) : '';
    if (from) params.set('from', from);
    if (until) params.set('until', until);
    const page = view.page;
    async function load() {
      setLoading(true);
      try {
        const data = await requestRaw<PagedEnvelope<FileOperationDTO>>(
          `/api/v1/file-operations?${params}`,
          { signal: controller.signal },
        );
        if (controller.signal.aborted) return;
        setResult({ key: requestKey, data });
      } catch (err) {
        if (controller.signal.aborted) return;
        if (err instanceof ApiError && err.code === 'CURSOR_EXPIRED' && page > 0) {
          setView((prev) =>
            prev.key === filterKey ? { ...prev, page: 0, cursors: [null] } : prev,
          );
          return;
        }
        setResult({ key: requestKey, error: formatError(locale, err) });
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    }
    void load();
    return () => controller.abort();
  }, [
    requestKey,
    dateInvalid,
    cursor,
    action,
    appliedQuery,
    fromDate,
    untilDate,
    locale,
    tick,
    filterKey,
    view.page,
  ]);

  function changePage(target: number) {
    const index = target - 1;
    if (index === view.page || index < 0 || index >= pages) return;
    setConfirmOp(null);
    if (index < view.page) {
      setView((prev) => (prev.key === filterKey ? { ...prev, page: index } : prev));
    } else if (index === view.page + 1 && nextCursor) {
      setView((prev) =>
        prev.key === filterKey
          ? {
              ...prev,
              page: index,
              cursors: [...prev.cursors.slice(0, prev.page + 1), nextCursor],
            }
          : prev,
      );
    }
  }

  async function runUndo(item: FileOperationDTO) {
    const op = item.operation_id;
    if (!op || busyKey) return;
    setBusyKey(`undo:${op}`);
    try {
      const { count: undoneCount } = await api.files.undo(op);
      toast(
        en
          ? `Undid ${undoneCount} ${undoneCount === 1 ? 'change' : 'changes'}`
          : `已撤销 ${undoneCount} 项`,
        'success',
      );
      if (alive.current) {
        setConfirmOp(null);
        setTick((value) => value + 1);
      }
      await refreshFiles();
    } catch (err) {
      if (alive.current) {
        setConfirmOp(null);
        setTick((value) => value + 1);
      }
      toast(formatError(locale, err), 'error');
    } finally {
      if (alive.current) setBusyKey(null);
    }
  }

  async function runRestore(item: FileOperationDTO) {
    if (!item.deleted_at || busyKey) return;
    setBusyKey(`restore:${item.id}`);
    try {
      await api.trash.restore(item.node_id, { if_deleted_at: item.deleted_at });
      const label = item.display_name || (en ? 'item' : '项目');
      toast(en ? `Restored ${label}` : `已还原 ${label}`, 'success');
      if (alive.current) setTick((value) => value + 1);
      await refreshAfterTrash();
    } catch (err) {
      const conflict =
        err instanceof ApiError &&
        (err.status === 409 ||
          err.status === 412 ||
          err.status === 423 ||
          err.code === 'NAME_CONFLICT' ||
          err.code === 'VERSION_CONFLICT');
      if (conflict) {
        if (alive.current) setTick((value) => value + 1);
        toast(
          en ? 'Open Trash to choose another name or location.' : '还原失败，请在回收站处理',
          'error',
          {
            owner: user.id,
            label: en ? 'Open trash' : '前往回收站',
            run: () => {
              closeModal();
              goNav('trash');
            },
          },
        );
      } else {
        toast(formatError(locale, err), 'error');
        if (
          err instanceof ApiError &&
          (err.status === 404 || err.status === 410) &&
          alive.current
        ) {
          setTick((value) => value + 1);
        }
      }
    } finally {
      if (alive.current) setBusyKey(null);
    }
  }

  async function runLocate(item: FileOperationDTO) {
    if (busyKey) return;
    setBusyKey(`locate:${item.id}`);
    try {
      const { node } = await api.files.get(item.node_id);
      if (!alive.current) return;
      if (!node || node.deleted_at) {
        toast(en ? 'This file is no longer available' : '文件不存在或已删除', 'error');
        setTick((value) => value + 1);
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
            ? 'This file is no longer available'
            : '文件不存在或已删除'
          : formatError(locale, err),
        'error',
      );
      if (missing) {
        setTick((value) => value + 1);
        void refreshFiles();
      }
    } finally {
      if (alive.current) setBusyKey(null);
    }
  }

  function place(name?: string) {
    if (!name) return '';
    if (name === '/') return en ? 'Root' : '根目录';
    return name;
  }

  const seenOps = new Set<string>();

  return (
    <Popup title={en ? 'File history' : '文件操作记录'}>
      <div data-file-history className="mp-history">
        <div className="fh-tools">
          <div className="fh-search-wrap">
            <Search size={15} aria-hidden="true" />
            <input
              data-history-search
              type="search"
              className="fh-input"
              aria-label={en ? 'Search file history' : '搜索文件操作记录'}
              placeholder={en ? 'Name or old name' : '文件名或原名'}
              autoComplete="off"
              spellCheck={false}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
          </div>
          <div className="fh-select-wrap">
            <select
              data-history-filter
              className="fh-select"
              aria-label={en ? 'Filter by action' : '按操作类型筛选'}
              value={action}
              onChange={(event) => setAction(event.target.value)}
            >
              <option value="">{en ? 'All actions' : '全部操作'}</option>
              {ACTIONS.map((value) => (
                <option key={value} value={value}>
                  {en ? ACTION_LABELS[value].en : ACTION_LABELS[value].zh}
                </option>
              ))}
            </select>
            <ChevronDown size={14} aria-hidden="true" />
          </div>
          <button
            type="button"
            data-history-refresh
            className="fh-icon-btn"
            aria-label={en ? 'Refresh history' : '刷新记录'}
            title={en ? 'Refresh history' : '刷新记录'}
            disabled={loading || dateInvalid || !!busyKey}
            onClick={() => setTick((value) => value + 1)}
          >
            <RefreshCw size={15} aria-hidden="true" className={loading ? 'fh-spin' : undefined} />
          </button>
          <div className="fh-dates">
            <label className="fh-date">
              <span>{en ? 'From' : '从'}</span>
              <input
                data-history-from
                type="date"
                aria-label={en ? 'Start date' : '开始日期'}
                value={fromDate}
                max={untilDate || undefined}
                onChange={(event) => setFromDate(event.target.value)}
              />
            </label>
            <label className="fh-date">
              <span>{en ? 'To' : '至'}</span>
              <input
                data-history-until
                type="date"
                aria-label={en ? 'End date' : '结束日期'}
                value={untilDate}
                min={fromDate || undefined}
                onChange={(event) => setUntilDate(event.target.value)}
              />
            </label>
          </div>
        </div>

        {dateInvalid ? (
          <div className="fh-state fh-invalid" role="status">
            <p>{en ? 'End date is earlier than start date.' : '结束日期不能早于开始日期'}</p>
          </div>
        ) : current?.error ? (
          <div className="fh-state">
            <Notice error={current.error} />
            <button
              type="button"
              className="fh-btn fh-btn-plain"
              disabled={loading}
              onClick={() => {
                setResult(undefined);
                setTick((value) => value + 1);
              }}
            >
              {en ? 'Retry' : '重试'}
            </button>
          </div>
        ) : !current ? (
          <Spinner label={en ? 'Loading history' : '正在加载记录'} />
        ) : rows.length === 0 ? (
          <div className="fh-empty">
            <History size={22} aria-hidden="true" />
            <p>
              {filtered
                ? en
                  ? 'No matching records'
                  : '没有符合条件的记录'
                : en
                  ? 'No history yet'
                  : '暂无操作记录'}
            </p>
          </div>
        ) : (
          <ul
            key={requestKey}
            className="fh-list"
            aria-label={en ? 'File operation records' : '文件操作记录'}
            aria-busy={loading}
          >
            {rows.map((item) => {
              const name = itemName(item, en);
              const ActionIcon = ACTION_ICONS[item.action];
              const op = item.operation_id;
              const count = item.operation_count ?? 1;
              const location = item.parent_name ? place(item.parent_name) : '';
              const locationText =
                location && item.action === 'move' && item.before_parent_name
                  ? item.before_parent_name === item.parent_name
                    ? location
                    : `${place(item.before_parent_name)} → ${location}`
                  : location;
              const beforeName =
                item.before_name && item.before_name !== item.display_name ? item.before_name : '';
              const canUndo = item.can_undo && !!op && !item.undone;
              const showUndo = canUndo && !seenOps.has(op);
              if (showUndo) seenOps.add(op);
              const showRestore =
                item.action === 'trash' && !!item.deleted_at && !item.undone && !item.available;
              const showLocate = item.available;
              const undoBusy = !!op && busyKey === `undo:${op}`;
              return (
                <li
                  key={item.id}
                  className="fh-row"
                  data-history-item={item.id}
                  data-action={item.action}
                  data-undone={item.undone || undefined}
                >
                  <span className="fh-icon" aria-hidden="true">
                    <ActionIcon size={15} />
                  </span>
                  <div className="fh-main">
                    <div className="fh-title">
                      <span className="fh-name">{name}</span>
                      {count > 1 && (
                        <span className="fh-badge" data-tone="info">
                          {en ? `${count} in batch` : `本批 ${count} 项`}
                        </span>
                      )}
                      {item.undone && (
                        <span className="fh-badge" data-tone="undone">
                          {en ? 'Undone' : '已撤销'}
                        </span>
                      )}
                      {!item.available && item.action !== 'trash' && !item.undone && (
                        <span className="fh-badge" data-tone="warn">
                          {en ? 'Unavailable' : '当前不可用'}
                        </span>
                      )}
                    </div>
                    <div className="fh-meta">
                      <span className="fh-action">{actionLabel(item, en)}</span>
                      {beforeName && <span>{en ? `was ${beforeName}` : `原名 ${beforeName}`}</span>}
                      {locationText && <span>{locationText}</span>}
                      <time dateTime={item.occurred_at}>
                        {formatDateTime(locale, item.occurred_at)}
                      </time>
                    </div>
                  </div>
                  <div className="fh-actions">
                    {showLocate && (
                      <button
                        type="button"
                        className="fh-btn fh-btn-locate"
                        data-history-locate={item.node_id}
                        disabled={!!busyKey}
                        onClick={() => void runLocate(item)}
                      >
                        <LocateFixed size={13} aria-hidden="true" />
                        {busyKey === `locate:${item.id}`
                          ? en
                            ? 'Locating…'
                            : '定位中…'
                          : en
                            ? 'Locate'
                            : '定位'}
                      </button>
                    )}
                    {showRestore && (
                      <button
                        type="button"
                        className="fh-btn fh-btn-restore"
                        data-history-restore={item.node_id}
                        disabled={!!busyKey}
                        onClick={() => void runRestore(item)}
                      >
                        <RotateCcw size={13} aria-hidden="true" />
                        {busyKey === `restore:${item.id}`
                          ? en
                            ? 'Restoring…'
                            : '还原中…'
                          : en
                            ? 'Restore'
                            : '还原'}
                      </button>
                    )}
                    {showUndo && confirmOp !== op && (
                      <button
                        type="button"
                        className="fh-btn fh-btn-undo"
                        data-history-undo={op}
                        disabled={!!busyKey}
                        onClick={() => {
                          if (count > 1) setConfirmOp(op);
                          else void runUndo(item);
                        }}
                      >
                        <Undo2 size={13} aria-hidden="true" />
                        {undoBusy
                          ? en
                            ? 'Undoing…'
                            : '撤销中…'
                          : count > 1
                            ? en
                              ? `Undo all (${count})`
                              : `撤销整批 ${count} 项`
                            : en
                              ? 'Undo'
                              : '撤销'}
                      </button>
                    )}
                  </div>
                  {confirmOp === op && showUndo && (
                    <div
                      className="fh-confirm"
                      role="group"
                      aria-label={en ? 'Confirm batch undo' : '确认整批撤销'}
                    >
                      <span>{en ? 'Entire batch' : '整批操作'}</span>
                      <button
                        type="button"
                        className="fh-btn fh-btn-danger"
                        data-history-confirm
                        disabled={!!busyKey}
                        onClick={() => void runUndo(item)}
                      >
                        {undoBusy
                          ? en
                            ? 'Undoing…'
                            : '撤销中…'
                          : en
                            ? `Undo ${count} items`
                            : `确认撤销 ${count} 项`}
                      </button>
                      <button
                        type="button"
                        className="fh-btn fh-btn-plain"
                        disabled={!!busyKey}
                        onClick={() => setConfirmOp(null)}
                      >
                        {en ? 'Cancel' : '取消'}
                      </button>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}

        {!dateInvalid && current && !current.error && rows.length > 0 && (
          <Pagination
            page={view.page + 1}
            pages={pages}
            total={meta?.total}
            onChange={changePage}
            disabled={loading || !!busyKey}
          />
        )}
      </div>
    </Popup>
  );
}
