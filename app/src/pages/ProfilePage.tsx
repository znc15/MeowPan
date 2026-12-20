import { useEffect, useRef, useState } from 'react';
import { Check, ShieldCheck, Monitor, KeyRound, FolderSync } from 'lucide-react';
import {
  api,
  apiUrl,
  requestData,
  requestRaw,
  type UserStats,
  type PersonalToken,
  type DAVAccount,
} from '../lib/api';
import { useApp } from '../lib/store';
import { createPortal } from 'react-dom';
import FileHistoryDialog from '../features/FileHistoryDialog';
import AuthOverlay from '../overlays/AuthOverlay';
import { accountChanged, enabledLogins } from '../lib/accountSession';
import { bytes, expiry, when, value, useResource, useAction } from '../lib/resources';
import {
  Tabs,
  CopyValue,
  Popup,
  Confirm,
  Expiration,
  Notice,
  Readout,
} from '../components/ui/Common';
import Select from '../components/ui/Select';
import Pagination, { usePagination } from '../components/ui/Pagination';
import { Membership, SpaceMeter } from '../features/Membership';

const tabs = {
  overview: '资料与空间',
  security: '账号安全',
  tokens: 'API Token',
  dav: 'WebDAV',
  events: '个人动态',
};
const kinds = {
  image: '图片',
  doc: '文档',
  video: '视频',
  audio: '音频',
  archive: '压缩包',
  code: '代码',
  other: '其他',
};
const roles = { admin: '管理员', operator: '运维人员', user: '普通用户' };
export default function ProfilePage() {
  const { state, set, refreshUser } = useApp();
  useEffect(() => {
    void refreshUser();
  }, [refreshUser]);
  return (
    <div className="mp-stack">
      <Tabs items={tabs} current={state.profileTab} onChange={(v) => set('profileTab', v)} />
      {state.profileTab === 'overview' ? (
        <Overview />
      ) : state.profileTab === 'security' ? (
        <Security />
      ) : state.profileTab === 'tokens' ? (
        <Tokens />
      ) : state.profileTab === 'dav' ? (
        <Accounts />
      ) : (
        <Events />
      )}
    </div>
  );
}
type DeviceAccount = { id: string; name: string; email: string; current: boolean };
const accountsPath = '/api/v1/auth/accounts';
const loadAccounts = () => requestData<DeviceAccount[]>(accountsPath);
function useAccountPagination<T>(items: T[] | undefined, size = 10) {
  const title = useRef<HTMLHeadingElement>(null);
  // A reload briefly clears the resource. Only clamp the page once the new rows arrive.
  const [last, setLast] = useState<T[]>([]);
  if (items && items !== last) setLast(items);
  const list = usePagination(items ?? last, size);
  function onChange(page: number) {
    list.setPage(page);
    title.current?.scrollIntoView({ block: 'nearest' });
  }
  return { title, records: { ...list, onChange } };
}
function DeviceAccounts() {
  const source = useResource(loadAccounts);
  const { title, records: accounts } = useAccountPagination(source.data, 5);
  const action = useAction();
  const { openModal } = useApp();
  const [adding, setAdding] = useState(false);
  return (
    <section className="mp-panel">
      <div className="mp-split">
        <h2 ref={title} className="scroll-mt-4">
          本机账号
        </h2>
        <button className="mp-tonal" disabled={action.busy} onClick={() => setAdding(true)}>
          添加账号
        </button>
      </div>
      <Readout source={source}>
        {() =>
          accounts.items.map((a) => {
            const path = accountsPath + '/' + encodeURIComponent(a.id);
            return (
              <div className="mp-line mp-split" key={a.id}>
                <div className="min-w-0 break-all">
                  <h3>{a.name}</h3>
                  <small>{a.email}</small>
                </div>
                {a.current ? (
                  <span className="mp-pill mp-status-success">当前账号</span>
                ) : (
                  <div className="mp-row">
                    <button
                      className="mp-tonal"
                      disabled={action.busy}
                      onClick={() =>
                        void action.run(async () => {
                          await requestData<{ csrf_token: string }>(path + '/switch', {
                            method: 'POST',
                          });
                          accountChanged();
                        }, '')
                      }
                    >
                      切换
                    </button>
                    <button
                      className="mp-text"
                      disabled={action.busy}
                      onClick={() =>
                        openModal(
                          <Confirm
                            title="移除账号"
                            detail={'在本机退出 ' + a.email + '。'}
                            action={async () => {
                              await requestRaw<void>(path, { method: 'DELETE' });
                              source.reload();
                            }}
                          />,
                        )
                      }
                    >
                      移除
                    </button>
                  </div>
                )}
              </div>
            );
          })
        }
      </Readout>
      <Pagination
        page={accounts.page}
        pages={accounts.pages}
        total={accounts.total}
        onChange={accounts.onChange}
        disabled={action.busy || !source.data}
      />
      <Notice error={action.error} />
      {action.error && (
        <button className="mp-text" onClick={source.reload}>
          刷新账号
        </button>
      )}
      {adding && createPortal(<AuthOverlay onCancelAdd={() => setAdding(false)} />, document.body)}
    </section>
  );
}
function AccountPlan() {
  const catalog = useResource(api.billing.catalog);
  return <Readout source={catalog}>{(c) => <Membership catalog={c} shortcut />}</Readout>;
}
function Overview() {
  const { state, refreshUser } = useApp();
  const u = state.user;
  const [bg, pick] = useState(u.avatarBg);
  const [initials, rename] = useState(u.avatarText);
  const stats = useResource(api.auth.stats);
  const save = useAction();
  return (
    <>
      <div className="mp-grid">
        <form
          className="mp-panel"
          onSubmit={(e) => {
            e.preventDefault();
            const data = new FormData(e.currentTarget);
            void save.run(
              async () => {
                await api.auth.updateProfile({
                  name: value(data, 'name'),
                  bio: value(data, 'bio'),
                  avatar_bg: bg,
                  avatar_text: initials.trim(),
                });
                await refreshUser();
              },
              '资料已保存',
              stats.reload,
            );
          }}
        >
          <div className="mp-row">
            <span
              className="md-avatar-organic grid h-16 w-16 place-items-center font-bold text-white"
              style={{ backgroundColor: bg }}
            >
              {initials}
            </span>
            <div className="min-w-0">
              <h2>{u.name}</h2>
              <small>{u.email}</small>
              <div className="mp-row mt-1">
                <span className="mp-pill mp-status-info">{roles[u.role ?? 'user']}</span>
                {u.group !== roles[u.role ?? 'user'] && (
                  <span className="mp-pill md-container">{u.group}</span>
                )}
              </div>
            </div>
          </div>
          <div className="mp-sub">
            注册于 {u.joinedAt || '暂无数据'} / 上次登录 IP {u.lastIp || '暂无数据'}
          </div>
          <div className="grid grid-cols-2 gap-3">
            <label className="mp-field">
              昵称
              <input
                name="name"
                id="profile-name-input"
                required
                maxLength={120}
                defaultValue={u.name}
              />
            </label>
            <label className="mp-field">
              头像文字
              <input
                required
                maxLength={4}
                value={initials}
                onChange={(e) => rename(e.target.value)}
              />
            </label>
          </div>
          <div className="mp-row" aria-label="头像配色">
            {Object.entries({
              蓝色: '#0d74ce',
              绿色: '#218358',
              紫色: '#6550b9',
              棕色: '#815e46',
              玫红: '#c02d60',
              青色: '#00749e',
            }).map(([name, color]) => (
              <button
                aria-pressed={color === bg}
                type="button"
                key={color}
                aria-label={name}
                style={{ backgroundColor: color }}
                className="grid h-8 w-8 place-items-center rounded-full text-white"
                onClick={() => pick(color)}
              >
                {bg === color && <Check size={18} />}
              </button>
            ))}
          </div>
          <label className="mp-field">
            个人简介
            <textarea
              id="profile-bio-input"
              rows={2}
              name="bio"
              maxLength={2000}
              defaultValue={u.bio}
            />
          </label>
          <Notice error={save.error} />
          <div className="mp-end">
            <button
              id="profile-save-btn"
              className="mp-button"
              disabled={save.busy || !initials.trim()}
            >
              保存资料
            </button>
          </div>
        </form>
        <div className="mp-stack">
          <DeviceAccounts />
          {state.features.billing_enabled ? (
            <AccountPlan />
          ) : (
            <div className="mp-panel">
              <h2>存储用量</h2>
              <SpaceMeter
                total={state.quotaLimitBytes}
                used={state.quotaUsedBytes}
                reserved={state.quotaReservedBytes}
              />
            </div>
          )}
          <Readout source={stats}>
            {(s) => (
              <div className="grid grid-cols-2 gap-3">
                {[
                  ['有效分享', s.share_count],
                  ['回收站', s.trash_count],
                  ['API Token', s.api_token_count],
                  ['WebDAV 账号', s.webdav_account_count],
                ].map(([name, count]) => (
                  <div className="mp-panel !gap-2" key={name}>
                    <small>{name}</small>
                    <strong className="text-xl tabular-nums">{count ?? '暂无数据'}</strong>
                  </div>
                ))}
              </div>
            )}
          </Readout>
        </div>
      </div>
      {stats.data && <Distribution stats={stats.data} />}
    </>
  );
}
function Distribution({ stats: s }: { stats: UserStats }) {
  const { state } = useApp();
  const files = Object.entries(kinds).map(([k, label]) => ({ label, ...s.file_types[k] }));
  const policies = s.policies.map((p) => ({
    label: state.policies.find((x) => x.id === p.policy_id)?.label || p.policy_id,
    ...p,
  }));
  function list(rows: { label: string; size_bytes: string; count?: number }[]) {
    const total = rows.reduce((n, x) => n + Number(x.size_bytes || 0), 0);
    return rows.length ? (
      rows.map((x, i) => (
        <div key={i}>
          <div className="mp-split mb-2">
            <span>{x.label}</span>
            <span className="tabular-nums">
              {x.count != null ? x.count + ' 项 / ' : ''}
              {bytes(x.size_bytes)}
            </span>
          </div>
          <div className="mp-track">
            <span style={{ width: (total ? (Number(x.size_bytes) * 100) / total : 0) + '%' }} />
          </div>
        </div>
      ))
    ) : (
      <p className="mp-empty">暂无文件</p>
    );
  }
  return (
    <div className="mp-grid">
      <section className="mp-panel">
        <h2>文件类型</h2>
        {list(files)}
      </section>
      <section className="mp-panel">
        <h2>
          存储策略占用 <small>含回收站</small>
        </h2>
        {list(policies)}
      </section>
    </div>
  );
}
function Events() {
  const { state, openModal } = useApp();
  const en = state.locale === 'en-US';
  const [params, setParams] = useState({ page: 1 });
  const events = useResource(api.auth.stats, params);
  const actions: Record<string, string> = {
    'auth.login': '登录',
    'auth.account_switch': '切换账号',
    'auth.account_remove': '移除本机账号',
    'auth.logout': '退出登录',
    'auth.register': '注册',
    'auth.profile_update': '更新资料',
    'auth.password_change': '修改密码',
    'totp.setup': '设置两步验证',
    'totp.verify': '开启两步验证',
    'totp.disable': '关闭两步验证',
    'token.create': '创建 API Token',
    'auth.session_revoke': '下线设备',
    'file.upload': '上传文件',
    'file.edit': '编辑文件',
    'file.rename': '重命名',
    'file.move': '移动文件',
    'file.update': '更新文件属性',
    'file.copy': '复制文件',
    'file.undo': '撤销文件操作',
    'file.trash': '移至回收站',
    'trash.restore': '还原文件',
    'folder.create': '新建文件夹',
    'file.markdown.create': '新建文档',
  };
  return (
    <section className="mp-panel" aria-label="个人动态">
      <div className="mp-row">
        <button
          type="button"
          className="mp-button"
          onClick={() => openModal(<FileHistoryDialog />)}
        >
          {en ? 'File history' : '文件操作记录'}
        </button>
      </div>
      <Readout source={events}>
        {(s) =>
          s.recent_events.length ? (
            s.recent_events.map((e) => (
              <div key={e.id} className="mp-line mp-split">
                <div className="mp-row">
                  <span className={'mp-pill mp-status-' + (e.level === 'info' ? 'info' : e.level)}>
                    {e.level === 'error' ? '错误' : e.level === 'warn' ? '提醒' : '记录'}
                  </span>
                  {actions[e.action] ?? e.action}
                  {e.error_code && <small>{e.error_code}</small>}
                </div>
                <small>{when(e.occurred_at)}</small>
              </div>
            ))
          ) : (
            <p className="mp-empty">暂无操作记录</p>
          )
        }
      </Readout>
      <Pagination
        page={events.data?.page ?? 1}
        pages={events.data?.pages ?? 1}
        total={events.data?.total}
        onChange={(page) => setParams({ page })}
      />
    </section>
  );
}
function Security() {
  const { state, openModal, refreshUser } = useApp();
  const pwd = useAction(),
    sessions = useAction(),
    bind = useAction();
  const providers = enabledLogins(state.oauthProviders);
  const others = state.sessions.filter((s) => !s.current);
  const { title, records: devices } = useAccountPagination(state.sessions);
  return (
    <>
      <div className="mp-grid">
        <form
          className="mp-panel"
          onSubmit={(e) => {
            e.preventDefault();
            const form = e.currentTarget;
            const f = new FormData(form);
            void pwd.run(async () => {
              const new_password = String(f.get('new'));
              if (new_password !== f.get('again')) throw Error('两次输入的新密码不一致');
              await api.auth.changePassword({
                current_password: String(f.get('current')),
                new_password,
              });
              form.reset();
              await refreshUser();
            }, '密码已更新，其他设备已下线');
          }}
        >
          <h2>修改密码</h2>
          <label className="mp-field">
            当前密码
            <input name="current" type="password" autoComplete="current-password" required />
          </label>
          <label className="mp-field">
            新密码
            <input
              name="new"
              type="password"
              autoComplete="new-password"
              required
              minLength={8}
              placeholder="至少 8 个字符"
            />
          </label>
          <label className="mp-field">
            确认新密码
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
              更新密码
            </button>
          </div>
        </form>
        <div className="mp-stack">
          <section className="mp-panel">
            <h2 className="mp-row">
              <ShieldCheck size={18} />
              两步验证
            </h2>
            <div className="mp-split">
              <span>动态验证码 (TOTP)</span>
              <button
                className={state.user.twoFA ? 'mp-danger' : 'mp-tonal'}
                onClick={() => openModal(<TwoFA enabled={state.user.twoFA} />)}
              >
                {state.user.twoFA ? '关闭两步验证' : '开启两步验证'}
              </button>
            </div>
          </section>
          {providers.length > 0 && (
            <section className="mp-panel">
              <h2>第三方登录</h2>
              {providers.map((p) => {
                const identity = state.identities.find((i) => i.provider_key === p.provider_key);
                return (
                  <div className="mp-split mp-line" key={p.provider_key}>
                    <div>
                      <h3>{p.display_name}</h3>
                      {identity && (
                        <small>{identity.email || identity.display_name || '已绑定'}</small>
                      )}
                    </div>
                    {identity ? (
                      <button
                        className="mp-danger"
                        onClick={() =>
                          openModal(
                            <Confirm
                              title="解绑"
                              detail={'解绑后将无法通过 ' + p.display_name + ' 登录当前账号。'}
                              action={async () => {
                                await api.auth.unlinkIdentity(identity.id);
                                await refreshUser();
                              }}
                            />,
                          )
                        }
                      >
                        解绑
                      </button>
                    ) : (
                      <button
                        className="mp-tonal"
                        disabled={bind.busy}
                        onClick={() =>
                          void bind.run(async () => {
                            const res = await api.oauth.start(p.provider_key, {
                              purpose: 'bind',
                              return_to: '/profile#security',
                            });
                            location.assign(res.authorize_url);
                          }, '')
                        }
                      >
                        绑定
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
      <section className="mp-panel">
        <div className="mp-split">
          <h2 ref={title} className="mp-row scroll-mt-4">
            <Monitor size={18} />
            登录设备
          </h2>
          <button
            className="mp-text"
            disabled={!others.length || sessions.busy}
            onClick={() =>
              openModal(
                <Confirm
                  title="下线其他全部设备"
                  detail={'将结束其他 ' + others.length + ' 个登录会话。'}
                  action={async () => {
                    await api.auth.revokeOtherSessions();
                    await refreshUser();
                  }}
                />,
              )
            }
          >
            下线其他全部设备
          </button>
        </div>
        <Notice error={sessions.error} />
        {devices.items.map((s) => (
          <div className="mp-line mp-split" key={s.id}>
            <div>
              <h3>{s.device}</h3>
              <small>
                {s.location} / 最近活动 {s.time}
              </small>
            </div>
            {s.current ? (
              <span className="mp-pill mp-status-success">当前设备</span>
            ) : (
              <button
                className="mp-danger"
                disabled={sessions.busy}
                onClick={() =>
                  void sessions.run(async () => {
                    await api.auth.revokeSession(s.id);
                    await refreshUser();
                  }, '设备已下线')
                }
              >
                下线
              </button>
            )}
          </div>
        ))}
        <Pagination
          page={devices.page}
          pages={devices.pages}
          total={devices.total}
          onChange={devices.onChange}
          disabled={sessions.busy}
        />
      </section>
    </>
  );
}
function TwoFA({ enabled }: { enabled: boolean }) {
  const { refreshUser, closeModal } = useApp();
  const [setup, setSetup] = useState<{ secret: string; otpauth_uri: string }>();
  const [method, choose] = useState<'code' | 'password'>('code');
  const a = useAction();
  return (
    <Popup title={enabled ? '关闭两步验证' : '开启两步验证'}>
      {!enabled && !setup ? (
        <>
          <p>准备好验证器应用，添加一个基于时间的动态码账号。</p>
          <button
            disabled={a.busy}
            className="mp-button"
            onClick={() => void a.run(async () => setSetup(await api.auth.twoFA.setup()), '')}
          >
            获取配对密钥
          </button>
        </>
      ) : (
        <>
          {setup && (
            <>
              <h3>复制密钥到验证器</h3>
              <CopyValue text={setup.secret} />
              <details>
                <summary className="cursor-pointer">查看配对链接</summary>
                <CopyValue text={setup.otpauth_uri} />
              </details>
            </>
          )}
          {enabled && (
            <Tabs
              items={{ code: '动态码验证', password: '密码验证' }}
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
                  if (enabled)
                    await api.auth.twoFA.disable(method === 'code' ? { code: v } : { password: v });
                  else await api.auth.twoFA.verify(v);
                  await refreshUser();
                },
                enabled ? '两步验证已关闭' : '两步验证已开启',
                closeModal,
              );
            }}
          >
            {method === 'code' ? (
              <label className="mp-field">
                6 位动态码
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
                当前密码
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
              {enabled ? '确认关闭' : '验证并开启'}
            </button>
          </form>
        </>
      )}
      <Notice error={a.error} />
    </Popup>
  );
}
function Credential({ secret, username }: { secret: string; username?: string }) {
  const { closeModal } = useApp();
  return (
    <Popup title={username ? 'WebDAV 账号已创建' : 'API Token 已创建'}>
      {username && (
        <>
          <small>用户名</small>
          <CopyValue text={username} />
        </>
      )}
      <p>{username ? '密码' : 'Token'} 仅显示一次，请在关闭前复制保存。</p>
      <CopyValue text={secret} />
      <button className="mp-button" onClick={closeModal}>
        已保存，关闭
      </button>
    </Popup>
  );
}
function Tokens() {
  const list = useResource(api.auth.tokens.list);
  const { title, records: tokens } = useAccountPagination(list.data);
  const { openModal } = useApp();
  const a = useAction();
  return (
    <>
      <form
        className="mp-panel"
        onSubmit={(e) => {
          e.preventDefault();
          const form = e.currentTarget;
          const d = new FormData(form);
          void a.run(async () => {
            const created = await api.auth.tokens.create({
              name: value(d, 'name'),
              scope: value(d, 'scope') as PersonalToken['scope'],
              expires_at: expiry(d),
            });
            form.reset();
            openModal(<Credential secret={created.token} />);
            tokens.setPage(1);
            list.reload();
          }, '');
        }}
      >
        <h2 className="mp-row">
          <KeyRound size={18} />
          创建 API Token
        </h2>
        <div className="mp-grid">
          <label className="mp-field">
            名称
            <input required name="name" placeholder="例如：备份脚本" />
          </label>
          <label className="mp-field">
            权限
            <Select label="权限" name="scope" options={{ read: '只读', write: '读写' }} />
          </label>
          <Expiration />
        </div>
        <Notice error={a.error} />
        <div className="mp-end">
          <button className="mp-button" disabled={a.busy}>
            创建 Token
          </button>
        </div>
      </form>
      <section className="mp-panel">
        <h2 ref={title} className="scroll-mt-4">
          个人 API Token
        </h2>
        <Readout source={list}>
          {(items) =>
            items.length ? (
              tokens.items.map((t) => {
                const status = t.revoked_at
                  ? '已吊销'
                  : t.expires_at && Date.parse(t.expires_at) <= Date.now()
                    ? '已过期'
                    : '';
                return (
                  <div key={t.id} className="mp-line mp-split">
                    <div>
                      <h3>
                        {t.name} / {t.scope === 'read' ? '只读' : '读写'}
                      </h3>
                      <small>
                        {t.token_prefix}… /{' '}
                        {t.expires_at ? when(t.expires_at) + ' 到期' : '长期有效'} /{' '}
                        {t.last_used_at ? '上次使用 ' + when(t.last_used_at) : '尚未使用'}
                      </small>
                    </div>
                    {status ? (
                      <small>{status}</small>
                    ) : (
                      <button
                        className="mp-danger"
                        onClick={() =>
                          openModal(
                            <Confirm
                              title="吊销"
                              detail={
                                '吊销「' + t.name + '」后，使用此 Token 的应用将失去访问权限。'
                              }
                              action={async () => {
                                await api.auth.tokens.revoke(t.id);
                                list.reload();
                              }}
                            />,
                          )
                        }
                      >
                        吊销
                      </button>
                    )}
                  </div>
                );
              })
            ) : (
              <p className="mp-empty">尚未创建 API Token</p>
            )
          }
        </Readout>
        <Pagination
          page={tokens.page}
          pages={tokens.pages}
          total={tokens.total}
          onChange={tokens.onChange}
          disabled={!list.data}
        />
      </section>
    </>
  );
}
function Accounts() {
  const list = useResource(api.webdav.list);
  const { title, records: accounts } = useAccountPagination(list.data);
  const { openModal } = useApp();
  const a = useAction();
  function edit(account?: DAVAccount) {
    openModal(
      <DAVForm
        account={account}
        reload={() => {
          if (!account) accounts.setPage(1);
          list.reload();
        }}
      />,
    );
  }
  return (
    <>
      <section className="mp-panel">
        <h2>WebDAV 挂载地址</h2>
        <CopyValue text={new URL(apiUrl('/dav/'), window.location.href).href} />
      </section>
      <section className="mp-panel">
        <div className="mp-split">
          <h2 ref={title} className="mp-row scroll-mt-4">
            <FolderSync size={18} />
            挂载账号
          </h2>
          <button className="mp-button" onClick={() => edit()}>
            新建账号
          </button>
        </div>
        <Notice error={a.error} />
        <Readout source={list}>
          {(items) =>
            items.length ? (
              accounts.items.map((t) => (
                <div key={t.id} className="mp-line mp-split">
                  <div>
                    <h3>
                      {t.name} / {t.username}
                    </h3>
                    <p>
                      {t.root_path} / {t.read_only ? '只读' : '读写'}
                    </p>
                    <small>
                      {t.last_used_at ? '上次使用 ' + when(t.last_used_at) : '尚未使用'}
                    </small>
                  </div>
                  <div className="mp-row">
                    <label className="mp-row">
                      <input
                        className="md-switch"
                        type="checkbox"
                        checked={t.enabled}
                        disabled={a.busy}
                        onChange={() =>
                          void a.run(
                            () => api.webdav.update(t.id, { enabled: !t.enabled }),
                            '',
                            list.reload,
                          )
                        }
                      />
                      {t.enabled ? '已启用' : '已停用'}
                    </label>
                    <button className="mp-text" onClick={() => edit(t)}>
                      编辑
                    </button>
                    <button
                      className="mp-danger"
                      onClick={() =>
                        openModal(
                          <Confirm
                            title="删除账号"
                            detail={'删除「' + t.name + '」后，已挂载的客户端将断开连接。'}
                            action={async () => {
                              await api.webdav.delete(t.id);
                              list.reload();
                            }}
                          />,
                        )
                      }
                    >
                      删除
                    </button>
                  </div>
                </div>
              ))
            ) : (
              <p className="mp-empty">尚未创建挂载账号</p>
            )
          }
        </Readout>
        <Pagination
          page={accounts.page}
          pages={accounts.pages}
          total={accounts.total}
          onChange={accounts.onChange}
          disabled={a.busy || !list.data}
        />
      </section>
    </>
  );
}
function DAVForm({ account: t, reload }: { account?: DAVAccount; reload: () => void }) {
  const { openModal, closeModal } = useApp();
  const a = useAction();
  return (
    <Popup title={t ? '编辑 WebDAV 账号' : '新建 WebDAV 账号'}>
      <form
        className="mp-stack"
        onSubmit={(e) => {
          e.preventDefault();
          const f = new FormData(e.currentTarget);
          const body = {
            name: value(f, 'name'),
            root_path: value(f, 'root_path') || '/',
            read_only: f.has('read_only'),
            enabled: f.has('enabled'),
          };
          void a.run(async () => {
            if (t) {
              await api.webdav.update(t.id, body);
              closeModal();
            } else {
              const created = await api.webdav.create({
                ...body,
                username: value(f, 'username') || undefined,
                password: String(f.get('password') || '') || undefined,
              });
              openModal(<Credential username={created.username} secret={created.password} />);
            }
            reload();
          }, '');
        }}
      >
        <label className="mp-field">
          名称
          <input name="name" defaultValue={t?.name} required />
        </label>
        {!t && (
          <>
            <label className="mp-field">
              用户名
              <input autoComplete="off" name="username" placeholder="留空自动生成" />
            </label>
            <label className="mp-field">
              密码
              <input
                name="password"
                type="password"
                autoComplete="new-password"
                minLength={12}
                placeholder="自动生成，或输入至少 12 位强密码"
              />
            </label>
          </>
        )}
        <label className="mp-field">
          根目录
          <input name="root_path" defaultValue={t?.root_path ?? '/'} required />
        </label>
        <div className="mp-split">
          <label className="mp-row">
            <input
              name="read_only"
              type="checkbox"
              className="md-switch"
              defaultChecked={t?.read_only}
            />
            只读
          </label>
          <label className="mp-row">
            <input
              name="enabled"
              type="checkbox"
              className="md-switch"
              defaultChecked={t?.enabled ?? true}
            />
            启用
          </label>
        </div>
        <Notice error={a.error} />
        <button className="mp-button" disabled={a.busy}>
          {t ? '保存' : '创建账号'}
        </button>
      </form>
    </Popup>
  );
}
