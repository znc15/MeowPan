import { TableSkeleton, type TableSkeletonColumn } from '../components/ui/Skeleton';
import { CollectionError } from '../components/ui/Common';
import FolderPicker from '../components/files/FolderPicker';
import { useState } from 'react';
import { Icon } from '../components/ui/Icon';
import Pagination from '../components/ui/Pagination';
import CollectionSearch from '../components/ui/CollectionSearch';
import { api, ApiError, formatApiErrorMessage } from '../lib/api';
import { formatBytes, getFileMeta } from '../lib/format';
import { useKeepPrevious } from '../lib/resources';
import { mapTrashDTO, useApp } from '../lib/store';
import type { TrashItem } from '../lib/types';
import './trash-page.css';
import { isNonChineseLocale } from '../lib/appearance';

function formatBytesSafe(bytes: number): string {
  return bytes > 0 ? formatBytes(bytes) : '0 B';
}

function formatDateTime(iso?: string | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

interface RestoreBody {
  target_parent_id?: string;
  auto_rename?: boolean;
  fallback_root?: boolean;
}

function restoredMessage(name: string, en: boolean) {
  return en
    ? `Restored “${name}”. Revoked share links remain inactive.`
    : `已还原「${name}」，已撤销的分享链接仍保持失效`;
}

function folderCount(item: TrashItem, en: boolean) {
  const count = item.subtreeCount ?? 0;
  return en ? `${count} item${count === 1 ? '' : 's'}` : `含 ${count} 项`;
}

function RestoreResolverDialog({
  item,
  initialIssue,
}: {
  item: TrashItem;
  initialIssue: 'missing_parent' | 'conflict';
}) {
  const { state, toast, closeModal, refreshFiles, refreshTrash, refreshUser } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [step, setStep] = useState<'missing_parent' | 'conflict'>(initialIssue);
  const [choice, setChoice] = useState<string>('root');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const submit = async (body: RestoreBody) => {
    setBusy(true);
    setError('');
    let closed = false;
    try {
      await api.trash.restore(item.id, body);
      closed = true;
      closeModal();
      toast(restoredMessage(item.name, en));
      await Promise.all([refreshFiles(), refreshTrash([item.id]), refreshUser()]);
    } catch (err) {
      if (err instanceof ApiError && err.code === 'NAME_CONFLICT') {
        setStep('conflict');
      } else if (
        err instanceof ApiError &&
        err.status === 409 &&
        err.code === 'RESOURCE_NOT_FOUND' &&
        step !== 'missing_parent'
      ) {
        setStep('missing_parent');
        void refreshFiles();
      } else {
        setError(formatApiErrorMessage(err));
      }
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">
          {step === 'conflict'
            ? en
              ? 'Name already in use'
              : '存在同名项目'
            : en
              ? 'Choose where to restore'
              : '选择还原位置'}
        </h2>
        <button
          type="button"
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
        <div className="md-container rounded-[12px] px-3.5 py-3">
          <div className="truncate font-semibold md-text">{item.name}</div>
          <div className="mt-0.5 text-[12px] md-text-variant">
            {formatBytesSafe(item.size)}
            {item.type === 'folder' ? ' / ' + folderCount(item, en) : ''}
          </div>
        </div>

        {step === 'conflict' ? (
          <div className="md-text leading-relaxed">
            {en
              ? 'Restore with a new name to keep both items.'
              : '原位置已存在同名项目，自动重命名后还原，不会覆盖现有内容。'}
          </div>
        ) : (
          <div className="space-y-3">
            <div className="text-[13px] md-text">
              {en
                ? 'The original folder is gone. Choose a new location.'
                : '原目录已不存在，请选择还原位置。'}
            </div>
            <FolderPicker value={choice} onChange={setChoice} disabled={busy} />
          </div>
        )}

        {error ? (
          <div className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]">
            <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{error}</span>
          </div>
        ) : null}

        <div className="flex flex-wrap items-center justify-end gap-2">
          {step === 'conflict' && initialIssue === 'missing_parent' ? (
            <button
              type="button"
              disabled={busy}
              onClick={() => {
                setStep('missing_parent');
                setError('');
              }}
              className="md-btn-text md-ripple mr-auto rounded-[10px] px-3 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              {en ? 'Choose another folder' : '选择其他位置'}
            </button>
          ) : null}
          <button
            type="button"
            disabled={busy}
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            {en ? 'Cancel' : '取消'}
          </button>
          {step === 'conflict' ? (
            <button
              type="button"
              disabled={busy}
              onClick={() => void submit({ auto_rename: true })}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              {busy
                ? en
                  ? 'Restoring…'
                  : '还原中…'
                : en
                  ? 'Rename and restore'
                  : '自动重命名并还原'}
            </button>
          ) : (
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                void submit(
                  choice === 'root' ? { fallback_root: true } : { target_parent_id: choice },
                )
              }
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              {busy ? (en ? 'Restoring…' : '还原中…') : en ? 'Restore' : '还原'}
            </button>
          )}
        </div>
      </div>
    </>
  );
}

function PurgeDialog({ item }: { item: TrashItem }) {
  const { state, toast, closeModal, refreshTrash, refreshUser } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const confirmPurge = async () => {
    setBusy(true);
    setError('');
    let closed = false;
    try {
      await api.trash.purge(item.id);
      closed = true;
      closeModal();
      toast(en ? 'Permanently deleted' : '已彻底删除');
      await Promise.all([refreshTrash([item.id]), refreshUser()]);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">
          {en ? 'Delete permanently' : '彻底删除'}
        </h2>
        <button
          type="button"
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
        <div className="md-container rounded-[12px] px-3.5 py-3">
          <div className="truncate font-semibold md-text">{item.name}</div>
          <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-[12px] md-text-variant">
            <span>
              {item.type === 'folder'
                ? (en ? 'Folder / ' : '文件夹 / ') + folderCount(item, en)
                : en
                  ? 'File'
                  : '文件'}
            </span>
            <span className="tabular-nums">
              {en ? 'Size' : '大小'} {formatBytesSafe(item.size)}
            </span>
            <span>{item.policy}</span>
          </div>
        </div>
        <div className="text-[13px] md-text">
          {en ? 'This cannot be undone.' : '彻底删除后无法恢复。'}
        </div>
        {error ? (
          <div className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]">
            <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{error}</span>
          </div>
        ) : null}
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void confirmPurge()}
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? (en ? 'Deleting…' : '删除中…') : en ? 'Delete permanently' : '彻底删除'}
          </button>
        </div>
      </div>
    </>
  );
}

function EmptyTrashDialog({ total, totalBytes }: { total: number; totalBytes: number }) {
  const { state, toast, closeModal, refreshTrash, refreshUser } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const confirmEmpty = async () => {
    setBusy(true);
    setError('');
    let closed = false;
    try {
      await api.trash.empty();
      closed = true;
      closeModal();
      toast(en ? 'Trash emptied' : '回收站已清空');
      await Promise.all([refreshTrash('all'), refreshUser()]);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">{en ? 'Empty trash' : '清空回收站'}</h2>
        <button
          type="button"
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
        <div className="md-container rounded-[12px] px-3.5 py-3 text-[13px] md-text">
          {en
            ? `Permanently delete all items in the trash (${total}, ${formatBytesSafe(totalBytes)})?`
            : `将彻底删除回收站中的全部 ${total} 项，共 ${formatBytesSafe(totalBytes)}。`}
        </div>
        <div className="text-[13px] md-text">
          {en ? 'This cannot be undone.' : '彻底删除后无法恢复。'}
        </div>
        {error ? (
          <div className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]">
            <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{error}</span>
          </div>
        ) : null}
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void confirmEmpty()}
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? (en ? 'Emptying…' : '清空中…') : en ? 'Empty trash' : '清空回收站'}
          </button>
        </div>
      </div>
    </>
  );
}

export default function TrashPage() {
  const {
    state,
    set,
    patch,
    toast,
    openModal,
    refreshFiles,
    refreshTrash,
    refreshUser,
    trashList,
  } = useApp();
  const [restoringId, setRestoringId] = useState<string | null>(null);
  const en = isNonChineseLocale(state.locale);
  const list = trashList.data;
  const lastList = useKeepPrevious(list ?? undefined, state.user.id);
  const activeList = list ?? lastList ?? null;
  const items = activeList?.items.map(mapTrashDTO) ?? [];
  const chosen = [...state.selectedIds];
  const selectedOnPage = items.filter((t) => state.selectedIds.has(t.id)).length;
  const toggleSelection = (targets: TrashItem[], checked: boolean) =>
    set('selectedIds', (prev) => {
      const next = new Set(prev);
      for (const item of targets) {
        if (checked) next.add(item.id);
        else next.delete(item.id);
      }
      return next;
    });
  const totalTrashSize = Number(activeList?.total_bytes);
  const retentionDays = activeList?.retention_days;

  const handleRestore = async (item: TrashItem) => {
    setRestoringId(item.id);
    try {
      await api.trash.restore(item.id, {});
      toast(restoredMessage(item.name, en));
      await Promise.all([refreshFiles(), refreshTrash([item.id]), refreshUser()]);
    } catch (err) {
      if (err instanceof ApiError && err.code === 'NAME_CONFLICT') {
        openModal(<RestoreResolverDialog item={item} initialIssue="conflict" />);
      } else if (
        err instanceof ApiError &&
        err.status === 409 &&
        err.code === 'RESOURCE_NOT_FOUND'
      ) {
        void refreshFiles();
        openModal(<RestoreResolverDialog item={item} initialIssue="missing_parent" />);
      } else {
        toast(formatApiErrorMessage(err), 'error');
      }
    } finally {
      setRestoringId(null);
    }
  };

  if (!activeList) {
    if (trashList.error) {
      return <CollectionError centered error={trashList.error} retry={trashList.refresh} />;
    }
    const trashSkeletonColumns: TableSkeletonColumn[] = en
      ? [
          { kind: 'check', width: '44px' },
          { label: 'Deleted item', kind: 'avatar-text' },
          { label: 'Size', kind: 'short', width: '100px' },
          { label: 'Deleted / Expires', kind: 'text', width: '180px' },
          { label: 'Actions', kind: 'actions', width: '112px', align: 'right' },
        ]
      : [
          { kind: 'check', width: '44px' },
          { label: '已删除项目', kind: 'avatar-text' },
          { label: '大小', kind: 'short', width: '100px' },
          { label: '删除 / 到期时间', kind: 'text', width: '180px' },
          { label: '操作', kind: 'actions', width: '112px', align: 'right' },
        ];
    return (
      <div className="mp-trash-page">
        <div className="mb-3 flex">
          <CollectionSearch
            label={en ? 'Search trash' : '搜索回收站'}
            value={state.trashSearch}
            disabled
            onChange={(value) => patch({ trashSearch: value, selectedIds: new Set() })}
          />
        </div>
        <TableSkeleton variant="workspace" rows={8} columns={trashSkeletonColumns} />
      </div>
    );
  }

  return (
    <div className="mp-trash-page">
      <div className="mb-3 flex">
        <CollectionSearch
          label={en ? 'Search trash' : '搜索回收站'}
          value={state.trashSearch}
          disabled={!!restoringId}
          onChange={(value) => patch({ trashSearch: value, selectedIds: new Set() })}
        />
      </div>
      {trashList.error ? (
        <CollectionError error={trashList.error} retry={trashList.refresh} />
      ) : (
        <div
          aria-busy={!list}
          className={
            !list
              ? 'pointer-events-none opacity-60 transition-opacity duration-200 ease-out motion-reduce:transition-none'
              : undefined
          }
        >
          {activeList.all_total > 0 && !state.trashSearch.trim() && (
            <div className="md-container mb-2 flex flex-wrap items-center justify-between gap-3 rounded-[16px] p-4">
              <div className="flex items-center gap-3">
                <div className="mp-status-error flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px]">
                  <Icon name="trash-2" className="h-5 w-5" />
                </div>
                <div>
                  <div className="text-[15px] font-semibold md-text">
                    {en
                      ? `Free up ${formatBytesSafe(totalTrashSize)}`
                      : `可释放 ${formatBytesSafe(totalTrashSize)}`}
                  </div>
                  <div className="text-[12px] md-text-variant">
                    {en ? `Kept for ${retentionDays} days` : `回收站保留 ${retentionDays} 天`}
                  </div>
                </div>
              </div>
              <button
                type="button"
                id="empty-trash-btn"
                disabled={!!restoringId}
                onClick={() =>
                  openModal(
                    <EmptyTrashDialog total={activeList.all_total} totalBytes={totalTrashSize} />,
                  )
                }
                className="md-ripple ml-auto rounded-[10px] px-2 py-2 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)] disabled:opacity-50"
              >
                {en ? 'Empty trash' : '清空回收站'}
              </button>
            </div>
          )}
          {(activeList.total > 0 || chosen.length > 0) && (
            <div className="mp-row mb-2 px-3.5">
              <label className="mr-auto inline-flex min-h-10 cursor-pointer items-center gap-3 text-[13px] font-semibold md-text">
                <input
                  type="checkbox"
                  className="md-checkbox"
                  checked={items.length > 0 && selectedOnPage === items.length}
                  ref={(el) => {
                    if (el) el.indeterminate = selectedOnPage > 0 && selectedOnPage < items.length;
                  }}
                  disabled={!!restoringId}
                  onChange={(e) => toggleSelection(items, e.target.checked)}
                />
                {en ? 'Select page' : '全选本页'}
              </label>
              {chosen.length > 0 && (
                <>
                  <button
                    className="mp-text"
                    disabled={!!restoringId}
                    onClick={async () => {
                      setRestoringId('batch');
                      const restored: string[] = [];
                      for (const id of chosen) {
                        try {
                          await api.trash.restore(id);
                          restored.push(id);
                        } catch {
                          // Keep failed items selected for retry.
                        }
                      }
                      const failed = chosen.length - restored.length;
                      await Promise.all([refreshFiles(), refreshTrash(restored), refreshUser()]);
                      setRestoringId(null);
                      toast(
                        failed
                          ? en
                            ? `Could not restore ${failed} item${failed === 1 ? '' : 's'}. Try restoring individually.`
                            : `有 ${failed} 项还原失败，请逐项还原`
                          : en
                            ? 'Selected items restored'
                            : '所选项目已还原',
                        failed ? 'error' : 'success',
                      );
                    }}
                  >
                    {en ? 'Restore selected' : '还原所选'} ({chosen.length})
                  </button>
                  <button
                    className="mp-text"
                    aria-label={en ? 'Clear selection' : '取消选择'}
                    disabled={!!restoringId}
                    onClick={() => set('selectedIds', new Set())}
                  >
                    {en ? 'Clear' : '取消选择'}
                  </button>
                </>
              )}
            </div>
          )}

          {activeList.total === 0 ? (
            <div className="md-container rounded-[16px] p-10 text-center text-[13px] md-text-variant">
              {activeList.all_total === 0
                ? en
                  ? 'Trash is empty'
                  : '回收站是空的'
                : en
                  ? 'No items match your search'
                  : '没有匹配的项目'}
            </div>
          ) : (
            <div className="space-y-2.5">
              {items.map((item) => {
                const meta = getFileMeta(item.type);
                const isFolder = item.type === 'folder';
                const isSelected = state.selectedIds.has(item.id);
                const busy = restoringId === item.id || (restoringId === 'batch' && isSelected);
                return (
                  <div
                    key={item.id}
                    className={`md-block-card group ${isSelected ? 'selected' : ''} flex flex-wrap items-center justify-between gap-3 p-3.5`}
                  >
                    <div className="flex min-w-0 flex-1 items-center gap-3">
                      <input
                        type="checkbox"
                        aria-label={(en ? 'Select ' : '选择 ') + item.name}
                        className="md-checkbox"
                        checked={isSelected}
                        disabled={!!restoringId}
                        onChange={(e) => toggleSelection([item], e.target.checked)}
                      />
                      <div
                        className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px] ${meta.bg} ${meta.text}`}
                      >
                        <Icon name={meta.icon} className="h-5 w-5" />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[15px] font-semibold md-text">
                          {item.name}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] md-text-variant">
                          <span className="tabular-nums">{formatBytesSafe(item.size)}</span>
                          <span>{item.policy}</span>
                          {isFolder && <span>{folderCount(item, en)}</span>}
                          <span>
                            {en ? 'Deleted' : '删除于'} {item.deletedAt}
                          </span>
                          {item.purgeAt && (
                            <span>
                              {en ? 'Expires' : '清理于'} {formatDateTime(item.purgeAt)}
                            </span>
                          )}
                        </div>
                      </div>
                    </div>
                    <div className="mp-trash-actions flex shrink-0 items-center gap-2">
                      <button
                        type="button"
                        data-restore-trash={item.id}
                        disabled={!!restoringId}
                        onClick={() => void handleRestore(item)}
                        className="md-btn-tonal md-ripple rounded-[10px] px-4 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                      >
                        {busy ? (en ? 'Restoring…' : '还原中…') : en ? 'Restore' : '还原'}
                      </button>
                      <button
                        type="button"
                        data-purge-trash={item.id}
                        disabled={!!restoringId}
                        onClick={() => openModal(<PurgeDialog item={item} />)}
                        className="md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)]"
                      >
                        {en ? 'Delete permanently' : '彻底删除'}
                      </button>
                    </div>
                  </div>
                );
              })}
              <Pagination
                page={activeList.page}
                pages={activeList.total_pages}
                total={activeList.total}
                disabled={!!restoringId || !list}
                onChange={(next) => {
                  void trashList.refresh(next);
                  document.getElementById('content-scroll')?.scrollTo(0, 0);
                }}
              />
            </div>
          )}
        </div>
      )}
    </div>
  );
}
