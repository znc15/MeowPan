import { useState } from 'react';
import { ArrowRight, Search } from 'lucide-react';
import { ApiError, type AdminPolicy, type AdminQuery } from '../../lib/api';
import { useApp } from '../../lib/store';
import { policyApi, statusLabels, usePolicyBatch } from '../../features/policyApi';
import Select from '../../components/ui/Select';
import Pagination from '../../components/ui/Pagination';
import { bytes, when, value, useResource, useAction, useQuery } from './data';
import { Input, Field, Choice } from './forms';
import { ErrorBar, Resource, Table, Badge, Modal, OwnerPicker, PagedTable } from './ui';
import { policyLabel } from './storageLabels';
import { isNonChineseLocale } from '../../lib/appearance';

const englishStatus: typeof statusLabels = {
  preview: 'Awaiting confirmation',
  queued: 'Queued',
  running: 'Running',
  failed: 'Failed',
  succeeded: 'Completed',
  canceled: 'Canceled',
  paused: 'Paused',
  pending: 'Pending',
  conflict: 'Skipped',
  done: 'Done',
};

const itemMessages: Record<string, string> = {
  文件已锁定: 'File locked',
  文件名无效: 'Invalid file name',
  已有同名项目: 'Name already in use',
  '子目录无效、重名或已锁定': 'Invalid, conflicting or locked subfolder',
  用户配额不足: 'Insufficient user quota',
  超过单文件大小上限: 'File too large',
  存储策略可用容量不足: 'Not enough space at the destination',
  存储策略不接受该文件类型: 'File type not allowed at the destination',
  '源文件已变化，请重新扫描': 'Source file changed. Scan again.',
  源文件不可用: 'Source file unavailable',
  读取存储对象失败: 'Could not read the object',
  存储对象大小已变化: 'Object size changed',
  目标对象回读校验失败: 'Destination verification failed',
  目标存储写入失败: 'Could not write to the destination',
  复制内容与原版本不符: 'The copy differs from the original version',
  '处理失败，请检查文件与目标存储': 'Check the file and destination storage.',
};

const previewMessages: Record<string, string> = {
  没有符合条件的文件: 'No matching files found.',
  导入子目录不可用: 'The source subfolder is unavailable.',
  挂载目录不可用: 'The mounted directory is unavailable.',
  请选择允许导入的挂载目录: 'Check the mount and enter a relative subfolder path.',
  请填写操作理由: 'Enter a reason.',
};

async function loadBatches(params: AdminQuery) {
  try {
    return await policyApi.list(params);
  } catch (e) {
    if (
      e instanceof ApiError &&
      e.code === 'PERMISSION_DENIED' &&
      e.message === '请在用户组中启用存储迁移权限'
    )
      return null;
    throw e;
  }
}

export default function PolicyBatches({
  policies,
  close,
}: {
  policies: AdminPolicy[];
  close: () => void;
}) {
  const filters = useQuery({ page: '1' });
  const source = useResource(loadBatches, filters.params);
  const action = useAction();
  const { state, goAdmin } = useApp();
  const { locale } = state;
  const en = isNonChineseLocale(locale);
  const status = en ? englishStatus : statusLabels;
  const kinds = { move: en ? 'Migration' : '迁移', import: en ? 'Import' : '导入' };
  const destination = en ? 'Destination storage' : '目标存储';
  const origin = en ? 'Source storage' : '源存储';
  const [kind, setKind] = useState<'move' | 'import'>('move');
  const [from, setFrom] = useState('');
  const [picking, setPicking] = useState(false);
  const [owner, setOwner] = useState({ id: '', label: '' });
  const [scan, setScan] = useState<Record<string, unknown>>();
  const { batch, show, pending, error } = usePolicyBatch();
  const names = Object.fromEntries(policies.map((p) => [p.id, policyLabel(p.id, p.label, en)]));
  const sources = Object.fromEntries(
    policies.filter((p) => p.enabled).map((p) => [p.id, names[p.id]]),
  );
  const targets = Object.fromEntries(
    Object.entries(sources).filter(([id]) => kind === 'import' || id !== from),
  );
  const hasTarget = Object.keys(targets).length > 0;
  const ready = batch?.items.filter((i) => i.status === 'pending' || i.status === 'failed') ?? [];
  const totals = ready.reduce((sum, i) => sum + BigInt(i.size_bytes), 0n);
  const completed = batch?.items.filter((i) => i.status === 'done').length;
  const skipped = batch?.items.filter((i) => i.status === 'conflict').length;
  const execute = pending
    ? en
      ? 'Processing'
      : '处理中'
    : batch?.status === 'preview'
      ? en
        ? 'Run'
        : '确认执行'
      : en
        ? 'Resume'
        : '继续执行';
  function preview(body: Record<string, unknown>) {
    void action.run(async () => {
      try {
        show(await policyApi.preview(body));
        setScan(body);
      } catch (e) {
        if (en && e instanceof ApiError && previewMessages[e.message])
          throw new Error(previewMessages[e.message], { cause: e });
        throw e;
      }
    }, '');
  }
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
        <h2>
          {batch ? (en ? 'Batch details' : '批次清单') : en ? 'Migrate & import' : '迁移与导入'}
        </h2>
        <button className="adm-link" onClick={batch ? back : close} disabled={action.busy}>
          {batch ? (en ? 'Back to batches' : '返回批次') : en ? 'Back to storage' : '返回存储'}
        </button>
      </div>
      <Resource source={source} keepPrevious>
        {(data) => {
          if (!data)
            return (
              <div className="adm-row">
                <span>
                  {en
                    ? 'Enable Storage migration for your user group.'
                    : '请在用户组中启用存储迁移权限'}
                </span>
                <button className="adm-link" onClick={() => goAdmin('/admin/groups')}>
                  {en ? 'Group policies' : '用户组策略'}
                </button>
                <button className="adm-link" onClick={source.reload}>
                  {en ? 'Refresh' : '刷新'}
                </button>
              </div>
            );
          const { roots, batches, page = 1, pages = 1, total } = data;
          return batch ? (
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
                  {status[batch.status]}
                </Badge>
                <strong>{kinds[batch.kind]}</strong>
                <ArrowRight size={16} />
                {names[batch.target_id] || batch.target_id}
                <small>
                  {when(batch.created_at, locale)} / {batch.reason}
                </small>
                <button className="adm-link" disabled={action.busy} onClick={() => open(batch.id)}>
                  {en ? 'Refresh' : '刷新'}
                </button>
              </div>
              <div className="adm-actions">
                <span className="mr-auto">
                  {en
                    ? `Completed ${completed} / ${batch.items.length}, skipped ${skipped}`
                    : `完成 ${completed} / ${batch.items.length}，跳过 ${skipped} 项`}
                </span>
                {scan && batch.items.length === 500 && !pending && !ready.length && (
                  <button
                    className="adm-secondary"
                    disabled={action.busy}
                    onClick={() => preview({ ...scan, after_batch_id: batch.id })}
                  >
                    {en ? 'Preview next batch' : '预览下一批'}
                  </button>
                )}
                {!!ready.length && (
                  <button
                    className="adm-primary"
                    disabled={pending || action.busy}
                    onClick={() =>
                      void action.run(
                        async () => show(await policyApi.run(batch.id)),
                        en ? 'Batch queued' : '批次已加入队列',
                      )
                    }
                  >
                    {execute} {ready.length} {en ? (ready.length === 1 ? 'item' : 'items') : '项'} /{' '}
                    {bytes(String(totals), locale)}
                  </button>
                )}
              </div>
              <PagedTable
                key={batch.id}
                items={batch.items}
                head={en ? ['File', 'Version', 'Size', 'Status'] : ['文件', '版本', '大小', '状态']}
              >
                {(it) => (
                  <tr key={it.position}>
                    <td className="break-all">{it.name}</td>
                    <td>{it.version_no || '—'}</td>
                    <td>{bytes(it.size_bytes, locale)}</td>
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
                        {status[it.status]}
                      </Badge>
                      {it.message && (
                        <small>{en ? (itemMessages[it.message] ?? it.message) : it.message}</small>
                      )}
                    </td>
                  </tr>
                )}
              </PagedTable>
            </>
          ) : (
            <>
              <div className="adm-row">
                {(['move', 'import'] as const).map((k) => (
                  <button
                    key={k}
                    type="button"
                    className={kind === k ? 'adm-primary' : 'adm-secondary'}
                    aria-pressed={kind === k}
                    onClick={() => setKind(k)}
                  >
                    {k === 'move'
                      ? en
                        ? 'Migrate files'
                        : '跨存储迁移'
                      : en
                        ? 'Import from mount'
                        : '挂载目录导入'}
                  </button>
                ))}
              </div>
              {kind === 'import' && !roots.length ? (
                <p className="md-text-variant py-3">
                  {en
                    ? 'No mounted directories configured for import.'
                    : '尚未配置可导入的挂载目录'}
                </p>
              ) : (
                <>
                  {picking && (
                    <Modal
                      title={en ? 'Choose file owner' : '选择文件所有者'}
                      close={() => setPicking(false)}
                    >
                      <OwnerPicker
                        self={state.user}
                        pick={(id, label) => {
                          setOwner({ id, label });
                          setPicking(false);
                        }}
                      />
                    </Modal>
                  )}
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      const data = new FormData(e.currentTarget);
                      const body = {
                        kind,
                        owner_id: owner.id,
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
                      preview(body);
                    }}
                  >
                    <fieldset className="adm-form" disabled={action.busy}>
                      <Field label={en ? 'File owner' : '文件所有者'} name="owner_id" wide>
                        <button
                          type="button"
                          className="adm-secondary justify-self-start"
                          onClick={() => setPicking(true)}
                        >
                          <Search size={16} />
                          {owner.label || (en ? 'Me / ' : '本人 / ') + state.user.email}
                        </button>
                      </Field>
                      {kind === 'move' ? (
                        <Field label={origin} name="source_policy_id">
                          <Select
                            label={origin}
                            options={{
                              '': en ? 'Choose source storage' : '选择源存储',
                              ...sources,
                            }}
                            value={from}
                            onChange={setFrom}
                          />
                        </Field>
                      ) : (
                        <>
                          <Choice
                            label={en ? 'Mounted directory' : '挂载目录'}
                            name="root_name"
                            items={Object.fromEntries(roots.map((r) => [r, r]))}
                          />
                          <Input
                            label={en ? 'Source subfolder' : '源子目录'}
                            name="source_path"
                            placeholder={en ? 'All folders' : '全部目录'}
                          />
                          <Input
                            label={en ? 'Destination folder ID' : '目标文件夹 ID'}
                            name="parent_id"
                            placeholder={en ? 'Root folder' : '根目录'}
                          />
                        </>
                      )}
                      {hasTarget ? (
                        <Choice
                          key={kind + from}
                          label={destination}
                          name="target_id"
                          items={targets}
                        />
                      ) : (
                        <Field name="target_id" label={destination}>
                          <span role="status">
                            {en
                              ? 'Enable another storage policy to migrate files.'
                              : '请先启用其他存储策略'}
                          </span>
                        </Field>
                      )}
                      <Input
                        label={en ? 'Reason' : '操作理由'}
                        name="reason"
                        maxLength={500}
                        required
                        wide
                      />
                    </fieldset>
                    <footer>
                      <button
                        className="adm-primary"
                        type="submit"
                        disabled={action.busy || (kind === 'move' && !from) || !hasTarget}
                      >
                        {en ? 'Preview batch' : '预览清单'}
                      </button>
                    </footer>
                  </form>
                </>
              )}
              {!!batches.length && (
                <>
                  <h3 className="mp-hairline-t pt-4">{en ? 'Batch history' : '批次记录'}</h3>
                  <Table
                    page={page}
                    head={
                      en
                        ? ['Created', 'Task', destination, 'Status', 'Actions']
                        : ['创建时间', '任务', '目标存储', '状态', '操作']
                    }
                  >
                    {batches.map((b) => (
                      <tr key={b.id}>
                        <td>{when(b.created_at, locale)}</td>
                        <td>
                          {kinds[b.kind]}
                          <small>{b.reason}</small>
                        </td>
                        <td>{names[b.target_id] || b.target_id}</td>
                        <td>{status[b.status]}</td>
                        <td>
                          <button
                            className="adm-link"
                            onClick={() => open(b.id)}
                            disabled={action.busy}
                          >
                            {en ? 'View details' : '查看清单'}
                          </button>
                        </td>
                      </tr>
                    ))}
                  </Table>
                  <Pagination
                    page={page}
                    pages={pages}
                    total={total}
                    onChange={(n) => filters.change('page', String(n))}
                  />
                </>
              )}
            </>
          );
        }}
      </Resource>
      <ErrorBar
        message={
          action.error ||
          (batch && error
            ? en
              ? 'Could not update batch progress. Refresh to try again.'
              : error
            : '')
        }
      />
    </section>
  );
}
