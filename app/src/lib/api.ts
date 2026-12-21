/* Unified MeowPan API v1 Client (Section 4.3 Contract) */
import { invalidateBrowseCache } from './browseCache';
import type {
  Aria2StatusDTO,
  Aria2TaskDTO,
  GroupOptions,
  QBittorrentAddTaskBody,
  QBittorrentPreferencesDTO,
  QBittorrentStatusDTO,
  QBittorrentTaskAction,
  QBittorrentTaskListDTO,
  SiteBranding,
  UploadProgress,
} from './types';

const API_BASE = (import.meta.env?.VITE_API_BASE_URL ?? '').replace(/\/+$/, '');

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

// Round missing space up so freeing the displayed amount covers the shortfall.
export function formatShortfall(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let scale = 1,
    i = 0;
  while (bytes >= scale * 1000 && i < units.length - 1) {
    scale *= 1000;
    i++;
  }
  return `${Math.ceil((bytes * 100) / scale) / 100} ${units[i]}`;
}

export function formatApiErrorMessage(err: unknown): string {
  if (!(err instanceof ApiError)) {
    return err instanceof Error ? err.message : '操作失败，请稍后重试';
  }
  switch (err.code) {
    case 'QUOTA_EXCEEDED': {
      const raw = err.params?.required_bytes;
      const bytes = typeof raw === 'string' || typeof raw === 'number' ? Number(raw) : 0;
      if (bytes > 0) return `空间不足，还需 ${formatShortfall(bytes)}`;
      return err.message || '存储空间不足';
    }
    case 'SESSION_EXPIRED':
      return '登录状态已失效，请重新登录';
    case 'NAME_CONFLICT':
      return err.message || '当前目录已存在同名文件或文件夹';
    case 'VERSION_CONFLICT':
      return '内容已被其他操作更新，请刷新后重试';
    case 'DRIVE_REAUTH_REQUIRED':
      return '云盘授权已失效，请联系管理员重新授权';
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
  stream?: boolean;
}

const SAFE_RETRY_DELAYS = [300, 600, 1200] as const;
const BOOTSTRAP_RETRY_DELAYS = [250] as const;
const UPLOAD_RETRY_DELAYS = [500, 1000, 1500, 2500, 4000, 5000] as const;
const NON_RETRYABLE_STATUSES = new Set([400, 401, 403, 404, 409, 412, 413, 429]);
const BROWSE_MUTATION_RE =
  /^\/api\/v1\/(?:files|folders|file-operations|uploads|trash|categories|shares)(?:\/|$|\?)/;

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'AbortError';
}

function isTransientRestartError(err: unknown): boolean {
  if (isAbortError(err)) return false;
  if (typeof navigator !== 'undefined' && navigator.onLine === false) return false;
  if (err instanceof TypeError) return true;
  if (err instanceof ApiError) {
    if (NON_RETRYABLE_STATUSES.has(err.status)) return false;
    return (
      err.status === 0 ||
      err.status === 502 ||
      err.status === 503 ||
      err.status === 504 ||
      err.retryable === true
    );
  }
  return false;
}

function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(signal.reason ?? new DOMException('Aborted', 'AbortError'));
      return;
    }
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    function onAbort() {
      clearTimeout(timer);
      reject(signal?.reason ?? new DOMException('Aborted', 'AbortError'));
    }
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

function hasIdempotencyKey(headers: Record<string, string>): boolean {
  for (const key of Object.keys(headers)) {
    if (key.toLowerCase() === 'idempotency-key' && headers[key]) return true;
  }
  return false;
}

async function parseApiResponse<T>(resp: Response, stream?: boolean): Promise<T> {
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
  if (stream) return resp as T;
  if (!isJSON) {
    return (await resp.text()) as unknown as T;
  }
  return (await resp.json()) as T;
}

interface InFlightGet {
  key: string;
  promise: Promise<unknown>;
  controller: AbortController;
  waiters: number;
}

const inFlightGets = new Map<string, InFlightGet>();
let mutationGen = 0;

function evictAndAbort(entry: InFlightGet): void {
  if (inFlightGets.get(entry.key) === entry) {
    inFlightGets.delete(entry.key);
  }
  entry.controller.abort();
}

function attachCallerSignal<T>(entry: InFlightGet, signal?: AbortSignal): Promise<T> {
  if (!signal) {
    return entry.promise.finally(() => {
      entry.waiters--;
    }) as Promise<T>;
  }
  return new Promise<T>((resolve, reject) => {
    if (signal.aborted) {
      entry.waiters--;
      if (entry.waiters <= 0) evictAndAbort(entry);
      reject(signal.reason ?? new DOMException('Aborted', 'AbortError'));
      return;
    }
    let settled = false;
    const onAbort = () => {
      if (settled) return;
      settled = true;
      entry.waiters--;
      if (entry.waiters <= 0) evictAndAbort(entry);
      reject(signal.reason ?? new DOMException('Aborted', 'AbortError'));
    };
    signal.addEventListener('abort', onAbort, { once: true });
    entry.promise.then(
      (value) => {
        if (settled) return;
        settled = true;
        entry.waiters--;
        signal.removeEventListener('abort', onAbort);
        resolve(value as T);
      },
      (err) => {
        if (settled) return;
        settled = true;
        entry.waiters--;
        signal.removeEventListener('abort', onAbort);
        reject(err);
      },
    );
  });
}

async function executeFetchWithRetry<T>(
  path: string,
  method: string,
  headers: Record<string, string>,
  body: BodyInit | undefined,
  stream: boolean | undefined,
  signal: AbortSignal | undefined,
  delays: readonly number[],
): Promise<T> {
  const url = apiUrl(path);
  for (let attempt = 0; ; attempt++) {
    signal?.throwIfAborted();
    try {
      const resp = await fetch(url, {
        method,
        headers,
        body,
        credentials: 'include',
        signal,
      });
      return await parseApiResponse<T>(resp, stream);
    } catch (err) {
      if (signal?.aborted || attempt >= delays.length || !isTransientRestartError(err)) {
        throw err;
      }
      await sleep(delays[attempt], signal);
    }
  }
}

export async function requestRaw<T>(path: string, opts: RequestOptions = {}): Promise<T> {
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

  const isRead = method === 'GET' || method === 'HEAD';
  const isBootstrap = path === '/api/v1/bootstrap';
  const retryDelays: readonly number[] =
    opts.stream || (!isRead && !hasIdempotencyKey(headers))
      ? []
      : isBootstrap
        ? BOOTSTRAP_RETRY_DELAYS
        : SAFE_RETRY_DELAYS;

  const canDedup =
    method === 'GET' &&
    !opts.stream &&
    (!opts.headers || Object.keys(opts.headers).length === 0) &&
    !path.startsWith('/api/v1/admin/audit-logs') &&
    !isBootstrap;

  if (canDedup) {
    if (opts.signal?.aborted) {
      throw opts.signal.reason ?? new DOMException('Aborted', 'AbortError');
    }
    const key = `${mutationGen}\0${path}`;
    let entry = inFlightGets.get(key);
    if (!entry || entry.controller.signal.aborted) {
      const controller = new AbortController();
      const promise = executeFetchWithRetry<T>(
        path,
        method,
        headers,
        body,
        opts.stream,
        controller.signal,
        retryDelays,
      ).finally(() => {
        if (inFlightGets.get(key) === entry) inFlightGets.delete(key);
      });
      promise.catch(() => {});
      entry = { key, promise, controller, waiters: 0 };
      inFlightGets.set(key, entry);
    }
    entry.waiters++;
    return attachCallerSignal<T>(entry, opts.signal);
  }

  const result = await executeFetchWithRetry<T>(
    path,
    method,
    headers,
    body,
    opts.stream,
    opts.signal,
    retryDelays,
  );
  if (!isRead) {
    mutationGen++;
    if (BROWSE_MUTATION_RE.test(path)) {
      invalidateBrowseCache();
    }
  }
  return result;
}

export async function requestData<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const env = await requestRaw<ApiEnvelope<T>>(path, opts);
  return env.data;
}

function xhrSend<T>(
  url: string,
  opts: {
    method: string;
    body: Blob | FormData;
    withCredentials: boolean;
    headers?: Record<string, string>;
    signal?: AbortSignal;
    parseJson?: boolean;
    onProgress?: (loaded: number, total: number) => void;
  },
): Promise<T> {
  return new Promise((resolve, reject) => {
    const { signal } = opts;
    if (signal?.aborted) {
      reject(signal.reason ?? new DOMException('Aborted', 'AbortError'));
      return;
    }
    const xhr = new XMLHttpRequest();
    xhr.open(opts.method, url, true);
    xhr.withCredentials = opts.withCredentials;
    if (opts.headers) {
      for (const [k, v] of Object.entries(opts.headers)) xhr.setRequestHeader(k, v);
    }
    const onAbort = () => xhr.abort();
    signal?.addEventListener('abort', onAbort, { once: true });
    if (opts.onProgress && xhr.upload) {
      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable || ev.loaded > 0) {
          opts.onProgress?.(ev.loaded, ev.lengthComputable ? ev.total : 0);
        }
      };
    }
    xhr.onerror = () => {
      signal?.removeEventListener('abort', onAbort);
      reject(new TypeError('Failed to fetch'));
    };
    xhr.onabort = () => {
      signal?.removeEventListener('abort', onAbort);
      reject(signal?.reason ?? new DOMException('Aborted', 'AbortError'));
    };
    xhr.onload = () => {
      signal?.removeEventListener('abort', onAbort);
      if (xhr.status === 0) {
        reject(new TypeError('Failed to fetch'));
        return;
      }
      const reqId = xhr.getResponseHeader('X-Request-Id') ?? '';
      const contentType = xhr.getResponseHeader('Content-Type') ?? '';
      const isJSON = contentType.includes('application/json');
      if (xhr.status < 200 || xhr.status >= 300) {
        if (isJSON) {
          try {
            const payload = JSON.parse(xhr.responseText) as {
              request_id?: string;
              error?: ApiErrorBody;
            };
            if (payload?.error) {
              reject(new ApiError(xhr.status, payload.error, payload.request_id || reqId));
              return;
            }
          } catch {
            // Fall through to generic error
          }
        }
        reject(
          new ApiError(
            xhr.status,
            {
              code: 'INTERNAL_ERROR',
              message: `请求失败 (${xhr.status})`,
              retryable: xhr.status >= 500,
            },
            reqId,
          ),
        );
        return;
      }
      if (opts.parseJson === false || xhr.status === 204) {
        resolve(undefined as T);
        return;
      }
      try {
        const parsed = JSON.parse(xhr.responseText) as ApiEnvelope<T>;
        resolve(parsed.data);
      } catch {
        reject(new Error('响应解析失败'));
      }
    };
    xhr.send(opts.body);
  });
}

/* ---------- Domain DTOs matching Go Backend ---------- */

export interface FeatureFlags {
  password_reset_enabled?: boolean;
  email_verification_required?: boolean;
  smtp_configured?: boolean;
  windows_sync_available?: boolean;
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
  available?: boolean;
  protocol?: string;
  rainbow_type?: string;
  rainbow_types?: string[];
  enabled: boolean;
}

export type OAuthStartPurpose = 'login' | 'bind' | 'drive' | 'add';

export interface OAuthStartBody {
  purpose?: OAuthStartPurpose;
  return_to?: string;
  channel?: string;
}

export interface UserDTO {
  id: string;
  email: string;
  name: string;
  bio: string;
  avatar_text: string;
  avatar_bg: string;
  avatar_url?: string;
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
  remark?: string;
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
  category: 'local_node' | 'object_storage' | 'cloud_drive';
  setup_guide: string;
  oci_hint?: string;
  oauth_supported: boolean;
  capabilities?: Record<string, boolean>;
}

export interface PolicyWriteBody {
  group_ids?: string[];
  oauth_ticket?: string;
  capabilities?: Record<string, boolean>;
  allowed_mime_types?: string[];
  quota_total_bytes?: string;
  max_file_size_bytes?: string;
  name?: string;
  label?: string;
  remark?: string;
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

export interface ProbeResultDTO {
  policy_id: string;
  driver: string;
  healthy: boolean;
  latency_ms: number;
  message?: string;
  checked_at: string;
}

export interface FileBatchRequest {
  operation: 'rename' | 'move' | 'star';
  items: Array<{ id: string; etag: string; display_name?: string }>;
  preview?: boolean;
  target_parent_id?: string;
  auto_rename?: boolean;
  starred?: boolean;
}

export interface FileOperationDTO {
  id: string;
  action:
    | 'rename'
    | 'move'
    | 'star'
    | 'upload'
    | 'create'
    | 'copy'
    | 'trash'
    | 'restore'
    | 'update'
    | 'undo';
  occurred_at: string;
  node_id: string;
  display_name: string;
  before_name?: string;
  parent_name?: string;
  before_parent_name?: string;
  starred?: boolean;
  operation_id?: string;
  operation_count?: number;
  can_undo: boolean;
  undone: boolean;
  available: boolean;
  deleted_at?: string;
}

export interface FileBatchResult {
  operation_id?: string;
  applied: boolean;
  items: Array<{
    id: string;
    display_name?: string;
    changed: boolean;
    error?: ApiErrorBody;
  }>;
}

export interface SavedSearch {
  id: string;
  name: string;
  filters: Record<string, string>;
  unavailable: boolean;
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

export interface FileDetailDTO extends RecordPage {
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
}

export interface ShareCollectionDTO {
  parents?: Record<string, { parent_id: string; name: string }>;
  collection_name: string;
  auth_version: number;
  allow_preview: boolean;
  allow_download: boolean;
  items: NodeDTO[];
}

export interface ShareDTO {
  upload_only?: boolean;
  is_collection?: boolean;
  item_count?: number;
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

export const SHARE_PAGE_SIZE = 10;
type PublicShareQuery = { node_id?: string; page: number; limit: number };
type PublicShareNode = NodeDTO & { actions?: string[] };

export interface PublicShareDTO {
  upload_only?: boolean;
  max_upload_bytes?: string;
  payment_required?: boolean;
  price_cents?: number;
  auth_version?: number;
  is_collection?: boolean;
  item_count?: number;
  share_id: string;
  locked: boolean;
  owner_name: string;
  expires_at: string | null;
  node_name: string;
  node_kind: 'folder' | 'file';
  file_type: NodeDTO['file_type'];
  allow_preview?: boolean;
  allow_download?: boolean;
  node?: PublicShareNode;
  children?: PublicShareNode[];
  children_page?: AdminPage<PublicShareNode>;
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

export type UploadResolution =
  { conflict: 'keep_both' } | { conflict: 'replace'; target_id: string; target_version: number };

export interface UploadSessionDTO {
  upload_id: string;
  status?: 'open' | 'completed' | 'expired' | 'canceled';
  display_name?: string;
  parent_id?: string;
  total_size_bytes?: string | number;
  result_node_id?: string;
  direct_upload?: boolean;
  parallel_parts?: number;
  chunk_size_bytes: string | number;
  expires_at: string;
  policy_id: string;
  confirmed_bytes: string | number;
  parts?: Array<{ part_no: number; size_bytes: string | number; etag: string; sha256: string }>;
}

export interface OfflineFileProgress {
  name: string;
  size: string;
  completed: string;
  status: string;
}

export interface JobResultDTO extends Record<string, unknown> {
  phase?: string;
  download_speed_bps?: string | number;
  upload_speed_bps?: string | number;
  connections?: number;
  num_seeders?: number;
  remote_error?: string;
  total_files?: number;
  current_file?: string;
  imported_bytes?: string | number;
  import_speed_bps?: string | number;
  downloaded_bytes?: string | number;
  total_bytes?: string | number;
  saved_count?: number;
  node_id?: string;
  parent_id?: string;
  executor_id?: string;
  executor_name?: string;
  preferred_name?: string;
  region?: string;
  engine?: string;
  mode?: string;
  reassigned?: boolean;
  files?: OfflineFileProgress[];
  files_truncated?: boolean;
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
  result?: JobResultDTO;
  error_code?: string;
  error_message?: string;
  request_id?: string;
  created_at: string;
  updated_at: string;
}

export type JobFilter = 'all' | 'active' | 'completed' | 'failed';
export interface JobPage extends AdminPage<JobDTO> {
  counts: Record<JobFilter, number>;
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

export type CaptchaProvider =
  'none' | 'turnstile' | 'geetest' | 'recaptcha' | 'recaptcha_v3' | 'hcaptcha';

export type CaptchaScene = 'login' | 'register' | 'password_reset';

export interface CaptchaScenes {
  login: boolean;
  register: boolean;
  password_reset: boolean;
}

export interface PublicCaptchaConfig {
  provider: CaptchaProvider;
  site_key?: string;
  scenes: CaptchaScenes;
  recaptcha_cn?: boolean;
}

export interface AdminCaptchaConfig extends PublicCaptchaConfig {
  secret_configured: boolean;
  recaptcha_min_score?: number;
}

export interface AdminCaptchaUpdateBody {
  provider: CaptchaProvider;
  site_key?: string;
  secret?: string;
  scenes: CaptchaScenes;
  recaptcha_cn?: boolean;
  recaptcha_min_score?: number;
}

export interface CaptchaSubmission {
  token?: string;
  lot_number?: string;
  captcha_output?: string;
  pass_token?: string;
  gen_time?: string;
}

export interface BootstrapDTO {
  site_subtitle: string;
  site_announcement: string;
  brand: string;
  branding?: SiteBranding;
  features: FeatureFlags;
  captcha?: PublicCaptchaConfig;
  oauth_providers: OAuthProviderDTO[];
  authenticated: boolean;
  needs_setup?: boolean;
  user?: UserDTO;
  csrf_token?: string;
  policies?: PolicyDTO[];
}

export type BootstrapResponse = BootstrapDTO;

export interface AdminPage<T> {
  items: T[];
  total: number;
  page: number;
  limit: number;
  total_pages: number;
}
export interface ShareListPage extends AdminPage<ShareDTO> {
  all_total: number;
  active_count: number;
  total_views: number;
  total_downloads: number;
  next_expiry: string | null;
}

export interface TrashListPage extends AdminPage<TrashItemDTO> {
  all_total: number;
  total_bytes: string;
  retention_days: number;
}

export interface AdminUser extends UserDTO {
  last_login_at: string;
  file_count?: number;
  share_count?: number;
  points_balance?: number;
}
export interface AdminUserDetail extends AdminUser {
  file_count: number;
  share_count: number;
  active_session_count: number;
  points_balance: number;
  identities: IdentityDTO[];
}
type UserChange = Partial<
  Pick<
    UserDTO,
    | 'name'
    | 'email'
    | 'bio'
    | 'role'
    | 'status'
    | 'group_id'
    | 'quota_limit_bytes'
    | 'avatar_text'
    | 'avatar_bg'
  >
> & {
  password?: string;
  points_delta?: number;
  points_reason?: string;
};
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
  allow_policy_migration?: boolean;
  policy_ids?: string[];
  balance_weights?: Record<string, number>;
  balance_region?: string;
  options?: GroupOptions;
}
type GroupChange = Partial<
  Omit<AdminGroup, 'id' | 'member_count' | 'default_policy_name' | 'created_at'>
>;
export interface AdminPolicy extends PolicyDTO {
  file_count: number;
  quota_reserved_bytes: string;
  quota_available_bytes: string;
  open_upload_count: number;
  last_probe?: ProbeResultDTO;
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
      | 'upload_only'
      | 'is_collection'
      | 'item_count'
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
export interface OverviewStorageWatermark {
  policy_id: string;
  name: string;
  label: string;
  driver: string;
  quota_total_bytes: string;
  quota_used_bytes: string;
  quota_reserved_bytes: string;
  quota_occupied_bytes: string;
  quota_available_bytes: string;
  open_upload_count: number;
  usage_percent: number | null;
  watermark: 'warning' | 'critical';
}

export interface OverviewStorageCapacity {
  quota_total_bytes: string;
  quota_used_bytes: string;
  quota_reserved_bytes: string;
  quota_occupied_bytes: string;
  quota_available_bytes: string;
  open_upload_count: number;
  usage_percent: number | null;
  highest_usage_percent: number | null;
  watermark: 'normal' | 'warning' | 'critical' | 'unknown';
  warning_threshold_percent: number;
  critical_threshold_percent: number;
  warning_count: number;
  critical_count: number;
  alerts: OverviewStorageWatermark[];
}

export interface OverviewProbeIssue {
  kind: 'storage_policy' | 'offline_node';
  target_id: string;
  name: string;
  label: string;
  driver: string;
  message: string;
  latency_ms?: number;
  checked_at: string;
}

export interface OverviewProbeHealth {
  checked_count: number;
  healthy_count: number;
  failed_count: number;
  unchecked_count: number;
  last_checked_at: string | null;
  issues: OverviewProbeIssue[];
}

export interface AdminOverview {
  oldest_queued_wait_seconds?: number | null;
  storage_capacity?: OverviewStorageCapacity | null;
  probe_health?: OverviewProbeHealth | null;

  pending_reports: number;
  pending_appeals: number;
  active_announcements: number;
  scheduled_announcements: number;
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
export interface LoginGroupRule {
  value: string;
  group_id: string;
}

export interface LoginMapping {
  subject_claim?: string;
  name_claim?: string;
  email_claim?: string;
  verified_claim?: string;
  tenant_claim?: string;
  allowed_tenants?: string[];
  groups_claim?: string;
  group_rules?: LoginGroupRule[];
}

export interface MIAOMCHeaders {
  app_id?: string;
  nonce?: string;
  signature?: string;
  expired_at?: string;
  introspect?: string;
}

export interface OAuthLogin extends AdminProvider {
  client_id: string;
  tenant_id?: string;
  secret_configured: boolean;
  protocol?: string;
  issuer?: string;
  auth_url?: string;
  token_url?: string;
  userinfo_url?: string;
  jwks_url?: string;
  scopes?: string[];
  pkce_enabled?: boolean;
  basic_auth?: boolean;
  base_url?: string;
  rainbow_type?: string;
  rainbow_types?: string[];
  miaomc_headers?: MIAOMCHeaders;
  require_email?: boolean;
  trust_email?: boolean;
  configured?: boolean;
  custom?: boolean;
  mapping?: LoginMapping;
}
export interface RecordPage {
  page?: number;
  pages?: number;
  total?: number;
}
export interface UserStats extends RecordPage {
  file_types: Record<string, { count: number; size_bytes: string }>;
  policies: { policy_id: string; size_bytes: string }[];
  share_count: number;
  trash_count: number;
  api_token_count: number;
  webdav_account_count: number;
  recent_events: Pick<
    AuditEventDTO,
    'id' | 'action' | 'level' | 'occurred_at' | 'target_type' | 'target_id' | 'error_code'
  >[];
}
export interface PersonalToken {
  id: string;
  name: string;
  scope: 'read' | 'write' | 'folder_list' | 'folder_read';
  folder_id?: string | null;
  folder_name?: string | null;
  token_prefix: string;
  expires_at: string | null;
  last_used_at: string | null;
  revoked_at: string | null;
  created_at: string;
}
export interface DAVAccount {
  id: string;
  name: string;
  username: string;
  root_path: string;
  read_only: boolean;
  enabled: boolean;
  last_used_at: string | null;
  created_at: string;
}
type DAVChange = Partial<Pick<DAVAccount, 'name' | 'root_path' | 'read_only' | 'enabled'>>;
export interface DirectLink {
  id: string;
  node_id: string;
  url: string;
  downloads: number;
  max_downloads: number;
  expires_at: string | null;
  created_at: string;
}
interface Product {
  id: string;
  name: string;
  quota_bytes: string;
  enabled: boolean;
}
export interface BillingPlan extends Product {
  group_id: string;
  monthly_price_cents: number;
  yearly_price_cents: number;
  benefits: string[];
}
export interface BillingPack extends Product {
  price_cents: number;
  duration_days: number;
}
export interface Catalog {
  plans: BillingPlan[];
  packs: BillingPack[];
  membership: {
    plan_id: string;
    group_id: string;
    status: string;
    starts_at: string;
    expires_at: string | null;
    auto_renew: boolean;
    extra_quota_bytes: string;
    quota_limit_bytes: string;
    quota_used_bytes: string;
    quota_reserved_bytes: string;
  };
}
export interface BillingOrder {
  id: string;
  user_name?: string | null;
  order_no: string;
  user_id: string;
  type: 'plan' | 'pack' | 'points' | 'share';
  product_id: string;
  product_name: string;
  cycle: 'monthly' | 'yearly' | 'once';
  amount_cents: number;
  status: 'pending' | 'paid' | 'refunded' | 'canceled' | 'expired';
  payment_method: string;
  checkout_url?: string;
  checkout_until?: string | null;
  product_version?: number;
  refunded_cents?: number;
  transaction_id?: string;
  refund_request?: string;
  created_at: string;
  paid_at: string | null;
  expires_at: string | null;
}
export interface RedeemCode {
  id: string;
  code: string;
  type: 'plan' | 'pack' | 'quota' | 'points';
  points?: number;
  batch_id?: string;
  target_id: string;
  quota_bytes: string;
  duration_days: number;
  max_uses: number;
  used_count: number;
  expires_at: string | null;
  enabled: boolean;
  created_at: string;
}
type GenerateCodes = {
  type: RedeemCode['type'];
  points?: number;
  count: number;
  target_id?: string;
  quota_bytes?: string;
  duration_days?: number;
  max_uses?: number;
  expires_at?: string;
  enabled?: boolean;
};
export interface SiteSettings {
  billing_enabled: boolean;
  download_enabled: boolean;
  offline_max_size_bytes: string;
  aria2_enabled: boolean;
  aria2_rpc_url: string;
  aria2_secret_configured: boolean;
  site_name: string;
  site_subtitle: string;
  site_announcement: string;
  site_url?: string;
  site_seo_title?: string;
  site_seo_description?: string;
  site_seo_keywords?: string;
  site_footer_html?: string;
  site_terms_url?: string;
  site_privacy_url?: string;
  site_logo_light?: string;
  site_logo_dark?: string;
  site_favicon?: string;
  site_icon_192?: string;
  site_icon_512?: string;
  require_email_verification?: boolean;
  registration_enabled: boolean;
  default_group_id: string;
  default_policy_id: string;
  max_upload_bytes: string;
  default_chunk_bytes: string;
  default_parallel_parts?: number;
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
export function query(params: AdminQuery = {}) {
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(params))
    if (v !== '' && v !== undefined) qs.set(k, String(v));
  return qs.size ? '?' + qs : '';
}

type CopyBackground = 'auto' | 1;
type CopyRequest = { target_parent_id?: string; display_name?: string };
type SaveShareRequest = {
  node_id: string;
  version: number;
  auth_version: number;
  parent_id: string;
};
export type CopyResult = NodeDTO | { job_id: string };

function copyFile(
  id: string,
  body: CopyRequest,
  ifMatch: string | undefined,
  background: CopyBackground,
): Promise<CopyResult>;
function copyFile(id: string, body?: CopyRequest, ifMatch?: string): Promise<NodeDTO>;
function copyFile(
  id: string,
  body: CopyRequest = {},
  ifMatch?: string,
  background?: CopyBackground,
) {
  const path = `/api/v1/files/${encodeURIComponent(id)}/copies`;
  return requestData<CopyResult>(path + query({ background }), {
    method: 'POST',
    body,
    headers: ifMatch ? { 'If-Match': ifMatch } : undefined,
  });
}

function saveShare(
  token: string,
  body: SaveShareRequest,
  background: CopyBackground,
): Promise<CopyResult>;
function saveShare(token: string, body: SaveShareRequest): Promise<NodeDTO>;
function saveShare(token: string, body: SaveShareRequest, background?: CopyBackground) {
  const path = `/api/v1/public/shares/${encodeURIComponent(token)}/save`;
  return requestData<CopyResult>(path + query({ background }), { method: 'POST', body });
}

function publicChildrenPage(
  token: string,
  parentId: string,
  page: number,
  q: string,
  signal?: AbortSignal,
) {
  const params = new URLSearchParams({
    parent_id: parentId,
    page: String(page),
    limit: String(SHARE_PAGE_SIZE),
    q,
  });
  return requestData<AdminPage<PublicShareNode>>(
    `/api/v1/public/shares/${encodeURIComponent(token)}/children?${params}`,
    { signal },
  );
}

const adminBase = '/api/v1/admin';
const resource = (name: string, id: string) =>
  adminBase + '/' + name + '/' + encodeURIComponent(id);
const remove = (path: string) => requestRaw<void>(path, { method: 'DELETE' });
const post = <T>(path: string, body?: unknown) => requestData<T>(path, { method: 'POST', body });
const patch = <T>(path: string, body: unknown) => requestData<T>(path, { method: 'PATCH', body });
const billingBase = '/api/v1/billing';
const adminBilling = adminBase + '/billing';
const dav = '/api/v1/webdav/accounts';
const savedSearches = '/api/v1/saved-searches';
const directPath = (id: string) => '/api/v1/files/' + encodeURIComponent(id) + '/direct-links';
function products<T extends Product>(kind: 'plans' | 'packs') {
  const path = adminBilling + '/' + kind;
  return {
    list: () => requestData<T[]>(path),
    create: (body: Omit<T, 'id'>) => post<T>(path, body),
    update: (id: string, body: Partial<Omit<T, 'id'>>) =>
      patch<T>(path + '/' + encodeURIComponent(id), body),
    delete: (id: string) => remove(path + '/' + encodeURIComponent(id)),
  };
}
export function loginProviders(providers: OAuthProviderDTO[]) {
  // Public bootstrap projects the resolved availability onto enabled.
  return providers.filter((p) => p.purpose === 'login' && p.enabled && (p.available ?? p.enabled));
}
/* ---------- API Endpoint Methods ---------- */

let inflightEarlyBoot: Promise<BootstrapDTO> | null = null;

async function fetchBootstrapFromEarly(promise: Promise<Response>): Promise<BootstrapDTO> {
  try {
    const resp = await promise;
    const env = await parseApiResponse<ApiEnvelope<BootstrapDTO>>(resp, false);
    if (env.data.csrf_token) setCsrfToken(env.data.csrf_token);
    return env.data;
  } catch (err) {
    if (!isTransientRestartError(err)) throw err;
    await sleep(BOOTSTRAP_RETRY_DELAYS[0]);
    const resp = await fetch(apiUrl('/api/v1/bootstrap'), {
      method: 'GET',
      headers: { Accept: 'application/json' },
      credentials: 'include',
    });
    const env = await parseApiResponse<ApiEnvelope<BootstrapDTO>>(resp, false);
    if (env.data.csrf_token) setCsrfToken(env.data.csrf_token);
    return env.data;
  }
}

async function withUploadRetry<T>(
  fn: () => Promise<T>,
  signal?: AbortSignal,
  onTransientError?: () => void,
): Promise<T> {
  for (let attempt = 0; ; attempt++) {
    signal?.throwIfAborted();
    try {
      return await fn();
    } catch (err) {
      if (
        signal?.aborted ||
        attempt >= UPLOAD_RETRY_DELAYS.length ||
        !isTransientRestartError(err)
      ) {
        throw err;
      }
      onTransientError?.();
      await sleep(UPLOAD_RETRY_DELAYS[attempt], signal);
    }
  }
}

export const api = {
  workspaceCounts: () => requestData<{ shares: number; trash: number }>('/api/v1/workspace/counts'),
  async bootstrap(opts?: { useEarly?: boolean }): Promise<BootstrapDTO> {
    if (opts?.useEarly) {
      if (inflightEarlyBoot) return inflightEarlyBoot;
      if (
        typeof window !== 'undefined' &&
        window.__mpBoot &&
        apiUrl('/api/v1/bootstrap') === '/api/v1/bootstrap'
      ) {
        const early = window.__mpBoot;
        delete window.__mpBoot;
        const p = fetchBootstrapFromEarly(early.promise).finally(() => {
          if (inflightEarlyBoot === p) inflightEarlyBoot = null;
        });
        inflightEarlyBoot = p;
        return p;
      }
    }
    const data = await requestData<BootstrapDTO>('/api/v1/bootstrap');
    if (data.csrf_token) setCsrfToken(data.csrf_token);
    return data;
  },

  auth: {
    async register(body: {
      email: string;
      name: string;
      password: string;
      verification_code?: string;
      captcha?: CaptchaSubmission;
    }) {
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
    sendRegistrationCode(email: string, captcha?: CaptchaSubmission) {
      return requestData<{
        required?: boolean;
        sent?: boolean;
        expires_in_seconds?: number;
      }>('/api/v1/auth/registration-code', {
        method: 'POST',
        body: captcha ? { email, captcha } : { email },
      });
    },
    verifyRegistrationCode(email: string, code: string) {
      return requestData<{ verified: boolean }>('/api/v1/auth/registration-code/verify', {
        method: 'POST',
        body: { email, code },
      });
    },
    requestPasswordReset(email: string, captcha?: CaptchaSubmission) {
      return requestRaw<void>('/api/v1/auth/password-reset/request', {
        method: 'POST',
        body: captcha ? { email, captcha } : { email },
      });
    },
    confirmPasswordReset(body: {
      token?: string;
      email?: string;
      code?: string;
      new_password: string;
    }) {
      return requestRaw<void>('/api/v1/auth/password-reset/confirm', {
        method: 'POST',
        body,
      });
    },
    uploadAvatar(file: File) {
      const form = new FormData();
      form.append('file', file);
      return requestData<UserDTO>('/api/v1/auth/me/avatar', {
        method: 'POST',
        rawBody: form,
      });
    },
    deleteAvatar() {
      return requestData<UserDTO>('/api/v1/auth/me/avatar', {
        method: 'DELETE',
      });
    },
    async login(body: {
      email: string;
      password: string;
      remember_me?: boolean;
      totp_code?: string;
      captcha?: CaptchaSubmission;
    }) {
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
    changePassword: (body: { current_password: string; new_password: string }) =>
      post<UserDTO>('/api/v1/auth/change-password', body),
    stats: (params?: { page?: number }) =>
      requestData<UserStats>('/api/v1/auth/me/stats' + query(params)),
    revokeOtherSessions: () => remove('/api/v1/auth/sessions'),
    twoFA: {
      setup: () => post<{ secret: string; otpauth_uri: string }>('/api/v1/auth/2fa/setup'),
      verify: (code: string) =>
        post<{ two_fa_enabled: boolean }>('/api/v1/auth/2fa/verify', { code }),
      disable: (body: { code: string } | { password: string }) =>
        post<{ two_fa_enabled: boolean }>('/api/v1/auth/2fa/disable', body),
    },
    tokens: {
      list: () => requestData<PersonalToken[]>('/api/v1/auth/tokens'),
      create: (body: {
        name: string;
        scope: PersonalToken['scope'];
        folder_id?: string;
        expires_at?: string;
      }) =>
        post<
          Pick<
            PersonalToken,
            | 'id'
            | 'name'
            | 'scope'
            | 'expires_at'
            | 'created_at'
            | 'token_prefix'
            | 'folder_id'
            | 'folder_name'
          > & { token: string }
        >('/api/v1/auth/tokens', body),
      revoke: (id: string) => remove('/api/v1/auth/tokens/' + encodeURIComponent(id)),
    },
    updateProfile(body: {
      avatar_text?: string;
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

  savedSearches: {
    list: (signal?: AbortSignal) => requestData<SavedSearch[]>(savedSearches, { signal }),
    create: (name: string, filters: SavedSearch['filters']) =>
      post<SavedSearch>(savedSearches, { name, filters }),
    rename: (id: string, name: string) =>
      patch<SavedSearch>(savedSearches + '/' + encodeURIComponent(id), { name }),
    delete: (id: string) => remove(savedSearches + '/' + encodeURIComponent(id)),
  },

  files: {
    downloadStream(id: string, version: number, offset: number, size: number, signal: AbortSignal) {
      const headers: Record<string, string> = { 'If-Match': `"${version}"` };
      if (size > 0) headers.Range = `bytes=${offset}-`;
      return requestRaw<Response>(`/api/v1/files/${encodeURIComponent(id)}/download`, {
        signal,
        headers,
        stream: true,
      });
    },
    downloadArchive: (node_ids: string[], filename = 'MeowPan.zip', signal?: AbortSignal) =>
      requestRaw<Response>('/api/v1/files/archive', {
        method: 'POST',
        body: { node_ids, filename },
        signal,
        stream: true,
      }),
    saveContent: (id: string, content: string, version?: number) =>
      requestData<NodeDTO>('/api/v1/files/' + encodeURIComponent(id) + '/content', {
        method: 'PUT',
        body: { content },
        headers: version != null ? { 'If-Match': String(version) } : undefined,
      }),
    directLinks: {
      list: (id: string) => requestData<DirectLink[]>(directPath(id)),
      create: (id: string, body: { max_downloads?: number; expires_at?: string }) =>
        post<DirectLink>(directPath(id), body),
      revoke: (id: string) => remove('/api/v1/direct-links/' + encodeURIComponent(id)),
    },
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
    get(id: string, page?: number) {
      return requestData<FileDetailDTO>(
        `/api/v1/files/${encodeURIComponent(id)}` + query({ page }),
      );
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
      return requestData<NodeDTO & { operation_id?: string }>(
        `/api/v1/files/${encodeURIComponent(id)}`,
        {
          method: 'PATCH',
          body,
          headers: ifMatch ? { 'If-Match': ifMatch } : undefined,
        },
      );
    },
    trash(id: string, guard?: { version: number; keepId?: string }) {
      const query = guard?.keepId ? '?keep_id=' + encodeURIComponent(guard.keepId) : '';
      return requestRaw<void>(`/api/v1/files/${encodeURIComponent(id)}${query}`, {
        method: 'DELETE',
        headers: guard ? { 'If-Match': `"${guard.version}"` } : undefined,
      });
    },
    undo(operationId: string) {
      return requestData<{ count: number }>(
        `/api/v1/file-operations/${encodeURIComponent(operationId)}/undo`,
        { method: 'POST' },
      );
    },
    batch(body: FileBatchRequest, signal?: AbortSignal) {
      return requestData<FileBatchResult>('/api/v1/files/batch', { method: 'POST', body, signal });
    },
    copy: copyFile,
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
        allow_conflict?: boolean;
      },
      idemKey?: string,
      signal?: AbortSignal,
    ) {
      return requestData<UploadSessionDTO>('/api/v1/uploads', {
        method: 'POST',
        body,
        headers: idemKey ? { 'Idempotency-Key': idemKey } : undefined,
        signal,
      });
    },
    get(uploadId: string, signal?: AbortSignal) {
      return requestData<UploadSessionDTO>(`/api/v1/uploads/${encodeURIComponent(uploadId)}`, {
        signal,
      });
    },
    uploadPart(
      uploadId: string,
      partNo: number,
      chunk: Blob,
      signal?: AbortSignal,
      onProgress?: (loaded: number, total: number) => void,
    ) {
      const url = apiUrl(`/api/v1/uploads/${encodeURIComponent(uploadId)}/parts/${partNo}`);
      if (typeof XMLHttpRequest !== 'undefined' && onProgress) {
        const headers: Record<string, string> = {};
        if (csrfToken) headers['X-CSRF-Token'] = csrfToken;
        return xhrSend<{
          part_no: number;
          size_bytes: string;
          etag: string;
          sha256: string;
          confirmed_bytes: string;
        }>(url, {
          method: 'PUT',
          body: chunk,
          withCredentials: true,
          headers,
          signal,
          onProgress,
        });
      }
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
    complete(
      uploadId: string,
      batchId?: string,
      resolution?: UploadResolution,
      signal?: AbortSignal,
    ) {
      return requestData<NodeDTO>(`/api/v1/uploads/${encodeURIComponent(uploadId)}/complete`, {
        method: 'POST',
        headers: batchId ? { 'X-Upload-Batch': batchId } : undefined,
        body: resolution,
        signal,
      });
    },
    cancel(uploadId: string) {
      return requestRaw<void>(`/api/v1/uploads/${encodeURIComponent(uploadId)}`, {
        method: 'DELETE',
      });
    },
    cancelPending(idemKey: string) {
      return requestRaw<void>('/api/v1/uploads/pending', {
        method: 'DELETE',
        headers: { 'Idempotency-Key': idemKey },
      });
    },
    async directPart(
      uploadId: string,
      partNo: number,
      chunk: Blob,
      signal?: AbortSignal,
      onProgress?: (loaded: number, total: number) => void,
    ) {
      const path = `/api/v1/uploads/${encodeURIComponent(uploadId)}/parts/${partNo}`;
      const ticket = await requestData<{ url: string; size_bytes: string }>(`${path}/sign`, {
        method: 'POST',
        signal,
      });
      if (Number(ticket.size_bytes) !== chunk.size) throw new Error('分片大小不匹配');
      if (typeof XMLHttpRequest !== 'undefined' && onProgress) {
        await xhrSend<void>(ticket.url, {
          method: 'PUT',
          body: chunk,
          withCredentials: false,
          signal,
          parseJson: false,
          onProgress,
        }).catch((err) => {
          if (signal?.aborted) throw err;
          throw new Error('直传分片失败');
        });
      } else {
        const response = await fetch(ticket.url, {
          method: 'PUT',
          body: chunk,
          credentials: 'omit',
          referrerPolicy: 'no-referrer',
          redirect: 'error',
          signal,
        });
        if (!response.ok) throw new Error('直传分片失败');
      }
      return requestData<{ size_bytes: string; confirmed_bytes: string }>(`${path}/confirm`, {
        method: 'POST',
        signal,
      });
    },
    async uploadFileResumable(
      file: File,
      opts: {
        parentId: string;
        policyId?: string;
        uploadId?: string;
        batchId?: string;
        resolution?: UploadResolution;
        idemKey?: string;
        signal?: AbortSignal;
        onProgress?: (
          confirmedBytes: number,
          totalBytes: number,
          speedBps: number,
          upload: UploadProgress,
          inFlightBytes?: number,
        ) => void;
        onCreateAttempt?: (key: string) => void;
        onSessionCreated?: (uploadId: string) => void;
        onCompleting?: () => void;
      },
    ): Promise<NodeDTO> {
      const { signal } = opts;
      signal?.throwIfAborted();
      let session: UploadSessionDTO | undefined;
      if (opts.uploadId) {
        const existingId = opts.uploadId;
        try {
          session = await withUploadRetry(() => api.uploads.get(existingId, signal), signal);
        } catch (err) {
          if (!(err instanceof ApiError && err.code === 'RESOURCE_NOT_FOUND')) throw err;
        }
        if (session?.status === 'expired') {
          await api.uploads.cancel(session.upload_id);
          session = undefined;
        }
        if (session?.status === 'canceled') session = undefined;
        if (
          session &&
          (session.parent_id !== opts.parentId ||
            session.display_name !== file.name.trim().normalize() ||
            Number(session.total_size_bytes) !== file.size ||
            (opts.policyId && opts.policyId !== session.policy_id))
        ) {
          throw new Error('文件与上传会话不匹配，请重新选择');
        }
      }
      if (!session) {
        signal?.throwIfAborted();
        const key =
          (!opts.uploadId && opts.idemKey) ||
          `up-${globalThis.crypto?.randomUUID?.() ?? Date.now() + '-' + Math.random()}`;
        opts.onCreateAttempt?.(key);
        session = await withUploadRetry(
          () =>
            api.uploads.create(
              {
                parent_id: opts.parentId,
                display_name: file.name,
                total_size_bytes: String(file.size),
                mime_type: file.type || 'application/octet-stream',
                policy_id: opts.policyId,
                allow_conflict: opts.resolution ? true : undefined,
              },
              key,
              signal,
            ),
          signal,
        );
        opts.onSessionCreated?.(session.upload_id);
      }
      signal?.throwIfAborted();
      const { upload_id: id } = session;
      if (session.status === 'completed') {
        return withUploadRetry(
          () => api.uploads.complete(id, opts.batchId, undefined, signal),
          signal,
        );
      }
      const chunkSize = Number(session.chunk_size_bytes);
      if (!Number.isSafeInteger(chunkSize) || chunkSize <= 0) throw new Error('上传分片大小无效');
      const totalParts = Math.ceil(file.size / chunkSize);
      const received = new Set<number>();
      let confirmed = 0;
      for (const part of session.parts ?? []) {
        const start = (part.part_no - 1) * chunkSize;
        const size = Number(part.size_bytes);
        if (start >= 0 && start < file.size && size === Math.min(chunkSize, file.size - start)) {
          received.add(part.part_no);
          confirmed += size;
        }
      }
      const inFlightMap = new Map<number, number>();
      const samples: Array<{ t: number; bytes: number }> = [
        { t: performance.now(), bytes: confirmed },
      ];
      let lastReportAt = 0;
      let flushTimer: ReturnType<typeof setTimeout> | undefined;
      const clearFlush = () => {
        if (flushTimer !== undefined) {
          clearTimeout(flushTimer);
          flushTimer = undefined;
        }
      };
      const rawParallel = session.parallel_parts ?? 10;
      const parallelParts =
        Number.isFinite(rawParallel) && rawParallel >= 1
          ? Math.min(32, Math.floor(rawParallel))
          : 10;
      const { policy_id: policyId, expires_at: expiresAt } = session;
      let route: UploadProgress['route'] = session.direct_upload ? 'direct' : 'proxy';
      let fellBack = false;
      let stopped = false;
      function computeInFlight() {
        let sum = 0;
        for (const v of inFlightMap.values()) sum += v;
        return Math.min(sum, Math.max(0, file.size - confirmed));
      }
      function report(force = false) {
        const now = performance.now();
        if (!force && now - lastReportAt < 150) {
          if (flushTimer === undefined) {
            flushTimer = setTimeout(
              () => {
                flushTimer = undefined;
                if (!stopped && !signal?.aborted) report(true);
              },
              Math.max(16, 150 - (now - lastReportAt)),
            );
          }
          return;
        }
        clearFlush();
        lastReportAt = now;
        const inFlight = computeInFlight();
        const transferred = Math.min(file.size, confirmed + inFlight);
        samples.push({ t: now, bytes: transferred });
        while (samples.length > 2 && now - samples[0].t > 4000) samples.shift();
        const oldest = samples[0];
        const dt = Math.max(0.15, (now - oldest.t) / 1000);
        const speedBps = Math.max(0, (transferred - oldest.bytes) / dt);
        opts.onProgress?.(
          confirmed,
          file.size,
          speedBps,
          {
            policyId,
            chunkSize,
            confirmedParts: received.size,
            totalParts,
            parallelParts,
            route,
            expiresAt,
          },
          inFlight,
        );
      }
      report(true);
      let next = 1;
      async function send(partNo: number, blob: Blob) {
        const onPartProgress = (loaded: number) => {
          inFlightMap.set(partNo, Math.min(blob.size, loaded));
          report(false);
        };
        if (route === 'direct') {
          try {
            return await api.uploads.directPart(id, partNo, blob, signal, onPartProgress);
          } catch (err) {
            signal?.throwIfAborted();
            if (isTransientRestartError(err)) throw err;
            if (err instanceof ApiError && [401, 403, 429].includes(err.status)) throw err;
            if (navigator.onLine === false) throw err;
            inFlightMap.delete(partNo);
            if (!fellBack) {
              fellBack = true;
              route = 'fallback';
              report(true);
            }
          }
        }
        return api.uploads.uploadPart(id, partNo, blob, signal, onPartProgress);
      }
      async function worker() {
        while (!stopped && next <= totalParts) {
          signal?.throwIfAborted();
          const partNo = next++;
          if (received.has(partNo)) continue;
          const start = (partNo - 1) * chunkSize;
          const blob = file.slice(start, start + chunkSize);
          try {
            const receipt = await withUploadRetry(
              () => send(partNo, blob),
              signal,
              () => {
                inFlightMap.delete(partNo);
              },
            );
            if (Number(receipt.size_bytes) !== blob.size) throw new Error('分片写入不完整');
            inFlightMap.delete(partNo);
            received.add(partNo);
            confirmed += blob.size;
            report(received.size >= totalParts);
          } catch (err) {
            inFlightMap.delete(partNo);
            stopped = true;
            throw err;
          }
        }
      }
      let results: PromiseSettledResult<void>[];
      try {
        const workerCount = Math.min(parallelParts, Math.max(0, totalParts - received.size));
        results = await Promise.allSettled(Array.from({ length: workerCount }, worker));
      } finally {
        clearFlush();
      }
      signal?.throwIfAborted();
      for (const result of results) if (result.status === 'rejected') throw result.reason;
      opts.onCompleting?.();
      return withUploadRetry(
        () => api.uploads.complete(id, opts.batchId, opts.resolution, signal),
        signal,
      );
    },
  },

  shares: {
    page(params: string, page: number, signal: AbortSignal) {
      return requestData<ShareListPage>(
        `/api/v1/shares?page=${page}&limit=10${params ? '&' + params : ''}`,
        { signal },
      );
    },
    list() {
      return requestData<ShareDTO[]>('/api/v1/shares');
    },
    collection(id: string, signal?: AbortSignal) {
      return requestData<ShareCollectionDTO>(
        `/api/v1/shares/${encodeURIComponent(id)}/collection`,
        { signal },
      );
    },
    updateCollection(
      id: string,
      body: Omit<ShareCollectionDTO, 'items' | 'parents'> & { node_ids: string[] },
    ) {
      return requestData<ShareCollectionDTO>(
        `/api/v1/shares/${encodeURIComponent(id)}/collection`,
        { method: 'PUT', body },
      );
    },
    create(body: {
      node_id?: string;
      upload_only?: boolean;
      node_ids?: string[];
      collection_name?: string;
      password?: string;
      auto_password?: boolean;
      expires_in_days?: number;
      expires_at?: string;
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
    getPublic(token: string, params?: PublicShareQuery, signal?: AbortSignal) {
      return requestData<PublicShareDTO>(
        `/api/v1/public/shares/${encodeURIComponent(token)}` + query(params),
        { signal },
      );
    },
    save: saveShare,
    unlockPublic(token: string, code: string, params?: PublicShareQuery) {
      return requestData<PublicShareDTO>(
        `/api/v1/public/shares/${encodeURIComponent(token)}/unlock` + query(params),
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
    publicChildrenPage,
    collectionPage: publicChildrenPage,
    publicArchiveUrl(token: string) {
      return apiUrl(`/api/v1/public/shares/${encodeURIComponent(token)}/archive`);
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
    page(params: string, page: number, signal: AbortSignal) {
      return requestData<TrashListPage>(
        `/api/v1/trash?page=${page}&limit=10${params ? '&' + params : ''}`,
        { signal },
      );
    },
    list() {
      return requestData<TrashItemDTO[]>('/api/v1/trash');
    },
    restore(
      id: string,
      body: {
        target_parent_id?: string;
        auto_rename?: boolean;
        fallback_root?: boolean;
        if_deleted_at?: string;
      } = {},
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
    start(
      provider: string,
      purposeOrBody?: OAuthStartPurpose | OAuthStartBody,
      returnTo?: string,
      channel?: string,
    ) {
      let body: OAuthStartBody;
      if (typeof purposeOrBody === 'object' && purposeOrBody !== null) {
        body = {
          ...(purposeOrBody.purpose ? { purpose: purposeOrBody.purpose } : {}),
          ...(purposeOrBody.return_to ? { return_to: purposeOrBody.return_to } : {}),
          ...(purposeOrBody.channel?.trim() ? { channel: purposeOrBody.channel.trim() } : {}),
        };
      } else {
        body = {
          ...(purposeOrBody ? { purpose: purposeOrBody } : {}),
          ...(returnTo ? { return_to: returnTo } : {}),
          ...(channel?.trim() ? { channel: channel.trim() } : {}),
        };
      }
      return requestData<{ authorize_url: string; state_expires_at: string }>(
        `/api/v1/oauth/${encodeURIComponent(provider)}/start`,
        { method: 'POST', body },
      );
    },
  },

  webdav: {
    list: () => requestData<DAVAccount[]>(dav),
    create: (body: DAVChange & { name: string; username?: string; password?: string }) =>
      post<DAVAccount & { password: string }>(dav, body),
    update: (id: string, body: DAVChange) =>
      patch<DAVAccount>(dav + '/' + encodeURIComponent(id), body),
    delete: (id: string) => remove(dav + '/' + encodeURIComponent(id)),
  },
  billing: {
    catalog: () => requestData<Catalog>(billingBase + '/catalog'),
    orders: () => requestData<BillingOrder[]>(billingBase + '/orders'),
    createOrder: (body: Pick<BillingOrder, 'type' | 'product_id' | 'cycle'>) =>
      post<BillingOrder>(billingBase + '/orders', body),
    pay: (
      id: string,
      payment_method: 'points' | 'manual' | 'wechat' | 'alipay' | 'stripe' | 'custom',
    ) =>
      post<BillingOrder>(billingBase + '/orders/' + encodeURIComponent(id) + '/pay', {
        payment_method,
      }),
    cancel: (id: string) =>
      post<BillingOrder>(billingBase + '/orders/' + encodeURIComponent(id) + '/cancel'),
    redeem: (code: string) => post<Catalog>(billingBase + '/redeem', { code }),
  },
  jobs: {
    createOffline: (
      body: ({ url: string } | { torrent_base64: string }) & {
        parent_id?: string;
        policy_id?: string;
        filename?: string;
        node_id?: string;
        mode?: 'drive' | 'node';
      },
    ) => post<JobDTO>('/api/v1/jobs/offline', body),
    list(all = false) {
      return requestData<JobDTO[]>(`/api/v1/jobs${all ? '?all=true' : ''}`);
    },
    page(page = 1, filter: JobFilter = 'all', signal?: AbortSignal) {
      return requestData<JobPage>('/api/v1/jobs' + query({ page, limit: 10, filter }), { signal });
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
    delete(id: string) {
      return requestRaw<void>(`/api/v1/jobs/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      });
    },
    streamUrl() {
      return apiUrl('/api/v1/jobs/stream');
    },
  },

  storage: {
    drivers() {
      return requestData<StorageDriverDTO[]>('/api/v1/storage/drivers');
    },
  },

  admin: {
    testPolicy: (body: PolicyWriteBody) => post<ProbeResultDTO>(adminBase + '/policies/test', body),
    startPolicyOAuth: (body: {
      driver: string;
      client_id: string;
      client_secret: string;
      tenant_id?: string;
      policy_id?: string;
    }) =>
      post<{ authorize_url: string; callback_url: string; state: string }>(
        adminBase + '/policies/oauth/start',
        body,
      ),
    listOAuthLogin: () => requestData<OAuthLogin[]>(adminBase + '/settings/oauth-login'),
    listLogins: () => requestData<OAuthLogin[]>(adminBase + '/settings/oauth-login'),
    saveLogin: (providerKey: string, body: Record<string, unknown>) =>
      patch<OAuthLogin>(resource('settings/oauth-login', providerKey), body),
    deleteLogin: (providerKey: string) => remove(resource('settings/oauth-login', providerKey)),
    updateOAuthLogin: (
      key: string,
      body: Partial<Pick<OAuthLogin, 'enabled' | 'display_name' | 'client_id' | 'tenant_id'>> & {
        client_secret?: string;
      },
    ) => patch<OAuthLogin>(resource('settings/oauth-login', key), body),
    billing: {
      plans: products<BillingPlan>('plans'),
      packs: products<BillingPack>('packs'),
      orders: (params?: AdminQuery) =>
        requestData<AdminPage<BillingOrder>>(adminBilling + '/orders' + query(params)),
      updateOrder: (
        id: string,
        status: 'paid' | 'refunded' | 'canceled',
        payment_method?: string,
      ) => patch<BillingOrder>(resource('billing/orders', id), { status, payment_method }),
      codes: () => requestData<RedeemCode[]>(adminBilling + '/redeem-codes'),
      generate: (body: GenerateCodes) => post<RedeemCode[]>(adminBilling + '/redeem-codes', body),
      deleteCode: (id: string) => remove(resource('billing/redeem-codes', id)),
    },
    overview: () => requestData<AdminOverview>(adminBase + '/overview'),
    listUsers: (params?: AdminQuery) =>
      requestData<AdminPage<AdminUser>>(adminBase + '/users' + query(params)),
    getUser: (id: string) => requestData<AdminUserDetail>(resource('users', id)),
    createUser: (body: UserChange & { email: string; name: string; password: string }) =>
      requestData<AdminUser>(adminBase + '/users', { method: 'POST', body }),
    updateUser: (id: string, body: UserChange) =>
      requestData<AdminUser>(resource('users', id), { method: 'PATCH', body }),
    resetPassword: (id: string, new_password: string) =>
      requestRaw<void>(resource('users', id) + '/reset-password', {
        method: 'POST',
        body: { new_password },
      }),
    calibrateUserQuota: (id: string) =>
      requestData<{
        user_id: string;
        old_used_bytes: string;
        new_used_bytes: string;
      }>(resource('users', id) + '/calibrate-quota', { method: 'POST' }),
    revokeUserSessions: (id: string) =>
      requestData<{ revoked: number }>(resource('users', id) + '/revoke-sessions', {
        method: 'POST',
      }),
    disableUserMFA: (id: string) =>
      requestData<{ two_fa_enabled: boolean }>(resource('users', id) + '/disable-mfa', {
        method: 'POST',
      }),
    uploadUserAvatar: (id: string, file: File) => {
      const form = new FormData();
      form.append('file', file);
      return requestData<AdminUser>(resource('users', id) + '/avatar', {
        method: 'POST',
        rawBody: form,
      });
    },
    deleteUserAvatar: (id: string) =>
      requestData<AdminUser>(resource('users', id) + '/avatar', { method: 'DELETE' }),
    batchUsers: (body: {
      user_ids: string[];
      action: 'enable' | 'disable' | 'delete' | 'set_group' | 'calibrate_quota';
      group_id?: string;
    }) =>
      requestData<{ affected: number; failed: string[] }>(adminBase + '/users/batch', {
        method: 'POST',
        body,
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
    updateSettings: (body: Partial<SiteSettings> & { aria2_rpc_secret?: string }) =>
      requestData<SiteSettings>(adminBase + '/settings', { method: 'PATCH', body }),
    getCaptcha: () => requestData<AdminCaptchaConfig>(adminBase + '/settings/captcha'),
    updateCaptcha: (body: AdminCaptchaUpdateBody) =>
      requestData<AdminCaptchaConfig>(adminBase + '/settings/captcha', { method: 'PUT', body }),
    qbStatus: (nodeId: string) =>
      requestData<QBittorrentStatusDTO>(
        `${adminBase}/qbittorrent/${encodeURIComponent(nodeId)}/status`,
      ),
    qbTasks: (
      nodeId: string,
      filter: 'all' | 'downloading' | 'seeding' | 'completed' | 'paused' | 'errored' = 'all',
    ) =>
      requestData<QBittorrentTaskListDTO>(
        `${adminBase}/qbittorrent/${encodeURIComponent(nodeId)}/tasks${query({ filter })}`,
      ),
    qbAddTask: (nodeId: string, body: QBittorrentAddTaskBody) =>
      post<{ ok: boolean }>(`${adminBase}/qbittorrent/${encodeURIComponent(nodeId)}/tasks`, body),
    qbControlTask: (
      nodeId: string,
      hash: string,
      action: QBittorrentTaskAction,
      body?: { delete_files?: boolean },
    ) =>
      post<{ hash: string; action: string; ok: boolean }>(
        `${adminBase}/qbittorrent/${encodeURIComponent(nodeId)}/tasks/${encodeURIComponent(hash)}/${action}`,
        body,
      ),
    qbPreferences: (nodeId: string) =>
      requestData<QBittorrentPreferencesDTO>(
        `${adminBase}/qbittorrent/${encodeURIComponent(nodeId)}/preferences`,
      ),
    qbUpdatePreferences: (nodeId: string, prefs: Partial<QBittorrentPreferencesDTO>) =>
      patch<QBittorrentPreferencesDTO>(
        `${adminBase}/qbittorrent/${encodeURIComponent(nodeId)}/preferences`,
        prefs,
      ),
    uploadSiteAsset: (
      slot: 'logo_light' | 'logo_dark' | 'favicon' | 'icon_192' | 'icon_512',
      file: File,
    ) => {
      const form = new FormData();
      form.append('file', file);
      return requestData<{ slot: string; url: string; content_type: string }>(
        `${adminBase}/settings/assets/${encodeURIComponent(slot)}`,
        { method: 'POST', rawBody: form },
      );
    },
    deleteSiteAsset: (slot: 'logo_light' | 'logo_dark' | 'favicon' | 'icon_192' | 'icon_512') =>
      remove(`${adminBase}/settings/assets/${encodeURIComponent(slot)}`),
    aria2: {
      status: (nodeId: string) =>
        requestData<Aria2StatusDTO>(`${adminBase}/aria2/${encodeURIComponent(nodeId)}/status`),
      tasks: (nodeId: string, state: 'all' | 'active' | 'waiting' | 'stopped' = 'all') =>
        requestData<{
          active: Aria2TaskDTO[];
          waiting: Aria2TaskDTO[];
          stopped: Aria2TaskDTO[];
        }>(`${adminBase}/aria2/${encodeURIComponent(nodeId)}/tasks${query({ state })}`),
      addTask: (
        nodeId: string,
        body: {
          uri?: string;
          torrent_base64?: string;
          dir?: string;
          options?: Record<string, string>;
        },
      ) => post<{ gid: string }>(`${adminBase}/aria2/${encodeURIComponent(nodeId)}/tasks`, body),
      taskAction: (nodeId: string, gid: string, action: 'pause' | 'unpause' | 'remove') =>
        post<{ gid: string; action: string }>(
          `${adminBase}/aria2/${encodeURIComponent(nodeId)}/tasks/${encodeURIComponent(gid)}/${action}`,
        ),
      purge: (nodeId: string) =>
        post<{ ok: boolean }>(`${adminBase}/aria2/${encodeURIComponent(nodeId)}/purge`),
      getOptions: (nodeId: string) =>
        requestData<Record<string, string>>(
          `${adminBase}/aria2/${encodeURIComponent(nodeId)}/options`,
        ),
      updateOptions: (nodeId: string, options: Record<string, string>) =>
        patch<Record<string, string>>(`${adminBase}/aria2/${encodeURIComponent(nodeId)}/options`, {
          options,
        }),
      managedAction: (
        action: 'start' | 'stop' | 'restart',
        body?: {
          rpc_port?: number;
          rpc_secret?: string;
          download_dir?: string;
          binary_path?: string;
        },
      ) => post<Aria2StatusDTO['managed']>(`${adminBase}/aria2/managed/${action}`, body ?? {}),
    },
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
    deleteJob: (id: string) => remove(resource('jobs', id)),
    listAuditLogs: (params?: AdminQuery) =>
      requestRaw<PagedEnvelope<AuditEventDTO>>(adminBase + '/audit-logs' + query(params)),
    getMetrics: () => requestData<AdminMetricsDTO>(adminBase + '/metrics'),
  },

  async fetchOpenApiYaml(): Promise<string> {
    return requestRaw<string>('/api/v1/openapi.yaml');
  },
};
