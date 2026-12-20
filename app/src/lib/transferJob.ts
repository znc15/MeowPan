import { ApiError, type JobDTO, type JobPage } from './api';
import { formatError } from './i18n/errors';
import { bytes, taskNames } from './resources';

export const transferNamesEn = { file_copy: 'File copy', share_save: 'Save from share' };

export function isTransferJob(job: JobDTO): job is JobDTO & { kind: keyof typeof transferNamesEn } {
  return job.kind === 'file_copy' || job.kind === 'share_save';
}

export function isActive(job: JobDTO) {
  return job.status === 'running' || job.status === 'queued' || job.status === 'paused';
}

export function jobGroup(status: JobDTO['status']) {
  if (status === 'succeeded') return 'completed';
  return status === 'failed' || status === 'canceled' ? 'failed' : 'active';
}

export function moveJobCount(counts: JobPage['counts'], before: JobDTO, after: JobDTO) {
  const from = jobGroup(before.status);
  const to = jobGroup(after.status);
  if (from === to || !counts[from]) return counts;
  return { ...counts, [from]: counts[from] - 1, [to]: counts[to] + 1 };
}

// The API returns UTC times with variable fractional precision.
export function newer(a: JobDTO, b: Pick<JobDTO, 'updated_at'>) {
  return a.updated_at.replace(/Z$/, '') > b.updated_at.replace(/Z$/, '');
}

const stages: Record<string, [string, string]> = {
  prepare: ['准备中', 'Preparing'],
  copy: ['复制中', 'Copying'],
  publish: ['正在写入', 'Writing'],
};

const pausedStages: typeof stages = {
  prepare: ['准备阶段', 'Preparation'],
  copy: ['复制阶段', 'Copy phase'],
  publish: ['写入阶段', 'Write phase'],
};

function decimal(value: unknown) {
  return typeof value === 'string' && /^\d+$/.test(value) ? value : undefined;
}

export function transferInfo(job: JobDTO, en: boolean) {
  if (!isTransferJob(job)) return;
  const { payload, result, status, stage } = job;
  const done = status === 'succeeded';
  const total = result?.total_files ?? payload?.total_files;
  const completed = result?.completed_files ?? (done ? total : 0);
  const size = decimal(result?.total_bytes) ?? decimal(payload?.total_bytes);
  const copied = decimal(result?.copied_bytes) ?? (done ? size : '0');
  const name = (done && result?.display_name) || payload?.name;
  const phase = (status === 'paused' ? pausedStages : stages)[stage]?.[en ? 1 : 0];
  const completedLabel =
    job.kind === 'share_save' ? (en ? 'Saved' : '已保存') : en ? 'Copied' : '已复制';
  const reason = job.error_message || job.error_code || '';
  return {
    kind: (en ? transferNamesEn : taskNames)[job.kind],
    name: typeof name === 'string' ? name : '',
    stage: done ? completedLabel : isActive(job) ? phase : undefined,
    files: typeof total === 'number' ? (en ? 'Files: ' : '文件 ') + completed + ' / ' + total : '',
    size: size && copied ? bytes(copied) + ' / ' + bytes(size) : '',
    exact: size && copied ? copied + ' / ' + size + ' B' : undefined,
    progress: done ? 100 : Math.min(99, Math.max(0, job.progress || 0)),
    failure:
      status !== 'failed'
        ? ''
        : en && job.error_code === 'JOB_FAILED'
          ? job.kind === 'file_copy'
            ? 'Could not copy files.'
            : 'Could not save shared files.'
          : en && job.error_code
            ? formatError(
                'en-US',
                new ApiError(0, { code: job.error_code, message: reason, retryable: true }),
              )
            : reason,
  };
}
