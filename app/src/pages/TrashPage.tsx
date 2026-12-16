import { selectionClass } from '../lib/select';
import Select from '../components/ui/Select';
import { useEffect, useState, type CSSProperties } from 'react';
import { Icon } from '../components/ui/Icon';
import { api, ApiError, formatApiErrorMessage } from '../lib/api';
import { formatBytes, getFileMeta } from '../lib/format';
import { useApp } from '../lib/store';
import type { TrashItem } from '../lib/types';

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

function RestoreResolverDialog({
  item,
  initialIssue,
}: {
  item: TrashItem;
  initialIssue: 'missing_parent' | 'conflict';
}) {
  const { state, toast, closeModal, refreshFiles, refreshTrash, refreshUser } = useApp();
  const folders = state.files.filter((f) => f.type === 'folder');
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
      toast(`已还原「${item.name}」，已撤销的分享链接仍保持失效`);
      await Promise.all([refreshFiles(), refreshTrash(), refreshUser()]);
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
          {step === 'conflict' ? '存在同名项目' : '选择还原位置'}
        </h2>
        <button
          type="button"
          aria-label="关闭"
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
            {item.type === 'folder' ? ` / 含 ${item.subtreeCount ?? 0} 项` : ''}
          </div>
        </div>

        {step === 'conflict' ? (
          <div className="md-text leading-relaxed">
            原位置已存在同名项目，自动重命名后还原，不会覆盖现有内容。
          </div>
        ) : (
          <div className="space-y-3">
            <div className="text-[13px] md-text">原目录已不存在，请选择还原位置。</div>
            <label className="md-sheet mp-hairline flex cursor-pointer items-center gap-2.5 rounded-[10px] px-3 py-2.5">
              <input
                type="radio"
                name="restore-target"
                checked={choice === 'root'}
                onChange={() => setChoice('root')}
                className="h-4 w-4"
              />
              <span className="text-[13px] md-text">还原到根目录</span>
            </label>
            <div>
              <label
                htmlFor="restore-folder-select"
                className="mb-1 block text-[12px] md-text-variant"
              >
                还原到指定文件夹
              </label>
              <Select
                id="restore-folder-select"
                label="还原到指定文件夹"
                value={choice === 'root' ? '' : choice}
                onChange={(v) => setChoice(v || 'root')}
                options={{
                  '': '选择文件夹',
                  ...Object.fromEntries(folders.map((f) => [f.id, f.name])),
                }}
              />
            </div>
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
              选择其他位置
            </button>
          ) : null}
          <button
            type="button"
            disabled={busy}
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          {step === 'conflict' ? (
            <button
              type="button"
              disabled={busy}
              onClick={() => void submit({ auto_rename: true })}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              {busy ? '还原中...' : '自动重命名并还原'}
            </button>
          ) : (
            <button
              type="button"
              disabled={busy || (choice !== 'root' && !folders.some((f) => f.id === choice))}
              onClick={() =>
                void submit(
                  choice === 'root' ? { fallback_root: true } : { target_parent_id: choice },
                )
              }
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              {busy ? '还原中...' : '还原'}
            </button>
          )}
        </div>
      </div>
    </>
  );
}

function PurgeDialog({ item }: { item: TrashItem }) {
  const { toast, closeModal, refreshTrash, refreshUser } = useApp();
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
      toast('已彻底删除');
      await Promise.all([refreshTrash(), refreshUser()]);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">彻底删除</h2>
        <button
          type="button"
          aria-label="关闭"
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
              {item.type === 'folder' ? `文件夹 / 含 ${item.subtreeCount ?? 0} 项` : '文件'}
            </span>
            <span className="tabular-nums">大小 {formatBytesSafe(item.size)}</span>
            <span>{item.policy}</span>
          </div>
        </div>
        <div className="text-[13px] md-text">彻底删除后无法恢复。</div>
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
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void confirmPurge()}
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? '删除中...' : '彻底删除'}
          </button>
        </div>
      </div>
    </>
  );
}

function EmptyTrashDialog({ items, totalBytes }: { items: TrashItem[]; totalBytes: number }) {
  const { toast, closeModal, refreshTrash, refreshUser } = useApp();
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
      toast('回收站已清空');
      await Promise.all([refreshTrash(), refreshUser()]);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">清空回收站</h2>
        <button
          type="button"
          aria-label="关闭"
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
        <div className="md-container rounded-[12px] px-3.5 py-3 text-[13px] md-text">
          将彻底删除 {items.length} 个项目，共 {formatBytesSafe(totalBytes)}。
        </div>
        <div className="text-[13px] md-text">彻底删除后无法恢复。</div>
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
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void confirmEmpty()}
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? '清空中...' : '清空回收站'}
          </button>
        </div>
      </div>
    </>
  );
}

export default function TrashPage() {
  const { state, set, toast, openModal, refreshFiles, refreshTrash, refreshUser } = useApp();
  const animCls = state.animateEntrance ? 'md-stagger' : '';
  const [restoringId, setRestoringId] = useState<string | null>(null);

  useEffect(() => {
    void refreshTrash();
  }, [refreshTrash]);

  const chosen = state.trash.filter((t) => state.selectedIds.has(t.id));
  const totalTrashSize = state.trash.reduce((sum, item) => sum + (item.size || 0), 0);
  const retentionDays = state.trash[0]?.retentionDays ?? 30;

  const handleRestore = async (item: TrashItem) => {
    setRestoringId(item.id);
    try {
      await api.trash.restore(item.id, {});
      toast(`已还原「${item.name}」，已撤销的分享链接仍保持失效`);
      await Promise.all([refreshFiles(), refreshTrash(), refreshUser()]);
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

  return (
    <>
      <div className="md-container mb-5 flex flex-wrap items-center justify-between gap-3 rounded-[16px] p-4">
        <div className="flex items-center gap-3">
          <div className="mp-status-error flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px]">
            <Icon name="trash-2" className="h-5 w-5" />
          </div>
          <div>
            <div className="text-[15px] font-semibold md-text">
              可释放 {formatBytesSafe(totalTrashSize)} 存储空间
            </div>
            <div className="text-[12px] md-text-variant">回收站保留 {retentionDays} 天</div>
          </div>
        </div>
        {chosen.length > 0 && (
          <div className="mp-row">
            <button
              className="mp-text"
              disabled={!!restoringId}
              onClick={async () => {
                setRestoringId('batch');
                let failed = 0;
                for (const t of chosen) {
                  try {
                    await api.trash.restore(t.id);
                  } catch {
                    failed++;
                  }
                }
                await Promise.all([refreshFiles(), refreshTrash(), refreshUser()]);
                setRestoringId(null);
                set('selectedIds', new Set());
                toast(
                  failed ? '有 ' + failed + ' 项还原失败，请逐项还原' : '所选项目已还原',
                  failed ? 'error' : 'success',
                );
              }}
            >
              还原所选 ({chosen.length})
            </button>
            <button className="mp-text" onClick={() => set('selectedIds', new Set())}>
              取消选择
            </button>
          </div>
        )}
        {state.trash.length > 0 ? (
          <button
            type="button"
            id="empty-trash-btn"
            onClick={() =>
              openModal(<EmptyTrashDialog items={state.trash} totalBytes={totalTrashSize} />)
            }
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)]"
          >
            清空回收站
          </button>
        ) : null}
      </div>

      {state.trash.length === 0 ? (
        <div className="md-container rounded-[16px] p-10 text-center text-[13px] md-text-variant">
          回收站是空的
        </div>
      ) : (
        <div className="space-y-2.5">
          {state.trash.map((item, idx) => {
            const meta = getFileMeta(item.type);
            const isFolder = item.type === 'folder';
            const isSelected = state.selectedIds.has(item.id);
            const busy = restoringId === item.id || restoringId === 'batch';
            return (
              <div
                key={item.id}
                style={{ '--i': idx } as CSSProperties}
                className={`md-block-card group ${isSelected ? 'selected' : ''} ${animCls} flex flex-wrap items-center justify-between gap-3 p-3.5`}
              >
                <div className="flex min-w-0 flex-1 items-center gap-3">
                  <input
                    type="checkbox"
                    aria-label={'选择 ' + item.name}
                    className={selectionClass(isSelected, chosen.length)}
                    checked={isSelected}
                    onChange={() =>
                      set('selectedIds', (prev) => {
                        const next = new Set(prev);
                        if (isSelected) next.delete(item.id);
                        else next.add(item.id);
                        return next;
                      })
                    }
                  />
                  <div
                    className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px] ${meta.bg} ${meta.text}`}
                  >
                    <Icon name={meta.icon} className="h-5 w-5" />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-[15px] font-semibold md-text">{item.name}</div>
                    <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] md-text-variant">
                      <span className="tabular-nums">{formatBytesSafe(item.size)}</span>
                      <span>{item.policy}</span>
                      {isFolder ? <span>含 {item.subtreeCount ?? 0} 项</span> : null}
                      <span>保留 {item.retentionDays ?? 30} 天</span>
                      <span>删除于 {item.deletedAt}</span>
                      <span>清理于 {formatDateTime(item.purgeAt)}</span>
                    </div>
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <button
                    type="button"
                    data-restore-trash={item.id}
                    disabled={busy}
                    onClick={() => void handleRestore(item)}
                    className="md-btn-tonal md-ripple rounded-[10px] px-4 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                  >
                    {busy ? '还原中...' : '还原'}
                  </button>
                  <button
                    type="button"
                    data-purge-trash={item.id}
                    onClick={() => openModal(<PurgeDialog item={item} />)}
                    className="md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)]"
                  >
                    彻底删除
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </>
  );
}
