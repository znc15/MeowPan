import type { AppState } from './store';
import type { FileItem, NavKey } from './types';

export const NAV_TITLES: Record<NavKey, string> = {
  files: '我的文件',
  images: '图片',
  docs: '文档',
  media: '视频与音频',
  shares: '我的分享',
  tasks: '离线下载',
  billing: '会员与存储',
  trash: '回收站',
  settings: '存储与设置',
  profile: '个人中心',
  drive: '云盘连接',
  admin: '后台管理与监控',
};

/** Port of the prototype's getVisibleFiles(): search, tag, type and advanced filters plus sorting. */
export function getVisibleFiles(state: AppState): FileItem[] {
  let list = state.files.slice();
  const hasAdv = state.advType !== 'all' || state.advPolicy !== 'all' || state.advSize !== 'all';

  if (state.nav === 'files') {
    const query = state.search.trim().toLowerCase();
    if (query) {
      list = list.filter(
        (f) =>
          f.name.toLowerCase().includes(query) ||
          f.tags.some((tag) => tag.toLowerCase().includes(query)) ||
          Object.values(f.customMeta ?? {}).some((value) => value.toLowerCase().includes(query)) ||
          f.policy.toLowerCase().includes(query),
      );
    } else if (!hasAdv) {
      list = list.filter((f) => f.parentId === state.currentFolderId);
    }
    if (state.activeTag === '★ 星标') list = list.filter((f) => Boolean(f.starred));
    else if (state.activeTag === '图片') list = list.filter((f) => f.type === 'image');
    else if (state.activeTag === '文档')
      list = list.filter((f) => ['pdf', 'doc', 'code'].includes(f.type));
    else if (state.activeTag === '影音') list = list.filter((f) => f.type === 'video');
    else if (state.activeTag !== '全部')
      list = list.filter((f) => f.tags.includes(state.activeTag));
  } else if (state.nav === 'images') {
    list = list.filter((f) => f.type === 'image');
  } else if (state.nav === 'docs') {
    list = list.filter((f) => ['pdf', 'doc', 'code'].includes(f.type));
    if (state.docFilter !== 'all') list = list.filter((f) => f.type === state.docFilter);
  } else if (state.nav === 'media') {
    list = list.filter((f) => f.type === 'video');
    if (state.mediaFilter !== 'all')
      list = list.filter((f) => (f.mediaKind ?? 'video') === state.mediaFilter);
  }

  if (state.search.trim() && state.nav !== 'files') {
    const query = state.search.trim().toLowerCase();
    list = list.filter(
      (f) => f.name.toLowerCase().includes(query) || f.policy.toLowerCase().includes(query),
    );
  }

  if (state.advType !== 'all') {
    list = list.filter((f) =>
      state.advType === 'doc' ? f.type === 'pdf' || f.type === 'doc' : f.type === state.advType,
    );
  }
  if (state.advPolicy !== 'all') list = list.filter((f) => f.policy === state.advPolicy);
  if (state.advSize !== 'all') {
    const MB = 1024 * 1024;
    if (state.advSize === 'small')
      list = list.filter((f) => f.type !== 'folder' && f.size < 10 * MB);
    else if (state.advSize === 'medium')
      list = list.filter((f) => f.size >= 10 * MB && f.size <= 100 * MB);
    else if (state.advSize === 'large') list = list.filter((f) => f.size > 100 * MB);
  }

  list.sort((a, b) => {
    if (a.type === 'folder' && b.type !== 'folder') return -1;
    if (a.type !== 'folder' && b.type === 'folder') return 1;
    let cmp: number;
    if (state.sortBy === 'name') cmp = a.name.localeCompare(b.name, 'zh-CN');
    else if (state.sortBy === 'size') cmp = (a.size || 0) - (b.size || 0);
    else cmp = (a.updatedAt || '').localeCompare(b.updatedAt || '');
    return state.sortDir === 'asc' ? cmp : -cmp;
  });
  return list;
}

export function getBreadcrumbPath(state: AppState): Array<{ id: string; name: string }> {
  if (state.nav !== 'files') return [{ id: state.nav, name: NAV_TITLES[state.nav] }];
  const chain: Array<{ id: string; name: string }> = [];
  let cursor = state.currentFolderId;
  while (cursor && cursor !== 'root') {
    const folder = state.files.find((f) => f.id === cursor);
    if (!folder) break;
    chain.unshift({ id: folder.id, name: folder.name });
    cursor = folder.parentId;
  }
  chain.unshift({ id: 'root', name: NAV_TITLES.files });
  return chain;
}

export function getFilteredShares(state: AppState) {
  return state.shares.filter((s) => {
    const isPrivate = Boolean(s.hasPassword || s.password);
    return state.shareFilter === 'all'
      ? true
      : state.shareFilter === 'private'
        ? isPrivate
        : !isPrivate;
  });
}

export function getFilteredTasks(state: AppState) {
  return state.tasks.filter((task) => {
    if (state.taskFilter === 'all') return true;
    if (state.taskFilter === 'completed') return task.status === 'completed';
    if (state.taskFilter === 'failed') return task.status === 'failed';
    return task.status === 'downloading' || task.status === 'paused';
  });
}

export function getCountLabel(state: AppState): string {
  switch (state.nav) {
    case 'files':
      return `共 ${getVisibleFiles(state).length} 项`;
    case 'images':
      return `共 ${getVisibleFiles(state).length} 张图片`;
    case 'docs':
      return `共 ${getVisibleFiles(state).length} 份文档`;
    case 'media':
      return `共 ${getVisibleFiles(state).length} 个影音`;
    case 'shares':
      return `共 ${getFilteredShares(state).length} 条分享`;
    case 'tasks':
      return `共 ${state.backendJobs.length} 个任务`;
    case 'billing':
      return state.plans.find((p) => p.id === state.membership.tierId)?.nameZh ?? '';
    case 'trash':
      return `共 ${state.trash.length} 项`;
    case 'settings': {
      const activeCount = state.policies.filter((p) => p.enabled !== false).length;
      return `${activeCount} 个存储节点在线`;
    }
    case 'profile':
      return state.user.group;
    case 'drive': {
      const connCount = state.driveConnections.filter((c) => c.status === 'connected').length;
      return connCount > 0 ? `${connCount} 个已连接云盘` : '未连接云盘';
    }
    case 'admin':
      return state.user.role === 'admin' ? '管理员视图' : '运维只读视图';
  }
}
