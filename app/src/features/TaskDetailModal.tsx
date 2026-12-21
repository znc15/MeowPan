import { useEffect, useId, useRef, useState } from 'react';
import { Icon } from '../components/ui/Icon';
import type { JobDTO, OfflineFileProgress } from '../lib/api';
import { formatDateTime, type Locale } from '../lib/i18n';
import { bytes, taskNames } from '../lib/resources';
import { transferInfo } from '../lib/transferJob';
import type { JobAction } from '../lib/useJobAction';
import { taskBulkSupport } from './TaskBulk';
import './task-detail-modal.css';

export function parseMetricBytes(raw: unknown): number | null {
  if (typeof raw === 'number') {
    return Number.isFinite(raw) && raw >= 0 ? raw : null;
  }
  if (typeof raw === 'string') {
    const trimmed = raw.trim();
    if (!trimmed || !/^\d+(?:\.\d+)?$/.test(trimmed)) return null;
    const n = Number(trimmed);
    return Number.isFinite(n) && n >= 0 ? n : null;
  }
  return null;
}

export function formatSpeedMetric(raw: unknown, locale: Locale): string | null {
  const n = parseMetricBytes(raw);
  if (n === null) return null;
  return `${bytes(String(Math.round(n)), locale)}/s`;
}

export function formatBytesMetric(raw: unknown, locale: Locale): string | null {
  const n = parseMetricBytes(raw);
  if (n === null) return null;
  return bytes(String(Math.round(n)), locale);
}

const STATUS_META = {
  queued: { zh: '排队中', en: 'Queued', cls: 'mp-status-info' },
  running: { zh: '进行中', en: 'Running', cls: 'mp-status-info' },
  paused: { zh: '已暂停', en: 'Paused', cls: 'mp-status-warn' },
  succeeded: { zh: '已完成', en: 'Completed', cls: 'mp-status-success' },
  failed: { zh: '失败', en: 'Failed', cls: 'mp-status-error' },
  canceled: { zh: '已取消', en: 'Canceled', cls: 'mp-hairline md-container md-text-variant' },
};

const TASK_NAMES_EN: Record<string, string> = {
  offline_download: 'Remote download',
  compress: 'Compress files',
  extract: 'Extract files',
  policy_batch: 'Storage migration and import',
};

const SOURCE_LABELS: Record<string, { zh: string; en: string }> = {
  magnet: { zh: '磁力链接', en: 'Magnet' },
  torrent: { zh: '种子文件', en: 'Torrent' },
  http: { zh: 'HTTP 链接', en: 'HTTP link' },
};

const STAGES = [
  { key: 'parse', zh: '解析', en: 'Resolve' },
  { key: 'fetch', zh: '下载', en: 'Download' },
  { key: 'verify', zh: '校验', en: 'Verify' },
  { key: 'store', zh: '转存', en: 'Save' },
];

function str(val: unknown): string {
  return typeof val === 'string' ? val.trim() : '';
}

function resolvePhaseLabel(job: JobDTO, en: boolean): string {
  const phase = str(job.result?.phase).toLowerCase();
  if (phase === 'metadata' || phase === 'parse' || phase === 'resolving') {
    return en ? 'Fetching metadata' : '获取元数据';
  }
  if (phase === 'downloading' || phase === 'fetch') {
    return en ? 'Downloading' : '下载中';
  }
  if (phase === 'verifying' || phase === 'verify') {
    return en ? 'Verifying' : '校验中';
  }
  if (phase === 'importing' || phase === 'storing' || phase === 'store' || phase === 'saving') {
    return en ? 'Saving to drive' : '转存至网盘';
  }
  if (phase === 'completed' || phase === 'succeeded' || phase === 'done') {
    return en ? 'Completed' : '已完成';
  }
  if (job.status === 'succeeded') return en ? 'Completed' : '已完成';
  if (job.status === 'failed') return en ? 'Failed' : '任务失败';
  if (job.status === 'canceled') return en ? 'Canceled' : '已取消';
  if (job.status === 'paused') return en ? 'Paused' : '已暂停';
  if (job.status === 'queued') return en ? 'Queued' : '排队中';
  if (job.stage === 'parse') return en ? 'Fetching metadata' : '获取元数据';
  if (job.stage === 'fetch') return en ? 'Downloading' : '下载中';
  if (job.stage === 'verify') return en ? 'Verifying' : '校验中';
  if (job.stage === 'store') return en ? 'Saving to drive' : '转存至网盘';
  return en ? 'Processing' : '执行中';
}

function fileStatusInfo(
  status: string,
  en: boolean,
): { label: string; cls: string; done: boolean } {
  const s = status.trim().toLowerCase();
  if (s === 'saved' || s === 'imported' || s === 'completed' || s === 'succeeded' || s === 'done') {
    return { label: en ? 'Saved' : '已入库', cls: 'mp-status-success', done: true };
  }
  if (s === 'importing' || s === 'storing' || s === 'saving') {
    return { label: en ? 'Saving' : '转存中', cls: 'mp-status-warn', done: false };
  }
  if (s === 'downloaded' || s === 'fetched') {
    return { label: en ? 'Downloaded' : '已下载', cls: 'mp-status-info', done: false };
  }
  if (s === 'downloading' || s === 'active' || s === 'fetching') {
    return { label: en ? 'Downloading' : '下载中', cls: 'mp-status-info', done: false };
  }
  if (s === 'failed' || s === 'error') {
    return { label: en ? 'Failed' : '失败', cls: 'mp-status-error', done: false };
  }
  if (s === 'waiting' || s === 'pending' || s === 'queued') {
    return { label: en ? 'Waiting' : '等待', cls: 'mp-td-file-status-muted', done: false };
  }
  return { label: status || '—', cls: 'mp-td-file-status-muted', done: false };
}

function filePercent(file: OfflineFileProgress): number {
  const total = parseMetricBytes(file.size);
  const done = parseMetricBytes(file.completed);
  if (total === null || total === 0) {
    const s = file.status.trim().toLowerCase();
    return s === 'saved' || s === 'imported' || s === 'completed' || s === 'downloaded' ? 100 : 0;
  }
  if (done === null) return 0;
  return Math.min(100, Math.max(0, Math.round((done / total) * 100)));
}

export default function TaskDetailModal({
  job,
  owner,
  role,
  locale,
  en,
  executorLabel,
  destinationLabel,
  failureMessage,
  locked,
  onClose,
  onAction,
  onDelete,
}: {
  job: JobDTO;
  owner: string;
  role?: string;
  locale: Locale;
  en: boolean;
  executorLabel: string;
  destinationLabel: string;
  failureMessage: string;
  locked: boolean;
  onClose: () => void;
  onAction: (job: JobDTO, action: JobAction) => Promise<void>;
  onDelete: (job: JobDTO) => Promise<void>;
}) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const [pending, setPending] = useState<JobAction | 'delete'>();

  useEffect(() => {
    const el = dialogRef.current;
    if (!el) return;
    el.showModal();
    return () => {
      if (el.open) el.close();
    };
  }, []);

  const { payload, result, status } = job;
  const offline = job.kind === 'offline_download';
  const transfer = transferInfo(job, en);
  const own = (offline || !!transfer) && job.user_id === owner;
  const support = taskBulkSupport(job, owner, role);
  const done = status === 'succeeded';
  const paused = status === 'paused';
  const meta = STATUS_META[status];
  const title = transfer?.kind ?? (en ? TASK_NAMES_EN : taskNames)[job.kind] ?? job.kind;
  const name = transfer?.name ?? (offline ? str(payload?.filename) : str(payload?.name));
  const heading = name || title;
  const fileId = str(result?.node_id);
  const mode = result?.mode ?? payload?.mode;
  const direct =
    offline && (mode === 'node' || (!mode && done && !fileId && payload?.source !== 'http'));
  const locate = Boolean(fileId && !direct && (!transfer || (done && own)));
  const progress =
    transfer?.progress ??
    (done
      ? 100
      : (status === 'queued' || job.stage === 'running') && !(job.progress > 0)
        ? 0
        : Math.min(100, Math.max(0, job.progress || 0)));

  const noData = en ? 'No data' : '暂无数据';
  const dlSpeed = formatSpeedMetric(result?.download_speed_bps, locale);
  const ulSpeed = formatSpeedMetric(result?.upload_speed_bps, locale);
  const seeders = typeof result?.num_seeders === 'number' ? String(result.num_seeders) : null;
  const conns = typeof result?.connections === 'number' ? String(result.connections) : null;
  const dlBytes = formatBytesMetric(result?.downloaded_bytes, locale);
  const totalBytes = formatBytesMetric(result?.total_bytes, locale);
  const transferredDisplay =
    dlBytes && totalBytes ? `${dlBytes} / ${totalBytes}` : dlBytes || totalBytes || null;

  const hasTelemetry =
    offline ||
    dlSpeed !== null ||
    ulSpeed !== null ||
    seeders !== null ||
    conns !== null ||
    transferredDisplay !== null;

  const currentFile = str(result?.current_file);
  const importSpeed = formatSpeedMetric(result?.import_speed_bps, locale);
  const importedBytes = formatBytesMetric(result?.imported_bytes, locale);
  const savedCount = typeof result?.saved_count === 'number' ? result.saved_count : null;
  const totalFiles = typeof result?.total_files === 'number' ? result.total_files : null;
  const showTransferSection =
    offline &&
    !direct &&
    (job.stage === 'store' ||
      savedCount !== null ||
      importedBytes !== null ||
      importSpeed !== null ||
      Boolean(currentFile) ||
      totalFiles !== null);

  const files = Array.isArray(result?.files) ? result.files : [];
  const remoteError = str(result?.remote_error);
  const hasErrorBlock =
    status === 'failed' ||
    Boolean(failureMessage) ||
    Boolean(remoteError) ||
    Boolean(job.error_code);

  const steps = direct ? STAGES.slice(0, 2) : STAGES;
  const currentStageIdx = steps.findIndex((s) => s.key === job.stage);

  function stageState(index: number): 'done' | 'active' | 'failed' | 'pending' {
    if (done) return 'done';
    if (currentStageIdx < 0) return 'pending';
    if (index < currentStageIdx) return 'done';
    if (index === currentStageIdx) {
      return status === 'failed' ? 'failed' : 'active';
    }
    return 'pending';
  }

  const sourceKey = str(payload?.source);
  const sourceLabel = SOURCE_LABELS[sourceKey]
    ? en
      ? SOURCE_LABELS[sourceKey].en
      : SOURCE_LABELS[sourceKey].zh
    : title;

  async function runAction(kind: JobAction) {
    if (pending || locked) return;
    setPending(kind);
    try {
      await onAction(job, kind);
      if (kind === 'locate') onClose();
    } finally {
      setPending(undefined);
    }
  }

  async function runDelete() {
    if (pending || locked) return;
    setPending('delete');
    try {
      await onDelete(job);
      onClose();
    } finally {
      setPending(undefined);
    }
  }

  const busy = !!pending || locked;

  return (
    <dialog
      ref={dialogRef}
      className="mp-td-dialog mp-dialog-anim"
      data-task-detail-modal={job.id}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        if (!pending) onClose();
      }}
      onClick={(e) => {
        if (!pending && e.target === e.currentTarget) onClose();
      }}
    >
      <header className="mp-td-head mp-hairline-b">
        <div className="mp-td-title-wrap">
          <div className="mp-td-title-row">
            <span className={`mp-pill ${meta.cls}`}>
              {done && transfer ? transfer.stage : en ? meta.en : meta.zh}
            </span>
            <span className="mp-pill md-container mp-hairline md-text-variant">{title}</span>
          </div>
          <h2 id={titleId} title={heading}>
            {heading}
          </h2>
        </div>
        <button
          type="button"
          className="mp-td-close"
          aria-label={en ? 'Close' : '关闭'}
          disabled={!!pending}
          onClick={onClose}
        >
          <Icon name="x" className="h-4 w-4" />
        </button>
      </header>

      <div className="mp-td-body">
        {/* 1. Pipeline & Overall Progress */}
        <section className="mp-td-section">
          <div className="mp-td-section-head">
            <h3>{en ? 'Progress' : '执行进度'}</h3>
            <span className="mp-td-phase" data-task-detail-phase>
              {resolvePhaseLabel(job, en)}
            </span>
          </div>
          {offline && (
            <ol className="mp-td-pipeline" aria-label={en ? 'Task stages' : '任务阶段'}>
              {steps.map((s, idx) => {
                const st = stageState(idx);
                return (
                  <li
                    key={s.key}
                    data-state={st}
                    aria-current={st === 'active' ? 'step' : undefined}
                  >
                    {st === 'done' ? (
                      <Icon name="check" className="h-3.5 w-3.5 shrink-0" />
                    ) : st === 'failed' ? (
                      <Icon name="x-circle" className="h-3.5 w-3.5 shrink-0" />
                    ) : (
                      <span className="tabular-nums text-[12px]">{idx + 1}</span>
                    )}
                    <span>{en ? s.en : s.zh}</span>
                  </li>
                );
              })}
            </ol>
          )}
          <div className="mp-td-bar-row">
            <div
              className="mp-td-bar"
              data-status={status}
              role="progressbar"
              aria-label={en ? 'Overall progress' : '总进度'}
              aria-valuenow={progress}
              aria-valuemin={0}
              aria-valuemax={100}
            >
              <div style={{ width: `${progress}%` }} />
            </div>
            <span className="mp-td-pct">{progress}%</span>
          </div>
        </section>

        {/* 2. Live Telemetry Grid */}
        {hasTelemetry && (
          <section className="mp-td-section" data-task-detail-telemetry>
            <div className="mp-td-section-head">
              <h3>{en ? 'Live telemetry' : '实时状态'}</h3>
            </div>
            <div className="mp-td-stats">
              <div className="mp-td-stat">
                <span className="mp-td-stat-label">{en ? 'Download speed' : '下载速度'}</span>
                <span
                  className="mp-td-stat-value"
                  data-empty={dlSpeed === null ? 'true' : undefined}
                >
                  {dlSpeed ?? noData}
                </span>
              </div>
              <div className="mp-td-stat">
                <span className="mp-td-stat-label">{en ? 'Upload speed' : '上传速度'}</span>
                <span
                  className="mp-td-stat-value"
                  data-empty={ulSpeed === null ? 'true' : undefined}
                >
                  {ulSpeed ?? noData}
                </span>
              </div>
              <div className="mp-td-stat">
                <span className="mp-td-stat-label">{en ? 'Seeders' : '做种数'}</span>
                <span
                  className="mp-td-stat-value"
                  data-empty={seeders === null ? 'true' : undefined}
                >
                  {seeders ?? '—'}
                </span>
              </div>
              <div className="mp-td-stat">
                <span className="mp-td-stat-label">{en ? 'Connections' : '连接数'}</span>
                <span className="mp-td-stat-value" data-empty={conns === null ? 'true' : undefined}>
                  {conns ?? '—'}
                </span>
              </div>
              <div className="mp-td-stat">
                <span className="mp-td-stat-label">
                  {en ? 'Downloaded / Total' : '已下载 / 总大小'}
                </span>
                <span
                  className="mp-td-stat-value"
                  data-empty={transferredDisplay === null ? 'true' : undefined}
                  title={transferredDisplay ?? undefined}
                >
                  {transferredDisplay ?? noData}
                </span>
              </div>
            </div>
          </section>
        )}

        {/* 3. Transfer / 转存 Section */}
        {showTransferSection && (
          <section className="mp-td-section" data-task-detail-transfer>
            <div className="mp-td-section-head">
              <h3>{en ? 'Drive transfer' : '网盘转存'}</h3>
            </div>
            {currentFile && (
              <div className="mp-td-current-file">
                <span>{en ? 'Current file' : '当前文件'}</span>
                <strong title={currentFile}>{currentFile}</strong>
              </div>
            )}
            <div className="mp-td-stats">
              <div className="mp-td-stat">
                <span className="mp-td-stat-label">{en ? 'Import speed' : '转存速度'}</span>
                <span
                  className="mp-td-stat-value"
                  data-empty={importSpeed === null ? 'true' : undefined}
                >
                  {importSpeed ?? noData}
                </span>
              </div>
              <div className="mp-td-stat">
                <span className="mp-td-stat-label">{en ? 'Imported size' : '已转存流量'}</span>
                <span
                  className="mp-td-stat-value"
                  data-empty={importedBytes === null ? 'true' : undefined}
                >
                  {importedBytes && totalBytes
                    ? `${importedBytes} / ${totalBytes}`
                    : (importedBytes ?? noData)}
                </span>
              </div>
              <div className="mp-td-stat">
                <span className="mp-td-stat-label">{en ? 'Saved files' : '已转存文件'}</span>
                <span
                  className="mp-td-stat-value"
                  data-empty={savedCount === null && totalFiles === null ? 'true' : undefined}
                >
                  {totalFiles !== null
                    ? `${savedCount ?? 0} / ${totalFiles}`
                    : savedCount !== null
                      ? String(savedCount)
                      : '—'}
                </span>
              </div>
            </div>
          </section>
        )}

        {/* 4. File Progress List */}
        {files.length > 0 && (
          <section className="mp-td-section" data-task-detail-files>
            <div className="mp-td-section-head">
              <h3>{en ? 'File progress' : '文件进度'}</h3>
              <span className="mp-td-phase tabular-nums">
                {en
                  ? `${files.length} ${files.length === 1 ? 'file' : 'files'}`
                  : `${files.length} 个文件`}
              </span>
            </div>
            <div className="mp-td-files">
              {files.map((file, index) => {
                const pct = filePercent(file);
                const st = fileStatusInfo(file.status, en);
                const doneStr = formatBytesMetric(file.completed, locale);
                const totalStr = formatBytesMetric(file.size, locale);
                return (
                  <div key={`${file.name}-${index}`} className="mp-td-file">
                    <div className="mp-td-file-top">
                      <span className="mp-td-file-name" title={file.name}>
                        {file.name}
                      </span>
                      <span className={`mp-td-file-status ${st.cls}`}>{st.label}</span>
                    </div>
                    <div className="mp-td-file-bottom">
                      <div className="mp-td-file-bar" data-done={st.done ? 'true' : undefined}>
                        <div style={{ width: `${pct}%` }} />
                      </div>
                      <span>{pct}%</span>
                      <span>
                        {doneStr && totalStr
                          ? `${doneStr} / ${totalStr}`
                          : (totalStr ?? doneStr ?? '—')}
                      </span>
                    </div>
                  </div>
                );
              })}
            </div>
            {result?.files_truncated === true && (
              <p className="mp-td-truncated">
                {en
                  ? 'Showing the first subset of files for this task.'
                  : '任务包含较多文件，当前展示部分文件进度。'}
              </p>
            )}
          </section>
        )}

        {/* 5. Meta & Error Details */}
        {hasErrorBlock && (
          <section className="mp-td-error-box" role="alert">
            <div className="mp-td-error-title">
              <Icon name="alert-circle" className="h-4 w-4 shrink-0" />
              <span>
                {failureMessage ||
                  job.error_message ||
                  job.error_code ||
                  (en ? 'Task failed' : '任务执行失败')}
              </span>
              {job.error_code && (
                <span className="mp-td-mono ml-auto text-[12px]">{job.error_code}</span>
              )}
            </div>
            {remoteError && <pre className="mp-td-error-remote">{remoteError}</pre>}
          </section>
        )}

        <section className="mp-td-section">
          <div className="mp-td-section-head">
            <h3>{en ? 'Task metadata' : '任务信息'}</h3>
          </div>
          <dl className="mp-td-meta">
            <dt>{en ? 'Executor' : '执行节点'}</dt>
            <dd>{executorLabel || '—'}</dd>
            <dt>{en ? 'Source' : '来源类型'}</dt>
            <dd>{sourceLabel}</dd>
            <dt>{en ? 'Destination' : '保存位置'}</dt>
            <dd>{destinationLabel || '—'}</dd>
            <dt>{en ? 'Task ID' : '任务 ID'}</dt>
            <dd className="mp-td-mono">{job.id}</dd>
            <dt>{en ? 'Created' : '创建时间'}</dt>
            <dd className="tabular-nums">{formatDateTime(locale, job.created_at)}</dd>
            <dt>{en ? 'Updated' : '更新时间'}</dt>
            <dd className="tabular-nums">{formatDateTime(locale, job.updated_at)}</dd>
            <dt>{en ? 'Attempts' : '执行次数'}</dt>
            <dd className="tabular-nums">
              {job.attempt} / {job.max_attempts}
            </dd>
          </dl>
        </section>
      </div>

      <footer className="mp-td-foot mp-hairline-t">
        <div className="mp-td-foot-actions">
          {locate && (
            <button
              type="button"
              className="mp-tonal"
              disabled={busy}
              onClick={() => void runAction('locate')}
            >
              <Icon name="folder-open" className="h-4 w-4" />
              <span>
                {pending === 'locate'
                  ? en
                    ? 'Locating…'
                    : '定位中…'
                  : en
                    ? 'Show in folder'
                    : '打开所在位置'}
              </span>
            </button>
          )}
          {support.pause && (
            <button
              type="button"
              className="mp-tonal"
              disabled={busy}
              onClick={() => void runAction('pause')}
            >
              <span>
                {pending === 'pause' ? (en ? 'Pausing…' : '暂停中…') : en ? 'Pause' : '暂停'}
              </span>
            </button>
          )}
          {support.retry && (
            <button
              type="button"
              className="mp-button"
              disabled={busy}
              onClick={() => void runAction('retry')}
            >
              <Icon name={paused ? 'play' : 'rotate-ccw'} className="h-4 w-4" />
              <span>
                {pending === 'retry'
                  ? en
                    ? 'Submitting…'
                    : '提交中…'
                  : paused
                    ? en
                      ? 'Resume'
                      : '继续'
                    : en
                      ? 'Retry'
                      : '重试'}
              </span>
            </button>
          )}
          {support.cancel && (
            <button
              type="button"
              className="mp-text"
              disabled={busy}
              onClick={() => void runAction('cancel')}
            >
              <span>
                {pending === 'cancel' ? (en ? 'Canceling…' : '取消中…') : en ? 'Cancel' : '取消'}
              </span>
            </button>
          )}
          {support.delete && (
            <button
              type="button"
              className="mp-danger"
              data-detail-delete={job.id}
              disabled={busy}
              onClick={() => void runDelete()}
            >
              <Icon name="trash-2" className="h-4 w-4" />
              <span>
                {pending === 'delete' ? (en ? 'Deleting…' : '删除中…') : en ? 'Delete' : '删除'}
              </span>
            </button>
          )}
        </div>
        <button type="button" className="mp-text" disabled={!!pending} onClick={onClose}>
          {en ? 'Close' : '关闭'}
        </button>
      </footer>
    </dialog>
  );
}
