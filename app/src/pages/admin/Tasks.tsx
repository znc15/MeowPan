import { useApp } from '../../lib/store';
import { admin, useQuery, useResource, when } from './data';
import { jobLabels } from './adminTheme';
import { Action, Badge, Reload, Results, SearchBox, Select, Table } from './ui';

export default function Tasks() {
  const { refreshJobs } = useApp();
  const filters = useQuery();
  const source = useResource(admin.listJobs, filters.params);
  const done = () => {
    source.reload();
    void refreshJobs();
  };
  return (
    <div className="adm-panel">
      <div className="adm-tools">
        <SearchBox filters={filters} label="搜索任务或用户" />
        <Select name="status" label="全部状态" filters={filters} items={jobLabels} />
        <SearchBox filters={filters} label="任务类型" name="kind" />
        <Reload reload={source.reload} />
      </div>
      <Results filters={filters} source={source}>
        {({ items }) => (
          <Table
            head={[
              '任务类型 / ID',
              '状态 / 阶段',
              '进度',
              '所属用户',
              '重试 / 上限',
              '错误信息',
              '更新时间',
              '操作',
            ]}
          >
            {items.map((j) => (
              <tr key={j.id}>
                <td>
                  <strong>{j.kind}</strong>
                  <small>{j.id}</small>
                </td>
                <td>
                  <Badge
                    tone={
                      j.status === 'succeeded'
                        ? 'success'
                        : j.status === 'failed'
                          ? 'error'
                          : j.status === 'paused'
                            ? 'warn'
                            : 'info'
                    }
                  >
                    {jobLabels[j.status]}
                  </Badge>
                  <small>{j.stage}</small>
                </td>
                <td>
                  <div className="adm-meter">
                    {j.progress}%<progress value={j.progress} max={100} aria-label="任务进度" />
                  </div>
                </td>
                <td>
                  {j.user_name || j.user_id || '系统'}
                  <small>{j.user_email}</small>
                </td>
                <td>
                  {Math.max(0, j.attempt - 1)} / {Math.max(0, j.max_attempts - 1)}
                </td>
                <td>
                  {j.error_code || j.error_message ? (
                    <>
                      <strong>{j.error_code}</strong>
                      <small>{j.error_message}</small>
                    </>
                  ) : (
                    '—'
                  )}
                </td>
                <td>{when(j.updated_at)}</td>
                <td>
                  <div className="adm-row">
                    {['failed', 'paused', 'canceled'].includes(j.status) && (
                      <Action
                        label="重试"
                        action={() => admin.retryJob(j.id)}
                        message="已重新加入队列"
                        done={done}
                      />
                    )}
                    {['queued', 'running', 'paused'].includes(j.status) && (
                      <Action
                        label="取消任务"
                        confirm={'取消任务 ' + j.kind + '（' + j.id + '）？'}
                        action={() => admin.cancelJob(j.id)}
                        message="任务已取消"
                        done={done}
                      />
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
