import WorkspaceSettings from '../features/WorkspaceSettings';
import NotificationSubscriptions from '../features/NotificationSubscriptions';
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useRef,
  useState,
  type ChangeEvent,
  type FormEvent,
} from 'react';
import { createPortal } from 'react-dom';
import { Camera, Check, Crown, Trash2 } from 'lucide-react';
import { Icon } from '../components/ui/Icon';
import {
  api,
  apiUrl,
  requestData,
  requestRaw,
  type ProbeResultDTO,
  type UserStats,
} from '../lib/api';
import { SUPPORTED_LOCALES, isNonChineseLocale, pickLocale } from '../lib/appearance';
import { useApp, type AppState } from '../lib/store';
import { messages, formatCapacityGB, formatDateTime } from '../lib/i18n';
import { driverName, formatError, probeMessage } from '../lib/i18n/errors';
import { InstallButton } from '../lib/pwa';
import { accountChanged } from '../lib/accountSession';
import { bytes, when, useAction, useKeepPrevious, useResource } from '../lib/resources';
import { Notice } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import { DialogSkeleton, FormSectionSkeleton } from '../components/ui/Skeleton';
import AuthOverlay from '../overlays/AuthOverlay';
import { ProfileConfirm, usePagedList } from './ProfileShared';
import { Security } from './ProfileSecurity';
import { Tokens, Accounts as WebDAVAccounts } from './ProfileCredentials';
import { Events } from './ProfileEvents';
import './profile-center.css';

const SpaceReport = lazy(() => import('../features/SpaceReport'));

export type UnifiedSettingsTab =
  | 'account'
  | 'security'
  | 'files'
  | 'sharing'
  | 'policies'
  | 'notifications'
  | 'appearance'
  | 'events';

export function resolveUnifiedSettingsTab(state: AppState): UnifiedSettingsTab {
  if (state.nav === 'profile') {
    if (state.profileTab === 'security') return 'security';
    if (state.profileTab === 'dav' || state.profileTab === 'tokens') return 'files';
    if (state.profileTab === 'events') return 'events';
    return 'account';
  }
  if (state.settingsTab === 'account') {
    if (state.profileTab === 'security') return 'security';
    if (state.profileTab === 'events') return 'events';
  }
  return state.settingsTab;
}

type ProbeState =
  | { status: 'loading' }
  | { status: 'done'; result: ProbeResultDTO }
  | { status: 'error'; error: unknown };

const SEEDS = [
  { id: 'blue' as const, hex: '#0b57d0' },
  { id: 'sage' as const, hex: '#146c2e' },
  { id: 'terracotta' as const, hex: '#9c4221' },
  { id: 'violet' as const, hex: '#6750a4' },
  { id: 'amber' as const, hex: '#825500' },
  { id: 'rose' as const, hex: '#984061' },
];

const SHAPES = ['crisp', 'standard', 'expressive'] as const;
const DENSITIES = ['comfortable', 'compact'] as const;

const AVATAR_COLORS = [
  { color: '#0d74ce', zh: '蓝色', en: 'Blue' },
  { color: '#218358', zh: '绿色', en: 'Green' },
  { color: '#6550b9', zh: '紫色', en: 'Purple' },
  { color: '#815e46', zh: '棕色', en: 'Brown' },
  { color: '#c02d60', zh: '玫红', en: 'Rose' },
  { color: '#00749e', zh: '青色', en: 'Teal' },
];

function StoragePoliciesTab() {
  const { state, refreshUser } = useApp();
  const { locale } = state;
  const i18n = pickLocale(locale, messages);
  const t = i18n.settings;
  const availablePolicies = state.policies.filter((p) => p.enabled !== false);
  const [probes, setProbes] = useState<Record<string, ProbeState>>({});

  useEffect(() => {
    void refreshUser();
  }, [refreshUser]);

  const runProbe = async (policyId: string) => {
    setProbes((prev) => ({ ...prev, [policyId]: { status: 'loading' } }));
    try {
      const res = await api.policies.probe(policyId);
      setProbes((prev) => ({ ...prev, [policyId]: { status: 'done', result: res } }));
    } catch (err) {
      setProbes((prev) => ({
        ...prev,
        [policyId]: { status: 'error', error: err },
      }));
    }
  };

  return (
    <div className="space-y-5 pt-1">
      {availablePolicies.length === 0 ? (
        <div className="md-container mp-hairline rounded-[16px] p-6 text-center text-[13px] md-text-variant">
          {t.noPolicies}
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {availablePolicies.map((policy) => {
            const policyId = policy.id ?? '';
            const isDefault = Boolean(policy.isDefault);
            const probe = policyId ? probes[policyId] : undefined;
            const probing = probe?.status === 'loading';
            const hasLimit = Number.isFinite(policy.totalGB) && policy.totalGB > 0;
            const usedPct = hasLimit
              ? Math.min(100, Math.max(0, (policy.usedGB / policy.totalGB) * 100))
              : 0;
            return (
              <div
                key={policyId || policy.value}
                className={`flex flex-col justify-between gap-3.5 rounded-[16px] p-4 transition-colors duration-[250ms] ease-out ${
                  isDefault
                    ? 'border-[0.5px] border-[var(--rx-blue-8)] bg-[var(--rx-blue-2)]'
                    : 'md-container mp-hairline'
                }`}
              >
                <div className="space-y-3">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="truncate text-[15px] font-semibold md-text">
                        {policy.label}
                      </div>
                      {policy.remark ? (
                        <div className="mt-0.5 truncate text-[12px] md-text-variant">
                          {policy.remark}
                        </div>
                      ) : null}
                      <div className="mt-0.5 truncate font-mono text-[12px] md-text-variant">
                        {policy.value}
                      </div>
                    </div>
                    {isDefault ? (
                      <span className="mp-status-info shrink-0 rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                        {t.default}
                      </span>
                    ) : null}
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 text-[12px]">
                    <span className="mp-status-info rounded-[6px] px-2 py-0.5 font-semibold">
                      {driverName(locale, policy.driver)}
                    </span>
                    <span className="md-text-variant">
                      {t.region} {policy.region || '—'}
                    </span>
                  </div>

                  <div className="text-[12px] md-text-variant">
                    <span className="md-text-variant">{t.endpoint} </span>
                    <span className="font-mono break-all md-text" title={policy.endpoint}>
                      {policy.endpoint || '—'}
                    </span>
                  </div>

                  <div>
                    <div className="mb-1 flex items-center justify-between gap-2 text-[12px]">
                      <span className="md-text-variant">{t.usage}</span>
                      <span className="tabular-nums md-text">
                        {formatCapacityGB(locale, policy.usedGB)} /{' '}
                        {hasLimit ? formatCapacityGB(locale, policy.totalGB) : i18n.noData}
                      </span>
                    </div>
                    {hasLimit && (
                      <>
                        <div className="md-sheet h-2 w-full overflow-hidden rounded-[6px]">
                          <div
                            className="h-full transition-[width] duration-[250ms] ease-out"
                            style={{ width: `${usedPct}%`, backgroundColor: 'var(--md-primary)' }}
                          />
                        </div>
                        <div className="mt-1 text-right text-[12px] tabular-nums md-text-variant">
                          {usedPct.toFixed(1)}%
                        </div>
                      </>
                    )}
                  </div>

                  <div aria-live="polite" className="min-h-[20px] text-[12px]">
                    {probing ? <span className="md-text-variant">{t.probing}</span> : null}
                    {probe?.status === 'done' ? (
                      <span className="flex flex-wrap items-center gap-1.5">
                        <span
                          className={`rounded-[6px] px-2 py-0.5 font-semibold ${
                            probe.result.healthy ? 'mp-status-success' : 'mp-status-error'
                          }`}
                        >
                          {probe.result.healthy ? t.healthy : t.unhealthy}
                        </span>
                        <span className="tabular-nums md-text">
                          {t.latency} {probe.result.latency_ms.toLocaleString(locale)} ms
                        </span>
                        <time dateTime={probe.result.checked_at} className="md-text-variant">
                          {t.checked} {formatDateTime(locale, probe.result.checked_at)}
                        </time>
                        {probe.result.message && probe.result.message !== 'ok' ? (
                          <span className="md-text-variant">
                            {probeMessage(locale, probe.result.message)}
                          </span>
                        ) : null}
                      </span>
                    ) : null}
                    {probe?.status === 'error' ? (
                      <span className="mp-status-error inline-block rounded-[6px] px-2 py-0.5 font-semibold">
                        {formatError(locale, probe.error)}
                      </span>
                    ) : null}
                  </div>
                </div>

                <div className="flex gap-2">
                  <button
                    type="button"
                    data-test-policy={policy.value}
                    data-probe-policy={policyId}
                    disabled={!policyId || probing}
                    onClick={() => void runProbe(policyId)}
                    className="md-btn-text md-ripple mp-hairline flex-1 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                  >
                    {t.probe}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

type DeviceAccount = { id: string; name: string; email: string; current: boolean };
type AccountCatalog = Awaited<ReturnType<typeof api.billing.catalog>>;
const accountsPath = '/api/v1/auth/accounts';
const loadAccounts = () => requestData<DeviceAccount[]>(accountsPath);

function DeviceAccounts({
  source,
  data,
}: {
  source: { data?: DeviceAccount[]; error?: string; reload: () => void };
  data?: DeviceAccount[];
}) {
  const { state, openModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  const c = en
    ? {
        title: 'Local accounts',
        add: 'Add account',
        current: 'Current account',
        switch: 'Switch',
        remove: 'Remove',
        confirmTitle: 'Remove account',
        confirmDetail: (email: string) => `Sign out ${email} on this device.`,
        removed: 'Account removed',
        reload: 'Reload accounts',
        empty: 'No local accounts',
      }
    : {
        title: '本机账号',
        add: '添加账号',
        current: '当前账号',
        switch: '切换',
        remove: '移除',
        confirmTitle: '移除账号',
        confirmDetail: (email: string) => `在本机退出 ${email}。`,
        removed: '账号已移除',
        reload: '刷新账号',
        empty: '暂无本机账号',
      };
  const title = useRef<HTMLHeadingElement>(null);
  const accounts = usePagedList(data, 5, 'accounts', title);
  const action = useAction();
  const [adding, setAdding] = useState(false);

  return (
    <section className="mp-panel mp-hairline" data-profile-section="accounts">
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
      {source.error && !data ? (
        <div className="mp-stack !gap-2">
          <Notice error={source.error} />
          <button type="button" className="mp-text self-start" onClick={source.reload}>
            {en ? 'Reload' : '重新加载'}
          </button>
        </div>
      ) : (
        <>
          {source.error && <Notice error={source.error} />}
          {accounts.total ? (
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
            <p className="mp-empty">{c.empty}</p>
          )}
        </>
      )}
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
  const en = isNonChineseLocale(state.locale);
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
        aria-label={en ? 'Storage used' : '已用空间'}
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
        <span>{en ? `Used ${format(used)}` : `已用 ${format(used)}`}</span>
        <span>
          <i className="mr-1 inline-block h-2 w-2 rounded-full bg-[var(--rx-amber-9)]" />
          {en ? `Reserved ${format(reserved)}` : `预留 ${format(reserved)}`}
        </span>
        <span>
          {en
            ? `Free ${format(Math.max(0, total - used - reserved))}`
            : `剩余 ${format(Math.max(0, total - used - reserved))}`}
        </span>
      </div>
    </div>
  );
}

function SpaceAnalysisButton() {
  const { state, openModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  return (
    <button
      type="button"
      data-profile-space
      className="mp-text"
      onClick={() =>
        openModal(
          <Suspense fallback={<DialogSkeleton />}>
            <SpaceReport />
          </Suspense>,
        )
      }
    >
      {en ? 'Storage analysis' : '空间分析'}
    </button>
  );
}

function AccountPlan({
  source,
  data,
}: {
  source: { data?: AccountCatalog | null; error?: string; reload: () => void };
  data?: AccountCatalog;
}) {
  const { state, goNav } = useApp();
  const en = isNonChineseLocale(state.locale);
  if (source.error && !data) {
    return (
      <section className="mp-panel mp-hairline">
        <Notice error={source.error} />
        <button type="button" className="mp-text self-start" onClick={source.reload}>
          {en ? 'Reload' : '重新加载'}
        </button>
      </section>
    );
  }
  if (!data) return null;
  const m = data.membership;
  const planName =
    data.plans.find((p) => p.id === m.plan_id)?.name ||
    state.user.group ||
    (en ? 'Current plan' : '当前方案');
  return (
    <section className="mp-panel mp-hairline">
      {source.error && <Notice error={source.error} />}
      <div className="mp-split">
        <div className="mp-row">
          <span className="mdui-block-primary grid h-11 w-11 place-items-center rounded-2xl">
            <Crown size={22} />
          </span>
          <div className="min-w-0">
            <h2 className="break-words">{planName}</h2>
            <small>
              {m.expires_at
                ? en
                  ? `Expires ${when(m.expires_at, state.locale)}`
                  : `${when(m.expires_at, state.locale)} 到期`
                : en
                  ? 'No expiry'
                  : '长期有效'}{' '}
              /{' '}
              {en
                ? `Extra quota ${bytes(m.extra_quota_bytes, state.locale)}`
                : `已扩容 ${bytes(m.extra_quota_bytes, state.locale)}`}
            </small>
          </div>
        </div>
        <div className="mp-row">
          <SpaceAnalysisButton />
          <button type="button" className="mp-tonal" onClick={() => goNav('billing')}>
            {en ? 'Membership' : '会员中心'}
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
}

function Distribution({ stats: s }: { stats: UserStats }) {
  const { state } = useApp();
  const en = isNonChineseLocale(state.locale);
  const types = en
    ? {
        image: 'Images',
        doc: 'Documents',
        video: 'Video',
        audio: 'Audio',
        archive: 'Archives',
        code: 'Code',
        other: 'Other',
      }
    : {
        image: '图片',
        doc: '文档',
        video: '视频',
        audio: '音频',
        archive: '压缩包',
        code: '代码',
        other: '其他',
      };
  const keys = ['image', 'doc', 'video', 'audio', 'archive', 'code', 'other'] as const;
  const files = keys
    .map((key) => ({
      key,
      label: types[key],
      ...(s.file_types[key] ?? { count: 0, size_bytes: '0' }),
    }))
    .filter((row) => row.count > 0 || Number(row.size_bytes) > 0);
  const policies = s.policies
    .filter((row) => Number(row.size_bytes) > 0)
    .map((row) => ({
      key: row.policy_id,
      label:
        state.policies.find((x) => x.id === row.policy_id)?.label ||
        (en ? 'Other storage' : '其他存储'),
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
            {x.count != null
              ? (en
                  ? `${x.count.toLocaleString(state.locale)} item${x.count === 1 ? '' : 's'}`
                  : `${x.count.toLocaleString(state.locale)} 项`) + ' / '
              : ''}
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
      <section className="mp-panel mp-hairline">
        <h2>{en ? 'File types' : '文件类型'}</h2>
        {list(files, en ? 'No files yet' : '暂无文件')}
      </section>
      <section className="mp-panel mp-hairline">
        <h2>
          {en ? 'Storage by policy' : '存储策略占用'}{' '}
          <small>{en ? 'Includes trash' : '含回收站'}</small>
        </h2>
        {list(policies, en ? 'No files yet' : '暂无文件')}
      </section>
    </div>
  );
}

function AccountTab() {
  const { state, set, toast, refreshUser } = useApp();
  const { locale } = state;
  const en = isNonChineseLocale(locale);
  const i18n = pickLocale(locale, messages);
  const { settings: t, errors } = i18n;
  const u = state.user;

  const [name, setName] = useState(u.name);
  const [bio, setBio] = useState(u.bio);
  const [initials, setInitials] = useState(u.avatarText);
  const [bg, setBg] = useState(u.avatarBg);
  const [avatarUrl, setAvatarUrl] = useState<string | undefined>(u.avatarUrl);
  const [avatarFailed, setAvatarFailed] = useState(false);
  const [avatarBusy, setAvatarBusy] = useState(false);
  const [profileBusy, setProfileBusy] = useState(false);
  const [profileError, setProfileError] = useState('');
  const avatarInputRef = useRef<HTMLInputElement>(null);
  const billingEnabled = Boolean(state.features.billing_enabled);
  const loadAccountCatalog = useCallback(
    () => (billingEnabled ? api.billing.catalog() : Promise.resolve(null)),
    [billingEnabled],
  );
  const stats = useResource(api.auth.stats);
  const accounts = useResource(loadAccounts);
  const catalog = useResource(loadAccountCatalog);
  const statsData = useKeepPrevious(stats.data, u.id);
  const accountsData = useKeepPrevious(accounts.data, u.id);
  const catalogData = useKeepPrevious(catalog.data ?? undefined, u.id);

  useEffect(() => {
    let active = true;
    void api.auth
      .me()
      .then(({ user }) => {
        if (!active) return;
        const nextUrl = user.avatar_url || undefined;
        setAvatarUrl(nextUrl);
        setAvatarFailed(false);
        set('user', (prev) =>
          prev.avatarUrl === nextUrl ? prev : { ...prev, avatarUrl: nextUrl },
        );
      })
      .catch(() => {
        // Ignore transient refresh failure.
      });
    return () => {
      active = false;
    };
  }, [u.id, set]);

  const palette = AVATAR_COLORS.some((p) => p.color.toLowerCase() === bg.toLowerCase())
    ? AVATAR_COLORS
    : [{ color: bg, zh: '当前配色', en: 'Current color' }, ...AVATAR_COLORS];

  const roles: Record<string, string> = en
    ? { admin: 'Administrator', operator: 'Operator', user: 'User' }
    : { admin: '管理员', operator: '运维人员', user: '普通用户' };
  const roleLabel = roles[u.role ?? 'user'] ?? roles.user;
  const fallbackGroups: Record<string, string> = {
    管理员: 'Administrator',
    运维审计: 'Auditor',
    标准用户: 'Standard user',
  };
  const groupLabel = en ? (fallbackGroups[u.group] ?? u.group) : u.group;

  const handleAvatarUpload = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    if (file.size > 5 * 1024 * 1024) {
      setProfileError(en ? 'Avatar image must be 5 MB or smaller.' : '头像图片大小不能超过 5 MB');
      return;
    }
    setAvatarBusy(true);
    setProfileError('');
    try {
      const updated = await api.auth.uploadAvatar(file);
      const nextUrl = updated.avatar_url
        ? `${updated.avatar_url}${updated.avatar_url.includes('?') ? '&' : '?'}t=${Date.now()}`
        : undefined;
      setAvatarUrl(nextUrl);
      setAvatarFailed(false);
      await refreshUser();
      set('user', (prev) => ({ ...prev, avatarUrl: nextUrl }));
      toast(en ? 'Avatar updated' : '头像已更新', 'success');
    } catch (err) {
      setProfileError(formatError(locale, err));
    } finally {
      setAvatarBusy(false);
    }
  };

  const handleAvatarDelete = async () => {
    setAvatarBusy(true);
    setProfileError('');
    try {
      await api.auth.deleteAvatar();
      setAvatarUrl(undefined);
      setAvatarFailed(false);
      await refreshUser();
      set('user', (prev) => ({ ...prev, avatarUrl: undefined }));
      toast(en ? 'Avatar removed' : '已移除头像', 'success');
    } catch (err) {
      setProfileError(formatError(locale, err));
    } finally {
      setAvatarBusy(false);
    }
  };

  const saveProfile = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const nextName = name.trim();
    if (!nextName) {
      setProfileError(errors.emptyName);
      return;
    }
    setProfileBusy(true);
    setProfileError('');
    try {
      const updated = await api.auth.updateProfile({
        name: nextName,
        bio: bio.trim(),
        avatar_bg: bg,
        avatar_text: initials.trim() || nextName.slice(0, 2).toUpperCase(),
      });
      await refreshUser();
      if (avatarUrl) {
        set('user', (prev) => ({
          ...prev,
          name: updated.name,
          bio: updated.bio || '',
          avatarBg: bg,
          avatarText: updated.avatar_text,
          avatarUrl,
        }));
      }
      setName(updated.name);
      setBio(updated.bio || '');
      setInitials(updated.avatar_text || initials);
      toast(t.saved(updated.name), 'success');
      stats.reload();
    } catch (err) {
      setProfileError(formatError(locale, err));
    } finally {
      setProfileBusy(false);
    }
  };

  const statsSettled = statsData !== undefined || Boolean(stats.error);
  const accountsSettled = accountsData !== undefined || Boolean(accounts.error);
  const catalogSettled = !billingEnabled || catalogData !== undefined || Boolean(catalog.error);
  if (!statsSettled || !accountsSettled || !catalogSettled) {
    return <FormSectionSkeleton variant="workspace" sections={2} fieldsPerSection={4} />;
  }

  return (
    <div className="mp-stack profile-center pb-8">
      <div className="mp-grid profile-overview-grid">
        <form className="mp-panel mp-hairline" onSubmit={(e) => void saveProfile(e)}>
          <div className="flex flex-wrap items-center gap-4">
            <div className="relative h-16 w-16 shrink-0">
              <button
                type="button"
                disabled={avatarBusy}
                aria-busy={avatarBusy}
                onClick={() => avatarInputRef.current?.click()}
                aria-label={
                  avatarBusy
                    ? en
                      ? 'Uploading avatar'
                      : '上传头像中'
                    : avatarUrl && !avatarFailed
                      ? en
                        ? 'Change avatar'
                        : '更换头像'
                      : en
                        ? 'Upload avatar'
                        : '上传头像'
                }
                title={
                  avatarBusy
                    ? en
                      ? 'Uploading…'
                      : '上传中…'
                    : avatarUrl && !avatarFailed
                      ? en
                        ? 'Change avatar'
                        : '更换头像'
                      : en
                        ? 'Upload avatar'
                        : '上传头像'
                }
                className="group relative block h-16 w-16 rounded-full disabled:opacity-60"
              >
                {avatarUrl && !avatarFailed ? (
                  <img
                    src={apiUrl(avatarUrl)}
                    alt={u.name}
                    className="h-16 w-16 rounded-full border-[0.5px] border-[var(--md-outline-variant)] object-cover"
                    onError={() => setAvatarFailed(true)}
                  />
                ) : (
                  <span
                    className="grid h-16 w-16 place-items-center rounded-full text-xl font-bold text-white"
                    style={{ backgroundColor: bg }}
                  >
                    {initials || u.avatarText}
                  </span>
                )}
                <span
                  aria-hidden="true"
                  className="md-sheet mp-hairline pointer-events-none absolute -bottom-0.5 -right-0.5 grid h-6 w-6 place-items-center rounded-full text-[var(--md-on-surface)] transition-colors duration-[250ms] ease-out group-hover:bg-[var(--md-surface-container-high)]"
                >
                  <Camera size={13} />
                </span>
              </button>
              <input
                ref={avatarInputRef}
                type="file"
                accept="image/png,image/jpeg,image/webp,image/gif"
                className="hidden"
                onChange={(e) => void handleAvatarUpload(e)}
              />
            </div>

            <div className="min-w-0 flex-1">
              <h2 className="break-words">{u.name}</h2>
              <small className="block break-all">{u.email}</small>
              <div className="mp-row mt-1.5">
                <span className="mp-pill mp-status-info">{roleLabel}</span>
                {groupLabel && groupLabel !== roleLabel && (
                  <span className="mp-pill md-container">{groupLabel}</span>
                )}
                {u.id && (
                  <span className="mp-pill md-container font-mono">UID {u.id.slice(0, 8)}</span>
                )}
              </div>
            </div>
          </div>

          {avatarUrl && !avatarFailed ? (
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={avatarBusy}
                onClick={() => void handleAvatarDelete()}
                className="md-btn-text md-ripple inline-flex h-8 items-center gap-1.5 rounded-[9px] px-3 text-[12px] font-medium text-[var(--rx-red-11)] disabled:opacity-50"
              >
                <Trash2 size={14} />
                {en ? 'Remove photo' : '移除头像'}
              </button>
            </div>
          ) : null}

          <div className="mp-sub profile-sub">
            <span>
              {en ? `Joined ${u.joinedAt || i18n.noData}` : `注册于 ${u.joinedAt || i18n.noData}`}
            </span>
            <span>
              {en ? `Last IP ${u.lastIp || i18n.noData}` : `上次登录 IP ${u.lastIp || i18n.noData}`}
            </span>
          </div>

          <div className="profile-form-grid">
            <label className="mp-field">
              {t.name}
              <input
                id="set-user-name"
                type="text"
                required
                maxLength={120}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </label>
            <label className="mp-field">
              {en ? 'Avatar initials' : '默认头像文字'}
              <input
                type="text"
                maxLength={4}
                value={initials}
                onChange={(e) => setInitials(e.target.value)}
              />
            </label>
          </div>

          <label className="mp-field">
            {t.email}
            <input
              id="set-user-email"
              type="email"
              value={u.email}
              readOnly
              className="opacity-70"
            />
          </label>

          <div>
            <div className="mb-1.5 text-[12px] font-medium md-text-variant">
              {en ? 'Fallback avatar color' : '默认头像配色'}
            </div>
            <div
              className="profile-colors"
              role="group"
              aria-label={en ? 'Avatar color' : '头像配色'}
            >
              {palette.map((p) => {
                const selected = p.color.toLowerCase() === bg.toLowerCase();
                return (
                  <button
                    aria-pressed={selected}
                    aria-label={en ? p.en : p.zh}
                    type="button"
                    key={p.color}
                    style={{ backgroundColor: p.color }}
                    className="grid h-8 w-8 place-items-center rounded-full text-white"
                    onClick={() => setBg(p.color)}
                  >
                    {selected && <Check size={16} />}
                  </button>
                );
              })}
            </div>
          </div>

          <label className="mp-field">
            {t.bio}
            <textarea
              id="set-user-bio"
              rows={3}
              maxLength={2000}
              value={bio}
              onChange={(e) => setBio(e.target.value)}
            />
          </label>

          {profileError ? (
            <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
              {profileError}
            </div>
          ) : null}

          <div className="mp-end">
            <button
              type="submit"
              id="save-account-settings-btn"
              disabled={profileBusy}
              className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              {profileBusy ? t.saving : t.save}
            </button>
          </div>
        </form>

        <div className="mp-stack">
          {billingEnabled ? (
            <AccountPlan source={catalog} data={catalogData} />
          ) : (
            <section className="mp-panel mp-hairline">
              <div className="mp-split">
                <h2>{en ? 'Storage usage' : '存储用量'}</h2>
                <SpaceAnalysisButton />
              </div>
              <SpaceMeter
                total={state.quotaLimitBytes}
                used={state.quotaUsedBytes}
                reserved={state.quotaReservedBytes}
              />
            </section>
          )}
          <DeviceAccounts source={accounts} data={accountsData} />
          {stats.error && !statsData ? (
            <section className="mp-panel mp-hairline">
              <Notice error={stats.error} />
              <button type="button" className="mp-text self-start" onClick={stats.reload}>
                {en ? 'Reload' : '重新加载'}
              </button>
            </section>
          ) : statsData ? (
            <>
              {stats.error && <Notice error={stats.error} />}
              <div className="profile-stat-grid">
                {[
                  ['shares', en ? 'Active shares' : '有效分享', statsData.share_count],
                  ['trash', en ? 'Trash' : '回收站', statsData.trash_count],
                  ['tokens', 'API Token', statsData.api_token_count],
                  ['dav', en ? 'WebDAV accounts' : 'WebDAV 账号', statsData.webdav_account_count],
                ].map(([key, label, count]) => (
                  <div
                    className="mp-panel mp-hairline !gap-2 profile-stat"
                    data-profile-stat={key}
                    key={key}
                  >
                    <small>{label}</small>
                    <strong className="text-xl tabular-nums">
                      {typeof count === 'number' ? count.toLocaleString(locale) : i18n.noData}
                    </strong>
                  </div>
                ))}
              </div>
            </>
          ) : null}
        </div>
      </div>
      {statsData && <Distribution stats={statsData} />}
    </div>
  );
}

function AppearanceTab() {
  const { state, set, toggleTheme } = useApp();
  const t = pickLocale(state.locale, messages).appearance;
  const en = isNonChineseLocale(state.locale);
  return (
    <div className="space-y-4">
      <div className="md-container mp-hairline space-y-5 rounded-[16px] p-5 text-[13px]">
        <div>
          <h2 className="mb-2.5 text-[15px] font-semibold md-text">{t.language}</h2>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {SUPPORTED_LOCALES.map((loc) => {
              const active = state.locale === loc.code;
              return (
                <button
                  key={loc.code}
                  type="button"
                  data-set-locale={loc.code}
                  lang={loc.htmlLang}
                  aria-pressed={active}
                  onClick={() => set('locale', loc.code)}
                  className={`md-ripple flex h-10 items-center justify-between gap-2 rounded-[10px] px-3 text-[12px] font-semibold transition-colors duration-[250ms] ease-out ${
                    active
                      ? 'border-[0.5px] border-[var(--rx-blue-8)] bg-[var(--md-secondary-container)] text-[var(--md-on-secondary-container)]'
                      : 'md-sheet mp-hairline md-text hover:bg-[var(--md-surface-container-high)]'
                  }`}
                >
                  <span className="truncate">{loc.nativeLabel}</span>
                  {active ? (
                    <Check size={14} className="shrink-0" />
                  ) : (
                    <span className="shrink-0 text-[12px] font-normal md-text-variant">
                      {loc.shortLabel}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </div>

        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">{t.mode}</h2>
          <div className="grid grid-cols-3 gap-2">
            {(
              [
                ['light', t.light, 'sun'],
                ['dark', t.dark, 'moon'],
                ['system', t.system, 'monitor'],
              ] as const
            ).map(([mode, label, icon]) => (
              <button
                key={mode}
                type="button"
                data-set-theme={mode}
                aria-pressed={state.themeMode === mode}
                title={label}
                aria-label={label}
                onClick={() => toggleTheme(mode)}
                className={`${state.themeMode === mode ? 'md-btn-filled' : 'md-btn-tonal'} flex h-10 items-center justify-center gap-1 rounded-[10px] text-[12px] font-semibold`}
              >
                <Icon name={icon} className="hidden h-4 w-4 sm:block" />
                {label}
              </button>
            ))}
          </div>
        </div>

        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">{t.color}</h2>
          <div className="grid grid-cols-3 gap-2">
            {SEEDS.map((seed) => {
              const active = state.seed === seed.id;
              return (
                <button
                  key={seed.id}
                  type="button"
                  data-seed-pick={seed.id}
                  aria-pressed={active}
                  onClick={() => set('seed', seed.id)}
                  className={`md-ripple flex items-center gap-1.5 rounded-[10px] px-2.5 py-2.5 text-[12px] font-semibold transition-colors duration-[250ms] ease-out sm:px-3 ${
                    active
                      ? 'border-[0.5px] border-[var(--rx-blue-8)] bg-[var(--rx-blue-2)]'
                      : 'md-sheet mp-hairline'
                  }`}
                >
                  <span
                    className="h-3.5 w-3.5 rounded-[4px]"
                    style={{ backgroundColor: seed.hex }}
                  />
                  <span className="md-text">{t.seed[seed.id]}</span>
                </button>
              );
            })}
          </div>
        </div>

        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">{t.shape}</h2>
          <div className="grid grid-cols-3 gap-2">
            {SHAPES.map((shape) => (
              <button
                key={shape}
                type="button"
                data-set-shape={shape}
                aria-pressed={state.shape === shape}
                onClick={() => set('shape', shape)}
                className={`${
                  state.shape === shape ? 'md-btn-filled' : 'md-btn-tonal'
                } md-ripple h-10 rounded-[10px] text-[12px] font-semibold`}
              >
                {t.shapes[shape]}
              </button>
            ))}
          </div>
        </div>

        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">{t.density}</h2>
          <div className="grid grid-cols-2 gap-2">
            {DENSITIES.map((density) => (
              <button
                key={density}
                type="button"
                data-set-density={density}
                aria-pressed={state.density === density}
                onClick={() => set('density', density)}
                className={`${
                  state.density === density ? 'md-btn-filled' : 'md-btn-tonal'
                } md-ripple h-10 rounded-[10px] text-[12px] font-semibold`}
              >
                {t.densities[density]}
              </button>
            ))}
          </div>
        </div>
      </div>

      <label className="md-container mp-hairline flex items-center justify-between gap-4 rounded-[var(--md-radius-card)] px-5 py-4 text-[13px] font-medium md-text">
        {en ? 'Collapse desktop sidebar' : '收起桌面侧边栏'}
        <input
          type="checkbox"
          className="md-switch shrink-0"
          checked={state.railMode}
          onChange={(e) => set('railMode', e.target.checked)}
        />
      </label>
      <InstallButton locale={state.locale} />
    </div>
  );
}

export default function SettingsPage() {
  const { state, refreshUser } = useApp();
  const tab = resolveUnifiedSettingsTab(state);

  useEffect(() => {
    void refreshUser();
  }, [refreshUser]);

  if (tab === 'account') {
    return <AccountTab />;
  }
  if (tab === 'security') {
    return (
      <div className="mp-stack profile-center pb-8">
        <Security />
      </div>
    );
  }
  if (tab === 'files') {
    return (
      <div className="space-y-6 pb-8">
        <WorkspaceSettings key="files" sharing={false} />
        <div className="mp-stack profile-center">
          <WebDAVAccounts />
          <Tokens />
        </div>
      </div>
    );
  }
  if (tab === 'sharing') {
    return (
      <div className="pb-8">
        <WorkspaceSettings key="sharing" sharing={true} />
      </div>
    );
  }
  if (tab === 'policies') {
    return (
      <div className="pb-8">
        <StoragePoliciesTab />
      </div>
    );
  }
  if (tab === 'events') {
    return (
      <div className="mp-stack profile-center pb-8">
        <Events />
      </div>
    );
  }
  return (
    <div className="max-w-3xl space-y-4 pb-8">
      {tab === 'notifications' && (
        <div className="md-container mp-hairline rounded-[var(--md-radius-card)]">
          <NotificationSubscriptions />
        </div>
      )}
      {tab === 'appearance' && <AppearanceTab />}
    </div>
  );
}
