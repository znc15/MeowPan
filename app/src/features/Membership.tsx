import { Crown } from 'lucide-react';
import { useApp } from '../lib/store';
import { bytes, when } from '../lib/resources';
import type { Catalog } from '../lib/api';

export function SpaceMeter({
  total,
  used,
  reserved,
}: {
  total: number;
  used: number;
  reserved: number;
}) {
  const pct = total > 0 ? Math.min(100, (100 * used) / total) : 0;
  return (
    <div className="mp-stack !gap-2">
      <div className="mp-split">
        <strong>
          {bytes(String(used))} / {bytes(String(total))}
        </strong>
        {total > 0 && <span className="mp-sub">{pct.toFixed(1)}%</span>}
      </div>
      <div
        className="mp-track"
        role="meter"
        aria-label="已用空间"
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
        <span>已用 {bytes(String(used))}</span>
        <span>
          <i className="mr-1 inline-block h-2 w-2 rounded-full bg-[var(--rx-amber-9)]" />
          预留 {bytes(String(reserved))}
        </span>
        <span>剩余 {bytes(String(Math.max(0, total - used - reserved)))}</span>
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
  const m = catalog.membership;
  const name = catalog.plans.find((p) => p.id === m.plan_id)?.name ?? state.user.group;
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
              {m.expires_at ? when(m.expires_at) + ' 到期' : '长期有效'} / 已扩容{' '}
              {bytes(m.extra_quota_bytes)}
            </small>
          </div>
        </div>
        {shortcut && (
          <button className="mp-tonal" onClick={() => goNav('billing')}>
            会员中心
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
