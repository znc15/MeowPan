import { messages } from '../lib/i18n';
import { LanguageButton, ThemeSwitch } from '../lib/i18n/AppearanceButtons';
import { InstallButton } from '../lib/pwa';
import { useState, type CSSProperties } from 'react';
import { Icon } from '../components/ui/Icon';
import { useApp } from '../lib/store';

type StageKey = 'local' | 's3' | 'drive';

const STAGE_ORDER: StageKey[] = ['local', 's3', 'drive'];

export default function HomeOverlay() {
  const { state, set, openOverlay, goNav, toggleTheme } = useApp();
  const [stageNode, setStageNode] = useState<StageKey>('local');

  const billingEnabled = state.features.billing_enabled;
  const downloadEnabled = state.features.download_enabled;
  const registrationEnabled = state.features.registration_enabled;
  const { home: t, topbar } = messages[state.locale];
  const action = state.authenticated ? t.enter : registrationEnabled ? t.signUp : t.signIn;
  const stage = t.stages[stageNode];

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
        className="sticky top-0 z-30 mp-hairline-b backdrop-blur-md"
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
              {state.brand}
            </span>
          </a>

          <nav className="hidden items-center gap-1 whitespace-nowrap lg:flex" aria-label={t.nav}>
            <a
              href="#home-features"
              id="home-nav-features"
              className="md-btn-text shrink-0 whitespace-nowrap rounded-full px-2 xl:px-3.5 py-2 text-[15px] font-semibold"
            >
              {t.features}
            </a>
            <a
              href="#home-scenarios"
              id="home-nav-scenarios"
              className="md-btn-text shrink-0 whitespace-nowrap rounded-full px-2 xl:px-3.5 py-2 text-[15px] font-semibold"
            >
              {t.scenarios}
            </a>
            {billingEnabled ? (
              <a
                href="#home-pricing"
                id="home-nav-pricing"
                className="md-btn-text shrink-0 whitespace-nowrap rounded-full px-2 xl:px-3.5 py-2 text-[15px] font-semibold"
              >
                {t.plans}
              </a>
            ) : null}
            {downloadEnabled ? (
              <button
                type="button"
                id="home-nav-download"
                onClick={() => openOverlay('download')}
                className="md-btn-text md-ripple shrink-0 whitespace-nowrap rounded-full px-2 xl:px-3.5 py-2 text-[15px] font-semibold"
              >
                {topbar.download}
              </button>
            ) : null}
            <button
              type="button"
              id="home-nav-docs"
              onClick={() => openOverlay('docs')}
              className="md-btn-text md-ripple shrink-0 whitespace-nowrap rounded-full px-2 xl:px-3.5 py-2 text-[15px] font-semibold"
            >
              {topbar.docs}
            </button>
          </nav>

          <nav
            className="hidden items-center gap-1 whitespace-nowrap md:flex lg:hidden"
            aria-label={t.nav}
          >
            {downloadEnabled ? (
              <button
                type="button"
                onClick={() => openOverlay('download')}
                className="md-btn-text md-ripple shrink-0 whitespace-nowrap rounded-full px-3 py-1.5 text-[15px] font-semibold"
              >
                {t.download}
              </button>
            ) : null}
            <button
              type="button"
              onClick={() => openOverlay('docs')}
              className="md-btn-text md-ripple shrink-0 whitespace-nowrap rounded-full px-3 py-1.5 text-[15px] font-semibold"
            >
              {t.docs}
            </button>
          </nav>

          <div className="flex shrink-0 items-center gap-0.5 sm:gap-2">
            <LanguageButton locale={state.locale} onChange={(next) => set('locale', next)} />
            <ThemeSwitch
              id="home-theme-btn"
              locale={state.locale}
              dark={state.theme === 'dark'}
              onClick={() => toggleTheme()}
            />

            <button
              id="home-enter-btn"
              type="button"
              onClick={enterWorkspace}
              aria-label={action}
              className="md-btn-filled md-ripple inline-flex h-9 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-full px-3 text-[15px] font-semibold sm:px-4"
            >
              <span className="hidden sm:inline" id="home-enter-label">
                {action}
              </span>
              <span className="sm:hidden">{state.authenticated ? t.enter : t.signIn}</span>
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
                <span id="home-hero-kicker">{t.product}</span>
              </div>

              <h1
                id="home-hero-title"
                className="cv-stagger mt-5 text-[38px] font-bold leading-[1.12] tracking-[-0.03em] md-text sm:text-[50px] xl:text-[58px]"
                style={{ '--d': '80ms', textWrap: 'balance' } as CSSProperties}
              >
                {t.headline}
                <br />
                {t.headlineEnd}
              </h1>

              <p
                id="home-hero-desc"
                className="cv-stagger mt-5 max-w-xl text-[15px] leading-relaxed md-text-variant"
                style={{ '--d': '160ms' } as CSSProperties}
              >
                {t.summary}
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
                  <span id="home-hero-primary-label">{action}</span>
                </button>
                <InstallButton locale={state.locale} />
              </div>

              <div
                className="cv-stagger mt-8 grid max-w-lg grid-cols-3 gap-3"
                style={{ '--d': '320ms' } as CSSProperties}
              >
                <div className="mdui-block-primary mdui-shape-pill-sm min-w-0 px-4 py-3.5">
                  <div className="truncate font-mono text-[24px] font-bold leading-none">
                    {t.driverCount}
                  </div>
                  <div id="home-stat-1" className="mt-1.5 text-[12px] font-medium opacity-85">
                    {t.drivers}
                  </div>
                </div>
                <div className="mdui-block-tertiary mdui-shape-pill-sm min-w-0 px-4 py-3.5">
                  <div className="truncate font-mono text-[24px] font-bold leading-none">
                    {t.chunks}
                  </div>
                  <div id="home-stat-2" className="mt-1.5 text-[12px] font-medium opacity-85">
                    {t.resumable}
                  </div>
                </div>
                <div className="mdui-block-quaternary mdui-shape-pill-sm min-w-0 px-4 py-3.5">
                  <div className="truncate font-mono text-[24px] font-bold leading-none">
                    {t.audits}
                  </div>
                  <div id="home-stat-3" className="mt-1.5 text-[12px] font-medium opacity-85">
                    {t.activity}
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
                      {t.capabilities}
                    </span>
                  </div>
                  <div
                    className="inline-flex flex-wrap items-center gap-1 rounded-full p-1"
                    style={{
                      backgroundColor:
                        'color-mix(in srgb, var(--md-on-primary-container) 10%, transparent)',
                    }}
                    role="tablist"
                    aria-label={t.capabilities}
                  >
                    {STAGE_ORDER.map((key) => {
                      const active = key === stageNode;
                      return (
                        <button
                          key={key}
                          type="button"
                          role="tab"
                          aria-selected={active}
                          data-stage-node={key}
                          onClick={() => setStageNode(key)}
                          className="stage-node-btn rounded-full px-2.5 py-1 text-[12px] font-semibold"
                          style={{
                            backgroundColor: active
                              ? 'var(--md-secondary-container)'
                              : 'transparent',
                            color: active
                              ? 'var(--md-on-secondary-container)'
                              : 'var(--md-on-surface-variant)',
                          }}
                        >
                          {t.stages[key].label}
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
                      <span id="stage-src-title" className="break-words text-[12px] font-bold">
                        {t.source}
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
                      <span id="stage-dst-title" className="break-words text-[12px] font-bold">
                        {stage.title}
                      </span>
                    </div>
                    <div
                      id="stage-active-endpoint"
                      className="mt-1 break-words font-mono text-[12px] opacity-85"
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
                    {t.access}
                  </span>
                </div>
                <div className="mt-5">
                  <div id="stage-metric-name" className="text-[15px] font-bold leading-snug">
                    {t.sharing}
                  </div>
                  <div className="mt-3 space-y-2 text-[12px]">
                    <div className="flex items-center justify-between gap-2">
                      <span className="opacity-80">{t.checks}</span>
                      <span className="font-semibold">{t.server}</span>
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="opacity-80">{t.revocation}</span>
                      <span className="font-semibold">{t.revoked}</span>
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
                    {t.stages.drive.label}
                  </span>
                </div>
                <div className="mt-4">
                  <div id="stage-mid-title" className="text-[15px] font-bold">
                    {t.workspace}
                  </div>
                  <div id="stage-mid-sub" className="mt-1 text-[12px] opacity-80">
                    {t.policy}
                  </div>
                </div>
                <div className="mt-4 flex flex-col gap-2">
                  <button
                    type="button"
                    data-home-jump="docs"
                    onClick={() => openOverlay('docs')}
                    className="mdui-pill-chip md-ripple flex items-center justify-between rounded-[14px] px-3.5 py-2.5 text-[12px] font-semibold"
                  >
                    <span id="stage-jump-tasks">{t.readDocs}</span>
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
              {t.overview}
            </span>
            <h2
              id="home-feat-heading"
              className="mt-3 text-[24px] font-bold leading-tight tracking-tight md-text"
            >
              {t.heading}
            </h2>
            <p id="home-feat-sub" className="mt-3 text-[15px] leading-relaxed md-text-variant">
              {t.intro}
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
                    01 {t.storage}
                  </span>
                </div>
                <h3 id="home-f1-t" className="mt-6 text-[24px] font-bold tracking-tight">
                  {t.storageTitle}
                </h3>
                <p id="home-f1-d" className="mt-3 max-w-xl text-[15px] leading-relaxed opacity-85">
                  {t.storageBody}
                </p>
              </div>
              <div className="mt-7 flex flex-wrap items-center gap-2.5">
                <span className="mdui-pill-chip rounded-full px-3.5 py-1.5 text-[12px] font-semibold">
                  {t.stages.local.title}
                </span>
                <span className="mdui-pill-chip rounded-full px-3.5 py-1.5 text-[12px] font-semibold">
                  {t.stages.s3.title}
                </span>
                <span className="mdui-pill-chip rounded-full px-3.5 py-1.5 text-[12px] font-semibold">
                  {t.stages.drive.title}
                </span>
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
                    02 {t.upload}
                  </span>
                </div>
                <h3 id="home-f2-t" className="mt-6 text-[24px] font-bold tracking-tight">
                  {t.uploadTitle}
                </h3>
                <p id="home-f2-d" className="mt-3 text-[15px] leading-relaxed opacity-85">
                  {t.uploadBody}
                </p>
              </div>
              <div className="mt-7">
                <button
                  type="button"
                  data-home-jump="docs"
                  onClick={() => openOverlay('docs')}
                  className="mdui-pill-chip md-ripple inline-flex items-center gap-2 rounded-full px-4 py-2.5 text-[12px] font-semibold"
                >
                  <span id="home-wf-cta">{t.uploadApi}</span>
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
                    03 {t.share}
                  </span>
                </div>
                <h3 id="home-f3-t" className="mt-6 text-[24px] font-bold tracking-tight">
                  {t.sharing}
                </h3>
                <p id="home-f3-d" className="mt-3 text-[15px] leading-relaxed opacity-85">
                  {t.shareBody}
                </p>
              </div>
              <div className="mt-7">
                <button
                  type="button"
                  data-home-jump="shares"
                  onClick={() => goWorkspace('shares')}
                  className="mdui-pill-chip md-ripple inline-flex items-center gap-2 rounded-full px-4 py-2.5 text-[12px] font-semibold"
                >
                  <span id="stage-jump-shares">{t.manageShares}</span>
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
                    04 {t.governance}
                  </span>
                </div>
                <h3 id="home-f4-t" className="mt-6 text-[24px] font-bold tracking-tight">
                  {t.governanceTitle}
                </h3>
                <p id="home-f4-d" className="mt-3 max-w-xl text-[15px] leading-relaxed opacity-85">
                  {t.governanceBody}
                </p>
              </div>
              <div className="mt-7 flex flex-wrap items-center gap-2.5">
                <button
                  type="button"
                  data-home-jump="settings"
                  onClick={() => goWorkspace('settings')}
                  className="mdui-pill-chip md-ripple inline-flex items-center gap-2 rounded-full px-4 py-2.5 text-[12px] font-semibold"
                >
                  <span>{t.viewStorage}</span>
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
              {t.scenarios}
            </span>
            <h2
              id="home-sc-heading"
              className="mt-3 text-[24px] font-bold leading-tight tracking-tight md-text"
            >
              {t.scenariosTitle}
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
                  {t.archiveTitle}
                </h3>
                <p id="home-sc1-d" className="mt-2.5 text-[15px] leading-relaxed opacity-85">
                  {t.archiveBody}
                </p>
              </div>
              <div className="mt-6 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] opacity-80">
                <span>{t.archiveStorage}</span>
                <span>{t.trash}</span>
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
                  {t.deliveryTitle}
                </h3>
                <p id="home-sc2-d" className="mt-2.5 text-[15px] leading-relaxed opacity-85">
                  {t.deliveryBody}
                </p>
              </div>
              <div className="mt-6 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] opacity-80">
                <span>{t.expiration}</span>
                <span>{t.revoke}</span>
              </div>
            </div>

            <div
              className="cv-reveal is-visible mdui-block-quaternary mdui-block-card mdui-shape-c flex min-w-0 flex-col justify-between p-7"
              style={{ '--rd': '160ms' } as CSSProperties}
            >
              <div className="min-w-0">
                <span className="mdui-pill-chip mdui-shape-badge inline-flex h-11 w-11 items-center justify-center">
                  <Icon name="activity" className="h-5 w-5" />
                </span>
                <h3 id="home-sc3-t" className="mt-5 text-[24px] font-bold">
                  {t.auditTitle}
                </h3>
                <p id="home-sc3-d" className="mt-2.5 text-[15px] leading-relaxed opacity-85">
                  {t.auditBody}
                </p>
              </div>
              <div className="mt-6 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] opacity-80">
                <span>{t.logs}</span>
                <span>{t.metrics}</span>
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
                  {t.plans}
                </span>
                <h2
                  id="home-price-title"
                  className="mt-3 text-[24px] font-bold tracking-tight md-text"
                >
                  {t.plansTitle}
                </h2>
                <p id="home-price-sub" className="mt-2 text-[15px] md-text-variant">
                  {t.plansBody}
                </p>
              </div>
              <button
                type="button"
                data-home-jump="billing"
                onClick={() => goWorkspace('billing')}
                className="md-btn-tonal md-ripple inline-flex h-11 shrink-0 items-center gap-1.5 rounded-full px-5 text-[15px] font-semibold"
              >
                <span id="home-price-more">{t.viewPlans}</span>
                <Icon name="chevron-right" className="h-4 w-4" />
              </button>
            </div>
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
              <div className="text-[15px] font-bold md-text">{state.brand}</div>
              <div id="home-footer-note" className="mt-0.5 text-[12px] md-text-variant">
                {t.product}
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
              {action}
            </button>
            {downloadEnabled ? (
              <button
                type="button"
                onClick={() => openOverlay('download')}
                className="md-btn-tonal md-ripple rounded-full px-4 py-2 text-[12px] font-semibold"
              >
                {topbar.download}
              </button>
            ) : null}
            <button
              type="button"
              onClick={() => openOverlay('docs')}
              className="md-btn-tonal md-ripple rounded-full px-4 py-2 text-[12px] font-semibold"
            >
              {topbar.docs}
            </button>
          </div>
        </div>
      </footer>
    </div>
  );
}
