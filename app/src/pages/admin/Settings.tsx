import { useState } from 'react';
import { useApp } from '../../lib/store';
import type { OAuthLogin, SiteSettings } from '../../lib/api';
import { Tabs, CopyValue } from '../../components/ui/Common';
import { admin, changed, useResource, value } from './data';
import { Area, Check, Choice, Editor, Input, Size } from './forms';
import { Badge, Resource } from './ui';
import { DomainSettings, IdentityInstances } from './IdentitySettings';

const load = () => Promise.all([admin.getSettings(), admin.listGroups(), admin.listPolicies()]);
const tabs = {
  site: '站点基础',
  registration: '注册与第三方登录',
  upload: '上传与离线下载',
  modules: '扩展模块',
};
export default function Settings() {
  const [tab, choose] = useState<keyof typeof tabs>('site');
  const source = useResource(load);
  const { refreshBootstrap, toast, goAdmin } = useApp();
  return (
    <>
      <Tabs items={tabs} current={tab} onChange={choose} />
      <Resource source={source}>
        {([s, groups, policies]) => (
          <div className="adm-panel adm-box">
            <Editor
              key={tab}
              done={source.reload}
              submit="保存设置"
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
                  toast('设置未更改');
                  return false;
                }
                await admin.updateSettings({ ...patch, aria2_rpc_secret: secret || undefined });
                await refreshBootstrap();
              }}
            >
              {tab === 'site' && (
                <>
                  <Input name="site_name" label="站点名称" defaultValue={s.site_name} required />
                  <Input name="site_subtitle" label="副标题" defaultValue={s.site_subtitle} />
                  <Area
                    name="site_announcement"
                    label="全站登录提示"
                    initial={s.site_announcement}
                  />
                  <button
                    type="button"
                    className="adm-link"
                    onClick={() => goAdmin('/admin/announcements')}
                  >
                    管理定时和分组公告
                  </button>
                  <Input
                    name="trash_retention_days"
                    label="回收站默认保留天数"
                    type="number"
                    min={0}
                    max={36500}
                    required
                    defaultValue={s.trash_retention_days}
                  />
                  <Check
                    name="public_share_enabled"
                    label="公开外链分享"
                    initial={s.public_share_enabled}
                  />
                </>
              )}
              {tab === 'registration' && (
                <>
                  <Choice
                    name="default_group_id"
                    label="默认用户组"
                    items={Object.fromEntries(groups.map((g) => [g.id, g.name]))}
                    initial={s.default_group_id}
                  />
                  <Choice
                    name="default_policy_id"
                    label="默认存储策略"
                    items={Object.fromEntries(
                      policies.filter((p) => p.enabled).map((p) => [p.id, p.label]),
                    )}
                    initial={s.default_policy_id}
                  />
                  <Check
                    name="registration_enabled"
                    label="开放注册"
                    initial={s.registration_enabled}
                  />
                </>
              )}
              {tab === 'upload' && (
                <>
                  <Size
                    name="max_upload_bytes"
                    label="单文件上传上限"
                    initial={s.max_upload_bytes}
                  />
                  <Size
                    name="default_chunk_bytes"
                    label="分片大小"
                    initial={s.default_chunk_bytes}
                  />
                  <Check name="offline_enabled" label="允许离线下载" initial={s.offline_enabled} />
                  <Size
                    name="offline_max_size_bytes"
                    label="离线单任务上限"
                    initial={s.offline_max_size_bytes}
                  />
                  <h2 className="wide mp-hairline-t">Aria2 RPC 节点</h2>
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
                    placeholder={s.aria2_secret_configured ? '留空保留原值' : ''}
                    label={'RPC Secret' + (s.aria2_secret_configured ? '（已配置）' : '')}
                  />
                  <Check name="aria2_enabled" label="启用 Aria2" initial={s.aria2_enabled} />
                </>
              )}
              {tab === 'modules' && (
                <>
                  <Check name="billing_enabled" label="会员计费" initial={s.billing_enabled} />
                  <Check
                    name="download_enabled"
                    label="客户端下载页与文件下载"
                    initial={s.download_enabled}
                  />
                </>
              )}
            </Editor>
          </div>
        )}
      </Resource>
      {tab === 'registration' && source.data && (
        <>
          <DomainSettings />
          <LoginSettings
            groups={Object.fromEntries(
              source.data[1].filter((g) => g.id !== 'grp-admin').map((g) => [g.id, g.name]),
            )}
          />
        </>
      )}
    </>
  );
}
const names: Record<string, string> = {
  google: 'Google OIDC',
  github: 'GitHub OAuth',
  entra: 'Microsoft Entra ID',
};
function LoginSettings({ groups }: { groups: Record<string, string> }) {
  const providers = useResource(admin.listOAuthLogin);
  return (
    <Resource source={providers} keepPrevious>
      {(list) => (
        <>
          <IdentityInstances
            items={list.filter((p) => !names[p.provider_key])}
            groups={groups}
            reload={providers.reload}
          />
          {list
            .filter((p) => names[p.provider_key])
            .map((p) => (
              <LoginForm key={p.provider_key} initial={p} />
            ))}
        </>
      )}
    </Resource>
  );
}
function LoginForm({ initial }: { initial: OAuthLogin }) {
  const { refreshBootstrap } = useApp();
  const [p, set] = useState(initial);
  const key = p.provider_key;
  const [revision, reset] = useState(0);
  return (
    <section className="adm-panel adm-box">
      <div className="adm-row">
        <h2>{names[key]}</h2>
        <Badge tone={p.credentials_ready ? 'success' : 'warn'}>
          {p.credentials_ready ? '凭据已就绪' : '缺少凭据'}
        </Badge>
        <Badge tone={p.available ? 'success' : 'warn'}>
          {p.available ? '可用' : p.enabled ? '不可用' : '已停用'}
        </Badge>
        <small>已绑定 {p.connected_count} 个账号</small>
      </div>
      <Editor
        key={revision}
        done={() => reset((x) => x + 1)}
        submit={'保存 ' + names[key]}
        save={async (d) => {
          const patch = changed(p, {
            display_name: value(d, 'display_name'),
            enabled: d.has('enabled'),
            client_id: value(d, 'client_id') || undefined,
            tenant_id: key === 'entra' ? value(d, 'tenant_id') : undefined,
          });
          set(
            await admin.updateOAuthLogin(key, {
              ...patch,
              client_secret: String(d.get('client_secret') || '') || undefined,
            }),
          );
          await refreshBootstrap();
        }}
      >
        <Input label="显示名称" name="display_name" required defaultValue={p.display_name} />
        <Check name="enabled" label="允许登录与绑定" initial={p.enabled} />
        <Input label="Client ID" name="client_id" defaultValue={p.client_id} />
        <Input
          label={'Client Secret' + (p.secret_configured ? '（已配置）' : '')}
          name="client_secret"
          type="password"
          autoComplete="new-password"
          placeholder={p.secret_configured ? '留空保留原值' : ''}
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
          <small>回调地址</small>
          <CopyValue text={p.redirect_uri} />
        </div>
      </Editor>
    </section>
  );
}
