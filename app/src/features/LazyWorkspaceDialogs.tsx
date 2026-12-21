import { lazy, Suspense } from 'react';
import { DialogSkeleton } from '../components/ui/Skeleton';
import type { FileItem } from '../lib/types';

const LazyNewFolderDialog = lazy(() =>
  import('./FileCreateDialogs').then((m) => ({ default: m.NewFolderDialog })),
);
const LazyNewMarkdownDialog = lazy(() =>
  import('./FileCreateDialogs').then((m) => ({ default: m.NewMarkdownDialog })),
);
const LazyMobileCreatePanel = lazy(() =>
  import('./FileCreateDialogs').then((m) => ({ default: m.MobileCreatePanel })),
);
const LazyOfflineTaskDialog = lazy(() => import('./OfflineTaskDialog'));
const LazyBatchRenameDialog = lazy(() =>
  import('../components/files/BatchRenameDialog').then((m) => ({
    default: m.BatchRenameDialog,
  })),
);
const LazyArchiveDialog = lazy(() =>
  import('./FileApps').then((m) => ({ default: m.ArchiveDialog })),
);

export function NewFolderDialog() {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyNewFolderDialog />
    </Suspense>
  );
}

export function NewMarkdownDialog() {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyNewMarkdownDialog />
    </Suspense>
  );
}

export function MobileCreatePanel() {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyMobileCreatePanel />
    </Suspense>
  );
}

export function OfflineTaskDialog() {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyOfflineTaskDialog />
    </Suspense>
  );
}

export function BatchRenameDialog({ files }: { files: FileItem[] }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyBatchRenameDialog files={files} />
    </Suspense>
  );
}

export function ArchiveDialog({ files, extract }: { files: FileItem[]; extract?: boolean }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyArchiveDialog files={files} extract={extract} />
    </Suspense>
  );
}
