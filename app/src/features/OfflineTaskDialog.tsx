import { useState } from 'react';
import { Check, ChevronDown, FileUp, Folder, Link2, RefreshCw, Server } from 'lucide-react';
import { api, requestData } from '../lib/api';
import { useApp } from '../lib/store';
import { formatDateTime } from '../lib/i18n';
import { bytes, useAction, useResource } from '../lib/resources';
import FolderPicker from '../components/files/FolderPicker';
import Select from '../components/ui/Select';
import { Popup, Notice } from '../components/ui/Common';
import Spinner from '../components/ui/Spinner';
import './offline-task.css';
import { isNonChineseLocale } from '../lib/appearance';

type Mode = 'drive' | 'node';

type DownloadNode = {
  id: string;
  name: string;
  engine: 'aria2' | 'qbittorrent';
  region: string;
  health: 'online' | 'offline' | 'unknown';
  mode: Mode;
  checked_at?: string;
  speed_limit_kbps: number;
};

const loadNodes = () => requestData<DownloadNode[]>('/api/v1/jobs/offline-nodes');

const skipNodes = async (): Promise<DownloadNode[] | undefined> => undefined;

function NodePicker({
  nodes,
  mode,
  choice,
  changeMode,
  select,
  refresh,
}: {
  nodes: DownloadNode[];
  mode: Mode;
  choice: string;
  changeMode: (mode: Mode) => void;
  select: (id: string) => void;
  refresh: () => void;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const candidates = nodes.filter((n) => n.mode === mode);
  const picked = candidates.find((n) => n.id === choice);
  const online = candidates.filter((n) => n.health === 'online').length;
  const unknown = candidates.filter((n) => n.health === 'unknown').length;
  const states = en
    ? { online: 'Online', offline: 'Offline', unknown: 'Not checked' }
    : { online: '在线', offline: '离线', unknown: '待检测' };
  const labels = en
    ? { drive: 'Save to drive', node: 'Keep on node' }
    : { drive: '转存网盘', node: '仅保存在节点' };
  const automatic = en ? 'Automatic' : '自动选择';
  const autoInfo = [
    online && (en ? `${online} online` : `${online} 个在线`),
    unknown && (en ? `${unknown} not checked` : `${unknown} 个待检测`),
  ]
    .filter(Boolean)
    .join(' / ');
  const available = picked ? picked.health !== 'offline' : !choice && (online || unknown);
  const label = en ? 'Download node' : '执行节点';
  return (
    <div className="mp-field">
      {nodes.some((n) => n.mode !== mode) && (
        <div className="mp-offline-tabs" role="group" aria-label={en ? 'Destination' : '保存位置'}>
          {(['drive', 'node'] as const).map((key) => (
            <button
              type="button"
              key={key}
              aria-pressed={key === mode}
              onClick={() => {
                if (key !== mode) changeMode(key);
              }}
            >
              {mode === key && <Check size={15} />}
              {labels[key]}
            </button>
          ))}
        </div>
      )}
      <div className="mp-split">
        <span className="flex items-center gap-2">
          <Server size={15} />
          {label}
          {mode === 'node' && !nodes.some((n) => n.mode === 'drive') ? ' / ' + labels.node : ''}
        </span>
        <button
          type="button"
          className="mp-text"
          aria-label={en ? 'Refresh nodes' : '刷新节点'}
          onClick={refresh}
        >
          <RefreshCw size={15} />
        </button>
      </div>
      {candidates.length > 0 && (
        <Select
          label={label}
          value={choice}
          onChange={select}
          options={{
            '': automatic,
            ...Object.fromEntries(
              candidates.map((n) => [
                n.id,
                [n.name, n.region, states[n.health]].filter(Boolean).join(' / '),
              ]),
            ),
            ...(choice && !picked ? { [choice]: en ? 'Unavailable' : '节点已不可用' } : {}),
          }}
        />
      )}
      <div role="status" className="mp-sub mp-split">
        {available ? (
          picked ? (
            <span>
              {[
                picked.engine === 'aria2' ? 'Aria2' : 'qBittorrent',
                picked.speed_limit_kbps > 0 ? picked.speed_limit_kbps + ' kbps' : '',
                picked.checked_at
                  ? (en ? 'Checked ' : '检测于 ') + formatDateTime(locale, picked.checked_at)
                  : '',
              ]
                .filter(Boolean)
                .join(' / ')}
            </span>
          ) : (
            <span>{autoInfo}</span>
          )
        ) : (
          <span className="text-[var(--rx-amber-11)]">
            {choice
              ? en
                ? 'Selected node unavailable'
                : '所选节点不可用'
              : candidates.length
                ? en
                  ? 'All nodes offline'
                  : '全部节点已离线'
                : en
                  ? 'No download nodes available'
                  : '暂无可用下载节点'}
          </span>
        )}
        {!available && choice && (
          <button type="button" className="mp-text" onClick={() => select('')}>
            {automatic}
          </button>
        )}
      </div>
    </div>
  );
}

async function encodeTorrent(file: File) {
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
  const en = isNonChineseLocale(state.locale);
  const [choice, select] = useState('');
  const [destination, setDestination] = useState<Mode>();
  const [folder, setFolder] = useState(state.currentFolderId || 'root');
  const [folderName, setFolderName] = useState(state.filePage?.parents[folder]?.name);
  const [pickFolder, expand] = useState(false);
  const [policy, setPolicy] = useState(state.manualPolicyId);
  const [filename, setFilename] = useState('');
  const file = source === 'file';
  const bt = file || /^magnet:/i.test(link.trim());
  const nodes = useResource(bt ? loadNodes : skipNodes);
  const options = nodes.data ?? [];
  const mode: Mode =
    destination ?? (options.length && options.every((n) => n.mode === 'node') ? 'node' : 'drive');
  const save = !bt || (options.length > 0 && mode === 'drive');
  const badFile = file && torrent && (!torrent.size || torrent.size > 1024 * 1024);
  const canSubmit =
    !a.busy &&
    (file ? torrent && !badFile : link.trim()) &&
    (!bt ||
      options.some(
        (n) => n.mode === mode && (!choice || n.id === choice) && n.health !== 'offline',
      ));
  const folderLabel = en ? 'Destination folder' : '目标文件夹';
  const policyLabel = en ? 'Storage policy' : '存储策略';
  const sources = en
    ? { link: 'Link', file: 'Torrent file' }
    : { link: '下载链接', file: '种子文件' };
  return (
    <Popup title={en ? 'Remote download' : '离线下载'}>
      <form
        className="mp-stack mp-offline-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (!canSubmit) return;
          void a.run(
            async () => {
              const job = await api.jobs.createOffline({
                ...(file && torrent
                  ? { torrent_base64: await encodeTorrent(torrent), filename: torrent.name }
                  : {
                      url: link.trim().replace(/^magnet:/i, 'magnet:'),
                      filename: bt ? undefined : filename.trim() || undefined,
                    }),
                node_id: bt && choice ? choice : undefined,
                mode: bt ? mode : undefined,
                parent_id: save ? folder : undefined,
                policy_id: save && policy ? policy : undefined,
              });
              set('backendJobs', (items) => [job, ...items.filter((x) => x.id !== job.id)]);
              set('taskFilter', 'all');
              closeModal();
              goNav('tasks');
            },
            en ? 'Added to tasks' : '已加入任务中心',
          );
        }}
      >
        <fieldset className="mp-stack mp-offline-body mp-scroll" disabled={a.busy}>
          <div
            className="mp-offline-tabs"
            role="group"
            aria-label={en ? 'Download source' : '下载来源'}
          >
            {Object.entries(sources).map(([key, label]) => (
              <button
                type="button"
                key={key}
                aria-pressed={key === source}
                onClick={() => setSource(key)}
              >
                {key === 'link' ? <Link2 size={16} /> : <FileUp size={16} />}
                {label}
              </button>
            ))}
          </div>
          {file ? (
            <div className="mp-field">
              <label
                className="mp-torrent"
                onDragOver={(e) => e.preventDefault()}
                onDrop={(e) => {
                  e.preventDefault();
                  if (!a.busy) setTorrent(e.dataTransfer.files[0]);
                }}
              >
                <FileUp size={20} />
                <span className="min-w-0 flex-1 truncate">
                  {torrent?.name ??
                    (en ? 'Choose or drop a .torrent file' : '选择或拖入 .torrent 文件')}
                </span>
                {torrent && <span className="mp-sub">{bytes(String(torrent.size))}</span>}
                <input
                  className="sr-only"
                  aria-label={en ? 'Choose torrent file' : '选择种子文件'}
                  type="file"
                  accept=".torrent,application/x-bittorrent"
                  onChange={(e) => setTorrent(e.target.files?.[0])}
                />
              </label>
              {badFile && (
                <span role="alert" className="text-[var(--rx-red-11)]">
                  {en
                    ? 'Choose a non-empty .torrent file up to 1 MiB'
                    : '请选择 1 MiB 以内的非空 .torrent 文件'}
                </span>
              )}
            </div>
          ) : (
            <div className="mp-field">
              <input
                aria-label={en ? 'Download URL' : '下载链接'}
                autoFocus
                value={link}
                onChange={(e) => change(e.target.value)}
                type="url"
                autoComplete="off"
                maxLength={8192}
                required
                placeholder="HTTP / HTTPS / Magnet"
              />
            </div>
          )}
          {bt ? (
            nodes.error ? (
              <div className="mp-split">
                <Notice error={nodes.error} />
                <button type="button" className="mp-text" onClick={nodes.reload}>
                  {en ? 'Retry' : '重试'}
                </button>
              </div>
            ) : !nodes.data ? (
              <Spinner />
            ) : (
              <NodePicker
                nodes={options}
                choice={choice}
                select={select}
                mode={mode}
                changeMode={(next) => {
                  setDestination(next);
                  select('');
                }}
                refresh={() => {
                  if (options.length) setDestination(mode);
                  nodes.reload();
                }}
              />
            )
          ) : (
            <label className="mp-field">
              {en ? 'File name (optional)' : '文件名（可选）'}
              <input
                name="filename"
                value={filename}
                onChange={(e) => setFilename(e.target.value)}
                placeholder={en ? 'Use name from link' : '使用链接中的文件名'}
              />
            </label>
          )}
          {save && (
            <>
              <div className="mp-field">
                {folderLabel}
                <button
                  type="button"
                  className="mp-select w-full"
                  aria-label={folderLabel}
                  aria-expanded={pickFolder}
                  onClick={() => expand(!pickFolder)}
                >
                  <Folder size={16} className="shrink-0 text-[var(--rx-amber-11)]" />
                  <span className="min-w-0 flex-1 truncate">
                    {folder === 'root'
                      ? en
                        ? 'My files'
                        : '我的文件'
                      : folderName || (en ? 'Current folder' : '当前文件夹')}
                  </span>
                  <ChevronDown size={16} />
                </button>
                {pickFolder && (
                  <FolderPicker
                    value={folder}
                    onChange={(id, name) => {
                      setFolder(id);
                      setFolderName(name);
                    }}
                    disabled={a.busy}
                  />
                )}
              </div>
              <div className="mp-field">
                {policyLabel}
                <Select
                  label={policyLabel}
                  value={policy}
                  onChange={setPolicy}
                  options={{
                    '': en ? 'Automatic' : '自动选择',
                    ...Object.fromEntries(
                      state.policies.filter((p) => p.enabled && p.id).map((p) => [p.id, p.label]),
                    ),
                  }}
                />
              </div>
            </>
          )}
        </fieldset>
        <Notice error={a.error} />
        <div className="mp-end">
          <button type="button" className="mp-text" onClick={closeModal}>
            {en ? 'Cancel' : '取消'}
          </button>
          <button className="mp-button" disabled={!canSubmit}>
            {a.busy ? (en ? 'Submitting…' : '提交中…') : en ? 'Start download' : '开始下载'}
          </button>
        </div>
      </form>
    </Popup>
  );
}
