import { useState } from 'react';
import { TableSkeleton, type TableSkeletonColumn } from '../../components/ui/Skeleton';
import { query, requestData, type AdminPage, type AdminQuery } from '../../lib/api';
import { formatDateTime } from '../../lib/i18n';
import { reportLabels, type Appeal, type OwnerReport, type reasons } from '../../lib/reports';
import { useApp } from '../../lib/store';
import { useKeepPrevious, useQuery, useResource, value } from './data';
import { ErrorBar, Modal, Badge, Reload, Results, SearchBox, Select, Table } from './ui';
import { Editor, Field } from './forms';
import { collectionLabel, type CollectionInfo } from './shareTarget';
import Picker from '../../components/ui/Select';
import './report-appeals.css';
import { isNonChineseLocale } from '../../lib/appearance';

interface Report extends Omit<OwnerReport, 'status' | 'appeal'>, CollectionInfo {
  share_id: string;
  owner_id: string;
  owner_name: string;
  reason: keyof typeof reasons;
  description: string;
  status: OwnerReport['status'] | 'pending' | 'dismissed';
  resolution: string;
  reviewer_id: string;
  created_at: string;
  appeal: (Appeal & { reviewer_id?: string }) | null;
}

const base = '/api/v1/admin/reports';
const load = ({ status, ...params }: AdminQuery) => {
  const filter =
    typeof status === 'string' && status.startsWith('appeal:')
      ? { appeal_status: status.slice(7) }
      : { status };
  return requestData<AdminPage<Report>>(base + query({ ...params, ...filter }));
};

export default function Reports() {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const { statuses, appeals, targets, reasons, removed } = reportLabels(en);
  const search = new URLSearchParams(location.search);
  const filters = useQuery({
    status:
      search.get('appeal_status') === 'pending'
        ? 'appeal:pending'
        : search.get('status') === 'pending'
          ? 'pending'
          : '',
  });
  const source = useResource(load, filters.params);
  const initialReports = useKeepPrevious(source.data);
  const [current, select] = useState<Report>();
  if (!initialReports && source.error) {
    return <ErrorBar message={source.error} retry={source.reload} />;
  }
  const showAppealTime = filters.params.status.startsWith('appeal:');
  const timeLabel = showAppealTime ? (en ? 'Appealed' : '申诉时间') : en ? 'Reported' : '举报时间';
  const filtered = Boolean(filters.params.status || filters.params.target || filters.params.q);
  const head = [
    timeLabel,
    ...(en
      ? ['Target', 'Content / Owner', 'Reason', 'Status', 'Action']
      : ['举报对象', '分享内容 / 分享者', '原因', '状态', '操作']),
  ];
  const skeletonColumns: TableSkeletonColumn[] = [
    { label: head[0], kind: 'text', width: '150px' },
    { label: head[1], kind: 'short', width: '100px' },
    { label: head[2], kind: 'avatar-text' },
    { label: head[3], kind: 'short', width: '110px' },
    { label: head[4], kind: 'badge', width: '110px' },
    { label: head[5], kind: 'actions', width: '86px', align: 'right' },
  ];
  return (
    <div className="adm-panel adm-reports">
      <div className="adm-tools">
        <SearchBox
          filters={filters}
          label={en ? 'Report ID, share or owner' : '单号、分享名称或分享者'}
        />
        <Select
          filters={filters}
          name="status"
          label={en ? 'All statuses' : '全部状态'}
          items={{
            pending: en ? 'Pending reports' : '待处理举报',
            'appeal:pending': en ? 'Pending appeals' : '待处理申诉',
            resolved: statuses.resolved,
            dismissed: en ? 'Dismissed reports' : '已驳回举报',
            revoked: statuses.revoked,
            'appeal:accepted': appeals.accepted,
            'appeal:rejected': appeals.rejected,
          }}
        />
        <Select
          filters={filters}
          name="target"
          label={en ? 'All targets' : '全部对象'}
          items={targets}
        />
        {filtered && (
          <button
            className="adm-link"
            onClick={() => {
              filters.change('q', '');
              filters.change('status', '');
              filters.change('target', '');
            }}
          >
            {en ? 'Reset' : '重置'}
          </button>
        )}
        <Reload reload={source.reload} />
      </div>
      {!initialReports ? (
        <TableSkeleton variant="admin" bordered={false} rows={10} columns={skeletonColumns} />
      ) : (
        <Results
          filters={filters}
          source={source}
          fallback={
            <TableSkeleton variant="admin" bordered={false} rows={10} columns={skeletonColumns} />
          }
        >
          {({ items, page }) => (
            <Table page={page} head={head}>
              {items.map((item) => (
                <tr key={item.id}>
                  <td data-label={timeLabel}>
                    {formatDateTime(
                      locale,
                      showAppealTime ? item.appeal?.created_at : item.created_at,
                    )}
                  </td>
                  <td>{targets[item.target]}</td>
                  <td>
                    <strong>{item.file_name || removed}</strong>
                    <small>
                      {[collectionLabel(item, en), item.owner_name || item.owner_id]
                        .filter(Boolean)
                        .join(' / ')}
                    </small>
                  </td>
                  <td>{reasons[item.reason]}</td>
                  <td>
                    <div className="flex flex-wrap gap-1">
                      <Badge tone={item.status === 'pending' ? 'warn' : 'info'}>
                        {statuses[item.status]}
                      </Badge>
                      {item.appeal && (
                        <Badge
                          tone={
                            item.appeal.status === 'pending'
                              ? 'warn'
                              : item.appeal.status === 'accepted'
                                ? 'success'
                                : 'error'
                          }
                        >
                          {appeals[item.appeal.status]}
                        </Badge>
                      )}
                    </div>
                  </td>
                  <td>
                    <button className="adm-link" onClick={() => select(item)}>
                      {item.appeal?.status === 'pending'
                        ? en
                          ? 'Review appeal'
                          : '处理申诉'
                        : item.status === 'pending'
                          ? en
                            ? 'Review'
                            : '处理'
                          : en
                            ? 'View'
                            : '查看'}
                    </button>
                  </td>
                </tr>
              ))}
            </Table>
          )}
        </Results>
      )}
      {current && <Review item={current} close={() => select(undefined)} reload={source.reload} />}
    </div>
  );
}

function DecisionText({
  name,
  label,
  requiredMessage,
}: {
  name: string;
  label: string;
  requiredMessage: string;
}) {
  return (
    <Field name={name} wide label={label}>
      <textarea
        required
        rows={3}
        maxLength={1000}
        name={name}
        onChange={({ currentTarget }) =>
          currentTarget.setCustomValidity(currentTarget.value.trim() ? '' : requiredMessage)
        }
        onInvalid={({ currentTarget }) => {
          if (!currentTarget.value.trim()) currentTarget.setCustomValidity(requiredMessage);
        }}
      />
    </Field>
  );
}

function Review({ item, close, reload }: { item: Report; close: () => void; reload: () => void }) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const { statuses, appeals, targets, reasons, removed } = reportLabels(en);
  const [status, change] = useState('resolved');
  const { appeal } = item;
  const path = base + '/' + encodeURIComponent(item.id);
  const details = (
    <dl className="adm-detail wide report-detail">
      <dt>{en ? 'Report ID' : '举报单号'}</dt>
      <dd>{item.id}</dd>
      <dt>{en ? 'Share ID' : '分享编号'}</dt>
      <dd>{item.share_id}</dd>
      <dt>{en ? 'Owner' : '分享者'}</dt>
      <dd>
        {item.owner_name && item.owner_name + ' / '}
        {item.owner_id}
      </dd>
      <dt>{en ? 'Reported' : '举报时间'}</dt>
      <dd>{formatDateTime(locale, item.created_at)}</dd>
      <dt>{targets[item.target]}</dt>
      <dd>
        {[reasons[item.reason], item.file_name || removed, collectionLabel(item, en)]
          .filter(Boolean)
          .join(' / ')}
      </dd>
      <dt>{en ? 'Report details' : '情况说明'}</dt>
      <dd>{item.description}</dd>
      {item.reviewed_at && (
        <>
          <dt>{en ? 'Decision' : '处理结果'}</dt>
          <dd>
            {statuses[item.status]} / {formatDateTime(locale, item.reviewed_at)}
          </dd>
          {item.reviewer_id && (
            <>
              <dt>{en ? 'Reviewer' : '处理人'}</dt>
              <dd>{item.reviewer_id}</dd>
            </>
          )}
          <dt>{en ? 'Internal notes' : '内部意见'}</dt>
          <dd>{item.resolution}</dd>
          {item.owner_message && (
            <>
              <dt>{en ? 'Owner message' : '告知分享者'}</dt>
              <dd>{item.owner_message}</dd>
            </>
          )}
        </>
      )}
      {appeal && (
        <>
          <dt>{en ? 'Appeal' : '申诉状态'}</dt>
          <dd>
            {appeals[appeal.status]} / {formatDateTime(locale, appeal.created_at)}
          </dd>
          <dt>{en ? 'Appeal reason' : '申诉理由'}</dt>
          <dd>{appeal.reason}</dd>
          {appeal.reviewed_at && (
            <>
              <dt>{en ? 'Reviewed by' : '处理人'}</dt>
              <dd>
                {appeal.reviewer_id} / {formatDateTime(locale, appeal.reviewed_at)}
              </dd>
              <dt>{en ? 'Review decision' : '申诉结论'}</dt>
              <dd>{appeal.result}</dd>
            </>
          )}
        </>
      )}
    </dl>
  );
  if (appeal?.status === 'pending')
    return (
      <Editor
        title={en ? 'Review appeal' : '处理申诉'}
        close={close}
        done={reload}
        submit={en ? 'Submit decision' : '提交处理结果'}
        message={en ? 'Appeal reviewed' : '申诉已处理'}
        save={(data) =>
          requestData(path + '/appeal', {
            method: 'PATCH',
            body: { status: value(data, 'status'), result: value(data, 'result') },
          })
        }
      >
        {details}
        <fieldset className="wide report-decision">
          <legend>{en ? 'Review decision' : '申诉结果'}</legend>
          <label>
            <input type="radio" name="status" value="accepted" required />
            {en ? 'Accept appeal' : '受理申诉'}
          </label>
          <label>
            <input type="radio" name="status" value="rejected" required />
            {en ? 'Reject appeal' : '驳回申诉'}
          </label>
        </fieldset>
        <DecisionText
          label={en ? 'Reason shown to the owner' : '处理理由（分享者可见）'}
          name="result"
          requiredMessage={en ? 'Enter a reason for the decision.' : '请填写处理理由'}
        />
      </Editor>
    );
  if (item.status !== 'pending')
    return (
      <Modal title={en ? 'Report details' : '举报详情'} close={close}>
        {details}
      </Modal>
    );
  const decisionLabel = en ? 'Decision' : '处理结果';
  return (
    <Editor
      title={en ? 'Review report' : '处理举报'}
      close={close}
      submit={
        status === 'revoked'
          ? en
            ? 'Revoke link and close'
            : '确认撤销分享并结案'
          : en
            ? 'Submit decision'
            : '提交处理结果'
      }
      danger={status === 'revoked'}
      done={reload}
      message={en ? 'Report reviewed' : '举报已处理'}
      save={(data) =>
        requestData(path, {
          method: 'PATCH',
          body: {
            status,
            resolution: value(data, 'resolution'),
            owner_message: value(data, 'owner_message'),
          },
        })
      }
    >
      {details}
      <Field wide name="status" label={decisionLabel}>
        <Picker
          label={decisionLabel}
          value={status}
          onChange={change}
          options={
            en
              ? {
                  resolved: 'Resolved',
                  dismissed: 'Dismiss report',
                  revoked: 'Revoke link and close',
                }
              : { resolved: '已处理', dismissed: '驳回举报', revoked: '撤销分享并结案' }
          }
        />
      </Field>
      <DecisionText
        name="resolution"
        label={en ? 'Internal notes (admins only)' : '处理意见（仅管理员可见）'}
        requiredMessage={en ? 'Enter internal notes.' : '请填写处理意见'}
      />
      <fieldset className="wide" hidden={status === 'dismissed'} disabled={status === 'dismissed'}>
        <DecisionText
          name="owner_message"
          label={en ? 'Decision shown to the owner' : '给分享者的结论'}
          requiredMessage={en ? 'Enter a decision for the owner.' : '请填写给分享者的结论'}
        />
      </fieldset>
    </Editor>
  );
}
