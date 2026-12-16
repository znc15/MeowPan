import { useState } from 'react';
import type { AdminProvider } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, changed, useResource, value } from './data';
import { Area, Check, Editor, Input } from './forms';
import { Action, Badge, Empty, Resource, Table } from './ui';

export default function OAuth() {
  const { refreshBootstrap } = useApp();
  const source = useResource(admin.listProviders);
  const [editing, edit] = useState<AdminProvider>();
  const done = () => {
    source.reload();
    void refreshBootstrap();
  };
  return (
    <Resource source={source}>
      {(providers) => (
        <>
          {(['login', 'drive'] as const).map((purpose) => {
            const list = providers.filter((p) => p.purpose === purpose);
            return (
              <section className="adm-panel" key={purpose}>
                <h2 className="adm-tools">
                  {purpose === 'login' ? '第三方登录' : '外部云盘连接器'}
                </h2>
                {list.length ? (
                  <Table
                    head={['名称 / 协议', '凭据', '可用状态', '回调地址', '已连接账号', '操作']}
                  >
                    {list.map((p) => (
                      <tr key={p.provider_key}>
                        <td>
                          <strong>{p.display_name}</strong>
                          <small>
                            {p.provider_key} / {p.protocol}
                          </small>
                          {p.description && <small>{p.description}</small>}
                        </td>
                        <td>
                          <Badge tone={p.credentials_ready ? 'success' : 'warn'}>
                            {p.credentials_ready ? '已就绪' : '未就绪'}
                          </Badge>
                        </td>
                        <td>
                          <Badge tone={p.available ? 'success' : 'warn'}>
                            {p.available ? '可用' : '不可用'}
                          </Badge>
                          <small>{p.enabled ? '已启用' : '已停用'}</small>
                        </td>
                        <td>{p.redirect_uri || '—'}</td>
                        <td>{p.connected_count}</td>
                        <td>
                          <div className="adm-row">
                            <button className="adm-link" onClick={() => edit(p)}>
                              编辑
                            </button>
                            <Action
                              label={p.enabled ? '停用' : '启用'}
                              confirm={
                                p.enabled ? '停用 ' + p.display_name + ' 的接入入口？' : undefined
                              }
                              action={() =>
                                admin.updateProvider(p.provider_key, { enabled: !p.enabled })
                              }
                              done={done}
                              message="已更新接入状态"
                            />
                          </div>
                        </td>
                      </tr>
                    ))}
                  </Table>
                ) : (
                  <Empty />
                )}
              </section>
            );
          })}
          {editing && (
            <Editor
              title={'编辑 ' + editing.display_name}
              close={() => edit(undefined)}
              done={done}
              save={async (data) => {
                const patch = changed(editing, {
                  display_name: value(data, 'display_name'),
                  description: value(data, 'description'),
                  enabled: data.has('enabled'),
                });
                if (Object.keys(patch).length)
                  await admin.updateProvider(editing.provider_key, patch);
              }}
            >
              <Input
                label="显示名称"
                name="display_name"
                required
                defaultValue={editing.display_name}
              />
              <Check name="enabled" label="启用接入" initial={editing.enabled} />
              <Area label="说明" name="description" initial={editing.description} />
            </Editor>
          )}
        </>
      )}
    </Resource>
  );
}
