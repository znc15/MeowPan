import { useState } from 'react';
import { HardDrive, Plus } from 'lucide-react';
import {
  api,
  type AdminPolicy,
  type StorageDriverDTO,
  type DriverField,
  type PolicyWriteBody,
  type ProbeResultDTO,
} from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, when, useResource, value, useAction } from './data';
import { Check, Choice, Editor, Field, Input, Size } from './forms';
import { Action, Badge, Empty, ErrorBar, Meter, Resource } from './ui';

const load = () => Promise.all([admin.listPolicies(), api.storage.listDrivers()]);
export default function Storages() {
  const source = useResource(load);
  const { refreshBootstrap } = useApp();
  const [editing, edit] = useState<AdminPolicy | null>();
  const done = () => {
    source.reload();
    void refreshBootstrap();
  };
  return (
    <Resource source={source}>
      {([list, drivers]) => (
        <>
          <div className="adm-actions">
            <button className="adm-primary" onClick={() => edit(null)}>
              <Plus size={17} />
              添加存储
            </button>
          </div>
          <div className="adm-grid">
            {list.map((p) => (
              <article key={p.id} className="adm-panel adm-box">
                <div className="adm-row">
                  <HardDrive size={19} />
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
            ))}
          </div>
          {!list.length && <Empty />}
          {editing !== undefined && (
            <PolicyEditor
              policy={editing}
              drivers={drivers}
              close={() => edit(undefined)}
              done={done}
            />
          )}
        </>
      )}
    </Resource>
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
      {!busy && !error && result && (
        <>
          <Badge tone={result.healthy ? 'success' : 'error'}>
            {result.healthy ? '连接正常' : '连接失败'} / {result.latency_ms} ms
          </Badge>
          <small title={when(result.checked_at)}>{result.message || when(result.checked_at)}</small>
        </>
      )}
      <ErrorBar message={error} retry={test} />
    </div>
  );
}

const topKeys = ['endpoint', 'bucket', 'region', 'prefix', 'secret_ref'] as const;
function isTop(key: string): key is (typeof topKeys)[number] {
  return topKeys.some((k) => key === k);
}
function DriverInput({ field, policy }: { field: DriverField; policy?: AdminPolicy | null }) {
  const { key, label, type, required, placeholder } = field;
  const secret =
    field.secret || type === 'password' || key === 'secret_ref' || key === 'access_key';
  const initial = secret
    ? undefined
    : ((isTop(key) ? policy?.[key] : policy?.options?.[key]) ?? field.default);
  if (type === 'boolean') return <Check name={key} label={label} initial={Boolean(initial)} />;
  if (type === 'select')
    return (
      <Choice
        name={key}
        label={label}
        initial={String(initial ?? '')}
        items={Object.fromEntries((field.options ?? []).map((v) => [v, v]))}
      />
    );
  return (
    <Input
      name={key}
      label={label}
      defaultValue={String(initial ?? '')}
      type={secret ? 'password' : type}
      autoComplete={secret ? 'new-password' : 'off'}
      required={required && !(policy && secret)}
      placeholder={policy && secret ? '留空保留原值' : placeholder}
    />
  );
}
function PolicyEditor({
  policy,
  drivers,
  done,
  close,
}: {
  policy: AdminPolicy | null;
  drivers: StorageDriverDTO[];
  done: () => void;
  close: () => void;
}) {
  const [driver, select] = useState(policy?.driver ?? drivers[0]?.driver);
  const current = drivers.find((d) => d.driver === driver);
  const existing = policy?.driver === driver ? policy : null;
  return (
    <Editor
      title={policy ? '编辑存储配置' : '添加存储'}
      done={done}
      close={close}
      save={async (data) => {
        if (!current) throw Error('请选择可用驱动');
        const options: Record<string, unknown> = {};
        const body: PolicyWriteBody = {
          driver,
          name: value(data, 'name'),
          label: value(data, 'label'),
          max_file_size_bytes: value(data, 'max_file_size_bytes'),
          quota_total_bytes: value(data, 'quota_total_bytes'),
          allowed_mime_types: value(data, 'allowed_mime_types')
            .split(/[,，\s]+/)
            .filter(Boolean),
          options,
        };
        if (policy && !existing) {
          body.endpoint = '';
          body.region = '';
          body.bucket = '';
          body.prefix = '';
        }
        for (const field of current.fields) {
          const k = field.key;
          const v = field.secret ? String(data.get(k) ?? '') : value(data, k);
          if (!v && (field.secret || k === 'secret_ref' || k === 'access_key')) continue;
          if (isTop(k)) body[k] = v;
          else if (field.type === 'boolean') options[k] = data.has(k);
          else if (v || existing?.options?.[k] !== undefined) options[k] = v;
        }
        if (policy) await admin.updatePolicy(policy.id, body);
        else await admin.createPolicy(body);
      }}
    >
      <Input name="name" label="策略名称" required defaultValue={policy?.name} />
      <Input name="label" label="显示名称" required defaultValue={policy?.label} />
      <Field label="存储驱动" name="driver" wide>
        <select name="driver" value={driver} onChange={(e) => select(e.target.value)} required>
          {drivers.map((d) => (
            <option key={d.driver} value={d.driver}>
              {d.name || d.driver}
            </option>
          ))}
        </select>
      </Field>
      {current?.fields.map((f) => (
        <DriverInput field={f} key={driver + ':' + f.key} policy={existing} />
      ))}
      <Size
        name="quota_total_bytes"
        label="总容量"
        initial={policy?.quota_total_bytes ?? '107374182400'}
      />
      <Size
        name="max_file_size_bytes"
        label="单文件上限"
        initial={policy?.max_file_size_bytes ?? '5368709120'}
      />
      <Input
        name="allowed_mime_types"
        wide
        label="允许的 MIME 类型"
        placeholder="例如 image/png, image/jpeg"
        defaultValue={policy?.allowed_mime_types?.join(', ')}
      />
    </Editor>
  );
}
