import { ClassifyDialog } from '../../features/Categories';
import ShareExpiry from '../../features/ShareExpiry';
import FolderPicker from './FolderPicker';
import { selectionRoots } from '../../lib/browse';
import { DirectLinks, TextPreview, editable } from './FileExtras';
import Select from '../ui/Select';
import { useCallback, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { api, apiUrl, ApiError, formatApiErrorMessage } from '../../lib/api';
import { useApp } from '../../lib/store';
import { formatBytes, getFileMeta } from '../../lib/format';
import type { FileItem, MenuItem } from '../../lib/types';
import { Icon } from '../ui/Icon';
import { triggerDownload, useFileActions } from './fileUtils';

async function copyToClipboard(value: string): Promise<boolean> {
  try {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      await navigator.clipboard.writeText(value);
      return true;
    }
  } catch {
    // Fall through to execCommand fallback.
  }
  try {
    const area = document.createElement('textarea');
    area.value = value;
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(area);
    return ok;
  } catch {
    return false;
  }
}

export function FileImagePreview({
  file,
  className,
  fallback,
}: {
  file: FileItem;
  className?: string;
  fallback?: ReactNode;
}) {
  const [failedId, setFailedId] = useState<string | null>(null);
  const imageId = file.id + ':' + (file.version ?? file.etag);
  const failed = failedId === imageId;

  if (failed) {
    return (
      <>
        {fallback ?? (
          <div className={`flex items-center justify-center md-container ${className ?? ''}`}>
            <Icon name="image" className="h-8 w-8 md-text-variant" />
          </div>
        )}
      </>
    );
  }

  return (
    <img
      src={
        /\.(png|jpe?g|gif)$/i.test(file.name)
          ? apiUrl(
              '/api/v1/files/' +
                encodeURIComponent(file.id) +
                '/thumbnail?v=' +
                encodeURIComponent(String(file.version ?? file.etag)),
            )
          : api.files.previewUrl(file.id)
      }
      alt={file.name}
      loading="lazy"
      draggable={false}
      className={className}
      onError={() => setFailedId(imageId)}
    />
  );
}

function PreviewImageBody({ file }: { file: FileItem }) {
  const [failed, setFailed] = useState(false);

  if (failed) {
    const meta = getFileMeta(file.type);
    return (
      <div className="md-sheet flex h-64 flex-col items-center justify-center rounded-[16px] p-5 text-center">
        <div
          className={`flex h-14 w-14 items-center justify-center rounded-[14px] ${meta.bg} ${meta.text}`}
        >
          <Icon name={meta.icon} className="h-7 w-7" />
        </div>
        <p className="mt-3 text-[13px] md-text-variant">图片预览加载失败，可下载原文件查看</p>
      </div>
    );
  }

  return (
    <div className="md-sheet flex items-center justify-center overflow-hidden rounded-[16px]">
      <img
        src={api.files.previewUrl(file.id)}
        alt={file.name}
        className="max-h-80 w-full object-contain"
        onError={() => setFailed(true)}
      />
    </div>
  );
}

export function PreviewDialog({ file }: { file: FileItem }) {
  const { state, openModal, closeModal } = useApp();
  const current = state.files.find((f) => f.id === file.id) ?? file;
  const isAudio = file.mediaKind === 'audio' || Boolean(file.mimeType?.startsWith('audio/'));
  const previewUrl = api.files.previewUrl(file.id);
  const downloadUrl = api.files.downloadUrl(file.id);

  let body: ReactNode;
  if (file.type === 'image') {
    body = <PreviewImageBody file={file} />;
  } else if (file.type === 'video') {
    body = isAudio ? (
      <div className="md-sheet rounded-[16px] p-5">
        <div className="mb-4 flex items-center gap-3">
          <div className="flex h-12 w-12 items-center justify-center rounded-[12px] bg-violet-500/15 text-violet-600 dark:text-violet-300">
            <Icon name="music" className="h-6 w-6" />
          </div>
          <div className="min-w-0">
            <div className="truncate text-[13px] font-semibold md-text">{file.name}</div>
            <div className="text-[12px] md-text-variant">{file.policy}</div>
          </div>
        </div>
        <audio controls preload="metadata" src={previewUrl} className="w-full" />
      </div>
    ) : (
      <div className="overflow-hidden rounded-[16px] bg-black">
        <video controls preload="metadata" src={previewUrl} className="max-h-80 w-full" />
      </div>
    );
  } else if (editable(file) && file.size <= 2097152) {
    body = <TextPreview file={file} />;
  } else if (file.type === 'pdf' || file.type === 'doc' || file.type === 'code') {
    body = (
      <iframe
        sandbox=""
        src={previewUrl}
        title={`${file.name} 预览`}
        className="md-sheet h-80 w-full rounded-[16px] border-0"
      />
    );
  } else {
    const meta = getFileMeta(file.type);
    body = (
      <div className="md-sheet flex h-56 flex-col items-center justify-center rounded-[16px] p-5 text-center">
        <div
          className={`flex h-14 w-14 items-center justify-center rounded-[14px] ${meta.bg} ${meta.text}`}
        >
          <Icon name={meta.icon} className="h-7 w-7" />
        </div>
        <p className="mt-3 text-[13px] md-text-variant">该类型暂不支持在线预览，请下载后查看</p>
      </div>
    );
  }

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-3">
        <div className="min-w-0 pr-3">
          <div className="truncate text-base font-semibold md-text">{file.name}</div>
          <div className="tabular-nums flex items-center gap-2 text-xs md-text-variant">
            <span>{formatBytes(current.size)}</span>
            <span>{file.policy}</span>
          </div>
        </div>
        <button
          type="button"
          data-close-modal
          aria-label="关闭"
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 shrink-0 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="px-6 py-2">{body}</div>
      <div className="flex flex-wrap items-center justify-end gap-2 px-6 py-5">
        <button
          type="button"
          className="mp-text"
          onClick={() => openModal(<DirectLinks file={file} />)}
        >
          获取直链
        </button>
        <button
          type="button"
          data-action="share"
          data-id={file.id}
          onClick={() => openModal(<ShareDialog file={file} />)}
          className="md-btn-tonal md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold"
        >
          创建分享
        </button>
        <a
          id="modal-download-btn"
          href={downloadUrl}
          download={file.name}
          className="md-btn-filled md-ripple inline-flex items-center rounded-[10px] px-5 py-2 text-xs font-semibold no-underline"
        >
          下载
        </a>
      </div>
    </>
  );
}

function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

interface ShareResult {
  url: string;
  extractCode: string;
  expiresAt: string | null;
}

export function ShareDialog({ file }: { file: FileItem }) {
  const {
    state: { workspacePrefs: defaults, locale },
    toast,
    closeModal,
    refreshShares,
  } = useApp();
  const en = locale === 'en-US';
  const [usePwd, setUsePwd] = useState(defaults.share_code);
  const [pwd, setPwd] = useState('');
  const [expiry, setExpiry] = useState(String(defaults.share_days));
  const [minimum, setMinimum] = useState('');
  const [expiryError, setExpiryError] = useState('');
  const dateInput = useRef<HTMLInputElement>(null);
  const [allowPreview, setAllowPreview] = useState(defaults.share_preview);
  const [allowDownload, setAllowDownload] = useState(defaults.share_download);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<ShareResult | null>(null);
  const [copyFailed, setCopyFailed] = useState(false);
  const linkInputRef = useRef<HTMLInputElement>(null);
  const meta = getFileMeta(file.type);

  const handleSubmit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting) return;
    setError('');
    let expiresAt: string | undefined;
    if (expiry === 'custom') {
      const raw = dateInput.current?.value ?? '';
      const date = new Date(raw);
      if (
        !Number.isFinite(date.getTime()) ||
        localMinute(date) !== raw ||
        date.getTime() <= Date.now()
      ) {
        setExpiryError(
          en ? 'Choose a date and time in the future.' : '请选择晚于当前时间的日期和时间',
        );
        dateInput.current?.focus();
        return;
      }
      expiresAt = date.toISOString();
    }
    setSubmitting(true);
    const code = pwd.trim();
    try {
      const created = await api.shares.create({
        node_id: file.id,
        auto_password: usePwd && !code,
        password: usePwd && code ? code : undefined,
        ...(expiresAt ? { expires_at: expiresAt } : { expires_in_days: Number(expiry) }),
        allow_preview: allowPreview,
        allow_download: allowDownload,
      });
      const fullUrl = created.url.startsWith('http')
        ? created.url
        : `${window.location.origin}${created.url}`;
      setResult({
        url: fullUrl,
        extractCode: created.extract_code || '',
        expiresAt: created.expires_at,
      });
      await refreshShares();
      toast(en ? 'Link created' : '分享链接已创建', 'success');
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  const copyValue = async (value: string, okMessage: string) => {
    const ok = await copyToClipboard(value);
    if (ok) {
      setCopyFailed(false);
      toast(okMessage);
      return;
    }
    setCopyFailed(true);
    toast(en ? 'Select and copy the text manually.' : '复制失败，请手动选择文本复制', 'error');
    if (linkInputRef.current) {
      linkInputRef.current.focus();
      linkInputRef.current.select();
    }
  };

  if (result) {
    const combined = result.extractCode
      ? `${result.url}\n${en ? 'Access code: ' : '提取码：'}${result.extractCode}`
      : result.url;
    return (
      <>
        <div className="flex items-center justify-between px-6 pt-5 pb-2">
          <div>
            <div className="text-lg font-semibold md-text">
              {en ? 'Link created' : '分享已创建'}
            </div>
            <div className="mt-1 text-[12px] md-text-variant">
              <ShareExpiry at={result.expiresAt} />
            </div>
          </div>
          <button
            type="button"
            data-close-modal
            aria-label={en ? 'Close' : '关闭'}
            onClick={closeModal}
            className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          >
            <Icon name="x" className="h-5 w-5" />
          </button>
        </div>
        <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
          <div>
            <label
              htmlFor="share-result-url"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              {en ? 'Share link' : '分享链接'}
            </label>
            <div className="flex items-center gap-2">
              <input
                id="share-result-url"
                ref={linkInputRef}
                type="text"
                readOnly
                value={result.url}
                onFocus={(e) => e.currentTarget.select()}
                className="md-sheet md-text h-10 min-w-0 flex-1 rounded-[10px] px-3 font-mono text-[12px]"
              />
              <button
                type="button"
                onClick={() => void copyValue(result.url, en ? 'Link copied' : '分享链接已复制')}
                className="md-btn-tonal md-ripple h-10 shrink-0 rounded-[10px] px-3 text-[12px] font-semibold"
              >
                {en ? 'Copy link' : '复制链接'}
              </button>
            </div>
          </div>
          {result.extractCode ? (
            <div>
              <div className="mb-1.5 flex items-center justify-between gap-2">
                <label
                  htmlFor="share-result-code"
                  className="text-[12px] font-medium md-text-variant"
                >
                  {en ? 'Access code' : '提取码'}
                </label>
                <span className="mp-status-warn rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                  {en ? 'Shown once' : '仅显示一次'}
                </span>
              </div>
              <div className="flex items-center gap-2">
                <input
                  id="share-result-code"
                  type="text"
                  readOnly
                  value={result.extractCode}
                  onFocus={(e) => e.currentTarget.select()}
                  className="md-sheet md-text h-10 min-w-0 flex-1 rounded-[10px] px-3 text-[15px] font-semibold"
                />
                <button
                  type="button"
                  onClick={() =>
                    void copyValue(result.extractCode, en ? 'Code copied' : '提取码已复制')
                  }
                  className="md-btn-tonal md-ripple h-10 shrink-0 rounded-[10px] px-3 text-[12px] font-semibold"
                >
                  {en ? 'Copy code' : '复制提取码'}
                </button>
              </div>
            </div>
          ) : null}
          {copyFailed ? (
            <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
              {en
                ? 'Select and copy the text above.'
                : '自动复制不可用，请长按或选择上方文本手动复制'}
            </div>
          ) : null}
          <div className="flex items-center justify-end gap-2 pt-1">
            {result.extractCode && (
              <button
                type="button"
                onClick={() =>
                  void copyValue(combined, en ? 'Link and code copied' : '链接和提取码已复制')
                }
                className="md-btn-tonal md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
              >
                {en ? 'Copy link and code' : '复制链接和提取码'}
              </button>
            )}
            <button
              type="button"
              onClick={closeModal}
              className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold"
            >
              {en ? 'Done' : '完成'}
            </button>
          </div>
        </div>
      </>
    );
  }

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <div className="text-lg font-semibold md-text">
          {en ? 'Create share link' : '创建分享链接'}
        </div>
        <button
          type="button"
          data-close-modal
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <form noValidate onSubmit={handleSubmit} className="space-y-4 px-6 pb-6 pt-2 text-[14px]">
        <div className="md-container flex items-center gap-3 rounded-2xl px-4 py-3">
          <Icon
            name={meta.icon}
            className="h-5 w-5 shrink-0"
            style={{ color: 'var(--md-primary)' }}
          />
          <span className="truncate font-semibold md-text">{file.name}</span>
        </div>
        <div className="flex items-center justify-between gap-3">
          <label htmlFor="share-use-pwd" className="font-medium md-text">
            {en ? 'Require an access code' : '使用提取码保护'}
          </label>
          <input
            id="share-use-pwd"
            type="checkbox"
            checked={usePwd}
            onChange={(e) => setUsePwd(e.target.checked)}
            className="md-switch"
          />
        </div>
        <div id="share-pwd-wrap" className={usePwd ? '' : 'hidden'}>
          <label
            htmlFor="share-pwd-input"
            className="mb-1.5 block text-xs font-medium md-text-variant"
          >
            {en ? 'Access code' : '提取码'}
          </label>
          <input
            id="share-pwd-input"
            type="text"
            value={pwd}
            maxLength={16}
            placeholder={en ? 'Leave blank to generate a code' : '留空则自动生成'}
            onChange={(e) => setPwd(e.target.value)}
            className="mp-input"
          />
        </div>
        <div className="mp-field">
          <label htmlFor="share-expire-select" className="md-text-variant">
            {en ? 'Expires after' : '有效期'}
          </label>
          <Select
            id="share-expire-select"
            label={en ? 'Expires after' : '有效期'}
            value={expiry}
            onChange={(value) => {
              setExpiry(value);
              setExpiryError('');
              setError('');
              if (value === 'custom') setMinimum(localMinute(new Date(Date.now() + 60_000)));
            }}
            options={
              en
                ? { 0: 'Never', 1: '1 day', 7: '7 days', 30: '30 days', custom: 'Custom' }
                : { 0: '永不过期', 1: '1 天', 7: '7 天', 30: '30 天', custom: '自定义' }
            }
          />
        </div>
        {expiry === 'custom' && (
          <div className="mp-field">
            <label htmlFor="share-expires-at" className="md-text-variant">
              {en ? 'Expiration (local time)' : '到期时间（本地时间）'}
            </label>
            <input
              ref={dateInput}
              id="share-expires-at"
              name="expires_at"
              type="datetime-local"
              min={minimum}
              max="9999-12-31T23:59"
              step={60}
              required
              aria-invalid={!!expiryError}
              aria-describedby={expiryError ? 'share-expiry-error' : undefined}
              onChange={() => {
                setExpiryError('');
                setError('');
              }}
            />
            {expiryError && (
              <span id="share-expiry-error" role="alert" className="text-[var(--rx-red-11)]">
                {expiryError}
              </span>
            )}
          </div>
        )}
        <div className="grid grid-cols-2 gap-2">
          <label className="md-container flex items-center justify-between gap-2 rounded-[12px] px-3 py-2.5 text-[12px] font-medium md-text">
            <span>{en ? 'Allow previews' : '允许预览'}</span>
            <input
              type="checkbox"
              checked={allowPreview}
              onChange={(e) => setAllowPreview(e.target.checked)}
              className="md-switch"
            />
          </label>
          <label className="md-container flex items-center justify-between gap-2 rounded-[12px] px-3 py-2.5 text-[12px] font-medium md-text">
            <span>{en ? 'Allow downloads' : '允许下载'}</span>
            <input
              type="checkbox"
              checked={allowDownload}
              onChange={(e) => setAllowDownload(e.target.checked)}
              className="md-switch"
            />
          </label>
        </div>
        {error ? (
          <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {error}
          </div>
        ) : null}
        <div className="flex items-center justify-end gap-2 pt-2">
          <button
            type="button"
            data-close-modal
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold"
          >
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="submit"
            disabled={submitting}
            aria-busy={submitting}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold disabled:opacity-60"
          >
            {submitting ? (en ? 'Creating…' : '生成中…') : en ? 'Create link' : '生成分享链接'}
          </button>
        </div>
      </form>
    </>
  );
}

export function RenameDialog({ file }: { file: FileItem }) {
  const { state, toast, closeModal, refreshFiles } = useApp();
  const [name, setName] = useState(file.name);
  const [error, setError] = useState('');
  const [conflict, setConflict] = useState<'name' | 'version' | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting) return;
    const nextName = name.trim();
    if (!nextName) {
      setError('请输入新名称');
      return;
    }
    setSubmitting(true);
    setError('');
    setConflict(null);
    const current = state.files.find((f) => f.id === file.id);
    const etag = current?.etag ?? file.etag;
    try {
      await api.files.patch(file.id, { display_name: nextName }, etag);
      await refreshFiles();
      closeModal();
      toast('已更新名称', 'success');
    } catch (err) {
      if (err instanceof ApiError && err.code === 'NAME_CONFLICT') {
        setConflict('name');
        setError(formatApiErrorMessage(err));
      } else if (err instanceof ApiError && err.code === 'VERSION_CONFLICT') {
        setConflict('version');
        setError(formatApiErrorMessage(err));
      } else {
        setError(formatApiErrorMessage(err));
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <div className="text-lg font-semibold md-text">重命名</div>
        <button
          type="button"
          data-close-modal
          aria-label="关闭"
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <form onSubmit={submit} className="space-y-4 px-6 pb-6 pt-2">
        <div>
          <label
            htmlFor="rename-input"
            className="mb-1.5 block text-xs font-medium md-text-variant"
          >
            新名称
          </label>
          <input
            id="rename-input"
            type="text"
            required
            autoFocus
            value={name}
            aria-invalid={Boolean(error)}
            aria-describedby={error ? 'rename-error' : undefined}
            onChange={(e) => {
              setName(e.target.value);
              if (error) {
                setError('');
                setConflict(null);
              }
            }}
            className="md-sheet md-text w-full rounded-2xl px-4 py-2.5 text-sm"
          />
          {error ? (
            <div
              id="rename-error"
              role="alert"
              className="mt-1.5 text-[12px]"
              style={{ color: 'var(--rx-red-11)' }}
            >
              {error}
            </div>
          ) : null}
        </div>
        {conflict === 'version' ? (
          <button
            type="button"
            onClick={() => void refreshFiles()}
            className="md-btn-tonal md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            刷新文件列表
          </button>
        ) : null}
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            data-close-modal
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold"
          >
            取消
          </button>
          <button
            type="submit"
            disabled={submitting}
            aria-busy={submitting}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold disabled:opacity-60"
          >
            {submitting ? '保存中...' : '保存'}
          </button>
        </div>
      </form>
    </>
  );
}

interface FailedMove {
  id: string;
  name: string;
  message: string;
}

export function MoveDialog({ ids }: { ids: string[] }) {
  const { state, set, toast, closeModal, refreshFiles } = useApp();
  const [targetId, setTargetId] = useState('root');
  const [failed, setFailed] = useState<FailedMove[]>([]);
  const [submitting, setSubmitting] = useState(false);

  const [destName, setDestName] = useState('我的文件');
  const [moveRootIds] = useState(() => selectionRoots(ids, state));
  const [original] = useState(
    () => new Map(state.files.filter((f) => ids.includes(f.id)).map((f) => [f.id, f])),
  );

  const handleConfirm = async () => {
    if (submitting || ids.includes(targetId)) return;
    setSubmitting(true);
    setFailed([]);
    const idsToTry = failed.length > 0 ? failed.map((f) => f.id) : moveRootIds;
    const failures: FailedMove[] = [];
    const succeeded: string[] = [];
    for (const id of idsToTry) {
      const file = state.files.find((f) => f.id === id) ?? original.get(id);
      if (!file) continue;
      try {
        await api.files.patch(id, { parent_id: targetId }, file.etag);
        succeeded.push(id);
      } catch (err) {
        failures.push({ id, name: file.name, message: formatApiErrorMessage(err) });
      }
    }
    if (succeeded.length > 0) {
      await refreshFiles();
      set('selectedIds', new Set<string>());
    }
    if (failures.length > 0) {
      setFailed(failures);
      toast(
        `以下项目移动失败：${failures.map((f) => `${f.name}（${f.message}）`).join('、')}`,
        'error',
      );
      setSubmitting(false);
      return;
    }
    toast(`已移动 ${idsToTry.length} 项到「${destName}」`, 'success');
    setSubmitting(false);
    closeModal();
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <div className="min-w-0 truncate text-base font-semibold md-text">
          移动 {failed.length || moveRootIds.length} 项到「{destName}」
        </div>
        <button
          type="button"
          data-close-modal
          aria-label="关闭"
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="px-6 py-3">
        <FolderPicker
          value={targetId}
          onChange={(id, name) => {
            setTargetId(id);
            setDestName(name);
          }}
          excludeIds={ids}
          disabled={submitting}
        />
      </div>
      {failed.length > 0 ? (
        <div
          role="alert"
          className="mx-6 mb-2 rounded-[12px] px-3 py-2 text-[12px] mp-status-error"
        >
          <div className="font-semibold">部分项目移动失败</div>
          <ul className="mt-1 space-y-0.5">
            {failed.map((f) => (
              <li key={f.id} className="break-words">
                {f.name}：{f.message}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      <div className="flex items-center justify-end gap-2 px-6 pb-6 pt-3">
        <button
          type="button"
          data-close-modal
          onClick={closeModal}
          className="md-btn-text md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold"
        >
          取消
        </button>
        <button
          type="button"
          id="confirm-move-btn"
          disabled={submitting}
          aria-busy={submitting}
          onClick={() => void handleConfirm()}
          className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold disabled:opacity-60"
        >
          {submitting ? '移动中...' : failed.length > 0 ? '重试失败项' : '确认移动'}
        </button>
      </div>
    </>
  );
}

export function useFileContextMenu() {
  const { set, patch, openMenu, openModal, goNav } = useApp();
  const { trashItems, copyItems } = useFileActions();

  return useCallback(
    (file: FileItem, x: number, y: number) => {
      set('inspectedId', file.id);
      const items: MenuItem[] = [];
      if (file.type === 'folder') {
        items.push({
          icon: 'folder-open',
          label: '打开目录',
          onClick: () => {
            goNav('files');
            patch({ currentFolderId: file.id, selectedIds: new Set<string>(), inspectedId: null });
          },
        });
      } else {
        items.push({
          icon: 'eye',
          label: '在线预览',
          onClick: () => openModal(<PreviewDialog file={file} />),
        });
        items.push({
          icon: 'link-2',
          label: '获取直链',
          onClick: () => openModal(<DirectLinks file={file} />),
        });
        items.push({
          icon: 'download',
          label: '下载',
          onClick: () => triggerDownload(file.id),
        });
      }
      items.push(
        {
          icon: 'share-2',
          label: '创建分享',
          onClick: () => openModal(<ShareDialog file={file} />),
        },
        {
          icon: 'tags',
          label: '管理分类',
          onClick: () => openModal(<ClassifyDialog ids={[file.id]} />),
        },
        { icon: 'copy', label: '创建副本', onClick: () => void copyItems([file.id]) },
        {
          icon: 'folder-input',
          label: '移动到...',
          onClick: () => openModal(<MoveDialog ids={[file.id]} />),
        },
        { icon: 'pencil', label: '重命名', onClick: () => openModal(<RenameDialog file={file} />) },
        {
          icon: 'panel-right',
          label: '查看详情',
          onClick: () => patch({ inspectedId: file.id, inspectorOpen: true }),
        },
      );
      items.push({
        icon: 'trash-2',
        label: '移至回收站',
        onClick: () => void trashItems([file.id]),
        danger: true,
        divider: true,
      });
      openMenu(x, y, items);
    },
    [set, patch, openMenu, openModal, goNav, copyItems, trashItems],
  );
}
