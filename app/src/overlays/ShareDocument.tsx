import { useEffect, useState } from 'react';
import Spinner from '../components/ui/Spinner';
import { useApp } from '../lib/store';
import { isNonChineseLocale } from '../lib/appearance';

const textLimit = 256 * 1024;

interface Props {
  name: string;
  url: string;
  pdf: boolean;
  canDownload: boolean;
  onError: () => void;
}

export default function ShareDocument({ name, url, pdf, canDownload, onError }: Props) {
  const en = isNonChineseLocale(useApp().state.locale);
  const unsupported = pdf && navigator.pdfViewerEnabled === false;
  const [content, setContent] = useState<{ value: string; truncated?: boolean }>();

  useEffect(() => {
    if (unsupported) return;
    const controller = new AbortController();
    const { signal } = controller;
    let blobUrl: string | undefined;

    async function load() {
      const response = await fetch(url, {
        credentials: 'include',
        cache: 'no-store',
        signal,
        // Request one extra byte so an exact-size file is not marked as truncated.
        headers: pdf ? undefined : { Range: `bytes=0-${textLimit}` },
      });
      if (signal.aborted) return;
      if (
        !pdf &&
        response.status === 416 &&
        response.headers.get('Content-Range') === 'bytes */0'
      ) {
        setContent({ value: '' });
        return;
      }
      if (!response.ok) throw Error();
      if (pdf) {
        const type = response.headers.get('Content-Type')?.split(';')[0].trim().toLowerCase();
        if (type !== 'application/pdf') throw Error();
        const blob = await response.blob();
        if (signal.aborted) return;
        blobUrl = URL.createObjectURL(blob);
        setContent({ value: blobUrl });
        return;
      }
      const bytes = new Uint8Array(await response.arrayBuffer());
      if (signal.aborted) return;
      const truncated = bytes.length > textLimit;
      // Leave a partial UTF-8 character at the range boundary undecoded.
      const value = new TextDecoder('utf-8', { fatal: true }).decode(bytes.subarray(0, textLimit), {
        stream: truncated,
      });
      if (value.includes('\u0000')) throw Error();
      setContent({ value, truncated });
    }
    void load().catch(() => {
      if (!signal.aborted) onError();
    });
    return () => {
      controller.abort();
      if (blobUrl) URL.revokeObjectURL(blobUrl);
    };
  }, [url, pdf, unsupported, onError]);

  if (unsupported) {
    return (
      <p className="md-container rounded-[12px] p-5 text-center text-[14px] md-text-variant">
        {en ? 'This browser has no PDF viewer.' : '当前浏览器未提供 PDF 阅读器'}
      </p>
    );
  }
  if (!content) return <Spinner label={en ? 'Loading preview' : '正在加载预览'} />;
  if (pdf) {
    return (
      <iframe
        title={en ? `Preview: ${name}` : `${name} 预览`}
        className="md-container block h-[65dvh] min-h-72 w-full rounded-[12px] border-0"
        src={canDownload ? content.value : content.value + '#toolbar=0'}
        onError={onError}
      />
    );
  }
  return (
    <div className="md-container min-w-0 rounded-[12px]">
      {content.truncated && (
        <p role="status" className="px-4 pt-3 text-[12px] md-text-variant">
          {en ? 'Showing the first 256 KiB' : '仅显示前 256 KiB'}
        </p>
      )}
      <pre
        data-share-text
        tabIndex={0}
        aria-label={name}
        className="max-h-[60dvh] min-h-40 select-text overflow-auto whitespace-pre-wrap p-4 font-mono text-[14px] leading-relaxed md-text [overflow-wrap:anywhere]"
      >
        {content.value || (en ? 'This file is empty' : '此文件为空')}
      </pre>
    </div>
  );
}
