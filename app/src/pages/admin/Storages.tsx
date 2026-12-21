import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  ArrowLeft,
  ArrowLeftRight,
  Check as Tick,
  Eye,
  EyeOff,
  Globe,
  HardDrive,
  Server,
} from 'lucide-react';
import {
  api,
  ApiError,
  formatApiErrorMessage,
  type AdminGroup,
  type AdminPolicy,
  type StorageDriverDTO,
  type DriverField,
  type PolicyWriteBody,
  type ProbeResultDTO,
} from '../../lib/api';
import { useApp } from '../../lib/store';
import { probeMessage } from '../../lib/i18n/errors';
import { CardGridSkeleton, FormSectionSkeleton } from '../../components/ui/Skeleton';
import Select from '../../components/ui/Select';
import { CopyValue } from '../../components/ui/Common';
import { storageCallback, draftKey, type StorageReturn } from '../../lib/storageCallback';
import { isEnglish } from './adminTheme';
import { admin, when, useResource } from './data';
import StorageList from './StorageList';
import StorageSettingsStep, { ToggleRow } from './StorageSettingsStep';
import { Badge, ErrorBar, Resource } from './ui';
import {
  englishDriver,
  localizePolicyFieldError,
  policyError,
  policyFieldLabel,
  policyLabel,
} from './storageLabels';
import {
  PARALLEL_DEFAULT,
  buildUploadOptionsPayload,
  initialPolicyDraft,
  mapPolicyFieldToTab,
  parseBytesInput,
  parseMimeList,
  serializeDraftForOAuth,
  validatePolicyDraft,
  type PolicyEditorTab,
  type PolicySettingsDraft,
  type UploadOptionsDraft,
} from './storageOptions';
import alibaba from './brands/alibabacloud.svg';
import backblaze from './brands/backblaze.svg';
import box from './brands/box.svg';
import cloudflare from './brands/cloudflare.svg';
import dropbox from './brands/dropbox.svg';
import googleDrive from './brands/google-drive.svg';
import huawei from './brands/huaweicloud.svg';
import onedrive from './brands/onedrive.svg';
import qiniu from './brands/qiniu.svg';
import tencent from './brands/tencentcloud.svg';
import upyun from './brands/upyun.svg';
import yandex from './brands/yandex-disk.svg';
import './storageDrivers.css';

const PolicyBatches = lazy(() => import('./PolicyBatches'));
const load = () => Promise.all([admin.listPolicies(), api.storage.drivers(), admin.listGroups()]);

export default function Storages() {
  const source = useResource(load);
  const { refreshBootstrap } = useApp();
  const [callback, clear] = useState(storageCallback);
  const [editing, edit] = useState<AdminPolicy | null | undefined>(callback ? null : undefined);
  const [batches, showBatches] = useState<AdminPolicy[]>();
  useEffect(() => {
    storageCallback.clear();
  }, []);
  function close() {
    edit(undefined);
    clear(undefined);
  }
  const done = () => {
    source.reload();
    void refreshBootstrap();
  };
  return (
    <Resource source={source} keepPrevious fallback={<CardGridSkeleton variant="storages" />}>
      {([list, drivers, groups]) => (
        <>
          <StorageList
            items={list}
            drivers={drivers}
            visible={!batches && editing === undefined}
            edit={edit}
            migrate={showBatches}
            done={done}
            DriverMark={DriverMark}
          />
          {batches ? (
            <Suspense fallback={<FormSectionSkeleton sections={2} fieldsPerSection={3} />}>
              <PolicyBatches
                policies={batches}
                close={() => {
                  showBatches(undefined);
                  done();
                }}
              />
            </Suspense>
          ) : editing !== undefined ? (
            <PolicyEditor
              drivers={drivers}
              groups={groups}
              policy={editing ?? list.find((p) => p.id === callback?.policyId)}
              callback={callback}
              done={() => {
                close();
                done();
              }}
              close={(probed) => {
                close();
                if (probed) source.reload();
              }}
            />
          ) : null}
        </>
      )}
    </Resource>
  );
}

function ConnectionStatus({ result }: { result: ProbeResultDTO }) {
  const { locale } = useApp().state;
  const en = isEnglish(locale);
  const label = result.healthy
    ? en
      ? 'Connected'
      : '连接正常'
    : en
      ? 'Connection failed'
      : '连接失败';
  return (
    <span className="adm-row adm-feedback" role="status" title={when(result.checked_at, locale)}>
      <Badge tone={result.healthy ? 'success' : 'error'}>
        {label} /{' '}
        {result.latency_ms == null ? (en ? 'No data' : '暂无数据') : result.latency_ms + ' ms'}
      </Badge>
      {!result.healthy && result.message && result.message !== label && (
        <small>
          {en && result.message === '连接超时'
            ? 'Connection timed out.'
            : en && result.message.startsWith('云盘读写测试失败，请检查授权与目录权限')
              ? result.message.replace(
                  '云盘读写测试失败，请检查授权与目录权限',
                  'Read/write test failed. Check authorization and folder permissions.',
                )
              : probeMessage(locale, result.message)}
        </small>
      )}
    </span>
  );
}

function optionLabel(field: DriverField, value: string, en: boolean) {
  if (field.key === 'auth_type') {
    if (value === 'basic') return en ? 'Basic (username and password)' : 'Basic 用户名和密码';
    if (value === 'bearer') return en ? 'Bearer token' : 'Bearer 令牌';
  }
  return value;
}

const top = ['endpoint', 'bucket', 'region', 'secret_ref'] as const;
type Values = Record<string, string | boolean>;
const secret = (f: DriverField) => f.secret || f.type === 'password' || f.key === 'secret_ref';

function validEndpoint(raw: string) {
  try {
    const u = new URL(raw);
    return (
      ['https:', 'http:'].includes(u.protocol) && !u.username && !u.password && !u.search && !u.hash
    );
  } catch {
    return false;
  }
}

function initialValues(d?: StorageDriverDTO, p?: AdminPolicy) {
  const vals: Values = {};
  for (const f of d?.fields ?? []) {
    if (secret(f) || f.key === 'prefix') continue;
    const key = top.find((x) => x === f.key);
    const current = key ? p?.[key] : p?.options?.[f.key];
    vals[f.key] =
      typeof current === 'boolean' || typeof current === 'string'
        ? current
        : (f.default ?? f.options?.[0] ?? '');
  }
  return vals;
}

function findConnectionIssue(
  d: StorageDriverDTO | undefined,
  available: DriverField[],
  fields: Values,
  editing: boolean,
  linked: boolean,
  en: boolean,
): { field?: string; message: string } {
  const urlInvalid = available.find(
    (f) => f.type === 'url' && fields[f.key] && !validEndpoint(String(fields[f.key])),
  );
  if (urlInvalid) {
    return {
      field: urlInvalid.key,
      message: en
        ? 'Enter an HTTP(S) URL without credentials, a query or a fragment.'
        : '请填写不含凭据和查询参数的 HTTP(S) 端点',
    };
  }
  const invalid = available.find(
    (f) => f.required && !(editing && secret(f)) && !String(fields[f.key] ?? '').trim(),
  );
  if (invalid) {
    return {
      field: invalid.key,
      message: en ? `Required: ${invalid.label}` : '请填写' + invalid.label,
    };
  }
  if (
    d?.driver === 'r2' &&
    !String(fields.endpoint ?? '').trim() &&
    !String(fields.account_id ?? '').trim()
  ) {
    return {
      field: 'account_id',
      message: en ? 'Enter an account ID or endpoint.' : '请填写账号 ID 或端点',
    };
  }
  if (
    d?.oauth_supported &&
    !editing &&
    !linked &&
    !fields.access_token &&
    !fields.refresh_token &&
    !fields.secret_ref
  ) {
    return {
      field: available.some((f) => f.key === 'client_id') ? 'client_id' : undefined,
      message: en
        ? 'Authorize via OAuth or provide a token or credential reference.'
        : '请先完成 OAuth 授权或提供令牌或凭据引用',
    };
  }
  return { message: '' };
}

const brandIcons: Record<string, string> = {
  oss: alibaba,
  cos: tencent,
  obs: huawei,
  r2: cloudflare,
  b2: backblaze,
  qiniu,
  upyun,
  onedrive,
  google_drive: googleDrive,
  dropbox,
  box,
  yandex_disk: yandex,
};

function StorageBucket() {
  return (
    <svg width="28" height="28" viewBox="0 0 24 24" fill="var(--rx-green-11)">
      <path d="M2 5.5h20l-2.3 13.2C19.4 20.5 16 22 12 22s-7.4-1.5-7.7-3.3z" />
      <ellipse cx="12" cy="5.5" rx="10" ry="3.7" />
      <ellipse cx="12" cy="5.5" rx="8" ry="2" fill="var(--rx-green-3)" />
      <path
        d="M6.5 10.5a5.5 5.5 0 0 0 11 0"
        stroke="var(--rx-green-3)"
        strokeWidth="1.75"
        strokeLinecap="round"
        fill="none"
      />
    </svg>
  );
}

const driverIcons: Record<string, typeof HardDrive | typeof StorageBucket> = {
  local: HardDrive,
  remote: Server,
  s3: StorageBucket,
};

function DriverMark({ driver }: { driver: string }) {
  const icon = brandIcons[driver];
  const Icon = driverIcons[driver] ?? Globe;
  return (
    <span className="adm-driver-mark" aria-hidden="true">
      {icon ? <img src={icon} alt="" /> : <Icon size={24} strokeWidth={1.75} />}
    </span>
  );
}

function DriverCard({
  driver: d,
  en,
  selected,
  pick,
}: {
  driver: StorageDriverDTO;
  en: boolean;
  selected: boolean;
  pick: () => void;
}) {
  const badges = [
    d.capabilities?.multipart && (en ? 'Multipart' : '分片'),
    d.capabilities?.range && 'Range',
    d.capabilities?.presign && (en ? 'Direct upload' : '直传'),
    d.oauth_supported && 'OAuth',
  ].filter(Boolean);
  return (
    <button
      type="button"
      className="mp-driver"
      aria-pressed={selected}
      title={
        d.driver === 'google_drive' ? (en ? 'Choose Google Drive' : '选择 Google Drive') : undefined
      }
      onClick={pick}
    >
      <span className="adm-driver-heading">
        <DriverMark driver={d.driver} />
        <strong>{d.name}</strong>
        <Tick size={16} aria-hidden="true" />
      </span>
      <small>{!en && d.driver === 's3' ? 'Amazon S3、MinIO、甲骨文 OCI 等' : d.description}</small>
      <span className="mp-row mt-auto">
        {badges.map((label) => (
          <span key={String(label)} className="mp-pill md-container">
            {label}
          </span>
        ))}
      </span>
    </button>
  );
}

function DriverInput({
  field: f,
  en,
  editing,
  current,
  error,
  change,
}: {
  field: DriverField;
  en: boolean;
  editing: boolean;
  current: string | boolean;
  error?: string;
  change: (v: string | boolean) => void;
}) {
  const [visible, reveal] = useState(false);
  const isSecret = secret(f);
  const text = String(current ?? '');
  const required = f.required && !(editing && isSecret);
  const label = f.label + (required ? ' *' : '');
  const errId = 'storage-' + f.key + '-error';
  if (f.type === 'select')
    return (
      <div className={'adm-field' + (error ? ' invalid' : '')} data-field={f.key}>
        <label htmlFor={'storage-' + f.key}>{label}</label>
        <Select
          id={'storage-' + f.key}
          label={f.label}
          value={text}
          options={Object.fromEntries((f.options ?? []).map((k) => [k, optionLabel(f, k, en)]))}
          onChange={change}
        />
        {error && (
          <span id={errId} className="adm-invalid" role="alert">
            {error}
          </span>
        )}
      </div>
    );
  return (
    <div className={'adm-field' + (error ? ' invalid' : '')} data-field={f.key}>
      <label htmlFor={'storage-' + f.key}>{label}</label>
      <div className="storage-input-wrap">
        <input
          id={'storage-' + f.key}
          type={isSecret ? (visible ? 'text' : 'password') : f.type}
          value={text}
          aria-invalid={!!error}
          aria-describedby={error ? errId : undefined}
          placeholder={
            editing && isSecret
              ? en
                ? 'Leave blank to keep the current value'
                : '留空保留原值'
              : f.placeholder
          }
          autoComplete={isSecret ? 'new-password' : 'off'}
          onChange={(e) => change(e.target.value)}
        />
        {isSecret && (
          <button
            type="button"
            className="adm-icon storage-eye-btn"
            aria-label={(en ? (visible ? 'Hide ' : 'Show ') : visible ? '隐藏' : '显示') + f.label}
            aria-pressed={visible}
            onClick={() => reveal(!visible)}
          >
            {visible ? <EyeOff size={16} /> : <Eye size={16} />}
          </button>
        )}
      </div>
      {error ? (
        <span id={errId} className="adm-invalid" role="alert">
          {error}
        </span>
      ) : (
        f.description && <small>{f.description}</small>
      )}
    </div>
  );
}

const TAB_ORDER: readonly PolicyEditorTab[] = [
  'connection',
  'upload',
  'download',
  'media',
  'access',
];

function PolicyEditor({
  drivers,
  groups,
  policy,
  callback,
  done,
  close,
}: {
  drivers: StorageDriverDTO[];
  groups: AdminGroup[];
  policy?: AdminPolicy;
  callback?: StorageReturn;
  done: () => void;
  close: (probed: boolean) => void;
}) {
  const {
    toast,
    state: { locale },
  } = useApp();
  const en = isEnglish(locale);
  const formRef = useRef<HTMLFormElement>(null);
  const pendingFocus = useRef<string | null>(null);
  const [focusTick, setFocusTick] = useState(0);

  const categories = {
    local_node: en ? 'Local and remote nodes' : '本机与从机节点',
    object_storage: en ? 'Object storage' : '对象存储',
    cloud_drive: en ? 'Cloud drives and protocols' : '云盘与协议',
  };

  const tabItems: Array<{ id: PolicyEditorTab; label: string }> = en
    ? [
        { id: 'connection', label: 'Basics & connection' },
        { id: 'upload', label: 'Path & upload' },
        { id: 'download', label: 'Download & CDN' },
        { id: 'media', label: 'Thumbnails & maintenance' },
        { id: 'access', label: 'Status & groups' },
      ]
    : [
        { id: 'connection', label: '基础与连接' },
        { id: 'upload', label: '路径与上传' },
        { id: 'download', label: '下载与外链' },
        { id: 'media', label: '缩略图与维护' },
        { id: 'access', label: '启停与用户组' },
      ];

  const catalog = useMemo(
    () => (en ? drivers.map((x) => englishDriver(x)) : drivers),
    [drivers, en],
  );
  const [driver, setDriver] = useState(callback?.driver ?? policy?.driver ?? '');
  const d = catalog.find((x) => x.driver === driver);
  const [stage, setStage] = useState<'pick' | 'edit'>(() => (d ? 'edit' : 'pick'));
  const [activeTab, setActiveTab] = useState<PolicyEditorTab>('connection');

  const [auth, authorize] = useState(callback);
  const [fieldsByDriver, setFieldsByDriver] = useState<Record<string, Values>>(() => {
    const initialDriver = callback?.driver ?? policy?.driver ?? '';
    const found = drivers.find((x) => x.driver === initialDriver);
    if (!initialDriver || !found) return {};
    return {
      [initialDriver]: {
        ...initialValues(found, policy?.driver === initialDriver ? policy : undefined),
        ...callback?.fields,
      },
    };
  });
  const fields = useMemo(
    () =>
      fieldsByDriver[driver] ?? initialValues(d, policy?.driver === driver ? policy : undefined),
    [fieldsByDriver, driver, d, policy],
  );
  const [draft, setDraft] = useState<PolicySettingsDraft>(() =>
    initialPolicyDraft(policy, callback?.settings),
  );
  const [siteChunkBytes, setSiteChunkBytes] = useState<string>();
  const [siteParallelParts, setSiteParallelParts] = useState<number>(PARALLEL_DEFAULT);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [busy, wait] = useState(false);
  const [error, fail] = useState<unknown>(callback?.error);
  const [result, display] = useState<ProbeResultDTO>();
  const [probed, setProbed] = useState(false);

  const editing = policy?.driver === driver;
  const linked = !!auth?.authorized;
  const available = useMemo(
    () =>
      d?.fields
        .filter((f) => f.key !== 'prefix')
        .map((f) => (auth?.ticket && f.key === 'client_id' ? { ...f, required: false } : f)) ?? [],
    [d, auth?.ticket],
  );
  const driverFieldKeys = useMemo(() => new Set(available.map((f) => f.key)), [available]);
  const nonBoolDriverFields = useMemo(
    () => available.filter((f) => f.type !== 'boolean'),
    [available],
  );
  const boolDriverFields = useMemo(
    () => available.filter((f) => f.type === 'boolean'),
    [available],
  );
  const connectionIssue = findConnectionIssue(d, available, fields, editing, linked, en);

  useEffect(() => {
    let active = true;
    void admin
      .getSettings()
      .then((s) => {
        if (!active) return;
        setSiteChunkBytes(s.default_chunk_bytes);
        if (typeof s.default_parallel_parts === 'number' && s.default_parallel_parts >= 1) {
          setSiteParallelParts(s.default_parallel_parts);
        }
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    const key = pendingFocus.current;
    if (!key || busy) return;
    pendingFocus.current = null;
    const root = formRef.current;
    if (!root) return;
    const directEl = root.querySelector<HTMLElement>(`#storage-${CSS.escape(key)}`);
    const target =
      directEl ??
      root.querySelector<HTMLElement>(
        `[data-field="${CSS.escape(key)}"] :is(input:not([type="hidden"]):not([disabled]), button[role="combobox"]:not([disabled]), textarea:not([disabled]))`,
      );
    if (target) {
      target.scrollIntoView({ block: 'center' });
      target.focus();
    }
  }, [stage, activeTab, focusTick, busy]);

  function scheduleFocus(field?: string) {
    if (!field) return;
    pendingFocus.current = field;
    setFocusTick((n) => n + 1);
  }

  function updateField(key: string, value: string | boolean) {
    setFieldsByDriver((prev) => ({
      ...prev,
      [driver]: { ...(prev[driver] ?? fields), [key]: value },
    }));
    setFieldErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
    display(undefined);
    fail('');
    if (
      ['client_id', 'client_secret', 'tenant_id', 'access_token', 'refresh_token'].includes(key)
    ) {
      authorize(undefined);
    }
  }

  function updateDraft(patch: Partial<PolicySettingsDraft>) {
    setDraft((prev) => ({ ...prev, ...patch }));
    fail('');
  }

  function updateUpload(patch: Partial<UploadOptionsDraft>) {
    setDraft((prev) => ({ ...prev, upload: { ...prev.upload, ...patch } }));
    fail('');
  }

  function clearFieldError(field: string) {
    setFieldErrors((prev) => {
      if (!prev[field]) return prev;
      const next = { ...prev };
      delete next[field];
      return next;
    });
  }

  function errorMessage() {
    if (!error) return '';
    if (typeof error === 'string') {
      if (en && error === callback?.error)
        return 'OAuth authorization failed. Check the client settings and callback URL, then try again.';
      return error;
    }
    if (en) return policyError(locale, error);
    const issues =
      error instanceof ApiError
        ? Object.entries(error.fieldErrors ?? {}).map(
            ([k, v]) => policyFieldLabel(k, locale, available) + '：' + v,
          )
        : [];
    return [formatApiErrorMessage(error), ...issues].join(' / ');
  }

  function pick(x: StorageDriverDTO) {
    if (driver !== x.driver) {
      setDriver(x.driver);
      setFieldsByDriver((prev) =>
        prev[x.driver]
          ? prev
          : {
              ...prev,
              [x.driver]: initialValues(x, policy?.driver === x.driver ? policy : undefined),
            },
      );
      authorize(undefined);
      display(undefined);
      setFieldErrors({});
      fail('');
    }
  }

  function body(): PolicyWriteBody {
    const quota = parseBytesInput(draft.quotaValue, draft.quotaUnit, locale);
    const maxFile = parseBytesInput(draft.maxFileValue, draft.maxFileUnit, locale);
    const options: Record<string, unknown> = {};
    const trimmedRemark = draft.remark.trim();
    const data: PolicyWriteBody = {
      name: draft.name.trim(),
      label: draft.label.trim(),
      remark: trimmedRemark,
      prefix: draft.prefix.trim(),
      enabled: draft.enabled,
      is_default: draft.enabled ? draft.is_default : false,
      quota_total_bytes: quota.bytes ?? policy?.quota_total_bytes ?? '100000000000',
      max_file_size_bytes: maxFile.bytes ?? policy?.max_file_size_bytes ?? '5000000000',
      allowed_mime_types: parseMimeList(draft.mime),
      group_ids: draft.enabled ? draft.group_ids : [],
      driver,
      oauth_ticket: auth?.ticket,
    };
    for (const f of available) {
      const k = f.key;
      const raw = fields[k];
      const v = typeof raw === 'boolean' ? raw : secret(f) ? raw : String(raw ?? '').trim();
      if (secret(f) && !v) continue;
      const key = top.find((a) => a === k);
      if (key) data[key] = String(v ?? '');
      else if (v !== '' && v != null) options[k] = v;
      else if (editing && policy?.options?.[k] !== undefined) options[k] = null;
    }
    Object.assign(
      options,
      buildUploadOptionsPayload(draft.upload, d, editing ? policy?.options : undefined),
    );
    if (trimmedRemark) {
      options.remark = trimmedRemark;
    } else if (editing && policy?.options?.remark !== undefined) {
      options.remark = null;
    }
    if (Object.keys(options).length > 0) data.options = options;
    if (policy && policy.driver !== driver) {
      data.endpoint ??= '';
      data.bucket ??= '';
      data.region ??= '';
    }
    return data;
  }

  async function run(action: () => Promise<void>) {
    if (busy) return;
    wait(true);
    fail('');
    try {
      await action();
    } catch (e) {
      if (e instanceof ApiError && e.fieldErrors && Object.keys(e.fieldErrors).length > 0) {
        const mappedErrors: Record<string, string> = {};
        const byTab = new Map<PolicyEditorTab, string[]>();
        const unmapped: string[] = [];
        for (const [rawKey, rawMsg] of Object.entries(e.fieldErrors)) {
          const msg = localizePolicyFieldError(rawKey, rawMsg, locale);
          const mapped = mapPolicyFieldToTab(rawKey, driverFieldKeys);
          if (mapped) {
            mappedErrors[mapped.field] = msg;
            const bucket = byTab.get(mapped.tab) ?? [];
            bucket.push(mapped.field);
            byTab.set(mapped.tab, bucket);
          } else {
            unmapped.push(en ? msg : policyFieldLabel(rawKey, locale, available) + '：' + msg);
          }
        }
        const firstTab = TAB_ORDER.find((t) => byTab.has(t));
        if (firstTab) {
          setFieldErrors(mappedErrors);
          setActiveTab(firstTab);
          scheduleFocus(byTab.get(firstTab)?.[0]);
          if (unmapped.length > 0) fail(unmapped.join(' / '));
          return;
        }
      }
      fail(e);
    } finally {
      wait(false);
    }
  }

  function connect() {
    if (!d) return;
    const urlInvalid = available.find(
      (f) => f.type === 'url' && fields[f.key] && !validEndpoint(String(fields[f.key])),
    );
    if (urlInvalid) {
      const msg = en ? 'Check the endpoint URL.' : '请先检查端点地址';
      setFieldErrors({ [urlInvalid.key]: msg });
      setActiveTab('connection');
      scheduleFocus(urlInvalid.key);
      return;
    }
    const client_id = String(fields.client_id ?? '').trim();
    if (!client_id) {
      const msg = en ? 'Enter the client ID.' : '请填写 Client ID';
      setFieldErrors({ client_id: msg });
      setActiveTab('connection');
      scheduleFocus('client_id');
      return;
    }
    void run(async () => {
      const safe = Object.fromEntries(
        available.filter((f) => !secret(f)).map((f) => [f.key, fields[f.key]]),
      );
      sessionStorage.setItem(
        draftKey,
        JSON.stringify({
          driver,
          policyId: policy?.id,
          fields: safe,
          settings: serializeDraftForOAuth(draft, d, policy),
        }),
      );
      try {
        const res = await admin.startPolicyOAuth({
          driver,
          client_id,
          client_secret: String(fields.client_secret ?? ''),
          tenant_id: String(fields.tenant_id ?? '') || undefined,
          policy_id: editing ? policy?.id : undefined,
        });
        location.assign(res.authorize_url);
      } catch (e) {
        sessionStorage.removeItem(draftKey);
        throw e;
      }
    });
  }

  function test() {
    display(undefined);
    if (connectionIssue.message) {
      if (connectionIssue.field) {
        setFieldErrors({ [connectionIssue.field]: connectionIssue.message });
        fail('');
      } else {
        fail(connectionIssue.message);
      }
      setActiveTab('connection');
      scheduleFocus(connectionIssue.field);
      return;
    }
    void run(async () => {
      const payload = body();
      payload.name ||= driver;
      payload.label ||= drivers.find((x) => x.driver === driver)?.name || driver;
      display(await admin.testPolicy(payload));
    });
  }

  function save() {
    const allErrors: Record<string, string> = {};
    if (connectionIssue.message) {
      if (connectionIssue.field) allErrors[connectionIssue.field] = connectionIssue.message;
      else fail(connectionIssue.message);
    }
    const draftCheck = validatePolicyDraft(draft, d, locale);
    Object.assign(allErrors, draftCheck.errors);

    const errorKeys = Object.keys(allErrors);
    if (errorKeys.length > 0 || (connectionIssue.message && !connectionIssue.field)) {
      setFieldErrors(allErrors);
      if (errorKeys.length > 0) {
        fail('');
        for (const tab of TAB_ORDER) {
          const match = errorKeys.find(
            (key) => mapPolicyFieldToTab(key, driverFieldKeys)?.tab === tab,
          );
          if (match) {
            setActiveTab(tab);
            scheduleFocus(match);
            break;
          }
        }
      } else {
        setActiveTab('connection');
      }
      return;
    }

    void run(async () => {
      if (policy) await admin.updatePolicy(policy.id, body());
      else await admin.createPolicy(body());
      toast(
        policy
          ? en
            ? 'Storage settings saved'
            : '存储配置已保存'
          : en
            ? 'Storage policy created'
            : '存储策略已创建',
        'success',
      );
      done();
    });
  }

  const tabHasError = useMemo(() => {
    const flags = new Set<PolicyEditorTab>();
    for (const key of Object.keys(fieldErrors)) {
      const mapped = mapPolicyFieldToTab(key, driverFieldKeys);
      if (mapped) flags.add(mapped.tab);
    }
    return flags;
  }, [fieldErrors, driverFieldKeys]);

  if (callback?.policyId && !policy)
    return (
      <div className="adm-box adm-panel">
        <ErrorBar
          message={
            en ? 'The original policy no longer exists.' : '原存储策略已不存在，请返回列表。'
          }
        />
        <div>
          <button type="button" className="adm-secondary" onClick={() => close(false)}>
            {en ? 'Back to list' : '返回列表'}
          </button>
        </div>
      </div>
    );

  // Stage 1 (Add new policy): Pick storage driver
  if (stage === 'pick' || !d) {
    return (
      <section className="adm-box adm-panel adm-wizard">
        <div className="storage-editor-head mp-split">
          <h2>{en ? 'Add storage / Choose driver' : '添加存储 / 选择存储驱动'}</h2>
          <button
            type="button"
            className="adm-secondary storage-btn-compact"
            onClick={() => close(probed)}
            disabled={busy}
          >
            <ArrowLeft size={14} />
            {en ? 'Back to list' : '返回列表'}
          </button>
        </div>
        <div className="mp-stack">
          {Object.entries(categories).map(([k, label]) => (
            <section key={k}>
              <h3 className="mb-3">{label}</h3>
              <div className="mp-grid" data-category={k}>
                {catalog
                  .filter((x) => x.category === k)
                  .map((x) => (
                    <DriverCard
                      key={x.driver}
                      en={en}
                      driver={x}
                      selected={driver === x.driver}
                      pick={() => pick(x)}
                    />
                  ))}
              </div>
            </section>
          ))}
        </div>
        <footer className="mp-hairline-t mp-wizard-footer storage-editor-footer">
          <strong className="mr-auto" aria-live="polite">
            {d?.name ?? ''}
          </strong>
          <button
            type="button"
            className="adm-primary"
            disabled={busy || !d}
            onClick={() => {
              if (!d) return;
              setStage('edit');
              setActiveTab('connection');
              document.querySelector('.adm-scroll')?.scrollTo(0, 0);
            }}
          >
            {en ? 'Configure driver' : '下一步配置'}
          </button>
        </footer>
      </section>
    );
  }

  const badges = [
    d.capabilities?.multipart && (en ? 'Multipart' : '分片'),
    d.capabilities?.range && 'Range',
    d.capabilities?.presign && (en ? 'Direct upload' : '直传'),
    d.oauth_supported && 'OAuth',
  ].filter(Boolean);

  // Stage 2 (Edit existing OR configured new policy): 5-Tab Workspace
  return (
    <section className="adm-box adm-panel adm-wizard">
      <div className="storage-editor-head mp-split">
        <div className="storage-editor-title">
          <DriverMark driver={d.driver} />
          <div className="min-w-0">
            <h2>
              {policy
                ? (en ? 'Edit storage / ' : '编辑存储 / ') +
                  policyLabel(policy.id, policy.label, en)
                : (en ? 'Add storage / ' : '添加存储 / ') + d.name}
            </h2>
            <div className="storage-editor-badges">
              <span className="mp-pill md-container">{d.name}</span>
              {badges.map((b) => (
                <span key={String(b)} className="mp-pill md-container">
                  {b}
                </span>
              ))}
            </div>
          </div>
        </div>
        <div className="adm-row">
          {!policy && (
            <button
              type="button"
              className="adm-secondary storage-btn-compact"
              disabled={busy}
              onClick={() => {
                setStage('pick');
                document.querySelector('.adm-scroll')?.scrollTo(0, 0);
              }}
            >
              <ArrowLeftRight size={14} />
              {en ? 'Change driver' : '更换驱动'}
            </button>
          )}
          <button
            type="button"
            className="adm-secondary storage-btn-compact"
            onClick={() => close(probed)}
            disabled={busy}
          >
            <ArrowLeft size={14} />
            {en ? 'Back to list' : '返回列表'}
          </button>
        </div>
      </div>

      {/* Horizontal 5-Tab Segmented Bar */}
      <div
        className="storage-tabs"
        role="tablist"
        aria-label={en ? 'Policy settings sections' : '存储策略配置分区'}
      >
        {tabItems.map((item) => {
          const selected = activeTab === item.id;
          const hasErr = tabHasError.has(item.id);
          return (
            <button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={selected}
              data-storage-tab={item.id}
              disabled={busy}
              onClick={() => {
                setActiveTab(item.id);
                fail('');
              }}
            >
              <span>{item.label}</span>
              {hasErr && <i className="storage-tab-err" aria-hidden="true" />}
            </button>
          );
        })}
      </div>

      <form
        ref={formRef}
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          if (!busy) save();
        }}
      >
        <fieldset disabled={busy} className="mp-stack">
          {activeTab === 'connection' && (
            <div className="storage-settings">
              <section className="storage-section" aria-labelledby="storage-sec-identity">
                <div className="storage-section-head">
                  <h3 id="storage-sec-identity">{en ? 'Policy identity' : '基本信息'}</h3>
                </div>
                <div className="adm-form storage-form-grid">
                  <div
                    className={'adm-field' + (fieldErrors.name ? ' invalid' : '')}
                    data-field="name"
                  >
                    <label htmlFor="storage-name">
                      {(en ? 'Internal policy name' : '策略内部名称') + ' *'}
                    </label>
                    <input
                      id="storage-name"
                      name="name"
                      value={draft.name}
                      aria-invalid={!!fieldErrors.name}
                      aria-describedby={fieldErrors.name ? 'storage-name-error' : undefined}
                      onChange={(e) => {
                        updateDraft({ name: e.target.value });
                        clearFieldError('name');
                      }}
                    />
                    {fieldErrors.name && (
                      <span id="storage-name-error" className="adm-invalid" role="alert">
                        {fieldErrors.name}
                      </span>
                    )}
                  </div>

                  <div
                    className={'adm-field' + (fieldErrors.label ? ' invalid' : '')}
                    data-field="label"
                  >
                    <label htmlFor="storage-label">
                      {(en ? 'Display name' : '显示名称') + ' *'}
                    </label>
                    <input
                      id="storage-label"
                      name="label"
                      value={draft.label}
                      aria-invalid={!!fieldErrors.label}
                      aria-describedby={fieldErrors.label ? 'storage-label-error' : undefined}
                      onChange={(e) => {
                        updateDraft({ label: e.target.value });
                        clearFieldError('label');
                      }}
                    />
                    {fieldErrors.label && (
                      <span id="storage-label-error" className="adm-invalid" role="alert">
                        {fieldErrors.label}
                      </span>
                    )}
                  </div>

                  <div
                    className={'adm-field wide' + (fieldErrors.remark ? ' invalid' : '')}
                    data-field="remark"
                  >
                    <label htmlFor="storage-remark">{en ? 'Storage remark' : '存储备注'}</label>
                    <input
                      id="storage-remark"
                      name="remark"
                      maxLength={120}
                      value={draft.remark}
                      placeholder={en ? 'e.g. Tokyo acceleration' : '例如：日本加速、美西主节点'}
                      aria-invalid={!!fieldErrors.remark}
                      aria-describedby={fieldErrors.remark ? 'storage-remark-error' : undefined}
                      onChange={(e) => {
                        updateDraft({ remark: e.target.value });
                        clearFieldError('remark');
                      }}
                    />
                    {fieldErrors.remark && (
                      <span id="storage-remark-error" className="adm-invalid" role="alert">
                        {fieldErrors.remark}
                      </span>
                    )}
                  </div>
                </div>
              </section>

              <section
                className="storage-section mp-hairline-t"
                aria-labelledby="storage-sec-connect"
              >
                <div className="storage-section-head mp-split">
                  <h3 id="storage-sec-connect">{en ? 'Driver connection' : '驱动连接'}</h3>
                  {d.setup_guide && <small>{d.setup_guide}</small>}
                </div>

                {d.oci_hint && (
                  <details className="adm-notice mp-status-info">
                    <summary className="cursor-pointer">
                      {en ? 'Oracle Cloud (OCI) setup' : '甲骨文 OCI 配置提示'}
                    </summary>
                    {d.oci_hint}
                  </details>
                )}

                {d.oauth_supported && (
                  <div className="mp-panel storage-oauth-box">
                    <small>{en ? 'OAuth callback URL' : 'OAuth 回调地址'}</small>
                    <CopyValue
                      text={window.location.origin + '/oauth/admin/storage/' + driver + '/callback'}
                    />
                    <div className="adm-row">
                      <button type="button" className="adm-primary" onClick={connect}>
                        {editing || linked
                          ? en
                            ? 'Reauthorize'
                            : '重新授权'
                          : en
                            ? 'Authorize via OAuth'
                            : '前往 OAuth 授权获取令牌'}
                      </button>
                      {linked && (
                        <Badge tone="success">
                          {en ? 'OAuth authorized' : '已完成 OAuth 授权'}
                        </Badge>
                      )}
                    </div>
                  </div>
                )}

                {nonBoolDriverFields.length > 0 && (
                  <div className="adm-form storage-form-grid">
                    {nonBoolDriverFields.map((f) => (
                      <DriverInput
                        key={f.key}
                        field={f}
                        en={en}
                        editing={editing}
                        current={fields[f.key]}
                        error={fieldErrors[f.key]}
                        change={(v) => updateField(f.key, v)}
                      />
                    ))}
                  </div>
                )}

                {boolDriverFields.length > 0 && (
                  <div className="storage-toggle-list">
                    {boolDriverFields.map((f) => (
                      <ToggleRow
                        key={f.key}
                        id={'storage-' + f.key}
                        field={f.key}
                        label={f.label}
                        checked={!!fields[f.key]}
                        onChange={(checked) => updateField(f.key, checked)}
                      />
                    ))}
                  </div>
                )}

                <div className="storage-probe-bar">
                  <button
                    type="button"
                    className="adm-secondary storage-btn-compact"
                    onClick={test}
                    disabled={!!connectionIssue.message || busy}
                  >
                    <Activity size={14} />
                    {en ? 'Test connection' : '测试连接'}
                  </button>
                  {policy && (
                    <button
                      type="button"
                      className="adm-secondary storage-btn-compact"
                      disabled={busy}
                      onClick={() => {
                        display(undefined);
                        void run(async () => {
                          display(await admin.probePolicy(policy.id));
                          setProbed(true);
                        });
                      }}
                    >
                      {en ? 'Test saved settings' : '测试已保存配置'}
                    </button>
                  )}
                  {result && <ConnectionStatus result={result} />}
                </div>
              </section>
            </div>
          )}

          {activeTab !== 'connection' && (
            <StorageSettingsStep
              tab={activeTab}
              driver={d}
              policy={policy}
              groups={groups}
              draft={draft}
              errors={fieldErrors}
              locale={locale}
              siteChunkBytes={siteChunkBytes}
              siteParallelParts={siteParallelParts}
              onChange={updateDraft}
              onUploadChange={updateUpload}
              onResetUpload={() => {
                updateUpload({
                  chunk_size_mib: '',
                  parallel_parts: '',
                  session_ttl_hours: '',
                  upload_mode: '',
                });
                setFieldErrors((prev) => {
                  const next = { ...prev };
                  delete next.chunk_size_mib;
                  delete next.parallel_parts;
                  delete next.session_ttl_hours;
                  delete next.upload_mode;
                  return next;
                });
              }}
              onClearError={clearFieldError}
            />
          )}
        </fieldset>

        {activeTab !== 'connection' && result && (
          <div className="storage-footer-probe">
            <ConnectionStatus result={result} />
          </div>
        )}

        <ErrorBar message={errorMessage()} />

        <footer className="mp-hairline-t mp-wizard-footer storage-editor-footer">
          <button
            type="button"
            className="adm-secondary mr-auto"
            disabled={busy}
            onClick={() => close(probed)}
          >
            {en ? 'Back to list' : '返回列表'}
          </button>
          <button
            type="button"
            className="adm-secondary"
            disabled={busy || !!connectionIssue.message}
            onClick={test}
          >
            <Activity size={15} />
            {en ? 'Test connection' : '测试连接'}
          </button>
          <button type="submit" className="adm-primary" disabled={busy}>
            {busy
              ? en
                ? 'Working…'
                : '处理中…'
              : policy
                ? en
                  ? 'Save settings'
                  : '保存配置'
                : en
                  ? 'Create policy'
                  : '创建策略'}
          </button>
        </footer>
      </form>
    </section>
  );
}
