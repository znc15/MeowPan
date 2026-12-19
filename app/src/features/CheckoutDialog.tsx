import { useEffect, useState } from 'react';
import { ArrowUpRight, RefreshCw } from 'lucide-react';
import { requestData } from '../lib/api';
import {
  channels,
  orderURL,
  wallet,
  expired,
  type Purchase,
  type Methods,
} from '../lib/billingPayments';
import { cycleLabels, money, useAction, useResource, when } from '../lib/resources';
import { useApp } from '../lib/store';
import { Popup, Notice, Readout, CopyButton } from '../components/ui/Common';
import { paymentQr } from './paymentQr';

function PayLink({ order }: { order: Purchase }) {
  const link = order.checkout_url;
  if (!link) return null;
  const native = ['wechat', 'alipay'].includes(order.payment_method);
  const qr = native ? paymentQr(link) : null;
  if (qr)
    return (
      <div className="grid justify-items-center gap-2">
        <svg
          width="244"
          height="244"
          className="max-w-full"
          viewBox="-4 -4 61 61"
          role="img"
          aria-label={channels[order.payment_method] + '付款码'}
          shapeRendering="crispEdges"
        >
          <rect x="-4" y="-4" width="61" height="61" fill="white" />
          <path
            fill="black"
            d={qr
              .flatMap((row, y) => row.map((v, x) => (v ? 'M' + x + ' ' + y + 'h1v1h-1z' : '')))
              .join('')}
          />
        </svg>
        <span>请用{channels[order.payment_method]}扫码</span>
      </div>
    );
  return (
    <a href={link} className="mp-button" target="_blank" rel="noopener noreferrer">
      打开{channels[order.payment_method]}
      <ArrowUpRight size={16} />
    </a>
  );
}

type PaymentProps = {
  order?: Purchase;
  amount: number;
  methods: Methods;
  pay: (method: string) => Promise<Purchase | { status: 'paid' }>;
  refresh: () => Promise<boolean>;
  onPaid: () => void;
};
export function PaymentPanel({ order, amount, methods, pay, refresh, onPaid }: PaymentProps) {
  const a = useAction();
  const [current, setCurrent] = useState<Purchase>();
  const [note, setNote] = useState('');
  const o = current ?? order;
  const method = o?.payment_method;
  const stale = o && expired(o);
  const waiting = method && !stale;
  useEffect(() => {
    if (!waiting) return;
    let live = true;
    const timer = window.setInterval(async () => {
      if (document.hidden) return;
      try {
        const paid = await refresh();
        if (!live) return;
        if (paid) {
          window.clearInterval(timer);
          onPaid();
        } else if (o && expired(o)) setNote('付款链接已过期');
      } catch {
        if (live) setNote('暂时无法查询，请手动刷新');
      }
    }, 5000);
    return () => {
      live = false;
      window.clearInterval(timer);
    };
  }, [waiting, refresh, onPaid, o]);
  const choices = methods.channels.filter(
    (m) => (m !== 'points' || o?.type !== 'points') && (!waiting || method === m),
  );
  function start(m: string) {
    void a.run(async () => {
      setNote('');
      const result = await pay(m);
      if (result.status === 'paid') {
        onPaid();
        return;
      }
      if (result.status !== 'pending') throw Error('订单已关闭，请刷新');
      setCurrent(result);
    }, '');
  }
  return (
    <div className="mp-stack">
      {waiting && o && (
        <div className="grid gap-2" aria-live="polite">
          {method === 'manual' ? (
            <>
              <strong>等待管理员确认到账</strong>
              <span>请向站点管理员提供订单号</span>
              <div className="mp-row">
                <code>{o.order_no}</code>
                <CopyButton text={o.order_no} />
              </div>
            </>
          ) : (
            <>
              <PayLink order={o} />
              <small>
                等待{channels[method]}确认
                {o.checkout_until ? ' / ' + when(o.checkout_until) + ' 前支付' : ''}
              </small>
            </>
          )}
        </div>
      )}
      {(!waiting || (!o?.checkout_url && method !== 'manual')) && (
        <div className="grid gap-2">
          {choices.map((m) => {
            const insufficient = m === 'points' && (methods.available ?? 0) < amount;
            return (
              <button
                type="button"
                className="mp-tonal !justify-between"
                key={m}
                disabled={a.busy || insufficient}
                onClick={() => start(m)}
              >
                {m === 'points'
                  ? '使用 ' + amount + ' 积分'
                  : waiting
                    ? '继续使用' + channels[m]
                    : channels[m]}
                <small>
                  {m === 'points'
                    ? insufficient
                      ? '可用积分不足'
                      : '余额 ' + methods.available
                    : money(amount)}
                </small>
              </button>
            );
          })}
          {!choices.length && <p>该支付渠道已停用</p>}
        </div>
      )}
      <Notice error={a.error} />
      {note && <small role="status">{note}</small>}
      {waiting && (
        <button
          type="button"
          className="mp-text"
          disabled={a.busy}
          onClick={() =>
            void a.run(async () => {
              if (await refresh()) onPaid();
              else setNote('尚未收到付款确认');
            }, '')
          }
        >
          <RefreshCw size={16} />
          刷新支付状态
        </button>
      )}
    </div>
  );
}

export default function CheckoutDialog({ order, done }: { order: Purchase; done: () => void }) {
  const { closeModal, refreshBootstrap, refreshUser, toast } = useApp();
  const source = useResource(wallet);
  const path = orderURL(order.id);
  return (
    <Popup title="订单支付">
      <div className="mp-panel">
        <div className="mp-split">
          <h2>{order.product_name}</h2>
          <strong>{money(order.amount_cents)}</strong>
        </div>
        <small>
          {cycleLabels[order.cycle]} / {order.order_no}
        </small>
      </div>
      <Readout source={source}>
        {(methods) => (
          <PaymentPanel
            order={order}
            amount={order.amount_cents}
            methods={methods}
            pay={async (payment_method) => {
              const result = await requestData<Purchase>(path + '/pay', {
                method: 'POST',
                body: { payment_method },
              });
              if (result.status !== 'paid') done();
              return result;
            }}
            refresh={async () => (await requestData<Purchase>(path)).status === 'paid'}
            onPaid={() => {
              closeModal();
              done();
              void Promise.all([refreshBootstrap(), refreshUser()]);
              toast('支付成功', 'success');
            }}
          />
        )}
      </Readout>
    </Popup>
  );
}
