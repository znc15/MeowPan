/* Unified MeowPan API v1 Client (Section 4.3 Contract) */

const API_BASE = (import.meta.env.VITE_API_BASE_URL ?? '').replace(/\/+$/, '');

export function apiUrl(path: string): string {
  if (!API_BASE || /^https?:\/\//i.test(path)) return path;
  return path.startsWith('/') ? `${API_BASE}${path}` : `${API_BASE}/${path}`;
}

export interface ApiErrorBody {
  code: string;
  message: string;
  params?: Record<string, unknown>;
  field_errors?: Record<string, string>;
  retryable: boolean;
  retry_after_seconds?: number;
}

export class ApiError extends Error {
  status: number;
  code: string;
  params?: Record<string, unknown>;
  fieldErrors?: Record<string, string>;
  retryable: boolean;
  retryAfterSeconds?: number;
  requestId: string;

  constructor(status: number, body: ApiErrorBody, requestId = '') {
    super(body.message || body.code);
    this.name = 'ApiError';
    this.status = status;
    this.code = body.code || 'INTERNAL_ERROR';
    this.params = body.params;
    this.fieldErrors = body.field_errors;
    this.retryable = Boolean(body.retryable);
    this.retryAfterSeconds = body.retry_after_seconds;
    this.requestId = requestId;
  }
}

export function formatApiErrorMessage(err: unknown): string {
  if (!(err instanceof ApiError)) {
    return err instanceof Error ? err.message : '操作失败，请稍后重试';
  }
  switch (err.code) {
    case 'QUOTA_EXCEEDED': {
      const raw = err.params?.required_bytes;
      const bytes = typeof raw === 'string' || typeof raw === 'number' ? Number(raw) : 0;
      if (bytes > 0) {
        const mib = Math.max(1, Math.ceil(bytes / (1024 * 1024)));
        return `空间不足，还需 ${mib} MiB`;
      }
      return err.message || '存储空间不足';
    }
    case 'SESSION_EXPIRED':
      return '登录状态已失效，请重新登录';
    case 'NAME_CONFLICT':
      return err.message || '当前目录已存在同名文件或文件夹';
    case 'VERSION_CONFLICT':
      return '内容已被其他操作更新，请刷新后重试';
    case 'DRIVE_REAUTH_REQUIRED':
      return '云盘授权已失效，请在存储与连接中重新授权';
    case 'RATE_LIMITED':
      return err.retryAfterSeconds
        ? `操作过于频繁，请在 ${err.retryAfterSeconds} 秒后重试`
        : '请求过于频繁，请稍后重试';
    case 'STORAGE_UNAVAILABLE':
      return err.message || '所选存储节点暂不可用，请检查配置或稍后重试';
    case 'CURSOR_EXPIRED':
      return '列表分页已过期，正在重新加载';
    default:
      return err.requestId ? `${err.message} (追踪号 ${err.requestId})` : err.message;
  }
}

let csrfToken = '';

export function setCsrfToken(token: string) {
  csrfToken = token || '';
}

export function getCsrfToken(): string {
  return csrfToken;
}

export interface ApiEnvelope<T> {
  data: T;
  request_id: string;
}

export interface PageMeta {
  next_cursor: string | null;
  has_more: boolean;
  total?: number;
}

export interface PagedEnvelope<T> {
  data: T[];
  page: PageMeta;
  request_id: string;
}

interface RequestOptions {
  method?: string;
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal;
  rawBody?: BodyInit;
}

async function requestRaw<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const method = (opts.method ?? 'GET').toUpperCase();
  const headers: Record<string, string> = { ...(opts.headers ?? {}) };
  if (csrfToken && method !== 'GET' && method !== 'HEAD') {
    headers['X-CSRF-Token'] = csrfToken;
  }
  let body: BodyInit | undefined = opts.rawBody;
  if (opts.body !== undefined && body === undefined) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(opts.body);
  }
  const resp = await fetch(apiUrl(path), {
    method,
    headers,
    body,
    credentials: 'include',
    signal: opts.signal,
  });
  const reqId = resp.headers.get('X-Request-Id') ?? '';
  if (resp.status === 204) {
    return undefined as T;
  }
  const contentType = resp.headers.get('Content-Type') ?? '';
  const isJSON = contentType.includes('application/json');
  if (!resp.ok) {
    if (isJSON) {
      const payload = (await resp.json().catch(() => null)) as {
        request_id?: string;
        error?: ApiErrorBody;
      } | null;
      if (payload?.error) {
        throw new ApiError(resp.status, payload.error, payload.request_id || reqId);
      }
    }
    throw new ApiError(
      resp.status,
      {
        code: 'INTERNAL_ERROR',
        message: `请求失败 (${resp.status})`,
        retryable: resp.status >= 500,
      },
      reqId,
    );
  }
  if (!isJSON) {
    return (await resp.text()) as unknown as T;
  }
  return (await resp.json()) as T;
}

async function requestData<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const env = await requestRaw<ApiEnvelope<T>>(path, opts);
  return env.data;
}

/* ---------- Domain DTOs matching Go Backend ---------- */

export interface FeatureFlags {
  public_share_enabled?: boolean;
  registration_enabled: boolean;
  offline_enabled: boolean;
  billing_enabled: boolean;
  download_enabled: boolean;
  drive_enabled: boolean;
}

export interface OAuthProviderDTO {
  provider_key: string;
  display_name: string;
  purpose: 'login' | 'drive';
  protocol: string;
  enabled: boolean;
}

export interface UserDTO {
  id: string;
  email: string;
  name: string;
  bio: string;
  avatar_text: string;
  avatar_bg: string;
  group_id: string;
  group_name?: string;
  role: 'user' | 'operator' | 'admin';
  status: 'active' | 'disabled';
  two_fa_enabled: boolean;
  quota_limit_bytes: string;
  quota_used_bytes: string;
  quota_reserved_bytes: string;
  preferences: Record<string, unknown>;
  last_ip: string;
  created_at: string;
  updated_at: string;
}

export interface IdentityDTO {
  id: string;
  provider_key: string;
  issuer: string;
  subject: string;
  email: string;
  display_name: string;
  created_at: string;
}

export interface SessionDTO {
  id: string;
  device: string;
  ip_masked: string;
  current: boolean;
  remember_me: boolean;
  last_seen_at: string;
  idle_expires_at: string;
  expires_at: string;
  created_at: string;
}

export interface PolicyDTO {
  id: string;
  name: string;
  label: string;
  driver: string;
  region: string;
  endpoint: string;
  bucket?: string;
  prefix?: string;
  secret_ref?: string;
  max_file_size_bytes: string;
  quota_total_bytes: string;
  quota_used_bytes: string;
  capabilities: Record<string, boolean>;
  options?: Record<string, unknown>;
  is_default: boolean;
  enabled: boolean;
}

export interface DriverField {
  key: string;
  label: string;
  type: 'boolean' | 'text' | 'url' | 'password' | 'select';
  required?: boolean;
  secret?: boolean;
  placeholder?: string;
  description?: string;
  default?: string | boolean;
  options?: string[];
}
export interface StorageDriverDTO {
  fields: DriverField[];
  driver: string;
  label?: string;
  display_name?: string;
  name?: string;
  description?: string;
  category?: string;
  capabilities?: Record<string, boolean>;
}

export interface PolicyWriteBody {
  capabilities?: Record<string, boolean>;
  allowed_mime_types?: string[];
  quota_total_bytes?: string;
  max_file_size_bytes?: string;
  name?: string;
  label?: string;
  driver?: string;
  region?: string;
  endpoint?: string;
  bucket?: string;
  prefix?: string;
  secret_ref?: string;
  options?: Record<string, unknown>;
  is_default?: boolean;
  enabled?: boolean;
}

export interface DriveProviderDTO {
  provider_key: string;
  display_name?: string;
  label?: string;
  description?: string;
  protocol?: string;
  auth_type?: string;
  enabled?: boolean;
  configured?: boolean;
  supports_picker?: boolean;
  badge?: string;
}

export interface WebDAVConnectBody {
  endpoint: string;
  username: string;
  password: string;
}

export interface ProbeResultDTO {
  policy_id: string;
  driver: string;
  healthy: boolean;
  latency_ms: number;
  message?: string;
  checked_at: string;
}

export interface NodeDTO {
  id: string;
  parent_id: string;
  display_name: string;
  kind: 'folder' | 'file';
  file_type: 'folder' | 'image' | 'pdf' | 'doc' | 'code' | 'video' | 'archive';
  media_kind?: 'video' | 'audio' | '';
  version: number;
  policy_id: string;
  policy_name?: string;
  size_bytes: string;
  sha256: string;
  etag: string;
  mime_type: string;
  tags: string[];
  custom_meta: Record<string, string>;
  starred: boolean;
  locked: boolean;
  folder_color?: string;
  folder_emoji?: string;
  deleted_at?: string | null;
  purge_at?: string | null;
  created_at: string;
  updated_at: string;
}

export interface ShareDTO {
  id: string;
  node_id: string;
  node_name: string;
  node_kind: 'folder' | 'file';
  file_type: NodeDTO['file_type'];
  size_bytes: string;
  policy_name: string;
  token?: string;
  extract_code?: string;
  url: string;
  has_password: boolean;
  allow_preview: boolean;
  allow_download: boolean;
  expires_at: string | null;
  revoked_at?: string | null;
  views: number;
  downloads: number;
  created_at: string;
}

export interface PublicShareDTO {
  share_id: string;
  locked: boolean;
  owner_name: string;
  expires_at: string | null;
  node_name: string;
  node_kind: 'folder' | 'file';
  file_type: NodeDTO['file_type'];
  allow_preview?: boolean;
  allow_download?: boolean;
  node?: NodeDTO;
  children?: NodeDTO[];
}

export interface TrashItemDTO {
  id: string;
  display_name: string;
  kind: 'folder' | 'file';
  file_type: NodeDTO['file_type'];
  size_bytes: string;
  subtree_bytes: string;
  subtree_count: number;
  policy_id: string;
  policy_name?: string;
  original_parent_id: string;
  retention_days: number;
  deleted_at: string;
  purge_at: string | null;
}

export interface UploadSessionDTO {
  upload_id: string;
  chunk_size_bytes: string | number;
  expires_at: string;
  policy_id: string;
  confirmed_bytes: string | number;
  parts?: Array<{ part_no: number; size_bytes: string | number; etag: string; sha256: string }>;
}

export interface CloudConnectionDTO {
  id: string;
  provider_key: string;
  remote_subject: string;
  remote_email: string;
  remote_name: string;
  scopes: string[];
  status: 'disconnected' | 'pending' | 'connected' | 'reauth_required' | 'disconnecting';
  last_error_code?: string;
  endpoint?: string;
  access_expires_at?: string | null;
  created_at: string;
  updated_at: string;
}

export interface DriveItemDTO {
  id: string;
  remote_file_id: string;
  name: string;
  mime_type: string;
  size_bytes: string;
  modified_time: string;
  kind?: string;
  is_folder?: boolean;
  parents?: string[];
  web_view_link?: string;
  capabilities?: Record<string, boolean>;
  trashed?: boolean;
}

export interface DriveQuotaDTO {
  usage_bytes: string;
  usage_in_drive_bytes?: string;
  usage_in_drive_trash_bytes?: string;
  limit?: { value: string | null; reason?: string } | null;
  remote_email?: string;
}

export interface JobDTO {
  id: string;
  user_id: string;
  kind: string;
  status: 'queued' | 'running' | 'paused' | 'succeeded' | 'failed' | 'canceled';
  stage: string;
  attempt: number;
  max_attempts: number;
  progress: number;
  payload?: Record<string, unknown>;
  result?: Record<string, unknown>;
  error_code?: string;
  error_message?: string;
  request_id?: string;
  created_at: string;
  updated_at: string;
}

export interface AuditEventDTO {
  id: string;
  occurred_at: string;
  level: 'info' | 'warn' | 'error';
  service: string;
  storage_backend?: string;
  action: string;
  actor_id: string;
  actor_role: string;
  target_type?: string;
  target_id?: string;
  request_id: string;
  trace_id?: string;
  error_code?: string;
  duration_ms: number;
  details?: Record<string, unknown>;
}

export interface AdminMetricsDTO {
  latency_p95_ms: number;
  error_rate: number;
  total_requests: number;
  oldest_queued_wait_seconds: number | null;
  free_disk_bytes: string | null;
  policies: PolicyDTO[];
  updated_at: string;
}

export interface BootstrapDTO {
  site_subtitle: string;
  site_announcement: string;
  brand: string;
  features: FeatureFlags;
  oauth_providers: OAuthProviderDTO[];
  authenticated: boolean;
  needs_setup?: boolean;
  user?: UserDTO;
  csrf_token?: string;
  policies?: PolicyDTO[];
}

export interface AdminPage<T> {
  items: T[];
  total: number;
  page: number;
  limit: number;
  total_pages: number;
}
export interface AdminUser extends UserDTO {
  last_login_at: string;
}
type UserChange = Partial<
  Pick<UserDTO, 'name' | 'email' | 'bio' | 'role' | 'status' | 'group_id' | 'quota_limit_bytes'>
>;
export interface AdminGroup {
  id: string;
  name: string;
  member_count: number;
  created_at: string;
  default_policy_id: string;
  default_policy_name: string;
  quota_limit_bytes: string;
  max_file_size_bytes: string;
  trash_retention_days: number;
  speed_limit_kbps: number;
  share_enabled: boolean;
  drive_enabled: boolean;
  webdav_enabled: boolean;
  allow_remote_download: boolean;
}
type GroupChange = Partial<
  Omit<AdminGroup, 'id' | 'member_count' | 'default_policy_name' | 'created_at'>
>;
export interface AdminPolicy extends PolicyDTO {
  file_count: number;
  allowed_mime_types: string[];
}
interface Owner {
  owner_id: string;
  owner_name: string;
  owner_email: string;
}
export interface AdminFile
  extends
    Owner,
    Pick<
      NodeDTO,
      | 'id'
      | 'parent_id'
      | 'display_name'
      | 'kind'
      | 'file_type'
      | 'mime_type'
      | 'policy_id'
      | 'policy_name'
      | 'size_bytes'
      | 'starred'
      | 'locked'
      | 'created_at'
      | 'updated_at'
    > {
  path: string;
}
export interface FileDetail extends AdminFile {
  object_id: string;
  storage_key: string;
  sha256: string;
  version_count: number;
  share_count: number;
  child_count: number;
}
export interface AdminShare
  extends
    Owner,
    Pick<
      ShareDTO,
      | 'id'
      | 'node_id'
      | 'node_name'
      | 'node_kind'
      | 'has_password'
      | 'allow_preview'
      | 'allow_download'
      | 'views'
      | 'downloads'
      | 'expires_at'
      | 'revoked_at'
      | 'created_at'
    > {
  node_path: string;
  token_prefix: string;
  status: 'active' | 'expired' | 'revoked';
  updated_at: string;
}
export interface AdminTrash
  extends
    AdminFile,
    Pick<
      TrashItemDTO,
      'deleted_at' | 'purge_at' | 'original_parent_id' | 'subtree_count' | 'subtree_bytes'
    > {}
export interface PurgeResult {
  purged_count: number;
  released_bytes: string;
  purged_objects: number;
  cleanup_pending: boolean;
}
export interface AdminJob extends JobDTO {
  user_name: string;
  user_email: string;
}
export interface AdminOverview {
  total_users: number;
  active_users: number;
  disabled_users: number;
  total_groups: number;
  total_policies: number;
  enabled_policies: number;
  total_files: number;
  total_folders: number;
  used_bytes: string;
  active_shares: number;
  trash_count: number;
  reclaimable_bytes: string;
  jobs: Record<JobDTO['status'], number>;
  audit_events_24h: number;
  free_disk_bytes: string | null;
  database_dialect: string;
  updated_at: string;
}
export interface SiteSettings {
  site_name: string;
  site_subtitle: string;
  site_announcement: string;
  registration_enabled: boolean;
  default_group_id: string;
  default_policy_id: string;
  max_upload_bytes: string;
  default_chunk_bytes: string;
  trash_retention_days: number;
  public_share_enabled: boolean;
  drive_enabled: boolean;
  offline_enabled: boolean;
}
export interface AdminProvider extends OAuthProviderDTO {
  description: string;
  credentials_ready: boolean;
  available: boolean;
  redirect_uri: string;
  connected_count: number;
}
export interface QuotaPreview {
  impacted_count: number;
  items: Array<{
    user_id: string;
    email: string;
    name: string;
    old_quota_limit_bytes: string;
    new_quota_limit_bytes: string;
    used_bytes: string;
  }>;
}
type QuotaChange = { user_ids: string[]; new_quota_limit_bytes: string };
export type AdminQuery = Record<string, string | number | boolean | undefined>;
function query(params: AdminQuery = {}) {
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(params))
    if (v !== '' && v !== undefined) qs.set(k, String(v));
  return qs.size ? '?' + qs : '';
}
const adminBase = '/api/v1/admin';
const resource = (name: string, id: string) =>
  adminBase + '/' + name + '/' + encodeURIComponent(id);
const remove = (path: string) => requestRaw<void>(path, { method: 'DELETE' });
/* ---------- API Endpoint Methods ---------- */

export const api = {
  async bootstrap(): Promise<BootstrapDTO> {
    const data = await requestData<BootstrapDTO>('/api/v1/bootstrap');
    if (data.csrf_token) setCsrfToken(data.csrf_token);
    return data;
  },

  auth: {
    async register(body: { email: string; name: string; password: string }) {
      const data = await requestData<{ user: UserDTO; csrf_token: string }>(
        '/api/v1/auth/register',
        {
          method: 'POST',
          body,
        },
      );
      setCsrfToken(data.csrf_token);
      return data;
    },
    async login(body: { email: string; password: string; remember_me?: boolean }) {
      const data = await requestData<{ user: UserDTO; csrf_token: string }>('/api/v1/auth/login', {
        method: 'POST',
        body,
      });
      setCsrfToken(data.csrf_token);
      return data;
    },
    async logout() {
      await requestRaw<void>('/api/v1/auth/logout', { method: 'POST' });
      setCsrfToken('');
    },
    async me() {
      const data = await requestData<{
        user: UserDTO;
        csrf_token: string;
        identities: IdentityDTO[];
      }>('/api/v1/auth/me');
      if (data.csrf_token) setCsrfToken(data.csrf_token);
      return data;
    },
    updateProfile(body: {
      name?: string;
      bio?: string;
      avatar_bg?: string;
      preferences?: Record<string, unknown>;
      current_password?: string;
      new_password?: string;
    }) {
      return requestData<UserDTO>('/api/v1/auth/me', { method: 'PATCH', body });
    },
    listSessions() {
      return requestData<SessionDTO[]>('/api/v1/auth/sessions');
    },
    revokeSession(id: string) {
      return requestRaw<void>(`/api/v1/auth/sessions/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      });
    },
    unlinkIdentity(id: string) {
      return requestRaw<void>(`/api/v1/auth/identities/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      });
    },
  },

  policies: {
    list() {
      return requestData<PolicyDTO[]>('/api/v1/policies');
    },
    probe(id: string) {
      return requestData<ProbeResultDTO>(`/api/v1/policies/${encodeURIComponent(id)}/probe`, {
        method: 'POST',
      });
    },
  },

  files: {
    list(params: Record<string, string | number | boolean | undefined> = {}, signal?: AbortSignal) {
      const qs = new URLSearchParams();
      for (const [k, v] of Object.entries(params)) {
        if (v === undefined || v === '') continue;
        if (v === 'all' && k !== 'scope') continue;
        qs.set(k, String(v));
      }
      const query = qs.toString();
      return requestRaw<PagedEnvelope<NodeDTO>>(`/api/v1/files${query ? `?${query}` : ''}`, {
        signal,
      });
    },
    get(id: string) {
      return requestData<{
        node: NodeDTO;
        versions: Array<{
          id: string;
          version_no: number;
          size_bytes: string;
          sha256: string;
          author_id: string;
          note: string;
          created_at: string;
        }>;
        activities: AuditEventDTO[];
      }>(`/api/v1/files/${encodeURIComponent(id)}`);
    },
    createFolder(
      body: { parent_id: string; display_name: string; policy_id?: string },
      idemKey?: string,
    ) {
      return requestData<NodeDTO>('/api/v1/folders', {
        method: 'POST',
        body,
        headers: idemKey ? { 'Idempotency-Key': idemKey } : undefined,
      });
    },
    createMarkdown(body: { parent_id: string; name: string; content: string; policy_id?: string }) {
      return requestData<NodeDTO>('/api/v1/files/markdown', { method: 'POST', body });
    },
    patch(
      id: string,
      body: {
        display_name?: string;
        parent_id?: string;
        tags?: string[];
        starred?: boolean;
        locked?: boolean;
        custom_meta?: Record<string, string>;
        folder_color?: string;
        folder_emoji?: string;
      },
      ifMatch?: string,
    ) {
      return requestData<NodeDTO>(`/api/v1/files/${encodeURIComponent(id)}`, {
        method: 'PATCH',
        body,
        headers: ifMatch ? { 'If-Match': ifMatch } : undefined,
      });
    },
    trash(id: string) {
      return requestRaw<void>(`/api/v1/files/${encodeURIComponent(id)}`, { method: 'DELETE' });
    },
    copy(id: string, body: { target_parent_id?: string; display_name?: string } = {}) {
      return requestData<NodeDTO>(`/api/v1/files/${encodeURIComponent(id)}/copies`, {
        method: 'POST',
        body,
      });
    },
    downloadUrl(id: string) {
      return apiUrl(`/api/v1/files/${encodeURIComponent(id)}/download`);
    },
    previewUrl(id: string) {
      return apiUrl(`/api/v1/files/${encodeURIComponent(id)}/preview`);
    },
  },

  uploads: {
    create(
      body: {
        parent_id: string;
        display_name: string;
        total_size_bytes: string;
        mime_type: string;
        policy_id?: string;
      },
      idemKey?: string,
    ) {
      return requestData<UploadSessionDTO>('/api/v1/uploads', {
        method: 'POST',
        body,
        headers: idemKey ? { 'Idempotency-Key': idemKey } : undefined,
      });
    },
    get(uploadId: string) {
      return requestData<UploadSessionDTO>(`/api/v1/uploads/${encodeURIComponent(uploadId)}`);
    },
    uploadPart(uploadId: string, partNo: number, chunk: Blob, signal?: AbortSignal) {
      return requestData<{
        part_no: number;
        size_bytes: string;
        etag: string;
        sha256: string;
        confirmed_bytes: string;
      }>(`/api/v1/uploads/${encodeURIComponent(uploadId)}/parts/${partNo}`, {
        method: 'PUT',
        rawBody: chunk,
        signal,
      });
    },
    complete(uploadId: string) {
      return requestData<NodeDTO>(`/api/v1/uploads/${encodeURIComponent(uploadId)}/complete`, {
        method: 'POST',
      });
    },
    cancel(uploadId: string) {
      return requestRaw<void>(`/api/v1/uploads/${encodeURIComponent(uploadId)}`, {
        method: 'DELETE',
      });
    },
    async uploadFileResumable(
      file: File,
      opts: {
        parentId: string;
        policyId?: string;
        signal?: AbortSignal;
        onProgress?: (confirmedBytes: number, totalBytes: number, speedBps: number) => void;
        onSessionCreated?: (uploadId: string) => void;
      },
    ): Promise<NodeDTO> {
      const randId =
        typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
          ? crypto.randomUUID()
          : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
      const idemKey = `up-${file.size}-${file.lastModified}-${randId}`;
      const session = await api.uploads.create(
        {
          parent_id: opts.parentId,
          display_name: file.name,
          total_size_bytes: String(file.size),
          mime_type: file.type || 'application/octet-stream',
          policy_id: opts.policyId,
        },
        idemKey,
      );
      opts.onSessionCreated?.(session.upload_id);
      const chunkSize = Number(session.chunk_size_bytes) || 8 * 1024 * 1024;
      const startTime = Date.now();
      if (file.size > 0) {
        const totalParts = Math.ceil(file.size / chunkSize);
        for (let partNo = 1; partNo <= totalParts; partNo++) {
          if (opts.signal?.aborted) {
            await api.uploads.cancel(session.upload_id).catch(() => undefined);
            throw new DOMException('Upload aborted', 'AbortError');
          }
          const start = (partNo - 1) * chunkSize;
          const end = Math.min(file.size, start + chunkSize);
          const blob = file.slice(start, end);
          const res = await api.uploads.uploadPart(session.upload_id, partNo, blob, opts.signal);
          const confirmed = Number(res.confirmed_bytes) || end;
          const elapsedSec = Math.max(0.1, (Date.now() - startTime) / 1000);
          opts.onProgress?.(confirmed, file.size, confirmed / elapsedSec);
        }
      } else {
        opts.onProgress?.(0, 0, 0);
      }
      return api.uploads.complete(session.upload_id);
    },
  },

  shares: {
    list() {
      return requestData<ShareDTO[]>('/api/v1/shares');
    },
    create(body: {
      node_id: string;
      password?: string;
      auto_password?: boolean;
      expires_in_days?: number;
      allow_preview?: boolean;
      allow_download?: boolean;
    }) {
      return requestData<ShareDTO>('/api/v1/shares', { method: 'POST', body });
    },
    revoke(id: string) {
      return requestRaw<void>(`/api/v1/shares/${encodeURIComponent(id)}`, { method: 'DELETE' });
    },
    resetCode(id: string, password?: string) {
      return requestData<{ id: string; extract_code: string; has_password: boolean }>(
        `/api/v1/shares/${encodeURIComponent(id)}/reset-code`,
        { method: 'POST', body: password ? { password } : {} },
      );
    },
    getPublic(token: string) {
      return requestData<PublicShareDTO>(`/api/v1/public/shares/${encodeURIComponent(token)}`);
    },
    unlockPublic(token: string, code: string) {
      return requestData<PublicShareDTO>(
        `/api/v1/public/shares/${encodeURIComponent(token)}/unlock`,
        {
          method: 'POST',
          body: { code },
        },
      );
    },
    listPublicChildren(token: string, parentId?: string) {
      const q = parentId ? `?parent_id=${encodeURIComponent(parentId)}` : '';
      return requestData<NodeDTO[]>(
        `/api/v1/public/shares/${encodeURIComponent(token)}/children${q}`,
      );
    },
    publicDownloadUrl(token: string, nodeId?: string) {
      const q = nodeId ? `?node_id=${encodeURIComponent(nodeId)}` : '';
      return apiUrl(`/api/v1/public/shares/${encodeURIComponent(token)}/download${q}`);
    },
    publicPreviewUrl(token: string, nodeId?: string) {
      const q = nodeId ? `?node_id=${encodeURIComponent(nodeId)}` : '';
      return apiUrl(`/api/v1/public/shares/${encodeURIComponent(token)}/preview${q}`);
    },
  },

  trash: {
    list() {
      return requestData<TrashItemDTO[]>('/api/v1/trash');
    },
    restore(
      id: string,
      body: { target_parent_id?: string; auto_rename?: boolean; fallback_root?: boolean } = {},
    ) {
      return requestData<NodeDTO>(`/api/v1/trash/${encodeURIComponent(id)}/restore`, {
        method: 'POST',
        body,
      });
    },
    purge(id: string) {
      return requestRaw<void>(`/api/v1/trash/${encodeURIComponent(id)}`, { method: 'DELETE' });
    },
    empty() {
      return requestRaw<void>('/api/v1/trash', { method: 'DELETE' });
    },
  },

  oauth: {
    listProviders() {
      return requestData<OAuthProviderDTO[]>('/api/v1/oauth/providers');
    },
    start(provider: string, body: { purpose: 'login' | 'bind' | 'drive'; return_to?: string }) {
      return requestData<{ authorize_url: string; state_expires_at: string }>(
        `/api/v1/oauth/${encodeURIComponent(provider)}/start`,
        { method: 'POST', body },
      );
    },
  },

  drive: {
    async listProviders() {
      return requestData<DriveProviderDTO[] | { providers?: DriveProviderDTO[] }>(
        '/api/v1/drive/providers',
      );
    },
    connectWebDAV(body: WebDAVConnectBody) {
      return requestData<CloudConnectionDTO & { connection?: CloudConnectionDTO }>(
        '/api/v1/drive/connections/webdav',
        {
          method: 'POST',
          body: {
            endpoint_url: body.endpoint,
            display_name: new URL(body.endpoint).host,
            username: body.username,
            password: body.password,
          },
        },
      );
    },
    listConnections() {
      return requestData<CloudConnectionDTO[]>('/api/v1/drive/connections');
    },
    disconnect(connId: string) {
      return requestData<{
        status: string;
        local_disconnected: boolean;
        remote_revoked: boolean;
        manage_url: string;
      }>(`/api/v1/drive/connections/${encodeURIComponent(connId)}/disconnect`, { method: 'POST' });
    },
    pickerToken(connId: string) {
      return requestData<{
        access_token: string;
        expires_at: string;
        picker_api_key: string;
        picker_app_id: string;
      }>(`/api/v1/drive/connections/${encodeURIComponent(connId)}/picker-token`, {
        method: 'POST',
      });
    },
    async registerPickerItems(
      connId: string,
      items: Array<{ file_id: string; resource_key?: string }>,
    ) {
      const raw = await requestData<DriveItemDTO[] | { items: DriveItemDTO[] }>(
        `/api/v1/drive/connections/${encodeURIComponent(connId)}/picker-items`,
        {
          method: 'POST',
          body: { items },
        },
      );
      const list = Array.isArray(raw) ? raw : Array.isArray(raw?.items) ? raw.items : [];
      return list.map((it) => ({ ...it, remote_file_id: it.remote_file_id || it.id }));
    },
    listFiles(
      connId: string,
      params: { parent_id?: string; q?: string; page_token?: string; limit?: number } = {},
    ) {
      const qs = new URLSearchParams();
      if (params.parent_id) qs.set('parent_id', params.parent_id);
      if (params.q) qs.set('q', params.q);
      if (params.page_token) qs.set('page_token', params.page_token);
      if (params.limit) qs.set('limit', String(params.limit));
      const q = qs.toString();
      return requestData<{
        items: DriveItemDTO[];
        next_page_token?: string;
        incomplete_search: boolean;
        scope_label: string;
      }>(`/api/v1/drive/connections/${encodeURIComponent(connId)}/files${q ? `?${q}` : ''}`);
    },
    createFolder(connId: string, body: { name: string; parent_id?: string }) {
      return requestData<DriveItemDTO>(
        `/api/v1/drive/connections/${encodeURIComponent(connId)}/folders`,
        {
          method: 'POST',
          body,
        },
      );
    },
    uploadFile(connId: string, file: File, parentId?: string) {
      const qs = new URLSearchParams({ name: file.name });
      if (parentId) qs.set('parent_id', parentId);
      return requestData<DriveItemDTO>(
        `/api/v1/drive/connections/${encodeURIComponent(connId)}/upload?${qs.toString()}`,
        {
          method: 'POST',
          rawBody: file,
          headers: { 'Content-Type': file.type || 'application/octet-stream' },
        },
      );
    },
    downloadUrl(connId: string, fileId: string) {
      return apiUrl(
        `/api/v1/drive/connections/${encodeURIComponent(connId)}/files/${encodeURIComponent(fileId)}/download`,
      );
    },
    patchFile(
      connId: string,
      fileId: string,
      body: { name?: string; add_parent_id?: string; remove_parent_id?: string },
    ) {
      return requestData<DriveItemDTO>(
        `/api/v1/drive/connections/${encodeURIComponent(connId)}/files/${encodeURIComponent(fileId)}`,
        { method: 'PATCH', body },
      );
    },
    copyFile(connId: string, fileId: string, body: { name?: string; parent_id?: string } = {}) {
      return requestData<DriveItemDTO>(
        `/api/v1/drive/connections/${encodeURIComponent(connId)}/files/${encodeURIComponent(fileId)}/copy`,
        { method: 'POST', body },
      );
    },
    trashFile(connId: string, fileId: string, restore = false) {
      return requestRaw<void>(
        `/api/v1/drive/connections/${encodeURIComponent(connId)}/files/${encodeURIComponent(fileId)}${restore ? '?restore=true' : ''}`,
        { method: 'DELETE' },
      );
    },
    getQuota(connId: string) {
      return requestData<DriveQuotaDTO>(
        `/api/v1/drive/connections/${encodeURIComponent(connId)}/quota`,
      );
    },
  },

  jobs: {
    list(all = false) {
      return requestData<JobDTO[]>(`/api/v1/jobs${all ? '?all=true' : ''}`);
    },
    retry(id: string) {
      return requestData<JobDTO>(`/api/v1/jobs/${encodeURIComponent(id)}/retry`, {
        method: 'POST',
      });
    },
    cancel(id: string) {
      return requestData<JobDTO>(`/api/v1/jobs/${encodeURIComponent(id)}/cancel`, {
        method: 'POST',
      });
    },
    streamUrl() {
      return apiUrl('/api/v1/jobs/stream');
    },
  },

  storage: {
    listDrivers() {
      return requestData<StorageDriverDTO[]>('/api/v1/storage/drivers');
    },
  },

  admin: {
    overview: () => requestData<AdminOverview>(adminBase + '/overview'),
    listUsers: (params?: AdminQuery) =>
      requestData<AdminPage<AdminUser>>(adminBase + '/users' + query(params)),
    createUser: (body: UserChange & { email: string; name: string; password: string }) =>
      requestData<AdminUser>(adminBase + '/users', { method: 'POST', body }),
    updateUser: (id: string, body: UserChange) =>
      requestData<AdminUser>(resource('users', id), { method: 'PATCH', body }),
    resetPassword: (id: string, new_password: string) =>
      requestRaw<void>(resource('users', id) + '/reset-password', {
        method: 'POST',
        body: { new_password },
      }),
    deleteUser: (id: string) => remove(resource('users', id)),
    quotaPreview: (body: QuotaChange) =>
      requestData<QuotaPreview>(adminBase + '/users/quota-preview', { method: 'POST', body }),
    quotaApply: (body: QuotaChange) =>
      requestData<QuotaPreview & { updated: number }>(adminBase + '/users/quota-apply', {
        method: 'POST',
        body,
      }),
    listGroups: () => requestData<AdminGroup[]>(adminBase + '/groups'),
    createGroup: (body: GroupChange & { name: string }) =>
      requestData<AdminGroup>(adminBase + '/groups', { method: 'POST', body }),
    updateGroup: (id: string, body: GroupChange) =>
      requestData<AdminGroup>(resource('groups', id), { method: 'PATCH', body }),
    deleteGroup: (id: string) => remove(resource('groups', id)),
    listPolicies: () => requestData<AdminPolicy[]>(adminBase + '/policies'),
    createPolicy: (body: PolicyWriteBody) =>
      requestData<AdminPolicy>(adminBase + '/policies', { method: 'POST', body }),
    updatePolicy: (id: string, body: PolicyWriteBody) =>
      requestData<AdminPolicy>(resource('policies', id), { method: 'PATCH', body }),
    deletePolicy: (id: string) => remove(resource('policies', id)),
    probePolicy: (id: string) =>
      requestData<ProbeResultDTO>(resource('policies', id) + '/probe', { method: 'POST' }),
    listFiles: (params?: AdminQuery) =>
      requestData<AdminPage<AdminFile>>(adminBase + '/files' + query(params)),
    getFile: (id: string) => requestData<FileDetail>(resource('files', id)),
    updateFile: (
      id: string,
      body: Partial<Pick<AdminFile, 'display_name' | 'parent_id' | 'locked'>>,
    ) => requestData<FileDetail>(resource('files', id), { method: 'PATCH', body }),
    deleteFile: (id: string, permanent = false) =>
      remove(resource('files', id) + query({ permanent })),
    listShares: (params?: AdminQuery) =>
      requestData<AdminPage<AdminShare>>(adminBase + '/shares' + query(params)),
    getShare: (id: string) => requestData<AdminShare>(resource('shares', id)),
    updateShare: (
      id: string,
      body: Partial<Pick<AdminShare, 'expires_at' | 'allow_preview' | 'allow_download'>> & {
        revoked?: boolean;
      },
    ) => requestData<AdminShare>(resource('shares', id), { method: 'PATCH', body }),
    deleteShare: (id: string) => remove(resource('shares', id)),
    listTrash: (params?: AdminQuery) =>
      requestData<AdminPage<AdminTrash> & { reclaimable_bytes: string; expired_count: number }>(
        adminBase + '/trash' + query(params),
      ),
    restoreTrash: (id: string) =>
      requestData<FileDetail>(resource('trash', id) + '/restore', { method: 'POST' }),
    purgeTrash: (id: string) => remove(resource('trash', id)),
    purgeExpired: () =>
      requestData<PurgeResult>(adminBase + '/trash/purge-expired', { method: 'POST' }),
    getSettings: () => requestData<SiteSettings>(adminBase + '/settings'),
    updateSettings: (body: Partial<SiteSettings>) =>
      requestData<SiteSettings>(adminBase + '/settings', { method: 'PATCH', body }),
    listProviders: () => requestData<AdminProvider[]>(adminBase + '/oauth-providers'),
    updateProvider: (
      key: string,
      body: Partial<Pick<AdminProvider, 'enabled' | 'display_name' | 'description'>>,
    ) => requestData<AdminProvider>(resource('oauth-providers', key), { method: 'PATCH', body }),
    listJobs: (params?: AdminQuery) =>
      requestData<AdminPage<AdminJob>>(adminBase + '/jobs' + query(params)),
    retryJob: (id: string) =>
      requestData<AdminJob>(resource('jobs', id) + '/retry', { method: 'POST' }),
    cancelJob: (id: string) =>
      requestData<AdminJob>(resource('jobs', id) + '/cancel', { method: 'POST' }),
    listAuditLogs: (params?: AdminQuery) =>
      requestRaw<PagedEnvelope<AuditEventDTO>>(adminBase + '/audit-logs' + query(params)),
    getMetrics: () => requestData<AdminMetricsDTO>(adminBase + '/metrics'),
  },

  async fetchOpenApiYaml(): Promise<string> {
    return requestRaw<string>('/api/v1/openapi.yaml');
  },
};
