import { ClassifyDialog } from '../../features/Categories';
import { useLayoutEffect, useState } from 'react';
import { api, formatApiErrorMessage } from '../../lib/api';
import { useApp } from '../../lib/store';
import { Icon } from '../ui/Icon';
import { MoveDialog, ShareDialog } from './FileDialogs';
import { useFileActions } from './fileUtils';
import { ArchiveDialog, isZip } from '../../features/FileApps';
import './selection-bar.css';

export default function SelectionBar() {
  const { state, set, toast, openModal, refreshFiles } = useApp();
  const { trashItems, copyItems, downloadItems } = useFileActions();
  const [busy, setBusy] = useState(false);
  const count = state.selectedIds.size;
  const visible = count > 0;
  const en = state.locale === 'en-US';

  useLayoutEffect(() => {
    const focus = document.activeElement;
    if (!visible || !focus?.closest('[data-file-id]')) return;
    // The first selection reduces the height of the file viewport.
    const target = focus.closest('tr') ?? focus;
    const scroll = target.closest('#content-scroll');
    if (scroll && target.getBoundingClientRect().bottom > scroll.getBoundingClientRect().bottom)
      target.scrollIntoView({ block: 'end' });
  }, [visible]);

  if (!visible) return null;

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
  const anyUnstarred = selected.some((file) => !file.starred);
  const handleStar = async () => {
    if (busy) return;
    setBusy(true);
    const failed: Array<{ name: string; message: string }> = [];
    let succeeded = 0;
    for (const file of selected) {
      try {
        await api.files.patch(file.id, { starred: anyUnstarred }, file.etag);
        succeeded += 1;
      } catch (err) {
        failed.push({ name: file.name, message: formatApiErrorMessage(err) });
      }
    }
    if (succeeded > 0) {
      await refreshFiles();
      toast(
        en
          ? `${anyUnstarred ? 'Starred' : 'Unstarred'} ${succeeded}`
          : anyUnstarred
            ? `已为 ${succeeded} 项加星标`
            : `已取消 ${succeeded} 项星标`,
      );
    }
    if (failed.length > 0) {
      toast(
        `${en ? 'Could not update stars: ' : '星标更新失败：'}${failed.map((f) => `${f.name} (${f.message})`).join(en ? ', ' : '、')}`,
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
    const first = state.files.find((f) => f.id === ids[0]) ?? selected[0];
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
    <div id="selection-bar">
      <div className="mp-batch" role="group" aria-label={en ? 'Bulk actions' : '批量操作'}>
        <span id="selection-count" aria-live="polite" className="tabular-nums">
          {en ? `${count} selected` : `已选 ${count} 项`}
        </span>
        <button
          id="batch-download-btn"
          type="button"
          disabled={busy || !state.features.download_enabled}
          onClick={() => downloadItems(ids)}
        >
          <Icon name="download" className="h-3.5 w-3.5" />
          {en ? 'Download' : '下载'}
        </button>
        <button id="batch-move-btn" type="button" disabled={busy} onClick={handleMove}>
          <Icon name="folder-input" className="h-3.5 w-3.5" />
          {en ? 'Move' : '移动'}
        </button>
        <button type="button" popoverTarget="mp-batch-more">
          <Icon name="more-vertical" className="h-4 w-4" />
          {en ? 'More' : '更多'}
        </button>
        <div
          id="mp-batch-more"
          popover="auto"
          onClickCapture={(event) => {
            if (
              (event.target as Element).closest('button') &&
              event.currentTarget.matches(':popover-open')
            )
              event.currentTarget.hidePopover();
          }}
        >
          <button
            type="button"
            id="batch-category-btn"
            disabled={busy}
            onClick={() => openModal(<ClassifyDialog ids={ids} />)}
          >
            <Icon name="tags" className="h-4 w-4" />
            {en ? 'Categories' : '分类'}
          </button>
          {selected.length === count && (
            <>
              {selected.every(isZip) && (
                <button
                  disabled={busy}
                  type="button"
                  onClick={() => openModal(<ArchiveDialog files={selected} extract />)}
                >
                  <Icon name="folder-open" className="h-4 w-4" />
                  {en ? 'Extract to…' : '解压到…'}
                </button>
              )}
              <button
                disabled={busy}
                type="button"
                onClick={() => openModal(<ArchiveDialog files={selected} />)}
              >
                <Icon name="archive" className="h-4 w-4" />
                {en ? 'Compress' : '压缩'}
              </button>
            </>
          )}
          {state.features.download_enabled && (
            <button
              type="button"
              id="batch-archive-btn"
              disabled={busy}
              onClick={() => void archive()}
            >
              <Icon name="download-cloud" className="h-4 w-4" />
              {en ? 'Download ZIP' : '打包下载'}
            </button>
          )}

          <button
            id="batch-star-btn"
            type="button"
            disabled={busy}
            onClick={() => void handleStar()}
          >
            <Icon name="star" className="h-3.5 w-3.5" />
            {anyUnstarred ? (en ? 'Star' : '加星标') : en ? 'Unstar' : '取消星标'}
          </button>

          <button
            id="batch-copy-btn"
            type="button"
            disabled={busy}
            onClick={() => void handleCopy()}
          >
            <Icon name="copy" className="h-3.5 w-3.5" />
            {en ? 'Copy' : '复制'}
          </button>
          <button id="batch-share-btn" type="button" disabled={busy} onClick={handleShare}>
            <Icon name="share-2" className="h-3.5 w-3.5" />
            {count > 1 ? (en ? 'Share first item' : '分享首项') : en ? 'Share' : '分享'}
          </button>
          <button
            id="batch-delete-btn"
            type="button"
            disabled={busy}
            onClick={() => void handleDelete()}
            style={{ color: 'var(--rx-red-11)' }}
          >
            <Icon name="trash-2" className="h-3.5 w-3.5" />
            {en ? 'Delete' : '删除'}
          </button>
        </div>
        <button
          id="batch-clear-btn"
          type="button"
          onClick={() => set('selectedIds', new Set<string>())}
          aria-label={en ? 'Clear selection' : '取消选择'}
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
    </div>
  );
}
