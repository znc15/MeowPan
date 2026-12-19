import { query, requestData, type BillingOrder, type RecordPage } from './api';

export const channels: Record<string, string> = {
  points: '积分',
  wechat: '微信支付',
  alipay: '支付宝',
  stripe: 'Stripe',
  custom: '在线支付',
  manual: '线下付款',
};

export type Purchase = BillingOrder;
export type Methods = { channels: string[]; available?: number };
export type Wallet = Methods &
  RecordPage & {
    available: number;
    frozen: number;
    share_bps: number;
    entries: {
      id: string;
      reason: string;
      delta: number;
      created_at: string;
      release_at: string | null;
    }[];
  };
export const wallet = (params?: { page?: number }) =>
  requestData<Wallet>('/api/v1/billing/wallet' + query(params));
export const orderURL = (id: string) => '/api/v1/billing/orders/' + encodeURIComponent(id);
export const expired = (o: Purchase) =>
  Boolean(o.checkout_until && Date.parse(o.checkout_until) <= Date.now());
export function createPurchase(
  type: Purchase['type'],
  product_id: string,
  cycle: Purchase['cycle'],
) {
  return requestData<Purchase>('/api/v1/billing/orders', {
    method: 'POST',
    body: { type, product_id, cycle },
    headers: { 'Idempotency-Key': crypto.getRandomValues(new Uint32Array(4)).join('-') },
  });
}
