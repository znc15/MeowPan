import { lazy, Suspense, useEffect, useMemo, useState } from 'react';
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
import { admin, when, useResource, value, bytes } from './data';
import { Field, Input, PagedFields, Size, normalizeBytes } from './forms';
import StorageList from './StorageList';
import Select from '../../components/ui/Select';
import { CopyValue } from '../../components/ui/Common';
import { storageCallback, draftKey, type StorageReturn } from '../../lib/storageCallback';
import { Badge, ErrorBar, Resource } from './ui';
import { englishDriver, groupName, policyLabel, policyName, policyError } from './storageLabels';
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
  change,
}: {
  field: DriverField;
  en: boolean;
  editing: boolean;
  current: string | boolean;
  change: (v: string | boolean) => void;
}) {
  const [visible, reveal] = useState(false);
  const isSecret = secret(f);
  const text = String(current ?? '');
  const required = f.required && !(editing && isSecret);
  const label = f.label + (required ? ' *' : '');
  if (f.type === 'boolean')
    return (
      <label className="adm-check">
        <input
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
      <Field label={label} name={f.key}>
        <Select
          label={f.label}
          value={text}
          options={Object.fromEntries((f.options ?? []).map((k) => [k, optionLabel(f, k, en)]))}
          onChange={change}
        />
      </Field>
    );
  return (
    <div className="adm-field">
      <label htmlFor={'storage-' + f.key}>{label}</label>
      <div className="flex items-center gap-1">
        <input
          id={'storage-' + f.key}
          type={isSecret ? (visible ? 'text' : 'password') : f.type}
          value={text}
          required={required}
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
      {f.description && <small>{f.description}</small>}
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
  const categories = {
    local_node: en ? 'Local and remote nodes' : '本机与从机节点',
    object_storage: en ? 'Object storage' : '对象存储',
    cloud_drive: en ? 'Cloud drives and protocols' : '云盘与协议',
  };
  const steps = en
    ? ['Storage', 'Connect', 'Limits & groups', 'Review']
    : ['选择存储方式', '连接与授权', '容量与用户组', '确认配置'];
  const submit = policy ? (en ? 'Save changes' : '确认保存') : en ? 'Create policy' : '确认创建';
  const catalog = useMemo(
    () => (en ? drivers.map((x) => englishDriver(x)) : drivers),
    [drivers, en],
  );
  const [driver, setDriver] = useState(callback?.driver ?? policy?.driver ?? '');
  const d = catalog.find((x) => x.driver === driver);
  const [{ step, direction }, go] = useState({ step: d ? 1 : 0, direction: '' });
  const [fields, set] = useState<Values>(() => ({
    ...initialValues(d, policy?.driver === driver ? policy : undefined),
    ...callback?.fields,
  }));
  const [settings, configure] = useState<PolicyWriteBody>(
    () =>
      callback?.settings ?? {
        name: policy?.name ?? '',
        label: policy?.label ?? '',
        prefix: policy?.prefix ?? '',
        enabled: policy?.enabled ?? true,
        is_default: policy?.is_default ?? false,
        quota_total_bytes: policy?.quota_total_bytes ?? '100000000000',
        max_file_size_bytes: policy?.max_file_size_bytes ?? '5000000000',
        allowed_mime_types: policy?.allowed_mime_types ?? [],
        group_ids: [],
      },
  );
  const [auth, authorize] = useState(callback);
  const [busy, wait] = useState(false);
  const [error, fail] = useState<unknown>(callback?.error);
  const [result, display] = useState<ProbeResultDTO>();
  const [probed, setProbed] = useState(false);
  const [enabled, enable] = useState(settings.enabled);
  const [primary, makeDefault] = useState(settings.is_default);
  const editing = policy?.driver === driver;
  const available =
    d?.fields
      .filter((f) => f.key !== 'prefix')
      .map((f) => (auth?.ticket && f.key === 'client_id' ? { ...f, required: false } : f)) ?? [];
  const invalid = available.find(
    (f) => f.required && !(editing && secret(f)) && !String(fields[f.key] ?? '').trim(),
  );
  const linked = auth?.authorized;
  const urlInvalid = available.find(
    (f) => f.type === 'url' && fields[f.key] && !validEndpoint(String(fields[f.key])),
  );
  let missing = '';
  if (urlInvalid)
    missing = en
      ? 'Enter an HTTP(S) URL without credentials, a query or a fragment.'
      : '请填写不含凭据和查询参数的 HTTP(S) 端点';
  else if (invalid) missing = en ? `Required: ${invalid.label}` : '请填写' + invalid.label;
  else if (
    driver === 'r2' &&
    !String(fields.endpoint ?? '').trim() &&
    !String(fields.account_id ?? '').trim()
  )
    missing = en ? 'Enter an account ID or endpoint.' : '请填写账号 ID 或端点';
  else if (
    d?.oauth_supported &&
    !editing &&
    !linked &&
    !fields.access_token &&
    !fields.refresh_token &&
    !fields.secret_ref
  )
    missing = en
      ? 'Authorize via OAuth or provide a token or credential reference.'
      : '请先完成 OAuth 授权或提供令牌或凭据引用';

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
            ([k, v]) => (available.find((f) => f.key === k)?.label ?? k) + '：' + v,
          )
        : [];
    return [formatApiErrorMessage(error), ...issues].join(' / ');
  }
  function next(n: number) {
    fail('');
    go({ step: n, direction: n > step ? 'forward' : 'back' });
    document.querySelector('.adm-scroll')?.scrollTo(0, 0);
  }
  function pick(x: StorageDriverDTO) {
    if (driver !== x.driver) {
      setDriver(x.driver);
      set(initialValues(x, policy?.driver === x.driver ? policy : undefined));
      authorize(undefined);
      display(undefined);
      fail('');
    }
  }
  function body(): PolicyWriteBody {
    const options: Record<string, unknown> = {};
    const data: PolicyWriteBody = { ...settings, driver, options, oauth_ticket: auth?.ticket };
    for (const f of available) {
      const k = f.key;
      const raw = fields[k];
      const v = typeof raw === 'boolean' ? raw : secret(f) ? raw : String(raw ?? '').trim();
      if (secret(f) && !v) continue;
      const key = top.find((a) => a === k);
      if (key) data[key] = String(v ?? '');
      else if (v !== '' && v != null) options[k] = v;
      else if (policy?.options?.[k] !== undefined) options[k] = null;
    }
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
      fail(e);
    } finally {
      wait(false);
    }
  }
  function connect() {
    if (!d) return;
    const client_id = String(fields.client_id ?? '').trim();
    if (urlInvalid) return fail(en ? 'Check the endpoint URL.' : '请先检查端点地址');
    if (!client_id) return fail(en ? 'Enter the client ID.' : '请填写 Client ID');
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
          settings,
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
    void run(async () => {
      const draft = body();
      draft.name ||= driver;
      draft.label ||= drivers.find((x) => x.driver === driver)?.name || driver;
      display(await admin.testPolicy(draft));
    });
  }
  function save() {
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
  function readSettings(data: FormData) {
    const errors = normalizeBytes(data, locale);
    if (Object.keys(errors).length) {
      fail(Object.values(errors)[0]);
      return false;
    }
    const name = value(data, 'name'),
      label = value(data, 'label');
    if (!name || !label) {
      fail(en ? 'Enter a policy name and display name.' : '请填写策略名称和显示名称');
      return false;
    }
    const quota = value(data, 'quota_total_bytes'),
      max = value(data, 'max_file_size_bytes');
    if (!quota || !max) {
      fail(en ? 'Enter the capacity and file size limits.' : '请填写容量与单文件上限');
      return false;
    }
    configure({
      name,
      label,
      prefix: value(data, 'prefix'),
      allowed_mime_types: value(data, 'mime')
        .split(/[,，\s]+/)
        .filter(Boolean),
      enabled,
      is_default: primary,
      quota_total_bytes: quota,
      max_file_size_bytes: max,
      group_ids: data.getAll('group').map(String),
    });
    return true;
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
        {steps.map((s, i) => (
          <li key={i} aria-current={step === i ? 'step' : undefined} data-done={i < step}>
            <b>{i < step ? <Tick size={16} /> : i + 1}</b>
            {s}
          </li>
        ))}
      </ol>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (busy) return;
          if (step === 0 && !d) return;
          if (step === 1 && missing) {
            fail(missing);
            return;
          }
          if (step === 2 && !readSettings(new FormData(e.currentTarget))) return;
          if (step === 3) save();
          else next(step + 1);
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
              <div className="adm-form !items-start">
                {available.map((f) => (
                  <DriverInput
                    key={f.key}
                    field={f}
                    en={en}
                    editing={editing}
                    current={fields[f.key]}
                    change={(v) => {
                      set({ ...fields, [f.key]: v });
                      display(undefined);
                      fail('');
                      if (
                        [
                          'client_id',
                          'client_secret',
                          'tenant_id',
                          'access_token',
                          'refresh_token',
                        ].includes(f.key)
                      )
                        authorize(undefined);
                    }}
                  />
                ))}
              </div>
              <div className="adm-row">
                <button type="button" className="adm-secondary" onClick={test} disabled={!!missing}>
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
                {missing && <small>{missing}</small>}
                {result && <ConnectionStatus result={result} />}
              </div>
            </>
          )}
          {step === 2 && (
            <div className="adm-form">
              <Input
                name="name"
                label={en ? 'Internal policy name' : '策略内部名称'}
                required
                defaultValue={settings.name}
              />
              <Input
                name="label"
                label={en ? 'Display name' : '显示名称'}
                required
                defaultValue={settings.label}
              />
              <Size
                name="quota_total_bytes"
                label={en ? 'Capacity limit' : '容量上限'}
                initial={settings.quota_total_bytes}
              />
              <Size
                name="max_file_size_bytes"
                label={en ? 'Max file size' : '单文件上限'}
                initial={settings.max_file_size_bytes}
              />
              <Input
                name="prefix"
                label={en ? 'Path prefix' : '路径前缀'}
                defaultValue={settings.prefix}
              />
              <Input
                name="mime"
                label={en ? 'Allowed MIME types' : '允许的 MIME 类型'}
                placeholder={en ? 'e.g. image/*, text/plain' : '例如 image/*, text/plain'}
                defaultValue={settings.allowed_mime_types?.join(', ')}
              />
              <label className="adm-check">
                <input
                  type="checkbox"
                  className="md-switch"
                  checked={enabled}
                  disabled={policy?.is_default}
                  onChange={(e) => {
                    enable(e.target.checked);
                    if (!e.target.checked) makeDefault(false);
                  }}
                />
                {en ? 'Enable now' : '立即启用'}
              </label>
              <label className="adm-check">
                <input
                  type="checkbox"
                  className="md-switch"
                  disabled={!enabled || policy?.is_default}
                  checked={primary}
                  onChange={(e) => makeDefault(e.target.checked)}
                />
                {en ? 'Set as default' : '设为默认策略'}
              </label>
              <h3 className="wide mp-hairline-t pt-4">
                {en ? 'Use as default for these groups' : '设为以下用户组的默认策略'}
              </h3>
              <div className="adm-row wide">
                <PagedFields>
                  {groups.map((g) => (
                    <label className="adm-check md-container-low rounded-xl p-3" key={g.id}>
                      <input
                        className="md-checkbox"
                        type="checkbox"
                        name="group"
                        value={g.id}
                        defaultChecked={
                          settings.group_ids?.includes(g.id) || policy?.id === g.default_policy_id
                        }
                        disabled={!enabled || policy?.id === g.default_policy_id}
                      />
                      {groupName(g, en)}
                    </label>
                  ))}
                </PagedFields>
              </div>
            </div>
          )}
          {step === 3 && d && (
            <dl className="adm-detail">
              <dt>{en ? 'Storage type' : '存储方式'}</dt>
              <dd>{d.name}</dd>
              {available.map((f) => {
                const v = fields[f.key];
                if (v == null || v === '') return null;
                return (
                  <div className="contents" key={f.key}>
                    <dt>{f.label}</dt>
                    <dd>{reviewValue(f, v, en)}</dd>
                  </div>
                );
              })}
              {linked && (
                <>
                  <dt>{en ? 'Authorization' : '授权状态'}</dt>
                  <dd>{en ? 'OAuth authorized' : '已完成 OAuth 授权'}</dd>
                </>
              )}
              <dt>{en ? 'Policy name' : '策略名称'}</dt>
              <dd>
                {policyName(policy?.id, settings.name ?? '', en)} /{' '}
                {policyLabel(policy?.id, settings.label ?? '', en)}
              </dd>
              <dt>{en ? 'Capacity limit' : '容量上限'}</dt>
              <dd title={settings.quota_total_bytes + ' B'}>
                {bytes(settings.quota_total_bytes, locale)}
              </dd>
              <dt>{en ? 'Max file size' : '单文件上限'}</dt>
              <dd title={settings.max_file_size_bytes + ' B'}>
                {bytes(settings.max_file_size_bytes, locale)}
              </dd>
              <dt>{en ? 'Path prefix' : '路径前缀'}</dt>
              <dd>{settings.prefix || '/'}</dd>
              <dt>{en ? 'MIME types' : 'MIME 类型'}</dt>
              <dd>{settings.allowed_mime_types?.join(', ') || (en ? 'Any' : '不限')}</dd>
              <dt>{en ? 'Status' : '状态'}</dt>
              <dd>
                {enabled ? (en ? 'Enabled' : '启用') : en ? 'Disabled' : '停用'}
                {primary && (en ? ' / Default' : ' / 默认策略')}
              </dd>
              <dt>{en ? 'Groups' : '用户组'}</dt>
              <dd>
                {groups
                  .filter(
                    (g) => settings.group_ids?.includes(g.id) || policy?.id === g.default_policy_id,
                  )
                  .map((g) => groupName(g, en))
                  .join(en ? ', ' : '、') || (en ? 'Unassigned' : '未分配')}
              </dd>
            </dl>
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
              onClick={(e) => {
                if (step === 2 && e.currentTarget.form) {
                  const form = e.currentTarget.form;
                  const data = new FormData(form);
                  if (!readSettings(data))
                    configure((prev) => ({
                      ...prev,
                      name: value(data, 'name'),
                      label: value(data, 'label'),
                      prefix: value(data, 'prefix'),
                      allowed_mime_types: value(data, 'mime')
                        .split(/[,，\s]+/)
                        .filter(Boolean),
                      group_ids: data.getAll('group').map(String),
                      enabled,
                      is_default: primary,
                    }));
                }
                next(step - 1);
              }}
            >
              {en ? 'Back' : '上一步'}
            </button>
          )}
          <button className="adm-primary" disabled={busy || !d || (step === 1 && !!missing)}>
            {busy ? (en ? 'Working…' : '处理中…') : step === 3 ? submit : en ? 'Next' : '下一步'}
          </button>
        </footer>
      </form>
    </section>
  );
}
