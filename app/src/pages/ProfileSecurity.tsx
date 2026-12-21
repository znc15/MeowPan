import { useMemo, useRef, useState } from 'react';
import { Clock, Monitor, ShieldCheck, Smartphone } from 'lucide-react';
import { api, type IdentityDTO, type OAuthProviderDTO, type SessionDTO } from '../lib/api';
import { useApp } from '../lib/store';
import { enabledLogins } from '../lib/accountSession';
import { useAction, useResource, when } from '../lib/resources';
import { CopyValue, Notice, Popup, Tabs } from '../components/ui/Common';
import {
  OAuthProviderMark,
  isRainbowProvider,
  providerProtocolLabel,
  rainbowChannelLabel,
  rainbowChannelsOf,
  type ProviderIconInfo,
} from '../components/ui/OAuthProviderMark';
import Pagination from '../components/ui/Pagination';
import {
  ProfileConfirm,
  ProfileEmpty,
  ProfileReadout,
  ProfileTools,
  usePagedList,
} from './ProfileShared';
import { isNonChineseLocale } from '../lib/appearance';

function deviceInfo(raw: string, en: boolean) {
  const ua = raw.trim();
  if (!ua) return { label: en ? 'Unknown device' : '未知设备', mobile: false };
  let browser = '';
  if (/MeowPan/i.test(ua)) browser = en ? 'MeowPan desktop' : 'MeowPan 桌面端';
  else if (/Edg\//.test(ua)) browser = 'Edge';
  else if (/OPR\//.test(ua)) browser = 'Opera';
  else if (/Firefox\//.test(ua)) browser = 'Firefox';
  else if (/Chrome\//.test(ua)) browser = 'Chrome';
  else if (/Safari\//.test(ua)) browser = 'Safari';
  let os = '';
  if (/iPhone|iPad|iPod/.test(ua)) os = 'iOS';
  else if (/Android/.test(ua)) os = 'Android';
  else if (/Windows/.test(ua)) os = 'Windows';
  else if (/Mac OS X|Macintosh/.test(ua)) os = 'macOS';
  else if (/Linux/.test(ua)) os = 'Linux';
  const label = browser
    ? os
      ? `${browser} / ${os}`
      : browser
    : en
      ? 'Other client'
      : '其他客户端';
  return { label, mobile: /Mobile|Android|iPhone|iPad/.test(ua) };
}

function buildOAuthEntries(providers: OAuthProviderDTO[], identities: IdentityDTO[], en: boolean) {
  return providers.flatMap((provider) => {
    if (isRainbowProvider(provider)) {
      const channels = rainbowChannelsOf(provider);
      return channels.map((ch) => {
        const suffix = '/' + ch;
        const identity =
          identities.find(
            (item) =>
              item.provider_key === provider.provider_key &&
              item.issuer.toLowerCase().endsWith(suffix),
          ) ??
          (channels.length === 1
            ? identities.find((item) => item.provider_key === provider.provider_key)
            : undefined);
        const label = rainbowChannelLabel(ch, en);
        const iconProvider: ProviderIconInfo = {
          provider_key: provider.provider_key,
          protocol: 'rainbow',
          rainbow_type: ch,
        };
        return {
          key: `${provider.provider_key}:${ch}`,
          provider,
          channel: ch,
          label,
          subtitle:
            provider.display_name && provider.display_name !== label
              ? provider.display_name
              : providerProtocolLabel(iconProvider, en),
          iconProvider,
          identity,
        };
      });
    }
    return [
      {
        key: provider.provider_key,
        provider,
        channel: undefined as string | undefined,
        label: provider.display_name,
        subtitle: providerProtocolLabel(provider, en),
        iconProvider: provider as ProviderIconInfo,
        identity: identities.find((item) => item.provider_key === provider.provider_key),
      },
    ];
  });
}

export function Security() {
  const { state, openModal, refreshUser } = useApp();
  const { locale } = state;
  const en = isNonChineseLocale(locale);
  const zh = {
    passwordTitle: '修改密码',
    currentPassword: '当前密码',
    newPassword: '新密码',
    confirmPassword: '确认新密码',
    passwordHint: '至少 8 个字符',
    mismatch: '两次输入的新密码不一致',
    updatePassword: '更新密码',
    passwordChanged: '密码已更新，其他设备已下线',
    twoFATitle: '两步验证',
    twoFALabel: '动态验证码 (TOTP)',
    enable2FA: '开启两步验证',
    disable2FA: '关闭两步验证',
    oauthTitle: '第三方登录',
    linked: '已绑定',
    unlink: '解绑',
    bind: '绑定',
    unlinkTitle: '解绑',
    unlinkDetail: (provider: string) => `解绑后将无法通过 ${provider} 登录当前账号。`,
    unlinked: '已解绑',
    sessionsTitle: '登录设备',
    signOutOthers: '下线其他全部设备',
    signOutOthersDetail: (count: number) => `将结束其他 ${count} 个登录会话。`,
    othersSignedOut: '其他设备已下线',
    signedOut: '设备已下线',
    signOut: '下线',
    currentSession: '当前会话',
    active: '有效',
    expired: '已过期',
    remembered: '保持登录',
    unknownLocation: '未知位置',
    lastActive: '最近活动',
    signedIn: '登录时间',
    expires: '有效期至',
    searchSessions: '搜索设备或 IP',
    statusLabel: '会话状态',
    allStatuses: '全部状态',
    noMatching: '没有匹配的会话',
    noSessions: '暂无登录会话',
    expiredHint: '已过期的会话会自动从列表移除',
    clearFilters: '清除筛选',
  };
  const eng: typeof zh = {
    passwordTitle: 'Change password',
    currentPassword: 'Current password',
    newPassword: 'New password',
    confirmPassword: 'Confirm new password',
    passwordHint: 'At least 8 characters',
    mismatch: 'The new passwords do not match',
    updatePassword: 'Update password',
    passwordChanged: 'Password updated. Other sessions signed out.',
    twoFATitle: 'Two-step verification',
    twoFALabel: 'Authenticator code (TOTP)',
    enable2FA: 'Enable',
    disable2FA: 'Disable',
    oauthTitle: 'Linked sign-in',
    linked: 'Linked',
    unlink: 'Unlink',
    bind: 'Link',
    unlinkTitle: 'Unlink',
    unlinkDetail: (provider) => `You will no longer be able to sign in with ${provider}.`,
    unlinked: 'Unlinked',
    sessionsTitle: 'Signed-in devices',
    signOutOthers: 'Sign out other devices',
    signOutOthersDetail: (count) =>
      `This will sign out ${count} other session${count === 1 ? '' : 's'}.`,
    othersSignedOut: 'Other devices signed out',
    signedOut: 'Device signed out',
    signOut: 'Sign out',
    currentSession: 'Current session',
    active: 'Active',
    expired: 'Expired',
    remembered: 'Remembered',
    unknownLocation: 'Unknown location',
    lastActive: 'Last active',
    signedIn: 'Signed in',
    expires: 'Expires',
    searchSessions: 'Search devices or IP',
    statusLabel: 'Session status',
    allStatuses: 'All statuses',
    noMatching: 'No matching sessions',
    noSessions: 'No signed-in sessions',
    expiredHint: 'Expired sessions are removed from the list automatically',
    clearFilters: 'Clear filters',
  };
  const c = en ? eng : zh;
  const pwd = useAction();
  const sessions = useAction();
  const bind = useAction();
  const sessionSource = useResource(api.auth.listSessions);
  const [lastSessions, setLastSessions] = useState<SessionDTO[]>([]);
  if (sessionSource.data && sessionSource.data !== lastSessions)
    setLastSessions(sessionSource.data);
  const baseSessions = sessionSource.data ?? lastSessions;
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const [now] = useState(Date.now);
  const rows = useMemo(() => {
    const q = search.trim().toLowerCase();
    return baseSessions
      .map((session) => {
        const info = deviceInfo(session.device, en);
        const expired =
          (Boolean(session.idle_expires_at) && Date.parse(session.idle_expires_at) <= now) ||
          (Boolean(session.expires_at) && Date.parse(session.expires_at) <= now);
        return { ...session, label: info.label, mobile: info.mobile, expired };
      })
      .sort((a, b) => Number(b.current) - Number(a.current))
      .filter((session) => {
        if (status === 'active' && session.expired) return false;
        if (status === 'expired' && !session.expired) return false;
        if (!q) return true;
        return `${session.label} ${session.ip_masked} ${session.current ? c.currentSession : ''}`
          .toLowerCase()
          .includes(q);
      });
  }, [baseSessions, search, status, en, c.currentSession, now]);
  const title = useRef<HTMLHeadingElement>(null);
  const paged = usePagedList(rows, 8, search + '|' + status, title);
  const others = baseSessions.filter((session) => !session.current).length;
  const oauthEntries = buildOAuthEntries(enabledLogins(state.oauthProviders), state.identities, en);
  const clearFilters = () => {
    setSearch('');
    setStatus('all');
  };
  return (
    <>
      <div className="mp-grid profile-overview-grid">
        <form
          className="mp-panel"
          onSubmit={(e) => {
            e.preventDefault();
            const form = e.currentTarget;
            const data = new FormData(form);
            const next = String(data.get('new'));
            void pwd.run(async () => {
              if (next !== data.get('again')) throw Error(c.mismatch);
              await api.auth.changePassword({
                current_password: String(data.get('current')),
                new_password: next,
              });
              form.reset();
              await refreshUser();
              sessionSource.reload();
            }, c.passwordChanged);
          }}
        >
          <h2>{c.passwordTitle}</h2>
          <label className="mp-field">
            {c.currentPassword}
            <input name="current" type="password" autoComplete="current-password" required />
          </label>
          <label className="mp-field">
            {c.newPassword}
            <input
              name="new"
              type="password"
              autoComplete="new-password"
              required
              minLength={8}
              placeholder={c.passwordHint}
            />
          </label>
          <label className="mp-field">
            {c.confirmPassword}
            <input
              name="again"
              type="password"
              autoComplete="new-password"
              required
              minLength={8}
            />
          </label>
          <Notice error={pwd.error} />
          <div className="mp-end">
            <button className="mp-button" disabled={pwd.busy}>
              {c.updatePassword}
            </button>
          </div>
        </form>
        <div className="mp-stack">
          <section className="mp-panel">
            <h2 className="mp-row">
              <ShieldCheck size={18} />
              {c.twoFATitle}
            </h2>
            <div className="mp-split">
              <span>{c.twoFALabel}</span>
              <button
                type="button"
                className={state.user.twoFA ? 'mp-danger' : 'mp-tonal'}
                onClick={() => openModal(<TwoFA enabled={state.user.twoFA} />)}
              >
                {state.user.twoFA ? c.disable2FA : c.enable2FA}
              </button>
            </div>
          </section>
          {oauthEntries.length > 0 && (
            <section className="mp-panel">
              <h2>{c.oauthTitle}</h2>
              {oauthEntries.map((entry) => {
                const { identity } = entry;
                return (
                  <div
                    className="mp-split mp-line"
                    key={entry.key}
                    data-oauth-bind-row={entry.provider.provider_key}
                    data-oauth-bind-channel={entry.channel}
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      <span
                        className="md-container mp-hairline flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px]"
                        aria-hidden="true"
                      >
                        <OAuthProviderMark provider={entry.iconProvider} size={18} />
                      </span>
                      <div className="min-w-0">
                        <h3 className="break-words">{entry.label}</h3>
                        <small className="break-all">
                          {identity
                            ? identity.email || identity.display_name || c.linked
                            : entry.subtitle}
                        </small>
                      </div>
                    </div>
                    {identity ? (
                      <button
                        type="button"
                        className="mp-danger"
                        onClick={() =>
                          openModal(
                            <ProfileConfirm
                              title={c.unlinkTitle}
                              detail={c.unlinkDetail(entry.label)}
                              confirmLabel={c.unlink}
                              doneMessage={c.unlinked}
                              action={async () => {
                                await api.auth.unlinkIdentity(identity.id);
                                await refreshUser();
                              }}
                            />,
                          )
                        }
                      >
                        {c.unlink}
                      </button>
                    ) : (
                      <button
                        type="button"
                        className="mp-tonal"
                        disabled={bind.busy}
                        onClick={() =>
                          void bind.run(async () => {
                            const res = await api.oauth.start(
                              entry.provider.provider_key,
                              'bind',
                              '/profile#security',
                              entry.channel,
                            );
                            location.assign(res.authorize_url);
                          }, '')
                        }
                      >
                        {c.bind}
                      </button>
                    )}
                  </div>
                );
              })}
              <Notice error={bind.error} />
            </section>
          )}
        </div>
      </div>
      <section className="mp-panel" data-profile-section="sessions">
        <div className="mp-split">
          <h2 ref={title} className="mp-row scroll-mt-4">
            <Monitor size={18} />
            {c.sessionsTitle}
          </h2>
          <button
            type="button"
            className="mp-text"
            disabled={others === 0 || sessions.busy}
            onClick={() =>
              openModal(
                <ProfileConfirm
                  title={c.signOutOthers}
                  detail={c.signOutOthersDetail(others)}
                  confirmLabel={c.signOutOthers}
                  doneMessage={c.othersSignedOut}
                  action={async () => {
                    await api.auth.revokeOtherSessions();
                    await refreshUser();
                    sessionSource.reload();
                  }}
                />,
              )
            }
          >
            {c.signOutOthers}
          </button>
        </div>
        <ProfileTools
          searchLabel={c.searchSessions}
          search={search}
          onSearch={setSearch}
          statusLabel={c.statusLabel}
          status={status}
          statusOptions={{
            all: c.allStatuses,
            active: c.active,
            expired: c.expired,
          }}
          onStatus={setStatus}
          disabled={sessions.busy}
        />
        <Notice error={sessions.error} />
        <ProfileReadout source={sessionSource}>
          {() =>
            paged.total ? (
              <>
                {paged.items.map((session) => (
                  <div className="profile-item" key={session.id}>
                    <div className="profile-item-main">
                      <div className="profile-item-title">
                        {session.mobile ? (
                          <Smartphone size={16} className="shrink-0 text-[var(--md-primary)]" />
                        ) : (
                          <Monitor size={16} className="shrink-0 text-[var(--md-primary)]" />
                        )}
                        <h3>{session.label}</h3>
                        {session.current && (
                          <span className="mp-pill mp-status-success">{c.currentSession}</span>
                        )}
                        <span
                          className={
                            'mp-pill ' + (session.expired ? 'mp-status-warn' : 'mp-status-info')
                          }
                        >
                          {session.expired ? c.expired : c.active}
                        </span>
                        {session.remember_me && (
                          <span className="mp-pill md-container">{c.remembered}</span>
                        )}
                      </div>
                      <div className="profile-meta">
                        <span>{session.ip_masked || c.unknownLocation}</span>
                        <span>
                          <Clock size={12} />
                          {c.lastActive}: {when(session.last_seen_at, locale)}
                        </span>
                      </div>
                      <div className="profile-meta">
                        <span>
                          {c.signedIn}: {when(session.created_at, locale)}
                        </span>
                        <span>
                          {c.expires}: {when(session.expires_at, locale)}
                        </span>
                      </div>
                    </div>
                    {!session.current && (
                      <div className="profile-item-actions">
                        <button
                          type="button"
                          className="mp-danger"
                          disabled={sessions.busy}
                          onClick={() =>
                            void sessions.run(async () => {
                              await api.auth.revokeSession(session.id);
                              await refreshUser();
                              sessionSource.reload();
                            }, c.signedOut)
                          }
                        >
                          {c.signOut}
                        </button>
                      </div>
                    )}
                  </div>
                ))}
                <Pagination
                  page={paged.page}
                  pages={paged.pages}
                  total={paged.total}
                  onChange={paged.setPage}
                  disabled={sessions.busy}
                />
              </>
            ) : (
              <ProfileEmpty
                title={baseSessions.length ? c.noMatching : c.noSessions}
                hint={status === 'expired' ? c.expiredHint : undefined}
                action={
                  baseSessions.length ? (
                    <button type="button" className="mp-tonal" onClick={clearFilters}>
                      {c.clearFilters}
                    </button>
                  ) : undefined
                }
              />
            )
          }
        </ProfileReadout>
      </section>
    </>
  );
}

function TwoFA({ enabled }: { enabled: boolean }) {
  const { state, refreshUser, closeModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  const zh = {
    enableTitle: '开启两步验证',
    disableTitle: '关闭两步验证',
    intro: '准备好验证器应用，添加一个基于时间的动态码账号。',
    getKey: '获取配对密钥',
    copyKey: '复制密钥到验证器',
    pairingLink: '查看配对链接',
    methodCode: '动态码验证',
    methodPassword: '密码验证',
    codeLabel: '6 位动态码',
    passwordLabel: '当前密码',
    confirmEnable: '验证并开启',
    confirmDisable: '确认关闭',
    enabledToast: '两步验证已开启',
    disabledToast: '两步验证已关闭',
  };
  const eng: typeof zh = {
    enableTitle: 'Enable two-step verification',
    disableTitle: 'Disable two-step verification',
    intro: 'Open an authenticator app and add a time-based code account.',
    getKey: 'Get setup key',
    copyKey: 'Add this key to your authenticator',
    pairingLink: 'Show setup link',
    methodCode: 'Authenticator code',
    methodPassword: 'Password',
    codeLabel: '6-digit code',
    passwordLabel: 'Current password',
    confirmEnable: 'Verify and enable',
    confirmDisable: 'Disable',
    enabledToast: 'Two-step verification enabled',
    disabledToast: 'Two-step verification disabled',
  };
  const c = en ? eng : zh;
  const [setup, setSetup] = useState<{ secret: string; otpauth_uri: string }>();
  const [method, choose] = useState<'code' | 'password'>('code');
  const a = useAction();
  return (
    <Popup title={enabled ? c.disableTitle : c.enableTitle}>
      {!enabled && !setup ? (
        <>
          <p>{c.intro}</p>
          <button
            type="button"
            disabled={a.busy}
            className="mp-button"
            onClick={() => void a.run(async () => setSetup(await api.auth.twoFA.setup()), '')}
          >
            {c.getKey}
          </button>
        </>
      ) : (
        <>
          {setup && (
            <>
              <h3>{c.copyKey}</h3>
              <CopyValue text={setup.secret} />
              <details>
                <summary className="cursor-pointer">{c.pairingLink}</summary>
                <CopyValue text={setup.otpauth_uri} />
              </details>
            </>
          )}
          {enabled && (
            <Tabs
              items={{ code: c.methodCode, password: c.methodPassword }}
              current={method}
              onChange={choose}
            />
          )}
          <form
            className="mp-stack"
            onSubmit={(e) => {
              e.preventDefault();
              const v = String(new FormData(e.currentTarget).get('verify'));
              void a.run(
                async () => {
                  if (enabled) {
                    await api.auth.twoFA.disable(method === 'code' ? { code: v } : { password: v });
                  } else {
                    await api.auth.twoFA.verify(v);
                  }
                  await refreshUser();
                },
                enabled ? c.disabledToast : c.enabledToast,
                closeModal,
              );
            }}
          >
            {method === 'code' ? (
              <label className="mp-field">
                {c.codeLabel}
                <input
                  key="code"
                  type="text"
                  name="verify"
                  autoComplete="one-time-code"
                  inputMode="numeric"
                  pattern="[0-9]{6}"
                  maxLength={6}
                  required
                />
              </label>
            ) : (
              <label className="mp-field">
                {c.passwordLabel}
                <input
                  key="password"
                  name="verify"
                  type="password"
                  required
                  autoComplete="current-password"
                />
              </label>
            )}
            <button disabled={a.busy} className={enabled ? 'mp-danger' : 'mp-button'}>
              {enabled ? c.confirmDisable : c.confirmEnable}
            </button>
          </form>
        </>
      )}
      <Notice error={a.error} />
    </Popup>
  );
}
