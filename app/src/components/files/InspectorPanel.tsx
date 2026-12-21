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
import { Notice, Popup } from '../ui/Common';
import Pagination, { usePagination } from '../ui/Pagination';
import Spinner from '../ui/Spinner';
import { useApp } from '../../lib/store';
import { isNonChineseLocale, pickLocale } from '../../lib/appearance';
import { folderPath } from '../../lib/browse';
import { messages } from '../../lib/i18n';
import { formatBytes, getItemVisualMeta, isAudioFile, type FileMeta } from '../../lib/format';
import type { FileItem } from '../../lib/types';
import { FOLDER_COLORS, FOLDER_EMOJIS } from '../../lib/fixtures';
import { Icon } from '../ui/Icon';
import { getFolderVisual, useFileActions, useOperationFeedback } from './fileUtils';
import { FileImagePreview, PreviewDialog, RenameDialog, ShareDialog } from './FileDialogs';
import './inspector-panel.css';
import { inspectorCopy, presetTags } from './inspectorLocale';

type InspectorTabId = 'details' | 'versions' | 'activity';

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

function formatGBDecimal(bytes: number, noData: string): string {
  if (!Number.isFinite(bytes)) return noData;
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

function mediaThumbnailUrl(file: Pick<FileItem, 'id' | 'version'>) {
  return apiUrl(
    '/api/v1/files/' +
      encodeURIComponent(file.id) +
      '/thumbnail?v=' +
      encodeURIComponent(String(file.version ?? 1)),
  );
}

function AudioCoverInspector({ file, meta }: { file: FileItem; meta: FileMeta }) {
  const coverKey = `${file.id}:${file.version ?? 1}`;
  const [cover, setCover] = useState<{ key: string; status: 'loaded' | 'error' } | null>(null);
  const status = cover?.key === coverKey ? cover.status : 'loading';

  const fallback = (
    <div className="flex h-full w-full items-center justify-center bg-[var(--rx-purple-2)]">
      <div
        className={`flex h-16 w-16 items-center justify-center rounded-2xl border-[0.5px] border-[var(--rx-purple-6)] ${meta.bg} ${meta.text}`}
      >
        <Icon name="music" className="h-8 w-8" />
      </div>
    </div>
  );

  if (status === 'error') return fallback;

  return (
    <div className="relative h-full w-full">
      {status !== 'loaded' && fallback}
      <img
        key={coverKey}
        src={mediaThumbnailUrl(file)}
        alt={file.name}
        loading="lazy"
        decoding="async"
        draggable={false}
        className={`absolute inset-0 h-full w-full object-contain transition-opacity duration-[200ms] ease-out motion-reduce:transition-none ${
          status === 'loaded' ? 'opacity-100' : 'opacity-0'
        }`}
        onLoad={() => setCover({ key: coverKey, status: 'loaded' })}
        onError={() => setCover({ key: coverKey, status: 'error' })}
      />
    </div>
  );
}

function VideoCoverInspector({ file, meta }: { file: FileItem; meta: FileMeta }) {
  const coverKey = `${file.id}:${file.version ?? 1}`;
  const [cover, setCover] = useState<{ key: string; status: 'loaded' | 'error' } | null>(null);
  const status = cover?.key === coverKey ? cover.status : 'loading';

  const fallback = (
    <div className="flex h-full w-full items-center justify-center">
      <div
        className={`flex h-16 w-16 items-center justify-center rounded-2xl ${meta.bg} ${meta.text}`}
      >
        <Icon name={meta.icon} className="h-8 w-8" />
      </div>
    </div>
  );

  if (status === 'error') return fallback;

  return (
    <div className="relative h-full w-full">
      {status !== 'loaded' && fallback}
      <img
        key={coverKey}
        src={mediaThumbnailUrl(file)}
        alt={file.name}
        loading="lazy"
        decoding="async"
        draggable={false}
        className={`absolute inset-0 h-full w-full object-cover transition-opacity duration-[200ms] ease-out motion-reduce:transition-none ${
          status === 'loaded' ? 'opacity-100' : 'opacity-0'
        }`}
        onLoad={() => setCover({ key: coverKey, status: 'loaded' })}
        onError={() => setCover({ key: coverKey, status: 'error' })}
      />
      {status === 'loaded' && (
        <span
          aria-hidden="true"
          data-video-play-badge
          className="pointer-events-none absolute left-2 top-2 z-[1] flex h-7 w-7 items-center justify-center rounded-full border-[0.5px] border-white/25 bg-black/60 text-white backdrop-blur-[2px]"
        >
          <Icon name="play" className="h-3.5 w-3.5 translate-x-[0.5px] fill-current" />
        </span>
      )}
    </div>
  );
}

export default function InspectorPanel() {
  const { downloadFile, downloadZip } = useFileActions();
  const { state, set, toast, openModal, refreshFiles } = useApp();
  const notify = useOperationFeedback();
  const isWide = useIsWide();
  const en = isNonChineseLocale(state.locale);
  const locale = state.locale;
  const t = pickLocale(locale, messages);
  const copy = pickLocale(locale, inspectorCopy);
  const closeLabel = copy.closeDetails;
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
                  ? pickLocale(locale, inspectorCopy).versionChanged
                  : pickLocale(locale, inspectorCopy).policyLoadError,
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
  }, [inspectedId, detailReload, item?.version, locale]);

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
    const noData = t.noData;
    const totalSize = state.files.reduce((acc, f) => acc + (f.size || 0), 0);
    const pageName =
      state.nav === 'files' && state.currentFolderId !== 'root'
        ? folderPath(state.currentFolderId, state.filePage).at(-1)?.name
        : t.nav[state.nav];

    const content = (
      <div data-inspector-overview>
        <div className="mb-4 flex h-9 items-center justify-between">
          <span className="text-[15px] font-semibold md-text">{copy.overview}</span>
          <button
            type="button"
            onClick={() => set('inspectorOpen', false)}
            aria-label={copy.closeOverview}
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
          <div className="min-w-0 text-[15px] font-semibold [overflow-wrap:anywhere] md-text">
            {pageName}
          </div>
          {detailNav ? (
            <div className="tabular-nums mt-1 text-[12px] md-text-variant">
              {state.filePage
                ? copy.pageSummary(state.filePage.total, totalSize ? formatBytes(totalSize) : '0 B')
                : noData}
            </div>
          ) : null}
        </div>
        <div className="md-container space-y-2.5 rounded-[16px] p-4 text-[13px]">
          <div className="flex justify-between gap-2">
            <span className="md-text-variant">{copy.defaultPolicy}</span>
            <span className="min-w-0 text-right [overflow-wrap:anywhere] font-semibold md-text">
              {state.defaultPolicy}
            </span>
          </div>
          <div className="flex justify-between gap-2">
            <span className="md-text-variant">{copy.storageUsage}</span>
            <span className="tabular-nums text-right font-semibold md-text">
              {formatGBDecimal(state.quotaUsedBytes, noData)} /{' '}
              {formatGBDecimal(state.quotaLimitBytes, noData)}
            </span>
          </div>
          {state.authenticated && state.inspectorOpen ? (
            <HistoryUsage key={state.quotaUsedBytes} />
          ) : null}
          <div className="flex justify-between gap-2">
            <span className="md-text-variant">{copy.availablePolicies}</span>
            <span className="font-semibold md-text">
              {copy.policyCount(state.policies.filter((p) => p.enabled !== false).length)}
            </span>
          </div>
        </div>
      </div>
    );

    if (isWide) return content;
    if (!detailNav || !state.inspectorOpen) return null;
    return createPortal(
      <div
        className="fixed inset-0 z-40 xl:hidden"
        role="dialog"
        aria-modal="true"
        aria-label={copy.overview}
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
  const meta = getItemVisualMeta(item);
  const audio = item.type !== 'folder' && isAudioFile(item);
  const fv = item.type === 'folder' ? getFolderVisual(item) : null;
  const node = detail?.node;
  const tags = item.tags ?? [];
  const customTags = tags.filter((tag) => !presetTags.some((preset) => preset.value === tag));
  const customMeta = item.customMeta || {};
  const etag = item.etag ?? node?.etag;
  const sha256 = detail?.node.sha256 || (item.hash && item.hash !== '—' ? item.hash : '');
  const policyName = node?.policy_name || item.policy;
  const displaySize = node?.size_bytes ?? String(item.size);
  const mimeType = node?.mime_type || item.mimeType;
  const folder = item.type === 'folder';
  const zip = isZip(item);
  const title = folder ? copy.folderDetails : copy.fileDetails;
  const locked = node ? node.locked : Boolean(item.locked);
  const starred = node ? node.starred : Boolean(item.starred);
  const starLabel = starred ? copy.unstar : copy.star;
  const lockedText = copy.locked;
  const unlockedText = copy.unlocked;
  const davText = copy.davLocked;
  const lockLabel = expires
    ? copy.lockUntil(formatTime(expires))
    : locked
      ? copy.unlock
      : copy.lockFile;
  const typeLabel = audio
    ? en
      ? 'Audio'
      : '音频'
    : (copy.typeLabels[zip ? 'zip' : item.type] ?? copy.typeLabels.file);

  const versions = detail
    ? detail.versions.slice().sort((a, b) => b.version_no - a.version_no)
    : [];

  const tabs: Array<{ id: InspectorTabId; label: string }> = [
    { id: 'details', label: copy.tabProperties },
    {
      id: 'versions',
      label: copy.tabVersions + (detail ? ' (' + versions.length + ')' : ''),
    },
    { id: 'activity', label: copy.tabActivity },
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

  const toggleTag = async (tag: string, label = tag) => {
    const next = tags.includes(tag) ? tags.filter((t) => t !== tag) : [...tags, tag];
    await patchItem(
      { tags: next },
      tags.includes(tag) ? copy.tagRemoved(label) : copy.tagAdded(label),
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
    const ok = await patchItem({ tags: [...tags, tag] }, copy.tagAdded(tag));
    if (ok) setNewTag('');
  };

  const removeMeta = async (key: string) => {
    const next = { ...customMeta };
    delete next[key];
    await patchItem({ custom_meta: next }, copy.metaRemoved);
  };

  const chooseFolderColor = async (colorId: string) => {
    await patchItem({ folder_color: colorId });
  };

  const chooseFolderEmoji = async (emoji: string) => {
    await patchItem({ folder_emoji: emoji });
  };

  const toggleLock = async () => {
    const next = !locked;
    await patchItem({ locked: next }, next ? copy.lockedDone : copy.unlockedDone);
  };

  const toggleStar = async () => {
    const next = !starred;
    await patchItem({ starred: next }, next ? copy.starredDone : copy.unstarredDone);
  };

  const handleCopyHash = async () => {
    if (!sha256) return;
    const ok = await copyText(sha256);
    toast(ok ? copy.hashCopied : copy.hashCopyFailed, ok ? 'success' : 'error');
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
          title={copy.rename}
          aria-label={copy.rename}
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
        ) : audio ? (
          <div className="mp-inspector-image">
            <AudioCoverInspector file={item} meta={meta} />
          </div>
        ) : item.type === 'video' ? (
          <div className="mp-inspector-image">
            <VideoCoverInspector file={item} meta={meta} />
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
            {copy.openFolder}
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
              {copy.preview}
            </button>
          )
        )}
        {folder && state.features.download_enabled && (
          <button type="button" data-download-folder={item.id} onClick={() => downloadZip([item])}>
            <Icon name="download-cloud" />
            {copy.downloadZip}
          </button>
        )}
        {!folder && state.features.download_enabled && (
          <a
            href={api.files.downloadUrl(item.id)}
            download={item.name}
            onClick={(event) => {
              event.preventDefault();
              downloadFile(item);
            }}
          >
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
          {copy.share}
        </button>
        {folder ? (
          <DirectoryLinks file={item} />
        ) : (
          <button
            type="button"
            data-action="direct-link"
            data-id={item.id}
            onClick={() => openModal(<DirectLinks file={item} />)}
          >
            <Icon name="link-2" />
            {copy.directLink}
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
            {copy.retry}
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
                  <dt>{copy.storagePolicy}</dt>
                  <dd>{policyName || '—'}</dd>
                </div>
                {mimeType && (
                  <div>
                    <dt>{copy.mimeType}</dt>
                    <dd>{mimeType}</dd>
                  </div>
                )}
                <div>
                  <dt>{copy.status}</dt>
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
                  <dt>{copy.created}</dt>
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
                        aria-label={copy.copyHashAria}
                      >
                        <Icon name="copy" className="h-3.5 w-3.5" />
                        {copy.copy}
                      </button>
                    </>
                  ) : (
                    <div className="mp-inspector-hash-pending flex justify-between py-2 md-text-variant">
                      SHA-256 <span>{copy.hashPending}</span>
                    </div>
                  )}
                </div>
              )}
            </div>
            <PolicyActions file={item} />

            {item.type === 'folder' ? (
              <div className="mt-4" data-inspector-section="folder-visual">
                <div className="mb-2 text-[12px] font-semibold md-text-variant">
                  {copy.folderVisualTitle}
                </div>
                <div className="mb-2 flex flex-wrap items-center gap-1.5">
                  {FOLDER_COLORS.map((c) => (
                    <button
                      key={c.id}
                      type="button"
                      data-folder-color={c.id}
                      data-id={item.id}
                      disabled={busy}
                      aria-label={copy.folderColorAria(c.id, c.label)}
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
                      aria-label={em ? copy.folderIconAria(em) : copy.defaultFolderIcon}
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

            <div className="mt-4" data-inspector-section="tags">
              <div className="mb-2 text-[12px] font-semibold md-text-variant">{copy.tagsTitle}</div>
              <div className="mp-inspector-tags">
                {presetTags.map((tag) => {
                  const has = tags.includes(tag.value);
                  const label = en ? tag.en : tag.zh;
                  return (
                    <button
                      key={tag.value}
                      type="button"
                      data-toggle-tag={tag.value}
                      data-id={item.id}
                      disabled={busy}
                      aria-pressed={has}
                      onClick={() => void toggleTag(tag.value, label)}
                      className={`mp-inspector-tag md-chip rounded-[8px] disabled:opacity-60 ${
                        has ? 'active' : ''
                      }`}
                    >
                      {has ? '✓ ' : '+ '}
                      {label}
                    </button>
                  );
                })}
              </div>
              {customTags.length > 0 ? (
                <div className="mp-inspector-tags mt-2">
                  {customTags.map((tag) => (
                    <button
                      key={tag}
                      type="button"
                      disabled={busy}
                      onClick={() => void toggleTag(tag)}
                      className="mp-inspector-tag md-chip active rounded-[8px] disabled:opacity-60"
                      aria-label={copy.removeTagAria(tag)}
                    >
                      {tag} ×
                    </button>
                  ))}
                </div>
              ) : null}
              <form onSubmit={(e) => void handleAddTag(e)} className="mt-2 flex items-center gap-2">
                <input
                  type="text"
                  value={newTag}
                  onChange={(e) => setNewTag(e.target.value)}
                  placeholder={copy.addTagPlaceholder}
                  aria-label={copy.addTagPlaceholder}
                  className="mp-hairline md-container-low md-text h-9 min-w-0 flex-1 rounded-[8px] px-2.5 text-[12px]"
                />
                <button
                  type="submit"
                  disabled={busy || !newTag.trim()}
                  className="md-btn-tonal h-9 shrink-0 rounded-[8px] px-3 text-[12px] font-semibold disabled:opacity-50"
                >
                  {copy.add}
                </button>
              </form>
            </div>

            <div className="mt-4" data-inspector-section="meta">
              <div className="mb-2 flex items-center justify-between gap-2">
                <span className="text-[12px] font-semibold md-text-variant">
                  {copy.customProperties}
                </span>
                <button
                  type="button"
                  data-add-meta={item.id}
                  onClick={() =>
                    openModal(
                      <AddMetaDialog fileId={item.id} etag={etag} customMeta={customMeta} />,
                    )
                  }
                  className="shrink-0 text-[12px] font-semibold hover:underline"
                  style={{ color: 'var(--md-primary)' }}
                >
                  {copy.addProperty}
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
                        title={copy.searchMetaTitle}
                        onClick={() => {
                          set('search', mv);
                          toast(copy.filterMeta(mv));
                        }}
                        className="grid min-w-0 flex-1 gap-0.5 text-left hover:underline"
                      >
                        <span className="min-w-0 text-[12px] [overflow-wrap:anywhere] md-text-variant">
                          {mk}:
                        </span>
                        <span className="min-w-0 font-semibold [overflow-wrap:anywhere] md-text">
                          {mv}
                        </span>
                      </button>
                      <button
                        type="button"
                        data-del-meta-key={mk}
                        data-id={item.id}
                        disabled={busy}
                        title={copy.deletePropertyTitle}
                        aria-label={copy.deletePropertyAria(mk)}
                        onClick={() => void removeMeta(mk)}
                        className="md-text-variant flex h-8 w-8 shrink-0 items-center justify-center hover:text-[var(--rx-red-11)] disabled:opacity-50"
                      >
                        <Icon name="x" className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  ))
                ) : (
                  <div className="text-[12px] md-text-variant">{copy.noCustomProperties}</div>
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
  const copy = pickLocale(state.locale, inspectorCopy);
  const [selection, setSelection] = useState<{ initial: FileDetail; data: FileDetailDTO }>();
  const history = selection?.initial === initial ? selection.data : initial;
  const action = useAction();
  if (!history.activities.length)
    return (
      <div className="md-container rounded-[12px] p-4 text-center text-[12px] md-text-variant">
        {copy.noActivity}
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
              {copy.activityActions[act.action] ?? act.action}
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

function versionSize(raw: string) {
  const size = Number(raw);
  return size < 1024 ? size + ' B' : formatBytes(size);
}

const loadHistoryUsage = () =>
  requestData<{ history_bytes: string; history_count: number }>('/api/v1/auth/me/version-usage');

function HistoryUsage() {
  const { state } = useApp();
  const copy = pickLocale(state.locale, inspectorCopy);
  const usage = useResource(loadHistoryUsage);
  return (
    <div className="flex justify-between gap-2">
      <span className="md-text-variant">{copy.historyUsage}</span>
      {usage.error ? (
        <button type="button" onClick={usage.reload} className="md-btn-text">
          {copy.retry}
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
  const { state, closeModal } = useApp();
  const copy = pickLocale(state.locale, inspectorCopy);
  const [value, setValue] = useState(String(limit));
  const next = Number(value);
  const valid = value !== '' && Number.isInteger(next) && next >= 0 && next <= 100;
  const expired = valid ? versions.slice(next + 1) : [];
  const released = expired.reduce((sum, row) => sum + Number(row.size_bytes), 0);
  const action = useAction();
  return (
    <Popup title={copy.retentionTitle}>
      <form
        className="space-y-4 text-[13px]"
        onSubmit={(event) => {
          event.preventDefault();
          if (valid && next !== limit)
            void action.run(() => save(next), copy.retentionSaved, closeModal);
        }}
      >
        <p className="break-all font-semibold md-text">{name}</p>
        <label className="mp-inspector-retention-row">
          <span className="min-w-0">{copy.retentionLabel}</span>
          <span className="flex shrink-0 items-center gap-2">
            <input
              aria-label={copy.retentionAria}
              type="number"
              className="md-container md-text h-9 w-20 rounded-[8px] px-3 tabular-nums"
              min={0}
              max={100}
              required
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
            <span className="md-text-variant">{copy.retentionSuffix}</span>
          </span>
        </label>
        {value !== '' && !valid ? (
          <p role="alert" className="text-[12px] text-[var(--rx-red-11)]">
            {copy.retentionInvalid}
          </p>
        ) : null}
        {valid && next === 0 ? (
          <p className="text-[12px] md-text-variant">{copy.retentionZero}</p>
        ) : null}
        {expired.length ? (
          <p role="status" className="text-[12px] text-[var(--rx-amber-11)]">
            {copy.retentionWarning(expired.length, versionSize(String(released)))}
          </p>
        ) : null}
        <Notice error={action.error} />
        <div className="mp-end">
          <button type="button" className="mp-text" onClick={closeModal}>
            {copy.cancel}
          </button>
          <button
            type="submit"
            disabled={!valid || action.busy || next === limit}
            className={expired.length ? 'mp-danger' : 'md-btn-filled h-9 rounded-[10px] px-4'}
          >
            {action.busy ? copy.saving : expired.length ? copy.deleteAndSave : copy.save}
          </button>
        </div>
      </form>
    </Popup>
  );
}

function RestoreConfirm({
  title,
  detail,
  onConfirm,
}: {
  title: string;
  detail: string;
  onConfirm: () => Promise<void>;
}) {
  const { state, closeModal } = useApp();
  const copy = pickLocale(state.locale, inspectorCopy);
  const action = useAction();
  return (
    <Popup title={title}>
      <p className="min-w-0 break-words">{detail}</p>
      <Notice error={action.error} />
      <div className="mp-end">
        <button type="button" className="mp-text" onClick={closeModal}>
          {copy.cancel}
        </button>
        <button
          type="button"
          className="mp-danger"
          disabled={action.busy}
          onClick={() => void action.run(onConfirm, '', closeModal)}
        >
          {action.busy ? copy.saving : copy.restore}
        </button>
      </div>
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
  const copy = pickLocale(state.locale, inspectorCopy);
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
    openModal(
      <RestoreConfirm
        title={copy.restoreTitle(v.version_no)}
        detail={copy.restoreDetail(node.display_name, v.version_no, trimmed)}
        onConfirm={async () => {
          const restored = await requestData<NodeDTO>(
            base + '/versions/' + encodeURIComponent(v.id) + '/restore',
            { method: 'POST', headers },
          );
          versionPage.setPage(1);
          await refresh();
          toast(copy.restoredToast(restored.version), 'success');
        }}
      />,
    );
  };
  return (
    <div className="mp-inspector-versions space-y-3 text-[12px]">
      {policy ? (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="min-w-0 md-text-variant">
            {copy.versionsSummary(policy.history_count, versionSize(policy.history_bytes))}
          </span>
          <button
            type="button"
            className="md-btn-text h-8 shrink-0 rounded-[8px] px-2 font-semibold disabled:opacity-60"
            onClick={configure}
            disabled={!writable}
          >
            {policy.history_limit ? copy.keepLimit(policy.history_limit) : copy.keepCurrent}
          </button>
        </div>
      ) : null}
      {policy?.dav_locked_until || node.locked ? (
        <div className="mp-status-warn flex flex-wrap items-center justify-between gap-2 rounded-[8px] px-3 py-2">
          <span className="min-w-0">
            {policy?.dav_locked_until
              ? copy.davLockedUntil(formatTime(policy.dav_locked_until))
              : copy.fileLocked}
          </span>
          <button type="button" className="font-semibold" onClick={reload}>
            {copy.refresh}
          </button>
        </div>
      ) : null}
      {versions.length === 0 ? <p className="md-text-variant">{copy.noVersions}</p> : null}
      <Pagination
        page={versionPage.page}
        pages={versionPage.pages}
        onChange={versionPage.setPage}
      />
      {versionPage.items.map((v) => (
        <section
          key={v.id}
          className="mp-inspector-version md-container space-y-2 rounded-[12px] p-3"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="flex min-w-0 items-center gap-2 font-semibold md-text">
              <span className="font-mono">v{v.version_no}</span>
              {v.id === versions[0].id ? (
                <span className="rounded-[6px] bg-[var(--md-primary-container)] px-1.5 py-0.5 text-[var(--md-on-primary-container)]">
                  {copy.currentVersion}
                </span>
              ) : null}
            </span>
            <span className="tabular-nums md-text-variant">{versionSize(v.size_bytes)}</span>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-1 tabular-nums md-text-variant">
            <time dateTime={v.created_at}>{formatTime(v.created_at)}</time>
            {v.note.startsWith('restore:') ? (
              <span>{copy.restoredFrom(v.note.slice(8))}</span>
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
                aria-label={copy.downloadAria(v.version_no)}
              >
                {copy.download}
              </a>
            ) : null}
            {v.id !== versions[0].id ? (
              <button
                type="button"
                className="md-btn-tonal h-8 shrink-0 rounded-[8px] px-3 font-semibold disabled:opacity-50"
                disabled={!writable}
                onClick={() => restore(v)}
                aria-label={copy.restoreAria(v.version_no)}
              >
                {copy.restore}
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
  const { state, closeModal, toast, refreshFiles } = useApp();
  const copy = pickLocale(state.locale, inspectorCopy);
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
      setError(copy.metaRequired);
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      await api.files.patch(fileId, { custom_meta: { ...customMeta, [k]: v } }, etag);
      await refreshFiles();
      closeModal();
      toast(copy.metaSaved(k, v), 'success');
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-3">
        <div className="min-w-0 break-words text-[16px] font-bold md-text">{copy.addMetaTitle}</div>
        <button
          type="button"
          data-close-modal
          aria-label={copy.close}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 shrink-0 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <form onSubmit={(e) => void handleSubmit(e)} className="space-y-3 px-6 pb-6">
        <div>
          <label htmlFor="meta-k-in" className="mb-1 block text-[12px] font-medium md-text-variant">
            {copy.propertyName}
          </label>
          <input
            id="meta-k-in"
            required
            placeholder={copy.propertyNamePlaceholder}
            value={keyName}
            onChange={(e) => setKeyName(e.target.value)}
            className="md-container md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
          />
        </div>
        <div>
          <label htmlFor="meta-v-in" className="mb-1 block text-[12px] font-medium md-text-variant">
            {copy.propertyValue}
          </label>
          <input
            id="meta-v-in"
            required
            placeholder={copy.propertyValuePlaceholder}
            value={value}
            onChange={(e) => setValue(e.target.value)}
            className="md-container md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
          />
        </div>
        {error ? (
          <div role="alert" className="text-[12px] text-[var(--rx-red-11)]">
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
            {copy.cancel}
          </button>
          <button
            type="submit"
            disabled={submitting}
            className="md-btn-filled md-ripple h-9 rounded-[10px] px-4 text-[13px] font-semibold disabled:opacity-60"
          >
            {submitting ? copy.saving : copy.saveMeta}
          </button>
        </div>
      </form>
    </>
  );
}
