import {
  Fragment,
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from 'react';
import { Icon } from '../components/ui/Icon';
import {
  ApiError,
  api,
  formatApiErrorMessage,
  type AdminMetricsDTO,
  type AuditEventDTO,
  type JobDTO,
  type PageMeta,
  type PolicyDTO,
  type PolicyWriteBody,
  type ProbeResultDTO,
  type UserDTO,
} from '../lib/api';
import {
  normalizeStorageDrivers,
  storageDriverLabel,
  type StorageDriverMeta,
} from '../lib/connectors';
import { useApp } from '../lib/store';

type AdminRole = 'admin' | 'operator';
type AdminTab = 'users' | 'storage' | 'jobs' | 'monitoring';
type TimeRange = '1h' | '6h' | '24h' | '7d';

interface AdminGroup {
  id: string;
  name: string;
  default_policy_id: string;
  quota_limit_bytes: string;
  trash_retention_days: number;
}

interface QuotaPreviewItem {
  user_id: string;
  email: string;
  name: string;
  old_quota_limit_bytes: string;
  new_quota_limit_bytes: string;
  used_bytes: string;
}

interface QuotaPreview {
  impacted_count: number;
  items: QuotaPreviewItem[];
}
type ProbeState =
  | { status: 'loading' }
  | { status: 'done'; result: ProbeResultDTO }
  | { status: 'error'; message: string };

const ROLE_LABELS: Record<string, string> = {
  admin: '管理员',
  operator: '运维',
  user: '用户',
};

const ROLE_CLASSES: Record<string, string> = {
  admin: 'mp-status-info',
  operator: 'mp-status-warn',
  user: 'mp-hairline md-container md-text-variant',
};

const JOB_STATUS_META: Record<JobDTO['status'], { label: string; cls: string }> = {
  queued: { label: '排队中', cls: 'mp-status-info' },
  running: { label: '进行中', cls: 'mp-status-info' },
  paused: { label: '已暂停', cls: 'mp-status-warn' },
  succeeded: { label: '已完成', cls: 'mp-status-success' },
  failed: { label: '失败', cls: 'mp-status-error' },
  canceled: { label: '已取消', cls: 'mp-hairline md-container md-text-variant' },
};

const LEVEL_META: Record<AuditEventDTO['level'], { label: string; cls: string; icon: string }> = {
  info: { label: '信息', cls: 'mp-status-info', icon: 'activity' },
  warn: { label: '警告', cls: 'mp-status-warn', icon: 'alert-triangle' },
  error: { label: '错误', cls: 'mp-status-error', icon: 'alert-circle' },
};

const RANGE_OPTIONS: Array<{ id: TimeRange; label: string; since: string }> = [
  { id: '1h', label: '最近 1 小时', since: '1h' },
  { id: '6h', label: '最近 6 小时', since: '6h' },
  { id: '24h', label: '最近 24 小时', since: '24h' },
  { id: '7d', label: '最近 7 天', since: '168h' },
];

const CAPABILITY_LABELS: Record<string, string> = {
  multipart: '分片',
  range: 'Range',
  copy: '复制',
  presign: '预签名',
  stream_read: '流式读取',
  delete: '删除',
  probe: '探测',
};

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

function formatLocalTime(iso?: string | null, withSeconds = false): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  const base = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
  return withSeconds ? `${base}:${pad(d.getSeconds())}` : base;
}

function formatUtcTime(iso?: string | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.toISOString().slice(0, 19).replace('T', ' ')} UTC`;
}

function formatMetricNumber(value: number): string {
  if (!Number.isFinite(value)) return '暂无数据';
  return Number.isInteger(value) ? String(value) : value.toFixed(1);
}

function parseQuotaGB(input: string): string | null {
  const trimmed = input.trim();
  if (!trimmed) return null;
  const gb = Number(trimmed);
  if (!Number.isFinite(gb) || gb <= 0) return null;
  return String(Math.round(gb * 1e9));
}

function ConfirmDialog({
  title,
  confirmLabel,
  danger,
  onConfirm,
  children,
}: {
  title: string;
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => Promise<void>;
  children: ReactNode;
}) {
  const { closeModal } = useApp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const handleConfirm = async () => {
    setBusy(true);
    setError('');
    let closed = false;
    try {
      await onConfirm();
      closed = true;
      closeModal();
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">{title}</h2>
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
        <div className="leading-relaxed md-text">{children}</div>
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
            onClick={() => void handleConfirm()}
            className={
              danger
                ? 'md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold text-white disabled:opacity-50'
                : 'md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50'
            }
            style={danger ? { backgroundColor: 'var(--rx-red-9)' } : undefined}
          >
            {busy ? '处理中...' : confirmLabel}
          </button>
        </div>
      </div>
    </>
  );
}

function CreatePolicyDialog({
  drivers,
  onCreated,
}: {
  drivers: StorageDriverMeta[];
  onCreated: () => Promise<void> | void;
}) {
  const { closeModal } = useApp();
  const [driver, setDriver] = useState(() => {
    const preferred = drivers.find((d) => d.driver === 's3');
    return preferred?.driver ?? drivers[0]?.driver ?? 'local';
  });
  const [name, setName] = useState('');
  const [label, setLabel] = useState('');
  const [region, setRegion] = useState('');
  const [endpoint, setEndpoint] = useState('');
  const [bucket, setBucket] = useState('');
  const [prefix, setPrefix] = useState('');
  const [secretRef, setSecretRef] = useState('');
  const [optionsText, setOptionsText] = useState('{}');
  const [isDefault, setIsDefault] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const selectedDriver = drivers.find((d) => d.driver === driver) ?? drivers[0];

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const trimmedName = name.trim();
    const trimmedLabel = label.trim() || trimmedName;
    if (!trimmedName) {
      setError('请输入策略名称');
      return;
    }
    if (!driver) {
      setError('请选择存储驱动');
      return;
    }
    let options: Record<string, unknown> | undefined;
    const rawOptions = optionsText.trim();
    if (rawOptions) {
      try {
        const parsed: unknown = JSON.parse(rawOptions);
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          setError('扩展选项必须是 JSON 对象');
          return;
        }
        const entries = Object.entries(parsed);
        if (entries.length > 0) {
          const record: Record<string, unknown> = {};
          for (const [key, value] of entries) record[key] = value;
          options = record;
        }
      } catch {
        setError('扩展选项不是有效的 JSON');
        return;
      }
    }
    setBusy(true);
    setError('');
    try {
      const body: PolicyWriteBody = {
        name: trimmedName,
        label: trimmedLabel,
        driver,
        region: region.trim(),
        endpoint: endpoint.trim(),
        bucket: bucket.trim(),
        prefix: prefix.trim(),
        secret_ref: secretRef.trim(),
        is_default: isDefault,
      };
      if (options) body.options = options;
      await api.admin.createPolicy(body);
      await onCreated();
      closeModal();
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">新增存储策略</h2>
        <button
          type="button"
          aria-label="关闭"
          disabled={busy}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px] disabled:opacity-50"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <form
        onSubmit={(event) => void submit(event)}
        className="max-h-[78vh] space-y-4 overflow-y-auto px-6 pb-6 pt-2 text-[13px]"
      >
        <div>
          <label
            htmlFor="policy-driver-select"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            存储驱动
          </label>
          <select
            id="policy-driver-select"
            value={driver}
            onChange={(event) => setDriver(event.target.value)}
            className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
          >
            {drivers.map((item) => (
              <option key={item.driver} value={item.driver}>
                {item.label}
              </option>
            ))}
          </select>
          {selectedDriver?.description ? (
            <p className="mt-1.5 text-[12px] leading-relaxed md-text-variant">
              {selectedDriver.description}
            </p>
          ) : null}
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label
              htmlFor="policy-name-input"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              策略名称（唯一标识）
            </label>
            <input
              id="policy-name-input"
              type="text"
              required
              autoFocus
              value={name}
              placeholder="例如 oss-hangzhou"
              onChange={(event) => {
                setName(event.target.value);
                if (error) setError('');
              }}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 font-mono text-[12px]"
            />
          </div>
          <div>
            <label
              htmlFor="policy-label-input"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              显示名称
            </label>
            <input
              id="policy-label-input"
              type="text"
              value={label}
              placeholder="例如 阿里云 OSS 杭州"
              onChange={(event) => setLabel(event.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
          <div>
            <label
              htmlFor="policy-region-input"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              区域 Region
            </label>
            <input
              id="policy-region-input"
              type="text"
              value={region}
              placeholder="例如 oss-cn-hangzhou"
              onChange={(event) => setRegion(event.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
          <div>
            <label
              htmlFor="policy-secret-ref-input"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              凭据引用 Secret Ref
            </label>
            <input
              id="policy-secret-ref-input"
              type="text"
              value={secretRef}
              placeholder="env:MEOWPAN_OSS_CREDENTIALS"
              onChange={(event) => setSecretRef(event.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 font-mono text-[12px]"
            />
          </div>
        </div>

        <div>
          <label
            htmlFor="policy-endpoint-input"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            端点 Endpoint
          </label>
          <input
            id="policy-endpoint-input"
            type="text"
            value={endpoint}
            placeholder="例如 https://oss-cn-hangzhou.aliyuncs.com"
            onChange={(event) => setEndpoint(event.target.value)}
            className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 font-mono text-[12px]"
          />
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label
              htmlFor="policy-bucket-input"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              存储桶 Bucket
            </label>
            <input
              id="policy-bucket-input"
              type="text"
              value={bucket}
              placeholder="meowpan-bucket"
              onChange={(event) => setBucket(event.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
          <div>
            <label
              htmlFor="policy-prefix-input"
              className="mb-1.5 block text-[12px] font-medium md-text-variant"
            >
              路径前缀 Prefix
            </label>
            <input
              id="policy-prefix-input"
              type="text"
              value={prefix}
              placeholder="objects/"
              onChange={(event) => setPrefix(event.target.value)}
              className="md-sheet mp-hairline md-text h-10 w-full rounded-[10px] px-3 font-mono text-[12px]"
            />
          </div>
        </div>

        <div>
          <label
            htmlFor="policy-options-input"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            扩展选项 Options（JSON）
          </label>
          <textarea
            id="policy-options-input"
            rows={3}
            value={optionsText}
            spellCheck={false}
            onChange={(event) => {
              setOptionsText(event.target.value);
              if (error) setError('');
            }}
            className="md-sheet mp-hairline md-text w-full rounded-[12px] p-3 font-mono text-[12px] leading-relaxed"
          />
        </div>

        <label className="md-container flex cursor-pointer items-center justify-between gap-3 rounded-[10px] px-3.5 py-3">
          <span className="text-[13px] font-medium md-text">设为默认存储策略</span>
          <input
            type="checkbox"
            className="md-checkbox"
            checked={isDefault}
            onChange={(event) => setIsDefault(event.target.checked)}
          />
        </label>

        {error ? (
          <div
            role="alert"
            className="mp-status-error flex items-start gap-2 rounded-[10px] px-3 py-2 text-[12px]"
          >
            <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
            <span className="min-w-0 break-words">{error}</span>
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
            type="submit"
            disabled={busy}
            aria-busy={busy}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            {busy ? '创建中...' : '创建策略'}
          </button>
        </div>
      </form>
    </>
  );
}

function QuotaPreviewDialog({
  preview,
  userIds,
  newQuotaBytes,
  onApplied,
}: {
  preview: QuotaPreview;
  userIds: string[];
  newQuotaBytes: string;
  onApplied: () => Promise<void>;
}) {
  const { toast, closeModal } = useApp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const applyQuota = async () => {
    setBusy(true);
    setError('');
    let closed = false;
    try {
      const res = await api.admin.quotaApply({
        user_ids: userIds,
        new_quota_limit_bytes: newQuotaBytes,
      });
      await onApplied();
      const count = res.updated ?? res.impacted_count ?? userIds.length;
      toast(`已更新 ${count} 位用户的配额`);
      closed = true;
      closeModal();
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      if (!closed) setBusy(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <h2 className="text-[15px] font-semibold md-text">配额调整预览</h2>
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
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px]">
          <span className="md-text">
            影响 <span className="font-semibold tabular-nums">{preview.impacted_count}</span> 位用户
          </span>
          <span className="md-text-variant">
            新配额{' '}
            <span className="font-semibold tabular-nums md-text">
              {formatQuotaBytes(Number(newQuotaBytes))}
            </span>
          </span>
        </div>
        <div className="max-h-64 space-y-2 overflow-y-auto">
          {preview.items.map((item) => (
            <div key={item.user_id} className="md-container rounded-[10px] p-3 text-[12px]">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="truncate font-semibold md-text">{item.name}</span>
                <span className="truncate md-text-variant">{item.email}</span>
              </div>
              <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1">
                <span className="md-text-variant">
                  旧配额{' '}
                  <span className="tabular-nums md-text">
                    {formatQuotaBytes(Number(item.old_quota_limit_bytes))}
                  </span>
                </span>
                <span className="md-text-variant">
                  新配额{' '}
                  <span className="tabular-nums font-semibold md-text">
                    {formatQuotaBytes(Number(item.new_quota_limit_bytes))}
                  </span>
                </span>
                <span className="md-text-variant">
                  已用{' '}
                  <span className="tabular-nums md-text">
                    {formatQuotaBytes(Number(item.used_bytes))}
                  </span>
                </span>
              </div>
            </div>
          ))}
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
            disabled={busy}
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void applyQuota()}
            className="md-btn-filled md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            {busy ? '应用中...' : '应用配额'}
          </button>
        </div>
      </div>
    </>
  );
}

function JobStatusPill({ status }: { status: JobDTO['status'] }) {
  const meta = JOB_STATUS_META[status] ?? {
    label: status,
    cls: 'mp-hairline md-container md-text-variant',
  };
  return (
    <span
      className={`inline-flex shrink-0 items-center rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${meta.cls}`}
    >
      {meta.label}
    </span>
  );
}

function UsersTab({
  currentUserId,
  refreshUser,
}: {
  currentUserId: string;
  refreshUser: () => Promise<void>;
}) {
  const { toast, openModal } = useApp();
  const [users, setUsers] = useState<UserDTO[]>([]);
  const [groups, setGroups] = useState<AdminGroup[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [quotaGB, setQuotaGB] = useState('');
  const [quotaError, setQuotaError] = useState('');
  const [previewLoading, setPreviewLoading] = useState(false);

  const loadUsers = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [list, groupList] = await Promise.all([
        api.admin.listUsers(),
        api.admin.listGroups().catch(() => [] as AdminGroup[]),
      ]);
      setUsers(list);
      setGroups(groupList);
      setSelectedIds((prev) => new Set([...prev].filter((id) => list.some((u) => u.id === id))));
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadUsers();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [loadUsers]);

  const toggleUser = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleAll = () => {
    setSelectedIds((prev) => {
      if (users.length > 0 && prev.size === users.length) return new Set();
      return new Set(users.map((u) => u.id));
    });
  };

  const openRoleDialog = (user: UserDTO, nextRole: UserDTO['role']) => {
    if (nextRole === user.role) return;
    openModal(
      <ConfirmDialog
        title="修改用户角色"
        confirmLabel="确认修改"
        onConfirm={async () => {
          const updated = await api.admin.updateUser(user.id, { role: nextRole });
          setUsers((prev) => prev.map((u) => (u.id === updated.id ? updated : u)));
          toast(`已将 ${updated.name} 的角色改为${ROLE_LABELS[updated.role] ?? updated.role}`);
          if (updated.id === currentUserId) await refreshUser();
        }}
      >
        将 {user.name} 的角色从{ROLE_LABELS[user.role] ?? user.role}改为
        {ROLE_LABELS[nextRole] ?? nextRole}？
      </ConfirmDialog>,
    );
  };

  const openStatusDialog = (user: UserDTO) => {
    if (user.status === 'active') {
      openModal(
        <ConfirmDialog
          title="禁用用户"
          confirmLabel="禁用并吊销会话"
          danger
          onConfirm={async () => {
            const updated = await api.admin.updateUser(user.id, { status: 'disabled' });
            setUsers((prev) => prev.map((u) => (u.id === updated.id ? updated : u)));
            toast(`已禁用 ${updated.name} 并吊销其登录会话`);
          }}
        >
          禁用后，{user.name} 的全部登录会话将被立即吊销，且无法再次登录。
        </ConfirmDialog>,
      );
      return;
    }
    openModal(
      <ConfirmDialog
        title="启用用户"
        confirmLabel="启用"
        onConfirm={async () => {
          const updated = await api.admin.updateUser(user.id, { status: 'active' });
          setUsers((prev) => prev.map((u) => (u.id === updated.id ? updated : u)));
          toast(`已启用 ${updated.name}`);
        }}
      >
        恢复 {user.name} 的登录权限？
      </ConfirmDialog>,
    );
  };

  const previewQuota = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setQuotaError('');
    if (selectedIds.size === 0) {
      setQuotaError('请先选择至少一位用户');
      return;
    }
    const bytes = parseQuotaGB(quotaGB);
    if (!bytes) {
      setQuotaError('请输入大于 0 的配额数值');
      return;
    }
    setPreviewLoading(true);
    try {
      const userIds = Array.from(selectedIds);
      const preview = await api.admin.quotaPreview({
        user_ids: userIds,
        new_quota_limit_bytes: bytes,
      });
      openModal(
        <QuotaPreviewDialog
          preview={preview}
          userIds={userIds}
          newQuotaBytes={bytes}
          onApplied={async () => {
            await loadUsers();
            setSelectedIds(new Set());
            setQuotaGB('');
          }}
        />,
      );
    } catch (err) {
      setQuotaError(formatApiErrorMessage(err));
    } finally {
      setPreviewLoading(false);
    }
  };

  const allSelected = users.length > 0 && selectedIds.size === users.length;

  return (
    <div className="space-y-4">
      <form
        onSubmit={(e) => void previewQuota(e)}
        className="md-container space-y-3 rounded-[16px] p-4"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-[15px] font-semibold md-text">批量调整配额</h3>
          <span className="text-[12px] tabular-nums md-text-variant">
            已选 {selectedIds.size} 位用户
          </span>
        </div>
        <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
          <div className="sm:w-56">
            <label htmlFor="admin-quota-gb" className="mb-1 block text-[12px] md-text-variant">
              新配额 (GB)
            </label>
            <input
              id="admin-quota-gb"
              type="number"
              min="0.1"
              step="0.1"
              value={quotaGB}
              onChange={(e) => setQuotaGB(e.target.value)}
              placeholder="例如 100"
              className="md-sheet mp-hairline md-text h-9 w-full rounded-[10px] px-3 text-[13px]"
            />
          </div>
          <button
            type="submit"
            id="admin-quota-preview-btn"
            disabled={previewLoading || selectedIds.size === 0}
            className="md-btn-tonal md-ripple h-9 rounded-[10px] px-4 text-[12px] font-semibold disabled:opacity-50"
          >
            {previewLoading ? '预览中...' : '预览影响'}
          </button>
        </div>
        {quotaError ? (
          <div className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">{quotaError}</div>
        ) : null}
      </form>

      <div className="md-container rounded-[16px] p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-[15px] font-semibold md-text">用户列表</h3>
          <button
            type="button"
            onClick={() => void loadUsers()}
            disabled={loading}
            className="md-btn-tonal md-ripple flex items-center gap-1.5 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
          >
            <Icon name="refresh-cw" className="h-3.5 w-3.5" />
            {loading ? '刷新中...' : '刷新'}
          </button>
        </div>

        {error ? (
          <div className="mp-status-error mb-3 flex flex-wrap items-center justify-between gap-2 rounded-[10px] px-3 py-2 text-[12px]">
            <span>{error}</span>
            <button
              type="button"
              onClick={() => void loadUsers()}
              className="md-btn-text rounded-[8px] px-2 py-1 font-semibold"
            >
              重试
            </button>
          </div>
        ) : null}

        {loading && users.length === 0 ? (
          <div className="py-10 text-center text-[13px] md-text-variant">加载中...</div>
        ) : users.length === 0 ? (
          <div className="py-10 text-center text-[13px] md-text-variant">暂无用户</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[900px] text-left text-[13px]">
              <thead className="mp-hairline-b text-[12px] md-text-variant">
                <tr>
                  <th className="w-10 pb-2.5 font-semibold">
                    <input
                      type="checkbox"
                      className="md-checkbox"
                      aria-label="选择全部用户"
                      checked={allSelected}
                      onChange={toggleAll}
                    />
                  </th>
                  <th className="pb-2.5 font-semibold">用户</th>
                  <th className="pb-2.5 font-semibold">角色</th>
                  <th className="pb-2.5 font-semibold">状态</th>
                  <th className="pb-2.5 font-semibold">配额</th>
                  <th className="pb-2.5 text-right font-semibold">操作</th>
                </tr>
              </thead>
              <tbody>
                {users.map((user) => {
                  const usedBytes = Number(user.quota_used_bytes) || 0;
                  const limitBytes = Number(user.quota_limit_bytes) || 0;
                  const pct = limitBytes > 0 ? Math.min(100, (usedBytes / limitBytes) * 100) : 0;
                  const groupName =
                    user.group_name ||
                    groups.find((g) => g.id === user.group_id)?.name ||
                    user.group_id ||
                    '—';
                  return (
                    <tr key={user.id} className="mp-hairline-b last:border-b-0">
                      <td className="py-3 align-top">
                        <input
                          type="checkbox"
                          className="md-checkbox"
                          aria-label={`选择用户 ${user.name}`}
                          checked={selectedIds.has(user.id)}
                          onChange={() => toggleUser(user.id)}
                        />
                      </td>
                      <td className="py-3 pr-3 align-top">
                        <div
                          className="max-w-[220px] truncate font-semibold md-text"
                          title={user.name}
                        >
                          {user.name}
                        </div>
                        <div
                          className="max-w-[220px] truncate text-[12px] md-text-variant"
                          title={user.email}
                        >
                          {user.email}
                        </div>
                        <div className="mt-0.5 truncate text-[12px] md-text-variant">
                          {groupName}
                        </div>
                      </td>
                      <td className="py-3 pr-3 align-top">
                        <div className="flex flex-col items-start gap-1.5">
                          <span
                            className={`rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${
                              ROLE_CLASSES[user.role] ?? ROLE_CLASSES.user
                            }`}
                          >
                            {ROLE_LABELS[user.role] ?? user.role}
                          </span>
                          <select
                            value={user.role}
                            aria-label={`修改 ${user.name} 的角色`}
                            data-admin-user-role={user.id}
                            onChange={(e) =>
                              openRoleDialog(user, e.target.value as UserDTO['role'])
                            }
                            className="md-sheet mp-hairline md-text h-8 rounded-[8px] px-2 text-[12px]"
                          >
                            <option value="user">用户</option>
                            <option value="operator">运维</option>
                            <option value="admin">管理员</option>
                          </select>
                        </div>
                      </td>
                      <td className="py-3 pr-3 align-top">
                        <span
                          className={`rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${
                            user.status === 'active' ? 'mp-status-success' : 'mp-status-error'
                          }`}
                        >
                          {user.status === 'active' ? '正常' : '已禁用'}
                        </span>
                      </td>
                      <td className="py-3 pr-3 align-top">
                        <div className="tabular-nums text-[12px] md-text">
                          {formatQuotaBytes(usedBytes)} / {formatQuotaBytes(limitBytes)}
                        </div>
                        <div className="md-sheet mt-1 h-1.5 w-28 overflow-hidden rounded-full">
                          <div
                            className="h-full"
                            style={{ width: `${pct}%`, backgroundColor: 'var(--md-primary)' }}
                          />
                        </div>
                      </td>
                      <td className="py-3 text-right align-top">
                        <button
                          type="button"
                          data-admin-user-toggle={user.id}
                          onClick={() => openStatusDialog(user)}
                          className={
                            user.status === 'active'
                              ? 'md-ripple rounded-[8px] px-2.5 py-1 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)]'
                              : 'md-btn-tonal md-ripple rounded-[8px] px-2.5 py-1 text-[12px] font-semibold'
                          }
                        >
                          {user.status === 'active' ? '禁用' : '启用'}
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}

function StorageTab() {
  const { state, toast, openModal, refreshUser } = useApp();
  const [details, setDetails] = useState<PolicyDTO[]>([]);
  const [groups, setGroups] = useState<AdminGroup[]>([]);
  const [drivers, setDrivers] = useState<StorageDriverMeta[]>(() =>
    normalizeStorageDrivers(undefined),
  );
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [actionId, setActionId] = useState<string | null>(null);
  const [probes, setProbes] = useState<Record<string, ProbeState>>({});

  const loadData = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [policiesResult, groupsResult, driversResult] = await Promise.allSettled([
        api.policies.list(),
        api.admin.listGroups(),
        api.storage.listDrivers(),
      ]);
      if (policiesResult.status === 'fulfilled') setDetails(policiesResult.value);
      if (groupsResult.status === 'fulfilled') setGroups(groupsResult.value);
      if (driversResult.status === 'fulfilled') {
        setDrivers(normalizeStorageDrivers(driversResult.value));
      }
      if (policiesResult.status === 'rejected' && groupsResult.status === 'rejected') {
        setError(formatApiErrorMessage(groupsResult.reason));
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  const reloadPolicies = useCallback(async () => {
    await refreshUser();
    await loadData();
  }, [refreshUser, loadData]);

  const togglePolicyEnabled = async (policyId: string, nextEnabled: boolean) => {
    if (!policyId || actionId) return;
    setActionId(policyId);
    try {
      await api.admin.updatePolicy(policyId, { enabled: nextEnabled });
      toast(nextEnabled ? '存储策略已启用' : '存储策略已停用', 'success');
      await reloadPolicies();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  const setDefaultPolicy = async (policyId: string) => {
    if (!policyId || actionId) return;
    setActionId(policyId);
    try {
      await api.admin.updatePolicy(policyId, { is_default: true });
      toast('已设为默认存储策略', 'success');
      await reloadPolicies();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  const confirmDeletePolicy = (policy: { id?: string; label: string; name: string }) => {
    const policyId = policy.id ?? '';
    if (!policyId || policyId === 'pol-local') return;
    openModal(
      <ConfirmDialog
        title="删除存储策略"
        confirmLabel="删除策略"
        danger
        onConfirm={async () => {
          await api.admin.deletePolicy(policyId);
          toast('存储策略已删除', 'success');
          await reloadPolicies();
        }}
      >
        确认删除存储策略「{policy.label || policy.name}
        」？已写入该策略的文件不受影响，但无法再新建写入。
      </ConfirmDialog>,
    );
  };

  const openCreatePolicy = () => {
    openModal(
      <CreatePolicyDialog
        drivers={drivers}
        onCreated={async () => {
          toast('存储策略已创建', 'success');
          await reloadPolicies();
        }}
      />,
    );
  };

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

  return (
    <div className="space-y-4">
      <div className="md-container rounded-[16px] p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <h3 className="text-[15px] font-semibold md-text">存储策略</h3>
            <p className="mt-0.5 text-[12px] md-text-variant">
              支持 {drivers.length} 种存储驱动，可配置对象存储、从机节点、WebDAV 与云端策略
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              id="admin-create-policy-btn"
              onClick={openCreatePolicy}
              className="md-btn-filled md-ripple flex items-center gap-1.5 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold"
            >
              <Icon name="plus" className="h-3.5 w-3.5" />
              新增存储策略
            </button>
            <button
              type="button"
              onClick={() => void loadData()}
              disabled={loading}
              className="md-btn-tonal md-ripple flex items-center gap-1.5 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
            >
              <Icon name="refresh-cw" className="h-3.5 w-3.5" />
              {loading ? '刷新中...' : '刷新'}
            </button>
          </div>
        </div>

        {error ? (
          <div className="mp-status-error mb-3 rounded-[10px] px-3 py-2 text-[12px]">{error}</div>
        ) : null}

        {state.policies.length === 0 ? (
          <div className="py-8 text-center text-[13px] md-text-variant">暂无存储策略</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[1180px] text-left text-[13px]">
              <thead className="mp-hairline-b text-[12px] md-text-variant">
                <tr>
                  <th className="pb-2.5 font-semibold">策略</th>
                  <th className="pb-2.5 font-semibold">驱动</th>
                  <th className="pb-2.5 font-semibold">区域</th>
                  <th className="pb-2.5 font-semibold">端点</th>
                  <th className="pb-2.5 font-semibold">能力</th>
                  <th className="pb-2.5 font-semibold">状态</th>
                  <th className="pb-2.5 font-semibold">用量</th>
                  <th className="pb-2.5 font-semibold">探测</th>
                  <th className="pb-2.5 font-semibold">操作</th>
                </tr>
              </thead>
              <tbody>
                {state.policies.map((policy) => {
                  const policyId = policy.id ?? '';
                  const detail = details.find((d) => d.id === policyId);
                  const enabled = policy.enabled !== false;
                  const isDefault = policyId
                    ? state.defaultPolicyId === policyId
                    : state.defaultPolicy === policy.value;
                  const caps = detail?.capabilities
                    ? Object.entries(detail.capabilities)
                        .filter(([, supported]) => supported)
                        .map(([key]) => CAPABILITY_LABELS[key] ?? key)
                    : [];
                  const probe = policyId ? probes[policyId] : undefined;
                  const probing = probe?.status === 'loading';
                  const usedPct =
                    policy.totalGB > 0
                      ? Math.min(100, Math.max(0, (policy.usedGB / policy.totalGB) * 100))
                      : 0;
                  return (
                    <tr key={policyId || policy.value} className="mp-hairline-b last:border-b-0">
                      <td className="py-3 pr-3 align-top">
                        <div className="font-semibold md-text">{policy.label}</div>
                        <div className="font-mono text-[12px] md-text-variant">{policy.value}</div>
                      </td>
                      <td className="py-3 pr-3 align-top">
                        <span
                          className="mp-status-info inline-block max-w-[150px] truncate rounded-[6px] px-2 py-0.5 text-[12px] font-semibold"
                          title={policy.driver || 'local'}
                        >
                          {storageDriverLabel(policy.driver)}
                        </span>
                      </td>
                      <td className="py-3 pr-3 align-top text-[12px] md-text-variant">
                        {policy.region || '—'}
                      </td>
                      <td className="py-3 pr-3 align-top">
                        <span
                          className="block max-w-[180px] truncate font-mono text-[12px] md-text"
                          title={policy.endpoint}
                        >
                          {policy.endpoint || '—'}
                        </span>
                      </td>
                      <td className="py-3 pr-3 align-top">
                        {caps.length > 0 ? (
                          <div className="flex max-w-[180px] flex-wrap gap-1">
                            {caps.map((cap) => (
                              <span
                                key={cap}
                                className="mp-hairline md-container rounded-[6px] px-2 py-0.5 text-[12px] md-text"
                              >
                                {cap}
                              </span>
                            ))}
                          </div>
                        ) : (
                          <span className="text-[12px] md-text-variant">暂无数据</span>
                        )}
                      </td>
                      <td className="py-3 pr-3 align-top">
                        <div className="flex flex-col items-start gap-1">
                          <span
                            className={`rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${
                              enabled ? 'mp-status-success' : 'mp-status-warn'
                            }`}
                          >
                            {enabled ? '已启用' : '已停用'}
                          </span>
                          {isDefault ? (
                            <span
                              className="rounded-[6px] px-2 py-0.5 text-[12px] font-semibold"
                              style={{
                                backgroundColor: 'var(--md-primary-container)',
                                color: 'var(--md-on-primary-container)',
                              }}
                            >
                              默认
                            </span>
                          ) : null}
                        </div>
                      </td>
                      <td className="py-3 pr-3 align-top">
                        <div className="tabular-nums text-[12px] md-text">
                          {formatQuotaBytes(Math.round(policy.usedGB * 1e9))} /{' '}
                          {formatQuotaBytes(Math.round(policy.totalGB * 1e9))}
                        </div>
                        <div className="md-sheet mt-1 h-1.5 w-24 overflow-hidden rounded-full">
                          <div
                            className="h-full"
                            style={{ width: `${usedPct}%`, backgroundColor: 'var(--md-primary)' }}
                          />
                        </div>
                      </td>
                      <td className="py-3 align-top">
                        <button
                          type="button"
                          data-admin-probe={policyId}
                          disabled={!policyId || probing}
                          onClick={() => void runProbe(policyId)}
                          className="md-btn-tonal md-ripple rounded-[8px] px-2.5 py-1 text-[12px] font-semibold disabled:opacity-50"
                        >
                          {probing ? '探测中...' : '测速探测'}
                        </button>
                        {probe?.status === 'done' ? (
                          <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[12px]">
                            <span
                              className={`rounded-[6px] px-2 py-0.5 font-semibold ${
                                probe.result.healthy ? 'mp-status-success' : 'mp-status-error'
                              }`}
                            >
                              {probe.result.healthy ? '健康' : '异常'}
                            </span>
                            <span className="tabular-nums md-text">
                              {probe.result.latency_ms} ms
                            </span>
                          </div>
                        ) : null}
                        {probe?.status === 'error' ? (
                          <div className="mp-status-error mt-1.5 inline-block max-w-[160px] truncate rounded-[6px] px-2 py-0.5 text-[12px]">
                            {probe.message}
                          </div>
                        ) : null}
                      </td>
                      <td className="py-3 pl-3 align-top">
                        <div className="flex max-w-[190px] flex-wrap items-center gap-1.5">
                          {!isDefault ? (
                            <button
                              type="button"
                              data-admin-default={policyId}
                              disabled={!policyId || !enabled || actionId === policyId}
                              onClick={() => void setDefaultPolicy(policyId)}
                              className="md-btn-tonal md-ripple rounded-[8px] px-2 py-1 text-[12px] font-semibold disabled:opacity-50"
                            >
                              设为默认
                            </button>
                          ) : null}
                          <button
                            type="button"
                            data-admin-toggle={policyId}
                            disabled={!policyId || actionId === policyId}
                            onClick={() => void togglePolicyEnabled(policyId, !enabled)}
                            className="md-btn-text md-ripple rounded-[8px] border border-[var(--md-outline-variant)] px-2 py-1 text-[12px] font-semibold disabled:opacity-50"
                          >
                            {enabled ? '停用' : '启用'}
                          </button>
                          <button
                            type="button"
                            data-admin-delete={policyId}
                            disabled={
                              !policyId || policyId === 'pol-local' || actionId === policyId
                            }
                            title={
                              policyId === 'pol-local' ? '内置本地策略不可删除' : '删除存储策略'
                            }
                            onClick={() =>
                              confirmDeletePolicy({
                                id: policyId,
                                label: policy.label,
                                name: policy.value,
                              })
                            }
                            className="md-ripple rounded-[8px] px-2 py-1 text-[12px] font-semibold text-[var(--rx-red-11)] hover:bg-[var(--rx-red-3)] disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
                          >
                            删除
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="md-container rounded-[16px] p-4">
        <h3 className="mb-3 text-[15px] font-semibold md-text">群组配额</h3>
        {groups.length === 0 ? (
          <div className="py-6 text-center text-[13px] md-text-variant">暂无群组数据</div>
        ) : (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
            {groups.map((group) => {
              const defaultPolicy = state.policies.find((p) => p.id === group.default_policy_id);
              return (
                <div key={group.id} className="md-sheet mp-hairline rounded-[12px] p-4">
                  <div className="truncate text-[13px] font-semibold md-text">{group.name}</div>
                  <div className="mt-0.5 truncate font-mono text-[12px] md-text-variant">
                    {group.id}
                  </div>
                  <div className="mt-2 space-y-1 text-[12px]">
                    <div className="flex items-center justify-between gap-2">
                      <span className="md-text-variant">默认策略</span>
                      <span className="truncate md-text">
                        {defaultPolicy?.label ?? group.default_policy_id}
                      </span>
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="md-text-variant">群组配额</span>
                      <span className="tabular-nums md-text">
                        {formatQuotaBytes(Number(group.quota_limit_bytes))}
                      </span>
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="md-text-variant">回收站保留</span>
                      <span className="tabular-nums md-text">{group.trash_retention_days} 天</span>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

function JobsTab({ readOnly }: { readOnly: boolean }) {
  const { toast } = useApp();
  const [jobs, setJobs] = useState<JobDTO[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [actionId, setActionId] = useState<string | null>(null);

  const loadJobs = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const list = await api.jobs.list(true);
      setJobs(list);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadJobs();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [loadJobs]);

  const retryJob = async (job: JobDTO) => {
    setActionId(job.id);
    try {
      await api.jobs.retry(job.id);
      toast('已重新提交任务');
      await loadJobs();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  const cancelJob = async (job: JobDTO) => {
    setActionId(job.id);
    try {
      await api.jobs.cancel(job.id);
      toast('已取消任务');
      await loadJobs();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  return (
    <div className="md-container rounded-[16px] p-4">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-[15px] font-semibold md-text">全站后台任务</h3>
        <button
          type="button"
          onClick={() => void loadJobs()}
          disabled={loading}
          className="md-btn-tonal md-ripple flex items-center gap-1.5 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
        >
          <Icon name="refresh-cw" className="h-3.5 w-3.5" />
          {loading ? '刷新中...' : '刷新'}
        </button>
      </div>

      {error ? (
        <div className="mp-status-error mb-3 flex flex-wrap items-center justify-between gap-2 rounded-[10px] px-3 py-2 text-[12px]">
          <span>{error}</span>
          <button
            type="button"
            onClick={() => void loadJobs()}
            className="md-btn-text rounded-[8px] px-2 py-1 font-semibold"
          >
            重试
          </button>
        </div>
      ) : null}

      {loading && jobs.length === 0 ? (
        <div className="py-10 text-center text-[13px] md-text-variant">加载中...</div>
      ) : jobs.length === 0 ? (
        <div className="py-10 text-center text-[13px] md-text-variant">暂无后台任务</div>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[980px] text-left text-[13px]">
            <thead className="mp-hairline-b text-[12px] md-text-variant">
              <tr>
                <th className="pb-2.5 font-semibold">任务</th>
                <th className="pb-2.5 font-semibold">用户</th>
                <th className="pb-2.5 font-semibold">状态</th>
                <th className="pb-2.5 font-semibold">阶段与进度</th>
                <th className="pb-2.5 font-semibold">尝试</th>
                <th className="pb-2.5 font-semibold">request_id</th>
                <th className="pb-2.5 font-semibold">更新时间</th>
                {!readOnly ? <th className="pb-2.5 text-right font-semibold">操作</th> : null}
              </tr>
            </thead>
            <tbody>
              {jobs.map((job) => {
                const busy = actionId === job.id;
                const progress = Math.max(0, Math.min(100, job.progress || 0));
                const barColor =
                  job.status === 'failed'
                    ? 'var(--rx-red-9)'
                    : job.status === 'succeeded'
                      ? 'var(--rx-green-9)'
                      : job.status === 'paused'
                        ? 'var(--rx-amber-9)'
                        : job.status === 'canceled'
                          ? 'var(--md-outline)'
                          : 'var(--md-primary)';
                return (
                  <tr key={job.id} className="mp-hairline-b last:border-b-0">
                    <td className="py-3 pr-3 align-top">
                      <div className="font-semibold md-text">{job.kind}</div>
                      <div
                        className="max-w-[160px] truncate font-mono text-[12px] md-text-variant"
                        title={job.id}
                      >
                        {job.id}
                      </div>
                      {job.error_message ? (
                        <div
                          className="mt-1 max-w-[200px] truncate text-[12px] text-[var(--rx-red-11)]"
                          title={job.error_message}
                        >
                          {job.error_code ? `${job.error_code}: ` : ''}
                          {job.error_message}
                        </div>
                      ) : null}
                    </td>
                    <td className="py-3 pr-3 align-top">
                      <span
                        className="block max-w-[120px] truncate font-mono text-[12px] md-text-variant"
                        title={job.user_id}
                      >
                        {job.user_id || '—'}
                      </span>
                    </td>
                    <td className="py-3 pr-3 align-top">
                      <JobStatusPill status={job.status} />
                    </td>
                    <td className="py-3 pr-3 align-top">
                      <div className="text-[12px] md-text">{job.stage || '—'}</div>
                      <div className="md-sheet mt-1 h-1.5 w-24 overflow-hidden rounded-full">
                        <div
                          className="h-full"
                          style={{ width: `${progress}%`, backgroundColor: barColor }}
                        />
                      </div>
                      <div className="mt-0.5 tabular-nums text-[12px] md-text-variant">
                        {progress}%
                      </div>
                    </td>
                    <td className="py-3 pr-3 align-top tabular-nums text-[12px] md-text">
                      {job.attempt}/{job.max_attempts}
                    </td>
                    <td className="py-3 pr-3 align-top">
                      <span
                        className="block max-w-[140px] truncate font-mono text-[12px] md-text-variant"
                        title={job.request_id || ''}
                      >
                        {job.request_id || '—'}
                      </span>
                    </td>
                    <td className="py-3 pr-3 align-top text-[12px] md-text-variant">
                      {formatLocalTime(job.updated_at)}
                    </td>
                    {!readOnly ? (
                      <td className="py-3 text-right align-top">
                        <div className="flex flex-wrap items-center justify-end gap-1.5">
                          {job.status === 'failed' ? (
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() => void retryJob(job)}
                              className="md-btn-filled md-ripple rounded-[8px] px-2.5 py-1 text-[12px] font-semibold disabled:opacity-50"
                            >
                              {busy ? '提交中...' : '重试'}
                            </button>
                          ) : null}
                          {job.status === 'queued' || job.status === 'running' ? (
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() => void cancelJob(job)}
                              className="md-btn-tonal md-ripple rounded-[8px] px-2.5 py-1 text-[12px] font-semibold disabled:opacity-50"
                            >
                              {busy ? '取消中...' : '取消'}
                            </button>
                          ) : null}
                        </div>
                      </td>
                    ) : null}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function MonitoringTab() {
  const [timeRange, setTimeRange] = useState<TimeRange>('1h');
  const [service, setService] = useState('all');
  const [backend, setBackend] = useState('all');
  const [level, setLevel] = useState('all');
  const [requestInput, setRequestInput] = useState('');
  const [appliedRequestId, setAppliedRequestId] = useState('');
  const [metrics, setMetrics] = useState<AdminMetricsDTO | null>(null);
  const [metricsLoading, setMetricsLoading] = useState(true);
  const [metricsError, setMetricsError] = useState('');
  const [events, setEvents] = useState<AuditEventDTO[]>([]);
  const [pageInfo, setPageInfo] = useState<PageMeta | null>(null);
  const [logsLoading, setLogsLoading] = useState(true);
  const [logsLoadingMore, setLogsLoadingMore] = useState(false);
  const [logsError, setLogsError] = useState('');
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const metricsSeq = useRef(0);
  const logsSeq = useRef(0);

  const loadMetrics = useCallback(async () => {
    const seq = ++metricsSeq.current;
    setMetricsLoading(true);
    setMetricsError('');
    try {
      const res = await api.admin.getMetrics();
      if (seq !== metricsSeq.current) return;
      setMetrics(res);
    } catch (err) {
      if (seq !== metricsSeq.current) return;
      setMetricsError(formatApiErrorMessage(err));
    } finally {
      if (seq === metricsSeq.current) setMetricsLoading(false);
    }
  }, []);

  const fetchLogs = useCallback(
    async (cursor?: string) => {
      const seq = ++logsSeq.current;
      const append = Boolean(cursor);
      if (append) setLogsLoadingMore(true);
      else setLogsLoading(true);
      setLogsError('');
      const since = RANGE_OPTIONS.find((r) => r.id === timeRange)?.since ?? '1h';
      const params: {
        since: string;
        service?: string;
        storage_backend?: string;
        level?: string;
        request_id?: string;
        limit: number;
        cursor?: string;
      } = {
        since,
        limit: 50,
      };
      if (service !== 'all') params.service = service;
      if (backend !== 'all') params.storage_backend = backend;
      if (level !== 'all') params.level = level;
      if (appliedRequestId) params.request_id = appliedRequestId;
      if (cursor) params.cursor = cursor;
      try {
        const res = await api.admin.listAuditLogs(params);
        if (seq !== logsSeq.current) return;
        setEvents((prev) => (append ? [...prev, ...res.data] : res.data));
        setPageInfo(res.page);
      } catch (err) {
        if (seq !== logsSeq.current) return;
        if (err instanceof ApiError && err.code === 'CURSOR_EXPIRED' && cursor) {
          delete params.cursor;
          try {
            const res = await api.admin.listAuditLogs(params);
            if (seq !== logsSeq.current) return;
            setEvents(res.data);
            setPageInfo(res.page);
            setLogsError('');
          } catch (retryErr) {
            if (seq !== logsSeq.current) return;
            setLogsError(formatApiErrorMessage(retryErr));
          }
          return;
        }
        setLogsError(formatApiErrorMessage(err));
      } finally {
        if (seq === logsSeq.current) {
          setLogsLoading(false);
          setLogsLoadingMore(false);
        }
      }
    },
    [timeRange, service, backend, level, appliedRequestId],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadMetrics();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [loadMetrics]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void fetchLogs();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [fetchLogs]);

  const refreshAll = () => {
    void loadMetrics();
    void fetchLogs();
  };

  const filterByRequestId = (requestId: string) => {
    setRequestInput(requestId);
    if (appliedRequestId === requestId) void fetchLogs();
    else setAppliedRequestId(requestId);
  };

  const submitRequestFilter = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = requestInput.trim();
    if (next === appliedRequestId) void fetchLogs();
    else setAppliedRequestId(next);
  };

  const clearRequestFilter = () => {
    setRequestInput('');
    if (appliedRequestId) setAppliedRequestId('');
  };

  const kpiCards = [
    {
      label: '请求延迟 P95',
      value: metrics ? `${formatMetricNumber(metrics.latency_p95_ms)} ms` : '暂无数据',
      sub: metrics ? `总请求 ${metrics.total_requests}` : '',
    },
    {
      label: '错误率',
      value: metrics ? `${(metrics.error_rate * 100).toFixed(2)}%` : '暂无数据',
      sub: '',
    },
    {
      label: '队列最老等待时长',
      value:
        metrics && metrics.oldest_queued_wait_seconds !== null
          ? `${formatMetricNumber(metrics.oldest_queued_wait_seconds)} s`
          : '暂无数据',
      sub: '',
    },
    {
      label: '剩余容量',
      value:
        metrics && metrics.free_disk_bytes !== null
          ? formatQuotaBytes(Number(metrics.free_disk_bytes))
          : '暂无数据',
      sub: '',
    },
  ];

  const loadingAny = metricsLoading || logsLoading;

  return (
    <div className="space-y-4">
      <div className="md-container space-y-3 rounded-[16px] p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="mp-chip-strip">
            {RANGE_OPTIONS.map((option) => {
              const active = timeRange === option.id;
              return (
                <button
                  key={option.id}
                  type="button"
                  data-admin-range={option.id}
                  aria-pressed={active}
                  onClick={() => setTimeRange(option.id)}
                  className={`md-chip md-ripple flex h-8 items-center gap-1.5 rounded-lg px-3 text-[12px] font-medium${
                    active ? ' active' : ''
                  }`}
                >
                  {active ? <Icon name="check" className="h-3.5 w-3.5" /> : null}
                  {option.label}
                </button>
              );
            })}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span
              className="text-[12px] md-text-variant"
              title={metrics ? formatUtcTime(metrics.updated_at) : undefined}
            >
              最后更新于 {metrics ? formatLocalTime(metrics.updated_at, true) : '暂无数据'}
            </span>
            <button
              type="button"
              id="admin-monitoring-refresh"
              onClick={refreshAll}
              disabled={loadingAny}
              className="md-btn-tonal md-ripple flex items-center gap-1.5 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
            >
              <Icon name="refresh-cw" className="h-3.5 w-3.5" />
              {loadingAny ? '刷新中...' : '刷新'}
            </button>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
          <div>
            <label
              htmlFor="admin-filter-service"
              className="mb-1 block text-[12px] md-text-variant"
            >
              服务
            </label>
            <select
              id="admin-filter-service"
              value={service}
              onChange={(e) => setService(e.target.value)}
              className="md-sheet mp-hairline md-text h-9 w-full rounded-[10px] px-2.5 text-[13px]"
            >
              <option value="all">全部服务</option>
              <option value="api">api</option>
              <option value="worker">worker</option>
              <option value="drive">drive</option>
              <option value="admin">admin</option>
              <option value="oauth">oauth</option>
            </select>
          </div>
          <div>
            <label
              htmlFor="admin-filter-backend"
              className="mb-1 block text-[12px] md-text-variant"
            >
              存储后端
            </label>
            <select
              id="admin-filter-backend"
              value={backend}
              onChange={(e) => setBackend(e.target.value)}
              className="md-sheet mp-hairline md-text h-9 w-full rounded-[10px] px-2.5 text-[13px]"
            >
              <option value="all">全部存储端</option>
              <option value="local">local</option>
              <option value="s3">s3</option>
              <option value="google_drive">google_drive</option>
            </select>
          </div>
          <div>
            <label htmlFor="admin-filter-level" className="mb-1 block text-[12px] md-text-variant">
              级别
            </label>
            <select
              id="admin-filter-level"
              value={level}
              onChange={(e) => setLevel(e.target.value)}
              className="md-sheet mp-hairline md-text h-9 w-full rounded-[10px] px-2.5 text-[13px]"
            >
              <option value="all">全部级别</option>
              <option value="info">info</option>
              <option value="warn">warn</option>
              <option value="error">error</option>
            </select>
          </div>
        </div>

        <form
          onSubmit={submitRequestFilter}
          className="flex flex-col gap-2 sm:flex-row sm:items-end"
        >
          <div className="min-w-0 flex-1">
            <label
              htmlFor="admin-filter-request-id"
              className="mb-1 block text-[12px] md-text-variant"
            >
              request_id
            </label>
            <input
              id="admin-filter-request-id"
              type="text"
              value={requestInput}
              onChange={(e) => setRequestInput(e.target.value)}
              placeholder="按 request_id 精确查询"
              className="md-sheet mp-hairline md-text h-9 w-full rounded-[10px] px-3 font-mono text-[12px]"
            />
          </div>
          <div className="flex items-center gap-2">
            <button
              type="submit"
              className="md-btn-tonal md-ripple h-9 rounded-[10px] px-4 text-[12px] font-semibold"
            >
              查询
            </button>
            {requestInput || appliedRequestId ? (
              <button
                type="button"
                onClick={clearRequestFilter}
                className="md-btn-text md-ripple h-9 rounded-[10px] px-3 text-[12px] font-semibold"
              >
                清除
              </button>
            ) : null}
          </div>
        </form>
      </div>

      {metricsError ? (
        <div className="mp-status-error flex flex-wrap items-center justify-between gap-2 rounded-[12px] px-3.5 py-2.5 text-[12px]">
          <span>{metricsError}</span>
          <button
            type="button"
            onClick={() => void loadMetrics()}
            className="md-btn-text rounded-[8px] px-2 py-1 font-semibold"
          >
            重试
          </button>
        </div>
      ) : null}

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
        {kpiCards.map((card) => (
          <div key={card.label} className="md-container rounded-[16px] p-4">
            <div className="text-[12px] font-medium md-text-variant">{card.label}</div>
            <div className="mt-1 text-[20px] font-semibold tabular-nums md-text">{card.value}</div>
            {card.sub ? <div className="mt-0.5 text-[12px] md-text-variant">{card.sub}</div> : null}
          </div>
        ))}
      </div>

      <div className="md-container rounded-[16px] p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-[15px] font-semibold md-text">审计事件</h3>
          <span className="text-[12px] md-text-variant">
            {logsLoading && events.length > 0
              ? '更新中...'
              : pageInfo?.total !== undefined
                ? `共 ${pageInfo.total} 项`
                : `已加载 ${events.length} 项`}
          </span>
        </div>

        {logsError ? (
          <div className="mp-status-error mb-3 flex flex-wrap items-center justify-between gap-2 rounded-[10px] px-3 py-2 text-[12px]">
            <span>{logsError}</span>
            <button
              type="button"
              onClick={() => void fetchLogs()}
              className="md-btn-text rounded-[8px] px-2 py-1 font-semibold"
            >
              重试
            </button>
          </div>
        ) : null}

        {logsLoading && events.length === 0 ? (
          <div className="py-10 text-center text-[13px] md-text-variant">加载中...</div>
        ) : events.length === 0 ? (
          <div className="py-10 text-center text-[13px] md-text-variant">没有匹配的审计事件</div>
        ) : (
          <>
            <div className="overflow-x-auto">
              <table className="w-full min-w-[1080px] text-left text-[13px]">
                <thead className="mp-hairline-b text-[12px] md-text-variant">
                  <tr>
                    <th className="pb-2.5 pr-3 font-semibold">时间</th>
                    <th className="pb-2.5 pr-3 font-semibold">级别</th>
                    <th className="pb-2.5 pr-3 font-semibold">服务</th>
                    <th className="pb-2.5 pr-3 font-semibold">动作</th>
                    <th className="pb-2.5 pr-3 font-semibold">操作者</th>
                    <th className="pb-2.5 pr-3 font-semibold">目标</th>
                    <th className="pb-2.5 pr-3 font-semibold">request_id</th>
                    <th className="pb-2.5 pr-3 font-semibold">错误码</th>
                    <th className="pb-2.5 pr-3 font-semibold">耗时</th>
                    <th className="pb-2.5 text-right font-semibold">详情</th>
                  </tr>
                </thead>
                <tbody>
                  {events.map((event) => {
                    const levelMeta = LEVEL_META[event.level] ?? LEVEL_META.info;
                    const expanded = expandedId === event.id;
                    const details = event.details ?? {};
                    const hasDetails = Object.keys(details).length > 0;
                    return (
                      <Fragment key={event.id}>
                        <tr className="mp-hairline-b align-top">
                          <td className="py-3 pr-3">
                            <div className="whitespace-nowrap tabular-nums text-[12px] md-text">
                              {formatLocalTime(event.occurred_at, true)}
                            </div>
                            <div className="whitespace-nowrap text-[12px] md-text-variant">
                              {formatUtcTime(event.occurred_at)}
                            </div>
                          </td>
                          <td className="py-3 pr-3">
                            <span
                              className={`inline-flex items-center gap-1 rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${levelMeta.cls}`}
                            >
                              <Icon name={levelMeta.icon} className="h-3.5 w-3.5" />
                              {levelMeta.label}
                            </span>
                          </td>
                          <td className="py-3 pr-3">
                            <div className="text-[12px] md-text">{event.service || '—'}</div>
                            {event.storage_backend ? (
                              <span className="mp-hairline md-container mt-1 inline-block rounded-[6px] px-2 py-0.5 text-[12px] md-text-variant">
                                {event.storage_backend}
                              </span>
                            ) : null}
                          </td>
                          <td className="py-3 pr-3">
                            <div
                              className="max-w-[180px] truncate font-medium md-text"
                              title={event.action}
                            >
                              {event.action || '—'}
                            </div>
                          </td>
                          <td className="py-3 pr-3">
                            <div className="text-[12px] md-text">{event.actor_role || '—'}</div>
                            <div
                              className="max-w-[120px] truncate font-mono text-[12px] md-text-variant"
                              title={event.actor_id}
                            >
                              {event.actor_id || '—'}
                            </div>
                          </td>
                          <td className="py-3 pr-3">
                            {event.target_type || event.target_id ? (
                              <>
                                <div className="text-[12px] md-text">
                                  {event.target_type || '—'}
                                </div>
                                <div
                                  className="max-w-[120px] truncate font-mono text-[12px] md-text-variant"
                                  title={event.target_id}
                                >
                                  {event.target_id || '—'}
                                </div>
                              </>
                            ) : (
                              <span className="text-[12px] md-text-variant">—</span>
                            )}
                          </td>
                          <td className="py-3 pr-3">
                            {event.request_id ? (
                              <button
                                type="button"
                                onClick={() => filterByRequestId(event.request_id)}
                                title="按 request_id 筛选"
                                className="max-w-[150px] truncate font-mono text-[12px] underline-offset-2 hover:underline"
                                style={{ color: 'var(--md-primary)' }}
                              >
                                {event.request_id}
                              </button>
                            ) : (
                              <span className="text-[12px] md-text-variant">—</span>
                            )}
                          </td>
                          <td className="py-3 pr-3">
                            {event.error_code ? (
                              <span className="mp-status-error inline-block max-w-[140px] truncate rounded-[6px] px-2 py-0.5 font-mono text-[12px]">
                                {event.error_code}
                              </span>
                            ) : (
                              <span className="text-[12px] md-text-variant">—</span>
                            )}
                          </td>
                          <td className="py-3 pr-3 tabular-nums text-[12px] md-text">
                            {event.duration_ms} ms
                          </td>
                          <td className="py-3 text-right">
                            <button
                              type="button"
                              aria-expanded={expanded}
                              onClick={() => setExpandedId(expanded ? null : event.id)}
                              className="md-btn-text md-ripple inline-flex items-center gap-1 rounded-[8px] px-2.5 py-1 text-[12px] font-semibold"
                            >
                              {expanded ? '收起' : '展开'}
                              <Icon
                                name="chevron-down"
                                className={`h-3.5 w-3.5 ${expanded ? 'rotate-180' : ''}`}
                              />
                            </button>
                          </td>
                        </tr>
                        {expanded ? (
                          <tr className="mp-hairline-b">
                            <td colSpan={10} className="pb-3 pt-1">
                              <div className="md-sheet mp-hairline space-y-3 rounded-[12px] p-3 text-[12px]">
                                <dl className="grid grid-cols-2 gap-2 md:grid-cols-3">
                                  <div>
                                    <dt className="md-text-variant">事件 ID</dt>
                                    <dd className="break-all font-mono md-text">{event.id}</dd>
                                  </div>
                                  <div>
                                    <dt className="md-text-variant">request_id</dt>
                                    <dd className="break-all font-mono md-text">
                                      {event.request_id || '—'}
                                    </dd>
                                  </div>
                                  <div>
                                    <dt className="md-text-variant">trace_id</dt>
                                    <dd className="break-all font-mono md-text">
                                      {event.trace_id || '—'}
                                    </dd>
                                  </div>
                                  <div>
                                    <dt className="md-text-variant">操作者</dt>
                                    <dd className="break-all font-mono md-text">
                                      {event.actor_role || '—'} / {event.actor_id || '—'}
                                    </dd>
                                  </div>
                                  <div>
                                    <dt className="md-text-variant">目标</dt>
                                    <dd className="break-all font-mono md-text">
                                      {event.target_type || '—'} / {event.target_id || '—'}
                                    </dd>
                                  </div>
                                  <div>
                                    <dt className="md-text-variant">错误码</dt>
                                    <dd className="break-all font-mono md-text">
                                      {event.error_code || '—'}
                                    </dd>
                                  </div>
                                  <div>
                                    <dt className="md-text-variant">发生时间</dt>
                                    <dd className="break-all font-mono md-text">
                                      {formatUtcTime(event.occurred_at)}
                                    </dd>
                                  </div>
                                  <div>
                                    <dt className="md-text-variant">服务 / 存储端</dt>
                                    <dd className="break-all font-mono md-text">
                                      {event.service || '—'} / {event.storage_backend || '—'}
                                    </dd>
                                  </div>
                                  <div>
                                    <dt className="md-text-variant">耗时</dt>
                                    <dd className="tabular-nums font-mono md-text">
                                      {event.duration_ms} ms
                                    </dd>
                                  </div>
                                </dl>
                                <div>
                                  <div className="mb-1 md-text-variant">脱敏详情</div>
                                  {hasDetails ? (
                                    <pre className="md-container max-h-64 overflow-auto rounded-[8px] p-3 font-mono text-[12px] md-text">
                                      {JSON.stringify(details, null, 2)}
                                    </pre>
                                  ) : (
                                    <div className="md-text-variant">无附加详情</div>
                                  )}
                                </div>
                              </div>
                            </td>
                          </tr>
                        ) : null}
                      </Fragment>
                    );
                  })}
                </tbody>
              </table>
            </div>
            {pageInfo?.has_more && pageInfo.next_cursor ? (
              <div className="mt-3 flex justify-center">
                <button
                  type="button"
                  disabled={logsLoadingMore}
                  onClick={() => void fetchLogs(pageInfo.next_cursor ?? undefined)}
                  className="md-btn-tonal md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
                >
                  {logsLoadingMore ? '加载中...' : '加载更多'}
                </button>
              </div>
            ) : null}
          </>
        )}
      </div>
    </div>
  );
}

function AdminConsole({ role }: { role: AdminRole }) {
  const { state, refreshUser } = useApp();
  const isAdmin = role === 'admin';
  const allowedTabs: AdminTab[] = isAdmin
    ? ['users', 'storage', 'jobs', 'monitoring']
    : ['monitoring', 'jobs'];
  const [tab, setTab] = useState<AdminTab>(isAdmin ? 'users' : 'monitoring');
  const activeTab = allowedTabs.includes(tab) ? tab : allowedTabs[0];

  const tabItems: Array<{ id: AdminTab; label: string; icon: string }> = [
    ...(isAdmin ? [{ id: 'users' as const, label: '用户与群组', icon: 'users' }] : []),
    ...(isAdmin ? [{ id: 'storage' as const, label: '存储与配额', icon: 'database' }] : []),
    { id: 'jobs', label: '后台任务', icon: 'git-branch' },
    { id: 'monitoring', label: isAdmin ? '监控与审计日志' : '监控与日志', icon: 'activity' },
  ];

  return (
    <div className="space-y-4 pb-8">
      <div className="mp-chip-strip">
        {tabItems.map((item) => {
          const active = activeTab === item.id;
          return (
            <button
              key={item.id}
              type="button"
              data-admin-tab={item.id}
              aria-pressed={active}
              onClick={() => setTab(item.id)}
              className={`md-chip md-ripple flex h-9 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-medium leading-none${
                active ? ' active' : ''
              }`}
            >
              <Icon name={item.icon} className="h-3.5 w-3.5" />
              {item.label}
            </button>
          );
        })}
      </div>

      {activeTab === 'users' && isAdmin ? (
        <UsersTab currentUserId={state.user.id ?? ''} refreshUser={refreshUser} />
      ) : null}
      {activeTab === 'storage' && isAdmin ? <StorageTab /> : null}
      {activeTab === 'jobs' ? <JobsTab readOnly={!isAdmin} /> : null}
      {activeTab === 'monitoring' ? <MonitoringTab /> : null}
    </div>
  );
}

export default function AdminPage() {
  const { state, goNav } = useApp();
  const role = state.user.role;
  if (role !== 'admin' && role !== 'operator') {
    return (
      <div className="flex flex-col items-center justify-center py-20 text-center">
        <div className="md-container mb-4 flex h-14 w-14 items-center justify-center rounded-[16px]">
          <Icon name="lock" className="h-6 w-6 md-text-variant" />
        </div>
        <h2 className="text-[20px] font-semibold md-text">无权访问</h2>
        <button
          type="button"
          onClick={() => goNav('files')}
          className="md-btn-tonal md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
        >
          返回上一级
        </button>
      </div>
    );
  }
  return <AdminConsole role={role} />;
}
