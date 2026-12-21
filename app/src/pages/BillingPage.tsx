import { useRef, useState } from 'react';
import { Check, HardDrive, Ticket } from 'lucide-react';
import { api } from '../lib/api';
import {
  wallet,
  createPurchase,
  expired,
  type Purchase,
  type Wallet,
} from '../lib/billingPayments';
import type { Locale } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import {
  billingErrorText,
  billingMessages,
  cycleLabel,
  localizedBillingError,
  orderStatusLabel,
  paymentChannelLabel,
  pointsReasonLabel,
  productName,
} from '../lib/i18n/billing';
import {
  bytes,
  money,
  useAction,
  useKeepPrevious,
  useResource,
  value,
  when,
} from '../lib/resources';
import { useApp } from '../lib/store';
import { CollectionError, Notice, Popup, Tabs } from '../components/ui/Common';
import Pagination, { usePagination } from '../components/ui/Pagination';
import { CardGridSkeleton } from '../components/ui/Skeleton';
import { Membership } from '../features/Membership';
import CheckoutDialog from '../features/CheckoutDialog';
import { isNonChineseLocale } from '../lib/appearance';

const loadWallet = () => wallet({ page: 1 });
const EMPTY_ORDERS: Purchase[] = [];

function actionError(locale: Locale, error: unknown) {
  if (isNonChineseLocale(locale) && error instanceof Error) {
    const translated = localizedBillingError(locale, error);
    if (translated) return translated;
  }
  return formatError(locale, error);
}

function CancelOrderDialog({ order, done }: { order: Purchase; done: () => void }) {
  const { state, closeModal } = useApp();
  const locale = state.locale;
  const t = billingMessages[locale];
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function cancel() {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await api.billing.cancel(order.id);
      done();
      closeModal();
    } catch (e) {
      setError(actionError(locale, e));
      setBusy(false);
    }
  }
  return (
    <Popup title={t.cancelOrder}>
      <p>{t.cancelOrderDetail(productName(locale, order))}</p>
      <Notice error={error} />
      <div className="mp-end">
        <button type="button" className="mp-text" onClick={closeModal}>
          {t.keepOrder}
        </button>
        <button type="button" className="mp-danger" disabled={busy} onClick={() => void cancel()}>
          {t.confirmCancel}
        </button>
      </div>
    </Popup>
  );
}

export default function BillingPage() {
  const { state, openModal, refreshBootstrap, refreshUser } = useApp();
  const locale = state.locale;
  const en = isNonChineseLocale(locale);
  const t = billingMessages[locale];
  const points = useResource(loadWallet);
  const [recharge, topup] = useState('1000');
  const catalog = useResource(api.billing.catalog);
  const orders = useResource(api.billing.orders);
  const catalogData = useKeepPrevious(catalog.data, state.user.id);
  const pointsData = useKeepPrevious(points.data, state.user.id);
  const ordersData = useKeepPrevious(orders.data, state.user.id);
  const ordersTitle = useRef<HTMLHeadingElement>(null);
  const orderPage = usePagination(ordersData ?? EMPTY_ORDERS);
  const a = useAction(),
    redeem = useAction();
  const [cycle, select] = useState<'monthly' | 'yearly'>('monthly');
  const reloadLabel = en ? 'Reload' : '重新加载';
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

  const catalogSettled = catalogData !== undefined || Boolean(catalog.error);
  const pointsSettled = pointsData !== undefined || Boolean(points.error);
  const ordersSettled = ordersData !== undefined || Boolean(orders.error);
  if (!catalogSettled || !pointsSettled || !ordersSettled) {
    return <CardGridSkeleton variant="billing" />;
  }
  if (!catalogData && !pointsData && !ordersData) {
    return (
      <CollectionError
        centered
        error={catalog.error || points.error || orders.error || t.refresh}
        retry={reload}
      />
    );
  }

  const c = catalogData;
  const w = pointsData;
  const orderList = ordersData ?? EMPTY_ORDERS;

  return (
    <div className="mp-stack">
      {catalog.error && !c ? (
        <section className="mp-panel">
          <Notice error={catalog.error} />
          <button type="button" className="mp-text self-start" onClick={catalog.reload}>
            {reloadLabel}
          </button>
        </section>
      ) : c ? (
        <>
          {catalog.error && (
            <div className="mp-split">
              <Notice error={catalog.error} />
              <button type="button" className="mp-text" onClick={catalog.reload}>
                {reloadLabel}
              </button>
            </div>
          )}
          <div className="mp-grid">
            <Membership catalog={c} />
            <section className="mp-panel">
              {points.error && !w ? (
                <div className="mp-stack !gap-2">
                  <Notice error={points.error} />
                  <button type="button" className="mp-text self-start" onClick={points.reload}>
                    {reloadLabel}
                  </button>
                </div>
              ) : w ? (
                <>
                  {points.error && <Notice error={points.error} />}
                  <div className="mp-split">
                    <h2>{t.availablePoints(w.available.toLocaleString(locale))}</h2>
                    {w.frozen > 0 && (
                      <small>{t.frozenPoints(w.frozen.toLocaleString(locale))}</small>
                    )}
                  </div>
                  <form
                    className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_auto]"
                    onSubmit={(e) => {
                      e.preventDefault();
                      buy('points', String(Number(recharge)));
                    }}
                  >
                    <input
                      aria-label={t.pointsInputAria}
                      className="mp-input"
                      type="number"
                      required
                      min={1}
                      max={99999999}
                      value={recharge}
                      onChange={(e) => topup(e.target.value)}
                    />
                    <button className="mp-tonal w-full sm:w-auto" disabled={a.busy}>
                      {t.topUp(Number(recharge) > 0 ? money(Number(recharge), locale) : undefined)}
                    </button>
                  </form>
                  <small>{t.pointsHint(money(100, locale), w.share_bps / 100)}</small>
                </>
              ) : null}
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
                  t.redeemSuccess,
                  reload,
                );
              }}
            >
              <h2 className="mp-row">
                <Ticket size={19} />
                {t.redeemTitle}
              </h2>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_auto]">
                <input
                  className="mp-input"
                  aria-label={t.redeemAria}
                  required
                  autoComplete="off"
                  name="code"
                  placeholder={t.redeemPlaceholder}
                />
                <button className="mp-tonal w-full sm:w-auto" disabled={redeem.busy}>
                  {t.redeemAction}
                </button>
              </div>
              <Notice error={billingErrorText(locale, redeem.error)} />
            </form>
          </div>
          <Notice error={billingErrorText(locale, a.error)} />
          {c.plans.some((p) => p.monthly_price_cents || p.yearly_price_cents) && (
            <>
              <div className="mp-split mt-2">
                <h2>{t.plansTitle}</h2>
                <Tabs
                  items={{ monthly: t.monthly, yearly: t.yearly }}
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
                    const quotaText = bytes(p.quota_bytes, locale);
                    return (
                      <section
                        key={p.id}
                        className={
                          'mp-panel !flex flex-col ' +
                          (current ? 'mp-hairline !border-[var(--md-primary)]' : '')
                        }
                      >
                        <div className="mp-split">
                          <h2>
                            {productName(locale, {
                              type: 'plan',
                              product_id: p.id,
                              product_name: p.name,
                            })}
                          </h2>
                          {current && (
                            <span className="mp-status-info mp-pill">{t.currentPlanBadge}</span>
                          )}
                        </div>
                        <strong className="text-base">
                          {cents === 0
                            ? p.id === 'plan-free'
                              ? t.freePrice
                              : t.unpriced
                            : money(cents, locale)}
                          {cents > 0 && (
                            <small>{cycle === 'monthly' ? t.perMonth : t.perYear}</small>
                          )}
                        </strong>
                        <div className="mp-row">
                          <HardDrive size={16} />
                          {t.storageSpace(quotaText)}
                        </div>
                        <ul className="space-y-2 mb-2">
                          {p.benefits
                            ?.filter((b) => b.trim() !== quotaText)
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
                          type="button"
                          disabled={a.busy || cents === 0 || p.id === 'plan-free'}
                          className={current ? 'mp-tonal mt-auto' : 'mp-button mt-auto'}
                          onClick={() => buy('plan', p.id)}
                        >
                          {cents === 0
                            ? current
                              ? t.inUse
                              : p.id === 'plan-free'
                                ? t.basePlan
                                : t.unavailable
                            : current
                              ? t.renew
                              : t.subscribe}
                        </button>
                      </section>
                    );
                  })}
              </div>
            </>
          )}
          {c.packs.some((p) => p.price_cents > 0) && (
            <>
              <h2 className="mt-2">{t.packsTitle}</h2>
              <div className="mp-grid">
                {c.packs
                  .filter((p) => p.price_cents > 0)
                  .map((p) => (
                    <section key={p.id} className="mp-panel">
                      <div className="mp-split">
                        <h3>
                          {productName(locale, {
                            type: 'pack',
                            product_id: p.id,
                            product_name: p.name,
                          })}
                        </h3>
                        <small>
                          {p.duration_days
                            ? t.durationDays(p.duration_days.toLocaleString(locale))
                            : t.permanent}
                        </small>
                      </div>
                      <strong className="text-base">+ {bytes(p.quota_bytes, locale)}</strong>
                      <button
                        type="button"
                        className="mp-tonal"
                        disabled={a.busy || p.price_cents === 0}
                        onClick={() => buy('pack', p.id)}
                      >
                        {p.price_cents === 0 ? t.pricePending : t.buy(money(p.price_cents, locale))}
                      </button>
                    </section>
                  ))}
              </div>
            </>
          )}
        </>
      ) : null}
      <section className="mp-panel">
        <div className="mp-split">
          <h2 ref={ordersTitle} className="scroll-mt-4">
            {t.ordersTitle}
          </h2>
          <button type="button" className="mp-text" onClick={reload}>
            {t.refresh}
          </button>
        </div>
        {orders.error && !ordersData ? (
          <div className="mp-stack !gap-2">
            <Notice error={orders.error} />
            <button type="button" className="mp-text self-start" onClick={orders.reload}>
              {reloadLabel}
            </button>
          </div>
        ) : (
          <>
            {orders.error && <Notice error={orders.error} />}
            {orderList.length ? (
              orderPage.items.map((o) => (
                <div key={o.id} className="mp-line mp-split !items-start">
                  <div>
                    <h3>
                      {productName(locale, o)} / {cycleLabel(locale, o.cycle)}
                    </h3>
                    <small>
                      {o.order_no} / {when(o.created_at, locale)}
                      {o.payment_method && ' / ' + paymentChannelLabel(locale, o.payment_method)}
                      {o.expires_at &&
                        o.status === 'paid' &&
                        ' / ' + t.orderExpiresAt(when(o.expires_at, locale))}
                    </small>
                  </div>
                  <div className="mp-row">
                    <strong>{money(o.amount_cents, locale)}</strong>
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
                        ? t.refundRequired
                        : o.refund_request
                          ? t.refundProcessing
                          : o.status === 'paid' && o.refunded_cents
                            ? t.refundedAmount(money(o.refunded_cents ?? 0, locale))
                            : o.status === 'pending' && expired(o)
                              ? t.paymentLinkExpired
                              : orderStatusLabel(locale, o.status)}
                    </span>
                    {o.status === 'pending' && (
                      <>
                        {o.type === 'share' ? (
                          <small>{t.payFromShare}</small>
                        ) : (
                          !expired(o) && (
                            <button type="button" className="mp-tonal" onClick={() => checkout(o)}>
                              {o.payment_method === 'manual' ? t.viewProgress : t.continuePayment}
                            </button>
                          )
                        )}
                        {(!o.checkout_until || expired(o)) && (
                          <button
                            type="button"
                            className="mp-text"
                            onClick={() => openModal(<CancelOrderDialog order={o} done={reload} />)}
                          >
                            {t.cancelOrder}
                          </button>
                        )}
                      </>
                    )}
                  </div>
                </div>
              ))
            ) : (
              <p className="mp-empty">{t.noOrders}</p>
            )}
          </>
        )}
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
      {w && (
        <PointHistory key={w.entries[0]?.id ?? `page-${w.page ?? 1}-${w.total ?? 0}`} initial={w} />
      )}
    </div>
  );
}

function PointHistory({ initial }: { initial: Wallet }) {
  const { state } = useApp();
  const locale = state.locale;
  const t = billingMessages[locale];
  const [history, setHistory] = useState(initial);
  const title = useRef<HTMLElement>(null);
  const action = useAction();
  const entries = history.entries ?? [];
  return (
    <details className="mp-panel">
      <summary ref={title} className="scroll-mt-4 cursor-pointer font-semibold">
        {t.pointsHistory}
      </summary>
      <div className="mp-stack mt-4">
        {entries.length ? (
          entries.map((e) => (
            <div className="mp-line mp-split" key={e.id}>
              <div>
                <h3>{pointsReasonLabel(locale, e.reason)}</h3>
                <small>
                  {when(e.created_at, locale)}
                  {e.release_at && ' / ' + t.releaseAt(when(e.release_at, locale))}
                </small>
              </div>
              <strong className={e.delta > 0 ? 'text-[var(--rx-green-11)]' : ''}>
                {e.delta > 0 ? '+' : ''}
                {e.delta}
              </strong>
            </div>
          ))
        ) : (
          <p className="mp-empty">{t.noPointsHistory}</p>
        )}
        <Notice error={billingErrorText(locale, action.error)} />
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
