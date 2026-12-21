import { lazy, Suspense, useCallback } from 'react';
import { useApp } from '../../lib/store';
import type { FileItem, MenuItem } from '../../lib/types';
import { isNonChineseLocale } from '../../lib/appearance';
import { DialogSkeleton } from '../ui/Skeleton';
import { useFileActions } from './fileUtils';
export { FileImagePreview } from './FileImagePreview';

const LazyFilePreview = lazy(() => import('./FilePreview'));
const LazyShareDialog = lazy(() => import('./ShareDialog'));
const LazyRenameDialog = lazy(() => import('./RenameDialog'));
const LazyMoveDialog = lazy(() =>
  import('./DestinationDialog').then((m) => ({ default: m.MoveDialog })),
);
const LazyDirectLinks = lazy(() =>
  import('./FileExtras').then((m) => ({ default: m.DirectLinks })),
);
const LazyClassifyDialog = lazy(() =>
  import('../../features/CategoryDialogs').then((m) => ({ default: m.ClassifyDialog })),
);

export function PreviewDialog({ file }: { file: FileItem }) {
  const { openModal } = useApp();
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyFilePreview
        file={file}
        onShare={(current) => openModal(<ShareDialog file={current} />)}
        onLinks={(current) => openModal(<DirectLinksDialog file={current} />)}
      />
    </Suspense>
  );
}

export function ShareDialog(props: { file: FileItem } | { files: FileItem[] }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyShareDialog {...props} />
    </Suspense>
  );
}

export function RenameDialog({ file }: { file: FileItem }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyRenameDialog file={file} />
    </Suspense>
  );
}

export function MoveDialog({ ids, copy }: { ids: string[]; copy?: boolean }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyMoveDialog ids={ids} copy={copy} />
    </Suspense>
  );
}

export function DirectLinksDialog({ file }: { file: FileItem }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyDirectLinks file={file} />
    </Suspense>
  );
}

function ClassifyModal({ ids }: { ids: string[] }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyClassifyDialog ids={ids} />
    </Suspense>
  );
}

export function useFileContextMenu() {
  const { state, set, patch, openMenu, openModal, goNav } = useApp();
  const canDownload = state.features.download_enabled;
  const canLink = canDownload && state.features.public_share_enabled !== false;
  const en = isNonChineseLocale(state.locale);
  const { trashItems, duplicateFile, downloadFile, downloadZip } = useFileActions();

  return useCallback(
    (file: FileItem, x: number, y: number) => {
      set('inspectedId', file.id);
      const items: MenuItem[] = [];
      if (file.type === 'folder') {
        items.push({
          icon: 'folder-open',
          label: '打开目录',
          onClick: () => {
            goNav('files');
            patch({ currentFolderId: file.id, selectedIds: new Set<string>(), inspectedId: null });
          },
        });
      } else {
        items.push({
          icon: 'eye',
          label: '在线预览',
          onClick: () => openModal(<PreviewDialog file={file} />),
        });
        items.push({
          icon: 'link-2',
          label: canLink ? '获取直链' : en ? 'Manage links' : '管理直链',
          onClick: () => openModal(<DirectLinksDialog file={file} />),
        });
      }
      if (canDownload) {
        const folder = file.type === 'folder';
        items.push({
          icon: 'download',
          label: folder ? (en ? 'Download ZIP' : '打包下载') : en ? 'Download' : '下载',
          onClick: () => (folder ? downloadZip([file]) : downloadFile(file)),
        });
      }
      items.push(
        {
          icon: 'share-2',
          label: '创建分享',
          onClick: () => openModal(<ShareDialog file={file} />),
        },
        {
          icon: 'tags',
          label: '管理分类',
          onClick: () => openModal(<ClassifyModal ids={[file.id]} />),
        },
        {
          icon: 'copy',
          label: en ? 'Duplicate' : '创建副本',
          onClick: () => void duplicateFile(file),
        },
        {
          icon: 'folder-plus',
          label: en ? 'Copy to…' : '复制到…',
          onClick: () => openModal(<MoveDialog ids={[file.id]} copy />),
        },
        {
          icon: 'folder-input',
          label: en ? 'Move to…' : '移动到…',
          onClick: () => openModal(<MoveDialog ids={[file.id]} />),
        },
        { icon: 'pencil', label: '重命名', onClick: () => openModal(<RenameDialog file={file} />) },
        {
          icon: 'panel-right',
          label: '查看详情',
          onClick: () => patch({ inspectedId: file.id, inspectorOpen: true }),
        },
      );
      items.push({
        icon: 'trash-2',
        label: '移至回收站',
        onClick: () => void trashItems([file.id]),
        danger: true,
        divider: true,
      });
      openMenu(x, y, items);
    },
    [
      set,
      patch,
      openMenu,
      openModal,
      goNav,
      duplicateFile,
      trashItems,
      downloadFile,
      downloadZip,
      canDownload,
      canLink,
      en,
    ],
  );
}
