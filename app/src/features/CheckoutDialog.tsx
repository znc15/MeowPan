import { useCallback, useEffect, useMemo, useState } from 'react';
import { ArrowUpRight, RefreshCw } from 'lucide-react';
import { requestData } from '../lib/api';
import { orderURL, wallet, expired, type Purchase, type Methods } from '../lib/billingPayments';
import type { Locale } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import {
  billingMessages,
  cycleLabel,
  localizedBillingError,
  paymentChannelLabel,
  pointsLabel,
  productName,
} from '../lib/i18n/billing';
import { money, useResource, when } from '../lib/resources';
import { useApp } from '../lib/store';
import { Popup, Notice, Readout, CopyButton } from '../components/ui/Common';
import { paymentQr } from './paymentQr';
import { isNonChineseLocale } from '../lib/appearance';

function checkoutError(locale: Locale, error: unknown) {
  if (isNonChineseLocale(locale) && error instanceof Error) {
    const translated = localizedBillingError(locale, error);
    if (translated) return translated;
  }
  return formatError(locale, error);
}

// Keep the original error so switching languages doesn't reload the order.
export function useCheckoutResource<T>(load: () => Promise<T>) {
  const { locale } = useApp().state;
  const { data: result, reload } = useResource(
    useCallback(async () => {
      try {
        return { data: await load() };
      } catch (error) {
        return { error };
      }
    }, [load]),
  );
  return {
    data: result?.data,
    error: result?.error ? checkoutError(locale, result.error) : undefined,
    reload,
  };
}

function PayLink({
  order,
  channel,
  en,
  locale,
}: {
  order: Purchase;
  channel: string;
  en: boolean;
  locale: Locale;
}) {
  const t = billingMessages[locale];
  const link = order.checkout_url;
  const native = ['wechat', 'alipay'].includes(order.payment_method);
  const path = useMemo(() => {
    if (!native || !link) return;
    return paymentQr(link)
      ?.flatMap((row, y) => row.map((v, x) => (v ? 'M' + x + ' ' + y + 'h1v1h-1z' : '')))
      .join('');
  }, [link, native]);
  if (!link) return null;
  if (path)
    return (
      <div className="grid grid-cols-1 justify-items-center gap-2">
        <svg
          width="244"
          height="244"
          className="h-auto max-w-full"
          viewBox="-4 -4 61 61"
          role="img"
          aria-label={t.qrLabel(channel)}
          shapeRendering="crispEdges"
        >
          <rect x="-4" y="-4" width="61" height="61" fill="white" />
          <path fill="black" d={path} />
        </svg>
        <span>{t.scanWith(channel)}</span>
      </div>
    );
  return (
    <a
      href={link}
      className="mp-button !whitespace-normal"
      target="_blank"
      rel="noopener noreferrer"
    >
      {en && order.payment_method === 'custom' ? t.openPaymentPage : t.openChannel(channel)}
      <ArrowUpRight size={16} className="shrink-0" />
    </a>
  );
}

type PaymentProps = {
  order?: Purchase;
  priceNotice?: string;
  amount: number;
  methods: Methods;
  pay: (method: string) => Promise<Purchase | { status: 'paid' }>;
  refresh: () => Promise<boolean>;
  onPaid: () => void;
};
export function PaymentPanel({
  order,
  priceNotice,
  amount,
  methods,
  pay,
  refresh,
  onPaid,
}: PaymentProps) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const t = billingMessages[locale];
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [current, setCurrent] = useState<Purchase>();
  const [note, setNote] = useState<'expired' | 'offline' | 'pending'>();
  const notes = {
    expired: t.linkExpired,
    offline: t.refreshManually,
    pending: t.notConfirmed,
  };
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
        } else if (o && expired(o)) setNote('expired');
        else setNote((prev) => (prev === 'offline' ? undefined : prev));
      } catch {
        if (live) setNote('offline');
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
  const price = useMemo(() => money(amount, locale), [amount, locale]);
  async function submit(m?: string) {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    setNote(undefined);
    try {
      if (!m) {
        if (await refresh()) onPaid();
        else setNote('pending');
        return;
      }
      const result = await pay(m);
      if (result.status === 'paid') {
        onPaid();
        return;
      }
      if (result.status !== 'pending') throw Error('订单已关闭，请刷新');
      setCurrent(result);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mp-stack">
      {!o && priceNotice && <span role="status">{priceNotice}</span>}
      {waiting && o && (
        <div className="grid grid-cols-1 gap-2" aria-live="polite">
          {method === 'manual' ? (
            <>
              <strong>{t.awaitingAdmin}</strong>
              <span>{t.provideOrderNo}</span>
              <div className="mp-copy">
                <code className="break-all text-balance !px-2 !text-[12px] tracking-tight">
                  {o.order_no}
                </code>
                <CopyButton text={o.order_no} label={t.copyOrderNo} />
              </div>
            </>
          ) : (
            <>
              <PayLink
                order={o}
                channel={paymentChannelLabel(locale, method)}
                en={en}
                locale={locale}
              />
              <small>
                {t.awaitingChannel(paymentChannelLabel(locale, method))}
                {o.checkout_until && (
                  <time dateTime={o.checkout_until} className={en ? 'block' : undefined}>
                    {en
                      ? t.payBy(when(o.checkout_until, locale))
                      : ' / ' + t.payBy(when(o.checkout_until, locale))}
                  </time>
                )}
              </small>
            </>
          )}
        </div>
      )}
      {(!waiting || (!o?.checkout_url && method !== 'manual')) && (
        <div className="grid grid-cols-1 gap-2">
          {choices.map((m) => {
            const insufficient = m === 'points' && (methods.available ?? 0) < amount;
            let label = paymentChannelLabel(locale, m);
            let detail = price;
            if (m === 'points') {
              label = t.usePoints(pointsLabel(locale, amount));
              detail = insufficient
                ? t.insufficientPoints
                : t.pointsBalance((methods.available ?? 0).toLocaleString(locale));
            } else if (waiting) {
              label = t.continueWith(paymentChannelLabel(locale, m));
            }
            return (
              <button
                type="button"
                className="mp-tonal !min-h-11 !flex-wrap !justify-between !gap-y-0 !whitespace-normal text-left"
                key={m}
                disabled={busy || insufficient}
                onClick={() => void submit(m)}
              >
                <span>{label}</span>
                <small className="tabular-nums">{detail}</small>
              </button>
            );
          })}
          {!choices.length && <p>{t.noMethods}</p>}
        </div>
      )}
      {error != null && <Notice error={checkoutError(locale, error)} />}
      {note && <small role="status">{notes[note]}</small>}
      {waiting && (
        <button
          type="button"
          className="mp-text !min-h-11 !whitespace-normal"
          disabled={busy}
          onClick={() => void submit()}
        >
          <RefreshCw size={16} />
          {t.refreshStatus}
        </button>
      )}
    </div>
  );
}

export default function CheckoutDialog({ order, done }: { order: Purchase; done: () => void }) {
  const { state, closeModal, refreshBootstrap, refreshUser, toast } = useApp();
  const locale = state.locale;
  const t = billingMessages[locale];
  const source = useCheckoutResource(wallet);
  const path = orderURL(order.id);
  const name = productName(locale, {
    type: order.type,
    product_id: order.product_id,
    product_name: order.product_name,
  });
  return (
    <Popup title={t.checkoutTitle}>
      <div className="mp-panel">
        <div className="mp-split">
          <h2>{name}</h2>
          <strong className="tabular-nums">{money(order.amount_cents, locale)}</strong>
        </div>
        <small>
          {cycleLabel(locale, order.cycle)} / {order.order_no}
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
              toast(t.paymentSuccess, 'success');
            }}
          />
        )}
      </Readout>
    </Popup>
  );
}
