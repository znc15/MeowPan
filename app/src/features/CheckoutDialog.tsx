import { useCallback, useEffect, useMemo, useState } from 'react';
import { ArrowUpRight, RefreshCw } from 'lucide-react';
import { ApiError, requestData } from '../lib/api';
import {
  channels,
  orderURL,
  wallet,
  expired,
  type Purchase,
  type Methods,
} from '../lib/billingPayments';
import type { Locale } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { cycleLabels, money, useResource, when } from '../lib/resources';
import { useApp } from '../lib/store';
import { Popup, Notice, Readout, CopyButton } from '../components/ui/Common';
import { paymentQr } from './paymentQr';

const englishChannels: Record<string, string> = {
  points: 'Points',
  wechat: 'WeChat Pay',
  alipay: 'Alipay',
  stripe: 'Stripe',
  custom: 'Online payment',
  manual: 'Offline payment',
};
const englishCycles = { monthly: 'Monthly', yearly: 'Yearly', once: 'One-time' };
const englishPoints = (count: number | string) =>
  `${count} ${Number(count) === 1 ? 'point' : 'points'}`;
const englishErrors: Record<string, string> = {
  未获取订单: 'Could not retrieve the order.',
  '订单已关闭，请刷新': 'Order closed. Refresh to continue.',
  支付服务已关闭: 'Payments are disabled.',
  支付方式未启用: 'This payment method is unavailable.',
  请选择其他支付方式: 'Choose another payment method.',
  '超出 Stripe 单笔限额': 'This amount exceeds the Stripe payment limit.',
  可用积分不足: 'Insufficient points.',
  请先输入提取码: 'Enter the access code first.',
  请允许浏览器保存购买凭据后刷新: 'Allow cookies for this site and refresh to save your receipt.',
  该分享无需购买: 'This share no longer requires payment.',
  '分享价格已更新，请刷新': 'The price changed. Refresh to see the new amount.',
  '原订单正在收款，请等待确认': 'The original payment is awaiting confirmation.',
  请从原分享链接继续支付: 'Continue payment from the original share link.',
  请检查订单状态和支付方式: 'Check the order status and payment method.',
  '付款链接已过期，请重新下单': 'Payment link expired. Place a new order.',
  请重新下单以使用微信支付: 'Place a new order to use WeChat Pay.',
};

function checkoutError(locale: Locale, error: unknown) {
  if (locale === 'en-US' && error instanceof Error) {
    if (error instanceof ApiError && error.code === 'PAYMENT_UNAVAILABLE')
      return 'Payment not confirmed. Check the order or try again.';
    if (englishErrors[error.message]) return englishErrors[error.message];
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

function PayLink({ order, channel, en }: { order: Purchase; channel: string; en: boolean }) {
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
          aria-label={en ? `${channel} payment QR code` : channel + '付款码'}
          shapeRendering="crispEdges"
        >
          <rect x="-4" y="-4" width="61" height="61" fill="white" />
          <path fill="black" d={path} />
        </svg>
        <span>{en ? `Scan with ${channel}` : `请用${channel}扫码`}</span>
      </div>
    );
  return (
    <a
      href={link}
      className="mp-button !whitespace-normal"
      target="_blank"
      rel="noopener noreferrer"
    >
      {en
        ? order.payment_method === 'custom'
          ? 'Open payment page'
          : `Open ${channel}`
        : `打开${channel}`}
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
  const en = locale === 'en-US';
  const names = en ? englishChannels : channels;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [current, setCurrent] = useState<Purchase>();
  const [note, setNote] = useState<'expired' | 'offline' | 'pending'>();
  const notes = {
    expired: en ? 'Payment link expired.' : '付款链接已过期',
    offline: en ? 'Could not check payment. Refresh manually.' : '暂时无法查询，请手动刷新',
    pending: en ? 'Payment not yet confirmed.' : '尚未收到付款确认',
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
  const price = useMemo(() => money(amount), [amount]);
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
              <strong>{en ? 'Awaiting admin confirmation' : '等待管理员确认到账'}</strong>
              <span>
                {en
                  ? 'Send this order number to the site administrator.'
                  : '请向站点管理员提供订单号'}
              </span>
              <div className="mp-copy">
                <code className="break-all text-balance !px-2 !text-[12px] tracking-tight">
                  {o.order_no}
                </code>
                <CopyButton text={o.order_no} />
              </div>
            </>
          ) : (
            <>
              <PayLink order={o} channel={names[method]} en={en} />
              <small>
                {en ? `Awaiting ${names[method]} confirmation` : `等待${names[method]}确认`}
                {o.checkout_until && (
                  <time dateTime={o.checkout_until} className={en ? 'block' : undefined}>
                    {en
                      ? 'Pay by ' + new Date(o.checkout_until).toLocaleString(locale)
                      : ' / ' + when(o.checkout_until) + ' 前支付'}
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
            let label = names[m];
            let detail = price;
            if (m === 'points') {
              label = en ? `Use ${englishPoints(amount)}` : `使用 ${amount} 积分`;
              detail = insufficient
                ? en
                  ? 'Insufficient points'
                  : '可用积分不足'
                : en
                  ? `Balance: ${methods.available}`
                  : `余额 ${methods.available}`;
            } else if (waiting) {
              label = en ? `Continue with ${names[m]}` : '继续使用' + names[m];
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
          {!choices.length && (
            <p>{en ? 'This payment method is unavailable.' : '该支付渠道已停用'}</p>
          )}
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
          {en ? 'Refresh payment status' : '刷新支付状态'}
        </button>
      )}
    </div>
  );
}

export default function CheckoutDialog({ order, done }: { order: Purchase; done: () => void }) {
  const { state, closeModal, refreshBootstrap, refreshUser, toast } = useApp();
  const en = state.locale === 'en-US';
  const source = useCheckoutResource(wallet);
  const path = orderURL(order.id);
  return (
    <Popup title={en ? 'Checkout' : '订单支付'}>
      <div className="mp-panel">
        <div className="mp-split">
          <h2>
            {en && order.type === 'points' ? englishPoints(order.product_id) : order.product_name}
          </h2>
          <strong className="tabular-nums">{money(order.amount_cents)}</strong>
        </div>
        <small>
          {(en ? englishCycles : cycleLabels)[order.cycle]} / {order.order_no}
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
              toast(
                document.documentElement.lang === 'en-US' ? 'Payment successful' : '支付成功',
                'success',
              );
            }}
          />
        )}
      </Readout>
    </Popup>
  );
}
