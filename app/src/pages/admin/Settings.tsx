import { useRef, useState, type ChangeEvent } from 'react';
import { ImagePlus, RotateCcw, Upload } from 'lucide-react';
import { useApp } from '../../lib/store';
import type { OAuthLogin, SiteSettings } from '../../lib/api';
import { Tabs, CopyValue } from '../../components/ui/Common';
import { FormSectionSkeleton } from '../../components/ui/Skeleton';
import { admin, changed, useKeepPrevious, useResource, value } from './data';
import { Area, Check, Choice, Editor, Input, Size } from './forms';
import { Badge, ErrorBar, Resource } from './ui';
import { DomainSettingsCard, IdentityInstances, loadDomainPolicy } from './IdentitySettings';
import { loginStatus, linkedAccounts, keepSecret, settingsError } from './settingsFeedback';
import { isEnglish } from './adminTheme';
import './settings.css';

async function loadOptions() {
  const [groups, policies] = await Promise.all([admin.listGroups(), admin.listPolicies()]);
  return { groups, policies };
}
type SettingsSource = ReturnType<typeof useResource<SiteSettings>>;
type Tab = 'site' | 'registration' | 'upload' | 'modules';
type AssetSlot = 'logo_light' | 'logo_dark' | 'favicon' | 'icon_192' | 'icon_512';

export default function Settings() {
  const en = isEnglish(useApp().state.locale);
  const [tab, choose] = useState<Tab>('site');
  const source = useResource(admin.getSettings);
  const initialSettings = useKeepPrevious(source.data);
  const tabs = {
    site: en ? 'Site' : '站点',
    registration: en ? 'Registration & sign-in' : '注册与第三方登录',
    upload: en ? 'Uploads & offline downloads' : '上传与离线下载',
    modules: en ? 'Modules' : '扩展模块',
  };
  if (!initialSettings && source.error) {
    return <ErrorBar message={source.error} retry={source.reload} />;
  }
  return (
    <>
      <div className="[&_.mp-tabs]:flex-wrap">
        <Tabs items={tabs} current={tab} onChange={choose} />
      </div>
      {!initialSettings ? (
        <FormSectionSkeleton sections={2} fieldsPerSection={4} />
      ) : tab === 'registration' ? (
        <RegistrationSettings source={source} />
      ) : (
        <SettingsEditor source={source} tab={tab} />
      )}
    </>
  );
}

/** Logo slots: upload replaces the file instantly, the URL stays editable, reset clears it. */
function AssetField({
  slot,
  label,
  hint,
  initial,
  dark = false,
}: {
  slot: AssetSlot;
  label: string;
  hint: string;
  initial?: string;
  dark?: boolean;
}) {
  const { state, toast } = useApp();
  const en = isEnglish(state.locale);
  const [url, setUrl] = useState(initial ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const picker = useRef<HTMLInputElement>(null);

  async function upload(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    setBusy(true);
    setError('');
    try {
      const result = await admin.uploadSiteAsset(slot, file);
      setUrl(result.url);
      toast(en ? 'Image uploaded' : '图片已上传', 'success');
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  async function reset() {
    setBusy(true);
    setError('');
    try {
      await admin.deleteSiteAsset(slot);
      setUrl('');
      toast(en ? 'Image removed' : '图片已移除', 'success');
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="adm-asset" data-tone={dark ? 'dark' : undefined}>
      <div className="adm-asset-preview" data-empty={!url}>
        {url ? (
          <img src={url} alt="" decoding="async" />
        ) : (
          <ImagePlus size={20} aria-hidden="true" />
        )}
      </div>
      <div className="adm-asset-body">
        <strong>{label}</strong>
        <small>{hint}</small>
        <div className="adm-asset-row">
          <input
            type="url"
            name={slot}
            aria-label={label}
            value={url}
            placeholder={en ? 'Image URL' : '图片地址'}
            onChange={(e) => setUrl(e.target.value)}
          />
          <input
            ref={picker}
            type="file"
            accept="image/png,image/jpeg,image/webp,image/svg+xml,image/x-icon"
            hidden
            onChange={(e) => void upload(e)}
          />
          <button
            type="button"
            className="adm-secondary"
            disabled={busy}
            onClick={() => picker.current?.click()}
          >
            <Upload size={15} />
            {busy ? (en ? 'Uploading' : '上传中') : en ? 'Upload' : '上传'}
          </button>
          <button
            type="button"
            className="adm-icon"
            aria-label={en ? 'Remove image' : '移除图片'}
            title={en ? 'Reset to default' : '恢复默认'}
            disabled={busy || !url}
            onClick={() => void reset()}
          >
            <RotateCcw size={15} />
          </button>
        </div>
        <ErrorBar message={error} />
      </div>
    </div>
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
  const { state, refreshBootstrap, toast } = useApp();
  const en = isEnglish(state.locale);
  return (
    <Resource
      source={source}
      keepPrevious
      fallback={<FormSectionSkeleton sections={2} fieldsPerSection={4} />}
    >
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
                  site_url: value(d, 'site_url'),
                  site_announcement: value(d, 'site_announcement'),
                  site_terms_url: value(d, 'site_terms_url'),
                  site_privacy_url: value(d, 'site_privacy_url'),
                  site_footer_html: value(d, 'site_footer_html'),
                  site_seo_title: value(d, 'site_seo_title'),
                  site_seo_description: value(d, 'site_seo_description'),
                  site_seo_keywords: value(d, 'site_seo_keywords'),
                  site_logo_light: value(d, 'logo_light'),
                  site_logo_dark: value(d, 'logo_dark'),
                  site_favicon: value(d, 'favicon'),
                  site_icon_192: value(d, 'icon_192'),
                  site_icon_512: value(d, 'icon_512'),
                  trash_retention_days: Number(d.get('trash_retention_days')),
                  public_share_enabled: d.has('public_share_enabled'),
                };
              else if (tab === 'registration')
                changes = {
                  registration_enabled: d.has('registration_enabled'),
                  require_email_verification: d.has('require_email_verification'),
                  default_group_id: value(d, 'default_group_id'),
                  default_policy_id: value(d, 'default_policy_id'),
                };
              else if (tab === 'upload')
                changes = {
                  max_upload_bytes: value(d, 'max_upload_bytes'),
                  default_chunk_bytes: value(d, 'default_chunk_bytes'),
                  default_parallel_parts: Number(d.get('default_parallel_parts')),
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
              const baseline: SiteSettings = {
                ...s,
                default_parallel_parts: s.default_parallel_parts ?? 10,
              };
              const patch = changed(baseline, changes);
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
                <h2 className="wide">{en ? 'Basic information' : '基本信息'}</h2>
                <Input
                  name="site_name"
                  label={en ? 'Site name' : '站点名称'}
                  defaultValue={s.site_name}
                  required
                />
                <Input
                  name="site_subtitle"
                  label={en ? 'Site subtitle' : '站点小标题'}
                  defaultValue={s.site_subtitle}
                />
                <Input
                  name="site_url"
                  label={en ? 'Site URL' : '主站点 URL'}
                  type="url"
                  defaultValue={s.site_url}
                  placeholder="https://pan.example.com"
                />
                <Input
                  name="trash_retention_days"
                  label={en ? 'Trash retention (days)' : '回收站保留天数'}
                  type="number"
                  min={0}
                  max={36500}
                  required
                  defaultValue={s.trash_retention_days}
                />
                <Area
                  name="site_announcement"
                  label={en ? 'Site notice' : '站点公告'}
                  initial={s.site_announcement}
                />
                <Input
                  name="site_terms_url"
                  label={en ? 'Terms of service URL' : '使用条款链接'}
                  type="url"
                  defaultValue={s.site_terms_url}
                  placeholder="https://example.com/terms"
                />
                <Input
                  name="site_privacy_url"
                  label={en ? 'Privacy policy URL' : '隐私政策链接'}
                  type="url"
                  defaultValue={s.site_privacy_url}
                  placeholder="https://example.com/privacy"
                />
                <Check
                  name="public_share_enabled"
                  label={en ? 'Allow public share links' : '公开分享'}
                  initial={s.public_share_enabled}
                />
                <Area
                  name="site_footer_html"
                  label={en ? 'Footer HTML' : '页脚代码'}
                  initial={s.site_footer_html}
                />

                <h2 className="wide mp-hairline-t">{en ? 'SEO' : 'SEO 设置'}</h2>
                <Input
                  name="site_seo_title"
                  label={en ? 'SEO title' : 'SEO 标题'}
                  wide
                  maxLength={200}
                  defaultValue={s.site_seo_title}
                  placeholder={s.site_name}
                />
                <Area
                  name="site_seo_description"
                  label={en ? 'SEO description' : 'SEO 描述'}
                  initial={s.site_seo_description}
                />
                <Input
                  name="site_seo_keywords"
                  label={en ? 'SEO keywords' : 'SEO 关键词'}
                  wide
                  defaultValue={s.site_seo_keywords}
                  placeholder={en ? 'Private cloud, file storage' : '私有云, 文件存储'}
                />

                <h2 className="wide mp-hairline-t">{en ? 'Icons and logos' : '站点图标与 Logo'}</h2>
                <div className="wide adm-assets">
                  <AssetField
                    slot="logo_light"
                    label={en ? 'Light theme logo' : '日间模式 Logo'}
                    hint={en ? 'Shown on light backgrounds' : '用于浅色背景'}
                    initial={s.site_logo_light}
                  />
                  <AssetField
                    slot="logo_dark"
                    label={en ? 'Dark theme logo' : '夜间模式 Logo'}
                    hint={en ? 'Shown on dark backgrounds' : '用于深色背景'}
                    initial={s.site_logo_dark}
                    dark
                  />
                  <AssetField
                    slot="favicon"
                    label="Favicon"
                    hint={en ? '32 x 32 browser tab icon' : '32 x 32 浏览器标签图标'}
                    initial={s.site_favicon}
                  />
                  <AssetField
                    slot="icon_192"
                    label={en ? 'App icon 192 x 192' : '中图标 192 x 192'}
                    hint={en ? 'Android home screen' : 'Android 桌面图标'}
                    initial={s.site_icon_192}
                  />
                  <AssetField
                    slot="icon_512"
                    label={en ? 'App icon 512 x 512' : '大图标 512 x 512'}
                    hint={en ? 'Store listing and splash screen' : '应用商店与启动画面'}
                    initial={s.site_icon_512}
                  />
                </div>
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
                <Check
                  name="require_email_verification"
                  label={en ? 'Require email verification' : '注册时强制验证邮箱'}
                  initial={s.require_email_verification}
                />
              </>
            )}
            {tab === 'upload' && (
              <>
                <h2 className="wide">{en ? 'Upload settings' : '上传设置'}</h2>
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
                <Input
                  name="default_parallel_parts"
                  label={en ? 'Default upload threads' : '默认上传并发线程数'}
                  type="number"
                  min={1}
                  max={32}
                  required
                  defaultValue={s.default_parallel_parts ?? 10}
                />

                <h2 className="wide mp-hairline-t">{en ? 'Offline downloads' : '离线下载'}</h2>
                <Check
                  wide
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
                <Check
                  wide
                  name="aria2_enabled"
                  label={en ? 'Enable Aria2' : '启用 Aria2'}
                  initial={s.aria2_enabled}
                />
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
  const domainPolicy = useResource(loadDomainPolicy);
  const settingsData = useKeepPrevious(source.data);
  const optionsData = useKeepPrevious(options.data);
  const providersData = useKeepPrevious(providers.data);
  const domainData = useKeepPrevious(domainPolicy.data);

  const settingsSettled = settingsData !== undefined || Boolean(source.error);
  const optionsSettled = optionsData !== undefined || Boolean(options.error);
  const providersSettled = providersData !== undefined || Boolean(providers.error);
  const domainSettled = domainData !== undefined || Boolean(domainPolicy.error);

  if (!settingsSettled || !optionsSettled || !providersSettled || !domainSettled) {
    return <FormSectionSkeleton sections={2} fieldsPerSection={4} />;
  }

  if (!settingsData && !optionsData && !providersData && !domainData) {
    return (
      <ErrorBar
        message={source.error || options.error || providers.error || domainPolicy.error}
        retry={() => {
          source.reload();
          options.reload();
          providers.reload();
          domainPolicy.reload();
        }}
      />
    );
  }

  return (
    <>
      {optionsData ? (
        <SettingsEditor source={source} tab="registration" options={optionsData} />
      ) : (
        <ErrorBar message={options.error} retry={options.reload} />
      )}
      <DomainSettingsCard source={domainPolicy} />
      {providers.error && !providersData ? (
        <ErrorBar message={providers.error} retry={providers.reload} />
      ) : providersData ? (
        <>
          <ErrorBar message={providers.error} retry={providers.reload} />
          {optionsData && (
            <IdentityInstances
              items={providersData.filter((p) => !names[p.provider_key])}
              groups={Object.fromEntries(
                optionsData.groups.filter((g) => g.id !== 'grp-admin').map((g) => [g.id, g.name]),
              )}
              reload={providers.reload}
            />
          )}
          {providersData
            .filter((p) => names[p.provider_key])
            .map((p) => (
              <LoginForm key={p.provider_key} initial={p} />
            ))}
        </>
      ) : null}
    </>
  );
}
function LoginForm({ initial }: { initial: OAuthLogin }) {
  const { state, refreshBootstrap, toast } = useApp();
  const en = isEnglish(state.locale);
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
