import { useRef, useState } from 'react';
import { Check, HardDrive, Ticket } from 'lucide-react';
import { api } from '../lib/api';
import {
  wallet,
  createPurchase,
  expired,
  channels,
  type Purchase,
  type Wallet,
} from '../lib/billingPayments';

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
import Pagination, { usePagination } from '../components/ui/Pagination';
import { Membership } from '../features/Membership';
import CheckoutDialog from '../features/CheckoutDialog';
const loadWallet = () => wallet({ page: 1 });
const reasons: Record<string, string> = {
  topup: '积分充值',
  redeem: '兑换码',
  purchase: '订单消费',
  refund: '订单退款',
  share: '分享收益',
  share_refund: '分享退款',
  topup_refund: '充值退款',
};
export default function BillingPage() {
  const { openModal, refreshBootstrap, refreshUser } = useApp();
  const points = useResource(loadWallet);
  const [recharge, topup] = useState('1000');
  const catalog = useResource(api.billing.catalog),
    orders = useResource(api.billing.orders);
  const [lastOrders, setLastOrders] = useState<Purchase[]>([]);
  const ordersTitle = useRef<HTMLHeadingElement>(null);
  if (orders.data && orders.data !== lastOrders) setLastOrders(orders.data);
  const orderPage = usePagination(orders.data ?? lastOrders);
  const a = useAction(),
    redeem = useAction();
  const [cycle, select] = useState<'monthly' | 'yearly'>('monthly');
  function reload() {
    catalog.reload();
    points.reload();
    orders.reload();
  }
  function checkout(order: Purchase) {
    openModal(<CheckoutDialog order={order} done={reload} />);
  }
  function buy(type: Purchase['type'], product_id: string) {
    void a.run(async () => {
      const order = await createPurchase(type, product_id, type === 'plan' ? cycle : 'once');
      orderPage.setPage(1);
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
              <section className="mp-panel">
                <Readout source={points}>
                  {(w) => (
                    <>
                      <div className="mp-split">
                        <h2>可用积分 {w.available.toLocaleString()}</h2>
                        {w.frozen > 0 && <small>冻结 {w.frozen.toLocaleString()}</small>}
                      </div>
                      <form
                        className="flex gap-2"
                        onSubmit={(e) => {
                          e.preventDefault();
                          buy('points', String(Number(recharge)));
                        }}
                      >
                        <input
                          aria-label="充值积分"
                          className="mp-input"
                          type="number"
                          required
                          min={1}
                          max={99999999}
                          value={recharge}
                          onChange={(e) => topup(e.target.value)}
                        />
                        <button className="mp-tonal" disabled={a.busy}>
                          充值 {Number(recharge) > 0 && money(Number(recharge))}
                        </button>
                      </form>
                      <small>100 积分抵 1 元 / 分享收益 {w.share_bps / 100}%</small>
                    </>
                  )}
                </Readout>
              </section>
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
            <Notice error={a.error} />
            {c.plans.some((p) => p.monthly_price_cents || p.yearly_price_cents) && (
              <>
                <div className="mp-split mt-2">
                  <h2>会员套餐</h2>
                  <Tabs
                    items={{ monthly: '月付', yearly: '年付' }}
                    current={cycle}
                    onChange={select}
                  />
                </div>
                <div className="mp-grid">
                  {c.plans
                    .filter(
                      (p) => p.id === 'plan-free' || p.monthly_price_cents || p.yearly_price_cents,
                    )
                    .map((p) => {
                      const cents =
                        cycle === 'monthly' ? p.monthly_price_cents : p.yearly_price_cents;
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
                          <strong className="text-base">
                            {cents === 0
                              ? p.id === 'plan-free'
                                ? '免费'
                                : '暂未定价'
                              : money(cents)}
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
                                  <Check
                                    className="mt-1 shrink-0 text-[var(--rx-green-11)]"
                                    size={15}
                                  />
                                  {b}
                                </li>
                              ))}
                          </ul>
                          <button
                            disabled={a.busy || cents === 0 || p.id === 'plan-free'}
                            className={current ? 'mp-tonal mt-auto' : 'mp-button mt-auto'}
                            onClick={() => buy('plan', p.id)}
                          >
                            {cents === 0
                              ? current
                                ? '使用中'
                                : p.id === 'plan-free'
                                  ? '基础套餐'
                                  : '暂未开放'
                              : current
                                ? '续订'
                                : '立即订阅'}
                          </button>
                        </section>
                      );
                    })}
                </div>
              </>
            )}
            {c.packs.some((p) => p.price_cents > 0) && (
              <>
                <h2 className="mt-2">容量扩容包</h2>
                <div className="mp-grid">
                  {c.packs
                    .filter((p) => p.price_cents > 0)
                    .map((p) => (
                      <section key={p.id} className="mp-panel">
                        <div className="mp-split">
                          <h3>{p.name}</h3>
                          <small>{p.duration_days ? p.duration_days + ' 天' : '永久'}</small>
                        </div>
                        <strong className="text-base">+ {bytes(p.quota_bytes)}</strong>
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
              </>
            )}
          </>
        )}
      </Readout>
      <section className="mp-panel">
        <div className="mp-split">
          <h2 ref={ordersTitle} className="scroll-mt-4">
            我的订单
          </h2>
          <button className="mp-text" onClick={reload}>
            刷新
          </button>
        </div>
        <Readout source={orders}>
          {(list) =>
            list.length ? (
              orderPage.items.map((o) => (
                <div key={o.id} className="mp-line mp-split">
                  <div>
                    <h3>
                      {o.product_name} / {cycleLabels[o.cycle]}
                    </h3>
                    <small>
                      {o.order_no} / {when(o.created_at)}
                      {o.payment_method && ' / ' + (channels[o.payment_method] ?? o.payment_method)}
                      {o.expires_at && o.status === 'paid' && ' / 到期 ' + when(o.expires_at)}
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
                      {o.refund_request === 'required'
                        ? '逾期到账，待退款'
                        : o.refund_request
                          ? '退款处理中'
                          : o.status === 'paid' && o.refunded_cents
                            ? '已退 ' + money(o.refunded_cents)
                            : o.status === 'pending' && expired(o)
                              ? '支付链接已过期'
                              : (orderLabels[o.status] ?? o.status)}
                    </span>
                    {o.status === 'pending' && (
                      <>
                        {o.type === 'share' ? (
                          <small>请从分享链接支付</small>
                        ) : (
                          !expired(o) && (
                            <button className="mp-tonal" onClick={() => checkout(o)}>
                              {o.payment_method === 'manual' ? '查看进度' : '继续支付'}
                            </button>
                          )
                        )}
                        {(!o.checkout_until || expired(o)) && (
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
                        )}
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
        <Pagination
          page={orderPage.page}
          pages={orderPage.pages}
          total={orderPage.total}
          onChange={(page) => {
            orderPage.setPage(page);
            ordersTitle.current?.scrollIntoView({ block: 'nearest' });
          }}
          disabled={!orders.data}
        />
      </section>
      {!!points.data?.entries.length && <PointHistory initial={points.data} />}
    </div>
  );
}

function PointHistory({ initial }: { initial: Wallet }) {
  const [history, setHistory] = useState(initial);
  const title = useRef<HTMLElement>(null);
  const action = useAction();
  return (
    <details className="mp-panel">
      <summary ref={title} className="scroll-mt-4 cursor-pointer font-semibold">
        积分明细
      </summary>
      <div className="mp-stack mt-4">
        {history.entries.map((e) => (
          <div className="mp-line mp-split" key={e.id}>
            <div>
              <h3>{reasons[e.reason] ?? e.reason}</h3>
              <small>
                {when(e.created_at)}
                {e.release_at && ' / ' + when(e.release_at) + ' 解冻'}
              </small>
            </div>
            <strong className={e.delta > 0 ? 'text-[var(--rx-green-11)]' : ''}>
              {e.delta > 0 ? '+' : ''}
              {e.delta}
            </strong>
          </div>
        ))}
        <Notice error={action.error} />
        <Pagination
          page={history.page ?? 1}
          pages={history.pages ?? 1}
          total={history.total}
          disabled={action.busy}
          onChange={(page) =>
            void action.run(async () => {
              setHistory(await wallet({ page }));
              title.current?.scrollIntoView({ block: 'nearest' });
            }, '')
          }
        />
      </div>
    </details>
  );
}
