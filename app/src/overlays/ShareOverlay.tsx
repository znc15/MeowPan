import ShareActions, { can, type SharedNode } from '../features/ShareActions';
import ShareCheckout from '../features/ShareCheckout';
import ReportButton from '../features/ReportButton';
import ThemeButton from '../components/ui/ThemeButton';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import {
  ApiError,
  api,
  formatApiErrorMessage,
  requestData,
  type PublicShareDTO as BasePublicShare,
} from '../lib/api';
import { formatBytes, getFileMeta } from '../lib/format';
import { useApp } from '../lib/store';

type PublicShareDTO = BasePublicShare & {
  payment_required?: boolean;
  price_cents?: number;
  auth_version?: number;
  node?: SharedNode;
  children?: SharedNode[];
};
function focusedPath(token: string, action = '') {
  const id = new URLSearchParams(window.location.search).get('node_id');
  return (
    '/api/v1/public/shares/' +
    encodeURIComponent(token) +
    action +
    (id ? '?node_id=' + encodeURIComponent(id) : '')
  );
}
interface PreviewTarget {
  id?: string;
  name: string;
  fileType: string;
  mimeType?: string;
  mediaKind?: string;
}

type FolderCrumb = SharedNode;

interface ChildrenResult {
  key: string;
  items: SharedNode[];
  error: string | null;
}

interface LoadState {
  token: string;
  status: 'loading' | 'ready' | 'error';
  data: PublicShareDTO | null;
  error: string | null;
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

function formatDateTime(iso?: string | null): string {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  const pad = (value: number) => String(value).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function expiryLabel(iso?: string | null): string {
  if (!iso) return '长期有效';
  const formatted = formatDateTime(iso);
  return formatted ? `${formatted} 到期` : '长期有效';
}

function isExpired(iso?: string | null): boolean {
  if (!iso) return false;
  const time = Date.parse(iso);
  return !Number.isNaN(time) && time <= Date.now();
}

function describeShareError(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 404 || err.code === 'RESOURCE_NOT_FOUND')
      return '分享不存在、已过期或已被撤销';
    if (err.status === 403 || err.code === 'PERMISSION_DENIED') return '该分享已失效或无权访问';
    if (err.status === 410) return '该分享已过期或已被撤销';
    if (err.status === 429 || err.code === 'RATE_LIMITED') return formatApiErrorMessage(err);
  }
  return formatApiErrorMessage(err);
}

function previewKind(
  fileType: string,
  mimeType?: string,
  mediaKind?: string,
): 'image' | 'audio' | 'video' | 'pdf' | 'text' | 'none' {
  const mime = (mimeType ?? '').toLowerCase();
  if (fileType === 'image' || mime.startsWith('image/')) return 'image';
  if (mediaKind === 'audio' || mime.startsWith('audio/')) return 'audio';
  if (fileType === 'video' || mime.startsWith('video/')) return 'video';
  if (fileType === 'pdf' || mime === 'application/pdf') return 'pdf';
  if (
    mime.startsWith('text/') ||
    fileType === 'code' ||
    mime === 'application/json' ||
    mime === 'application/xml' ||
    mime === 'application/yaml'
  ) {
    return 'text';
  }
  return 'none';
}

function ShareLoadingCard() {
  return (
    <div className="my-auto flex w-full min-w-0 justify-center">
      <div
        className="md-sheet w-full max-w-md min-w-0 p-6 shadow-lg sm:p-7"
        aria-busy="true"
        aria-live="polite"
      >
        <div className="flex items-center gap-3">
          <span
            className="h-5 w-5 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
            style={{ color: 'var(--md-primary)' }}
            aria-hidden="true"
          />
          <span className="text-[15px] font-semibold md-text">正在加载分享...</span>
        </div>
        <div className="mt-5 space-y-3">
          <div className="md-container h-4 w-2/3 animate-pulse rounded-full motion-reduce:animate-none" />
          <div className="md-container h-4 w-1/2 animate-pulse rounded-full motion-reduce:animate-none" />
          <div className="md-container h-24 w-full animate-pulse rounded-[16px] motion-reduce:animate-none" />
        </div>
      </div>
    </div>
  );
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
  const { state, set, openOverlay, closeOverlay } = useApp();

  const goLogin = () => {
    const target = location.pathname + location.search;
    set('authMode', 'login');
    openOverlay('auth');
    history.replaceState({}, '', '/login?redirect=' + encodeURIComponent(target));
  };

  return (
    <div className="my-auto flex w-full min-w-0 justify-center">
      <div className="md-sheet animate-dialog w-full max-w-md min-w-0 p-6 text-center shadow-lg sm:p-7">
        <div
          className="mx-auto mb-4 flex h-16 w-16 items-center justify-center rounded-3xl"
          style={{ backgroundColor: 'var(--rx-red-3)', color: 'var(--rx-red-11)' }}
        >
          <Icon name="alert-circle" className="h-8 w-8" />
        </div>
        <h1 className="text-[20px] font-bold md-text">无法访问此分享</h1>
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
              重新加载
            </button>
          ) : null}
          {state.authenticated ? (
            <button
              type="button"
              className="md-btn-filled md-ripple h-10 rounded-[10px] px-4 text-[12px] font-semibold"
              onClick={closeOverlay}
            >
              返回网盘工作台
            </button>
          ) : (
            <>
              <button
                type="button"
                className="md-btn-filled md-ripple h-10 rounded-[10px] px-4 text-[12px] font-semibold"
                onClick={goLogin}
              >
                登录 MeowPan
              </button>
              <button
                type="button"
                className="md-btn-text md-ripple h-10 rounded-[10px] px-4 text-[12px] font-semibold"
                onClick={() => openOverlay('home')}
              >
                返回首页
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

  const message = cooldown > 0 ? `操作过于频繁，请在 ${cooldown} 秒后重试` : unlockError;

  const submitUnlock = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting || cooldown > 0) return;
    const trimmed = code.trim();
    if (!trimmed) {
      setUnlockError('请输入提取码');
      inputRef.current?.focus();
      return;
    }
    setSubmitting(true);
    setUnlockError(null);
    try {
      const unlocked = await requestData<PublicShareDTO>(focusedPath(token, '/unlock'), {
        method: 'POST',
        body: { code: trimmed },
      });
      if (unlocked.locked) {
        setUnlockError('提取码验证失败，请重试');
        inputRef.current?.focus();
        return;
      }
      onUnlocked(unlocked);
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 429 || err.code === 'RATE_LIMITED') {
          const seconds =
            err.retryAfterSeconds && err.retryAfterSeconds > 0 ? err.retryAfterSeconds : 30;
          setCooldown(seconds);
          setUnlockError('请求过于频繁，请稍后重试');
        } else if (err.status === 403 || err.code === 'PERMISSION_DENIED') {
          setUnlockError('提取码不正确，请重试');
        } else {
          setUnlockError(formatApiErrorMessage(err));
        }
      } else {
        setUnlockError(formatApiErrorMessage(err));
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
        <h1 id="share-title" className="break-words text-[20px] font-bold leading-snug md-text">
          {data.node_name || '受保护的分享'}
        </h1>
        <p className="mt-2 text-[12px] md-text-variant">
          由 <span className="font-semibold md-text">{data.owner_name || 'MeowPan 用户'}</span> 分享
        </p>
        <p className="mt-1 text-[12px] md-text-variant">{expiryLabel(data.expires_at)}</p>
        <form id="share-unlock-form" className="mt-6 space-y-3 text-left" onSubmit={submitUnlock}>
          <div>
            <label
              htmlFor="unlock-code-input"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              提取码
            </label>
            <input
              ref={inputRef}
              id="unlock-code-input"
              type="text"
              required
              autoComplete="off"
              placeholder="请输入提取码"
              value={code}
              onChange={(event) => {
                setCode(event.target.value);
                if (cooldown === 0) setUnlockError(null);
              }}
              aria-invalid={message ? true : undefined}
              aria-describedby={message ? 'share-unlock-error' : undefined}
              className="md-container md-text h-12 w-full rounded-[12px] px-4 text-center font-mono text-[15px] tracking-widest"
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
            className="md-btn-filled md-ripple flex h-12 w-full items-center justify-center gap-2 rounded-[10px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
          >
            {submitting ? (
              <span
                className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                aria-hidden="true"
              />
            ) : null}
            <span>
              {submitting ? '验证中...' : cooldown > 0 ? `请在 ${cooldown} 秒后重试` : '提取文件'}
            </span>
          </button>
        </form>
      </div>
    </div>
  );
}

function PreviewPanel({ token, target }: { token: string; target: PreviewTarget }) {
  const kind = previewKind(target.fileType, target.mimeType, target.mediaKind);
  const url = api.shares.publicPreviewUrl(token, target.id);

  if (kind === 'image') {
    return (
      <div className="md-container flex min-h-[220px] max-h-[420px] items-center justify-center overflow-hidden rounded-[20px] p-3">
        <img
          src={url}
          alt={target.name}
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
        <audio controls src={url} className="w-full max-w-md" />
      </div>
    );
  }
  if (kind === 'video') {
    return (
      <div className="flex min-h-[220px] max-h-[420px] items-center justify-center overflow-hidden rounded-[20px] md-container">
        <video controls src={url} className="max-h-[420px] w-full rounded-[20px]" />
      </div>
    );
  }
  if (kind === 'pdf' || kind === 'text') {
    return (
      <div className="md-container overflow-hidden rounded-[20px] p-1.5">
        <iframe
          src={url}
          sandbox=""
          title={`${target.name} 预览`}
          className="h-[420px] w-full rounded-[16px] border-0 md-sheet"
        />
      </div>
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
      <p className="text-[12px] md-text-variant">{meta.label}</p>
    </div>
  );
}

function NoPreviewCard({ name }: { name: string }) {
  return (
    <div className="md-container flex h-64 flex-col items-center justify-center gap-3 rounded-[20px] p-6 text-center">
      <div className="flex h-16 w-16 items-center justify-center rounded-2xl md-container-high md-text-variant">
        <Icon name="file" className="h-8 w-8" />
      </div>
      <p className="break-all text-[15px] font-semibold md-text">{name}</p>
      <p className="text-[12px] md-text-variant">此分享未提供在线预览</p>
    </div>
  );
}

function FolderBrowser({
  token,
  rootName,
  trail,
  items,
  loading,
  error,
  selectedFile,
  canList,
  onOpenFolder,
  onGoCrumb,
  onSelectFile,
  onRetry,
}: {
  token: string;
  rootName: string;
  trail: FolderCrumb[];
  items: SharedNode[];
  loading: boolean;
  error: string | null;
  selectedFile: SharedNode | null;
  canList: boolean;
  onOpenFolder: (node: SharedNode) => void;
  onGoCrumb: (index: number) => void;
  onSelectFile: (node: SharedNode | null) => void;
  onRetry: () => void;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <nav aria-label="共享目录面包屑" className="mp-chip-strip min-w-0">
        <button
          type="button"
          onClick={() => onGoCrumb(-1)}
          className={`max-w-[180px] truncate rounded-full px-3 py-1.5 text-[12px] font-semibold ${
            trail.length === 0 ? 'md-container md-text' : 'md-btn-text'
          }`}
          title={rootName}
        >
          {rootName}
        </button>
        {trail.map((crumb, index) => (
          <span key={crumb.id} className="flex items-center gap-1">
            <Icon name="chevron-right" className="h-3.5 w-3.5 md-text-variant" />
            <button
              type="button"
              onClick={() => onGoCrumb(index)}
              className={`max-w-[160px] truncate rounded-full px-3 py-1.5 text-[12px] font-semibold ${
                index === trail.length - 1 ? 'md-container md-text' : 'md-btn-text'
              }`}
              title={crumb.display_name}
            >
              {crumb.display_name}
            </button>
          </span>
        ))}
      </nav>

      {selectedFile ? (
        <div className="min-w-0 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <button
              type="button"
              onClick={() => onSelectFile(null)}
              className="md-btn-text md-ripple inline-flex h-9 items-center gap-1.5 rounded-full px-3 text-[12px] font-semibold"
            >
              <Icon name="arrow-left" className="h-4 w-4" />
              返回文件列表
            </button>
            <span className="min-w-0 break-all text-[15px] font-semibold md-text">
              {selectedFile.display_name}
            </span>
          </div>
          {can(selectedFile, 'read') ? (
            <PreviewPanel
              token={token}
              target={{
                id: selectedFile.id,
                name: selectedFile.display_name,
                fileType: selectedFile.file_type,
                mimeType: selectedFile.mime_type,
                mediaKind: selectedFile.media_kind,
              }}
            />
          ) : (
            <NoPreviewCard name={selectedFile.display_name} />
          )}
          <div className="flex flex-wrap items-center gap-2">
            {can(selectedFile, 'download') ? (
              <a
                href={api.shares.publicDownloadUrl(token, selectedFile.id)}
                className="md-btn-filled md-ripple inline-flex h-10 items-center justify-center gap-2 rounded-[10px] px-4 text-[15px] font-semibold"
              >
                <Icon name="download" className="h-4 w-4" />
                下载文件
              </a>
            ) : null}
            <span className="text-[12px] md-text-variant">
              {formatBytes(Number(selectedFile.size_bytes) || 0)}
            </span>
          </div>
        </div>
      ) : loading ? (
        <div className="md-container space-y-3 rounded-[16px] p-4" aria-busy="true">
          <div className="md-container-high h-10 w-full animate-pulse rounded-[12px] motion-reduce:animate-none" />
          <div className="md-container-high h-10 w-full animate-pulse rounded-[12px] motion-reduce:animate-none" />
          <div className="md-container-high h-10 w-full animate-pulse rounded-[12px] motion-reduce:animate-none" />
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
            onClick={onRetry}
            className="md-btn-tonal md-ripple h-9 rounded-[10px] px-3 text-[12px] font-semibold"
          >
            重新加载
          </button>
        </div>
      ) : !canList ? null : items.length === 0 ? (
        <div className="md-container flex h-40 flex-col items-center justify-center rounded-[16px] text-center text-[15px] md-text-variant">
          此文件夹为空
        </div>
      ) : (
        <ul className="space-y-2">
          {items.map((item) => {
            const itemIsFolder = item.kind === 'folder';
            const meta = getFileMeta(item.file_type);
            return (
              <li
                key={item.id}
                className="md-container flex min-w-0 items-center gap-2 rounded-[14px] p-2.5"
              >
                {itemIsFolder ? (
                  <button
                    type="button"
                    onClick={() => onOpenFolder(item)}
                    className="flex min-w-0 flex-1 items-center gap-3 rounded-[10px] px-1.5 py-1.5 text-left"
                  >
                    <span
                      className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-xl ${meta.bg} ${meta.text}`}
                    >
                      <Icon name={meta.icon} className="h-5 w-5" />
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-[15px] font-semibold md-text">
                        {item.display_name}
                      </span>
                      <span className="mt-0.5 block text-[12px] md-text-variant">文件夹</span>
                    </span>
                    <Icon name="chevron-right" className="h-4 w-4 shrink-0 md-text-variant" />
                  </button>
                ) : (
                  <>
                    <button
                      type="button"
                      disabled={!item.actions?.length}
                      onClick={() => onSelectFile(item)}
                      className="flex min-w-0 flex-1 items-center gap-3 rounded-[10px] px-1.5 py-1.5 text-left"
                      aria-label={(can(item, 'read') ? '预览 ' : '查看 ') + item.display_name}
                    >
                      <span
                        className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-xl ${meta.bg} ${meta.text}`}
                      >
                        <Icon name={meta.icon} className="h-5 w-5" />
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-[15px] font-semibold md-text">
                          {item.display_name}
                        </span>
                        <span className="mt-0.5 block text-[12px] md-text-variant">
                          {formatBytes(Number(item.size_bytes) || 0)}
                        </span>
                      </span>
                    </button>
                    {can(item, 'download') ? (
                      <a
                        href={api.shares.publicDownloadUrl(token, item.id)}
                        className="md-btn-tonal md-ripple flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px]"
                        aria-label={`下载 ${item.display_name}`}
                      >
                        <Icon name="download" className="h-4 w-4" />
                      </a>
                    ) : null}
                  </>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

function UnlockedView({
  token,
  data,
  reload,
}: {
  token: string;
  data: PublicShareDTO;
  reload: () => void;
}) {
  const { toast } = useApp();
  const rootNode = data.node;
  const nodeKind = rootNode?.kind || data.node_kind || 'file';
  const fileType = rootNode?.file_type || data.file_type || 'doc';
  const isFolder = nodeKind === 'folder';
  const allowPreview = data.allow_preview === true;
  const allowDownload = data.allow_download === true;
  const rootName = rootNode?.display_name || data.node_name || '分享内容';
  const rootSize = Number(rootNode?.size_bytes ?? 0) || 0;

  const [trail, setTrail] = useState<FolderCrumb[]>([]);
  const [selectedFile, setSelectedFile] = useState<SharedNode | null>(null);
  const [childrenResult, setChildrenResult] = useState<ChildrenResult | null>(null);
  const [childrenAttempt, setChildrenAttempt] = useState(0);

  const currentFolder = trail.at(-1) ?? rootNode;
  const currentFolderId = currentFolder?.id;
  const current = selectedFile ?? currentFolder;
  const canList = can(currentFolder, 'list');
  const atRoot = trail.length === 0 && childrenAttempt === 0;
  const folderKey = currentFolderId ?? 'root';

  useEffect(() => {
    if (!isFolder || !canList || atRoot) return;
    let cancelled = false;
    api.shares
      .listPublicChildren(token, currentFolderId)
      .then((items) => {
        if (cancelled) return;
        setChildrenResult({ key: folderKey, items, error: null });
      })
      .catch((err) => {
        if (cancelled) return;
        setChildrenResult({ key: folderKey, items: [], error: describeShareError(err) });
      });
    return () => {
      cancelled = true;
    };
  }, [isFolder, token, currentFolderId, folderKey, childrenAttempt, canList, atRoot]);

  const childrenLoading = isFolder && canList && !atRoot && childrenResult?.key !== folderKey;
  const childrenItems = atRoot
    ? (data.children ?? [])
    : childrenResult?.key === folderKey
      ? childrenResult.items
      : [];
  const childrenError = childrenResult?.key === folderKey ? childrenResult.error : null;

  const openFolder = (node: SharedNode) => {
    setTrail((prev) => [...prev, node]);
    setSelectedFile(null);
  };

  const goCrumb = (index: number) => {
    setTrail((prev) => (index < 0 ? [] : prev.slice(0, index + 1)));
    setSelectedFile(null);
  };

  const retryChildren = () => {
    setChildrenResult(null);
    setChildrenAttempt((value) => value + 1);
  };

  const copyShareLink = () => {
    const focus = new URLSearchParams(window.location.search).get('node_id');
    const url =
      typeof window !== 'undefined'
        ? `${window.location.origin}/s/${encodeURIComponent(token)}${focus ? '?node_id=' + encodeURIComponent(focus) : ''}`
        : '';
    const clipboard = typeof navigator !== 'undefined' ? navigator.clipboard : undefined;
    if (!clipboard || !url) {
      toast('复制失败，请手动复制', 'error');
      return;
    }
    void clipboard
      .writeText(url)
      .then(() => toast('已复制分享链接'))
      .catch(() => toast('复制失败，请手动复制', 'error'));
  };

  const rootTarget: PreviewTarget = {
    id: rootNode?.id,
    name: rootName,
    fileType,
    mimeType: rootNode?.mime_type,
    mediaKind: rootNode?.media_kind,
  };

  return (
    <div className="w-full min-w-0">
      <div className="md-sheet animate-dialog grid w-full min-w-0 grid-cols-1 gap-6 p-5 shadow-lg sm:p-6 lg:grid-cols-5">
        <div className="min-w-0 lg:col-span-3">
          {current && data.auth_version && (
            <div className="mb-3">
              <ShareActions
                key={current.id}
                token={token}
                node={current}
                version={data.auth_version}
                changed={(action) => {
                  if (action === 'upload') {
                    retryChildren();
                    return;
                  }
                  if (current.id === rootNode?.id) {
                    reload();
                    return;
                  }
                  if (!selectedFile) setTrail((prev) => prev.slice(0, -1));
                  setSelectedFile(null);
                  retryChildren();
                }}
              />
            </div>
          )}
          {isFolder ? (
            <FolderBrowser
              token={token}
              rootName={rootName}
              trail={trail}
              items={childrenItems}
              loading={childrenLoading}
              error={childrenError}
              selectedFile={selectedFile}
              canList={canList}
              onOpenFolder={openFolder}
              onGoCrumb={goCrumb}
              onSelectFile={setSelectedFile}
              onRetry={retryChildren}
            />
          ) : allowPreview ? (
            <PreviewPanel token={token} target={rootTarget} />
          ) : (
            <NoPreviewCard name={rootName} />
          )}
        </div>

        <div className="flex min-w-0 flex-col justify-between gap-5 lg:col-span-2">
          <div className="min-w-0">
            <div className="mb-3 flex items-center gap-2.5">
              <div
                className="md-avatar-organic flex h-9 w-9 shrink-0 items-center justify-center text-[12px] font-bold text-[var(--md-on-primary)]"
                style={{ backgroundColor: 'var(--md-primary)' }}
              >
                {(data.owner_name || 'M').slice(0, 2).toUpperCase()}
              </div>
              <div className="min-w-0">
                <div className="truncate text-[15px] font-semibold md-text">
                  {data.owner_name || 'MeowPan 用户'}
                </div>
                <div className="text-[12px] md-text-variant">{expiryLabel(data.expires_at)}</div>
              </div>
            </div>
            <h1 className="break-all text-[20px] font-bold leading-snug md-text">{rootName}</h1>
            <div className="md-container mt-4 space-y-2 rounded-[16px] p-4 text-[12px]">
              <div className="flex items-center justify-between gap-3">
                <span className="md-text-variant">类型</span>
                <span className="font-semibold md-text">{getFileMeta(fileType).label}</span>
              </div>
              {!isFolder ? (
                <div className="flex items-center justify-between gap-3">
                  <span className="md-text-variant">大小</span>
                  <span className="tabular-nums font-semibold md-text">
                    {formatBytes(rootSize)}
                  </span>
                </div>
              ) : (
                <div className="flex items-center justify-between gap-3">
                  <span className="md-text-variant">内容</span>
                  <span className="font-semibold md-text">
                    {!canList
                      ? '仅协作'
                      : childrenLoading
                        ? '加载中...'
                        : childrenError
                          ? '—'
                          : `${childrenItems.length} 项`}
                  </span>
                </div>
              )}
            </div>
          </div>

          <div className="space-y-2.5">
            {!isFolder ? (
              allowDownload ? (
                <a
                  id="share-dl-btn"
                  href={api.shares.publicDownloadUrl(token, rootNode?.id)}
                  className="md-btn-filled md-ripple flex h-11 w-full items-center justify-center gap-2 rounded-[10px] text-[15px] font-semibold"
                >
                  <Icon name="download" className="h-4 w-4" />
                  下载文件
                </a>
              ) : (
                <div className="mp-status-info rounded-[12px] px-3.5 py-3 text-center text-[12px] font-medium">
                  此分享未开放下载
                </div>
              )
            ) : null}
            <div className="flex items-center justify-center pt-1 text-[12px]">
              <button
                id="share-copy-self-btn"
                type="button"
                className="font-medium hover:underline"
                style={{ color: 'var(--md-primary)' }}
                onClick={copyShareLink}
              >
                复制分享链接
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

function ShareBody({ token }: { token: string }) {
  const [load, setLoad] = useState<LoadState>({
    token: '',
    status: 'loading',
    data: null,
    error: null,
  });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let cancelled = false;
    requestData<PublicShareDTO>(focusedPath(token))
      .then((res) => {
        if (cancelled) return;
        if (isExpired(res.expires_at)) {
          setLoad({ token, status: 'error', data: null, error: '该分享已过期' });
          return;
        }
        setLoad({ token, status: 'ready', data: res, error: null });
      })
      .catch((err) => {
        if (cancelled) return;
        setLoad({ token, status: 'error', data: null, error: describeShareError(err) });
      });
    return () => {
      cancelled = true;
    };
  }, [token, attempt]);

  const loading = load.token !== token || load.status === 'loading';

  if (loading) {
    return <ShareLoadingCard />;
  }

  if (load.status === 'error' || !load.data) {
    return (
      <ShareErrorCard
        message={load.error ?? '无法读取分享信息'}
        onRetry={() => {
          setLoad({ token: '', status: 'loading', data: null, error: null });
          setAttempt((value) => value + 1);
        }}
      />
    );
  }

  const data = load.data;

  const reload = () => {
    setLoad({ token, status: 'loading', data: null, error: null });
    setAttempt((v) => v + 1);
  };
  return (
    <>
      <div className="mb-2 flex justify-end">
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
          <h1 className="mb-4 break-all text-[20px] font-bold md-text">{data.node_name}</h1>
          <ShareCheckout token={token} priceCents={data.price_cents} onPaid={reload} />
        </div>
      ) : (
        <UnlockedView token={token} data={data} reload={reload} />
      )}
    </>
  );
}

export default function ShareOverlay() {
  const { state, set, openOverlay, closeOverlay } = useApp();
  const overlayRef = useRef<HTMLDivElement>(null);
  const guestToken = state.guestShareToken?.trim() ?? '';
  const ownerShare = state.activeShareOverlayId
    ? state.shares.find((share) => share.id === state.activeShareOverlayId)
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
      if (event.key !== 'Tab') return;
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

  const goLogin = () => {
    const target = location.pathname + location.search;
    set('authMode', 'login');
    openOverlay('auth');
    history.replaceState({}, '', '/login?redirect=' + encodeURIComponent(target));
  };

  return (
    <div
      ref={overlayRef}
      id="share-page-overlay"
      role="dialog"
      aria-modal="true"
      aria-label="MeowPan 外链分享"
      tabIndex={-1}
      className="md-shell cv-overlay-enter fixed inset-0 z-50 flex flex-col overflow-x-hidden overflow-y-auto"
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
            <span className="min-w-0 truncate text-[15px] font-semibold md-text">MeowPan</span>
            <span
              className="hidden shrink-0 rounded-full px-2.5 py-0.5 text-[12px] font-semibold sm:inline-flex"
              style={{
                backgroundColor: 'var(--md-primary-container)',
                color: 'var(--md-on-primary-container)',
              }}
            >
              外链分享
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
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
                aria-label="返回网盘工作台"
              >
                <Icon name="arrow-left" className="h-4 w-4" />
                <span className="sm:hidden">返回</span>
                <span className="hidden sm:inline">返回网盘工作台</span>
              </button>
            ) : (
              <button
                id="share-page-login-btn"
                type="button"
                className="md-btn-tonal md-ripple flex h-9 shrink-0 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold sm:h-10 sm:px-4"
                onClick={goLogin}
                aria-label="登录 MeowPan"
              >
                <Icon name="log-in" className="h-4 w-4" />
                <span className="sm:hidden">登录</span>
                <span className="hidden sm:inline">登录 MeowPan</span>
              </button>
            )}
          </div>
        </div>
      </header>
      <div
        id="share-page-body"
        className="mx-auto flex w-full max-w-5xl min-w-0 flex-1 flex-col px-4 py-6 sm:px-6"
      >
        {token ? (
          <ShareBody key={token + window.location.search} token={token} />
        ) : (
          <ShareErrorCard message="分享链接无效或缺少访问令牌" showRetry={false} />
        )}
      </div>
    </div>
  );
}
