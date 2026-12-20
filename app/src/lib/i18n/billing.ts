import type { Locale } from './index';

const zhChannels: Record<string, string> = {
  points: '积分',
  wechat: '微信支付',
  alipay: '支付宝',
  stripe: 'Stripe',
  custom: '在线支付',
  manual: '线下付款',
  mock: '测试渠道',
};

const enChannels: Record<string, string> = {
  points: 'Points',
  wechat: 'WeChat Pay',
  alipay: 'Alipay',
  stripe: 'Stripe',
  custom: 'Online payment',
  manual: 'Offline payment',
  mock: 'Test channel',
};

const zhStatuses: Record<string, string> = {
  pending: '待支付',
  paid: '已支付',
  refunded: '已退款',
  canceled: '已取消',
  expired: '已过期',
};

const enStatuses: Record<string, string> = {
  pending: 'Pending',
  paid: 'Paid',
  refunded: 'Refunded',
  canceled: 'Canceled',
  expired: 'Expired',
};

const zhCycles: Record<string, string> = { monthly: '月付', yearly: '年付', once: '一次性' };
const enCycles: Record<string, string> = { monthly: 'Monthly', yearly: 'Yearly', once: 'One-time' };

const zhReasons: Record<string, string> = {
  topup: '积分充值',
  redeem: '兑换码',
  purchase: '订单消费',
  refund: '订单退款',
  share: '分享收益',
  share_refund: '分享退款',
  topup_refund: '充值退款',
};

const enReasons: Record<string, string> = {
  topup: 'Points top-up',
  redeem: 'Redeem code',
  purchase: 'Order payment',
  refund: 'Order refund',
  share: 'Share earnings',
  share_refund: 'Share refund',
  topup_refund: 'Top-up refund',
};

const defaultPlanNames: Record<string, { zh: string; en: string }> = {
  'plan-free': { zh: '免费版', en: 'Free' },
  'plan-pro': { zh: 'Pro 专业版', en: 'Pro' },
  'plan-ultra': { zh: '旗舰版', en: 'Ultra' },
};

const defaultPackNames: Record<string, { zh: string; en: string }> = {
  'pack-100': { zh: '100GB 扩容包', en: '100 GB storage pack' },
  'pack-500': { zh: '500GB 扩容包', en: '500 GB storage pack' },
  'pack-2t': { zh: '2TB 扩容包', en: '2 TB storage pack' },
};

export function paymentChannelLabel(locale: Locale, method?: string | null) {
  if (!method) return locale === 'en-US' ? 'Not selected' : '未选择渠道';
  const map = locale === 'en-US' ? enChannels : zhChannels;
  return map[method] ?? (locale === 'en-US' ? 'Other payment method' : '其他支付方式');
}

export function orderStatusLabel(locale: Locale, status?: string | null) {
  const map = locale === 'en-US' ? enStatuses : zhStatuses;
  return (status && map[status]) ?? (locale === 'en-US' ? 'Unknown status' : '未知状态');
}

export function cycleLabel(locale: Locale, cycle?: string | null) {
  const map = locale === 'en-US' ? enCycles : zhCycles;
  return (cycle && map[cycle]) ?? (locale === 'en-US' ? 'Unknown billing cycle' : '未知周期');
}

export function pointsReasonLabel(locale: Locale, reason?: string | null) {
  const map = locale === 'en-US' ? enReasons : zhReasons;
  return (reason && map[reason]) ?? (locale === 'en-US' ? 'Points adjustment' : '积分调整');
}

export function pointsLabel(locale: Locale, count: number | string) {
  if (locale === 'en-US') {
    return `${count} ${Number(count) === 1 ? 'point' : 'points'}`;
  }
  return `${count} 积分`;
}

export function planName(locale: Locale, planId?: string | null, name?: string | null) {
  const known = planId ? defaultPlanNames[planId] : undefined;
  if (known && (!name || name === known.zh)) return locale === 'en-US' ? known.en : known.zh;
  if (name) return name;
  return locale === 'en-US' ? 'Current plan' : '当前会员';
}

type ProductRef = {
  type?: string | null;
  product_id?: string | null;
  product_name?: string | null;
};

export function productName(locale: Locale, product: ProductRef) {
  const type = product.type ?? '';
  const id = product.product_id ?? '';
  const name = product.product_name ?? '';
  if (type === 'points' || /^\d+$/.test(id)) {
    const count = type === 'points' ? id || name.replace(/[^\d]/g, '') : id;
    if (count) return pointsLabel(locale, count);
  }
  if (type === 'plan') return planName(locale, id, name);
  if (type === 'pack') {
    const known = defaultPackNames[id];
    if (known && (!name || name === known.zh)) return locale === 'en-US' ? known.en : known.zh;
    return name || (locale === 'en-US' ? 'Storage pack' : '容量扩容包');
  }
  if (type === 'share') {
    if (locale === 'en-US' && (!name || name === '分享访问权限')) return 'Share access';
    return name || (locale === 'en-US' ? 'Paid share' : '付费分享');
  }
  return name || (locale === 'en-US' ? 'Order' : '订单');
}

const zh = {
  spaceUsedAria: '已用空间',
  used: (amount: string) => `已用 ${amount}`,
  reserved: (amount: string) => `预留 ${amount}`,
  remaining: (amount: string) => `剩余 ${amount}`,
  currentPlan: '当前会员',
  expiresAt: (time: string) => `${time} 到期`,
  lifetime: '长期有效',
  extraQuota: (amount: string) => `已扩容 ${amount}`,
  membershipCenter: '会员中心',
  availablePoints: (amount: string) => `可用积分 ${amount}`,
  frozenPoints: (amount: string) => `冻结 ${amount}`,
  pointsInputAria: '充值积分',
  topUp: (price?: string) => (price ? `充值 ${price}` : '充值'),
  pointsHint: (_yuan: string, percent: number) => `100 积分抵 1 元 / 分享收益 ${percent}%`,
  redeemTitle: '兑换码激活',
  redeemAria: '兑换码',
  redeemPlaceholder: '输入兑换码',
  redeemAction: '立即激活',
  redeemSuccess: '兑换成功，权益已生效',
  plansTitle: '会员套餐',
  monthly: '月付',
  yearly: '年付',
  currentPlanBadge: '当前套餐',
  freePrice: '免费',
  unpriced: '暂未定价',
  perMonth: ' / 月',
  perYear: ' / 年',
  storageSpace: (size: string) => `${size} 存储空间`,
  inUse: '使用中',
  basePlan: '基础套餐',
  unavailable: '暂未开放',
  renew: '续订',
  subscribe: '立即订阅',
  packsTitle: '容量扩容包',
  durationDays: (days: string) => `${days} 天`,
  permanent: '永久',
  pricePending: '待定价',
  buy: (price: string) => `购买 ${price}`,
  ordersTitle: '我的订单',
  refresh: '刷新',
  noOrders: '暂无订单',
  orderExpiresAt: (time: string) => `到期 ${time}`,
  refundRequired: '逾期到账，待退款',
  refundProcessing: '退款处理中',
  refundedAmount: (amount: string) => `已退 ${amount}`,
  paymentLinkExpired: '支付链接已过期',
  payFromShare: '请从分享链接支付',
  viewProgress: '查看进度',
  continuePayment: '继续支付',
  cancelOrder: '取消订单',
  cancelOrderDetail: (name: string) => `取消「${name}」的待支付订单？`,
  keepOrder: '保留订单',
  confirmCancel: '确认取消',
  pointsHistory: '积分明细',
  noPointsHistory: '暂无积分明细',
  releaseAt: (time: string) => `${time} 解冻`,
  checkoutTitle: '订单支付',
  paymentSuccess: '支付成功',
  awaitingAdmin: '等待管理员确认到账',
  provideOrderNo: '请向站点管理员提供订单号',
  copyOrderNo: '复制订单号',
  awaitingChannel: (channel: string) => `等待${channel}确认`,
  payBy: (time: string) => `${time} 前支付`,
  usePoints: (points: string) => `使用 ${points}`,
  insufficientPoints: '可用积分不足',
  pointsBalance: (amount: string) => `余额 ${amount}`,
  continueWith: (channel: string) => `继续使用${channel}`,
  noMethods: '该支付渠道已停用',
  refreshStatus: '刷新支付状态',
  linkExpired: '付款链接已过期',
  refreshManually: '暂时无法查询，请手动刷新',
  notConfirmed: '尚未收到付款确认',
  scanWith: (channel: string) => `请用${channel}扫码`,
  qrLabel: (channel: string) => `${channel}付款码`,
  openChannel: (channel: string) => `打开${channel}`,
  openPaymentPage: '打开支付页面',
};

const en: typeof zh = {
  spaceUsedAria: 'Storage used',
  used: (amount) => `Used ${amount}`,
  reserved: (amount) => `Reserved ${amount}`,
  remaining: (amount) => `Free ${amount}`,
  currentPlan: 'Current plan',
  expiresAt: (time) => `Expires ${time}`,
  lifetime: 'No expiry',
  extraQuota: (amount) => `Extra storage ${amount}`,
  membershipCenter: 'Upgrade plans',
  availablePoints: (amount) => `Available points ${amount}`,
  frozenPoints: (amount) => `Frozen ${amount}`,
  pointsInputAria: 'Points to top up',
  topUp: (price) => (price ? `Top up ${price}` : 'Top up'),
  pointsHint: (yuan, percent) => `100 points = ${yuan} / Share revenue ${percent}%`,
  redeemTitle: 'Redeem code',
  redeemAria: 'Redeem code',
  redeemPlaceholder: 'Enter redeem code',
  redeemAction: 'Activate',
  redeemSuccess: 'Redeemed. Your benefits are active.',
  plansTitle: 'Membership plans',
  monthly: 'Monthly',
  yearly: 'Yearly',
  currentPlanBadge: 'Current plan',
  freePrice: 'Free',
  unpriced: 'Not priced',
  perMonth: ' / month',
  perYear: ' / year',
  storageSpace: (size) => `${size} storage`,
  inUse: 'In use',
  basePlan: 'Free plan',
  unavailable: 'Unavailable',
  renew: 'Renew',
  subscribe: 'Subscribe',
  packsTitle: 'Storage packs',
  durationDays: (days) => `${days} ${days === '1' ? 'day' : 'days'}`,
  permanent: 'Permanent',
  pricePending: 'Not priced',
  buy: (price) => `Buy ${price}`,
  ordersTitle: 'My orders',
  refresh: 'Refresh',
  noOrders: 'No orders yet',
  orderExpiresAt: (time) => `Expires ${time}`,
  refundRequired: 'Late payment, refund due',
  refundProcessing: 'Refund in progress',
  refundedAmount: (amount) => `Refunded ${amount}`,
  paymentLinkExpired: 'Payment link expired',
  payFromShare: 'Pay from the share link',
  viewProgress: 'View status',
  continuePayment: 'Continue payment',
  cancelOrder: 'Cancel order',
  cancelOrderDetail: (name) => `Cancel the unpaid order for “${name}”?`,
  keepOrder: 'Keep order',
  confirmCancel: 'Cancel order',
  pointsHistory: 'Points activity',
  noPointsHistory: 'No points activity yet',
  releaseAt: (time) => `Available ${time}`,
  checkoutTitle: 'Checkout',
  paymentSuccess: 'Payment successful',
  awaitingAdmin: 'Awaiting admin confirmation',
  provideOrderNo: 'Send this order number to the site administrator.',
  copyOrderNo: 'Copy order number',
  awaitingChannel: (channel) => `Awaiting ${channel} confirmation`,
  payBy: (time) => `Pay by ${time}`,
  usePoints: (points) => `Use ${points}`,
  insufficientPoints: 'Insufficient points',
  pointsBalance: (amount) => `Balance: ${amount}`,
  continueWith: (channel) => `Continue with ${channel}`,
  noMethods: 'No payment method is available.',
  refreshStatus: 'Refresh payment status',
  linkExpired: 'Payment link expired.',
  refreshManually: 'Could not check payment. Refresh manually.',
  notConfirmed: 'Payment not yet confirmed.',
  scanWith: (channel) => `Scan with ${channel}`,
  qrLabel: (channel) => `${channel} payment QR code`,
  openChannel: (channel) => `Open ${channel}`,
  openPaymentPage: 'Open payment page',
};

export const billingMessages: Record<Locale, typeof zh> = { 'zh-CN': zh, 'en-US': en };

const englishErrors: Record<string, string> = {
  未获取订单: 'Could not retrieve the order.',
  '订单已关闭，请刷新': 'Order closed. Refresh to continue.',
  支付服务已关闭: 'Payments are disabled.',
  会员服务已关闭: 'Membership billing is disabled.',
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
  会员状态不可用: 'Membership status is unavailable. Refresh and try again.',
  商品不存在: 'This product does not exist.',
  商品不存在或已停用: 'This product is unavailable.',
  请输入有效积分数: 'Enter a valid points amount.',
  商品类型无效: 'Invalid product type.',
  请求标识过长: 'Request key is too long.',
  请求标识已有其他订单: 'This request conflicts with an earlier order.',
  扩容包尚未定价: 'This storage pack is not priced yet.',
  计费周期无效: 'Invalid billing cycle.',
  商品暂不可购买: 'This product is not available for purchase.',
  订单不存在: 'Order not found.',
  记录不存在: 'This record no longer exists.',
  兑换码无效或已过期: 'This redeem code is invalid or expired.',
  已使用该兑换码: 'This redeem code has already been used.',
  '支付渠道暂未确认，请查询订单或重试': 'Payment not yet confirmed. Check the order or try again.',
  人工操作请选择线下到账: 'Admin actions must use offline payment.',
  订单操作无效: 'This order action is not available.',
  '渠道正在收款，请在付款链接到期后取消':
    'The payment is still in progress. Cancel after the payment link expires.',
  请在支付渠道完成剩余退款: 'Complete the remaining refund through the payment channel.',
  请检查渠道配置及交易号: 'Check the payment channel configuration and transaction ID.',
  订单状态无效: 'This order cannot be changed in its current state.',
  支付凭据与订单不符: 'The payment receipt does not match this order.',
  渠道通知重复且内容不符: 'Duplicate payment notification with different details.',
  退款超出订单金额: 'The refund exceeds the order amount.',
  订单不符合付款条件: 'This order cannot be paid.',
  订单类型无效: 'Invalid order type.',
  退款金额与订单不符: 'Refund amount does not match the order.',
};

export function billingErrorText(locale: Locale, message?: string) {
  if (!message || locale !== 'en-US') return message;
  const direct = englishErrors[message];
  if (direct) return direct;
  for (const [source, target] of Object.entries(englishErrors)) {
    if (message.startsWith(source + ' (')) return target + message.slice(source.length);
  }
  return message;
}

type BillingFailure = {
  code?: string;
  message?: string;
  fieldErrors?: Record<string, string>;
};

export function localizedBillingError(locale: Locale, error: unknown) {
  if (locale !== 'en-US' || !error || typeof error !== 'object') return undefined;
  const candidate = error as BillingFailure;
  if (candidate.code === 'PAYMENT_UNAVAILABLE')
    return 'Payment not confirmed. Check the order or try again.';
  for (const value of [...Object.values(candidate.fieldErrors ?? {}), candidate.message ?? '']) {
    if (!value) continue;
    const translated = billingErrorText(locale, value);
    if (translated !== value) return translated;
  }
  return undefined;
}
