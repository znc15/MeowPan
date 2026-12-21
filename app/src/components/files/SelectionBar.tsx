import { browserDownload } from '../../features/fileDownload';
import { ClassifyDialog } from '../../features/Categories';
import { ArchiveDialog, BatchRenameDialog } from '../../features/LazyWorkspaceDialogs';
import { useLayoutEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../lib/api';
import { formatError } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import { Icon } from '../ui/Icon';
import { MoveDialog, RenameDialog, ShareDialog } from './FileDialogs';
import { useFileActions, useOperationFeedback } from './fileUtils';
import type { FileItem } from '../../lib/types';
import './selection-bar.css';
import { isNonChineseLocale } from '../../lib/appearance';

function isZip(file: FileItem) {
  return file.type !== 'folder' && /\.zip$/i.test(file.name);
}

export default function SelectionBar() {
  const { state, set, toast, openModal, refreshFiles } = useApp();
  const notify = useOperationFeedback();
  const { trashItems, downloadFile, downloadZip } = useFileActions();
  const [busy, setBusy] = useState(false);
  const count = state.selectedIds.size;
  const visible = count > 0;
  const en = isNonChineseLocale(state.locale);

  const bar = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const showNames = width >= (en ? 620 : 540);
  const showTools = width >= (en ? 850 : 710);

  useLayoutEffect(() => {
    if (!visible || !bar.current) return;
    const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width));
    observer.observe(bar.current);
    return () => observer.disconnect();
  }, [visible]);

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

  const hasFolder = selected.some((f) => f.type === 'folder');
  const pack = hasFolder || selected.length > 1;
  const zipLabel = en ? 'Download ZIP' : '打包下载';
  const anyUnstarred = selected.some((file) => !file.starred);
  const handleStar = async () => {
    if (busy) return;
    setBusy(true);
    try {
      const result = await api.files.batch({
        operation: 'star',
        starred: anyUnstarred,
        items: selected.map((f) => ({ id: f.id, etag: f.etag || String(f.version) })),
      });
      const failures = result.items.filter((item) => item.error);
      const changed = result.items.filter((item) => item.changed).length;
      if (failures.length) {
        const done = new Set(result.items.filter((item) => !item.error).map((item) => item.id));
        set('selectedIds', (prev) => new Set([...prev].filter((id) => !done.has(id))));
      }
      await refreshFiles();
      if (failures[0]?.error) {
        const message = formatError(state.locale, new ApiError(200, failures[0].error));
        notify(
          en
            ? `Updated ${changed}, failed ${failures.length}: ${message}`
            : `已更新 ${changed} 项，${failures.length} 项失败：${message}`,
          result.operation_id,
          'error',
        );
      } else {
        notify(
          en
            ? `${anyUnstarred ? 'Starred' : 'Unstarred'} ${changed}`
            : anyUnstarred
              ? `已为 ${changed} 项加星标`
              : `已取消 ${changed} 项星标`,
          result.operation_id,
        );
      }
    } catch (error) {
      toast(formatError(state.locale, error), 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleShare = () => {
    openModal(count === 1 ? <ShareDialog file={selected[0]} /> : <ShareDialog files={selected} />);
  };

  const handleDelete = async () => {
    if (busy) return;
    setBusy(true);
    try {
      await trashItems(ids);
    } finally {
      setBusy(false);
    }
  };

  const names = (
    <>
      <button
        id="batch-copy-btn"
        type="button"
        disabled={busy}
        onClick={() => openModal(<MoveDialog ids={ids} copy />)}
      >
        <Icon name="copy" className="h-4 w-4" />
        {en ? 'Copy to…' : '复制到…'}
      </button>
      <button
        id="batch-rename-btn"
        type="button"
        disabled={busy || selected.length !== count}
        onClick={() =>
          openModal(
            count > 1 ? (
              <BatchRenameDialog files={selected} />
            ) : (
              <RenameDialog file={selected[0]} />
            ),
          )
        }
      >
        <Icon name="pencil" className="h-4 w-4" />
        {en ? 'Rename' : count > 1 ? '批量重命名' : '重命名'}
      </button>
    </>
  );
  const tools = (
    <>
      <button
        id="batch-star-btn"
        type="button"
        disabled={busy || selected.length !== count}
        onClick={() => void handleStar()}
      >
        <Icon name="star" className="h-4 w-4" />
        {anyUnstarred ? (en ? 'Star' : '加星标') : en ? 'Unstar' : '取消星标'}
      </button>
      <button
        type="button"
        id="batch-category-btn"
        disabled={busy}
        onClick={() => openModal(<ClassifyDialog ids={ids} />)}
      >
        <Icon name="tags" className="h-4 w-4" />
        {en ? 'Categories' : '分类'}
      </button>
    </>
  );

  return (
    <div id="selection-bar" ref={bar}>
      <div className="mp-batch" role="group" aria-label={en ? 'Bulk actions' : '批量操作'}>
        <span id="selection-count" aria-live="polite" className="tabular-nums">
          {en ? `${count} selected` : `已选 ${count} 项`}
        </span>
        {state.features.download_enabled && (
          <button
            id="batch-download-btn"
            aria-label={pack ? zipLabel : undefined}
            type="button"
            disabled={busy || selected.length !== count}
            onClick={() => (pack ? downloadZip(selected) : downloadFile(selected[0]))}
          >
            <Icon name="download" className="h-3.5 w-3.5" />
            {pack ? (width < 375 && en ? 'ZIP' : zipLabel) : en ? 'Download' : '下载'}
          </button>
        )}
        <button
          id="batch-move-btn"
          type="button"
          disabled={busy}
          onClick={() => openModal(<MoveDialog ids={ids} />)}
        >
          <Icon name="folder-input" className="h-3.5 w-3.5" />
          {en ? 'Move' : '移动'}
        </button>
        {showNames && names}
        {showTools && tools}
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
          {!showNames && names}
          {!showTools && tools}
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
          {state.features.download_enabled && !hasFolder && (
            <button
              type="button"
              id="batch-archive-btn"
              disabled={busy || selected.length !== count}
              onClick={() => (pack ? ids.forEach(browserDownload) : downloadZip(selected))}
            >
              <Icon name="download-cloud" className="h-4 w-4" />
              {pack ? (en ? 'Download separately' : '分别下载') : zipLabel}
            </button>
          )}
          <button
            id="batch-share-btn"
            type="button"
            disabled={busy || selected.length !== count}
            onClick={handleShare}
          >
            <Icon name="share-2" className="h-3.5 w-3.5" />
            {en ? 'Share' : '分享'}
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
