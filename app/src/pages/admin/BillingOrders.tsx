import { useState } from 'react';
import { ChevronRight, Download, RotateCcw } from 'lucide-react';
import { channels, expired, type Purchase } from '../../lib/billingPayments';
import {
  ApiError,
  query,
  requestData,
  requestRaw,
  type AdminPage,
  type AdminQuery,
} from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import { useApp } from '../../lib/store';
import { CopyButton } from '../../components/ui/Common';
import {
  CardGridSkeleton,
  TableSkeleton,
  type TableSkeletonColumn,
} from '../../components/ui/Skeleton';
import { cycleLabels, money, orderLabels, resourceError } from '../../lib/resources';
import { admin, useKeepPrevious, useQuery, useResource, when } from './data';
import { Action, Badge, ErrorBar, Modal, Reload, Results, SearchBox, Select, Table } from './ui';
import { isNonChineseLocale } from '../../lib/appearance';

const b = admin.billing;
const ordersEndpoint = '/api/v1/admin/billing/orders';
const exportEndpoint = '/api/v1/admin/billing/orders/export';

export const englishChannels: Record<string, string> = {
  points: 'Points',
  wechat: 'WeChat Pay',
  alipay: 'Alipay',
  stripe: 'Stripe',
  custom: 'Online payment',
  manual: 'Offline payment',
};

export const englishOrders: typeof orderLabels = {
  pending: 'Pending',
  paid: 'Paid',
  refunded: 'Refunded',
  canceled: 'Canceled',
  expired: 'Expired',
};

export const englishCycles: typeof cycleLabels = {
  monthly: 'Monthly',
  yearly: 'Yearly',
  once: 'One-time',
};

export const pointsLabel = (count: number, en: boolean) =>
  en ? `${count} ${count === 1 ? 'point' : 'points'}` : `${count} 积分`;

type OrderStatusKey = Purchase['status'];

interface OrderStatusSummary {
  count: number;
  amount_cents: number;
  refunded_cents: number;
}

interface OrderSummary {
  order_count: number;
  amount_cents: number;
  refunded_cents: number;
  net_cents: number;
  by_status: Record<OrderStatusKey, OrderStatusSummary>;
}

interface AdminOrderPage extends AdminPage<Purchase> {
  summary: OrderSummary;
}

const statusOrder: OrderStatusKey[] = ['paid', 'pending', 'refunded', 'canceled', 'expired'];
const emptyStatusSummary: OrderStatusSummary = { count: 0, amount_cents: 0, refunded_cents: 0 };

const loadOrders = (params: AdminQuery) =>
  requestData<AdminOrderPage>(ordersEndpoint + query(params));

// Advance by calendar day, not 24 hours: local midnight can move at DST boundaries.
function dayBoundary(day: string, offset: number) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day)) return '';
  const [year, month, date] = day.split('-').map(Number);
  const local = new Date(0);
  local.setFullYear(year, month - 1, date + offset);
  local.setHours(0, 0, 0, 0);
  return Number.isNaN(local.getTime()) ? '' : local.toISOString();
}

function countLabel(count: number, en: boolean, locale: Locale) {
  const formatted = count.toLocaleString(locale);
  if (!en) return `${formatted} 笔`;
  return `${formatted} ${count === 1 ? 'order' : 'orders'}`;
}

function parseDownloadFilename(disposition: string | null) {
  if (!disposition) return '';
  const utf8 = /filename\*=UTF-8''([^;]+)/i.exec(disposition);
  if (utf8) {
    try {
      return decodeURIComponent(utf8[1]);
    } catch {
      return '';
    }
  }
  const ascii = /filename="?([^";]+)"?/i.exec(disposition);
  return ascii ? ascii[1].trim() : '';
}

function formatOrderError(locale: Locale, err: unknown) {
  if (isNonChineseLocale(locale) && err instanceof ApiError) {
    if (err.fieldErrors?.created_before) {
      return err.fieldErrors.created_before === '结束时间须晚于开始时间'
        ? 'Start date must be on or before the end date.'
        : 'Invalid end date.';
    }
    if (err.fieldErrors?.created_from) return 'Invalid start date.';
    if (err.fieldErrors?.payment_method) return 'Invalid payment method filter.';
    if (err.fieldErrors?.status) return 'Invalid order status filter.';
  }
  return resourceError(locale, err);
}

function orderStatusLabel(order: Purchase, statuses: Record<OrderStatusKey, string>, en: boolean) {
  if (order.refund_request === 'required')
    return en ? 'Late payment, refund due' : '逾期到账，待退款';
  if (order.refund_request === 'processing') return en ? 'Refund in progress' : '退款处理中';
  return statuses[order.status] ?? order.status;
}

function orderStatusTone(order: Purchase): 'info' | 'success' | 'warn' {
  if (order.refund_request === 'required' || order.status === 'pending') return 'warn';
  if (order.status === 'paid' && !order.refund_request) return 'success';
  return 'info';
}

function OrderSummaryStrip({ summary, locale }: { summary: OrderSummary; locale: Locale }) {
  const en = isNonChineseLocale(locale);
  const statuses = en ? englishOrders : orderLabels;
  const paid = summary.by_status.paid ?? emptyStatusSummary;
  const refunded = summary.by_status.refunded ?? emptyStatusSummary;
  return (
    <section
      className="billing-summary mp-hairline-t mp-hairline-b"
      aria-label={en ? 'Order reconciliation summary' : '订单对账汇总'}
    >
      <div className="billing-summary-totals">
        <div className="billing-metric">
          <span className="billing-metric-label">{en ? 'Matching orders' : '匹配订单'}</span>
          <strong className="billing-metric-value" data-summary-field="order_count">
            {countLabel(summary.order_count, en, locale)}
          </strong>
          <small data-summary-field="amount_cents">
            {en ? 'Order total' : '订单总额'} {money(summary.amount_cents, locale)}
          </small>
        </div>
        <div className="billing-metric">
          <span className="billing-metric-label">{en ? 'Net received' : '实收净额'}</span>
          <strong
            className="billing-metric-value"
            data-tone={summary.net_cents > 0 ? 'success' : undefined}
            data-summary-field="net_cents"
          >
            {money(summary.net_cents, locale)}
          </strong>
          <small>
            {en
              ? `${paid.count.toLocaleString(locale)} paid`
              : `已支付 ${countLabel(paid.count, false, locale)}`}
          </small>
        </div>
        <div className="billing-metric">
          <span className="billing-metric-label">{en ? 'Total refunded' : '累计已退'}</span>
          <strong
            className="billing-metric-value"
            data-tone={summary.refunded_cents > 0 ? 'info' : undefined}
            data-summary-field="refunded_cents"
          >
            {money(summary.refunded_cents, locale)}
          </strong>
          <small>
            {en
              ? `${refunded.count.toLocaleString(locale)} ${refunded.count === 1 ? 'full refund' : 'full refunds'}`
              : `全额退款 ${countLabel(refunded.count, false, locale)}`}
          </small>
        </div>
      </div>
      <div
        className="billing-summary-statuses mp-hairline-t"
        aria-label={en ? 'Summary by status' : '按状态汇总'}
      >
        {statusOrder.map((key) => {
          const item = summary.by_status[key] ?? emptyStatusSummary;
          return (
            <div className="billing-status-cell" key={key} data-summary-status={key}>
              <span className="billing-status-head">
                <i className="billing-status-dot" data-status={key} aria-hidden="true" />
                <span>{statuses[key]}</span>
                <span className="billing-status-count">{countLabel(item.count, en, locale)}</span>
              </span>
              <strong className="billing-status-amount">{money(item.amount_cents, locale)}</strong>
            </div>
          );
        })}
      </div>
    </section>
  );
}

export function Orders() {
  const filters = useQuery();
  const source = useResource(loadOrders, filters.params);
  const initialOrders = useKeepPrevious(source.data);
  const [detail, setDetail] = useState<Purchase>();
  const [fromDate, setFromDate] = useState('');
  const [toDate, setToDate] = useState('');
  const [resetKey, setResetKey] = useState(0);
  const [exporting, setExporting] = useState(false);
  const [exportError, setExportError] = useState('');
  const {
    state: { locale },
    toast,
    refreshBootstrap,
    refreshUser,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const statuses = en ? englishOrders : orderLabels;
  const methods = en ? englishChannels : channels;
  const channelOptions = {
    ...methods,
    unselected: en ? 'Not selected' : '未选择渠道',
  };
  const cycles = en ? englishCycles : cycleLabels;
  const copy = en ? 'Copy' : '复制';
  const head = en
    ? ['User / Order no.', 'Product', 'Amount', 'Status', 'Created', 'Actions']
    : ['用户 / 订单号', '商品', '金额', '状态', '创建时间', '操作'];

  const invalidRange = Boolean(fromDate && toDate && fromDate > toDate);
  const rangeError = invalidRange
    ? en
      ? 'Start date must be on or before the end date.'
      : '开始日期不能晚于结束日期'
    : '';
  const hasFilters = Boolean(
    filters.params.q ||
    filters.params.status ||
    filters.params.payment_method ||
    fromDate ||
    toDate,
  );
  const matchingCount = source.data?.summary?.order_count ?? 0;

  function applyDateRange(nextFrom: string, nextTo: string) {
    setFromDate(nextFrom);
    setToDate(nextTo);
    setExportError('');
    if (nextFrom && nextTo && nextFrom > nextTo) return;
    filters.change('created_from', nextFrom ? dayBoundary(nextFrom, 0) : '');
    filters.change('created_before', nextTo ? dayBoundary(nextTo, 1) : '');
  }

  function resetAll() {
    setFromDate('');
    setToDate('');
    setExportError('');
    filters.reset();
    setResetKey((k) => k + 1);
  }

  async function exportCsv() {
    if (exporting || invalidRange) return;
    setExporting(true);
    setExportError('');
    try {
      const exportParams: AdminQuery = {
        q: filters.params.q,
        status: filters.params.status,
        payment_method: filters.params.payment_method,
        created_from: filters.params.created_from,
        created_before: filters.params.created_before,
        sort: filters.params.sort,
        order: filters.params.order,
        locale,
      };
      const resp = await requestRaw<Response>(exportEndpoint + query(exportParams), {
        stream: true,
      });
      const blob = await resp.blob();
      const name =
        parseDownloadFilename(resp.headers.get('Content-Disposition')) || 'meowpan-orders.csv';
      const url = URL.createObjectURL(blob);
      try {
        const a = document.createElement('a');
        a.href = url;
        a.download = name;
        a.style.display = 'none';
        document.body.append(a);
        a.click();
        a.remove();
      } finally {
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      }
      toast(en ? 'Reconciliation CSV exported' : '对账 CSV 已导出', 'success');
    } catch (err) {
      setExportError(formatOrderError(locale, err));
    } finally {
      setExporting(false);
    }
  }

  function customerName(order: Purchase) {
    if (!order.user_id) return en ? 'Guest' : '访客';
    if (order.user_name === null) return en ? 'Deleted user' : '已删除用户';
    return order.user_name?.trim() || (en ? 'Unnamed user' : '未命名用户');
  }

  function productName(order: Purchase) {
    return en && order.type === 'points' ? pointsLabel(order.amount_cents, en) : order.product_name;
  }

  function channelName(method: string) {
    return methods[method] ?? (method || (en ? 'Not selected' : '未选择渠道'));
  }

  function done() {
    source.reload();
    void refreshBootstrap();
    void refreshUser();
  }

  const skeletonColumns: TableSkeletonColumn[] = [
    { label: head[0], kind: 'dual' },
    { label: head[1], kind: 'dual', width: '160px' },
    { label: head[2], kind: 'dual', width: '120px' },
    { label: head[3], kind: 'badge', width: '110px' },
    { label: head[4], kind: 'text', width: '150px' },
    { label: head[5], kind: 'actions', width: '110px', align: 'right' },
  ];

  if (!initialOrders && source.error) {
    return <ErrorBar message={source.error} retry={source.reload} />;
  }

  return (
    <div className="adm-panel billing-orders-panel">
      <div className="adm-tools billing-order-tools">
        <SearchBox
          key={resetKey}
          label={en ? 'User, order no. or product' : '用户名、订单号或商品名'}
          filters={filters}
        />
        <Select
          filters={filters}
          label={en ? 'All statuses' : '全部状态'}
          name="status"
          items={statuses}
        />
        <Select
          filters={filters}
          label={en ? 'All channels' : '全部渠道'}
          name="payment_method"
          items={channelOptions}
        />
        <div
          className="billing-date-range"
          role="group"
          aria-label={en ? 'Local date range' : '本地日期范围'}
        >
          <label className="billing-date-field">
            <span>{en ? 'From' : '开始日期'}</span>
            <input
              type="date"
              name="created_from_date"
              aria-label={en ? 'Start date' : '开始日期'}
              value={fromDate}
              aria-invalid={invalidRange}
              onChange={(e) => applyDateRange(e.currentTarget.value, toDate)}
            />
          </label>
          <label className="billing-date-field">
            <span>{en ? 'To' : '结束日期'}</span>
            <input
              type="date"
              name="created_to_date"
              aria-label={en ? 'End date' : '结束日期'}
              value={toDate}
              aria-invalid={invalidRange}
              onChange={(e) => applyDateRange(fromDate, e.currentTarget.value)}
            />
          </label>
        </div>
        <div className="billing-order-toolbar-actions">
          {hasFilters && (
            <button type="button" className="adm-link" onClick={resetAll}>
              <RotateCcw size={15} aria-hidden="true" />
              {en ? 'Reset' : '重置筛选'}
            </button>
          )}
          <button
            type="button"
            className="adm-secondary billing-export-btn"
            disabled={exporting || invalidRange || !source.data || matchingCount === 0}
            aria-busy={exporting}
            onClick={() => void exportCsv()}
          >
            <Download size={16} aria-hidden="true" />
            {exporting ? (en ? 'Exporting…' : '导出中…') : en ? 'Export CSV' : '导出 CSV'}
          </button>
          <Reload reload={source.reload} />
        </div>
      </div>
      {(rangeError || exportError) && (
        <div className="billing-order-feedback">
          {rangeError && <ErrorBar message={rangeError} />}
          {exportError && <ErrorBar message={exportError} retry={() => void exportCsv()} />}
        </div>
      )}
      <Results
        filters={filters}
        source={source}
        fallback={
          <>
            <div className="mp-hairline-t mp-hairline-b p-4">
              <CardGridSkeleton variant="kpi" count={3} />
            </div>
            <TableSkeleton bordered={false} rows={10} columns={skeletonColumns} />
          </>
        }
        summary={(page) => <OrderSummaryStrip summary={page.summary} locale={locale} />}
      >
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
                  <small>{channelName(o.payment_method)}</small>
                  {!!o.refunded_cents && (
                    <small>
                      {en ? 'Refunded' : '已退'} {money(o.refunded_cents, locale)}
                    </small>
                  )}
                </td>
                <td data-label={head[3]}>
                  <Badge tone={orderStatusTone(o)}>{orderStatusLabel(o, statuses, en)}</Badge>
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
            <dt>{en ? 'Payment method' : '支付渠道'}</dt>
            <dd>{channelName(detail.payment_method)}</dd>
            <dt>{en ? 'Status' : '订单状态'}</dt>
            <dd>{orderStatusLabel(detail, statuses, en)}</dd>
            <dt>{en ? 'Amount' : '订单金额'}</dt>
            <dd>{money(detail.amount_cents, locale)}</dd>
            {!!detail.refunded_cents && (
              <>
                <dt>{en ? 'Refunded' : '已退金额'}</dt>
                <dd>{money(detail.refunded_cents, locale)}</dd>
              </>
            )}
            <dt>{en ? 'Created' : '创建时间'}</dt>
            <dd>{when(detail.created_at, locale)}</dd>
            {detail.paid_at && (
              <>
                <dt>{en ? 'Paid' : '支付时间'}</dt>
                <dd>{when(detail.paid_at, locale)}</dd>
              </>
            )}
          </dl>
        </Modal>
      )}
    </div>
  );
}

function OrderActions({ order: o, done }: { order: Purchase; done: () => void }) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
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
