import { useCallback, useRef, useState, type ChangeEvent } from 'react';
import { Copy, Eye, FolderOpen, ShieldOff, UserPlus, Users2 } from 'lucide-react';
import Picker from '../../components/ui/Select';
import { TableSkeleton, type TableSkeletonColumn } from '../../components/ui/Skeleton';
import type { AdminUser, QuotaPreview } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, bytes, when, useKeepPrevious, useQuery, useResource, value, changed } from './data';
import { isEnglish } from './adminTheme';
import { Area, Choice, Editor, Input, Size } from './forms';
import {
  Action,
  Badge,
  ErrorBar,
  Meter,
  Modal,
  PagedTable,
  Reload,
  Results,
  SearchBox,
  Select,
  Sort,
  Table,
} from './ui';
import './accounts.css';
import './users.css';

type Dialog =
  | { mode: 'create' }
  | { mode: 'quota' }
  | { mode: 'reset'; user: AdminUser }
  | { mode: 'detail'; user: AdminUser };

export default function Users() {
  const groups = useResource(admin.listGroups);
  const filters = useQuery({ sort: 'created_at', order: 'desc' });
  const source = useResource(admin.listUsers, filters.params);
  const groupList = useKeepPrevious(groups.data);
  const initialUsers = useKeepPrevious(source.data);
  const { state, refreshUser, logout } = useApp();
  const [dialog, show] = useState<Dialog>();
  const [ids, setIds] = useState(() => new Set<string>());
  const { locale } = state;
  const en = isEnglish(locale);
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
  const skeletonColumns: TableSkeletonColumn[] = [
    { kind: 'check', width: '44px' },
    { label: en ? 'User' : '用户', kind: 'avatar-text' },
    { label: en ? 'Role / group' : '角色 / 用户组', kind: 'dual', width: '150px' },
    { label: en ? 'Status' : '状态', kind: 'badge', width: '96px' },
    { label: en ? 'Used / quota' : '已用 / 配额', kind: 'progress', width: '170px' },
    { label: registered + ' / ' + lastLogin, kind: 'dual', width: '175px' },
    { label: en ? 'Actions' : '操作', kind: 'actions', width: '110px', align: 'right' },
  ];
  if (!groupList && groups.error)
    return (
      <ErrorBar
        message={groups.error}
        retry={() => {
          groups.reload();
          if (source.error) source.reload();
        }}
      />
    );
  if (!initialUsers && source.error)
    return <ErrorBar message={source.error} retry={source.reload} />;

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
  const options = Object.fromEntries((groupList ?? []).map((g) => [g.id, g.name]));
  const selected = [...ids];
  const loadingInitial = !groupList || !initialUsers;
  return (
    <>
      <div className="adm-actions">
        <button
          className="adm-primary"
          disabled={loadingInitial}
          onClick={() => show({ mode: 'create' })}
        >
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
        {loadingInitial ? (
          <TableSkeleton variant="admin" bordered={false} rows={10} columns={skeletonColumns} />
        ) : (
          <>
            {ids.size > 0 && (
              <Batch
                ids={selected}
                groups={options}
                self={state.user.id}
                clear={clear}
                done={done}
              />
            )}
            <Results
              filters={filters}
              source={source}
              fallback={
                <TableSkeleton
                  variant="admin"
                  bordered={false}
                  rows={10}
                  columns={skeletonColumns}
                />
              }
            >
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
                          if (el)
                            el.indeterminate = !el.checked && items.some((u) => ids.has(u.id));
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
                      <tr key={u.id} data-selected={ids.has(u.id) || undefined}>
                        <td>
                          <input
                            type="checkbox"
                            aria-label={(en ? 'Select ' : '选择 ') + u.name}
                            checked={ids.has(u.id)}
                            onChange={(e) => select([u], e.target.checked)}
                          />
                        </td>
                        <td className="adm-account-wide">
                          <button
                            type="button"
                            className="adm-user-open"
                            onClick={() => show({ mode: 'detail', user: u })}
                          >
                            {u.name}
                          </button>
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
                              onClick={() => show({ mode: 'detail', user: u })}
                            >
                              {en ? 'Manage' : '管理'}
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
          </>
        )}
      </div>

      {dialog?.mode === 'create' && (
        <Editor
          title={createUser}
          close={close}
          done={done}
          save={(data) => {
            const group_id = value(data, 'group_id');
            const quota_limit_bytes = value(data, 'quota_limit_bytes');
            return admin.createUser({
              email: value(data, 'email'),
              name: value(data, 'name'),
              password: String(data.get('password')),
              role: value(data, 'role') as AdminUser['role'],
              bio: value(data, 'bio'),
              ...(group_id ? { group_id } : {}),
              ...(quota_limit_bytes ? { quota_limit_bytes } : {}),
            });
          }}
        >
          <Input name="name" label={en ? 'Name' : '姓名'} required maxLength={120} />
          <Input name="email" label={en ? 'Email' : '邮箱'} type="email" required maxLength={254} />
          <Input
            type="password"
            autoComplete="new-password"
            name="password"
            label={en ? 'Initial password' : '初始密码'}
            required
            minLength={8}
          />
          <Choice name="role" label={en ? 'Role' : '角色'} items={roles} initial="user" />
          <Choice
            name="group_id"
            label={en ? 'Group' : '用户组'}
            items={options}
            optional={en ? 'Default signup group' : '注册默认组'}
          />
          <Size
            label={en ? 'Storage quota' : '容量配额'}
            name="quota_limit_bytes"
            required={false}
            placeholder={en ? 'Use group quota' : '沿用组配额'}
          />
          <Area name="bio" label={en ? 'Bio' : '个人简介'} />
        </Editor>
      )}
      {dialog?.mode === 'detail' && (
        <UserDetail
          user={dialog.user}
          groups={options}
          close={close}
          done={done}
          onDeleted={() => {
            if (dialog.user.id === state.user.id) void logout();
            else done();
          }}
          self={dialog.user.id === state.user.id}
          onPassword={() => show({ mode: 'reset', user: dialog.user })}
        />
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
      {dialog?.mode === 'quota' && <Quota ids={selected} close={close} done={done} />}
    </>
  );
}

function Batch({
  ids,
  groups,
  self,
  clear,
  done,
}: {
  ids: string[];
  groups: Record<string, string>;
  self?: string;
  clear: () => void;
  done: () => void;
}) {
  const { state, toast } = useApp();
  const en = isEnglish(state.locale);
  const [group, setGroup] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const targets = ids.filter((id) => id !== self);

  async function batch(action: 'enable' | 'disable' | 'delete' | 'set_group' | 'calibrate_quota') {
    if (!targets.length) return;
    setBusy(true);
    setError('');
    try {
      const result = await admin.batchUsers({
        user_ids: targets,
        action,
        ...(action === 'set_group' ? { group_id: group } : {}),
      });
      toast(
        result.failed.length
          ? en
            ? `${result.affected} updated, ${result.failed.length} failed`
            : `已更新 ${result.affected} 项，${result.failed.length} 项失败`
          : en
            ? `${result.affected} updated`
            : `已更新 ${result.affected} 个账户`,
        result.failed.length ? 'error' : 'success',
      );
      done();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="adm-batch">
      <div className="adm-batch-head">
        <Users2 size={16} aria-hidden="true" />
        <strong>{en ? `${ids.length} selected` : `已选 ${ids.length} 人`}</strong>
        <button className="adm-link" onClick={clear}>
          {en ? 'Clear selection' : '清空选择'}
        </button>
      </div>
      <div className="adm-batch-actions">
        <div className="adm-batch-group">
          <Picker
            label={en ? 'Move to group' : '修改用户组'}
            value={group}
            options={{ '': en ? 'Choose a group' : '选择用户组', ...groups }}
            onChange={setGroup}
          />
          <button
            type="button"
            className="adm-secondary"
            disabled={busy || !group || !targets.length}
            onClick={() => void batch('set_group')}
          >
            {en ? 'Apply group' : '应用用户组'}
          </button>
        </div>
        <button
          type="button"
          className="adm-secondary"
          disabled={busy || !targets.length}
          onClick={() => void batch('enable')}
        >
          {en ? 'Enable' : '批量启用'}
        </button>
        <button
          type="button"
          className="adm-secondary"
          disabled={busy || !targets.length}
          onClick={() => void batch('disable')}
        >
          {en ? 'Disable' : '批量禁用'}
        </button>
        <button
          type="button"
          className="adm-secondary"
          disabled={busy || !targets.length}
          onClick={() => void batch('calibrate_quota')}
        >
          {en ? 'Calibrate storage' : '批量校准空间'}
        </button>
        <Action
          label={en ? 'Delete selected' : '批量删除'}
          disabled={busy || !targets.length}
          confirm={
            <span>
              {en
                ? `Permanently delete ${targets.length} accounts with their files and shares?`
                : `永久删除 ${targets.length} 个账户及其文件和分享？`}
            </span>
          }
          action={() => batch('delete')}
          done={() => done()}
          message=""
        />
      </div>
      <ErrorBar message={error} />
    </div>
  );
}

function Avatar({
  user,
  size = 56,
}: {
  user: { name: string; avatarText: string; avatarBg: string; avatarUrl?: string; email: string };
  size?: number;
}) {
  return user.avatarUrl ? (
    <img
      className="adm-user-avatar"
      src={user.avatarUrl}
      alt=""
      width={size}
      height={size}
      decoding="async"
    />
  ) : (
    <span
      className="adm-user-avatar"
      aria-hidden="true"
      style={{ width: size, height: size, background: user.avatarBg, fontSize: size / 2.6 }}
    >
      {user.avatarText || user.name.slice(0, 2).toUpperCase()}
    </span>
  );
}

function UserDetail({
  user,
  groups,
  close,
  done,
  onDeleted,
  self,
  onPassword,
}: {
  user: AdminUser;
  groups: Record<string, string>;
  close: () => void;
  done: () => void;
  onDeleted: () => void;
  self: boolean;
  onPassword: () => void;
}) {
  const { state, toast, goAdmin, refreshUser } = useApp();
  const en = isEnglish(state.locale);
  // useResource re-runs whenever the loader identity changes, so memoize it.
  const load = useCallback(() => admin.getUser(user.id), [user.id]);
  const detail = useResource(load);
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');
  const picker = useRef<HTMLInputElement>(null);
  // null means "not changed here", so a reloaded profile still wins.
  const [avatarOverride, setAvatarOverride] = useState<string | null>(null);
  const avatarUrl = avatarOverride ?? detail.data?.avatar_url ?? user.avatar_url ?? '';

  const roles = en
    ? { user: 'User', operator: 'Operator', admin: 'Administrator' }
    : { user: '普通用户', operator: '运维人员', admin: '管理员' };

  async function act(action: () => Promise<unknown>, message: string) {
    setBusy(message);
    setError('');
    try {
      await action();
      toast(message, 'success');
      detail.reload();
      done();
      void refreshUser();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy('');
    }
  }

  async function uploadAvatar(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    setBusy('avatar');
    setError('');
    try {
      const updated = await admin.uploadUserAvatar(user.id, file);
      setAvatarOverride(updated.avatar_url ?? '');
      toast(en ? 'Avatar updated' : '头像已更新', 'success');
      detail.reload();
      done();
      void refreshUser();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy('');
    }
  }

  async function removeAvatar() {
    setBusy('avatar');
    setError('');
    try {
      await admin.deleteUserAvatar(user.id);
      setAvatarOverride('');
      toast(en ? 'Avatar removed' : '头像已移除', 'success');
      detail.reload();
      done();
      void refreshUser();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy('');
    }
  }

  const data = detail.data;
  const shown = data ?? user;
  const quotaPercent =
    Number(shown.quota_limit_bytes) > 0
      ? Math.min(100, (Number(shown.quota_used_bytes) / Number(shown.quota_limit_bytes)) * 100)
      : 0;

  return (
    <Modal title={en ? 'User details' : '用户详情'} close={close} busy={!!busy}>
      <div className="adm-user-head">
        <Avatar
          user={{ ...shown, avatarText: shown.avatar_text, avatarBg: shown.avatar_bg, avatarUrl }}
        />
        <div className="adm-user-head-body">
          <strong>{shown.name}</strong>
          <small>{shown.email}</small>
          <div className="adm-user-badges">
            <Badge tone={shown.status === 'active' ? 'success' : 'warn'}>
              {shown.status === 'active' ? (en ? 'Active' : '已启用') : en ? 'Disabled' : '已禁用'}
            </Badge>
            <Badge>{roles[shown.role]}</Badge>
            <Badge tone={shown.two_fa_enabled ? 'success' : 'info'}>
              {shown.two_fa_enabled
                ? en
                  ? '2FA on'
                  : '已开启二步验证'
                : en
                  ? '2FA off'
                  : '未开启二步验证'}
            </Badge>
          </div>
        </div>
        <div className="adm-user-head-actions">
          <input
            ref={picker}
            type="file"
            accept="image/png,image/jpeg,image/webp"
            hidden
            onChange={(e) => void uploadAvatar(e)}
          />
          <button
            type="button"
            className="adm-secondary"
            disabled={!!busy}
            onClick={() => picker.current?.click()}
          >
            {en ? 'Upload avatar' : '上传头像'}
          </button>
          <button
            type="button"
            className="adm-link"
            disabled={!!busy || !avatarUrl}
            onClick={() => void removeAvatar()}
          >
            {en ? 'Remove' : '移除头像'}
          </button>
        </div>
      </div>

      <div className="adm-user-meta">
        <button
          type="button"
          className="adm-user-uid"
          title={en ? 'Copy UID' : '复制 UID'}
          onClick={() => {
            void navigator.clipboard?.writeText(shown.id);
            toast(en ? 'UID copied' : '已复制 UID', 'success');
          }}
        >
          <Copy size={13} aria-hidden="true" />
          <span>UID {shown.id}</span>
        </button>
        <button
          type="button"
          className="adm-secondary"
          onClick={() => {
            close();
            goAdmin('/admin/files?owner_id=' + encodeURIComponent(shown.id));
          }}
        >
          <FolderOpen size={15} />
          {en ? 'Open user files' : '打开用户文件'}
        </button>
      </div>

      <ErrorBar message={error || detail.error} retry={detail.reload} />

      <div className="adm-user-stats">
        <div>
          <small>{en ? 'Storage used' : '已用空间'}</small>
          <strong>{bytes(shown.quota_used_bytes, state.locale)}</strong>
          <span className="adm-user-quota" aria-hidden="true">
            <span style={{ width: quotaPercent + '%' }} />
          </span>
          <small>
            {en ? 'of' : '共'} {bytes(shown.quota_limit_bytes, state.locale)}
          </small>
        </div>
        <div>
          <small>{en ? 'Files' : '文件数'}</small>
          <strong>{data ? data.file_count : '—'}</strong>
        </div>
        <div>
          <small>{en ? 'Shares' : '分享数'}</small>
          <strong>{data ? data.share_count : '—'}</strong>
        </div>
        <div>
          <small>{en ? 'Active sessions' : '活跃会话'}</small>
          <strong>{data ? data.active_session_count : '—'}</strong>
        </div>
        <div>
          <small>{en ? 'Points' : '积分余额'}</small>
          <strong>{data ? data.points_balance : '—'}</strong>
        </div>
      </div>

      <Editor
        submit={en ? 'Save changes' : '保存修改'}
        save={async (d) => {
          const body = {
            email: value(d, 'email'),
            name: value(d, 'name'),
            bio: value(d, 'bio'),
            status: value(d, 'status') as AdminUser['status'],
            role: value(d, 'role') as AdminUser['role'],
            group_id: value(d, 'group_id'),
            quota_limit_bytes: value(d, 'quota_limit_bytes'),
          };
          const password = String(d.get('new_password') || '');
          const delta = value(d, 'points_delta');
          const reason = value(d, 'points_reason');
          const patch = changed(shown, body);
          if (password) Object.assign(patch, { password });
          if (delta) Object.assign(patch, { points_delta: Number(delta), points_reason: reason });
          if (!Object.keys(patch).length) {
            toast(en ? 'No changes to save' : '未修改任何内容');
            return false;
          }
          await admin.updateUser(shown.id, patch);
          detail.reload();
          done();
          void refreshUser();
          if (self) void refreshUser();
        }}
        done={() => undefined}
      >
        <Input name="name" label={en ? 'Name' : '姓名'} defaultValue={shown.name} required />
        <Input
          name="email"
          label={en ? 'Email' : '邮箱'}
          type="email"
          defaultValue={shown.email}
          required
        />
        <Area name="bio" label={en ? 'Bio' : '个人简介'} initial={shown.bio} />
        <Choice
          name="status"
          label={en ? 'Status' : '状态'}
          items={
            en
              ? { active: 'Active', disabled: 'Disabled' }
              : { active: '已启用', disabled: '已禁用' }
          }
          initial={shown.status}
        />
        <Choice name="role" label={en ? 'Role' : '角色'} items={roles} initial={shown.role} />
        <Choice
          name="group_id"
          label={en ? 'Group' : '用户组'}
          items={groups}
          initial={shown.group_id}
        />
        <Size
          name="quota_limit_bytes"
          label={en ? 'Quota limit' : '容量配额'}
          initial={shown.quota_limit_bytes}
        />
        <Input
          name="new_password"
          type="password"
          autoComplete="new-password"
          minLength={8}
          label={en ? 'New password' : '新密码'}
          placeholder={en ? 'Leave blank to keep' : '留空保持不变'}
        />
        <Input
          name="points_delta"
          type="number"
          label={en ? 'Points adjustment' : '积分调整'}
          placeholder="0"
        />
        <Input
          name="points_reason"
          label={en ? 'Adjustment reason' : '积分调整原因'}
          placeholder={en ? 'Shown in points history' : '记录在积分明细中'}
        />
      </Editor>

      <div className="adm-user-security">
        <h3>{en ? 'Security' : '安全'}</h3>
        <div className="adm-user-actions-row">
          <button
            type="button"
            className="adm-secondary"
            disabled={!!busy || !shown.two_fa_enabled}
            onClick={() =>
              void act(
                () => admin.disableUserMFA(shown.id),
                en ? 'Two-step verification disabled' : '已关闭二步验证',
              )
            }
          >
            <ShieldOff size={15} />
            {en ? 'Disable 2FA' : '关闭二步验证'}
          </button>
          <button
            type="button"
            className="adm-secondary"
            disabled={!!busy}
            onClick={() =>
              void act(
                () => admin.revokeUserSessions(shown.id),
                en ? 'All sessions signed out' : '已强制全部下线',
              )
            }
          >
            <Eye size={15} />
            {en ? 'Sign out everywhere' : '强制全部下线'}
          </button>
          <button type="button" className="adm-secondary" disabled={!!busy} onClick={onPassword}>
            {en ? 'Reset password' : '重置密码'}
          </button>
          <button
            type="button"
            className="adm-secondary"
            disabled={!!busy}
            onClick={() =>
              void act(
                () => admin.calibrateUserQuota(shown.id),
                en ? 'Storage usage recalculated' : '存储空间已重新校准',
              )
            }
          >
            {en ? 'Calibrate storage' : '校准存储空间'}
          </button>
        </div>
        {data?.identities.length ? (
          <>
            <h3>{en ? 'Linked accounts' : '已绑定账号'}</h3>
            <ul className="adm-user-identities">
              {data.identities.map((identity) => (
                <li key={identity.id}>
                  <strong>{identity.provider_key}</strong>
                  <span>{identity.email || identity.display_name || identity.subject}</span>
                  <small>{when(identity.created_at, state.locale)}</small>
                </li>
              ))}
            </ul>
          </>
        ) : null}
        <h3>{en ? 'Metadata' : '账户信息'}</h3>
        <dl className="adm-user-facts">
          <div>
            <dt>{en ? 'Created' : '注册时间'}</dt>
            <dd>{when(shown.created_at, state.locale)}</dd>
          </div>
          <div>
            <dt>{en ? 'Last login' : '最后登录'}</dt>
            <dd>{when(shown.last_login_at, state.locale)}</dd>
          </div>
          <div>
            <dt>{en ? 'Last IP' : '最后登录 IP'}</dt>
            <dd>{shown.last_ip || '—'}</dd>
          </div>
          <div>
            <dt>{en ? 'Reserved' : '已预留'}</dt>
            <dd>{bytes(shown.quota_reserved_bytes, state.locale)}</dd>
          </div>
        </dl>
        <Action
          label={en ? 'Delete user' : '删除用户'}
          disabled={busy === 'delete'}
          confirm={
            en
              ? `Permanently delete the account, files and shares for ${shown.email}? This cannot be undone.`
              : `永久删除 ${shown.email} 的账户、文件和分享？此操作无法撤销。`
          }
          action={() => admin.deleteUser(shown.id)}
          message={en ? 'User deleted' : '已删除用户'}
          done={onDeleted}
        />
      </div>
    </Modal>
  );
}

function Quota({ ids, close, done }: { ids: string[]; close: () => void; done: () => void }) {
  const [preview, setPreview] = useState<QuotaPreview>();
  const {
    toast,
    state: { locale },
  } = useApp();
  const en = isEnglish(locale);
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
