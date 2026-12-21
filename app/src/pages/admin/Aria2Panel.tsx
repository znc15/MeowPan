import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  Copy,
  DownloadCloud,
  Inbox,
  Pause,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  ServerOff,
  SlidersHorizontal,
  Square,
  Trash2,
  UploadCloud,
} from 'lucide-react';
import { ApiError, requestData } from '../../lib/api';
import type { Aria2StatusDTO, Aria2TaskDTO, ManagedAria2StatusDTO } from '../../lib/types';
import { useApp } from '../../lib/store';
import Pagination, { usePagination } from '../../components/ui/Pagination';
import Select from '../../components/ui/Select';
import { Aria2Skeleton, FormSectionSkeleton } from '../../components/ui/Skeleton';
import { admin, bytes, useResource, value } from './data';
import { Editor, Field, Input } from './forms';
import { isEnglish } from './adminTheme';
import { Badge, ErrorBar, Modal, Table } from './ui';
import './aria2.css';

// Aria2 RPC failures arrive as Chinese backend text; English locales get a short equivalent.
const diagnostics: Record<string, string> = {
  '该节点尚未配置 RPC 地址与密钥': 'This node has no RPC address or secret yet.',
  'Aria2 调用失败，请检查 RPC 地址与密钥': 'Check the Aria2 RPC address and secret.',
  '无法连接 Aria2 节点': 'Could not connect to the Aria2 node.',
  下载服务未配置: 'The download service is not configured.',
  节点配置读取失败: 'Could not read the node configuration.',
  下载节点状态读取失败: 'Could not read the node status.',
};

function reasonText(reason: unknown, en: boolean) {
  const message =
    reason instanceof ApiError || reason instanceof Error ? reason.message : String(reason);
  if (!en) return message;
  return diagnostics[message] ?? message;
}

const base = '/api/v1/admin/offline-nodes';
type TaskNode = { id: string; name: string; engine: string; enabled: boolean; health: string };
const loadNodes = () => requestData<TaskNode[]>(base);

type TaskTab = 'all' | 'active' | 'waiting' | 'stopped';
type Tasks = { active: Aria2TaskDTO[]; waiting: Aria2TaskDTO[]; stopped: Aria2TaskDTO[] };

function parseTrackers(raw: string): string[] {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const part of raw.split(/[\r\n,]+/)) {
    const item = part.trim();
    if (!item || seen.has(item)) continue;
    seen.add(item);
    result.push(item);
  }
  return result;
}

function trackerProtocol(url: string): {
  label: string;
  tone: 'udp' | 'https' | 'http' | 'wss' | 'other';
} {
  const lower = url.trim().toLowerCase();
  if (lower.startsWith('udp://')) return { label: 'UDP', tone: 'udp' };
  if (lower.startsWith('https://')) return { label: 'HTTPS', tone: 'https' };
  if (lower.startsWith('http://')) return { label: 'HTTP', tone: 'http' };
  if (lower.startsWith('wss://')) return { label: 'WSS', tone: 'wss' };
  if (lower.startsWith('ws://')) return { label: 'WS', tone: 'wss' };
  return { label: 'URL', tone: 'other' };
}

async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall through to execCommand fallback.
  }
  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(area);
    return ok;
  } catch {
    return false;
  }
}

function percent(task: Aria2TaskDTO) {
  const total = Number(task.total_length);
  if (!total) return 0;
  return Math.min(100, Math.round((Number(task.completed_length) / total) * 100));
}

function rate(raw: string) {
  const n = Number(raw);
  if (!Number.isFinite(n) || n <= 0) return null;
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' GB/s';
  if (n >= 1e6) return (n / 1e6).toFixed(2) + ' MB/s';
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' KB/s';
  return Math.round(n) + ' B/s';
}

function extractRpcPort(managed?: ManagedAria2StatusDTO): number | undefined {
  if (managed?.rpc_port && managed.rpc_port > 0) return managed.rpc_port;
  if (!managed?.rpc_url) return undefined;
  try {
    const port = Number(new URL(managed.rpc_url).port);
    return Number.isInteger(port) && port > 0 ? port : undefined;
  } catch {
    return undefined;
  }
}

function statusTone(status: string) {
  if (status === 'active') return 'info' as const;
  if (status === 'complete') return 'success' as const;
  if (status === 'error') return 'error' as const;
  if (status === 'paused') return 'warn' as const;
  return 'info' as const;
}

function statusLabel(status: string, en: boolean) {
  switch (status) {
    case 'active':
      return en ? 'Downloading' : '下载中';
    case 'waiting':
      return en ? 'Waiting' : '等待中';
    case 'paused':
      return en ? 'Paused' : '已暂停';
    case 'complete':
      return en ? 'Completed' : '已完成';
    case 'error':
      return en ? 'Failed' : '失败';
    case 'removed':
      return en ? 'Removed' : '已移除';
    default:
      return status;
  }
}

interface OptionFieldDef {
  key: string;
  label: string;
  en: string;
  full?: boolean;
  kind?: 'int' | 'rate' | 'decimal' | 'text';
  min?: number;
  max?: number;
  placeholder?: string;
}

const optionFields: readonly OptionFieldDef[] = [
  {
    key: 'max-concurrent-downloads',
    label: '最大同时下载数',
    en: 'Max concurrent downloads',
    kind: 'int',
    min: 1,
    max: 64,
  },
  {
    key: 'max-overall-download-limit',
    label: '总下载限速',
    en: 'Overall download limit',
    kind: 'rate',
    placeholder: '0 / 10M',
  },
  {
    key: 'max-overall-upload-limit',
    label: '总上传限速',
    en: 'Overall upload limit',
    kind: 'rate',
    placeholder: '0 / 2M',
  },
  {
    key: 'split',
    label: '单文件连接数',
    en: 'Connections per file',
    kind: 'int',
    min: 1,
    max: 64,
  },
  {
    key: 'max-connection-per-server',
    label: '单服务器连接数',
    en: 'Connections per server',
    kind: 'int',
    min: 1,
    max: 64,
  },
  {
    key: 'bt-max-peers',
    label: 'BT 最大连接数',
    en: 'Max BT peers',
    kind: 'int',
    min: 0,
    max: 1000,
  },
  {
    key: 'seed-ratio',
    label: '做种分享率',
    en: 'Seed ratio',
    kind: 'decimal',
    min: 0,
    max: 1000,
  },
  {
    key: 'seed-time',
    label: '做种时长（分钟）',
    en: 'Seed time (minutes)',
    kind: 'int',
    min: 0,
  },
  {
    key: 'dir',
    label: '默认下载目录',
    en: 'Default download directory',
    full: true,
    kind: 'text',
  },
];

interface PanelSnapshot {
  key: string;
  status?: Aria2StatusDTO;
  statusError?: unknown;
  tasks?: Tasks;
  tasksError?: unknown;
  options?: Record<string, string>;
  optionsError?: unknown;
  actionError?: unknown;
}

export default function Aria2Panel({ active = true }: { active?: boolean }) {
  const { state, toast } = useApp();
  const en = isEnglish(state.locale);
  const [nodesVersion, setNodesVersion] = useState(0);
  const [nodesState, setNodesState] = useState<{
    loaded: boolean;
    list: TaskNode[];
    error?: unknown;
  }>({ loaded: false, list: [] });
  const aria2 = useMemo(
    () => nodesState.list.filter((n) => n.engine === 'aria2'),
    [nodesState.list],
  );
  const [picked, setNodeId] = useState('');
  const [live, setLive] = useState(true);
  const [tab, setTab] = useState<TaskTab>('all');
  const [panel, setPanel] = useState<PanelSnapshot>();
  const [initialized, setInitialized] = useState(false);
  const [busy, setBusy] = useState('');
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState(false);
  const [managedConfig, setManagedConfig] = useState(false);
  const [revision, setRevision] = useState(0);
  const alive = useRef(true);
  const requestSeq = useRef(0);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  useEffect(() => {
    let cancelled = false;
    void loadNodes()
      .then((list) => {
        if (!cancelled) setNodesState({ loaded: true, list });
      })
      .catch((err) => {
        if (!cancelled) {
          setNodesState((prev) => ({
            loaded: prev.loaded,
            list: prev.list,
            error: err,
          }));
        }
      });
    return () => {
      cancelled = true;
    };
  }, [nodesVersion]);

  // Fall back to the built-in managed daemon once nodes resolve so initialization runs in one pass.
  const nodeId = nodesState.loaded
    ? picked || aria2.find((n) => n.id === 'legacy-aria2')?.id || aria2[0]?.id || 'managed'
    : '';

  const refresh = useCallback(
    async (includeOptions = false) => {
      if (!nodeId) return;
      const key = nodeId;
      const seq = ++requestSeq.current;
      const [nextStatus, nextTasks, nextOptions] = await Promise.allSettled([
        admin.aria2.status(key),
        admin.aria2.tasks(key, 'all'),
        includeOptions ? admin.aria2.getOptions(key) : Promise.resolve(undefined),
      ]);
      if (!alive.current || requestSeq.current !== seq) return;
      setPanel((prev) => {
        const same = prev?.key === key;
        const statusData = nextStatus.status === 'fulfilled' ? nextStatus.value : undefined;
        const statusErr = nextStatus.status === 'rejected' ? nextStatus.reason : undefined;
        const connectedNow = Boolean(statusData?.connected);
        let optionsData = same ? prev.options : undefined;
        let optionsErr = same ? prev.optionsError : undefined;
        if (includeOptions) {
          if (nextOptions.status === 'fulfilled' && nextOptions.value !== undefined) {
            optionsData = nextOptions.value;
            optionsErr = undefined;
          } else if (nextOptions.status === 'rejected') {
            optionsData = undefined;
            optionsErr = connectedNow ? nextOptions.reason : undefined;
          }
        }
        return {
          key,
          status: statusData,
          statusError: statusErr,
          tasks: nextTasks.status === 'fulfilled' ? nextTasks.value : undefined,
          tasksError: nextTasks.status === 'rejected' ? nextTasks.reason : undefined,
          options: optionsData,
          optionsError: optionsErr,
        };
      });
      setInitialized(true);
    },
    [nodeId],
  );

  useEffect(() => {
    if (active && nodeId) void refresh(true);
  }, [active, nodeId, revision, refresh]);

  useEffect(() => {
    if (!active || !live || !nodeId || !initialized) return;
    const timer = window.setInterval(() => {
      if (!document.hidden) void refresh(false);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [active, live, nodeId, initialized, refresh]);

  async function act(
    key: string,
    run: () => Promise<unknown>,
    message: string,
    inlineToastOnly = false,
  ) {
    setBusy(key);
    setPanel((prev) =>
      prev?.actionError !== undefined ? { ...prev, actionError: undefined } : prev,
    );
    try {
      await run();
      if (message) toast(message, 'success');
      await refresh(true);
    } catch (e) {
      const detail = reasonText(e, en);
      toast(detail, 'error');
      if (!inlineToastOnly) {
        setPanel((prev) => (prev?.key === nodeId ? { ...prev, actionError: e } : prev));
      }
    } finally {
      setBusy('');
    }
  }

  const nodeOptions = useMemo(() => {
    const map: Record<string, string> = {
      managed: en ? 'Built-in Aria2 (managed)' : '内置 Aria2 守护进程',
    };
    for (const n of aria2) {
      map[n.id] = n.name + (n.id === 'legacy-aria2' ? (en ? ' (default)' : '（默认）') : '');
    }
    return map;
  }, [aria2, en]);

  if (!nodesState.loaded) {
    if (nodesState.error !== undefined) {
      return (
        <ErrorBar
          message={reasonText(nodesState.error, en)}
          retry={() => setNodesVersion((n) => n + 1)}
        />
      );
    }
    return <Aria2Skeleton label={en ? 'Loading' : '加载中'} />;
  }

  if (!initialized) {
    return <Aria2Skeleton label={en ? 'Loading' : '加载中'} />;
  }

  const info = panel?.key === nodeId ? panel.status : undefined;
  const managed = info?.managed;
  const connected = Boolean(info?.connected);
  const data = panel?.key === nodeId ? panel.tasks : undefined;
  const currentOptions = panel?.key === nodeId ? panel.options : undefined;
  const optionsError =
    connected && panel?.key === nodeId && panel.optionsError !== undefined
      ? reasonText(panel.optionsError, en)
      : undefined;
  const list = data
    ? tab === 'all'
      ? [...data.active, ...data.waiting, ...data.stopped]
      : data[tab]
    : [];

  const counts = {
    all: data ? data.active.length + data.waiting.length + data.stopped.length : null,
    active: data ? data.active.length : null,
    waiting: data ? data.waiting.length : null,
    stopped: data ? data.stopped.length : null,
  };

  const connBadge: { tone: 'success' | 'warn' | 'error'; label: string } = connected
    ? { tone: 'success', label: en ? 'Connected' : '已连接' }
    : nodeId === 'managed' && managed && !managed.running
      ? { tone: 'warn', label: en ? 'Stopped' : '未运行' }
      : { tone: 'error', label: en ? 'Offline' : '离线' };

  const visibleTaskError =
    connected && panel?.key === nodeId && panel.tasksError !== undefined
      ? reasonText(panel.tasksError, en)
      : undefined;
  const statusError =
    panel?.key === nodeId && panel.statusError !== undefined
      ? reasonText(panel.statusError, en)
      : undefined;
  const actionError =
    panel?.key === nodeId && panel.actionError !== undefined
      ? reasonText(panel.actionError, en)
      : undefined;
  const topError = actionError || statusError || visibleTaskError;

  return (
    <div className="aria2">
      {/* 1. Top Control Bar */}
      <div className="aria2-bar">
        <div className="aria2-bar-left">
          <div className="aria2-node-select">
            <Select
              label={en ? 'Aria2 node' : 'Aria2 节点'}
              value={nodeId}
              options={nodeOptions}
              onChange={(next) => {
                setPanel((prev) =>
                  prev?.actionError !== undefined ? { ...prev, actionError: undefined } : prev,
                );
                setNodeId(next);
              }}
            />
          </div>
          {info && <Badge tone={connBadge.tone}>{connBadge.label}</Badge>}
        </div>
        <div className="aria2-bar-right">
          <label className="adm-check aria2-live">
            <input
              type="checkbox"
              className="md-switch"
              checked={live}
              onChange={(e) => setLive(e.target.checked)}
            />
            <span>{en ? 'Auto refresh' : '自动刷新'}</span>
          </label>
          <button
            type="button"
            className="adm-icon"
            aria-label={en ? 'Refresh' : '刷新'}
            title={en ? 'Refresh' : '刷新'}
            disabled={!nodeId || !!busy}
            onClick={() => {
              setPanel((prev) =>
                prev?.actionError !== undefined ? { ...prev, actionError: undefined } : prev,
              );
              setRevision((n) => n + 1);
            }}
          >
            <RefreshCw size={16} />
          </button>
          <button
            type="button"
            className="adm-primary aria2-btn-compact"
            disabled={!connected || !!busy}
            onClick={() => setCreating(true)}
          >
            <Plus size={15} />
            {en ? 'New task' : '新建任务'}
          </button>
        </div>
      </div>

      <ErrorBar
        message={nodesState.error !== undefined ? reasonText(nodesState.error, en) : undefined}
        retry={() => setNodesVersion((n) => n + 1)}
      />
      <ErrorBar
        message={topError}
        retry={() => {
          setPanel((prev) =>
            prev?.actionError !== undefined ? { ...prev, actionError: undefined } : prev,
          );
          setRevision((n) => n + 1);
        }}
      />

      {/* 2. Built-in Daemon Card */}
      {nodeId === 'managed' && managed && (
        <section className="aria2-managed">
          <div className="aria2-managed-head">
            <div className="aria2-managed-title">
              <h2>{en ? 'Built-in Aria2 daemon' : '内置 Aria2 守护进程'}</h2>
              <Badge tone={managed.available ? 'success' : 'error'}>
                {managed.available
                  ? en
                    ? 'aria2c ready'
                    : 'aria2c'
                  : en
                    ? 'aria2c missing'
                    : '未找到 aria2c'}
              </Badge>
              <Badge tone={managed.running ? 'success' : 'warn'}>
                {managed.running ? (en ? 'Running' : '运行中') : en ? 'Stopped' : '未运行'}
              </Badge>
              {managed.pid ? <span className="aria2-pid">PID {managed.pid}</span> : null}
            </div>
            <div className="aria2-actions">
              <button
                type="button"
                className="adm-primary aria2-btn-compact"
                disabled={!!busy || !managed.available || managed.running}
                onClick={() =>
                  void act(
                    'start',
                    () => admin.aria2.managedAction('start'),
                    en ? 'Daemon started' : '守护进程已启动',
                  )
                }
              >
                <Play size={14} />
                {en ? 'Start' : '启动'}
              </button>
              <button
                type="button"
                className="adm-secondary aria2-btn-compact"
                disabled={!!busy || !managed.running}
                onClick={() =>
                  void act(
                    'stop',
                    () => admin.aria2.managedAction('stop'),
                    en ? 'Daemon stopped' : '守护进程已停止',
                  )
                }
              >
                <Square size={14} />
                {en ? 'Stop' : '停止'}
              </button>
              <button
                type="button"
                className="adm-secondary aria2-btn-compact"
                disabled={!!busy || !managed.available}
                onClick={() =>
                  void act(
                    'restart',
                    () => admin.aria2.managedAction('restart'),
                    en ? 'Daemon restarted' : '守护进程已重启',
                  )
                }
              >
                <RotateCw size={14} />
                {en ? 'Restart' : '重启'}
              </button>
              <button
                type="button"
                className="adm-secondary aria2-btn-compact"
                disabled={!!busy}
                onClick={() => setManagedConfig(true)}
              >
                <SlidersHorizontal size={14} />
                {en ? 'Configure' : '配置'}
              </button>
            </div>
          </div>
          {managed.last_error && <p className="aria2-managed-error">{managed.last_error}</p>}
          <dl className="aria2-facts mp-hairline-t">
            <div>
              <dt>{en ? 'RPC address' : 'RPC 地址'}</dt>
              <dd>{managed.rpc_url || info?.endpoint || '—'}</dd>
            </div>
            <div>
              <dt>{en ? 'Download folder' : '下载目录'}</dt>
              <dd>{managed.download_dir || '—'}</dd>
            </div>
            <div>
              <dt>{en ? 'Binary path' : '程序路径'}</dt>
              <dd>{managed.binary_path || 'aria2c'}</dd>
            </div>
          </dl>
        </section>
      )}

      {/* 3. 6-KPI Metrics Grid */}
      <div className="aria2-metrics">
        <div>
          <small>{en ? 'Aria2 version' : 'Aria2 版本'}</small>
          <strong>{connected ? (info?.version ?? '—') : en ? 'Offline' : '未连接'}</strong>
        </div>
        <div>
          <small>{en ? 'Download' : '下载速度'}</small>
          <strong>{connected ? (rate(info?.download_speed_bps ?? '0') ?? '0 B/s') : '—'}</strong>
        </div>
        <div>
          <small>{en ? 'Upload' : '上传速度'}</small>
          <strong>{connected ? (rate(info?.upload_speed_bps ?? '0') ?? '0 B/s') : '—'}</strong>
        </div>
        <div>
          <small>{en ? 'Active' : '活跃任务'}</small>
          <strong>{connected ? (info?.num_active ?? 0) : '—'}</strong>
        </div>
        <div>
          <small>{en ? 'Waiting' : '等待任务'}</small>
          <strong>{connected ? (info?.num_waiting ?? 0) : '—'}</strong>
        </div>
        <div>
          <small>{en ? 'Stopped' : '已停止'}</small>
          <strong>{connected ? (info?.num_stopped ?? 0) : '—'}</strong>
        </div>
      </div>

      {/* 4. Tasks Surface Card */}
      <section className="aria2-card">
        <div className="aria2-card-head mp-hairline-b">
          <div className="aria2-seg" role="group" aria-label={en ? 'Task state' : '任务状态'}>
            {(
              [
                ['all', en ? 'All' : '全部'],
                ['active', en ? 'Active' : '活跃'],
                ['waiting', en ? 'Waiting' : '等待'],
                ['stopped', en ? 'Stopped' : '已停止'],
              ] as [TaskTab, string][]
            ).map(([key, label]) => (
              <button
                key={key}
                type="button"
                aria-pressed={tab === key}
                onClick={() => setTab(key)}
              >
                <span>{label}</span>
                {connected && counts[key] !== null && (
                  <span className="aria2-seg-count">{counts[key]}</span>
                )}
              </button>
            ))}
          </div>
          <button
            type="button"
            className="adm-secondary aria2-btn-compact"
            disabled={!connected || !!busy}
            onClick={() =>
              void act(
                'purge',
                () => admin.aria2.purge(nodeId),
                en ? 'Completed records cleared' : '已清理完成记录',
              )
            }
          >
            <Trash2 size={14} />
            {en ? 'Clear completed' : '清理已完成'}
          </button>
        </div>

        {!connected ? (
          <div className="aria2-empty">
            <span className="aria2-empty-icon" aria-hidden="true">
              <ServerOff size={24} />
            </span>
            {nodeId === 'managed' && managed && !managed.available ? (
              <>
                <p>{en ? 'aria2c binary not found' : '未检测到 aria2c 程序'}</p>
                <button
                  type="button"
                  className="adm-secondary aria2-btn-compact"
                  disabled={!!busy}
                  onClick={() => setManagedConfig(true)}
                >
                  <SlidersHorizontal size={14} />
                  {en ? 'Configure path' : '配置路径'}
                </button>
              </>
            ) : nodeId === 'managed' && managed?.available && !managed?.running ? (
              <>
                <p>{en ? 'Built-in Aria2 is not running' : '内置 Aria2 尚未启动'}</p>
                <button
                  type="button"
                  className="adm-primary aria2-btn-compact"
                  disabled={!!busy}
                  onClick={() =>
                    void act(
                      'start',
                      () => admin.aria2.managedAction('start'),
                      en ? 'Daemon started' : '守护进程已启动',
                    )
                  }
                >
                  <Play size={14} />
                  {en ? 'Start daemon' : '启动守护进程'}
                </button>
              </>
            ) : (
              <>
                <p>{en ? 'Node disconnected' : '节点未连接'}</p>
                <button
                  type="button"
                  className="adm-secondary aria2-btn-compact"
                  disabled={!!busy}
                  onClick={() => {
                    setPanel((prev) =>
                      prev?.actionError !== undefined ? { ...prev, actionError: undefined } : prev,
                    );
                    setRevision((n) => n + 1);
                  }}
                >
                  <RefreshCw size={14} />
                  {en ? 'Retry connection' : '重试连接'}
                </button>
              </>
            )}
          </div>
        ) : list.length > 0 ? (
          <div className="aria2-tasks">
            <Table
              head={[
                en ? 'Task' : '任务名称',
                en ? 'Progress' : '进度',
                en ? 'Transferred' : '已完成 / 总计',
                en ? 'Speed' : '速度',
                en ? 'Peers' : '连接 / 种子',
                en ? 'Actions' : '操作',
              ]}
            >
              {list.map((task) => {
                const pct = percent(task);
                return (
                  <tr key={task.gid}>
                    <td className="aria2-name">
                      <strong title={task.name || task.gid}>{task.name || task.gid}</strong>
                      <small>
                        <Badge tone={statusTone(task.status)}>{statusLabel(task.status, en)}</Badge>
                        <span>{task.gid}</span>
                      </small>
                      {task.error_message && (
                        <small className="aria2-task-error">{task.error_message}</small>
                      )}
                    </td>
                    <td>
                      <div className="adm-meter">
                        <span>{pct}%</span>
                        <progress
                          value={pct}
                          max={100}
                          aria-label={en ? 'Task progress' : '任务进度'}
                        />
                      </div>
                    </td>
                    <td className="aria2-numbers">
                      <span>{bytes(task.completed_length, state.locale)}</span>
                      <small>/ {bytes(task.total_length, state.locale)}</small>
                    </td>
                    <td className="aria2-numbers">
                      <span>{rate(task.download_speed) ?? '—'}</span>
                      <small>
                        <UploadCloud size={12} aria-hidden="true" />{' '}
                        {rate(task.upload_speed) ?? '—'}
                      </small>
                    </td>
                    <td className="aria2-numbers">
                      <span>{task.connections}</span>
                      <small>{task.num_seeders ?? '—'}</small>
                    </td>
                    <td>
                      <div className="adm-row aria2-row-actions">
                        {task.status === 'active' || task.status === 'waiting' ? (
                          <button
                            type="button"
                            className="adm-icon"
                            title={en ? 'Pause' : '暂停'}
                            aria-label={en ? 'Pause task' : '暂停任务'}
                            disabled={!!busy}
                            onClick={() =>
                              void act(
                                task.gid,
                                () => admin.aria2.taskAction(nodeId, task.gid, 'pause'),
                                en ? 'Task paused' : '任务已暂停',
                                true,
                              )
                            }
                          >
                            <Pause size={15} />
                          </button>
                        ) : task.status === 'paused' ? (
                          <button
                            type="button"
                            className="adm-icon"
                            title={en ? 'Resume' : '继续'}
                            aria-label={en ? 'Resume task' : '继续任务'}
                            disabled={!!busy}
                            onClick={() =>
                              void act(
                                task.gid,
                                () => admin.aria2.taskAction(nodeId, task.gid, 'unpause'),
                                en ? 'Task resumed' : '任务已继续',
                                true,
                              )
                            }
                          >
                            <Play size={15} />
                          </button>
                        ) : null}
                        <button
                          type="button"
                          className="adm-icon"
                          title={en ? 'Remove' : '移除'}
                          aria-label={en ? 'Remove task' : '移除任务'}
                          disabled={!!busy}
                          onClick={() =>
                            void act(
                              task.gid,
                              () => admin.aria2.taskAction(nodeId, task.gid, 'remove'),
                              en ? 'Task removed' : '任务已移除',
                              true,
                            )
                          }
                        >
                          <Trash2 size={15} />
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </Table>
          </div>
        ) : (
          <div className="aria2-empty">
            <span className="aria2-empty-icon" aria-hidden="true">
              <Inbox size={24} />
            </span>
            <p>{en ? 'No download tasks' : '暂无下载任务'}</p>
          </div>
        )}
      </section>

      {/* 5. Global Options Card */}
      <section className="aria2-options">
        <div className="aria2-card-head mp-hairline-b">
          <h2>{en ? 'Aria2 global options' : 'Aria2 全局参数'}</h2>
          <button
            type="button"
            className="adm-secondary aria2-btn-compact"
            disabled={!nodeId || !connected}
            onClick={() => setEditing(true)}
          >
            <SlidersHorizontal size={14} />
            {en ? 'Edit options' : '编辑参数'}
          </button>
        </div>
        <OptionsGrid
          nodeId={nodeId}
          connected={connected}
          options={currentOptions}
          optionsError={optionsError}
          onRetry={() => void refresh(true)}
          en={en}
        />
      </section>

      {creating && (
        <NewTask
          nodeId={nodeId}
          en={en}
          close={() => setCreating(false)}
          done={() => {
            setCreating(false);
            void refresh(false);
          }}
        />
      )}
      {editing && (
        <OptionsEditor
          nodeId={nodeId}
          initialOptions={currentOptions}
          en={en}
          close={() => setEditing(false)}
          done={(updated) => {
            setEditing(false);
            if (updated) {
              setPanel((prev) =>
                prev?.key === nodeId
                  ? { ...prev, options: updated, optionsError: undefined }
                  : prev,
              );
            } else {
              void refresh(true);
            }
          }}
        />
      )}
      {managedConfig && (
        <ManagedConfig
          en={en}
          defaults={{
            rpc_port: extractRpcPort(managed),
            download_dir: managed?.download_dir,
            binary_path: managed?.binary_path,
          }}
          close={() => setManagedConfig(false)}
          done={() => {
            setManagedConfig(false);
            void refresh(true);
          }}
        />
      )}
    </div>
  );
}

function OptionsGrid({
  nodeId,
  connected,
  options,
  optionsError,
  onRetry,
  en,
}: {
  nodeId: string;
  connected: boolean;
  options?: Record<string, string>;
  optionsError?: string;
  onRetry: () => void;
  en: boolean;
}) {
  const { toast } = useApp();
  const rawTrackers = connected ? (options?.['bt-tracker'] ?? '') : '';
  const trackers = useMemo(() => parseTrackers(rawTrackers), [rawTrackers]);
  const paged = usePagination(trackers, 10, `${nodeId}:${rawTrackers}`);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const copyTimer = useRef<number | undefined>(undefined);

  useEffect(() => {
    return () => window.clearTimeout(copyTimer.current);
  }, []);

  const handleCopy = async (key: string, text: string, successMessage: string) => {
    const ok = await copyToClipboard(text);
    if (!ok) {
      toast(en ? 'Copy failed' : '复制失败', 'error');
      return;
    }
    setCopiedKey(key);
    window.clearTimeout(copyTimer.current);
    copyTimer.current = window.setTimeout(() => setCopiedKey(null), 1800);
    toast(successMessage, 'success');
  };

  const digits = Math.max(2, String(trackers.length).length);
  const startIndex = (paged.page - 1) * 10;

  return (
    <div className="aria2-options-body">
      <div className="aria2-option-grid">
        {optionFields.map((field) => (
          <div key={field.key} className={field.full ? 'aria2-option-full' : undefined}>
            <small>{en ? field.en : field.label}</small>
            <strong title={connected && options?.[field.key] ? options[field.key] : undefined}>
              {connected && options?.[field.key] ? options[field.key] : '—'}
            </strong>
          </div>
        ))}
      </div>

      <div className="aria2-tracker-section mp-hairline-t" data-aria2-trackers>
        <div className="aria2-tracker-head">
          <div className="aria2-tracker-title">
            <h3>BT Tracker</h3>
            {connected && (
              <span className="aria2-tracker-count">
                {en
                  ? `${trackers.length} ${trackers.length === 1 ? 'tracker' : 'trackers'}`
                  : `共 ${trackers.length} 条`}
              </span>
            )}
          </div>
          {connected && trackers.length > 0 && (
            <button
              type="button"
              className="adm-secondary aria2-btn-compact"
              onClick={() =>
                void handleCopy(
                  'all',
                  trackers.join('\n'),
                  en ? 'All trackers copied' : '已复制全部 BT Tracker',
                )
              }
            >
              {copiedKey === 'all' ? <Check size={14} /> : <Copy size={14} />}
              {copiedKey === 'all' ? (en ? 'Copied' : '已复制') : en ? 'Copy all' : '复制全部'}
            </button>
          )}
        </div>

        {!connected ? (
          <div className="aria2-tracker-empty">{en ? 'Node disconnected' : '节点未连接'}</div>
        ) : trackers.length === 0 ? (
          <div className="aria2-tracker-empty">
            {en ? 'No BT trackers configured' : '未配置 BT Tracker'}
          </div>
        ) : (
          <>
            <ol className="aria2-tracker-list">
              {paged.items.map((url, idx) => {
                const proto = trackerProtocol(url);
                const rowKey = `row:${startIndex + idx}`;
                const copied = copiedKey === rowKey;
                return (
                  <li key={`${startIndex + idx}:${url}`} className="aria2-tracker-row">
                    <span className="aria2-tracker-idx">
                      {String(startIndex + idx + 1).padStart(digits, '0')}
                    </span>
                    <span className="aria2-tracker-proto" data-proto={proto.tone}>
                      {proto.label}
                    </span>
                    <span className="aria2-tracker-url" title={url}>
                      {url}
                    </span>
                    <button
                      type="button"
                      className="adm-icon aria2-tracker-copy"
                      data-copied={copied || undefined}
                      aria-label={en ? `Copy ${url}` : `复制 ${url}`}
                      title={copied ? (en ? 'Copied' : '已复制') : en ? 'Copy' : '复制'}
                      onClick={() =>
                        void handleCopy(rowKey, url, en ? 'Tracker copied' : '已复制 Tracker')
                      }
                    >
                      {copied ? <Check size={14} /> : <Copy size={14} />}
                    </button>
                  </li>
                );
              })}
            </ol>
            <Pagination page={paged.page} pages={paged.pages} onChange={paged.setPage} />
          </>
        )}
      </div>

      {connected && <ErrorBar message={optionsError} retry={onRetry} />}
    </div>
  );
}

interface TrackerRowItem {
  id: number;
  value: string;
}

function TrackerEditor({ initial, en }: { initial: string; en: boolean }) {
  const [mode, setMode] = useState<'list' | 'bulk'>('list');
  const [rows, setRows] = useState<TrackerRowItem[]>(() =>
    parseTrackers(initial).map((item, idx) => ({ id: idx + 1, value: item })),
  );
  const nextId = useRef(rows.length + 1);
  const [draft, setDraft] = useState('');
  const [bulkText, setBulkText] = useState(() => parseTrackers(initial).join('\n'));
  const paged = usePagination(rows, 8);

  const normalizedList = useMemo(
    () =>
      mode === 'list'
        ? parseTrackers(rows.map((row) => row.value).join('\n'))
        : parseTrackers(bulkText),
    [mode, rows, bulkText],
  );
  const serialized = normalizedList.join(',');

  const appendTrackers = (raw: string) => {
    const incoming = parseTrackers(raw);
    if (!incoming.length) return;
    const existing = new Set(rows.map((row) => row.value.trim()).filter(Boolean));
    const added = incoming
      .filter((item) => !existing.has(item))
      .map((item) => ({ id: nextId.current++, value: item }));
    setDraft('');
    if (!added.length) return;
    const nextRows = [...rows, ...added];
    setRows(nextRows);
    paged.setPage(Math.ceil(nextRows.length / 8));
  };

  const switchMode = (next: 'list' | 'bulk') => {
    if (next === mode) return;
    if (next === 'bulk') {
      setBulkText(parseTrackers(rows.map((row) => row.value).join('\n')).join('\n'));
    } else {
      const parsed = parseTrackers(bulkText);
      setRows(parsed.map((item) => ({ id: nextId.current++, value: item })));
      paged.setPage(1);
    }
    setMode(next);
  };

  const digits = Math.max(2, String(rows.length).length);
  const startIndex = (paged.page - 1) * 8;

  return (
    <div className="wide aria2-tracker-editor" data-tracker-editor>
      <input type="hidden" name="bt-tracker" value={serialized} />
      <div className="aria2-tracker-editor-head">
        <div className="aria2-tracker-title">
          <span>BT Tracker</span>
          <span className="aria2-tracker-count">
            {en
              ? `${normalizedList.length} ${normalizedList.length === 1 ? 'tracker' : 'trackers'}`
              : `共 ${normalizedList.length} 条`}
          </span>
        </div>
        <div
          className="aria2-seg aria2-tracker-mode"
          role="group"
          aria-label={en ? 'Edit mode' : '编辑模式'}
        >
          <button type="button" aria-pressed={mode === 'list'} onClick={() => switchMode('list')}>
            {en ? 'Item by item' : '逐条编辑'}
          </button>
          <button type="button" aria-pressed={mode === 'bulk'} onClick={() => switchMode('bulk')}>
            {en ? 'Bulk edit' : '批量编辑（每行一条）'}
          </button>
        </div>
      </div>

      {mode === 'list' ? (
        <>
          <div className="aria2-tracker-add">
            <input
              type="text"
              value={draft}
              aria-label={en ? 'Add BT tracker' : '添加 BT Tracker'}
              placeholder={
                en
                  ? 'udp://tracker.example.com:6969/announce (comma or newline to paste multiple)'
                  : '输入或粘贴 Tracker 地址（逗号或换行自动拆条去重）'
              }
              onChange={(e) => setDraft(e.target.value)}
              onPaste={(e) => {
                const pasted = e.clipboardData.getData('text');
                if (/[\r\n,]/.test(pasted)) {
                  e.preventDefault();
                  appendTrackers(pasted);
                }
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  appendTrackers(draft);
                }
              }}
            />
            <button
              type="button"
              className="adm-secondary aria2-btn-compact"
              disabled={!draft.trim()}
              onClick={() => appendTrackers(draft)}
            >
              <Plus size={14} />
              {en ? 'Add' : '添加'}
            </button>
          </div>

          {rows.length === 0 ? (
            <div className="aria2-tracker-empty">
              {en ? 'No BT trackers configured' : '未配置 BT Tracker'}
            </div>
          ) : (
            <>
              <ol className="aria2-tracker-edit-list">
                {paged.items.map((row, idx) => {
                  const proto = trackerProtocol(row.value);
                  const order = startIndex + idx + 1;
                  return (
                    <li key={row.id} className="aria2-tracker-edit-row">
                      <span className="aria2-tracker-idx">
                        {String(order).padStart(digits, '0')}
                      </span>
                      <span className="aria2-tracker-proto" data-proto={proto.tone}>
                        {proto.label}
                      </span>
                      <input
                        type="text"
                        value={row.value}
                        aria-label={en ? `Tracker ${order}` : `Tracker 第 ${order} 条`}
                        onChange={(e) => {
                          const nextVal = e.target.value;
                          setRows((prev) =>
                            prev.map((item) =>
                              item.id === row.id ? { ...item, value: nextVal } : item,
                            ),
                          );
                        }}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                            e.preventDefault();
                          }
                        }}
                      />
                      <button
                        type="button"
                        className="adm-icon aria2-tracker-remove"
                        aria-label={en ? `Delete tracker ${order}` : `删除第 ${order} 条 Tracker`}
                        title={en ? 'Delete' : '删除'}
                        onClick={() => setRows((prev) => prev.filter((item) => item.id !== row.id))}
                      >
                        <Trash2 size={14} />
                      </button>
                    </li>
                  );
                })}
              </ol>
              <Pagination page={paged.page} pages={paged.pages} onChange={paged.setPage} />
            </>
          )}
        </>
      ) : (
        <textarea
          className="aria2-tracker-bulk"
          rows={8}
          value={bulkText}
          aria-label={en ? 'BT trackers (one per line)' : 'BT Tracker 批量编辑（每行一条）'}
          placeholder={
            en
              ? 'One tracker URL per line\nudp://tracker.example.com:6969/announce'
              : '每行输入一条 Tracker 地址\nudp://tracker.example.com:6969/announce'
          }
          onChange={(e) => setBulkText(e.target.value)}
        />
      )}
    </div>
  );
}

function OptionsEditor({
  nodeId,
  initialOptions,
  en,
  close,
  done,
}: {
  nodeId: string;
  initialOptions?: Record<string, string>;
  en: boolean;
  close: () => void;
  done: (updated?: Record<string, string>) => void;
}) {
  // After a save the dialog shows the values the daemon actually kept.
  const [saved, setSaved] = useState<Record<string, string>>();
  const savedRef = useRef<Record<string, string> | undefined>(undefined);
  const load = useCallback(
    () =>
      initialOptions !== undefined
        ? Promise.resolve(initialOptions)
        : admin.aria2.getOptions(nodeId),
    [nodeId, initialOptions],
  );
  const options = useResource<Record<string, string>>(load);
  const values = saved ?? initialOptions ?? options.data;
  return (
    <Modal title={en ? 'Aria2 global options' : 'Aria2 全局参数'} close={close}>
      {values === undefined ? (
        options.error ? (
          <ErrorBar message={options.error} retry={options.reload} />
        ) : (
          <FormSectionSkeleton
            sections={1}
            fieldsPerSection={6}
            label={en ? 'Loading' : '加载中'}
          />
        )
      ) : (
        <Editor
          close={close}
          done={() => done(savedRef.current)}
          submit={en ? 'Save options' : '保存参数'}
          save={async (data) => {
            const next: Record<string, string> = {};
            for (const field of optionFields) {
              const raw = value(data, field.key);
              if (raw !== '' && raw !== (values[field.key] ?? '')) next[field.key] = raw;
            }
            const nextTracker = parseTrackers(value(data, 'bt-tracker')).join(',');
            const prevTracker = values['bt-tracker'] ?? '';
            if (nextTracker !== prevTracker) next['bt-tracker'] = nextTracker;
            if (!Object.keys(next).length) return false;
            const updated = await admin.aria2.updateOptions(nodeId, next);
            savedRef.current = updated;
            setSaved(updated);
          }}
          message={en ? 'Options updated' : '参数已更新'}
        >
          {optionFields.map((field) => (
            <Input
              key={field.key}
              name={field.key}
              type={field.kind === 'int' || field.kind === 'decimal' ? 'number' : 'text'}
              step={field.kind === 'decimal' ? 'any' : undefined}
              min={field.min}
              max={field.max}
              wide={field.full}
              placeholder={field.placeholder}
              label={en ? field.en : field.label}
              defaultValue={values[field.key] ?? ''}
            />
          ))}
          <TrackerEditor initial={values['bt-tracker'] ?? ''} en={en} />
          <ErrorBar message={options.error} retry={options.reload} />
        </Editor>
      )}
    </Modal>
  );
}

function NewTask({
  nodeId,
  en,
  close,
  done,
}: {
  nodeId: string;
  en: boolean;
  close: () => void;
  done: () => void;
}) {
  const { toast } = useApp();
  const [mode, setMode] = useState<'url' | 'torrent'>('url');
  const [error, setError] = useState('');
  return (
    <Modal title={en ? 'New Aria2 task' : '新建 Aria2 任务'} close={close}>
      <div
        className="aria2-seg aria2-modal-seg"
        role="group"
        aria-label={en ? 'Source' : '任务来源'}
      >
        <button type="button" aria-pressed={mode === 'url'} onClick={() => setMode('url')}>
          <DownloadCloud size={15} />
          {en ? 'URL or magnet' : 'URL / 磁力链接'}
        </button>
        <button type="button" aria-pressed={mode === 'torrent'} onClick={() => setMode('torrent')}>
          {en ? '.torrent file' : '.torrent 文件'}
        </button>
      </div>
      <Editor
        close={close}
        done={done}
        submit={en ? 'Add task' : '添加任务'}
        save={async (data) => {
          setError('');
          const dir = value(data, 'dir');
          try {
            if (mode === 'torrent') {
              const file = data.get('torrent');
              if (!(file instanceof File) || !file.size) {
                setError(en ? 'Choose a .torrent file.' : '请选择 .torrent 文件');
                return false;
              }
              const buffer = new Uint8Array(await file.arrayBuffer());
              let binary = '';
              for (const byte of buffer) binary += String.fromCharCode(byte);
              const body = { torrent_base64: btoa(binary) };
              await admin.aria2.addTask(nodeId, dir ? { ...body, dir } : body);
            } else {
              const uri = value(data, 'uri');
              if (!uri) {
                setError(en ? 'Enter a URL or magnet link.' : '请填写链接');
                return false;
              }
              await admin.aria2.addTask(nodeId, dir ? { uri, dir } : { uri });
            }
          } catch (e) {
            setError(e instanceof Error ? e.message : String(e));
            return false;
          }
          toast(en ? 'Task added' : '任务已添加', 'success');
        }}
        message=""
      >
        {mode === 'url' ? (
          <Input
            name="uri"
            label={en ? 'URL or magnet link' : '下载链接或磁力链接'}
            wide
            required
            placeholder="magnet:?xt=urn:btih:…"
          />
        ) : (
          <Field label={en ? '.torrent file' : '.torrent 文件'} name="torrent" wide>
            <input type="file" name="torrent" accept=".torrent,application/x-bittorrent" required />
          </Field>
        )}
        <Input
          name="dir"
          label={en ? 'Download folder (optional)' : '下载目录（可选）'}
          wide
          placeholder={en ? 'Daemon default' : '使用守护进程默认目录'}
        />
        <ErrorBar message={error} />
      </Editor>
    </Modal>
  );
}

function ManagedConfig({
  en,
  defaults,
  close,
  done,
}: {
  en: boolean;
  defaults: { rpc_port?: number; download_dir?: string; binary_path?: string };
  close: () => void;
  done: () => void;
}) {
  return (
    <Modal title={en ? 'Built-in daemon settings' : '内置守护进程设置'} close={close}>
      <Editor
        close={close}
        done={done}
        submit={en ? 'Restart with settings' : '保存并重启'}
        save={async (data) => {
          const port = Number(data.get('rpc_port'));
          const secret = String(data.get('rpc_secret') || '');
          const dir = value(data, 'download_dir');
          const binary = value(data, 'binary_path');
          await admin.aria2.managedAction('restart', {
            ...(Number.isFinite(port) && port > 0 ? { rpc_port: port } : {}),
            ...(secret ? { rpc_secret: secret } : {}),
            ...(dir ? { download_dir: dir } : {}),
            ...(binary ? { binary_path: binary } : {}),
          });
        }}
        message={en ? 'Daemon restarted' : '守护进程已重启'}
      >
        <Input
          name="rpc_port"
          label={en ? 'RPC port' : 'RPC 端口'}
          type="number"
          min={1}
          max={65535}
          defaultValue={defaults.rpc_port ?? ''}
          placeholder="6800"
        />
        <Input
          name="rpc_secret"
          label={en ? 'RPC secret' : 'RPC 密钥'}
          type="password"
          autoComplete="new-password"
          placeholder={en ? 'Leave blank to keep' : '留空保持原值'}
        />
        <Input
          name="download_dir"
          label={en ? 'Download folder' : '下载目录'}
          wide
          defaultValue={defaults.download_dir ?? ''}
          placeholder="/var/lib/meowpan/downloads"
        />
        <Input
          name="binary_path"
          label={en ? 'aria2c path' : 'aria2c 路径'}
          wide
          defaultValue={defaults.binary_path ?? ''}
          placeholder="aria2c"
        />
      </Editor>
    </Modal>
  );
}
