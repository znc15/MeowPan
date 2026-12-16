import { useState } from 'react';
import type { PurgeResult } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, bytes, useQuery, useResource, when } from './data';
import { Action, OwnerFilter, Reload, Results, SearchBox, Table } from './ui';

export default function Trash() {
  const { refreshFiles, refreshTrash, refreshUser } = useApp();
  const filters = useQuery();
  const source = useResource(admin.listTrash, filters.params);
  const [result, setResult] = useState<PurgeResult>();
  const done = () => {
    source.reload();
    void refreshFiles();
    void refreshTrash();
    void refreshUser();
  };
  return (
    <>
      <div className="adm-actions">
        <Action
          label="清理过期项与孤儿对象"
          confirm="永久清理所有用户的过期项目和孤儿对象？此操作覆盖全部回收站，无法撤销。"
          action={async () => setResult(await admin.purgeExpired())}
          message="已执行清理"
          done={done}
        />
      </div>
      {result && (
        <p
          className={
            result.cleanup_pending ? 'adm-notice mp-status-warn' : 'adm-notice mp-status-success'
          }
        >
          已清理 {result.purged_count} 项和 {result.purged_objects} 个对象，释放{' '}
          {bytes(result.released_bytes)}（{result.released_bytes} B）
          {result.cleanup_pending ? '，部分对象待重试' : ''}
        </p>
      )}
      <div className="adm-panel">
        <div className="adm-tools">
          <SearchBox label="搜索已删除项目" filters={filters} />
          <OwnerFilter filters={filters} />
          <Reload reload={source.reload} />
        </div>
        <Results
          source={source}
          filters={filters}
          summary={(p) => (
            <div className="adm-tools">
              可回收 <strong>{bytes(p.reclaimable_bytes)}</strong> 已过期{' '}
              <strong>{p.expired_count} 项</strong>
            </div>
          )}
        >
          {({ items }) => (
            <Table head={['名称 / 原路径', '所有者', '占用空间', '删除时间', '到期时间', '操作']}>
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
                  <td>{bytes(t.subtree_bytes)}</td>
                  <td>{when(t.deleted_at)}</td>
                  <td>{when(t.purge_at)}</td>
                  <td>
                    <div className="adm-row">
                      <Action
                        label="还原"
                        action={() => admin.restoreTrash(t.id)}
                        message="已还原"
                        done={done}
                      />
                      <Action
                        label="永久删除"
                        confirm={'永久删除「' + t.display_name + '」及其内容？此操作无法撤销。'}
                        action={() => admin.purgeTrash(t.id)}
                        message="已永久删除"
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
