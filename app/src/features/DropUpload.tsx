import { useEffect, useRef, useState, type DragEvent } from 'react';
import { Check, CloudUpload, Inbox, RotateCw, Send, Square, X } from 'lucide-react';
import { ApiError, requestData, type NodeDTO } from '../lib/api';
import { formatBytes } from '../lib/format';
import type { Locale } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import ShareExpiry from './ShareExpiry';
import './DropUpload.css';
import { isNonChineseLocale } from '../lib/appearance';

interface DropProps {
  token: string;
  folder: NodeDTO;
  authVersion: number;
  owner: string;
  expiresAt: string | null;
  maxBytes: number;
}

interface Item {
  key: string;
  file: File;
  status: 'queued' | 'uploading' | 'submitted' | 'stopped' | 'failed' | 'oversize';
  error?: unknown;
}

function submissionId() {
  if (crypto.randomUUID) return crypto.randomUUID();
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  return [
    hex.slice(0, 8),
    hex.slice(8, 12),
    hex.slice(12, 16),
    hex.slice(16, 20),
    hex.slice(20),
  ].join('-');
}

function describeError(error: unknown, locale: Locale) {
  const en = isNonChineseLocale(locale);
  if (error instanceof ApiError) {
    if (error.status === 413 || error.message === '超过单文件大小上限')
      return en ? 'This file is too large.' : '文件超过大小上限';
    if (error.message === '文件名无效')
      return en ? 'Rename this file and select it again.' : '文件名无效，请重命名后重新选择';
    if (error.message === '待审核文件已满')
      return en ? 'The inbox is full. Try again later.' : '投稿箱已满，请稍后重试';
    if (error.status === 403 || error.status === 412)
      return en ? 'Access changed. Reopen this link.' : '收集权限已变化，请重新打开链接';
    if (error.status === 404 || error.status === 410)
      return en ? 'This link is unavailable or has expired.' : '链接已失效或过期';
    if (error.status === 429) return en ? 'Too many submissions.' : '提交过于频繁';
  }
  return formatError(locale, error);
}

export default function DropUpload({
  token,
  folder,
  authVersion,
  owner,
  expiresAt,
  maxBytes,
}: DropProps) {
  const { locale, authenticated, user } = useApp().state;
  const en = isNonChineseLocale(locale);
  const input = useRef<HTMLInputElement>(null);
  const queue = useRef<HTMLUListElement>(null);
  const active = useRef<AbortController | null>(null);
  const [items, setItems] = useState<Item[]>([]);
  const [dragging, setDragging] = useState(false);
  const [folderDropped, setFolderDropped] = useState(false);
  const [cooldown, setCooldown] = useState(0);
  const busy = items.some((item) => item.status === 'uploading');
  const submitted = items.filter((item) => item.status === 'submitted').length;
  const waiting = items.filter(
    ({ status }) => status === 'queued' || status === 'stopped' || status === 'failed',
  );
  const retry = waiting.some((item) => item.status !== 'queued');
  const choose = items.length ? (en ? 'Add files' : '添加文件') : en ? 'Choose files' : '选择文件';

  useEffect(() => {
    const stop = () => active.current?.abort();
    window.addEventListener('pagehide', stop);
    return () => {
      window.removeEventListener('pagehide', stop);
      stop();
    };
  }, []);

  useEffect(() => {
    if (!cooldown) return;
    const timer = window.setTimeout(() => setCooldown(cooldown - 1), 1000);
    return () => window.clearTimeout(timer);
  }, [cooldown]);

  useEffect(() => {
    const row = queue.current?.querySelector(
      busy
        ? '[data-status="uploading"]'
        : '[data-status="failed"], [data-status="stopped"], [data-status="oversize"], [data-status="queued"]',
    );
    row?.scrollIntoView({ block: 'nearest' });
  }, [items, busy]);

  function addFiles(files: FileList) {
    if (busy) return;
    const added = Array.from(files, (file): Item => ({
      key: submissionId(),
      file,
      status: file.size > maxBytes ? 'oversize' : 'queued',
    }));
    setFolderDropped(false);
    setItems([...items, ...added]);
  }

  function drop(event: DragEvent) {
    event.preventDefault();
    setDragging(false);
    if (busy) return;
    if (
      Array.from(event.dataTransfer.items).some((item) => item.webkitGetAsEntry?.()?.isDirectory)
    ) {
      setFolderDropped(true);
      return;
    }
    addFiles(event.dataTransfer.files);
  }

  async function submit() {
    if (active.current) return;
    setFolderDropped(false);
    const controller = new AbortController();
    active.current = controller;
    const { signal } = controller;
    for (const { file, key } of waiting) {
      if (signal.aborted) break;
      const update = (status: Item['status'], error?: unknown) =>
        setItems((list) =>
          list.map((item) => (item.key === key ? { ...item, status, error } : item)),
        );
      update('uploading');
      const params = new URLSearchParams({
        parent_id: folder.id,
        name: file.name,
        auth_version: String(authVersion),
      });
      try {
        const result = await requestData<{ pending: boolean }>(
          '/api/v1/public/shares/' + encodeURIComponent(token) + '/content?' + params,
          {
            method: 'PUT',
            headers: { 'If-Match': String(folder.version), 'Idempotency-Key': key },
            rawBody: file,
            signal,
          },
        );
        if (!result?.pending) throw new Error('未收到提交确认，请重试');
        update('submitted');
      } catch (error) {
        if (signal.aborted) {
          update('stopped');
          break;
        }
        update('failed', error);
        if (error instanceof ApiError && error.status === 429) {
          setCooldown(error.retryAfterSeconds ?? 0);
          break;
        }
        if (
          error instanceof ApiError &&
          ([401, 403, 404, 410, 412].includes(error.status) || error.message === '待审核文件已满')
        )
          break;
      }
    }
    active.current = null;
  }

  const labels = {
    queued: en ? 'Ready' : '待提交',
    uploading: en ? 'Sending…' : '提交中…',
    submitted: en ? 'Awaiting acceptance' : '等待接收',
    stopped: en ? 'Stopped' : '已中断',
    oversize: en
      ? `File limit: ${formatBytes(maxBytes)}`
      : `超过单文件上限 ${formatBytes(maxBytes)}`,
  };

  return (
    <section
      id="share-drop"
      aria-labelledby="share-title"
      className="md-sheet m-auto w-full max-w-xl min-w-0 space-y-5 p-5 text-[14px] md-text sm:p-7"
      onDragOver={(event) => {
        if (!event.dataTransfer.types.includes('Files')) return;
        event.preventDefault();
        event.dataTransfer.dropEffect = busy ? 'none' : 'copy';
        setDragging(!busy);
      }}
      onDragLeave={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false);
      }}
      onDrop={drop}
    >
      <header>
        <div className="flex items-center gap-1.5 text-[12px] font-semibold text-[var(--md-primary)]">
          <Inbox size={16} />
          {en ? 'File request' : '收集文件'}
        </div>
        <h1 id="share-title" className="my-2 break-words text-[20px] font-bold leading-snug">
          {folder.display_name}
        </h1>
        <div className="flex flex-wrap gap-x-4 gap-y-1 text-[12px] md-text-variant">
          {owner && (
            <span className="min-w-0 break-words">
              {en ? 'Recipient: ' : '收件人：'}
              {owner}
            </span>
          )}
          {authenticated && user.name && (
            <span id="share-drop-sender" className="min-w-0 break-words">
              {en ? 'Submitting as: ' : '提交人：'}
              {user.name}
            </span>
          )}
          <ShareExpiry at={expiresAt} />
        </div>
      </header>
      <div>
        <input
          type="file"
          multiple
          hidden
          ref={input}
          id="share-drop-input"
          disabled={busy}
          onChange={(event) => {
            if (event.target.files) addFiles(event.target.files);
            event.target.value = '';
          }}
        />
        <button
          id="share-drop-zone"
          type="button"
          disabled={busy}
          className="mp-drop-zone"
          data-compact={!!items.length}
          data-dragging={dragging}
          onClick={() => input.current?.click()}
        >
          <CloudUpload size={items.length ? 20 : 36} strokeWidth={1.7} />
          <span className="font-semibold">{choose}</span>
          <span className="mp-drop-hint text-[12px] md-text-variant">
            {en ? 'or drop files here' : '或将文件拖到这里'}
          </span>
        </button>
        {folderDropped && (
          <p role="status" className="mt-2 text-[12px] md-text-variant">
            {en ? 'Choose files instead of folders.' : '请选择文件，暂不支持文件夹'}
          </p>
        )}
      </div>
      {items.length > 0 && (
        <div>
          <div className="flex items-center gap-4">
            <div className="min-w-0 flex-1">
              <p id="share-drop-count" role="status" className="font-semibold tabular-nums">
                {en ? 'Submitted' : '已提交'} {submitted} / {items.length}
              </p>
              <progress
                id="share-drop-progress"
                aria-labelledby="share-drop-count"
                value={submitted}
                max={items.length}
              />
            </div>
            {busy ? (
              <button
                id="share-drop-stop"
                type="button"
                className="mp-tonal"
                onClick={() => active.current?.abort()}
              >
                <Square size={14} />
                {en ? 'Stop' : '停止提交'}
              </button>
            ) : (
              waiting.length > 0 && (
                <button
                  id={retry ? 'share-drop-retry' : 'share-drop-submit'}
                  type="button"
                  className="mp-button disabled:cursor-not-allowed disabled:opacity-60"
                  disabled={cooldown > 0}
                  onClick={submit}
                >
                  {retry ? <RotateCw size={16} /> : <Send size={16} />}
                  {retry ? (en ? 'Retry' : '重试') : en ? 'Submit files' : '提交文件'}
                  {cooldown > 0 && <span className="tabular-nums">{cooldown} s</span>}
                </button>
              )
            )}
          </div>
          <ul
            ref={queue}
            id="share-drop-queue"
            className="mt-3 max-h-[min(36dvh,320px)] overflow-y-auto"
          >
            {items.map(({ file, key, status, error }) => (
              <li
                key={key}
                data-status={status}
                className="flex items-center gap-3 border-b-[0.5px] md-border-subtle py-2 last:border-0"
              >
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium" title={file.name}>
                    {file.name}
                  </p>
                  <p className="mt-0.5 flex gap-2 text-[12px] md-text-variant">
                    <span className="shrink-0 tabular-nums">
                      {file.size ? formatBytes(file.size) : '0 B'}
                    </span>
                    <span className="mp-drop-status min-w-0 break-words">
                      {status === 'failed' ? describeError(error, locale) : labels[status]}
                    </span>
                  </p>
                </div>
                {status === 'submitted' ? (
                  <Check className="mx-2.5 text-[var(--rx-green-11)]" size={20} />
                ) : (
                  !busy && (
                    <button
                      type="button"
                      className="md-btn-text grid h-10 w-10 place-items-center rounded-[10px]"
                      aria-label={(en ? 'Remove ' : '移除 ') + file.name}
                      onClick={() => {
                        setItems(items.filter((item) => item.key !== key));
                        setFolderDropped(false);
                      }}
                    >
                      <X size={16} />
                    </button>
                  )
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}
