import { useCallback, useEffect } from 'react';
import { LockKeyhole } from 'lucide-react';
import { Readout } from '../components/ui/Common';
import { ApiError, requestData } from '../lib/api';
import type { Methods, Purchase } from '../lib/billingPayments';
import { money } from '../lib/resources';
import { useApp } from '../lib/store';
import { PaymentPanel, useCheckoutResource } from './CheckoutDialog';
import { isNonChineseLocale } from '../lib/appearance';

type Access = Methods & { paid: boolean; order?: Purchase; price_cents: number };
type Props = { token: string; priceCents: number; onPaid: () => void };

export default function ShareCheckout({ token, priceCents, onPaid }: Props) {
  const en = isNonChineseLocale(useApp().state.locale);
  const path = '/api/v1/public/shares/' + encodeURIComponent(token) + '/checkout';
  const load = useCallback(() => requestData<Access>(path), [path]);
  const source = useCheckoutResource(load);
  const paid = source.data?.paid;
  const price = source.data?.price_cents ?? priceCents;
  const pending = source.data?.order;
  const priceNotice = en
    ? 'The price changed. Confirm the new amount.'
    : '分享价格已更新，请确认金额';
  useEffect(() => {
    if (paid) onPaid();
  }, [paid, onPaid]);
  return (
    <section className="mp-panel mp-stack w-full max-w-md mx-auto text-left">
      <div className="mp-split">
        <h2 className="mp-row">
          <LockKeyhole size={18} />
          {en ? 'Unlock share' : '解锁分享'}
        </h2>
        <strong className="tabular-nums">{money(pending?.amount_cents ?? price)}</strong>
      </div>
      {pending && pending.amount_cents !== price && (
        <span role="status">
          {en
            ? `This order keeps the original price. Current price: ${money(price)}.`
            : `本单按原价结算，分享现价 ${money(price)}`}
        </span>
      )}
      <Readout source={source}>
        {(data) =>
          data.paid ? (
            <span>{en ? 'Unlocked' : '已解锁'}</span>
          ) : (
            <PaymentPanel
              key={token}
              order={data.order}
              priceNotice={price !== priceCents ? priceNotice : undefined}
              amount={data.order?.amount_cents ?? data.price_cents}
              methods={data}
              pay={async (payment_method) => {
                let result: Access;
                try {
                  result = await requestData<Access>(path, {
                    method: 'POST',
                    body: { price_cents: data.price_cents, payment_method },
                  });
                } catch (error) {
                  if (error instanceof ApiError && error.status === 409) {
                    const latest = await load();
                    if (latest.paid) return { status: 'paid' };
                    if (latest.price_cents !== data.price_cents) source.reload();
                  }
                  throw error;
                }
                if (result.paid) return { status: 'paid' };
                if (!result.order) throw Error('未获取订单');
                return result.order;
              }}
              refresh={async () => {
                const latest = await load();
                if (!latest.paid && (!latest.order || latest.price_cents !== data.price_cents))
                  source.reload();
                return latest.paid;
              }}
              onPaid={onPaid}
            />
          )
        }
      </Readout>
    </section>
  );
}
