import { useState } from 'react';
import { Plus } from 'lucide-react';
import type { AdminGroup, AdminPolicy } from '../../lib/api';
import Select from '../../components/ui/Select';
import { useApp } from '../../lib/store';
import { admin, bytes, changed, useResource, value } from './data';
import { Check, Field, Editor, Input, PagedFields, Size } from './forms';
import { Action, Badge, Empty, PagedTable, Resource } from './ui';
import './accounts.css';

type RoutedGroup = AdminGroup & {
  policy_ids: string[];
  balance_weights: Record<string, number>;
  balance_region: string;
  allow_policy_migration: boolean;
};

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
  const en = useApp().state.locale === 'en-US';
  const defaultStorage = en ? 'Default storage' : '默认存储';
  const regionLabel = en ? 'Region' : '分配区域';
  const weight = en ? 'Weight' : '权重';
  const [selected, select] = useState(group?.policy_ids ?? [initial]);
  const [primary, setPrimary] = useState(initial);
  const [balance, setBalance] = useState(Object.keys(group?.balance_weights ?? {}).length > 0);
  const [region, setRegion] = useState(group?.balance_region ?? '');
  const shown = policies.filter((p) => p.enabled || group?.policy_ids.includes(p.id));
  const active = shown.filter((p) => p.enabled && selected.includes(p.id));
  const areas = [...new Set(active.map((p) => p.region).filter(Boolean))];
  return (
    <>
      <h3 className="wide mp-hairline-t pt-4">{en ? 'Available storage' : '可用存储'}</h3>
      <PagedFields>
        {shown.map((p) => (
          <div key={p.id} className="wide flex items-center gap-3">
            <label className="adm-check adm-group-policy min-w-0 flex-1">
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
              <span>
                {p.label}
                {p.region ? ' / ' + p.region : ''}
                {!p.enabled && (en ? ' / Disabled' : ' / 已停用')}
              </span>
            </label>
            {selected.includes(p.id) && <input type="hidden" name="policy_ids" value={p.id} />}
            {balance && selected.includes(p.id) && (
              <div className="w-28">
                <Input
                  label={weight}
                  aria-label={p.label + (en ? ' weight' : '权重')}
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
      <Field label={defaultStorage} name="default_policy_id">
        <Select
          name="default_policy_id"
          label={defaultStorage}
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
        {en ? 'Weighted allocation' : '按权重分配'}
      </label>
      {balance && (
        <Field label={regionLabel} name="balance_region" wide>
          <Select
            label={regionLabel}
            name="balance_region"
            options={{
              '': en ? 'All regions' : '全部区域',
              ...Object.fromEntries(areas.map((area) => [area, area])),
            }}
            value={areas.includes(region) ? region : ''}
            onChange={setRegion}
          />
        </Field>
      )}
    </>
  );
}
export default function Groups() {
  const source = useResource(load);
  const {
    refreshBootstrap,
    state: { locale },
  } = useApp();
  const en = locale === 'en-US';
  const permissions = {
    share_enabled: en ? 'Sharing' : '分享',
    drive_enabled: en ? 'Cloud drives' : '云盘连接',
    webdav_enabled: 'WebDAV',
    allow_remote_download: en ? 'Remote download' : '远程下载',
    allow_policy_migration: en ? 'Storage migration' : '存储迁移',
  };
  const keys = Object.keys(permissions) as (keyof typeof permissions)[];
  const createGroup = en ? 'New group' : '新建用户组';
  const members = en ? 'Members' : '成员';
  const policy = en ? 'Default policy' : '默认策略';
  const quota = en ? 'Quota' : '配额';
  const fileLimit = en ? 'File limit' : '单文件上限';
  const speed = en ? 'Speed limit' : '限速';
  const trash = en ? 'Trash retention' : '回收站';
  const grants = en ? 'Permissions' : '权限';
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
              {createGroup}
            </button>
          </div>
          <div className="adm-panel adm-groups">
            {groups.length ? (
              <PagedTable
                items={groups}
                head={[
                  en ? 'Group' : '用户组',
                  members,
                  policy,
                  quota + ' / ' + fileLimit,
                  speed,
                  trash,
                  grants,
                  en ? 'Actions' : '操作',
                ]}
              >
                {(g) => {
                  const count = policies.filter(
                    (p) => p.enabled && g.policy_ids.includes(p.id),
                  ).length;
                  const weighted = Object.keys(g.balance_weights).length > 0;
                  return (
                    <tr key={g.id}>
                      <td className="adm-account-wide">
                        <strong>{g.name}</strong>
                        {settings.default_group_id === g.id && (
                          <small>{en ? 'Default signup group' : '注册默认组'}</small>
                        )}
                      </td>
                      <td data-label={members}>{g.member_count}</td>
                      <td data-label={policy}>
                        {g.default_policy_name || g.default_policy_id}
                        <small>
                          {en
                            ? `${count} ${count === 1 ? 'policy' : 'policies'} available`
                            : `${count} 个可用存储`}
                          {weighted && (en ? ' / Weighted' : ' / 加权分配')}
                        </small>
                      </td>
                      <td className="adm-group-limits">
                        <span data-label={quota}>{bytes(g.quota_limit_bytes, locale)}</span>
                        <small data-label={fileLimit}>{bytes(g.max_file_size_bytes, locale)}</small>
                      </td>
                      <td data-label={speed}>
                        {g.speed_limit_kbps
                          ? g.speed_limit_kbps + ' kbps'
                          : en
                            ? 'Unlimited'
                            : '不限速'}
                      </td>
                      <td data-label={trash}>
                        {en
                          ? `${g.trash_retention_days} ${g.trash_retention_days === 1 ? 'day' : 'days'}`
                          : `${g.trash_retention_days} 天`}
                      </td>
                      <td className="adm-account-wide" data-label={grants}>
                        <div className="adm-row">
                          {keys.some((k) => g[k])
                            ? keys
                                .filter((k) => g[k])
                                .map((k) => <Badge key={k}>{permissions[k]}</Badge>)
                            : en
                              ? 'None'
                              : '未授权'}
                        </div>
                      </td>
                      <td className="adm-account-wide">
                        <div className="adm-row">
                          <button className="adm-link" onClick={() => edit(g)}>
                            {en ? 'Edit' : '编辑'}
                          </button>
                          <Action
                            label={en ? 'Delete group' : '删除用户组'}
                            confirm={en ? `Delete group “${g.name}”?` : `删除用户组「${g.name}」？`}
                            action={() => admin.deleteGroup(g.id)}
                            done={done}
                            message={en ? 'Group deleted' : '已删除用户组'}
                          />
                        </div>
                      </td>
                    </tr>
                  );
                }}
              </PagedTable>
            ) : (
              <Empty />
            )}
          </div>
          {editing !== undefined && (
            <Editor
              title={editing ? (en ? 'Edit group' : '编辑用户组') : createGroup}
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
                label={en ? 'Group name' : '用户组名称'}
                name="name"
                defaultValue={editing?.name}
                required
                maxLength={120}
              />
              <Size
                name="quota_limit_bytes"
                label={en ? 'Storage quota' : '容量配额'}
                initial={editing?.quota_limit_bytes ?? '50000000000'}
              />
              <Size
                name="max_file_size_bytes"
                label={en ? 'Max file size' : '单文件上限'}
                initial={editing?.max_file_size_bytes ?? settings.max_upload_bytes}
              />
              <Input
                name="speed_limit_kbps"
                label={speed + ' (kbps)'}
                type="number"
                min={0}
                max={2147483647}
                required
                defaultValue={editing?.speed_limit_kbps ?? 0}
              />
              <Input
                name="trash_retention_days"
                label={en ? 'Trash retention (days)' : '回收站保留天数'}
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
              <h3 className="wide mp-hairline-t pt-4">{grants}</h3>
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
