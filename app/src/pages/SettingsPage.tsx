import { useEffect, useState, type FormEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import {
  ApiError,
  api,
  formatApiErrorMessage,
  type CloudConnectionDTO,
  type ProbeResultDTO,
} from '../lib/api';
import { useApp } from '../lib/store';
import { CloudProviderGrid, WebDAVConnectDialog } from '../components/drive/CloudDrivePanels';
import {
  driveProviderInfo,
  normalizeDriveProviders,
  storageDriverLabel,
  type DriveProviderInfo,
} from '../lib/connectors';

const GOOGLE_PERMISSIONS_URL = 'https://myaccount.google.com/permissions';

type ProbeState =
  | { status: 'loading' }
  | { status: 'done'; result: ProbeResultDTO }
  | { status: 'error'; message: string };

const DRIVE_STATUS_META: Record<string, { label: string; cls: string }> = {
  connected: { label: '已连接', cls: 'mp-status-success' },
  reauth_required: { label: '需重新授权', cls: 'mp-status-warn' },
  disconnecting: { label: '断开中', cls: 'mp-status-info' },
  disconnected: { label: '已断开', cls: 'mp-status-info' },
  pending: { label: '已断开', cls: 'mp-status-info' },
};

const SEEDS = [
  { id: 'blue' as const, zh: '海蓝', hex: '#0b57d0' },
  { id: 'sage' as const, zh: '森绿', hex: '#146c2e' },
  { id: 'terracotta' as const, zh: '陶棕', hex: '#9c4221' },
  { id: 'violet' as const, zh: '丁香', hex: '#6750a4' },
  { id: 'amber' as const, zh: '琥珀', hex: '#825500' },
  { id: 'rose' as const, zh: '玫瑰', hex: '#984061' },
];

const SHAPES = [
  { id: 'crisp' as const, label: '紧致' },
  { id: 'standard' as const, label: '标准' },
  { id: 'expressive' as const, label: '柔和' },
];

const DENSITIES = [
  { id: 'comfortable' as const, label: '舒适' },
  { id: 'compact' as const, label: '紧凑' },
];

function formatCapacityGB(gb: number): string {
  if (!Number.isFinite(gb)) return '暂无数据';
  if (gb <= 0) return '0 GB';
  if (gb >= 1000) return `${(gb / 1000).toFixed(2)} TB`;
  if (gb >= 10) return `${gb.toFixed(1)} GB`;
  return `${gb.toFixed(2)} GB`;
}

function DriveDisconnectDialog({
  conn,
  providerName,
  isGoogle,
}: {
  conn: CloudConnectionDTO;
  providerName: string;
  isGoogle: boolean;
}) {
  const { toast, closeModal, refreshDrive } = useApp();
  const [phase, setPhase] = useState<'confirm' | 'busy' | 'result'>('confirm');
  const [result, setResult] = useState<{
    status: string;
    local_disconnected: boolean;
    remote_revoked: boolean;
    manage_url: string;
  } | null>(null);
  const [error, setError] = useState('');

  const confirmDisconnect = async () => {
    setPhase('busy');
    setError('');
    try {
      const res = await api.drive.disconnect(conn.id);
      setResult(res);
      setPhase('result');
      await refreshDrive();
      toast(`${providerName} 连接已断开`);
    } catch (err) {
      setError(formatApiErrorMessage(err));
      setPhase('confirm');
    }
  };

  const manageUrl = result?.manage_url || (isGoogle ? GOOGLE_PERMISSIONS_URL : '');

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">
          {phase === 'result' ? '连接已断开' : `断开 ${providerName} 连接`}
        </h2>
        <button
          type="button"
          aria-label="关闭"
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      {phase === 'result' ? (
        <div className="space-y-3 px-6 pb-6 pt-2 text-[13px]">
          <div className="md-container rounded-[12px] px-3.5 py-3">
            <div className="truncate text-[13px] font-semibold md-text">
              {conn.remote_email || conn.remote_name || conn.remote_subject}
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span
              className={`rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${
                result?.local_disconnected ? 'mp-status-success' : 'mp-status-warn'
              }`}
            >
              {result?.local_disconnected ? '本地已断开' : '本地断开处理中'}
            </span>
            {isGoogle ? (
              <span
                className={`rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${
                  result?.remote_revoked ? 'mp-status-success' : 'mp-status-warn'
                }`}
              >
                {result?.remote_revoked ? '远端授权已撤销' : '远端撤销待重试'}
              </span>
            ) : null}
          </div>
          {isGoogle && !result?.remote_revoked ? (
            <div className="md-container rounded-[12px] px-3.5 py-3 text-[12px] md-text-variant">
              远端授权撤销尚未确认，可在 Google 账号权限页手动撤销。
            </div>
          ) : null}
          {manageUrl ? (
            <a
              href={manageUrl}
              target="_blank"
              rel="noreferrer noopener"
              className="inline-flex items-center gap-1.5 text-[12px] font-semibold"
              style={{ color: 'var(--md-primary)' }}
            >
              <Icon name="external-link" className="h-3.5 w-3.5" />
              {isGoogle ? '管理 Google 账号授权' : '管理云盘授权'}
            </a>
          ) : null}
          <div className="flex justify-end pt-1">
            <button
              type="button"
              onClick={closeModal}
              className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
            >
              完成
            </button>
          </div>
        </div>
      ) : (
        <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
          <div className="md-container rounded-[12px] px-3.5 py-3">
            <div className="truncate font-semibold md-text">
              {conn.remote_email || conn.remote_name || conn.remote_subject}
            </div>
          </div>
          <div className="md-text leading-relaxed">
            断开后，本地已同步的文件保留不变，远端云盘中的原文件不受影响。
          </div>
          {error ? (
            <div className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]">
              <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
              <span>{error}</span>
            </div>
          ) : null}
          <div className="flex items-center justify-end gap-2">
            <button
              type="button"
              disabled={phase === 'busy'}
              onClick={closeModal}
              className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
            >
              取消
            </button>
            <button
              type="button"
              disabled={phase === 'busy'}
              onClick={() => void confirmDisconnect()}
              className="md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50"
              style={{ backgroundColor: 'var(--rx-red-9)' }}
            >
              {phase === 'busy' ? '断开中...' : '断开连接'}
            </button>
          </div>
        </div>
      )}
    </>
  );
}

function CloudDrivesSection() {
  const { state, set, toast, openModal, goNav, refreshDrive } = useApp();
  const [providers, setProviders] = useState<DriveProviderInfo[]>(() =>
    normalizeDriveProviders(undefined),
  );
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [webdavOpen, setWebdavOpen] = useState(false);

  useEffect(() => {
    if (!state.features.drive_enabled) return;
    let active = true;
    void api.drive
      .listProviders()
      .then((raw) => {
        if (active) setProviders(normalizeDriveProviders(raw));
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [state.features.drive_enabled]);

  if (!state.features.drive_enabled) return null;

  const startOAuth = async (provider: DriveProviderInfo) => {
    if (provider.auth === 'webdav') {
      setWebdavOpen(true);
      return;
    }
    if (busyKey) return;
    setBusyKey(provider.provider_key);
    try {
      const res = await api.oauth.start(provider.provider_key, {
        purpose: 'drive',
        return_to: '/drive',
      });
      window.location.assign(res.authorize_url);
    } catch (err) {
      let message = formatApiErrorMessage(err);
      if (err instanceof ApiError) {
        const text = `${err.code} ${err.message}`.toLowerCase();
        if (
          err.status === 404 ||
          err.status === 503 ||
          err.status === 400 ||
          text.includes('config') ||
          text.includes('配置') ||
          text.includes('未启用') ||
          text.includes('credential') ||
          text.includes('client')
        ) {
          message = `${provider.display_name} 尚未在服务端配置 OAuth 凭据，请联系管理员完成配置后再试`;
        }
      }
      toast(message, 'error');
    } finally {
      setBusyKey(null);
    }
  };

  const handleWebDAVConnected = async (connId?: string) => {
    setWebdavOpen(false);
    await refreshDrive();
    if (connId) set('activeDriveConnectionId', connId);
    toast('WebDAV 个人网盘已连接', 'success');
  };

  const connections = state.driveConnections;

  return (
    <section className="md-container rounded-[16px] p-5">
      <div className="flex min-w-0 items-start gap-3">
        <div className="md-container-high flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px] md-text">
          <Icon name="cloud" className="h-5 w-5" />
        </div>
        <div className="min-w-0">
          <h2 className="text-[15px] font-semibold md-text">云盘连接</h2>
          <p className="mt-1 text-[12px] leading-relaxed md-text-variant">
            接入 Google Drive、OneDrive、Dropbox、Box、Yandex Disk 与 WebDAV
            个人网盘，每个云盘独立展示容量与连接状态。
          </p>
        </div>
      </div>

      <div className="mt-4">
        <CloudProviderGrid
          providers={providers}
          busyKey={busyKey}
          onConnect={(provider) => void startOAuth(provider)}
          onWebDAV={() => setWebdavOpen(true)}
        />
      </div>

      <div className="mt-6 mb-2 flex items-center justify-between gap-2">
        <h3 className="text-[13px] font-semibold md-text">已连接云盘</h3>
        <span className="tabular-nums text-[12px] md-text-variant">
          {connections.length} 个连接
        </span>
      </div>

      {connections.length === 0 ? (
        <div className="md-sheet mp-hairline rounded-[12px] p-4 text-[13px] md-text-variant">
          尚未连接云盘
        </div>
      ) : (
        <div className="space-y-3">
          {connections.map((conn) => {
            const provider = driveProviderInfo(conn.provider_key);
            const isWebDAV = provider.auth === 'webdav';
            const isGoogle = provider.provider_key === 'google_drive';
            const status = DRIVE_STATUS_META[conn.status] ?? {
              label: conn.status,
              cls: 'mp-status-info',
            };
            const canOpen = conn.status === 'connected';
            const account =
              conn.remote_email || conn.remote_name || conn.remote_subject || provider.display_name;
            return (
              <div key={conn.id} className="md-sheet mp-hairline rounded-[12px] p-4">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="flex min-w-0 items-start gap-3">
                    <div className="md-container-high flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] md-text">
                      <Icon name={provider.icon} className="h-4 w-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="mp-status-info rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                          {provider.display_name}
                        </span>
                        <span
                          className={`rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${status.cls}`}
                        >
                          {status.label}
                        </span>
                      </div>
                      <div className="mt-1 break-all text-[13px] font-semibold md-text">
                        {account}
                      </div>
                      <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] md-text-variant">
                        {conn.remote_name && conn.remote_email ? (
                          <span>{conn.remote_name}</span>
                        ) : null}
                        {conn.endpoint ? (
                          <span className="break-all font-mono">{conn.endpoint}</span>
                        ) : null}
                        {isGoogle ? (
                          <span className="mp-hairline md-container rounded-[6px] px-2 py-0.5">
                            仅已授权文件
                          </span>
                        ) : null}
                        {conn.last_error_code ? (
                          <span className="text-[var(--rx-red-11)]">{conn.last_error_code}</span>
                        ) : null}
                      </div>
                    </div>
                  </div>
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    disabled={!canOpen}
                    onClick={() => {
                      set('activeDriveConnectionId', conn.id);
                      goNav('drive');
                    }}
                    className="md-btn-tonal md-ripple rounded-[10px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                  >
                    打开云盘
                  </button>
                  {!canOpen ? (
                    <button
                      type="button"
                      disabled={busyKey !== null}
                      onClick={() => (isWebDAV ? setWebdavOpen(true) : void startOAuth(provider))}
                      className="md-btn-text md-ripple rounded-[10px] border border-[var(--md-outline-variant)] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                    >
                      重新连接
                    </button>
                  ) : null}
                  {conn.status !== 'disconnected' ? (
                    <button
                      type="button"
                      onClick={() =>
                        openModal(
                          <DriveDisconnectDialog
                            conn={conn}
                            providerName={provider.display_name}
                            isGoogle={isGoogle}
                          />,
                        )
                      }
                      className="md-ripple rounded-[10px] px-3 py-1.5 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)]"
                    >
                      断开连接
                    </button>
                  ) : null}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {webdavOpen ? (
        <WebDAVConnectDialog onClose={() => setWebdavOpen(false)} onDone={handleWebDAVConnected} />
      ) : null}
    </section>
  );
}

function StoragePoliciesTab() {
  const { state, set, toast, refreshUser, refreshDrive } = useApp();
  const [probes, setProbes] = useState<Record<string, ProbeState>>({});

  useEffect(() => {
    void refreshUser();
    void refreshDrive();
  }, [refreshUser, refreshDrive]);

  const runProbe = async (policyId: string) => {
    setProbes((prev) => ({ ...prev, [policyId]: { status: 'loading' } }));
    try {
      const res = await api.policies.probe(policyId);
      setProbes((prev) => ({ ...prev, [policyId]: { status: 'done', result: res } }));
    } catch (err) {
      setProbes((prev) => ({
        ...prev,
        [policyId]: { status: 'error', message: formatApiErrorMessage(err) },
      }));
    }
  };

  const setDefaultPolicy = (policyId: string, value: string, label: string) => {
    set('defaultPolicyId', policyId);
    set('defaultPolicy', value);
    toast(`已将 ${label} 设为默认存储`);
  };

  return (
    <div className="space-y-5">
      {state.policies.length === 0 ? (
        <div className="md-container rounded-[16px] p-6 text-center text-[13px] md-text-variant">
          暂无存储策略
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {state.policies.map((policy) => {
            const policyId = policy.id ?? '';
            const enabled = policy.enabled !== false;
            const isDefault = policyId
              ? state.defaultPolicyId === policyId
              : state.defaultPolicy === policy.value;
            const probe = policyId ? probes[policyId] : undefined;
            const probing = probe?.status === 'loading';
            const usedPct =
              policy.totalGB > 0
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
                    <span
                      className={`shrink-0 rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${
                        enabled ? 'mp-status-success' : 'mp-status-warn'
                      }`}
                    >
                      {enabled ? '已启用' : '已停用'}
                    </span>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 text-[12px]">
                    <span className="mp-status-info rounded-[6px] px-2 py-0.5 font-semibold">
                      {storageDriverLabel(policy.driver)}
                    </span>
                    {isDefault ? (
                      <span
                        className="rounded-[6px] px-2 py-0.5 font-semibold"
                        style={{
                          backgroundColor: 'var(--md-primary-container)',
                          color: 'var(--md-on-primary-container)',
                        }}
                      >
                        默认
                      </span>
                    ) : null}
                    <span className="md-text-variant">区域 {policy.region || '—'}</span>
                  </div>

                  <div className="text-[12px] md-text-variant">
                    <span className="md-text-variant">端点 </span>
                    <span className="font-mono break-all md-text" title={policy.endpoint}>
                      {policy.endpoint || '—'}
                    </span>
                  </div>

                  <div>
                    <div className="mb-1 flex items-center justify-between gap-2 text-[12px]">
                      <span className="md-text-variant">存储用量</span>
                      <span className="tabular-nums md-text">
                        {formatCapacityGB(policy.usedGB)} / {formatCapacityGB(policy.totalGB)}
                      </span>
                    </div>
                    <div className="md-sheet h-2 w-full overflow-hidden rounded-[6px]">
                      <div
                        className="h-full"
                        style={{ width: `${usedPct}%`, backgroundColor: 'var(--md-primary)' }}
                      />
                    </div>
                    <div className="mt-1 text-right text-[12px] tabular-nums md-text-variant">
                      {usedPct.toFixed(1)}%
                    </div>
                  </div>

                  <div className="min-h-[20px] text-[12px]">
                    {probing ? <span className="md-text-variant">探测中...</span> : null}
                    {probe?.status === 'done' ? (
                      <span className="flex flex-wrap items-center gap-1.5">
                        <span
                          className={`rounded-[6px] px-2 py-0.5 font-semibold ${
                            probe.result.healthy ? 'mp-status-success' : 'mp-status-error'
                          }`}
                        >
                          {probe.result.healthy ? '健康' : '异常'}
                        </span>
                        <span className="tabular-nums md-text">
                          延迟 {probe.result.latency_ms} ms
                        </span>
                        {probe.result.message ? (
                          <span className="md-text-variant">{probe.result.message}</span>
                        ) : null}
                      </span>
                    ) : null}
                    {probe?.status === 'error' ? (
                      <span className="mp-status-error inline-block rounded-[6px] px-2 py-0.5 font-semibold">
                        {probe.message}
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
                    className="md-btn-text md-ripple flex-1 rounded-[10px] border border-[var(--md-outline-variant)] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                  >
                    测速探测
                  </button>
                  {enabled ? (
                    <button
                      type="button"
                      data-set-default-policy={policy.value}
                      aria-pressed={isDefault}
                      disabled={isDefault}
                      onClick={() => setDefaultPolicy(policyId, policy.value, policy.label)}
                      className={`${
                        isDefault ? 'md-btn-tonal' : 'md-btn-filled'
                      } md-ripple flex-1 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-60`}
                    >
                      设为默认
                    </button>
                  ) : null}
                </div>
              </div>
            );
          })}
        </div>
      )}

      <CloudDrivesSection />
    </div>
  );
}

function AccountTab() {
  const { state, toast, refreshUser } = useApp();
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
      setProfileError('请输入显示名称');
      return;
    }
    setProfileBusy(true);
    setProfileError('');
    try {
      const updated = await api.auth.updateProfile({ name: nextName, bio: bio.trim() });
      await refreshUser();
      setName(updated.name);
      setBio(updated.bio || '');
      toast(`资料已保存：${updated.name}`);
    } catch (err) {
      setProfileError(formatApiErrorMessage(err));
    } finally {
      setProfileBusy(false);
    }
  };

  const changePassword = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!currentPassword) {
      setPwdError('请输入当前密码');
      return;
    }
    if (newPassword.length < 8) {
      setPwdError('新密码至少需要 8 位');
      return;
    }
    if (newPassword !== confirmPassword) {
      setPwdError('两次输入的新密码不一致');
      return;
    }
    setPwdBusy(true);
    setPwdError('');
    try {
      await api.auth.updateProfile({
        current_password: currentPassword,
        new_password: newPassword,
      });
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      toast('登录密码已更新');
    } catch (err) {
      setPwdError(formatApiErrorMessage(err));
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
        <h2 className="text-[15px] font-semibold md-text">账户资料</h2>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor="set-user-name" className="mb-1 block text-[12px] md-text-variant">
              显示名称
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
              登录邮箱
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
            个人简介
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
          <div className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">{profileError}</div>
        ) : null}
        <button
          type="submit"
          id="save-account-settings-btn"
          disabled={profileBusy}
          className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-50"
        >
          {profileBusy ? '保存中...' : '保存更改'}
        </button>
      </form>

      <form
        onSubmit={(e) => void changePassword(e)}
        className="md-container space-y-4 rounded-[16px] p-5 text-[13px]"
      >
        <h2 className="text-[15px] font-semibold md-text">修改登录密码</h2>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div>
            <label
              htmlFor="set-current-password"
              className="mb-1 block text-[12px] md-text-variant"
            >
              当前密码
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
              新密码（至少 8 位）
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
              确认新密码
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
          <div className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">{pwdError}</div>
        ) : null}
        <button
          type="submit"
          id="change-password-btn"
          disabled={pwdBusy}
          className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-50"
        >
          {pwdBusy ? '更新中...' : '更新密码'}
        </button>
      </form>
    </div>
  );
}

function NotificationsTab() {
  const { state, set, toast } = useApp();
  const [prefs, setPrefs] = useState<Record<string, boolean>>(() => ({ ...state.notifications }));
  const [basePrefs, setBasePrefs] = useState<Record<string, unknown>>({});
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    let active = true;
    void api.auth
      .me()
      .then((me) => {
        if (!active) return;
        const rawPrefs = me.user.preferences ?? {};
        setBasePrefs(rawPrefs);
        const rawNotify = rawPrefs.notifications;
        if (rawNotify && typeof rawNotify === 'object') {
          const rec = rawNotify as Record<string, unknown>;
          setPrefs((prev) => {
            const next = { ...prev };
            for (const key of [
              'uploadDone',
              'taskStatus',
              'membershipExpiry',
              'securityLogin',
            ] as const) {
              if (typeof rec[key] === 'boolean') next[key] = rec[key];
            }
            return next;
          });
        }
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);

  const channels: Array<{ key: keyof typeof state.notifications; label: string }> = [
    { key: 'uploadDone', label: '文件上传完成通知' },
    ...(state.features.offline_enabled
      ? [{ key: 'taskStatus' as const, label: '离线下载完成或失败提醒' }]
      : []),
    ...(state.features.billing_enabled
      ? [{ key: 'membershipExpiry' as const, label: '会员到期前 15 天提醒' }]
      : []),
    { key: 'securityLogin', label: '新设备登录与安全告警' },
  ];

  const savePrefs = async () => {
    setSaving(true);
    setError('');
    try {
      await api.auth.updateProfile({ preferences: { ...basePrefs, notifications: prefs } });
      set('notifications', (prev) => ({ ...prev, ...prefs }));
      toast('通知偏好已保存');
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="md-container space-y-4 rounded-[16px] p-5 text-[13px]">
      <h2 className="text-[15px] font-semibold md-text">通知偏好</h2>
      <div className="space-y-1">
        {channels.map((channel) => (
          <label
            key={channel.key}
            className="flex cursor-pointer items-center justify-between gap-3 py-2"
          >
            <span className="text-[13px] font-medium md-text">{channel.label}</span>
            <input
              type="checkbox"
              className="md-switch"
              data-notify-key={channel.key}
              checked={Boolean(prefs[channel.key])}
              onChange={(e) => {
                const checked = e.target.checked;
                setPrefs((prev) => ({ ...prev, [channel.key]: checked }));
              }}
            />
          </label>
        ))}
      </div>
      {error ? (
        <div className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">{error}</div>
      ) : null}
      <button
        type="button"
        id="save-notify-prefs-btn"
        disabled={saving}
        onClick={() => void savePrefs()}
        className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-50"
      >
        {saving ? '保存中...' : '保存通知偏好'}
      </button>
    </div>
  );
}

function AppearanceTab() {
  const { state, set, toggleTheme } = useApp();
  return (
    <div className="space-y-4">
      <div className="md-container space-y-5 rounded-[16px] p-5 text-[13px]">
        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">界面语言</h2>
          <div className="grid grid-cols-2 gap-2">
            <button
              type="button"
              data-set-locale="zh-CN"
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
          <h2 className="mb-2 text-[15px] font-semibold md-text">明暗模式</h2>
          <div className="grid grid-cols-2 gap-2">
            <button
              type="button"
              data-set-theme="light"
              onClick={() => toggleTheme('light')}
              className={`${
                state.theme === 'light' ? 'md-btn-filled' : 'md-btn-tonal'
              } md-ripple h-10 rounded-[10px] text-[12px] font-semibold`}
            >
              浅色
            </button>
            <button
              type="button"
              data-set-theme="dark"
              onClick={() => toggleTheme('dark')}
              className={`${
                state.theme === 'dark' ? 'md-btn-filled' : 'md-btn-tonal'
              } md-ripple h-10 rounded-[10px] text-[12px] font-semibold`}
            >
              暗色
            </button>
          </div>
        </div>

        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">Material You 主题色</h2>
          <div className="grid grid-cols-3 gap-2">
            {SEEDS.map((seed) => (
              <button
                key={seed.id}
                type="button"
                data-seed-pick={seed.id}
                onClick={() => set('seed', seed.id)}
                className={`md-sheet mp-hairline md-ripple flex items-center gap-2 rounded-[10px] px-3 py-2.5 text-[12px] font-semibold ${
                  state.seed === seed.id ? 'ring-2 ring-[var(--md-primary)]' : ''
                }`}
              >
                <span className="h-3.5 w-3.5 rounded-[4px]" style={{ backgroundColor: seed.hex }} />
                <span className="md-text">{seed.zh}</span>
              </button>
            ))}
          </div>
        </div>

        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">形状</h2>
          <div className="grid grid-cols-3 gap-2">
            {SHAPES.map((shape) => (
              <button
                key={shape.id}
                type="button"
                data-set-shape={shape.id}
                onClick={() => set('shape', shape.id)}
                className={`${
                  state.shape === shape.id ? 'md-btn-filled' : 'md-btn-tonal'
                } md-ripple h-10 rounded-[10px] text-[12px] font-semibold`}
              >
                {shape.label}
              </button>
            ))}
          </div>
        </div>

        <div>
          <h2 className="mb-2 text-[15px] font-semibold md-text">密度</h2>
          <div className="grid grid-cols-2 gap-2">
            {DENSITIES.map((density) => (
              <button
                key={density.id}
                type="button"
                data-set-density={density.id}
                onClick={() => set('density', density.id)}
                className={`${
                  state.density === density.id ? 'md-btn-filled' : 'md-btn-tonal'
                } md-ripple h-10 rounded-[10px] text-[12px] font-semibold`}
              >
                {density.label}
              </button>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}

export default function SettingsPage() {
  const { state } = useApp();
  const animCls = state.animateEntrance ? 'md-stagger' : '';
  const tab = state.settingsTab || 'policies';

  if (tab === 'account') {
    return (
      <div className={`${animCls} md-view-enter max-w-2xl pb-8`}>
        <AccountTab />
      </div>
    );
  }

  if (tab === 'notifications') {
    return (
      <div className={`${animCls} md-view-enter max-w-2xl pb-8`}>
        <NotificationsTab />
      </div>
    );
  }

  if (tab === 'appearance') {
    return (
      <div className={`${animCls} md-view-enter max-w-2xl pb-8`}>
        <AppearanceTab />
      </div>
    );
  }

  return (
    <div className={`${animCls} md-view-enter pb-8`}>
      <StoragePoliciesTab />
    </div>
  );
}
