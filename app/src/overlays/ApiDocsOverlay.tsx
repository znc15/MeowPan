import { useEffect, useMemo, useState } from 'react';
import { Icon } from '../components/ui/Icon';
import { ApiError, api, formatApiErrorMessage } from '../lib/api';
import { useApp } from '../lib/store';

interface EndpointRow {
  method: string;
  path: string;
  summary: string;
  tag: string;
}

interface ErrorDoc {
  status: string;
  code: string;
  handling: string;
}

interface YamlState {
  status: 'loading' | 'ready' | 'error';
  text: string;
  error: string | null;
}

interface TestState {
  status: 'idle' | 'loading' | 'success' | 'error';
  title?: string;
  body?: string;
  error?: string;
}

const METHOD_CLASS: Record<string, string> = {
  GET: 'mp-status-info',
  POST: 'mp-status-success',
  PUT: 'mp-status-warn',
  PATCH: 'mp-status-warn',
  DELETE: 'md-container',
};

const ERROR_DICTIONARY: ErrorDoc[] = [
  { status: '400', code: 'INVALID_ARGUMENT', handling: '按 field_errors 在原位修正字段' },
  { status: '401', code: 'SESSION_EXPIRED', handling: '保留返回路径并重新登录' },
  { status: '403', code: 'PERMISSION_DENIED', handling: '提示无权访问，不披露受限资源' },
  { status: '404', code: 'RESOURCE_NOT_FOUND', handling: '无权与不存在统一提示无法访问' },
  { status: '409', code: 'NAME_CONFLICT', handling: '改名或选择其他位置，禁止静默覆盖' },
  { status: '409', code: 'QUOTA_EXCEEDED', handling: '释放空间或调整配额后重试' },
  { status: '412', code: 'VERSION_CONFLICT', handling: '刷新版本后使用新 If-Match 重试' },
  { status: '409', code: 'DRIVE_REAUTH_REQUIRED', handling: '在存储与连接中重新授权 Google Drive' },
  { status: '429', code: 'RATE_LIMITED', handling: '按 retry_after_seconds 等待后重试' },
  { status: '502', code: 'PROVIDER_ERROR', handling: '显示安全摘要与追踪号，可重试' },
  { status: '503', code: 'STORAGE_UNAVAILABLE', handling: '检查存储配置或稍后重试' },
  { status: '4xx', code: 'CURSOR_EXPIRED', handling: '清空游标后重新加载列表' },
  {
    status: '409',
    code: 'IDEMPOTENCY_CONFLICT',
    handling: '同一 Idempotency-Key 携带了不同请求内容',
  },
  { status: '5xx', code: 'INTERNAL_ERROR', handling: '显示安全摘要与追踪号' },
];

function parseOpenApiEndpoints(yaml: string): EndpointRow[] {
  const rows: EndpointRow[] = [];
  let inPaths = false;
  let currentPath = '';
  let current: EndpointRow | null = null;
  const flush = () => {
    if (current) {
      rows.push(current);
      current = null;
    }
  };
  for (const rawLine of yaml.split(/\r?\n/)) {
    const line = rawLine.replace(/\s+$/, '');
    if (!inPaths) {
      if (line === 'paths:') inPaths = true;
      continue;
    }
    if (line.startsWith('components:')) {
      flush();
      break;
    }
    const pathMatch = line.match(/^ {2}(\/\S*):\s*$/);
    if (pathMatch) {
      flush();
      currentPath = pathMatch[1];
      continue;
    }
    const methodMatch = line.match(/^ {4}(get|post|put|patch|delete|head|options):\s*$/i);
    if (methodMatch) {
      flush();
      current = {
        method: methodMatch[1].toUpperCase(),
        path: currentPath,
        summary: '',
        tag: '',
      };
      continue;
    }
    if (!current) continue;
    const summaryMatch = line.match(/^ {6}summary:\s*(.+)$/);
    if (summaryMatch) {
      current.summary = summaryMatch[1].trim().replace(/^['"]|['"]$/g, '');
      continue;
    }
    const tagsMatch = line.match(/^ {6}tags:\s*\[([^\]]*)\]/);
    if (tagsMatch) {
      current.tag = tagsMatch[1].split(',')[0]?.trim() ?? '';
    }
  }
  flush();
  return rows;
}

function groupEndpoints(rows: EndpointRow[]): Array<{ tag: string; rows: EndpointRow[] }> {
  const groups: Array<{ tag: string; rows: EndpointRow[] }> = [];
  for (const row of rows) {
    const tag = row.tag || '其他';
    const existing = groups.find((group) => group.tag === tag);
    if (existing) existing.rows.push(row);
    else groups.push({ tag, rows: [row] });
  }
  return groups;
}

export default function ApiDocsOverlay() {
  const { state, set, toggleTheme, toast, openOverlay, goNav } = useApp();
  const [yamlState, setYamlState] = useState<YamlState>({
    status: 'loading',
    text: '',
    error: null,
  });
  const [yamlAttempt, setYamlAttempt] = useState(0);
  const [testState, setTestState] = useState<TestState>({ status: 'idle' });
  const [showRawYaml, setShowRawYaml] = useState(false);

  useEffect(() => {
    let cancelled = false;
    api
      .fetchOpenApiYaml()
      .then((text) => {
        if (cancelled) return;
        setYamlState({ status: 'ready', text, error: null });
      })
      .catch((err) => {
        if (cancelled) return;
        setYamlState({ status: 'error', text: '', error: formatApiErrorMessage(err) });
      });
    return () => {
      cancelled = true;
    };
  }, [yamlAttempt]);

  const endpoints = useMemo(
    () => (yamlState.status === 'ready' ? parseOpenApiEndpoints(yamlState.text) : []),
    [yamlState.status, yamlState.text],
  );
  const endpointGroups = useMemo(() => groupEndpoints(endpoints), [endpoints]);
  const baseUrl = typeof window !== 'undefined' ? `${window.location.origin}/api/v1` : '/api/v1';
  const yamlLineCount = yamlState.status === 'ready' ? yamlState.text.split('\n').length : 0;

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

  const copyText = (text: string, message: string) => {
    const clipboard = typeof navigator !== 'undefined' ? navigator.clipboard : undefined;
    if (!clipboard) {
      toast('复制失败，请手动复制', 'error');
      return;
    }
    void clipboard
      .writeText(text)
      .then(() => toast(message))
      .catch(() => toast('复制失败，请手动复制', 'error'));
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
      setTestState({
        status: 'success',
        title: 'GET /api/v1/bootstrap 200 OK',
        body: JSON.stringify(safe, null, 2),
      });
    } catch (err) {
      const title = err instanceof ApiError ? `HTTP ${err.status} ${err.code}` : '请求失败';
      setTestState({
        status: 'error',
        title,
        error: formatApiErrorMessage(err),
      });
    }
  };

  return (
    <div
      id="docs-page-overlay"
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
              <Icon name="book-open-text" className="h-5 w-5" />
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
              API Docs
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
            {state.features.download_enabled ? (
              <button
                type="button"
                className="md-btn-text md-ripple rounded-full px-3.5 py-2 text-[15px] font-semibold"
                onClick={() => openOverlay('download')}
              >
                下载客户端
              </button>
            ) : null}
            <button
              type="button"
              className="mdui-block-violet rounded-full px-4 py-2 text-[15px] font-bold"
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

      <main className="mx-auto grid w-full max-w-7xl min-w-0 flex-1 grid-cols-1 gap-6 px-4 py-8 sm:px-6 lg:grid-cols-12 lg:px-8 lg:py-10">
        <aside className="min-w-0 lg:col-span-3">
          <div className="md-container mdui-shape-pill-sm p-4 lg:sticky lg:top-24">
            <div className="px-3 pb-2 font-mono text-[12px] font-bold tracking-wider uppercase md-text-variant">
              Developer Guide
            </div>
            <nav className="space-y-1 text-[15px]">
              <a
                href="#doc-overview"
                className="md-btn-text flex items-center gap-2.5 rounded-full px-3.5 py-2 font-semibold"
              >
                <Icon name="key-round" className="h-4 w-4" />
                快速开始与认证
              </a>
              <a
                href="#doc-try"
                className="md-btn-text flex items-center gap-2.5 rounded-full px-3.5 py-2 font-semibold"
              >
                <Icon name="play-circle" className="h-4 w-4" />
                在线试用
              </a>
              <a
                href="#doc-endpoints"
                className="md-btn-text flex items-center gap-2.5 rounded-full px-3.5 py-2 font-semibold"
              >
                <Icon name="folder-code" className="h-4 w-4" />
                端点列表
              </a>
              <a
                href="#doc-pagination"
                className="md-btn-text flex items-center gap-2.5 rounded-full px-3.5 py-2 font-semibold"
              >
                <Icon name="layers" className="h-4 w-4" />
                分页与并发
              </a>
              <a
                href="#doc-errors"
                className="md-btn-text flex items-center gap-2.5 rounded-full px-3.5 py-2 font-semibold"
              >
                <Icon name="alert-circle" className="h-4 w-4" />
                统一错误字典
              </a>
              <a
                href="#doc-openapi"
                className="md-btn-text flex items-center gap-2.5 rounded-full px-3.5 py-2 font-semibold"
              >
                <Icon name="book-open-text" className="h-4 w-4" />
                OpenAPI 规范
              </a>
            </nav>
          </div>
        </aside>

        <div className="min-w-0 space-y-6 lg:col-span-9">
          <section
            id="doc-overview"
            className="mdui-block-violet mdui-shape-a min-w-0 scroll-mt-24 p-7 sm:p-9"
          >
            <div className="flex flex-wrap items-center gap-2">
              <span className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold">
                REST API v1
              </span>
              <span className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold">
                OpenAPI 3.1
              </span>
              <span className="mdui-pill-chip rounded-full px-3 py-1 font-mono text-[12px] font-bold">
                统一错误信封
              </span>
            </div>
            <h1 className="mt-4 text-[30px] font-bold leading-tight tracking-tight sm:text-[38px]">
              MeowPan API 文档
            </h1>
            <p className="mt-2.5 max-w-2xl text-[15px] leading-relaxed opacity-85">
              同源 REST API，覆盖启动配置、认证、文件与分片上传、外链分享、回收站、OAuth、Google
              Drive 已授权文件、任务与管理接口。
            </p>
            <div className="mt-5 grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="mdui-pill-chip min-w-0 rounded-[16px] p-4">
                <div className="font-mono text-[12px] font-bold opacity-75">BASE URL</div>
                <div className="mt-1 flex items-center justify-between gap-2">
                  <span className="min-w-0 truncate font-mono text-[15px] font-bold">
                    {baseUrl}
                  </span>
                  <button
                    type="button"
                    className="shrink-0 text-[12px] font-semibold hover:underline"
                    onClick={() => copyText(baseUrl, '已复制 Base URL')}
                  >
                    复制
                  </button>
                </div>
              </div>
              <div className="mdui-pill-chip min-w-0 rounded-[16px] p-4">
                <div className="font-mono text-[12px] font-bold opacity-75">AUTHENTICATION</div>
                <div className="mt-1 font-mono text-[15px] font-bold">HttpOnly 会话 Cookie</div>
                <div className="mt-1 text-[12px] opacity-80">写请求附带 X-CSRF-Token</div>
              </div>
            </div>
          </section>

          <section
            id="doc-try"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border md-border-subtle p-6 sm:p-7"
          >
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="min-w-0">
                <h2 className="text-[20px] font-bold md-text">在线试用</h2>
                <p className="mt-1 text-[15px] md-text-variant">
                  只读调用 GET /api/v1/bootstrap 并显示当前响应。
                </p>
              </div>
              <button
                type="button"
                id="api-try-bootstrap-btn"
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
                  {testState.status === 'loading' ? '请求中...' : '试用 GET /api/v1/bootstrap'}
                </span>
              </button>
            </div>
            {testState.status === 'success' ? (
              <div className="mt-4 min-w-0">
                <div className="mp-status-success inline-flex rounded-full px-3 py-1 font-mono text-[12px] font-semibold">
                  {testState.title}
                </div>
                <pre className="md-container mt-3 max-w-full overflow-x-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed md-text">
                  {testState.body}
                </pre>
              </div>
            ) : null}
            {testState.status === 'error' ? (
              <div
                role="alert"
                className="mp-status-error mt-4 flex flex-col gap-1 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
              >
                <span className="font-mono">{testState.title}</span>
                <span className="break-words">{testState.error}</span>
              </div>
            ) : null}
          </section>

          <section
            id="doc-endpoints"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border md-border-subtle p-6 sm:p-7"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-[20px] font-bold md-text">端点列表</h2>
              <span className="md-container rounded-full px-3 py-1 font-mono text-[12px] font-semibold md-text">
                {endpoints.length} 个操作
              </span>
            </div>
            {yamlState.status === 'loading' ? (
              <div
                className="mt-4 flex items-center gap-2 text-[15px] md-text-variant"
                aria-busy="true"
              >
                <span
                  className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                  aria-hidden="true"
                />
                正在读取 /api/v1/openapi.yaml...
              </div>
            ) : yamlState.status === 'error' ? (
              <div
                role="alert"
                className="mp-status-error mt-4 flex flex-col items-start gap-3 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
              >
                <div className="flex items-start gap-2">
                  <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
                  <span className="break-words">{yamlState.error}</span>
                </div>
                <button
                  type="button"
                  className="md-btn-tonal md-ripple h-9 rounded-[10px] px-3 text-[12px] font-semibold"
                  onClick={retryYaml}
                >
                  重新加载
                </button>
              </div>
            ) : endpoints.length === 0 ? (
              <p className="mt-4 text-[15px] md-text-variant">未能从 openapi.yaml 解析端点列表。</p>
            ) : (
              <div className="mt-4 space-y-5">
                {endpointGroups.map((group) => (
                  <div key={group.tag} className="min-w-0">
                    <h3 className="text-[15px] font-semibold md-text">{group.tag}</h3>
                    <ul className="mt-2 space-y-2">
                      {group.rows.map((row) => (
                        <li
                          key={`${row.method} ${row.path}`}
                          className="md-container flex min-w-0 flex-col gap-2 rounded-[14px] p-3 sm:flex-row sm:items-start sm:justify-between"
                        >
                          <div className="flex min-w-0 flex-wrap items-center gap-2">
                            <span
                              className={`${
                                METHOD_CLASS[row.method] ?? 'md-container'
                              } shrink-0 rounded-full px-2.5 py-0.5 font-mono text-[12px] font-bold`}
                            >
                              {row.method}
                            </span>
                            <code className="min-w-0 break-all font-mono text-[15px] font-semibold md-text">
                              /api/v1{row.path}
                            </code>
                          </div>
                          {row.summary ? (
                            <p className="min-w-0 text-[12px] leading-relaxed md-text-variant sm:max-w-[50%] sm:text-right">
                              {row.summary}
                            </p>
                          ) : null}
                        </li>
                      ))}
                    </ul>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section
            id="doc-pagination"
            className="mdui-block-quaternary mdui-shape-b min-w-0 scroll-mt-24 p-6 sm:p-7"
          >
            <h2 className="text-[20px] font-bold">分页、并发与幂等</h2>
            <div className="mt-4 grid grid-cols-1 gap-4 md:grid-cols-3">
              <div className="mdui-pill-chip min-w-0 rounded-[16px] p-4">
                <div className="font-mono text-[12px] font-bold opacity-75">游标分页</div>
                <p className="mt-1 text-[15px] leading-relaxed">
                  默认 50，上限 100；读取 page.next_cursor 与
                  page.has_more。游标签名绑定用户、范围、排序与过滤；过期返回
                  CURSOR_EXPIRED，清空游标后重载。total 仅在准确可得时返回。
                </p>
              </div>
              <div className="mdui-pill-chip min-w-0 rounded-[16px] p-4">
                <div className="font-mono text-[12px] font-bold opacity-75">If-Match</div>
                <p className="mt-1 text-[15px] leading-relaxed">
                  修改请求携带 If-Match 与当前 ETag；版本冲突返回 412
                  VERSION_CONFLICT，刷新版本后重试，禁止静默覆盖。
                </p>
              </div>
              <div className="mdui-pill-chip min-w-0 rounded-[16px] p-4">
                <div className="font-mono text-[12px] font-bold opacity-75">Idempotency-Key</div>
                <p className="mt-1 text-[15px] leading-relaxed">
                  关键创建请求携带 Idempotency-Key；同键异参返回 409
                  IDEMPOTENCY_CONFLICT，建议去重窗口 24 小时。
                </p>
              </div>
            </div>
            <div className="mt-4 space-y-3">
              <pre className="mdui-pill-chip max-w-full overflow-x-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed">
                {`GET /api/v1/files?limit=50&cursor=<next_cursor>
If-Match: "<etag>"
Idempotency-Key: <client_generated_key>`}
              </pre>
              <pre className="mdui-pill-chip max-w-full overflow-x-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed">
                {`curl -i -b cookies.txt \\
  -H 'X-CSRF-Token: <csrf_token>' \\
  -H 'If-Match: "<etag>"' \\
  -H 'Content-Type: application/json' \\
  -X PATCH /api/v1/files/<id> \\
  -d '{"display_name":"新名称"}'`}
              </pre>
            </div>
          </section>

          <section
            id="doc-errors"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border md-border-subtle p-6 sm:p-7"
          >
            <h2 className="text-[20px] font-bold md-text">统一错误字典</h2>
            <p className="mt-2 text-[15px] md-text-variant">
              响应包含顶层 request_id 与 error.code、message、params、field_errors、retryable 和可选
              retry_after_seconds。
            </p>
            <pre className="md-container mt-4 max-w-full overflow-x-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed md-text">
              {`{
  "request_id": "req_...",
  "error": {
    "code": "RATE_LIMITED",
    "message": "请求过于频繁",
    "params": {},
    "field_errors": {},
    "retryable": true,
    "retry_after_seconds": 30
  }
}`}
            </pre>
            <div className="mt-4 max-w-full overflow-x-auto">
              <table className="w-full min-w-[560px] border-collapse text-left text-[15px]">
                <thead>
                  <tr className="mp-hairline-b text-[12px] md-text-variant">
                    <th className="px-3 py-2 font-semibold">HTTP</th>
                    <th className="px-3 py-2 font-semibold">业务码</th>
                    <th className="px-3 py-2 font-semibold">展示与恢复</th>
                  </tr>
                </thead>
                <tbody>
                  {ERROR_DICTIONARY.map((item) => (
                    <tr key={item.code} className="mp-hairline-b align-top">
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[12px] md-text-variant">
                        {item.status}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[12px] font-semibold md-text">
                        {item.code}
                      </td>
                      <td className="px-3 py-2.5 md-text-variant">{item.handling}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>

          <section
            id="doc-openapi"
            className="md-sheet mdui-shape-pill-sm min-w-0 scroll-mt-24 border md-border-subtle p-6 sm:p-7"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-[20px] font-bold md-text">OpenAPI 规范</h2>
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  className="md-btn-tonal md-ripple rounded-full px-4 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
                  onClick={() => setShowRawYaml((value) => !value)}
                  disabled={yamlState.status !== 'ready'}
                >
                  {showRawYaml ? '收起原始 YAML' : '查看原始 YAML'}
                </button>
                <button
                  type="button"
                  className="md-btn-text rounded-full px-3 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
                  disabled={yamlState.status !== 'ready'}
                  onClick={() => copyText(yamlState.text, '已复制 openapi.yaml')}
                >
                  复制 YAML
                </button>
              </div>
            </div>
            <p className="mt-2 text-[15px] md-text-variant">
              来源：/api/v1/openapi.yaml
              {yamlState.status === 'ready' ? `，已加载 ${yamlLineCount} 行` : ''}
            </p>
            {yamlState.status === 'loading' ? (
              <div
                className="mt-4 flex items-center gap-2 text-[15px] md-text-variant"
                aria-busy="true"
              >
                <span
                  className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                  aria-hidden="true"
                />
                正在加载 OpenAPI 规范...
              </div>
            ) : yamlState.status === 'error' ? (
              <div
                role="alert"
                className="mp-status-error mt-4 flex flex-col items-start gap-3 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
              >
                <div className="flex items-start gap-2">
                  <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
                  <span className="break-words">{yamlState.error}</span>
                </div>
                <button
                  type="button"
                  className="md-btn-tonal md-ripple h-9 rounded-[10px] px-3 text-[12px] font-semibold"
                  onClick={retryYaml}
                >
                  重新加载
                </button>
              </div>
            ) : showRawYaml ? (
              <pre className="md-container mt-4 max-h-[420px] max-w-full overflow-x-auto overflow-y-auto rounded-[16px] p-4 font-mono text-[12px] leading-relaxed md-text">
                {yamlState.text}
              </pre>
            ) : null}
          </section>
        </div>
      </main>

      <footer className="mx-auto w-full max-w-7xl px-4 pb-8 sm:px-6 lg:px-8">
        <div className="md-container flex flex-col items-start justify-between gap-4 rounded-[28px] px-7 py-6 sm:flex-row sm:items-center">
          <div className="text-[15px] font-semibold md-text">MeowPan API 文档</div>
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              className="md-btn-text rounded-full px-4 py-2 text-[12px] font-semibold"
              onClick={() => openOverlay('home')}
            >
              返回首页
            </button>
            {state.features.download_enabled ? (
              <button
                type="button"
                className="md-btn-tonal rounded-full px-4 py-2 text-[12px] font-semibold"
                onClick={() => openOverlay('download')}
              >
                客户端下载
              </button>
            ) : null}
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
