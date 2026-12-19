import { useState } from 'react';
import { UserPlus } from 'lucide-react';
import { type AdminGroup, type AdminUser, type QuotaPreview } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, bytes, when, useQuery, useResource, value, changed } from './data';
import { Area, Choice, Editor, Input, Size } from './forms';
import {
  Action,
  Badge,
  Meter,
  PagedTable,
  Reload,
  Resource,
  Results,
  SearchBox,
  Select,
  Sort,
  Table,
} from './ui';

const roles = { user: '普通用户', operator: '运维人员', admin: '管理员' };
const statuses = { active: '已启用', disabled: '已禁用' };
type Dialog = { mode: 'create' | 'quota' } | { mode: 'edit' | 'reset'; user: AdminUser };
export default function Users() {
  const groups = useResource(admin.listGroups);
  return <Resource source={groups}>{(items) => <UserList groups={items} />}</Resource>;
}
function UserList({ groups }: { groups: AdminGroup[] }) {
  const { state, refreshUser, logout } = useApp();
  const filters = useQuery({ sort: 'created_at', order: 'desc' });
  const source = useResource(admin.listUsers, filters.params);
  const [dialog, show] = useState<Dialog>();
  const [ids, setIds] = useState<string[]>([]);
  const close = () => show(undefined);
  const done = () => {
    setIds([]);
    source.reload();
    void refreshUser();
  };
  const options = Object.fromEntries(groups.map((g) => [g.id, g.name]));
  const user = dialog && 'user' in dialog ? dialog.user : undefined;
  return (
    <>
      <div className="adm-actions">
        <button
          className="adm-secondary"
          disabled={!ids.length}
          onClick={() => show({ mode: 'quota' })}
        >
          批量配额{ids.length ? ' (' + ids.length + ')' : ''}
        </button>
        <button className="adm-primary" onClick={() => show({ mode: 'create' })}>
          <UserPlus size={17} />
          创建用户
        </button>
      </div>
      <div className="adm-panel">
        <div className="adm-tools">
          <SearchBox filters={filters} label="搜索姓名或邮箱" />
          <Select filters={filters} name="role" label="全部角色" items={roles} />
          <Select filters={filters} name="status" label="全部状态" items={statuses} />
          <Select filters={filters} name="group_id" label="全部用户组" items={options} />
          <Sort
            filters={filters}
            items={{
              created_at: '注册时间',
              last_login_at: '最后登录',
              quota_used_bytes: '已用容量',
              name: '名称',
            }}
          />
          <Reload reload={source.reload} />
        </div>
        {ids.length > 0 && (
          <div className="adm-tools">
            已选 {ids.length} 人
            <button className="adm-link" onClick={() => setIds([])}>
              清空选择
            </button>
          </div>
        )}
        <Results filters={filters} source={source}>
          {({ items }) => (
            <Table
              head={[
                <input
                  type="checkbox"
                  aria-label="选择当前页"
                  key="select"
                  checked={items.every((u) => ids.includes(u.id))}
                  onChange={(e) =>
                    setIds(
                      e.target.checked
                        ? [...new Set([...ids, ...items.map((u) => u.id)])]
                        : ids.filter((id) => !items.some((u) => u.id === id)),
                    )
                  }
                />,
                '用户',
                '角色 / 用户组',
                '状态',
                '已用 / 配额',
                '注册时间 / 最后登录',
                '操作',
              ]}
            >
              {items.map((u) => {
                const active = u.status === 'active';
                return (
                  <tr key={u.id}>
                    <td>
                      <input
                        type="checkbox"
                        aria-label={'选择 ' + u.name}
                        checked={ids.includes(u.id)}
                        onChange={(e) =>
                          setIds(
                            e.target.checked ? [...ids, u.id] : ids.filter((id) => id !== u.id),
                          )
                        }
                      />
                    </td>
                    <td>
                      <strong>{u.name}</strong>
                      <small>{u.email}</small>
                    </td>
                    <td>
                      {roles[u.role]}
                      <small>{u.group_name || u.group_id}</small>
                    </td>
                    <td>
                      <Badge tone={active ? 'success' : 'warn'}>{statuses[u.status]}</Badge>
                    </td>
                    <td>
                      <Meter used={u.quota_used_bytes} total={u.quota_limit_bytes} />
                    </td>
                    <td>
                      {when(u.created_at)}
                      <small>{when(u.last_login_at)}</small>
                    </td>
                    <td>
                      <div className="adm-row">
                        <button
                          className="adm-link"
                          onClick={() => show({ mode: 'edit', user: u })}
                        >
                          编辑
                        </button>
                        <Action
                          label={active ? '禁用' : '启用'}
                          disabled={state.user.id === u.id}
                          confirm={active ? '禁用 ' + u.email + ' 并结束其所有会话？' : undefined}
                          action={() =>
                            admin.updateUser(u.id, { status: active ? 'disabled' : 'active' })
                          }
                          message={active ? '用户已禁用' : '用户已启用'}
                          done={done}
                        />
                        <button
                          className="adm-link"
                          onClick={() => show({ mode: 'reset', user: u })}
                        >
                          重置密码
                        </button>
                        <Action
                          label="删除用户"
                          disabled={state.user.id === u.id}
                          confirm={'永久删除 ' + u.email + ' 的账户、文件和分享？此操作无法撤销。'}
                          action={() => admin.deleteUser(u.id)}
                          message="已删除用户"
                          done={done}
                        />
                      </div>
                    </td>
                  </tr>
                );
              })}
            </Table>
          )}
        </Results>
      </div>

      {(dialog?.mode === 'create' || dialog?.mode === 'edit') && (
        <Editor
          title={user ? '编辑用户' : '创建用户'}
          close={close}
          done={done}
          save={(data) => {
            const email = value(data, 'email'),
              name = value(data, 'name'),
              group_id = value(data, 'group_id'),
              quota_limit_bytes = value(data, 'quota_limit_bytes');
            const body = {
              email,
              name,
              role: value(data, 'role') as AdminUser['role'],
              bio: value(data, 'bio'),
              ...(group_id ? { group_id } : {}),
              ...(quota_limit_bytes ? { quota_limit_bytes } : {}),
            };
            if (!user) return admin.createUser({ ...body, password: String(data.get('password')) });
            const patch = changed(user, body);
            return Object.keys(patch).length ? admin.updateUser(user.id, patch) : Promise.resolve();
          }}
        >
          <Input name="name" label="姓名" defaultValue={user?.name} required maxLength={120} />
          <Input
            name="email"
            label="邮箱"
            type="email"
            defaultValue={user?.email}
            required
            maxLength={254}
          />
          {!user && (
            <Input
              type="password"
              autoComplete="new-password"
              name="password"
              label="初始密码"
              required
              minLength={8}
            />
          )}
          <Choice name="role" label="角色" items={roles} initial={user?.role ?? 'user'} />
          <Choice
            name="group_id"
            label="用户组"
            items={options}
            initial={user?.group_id}
            optional={user ? undefined : '注册默认组'}
          />
          <Size
            label="容量配额"
            name="quota_limit_bytes"
            initial={user?.quota_limit_bytes}
            required={!!user}
            placeholder="沿用组配额"
          />
          <Area name="bio" label="个人简介" initial={user?.bio} />
        </Editor>
      )}
      {dialog?.mode === 'reset' && (
        <Editor
          title="重置密码"
          danger
          submit="确认重置"
          close={close}
          done={() => {
            if (dialog.user.id === state.user.id) void logout();
            else done();
          }}
          save={(data) => admin.resetPassword(dialog.user.id, String(data.get('new_password')))}
          message="密码已重置"
        >
          <p className="wide">{dialog.user.email} 的所有会话将失效。</p>
          <Input
            name="new_password"
            type="password"
            label="新密码"
            required
            minLength={8}
            wide
            autoComplete="new-password"
          />
        </Editor>
      )}
      {dialog?.mode === 'quota' && <Quota ids={ids} close={close} done={done} />}
    </>
  );
}

function Quota({ ids, close, done }: { ids: string[]; close: () => void; done: () => void }) {
  const [preview, setPreview] = useState<QuotaPreview>();
  const { toast } = useApp();
  return (
    <Editor
      title="批量配额"
      close={close}
      done={done}
      message=""
      submit={preview ? '确认应用' : '预览变更'}
      save={async (data) => {
        const body = { user_ids: ids, new_quota_limit_bytes: value(data, 'new_quota_limit_bytes') };
        if (!preview) {
          setPreview(await admin.quotaPreview(body));
          return false;
        }
        const result = await admin.quotaApply(body);
        toast('已更新 ' + result.updated + ' 个账户的配额', 'success');
      }}
    >
      <div className="wide" onChange={() => setPreview(undefined)}>
        <Size
          onUnitChange={() => setPreview(undefined)}
          name="new_quota_limit_bytes"
          label="新配额"
        />
      </div>
      {preview && (
        <div className="wide">
          <h3>影响 {preview.impacted_count} 个账户</h3>
          <PagedTable
            items={preview.items}
            pageSize={5}
            head={['账户', '已用', '原配额', '新配额']}
          >
            {(u) => (
              <tr key={u.user_id}>
                <td>{u.email}</td>
                <td>{bytes(u.used_bytes)}</td>
                <td>{bytes(u.old_quota_limit_bytes)}</td>
                <td>{bytes(u.new_quota_limit_bytes)}</td>
              </tr>
            )}
          </PagedTable>
        </div>
      )}
    </Editor>
  );
}
