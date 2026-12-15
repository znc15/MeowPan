import { useEffect, useState, type FormEvent } from 'react';
import { Icon } from '../ui/Icon';
import { api, formatApiErrorMessage } from '../../lib/api';
import type { DriveProviderInfo } from '../../lib/connectors';

function DialogEscape({ onClose, disabled }: { onClose: () => void; disabled?: boolean }) {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !disabled) onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose, disabled]);
  return null;
}

export function WebDAVConnectDialog({
  onClose,
  onDone,
}: {
  onClose: () => void;
  onDone: (connId?: string) => void | Promise<void>;
}) {
  const [endpoint, setEndpoint] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const url = endpoint.trim();
    if (!/^https?:\/\//i.test(url)) {
      setError('请输入以 http:// 或 https:// 开头的 WebDAV 地址');
      return;
    }
    if (!username.trim()) {
      setError('请输入账号');
      return;
    }
    if (!password) {
      setError('请输入密码或应用密码');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const res = await api.drive.connectWebDAV({
        endpoint: url,
        username: username.trim(),
        password,
      });
      const connId = res.connection?.id ?? res.id;
      await onDone(connId);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      className="mp-backdrop-fade fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-[2px]"
      role="dialog"
      aria-modal="true"
      aria-label="连接 WebDAV 个人网盘"
      onClick={(event) => {
        if (event.target === event.currentTarget && !busy) onClose();
      }}
    >
      <DialogEscape onClose={onClose} disabled={busy} />
      <div className="md-dialog animate-dialog w-full max-w-[460px] overflow-hidden rounded-[20px]">
        <div className="flex items-center justify-between px-6 pt-5 pb-2">
          <div className="text-[16px] font-semibold md-text">连接 WebDAV 个人网盘</div>
          <button
            type="button"
            aria-label="关闭"
            disabled={busy}
            onClick={onClose}
            className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px] disabled:opacity-50"
          >
            <Icon name="x" className="h-5 w-5" />
          </button>
        </div>
        <form
          onSubmit={(event) => void submit(event)}
          className="max-h-[80vh] space-y-4 overflow-y-auto px-6 pb-6 pt-2"
        >
          <div>
            <label
              htmlFor="webdav-endpoint"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              服务地址
            </label>
            <input
              id="webdav-endpoint"
              type="url"
              autoFocus
              required
              value={endpoint}
              placeholder="https://dav.jianguoyun.com/dav/"
              onChange={(event) => {
                setEndpoint(event.target.value);
                if (error) setError('');
              }}
              className="md-sheet mp-hairline md-text w-full rounded-[12px] px-3.5 py-2.5 font-mono text-[12px]"
            />
            <p className="mt-1.5 text-[12px] md-text-variant">
              支持坚果云、Nextcloud、Alist、群晖 NAS
            </p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label
                htmlFor="webdav-username"
                className="mb-1.5 block text-[12px] font-medium md-text-variant"
              >
                账号
              </label>
              <input
                id="webdav-username"
                type="text"
                required
                autoComplete="username"
                value={username}
                placeholder="邮箱或用户名"
                onChange={(event) => {
                  setUsername(event.target.value);
                  if (error) setError('');
                }}
                className="md-sheet mp-hairline md-text w-full rounded-[12px] px-3.5 py-2.5 text-[13px]"
              />
            </div>
            <div>
              <label
                htmlFor="webdav-password"
                className="mb-1.5 block text-[12px] font-medium md-text-variant"
              >
                密码或应用密码
              </label>
              <input
                id="webdav-password"
                type="password"
                required
                autoComplete="new-password"
                value={password}
                placeholder="输入密码"
                onChange={(event) => {
                  setPassword(event.target.value);
                  if (error) setError('');
                }}
                className="md-sheet mp-hairline md-text w-full rounded-[12px] px-3.5 py-2.5 text-[13px]"
              />
            </div>
          </div>
          {error ? (
            <div
              role="alert"
              className="mp-status-error flex items-start gap-2 rounded-[10px] px-3 py-2 text-[12px]"
            >
              <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
              <span className="min-w-0 break-words">{error}</span>
            </div>
          ) : null}
          <div className="flex justify-end gap-2">
            <button
              type="button"
              disabled={busy}
              onClick={onClose}
              className="md-btn-text rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={busy}
              aria-busy={busy}
              className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-60"
            >
              {busy ? '连接中...' : '连接 WebDAV'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

export function CloudProviderGrid({
  providers,
  busyKey,
  onConnect,
  onWebDAV,
}: {
  providers: DriveProviderInfo[];
  busyKey: string | null;
  onConnect: (provider: DriveProviderInfo) => void;
  onWebDAV: () => void;
}) {
  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
      {providers.map((provider) => {
        const unavailable = !provider.enabled || !provider.configured;
        const statusLabel = !provider.enabled ? '未启用' : '未配置';
        const busy = busyKey === provider.provider_key;
        const isWebDAV = provider.auth === 'webdav';
        const actionLabel = unavailable
          ? statusLabel
          : busy
            ? isWebDAV
              ? '连接中...'
              : '正在跳转...'
            : isWebDAV
              ? '填写地址连接'
              : `连接 ${provider.display_name}`;
        return (
          <div
            key={provider.provider_key}
            data-drive-provider={provider.provider_key}
            className="md-container flex min-w-0 flex-col justify-between gap-3 rounded-[16px] p-4"
          >
            <div className="flex min-w-0 items-start gap-3">
              <div className="md-container-high flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px] md-text">
                <Icon name={provider.icon} className="h-5 w-5" />
              </div>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[13px] font-semibold md-text">{provider.display_name}</span>
                  {provider.badge ? (
                    <span className="mp-status-info rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold">
                      {provider.badge}
                    </span>
                  ) : null}
                  {unavailable ? (
                    <span className="mp-status-warn rounded-[6px] px-1.5 py-0.5 text-[12px] font-semibold">
                      {statusLabel}
                    </span>
                  ) : null}
                </div>
                <p className="mt-1 break-words text-[12px] leading-relaxed md-text-variant">
                  {provider.description}
                </p>
              </div>
            </div>
            <button
              type="button"
              disabled={unavailable || busyKey !== null}
              aria-busy={busy}
              onClick={() => (isWebDAV ? onWebDAV() : onConnect(provider))}
              className="md-btn-tonal md-ripple flex h-9 items-center justify-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold leading-none disabled:opacity-50"
            >
              <Icon name={isWebDAV ? 'network' : 'link-2'} className="h-3.5 w-3.5 shrink-0" />
              <span className="truncate">{actionLabel}</span>
            </button>
          </div>
        );
      })}
    </div>
  );
}

export function ProviderPickerDialog({
  providers,
  busyKey,
  onConnect,
  onWebDAV,
  onClose,
}: {
  providers: DriveProviderInfo[];
  busyKey: string | null;
  onConnect: (provider: DriveProviderInfo) => void;
  onWebDAV: () => void;
  onClose: () => void;
}) {
  return (
    <div
      className="mp-backdrop-fade fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-[2px]"
      role="dialog"
      aria-modal="true"
      aria-label="添加云盘连接"
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
    >
      <DialogEscape onClose={onClose} />
      <div className="md-dialog animate-dialog flex max-h-[88vh] w-full max-w-[760px] flex-col overflow-hidden rounded-[20px]">
        <div className="flex items-center justify-between px-5 pt-5 pb-3">
          <div className="text-[15px] font-semibold md-text">添加云盘连接</div>
          <button
            type="button"
            aria-label="关闭"
            onClick={onClose}
            className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          >
            <Icon name="x" className="h-5 w-5" />
          </button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-5 pb-5">
          <CloudProviderGrid
            providers={providers}
            busyKey={busyKey}
            onConnect={onConnect}
            onWebDAV={onWebDAV}
          />
        </div>
      </div>
    </div>
  );
}
