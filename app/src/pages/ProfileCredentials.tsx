import { useMemo, useRef, useState } from 'react';
import { Folder, FolderSync, KeyRound } from 'lucide-react';
import { api, apiUrl, type DAVAccount, type PersonalToken } from '../lib/api';
import { useApp } from '../lib/store';
import { expiry, useAction, useResource, value, when } from '../lib/resources';
import { CopyButton, CopyValue, Notice, Popup } from '../components/ui/Common';
import Select from '../components/ui/Select';
import Pagination from '../components/ui/Pagination';
import FolderPicker from '../components/files/FolderPicker';
import {
  ProfileConfirm,
  ProfileEmpty,
  ProfileReadout,
  ProfileTools,
  usePagedList,
} from './ProfileShared';
import { isNonChineseLocale } from '../lib/appearance';

type TokenState = 'active' | 'expired' | 'revoked';

function tokenState(token: PersonalToken, now: number): TokenState {
  if (token.revoked_at) return 'revoked';
  if (token.expires_at && Date.parse(token.expires_at) <= now) return 'expired';
  return 'active';
}

function isFolderScope(scope: string) {
  return scope === 'folder_list' || scope === 'folder_read';
}

function Credential({
  kind,
  secret,
  username,
}: {
  kind: 'token' | 'dav';
  secret: string;
  username?: string;
}) {
  const { state, closeModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  const zh = {
    tokenTitle: 'API Token 已创建',
    davTitle: 'WebDAV 账号已创建',
    username: '用户名',
    password: '密码',
    onceToken: 'Token 仅显示一次，请在关闭前复制保存。',
    oncePassword: '密码仅显示一次，请在关闭前复制保存。',
    close: '已保存，关闭',
  };
  const eng: typeof zh = {
    tokenTitle: 'API token created',
    davTitle: 'WebDAV account created',
    username: 'Username',
    password: 'Password',
    onceToken: "Copy and save this token now. It won't be shown again.",
    oncePassword: "Copy and save this password now. It won't be shown again.",
    close: 'Saved, close',
  };
  const c = en ? eng : zh;
  return (
    <Popup title={kind === 'dav' ? c.davTitle : c.tokenTitle}>
      {kind === 'dav' && username ? (
        <>
          <small>{c.username}</small>
          <CopyValue text={username} />
          <small>{c.password}</small>
        </>
      ) : null}
      <p>{kind === 'dav' ? c.oncePassword : c.onceToken}</p>
      <CopyValue text={secret} />
      <button type="button" className="mp-button" onClick={closeModal}>
        {c.close}
      </button>
    </Popup>
  );
}

export function Tokens() {
  const { state, openModal } = useApp();
  const { locale } = state;
  const en = isNonChineseLocale(locale);
  const zh = {
    createTitle: '创建 API Token',
    name: '名称',
    namePlaceholder: '例如：备份脚本',
    scope: '权限',
    scopeRead: '只读',
    scopeWrite: '读写',
    scopeFolderList: '仅列出指定文件夹',
    scopeFolderRead: '读取指定文件夹',
    scopeUnknown: '其他权限',
    folderHintList: '仅列出所选目录中的条目，不读取文件内容。',
    folderHintRead: '可列出、预览和下载所选目录中的文件。',
    folderLabel: '授权目录',
    folderPickHint: '请选择根目录以外的文件夹',
    folderSelected: (name: string) => `已选择文件夹：${name}`,
    folderUnknown: '所选文件夹',
    folderRequired: '请选择授权文件夹',
    folderUnavailable: '目录不可用',
    startRequest: '起始请求',
    copy: '复制',
    expiry: '到期时间（可选）',
    create: '创建 Token',
    listTitle: '个人 API Token',
    search: '搜索名称、前缀或授权目录',
    statusLabel: '令牌状态',
    allStatuses: '全部状态',
    active: '有效',
    expired: '已过期',
    revoked: '已吊销',
    activeStatus: '有效',
    expiredStatus: '已过期',
    revokedStatus: '已吊销',
    createdAt: (time: string) => `创建于 ${time}`,
    expiresAt: (time: string) => `${time} 到期`,
    expiredAt: (time: string) => `已于 ${time} 过期`,
    noExpiry: '长期有效',
    lastUsed: (time: string) => `上次使用 ${time}`,
    neverUsed: '尚未使用',
    revoke: '吊销',
    revokeTitle: '吊销 Token',
    revokeDetail: (name: string) => `吊销「${name}」后，使用此 Token 的应用将失去访问权限。`,
    revokedToast: 'Token 已吊销',
    noTokens: '尚未创建 API Token',
    noMatching: '没有匹配的 API Token',
    clearFilters: '清除筛选',
  };
  const eng: typeof zh = {
    createTitle: 'Create API token',
    name: 'Name',
    namePlaceholder: 'For example: backup script',
    scope: 'Scope',
    scopeRead: 'Read only',
    scopeWrite: 'Read and write',
    scopeFolderList: 'List one folder',
    scopeFolderRead: 'Read one folder',
    scopeUnknown: 'Other scope',
    folderHintList: 'Lists entries in the selected folder without reading file contents.',
    folderHintRead: 'Lists, previews, and downloads files in the selected folder.',
    folderLabel: 'Authorized folder',
    folderPickHint: 'Select a folder other than the root folder',
    folderSelected: (name) => `Selected folder: ${name}`,
    folderUnknown: 'Selected folder',
    folderRequired: 'Select a folder to authorize',
    folderUnavailable: 'Folder unavailable',
    startRequest: 'Start request',
    copy: 'Copy',
    expiry: 'Expiry (optional)',
    create: 'Create token',
    listTitle: 'Personal API tokens',
    search: 'Search name, prefix, or folder',
    statusLabel: 'Token status',
    allStatuses: 'All statuses',
    active: 'Active',
    expired: 'Expired',
    revoked: 'Revoked',
    activeStatus: 'Active',
    expiredStatus: 'Expired',
    revokedStatus: 'Revoked',
    createdAt: (time) => `Created ${time}`,
    expiresAt: (time) => `Expires ${time}`,
    expiredAt: (time) => `Expired ${time}`,
    noExpiry: 'No expiry',
    lastUsed: (time) => `Last used ${time}`,
    neverUsed: 'Never used',
    revoke: 'Revoke',
    revokeTitle: 'Revoke token',
    revokeDetail: (name) => `Apps using “${name}” will lose access.`,
    revokedToast: 'Token revoked',
    noTokens: 'No API tokens yet',
    noMatching: 'No matching API tokens',
    clearFilters: 'Clear filters',
  };
  const c = en ? eng : zh;
  const list = useResource(api.auth.tokens.list);
  const [last, setLast] = useState<PersonalToken[]>([]);
  if (list.data && list.data !== last) setLast(list.data);
  const base = list.data ?? last;
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const [scope, setScope] = useState<PersonalToken['scope']>('read');
  const [folderId, setFolderId] = useState('');
  const [folderName, setFolderName] = useState('');
  const [now] = useState(Date.now);
  const folderScope = isFolderScope(scope);
  const folderReady = !folderScope || (Boolean(folderId) && folderId !== 'root');
  const scopeLabel = (value: string) => {
    if (value === 'read') return c.scopeRead;
    if (value === 'write') return c.scopeWrite;
    if (value === 'folder_list') return c.scopeFolderList;
    if (value === 'folder_read') return c.scopeFolderRead;
    return c.scopeUnknown;
  };
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return base.filter((token) => {
      if (status !== 'all' && tokenState(token, now) !== status) return false;
      if (!q) return true;
      const scopeText =
        token.scope === 'read'
          ? en
            ? 'read only'
            : '只读'
          : token.scope === 'write'
            ? en
              ? 'read write'
              : '读写'
            : token.scope === 'folder_list'
              ? en
                ? 'list one folder'
                : '仅列出指定文件夹'
              : token.scope === 'folder_read'
                ? en
                  ? 'read one folder'
                  : '读取指定文件夹'
                : '';
      return `${token.name} ${token.token_prefix} ${scopeText} ${token.scope} ${token.folder_name ?? ''}`
        .toLowerCase()
        .includes(q);
    });
  }, [base, search, status, en, now]);
  const title = useRef<HTMLHeadingElement>(null);
  const paged = usePagedList(filtered, 10, search + '|' + status, title);
  const a = useAction();
  return (
    <>
      <form
        id="profile-token-form"
        className="mp-panel"
        onSubmit={(e) => {
          e.preventDefault();
          const form = e.currentTarget;
          const data = new FormData(form);
          void a.run(async () => {
            if (folderScope && !folderReady) throw Error(c.folderRequired);
            const name = value(data, 'name');
            const expires_at = expiry(data);
            const created = await api.auth.tokens.create(
              folderScope
                ? { name, scope, folder_id: folderId, expires_at }
                : { name, scope, expires_at },
            );
            form.reset();
            setScope('read');
            setFolderId('');
            setFolderName('');
            setSearch('');
            setStatus('all');
            paged.setPage(1);
            openModal(<Credential kind="token" secret={created.token} />);
            list.reload();
          }, '');
        }}
      >
        <h2 className="mp-row">
          <KeyRound size={18} />
          {c.createTitle}
        </h2>
        <div className="mp-grid profile-credential-form-grid">
          <label className="mp-field">
            {c.name}
            <input
              id="profile-token-name"
              required
              name="name"
              maxLength={120}
              placeholder={c.namePlaceholder}
            />
          </label>
          <label className="mp-field">
            {c.scope}
            <Select
              label={c.scope}
              name="scope"
              value={scope}
              options={{
                read: c.scopeRead,
                write: c.scopeWrite,
                folder_list: c.scopeFolderList,
                folder_read: c.scopeFolderRead,
              }}
              onChange={(next) => {
                const selected = next as PersonalToken['scope'];
                setScope(selected);
                if (!isFolderScope(selected)) {
                  setFolderId('');
                  setFolderName('');
                }
              }}
            />
            {folderScope && (
              <small className="profile-field-hint">
                {scope === 'folder_list' ? c.folderHintList : c.folderHintRead}
              </small>
            )}
          </label>
          <label className="mp-field">
            {c.expiry}
            <input type="datetime-local" name="expires_at" />
          </label>
        </div>
        {folderScope && (
          <div className="mp-field">
            <span>{c.folderLabel}</span>
            <FolderPicker
              value={folderId || 'root'}
              onChange={(id, name) => {
                if (!id || id === 'root') {
                  setFolderId('');
                  setFolderName('');
                  return;
                }
                setFolderId(id);
                setFolderName(name);
              }}
            />
            <small className="profile-field-hint">
              {folderId ? c.folderSelected(folderName || c.folderUnknown) : c.folderPickHint}
            </small>
          </div>
        )}
        <Notice error={a.error} />
        <div className="mp-end">
          <button id="profile-token-create" className="mp-button" disabled={a.busy || !folderReady}>
            {c.create}
          </button>
        </div>
      </form>
      <section className="mp-panel" data-profile-section="tokens">
        <h2 ref={title} className="scroll-mt-4">
          {c.listTitle}
        </h2>
        <ProfileTools
          searchLabel={c.search}
          search={search}
          onSearch={setSearch}
          statusLabel={c.statusLabel}
          status={status}
          statusOptions={{
            all: c.allStatuses,
            active: c.active,
            expired: c.expired,
            revoked: c.revoked,
          }}
          onStatus={setStatus}
          disabled={a.busy}
        />
        <ProfileReadout source={list}>
          {() =>
            paged.total ? (
              <>
                {paged.items.map((t) => {
                  const st = tokenState(t, now);
                  const folderScoped = isFolderScope(t.scope);
                  const authorizedName = t.folder_name?.trim() ?? '';
                  const folderAvailable = Boolean(t.folder_id && authorizedName);
                  const startPath =
                    folderScoped && folderAvailable && t.folder_id
                      ? `/api/v1/files?parent_id=${encodeURIComponent(t.folder_id)}`
                      : '';
                  const expiresText = !t.expires_at
                    ? c.noExpiry
                    : st === 'expired'
                      ? c.expiredAt(when(t.expires_at, locale))
                      : c.expiresAt(when(t.expires_at, locale));
                  return (
                    <div
                      className="profile-item profile-token"
                      data-token-status={st}
                      data-token-folder={
                        folderScoped ? (folderAvailable ? 'available' : 'unavailable') : undefined
                      }
                      key={t.id}
                    >
                      <div className="profile-item-main">
                        <div className="profile-item-title">
                          <KeyRound size={16} className="shrink-0 text-[var(--md-primary)]" />
                          <h3>{t.name}</h3>
                          <span className="mp-pill md-container">{scopeLabel(t.scope)}</span>
                          <span
                            className={
                              'mp-pill ' +
                              (st === 'active'
                                ? 'mp-status-success'
                                : st === 'expired'
                                  ? 'mp-status-warn'
                                  : 'mp-status-error')
                            }
                          >
                            {st === 'active'
                              ? c.activeStatus
                              : st === 'expired'
                                ? c.expiredStatus
                                : c.revokedStatus}
                          </span>
                        </div>
                        {folderScoped && (
                          <div className="profile-meta">
                            {folderAvailable ? (
                              <span>
                                <Folder size={12} />
                                {c.folderLabel}: {authorizedName}
                              </span>
                            ) : (
                              <span className="profile-warn-text">
                                <Folder size={12} />
                                {c.folderLabel}: {c.folderUnavailable}
                              </span>
                            )}
                          </div>
                        )}
                        {startPath && (
                          <div className="profile-request">
                            <span className="profile-request-label">{c.startRequest}</span>
                            <code className="profile-code profile-request-path">{startPath}</code>
                            <CopyButton text={startPath} label={c.copy} />
                          </div>
                        )}
                        <div className="profile-meta">
                          {t.token_prefix ? (
                            <code className="profile-code">{t.token_prefix}…</code>
                          ) : null}
                          <span>{c.createdAt(when(t.created_at, locale))}</span>
                          <span>{expiresText}</span>
                        </div>
                        <div className="profile-meta">
                          <span>
                            {t.last_used_at
                              ? c.lastUsed(when(t.last_used_at, locale))
                              : c.neverUsed}
                          </span>
                        </div>
                      </div>
                      {st === 'active' && (
                        <div className="profile-item-actions">
                          <button
                            type="button"
                            className="mp-danger"
                            onClick={() =>
                              openModal(
                                <ProfileConfirm
                                  title={c.revokeTitle}
                                  detail={c.revokeDetail(t.name)}
                                  confirmLabel={c.revoke}
                                  doneMessage={c.revokedToast}
                                  action={async () => {
                                    await api.auth.tokens.revoke(t.id);
                                    list.reload();
                                  }}
                                />,
                              )
                            }
                          >
                            {c.revoke}
                          </button>
                        </div>
                      )}
                    </div>
                  );
                })}
                <Pagination
                  page={paged.page}
                  pages={paged.pages}
                  total={paged.total}
                  onChange={paged.setPage}
                  disabled={a.busy}
                />
              </>
            ) : (
              <ProfileEmpty
                title={base.length ? c.noMatching : c.noTokens}
                action={
                  base.length ? (
                    <button
                      type="button"
                      className="mp-tonal"
                      onClick={() => {
                        setSearch('');
                        setStatus('all');
                      }}
                    >
                      {c.clearFilters}
                    </button>
                  ) : undefined
                }
              />
            )
          }
        </ProfileReadout>
      </section>
    </>
  );
}

export function Accounts() {
  const { state, openModal } = useApp();
  const { locale } = state;
  const en = isNonChineseLocale(locale);
  const zh = {
    addressTitle: 'WebDAV 挂载地址',
    accountsTitle: '挂载账号',
    newAccount: '新建账号',
    search: '搜索名称、用户名或目录',
    statusLabel: '账号状态',
    allStatuses: '全部状态',
    enabled: '已启用',
    disabled: '已停用',
    enabledStatus: '已启用',
    disabledStatus: '已停用',
    readOnly: '只读',
    readWrite: '读写',
    lastUsed: (time: string) => `上次使用 ${time}`,
    neverUsed: '尚未使用',
    createdAt: (time: string) => `创建于 ${time}`,
    edit: '编辑',
    delete: '删除',
    deleteTitle: '删除账号',
    deleteDetail: (name: string) => `删除「${name}」后，已挂载的客户端将断开连接。`,
    deleted: '账号已删除',
    enabledToast: '账号已启用',
    disabledToast: '账号已停用',
    noAccounts: '尚未创建挂载账号',
    noMatching: '没有匹配的挂载账号',
    clearFilters: '清除筛选',
  };
  const eng: typeof zh = {
    addressTitle: 'WebDAV endpoint',
    accountsTitle: 'WebDAV accounts',
    newAccount: 'New account',
    search: 'Search name, username, or path',
    statusLabel: 'Account status',
    allStatuses: 'All statuses',
    enabled: 'Enabled',
    disabled: 'Disabled',
    enabledStatus: 'Enabled',
    disabledStatus: 'Disabled',
    readOnly: 'Read only',
    readWrite: 'Read and write',
    lastUsed: (time) => `Last used ${time}`,
    neverUsed: 'Never used',
    createdAt: (time) => `Created ${time}`,
    edit: 'Edit',
    delete: 'Delete',
    deleteTitle: 'Delete account',
    deleteDetail: (name) => `Mounted clients using “${name}” will disconnect.`,
    deleted: 'Account deleted',
    enabledToast: 'Account enabled',
    disabledToast: 'Account disabled',
    noAccounts: 'No WebDAV accounts yet',
    noMatching: 'No matching WebDAV accounts',
    clearFilters: 'Clear filters',
  };
  const c = en ? eng : zh;
  const list = useResource(api.webdav.list);
  const [last, setLast] = useState<DAVAccount[]>([]);
  if (list.data && list.data !== last) setLast(list.data);
  const base = list.data ?? last;
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return base.filter((account) => {
      if (status === 'enabled' && !account.enabled) return false;
      if (status === 'disabled' && account.enabled) return false;
      if (!q) return true;
      const access = account.read_only ? (en ? 'read only' : '只读') : en ? 'read write' : '读写';
      return `${account.name} ${account.username} ${account.root_path} ${access}`
        .toLowerCase()
        .includes(q);
    });
  }, [base, search, status, en]);
  const title = useRef<HTMLHeadingElement>(null);
  const paged = usePagedList(filtered, 10, search + '|' + status, title);
  const a = useAction();
  const davUrl = new URL(apiUrl('/dav/'), window.location.href).href;
  function edit(account?: DAVAccount) {
    openModal(
      <DAVForm
        account={account}
        reload={() => {
          if (!account) {
            setSearch('');
            setStatus('all');
            paged.setPage(1);
          }
          list.reload();
        }}
      />,
    );
  }
  return (
    <>
      <section className="mp-panel">
        <h2>{c.addressTitle}</h2>
        <CopyValue text={davUrl} />
      </section>
      <section className="mp-panel" data-profile-section="dav">
        <div className="mp-split">
          <h2 ref={title} className="mp-row scroll-mt-4">
            <FolderSync size={18} />
            {c.accountsTitle}
          </h2>
          <button
            id="profile-dav-create"
            type="button"
            className="mp-button"
            onClick={() => edit()}
          >
            {c.newAccount}
          </button>
        </div>
        <ProfileTools
          searchLabel={c.search}
          search={search}
          onSearch={setSearch}
          statusLabel={c.statusLabel}
          status={status}
          statusOptions={{
            all: c.allStatuses,
            enabled: c.enabled,
            disabled: c.disabled,
          }}
          onStatus={setStatus}
          disabled={a.busy}
        />
        <Notice error={a.error} />
        <ProfileReadout source={list}>
          {() =>
            paged.total ? (
              <>
                {paged.items.map((t) => (
                  <div
                    className="profile-item"
                    data-dav-enabled={t.enabled ? 'true' : 'false'}
                    key={t.id}
                  >
                    <div className="profile-item-main">
                      <div className="profile-item-title">
                        <h3>{t.name}</h3>
                        <span
                          className={
                            'mp-pill ' + (t.enabled ? 'mp-status-success' : 'md-container')
                          }
                        >
                          {t.enabled ? c.enabledStatus : c.disabledStatus}
                        </span>
                        <span className="mp-pill md-container">
                          {t.read_only ? c.readOnly : c.readWrite}
                        </span>
                      </div>
                      <div className="profile-meta">
                        <span>
                          <code className="profile-code">{t.username}</code>
                        </span>
                        <span>
                          <code className="profile-code">{t.root_path || '/'}</code>
                        </span>
                      </div>
                      <div className="profile-meta">
                        <span>
                          {t.last_used_at ? c.lastUsed(when(t.last_used_at, locale)) : c.neverUsed}
                        </span>
                        <span>{c.createdAt(when(t.created_at, locale))}</span>
                      </div>
                    </div>
                    <div className="profile-item-actions">
                      <label className="mp-row profile-switch">
                        <input
                          className="md-switch"
                          type="checkbox"
                          checked={t.enabled}
                          disabled={a.busy}
                          onChange={() =>
                            void a.run(
                              () => api.webdav.update(t.id, { enabled: !t.enabled }),
                              t.enabled ? c.disabledToast : c.enabledToast,
                              list.reload,
                            )
                          }
                        />
                        {t.enabled ? c.enabledStatus : c.disabledStatus}
                      </label>
                      <button type="button" className="mp-text" onClick={() => edit(t)}>
                        {c.edit}
                      </button>
                      <button
                        type="button"
                        className="mp-danger"
                        onClick={() =>
                          openModal(
                            <ProfileConfirm
                              title={c.deleteTitle}
                              detail={c.deleteDetail(t.name)}
                              confirmLabel={c.delete}
                              doneMessage={c.deleted}
                              action={async () => {
                                await api.webdav.delete(t.id);
                                list.reload();
                              }}
                            />,
                          )
                        }
                      >
                        {c.delete}
                      </button>
                    </div>
                  </div>
                ))}
                <Pagination
                  page={paged.page}
                  pages={paged.pages}
                  total={paged.total}
                  onChange={paged.setPage}
                  disabled={a.busy}
                />
              </>
            ) : (
              <ProfileEmpty
                title={base.length ? c.noMatching : c.noAccounts}
                action={
                  base.length ? (
                    <button
                      type="button"
                      className="mp-tonal"
                      onClick={() => {
                        setSearch('');
                        setStatus('all');
                      }}
                    >
                      {c.clearFilters}
                    </button>
                  ) : undefined
                }
              />
            )
          }
        </ProfileReadout>
      </section>
    </>
  );
}

function DAVForm({ account, reload }: { account?: DAVAccount; reload: () => void }) {
  const { state, openModal, closeModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  const zh = {
    editTitle: '编辑 WebDAV 账号',
    newTitle: '新建 WebDAV 账号',
    name: '名称',
    username: '用户名',
    usernamePlaceholder: '留空自动生成',
    password: '密码',
    passwordPlaceholder: '自动生成，或输入至少 12 位强密码',
    root: '根目录',
    readOnly: '只读',
    enabled: '启用',
    save: '保存',
    create: '创建账号',
    updated: '账号已更新',
  };
  const eng: typeof zh = {
    editTitle: 'Edit WebDAV account',
    newTitle: 'New WebDAV account',
    name: 'Name',
    username: 'Username',
    usernamePlaceholder: 'Leave blank to generate',
    password: 'Password',
    passwordPlaceholder:
      'Generated automatically, or enter a strong password of at least 12 characters',
    root: 'Root folder',
    readOnly: 'Read only',
    enabled: 'Enabled',
    save: 'Save',
    create: 'Create account',
    updated: 'Account updated',
  };
  const c = en ? eng : zh;
  const a = useAction();
  return (
    <Popup title={account ? c.editTitle : c.newTitle}>
      <form
        id="profile-dav-form"
        className="mp-stack"
        onSubmit={(e) => {
          e.preventDefault();
          const f = new FormData(e.currentTarget);
          const body = {
            name: value(f, 'name'),
            root_path: value(f, 'root_path') || '/',
            read_only: f.has('read_only'),
            enabled: f.has('enabled'),
          };
          void a.run(
            async () => {
              if (account) {
                await api.webdav.update(account.id, body);
                closeModal();
                reload();
              } else {
                const created = await api.webdav.create({
                  ...body,
                  username: value(f, 'username') || undefined,
                  password: String(f.get('password') || '') || undefined,
                });
                openModal(
                  <Credential kind="dav" username={created.username} secret={created.password} />,
                );
                reload();
              }
            },
            account ? c.updated : '',
          );
        }}
      >
        <label className="mp-field">
          {c.name}
          <input id="profile-dav-name" name="name" defaultValue={account?.name} required />
        </label>
        {!account && (
          <>
            <label className="mp-field">
              {c.username}
              <input autoComplete="off" name="username" placeholder={c.usernamePlaceholder} />
            </label>
            <label className="mp-field">
              {c.password}
              <input
                name="password"
                type="password"
                autoComplete="new-password"
                minLength={12}
                placeholder={c.passwordPlaceholder}
              />
            </label>
          </>
        )}
        <label className="mp-field">
          {c.root}
          <input name="root_path" defaultValue={account?.root_path ?? '/'} required />
        </label>
        <div className="mp-split">
          <label className="mp-row profile-switch">
            <input
              name="read_only"
              type="checkbox"
              className="md-switch"
              defaultChecked={account?.read_only}
            />
            {c.readOnly}
          </label>
          <label className="mp-row profile-switch">
            <input
              name="enabled"
              type="checkbox"
              className="md-switch"
              defaultChecked={account?.enabled ?? true}
            />
            {c.enabled}
          </label>
        </div>
        <Notice error={a.error} />
        <button id="profile-dav-submit" className="mp-button" disabled={a.busy}>
          {account ? c.save : c.create}
        </button>
      </form>
    </Popup>
  );
}
