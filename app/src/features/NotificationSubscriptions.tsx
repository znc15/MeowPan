import { useCallback, useEffect, useRef, useState } from 'react';
import { BellRing, Check, Copy, Mail, Webhook } from 'lucide-react';
import { api, requestData, requestRaw } from '../lib/api';
import { pickLocale } from '../lib/appearance';
import {
  getDesktopNotificationPermission,
  requestDesktopNotificationPermission,
  sendDesktopNotification,
  type DesktopNotificationPermission,
} from '../lib/desktopNotify';
import { messages } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import { Notice } from '../components/ui/Common';
import Spinner from '../components/ui/Spinner';

interface Subscriptions {
  email: string;
  email_available: boolean;
  email_subscribed: boolean;
  webhook_host: string;
  topics: { uploads: boolean; tasks: boolean; membership: boolean; security: boolean };
}
const path = '/api/v1/notifications/';
const topicKeys = {
  uploads: 'uploadDone',
  tasks: 'taskStatus',
  membership: 'membershipExpiry',
  security: 'securityLogin',
} as const;
type Topic = keyof typeof topicKeys;

export default function NotificationSubscriptions({ lock }: { lock?: (locked: boolean) => void }) {
  const {
    state: { locale, features, desktopNotifications },
    set,
    toast,
  } = useApp();
  const en = locale !== 'zh-CN' && locale !== 'zh-TW';
  const t = pickLocale(locale, messages);
  const [data, setData] = useState<Subscriptions>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const [sent, setSent] = useState(false);
  const [key, setKey] = useState('');
  const [confirm, setConfirm] = useState<'rotate' | 'remove'>();
  const [copy, setCopy] = useState('');
  const [url, setUrl] = useState('');
  const [permission, setPermission] = useState<DesktopNotificationPermission>(
    getDesktopNotificationPermission,
  );
  const section = useRef<HTMLDivElement>(null);
  const reload = useCallback(
    (signal?: AbortSignal) => {
      return requestData<Subscriptions>(path + 'subscriptions', { signal })
        .then((value) => {
          if (!signal?.aborted) {
            setError('');
            setData(value);
          }
        })
        .catch((e) => {
          if (!signal?.aborted) setError(formatError(locale, e));
        });
    },
    [locale],
  );
  useEffect(() => {
    const c = new AbortController();
    void reload(c.signal);
    return () => c.abort();
  }, [reload]);
  useEffect(() => {
    if (error || key) section.current?.scrollTo(0, 0);
  }, [error, key]);

  async function run(action: () => Promise<void>) {
    if (pending) return;
    setPending(true);
    lock?.(true);
    setError('');
    try {
      await action();
    } catch (e) {
      setError(formatError(locale, e));
    } finally {
      setPending(false);
      lock?.(false);
    }
  }

  if (!data)
    return (
      <div className="mp-stack p-5">
        {error ? (
          <>
            <Notice error={error} />
            <button className="mp-text" type="button" onClick={() => void reload()}>
              {en ? 'Retry' : '重试'}
            </button>
          </>
        ) : (
          <Spinner label={t.loading} />
        )}
      </div>
    );
  const saveTopic = (topic: Topic, checked: boolean) =>
    run(async () => {
      const topics = { ...data.topics, [topic]: checked };
      const notifications = Object.fromEntries(
        (Object.keys(topicKeys) as Topic[]).map((k) => [topicKeys[k], topics[k]]),
      );
      await api.auth.updateProfile({ preferences: { notifications } });
      set('notifications', (prev) => ({ ...prev, ...notifications }));
      setData({ ...data, topics });
    });

  const toggleDesktopNotifications = (enabled: boolean) =>
    run(async () => {
      if (enabled) {
        const perm =
          permission === 'granted' ? 'granted' : await requestDesktopNotificationPermission();
        setPermission(perm);
        if (perm !== 'granted') {
          set('desktopNotifications', false);
          toast(
            perm === 'denied'
              ? en
                ? 'Browser notifications are blocked in site settings'
                : '浏览器已拦截通知权限，请在地址栏站点设置中允许'
              : en
                ? 'Desktop notification permission was not granted'
                : '未授予桌面通知权限',
            'error',
          );
          return;
        }
      }
      set('desktopNotifications', enabled);
      await api.auth.updateProfile({ preferences: { desktop_notifications: enabled } });
      toast(
        enabled
          ? en
            ? 'Desktop notifications enabled'
            : '已开启桌面通知'
          : en
            ? 'Desktop notifications disabled'
            : '已关闭桌面通知',
        'success',
      );
    });

  const sendTestDesktopNotification = () => {
    const result = sendDesktopNotification({
      title: en ? 'MeowPan desktop notification' : 'MeowPan 桌面通知测试',
      body: en
        ? 'Upload completions and inbox alerts will appear here.'
        : '上传完成与新消息提醒将在此处弹出。',
      tag: 'meowpan-test',
      force: true,
    });
    if (result) {
      toast(en ? 'Test notification sent' : '测试通知已发送', 'success');
    } else {
      setPermission(getDesktopNotificationPermission());
      toast(
        en ? 'Could not show desktop notification' : '无法发送桌面通知，请检查系统通知权限',
        'error',
      );
    }
  };

  const permissionBadge =
    permission === 'granted'
      ? { cls: 'mp-status-success', text: en ? 'Allowed' : '已授权' }
      : permission === 'denied'
        ? { cls: 'mp-status-error', text: en ? 'Blocked' : '已拦截' }
        : permission === 'unsupported'
          ? { cls: 'mp-status-warn', text: en ? 'Unsupported' : '不支持' }
          : { cls: 'mp-status-warn', text: en ? 'Not requested' : '未授权' };
  const send = () =>
    run(async () => {
      await requestRaw<void>(path + 'email/code', { method: 'POST' });
      setSent(true);
    });
  const subscribe = (code: string) =>
    run(async () => {
      await requestRaw<void>(path + 'email', { method: 'PUT', body: { code } });
      setData({ ...data, email_subscribed: true });
      setSent(false);
    });
  const remove = (channel: 'email' | 'webhook') =>
    run(async () => {
      await requestRaw<void>(path + channel, { method: 'DELETE' });
      setData(
        channel === 'email' ? { ...data, email_subscribed: false } : { ...data, webhook_host: '' },
      );
      setConfirm(undefined);
      setKey('');
    });
  const saveHook = (rotate = false) =>
    run(async () => {
      const value = await requestData<{ secret: string; webhook_host: string }>(
        path + (rotate ? 'webhook/rotate' : 'webhook'),
        { method: 'POST', body: rotate ? undefined : { url: url.trim() } },
      );
      setKey(value.secret);
      setCopy('');
      setUrl('');
      setConfirm(undefined);
      setData({ ...data, webhook_host: value.webhook_host });
    });
  if (key)
    return (
      <div className="mp-stack mp-scroll overflow-auto p-5">
        <h2>{en ? 'Save your signing key' : '保存签名密钥'}</h2>
        <p>
          {en
            ? 'This key is shown once. Add it to your receiver at ' + data.webhook_host + '.'
            : '密钥仅显示一次，请保存到 ' + data.webhook_host + ' 的接收端。'}
        </p>
        <code className="md-container-high select-all break-all rounded-[var(--md-radius-inner)] p-3 text-[14px]">
          {key}
        </code>
        <div className="mp-split">
          <button
            type="button"
            className="mp-text"
            aria-live="polite"
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(key);
                setCopy(en ? 'Copied' : '已复制');
              } catch {
                setCopy(en ? 'Select and copy' : '请选中密钥复制');
              }
            }}
          >
            {copy ? <Check size={16} /> : <Copy size={16} />}
            {copy || (en ? 'Copy key' : '复制密钥')}
          </button>
          <button type="button" className="mp-button" onClick={() => setKey('')}>
            {en ? 'Done' : '完成'}
          </button>
        </div>
      </div>
    );
  return (
    <div
      ref={section}
      className="mp-stack mp-scroll overflow-auto overscroll-contain px-4 py-4 sm:px-5"
    >
      <Notice error={error} />
      <fieldset disabled={pending}>
        <legend className="mb-1 font-semibold">{en ? 'Topics' : '通知内容'}</legend>
        {(Object.keys(topicKeys) as Topic[])
          .filter((k) =>
            k === 'tasks'
              ? features.offline_enabled
              : k === 'membership'
                ? features.billing_enabled
                : true,
          )
          .map((k) => (
            <label
              key={k}
              className="flex min-h-10 cursor-pointer items-center justify-between gap-4 py-1"
            >
              {t.settings[topicKeys[k]]}
              <input
                type="checkbox"
                className="md-switch shrink-0"
                data-notify-key={topicKeys[k]}
                checked={data.topics[k]}
                onChange={(e) => void saveTopic(k, e.target.checked)}
              />
            </label>
          ))}
      </fieldset>
      <fieldset disabled={pending} className="mp-hairline-t min-w-0 pt-4">
        <div className="mp-split">
          <div className="min-w-0 flex-1">
            <h3 className="flex flex-wrap items-center gap-2">
              <BellRing size={16} />
              <span>{en ? 'Desktop notifications' : 'Windows / 桌面通知'}</span>
              <span className={`mp-pill ${permissionBadge.cls}`}>{permissionBadge.text}</span>
            </h3>
          </div>
          {permission === 'unsupported' ? null : permission === 'granted' ? (
            <input
              type="checkbox"
              className="md-switch shrink-0"
              data-desktop-notify-toggle
              aria-label={en ? 'Desktop notifications' : 'Windows / 桌面通知'}
              checked={desktopNotifications}
              onChange={(e) => void toggleDesktopNotifications(e.target.checked)}
            />
          ) : (
            <button
              type="button"
              className="mp-tonal"
              data-desktop-notify-enable
              disabled={permission === 'denied'}
              onClick={() => void toggleDesktopNotifications(true)}
            >
              {en ? 'Enable' : '一键开启'}
            </button>
          )}
        </div>
        {permission === 'granted' && (
          <div className="mp-row mt-3">
            <button
              type="button"
              className="mp-tonal"
              data-desktop-notify-test
              onClick={sendTestDesktopNotification}
            >
              {en ? 'Send test notification' : '发送测试通知'}
            </button>
          </div>
        )}
      </fieldset>
      {(data.email_available || data.email_subscribed) && (
        <fieldset disabled={pending} className="mp-hairline-t min-w-0 pt-4">
          <div className="mp-split">
            <div className="min-w-0 flex-1">
              <h3 className="flex items-center gap-2">
                <Mail size={16} />
                {en ? 'Email' : '邮件订阅'}
              </h3>
              <p className="mp-sub mt-1">{data.email}</p>
              {!data.email_available && (
                <p className="text-[12px] text-[var(--rx-amber-11)]">
                  {en ? 'Email unavailable' : '邮件服务暂不可用'}
                </p>
              )}
            </div>
            {data.email_subscribed ? (
              <button type="button" className="mp-text" onClick={() => void remove('email')}>
                {en ? 'Unsubscribe' : '退订'}
              </button>
            ) : (
              <button type="button" className="mp-tonal" onClick={() => void send()}>
                {sent ? (en ? 'Resend' : '重新发送') : en ? 'Send code' : '发送验证码'}
              </button>
            )}
          </div>
          {sent && (
            <form
              className="mt-3 flex items-end gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                void subscribe(String(new FormData(e.currentTarget).get('code')));
              }}
            >
              <label className="mp-field flex-1">
                {en ? 'Email code (10 min)' : '邮箱验证码（10 分钟内有效）'}
                <input
                  name="code"
                  autoComplete="one-time-code"
                  inputMode="numeric"
                  required
                  maxLength={6}
                  pattern="[0-9]{6}"
                />
              </label>
              <button type="submit" className="mp-button">
                {en ? 'Subscribe' : '确认订阅'}
              </button>
            </form>
          )}
        </fieldset>
      )}
      <fieldset disabled={pending} className="mp-hairline-t min-w-0 pt-4">
        <h3 className="flex items-center gap-2">
          <Webhook size={16} />
          Webhook
        </h3>
        {data.webhook_host ? (
          <>
            <p className="mp-sub mt-1">{data.webhook_host}</p>
            {confirm ? (
              <div className="mt-3">
                <p>
                  {confirm === 'rotate'
                    ? en
                      ? 'Replace the signing key now?'
                      : '立即轮换密钥？接收端需同步更新。'
                    : en
                      ? 'Disable this webhook and cancel pending deliveries?'
                      : '停用后将取消待投递的通知。'}
                </p>
                <div className="mp-end mt-3">
                  <button type="button" className="mp-text" onClick={() => setConfirm(undefined)}>
                    {en ? 'Cancel' : '取消'}
                  </button>
                  <button
                    type="button"
                    className="mp-danger"
                    onClick={() => void (confirm === 'rotate' ? saveHook(true) : remove('webhook'))}
                  >
                    {confirm === 'rotate'
                      ? en
                        ? 'Rotate key'
                        : '确认轮换'
                      : en
                        ? 'Disable'
                        : '确认停用'}
                  </button>
                </div>
              </div>
            ) : (
              <div className="mp-row mt-2">
                <button type="button" className="mp-tonal" onClick={() => setConfirm('rotate')}>
                  {en ? 'Rotate key' : '轮换密钥'}
                </button>
                <button type="button" className="mp-text" onClick={() => setConfirm('remove')}>
                  {en ? 'Disable' : '停用'}
                </button>
              </div>
            )}
          </>
        ) : (
          <form
            className="mt-2"
            onSubmit={(e) => {
              e.preventDefault();
              void saveHook();
            }}
          >
            <label className="mp-field">
              {en ? 'Send upload and download events to' : '上传和离线下载事件接收地址'}
              <input
                type="url"
                autoComplete="off"
                spellCheck={false}
                required
                maxLength={2048}
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                placeholder="https://example.com/webhook"
              />
            </label>
            <div className="mp-end mt-3">
              <button type="submit" className="mp-button" disabled={!url.trim()}>
                {en ? 'Enable webhook' : '启用 Webhook'}
              </button>
            </div>
          </form>
        )}
      </fieldset>
    </div>
  );
}
