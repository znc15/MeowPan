import { useState } from 'react';
import { Check, HardDrive, Ticket } from 'lucide-react';
import { api, type BillingOrder } from '../lib/api';
import {
  bytes,
  cycleLabels,
  money,
  orderLabels,
  useResource,
  useAction,
  value,
  when,
} from '../lib/resources';
import { useApp } from '../lib/store';
import { Tabs, Readout, Notice, Confirm } from '../components/ui/Common';
import { Membership } from '../features/Membership';
import CheckoutDialog from '../features/CheckoutDialog';
export default function BillingPage() {
  const { openModal, refreshBootstrap, refreshUser } = useApp();
  const catalog = useResource(api.billing.catalog),
    orders = useResource(api.billing.orders);
  const a = useAction(),
    redeem = useAction();
  const [cycle, select] = useState<'monthly' | 'yearly'>('monthly');
  function reload() {
    catalog.reload();
    orders.reload();
  }
  function checkout(order: BillingOrder) {
    openModal(<CheckoutDialog order={order} done={reload} />);
  }
  function buy(type: BillingOrder['type'], product_id: string) {
    void a.run(async () => {
      const order = await api.billing.createOrder({
        type,
        product_id,
        cycle: type === 'pack' ? 'once' : cycle,
      });
      orders.reload();
      checkout(order);
    }, '');
  }
  return (
    <div className="mp-stack">
      <Readout source={catalog}>
        {(c) => (
          <>
            <div className="mp-grid">
              <Membership catalog={c} />
              <form
                className="mp-panel"
                onSubmit={(e) => {
                  e.preventDefault();
                  const form = e.currentTarget;
                  const code = value(new FormData(form), 'code');
                  if (!code) return;
                  void redeem.run(
                    async () => {
                      await api.billing.redeem(code);
                      form.reset();
                      await Promise.all([refreshBootstrap(), refreshUser()]);
                    },
                    '兑换成功，权益已生效',
                    reload,
                  );
                }}
              >
                <h2 className="mp-row">
                  <Ticket size={19} />
                  兑换码激活
                </h2>
                <div className="flex gap-2">
                  <input
                    className="mp-input"
                    aria-label="兑换码"
                    required
                    autoComplete="off"
                    name="code"
                    placeholder="输入兑换码"
                  />
                  <button className="mp-tonal" disabled={redeem.busy}>
                    立即激活
                  </button>
                </div>
                <Notice error={redeem.error} />
              </form>
            </div>
            <div className="mp-split mt-2">
              <h2>会员套餐</h2>
              <Tabs items={{ monthly: '月付', yearly: '年付' }} current={cycle} onChange={select} />
            </div>
            <Notice error={a.error} />
            <div className="mp-grid">
              {c.plans.map((p) => {
                const cents = cycle === 'monthly' ? p.monthly_price_cents : p.yearly_price_cents;
                const current = p.id === c.membership.plan_id;
                return (
                  <section
                    key={p.id}
                    className={
                      'mp-panel !flex flex-col ' +
                      (current ? 'mp-hairline !border-[var(--md-primary)]' : '')
                    }
                  >
                    <div className="mp-split">
                      <h2>{p.name}</h2>
                      {current && <span className="mp-status-info mp-pill">当前套餐</span>}
                    </div>
                    <strong className="text-xl">
                      {cents === 0 ? '免费' : money(cents)}
                      {cents > 0 && <small> / {cycle === 'monthly' ? '月' : '年'}</small>}
                    </strong>
                    <div className="mp-row">
                      <HardDrive size={16} />
                      {bytes(p.quota_bytes)} 存储空间
                    </div>
                    <ul className="space-y-2 mb-2">
                      {p.benefits
                        ?.filter((b) => b.trim() !== bytes(p.quota_bytes))
                        .map((b, i) => (
                          <li className="flex gap-2" key={i}>
                            <Check className="mt-1 shrink-0 text-[var(--rx-green-11)]" size={15} />
                            {b}
                          </li>
                        ))}
                    </ul>
                    <button
                      disabled={a.busy || (current && cents === 0)}
                      className={current ? 'mp-tonal mt-auto' : 'mp-button mt-auto'}
                      onClick={() => buy('plan', p.id)}
                    >
                      {current ? (cents === 0 ? '使用中' : '续订') : '立即订阅'}
                    </button>
                  </section>
                );
              })}
            </div>
            {!c.plans.length && <p className="mp-empty">暂无可订阅套餐</p>}
            <h2 className="mt-2">容量扩容包</h2>
            <div className="mp-grid">
              {c.packs.map((p) => (
                <section key={p.id} className="mp-panel">
                  <div className="mp-split">
                    <h3>{p.name}</h3>
                    <small>{p.duration_days ? p.duration_days + ' 天' : '永久'}</small>
                  </div>
                  <strong className="text-xl">+ {bytes(p.quota_bytes)}</strong>
                  <button
                    className="mp-tonal"
                    disabled={a.busy || p.price_cents === 0}
                    onClick={() => buy('pack', p.id)}
                  >
                    {p.price_cents === 0 ? '待定价' : '购买 ' + money(p.price_cents)}
                  </button>
                </section>
              ))}
            </div>
            {!c.packs.length && <p className="mp-empty">暂无扩容包</p>}
          </>
        )}
      </Readout>
      <section className="mp-panel">
        <h2>我的订单</h2>
        <Readout source={orders}>
          {(list) =>
            list.length ? (
              list.map((o) => (
                <div key={o.id} className="mp-line mp-split">
                  <div>
                    <h3>
                      {o.product_name} / {cycleLabels[o.cycle]}
                    </h3>
                    <small>
                      {o.order_no} / {when(o.created_at)}
                    </small>
                  </div>
                  <div className="mp-row">
                    <strong>{money(o.amount_cents)}</strong>
                    <span
                      className={
                        'mp-pill ' +
                        (o.status === 'paid'
                          ? 'mp-status-success'
                          : o.status === 'pending'
                            ? 'mp-status-warn'
                            : 'md-container')
                      }
                    >
                      {orderLabels[o.status] ?? o.status}
                    </span>
                    {o.status === 'pending' && (
                      <>
                        <button className="mp-tonal" onClick={() => checkout(o)}>
                          继续支付
                        </button>
                        <button
                          className="mp-text"
                          onClick={() =>
                            openModal(
                              <Confirm
                                title="取消订单"
                                detail={'取消「' + o.product_name + '」的待支付订单？'}
                                action={async () => {
                                  await api.billing.cancel(o.id);
                                  orders.reload();
                                }}
                              />,
                            )
                          }
                        >
                          取消订单
                        </button>
                      </>
                    )}
                  </div>
                </div>
              ))
            ) : (
              <p className="mp-empty">暂无订单</p>
            )
          }
        </Readout>
      </section>
    </div>
  );
}
