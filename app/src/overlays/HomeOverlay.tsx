import { useState, type CSSProperties } from 'react';
import { Icon } from '../components/ui/Icon';
import { useApp } from '../lib/store';

type StageKey = 'local' | 's3' | 'drive';

const STAGE_ORDER: StageKey[] = ['local', 's3', 'drive'];
const STAGE_LABELS: Record<StageKey, string> = {
  local: '本地卷',
  s3: 'S3 兼容',
  drive: 'Google Drive',
};
const STAGE_DETAILS: Record<
  StageKey,
  { title: string; endpoint: string; description: string; tags: string[] }
> = {
  local: {
    title: '本地卷',
    endpoint: '站点自有存储',
    description: '文件写入站点本地卷，支持流式下载与预览。',
    tags: ['本地卷', '回收站保护'],
  },
  s3: {
    title: 'S3 兼容存储',
    endpoint: '统一存储驱动',
    description: '按存储策略写入 S3 兼容对象存储，与本地卷共用同一接口。',
    tags: ['S3 兼容', '可恢复分片上传'],
  },
  drive: {
    title: 'Google Drive',
    endpoint: 'drive.file 授权范围',
    description: '仅管理经用户选择或本应用创建的已授权文件。',
    tags: ['已授权文件', '独立连接管理'],
  },
};

const BLOCK_THEMES = ['mdui-block-secondary', 'mdui-block-solid', 'mdui-block-tertiary'];
const CNY_FORMATTER = new Intl.NumberFormat('zh-CN', { style: 'currency', currency: 'CNY' });

export default function HomeOverlay() {
  const { state, set, toggleTheme, openOverlay, goNav } = useApp();
  const [stageNode, setStageNode] = useState<StageKey>('local');
  const driveEnabled = state.features.drive_enabled;
  const billingEnabled = state.features.billing_enabled;
  const downloadEnabled = state.features.download_enabled;
  const registrationEnabled = state.features.registration_enabled;
  const activeStageKey: StageKey = stageNode === 'drive' && !driveEnabled ? 'local' : stageNode;
  const stage = STAGE_DETAILS[activeStageKey];
  const visibleStageKeys = STAGE_ORDER.filter((key) => key !== 'drive' || driveEnabled);

  const openAuth = (mode: 'login' | 'register') => {
    set('authMode', mode);
    openOverlay('auth');
  };

  const enterWorkspace = () => {
    if (state.authenticated) {
      goNav('files');
    } else {
      openAuth('login');
    }
  };

  const goWorkspace = (nav: 'files' | 'shares' | 'settings' | 'billing') => {
    if (state.authenticated) {
      goNav(nav);
    } else {
      openAuth('login');
    }
  };

  return (
    <div
      id="home-page-overlay"
      className="md-shell cv-overlay-enter fixed inset-0 z-50 flex flex-col overflow-x-hidden overflow-y-auto scroll-smooth"
    >
      <header
        className="sticky top-0 z-30 border-b md-border-subtle backdrop-blur-md"
        style={{ backgroundColor: 'color-mix(in srgb, var(--md-surface) 86%, transparent)' }}
      >
        <div className="mx-auto flex h-16 max-w-7xl items-center justify-between gap-2 px-4 sm:gap-3 sm:px-6 lg:px-8">
          <a href="#home-hero" className="flex min-w-0 shrink items-center gap-2.5">
            <div
              className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[12px]"
              style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
            >
              <Icon name="cloud" className="h-5 w-5" />
            </div>
            <span className="min-w-0 truncate text-[15px] font-bold tracking-tight md-text">
              MeowPan
            </span>
          </a>

          <nav
            className="hidden items-center gap-1 whitespace-nowrap lg:flex"
            aria-label="首页导航"
          >
            <a
              href="#home-features"
              id="home-nav-features"
              className="md-btn-text shrink-0 whitespace-nowrap rounded-full px-3.5 py-2 text-[15px] font-semibold"
            >
              核心能力
            </a>
            <a
              href="#home-scenarios"
              id="home-nav-scenarios"
              className="md-btn-text shrink-0 whitespace-nowrap rounded-full px-3.5 py-2 text-[15px] font-semibold"
            >
              适用场景
            </a>
            {billingEnabled ? (
              <a
                href="#home-pricing"
                id="home-nav-pricing"
                className="md-btn-text shrink-0 whitespace-nowrap rounded-full px-3.5 py-2 text-[15px] font-semibold"
              >
                存储方案
              </a>
            ) : null}
            {downloadEnabled ? (
              <button
                type="button"
                id="home-nav-download"
                onClick={() => openOverlay('download')}
                className="md-btn-text md-ripple shrink-0 whitespace-nowrap rounded-full px-3.5 py-2 text-[15px] font-semibold"
              >
                下载客户端
              </button>
            ) : null}
            <button
              type="button"
              id="home-nav-docs"
              onClick={() => openOverlay('docs')}
              className="md-btn-text md-ripple shrink-0 whitespace-nowrap rounded-full px-3.5 py-2 text-[15px] font-semibold"
            >
              开发文档
            </button>
          </nav>

          <nav
            className="hidden items-center gap-1 whitespace-nowrap md:flex lg:hidden"
            aria-label="平板导航"
          >
            {downloadEnabled ? (
              <button
                type="button"
                onClick={() => openOverlay('download')}
                className="md-btn-text md-ripple shrink-0 whitespace-nowrap rounded-full px-3 py-1.5 text-[15px] font-semibold"
              >
                下载
              </button>
            ) : null}
            <button
              type="button"
              onClick={() => openOverlay('docs')}
              className="md-btn-text md-ripple shrink-0 whitespace-nowrap rounded-full px-3 py-1.5 text-[15px] font-semibold"
            >
              文档
            </button>
          </nav>

          <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
            <button
              id="home-theme-btn"
              type="button"
              onClick={() => toggleTheme()}
              className="md-btn-text md-ripple flex h-9 w-9 shrink-0 items-center justify-center rounded-full"
              aria-label={state.theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'}
            >
              <Icon name={state.theme === 'dark' ? 'sun' : 'moon'} className="h-4 w-4" />
            </button>
            {!state.authenticated ? (
              <button
                id="home-login-btn"
                type="button"
                onClick={() => openAuth('login')}
                className="md-btn-tonal md-ripple hidden h-9 shrink-0 items-center justify-center whitespace-nowrap rounded-full px-4 text-[15px] font-semibold sm:inline-flex"
              >
                登录
              </button>
            ) : null}
            <button
              id="home-enter-btn"
              type="button"
              onClick={enterWorkspace}
              aria-label="进入工作台"
              className="md-btn-filled md-ripple inline-flex h-9 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-full px-3 text-[15px] font-semibold sm:px-4"
            >
              <span id="home-enter-label">
                <span className="sm:hidden">进入</span>
                <span className="hidden sm:inline">进入工作台</span>
              </span>
              <Icon name="arrow-right" className="hidden h-4 w-4 shrink-0 sm:block" />
            </button>
          </div>
        </div>
      </header>

      <main className="flex-1">
        <section
          id="home-hero"
          className="mx-auto flex min-h-[calc(100dvh-64px)] max-w-7xl items-center px-4 py-8 sm:px-6 lg:px-8 lg:py-10"
        >
          <div className="grid w-full min-w-0 grid-cols-1 items-center gap-6 lg:grid-cols-12 lg:gap-8">
            <div className="flex min-w-0 flex-col justify-center lg:col-span-6">
              <div
                className="cv-stagger mdui-block-violet inline-flex w-fit items-center gap-2 rounded-full px-4 py-1.5 text-[12px] font-semibold"
                style={{ '--d': '0ms' } as CSSProperties}
              >
                <Icon name="sparkles" className="h-3.5 w-3.5" />
                <span id="home-hero-kicker">Material Design 3 私有网盘</span>
              </div>

              <h1
                id="home-hero-title"
                className="cv-stagger mt-5 text-[38px] font-bold leading-[1.12] tracking-[-0.03em] md-text sm:text-[50px] xl:text-[58px]"
                style={{ '--d': '80ms', textWrap: 'balance' } as CSSProperties}
              >
                文件归你，
                <br />
                存取由你掌控。
              </h1>

              <p
                id="home-hero-desc"
                className="cv-stagger mt-5 max-w-xl text-[15px] leading-relaxed md-text-variant"
                style={{ '--d': '160ms' } as CSSProperties}
              >
                本地卷与 S3 兼容存储、可恢复分片上传、外链与提取码权限、回收站保护
                {driveEnabled ? '、Google Drive 已授权文件工作区' : ''}与审计监控。
              </p>

              <div
                className="cv-stagger mt-8 flex flex-wrap items-center gap-3"
                style={{ '--d': '240ms' } as CSSProperties}
              >
                <button
                  id="home-hero-primary"
                  type="button"
                  onClick={enterWorkspace}
                  className="md-btn-filled md-ripple inline-flex h-12 items-center justify-center gap-2 rounded-full px-7 text-[15px] font-semibold shadow-sm"
                >
                  <Icon name="layout-dashboard" className="h-4 w-4" />
                  <span id="home-hero-primary-label">进入工作台</span>
                </button>
                {!state.authenticated ? (
                  <button
                    id="home-hero-auth"
                    type="button"
                    onClick={() => openAuth('login')}
                    className="md-btn-tonal md-ripple inline-flex h-12 items-center justify-center gap-2 rounded-full px-6 text-[15px] font-semibold"
                  >
                    <Icon name="log-in" className="h-4 w-4" />
                    <span id="home-hero-auth-label">
                      {registrationEnabled ? '登录 / 注册' : '登录'}
                    </span>
                  </button>
                ) : null}
              </div>

              <div
                className="cv-stagger mt-8 grid max-w-lg grid-cols-3 gap-3"
                style={{ '--d': '320ms' } as CSSProperties}
              >
                <div className="mdui-block-primary mdui-shape-pill-sm min-w-0 px-4 py-3.5">
                  <div className="truncate font-mono text-[24px] font-bold leading-none">2 类</div>
                  <div id="home-stat-1" className="mt-1.5 text-[12px] font-medium opacity-85">
                    存储驱动
                  </div>
                </div>
                <div className="mdui-block-tertiary mdui-shape-pill-sm min-w-0 px-4 py-3.5">
                  <div className="truncate font-mono text-[24px] font-bold leading-none">分片</div>
                  <div id="home-stat-2" className="mt-1.5 text-[12px] font-medium opacity-85">
                    可恢复上传
                  </div>
                </div>
                <div className="mdui-block-quaternary mdui-shape-pill-sm min-w-0 px-4 py-3.5">
                  <div className="truncate font-mono text-[24px] font-bold leading-none">审计</div>
                  <div id="home-stat-3" className="mt-1.5 text-[12px] font-medium opacity-85">
                    权限与监控
                  </div>
                </div>
              </div>
            </div>

            <div
              id="home-stage"
              className="cv-stagger grid min-w-0 grid-cols-1 gap-4 sm:grid-cols-2 lg:col-span-6"
              style={{ '--d': '260ms' } as CSSProperties}
            >
              <div className="mdui-block-primary mdui-block-card mdui-shape-a min-w-0 p-6 sm:col-span-2">
                <div className="flex flex-wrap items-center justify-between gap-2.5">
                  <div className="flex items-center gap-2">
                    <span
                      className="flex h-6 w-6 items-center justify-center rounded-full"
                      style={{
                        backgroundColor:
                          'color-mix(in srgb, var(--md-on-primary-container) 10%, transparent)',
                      }}
                    >
                      <Icon name="layers" className="h-3.5 w-3.5" />
                    </span>
                    <span className="font-mono text-[12px] font-bold tracking-wider uppercase opacity-90">
                      MEOWPAN CAPABILITIES
                    </span>
                  </div>
                  <div
                    className="inline-flex flex-wrap items-center gap-1 rounded-full p-1"
                    style={{
                      backgroundColor:
                        'color-mix(in srgb, var(--md-on-primary-container) 10%, transparent)',
                    }}
                    role="tablist"
                    aria-label="能力切换"
                  >
                    {visibleStageKeys.map((key) => {
                      const active = key === activeStageKey;
                      return (
                        <button
                          key={key}
                          type="button"
                          role="tab"
                          aria-selected={active}
                          data-stage-node={key}
                          onClick={() => setStageNode(key)}
                          className="stage-node-btn rounded-full px-2.5 py-1 text-[12px] font-semibold transition-all"
                          style={{
                            backgroundColor: active
                              ? 'var(--md-secondary-container)'
                              : 'transparent',
                            color: active
                              ? 'var(--md-on-secondary-container)'
                              : 'var(--md-on-surface-variant)',
                          }}
                        >
                          {STAGE_LABELS[key]}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <div className="mt-5 grid grid-cols-5 items-center gap-2">
                  <div
                    className="col-span-2 min-w-0 rounded-[18px] p-3.5"
                    style={{
                      backgroundColor:
                        'color-mix(in srgb, var(--md-surface-sheet) 78%, transparent)',
                      color: 'var(--md-on-surface)',
                    }}
                  >
                    <div className="flex items-center gap-2">
                      <Icon
                        name="upload-cloud"
                        className="h-4 w-4 shrink-0"
                        style={{ color: 'var(--md-primary)' }}
                      />
                      <span id="stage-src-title" className="truncate text-[12px] font-bold">
                        浏览器与访客页
                      </span>
                    </div>
                    <div className="mt-1 truncate font-mono text-[12px] md-text-variant">Web</div>
                  </div>

                  <div className="col-span-1 flex items-center justify-center">
                    <svg
                      viewBox="0 0 64 20"
                      className="h-5 w-full overflow-visible"
                      aria-hidden="true"
                    >
                      <line
                        x1="0"
                        y1="10"
                        x2="60"
                        y2="10"
                        stroke="currentColor"
                        strokeOpacity="0.25"
                        strokeWidth="2"
                        strokeLinecap="round"
                      />
                      <line
                        x1="0"
                        y1="10"
                        x2="60"
                        y2="10"
                        stroke="var(--md-primary)"
                        strokeWidth="2.5"
                        strokeLinecap="round"
                        className="cv-beam-active"
                      />
                      <circle cx="58" cy="10" r="3" fill="var(--md-primary)" />
                    </svg>
                  </div>

                  <div
                    className="col-span-2 min-w-0 rounded-[18px] p-3.5"
                    style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
                  >
                    <div className="flex items-center gap-2">
                      <Icon name="database" className="h-4 w-4 shrink-0" />
                      <span id="stage-dst-title" className="truncate text-[12px] font-bold">
                        {stage.title}
                      </span>
                    </div>
                    <div
                      id="stage-active-endpoint"
                      className="mt-1 truncate font-mono text-[12px] opacity-85"
                    >
                      {stage.endpoint}
                    </div>
                  </div>
                </div>

                <div
                  className="mt-5 rounded-[18px] p-3.5"
                  style={{
                    backgroundColor: 'color-mix(in srgb, var(--md-surface-sheet) 78%, transparent)',
                    color: 'var(--md-on-surface)',
                  }}
                >
                  <p id="stage-flow-desc" className="text-[15px] leading-relaxed">
                    {stage.description}
                  </p>
                  <div className="mt-3 flex flex-wrap gap-2">
                    {stage.tags.map((tag) => (
                      <span
                        key={tag}
                        className="mdui-pill-chip rounded-full px-3 py-1 text-[12px] font-semibold"
                      >
                        {tag}
                      </span>
                    ))}
                  </div>
                </div>
              </div>

              <div className="mdui-block-tertiary mdui-block-card mdui-shape-b flex min-w-0 flex-col justify-between p-6">
                <div className="flex items-center justify-between gap-2">
                  <span className="mdui-pill-chip inline-flex h-10 w-10 items-center justify-center rounded-[14px]">
                    <Icon name="shield-check" className="h-5 w-5" />
                  </span>
                  <span className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold">
                    权限
                  </span>
                </div>
                <div className="mt-5">
                  <div id="stage-metric-name" className="text-[15px] font-bold leading-snug">
                    外链与提取码权限
                  </div>
                  <div className="mt-3 space-y-2 text-[12px]">
                    <div className="flex items-center justify-between gap-2">
                      <span className="opacity-80">访问校验</span>
                      <span className="font-semibold">服务端</span>
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="opacity-80">撤销生效</span>
                      <span className="font-semibold">新请求立即失效</span>
                    </div>
                  </div>
                </div>
              </div>

              <div className="mdui-block-quaternary mdui-block-card mdui-shape-c flex min-w-0 flex-col justify-between p-6">
                <div className="flex items-center justify-between gap-2">
                  <span className="mdui-pill-chip inline-flex h-10 w-10 items-center justify-center rounded-[14px]">
                    <Icon name="hard-drive" className="h-5 w-5" />
                  </span>
                  <span className="mdui-pill-chip rounded-full px-3 py-1 text-[12px] font-bold">
                    {driveEnabled ? 'Google Drive' : '审计监控'}
                  </span>
                </div>
                <div className="mt-4">
                  <div id="stage-mid-title" className="text-[15px] font-bold">
                    {driveEnabled ? '已授权文件工作区' : '审计与监控'}
                  </div>
                  <div id="stage-mid-sub" className="mt-1 text-[12px] opacity-80">
                    {driveEnabled ? '仅管理经用户授权的文件' : '审计日志与监控指标'}
                  </div>
                </div>
                <div className="mt-4 flex flex-col gap-2">
                  <button
                    type="button"
                    data-home-jump="docs"
                    onClick={() => openOverlay('docs')}
                    className="mdui-pill-chip md-ripple flex items-center justify-between rounded-[14px] px-3.5 py-2.5 text-[12px] font-semibold"
                  >
                    <span id="stage-jump-tasks">查看开发文档</span>
                    <Icon name="arrow-up-right" className="h-4 w-4" />
                  </button>
                  <button
                    type="button"
                    data-home-jump="files"
                    onClick={enterWorkspace}
                    className="mdui-pill-chip md-ripple flex items-center justify-between rounded-[14px] px-3.5 py-2.5 text-[12px] font-semibold"
                  >
                    <span id="stage-jump-files">进入工作台</span>
                    <Icon name="arrow-up-right" className="h-4 w-4" />
                  </button>
                </div>
              </div>
            </div>
          </div>
        </section>

        <section
          id="home-features"
          className="mx-auto max-w-7xl px-4 py-14 sm:px-6 lg:px-8 lg:py-20"
        >
          <div className="cv-reveal is-visible max-w-2xl">
            <span className="mdui-block-secondary inline-flex rounded-full px-3.5 py-1 font-mono text-[12px] font-bold tracking-wider uppercase">
              PRODUCT OVERVIEW
            </span>
            <h2
              id="home-feat-heading"
              className="mt-3 text-[24px] font-bold leading-tight tracking-tight md-text"
            >
              围绕文件存取的核心能力
            </h2>
            <p id="home-feat-sub" className="mt-3 text-[15px] leading-relaxed md-text-variant">
              从本地卷与 S3 兼容存储，到外链权限、回收站保护和审计监控，能力与真实接口一一对应。
            </p>
          </div>

          <div className="mt-10 grid grid-cols-1 gap-5 lg:grid-cols-12">
            <div
              className="cv-reveal is-visible mdui-block-primary mdui-block-card mdui-shape-a flex min-w-0 flex-col justify-between p-7 sm:p-9 lg:col-span-7"
              style={{ '--rd': '0ms' } as CSSProperties}
            >
              <div className="min-w-0">
                <div className="flex items-center justify-between gap-3">
                  <span className="mdui-pill-chip inline-flex h-12 w-12 items-center justify-center rounded-[16px]">
                    <Icon name="layers" className="h-6 w-6" />
                  </span>
                  <span className="mdui-pill-chip rounded-full px-3.5 py-1 font-mono text-[12px] font-bold">
                    01 STORAGE
                  </span>
                </div>
                <h3 id="home-f1-t" className="mt-6 text-[24px] font-bold tracking-tight">
                  本地卷与 S3 兼容存储
                </h3>
                <p id="home-f1-d" className="mt-3 max-w-xl text-[15px] leading-relaxed opacity-85">
                  站点可配置本地卷与 S3 兼容存储策略，上传按策略写入；
                  {driveEnabled
                    ? '用户也可连接 Google Drive，仅管理经授权的文件。'
                    : '文件列表、预览与下载统一读取真实节点数据。'}
                </p>
              </div>
              <div className="mt-7 flex flex-wrap items-center gap-2.5">
                <span className="mdui-pill-chip rounded-full px-3.5 py-1.5 text-[12px] font-semibold">
                  本地卷
                </span>
                <span className="mdui-pill-chip rounded-full px-3.5 py-1.5 text-[12px] font-semibold">
                  S3 兼容存储
                </span>
                {driveEnabled ? (
                  <span className="mdui-pill-chip rounded-full px-3.5 py-1.5 text-[12px] font-semibold">
                    Google Drive 已授权文件
                  </span>
                ) : null}
              </div>
            </div>

            <div
              className="cv-reveal is-visible mdui-block-violet mdui-block-card mdui-shape-b flex min-w-0 flex-col justify-between p-7 sm:p-9 lg:col-span-5"
              style={{ '--rd': '80ms' } as CSSProperties}
            >
              <div className="min-w-0">
                <div className="flex items-center justify-between gap-3">
                  <span className="mdui-pill-chip inline-flex h-12 w-12 items-center justify-center rounded-[16px]">
                    <Icon name="upload-cloud" className="h-6 w-6" />
                  </span>
                  <span className="mdui-pill-chip rounded-full px-3.5 py-1 font-mono text-[12px] font-bold">
                    02 UPLOAD
                  </span>
                </div>
                <h3 id="home-f2-t" className="mt-6 text-[24px] font-bold tracking-tight">
                  可恢复分片上传
                </h3>
                <p id="home-f2-d" className="mt-3 text-[15px] leading-relaxed opacity-85">
                  上传会话按分片确认已接收字节，断线后可继续未完成分片；完成时合并提交并记录文件版本。
                </p>
              </div>
              <div className="mt-7">
                <button
                  type="button"
                  data-home-jump="docs"
                  onClick={() => openOverlay('docs')}
                  className="mdui-pill-chip md-ripple inline-flex items-center gap-2 rounded-full px-4 py-2.5 text-[12px] font-semibold"
                >
                  <span id="home-wf-cta">查看上传接口</span>
                  <Icon name="arrow-right" className="h-4 w-4" />
                </button>
              </div>
            </div>

            <div
              className="cv-reveal is-visible mdui-block-quaternary mdui-block-card mdui-shape-c flex min-w-0 flex-col justify-between p-7 sm:p-9 lg:col-span-5"
              style={{ '--rd': '120ms' } as CSSProperties}
            >
              <div className="min-w-0">
                <div className="flex items-center justify-between gap-3">
                  <span className="mdui-pill-chip inline-flex h-12 w-12 items-center justify-center rounded-[16px]">
                    <Icon name="share-2" className="h-6 w-6" />
                  </span>
                  <span className="mdui-pill-chip rounded-full px-3.5 py-1 font-mono text-[12px] font-bold">
                    03 SHARE
                  </span>
                </div>
                <h3 id="home-f3-t" className="mt-6 text-[24px] font-bold tracking-tight">
                  外链与提取码权限
                </h3>
                <p id="home-f3-d" className="mt-3 text-[15px] leading-relaxed opacity-85">
                  分享可设置提取码、有效期与下载权限，撤销后新访问与下载立即失效；访客页只展示服务端允许的内容。
                </p>
              </div>
              <div className="mt-7">
                <button
                  type="button"
                  data-home-jump="shares"
                  onClick={() => goWorkspace('shares')}
                  className="mdui-pill-chip md-ripple inline-flex items-center gap-2 rounded-full px-4 py-2.5 text-[12px] font-semibold"
                >
                  <span id="stage-jump-shares">管理外链分享</span>
                  <Icon name="arrow-right" className="h-4 w-4" />
                </button>
              </div>
            </div>

            <div
              className="cv-reveal is-visible mdui-block-tertiary mdui-block-card mdui-shape-a flex min-w-0 flex-col justify-between p-7 sm:p-9 lg:col-span-7"
              style={{ '--rd': '180ms' } as CSSProperties}
            >
              <div className="min-w-0">
                <div className="flex items-center justify-between gap-3">
                  <span className="mdui-pill-chip inline-flex h-12 w-12 items-center justify-center rounded-[16px]">
                    <Icon name="shield-check" className="h-6 w-6" />
                  </span>
                  <span className="mdui-pill-chip rounded-full px-3.5 py-1 font-mono text-[12px] font-bold">
                    04 GOVERNANCE
                  </span>
                </div>
                <h3 id="home-f4-t" className="mt-6 text-[24px] font-bold tracking-tight">
                  回收站保护与审计监控
                </h3>
                <p id="home-f4-d" className="mt-3 max-w-xl text-[15px] leading-relaxed opacity-85">
                  删除的文件进入回收站，保留期内可还原；管理员可查看用户、配额、任务与审计日志，监控指标来自真实后端接口。
                </p>
              </div>
              <div className="mt-7 flex flex-wrap items-center gap-2.5">
                <button
                  type="button"
                  id="home-bento-auth"
                  onClick={enterWorkspace}
                  className="mdui-pill-chip md-ripple inline-flex items-center gap-2 rounded-full px-4 py-2.5 text-[12px] font-semibold"
                >
                  <span>进入工作台</span>
                  <Icon name="arrow-right" className="h-4 w-4" />
                </button>
                <button
                  type="button"
                  data-home-jump="settings"
                  onClick={() => goWorkspace('settings')}
                  className="mdui-pill-chip md-ripple inline-flex items-center gap-2 rounded-full px-4 py-2.5 text-[12px] font-semibold"
                >
                  <span>查看存储与连接</span>
                  <Icon name="sliders-horizontal" className="h-4 w-4" />
                </button>
              </div>
            </div>
          </div>
        </section>

        <section
          id="home-scenarios"
          className="mx-auto max-w-7xl px-4 py-12 sm:px-6 lg:px-8 lg:py-16"
        >
          <div className="cv-reveal is-visible max-w-2xl">
            <span className="mdui-block-tertiary inline-flex rounded-full px-3.5 py-1 font-mono text-[12px] font-bold tracking-wider uppercase">
              SCENARIOS
            </span>
            <h2
              id="home-sc-heading"
              className="mt-3 text-[24px] font-bold leading-tight tracking-tight md-text"
            >
              从个人归档到团队外链交付
            </h2>
          </div>

          <div className="mt-8 grid grid-cols-1 gap-5 md:grid-cols-3">
            <div
              className="cv-reveal is-visible mdui-block-secondary mdui-block-card mdui-shape-a flex min-w-0 flex-col justify-between p-7"
              style={{ '--rd': '0ms' } as CSSProperties}
            >
              <div className="min-w-0">
                <span className="mdui-pill-chip mdui-shape-badge inline-flex h-11 w-11 items-center justify-center">
                  <Icon name="folder-open" className="h-5 w-5" />
                </span>
                <h3 id="home-sc1-t" className="mt-5 text-[24px] font-bold">
                  个人文件与资料归档
                </h3>
                <p id="home-sc1-d" className="mt-2.5 text-[15px] leading-relaxed opacity-85">
                  文件存入本地卷或 S3
                  兼容存储，支持可恢复分片上传；删除后进入回收站，保留期内可还原。
                </p>
              </div>
              <div className="mt-6 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] opacity-80">
                <span>本地卷 / S3 兼容存储</span>
                <span>回收站保护</span>
              </div>
            </div>

            <div
              className="cv-reveal is-visible mdui-block-tertiary mdui-block-card mdui-shape-b flex min-w-0 flex-col justify-between p-7"
              style={{ '--rd': '80ms' } as CSSProperties}
            >
              <div className="min-w-0">
                <span className="mdui-pill-chip mdui-shape-badge inline-flex h-11 w-11 items-center justify-center">
                  <Icon name="share-2" className="h-5 w-5" />
                </span>
                <h3 id="home-sc2-t" className="mt-5 text-[24px] font-bold">
                  外链交付与访客提取
                </h3>
                <p id="home-sc2-d" className="mt-2.5 text-[15px] leading-relaxed opacity-85">
                  通过带提取码、有效期与下载权限的外链分享文件或目录，撤销后新访问与下载立即失效。
                </p>
              </div>
              <div className="mt-6 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] opacity-80">
                <span>提取码 / 有效期</span>
                <span>实时撤销</span>
              </div>
            </div>

            <div
              className="cv-reveal is-visible mdui-block-quaternary mdui-block-card mdui-shape-c flex min-w-0 flex-col justify-between p-7"
              style={{ '--rd': '160ms' } as CSSProperties}
            >
              <div className="min-w-0">
                <span className="mdui-pill-chip mdui-shape-badge inline-flex h-11 w-11 items-center justify-center">
                  <Icon name={driveEnabled ? 'hard-drive' : 'activity'} className="h-5 w-5" />
                </span>
                <h3 id="home-sc3-t" className="mt-5 text-[24px] font-bold">
                  {driveEnabled ? 'Google Drive 已授权文件工作区' : '审计与监控'}
                </h3>
                <p id="home-sc3-d" className="mt-2.5 text-[15px] leading-relaxed opacity-85">
                  {driveEnabled
                    ? '用户主动连接 Google Drive 后，仅管理已授权选择的文件；断开连接不影响本地网盘使用。'
                    : '管理员可查看审计日志与监控指标，敏感操作留痕。'}
                </p>
              </div>
              <div className="mt-6 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] opacity-80">
                <span>{driveEnabled ? 'drive.file 最小授权' : '审计日志'}</span>
                <span>{driveEnabled ? '独立连接管理' : '监控指标'}</span>
              </div>
            </div>
          </div>
        </section>

        {billingEnabled ? (
          <section
            id="home-pricing"
            className="mx-auto max-w-7xl px-4 py-12 sm:px-6 lg:px-8 lg:py-16"
          >
            <div className="cv-reveal is-visible flex flex-col justify-between gap-4 sm:flex-row sm:items-end">
              <div>
                <span className="mdui-block-primary inline-flex rounded-full px-3.5 py-1 font-mono text-[12px] font-bold tracking-wider uppercase">
                  PLANS &amp; QUOTA
                </span>
                <h2
                  id="home-price-title"
                  className="mt-3 text-[24px] font-bold tracking-tight md-text"
                >
                  按需扩展的会员与容量方案
                </h2>
                <p id="home-price-sub" className="mt-2 text-[15px] md-text-variant">
                  随时升级会员或叠加独立存储扩容包，工作台内查看订单记录。
                </p>
              </div>
              <button
                type="button"
                data-home-jump="billing"
                onClick={() => goWorkspace('billing')}
                className="md-btn-tonal md-ripple inline-flex h-11 shrink-0 items-center gap-1.5 rounded-full px-5 text-[15px] font-semibold"
              >
                <span id="home-price-more">前往会员与扩容中心</span>
                <Icon name="chevron-right" className="h-4 w-4" />
              </button>
            </div>
            {state.plans.length > 0 ? (
              <div
                id="home-plans-grid"
                className="cv-reveal is-visible mt-8 grid grid-cols-1 gap-5 md:grid-cols-3"
                style={{ '--rd': '80ms' } as CSSProperties}
              >
                {state.plans.map((plan, idx) => {
                  const isCurrent = plan.id === state.membership.tierId;
                  const isFeatured = plan.id === 'pro';
                  const themeCls = BLOCK_THEMES[idx % BLOCK_THEMES.length];
                  const priceStr =
                    plan.monthlyCNY === 0 ? '免费' : `${CNY_FORMATTER.format(plan.monthlyCNY)}/月`;
                  const perks = plan.perksZh.slice(0, 3);
                  return (
                    <div
                      key={plan.id}
                      className={`${themeCls} mdui-block-card flex min-w-0 flex-col justify-between p-7`}
                    >
                      <div className="min-w-0">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-[24px] font-bold">{plan.nameZh}</span>
                          {isFeatured ? (
                            <span className="mdui-pill-chip rounded-full px-3 py-1 text-[12px] font-bold">
                              推荐方案
                            </span>
                          ) : null}
                        </div>
                        <div className="mt-4 flex flex-wrap items-baseline gap-2">
                          <span className="font-mono text-[24px] font-bold tracking-tight">
                            {priceStr}
                          </span>
                          <span className="text-[12px] opacity-80">
                            {plan.quotaGB >= 1024
                              ? `${plan.quotaGB / 1024} TB`
                              : `${plan.quotaGB} GB`}
                          </span>
                        </div>
                        <ul className="mt-5 space-y-2.5 text-[15px] opacity-90">
                          {perks.map((pk) => (
                            <li key={pk} className="flex items-center gap-2">
                              <Icon name="check-circle-2" className="h-4 w-4 shrink-0" />
                              <span>{pk}</span>
                            </li>
                          ))}
                        </ul>
                      </div>
                      <button
                        type="button"
                        data-home-plan={plan.id}
                        onClick={() => goWorkspace('billing')}
                        className="mdui-pill-chip md-ripple mt-7 flex h-11 w-full items-center justify-center rounded-full text-[15px] font-bold"
                      >
                        {isCurrent ? '当前方案，前往管理' : '选择此方案'}
                      </button>
                    </div>
                  );
                })}
              </div>
            ) : (
              <p className="mt-8 text-[15px] md-text-variant">暂无可用方案</p>
            )}
          </section>
        ) : null}
      </main>

      <footer className="mx-auto mt-8 w-full max-w-7xl px-4 pb-8 sm:px-6 lg:px-8">
        <div className="md-container flex flex-col items-start justify-between gap-6 rounded-[32px] px-7 py-8 sm:flex-row sm:items-center sm:px-9">
          <div className="flex min-w-0 items-center gap-3.5">
            <div
              className="flex h-11 w-11 shrink-0 items-center justify-center rounded-[14px]"
              style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
            >
              <Icon name="cloud" className="h-5 w-5" />
            </div>
            <div className="min-w-0">
              <div className="text-[15px] font-bold md-text">MeowPan</div>
              <div id="home-footer-note" className="mt-0.5 text-[12px] md-text-variant">
                Material Design 3 私有网盘
              </div>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              id="home-foot-workspace"
              onClick={enterWorkspace}
              className="md-btn-filled md-ripple rounded-full px-4 py-2 text-[12px] font-semibold"
            >
              进入工作台
            </button>
            {downloadEnabled ? (
              <button
                type="button"
                onClick={() => openOverlay('download')}
                className="md-btn-tonal md-ripple rounded-full px-4 py-2 text-[12px] font-semibold"
              >
                下载客户端
              </button>
            ) : null}
            <button
              type="button"
              onClick={() => openOverlay('docs')}
              className="md-btn-tonal md-ripple rounded-full px-4 py-2 text-[12px] font-semibold"
            >
              开发文档
            </button>
            {!state.authenticated ? (
              <>
                <button
                  type="button"
                  id="home-foot-login"
                  onClick={() => openAuth('login')}
                  className="md-btn-text md-ripple rounded-full px-4 py-2 text-[12px] font-semibold"
                >
                  登录
                </button>
                {registrationEnabled ? (
                  <button
                    type="button"
                    id="home-foot-register"
                    onClick={() => openAuth('register')}
                    className="md-btn-text md-ripple rounded-full px-4 py-2 text-[12px] font-semibold"
                  >
                    注册
                  </button>
                ) : null}
              </>
            ) : null}
          </div>
        </div>
      </footer>
    </div>
  );
}
