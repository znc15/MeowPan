import { Fragment, useRef, useState } from 'react';
import { ChevronDown } from 'lucide-react';
import Pagination from '../../components/ui/Pagination';
import {
  CardGridSkeleton,
  TableSkeleton,
  type TableSkeletonColumn,
} from '../../components/ui/Skeleton';
import {
  ApiError,
  apiUrl,
  query,
  requestData,
  requestRaw,
  type AdminPage,
  type AdminQuery,
  type AuditEventDTO,
  type PagedEnvelope,
} from '../../lib/api';
import { messages } from '../../lib/i18n';
import { formatError } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import {
  admin,
  useKeepPrevious,
  useQuery,
  useResource,
  when,
  type Filters,
  type Query,
} from './data';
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
import './logs.css';
import { isNonChineseLocale } from '../../lib/appearance';

function levels(en: boolean) {
  return en
    ? { info: 'Info', warn: 'Warning', error: 'Error' }
    : { info: '信息', warn: '警告', error: '错误' };
}

export default function Logs() {
  const en = isNonChineseLocale(useApp().state.locale);
  const [archived, showArchived] = useState(false);
  const [archiveVersion, setArchiveVersion] = useState(0);
  const archiveFilters = useQuery();
  const [creating, create] = useState(false);
  const [resetKey, setResetKey] = useState(0);
  const filters = useQuery({ since: '1h' });
  const metrics = useResource(admin.getMetrics);
  const source = useResource(admin.listAuditLogs, filters.params);
  const initialMetrics = useKeepPrevious(metrics.data);
  const initialLogs = useKeepPrevious(source.data);
  const metricsSettled = initialMetrics !== undefined || Boolean(metrics.error);
  const logsSettled = initialLogs !== undefined || Boolean(source.error);
  const eventSkeletonColumns: TableSkeletonColumn[] = en
    ? [
        { label: 'Time', kind: 'text', width: '150px' },
        { label: 'Level', kind: 'badge', width: '90px' },
        { label: 'Service / Backend', kind: 'dual', width: '150px' },
        { label: 'Action', kind: 'dual' },
        { label: 'Duration', kind: 'short', width: '88px' },
        { label: 'Request ID', kind: 'text', width: '130px' },
        { label: 'Details', kind: 'actions', width: '72px', align: 'right' },
      ]
    : [
        { label: '时间', kind: 'text', width: '150px' },
        { label: '级别', kind: 'badge', width: '90px' },
        { label: '服务 / 后端', kind: 'dual', width: '150px' },
        { label: '操作', kind: 'dual' },
        { label: '耗时', kind: 'short', width: '88px' },
        { label: 'Request ID', kind: 'text', width: '130px' },
        { label: '详情', kind: 'actions', width: '72px', align: 'right' },
      ];
  if (!archived && metricsSettled && logsSettled && !initialMetrics && !initialLogs) {
    return (
      <ErrorBar
        message={source.error || metrics.error}
        retry={() => {
          metrics.reload();
          source.reload();
        }}
      />
    );
  }
  const initialAuditLoading = !archived && (!metricsSettled || !logsSettled);
  return (
    <>
      <div className="adm-actions audit-actions">
        <button className="adm-secondary" onClick={() => showArchived(!archived)}>
          {archived
            ? en
              ? 'Back to audit log'
              : '返回审计日志'
            : en
              ? 'View archives'
              : '查看归档'}
        </button>
        <button className="adm-primary" onClick={() => create(true)}>
          {en ? 'Archive logs' : '归档日志'}
        </button>
        <Reload
          reload={() => {
            if (archived) return setArchiveVersion((v) => v + 1);
            metrics.reload();
            source.reload();
          }}
        />
      </div>
      {creating && (
        <Editor
          title={en ? 'Archive audit logs' : '归档审计日志'}
          close={() => create(false)}
          submit={en ? 'Archive' : '归档'}
          done={() => {
            source.reload();
            archiveFilters.reset();
            setArchiveVersion((v) => v + 1);
            showArchived(true);
          }}
          message={en ? 'Logs archived' : '日志已归档'}
          save={async (d) => {
            try {
              await requestData(archives, {
                method: 'POST',
                body: { before_date: d.get('before_date') },
              });
            } catch (e) {
              if (en && e instanceof ApiError && e.fieldErrors?.before_date)
                throw Error(
                  e.fieldErrors.before_date === '所选日期之前没有可归档的日志'
                    ? 'No logs to archive before this date.'
                    : 'Choose today or an earlier date (UTC).',
                  { cause: e },
                );
              throw e;
            }
          }}
        >
          <Input
            wide
            label={en ? 'Archive logs before (UTC)' : '归档此日期之前的日志（UTC）'}
            name="before_date"
            type="date"
            required
            max={new Date().toISOString().slice(0, 10)}
          />
        </Editor>
      )}
      {archived && <ArchiveList key={archiveVersion} filters={archiveFilters} />}
      <div className={archived ? 'hidden' : 'contents'}>
        {initialAuditLoading ? (
          <CardGridSkeleton variant="kpi" count={3} />
        ) : (
          <Resource
            source={metrics}
            keepPrevious
            fallback={<CardGridSkeleton variant="kpi" count={3} />}
          >
            {(m) => <Metrics metrics={m} />}
          </Resource>
        )}
        <div className="adm-panel audit-events">
          <div className="adm-tools" key={resetKey}>
            <Select
              filters={filters}
              name="since"
              label={en ? 'Time range' : '时间范围'}
              required
              items={{
                '1h': en ? 'Last hour' : '近 1 小时',
                '6h': en ? 'Last 6 hours' : '近 6 小时',
                '24h': en ? 'Last 24 hours' : '近 24 小时',
                '168h': en ? 'Last 7 days' : '近 7 天',
              }}
            />
            <Select
              filters={filters}
              name="level"
              label={en ? 'All levels' : '全部级别'}
              items={levels(en)}
            />
            <SearchBox filters={filters} name="service" label={en ? 'Service' : '服务'} />
            <SearchBox
              filters={filters}
              name="storage_backend"
              label={en ? 'Backend' : '存储后端'}
            />
            <SearchBox filters={filters} name="request_id" label="Request ID" />
            <button
              className="adm-link"
              onClick={() => {
                filters.reset();
                setResetKey((key) => key + 1);
              }}
            >
              {en ? 'Reset' : '重置'}
            </button>
          </div>
          {initialAuditLoading ? (
            <TableSkeleton bordered={false} rows={10} columns={eventSkeletonColumns} />
          ) : (
            <Resource
              source={source}
              keepPrevious
              fallback={<TableSkeleton bordered={false} rows={10} columns={eventSkeletonColumns} />}
            >
              {(first) => (
                <Events
                  key={first.request_id}
                  first={first}
                  params={filters.params}
                  reload={source.reload}
                />
              )}
            </Resource>
          )}
        </div>
      </div>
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
function ArchiveList({ filters }: { filters: Filters }) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const source = useResource(list, filters.params);
  const initialArchives = useKeepPrevious(source.data);
  const archiveSkeletonColumns: TableSkeletonColumn[] = en
    ? [
        { label: 'Archived', kind: 'text', width: '170px' },
        { label: 'Before (UTC)', kind: 'short', width: '130px' },
        { label: 'Events', kind: 'short', width: '100px' },
        { label: 'Archived by', kind: 'text', width: '140px' },
        { label: 'Actions', kind: 'actions', width: '130px', align: 'right' },
      ]
    : [
        { label: '归档时间', kind: 'text', width: '170px' },
        { label: '截止日期（UTC，不含）', kind: 'short', width: '150px' },
        { label: '日志条数', kind: 'short', width: '100px' },
        { label: '归档人', kind: 'text', width: '140px' },
        { label: '操作', kind: 'actions', width: '130px', align: 'right' },
      ];
  if (!initialArchives) {
    if (source.error) return <ErrorBar message={source.error} retry={source.reload} />;
    return (
      <div className="adm-panel audit-archives">
        <TableSkeleton bordered={false} rows={8} columns={archiveSkeletonColumns} />
      </div>
    );
  }
  return (
    <div className="adm-panel audit-archives">
      <Results
        source={source}
        filters={filters}
        fallback={<TableSkeleton bordered={false} rows={8} columns={archiveSkeletonColumns} />}
      >
        {({ items, page }) => (
          <Table
            page={page}
            head={
              en
                ? ['Archived', 'Before (UTC)', 'Events', 'Archived by', 'Actions']
                : ['归档时间', '截止日期（UTC，不含）', '日志条数', '归档人', '操作']
            }
          >
            {items.map((row) => (
              <tr key={row.id}>
                <td>{when(row.created_at, locale)}</td>
                <td data-label={en ? 'Before (UTC)' : '截止日期（UTC，不含）'}>
                  {row.before_date}
                </td>
                <td data-label={en ? 'Events' : '日志条数'}>
                  {row.event_count.toLocaleString(locale)}
                </td>
                <td data-label={en ? 'Archived by' : '归档人'}>{row.created_by}</td>
                <td>
                  <div className="flex gap-3">
                    <a className="adm-link" href={apiUrl(archives + '/' + row.id)} download>
                      {en ? 'Download' : '下载'}
                    </a>
                    <Action
                      label={en ? 'Delete archive' : '删除归档'}
                      confirm={
                        en
                          ? `Permanently delete the archive created on ${when(row.created_at, locale)} and all its events (${row.event_count.toLocaleString(locale)})? This cannot be undone.`
                          : `永久删除 ${when(row.created_at, locale)} 归档的 ${row.event_count} 条日志？此操作无法撤销。`
                      }
                      action={() => requestRaw<void>(archives + '/' + row.id, { method: 'DELETE' })}
                      done={source.reload}
                      message={en ? 'Archive deleted' : '归档已删除'}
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
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const labels = levels(en);
  const [pages, setPages] = useState([first.data]);
  const seen = useRef<Set<string> | null>(null);
  const [page, setPage] = useState(1);
  const [cursor, setCursor] = useState(first.page.has_more ? first.page.next_cursor : null);
  const [detail, setDetail] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  async function changePage(n: number) {
    setDetail('');
    if (n <= pages.length) {
      setPage(n);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      // Older offset cursors can repeat items when the audit log grows.
      const ids = (seen.current ??= new Set(first.data.map((event) => event.id)));
      let next = cursor;
      while (next) {
        const res = await admin.listAuditLogs({ ...params, cursor: next });
        next = res.page.has_more ? res.page.next_cursor : null;
        const rows = res.data.filter((event) => !ids.has(event.id));
        if (rows.length) {
          for (const row of rows) ids.add(row.id);
          setPages([...pages, rows]);
          setPage(n);
          break;
        }
      }
      setCursor(next);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  const items = pages[page - 1];
  if (!items.length)
    return <Empty label={en ? 'No matching audit events' : '未找到符合条件的审计日志'} />;
  return (
    <>
      <Table
        page={page}
        head={
          en
            ? ['Time', 'Level', 'Service / Backend', 'Action', 'Duration', 'Request ID', 'Details']
            : ['时间', '级别', '服务 / 后端', '操作', '耗时', 'Request ID', '详情']
        }
      >
        {items.map((e) => (
          <Fragment key={e.id}>
            <tr className="audit-event">
              <td>{when(e.occurred_at, locale)}</td>
              <td>
                <Badge tone={e.level === 'error' ? 'error' : e.level === 'warn' ? 'warn' : 'info'}>
                  {labels[e.level]}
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
              <td>{e.duration_ms == null ? messages[locale].noData : e.duration_ms + ' ms'}</td>
              <td data-label="Request ID">{e.request_id || '—'}</td>
              <td>
                <button
                  className="adm-icon"
                  aria-label={en ? 'Event details' : '日志详情'}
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
                    <dt>{en ? 'Actor' : '操作人'}</dt>
                    <dd>
                      {e.actor_id || '—'} / {e.actor_role || '—'}
                    </dd>
                    <dt>{en ? 'Target' : '目标'}</dt>
                    <dd>
                      {e.target_type || '—'} / {e.target_id || '—'}
                    </dd>
                    <dt>Trace ID</dt>
                    <dd>{e.trace_id || '—'}</dd>
                    <dt>{en ? 'Event details' : '事件详情'}</dt>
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
      {page === pages.length && error != null && (
        <ErrorBar
          message={formatError(locale, error)}
          retry={
            error instanceof ApiError && error.code === 'CURSOR_EXPIRED'
              ? reload
              : () => void changePage(page + 1)
          }
        />
      )}
      <Pagination
        page={page}
        pages={pages.length + (cursor ? 1 : 0)}
        onChange={changePage}
        disabled={busy}
      />
    </>
  );
}
