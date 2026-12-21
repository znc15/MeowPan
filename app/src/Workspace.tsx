import {
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type DragEvent,
} from 'react';
import { readDrop } from './features/dropEntries';
import { cancelOrphanUploads, watchUploadConnection, type UploadSource } from './features/upload';
import { useApp } from './lib/store';
import { workspaceLoaders } from './lib/routeLoaders';
import Pagination from './components/ui/Pagination';
import Spinner from './components/ui/Spinner';
import { InspectorSkeleton, PageSkeleton } from './components/ui/Skeleton';
import Sidebar from './components/layout/Sidebar';
import Topbar from './components/layout/Topbar';
import MobileNav from './components/layout/MobileNav';
import SheetHeader from './components/layout/SheetHeader';
import FilesWorkspace from './pages/files/FilesWorkspace';
import { NewFolderDialog } from './features/LazyWorkspaceDialogs';
import { Icon } from './components/ui/Icon';
import { isNonChineseLocale } from './lib/appearance';
import type { NavKey } from './lib/types';

const InspectorPanel = lazy(workspaceLoaders.inspector);
const ImagesPage = lazy(workspaceLoaders.images);
const DocLibraryPage = lazy(workspaceLoaders.docs);
const MediaPage = lazy(workspaceLoaders.media);
const SharesPage = lazy(workspaceLoaders.shares);
const TasksPage = lazy(workspaceLoaders.tasks);
const BillingPage = lazy(workspaceLoaders.billing);
const TrashPage = lazy(workspaceLoaders.trash);
const SettingsPage = lazy(workspaceLoaders.settings);
const ProfilePage = lazy(workspaceLoaders.profile);
const CommandPalette = lazy(workspaceLoaders.command);
const TransferWidget = lazy(workspaceLoaders.transferWidget);
const SelectionBar = lazy(() => import('./components/files/SelectionBar'));

const isCommandShortcut = (e: KeyboardEvent) =>
  (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k';

function pageSkeletonVariant(nav: NavKey, viewMode: 'grid' | 'list') {
  switch (nav) {
    case 'images':
      return 'images' as const;
    case 'docs':
      return 'docs' as const;
    case 'media':
      return 'media' as const;
    case 'billing':
      return 'billing' as const;
    case 'settings':
    case 'profile':
      return 'settings' as const;
    case 'shares':
      return 'shares' as const;
    case 'tasks':
      return 'tasks' as const;
    case 'trash':
      return 'trash' as const;
    default:
      return viewMode === 'list' ? ('files-list' as const) : ('files' as const);
  }
}

function PageBody() {
  const { state } = useApp();
  switch (state.nav) {
    case 'files':
      return <FilesWorkspace />;
    case 'images':
      return <ImagesPage />;
    case 'docs':
      return <DocLibraryPage />;
    case 'media':
      return <MediaPage />;
    case 'shares':
      return <SharesPage />;
    case 'tasks':
      return <TasksPage />;
    case 'billing':
      return <BillingPage />;
    case 'trash':
      return <TrashPage />;
    case 'settings':
      return <SettingsPage />;
    case 'profile':
      return <ProfilePage />;
    case 'admin':
      return null;
  }
}

function TransferHost() {
  const { state, set, jobFeed } = useApp();
  const jobs = useSyncExternalStore(jobFeed.subscribe, jobFeed.queue);
  const hasJobs = jobs.length > 0;
  const prevIdsRef = useRef<Set<string>>(new Set());

  useEffect(watchUploadConnection, []);

  useEffect(() => {
    const prev = prevIdsRef.current;
    const ids = new Set(state.transfers.map((t) => t.id));
    const hasNew = [...ids].some((id) => !prev.has(id));
    prevIdsRef.current = ids;
    if (hasNew) set('transferForceVisible', true);
    if (prev.size && !ids.size && !hasJobs) set('transferForceVisible', false);
    cancelOrphanUploads(ids);
  }, [state.transfers, set, hasJobs]);

  if (!state.transferForceVisible) return null;
  return (
    <Suspense fallback={null}>
      <TransferWidget />
    </Suspense>
  );
}

export default function Workspace({
  startUploads,
}: {
  startUploads: (files: UploadSource[]) => void;
}) {
  const { state, set, openModal, closeMenu, turnFilePage, toast } = useApp();
  const {
    filePage,
    workspacePrefs: { page_size: pageSize },
  } = state;
  const filesNav = state.nav === 'files';
  const selectable = filesNav || ['images', 'docs', 'media'].includes(state.nav);
  const inspectorSupported = !['settings', 'profile', 'billing', 'admin', 'tasks'].includes(
    state.nav,
  );
  const showInspector = state.inspectorOpen && inspectorSupported;
  const [dragging, setDragging] = useState(false);
  const [scanned, setScanned] = useState<number>();
  const reader = useRef<AbortController | null>(null);
  const en = isNonChineseLocale(state.locale);
  const scanning = scanned !== undefined;
  const stopScan = () => reader.current?.abort();
  useEffect(() => {
    return () => {
      reader.current?.abort();
      setDragging(false);
    };
  }, [state.user.id, state.nav, state.category?.id, state.currentFolderId]);

  async function handleDrop(event: DragEvent<HTMLElement>) {
    if (!event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    setDragging(false);
    if (!filesNav || reader.current) return;
    const controller = new AbortController();
    reader.current = controller;
    let count = 0;
    // Keep short drops instant; do not rerender the workspace for every scanned file.
    const timer = window.setInterval(() => setScanned(count), 150);
    try {
      const entries = await readDrop(event.dataTransfer, controller.signal, (n) => {
        count = n;
      });
      if (controller.signal.aborted) return;
      if (entries.length) startUploads(entries);
      else toast(en ? 'No files or folders to upload.' : '没有可上传的文件或文件夹', 'info');
    } catch {
      if (!controller.signal.aborted)
        toast(
          en
            ? 'Could not read the selection. Check access and drop it again.'
            : '读取失败，请检查文件访问权限后重新拖入',
          'error',
        );
    } finally {
      window.clearInterval(timer);
      if (reader.current === controller) {
        reader.current = null;
        setScanned(undefined);
      }
    }
  }

  useEffect(() => {
    if (state.overlay) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (isCommandShortcut(event) && !event.isComposing && !event.defaultPrevented) {
        if (document.querySelector('#modal-root:not(.hidden), dialog[open]')) return;
        event.preventDefault();
        if (event.repeat) return;
        closeMenu();
        set('activePopover', 'command');
        return;
      }
      if (reader.current) {
        if (event.key === 'Escape') stopScan();
        return;
      }
      if (event.metaKey || event.ctrlKey || event.altKey) return;
      const target = event.target as HTMLElement | null;
      const typing =
        target?.tagName === 'INPUT' ||
        target?.tagName === 'TEXTAREA' ||
        target?.getAttribute('role') === 'combobox' ||
        target?.isContentEditable;
      if (typing) return;
      if (document.querySelector('#modal-root:not(.hidden)')) return;
      const key = event.key.toLowerCase();
      if (key === 'v' && state.nav === 'files') {
        set('viewMode', state.viewMode === 'grid' ? 'list' : 'grid');
      } else if (key === 'i') {
        set('inspectorOpen', !state.inspectorOpen);
      } else if (key === 'n' && state.nav === 'files') {
        openModal(<NewFolderDialog />);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [state.overlay, state.nav, state.viewMode, state.inspectorOpen, set, openModal, closeMenu]);

  return (
    <>
      <div
        id="mobile-backdrop"
        className="fixed inset-0 z-30 hidden bg-black/45 backdrop-blur-[2px] lg:hidden"
      />
      <Sidebar startUploads={startUploads} />
      <div className="flex min-w-0 flex-1 flex-col pr-0 lg:pr-3">
        <Topbar />
        <div className="relative flex min-h-0 flex-1 gap-3 pb-0 lg:pb-3">
          <main
            id="drop-zone"
            className="md-sheet relative flex min-w-0 flex-1 flex-col overflow-hidden"
            onDragEnter={(event) => {
              if (!filesNav || !event.dataTransfer.types.includes('Files')) return;
              event.preventDefault();
              if (!reader.current) setDragging(true);
            }}
            onDragOver={(event) => {
              if (!event.dataTransfer.types.includes('Files')) return;
              event.preventDefault();
              event.dataTransfer.dropEffect = filesNav && !reader.current ? 'copy' : 'none';
            }}
            onDragLeave={(event) => {
              if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
              setDragging(false);
            }}
            onDrop={handleDrop}
          >
            <SheetHeader />
            <div
              id="content-scroll"
              className="relative flex-1 overflow-y-auto px-4 pb-28 sm:px-5 lg:pb-24"
            >
              {selectable && state.loadingFiles && state.files.length > 0 && (
                <div
                  aria-hidden="true"
                  className="pointer-events-none sticky top-0 z-20 -mx-4 mb-2 h-[2px] overflow-hidden sm:-mx-5"
                >
                  <div className="md-progress-active h-full w-full" />
                </div>
              )}
              <div id="main-content" className="flex min-h-full flex-col">
                <div className="flex flex-1 flex-col">
                  <Suspense
                    fallback={
                      <PageSkeleton variant={pageSkeletonVariant(state.nav, state.viewMode)} />
                    }
                  >
                    <PageBody />
                  </Suspense>
                </div>
              </div>
            </div>

            {selectable && filePage && filePage.total > pageSize && (
              <div id="file-pager" className="mp-hairline-t shrink-0">
                <Pagination
                  page={Math.floor(filePage.offset / pageSize) + 1}
                  pages={Math.ceil(filePage.total / pageSize)}
                  onChange={turnFilePage}
                  disabled={state.loadingFiles}
                />
              </div>
            )}

            {(dragging || scanning) && (
              <div
                id="drag-overlay"
                className={`absolute inset-3 z-30 flex flex-col items-center justify-center gap-2 rounded-[var(--md-radius-inner)] border-[0.5px] border-dashed px-5 text-center ${scanning ? '' : 'pointer-events-none'}`}
                style={{
                  borderColor: 'var(--md-primary)',
                  backgroundColor: 'var(--md-surface-sheet)',
                  color: 'var(--md-on-surface)',
                }}
              >
                {scanning ? (
                  <Spinner className="!min-h-12" label={en ? 'Reading folders' : '正在读取目录'} />
                ) : (
                  <Icon name="upload-cloud" className="h-10 w-10 text-[var(--md-primary)]" />
                )}
                <p className="text-[16px] font-semibold" role="status">
                  {scanning
                    ? en
                      ? 'Reading folders…'
                      : '正在读取目录…'
                    : en
                      ? 'Drop files or folders here'
                      : '松开以上传文件或文件夹'}
                </p>
                <p className="text-[13px] md-text-variant tabular-nums">
                  {scanning
                    ? en
                      ? scanned === 1
                        ? '1 item found'
                        : `${scanned} items found`
                      : `已找到 ${scanned} 项`
                    : state.manualPolicyId
                      ? state.policies.find((p) => p.id === state.manualPolicyId)?.label
                      : en
                        ? 'Automatic storage'
                        : '自动选择存储策略'}
                </p>
                {scanning && (
                  <button
                    type="button"
                    id="cancel-drop-scan"
                    className="mp-tonal"
                    onClick={stopScan}
                  >
                    {en ? 'Cancel' : '取消'}
                  </button>
                )}
              </div>
            )}

            {selectable && state.selectedIds.size > 0 ? (
              <Suspense fallback={null}>
                <SelectionBar />
              </Suspense>
            ) : null}
          </main>

          {inspectorSupported ? (
            <aside
              id="inspector"
              aria-hidden={!showInspector}
              inert={!showInspector}
              className={`md-sheet hidden w-[clamp(344px,24vw,420px)] shrink-0 flex-col overflow-y-auto xl:flex${
                showInspector ? '' : ' inspector-collapsed'
              }`}
            >
              <div
                id="inspector-content"
                className="flex w-[clamp(344px,24vw,420px)] shrink-0 flex-1 flex-col p-5"
              >
                <Suspense fallback={<InspectorSkeleton />}>
                  {showInspector && <InspectorPanel />}
                </Suspense>
              </div>
            </aside>
          ) : null}
        </div>
      </div>

      <MobileNav />
      <TransferHost />
      {state.activePopover === 'command' ? (
        <Suspense fallback={null}>
          <CommandPalette />
        </Suspense>
      ) : null}
    </>
  );
}
