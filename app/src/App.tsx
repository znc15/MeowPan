import { Component, lazy, Suspense, useEffect, type ReactNode } from 'react';
import { AppBootSkeleton, WorkspaceShellSkeleton } from './components/ui/BootSkeleton';
import { AppProvider, useApp } from './lib/store';
import { installShotHook } from './lib/shot';
import { normalizeLocale, pickLocale } from './lib/appearance';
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
const AdminGate = lazy(() =>
  import('./pages/admin/AdminGate').then((m) => ({ default: m.AdminGate })),
);
const AdminShell = lazy(() => import('./pages/admin/AdminShell'));

function Shell() {
  const { state, patch, set } = useApp();
  const { startUploads } = useUploadQueue();
  useEffect(() => abortArchives, [state.user.id]);
  useEffect(watchDownloads, [state.user.id]);
  useEffect(() => {
    document.body.dataset.ready = '1';
  }, []);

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
  if (!state.authReady && !state.guestShareToken) {
    return <AppBootSkeleton mode={state.nav === 'admin' ? 'admin' : 'workspace'} />;
  }
  if (resetToken)
    return (
      <Suspense fallback={<AppBootSkeleton mode="workspace" />}>
        <AuthOverlay resetToken={resetToken} />
      </Suspense>
    );
  if (state.nav === 'admin')
    return (
      <Suspense fallback={<AppBootSkeleton mode="admin" />}>
        <AdminGate>
          <AdminShell />
        </AdminGate>
      </Suspense>
    );
  return (
    <div id="app" className="md-shell flex h-screen w-screen overflow-hidden">
      {state.authenticated && state.overlay !== 'share' && state.overlay !== 'auth' && (
        <Suspense fallback={<WorkspaceShellSkeleton />}>
          <Workspace startUploads={startUploads} />
        </Suspense>
      )}
      {state.overlay ? (
        <Suspense fallback={<AppBootSkeleton mode="workspace" />}>
          {state.overlay === 'home' ? <HomeOverlay /> : null}
          {state.overlay === 'share' ? <ShareOverlay /> : null}
          {state.overlay === 'auth' ? <AuthOverlay /> : null}
          {state.overlay === 'download' ? <DownloadOverlay /> : null}
          {state.overlay === 'docs' ? <ApiDocsOverlay /> : null}
        </Suspense>
      ) : null}
    </div>
  );
}

function LoadFailure({ connection = false }: { connection?: boolean }) {
  const locale = normalizeLocale(document.documentElement.lang);
  const copy = pickLocale(locale, {
    'zh-CN': {
      connTitle: '暂时无法连接网盘',
      errTitle: '页面加载失败',
      retry: '重新连接',
      reload: '重新加载页面',
    },
    'zh-TW': {
      connTitle: '暫時無法連線至雲端硬碟',
      errTitle: '頁面載入失敗',
      retry: '重新連線',
      reload: '重新載入頁面',
    },
    'en-US': {
      connTitle: 'Could not connect to the drive',
      errTitle: 'Page could not load',
      retry: 'Retry',
      reload: 'Reload page',
    },
    'ja-JP': {
      connTitle: 'ドライブに接続できませんでした',
      errTitle: 'ページを読み込めませんでした',
      retry: '再接続',
      reload: 'ページを再読み込み',
    },
    'fr-FR': {
      connTitle: 'Impossible de se connecter au lecteur',
      errTitle: 'Impossible de charger la page',
      retry: 'Réessayer',
      reload: 'Recharger la page',
    },
    'de-DE': {
      connTitle: 'Verbindung zum Speicher fehlgeschlagen',
      errTitle: 'Seite konnte nicht geladen werden',
      retry: 'Erneut verbinden',
      reload: 'Seite neu laden',
    },
    'ko-KR': {
      connTitle: '드라이브에 연결할 수 없습니다',
      errTitle: '페이지를 불러올 수 없습니다',
      retry: '다시 연결',
      reload: '페이지 새로고침',
    },
    'es-ES': {
      connTitle: 'No se pudo conectar con la unidad',
      errTitle: 'No se pudo cargar la página',
      retry: 'Reintentar',
      reload: 'Recargar página',
    },
  });
  return (
    <main className="md-shell grid min-h-dvh place-items-center p-6">
      <div role="alert" className="grid justify-items-center gap-4 text-center">
        <h1 className="text-lg font-semibold md-text">
          {connection ? copy.connTitle : copy.errTitle}
        </h1>
        <button type="button" className="mp-button" onClick={() => location.reload()}>
          {connection ? copy.retry : copy.reload}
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
      <Suspense fallback={<AppBootSkeleton mode="workspace" />}>
        <ReportStatus id={report[1]} />
      </Suspense>
    );
  return (
    <AppProvider>
      <Shell />
    </AppProvider>
  );
}
