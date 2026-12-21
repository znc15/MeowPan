import { useEffect, useState } from 'react';
import { ArrowLeft, ChevronDown, ChevronUp, RefreshCw } from 'lucide-react';
import { Notice, Readout } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import { ApiError, query, requestData, type AdminPage, type AdminQuery } from '../lib/api';
import { formatDateTime } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { reportLabels, type OwnerReport } from '../lib/reports';
import { useResource } from '../lib/resources';
import { useApp } from '../lib/store';
import './share-appeals.css';
import { isNonChineseLocale } from '../lib/appearance';

const base = '/api/v1/reports';
const load = (params: AdminQuery) => requestData<AdminPage<OwnerReport>>(base + query(params));

export default function ShareAppeals({ reportId }: { reportId?: string }) {
  const { state, set } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [params, change] = useState({ page: 1, limit: 10, id: reportId });
  const source = useResource(load, params);
  useEffect(() => {
    document.getElementById('content-scroll')?.scrollTo(0, 0);
  }, [params]);
  return (
    <div className="mp-stack">
      <div className="mp-split">
        {params.id ? (
          <button
            type="button"
            className="mp-tonal"
            onClick={() => {
              change({ ...params, id: undefined });
              set('appealReportId', undefined);
            }}
          >
            <ArrowLeft size={16} /> {en ? 'Show all cases' : '查看全部记录'}
          </button>
        ) : (
          <span className="mp-sub">
            {source.data &&
              (en
                ? source.data.total + (source.data.total === 1 ? ' item' : ' items')
                : '共 ' + source.data.total + ' 项')}
          </span>
        )}
        <button type="button" className="mp-text" onClick={source.reload}>
          <RefreshCw size={16} /> {en ? 'Refresh' : '刷新'}
        </button>
      </div>
      <Readout source={source}>
        {({ items, page, total_pages }) =>
          items.length ? (
            <>
              <div className="mp-panel share-appeals">
                {items.map((item) => (
                  <RecordRow
                    key={item.id}
                    item={item}
                    focused={!!params.id}
                    reload={source.reload}
                  />
                ))}
              </div>
              <Pagination
                page={page}
                pages={total_pages}
                onChange={(page) => change({ ...params, page })}
              />
            </>
          ) : (
            <div className="mp-empty">
              {params.id
                ? en
                  ? 'Case not found'
                  : '未找到这条记录'
                : en
                  ? 'No decisions yet'
                  : '暂无处理记录'}
            </div>
          )
        }
      </Readout>
    </div>
  );
}

function RecordRow({
  item,
  focused,
  reload,
}: {
  item: OwnerReport;
  focused: boolean;
  reload: () => void;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const labels = reportLabels(en);
  const { appeal } = item;
  const [expanded, toggle] = useState(focused);
  const [reason, write] = useState('');
  const tone =
    appeal?.status === 'accepted' ? 'success' : appeal?.status === 'rejected' ? 'error' : 'warn';
  return (
    <article className="mp-line grid min-w-0 gap-2">
      <div className="mp-split">
        <div className="min-w-0 flex-1">
          <h3>{item.file_name || (en ? 'Case #' : '处理单 #') + item.id.slice(-8)}</h3>
          <small>
            {labels.targets[item.target]} / {formatDateTime(locale, item.reviewed_at)}
          </small>
        </div>
        <button
          type="button"
          className={expanded || appeal ? 'mp-text' : 'mp-tonal'}
          aria-expanded={expanded}
          onClick={() => toggle(!expanded)}
        >
          {expanded
            ? en
              ? 'Collapse'
              : '收起'
            : appeal
              ? en
                ? 'Details'
                : '查看进度'
              : en
                ? 'Appeal'
                : '发起申诉'}
          {expanded ? <ChevronUp size={16} /> : <ChevronDown size={16} />}
        </button>
      </div>
      <div className="mp-row">
        <span className={'mp-pill mp-status-' + (item.status === 'revoked' ? 'error' : 'info')}>
          {labels.statuses[item.status]}
        </span>
        {appeal && (
          <span className={'mp-pill mp-status-' + tone}>
            {appeal.status === 'pending' && !en ? '申诉处理中' : labels.appeals[appeal.status]}
          </span>
        )}
      </div>
      {item.owner_message && (
        <p className={expanded ? 'whitespace-pre-wrap' : 'line-clamp-2'}>{item.owner_message}</p>
      )}
      {expanded && (
        <>
          <small>
            {en ? 'Case ID: ' : '单号：'}
            {item.id}
          </small>
          {appeal ? (
            <dl className="appeal-history">
              <dt>
                {en ? 'Appeal submitted' : '申诉理由'} / {formatDateTime(locale, appeal.created_at)}
              </dt>
              <dd>{appeal.reason}</dd>
              {appeal.reviewed_at && (
                <>
                  <dt>
                    {en ? 'Review decision' : '申诉结论'} /{' '}
                    {formatDateTime(locale, appeal.reviewed_at)}
                  </dt>
                  <dd>{appeal.result}</dd>
                  {appeal.status === 'accepted' && item.status === 'revoked' && (
                    <dd className="mp-sub">
                      {en ? 'The original link remains revoked.' : '原分享链接仍处于撤销状态。'}
                    </dd>
                  )}
                </>
              )}
            </dl>
          ) : (
            <AppealForm id={item.id} reason={reason} write={write} reload={reload} />
          )}
        </>
      )}
    </article>
  );
}

function AppealForm({
  id,
  reason,
  write,
  reload,
}: {
  id: string;
  reason: string;
  write: (text: string) => void;
  reload: () => void;
}) {
  const {
    state: { locale },
    toast,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  return (
    <form
      className="grid gap-3"
      onSubmit={async (event) => {
        event.preventDefault();
        if (busy || !reason.trim()) return;
        setBusy(true);
        setError('');
        try {
          await requestData(base + '/' + encodeURIComponent(id) + '/appeal', {
            method: 'POST',
            body: { reason: reason.trim() },
          });
          toast(en ? 'Appeal submitted' : '申诉已提交', 'success');
          reload();
        } catch (e) {
          if (e instanceof ApiError && e.status === 409) {
            toast(en ? 'Appeal already submitted' : '申诉已提交');
            reload();
          } else {
            setError(formatError(locale, e));
          }
        } finally {
          setBusy(false);
        }
      }}
    >
      <label className="mp-field">
        {en ? 'Reason for appeal (one submission per case)' : '申诉理由（每条记录仅可提交一次）'}
        <textarea
          name="reason"
          required
          rows={4}
          maxLength={1000}
          disabled={busy}
          value={reason}
          onChange={(e) => write(e.target.value)}
        />
      </label>
      <Notice error={error} />
      <div className="mp-end">
        <small>{reason.length} / 1000</small>
        <button className="mp-button" disabled={busy || !reason.trim()} type="submit">
          {busy ? (en ? 'Submitting…' : '提交中…') : en ? 'Submit appeal' : '提交申诉'}
        </button>
      </div>
    </form>
  );
}
