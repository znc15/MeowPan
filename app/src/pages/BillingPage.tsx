import { useEffect } from 'react';
import { Icon } from '../components/ui/Icon';
import { storageDriverLabel } from '../lib/connectors';
import { useApp } from '../lib/store';

function formatQuotaBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined || Number.isNaN(bytes)) return '暂无数据';
  if (bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = bytes;
  let unit = 0;
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000;
    unit += 1;
  }
  return `${value >= 100 ? value.toFixed(0) : value >= 10 ? value.toFixed(1) : value.toFixed(2)} ${units[unit]}`;
}

export default function BillingPage() {
  const { state, refreshUser } = useApp();
  const animCls = state.animateEntrance ? 'md-stagger' : '';

  useEffect(() => {
    void refreshUser();
  }, [refreshUser]);

  const used = state.quotaUsedBytes;
  const reserved = state.quotaReservedBytes;
  const limit = state.quotaLimitBytes;
  const hasLimit = Number.isFinite(limit) && limit > 0;
  const usedPct = hasLimit ? Math.min(100, (used / limit) * 100) : 0;
  const reservedPct = hasLimit ? Math.min(100 - usedPct, (reserved / limit) * 100) : 0;
  const totalPct = hasLimit ? Math.min(100, ((used + reserved) / limit) * 100) : null;
  const remaining = hasLimit ? Math.max(0, limit - used - reserved) : null;

  return (
    <div className={`${animCls} md-view-enter space-y-5 pb-8`}>
      <div className="md-container rounded-[16px] p-5">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-[15px] font-semibold md-text">个人存储用量</h2>
              {state.features.billing_enabled ? (
                <span className="mp-status-info rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                  计费已启用
                </span>
              ) : null}
            </div>
            <div className="mt-1 text-[12px] md-text-variant">
              已用 {formatQuotaBytes(used)} / 总配额 {formatQuotaBytes(limit)}
            </div>
          </div>
          <span
            className="tabular-nums rounded-[8px] px-2.5 py-1 text-[12px] font-semibold"
            style={{
              backgroundColor: 'var(--md-primary-container)',
              color: 'var(--md-on-primary-container)',
            }}
          >
            {totalPct !== null ? `${totalPct.toFixed(1)}%` : '暂无数据'}
          </span>
        </div>

        <div className="md-sheet mt-4 flex h-3 w-full overflow-hidden rounded-full">
          <div
            className="h-full"
            style={{ width: `${usedPct}%`, backgroundColor: 'var(--md-primary)' }}
          />
          <div
            className="h-full"
            style={{ width: `${reservedPct}%`, backgroundColor: 'var(--rx-amber-9)' }}
          />
        </div>

        <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px] md-text-variant">
          <span className="inline-flex items-center gap-1.5">
            <span
              className="h-2.5 w-2.5 rounded-[3px]"
              style={{ backgroundColor: 'var(--md-primary)' }}
            />
            已用 {formatQuotaBytes(used)}
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span
              className="h-2.5 w-2.5 rounded-[3px]"
              style={{ backgroundColor: 'var(--rx-amber-9)' }}
            />
            预留中 {formatQuotaBytes(reserved)}
          </span>
          <span>剩余可用 {remaining === null ? '暂无数据' : formatQuotaBytes(remaining)}</span>
        </div>
      </div>

      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div className="md-container rounded-[16px] p-4">
          <div className="text-[12px] font-medium md-text-variant">已用空间</div>
          <div className="mt-1 text-[20px] font-semibold tabular-nums md-text">
            {formatQuotaBytes(used)}
          </div>
        </div>
        <div className="md-container rounded-[16px] p-4">
          <div className="text-[12px] font-medium md-text-variant">预留中</div>
          <div className="mt-1 text-[20px] font-semibold tabular-nums md-text">
            {formatQuotaBytes(reserved)}
          </div>
        </div>
        <div className="md-container rounded-[16px] p-4">
          <div className="text-[12px] font-medium md-text-variant">总配额</div>
          <div className="mt-1 text-[20px] font-semibold tabular-nums md-text">
            {formatQuotaBytes(limit)}
          </div>
        </div>
        <div className="md-container rounded-[16px] p-4">
          <div className="text-[12px] font-medium md-text-variant">剩余可用</div>
          <div className="mt-1 text-[20px] font-semibold tabular-nums md-text">
            {remaining === null ? '暂无数据' : formatQuotaBytes(remaining)}
          </div>
        </div>
      </div>

      <div className="md-container rounded-[16px] p-5">
        <h2 className="text-[15px] font-semibold md-text">按存储策略用量</h2>
        {state.policies.length === 0 ? (
          <div className="mt-4 text-[13px] md-text-variant">暂无存储策略数据</div>
        ) : (
          <div className="mt-3">
            {state.policies.map((policy, idx) => {
              const usedBytes = Math.max(0, Math.round(policy.usedGB * 1e9));
              const totalBytes = Math.max(0, Math.round(policy.totalGB * 1e9));
              const pct = totalBytes > 0 ? Math.min(100, (usedBytes / totalBytes) * 100) : 0;
              return (
                <div
                  key={policy.id || policy.value}
                  className={`py-3.5 ${idx > 0 ? 'mp-hairline-t' : ''}`}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <Icon name="database" className="h-4 w-4 shrink-0 md-text-variant" />
                      <span className="truncate text-[13px] font-semibold md-text">
                        {policy.label}
                      </span>
                      <span className="mp-status-info shrink-0 rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                        {storageDriverLabel(policy.driver)}
                      </span>
                    </div>
                    <span className="tabular-nums text-[12px] md-text-variant">
                      {formatQuotaBytes(usedBytes)} / {formatQuotaBytes(totalBytes)}
                    </span>
                  </div>
                  <div className="md-sheet mt-2 h-2 w-full overflow-hidden rounded-[6px]">
                    <div
                      className="h-full"
                      style={{ width: `${pct}%`, backgroundColor: 'var(--md-primary)' }}
                    />
                  </div>
                  <div className="mt-1 text-right text-[12px] tabular-nums md-text-variant">
                    {pct.toFixed(1)}%
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
