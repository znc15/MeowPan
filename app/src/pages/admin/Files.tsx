import { useCallback, useState } from 'react';
import { Folder, File, LockKeyhole } from 'lucide-react';
import {
  FormSectionSkeleton,
  ListSkeleton,
  TableSkeleton,
  type TableSkeletonColumn,
} from '../../components/ui/Skeleton';
import type { AdminFile, FileDetail } from '../../lib/api';
import { messages } from '../../lib/i18n';
import { useApp } from '../../lib/store';
import { admin, bytes, when, useKeepPrevious, useQuery, useResource, value, changed } from './data';
import { Check, Editor, Field, Input } from './forms';
import {
  Action,
  ErrorBar,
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
import './file-list.css';
import { isNonChineseLocale } from '../../lib/appearance';

export default function Files() {
  const {
    refreshFiles,
    refreshTrash,
    refreshUser,
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const types = en
    ? {
        folder: 'Folder',
        image: 'Image',
        pdf: 'PDF',
        doc: 'Document',
        video: 'Media',
        archive: 'Archive',
        code: 'Code',
      }
    : {
        folder: '目录',
        image: '图片',
        pdf: 'PDF',
        doc: '文档',
        video: '音视频',
        archive: '压缩包',
        code: '代码',
      };
  const sort = en
    ? { updated_at: 'Updated', created_at: 'Created', display_name: 'Name', size_bytes: 'Size' }
    : { updated_at: '更新时间', created_at: '创建时间', display_name: '名称', size_bytes: '大小' };
  const head = en
    ? ['File / Path', 'Size', 'Type', 'Owner', 'Storage policy', 'Updated', 'Actions']
    : ['文件 / 路径', '大小', '类型', '所有者', '存储策略', '更新时间', '操作'];
  const filters = useQuery({ sort: 'updated_at', order: 'desc' });
  const policies = useResource(admin.listPolicies);
  const source = useResource(admin.listFiles, filters.params);
  const policyList = useKeepPrevious(policies.data);
  const initialFiles = useKeepPrevious(source.data);
  const [item, edit] = useState<AdminFile>();
  if (!policyList && policies.error) {
    return (
      <ErrorBar
        message={policies.error}
        retry={() => {
          policies.reload();
          if (source.error) source.reload();
        }}
      />
    );
  }
  if (!initialFiles && source.error) {
    return <ErrorBar message={source.error} retry={source.reload} />;
  }
  const skeletonColumns: TableSkeletonColumn[] = [
    { label: head[0], kind: 'avatar-text' },
    { label: head[1], kind: 'short', width: '92px' },
    { label: head[2], kind: 'badge', width: '90px' },
    { label: head[3], kind: 'avatar-text', width: '160px' },
    { label: head[4], kind: 'short', width: '110px' },
    { label: head[5], kind: 'text', width: '150px' },
    { label: head[6], kind: 'actions', width: '100px', align: 'right' },
  ];
  const loadingInitial = !policyList || !initialFiles;
  function done() {
    source.reload();
    void refreshFiles();
    void refreshTrash();
    void refreshUser();
  }
  return (
    <div className="adm-panel adm-file-list">
      <div className="adm-tools">
        <SearchBox label={en ? 'Name or path' : '搜索文件或路径'} filters={filters} />
        <OwnerFilter filters={filters} />
        <Select
          name="policy_id"
          label={en ? 'All policies' : '全部策略'}
          filters={filters}
          items={Object.fromEntries((policyList ?? []).map((p) => [p.id, p.label]))}
        />
        <Select
          name="kind"
          filters={filters}
          label={en ? 'All items' : '全部项目'}
          items={en ? { file: 'Files', folder: 'Folders' } : { file: '文件', folder: '目录' }}
        />
        <Select
          name="file_type"
          filters={filters}
          label={en ? 'All types' : '全部类型'}
          items={types}
        />
        <Sort filters={filters} items={sort} />
        <Reload reload={source.reload} />
      </div>
      {loadingInitial ? (
        <TableSkeleton variant="admin" bordered={false} rows={10} columns={skeletonColumns} />
      ) : (
        <Results
          source={source}
          filters={filters}
          fallback={
            <TableSkeleton variant="admin" bordered={false} rows={10} columns={skeletonColumns} />
          }
        >
          {({ items, page }) => (
            <Table head={head} page={page}>
              {items.map((f) => (
                <tr key={f.id}>
                  <td>
                    <button className="adm-link" onClick={() => edit(f)}>
                      {f.kind === 'folder' ? <Folder size={16} /> : <File size={16} />}
                      {f.display_name}
                      {f.locked && <LockKeyhole size={14} aria-label={en ? 'Locked' : '已锁定'} />}
                    </button>
                    <small>{f.path}</small>
                  </td>
                  <td data-label={head[1]} className="whitespace-nowrap">
                    {f.kind === 'folder' ? '—' : bytes(f.size_bytes, locale)}
                  </td>
                  <td data-label={head[2]} className="whitespace-nowrap">
                    {types[f.file_type] || f.file_type || f.kind}
                  </td>
                  <td>
                    {f.owner_name}
                    <small>{f.owner_email}</small>
                  </td>
                  <td data-label={head[4]}>{f.policy_name || f.policy_id}</td>
                  <td data-label={head[5]}>{when(f.updated_at, locale)}</td>
                  <td>
                    <div className="adm-row">
                      <button className="adm-link" onClick={() => edit(f)}>
                        {en ? 'View and edit' : '详情与编辑'}
                      </button>
                      <Action
                        label={en ? 'Move to trash' : '移入回收站'}
                        confirm={
                          en
                            ? `Move “${f.path}” to trash? Related share links will be revoked.`
                            : `将「${f.path}」移入回收站？相关分享将被撤销。`
                        }
                        action={() => admin.deleteFile(f.id)}
                        message={en ? 'Moved to trash' : '已移入回收站'}
                        done={done}
                      />
                      <Action
                        label={en ? 'Delete permanently' : '彻底删除'}
                        confirm={
                          en
                            ? `Permanently delete “${f.path}” and all its contents? This can’t be undone.`
                            : `永久删除「${f.path}」及其全部内容？此操作无法撤销。`
                        }
                        action={() => admin.deleteFile(f.id, true)}
                        done={done}
                        message={en ? 'Permanently deleted' : '已彻底删除'}
                      />
                    </div>
                  </td>
                </tr>
              ))}
            </Table>
          )}
        </Results>
      )}
      {item && <FileModal id={item.id} close={() => edit(undefined)} done={done} />}
    </div>
  );
}
function FileModal({ id, close, done }: { id: string; close: () => void; done: () => void }) {
  const en = isNonChineseLocale(useApp().state.locale);
  const load = useCallback(() => admin.getFile(id), [id]);
  const source = useResource(load);
  return (
    <Modal title={en ? 'File details' : '文件详情'} close={close}>
      <Resource
        source={source}
        fallback={<FormSectionSkeleton sections={1} fieldsPerSection={3} />}
      >
        {(f) => <FileForm f={f} close={close} done={done} />}
      </Resource>
    </Modal>
  );
}
function FileForm({ f, close, done }: { f: FileDetail; close: () => void; done: () => void }) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const { noData } = messages[locale];
  const [folder, setFolder] = useState({
    id: f.parent_id,
    path: f.path.slice(0, f.path.lastIndexOf('/')) || '/',
  });
  const [open, setOpen] = useState(false);

  return (
    <>
      <dl className="adm-detail">
        <dt>{en ? 'Full path' : '完整路径'}</dt>
        <dd>{f.path}</dd>
        <dt>{en ? 'Owner' : '所有者'}</dt>
        <dd>{f.owner_email}</dd>
        {f.kind === 'file' ? (
          <>
            <dt>{en ? 'Object ID' : '对象 ID'}</dt>
            <dd>{f.object_id || noData}</dd>
            <dt>{en ? 'Object key' : '对象键'}</dt>
            <dd>{f.storage_key || noData}</dd>
            <dt>SHA256</dt>
            <dd>{f.sha256 || noData}</dd>
            <dt>{en ? 'Versions' : '版本数'}</dt>
            <dd>{f.version_count}</dd>
          </>
        ) : (
          <>
            <dt>{en ? 'Items' : '子项'}</dt>
            <dd>{f.child_count}</dd>
          </>
        )}
        <dt>{en ? 'Shares' : '分享数'}</dt>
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
        <Input
          label={en ? 'Name' : '名称'}
          name="display_name"
          defaultValue={f.display_name}
          wide
          required
        />
        <Field name="parent_id" label={en ? 'Parent folder' : '所在目录'} wide>
          <button
            name="parent_id"
            type="button"
            className="adm-secondary"
            onClick={() => setOpen(true)}
          >
            <span>{folder.path}</span>
            <span className="shrink-0">{en ? 'Choose folder' : '选择目录'}</span>
          </button>
        </Field>
        <Check name="locked" label={en ? 'Lock' : '锁定'} initial={f.locked} />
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
  const en = isNonChineseLocale(useApp().state.locale);
  const filters = useQuery({ kind: 'folder', owner_id: file.owner_id, limit: '10' });
  const dirs = useResource(admin.listFiles, filters.params);
  return (
    <Modal title={en ? 'Move to' : '移动到'} close={close}>
      <div className="adm-tools">
        <SearchBox label={en ? 'Search folders' : '搜索目录'} filters={filters} />
        <button className="adm-link" onClick={() => pick({ id: 'root', path: '/' })}>
          {en ? 'Root folder' : '根目录'}
        </button>
      </div>
      <Results filters={filters} source={dirs} fallback={<ListSkeleton rows={5} />}>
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
