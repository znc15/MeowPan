import { ApiError, type OAuthLogin } from '../../lib/api';

export function loginStatus(p: OAuthLogin, en: boolean) {
  if (p.available) return en ? 'Available' : '可用';
  if (p.enabled) return en ? 'Unavailable' : '不可用';
  return en ? 'Disabled' : '已停用';
}

export function linkedAccounts(count: number, en: boolean) {
  return en ? `Linked accounts: ${count}` : `已绑定 ${count} 个账号`;
}

export const keepSecret = (en: boolean) => (en ? 'Leave blank to keep existing' : '留空保留原值');

const fieldHints: Record<string, string> = {
  site_name: 'Enter a site name.',
  default_group_id: 'Select an existing user group.',
  default_policy_id: 'Select an enabled storage policy.',
  default_chunk_bytes: 'Enter a chunk size between 1 byte and 1 GiB.',
  default_parallel_parts: 'Enter an integer from 1 to 32.',
  max_upload_bytes: 'Enter an upload limit of at least 1 byte.',
  offline_max_size_bytes: 'Enter a task limit of at least 1 byte.',
  aria2_rpc_url: 'Enter an HTTP or HTTPS RPC URL without credentials, a query or a fragment.',
  allow: 'Enter complete domains, such as example.com.',
  deny: 'Enter complete domains, such as example.com.',
  smtp_host: 'Enter the SMTP hostname.',
  smtp_from: 'Enter a valid sender email address.',
  smtp_password: 'Enter the SMTP password for this account.',
  display_name: 'Enter a display name.',
  provider_key: 'Check the provider key format.',
  protocol: 'Unsupported login protocol.',
  base_url: 'Enter a valid HTTPS API base URL.',
  auth_url: 'Enter a valid HTTPS authorization URL.',
  token_url: 'Enter a valid HTTPS token URL.',
  userinfo_url: 'Enter a valid HTTPS userinfo URL.',
  rainbow_type: 'Enter a valid login channel identifier.',
  rainbow_types: 'Select at least one valid login channel.',
  miaomc_headers: 'Custom header names may only contain letters, digits and hyphens.',
  client_id: 'Enter the client ID.',
  client_secret: 'Enter the client secret.',
  tenant_id: 'Enter a valid tenant ID.',
  issuer: 'Check the HTTPS issuer URL and OIDC discovery settings.',
  redirect_uri: 'Set MEOWPAN_BASE_URL to the HTTPS site address.',
  mapping: 'Check the email verification claim, tenant IDs and group mappings.',
  provider: 'Unsupported CAPTCHA provider.',
  site_key: 'Enter a valid Site Key / Captcha ID.',
  secret: 'Enter a valid Secret Key / Captcha Key.',
  recaptcha_min_score: 'Minimum score must be between 0.1 and 0.9.',
};

export function settingsError(en: boolean) {
  return (error: unknown): never => {
    if (en && error instanceof ApiError && error.fieldErrors) {
      for (const name of Object.keys(error.fieldErrors)) {
        if (fieldHints[name]) error.fieldErrors[name] = fieldHints[name];
      }
    }
    throw error;
  };
}
