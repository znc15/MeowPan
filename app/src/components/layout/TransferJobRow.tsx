import { useState } from 'react';
import { FolderOpen, Pause, Play, RotateCcw, Trash2, X } from 'lucide-react';
import type { JobDTO } from '../../lib/api';
import { isActive, transferInfo } from '../../lib/transferJob';
import type { JobAction } from '../../lib/useJobAction';
import { JobDetails } from './TransferDetails';

type Props = {
  job: JobDTO;
  en: boolean;
  onAction: (job: JobDTO, action: JobAction) => Promise<void>;
  dismiss: (ids: string[]) => void;
};

export default function TransferJobRow({ job, en, onAction, dismiss }: Props) {
  const [busy, setBusy] = useState(false);
  const info = transferInfo(job, en);
  if (!info) return null;
  const { id, status } = job;
  const { kind, stage, files, size, progress, failure, exact } = info;
  const name = info.name || kind;
  const published = status === 'succeeded';
  const paused = status === 'paused';
  const failed = status === 'failed';
  const active = isActive(job);
  const labels = {
    queued: en ? 'Queued' : '排队中',
    running: stage || (en ? 'Processing' : '处理中'),
    succeeded: stage,
    paused: en ? 'Paused' : '已暂停',
    failed: en ? 'Failed' : '失败',
    canceled: en ? 'Canceled' : '已取消',
  };
  const tone = published
    ? 'mp-status-success'
    : failed
      ? 'mp-status-error'
      : paused || !active
        ? 'mp-status-warn'
        : 'mp-status-info';

  function button(action: JobAction | 'remove', label: string, Glyph: typeof Pause) {
    return (
      <button
        type="button"
        className="mp-transfer-action md-btn-text"
        aria-label={label + ' ' + name}
        title={label}
        data-transfer-action={action}
        disabled={busy}
        onClick={async () => {
          if (action === 'remove') return dismiss([id]);
          setBusy(true);
          try {
            await onAction(job, action);
          } finally {
            setBusy(false);
          }
        }}
      >
        <Glyph size={17} aria-hidden="true" />
      </button>
    );
  }

  return (
    <div
      className="mp-transfer-item"
      data-transfer-job={id}
      data-job-kind={job.kind}
      data-job-stage={job.stage}
      data-status={status}
      aria-busy={busy}
    >
      <div className="flex items-center gap-2">
        <span
          className="line-clamp-2 min-w-0 flex-1 select-text text-[13px] font-semibold md-text"
          title={name}
        >
          {name}
        </span>
        <span
          role="status"
          className={`shrink-0 rounded-[6px] px-1.5 py-0.5 font-semibold ${tone}`}
        >
          {labels[status]}
        </span>
        <div className="flex shrink-0">
          {published
            ? !!job.result?.node_id &&
              button('locate', en ? 'Show in folder' : '打开所在位置', FolderOpen)
            : active && !paused
              ? button('pause', en ? 'Pause' : '暂停', Pause)
              : paused
                ? button('retry', en ? 'Resume' : '继续', Play)
                : button('retry', en ? 'Retry' : '重试', RotateCcw)}
          {active
            ? button('cancel', en ? 'Cancel task' : '取消任务', X)
            : button('remove', en ? 'Remove transfer' : '移除传输项', published ? X : Trash2)}
        </div>
      </div>
      <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 tabular-nums md-text-variant">
        <span className="font-medium md-text">{kind}</span>
        {paused && stage && <span>{stage}</span>}
        {files && <span>{files}</span>}
        {size && <span title={exact}>{size}</span>}
        {active && <strong className="ml-auto">{progress}%</strong>}
      </div>
      {active && (
        <div
          className="md-container-high mt-2 h-1.5 w-full overflow-hidden rounded-full"
          role="progressbar"
          aria-label={name}
          aria-valuenow={progress}
        >
          <div
            className="h-full rounded-full"
            style={{
              width: `${progress}%`,
              backgroundColor: paused ? 'var(--rx-amber-9)' : 'var(--md-primary)',
            }}
          />
        </div>
      )}
      <JobDetails job={job} name={name} en={en} />
      {failure && (
        <div className="mt-1.5 select-text text-[12px] text-[var(--rx-red-11)]">{failure}</div>
      )}
    </div>
  );
}
