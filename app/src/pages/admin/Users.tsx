import { useState } from 'react';
import { UserPlus } from 'lucide-react';
import Spinner from '../../components/ui/Spinner';
import type { AdminUser, QuotaPreview } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, bytes, when, useQuery, useResource, value, changed } from './data';
import { Area, Choice, Editor, Input, Size } from './forms';
import {
  Action,
  Badge,
  ErrorBar,
  Meter,
  PagedTable,
  Reload,
  Results,
  SearchBox,
  Select,
  Sort,
  Table,
} from './ui';
import './accounts.css';

type Dialog = { mode: 'create' | 'quota' } | { mode: 'edit' | 'reset'; user: AdminUser };
export default function Users() {
  const groups = useResource(admin.listGroups);
  const filters = useQuery({ sort: 'created_at', order: 'desc' });
  const source = useResource(admin.listUsers, filters.params);
  const { state, refreshUser, logout } = useApp();
  const [dialog, show] = useState<Dialog>();
  const [ids, setIds] = useState(() => new Set<string>());
  if (groups.error) return <ErrorBar message={groups.error} retry={groups.reload} />;
  if (!groups.data) return <Spinner />;

  const { locale } = state;
  const en = locale === 'en-US';
  const roles = en
    ? { user: 'User', operator: 'Operator', admin: 'Administrator' }
    : { user: '普通用户', operator: '运维人员', admin: '管理员' };
  const statuses = en
    ? { active: 'Active', disabled: 'Disabled' }
    : { active: '已启用', disabled: '已禁用' };
  const registered = en ? 'Registered' : '注册时间';
  const lastLogin = en ? 'Last login' : '最后登录';
  const selectPage = en ? 'Select this page' : '选择当前页';
  const createUser = en ? 'Create user' : '创建用户';
  const resetPassword = en ? 'Reset password' : '重置密码';
  const select = (users: AdminUser[], checked: boolean) => {
    const next = new Set(ids);
    for (const { id } of users) {
      if (checked) next.add(id);
      else next.delete(id);
    }
    setIds(next);
  };
  const clear = () => setIds(new Set());
  const close = () => show(undefined);
  const done = () => {
    clear();
    source.reload();
    void refreshUser();
  };
  const options = Object.fromEntries(groups.data.map((g) => [g.id, g.name]));
  const user = dialog && 'user' in dialog ? dialog.user : undefined;
  return (
    <>
      <div className="adm-actions">
        <button
          className="adm-secondary"
          disabled={!ids.size}
          onClick={() => show({ mode: 'quota' })}
        >
          {en ? 'Bulk quota' : '批量配额'}
          {ids.size ? ' (' + ids.size + ')' : ''}
        </button>
        <button className="adm-primary" onClick={() => show({ mode: 'create' })}>
          <UserPlus size={17} />
          {createUser}
        </button>
      </div>
      <div className="adm-panel adm-users">
        <div className="adm-tools">
          <SearchBox filters={filters} label={en ? 'Search name or email' : '搜索姓名或邮箱'} />
          <Select
            filters={filters}
            name="role"
            label={en ? 'All roles' : '全部角色'}
            items={roles}
          />
          <Select
            filters={filters}
            name="status"
            label={en ? 'All statuses' : '全部状态'}
            items={statuses}
          />
          <Select
            filters={filters}
            name="group_id"
            label={en ? 'All groups' : '全部用户组'}
            items={options}
          />
          <Sort
            filters={filters}
            items={{
              created_at: registered,
              last_login_at: lastLogin,
              quota_used_bytes: en ? 'Storage used' : '已用容量',
              name: en ? 'Name' : '名称',
            }}
          />
          <Reload reload={source.reload} />
        </div>
        {ids.size > 0 && (
          <div className="adm-tools">
            {en ? `${ids.size} selected` : `已选 ${ids.size} 人`}
            <button className="adm-link" onClick={clear}>
              {en ? 'Clear selection' : '清空选择'}
            </button>
          </div>
        )}
        <Results filters={filters} source={source}>
          {({ items, page }) => (
            <Table
              page={page}
              head={[
                <label key="select" className="adm-user-select">
                  <input
                    type="checkbox"
                    aria-label={selectPage}
                    checked={items.every((u) => ids.has(u.id))}
                    ref={(el) => {
                      if (el) el.indeterminate = !el.checked && items.some((u) => ids.has(u.id));
                    }}
                    onChange={(e) => select(items, e.target.checked)}
                  />
                  <span aria-hidden="true">{selectPage}</span>
                </label>,
                en ? 'User' : '用户',
                en ? 'Role / group' : '角色 / 用户组',
                en ? 'Status' : '状态',
                en ? 'Used / quota' : '已用 / 配额',
                registered + ' / ' + lastLogin,
                en ? 'Actions' : '操作',
              ]}
            >
              {items.map((u) => {
                const active = u.status === 'active';
                return (
                  <tr key={u.id}>
                    <td>
                      <input
                        type="checkbox"
                        aria-label={(en ? 'Select ' : '选择 ') + u.name}
                        checked={ids.has(u.id)}
                        onChange={(e) => select([u], e.target.checked)}
                      />
                    </td>
                    <td>
                      <strong>{u.name}</strong>
                      <small className="adm-user-email" title={u.email}>
                        {u.email}
                      </small>
                    </td>
                    <td className="adm-user-role">
                      {roles[u.role]}
                      <small>{u.group_name || u.group_id}</small>
                    </td>
                    <td className="adm-user-status">
                      <Badge tone={active ? 'success' : 'warn'}>{statuses[u.status]}</Badge>
                    </td>
                    <td className="adm-account-wide">
                      <Meter used={u.quota_used_bytes} total={u.quota_limit_bytes} />
                      {Number(u.quota_reserved_bytes) > 0 && (
                        <small>
                          {en ? 'Reserved: ' : '已预留 '}
                          {bytes(u.quota_reserved_bytes, locale)}
                        </small>
                      )}
                    </td>
                    <td className="adm-account-wide adm-user-dates">
                      <span data-label={registered}>{when(u.created_at, locale)}</span>
                      <small data-label={lastLogin}>{when(u.last_login_at, locale)}</small>
                    </td>
                    <td className="adm-account-wide">
                      <div className="adm-row adm-user-actions">
                        <button
                          className="adm-link"
                          onClick={() => show({ mode: 'edit', user: u })}
                        >
                          {en ? 'Edit' : '编辑'}
                        </button>
                        <Action
                          label={active ? (en ? 'Disable' : '禁用') : en ? 'Enable' : '启用'}
                          disabled={state.user.id === u.id}
                          confirm={
                            active
                              ? en
                                ? `Disable ${u.email} and end all their sessions?`
                                : `禁用 ${u.email} 并结束其所有会话？`
                              : undefined
                          }
                          action={() =>
                            admin.updateUser(u.id, { status: active ? 'disabled' : 'active' })
                          }
                          message={
                            active
                              ? en
                                ? 'User disabled'
                                : '用户已禁用'
                              : en
                                ? 'User enabled'
                                : '用户已启用'
                          }
                          done={done}
                        />
                        <button
                          className="adm-link"
                          onClick={() => show({ mode: 'reset', user: u })}
                        >
                          {resetPassword}
                        </button>
                        <Action
                          label={en ? 'Delete user' : '删除用户'}
                          disabled={state.user.id === u.id}
                          confirm={
                            en
                              ? `Permanently delete the account, files and shares for ${u.email}? This cannot be undone.`
                              : `永久删除 ${u.email} 的账户、文件和分享？此操作无法撤销。`
                          }
                          action={() => admin.deleteUser(u.id)}
                          message={en ? 'User deleted' : '已删除用户'}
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
          title={user ? (en ? 'Edit user' : '编辑用户') : createUser}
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
          <Input
            name="name"
            label={en ? 'Name' : '姓名'}
            defaultValue={user?.name}
            required
            maxLength={120}
          />
          <Input
            name="email"
            label={en ? 'Email' : '邮箱'}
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
              label={en ? 'Initial password' : '初始密码'}
              required
              minLength={8}
            />
          )}
          <Choice
            name="role"
            label={en ? 'Role' : '角色'}
            items={roles}
            initial={user?.role ?? 'user'}
          />
          <Choice
            name="group_id"
            label={en ? 'Group' : '用户组'}
            items={options}
            initial={user?.group_id}
            optional={user ? undefined : en ? 'Default signup group' : '注册默认组'}
          />
          <Size
            label={en ? 'Storage quota' : '容量配额'}
            name="quota_limit_bytes"
            initial={user?.quota_limit_bytes}
            required={!!user}
            placeholder={en ? 'Use group quota' : '沿用组配额'}
          />
          <Area name="bio" label={en ? 'Bio' : '个人简介'} initial={user?.bio} />
        </Editor>
      )}
      {dialog?.mode === 'reset' && (
        <Editor
          title={resetPassword}
          danger
          submit={en ? 'Confirm reset' : '确认重置'}
          close={close}
          done={() => {
            if (dialog.user.id === state.user.id) void logout();
            else done();
          }}
          save={(data) => admin.resetPassword(dialog.user.id, String(data.get('new_password')))}
          message={en ? 'Password reset' : '密码已重置'}
        >
          <p className="wide">
            {en
              ? `This will sign ${dialog.user.email} out of all sessions.`
              : `${dialog.user.email} 的所有会话将失效。`}
          </p>
          <Input
            name="new_password"
            type="password"
            label={en ? 'New password' : '新密码'}
            required
            minLength={8}
            wide
            autoComplete="new-password"
          />
        </Editor>
      )}
      {dialog?.mode === 'quota' && <Quota ids={[...ids]} close={close} done={done} />}
    </>
  );
}

function Quota({ ids, close, done }: { ids: string[]; close: () => void; done: () => void }) {
  const [preview, setPreview] = useState<QuotaPreview>();
  const {
    toast,
    state: { locale },
  } = useApp();
  const en = locale === 'en-US';
  const used = en ? 'Used' : '已用';
  const oldQuota = en ? 'Old quota' : '原配额';
  const newQuota = en ? 'New quota' : '新配额';
  return (
    <Editor
      title={en ? 'Bulk quota' : '批量配额'}
      close={close}
      done={done}
      message=""
      submit={preview ? (en ? 'Apply changes' : '确认应用') : en ? 'Preview changes' : '预览变更'}
      save={async (data) => {
        const body = { user_ids: ids, new_quota_limit_bytes: value(data, 'new_quota_limit_bytes') };
        if (!preview) {
          setPreview(await admin.quotaPreview(body));
          return false;
        }
        const result = await admin.quotaApply(body);
        toast(
          en
            ? `Quota updated for ${result.updated} ${result.updated === 1 ? 'account' : 'accounts'}`
            : `已更新 ${result.updated} 个账户的配额`,
          'success',
        );
      }}
    >
      <div className="wide" onChange={() => setPreview(undefined)}>
        <Size
          onUnitChange={() => setPreview(undefined)}
          name="new_quota_limit_bytes"
          label={newQuota}
        />
      </div>
      {preview && (
        <div className="wide adm-quota-preview">
          <h3>
            {en
              ? `${preview.impacted_count} ${preview.impacted_count === 1 ? 'account' : 'accounts'} affected`
              : `影响 ${preview.impacted_count} 个账户`}
          </h3>
          <PagedTable
            items={preview.items}
            pageSize={5}
            head={[en ? 'Account' : '账户', used, oldQuota, newQuota]}
          >
            {(u) => (
              <tr key={u.user_id}>
                <td className="adm-account-wide">
                  <strong>{u.name}</strong>
                  <small>{u.email}</small>
                </td>
                <td data-label={used}>{bytes(u.used_bytes, locale)}</td>
                <td data-label={oldQuota}>{bytes(u.old_quota_limit_bytes, locale)}</td>
                <td data-label={newQuota}>{bytes(u.new_quota_limit_bytes, locale)}</td>
              </tr>
            )}
          </PagedTable>
        </div>
      )}
    </Editor>
  );
}
