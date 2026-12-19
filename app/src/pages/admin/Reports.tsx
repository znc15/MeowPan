import { useState } from 'react';
import { query, requestData, type AdminPage, type AdminQuery } from '../../lib/api';
import { reasons, statuses, targets } from '../../lib/reports';
import { useQuery, useResource, when, value } from './data';
import { Modal, Badge, Reload, Results, SearchBox, Select, Table } from './ui';
import { Editor } from './forms';
import Picker from '../../components/ui/Select';

interface Report {
  id: string;
  target: string;
  share_id: string;
  owner_id: string;
  owner_name: string;
  file_name: string;
  reason: string;
  description: string;
  status: string;
  resolution: string;
  reviewer_id: string;
  created_at: string;
  reviewed_at?: string;
}
const decisions = { resolved: '已处理', dismissed: '驳回举报', revoked: '撤销分享并结案' };
const base = '/api/v1/admin/reports';
const load = (params: AdminQuery) => requestData<AdminPage<Report>>(base + query(params));

export default function Reports() {
  const filters = useQuery();
  const source = useResource(load, filters.params);
  const [current, select] = useState<Report>();
  const [status, change] = useState('resolved');
  return (
    <div className="adm-panel">
      <div className="adm-tools">
        <SearchBox filters={filters} label="搜索单号、文件或分享者" />
        <Select filters={filters} name="status" label="全部状态" items={statuses} />
        <Select filters={filters} name="target" label="全部对象" items={targets} />
        <Reload reload={source.reload} />
      </div>
      <Results filters={filters} source={source}>
        {({ items }) => (
          <Table head={['提交时间', '举报对象', '文件 / 分享者', '原因', '状态', '操作']}>
            {items.map((item) => (
              <tr key={item.id}>
                <td>{when(item.created_at)}</td>
                <td>{targets[item.target]}</td>
                <td>
                  <strong>{item.file_name || '文件已移除'}</strong>
                  <small>{item.owner_name || item.owner_id}</small>
                </td>
                <td>{reasons[item.reason]}</td>
                <td>
                  <Badge tone={item.status === 'pending' ? 'warn' : 'info'}>
                    {statuses[item.status]}
                  </Badge>
                </td>
                <td>
                  <button
                    className="adm-link"
                    onClick={() => {
                      change('resolved');
                      select(item);
                    }}
                  >
                    {item.status === 'pending' ? '处理' : '查看'}
                  </button>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Results>
      {current && (
        <Review
          item={current}
          status={status}
          change={change}
          close={() => select(undefined)}
          reload={source.reload}
        />
      )}
    </div>
  );
}
function Review({
  item,
  status,
  change,
  close,
  reload,
}: {
  item: Report;
  status: string;
  change: (value: string) => void;
  close: () => void;
  reload: () => void;
}) {
  const details = (
    <dl className="adm-detail wide">
      <dt>举报单号</dt>
      <dd>{item.id}</dd>
      <dt>分享编号</dt>
      <dd>{item.share_id}</dd>
      <dt>分享者</dt>
      <dd>
        {item.owner_name} / {item.owner_id}
      </dd>
      <dt>{targets[item.target]}举报</dt>
      <dd>
        {reasons[item.reason]} / {item.file_name || '文件已移除'}
      </dd>
      <dt>情况说明</dt>
      <dd className="whitespace-pre-wrap break-words">{item.description}</dd>
      {item.reviewed_at && (
        <>
          <dt>处理时间</dt>
          <dd>{when(item.reviewed_at)}</dd>
          <dt>处理人</dt>
          <dd>{item.reviewer_id}</dd>
          <dt>{statuses[item.status]}</dt>
          <dd className="whitespace-pre-wrap break-words">{item.resolution}</dd>
        </>
      )}
    </dl>
  );
  if (item.status !== 'pending')
    return (
      <Modal title="举报详情" close={close}>
        {details}
      </Modal>
    );
  return (
    <Editor
      title="处理举报"
      close={close}
      submit={status === 'revoked' ? '确认撤销分享并结案' : '提交处理结果'}
      danger={status === 'revoked'}
      done={reload}
      message="举报已处理"
      save={(data) =>
        requestData(base + '/' + item.id, {
          method: 'PATCH',
          body: { status, resolution: value(data, 'resolution') },
        })
      }
    >
      {details}
      <label className="adm-field wide">
        处理结果
        <Picker label="处理结果" value={status} onChange={change} options={decisions} />
      </label>
      <label className="adm-field wide">
        处理意见
        <textarea required rows={3} maxLength={1000} name="resolution" />
      </label>
    </Editor>
  );
}
