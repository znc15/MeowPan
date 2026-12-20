import { useState } from 'react';
import { ChevronRight, Plus, Ticket, HardDrive, Crown } from 'lucide-react';
import { channels, expired, type Purchase } from '../../lib/billingPayments';
import {
  query,
  requestData,
  type AdminQuery,
  type BillingPack,
  type BillingPlan,
  type RecordPage,
  type RedeemCode,
} from '../../lib/api';
import { useApp } from '../../lib/store';
import { Tabs, CopyButton } from '../../components/ui/Common';
import Pagination from '../../components/ui/Pagination';
import Picker from '../../components/ui/Select';
import { cycleLabels, money, orderLabels, expiry } from '../../lib/resources';
import { admin, useResource, useQuery, value, bytes, when } from './data';
import {
  Action,
  Badge,
  Empty,
  Modal,
  PagedTable,
  Reload,
  Resource,
  Results,
  SearchBox,
  Select,
  Table,
} from './ui';
import { Area, Check, Choice, Editor, Field, Input, Size } from './forms';
import './billing.css';

const b = admin.billing;
const englishChannels: Record<string, string> = {
  points: 'Points',
  wechat: 'WeChat Pay',
  alipay: 'Alipay',
  stripe: 'Stripe',
  custom: 'Online payment',
  manual: 'Offline payment',
};
const englishOrders: typeof orderLabels = {
  pending: 'Pending',
  paid: 'Paid',
  refunded: 'Refunded',
  canceled: 'Canceled',
  expired: 'Expired',
};
const englishCycles: typeof cycleLabels = {
  monthly: 'Monthly',
  yearly: 'Yearly',
  once: 'One-time',
};
const pointsLabel = (count: number, en: boolean) =>
  en ? `${count} ${count === 1 ? 'point' : 'points'}` : `${count} 积分`;
const tabs = {
  plans: '会员套餐',
  packs: '容量扩容包',
  orders: '订单管理',
  codes: '兑换码管理',
  ledger: '收支对账',
};
const englishTabs: typeof tabs = {
  plans: 'Plans',
  packs: 'Storage packs',
  orders: 'Orders',
  codes: 'Redemption codes',
  ledger: 'Reconciliation',
};
export default function Billing() {
  const en = useApp().state.locale === 'en-US';
  const [tab, choose] = useState<keyof typeof tabs>('plans');
  return (
    <>
      <Tabs items={en ? englishTabs : tabs} current={tab} onChange={choose} />
      {tab === 'ledger' ? (
        <Reconciliation />
      ) : tab === 'orders' ? (
        <Orders />
      ) : tab === 'codes' ? (
        <Codes />
      ) : (
        <Products key={tab} plans={tab === 'plans'} />
      )}
    </>
  );
}
type Product = BillingPack | BillingPlan;
async function loadPlans() {
  const [rows, groups] = await Promise.all([b.plans.list(), admin.listGroups()]);
  const names = Object.fromEntries(
    groups.filter((g) => g.id !== 'grp-admin').map((g) => [g.id, g.name]),
  );
  return { rows, names };
}
const loadPacks = async () => ({ rows: await b.packs.list(), names: {} });

function quotaBytes(data: FormData, en: boolean) {
  const raw = value(data, 'quota_bytes');
  const n = BigInt(raw);
  if (n < 1n || n > 1n << 60n)
    throw Error(
      en ? 'Enter a storage amount between 1 byte and 1 EiB.' : '容量须在 1 字节至 1 EiB 之间',
    );
  return raw;
}

function cents(f: FormData, k: string, en: boolean) {
  const [whole, part = ''] = value(f, k).split('.');
  const n = Number(whole + part.padEnd(2, '0'));
  if (!Number.isSafeInteger(n) || n < 0 || part.length > 2)
    throw Error(en ? 'Enter an amount with up to two decimal places.' : '请填写精确到分的金额');
  if (n > 99999999)
    throw Error(en ? 'The maximum price is CNY 999,999.99.' : '价格上限为 999,999.99 元');
  return n;
}
function Price({ label, name, initial }: { label: string; name: string; initial?: number }) {
  const en = useApp().state.locale === 'en-US';
  return (
    <Input
      name={name}
      label={label + (en ? ' (CNY)' : '（元）')}
      inputMode="decimal"
      required
      pattern="[0-9]+([.][0-9]{1,2})?"
      title={en ? 'Up to two decimal places' : '最多两位小数'}
      defaultValue={initial == null ? '' : (initial / 100).toFixed(2)}
    />
  );
}
function Products({ plans }: { plans: boolean }) {
  const { locale } = useApp().state;
  const en = locale === 'en-US';
  const source = useResource<{ rows: Product[]; names: Record<string, string> }>(
    plans ? loadPlans : loadPacks,
  );
  const [item, edit] = useState<Product | null>();
  const [price, quick] = useState<BillingPack>();
  const title = plans ? (en ? 'Plan' : '套餐') : en ? 'Storage pack' : '扩容包';
  const addLabel = en ? (plans ? 'Add plan' : 'Add storage pack') : '新增' + title;
  const editLabel = en ? (plans ? 'Edit plan' : 'Edit storage pack') : '编辑' + title;
  const priceLabel = en ? 'Price' : '售价';
  const publishLabel = en ? 'Set price & publish' : '定价上架';
  const capacity = en ? 'Storage' : '容量';
  const enabled = en ? 'Enable' : '启用';
  const head = [
    title,
    capacity,
    plans ? (en ? 'Group / Benefits' : '用户组 / 权益') : en ? 'Duration' : '有效期',
    plans ? (en ? 'Monthly / Yearly' : '月价 / 年价') : priceLabel,
    en ? 'Status' : '状态',
    en ? 'Actions' : '操作',
  ];
  const service = plans ? b.plans : b.packs;
  const Shape = plans ? Crown : HardDrive;
  return (
    <Resource source={source} keepPrevious>
      {({ rows, names }) => {
        const plan = item && 'group_id' in item ? item : null,
          pack = item && 'price_cents' in item ? item : null;
        return (
          <>
            <div className="adm-row justify-end">
              <button className="adm-primary" onClick={() => edit(null)}>
                <Plus size={17} />
                {addLabel}
              </button>
            </div>
            <div className="adm-panel">
              {rows.length ? (
                <PagedTable items={rows} head={head}>
                  {(p) => (
                    <tr key={p.id}>
                      <td>
                        <div className="adm-row">
                          <span className="adm-shape">
                            <Shape size={19} />
                          </span>
                          <strong>{p.name}</strong>
                        </div>
                      </td>
                      <td data-label={head[1]}>{bytes(p.quota_bytes, locale)}</td>
                      {'group_id' in p ? (
                        <>
                          <td data-label={head[2]}>
                            {names[p.group_id] ?? p.group_id}
                            <small>{p.benefits?.join(' / ')}</small>
                          </td>
                          <td data-label={head[3]}>
                            <span>
                              <span className="whitespace-nowrap">
                                {money(p.monthly_price_cents, locale)}
                              </span>
                              {' / '}
                              <span className="whitespace-nowrap">
                                {money(p.yearly_price_cents, locale)}
                              </span>
                            </span>
                          </td>
                        </>
                      ) : (
                        <>
                          <td data-label={head[2]}>
                            {p.duration_days
                              ? en
                                ? `${p.duration_days} ${p.duration_days === 1 ? 'day' : 'days'}`
                                : p.duration_days + ' 天'
                              : en
                                ? 'Permanent'
                                : '永久'}
                          </td>
                          <td data-label={head[3]}>
                            {p.price_cents ? (
                              money(p.price_cents, locale)
                            ) : (
                              <Badge tone="warn">{en ? 'Unpriced' : '待定价'}</Badge>
                            )}
                          </td>
                        </>
                      )}
                      <td data-label={head[4]}>
                        <Badge tone={p.enabled ? 'success' : 'warn'}>
                          {p.enabled ? (en ? 'Enabled' : '已启用') : en ? 'Disabled' : '已停用'}
                        </Badge>
                      </td>
                      <td>
                        <div className="adm-row">
                          {'price_cents' in p && (
                            <button className="adm-link" onClick={() => quick(p)}>
                              {publishLabel}
                            </button>
                          )}
                          <button className="adm-link" onClick={() => edit(p)}>
                            {en ? 'Edit' : '编辑'}
                          </button>
                          <Action
                            label={p.enabled ? (en ? 'Disable' : '停用') : enabled}
                            action={() => service.update(p.id, { enabled: !p.enabled })}
                            message={
                              en
                                ? p.enabled
                                  ? 'Product disabled'
                                  : 'Product enabled'
                                : '状态已更新'
                            }
                            done={source.reload}
                          />
                          {p.id !== 'plan-free' && (
                            <Action
                              label={en ? 'Delete' : '删除'}
                              confirm={en ? `Delete “${p.name}”?` : `删除「${p.name}」？`}
                              message={en ? 'Product deleted' : '商品已删除'}
                              action={() => service.delete(p.id)}
                              done={source.reload}
                            />
                          )}
                        </div>
                      </td>
                    </tr>
                  )}
                </PagedTable>
              ) : (
                <Empty label={en ? (plans ? 'No plans' : 'No storage packs') : '暂无' + title} />
              )}
            </div>
            {price && (
              <Editor
                title={publishLabel + ' / ' + price.name}
                submit={en ? 'Publish' : '确认上架'}
                message={en ? 'Storage pack published' : '扩容包已上架'}
                close={() => quick(undefined)}
                done={source.reload}
                save={(d) => {
                  const n = cents(d, 'price', en);
                  if (n === 0)
                    throw Error(en ? 'Enter a price above zero.' : '上架价格需高于 0 元');
                  return b.packs.update(price.id, { price_cents: n, enabled: true });
                }}
              >
                <Price name="price" label={priceLabel} initial={price.price_cents} />
              </Editor>
            )}
            {item !== undefined && (
              <Editor
                title={item ? editLabel : addLabel}
                close={() => edit(undefined)}
                done={source.reload}
                save={(d) => {
                  const name = value(d, 'name');
                  if (!name) throw Error(en ? 'Enter a product name.' : '请填写商品名称');
                  const base = {
                    name,
                    quota_bytes: quotaBytes(d, en),
                    enabled: d.has('enabled'),
                  };
                  if (plans) {
                    const body = {
                      ...base,
                      group_id: value(d, 'group_id'),
                      monthly_price_cents: cents(d, 'monthly', en),
                      yearly_price_cents: cents(d, 'yearly', en),
                      benefits: value(d, 'benefits')
                        .split(/\r?\n/)
                        .map((x) => x.trim())
                        .filter(Boolean),
                    };
                    return plan ? b.plans.update(plan.id, body) : b.plans.create(body);
                  }
                  const body = {
                    ...base,
                    price_cents: cents(d, 'price', en),
                    duration_days: Number(d.get('days')),
                  };
                  return pack ? b.packs.update(pack.id, body) : b.packs.create(body);
                }}
              >
                <Input
                  name="name"
                  label={en ? 'Name' : '名称'}
                  required
                  defaultValue={item?.name}
                />
                <Size name="quota_bytes" label={capacity} initial={item?.quota_bytes} />
                {plans ? (
                  <>
                    <Price
                      name="monthly"
                      label={en ? 'Monthly price' : '月价'}
                      initial={plan?.monthly_price_cents}
                    />
                    <Price
                      name="yearly"
                      label={en ? 'Yearly price' : '年价'}
                      initial={plan?.yearly_price_cents}
                    />
                    <Choice
                      name="group_id"
                      label={en ? 'User group' : '关联用户组'}
                      items={names}
                      initial={plan?.group_id}
                    />
                  </>
                ) : (
                  <>
                    <Price name="price" label={priceLabel} initial={pack?.price_cents} />
                    <Input
                      type="number"
                      name="days"
                      label={en ? 'Duration in days (0 for permanent)' : '有效天数（0 为永久）'}
                      min={0}
                      max={36500}
                      required
                      defaultValue={pack?.duration_days ?? 0}
                    />
                  </>
                )}
                <Check name="enabled" label={enabled} initial={item?.enabled ?? true} />
                {plans && (
                  <Area
                    label={en ? 'Benefits (one per line)' : '套餐权益（每行一项）'}
                    name="benefits"
                    initial={plan?.benefits?.join('\n')}
                  />
                )}
              </Editor>
            )}
          </>
        );
      }}
    </Resource>
  );
}
function Orders() {
  const filters = useQuery();
  const source = useResource(b.orders, filters.params);
  const [detail, setDetail] = useState<Purchase>();
  const {
    state: { locale },
    refreshBootstrap,
    refreshUser,
  } = useApp();
  const en = locale === 'en-US';
  const statuses = en ? englishOrders : orderLabels;
  const methods = en ? englishChannels : channels;
  const cycles = en ? englishCycles : cycleLabels;
  const copy = en ? 'Copy' : '复制';
  const head = en
    ? ['User / Order no.', 'Product', 'Amount', 'Status', 'Created', 'Actions']
    : ['用户 / 订单号', '商品', '金额', '状态', '创建时间', '操作'];
  function customerName(order: Purchase) {
    if (!order.user_id) return en ? 'Guest' : '访客';
    if (order.user_name === null) return en ? 'Deleted user' : '已删除用户';
    return order.user_name?.trim() || (en ? 'Unnamed user' : '未命名用户');
  }
  function productName(order: Purchase) {
    return en && order.type === 'points' ? pointsLabel(order.amount_cents, en) : order.product_name;
  }
  function done() {
    source.reload();
    void refreshBootstrap();
    void refreshUser();
  }
  return (
    <div className="adm-panel">
      <div className="adm-tools">
        <SearchBox
          label={en ? 'User, order no. or product' : '用户名、订单号或商品名'}
          filters={filters}
        />
        <Select
          filters={filters}
          label={en ? 'All statuses' : '全部状态'}
          name="status"
          items={statuses}
        />
        <Reload reload={source.reload} />
      </div>
      <Results filters={filters} source={source}>
        {(page) => (
          <Table page={page.page} head={head}>
            {page.items.map((o: Purchase) => (
              <tr key={o.id}>
                <td>
                  <button
                    type="button"
                    className="adm-link max-w-full"
                    aria-haspopup="dialog"
                    onClick={() => setDetail(o)}
                  >
                    <span className="truncate">{customerName(o)}</span>
                    <ChevronRight size={15} aria-hidden="true" />
                  </button>
                  <small className="md:whitespace-nowrap">{o.order_no}</small>
                </td>
                <td data-label={head[1]}>
                  {productName(o)}
                  <small>
                    {cycles[o.cycle]}
                    {o.product_version != null && ' / v' + o.product_version}
                  </small>
                </td>
                <td data-label={head[2]}>
                  {money(o.amount_cents, locale)}
                  <small>
                    {methods[o.payment_method] ??
                      (o.payment_method || (en ? 'Not selected' : '未选择渠道'))}
                  </small>
                  {!!o.refunded_cents && (
                    <small>
                      {en ? 'Refunded' : '已退'} {money(o.refunded_cents, locale)}
                    </small>
                  )}
                </td>
                <td data-label={head[3]}>
                  <Badge
                    tone={
                      o.refund_request === 'required' || o.status === 'pending'
                        ? 'warn'
                        : o.status === 'paid' && !o.refund_request
                          ? 'success'
                          : 'info'
                    }
                  >
                    {o.refund_request === 'required'
                      ? en
                        ? 'Late payment, refund due'
                        : '逾期到账，待退款'
                      : o.refund_request === 'processing'
                        ? en
                          ? 'Refund in progress'
                          : '退款处理中'
                        : (statuses[o.status] ?? o.status)}
                  </Badge>
                </td>
                <td data-label={head[4]}>{when(o.created_at, locale)}</td>
                <td>
                  <div className="adm-row">
                    <OrderActions order={o} done={done} />
                  </div>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Results>
      {detail && (
        <Modal title={en ? 'Order details' : '订单详情'} close={() => setDetail(undefined)}>
          <dl className="adm-detail adm-order-detail">
            <dt>{en ? 'User' : '用户'}</dt>
            <dd>{customerName(detail)}</dd>
            {detail.user_id && (
              <>
                <dt>{en ? 'User ID' : '用户 ID'}</dt>
                <dd>
                  <span>{detail.user_id}</span>
                  <CopyButton label={copy} text={detail.user_id} />
                </dd>
              </>
            )}
            <dt>{en ? 'Order no.' : '订单号'}</dt>
            <dd>
              <span>{detail.order_no}</span>
              <CopyButton label={copy} text={detail.order_no} />
            </dd>
            {detail.transaction_id && (
              <>
                <dt>{en ? 'Transaction ID' : '交易号'}</dt>
                <dd>
                  <span>{detail.transaction_id}</span>
                  <CopyButton label={copy} text={detail.transaction_id} />
                </dd>
              </>
            )}
            <dt>{en ? 'Product' : '商品'}</dt>
            <dd>{productName(detail)}</dd>
            <dt>{en ? 'Amount' : '订单金额'}</dt>
            <dd>{money(detail.amount_cents, locale)}</dd>
            <dt>{en ? 'Created' : '创建时间'}</dt>
            <dd>{when(detail.created_at, locale)}</dd>
          </dl>
        </Modal>
      )}
    </div>
  );
}

function OrderActions({ order: o, done }: { order: Purchase; done: () => void }) {
  const { locale } = useApp().state;
  const en = locale === 'en-US';
  const pending = o.status === 'pending';
  if (!pending && o.status !== 'paid' && !o.refund_request) return <>—</>;
  const manual = !o.payment_method || o.payment_method === 'manual' || o.payment_method === 'mock';
  if (pending && !manual && !expired(o))
    return <>{en ? 'Awaiting provider confirmation' : '等待渠道确认'}</>;
  const points = o.payment_method === 'points';
  const amount = points ? pointsLabel(o.amount_cents, en) : money(o.amount_cents, locale);
  const action = pending
    ? {
        label: en ? 'Confirm payment' : '确认到账',
        detail: en ? `Confirm receipt of ${amount} offline?` : `确认已收到线下款项 ${amount}？`,
        message: en ? 'Payment confirmed' : '已确认到账',
      }
    : points
      ? {
          label: en ? 'Return points' : '退回积分',
          detail: en
            ? `Return ${amount} and revoke the order benefits?`
            : `退回积分并撤销本单权益 ${amount}？`,
          message: en ? 'Points returned' : '积分已退回',
        }
      : manual
        ? {
            label: en ? 'Record refund' : '登记退款',
            detail: en
              ? `Confirm that ${amount} was refunded offline?`
              : `确认已在线下退款 ${amount}？`,
            message: en ? 'Refund recorded' : '已登记退款',
          }
        : {
            label: en ? 'Request refund' : '申请原路退款',
            detail: en
              ? `Request a full refund of ${amount} to the original payment method?`
              : `向支付渠道申请全额退款 ${amount}？`,
            message: en ? 'Refund requested' : '已提交退款申请',
          };
  return (
    <>
      {(!pending || manual) && !o.refunded_cents && (
        <Action
          label={
            o.refund_request === 'processing' ? (en ? 'Retry refund' : '重试退款') : action.label
          }
          confirm={
            <>
              {o.order_no}
              <br />
              {action.detail}
            </>
          }
          danger={!pending}
          action={() => b.updateOrder(o.id, pending ? 'paid' : 'refunded')}
          done={done}
          message={action.message}
        />
      )}
      {!!o.refunded_cents && (
        <small>
          {en ? 'Refund the balance through the original provider.' : '请在原渠道退回余款'}
        </small>
      )}
      {pending && (
        <Action
          label={en ? 'Cancel order' : '取消订单'}
          confirm={en ? `Cancel order ${o.order_no}?` : `取消订单 ${o.order_no}？`}
          action={() => b.updateOrder(o.id, 'canceled')}
          done={done}
          message={en ? 'Order canceled' : '订单已取消'}
        />
      )}
    </>
  );
}

type Report = RecordPage & {
  channels: string[];
  groups: {
    payment_method: string;
    order_count: number;
    gross_cents: number;
    refunded_cents: number;
  }[];
  wallets: { net_points: number; frozen_points: number };
  discrepancies: { id: string; order_no: string; transaction_id: string; payment_method: string }[];
  share_bps: number;
};
const loadReport = (params: AdminQuery) =>
  requestData<Report>('/api/v1/admin/billing/reconciliation' + query(params));
function Reconciliation() {
  const { locale } = useApp().state;
  const en = locale === 'en-US';
  const methods = en ? englishChannels : channels;
  const filters = useQuery({ page: '1' });
  const source = useResource(loadReport, filters.params);
  const head = en
    ? ['Payment method', 'Orders', 'Gross', 'Refunded', 'Net']
    : ['结算方式', '成交笔数', '成交金额', '已退金额', '净额'];
  const issues = en
    ? ['Orders to reconcile', 'Payment method', 'Transaction ID']
    : ['待核对订单', '渠道', '交易号'];
  return (
    <Resource source={source} keepPrevious>
      {(r) => (
        <div className="adm-panel">
          <div className="adm-tools">
            <strong>{en ? 'Active payment methods' : '启用渠道'}</strong>
            {r.channels.map((m) => (
              <Badge key={m}>{methods[m] ?? m}</Badge>
            ))}
            <Reload reload={source.reload} />
          </div>
          <div className="adm-tools">
            <span>
              {en ? 'User points' : '用户积分'} {r.wallets.net_points.toLocaleString(locale)}
            </span>
            <span>
              {en ? 'Frozen' : '冻结'} {r.wallets.frozen_points.toLocaleString(locale)}
            </span>
            <span>
              {en ? 'Revenue share' : '分享分成'} {r.share_bps / 100}%
            </span>
          </div>
          {r.groups.length ? (
            <Table head={head}>
              {r.groups.map((g) => (
                <tr key={g.payment_method}>
                  <td>{methods[g.payment_method] ?? g.payment_method}</td>
                  <td data-label={head[1]}>{g.order_count.toLocaleString(locale)}</td>
                  <td data-label={head[2]}>{money(g.gross_cents, locale)}</td>
                  <td data-label={head[3]}>{money(g.refunded_cents, locale)}</td>
                  <td data-label={head[4]}>{money(g.gross_cents - g.refunded_cents, locale)}</td>
                </tr>
              ))}
            </Table>
          ) : (
            <Empty label={en ? 'No completed orders' : '暂无成交订单'} />
          )}
          {r.discrepancies.length ? (
            <>
              <Table page={r.page} head={issues}>
                {r.discrepancies.map((d) => (
                  <tr key={d.id}>
                    <td data-label={issues[0]}>{d.order_no}</td>
                    <td data-label={issues[1]}>{methods[d.payment_method] ?? d.payment_method}</td>
                    <td data-label={issues[2]}>{d.transaction_id || (en ? 'Missing' : '缺失')}</td>
                  </tr>
                ))}
              </Table>
              <Pagination
                page={r.page ?? 1}
                pages={r.pages ?? 1}
                total={r.total}
                onChange={(n) => filters.change('page', String(n))}
              />
            </>
          ) : (
            <div className="adm-tools">
              <Badge tone="success">{en ? 'No internal discrepancies' : '站内账目一致'}</Badge>
            </div>
          )}
        </div>
      )}
    </Resource>
  );
}
const types = { points: '积分', plan: '会员套餐', pack: '扩容包', quota: '自定义容量' };
const englishTypes: typeof types = {
  points: 'Points',
  plan: 'Membership plan',
  pack: 'Storage pack',
  quota: 'Custom storage',
};
const loadCodes = () => Promise.all([b.codes(), b.plans.list(), b.packs.list()]);
function Codes() {
  const { locale } = useApp().state;
  const en = locale === 'en-US';
  const source = useResource(loadCodes);
  const [open, show] = useState(false);
  const [type, choose] = useState<RedeemCode['type']>('plan');
  const [result, set] = useState<string[]>([]);
  const output = result.join('\n');
  const typeLabel = en ? 'Code type' : '兑换类型';
  const productLabel = en ? 'Product' : '商品';
  const head = en
    ? ['Batch / ID', 'Reward', 'Duration (days)', 'Used / Limit', 'Redeem by', 'Actions']
    : ['批次 / 编号', '兑换内容', '权益天数', '已用 / 上限', '兑换截止时间', '操作'];
  return (
    <>
      {result.length > 0 && (
        <Modal
          title={
            en
              ? `${result.length} ${result.length === 1 ? 'code' : 'codes'} generated`
              : `已生成 ${result.length} 个兑换码`
          }
          close={() => set([])}
        >
          <label className="adm-field">
            <span>
              {en
                ? 'Copy before closing. Codes are shown only once.'
                : '兑换码仅显示一次，请复制保存。'}
            </span>
            <textarea
              readOnly
              className="font-mono"
              rows={Math.min(10, result.length)}
              value={output}
              aria-label={en ? 'Generated codes' : '生成的兑换码'}
            />
          </label>
          <footer>
            <CopyButton label={en ? 'Copy all' : '复制全部'} text={output} />
          </footer>
        </Modal>
      )}
      <Resource source={source} keepPrevious>
        {([rows, plans, packs]) => {
          const targets = (type === 'plan' ? plans : packs).filter((p) => p.enabled);
          const names = Object.fromEntries([...plans, ...packs].map((p) => [p.id, p.name]));
          return (
            <>
              <div className="adm-row justify-end">
                <button className="adm-primary" onClick={() => show(true)}>
                  <Ticket size={18} />
                  {en ? 'Generate codes' : '批量生成'}
                </button>
              </div>
              <div className="adm-panel">
                {rows.length ? (
                  <PagedTable items={rows} head={head}>
                    {(r) => (
                      <tr key={r.id}>
                        <td data-label={head[0]}>
                          <code>
                            {r.batch_id?.slice(0, 8) || (en ? 'Legacy batch' : '历史批次')}
                          </code>
                          <small>{r.id.slice(3, 13)}</small>
                        </td>
                        <td data-label={head[1]}>
                          {r.type === 'points'
                            ? r.points == null
                              ? en
                                ? 'No data'
                                : '暂无数据'
                              : pointsLabel(r.points, en)
                            : r.type === 'quota'
                              ? bytes(r.quota_bytes, locale)
                              : names[r.target_id] || r.target_id}
                        </td>
                        <td data-label={head[2]}>
                          {r.type === 'points'
                            ? '—'
                            : r.duration_days ||
                              (r.type === 'pack'
                                ? en
                                  ? 'Pack duration'
                                  : '按商品期限'
                                : en
                                  ? 'Permanent'
                                  : '永久')}
                        </td>
                        <td data-label={head[3]}>
                          {r.used_count} / {r.max_uses}
                        </td>
                        <td data-label={head[4]}>
                          {r.expires_at
                            ? when(r.expires_at, locale)
                            : en
                              ? 'No expiry'
                              : '长期有效'}
                        </td>
                        <td>
                          <Action
                            label={en ? 'Delete' : '删除'}
                            confirm={
                              en
                                ? 'This code will stop working immediately. Previously redeemed benefits will remain.'
                                : '删除后此兑换码立即失效，已兑换的权益保留。'
                            }
                            action={() => b.deleteCode(r.id)}
                            done={source.reload}
                            message={en ? 'Code deleted' : '兑换码已删除'}
                          />
                        </td>
                      </tr>
                    )}
                  </PagedTable>
                ) : (
                  <Empty label={en ? 'No redemption codes' : '暂无兑换码'} />
                )}
              </div>
              {open && (
                <Editor
                  title={en ? 'Generate redemption codes' : '批量生成兑换码'}
                  close={() => show(false)}
                  done={source.reload}
                  submit={en ? 'Generate' : '生成兑换码'}
                  message=""
                  save={async (d) => {
                    const target_id = value(d, 'target_id');
                    if ((type === 'plan' || type === 'pack') && !target_id)
                      throw Error(
                        en ? 'Enable a product of this type first.' : '请先启用该类型的商品',
                      );
                    const expires_at = expiry(d);
                    if (expires_at && Date.parse(expires_at) <= Date.now())
                      throw Error(
                        en ? 'Choose a future redemption deadline.' : '兑换截止时间须晚于当前时间',
                      );
                    const codes = await b.generate({
                      type,
                      ...(type === 'points'
                        ? { points: Number(d.get('points')) }
                        : type === 'quota'
                          ? { quota_bytes: quotaBytes(d, en) }
                          : { target_id }),
                      count: Number(d.get('count')),
                      duration_days: Number(d.get('days')),
                      max_uses: Number(d.get('uses')),
                      expires_at,
                    });
                    set(codes.map((c) => c.code));
                  }}
                >
                  <Field label={typeLabel} name="type">
                    <Picker
                      label={typeLabel}
                      options={en ? englishTypes : types}
                      value={type}
                      onChange={(v) => choose(v as RedeemCode['type'])}
                    />
                  </Field>
                  {type === 'points' ? (
                    <Input
                      label={en ? 'Points' : '积分数'}
                      name="points"
                      type="number"
                      min={1}
                      max={99999999}
                      required
                    />
                  ) : type === 'quota' ? (
                    <Size label={en ? 'Storage' : '容量'} name="quota_bytes" />
                  ) : targets.length ? (
                    <Choice
                      key={type}
                      label={productLabel}
                      name="target_id"
                      items={Object.fromEntries(targets.map((p) => [p.id, p.name]))}
                    />
                  ) : (
                    <Field label={productLabel} name="target_id">
                      <Picker
                        disabled
                        label={productLabel}
                        options={{ '': en ? 'No enabled products' : '暂无已启用的商品' }}
                      />
                    </Field>
                  )}
                  <Input
                    name="count"
                    type="number"
                    label={en ? 'Number of codes' : '生成数量'}
                    min={1}
                    max={500}
                    required
                    defaultValue={1}
                  />
                  <Input
                    name="uses"
                    type="number"
                    label={en ? 'Uses per code' : '每个码可用次数'}
                    min={1}
                    required
                    defaultValue={1}
                  />
                  {type !== 'points' && (
                    <Input
                      name="days"
                      type="number"
                      label={
                        type === 'pack'
                          ? en
                            ? 'Duration in days (0 for pack duration)'
                            : '权益天数（0 沿用商品期限）'
                          : en
                            ? 'Duration in days (0 for permanent)'
                            : '权益天数（0 为永久）'
                      }
                      min={0}
                      max={36500}
                      required
                      defaultValue={0}
                    />
                  )}
                  <Input
                    name="expires_at"
                    type="datetime-local"
                    label={en ? 'Redeem by (optional)' : '兑换截止时间（可选）'}
                  />
                </Editor>
              )}
            </>
          );
        }}
      </Resource>
    </>
  );
}
