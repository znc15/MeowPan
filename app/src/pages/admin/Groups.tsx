import { useState } from 'react';
import { Plus } from 'lucide-react';
import type { AdminGroup } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, bytes, changed, useResource, value } from './data';
import { Check, Choice, Editor, Input, Size } from './forms';
import { Action, Badge, Empty, Resource, Table } from './ui';

const permissions = {
  share_enabled: '分享',
  drive_enabled: '云盘连接',
  webdav_enabled: 'WebDAV',
  allow_remote_download: '远程下载',
};
const keys = Object.keys(permissions) as (keyof typeof permissions)[];
const load = () => Promise.all([admin.listGroups(), admin.listPolicies(), admin.getSettings()]);
export default function Groups() {
  const source = useResource(load);
  const { refreshBootstrap } = useApp();
  const [editing, edit] = useState<AdminGroup | null>();
  const done = () => {
    source.reload();
    void refreshBootstrap();
  };
  return (
    <Resource source={source}>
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
              <Table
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
                {groups.map((g) => (
                  <tr key={g.id}>
                    <td>
                      <strong>{g.name}</strong>
                      {settings.default_group_id === g.id && <small>注册默认组</small>}
                    </td>
                    <td>{g.member_count}</td>
                    <td>{g.default_policy_name || g.default_policy_id}</td>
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
                ))}
              </Table>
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
                const body = {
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
              <Choice
                name="default_policy_id"
                label="默认存储策略"
                items={Object.fromEntries(
                  policies
                    .filter((p) => p.enabled || p.id === editing?.default_policy_id)
                    .map((p) => [p.id, p.label]),
                )}
                initial={editing?.default_policy_id ?? settings.default_policy_id}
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
              {keys.map((k) => (
                <Check name={k} label={permissions[k]} key={k} initial={editing?.[k] ?? true} />
              ))}
            </Editor>
          )}
        </>
      )}
    </Resource>
  );
}
