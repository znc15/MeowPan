import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { Check, Eye, EyeOff, Inbox, Plus, RefreshCw, Trash2, X } from 'lucide-react';
import { ApiError, type AdminGroup, type MIAOMCHeaders, type OAuthLogin } from '../../lib/api';
import { useApp } from '../../lib/store';
import { CopyValue } from '../../components/ui/Common';
import Select from '../../components/ui/Select';
import { TableSkeleton, type TableSkeletonColumn } from '../../components/ui/Skeleton';
import {
  OAuthBrandAvatar,
  OAuthProviderMark,
  RAINBOW_CHANNEL_PRESETS,
  isRainbowProvider,
  providerProtocolLabel,
  rainbowChannelLabel,
  rainbowChannelsOf,
} from '../../components/ui/OAuthProviderMark';
import { isEnglish } from './adminTheme';
import { admin, useKeepPrevious, useResource } from './data';
import { keepSecret, settingsError } from './settingsFeedback';
import { Badge, ConfirmDialog, Empty, ErrorBar, Table } from './ui';
import './oauthProviders.css';

type FilterTab = 'all' | 'enabled' | 'custom';
type WizardPlatform =
  'miaomc' | 'rainbow' | 'custom' | 'github' | 'google' | 'entra' | 'oidc' | 'logto' | 'qq';
type EditFamily = WizardPlatform;

const BUILTIN_KEYS = new Set(['google', 'entra', 'github']);
const SINGLETON_KEYS = new Set(['google', 'entra', 'github', 'qq']);
const INSTANCE_KEY_RE = /^(oidc|logto|oauth2|custom|miaomc|rainbow)(-[a-z0-9][a-z0-9_-]{0,47})?$/;
const RAINBOW_TYPE_RE = /^[a-z0-9_-]{1,32}$/;
const HEADER_NAME_RE = /^[A-Za-z0-9-]{1,64}$/;
const DEFAULT_MIAOMC_BASE_URL = 'https://passport.miaomc.cn/api/v1';
const DEFAULT_RAINBOW_BASE_URL = 'https://u.xiaobaixuan.com';

const loadOAuthPage = () => Promise.all([admin.listLogins(), admin.listGroups()]);

function isProviderConfigured(item: OAuthLogin): boolean {
  if (typeof item.configured === 'boolean') return item.configured;
  if (BUILTIN_KEYS.has(item.provider_key.toLowerCase())) {
    return Boolean(
      item.credentials_ready ||
      item.client_id?.trim() ||
      item.secret_configured ||
      item.connected_count > 0,
    );
  }
  return true;
}

function validHttpsUrl(raw: string, allowQuery = false): boolean {
  const s = raw.trim();
  if (!s) return false;
  try {
    const u = new URL(s);
    if (u.protocol !== 'https:' || !u.hostname || u.username || u.password || u.hash) return false;
    if (!allowQuery && u.search) return false;
    return true;
  } catch {
    return false;
  }
}

function splitEntries(raw: string): string[] {
  return raw
    .split(/[\s,，]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function detectFamily(p: OAuthLogin): EditFamily {
  const key = p.provider_key.toLowerCase();
  const proto = (p.protocol || '').toLowerCase();
  if (key === 'google') return 'google';
  if (key === 'entra') return 'entra';
  if (key === 'github') return 'github';
  if (key === 'qq') return 'qq';
  if (proto === 'miaomc' || key === 'miaomc' || key.startsWith('miaomc-')) return 'miaomc';
  if (proto === 'rainbow' || key === 'rainbow' || key.startsWith('rainbow-')) return 'rainbow';
  if (key === 'logto' || key.startsWith('logto-')) return 'logto';
  if (proto === 'oidc' || key === 'oidc' || key.startsWith('oidc-')) return 'oidc';
  return 'custom';
}

function nextUniqueKey(prefix: string, existing: OAuthLogin[], forceIndex = false): string {
  const used = new Set(existing.map((item) => item.provider_key.toLowerCase()));
  if (!forceIndex && !used.has(prefix)) return prefix;
  for (let i = forceIndex ? 1 : 2; i < 100; i++) {
    const candidate = `${prefix}-${i}`;
    if (!used.has(candidate)) return candidate;
  }
  return `${prefix}-${Date.now().toString(36).slice(-4)}`;
}

function defaultPlatformName(kind: WizardPlatform, en: boolean): string {
  switch (kind) {
    case 'miaomc':
      return 'MIAOMC Passport';
    case 'rainbow':
      return en ? 'Rainbow Login' : '彩虹聚合登录';
    case 'custom':
      return en ? 'Custom OAuth2' : '自定义 OAuth2';
    case 'github':
      return 'GitHub';
    case 'google':
      return 'Google';
    case 'entra':
      return 'Microsoft Entra ID';
    case 'oidc':
      return 'OpenID Connect';
    case 'logto':
      return 'Logto';
    case 'qq':
      return en ? 'QQ Connect' : 'QQ 互联';
  }
}

function familyLabel(kind: EditFamily, en: boolean): string {
  switch (kind) {
    case 'google':
      return 'Google';
    case 'entra':
      return 'Microsoft Entra ID';
    case 'github':
      return 'GitHub';
    case 'qq':
      return en ? 'QQ Connect' : 'QQ 互联';
    case 'miaomc':
      return 'MIAOMC Passport';
    case 'rainbow':
      return en ? 'Rainbow Aggregated' : '彩虹聚合登录';
    case 'custom':
      return en ? 'Custom OAuth2' : '自定义 OAuth2';
    case 'oidc':
      return 'OpenID Connect (OIDC)';
    case 'logto':
      return 'Logto';
  }
}

interface WizardGroupRule {
  id: number;
  value: string;
  group_id: string;
}

interface WizardDraft {
  family: EditFamily;
  provider_key: string;
  keyTouched: boolean;
  display_name: string;
  nameTouched: boolean;
  enabled: boolean;
  client_id: string;
  client_secret: string;
  tenant_id: string;
  issuer: string;
  base_url: string;
  rainbow_types: string[];
  rainbow_custom_input: string;
  miaomc_headers: Required<MIAOMCHeaders>;
  auth_url: string;
  token_url: string;
  userinfo_url: string;
  scopes: string;
  pkce_enabled: boolean;
  basic_auth: boolean;
  require_email: boolean;
  trust_email: boolean;
  subject_claim: string;
  name_claim: string;
  email_claim: string;
  verified_claim: string;
  tenant_claim: string;
  allowed_tenants: string;
  groups_claim: string;
  group_rules: WizardGroupRule[];
}

const PRESET_RAINBOW_SET = new Set<string>(RAINBOW_CHANNEL_PRESETS.map((c) => c.value));

function createNewDraft(kind: WizardPlatform, existing: OAuthLogin[], en: boolean): WizardDraft {
  const key = SINGLETON_KEYS.has(kind)
    ? kind
    : kind === 'rainbow'
      ? nextUniqueKey('rainbow', existing)
      : kind === 'custom'
        ? nextUniqueKey('custom', existing, true)
        : nextUniqueKey(kind, existing);

  return {
    family: kind,
    provider_key: key,
    keyTouched: false,
    display_name: defaultPlatformName(kind, en),
    nameTouched: false,
    enabled: true,
    client_id: '',
    client_secret: '',
    tenant_id: '',
    issuer: '',
    base_url:
      kind === 'miaomc'
        ? DEFAULT_MIAOMC_BASE_URL
        : kind === 'rainbow'
          ? DEFAULT_RAINBOW_BASE_URL
          : '',
    rainbow_types: ['qq', 'wx'],
    rainbow_custom_input: '',
    miaomc_headers: {
      app_id: '',
      nonce: '',
      signature: '',
      expired_at: '',
      introspect: '',
    },
    auth_url: '',
    token_url: '',
    userinfo_url: '',
    scopes: 'openid profile email',
    pkce_enabled: true,
    basic_auth: false,
    require_email: kind === 'custom',
    trust_email: false,
    subject_claim: 'sub',
    name_claim: 'name',
    email_claim: 'email',
    verified_claim: 'email_verified',
    tenant_claim: kind === 'logto' ? 'organizations' : 'tid',
    allowed_tenants: '',
    groups_claim: kind === 'logto' ? 'roles' : 'groups',
    group_rules: [],
  };
}

function createEditDraft(p: OAuthLogin): WizardDraft {
  const family = detectFamily(p);
  const m = p.mapping;
  const h = p.miaomc_headers;

  return {
    family,
    provider_key: p.provider_key,
    keyTouched: true,
    display_name: p.display_name,
    nameTouched: true,
    enabled: p.enabled,
    client_id: p.client_id || '',
    client_secret: '',
    tenant_id: p.tenant_id || '',
    issuer: p.issuer || '',
    base_url:
      p.base_url ||
      (family === 'miaomc'
        ? DEFAULT_MIAOMC_BASE_URL
        : family === 'rainbow'
          ? DEFAULT_RAINBOW_BASE_URL
          : ''),
    rainbow_types: family === 'rainbow' ? rainbowChannelsOf(p) : ['qq', 'wx'],
    rainbow_custom_input: '',
    miaomc_headers: {
      app_id: h?.app_id || '',
      nonce: h?.nonce || '',
      signature: h?.signature || '',
      expired_at: h?.expired_at || '',
      introspect: h?.introspect || '',
    },
    auth_url: p.auth_url || '',
    token_url: p.token_url || '',
    userinfo_url: p.userinfo_url || '',
    scopes: p.scopes && p.scopes.length > 0 ? p.scopes.join(' ') : 'openid profile email',
    pkce_enabled: p.pkce_enabled ?? true,
    basic_auth: p.basic_auth ?? false,
    require_email: p.require_email ?? family === 'custom',
    trust_email: p.trust_email ?? false,
    subject_claim: m?.subject_claim || 'sub',
    name_claim: m?.name_claim || 'name',
    email_claim: m?.email_claim || 'email',
    verified_claim: m?.verified_claim || 'email_verified',
    tenant_claim: m?.tenant_claim || (family === 'logto' ? 'organizations' : 'tid'),
    allowed_tenants: (m?.allowed_tenants || []).join(', '),
    groups_claim: m?.groups_claim || (family === 'logto' ? 'roles' : 'groups'),
    group_rules: (m?.group_rules || []).map((r, idx) => ({
      id: idx + 1,
      value: r.value,
      group_id: r.group_id,
    })),
  };
}

function StatusCell({ item, en }: { item: OAuthLogin; en: boolean }) {
  if (item.available) {
    return <Badge tone="success">{en ? 'Available' : '可用'}</Badge>;
  }
  if (!item.credentials_ready) {
    return <Badge tone="warn">{en ? 'Not configured' : '未配置'}</Badge>;
  }
  if (!item.enabled) {
    return <span className="oauth-status-muted">{en ? 'Disabled' : '已停用'}</span>;
  }
  return <Badge tone="warn">{en ? 'Unavailable' : '不可用'}</Badge>;
}

const STEP2_FIELDS = new Set([
  'provider_key',
  'display_name',
  'base_url',
  'rainbow_type',
  'rainbow_types',
  'auth_url',
  'token_url',
  'userinfo_url',
  'issuer',
  'client_id',
  'client_secret',
  'tenant_id',
  'scopes',
  'miaomc_headers',
]);

function OAuthWizardModal({
  initial,
  existing,
  allProviders,
  groups,
  en,
  onClose,
  onSaved,
}: {
  initial?: OAuthLogin;
  existing: OAuthLogin[];
  allProviders: OAuthLogin[];
  groups: AdminGroup[];
  en: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { refreshBootstrap, toast } = useApp();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const editing = !!initial;
  const configuredKeys = useMemo(
    () => new Set(existing.map((p) => p.provider_key.toLowerCase())),
    [existing],
  );
  const githubExists = configuredKeys.has('github');
  const googleExists = configuredKeys.has('google');
  const entraExists = configuredKeys.has('entra');
  const qqExists = configuredKeys.has('qq');

  const [step, setStep] = useState<1 | 2 | 3>(editing ? 2 : 1);
  const [draft, setDraft] = useState<WizardDraft>(() =>
    initial ? createEditDraft(initial) : createNewDraft('miaomc', existing, en),
  );
  const [showSecret, setShowSecret] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);

  const nonAdminGroups = useMemo(
    () => Object.fromEntries(groups.filter((g) => g.id !== 'grp-admin').map((g) => [g.id, g.name])),
    [groups],
  );
  const defaultGroupId = useMemo(
    () => groups.find((g) => g.id === 'grp-user')?.id ?? Object.keys(nonAdminGroups)[0] ?? '',
    [groups, nonAdminGroups],
  );

  useEffect(() => {
    const el = dialogRef.current;
    if (!el) return;
    el.showModal();
    return () => {
      if (el.open) el.close();
    };
  }, []);

  const callbackUrl = (() => {
    if (editing && initial?.redirect_uri) return initial.redirect_uri;
    const key = draft.provider_key.trim().toLowerCase();
    const matched = allProviders.find((item) => item.provider_key.toLowerCase() === key);
    if (matched?.redirect_uri) return matched.redirect_uri;
    return `${window.location.origin}/oauth/${key || '<provider_key>'}/login/callback`;
  })();

  function clearFieldError(name: string) {
    setFieldErrors((prev) => {
      if (!prev[name]) return prev;
      const next = { ...prev };
      delete next[name];
      return next;
    });
  }

  function patchDraft(partial: Partial<WizardDraft>) {
    setDraft((prev) => ({ ...prev, ...partial }));
    setFormError('');
  }

  function selectPlatform(kind: WizardPlatform) {
    if (SINGLETON_KEYS.has(kind) && configuredKeys.has(kind)) return;
    setDraft(createNewDraft(kind, existing, en));
    setFieldErrors({});
    setFormError('');
    setShowSecret(false);
  }

  function toggleRainbowChannel(channel: string) {
    const code = channel.trim().toLowerCase();
    setDraft((prev) => {
      const exists = prev.rainbow_types.includes(code);
      const nextTypes = exists
        ? prev.rainbow_types.filter((c) => c !== code)
        : [...prev.rainbow_types, code];
      return { ...prev, rainbow_types: nextTypes };
    });
    clearFieldError('rainbow_types');
    clearFieldError('rainbow_type');
  }

  function addCustomRainbowChannel() {
    const code = draft.rainbow_custom_input.trim().toLowerCase();
    if (!code) return;
    if (!RAINBOW_TYPE_RE.test(code)) {
      setFieldErrors((prev) => ({
        ...prev,
        rainbow_custom: en
          ? 'Channel code must be 1-32 lowercase letters, digits, "-" or "_".'
          : '渠道标识仅支持 1-32 位小写字母、数字、下划线或连字符',
      }));
      return;
    }
    setDraft((prev) => ({
      ...prev,
      rainbow_types: prev.rainbow_types.includes(code)
        ? prev.rainbow_types
        : [...prev.rainbow_types, code],
      rainbow_custom_input: '',
    }));
    clearFieldError('rainbow_custom');
    clearFieldError('rainbow_types');
    clearFieldError('rainbow_type');
  }

  function removeRainbowChannel(channel: string) {
    setDraft((prev) => ({
      ...prev,
      rainbow_types: prev.rainbow_types.filter((c) => c !== channel),
    }));
    clearFieldError('rainbow_types');
    clearFieldError('rainbow_type');
  }

  function validateStep2(): boolean {
    const errs: Record<string, string> = {};
    const key = draft.provider_key.trim().toLowerCase();
    const fam = draft.family;

    if (!editing) {
      if (!key) {
        errs.provider_key = en ? 'Enter a provider key.' : '请填写实例标识';
      } else if (BUILTIN_KEYS.has(fam)) {
        if (configuredKeys.has(fam)) {
          errs.provider_key = en ? 'This provider is already added.' : '该登录平台已添加';
        }
      } else if (fam === 'qq' && key !== 'qq') {
        errs.provider_key = en ? 'QQ Connect must use key "qq".' : 'QQ 互联实例标识固定为 qq';
      } else if (fam !== 'qq' && !INSTANCE_KEY_RE.test(key)) {
        errs.provider_key = en
          ? 'Use a valid prefix (miaomc, rainbow, custom, oidc, logto) and lowercase letters, digits, "-" or "_".'
          : '需以对应平台前缀开头，仅支持小写字母、数字、连字符或下划线';
      } else if (fam === 'miaomc' && key !== 'miaomc' && !key.startsWith('miaomc-')) {
        errs.provider_key = en
          ? 'MIAOMC key must be "miaomc" or start with "miaomc-".'
          : 'MIAOMC 实例标识须为 miaomc 或以 miaomc- 开头';
      } else if (fam === 'rainbow' && key !== 'rainbow' && !key.startsWith('rainbow-')) {
        errs.provider_key = en
          ? 'Rainbow key must be "rainbow" or start with "rainbow-".'
          : '彩虹聚合实例标识须为 rainbow 或以 rainbow- 开头';
      } else if (fam === 'oidc' && key !== 'oidc' && !key.startsWith('oidc-')) {
        errs.provider_key = en
          ? 'OIDC key must be "oidc" or start with "oidc-".'
          : 'OIDC 实例标识须为 oidc 或以 oidc- 开头';
      } else if (fam === 'logto' && key !== 'logto' && !key.startsWith('logto-')) {
        errs.provider_key = en
          ? 'Logto key must be "logto" or start with "logto-".'
          : 'Logto 实例标识须为 logto 或以 logto- 开头';
      } else if (
        fam === 'custom' &&
        key !== 'custom' &&
        !key.startsWith('custom-') &&
        key !== 'oauth2' &&
        !key.startsWith('oauth2-')
      ) {
        errs.provider_key = en
          ? 'Custom OAuth2 key must start with "custom" or "oauth2".'
          : '自定义 OAuth2 标识须以 custom 或 oauth2 开头';
      } else if (configuredKeys.has(key)) {
        errs.provider_key = en ? 'This provider key is already in use.' : '该实例标识已被使用';
      }
    }

    if (!draft.display_name.trim()) {
      errs.display_name = en ? 'Enter a display name.' : '请填写显示名称';
    }

    if (fam === 'miaomc') {
      if (!validHttpsUrl(draft.base_url, false)) {
        errs.base_url = en
          ? 'Enter a valid HTTPS MIAOMC Passport API base URL.'
          : '请填写有效的 HTTPS MIAOMC Passport 接口地址';
      }
      for (const val of Object.values(draft.miaomc_headers)) {
        const trimmed = val.trim();
        if (trimmed && !HEADER_NAME_RE.test(trimmed)) {
          errs.miaomc_headers = en
            ? 'Header names may only contain letters, digits and hyphens.'
            : '请求头名称仅支持字母、数字和连字符';
          break;
        }
      }
    }

    if (fam === 'rainbow') {
      if (!validHttpsUrl(draft.base_url, false)) {
        errs.base_url = en
          ? 'Enter a valid HTTPS Rainbow API base URL.'
          : '请填写有效的 HTTPS 彩虹聚合接口域名';
      }
      const validChannels = draft.rainbow_types.filter((ch) => RAINBOW_TYPE_RE.test(ch));
      if (validChannels.length === 0) {
        errs.rainbow_types = en ? 'Select at least one login channel.' : '请至少选择一个登录渠道';
      } else if (validChannels.length !== draft.rainbow_types.length) {
        errs.rainbow_types = en
          ? 'Channel codes may only contain lowercase letters, digits, "-" or "_".'
          : '渠道标识仅支持小写字母、数字、下划线或连字符';
      }
    }

    if (fam === 'custom') {
      if (!validHttpsUrl(draft.auth_url, true)) {
        errs.auth_url = en
          ? 'Enter a valid HTTPS authorization URL.'
          : '请填写有效的 HTTPS 授权端点';
      }
      if (!validHttpsUrl(draft.token_url, true)) {
        errs.token_url = en ? 'Enter a valid HTTPS token URL.' : '请填写有效的 HTTPS 令牌端点';
      }
      if (!validHttpsUrl(draft.userinfo_url, true)) {
        errs.userinfo_url = en
          ? 'Enter a valid HTTPS userinfo URL.'
          : '请填写有效的 HTTPS 用户信息端点';
      }
    }

    if (fam === 'oidc' || fam === 'logto') {
      if (!editing && !validHttpsUrl(draft.issuer, false)) {
        errs.issuer = en ? 'Enter a valid HTTPS issuer URL.' : '请填写有效的 HTTPS 签发者地址';
      }
    }

    if (!draft.client_id.trim()) {
      errs.client_id =
        fam === 'miaomc' || fam === 'qq'
          ? en
            ? 'Enter the App ID.'
            : '请填写 App ID'
          : fam === 'rainbow'
            ? en
              ? 'Enter the AppID.'
              : '请填写 AppID'
            : en
              ? 'Enter the Client ID.'
              : '请填写 Client ID';
    }

    if (!initial?.secret_configured && !draft.client_secret.trim()) {
      errs.client_secret =
        fam === 'miaomc'
          ? en
            ? 'Enter the App Secret.'
            : '请填写 App Secret'
          : fam === 'rainbow' || fam === 'qq'
            ? en
              ? 'Enter the AppKey.'
              : '请填写 AppKey'
            : en
              ? 'Enter the Client Secret.'
              : '请填写 Client Secret';
    }

    setFieldErrors(errs);
    setFormError('');
    return Object.keys(errs).length === 0;
  }

  function validateStep3(): boolean {
    const errs: Record<string, string> = {};
    const fam = draft.family;
    if (fam === 'oidc' || fam === 'logto') {
      if (!draft.name_claim.trim()) {
        errs.name_claim = en ? 'Enter a name claim.' : '请填写昵称声明';
      }
      if (!draft.email_claim.trim()) {
        errs.email_claim = en ? 'Enter an email claim.' : '请填写邮箱声明';
      }
      if (!draft.verified_claim.trim()) {
        errs.verified_claim = en ? 'Enter an email verification claim.' : '请填写邮箱验证声明';
      } else if (draft.email_claim.trim() === draft.verified_claim.trim()) {
        errs.verified_claim = en
          ? 'Email claim and verification claim must differ.'
          : '邮箱声明与验证声明不能相同';
      }
    } else if (fam === 'custom') {
      if (
        draft.email_claim.trim() &&
        draft.verified_claim.trim() &&
        draft.email_claim.trim() === draft.verified_claim.trim()
      ) {
        errs.verified_claim = en
          ? 'Email claim and verification claim must differ.'
          : '邮箱声明与验证声明不能相同';
      }
    }
    if (fam === 'oidc' || fam === 'logto' || fam === 'custom') {
      const seen = new Set<string>();
      for (const rule of draft.group_rules) {
        const val = rule.value.trim();
        if (!val) {
          errs.group_rules = en ? 'Fill in every external group value.' : '请填写所有外部组标识';
          break;
        }
        if (seen.has(val)) {
          errs.group_rules = en ? 'External group values must be unique.' : '外部组标识不能重复';
          break;
        }
        seen.add(val);
      }
    }
    setFieldErrors(errs);
    setFormError('');
    return Object.keys(errs).length === 0;
  }

  function buildPayload(): Record<string, unknown> {
    const fam = draft.family;
    const base: Record<string, unknown> = {
      display_name: draft.display_name.trim(),
      enabled: draft.enabled,
      client_id: draft.client_id.trim(),
    };
    if (draft.client_secret.trim()) {
      base.client_secret = draft.client_secret;
    }

    if (BUILTIN_KEYS.has(fam)) {
      if (fam === 'entra' && draft.tenant_id.trim()) {
        base.tenant_id = draft.tenant_id.trim();
      }
      return base;
    }

    if (fam === 'qq') {
      return base;
    }

    if (fam === 'miaomc') {
      const headers: MIAOMCHeaders = {};
      if (draft.miaomc_headers.app_id.trim()) headers.app_id = draft.miaomc_headers.app_id.trim();
      if (draft.miaomc_headers.nonce.trim()) headers.nonce = draft.miaomc_headers.nonce.trim();
      if (draft.miaomc_headers.signature.trim())
        headers.signature = draft.miaomc_headers.signature.trim();
      if (draft.miaomc_headers.expired_at.trim())
        headers.expired_at = draft.miaomc_headers.expired_at.trim();
      if (draft.miaomc_headers.introspect.trim())
        headers.introspect = draft.miaomc_headers.introspect.trim();

      return {
        ...base,
        protocol: 'miaomc',
        base_url: draft.base_url.trim(),
        require_email: draft.require_email,
        miaomc_headers: headers,
      };
    }

    if (fam === 'rainbow') {
      const selectedChannels = draft.rainbow_types
        .map((ch) => ch.trim().toLowerCase())
        .filter((ch, idx, arr) => RAINBOW_TYPE_RE.test(ch) && arr.indexOf(ch) === idx);
      return {
        ...base,
        protocol: 'rainbow',
        base_url: draft.base_url.trim(),
        rainbow_type: selectedChannels[0] || 'qq',
        rainbow_types: selectedChannels,
        require_email: draft.require_email,
      };
    }

    if (fam === 'custom') {
      return {
        ...base,
        protocol: 'oauth2',
        auth_url: draft.auth_url.trim(),
        token_url: draft.token_url.trim(),
        userinfo_url: draft.userinfo_url.trim(),
        scopes: splitEntries(draft.scopes),
        pkce_enabled: draft.pkce_enabled,
        basic_auth: draft.basic_auth,
        require_email: draft.require_email,
        trust_email: draft.trust_email,
        mapping: {
          subject_claim: draft.subject_claim.trim(),
          name_claim: draft.name_claim.trim(),
          email_claim: draft.email_claim.trim(),
          verified_claim: draft.verified_claim.trim(),
          groups_claim: draft.groups_claim.trim(),
          group_rules: draft.group_rules.map((r) => ({
            value: r.value.trim(),
            group_id: r.group_id || defaultGroupId,
          })),
        },
      };
    }

    // OIDC / Logto
    const oidcPayload: Record<string, unknown> = {
      ...base,
      protocol: 'oidc',
      mapping: {
        name_claim: draft.name_claim.trim(),
        email_claim: draft.email_claim.trim(),
        verified_claim: draft.verified_claim.trim(),
        tenant_claim: draft.tenant_claim.trim(),
        allowed_tenants: splitEntries(draft.allowed_tenants),
        groups_claim: draft.groups_claim.trim(),
        group_rules: draft.group_rules.map((r) => ({
          value: r.value.trim(),
          group_id: r.group_id || defaultGroupId,
        })),
      },
    };
    if (!editing || draft.issuer.trim() !== (initial?.issuer || '').trim()) {
      oidcPayload.issuer = draft.issuer.trim();
    }
    return oidcPayload;
  }

  async function handleSave() {
    if (saving) return;
    if (!validateStep3()) return;
    setSaving(true);
    setFormError('');
    try {
      const key = draft.provider_key.trim().toLowerCase();
      await admin.saveLogin(key, buildPayload()).catch(settingsError(en));
      await refreshBootstrap();
      toast(
        editing
          ? en
            ? 'Provider settings saved'
            : '登录平台配置已保存'
          : en
            ? 'Provider added'
            : '已添加登录平台',
        'success',
      );
      onSaved();
      onClose();
    } catch (err) {
      if (err instanceof ApiError && err.fieldErrors && Object.keys(err.fieldErrors).length > 0) {
        setFieldErrors(err.fieldErrors);
        const hasStep2Err = Object.keys(err.fieldErrors).some((k) => STEP2_FIELDS.has(k));
        if (hasStep2Err) setStep(2);
        const summary = Object.values(err.fieldErrors).join(' / ');
        setFormError(summary || err.message);
      } else {
        setFormError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      setSaving(false);
    }
  }

  const platformChoices: Array<{
    kind: WizardPlatform;
    title: string;
    subtitle: string;
    disabled?: boolean;
    badge?: string;
    preview: { provider_key: string; protocol: string; rainbow_type?: string };
  }> = [
    {
      kind: 'miaomc',
      title: 'MIAOMC Passport',
      subtitle: en ? 'Ticket signing / Optional email' : '票据签名校验 / 免邮箱可选',
      preview: { provider_key: 'miaomc', protocol: 'miaomc' },
    },
    {
      kind: 'rainbow',
      title: en ? 'Rainbow Aggregated' : '彩虹聚合登录',
      subtitle: en
        ? 'Multi-select QQ / WeChat / Alipay channels'
        : '支持同时多选 QQ / 微信 / 支付宝等渠道',
      preview: { provider_key: 'rainbow', protocol: 'rainbow' },
    },
    {
      kind: 'custom',
      title: en ? 'Custom OAuth2' : '自定义 OAuth2',
      subtitle: en ? 'Standard endpoints / PKCE' : '标准端点配置 / 支持 PKCE',
      preview: { provider_key: 'custom', protocol: 'oauth2' },
    },
    {
      kind: 'github',
      title: 'GitHub',
      subtitle: en ? 'GitHub OAuth2 sign-in' : 'GitHub OAuth2 登录',
      disabled: githubExists,
      badge: githubExists ? (en ? 'Added' : '已添加') : undefined,
      preview: { provider_key: 'github', protocol: 'oauth2' },
    },
    {
      kind: 'google',
      title: 'Google',
      subtitle: en ? 'Google OIDC sign-in' : 'Google OIDC 登录',
      disabled: googleExists,
      badge: googleExists ? (en ? 'Added' : '已添加') : undefined,
      preview: { provider_key: 'google', protocol: 'oidc' },
    },
    {
      kind: 'entra',
      title: 'Microsoft Entra ID',
      subtitle: en ? 'Microsoft Entra ID OIDC' : '微软企业与个人账号 OIDC',
      disabled: entraExists,
      badge: entraExists ? (en ? 'Added' : '已添加') : undefined,
      preview: { provider_key: 'entra', protocol: 'oidc' },
    },
    {
      kind: 'oidc',
      title: 'OpenID Connect (OIDC)',
      subtitle: en ? 'Auto discovery / ID Token' : '自动发现配置 / 标准 OIDC',
      preview: { provider_key: 'oidc', protocol: 'oidc' },
    },
    {
      kind: 'logto',
      title: 'Logto',
      subtitle: en ? 'OIDC / Roles & organizations' : 'OIDC / 组织与角色映射',
      preview: { provider_key: 'logto', protocol: 'oidc' },
    },
    {
      kind: 'qq',
      title: en ? 'QQ Connect' : 'QQ 互联',
      subtitle: en ? 'Official QQ OAuth2' : '腾讯官方 QQ 互联',
      disabled: qqExists,
      badge: qqExists ? (en ? 'Added' : '已添加') : undefined,
      preview: { provider_key: 'qq', protocol: 'oauth2' },
    },
  ];

  const stepsMeta = [
    { num: 1 as const, label: en ? 'Platform' : '选择平台' },
    { num: 2 as const, label: en ? 'Credentials' : '接口与凭据' },
    { num: 3 as const, label: en ? 'Mapping & enable' : '映射与启用' },
  ];

  const customRainbowChannels = useMemo(
    () => draft.rainbow_types.filter((ch) => !PRESET_RAINBOW_SET.has(ch)),
    [draft.rainbow_types],
  );

  const fam = draft.family;
  const isBuiltin = BUILTIN_KEYS.has(fam);
  const showMapping = fam === 'custom' || fam === 'oidc' || fam === 'logto';
  const showRequireEmail = fam === 'miaomc' || fam === 'rainbow' || fam === 'custom';
  const hasCustomHeaders = Object.values(draft.miaomc_headers).some((v) => v.trim().length > 0);

  return (
    <dialog
      ref={dialogRef}
      className="oauth-wizard-dialog mp-dialog-anim"
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        if (!saving) onClose();
      }}
      onClick={(e) => {
        if (!saving && e.target === e.currentTarget) onClose();
      }}
    >
      <header className="oauth-wizard-head mp-hairline-b">
        <h2 id={titleId}>
          {editing
            ? `${en ? 'Configure' : '配置登录平台'} / ${initial.display_name}`
            : en
              ? 'Add login provider'
              : '新增登录平台'}
        </h2>
        <button
          type="button"
          className="adm-icon"
          aria-label={en ? 'Close' : '关闭'}
          disabled={saving}
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </header>

      <ol className="oauth-stepper mp-hairline-b" aria-label={en ? 'Setup steps' : '配置步骤'}>
        {stepsMeta.map((s) => {
          const st = step === s.num ? 'active' : s.num < step ? 'done' : 'pending';
          return (
            <li key={s.num} data-state={st} aria-current={st === 'active' ? 'step' : undefined}>
              <span className="oauth-step-badge">
                {st === 'done' ? <Check size={13} /> : s.num}
              </span>
              <span className="truncate">{s.label}</span>
            </li>
          );
        })}
      </ol>

      <div className="oauth-wizard-body">
        {step === 1 && (
          <div
            className="oauth-platform-grid"
            role="radiogroup"
            aria-label={en ? 'Choose login platform' : '选择登录平台'}
          >
            {platformChoices.map((choice) => {
              const selected = draft.family === choice.kind;
              return (
                <button
                  key={choice.kind}
                  type="button"
                  data-oauth-platform={choice.kind}
                  className="oauth-platform-card"
                  aria-pressed={selected}
                  disabled={choice.disabled}
                  onClick={() => selectPlatform(choice.kind)}
                  onDoubleClick={() => {
                    if (choice.disabled) return;
                    selectPlatform(choice.kind);
                    setStep(2);
                  }}
                >
                  <OAuthBrandAvatar provider={choice.preview} size={38} />
                  <span className="oauth-platform-info">
                    <strong>{choice.title}</strong>
                    <small>{choice.subtitle}</small>
                  </span>
                  {choice.badge ? (
                    <Badge tone="info">{choice.badge}</Badge>
                  ) : (
                    <Check size={16} className="oauth-platform-tick" aria-hidden="true" />
                  )}
                </button>
              );
            })}
          </div>
        )}

        {step === 2 && (
          <>
            <div className="oauth-callback-box" data-oauth-callback>
              <span className="oauth-callback-label">
                {en ? 'Callback URL (Redirect URI)' : '回调地址 (Callback URL)'}
              </span>
              <CopyValue text={callbackUrl} />
            </div>

            <div className="oauth-form-grid">
              {!isBuiltin && (
                <div className={'adm-field' + (fieldErrors.provider_key ? ' invalid' : '')}>
                  <label htmlFor="oauth-provider-key">
                    {(en ? 'Provider key' : '实例标识') + ' *'}
                  </label>
                  <input
                    id="oauth-provider-key"
                    name="provider_key"
                    value={draft.provider_key}
                    readOnly={editing || fam === 'qq'}
                    aria-invalid={!!fieldErrors.provider_key}
                    placeholder={fam === 'rainbow' ? 'rainbow' : `${fam}-1`}
                    onChange={(e) => {
                      patchDraft({
                        provider_key: e.target.value.toLowerCase(),
                        keyTouched: true,
                      });
                      clearFieldError('provider_key');
                    }}
                  />
                  {fieldErrors.provider_key && (
                    <span className="adm-invalid" role="alert">
                      {fieldErrors.provider_key}
                    </span>
                  )}
                </div>
              )}

              <div
                className={
                  'adm-field' +
                  (isBuiltin ? ' wide' : '') +
                  (fieldErrors.display_name ? ' invalid' : '')
                }
              >
                <label htmlFor="oauth-display-name">
                  {(en ? 'Display name' : '显示名称') + ' *'}
                </label>
                <input
                  id="oauth-display-name"
                  name="display_name"
                  value={draft.display_name}
                  aria-invalid={!!fieldErrors.display_name}
                  onChange={(e) => {
                    patchDraft({ display_name: e.target.value, nameTouched: true });
                    clearFieldError('display_name');
                  }}
                />
                {fieldErrors.display_name && (
                  <span className="adm-invalid" role="alert">
                    {fieldErrors.display_name}
                  </span>
                )}
              </div>

              {fam === 'miaomc' && (
                <div className={'adm-field wide' + (fieldErrors.base_url ? ' invalid' : '')}>
                  <label htmlFor="oauth-base-url">
                    {(en ? 'API base URL' : '接口地址 (Base URL)') + ' *'}
                  </label>
                  <input
                    id="oauth-base-url"
                    name="base_url"
                    type="url"
                    value={draft.base_url}
                    placeholder={DEFAULT_MIAOMC_BASE_URL}
                    aria-invalid={!!fieldErrors.base_url}
                    onChange={(e) => {
                      patchDraft({ base_url: e.target.value });
                      clearFieldError('base_url');
                    }}
                  />
                  {fieldErrors.base_url && (
                    <span className="adm-invalid" role="alert">
                      {fieldErrors.base_url}
                    </span>
                  )}
                </div>
              )}

              {fam === 'rainbow' && (
                <>
                  <div className={'adm-field wide' + (fieldErrors.base_url ? ' invalid' : '')}>
                    <label htmlFor="oauth-base-url">
                      {(en ? 'API base URL' : '接口域名') + ' *'}
                    </label>
                    <input
                      id="oauth-base-url"
                      name="base_url"
                      type="url"
                      value={draft.base_url}
                      placeholder={DEFAULT_RAINBOW_BASE_URL}
                      aria-invalid={!!fieldErrors.base_url}
                      onChange={(e) => {
                        patchDraft({ base_url: e.target.value });
                        clearFieldError('base_url');
                      }}
                    />
                    {fieldErrors.base_url && (
                      <span className="adm-invalid" role="alert">
                        {fieldErrors.base_url}
                      </span>
                    )}
                  </div>

                  <div
                    className={
                      'adm-field wide' +
                      (fieldErrors.rainbow_types ||
                      fieldErrors.rainbow_type ||
                      fieldErrors.rainbow_custom
                        ? ' invalid'
                        : '')
                    }
                  >
                    <div className="oauth-channel-head">
                      <span>{(en ? 'Login channels' : '登录渠道') + ' *'}</span>
                      <span className="oauth-channel-count">
                        {en
                          ? `${draft.rainbow_types.length} selected`
                          : `已选 ${draft.rainbow_types.length} 项`}
                      </span>
                    </div>
                    <div
                      className="oauth-rainbow-grid"
                      role="group"
                      aria-label={en ? 'Rainbow login channels' : '选择彩虹聚合登录渠道'}
                    >
                      {RAINBOW_CHANNEL_PRESETS.map((preset) => {
                        const checked = draft.rainbow_types.includes(preset.value);
                        return (
                          <button
                            key={preset.value}
                            type="button"
                            role="checkbox"
                            aria-checked={checked}
                            data-rainbow-channel={preset.value}
                            className="oauth-rainbow-card"
                            onClick={() => toggleRainbowChannel(preset.value)}
                          >
                            <OAuthProviderMark
                              provider={{
                                provider_key: 'rainbow',
                                protocol: 'rainbow',
                                rainbow_type: preset.value,
                              }}
                              size={18}
                            />
                            <span className="truncate">{en ? preset.en : preset.zh}</span>
                            <span className="oauth-rainbow-check" aria-hidden="true">
                              {checked && <Check size={11} strokeWidth={2.8} />}
                            </span>
                          </button>
                        );
                      })}
                    </div>

                    {customRainbowChannels.length > 0 && (
                      <div className="oauth-custom-chips">
                        {customRainbowChannels.map((ch) => (
                          <span
                            key={ch}
                            className="oauth-custom-chip"
                            data-rainbow-custom-chip={ch}
                          >
                            <span>{ch}</span>
                            <button
                              type="button"
                              className="oauth-custom-chip-remove"
                              aria-label={en ? `Remove ${ch}` : `移除 ${ch}`}
                              onClick={() => removeRainbowChannel(ch)}
                            >
                              <X size={12} />
                            </button>
                          </span>
                        ))}
                      </div>
                    )}

                    <div className="oauth-custom-add">
                      <input
                        id="oauth-rainbow-custom-input"
                        name="rainbow_custom_input"
                        value={draft.rainbow_custom_input}
                        placeholder={
                          en ? 'Custom channel code, e.g. douyin' : '自定义渠道标识，如 douyin'
                        }
                        aria-label={en ? 'Custom channel identifier' : '自定义渠道标识'}
                        aria-invalid={!!fieldErrors.rainbow_custom}
                        onChange={(e) => {
                          patchDraft({ rainbow_custom_input: e.target.value.toLowerCase() });
                          clearFieldError('rainbow_custom');
                        }}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter') {
                            e.preventDefault();
                            addCustomRainbowChannel();
                          }
                        }}
                      />
                      <button
                        type="button"
                        className="adm-secondary"
                        data-rainbow-add-custom
                        onClick={addCustomRainbowChannel}
                      >
                        {en ? 'Add' : '添加'}
                      </button>
                    </div>

                    {(fieldErrors.rainbow_custom ||
                      fieldErrors.rainbow_types ||
                      fieldErrors.rainbow_type) && (
                      <span className="adm-invalid" role="alert">
                        {fieldErrors.rainbow_custom ||
                          fieldErrors.rainbow_types ||
                          fieldErrors.rainbow_type}
                      </span>
                    )}
                  </div>
                </>
              )}

              {fam === 'custom' && (
                <>
                  <div className={'adm-field wide' + (fieldErrors.auth_url ? ' invalid' : '')}>
                    <label htmlFor="oauth-auth-url">
                      {(en ? 'Authorization URL' : '授权端点 (Auth URL)') + ' *'}
                    </label>
                    <input
                      id="oauth-auth-url"
                      name="auth_url"
                      type="url"
                      value={draft.auth_url}
                      placeholder="https://auth.example.com/oauth/authorize"
                      aria-invalid={!!fieldErrors.auth_url}
                      onChange={(e) => {
                        patchDraft({ auth_url: e.target.value });
                        clearFieldError('auth_url');
                      }}
                    />
                    {fieldErrors.auth_url && (
                      <span className="adm-invalid" role="alert">
                        {fieldErrors.auth_url}
                      </span>
                    )}
                  </div>

                  <div className={'adm-field' + (fieldErrors.token_url ? ' invalid' : '')}>
                    <label htmlFor="oauth-token-url">
                      {(en ? 'Token URL' : '令牌端点 (Token URL)') + ' *'}
                    </label>
                    <input
                      id="oauth-token-url"
                      name="token_url"
                      type="url"
                      value={draft.token_url}
                      placeholder="https://auth.example.com/oauth/token"
                      aria-invalid={!!fieldErrors.token_url}
                      onChange={(e) => {
                        patchDraft({ token_url: e.target.value });
                        clearFieldError('token_url');
                      }}
                    />
                    {fieldErrors.token_url && (
                      <span className="adm-invalid" role="alert">
                        {fieldErrors.token_url}
                      </span>
                    )}
                  </div>

                  <div className={'adm-field' + (fieldErrors.userinfo_url ? ' invalid' : '')}>
                    <label htmlFor="oauth-userinfo-url">
                      {(en ? 'UserInfo URL' : '用户信息端点 (UserInfo URL)') + ' *'}
                    </label>
                    <input
                      id="oauth-userinfo-url"
                      name="userinfo_url"
                      type="url"
                      value={draft.userinfo_url}
                      placeholder="https://auth.example.com/oauth/userinfo"
                      aria-invalid={!!fieldErrors.userinfo_url}
                      onChange={(e) => {
                        patchDraft({ userinfo_url: e.target.value });
                        clearFieldError('userinfo_url');
                      }}
                    />
                    {fieldErrors.userinfo_url && (
                      <span className="adm-invalid" role="alert">
                        {fieldErrors.userinfo_url}
                      </span>
                    )}
                  </div>
                </>
              )}

              {(fam === 'oidc' || fam === 'logto') && (
                <div className={'adm-field wide' + (fieldErrors.issuer ? ' invalid' : '')}>
                  <label htmlFor="oauth-issuer">
                    {(en ? 'Issuer URL' : '签发者地址 (Issuer)') + ' *'}
                  </label>
                  <input
                    id="oauth-issuer"
                    name="issuer"
                    type="url"
                    readOnly={editing}
                    value={draft.issuer}
                    placeholder={
                      fam === 'logto' ? 'https://tenant.logto.app/oidc' : 'https://id.example.com'
                    }
                    aria-invalid={!!fieldErrors.issuer}
                    onChange={(e) => {
                      patchDraft({ issuer: e.target.value });
                      clearFieldError('issuer');
                    }}
                  />
                  {fieldErrors.issuer && (
                    <span className="adm-invalid" role="alert">
                      {fieldErrors.issuer}
                    </span>
                  )}
                </div>
              )}

              <div className={'adm-field' + (fieldErrors.client_id ? ' invalid' : '')}>
                <label htmlFor="oauth-client-id">
                  {(fam === 'miaomc' || fam === 'qq'
                    ? 'App ID'
                    : fam === 'rainbow'
                      ? 'AppID'
                      : 'Client ID') + ' *'}
                </label>
                <input
                  id="oauth-client-id"
                  name="client_id"
                  autoComplete="off"
                  value={draft.client_id}
                  aria-invalid={!!fieldErrors.client_id}
                  onChange={(e) => {
                    patchDraft({ client_id: e.target.value });
                    clearFieldError('client_id');
                  }}
                />
                {fieldErrors.client_id && (
                  <span className="adm-invalid" role="alert">
                    {fieldErrors.client_id}
                  </span>
                )}
              </div>

              <div className={'adm-field' + (fieldErrors.client_secret ? ' invalid' : '')}>
                <label htmlFor="oauth-client-secret">
                  {(fam === 'miaomc'
                    ? 'App Secret'
                    : fam === 'rainbow' || fam === 'qq'
                      ? 'AppKey'
                      : 'Client Secret') + (initial?.secret_configured ? '' : ' *')}
                </label>
                <div className="oauth-secret-wrap">
                  <input
                    id="oauth-client-secret"
                    name="client_secret"
                    type={showSecret ? 'text' : 'password'}
                    autoComplete="new-password"
                    value={draft.client_secret}
                    placeholder={
                      initial?.secret_configured ? (en ? keepSecret(true) : '保留现有密钥') : ''
                    }
                    aria-invalid={!!fieldErrors.client_secret}
                    onChange={(e) => {
                      patchDraft({ client_secret: e.target.value });
                      clearFieldError('client_secret');
                    }}
                  />
                  <button
                    type="button"
                    className="adm-icon oauth-eye-btn"
                    aria-label={
                      showSecret
                        ? en
                          ? 'Hide secret'
                          : '隐藏密钥'
                        : en
                          ? 'Show secret'
                          : '显示密钥'
                    }
                    aria-pressed={showSecret}
                    onClick={() => setShowSecret((v) => !v)}
                  >
                    {showSecret ? <EyeOff size={16} /> : <Eye size={16} />}
                  </button>
                </div>
                {fieldErrors.client_secret && (
                  <span className="adm-invalid" role="alert">
                    {fieldErrors.client_secret}
                  </span>
                )}
              </div>

              {fam === 'entra' && (
                <div className={'adm-field wide' + (fieldErrors.tenant_id ? ' invalid' : '')}>
                  <label htmlFor="oauth-tenant-id">Tenant ID</label>
                  <input
                    id="oauth-tenant-id"
                    name="tenant_id"
                    value={draft.tenant_id}
                    placeholder="common"
                    onChange={(e) => {
                      patchDraft({ tenant_id: e.target.value });
                      clearFieldError('tenant_id');
                    }}
                  />
                  {fieldErrors.tenant_id && (
                    <span className="adm-invalid" role="alert">
                      {fieldErrors.tenant_id}
                    </span>
                  )}
                </div>
              )}

              {fam === 'custom' && (
                <div className={'adm-field wide' + (fieldErrors.scopes ? ' invalid' : '')}>
                  <label htmlFor="oauth-scopes">Scopes</label>
                  <input
                    id="oauth-scopes"
                    name="scopes"
                    value={draft.scopes}
                    placeholder="openid profile email"
                    onChange={(e) => {
                      patchDraft({ scopes: e.target.value });
                      clearFieldError('scopes');
                    }}
                  />
                </div>
              )}
            </div>

            {fam === 'custom' && (
              <div className="oauth-toggle-list">
                <label className="oauth-toggle-row">
                  <span>{en ? 'Enable PKCE (S256)' : '启用 PKCE (S256)'}</span>
                  <input
                    type="checkbox"
                    className="md-switch"
                    checked={draft.pkce_enabled}
                    onChange={(e) => patchDraft({ pkce_enabled: e.target.checked })}
                  />
                </label>
                <label className="oauth-toggle-row">
                  <span>
                    {en ? 'Use HTTP Basic Auth for token endpoint' : 'Token 请求使用 Basic Auth'}
                  </span>
                  <input
                    type="checkbox"
                    className="md-switch"
                    checked={draft.basic_auth}
                    onChange={(e) => patchDraft({ basic_auth: e.target.checked })}
                  />
                </label>
              </div>
            )}

            {fam === 'miaomc' && (
              <details
                className="oauth-advanced"
                open={hasCustomHeaders || !!fieldErrors.miaomc_headers}
              >
                <summary>{en ? 'Advanced custom header names' : '高级设置 / 自定义请求头'}</summary>
                <div className="oauth-form-grid">
                  {(
                    [
                      ['app_id', 'App ID Header', 'X-App-Id'],
                      ['nonce', 'Nonce Header', 'X-Nonce'],
                      ['signature', 'Signature Header', 'X-Signature'],
                      ['expired_at', 'Expired At Header', 'X-Expired-At'],
                      ['introspect', 'Introspect Header', 'X-Introspect'],
                    ] as const
                  ).map(([hKey, label, placeholder]) => (
                    <div key={hKey} className="adm-field">
                      <label htmlFor={`oauth-header-${hKey}`}>{label}</label>
                      <input
                        id={`oauth-header-${hKey}`}
                        value={draft.miaomc_headers[hKey]}
                        placeholder={placeholder}
                        onChange={(e) => {
                          patchDraft({
                            miaomc_headers: { ...draft.miaomc_headers, [hKey]: e.target.value },
                          });
                          clearFieldError('miaomc_headers');
                        }}
                      />
                    </div>
                  ))}
                </div>
                {fieldErrors.miaomc_headers && (
                  <span className="adm-invalid mt-2 block" role="alert">
                    {fieldErrors.miaomc_headers}
                  </span>
                )}
              </details>
            )}
          </>
        )}

        {step === 3 && (
          <>
            <div className="oauth-toggle-list">
              <label className="oauth-toggle-row">
                <span>{en ? 'Enable sign-in and account linking' : '允许登录与账号绑定'}</span>
                <input
                  type="checkbox"
                  className="md-switch"
                  checked={draft.enabled}
                  onChange={(e) => patchDraft({ enabled: e.target.checked })}
                />
              </label>
              {showRequireEmail && (
                <label className="oauth-toggle-row">
                  <span>{en ? 'Require email address' : '要求外部返回邮箱'}</span>
                  <input
                    type="checkbox"
                    className="md-switch"
                    checked={draft.require_email}
                    onChange={(e) => patchDraft({ require_email: e.target.checked })}
                  />
                </label>
              )}
              {fam === 'custom' && (
                <label className="oauth-toggle-row">
                  <span>{en ? 'Trust unverified email from provider' : '信任外部未验证邮箱'}</span>
                  <input
                    type="checkbox"
                    className="md-switch"
                    checked={draft.trust_email}
                    onChange={(e) => patchDraft({ trust_email: e.target.checked })}
                  />
                </label>
              )}
            </div>

            {showMapping && (
              <>
                <h3 className="oauth-section-title mp-hairline-t pt-3">
                  {en ? 'Claim mapping' : '用户字段映射'}
                </h3>
                <div className="oauth-form-grid">
                  {fam === 'custom' && (
                    <div className="adm-field">
                      <label htmlFor="oauth-subject-claim">
                        {en ? 'Subject claim' : '用户唯一标识声明 (subject)'}
                      </label>
                      <input
                        id="oauth-subject-claim"
                        value={draft.subject_claim}
                        placeholder="sub"
                        onChange={(e) => patchDraft({ subject_claim: e.target.value })}
                      />
                    </div>
                  )}
                  <div className={'adm-field' + (fieldErrors.name_claim ? ' invalid' : '')}>
                    <label htmlFor="oauth-name-claim">{en ? 'Name claim' : '昵称声明'}</label>
                    <input
                      id="oauth-name-claim"
                      value={draft.name_claim}
                      placeholder="name"
                      onChange={(e) => {
                        patchDraft({ name_claim: e.target.value });
                        clearFieldError('name_claim');
                      }}
                    />
                    {fieldErrors.name_claim && (
                      <span className="adm-invalid" role="alert">
                        {fieldErrors.name_claim}
                      </span>
                    )}
                  </div>
                  <div className={'adm-field' + (fieldErrors.email_claim ? ' invalid' : '')}>
                    <label htmlFor="oauth-email-claim">{en ? 'Email claim' : '邮箱声明'}</label>
                    <input
                      id="oauth-email-claim"
                      value={draft.email_claim}
                      placeholder="email"
                      onChange={(e) => {
                        patchDraft({ email_claim: e.target.value });
                        clearFieldError('email_claim');
                      }}
                    />
                    {fieldErrors.email_claim && (
                      <span className="adm-invalid" role="alert">
                        {fieldErrors.email_claim}
                      </span>
                    )}
                  </div>
                  <div className={'adm-field' + (fieldErrors.verified_claim ? ' invalid' : '')}>
                    <label htmlFor="oauth-verified-claim">
                      {en ? 'Email verified claim' : '邮箱验证声明'}
                    </label>
                    <input
                      id="oauth-verified-claim"
                      value={draft.verified_claim}
                      placeholder="email_verified"
                      onChange={(e) => {
                        patchDraft({ verified_claim: e.target.value });
                        clearFieldError('verified_claim');
                      }}
                    />
                    {fieldErrors.verified_claim && (
                      <span className="adm-invalid" role="alert">
                        {fieldErrors.verified_claim}
                      </span>
                    )}
                  </div>
                  {(fam === 'oidc' || fam === 'logto') && (
                    <>
                      <div className="adm-field">
                        <label htmlFor="oauth-tenant-claim">
                          {en ? 'Tenant claim' : '租户声明'}
                        </label>
                        <input
                          id="oauth-tenant-claim"
                          value={draft.tenant_claim}
                          placeholder={fam === 'logto' ? 'organizations' : 'tid'}
                          onChange={(e) => patchDraft({ tenant_claim: e.target.value })}
                        />
                      </div>
                      <div className="adm-field wide">
                        <label htmlFor="oauth-allowed-tenants">
                          {en ? 'Allowed tenants' : '允许的租户'}
                        </label>
                        <input
                          id="oauth-allowed-tenants"
                          value={draft.allowed_tenants}
                          placeholder={en ? 'Comma-separated tenant IDs' : '多个租户 ID 用逗号分隔'}
                          onChange={(e) => patchDraft({ allowed_tenants: e.target.value })}
                        />
                      </div>
                    </>
                  )}
                  <div className="adm-field">
                    <label htmlFor="oauth-groups-claim">{en ? 'Groups claim' : '用户组声明'}</label>
                    <input
                      id="oauth-groups-claim"
                      value={draft.groups_claim}
                      placeholder={fam === 'logto' ? 'roles' : 'groups'}
                      onChange={(e) => patchDraft({ groups_claim: e.target.value })}
                    />
                  </div>
                  <div className="flex items-end">
                    <button
                      type="button"
                      className="adm-secondary"
                      onClick={() =>
                        patchDraft({
                          group_rules: [
                            ...draft.group_rules,
                            {
                              id: (draft.group_rules.at(-1)?.id ?? 0) + 1,
                              value: '',
                              group_id: defaultGroupId,
                            },
                          ],
                        })
                      }
                    >
                      <Plus size={15} />
                      {en ? 'Add group rule' : '添加组映射'}
                    </button>
                  </div>
                </div>

                {draft.group_rules.length > 0 && (
                  <div className="grid gap-3">
                    {draft.group_rules.map((rule) => (
                      <div key={rule.id} className="oauth-rule-row">
                        <div className="adm-field">
                          <label>{en ? 'External claim value' : '外部组标识'}</label>
                          <input
                            value={rule.value}
                            onChange={(e) => {
                              patchDraft({
                                group_rules: draft.group_rules.map((r) =>
                                  r.id === rule.id ? { ...r, value: e.target.value } : r,
                                ),
                              });
                              clearFieldError('group_rules');
                            }}
                          />
                        </div>
                        <div className="adm-field">
                          <label>{en ? 'Local group' : '本地用户组'}</label>
                          <Select
                            label={en ? 'Local group' : '本地用户组'}
                            value={rule.group_id || defaultGroupId}
                            options={nonAdminGroups}
                            onChange={(val) =>
                              patchDraft({
                                group_rules: draft.group_rules.map((r) =>
                                  r.id === rule.id ? { ...r, group_id: val } : r,
                                ),
                              })
                            }
                          />
                        </div>
                        <button
                          type="button"
                          className="adm-secondary"
                          onClick={() =>
                            patchDraft({
                              group_rules: draft.group_rules.filter((r) => r.id !== rule.id),
                            })
                          }
                        >
                          {en ? 'Remove' : '移除'}
                        </button>
                      </div>
                    ))}
                  </div>
                )}
                {fieldErrors.group_rules && (
                  <span className="adm-invalid" role="alert">
                    {fieldErrors.group_rules}
                  </span>
                )}
              </>
            )}

            <dl className="oauth-summary-card">
              <dt>{en ? 'Platform' : '登录平台'}</dt>
              <dd>{familyLabel(fam, en)}</dd>
              {fam === 'rainbow' && (
                <>
                  <dt>{en ? 'Channels' : '启用渠道'}</dt>
                  <dd>
                    <div className="oauth-channel-badges">
                      {draft.rainbow_types.map((ch) => (
                        <span key={ch} className="oauth-channel-badge">
                          <OAuthProviderMark
                            provider={{
                              provider_key: 'rainbow',
                              protocol: 'rainbow',
                              rainbow_type: ch,
                            }}
                            size={13}
                          />
                          <span>{rainbowChannelLabel(ch, en)}</span>
                        </span>
                      ))}
                    </div>
                  </dd>
                </>
              )}
              <dt>{en ? 'Provider key' : '实例标识'}</dt>
              <dd className="oauth-summary-mono">{draft.provider_key.trim()}</dd>
              <dt>{en ? 'Callback URL' : '回调地址'}</dt>
              <dd className="oauth-summary-mono">{callbackUrl}</dd>
              <dt>{en ? 'Status' : '启用状态'}</dt>
              <dd>
                <Badge tone={draft.enabled ? 'success' : 'warn'}>
                  {draft.enabled
                    ? en
                      ? 'Enabled after save'
                      : '保存后立即启用'
                    : en
                      ? 'Saved as disabled'
                      : '仅保存暂不启用'}
                </Badge>
              </dd>
            </dl>
          </>
        )}

        <ErrorBar message={formError} />
      </div>

      <footer className="oauth-wizard-foot mp-hairline-t">
        {step > 1 && !(editing && step === 2) ? (
          <button
            type="button"
            className="adm-secondary"
            disabled={saving}
            onClick={() => {
              setFormError('');
              setStep((s) => (s === 3 ? 2 : 1));
            }}
          >
            {en ? 'Back' : '上一步'}
          </button>
        ) : (
          <button type="button" className="adm-secondary" disabled={saving} onClick={onClose}>
            {en ? 'Cancel' : '取消'}
          </button>
        )}

        <div className="oauth-wizard-foot-right">
          {step === 1 && (
            <button
              type="button"
              className="adm-primary"
              data-oauth-wizard-next
              onClick={() => setStep(2)}
            >
              {en ? 'Next' : '下一步'}
            </button>
          )}
          {step === 2 && (
            <button
              type="button"
              className="adm-primary"
              data-oauth-wizard-next
              onClick={() => {
                if (validateStep2()) setStep(3);
              }}
            >
              {en ? 'Next' : '下一步'}
            </button>
          )}
          {step === 3 && (
            <button
              type="button"
              className="adm-primary"
              data-oauth-wizard-save
              disabled={saving}
              onClick={() => void handleSave()}
            >
              {saving ? (en ? 'Saving…' : '保存中…') : en ? 'Save & finish' : '完成并保存'}
            </button>
          )}
        </div>
      </footer>
    </dialog>
  );
}

export default function OAuthProviders() {
  const { state, toast, refreshBootstrap } = useApp();
  const en = isEnglish(state.locale);
  const source = useResource(loadOAuthPage);
  const cached = useKeepPrevious(source.data);
  const [filter, setFilter] = useState<FilterTab>('all');
  const [wizard, setWizard] = useState<{ open: true; initial?: OAuthLogin } | null>(null);
  const [removeTarget, setRemoveTarget] = useState<OAuthLogin | null>(null);
  const [togglingKey, setTogglingKey] = useState<string>('');

  const skeletonColumns: TableSkeletonColumn[] = en
    ? [
        { label: 'Provider', kind: 'avatar-text' },
        { label: 'Protocol', kind: 'short', width: '160px' },
        { label: 'Linked users', kind: 'short', width: '110px' },
        { label: 'Status', kind: 'badge', width: '120px' },
        { label: 'Enabled', kind: 'short', width: '90px' },
        { label: 'Actions', kind: 'actions', width: '130px', align: 'right' },
      ]
    : [
        { label: '平台与名称', kind: 'avatar-text' },
        { label: '协议类型', kind: 'short', width: '160px' },
        { label: '已绑定用户', kind: 'short', width: '110px' },
        { label: '状态', kind: 'badge', width: '120px' },
        { label: '启用', kind: 'short', width: '90px' },
        { label: '操作', kind: 'actions', width: '130px', align: 'right' },
      ];

  if (!cached && source.error) {
    return <ErrorBar message={source.error} retry={source.reload} />;
  }

  if (!cached) {
    return (
      <div className="oauth-page">
        <div className="adm-panel oauth-panel">
          <TableSkeleton bordered={false} toolbar rows={6} columns={skeletonColumns} />
        </div>
      </div>
    );
  }

  const [providers, groups] = cached;
  const configuredProviders = providers.filter(isProviderConfigured);
  const counts = {
    all: configuredProviders.length,
    enabled: configuredProviders.filter((p) => p.enabled).length,
    custom: configuredProviders.filter((p) => p.custom === true).length,
  };
  const filtered = configuredProviders.filter((p) => {
    if (filter === 'enabled') return p.enabled;
    if (filter === 'custom') return p.custom === true;
    return true;
  });

  async function toggleEnabled(item: OAuthLogin, nextEnabled: boolean) {
    if (togglingKey) return;
    setTogglingKey(item.provider_key);
    try {
      await admin.saveLogin(item.provider_key, { enabled: nextEnabled }).catch(settingsError(en));
      await refreshBootstrap();
      toast(
        nextEnabled
          ? en
            ? `${item.display_name} enabled`
            : `已启用 ${item.display_name}`
          : en
            ? `${item.display_name} disabled`
            : `已停用 ${item.display_name}`,
        'success',
      );
      source.reload();
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setTogglingKey('');
    }
  }

  const filterLabels: Array<{ id: FilterTab; label: string; count: number }> = [
    { id: 'all', label: en ? 'All' : '全部', count: counts.all },
    { id: 'enabled', label: en ? 'Enabled' : '已启用', count: counts.enabled },
    { id: 'custom', label: en ? 'Custom' : '自定义实例', count: counts.custom },
  ];

  return (
    <div className="oauth-page">
      {source.error && <ErrorBar message={source.error} retry={source.reload} />}
      <section className="adm-panel oauth-panel">
        <div className="oauth-topbar mp-hairline-b">
          <div
            className="oauth-filters"
            role="group"
            aria-label={en ? 'Filter providers' : '筛选登录平台'}
          >
            {filterLabels.map((item) => (
              <button
                key={item.id}
                type="button"
                data-oauth-filter={item.id}
                aria-pressed={filter === item.id}
                className="oauth-chip"
                onClick={() => setFilter(item.id)}
              >
                <span>{item.label}</span>
                <span className="oauth-chip-count">{item.count}</span>
              </button>
            ))}
          </div>
          <div className="oauth-top-actions">
            <button
              type="button"
              className="adm-icon"
              aria-label={en ? 'Refresh' : '刷新'}
              title={en ? 'Refresh' : '刷新'}
              onClick={source.reload}
            >
              <RefreshCw size={16} />
            </button>
            <button
              type="button"
              className="adm-primary"
              data-oauth-add
              onClick={() => setWizard({ open: true })}
            >
              <Plus size={16} />
              <span>{en ? 'Add provider' : '新增登录平台'}</span>
            </button>
          </div>
        </div>

        {configuredProviders.length === 0 ? (
          <div className="adm-center adm-empty oauth-empty" data-oauth-empty>
            <div className="adm-art">
              <Inbox size={32} />
            </div>
            <span>{en ? 'No login providers configured' : '暂未配置第三方登录'}</span>
            <button
              type="button"
              className="adm-primary"
              data-oauth-empty-add
              onClick={() => setWizard({ open: true })}
            >
              <Plus size={16} />
              <span>{en ? 'Add provider' : '新增登录平台'}</span>
            </button>
          </div>
        ) : filtered.length === 0 ? (
          <Empty label={en ? 'No matching providers' : '没有匹配的登录平台'} />
        ) : (
          <Table
            head={
              en
                ? ['Provider', 'Protocol', 'Linked users', 'Status', 'Enabled', 'Actions']
                : ['平台与名称', '协议类型', '已绑定用户', '状态', '启用', '操作']
            }
          >
            {filtered.map((item) => {
              const busyRow = togglingKey === item.provider_key;
              const isRainbow = isRainbowProvider(item);
              return (
                <tr key={item.provider_key} data-oauth-row={item.provider_key}>
                  <td>
                    <div className="oauth-provider-cell">
                      <OAuthBrandAvatar provider={item} size={34} />
                      <div className="oauth-provider-name">
                        <strong title={item.display_name}>{item.display_name}</strong>
                        <span className="oauth-provider-key">{item.provider_key}</span>
                      </div>
                    </div>
                  </td>
                  <td>
                    {isRainbow ? (
                      <div className="oauth-protocol-cell">
                        <span className="oauth-protocol-pill">{en ? 'Rainbow' : '彩虹聚合'}</span>
                        <div className="oauth-channel-badges">
                          {rainbowChannelsOf(item).map((ch) => (
                            <span
                              key={ch}
                              className="oauth-channel-badge"
                              data-oauth-channel-badge={ch}
                            >
                              <OAuthProviderMark
                                provider={{
                                  provider_key: 'rainbow',
                                  protocol: 'rainbow',
                                  rainbow_type: ch,
                                }}
                                size={13}
                              />
                              <span>{rainbowChannelLabel(ch, en)}</span>
                            </span>
                          ))}
                        </div>
                      </div>
                    ) : (
                      <span className="oauth-protocol-pill">{providerProtocolLabel(item, en)}</span>
                    )}
                  </td>
                  <td className="tabular-nums">
                    {item.connected_count == null ? '—' : item.connected_count}
                  </td>
                  <td>
                    <StatusCell item={item} en={en} />
                  </td>
                  <td>
                    <label className="oauth-switch-cell">
                      <input
                        type="checkbox"
                        className="md-switch"
                        checked={item.enabled}
                        disabled={!!togglingKey}
                        aria-busy={busyRow}
                        aria-label={
                          (item.enabled ? (en ? 'Disable ' : '停用 ') : en ? 'Enable ' : '启用 ') +
                          item.display_name
                        }
                        onChange={(e) => void toggleEnabled(item, e.target.checked)}
                      />
                    </label>
                  </td>
                  <td>
                    <div className="adm-row">
                      <button
                        type="button"
                        className="adm-link"
                        data-oauth-configure={item.provider_key}
                        onClick={() => setWizard({ open: true, initial: item })}
                      >
                        {en ? 'Configure' : '配置'}
                      </button>
                      <button
                        type="button"
                        className="adm-link danger"
                        data-oauth-delete={item.provider_key}
                        onClick={() => setRemoveTarget(item)}
                      >
                        <Trash2 size={13} />
                        <span>{en ? 'Delete' : '删除'}</span>
                      </button>
                    </div>
                  </td>
                </tr>
              );
            })}
          </Table>
        )}
      </section>

      {wizard && (
        <OAuthWizardModal
          initial={wizard.initial}
          existing={configuredProviders}
          allProviders={providers}
          groups={groups}
          en={en}
          onClose={() => setWizard(null)}
          onSaved={() => source.reload()}
        />
      )}

      {removeTarget && (
        <ConfirmDialog
          title={en ? 'Delete provider' : '删除登录平台'}
          detail={
            en
              ? `Remove “${removeTarget.display_name}” (${removeTarget.provider_key}) and unlink its existing external identities?`
              : `删除「${removeTarget.display_name}」（${removeTarget.provider_key}）？已关联该平台的外部身份绑定将同步移除。`
          }
          message={en ? 'Provider deleted' : '已删除登录平台'}
          action={async () => {
            await admin.deleteLogin(removeTarget.provider_key);
            await refreshBootstrap();
          }}
          done={() => source.reload()}
          close={() => setRemoveTarget(null)}
        />
      )}
    </div>
  );
}
