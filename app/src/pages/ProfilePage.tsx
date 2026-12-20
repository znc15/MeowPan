import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { Check, Crown } from 'lucide-react';
import { api, requestData, requestRaw, type UserStats } from '../lib/api';
import { useApp } from '../lib/store';
import { createPortal } from 'react-dom';
import AuthOverlay from '../overlays/AuthOverlay';
import { accountChanged } from '../lib/accountSession';
import { bytes, when, value, useResource, useAction } from '../lib/resources';
import { Tabs, Notice } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import { ProfileConfirm, ProfileReadout, usePagedList } from './ProfileShared';
import { Security } from './ProfileSecurity';
import { Tokens, Accounts as WebDAVAccounts } from './ProfileCredentials';
import { Events } from './ProfileEvents';
import Spinner from '../components/ui/Spinner';
import './profile-center.css';

const SpaceReport = lazy(() => import('../features/SpaceReport'));

type Tab = 'overview' | 'security' | 'tokens' | 'dav' | 'events';

const AVATAR_COLORS = [
  { color: '#0d74ce', zh: '蓝色', en: 'Blue' },
  { color: '#218358', zh: '绿色', en: 'Green' },
  { color: '#6550b9', zh: '紫色', en: 'Purple' },
  { color: '#815e46', zh: '棕色', en: 'Brown' },
  { color: '#c02d60', zh: '玫红', en: 'Rose' },
  { color: '#00749e', zh: '青色', en: 'Teal' },
];

export default function ProfilePage() {
  const { state, set, refreshUser } = useApp();
  useEffect(() => {
    void refreshUser();
  }, [refreshUser]);
  const en = state.locale === 'en-US';
  const tabs: Record<Tab, string> = en
    ? {
        overview: 'Overview',
        security: 'Security',
        tokens: 'API Token',
        dav: 'WebDAV',
        events: 'Activity',
      }
    : {
        overview: '概览',
        security: '账号安全',
        tokens: 'API Token',
        dav: 'WebDAV',
        events: '个人动态',
      };
  return (
    <div className="mp-stack profile-center">
      <div className="profile-tabs">
        <Tabs items={tabs} current={state.profileTab} onChange={(v) => set('profileTab', v)} />
      </div>
      {state.profileTab === 'overview' ? (
        <Overview />
      ) : state.profileTab === 'security' ? (
        <Security />
      ) : state.profileTab === 'tokens' ? (
        <Tokens />
      ) : state.profileTab === 'dav' ? (
        <WebDAVAccounts />
      ) : (
        <Events />
      )}
    </div>
  );
}

type DeviceAccount = { id: string; name: string; email: string; current: boolean };
const accountsPath = '/api/v1/auth/accounts';
const loadAccounts = () => requestData<DeviceAccount[]>(accountsPath);

function DeviceAccounts() {
  const { state, openModal } = useApp();
  const en = state.locale === 'en-US';
  const zh = {
    title: '本机账号',
    add: '添加账号',
    current: '当前账号',
    switch: '切换',
    remove: '移除',
    confirmTitle: '移除账号',
    confirmDetail: (email: string) => `在本机退出 ${email}。`,
    removed: '账号已移除',
    reload: '刷新账号',
  };
  const eng: typeof zh = {
    title: 'Local accounts',
    add: 'Add account',
    current: 'Current account',
    switch: 'Switch',
    remove: 'Remove',
    confirmTitle: 'Remove account',
    confirmDetail: (email) => `Sign out ${email} on this device.`,
    removed: 'Account removed',
    reload: 'Reload accounts',
  };
  const c = en ? eng : zh;
  const title = useRef<HTMLHeadingElement>(null);
  const source = useResource(loadAccounts);
  const accounts = usePagedList(source.data, 5, 'accounts', title);
  const action = useAction();
  const [adding, setAdding] = useState(false);
  return (
    <section className="mp-panel" data-profile-section="accounts">
      <div className="mp-split">
        <h2 ref={title} className="scroll-mt-4">
          {c.title}
        </h2>
        <button
          type="button"
          className="mp-tonal"
          disabled={action.busy}
          onClick={() => setAdding(true)}
        >
          {c.add}
        </button>
      </div>
      <ProfileReadout source={source}>
        {() =>
          accounts.total ? (
            accounts.items.map((a) => {
              const path = accountsPath + '/' + encodeURIComponent(a.id);
              return (
                <div className="profile-item" key={a.id}>
                  <div className="profile-item-main">
                    <div className="profile-item-title">
                      <h3>{a.name}</h3>
                      {a.current && <span className="mp-pill mp-status-success">{c.current}</span>}
                    </div>
                    <div className="profile-meta">
                      <span>{a.email}</span>
                    </div>
                  </div>
                  {!a.current && (
                    <div className="profile-item-actions">
                      <button
                        type="button"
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
                        {c.switch}
                      </button>
                      <button
                        type="button"
                        className="mp-text"
                        disabled={action.busy}
                        onClick={() =>
                          openModal(
                            <ProfileConfirm
                              title={c.confirmTitle}
                              detail={c.confirmDetail(a.email)}
                              confirmLabel={c.remove}
                              doneMessage={c.removed}
                              action={async () => {
                                await requestRaw<void>(path, { method: 'DELETE' });
                                source.reload();
                              }}
                            />,
                          )
                        }
                      >
                        {c.remove}
                      </button>
                    </div>
                  )}
                </div>
              );
            })
          ) : (
            <p className="mp-empty">{en ? 'No local accounts' : '暂无本机账号'}</p>
          )
        }
      </ProfileReadout>
      <Pagination
        page={accounts.page}
        pages={accounts.pages}
        total={accounts.total}
        onChange={accounts.setPage}
        disabled={action.busy || !source.data}
      />
      <Notice error={action.error} />
      {action.error && (
        <button type="button" className="mp-text self-start" onClick={source.reload}>
          {c.reload}
        </button>
      )}
      {adding && createPortal(<AuthOverlay onCancelAdd={() => setAdding(false)} />, document.body)}
    </section>
  );
}

function SpaceMeter({ total, used, reserved }: { total: number; used: number; reserved: number }) {
  const { state } = useApp();
  const en = state.locale === 'en-US';
  const zh = {
    usedAria: '已用空间',
    used: (amount: string) => `已用 ${amount}`,
    reserved: (amount: string) => `预留 ${amount}`,
    remaining: (amount: string) => `剩余 ${amount}`,
  };
  const eng: typeof zh = {
    usedAria: 'Storage used',
    used: (amount) => `Used ${amount}`,
    reserved: (amount) => `Reserved ${amount}`,
    remaining: (amount) => `Free ${amount}`,
  };
  const c = en ? eng : zh;
  const pct = total > 0 ? Math.min(100, (100 * used) / total) : 0;
  const format = (n: number) => bytes(String(n), state.locale);
  return (
    <div className="mp-stack !gap-2">
      <div className="mp-split">
        <strong className="tabular-nums">
          {format(used)} / {format(total)}
        </strong>
        {total > 0 && <span className="mp-sub">{pct.toFixed(1)}%</span>}
      </div>
      <div
        className="mp-track"
        role="meter"
        aria-label={c.usedAria}
        aria-valuenow={pct}
        aria-valuemin={0}
        aria-valuemax={100}
      >
        <span style={{ width: pct + '%' }} />
        <span
          style={{
            width: total > 0 ? Math.min(100 - pct, (reserved * 100) / total) + '%' : '0%',
          }}
        />
      </div>
      <div className="mp-row mp-sub">
        <span>{c.used(format(used))}</span>
        <span>
          <i className="mr-1 inline-block h-2 w-2 rounded-full bg-[var(--rx-amber-9)]" />
          {c.reserved(format(reserved))}
        </span>
        <span>{c.remaining(format(Math.max(0, total - used - reserved)))}</span>
      </div>
    </div>
  );
}

function SpaceAnalysisButton() {
  const { state, openModal } = useApp();
  return (
    <button
      type="button"
      data-profile-space
      className="mp-text"
      onClick={() =>
        openModal(
          <Suspense fallback={<Spinner />}>
            <SpaceReport />
          </Suspense>,
        )
      }
    >
      {state.locale === 'en-US' ? 'Storage analysis' : '空间分析'}
    </button>
  );
}

function AccountPlan() {
  const { state, goNav } = useApp();
  const en = state.locale === 'en-US';
  const zh = {
    expiresAt: (time: string) => `${time} 到期`,
    noExpiry: '长期有效',
    extraQuota: (amount: string) => `已扩容 ${amount}`,
    membership: '会员中心',
    unknownPlan: '当前方案',
  };
  const eng: typeof zh = {
    expiresAt: (time) => `Expires ${time}`,
    noExpiry: 'No expiry',
    extraQuota: (amount) => `Extra quota ${amount}`,
    membership: 'Membership',
    unknownPlan: 'Current plan',
  };
  const c = en ? eng : zh;
  const catalog = useResource(api.billing.catalog);
  return (
    <ProfileReadout source={catalog}>
      {(data) => {
        const m = data.membership;
        const planName =
          data.plans.find((p) => p.id === m.plan_id)?.name || state.user.group || c.unknownPlan;
        return (
          <section className="mp-panel">
            <div className="mp-split">
              <div className="mp-row">
                <span className="mdui-block-primary grid h-11 w-11 place-items-center rounded-2xl">
                  <Crown size={22} />
                </span>
                <div className="min-w-0">
                  <h2 className="break-words">{planName}</h2>
                  <small>
                    {m.expires_at ? c.expiresAt(when(m.expires_at, state.locale)) : c.noExpiry} /{' '}
                    {c.extraQuota(bytes(m.extra_quota_bytes, state.locale))}
                  </small>
                </div>
              </div>
              <div className="mp-row">
                <SpaceAnalysisButton />
                <button type="button" className="mp-tonal" onClick={() => goNav('billing')}>
                  {c.membership}
                </button>
              </div>
            </div>
            <SpaceMeter
              total={Number(m.quota_limit_bytes)}
              used={Number(m.quota_used_bytes)}
              reserved={Number(m.quota_reserved_bytes)}
            />
          </section>
        );
      }}
    </ProfileReadout>
  );
}

function Overview() {
  const { state, refreshUser } = useApp();
  const en = state.locale === 'en-US';
  const zh = {
    roles: { admin: '管理员', operator: '运维人员', user: '普通用户' },
    joined: (time: string) => `注册于 ${time}`,
    lastIp: (ip: string) => `上次登录 IP ${ip}`,
    noData: '暂无数据',
    nickname: '昵称',
    avatarText: '头像文字',
    avatarColors: '头像配色',
    currentColor: '当前配色',
    bio: '个人简介',
    save: '保存资料',
    saved: '资料已保存',
    storageUsage: '存储用量',
    shares: '有效分享',
    trash: '回收站',
    tokens: 'API Token',
    dav: 'WebDAV 账号',
  };
  const eng: typeof zh = {
    roles: { admin: 'Administrator', operator: 'Operator', user: 'User' },
    joined: (time) => `Joined ${time}`,
    lastIp: (ip) => `Last sign-in IP ${ip}`,
    noData: 'Not available',
    nickname: 'Display name',
    avatarText: 'Avatar initials',
    avatarColors: 'Avatar color',
    currentColor: 'Current color',
    bio: 'Bio',
    save: 'Save profile',
    saved: 'Profile saved',
    storageUsage: 'Storage usage',
    shares: 'Active shares',
    trash: 'Trash',
    tokens: 'API Token',
    dav: 'WebDAV accounts',
  };
  const c = en ? eng : zh;
  const u = state.user;
  const [bg, pick] = useState(u.avatarBg);
  const [initials, rename] = useState(u.avatarText);
  const stats = useResource(api.auth.stats);
  const save = useAction();
  const palette = AVATAR_COLORS.some((p) => p.color.toLowerCase() === bg.toLowerCase())
    ? AVATAR_COLORS
    : [{ color: bg, zh: c.currentColor, en: c.currentColor }, ...AVATAR_COLORS];
  const role = c.roles[u.role ?? 'user'];
  const fallbackGroups: Record<string, string> = {
    管理员: 'Administrator',
    运维审计: 'Auditor',
    标准用户: 'Standard user',
  };
  const group = en ? (fallbackGroups[u.group] ?? u.group) : u.group;
  return (
    <>
      <div className="mp-grid profile-overview-grid">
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
              c.saved,
              stats.reload,
            );
          }}
        >
          <div className="mp-row">
            <span
              className="md-avatar-organic grid h-16 w-16 shrink-0 place-items-center text-xl font-bold text-white"
              style={{ backgroundColor: bg }}
            >
              {initials}
            </span>
            <div className="min-w-0">
              <h2 className="break-words">{u.name}</h2>
              <small className="break-all">{u.email}</small>
              <div className="mp-row mt-1">
                <span className="mp-pill mp-status-info">{role}</span>
                {group && group !== role && <span className="mp-pill md-container">{group}</span>}
              </div>
            </div>
          </div>
          <div className="mp-sub profile-sub">
            <span>{c.joined(u.joinedAt || c.noData)}</span>
            <span>{c.lastIp(u.lastIp || c.noData)}</span>
          </div>
          <div className="profile-form-grid">
            <label className="mp-field">
              {c.nickname}
              <input
                name="name"
                id="profile-name-input"
                required
                maxLength={120}
                defaultValue={u.name}
              />
            </label>
            <label className="mp-field">
              {c.avatarText}
              <input
                required
                maxLength={4}
                value={initials}
                onChange={(e) => rename(e.target.value)}
              />
            </label>
          </div>
          <div className="profile-colors" role="group" aria-label={c.avatarColors}>
            {palette.map((p) => {
              const selected = p.color.toLowerCase() === bg.toLowerCase();
              return (
                <button
                  aria-pressed={selected}
                  aria-label={en ? p.en : p.zh}
                  type="button"
                  key={p.color}
                  style={{ backgroundColor: p.color }}
                  className="grid h-9 w-9 place-items-center rounded-full text-white"
                  onClick={() => pick(p.color)}
                >
                  {selected && <Check size={18} />}
                </button>
              );
            })}
          </div>
          <label className="mp-field">
            {c.bio}
            <textarea
              id="profile-bio-input"
              rows={3}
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
              {c.save}
            </button>
          </div>
        </form>
        <div className="mp-stack">
          <DeviceAccounts />
          {state.features.billing_enabled ? (
            <AccountPlan />
          ) : (
            <section className="mp-panel">
              <div className="mp-split">
                <h2>{c.storageUsage}</h2>
                <SpaceAnalysisButton />
              </div>
              <SpaceMeter
                total={state.quotaLimitBytes}
                used={state.quotaUsedBytes}
                reserved={state.quotaReservedBytes}
              />
            </section>
          )}
          <ProfileReadout source={stats}>
            {(s) => (
              <div className="profile-stat-grid">
                {[
                  ['shares', c.shares, s.share_count],
                  ['trash', c.trash, s.trash_count],
                  ['tokens', c.tokens, s.api_token_count],
                  ['dav', c.dav, s.webdav_account_count],
                ].map(([key, label, count]) => (
                  <div className="mp-panel !gap-2 profile-stat" data-profile-stat={key} key={key}>
                    <small>{label}</small>
                    <strong className="text-xl tabular-nums">
                      {typeof count === 'number' ? count.toLocaleString(state.locale) : c.noData}
                    </strong>
                  </div>
                ))}
              </div>
            )}
          </ProfileReadout>
        </div>
      </div>
      {stats.data && <Distribution stats={stats.data} />}
    </>
  );
}

function Distribution({ stats: s }: { stats: UserStats }) {
  const { state } = useApp();
  const en = state.locale === 'en-US';
  const zh = {
    fileTypes: '文件类型',
    policyUsage: '存储策略占用',
    includesTrash: '含回收站',
    types: {
      image: '图片',
      doc: '文档',
      video: '视频',
      audio: '音频',
      archive: '压缩包',
      code: '代码',
      other: '其他',
    },
    otherStorage: '其他存储',
    items: (count: number) => `${count.toLocaleString(state.locale)} 项`,
    noFiles: '暂无文件',
  };
  const eng: typeof zh = {
    fileTypes: 'File types',
    policyUsage: 'Storage by policy',
    includesTrash: 'Includes trash',
    types: {
      image: 'Images',
      doc: 'Documents',
      video: 'Video',
      audio: 'Audio',
      archive: 'Archives',
      code: 'Code',
      other: 'Other',
    },
    otherStorage: 'Other storage',
    items: (count) => `${count.toLocaleString(state.locale)} item${count === 1 ? '' : 's'}`,
    noFiles: 'No files yet',
  };
  const c = en ? eng : zh;
  const keys = ['image', 'doc', 'video', 'audio', 'archive', 'code', 'other'] as const;
  const files = keys
    .map((key) => ({
      key,
      label: c.types[key],
      ...(s.file_types[key] ?? { count: 0, size_bytes: '0' }),
    }))
    .filter((row) => row.count > 0 || Number(row.size_bytes) > 0);
  const policies = s.policies
    .filter((row) => Number(row.size_bytes) > 0)
    .map((row) => ({
      key: row.policy_id,
      label: state.policies.find((x) => x.id === row.policy_id)?.label || c.otherStorage,
      ...row,
    }));
  function list(
    rows: { key: string; label: string; size_bytes: string; count?: number }[],
    empty: string,
  ) {
    const total = rows.reduce((n, x) => n + Number(x.size_bytes || 0), 0);
    if (!rows.length) return <p className="mp-empty">{empty}</p>;
    return rows.map((x) => (
      <div key={x.key}>
        <div className="mp-split mb-2">
          <span className="break-words">{x.label}</span>
          <span className="tabular-nums">
            {x.count != null ? c.items(x.count) + ' / ' : ''}
            {bytes(x.size_bytes, state.locale)}
          </span>
        </div>
        <div className="mp-track">
          <span style={{ width: (total ? (Number(x.size_bytes) * 100) / total : 0) + '%' }} />
        </div>
      </div>
    ));
  }
  return (
    <div className="mp-grid profile-overview-grid">
      <section className="mp-panel">
        <h2>{c.fileTypes}</h2>
        {list(files, c.noFiles)}
      </section>
      <section className="mp-panel">
        <h2>
          {c.policyUsage} <small>{c.includesTrash}</small>
        </h2>
        {list(policies, c.noFiles)}
      </section>
    </div>
  );
}
