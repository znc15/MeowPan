import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  ChevronLeft,
  ChevronRight,
  Download,
  Link2,
  Music,
  RefreshCw,
  Share2,
  X,
} from 'lucide-react';
import FileApps from '../../features/FileApps';
import { api } from '../../lib/api';
import { formatBytes, getFileMeta } from '../../lib/format';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import { Icon } from '../ui/Icon';
import { BrowseName } from './BrowseItems';
import { editable } from './FileExtras';
import { PreviewDocument, PreviewEditor } from './PreviewDocument';
import PreviewImage from './PreviewImage';
import './file-preview.css';

function previewable(file: FileItem) {
  return (
    file.type === 'image' ||
    file.type === 'video' ||
    file.type === 'pdf' ||
    ((file.type === 'doc' || file.type === 'code') && editable(file))
  );
}

function isAudio(file: FileItem) {
  return file.mediaKind === 'audio' || file.mimeType?.startsWith('audio/');
}

type Props = {
  file: FileItem;
  onLinks: (file: FileItem) => void;
  onShare: (file: FileItem) => void;
};

export default function FilePreview({ file, onShare, onLinks }: Props) {
  const { state, closeModal } = useApp();
  const en = state.locale === 'en-US';
  const [active, select] = useState(file);
  const [edit, setEdit] = useState<{ file: FileItem; text: string } | null>(null);
  const items = state.files.filter(previewable);
  const index = items.findIndex((item) => item.id === active.id);
  const listed = items[index];
  const current =
    edit?.file ?? (listed && (listed.version ?? 0) >= (active.version ?? 0) ? listed : active);
  const meta = getFileMeta(current.type);
  const previous = items[index - 1];
  const next = index >= 0 ? items[index + 1] : undefined;
  const touch = useRef<React.Touch | null>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const canCreateLink =
    state.features.download_enabled && state.features.public_share_enabled !== false;
  const direct = canCreateLink
    ? en
      ? 'Direct link'
      : '获取直链'
    : en
      ? 'Manage links'
      : '管理直链';
  const share = en ? 'Create share' : '创建分享';
  const download = en ? 'Download' : '下载';
  const close = en ? 'Close' : '关闭';

  useLayoutEffect(() => {
    if (!edit) heading.current?.focus({ preventScroll: true });
  }, [edit]);

  useEffect(() => {
    if (edit || (!previous && !next)) return;
    function navigate(e: KeyboardEvent) {
      if (
        e.defaultPrevented ||
        e.isComposing ||
        e.repeat ||
        e.altKey ||
        e.shiftKey ||
        e.metaKey ||
        e.ctrlKey
      )
        return;
      if (
        e.target instanceof HTMLElement &&
        (e.target.isContentEditable ||
          e.target.closest('input,textarea,select,video,audio,iframe,[role="slider"]'))
      )
        return;
      const target = e.key === 'ArrowLeft' ? previous : e.key === 'ArrowRight' ? next : null;
      if (target) {
        e.preventDefault();
        select(target);
      }
    }
    window.addEventListener('keydown', navigate);
    return () => window.removeEventListener('keydown', navigate);
  }, [edit, previous, next]);

  return (
    <section
      className="mp-preview"
      aria-labelledby="preview-title"
      onTouchStart={(e) => {
        touch.current =
          !edit &&
          e.touches.length === 1 &&
          !(e.target as Element).closest(
            'button,a,input,textarea,select,audio,video,iframe,[data-pan]',
          )
            ? e.touches[0]
            : null;
      }}
      onTouchCancel={() => {
        touch.current = null;
      }}
      onTouchEnd={(e) => {
        const start = touch.current;
        touch.current = null;
        if (!start || e.touches.length || !window.getSelection()?.isCollapsed) return;
        const end = e.changedTouches[0];
        const dx = end.clientX - start.clientX;
        const dy = end.clientY - start.clientY;
        if (Math.abs(dx) < 60 || Math.abs(dx) < Math.abs(dy) * 2) return;
        const target = dx < 0 ? next : previous;
        if (target) select(target);
      }}
    >
      <header className="mp-preview-header mp-hairline-b">
        <span className={`mp-preview-icon ${meta.bg} ${meta.text}`}>
          <Icon name={isAudio(current) ? 'music' : meta.icon} className="h-5 w-5" />
        </span>
        <div className="min-w-0 flex-1" aria-live="polite" aria-atomic="true">
          <h2 ref={heading} tabIndex={-1} id="preview-title" className="font-semibold">
            <BrowseName file={current} />
          </h2>
          <div className="mp-sub flex gap-2">
            <span className="shrink-0">
              {current.size === 0 ? '0 B' : formatBytes(current.size)}
            </span>
            <span className="truncate">{current.policy}</span>
          </div>
        </div>
        {!edit && (
          <>
            <button
              type="button"
              className="mp-preview-btn"
              aria-label={direct}
              title={direct}
              onClick={() => onLinks(current)}
            >
              <Link2 size={18} />
              <span>{direct}</span>
            </button>
            {state.features.public_share_enabled !== false && (
              <button
                type="button"
                className="mp-preview-btn"
                data-action="share"
                data-id={current.id}
                aria-label={share}
                title={share}
                onClick={() => onShare(current)}
              >
                <Share2 size={18} />
                <span>{share}</span>
              </button>
            )}
            {state.features.download_enabled && (
              <a
                className="mp-preview-btn mp-tonal"
                id="modal-download-btn"
                href={api.files.downloadUrl(current.id)}
                download={current.name}
                title={download}
                aria-label={download}
              >
                <Download size={18} />
                <span>{download}</span>
              </a>
            )}
            <button
              type="button"
              className="mp-preview-btn"
              data-close-modal
              aria-label={close}
              title={close}
              onClick={closeModal}
            >
              <X size={20} />
            </button>
          </>
        )}
      </header>
      {edit ? (
        <PreviewEditor
          file={edit.file}
          text={edit.text}
          onDone={(saved) => {
            if (saved) select(saved);
            setEdit(null);
          }}
        />
      ) : (
        <>
          <PreviewBody
            key={current.id + ':' + (current.version ?? current.etag)}
            file={current}
            onEdit={(text) => setEdit({ file: current, text })}
          />
          {index >= 0 && (
            <nav
              className="mp-preview-pager tabular-nums"
              aria-label={en ? 'File preview' : '文件预览'}
            >
              <button
                type="button"
                className="mp-preview-btn"
                aria-label={en ? 'Previous file' : '上一个文件'}
                aria-keyshortcuts="ArrowLeft"
                title={en ? 'Previous file (←)' : '上一个文件 (←)'}
                disabled={!previous}
                onClick={() => select(previous)}
              >
                <ChevronLeft />
              </button>
              <span aria-live="polite" aria-atomic="true">
                {index + 1} / {items.length}
              </span>
              <button
                type="button"
                className="mp-preview-btn"
                aria-label={en ? 'Next file' : '下一个文件'}
                aria-keyshortcuts="ArrowRight"
                title={en ? 'Next file (→)' : '下一个文件 (→)'}
                disabled={!next}
                onClick={() => next && select(next)}
              >
                <ChevronRight />
              </button>
            </nav>
          )}
        </>
      )}
    </section>
  );
}

function PreviewBody({ file, onEdit }: { file: FileItem; onEdit: (text: string) => void }) {
  const { state } = useApp();
  const en = state.locale === 'en-US';
  const [failure, setFailure] = useState<'load' | 'unsupported'>();
  const [attempt, retry] = useState(0);
  const url =
    api.files.previewUrl(file.id) +
    '?version=' +
    encodeURIComponent(file.version ?? file.etag ?? '') +
    (attempt ? '&retry=' + attempt : '');
  const fail = useCallback(() => setFailure('load'), []);
  const unsupported = useCallback(() => setFailure('unsupported'), []);

  if (failure || file.type === 'archive' || file.type === 'folder') {
    return (
      <div className="mp-preview-stage flex flex-col items-center justify-center gap-4 p-4 text-center">
        <Icon name={getFileMeta(file.type).icon} className="h-10 w-10 md-text-variant" />
        {failure === 'load' ? (
          <>
            <p role="alert">{en ? 'Could not load preview' : '预览加载失败'}</p>
            <button
              className="mp-tonal"
              type="button"
              onClick={() => {
                setFailure(undefined);
                retry(attempt + 1);
              }}
            >
              <RefreshCw size={16} />
              {en ? 'Retry' : '重试'}
            </button>
          </>
        ) : (
          <>
            <p>{en ? 'No inline preview for this file' : '此文件暂不支持直接预览'}</p>
            <FileApps file={file} />
          </>
        )}
      </div>
    );
  }
  if (file.type === 'image') return <PreviewImage file={file} url={url} onError={fail} />;
  if (file.type === 'video') {
    const controls = {
      controls: true,
      preload: 'metadata',
      src: url,
      onError: fail,
      ref: stopOnExit,
      controlsList: state.features.download_enabled ? undefined : 'nodownload',
      'aria-label': file.name,
    };
    return (
      <div className="mp-preview-stage flex flex-col items-center justify-center gap-6">
        {isAudio(file) ? (
          <>
            <Music size={56} strokeWidth={1.5} className="text-[var(--md-primary)]" />
            <audio {...controls} />
          </>
        ) : (
          <video {...controls} playsInline />
        )}
      </div>
    );
  }
  return (
    <PreviewDocument
      file={file}
      url={url}
      onEdit={onEdit}
      onError={fail}
      onUnsupported={unsupported}
    />
  );
}

function stopOnExit(player: HTMLMediaElement | null) {
  if (player) return () => player.pause();
}
