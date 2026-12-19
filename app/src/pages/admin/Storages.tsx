import { useEffect, useState, type ReactNode } from 'react';
import {
  HardDrive,
  Plus,
  Globe,
  Server,
  Eye,
  EyeOff,
  Check as Tick,
  FolderSync,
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
import { admin, when, useResource, value, useAction } from './data';
import { Field, Input, PagedFields, Size, normalizeBytes } from './forms';
import Pagination, { usePagination } from '../../components/ui/Pagination';
import Select from '../../components/ui/Select';
import { CopyValue } from '../../components/ui/Common';
import { bytes } from './data';
import { storageCallback, draftKey, type StorageReturn } from '../../lib/storageCallback';
import { Action, Badge, Empty, ErrorBar, Meter, Resource } from './ui';
import PolicyBatches from './PolicyBatches';
import alibaba from './brands/alibabacloud.svg';
import backblaze from './brands/backblaze.svg';
import box from './brands/box.svg';
import cloudflare from './brands/cloudflare.svg';
import dropbox from './brands/dropbox.svg';
import googleDrive from './brands/google-drive.svg';
import huawei from './brands/huaweicloud.svg';
import minio from './brands/minio.svg';
import onedrive from './brands/onedrive.svg';
import qiniu from './brands/qiniu.svg';
import tencent from './brands/tencentcloud.svg';
import upyun from './brands/upyun.svg';
import yandex from './brands/yandex-disk.svg';
import './storageDrivers.css';

const load = () => Promise.all([admin.listPolicies(), api.storage.drivers(), admin.listGroups()]);
export default function Storages() {
  const source = useResource(load);
  const { refreshBootstrap } = useApp();
  const [callback, clear] = useState(storageCallback);
  const [editing, edit] = useState<AdminPolicy | null | undefined>(callback ? null : undefined);
  const [batches, showBatches] = useState(false);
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
      {([list, drivers, groups]) =>
        batches ? (
          <PolicyBatches
            policies={list}
            close={() => {
              showBatches(false);
              done();
            }}
          />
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
            close={close}
          />
        ) : (
          <>
            <div className="adm-actions">
              <button className="adm-primary" onClick={() => edit(null)}>
                <Plus size={17} />
                添加存储
              </button>
              <button className="adm-secondary" onClick={() => showBatches(true)}>
                <FolderSync size={17} />
                迁移与导入
              </button>
            </div>
            <PolicyGrid items={list}>
              {(p) => (
                <article key={p.id} className="adm-panel adm-box">
                  <div className="adm-row">
                    <DriverMark driver={p.driver} />
                    <h2>{p.label}</h2>
                    {p.is_default && <Badge>默认</Badge>}
                    <Badge tone={p.enabled ? 'success' : 'warn'}>
                      {p.enabled ? '已启用' : '已停用'}
                    </Badge>
                  </div>
                  <small>
                    {p.name} / {drivers.find((d) => d.driver === p.driver)?.name || p.driver} /{' '}
                    {p.file_count} 个文件
                  </small>
                  <Meter used={p.quota_used_bytes} total={p.quota_total_bytes} />
                  <Probe id={p.id} />
                  <div className="adm-row mp-hairline-t pt-2">
                    <button className="adm-link" onClick={() => edit(p)}>
                      编辑配置
                    </button>
                    {!p.is_default && (
                      <>
                        <Action
                          label={p.enabled ? '禁用' : '启用'}
                          confirm={
                            p.enabled
                              ? '禁用「' + p.label + '」后将停止向该策略上传文件。'
                              : undefined
                          }
                          action={() => admin.updatePolicy(p.id, { enabled: !p.enabled })}
                          done={done}
                          message="已更新策略状态"
                        />
                        {p.enabled && (
                          <Action
                            label="设为默认"
                            confirm={
                              '切换到「' + p.label + '」？跟随原默认策略的内置用户组也将更新。'
                            }
                            action={() => admin.updatePolicy(p.id, { is_default: true })}
                            done={done}
                            message="默认存储已更新"
                          />
                        )}
                        <Action
                          label="删除"
                          confirm={'删除存储策略「' + p.label + '」？'}
                          action={() => admin.deletePolicy(p.id)}
                          done={done}
                          message="已删除存储策略"
                        />
                      </>
                    )}
                  </div>
                </article>
              )}
            </PolicyGrid>
            {!list.length && <Empty />}
          </>
        )
      }
    </Resource>
  );
}
function PolicyGrid({
  items,
  children,
}: {
  items: AdminPolicy[];
  children: (item: AdminPolicy) => ReactNode;
}) {
  const list = usePagination(items);
  return (
    <>
      <div className="adm-grid">{list.items.map(children)}</div>
      <Pagination page={list.page} pages={list.pages} total={list.total} onChange={list.setPage} />
    </>
  );
}
function ConnectionStatus({ result }: { result: ProbeResultDTO }) {
  const label = result.healthy ? '连接正常' : '连接失败';
  return (
    <span className="adm-row adm-feedback" role="status" title={when(result.checked_at)}>
      <Badge tone={result.healthy ? 'success' : 'error'}>
        {label} / {result.latency_ms == null ? '暂无数据' : result.latency_ms + ' ms'}
      </Badge>
      {result.message && result.message !== label && <small>{result.message}</small>}
    </span>
  );
}

function Probe({ id }: { id: string }) {
  const [result, setResult] = useState<ProbeResultDTO>();
  const { busy, error, run } = useAction();
  const test = () =>
    void run(async () => {
      setResult(await admin.probePolicy(id));
    }, '');
  return (
    <div className="adm-row">
      <button className="adm-secondary" onClick={test} disabled={busy}>
        {busy ? '正在测试…' : '连接测试'}
      </button>
      {!busy && !error && result && <ConnectionStatus result={result} />}
      <ErrorBar message={error} retry={test} />
    </div>
  );
}

const categories = {
  local_node: '本机与从机节点',
  object_storage: '对象存储',
  cloud_drive: '云盘与协议',
};
const steps = ['选择存储方式', '连接与授权', '容量与用户组', '确认配置'];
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

function DriverMark({ driver }: { driver: string }) {
  if (driver === 's3') {
    return (
      <span className="adm-driver-platforms" aria-hidden="true">
        <span>S3</span>
        <img src={minio} alt="" />
        <span>OCI</span>
      </span>
    );
  }
  const icon = brandIcons[driver];
  const Icon = driver === 'local' ? HardDrive : driver === 'remote' ? Server : Globe;
  return (
    <span className="adm-driver-mark" aria-hidden="true">
      {icon ? <img src={icon} alt="" /> : <Icon size={24} strokeWidth={1.75} />}
    </span>
  );
}

function DriverCard({
  driver: d,
  selected,
  pick,
}: {
  driver: StorageDriverDTO;
  selected: boolean;
  pick: () => void;
}) {
  const badges = [
    d.capabilities?.multipart && '分片',
    d.capabilities?.range && 'Range',
    d.capabilities?.presign && '直传',
    d.oauth_supported && 'OAuth',
  ].filter(Boolean);
  return (
    <button
      type="button"
      className="mp-driver"
      aria-pressed={selected}
      title={d.driver === 'google_drive' ? '选择 Google Drive' : undefined}
      onClick={pick}
    >
      <span className="adm-driver-heading">
        <DriverMark driver={d.driver} />
        <strong>{d.name}</strong>
        <Tick size={16} aria-hidden="true" />
      </span>
      <small>{d.driver === 's3' ? 'Amazon S3、MinIO、甲骨文 OCI 等' : d.description}</small>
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
  editing,
  current,
  change,
}: {
  field: DriverField;
  editing: boolean;
  current: string | boolean;
  change: (v: string | boolean) => void;
}) {
  const [visible, reveal] = useState(false);
  const isSecret = secret(f);
  const text = String(current ?? '');
  const label = f.label + (f.required && !editing ? ' *' : '');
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
          options={Object.fromEntries((f.options ?? []).map((k) => [k, k]))}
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
          required={f.required && !(editing && isSecret)}
          placeholder={editing && isSecret ? '留空保留原值' : f.placeholder}
          autoComplete={isSecret ? 'new-password' : 'off'}
          onChange={(e) => change(e.target.value)}
        />
        {isSecret && (
          <button
            type="button"
            className="adm-icon"
            aria-label={(visible ? '隐藏' : '显示') + f.label}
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
  close: () => void;
}) {
  const { toast } = useApp();
  const [driver, setDriver] = useState(callback?.driver ?? policy?.driver ?? '');
  const d = drivers.find((x) => x.driver === driver);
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
  const [error, fail] = useState(callback?.error ?? '');
  const [result, display] = useState<ProbeResultDTO>();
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
  const missing = urlInvalid
    ? '请填写不含凭据和查询参数的 HTTP(S) 端点'
    : invalid
      ? '请填写' + invalid.label
      : driver === 'r2' && !fields.endpoint && !fields.account_id
        ? '请填写账号 ID 或端点'
        : d?.oauth_supported &&
            !editing &&
            !linked &&
            !fields.access_token &&
            !fields.refresh_token &&
            !fields.secret_ref
          ? '请先完成 OAuth 授权或提供令牌或凭据引用'
          : '';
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
      const issues =
        e instanceof ApiError
          ? Object.entries(e.fieldErrors ?? {}).map(
              ([k, v]) => (available.find((f) => f.key === k)?.label ?? k) + '：' + v,
            )
          : [];
      fail([formatApiErrorMessage(e), ...issues].join(' / '));
    } finally {
      wait(false);
    }
  }
  function connect() {
    if (!d) return;
    void run(async () => {
      if (urlInvalid) throw Error('请先检查端点地址');
      const client_id = String(fields.client_id ?? '').trim();
      if (!client_id) throw Error('请填写 Client ID');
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
      draft.label ||= d?.name || driver;
      display(await admin.testPolicy(draft));
    });
  }
  function save() {
    void run(async () => {
      if (policy) await admin.updatePolicy(policy.id, body());
      else await admin.createPolicy(body());
      toast(policy ? '存储配置已保存' : '存储策略已创建', 'success');
      done();
    });
  }
  function readSettings(data: FormData) {
    const errors = normalizeBytes(data);
    if (Object.keys(errors).length) {
      fail(Object.values(errors)[0]);
      return false;
    }
    const name = value(data, 'name'),
      label = value(data, 'label');
    if (!name || !label) {
      fail('请填写策略名称和显示名称');
      return false;
    }
    const quota = value(data, 'quota_total_bytes'),
      max = value(data, 'max_file_size_bytes');
    if (!quota || !max) {
      fail('请填写容量与单文件上限');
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
        <ErrorBar message="原存储策略已不存在，请返回列表。" />
        <button className="adm-secondary" onClick={close}>
          返回列表
        </button>
      </div>
    );
  return (
    <section className="adm-box adm-panel adm-wizard">
      <div className="mp-split">
        <h2>{policy ? '编辑存储 / ' + policy.label : '添加存储'}</h2>
        <button type="button" className="adm-link" onClick={close} disabled={busy}>
          返回列表
        </button>
      </div>
      <ol className="mp-steps">
        {steps.map((s, i) => (
          <li key={s} aria-current={step === i ? 'step' : undefined} data-done={i < step}>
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
                  {drivers
                    .filter((x) => x.category === k)
                    .map((x) => (
                      <DriverCard
                        key={x.driver}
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
                  <summary className="cursor-pointer">甲骨文 OCI 配置提示</summary>
                  {d.oci_hint}
                </details>
              )}
              {d.oauth_supported && (
                <div className="mp-panel">
                  <small>OAuth 回调地址</small>
                  <CopyValue
                    text={window.location.origin + '/oauth/admin/storage/' + driver + '/callback'}
                  />
                  <div className="adm-row">
                    <button type="button" className="adm-primary" onClick={connect}>
                      {editing || linked ? '重新授权' : '前往 OAuth 授权获取令牌'}
                    </button>
                    {linked && <Badge tone="success">已完成 OAuth 授权</Badge>}
                  </div>
                </div>
              )}
              <div className="adm-form !items-start">
                {available.map((f) => (
                  <DriverInput
                    key={f.key}
                    field={f}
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
                  测试连接
                </button>
                {policy && (
                  <button
                    type="button"
                    className="adm-link"
                    onClick={() => {
                      display(undefined);
                      void run(async () => display(await admin.probePolicy(policy.id)));
                    }}
                  >
                    测试已保存配置
                  </button>
                )}
                {missing && <small>{missing}</small>}
                {result && <ConnectionStatus result={result} />}
              </div>
            </>
          )}
          {step === 2 && (
            <div className="adm-form">
              <Input name="name" label="策略内部名称" required defaultValue={settings.name} />
              <Input name="label" label="显示名称" required defaultValue={settings.label} />
              <Size
                name="quota_total_bytes"
                label="容量上限"
                initial={settings.quota_total_bytes}
              />
              <Size
                name="max_file_size_bytes"
                label="单文件上限"
                initial={settings.max_file_size_bytes}
              />
              <Input name="prefix" label="路径前缀" defaultValue={settings.prefix} />
              <Input
                name="mime"
                label="允许的 MIME 类型"
                placeholder="例如 image/*, text/plain"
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
                立即启用
              </label>
              <label className="adm-check">
                <input
                  type="checkbox"
                  className="md-switch"
                  disabled={!enabled || policy?.is_default}
                  checked={primary}
                  onChange={(e) => makeDefault(e.target.checked)}
                />
                设为默认策略
              </label>
              <h3 className="wide mp-hairline-t pt-4">设为以下用户组的默认策略</h3>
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
                      {g.name}
                    </label>
                  ))}
                </PagedFields>
              </div>
            </div>
          )}
          {step === 3 && d && (
            <dl className="adm-detail">
              <dt>存储方式</dt>
              <dd>{d.name}</dd>
              {available.map((f) => {
                const v = fields[f.key];
                if (v == null || v === '') return null;
                return (
                  <div className="contents" key={f.key}>
                    <dt>{f.label}</dt>
                    <dd>
                      {secret(f) ? '已填写' : typeof v === 'boolean' ? (v ? '开启' : '关闭') : v}
                    </dd>
                  </div>
                );
              })}
              {linked && (
                <>
                  <dt>授权状态</dt>
                  <dd>已完成 OAuth 授权</dd>
                </>
              )}
              <dt>策略名称</dt>
              <dd>
                {settings.name} / {settings.label}
              </dd>
              <dt>容量上限</dt>
              <dd>{bytes(settings.quota_total_bytes)}</dd>
              <dt>单文件上限</dt>
              <dd>{bytes(settings.max_file_size_bytes)}</dd>
              <dt>路径前缀</dt>
              <dd>{settings.prefix || '/'}</dd>
              <dt>MIME 类型</dt>
              <dd>{settings.allowed_mime_types?.join(', ') || '不限'}</dd>
              <dt>状态</dt>
              <dd>
                {enabled ? '启用' : '停用'}
                {primary ? ' / 默认策略' : ''}
              </dd>
              <dt>用户组</dt>
              <dd>
                {groups
                  .filter(
                    (g) => settings.group_ids?.includes(g.id) || policy?.id === g.default_policy_id,
                  )
                  .map((g) => g.name)
                  .join('、') || '未分配'}
              </dd>
            </dl>
          )}
        </fieldset>
        <ErrorBar message={error} />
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
              上一步
            </button>
          )}
          <button className="adm-primary" disabled={busy || !d || (step === 1 && !!missing)}>
            {busy ? '处理中…' : step === 3 ? (policy ? '确认保存' : '确认创建') : '下一步'}
          </button>
        </footer>
      </form>
    </section>
  );
}
