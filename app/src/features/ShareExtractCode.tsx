import { useEffect, useRef, useState } from 'react';
import { Icon } from '../components/ui/Icon';
import { ApiError } from '../lib/api';
import { formatError } from '../lib/i18n/errors';
import type { Locale } from '../lib/i18n';
import { useApp } from '../lib/store';
import type { Share } from '../lib/types';
import { fetchShareCode } from './shareExtractCodeApi';
import './share-extract-code.css';
import { isNonChineseLocale } from '../lib/appearance';

type CodeViewState =
  | { kind: 'idle' }
  | { kind: 'loading' }
  | { kind: 'revealed'; code: string }
  | { kind: 'unavailable' }
  | { kind: 'error'; message: string; retryable: boolean };

const ENGLISH_CODE_ERRORS: Record<string, string> = {
  请使用登录会话查看提取码: 'Sign in with a browser session to view access codes.',
  站点已关闭分享: 'Public sharing is turned off for this site.',
  该用户组已关闭分享: 'Sharing is disabled for your group.',
  收集文件夹暂不可用: 'This file request folder is currently unavailable.',
  原分享已关闭: 'The original share is no longer active.',
  再分享授权已失效: 'The original resharing permission is no longer active.',
};

function copyFallback(text: string): boolean {
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.appendChild(ta);
  ta.select();
  let ok: boolean;
  try {
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }
  document.body.removeChild(ta);
  return ok;
}

function formatCodeError(locale: Locale, error: unknown): { message: string; retryable: boolean } {
  const en = isNonChineseLocale(locale);
  if (error instanceof ApiError) {
    if (error.status === 404 || error.code === 'RESOURCE_NOT_FOUND') {
      return {
        message: en
          ? 'This link is expired, revoked, or has no access code.'
          : '该分享已失效、已撤销或未设置提取码。',
        retryable: false,
      };
    }
    if (error.status === 401 || error.code === 'SESSION_EXPIRED') {
      return {
        message: en ? 'Your session expired. Sign in again.' : '登录状态已失效，请重新登录。',
        retryable: false,
      };
    }
    if (error.status === 403 || error.code === 'PERMISSION_DENIED') {
      return {
        message: en
          ? (ENGLISH_CODE_ERRORS[error.message] ?? 'You cannot view this access code.')
          : error.message || '当前凭据无法查看提取码，请使用登录会话重试。',
        retryable: false,
      };
    }
    return { message: formatError(locale, error), retryable: true };
  }
  return { message: formatError(locale, error), retryable: true };
}

export default function ShareExtractCode({
  share,
  revision,
  disabled,
  onRequestReset,
  onRefresh,
}: {
  share: Share;
  revision: number;
  disabled?: boolean;
  onRequestReset: () => void;
  onRefresh: () => void;
}) {
  const { state, toast } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [view, setView] = useState<CodeViewState>({ kind: 'idle' });
  const abortRef = useRef<AbortController | null>(null);
  const reqSeqRef = useRef(0);
  const codeRef = useRef<HTMLElement | null>(null);
  const localeRef = useRef(state.locale);
  const resetKey = `${state.user.id ?? ''}|${share.id}|${revision}`;
  const [trackedKey, setTrackedKey] = useState(resetKey);

  useEffect(() => {
    localeRef.current = state.locale;
  }, [state.locale]);

  if (trackedKey !== resetKey) {
    setTrackedKey(resetKey);
    if (view.kind !== 'idle') setView({ kind: 'idle' });
  }

  useEffect(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    reqSeqRef.current += 1;
    return () => {
      abortRef.current?.abort();
      abortRef.current = null;
      reqSeqRef.current += 1;
    };
  }, [resetKey]);

  if (!share.hasPassword) return null;

  const hide = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    reqSeqRef.current += 1;
    setView({ kind: 'idle' });
  };

  const reveal = async () => {
    if (view.kind === 'loading') return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    const seq = ++reqSeqRef.current;
    setView({ kind: 'loading' });
    try {
      const data = await fetchShareCode(share.id, controller.signal);
      if (controller.signal.aborted || reqSeqRef.current !== seq) return;
      if (data.available && data.extract_code) {
        setView({ kind: 'revealed', code: data.extract_code });
      } else {
        setView({ kind: 'unavailable' });
      }
    } catch (err) {
      if (controller.signal.aborted || reqSeqRef.current !== seq) return;
      if (err instanceof Error && err.name === 'AbortError') return;
      const formatted = formatCodeError(localeRef.current, err);
      setView({ kind: 'error', message: formatted.message, retryable: formatted.retryable });
      if (err instanceof ApiError && (err.status === 404 || err.status === 403)) {
        onRefresh();
      }
    } finally {
      if (abortRef.current === controller) abortRef.current = null;
    }
  };

  const copyCode = (code: string) => {
    const okMsg = en ? 'Code copied' : '已复制提取码';
    const manualFallback = () => {
      if (copyFallback(code)) {
        toast(okMsg);
        return;
      }
      if (codeRef.current) {
        const selection = window.getSelection();
        if (selection) {
          const range = document.createRange();
          range.selectNodeContents(codeRef.current);
          selection.removeAllRanges();
          selection.addRange(range);
        }
      }
      toast(en ? 'Select and copy the code manually' : '请手动选择并复制提取码', 'error');
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(code).then(() => toast(okMsg), manualFallback);
    } else {
      manualFallback();
    }
  };

  if (view.kind === 'unavailable') {
    return (
      <div
        data-share-code-box={share.id}
        data-share-code-state="unavailable"
        className="mp-share-code-notice mp-status-warn"
      >
        <div className="mp-share-code-notice-body">
          <Icon name="alert-triangle" className="mt-0.5 h-4 w-4 shrink-0" />
          <span>
            {en
              ? 'This older share does not store a readable access code. Its current code still works for visitors. Reset the code if you want to view it later.'
              : '该旧分享未保存可读取的提取码密文，原提取码仍可正常访问。如需后续查看，请显式重设提取码。'}
          </span>
        </div>
        <div className="mp-share-code-notice-actions">
          <button
            type="button"
            data-share-code-hide={share.id}
            onClick={hide}
            className="md-btn-text mp-share-code-btn"
          >
            {en ? 'Hide' : '收起'}
          </button>
          <button
            type="button"
            data-share-code-reset={share.id}
            disabled={disabled}
            onClick={onRequestReset}
            className="md-btn-tonal md-ripple mp-share-code-btn disabled:cursor-not-allowed disabled:opacity-50"
          >
            <Icon name="key-round" className="h-3.5 w-3.5" />
            {en ? 'Reset code' : '重设提取码'}
          </button>
        </div>
      </div>
    );
  }

  if (view.kind === 'error') {
    return (
      <div
        role="alert"
        data-share-code-box={share.id}
        data-share-code-state="error"
        className="mp-share-code-notice mp-status-error"
      >
        <div className="mp-share-code-notice-body">
          <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
          <span>{view.message}</span>
        </div>
        <div className="mp-share-code-notice-actions">
          <button
            type="button"
            data-share-code-hide={share.id}
            onClick={hide}
            className="md-btn-text mp-share-code-btn"
          >
            {en ? 'Dismiss' : '收起'}
          </button>
          {view.retryable && (
            <button
              type="button"
              data-share-code-retry={share.id}
              onClick={() => void reveal()}
              className="md-btn-tonal md-ripple mp-share-code-btn"
            >
              <Icon name="refresh-cw" className="h-3.5 w-3.5" />
              {en ? 'Retry' : '重试'}
            </button>
          )}
        </div>
      </div>
    );
  }

  if (view.kind === 'revealed') {
    return (
      <div
        data-share-code-box={share.id}
        data-share-code-state="revealed"
        className="mp-share-code md-sheet mp-hairline"
      >
        <div className="mp-share-code-main">
          <span className="mp-share-code-label">
            <Icon name="key-round" className="h-3.5 w-3.5 shrink-0" />
            {en ? 'Access code' : '提取码'}
          </span>
          <code ref={codeRef} data-share-code-value={share.id} className="mp-share-code-val">
            {view.code}
          </code>
        </div>
        <div className="mp-share-code-actions">
          <button
            type="button"
            data-share-code-copy={share.id}
            aria-label={en ? 'Copy access code' : '复制提取码'}
            onClick={() => copyCode(view.code)}
            className="md-btn-tonal md-ripple mp-share-code-btn"
          >
            <Icon name="copy" className="h-3.5 w-3.5" />
            {en ? 'Copy' : '复制'}
          </button>
          <button
            type="button"
            data-share-code-hide={share.id}
            aria-label={en ? 'Hide access code' : '隐藏提取码'}
            onClick={hide}
            className="md-btn-text mp-share-code-btn"
          >
            <Icon name="eye-off" className="h-3.5 w-3.5" />
            {en ? 'Hide' : '隐藏'}
          </button>
        </div>
      </div>
    );
  }

  return (
    <div
      data-share-code-box={share.id}
      data-share-code-state={view.kind}
      className="mp-share-code md-sheet mp-hairline"
    >
      <div className="mp-share-code-main">
        <span className="mp-share-code-label">
          <Icon name="key-round" className="h-3.5 w-3.5 shrink-0" />
          {en ? 'Access code' : '提取码'}
        </span>
        <span className="mp-share-code-mask" aria-hidden="true">
          ••••••••
        </span>
      </div>
      <div className="mp-share-code-actions">
        <button
          type="button"
          data-share-code-reveal={share.id}
          disabled={view.kind === 'loading'}
          aria-busy={view.kind === 'loading'}
          onClick={() => void reveal()}
          className="md-btn-text md-ripple mp-hairline mp-share-code-btn disabled:cursor-not-allowed disabled:opacity-50"
        >
          <Icon name="eye" className="h-3.5 w-3.5" />
          {view.kind === 'loading'
            ? en
              ? 'Loading…'
              : '读取中…'
            : en
              ? 'View code'
              : '查看提取码'}
        </button>
      </div>
    </div>
  );
}
