import { useRef, useState } from 'react';
import ShareExpiry from '../../features/ShareExpiry';
import { ShareForm, ViewSubmissions, type ShareTarget } from '../../features/ShareCollection';
import Select from '../ui/Select';
import { Icon } from '../ui/Icon';
import { api } from '../../lib/api';
import { isNonChineseLocale } from '../../lib/appearance';
import { mapShareDTO, useApp } from '../../lib/store';
import type { FileItem, Share } from '../../lib/types';

async function copyToClipboard(value: string): Promise<boolean> {
  try {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      await navigator.clipboard.writeText(value);
      return true;
    }
  } catch {
    // Fall through to execCommand fallback.
  }
  try {
    const area = document.createElement('textarea');
    area.value = value;
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(area);
    return ok;
  } catch {
    return false;
  }
}

function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

export function ShareDialog(props: { file: FileItem } | { files: FileItem[] }) {
  const {
    state: { workspacePrefs: defaults, locale },
    toast,
    closeModal,
    refreshCounts,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [usePwd, setUsePwd] = useState(defaults.share_code);
  const [pwd, setPwd] = useState('');
  const [expiry, setExpiry] = useState(String(defaults.share_days));
  const [minimum, setMinimum] = useState('');
  const [expiryError, setExpiryError] = useState('');
  const dateInput = useRef<HTMLInputElement>(null);
  const [result, setResult] = useState<Share | null>(null);
  const [copyFailed, setCopyFailed] = useState(false);
  const linkInputRef = useRef<HTMLInputElement>(null);
  const files = 'file' in props ? [props.file] : props.files;
  const requestCreated = en ? 'File request created' : '收集链接已创建';

  const handleSubmit = async (target: ShareTarget) => {
    let expiresAt: string | undefined;
    if (expiry === 'custom') {
      const raw = dateInput.current?.value ?? '';
      const date = new Date(raw);
      if (
        !Number.isFinite(date.getTime()) ||
        localMinute(date) !== raw ||
        date.getTime() <= Date.now()
      ) {
        setExpiryError(
          en ? 'Choose a date and time in the future.' : '请选择晚于当前时间的日期和时间',
        );
        dateInput.current?.focus();
        return;
      }
      expiresAt = date.toISOString();
    }
    const code = pwd.trim();
    const created = await api.shares.create({
      ...target,
      auto_password: usePwd && !code,
      password: usePwd && code ? code : undefined,
      ...(expiresAt ? { expires_at: expiresAt } : { expires_in_days: Number(expiry) }),
    });
    setResult(mapShareDTO(created));
    await refreshCounts();
    toast(created.upload_only ? requestCreated : en ? 'Link created' : '分享链接已创建', 'success');
  };

  const copyValue = async (value: string, okMessage: string) => {
    const ok = await copyToClipboard(value);
    if (ok) {
      setCopyFailed(false);
      toast(okMessage);
      return;
    }
    setCopyFailed(true);
    toast(en ? 'Select and copy the text manually.' : '复制失败，请手动选择文本复制', 'error');
    if (linkInputRef.current) {
      linkInputRef.current.focus();
      linkInputRef.current.select();
    }
  };

  if (result) {
    const combined = result.password
      ? `${result.url}\n${en ? 'Access code: ' : '提取码：'}${result.password}`
      : result.url;
    return (
      <>
        <div className="flex items-center justify-between px-6 pt-5 pb-2">
          <div>
            <h2
              id="share-result-title"
              data-upload-only={result.uploadOnly || undefined}
              className="text-lg font-semibold md-text"
            >
              {result.uploadOnly ? requestCreated : en ? 'Link created' : '分享已创建'}
            </h2>
            <div className="mt-1 text-[12px] md-text-variant">
              <ShareExpiry at={result.expiresAt} />
            </div>
          </div>
          <button
            type="button"
            data-close-modal
            aria-label={en ? 'Close' : '关闭'}
            onClick={closeModal}
            className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          >
            <Icon name="x" className="h-5 w-5" />
          </button>
        </div>
        <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
          <div>
            <div className="mb-1.5 flex items-center justify-between gap-2">
              <label
                htmlFor="share-result-url"
                title={result.uploadOnly ? result.fileName : undefined}
                className="truncate text-[12px] font-medium md-text-variant"
              >
                {result.uploadOnly ? (
                  <>
                    <span className="sr-only">{en ? 'Request link for ' : '收集链接：'}</span>
                    {result.fileName}
                  </>
                ) : en ? (
                  'Share link'
                ) : (
                  '分享链接'
                )}
              </label>
              {result.uploadOnly && <ViewSubmissions share={result} />}
            </div>
            <div className="flex items-center gap-2">
              <input
                id="share-result-url"
                ref={linkInputRef}
                type="text"
                readOnly
                value={result.url}
                onFocus={(e) => e.currentTarget.select()}
                className="md-sheet md-text h-10 min-w-0 flex-1 rounded-[10px] px-3 font-mono text-[12px]"
              />
              <button
                type="button"
                onClick={() => void copyValue(result.url, en ? 'Link copied' : '分享链接已复制')}
                className="md-btn-tonal md-ripple h-10 shrink-0 rounded-[10px] px-3 text-[12px] font-semibold"
              >
                {en ? 'Copy link' : '复制链接'}
              </button>
            </div>
          </div>
          {result.password ? (
            <div>
              <div className="mb-1.5 flex items-center justify-between gap-2">
                <label
                  htmlFor="share-result-code"
                  className="text-[12px] font-medium md-text-variant"
                >
                  {en ? 'Access code' : '提取码'}
                </label>
                <span className="mp-status-info rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                  {en ? 'Viewable in Shares' : '可在我的分享查看'}
                </span>
              </div>
              <div className="flex items-center gap-2">
                <input
                  id="share-result-code"
                  type="text"
                  readOnly
                  value={result.password}
                  onFocus={(e) => e.currentTarget.select()}
                  className="md-sheet md-text h-10 min-w-0 flex-1 rounded-[10px] px-3 text-[15px] font-semibold"
                />
                <button
                  type="button"
                  onClick={() =>
                    void copyValue(result.password, en ? 'Code copied' : '提取码已复制')
                  }
                  className="md-btn-tonal md-ripple h-10 shrink-0 rounded-[10px] px-3 text-[12px] font-semibold"
                >
                  {en ? 'Copy code' : '复制提取码'}
                </button>
              </div>
            </div>
          ) : null}
          {copyFailed ? (
            <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
              {en
                ? 'Select and copy the text above.'
                : '自动复制不可用，请长按或选择上方文本手动复制'}
            </div>
          ) : null}
          <div className="flex items-center justify-end gap-2 pt-1">
            {result.password && (
              <button
                type="button"
                onClick={() =>
                  void copyValue(combined, en ? 'Link and code copied' : '链接和提取码已复制')
                }
                className="md-btn-tonal md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
              >
                {en ? 'Copy link and code' : '复制链接和提取码'}
              </button>
            )}
            <button
              type="button"
              onClick={closeModal}
              className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold"
            >
              {en ? 'Done' : '完成'}
            </button>
          </div>
        </div>
      </>
    );
  }

  return (
    <ShareForm files={files} onCreate={handleSubmit}>
      <div className="flex items-center justify-between gap-3">
        <label htmlFor="share-use-pwd" className="font-medium md-text">
          {en ? 'Require an access code' : '使用提取码保护'}
        </label>
        <input
          id="share-use-pwd"
          type="checkbox"
          checked={usePwd}
          onChange={(e) => setUsePwd(e.target.checked)}
          className="md-switch"
        />
      </div>
      <div id="share-pwd-wrap" className={usePwd ? '' : 'hidden'}>
        <input
          id="share-pwd-input"
          aria-label={en ? 'Access code' : '提取码'}
          type="text"
          value={pwd}
          maxLength={16}
          placeholder={en ? 'Leave blank to generate a code' : '留空则自动生成'}
          onChange={(e) => setPwd(e.target.value)}
          className="mp-input"
        />
      </div>
      <div className="flex items-center justify-between gap-3">
        <label htmlFor="share-expire-select" className="font-medium md-text">
          {en ? 'Expires after' : '有效期'}
        </label>
        <Select
          id="share-expire-select"
          label={en ? 'Expires after' : '有效期'}
          value={expiry}
          onChange={(value) => {
            setExpiry(value);
            setExpiryError('');
            if (value === 'custom') setMinimum(localMinute(new Date(Date.now() + 60_000)));
          }}
          options={
            en
              ? { 0: 'Never', 1: '1 day', 7: '7 days', 30: '30 days', custom: 'Custom' }
              : { 0: '永不过期', 1: '1 天', 7: '7 天', 30: '30 天', custom: '自定义' }
          }
        />
      </div>
      {expiry === 'custom' && (
        <div className="mp-field">
          <label htmlFor="share-expires-at" className="md-text-variant">
            {en ? 'Expiration (local time)' : '到期时间（本地时间）'}
          </label>
          <input
            ref={dateInput}
            id="share-expires-at"
            name="expires_at"
            type="datetime-local"
            min={minimum}
            max="9999-12-31T23:59"
            step={60}
            required
            aria-invalid={!!expiryError}
            aria-describedby={expiryError ? 'share-expiry-error' : undefined}
            onChange={() => {
              setExpiryError('');
            }}
          />
          {expiryError && (
            <span id="share-expiry-error" role="alert" className="text-[var(--rx-red-11)]">
              {expiryError}
            </span>
          )}
        </div>
      )}
    </ShareForm>
  );
}

export default ShareDialog;
