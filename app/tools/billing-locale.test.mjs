import assert from 'node:assert/strict';
import test from 'node:test';
import {
  billingErrorText,
  billingMessages,
  cycleLabel,
  localizedBillingError,
  orderStatusLabel,
  paymentChannelLabel,
  planName,
  pointsLabel,
  pointsReasonLabel,
  productName,
} from '../src/lib/i18n/billing.ts';

test('billing enums stay localized and hide unknown values', () => {
  assert.equal(paymentChannelLabel('zh-CN', 'wechat'), '微信支付');
  assert.equal(paymentChannelLabel('en-US', 'wechat'), 'WeChat Pay');
  assert.equal(paymentChannelLabel('en-US', 'manual'), 'Offline payment');
  assert.equal(paymentChannelLabel('en-US', 'crypto'), 'Other payment method');
  assert.equal(paymentChannelLabel('zh-CN', 'crypto'), '其他支付方式');
  assert.equal(orderStatusLabel('en-US', 'paid'), 'Paid');
  assert.equal(orderStatusLabel('en-US', 'archived'), 'Unknown status');
  assert.equal(orderStatusLabel('zh-CN', 'archived'), '未知状态');
  assert.equal(cycleLabel('en-US', 'yearly'), 'Yearly');
  assert.equal(cycleLabel('en-US', 'biennial'), 'Unknown billing cycle');
  assert.equal(cycleLabel('zh-CN', 'biennial'), '未知周期');
  assert.equal(pointsReasonLabel('en-US', 'topup_refund'), 'Top-up refund');
  assert.equal(pointsReasonLabel('en-US', 'adjusted'), 'Points adjustment');
  assert.equal(pointsReasonLabel('zh-CN', 'adjusted'), '积分调整');
});

test('billing product and points labels translate defaults and keep custom names', () => {
  assert.equal(pointsLabel('zh-CN', 500), '500 积分');
  assert.equal(pointsLabel('en-US', 1), '1 point');
  assert.equal(pointsLabel('en-US', 500), '500 points');
  assert.equal(
    productName('zh-CN', { type: 'points', product_id: '500', product_name: '500 积分' }),
    '500 积分',
  );
  assert.equal(
    productName('en-US', { type: 'points', product_id: '500', product_name: '500 积分' }),
    '500 points',
  );
  assert.equal(planName('zh-CN', 'plan-pro', 'Pro 专业版'), 'Pro 专业版');
  assert.equal(planName('en-US', 'plan-pro', 'Pro 专业版'), 'Pro');
  assert.equal(planName('en-US', 'plan-free', '免费版'), 'Free');
  assert.equal(planName('en-US', 'plan-ultra', '旗舰版'), 'Ultra');
  assert.equal(planName('en-US', 'plan-team', 'Team 团队'), 'Team 团队');
  assert.equal(planName('en-US', 'plan-missing'), 'Current plan');
  assert.equal(planName('zh-CN', 'plan-missing'), '当前会员');
  assert.equal(
    productName('en-US', { type: 'pack', product_id: 'pack-100', product_name: '100GB 扩容包' }),
    '100 GB storage pack',
  );
  assert.equal(
    productName('zh-CN', { type: 'pack', product_id: 'pack-100', product_name: '100GB 扩容包' }),
    '100GB 扩容包',
  );
  assert.equal(
    productName('en-US', { type: 'share', product_id: 'shr-1', product_name: '分享访问权限' }),
    'Share access',
  );
  assert.equal(
    productName('en-US', { type: 'plan', product_id: 'plan-custom', product_name: 'Custom plan' }),
    'Custom plan',
  );
});

test('billing copy covers Chinese and English labels', () => {
  assert.equal(billingMessages['zh-CN'].noOrders, '暂无订单');
  assert.equal(billingMessages['en-US'].noOrders, 'No orders yet');
  assert.equal(billingMessages['en-US'].topUp('CN¥10.00'), 'Top up CN¥10.00');
  assert.equal(billingMessages['zh-CN'].topUp('¥10.00'), '充值 ¥10.00');
  assert.equal(
    billingMessages['en-US'].pointsHint('CN¥1.00', 80),
    '100 points = CN¥1.00 / Share revenue 80%',
  );
  assert.equal(billingMessages['zh-CN'].pointsHint('¥1.00', 80), '100 积分抵 1 元 / 分享收益 80%');
  assert.equal(billingMessages['en-US'].usePoints('500 points'), 'Use 500 points');
  assert.equal(billingMessages['zh-CN'].usePoints('500 积分'), '使用 500 积分');
});

test('billing errors translate known API messages and preserve request ids', () => {
  assert.equal(billingErrorText('zh-CN', '渠道正在收款'), '渠道正在收款');
  assert.equal(
    billingErrorText('en-US', '渠道正在收款，请在付款链接到期后取消'),
    'The payment is still in progress. Cancel after the payment link expires.',
  );
  assert.equal(
    billingErrorText('en-US', '兑换码无效或已过期 (Request ID: req-123)'),
    'This redeem code is invalid or expired. (Request ID: req-123)',
  );
  assert.equal(
    localizedBillingError('en-US', {
      code: 'PAYMENT_UNAVAILABLE',
      message: '支付渠道暂未确认，请查询订单或重试',
    }),
    'Payment not confirmed. Check the order or try again.',
  );
  assert.equal(
    localizedBillingError('en-US', {
      code: 'INVALID_ARGUMENT',
      message: '参数无效',
      fieldErrors: { code: '兑换码无效或已过期' },
    }),
    'This redeem code is invalid or expired.',
  );
  assert.equal(localizedBillingError('zh-CN', { code: 'PAYMENT_UNAVAILABLE' }), undefined);
  assert.equal(localizedBillingError('en-US', { message: 'Unknown server text' }), undefined);
});
