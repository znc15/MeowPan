import { useState } from 'react';
import { Notice, Popup } from '../components/ui/Common';
import Select from '../components/ui/Select';
import { ApiError, requestData } from '../lib/api';
import { formatDateTime } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import type { Share } from '../lib/types';
import ShareExpiry from './ShareExpiry';
import { isNonChineseLocale } from '../lib/appearance';

function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

export default function EditShareExpiry({ share }: { share: Share }) {
  const { state, closeModal, refreshShares, toast } = useApp();
  const en = isNonChineseLocale(state.locale);
  const current = share.expiresAt ?? null;
  const [opened] = useState(() => Date.now());
  const renew = !!current && Date.parse(current) <= opened;
  const initialDate = current && !renew ? localMinute(new Date(current)) : '';
  const [mode, setMode] = useState(
    renew ? String(state.workspacePrefs.share_days) : current ? 'custom' : '0',
  );
  const [date, setDate] = useState(initialDate);
  const [days, setDays] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [stale, setStale] = useState(false);
  const unchanged =
    (mode === '0' && !current) || (mode === 'custom' && !!initialDate && date === initialDate);

  function outdated() {
    setStale(true);
    setError(
      en
        ? 'This link has changed. Reopen it to review the latest settings.'
        : '分享状态已变化，请重新打开查看最新设置',
    );
    void refreshShares();
  }

  async function save() {
    if (!renew && current && Date.parse(current) <= Date.now()) {
      outdated();
      return;
    }
    const at = new Date(date);
    const count = Number(mode === 'days' ? days : mode);
    if (mode === 'custom') {
      if (
        !Number.isFinite(at.getTime()) ||
        localMinute(at) !== date ||
        at.getTime() <= Date.now()
      ) {
        setError(en ? 'Choose a future date and time.' : '请选择晚于当前时间的日期和时间');
        return;
      }
    } else if (mode === 'days' && (!Number.isInteger(count) || count < 1)) {
      setError(en ? 'Enter a positive whole number of days.' : '请输入大于 0 的整数天数');
      return;
    }
    setBusy(true);
    setError('');
    try {
      await requestData<{ expires_at: string | null }>(
        `/api/v1/shares/${encodeURIComponent(share.id)}/expiry`,
        {
          method: 'PATCH',
          body: {
            current_expires_at: current,
            ...(mode === 'custom' ? { expires_at: at.toISOString() } : { expires_in_days: count }),
          },
        },
      );
      closeModal();
      toast(renew ? (en ? 'Link renewed' : '分享已续期') : en ? 'Expiry updated' : '有效期已更新');
      void refreshShares();
    } catch (err) {
      const limit = err instanceof ApiError && err.params?.source_expires_at;
      if (err instanceof ApiError && (err.code === 'VERSION_CONFLICT' || err.status === 404)) {
        outdated();
      } else if (typeof limit === 'string') {
        const time = formatDateTime(state.locale, limit);
        setError(
          en
            ? `Choose a time no later than the original link’s expiry: ${time}.`
            : `请将到期时间设在原分享期限内（最晚 ${time}）`,
        );
      } else {
        setError(formatError(state.locale, err));
      }
      setBusy(false);
    }
  }

  return (
    <Popup title={renew ? (en ? 'Renew link' : '续期分享') : en ? 'Edit expiry' : '修改有效期'}>
      <div>
        <div className="truncate font-semibold">{share.fileName}</div>
        <div className="mp-sub mt-1">
          {renew ? (
            en ? (
              `Expired ${formatDateTime(state.locale, current)}`
            ) : (
              `已于 ${formatDateTime(state.locale, current)} 过期`
            )
          ) : (
            <ShareExpiry at={current} />
          )}
        </div>
      </div>
      <div className="mp-split">
        <label htmlFor="share-expiry-mode">{en ? 'New expiry' : '新有效期'}</label>
        <Select
          id="share-expiry-mode"
          label={en ? 'New expiry' : '新有效期'}
          value={mode}
          disabled={busy || stale}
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
                  days: 'Other duration',
                  custom: 'Custom date',
                }
              : {
                  0: '永不过期',
                  1: '1 天',
                  7: '7 天',
                  30: '30 天',
                  days: '其他天数',
                  custom: '自定义时间',
                }
          }
        />
      </div>
      {mode === 'custom' && (
        <label className="mp-field">
          {en ? 'Expiration (local time)' : '到期时间（本地时间）'}
          <input
            id="share-expiry-date"
            type="datetime-local"
            min={localMinute(new Date(opened + 60_000))}
            max="9999-12-31T23:59"
            value={date}
            disabled={busy || stale}
            onChange={(e) => {
              setDate(e.target.value);
              setError('');
            }}
          />
        </label>
      )}
      {mode === 'days' && (
        <label className="mp-field">
          {en ? 'Days from now' : '有效天数（从现在起）'}
          <input
            id="share-expiry-days"
            type="number"
            inputMode="numeric"
            min="1"
            value={days}
            disabled={busy || stale}
            onChange={(e) => {
              setDays(e.target.value);
              setError('');
            }}
          />
        </label>
      )}
      <Notice error={error} />
      <div className="mp-end">
        <button type="button" className="mp-text" disabled={busy} onClick={closeModal}>
          {stale ? (en ? 'Close' : '关闭') : en ? 'Cancel' : '取消'}
        </button>
        {!stale && (
          <button
            type="button"
            id="share-expiry-save"
            className="mp-button"
            disabled={busy || unchanged}
            onClick={() => void save()}
          >
            {busy
              ? en
                ? 'Saving…'
                : '保存中…'
              : renew
                ? en
                  ? 'Renew link'
                  : '确认续期'
                : en
                  ? 'Save'
                  : '保存'}
          </button>
        )}
      </div>
    </Popup>
  );
}
