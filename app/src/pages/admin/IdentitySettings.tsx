import { useState } from 'react';
import { requestData, type OAuthLogin } from '../../lib/api';
import { useApp } from '../../lib/store';
import { CopyValue } from '../../components/ui/Common';
import Pagination, { usePagination } from '../../components/ui/Pagination';
import { useResource, value } from './data';
import { Area, Check, Choice, Editor, Input, PagedFields } from './forms';
import { Badge, Resource } from './ui';
import { loginStatus, linkedAccounts, keepSecret, settingsError } from './settingsFeedback';
import { isNonChineseLocale } from '../../lib/appearance';

const domainPath = '/api/v1/admin/settings/registration-domains';
export type DomainPolicy = {
  allow: string[];
  deny: string[];
  smtp_host: string;
  smtp_port: number;
  smtp_from: string;
  smtp_username: string;
  smtp_password_configured: boolean;
};
export const loadDomainPolicy = () => requestData<DomainPolicy>(domainPath);
const entries = (s: string) => s.split(/[\s,，]+/).filter(Boolean);
export function DomainSettingsCard({
  source,
}: {
  source: ReturnType<typeof useResource<DomainPolicy>>;
}) {
  const en = isNonChineseLocale(useApp().state.locale);
  return (
    <section className="adm-panel adm-box">
      <h2>{en ? 'Registration email domains' : '注册邮箱域名'}</h2>
      <Resource source={source} keepPrevious>
        {(p) => <DomainForm policy={p} reload={source.reload} />}
      </Resource>
    </section>
  );
}
export function DomainSettings() {
  const policy = useResource(loadDomainPolicy);
  return <DomainSettingsCard source={policy} />;
}

function DomainForm({ policy: p, reload }: { policy: DomainPolicy; reload: () => void }) {
  const en = isNonChineseLocale(useApp().state.locale);
  const [host, setHost] = useState(p.smtp_host);
  const [username, setUsername] = useState(p.smtp_username);
  const [hasPassword, setHasPassword] = useState(false);
  const keepPassword =
    p.smtp_password_configured &&
    host.trim() === p.smtp_host &&
    username.trim() === p.smtp_username;
  return (
    <Editor
      submit={en ? 'Save email settings' : '保存邮箱设置'}
      done={reload}
      save={async (d) => {
        await requestData(domainPath, {
          method: 'PUT',
          body: {
            allow: entries(value(d, 'allow')),
            deny: entries(value(d, 'deny')),
            smtp_host: value(d, 'smtp_host'),
            smtp_port: Number(d.get('smtp_port')),
            smtp_from: value(d, 'smtp_from'),
            smtp_username: value(d, 'smtp_username'),
            smtp_password: d.get('smtp_password') || undefined,
          },
        }).catch(settingsError(en));
      }}
    >
      <div>
        <Area
          name="allow"
          label={en ? 'Allowed domains' : '允许域名'}
          initial={p.allow.join('\n')}
        />
      </div>
      <div>
        <Area name="deny" label={en ? 'Blocked domains' : '拒绝域名'} initial={p.deny.join('\n')} />
      </div>
      <h2 className="wide mp-hairline-t">
        {en ? 'Email verification via SMTP' : '验证码发信服务'}
      </h2>
      <Input
        name="smtp_host"
        label={en ? 'SMTP host' : 'SMTP 主机'}
        placeholder="smtp.example.com"
        value={host}
        onChange={(e) => setHost(e.target.value)}
      />
      <Input
        name="smtp_port"
        label={en ? 'Port' : '端口'}
        type="number"
        min={1}
        max={65535}
        defaultValue={p.smtp_port}
      />
      <Input
        wide
        name="smtp_from"
        label={en ? 'Sender email' : '发件邮箱'}
        type="email"
        required={!!host.trim()}
        defaultValue={p.smtp_from}
      />
      <Input
        name="smtp_username"
        label={en ? 'SMTP username' : 'SMTP 用户名'}
        value={username}
        onChange={(e) => setUsername(e.target.value)}
        required={hasPassword}
        autoComplete="off"
      />
      <Input
        name="smtp_password"
        label={en ? 'SMTP password' : 'SMTP 密码'}
        type="password"
        autoComplete="new-password"
        required={!!username.trim() && !keepPassword}
        onChange={(e) => setHasPassword(!!e.target.value)}
        placeholder={keepPassword ? keepSecret(en) : ''}
      />
    </Editor>
  );
}

type Rule = { value: string; group_id: string };
type Mapping = {
  name_claim: string;
  email_claim: string;
  verified_claim: string;
  tenant_claim: string;
  allowed_tenants: string[];
  groups_claim: string;
  group_rules: Rule[];
};
type Instance = OAuthLogin & { issuer?: string; mapping?: Mapping };
type Groups = Record<string, string>;
const types = (en: boolean) => ({
  logto: 'Logto',
  oidc: 'OpenID Connect',
  qq: en ? 'QQ Connect' : 'QQ 互联',
});
type Kind = keyof ReturnType<typeof types>;
function kindOf(p: Instance): Kind {
  return p.provider_key === 'qq' ? 'qq' : p.provider_key.startsWith('logto') ? 'logto' : 'oidc';
}

export function IdentityInstances({
  items,
  groups,
  reload,
}: {
  items: Instance[];
  groups: Groups;
  reload: () => void;
}) {
  const en = isNonChineseLocale(useApp().state.locale);
  const labels = types(en);
  const [edit, setEdit] = useState<{ kind: Kind; initial?: Instance }>();
  const list = usePagination(items);
  return (
    <section className="adm-panel adm-box">
      <div className="adm-row">
        <h2 className="mr-auto">{en ? 'External identity providers' : '外部身份实例'}</h2>
        {(Object.keys(labels) as Kind[]).map((kind) =>
          kind === 'qq' && items.some((p) => p.provider_key === 'qq') ? null : (
            <button key={kind} className="adm-secondary" onClick={() => setEdit({ kind })}>
              {en ? 'Add ' : '添加 '}
              {labels[kind]}
            </button>
          ),
        )}
      </div>
      {list.items.map((p) => (
        <div className="adm-row mp-hairline-t pt-3" key={p.provider_key}>
          <div className="mr-auto min-w-0 break-all">
            <h3>{p.display_name}</h3>
            <small>
              {p.provider_key} / {linkedAccounts(p.connected_count, en)}
            </small>
          </div>
          <Badge tone={p.available ? 'success' : 'warn'}>{loginStatus(p, en)}</Badge>
          <button
            className="adm-secondary"
            onClick={() => setEdit({ kind: kindOf(p), initial: p })}
          >
            {en ? 'Edit' : '编辑'}
          </button>
        </div>
      ))}
      <Pagination page={list.page} pages={list.pages} total={list.total} onChange={list.setPage} />
      {edit && (
        <InstanceEditor
          {...edit}
          groups={groups}
          items={items}
          close={() => setEdit(undefined)}
          done={reload}
        />
      )}
    </section>
  );
}

function InstanceEditor({
  kind,
  initial: p,
  items,
  groups,
  close,
  done,
}: {
  kind: Kind;
  initial?: Instance;
  items: Instance[];
  groups: Groups;
  close: () => void;
  done: () => void;
}) {
  const { state, refreshBootstrap } = useApp();
  const en = isNonChineseLocale(state.locale);
  const label = types(en)[kind];
  const [displayName] = useState(p?.display_name ?? label);
  const qq = kind === 'qq',
    logto = kind === 'logto';
  const m = p?.mapping;
  const [rules, change] = useState(
    (m?.group_rules ?? []).map((rule, index) => ({ ...rule, id: index })),
  );
  const [key, setKey] = useState(
    p?.provider_key ?? (items.some((i) => i.provider_key === kind) ? kind + '-' : kind),
  );
  return (
    <Editor
      title={(p ? (en ? 'Edit ' : '编辑 ') : en ? 'Add ' : '添加 ') + label}
      done={done}
      close={close}
      save={async (d) => {
        if (!p && items.some((i) => i.provider_key === key))
          throw new Error(en ? 'This provider ID is already in use' : '实例标识已使用');
        const enabled = d.has('enabled');
        const mapping = qq
          ? undefined
          : {
              name_claim: value(d, 'name_claim'),
              email_claim: value(d, 'email_claim'),
              verified_claim: value(d, 'verified_claim'),
              tenant_claim: value(d, 'tenant_claim'),
              allowed_tenants: entries(value(d, 'allowed_tenants')),
              groups_claim: value(d, 'groups_claim'),
              group_rules: rules.map((r) => ({
                value: value(d, 'value_' + r.id),
                group_id: value(d, 'group_' + r.id),
              })),
            };
        await requestData('/api/v1/admin/settings/oauth-login/' + encodeURIComponent(key), {
          method: 'PATCH',
          body: {
            display_name: value(d, 'display_name'),
            enabled,
            client_id: value(d, 'client_id'),
            client_secret: d.get('client_secret') || undefined,
            issuer: qq || (p && !enabled) ? undefined : value(d, 'issuer'),
            mapping,
          },
        }).catch(settingsError(en));
        await refreshBootstrap();
      }}
    >
      <Input
        label={en ? 'Display name' : '显示名称'}
        name="display_name"
        defaultValue={displayName}
        required
      />
      <Check
        label={en ? 'Allow sign-in and account linking' : '允许登录与绑定'}
        name="enabled"
        initial={p?.enabled ?? false}
      />
      {!qq && (
        <Input
          name="provider_key"
          label={en ? 'Provider ID' : '实例标识'}
          value={key}
          readOnly={!!p}
          onChange={(e) => setKey(e.target.value)}
          required
          pattern={kind + '(-[a-z0-9][a-z0-9_\\-]{0,47})?'}
          placeholder={kind + '-work'}
        />
      )}
      {!qq && (
        <Input
          label={en ? 'Issuer URL' : '签发者地址 (Issuer)'}
          type="url"
          required
          name="issuer"
          readOnly={!!p}
          defaultValue={p?.issuer}
          placeholder={logto ? 'https://tenant.logto.app/oidc' : 'https://id.example.com'}
        />
      )}
      <Input
        name="client_id"
        label={qq ? 'App ID' : 'Client ID'}
        required
        defaultValue={p?.client_id}
      />
      <Input
        name="client_secret"
        label={qq ? 'App Key' : 'Client Secret'}
        type="password"
        autoComplete="new-password"
        required={!p?.secret_configured}
        placeholder={p?.secret_configured ? keepSecret(en) : ''}
      />
      {p && (
        <div className="wide">
          <small>{en ? 'Redirect URI' : '回调地址'}</small>
          <CopyValue text={p.redirect_uri} />
        </div>
      )}
      {!qq && (
        <>
          <h2 className="wide mp-hairline-t">{en ? 'User claims' : '用户字段'}</h2>
          <Input
            name="name_claim"
            label={en ? 'Name claim' : '昵称声明'}
            defaultValue={m?.name_claim ?? 'name'}
            required
          />
          <Input
            name="email_claim"
            label={en ? 'Email claim' : '邮箱声明'}
            defaultValue={m?.email_claim ?? 'email'}
            required
          />
          <Input
            name="verified_claim"
            label={en ? 'Email verification claim' : '邮箱验证声明'}
            defaultValue={m?.verified_claim ?? 'email_verified'}
            required
          />
          <Input
            name="tenant_claim"
            label={en ? 'Tenant claim' : '租户声明'}
            defaultValue={m?.tenant_claim ?? (logto ? 'organizations' : 'tid')}
            required
          />
          <Input
            wide
            name="allowed_tenants"
            label={en ? 'Allowed tenants' : '允许的租户'}
            placeholder={en ? 'Comma-separated tenant IDs' : '租户 ID，以逗号分隔'}
            defaultValue={m?.allowed_tenants?.join(', ')}
          />
          <h2 className="wide mp-hairline-t">{en ? 'Initial group assignment' : '初始用户组'}</h2>
          <Input
            label={en ? 'Groups claim' : '用户组声明'}
            name="groups_claim"
            defaultValue={m?.groups_claim ?? (logto ? 'roles' : 'groups')}
            required
          />
          <button
            className="adm-secondary self-end"
            type="button"
            onClick={() =>
              change([...rules, { value: '', group_id: '', id: (rules.at(-1)?.id ?? -1) + 1 }])
            }
          >
            {en ? 'Add mapping' : '添加映射'}
          </button>
          <PagedFields>
            {rules.map((r) => (
              <div key={r.id} className="wide grid items-end gap-3 sm:grid-cols-[1fr_1fr_auto]">
                <Input
                  label={en ? 'External group ID' : '外部组标识'}
                  name={'value_' + r.id}
                  defaultValue={r.value}
                  required
                />
                <Choice
                  label={en ? 'Local group' : '本地用户组'}
                  name={'group_' + r.id}
                  items={groups}
                  initial={r.group_id || 'grp-user'}
                />
                <button
                  type="button"
                  className="adm-secondary"
                  onClick={() => change(rules.filter((a) => a.id !== r.id))}
                >
                  {en ? 'Remove' : '移除'}
                </button>
              </div>
            ))}
          </PagedFields>
        </>
      )}
    </Editor>
  );
}
