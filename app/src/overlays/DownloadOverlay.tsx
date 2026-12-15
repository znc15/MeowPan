import { Icon } from '../components/ui/Icon';
import { useApp } from '../lib/store';

export default function DownloadOverlay() {
  const { state, set, toggleTheme, openOverlay, goNav } = useApp();

  const enterWorkspace = () => {
    if (state.authenticated) {
      goNav('files');
    } else {
      set('authMode', 'login');
      openOverlay('auth');
    }
  };

  return (
    <div
      id="download-page-overlay"
      className="md-shell cv-overlay-enter fixed inset-0 z-50 flex flex-col overflow-x-hidden overflow-y-auto scroll-smooth"
    >
      <header
        className="sticky top-0 z-30 border-b md-border-subtle backdrop-blur-md"
        style={{ backgroundColor: 'color-mix(in srgb, var(--md-surface) 86%, transparent)' }}
      >
        <div className="mx-auto flex h-16 max-w-7xl items-center justify-between gap-2 px-4 sm:gap-3 sm:px-6 lg:px-8">
          <button
            type="button"
            className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
            onClick={() => openOverlay('home')}
            aria-label="返回 MeowPan 首页"
          >
            <div
              className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[14px]"
              style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
            >
              <Icon name="cloud" className="h-5 w-5" />
            </div>
            <span className="min-w-0 truncate text-[15px] font-bold tracking-tight md-text">
              MeowPan
            </span>
            <span
              className="hidden shrink-0 rounded-full px-2.5 py-0.5 text-[12px] font-semibold sm:inline-flex"
              style={{
                backgroundColor: 'var(--md-primary-container)',
                color: 'var(--md-on-primary-container)',
              }}
            >
              客户端
            </span>
          </button>

          <nav className="hidden items-center gap-1 whitespace-nowrap md:flex">
            <button
              type="button"
              className="md-btn-text md-ripple rounded-full px-3.5 py-2 text-[15px] font-semibold"
              onClick={() => openOverlay('home')}
            >
              产品首页
            </button>
            <button
              type="button"
              className="mdui-block-secondary rounded-full px-4 py-2 text-[15px] font-bold"
              onClick={() => openOverlay('download')}
            >
              客户端下载
            </button>
            <button
              type="button"
              className="md-btn-text md-ripple rounded-full px-3.5 py-2 text-[15px] font-semibold"
              onClick={() => openOverlay('docs')}
            >
              开发文档
            </button>
          </nav>

          <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
            <button
              type="button"
              className="md-btn-text md-ripple flex h-10 w-10 items-center justify-center rounded-full"
              aria-label={state.theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'}
              onClick={() => toggleTheme()}
            >
              <Icon name={state.theme === 'dark' ? 'sun' : 'moon'} className="h-4 w-4" />
            </button>
            <button
              type="button"
              className="md-btn-filled md-ripple inline-flex h-9 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-3 text-[15px] font-semibold sm:px-4"
              onClick={enterWorkspace}
              aria-label="进入工作台"
            >
              <span className="sm:hidden">进入</span>
              <span className="hidden sm:inline">进入工作台</span>
              <Icon name="arrow-right" className="hidden h-4 w-4 sm:block" />
            </button>
          </div>
        </div>
      </header>

      <main className="mx-auto w-full max-w-7xl min-w-0 flex-1 px-4 py-10 sm:px-6 lg:px-8 lg:py-14">
        <section className="mdui-block-primary mdui-shape-a grid min-w-0 grid-cols-1 items-center gap-8 p-7 sm:p-10 lg:grid-cols-12">
          <div className="min-w-0 lg:col-span-7">
            <span className="mdui-pill-chip inline-flex items-center gap-1.5 rounded-full px-3.5 py-1 font-mono text-[12px] font-bold">
              <Icon name="sparkles" className="h-3.5 w-3.5" />
              <span>WEB WORKSPACE AVAILABLE</span>
            </span>
            <h1 className="mt-4 text-[32px] font-bold leading-tight tracking-tight sm:text-[44px]">
              先在浏览器中使用 MeowPan
            </h1>
            <p className="mt-3 max-w-xl text-[15px] leading-relaxed opacity-85">
              Web 工作台已可立即使用；已签名的桌面与移动客户端尚未发布，当前页面不提供安装包下载。
            </p>
            <div className="mt-6 flex flex-wrap items-center gap-3">
              <button
                type="button"
                id="dl-web-btn"
                className="md-btn-filled md-ripple inline-flex h-12 items-center gap-2 rounded-full px-6 text-[15px] font-semibold"
                onClick={enterWorkspace}
              >
                <Icon name="layout-dashboard" className="h-4 w-4" />
                <span>进入 Web 工作台</span>
              </button>
              <button
                type="button"
                className="mdui-pill-chip md-ripple inline-flex h-12 items-center gap-2 rounded-full px-5 text-[15px] font-semibold"
                onClick={() => openOverlay('docs')}
              >
                <Icon name="book-open-text" className="h-4 w-4" />
                <span>查看开发文档</span>
              </button>
            </div>
          </div>

          <div className="grid min-w-0 grid-cols-1 gap-3 sm:grid-cols-2 lg:col-span-5">
            <div className="mdui-pill-chip mdui-shape-pill-sm min-w-0 p-4">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[15px] font-bold">Web 工作台</span>
                <span className="mp-status-success shrink-0 rounded-full px-2.5 py-0.5 text-[12px] font-semibold">
                  可用
                </span>
              </div>
              <p className="mt-1 text-[12px] opacity-85">浏览器直接访问</p>
            </div>
            <div className="mdui-pill-chip mdui-shape-pill-sm min-w-0 p-4">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[15px] font-bold">桌面端</span>
                <span className="mp-status-warn shrink-0 rounded-full px-2.5 py-0.5 text-[12px] font-semibold">
                  尚未发布
                </span>
              </div>
              <p className="mt-1 text-[12px] opacity-85">Windows / macOS / Linux</p>
            </div>
            <div className="mdui-pill-chip mdui-shape-pill-sm min-w-0 p-4 sm:col-span-2">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[15px] font-bold">移动端</span>
                <span className="mp-status-warn shrink-0 rounded-full px-2.5 py-0.5 text-[12px] font-semibold">
                  尚未发布
                </span>
              </div>
              <p className="mt-1 text-[12px] opacity-85">Android / iOS 暂无已签名安装包</p>
            </div>
          </div>
        </section>

        <section className="mt-8 grid grid-cols-1 gap-5 md:grid-cols-2">
          <div className="mdui-block-quaternary mdui-block-card mdui-shape-a flex min-w-0 flex-col justify-between p-7">
            <div className="min-w-0">
              <div className="flex items-center justify-between gap-2">
                <span className="mdui-pill-chip mdui-shape-badge inline-flex h-12 w-12 items-center justify-center">
                  <Icon name="smartphone" className="h-6 w-6" />
                </span>
                <span className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold">
                  Android
                </span>
              </div>
              <h2 className="mt-5 text-[20px] font-bold">Android 移动客户端</h2>
              <p className="mt-2 text-[15px] leading-relaxed opacity-85">
                已签名的 Android 安装包尚未发布，当前不提供下载。
              </p>
            </div>
            <div className="mt-6 flex items-center justify-between gap-2 border-t border-current/15 pt-4">
              <span className="mp-status-warn rounded-full px-2.5 py-0.5 text-[12px] font-semibold">
                尚未发布
              </span>
              <span className="font-mono text-[12px] opacity-80">无可用安装包</span>
            </div>
          </div>

          <div className="mdui-block-secondary mdui-block-card mdui-shape-b flex min-w-0 flex-col justify-between p-7">
            <div className="min-w-0">
              <div className="flex items-center justify-between gap-2">
                <span className="mdui-pill-chip mdui-shape-badge inline-flex h-12 w-12 items-center justify-center">
                  <Icon name="monitor" className="h-6 w-6" />
                </span>
                <span className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold">
                  Windows
                </span>
              </div>
              <h2 className="mt-5 text-[20px] font-bold">Windows 桌面客户端</h2>
              <p className="mt-2 text-[15px] leading-relaxed opacity-85">
                已签名的 Windows 安装包尚未发布，当前不提供下载。
              </p>
            </div>
            <div className="mt-6 flex items-center justify-between gap-2 border-t border-current/15 pt-4">
              <span className="mp-status-warn rounded-full px-2.5 py-0.5 text-[12px] font-semibold">
                尚未发布
              </span>
              <span className="font-mono text-[12px] opacity-80">无可用安装包</span>
            </div>
          </div>

          <div className="mdui-block-violet mdui-block-card mdui-shape-c flex min-w-0 flex-col justify-between p-7">
            <div className="min-w-0">
              <div className="flex items-center justify-between gap-2">
                <span className="mdui-pill-chip mdui-shape-badge inline-flex h-12 w-12 items-center justify-center">
                  <Icon name="laptop" className="h-6 w-6" />
                </span>
                <span className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold">
                  macOS
                </span>
              </div>
              <h2 className="mt-5 text-[20px] font-bold">macOS 桌面客户端</h2>
              <p className="mt-2 text-[15px] leading-relaxed opacity-85">
                已签名的 macOS 安装包尚未发布，当前不提供下载。
              </p>
            </div>
            <div className="mt-6 flex items-center justify-between gap-2 border-t border-current/15 pt-4">
              <span className="mp-status-warn rounded-full px-2.5 py-0.5 text-[12px] font-semibold">
                尚未发布
              </span>
              <span className="font-mono text-[12px] opacity-80">无可用安装包</span>
            </div>
          </div>

          <div className="mdui-block-tertiary mdui-block-card mdui-shape-a flex min-w-0 flex-col justify-between p-7">
            <div className="min-w-0">
              <div className="flex items-center justify-between gap-2">
                <span className="mdui-pill-chip mdui-shape-badge inline-flex h-12 w-12 items-center justify-center">
                  <Icon name="terminal" className="h-6 w-6" />
                </span>
                <span className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold">
                  Linux / CLI
                </span>
              </div>
              <h2 className="mt-5 text-[20px] font-bold">Linux 客户端与 CLI</h2>
              <p className="mt-2 text-[15px] leading-relaxed opacity-85">
                已签名的 Linux 安装包与命令行工具尚未发布，当前不提供下载。
              </p>
            </div>
            <div className="mt-6 flex items-center justify-between gap-2 border-t border-current/15 pt-4">
              <span className="mp-status-warn rounded-full px-2.5 py-0.5 text-[12px] font-semibold">
                尚未发布
              </span>
              <span className="font-mono text-[12px] opacity-80">无可用安装包</span>
            </div>
          </div>
        </section>

        <section className="md-container mdui-shape-pill-sm mt-8 flex min-w-0 flex-col items-start justify-between gap-4 p-6 sm:flex-row sm:items-center sm:p-7">
          <div className="min-w-0">
            <div className="text-[20px] font-bold md-text">Web 工作台已可使用</div>
            <p className="mt-1 text-[15px] md-text-variant">
              无需安装，支持文件管理、外链分享、回收站
              {state.features.drive_enabled ? '与 Google Drive 已授权文件工作区' : ''}。
            </p>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            <button
              type="button"
              className="md-btn-filled md-ripple rounded-full px-4 py-2 text-[15px] font-semibold"
              onClick={enterWorkspace}
            >
              进入工作台
            </button>
            <button
              type="button"
              className="md-btn-tonal md-ripple rounded-full px-4 py-2 text-[15px] font-semibold"
              onClick={() => openOverlay('docs')}
            >
              查看开发文档
            </button>
          </div>
        </section>
      </main>

      <footer className="mx-auto w-full max-w-7xl px-4 pb-8 sm:px-6 lg:px-8">
        <div className="md-container flex flex-col items-start justify-between gap-4 rounded-[28px] px-7 py-6 sm:flex-row sm:items-center">
          <div className="text-[15px] font-semibold md-text">MeowPan Web 工作台</div>
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              className="md-btn-text rounded-full px-4 py-2 text-[12px] font-semibold"
              onClick={() => openOverlay('home')}
            >
              返回首页
            </button>
            <button
              type="button"
              className="md-btn-tonal rounded-full px-4 py-2 text-[12px] font-semibold"
              onClick={() => openOverlay('docs')}
            >
              查看开发文档
            </button>
            <button
              type="button"
              className="md-btn-filled rounded-full px-4 py-2 text-[12px] font-semibold"
              onClick={enterWorkspace}
            >
              进入工作台
            </button>
          </div>
        </div>
      </footer>
    </div>
  );
}
