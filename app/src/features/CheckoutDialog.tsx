import { api, type BillingOrder } from '../lib/api';
import { cycleLabels, money, useAction } from '../lib/resources';
import { useApp } from '../lib/store';
import { Popup, Notice } from '../components/ui/Common';
export default function CheckoutDialog({ order, done }: { order: BillingOrder; done: () => void }) {
  const { closeModal, refreshBootstrap, refreshUser } = useApp();
  const a = useAction();
  return (
    <Popup title="站内模拟收银台">
      <div className="mp-panel">
        <div className="mp-split">
          <h2>{order.product_name}</h2>
          {cycleLabels[order.cycle]}
        </div>
        <small>订单号 {order.order_no}</small>
        <strong className="text-xl">{money(order.amount_cents)}</strong>
      </div>
      <p>本次支付仅在站内生效，不会从银行卡或支付账户扣款。</p>
      <Notice error={a.error} />
      <div className="mp-end">
        <button className="mp-text" onClick={closeModal} disabled={a.busy}>
          稍后支付
        </button>
        <button
          className="mp-button"
          disabled={a.busy}
          onClick={() =>
            void a.run(
              async () => {
                await api.billing.pay(order.id);
                await Promise.all([refreshBootstrap(), refreshUser()]);
              },
              '支付成功，权益已生效',
              () => {
                closeModal();
                done();
              },
            )
          }
        >
          {a.busy ? '支付中…' : '确认支付 ' + money(order.amount_cents)}
        </button>
      </div>
    </Popup>
  );
}
