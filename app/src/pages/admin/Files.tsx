import { useCallback, useState } from 'react';
import { Folder, File, LockKeyhole } from 'lucide-react';
import type { AdminFile, FileDetail } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, bytes, when, useQuery, useResource, value, changed } from './data';
import { Check, Editor, Field, Input } from './forms';
import {
  Action,
  Modal,
  Reload,
  Resource,
  Results,
  SearchBox,
  Select,
  Sort,
  Table,
  OwnerFilter,
} from './ui';

const types = {
  folder: '目录',
  image: '图片',
  pdf: 'PDF',
  doc: '文档',
  video: '音视频',
  archive: '压缩包',
  code: '代码',
};
export default function Files() {
  const { refreshFiles, refreshTrash, refreshShares, refreshUser } = useApp();
  const filters = useQuery({ sort: 'updated_at', order: 'desc' });
  const policies = useResource(admin.listPolicies);
  const source = useResource(admin.listFiles, filters.params);
  const [item, edit] = useState<AdminFile>();
  function done() {
    source.reload();
    void refreshFiles();
    void refreshShares();
    void refreshTrash();
    void refreshUser();
  }
  return (
    <div className="adm-panel">
      <div className="adm-tools">
        <SearchBox label="搜索文件或路径" filters={filters} />
        <OwnerFilter filters={filters} />
        <Resource source={policies}>
          {(ps) => (
            <Select
              name="policy_id"
              label="全部策略"
              filters={filters}
              items={Object.fromEntries(ps.map((p) => [p.id, p.label]))}
            />
          )}
        </Resource>
        <Select
          name="kind"
          filters={filters}
          label="全部项目"
          items={{ file: '文件', folder: '目录' }}
        />
        <Select name="file_type" filters={filters} label="全部类型" items={types} />
        <Sort
          filters={filters}
          items={{
            updated_at: '更新时间',
            created_at: '创建时间',
            display_name: '名称',
            size_bytes: '大小',
          }}
        />
        <Reload reload={source.reload} />
      </div>
      <Results source={source} filters={filters}>
        {({ items }) => (
          <Table head={['文件 / 路径', '大小', '类型', '所有者', '存储策略', '更新时间', '操作']}>
            {items.map((f) => (
              <tr key={f.id}>
                <td>
                  <button className="adm-link" onClick={() => edit(f)}>
                    {f.kind === 'folder' ? <Folder size={16} /> : <File size={16} />}
                    {f.display_name}
                    {f.locked && <LockKeyhole size={14} aria-label="已锁定" />}
                  </button>
                  <small>{f.path}</small>
                </td>
                <td>{f.kind === 'folder' ? '—' : bytes(f.size_bytes)}</td>
                <td>{types[f.file_type] || f.file_type || f.kind}</td>
                <td>
                  {f.owner_name}
                  <small>{f.owner_email}</small>
                </td>
                <td>{f.policy_name || f.policy_id}</td>
                <td>{when(f.updated_at)}</td>
                <td>
                  <div className="adm-row">
                    <button className="adm-link" onClick={() => edit(f)}>
                      详情与编辑
                    </button>
                    <Action
                      label="移入回收站"
                      confirm={'将「' + f.path + '」移入回收站？相关分享将被撤销。'}
                      action={() => admin.deleteFile(f.id)}
                      message="已移入回收站"
                      done={done}
                    />
                    <Action
                      label="彻底删除"
                      confirm={'永久删除「' + f.path + '」及其全部内容？此操作无法撤销。'}
                      action={() => admin.deleteFile(f.id, true)}
                      done={done}
                      message="已彻底删除"
                    />
                  </div>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Results>
      {item && <FileModal id={item.id} close={() => edit(undefined)} done={done} />}
    </div>
  );
}
function FileModal({ id, close, done }: { id: string; close: () => void; done: () => void }) {
  const load = useCallback(() => admin.getFile(id), [id]);
  const source = useResource(load);
  return (
    <Modal title="文件详情" close={close}>
      <Resource source={source}>{(f) => <FileForm f={f} close={close} done={done} />}</Resource>
    </Modal>
  );
}
function FileForm({ f, close, done }: { f: FileDetail; close: () => void; done: () => void }) {
  const [folder, setFolder] = useState({
    id: f.parent_id,
    path: f.path.slice(0, f.path.lastIndexOf('/')) || '/',
  });
  const [open, setOpen] = useState(false);

  return (
    <>
      <dl className="adm-detail">
        <dt>完整路径</dt>
        <dd>{f.path}</dd>
        <dt>所有者</dt>
        <dd>{f.owner_email}</dd>
        {f.kind === 'file' ? (
          <>
            <dt>对象 ID</dt>
            <dd>{f.object_id || '暂无数据'}</dd>
            <dt>对象键</dt>
            <dd>{f.storage_key || '暂无数据'}</dd>
            <dt>SHA256</dt>
            <dd>{f.sha256 || '暂无数据'}</dd>
            <dt>版本数</dt>
            <dd>{f.version_count}</dd>
          </>
        ) : (
          <>
            <dt>子项</dt>
            <dd>{f.child_count}</dd>
          </>
        )}
        <dt>分享数</dt>
        <dd>{f.share_count}</dd>
      </dl>
      <Editor
        close={close}
        done={done}
        save={async (data) => {
          const patch = changed(f, {
            display_name: value(data, 'display_name'),
            parent_id: folder.id,
            locked: data.has('locked'),
          });
          if (Object.keys(patch).length) await admin.updateFile(f.id, patch);
        }}
      >
        <Input label="名称" name="display_name" defaultValue={f.display_name} wide required />
        <Field name="parent_id" label="所在目录" wide>
          <button
            name="parent_id"
            type="button"
            className="adm-secondary"
            onClick={() => setOpen(true)}
          >
            <span>{folder.path}</span>
            <span>选择目录</span>
          </button>
        </Field>
        <Check name="locked" label="锁定" initial={f.locked} />
      </Editor>
      {open && (
        <FolderPicker
          file={f}
          pick={(dir) => {
            setFolder(dir);
            setOpen(false);
          }}
          close={() => setOpen(false)}
        />
      )}
    </>
  );
}
function FolderPicker({
  file,
  pick,
  close,
}: {
  file: AdminFile;
  pick: (dir: { id: string; path: string }) => void;
  close: () => void;
}) {
  const filters = useQuery({ kind: 'folder', owner_id: file.owner_id, limit: '10' });
  const dirs = useResource(admin.listFiles, filters.params);
  return (
    <Modal title="移动到" close={close}>
      <div className="adm-tools">
        <SearchBox label="搜索目录" filters={filters} />
        <button className="adm-link" onClick={() => pick({ id: 'root', path: '/' })}>
          根目录
        </button>
      </div>
      <Results filters={filters} source={dirs}>
        {(page) =>
          page.items.map((dir) => (
            <button
              className="adm-pick"
              disabled={dir.id === file.id}
              key={dir.id}
              onClick={() => pick(dir)}
            >
              {dir.path}
            </button>
          ))
        }
      </Results>
    </Modal>
  );
}
