import { useState } from 'react';
import { useApp } from '../../lib/store';
import type { OAuthLogin, SiteSettings } from '../../lib/api';
import { Tabs, CopyValue } from '../../components/ui/Common';
import { admin, changed, useResource, value } from './data';
import { Area, Check, Choice, Editor, Input, Size } from './forms';
import { Badge, Resource } from './ui';
import { DomainSettings, IdentityInstances } from './IdentitySettings';
import { loginStatus, linkedAccounts, keepSecret, settingsError } from './settingsFeedback';

async function loadOptions() {
  const [groups, policies] = await Promise.all([admin.listGroups(), admin.listPolicies()]);
  return { groups, policies };
}
type SettingsSource = ReturnType<typeof useResource<SiteSettings>>;
type Tab = 'site' | 'registration' | 'upload' | 'modules';

export default function Settings() {
  const en = useApp().state.locale === 'en-US';
  const [tab, choose] = useState<Tab>('site');
  const source = useResource(admin.getSettings);
  const tabs = {
    site: en ? 'General' : '站点基础',
    registration: en ? 'Registration & sign-in' : '注册与第三方登录',
    upload: en ? 'Uploads & offline downloads' : '上传与离线下载',
    modules: en ? 'Modules' : '扩展模块',
  };
  return (
    <>
      <div className="[&_.mp-tabs]:flex-wrap">
        <Tabs items={tabs} current={tab} onChange={choose} />
      </div>
      {tab === 'registration' ? (
        <RegistrationSettings source={source} />
      ) : (
        <SettingsEditor source={source} tab={tab} />
      )}
    </>
  );
}

function SettingsEditor({
  source,
  tab,
  options,
}: {
  source: SettingsSource;
  tab: Tab;
  options?: Awaited<ReturnType<typeof loadOptions>>;
}) {
  const { state, refreshBootstrap, toast, goAdmin } = useApp();
  const en = state.locale === 'en-US';
  return (
    <Resource source={source}>
      {(s) => (
        <div className="adm-panel adm-box">
          <Editor
            key={tab}
            done={source.reload}
            submit={en ? 'Save settings' : '保存设置'}
            save={async (d) => {
              let changes: Partial<SiteSettings>;
              if (tab === 'site')
                changes = {
                  site_name: value(d, 'site_name'),
                  site_subtitle: value(d, 'site_subtitle'),
                  site_announcement: value(d, 'site_announcement'),
                  trash_retention_days: Number(d.get('trash_retention_days')),
                  public_share_enabled: d.has('public_share_enabled'),
                };
              else if (tab === 'registration')
                changes = {
                  registration_enabled: d.has('registration_enabled'),
                  default_group_id: value(d, 'default_group_id'),
                  default_policy_id: value(d, 'default_policy_id'),
                };
              else if (tab === 'upload')
                changes = {
                  max_upload_bytes: value(d, 'max_upload_bytes'),
                  default_chunk_bytes: value(d, 'default_chunk_bytes'),
                  offline_enabled: d.has('offline_enabled'),
                  offline_max_size_bytes: value(d, 'offline_max_size_bytes'),
                  aria2_enabled: d.has('aria2_enabled'),
                  aria2_rpc_url: value(d, 'aria2_rpc_url'),
                };
              else
                changes = {
                  billing_enabled: d.has('billing_enabled'),
                  download_enabled: d.has('download_enabled'),
                };
              const patch = changed(s, changes);
              const secret = String(d.get('aria2_rpc_secret') || '');
              if (!Object.keys(patch).length && !secret) {
                toast(en ? 'No changes to save' : '设置未更改');
                return false;
              }
              await admin
                .updateSettings({ ...patch, aria2_rpc_secret: secret || undefined })
                .catch(settingsError(en));
              await refreshBootstrap();
            }}
          >
            {tab === 'site' && (
              <>
                <Input
                  name="site_name"
                  label={en ? 'Site name' : '站点名称'}
                  defaultValue={s.site_name}
                  required
                />
                <Input
                  name="site_subtitle"
                  label={en ? 'Subtitle' : '副标题'}
                  defaultValue={s.site_subtitle}
                />
                <Area
                  name="site_announcement"
                  label={en ? 'Sign-in notice' : '全站登录提示'}
                  initial={s.site_announcement}
                />
                <button
                  type="button"
                  className="wide adm-link justify-self-start"
                  onClick={() => goAdmin('/admin/announcements')}
                >
                  {en ? 'Manage scheduled and group announcements' : '管理定时和分组公告'}
                </button>
                <Input
                  name="trash_retention_days"
                  label={en ? 'Default trash retention (days)' : '回收站默认保留天数'}
                  type="number"
                  min={0}
                  max={36500}
                  required
                  defaultValue={s.trash_retention_days}
                />
                <Check
                  name="public_share_enabled"
                  label={en ? 'Allow public share links' : '公开外链分享'}
                  initial={s.public_share_enabled}
                />
              </>
            )}
            {tab === 'registration' && options && (
              <>
                <Choice
                  name="default_group_id"
                  label={en ? 'Default user group' : '默认用户组'}
                  items={Object.fromEntries(options.groups.map((g) => [g.id, g.name]))}
                  initial={s.default_group_id}
                />
                <Choice
                  name="default_policy_id"
                  label={en ? 'Default storage policy' : '默认存储策略'}
                  items={Object.fromEntries(
                    options.policies.filter((p) => p.enabled).map((p) => [p.id, p.label]),
                  )}
                  initial={s.default_policy_id}
                />
                <Check
                  name="registration_enabled"
                  label={en ? 'Allow registration' : '开放注册'}
                  initial={s.registration_enabled}
                />
              </>
            )}
            {tab === 'upload' && (
              <>
                <Size
                  name="max_upload_bytes"
                  label={en ? 'Max upload size per file' : '单文件上传上限'}
                  initial={s.max_upload_bytes}
                />
                <Size
                  name="default_chunk_bytes"
                  label={en ? 'Chunk size' : '分片大小'}
                  initial={s.default_chunk_bytes}
                />
                <Check
                  name="offline_enabled"
                  label={en ? 'Allow offline downloads' : '允许离线下载'}
                  initial={s.offline_enabled}
                />
                <Size
                  name="offline_max_size_bytes"
                  label={en ? 'Max size per offline task' : '离线单任务上限'}
                  initial={s.offline_max_size_bytes}
                />
                <h2 className="wide mp-hairline-t">{en ? 'Aria2 RPC node' : 'Aria2 RPC 节点'}</h2>
                <Input
                  name="aria2_rpc_url"
                  type="url"
                  label="RPC URL"
                  defaultValue={s.aria2_rpc_url}
                  placeholder="https://example.com/jsonrpc"
                />
                <Input
                  name="aria2_rpc_secret"
                  type="password"
                  autoComplete="new-password"
                  placeholder={s.aria2_secret_configured ? keepSecret(en) : ''}
                  label={
                    'RPC Secret' +
                    (s.aria2_secret_configured ? (en ? ' (configured)' : '（已配置）') : '')
                  }
                />
                <Check
                  name="aria2_enabled"
                  label={en ? 'Enable Aria2' : '启用 Aria2'}
                  initial={s.aria2_enabled}
                />
              </>
            )}
            {tab === 'modules' && (
              <>
                <Check
                  name="billing_enabled"
                  label={en ? 'Membership billing' : '会员计费'}
                  initial={s.billing_enabled}
                />
                <Check
                  name="download_enabled"
                  label={en ? 'Client and file downloads' : '客户端下载页与文件下载'}
                  initial={s.download_enabled}
                />
              </>
            )}
          </Editor>
        </div>
      )}
    </Resource>
  );
}
const names: Record<string, string> = {
  google: 'Google OIDC',
  github: 'GitHub OAuth',
  entra: 'Microsoft Entra ID',
};
function RegistrationSettings({ source }: { source: SettingsSource }) {
  const options = useResource(loadOptions);
  const providers = useResource(admin.listOAuthLogin);
  return (
    <>
      <Resource source={options}>
        {(data) => <SettingsEditor source={source} tab="registration" options={data} />}
      </Resource>
      <DomainSettings />
      <Resource source={providers} keepPrevious>
        {(list) => (
          <>
            {options.data && (
              <IdentityInstances
                items={list.filter((p) => !names[p.provider_key])}
                groups={Object.fromEntries(
                  options.data.groups
                    .filter((g) => g.id !== 'grp-admin')
                    .map((g) => [g.id, g.name]),
                )}
                reload={providers.reload}
              />
            )}
            {list
              .filter((p) => names[p.provider_key])
              .map((p) => (
                <LoginForm key={p.provider_key} initial={p} />
              ))}
          </>
        )}
      </Resource>
    </>
  );
}
function LoginForm({ initial }: { initial: OAuthLogin }) {
  const { state, refreshBootstrap, toast } = useApp();
  const en = state.locale === 'en-US';
  const [p, set] = useState(initial);
  const key = p.provider_key;
  const [revision, reset] = useState(0);
  return (
    <section className="adm-panel adm-box">
      <div className="adm-row">
        <h2>{names[key]}</h2>
        <Badge tone={p.credentials_ready ? 'success' : 'warn'}>
          {p.credentials_ready
            ? en
              ? 'Credentials ready'
              : '凭据已就绪'
            : en
              ? 'Missing credentials'
              : '缺少凭据'}
        </Badge>
        <Badge tone={p.available ? 'success' : 'warn'}>{loginStatus(p, en)}</Badge>
        <small>{linkedAccounts(p.connected_count, en)}</small>
      </div>
      <Editor
        key={revision}
        done={() => reset((x) => x + 1)}
        submit={(en ? 'Save ' : '保存 ') + names[key]}
        save={async (d) => {
          const patch = changed(p, {
            display_name: value(d, 'display_name'),
            enabled: d.has('enabled'),
            client_id: value(d, 'client_id') || p.client_id,
            tenant_id: value(d, 'tenant_id') || p.tenant_id,
          });
          const secret = String(d.get('client_secret') || '');
          if (!Object.keys(patch).length && !secret.trim()) {
            toast(en ? 'No changes to save' : '设置未更改');
            return false;
          }
          set(
            await admin
              .updateOAuthLogin(key, {
                ...patch,
                client_secret: secret || undefined,
              })
              .catch(settingsError(en)),
          );
          await refreshBootstrap();
        }}
      >
        <Input
          label={en ? 'Display name' : '显示名称'}
          name="display_name"
          required
          defaultValue={p.display_name}
        />
        <Check
          name="enabled"
          label={en ? 'Allow sign-in and account linking' : '允许登录与绑定'}
          initial={p.enabled}
        />
        <Input label="Client ID" name="client_id" defaultValue={p.client_id} />
        <Input
          label={
            'Client Secret' + (p.secret_configured ? (en ? ' (configured)' : '（已配置）') : '')
          }
          name="client_secret"
          type="password"
          autoComplete="new-password"
          placeholder={p.secret_configured ? keepSecret(en) : ''}
        />
        {key === 'entra' && (
          <Input
            label="Tenant ID"
            name="tenant_id"
            defaultValue={p.tenant_id}
            placeholder="common"
          />
        )}
        <div className="wide">
          <small>{en ? 'Redirect URI' : '回调地址'}</small>
          <CopyValue text={p.redirect_uri} />
        </div>
      </Editor>
    </section>
  );
}
