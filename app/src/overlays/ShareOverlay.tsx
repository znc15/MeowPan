import ShareActions, { can, type SharedNode } from '../features/ShareActions';
import ShareCheckout from '../features/ShareCheckout';
import ShareExpiry from '../features/ShareExpiry';
import ReportButton from '../features/ReportButton';
import ThemeButton from '../components/ui/ThemeButton';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from 'react';
import { Icon } from '../components/ui/Icon';
import { ApiError, api, SHARE_PAGE_SIZE, type AdminPage, type PublicShareDTO } from '../lib/api';
import { formatBytes, getFileMeta } from '../lib/format';
import type { Locale } from '../lib/i18n';
import { LanguageButton } from '../lib/i18n/AppearanceButtons';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import ShareDocument from './ShareDocument';
import { isNonChineseLocale } from '../lib/appearance';

const SaveShare = lazy(() => import('../features/SaveShare'));
const DropUpload = lazy(() => import('../features/DropUpload'));

function focusedPage() {
  const node_id = new URLSearchParams(window.location.search).get('node_id') || undefined;
  return { node_id, page: 1, limit: SHARE_PAGE_SIZE };
}
interface PreviewTarget {
  id?: string;
  name: string;
  fileType: PublicShareDTO['file_type'];
  mimeType?: string;
  mediaKind?: string;
}

type FolderPosition = { filter: string; page: number };
type FolderCrumb = { node: SharedNode; parent: FolderPosition };
type ReloadShare = (collectionPosition?: FolderPosition) => void;

interface LoadState {
  token: string;
  status: 'loading' | 'ready' | 'error';
  data: PublicShareDTO | null;
  error: unknown;
}

function extractShareToken(url?: string): string {
  if (!url) return '';
  try {
    const parsed = new URL(
      url,
      typeof window !== 'undefined' ? window.location.origin : 'http://localhost',
    );
    const match = parsed.pathname.match(/\/s\/([^/]+)/);
    return match ? decodeURIComponent(match[1]) : '';
  } catch {
    return '';
  }
}

function isExpired(iso?: string | null): boolean {
  if (!iso) return false;
  const time = Date.parse(iso);
  return !Number.isNaN(time) && time <= Date.now();
}

function describeShareError(err: unknown, locale: Locale): string {
  const en = isNonChineseLocale(locale);
  if (err instanceof ApiError) {
    if (err.status === 404 || err.code === 'RESOURCE_NOT_FOUND')
      return en ? 'This link is unavailable or has expired.' : '分享不存在、已过期或已被撤销';
    if (err.status === 403 || err.code === 'PERMISSION_DENIED')
      return en ? 'You no longer have access to this share.' : '该分享已失效或无权访问';
    if (err.status === 410)
      return en ? 'This link expired or was revoked.' : '该分享已过期或已被撤销';
  }
  return formatError(locale, err);
}

function fileSize(bytes?: string) {
  return bytes === '0' ? '0 B' : formatBytes(Number(bytes));
}

function typeLabel(type: PublicShareDTO['file_type'], en: boolean) {
  if (!en) return getFileMeta(type).label;
  return {
    folder: 'Folder',
    image: 'Image',
    pdf: 'PDF',
    doc: 'Document',
    code: 'Code / config',
    video: 'Media',
    archive: 'Archive',
  }[type];
}

function itemCount(count: number, en: boolean) {
  if (!en) return `${count} 项`;
  return count === 1 ? '1 item' : `${count} items`;
}

function CollectionLabel({ count }: { count?: number }) {
  const en = isNonChineseLocale(useApp().state.locale);
  return (
    <span
      id="share-collection-label"
      className="inline-flex items-center gap-1.5 text-[12px] font-semibold text-[var(--md-primary)]"
    >
      <Icon name="layers" className="h-4 w-4" />
      {en ? 'Shared collection' : '分享合集'}
      {count !== undefined && (
        <span
          id="share-collection-count"
          className="md-container rounded-full px-2 py-0.5 tabular-nums md-text"
        >
          {itemCount(count, en)}
        </span>
      )}
    </span>
  );
}

function previewKind({ fileType, mimeType, mediaKind, name }: PreviewTarget) {
  const mime = mimeType?.split(';')[0].trim().toLowerCase() ?? '';
  if (fileType === 'image' || mime.startsWith('image/')) return 'image';
  if (mediaKind === 'audio' || mime.startsWith('audio/')) return 'audio';
  if (fileType === 'video' || mime.startsWith('video/')) return 'video';
  if (fileType === 'pdf' || mime === 'application/pdf') return 'pdf';
  if (
    mime.startsWith('text/') ||
    fileType === 'code' ||
    /\.(txt|md|markdown|csv|log|json|ini|rst|conf)$/i.test(name) ||
    mime === 'application/json' ||
    mime === 'application/xml' ||
    mime === 'application/yaml'
  ) {
    return 'text';
  }
  return 'none';
}

function useShareLogin() {
  const { set, openOverlay } = useApp();
  return (nodeId?: string) => {
    const target = new URL(location.href);
    if (nodeId) target.searchParams.set('node_id', nodeId);
    set('authMode', 'login');
    openOverlay('auth');
    history.replaceState(
      {},
      '',
      '/login?redirect=' + encodeURIComponent(target.pathname + target.search),
    );
  };
}

function ShareErrorCard({
  message,
  onRetry,
  showRetry = true,
}: {
  message: string;
  onRetry?: () => void;
  showRetry?: boolean;
}) {
  const { state, openOverlay, closeOverlay } = useApp();
  const en = isNonChineseLocale(state.locale);
  const goLogin = useShareLogin();

  return (
    <div className="my-auto flex w-full min-w-0 justify-center">
      <div className="md-sheet animate-dialog w-full max-w-md min-w-0 p-6 text-center shadow-lg sm:p-7">
        <div
          className="mx-auto mb-4 flex h-16 w-16 items-center justify-center rounded-3xl"
          style={{ backgroundColor: 'var(--rx-red-3)', color: 'var(--rx-red-11)' }}
        >
          <Icon name="alert-circle" className="h-8 w-8" />
        </div>
        <h1 className="text-[20px] font-bold md-text">
          {en ? 'Share unavailable' : '无法访问此分享'}
        </h1>
        <div
          role="alert"
          className="mp-status-error mt-4 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-left text-[12px] font-medium"
        >
          <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
          <span className="min-w-0 break-words">{message}</span>
        </div>
        <div className="mt-5 flex flex-wrap items-center justify-center gap-2">
          {showRetry && onRetry ? (
            <button
              type="button"
              className="md-btn-tonal md-ripple h-10 rounded-[10px] px-4 text-[12px] font-semibold"
              onClick={onRetry}
            >
              {en ? 'Reload' : '重新加载'}
            </button>
          ) : null}
          {state.authenticated ? (
            <button
              type="button"
              className="md-btn-filled md-ripple h-10 rounded-[10px] px-4 text-[12px] font-semibold"
              onClick={closeOverlay}
            >
              {en ? 'Back to drive' : '返回网盘工作台'}
            </button>
          ) : (
            <>
              <button
                type="button"
                className="md-btn-filled md-ripple h-10 rounded-[10px] px-4 text-[12px] font-semibold"
                onClick={() => goLogin()}
              >
                {en ? 'Sign in to MeowPan' : '登录 MeowPan'}
              </button>
              <button
                type="button"
                className="md-btn-text md-ripple h-10 rounded-[10px] px-4 text-[12px] font-semibold"
                onClick={() => openOverlay('home')}
              >
                {en ? 'Home' : '返回首页'}
              </button>
            </>
          )}
        </div>
      </div>
    </div>
  );
}

function UnlockCard({
  token,
  data,
  onUnlocked,
}: {
  token: string;
  data: PublicShareDTO;
  onUnlocked: (unlocked: PublicShareDTO) => void;
}) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const [code, setCode] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [unlockError, setUnlockError] = useState<string | null>(null);
  const [cooldown, setCooldown] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  useEffect(() => {
    if (cooldown <= 0) return;
    const timer = window.setTimeout(() => setCooldown((value) => Math.max(0, value - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [cooldown]);

  const message =
    cooldown > 0
      ? en
        ? `Try again in ${cooldown} seconds.`
        : `操作过于频繁，请在 ${cooldown} 秒后重试`
      : unlockError;
  const prompt = en ? 'Enter the access code' : '请输入提取码';

  const submitUnlock = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting || cooldown > 0) return;
    const trimmed = code.trim();
    if (!trimmed) {
      setUnlockError(prompt);
      inputRef.current?.focus();
      return;
    }
    setSubmitting(true);
    setUnlockError(null);
    try {
      const unlocked = await api.shares.unlockPublic(token, trimmed, focusedPage());
      if (unlocked.locked) {
        setUnlockError(en ? 'Could not verify the code. Try again.' : '提取码验证失败，请重试');
        inputRef.current?.focus();
        return;
      }
      onUnlocked(unlocked);
    } catch (err) {
      if (err instanceof ApiError && (err.status === 429 || err.code === 'RATE_LIMITED')) {
        setCooldown(
          err.retryAfterSeconds && err.retryAfterSeconds > 0 ? err.retryAfterSeconds : 30,
        );
        setUnlockError(en ? 'Too many attempts. Try again later.' : '请求过于频繁，请稍后重试');
      } else if (
        err instanceof ApiError &&
        (err.status === 403 || err.code === 'PERMISSION_DENIED')
      ) {
        setUnlockError(en ? 'Incorrect code. Try again.' : '提取码不正确，请重试');
      } else {
        setUnlockError(describeShareError(err, locale));
      }
      inputRef.current?.focus();
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="my-auto flex w-full min-w-0 justify-center">
      <div className="md-sheet animate-dialog w-full max-w-md min-w-0 p-6 text-center shadow-lg sm:p-7">
        <div
          className="mx-auto mb-4 flex h-16 w-16 items-center justify-center rounded-3xl"
          style={{
            backgroundColor: 'var(--md-primary-container)',
            color: 'var(--md-on-primary-container)',
          }}
        >
          <Icon name="lock" className="h-8 w-8" />
        </div>
        {data.is_collection && <CollectionLabel />}
        <h1 id="share-title" className="break-words text-[20px] font-bold leading-snug md-text">
          {data.node_name || (en ? 'Protected link' : '受保护的分享')}
        </h1>
        {data.owner_name && (
          <p className="mt-2 break-words text-[12px] md-text-variant">
            {en ? 'Shared by ' : '由 '}
            <span className="font-semibold md-text">{data.owner_name}</span>
            {!en && ' 分享'}
          </p>
        )}
        {data.expires_at !== undefined && (
          <p className="mt-1 text-[12px] md-text-variant">
            <ShareExpiry at={data.expires_at} />
          </p>
        )}
        <form id="share-unlock-form" className="mt-6 space-y-3 text-left" onSubmit={submitUnlock}>
          <div>
            <label
              htmlFor="unlock-code-input"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              {en ? 'Access code' : '提取码'}
            </label>
            <input
              ref={inputRef}
              id="unlock-code-input"
              type="text"
              required
              autoComplete="off"
              placeholder={prompt}
              value={code}
              onChange={(event) => {
                setCode(event.target.value);
                if (cooldown === 0) setUnlockError(null);
              }}
              aria-invalid={message ? true : undefined}
              aria-describedby={message ? 'share-unlock-error' : undefined}
              className="md-container md-text h-12 w-full rounded-[12px] px-4 text-center text-[14px]"
              style={message ? { boxShadow: 'inset 0 0 0 0.5px var(--rx-red-8)' } : undefined}
            />
          </div>
          {message ? (
            <div
              id="share-unlock-error"
              role="alert"
              className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
            >
              <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
              <span className="min-w-0 break-words">{message}</span>
            </div>
          ) : null}
          <button
            type="submit"
            disabled={submitting || cooldown > 0}
            aria-busy={submitting}
            className="md-btn-filled md-ripple flex h-12 w-full items-center justify-center gap-2 rounded-[10px] text-[14px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
          >
            {submitting ? (
              <Icon name="refresh-cw" className="h-4 w-4 motion-safe:animate-spin" />
            ) : null}
            <span>
              {submitting
                ? en
                  ? 'Verifying…'
                  : '验证中…'
                : en
                  ? 'Unlock'
                  : data.upload_only
                    ? '进入收集页'
                    : data.is_collection
                      ? '查看合集'
                      : '提取文件'}
            </span>
          </button>
        </form>
      </div>
    </div>
  );
}

function PreviewPanel({
  token,
  target,
  canDownload,
}: {
  token: string;
  target: PreviewTarget;
  canDownload: boolean;
}) {
  const en = isNonChineseLocale(useApp().state.locale);
  const kind = previewKind(target);
  const url = api.shares.publicPreviewUrl(token, target.id);
  const [failed, setFailed] = useState(false);
  const fail = useCallback(() => setFailed(true), []);

  if (failed) {
    return (
      <div className="md-container flex min-h-40 flex-col items-center justify-center gap-3 rounded-[12px] p-4 text-[14px] md-text">
        <p role="alert">{en ? 'Could not load preview' : '预览加载失败'}</p>
        <button type="button" className="mp-tonal" onClick={() => setFailed(false)}>
          <Icon name="refresh-cw" className="h-4 w-4" />
          {en ? 'Retry' : '重试'}
        </button>
      </div>
    );
  }

  if (kind === 'image') {
    return (
      <div className="md-container flex min-h-[220px] max-h-[420px] items-center justify-center overflow-hidden rounded-[20px] p-3">
        <img
          src={url}
          alt={target.name}
          onError={fail}
          className="max-h-[396px] w-full rounded-[14px] object-contain"
        />
      </div>
    );
  }
  if (kind === 'audio') {
    return (
      <div className="md-container flex min-h-[180px] flex-col items-center justify-center gap-4 rounded-[20px] p-6">
        <div className="flex h-16 w-16 items-center justify-center rounded-2xl mp-status-info">
          <Icon name="music" className="h-8 w-8" />
        </div>
        <audio
          controls
          controlsList={canDownload ? undefined : 'nodownload'}
          preload="metadata"
          aria-label={target.name}
          src={url}
          onError={fail}
          className="w-full max-w-md"
        />
      </div>
    );
  }
  if (kind === 'video') {
    return (
      <div className="flex min-h-[220px] max-h-[420px] items-center justify-center overflow-hidden rounded-[20px] md-container">
        <video
          controls
          controlsList={canDownload ? undefined : 'nodownload'}
          preload="metadata"
          playsInline
          aria-label={target.name}
          src={url}
          onError={fail}
          className="max-h-[420px] w-full rounded-[20px]"
        />
      </div>
    );
  }
  if (kind === 'pdf' || kind === 'text') {
    return (
      <ShareDocument
        key={url}
        url={url}
        name={target.name}
        pdf={kind === 'pdf'}
        canDownload={canDownload}
        onError={fail}
      />
    );
  }
  const meta = getFileMeta(target.fileType);
  return (
    <div className="md-container flex h-64 flex-col items-center justify-center gap-3 rounded-[20px] p-6 text-center">
      <div
        className={`flex h-16 w-16 items-center justify-center rounded-2xl ${meta.bg} ${meta.text}`}
      >
        <Icon name={meta.icon} className="h-8 w-8" />
      </div>
      <p className="text-[12px] md-text-variant">{typeLabel(target.fileType, en)}</p>
    </div>
  );
}

function NoPreviewCard() {
  const en = isNonChineseLocale(useApp().state.locale);
  return (
    <div className="md-container flex h-64 flex-col items-center justify-center gap-3 rounded-[20px] p-6 text-center">
      <div className="flex h-16 w-16 items-center justify-center rounded-2xl md-container-high md-text-variant">
        <Icon name="file" className="h-8 w-8" />
      </div>
      <p className="text-[12px] md-text-variant">
        {en ? 'Preview is disabled for this file.' : '此文件未开放预览'}
      </p>
    </div>
  );
}

const firstPage = { page: 1, filter: '' };

function useFolderPage(
  token: string,
  data: PublicShareDTO,
  folder: SharedNode | undefined,
  reload: ReloadShare,
  collectionPosition?: FolderPosition,
) {
  const folderId = folder?.kind === 'folder' && can(folder, 'list') ? folder.id : undefined;
  const collectionRoot = data.is_collection && folderId === data.share_id;
  const [view, setView] = useState<
    FolderPosition & { result?: AdminPage<SharedNode>; error?: unknown; typing?: boolean }
  >(() => ({
    ...(collectionRoot && collectionPosition ? collectionPosition : firstPage),
    result: data.children_page,
  }));

  useEffect(() => {
    if (!folderId || collectionRoot || view.result || view.error) return;
    const controller = new AbortController();
    const { signal } = controller;
    const q = view.filter.trim();
    const timer = window.setTimeout(
      async () => {
        try {
          const result = await api.shares.publicChildrenPage(token, folderId, view.page, q, signal);
          if (!signal.aborted) setView({ filter: view.filter, page: result.page, result });
        } catch (error) {
          if (signal.aborted) return;
          if (error instanceof ApiError && [401, 403, 404, 410].includes(error.status)) {
            reload();
            return;
          }
          setView({ ...view, error });
        }
      },
      view.typing && q ? 240 : 0,
    );
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [token, folderId, collectionRoot, view, reload]);

  // The virtual root keeps every disambiguated member for whole-collection saves.
  const list = useMemo(() => {
    if (!collectionRoot) return view.result;
    const members = data.children ?? [];
    const term = view.filter.trim().toLowerCase();
    const matches = term
      ? members.filter((item) => item.display_name.toLowerCase().includes(term))
      : members;
    const total_pages = Math.ceil(matches.length / SHARE_PAGE_SIZE);
    const page = Math.min(view.page, Math.max(1, total_pages));
    const start = (page - 1) * SHARE_PAGE_SIZE;
    return {
      page,
      total_pages,
      total: matches.length,
      items: matches.slice(start, start + SHARE_PAGE_SIZE),
    };
  }, [collectionRoot, data.children, view]);

  const position = { page: list?.page ?? view.page, filter: view.filter };
  return {
    list,
    position,
    error: view.error,
    loading: Boolean(folderId && !list && !view.error),
    changeFilter: (filter: string) => setView({ page: 1, filter, typing: true }),
    show: (next: FolderPosition) => setView({ ...next }),
    refresh: () => {
      if (collectionRoot) reload(position);
      else setView(({ filter, page }) => ({ filter, page }));
    },
  };
}

function FolderBrowser({
  token,
  data,
  downloadsEnabled,
  rootName,
  trail,
  browser,
  selectedFile,
  saveButton,
  onOpenFolder,
  onGoCrumb,
  onSelectFile,
}: {
  token: string;
  data: PublicShareDTO;
  downloadsEnabled: boolean;
  rootName: string;
  trail: FolderCrumb[];
  browser: ReturnType<typeof useFolderPage>;
  selectedFile: SharedNode | null;
  saveButton: (node: SharedNode, compact?: boolean) => ReactNode;
  onOpenFolder: (node: SharedNode) => void;
  onGoCrumb: (index: number) => void;
  onSelectFile: (node: SharedNode) => void;
}) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const folder = trail.at(-1)?.node ?? data.node;
  const canList = can(folder, 'list');
  const { position, changeFilter, loading, error: loadError, list, refresh } = browser;
  const { filter } = position;
  const error = loadError ? formatError(locale, loadError) : null;
  const query = filter.trim();
  const top = useRef<HTMLDivElement>(null);
  const crumbs = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const atRoot = trail.length === 0;
  const folderSave = !atRoot && !selectedFile && folder && saveButton(folder);
  const showList = canList && !selectedFile && list !== undefined;
  const filterLabel = en ? 'Filter this folder by name' : '按文件名筛选当前目录';
  const rootLabel = en ? 'All files' : '全部文件';
  const canPreview = (item: SharedNode) =>
    can(item, 'read') && (!data.is_collection || data.allow_preview === true);
  const canDownload = (item: SharedNode) =>
    downloadsEnabled &&
    can(item, 'download') &&
    (!data.is_collection || data.allow_download === true);

  useEffect(() => {
    if (crumbs.current) crumbs.current.scrollLeft = crumbs.current.scrollWidth;
  }, [trail, list?.total]);

  function openItem(item: SharedNode) {
    top.current?.scrollIntoView({ block: 'start' });
    if (item.kind === 'folder') onOpenFolder(item);
    else onSelectFile(item);
  }

  return (
    <div className="flex min-w-0 scroll-mt-20 flex-col gap-2" ref={top}>
      <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
        <nav
          id="share-path"
          aria-label={en ? 'Folder path' : '共享目录面包屑'}
          className={`flex min-w-0 items-center gap-1 text-[14px] font-semibold sm:flex-1 ${folderSave ? 'sm:basis-full lg:basis-0' : ''}`}
        >
          <button
            id="share-root-btn"
            type="button"
            onClick={() => {
              if (atRoot && !selectedFile && !data.is_collection) {
                changeFilter('');
              } else onGoCrumb(-1);
            }}
            aria-current={atRoot ? 'location' : undefined}
            title={rootName}
            className="md-btn-text flex h-10 shrink-0 items-center gap-1.5 rounded-[10px] px-2"
          >
            <Icon name={atRoot ? 'folder-open' : 'arrow-left'} className="h-4 w-4" />
            {rootLabel}
          </button>
          {!atRoot && (
            <div className="mp-chip-strip min-w-0" ref={crumbs}>
              {trail.map(({ node: crumb }, index) => (
                <span key={crumb.id} className="flex items-center gap-1">
                  <Icon name="chevron-right" className="h-3.5 w-3.5 md-text-variant" />
                  <button
                    type="button"
                    data-share-crumb={crumb.id}
                    onClick={() => onGoCrumb(index)}
                    aria-current={index === trail.length - 1 ? 'location' : undefined}
                    className="md-btn-text h-10 max-w-[38vw] truncate rounded-[10px] px-2 aria-[current=location]:text-[var(--md-on-surface)] sm:max-w-[160px]"
                    title={crumb.display_name}
                  >
                    {crumb.display_name}
                  </button>
                </span>
              ))}
            </div>
          )}
          {showList && list.total > 0 && (query || !atRoot || folder?.id !== data.share_id) && (
            <span
              role="status"
              className="shrink-0 text-[12px] font-normal tabular-nums md-text-variant"
            >
              {itemCount(list.total, en)}
            </span>
          )}
        </nav>
        {folderSave}
        {canList && !selectedFile && (
          <div className="flex min-w-0 items-center gap-1 sm:w-72">
            <div className="md-container flex h-10 min-w-0 flex-1 items-center gap-2 rounded-[12px] pl-3 md-text-variant">
              <Icon name="search" className="h-4 w-4 shrink-0" />
              <input
                aria-busy={loading}
                id="share-filter"
                ref={search}
                type="search"
                aria-label={filterLabel}
                placeholder={filterLabel}
                autoComplete="off"
                className="h-full min-w-0 flex-1 bg-transparent pr-2 text-[14px] md-text [&::-webkit-search-cancel-button]:hidden"
                value={filter}
                onChange={(event) => changeFilter(event.target.value)}
              />
              {filter && (
                <button
                  type="button"
                  aria-label={en ? 'Clear filter' : '清除筛选'}
                  className="md-btn-text grid h-10 w-10 shrink-0 place-items-center rounded-[10px]"
                  onClick={() => {
                    changeFilter('');
                    search.current?.focus();
                  }}
                >
                  <Icon name="x" className="h-4 w-4" />
                </button>
              )}
            </div>
            {!error && (
              <button
                type="button"
                id="share-refresh-btn"
                aria-label={en ? 'Refresh' : '刷新'}
                title={en ? 'Refresh' : '刷新'}
                className="md-btn-text grid h-10 w-10 shrink-0 place-items-center rounded-[10px] disabled:opacity-50"
                disabled={loading}
                onClick={refresh}
              >
                <Icon name="refresh-cw" className="h-4 w-4" />
              </button>
            )}
          </div>
        )}
      </div>

      {selectedFile ? (
        <div id="share-preview" className="min-w-0 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <button
              id="share-preview-back"
              type="button"
              onClick={() => onGoCrumb(trail.length - 1)}
              className="md-btn-text inline-flex h-10 items-center gap-1.5 rounded-[10px] px-2 text-[14px] font-semibold"
            >
              <Icon name="arrow-left" className="h-4 w-4" />
              {en ? 'Back to files' : '返回文件列表'}
            </button>
            <h2 className="min-w-0 select-text break-words text-[14px] font-semibold md-text">
              {selectedFile.display_name}
            </h2>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {saveButton(selectedFile)}
            {canDownload(selectedFile) && (
              <a
                data-share-download={selectedFile.id}
                href={api.shares.publicDownloadUrl(token, selectedFile.id)}
                className="md-btn-filled md-ripple inline-flex h-11 items-center justify-center gap-2 px-4 text-[14px] font-semibold"
              >
                <Icon name="download" className="h-4 w-4" />
                {en ? 'Download file' : '下载文件'}
              </a>
            )}
            <span className="text-[12px] tabular-nums md-text-variant">
              {fileSize(selectedFile.size_bytes)}
            </span>
          </div>
          {canPreview(selectedFile) ? (
            <PreviewPanel
              token={token}
              canDownload={canDownload(selectedFile)}
              target={{
                id: selectedFile.id,
                name: selectedFile.display_name,
                fileType: selectedFile.file_type,
                mimeType: selectedFile.mime_type,
                mediaKind: selectedFile.media_kind,
              }}
            />
          ) : (
            <NoPreviewCard />
          )}
        </div>
      ) : error ? (
        <div
          role="alert"
          className="mp-status-error flex flex-col items-start gap-3 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
        >
          <div className="flex items-start gap-2">
            <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
            <span className="min-w-0 break-words">{error}</span>
          </div>
          <button
            type="button"
            onClick={refresh}
            className="md-btn-tonal h-10 rounded-[10px] px-3 text-[14px] font-semibold"
          >
            {en ? 'Reload' : '重新加载'}
          </button>
        </div>
      ) : !canList ? (
        <p className="px-2 text-[12px] md-text-variant">{en ? 'Collaboration only' : '仅协作'}</p>
      ) : !list ? (
        <Spinner />
      ) : list.total === 0 ? (
        <div
          role="status"
          className="grid h-36 place-items-center text-center text-[14px] md-text-variant"
        >
          {query
            ? en
              ? 'No matching files or folders'
              : '没有匹配的文件或文件夹'
            : data.is_collection && folder?.id === data.share_id
              ? en
                ? 'This collection is empty'
                : '此合集为空'
              : en
                ? 'This folder is empty'
                : '此文件夹为空'}
        </div>
      ) : (
        <ul id="share-items" className="min-w-0">
          {list.items.map((item) => {
            const folder = item.kind === 'folder';
            const meta = getFileMeta(item.file_type);
            const downloadLabel = (en ? 'Download ' : '下载 ') + item.display_name;
            const action = folder
              ? en
                ? 'Open'
                : '打开'
              : canPreview(item)
                ? en
                  ? 'Preview'
                  : '预览'
                : en
                  ? 'View'
                  : '查看';
            return (
              <li
                key={item.id}
                data-share-item={item.id}
                className="flex min-w-0 items-center gap-2 border-b-[0.5px] md-border-subtle last:border-0"
              >
                <button
                  type="button"
                  disabled={!folder && !item.actions?.length}
                  onClick={() => openItem(item)}
                  className="flex min-w-0 flex-1 items-center gap-3 rounded-[10px] px-2 py-2.5 text-left enabled:hover:bg-[var(--md-surface-container)] disabled:cursor-default"
                  title={item.display_name}
                  aria-label={action + ' ' + item.display_name}
                >
                  <span
                    className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-[10px] ${meta.bg} ${meta.text}`}
                  >
                    <Icon name={meta.icon} className="h-5 w-5" />
                  </span>
                  <span className="min-w-0 flex-1 sm:flex sm:items-center sm:gap-3">
                    <span className="block min-w-0 flex-1 truncate text-[14px] font-semibold md-text">
                      {item.display_name}
                    </span>
                    <span className="block shrink-0 text-[12px] tabular-nums md-text-variant">
                      {folder ? typeLabel('folder', en) : fileSize(item.size_bytes)}
                    </span>
                  </span>
                  {folder && (
                    <span className="-mr-2 ml-1 grid h-10 w-10 shrink-0 place-items-center md-text-variant">
                      <Icon name="chevron-right" className="h-4 w-4" />
                    </span>
                  )}
                </button>
                {!folder && canDownload(item) && (
                  <a
                    data-share-download={item.id}
                    href={api.shares.publicDownloadUrl(token, item.id)}
                    className="md-btn-text grid h-10 w-10 shrink-0 place-items-center rounded-[10px]"
                    aria-label={downloadLabel}
                    title={downloadLabel}
                  >
                    <Icon name="download" className="h-[18px] w-[18px]" />
                  </a>
                )}
                {saveButton(item, true)}
              </li>
            );
          })}
        </ul>
      )}
      {showList && (
        <Pagination
          page={list.page}
          pages={list.total_pages}
          onChange={(page) => {
            browser.show({ filter, page });
            top.current?.scrollIntoView({ block: 'start' });
          }}
        />
      )}
    </div>
  );
}

function CopyShareLink({ token }: { token: string }) {
  const { state, toast } = useApp();
  const en = isNonChineseLocale(state.locale);
  const copy = async () => {
    const url = new URL('/s/' + encodeURIComponent(token), window.location.origin);
    const focus = new URLSearchParams(window.location.search).get('node_id');
    if (focus) url.searchParams.set('node_id', focus);
    try {
      await navigator.clipboard.writeText(url.href);
      toast(en ? 'Link copied' : '已复制分享链接');
    } catch {
      toast(en ? 'Copy failed. Copy the link manually.' : '复制失败，请手动复制', 'error');
    }
  };
  return (
    <button id="share-copy-self-btn" type="button" className="mp-text" onClick={copy}>
      <Icon name="copy" className="h-4 w-4" />
      {en ? 'Copy link' : '复制分享链接'}
    </button>
  );
}

function UnlockedView({
  token,
  data,
  reload,
  collectionPosition,
}: {
  token: string;
  data: PublicShareDTO;
  reload: ReloadShare;
  collectionPosition?: FolderPosition;
}) {
  const { state } = useApp();
  const en = isNonChineseLocale(state.locale);
  const downloadsEnabled = !state.authReady || state.features.download_enabled !== false;
  const allowDownload = downloadsEnabled && data.allow_download === true;
  const rootNode = data.node;
  const fileType = rootNode?.file_type || data.file_type || 'doc';
  const isFolder = (rootNode?.kind || data.node_kind) === 'folder';
  const rootName = rootNode?.display_name || data.node_name || (en ? 'Shared files' : '分享内容');
  const focusedMember = data.is_collection && rootNode && rootNode.id !== data.share_id;
  const [trail, setTrail] = useState<FolderCrumb[]>([]);
  const [selectedFile, setSelectedFile] = useState<SharedNode | null>(null);
  const [savingNode, setSavingNode] = useState<SharedNode | null>(null);
  const goLogin = useShareLogin();
  const currentFolder = trail.at(-1)?.node ?? rootNode;
  const browser = useFolderPage(token, data, currentFolder, reload, collectionPosition);
  const current = selectedFile ?? currentFolder;
  const loginToSave = (node: SharedNode) => goLogin(node.id === rootNode?.id ? undefined : node.id);
  const saveLabel = state.authenticated
    ? en
      ? 'Save to my drive'
      : '保存到我的网盘'
    : en
      ? 'Sign in to save to my drive'
      : '登录后保存到我的网盘';

  function saveButton(node: SharedNode, compact = false) {
    if (
      !state.authReady ||
      !downloadsEnabled ||
      !data.auth_version ||
      data.payment_required ||
      ((node === rootNode || data.is_collection) && !allowDownload) ||
      !can(node, 'download') ||
      (node.kind === 'folder' && !can(node, 'list'))
    )
      return null;
    const label = compact ? saveLabel + (en ? ': ' : '：') + node.display_name : saveLabel;
    return (
      <button
        type="button"
        id={compact ? undefined : 'share-save-btn'}
        data-share-save={node.id}
        className={
          compact
            ? 'md-btn-text inline-flex h-10 min-w-10 shrink-0 items-center justify-center gap-1.5 rounded-[10px] px-2 text-[12px] font-semibold'
            : 'md-btn-tonal inline-flex min-h-11 shrink-0 items-center justify-center gap-2 rounded-[10px] px-4 text-[14px] font-semibold'
        }
        aria-label={label}
        title={compact ? label : undefined}
        onClick={() => (state.authenticated ? setSavingNode(node) : loginToSave(node))}
      >
        <Icon
          name="folder-input"
          className={compact ? 'hidden h-4 w-4 sm:block' : 'h-4 w-4 shrink-0'}
        />
        {compact ? (en ? 'Save' : '保存') : saveLabel}
      </button>
    );
  }
  const rootSave = rootNode && current === rootNode && saveButton(rootNode);

  const openFolder = (node: SharedNode) => {
    setTrail((prev) => [...prev, { node, parent: browser.position }]);
    browser.show(firstPage);
  };
  const goCrumb = (index: number) => {
    // Restore only the search and page. Read permissions and contents again on return.
    const position = trail[index + 1]?.parent ?? browser.position;
    if (index < 0 && data.is_collection && !focusedMember) {
      reload(position);
      return;
    }
    setTrail((prev) => prev.slice(0, index + 1));
    setSelectedFile(null);
    browser.show(position);
  };

  return (
    <div className="md-sheet flex min-w-0 flex-col gap-4 p-4 sm:gap-5 sm:p-6">
      <div className="flex min-w-0 flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div className="min-w-0">
          {data.is_collection ? (
            focusedMember ? (
              <a className="mp-text" href={'/s/' + encodeURIComponent(token)}>
                <Icon name="arrow-left" className="h-4 w-4" />
                {en ? 'View collection' : '查看整个合集'}
              </a>
            ) : (
              <CollectionLabel count={data.item_count ?? data.children?.length} />
            )
          ) : null}
          <h1
            id="share-title"
            className="select-text break-words text-[20px] font-bold leading-snug md-text"
          >
            {rootName}
          </h1>
          <div className="mt-2 flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 text-[12px] md-text-variant">
            {(!data.is_collection || focusedMember) && (
              <span className="inline-flex items-center gap-2">
                {typeLabel(fileType, en)}
                {!isFolder && (
                  <span className="tabular-nums">{fileSize(rootNode?.size_bytes)}</span>
                )}
              </span>
            )}
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <Icon name="user-round" className="h-3.5 w-3.5 shrink-0" />
              <span className="truncate">
                {data.owner_name || (en ? 'MeowPan user' : 'MeowPan 用户')}
              </span>
            </span>
            <ShareExpiry at={data.expires_at} />
          </div>
        </div>
        {(rootSave || (allowDownload && (data.is_collection || !isFolder))) && (
          <div className="flex shrink-0 flex-col gap-2">
            {rootSave}
            {allowDownload && data.is_collection && (
              <a
                id="share-archive-btn"
                href={api.shares.publicArchiveUrl(token)}
                download
                className="md-btn-filled md-ripple inline-flex min-h-11 items-center justify-center gap-2 px-4 text-center text-[14px] font-semibold"
              >
                <Icon name="download" className="h-4 w-4 shrink-0" />
                {en ? 'Download entire collection (ZIP)' : '下载整个合集（ZIP）'}
              </a>
            )}
            {allowDownload && !isFolder && (
              <a
                id="share-dl-btn"
                href={api.shares.publicDownloadUrl(token, rootNode?.id)}
                className="md-btn-filled md-ripple inline-flex h-11 items-center justify-center gap-2 px-4 text-[14px] font-semibold"
              >
                <Icon name="download" className="h-4 w-4" />
                {en ? 'Download file' : '下载文件'}
              </a>
            )}
          </div>
        )}
        {!isFolder && !allowDownload && (
          <div className="mp-status-info shrink-0 rounded-[12px] px-3.5 py-3 text-center text-[12px] font-medium">
            {en ? 'Downloads are disabled' : '此分享未开放下载'}
          </div>
        )}
      </div>
      {!data.is_collection && current && data.auth_version ? (
        <ShareActions
          key={`actions:${current.id}`}
          token={token}
          node={current}
          version={data.auth_version}
          changed={(action) => {
            if (action === 'upload') {
              browser.refresh();
              return;
            }
            if (current.id === rootNode?.id) {
              reload();
              return;
            }
            goCrumb(trail.length - (selectedFile ? 1 : 2));
          }}
        />
      ) : null}
      {isFolder ? (
        <FolderBrowser
          key={`folder:${currentFolder?.id}`}
          token={token}
          data={data}
          downloadsEnabled={downloadsEnabled}
          rootName={rootName}
          trail={trail}
          browser={browser}
          selectedFile={selectedFile}
          saveButton={saveButton}
          onOpenFolder={openFolder}
          onGoCrumb={goCrumb}
          onSelectFile={setSelectedFile}
        />
      ) : data.allow_preview ? (
        <PreviewPanel
          token={token}
          canDownload={allowDownload}
          target={{
            id: rootNode?.id,
            name: rootName,
            fileType,
            mimeType: rootNode?.mime_type,
            mediaKind: rootNode?.media_kind,
          }}
        />
      ) : (
        <NoPreviewCard />
      )}
      {savingNode && data.auth_version && (
        <Suspense fallback={<Spinner />}>
          <SaveShare
            token={token}
            node={savingNode}
            authVersion={data.auth_version}
            members={
              data.is_collection && savingNode.id === data.share_id ? data.children : undefined
            }
            onClose={() => setSavingNode(null)}
            onReload={() => reload()}
            onLogin={() => loginToSave(savingNode)}
          />
        </Suspense>
      )}
    </div>
  );
}

function ShareBody({ token }: { token: string }) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const [load, setLoad] = useState<LoadState>({
    token: '',
    status: 'loading',
    data: null,
    error: null,
  });
  const [attempt, setAttempt] = useState(0);
  const [collectionPosition, setCollectionPosition] = useState<FolderPosition>();
  const reload = useCallback(
    (position?: FolderPosition) => {
      setCollectionPosition(position);
      setLoad({ token, status: 'loading', data: null, error: null });
      setAttempt((value) => value + 1);
    },
    [token],
  );

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(async () => {
      try {
        const data = await api.shares.getPublic(token, focusedPage(), signal);
        if (!signal.aborted) setLoad({ token, status: 'ready', data, error: null });
      } catch (error) {
        if (!signal.aborted) setLoad({ token, status: 'error', data: null, error });
      }
    }, 0);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [token, attempt]);

  const expiry = load.data?.expires_at;
  const expired = isExpired(expiry);
  useEffect(() => {
    if (!expiry || expired) return;
    const at = Date.parse(expiry);
    if (!Number.isFinite(at)) return;
    let timer: number;
    function schedule() {
      const remaining = at - Date.now();
      if (remaining <= 0) reload();
      else timer = window.setTimeout(schedule, Math.min(remaining, 2_147_483_647));
    }
    schedule();
    return () => window.clearTimeout(timer);
  }, [expiry, expired, reload]);

  if (load.token !== token || load.status === 'loading') {
    return <Spinner className="my-auto" />;
  }

  if (load.status === 'error' || !load.data || expired) {
    return (
      <ShareErrorCard
        message={
          expired
            ? en
              ? 'This share has expired.'
              : '该分享已过期'
            : describeShareError(load.error, locale)
        }
        onRetry={() => reload(collectionPosition)}
      />
    );
  }

  const data = load.data;

  return (
    <>
      <div className="mb-2 flex flex-wrap justify-end gap-2">
        {!data.locked && !data.payment_required && !data.upload_only && (
          <CopyShareLink token={token} />
        )}
        <ReportButton shareId={data.share_id} />
      </div>
      {data.locked ? (
        <UnlockCard
          token={token}
          data={data}
          onUnlocked={(unlocked) =>
            setLoad({ token, status: 'ready', data: unlocked, error: null })
          }
        />
      ) : data.payment_required && data.price_cents ? (
        <div className="md-sheet m-auto w-full max-w-md p-6">
          <h1 className="break-all text-[20px] font-bold md-text">{data.node_name}</h1>
          <p className="mb-4 mt-1 text-[12px] md-text-variant">
            <ShareExpiry at={data.expires_at} />
          </p>
          <ShareCheckout token={token} priceCents={data.price_cents} onPaid={reload} />
        </div>
      ) : data.upload_only ? (
        data.node?.kind === 'folder' && can(data.node, 'create') && data.auth_version ? (
          <Suspense fallback={<Spinner className="my-auto" />}>
            <DropUpload
              token={token}
              folder={data.node}
              authVersion={data.auth_version}
              owner={data.owner_name}
              expiresAt={data.expires_at}
              maxBytes={Number(data.max_upload_bytes)}
            />
          </Suspense>
        ) : (
          <ShareErrorCard
            message={en ? 'This link is not accepting files.' : '此链接已停止收集文件'}
            onRetry={() => reload()}
          />
        )
      ) : (
        <UnlockedView
          token={token}
          data={data}
          reload={reload}
          collectionPosition={collectionPosition}
        />
      )}
    </>
  );
}

export default function ShareOverlay() {
  const { state, set, closeOverlay, shareList } = useApp();
  const goLogin = useShareLogin();
  const en = isNonChineseLocale(state.locale);
  const overlayRef = useRef<HTMLDivElement>(null);
  const guestToken = state.guestShareToken?.trim() ?? '';
  const ownerShare = state.activeShareOverlayId
    ? shareList.data?.items.find((share) => share.id === state.activeShareOverlayId)
    : undefined;
  const ownerToken = ownerShare?.token || extractShareToken(ownerShare?.url);
  const token = guestToken || ownerToken;

  useEffect(() => {
    const overlay = overlayRef.current;
    if (!overlay) return;
    const parent = overlay.parentElement;
    const siblings: Array<{ el: HTMLElement; inert: boolean; ariaHidden: string | null }> = [];
    if (parent) {
      for (const child of Array.from(parent.children)) {
        if (child === overlay || !(child instanceof HTMLElement)) continue;
        if (
          child.id === 'toast-container' ||
          child.id === 'modal-root' ||
          child.id === 'context-menu'
        ) {
          continue;
        }
        siblings.push({
          el: child,
          inert: child.hasAttribute('inert'),
          ariaHidden: child.getAttribute('aria-hidden'),
        });
        child.setAttribute('inert', '');
        child.setAttribute('aria-hidden', 'true');
      }
    }
    const getFocusable = () =>
      Array.from(
        overlay.querySelectorAll<HTMLElement>(
          'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), iframe, [tabindex]:not([tabindex="-1"])',
        ),
      ).filter((el) => el.getClientRects().length > 0);
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Tab' || overlay.querySelector('dialog[open]')) return;
      const items = getFocusable();
      if (items.length === 0) {
        event.preventDefault();
        overlay.focus();
        return;
      }
      const first = items[0];
      const last = items[items.length - 1];
      const active = document.activeElement;
      if (!(active instanceof HTMLElement) || !overlay.contains(active)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
        return;
      }
      if (event.shiftKey && active === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && active === last) {
        event.preventDefault();
        first.focus();
      }
    };
    overlay.addEventListener('keydown', onKeyDown);
    if (!overlay.contains(document.activeElement)) {
      overlay.focus({ preventScroll: true });
    }
    return () => {
      overlay.removeEventListener('keydown', onKeyDown);
      for (const item of siblings) {
        if (!item.inert) item.el.removeAttribute('inert');
        if (item.ariaHidden === null) item.el.removeAttribute('aria-hidden');
        else item.el.setAttribute('aria-hidden', item.ariaHidden);
      }
    };
  }, []);

  return (
    <div
      ref={overlayRef}
      id="share-page-overlay"
      role="dialog"
      aria-modal="true"
      aria-label={en ? 'MeowPan shared link' : 'MeowPan 外链分享'}
      tabIndex={-1}
      className="md-shell fixed inset-0 z-50 flex flex-col overflow-x-hidden overflow-y-auto"
      style={{ outline: 'none' }}
    >
      <header
        className="sticky top-0 z-20 shrink-0 border-b-[0.5px] md-border-subtle backdrop-blur-md"
        style={{ backgroundColor: 'color-mix(in srgb, var(--md-surface) 86%, transparent)' }}
      >
        <div className="mx-auto flex h-14 w-full max-w-5xl items-center justify-between gap-2 px-3 sm:h-16 sm:px-6">
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            <div
              className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[12px]"
              style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
            >
              <Icon name="cloud" className="h-5 w-5" />
            </div>
            <span className="min-w-0 truncate text-[14px] font-semibold md-text">MeowPan</span>
            <span
              className="hidden shrink-0 rounded-full px-2.5 py-0.5 text-[12px] font-semibold sm:inline-flex"
              style={{
                backgroundColor: 'var(--md-primary-container)',
                color: 'var(--md-on-primary-container)',
              }}
            >
              {en ? 'Shared link' : '外链分享'}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
            <LanguageButton
              locale={state.locale}
              onChange={(locale) => set('locale', locale)}
              className="md-btn-text md-ripple flex h-9 w-9 items-center justify-center rounded-[10px] sm:h-10 sm:w-10"
            />
            <ThemeButton
              id="share-page-theme-btn"
              className="md-container-high md-text md-ripple flex h-9 w-9 items-center justify-center rounded-[10px] sm:h-10 sm:w-10"
            />
            {state.authenticated ? (
              <button
                id="share-page-back-btn"
                type="button"
                className="md-btn-tonal md-ripple flex h-9 shrink-0 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold sm:h-10 sm:px-4"
                onClick={closeOverlay}
                aria-label={en ? 'Back to drive' : '返回网盘工作台'}
              >
                <Icon name="arrow-left" className="h-4 w-4" />
                <span className="sm:hidden">{en ? 'Back' : '返回'}</span>
                <span className="hidden sm:inline">{en ? 'Back to drive' : '返回网盘工作台'}</span>
              </button>
            ) : (
              <button
                id="share-page-login-btn"
                type="button"
                className="md-btn-tonal md-ripple flex h-9 shrink-0 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold sm:h-10 sm:px-4"
                onClick={() => goLogin()}
                aria-label={en ? 'Sign in to MeowPan' : '登录 MeowPan'}
              >
                <Icon name="log-in" className="h-4 w-4" />
                <span className="sm:hidden">{en ? 'Sign in' : '登录'}</span>
                <span className="hidden sm:inline">
                  {en ? 'Sign in to MeowPan' : '登录 MeowPan'}
                </span>
              </button>
            )}
          </div>
        </div>
      </header>
      <div
        id="share-page-body"
        className="mx-auto flex w-full max-w-5xl min-w-0 flex-1 flex-col px-3 pb-6 pt-2 sm:px-6 sm:pt-4"
      >
        {token ? (
          <ShareBody key={token + window.location.search} token={token} />
        ) : (
          <ShareErrorCard
            message={en ? 'Invalid share link.' : '分享链接无效或缺少访问令牌'}
            showRetry={false}
          />
        )}
      </div>
    </div>
  );
}
