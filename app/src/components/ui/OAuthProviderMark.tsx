import { KeyRound, ShieldCheck } from 'lucide-react';
import type { OAuthProviderDTO } from '../../lib/api';

export type ProviderIconInfo = {
  provider_key: string;
  protocol?: string;
  rainbow_type?: string;
  rainbow_types?: string[];
};

const RAINBOW_CHANNELS: Record<string, { zh: string; en: string }> = {
  qq: { zh: 'QQ', en: 'QQ' },
  wx: { zh: '微信', en: 'WeChat' },
  wechat: { zh: '微信', en: 'WeChat' },
  alipay: { zh: '支付宝', en: 'Alipay' },
  sina: { zh: '微博', en: 'Weibo' },
  weibo: { zh: '微博', en: 'Weibo' },
  baidu: { zh: '百度', en: 'Baidu' },
  microsoft: { zh: '微软', en: 'Microsoft' },
  dingtalk: { zh: '钉钉', en: 'DingTalk' },
  google: { zh: 'Google', en: 'Google' },
  github: { zh: 'GitHub', en: 'GitHub' },
};

export const RAINBOW_CHANNEL_PRESETS = [
  { value: 'qq', zh: 'QQ', en: 'QQ' },
  { value: 'wx', zh: '微信', en: 'WeChat' },
  { value: 'alipay', zh: '支付宝', en: 'Alipay' },
  { value: 'sina', zh: '微博', en: 'Weibo' },
  { value: 'baidu', zh: '百度', en: 'Baidu' },
  { value: 'microsoft', zh: '微软', en: 'Microsoft' },
  { value: 'dingtalk', zh: '钉钉', en: 'DingTalk' },
  { value: 'google', zh: 'Google', en: 'Google' },
  { value: 'github', zh: 'GitHub', en: 'GitHub' },
] as const;

export function isRainbowProvider(p: { provider_key: string; protocol?: string }): boolean {
  const key = p.provider_key.toLowerCase();
  const proto = (p.protocol || '').toLowerCase();
  return proto === 'rainbow' || key === 'rainbow' || key.startsWith('rainbow-');
}

export function rainbowChannelsOf(p: {
  rainbow_types?: string[];
  rainbow_type?: string;
}): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  const add = (raw?: string) => {
    const normalized = (raw || '').trim().toLowerCase();
    if (!normalized || seen.has(normalized)) return;
    seen.add(normalized);
    out.push(normalized);
  };
  if (Array.isArray(p.rainbow_types)) {
    for (const ch of p.rainbow_types) add(ch);
  }
  if (out.length === 0 && p.rainbow_type) {
    add(p.rainbow_type);
  }
  if (out.length === 0) {
    out.push('qq');
  }
  return out;
}

export function rainbowChannelLabel(channel: string | undefined, en: boolean): string {
  const key = (channel || '').trim().toLowerCase();
  if (!key) return '';
  const hit = RAINBOW_CHANNELS[key];
  if (hit) return en ? hit.en : hit.zh;
  return key.toUpperCase();
}

export function resolveProviderVisualKind(p: ProviderIconInfo): string {
  const key = p.provider_key.toLowerCase();
  const proto = (p.protocol || '').toLowerCase();
  const rtype = (p.rainbow_type || '').toLowerCase();
  if (key === 'google') return 'google';
  if (key === 'github') return 'github';
  if (key === 'entra') return 'microsoft';
  if (key === 'qq') return 'qq';
  if (proto === 'miaomc' || key === 'miaomc' || key.startsWith('miaomc-')) return 'miaomc';
  if (proto === 'rainbow' || key === 'rainbow' || key.startsWith('rainbow-')) {
    if (Array.isArray(p.rainbow_types) && p.rainbow_types.length > 1) return 'rainbow';
    const ch = (p.rainbow_types?.[0] || rtype || '').trim().toLowerCase();
    if (ch === 'qq' || (!ch && key === 'rainbow-qq')) return 'qq';
    if (ch === 'wx' || ch === 'wechat' || (!ch && key === 'rainbow-wx')) return 'wx';
    if (ch === 'alipay' || (!ch && key === 'rainbow-alipay')) return 'alipay';
    if (
      ch === 'sina' ||
      ch === 'weibo' ||
      (!ch && (key === 'rainbow-sina' || key === 'rainbow-weibo'))
    )
      return 'sina';
    if (ch === 'baidu' || (!ch && key === 'rainbow-baidu')) return 'baidu';
    if (ch === 'microsoft' || (!ch && key === 'rainbow-microsoft')) return 'microsoft';
    if (ch === 'dingtalk' || (!ch && key === 'rainbow-dingtalk')) return 'dingtalk';
    if (ch === 'google' || (!ch && key === 'rainbow-google')) return 'google';
    if (ch === 'github' || (!ch && key === 'rainbow-github')) return 'github';
    return 'rainbow';
  }
  if (key === 'logto' || key.startsWith('logto-')) return 'logto';
  if (proto === 'oidc' || key === 'oidc' || key.startsWith('oidc-')) return 'oidc';
  return 'custom';
}

export function providerProtocolLabel(
  p: Pick<OAuthProviderDTO, 'provider_key' | 'protocol' | 'rainbow_type' | 'rainbow_types'>,
  en: boolean,
): string {
  const key = p.provider_key.toLowerCase();
  const proto = (p.protocol || '').toLowerCase();
  if (proto === 'miaomc' || key === 'miaomc' || key.startsWith('miaomc-')) {
    return 'MIAOMC Passport';
  }
  if (proto === 'rainbow' || key === 'rainbow' || key.startsWith('rainbow-')) {
    const base = en ? 'Rainbow' : '彩虹聚合';
    if (Array.isArray(p.rainbow_types) && p.rainbow_types.length > 1) {
      return base;
    }
    const channel = rainbowChannelLabel(p.rainbow_types?.[0] || p.rainbow_type, en);
    return channel ? `${base} / ${channel}` : base;
  }
  if (key === 'qq') return en ? 'QQ Connect / OAuth2' : 'QQ 互联 / OAuth2';
  if (key === 'google' || key === 'entra') return 'OIDC';
  if (key === 'github') return 'OAuth2';
  if (key === 'logto' || key.startsWith('logto-')) return 'Logto / OIDC';
  if (proto === 'oidc' || key === 'oidc' || key.startsWith('oidc-')) return 'OIDC';
  return en ? 'Custom OAuth2' : '自定义 OAuth2';
}

export function OAuthProviderMark({
  provider,
  size = 18,
  className = '',
}: {
  provider: ProviderIconInfo;
  size?: number;
  className?: string;
}) {
  const kind = resolveProviderVisualKind(provider);

  switch (kind) {
    case 'google':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <path
            fill="#4285F4"
            d="M21.8 12.23c0-.72-.06-1.41-.18-2.08H12v3.94h5.5a4.7 4.7 0 0 1-2.04 3.09v2.56h3.3c1.93-1.78 3.04-4.4 3.04-7.51Z"
          />
          <path
            fill="#34A853"
            d="M12 22c2.76 0 5.07-.91 6.76-2.47l-3.3-2.56c-.91.61-2.08.98-3.46.98-2.66 0-4.91-1.8-5.72-4.21H2.87v2.64A10.2 10.2 0 0 0 12 22Z"
          />
          <path
            fill="#FBBC05"
            d="M6.28 13.74a6.12 6.12 0 0 1 0-3.48V7.62H2.87a10.2 10.2 0 0 0 0 8.76l3.41-2.64Z"
          />
          <path
            fill="#EA4335"
            d="M12 6.05c1.5 0 2.84.52 3.9 1.53l2.92-2.92C17.06 3.02 14.76 2 12 2a10.2 10.2 0 0 0-9.13 5.62l3.41 2.64c.81-2.41 3.06-4.21 5.72-4.21Z"
          />
        </svg>
      );
    case 'github':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          fill="currentColor"
          className={className}
          aria-hidden="true"
        >
          <path d="M12 2C6.48 2 2 6.58 2 12.22c0 4.52 2.87 8.35 6.84 9.7.5.1.68-.22.68-.49 0-.24-.01-.88-.01-1.73-2.78.62-3.37-1.37-3.37-1.37-.46-1.18-1.11-1.5-1.11-1.5-.91-.64.07-.62.07-.62 1 .07 1.53 1.05 1.53 1.05.9 1.56 2.35 1.11 2.92.85.09-.66.35-1.11.63-1.37-2.22-.26-4.56-1.14-4.56-5.06 0-1.12.39-2.03 1.03-2.75-.1-.26-.45-1.3.1-2.71 0 0 .84-.28 2.75 1.05a9.35 9.35 0 0 1 5 0c1.91-1.33 2.75-1.05 2.75-1.05.55 1.41.2 2.45.1 2.71.64.72 1.03 1.63 1.03 2.75 0 3.93-2.34 4.8-4.57 5.05.36.32.68.94.68 1.9 0 1.37-.01 2.47-.01 2.81 0 .27.18.6.69.49A10.22 10.22 0 0 0 22 12.22C22 6.58 17.52 2 12 2Z" />
        </svg>
      );
    case 'microsoft':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <rect x="3" y="3" width="8.5" height="8.5" rx="1.2" fill="#F25022" />
          <rect x="12.5" y="3" width="8.5" height="8.5" rx="1.2" fill="#7FBA00" />
          <rect x="3" y="12.5" width="8.5" height="8.5" rx="1.2" fill="#00A4EF" />
          <rect x="12.5" y="12.5" width="8.5" height="8.5" rx="1.2" fill="#FFB900" />
        </svg>
      );
    case 'qq':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <path
            fill="var(--rx-blue-10)"
            d="M12 2.5c-3.85 0-6.5 2.8-6.5 6.8 0 .7.07 1.35.18 1.95-1.2 1.38-2.08 3.2-2.08 4.65 0 .78.38 1.25.92 1.25.44 0 .92-.34 1.35-.86.34 1.15.96 2.13 1.78 2.83-.66.33-1.15.86-1.15 1.45 0 .76.95 1.28 2.45 1.28 1.25 0 2.34-.37 3.05-.92.71.55 1.8.92 3.05.92 1.5 0 2.45-.52 2.45-1.28 0-.59-.49-1.12-1.15-1.45.82-.7 1.44-1.68 1.78-2.83.43.52.91.86 1.35.86.54 0 .92-.47.92-1.25 0-1.45-.88-3.27-2.08-4.65.11-.6.18-1.25.18-1.95 0-4-2.65-6.8-6.5-6.8Z"
          />
          <circle cx="9.6" cy="8.7" r="1.05" fill="#fff" />
          <circle cx="14.4" cy="8.7" r="1.05" fill="#fff" />
          <path
            d="M9.5 11.4c1.5.9 3.5.9 5 0"
            stroke="#fff"
            strokeWidth="1.4"
            strokeLinecap="round"
            fill="none"
          />
        </svg>
      );
    case 'wx':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <path
            fill="var(--rx-green-10)"
            d="M9.4 4C5.3 4 2 6.8 2 10.2c0 1.9 1.05 3.6 2.7 4.75l-.68 2.25 2.45-1.22c.92.27 1.9.42 2.93.42.34 0 .67-.02 1-.06a5.5 5.5 0 0 1-.25-1.64c0-3.25 2.95-5.85 6.6-5.85.22 0 .44.01.66.03C16.75 6 13.4 4 9.4 4Z"
          />
          <path
            fill="var(--rx-green-9)"
            d="M16.75 10.1c-3.15 0-5.75 2.18-5.75 4.85 0 2.68 2.6 4.85 5.75 4.85.75 0 1.48-.12 2.15-.35l1.95.98-.54-1.8c1.32-.92 2.19-2.22 2.19-3.68 0-2.67-2.6-4.85-5.75-4.85Z"
          />
          <circle cx="14.9" cy="14.3" r="0.85" fill="#fff" />
          <circle cx="18.6" cy="14.3" r="0.85" fill="#fff" />
        </svg>
      );
    case 'alipay':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <rect x="2.5" y="2.5" width="19" height="19" rx="4.5" fill="var(--rx-blue-10)" />
          <path
            d="M7 8.4h10M12 6.2v4.6M8.2 10.8h7.6c-.45 2.8-2.25 5.15-5.5 6.4M9.2 13.2c2.2 1.3 5.1 2.7 8.2 3.8"
            stroke="#fff"
            strokeWidth="1.65"
            strokeLinecap="round"
            strokeLinejoin="round"
            fill="none"
          />
        </svg>
      );
    case 'sina':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <path
            fill="var(--rx-red-10)"
            d="M10.4 19.8c-4.3 0-7.7-2.2-7.7-5.2 0-2 1.6-4.5 4.2-6.4 2.4-1.7 4.7-2.2 5.4-1.3.4.5.2 1.4-.3 2.4 1.6-.6 3.2-.5 3.8.4.4.6.2 1.6-.4 2.5 1.9.7 3.1 2 3.1 3.4 0 2.5-3.6 4.2-8.1 4.2Z"
          />
          <ellipse cx="9.8" cy="15.3" rx="3.5" ry="2.4" fill="#fff" />
          <circle cx="9.3" cy="15.4" r="1.35" fill="var(--rx-red-12)" />
          <circle cx="8.9" cy="14.9" r="0.45" fill="#fff" />
          <path
            d="M15.6 6.2a4.6 4.6 0 0 1 4.2 4.2M15.9 9a2.1 2.1 0 0 1 1.9 1.9"
            stroke="var(--rx-amber-9)"
            strokeWidth="1.6"
            strokeLinecap="round"
            fill="none"
          />
        </svg>
      );
    case 'dingtalk':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <circle cx="12" cy="12" r="9.5" fill="var(--rx-blue-10)" />
          <path
            fill="#fff"
            d="M7.3 7.6c2.6.9 6.3 2 9.4 2.4.5.1.7.7.4 1.1-.8 1.2-2.2 2.4-3.7 3.1l1.9.1c.4 0 .6.5.3.8l-4.5 4.3c-.3.3-.9 0-.8-.5l.8-2.8-1.9-.2c-.4 0-.7-.4-.6-.8l.4-1.6c-1.5-.9-2.4-2.4-2.5-4.3 0-.8.3-1.4.8-1.6Z"
          />
        </svg>
      );
    case 'baidu':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <ellipse cx="7" cy="9.5" rx="1.8" ry="2.5" fill="var(--rx-blue-10)" />
          <ellipse cx="10.4" cy="6.6" rx="1.7" ry="2.4" fill="var(--rx-blue-10)" />
          <ellipse cx="14.2" cy="6.8" rx="1.7" ry="2.4" fill="var(--rx-blue-10)" />
          <ellipse cx="17.2" cy="10" rx="1.8" ry="2.4" fill="var(--rx-blue-10)" />
          <path
            fill="var(--rx-blue-10)"
            d="M12 11.4c-3.1 0-5.4 2.5-5.4 4.8 0 1.9 1.5 3.3 3.4 3.3 1 0 1.4-.3 2-.3s1 .3 2 .3c1.9 0 3.4-1.4 3.4-3.3 0-2.3-2.3-4.8-5.4-4.8Z"
          />
        </svg>
      );
    case 'miaomc':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <path
            fill="var(--rx-purple-10)"
            d="M5 6.2 8.6 9h6.8L19 6.2c.6-.45 1.5-.02 1.5.74v6.86c0 4.15-3.4 7.4-8.5 7.4s-8.5-3.25-8.5-7.4V6.94c0-.76.9-1.19 1.5-.74Z"
          />
          <circle cx="9.2" cy="13.4" r="1.2" fill="#fff" />
          <circle cx="14.8" cy="13.4" r="1.2" fill="#fff" />
          <path
            d="M10.4 16.4c.9.65 2.3.65 3.2 0"
            stroke="#fff"
            strokeWidth="1.4"
            strokeLinecap="round"
            fill="none"
          />
        </svg>
      );
    case 'rainbow':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
          fill="none"
        >
          <path
            d="M3.5 17a8.5 8.5 0 0 1 17 0"
            stroke="var(--rx-red-9)"
            strokeWidth="2.1"
            strokeLinecap="round"
          />
          <path
            d="M6.3 17a5.7 5.7 0 0 1 11.4 0"
            stroke="var(--rx-amber-9)"
            strokeWidth="2.1"
            strokeLinecap="round"
          />
          <path
            d="M9.1 17a2.9 2.9 0 0 1 5.8 0"
            stroke="var(--rx-blue-9)"
            strokeWidth="2.1"
            strokeLinecap="round"
          />
        </svg>
      );
    case 'logto':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 24 24"
          className={className}
          aria-hidden="true"
        >
          <rect x="3" y="3" width="18" height="18" rx="5" fill="var(--rx-purple-10)" />
          <path
            d="M8.5 8v8h7"
            stroke="#fff"
            strokeWidth="2.2"
            strokeLinecap="round"
            strokeLinejoin="round"
            fill="none"
          />
          <circle cx="15.5" cy="9" r="1.5" fill="var(--rx-amber-9)" />
        </svg>
      );
    case 'oidc':
      return (
        <ShieldCheck
          size={size}
          className={className}
          style={{ color: 'var(--rx-blue-11)' }}
          aria-hidden="true"
        />
      );
    case 'custom':
    default:
      return (
        <KeyRound
          size={size}
          className={className}
          style={{ color: 'var(--md-primary)' }}
          aria-hidden="true"
        />
      );
  }
}

export function OAuthBrandAvatar({
  provider,
  size = 34,
}: {
  provider: ProviderIconInfo;
  size?: number;
}) {
  const iconSize = Math.max(16, Math.round(size * 0.56));
  return (
    <span className="mp-oauth-avatar" style={{ width: size, height: size }} aria-hidden="true">
      <OAuthProviderMark provider={provider} size={iconSize} />
    </span>
  );
}
