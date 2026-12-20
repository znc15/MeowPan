import { Crown } from 'lucide-react';
import { useApp } from '../lib/store';
import { bytes, when } from '../lib/resources';
import type { Catalog } from '../lib/api';
import { billingMessages, planName } from '../lib/i18n/billing';

export function SpaceMeter({
  total,
  used,
  reserved,
}: {
  total: number;
  used: number;
  reserved: number;
}) {
  const locale = useApp().state.locale;
  const t = billingMessages[locale];
  const pct = total > 0 ? Math.min(100, (100 * used) / total) : 0;
  const usedText = bytes(String(used), locale);
  const totalText = bytes(String(total), locale);
  const reservedText = bytes(String(reserved), locale);
  const remainingText = bytes(String(Math.max(0, total - used - reserved)), locale);
  return (
    <div className="mp-stack !gap-2">
      <div className="mp-split">
        <strong>
          {usedText} / {totalText}
        </strong>
        {total > 0 && <span className="mp-sub">{pct.toFixed(1)}%</span>}
      </div>
      <div
        className="mp-track"
        role="meter"
        aria-label={t.spaceUsedAria}
        aria-valuenow={pct}
        aria-valuemin={0}
        aria-valuemax={100}
      >
        <span style={{ width: pct + '%' }} />
        <span
          style={{ width: (total > 0 ? Math.min(100 - pct, (reserved * 100) / total) : 0) + '%' }}
        />
      </div>
      <div className="mp-row mp-sub">
        <span>{t.used(usedText)}</span>
        <span>
          <i className="mr-1 inline-block h-2 w-2 rounded-full bg-[var(--rx-amber-9)]" />
          {t.reserved(reservedText)}
        </span>
        <span>{t.remaining(remainingText)}</span>
      </div>
    </div>
  );
}
export function Membership({
  catalog,
  shortcut = false,
}: {
  catalog: Catalog;
  shortcut?: boolean;
}) {
  const { state, goNav } = useApp();
  const locale = state.locale;
  const t = billingMessages[locale];
  const m = catalog.membership;
  const plan = catalog.plans.find((p) => p.id === m.plan_id);
  const name = planName(locale, m.plan_id, plan?.name);
  const expiry = m.expires_at ? t.expiresAt(when(m.expires_at, locale)) : t.lifetime;
  return (
    <div className="mp-panel">
      <div className="mp-split">
        <div className="mp-row">
          <span className="mdui-block-primary grid h-11 w-11 place-items-center rounded-2xl">
            <Crown size={22} />
          </span>
          <div>
            <h2>{name}</h2>
            <small>
              {expiry} / {t.extraQuota(bytes(m.extra_quota_bytes, locale))}
            </small>
          </div>
        </div>
        {shortcut && (
          <button className="mp-tonal" onClick={() => goNav('billing')}>
            {t.membershipCenter}
          </button>
        )}
      </div>
      <SpaceMeter
        total={Number(m.quota_limit_bytes)}
        used={Number(m.quota_used_bytes)}
        reserved={Number(m.quota_reserved_bytes)}
      />
    </div>
  );
}
