import { useEffect, useMemo, useRef, useState } from 'react';
import { Plus, RefreshCw, Search } from 'lucide-react';
import { ApiError, requestData, requestRaw, type AdminGroup, type AdminJob } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import { formatError } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import { taskNames } from '../../lib/resources';
import { transferInfo, transferNamesEn } from '../../lib/transferJob';
import { useJobAction } from '../../lib/useJobAction';
import Picker from '../../components/ui/Select';
import { TableSkeleton, type TableSkeletonColumn } from '../../components/ui/Skeleton';
import { Check, Editor, Input, Field, PagedFields } from './forms';
import Aria2Panel from './Aria2Panel';
import QBittorrentPanel from './QBittorrentPanel';
import {
  admin,
  bytes,
  useKeepPrevious,
  useQuery,
  useResource,
  value,
  when,
  type Filters,
} from './data';
import { isEnglish, jobLabels } from './adminTheme';
import {
  Badge,
  Empty,
  ErrorBar,
  Modal,
  PagedTable,
  Resource,
  Results,
  SearchBox,
  Select,
  Table,
} from './ui';
import './tasks.css';

const base = '/api/v1/admin/offline-nodes';
const engines = { aria2: 'Aria2', qbittorrent: 'qBittorrent' };
type Engine = keyof typeof engines;
type TaskNode = {
  id: string;
  name: string;
  engine: Engine;
  endpoint: string;
  username: string;
  region: string;
  remote_dir: string;
  mount_path: string;
  group_ids: string[];
  speed_limit_kbps: number;
  enabled: boolean;
  secret_configured: boolean;
  health: 'online' | 'offline' | 'unknown';
  checked_at?: string;
};

const nodeUrl = (id: string) => base + '/' + encodeURIComponent(id);
const loadNodes = () => requestData<TaskNode[]>(base);
const parallelChecks = 3;

// Probes and remote download jobs share the downloader's diagnostic messages.
const diagnostics: Record<string, string> = {
  'Aria2 调用失败，请检查 RPC 地址与密钥': 'Check the Aria2 RPC URL and secret.',
  'qBittorrent 调用失败，请检查 Web API 与授权': 'Check the qBittorrent Web API and credentials.',
  'qBittorrent 登录失败，请检查账号和密码': 'Check the qBittorrent username and password.',
  'qBittorrent 接口版本不匹配': 'Incompatible qBittorrent API version.',
  '无法连接 qBittorrent 节点': 'Could not connect to qBittorrent.',
  '无法连接 Aria2 节点': 'Could not connect to Aria2.',
  下载节点凭据不可用: 'Node credentials are unavailable.',
  下载服务未配置: 'The download service is not configured.',
  节点配置读取失败: 'Could not read the node configuration.',
  下载节点状态读取失败: 'Could not read the node status.',
  '下载节点配置已变更，请重试': 'Node settings changed. Check again.',
  '请检查节点名称、地区和限速': 'Check the node name, region and speed limit.',
  请填写有效的节点接口地址: 'Enter a valid node URL.',
  下载目录需使用绝对路径: 'Enter an absolute download path.',
  请填写下载目录和对应的绝对挂载路径: 'Enter the download directory and its absolute mount path.',
  '更换接口或引擎后，请重新输入凭据': 'Re-enter the credentials for the new URL or engine.',
  '用户组已变更，请刷新后重试': 'Groups changed. Refresh and try again.',
  'worker 无法访问下载目录，请检查挂载路径':
    'The worker cannot access the download folder. Check the mount path.',
  '节点下载失败，请检查种子、磁盘或任务状态':
    'Download failed. Check the torrent, disk or task status.',
  '节点未找到该下载，请检查重复种子或节点记录':
    'Download not found. Check for duplicate torrents or missing node records.',
  '所选节点已停用、保存位置或用户组权限已变更':
    'The selected node was disabled or its destination or group access changed.',
  原节点已停用或用户组权限已变更: 'The original node was disabled or group access changed.',
  节点未启用或用户组无使用权限: 'No enabled node is available to this group.',
  用户组下载权限已变更: 'Group download permissions changed.',
  离线下载未启用: 'Remote downloads are disabled.',
  下载链接已失效: 'The download link expired.',
  下载地址无效: 'Invalid download URL.',
  无法读取种子文件: 'Could not read the torrent file.',
  '连接失败，请检查公网地址、重定向或网络限制':
    'Connection failed. Check the public URL, redirects or network restrictions.',
  超过离线下载大小上限: 'The remote download exceeds the size limit.',
  目标目录或存储策略不可用: 'The destination folder or storage policy is unavailable.',
  可用空间不足: 'Not enough storage space.',
  离线文件保存失败: 'Could not save the download.',
  节点文件转存失败: 'Could not save files from the node to the drive.',
  '分享已失效或权限已更改，请重新打开分享':
    'The share expired or permissions changed. Open the share again.',
  任务执行租约已过期: 'The task lease expired.',
  '部分文件处理失败，请检查迁移清单': 'Some files failed. Check the migration list.',
  '归档处理失败，请检查存储状态': 'Archive operation failed. Check storage availability.',
};

function diagnostic(message: string, locale: Locale, fallback?: string) {
  if (locale === 'zh-CN') return message;
  return (
    diagnostics[message] ||
    fallback ||
    message.replace(/^源站返回 HTTP (\d+)$/, 'Source returned HTTP $1')
  );
}

function probeError(error: unknown, locale: Locale) {
  return error instanceof ApiError && error.code === 'STORAGE_UNAVAILABLE'
    ? diagnostic(error.message, locale)
    : formatError(locale, error);
}

function useVisibleRefresh(reload: () => void, enabled: boolean, interval: number) {
  useEffect(() => {
    if (!enabled) return;
    function refresh() {
      if (!document.hidden) reload();
    }
    const timer = window.setInterval(refresh, interval);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, [reload, enabled, interval]);
}

function modeName(mode: unknown, en: boolean) {
  if (mode === 'drive') return en ? 'Save to drive' : '转存网盘';
  if (mode === 'node') return en ? 'Node only' : '节点直存';
}

function NodeEditor({
  node,
  groups,
  close,
  done,
}: {
  node: TaskNode | null;
  groups: AdminGroup[];
  close: () => void;
  done: () => void;
}) {
  const en = isEnglish(useApp().state.locale);
  const [engine, setEngine] = useState<Engine>(node?.engine ?? 'aria2');
  const [mode, setMode] = useState(node && !node.mount_path ? 'node' : 'drive');
  const [access, setAccess] = useState(node?.group_ids.length ? 'selected' : 'all');
  const [clear, setClear] = useState(false);
  const [endpoint, setEndpoint] = useState(node?.endpoint ?? '');
  const legacy = node?.id === 'legacy-aria2';
  const qb = engine === 'qbittorrent';
  const changed =
    node?.secret_configured &&
    !legacy &&
    (engine !== node.engine ||
      (qb ? endpoint.trim().replace(/\/+$/, '') : endpoint.trim()) !== node.endpoint);
  const engineLabel = en ? 'Engine' : '下载引擎';
  const modeLabel = en ? 'Save to' : '下载完成后';
  const accessLabel = en ? 'Allowed groups' : '允许使用的用户组';
  return (
    <Editor
      title={node ? (en ? 'Edit node' : '编辑节点') : en ? 'Add download node' : '新增下载节点'}
      submit={en ? 'Save' : '保存'}
      message={en ? 'Node saved' : '节点已保存'}
      close={close}
      done={done}
      save={async (data) => {
        const group_ids =
          access === 'all' ? [] : groups.filter((g) => data.has('group:' + g.id)).map((g) => g.id);
        if (access === 'selected' && !group_ids.length)
          throw new Error(en ? 'Select a group.' : '请选择用户组');
        const secret = String(data.get('secret') ?? '');
        const body = {
          name: value(data, 'name'),
          region: value(data, 'region'),
          engine,
          endpoint: value(data, 'endpoint'),
          username: qb ? value(data, 'username') : '',
          secret: clear ? '' : secret || undefined,
          speed_limit_kbps: Number(data.get('speed_limit_kbps')),
          enabled: data.has('enabled'),
          group_ids,
          remote_dir: value(data, 'remote_dir'),
          mount_path: mode === 'drive' ? value(data, 'mount_path') : '',
        };
        try {
          await requestData(node ? nodeUrl(node.id) : base, {
            method: node ? 'PUT' : 'POST',
            body,
          });
        } catch (error) {
          if (
            en &&
            error instanceof ApiError &&
            error.code === 'INVALID_ARGUMENT' &&
            diagnostics[error.message]
          )
            throw new Error(diagnostics[error.message], { cause: error });
          throw error;
        }
      }}
    >
      <Input name="name" label={en ? 'Node name' : '节点名称'} required defaultValue={node?.name} />
      <Input name="region" label={en ? 'Region' : '地区'} defaultValue={node?.region} />
      <Field name="engine" label={engineLabel}>
        <Picker
          label={engineLabel}
          value={engine}
          disabled={legacy}
          options={engines}
          onChange={(v) => setEngine(v as Engine)}
        />
      </Field>
      <Input
        type="number"
        name="speed_limit_kbps"
        label={en ? 'Speed limit (kbps, 0 for unlimited)' : '限速（kbps，0 为不限速）'}
        required
        min={0}
        max={2147483647}
        defaultValue={node?.speed_limit_kbps ?? 0}
      />
      {legacy ? (
        <small className="wide">
          {en
            ? 'Aria2 URL and credentials are managed in system settings.'
            : '接口与密钥沿用系统设置中的 Aria2 配置'}
        </small>
      ) : (
        <>
          <Input
            name="endpoint"
            type="url"
            label={qb ? (en ? 'Web UI URL' : 'Web UI 地址') : en ? 'RPC URL' : 'RPC 地址'}
            wide
            required
            value={endpoint}
            onChange={(e) => setEndpoint(e.target.value)}
            placeholder={qb ? 'http://qbittorrent:8080' : 'http://aria2:6800/jsonrpc'}
          />
          <div hidden={!qb}>
            <Input
              name="username"
              label={en ? 'Username' : '用户名'}
              defaultValue={node?.username}
              autoComplete="off"
            />
          </div>
          <Input
            name="secret"
            type="password"
            autoComplete="new-password"
            label={qb ? (en ? 'Password' : '密码') : en ? 'RPC secret' : 'RPC 密钥'}
            disabled={clear}
            required={changed && !clear}
            placeholder={
              clear
                ? ''
                : changed
                  ? en
                    ? 'Re-enter credentials'
                    : '请重新输入凭据'
                  : node?.secret_configured
                    ? en
                      ? 'Leave blank to keep'
                      : '留空保留原值'
                    : ''
            }
          />
          {node?.secret_configured && (
            <label className="adm-check">
              <input
                type="checkbox"
                className="md-switch"
                name="clear_secret"
                checked={clear}
                onChange={(e) => setClear(e.target.checked)}
              />
              {en ? 'Clear credentials' : '清除凭据'}
            </label>
          )}
        </>
      )}
      <Field name="mode" label={modeLabel} wide>
        <Picker
          label={modeLabel}
          value={mode}
          options={
            en
              ? { drive: 'User drive', node: 'Download node only' }
              : { drive: '转存到用户网盘', node: '仅保存在下载节点' }
          }
          onChange={setMode}
        />
      </Field>
      <Input
        name="remote_dir"
        label={en ? 'Download directory' : '下载器目录'}
        required={mode === 'drive' || qb}
        defaultValue={node?.remote_dir}
        placeholder="/downloads"
      />
      <div hidden={mode !== 'drive'}>
        <Input
          name="mount_path"
          label={en ? 'Worker mount path' : 'Worker 对应挂载路径'}
          disabled={mode !== 'drive'}
          required={mode === 'drive'}
          defaultValue={node?.mount_path}
          placeholder="/mnt/downloads"
        />
      </div>
      <Field name="access" label={accessLabel} wide>
        <Picker
          label={accessLabel}
          value={access}
          options={
            en
              ? { all: 'All groups with remote downloads', selected: 'Selected groups' }
              : { all: '全部已开通离线下载的组', selected: '指定用户组' }
          }
          onChange={setAccess}
        />
      </Field>
      <div className={access === 'selected' ? 'contents' : 'hidden'}>
        <PagedFields>
          {groups.map((g) => (
            <Check
              key={g.id}
              name={'group:' + g.id}
              label={g.name}
              initial={node?.group_ids.includes(g.id)}
            />
          ))}
        </PagedFields>
      </div>
      <Check
        name="enabled"
        label={en ? 'Enable node' : '启用节点'}
        initial={node?.enabled ?? true}
      />
    </Editor>
  );
}

type ProbeProgress = { total: number; done: number; active: string[] };

function useNodeChecks(reload: () => void) {
  const {
    state: { locale },
    toast,
  } = useApp();
  const en = isEnglish(locale);
  const [progress, setProgress] = useState<ProbeProgress>();
  const [errors, setErrors] = useState(() => new Map<string, unknown>());
  const controller = useRef<AbortController>(null);
  useEffect(() => () => controller.current?.abort(), []);

  function clearError(id?: string) {
    if (!id) return;
    setErrors((prev) => {
      if (!prev.has(id)) return prev;
      const next = new Map(prev);
      next.delete(id);
      return next;
    });
  }

  async function probe(nodes: TaskNode[]) {
    if (controller.current || !nodes.length) return;
    controller.current = new AbortController();
    const { signal } = controller.current;
    const queue = nodes.values();
    const total = nodes.length;
    const nextErrors = new Map(errors);
    setProgress({ total, done: 0, active: [] });
    async function worker() {
      for (const { id } of queue) {
        if (signal.aborted) return;
        nextErrors.delete(id);
        setProgress((p) => p && { ...p, active: [...p.active, id] });
        try {
          await requestData(nodeUrl(id) + '/probe', { method: 'POST', signal });
        } catch (e) {
          if (signal.aborted) return;
          nextErrors.set(id, e);
        }
        setProgress(
          (p) => p && { ...p, done: p.done + 1, active: p.active.filter((key) => key !== id) },
        );
      }
    }
    await Promise.all(Array.from({ length: Math.min(total, parallelChecks) }, worker));
    if (signal.aborted) return;
    controller.current = null;
    setErrors(nextErrors);
    setProgress(undefined);
    let failedCount = 0;
    for (const node of nodes) {
      if (nextErrors.has(node.id)) failedCount++;
    }
    const okCount = total - failedCount;
    if (failedCount === 0) {
      if (total === 1) {
        toast(
          en ? `Node "${nodes[0].name}" is healthy` : `节点「${nodes[0].name}」检测通过`,
          'success',
        );
      } else {
        toast(en ? `Checks passed (${okCount})` : `节点检测通过（${okCount}）`, 'success');
      }
    } else if (total === 1) {
      toast(
        en ? `Node "${nodes[0].name}" check failed` : `节点「${nodes[0].name}」检测失败`,
        'error',
      );
    } else {
      toast(
        en
          ? `Checks finished: ${okCount} passed, ${failedCount} failed`
          : `检测完成：${okCount} 个通过，${failedCount} 个失败`,
        'error',
      );
    }
    // Failed probes may also update health and checked_at.
    reload();
  }
  return { probe, progress, errors, clearError };
}

function Health({ node, en }: { node: TaskNode; en: boolean }) {
  if (!node.enabled)
    return <span className="adm-badge task-disabled">{en ? 'Disabled' : '已停用'}</span>;
  if (node.health === 'online') return <Badge tone="success">{en ? 'Online' : '在线'}</Badge>;
  if (node.health === 'offline') return <Badge tone="error">{en ? 'Offline' : '离线'}</Badge>;
  return <Badge tone="warn">{en ? 'Unknown' : '未知'}</Badge>;
}

function Nodes({ visible }: { visible: boolean }) {
  const { locale } = useApp().state;
  const en = isEnglish(locale);
  const source = useResource(loadNodes);
  const groups = useResource(admin.listGroups);
  const initialNodes = useKeepPrevious(source.data);
  const groupList = useKeepPrevious(groups.data);
  const { reload } = source;
  const { probe, progress, errors, clearError } = useNodeChecks(reload);
  const [edit, setEdit] = useState<TaskNode | null>();
  const [remove, setRemove] = useState<TaskNode>();
  const [failedOnly, setFailedOnly] = useState(false);
  const groupNames = useMemo(() => new Map(groupList?.map((g) => [g.id, g.name])), [groupList]);
  const busy = !!progress;
  const idle = visible && !busy && edit === undefined && !remove && !!source.data;
  useVisibleRefresh(reload, idle, 60_000);
  const wasVisible = useRef(visible);
  useEffect(() => {
    if (!wasVisible.current && visible && !busy) reload();
    wasVisible.current = visible;
  }, [visible, busy, reload]);
  const nodeSkeletonColumns: TableSkeletonColumn[] = en
    ? [
        { label: 'Node / region', kind: 'dual' },
        { label: 'Engine / destination', kind: 'dual', width: '160px' },
        { label: 'Groups / speed limit', kind: 'dual', width: '170px' },
        { label: 'Status / last check', kind: 'badge', width: '140px' },
        { label: 'Actions', kind: 'actions', width: '120px', align: 'right' },
      ]
    : [
        { label: '名称 / 地区', kind: 'dual' },
        { label: '引擎 / 保存位置', kind: 'dual', width: '160px' },
        { label: '用户组 / 限速', kind: 'dual', width: '170px' },
        { label: '状态 / 最近检查', kind: 'badge', width: '140px' },
        { label: '操作', kind: 'actions', width: '120px', align: 'right' },
      ];
  const nodesSettled = initialNodes !== undefined || Boolean(source.error);
  const groupsSettled = groupList !== undefined || Boolean(groups.error);
  if (!nodesSettled || !groupsSettled) {
    return (
      <div className="adm-panel task-nodes" hidden={!visible}>
        <TableSkeleton bordered={false} toolbar rows={6} columns={nodeSkeletonColumns} />
      </div>
    );
  }
  if (!initialNodes && source.error) {
    return (
      <div hidden={!visible}>
        <ErrorBar
          message={source.error}
          retry={() => {
            reload();
            if (groups.error) groups.reload();
          }}
        />
      </div>
    );
  }
  return (
    <div className="adm-panel task-nodes" hidden={!visible}>
      <ErrorBar message={groups.error} retry={groups.reload} />
      <Resource
        source={source}
        keepPrevious
        fallback={<TableSkeleton bordered={false} toolbar rows={6} columns={nodeSkeletonColumns} />}
      >
        {(nodes) => {
          const enabled = nodes.filter((n) => n.enabled);
          const failed = enabled.filter((n) => errors.has(n.id));
          const filtered = failedOnly && failed.length > 0;
          return (
            <>
              <div className="adm-tools">
                <button
                  type="button"
                  className="adm-primary"
                  disabled={busy || !groupList}
                  onClick={() => setEdit(null)}
                >
                  <Plus size={17} />
                  {en ? 'Add node' : '新增下载节点'}
                </button>
                <button
                  type="button"
                  className="adm-secondary"
                  disabled={busy || !enabled.length}
                  onClick={() => {
                    setFailedOnly(false);
                    void probe(enabled);
                  }}
                >
                  {en ? 'Check enabled' : '检测已启用节点'} ({enabled.length})
                </button>
                <div className="task-check-result" role="status">
                  {busy ? (
                    <span>
                      {en ? 'Checking' : '检测中'} {progress.done} / {progress.total}
                    </span>
                  ) : failed.length > 0 ? (
                    <>
                      <button
                        type="button"
                        className="adm-link"
                        aria-pressed={filtered}
                        onClick={() => setFailedOnly(!filtered)}
                      >
                        {filtered
                          ? en
                            ? 'Show all'
                            : '显示全部'
                          : en
                            ? 'View failures'
                            : '查看失败项'}
                      </button>
                      <button type="button" className="adm-link" onClick={() => void probe(failed)}>
                        {en ? 'Retry failed' : '重试失败项'} ({failed.length})
                      </button>
                    </>
                  ) : null}
                </div>
                <button
                  type="button"
                  className="adm-icon"
                  disabled={busy}
                  aria-label={en ? 'Refresh' : '刷新'}
                  title={en ? 'Refresh' : '刷新'}
                  onClick={() => {
                    clearError();
                    reload();
                    groups.reload();
                  }}
                >
                  <RefreshCw size={16} />
                </button>
              </div>
              {nodes.length ? (
                <PagedTable
                  items={filtered ? failed : nodes}
                  head={
                    en
                      ? [
                          'Node / region',
                          'Engine / destination',
                          'Groups / speed limit',
                          'Status / last check',
                          'Actions',
                        ]
                      : [
                          '名称 / 地区',
                          '引擎 / 保存位置',
                          '用户组 / 限速',
                          '状态 / 最近检查',
                          '操作',
                        ]
                  }
                >
                  {(n) => {
                    const checking = progress?.active.includes(n.id);
                    const names = n.group_ids
                      .map(
                        (id) =>
                          groupNames.get(id) ??
                          (groupList ? (en ? 'Deleted group' : '已删除组') : id),
                      )
                      .join(en ? ', ' : '、');
                    return (
                      <tr key={n.id}>
                        <td>
                          <strong>{n.name}</strong>
                          {n.region && <small>{n.region}</small>}
                        </td>
                        <td>
                          {engines[n.engine]}
                          <small>{modeName(n.mount_path ? 'drive' : 'node', en)}</small>
                        </td>
                        <td>
                          {n.group_ids.length > 2 ? (
                            <details>
                              <summary>
                                {en
                                  ? `${n.group_ids.length} groups`
                                  : `${n.group_ids.length} 个用户组`}
                              </summary>
                              {names}
                            </details>
                          ) : (
                            names || (en ? 'All eligible groups' : '全部授权组')
                          )}
                          <small>
                            {n.speed_limit_kbps
                              ? n.speed_limit_kbps + ' kbps'
                              : en
                                ? 'Unlimited'
                                : '不限速'}
                          </small>
                        </td>
                        <td>
                          <Health node={n} en={en} />
                          <small>
                            {n.checked_at ? (
                              <time dateTime={n.checked_at}>{when(n.checked_at, locale)}</time>
                            ) : en ? (
                              'Never checked'
                            ) : (
                              '尚未检查'
                            )}
                          </small>
                          {errors.has(n.id) && !checking && (
                            <small className="task-error">
                              {en ? 'Last manual check failed: ' : '上次手动检测失败：'}
                              {probeError(errors.get(n.id), locale)}
                            </small>
                          )}
                        </td>
                        <td>
                          <div className="adm-row">
                            <button
                              type="button"
                              className="adm-link"
                              disabled={busy}
                              onClick={() => {
                                setFailedOnly(filtered);
                                void probe([n]);
                              }}
                            >
                              {checking ? (en ? 'Checking…' : '检测中…') : en ? 'Check' : '检测'}
                            </button>
                            <button
                              type="button"
                              className="adm-link"
                              disabled={busy || !groupList}
                              onClick={() => setEdit(n)}
                            >
                              {en ? 'Edit' : '编辑'}
                            </button>
                            {n.id !== 'legacy-aria2' && (
                              <button
                                type="button"
                                className="adm-link danger"
                                disabled={busy}
                                onClick={() => setRemove(n)}
                              >
                                {en ? 'Delete' : '删除节点'}
                              </button>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  }}
                </PagedTable>
              ) : (
                <Empty label={en ? 'No download nodes' : '暂无下载节点'} />
              )}
            </>
          );
        }}
      </Resource>
      {edit !== undefined && groupList && (
        <NodeEditor
          node={edit}
          groups={groupList}
          close={() => setEdit(undefined)}
          done={() => {
            clearError(edit?.id);
            setFailedOnly(false);
            reload();
          }}
        />
      )}
      {remove && (
        <Editor
          title={en ? 'Delete node' : '删除节点'}
          close={() => setRemove(undefined)}
          submit={en ? 'Delete' : '确认删除节点'}
          danger
          message={en ? 'Node deleted' : '已删除节点'}
          save={() => requestRaw(nodeUrl(remove.id), { method: 'DELETE' })}
          done={() => {
            clearError(remove.id);
            reload();
          }}
        >
          <p className="wide">{en ? `Delete “${remove.name}”?` : `删除节点「${remove.name}」？`}</p>
        </Editor>
      )}
    </div>
  );
}

type TasksTab = 'jobs' | 'nodes' | 'aria2' | 'qbittorrent';

export default function Tasks() {
  const en = isEnglish(useApp().state.locale);
  const [tab, show] = useState<TasksTab>('jobs');
  const [visited, setVisited] = useState<Partial<Record<TasksTab, boolean>>>({ jobs: true });
  const filters = useQuery();
  const open = (key: TasksTab) => {
    setVisited((seen) => (seen[key] ? seen : { ...seen, [key]: true }));
    show(key);
  };
  return (
    <div className="adm-tasks">
      <div className="adm-row" role="group" aria-label={en ? 'Task management' : '任务管理'}>
        {(
          [
            ['jobs', en ? 'Tasks' : '任务列表'],
            ['nodes', en ? 'Download nodes' : '下载节点'],
            ['aria2', en ? 'Aria2 manager' : 'Aria2 管理'],
            ['qbittorrent', en ? 'qBittorrent manager' : 'qBittorrent 管理'],
          ] as [TasksTab, string][]
        ).map(([key, label]) => (
          <button
            key={key}
            type="button"
            aria-pressed={tab === key}
            className={tab === key ? 'adm-primary' : 'adm-secondary'}
            onClick={() => open(key)}
          >
            {label}
          </button>
        ))}
      </div>
      {visited.jobs && (
        <div
          hidden={tab !== 'jobs'}
          className={tab === 'jobs' ? 'flex flex-1 flex-col' : undefined}
        >
          <JobList filters={filters} active={tab === 'jobs'} />
        </div>
      )}
      {visited.nodes && <Nodes visible={tab === 'nodes'} />}
      {visited.aria2 && (
        <div
          hidden={tab !== 'aria2'}
          className={tab === 'aria2' ? 'flex flex-1 flex-col' : undefined}
        >
          <Aria2Panel active={tab === 'aria2'} />
        </div>
      )}
      {visited.qbittorrent && (
        <div
          hidden={tab !== 'qbittorrent'}
          className={tab === 'qbittorrent' ? 'flex flex-1 flex-col' : undefined}
        >
          <QBittorrentPanel active={tab === 'qbittorrent'} onManageNodes={() => open('nodes')} />
        </div>
      )}
    </div>
  );
}

const englishStatuses: typeof jobLabels = {
  queued: 'Queued',
  running: 'Running',
  paused: 'Paused',
  succeeded: 'Completed',
  failed: 'Failed',
  canceled: 'Canceled',
};

const kinds: Record<string, string> = {
  ...taskNames,
  cleanup_expired_uploads: '清理过期上传',
  purge_objects: '清理存储对象',
  revoke_drive_token: '撤销云盘授权',
};
const englishKinds: Record<string, string> = {
  ...transferNamesEn,
  offline_download: 'Remote download',
  compress: 'Compress files',
  extract: 'Extract files',
  policy_batch: 'Storage migration and import',
  cleanup_expired_uploads: 'Clean up expired uploads',
  purge_objects: 'Purge objects',
  revoke_drive_token: 'Revoke drive access',
};

const stages: Record<string, [string, string]> = {
  parse: ['解析来源', 'Source check'],
  fetch: ['下载', 'Download'],
  verify: ['校验', 'Verification'],
  store: ['转存', 'Save'],
  compress: ['压缩', 'Compression'],
  extract: ['解压', 'Extraction'],
  queued: ['排队阶段', 'Queue'],
  running: ['执行阶段', 'Execution'],
  completed: ['完成', 'Completed'],
  failed: ['失败', 'Failed'],
  canceled: ['已取消', 'Canceled'],
};

type JobView = {
  job: AdminJob;
  locale: Locale;
  transfer: ReturnType<typeof transferInfo>;
};

function JobProgress({ job, locale, transfer }: JobView) {
  const en = isEnglish(locale);
  const { status, stage, result } = job;
  const progress = transfer?.progress ?? job.progress;
  const downloaded = typeof result?.downloaded_bytes === 'string' ? result.downloaded_bytes : '';
  const total = !transfer && typeof result?.total_bytes === 'string' ? result.total_bytes : '';
  const unknownTotal = stage === 'fetch' && !!downloaded && !total;
  const retrying = status === 'queued' && stage === 'failed';
  const showStage = stage && stage !== status && !retrying && status !== 'succeeded';
  const statusLabel = retrying
    ? en
      ? 'Retry queued'
      : '等待重试'
    : transfer && status === 'succeeded'
      ? transfer.stage
      : (en ? englishStatuses : jobLabels)[status];
  return (
    <div className="adm-meter" data-job={status}>
      <div className="task-progress">
        <Badge
          tone={
            status === 'succeeded'
              ? 'success'
              : status === 'failed'
                ? 'error'
                : status === 'paused'
                  ? 'warn'
                  : 'info'
          }
        >
          {statusLabel}
        </Badge>
        {!unknownTotal && <strong>{progress}%</strong>}
      </div>
      {!unknownTotal && (
        <progress value={progress} max={100} aria-label={en ? 'Task progress' : '任务进度'} />
      )}
      {(showStage || downloaded || total) && (
        <div className="task-stage">
          {showStage && !unknownTotal && (
            <span>{transfer?.stage ?? stages[stage]?.[en ? 1 : 0] ?? stage}</span>
          )}
          {(downloaded || total) && (
            <span title={[downloaded, total].filter(Boolean).join(' / ') + ' B'}>
              {downloaded && total && downloaded !== total
                ? bytes(downloaded, locale) + ' / ' + bytes(total, locale)
                : downloaded
                  ? (en ? 'Downloaded: ' : '已下载 ') + bytes(downloaded, locale)
                  : (en ? 'Total: ' : '总计 ') + bytes(total, locale)}
            </span>
          )}
        </div>
      )}
    </div>
  );
}

function JobDetails({ job, locale, transfer }: JobView) {
  const en = isEnglish(locale);
  const { result, kind, error_code, error_message } = job;
  const executor =
    result?.executor_id === 'local' && en
      ? 'This server'
      : typeof result?.executor_name === 'string'
        ? result.executor_name
        : '';
  const preferred = typeof result?.preferred_name === 'string' ? result.preferred_name : '';
  const region = typeof result?.region === 'string' ? result.region : '';
  const engine = typeof result?.engine === 'string' ? result.engine : '';
  const info = [region, engines[engine as Engine] ?? engine, modeName(result?.mode, en)].filter(
    Boolean,
  );
  const saved = result?.saved_count;
  const reason = diagnostic(error_message ?? '', locale, transfer?.failure);
  return (
    <>
      {(error_code || reason) && (
        <div className="task-error">
          {reason && reason !== error_code && <span>{reason}</span>}
          {error_code && <small>{error_code}</small>}
        </div>
      )}
      {transfer?.files && <strong className="tabular-nums">{transfer.files}</strong>}
      {transfer?.size && (
        <small className="tabular-nums" title={transfer.exact}>
          {transfer.size}
        </small>
      )}
      {executor && <strong>{executor}</strong>}
      {info.length > 0 && <small>{info.join(' / ')}</small>}
      {result?.reassigned === true && (
        <small className="task-switch">
          {en ? 'Switched to backup' : '已切换备用节点'}
          {preferred && (en ? ' / Preferred: ' : ' / 首选：') + preferred}
        </small>
      )}
      {typeof saved === 'number' && (
        <small>{en ? `Files saved: ${saved}` : `已转存 ${saved} 个文件`}</small>
      )}
      {kind === 'offline_download' || transfer ? (
        job.attempt > 1 && (
          <small>
            {en ? 'Attempts: ' : '执行次数：'}
            {job.attempt}
          </small>
        )
      ) : (
        <small>
          {en ? 'Retries: ' : '重试：'}
          {Math.max(0, job.attempt - 1)} / {Math.max(0, job.max_attempts - 1)}
        </small>
      )}
    </>
  );
}

function JobIds({ job, en }: { job: AdminJob; en: boolean }) {
  const result = job.result;
  return (
    <details className="task-ids">
      <summary>
        <span>{job.id}</span>
      </summary>
      {job.user_id && (
        <small>
          {en ? 'User ID' : '用户 ID'}: {job.user_id}
        </small>
      )}
      {typeof result?.executor_id === 'string' && result.executor_id && (
        <small>
          {en ? 'Executor ID' : '执行节点 ID'}: {result.executor_id}
        </small>
      )}
      {typeof result?.node_id === 'string' && result.node_id && (
        <small>
          {en ? 'File ID' : '文件 ID'}: {result.node_id}
        </small>
      )}
      {en && job.error_message && <small>Original message: {job.error_message}</small>}
    </details>
  );
}

function KindFilter({
  filters,
  types,
  en,
}: {
  filters: Filters;
  types: Record<string, string>;
  en: boolean;
}) {
  const [draft, setDraft] = useState<string>();
  const label = en ? 'Task type' : '任务类型';
  const selected = filters.params.kind;
  function apply(text: string, submit = false) {
    const key = Object.keys(types).find((kind) => kind === text || types[kind] === text);
    if (text && !key && !submit) {
      setDraft(text);
      return;
    }
    setDraft(undefined);
    filters.change('kind', key ?? text);
  }
  return (
    <form
      className="adm-search"
      onSubmit={(e) => {
        e.preventDefault();
        apply(value(new FormData(e.currentTarget), 'kind'), true);
      }}
    >
      <input
        type="search"
        name="kind"
        value={draft ?? types[selected] ?? selected ?? ''}
        aria-label={label}
        placeholder={label}
        list="task-kinds"
        onChange={(e) => apply(e.target.value)}
      />
      <datalist id="task-kinds">
        {Object.entries(types).map(([kind, name]) => (
          <option key={kind} value={name}>
            {kind}
          </option>
        ))}
      </datalist>
      <button type="submit" aria-label={en ? 'Filter by task type' : '按任务类型筛选'}>
        <Search size={16} />
      </button>
    </form>
  );
}

type JobAction = 'retry' | 'pause' | 'cancel' | 'delete';

function JobList({ filters, active }: { filters: Filters; active: boolean }) {
  const {
    state: { locale, user },
    toast,
    jobFeed,
  } = useApp();
  const en = isEnglish(locale);
  const types = en ? englishKinds : kinds;
  const jobAction = useJobAction();
  const source = useResource(admin.listJobs, filters.params);
  const initialJobs = useKeepPrevious(source.data);
  const { data, reload } = source;
  const [confirmTarget, setConfirmTarget] = useState<{
    job: AdminJob;
    action: 'cancel' | 'delete';
  }>();
  const [busy, setBusy] = useState('');
  const running = data?.items.some((j) => j.status === 'queued' || j.status === 'running');
  useVisibleRefresh(reload, active && !!running && !busy && !confirmTarget, 10_000);

  const jobSkeletonColumns: TableSkeletonColumn[] = en
    ? [
        { label: 'Task / owner', kind: 'dual' },
        { label: 'Status / progress', kind: 'progress', width: '180px' },
        { label: 'Execution details', kind: 'dual', width: '210px' },
        { label: 'Updated / actions', kind: 'actions', width: '160px', align: 'right' },
      ]
    : [
        { label: '任务 / 所属用户', kind: 'dual' },
        { label: '状态 / 进度', kind: 'progress', width: '180px' },
        { label: '执行详情', kind: 'dual', width: '210px' },
        { label: '更新时间 / 操作', kind: 'actions', width: '160px', align: 'right' },
      ];

  if (!initialJobs && source.error) {
    return <ErrorBar message={source.error} retry={reload} />;
  }

  async function act(job: AdminJob, action: JobAction) {
    setBusy(job.id);
    try {
      if (action === 'pause') {
        await requestData('/api/v1/jobs/' + encodeURIComponent(job.id) + '/pause', {
          method: 'POST',
        });
        toast(en ? 'Task paused' : '任务已暂停', 'success');
      } else if (action === 'cancel') {
        await admin.cancelJob(job.id);
        toast(en ? 'Task canceled' : '任务已取消', 'success');
      } else if (action === 'delete') {
        await admin.deleteJob(job.id);
        toast(en ? 'Task deleted' : '任务记录已删除', 'success');
      } else {
        await admin.retryJob(job.id);
        toast(
          job.status === 'paused'
            ? en
              ? 'Task resumed'
              : '任务已继续'
            : en
              ? 'Task queued'
              : '已重新加入队列',
          'success',
        );
      }
      if (job.user_id === user.id) void jobFeed.restore();
    } catch (error) {
      const conflict = error instanceof ApiError && error.code === 'VERSION_CONFLICT';
      toast(
        conflict
          ? en
            ? 'Task status changed. Refreshing…'
            : '任务状态已变更，正在刷新'
          : formatError(locale, error),
        'error',
      );
    } finally {
      setBusy('');
      setConfirmTarget(undefined);
      reload();
    }
  }

  return (
    <div className="adm-panel task-jobs">
      <div className="adm-tools">
        <SearchBox
          filters={filters}
          label={en ? 'Task, user or error code' : '任务、用户或错误码'}
        />
        <Select
          name="status"
          label={en ? 'All statuses' : '全部状态'}
          filters={filters}
          items={en ? englishStatuses : jobLabels}
        />
        <KindFilter filters={filters} types={types} en={en} />
        <button
          type="button"
          className="adm-icon"
          onClick={reload}
          aria-label={en ? 'Refresh' : '刷新'}
          title={en ? 'Refresh' : '刷新'}
        >
          <RefreshCw size={16} />
        </button>
      </div>
      <Results
        filters={filters}
        source={source}
        fallback={<TableSkeleton bordered={false} rows={10} columns={jobSkeletonColumns} />}
      >
        {({ items, page }) => (
          <Table
            page={page}
            head={
              en
                ? ['Task / owner', 'Status / progress', 'Execution details', 'Updated / actions']
                : ['任务 / 所属用户', '状态 / 进度', '执行详情', '更新时间 / 操作']
            }
          >
            {items.map((j) => {
              const running = j.status === 'queued' || j.status === 'running';
              const paused = j.status === 'paused';
              const transfer = transferInfo(j, en);
              // An offline retry keeps the previous result until the new executor reports in.
              const waiting =
                j.kind === 'offline_download' &&
                (['queued', 'running', 'parse'].includes(j.stage) ||
                  (j.status === 'canceled' && !j.progress));
              const job =
                waiting && j.result
                  ? {
                      ...j,
                      result: { saved_count: j.result.saved_count, node_id: j.result.node_id },
                    }
                  : j;
              return (
                <tr key={j.id} data-job-id={j.id} data-job-kind={j.kind} data-job-stage={j.stage}>
                  <td>
                    <strong title={j.kind}>{types[j.kind] ?? j.kind}</strong>
                    <small className="task-owner">
                      <span>{j.user_name || j.user_id || (en ? 'System' : '系统')}</span>
                      {j.user_email && <span>{j.user_email}</span>}
                    </small>
                    <JobIds job={job} en={en} />
                  </td>
                  <td>
                    <JobProgress job={job} locale={locale} transfer={transfer} />
                  </td>
                  <td>
                    <JobDetails job={job} locale={locale} transfer={transfer} />
                  </td>
                  <td>
                    <small>
                      <time dateTime={j.updated_at}>{when(j.updated_at, locale)}</time>
                    </small>
                    <div className="adm-row">
                      {busy === j.id ? (
                        <small role="status">{en ? 'Processing…' : '处理中…'}</small>
                      ) : (
                        <>
                          {(paused || j.status === 'failed' || j.status === 'canceled') && (
                            <button
                              type="button"
                              className="adm-link"
                              disabled={!!busy}
                              data-retry-job={j.id}
                              onClick={() => void act(j, 'retry')}
                            >
                              {paused ? (en ? 'Resume' : '继续') : en ? 'Retry' : '重试'}
                            </button>
                          )}
                          {transfer && j.status === 'succeeded' && j.user_id === user.id && (
                            <button
                              type="button"
                              className="adm-link"
                              disabled={!!busy}
                              data-locate-job={j.id}
                              onClick={() => {
                                setBusy(j.id);
                                void jobAction(j, 'locate').finally(() => setBusy(''));
                              }}
                            >
                              {en ? 'Show in folder' : '打开所在位置'}
                            </button>
                          )}
                          {(j.kind === 'offline_download' || transfer) && running && (
                            <button
                              type="button"
                              className="adm-link"
                              disabled={!!busy}
                              data-pause-job={j.id}
                              onClick={() => void act(j, 'pause')}
                            >
                              {en ? 'Pause' : '暂停'}
                            </button>
                          )}
                          {(running || paused) && (
                            <button
                              type="button"
                              className="adm-link danger"
                              disabled={!!busy}
                              data-cancel-job={j.id}
                              onClick={() => setConfirmTarget({ job: j, action: 'cancel' })}
                            >
                              {en ? 'Cancel task' : '取消任务'}
                            </button>
                          )}
                          {(j.status === 'succeeded' ||
                            j.status === 'failed' ||
                            j.status === 'canceled') && (
                            <button
                              type="button"
                              className="adm-link danger"
                              disabled={!!busy}
                              data-delete-job={j.id}
                              onClick={() => setConfirmTarget({ job: j, action: 'delete' })}
                            >
                              {en ? 'Delete' : '删除'}
                            </button>
                          )}
                        </>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </Table>
        )}
      </Results>
      {confirmTarget && (
        <Modal
          title={
            confirmTarget.action === 'delete'
              ? en
                ? 'Delete task'
                : '删除任务记录'
              : en
                ? 'Cancel task'
                : '取消任务'
          }
          close={() => setConfirmTarget(undefined)}
          busy={!!busy}
        >
          <p>
            {types[confirmTarget.job.kind] ?? confirmTarget.job.kind} /{' '}
            {confirmTarget.job.user_name || confirmTarget.job.user_id || (en ? 'System' : '系统')}
          </p>
          <small>{confirmTarget.job.id}</small>
          <footer>
            <button
              className="adm-secondary"
              disabled={!!busy}
              onClick={() => setConfirmTarget(undefined)}
            >
              {en ? 'Keep task' : '保留任务'}
            </button>
            <button
              className="adm-danger"
              disabled={!!busy}
              onClick={() => void act(confirmTarget.job, confirmTarget.action)}
            >
              {busy
                ? confirmTarget.action === 'delete'
                  ? en
                    ? 'Deleting…'
                    : '正在删除…'
                  : en
                    ? 'Canceling…'
                    : '正在取消…'
                : confirmTarget.action === 'delete'
                  ? en
                    ? 'Confirm deletion'
                    : '确认删除'
                  : en
                    ? 'Confirm cancellation'
                    : '确认取消任务'}
            </button>
          </footer>
        </Modal>
      )}
    </div>
  );
}
