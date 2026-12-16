import { useState } from 'react';
import { api } from '../lib/api';
import { useApp } from '../lib/store';
import { useAction, value } from '../lib/resources';
import Select from '../components/ui/Select';
import { Popup, Notice } from '../components/ui/Common';

export default function OfflineTaskDialog() {
  const { state, goNav, set, closeModal } = useApp();
  const a = useAction();
  const [link, change] = useState('');
  const magnet = link.trim().toLowerCase().startsWith('magnet:');
  const folders = new Map(state.files.filter((f) => f.type === 'folder').map((f) => [f.id, f]));
  function path(id: string) {
    const parts: string[] = [];
    let folder = folders.get(id);
    while (folder) {
      parts.unshift(folder.name);
      folder = folders.get(folder.parentId);
    }
    return '/' + parts.join('/');
  }
  return (
    <Popup title="离线下载">
      <form
        className="mp-stack"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          void a.run(async () => {
            const job = await api.jobs.createOffline({
              url: link.trim(),
              filename: value(data, 'filename') || undefined,
              parent_id: value(data, 'folder') || undefined,
              policy_id: value(data, 'policy') || undefined,
            });
            set('backendJobs', (items) => [job, ...items.filter((x) => x.id !== job.id)]);
            set('taskFilter', 'all');
            closeModal();
            goNav('tasks');
          }, '已加入任务中心');
        }}
      >
        <label className="mp-field">
          下载链接
          <input
            autoFocus
            value={link}
            onChange={(e) => change(e.target.value)}
            type="url"
            autoComplete="off"
            maxLength={8192}
            required
            placeholder="HTTP / HTTPS / Magnet"
          />
        </label>
        {magnet ? (
          <p className="mp-status-info rounded-xl p-3">
            磁力链接将下载到 Aria2 节点，可在任务中心跟踪进度。
          </p>
        ) : (
          <>
            <label className="mp-field">
              文件名（可选）
              <input name="filename" placeholder="使用链接中的文件名" />
            </label>
            <label className="mp-field">
              目标文件夹
              <Select
                name="folder"
                label="目标文件夹"
                defaultValue={folders.has(state.currentFolderId) ? state.currentFolderId : 'root'}
                options={{
                  root: '根目录',
                  ...Object.fromEntries(Array.from(folders.keys(), (id) => [id, path(id)])),
                }}
              />
            </label>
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
          <button className="mp-button" disabled={a.busy || !link.trim()}>
            开始下载
          </button>
        </div>
      </form>
    </Popup>
  );
}
