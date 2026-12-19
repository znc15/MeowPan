import { useState } from 'react';
import { ArrowRight, Search } from 'lucide-react';
import type { AdminPolicy, AdminUser } from '../../lib/api';
import { useApp } from '../../lib/store';
import { policyApi, statusLabels, usePolicyBatch } from '../../features/policyApi';
import Select from '../../components/ui/Select';
import { admin, bytes, when, value, useResource, useAction } from './data';
import { Input, Field, Choice } from './forms';
import { ErrorBar, Resource, Table, Badge } from './ui';

export default function PolicyBatches({
  policies,
  close,
}: {
  policies: AdminPolicy[];
  close: () => void;
}) {
  const source = useResource(policyApi.list);
  const action = useAction();
  const { state } = useApp();
  const [kind, setKind] = useState<'move' | 'import'>('move');
  const [from, setFrom] = useState('');
  const [users, setUsers] = useState<AdminUser[]>();
  const [owner, setOwner] = useState('');
  const [scan, setScan] = useState<Record<string, unknown>>();
  const { batch, show, pending, error } = usePolicyBatch();
  const names = Object.fromEntries(policies.filter((p) => p.enabled).map((p) => [p.id, p.label]));
  const targets = Object.fromEntries(
    Object.entries(names).filter(([id]) => kind === 'import' || id !== from),
  );
  const ready = batch?.items.filter((i) => i.status === 'pending' || i.status === 'failed') ?? [];
  const totals = ready.reduce((sum, i) => sum + BigInt(i.size_bytes), 0n);
  const open = (id: string) =>
    void action.run(async () => {
      if (id !== batch?.id) setScan(undefined);
      show(await policyApi.load(id));
    }, '');
  const back = () => {
    show(undefined);
    source.reload();
  };
  return (
    <section className="adm-panel adm-box">
      <div className="mp-split">
        <h2>{batch ? '批次清单' : '迁移与导入'}</h2>
        <button className="adm-link" onClick={batch ? back : close} disabled={action.busy}>
          {batch ? '返回批次' : '返回存储'}
        </button>
      </div>
      <Resource source={source}>
        {({ roots, batches }) =>
          batch ? (
            <>
              <div className="adm-row">
                <Badge
                  tone={
                    batch.status === 'failed'
                      ? 'error'
                      : batch.status === 'succeeded'
                        ? 'success'
                        : 'info'
                  }
                >
                  {statusLabels[batch.status]}
                </Badge>
                <strong>{batch.kind === 'move' ? '迁移' : '导入'}</strong>
                <ArrowRight size={16} />
                {names[batch.target_id] || batch.target_id}
                <small>
                  {when(batch.created_at)} / {batch.reason}
                </small>
                <button className="adm-link" disabled={action.busy} onClick={() => open(batch.id)}>
                  刷新
                </button>
              </div>
              <div className="adm-actions">
                <span className="mr-auto">
                  完成 {batch.items.filter((i) => i.status === 'done').length} /{' '}
                  {batch.items.length}，跳过{' '}
                  {batch.items.filter((i) => i.status === 'conflict').length} 项
                </span>
                {scan && batch.items.length === 500 && !pending && !ready.length && (
                  <button
                    className="adm-secondary"
                    disabled={action.busy}
                    onClick={() =>
                      void action.run(
                        async () =>
                          show(await policyApi.preview({ ...scan, after_batch_id: batch.id })),
                        '',
                      )
                    }
                  >
                    预览下一批
                  </button>
                )}
                {!!ready.length && (
                  <button
                    className="adm-primary"
                    disabled={pending || action.busy}
                    onClick={() =>
                      void action.run(
                        async () => show(await policyApi.run(batch.id)),
                        '批次已加入队列',
                      )
                    }
                  >
                    {pending ? '处理中' : batch.status === 'preview' ? '确认执行' : '继续执行'}{' '}
                    {ready.length} 项 / {bytes(String(totals))}
                  </button>
                )}
              </div>
              <div className="max-h-[55vh] overflow-auto">
                <Table head={['文件', '版本', '大小', '状态']}>
                  {batch.items.map((it) => (
                    <tr key={it.position}>
                      <td className="break-all">{it.name}</td>
                      <td>{it.version_no || '—'}</td>
                      <td>{bytes(it.size_bytes)}</td>
                      <td>
                        <Badge
                          tone={
                            it.status === 'failed'
                              ? 'error'
                              : it.status === 'conflict'
                                ? 'warn'
                                : it.status === 'done'
                                  ? 'success'
                                  : 'info'
                          }
                        >
                          {statusLabels[it.status]}
                        </Badge>
                        {it.message && <small>{it.message}</small>}
                      </td>
                    </tr>
                  ))}
                </Table>
              </div>
            </>
          ) : (
            <>
              <div className="adm-row">
                {(['move', 'import'] as const).map((k) => (
                  <button
                    key={k}
                    type="button"
                    className={kind === k ? 'adm-primary' : 'adm-secondary'}
                    onClick={() => setKind(k)}
                  >
                    {k === 'move' ? '跨存储迁移' : '挂载目录导入'}
                  </button>
                ))}
              </div>
              {kind === 'import' && !roots.length ? (
                <p className="md-text-variant py-3">尚未配置可导入的挂载目录</p>
              ) : (
                <>
                  <form
                    className="adm-row"
                    onSubmit={(e) => {
                      e.preventDefault();
                      const q = value(new FormData(e.currentTarget), 'q');
                      void action.run(async () => {
                        const results = await admin.listUsers({ q, status: 'active', limit: 50 });
                        setUsers(results.items);
                        setOwner('');
                      }, '');
                    }}
                  >
                    <Input name="q" label="查找文件所有者" type="search" placeholder="姓名或邮箱" />
                    <button type="submit" className="adm-secondary self-end" disabled={action.busy}>
                      <Search size={16} />
                      查找
                    </button>
                    {users && !users.length && <span>未找到用户</span>}
                  </form>
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      const data = new FormData(e.currentTarget);
                      const body = {
                        kind,
                        owner_id: owner,
                        target_id: value(data, 'target_id'),
                        reason: value(data, 'reason'),
                        ...(kind === 'move'
                          ? { source_policy_id: from }
                          : {
                              root_name: value(data, 'root_name'),
                              source_path: value(data, 'source_path'),
                              parent_id: value(data, 'parent_id'),
                            }),
                      };
                      void action.run(async () => {
                        const preview = await policyApi.preview(body);
                        setScan(body);
                        show(preview);
                      }, '');
                    }}
                  >
                    <fieldset className="adm-form" disabled={action.busy}>
                      <Field label="文件所有者" name="owner_id" wide>
                        <Select
                          label="文件所有者"
                          value={owner}
                          onChange={setOwner}
                          options={{
                            '': '本人 / ' + state.user.email,
                            ...Object.fromEntries(
                              (users ?? [])
                                .filter((u) => u.id !== state.user.id)
                                .map((u) => [u.id, u.name + ' / ' + u.email]),
                            ),
                          }}
                        />
                      </Field>
                      {kind === 'move' ? (
                        <Field label="源存储" name="source_policy_id">
                          <Select
                            label="源存储"
                            options={{ '': '选择源存储', ...names }}
                            value={from}
                            onChange={setFrom}
                          />
                        </Field>
                      ) : (
                        <>
                          <Choice
                            label="挂载目录"
                            name="root_name"
                            items={Object.fromEntries(roots.map((r) => [r, r]))}
                          />
                          <Input label="源子目录" name="source_path" placeholder="全部目录" />
                          <Input label="目标文件夹 ID" name="parent_id" placeholder="根目录" />
                        </>
                      )}
                      <Choice key={kind + from} label="目标存储" name="target_id" items={targets} />
                      <Input label="操作理由" name="reason" maxLength={500} required wide />
                    </fieldset>
                    <footer>
                      <button
                        className="adm-primary"
                        type="submit"
                        disabled={
                          action.busy || (kind === 'move' && !from) || !Object.keys(targets).length
                        }
                      >
                        预览清单
                      </button>
                    </footer>
                  </form>
                </>
              )}
              {!!batches.length && (
                <>
                  <h3 className="mp-hairline-t pt-4">最近批次</h3>
                  <Table head={['创建时间', '任务', '目标存储', '状态', '操作']}>
                    {batches.map((b) => (
                      <tr key={b.id}>
                        <td>{when(b.created_at)}</td>
                        <td>
                          {b.kind === 'move' ? '迁移' : '导入'}
                          <small>{b.reason}</small>
                        </td>
                        <td>{names[b.target_id] || b.target_id}</td>
                        <td>{statusLabels[b.status]}</td>
                        <td>
                          <button
                            className="adm-link"
                            onClick={() => open(b.id)}
                            disabled={action.busy}
                          >
                            查看清单
                          </button>
                        </td>
                      </tr>
                    ))}
                  </Table>
                </>
              )}
            </>
          )
        }
      </Resource>
      <ErrorBar message={action.error || error} />
    </section>
  );
}
