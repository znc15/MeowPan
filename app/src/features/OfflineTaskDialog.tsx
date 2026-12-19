import { useState } from 'react';
import { requestData, type JobDTO } from '../lib/api';
import { useApp } from '../lib/store';
import { useAction, useResource, value } from '../lib/resources';
import FolderPicker from '../components/files/FolderPicker';
import Select from '../components/ui/Select';
import { Popup, Notice, Readout } from '../components/ui/Common';

type DownloadNode = {
  id: string;
  name: string;
  engine: 'aria2' | 'qbittorrent';
  region: string;
  health: 'online' | 'offline' | 'unknown';
  mode: 'drive' | 'node';
  speed_limit_kbps: number;
};

const loadNodes = () => requestData<DownloadNode[]>('/api/v1/jobs/offline-nodes');

function nodeTitle(node: DownloadNode) {
  return [
    node.name,
    node.region,
    node.engine === 'aria2' ? 'Aria2' : 'qBittorrent',
    node.speed_limit_kbps ? node.speed_limit_kbps + ' kbps' : '',
    node.mode === 'drive' ? '转存网盘' : '节点直存',
    node.health === 'offline' ? '离线' : node.health === 'online' ? '在线' : '',
  ]
    .filter(Boolean)
    .join(' / ');
}

async function encodeTorrent(file: File) {
  if (!file.size || file.size > 1024 * 1024) throw new Error('请选择 1 MiB 以内的种子文件');
  const bytes = new Uint8Array(await file.arrayBuffer());
  let raw = '';
  for (let i = 0; i < bytes.length; i += 8192)
    raw += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(raw);
}

export default function OfflineTaskDialog() {
  const { state, goNav, set, closeModal } = useApp();
  const a = useAction();
  const [link, change] = useState('');
  const [torrent, setTorrent] = useState<File>();
  const [source, setSource] = useState('link');
  const [choice, select] = useState('');
  const [folder, setFolder] = useState(state.currentFolderId || 'root');
  const nodes = useResource(loadNodes);
  const file = source === 'file';
  const bt = file || link.trim().toLowerCase().startsWith('magnet:');
  const options = nodes.data ?? [];
  const node =
    options.find((n) => n.id === choice) ??
    options.find((n) => n.health !== 'offline' && n.mode === 'drive') ??
    options.find((n) => n.health !== 'offline') ??
    options[0];
  const save = !bt || node?.mode === 'drive';
  return (
    <Popup title="离线下载">
      <form
        className="mp-stack"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          void a.run(async () => {
            const job = await requestData<JobDTO>('/api/v1/jobs/offline', {
              method: 'POST',
              body: {
                ...(file && torrent
                  ? { torrent_base64: await encodeTorrent(torrent), filename: torrent.name }
                  : { url: link.trim(), filename: value(data, 'filename') || undefined }),
                node_id: bt ? node?.id : undefined,
                parent_id: save ? folder : undefined,
                policy_id: save ? value(data, 'policy') || undefined : undefined,
              },
            });
            set('backendJobs', (items) => [job, ...items.filter((x) => x.id !== job.id)]);
            set('taskFilter', 'all');
            closeModal();
            goNav('tasks');
          }, '已加入任务中心');
        }}
      >
        <div className="mp-row" role="group" aria-label="下载来源">
          {Object.entries({ link: '下载链接', file: '种子文件' }).map(([key, label]) => (
            <button
              type="button"
              key={key}
              aria-pressed={source === key}
              className={source === key ? 'mp-tonal' : 'mp-text'}
              onClick={() => {
                setSource(key);
                if (key === 'link') setTorrent(undefined);
              }}
            >
              {label}
            </button>
          ))}
        </div>
        <div className="mp-field">
          {file ? (
            <input
              aria-label="选择种子文件"
              type="file"
              accept=".torrent,application/x-bittorrent"
              required
              onChange={(e) => setTorrent(e.target.files?.[0])}
            />
          ) : (
            <input
              aria-label="下载链接"
              autoFocus
              value={link}
              onChange={(e) => change(e.target.value)}
              type="url"
              autoComplete="off"
              maxLength={8192}
              required
              placeholder="HTTP / HTTPS / Magnet"
            />
          )}
        </div>
        {bt ? (
          <Readout source={nodes}>
            {(items) =>
              items.length ? (
                <div className="mp-field">
                  执行节点
                  <Select
                    label="执行节点"
                    value={node?.id}
                    onChange={select}
                    options={Object.fromEntries(items.map((n) => [n.id, nodeTitle(n)]))}
                  />
                  {!save && (
                    <span className="mp-status-info rounded-lg p-2">文件仅保存在下载节点。</span>
                  )}
                  {node?.health === 'offline' && (
                    <span className="mp-status-warn flex items-center justify-between rounded-lg p-2">
                      节点离线
                      <button type="button" className="underline" onClick={nodes.reload}>
                        刷新节点
                      </button>
                    </span>
                  )}
                </div>
              ) : (
                <div className="mp-row">
                  <span>暂无可用下载节点</span>
                  <button type="button" className="mp-text" onClick={nodes.reload}>
                    刷新
                  </button>
                </div>
              )
            }
          </Readout>
        ) : (
          <label className="mp-field">
            文件名（可选）
            <input name="filename" placeholder="使用链接中的文件名" />
          </label>
        )}
        {save && (
          <>
            <div className="mp-field">
              目标文件夹
              <FolderPicker value={folder} onChange={(id) => setFolder(id)} disabled={a.busy} />
            </div>
            <label className="mp-field">
              存储策略
              <Select
                name="policy"
                label="存储策略"
                defaultValue={state.defaultPolicyId}
                options={{
                  '': '用户组默认策略',
                  ...Object.fromEntries(
                    state.policies.filter((p) => p.enabled && p.id).map((p) => [p.id, p.label]),
                  ),
                }}
              />
            </label>
          </>
        )}
        <Notice error={a.error} />
        <div className="mp-end">
          <button className="mp-text" type="button" onClick={closeModal}>
            取消
          </button>
          <button
            className="mp-button"
            disabled={
              a.busy ||
              (file ? !torrent : !link.trim()) ||
              (bt && (!node || node.health === 'offline'))
            }
          >
            {a.busy ? '提交中…' : '开始下载'}
          </button>
        </div>
      </form>
    </Popup>
  );
}
