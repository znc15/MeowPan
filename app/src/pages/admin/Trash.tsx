import { useState } from 'react';
import { TableSkeleton, type TableSkeletonColumn } from '../../components/ui/Skeleton';
import type { PurgeResult } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, bytes, useKeepPrevious, useQuery, useResource, when } from './data';
import { Action, ErrorBar, OwnerFilter, Reload, Results, SearchBox, Table } from './ui';
import './file-list.css';
import { isNonChineseLocale } from '../../lib/appearance';

export default function Trash() {
  const {
    refreshFiles,
    refreshTrash,
    refreshUser,
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const head = en
    ? ['Name / Original path', 'Owner', 'Space used', 'Deleted', 'Expires', 'Actions']
    : ['名称 / 原路径', '所有者', '占用空间', '删除时间', '到期时间', '操作'];
  const filters = useQuery();
  const source = useResource(admin.listTrash, filters.params);
  const initialTrash = useKeepPrevious(source.data);
  const [result, setResult] = useState<PurgeResult>();
  const skeletonColumns: TableSkeletonColumn[] = [
    { label: head[0], kind: 'dual' },
    { label: head[1], kind: 'dual', width: '160px' },
    { label: head[2], kind: 'short', width: '110px' },
    { label: head[3], kind: 'text', width: '150px' },
    { label: head[4], kind: 'text', width: '150px' },
    { label: head[5], kind: 'actions', width: '120px', align: 'right' },
  ];
  if (!initialTrash && source.error) {
    return <ErrorBar message={source.error} retry={source.reload} />;
  }
  const done = () => {
    source.reload();
    void refreshFiles();
    void refreshTrash();
    void refreshUser();
  };
  return (
    <>
      <div className="adm-actions">
        {initialTrash ? (
          <Action
            label={en ? 'Purge expired items and orphaned objects' : '清理过期项与孤儿对象'}
            confirm={
              en
                ? 'Permanently delete expired items and orphaned objects for all users? This can’t be undone.'
                : '永久清理所有用户的过期项目和孤儿对象？此操作覆盖全部回收站，无法撤销。'
            }
            action={async () => setResult(await admin.purgeExpired())}
            message={en ? 'Cleanup complete' : '已执行清理'}
            done={done}
          />
        ) : (
          <button type="button" className="adm-link" disabled>
            {en ? 'Purge expired items and orphaned objects' : '清理过期项与孤儿对象'}
          </button>
        )}
      </div>
      {result && (
        <p
          className={
            result.cleanup_pending ? 'adm-notice mp-status-warn' : 'adm-notice mp-status-success'
          }
        >
          {en
            ? `Removed ${result.purged_count} ${result.purged_count === 1 ? 'item' : 'items'} and ${result.purged_objects} ${result.purged_objects === 1 ? 'object' : 'objects'}, freeing `
            : `已清理 ${result.purged_count} 项和 ${result.purged_objects} 个对象，释放 `}
          {bytes(result.released_bytes, locale)}
          {Number(result.released_bytes) >= 1000 &&
            (en ? ` (${result.released_bytes} B)` : `（${result.released_bytes} B）`)}
          {result.cleanup_pending &&
            (en ? '. Some objects are pending retry.' : '，部分对象待重试')}
        </p>
      )}
      <div className="adm-panel adm-file-list">
        <div className="adm-tools">
          <SearchBox label={en ? 'Search deleted items' : '搜索已删除项目'} filters={filters} />
          <OwnerFilter filters={filters} />
          <Reload reload={source.reload} />
        </div>
        <Results
          source={source}
          filters={filters}
          fallback={<TableSkeleton bordered={false} rows={10} columns={skeletonColumns} />}
          summary={(p) => (
            <div className="adm-tools">
              <span>
                {en ? 'Reclaimable' : '可回收'}{' '}
                <strong>{bytes(p.reclaimable_bytes, locale)}</strong>
              </span>
              <span>
                {en ? 'Expired' : '已过期'}{' '}
                <strong>{en ? p.expired_count : `${p.expired_count} 项`}</strong>
              </span>
            </div>
          )}
        >
          {({ items, page }) => (
            <Table head={head} page={page}>
              {items.map((t) => (
                <tr key={t.id}>
                  <td>
                    <strong>{t.display_name}</strong>
                    <small>{t.path}</small>
                  </td>
                  <td>
                    {t.owner_name}
                    <small>{t.owner_email}</small>
                  </td>
                  <td data-label={head[2]} className="whitespace-nowrap">
                    {bytes(t.subtree_bytes, locale)}
                  </td>
                  <td data-label={head[3]}>{when(t.deleted_at, locale)}</td>
                  <td data-label={head[4]}>{when(t.purge_at, locale)}</td>
                  <td>
                    <div className="adm-row">
                      <Action
                        label={en ? 'Restore' : '还原'}
                        action={() => admin.restoreTrash(t.id)}
                        message={en ? 'Restored' : '已还原'}
                        done={done}
                      />
                      <Action
                        label={en ? 'Delete permanently' : '永久删除'}
                        confirm={
                          en
                            ? `Permanently delete “${t.display_name}” and its contents? This can’t be undone.`
                            : `永久删除「${t.display_name}」及其内容？此操作无法撤销。`
                        }
                        action={() => admin.purgeTrash(t.id)}
                        message={en ? 'Permanently deleted' : '已永久删除'}
                        done={done}
                      />
                    </div>
                  </td>
                </tr>
              ))}
            </Table>
          )}
        </Results>
      </div>
    </>
  );
}
