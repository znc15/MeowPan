import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  Copy,
  DownloadCloud,
  Inbox,
  Pause,
  Play,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  ServerOff,
  SlidersHorizontal,
  Trash2,
  UploadCloud,
} from 'lucide-react';
import { ApiError, requestData } from '../../lib/api';
import type {
  QBittorrentAddTaskBody,
  QBittorrentPreferencesDTO,
  QBittorrentStatusCounts,
  QBittorrentStatusDTO,
  QBittorrentTaskAction,
  QBittorrentTaskDTO,
} from '../../lib/types';
import { useApp } from '../../lib/store';
import Pagination, { usePagination } from '../../components/ui/Pagination';
import Select from '../../components/ui/Select';
import { Aria2Skeleton, FormSectionSkeleton } from '../../components/ui/Skeleton';
import { admin, bytes, useResource, value } from './data';
import { Editor, Field, Input } from './forms';
import { isEnglish } from './adminTheme';
import { Badge, ErrorBar, Modal, Table } from './ui';
import './aria2.css';
import './qbittorrent.css';

const nodesBase = '/api/v1/admin/offline-nodes';
type TaskNode = { id: string; name: string; engine: string; enabled: boolean; health: string };
const loadNodes = () => requestData<TaskNode[]>(nodesBase);

type QBFilter = 'all' | 'downloading' | 'seeding' | 'completed' | 'paused' | 'errored';

const diagnostics: Record<string, string> = {
  '该节点尚未配置 Web UI 地址': 'This node has no Web UI URL configured.',
  'qBittorrent 调用失败，请检查 Web API 与授权': 'Check the qBittorrent Web API and credentials.',
  'qBittorrent 登录失败，请检查账号和密码': 'Check the qBittorrent username and password.',
  'qBittorrent 接口版本不匹配': 'Incompatible qBittorrent API version.',
  '无法连接 qBittorrent 节点': 'Could not connect to the qBittorrent node.',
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

function arrayBufferToBase64(buffer: ArrayBuffer): string {
  const bytesArr = new Uint8Array(buffer);
  const chunkSize = 0x8000;
  let binary = '';
  for (let i = 0; i < bytesArr.length; i += chunkSize) {
    binary += String.fromCharCode(...bytesArr.subarray(i, i + chunkSize));
  }
  return btoa(binary);
}

function formatRate(raw: string | number | undefined): string | null {
  if (raw === undefined || raw === null || raw === '') return null;
  const n = Number(raw);
  if (!Number.isFinite(n) || n <= 0) return null;
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' GB/s';
  if (n >= 1e6) return (n / 1e6).toFixed(2) + ' MB/s';
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' KB/s';
  return Math.round(n) + ' B/s';
}

function formatSpeedLimit(raw: number | undefined, en: boolean): string {
  if (raw === undefined || raw === null) return '—';
  if (raw === 0) return en ? 'Unlimited' : '不限速';
  return formatRate(raw) ?? `${raw} B/s`;
}

function formatProgress(progress: number): number {
  if (!Number.isFinite(progress) || progress <= 0) return 0;
  const pct = progress <= 1 ? progress * 100 : progress;
  return Math.min(100, Math.round(pct * 10) / 10);
}

function formatEta(eta: number | undefined, en: boolean): string {
  if (eta === undefined || eta === null || !Number.isFinite(eta) || eta < 0 || eta >= 8640000) {
    return '—';
  }
  if (eta === 0) return '0s';
  const days = Math.floor(eta / 86400);
  const hours = Math.floor((eta % 86400) / 3600);
  const minutes = Math.floor((eta % 3600) / 60);
  const seconds = Math.floor(eta % 60);
  if (days > 0) return en ? `${days}d ${hours}h` : `${days} 天 ${hours} 时`;
  if (hours > 0) return en ? `${hours}h ${minutes}m` : `${hours} 时 ${minutes} 分`;
  if (minutes > 0) return en ? `${minutes}m ${seconds}s` : `${minutes} 分 ${seconds} 秒`;
  return `${seconds}s`;
}

function formatRatio(ratio: number | undefined): string {
  if (ratio === undefined || ratio === null || !Number.isFinite(ratio)) return '—';
  return ratio.toFixed(2);
}

function parseTags(raw: string | undefined): string[] {
  if (!raw) return [];
  return raw
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean);
}

function stateTone(state: string): 'info' | 'success' | 'warn' | 'error' {
  switch (state) {
    case 'seeding':
    case 'completed':
      return 'success';
    case 'paused':
      return 'warn';
    case 'errored':
      return 'error';
    default:
      return 'info';
  }
}

function stateLabel(state: string, en: boolean): string {
  switch (state) {
    case 'downloading':
      return en ? 'Downloading' : '下载中';
    case 'seeding':
      return en ? 'Seeding' : '做种中';
    case 'completed':
      return en ? 'Completed' : '已完成';
    case 'paused':
      return en ? 'Paused' : '已暂停';
    case 'errored':
      return en ? 'Errored' : '异常';
    default:
      return state || (en ? 'Unknown' : '未知');
  }
}

function connStatusMeta(
  connected: boolean,
  connectionStatus: string | undefined,
  en: boolean,
): { tone: 'success' | 'warn' | 'error'; label: string } {
  if (!connected) return { tone: 'error', label: en ? 'Offline' : '离线' };
  switch (connectionStatus) {
    case 'connected':
      return { tone: 'success', label: en ? 'Connected' : '已连接' };
    case 'firewalled':
      return { tone: 'warn', label: en ? 'Firewalled' : '受限' };
    case 'disconnected':
      return { tone: 'error', label: en ? 'Disconnected' : '离线' };
    default:
      return { tone: 'success', label: en ? 'Connected' : '已连接' };
  }
}

function protocolLabel(value: number | undefined, en: boolean): string {
  if (value === 0) return 'TCP + uTP';
  if (value === 1) return en ? 'TCP only' : '仅 TCP';
  if (value === 2) return en ? 'uTP only' : '仅 uTP';
  return '—';
}

function encryptionLabel(value: number | undefined, en: boolean): string {
  if (value === 0) return en ? 'Prefer encryption' : '优先加密';
  if (value === 1) return en ? 'Require encryption' : '强制加密';
  if (value === 2) return en ? 'Disable encryption' : '关闭加密';
  return '—';
}

function boolText(value: boolean | undefined, en: boolean): string {
  if (value === undefined) return '—';
  return value ? (en ? 'On' : '开启') : en ? 'Off' : '关闭';
}

interface PanelSnapshot {
  key: string;
  filter: QBFilter;
  status?: QBittorrentStatusDTO;
  statusError?: unknown;
  tasks?: QBittorrentTaskDTO[];
  counts?: QBittorrentStatusCounts;
  tasksError?: unknown;
  prefs?: QBittorrentPreferencesDTO;
  prefsError?: unknown;
}

async function fetchQBNodeSnapshot(nodeId: string, filter: QBFilter, includePrefs: boolean) {
  const [nextStatus, nextTasks, nextPrefs] = await Promise.allSettled([
    admin.qbStatus(nodeId),
    admin.qbTasks(nodeId, filter),
    includePrefs ? admin.qbPreferences(nodeId) : Promise.resolve(undefined),
  ]);
  const status = nextStatus.status === 'fulfilled' ? nextStatus.value : undefined;
  const statusError = nextStatus.status === 'rejected' ? nextStatus.reason : undefined;
  const connected = Boolean(status?.connected);
  const taskList = nextTasks.status === 'fulfilled' ? nextTasks.value : undefined;
  const tasksError = nextTasks.status === 'rejected' ? nextTasks.reason : undefined;
  return {
    nodeId,
    filter,
    includePrefs,
    status,
    statusError,
    connected,
    taskList,
    tasksError,
    nextPrefs,
  };
}

function mergeQBNodeSnapshot(
  prev: PanelSnapshot | undefined,
  fetched: Awaited<ReturnType<typeof fetchQBNodeSnapshot>>,
): PanelSnapshot {
  const { nodeId, filter, includePrefs, status, statusError, connected, taskList, tasksError } =
    fetched;
  const same = prev?.key === nodeId;
  let prefs = same ? prev.prefs : undefined;
  let prefsError = same ? prev.prefsError : undefined;
  if (includePrefs) {
    if (fetched.nextPrefs.status === 'fulfilled' && fetched.nextPrefs.value !== undefined) {
      prefs = fetched.nextPrefs.value;
      prefsError = undefined;
    } else if (fetched.nextPrefs.status === 'rejected') {
      prefs = undefined;
      prefsError = connected ? fetched.nextPrefs.reason : undefined;
    }
  }
  return {
    key: nodeId,
    filter,
    status,
    statusError,
    tasks: taskList?.items ?? (same && prev.filter === filter ? prev.tasks : []),
    counts: taskList?.counts ?? status?.counts ?? (same ? prev.counts : undefined),
    tasksError: connected ? tasksError : undefined,
    prefs,
    prefsError,
  };
}

export default function QBittorrentPanel({
  active = true,
  onManageNodes,
}: {
  active?: boolean;
  onManageNodes?: () => void;
}) {
  const { state, toast } = useApp();
  const en = isEnglish(state.locale);
  const [nodesVersion, setNodesVersion] = useState(0);
  const [nodesState, setNodesState] = useState<{
    loaded: boolean;
    list: TaskNode[];
    error?: unknown;
  }>({ loaded: false, list: [] });

  const qbNodes = useMemo(
    () => nodesState.list.filter((n) => n.engine === 'qbittorrent'),
    [nodesState.list],
  );
  const [picked, setNodeId] = useState('');
  const [live, setLive] = useState(true);
  const [filter, setFilter] = useState<QBFilter>('all');
  const [panel, setPanel] = useState<PanelSnapshot>();
  const [initialized, setInitialized] = useState(false);
  const [busy, setBusy] = useState('');
  const [creating, setCreating] = useState(false);
  const [editingPrefs, setEditingPrefs] = useState(false);
  const [deletingTask, setDeletingTask] = useState<QBittorrentTaskDTO | null>(null);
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

  const nodeId = nodesState.loaded
    ? (picked && qbNodes.some((n) => n.id === picked)
        ? picked
        : qbNodes.find((n) => n.enabled)?.id || qbNodes[0]?.id) || ''
    : '';

  const applyFetch = async (
    targetNodeId: string,
    targetFilter: QBFilter,
    includePrefs: boolean,
  ) => {
    if (!targetNodeId) return;
    const seq = ++requestSeq.current;
    const fetched = await fetchQBNodeSnapshot(targetNodeId, targetFilter, includePrefs);
    if (!alive.current || requestSeq.current !== seq) return;
    setPanel((prev) => mergeQBNodeSnapshot(prev, fetched));
    setInitialized(true);
  };

  useEffect(() => {
    if (!active || !nodeId) return;
    const seq = ++requestSeq.current;
    void fetchQBNodeSnapshot(nodeId, filter, true).then((fetched) => {
      if (!alive.current || requestSeq.current !== seq) return;
      setPanel((prev) => mergeQBNodeSnapshot(prev, fetched));
      setInitialized(true);
    });
  }, [active, nodeId, filter, revision]);

  useEffect(() => {
    if (!active || !live || !nodeId || !initialized) return;
    const timer = window.setInterval(() => {
      if (document.hidden) return;
      const seq = ++requestSeq.current;
      void fetchQBNodeSnapshot(nodeId, filter, false).then((fetched) => {
        if (!alive.current || requestSeq.current !== seq) return;
        setPanel((prev) => mergeQBNodeSnapshot(prev, fetched));
      });
    }, 5000);
    return () => window.clearInterval(timer);
  }, [active, live, nodeId, filter, initialized]);

  const currentItems = panel?.key === nodeId ? (panel.tasks ?? []) : [];

  async function runAction(
    key: string,
    actionFn: () => Promise<unknown>,
    successMsg: string,
    includePrefs = false,
  ) {
    setBusy(key);
    try {
      await actionFn();
      toast(successMsg, 'success');
      await applyFetch(nodeId, filter, includePrefs);
    } catch (e) {
      toast(reasonText(e, en), 'error');
    } finally {
      setBusy('');
    }
  }

  const nodeOptions = Object.fromEntries(
    qbNodes.map((n) => [n.id, n.name + (!n.enabled ? (en ? ' (disabled)' : '（已停用）') : '')]),
  );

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

  if (qbNodes.length === 0) {
    return (
      <div className="aria2" data-qb-panel>
        <div className="qb-empty-card">
          <div className="aria2-empty">
            <span className="aria2-empty-icon" aria-hidden="true">
              <ServerOff size={24} />
            </span>
            <p>{en ? 'No qBittorrent nodes configured' : '尚未配置 qBittorrent 下载节点'}</p>
            {onManageNodes && (
              <button
                type="button"
                className="adm-primary aria2-btn-compact"
                data-qb-go-nodes
                onClick={onManageNodes}
              >
                <Plus size={14} />
                {en ? 'Add in Download nodes' : '前往下载节点添加'}
              </button>
            )}
          </div>
        </div>
      </div>
    );
  }

  if (!initialized) {
    return <Aria2Skeleton label={en ? 'Loading' : '加载中'} />;
  }

  const info = panel?.key === nodeId ? panel.status : undefined;
  const connected = Boolean(info?.connected);
  const counts = panel?.key === nodeId ? (panel.counts ?? info?.counts) : undefined;
  const currentPrefs = panel?.key === nodeId ? panel.prefs : undefined;
  const prefsError =
    connected && panel?.key === nodeId && panel.prefsError !== undefined
      ? reasonText(panel.prefsError, en)
      : undefined;
  const connBadge = connStatusMeta(connected, info?.connection_status, en);

  const statusError =
    panel?.key === nodeId && panel.statusError !== undefined
      ? reasonText(panel.statusError, en)
      : info && !connected && info.error
        ? reasonText(info.error, en)
        : undefined;
  const tasksError =
    connected && panel?.key === nodeId && panel.tasksError !== undefined
      ? reasonText(panel.tasksError, en)
      : undefined;

  const activeCount = counts !== undefined ? counts.downloading + counts.seeding : undefined;

  const filterChips: [QBFilter, string, number | null][] = [
    ['all', en ? 'All' : '全部', counts ? counts.all : null],
    ['downloading', en ? 'Downloading' : '下载中', counts ? counts.downloading : null],
    ['seeding', en ? 'Seeding' : '做种中', counts ? counts.seeding : null],
    ['completed', en ? 'Completed' : '已完成', counts ? counts.completed : null],
    ['paused', en ? 'Paused' : '已暂停', counts ? counts.paused : null],
    ['errored', en ? 'Errored' : '异常', counts ? counts.errored : null],
  ];

  const handleControl = (task: QBittorrentTaskDTO, action: QBittorrentTaskAction) => {
    if (action === 'remove') {
      setDeletingTask(task);
      return;
    }
    const labels: Record<Exclude<QBittorrentTaskAction, 'remove'>, [string, string]> = {
      pause: ['已暂停种子', 'Torrent paused'],
      resume: ['已继续种子', 'Torrent resumed'],
      recheck: ['已开始强制校验', 'Recheck started'],
      reannounce: ['已重新汇报 Tracker', 'Tracker reannounce triggered'],
    };
    const [zhMsg, enMsg] = labels[action];
    void runAction(
      `${task.hash}:${action}`,
      () => admin.qbControlTask(nodeId, task.hash, action),
      en ? enMsg : zhMsg,
    );
  };

  return (
    <div className="aria2" data-qb-panel>
      {/* 1. Top Control Bar */}
      <div className="aria2-bar">
        <div className="aria2-bar-left">
          <div className="aria2-node-select">
            <Select
              label={en ? 'qBittorrent node' : 'qBittorrent 节点'}
              value={nodeId}
              options={nodeOptions}
              onChange={(next) => {
                setNodeId(next);
                setFilter('all');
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
            onClick={() => setRevision((n) => n + 1)}
          >
            <RefreshCw size={16} />
          </button>
          <button
            type="button"
            className="adm-primary aria2-btn-compact"
            data-qb-add-btn
            disabled={!connected || !!busy}
            onClick={() => setCreating(true)}
          >
            <Plus size={15} />
            {en ? 'Add torrent / magnet' : '添加种子 / 磁力'}
          </button>
        </div>
      </div>

      <ErrorBar
        message={nodesState.error !== undefined ? reasonText(nodesState.error, en) : undefined}
        retry={() => setNodesVersion((n) => n + 1)}
      />
      <ErrorBar message={statusError || tasksError} retry={() => setRevision((n) => n + 1)} />

      {/* 2. Live Stats 6-KPI Grid */}
      <div className="aria2-metrics" data-qb-metrics>
        <div>
          <small>{en ? 'qBittorrent version' : 'qBittorrent 版本'}</small>
          <strong>{connected ? info?.version || '—' : en ? 'Offline' : '离线'}</strong>
          <span className="qb-metric-sub">
            {connected
              ? info?.api_version
                ? `API ${info.api_version} / ${connBadge.label}`
                : connBadge.label
              : '—'}
          </span>
        </div>
        <div>
          <small>{en ? 'DHT nodes' : 'DHT 节点数'}</small>
          <strong>{connected && info?.dht_nodes !== undefined ? info.dht_nodes : '—'}</strong>
          <span className="qb-metric-sub">
            {connected ? connBadge.label : en ? 'Disconnected' : '未连接'}
          </span>
        </div>
        <div>
          <small>{en ? 'Download speed' : '下载速度'}</small>
          <strong>{connected ? (formatRate(info?.download_speed_bps) ?? '0 B/s') : '—'}</strong>
          <span className="qb-metric-sub">
            {connected
              ? (en ? 'Session ' : '本次 ') +
                bytes(info?.session_downloaded_bytes ?? '0', state.locale)
              : '—'}
          </span>
        </div>
        <div>
          <small>{en ? 'Upload speed' : '上传速度'}</small>
          <strong>{connected ? (formatRate(info?.upload_speed_bps) ?? '0 B/s') : '—'}</strong>
          <span className="qb-metric-sub">
            {connected
              ? (en ? 'Session ' : '本次 ') +
                bytes(info?.session_uploaded_bytes ?? '0', state.locale)
              : '—'}
          </span>
        </div>
        <div>
          <small>{en ? 'Active / Seeding' : '活跃 / 做种'}</small>
          <strong>{connected && activeCount !== undefined ? activeCount : '—'}</strong>
          <span className="qb-metric-sub">
            {connected && counts
              ? en
                ? `DL ${counts.downloading} / Seed ${counts.seeding}`
                : `下载 ${counts.downloading} / 做种 ${counts.seeding}`
              : '—'}
          </span>
        </div>
        <div>
          <small>{en ? 'Paused / Errored' : '暂停 / 异常'}</small>
          <strong>{connected && counts ? counts.paused : '—'}</strong>
          <span className="qb-metric-sub">
            {connected && counts
              ? en
                ? `Done ${counts.completed} / Error ${counts.errored}`
                : `完成 ${counts.completed} / 异常 ${counts.errored}`
              : '—'}
          </span>
        </div>
      </div>

      {/* 3. Torrent Tasks Card */}
      <section className="aria2-card" data-qb-tasks>
        <div className="aria2-card-head mp-hairline-b">
          <div className="aria2-seg" role="group" aria-label={en ? 'Torrent filter' : '任务筛选'}>
            {filterChips.map(([key, label, count]) => (
              <button
                key={key}
                type="button"
                data-qb-filter={key}
                aria-pressed={filter === key}
                onClick={() => setFilter(key)}
              >
                <span>{label}</span>
                {connected && count !== null && <span className="aria2-seg-count">{count}</span>}
              </button>
            ))}
          </div>
          <button
            type="button"
            className="adm-secondary aria2-btn-compact"
            disabled={!connected || !!busy}
            onClick={() => setRevision((n) => n + 1)}
          >
            <RefreshCw size={14} />
            {en ? 'Refresh' : '刷新'}
          </button>
        </div>

        {!connected ? (
          <div className="aria2-empty">
            <span className="aria2-empty-icon" aria-hidden="true">
              <ServerOff size={24} />
            </span>
            <p>{en ? 'Node disconnected' : '节点未连接'}</p>
            <button
              type="button"
              className="adm-secondary aria2-btn-compact"
              disabled={!!busy}
              onClick={() => setRevision((n) => n + 1)}
            >
              <RefreshCw size={14} />
              {en ? 'Retry connection' : '重试连接'}
            </button>
          </div>
        ) : currentItems.length > 0 ? (
          <QBTasksTable
            items={currentItems}
            resetKey={`${nodeId}:${filter}`}
            locale={state.locale}
            en={en}
            busy={Boolean(busy)}
            onControl={handleControl}
          />
        ) : (
          <div className="aria2-empty">
            <span className="aria2-empty-icon" aria-hidden="true">
              <Inbox size={24} />
            </span>
            <p>{en ? 'No torrents match this filter' : '暂无种子任务'}</p>
          </div>
        )}
      </section>

      {/* 4. Preferences & BT Trackers Card */}
      <section className="aria2-options" data-qb-preferences>
        <div className="aria2-card-head mp-hairline-b">
          <h2>{en ? 'Preferences & BT Trackers' : '参数与 Tracker 设置'}</h2>
          <button
            type="button"
            className="adm-secondary aria2-btn-compact"
            data-qb-edit-prefs
            disabled={!nodeId || !connected}
            onClick={() => setEditingPrefs(true)}
          >
            <SlidersHorizontal size={14} />
            {en ? 'Edit preferences' : '编辑参数'}
          </button>
        </div>
        <QBPreferencesGrid
          nodeId={nodeId}
          connected={connected}
          prefs={currentPrefs}
          prefsError={prefsError}
          onRetry={() => void applyFetch(nodeId, filter, true)}
          en={en}
        />
      </section>

      {creating && (
        <AddQBTaskModal
          nodeId={nodeId}
          en={en}
          close={() => setCreating(false)}
          done={() => {
            setCreating(false);
            void applyFetch(nodeId, filter, false);
          }}
        />
      )}

      {deletingTask && (
        <DeleteQBTaskModal
          nodeId={nodeId}
          task={deletingTask}
          en={en}
          close={() => setDeletingTask(null)}
          done={() => {
            setDeletingTask(null);
            void applyFetch(nodeId, filter, false);
          }}
        />
      )}

      {editingPrefs && (
        <QBPreferencesModal
          nodeId={nodeId}
          initialPrefs={currentPrefs}
          en={en}
          close={() => setEditingPrefs(false)}
          done={(updated) => {
            setEditingPrefs(false);
            if (updated) {
              setPanel((prev) =>
                prev?.key === nodeId ? { ...prev, prefs: updated, prefsError: undefined } : prev,
              );
            } else {
              void applyFetch(nodeId, filter, true);
            }
          }}
        />
      )}
    </div>
  );
}

function QBTasksTable({
  items,
  resetKey,
  locale,
  en,
  busy,
  onControl,
}: {
  items: QBittorrentTaskDTO[];
  resetKey: string;
  locale: Parameters<typeof bytes>[1];
  en: boolean;
  busy: boolean;
  onControl: (task: QBittorrentTaskDTO, action: QBittorrentTaskAction) => void;
}) {
  const pagedTasks = usePagination(items, 15, resetKey);
  return (
    <div className="aria2-tasks qb-tasks">
      <Table
        head={[
          en ? 'Torrent' : '种子名称',
          en ? 'Progress' : '进度',
          en ? 'Completed / Size' : '已完成 / 大小',
          en ? 'Speed' : '下载 / 上传',
          en ? 'Seeds / Peers' : '做种 / 连接',
          en ? 'Ratio / ETA' : '分享率 / ETA',
          en ? 'Actions' : '操作',
        ]}
        page={pagedTasks.page}
      >
        {pagedTasks.items.map((task) => {
          const pct = formatProgress(task.progress);
          const tags = parseTags(task.tags);
          const isPausedOrErrored = task.state === 'paused' || task.state === 'errored';
          return (
            <tr key={task.hash} data-qb-row={task.hash}>
              <td className="qb-name">
                <strong title={task.name || task.hash}>{task.name || task.hash}</strong>
                <div className="qb-meta-row">
                  <Badge tone={stateTone(task.state)}>{stateLabel(task.state, en)}</Badge>
                  <span className="qb-hash" title={task.hash}>
                    {task.hash.slice(0, 12)}
                  </span>
                  {task.category && (
                    <span className="qb-tag qb-tag-cat" title={task.category}>
                      {task.category}
                    </span>
                  )}
                  {tags.map((tag) => (
                    <span key={tag} className="qb-tag" title={tag}>
                      {tag}
                    </span>
                  ))}
                </div>
              </td>
              <td>
                <div className="adm-meter">
                  <span>{pct}%</span>
                  <progress
                    value={pct}
                    max={100}
                    aria-label={en ? 'Torrent progress' : '种子进度'}
                  />
                </div>
              </td>
              <td className="aria2-numbers">
                <span>{bytes(task.completed, locale)}</span>
                <small>/ {bytes(task.size, locale)}</small>
              </td>
              <td className="aria2-numbers">
                <span>{formatRate(task.download_speed_bps) ?? '0 B/s'}</span>
                <small>
                  <UploadCloud size={12} aria-hidden="true" />
                  {formatRate(task.upload_speed_bps) ?? '0 B/s'}
                </small>
              </td>
              <td className="aria2-numbers">
                <span>
                  {task.num_seeds} ({task.num_complete})
                </span>
                <small>
                  {en ? 'Peers ' : '连接 '}
                  {task.num_leechs}
                </small>
              </td>
              <td className="aria2-numbers">
                <span>{formatRatio(task.ratio)}</span>
                <small>{formatEta(task.eta, en)}</small>
              </td>
              <td>
                <div className="adm-row aria2-row-actions">
                  {isPausedOrErrored ? (
                    <button
                      type="button"
                      className="adm-icon"
                      title={en ? 'Resume' : '继续'}
                      aria-label={en ? 'Resume torrent' : '继续'}
                      disabled={busy}
                      onClick={() => onControl(task, 'resume')}
                    >
                      <Play size={15} />
                    </button>
                  ) : (
                    <button
                      type="button"
                      className="adm-icon"
                      title={en ? 'Pause' : '暂停'}
                      aria-label={en ? 'Pause torrent' : '暂停'}
                      disabled={busy}
                      onClick={() => onControl(task, 'pause')}
                    >
                      <Pause size={15} />
                    </button>
                  )}
                  <button
                    type="button"
                    className="adm-icon"
                    title={en ? 'Recheck' : '校验'}
                    aria-label={en ? 'Recheck torrent' : '校验'}
                    disabled={busy}
                    onClick={() => onControl(task, 'recheck')}
                  >
                    <RotateCcw size={15} />
                  </button>
                  <button
                    type="button"
                    className="adm-icon"
                    title={en ? 'Reannounce' : '汇报'}
                    aria-label={en ? 'Reannounce tracker' : '汇报'}
                    disabled={busy}
                    onClick={() => onControl(task, 'reannounce')}
                  >
                    <Radio size={15} />
                  </button>
                  <button
                    type="button"
                    className="adm-icon"
                    title={en ? 'Delete' : '删除'}
                    aria-label={en ? 'Delete torrent' : '删除'}
                    data-qb-delete={task.hash}
                    disabled={busy}
                    onClick={() => onControl(task, 'remove')}
                  >
                    <Trash2 size={15} />
                  </button>
                </div>
              </td>
            </tr>
          );
        })}
      </Table>
      {pagedTasks.pages > 1 && (
        <div className="qb-tasks-pager mp-hairline-t">
          <Pagination
            page={pagedTasks.page}
            pages={pagedTasks.pages}
            total={pagedTasks.total}
            onChange={pagedTasks.setPage}
          />
        </div>
      )}
    </div>
  );
}

function QBPreferencesGrid({
  nodeId,
  connected,
  prefs,
  prefsError,
  onRetry,
  en,
}: {
  nodeId: string;
  connected: boolean;
  prefs?: QBittorrentPreferencesDTO;
  prefsError?: string;
  onRetry: () => void;
  en: boolean;
}) {
  const { toast } = useApp();
  const rawTrackers = connected ? (prefs?.add_trackers ?? '') : '';
  const trackers = useMemo(() => parseTrackers(rawTrackers), [rawTrackers]);
  const paged = usePagination(trackers, 10, `${nodeId}:${rawTrackers}`);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const copyTimer = useRef<number | undefined>(undefined);

  useEffect(() => () => window.clearTimeout(copyTimer.current), []);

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

  const p = connected ? prefs : undefined;
  const cells: Array<{ label: string; value: string; full?: boolean }> = [
    {
      label: en ? 'Default save path' : '默认保存目录',
      value: p?.save_path || '—',
      full: true,
    },
    {
      label: en ? 'Listening port' : '监听端口',
      value: p?.listen_port !== undefined ? String(p.listen_port) : '—',
    },
    {
      label: en ? 'BT protocol' : 'BT 协议',
      value: protocolLabel(p?.bittorrent_protocol, en),
    },
    {
      label: en ? 'Encryption' : '加密模式',
      value: encryptionLabel(p?.encryption, en),
    },
    {
      label: 'DHT / PEX / LSD',
      value: p ? `${boolText(p.dht, en)} / ${boolText(p.pex, en)} / ${boolText(p.lsd, en)}` : '—',
    },
    {
      label: en ? 'Global download limit' : '全局下载限速',
      value: formatSpeedLimit(p?.dl_limit, en),
    },
    {
      label: en ? 'Global upload limit' : '全局上传限速',
      value: formatSpeedLimit(p?.up_limit, en),
    },
    {
      label: en ? 'Max connections' : '最大连接数',
      value: p?.max_connec !== undefined ? String(p.max_connec) : '—',
    },
    {
      label: en ? 'Max connections / torrent' : '单种连接数',
      value: p?.max_connec_per_torrent !== undefined ? String(p.max_connec_per_torrent) : '—',
    },
    {
      label: en ? 'Max active downloads' : '最大同时下载数',
      value: p?.max_active_downloads !== undefined ? String(p.max_active_downloads) : '—',
    },
    {
      label: en ? 'Max active torrents' : '最大活跃种子数',
      value: p?.max_active_torrents !== undefined ? String(p.max_active_torrents) : '—',
    },
    {
      label: en ? 'Max share ratio' : '做种分享率上限',
      value: !p
        ? '—'
        : p.max_ratio_enabled
          ? p.max_ratio !== undefined
            ? String(p.max_ratio)
            : '—'
          : en
            ? 'No limit'
            : '不限制',
    },
    {
      label: en ? 'Max seeding time' : '做种时间上限',
      value: !p
        ? '—'
        : p.max_seeding_time_enabled
          ? p.max_seeding_time !== undefined
            ? en
              ? `${p.max_seeding_time} min`
              : `${p.max_seeding_time} 分钟`
            : '—'
          : en
            ? 'No limit'
            : '不限制',
    },
  ];

  return (
    <div className="aria2-options-body">
      <div className="aria2-option-grid">
        {cells.map((cell) => (
          <div key={cell.label} className={cell.full ? 'aria2-option-full' : undefined}>
            <small>{cell.label}</small>
            <strong title={cell.value !== '—' ? cell.value : undefined}>{cell.value}</strong>
          </div>
        ))}
      </div>

      <div className="aria2-tracker-section mp-hairline-t" data-qb-trackers>
        <div className="aria2-tracker-head">
          <div className="aria2-tracker-title">
            <h3>{en ? 'Auto-append BT Trackers' : '自动附加 BT Tracker'}</h3>
            {connected && p && (
              <Badge tone={p.add_trackers_enabled ? 'success' : 'warn'}>
                {p.add_trackers_enabled ? (en ? 'Enabled' : '已开启') : en ? 'Disabled' : '未启用'}
              </Badge>
            )}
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

      {connected && <ErrorBar message={prefsError} retry={onRetry} />}
    </div>
  );
}

interface TrackerRowItem {
  id: number;
  value: string;
}

function QBTrackerEditor({ initial, en }: { initial: string; en: boolean }) {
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
  const serialized = normalizedList.join('\n');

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
    <div className="wide aria2-tracker-editor" data-qb-tracker-editor>
      <input type="hidden" name="add_trackers" value={serialized} />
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

function QBPreferencesModal({
  nodeId,
  initialPrefs,
  en,
  close,
  done,
}: {
  nodeId: string;
  initialPrefs?: QBittorrentPreferencesDTO;
  en: boolean;
  close: () => void;
  done: (updated?: QBittorrentPreferencesDTO) => void;
}) {
  const { toast } = useApp();
  const [saved, setSaved] = useState<QBittorrentPreferencesDTO>();
  const savedRef = useRef<QBittorrentPreferencesDTO | undefined>(undefined);
  const load = useCallback(
    () =>
      initialPrefs !== undefined ? Promise.resolve(initialPrefs) : admin.qbPreferences(nodeId),
    [nodeId, initialPrefs],
  );
  const resource = useResource<QBittorrentPreferencesDTO>(load);
  const values = saved ?? initialPrefs ?? resource.data;

  return (
    <Modal title={en ? 'qBittorrent preferences' : 'qBittorrent 参数设置'} close={close}>
      {values === undefined ? (
        resource.error ? (
          <ErrorBar message={resource.error} retry={resource.reload} />
        ) : (
          <FormSectionSkeleton
            sections={1}
            fieldsPerSection={6}
            label={en ? 'Loading' : '加载中'}
          />
        )
      ) : (
        <QBPreferencesForm
          values={values}
          en={en}
          close={close}
          done={() => done(savedRef.current)}
          onSave={async (delta) => {
            if (!Object.keys(delta).length) {
              toast(en ? 'No changes to save' : '参数未更改');
              return false;
            }
            const updated = await admin.qbUpdatePreferences(nodeId, delta);
            savedRef.current = updated;
            setSaved(updated);
            return updated;
          }}
        />
      )}
    </Modal>
  );
}

function QBPreferencesForm({
  values,
  en,
  close,
  done,
  onSave,
}: {
  values: QBittorrentPreferencesDTO;
  en: boolean;
  close: () => void;
  done: () => void;
  onSave: (delta: Partial<QBittorrentPreferencesDTO>) => Promise<unknown>;
}) {
  const [protocol, setProtocol] = useState(String(values.bittorrent_protocol ?? 0));
  const [encryption, setEncryption] = useState(String(values.encryption ?? 0));
  const [dht, setDht] = useState(Boolean(values.dht));
  const [pex, setPex] = useState(Boolean(values.pex));
  const [lsd, setLsd] = useState(Boolean(values.lsd));
  const [maxRatioEnabled, setMaxRatioEnabled] = useState(Boolean(values.max_ratio_enabled));
  const [maxSeedingTimeEnabled, setMaxSeedingTimeEnabled] = useState(
    Boolean(values.max_seeding_time_enabled),
  );
  const [addTrackersEnabled, setAddTrackersEnabled] = useState(
    Boolean(values.add_trackers_enabled),
  );

  return (
    <Editor
      close={close}
      done={done}
      submit={en ? 'Save preferences' : '保存参数'}
      message={en ? 'Preferences updated' : '参数已更新'}
      save={async (data) => {
        const delta: Partial<QBittorrentPreferencesDTO> = {};
        const savePath = value(data, 'save_path');
        if (savePath && savePath !== (values.save_path ?? '')) delta.save_path = savePath;

        const setInt = (key: keyof QBittorrentPreferencesDTO) => {
          const raw = value(data, key);
          if (raw === '') return;
          const num = Number(raw);
          if (!Number.isInteger(num)) return;
          if (num !== values[key]) {
            (delta as Record<string, number>)[key] = num;
          }
        };

        setInt('listen_port');
        setInt('dl_limit');
        setInt('up_limit');
        setInt('max_connec');
        setInt('max_connec_per_torrent');
        setInt('max_uploads');
        setInt('max_active_downloads');
        setInt('max_active_uploads');
        setInt('max_active_torrents');
        setInt('max_seeding_time');

        const nextProto = Number(protocol);
        if (nextProto !== (values.bittorrent_protocol ?? 0)) delta.bittorrent_protocol = nextProto;
        const nextEnc = Number(encryption);
        if (nextEnc !== (values.encryption ?? 0)) delta.encryption = nextEnc;

        if (dht !== Boolean(values.dht)) delta.dht = dht;
        if (pex !== Boolean(values.pex)) delta.pex = pex;
        if (lsd !== Boolean(values.lsd)) delta.lsd = lsd;
        if (maxRatioEnabled !== Boolean(values.max_ratio_enabled)) {
          delta.max_ratio_enabled = maxRatioEnabled;
        }
        const rawRatio = value(data, 'max_ratio');
        if (rawRatio !== '') {
          const ratioNum = Number(rawRatio);
          if (Number.isFinite(ratioNum) && ratioNum !== values.max_ratio) {
            delta.max_ratio = ratioNum;
          }
        }
        if (maxSeedingTimeEnabled !== Boolean(values.max_seeding_time_enabled)) {
          delta.max_seeding_time_enabled = maxSeedingTimeEnabled;
        }
        if (addTrackersEnabled !== Boolean(values.add_trackers_enabled)) {
          delta.add_trackers_enabled = addTrackersEnabled;
        }
        const nextTrackers = parseTrackers(String(data.get('add_trackers') ?? '')).join('\n');
        const prevTrackers = parseTrackers(values.add_trackers ?? '').join('\n');
        if (nextTrackers !== prevTrackers) delta.add_trackers = nextTrackers;

        return onSave(delta);
      }}
    >
      <Input
        name="save_path"
        label={en ? 'Default save path' : '默认保存目录'}
        wide
        defaultValue={values.save_path ?? ''}
        placeholder="/downloads"
      />
      <Input
        name="listen_port"
        type="number"
        min={1024}
        max={65535}
        label={en ? 'Listening port (1024 to 65535)' : '监听端口'}
        defaultValue={values.listen_port ?? ''}
      />
      <Field name="bittorrent_protocol" label={en ? 'BT protocol' : 'BT 协议'}>
        <Select
          name="bittorrent_protocol"
          label={en ? 'BT protocol' : 'BT 协议'}
          value={protocol}
          options={{
            '0': 'TCP + uTP',
            '1': en ? 'TCP only' : '仅 TCP',
            '2': en ? 'uTP only' : '仅 uTP',
          }}
          onChange={setProtocol}
        />
      </Field>
      <Field name="encryption" label={en ? 'Encryption mode' : '加密模式'}>
        <Select
          name="encryption"
          label={en ? 'Encryption mode' : '加密模式'}
          value={encryption}
          options={{
            '0': en ? 'Prefer encryption' : '优先加密',
            '1': en ? 'Require encryption' : '强制加密',
            '2': en ? 'Disable encryption' : '关闭加密',
          }}
          onChange={setEncryption}
        />
      </Field>
      <div className="wide qb-pref-switches">
        <label className="adm-check">
          <input
            type="checkbox"
            className="md-switch"
            checked={dht}
            onChange={(e) => setDht(e.target.checked)}
          />
          DHT
        </label>
        <label className="adm-check">
          <input
            type="checkbox"
            className="md-switch"
            checked={pex}
            onChange={(e) => setPex(e.target.checked)}
          />
          PEX
        </label>
        <label className="adm-check">
          <input
            type="checkbox"
            className="md-switch"
            checked={lsd}
            onChange={(e) => setLsd(e.target.checked)}
          />
          LSD
        </label>
      </div>

      <h3 className="wide qb-pref-section-title mp-hairline-t">
        {en ? 'Speed & connections' : '限速与连接'}
      </h3>
      <Input
        name="dl_limit"
        type="number"
        min={0}
        label={en ? 'Global download limit (B/s, 0 unlimited)' : '全局下载限速（B/s，0 不限速）'}
        defaultValue={values.dl_limit ?? 0}
      />
      <Input
        name="up_limit"
        type="number"
        min={0}
        label={en ? 'Global upload limit (B/s, 0 unlimited)' : '全局上传限速（B/s，0 不限速）'}
        defaultValue={values.up_limit ?? 0}
      />
      <Input
        name="max_connec"
        type="number"
        min={0}
        max={100000}
        label={en ? 'Max global connections' : '最大连接数'}
        defaultValue={values.max_connec ?? ''}
      />
      <Input
        name="max_connec_per_torrent"
        type="number"
        min={0}
        max={100000}
        label={en ? 'Max connections per torrent' : '单种连接数'}
        defaultValue={values.max_connec_per_torrent ?? ''}
      />
      <Input
        name="max_active_downloads"
        type="number"
        min={0}
        max={10000}
        label={en ? 'Max active downloads' : '最大同时下载数'}
        defaultValue={values.max_active_downloads ?? ''}
      />
      <Input
        name="max_active_torrents"
        type="number"
        min={0}
        max={10000}
        label={en ? 'Max active torrents' : '最大活跃种子数'}
        defaultValue={values.max_active_torrents ?? ''}
      />
      <Input
        name="max_active_uploads"
        type="number"
        min={0}
        max={10000}
        label={en ? 'Max active uploads' : '最大同时上传数'}
        defaultValue={values.max_active_uploads ?? ''}
      />
      <Input
        name="max_uploads"
        type="number"
        min={0}
        max={100000}
        label={en ? 'Global upload slots' : '全局上传通道数'}
        defaultValue={values.max_uploads ?? ''}
      />

      <h3 className="wide qb-pref-section-title mp-hairline-t">
        {en ? 'Seeding limits' : '做种限制'}
      </h3>
      <div className="wide qb-pref-pair">
        <label className="adm-check">
          <input
            type="checkbox"
            className="md-switch"
            checked={maxRatioEnabled}
            onChange={(e) => setMaxRatioEnabled(e.target.checked)}
          />
          {en ? 'Limit share ratio' : '限制做种分享率'}
        </label>
        <Input
          name="max_ratio"
          type="number"
          min={0}
          max={1000}
          step={0.1}
          disabled={!maxRatioEnabled}
          label={en ? 'Max share ratio' : '分享率上限'}
          defaultValue={values.max_ratio ?? 1}
        />
      </div>
      <div className="wide qb-pref-pair">
        <label className="adm-check">
          <input
            type="checkbox"
            className="md-switch"
            checked={maxSeedingTimeEnabled}
            onChange={(e) => setMaxSeedingTimeEnabled(e.target.checked)}
          />
          {en ? 'Limit seeding time' : '限制做种时间'}
        </label>
        <Input
          name="max_seeding_time"
          type="number"
          min={0}
          max={5256000}
          disabled={!maxSeedingTimeEnabled}
          label={en ? 'Max seeding time (minutes)' : '做种时间上限（分钟）'}
          defaultValue={values.max_seeding_time ?? 1440}
        />
      </div>

      <h3 className="wide qb-pref-section-title mp-hairline-t">
        {en ? 'Tracker automation' : 'Tracker 自动附加'}
      </h3>
      <label className="adm-check wide">
        <input
          type="checkbox"
          className="md-switch"
          checked={addTrackersEnabled}
          onChange={(e) => setAddTrackersEnabled(e.target.checked)}
        />
        {en ? 'Automatically append these trackers to new torrents' : '自动附加 Tracker'}
      </label>
      <QBTrackerEditor initial={values.add_trackers ?? ''} en={en} />
    </Editor>
  );
}

function AddQBTaskModal({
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
  const [mode, setMode] = useState<'uri' | 'torrent'>('uri');
  const [paused, setPaused] = useState(false);
  const [error, setError] = useState('');

  return (
    <Modal title={en ? 'Add torrent / magnet' : '添加种子 / 磁力'} close={close}>
      <div
        className="aria2-seg aria2-modal-seg"
        role="group"
        aria-label={en ? 'Source' : '任务来源'}
      >
        <button type="button" aria-pressed={mode === 'uri'} onClick={() => setMode('uri')}>
          <DownloadCloud size={15} />
          {en ? 'Magnet / URL' : '磁力 / URL'}
        </button>
        <button type="button" aria-pressed={mode === 'torrent'} onClick={() => setMode('torrent')}>
          {en ? '.torrent file' : '.torrent 文件'}
        </button>
      </div>
      <Editor
        close={close}
        done={done}
        submit={en ? 'Add task' : '添加任务'}
        message=""
        save={async (data) => {
          setError('');
          const savepath = value(data, 'savepath');
          const tags = value(data, 'tags');
          const category = value(data, 'category');
          const body: QBittorrentAddTaskBody = {
            ...(savepath ? { savepath } : {}),
            ...(tags ? { tags } : {}),
            ...(category ? { category } : {}),
            ...(paused ? { paused: true } : {}),
          };
          try {
            if (mode === 'torrent') {
              const file = data.get('torrent');
              if (!(file instanceof File) || !file.size) {
                setError(en ? 'Choose a .torrent file.' : '请选择 .torrent 文件');
                return false;
              }
              body.torrent = arrayBufferToBase64(await file.arrayBuffer());
            } else {
              const uri = value(data, 'uri');
              if (!uri) {
                setError(en ? 'Enter a magnet link or HTTP(S) URL.' : '请填写磁力链接或下载地址');
                return false;
              }
              body.uri = uri;
            }
            await admin.qbAddTask(nodeId, body);
          } catch (e) {
            const msg = reasonText(e, en);
            setError(msg);
            toast(msg, 'error');
            return false;
          }
          toast(en ? 'Torrent added' : '已添加到 qBittorrent', 'success');
        }}
      >
        {mode === 'uri' ? (
          <Field name="uri" label={en ? 'Magnet link or torrent URL' : '磁力链接或种子 URL'} wide>
            <textarea
              name="uri"
              className="qb-add-textarea"
              required
              placeholder="magnet:?xt=urn:btih:…"
            />
          </Field>
        ) : (
          <Field name="torrent" label={en ? '.torrent file' : '.torrent 文件'} wide>
            <input type="file" name="torrent" accept=".torrent,application/x-bittorrent" required />
          </Field>
        )}
        <Input
          name="savepath"
          label={en ? 'Save path (optional)' : '保存目录（可选）'}
          wide
          placeholder={en ? 'Client default save path' : '留空使用客户端默认保存目录'}
        />
        <Input
          name="tags"
          label={en ? 'Tags (optional)' : '标签（可选）'}
          placeholder={en ? 'tag1, tag2' : '多个标签用逗号分隔'}
        />
        <Input
          name="category"
          label={en ? 'Category (optional)' : '分类（可选）'}
          placeholder={en ? 'movies' : '分类名称'}
        />
        <label className="adm-check wide">
          <input
            type="checkbox"
            className="md-switch"
            name="paused"
            checked={paused}
            onChange={(e) => setPaused(e.target.checked)}
          />
          {en ? 'Add in paused state' : '添加后保持暂停'}
        </label>
        <ErrorBar message={error} />
      </Editor>
    </Modal>
  );
}

function DeleteQBTaskModal({
  nodeId,
  task,
  en,
  close,
  done,
}: {
  nodeId: string;
  task: QBittorrentTaskDTO;
  en: boolean;
  close: () => void;
  done: () => void;
}) {
  const { toast } = useApp();
  const [deleteFiles, setDeleteFiles] = useState(false);
  const [busy, setBusy] = useState(false);

  async function confirmDelete() {
    if (busy) return;
    setBusy(true);
    try {
      await admin.qbControlTask(nodeId, task.hash, 'remove', { delete_files: deleteFiles });
      toast(
        deleteFiles
          ? en
            ? 'Torrent and files deleted'
            : '已删除种子及磁盘文件'
          : en
            ? 'Torrent removed'
            : '已移除种子任务',
        'success',
      );
      done();
    } catch (e) {
      toast(reasonText(e, en), 'error');
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={en ? 'Delete torrent' : '删除种子'} close={close} busy={busy}>
      <div className="qb-delete-body">
        <p className="qb-delete-target">
          {en
            ? `Remove “${task.name || task.hash}”?`
            : `确定删除种子「${task.name || task.hash}」？`}
        </p>
        <label className="qb-delete-check" data-danger={deleteFiles ? 'true' : undefined}>
          <input
            type="checkbox"
            name="delete_files"
            checked={deleteFiles}
            disabled={busy}
            onChange={(e) => setDeleteFiles(e.target.checked)}
          />
          <span>{en ? 'Also delete files on disk' : '同时删除磁盘文件'}</span>
        </label>
      </div>
      <footer>
        <button type="button" className="adm-secondary" disabled={busy} onClick={close}>
          {en ? 'Cancel' : '取消'}
        </button>
        <button
          type="button"
          className="adm-danger"
          data-qb-confirm-delete
          disabled={busy}
          onClick={() => void confirmDelete()}
        >
          {busy ? (en ? 'Deleting…' : '删除中…') : en ? 'Delete' : '确认删除'}
        </button>
      </footer>
    </Modal>
  );
}
