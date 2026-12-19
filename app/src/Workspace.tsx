import { lazy, Suspense, useEffect, useState } from 'react';
import { useApp } from './lib/store';
import Pagination from './components/ui/Pagination';
import Spinner from './components/ui/Spinner';
import Sidebar from './components/layout/Sidebar';
import Topbar from './components/layout/Topbar';
import MobileNav from './components/layout/MobileNav';
import SheetHeader from './components/layout/SheetHeader';
import TransferWidget from './components/layout/TransferWidget';
import SelectionBar from './components/files/SelectionBar';
import FilesWorkspace from './pages/files/FilesWorkspace';
import CommandPalette from './components/CommandPalette';
import { NewFolderDialog } from './features/FileCreateDialogs';
import Announcement from './features/Announcement';
import { Icon } from './components/ui/Icon';

const InspectorPanel = lazy(() => import('./components/files/InspectorPanel'));
const ImagesPage = lazy(() => import('./pages/categories/ImagesPage'));
const DocLibraryPage = lazy(() => import('./pages/categories/DocLibraryPage'));
const MediaPage = lazy(() => import('./pages/categories/MediaPage'));
const SharesPage = lazy(() => import('./pages/SharesPage'));
const TasksPage = lazy(() => import('./pages/TasksPage'));
const BillingPage = lazy(() => import('./pages/BillingPage'));
const TrashPage = lazy(() => import('./pages/TrashPage'));
const SettingsPage = lazy(() => import('./pages/SettingsPage'));
const ProfilePage = lazy(() => import('./pages/ProfilePage'));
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

export default function Workspace({ startUploads }: { startUploads: (files: File[]) => void }) {
  const { state, set, openModal, turnFilePage } = useApp();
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

  useEffect(() => {
    if (state.overlay) return;
    const onKeyDown = (event: KeyboardEvent) => {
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
  }, [state.overlay, state.nav, state.viewMode, state.inspectorOpen, set, openModal]);

  return (
    <>
      <div
        id="mobile-backdrop"
        className="fixed inset-0 z-30 hidden bg-black/45 backdrop-blur-[2px] lg:hidden"
      />
      <Sidebar />
      <div className="flex min-w-0 flex-1 flex-col pr-0 lg:pr-3">
        <Topbar />
        <div className="relative flex min-h-0 flex-1 gap-3 pb-0 lg:pb-3">
          <main
            id="drop-zone"
            className="md-sheet relative flex min-w-0 flex-1 flex-col overflow-hidden"
            onDragEnter={(event) => {
              if (state.nav !== 'files' || !event.dataTransfer.types.includes('Files')) return;
              event.preventDefault();
              setDragging(true);
            }}
            onDragOver={(event) => {
              if (state.nav !== 'files' || !event.dataTransfer.types.includes('Files')) return;
              event.preventDefault();
            }}
            onDragLeave={(event) => {
              if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
              setDragging(false);
            }}
            onDrop={(event) => {
              if (state.nav !== 'files' || !event.dataTransfer.types.includes('Files')) return;
              event.preventDefault();
              setDragging(false);
              const dropped = Array.from(event.dataTransfer.files);
              if (dropped.length === 0) return;
              startUploads(dropped);
            }}
          >
            <SheetHeader />
            <div id="content-scroll" className="flex-1 overflow-y-auto px-4 pb-28 sm:px-5 lg:pb-24">
              {state.siteAnnouncement && !state.overlay && (
                <Announcement key={state.user.id + ':' + state.siteAnnouncement} />
              )}
              <div id="main-content">
                <div
                  key={`${state.nav}:${state.currentFolderId}:${state.viewMode}`}
                  className={state.animateEntrance ? 'md-view-enter md-stagger' : ''}
                >
                  <Suspense fallback={<Spinner />}>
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

            <div
              id="drag-overlay"
              className={`pointer-events-none absolute inset-4 z-30 flex-col items-center justify-center rounded-[24px] border-2 border-dashed backdrop-blur-[2px] ${
                dragging ? 'flex' : 'hidden'
              }`}
              style={{
                borderColor: 'var(--md-primary)',
                backgroundColor: 'color-mix(in srgb, var(--md-primary-container) 88%, transparent)',
                color: 'var(--md-on-primary-container)',
              }}
            >
              <div
                className="mb-3 flex h-16 w-16 items-center justify-center rounded-3xl"
                style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
              >
                <Icon name="upload-cloud" className="h-8 w-8" />
              </div>
              <p className="text-base font-semibold">松开鼠标，上传到当前目录</p>
              <p className="mt-1 text-xs opacity-80">
                {state.manualPolicyId
                  ? state.policies.find((p) => p.id === state.manualPolicyId)?.label
                  : state.locale === 'en-US'
                    ? 'Automatic'
                    : '自动选择'}
              </p>
            </div>

            {selectable ? <SelectionBar /> : null}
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
                <Suspense fallback={<Spinner className="flex-1" />}>
                  {showInspector && <InspectorPanel />}
                </Suspense>
              </div>
            </aside>
          ) : null}
        </div>
      </div>

      <MobileNav />
      <TransferWidget />
      <CommandPalette />
    </>
  );
}
