import { Fragment, lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { HardDrive, Globe, Server, Eye, EyeOff, Check as Tick } from 'lucide-react';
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
import Spinner from '../../components/ui/Spinner';
import { admin, when, useResource, bytes } from './data';
import StorageList from './StorageList';
import StorageSettingsStep from './StorageSettingsStep';
import Select from '../../components/ui/Select';
import { CopyValue } from '../../components/ui/Common';
import { storageCallback, draftKey, type StorageReturn } from '../../lib/storageCallback';
import { Badge, ErrorBar, Resource } from './ui';
import {
  englishDriver,
  groupName,
  localizePolicyFieldError,
  policyError,
  policyFieldLabel,
  policyLabel,
  policyName,
} from './storageLabels';
import {
  buildUploadOptionsPayload,
  describeEffectiveChunk,
  describeEffectiveParallel,
  describeEffectiveTTL,
  describeEffectiveUploadMode,
  initialPolicyDraft,
  mapPolicyFieldErrorKey,
  parseBytesInput,
  parseMimeList,
  serializeDraftForOAuth,
  supportsDirectUpload,
  supportsMultipart,
  validatePolicyDraft,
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
    <Resource source={source} keepPrevious>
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
            <Suspense fallback={<Spinner />}>
              <PolicyBatches
                policies={batches}
                close={() => {
                  showBatches(undefined);
                  done();
                }}
              />
            </Suspense>
          ) : editing !== undefined ? (
            <Wizard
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
  const en = locale === 'en-US';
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

function reviewValue(field: DriverField, value: string | boolean, en: boolean) {
  if (secret(field)) return en ? 'Provided' : '已填写';
  if (typeof value === 'boolean') return value ? (en ? 'On' : '开启') : en ? 'Off' : '关闭';
  return optionLabel(field, value, en);
}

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

function findStep1Issue(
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
  if (f.type === 'boolean')
    return (
      <label className="adm-check" data-field={f.key}>
        <input
          id={'storage-' + f.key}
          type="checkbox"
          className="md-switch"
          checked={!!current}
          onChange={(e) => change(e.target.checked)}
        />
        {f.label}
      </label>
    );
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
      <div className="flex items-center gap-1">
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
            className="adm-icon"
            aria-label={(en ? (visible ? 'Hide ' : 'Show ') : visible ? '隐藏' : '显示') + f.label}
            aria-pressed={visible}
            onClick={() => reveal(!visible)}
          >
            {visible ? <EyeOff size={17} /> : <Eye size={17} />}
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

function Wizard({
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
  const en = locale === 'en-US';
  const formRef = useRef<HTMLFormElement>(null);
  const pendingFocus = useRef<string | null>(null);
  const [focusTick, setFocusTick] = useState(0);
  const categories = {
    local_node: en ? 'Local and remote nodes' : '本机与从机节点',
    object_storage: en ? 'Object storage' : '对象存储',
    cloud_drive: en ? 'Cloud drives and protocols' : '云盘与协议',
  };
  const steps = en
    ? ['Storage', 'Connect', 'Storage & upload', 'Review']
    : ['选择存储方式', '连接与授权', '存储与上传', '确认配置'];
  const submit = policy ? (en ? 'Save changes' : '确认保存') : en ? 'Create policy' : '确认创建';
  const catalog = useMemo(
    () => (en ? drivers.map((x) => englishDriver(x)) : drivers),
    [drivers, en],
  );
  const [driver, setDriver] = useState(callback?.driver ?? policy?.driver ?? '');
  const d = catalog.find((x) => x.driver === driver);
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
  const step1Issue = findStep1Issue(d, available, fields, editing, linked, en);

  const [{ step, direction }, go] = useState(() => {
    if (!d) return { step: 0, direction: '' };
    if (callback) return { step: 1, direction: '' };
    const initialIssue = findStep1Issue(
      d,
      d.fields.filter((f) => f.key !== 'prefix'),
      fields,
      policy?.driver === d.driver,
      false,
      en,
    );
    if (policy && !initialIssue.message) return { step: 2, direction: '' };
    return { step: 1, direction: '' };
  });

  useEffect(() => {
    let active = true;
    void admin
      .getSettings()
      .then((s) => {
        if (active) setSiteChunkBytes(s.default_chunk_bytes);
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
  }, [step, focusTick, busy]);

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

  function goToStep(n: number) {
    fail('');
    setFieldErrors({});
    go({ step: n, direction: n > step ? 'forward' : 'back' });
    document.querySelector('.adm-scroll')?.scrollTo(0, 0);
  }

  function validateStep1OrFocus(): boolean {
    if (!step1Issue.message) return true;
    if (step1Issue.field) {
      setFieldErrors({ [step1Issue.field]: step1Issue.message });
      fail('');
    } else {
      fail(step1Issue.message);
    }
    if (step !== 1) go({ step: 1, direction: 1 > step ? 'forward' : 'back' });
    scheduleFocus(step1Issue.field);
    return false;
  }

  function validateStep2OrFocus(): boolean {
    const check = validatePolicyDraft(draft, d, locale);
    const keys = Object.keys(check.errors);
    if (!keys.length) return true;
    setFieldErrors(check.errors);
    fail('');
    if (step !== 2) go({ step: 2, direction: 2 > step ? 'forward' : 'back' });
    scheduleFocus(keys[0]);
    return false;
  }

  function jumpToStep(target: number) {
    if (busy || target === step) return;
    if (target === 0) {
      goToStep(0);
      return;
    }
    if (!d) return;
    if (target === 1) {
      goToStep(1);
      return;
    }
    if (!validateStep1OrFocus()) return;
    if (target === 2) {
      goToStep(2);
      return;
    }
    if (!validateStep2OrFocus()) return;
    goToStep(3);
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
    const data: PolicyWriteBody = {
      name: draft.name.trim(),
      label: draft.label.trim(),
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
        const driverKeys = new Set(available.map((f) => f.key));
        const step1Errs: Record<string, string> = {};
        const step2Errs: Record<string, string> = {};
        const unmapped: string[] = [];
        for (const [rawKey, rawMsg] of Object.entries(e.fieldErrors)) {
          const msg = localizePolicyFieldError(rawKey, rawMsg, locale);
          const mapped = mapPolicyFieldErrorKey(rawKey, driverKeys);
          if (mapped?.step === 2) step2Errs[mapped.field] = msg;
          else if (mapped?.step === 1) step1Errs[mapped.field] = msg;
          else unmapped.push(en ? msg : policyFieldLabel(rawKey, locale, available) + '：' + msg);
        }
        const step2Keys = Object.keys(step2Errs);
        const step1Keys = Object.keys(step1Errs);
        if (step2Keys.length > 0) {
          setFieldErrors(step2Errs);
          if (step !== 2) go({ step: 2, direction: 'back' });
          scheduleFocus(step2Keys[0]);
          if (unmapped.length > 0) fail(unmapped.join(' / '));
          return;
        }
        if (step1Keys.length > 0) {
          setFieldErrors(step1Errs);
          if (step !== 1) go({ step: 1, direction: 'back' });
          scheduleFocus(step1Keys[0]);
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
      scheduleFocus(urlInvalid.key);
      return;
    }
    const client_id = String(fields.client_id ?? '').trim();
    if (!client_id) {
      const msg = en ? 'Enter the client ID.' : '请填写 Client ID';
      setFieldErrors({ client_id: msg });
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
    if (!validateStep1OrFocus()) return;
    void run(async () => {
      const payload = body();
      payload.name ||= driver;
      payload.label ||= drivers.find((x) => x.driver === driver)?.name || driver;
      display(await admin.testPolicy(payload));
    });
  }

  function save() {
    if (!validateStep1OrFocus()) return;
    if (!validateStep2OrFocus()) return;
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

  if (callback?.policyId && !policy)
    return (
      <div>
        <ErrorBar
          message={
            en ? 'The original policy no longer exists.' : '原存储策略已不存在，请返回列表。'
          }
        />
        <button className="adm-secondary" onClick={() => close(false)}>
          {en ? 'Back to list' : '返回列表'}
        </button>
      </div>
    );

  const reviewQuotaBytes =
    parseBytesInput(draft.quotaValue, draft.quotaUnit, locale).bytes ??
    policy?.quota_total_bytes ??
    '0';
  const reviewMaxFileBytes =
    parseBytesInput(draft.maxFileValue, draft.maxFileUnit, locale).bytes ??
    policy?.max_file_size_bytes ??
    '0';
  const reviewMime = parseMimeList(draft.mime);
  const canJumpTo = (index: number) => {
    if (busy) return false;
    if (index === 0) return true;
    if (!d) return false;
    if (index === 1) return true;
    return !step1Issue.message || editing;
  };

  return (
    <section className="adm-box adm-panel adm-wizard">
      <div className="mp-split">
        <h2>
          {policy
            ? (en ? 'Edit storage / ' : '编辑存储 / ') + policyLabel(policy.id, policy.label, en)
            : en
              ? 'Add storage'
              : '添加存储'}
        </h2>
        <button type="button" className="adm-link" onClick={() => close(probed)} disabled={busy}>
          {en ? 'Back to list' : '返回列表'}
        </button>
      </div>
      <ol className="mp-steps">
        {steps.map((s, i) => {
          const reachable = canJumpTo(i);
          return (
            <li key={i} aria-current={step === i ? 'step' : undefined} data-done={i < step}>
              <button
                type="button"
                className="adm-step-btn"
                data-step={i}
                disabled={!reachable}
                onClick={() => jumpToStep(i)}
              >
                <b>{i < step ? <Tick size={16} /> : i + 1}</b>
                <span>{s}</span>
              </button>
            </li>
          );
        })}
      </ol>
      <form
        ref={formRef}
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          if (busy) return;
          if (step === 0) {
            if (d) goToStep(1);
            return;
          }
          if (step === 1) {
            if (validateStep1OrFocus()) goToStep(2);
            return;
          }
          if (step === 2) {
            if (validateStep2OrFocus()) goToStep(3);
            return;
          }
          save();
        }}
      >
        <fieldset disabled={busy} className="mp-stack" key={step} data-direction={direction}>
          {step === 0 &&
            Object.entries(categories).map(([k, label]) => (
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
          {step === 1 && d && (
            <>
              <div className="mp-split">
                <h2 className="adm-row">
                  <DriverMark driver={d.driver} />
                  {d.name}
                </h2>
                <small>{d.setup_guide}</small>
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
                <div className="mp-panel">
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
                      <Badge tone="success">{en ? 'OAuth authorized' : '已完成 OAuth 授权'}</Badge>
                    )}
                  </div>
                </div>
              )}
              <div className="adm-form storage-form-grid">
                {available.map((f) => (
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
              <div className="adm-row">
                <button
                  type="button"
                  className="adm-secondary"
                  onClick={test}
                  disabled={!!step1Issue.message}
                >
                  {en ? 'Test connection' : '测试连接'}
                </button>
                {policy && (
                  <button
                    type="button"
                    className="adm-link"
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
                {step1Issue.message && <small>{step1Issue.message}</small>}
                {result && <ConnectionStatus result={result} />}
              </div>
            </>
          )}
          {step === 2 && d && (
            <StorageSettingsStep
              driver={d}
              policy={policy}
              groups={groups}
              draft={draft}
              errors={fieldErrors}
              locale={locale}
              siteChunkBytes={siteChunkBytes}
              DriverMark={DriverMark}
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
          {step === 3 && d && (
            <div className="storage-review">
              <section className="storage-review-group" aria-labelledby="storage-rev-conn">
                <h3 id="storage-rev-conn">{en ? 'Storage & connection' : '存储与连接'}</h3>
                <dl className="adm-detail">
                  <dt>{en ? 'Storage type' : '存储方式'}</dt>
                  <dd>{d.name}</dd>
                  {available.map((f) => {
                    const v = fields[f.key];
                    if (v == null || v === '') return null;
                    return (
                      <Fragment key={f.key}>
                        <dt>{f.label}</dt>
                        <dd>{reviewValue(f, v, en)}</dd>
                      </Fragment>
                    );
                  })}
                  {linked && (
                    <>
                      <dt>{en ? 'Authorization' : '授权状态'}</dt>
                      <dd>{en ? 'OAuth authorized' : '已完成 OAuth 授权'}</dd>
                    </>
                  )}
                </dl>
              </section>

              <section className="storage-review-group" aria-labelledby="storage-rev-policy">
                <h3 id="storage-rev-policy">{en ? 'Policy & limits' : '基础信息与容量'}</h3>
                <dl className="adm-detail">
                  <dt>{en ? 'Policy name' : '策略名称'}</dt>
                  <dd>
                    {policyName(policy?.id, draft.name.trim(), en)} /{' '}
                    {policyLabel(policy?.id, draft.label.trim(), en)}
                  </dd>
                  <dt>{en ? 'Capacity limit' : '容量上限'}</dt>
                  <dd title={reviewQuotaBytes + ' B'}>{bytes(reviewQuotaBytes, locale)}</dd>
                  <dt>{en ? 'Max file size' : '单文件上限'}</dt>
                  <dd title={reviewMaxFileBytes + ' B'}>{bytes(reviewMaxFileBytes, locale)}</dd>
                  <dt>{en ? 'Path prefix' : '路径前缀'}</dt>
                  <dd>{draft.prefix.trim() || '/'}</dd>
                  <dt>{en ? 'MIME types' : 'MIME 类型'}</dt>
                  <dd>{reviewMime.join(', ') || (en ? 'Any' : '不限')}</dd>
                  <dt>{en ? 'Status' : '状态'}</dt>
                  <dd>
                    {draft.enabled ? (en ? 'Enabled' : '启用') : en ? 'Disabled' : '停用'}
                    {draft.enabled && draft.is_default && (en ? ' / Default' : ' / 默认策略')}
                  </dd>
                  <dt>{en ? 'Groups' : '用户组'}</dt>
                  <dd>
                    {groups
                      .filter(
                        (g) =>
                          (draft.enabled && draft.group_ids.includes(g.id)) ||
                          policy?.id === g.default_policy_id,
                      )
                      .map((g) => groupName(g, en))
                      .join(en ? ', ' : '、') || (en ? 'Unassigned' : '未分配')}
                  </dd>
                </dl>
              </section>

              <section className="storage-review-group" aria-labelledby="storage-rev-upload">
                <h3 id="storage-rev-upload">{en ? 'Effective upload settings' : '有效上传设置'}</h3>
                <dl className="adm-detail" data-review-upload>
                  {supportsMultipart(d) && (
                    <>
                      <dt>{en ? 'Chunk size' : '分片大小'}</dt>
                      <dd data-review-field="chunk_size_mib">
                        {describeEffectiveChunk(draft.upload, d, siteChunkBytes, locale)}
                      </dd>
                      <dt>{en ? 'Parallel parts' : '并行分片数'}</dt>
                      <dd data-review-field="parallel_parts">
                        {describeEffectiveParallel(draft.upload, locale)}
                      </dd>
                    </>
                  )}
                  <dt>{en ? 'Upload session TTL' : '会话有效期'}</dt>
                  <dd data-review-field="session_ttl_hours">
                    {describeEffectiveTTL(draft.upload, locale)}
                  </dd>
                  {supportsDirectUpload(d) && (
                    <>
                      <dt>{en ? 'Upload mode' : '上传方式'}</dt>
                      <dd data-review-field="upload_mode">
                        {describeEffectiveUploadMode(draft.upload, locale)}
                      </dd>
                    </>
                  )}
                </dl>
              </section>
            </div>
          )}
        </fieldset>
        <ErrorBar message={errorMessage()} />
        <footer className="mp-hairline-t mp-wizard-footer">
          {step === 0 && (
            <strong className="mr-auto" aria-live="polite">
              {d?.name}
            </strong>
          )}
          {step > 0 && (
            <button
              type="button"
              className="adm-secondary"
              disabled={busy}
              onClick={() => goToStep(step - 1)}
            >
              {en ? 'Back' : '上一步'}
            </button>
          )}
          <button className="adm-primary" disabled={busy || !d}>
            {busy ? (en ? 'Working…' : '处理中…') : step === 3 ? submit : en ? 'Next' : '下一步'}
          </button>
        </footer>
      </form>
    </section>
  );
}
