import type { AdminPolicy, PolicyWriteBody, StorageDriverDTO } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import { isEnglish } from './adminTheme';
import { bytes } from './data';

export const S3_COMPATIBLE_DRIVERS = new Set(['s3', 'oss', 'cos', 'obs', 'r2', 'b2', 'qiniu']);

export const CHUNK_MIN_MIB = 1;
export const CHUNK_MAX_MIB = 1024;
export const S3_MIN_CHUNK_MIB = 5;
export const PARALLEL_MIN = 1;
export const PARALLEL_MAX = 32;
export const PARALLEL_DEFAULT = 10;
export const TTL_MIN_HOURS = 1;
export const TTL_MAX_HOURS = 168;

export const MIN_FILE_SIZE_MAX = 1125899906842624n; // 1 << 50
export const DOWNLOAD_TTL_MIN_SEC = 60;
export const DOWNLOAD_TTL_MAX_SEC = 86400;
export const DOWNLOAD_TTL_DEFAULT_SEC = 3600;
export const THUMB_SIZE_MIN = 64;
export const THUMB_SIZE_MAX = 2048;
export const THUMB_SIZE_DEFAULT = 320;
export const THUMB_QUALITY_MIN = 40;
export const THUMB_QUALITY_MAX = 95;
export const THUMB_QUALITY_DEFAULT = 84;
export const QUOTA_WARN_MIN = 0;
export const QUOTA_WARN_MAX = 100;
export const QUOTA_WARN_DEFAULT = 85;

export const DIR_RULE_TOKENS = ['{uid}', '{year}', '{month}', '{day}', '{path}'] as const;
export const FILE_RULE_TOKENS = ['{uuid}', '{randomkey8}', '{originname}', '{ext}'] as const;

const MIB_BYTES = 1048576n;
const MAX_INT64 = 9223372036854775807n;

export const SIZE_UNITS = {
  B: 1n,
  KB: 1000n,
  MB: 1000000n,
  GB: 1000000000n,
  TB: 1000000000000n,
  MiB: 1048576n,
  GiB: 1073741824n,
} as const;

export type SizeUnit = keyof typeof SIZE_UNITS;
export const SIZE_UNIT_LIST = Object.keys(SIZE_UNITS) as SizeUnit[];

export type UploadMode = 'auto' | 'proxy';
export type UploadModeDraft = '' | UploadMode;
export type ExtFilterMode = '' | 'allow' | 'deny';
export type PolicyEditorTab = 'connection' | 'upload' | 'download' | 'media' | 'access';

export interface UploadOptionsDraft {
  // Upload & transfer
  chunk_size_mib: string;
  parallel_parts: string;
  session_ttl_hours: string;
  upload_mode: UploadModeDraft;
  // Path & naming
  dir_name_rule: string;
  file_name_rule: string;
  auto_rename: boolean;
  // Upload filtering & limits
  ext_filter_mode: ExtFilterMode;
  ext_filter_list: string;
  min_file_size_value: string;
  min_file_size_unit: SizeUnit;
  verify_checksum: boolean;
  // Download & CDN
  custom_domain: string;
  download_proxy: boolean;
  force_download: boolean;
  is_private: boolean;
  download_url_ttl_sec: string;
  enable_direct_link: boolean;
  // Thumbnails & maintenance
  thumb_enabled: boolean;
  thumb_max_size: string;
  thumb_quality: string;
  extract_media_meta: boolean;
  quota_warn_percent: string;
  delete_remote_on_purge: boolean;
}

export interface PolicySettingsDraft {
  name: string;
  label: string;
  remark: string;
  prefix: string;
  quotaValue: string;
  quotaUnit: SizeUnit;
  maxFileValue: string;
  maxFileUnit: SizeUnit;
  mime: string;
  enabled: boolean;
  is_default: boolean;
  group_ids: string[];
  upload: UploadOptionsDraft;
}

type BoolOptionKey =
  | 'auto_rename'
  | 'verify_checksum'
  | 'download_proxy'
  | 'force_download'
  | 'is_private'
  | 'enable_direct_link'
  | 'thumb_enabled'
  | 'extract_media_meta'
  | 'delete_remote_on_purge';

const BOOL_OPTION_DEFAULTS: Record<BoolOptionKey, boolean> = {
  auto_rename: false,
  verify_checksum: false,
  download_proxy: false,
  force_download: true,
  is_private: true,
  enable_direct_link: true,
  thumb_enabled: true,
  extract_media_meta: true,
  delete_remote_on_purge: true,
};

export function isS3CompatibleDriver(driver?: string) {
  return !!driver && S3_COMPATIBLE_DRIVERS.has(driver.toLowerCase());
}

export function supportsMultipart(driver?: StorageDriverDTO) {
  return driver?.capabilities?.multipart !== false;
}

export function supportsDirectUpload(driver?: StorageDriverDTO) {
  return Boolean(driver?.capabilities?.presign);
}

export function splitBytes(raw?: string): { value: string; unit: SizeUnit } {
  if (raw === undefined || raw === '') return { value: '', unit: 'GB' };
  let n: bigint;
  try {
    n = BigInt(raw);
  } catch {
    return { value: raw, unit: 'B' };
  }
  if (n === 0n) return { value: '0', unit: 'B' };
  const unit =
    SIZE_UNIT_LIST.filter((key) => n % SIZE_UNITS[key] === 0n).sort((a, b) =>
      SIZE_UNITS[b] > SIZE_UNITS[a] ? 1 : -1,
    )[0] ?? 'B';
  return { value: String(n / SIZE_UNITS[unit]), unit };
}

export function parseBytesInput(
  raw: string,
  unit: SizeUnit,
  locale: Locale,
): { bytes?: string; error?: string } {
  const en = isEnglish(locale);
  const text = raw.trim();
  if (!text) return {};
  if (!/^\d+(?:\.\d+)?$/.test(text)) {
    return { error: en ? 'Enter a non-negative number.' : '请输入非负数' };
  }
  const [whole, fraction = ''] = text.split('.');
  const factor = 10n ** BigInt(fraction.length);
  const total = BigInt(whole + fraction) * SIZE_UNITS[unit];
  if (total % factor !== 0n || total / factor > MAX_INT64) {
    return {
      error: en
        ? 'Enter a whole number of bytes within the supported range.'
        : '请填写有效的整数字节数',
    };
  }
  return { bytes: String(total / factor) };
}

export function parseMimeList(raw: string): string[] {
  return raw
    .split(/[,，\s]+/)
    .map((item) => item.trim())
    .filter(Boolean);
}

export function parseExtList(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[,，\s]+/)) {
    const clean = part
      .trim()
      .toLowerCase()
      .replace(/^\.+|\.+$/g, '');
    if (!clean || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
  }
  return out;
}

export function validCustomDomain(raw: string): boolean {
  const s = raw.trim();
  if (!s) return true;
  if (s.length > 512 || hasControlChars(s) || /[\s@?#]/.test(s)) return false;
  try {
    const u = new URL(s);
    return (
      (u.protocol === 'http:' || u.protocol === 'https:') &&
      Boolean(u.hostname) &&
      !u.username &&
      !u.password &&
      !u.search &&
      !u.hash
    );
  } catch {
    return false;
  }
}

function hasControlChars(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code < 32 || code === 127) return true;
  }
  return false;
}

function readOptionInt(opts: Record<string, unknown> | undefined, key: string): string {
  const raw = opts?.[key];
  if (typeof raw === 'number' && Number.isFinite(raw) && Number.isInteger(raw)) return String(raw);
  if (typeof raw === 'string' && /^\d+$/.test(raw.trim())) return raw.trim();
  return '';
}

function readOptionString(opts: Record<string, unknown> | undefined, key: string): string {
  const raw = opts?.[key];
  return typeof raw === 'string' ? raw.trim() : '';
}

function readOptionBool(
  opts: Record<string, unknown> | undefined,
  key: string,
  fallback: boolean,
): boolean {
  const raw = opts?.[key];
  return typeof raw === 'boolean' ? raw : fallback;
}

function readOptionExtList(opts: Record<string, unknown> | undefined): string {
  const raw = opts?.ext_filter_list;
  if (!Array.isArray(raw)) return '';
  return raw
    .filter((item): item is string => typeof item === 'string' && item.trim() !== '')
    .join(', ');
}

function readUploadMode(opts: Record<string, unknown> | undefined): UploadModeDraft {
  const raw = opts?.upload_mode;
  return raw === 'auto' || raw === 'proxy' ? raw : '';
}

function readExtFilterMode(opts: Record<string, unknown> | undefined): ExtFilterMode {
  const raw = opts?.ext_filter_mode;
  return raw === 'allow' || raw === 'deny' ? raw : '';
}

function readRestoredInt(
  restored: Record<string, unknown> | undefined,
  saved: Record<string, unknown> | undefined,
  key: string,
): string {
  if (restored && Object.hasOwn(restored, key)) {
    return restored[key] == null ? '' : readOptionInt(restored, key);
  }
  return readOptionInt(saved, key);
}

function readRestoredString(
  restored: Record<string, unknown> | undefined,
  saved: Record<string, unknown> | undefined,
  key: string,
): string {
  if (restored && Object.hasOwn(restored, key)) {
    return restored[key] == null ? '' : readOptionString(restored, key);
  }
  return readOptionString(saved, key);
}

function readRestoredBool(
  restored: Record<string, unknown> | undefined,
  saved: Record<string, unknown> | undefined,
  key: BoolOptionKey,
): boolean {
  const fallback = BOOL_OPTION_DEFAULTS[key];
  if (restored && Object.hasOwn(restored, key)) {
    return restored[key] == null ? fallback : readOptionBool(restored, key, fallback);
  }
  return readOptionBool(saved, key, fallback);
}

function readRestoredMode(
  restored: Record<string, unknown> | undefined,
  saved: Record<string, unknown> | undefined,
): UploadModeDraft {
  if (restored && Object.hasOwn(restored, 'upload_mode')) {
    return restored.upload_mode == null ? '' : readUploadMode(restored);
  }
  return readUploadMode(saved);
}

function readRestoredExtMode(
  restored: Record<string, unknown> | undefined,
  saved: Record<string, unknown> | undefined,
): ExtFilterMode {
  if (restored && Object.hasOwn(restored, 'ext_filter_mode')) {
    return restored.ext_filter_mode == null ? '' : readExtFilterMode(restored);
  }
  return readExtFilterMode(saved);
}

function readRestoredExtList(
  restored: Record<string, unknown> | undefined,
  saved: Record<string, unknown> | undefined,
): string {
  if (restored && Object.hasOwn(restored, 'ext_filter_list')) {
    return restored.ext_filter_list == null ? '' : readOptionExtList(restored);
  }
  return readOptionExtList(saved);
}

export function initialPolicyDraft(
  policy?: AdminPolicy,
  restored?: PolicyWriteBody,
): PolicySettingsDraft {
  const quota = splitBytes(
    restored?.quota_total_bytes ?? policy?.quota_total_bytes ?? '100000000000',
  );
  const maxFile = splitBytes(
    restored?.max_file_size_bytes ?? policy?.max_file_size_bytes ?? '5000000000',
  );
  const restoredOpts = restored?.options;
  const savedOpts = policy?.options;
  const minRaw = readRestoredInt(restoredOpts, savedOpts, 'min_file_size_bytes');
  const minSplit =
    minRaw && minRaw !== '0' ? splitBytes(minRaw) : { value: '', unit: 'KB' as const };
  const allowed = restored?.allowed_mime_types ?? policy?.allowed_mime_types ?? [];
  const remark =
    restored?.remark ??
    (typeof restoredOpts?.remark === 'string' ? restoredOpts.remark : undefined) ??
    policy?.remark ??
    (typeof savedOpts?.remark === 'string' ? savedOpts.remark : '');

  return {
    name: restored?.name ?? policy?.name ?? '',
    label: restored?.label ?? policy?.label ?? '',
    remark,
    prefix: restored?.prefix ?? policy?.prefix ?? '',
    quotaValue: quota.value,
    quotaUnit: quota.unit,
    maxFileValue: maxFile.value,
    maxFileUnit: maxFile.unit,
    mime: allowed.join(', '),
    enabled: restored?.enabled ?? policy?.enabled ?? true,
    is_default: restored?.is_default ?? policy?.is_default ?? false,
    group_ids: restored?.group_ids ?? [],
    upload: {
      chunk_size_mib: readRestoredInt(restoredOpts, savedOpts, 'chunk_size_mib'),
      parallel_parts: readRestoredInt(restoredOpts, savedOpts, 'parallel_parts'),
      session_ttl_hours: readRestoredInt(restoredOpts, savedOpts, 'session_ttl_hours'),
      upload_mode: readRestoredMode(restoredOpts, savedOpts),
      dir_name_rule: readRestoredString(restoredOpts, savedOpts, 'dir_name_rule'),
      file_name_rule: readRestoredString(restoredOpts, savedOpts, 'file_name_rule'),
      auto_rename: readRestoredBool(restoredOpts, savedOpts, 'auto_rename'),
      ext_filter_mode: readRestoredExtMode(restoredOpts, savedOpts),
      ext_filter_list: readRestoredExtList(restoredOpts, savedOpts),
      min_file_size_value: minSplit.value,
      min_file_size_unit: minSplit.unit,
      verify_checksum: readRestoredBool(restoredOpts, savedOpts, 'verify_checksum'),
      custom_domain: readRestoredString(restoredOpts, savedOpts, 'custom_domain'),
      download_proxy: readRestoredBool(restoredOpts, savedOpts, 'download_proxy'),
      force_download: readRestoredBool(restoredOpts, savedOpts, 'force_download'),
      is_private: readRestoredBool(restoredOpts, savedOpts, 'is_private'),
      download_url_ttl_sec: readRestoredInt(restoredOpts, savedOpts, 'download_url_ttl_sec'),
      enable_direct_link: readRestoredBool(restoredOpts, savedOpts, 'enable_direct_link'),
      thumb_enabled: readRestoredBool(restoredOpts, savedOpts, 'thumb_enabled'),
      thumb_max_size: readRestoredInt(restoredOpts, savedOpts, 'thumb_max_size'),
      thumb_quality: readRestoredInt(restoredOpts, savedOpts, 'thumb_quality'),
      extract_media_meta: readRestoredBool(restoredOpts, savedOpts, 'extract_media_meta'),
      quota_warn_percent: readRestoredInt(restoredOpts, savedOpts, 'quota_warn_percent'),
      delete_remote_on_purge: readRestoredBool(restoredOpts, savedOpts, 'delete_remote_on_purge'),
    },
  };
}

export function parseStrictInt(raw: string, min: number, max: number): number | null {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  const n = Number(trimmed);
  if (!Number.isSafeInteger(n) || n < min || n > max) return null;
  return n;
}

export function validatePolicyDraft(
  draft: PolicySettingsDraft,
  driver: StorageDriverDTO | undefined,
  locale: Locale,
): { errors: Record<string, string>; quotaBytes?: string; maxFileBytes?: string } {
  const en = isEnglish(locale);
  const errors: Record<string, string> = {};
  if (!draft.name.trim()) {
    errors.name = en ? 'Enter an internal policy name.' : '请填写策略内部名称';
  }
  if (!draft.label.trim()) {
    errors.label = en ? 'Enter a display name.' : '请填写显示名称';
  }
  if (Array.from(draft.remark.trim()).length > 120) {
    errors.remark = en ? 'Use at most 120 characters.' : '备注长度不能超过 120 个字符';
  }
  const quota = parseBytesInput(draft.quotaValue, draft.quotaUnit, locale);
  if (quota.error) errors.quota_total_bytes = quota.error;
  else if (quota.bytes === undefined) {
    errors.quota_total_bytes = en ? 'Enter the capacity limit.' : '请填写容量上限';
  }
  const maxFile = parseBytesInput(draft.maxFileValue, draft.maxFileUnit, locale);
  if (maxFile.error) errors.max_file_size_bytes = maxFile.error;
  else if (maxFile.bytes === undefined) {
    errors.max_file_size_bytes = en ? 'Enter the max file size.' : '请填写单文件上限';
  }

  // Path & naming rules
  const dirRule = draft.upload.dir_name_rule.trim();
  if (dirRule) {
    if (Array.from(dirRule).length > 180) {
      errors.dir_name_rule = en ? 'Use at most 180 characters.' : '长度不能超过 180 个字符';
    } else if (dirRule.includes('..')) {
      errors.dir_name_rule = en ? 'Path cannot contain "..".' : '不能包含 .. 路径片段';
    } else if (hasControlChars(dirRule)) {
      errors.dir_name_rule = en ? 'Remove control characters.' : '不能包含控制字符';
    }
  }
  const fileRule = draft.upload.file_name_rule.trim();
  if (fileRule) {
    if (Array.from(fileRule).length > 180) {
      errors.file_name_rule = en ? 'Use at most 180 characters.' : '长度不能超过 180 个字符';
    } else if (fileRule.includes('/') || fileRule.includes('\\') || fileRule.includes('..')) {
      errors.file_name_rule = en
        ? 'Cannot contain path separators or "..".'
        : '不能包含路径分隔符或 ..';
    } else if (hasControlChars(fileRule)) {
      errors.file_name_rule = en ? 'Remove control characters.' : '不能包含控制字符';
    }
  }

  // Min file size
  if (draft.upload.min_file_size_value.trim()) {
    const minFile = parseBytesInput(
      draft.upload.min_file_size_value,
      draft.upload.min_file_size_unit,
      locale,
    );
    if (minFile.error) {
      errors.min_file_size_bytes = minFile.error;
    } else if (minFile.bytes !== undefined) {
      const minBig = BigInt(minFile.bytes);
      if (minBig > MIN_FILE_SIZE_MAX) {
        errors.min_file_size_bytes = en ? 'Value exceeds the supported limit.' : '超出允许范围';
      } else if (maxFile.bytes && BigInt(maxFile.bytes) > 0n && minBig > BigInt(maxFile.bytes)) {
        errors.min_file_size_bytes = en
          ? 'Minimum size cannot exceed max file size.'
          : '最小文件大小不能超过单文件上限';
      }
    }
  }

  // Extension filter list
  if (draft.upload.ext_filter_mode !== '' && draft.upload.ext_filter_list.trim()) {
    const list = parseExtList(draft.upload.ext_filter_list);
    if (list.length > 128) {
      errors.ext_filter_list = en ? 'Use at most 128 extensions.' : '最多包含 128 个扩展名';
    } else if (
      list.some((ext) => ext.length > 32 || ext.includes('..') || !/^[a-z0-9.]+$/.test(ext))
    ) {
      errors.ext_filter_list = en
        ? 'Extensions may only contain letters, digits and dots.'
        : '扩展名只能包含字母、数字与点';
    }
  }

  // Upload & transfer
  if (supportsMultipart(driver)) {
    if (draft.upload.chunk_size_mib.trim()) {
      if (parseStrictInt(draft.upload.chunk_size_mib, CHUNK_MIN_MIB, CHUNK_MAX_MIB) === null) {
        errors.chunk_size_mib = en
          ? `Enter an integer from ${CHUNK_MIN_MIB} to ${CHUNK_MAX_MIB} MiB.`
          : `分片大小需为 ${CHUNK_MIN_MIB} 至 ${CHUNK_MAX_MIB} 的整数`;
      }
    }
    if (draft.upload.parallel_parts.trim()) {
      if (parseStrictInt(draft.upload.parallel_parts, PARALLEL_MIN, PARALLEL_MAX) === null) {
        errors.parallel_parts = en
          ? `Enter an integer from ${PARALLEL_MIN} to ${PARALLEL_MAX}.`
          : `上传并发线程数需为 ${PARALLEL_MIN} 至 ${PARALLEL_MAX} 的整数`;
      }
    }
  }
  if (draft.upload.session_ttl_hours.trim()) {
    if (parseStrictInt(draft.upload.session_ttl_hours, TTL_MIN_HOURS, TTL_MAX_HOURS) === null) {
      errors.session_ttl_hours = en
        ? `Enter an integer from ${TTL_MIN_HOURS} to ${TTL_MAX_HOURS} hours.`
        : `会话有效期需为 ${TTL_MIN_HOURS} 至 ${TTL_MAX_HOURS} 的整数`;
    }
  }
  if (
    supportsDirectUpload(driver) &&
    draft.upload.upload_mode !== '' &&
    draft.upload.upload_mode !== 'auto' &&
    draft.upload.upload_mode !== 'proxy'
  ) {
    errors.upload_mode = en ? 'Choose a valid upload mode.' : '请选择有效的上传方式';
  }

  // Download & CDN
  if (draft.upload.custom_domain.trim() && !validCustomDomain(draft.upload.custom_domain)) {
    errors.custom_domain = en
      ? 'Enter an HTTP(S) URL without credentials, query or fragment.'
      : '请填写有效的 http(s) 域名，不含凭据、查询参数或片段';
  }
  if (draft.upload.download_url_ttl_sec.trim()) {
    if (
      parseStrictInt(
        draft.upload.download_url_ttl_sec,
        DOWNLOAD_TTL_MIN_SEC,
        DOWNLOAD_TTL_MAX_SEC,
      ) === null
    ) {
      errors.download_url_ttl_sec = en
        ? `Enter an integer from ${DOWNLOAD_TTL_MIN_SEC} to ${DOWNLOAD_TTL_MAX_SEC} seconds.`
        : `下载签名有效期需为 ${DOWNLOAD_TTL_MIN_SEC} 至 ${DOWNLOAD_TTL_MAX_SEC} 的整数`;
    }
  }

  // Thumbnails & maintenance
  if (draft.upload.thumb_max_size.trim()) {
    if (parseStrictInt(draft.upload.thumb_max_size, THUMB_SIZE_MIN, THUMB_SIZE_MAX) === null) {
      errors.thumb_max_size = en
        ? `Enter an integer from ${THUMB_SIZE_MIN} to ${THUMB_SIZE_MAX} px.`
        : `缩略图最大尺寸需为 ${THUMB_SIZE_MIN} 至 ${THUMB_SIZE_MAX} 的整数`;
    }
  }
  if (draft.upload.thumb_quality.trim()) {
    if (parseStrictInt(draft.upload.thumb_quality, THUMB_QUALITY_MIN, THUMB_QUALITY_MAX) === null) {
      errors.thumb_quality = en
        ? `Enter an integer from ${THUMB_QUALITY_MIN} to ${THUMB_QUALITY_MAX}.`
        : `缩略图质量需为 ${THUMB_QUALITY_MIN} 至 ${THUMB_QUALITY_MAX} 的整数`;
    }
  }
  if (draft.upload.quota_warn_percent.trim()) {
    if (parseStrictInt(draft.upload.quota_warn_percent, QUOTA_WARN_MIN, QUOTA_WARN_MAX) === null) {
      errors.quota_warn_percent = en
        ? `Enter an integer from ${QUOTA_WARN_MIN} to ${QUOTA_WARN_MAX}.`
        : `容量告警阈值需为 ${QUOTA_WARN_MIN} 至 ${QUOTA_WARN_MAX} 的整数`;
    }
  }

  return { errors, quotaBytes: quota.bytes, maxFileBytes: maxFile.bytes };
}

function hasSavedValue(saved: Record<string, unknown> | undefined, key: string) {
  return saved !== undefined && saved[key] !== undefined && saved[key] !== null;
}

function sameStringArray(a: unknown, b: string[]): boolean {
  if (!Array.isArray(a) || a.length !== b.length) return false;
  return a.every((item, idx) => item === b[idx]);
}

export function buildUploadOptionsPayload(
  upload: UploadOptionsDraft,
  driver: StorageDriverDTO | undefined,
  savedOptions?: Record<string, unknown>,
): Record<string, unknown> {
  const out: Record<string, unknown> = {};

  // Integer options
  const numericFields: Array<{
    key:
      | 'chunk_size_mib'
      | 'parallel_parts'
      | 'session_ttl_hours'
      | 'download_url_ttl_sec'
      | 'thumb_max_size'
      | 'thumb_quality'
      | 'quota_warn_percent';
    min: number;
    max: number;
    active: boolean;
  }> = [
    {
      key: 'chunk_size_mib',
      min: CHUNK_MIN_MIB,
      max: CHUNK_MAX_MIB,
      active: supportsMultipart(driver),
    },
    {
      key: 'parallel_parts',
      min: PARALLEL_MIN,
      max: PARALLEL_MAX,
      active: supportsMultipart(driver),
    },
    { key: 'session_ttl_hours', min: TTL_MIN_HOURS, max: TTL_MAX_HOURS, active: true },
    {
      key: 'download_url_ttl_sec',
      min: DOWNLOAD_TTL_MIN_SEC,
      max: DOWNLOAD_TTL_MAX_SEC,
      active: true,
    },
    { key: 'thumb_max_size', min: THUMB_SIZE_MIN, max: THUMB_SIZE_MAX, active: true },
    { key: 'thumb_quality', min: THUMB_QUALITY_MIN, max: THUMB_QUALITY_MAX, active: true },
    { key: 'quota_warn_percent', min: QUOTA_WARN_MIN, max: QUOTA_WARN_MAX, active: true },
  ];

  for (const { key, min, max, active } of numericFields) {
    const hadSaved = hasSavedValue(savedOptions, key);
    if (!active) {
      if (hadSaved) out[key] = null;
      continue;
    }
    const raw = upload[key].trim();
    if (!raw) {
      if (hadSaved) out[key] = null;
      continue;
    }
    const parsed = parseStrictInt(raw, min, max);
    if (parsed === null) continue;
    const savedRaw = savedOptions?.[key];
    if (hadSaved && typeof savedRaw === 'number' && savedRaw === parsed) continue;
    out[key] = parsed;
  }

  // Upload mode
  const hadSavedMode = hasSavedValue(savedOptions, 'upload_mode');
  if (!supportsDirectUpload(driver)) {
    if (hadSavedMode) out.upload_mode = null;
  } else {
    const mode = upload.upload_mode;
    if (!mode) {
      if (hadSavedMode) out.upload_mode = null;
    } else if (!(hadSavedMode && savedOptions?.upload_mode === mode)) {
      out.upload_mode = mode;
    }
  }

  // String options
  const stringKeys = ['dir_name_rule', 'file_name_rule', 'custom_domain'] as const;
  for (const key of stringKeys) {
    const hadSaved = hasSavedValue(savedOptions, key);
    const trimmed = upload[key].trim();
    if (!trimmed) {
      if (hadSaved) out[key] = null;
    } else if (!(hadSaved && savedOptions?.[key] === trimmed)) {
      out[key] = trimmed;
    }
  }

  // Extension filter mode & list
  const hadSavedExtMode = hasSavedValue(savedOptions, 'ext_filter_mode');
  const hadSavedExtList = hasSavedValue(savedOptions, 'ext_filter_list');
  if (!upload.ext_filter_mode) {
    if (hadSavedExtMode) out.ext_filter_mode = null;
    if (hadSavedExtList) out.ext_filter_list = null;
  } else {
    if (!(hadSavedExtMode && savedOptions?.ext_filter_mode === upload.ext_filter_mode)) {
      out.ext_filter_mode = upload.ext_filter_mode;
    }
    const nextList = parseExtList(upload.ext_filter_list);
    if (nextList.length === 0) {
      if (hadSavedExtList) out.ext_filter_list = null;
    } else if (!sameStringArray(savedOptions?.ext_filter_list, nextList)) {
      out.ext_filter_list = nextList;
    }
  }

  // Min file size (bytes as integer number)
  const hadSavedMin = hasSavedValue(savedOptions, 'min_file_size_bytes');
  const minRaw = upload.min_file_size_value.trim();
  if (!minRaw) {
    if (hadSavedMin) out.min_file_size_bytes = null;
  } else {
    const parsedMin = parseBytesInput(minRaw, upload.min_file_size_unit, 'zh-CN');
    if (parsedMin.bytes !== undefined) {
      const num = Number(parsedMin.bytes);
      if (num <= 0) {
        if (hadSavedMin) out.min_file_size_bytes = null;
      } else if (
        Number.isSafeInteger(num) &&
        BigInt(parsedMin.bytes) <= MIN_FILE_SIZE_MAX &&
        !(hadSavedMin && savedOptions?.min_file_size_bytes === num)
      ) {
        out.min_file_size_bytes = num;
      }
    }
  }

  // Boolean options (only send when changed from saved value or default)
  for (const key of Object.keys(BOOL_OPTION_DEFAULTS) as BoolOptionKey[]) {
    const hadSaved = hasSavedValue(savedOptions, key);
    const val = upload[key];
    if (hadSaved) {
      if (savedOptions?.[key] !== val) out[key] = val;
    } else if (val !== BOOL_OPTION_DEFAULTS[key]) {
      out[key] = val;
    }
  }

  return out;
}

export function serializeDraftForOAuth(
  draft: PolicySettingsDraft,
  driver: StorageDriverDTO | undefined,
  policy?: AdminPolicy,
): PolicyWriteBody {
  const quota = parseBytesInput(draft.quotaValue, draft.quotaUnit, 'zh-CN');
  const maxFile = parseBytesInput(draft.maxFileValue, draft.maxFileUnit, 'zh-CN');
  const savedOpts = policy?.driver === driver?.driver ? policy?.options : undefined;
  const options: Record<string, unknown> = buildUploadOptionsPayload(
    draft.upload,
    driver,
    savedOpts,
  );
  // Also preserve unvalidated raw numeric text if user typed partial values before OAuth.
  const rawNumericKeys = ['chunk_size_mib', 'parallel_parts', 'session_ttl_hours'] as const;
  for (const key of rawNumericKeys) {
    const raw = draft.upload[key].trim();
    if (raw && options[key] === undefined && !hasSavedValue(savedOpts, key)) {
      options[key] = raw;
    }
  }

  const trimmedRemark = draft.remark.trim();
  if (trimmedRemark) {
    options.remark = trimmedRemark;
  } else if (hasSavedValue(savedOpts, 'remark')) {
    options.remark = null;
  }

  return {
    name: draft.name,
    label: draft.label,
    remark: trimmedRemark,
    prefix: draft.prefix,
    quota_total_bytes: quota.bytes ?? policy?.quota_total_bytes ?? '100000000000',
    max_file_size_bytes: maxFile.bytes ?? policy?.max_file_size_bytes ?? '5000000000',
    allowed_mime_types: parseMimeList(draft.mime),
    enabled: draft.enabled,
    is_default: draft.is_default,
    group_ids: draft.group_ids,
    options,
  };
}

export function hasCustomUploadOptions(
  upload: UploadOptionsDraft,
  driver: StorageDriverDTO | undefined,
) {
  if (supportsMultipart(driver)) {
    if (upload.chunk_size_mib.trim() || upload.parallel_parts.trim()) return true;
  }
  if (upload.session_ttl_hours.trim()) return true;
  if (supportsDirectUpload(driver) && upload.upload_mode !== '') return true;
  return false;
}

export function formatSiteChunkLabel(siteChunkBytes: string | undefined, locale: Locale) {
  if (!siteChunkBytes) return undefined;
  let n: bigint;
  try {
    n = BigInt(siteChunkBytes);
  } catch {
    return undefined;
  }
  if (n <= 0n) return undefined;
  if (n % MIB_BYTES === 0n) return `${n / MIB_BYTES} MiB`;
  return bytes(siteChunkBytes, locale);
}

export function isUnderS3ChunkFloor(chunkText: string, driver?: string) {
  if (!isS3CompatibleDriver(driver)) return false;
  const n = parseStrictInt(chunkText, CHUNK_MIN_MIB, CHUNK_MAX_MIB);
  return n !== null && n < S3_MIN_CHUNK_MIB;
}

export function describeEffectiveChunk(
  upload: UploadOptionsDraft,
  driver: StorageDriverDTO | undefined,
  siteChunkBytes: string | undefined,
  locale: Locale,
) {
  const en = isEnglish(locale);
  const s3 = isS3CompatibleDriver(driver?.driver);
  const configured = parseStrictInt(upload.chunk_size_mib, CHUNK_MIN_MIB, CHUNK_MAX_MIB);
  if (configured !== null) {
    if (s3 && configured < S3_MIN_CHUNK_MIB) {
      return en
        ? `${S3_MIN_CHUNK_MIB} MiB (set to ${configured} MiB, S3-compatible 5 MiB minimum)`
        : `${S3_MIN_CHUNK_MIB} MiB（已设 ${configured} MiB，S3 兼容下限 5 MiB）`;
    }
    return `${configured} MiB`;
  }
  const siteLabel = formatSiteChunkLabel(siteChunkBytes, locale);
  if (siteLabel && siteChunkBytes) {
    let siteVal = 0n;
    try {
      siteVal = BigInt(siteChunkBytes);
    } catch {
      // Keep zero when site default bytes cannot be parsed.
    }
    if (s3 && siteVal > 0n && siteVal < BigInt(S3_MIN_CHUNK_MIB) * MIB_BYTES) {
      return en
        ? `${S3_MIN_CHUNK_MIB} MiB (site default ${siteLabel}, S3-compatible 5 MiB minimum)`
        : `${S3_MIN_CHUNK_MIB} MiB（站点默认 ${siteLabel}，S3 兼容下限 5 MiB）`;
    }
    if (s3) {
      return en
        ? `Follow site (${siteLabel}, S3 5 MiB min)`
        : `跟随站点（当前 ${siteLabel}，S3 兼容下限 5 MiB）`;
    }
    return en ? `Follow site (${siteLabel})` : `跟随站点（当前 ${siteLabel}）`;
  }
  if (s3) {
    return en ? 'Follow site (S3 5 MiB minimum)' : '跟随站点（S3 兼容下限 5 MiB）';
  }
  return en ? 'Follow site default' : '跟随站点';
}

export function describeEffectiveParallel(upload: UploadOptionsDraft, locale: Locale) {
  const en = isEnglish(locale);
  const configured = parseStrictInt(upload.parallel_parts, PARALLEL_MIN, PARALLEL_MAX);
  if (configured !== null) return String(configured);
  return en ? `${PARALLEL_DEFAULT} (default)` : `${PARALLEL_DEFAULT}（默认）`;
}

export function describeEffectiveTTL(upload: UploadOptionsDraft, locale: Locale) {
  const en = isEnglish(locale);
  const configured = parseStrictInt(upload.session_ttl_hours, TTL_MIN_HOURS, TTL_MAX_HOURS);
  if (configured !== null) {
    return en ? `${configured} ${configured === 1 ? 'hour' : 'hours'}` : `${configured} 小时`;
  }
  return en ? 'Follow site default' : '跟随站点';
}

export function describeEffectiveUploadMode(upload: UploadOptionsDraft, locale: Locale) {
  const en = isEnglish(locale);
  if (upload.upload_mode === 'proxy') return en ? 'Server proxy' : '服务端中转';
  return en ? 'Auto (direct when supported)' : '自动（支持时直传）';
}

export function formatPolicyUploadSummary(
  policy: AdminPolicy,
  driver: StorageDriverDTO | undefined,
  locale: Locale,
) {
  const en = isEnglish(locale);
  const opts = policy.options;
  if (!opts) return '';
  const parts: string[] = [];
  const chunk = parseStrictInt(readOptionInt(opts, 'chunk_size_mib'), CHUNK_MIN_MIB, CHUNK_MAX_MIB);
  if (chunk !== null) {
    const effective = isS3CompatibleDriver(policy.driver)
      ? Math.max(chunk, S3_MIN_CHUNK_MIB)
      : chunk;
    parts.push(en ? `Chunk ${effective} MiB` : `分片 ${effective} MiB`);
  }
  const parallel = parseStrictInt(
    readOptionInt(opts, 'parallel_parts'),
    PARALLEL_MIN,
    PARALLEL_MAX,
  );
  if (parallel !== null) {
    parts.push(en ? `Parallel ${parallel}` : `并行 ${parallel}`);
  }
  const ttl = parseStrictInt(
    readOptionInt(opts, 'session_ttl_hours'),
    TTL_MIN_HOURS,
    TTL_MAX_HOURS,
  );
  if (ttl !== null) {
    parts.push(en ? `TTL ${ttl} h` : `会话 ${ttl} 小时`);
  }
  const directSupported = driver
    ? supportsDirectUpload(driver)
    : Boolean(policy.capabilities?.presign);
  if (directSupported) {
    const mode = readUploadMode(opts);
    if (mode === 'proxy') parts.push(en ? 'Server proxy' : '服务端中转');
    else if (mode === 'auto') parts.push(en ? 'Auto direct' : '自动直传');
  }
  return parts.join(' / ');
}

export function policyQuotaWarnPercent(policy: AdminPolicy): number {
  const parsed = parseStrictInt(
    readOptionInt(policy.options, 'quota_warn_percent'),
    QUOTA_WARN_MIN,
    QUOTA_WARN_MAX,
  );
  return parsed ?? QUOTA_WARN_DEFAULT;
}

export function policyOptionTags(policy: AdminPolicy, locale: Locale): string[] {
  const en = isEnglish(locale);
  const opts = policy.options;
  if (!opts) return [];
  const tags: string[] = [];
  if (readOptionString(opts, 'custom_domain')) tags.push('CDN');
  if (opts.download_proxy === true) tags.push(en ? 'Proxy' : '代理下载');
  if (readOptionString(opts, 'dir_name_rule') || readOptionString(opts, 'file_name_rule')) {
    tags.push(en ? 'Custom naming' : '自定义命名');
  }
  if (readExtFilterMode(opts)) {
    tags.push(en ? 'Ext filter' : '扩展名过滤');
  }
  if (opts.thumb_enabled === false) {
    tags.push(en ? 'No thumbs' : '禁缩略图');
  }
  return tags.slice(0, 3);
}

const FIELD_TAB_MAP: Record<string, { tab: PolicyEditorTab; field: string }> = {
  // Tab 1: Basics & connection
  name: { tab: 'connection', field: 'name' },
  label: { tab: 'connection', field: 'label' },
  remark: { tab: 'connection', field: 'remark' },
  // Tab 2: Path & upload
  prefix: { tab: 'upload', field: 'prefix' },
  dir_name_rule: { tab: 'upload', field: 'dir_name_rule' },
  file_name_rule: { tab: 'upload', field: 'file_name_rule' },
  auto_rename: { tab: 'upload', field: 'auto_rename' },
  quota_total_bytes: { tab: 'upload', field: 'quota_total_bytes' },
  max_file_size_bytes: { tab: 'upload', field: 'max_file_size_bytes' },
  min_file_size_bytes: { tab: 'upload', field: 'min_file_size_bytes' },
  ext_filter_mode: { tab: 'upload', field: 'ext_filter_mode' },
  ext_filter_list: { tab: 'upload', field: 'ext_filter_list' },
  allowed_mime_types: { tab: 'upload', field: 'mime' },
  mime: { tab: 'upload', field: 'mime' },
  chunk_size_mib: { tab: 'upload', field: 'chunk_size_mib' },
  parallel_parts: { tab: 'upload', field: 'parallel_parts' },
  session_ttl_hours: { tab: 'upload', field: 'session_ttl_hours' },
  upload_mode: { tab: 'upload', field: 'upload_mode' },
  verify_checksum: { tab: 'upload', field: 'verify_checksum' },
  // Tab 3: Download & CDN
  custom_domain: { tab: 'download', field: 'custom_domain' },
  download_proxy: { tab: 'download', field: 'download_proxy' },
  force_download: { tab: 'download', field: 'force_download' },
  is_private: { tab: 'download', field: 'is_private' },
  download_url_ttl_sec: { tab: 'download', field: 'download_url_ttl_sec' },
  enable_direct_link: { tab: 'download', field: 'enable_direct_link' },
  // Tab 4: Thumbnails & maintenance
  thumb_enabled: { tab: 'media', field: 'thumb_enabled' },
  thumb_max_size: { tab: 'media', field: 'thumb_max_size' },
  thumb_quality: { tab: 'media', field: 'thumb_quality' },
  extract_media_meta: { tab: 'media', field: 'extract_media_meta' },
  quota_warn_percent: { tab: 'media', field: 'quota_warn_percent' },
  delete_remote_on_purge: { tab: 'media', field: 'delete_remote_on_purge' },
  // Tab 5: Status & groups
  enabled: { tab: 'access', field: 'enabled' },
  is_default: { tab: 'access', field: 'is_default' },
  group_ids: { tab: 'access', field: 'group_ids' },
};

export function mapPolicyFieldToTab(
  key: string,
  driverFieldKeys: Set<string>,
): { tab: PolicyEditorTab; field: string } | null {
  const normalized = key.trim();
  const stripped = normalized.startsWith('options.') ? normalized.slice(8) : normalized;
  if (FIELD_TAB_MAP[stripped]) return FIELD_TAB_MAP[stripped];
  if (driverFieldKeys.has(stripped)) return { tab: 'connection', field: stripped };
  return null;
}

export function mapPolicyFieldErrorKey(
  key: string,
  driverFieldKeys: Set<string>,
): { step: 1 | 2; field: string } | null {
  const mapped = mapPolicyFieldToTab(key, driverFieldKeys);
  if (!mapped) return null;
  if (mapped.tab === 'connection' && driverFieldKeys.has(mapped.field)) {
    return { step: 1, field: mapped.field };
  }
  return { step: 2, field: mapped.field };
}
