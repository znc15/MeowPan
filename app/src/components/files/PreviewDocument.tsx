import { useCallback, useEffect, useRef, useState } from 'react';
import { ExternalLink, Pencil } from 'lucide-react';
import { api } from '../../lib/api';
import { formatError } from '../../lib/i18n/errors';
import { useResource } from '../../lib/resources';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import Spinner from '../ui/Spinner';
import { editable } from './FileExtras';
import { isNonChineseLocale } from '../../lib/appearance';

const editLimit = 2 * 1024 * 1024;

type Props = {
  file: FileItem;
  url: string;
  onEdit: (text: string) => void;
  onError: () => void;
  onUnsupported: () => void;
};

export function PreviewDocument({ file, url, onEdit, onError, onUnsupported }: Props) {
  const { state } = useApp();
  const en = isNonChineseLocale(state.locale);
  const pdf = file.type === 'pdf';
  const readOnly = !pdf && (file.size > editLimit || !editable(file));
  const [content, setContent] = useState<string>();
  const canShowPDF = navigator.pdfViewerEnabled !== false;

  useEffect(() => {
    if (pdf && !canShowPDF) return;
    const controller = new AbortController();
    const { signal } = controller;
    let blobUrl: string | undefined;
    async function load() {
      const result = await fetch(url, {
        credentials: 'include',
        cache: 'no-store',
        signal,
        method: readOnly ? 'HEAD' : 'GET',
      });
      if (signal.aborted) return;
      if (!result.ok) throw Error();
      const type = result.headers.get('Content-Type')?.split(';')[0];
      if (pdf) {
        // Only the server's sniffed PDF response may enter the native PDF viewer.
        if (type !== 'application/pdf') throw Error();
        const blob = await result.blob();
        if (signal.aborted) return;
        blobUrl = URL.createObjectURL(blob);
        setContent(blobUrl);
      } else if (readOnly) {
        if (type !== 'text/plain') return onUnsupported();
        setContent(url);
      } else {
        const text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(
          await result.arrayBuffer(),
        );
        if (text.includes('\u0000')) throw Error();
        if (!signal.aborted) setContent(text);
      }
    }
    void load().catch(() => {
      if (!signal.aborted) onError();
    });
    return () => {
      controller.abort();
      if (blobUrl) URL.revokeObjectURL(blobUrl);
    };
  }, [canShowPDF, readOnly, pdf, url, onError, onUnsupported]);

  if (pdf && !canShowPDF) {
    return (
      <div className="mp-preview-stage grid place-items-center text-center p-4">
        {en ? 'This browser has no PDF viewer.' : '当前浏览器未提供 PDF 阅读器'}
      </div>
    );
  }
  if (content === undefined)
    return (
      <div className="mp-preview-stage grid place-items-center">
        <Spinner />
      </div>
    );
  if (pdf || readOnly)
    return (
      <>
        <iframe
          className="mp-preview-stage"
          title={file.name}
          sandbox={pdf ? undefined : ''}
          src={pdf && !state.features.download_enabled ? content + '#toolbar=0' : content}
          onError={onError}
        />
        {pdf && state.features.download_enabled && (
          <div className="mp-preview-tools">
            <a className="mp-text" href={content} target="_blank" rel="noopener noreferrer">
              <ExternalLink size={16} />
              {en ? 'Open in new tab' : '新标签页打开'}
            </a>
          </div>
        )}
      </>
    );
  return (
    <>
      <pre className="mp-preview-stage mp-preview-text" tabIndex={0}>
        {content}
      </pre>
      <TextActions file={file} edit={() => onEdit(content)} />
    </>
  );
}

function TextActions({ file, edit }: { file: FileItem; edit: () => void }) {
  const en = isNonChineseLocale(useApp().state.locale);
  const { data, error, reload } = useResource(useCallback(() => api.files.get(file.id), [file.id]));
  const count = data?.versions.length;
  const locked = file.locked || data?.node.locked;
  return (
    <div className="mp-preview-tools">
      <button className="mp-tonal" type="button" disabled={locked} onClick={edit}>
        <Pencil size={16} />
        {locked ? (en ? 'Locked' : '已锁定') : en ? 'Edit' : '编辑'}
      </button>
      <span className="mp-sub">
        {en ? 'Version ' : '版本 '}
        {file.version ?? '—'}
        {count != null && (en ? ' / ' + count + ' total' : ' / 共 ' + count + ' 个版本')}
      </span>
      {error && (
        <button type="button" className="mp-text" onClick={reload}>
          {en ? 'Retry details' : '重试获取详情'}
        </button>
      )}
    </div>
  );
}

type EditorProps = {
  file: FileItem;
  text: string;
  onDone: (saved?: FileItem) => void;
};

export function PreviewEditor({ file, text, onDone }: EditorProps) {
  const { state, set, refreshFiles, refreshUser, toast } = useApp();
  const en = isNonChineseLocale(state.locale);
  const editor = useRef<HTMLTextAreaElement>(null);
  const [draft, change] = useState(text);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [confirm, ask] = useState(false);
  const dirty = draft !== text;
  const cancel = useCallback(() => {
    if (saving) return;
    if (!dirty) onDone();
    else if (confirm) {
      ask(false);
      editor.current?.focus();
    } else ask(true);
  }, [saving, dirty, confirm, onDone]);

  useEffect(() => {
    const backdrop = document.getElementById('modal-root');
    const outside = (e: MouseEvent) => {
      if (e.target === backdrop) e.stopPropagation();
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      if (!e.isComposing && !e.repeat) cancel();
    };
    const unload = (e: BeforeUnloadEvent) => e.preventDefault();
    const address = location.href;
    const back = (e: PopStateEvent) => {
      e.stopImmediatePropagation();
      history.pushState({}, '', address);
      if (!saving) ask(true);
    };
    backdrop?.addEventListener('click', outside, true);
    window.addEventListener('keydown', escape, true);
    if (dirty) {
      window.addEventListener('beforeunload', unload);
      window.addEventListener('popstate', back, true);
    }
    return () => {
      backdrop?.removeEventListener('click', outside, true);
      window.removeEventListener('keydown', escape, true);
      window.removeEventListener('beforeunload', unload);
      window.removeEventListener('popstate', back, true);
    };
  }, [cancel, dirty, saving]);

  async function save() {
    if (new Blob([JSON.stringify({ content: draft })]).size > editLimit) {
      setError(en ? 'Shorten the text to save it online.' : '内容过大，请缩减后保存');
      return;
    }
    setSaving(true);
    setError('');
    try {
      const saved = await api.files.saveContent(file.id, draft, file.version);
      set('inspectedId', file.id);
      toast(en ? 'New version saved' : '新版本已保存', 'success');
      onDone({ ...file, size: Number(saved.size_bytes), version: saved.version, etag: saved.etag });
      void refreshFiles();
      void refreshUser();
    } catch (err) {
      setError(formatError(state.locale, err));
      setSaving(false);
    }
  }

  return (
    <>
      <textarea
        className="mp-preview-stage mp-preview-text"
        ref={editor}
        spellCheck={false}
        autoFocus
        readOnly={saving}
        aria-label={en ? 'Text content' : '文本内容'}
        value={draft}
        onChange={(e) => {
          change(e.target.value);
          ask(false);
          setError('');
        }}
      />
      <div className="mp-preview-tools mp-preview-editor">
        {confirm ? (
          <>
            <span role="alert">{en ? 'Discard changes?' : '放弃未保存的修改？'}</span>
            <button type="button" className="mp-danger" onClick={() => onDone()}>
              {en ? 'Discard' : '放弃修改'}
            </button>
            <button type="button" className="mp-button" onClick={cancel}>
              {en ? 'Keep editing' : '继续编辑'}
            </button>
          </>
        ) : (
          <>
            {error && <span role="alert">{error}</span>}
            <button type="button" className="mp-text" disabled={saving} onClick={cancel}>
              {en ? 'Cancel' : '取消'}
            </button>
            <button type="button" className="mp-button" disabled={saving || !dirty} onClick={save}>
              {saving ? (en ? 'Saving…' : '正在保存…') : en ? 'Save new version' : '保存为新版本'}
            </button>
          </>
        )}
      </div>
    </>
  );
}
