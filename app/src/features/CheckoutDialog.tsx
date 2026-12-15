import { useEffect, useRef, useState } from 'react';
import { Icon } from '../components/ui/Icon';
import { nowFormatted } from '../lib/format';
import { useApp } from '../lib/store';
import type { Order, Plan } from '../lib/types';

const PAY_METHODS = [
  { value: 'Alipay', label: 'Alipay' },
  { value: 'WeChat Pay', label: 'WeChat' },
  { value: 'Card', label: 'Card' },
] as const;

type PayMethod = (typeof PAY_METHODS)[number]['value'];

const FAIL_REASON = '支付通道拒绝：余额不足或风控校验未通过';

export interface CheckoutDialogProps {
  type: Order['type'];
  targetId: string;
  titleZh: string;
  titleEn: string;
  amountCNY: number;
  addGB?: number;
  retryOrderId?: string;
}

function formatCurrency(cny: number): string {
  return new Intl.NumberFormat('zh-CN', { style: 'currency', currency: 'CNY' }).format(cny);
}

function makeOrderId(existing: Order[]): string {
  const d = new Date();
  const pad = (n: number) => String(n).padStart(2, '0');
  const date = `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}`;
  let seq = Math.floor(1000 + Math.random() * 9000);
  let id = `ORD-${date}-${seq}`;
  while (existing.some((o) => o.id === id)) {
    seq = seq >= 9999 ? 1000 : seq + 1;
    id = `ORD-${date}-${seq}`;
  }
  return id;
}

function addDays(dateStr: string, days: number): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(String(dateStr));
  const base = m
    ? new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
    : new Date(String(dateStr).replace(' ', 'T'));
  const d = Number.isNaN(base.getTime()) ? new Date() : base;
  d.setDate(d.getDate() + days);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function isYearlyOrder(order: Order, plan: Plan): boolean {
  if (order.itemZh.includes('年付') || /yearly/i.test(order.itemEn)) return true;
  if (order.itemZh.includes('月付') || /monthly/i.test(order.itemEn)) return false;
  return order.amountCNY === plan.yearlyCNY && plan.yearlyCNY !== plan.monthlyCNY;
}

export default function CheckoutDialog({
  type,
  targetId,
  titleZh,
  titleEn,
  amountCNY,
  addGB = 0,
  retryOrderId,
}: CheckoutDialogProps) {
  const { state, set, toast, closeModal } = useApp();
  const [method, setMethod] = useState<PayMethod>('Alipay');
  const [displayOrderId] = useState(() => retryOrderId ?? makeOrderId(state.orders));
  const [pending, setPending] = useState<'success' | 'failure' | null>(null);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    };
  }, []);

  const isPending = pending !== null;

  const retryOrder = retryOrderId ? state.orders.find((o) => o.id === retryOrderId) : undefined;
  const effType = retryOrder?.type ?? type;
  const effTargetId = retryOrder?.targetId ?? targetId;
  const effTitleZh = retryOrder?.itemZh ?? titleZh;
  const effAmountCNY = retryOrder?.amountCNY ?? amountCNY;
  const effPack =
    effType === 'pack' ? state.storagePacks.find((p) => p.id === effTargetId) : undefined;
  const effAddGB = retryOrder ? (effPack?.addGB ?? addGB) : addGB;

  const buildOrder = (
    id: string,
    status: Order['status'],
    createdAt: string,
    failReason: string,
  ): Order => ({
    id,
    itemZh: titleZh,
    itemEn: titleEn,
    type,
    targetId,
    amountCNY,
    method,
    status,
    createdAt,
    failReason,
  });

  const completeSuccess = () => {
    const now = nowFormatted();
    const currentRetryOrder = retryOrderId
      ? state.orders.find((o) => o.id === retryOrderId)
      : undefined;

    let paidOrderId: string;
    let paidType: Order['type'];
    let paidTargetId: string;
    let paidTitleZh: string;
    let paidTitleEn: string;

    if (currentRetryOrder) {
      paidOrderId = currentRetryOrder.id;
      paidType = currentRetryOrder.type;
      paidTargetId = currentRetryOrder.targetId;
      paidTitleZh = currentRetryOrder.itemZh;
      paidTitleEn = currentRetryOrder.itemEn;
      set('orders', (prev) =>
        prev.map((o) =>
          o.id === currentRetryOrder.id
            ? { ...o, status: 'paid', method, failReason: '', createdAt: now }
            : o,
        ),
      );
    } else {
      const paidOrder = buildOrder(displayOrderId, 'paid', now, '');
      paidOrderId = paidOrder.id;
      paidType = paidOrder.type;
      paidTargetId = paidOrder.targetId;
      paidTitleZh = paidOrder.itemZh;
      paidTitleEn = paidOrder.itemEn;
      set('orders', (prev) => [paidOrder, ...prev]);
    }

    if (paidType === 'pack') {
      const pack = state.storagePacks.find((p) => p.id === paidTargetId);
      const addGBToApply = pack?.addGB ?? effAddGB;
      if (addGBToApply > 0) {
        set('quotaTotalGB', (prev) => prev + addGBToApply);
        set('purchasedPacks', (prev) => [
          {
            id: 'pp-' + Date.now(),
            labelZh: paidTitleZh,
            labelEn: paidTitleEn,
            addGB: addGBToApply,
            date: now.slice(0, 10),
            orderId: paidOrderId,
          },
          ...prev,
        ]);
      }
    } else if (paidType === 'plan') {
      const plan = state.plans.find((p) => p.id === paidTargetId);
      if (plan) {
        const yearly = currentRetryOrder
          ? isYearlyOrder(currentRetryOrder, plan)
          : state.billingCycle === 'yearly';
        const days = yearly ? 365 : 30;
        set('membership', (prev) => ({
          ...prev,
          tierId: plan.id,
          daysLeft: Math.max(0, prev.daysLeft) + days,
          expiresAt: addDays(prev.expiresAt, days),
          autoRenew: true,
        }));
        set('quotaTotalGB', (prev) => Math.max(prev, plan.quotaGB));
        set('user', (prev) => ({ ...prev, group: `${plan.nameEn} 会员` }));
      }
    }

    closeModal();
    toast('支付成功');
  };

  const completeFailure = () => {
    const now = nowFormatted();
    const retryOrder = retryOrderId ? state.orders.find((o) => o.id === retryOrderId) : undefined;

    if (retryOrder) {
      set('orders', (prev) =>
        prev.map((o) =>
          o.id === retryOrder.id
            ? { ...o, status: 'failed', method, failReason: FAIL_REASON, createdAt: now }
            : o,
        ),
      );
    } else {
      const failedOrder = buildOrder(displayOrderId, 'failed', now, FAIL_REASON);
      set('orders', (prev) => [failedOrder, ...prev]);
    }

    closeModal();
    toast('支付失败', 'error');
  };

  const schedule = (kind: 'success' | 'failure') => {
    if (isPending) return;
    setPending(kind);
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      if (kind === 'success') completeSuccess();
      else completeFailure();
    }, 900);
  };

  const handleCancel = () => {
    if (isPending) return;
    const now = nowFormatted();
    const retryOrder = retryOrderId ? state.orders.find((o) => o.id === retryOrderId) : undefined;
    let cancelledId: string;

    if (retryOrder) {
      cancelledId = retryOrder.id;
      set('orders', (prev) =>
        prev.map((o) =>
          o.id === retryOrder.id
            ? { ...o, status: 'cancelled', method, failReason: '', createdAt: now }
            : o,
        ),
      );
    } else {
      cancelledId = displayOrderId;
      const cancelledOrder = buildOrder(displayOrderId, 'cancelled', now, '');
      set('orders', (prev) => [cancelledOrder, ...prev]);
    }

    closeModal();
    toast(`已取消支付（${cancelledId}）`);
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <div className="text-lg font-semibold md-text">确认订单与支付</div>
        <button
          type="button"
          data-close-modal
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
        <div className="md-container rounded-[14px] p-4">
          <div className="flex items-center justify-between">
            <span className="font-semibold md-text">{effTitleZh}</span>
            <span
              className="tabular-nums text-[20px] font-bold"
              style={{ color: 'var(--md-primary)' }}
            >
              {formatCurrency(effAmountCNY)}
            </span>
          </div>
          <div className="mt-1 flex items-center justify-between text-[12px] md-text-variant">
            <span>订单号</span>
            <span className="font-mono">{displayOrderId}</span>
          </div>
          {effAddGB ? (
            <div className="mt-1 text-[12px] text-emerald-600 dark:text-emerald-400">
              支付成功后存储空间将立即增加 +{effAddGB} GB
            </div>
          ) : null}
        </div>
        <div>
          <div className="mb-2 text-[12px] font-semibold md-text-variant">支付方式</div>
          <div className="grid grid-cols-3 gap-2" id="checkout-methods">
            {PAY_METHODS.map((m) => (
              <label
                key={m.value}
                className="md-container flex cursor-pointer items-center justify-center gap-1.5 rounded-[10px] p-2.5 text-[12px] font-semibold"
              >
                <input
                  type="radio"
                  name="pay-method"
                  value={m.value}
                  checked={method === m.value}
                  onChange={() => setMethod(m.value)}
                  className="accent-[var(--md-primary)]"
                />{' '}
                {m.label}
              </label>
            ))}
          </div>
        </div>
        <div id="checkout-feedback" className="hidden rounded-[12px] p-3 text-[12px]"></div>
        <div className="space-y-2 pt-1">
          <button
            type="button"
            id="pay-confirm-ok"
            disabled={isPending}
            onClick={() => schedule('success')}
            className="md-btn-filled md-ripple flex h-10 w-full items-center justify-center gap-2 rounded-[10px] text-[13px] font-semibold disabled:cursor-not-allowed disabled:opacity-70"
          >
            <Icon
              name={pending === 'success' ? 'rotate-cw' : 'check-circle-2'}
              className={`h-4 w-4 ${pending === 'success' ? 'animate-spin' : ''}`}
            />
            <span>{pending === 'success' ? '支付处理中…' : '确认支付（成功）'}</span>
          </button>
          <div className="grid grid-cols-2 gap-2">
            <button
              type="button"
              id="pay-sim-fail"
              disabled={isPending}
              onClick={() => schedule('failure')}
              className="md-ripple flex h-9 items-center justify-center gap-1.5 rounded-[10px] text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
              style={{
                backgroundColor: 'color-mix(in srgb, var(--rx-red-9) 12%, transparent)',
                color: 'var(--rx-red-11)',
              }}
            >
              <Icon
                name={pending === 'failure' ? 'rotate-cw' : 'alert-circle'}
                className={`h-3.5 w-3.5 ${pending === 'failure' ? 'animate-spin' : ''}`}
              />
              <span>{pending === 'failure' ? '支付处理中…' : '模拟支付失败'}</span>
            </button>
            <button
              type="button"
              id="pay-sim-cancel"
              disabled={isPending}
              onClick={handleCancel}
              className="md-btn-tonal md-ripple flex h-9 items-center justify-center gap-1.5 rounded-[10px] text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
            >
              <Icon name="x-circle" className="h-3.5 w-3.5" />
              <span>取消支付</span>
            </button>
          </div>
        </div>
      </div>
    </>
  );
}
