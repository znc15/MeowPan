import { useState } from 'react';
import { Notice, Popup } from '../components/ui/Common';
import { Icon } from '../components/ui/Icon';
import Select from '../components/ui/Select';
import { useApp } from '../lib/store';
import type { Share } from '../lib/types';
import { localMinuteValue, type BulkExpiryBody, type BulkJobView } from './ShareBulk';
import { isNonChineseLocale } from '../lib/appearance';

export function ShareBulkToolbar({
  selectedCount,
  selectableOnPage,
  selectedOnPage,
  copyableCount,
  disabled,
  onTogglePage,
  onClear,
  onCopy,
  onExpiry,
  onRevoke,
}: {
  selectedCount: number;
  selectableOnPage: number;
  selectedOnPage: number;
  copyableCount: number;
  disabled: boolean;
  onTogglePage: (checked: boolean) => void;
  onClear: () => void;
  onCopy: () => void;
  onExpiry: () => void;
  onRevoke: () => void;
}) {
  const { state } = useApp();
  const en = isNonChineseLocale(state.locale);
  const all = selectableOnPage > 0 && selectedOnPage === selectableOnPage;
  return (
    <div id="share-bulk-bar" className="mp-share-bulk mb-3">
      <label className="mp-share-bulk-check">
        <input
          id="share-select-page"
          type="checkbox"
          className="md-checkbox"
          checked={all}
          ref={(el) => {
            if (el) el.indeterminate = selectedOnPage > 0 && !all;
          }}
          disabled={disabled || selectableOnPage === 0}
          onChange={(event) => onTogglePage(event.target.checked)}
        />
        <span>{en ? 'Select page' : '本页全选'}</span>
      </label>
      <span id="share-selected-count" className="mp-share-bulk-count">
        {en ? `${selectedCount} selected` : `已选 ${selectedCount} 项`}
      </span>
      {selectedCount > 0 && (
        <button
          id="share-bulk-clear"
          type="button"
          disabled={disabled}
          onClick={onClear}
          className="md-btn-text md-ripple rounded-[10px] px-3 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-40"
        >
          {en ? 'Clear' : '清空'}
        </button>
      )}
      <div className="mp-share-bulk-actions">
        <button
          id="share-bulk-copy"
          type="button"
          disabled={disabled || copyableCount === 0}
          onClick={onCopy}
          className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-50"
        >
          {en ? `Copy valid links (${copyableCount})` : `复制有效链接 (${copyableCount})`}
        </button>
        <button
          id="share-bulk-expiry"
          type="button"
          disabled={disabled || selectedCount === 0}
          onClick={onExpiry}
          className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-50"
        >
          {en ? `Change expiry (${selectedCount})` : `调整有效期 (${selectedCount})`}
        </button>
        <button
          id="share-bulk-revoke"
          type="button"
          disabled={disabled || selectedCount === 0}
          onClick={onRevoke}
          className="mp-status-error md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-50"
        >
          {en ? `Revoke (${selectedCount})` : `撤销分享 (${selectedCount})`}
        </button>
      </div>
    </div>
  );
}

export function ShareBulkPanel({
  job,
  onPause,
  onDismiss,
  onRetry,
}: {
  job: BulkJobView;
  onPause: () => void;
  onDismiss: () => void;
  onRetry: () => void;
}) {
  const { state } = useApp();
  const en = isNonChineseLocale(state.locale);
  const percent = job.total ? Math.min(100, Math.round((job.done / job.total) * 100)) : 0;
  let status: string;
  if (job.running) {
    if (job.paused) {
      status = en
        ? `Paused, ${job.done}/${job.total} done`
        : `已暂停，已完成 ${job.done}/${job.total}`;
    } else if (job.retrying) {
      status = en
        ? `Retrying failed items ${job.done}/${job.total}`
        : `正在重试失败项 ${job.done}/${job.total}`;
    } else if (job.kind === 'expiry') {
      status = en
        ? `Updating expiry ${job.done}/${job.total}`
        : `正在更新有效期 ${job.done}/${job.total}`;
    } else {
      status = en
        ? `Revoking links ${job.done}/${job.total}`
        : `正在撤销分享 ${job.done}/${job.total}`;
    }
  } else if (job.failures.length) {
    status = en
      ? `${job.succeeded} succeeded, ${job.failures.length} failed`
      : `成功 ${job.succeeded} 项，失败 ${job.failures.length} 项`;
  } else if (job.retrying) {
    status = en
      ? `Retry succeeded for ${job.succeeded} ${job.succeeded === 1 ? 'item' : 'items'}`
      : `重试成功 ${job.succeeded} 项`;
  } else if (job.kind === 'expiry') {
    status = en
      ? `Updated expiry for ${job.succeeded} ${job.succeeded === 1 ? 'link' : 'links'}`
      : `已更新 ${job.succeeded} 个分享的有效期`;
  } else {
    status = en
      ? `Revoked ${job.succeeded} ${job.succeeded === 1 ? 'link' : 'links'}`
      : `已撤销 ${job.succeeded} 个分享`;
  }
  const progressLabel = en
    ? job.kind === 'expiry'
      ? 'Expiry update progress'
      : 'Revoke progress'
    : job.kind === 'expiry'
      ? '有效期更新进度'
      : '撤销进度';
  return (
    <section id="share-bulk-result" className="mp-share-bulk-result mb-4" aria-live="polite">
      <div className="mp-share-bulk-result-head">
        <span id="share-bulk-status" role="status" className="mp-share-bulk-status md-text">
          {status}
        </span>
        {job.running && (
          <>
            <div
              className="mp-share-bulk-progress"
              role="progressbar"
              aria-label={progressLabel}
              aria-valuemin={0}
              aria-valuemax={job.total}
              aria-valuenow={job.done}
            >
              <span style={{ width: `${percent}%` }} />
            </div>
            <button
              id="share-bulk-pause"
              type="button"
              onClick={onPause}
              className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold"
            >
              {job.paused ? (en ? 'Resume' : '继续') : en ? 'Pause' : '暂停'}
            </button>
          </>
        )}
        {!job.running && job.failures.length > 0 && (
          <button
            id="share-bulk-retry"
            type="button"
            onClick={onRetry}
            className="md-btn-filled md-ripple rounded-[10px] px-3.5 py-1.5 text-[12px] font-semibold"
          >
            {en ? `Retry failed (${job.failures.length})` : `重试失败项 (${job.failures.length})`}
          </button>
        )}
        {!job.running && (
          <button
            id="share-bulk-dismiss"
            type="button"
            onClick={onDismiss}
            className="md-btn-text md-ripple rounded-[10px] px-3 py-1.5 text-[12px] font-semibold"
          >
            {en ? 'Dismiss' : '关闭'}
          </button>
        )}
      </div>
      {job.failures.length > 0 && (
        <div className="mp-share-bulk-failures" role="alert">
          <div className="mp-share-bulk-failures-title md-text-variant">
            {en ? `Failed (${job.failures.length})` : `失败项 (${job.failures.length})`}
          </div>
          {job.failures.map(({ share, error }) => (
            <div key={share.id} data-bulk-failure-id={share.id} className="mp-share-bulk-failure">
              <strong>{share.fileName}</strong>
              <span>{error}</span>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

export function ShareBulkExpiryDialog({
  shares,
  onConfirm,
}: {
  shares: Share[];
  onConfirm: (body: BulkExpiryBody) => void;
}) {
  const { state, closeModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [opened] = useState(() => Date.now());
  const defaults = String(state.workspacePrefs.share_days);
  const [mode, setMode] = useState(['0', '1', '7', '30'].includes(defaults) ? defaults : '7');
  const [date, setDate] = useState('');
  const [error, setError] = useState('');
  const expiredCount = shares.filter(
    (share) => share.expiresAt && Date.parse(share.expiresAt) <= opened,
  ).length;

  const submit = () => {
    if (mode === 'custom') {
      const at = new Date(date);
      if (
        !Number.isFinite(at.getTime()) ||
        localMinuteValue(at) !== date ||
        at.getTime() <= Date.now()
      ) {
        setError(en ? 'Choose a future date and time.' : '请选择晚于当前时间的日期和时间');
        return;
      }
      onConfirm({ expires_at: at.toISOString() });
      return;
    }
    const days = Number(mode);
    if (!Number.isInteger(days) || days < 0) {
      setError(en ? 'Choose a valid expiry.' : '请选择有效的有效期');
      return;
    }
    onConfirm({ expires_in_days: days });
  };

  return (
    <Popup title={en ? 'Change expiry' : '调整有效期'}>
      <div>
        <div className="font-semibold">
          {en
            ? `${shares.length} ${shares.length === 1 ? 'link' : 'links'} selected`
            : `已选 ${shares.length} 个分享`}
        </div>
        {expiredCount > 0 && (
          <div className="mp-sub mt-1">
            {en
              ? `${expiredCount} expired ${expiredCount === 1 ? 'link' : 'links'} will be reset`
              : `含 ${expiredCount} 个已过期分享，将重新设定有效期`}
          </div>
        )}
      </div>
      <div className="mp-split">
        <label htmlFor="share-bulk-expiry-mode">{en ? 'New expiry' : '新有效期'}</label>
        <Select
          id="share-bulk-expiry-mode"
          label={en ? 'New expiry' : '新有效期'}
          value={mode}
          onChange={(value) => {
            setMode(value);
            setError('');
          }}
          options={
            en
              ? {
                  0: 'Never',
                  1: '1 day',
                  7: '7 days',
                  30: '30 days',
                  custom: 'Custom date',
                }
              : {
                  0: '永不过期',
                  1: '1 天',
                  7: '7 天',
                  30: '30 天',
                  custom: '自定义时间',
                }
          }
        />
      </div>
      {mode === 'custom' && (
        <label className="mp-field">
          {en ? 'Expiration (local time)' : '到期时间（本地时间）'}
          <input
            id="share-bulk-expiry-date"
            type="datetime-local"
            min={localMinuteValue(new Date(opened + 60_000))}
            max="9999-12-31T23:59"
            value={date}
            onChange={(event) => {
              setDate(event.target.value);
              setError('');
            }}
          />
        </label>
      )}
      <Notice error={error} />
      <div className="mp-end">
        <button type="button" className="mp-text" onClick={closeModal}>
          {en ? 'Cancel' : '取消'}
        </button>
        <button id="share-bulk-expiry-confirm" type="button" className="mp-button" onClick={submit}>
          {en ? 'Update' : '确认更新'}
        </button>
      </div>
    </Popup>
  );
}

export function ShareBulkRevokeDialog({
  shares,
  onConfirm,
}: {
  shares: Share[];
  onConfirm: () => void;
}) {
  const { state, closeModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">{en ? 'Revoke links' : '撤销分享'}</h2>
        <button
          type="button"
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[15px]">
        <div className="md-container rounded-[12px] px-3.5 py-3">
          <div className="font-semibold md-text">
            {en
              ? `${shares.length} ${shares.length === 1 ? 'link' : 'links'} selected`
              : `已选 ${shares.length} 个分享`}
          </div>
          <div className="mt-0.5 text-[12px] md-text-variant">
            {en
              ? 'Visitors will lose access to these links and downloads.'
              : '撤销后访客将无法打开这些链接或下载内容'}
          </div>
        </div>
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            id="share-bulk-revoke-confirm"
            type="button"
            onClick={onConfirm}
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {en ? `Revoke (${shares.length})` : `确认撤销 (${shares.length})`}
          </button>
        </div>
      </div>
    </>
  );
}
