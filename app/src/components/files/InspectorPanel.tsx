import { DirectLinks } from './FileExtras';
import DirectoryLinks from '../../features/DirectoryLinks';
import FileApps from '../../features/FileApps';
import PolicyActions from '../../features/PolicyActions';
import { useEffect, useMemo, useState, type CSSProperties, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import {
  api,
  apiUrl,
  requestData,
  formatApiErrorMessage,
  type AuditEventDTO,
  type NodeDTO,
} from '../../lib/api';
import { useAction, useResource } from '../../lib/resources';
import { Confirm, Notice, Popup } from '../ui/Common';
import { useApp } from '../../lib/store';
import { folderPath } from '../../lib/browse';
import { messages } from '../../lib/i18n';
import { formatBytes, getFileMeta } from '../../lib/format';
import { FOLDER_COLORS, FOLDER_EMOJIS } from '../../lib/fixtures';
import { Icon } from '../ui/Icon';
import { getFolderVisual } from './fileUtils';
import { FileImagePreview, PreviewDialog, RenameDialog, ShareDialog } from './FileDialogs';

type PanelStyle = CSSProperties & { '--insp-dir'?: string };
type InspectorTabId = 'details' | 'versions' | 'activity';

const INSPECTOR_TAB_INDEX: Record<InspectorTabId, number> = {
  details: 0,
  versions: 1,
  activity: 2,
};

interface FileDetail {
  policy?: VersionPolicy;
  node: NodeDTO;
  versions: Array<{
    id: string;
    version_no: number;
    size_bytes: string;
    sha256: string;
    author_id: string;
    note: string;
    created_at: string;
  }>;
  activities: AuditEventDTO[];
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
  const { state, set, toast, openModal, refreshFiles } = useApp();
  const isWide = useIsWide();
  const item = state.files.find((f) => f.id === state.inspectedId) || null;
  const inspectedId = state.inspectedId;
  const [loaded, setDetail] = useState<FileDetail | null>(null);
  const detail = loaded?.node.id === inspectedId ? loaded : null;
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [detailReload, setDetailReload] = useState(0);
  const [newTag, setNewTag] = useState('');
  const [busy, setBusy] = useState(false);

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
            api.files.get(inspectedId),
            requestData<VersionPolicy>(
              '/api/v1/files/' + encodeURIComponent(inspectedId) + '/version-policy',
            ).catch(() => undefined),
          ]);
          if (!cancelled) {
            const current = policy?.version === res.node.version;
            setDetail({ ...res, policy: current ? policy : undefined });
            if (!current) setDetailError(policy ? '版本已变化，请刷新' : '读取版本设置失败');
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
  }, [inspectedId, detailReload, item?.version]);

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

  const visibleTabIds: InspectorTabId[] = useMemo(
    () =>
      item && item.type !== 'folder'
        ? ['details', 'versions', 'activity']
        : ['details', 'activity'],
    [item],
  );
  const effectiveTab: InspectorTabId =
    item && item.type === 'folder' && state.inspectorTab === 'versions'
      ? 'details'
      : state.inspectorTab;
  const activeIdx = Math.max(0, visibleTabIds.indexOf(effectiveTab));
  const [tabDir, setTabDir] = useState<'12px' | '-12px'>('12px');

  const selectTab = (next: InspectorTabId) => {
    if (next === effectiveTab) return;
    setTabDir(INSPECTOR_TAB_INDEX[next] > INSPECTOR_TAB_INDEX[effectiveTab] ? '12px' : '-12px');
    set('inspectorTab', next);
  };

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
            aria-label="关闭详情面板"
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
            <span className="truncate font-semibold md-text">{state.defaultPolicy}</span>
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
        <aside className="md-sheet mp-transition absolute right-0 top-0 flex h-full w-[min(320px,100vw)] flex-col overflow-y-auto p-5 shadow-xl">
          {content}
        </aside>
      </div>,
      document.body,
    );
  }

  // ---- Selected file/folder detail ------------------------------------------------------
  const meta = getFileMeta(item.type);
  const fv = item.type === 'folder' ? getFolderVisual(item) : null;
  const node = detail?.node;
  const tags = item.tags ?? [];
  const customMeta = item.customMeta || {};
  const etag = node?.etag ?? item.etag;
  const sha256 = detail?.node.sha256 || (item.hash && item.hash !== '—' ? item.hash : '');
  const policyName = node?.policy_name || item.policy;
  const displaySize = node ? Number(node.size_bytes) || 0 : item.size;
  const locked = node ? node.locked : Boolean(item.locked);
  const starred = node ? node.starred : Boolean(item.starred);
  const updatedAt = node ? formatTime(node.updated_at) : item.updatedAt;
  const createdAt = node ? formatTime(node.created_at) : item.createdAt;

  const versions = detail
    ? detail.versions.slice().sort((a, b) => b.version_no - a.version_no)
    : [];
  const activities = detail?.activities ?? [];

  const tabs: Array<{ id: InspectorTabId; label: string }> = [
    { id: 'details', label: '属性' },
    { id: 'versions', label: `版本${item.type !== 'folder' ? ` (${versions.length})` : ''}` },
    { id: 'activity', label: '动态' },
  ];
  const visibleTabs = tabs.filter((tb) => item.type !== 'folder' || tb.id !== 'versions');

  const patchItem = async (body: Parameters<typeof api.files.patch>[1], okMessage?: string) => {
    if (busy) return false;
    setBusy(true);
    try {
      await api.files.patch(item.id, body, etag);
      await refreshFiles();
      setDetailReload((n) => n + 1);
      if (okMessage) toast(okMessage);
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
    await patchItem({ locked: next }, next ? '已锁定文件' : '已解除锁定');
  };

  const toggleStar = async () => {
    const next = !starred;
    await patchItem({ starred: next }, next ? '已加星标' : '已取消星标');
  };

  const handleCopyHash = async () => {
    if (!sha256) return;
    const ok = await copyText(sha256);
    toast(ok ? '已复制 SHA-256' : '复制失败，请手动选择复制', ok ? 'success' : 'error');
  };

  const goIntoFolder = (folderId: string) => {
    set('currentFolderId', folderId);
    set('selectedIds', new Set<string>());
    set('inspectedId', null);
  };

  const panelStyle: PanelStyle = { '--insp-dir': tabDir };

  const content = (
    <>
      <div className="mb-4 flex h-9 items-center justify-between">
        <span className="text-[15px] font-semibold md-text">文件详情</span>
        <button
          type="button"
          id="close-inspector-inner"
          onClick={() => set('inspectorOpen', false)}
          aria-label="关闭详情面板"
          className="md-btn-text md-ripple flex h-8 w-8 items-center justify-center rounded-[9px]"
        >
          <Icon name="x" className="h-4 w-4" />
        </button>
      </div>

      <div className="md-container mb-3.5 flex h-32 items-center justify-center overflow-hidden rounded-[14px]">
        {item.type === 'image' ? (
          <FileImagePreview
            file={item}
            className="h-full w-full object-cover"
            fallback={
              <div
                className={`flex h-14 w-14 items-center justify-center rounded-[14px] ${meta.bg} ${meta.text}`}
              >
                <Icon name={meta.icon} className="h-7 w-7" />
              </div>
            }
          />
        ) : item.type === 'folder' && fv ? (
          <div
            className={`flex h-14 w-14 items-center justify-center rounded-[14px] ${fv.bg} ${fv.text}`}
          >
            {fv.emoji ? (
              <span className="text-2xl leading-none">{fv.emoji}</span>
            ) : (
              <Icon name="folder" className="h-7 w-7" />
            )}
          </div>
        ) : (
          <div
            className={`flex h-14 w-14 items-center justify-center rounded-[14px] ${meta.bg} ${meta.text}`}
          >
            <Icon name={meta.icon} className="h-7 w-7" />
          </div>
        )}
      </div>

      <div className="mb-3.5">
        <div className="break-all text-[15px] font-semibold leading-snug md-text">{item.name}</div>
        <div className="mt-2.5 flex items-center gap-1.5">
          {item.type !== 'folder' ? (
            <button
              type="button"
              data-action="preview"
              data-id={item.id}
              onClick={() => openModal(<PreviewDialog file={item} />)}
              className="md-btn-filled md-ripple flex h-9 flex-1 items-center justify-center rounded-[10px] text-[13px] font-semibold leading-none"
            >
              预览
            </button>
          ) : (
            <button
              type="button"
              data-open-folder={item.id}
              onClick={() => goIntoFolder(item.id)}
              className="md-btn-filled md-ripple flex h-9 flex-1 items-center justify-center rounded-[10px] text-[13px] font-semibold leading-none"
            >
              打开目录
            </button>
          )}
          <button
            type="button"
            data-action="share"
            data-id={item.id}
            onClick={() => openModal(<ShareDialog file={item} />)}
            className="md-btn-tonal md-ripple flex h-9 items-center justify-center rounded-[10px] px-3.5 text-[13px] font-semibold leading-none"
          >
            分享
          </button>
          <button
            type="button"
            data-action="star"
            data-id={item.id}
            title={starred ? '取消星标' : '加星标'}
            aria-label={starred ? '取消星标' : '加星标'}
            onClick={() => void toggleStar()}
            className="md-container md-text md-ripple flex h-9 w-9 items-center justify-center rounded-[10px]"
          >
            <Icon
              name="star"
              className={`h-4 w-4 ${starred ? 'fill-current text-[var(--rx-amber-11)]' : ''}`}
            />
          </button>
          <button
            type="button"
            data-action="rename"
            data-id={item.id}
            title="重命名"
            aria-label="重命名"
            onClick={() => openModal(<RenameDialog file={item} />)}
            className="md-container md-text md-ripple flex h-9 w-9 items-center justify-center rounded-[10px]"
          >
            <Icon name="pencil" className="h-4 w-4" />
          </button>
        </div>
        {item.type !== 'folder' ? (
          <div className="grid grid-cols-2 gap-2">
            <button
              className="md-btn-tonal mt-1.5 rounded-[10px] text-xs font-semibold"
              onClick={() => openModal(<DirectLinks file={item} />)}
            >
              获取直链
            </button>
            <a
              href={api.files.downloadUrl(item.id)}
              download={item.name}
              className="md-btn-tonal md-ripple mt-1.5 flex h-9 items-center justify-center gap-1.5 rounded-[10px] text-[12px] font-semibold no-underline"
            >
              <Icon name="download" className="h-3.5 w-3.5" />
              <span>下载</span>
            </a>
          </div>
        ) : (
          <DirectoryLinks file={item} />
        )}
      </div>

      <div
        className={`md-container relative mb-3.5 grid ${visibleTabs.length === 2 ? 'grid-cols-2' : 'grid-cols-3'} rounded-[12px] p-1`}
      >
        <div
          id="insp-tab-slider"
          className="cv-insp-slider"
          style={{
            width: `calc((100% - 8px) / ${visibleTabs.length})`,
            transform: `translateX(${activeIdx * 100}%)`,
          }}
        />
        {visibleTabs.map((tb) => {
          const active = effectiveTab === tb.id;
          return (
            <button
              key={tb.id}
              type="button"
              data-insp-tab={tb.id}
              onClick={() => selectTab(tb.id)}
              className="relative z-10 flex h-8 w-full items-center justify-center rounded-[8px] px-2 text-[12px] font-semibold leading-none transition-colors duration-200"
              style={{
                color: active ? 'var(--md-on-secondary-container)' : 'var(--md-on-surface-variant)',
              }}
            >
              {tb.label}
            </button>
          );
        })}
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
            重试
          </button>
        </div>
      ) : null}

      <div className="cv-insp-panel" key={`${item.id}-${effectiveTab}`} style={panelStyle}>
        {effectiveTab === 'details' ? (
          <>
            <FileApps key={item.id} file={item} />
            <PolicyActions file={item} />
            <div className="md-container space-y-2.5 rounded-[16px] p-4 text-[13px]">
              <div className="flex items-center justify-between gap-2">
                <span className="md-text-variant">类型</span>
                <span className="font-semibold md-text">{meta.label}</span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="md-text-variant">大小</span>
                <span className="tabular-nums font-semibold md-text">
                  {item.type === 'folder' ? '—' : versionSize(String(displaySize))}
                </span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="md-text-variant">存储策略</span>
                <span className="md-sheet rounded-[7px] px-2 py-0.5 text-[12px] font-medium md-text">
                  {policyName}
                </span>
              </div>
              {node?.mime_type ? (
                <div className="flex items-center justify-between gap-2">
                  <span className="md-text-variant">MIME 类型</span>
                  <span className="truncate font-mono text-[12px] md-text">{node.mime_type}</span>
                </div>
              ) : null}
              <div className="flex items-center justify-between gap-2">
                <span className="md-text-variant">文件状态</span>
                <button
                  type="button"
                  data-toggle-lock={item.id}
                  title={expires ? 'WebDAV 锁定至 ' + formatTime(expires) : undefined}
                  disabled={busy || !!expires}
                  onClick={() => void toggleLock()}
                  className={`inline-flex items-center gap-1 rounded-[7px] px-2 py-0.5 text-[12px] font-semibold disabled:opacity-60 ${
                    locked || expires ? 'mp-status-warn' : 'md-sheet md-text-variant'
                  }`}
                >
                  <Icon name={locked || expires ? 'lock' : 'unlock'} className="h-3 w-3" />
                  <span>{expires ? 'WebDAV 已锁定' : locked ? '已锁定' : '正常'}</span>
                </button>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="md-text-variant">修改时间</span>
                <span className="tabular-nums md-text">{updatedAt}</span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="md-text-variant">创建时间</span>
                <span className="tabular-nums md-text">{createdAt}</span>
              </div>
              {item.type !== 'folder' ? (
                <div className="pt-1">
                  <div className="mb-1 flex items-center justify-between gap-2">
                    <span className="md-text-variant">SHA-256 校验</span>
                    {sha256 ? (
                      <button
                        type="button"
                        data-copy-hash={sha256}
                        onClick={() => void handleCopyHash()}
                        className="font-semibold hover:underline"
                        style={{ color: 'var(--md-primary)' }}
                      >
                        复制
                      </button>
                    ) : (
                      <span className="text-[12px] md-text-variant">待计算</span>
                    )}
                  </div>
                  <div className="md-sheet break-all rounded-[8px] px-2.5 py-1.5 font-mono text-[12px] md-text-variant">
                    {sha256 || '待计算'}
                  </div>
                </div>
              ) : null}
            </div>

            {item.type === 'folder' ? (
              <div className="mt-4">
                <div className="mb-2 text-[12px] font-semibold md-text-variant">目录配色与图标</div>
                <div className="mb-2 flex flex-wrap items-center gap-1.5">
                  {FOLDER_COLORS.map((c) => (
                    <button
                      key={c.id}
                      type="button"
                      data-folder-color={c.id}
                      data-id={item.id}
                      disabled={busy}
                      aria-label={`目录配色 ${c.label}`}
                      onClick={() => void chooseFolderColor(c.id)}
                      className={`flex h-7 w-7 items-center justify-center rounded-[8px] border transition-transform active:scale-95 disabled:opacity-60 ${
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
                      aria-label={em ? `目录图标 ${em}` : '默认文件夹图标'}
                      onClick={() => void chooseFolderEmoji(em)}
                      className={`md-chip flex h-7 w-7 items-center justify-center rounded-[8px] text-[13px] disabled:opacity-60 ${
                        (item.folderEmoji || '') === em ? 'active' : ''
                      }`}
                    >
                      {em || '默'}
                    </button>
                  ))}
                </div>
              </div>
            ) : null}

            <div className="mt-4">
              <div className="mb-2 text-[12px] font-semibold md-text-variant">标签</div>
              <div className="flex flex-wrap gap-1.5">
                {['置顶', '重要', '归档', '公开'].map((tag) => {
                  const has = tags.includes(tag);
                  return (
                    <button
                      key={tag}
                      type="button"
                      data-toggle-tag={tag}
                      data-id={item.id}
                      disabled={busy}
                      onClick={() => void toggleTag(tag)}
                      className={`md-chip md-ripple rounded-[8px] px-2.5 py-1 text-[12px] font-medium disabled:opacity-60 ${
                        has ? 'active' : ''
                      }`}
                    >
                      {has ? '✓ ' : '+ '}
                      {tag}
                    </button>
                  );
                })}
              </div>
              {tags.filter((t) => !['置顶', '重要', '归档', '公开'].includes(t)).length > 0 ? (
                <div className="mt-2 flex flex-wrap gap-1.5">
                  {tags
                    .filter((t) => !['置顶', '重要', '归档', '公开'].includes(t))
                    .map((tag) => (
                      <button
                        key={tag}
                        type="button"
                        disabled={busy}
                        onClick={() => void toggleTag(tag)}
                        className="md-chip active rounded-[8px] px-2.5 py-1 text-[12px] font-medium disabled:opacity-60"
                        aria-label={`移除标签 ${tag}`}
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
                  placeholder="添加自定义标签"
                  aria-label="添加自定义标签"
                  className="md-sheet md-text h-8 min-w-0 flex-1 rounded-[8px] px-2.5 text-[12px]"
                />
                <button
                  type="submit"
                  disabled={busy || !newTag.trim()}
                  className="md-btn-tonal md-ripple h-8 shrink-0 rounded-[8px] px-2.5 text-[12px] font-semibold disabled:opacity-50"
                >
                  添加
                </button>
              </form>
            </div>

            <div className="mt-4">
              <div className="mb-2 flex items-center justify-between">
                <span className="text-[12px] font-semibold md-text-variant">自定义属性</span>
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
                  + 添加属性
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
                        title="点击按此属性值搜索"
                        onClick={() => {
                          set('search', mv);
                          toast(`已按属性值筛选：${mv}`);
                        }}
                        className="flex min-w-0 items-center gap-1.5 text-left hover:underline"
                      >
                        <span className="font-mono text-[12px] md-text-variant">{mk}:</span>
                        <span className="truncate font-semibold md-text">{mv}</span>
                      </button>
                      <button
                        type="button"
                        data-del-meta-key={mk}
                        data-id={item.id}
                        disabled={busy}
                        title="删除属性"
                        aria-label={`删除属性 ${mk}`}
                        onClick={() => void removeMeta(mk)}
                        className="md-text-variant hover:text-[var(--rx-red-11)] disabled:opacity-50"
                      >
                        <Icon name="x" className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  ))
                ) : (
                  <div className="text-[12px] md-text-variant">暂无自定义属性</div>
                )}
              </div>
            </div>
          </>
        ) : effectiveTab === 'versions' ? (
          detail ? (
            <VersionHistory
              detail={detail}
              versions={versions}
              reload={() => setDetailReload((n) => n + 1)}
            />
          ) : loadingDetail ? (
            <div role="status" className="md-text-variant text-[12px]">
              加载中…
            </div>
          ) : null
        ) : (
          <>
            {loadingDetail && activities.length === 0 ? (
              <div className="space-y-2" aria-hidden="true">
                {[0, 1, 2].map((i) => (
                  <div key={i} className="md-container h-14 animate-pulse rounded-[12px]" />
                ))}
              </div>
            ) : activities.length === 0 ? (
              <div className="md-container rounded-[12px] p-4 text-center text-[12px] md-text-variant">
                暂无动态记录
              </div>
            ) : (
              <div className="space-y-2.5">
                {activities.map((act) => (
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
                        {versionActions[act.action] ?? act.action}
                      </div>
                      <div className="mt-0.5 tabular-nums text-[12px] md-text-variant">
                        {formatTime(act.occurred_at)} {act.actor_role || ''}
                        {act.error_code ? ` / ${act.error_code}` : ''}
                      </div>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </>
        )}
      </div>
    </>
  );

  if (isWide) return content;
  if (!state.inspectorOpen) return null;
  return createPortal(
    <div
      className="fixed inset-0 z-40 xl:hidden"
      role="dialog"
      aria-modal="true"
      aria-label="文件详情"
    >
      <div
        className="mp-backdrop-fade absolute inset-0 bg-black/40"
        onClick={() => set('inspectorOpen', false)}
      />
      <aside className="md-sheet mp-transition absolute right-0 top-0 flex h-full w-[min(320px,100vw)] flex-col overflow-y-auto p-5 shadow-xl">
        {content}
      </aside>
    </div>,
    document.body,
  );
}

interface VersionPolicy {
  version: number;
  history_limit: number;
  history_count: number;
  history_bytes: string;
  dav_locked_until: string | null;
}

const versionActions: Record<string, string> = {
  'file.restore_version': '恢复历史版本',
  'file.version_policy': '更新历史版本保留设置',
  'file.dav_lock': 'WebDAV 锁定',
  'file.dav_unlock': 'WebDAV 解锁',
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
  const { node, policy } = detail;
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
            {policy.history_count} 个历史版本，{versionSize(policy.history_bytes)}
          </span>
          <button
            type="button"
            className="md-btn-text h-8 shrink-0 rounded-[8px] px-2 font-semibold disabled:opacity-60"
            onClick={configure}
            disabled={!writable}
          >
            {policy.history_limit ? '保留 ' + policy.history_limit + ' 个' : '仅保留当前'}
          </button>
        </div>
      ) : null}
      {policy?.dav_locked_until || node.locked ? (
        <div className="mp-status-warn flex items-center justify-between gap-2 rounded-[8px] px-3 py-2">
          <span>
            {policy?.dav_locked_until
              ? 'WebDAV 锁定至 ' + formatTime(policy.dav_locked_until)
              : '文件已锁定'}
          </span>
          <button type="button" className="font-semibold" onClick={reload}>
            刷新
          </button>
        </div>
      ) : null}
      {versions.length === 0 ? <p className="md-text-variant">暂无版本记录</p> : null}
      {versions.map((v, index) => (
        <section key={v.id} className="md-container space-y-2 rounded-[12px] p-3">
          <div className="flex items-center justify-between gap-2">
            <span className="flex min-w-0 items-center gap-2 font-semibold md-text">
              <span className="font-mono">v{v.version_no}</span>
              {index === 0 ? (
                <span className="rounded-[6px] bg-[var(--md-primary-container)] px-1.5 py-0.5 text-[var(--md-on-primary-container)]">
                  当前版本
                </span>
              ) : null}
            </span>
            <span className="tabular-nums md-text-variant">{versionSize(v.size_bytes)}</span>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-1 tabular-nums md-text-variant">
            <time dateTime={v.created_at}>{formatTime(v.created_at)}</time>
            {v.note.startsWith('restore:') ? <span>恢复自 v{v.note.slice(8)}</span> : null}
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
                aria-label={'下载 v' + v.version_no}
              >
                下载
              </a>
            ) : null}
            {index > 0 ? (
              <button
                type="button"
                className="md-btn-tonal h-8 shrink-0 rounded-[8px] px-3 font-semibold disabled:opacity-50"
                disabled={!writable}
                onClick={() => restore(v)}
                aria-label={'恢复 v' + v.version_no}
              >
                恢复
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
