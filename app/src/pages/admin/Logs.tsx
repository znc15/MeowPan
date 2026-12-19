import { Fragment, useState } from 'react';
import { ChevronDown } from 'lucide-react';
import Pagination from '../../components/ui/Pagination';
import {
  apiUrl,
  query,
  requestData,
  requestRaw,
  type AdminPage,
  type AdminQuery,
  type AuditEventDTO,
  type PagedEnvelope,
} from '../../lib/api';
import { admin, useQuery, useAction, useResource, when, type Query } from './data';
import {
  Action,
  Badge,
  Empty,
  ErrorBar,
  Reload,
  Resource,
  Results,
  SearchBox,
  Select,
  Table,
} from './ui';
import { Editor, Input } from './forms';
import { Metrics } from './Overview';

export default function Logs() {
  const [archived, showArchived] = useState(false);
  const [creating, create] = useState(false);
  const filters = useQuery({ since: '1h' });
  const metrics = useResource(admin.getMetrics);
  const source = useResource(admin.listAuditLogs, filters.params);
  return (
    <>
      <div className="adm-actions">
        <button className="adm-secondary" onClick={() => showArchived(!archived)}>
          {archived ? '返回审计日志' : '查看归档'}
        </button>
        <button className="adm-primary" onClick={() => create(true)}>
          归档日志
        </button>
        <Reload
          reload={() => {
            metrics.reload();
            source.reload();
          }}
        />
      </div>
      {creating && (
        <Editor
          title="归档审计日志"
          close={() => create(false)}
          submit="归档"
          done={() => {
            source.reload();
            showArchived(true);
          }}
          message="日志已归档"
          save={(d) =>
            requestData(archives, { method: 'POST', body: { before_date: d.get('before_date') } })
          }
        >
          <Input
            label="归档此日期之前的日志（UTC）"
            name="before_date"
            type="date"
            required
            max={new Date().toISOString().slice(0, 10)}
          />
        </Editor>
      )}
      {archived ? (
        <ArchiveList key={source.data?.request_id} />
      ) : (
        <>
          <Resource source={metrics}>{(m) => <Metrics metrics={m} />}</Resource>
          <div className="adm-panel">
            <div className="adm-tools">
              <Select
                filters={filters}
                name="since"
                label="时间范围"
                required
                items={{
                  '1h': '近 1 小时',
                  '6h': '近 6 小时',
                  '24h': '近 24 小时',
                  '168h': '近 7 天',
                }}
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
      )}
    </>
  );
}
const archives = '/api/v1/admin/audit-archives';
type Archive = {
  id: string;
  before_date: string;
  created_at: string;
  created_by: string;
  event_count: number;
};
const list = (params: AdminQuery) => requestData<AdminPage<Archive>>(archives + query(params));
function ArchiveList() {
  const filters = useQuery();
  const source = useResource(list, filters.params);
  return (
    <div className="adm-panel">
      <Results source={source} filters={filters}>
        {({ items }) => (
          <Table head={['归档时间', '截止日期（UTC，不含）', '日志条数', '归档人', '操作']}>
            {items.map((row) => (
              <tr key={row.id}>
                <td>{when(row.created_at)}</td>
                <td>{row.before_date}</td>
                <td>{row.event_count}</td>
                <td>{row.created_by}</td>
                <td>
                  <div className="flex gap-3">
                    <a className="adm-link" href={apiUrl(archives + '/' + row.id)} download>
                      下载
                    </a>
                    <Action
                      label="删除归档"
                      confirm={
                        '永久删除 ' +
                        when(row.created_at) +
                        ' 归档的 ' +
                        row.event_count +
                        ' 条日志？此操作无法撤销。'
                      }
                      action={() => requestRaw<void>(archives + '/' + row.id, { method: 'DELETE' })}
                      done={() => {
                        filters.reset();
                        source.reload();
                      }}
                      message="归档已删除"
                    />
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
function Events({
  first,
  params,
  reload,
}: {
  first: PagedEnvelope<AuditEventDTO>;
  params: Query;
  reload: () => void;
}) {
  const [pages, setPages] = useState([first.data]);
  const [page, setPage] = useState(1);
  const [cursor, setCursor] = useState(first.page.has_more ? first.page.next_cursor : null);
  const [detail, setDetail] = useState('');
  const { run, busy, error } = useAction();
  function changePage(n: number) {
    setDetail('');
    if (n <= pages.length) {
      setPage(n);
      return;
    }
    void run(async () => {
      // Older offset cursors can repeat items when the audit log grows.
      const seen = new Set(pages.flat().map((event) => event.id));
      let next = cursor;
      while (next) {
        const res = await admin.listAuditLogs({ ...params, cursor: next });
        next = res.page.has_more ? res.page.next_cursor : null;
        const rows = res.data.filter((event) => !seen.has(event.id));
        if (rows.length) {
          setPages([...pages, rows]);
          setPage(n);
          break;
        }
      }
      setCursor(next);
    }, '');
  }
  const items = pages[page - 1];
  if (!items.length) return <Empty />;
  return (
    <>
      <Table
        page={page}
        head={['时间', '级别', '服务 / 后端', '操作', '耗时', 'Request ID', '详情']}
      >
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
      {page === pages.length && <ErrorBar message={error} retry={reload} />}
      <Pagination
        page={page}
        pages={pages.length + (cursor ? 1 : 0)}
        onChange={changePage}
        disabled={busy}
      />
    </>
  );
}
