import { useState } from 'react';
import { Plus } from 'lucide-react';
import { requestData, requestRaw, type AdminGroup } from '../../lib/api';
import Picker from '../../components/ui/Select';
import { Check, Editor, Input, Field, PagedFields } from './forms';
import { Resource, Empty, PagedTable } from './ui';
import { useApp } from '../../lib/store';
import { admin, useQuery, useResource, when, value } from './data';
import { jobLabels } from './adminTheme';
import { taskNames } from '../../lib/resources';
import { Action, Badge, Reload, Results, SearchBox, Select, Table } from './ui';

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
  const [engine, setEngine] = useState<Engine>(node?.engine ?? 'aria2');
  const [mode, setMode] = useState(node && !node.mount_path ? 'node' : 'drive');
  const [access, setAccess] = useState(node?.group_ids.length ? 'selected' : 'all');
  const legacy = node?.id === 'legacy-aria2';
  const qb = engine === 'qbittorrent';
  return (
    <Editor
      title={node ? '编辑节点' : '新增下载节点'}
      close={close}
      done={done}
      save={async (data) => {
        const group_ids =
          access === 'all' ? [] : groups.filter((g) => data.has('group:' + g.id)).map((g) => g.id);
        if (access === 'selected' && !group_ids.length) throw new Error('请选择用户组');
        const secret = String(data.get('secret') ?? '');
        const body = {
          name: value(data, 'name'),
          region: value(data, 'region'),
          engine,
          endpoint: value(data, 'endpoint'),
          username: value(data, 'username'),
          secret: data.has('clear_secret') ? '' : secret || undefined,
          speed_limit_kbps: Number(data.get('speed_limit_kbps')),
          enabled: data.has('enabled'),
          group_ids,
          remote_dir: value(data, 'remote_dir'),
          mount_path: value(data, 'mount_path'),
        };
        await requestData(node ? base + '/' + encodeURIComponent(node.id) : base, {
          method: node ? 'PUT' : 'POST',
          body,
        });
      }}
    >
      <Input
        name="name"
        label="节点名称"
        required
        defaultValue={node?.name}
        placeholder="如：华南一号"
      />
      <Input name="region" label="地区" defaultValue={node?.region} />
      <Field name="engine" label="下载引擎">
        <Picker
          label="下载引擎"
          value={engine}
          disabled={legacy}
          options={engines}
          onChange={(v) => setEngine(v as Engine)}
        />
      </Field>
      <Input
        type="number"
        name="speed_limit_kbps"
        label="限速（kbps，0 为不限速）"
        required
        min={0}
        max={2147483647}
        defaultValue={node?.speed_limit_kbps ?? 0}
      />
      {legacy ? (
        <small className="wide">接口与密钥沿用系统设置中的 Aria2 配置</small>
      ) : (
        <>
          <Input
            name="endpoint"
            type="url"
            label={qb ? 'Web UI 地址' : 'RPC 地址'}
            wide
            required
            defaultValue={node?.endpoint}
            placeholder={qb ? 'http://qbittorrent:8080' : 'http://aria2:6800/jsonrpc'}
          />
          {qb && (
            <Input
              name="username"
              label="用户名"
              defaultValue={node?.username}
              autoComplete="off"
            />
          )}
          <Input
            name="secret"
            type="password"
            autoComplete="new-password"
            label={qb ? '密码' : 'RPC 密钥'}
            placeholder={node?.secret_configured ? '留空保留原值' : ''}
          />
          {node?.secret_configured && <Check name="clear_secret" label="清除凭据" />}
        </>
      )}
      <Field name="mode" label="下载完成后" wide>
        <Picker
          label="下载完成后"
          value={mode}
          options={{ drive: '转存到用户网盘', node: '仅保存在下载节点' }}
          onChange={setMode}
        />
      </Field>
      <Input
        name="remote_dir"
        label="下载器目录"
        required={mode === 'drive' || qb}
        defaultValue={node?.remote_dir}
        placeholder="/downloads"
      />
      {mode === 'drive' && (
        <Input
          name="mount_path"
          label="Worker 对应挂载路径"
          required
          defaultValue={node?.mount_path}
          placeholder="/mnt/downloads"
        />
      )}
      <Field name="access" label="允许使用的用户组" wide>
        <Picker
          label="允许使用的用户组"
          value={access}
          options={{ all: '全部已开通离线下载的组', selected: '指定用户组' }}
          onChange={setAccess}
        />
      </Field>
      {access === 'selected' && (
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
      )}
      <Check name="enabled" label="启用节点" initial={node?.enabled ?? true} />
    </Editor>
  );
}

const loadNodes = () => Promise.all([requestData<TaskNode[]>(base), admin.listGroups()]);

function Nodes() {
  const source = useResource(loadNodes);
  const [edit, setEdit] = useState<TaskNode | null>();
  return (
    <Resource source={source} keepPrevious>
      {([nodes, groups]) => (
        <>
          <div className="adm-actions">
            <button type="button" className="adm-primary" onClick={() => setEdit(null)}>
              <Plus size={18} />
              新增下载节点
            </button>
            <Reload reload={source.reload} />
          </div>
          <div className="adm-panel">
            {nodes.length ? (
              <PagedTable
                items={nodes}
                head={[
                  '名称 / 地区',
                  '引擎 / 保存位置',
                  '限速',
                  '用户组',
                  '状态 / 最近心跳',
                  '操作',
                ]}
              >
                {(n) => {
                  const url = base + '/' + encodeURIComponent(n.id);
                  return (
                    <tr key={n.id}>
                      <td>
                        <strong>{n.name}</strong>
                        <small>{n.region || '—'}</small>
                      </td>
                      <td>
                        {engines[n.engine]}
                        <small>{n.mount_path ? '转存网盘' : '节点直存'}</small>
                      </td>
                      <td>{n.speed_limit_kbps ? n.speed_limit_kbps + ' kbps' : '不限速'}</td>
                      <td>
                        {n.group_ids.length
                          ? n.group_ids
                              .map((id) => groups.find((g) => g.id === id)?.name ?? '已删除组')
                              .join('、')
                          : '全部授权组'}
                      </td>
                      <td>
                        <Badge
                          tone={
                            !n.enabled
                              ? 'warn'
                              : n.health === 'online'
                                ? 'success'
                                : n.health === 'offline'
                                  ? 'error'
                                  : 'info'
                          }
                        >
                          {!n.enabled
                            ? '已停用'
                            : { online: '在线', offline: '离线', unknown: '待检测' }[n.health]}
                        </Badge>
                        <small>{when(n.checked_at)}</small>
                      </td>
                      <td>
                        <div className="adm-row">
                          <Action
                            label="检测"
                            message="连接正常"
                            action={() => requestData(url + '/probe', { method: 'POST' })}
                            done={source.reload}
                          />
                          <button type="button" className="adm-link" onClick={() => setEdit(n)}>
                            编辑
                          </button>
                          {n.id !== 'legacy-aria2' && (
                            <Action
                              label="删除节点"
                              confirm={'删除节点「' + n.name + '」？'}
                              message="已删除节点"
                              action={() => requestRaw(url, { method: 'DELETE' })}
                              done={source.reload}
                            />
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                }}
              </PagedTable>
            ) : (
              <Empty label="暂无下载节点" />
            )}
          </div>
          {edit !== undefined && (
            <NodeEditor
              node={edit}
              groups={groups}
              close={() => setEdit(undefined)}
              done={source.reload}
            />
          )}
        </>
      )}
    </Resource>
  );
}

export default function Tasks() {
  const [nodes, show] = useState(false);
  return (
    <>
      <div className="adm-row" role="group" aria-label="任务管理">
        <button
          type="button"
          aria-pressed={!nodes}
          className={nodes ? 'adm-secondary' : 'adm-primary'}
          onClick={() => show(false)}
        >
          任务列表
        </button>
        <button
          type="button"
          aria-pressed={nodes}
          className={nodes ? 'adm-primary' : 'adm-secondary'}
          onClick={() => show(true)}
        >
          下载节点
        </button>
      </div>
      {nodes ? <Nodes /> : <JobList />}
    </>
  );
}

const stageName: Record<string, string> = {
  queued: '排队',
  parse: '解析来源',
  fetch: '下载',
  verify: '校验',
  store: '转存',
  completed: '完成',
  failed: '失败',
  canceled: '已取消',
};
function JobList() {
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
                  <strong>{taskNames[j.kind] ?? j.kind}</strong>
                  {typeof j.result?.executor_name === 'string' && (
                    <small>
                      {j.result.executor_name} /{' '}
                      {j.result.mode === 'node' ? '节点直存' : '转存网盘'}
                    </small>
                  )}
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
                  <small>{stageName[j.stage] ?? j.stage}</small>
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
                        label={j.status === 'paused' ? '继续' : '重试'}
                        action={() => admin.retryJob(j.id)}
                        message="已重新加入队列"
                        done={done}
                      />
                    )}
                    {j.kind === 'offline_download' && ['queued', 'running'].includes(j.status) && (
                      <Action
                        label="暂停"
                        action={() =>
                          requestData('/api/v1/jobs/' + encodeURIComponent(j.id) + '/pause', {
                            method: 'POST',
                          })
                        }
                        message="任务已暂停"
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
