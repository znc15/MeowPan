import type { Locale } from '../lib/i18n';
import { isNonChineseLocale } from '../lib/appearance';

export interface ApiDocsScope {
  name: string;
  badge: string;
  body: string;
  routes: string[];
}

export interface ApiDocsErrorRow {
  status: string;
  code: string;
  handling: string;
}

export interface ApiDocsExample {
  id: string;
  title: string;
  description: string;
  code: string;
}

export interface ApiDocsSection {
  id: string;
  icon: string;
  label: string;
}

export interface ApiDocsCopy {
  header: {
    backHome: string;
    badge: string;
    home: string;
    download: string;
    docs: string;
    enterFull: string;
    enterShort: string;
  };
  sections: ApiDocsSection[];
  hero: {
    badges: string[];
    title: string;
    description: string;
    baseUrl: string;
    auth: string;
    authValue: string;
    authNote: string;
    contractLink: string;
  };
  common: {
    copy: string;
    copied: string;
    copyFailed: string;
  };
  auth: {
    title: string;
    intro: string;
    sessionTitle: string;
    sessionBody: string;
    tokenTitle: string;
    tokenBody: string;
    scopeTitle: string;
    scopeIntro: string;
    scopes: ApiDocsScope[];
    tokenNote: string;
  };
  tryIt: {
    title: string;
    description: string;
    button: string;
    loading: string;
    errorTitle: string;
  };
  endpoints: {
    title: string;
    loading: string;
    retry: string;
    parseEmpty: string;
    searchLabel: string;
    searchPlaceholder: string;
    clearSearch: string;
    filterLabel: string;
    allTags: string;
    countTotal: (total: number) => string;
    countShown: (shown: number, total: number) => string;
    emptyTitle: string;
    emptyBody: string;
    reset: string;
    copyPath: string;
    pathCopied: string;
  };
  pagination: {
    title: string;
    cards: Array<{ title: string; body: string }>;
    snippet: string;
  };
  examples: {
    title: string;
    description: string;
    copied: string;
    items: (baseUrl: string) => ApiDocsExample[];
  };
  errors: {
    title: string;
    description: string;
    columns: [string, string, string];
    rows: ApiDocsErrorRow[];
    sample: string;
  };
  openapi: {
    title: string;
    source: string;
    sourceLink: string;
    loadedLines: (lines: number) => string;
    loading: string;
    retry: string;
    showRaw: string;
    hideRaw: string;
    copyYaml: string;
    copiedYaml: string;
    openFile: string;
  };
  footer: {
    title: string;
    home: string;
    download: string;
    enter: string;
  };
  toasts: {
    baseUrlCopied: string;
    pathCopied: string;
    yamlCopied: string;
    exampleCopied: string;
  };
}

export const TAG_LABELS: Record<
  string,
  Partial<Record<Locale, string>> & { 'zh-CN': string; 'en-US': string }
> = {
  Bootstrap: {
    'zh-CN': '启动配置',
    'zh-TW': '啟動設定',
    'en-US': 'Bootstrap',
    'ja-JP': '起動設定',
    'fr-FR': 'Démarrage',
  },
  Auth: {
    'zh-CN': '认证与账号',
    'zh-TW': '驗證與帳號',
    'en-US': 'Auth and accounts',
    'ja-JP': '認証とアカウント',
    'fr-FR': 'Authentification et comptes',
  },
  Files: {
    'zh-CN': '文件与目录',
    'zh-TW': '檔案與資料夾',
    'en-US': 'Files and folders',
    'ja-JP': 'ファイルとフォルダ',
    'fr-FR': 'Fichiers et dossiers',
  },
  Uploads: {
    'zh-CN': '上传',
    'zh-TW': '上傳',
    'en-US': 'Uploads',
    'ja-JP': 'アップロード',
    'fr-FR': 'Téléversements',
  },
  Shares: {
    'zh-CN': '分享与外链',
    'zh-TW': '分享與連結',
    'en-US': 'Shares and links',
    'ja-JP': '共有とリンク',
    'fr-FR': 'Partages et liens',
  },
  Trash: {
    'zh-CN': '回收站',
    'zh-TW': '資源回收筒',
    'en-US': 'Trash',
    'ja-JP': 'ゴミ箱',
    'fr-FR': 'Corbeille',
  },
  OAuth: {
    'zh-CN': 'OAuth 授权',
    'zh-TW': 'OAuth 授權',
    'en-US': 'OAuth',
    'ja-JP': 'OAuth 認証',
    'fr-FR': 'OAuth',
  },
  GoogleDrive: {
    'zh-CN': '外部云盘连接',
    'zh-TW': '外部雲端連線',
    'en-US': 'External drives',
    'ja-JP': '外部ドライブ連携',
    'fr-FR': 'Stockages externes',
  },
  Jobs: {
    'zh-CN': '异步任务',
    'zh-TW': '背景工作',
    'en-US': 'Jobs',
    'ja-JP': 'バックグラウンドジョブ',
    'fr-FR': 'Tâches',
  },
  Billing: {
    'zh-CN': '计费与钱包',
    'zh-TW': '計費與錢包',
    'en-US': 'Billing',
    'ja-JP': '課金とウォレット',
    'fr-FR': 'Facturation',
  },
  WebDAV: {
    'zh-CN': 'WebDAV',
    'zh-TW': 'WebDAV',
    'en-US': 'WebDAV',
    'ja-JP': 'WebDAV',
    'fr-FR': 'WebDAV',
  },
  Admin: {
    'zh-CN': '管理员',
    'zh-TW': '管理員',
    'en-US': 'Admin',
    'ja-JP': '管理者',
    'fr-FR': 'Administration',
  },
};

export function tagLabel(tag: string, locale: Locale): string {
  const entry = TAG_LABELS[tag];
  if (!entry) return tag;
  return entry[locale] ?? (locale === 'zh-TW' ? entry['zh-CN'] : entry['en-US']);
}

function buildExamples(locale: Locale, baseUrl: string): ApiDocsExample[] {
  const authCode = `curl -sS "${baseUrl}/auth/me" \\
  -H "Authorization: Bearer <personal_token>"`;
  const listCode = `curl -sS "${baseUrl}/files?parent_id=<folder_id>&limit=50" \\
  -H "Authorization: Bearer <personal_token>"

curl -sS "${baseUrl}/files?parent_id=<folder_id>&limit=50&cursor=<next_cursor>" \\
  -H "Authorization: Bearer <personal_token>"`;
  const tokenCode = `curl -sS -X POST "${baseUrl}/auth/tokens" \\
  -b cookie_jar.txt \\
  -H "X-CSRF-Token: <csrf_token>" \\
  -H "Content-Type: application/json" \\
  -d '{"name":"Folder reader","scope":"folder_read","folder_id":"<folder_id>"}'`;
  const readCode = `curl -L "${baseUrl}/files/<file_id>/download" \\
  -H "Authorization: Bearer <personal_token>" \\
  -o <output_file>

curl -I "${baseUrl}/files/<file_id>/preview" \\
  -H "Authorization: Bearer <personal_token>"`;
  const writeCode = `curl -sS -X PATCH "${baseUrl}/files/<file_id>" \\
  -b cookie_jar.txt \\
  -H "X-CSRF-Token: <csrf_token>" \\
  -H 'If-Match: "<etag>"' \\
  -H "Content-Type: application/json" \\
  -d '{"display_name":"<new_name>"}'`;
  if (isNonChineseLocale(locale)) {
    return [
      {
        id: 'bearer',
        title: 'Call with a personal token',
        description: 'Replace the placeholder with the full token returned once at creation.',
        code: authCode,
      },
      {
        id: 'list',
        title: 'List a folder with cursor pagination',
        description:
          'folder_list and folder_read tokens can list the granted folder and its subfolders. Pass page.next_cursor as cursor for the next page.',
        code: listCode,
      },
      {
        id: 'create-token',
        title: 'Create a folder-scoped token',
        description:
          'Use a signed-in session and X-CSRF-Token. folder_id must be one of your non-root folders. folder_list only lists that folder and its subfolders; folder_read also allows downloading and previewing files inside.',
        code: tokenCode,
      },
      {
        id: 'folder-read',
        title: 'Download or preview files in the granted folder',
        description:
          'A folder_read token can read files inside the granted folder subtree with GET or HEAD. A folder_list token receives 403 for these endpoints.',
        code: readCode,
      },
      {
        id: 'session-write',
        title: 'Session write with optimistic locking',
        description:
          'Replace the file ID, current version ETag, new name, and CSRF token. A stale version returns 412 VERSION_CONFLICT.',
        code: writeCode,
      },
    ];
  }
  return [
    {
      id: 'bearer',
      title: '使用个人令牌调用',
      description: '把占位符替换为创建令牌时仅返回一次的完整值和站点地址。',
      code: authCode,
    },
    {
      id: 'list',
      title: '分页列出授权目录',
      description:
        'folder_list 与 folder_read 令牌可以列出授权文件夹及其子目录。下一页把 page.next_cursor 填入 cursor。',
      code: listCode,
    },
    {
      id: 'create-token',
      title: '创建文件夹范围令牌',
      description:
        '使用已登录会话和 X-CSRF-Token。folder_id 必须是本人的非根目录文件夹。folder_list 仅允许列出该目录及其子目录，folder_read 另允许下载和预览其中的文件。',
      code: tokenCode,
    },
    {
      id: 'folder-read',
      title: '下载或预览授权目录内的文件',
      description:
        'folder_read 令牌可通过 GET 或 HEAD 读取授权目录子树内的文件。folder_list 令牌调用这些接口返回 403。',
      code: readCode,
    },
    {
      id: 'session-write',
      title: '会话写入与乐观锁',
      description:
        '替换文件 ID、当前版本 ETag、新名称和 CSRF 令牌。版本过期返回 412 VERSION_CONFLICT。',
      code: writeCode,
    },
  ];
}

const PAGINATION_SNIPPET = `GET /api/v1/files?parent_id=<folder_id>&limit=50&cursor=<next_cursor>
Authorization: Bearer <personal_token>`;

const ZH: ApiDocsCopy = {
  header: {
    backHome: '返回首页',
    badge: 'API Docs',
    home: '产品首页',
    download: '下载客户端',
    docs: '开发文档',
    enterFull: '进入工作台',
    enterShort: '进入',
  },
  sections: [
    { id: 'doc-overview', icon: 'book-open-text', label: '概览' },
    { id: 'doc-auth', icon: 'key-round', label: '认证与令牌' },
    { id: 'doc-try', icon: 'play-circle', label: '在线试用' },
    { id: 'doc-endpoints', icon: 'list', label: '端点列表' },
    { id: 'doc-pagination', icon: 'layers', label: '分页与幂等' },
    { id: 'doc-examples', icon: 'terminal', label: '复用示例' },
    { id: 'doc-errors', icon: 'alert-circle', label: '错误字典' },
    { id: 'doc-openapi', icon: 'file-code-2', label: 'OpenAPI 规范' },
  ],
  hero: {
    badges: ['REST API v1', 'OpenAPI 3.1', '统一错误信封'],
    title: 'MeowPan API 文档',
    description:
      '同源 REST API，覆盖启动配置、登录认证、文件与分片上传、外链分享、回收站、任务与管理接口。字段与枚举以 OpenAPI 3.1 契约和在线试用为准。',
    baseUrl: 'BASE URL',
    auth: '认证方式',
    authValue: '会话 Cookie 或个人令牌',
    authNote: '会话写请求附带 X-CSRF-Token',
    contractLink: '查看 OpenAPI 契约',
  },
  common: {
    copy: '复制',
    copied: '已复制',
    copyFailed: '复制失败，请手动复制',
  },
  auth: {
    title: '快速开始与认证',
    intro:
      '成功响应为 {data, request_id}，错误响应为 {request_id, error}。字节大小为十进制字符串，时间为 RFC 3339 UTC；全部同源接口使用 /api/v1 前缀。',
    sessionTitle: '登录会话',
    sessionBody:
      '登录后使用 HttpOnly 会话 Cookie。POST、PUT、PATCH、DELETE 请求需携带 X-CSRF-Token，可从 GET /api/v1/bootstrap 或 GET /api/v1/auth/me 获取。',
    tokenTitle: '个人 API 令牌',
    tokenBody:
      '请求头使用 Authorization: Bearer <personal_token>，无需 Cookie。令牌在个人设置或通过 POST /api/v1/auth/tokens 创建，完整值仅在创建响应返回一次。',
    scopeTitle: '个人令牌范围',
    scopeIntro:
      'folder_list 与 folder_read 创建时必须传入本人的非根目录 folder_id；read 与 write 保留既有范围且不传 folder_id。',
    scopes: [
      {
        name: 'read',
        badge: '只读',
        body: '既有只读范围：仅允许 GET/HEAD 请求，仍受账号角色与资源权限限制。',
        routes: [],
      },
      {
        name: 'write',
        badge: '读写',
        body: '既有读写范围：可调用写接口，仍受账号角色、资源权限和仅限会话操作的接口限制。',
        routes: [],
      },
      {
        name: 'folder_list',
        badge: '目录列表',
        body: '仅允许分页列出授权目录及其子目录的直接子项，scope 省略或为 folder。parent_id 为 root、其他目录，或调用下载、预览及其他接口均返回 403。',
        routes: [
          'GET /api/v1/files?parent_id=<folder_or_subfolder_id>&limit=50&cursor=<next_cursor>',
        ],
      },
      {
        name: 'folder_read',
        badge: '目录读取',
        body: '包含 folder_list 的列表范围；另允许授权目录及其子目录内文件的下载与预览请求，GET 与 HEAD 均可。其余请求均返回 403。',
        routes: [
          'GET /api/v1/files?parent_id=<folder_or_subfolder_id>',
          'GET|HEAD /api/v1/files/{id}/download',
          'GET|HEAD /api/v1/files/{id}/preview',
        ],
      },
    ],
    tokenNote:
      'folder_id 必须是当前用户拥有且未删除的非根目录文件夹。创建令牌需要已登录会话与 X-CSRF-Token。',
  },
  tryIt: {
    title: '在线试用',
    description: '只读调用 GET /api/v1/bootstrap 并显示当前响应，CSRF 令牌已隐藏。',
    button: '试用 GET /api/v1/bootstrap',
    loading: '请求中...',
    errorTitle: '请求失败',
  },
  endpoints: {
    title: '端点列表',
    loading: '正在读取 /api/v1/openapi.yaml...',
    retry: '重新加载',
    parseEmpty: '未能从 openapi.yaml 解析端点列表。',
    searchLabel: '搜索端点',
    searchPlaceholder: '搜索方法、路径、摘要、标签或 operationId',
    clearSearch: '清除搜索',
    filterLabel: '按标签筛选',
    allTags: '全部',
    countTotal: (total) => `${total} 个操作`,
    countShown: (shown, total) => `显示 ${shown} / ${total} 个操作`,
    emptyTitle: '没有匹配的端点',
    emptyBody: '调整关键词或清除筛选后重试。',
    reset: '清除筛选',
    copyPath: '复制路径',
    pathCopied: '已复制路径',
  },
  pagination: {
    title: '分页、并发与幂等',
    cards: [
      {
        title: '游标分页',
        body: '适用于 GET /api/v1/files 等游标列表：默认 limit=50，上限 100。读取 page.next_cursor 与 page.has_more 翻页；游标签名绑定用户、筛选与排序，30 分钟内有效。过期或条件变更返回 400 CURSOR_EXPIRED，清空 cursor 后重新加载。',
      },
      {
        title: '页码分页',
        body: '管理端、回收站和分享等列表使用 page 与 limit，从第 1 页开始；响应读取 items、total、page、limit、total_pages，越界页码回退到末页。',
      },
      {
        title: 'If-Match',
        body: '修改请求携带 If-Match 与当前 ETag 或版本号；版本冲突返回 412 VERSION_CONFLICT，刷新版本后重试，避免静默覆盖。',
      },
      {
        title: 'Idempotency-Key',
        body: '关键创建请求携带 Idempotency-Key；同键同内容复用原响应，同键不同请求内容返回 409 IDEMPOTENCY_CONFLICT，去重窗口 24 小时。',
      },
    ],
    snippet: PAGINATION_SNIPPET,
  },
  examples: {
    title: '可直接复用的示例',
    description: '示例使用当前站点地址和尖括号占位符，不包含真实凭据。替换占位符后即可调用。',
    copied: '已复制',
    items: (baseUrl) => buildExamples('zh-CN', baseUrl),
  },
  errors: {
    title: '统一错误字典',
    description:
      '错误响应包含顶层 request_id 与 error.code、message、params、field_errors、retryable，以及可选的 retry_after_seconds。',
    columns: ['HTTP', '业务码', '展示与恢复'],
    rows: [
      { status: '400', code: 'INVALID_ARGUMENT', handling: '按 field_errors 在原位修正字段' },
      { status: '401', code: 'MFA_REQUIRED', handling: '提示输入两步验证动态码后重试' },
      { status: '401', code: 'SESSION_EXPIRED', handling: '保留返回路径并重新登录' },
      { status: '403', code: 'PERMISSION_DENIED', handling: '提示无权访问，不披露受限资源' },
      { status: '404', code: 'RESOURCE_NOT_FOUND', handling: '无权与不存在统一提示无法访问' },
      { status: '409', code: 'NAME_CONFLICT', handling: '改名或选择其他位置，禁止静默覆盖' },
      { status: '409', code: 'QUOTA_EXCEEDED', handling: '释放空间或调整配额后重试' },
      { status: '412', code: 'VERSION_CONFLICT', handling: '刷新版本后使用新 If-Match 重试' },
      { status: '409', code: 'DRIVE_REAUTH_REQUIRED', handling: '请管理员在存储管理中重新授权' },
      { status: '429', code: 'RATE_LIMITED', handling: '按 retry_after_seconds 等待后重试' },
      { status: '502/503', code: 'PROVIDER_ERROR', handling: '显示安全摘要与追踪号，可重试' },
      { status: '503', code: 'STORAGE_UNAVAILABLE', handling: '检查存储配置或稍后重试' },
      { status: '400', code: 'CURSOR_EXPIRED', handling: '清空游标后重新加载列表' },
      {
        status: '409',
        code: 'IDEMPOTENCY_CONFLICT',
        handling: '同一 Idempotency-Key 携带了不同请求内容',
      },
      { status: '5xx', code: 'INTERNAL_ERROR', handling: '显示安全摘要与追踪号' },
    ],
    sample: `{
  "request_id": "<request_id>",
  "error": {
    "code": "RATE_LIMITED",
    "message": "请求过于频繁",
    "params": {},
    "field_errors": {},
    "retryable": true,
    "retry_after_seconds": 30
  }
}`,
  },
  openapi: {
    title: 'OpenAPI 规范',
    source: '来源：',
    sourceLink: '/api/v1/openapi.yaml',
    loadedLines: (lines) => `，已加载 ${lines} 行`,
    loading: '正在加载 OpenAPI 规范...',
    retry: '重新加载',
    showRaw: '查看原始 YAML',
    hideRaw: '收起原始 YAML',
    copyYaml: '复制 YAML',
    copiedYaml: '已复制 YAML',
    openFile: '打开原文件',
  },
  footer: {
    title: 'MeowPan API 文档',
    home: '返回首页',
    download: '客户端下载',
    enter: '进入工作台',
  },
  toasts: {
    baseUrlCopied: '已复制 Base URL',
    pathCopied: '已复制路径',
    yamlCopied: '已复制 openapi.yaml',
    exampleCopied: '已复制示例',
  },
};

const EN: ApiDocsCopy = {
  header: {
    backHome: 'Back to home',
    badge: 'API Docs',
    home: 'Home',
    download: 'Download client',
    docs: 'Developer docs',
    enterFull: 'Open workspace',
    enterShort: 'Open',
  },
  sections: [
    { id: 'doc-overview', icon: 'book-open-text', label: 'Overview' },
    { id: 'doc-auth', icon: 'key-round', label: 'Auth and tokens' },
    { id: 'doc-try', icon: 'play-circle', label: 'Try it' },
    { id: 'doc-endpoints', icon: 'list', label: 'Endpoints' },
    { id: 'doc-pagination', icon: 'layers', label: 'Paging and idempotency' },
    { id: 'doc-examples', icon: 'terminal', label: 'Examples' },
    { id: 'doc-errors', icon: 'alert-circle', label: 'Error dictionary' },
    { id: 'doc-openapi', icon: 'file-code-2', label: 'OpenAPI schema' },
  ],
  hero: {
    badges: ['REST API v1', 'OpenAPI 3.1', 'Unified error envelope'],
    title: 'MeowPan API Reference',
    description:
      'Same-origin REST API for bootstrap, sign-in and authentication, files and multipart uploads, share links, trash, jobs, and administration. Fields and enums follow the OpenAPI 3.1 contract and live try-it tool.',
    baseUrl: 'BASE URL',
    auth: 'AUTHENTICATION',
    authValue: 'Session cookie or personal token',
    authNote: 'Session writes include X-CSRF-Token',
    contractLink: 'View OpenAPI contract',
  },
  common: {
    copy: 'Copy',
    copied: 'Copied',
    copyFailed: 'Copy failed. Copy manually.',
  },
  auth: {
    title: 'Quick start and authentication',
    intro:
      'Successful responses return {data, request_id}; errors return {request_id, error}. Byte sizes are decimal strings and timestamps are RFC 3339 UTC. All same-origin endpoints use the /api/v1 prefix.',
    sessionTitle: 'Signed-in session',
    sessionBody:
      'After signing in, requests use an HttpOnly session cookie. POST, PUT, PATCH, and DELETE require X-CSRF-Token from GET /api/v1/bootstrap or GET /api/v1/auth/me.',
    tokenTitle: 'Personal API token',
    tokenBody:
      'Send Authorization: Bearer <personal_token>; no cookie is required. Create tokens in Personal settings or with POST /api/v1/auth/tokens. The full value is returned only once in the creation response.',
    scopeTitle: 'Personal token scopes',
    scopeIntro:
      'folder_list and folder_read require folder_id set to one of your own non-root folders at creation. read and write keep their existing scopes and must not include folder_id.',
    scopes: [
      {
        name: 'read',
        badge: 'Read only',
        body: 'Existing read-only scope: allows GET and HEAD requests only, still limited by account role and resource permissions.',
        routes: [],
      },
      {
        name: 'write',
        badge: 'Read and write',
        body: 'Existing read and write scope: allows write endpoints, still limited by account role, resource permissions, and session-only endpoints.',
        routes: [],
      },
      {
        name: 'folder_list',
        badge: 'Folder listing',
        body: 'Allows only paginated listing of direct children in the granted folder and its subfolders, with scope omitted or set to folder. parent_id=root, other folders, download, preview, and every other endpoint return 403.',
        routes: [
          'GET /api/v1/files?parent_id=<folder_or_subfolder_id>&limit=50&cursor=<next_cursor>',
        ],
      },
      {
        name: 'folder_read',
        badge: 'Folder reading',
        body: 'Includes the folder_list listing scope. Also allows download and preview with GET or HEAD for files inside the granted folder and its subfolders. All other requests return 403.',
        routes: [
          'GET /api/v1/files?parent_id=<folder_or_subfolder_id>',
          'GET|HEAD /api/v1/files/{id}/download',
          'GET|HEAD /api/v1/files/{id}/preview',
        ],
      },
    ],
    tokenNote:
      'folder_id must be a non-root, undeleted folder owned by the current user. Creating a token requires a signed-in session and X-CSRF-Token.',
  },
  tryIt: {
    title: 'Try it live',
    description:
      'Calls GET /api/v1/bootstrap with read-only access and shows the current response. The CSRF token is hidden.',
    button: 'Try GET /api/v1/bootstrap',
    loading: 'Requesting...',
    errorTitle: 'Request failed',
  },
  endpoints: {
    title: 'Endpoints',
    loading: 'Loading /api/v1/openapi.yaml...',
    retry: 'Reload',
    parseEmpty: 'Could not parse endpoints from openapi.yaml.',
    searchLabel: 'Search endpoints',
    searchPlaceholder: 'Search method, path, summary, tag, or operationId',
    clearSearch: 'Clear search',
    filterLabel: 'Filter by tag',
    allTags: 'All',
    countTotal: (total) => `${total} operations`,
    countShown: (shown, total) => `Showing ${shown} of ${total} operations`,
    emptyTitle: 'No matching endpoints',
    emptyBody: 'Try another keyword or clear the filters.',
    reset: 'Clear filters',
    copyPath: 'Copy path',
    pathCopied: 'Path copied',
  },
  pagination: {
    title: 'Pagination, concurrency, and idempotency',
    cards: [
      {
        title: 'Cursor pagination',
        body: 'Cursor lists such as GET /api/v1/files default to limit=50 with a maximum of 100. Read page.next_cursor and page.has_more to page; the cursor is signed and bound to user, filters, and sort, and stays valid for 30 minutes. Expired cursors or changed filters return 400 CURSOR_EXPIRED; clear cursor and reload.',
      },
      {
        title: 'Page numbers',
        body: 'Admin, trash, and share lists use page and limit, starting at page 1. Read items, total, page, limit, and total_pages; an out-of-range page returns the last page.',
      },
      {
        title: 'If-Match',
        body: 'Mutating requests send If-Match with the current ETag or version. A conflict returns 412 VERSION_CONFLICT; refresh the version and retry instead of overwriting silently.',
      },
      {
        title: 'Idempotency-Key',
        body: 'Key creation requests send Idempotency-Key. The same key and payload replay the original response; the same key with a different payload returns 409 IDEMPOTENCY_CONFLICT. Deduplication lasts 24 hours.',
      },
    ],
    snippet: PAGINATION_SNIPPET,
  },
  examples: {
    title: 'Copy-ready examples',
    description:
      'Examples use the current site origin and angle-bracket placeholders. They contain no real credentials; replace the placeholders before use.',
    copied: 'Copied',
    items: (baseUrl) => buildExamples('en-US', baseUrl),
  },
  errors: {
    title: 'Unified error dictionary',
    description:
      'Error responses include a top-level request_id plus error.code, message, params, field_errors, retryable, and optional retry_after_seconds.',
    columns: ['HTTP', 'Code', 'Handling'],
    rows: [
      {
        status: '400',
        code: 'INVALID_ARGUMENT',
        handling: 'Fix fields in place using field_errors',
      },
      { status: '401', code: 'MFA_REQUIRED', handling: 'Ask for the two-factor code and retry' },
      {
        status: '401',
        code: 'SESSION_EXPIRED',
        handling: 'Keep the return path and sign in again',
      },
      {
        status: '403',
        code: 'PERMISSION_DENIED',
        handling: 'Show access denied without revealing restricted resources',
      },
      {
        status: '404',
        code: 'RESOURCE_NOT_FOUND',
        handling: 'Use one not-found message for missing and inaccessible items',
      },
      {
        status: '409',
        code: 'NAME_CONFLICT',
        handling: 'Rename or choose another location; never overwrite silently',
      },
      { status: '409', code: 'QUOTA_EXCEEDED', handling: 'Free space or adjust quota, then retry' },
      {
        status: '412',
        code: 'VERSION_CONFLICT',
        handling: 'Refresh the version and retry with the new If-Match',
      },
      {
        status: '409',
        code: 'DRIVE_REAUTH_REQUIRED',
        handling: 'Ask an administrator to reauthorize the drive',
      },
      { status: '429', code: 'RATE_LIMITED', handling: 'Wait retry_after_seconds before retrying' },
      {
        status: '502/503',
        code: 'PROVIDER_ERROR',
        handling: 'Show a safe summary and request ID; retryable',
      },
      {
        status: '503',
        code: 'STORAGE_UNAVAILABLE',
        handling: 'Check storage configuration or retry later',
      },
      { status: '400', code: 'CURSOR_EXPIRED', handling: 'Clear the cursor and reload the list' },
      {
        status: '409',
        code: 'IDEMPOTENCY_CONFLICT',
        handling: 'The same Idempotency-Key was used with a different payload',
      },
      { status: '5xx', code: 'INTERNAL_ERROR', handling: 'Show a safe summary and request ID' },
    ],
    sample: `{
  "request_id": "<request_id>",
  "error": {
    "code": "RATE_LIMITED",
    "message": "Too many requests",
    "params": {},
    "field_errors": {},
    "retryable": true,
    "retry_after_seconds": 30
  }
}`,
  },
  openapi: {
    title: 'OpenAPI schema',
    source: 'Source: ',
    sourceLink: '/api/v1/openapi.yaml',
    loadedLines: (lines) => `, ${lines} lines loaded`,
    loading: 'Loading OpenAPI schema...',
    retry: 'Reload',
    showRaw: 'Show raw YAML',
    hideRaw: 'Hide raw YAML',
    copyYaml: 'Copy YAML',
    copiedYaml: 'YAML copied',
    openFile: 'Open file',
  },
  footer: {
    title: 'MeowPan API Reference',
    home: 'Home',
    download: 'Download client',
    enter: 'Open workspace',
  },
  toasts: {
    baseUrlCopied: 'Base URL copied',
    pathCopied: 'Path copied',
    yamlCopied: 'openapi.yaml copied',
    exampleCopied: 'Example copied',
  },
};

export const API_DOCS_COPY: Record<Locale, ApiDocsCopy> = {
  'zh-CN': ZH,
  'zh-TW': ZH,
  'en-US': EN,
  'ja-JP': EN,
  'fr-FR': EN,
  'de-DE': EN,
  'ko-KR': EN,
  'es-ES': EN,
};
