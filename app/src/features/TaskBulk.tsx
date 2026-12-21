import { AlertCircle } from 'lucide-react';
import { api, requestData, type JobDTO } from '../lib/api';
import { formatError } from '../lib/i18n/errors';
import type { Locale } from '../lib/i18n';
import { taskNames } from '../lib/resources';
import { newer, transferInfo } from '../lib/transferJob';
import { isNonChineseLocale } from '../lib/appearance';

export type TaskBulkAction = 'pause' | 'retry' | 'cancel' | 'delete';
type TaskBulkSupport = Record<TaskBulkAction, boolean>;

export interface TaskBulkFailure {
  job: JobDTO;
  action: TaskBulkAction;
  error: unknown;
}

const RESUMABLE = new Set(['offline_download', 'file_copy', 'share_save']);
const BULK_ACTIONS: TaskBulkAction[] = ['pause', 'retry', 'cancel', 'delete'];
const englishTaskNames: Record<string, string> = {
  offline_download: 'Remote download',
  compress: 'Compress files',
  extract: 'Extract files',
  policy_batch: 'Storage migration and import',
  file_copy: 'File copy',
  share_save: 'Save from share',
};

function field(value: unknown) {
  return typeof value === 'string' ? value.trim() : '';
}

export function taskBulkSupport(job: JobDTO, owner: string, role?: string): TaskBulkSupport {
  const own = !!owner && job.user_id === owner;
  const resumable = RESUMABLE.has(job.kind);
  const controlAllowed = own && (role !== 'operator' || resumable);
  const active = job.status === 'queued' || job.status === 'running';
  const paused = job.status === 'paused';
  const terminal =
    job.status === 'succeeded' || job.status === 'failed' || job.status === 'canceled';
  return {
    pause: own && resumable && active,
    retry: controlAllowed && (paused || job.status === 'failed' || job.status === 'canceled'),
    cancel: controlAllowed && (active || paused),
    delete: terminal && (controlAllowed || role === 'admin'),
  };
}

export function taskBulkSelectable(job: JobDTO, owner: string, role?: string) {
  const support = taskBulkSupport(job, owner, role);
  return support.pause || support.retry || support.cancel || support.delete;
}

export function syncTaskSelection(
  prev: Map<string, JobDTO>,
  jobs: JobDTO[],
  owner: string,
  role?: string,
) {
  let next: Map<string, JobDTO> | undefined;
  for (const job of jobs) {
    const current = (next ?? prev).get(job.id);
    if (!current || !newer(job, current)) continue;
    if (!taskBulkSelectable(job, owner, role)) {
      (next ??= new Map(prev)).delete(job.id);
      continue;
    }
    (next ??= new Map(prev)).set(job.id, job);
  }
  return next ?? prev;
}

export function sendTaskBulkAction(jobId: string, action: TaskBulkAction): Promise<JobDTO | void> {
  if (action === 'pause')
    return requestData<JobDTO>('/api/v1/jobs/' + encodeURIComponent(jobId) + '/pause', {
      method: 'POST',
    });
  if (action === 'retry') return api.jobs.retry(jobId);
  if (action === 'delete') return api.jobs.delete(jobId);
  return api.jobs.cancel(jobId);
}

export function taskBulkActionLabel(action: TaskBulkAction, en: boolean) {
  if (action === 'pause') return en ? 'Pause' : '暂停';
  if (action === 'retry') return en ? 'Resume / Retry' : '继续 / 重试';
  if (action === 'delete') return en ? 'Delete' : '删除';
  return en ? 'Cancel' : '取消';
}

function taskBulkProgressLabel(action: TaskBulkAction, en: boolean) {
  if (action === 'pause') return en ? 'Pausing' : '暂停中';
  if (action === 'retry') return en ? 'Retrying' : '处理中';
  if (action === 'delete') return en ? 'Deleting' : '删除中';
  return en ? 'Canceling' : '取消中';
}

export function taskBulkSuccessMessage(action: TaskBulkAction, jobs: JobDTO[], en: boolean) {
  const count = jobs.length;
  const tasks = count === 1 ? 'task' : 'tasks';
  if (action === 'pause') return en ? `Paused ${count} ${tasks}` : `已暂停 ${count} 个任务`;
  if (action === 'cancel') return en ? `Canceled ${count} ${tasks}` : `已取消 ${count} 个任务`;
  if (action === 'delete') return en ? `Deleted ${count} ${tasks}` : `已删除 ${count} 个任务`;
  const paused = jobs.filter((job) => job.status === 'paused').length;
  if (paused === count) return en ? `Resumed ${count} ${tasks}` : `已继续 ${count} 个任务`;
  if (!paused) return en ? `Retried ${count} ${tasks}` : `已重试 ${count} 个任务`;
  return en ? `Resumed or retried ${count} tasks` : `已继续或重试 ${count} 个任务`;
}

export function taskSingleSuccessMessage(action: TaskBulkAction, job: JobDTO, en: boolean) {
  if (action === 'pause') return en ? 'Task paused' : '已暂停任务';
  if (action === 'cancel') return en ? 'Task canceled' : '已取消任务';
  if (action === 'delete') return en ? 'Task deleted' : '已删除任务';
  return job.status === 'paused'
    ? en
      ? 'Task resumed'
      : '已继续任务'
    : en
      ? 'Task resubmitted'
      : '已重新提交任务';
}

function taskBulkJobName(job: JobDTO, en: boolean) {
  const transfer = transferInfo(job, en);
  if (transfer?.name) return transfer.name;
  const name = field(job.kind === 'offline_download' ? job.payload?.filename : job.payload?.name);
  if (name) return name;
  return (en ? englishTaskNames : taskNames)[job.kind] ?? job.kind;
}

export function TaskBulkBar({
  en,
  pageSelectable,
  pageSelected,
  selectedCount,
  counts,
  busy,
  onSelectPage,
  onAction,
  onClear,
}: {
  en: boolean;
  pageSelectable: number;
  pageSelected: number;
  selectedCount: number;
  counts: Record<TaskBulkAction, number>;
  busy?: { action: TaskBulkAction; done: number; total: number };
  onSelectPage: (checked: boolean) => void;
  onAction: (action: TaskBulkAction) => void;
  onClear: () => void;
}) {
  return (
    <div className="mp-task-bulk" data-task-bulk aria-busy={busy ? 'true' : undefined}>
      <div className="mp-task-bulk-top">
        <label className="mp-task-bulk-select">
          <input
            type="checkbox"
            className="md-checkbox"
            data-task-select-page
            checked={pageSelectable > 0 && pageSelected === pageSelectable}
            ref={(el) => {
              if (el) el.indeterminate = pageSelected > 0 && pageSelected < pageSelectable;
            }}
            disabled={!pageSelectable || !!busy}
            onChange={(event) => onSelectPage(event.target.checked)}
            aria-label={
              en
                ? `Select selectable tasks on this page (${pageSelectable})`
                : `选择本页可操作任务（${pageSelectable}）`
            }
          />
          <span>{en ? 'Select page' : '全选本页'}</span>
          <span className="mp-task-bulk-count tabular-nums">
            {en ? `${pageSelectable} selectable` : `可选 ${pageSelectable} 项`}
          </span>
        </label>
        {selectedCount > 0 && (
          <>
            <span
              className="mp-task-bulk-selected tabular-nums"
              data-task-bulk-selected
              aria-live={busy ? undefined : 'polite'}
            >
              {busy
                ? `${taskBulkProgressLabel(busy.action, en)} ${busy.done}/${busy.total}…`
                : en
                  ? `${selectedCount} selected`
                  : `已选 ${selectedCount} 项`}
            </span>
            <button
              type="button"
              className="mp-task-bulk-clear"
              data-task-bulk-clear
              disabled={!!busy}
              onClick={onClear}
            >
              {en ? 'Clear' : '取消选择'}
            </button>
          </>
        )}
      </div>
      {selectedCount > 0 && (
        <div className="mp-task-bulk-actions">
          {BULK_ACTIONS.map((action) => (
            <button
              key={action}
              type="button"
              data-task-bulk-action={action}
              className={
                'mp-task-bulk-btn' + (action === 'cancel' || action === 'delete' ? ' danger' : '')
              }
              disabled={!!busy || counts[action] === 0}
              onClick={() => onAction(action)}
            >
              <span>{taskBulkActionLabel(action, en)}</span>
              <span className="tabular-nums">{counts[action]}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function TaskBulkFailures({
  locale,
  failures,
  retryingId,
  busy,
  onRetry,
  onDismiss,
}: {
  locale: Locale;
  failures: TaskBulkFailure[];
  retryingId?: string;
  busy: boolean;
  onRetry: (failure: TaskBulkFailure) => void;
  onDismiss: () => void;
}) {
  const en = isNonChineseLocale(locale);
  return (
    <section className="mp-task-failures" role="alert" data-task-failures>
      <div className="mp-task-failures-head">
        <span className="mp-task-failures-title">
          <AlertCircle aria-hidden="true" />
          {en
            ? `${failures.length} ${failures.length === 1 ? 'task' : 'tasks'} failed`
            : `${failures.length} 项操作失败`}
        </span>
        <button
          type="button"
          className="mp-task-failures-dismiss"
          disabled={!!retryingId || busy}
          onClick={onDismiss}
        >
          {en ? 'Dismiss' : '关闭'}
        </button>
      </div>
      <ul className="mp-task-failures-list">
        {failures.map((failure) => {
          const retrying = retryingId === failure.job.id;
          return (
            <li key={failure.job.id} className="mp-task-failure" data-task-failure={failure.job.id}>
              <div className="mp-task-failure-info">
                <strong className="mp-task-failure-name">{taskBulkJobName(failure.job, en)}</strong>
                <span className="mp-task-failure-meta">
                  {en
                    ? `${taskBulkActionLabel(failure.action, true)} failed: ${formatError(locale, failure.error)}`
                    : `${taskBulkActionLabel(failure.action, false)}失败：${formatError(locale, failure.error)}`}
                </span>
              </div>
              <button
                type="button"
                className="mp-task-failure-retry"
                data-task-retry-failure={failure.job.id}
                disabled={!!retryingId || busy}
                onClick={() => onRetry(failure)}
              >
                {retrying ? (en ? 'Retrying…' : '重试中…') : en ? 'Retry' : '单独重试'}
              </button>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
