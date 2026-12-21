import { useEffect, useRef, useState, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import {
  AlertTriangle,
  Archive,
  ChevronDown,
  Copy,
  File,
  FileCode2,
  FileSpreadsheet,
  FileText,
  Film,
  FolderOpen,
  HardDrive,
  History,
  Image as ImageIcon,
  Info,
  LocateFixed,
  Music,
  RefreshCw,
  Search,
  Trash2,
  X,
  type LucideIcon,
} from 'lucide-react';
import { api, ApiError, requestData } from '../lib/api';
import { formatDateTime, type Locale } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import { Notice, Popup } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import './space-report.css';
import { isNonChineseLocale } from '../lib/appearance';

interface SpaceTypeUsage {
  file_type: string;
  count: number;
  bytes: string;
}

interface SpaceSummary {
  active_bytes: string;
  trash_bytes: string;
  history_bytes: string;
  reserved_bytes: string;
  quota_used_bytes: string;
  quota_limit_bytes: string;
  duplicate_bytes: string;
  duplicate_groups: number;
  types: SpaceTypeUsage[];
}

interface SpaceItem {
  id: string;
  display_name: string;
  parent_id: string;
  parent_name: string;
  version: number;
  etag: string;
  file_type: string;
  size_bytes: string;
  updated_at: string;
  history_bytes: string;
  duplicate_count: number;
  duplicate_key?: string;
  kept_name?: string;
}

interface SpaceReportData {
  summary: SpaceSummary;
  items: SpaceItem[];
  total: number;
  page: number;
  pages: number;
}

type View = 'large' | 'duplicates' | 'versions';

const VIEWS: View[] = ['large', 'duplicates', 'versions'];
const PAGE_SIZE = 10;

const VIEW_ICONS: Record<View, LucideIcon> = {
  large: HardDrive,
  duplicates: Copy,
  versions: History,
};

const VIEW_LABELS: Record<View, { zh: string; en: string }> = {
  large: { zh: '大文件', en: 'Large files' },
  duplicates: { zh: '重复文件', en: 'Duplicates' },
  versions: { zh: '历史版本', en: 'Version history' },
};

const TYPE_ICONS: Record<string, LucideIcon> = {
  folder: FolderOpen,
  image: ImageIcon,
  pdf: FileText,
  doc: FileSpreadsheet,
  code: FileCode2,
  video: Film,
  archive: Archive,
  audio: Music,
  file: File,
};

const TYPE_LABELS: Record<string, { zh: string; en: string }> = {
  folder: { zh: '文件夹', en: 'Folders' },
  image: { zh: '图片', en: 'Images' },
  pdf: { zh: 'PDF 文档', en: 'PDF' },
  doc: { zh: '文档及其他', en: 'Documents & other' },
  code: { zh: '代码与配置', en: 'Code' },
  video: { zh: '影音媒体', en: 'Media' },
  archive: { zh: '压缩包与镜像', en: 'Archives' },
  audio: { zh: '音频', en: 'Audio' },
  other: { zh: '其他', en: 'Other' },
  file: { zh: '文件', en: 'Files' },
};

const SIZE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB', 'EB'];
const NUMBER_FMT_MAP = new Map<Locale, Intl.NumberFormat>();
const SIZE_FMT_MAP = new Map<Locale, Intl.NumberFormat>();
const PCT_FMT_MAP = new Map<Locale, Intl.NumberFormat>();
function numFmt(locale: Locale) {
  let f = NUMBER_FMT_MAP.get(locale);
  if (!f) {
    f = new Intl.NumberFormat(locale);
    NUMBER_FMT_MAP.set(locale, f);
  }
  return f;
}
function sizeFmt(locale: Locale) {
  let f = SIZE_FMT_MAP.get(locale);
  if (!f) {
    f = new Intl.NumberFormat(locale, { maximumFractionDigits: 2 });
    SIZE_FMT_MAP.set(locale, f);
  }
  return f;
}
function pctFmt(locale: Locale) {
  let f = PCT_FMT_MAP.get(locale);
  if (!f) {
    f = new Intl.NumberFormat(locale, { maximumFractionDigits: 1 });
    PCT_FMT_MAP.set(locale, f);
  }
  return f;
}
const PCT_FMT = new Proxy({} as Record<Locale, Intl.NumberFormat>, {
  get: (_t, prop) => pctFmt(prop as Locale),
});

function toBytes(raw: string | number | undefined | null): number {
  const value = Number(raw);
  return Number.isFinite(value) && value > 0 ? value : 0;
}

function formatSize(raw: string | number | undefined | null, locale: Locale): string {
  let value = toBytes(raw);
  let unit = 0;
  while (value >= 1000 && unit < SIZE_UNITS.length - 1) {
    value /= 1000;
    unit += 1;
  }
  return `${sizeFmt(locale).format(value)} ${SIZE_UNITS[unit]}`;
}

function countText(count: number, locale: Locale, en: boolean): string {
  const n = Number.isFinite(count) && count > 0 ? Math.trunc(count) : 0;
  const formatted = numFmt(locale).format(n);
  if (!en) return `${formatted} 个`;
  return `${formatted} ${n === 1 ? 'file' : 'files'}`;
}

function typeLabel(type: string, en: boolean): string {
  const label = TYPE_LABELS[type];
  if (label) return en ? label.en : label.zh;
  return type || (en ? 'Other' : '其他');
}

function parentLabel(parentName: string, en: boolean): string {
  const name = parentName?.trim();
  if (!name || name === '/') return en ? 'Root' : '根目录';
  return name;
}

function requestKeyOf(view: View, page: number, query: string, tick: number): string {
  return [view, page, query, tick].join('\u0000');
}

// duplicate_key points at the kept node of a duplicate group. Missing keys in
// the duplicates view also stay protected so a group can never lose every copy.
function isKeptCopy(item: SpaceItem, view: View): boolean {
  if (item.duplicate_key) return item.duplicate_key === item.id;
  return view === 'duplicates' && item.duplicate_count > 1;
}

interface ResultState {
  key: string;
  data?: SpaceReportData;
  error?: unknown;
}

export default function SpaceReport() {
  const {
    state: { locale },
    closeModal,
    goNav,
    patch,
    toast,
    refreshAfterTrash,
    refreshFiles,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [showBreakdown, setShowBreakdown] = useState(false);
  const [view, setView] = useState<View>('large');
  const [query, setQuery] = useState('');
  const [appliedQuery, setAppliedQuery] = useState('');
  const [page, setPage] = useState(1);
  const [tick, setTick] = useState(0);
  const [summary, setSummary] = useState<SpaceSummary | null>(null);
  const [result, setResult] = useState<ResultState>();
  const [selected, setSelected] = useState<Map<string, SpaceItem>>(() => new Map());
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [trashError, setTrashError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const appliedRef = useRef('');
  const alive = useRef(true);
  const searchRef = useRef<HTMLInputElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);

  const requestKey = requestKeyOf(view, page, appliedQuery, tick);
  const current = result?.key === requestKey ? result : undefined;
  const loading = !current;
  const rows = current?.data?.items ?? [];
  const total = current?.data?.total ?? 0;
  const pages = Math.max(1, current?.data?.pages ?? 1);
  const filtered = appliedQuery.length > 0;
  const anyBusy = busy || busyKey !== null;
  const selectedList = Array.from(selected.values());
  const selectedBytes = selectedList.reduce((sum, item) => sum + toBytes(item.size_bytes), 0);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      const next = query.trim();
      if (next === appliedRef.current) return;
      appliedRef.current = next;
      setAppliedQuery(next);
      setPage(1);
      setConfirmOpen(false);
    }, 240);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    const controller = new AbortController();
    const key = requestKeyOf(view, page, appliedQuery, tick);
    async function load() {
      try {
        const params = new URLSearchParams({
          view,
          page: String(page),
          limit: String(PAGE_SIZE),
        });
        if (appliedQuery) params.set('q', appliedQuery);
        const data = await requestData<SpaceReportData>(
          `/api/v1/auth/me/space-report?${params.toString()}`,
          { signal: controller.signal },
        );
        if (controller.signal.aborted) return;
        const safePages = Math.max(1, Number(data.pages) || 1);
        const safePage = Math.min(Math.max(1, Number(data.page) || page), safePages);
        if (safePage !== page) {
          setResult(undefined);
          setPage(safePage);
          return;
        }
        setSummary(data.summary);
        setResult({ key, data });
      } catch (err) {
        if (controller.signal.aborted) return;
        setResult({ key, error: err });
      }
    }
    void load();
    return () => controller.abort();
  }, [view, page, appliedQuery, tick]);

  useEffect(() => {
    if (!confirmOpen) return;
    cancelRef.current?.focus();
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (!busy) setConfirmOpen(false);
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [confirmOpen, busy]);

  function applyNow(raw: string) {
    const next = raw.trim();
    if (next === appliedRef.current) return;
    appliedRef.current = next;
    setAppliedQuery(next);
    setPage(1);
    setConfirmOpen(false);
  }

  function submitSearch(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    applyNow(query);
  }

  function clearSearch() {
    setQuery('');
    const hadFilter = appliedRef.current !== '';
    appliedRef.current = '';
    if (hadFilter) {
      setAppliedQuery('');
      setPage(1);
      setConfirmOpen(false);
    }
    searchRef.current?.focus();
  }

  function changeView(next: View) {
    if (next === view) return;
    setView(next);
    setQuery('');
    appliedRef.current = '';
    setAppliedQuery('');
    setPage(1);
    setSelected(new Map());
    setExpanded(new Set());
    setConfirmOpen(false);
    setTrashError(null);
  }

  function changePage(next: number) {
    if (next === page || next < 1 || next > pages) return;
    setConfirmOpen(false);
    setPage(next);
  }

  function toggleItem(item: SpaceItem, checked: boolean) {
    if (isKeptCopy(item, view)) return;
    setSelected((prev) => {
      const next = new Map(prev);
      if (checked) next.set(item.id, item);
      else next.delete(item.id);
      return next;
    });
  }

  function toggleExpanded(id: string) {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  async function locate(item: SpaceItem) {
    if (anyBusy) return;
    setBusyKey(`locate:${item.id}`);
    try {
      const detail = await api.files.get(item.id);
      if (!alive.current) return;
      const node = detail?.node;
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

  async function confirmTrash() {
    if (busy || selected.size === 0) return;
    const candidates = Array.from(selected.values()).filter(
      (item) => !(item.duplicate_key && item.duplicate_key === item.id),
    );
    if (candidates.length === 0) return;
    setBusy(true);
    setTrashError(null);
    const moved: string[] = [];
    const gone: string[] = [];
    const failed: { item: SpaceItem; error: unknown }[] = [];
    try {
      for (const item of candidates) {
        try {
          await api.files.trash(item.id, { version: item.version, keepId: item.duplicate_key });
          moved.push(item.id);
        } catch (err) {
          if (
            err instanceof ApiError &&
            (err.status === 404 || err.status === 410 || err.code === 'RESOURCE_NOT_FOUND')
          ) {
            gone.push(item.id);
          } else {
            failed.push({ item, error: err });
          }
        }
      }
      const removed = [...moved, ...gone];
      if (removed.length > 0 && alive.current) {
        setSelected((prev) => {
          const next = new Map(prev);
          removed.forEach((id) => next.delete(id));
          return next;
        });
        try {
          await refreshAfterTrash();
        } catch {
          // The report still refreshes from the server below.
        }
        if (alive.current) setTick((value) => value + 1);
      }
      if (!alive.current) return;
      if (failed.length === 0) {
        setConfirmOpen(false);
        if (moved.length > 0) {
          toast(
            en
              ? `Moved ${moved.length} ${moved.length === 1 ? 'item' : 'items'} to trash`
              : `已将 ${moved.length} 项移入回收站`,
            'success',
          );
        } else if (gone.length > 0) {
          toast(en ? 'Items are no longer available' : '文件已不存在', 'error');
        }
        return;
      }
      const reason = formatError(locale, failed[0].error);
      if (moved.length > 0) {
        setConfirmOpen(false);
        toast(
          en
            ? `Moved ${moved.length}, ${failed.length} failed: ${reason}`
            : `已移入 ${moved.length} 项，${failed.length} 项失败：${reason}`,
          'error',
        );
      } else {
        setTrashError(failed[0].error);
      }
    } finally {
      if (alive.current) setBusy(false);
    }
  }

  const title = en ? 'Storage analysis & cleanup' : '空间分析与整理';
  const currentError = current?.error ? formatError(locale, current.error) : '';

  if (!summary) {
    return (
      <Popup title={title}>
        <div data-space-report className="mp-space-report" data-view={view}>
          {currentError ? (
            <div className="sr-state sr-boot" data-space-error>
              <Notice error={currentError} />
              <button
                type="button"
                className="sr-btn sr-btn-plain"
                data-space-retry
                disabled={loading}
                onClick={() => setTick((value) => value + 1)}
              >
                {en ? 'Retry' : '重试'}
              </button>
            </div>
          ) : (
            <Spinner
              label={en ? 'Loading storage report' : '正在加载空间分析'}
              className="sr-boot"
            />
          )}
        </div>
      </Popup>
    );
  }

  const activeBytes = toBytes(summary.active_bytes);
  const trashBytes = toBytes(summary.trash_bytes);
  const historyBytes = toBytes(summary.history_bytes);
  const reservedBytes = toBytes(summary.reserved_bytes);
  const usedBytes = toBytes(summary.quota_used_bytes);
  const limitBytes = toBytes(summary.quota_limit_bytes);
  const duplicateBytes = toBytes(summary.duplicate_bytes);
  const duplicateGroups = Math.max(0, Math.trunc(Number(summary.duplicate_groups) || 0));
  const types = Array.isArray(summary.types) ? summary.types : [];
  const maxTypeBytes = Math.max(1, ...types.map((type) => toBytes(type.bytes)));
  const segments = [
    { key: 'active', label: en ? 'Current files' : '当前文件', bytes: activeBytes },
    { key: 'trash', label: en ? 'Trash' : '回收站', bytes: trashBytes },
    { key: 'history', label: en ? 'History' : '历史版本', bytes: historyBytes },
    { key: 'reserved', label: en ? 'Reserved' : '上传预留', bytes: reservedBytes },
  ];
  const partsTotal = segments.reduce((sum, segment) => sum + segment.bytes, 0);
  const scale = Math.max(limitBytes, usedBytes, partsTotal, 1);
  const remainingBytes =
    limitBytes > 0 ? Math.max(0, limitBytes - Math.max(usedBytes, partsTotal)) : 0;
  const overQuota = limitBytes > 0 && (usedBytes > limitBytes || partsTotal > limitBytes);
  const overAmount = Math.max(0, Math.max(usedBytes, partsTotal) - limitBytes);
  const percent = limitBytes > 0 ? (usedBytes / limitBytes) * 100 : 0;
  const percentLabel =
    percent > 0 && percent < 0.1 ? '<0.1%' : `${PCT_FMT[locale].format(percent)}%`;
  const barLabel = en
    ? `Storage composition: ${segments.map((s) => `${s.label} ${formatSize(s.bytes, locale)}`).join(', ')}${
        limitBytes > 0
          ? `, remaining ${formatSize(remainingBytes, locale)} of ${formatSize(limitBytes, locale)}`
          : ''
      }`
    : `容量组成：${segments.map((s) => `${s.label} ${formatSize(s.bytes, locale)}`).join('，')}${
        limitBytes > 0
          ? `，剩余 ${formatSize(remainingBytes, locale)}，配额 ${formatSize(limitBytes, locale)}`
          : ''
      }`;
  const itemsById = new Map(rows.map((item) => [item.id, item]));
  const viewLabel = en ? VIEW_LABELS[view].en : VIEW_LABELS[view].zh;
  const EmptyIcon = filtered ? Search : VIEW_ICONS[view];
  const emptyText = filtered
    ? en
      ? 'No matching files'
      : '没有符合条件的文件'
    : view === 'large'
      ? en
        ? 'No files to analyze yet'
        : '暂无可分析的文件'
      : view === 'duplicates'
        ? en
          ? 'No duplicate files found'
          : '没有发现重复文件'
        : en
          ? 'No files with version history'
          : '暂无带历史版本的文件';
  const searchPlaceholder =
    view === 'large'
      ? en
        ? 'Search file names'
        : '搜索文件名'
      : view === 'duplicates'
        ? en
          ? 'Search duplicate file names'
          : '搜索重复文件名'
        : en
          ? 'Search files with history'
          : '搜索有历史版本的文件';

  return (
    <Popup title={title}>
      <div data-space-report className="mp-space-report" data-view={view}>
        <button
          type="button"
          className="sr-fold"
          aria-expanded={showBreakdown}
          aria-controls="space-overview"
          onClick={() => setShowBreakdown((v) => !v)}
        >
          <HardDrive size={16} />
          <span>{en ? 'Usage' : '容量组成'}</span>
          <strong>
            {formatSize(usedBytes, locale)}
            {limitBytes > 0 && ' / ' + formatSize(limitBytes, locale)}
          </strong>
          <ChevronDown size={16} />
        </button>
        <div id="space-overview" className="sr-overview">
          <section
            className="sr-card sr-capacity"
            aria-label={en ? 'Storage breakdown' : '容量组成'}
          >
            <div className="sr-card-head">
              <h3 className="sr-card-title">{en ? 'Storage breakdown' : '容量组成'}</h3>
              <div className="sr-card-aside">
                {limitBytes > 0 && (
                  <span className="sr-cap-pct" data-over={overQuota || undefined}>
                    {percentLabel}
                  </span>
                )}
                <button
                  type="button"
                  className="sr-trash-link"
                  data-space-trash-link
                  onClick={() => {
                    closeModal();
                    goNav('trash');
                  }}
                >
                  <Trash2 size={13} aria-hidden="true" />
                  {en ? 'Trash' : '回收站'}
                </button>
              </div>
            </div>
            <div className="sr-used-row">
              <span className="sr-used-label">{en ? 'Used / quota' : '已用 / 配额'}</span>
              <strong className="sr-used-value">
                {formatSize(usedBytes, locale)}
                <span className="sr-used-sep" aria-hidden="true">
                  {' '}
                  /{' '}
                </span>
                <span className="sr-used-limit">
                  {limitBytes > 0 ? formatSize(limitBytes, locale) : en ? 'No limit' : '无配额上限'}
                </span>
              </strong>
              {limitBytes === 0 && (
                <span className="sr-used-label" data-space-remaining={0}>
                  {en ? 'No quota limit' : '未设置配额上限'}
                </span>
              )}
              {overQuota && (
                <span className="sr-over-note" data-space-over="true">
                  {en
                    ? `Over quota by ${formatSize(overAmount, locale)}`
                    : `已超出配额 ${formatSize(overAmount, locale)}`}
                </span>
              )}
            </div>
            <div className="sr-bar" role="img" aria-label={barLabel}>
              {segments.map((segment) =>
                segment.bytes > 0 ? (
                  <span
                    key={segment.key}
                    className="sr-seg"
                    data-segment={segment.key}
                    style={{ width: `${(segment.bytes / scale) * 100}%` }}
                  />
                ) : null,
              )}
            </div>
            <ul className="sr-legend">
              {segments.map((segment) => (
                <li key={segment.key} data-space-legend={segment.key}>
                  <span className={`sr-swatch sr-swatch-${segment.key}`} aria-hidden="true" />
                  <span>{segment.label}</span>
                  <strong>{formatSize(segment.bytes, locale)}</strong>
                </li>
              ))}
              {limitBytes > 0 && (
                <li data-space-legend="remaining">
                  <span className="sr-swatch sr-swatch-remaining" aria-hidden="true" />
                  <span>{en ? 'Remaining' : '剩余'}</span>
                  <strong>{formatSize(remainingBytes, locale)}</strong>
                </li>
              )}
            </ul>
            <div className="sr-cap-notes">
              <p data-space-duplicate-note>
                <Copy size={12} aria-hidden="true" />
                <span>
                  {duplicateGroups > 0
                    ? en
                      ? `Duplicate copies take ${formatSize(duplicateBytes, locale)} extra across ${duplicateGroups} ${duplicateGroups === 1 ? 'group' : 'groups'}`
                      : `重复文件额外占用 ${formatSize(duplicateBytes, locale)}，共 ${duplicateGroups} 组`
                    : en
                      ? 'No duplicate files'
                      : '未发现重复文件'}
                </span>
              </p>
              <p>
                <Info size={12} aria-hidden="true" />
                <span>
                  {en
                    ? 'Moving items to trash does not free quota until the trash is emptied.'
                    : '移入回收站不会直接释放配额，清空回收站后才会释放。'}
                </span>
              </p>
            </div>
          </section>

          <section
            className="sr-card sr-types-card"
            aria-label={en ? 'File types' : '文件类型分布'}
          >
            <div className="sr-card-head">
              <h3 className="sr-card-title">{en ? 'File types' : '文件类型分布'}</h3>
            </div>
            {types.length === 0 ? (
              <p className="sr-types-empty">{en ? 'No file type data' : '暂无文件类型数据'}</p>
            ) : (
              <ul className="sr-types">
                {types.map((type) => {
                  const bytes = toBytes(type.bytes);
                  const label = typeLabel(type.file_type, en);
                  return (
                    <li
                      key={type.file_type || 'other'}
                      className="sr-type"
                      data-space-type={type.file_type}
                      data-bytes={type.bytes}
                    >
                      <span className="sr-type-name">{label}</span>
                      <span className="sr-type-track" aria-hidden="true">
                        <span
                          style={{ width: `${bytes > 0 ? (bytes / maxTypeBytes) * 100 : 0}%` }}
                        />
                      </span>
                      <span className="sr-type-count">{countText(type.count, locale, en)}</span>
                      <strong className="sr-type-bytes">{formatSize(type.bytes, locale)}</strong>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        </div>

        <div className="sr-tools">
          <div className="sr-tabs" role="tablist" aria-label={en ? 'Analysis views' : '分析视图'}>
            {VIEWS.map((value) => {
              const ViewIcon = VIEW_ICONS[value];
              return (
                <button
                  key={value}
                  type="button"
                  role="tab"
                  id={`sr-tab-${value}`}
                  className="sr-tab"
                  data-space-view={value}
                  aria-selected={view === value}
                  aria-controls="space-report-panel"
                  onClick={() => changeView(value)}
                >
                  <ViewIcon size={14} aria-hidden="true" />
                  <span>{en ? VIEW_LABELS[value].en : VIEW_LABELS[value].zh}</span>
                </button>
              );
            })}
          </div>
          <form className="sr-search" role="search" onSubmit={submitSearch}>
            <Search size={15} aria-hidden="true" />
            <input
              ref={searchRef}
              data-space-search
              type="search"
              className="sr-search-input"
              aria-label={en ? 'Search analyzed files' : '搜索空间分析中的文件'}
              placeholder={searchPlaceholder}
              autoComplete="off"
              spellCheck={false}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
            {query.length > 0 && (
              <button
                type="button"
                className="sr-search-clear"
                data-space-clear-search
                aria-label={en ? 'Clear search' : '清空搜索'}
                title={en ? 'Clear search' : '清空搜索'}
                onClick={clearSearch}
              >
                <X size={14} aria-hidden="true" />
              </button>
            )}
          </form>
          <button
            type="button"
            className="sr-refresh"
            data-space-refresh
            aria-label={en ? 'Refresh report' : '刷新分析'}
            title={en ? 'Refresh report' : '刷新分析'}
            disabled={loading || anyBusy}
            onClick={() => setTick((value) => value + 1)}
          >
            <RefreshCw size={15} aria-hidden="true" className={loading ? 'sr-spin' : undefined} />
          </button>
        </div>

        {selectedList.length > 0 && (
          <div className="sr-selection" data-space-selection>
            <span className="sr-selection-text">
              {en ? `${selectedList.length} selected` : `已选 ${selectedList.length} 项`}
              <span className="sr-selection-bytes">{formatSize(selectedBytes, locale)}</span>
            </span>
            <div className="sr-selection-actions">
              <button
                type="button"
                className="sr-btn sr-btn-plain"
                disabled={anyBusy}
                onClick={() => setSelected(new Map())}
              >
                {en ? 'Clear selection' : '取消选择'}
              </button>
              <button
                type="button"
                className="sr-btn sr-btn-danger"
                data-space-trash
                disabled={anyBusy}
                onClick={() => {
                  setTrashError(null);
                  setConfirmOpen(true);
                }}
              >
                <Trash2 size={13} aria-hidden="true" />
                {en ? 'Move to trash' : '移至回收站'}
              </button>
            </div>
          </div>
        )}

        <div
          className="sr-panel"
          id="space-report-panel"
          role="tabpanel"
          aria-labelledby={`sr-tab-${view}`}
          aria-busy={loading}
        >
          {currentError && current ? (
            <div className="sr-state" data-space-error>
              <Notice error={currentError} />
              <button
                type="button"
                className="sr-btn sr-btn-plain"
                data-space-retry
                disabled={loading}
                onClick={() => setTick((value) => value + 1)}
              >
                {en ? 'Retry' : '重试'}
              </button>
            </div>
          ) : !current?.data ? (
            <Spinner label={en ? 'Loading files' : '正在加载文件'} />
          ) : rows.length === 0 ? (
            <div className="sr-state sr-empty" data-space-empty>
              <EmptyIcon size={22} aria-hidden="true" />
              <p>{emptyText}</p>
              {filtered && (
                <button type="button" className="sr-btn sr-btn-plain" onClick={clearSearch}>
                  {en ? 'Clear search' : '清除搜索'}
                </button>
              )}
            </div>
          ) : (
            <ul
              key={requestKey}
              className="sr-list"
              data-space-list
              aria-label={en ? `${viewLabel} list` : `${viewLabel}列表`}
              aria-busy={loading}
            >
              {rows.map((item) => {
                const kept = isKeptCopy(item, view);
                const checked = selected.has(item.id);
                const isExpanded = expanded.has(item.id);
                const TypeIcon = TYPE_ICONS[item.file_type] ?? File;
                const name = item.display_name || (en ? 'Untitled' : '未命名');
                const keepTarget = item.duplicate_key
                  ? itemsById.get(item.duplicate_key)
                  : undefined;
                const detailId = `sr-detail-${item.id}`;
                const keepText = item.duplicate_key
                  ? keepTarget?.display_name || item.kept_name || (en ? 'Unavailable' : '不可用')
                  : '';
                return (
                  <li
                    key={item.id}
                    className="sr-row"
                    data-space-item={item.id}
                    data-file-type={item.file_type}
                    data-size-bytes={item.size_bytes}
                    data-duplicate-key={item.duplicate_key || undefined}
                    data-space-keep={kept ? 'true' : undefined}
                    data-selected={checked ? 'true' : undefined}
                  >
                    <label
                      className="sr-check-cell"
                      title={
                        kept
                          ? en
                            ? 'Kept copy cannot be moved to trash'
                            : '保留文件不可移入回收站'
                          : undefined
                      }
                    >
                      <input
                        type="checkbox"
                        className="sr-check"
                        data-space-select={item.id}
                        checked={checked}
                        disabled={kept}
                        aria-label={
                          kept
                            ? en
                              ? `${name} is kept`
                              : `${name} 为保留文件`
                            : en
                              ? `${checked ? 'Deselect' : 'Select'} ${name}`
                              : `${checked ? '取消选择' : '选择'} ${name}`
                        }
                        onChange={(event) => toggleItem(item, event.target.checked)}
                      />
                    </label>
                    <span className="sr-type-icon" data-type={item.file_type} aria-hidden="true">
                      <TypeIcon size={15} />
                    </span>
                    <div className="sr-item-main">
                      <div className="sr-item-title">
                        <span className="sr-name">{name}</span>
                        {view === 'duplicates' && (
                          <>
                            <span className="sr-badge" data-tone="copy">
                              {en
                                ? `${item.duplicate_count} ${item.duplicate_count === 1 ? 'copy' : 'copies'}`
                                : `共 ${item.duplicate_count} 份`}
                            </span>
                            <span className="sr-badge" data-tone={kept ? 'keep' : 'warn'}>
                              {kept ? (en ? 'Keep' : '保留') : en ? 'Copy' : '副本'}
                            </span>
                          </>
                        )}
                        {view === 'versions' && (
                          <span className="sr-badge" data-tone="info">
                            v{item.version}
                          </span>
                        )}
                      </div>
                      <div className="sr-item-meta">
                        <span className="sr-size" title={`${toBytes(item.size_bytes)} B`}>
                          {formatSize(item.size_bytes, locale)}
                        </span>
                        {view === 'versions' && (
                          <span className="sr-history-size">
                            {en ? 'History' : '历史版本'} {formatSize(item.history_bytes, locale)}
                          </span>
                        )}
                        <span className="sr-parent" title={parentLabel(item.parent_name, en)}>
                          <FolderOpen size={12} aria-hidden="true" />
                          {parentLabel(item.parent_name, en)}
                        </span>
                        <time dateTime={item.updated_at || undefined}>
                          {formatDateTime(locale, item.updated_at)}
                        </time>
                      </div>
                    </div>
                    <div className="sr-item-actions">
                      <button
                        type="button"
                        className="sr-btn sr-btn-locate"
                        data-space-locate={item.id}
                        disabled={anyBusy}
                        onClick={() => void locate(item)}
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
                      <button
                        type="button"
                        className="sr-btn sr-btn-plain"
                        data-space-detail-toggle={item.id}
                        aria-expanded={isExpanded}
                        aria-controls={detailId}
                        onClick={() => toggleExpanded(item.id)}
                      >
                        <ChevronDown
                          size={13}
                          aria-hidden="true"
                          className={isExpanded ? 'sr-chevron-open' : undefined}
                        />
                        {isExpanded ? (en ? 'Hide' : '收起') : en ? 'Details' : '详情'}
                      </button>
                    </div>
                    {isExpanded && (
                      <dl className="sr-detail" id={detailId} data-space-detail={item.id}>
                        <div>
                          <dt>{en ? 'File type' : '文件类型'}</dt>
                          <dd>{typeLabel(item.file_type, en)}</dd>
                        </div>
                        <div>
                          <dt>{en ? 'Location' : '所在位置'}</dt>
                          <dd>{parentLabel(item.parent_name, en)}</dd>
                        </div>
                        <div>
                          <dt>{en ? 'Version' : '当前版本'}</dt>
                          <dd>v{item.version}</dd>
                        </div>
                        <div>
                          <dt>{en ? 'Size' : '当前大小'}</dt>
                          <dd>
                            {formatSize(item.size_bytes, locale)}
                            <span className="sr-detail-raw"> ({toBytes(item.size_bytes)} B)</span>
                          </dd>
                        </div>
                        <div>
                          <dt>ETag</dt>
                          <dd className="sr-mono">{item.etag || '—'}</dd>
                        </div>
                        <div>
                          <dt>{en ? 'Updated' : '更新时间'}</dt>
                          <dd>
                            <time dateTime={item.updated_at || undefined}>
                              {formatDateTime(locale, item.updated_at)}
                            </time>
                          </dd>
                        </div>
                        {(view === 'versions' || toBytes(item.history_bytes) > 0) && (
                          <div>
                            <dt>{en ? 'History size' : '历史版本占用'}</dt>
                            <dd>{formatSize(item.history_bytes, locale)}</dd>
                          </div>
                        )}
                        {(view === 'duplicates' || item.duplicate_count > 1) && (
                          <div>
                            <dt>{en ? 'Copies' : '重复份数'}</dt>
                            <dd>
                              {en
                                ? `${item.duplicate_count} including this file`
                                : `共 ${item.duplicate_count} 份（含本文件）`}
                            </dd>
                          </div>
                        )}
                        {item.duplicate_key && (
                          <div className="sr-detail-wide">
                            <dt>{en ? 'Kept copy' : '保留项'}</dt>
                            <dd>{keepText}</dd>
                          </div>
                        )}
                      </dl>
                    )}
                  </li>
                );
              })}
            </ul>
          )}

          {current?.data && rows.length > 0 && (
            <Pagination
              page={page}
              pages={pages}
              total={total}
              onChange={changePage}
              disabled={loading || anyBusy}
            />
          )}
        </div>
      </div>

      {confirmOpen &&
        selectedList.length > 0 &&
        createPortal(
          <div
            className="sr-confirm-backdrop"
            onMouseDown={(event) => {
              if (event.target === event.currentTarget && !busy) setConfirmOpen(false);
            }}
          >
            <div
              className="sr-confirm"
              role="alertdialog"
              aria-modal="true"
              aria-labelledby="space-trash-title"
              aria-describedby="space-trash-desc"
              data-space-confirm
            >
              <div className="sr-confirm-head">
                <span className="sr-confirm-icon" aria-hidden="true">
                  <AlertTriangle size={17} />
                </span>
                <h3 id="space-trash-title">{en ? 'Move to trash?' : '移入回收站？'}</h3>
              </div>
              <p id="space-trash-desc" className="sr-confirm-desc">
                {en
                  ? `${selectedList.length} ${selectedList.length === 1 ? 'item' : 'items'} selected, current size ${formatSize(selectedBytes, locale)}.`
                  : `已选 ${selectedList.length} 项，当前版本共 ${formatSize(selectedBytes, locale)}。`}
              </p>
              <ul className="sr-confirm-list">
                {selectedList.slice(0, 4).map((item) => (
                  <li key={item.id}>
                    <span>{item.display_name || (en ? 'Untitled' : '未命名')}</span>
                    <span>{formatSize(item.size_bytes, locale)}</span>
                  </li>
                ))}
                {selectedList.length > 4 && (
                  <li className="sr-confirm-more">
                    {en
                      ? `and ${selectedList.length - 4} more`
                      : `以及另外 ${selectedList.length - 4} 项`}
                  </li>
                )}
              </ul>
              {view === 'duplicates' && (
                <p className="sr-confirm-note" data-space-keep-note>
                  <Info size={13} aria-hidden="true" />
                  <span>
                    {en
                      ? 'At least one copy of each duplicate group is kept. Kept copies cannot be selected.'
                      : '重复文件每组至少保留 1 份，标记为保留的文件不会被勾选。'}
                  </span>
                </p>
              )}
              <p className="sr-confirm-note sr-confirm-warn" data-space-trash-note>
                <Info size={13} aria-hidden="true" />
                <span>
                  {en
                    ? 'Moving to trash does not free quota directly. Space is released after the trash is emptied.'
                    : '移入回收站不会直接释放空间，清空回收站后才会释放。'}
                </span>
              </p>
              {trashError !== null && (
                <div className="sr-confirm-error" role="alert">
                  {formatError(locale, trashError)}
                </div>
              )}
              <div className="sr-confirm-actions">
                <button
                  ref={cancelRef}
                  type="button"
                  className="sr-btn sr-btn-plain"
                  data-space-confirm-cancel
                  disabled={busy}
                  onClick={() => setConfirmOpen(false)}
                >
                  {en ? 'Cancel' : '取消'}
                </button>
                <button
                  type="button"
                  className="sr-btn sr-btn-danger"
                  data-space-confirm-ok
                  disabled={busy}
                  onClick={() => void confirmTrash()}
                >
                  <Trash2 size={13} aria-hidden="true" />
                  {busy
                    ? en
                      ? 'Moving…'
                      : '正在移入…'
                    : en
                      ? `Move to trash (${selectedList.length})`
                      : `确认移入回收站 (${selectedList.length})`}
                </button>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </Popup>
  );
}
