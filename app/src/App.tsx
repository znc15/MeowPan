import { Component, lazy, Suspense, useEffect, type ReactNode } from 'react';
import Spinner from './components/ui/Spinner';
import { AppProvider, useApp } from './lib/store';
import { installShotHook } from './lib/shot';
import { installMaterialRipple } from './lib/motion';
import { AdminGate, AdminSkeleton } from './pages/admin/AdminGate';
import { useUploadQueue } from './features/upload';
import { watchDownloads } from './features/fileDownload';
import { abortArchives } from './features/download';

const resetToken =
  location.pathname === '/login' ? new URLSearchParams(location.hash.slice(1)).get('reset') : null;
if (resetToken) history.replaceState({}, '', '/login');

const Workspace = lazy(() => import('./Workspace'));
const HomeOverlay = lazy(() => import('./overlays/HomeOverlay'));
const AuthOverlay = lazy(() => import('./overlays/AuthOverlay'));
const DownloadOverlay = lazy(() => import('./overlays/DownloadOverlay'));
const ApiDocsOverlay = lazy(() => import('./overlays/ApiDocsOverlay'));
const ShareOverlay = lazy(() => import('./overlays/ShareOverlay'));
const ReportStatus = lazy(() => import('./pages/ReportStatus'));
const AdminShell = lazy(() => import('./pages/admin/AdminShell'));

function Shell() {
  const { state, patch, set } = useApp();
  const { startUploads } = useUploadQueue();
  useEffect(() => abortArchives, [state.user.id]);
  useEffect(watchDownloads, [state.user.id]);
  useEffect(() => {
    document.body.dataset.ready = '1';
  }, []);

  useEffect(() => installMaterialRipple(), []);

  useEffect(() => {
    // A pinned desktop inspector must not become a blocking mobile drawer.
    const desktop = window.matchMedia('(min-width: 1280px)');
    const collapse = () => {
      if (!desktop.matches) set('inspectorOpen', false);
    };
    desktop.addEventListener('change', collapse);
    return () => desktop.removeEventListener('change', collapse);
  }, [set]);

  useEffect(() => {
    if (!import.meta.env.DEV) return;
    installShotHook(patch);
    return () => {
      delete window.__shot;
    };
  }, [patch]);

  if (state.bootstrapFailed && !state.guestShareToken) return <LoadFailure connection />;
  if (!state.authReady && !state.guestShareToken) return <AdminSkeleton />;
  if (resetToken)
    return (
      <Suspense fallback={<AdminSkeleton />}>
        <AuthOverlay resetToken={resetToken} />
      </Suspense>
    );
  if (state.nav === 'admin')
    return (
      <AdminGate>
        <Suspense fallback={<AdminSkeleton />}>
          <AdminShell />
        </Suspense>
      </AdminGate>
    );
  return (
    <div id="app" className="md-shell flex h-screen w-screen overflow-hidden">
      {state.authenticated && state.overlay !== 'share' && state.overlay !== 'auth' && (
        <Suspense fallback={<Spinner className="w-full" />}>
          <Workspace startUploads={startUploads} />
        </Suspense>
      )}
      <Suspense fallback={<Spinner className="md-shell fixed inset-0 z-50" />}>
        {state.overlay === 'home' ? <HomeOverlay /> : null}
        {state.overlay === 'share' ? <ShareOverlay /> : null}
        {state.overlay === 'auth' ? <AuthOverlay /> : null}
        {state.overlay === 'download' ? <DownloadOverlay /> : null}
        {state.overlay === 'docs' ? <ApiDocsOverlay /> : null}
      </Suspense>
    </div>
  );
}

function LoadFailure({ connection = false }: { connection?: boolean }) {
  const en = document.documentElement.lang === 'en-US';
  return (
    <main className="md-shell grid min-h-dvh place-items-center p-6">
      <div role="alert" className="grid justify-items-center gap-4 text-center">
        <h1 className="text-lg font-semibold md-text">
          {connection
            ? en
              ? 'Could not connect to the drive'
              : '暂时无法连接网盘'
            : en
              ? 'Page could not load'
              : '页面加载失败'}
        </h1>
        <button type="button" className="mp-button" onClick={() => location.reload()}>
          {connection ? (en ? 'Retry' : '重新连接') : en ? 'Reload page' : '重新加载页面'}
        </button>
      </div>
    </main>
  );
}

class PageBoundary extends Component<{ children: ReactNode }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    return this.state.failed ? <LoadFailure /> : this.props.children;
  }
}

export default function App() {
  return (
    <PageBoundary>
      <Routes />
    </PageBoundary>
  );
}

function Routes() {
  const report = /^\/reports\/(report-[a-f0-9-]+)\/?$/.exec(location.pathname);
  if (report)
    return (
      <Suspense fallback={<AdminSkeleton />}>
        <ReportStatus id={report[1]} />
      </Suspense>
    );
  return (
    <AppProvider>
      <Shell />
    </AppProvider>
  );
}
