import { useState } from 'react';
import { Plus } from 'lucide-react';
import type { AdminGroup, AdminPolicy } from '../../lib/api';
import Select from '../../components/ui/Select';
import { useApp } from '../../lib/store';
import { admin, bytes, changed, useResource, value } from './data';
import { Check, Field, Editor, Input, PagedFields, Size } from './forms';
import { Action, Badge, Empty, PagedTable, Resource } from './ui';

type RoutedGroup = AdminGroup & {
  policy_ids: string[];
  balance_weights: Record<string, number>;
  balance_region: string;
  allow_policy_migration: boolean;
};

const permissions = {
  share_enabled: '分享',
  drive_enabled: '云盘连接',
  webdav_enabled: 'WebDAV',
  allow_remote_download: '远程下载',
  allow_policy_migration: '存储迁移',
};
const keys = Object.keys(permissions) as (keyof typeof permissions)[];
const load = () =>
  Promise.all([
    admin.listGroups() as Promise<RoutedGroup[]>,
    admin.listPolicies(),
    admin.getSettings(),
  ]);

function PolicyFields({
  group,
  policies,
  initial,
}: {
  group?: RoutedGroup | null;
  policies: AdminPolicy[];
  initial: string;
}) {
  const [selected, select] = useState(group?.policy_ids ?? [initial]);
  const [primary, setPrimary] = useState(initial);
  const [balance, setBalance] = useState(Object.keys(group?.balance_weights ?? {}).length > 0);
  const shown = policies.filter((p) => p.enabled || group?.policy_ids.includes(p.id));
  const active = shown.filter((p) => p.enabled && selected.includes(p.id));
  const areas = [...new Set(active.map((p) => p.region).filter(Boolean))];
  return (
    <>
      <h3 className="wide mp-hairline-t pt-4">可用存储</h3>
      <PagedFields>
        {shown.map((p) => (
          <div key={p.id} className="wide flex items-center gap-3">
            <label className="adm-check min-w-0 flex-1">
              <input
                type="checkbox"
                className="md-checkbox"
                checked={selected.includes(p.id)}
                disabled={primary === p.id}
                onChange={(e) =>
                  select(
                    e.target.checked ? [...selected, p.id] : selected.filter((id) => id !== p.id),
                  )
                }
              />
              <span className="truncate">
                {p.label}
                {p.region ? ' / ' + p.region : ''}
                {!p.enabled && ' / 已停用'}
              </span>
            </label>
            {selected.includes(p.id) && <input type="hidden" name="policy_ids" value={p.id} />}
            {balance && selected.includes(p.id) && (
              <div className="w-28">
                <Input
                  label="权重"
                  aria-label={p.label + '权重'}
                  type="number"
                  min={0}
                  max={10000}
                  step={1}
                  required
                  name={'weight:' + p.id}
                  defaultValue={
                    group?.balance_weights[p.id] ??
                    (group && Object.keys(group.balance_weights).length ? 0 : 1)
                  }
                />
              </div>
            )}
          </div>
        ))}
      </PagedFields>
      <Field label="默认存储" name="default_policy_id">
        <Select
          name="default_policy_id"
          label="默认存储"
          value={primary}
          options={Object.fromEntries(active.map((p) => [p.id, p.label]))}
          onChange={setPrimary}
        />
      </Field>
      <label className="adm-check">
        <input
          type="checkbox"
          className="md-switch"
          name="balance"
          checked={balance}
          onChange={(e) => setBalance(e.target.checked)}
        />
        按权重分配
      </label>
      {balance && (
        <Field label="分配区域" name="balance_region" wide>
          <Select
            label="分配区域"
            name="balance_region"
            options={{ '': '全部区域', ...Object.fromEntries(areas.map((area) => [area, area])) }}
            defaultValue={group?.balance_region ?? ''}
          />
        </Field>
      )}
    </>
  );
}
export default function Groups() {
  const source = useResource(load);
  const { refreshBootstrap } = useApp();
  const [editing, edit] = useState<RoutedGroup | null>();
  const done = () => {
    source.reload();
    void refreshBootstrap();
  };
  return (
    <Resource source={source} keepPrevious>
      {([groups, policies, settings]) => (
        <>
          <div className="adm-actions">
            <button className="adm-primary" onClick={() => edit(null)}>
              <Plus size={18} />
              新建用户组
            </button>
          </div>
          <div className="adm-panel">
            {groups.length ? (
              <PagedTable
                items={groups}
                head={[
                  '用户组',
                  '成员',
                  '默认策略',
                  '配额 / 单文件上限',
                  '限速',
                  '回收站',
                  '权限',
                  '操作',
                ]}
              >
                {(g) => (
                  <tr key={g.id}>
                    <td>
                      <strong>{g.name}</strong>
                      {settings.default_group_id === g.id && <small>注册默认组</small>}
                    </td>
                    <td>{g.member_count}</td>
                    <td>
                      {g.default_policy_name || g.default_policy_id}
                      <small>
                        {policies.filter((p) => p.enabled && g.policy_ids.includes(p.id)).length}{' '}
                        个可用存储
                        {Object.keys(g.balance_weights).length ? ' / 加权分配' : ''}
                      </small>
                    </td>
                    <td>
                      {bytes(g.quota_limit_bytes)}
                      <small>{bytes(g.max_file_size_bytes)}</small>
                    </td>
                    <td>{g.speed_limit_kbps ? g.speed_limit_kbps + ' kbps' : '不限速'}</td>
                    <td>{g.trash_retention_days} 天</td>
                    <td>
                      <div className="adm-row">
                        {keys.some((k) => g[k])
                          ? keys
                              .filter((k) => g[k])
                              .map((k) => <Badge key={k}>{permissions[k]}</Badge>)
                          : '未授权'}
                      </div>
                    </td>
                    <td>
                      <div className="adm-row">
                        <button className="adm-link" onClick={() => edit(g)}>
                          编辑
                        </button>
                        <Action
                          label="删除用户组"
                          confirm={'删除用户组「' + g.name + '」？'}
                          action={() => admin.deleteGroup(g.id)}
                          done={done}
                          message="已删除用户组"
                        />
                      </div>
                    </td>
                  </tr>
                )}
              </PagedTable>
            ) : (
              <Empty />
            )}
          </div>
          {editing !== undefined && (
            <Editor
              title={editing ? '编辑用户组' : '新建用户组'}
              close={() => edit(undefined)}
              done={done}
              save={async (data) => {
                const ids = data.getAll('policy_ids').map(String);
                const body = {
                  policy_ids: ids,
                  allow_policy_migration: data.has('allow_policy_migration'),
                  balance_weights: data.has('balance')
                    ? Object.fromEntries(ids.map((id) => [id, Number(data.get('weight:' + id))]))
                    : {},
                  balance_region: value(data, 'balance_region'),
                  name: value(data, 'name'),
                  default_policy_id: value(data, 'default_policy_id'),
                  quota_limit_bytes: value(data, 'quota_limit_bytes'),
                  max_file_size_bytes: value(data, 'max_file_size_bytes'),
                  trash_retention_days: Number(data.get('trash_retention_days')),
                  speed_limit_kbps: Number(data.get('speed_limit_kbps')),
                  share_enabled: data.has('share_enabled'),
                  drive_enabled: data.has('drive_enabled'),
                  webdav_enabled: data.has('webdav_enabled'),
                  allow_remote_download: data.has('allow_remote_download'),
                };
                if (!editing) return admin.createGroup(body);
                const patch = changed(editing, body);
                if (Object.keys(patch).length) await admin.updateGroup(editing.id, patch);
              }}
            >
              <Input
                label="用户组名称"
                name="name"
                defaultValue={editing?.name}
                required
                maxLength={120}
              />
              <Size
                name="quota_limit_bytes"
                label="容量配额"
                initial={editing?.quota_limit_bytes ?? '50000000000'}
              />
              <Size
                name="max_file_size_bytes"
                label="单文件上限"
                initial={editing?.max_file_size_bytes ?? settings.max_upload_bytes}
              />
              <Input
                name="speed_limit_kbps"
                label="限速 (kbps)"
                type="number"
                min={0}
                max={2147483647}
                required
                defaultValue={editing?.speed_limit_kbps ?? 0}
              />
              <Input
                name="trash_retention_days"
                label="回收站保留天数"
                type="number"
                min={0}
                max={36500}
                required
                defaultValue={editing?.trash_retention_days ?? settings.trash_retention_days}
              />
              <PolicyFields
                policies={policies}
                group={editing}
                initial={editing?.default_policy_id ?? settings.default_policy_id}
              />
              <h3 className="wide mp-hairline-t pt-4">权限</h3>
              {keys.map((k) => (
                <Check
                  name={k}
                  label={permissions[k]}
                  key={k}
                  initial={editing?.[k] ?? k !== 'allow_policy_migration'}
                />
              ))}
            </Editor>
          )}
        </>
      )}
    </Resource>
  );
}
