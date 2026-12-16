import { Fragment, useState } from 'react';
import { ChevronDown } from 'lucide-react';
import { type AuditEventDTO, type PagedEnvelope } from '../../lib/api';
import { admin, useQuery, useAction, useResource, when, type Query } from './data';
import { Badge, Empty, ErrorBar, Reload, Resource, SearchBox, Select, Table } from './ui';
import { Metrics } from './Overview';

export default function Logs() {
  const filters = useQuery({ since: '1h' });
  const metrics = useResource(admin.getMetrics);
  const source = useResource(admin.listAuditLogs, filters.params);
  return (
    <>
      <div className="adm-actions">
        <Reload
          reload={() => {
            metrics.reload();
            source.reload();
          }}
        />
      </div>
      <Resource source={metrics}>{(m) => <Metrics metrics={m} />}</Resource>
      <div className="adm-panel">
        <div className="adm-tools">
          <Select
            filters={filters}
            name="since"
            label="时间范围"
            required
            items={{ '1h': '近 1 小时', '6h': '近 6 小时', '24h': '近 24 小时', '168h': '近 7 天' }}
          />
          <SearchBox filters={filters} name="service" label="服务" />
          <SearchBox filters={filters} name="storage_backend" label="存储后端" />
          <Select
            filters={filters}
            name="level"
            label="全部级别"
            items={{ info: '信息', warn: '警告', error: '错误' }}
          />
          <SearchBox filters={filters} name="request_id" label="Request ID" />
          <button className="adm-link" onClick={filters.reset}>
            重置
          </button>
        </div>
        <Resource source={source}>
          {(first) => (
            <Events
              key={first.request_id}
              first={first}
              params={filters.params}
              reload={source.reload}
            />
          )}
        </Resource>
      </div>
    </>
  );
}
function Events({
  first,
  params,
  reload,
}: {
  first: PagedEnvelope<AuditEventDTO>;
  params: Query;
  reload: () => void;
}) {
  const [items, setItems] = useState(first.data);
  const [page, setPage] = useState(first.page);
  const [detail, setDetail] = useState('');
  const { run, busy, error } = useAction();
  const more = () =>
    void run(async () => {
      const res = await admin.listAuditLogs({ ...params, cursor: page.next_cursor ?? undefined });
      // Each audit read writes an event, so consecutive cursor pages may overlap.
      setItems((old) => {
        const seen = new Set(old.map((event) => event.id));
        return [...old, ...res.data.filter((event) => !seen.has(event.id))];
      });
      setPage(res.page);
    }, '');
  if (!items.length) return <Empty />;
  return (
    <>
      <Table head={['时间', '级别', '服务 / 后端', '操作', '耗时', 'Request ID', '详情']}>
        {items.map((e) => (
          <Fragment key={e.id}>
            <tr>
              <td>{when(e.occurred_at)}</td>
              <td>
                <Badge tone={e.level === 'error' ? 'error' : e.level === 'warn' ? 'warn' : 'info'}>
                  {e.level}
                </Badge>
              </td>
              <td>
                {e.service}
                <small>{e.storage_backend}</small>
              </td>
              <td>
                {e.action}
                <small>{e.error_code}</small>
              </td>
              <td>{e.duration_ms == null ? '暂无数据' : e.duration_ms + ' ms'}</td>
              <td>{e.request_id || '—'}</td>
              <td>
                <button
                  className="adm-icon"
                  aria-label="日志详情"
                  aria-expanded={detail === e.id}
                  onClick={() => setDetail(detail === e.id ? '' : e.id)}
                >
                  <ChevronDown size={18} />
                </button>
              </td>
            </tr>
            {detail === e.id && (
              <tr>
                <td colSpan={7}>
                  <dl className="adm-detail">
                    <dt>操作人</dt>
                    <dd>
                      {e.actor_id || '—'} / {e.actor_role || '—'}
                    </dd>
                    <dt>目标</dt>
                    <dd>
                      {e.target_type || '—'} / {e.target_id || '—'}
                    </dd>
                    <dt>Trace ID</dt>
                    <dd>{e.trace_id || '—'}</dd>
                    <dt>事件详情</dt>
                    <dd>
                      <pre>{JSON.stringify(e.details ?? {}, null, 2)}</pre>
                    </dd>
                  </dl>
                </td>
              </tr>
            )}
          </Fragment>
        ))}
      </Table>
      <ErrorBar message={error} retry={reload} />
      {page.has_more && (
        <div className="adm-tools justify-center">
          <button className="adm-secondary" onClick={more} disabled={busy}>
            {busy ? '加载中…' : '加载更多'}
          </button>
        </div>
      )}
    </>
  );
}
