import { DirectLinks } from './FileExtras';
import DirectoryLinks from '../../features/DirectoryLinks';
import FileApps, { isZip } from '../../features/FileApps';
import PolicyActions from '../../features/PolicyActions';
import { useEffect, useLayoutEffect, useState, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import {
  api,
  apiUrl,
  requestData,
  formatApiErrorMessage,
  type FileDetailDTO,
  type NodeDTO,
} from '../../lib/api';
import { useAction, useResource } from '../../lib/resources';
import { Confirm, Notice, Popup } from '../ui/Common';
import Pagination, { usePagination } from '../ui/Pagination';
import Spinner from '../ui/Spinner';
import { useApp } from '../../lib/store';
import { folderPath } from '../../lib/browse';
import { messages, type Locale } from '../../lib/i18n';
import { formatBytes, getFileMeta } from '../../lib/format';
import { FOLDER_COLORS, FOLDER_EMOJIS } from '../../lib/fixtures';
import { Icon } from '../ui/Icon';
import { getFolderVisual, useFileActions, useOperationFeedback } from './fileUtils';
import { FileImagePreview, PreviewDialog, RenameDialog, ShareDialog } from './FileDialogs';
import './inspector-panel.css';

type InspectorTabId = 'details' | 'versions' | 'activity';

const presetTags = ['置顶', '重要', '归档', '公开'];

interface FileDetail extends FileDetailDTO {
  policy?: VersionPolicy;
}

function formatTime(iso?: string | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function formatGBDecimal(bytes: number): string {
  if (!Number.isFinite(bytes)) return '暂无数据';
  return `${(bytes / 1e9).toFixed(2)} GB`;
}

function useIsWide(): boolean {
  const [wide, setWide] = useState(() => {
    if (typeof window === 'undefined') return true;
    return window.matchMedia('(min-width: 1280px)').matches;
  });
  useEffect(() => {
    const mq = window.matchMedia('(min-width: 1280px)');
    const onChange = () => setWide(mq.matches);
    onChange();
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);
  return wide;
}

async function copyText(value: string): Promise<boolean> {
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

export default function InspectorPanel() {
  const { downloadZip } = useFileActions();
  const { state, set, toast, openModal, refreshFiles } = useApp();
  const notify = useOperationFeedback();
  const isWide = useIsWide();
  const en = state.locale === 'en-US';
  const t = messages[state.locale];
  const closeLabel = en ? 'Close details' : '关闭详情面板';
  const item = state.files.find((f) => f.id === state.inspectedId) || null;
  const inspectedId = state.inspectedId;
  const [loaded, setDetail] = useState<FileDetail | null>(null);
  const detail = loaded?.node.id === inspectedId ? loaded : null;
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [detailReload, setDetailReload] = useState(0);
  const [newTag, setNewTag] = useState('');
  const [busy, setBusy] = useState(false);

  useLayoutEffect(() => {
    document.getElementById('inspector')?.scrollTo(0, 0);
  }, [inspectedId]);

  useEffect(() => {
    let cancelled = false;
    const timer = window.setTimeout(() => {
      if (cancelled) return;
      if (!inspectedId) {
        setDetail(null);
        setDetailError(null);
        setLoadingDetail(false);
        return;
      }
      setLoadingDetail(true);
      setDetailError(null);
      void (async () => {
        try {
          const [res, policy] = await Promise.all([
            api.files.get(inspectedId, 1),
            requestData<VersionPolicy>(
              '/api/v1/files/' + encodeURIComponent(inspectedId) + '/version-policy',
            ).catch(() => undefined),
          ]);
          if (!cancelled) {
            const current = policy?.version === res.node.version;
            setDetail({ ...res, policy: current ? policy : undefined });
            if (!current)
              setDetailError(
                policy
                  ? en
                    ? 'Version changed. Refresh to continue.'
                    : '版本已变化，请刷新'
                  : en
                    ? 'Could not load version settings'
                    : '读取版本设置失败',
              );
          }
        } catch (err) {
          if (!cancelled) {
            setDetail(null);
            setDetailError(formatApiErrorMessage(err));
          }
        } finally {
          if (!cancelled) setLoadingDetail(false);
        }
      })();
    }, 0);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [inspectedId, detailReload, item?.version, en]);

  const expires = detail?.policy?.dav_locked_until;
  useEffect(() => {
    if (!expires) return;
    const timer = window.setTimeout(
      () => setDetailReload((n) => n + 1),
      Math.max(1000, Date.parse(expires) - Date.now() + 100),
    );
    return () => window.clearTimeout(timer);
  }, [expires]);

  useEffect(() => {
    if (isWide) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      if (document.querySelector('#modal-root:not(.hidden)')) return;
      set('inspectorOpen', false);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [isWide, set]);

  const detailNav =
    state.nav === 'files' ||
    state.nav === 'images' ||
    state.nav === 'docs' ||
    state.nav === 'media';

  const effectiveTab: InspectorTabId =
    item && item.type === 'folder' && state.inspectorTab === 'versions'
      ? 'details'
      : state.inspectorTab;
  useEffect(() => {
    if (item && item.type === 'folder' && state.inspectorTab === 'versions') {
      set('inspectorTab', 'details');
    }
  }, [item, state.inspectorTab, set]);

  // ---- No-item / non-file-page overview -------------------------------------------------
  if (!item || !detailNav) {
    const totalSize = state.files.reduce((acc, f) => acc + (f.size || 0), 0);
    const pageName =
      state.nav === 'files' && state.currentFolderId !== 'root'
        ? folderPath(state.currentFolderId, state.filePage).at(-1)?.name
        : messages[state.locale].nav[state.nav];

    const content = (
      <>
        <div className="mb-4 flex h-9 items-center justify-between">
          <span className="text-[15px] font-semibold md-text">页面概览</span>
          <button
            type="button"
            onClick={() => set('inspectorOpen', false)}
            aria-label={closeLabel}
            className="md-btn-text md-ripple flex h-8 w-8 items-center justify-center rounded-[9px]"
          >
            <Icon name="x" className="h-4 w-4" />
          </button>
        </div>
        <div className="md-container mb-4 rounded-[16px] p-5 text-center">
          <div
            className="mx-auto mb-3 flex h-12 w-12 items-center justify-center rounded-[12px]"
            style={{
              backgroundColor: 'var(--md-primary-container)',
              color: 'var(--md-on-primary-container)',
            }}
          >
            <Icon name="hard-drive" className="h-6 w-6" />
          </div>
          <div className="text-[15px] font-semibold md-text">{pageName}</div>
          {detailNav ? (
            <div className="tabular-nums mt-1 text-[12px] md-text-variant">
              {state.filePage
                ? `共 ${state.filePage.total} 项 / 本页 ${totalSize ? formatBytes(totalSize) : '0 B'}`
                : '暂无数据'}
            </div>
          ) : null}
        </div>
        <div className="md-container space-y-2.5 rounded-[16px] p-4 text-[13px]">
          <div className="flex justify-between gap-2">
            <span className="md-text-variant">默认存储节点</span>
            <span className="min-w-0 text-right [overflow-wrap:anywhere] font-semibold md-text">
              {state.defaultPolicy}
            </span>
          </div>
          <div className="flex justify-between gap-2">
            <span className="md-text-variant">存储用量</span>
            <span className="tabular-nums font-semibold md-text">
              {formatGBDecimal(state.quotaUsedBytes)} / {formatGBDecimal(state.quotaLimitBytes)}
            </span>
          </div>
          {state.authenticated && state.inspectorOpen ? (
            <HistoryUsage key={state.quotaUsedBytes} />
          ) : null}
          <div className="flex justify-between gap-2">
            <span className="md-text-variant">可用存储策略</span>
            <span className="font-semibold md-text">
              {state.policies.filter((p) => p.enabled !== false).length} 个
            </span>
          </div>
        </div>
      </>
    );

    if (isWide) return content;
    if (!detailNav || !state.inspectorOpen) return null;
    return createPortal(
      <div
        className="fixed inset-0 z-40 xl:hidden"
        role="dialog"
        aria-modal="true"
        aria-label="页面概览"
      >
        <div
          className="mp-backdrop-fade absolute inset-0 bg-black/40"
          onClick={() => set('inspectorOpen', false)}
        />
        <aside className="md-sheet mp-inspector-drawer">{content}</aside>
      </div>,
      document.body,
    );
  }

  // ---- Selected file/folder detail ------------------------------------------------------
  const meta = getFileMeta(item.type);
  const fv = item.type === 'folder' ? getFolderVisual(item) : null;
  const node = detail?.node;
  const tags = item.tags ?? [];
  const customTags = tags.filter((tag) => !presetTags.includes(tag));
  const customMeta = item.customMeta || {};
  const etag = node?.etag ?? item.etag;
  const sha256 = detail?.node.sha256 || (item.hash && item.hash !== '—' ? item.hash : '');
  const policyName = node?.policy_name || item.policy;
  const displaySize = node?.size_bytes ?? String(item.size);
  const mimeType = node?.mime_type || item.mimeType;
  const folder = item.type === 'folder';
  const zip = isZip(item);
  const title = folder ? (en ? 'Folder details' : '文件夹详情') : en ? 'File details' : '文件详情';
  const locked = node ? node.locked : Boolean(item.locked);
  const starred = node ? node.starred : Boolean(item.starred);
  const starLabel = starred ? (en ? 'Unstar' : '取消星标') : en ? 'Star' : '加星标';
  const lockedText = en ? 'Locked' : '已锁定';
  const unlockedText = en ? 'Unlocked' : '正常';
  const davText = en ? 'WebDAV lock' : 'WebDAV 已锁定';
  const lockLabel = expires
    ? (en ? 'WebDAV locked until ' : 'WebDAV 锁定至 ') + formatTime(expires)
    : locked
      ? en
        ? 'Unlock'
        : '解除锁定'
      : en
        ? 'Lock'
        : '锁定文件';
  const typeLabel = zip
    ? en
      ? 'ZIP archive'
      : 'ZIP 压缩包'
    : en
      ? {
          folder: 'Folder',
          image: 'Image',
          pdf: 'PDF',
          doc: 'Document',
          code: 'Code / config',
          video: 'Media',
          archive: 'Archive',
        }[item.type]
      : meta.label;

  const versions = detail
    ? detail.versions.slice().sort((a, b) => b.version_no - a.version_no)
    : [];

  const tabs: Array<{ id: InspectorTabId; label: string }> = [
    { id: 'details', label: en ? 'Properties' : '属性' },
    {
      id: 'versions',
      label: (en ? 'Versions' : '版本') + (detail ? ' (' + versions.length + ')' : ''),
    },
    { id: 'activity', label: en ? 'Activity' : '动态' },
  ];

  const patchItem = async (body: Parameters<typeof api.files.patch>[1], okMessage?: string) => {
    if (busy) return false;
    setBusy(true);
    try {
      const updated = await api.files.patch(item.id, body, etag);
      await refreshFiles();
      setDetailReload((n) => n + 1);
      if (okMessage) notify(okMessage, updated.operation_id);
      return true;
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const toggleTag = async (tag: string) => {
    const next = tags.includes(tag) ? tags.filter((t) => t !== tag) : [...tags, tag];
    await patchItem(
      { tags: next },
      tags.includes(tag) ? `已移除标签：${tag}` : `已添加标签：${tag}`,
    );
  };

  const handleAddTag = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const tag = newTag.trim();
    if (!tag) return;
    if (tags.includes(tag)) {
      setNewTag('');
      return;
    }
    const ok = await patchItem({ tags: [...tags, tag] }, `已添加标签：${tag}`);
    if (ok) setNewTag('');
  };

  const removeMeta = async (key: string) => {
    const next = { ...customMeta };
    delete next[key];
    await patchItem({ custom_meta: next }, '已删除自定义属性');
  };

  const chooseFolderColor = async (colorId: string) => {
    await patchItem({ folder_color: colorId });
  };

  const chooseFolderEmoji = async (emoji: string) => {
    await patchItem({ folder_emoji: emoji });
  };

  const toggleLock = async () => {
    const next = !locked;
    await patchItem(
      { locked: next },
      next ? (en ? 'Locked' : '已锁定文件') : en ? 'Unlocked' : '已解除锁定',
    );
  };

  const toggleStar = async () => {
    const next = !starred;
    await patchItem(
      { starred: next },
      next ? (en ? 'Starred' : '已加星标') : en ? 'Unstarred' : '已取消星标',
    );
  };

  const handleCopyHash = async () => {
    if (!sha256) return;
    const ok = await copyText(sha256);
    toast(
      ok
        ? en
          ? 'SHA-256 copied'
          : '已复制 SHA-256'
        : en
          ? 'Copy failed. Select the value to copy it.'
          : '复制失败，请手动选择复制',
      ok ? 'success' : 'error',
    );
  };

  const goIntoFolder = (folderId: string) => {
    set('currentFolderId', folderId);
    set('selectedIds', new Set<string>());
    set('inspectedId', null);
  };

  const visual = fv ?? meta;
  const fileIcon = (
    <div className={'mp-inspector-icon ' + visual.bg + ' ' + visual.text}>
      {fv?.emoji ? <span>{fv.emoji}</span> : <Icon name={meta.icon} className="h-6 w-6" />}
    </div>
  );
  const content = (
    <div className="mp-inspector">
      <div className="mp-inspector-heading">
        <h2>{title}</h2>
        <button
          type="button"
          data-action="star"
          data-id={item.id}
          title={starLabel}
          aria-label={starLabel}
          aria-pressed={starred}
          disabled={busy}
          onClick={() => void toggleStar()}
        >
          <Icon name="star" className={starred ? 'fill-current text-[var(--rx-amber-11)]' : ''} />
        </button>
        <button
          type="button"
          data-action="rename"
          data-id={item.id}
          title={en ? 'Rename' : '重命名'}
          aria-label={en ? 'Rename' : '重命名'}
          onClick={() => openModal(<RenameDialog file={item} />)}
        >
          <Icon name="pencil" />
        </button>
        <button
          type="button"
          id="close-inspector-inner"
          onClick={() => set('inspectorOpen', false)}
          aria-label={closeLabel}
          title={closeLabel}
        >
          <Icon name="x" />
        </button>
      </div>
      <div className="mp-inspector-identity">
        {item.type === 'image' ? (
          <div className="mp-inspector-image">
            <FileImagePreview
              file={item}
              className="h-full w-full object-contain"
              fallback={fileIcon}
            />
          </div>
        ) : (
          fileIcon
        )}
        <div className="min-w-0 select-text">
          <h3>{item.name}</h3>
          <div className="mp-inspector-summary">
            <span>{typeLabel}</span>
            {!folder && <span className="tabular-nums">{versionSize(displaySize)}</span>}
          </div>
        </div>
      </div>

      {zip && <FileApps key={item.id} file={item} />}
      <div className="mp-inspector-actions">
        {folder ? (
          <button type="button" data-open-folder={item.id} onClick={() => goIntoFolder(item.id)}>
            <Icon name="folder-open" />
            {en ? 'Open' : '打开目录'}
          </button>
        ) : (
          !zip && (
            <button
              type="button"
              data-action="preview"
              data-id={item.id}
              onClick={() => openModal(<PreviewDialog file={item} />)}
            >
              <Icon name="eye" />
              {en ? 'Preview' : '预览'}
            </button>
          )
        )}
        {folder && state.features.download_enabled && (
          <button type="button" data-download-folder={item.id} onClick={() => downloadZip([item])}>
            <Icon name="download-cloud" />
            {en ? 'Download ZIP' : '打包下载'}
          </button>
        )}
        {!folder && state.features.download_enabled && (
          <a href={api.files.downloadUrl(item.id)} download={item.name}>
            <Icon name="download" />
            {t.home.download}
          </a>
        )}
        <button
          type="button"
          data-action="share"
          data-id={item.id}
          onClick={() => openModal(<ShareDialog file={item} />)}
        >
          <Icon name="share-2" />
          {en ? 'Share' : '分享'}
        </button>
        {folder ? (
          <DirectoryLinks file={item} />
        ) : (
          <button type="button" onClick={() => openModal(<DirectLinks file={item} />)}>
            <Icon name="link-2" />
            {en ? 'Direct link' : '获取直链'}
          </button>
        )}
      </div>

      <div className="mp-inspector-tabs">
        {tabs.map((tab) =>
          folder && tab.id === 'versions' ? null : (
            <button
              key={tab.id}
              type="button"
              data-insp-tab={tab.id}
              aria-pressed={effectiveTab === tab.id}
              onClick={() => set('inspectorTab', tab.id)}
            >
              {tab.label}
            </button>
          ),
        )}
      </div>

      {detailError ? (
        <div
          role="alert"
          className="mp-status-error mb-3 flex items-center justify-between gap-2 rounded-[10px] px-3 py-2 text-[12px]"
        >
          <span className="min-w-0 break-words">{detailError}</span>
          <button
            type="button"
            onClick={() => setDetailReload((n) => n + 1)}
            className="shrink-0 rounded-[7px] px-2 py-1 text-[12px] font-semibold underline"
          >
            {en ? 'Retry' : '重试'}
          </button>
        </div>
      ) : null}

      <div className="mp-inspector-body" key={item.id + '-' + effectiveTab}>
        {effectiveTab === 'details' ? (
          <>
            {!zip && <FileApps file={item} />}
            <div className="mp-inspector-properties">
              <dl>
                <div>
                  <dt>{en ? 'Storage policy' : '存储策略'}</dt>
                  <dd>{policyName}</dd>
                </div>
                {mimeType && (
                  <div>
                    <dt>{en ? 'MIME type' : 'MIME 类型'}</dt>
                    <dd>{mimeType}</dd>
                  </div>
                )}
                <div>
                  <dt>{en ? 'Status' : '文件状态'}</dt>
                  <dd>
                    <button
                      type="button"
                      data-toggle-lock={item.id}
                      title={lockLabel}
                      aria-label={lockLabel}
                      disabled={busy || !!expires}
                      onClick={() => void toggleLock()}
                      className={locked || expires ? 'mp-status-warn' : 'md-btn-text'}
                    >
                      <Icon name={locked || expires ? 'lock' : 'unlock'} className="h-3.5 w-3.5" />
                      {expires ? davText : locked ? lockedText : unlockedText}
                    </button>
                  </dd>
                </div>
              </dl>
              <dl className="mp-inspector-dates">
                <div>
                  <dt>{t.sort.updatedAt}</dt>
                  <dd>
                    <FileTime iso={node?.updated_at} fallback={item.updatedAt} />
                  </dd>
                </div>
                <div>
                  <dt>{en ? 'Created' : '创建时间'}</dt>
                  <dd>
                    <FileTime iso={node?.created_at} fallback={item.createdAt} />
                  </dd>
                </div>
              </dl>
              {!folder && (
                <div className="mp-inspector-hash">
                  {sha256 ? (
                    <>
                      <details>
                        <summary>
                          <Icon name="chevron-right" className="h-4 w-4" />
                          SHA-256
                        </summary>
                        <code className="select-all break-all text-[12px]">{sha256}</code>
                      </details>
                      <button
                        type="button"
                        data-copy-hash={sha256}
                        onClick={() => void handleCopyHash()}
                        className="md-btn-text"
                        aria-label={en ? 'Copy SHA-256' : '复制 SHA-256'}
                      >
                        <Icon name="copy" className="h-3.5 w-3.5" />
                        {en ? 'Copy' : '复制'}
                      </button>
                    </>
                  ) : (
                    <div className="flex justify-between py-2 md-text-variant">
                      SHA-256 <span>{en ? 'Pending' : '待计算'}</span>
                    </div>
                  )}
                </div>
              )}
            </div>
            <PolicyActions file={item} />

            {item.type === 'folder' ? (
              <div className="mt-4">
                <div className="mb-2 text-[12px] font-semibold md-text-variant">
                  {en ? 'Folder color and icon' : '目录配色与图标'}
                </div>
                <div className="mb-2 flex flex-wrap items-center gap-1.5">
                  {FOLDER_COLORS.map((c) => (
                    <button
                      key={c.id}
                      type="button"
                      data-folder-color={c.id}
                      data-id={item.id}
                      disabled={busy}
                      aria-label={en ? 'Folder color: ' + c.id : `目录配色 ${c.label}`}
                      onClick={() => void chooseFolderColor(c.id)}
                      className={`flex h-7 w-7 items-center justify-center rounded-[8px] border-[0.5px] disabled:opacity-60 ${
                        (item.folderColor || 'amber') === c.id
                          ? 'border-[var(--md-primary)] ring-2 ring-[var(--md-primary-container)]'
                          : 'md-border-subtle'
                      }`}
                    >
                      <span className="h-4 w-4 rounded-[5px]" style={{ backgroundColor: c.hex }} />
                    </button>
                  ))}
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  {FOLDER_EMOJIS.map((em) => (
                    <button
                      key={em}
                      type="button"
                      data-folder-emoji={em}
                      data-id={item.id}
                      disabled={busy}
                      aria-label={
                        em
                          ? (en ? 'Folder icon ' : '目录图标 ') + em
                          : en
                            ? 'Default folder icon'
                            : '默认文件夹图标'
                      }
                      onClick={() => void chooseFolderEmoji(em)}
                      className={`md-chip flex h-7 w-7 items-center justify-center rounded-[8px] text-[13px] disabled:opacity-60 ${
                        (item.folderEmoji || '') === em ? 'active' : ''
                      }`}
                    >
                      {em || <Icon name="folder" className="h-4 w-4" />}
                    </button>
                  ))}
                </div>
              </div>
            ) : null}

            <div className="mt-4">
              <div className="mb-2 text-[12px] font-semibold md-text-variant">
                {en ? 'Tags' : '标签'}
              </div>
              <div className="flex flex-wrap gap-1.5">
                {presetTags.map((tag) => {
                  const has = tags.includes(tag);
                  return (
                    <button
                      key={tag}
                      type="button"
                      data-toggle-tag={tag}
                      data-id={item.id}
                      disabled={busy}
                      onClick={() => void toggleTag(tag)}
                      className={`md-chip rounded-[8px] px-2.5 py-1 text-[12px] font-medium disabled:opacity-60 ${
                        has ? 'active' : ''
                      }`}
                    >
                      {has ? '✓ ' : '+ '}
                      {tag}
                    </button>
                  );
                })}
              </div>
              {customTags.length > 0 ? (
                <div className="mt-2 flex flex-wrap gap-1.5">
                  {customTags.map((tag) => (
                    <button
                      key={tag}
                      type="button"
                      disabled={busy}
                      onClick={() => void toggleTag(tag)}
                      className="md-chip active rounded-[8px] px-2.5 py-1 text-[12px] font-medium disabled:opacity-60"
                      aria-label={(en ? 'Remove tag ' : '移除标签 ') + tag}
                    >
                      {tag} ×
                    </button>
                  ))}
                </div>
              ) : null}
              <form
                onSubmit={(e) => void handleAddTag(e)}
                className="mt-2 flex items-center gap-1.5"
              >
                <input
                  type="text"
                  value={newTag}
                  onChange={(e) => setNewTag(e.target.value)}
                  placeholder={en ? 'Add a tag' : '添加自定义标签'}
                  aria-label={en ? 'Add a tag' : '添加自定义标签'}
                  className="mp-hairline md-container-low md-text h-9 min-w-0 flex-1 rounded-[8px] px-2.5 text-[12px]"
                />
                <button
                  type="submit"
                  disabled={busy || !newTag.trim()}
                  className="md-btn-tonal h-9 shrink-0 rounded-[8px] px-3 text-[12px] font-semibold disabled:opacity-50"
                >
                  {en ? 'Add' : '添加'}
                </button>
              </form>
            </div>

            <div className="mt-4">
              <div className="mb-2 flex items-center justify-between">
                <span className="text-[12px] font-semibold md-text-variant">
                  {en ? 'Custom properties' : '自定义属性'}
                </span>
                <button
                  type="button"
                  data-add-meta={item.id}
                  onClick={() =>
                    openModal(
                      <AddMetaDialog fileId={item.id} etag={etag} customMeta={customMeta} />,
                    )
                  }
                  className="text-[12px] font-semibold hover:underline"
                  style={{ color: 'var(--md-primary)' }}
                >
                  {en ? '+ Add property' : '+ 添加属性'}
                </button>
              </div>
              <div className="space-y-1.5">
                {Object.entries(customMeta).length ? (
                  Object.entries(customMeta).map(([mk, mv]) => (
                    <div
                      key={mk}
                      className="md-container flex items-center justify-between gap-2 rounded-[9px] px-2.5 py-1.5 text-[12px]"
                    >
                      <button
                        type="button"
                        data-search-meta={mv}
                        title={en ? 'Search by value' : '点击按此属性值搜索'}
                        onClick={() => {
                          set('search', mv);
                          toast(`已按属性值筛选：${mv}`);
                        }}
                        className="grid min-w-0 gap-0.5 text-left hover:underline"
                      >
                        <span className="text-[12px] md-text-variant">{mk}:</span>
                        <span className="font-semibold md-text">{mv}</span>
                      </button>
                      <button
                        type="button"
                        data-del-meta-key={mk}
                        data-id={item.id}
                        disabled={busy}
                        title={en ? 'Delete property' : '删除属性'}
                        aria-label={(en ? 'Delete property ' : '删除属性 ') + mk}
                        onClick={() => void removeMeta(mk)}
                        className="md-text-variant flex h-8 w-8 shrink-0 items-center justify-center hover:text-[var(--rx-red-11)] disabled:opacity-50"
                      >
                        <Icon name="x" className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  ))
                ) : (
                  <div className="text-[12px] md-text-variant">
                    {en ? 'No custom properties' : '暂无自定义属性'}
                  </div>
                )}
              </div>
            </div>
          </>
        ) : !detail ? (
          loadingDetail || !detailError ? (
            <Spinner label={t.loading} />
          ) : null
        ) : effectiveTab === 'versions' ? (
          <VersionHistory
            detail={detail}
            versions={versions}
            reload={() => setDetailReload((n) => n + 1)}
          />
        ) : (
          <ActivityHistory key={detail.node.version} initial={detail} />
        )}
      </div>
    </div>
  );

  if (isWide) return content;
  if (!state.inspectorOpen) return null;
  return createPortal(
    <div
      className="fixed inset-0 z-40 xl:hidden"
      role="dialog"
      aria-modal="true"
      aria-label={title}
    >
      <div
        className="mp-backdrop-fade absolute inset-0 bg-black/40"
        onClick={() => set('inspectorOpen', false)}
      />
      <aside className="md-sheet mp-inspector-drawer">{content}</aside>
    </div>,
    document.body,
  );
}

function ActivityHistory({ initial }: { initial: FileDetail }) {
  const { state } = useApp();
  const en = state.locale === 'en-US';
  const [selection, setSelection] = useState<{ initial: FileDetail; data: FileDetailDTO }>();
  const history = selection?.initial === initial ? selection.data : initial;
  const action = useAction();
  if (!history.activities.length)
    return (
      <div className="md-container rounded-[12px] p-4 text-center text-[12px] md-text-variant">
        {en ? 'No activity' : '暂无动态记录'}
      </div>
    );
  return (
    <div className="space-y-2.5">
      <Pagination
        page={history.page ?? 1}
        pages={history.pages ?? 1}
        total={history.total}
        disabled={action.busy}
        onChange={(page) =>
          void action.run(async () => {
            const data = await api.files.get(initial.node.id, page);
            setSelection({ initial, data });
          }, '')
        }
      />
      <Notice error={action.error} />
      {history.activities.map((act) => (
        <div
          key={act.id}
          className="md-container flex items-start gap-2.5 rounded-[12px] p-3 text-[12px]"
        >
          <div
            className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-[8px] md-sheet"
            style={{
              color:
                act.level === 'error'
                  ? 'var(--rx-red-11)'
                  : act.level === 'warn'
                    ? 'var(--rx-amber-11)'
                    : 'var(--md-primary)',
            }}
          >
            <Icon
              name={
                act.level === 'error'
                  ? 'alert-circle'
                  : act.level === 'warn'
                    ? 'alert-triangle'
                    : 'activity'
              }
              className="h-3.5 w-3.5"
            />
          </div>
          <div className="min-w-0 flex-1">
            <div className="break-words font-medium leading-snug md-text">
              {versionActions[act.action]?.[state.locale] ?? act.action}
            </div>
            <div className="mt-0.5 tabular-nums text-[12px] md-text-variant">
              {formatTime(act.occurred_at)} {act.actor_role || ''}
              {act.error_code ? ` / ${act.error_code}` : ''}
            </div>
          </div>
        </div>
      ))}
    </div>
  );
}

function FileTime({ iso, fallback }: { iso?: string; fallback: string }) {
  const value = iso ? formatTime(iso) : fallback;
  const [date, time] = value.split(' ');
  return (
    <time dateTime={iso} className="tabular-nums">
      {date || '—'} {time && <strong>{time}</strong>}
    </time>
  );
}

interface VersionPolicy {
  version: number;
  history_limit: number;
  history_count: number;
  history_bytes: string;
  dav_locked_until: string | null;
}

const versionActions: Record<string, Record<Locale, string>> = {
  'file.rename': { 'zh-CN': '重命名', 'en-US': 'Renamed' },
  'file.move': { 'zh-CN': '移动', 'en-US': 'Moved' },
  'file.undo': { 'zh-CN': '撤销更改', 'en-US': 'Change undone' },
  'file.update': { 'zh-CN': '更新属性', 'en-US': 'Properties updated' },
  'file.upload': { 'zh-CN': '上传文件', 'en-US': 'Uploaded' },
  'file.copy': { 'zh-CN': '复制文件', 'en-US': 'Copied' },
  'file.trash': { 'zh-CN': '移至回收站', 'en-US': 'Moved to trash' },
  'trash.restore': { 'zh-CN': '还原文件', 'en-US': 'Restored' },
  'folder.create': { 'zh-CN': '创建文件夹', 'en-US': 'Folder created' },
  'file.markdown.create': { 'zh-CN': '创建文档', 'en-US': 'Document created' },
  'file.edit': { 'zh-CN': '编辑文件', 'en-US': 'Edited' },
  'file.restore_version': { 'zh-CN': '恢复历史版本', 'en-US': 'Version restored' },
  'file.version_policy': { 'zh-CN': '更新历史版本保留设置', 'en-US': 'Version retention updated' },
  'file.dav_lock': { 'zh-CN': 'WebDAV 锁定', 'en-US': 'Locked via WebDAV' },
  'file.dav_unlock': { 'zh-CN': 'WebDAV 解锁', 'en-US': 'Unlocked via WebDAV' },
};

function versionSize(raw: string) {
  const size = Number(raw);
  return size < 1024 ? size + ' B' : formatBytes(size);
}

const loadHistoryUsage = () =>
  requestData<{ history_bytes: string; history_count: number }>('/api/v1/auth/me/version-usage');

function HistoryUsage() {
  const usage = useResource(loadHistoryUsage);
  return (
    <div className="flex justify-between gap-2">
      <span className="md-text-variant">其中历史版本</span>
      {usage.error ? (
        <button type="button" onClick={usage.reload} className="md-btn-text">
          重试
        </button>
      ) : (
        <span className="tabular-nums font-semibold md-text">
          {usage.data ? versionSize(usage.data.history_bytes) : '…'}
        </span>
      )}
    </div>
  );
}

function RetentionDialog({
  name,
  versions,
  limit,
  save,
}: {
  name: string;
  versions: FileDetail['versions'];
  limit: number;
  save: (next: number) => Promise<void>;
}) {
  const { closeModal } = useApp();
  const [value, setValue] = useState(String(limit));
  const next = Number(value);
  const valid = value !== '' && Number.isInteger(next) && next >= 0 && next <= 100;
  const expired = valid ? versions.slice(next + 1) : [];
  const released = expired.reduce((sum, row) => sum + Number(row.size_bytes), 0);
  const action = useAction();
  return (
    <Popup title="历史版本保留设置">
      <form
        className="space-y-4 text-[13px]"
        onSubmit={(event) => {
          event.preventDefault();
          if (valid && next !== limit)
            void action.run(() => save(next), '已更新保留设置', closeModal);
        }}
      >
        <p className="break-all font-semibold md-text">{name}</p>
        <label className="flex items-center justify-between gap-2">
          保留最近的历史版本
          <span className="flex items-center gap-2">
            <input
              aria-label="保留数量"
              type="number"
              className="md-container md-text h-9 w-20 rounded-[8px] px-3"
              min={0}
              max={100}
              required
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
            个
          </span>
        </label>
        {valid && next === 0 ? <p className="md-text-variant">以后仅保留当前版本。</p> : null}
        {expired.length ? (
          <p role="status" className="text-[var(--rx-amber-11)]">
            将永久删除最早的 {expired.length} 个历史版本，释放 {versionSize(String(released))}。
          </p>
        ) : null}
        <Notice error={action.error} />
        <div className="mp-end">
          <button type="button" className="mp-text" onClick={closeModal}>
            取消
          </button>
          <button
            type="submit"
            disabled={!valid || action.busy || next === limit}
            className={expired.length ? 'mp-danger' : 'md-btn-filled h-9 rounded-[10px] px-4'}
          >
            {action.busy ? '保存中…' : expired.length ? '确认删除并保存' : '保存'}
          </button>
        </div>
      </form>
    </Popup>
  );
}

function VersionHistory({
  detail,
  versions,
  reload,
}: {
  detail: FileDetail;
  versions: FileDetail['versions'];
  reload: () => void;
}) {
  const { state, openModal, refreshFiles, refreshUser, toast } = useApp();
  const en = state.locale === 'en-US';
  const { node, policy } = detail;
  const versionPage = usePagination(versions, 5, node.id);
  const base = '/api/v1/files/' + encodeURIComponent(node.id);
  const headers = { 'If-Match': String(node.version) };
  const writable = !!policy && !node.locked && !policy.dav_locked_until;
  const refresh = async () => {
    reload();
    await Promise.all([refreshFiles(), refreshUser()]);
  };
  const configure = () => {
    if (!policy) return;
    openModal(
      <RetentionDialog
        name={node.display_name}
        versions={versions}
        limit={policy.history_limit}
        save={async (next) => {
          await requestData<VersionPolicy>(base + '/version-policy', {
            method: 'PUT',
            headers,
            body: { history_limit: next },
          });
          await refresh();
        }}
      />,
    );
  };
  const restore = (v: FileDetail['versions'][number]) => {
    if (!policy) return;
    const trimmed = Math.max(0, versions.length - policy.history_limit);
    const warning = trimmed ? '将永久删除最早的 ' + trimmed + ' 个历史版本。' : '';
    openModal(
      <Confirm
        title={'恢复 v' + v.version_no}
        detail={'“' + node.display_name + '”将使用此版本的内容创建新版本。' + warning}
        action={async () => {
          const restored = await requestData<NodeDTO>(
            base + '/versions/' + encodeURIComponent(v.id) + '/restore',
            { method: 'POST', headers },
          );
          versionPage.setPage(1);
          await refresh();
          toast('已恢复为 v' + restored.version, 'success');
        }}
      />,
    );
  };
  return (
    <div className="space-y-3 text-[12px]">
      {policy ? (
        <div className="flex items-center justify-between gap-2">
          <span className="md-text-variant">
            {en
              ? 'Previous versions: ' + policy.history_count + ' / '
              : policy.history_count + ' 个历史版本，'}
            {versionSize(policy.history_bytes)}
          </span>
          <button
            type="button"
            className="md-btn-text h-8 shrink-0 rounded-[8px] px-2 font-semibold disabled:opacity-60"
            onClick={configure}
            disabled={!writable}
          >
            {policy.history_limit
              ? en
                ? 'Keep ' + policy.history_limit
                : '保留 ' + policy.history_limit + ' 个'
              : en
                ? 'Current only'
                : '仅保留当前'}
          </button>
        </div>
      ) : null}
      {policy?.dav_locked_until || node.locked ? (
        <div className="mp-status-warn flex items-center justify-between gap-2 rounded-[8px] px-3 py-2">
          <span>
            {policy?.dav_locked_until
              ? (en ? 'WebDAV locked until ' : 'WebDAV 锁定至 ') +
                formatTime(policy.dav_locked_until)
              : en
                ? 'File locked'
                : '文件已锁定'}
          </span>
          <button type="button" className="font-semibold" onClick={reload}>
            {en ? 'Refresh' : '刷新'}
          </button>
        </div>
      ) : null}
      {versions.length === 0 ? (
        <p className="md-text-variant">{en ? 'No versions' : '暂无版本记录'}</p>
      ) : null}
      <Pagination
        page={versionPage.page}
        pages={versionPage.pages}
        onChange={versionPage.setPage}
      />
      {versionPage.items.map((v) => (
        <section key={v.id} className="md-container space-y-2 rounded-[12px] p-3">
          <div className="flex items-center justify-between gap-2">
            <span className="flex min-w-0 items-center gap-2 font-semibold md-text">
              <span className="font-mono">v{v.version_no}</span>
              {v.id === versions[0].id ? (
                <span className="rounded-[6px] bg-[var(--md-primary-container)] px-1.5 py-0.5 text-[var(--md-on-primary-container)]">
                  {en ? 'Current' : '当前版本'}
                </span>
              ) : null}
            </span>
            <span className="tabular-nums md-text-variant">{versionSize(v.size_bytes)}</span>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-1 tabular-nums md-text-variant">
            <time dateTime={v.created_at}>{formatTime(v.created_at)}</time>
            {v.note.startsWith('restore:') ? (
              <span>
                {en ? 'Restored from v' : '恢复自 v'}
                {v.note.slice(8)}
              </span>
            ) : null}
          </div>
          <div className="flex items-start justify-between gap-1">
            {v.sha256 ? (
              <details className="min-w-0 flex-1 md-text-variant">
                <summary className="cursor-pointer py-2">SHA-256</summary>
                <code className="select-all break-all">{v.sha256}</code>
              </details>
            ) : (
              <span />
            )}
            {state.features.download_enabled ? (
              <a
                className="md-btn-text inline-flex h-8 shrink-0 items-center rounded-[8px] px-2 font-semibold"
                href={apiUrl(base + '/versions/' + encodeURIComponent(v.id) + '/download')}
                download={node.display_name}
                aria-label={(en ? 'Download v' : '下载 v') + v.version_no}
              >
                {messages[state.locale].home.download}
              </a>
            ) : null}
            {v.id !== versions[0].id ? (
              <button
                type="button"
                className="md-btn-tonal h-8 shrink-0 rounded-[8px] px-3 font-semibold disabled:opacity-50"
                disabled={!writable}
                onClick={() => restore(v)}
                aria-label={(en ? 'Restore v' : '恢复 v') + v.version_no}
              >
                {en ? 'Restore' : '恢复'}
              </button>
            ) : null}
          </div>
        </section>
      ))}
    </div>
  );
}

function AddMetaDialog({
  fileId,
  etag,
  customMeta,
}: {
  fileId: string;
  etag?: string;
  customMeta: Record<string, string>;
}) {
  const { closeModal, toast, refreshFiles } = useApp();
  const [keyName, setKeyName] = useState('');
  const [value, setValue] = useState('');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const handleSubmit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting) return;
    const k = keyName.trim();
    const v = value.trim();
    if (!k || !v) {
      setError('请填写属性名和属性值');
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      await api.files.patch(fileId, { custom_meta: { ...customMeta, [k]: v } }, etag);
      await refreshFiles();
      closeModal();
      toast(`已添加属性 ${k}: ${v}`, 'success');
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-3">
        <div className="text-[16px] font-bold md-text">添加自定义属性</div>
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
      <form onSubmit={(e) => void handleSubmit(e)} className="space-y-3 px-6 pb-6">
        <div>
          <label htmlFor="meta-k-in" className="mb-1 block text-[12px] font-medium md-text-variant">
            属性名
          </label>
          <input
            id="meta-k-in"
            required
            placeholder="例如：project / client"
            value={keyName}
            onChange={(e) => setKeyName(e.target.value)}
            className="md-container md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
          />
        </div>
        <div>
          <label htmlFor="meta-v-in" className="mb-1 block text-[12px] font-medium md-text-variant">
            属性值
          </label>
          <input
            id="meta-v-in"
            required
            placeholder="例如：Q4-Launch"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            className="md-container md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
          />
        </div>
        {error ? (
          <div role="alert" className="text-[12px]" style={{ color: 'var(--rx-red-11)' }}>
            {error}
          </div>
        ) : null}
        <div className="flex justify-end gap-2 pt-2">
          <button
            type="button"
            data-close-modal
            className="md-btn-text h-9 rounded-[10px] px-4 text-[13px] font-semibold"
            onClick={closeModal}
          >
            取消
          </button>
          <button
            type="submit"
            disabled={submitting}
            className="md-btn-filled md-ripple h-9 rounded-[10px] px-4 text-[13px] font-semibold disabled:opacity-60"
          >
            {submitting ? '保存中...' : '保存属性'}
          </button>
        </div>
      </form>
    </>
  );
}
