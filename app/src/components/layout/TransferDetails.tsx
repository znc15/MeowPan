import { useEffect, useId, useState, type ReactNode } from 'react';
import { ChevronDown, FolderOpen, HardDrive } from 'lucide-react';
import { api, type JobDTO } from '../../lib/api';
import { formatBytes } from '../../lib/format';
import { formatError } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import type { Transfer } from '../../lib/types';

function stamp(date: number | string, en: boolean) {
  return new Date(date).toLocaleString(en ? 'en-US' : 'zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  });
}

function Duration({ item }: { item: Transfer }) {
  const { elapsedMs = 0, runningSince } = item;
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (runningSince === undefined) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [runningSince]);
  const seconds = Math.floor((elapsedMs + Math.max(0, now - (runningSince ?? now))) / 1000);
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map((n) => String(n).padStart(2, '0'))
    .join(':');
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function Details({
  name,
  label,
  summary,
  children,
}: {
  name: string;
  label: string;
  summary: ReactNode;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  return (
    <>
      <button
        type="button"
        className="transfer-disclosure"
        data-transfer-details
        aria-label={label + ' ' + name}
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
      >
        {summary}
        <span className="transfer-disclosure-label">
          {label}
          <ChevronDown size={14} />
        </span>
      </button>
      <div hidden={!open} id={id} className="transfer-detail-panel">
        {open && children}
      </div>
    </>
  );
}

export function JobDetails({ job, name, en }: { job: JobDTO; name: string; en: boolean }) {
  return (
    <Details
      name={name}
      label={en ? 'Details' : '详情'}
      summary={
        <span>
          {en ? 'Created' : '创建于'} {stamp(job.created_at, en)}
        </span>
      }
    >
      <dl>
        <Field label={en ? 'Task' : '任务名称'}>{name}</Field>
        <Field label={en ? 'Last update' : '最近更新'}>{stamp(job.updated_at, en)}</Field>
        <Field label={en ? 'Attempts' : '尝试次数'}>
          {job.attempt} / {job.max_attempts}
        </Field>
        {job.error_code && <Field label={en ? 'Error code' : '错误代码'}>{job.error_code}</Field>}
      </dl>
    </Details>
  );
}

export default function TransferDetails({ item: t, en }: { item: Transfer; en: boolean }) {
  const { state, goNav, patch, toast, jobFeed } = useApp();
  const [locating, setLocating] = useState(false);
  const download = Boolean(t.downloadId || t.archiveIds);
  const { upload: u, nodeId } = t;
  const policyId = u?.policyId ?? t.policyId;
  const policy = policyId ? state.policies.find((p) => p.id === policyId) : undefined;
  const folder = t.name.slice(0, t.name.lastIndexOf('/') + 1).replace(/\/$/, '');
  const target = download
    ? t.destination || (en ? 'Browser downloads' : '浏览器下载')
    : [
        t.destination === undefined
          ? en
            ? 'Selected folder'
            : '所选文件夹'
          : en
            ? 'My files'
            : '我的文件',
        t.destination,
        folder,
      ]
        .filter(Boolean)
        .join(' / ');
  const destinationLabel = download ? (en ? 'Save to' : '保存至') : en ? 'Destination' : '目标目录';
  const routes = en
    ? { direct: 'Direct to storage', proxy: 'Via server', fallback: 'Switched to server' }
    : { direct: '浏览器直传', proxy: '服务器中转', fallback: '已切换为中转' };
  async function locate(id: string) {
    setLocating(true);
    try {
      const { node } = await api.files.get(id);
      if (!jobFeed.current()) return;
      if (node.deleted_at) {
        toast(en ? 'Item is in the trash' : '该项目已在回收站', 'error');
        return;
      }
      goNav('files');
      patch({
        currentFolderId: node.parent_id || 'root',
        selectedIds: new Set([id]),
        inspectedId: id,
        transferMinimized: true,
      });
    } catch (err) {
      if (jobFeed.current()) toast(formatError(state.locale, err), 'error');
    } finally {
      setLocating(false);
    }
  }
  return (
    <Details
      name={t.name}
      label={en ? 'Details' : '详情'}
      summary={
        <>
          {download ? <HardDrive size={14} /> : <FolderOpen size={14} />}
          <span className="transfer-destination" title={target}>
            {target}
          </span>
          {u && u.totalParts > 1 && (
            <span data-transfer-parts>
              {en ? 'Parts' : '分片'} {u.confirmedParts}/{u.totalParts}
            </span>
          )}
        </>
      }
    >
      <dl>
        <Field label={t.directory ? (en ? 'Folder' : '文件夹') : en ? 'File' : '文件名'}>
          {t.name.slice(t.name.lastIndexOf('/') + 1)}
        </Field>
        <Field label={destinationLabel}>{target}</Field>
        {policyId && !t.directory && (
          <Field label={en ? 'Storage' : '存储策略'}>{policy?.label || policyId}</Field>
        )}
        {t.status === 'completing' && !download && (
          <Field label={en ? 'Stage' : '当前阶段'}>
            {en ? 'Syncing to storage...' : '正在同步至存储...'}
          </Field>
        )}
        {u && u.totalParts > 0 && (
          <Field label={en ? 'Upload route' : '上传方式'}>{routes[u.route]}</Field>
        )}
        {u && u.totalParts > 1 && (
          <>
            <Field label={en ? 'Part size' : '分片大小'}>
              {u.chunkSize % 1048576 === 0
                ? u.chunkSize / 1048576 + ' MiB'
                : formatBytes(u.chunkSize)}
            </Field>
            <Field label={en ? 'Parallel limit' : '并发上限'}>{u.parallelParts}</Field>
          </>
        )}
        {t.version != null && <Field label={en ? 'File version' : '文件版本'}>{t.version}</Field>}
        {t.archiveIds && (
          <Field label={en ? 'Selected items' : '打包项目'}>{t.archiveIds.length}</Field>
        )}
        {t.startedAt != null && (
          <>
            <Field label={en ? 'Started' : '开始时间'}>{stamp(t.startedAt, en)}</Field>
            <Field label={en ? 'Active time' : '传输用时'}>
              {!state.transferMinimized && <Duration item={t} />}
            </Field>
          </>
        )}
        {u?.expiresAt && t.status !== 'done' && (
          <Field label={en ? 'Resume before' : '续传截止'}>{stamp(u.expiresAt, en)}</Field>
        )}
        {t.errorCode && <Field label={en ? 'Error code' : '错误代码'}>{t.errorCode}</Field>}
      </dl>
      {nodeId && t.status === 'done' && (
        <button
          type="button"
          disabled={locating}
          className="transfer-locate"
          onClick={() => void locate(nodeId)}
        >
          <FolderOpen size={15} />
          {en ? 'Show in folder' : '打开所在位置'}
        </button>
      )}
    </Details>
  );
}
