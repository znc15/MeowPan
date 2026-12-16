import { useState } from 'react';
import { Plus, Ticket, HardDrive, Crown } from 'lucide-react';
import type { BillingPack, BillingPlan, RedeemCode } from '../../lib/api';
import { useApp } from '../../lib/store';
import { Tabs, CopyButton } from '../../components/ui/Common';
import Picker from '../../components/ui/Select';
import { cycleLabels, money, orderLabels, expiry } from '../../lib/resources';
import { admin, useResource, useQuery, value, bytes, when } from './data';
import {
  Action,
  Badge,
  Empty,
  Modal,
  Reload,
  Resource,
  Results,
  SearchBox,
  Select,
  Table,
} from './ui';
import { Area, Check, Choice, Editor, Field, Input, Size } from './forms';
const b = admin.billing;
const tabs = { plans: '会员套餐', packs: '容量扩容包', orders: '订单管理', codes: '兑换码管理' };
export default function Billing() {
  const [tab, choose] = useState<keyof typeof tabs>('plans');
  return (
    <>
      <Tabs items={tabs} current={tab} onChange={choose} />
      {tab === 'orders' ? (
        <Orders />
      ) : tab === 'codes' ? (
        <Codes />
      ) : (
        <Products key={tab} plans={tab === 'plans'} />
      )}
    </>
  );
}
const load = () => Promise.all([b.plans.list(), b.packs.list(), admin.listGroups()]);
type Product = BillingPack | BillingPlan;
function cents(f: FormData, k: string) {
  const [whole, part = ''] = value(f, k).split('.');
  const n = Number(whole + part.padEnd(2, '0'));
  if (!Number.isSafeInteger(n) || n < 0 || part.length > 2) throw Error('请填写精确到分的金额');
  return n;
}
function Price({ label, name, initial }: { label: string; name: string; initial?: number }) {
  return (
    <Input
      name={name}
      label={label + '（元）'}
      inputMode="decimal"
      required
      pattern="[0-9]+([.][0-9]{1,2})?"
      title="最多两位小数"
      defaultValue={initial == null ? '' : (initial / 100).toFixed(2)}
    />
  );
}
function Products({ plans }: { plans: boolean }) {
  const source = useResource(load);
  const [item, edit] = useState<Product | null>();
  const [price, quick] = useState<BillingPack>();
  const title = plans ? '套餐' : '扩容包';
  const service = plans ? b.plans : b.packs;
  const Shape = plans ? Crown : HardDrive;
  return (
    <Resource source={source}>
      {([ps, packs, groups]) => {
        const rows: Product[] = plans ? ps : packs;
        const names = Object.fromEntries(groups.map((g) => [g.id, g.name]));
        const plan = item && 'group_id' in item ? item : null,
          pack = item && 'price_cents' in item ? item : null;
        return (
          <>
            <div className="adm-row justify-end">
              <button className="adm-primary" onClick={() => edit(null)}>
                <Plus size={17} />
                新增{title}
              </button>
            </div>
            <div className="adm-panel">
              {rows.length ? (
                <Table
                  head={[
                    title,
                    '容量',
                    plans ? '用户组 / 权益' : '有效期',
                    plans ? '月价 / 年价' : '售价',
                    '状态',
                    '操作',
                  ]}
                >
                  {rows.map((p) => (
                    <tr key={p.id}>
                      <td>
                        <div className="adm-row">
                          <span className="adm-shape">
                            <Shape size={19} />
                          </span>
                          <strong>{p.name}</strong>
                        </div>
                      </td>
                      <td>{bytes(p.quota_bytes)}</td>
                      {'group_id' in p ? (
                        <>
                          <td>
                            {names[p.group_id] ?? p.group_id}
                            <small>{p.benefits?.join(' / ')}</small>
                          </td>
                          <td>
                            {money(p.monthly_price_cents)} / {money(p.yearly_price_cents)}
                          </td>
                        </>
                      ) : (
                        <>
                          <td>{p.duration_days ? p.duration_days + ' 天' : '永久'}</td>
                          <td>
                            {p.price_cents ? (
                              money(p.price_cents)
                            ) : (
                              <Badge tone="warn">待定价</Badge>
                            )}
                          </td>
                        </>
                      )}
                      <td>
                        <Badge tone={p.enabled ? 'success' : 'warn'}>
                          {p.enabled ? '已启用' : '已停用'}
                        </Badge>
                      </td>
                      <td>
                        <div className="adm-row">
                          {'price_cents' in p && (
                            <button className="adm-link" onClick={() => quick(p)}>
                              定价上架
                            </button>
                          )}
                          <button className="adm-link" onClick={() => edit(p)}>
                            编辑
                          </button>
                          <Action
                            label={p.enabled ? '停用' : '启用'}
                            action={() => service.update(p.id, { enabled: !p.enabled })}
                            message="状态已更新"
                            done={source.reload}
                          />
                          {p.id !== 'plan-free' && (
                            <Action
                              label="删除"
                              confirm={'删除「' + p.name + '」？'}
                              message="商品已删除"
                              action={() => service.delete(p.id)}
                              done={source.reload}
                            />
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </Table>
              ) : (
                <Empty label={'暂无' + title} />
              )}
            </div>
            {price && (
              <Editor
                title={'定价上架 / ' + price.name}
                submit="确认上架"
                close={() => quick(undefined)}
                done={source.reload}
                save={(d) => {
                  const n = cents(d, 'price');
                  if (n === 0) throw Error('上架价格需高于 0 元');
                  return b.packs.update(price.id, { price_cents: n, enabled: true });
                }}
              >
                <Price name="price" label="售价" initial={price.price_cents} />
              </Editor>
            )}
            {item !== undefined && (
              <Editor
                title={(item ? '编辑' : '新增') + title}
                close={() => edit(undefined)}
                done={source.reload}
                save={(d) => {
                  const base = {
                    name: value(d, 'name'),
                    quota_bytes: value(d, 'quota_bytes'),
                    enabled: d.has('enabled'),
                  };
                  if (plans) {
                    const body = {
                      ...base,
                      group_id: value(d, 'group_id'),
                      monthly_price_cents: cents(d, 'monthly'),
                      yearly_price_cents: cents(d, 'yearly'),
                      benefits: value(d, 'benefits')
                        .split(/\r?\n/)
                        .map((x) => x.trim())
                        .filter(Boolean),
                    };
                    return plan ? b.plans.update(plan.id, body) : b.plans.create(body);
                  }
                  const body = {
                    ...base,
                    price_cents: cents(d, 'price'),
                    duration_days: Number(d.get('days')),
                  };
                  return pack ? b.packs.update(pack.id, body) : b.packs.create(body);
                }}
              >
                <Input name="name" label="名称" required defaultValue={item?.name} />
                <Size name="quota_bytes" label="容量" initial={item?.quota_bytes} />
                {plans ? (
                  <>
                    <Price name="monthly" label="月价" initial={plan?.monthly_price_cents} />
                    <Price name="yearly" label="年价" initial={plan?.yearly_price_cents} />
                    <Choice
                      name="group_id"
                      label="关联用户组"
                      items={names}
                      initial={plan?.group_id}
                    />
                  </>
                ) : (
                  <>
                    <Price name="price" label="售价" initial={pack?.price_cents} />
                    <Input
                      type="number"
                      name="days"
                      label="有效天数（0 为永久）"
                      min={0}
                      max={36500}
                      required
                      defaultValue={pack?.duration_days ?? 0}
                    />
                  </>
                )}
                <Check name="enabled" label="启用" initial={item?.enabled ?? true} />
                {plans && (
                  <Area
                    label="套餐权益（每行一项）"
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
  const { refreshBootstrap, refreshUser } = useApp();
  function done() {
    source.reload();
    void refreshBootstrap();
    void refreshUser();
  }
  return (
    <div className="adm-panel">
      <div className="adm-tools">
        <SearchBox label="订单号或商品名" filters={filters} />
        <Select filters={filters} label="全部状态" name="status" items={orderLabels} />
        <Reload reload={source.reload} />
      </div>
      <Results filters={filters} source={source}>
        {(page) => (
          <Table head={['订单号 / 用户', '商品', '金额', '状态', '创建时间', '操作']}>
            {page.items.map((o) => (
              <tr key={o.id}>
                <td>
                  {o.order_no}
                  <small>{o.user_id}</small>
                </td>
                <td>
                  {o.product_name}
                  <small>{cycleLabels[o.cycle]}</small>
                </td>
                <td>{money(o.amount_cents)}</td>
                <td>
                  <Badge
                    tone={
                      o.status === 'paid' ? 'success' : o.status === 'pending' ? 'warn' : 'info'
                    }
                  >
                    {orderLabels[o.status] ?? o.status}
                  </Badge>
                </td>
                <td>{when(o.created_at)}</td>
                <td>
                  <div className="adm-row">
                    {o.status === 'pending' ? (
                      <>
                        <Action
                          label="确认到账"
                          confirm={
                            '确认「' +
                            o.product_name +
                            '」已收到 ' +
                            money(o.amount_cents) +
                            ' 并发放权益？'
                          }
                          action={() => b.updateOrder(o.id, 'paid', 'manual')}
                          done={done}
                          message="订单已到账"
                        />
                        <Action
                          label="取消订单"
                          confirm={'取消订单 ' + o.order_no + '？'}
                          action={() => b.updateOrder(o.id, 'canceled')}
                          done={done}
                          message="订单已取消"
                        />
                      </>
                    ) : o.status === 'paid' ? (
                      <Action
                        label="退款"
                        confirm={
                          '退回 ' + money(o.amount_cents) + ' 并撤回本单的配额与用户组权益？'
                        }
                        action={() => b.updateOrder(o.id, 'refunded')}
                        done={done}
                        message="已退款并更新权益"
                      />
                    ) : (
                      '—'
                    )}
                  </div>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Results>
    </div>
  );
}
const types = { plan: '会员套餐', pack: '扩容包', quota: '自定义容量' };
const loadCodes = () => Promise.all([b.codes(), b.plans.list(), b.packs.list()]);
function Codes() {
  const source = useResource(loadCodes);
  const [open, show] = useState(false);
  const [type, choose] = useState<RedeemCode['type']>('plan');
  const [result, set] = useState('');
  return (
    <>
      {result && (
        <Modal title={'已生成 ' + result.split('\n').length + ' 个兑换码'} close={() => set('')}>
          <textarea
            readOnly
            className="w-full font-mono"
            rows={10}
            value={result}
            aria-label="生成的兑换码"
          />
          <footer>
            <CopyButton label="复制全部" text={result} />
          </footer>
        </Modal>
      )}
      <Resource source={source}>
        {([rows, plans, packs]) => {
          const targets = type === 'plan' ? plans : packs;
          const names = Object.fromEntries([...plans, ...packs].map((p) => [p.id, p.name]));
          return (
            <>
              <div className="adm-row justify-end">
                <button className="adm-primary" onClick={() => show(true)}>
                  <Ticket size={18} />
                  批量生成
                </button>
              </div>
              <div className="adm-panel">
                {rows.length ? (
                  <Table
                    head={['兑换码', '兑换内容', '权益天数', '已用 / 上限', '兑换截止时间', '操作']}
                  >
                    {rows.map((r) => (
                      <tr key={r.id}>
                        <td>
                          <code>{r.code}</code>
                          <CopyButton text={r.code} />
                        </td>
                        <td>
                          {r.type === 'quota'
                            ? bytes(r.quota_bytes)
                            : names[r.target_id] || r.target_id}
                        </td>
                        <td>{r.duration_days || (r.type === 'pack' ? '按商品期限' : '永久')}</td>
                        <td>
                          {r.used_count} / {r.max_uses}
                        </td>
                        <td>{r.expires_at ? when(r.expires_at) : '长期有效'}</td>
                        <td>
                          <Action
                            label="删除"
                            confirm="删除后此兑换码立即失效，已兑换的权益保留。"
                            action={() => b.deleteCode(r.id)}
                            done={source.reload}
                            message="兑换码已删除"
                          />
                        </td>
                      </tr>
                    ))}
                  </Table>
                ) : (
                  <Empty label="暂无兑换码" />
                )}
              </div>
              {open && (
                <Editor
                  title="批量生成兑换码"
                  close={() => show(false)}
                  done={source.reload}
                  submit="生成兑换码"
                  message=""
                  save={async (d) => {
                    const target_id = value(d, 'target_id');
                    if (type !== 'quota' && !target_id) throw Error('请选择已启用的商品');
                    const codes = await b.generate({
                      type,
                      ...(type === 'quota'
                        ? { quota_bytes: value(d, 'quota_bytes') }
                        : { target_id }),
                      count: Number(d.get('count')),
                      duration_days: Number(d.get('days')),
                      max_uses: Number(d.get('uses')),
                      expires_at: expiry(d),
                    });
                    set(codes.map((c) => c.code).join('\n'));
                  }}
                >
                  <Field label="兑换类型" name="type">
                    <Picker
                      label="兑换类型"
                      options={types}
                      value={type}
                      onChange={(v) => choose(v as RedeemCode['type'])}
                    />
                  </Field>
                  {type === 'quota' ? (
                    <Size label="容量" name="quota_bytes" />
                  ) : (
                    <Choice
                      key={type}
                      label="商品"
                      name="target_id"
                      items={Object.fromEntries(
                        targets.filter((p) => p.enabled).map((p) => [p.id, p.name]),
                      )}
                    />
                  )}
                  <Input
                    name="count"
                    type="number"
                    label="生成数量"
                    min={1}
                    max={500}
                    required
                    defaultValue={1}
                  />
                  <Input
                    name="uses"
                    type="number"
                    label="每个码可用次数"
                    min={1}
                    required
                    defaultValue={1}
                  />
                  <Input
                    name="days"
                    type="number"
                    label={type === 'pack' ? '权益天数（0 沿用商品期限）' : '权益天数（0 为永久）'}
                    min={0}
                    max={36500}
                    required
                    defaultValue={0}
                  />
                  <Input name="expires_at" type="datetime-local" label="兑换截止时间（可选）" />
                </Editor>
              )}
            </>
          );
        }}
      </Resource>
    </>
  );
}
