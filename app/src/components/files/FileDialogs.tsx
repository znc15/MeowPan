import { ClassifyDialog } from '../../features/Categories';
import ShareExpiry from '../../features/ShareExpiry';
import { MoveDialog } from './DestinationDialog';
import { DirectLinks } from './FileExtras';
import FilePreview from './FilePreview';
import Select from '../ui/Select';
import { useCallback, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { api, apiUrl, ApiError, formatApiErrorMessage } from '../../lib/api';
import { mapShareDTO, useApp } from '../../lib/store';
import { ShareForm, ViewSubmissions, type ShareTarget } from '../../features/ShareCollection';
import type { FileItem, MenuItem, Share } from '../../lib/types';
import { Icon } from '../ui/Icon';
import { useFileActions, useOperationFeedback } from './fileUtils';
import { isNonChineseLocale } from '../../lib/appearance';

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
      decoding="async"
      draggable={false}
      className={className}
      onError={() => setFailedId(imageId)}
    />
  );
}

export function PreviewDialog({ file }: { file: FileItem }) {
  const { openModal } = useApp();
  return (
    <FilePreview
      file={file}
      onShare={(current) => openModal(<ShareDialog file={current} />)}
      onLinks={(current) => openModal(<DirectLinks file={current} />)}
    />
  );
}

function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

export function ShareDialog(props: { file: FileItem } | { files: FileItem[] }) {
  const {
    state: { workspacePrefs: defaults, locale },
    toast,
    closeModal,
    refreshCounts,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [usePwd, setUsePwd] = useState(defaults.share_code);
  const [pwd, setPwd] = useState('');
  const [expiry, setExpiry] = useState(String(defaults.share_days));
  const [minimum, setMinimum] = useState('');
  const [expiryError, setExpiryError] = useState('');
  const dateInput = useRef<HTMLInputElement>(null);
  const [result, setResult] = useState<Share | null>(null);
  const [copyFailed, setCopyFailed] = useState(false);
  const linkInputRef = useRef<HTMLInputElement>(null);
  const files = 'file' in props ? [props.file] : props.files;
  const requestCreated = en ? 'File request created' : '收集链接已创建';

  const handleSubmit = async (target: ShareTarget) => {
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
    const code = pwd.trim();
    const created = await api.shares.create({
      ...target,
      auto_password: usePwd && !code,
      password: usePwd && code ? code : undefined,
      ...(expiresAt ? { expires_at: expiresAt } : { expires_in_days: Number(expiry) }),
    });
    setResult(mapShareDTO(created));
    await refreshCounts();
    toast(created.upload_only ? requestCreated : en ? 'Link created' : '分享链接已创建', 'success');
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
    const combined = result.password
      ? `${result.url}\n${en ? 'Access code: ' : '提取码：'}${result.password}`
      : result.url;
    return (
      <>
        <div className="flex items-center justify-between px-6 pt-5 pb-2">
          <div>
            <h2
              id="share-result-title"
              data-upload-only={result.uploadOnly || undefined}
              className="text-lg font-semibold md-text"
            >
              {result.uploadOnly ? requestCreated : en ? 'Link created' : '分享已创建'}
            </h2>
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
            <div className="mb-1.5 flex items-center justify-between gap-2">
              <label
                htmlFor="share-result-url"
                title={result.uploadOnly ? result.fileName : undefined}
                className="truncate text-[12px] font-medium md-text-variant"
              >
                {result.uploadOnly ? (
                  <>
                    <span className="sr-only">{en ? 'Request link for ' : '收集链接：'}</span>
                    {result.fileName}
                  </>
                ) : en ? (
                  'Share link'
                ) : (
                  '分享链接'
                )}
              </label>
              {result.uploadOnly && <ViewSubmissions share={result} />}
            </div>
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
          {result.password ? (
            <div>
              <div className="mb-1.5 flex items-center justify-between gap-2">
                <label
                  htmlFor="share-result-code"
                  className="text-[12px] font-medium md-text-variant"
                >
                  {en ? 'Access code' : '提取码'}
                </label>
                <span className="mp-status-info rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                  {en ? 'Viewable in Shares' : '可在我的分享查看'}
                </span>
              </div>
              <div className="flex items-center gap-2">
                <input
                  id="share-result-code"
                  type="text"
                  readOnly
                  value={result.password}
                  onFocus={(e) => e.currentTarget.select()}
                  className="md-sheet md-text h-10 min-w-0 flex-1 rounded-[10px] px-3 text-[15px] font-semibold"
                />
                <button
                  type="button"
                  onClick={() =>
                    void copyValue(result.password, en ? 'Code copied' : '提取码已复制')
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
            {result.password && (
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
    <ShareForm files={files} onCreate={handleSubmit}>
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
        <input
          id="share-pwd-input"
          aria-label={en ? 'Access code' : '提取码'}
          type="text"
          value={pwd}
          maxLength={16}
          placeholder={en ? 'Leave blank to generate a code' : '留空则自动生成'}
          onChange={(e) => setPwd(e.target.value)}
          className="mp-input"
        />
      </div>
      <div className="flex items-center justify-between gap-3">
        <label htmlFor="share-expire-select" className="font-medium md-text">
          {en ? 'Expires after' : '有效期'}
        </label>
        <Select
          id="share-expire-select"
          label={en ? 'Expires after' : '有效期'}
          value={expiry}
          onChange={(value) => {
            setExpiry(value);
            setExpiryError('');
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
            }}
          />
          {expiryError && (
            <span id="share-expiry-error" role="alert" className="text-[var(--rx-red-11)]">
              {expiryError}
            </span>
          )}
        </div>
      )}
    </ShareForm>
  );
}

export function RenameDialog({ file }: { file: FileItem }) {
  const { state, closeModal, refreshFiles } = useApp();
  const notify = useOperationFeedback();
  const en = isNonChineseLocale(state.locale);
  const [name, setName] = useState(file.name);
  const [error, setError] = useState('');
  const [conflict, setConflict] = useState<'name' | 'version' | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting) return;
    const nextName = name.trim();
    if (!nextName) {
      setError(en ? 'Enter a new name' : '请输入新名称');
      return;
    }
    setSubmitting(true);
    setError('');
    setConflict(null);
    const current = state.files.find((f) => f.id === file.id);
    const etag = current?.etag ?? file.etag;
    try {
      const updated = await api.files.patch(file.id, { display_name: nextName }, etag);
      await refreshFiles();
      closeModal();
      notify(en ? 'Renamed' : '已更新名称', updated.operation_id);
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
        <div className="text-lg font-semibold md-text">{en ? 'Rename' : '重命名'}</div>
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
      <form onSubmit={submit} className="space-y-4 px-6 pb-6 pt-2">
        <div>
          <label
            htmlFor="rename-input"
            className="mb-1.5 block text-xs font-medium md-text-variant"
          >
            {en ? 'New name' : '新名称'}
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
            {en ? 'Refresh files' : '刷新文件列表'}
          </button>
        ) : null}
        <div className="flex items-center justify-end gap-2">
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
            {submitting ? (en ? 'Saving…' : '保存中…') : en ? 'Save' : '保存'}
          </button>
        </div>
      </form>
    </>
  );
}

export { MoveDialog };

export function useFileContextMenu() {
  const { state, set, patch, openMenu, openModal, goNav } = useApp();
  const canDownload = state.features.download_enabled;
  const canLink = canDownload && state.features.public_share_enabled !== false;
  const en = isNonChineseLocale(state.locale);
  const { trashItems, duplicateFile, downloadFile, downloadZip } = useFileActions();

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
          label: canLink ? '获取直链' : en ? 'Manage links' : '管理直链',
          onClick: () => openModal(<DirectLinks file={file} />),
        });
      }
      if (canDownload) {
        const folder = file.type === 'folder';
        items.push({
          icon: 'download',
          label: folder ? (en ? 'Download ZIP' : '打包下载') : en ? 'Download' : '下载',
          onClick: () => (folder ? downloadZip([file]) : downloadFile(file)),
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
        {
          icon: 'copy',
          label: en ? 'Duplicate' : '创建副本',
          onClick: () => void duplicateFile(file),
        },
        {
          icon: 'folder-plus',
          label: en ? 'Copy to…' : '复制到…',
          onClick: () => openModal(<MoveDialog ids={[file.id]} copy />),
        },
        {
          icon: 'folder-input',
          label: en ? 'Move to…' : '移动到…',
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
    [
      set,
      patch,
      openMenu,
      openModal,
      goNav,
      duplicateFile,
      trashItems,
      downloadFile,
      downloadZip,
      canDownload,
      canLink,
      en,
    ],
  );
}
