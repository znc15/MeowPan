import { ClassifyDialog } from '../../features/Categories';
import { useState } from 'react';
import { api, formatApiErrorMessage } from '../../lib/api';
import { useApp } from '../../lib/store';
import { Icon } from '../ui/Icon';
import { MoveDialog, ShareDialog } from './FileDialogs';
import { useFileActions } from './fileUtils';
import { ArchiveDialog, isZip } from '../../features/FileApps';

const BTN_CLASS =
  'md-ripple flex h-8 shrink-0 items-center gap-1.5 rounded-[9px] px-2.5 text-[12px] font-semibold leading-none transition-colors hover:bg-black/10 disabled:opacity-50 dark:hover:bg-white/10';

export default function SelectionBar() {
  const { state, set, toast, openModal, refreshFiles } = useApp();
  const { trashItems, copyItems, downloadItems } = useFileActions();
  const [busy, setBusy] = useState(false);
  const count = state.selectedIds.size;

  if (count === 0) return null;

  const ids = Array.from(state.selectedIds);
  const selected = state.files.filter((file) => state.selectedIds.has(file.id));

  async function archive() {
    setBusy(true);
    try {
      const filename = 'MeowPan.zip';
      const picker = (
        window as Window & {
          showSaveFilePicker?: (options: {
            suggestedName: string;
          }) => Promise<{ createWritable: () => Promise<WritableStream<Uint8Array>> }>;
        }
      ).showSaveFilePicker;
      const destination = picker
        ? await picker.call(window, { suggestedName: filename })
        : undefined;
      const response = await api.files.downloadArchive(ids, filename);
      if (destination && response.body)
        await response.body.pipeTo(await destination.createWritable());
      else {
        const href = URL.createObjectURL(await response.blob());
        const a = document.createElement('a');
        a.href = href;
        a.download = filename;
        a.click();
        setTimeout(() => URL.revokeObjectURL(href), 60000);
      }
    } catch (e) {
      if (!(e instanceof DOMException && e.name === 'AbortError'))
        toast(formatApiErrorMessage(e), 'error');
    } finally {
      setBusy(false);
    }
  }
  const handleStar = async () => {
    if (busy) return;
    const anyUnstarred = ids.some((id) => {
      const f = state.files.find((x) => x.id === id);
      return f && !f.starred;
    });
    setBusy(true);
    const failed: Array<{ name: string; message: string }> = [];
    let succeeded = 0;
    for (const id of ids) {
      const file = state.files.find((x) => x.id === id);
      if (!file) continue;
      try {
        await api.files.patch(id, { starred: anyUnstarred }, file.etag);
        succeeded += 1;
      } catch (err) {
        failed.push({ name: file.name, message: formatApiErrorMessage(err) });
      }
    }
    if (succeeded > 0) {
      await refreshFiles();
      toast(anyUnstarred ? `已批量加星标 ${succeeded} 个项目` : `已取消 ${succeeded} 个项目的星标`);
    }
    if (failed.length > 0) {
      toast(
        `以下项目星标更新失败：${failed.map((f) => `${f.name}（${f.message}）`).join('、')}`,
        'error',
      );
    }
    setBusy(false);
  };

  const handleMove = () => {
    if (ids.length === 0) return;
    openModal(<MoveDialog ids={ids} />);
  };

  const handleCopy = async () => {
    if (busy || ids.length === 0) return;
    setBusy(true);
    await copyItems(ids);
    setBusy(false);
  };

  const handleShare = () => {
    const first = ids.map((id) => state.files.find((f) => f.id === id)).find(Boolean);
    if (!first) return;
    openModal(<ShareDialog file={first} />);
  };

  const handleDelete = async () => {
    if (busy) return;
    setBusy(true);
    await trashItems(ids);
    setBusy(false);
  };

  return (
    <div
      id="selection-bar"
      role="toolbar"
      aria-label="批量操作"
      className="animate-bar fixed bottom-[86px] lg:bottom-6 left-1/2 z-30 flex max-w-[94vw] -translate-x-1/2 items-center gap-1 overflow-x-auto rounded-[14px] px-2.5 py-1.5"
      style={{
        backgroundColor: 'var(--md-primary-container)',
        color: 'var(--md-on-primary-container)',
        boxShadow: 'var(--md-elevation-3)',
      }}
    >
      <span
        id="selection-count"
        className="tabular-nums shrink-0 whitespace-nowrap pl-1.5 pr-2 text-[13px] font-semibold leading-none"
      >
        已选 {count} 项
      </span>
      <button
        type="button"
        id="batch-category-btn"
        className={BTN_CLASS}
        disabled={busy}
        onClick={() => openModal(<ClassifyDialog ids={ids} />)}
      >
        <Icon name="tags" className="h-4 w-4" />
        {state.locale === 'en-US' ? 'Categories' : '分类'}
      </button>
      {selected.length === count && (
        <>
          {selected.every(isZip) && (
            <button
              className={BTN_CLASS}
              disabled={busy}
              type="button"
              onClick={() => openModal(<ArchiveDialog files={selected} extract />)}
            >
              解压到…
            </button>
          )}
          <button
            className={BTN_CLASS}
            disabled={busy}
            type="button"
            onClick={() => openModal(<ArchiveDialog files={selected} />)}
          >
            <Icon name="archive" className="h-4 w-4" />
            压缩
          </button>
        </>
      )}
      {state.features.download_enabled && (
        <button
          type="button"
          id="batch-archive-btn"
          className={BTN_CLASS}
          disabled={busy}
          onClick={() => void archive()}
        >
          打包下载
        </button>
      )}
      <button
        id="batch-download-btn"
        type="button"
        disabled={busy || !state.features.download_enabled}
        onClick={() => downloadItems(ids)}
        className={BTN_CLASS}
      >
        <Icon name="download" className="h-3.5 w-3.5" />
        <span>下载</span>
      </button>
      <button
        id="batch-star-btn"
        type="button"
        disabled={busy}
        onClick={() => void handleStar()}
        className={BTN_CLASS}
      >
        <Icon name="star" className="h-3.5 w-3.5" />
        <span>星标</span>
      </button>
      <button
        id="batch-move-btn"
        type="button"
        disabled={busy}
        onClick={handleMove}
        className={BTN_CLASS}
      >
        <Icon name="folder-input" className="h-3.5 w-3.5" />
        <span>移动</span>
      </button>
      <button
        id="batch-copy-btn"
        type="button"
        disabled={busy}
        onClick={() => void handleCopy()}
        className={BTN_CLASS}
      >
        <Icon name="copy" className="h-3.5 w-3.5" />
        <span>复制</span>
      </button>
      <button
        id="batch-share-btn"
        type="button"
        disabled={busy}
        onClick={handleShare}
        className={BTN_CLASS}
      >
        <Icon name="share-2" className="h-3.5 w-3.5" />
        <span>分享</span>
      </button>
      <button
        id="batch-delete-btn"
        type="button"
        disabled={busy}
        onClick={() => void handleDelete()}
        className="md-ripple flex h-8 shrink-0 items-center gap-1.5 rounded-[9px] px-2.5 text-[12px] font-semibold leading-none transition-colors hover:bg-black/10 disabled:opacity-50 dark:hover:bg-white/10"
        style={{ color: 'var(--rx-red-11)' }}
      >
        <Icon name="trash-2" className="h-3.5 w-3.5" />
        <span>删除</span>
      </button>
      <button
        id="batch-clear-btn"
        type="button"
        onClick={() => set('selectedIds', new Set<string>())}
        aria-label="取消选择"
        className="ml-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-[9px] transition-colors hover:bg-black/10 dark:hover:bg-white/10"
      >
        <Icon name="x" className="h-4 w-4" />
      </button>
    </div>
  );
}
