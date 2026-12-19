import WorkspaceSettings from '../features/WorkspaceSettings';
import NotificationSubscriptions from '../features/NotificationSubscriptions';
import { useEffect, useState, type FormEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import { api, type ProbeResultDTO } from '../lib/api';
import { useApp } from '../lib/store';
import { messages, formatCapacityGB, formatDateTime } from '../lib/i18n';
import { driverName, formatError, probeMessage } from '../lib/i18n/errors';
import { InstallButton } from '../lib/pwa';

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

function StoragePoliciesTab() {
  const { state, refreshUser } = useApp();
  const { locale } = state;
  const t = messages[locale].settings;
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
    <div className="space-y-5">
      {availablePolicies.length === 0 ? (
        <div className="md-container rounded-[16px] p-6 text-center text-[13px] md-text-variant">
          {t.noPolicies}
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {availablePolicies.map((policy) => {
            const policyId = policy.id ?? '';
            const isDefault = policy.isDefault;
            const probe = policyId ? probes[policyId] : undefined;
            const probing = probe?.status === 'loading';
            const hasLimit = Number.isFinite(policy.totalGB) && policy.totalGB > 0;
            const usedPct = hasLimit
              ? Math.min(100, Math.max(0, (policy.usedGB / policy.totalGB) * 100))
              : 0;
            return (
              <div
                key={policyId || policy.value}
                className={`md-container flex flex-col justify-between gap-3 rounded-[16px] p-4 ${
                  isDefault ? 'ring-2 ring-[var(--md-primary)]' : ''
                }`}
              >
                <div className="space-y-3">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="truncate text-[15px] font-semibold md-text">
                        {policy.label}
                      </div>
                      <div className="mt-0.5 truncate font-mono text-[12px] md-text-variant">
                        {policy.value}
                      </div>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 text-[12px]">
                    <span className="mp-status-info rounded-[6px] px-2 py-0.5 font-semibold">
                      {driverName(locale, policy.driver)}
                    </span>
                    {isDefault ? (
                      <span
                        className="rounded-[6px] px-2 py-0.5 font-semibold"
                        style={{
                          backgroundColor: 'var(--md-primary-container)',
                          color: 'var(--md-on-primary-container)',
                        }}
                      >
                        {t.default}
                      </span>
                    ) : null}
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
                        {hasLimit
                          ? formatCapacityGB(locale, policy.totalGB)
                          : messages[locale].noData}
                      </span>
                    </div>
                    {hasLimit && (
                      <>
                        <div className="md-sheet h-2 w-full overflow-hidden rounded-[6px]">
                          <div
                            className="h-full"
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
                    className="md-btn-text md-ripple flex-1 rounded-[10px] mp-hairline px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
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

function AccountTab() {
  const { state, toast, refreshUser } = useApp();
  const { locale } = state;
  const { settings: t, errors, tabs } = messages[locale];
  const [name, setName] = useState(state.user.name);
  const [bio, setBio] = useState(state.user.bio);
  const [profileBusy, setProfileBusy] = useState(false);
  const [profileError, setProfileError] = useState('');
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [pwdBusy, setPwdBusy] = useState(false);
  const [pwdError, setPwdError] = useState('');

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
      const updated = await api.auth.updateProfile({ name: nextName, bio: bio.trim() });
      await refreshUser();
      setName(updated.name);
      setBio(updated.bio || '');
      toast(t.saved(updated.name));
    } catch (err) {
      setProfileError(formatError(locale, err));
    } finally {
      setProfileBusy(false);
    }
  };

  const changePassword = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!currentPassword) {
      setPwdError(errors.currentRequired);
      return;
    }
    if (Array.from(newPassword).length < 8) {
      setPwdError(errors.shortPassword);
      return;
    }
    if (newPassword !== confirmPassword) {
      setPwdError(errors.mismatch);
      return;
    }
    setPwdBusy(true);
    setPwdError('');
    try {
      await api.auth.changePassword({
        current_password: currentPassword,
        new_password: newPassword,
      });
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      toast(t.updated);
    } catch (err) {
      setPwdError(formatError(locale, err));
    } finally {
      setPwdBusy(false);
    }
  };

  return (
    <div className="space-y-4">
      <form
        onSubmit={(e) => void saveProfile(e)}
        className="md-container space-y-4 rounded-[16px] p-5 text-[13px]"
      >
        <h2 className="text-[15px] font-semibold md-text">{tabs.account}</h2>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor="set-user-name" className="mb-1 block text-[12px] md-text-variant">
              {t.name}
            </label>
            <input
              id="set-user-name"
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
          <div>
            <label htmlFor="set-user-email" className="mb-1 block text-[12px] md-text-variant">
              {t.email}
            </label>
            <input
              id="set-user-email"
              type="email"
              value={state.user.email}
              readOnly
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px] opacity-70"
            />
          </div>
        </div>
        <div>
          <label htmlFor="set-user-bio" className="mb-1 block text-[12px] md-text-variant">
            {t.bio}
          </label>
          <input
            id="set-user-bio"
            type="text"
            value={bio}
            onChange={(e) => setBio(e.target.value)}
            className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
          />
        </div>
        {profileError ? (
          <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {profileError}
          </div>
        ) : null}
        <button
          type="submit"
          id="save-account-settings-btn"
          disabled={profileBusy}
          className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-50"
        >
          {profileBusy ? t.saving : t.save}
        </button>
      </form>

      <form
        noValidate
        onSubmit={(e) => void changePassword(e)}
        className="md-container space-y-4 rounded-[16px] p-5 text-[13px]"
      >
        <h2 className="text-[15px] font-semibold md-text">{t.password}</h2>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div>
            <label
              htmlFor="set-current-password"
              className="mb-1 block text-[12px] md-text-variant"
            >
              {t.current}
            </label>
            <input
              id="set-current-password"
              type="password"
              autoComplete="current-password"
              value={currentPassword}
              onChange={(e) => setCurrentPassword(e.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
          <div>
            <label htmlFor="set-new-password" className="mb-1 block text-[12px] md-text-variant">
              {t.next}
            </label>
            <input
              id="set-new-password"
              type="password"
              autoComplete="new-password"
              minLength={8}
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
          <div>
            <label
              htmlFor="set-confirm-password"
              className="mb-1 block text-[12px] md-text-variant"
            >
              {t.confirm}
            </label>
            <input
              id="set-confirm-password"
              type="password"
              autoComplete="new-password"
              minLength={8}
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
        </div>
        {pwdError ? (
          <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {pwdError}
          </div>
        ) : null}
        <button
          type="submit"
          id="change-password-btn"
          disabled={pwdBusy}
          className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-50"
        >
          {pwdBusy ? t.updating : t.update}
        </button>
      </form>
    </div>
  );
}

function AccountShortcuts() {
  const { state, set, goNav } = useApp();
  const en = state.locale === 'en-US';
  return (
    <section className="md-container rounded-[var(--md-radius-card)] px-4 py-2 sm:px-5">
      <h2 className="py-3 text-[15px] font-semibold md-text">
        {en ? 'Security and devices' : '安全与设备'}
      </h2>
      {(
        [
          ['security', en ? 'Two-factor authentication and sessions' : '两步验证、登录方式与设备'],
          ['tokens', en ? 'API tokens' : 'API 令牌'],
          ['dav', en ? 'WebDAV accounts' : 'WebDAV 账号'],
        ] as const
      ).map(([key, label]) => (
        <button
          key={key}
          className="mp-hairline-t flex min-h-12 w-full items-center justify-between gap-2 py-3 text-left text-[13px] font-medium md-text hover:text-[var(--md-primary)]"
          onClick={() => {
            set('profileTab', key);
            goNav('profile');
          }}
        >
          {label}
          <Icon name="chevron-right" className="h-4 w-4 shrink-0" />
        </button>
      ))}
    </section>
  );
}

function AppearanceTab() {
  const { state, set, toggleTheme } = useApp();
  const t = messages[state.locale].appearance;
  return (
    <div className="space-y-4">
      <div className="md-container space-y-5 rounded-[16px] p-5 text-[13px]">
        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">{t.language}</h2>
          <div className="grid grid-cols-2 gap-2">
            <button
              type="button"
              data-set-locale="zh-CN"
              lang="zh-CN"
              aria-pressed={state.locale === 'zh-CN'}
              onClick={() => set('locale', 'zh-CN')}
              className={`${
                state.locale === 'zh-CN' ? 'md-btn-filled' : 'md-btn-tonal'
              } md-ripple h-10 rounded-[10px] text-[12px] font-semibold`}
            >
              简体中文
            </button>
            <button
              type="button"
              data-set-locale="en-US"
              lang="en-US"
              aria-pressed={state.locale === 'en-US'}
              onClick={() => set('locale', 'en-US')}
              className={`${
                state.locale === 'en-US' ? 'md-btn-filled' : 'md-btn-tonal'
              } md-ripple h-10 rounded-[10px] text-[12px] font-semibold`}
            >
              English
            </button>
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
                className={`${state.themeMode === mode ? 'md-btn-filled' : 'md-btn-tonal'} flex items-center justify-center gap-1 h-10 rounded-[10px] text-[12px] font-semibold`}
              >
                <Icon name={icon} className="hidden sm:block w-4 h-4" />
                {label}
              </button>
            ))}
          </div>
        </div>
        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">{t.color}</h2>
          <div className="grid grid-cols-3 gap-2">
            {SEEDS.map((seed) => (
              <button
                key={seed.id}
                type="button"
                data-seed-pick={seed.id}
                aria-pressed={state.seed === seed.id}
                onClick={() => set('seed', seed.id)}
                className={`md-sheet mp-hairline md-ripple flex items-center gap-1.5 rounded-[10px] px-1.5 sm:px-3 py-2.5 text-[12px] font-semibold ${
                  state.seed === seed.id ? 'ring-2 ring-[var(--md-primary)]' : ''
                }`}
              >
                <span className="h-3.5 w-3.5 rounded-[4px]" style={{ backgroundColor: seed.hex }} />
                <span className="md-text">{t.seed[seed.id]}</span>
              </button>
            ))}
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
      <label className="md-container flex items-center justify-between gap-4 rounded-[var(--md-radius-card)] px-5 py-4 text-[13px] font-medium md-text">
        {state.locale === 'en-US' ? 'Collapse desktop sidebar' : '收起桌面侧边栏'}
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
  const { state } = useApp();
  const tab = state.settingsTab;
  if (tab === 'files' || tab === 'sharing')
    return <WorkspaceSettings key={tab} sharing={tab === 'sharing'} />;
  if (tab === 'policies')
    return (
      <div className="pb-8">
        <StoragePoliciesTab />
      </div>
    );
  return (
    <div className="max-w-3xl space-y-4 pb-8">
      {tab === 'account' && (
        <>
          <AccountTab />
          <AccountShortcuts />
        </>
      )}
      {tab === 'notifications' && (
        <div className="md-container rounded-[var(--md-radius-card)]">
          <NotificationSubscriptions />
        </div>
      )}
      {tab === 'appearance' && <AppearanceTab />}
    </div>
  );
}
