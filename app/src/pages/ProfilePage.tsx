import { useEffect, useState, type FormEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import { api, formatApiErrorMessage, type IdentityDTO } from '../lib/api';
import { useApp } from '../lib/store';

const AVATAR_PRESETS = ['#0b57d0', '#146c2e', '#6750a4', '#9c4221', '#006a6a', '#984061'];

function formatQuotaBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined || Number.isNaN(bytes)) return '暂无数据';
  if (bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = bytes;
  let unit = 0;
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000;
    unit += 1;
  }
  return `${value >= 100 ? value.toFixed(0) : value >= 10 ? value.toFixed(1) : value.toFixed(2)} ${units[unit]}`;
}

function maskIp(ip: string): string {
  if (!ip) return '—';
  if (ip.includes(':')) {
    const parts = ip.split(':');
    return `${parts.slice(0, 2).join(':')}:*`;
  }
  const parts = ip.split('.');
  if (parts.length === 4) return `${parts[0]}.${parts[1]}.*.*`;
  return ip;
}

function UnlinkIdentityDialog({ identity }: { identity: IdentityDTO }) {
  const { state, toast, closeModal, refreshUser } = useApp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const providerName =
    state.oauthProviders.find((p) => p.provider_key === identity.provider_key)?.display_name ??
    identity.provider_key;

  const confirmUnlink = async () => {
    setBusy(true);
    setError('');
    let closed = false;
    try {
      await api.auth.unlinkIdentity(identity.id);
      closed = true;
      closeModal();
      toast('已解绑外部登录方式');
      await refreshUser();
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">解绑外部登录方式</h2>
        <button
          type="button"
          aria-label="关闭"
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
        <div className="md-container rounded-[12px] px-3.5 py-3">
          <div className="truncate font-semibold md-text">{providerName}</div>
          <div className="truncate text-[12px] md-text-variant">
            {identity.email || identity.display_name || identity.subject}
          </div>
        </div>
        <div className="text-[13px] md-text">解绑后将无法使用该方式登录 MeowPan。</div>
        {error ? (
          <div className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]">
            <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{error}</span>
          </div>
        ) : null}
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void confirmUnlink()}
            className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? '解绑中...' : '确认解绑'}
          </button>
        </div>
      </div>
    </>
  );
}

export default function ProfilePage() {
  const { state, toast, openModal, refreshUser } = useApp();
  const animCls = state.animateEntrance ? 'md-stagger' : '';
  const [name, setName] = useState(state.user.name);
  const [bio, setBio] = useState(state.user.bio);
  const [avatarBg, setAvatarBg] = useState(state.user.avatarBg);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState('');
  const [savedName, setSavedName] = useState<string | null>(null);
  const [bindBusy, setBindBusy] = useState<string | null>(null);
  const [identitiesError, setIdentitiesError] = useState('');
  const [sessionBusy, setSessionBusy] = useState<string | null>(null);

  useEffect(() => {
    void refreshUser();
  }, [refreshUser]);

  const saveProfile = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const nextName = name.trim();
    if (!nextName) {
      setFormError('请输入显示名称');
      return;
    }
    setSaving(true);
    setFormError('');
    try {
      const updated = await api.auth.updateProfile({
        name: nextName,
        bio: bio.trim(),
        avatar_bg: avatarBg,
      });
      await refreshUser();
      setName(updated.name);
      setBio(updated.bio || '');
      setAvatarBg(updated.avatar_bg || avatarBg);
      setSavedName(updated.name);
      toast(`资料已保存：${updated.name}`);
    } catch (err) {
      setFormError(formatApiErrorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const bindProvider = async (providerKey: string) => {
    setBindBusy(providerKey);
    setIdentitiesError('');
    try {
      const res = await api.oauth.start(providerKey, { purpose: 'bind', return_to: '/' });
      window.location.assign(res.authorize_url);
    } catch (err) {
      const message = formatApiErrorMessage(err);
      setIdentitiesError(message);
      toast(message, 'error');
      setBindBusy(null);
    }
  };

  const revokeSession = async (sessionId: string) => {
    setSessionBusy(sessionId);
    try {
      await api.auth.revokeSession(sessionId);
      toast('已下线该设备');
      await refreshUser();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setSessionBusy(null);
    }
  };

  const used = state.quotaUsedBytes;
  const reserved = state.quotaReservedBytes;
  const limit = state.quotaLimitBytes;
  const hasLimit = Number.isFinite(limit) && limit > 0;
  const usedPct = hasLimit ? Math.min(100, (used / limit) * 100) : 0;
  const reservedPct = hasLimit ? Math.min(100 - usedPct, (reserved / limit) * 100) : 0;
  const remaining = hasLimit ? Math.max(0, limit - used - reserved) : null;
  const totalPct = hasLimit ? Math.min(100, ((used + reserved) / limit) * 100) : null;
  const loginProviders = state.oauthProviders.filter((p) => p.enabled && p.purpose === 'login');

  return (
    <div className={`${animCls} md-view-enter grid grid-cols-1 gap-4 pb-8 lg:grid-cols-3`}>
      <div className="md-block-card flex flex-col justify-between gap-4 p-5 lg:col-span-2">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="flex min-w-0 items-center gap-4">
            <div
              className="md-avatar-organic flex h-16 w-16 shrink-0 items-center justify-center text-[20px] font-bold text-white shadow-sm"
              style={{ backgroundColor: state.user.avatarBg }}
            >
              {state.user.avatarText}
            </div>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="truncate text-[20px] font-semibold md-text">{state.user.name}</h2>
                <span
                  className="rounded-[7px] px-2.5 py-0.5 text-[12px] font-semibold"
                  style={{
                    backgroundColor: 'var(--md-primary-container)',
                    color: 'var(--md-on-primary-container)',
                  }}
                >
                  {state.user.group}
                </span>
              </div>
              <div className="mt-0.5 truncate text-[13px] md-text-variant">{state.user.email}</div>
              {state.user.bio ? (
                <div className="mt-1 text-[12px] md-text-variant">{state.user.bio}</div>
              ) : null}
            </div>
          </div>
        </div>
        <div className="mp-hairline-t flex flex-wrap items-center gap-x-4 gap-y-1 pt-3 text-[12px] md-text-variant">
          <span>注册于 {state.user.joinedAt || '—'}</span>
          <span>上次登录 IP {maskIp(state.user.lastIp)}</span>
        </div>
      </div>

      <div className="md-block-card flex flex-col justify-between gap-4 p-5">
        <div>
          <div className="flex items-center justify-between gap-2">
            <h2 className="text-[15px] font-semibold md-text">存储用量</h2>
            <span
              className="tabular-nums rounded-[7px] px-2 py-0.5 text-[12px] font-semibold"
              style={{
                backgroundColor: 'var(--md-primary-container)',
                color: 'var(--md-on-primary-container)',
              }}
            >
              {totalPct !== null ? `${totalPct.toFixed(1)}%` : '暂无数据'}
            </span>
          </div>
          <div className="mt-2 text-[20px] font-semibold tabular-nums md-text">
            {formatQuotaBytes(used)}
          </div>
          <div className="text-[12px] md-text-variant">总配额 {formatQuotaBytes(limit)}</div>
          <div className="md-sheet mt-3 flex h-2.5 w-full overflow-hidden rounded-full">
            <div
              className="h-full"
              style={{ width: `${usedPct}%`, backgroundColor: 'var(--md-primary)' }}
            />
            <div
              className="h-full"
              style={{ width: `${reservedPct}%`, backgroundColor: 'var(--rx-amber-9)' }}
            />
          </div>
          <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] md-text-variant">
            <span className="inline-flex items-center gap-1.5">
              <span
                className="h-2.5 w-2.5 rounded-[3px]"
                style={{ backgroundColor: 'var(--md-primary)' }}
              />
              已用 {formatQuotaBytes(used)}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span
                className="h-2.5 w-2.5 rounded-[3px]"
                style={{ backgroundColor: 'var(--rx-amber-9)' }}
              />
              预留中 {formatQuotaBytes(reserved)}
            </span>
          </div>
        </div>
        <div className="mp-hairline-t grid grid-cols-1 gap-3 pt-3 text-[12px]">
          <div>
            <div className="md-text-variant">剩余可用</div>
            <div className="mt-0.5 text-[13px] font-semibold tabular-nums md-text">
              {remaining === null ? '暂无数据' : formatQuotaBytes(remaining)}
            </div>
          </div>
        </div>
      </div>

      <form
        onSubmit={(e) => void saveProfile(e)}
        className="md-block-card space-y-4 p-5 lg:col-span-2"
      >
        <h2 className="text-[15px] font-semibold md-text">编辑资料</h2>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor="profile-name-input" className="mb-1 block text-[12px] md-text-variant">
              显示名称
            </label>
            <input
              id="profile-name-input"
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
          <div>
            <label htmlFor="profile-bio-input" className="mb-1 block text-[12px] md-text-variant">
              个人简介
            </label>
            <input
              id="profile-bio-input"
              type="text"
              value={bio}
              onChange={(e) => setBio(e.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
        </div>
        <div>
          <div className="mb-1.5 text-[12px] md-text-variant">头像配色</div>
          <div className="flex flex-wrap items-center gap-2">
            {AVATAR_PRESETS.map((bg) => (
              <button
                key={bg}
                type="button"
                data-avatar-bg={bg}
                aria-label="选择头像配色"
                aria-pressed={avatarBg === bg}
                onClick={() => setAvatarBg(bg)}
                className={`h-7 w-7 rounded-[10px] border-2 ${
                  avatarBg === bg ? 'scale-110 border-[var(--md-on-surface)]' : 'border-transparent'
                }`}
                style={{ background: bg }}
              />
            ))}
          </div>
        </div>
        {formError ? (
          <div className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">{formError}</div>
        ) : null}
        {savedName ? (
          <div className="mp-status-success flex items-center gap-2 rounded-[10px] px-3 py-2 text-[12px]">
            <Icon name="check-circle-2" className="h-4 w-4 shrink-0" />
            <span>已保存并回读确认：{savedName}</span>
          </div>
        ) : null}
        <button
          type="submit"
          id="profile-save-btn"
          disabled={saving}
          className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-50"
        >
          {saving ? '保存中...' : '保存资料'}
        </button>
      </form>

      <div className="md-block-card space-y-4 p-5">
        <h2 className="text-[15px] font-semibold md-text">外部登录方式</h2>
        {state.identities.length === 0 ? (
          <div className="text-[12px] md-text-variant">尚未绑定外部登录方式</div>
        ) : (
          <div className="space-y-2">
            {state.identities.map((identity) => {
              const providerName =
                state.oauthProviders.find((p) => p.provider_key === identity.provider_key)
                  ?.display_name ?? identity.provider_key;
              return (
                <div
                  key={identity.id}
                  className="md-sheet mp-hairline flex items-center justify-between gap-2 rounded-[12px] px-3 py-2.5"
                >
                  <div className="min-w-0">
                    <div className="truncate text-[13px] font-semibold md-text">{providerName}</div>
                    <div className="truncate text-[12px] md-text-variant">
                      {identity.email || identity.display_name || identity.subject}
                    </div>
                  </div>
                  <button
                    type="button"
                    data-unlink-identity={identity.id}
                    onClick={() => openModal(<UnlinkIdentityDialog identity={identity} />)}
                    className="md-ripple shrink-0 rounded-[8px] px-2.5 py-1 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)]"
                  >
                    解绑
                  </button>
                </div>
              );
            })}
          </div>
        )}

        {loginProviders.length > 0 ? (
          <div className="space-y-2">
            <div className="text-[12px] font-medium md-text-variant">绑定其他登录方式</div>
            {loginProviders.map((provider) => {
              const bound = state.identities.some((i) => i.provider_key === provider.provider_key);
              const busy = bindBusy === provider.provider_key;
              return (
                <div
                  key={provider.provider_key}
                  className="md-container flex items-center justify-between gap-2 rounded-[12px] px-3 py-2"
                >
                  <div className="min-w-0">
                    <div className="truncate text-[13px] font-medium md-text">
                      {provider.display_name}
                    </div>
                    <div className="truncate font-mono text-[12px] md-text-variant">
                      {provider.provider_key}
                    </div>
                  </div>
                  <button
                    type="button"
                    data-bind-provider={provider.provider_key}
                    disabled={bound || busy}
                    onClick={() => void bindProvider(provider.provider_key)}
                    className="md-btn-tonal md-ripple shrink-0 rounded-[8px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                  >
                    {bound ? '已绑定' : busy ? '跳转中...' : '绑定'}
                  </button>
                </div>
              );
            })}
          </div>
        ) : null}

        {identitiesError ? (
          <div className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {identitiesError}
          </div>
        ) : null}
      </div>

      <div className="md-block-card p-5 lg:col-span-3">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-[15px] font-semibold md-text">
            登录设备与会话 ({state.sessions.length})
          </h2>
        </div>
        {state.sessions.length === 0 ? (
          <div className="text-[12px] md-text-variant">暂无活动会话</div>
        ) : (
          <div className="space-y-2.5">
            {state.sessions.map((session) => {
              const busy = sessionBusy === session.id;
              return (
                <div
                  key={session.id}
                  className="md-sheet mp-hairline flex flex-wrap items-center justify-between gap-3 rounded-[12px] px-4 py-3"
                >
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2 text-[13px] font-semibold md-text">
                      <span className="truncate">{session.device}</span>
                      {session.current ? (
                        <span className="mp-status-success rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                          当前设备
                        </span>
                      ) : null}
                    </div>
                    <div className="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] md-text-variant">
                      <span className="font-mono">{session.location}</span>
                      <span>最近活动 {session.time}</span>
                    </div>
                  </div>
                  {!session.current ? (
                    <button
                      type="button"
                      data-revoke-session={session.id}
                      disabled={busy}
                      onClick={() => void revokeSession(session.id)}
                      className="md-ripple shrink-0 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)] disabled:opacity-50"
                    >
                      {busy ? '下线中...' : '下线'}
                    </button>
                  ) : null}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
