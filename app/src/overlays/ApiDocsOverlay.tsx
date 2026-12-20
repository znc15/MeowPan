import ThemeButton from '../components/ui/ThemeButton';
import { useEffect, useMemo, useRef, useState } from 'react';
import { Icon } from '../components/ui/Icon';
import { ApiError, api, apiUrl } from '../lib/api';
import { API_DOCS_COPY, tagLabel } from './apiDocsContent';
import { ENDPOINT_SUMMARIES_EN } from './apiDocsSummaries';
import {
  endpointMethodClass,
  groupEndpoints,
  humanizeOperationId,
  parseOpenApiEndpoints,
  type ApiEndpoint,
} from './apiDocs';
import { LanguageButton } from '../lib/i18n/AppearanceButtons';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';

interface YamlState {
  status: 'loading' | 'ready' | 'error';
  text: string;
  error: unknown;
}

type TestState =
  | { status: 'idle' }
  | { status: 'loading' }
  | { status: 'success'; body: string }
  | { status: 'error'; error: unknown };

function LoadingLine({ id, label }: { id?: string; label: string }) {
  return (
    <div
      id={id}
      className="mt-4 flex items-center gap-2 text-[15px] md-text-variant"
      aria-busy="true"
    >
      <span
        className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
        aria-hidden="true"
      />
      {label}
    </div>
  );
}

export default function ApiDocsOverlay() {
  const { state, set, toast, openOverlay, goNav } = useApp();
  const locale = state.locale;
  const copy = API_DOCS_COPY[locale];
  const [yamlState, setYamlState] = useState<YamlState>({
    status: 'loading',
    text: '',
    error: null,
  });
  const [yamlAttempt, setYamlAttempt] = useState(0);
  const [testState, setTestState] = useState<TestState>({ status: 'idle' });
  const [showRawYaml, setShowRawYaml] = useState(false);
  const [query, setQuery] = useState('');
  const searchInput = useRef<HTMLInputElement>(null);
  const [activeTag, setActiveTag] = useState('all');
  const [copiedExample, setCopiedExample] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    api
      .fetchOpenApiYaml()
      .then((text) => {
        if (cancelled) return;
        setYamlState({ status: 'ready', text, error: null });
      })
      .catch((error) => {
        if (cancelled) return;
        setYamlState({ status: 'error', text: '', error });
      });
    return () => {
      cancelled = true;
    };
  }, [yamlAttempt]);

  useEffect(() => {
    if (!copiedExample) return;
    const timer = window.setTimeout(() => setCopiedExample(null), 2000);
    return () => window.clearTimeout(timer);
  }, [copiedExample]);

  const endpoints = useMemo(
    () => (yamlState.status === 'ready' ? parseOpenApiEndpoints(yamlState.text) : []),
    [yamlState.status, yamlState.text],
  );
  const groups = useMemo(() => groupEndpoints(endpoints), [endpoints]);
  const tagEntries = useMemo(
    () => groups.map((group) => [group.tag, group.rows.length] as const),
    [groups],
  );
  const effectiveTag =
    activeTag === 'all' || tagEntries.some(([tag]) => tag === activeTag) ? activeTag : 'all';
  const searchTerms = useMemo(
    () => query.trim().toLowerCase().split(/\s+/).filter(Boolean),
    [query],
  );
  const filteredGroups = useMemo(
    () =>
      groups.flatMap((group) => {
        if (effectiveTag !== 'all' && group.tag !== effectiveTag) return [];
        const rows = group.rows.filter((row) => {
          if (!searchTerms.length) return true;
          const haystack = [
            row.method,
            row.path,
            row.summary,
            row.operationId,
            row.tag,
            tagLabel(group.tag, 'zh-CN'),
            tagLabel(group.tag, 'en-US'),
            ENDPOINT_SUMMARIES_EN[row.operationId] ?? '',
            humanizeOperationId(row.operationId),
          ]
            .join(' ')
            .toLowerCase();
          return searchTerms.every((term) => haystack.includes(term));
        });
        return rows.length ? [{ tag: group.tag, rows }] : [];
      }),
    [groups, effectiveTag, searchTerms],
  );
  const visibleCount = useMemo(
    () => filteredGroups.reduce((sum, group) => sum + group.rows.length, 0),
    [filteredGroups],
  );
  const isFiltering = searchTerms.length > 0 || effectiveTag !== 'all';

  const baseUrl = useMemo(() => {
    if (typeof window === 'undefined') return '/api/v1';
    try {
      return new URL(apiUrl('/api/v1'), window.location.origin).href.replace(/\/+$/, '');
    } catch {
      return '/api/v1';
    }
  }, []);
  const specHref = apiUrl('/api/v1/openapi.yaml');
  const yamlLineCount = yamlState.status === 'ready' ? yamlState.text.split(/\r?\n/).length : 0;
  const examples = useMemo(() => copy.examples.items(baseUrl), [copy, baseUrl]);

  const localizeSummary = (row: ApiEndpoint): string => {
    if (locale === 'zh-CN') {
      return row.summary || humanizeOperationId(row.operationId) || row.path;
    }
    return (
      ENDPOINT_SUMMARIES_EN[row.operationId] || humanizeOperationId(row.operationId) || row.path
    );
  };

  const enterWorkspace = () => {
    if (state.authenticated) {
      goNav('files');
    } else {
      set('authMode', 'login');
      openOverlay('auth');
    }
  };

  const retryYaml = () => {
    setYamlState({ status: 'loading', text: '', error: null });
    setYamlAttempt((value) => value + 1);
  };

  const copyText = (text: string, message: string): Promise<boolean> => {
    const clipboard = typeof navigator !== 'undefined' ? navigator.clipboard : undefined;
    if (!clipboard) {
      toast(copy.common.copyFailed, 'error');
      return Promise.resolve(false);
    }
    return clipboard
      .writeText(text)
      .then(() => {
        toast(message, 'success');
        return true;
      })
      .catch(() => {
        toast(copy.common.copyFailed, 'error');
        return false;
      });
  };

  const copyExample = (id: string, code: string) => {
    void copyText(code, copy.toasts.exampleCopied).then((ok) => {
      if (ok) setCopiedExample(id);
    });
  };

  const resetFilters = () => {
    setQuery('');
    setActiveTag('all');
  };

  const runBootstrapTest = async () => {
    if (testState.status === 'loading') return;
    setTestState({ status: 'loading' });
    try {
      const data = await api.bootstrap();
      const safe = {
        ...data,
        csrf_token: data.csrf_token ? '<redacted>' : undefined,
      };
      setTestState({ status: 'success', body: JSON.stringify(safe, null, 2) });
    } catch (error) {
      setTestState({ status: 'error', error });
    }
  };

  return (
    <div
      id="docs-page-overlay"
      className="md-shell cv-overlay-enter fixed inset-0 z-50 flex flex-col overflow-x-hidden overflow-y-auto scroll-smooth"
    >
      <header
        id="api-docs-header"
        className="mp-hairline-b sticky top-0 z-30 backdrop-blur-md"
        style={{ backgroundColor: 'color-mix(in srgb, var(--md-surface) 86%, transparent)' }}
      >
        <div className="mx-auto flex h-16 max-w-7xl items-center justify-between gap-2 px-4 sm:gap-3 sm:px-6 lg:px-8">
          <button
            type="button"
            className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
            onClick={() => openOverlay('home')}
            aria-label={copy.header.backHome}
            title={copy.header.backHome}
          >
            <div
              className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[14px]"
              style={{
                backgroundColor: 'var(--md-primary)',
                color: 'var(--md-on-primary)',
              }}
            >
              <Icon name="book-open-text" className="h-5 w-5" />
            </div>
            <span className="min-w-0 truncate text-[15px] font-bold tracking-tight md-text">
              {state.brand || 'MeowPan'}
            </span>
            <span
              className="hidden shrink-0 rounded-full px-2.5 py-0.5 text-[12px] font-semibold sm:inline-flex"
              style={{
                backgroundColor: 'var(--md-primary-container)',
                color: 'var(--md-on-primary-container)',
              }}
            >
              {copy.header.badge}
            </span>
          </button>

          <nav className="hidden items-center gap-1 whitespace-nowrap lg:flex">
            <button
              type="button"
              className="md-btn-text md-ripple rounded-full px-3.5 py-2 text-[15px] font-semibold"
              onClick={() => openOverlay('home')}
            >
              {copy.header.home}
            </button>
            {state.features.download_enabled ? (
              <button
                type="button"
                className="md-btn-text md-ripple rounded-full px-3.5 py-2 text-[15px] font-semibold"
                onClick={() => openOverlay('download')}
              >
                {copy.header.download}
              </button>
            ) : null}
            <button
              type="button"
              className="mdui-block-violet rounded-full px-4 py-2 text-[15px] font-bold"
              onClick={() => openOverlay('docs')}
              aria-current="page"
            >
              {copy.header.docs}
            </button>
          </nav>

          <div className="flex shrink-0 items-center gap-1 sm:gap-1.5">
            <LanguageButton locale={locale} onChange={(next) => set('locale', next)} />
            <ThemeButton className="md-btn-text md-ripple flex h-10 w-10 items-center justify-center rounded-full" />
            <button
              type="button"
              className="md-btn-filled md-ripple inline-flex h-9 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-3 text-[15px] font-semibold sm:px-4"
              onClick={enterWorkspace}
              aria-label={copy.header.enterFull}
            >
              <span className="sm:hidden">{copy.header.enterShort}</span>
              <span className="hidden sm:inline">{copy.header.enterFull}</span>
              <Icon name="arrow-right" className="hidden h-4 w-4 sm:block" />
            </button>
          </div>
        </div>
      </header>

      <nav
        data-api-docs-mobile-nav
        className="mp-hairline-b sticky top-16 z-20 backdrop-blur-md lg:hidden"
        aria-label={copy.header.docs}
        style={{ backgroundColor: 'color-mix(in srgb, var(--md-surface) 88%, transparent)' }}
      >
        <div className="mp-chip-strip mx-auto max-w-7xl px-4 py-2 sm:px-6">
          {copy.sections.map((section) => (
            <a
              key={section.id}
              href={`#${section.id}`}
              className="md-btn-text rounded-full px-3 py-1.5 text-[12px] font-semibold"
            >
              {section.label}
            </a>
          ))}
        </div>
      </nav>

      <main className="mx-auto grid w-full max-w-7xl min-w-0 flex-1 grid-cols-1 gap-6 px-4 py-6 sm:px-6 lg:grid-cols-12 lg:px-8 lg:py-10">
        <aside data-api-docs-aside className="hidden min-w-0 lg:col-span-3 lg:block">
          <div className="md-container mdui-shape-pill-sm p-3 lg:sticky lg:top-24">
            <div className="px-3 pb-2 pt-1 font-mono text-[12px] font-bold uppercase tracking-wider md-text-variant">
              {copy.header.docs}
            </div>
            <nav className="space-y-1 text-[15px]" aria-label={copy.header.docs}>
              {copy.sections.map((section) => (
                <a
                  key={section.id}
                  href={`#${section.id}`}
                  className="md-btn-text flex items-center gap-2.5 rounded-full px-3.5 py-2 text-[15px] font-semibold"
                >
                  <Icon name={section.icon} className="h-4 w-4" />
                  {section.label}
                </a>
              ))}
            </nav>
          </div>
        </aside>

        <div className="min-w-0 space-y-6 lg:col-span-9">
          <section
            id="doc-overview"
            className="mdui-block-violet mdui-shape-a min-w-0 scroll-mt-24 p-6 sm:p-9"
          >
            <div className="flex flex-wrap items-center gap-2">
              {copy.hero.badges.map((badge) => (
                <span
                  key={badge}
                  className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold"
                >
                  {badge}
                </span>
              ))}
            </div>
            <h1 className="mt-4 text-[30px] font-bold leading-tight tracking-tight">
              {copy.hero.title}
            </h1>
            <p className="mt-2.5 max-w-2xl text-[15px] leading-relaxed opacity-85">
              {copy.hero.description}
            </p>
            <div className="mt-5 grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="mdui-pill-chip min-w-0 rounded-[16px] p-4">
                <div className="font-mono text-[12px] font-bold opacity-75">
                  {copy.hero.baseUrl}
                </div>
                <div className="mt-1 flex items-center justify-between gap-2">
                  <span className="min-w-0 break-all font-mono text-[15px] font-bold">
                    {baseUrl}
                  </span>
                  <button
                    type="button"
                    data-copy-base-url
                    className="shrink-0 rounded-full px-2 py-1 text-[12px] font-semibold hover:underline"
                    onClick={() => void copyText(baseUrl, copy.toasts.baseUrlCopied)}
                  >
                    {copy.common.copy}
                  </button>
                </div>
              </div>
              <div className="mdui-pill-chip min-w-0 rounded-[16px] p-4">
                <div className="font-mono text-[12px] font-bold opacity-75">{copy.hero.auth}</div>
                <div className="mt-1 text-[15px] font-bold">{copy.hero.authValue}</div>
                <div className="mt-1 text-[12px] opacity-80">{copy.hero.authNote}</div>
              </div>
            </div>
            <div className="mt-4 flex flex-wrap items-center gap-3">
              <a
                href={specHref}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1.5 text-[12px] font-semibold underline underline-offset-4 hover:opacity-80"
              >
                <Icon name="file-code-2" className="h-4 w-4" />
                {copy.hero.contractLink} {copy.openapi.sourceLink}
                <Icon name="external-link" className="h-3.5 w-3.5" />
              </a>
            </div>
          </section>

          <section
            id="doc-auth"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border-[0.5px] md-border-subtle p-6 sm:p-7"
          >
            <h2 className="text-[20px] font-bold md-text">{copy.auth.title}</h2>
            <p className="mt-2 text-[15px] leading-relaxed md-text-variant">{copy.auth.intro}</p>
            <div className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-2">
              <div className="md-container min-w-0 rounded-[16px] p-4">
                <h3 className="text-[15px] font-semibold md-text">{copy.auth.sessionTitle}</h3>
                <p className="mt-1.5 text-[15px] leading-relaxed md-text-variant">
                  {copy.auth.sessionBody}
                </p>
              </div>
              <div className="md-container min-w-0 rounded-[16px] p-4">
                <h3 className="text-[15px] font-semibold md-text">{copy.auth.tokenTitle}</h3>
                <p className="mt-1.5 text-[15px] leading-relaxed md-text-variant">
                  {copy.auth.tokenBody}
                </p>
              </div>
            </div>
            <div className="mt-5">
              <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                <h3 className="text-[15px] font-semibold md-text">{copy.auth.scopeTitle}</h3>
                <p className="max-w-2xl text-[12px] leading-relaxed md-text-variant">
                  {copy.auth.scopeIntro}
                </p>
              </div>
              <div data-api-docs-scopes className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
                {copy.auth.scopes.map((scope) => (
                  <div
                    key={scope.name}
                    data-scope={scope.name}
                    className="md-container flex min-w-0 flex-col gap-2 rounded-[16px] p-4"
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <code className="md-container-high rounded-full px-2 py-0.5 font-mono text-[12px] font-bold md-text">
                        {scope.name}
                      </code>
                      <span className="mp-status-info rounded-full px-2 py-0.5 text-[12px] font-semibold">
                        {scope.badge}
                      </span>
                    </div>
                    <p className="text-[15px] leading-relaxed md-text-variant">{scope.body}</p>
                    {scope.routes.length ? (
                      <div className="mt-auto space-y-1.5">
                        {scope.routes.map((route) => (
                          <code
                            key={route}
                            className="md-container-high block min-w-0 break-all rounded-[8px] px-2.5 py-1.5 font-mono text-[12px] md-text"
                          >
                            {route}
                          </code>
                        ))}
                      </div>
                    ) : null}
                  </div>
                ))}
              </div>
              <p className="mt-3 text-[12px] leading-relaxed md-text-variant">
                {copy.auth.tokenNote}
              </p>
            </div>
          </section>

          <section
            id="doc-try"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border-[0.5px] md-border-subtle p-6 sm:p-7"
          >
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="min-w-0">
                <h2 className="text-[20px] font-bold md-text">{copy.tryIt.title}</h2>
                <p className="mt-1 text-[15px] md-text-variant">{copy.tryIt.description}</p>
              </div>
              <button
                type="button"
                id="api-docs-try-btn"
                onClick={() => void runBootstrapTest()}
                disabled={testState.status === 'loading'}
                aria-busy={testState.status === 'loading'}
                className="md-btn-filled md-ripple inline-flex h-10 shrink-0 items-center justify-center gap-2 rounded-full px-5 text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
              >
                {testState.status === 'loading' ? (
                  <span
                    className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                    aria-hidden="true"
                  />
                ) : (
                  <Icon name="play-circle" className="h-4 w-4" />
                )}
                <span>
                  {testState.status === 'loading' ? copy.tryIt.loading : copy.tryIt.button}
                </span>
              </button>
            </div>
            {testState.status === 'success' ? (
              <div className="mt-4 min-w-0" data-api-docs-try-status="success">
                <div className="mp-status-success inline-flex rounded-full px-3 py-1 font-mono text-[12px] font-semibold">
                  GET /api/v1/bootstrap 200 OK
                </div>
                <pre className="md-container mt-3 max-w-full overflow-x-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed md-text">
                  {testState.body}
                </pre>
              </div>
            ) : null}
            {testState.status === 'error' ? (
              <div
                role="alert"
                data-api-docs-try-status="error"
                className="mp-status-error mt-4 flex flex-col gap-1 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
              >
                <span className="font-mono">
                  {testState.error instanceof ApiError
                    ? `HTTP ${testState.error.status} ${testState.error.code}`
                    : copy.tryIt.errorTitle}
                </span>
                <span className="break-words">{formatError(locale, testState.error)}</span>
              </div>
            ) : null}
          </section>

          <section
            id="doc-endpoints"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border-[0.5px] md-border-subtle p-6 sm:p-7"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-[20px] font-bold md-text">{copy.endpoints.title}</h2>
              <span
                id="api-docs-result-count"
                aria-live="polite"
                className="md-container rounded-full px-3 py-1 font-mono text-[12px] font-semibold md-text"
              >
                {yamlState.status === 'ready'
                  ? isFiltering
                    ? copy.endpoints.countShown(visibleCount, endpoints.length)
                    : copy.endpoints.countTotal(endpoints.length)
                  : '...'}
              </span>
            </div>

            {yamlState.status === 'loading' ? (
              <LoadingLine label={copy.endpoints.loading} />
            ) : yamlState.status === 'error' ? (
              <div
                role="alert"
                className="mp-status-error mt-4 flex flex-col items-start gap-3 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
              >
                <div className="flex items-start gap-2">
                  <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
                  <span className="break-words">{formatError(locale, yamlState.error)}</span>
                </div>
                <button
                  type="button"
                  className="md-btn-tonal md-ripple h-9 rounded-[10px] px-3 text-[12px] font-semibold"
                  onClick={retryYaml}
                >
                  {copy.endpoints.retry}
                </button>
              </div>
            ) : endpoints.length === 0 ? (
              <p className="mt-4 text-[15px] md-text-variant">{copy.endpoints.parseEmpty}</p>
            ) : (
              <>
                <div className="mt-4 flex min-w-0 flex-col gap-3">
                  <div className="relative min-w-0">
                    <Icon
                      name="search"
                      className="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 md-text-variant"
                    />
                    <input
                      id="api-docs-search"
                      ref={searchInput}
                      type="search"
                      autoComplete="off"
                      spellCheck={false}
                      aria-label={copy.endpoints.searchLabel}
                      placeholder={copy.endpoints.searchPlaceholder}
                      value={query}
                      onChange={(event) => setQuery(event.target.value)}
                      className="md-container-high md-text h-10 w-full min-w-0 rounded-full border-[0.5px] md-border-subtle pl-10 pr-10 text-[15px] outline-none placeholder:opacity-70 [&::-webkit-search-cancel-button]:hidden"
                    />
                    {query ? (
                      <button
                        type="button"
                        data-api-docs-clear-search
                        aria-label={copy.endpoints.clearSearch}
                        title={copy.endpoints.clearSearch}
                        className="md-btn-text md-ripple absolute right-1 top-1/2 grid h-8 w-8 -translate-y-1/2 place-items-center rounded-full"
                        onClick={() => {
                          setQuery('');
                          searchInput.current?.focus();
                        }}
                      >
                        <Icon name="x" className="h-4 w-4" />
                      </button>
                    ) : null}
                  </div>
                  <div
                    className="flex min-w-0 flex-wrap items-center gap-1.5"
                    role="group"
                    aria-label={copy.endpoints.filterLabel}
                  >
                    <button
                      type="button"
                      data-api-docs-tag="all"
                      aria-pressed={effectiveTag === 'all'}
                      onClick={() => setActiveTag('all')}
                      className={`shrink-0 rounded-full px-3 py-1.5 text-[12px] font-semibold ${
                        effectiveTag === 'all' ? 'md-btn-filled' : 'md-btn-text md-container'
                      }`}
                    >
                      {copy.endpoints.allTags} ({endpoints.length})
                    </button>
                    {tagEntries.map(([tag, count]) => (
                      <button
                        key={tag}
                        type="button"
                        data-api-docs-tag={tag}
                        aria-pressed={effectiveTag === tag}
                        onClick={() => setActiveTag(tag)}
                        className={`shrink-0 rounded-full px-3 py-1.5 text-[12px] font-semibold ${
                          effectiveTag === tag ? 'md-btn-filled' : 'md-btn-text md-container'
                        }`}
                      >
                        {tagLabel(tag, locale)} ({count})
                      </button>
                    ))}
                  </div>
                </div>

                {filteredGroups.length === 0 ? (
                  <div
                    data-api-docs-empty
                    className="md-container mt-5 flex flex-col items-start gap-3 rounded-[16px] p-5"
                  >
                    <div className="flex items-center gap-2 text-[15px] font-semibold md-text">
                      <Icon name="search" className="h-4 w-4" />
                      {copy.endpoints.emptyTitle}
                    </div>
                    <p className="text-[12px] md-text-variant">{copy.endpoints.emptyBody}</p>
                    <button
                      type="button"
                      data-api-docs-reset
                      className="md-btn-tonal md-ripple rounded-full px-4 py-2 text-[12px] font-semibold"
                      onClick={resetFilters}
                    >
                      {copy.endpoints.reset}
                    </button>
                  </div>
                ) : (
                  <div id="api-docs-endpoints-list" className="mt-5 space-y-5">
                    {filteredGroups.map((group) => (
                      <div key={group.tag} className="min-w-0">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <h3 className="text-[15px] font-semibold md-text">
                            {tagLabel(group.tag, locale)}
                          </h3>
                          <span className="font-mono text-[12px] md-text-variant">
                            {group.rows.length}
                          </span>
                        </div>
                        <ul className="mt-2 space-y-2">
                          {group.rows.map((row) => {
                            const fullPath = `/api/v1${row.path}`;
                            return (
                              <li
                                key={`${row.method} ${row.path}`}
                                data-api-endpoint={`${row.method} ${row.path}`}
                                className="md-container flex min-w-0 flex-col gap-2 rounded-[14px] p-3"
                              >
                                <div className="flex min-w-0 items-start gap-2">
                                  <span
                                    className={`${endpointMethodClass(row.method)} mt-0.5 shrink-0 rounded-full px-2.5 py-0.5 font-mono text-[12px] font-bold`}
                                  >
                                    {row.method}
                                  </span>
                                  <code className="min-w-0 flex-1 break-all font-mono text-[15px] font-semibold md-text">
                                    {fullPath}
                                  </code>
                                  <button
                                    type="button"
                                    data-copy-path={`${row.method} ${row.path}`}
                                    aria-label={`${copy.endpoints.copyPath}: ${fullPath}`}
                                    title={copy.endpoints.copyPath}
                                    className="md-btn-text md-ripple -mr-1 -mt-1 grid h-8 w-8 shrink-0 place-items-center rounded-full"
                                    onClick={() => void copyText(fullPath, copy.toasts.pathCopied)}
                                  >
                                    <Icon name="copy" className="h-4 w-4" />
                                  </button>
                                </div>
                                <p
                                  data-api-endpoint-summary
                                  className="min-w-0 break-words text-[12px] leading-relaxed md-text-variant"
                                >
                                  {localizeSummary(row)}
                                </p>
                              </li>
                            );
                          })}
                        </ul>
                      </div>
                    ))}
                  </div>
                )}
              </>
            )}
          </section>

          <section
            id="doc-pagination"
            className="mdui-block-quaternary mdui-shape-b min-w-0 scroll-mt-24 p-6 sm:p-7"
          >
            <h2 className="text-[20px] font-bold">{copy.pagination.title}</h2>
            <div className="mt-4 grid grid-cols-1 gap-3 sm:grid-cols-2">
              {copy.pagination.cards.map((card) => (
                <div key={card.title} className="mdui-pill-chip min-w-0 rounded-[16px] p-4">
                  <h3 className="font-mono text-[12px] font-bold opacity-75">{card.title}</h3>
                  <p className="mt-1.5 text-[15px] leading-relaxed">{card.body}</p>
                </div>
              ))}
            </div>
            <pre className="mdui-pill-chip mt-4 max-w-full overflow-x-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed">
              {copy.pagination.snippet}
            </pre>
          </section>

          <section
            id="doc-examples"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border-[0.5px] md-border-subtle p-6 sm:p-7"
          >
            <h2 className="text-[20px] font-bold md-text">{copy.examples.title}</h2>
            <p className="mt-2 text-[15px] leading-relaxed md-text-variant">
              {copy.examples.description}
            </p>
            <div className="mt-4 space-y-4">
              {examples.map((example) => (
                <div
                  key={example.id}
                  data-example={example.id}
                  className="md-container min-w-0 rounded-[16px] p-4"
                >
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="min-w-0">
                      <h3 className="text-[15px] font-semibold md-text">{example.title}</h3>
                      <p className="mt-1 text-[12px] leading-relaxed md-text-variant">
                        {example.description}
                      </p>
                    </div>
                    <button
                      type="button"
                      data-copy-example={example.id}
                      className="md-btn-tonal md-ripple inline-flex h-9 shrink-0 items-center gap-1.5 rounded-full px-3 text-[12px] font-semibold"
                      onClick={() => copyExample(example.id, example.code)}
                      aria-label={`${copy.common.copy}: ${example.title}`}
                    >
                      <Icon
                        name={copiedExample === example.id ? 'check' : 'copy'}
                        className="h-4 w-4"
                      />
                      <span aria-live="polite">
                        {copiedExample === example.id ? copy.examples.copied : copy.common.copy}
                      </span>
                    </button>
                  </div>
                  <pre className="md-container-high mt-3 max-w-full overflow-x-auto rounded-[12px] p-3.5 font-mono text-[12px] leading-relaxed md-text">
                    {example.code}
                  </pre>
                </div>
              ))}
            </div>
          </section>

          <section
            id="doc-errors"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border-[0.5px] md-border-subtle p-6 sm:p-7"
          >
            <h2 className="text-[20px] font-bold md-text">{copy.errors.title}</h2>
            <p className="mt-2 text-[15px] leading-relaxed md-text-variant">
              {copy.errors.description}
            </p>
            <pre className="md-container mt-4 max-w-full overflow-x-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed md-text">
              {copy.errors.sample}
            </pre>
            <div className="mt-4 max-w-full overflow-x-auto">
              <table className="w-full min-w-[560px] border-collapse text-left text-[15px]">
                <thead>
                  <tr className="mp-hairline-b text-[12px] md-text-variant">
                    {copy.errors.columns.map((column) => (
                      <th key={column} className="px-3 py-2 font-semibold">
                        {column}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {copy.errors.rows.map((item) => (
                    <tr key={item.code} className="mp-hairline-b align-top">
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[12px] md-text-variant">
                        {item.status}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[12px] font-semibold md-text">
                        {item.code}
                      </td>
                      <td className="px-3 py-2.5 text-[15px] md-text-variant">{item.handling}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>

          <section
            id="doc-openapi"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border-[0.5px] md-border-subtle p-6 sm:p-7"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-[20px] font-bold md-text">{copy.openapi.title}</h2>
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  id="api-docs-toggle-raw"
                  aria-expanded={showRawYaml}
                  aria-controls="api-docs-raw-yaml"
                  className="md-btn-tonal md-ripple rounded-full px-4 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
                  onClick={() => setShowRawYaml((value) => !value)}
                  disabled={yamlState.status !== 'ready'}
                >
                  {showRawYaml ? copy.openapi.hideRaw : copy.openapi.showRaw}
                </button>
                <button
                  type="button"
                  id="api-docs-copy-yaml"
                  className="md-btn-text rounded-full px-3 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
                  disabled={yamlState.status !== 'ready'}
                  onClick={() => void copyText(yamlState.text, copy.toasts.yamlCopied)}
                >
                  {copy.openapi.copyYaml}
                </button>
                <a
                  id="api-docs-open-yaml"
                  href={specHref}
                  target="_blank"
                  rel="noreferrer"
                  className="md-btn-tonal md-ripple inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-[12px] font-semibold"
                >
                  <Icon name="external-link" className="h-3.5 w-3.5" />
                  {copy.openapi.openFile}
                </a>
              </div>
            </div>
            <p className="mt-2 text-[15px] md-text-variant">
              {copy.openapi.source}
              <a
                id="api-docs-source-link"
                href={specHref}
                target="_blank"
                rel="noreferrer"
                className="font-mono text-[12px] font-semibold underline underline-offset-2 hover:opacity-80"
              >
                {copy.openapi.sourceLink}
              </a>
              {yamlState.status === 'ready' ? copy.openapi.loadedLines(yamlLineCount) : ''}
            </p>
            {yamlState.status === 'loading' ? (
              <LoadingLine id="api-docs-yaml-loading" label={copy.openapi.loading} />
            ) : yamlState.status === 'error' ? (
              <div
                role="alert"
                className="mp-status-error mt-4 flex flex-col items-start gap-3 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
              >
                <div className="flex items-start gap-2">
                  <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
                  <span className="break-words">{formatError(locale, yamlState.error)}</span>
                </div>
                <button
                  type="button"
                  className="md-btn-tonal md-ripple h-9 rounded-[10px] px-3 text-[12px] font-semibold"
                  onClick={retryYaml}
                >
                  {copy.openapi.retry}
                </button>
              </div>
            ) : showRawYaml ? (
              <pre
                id="api-docs-raw-yaml"
                className="md-container mt-4 max-h-[420px] max-w-full overflow-x-auto overflow-y-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed md-text"
              >
                {yamlState.text}
              </pre>
            ) : null}
          </section>
        </div>
      </main>

      <footer className="mx-auto w-full max-w-7xl px-4 pb-8 sm:px-6 lg:px-8">
        <div className="md-container flex flex-col items-start justify-between gap-4 rounded-[28px] px-7 py-6 sm:flex-row sm:items-center">
          <div className="text-[15px] font-semibold md-text">{copy.footer.title}</div>
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              className="md-btn-text rounded-full px-4 py-2 text-[12px] font-semibold"
              onClick={() => openOverlay('home')}
            >
              {copy.footer.home}
            </button>
            {state.features.download_enabled ? (
              <button
                type="button"
                className="md-btn-tonal rounded-full px-4 py-2 text-[12px] font-semibold"
                onClick={() => openOverlay('download')}
              >
                {copy.footer.download}
              </button>
            ) : null}
            <button
              type="button"
              className="md-btn-filled rounded-full px-4 py-2 text-[12px] font-semibold"
              onClick={enterWorkspace}
            >
              {copy.footer.enter}
            </button>
          </div>
        </div>
      </footer>
    </div>
  );
}
