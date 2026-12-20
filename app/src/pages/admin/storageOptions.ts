import type { AdminPolicy, PolicyWriteBody, StorageDriverDTO } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import { bytes } from './data';

export const S3_COMPATIBLE_DRIVERS = new Set(['s3', 'oss', 'cos', 'obs', 'r2', 'b2', 'qiniu']);

export const CHUNK_MIN_MIB = 1;
export const CHUNK_MAX_MIB = 1024;
export const S3_MIN_CHUNK_MIB = 5;
export const PARALLEL_MIN = 1;
export const PARALLEL_MAX = 6;
export const PARALLEL_DEFAULT = 3;
export const TTL_MIN_HOURS = 1;
export const TTL_MAX_HOURS = 168;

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

export interface UploadOptionsDraft {
  chunk_size_mib: string;
  parallel_parts: string;
  session_ttl_hours: string;
  upload_mode: UploadModeDraft;
}

export interface PolicySettingsDraft {
  name: string;
  label: string;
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
  const text = raw.trim();
  if (!text) return {};
  if (!/^\d+(?:\.\d+)?$/.test(text)) {
    return { error: locale === 'en-US' ? 'Enter a non-negative number.' : '请输入非负数' };
  }
  const [whole, fraction = ''] = text.split('.');
  const factor = 10n ** BigInt(fraction.length);
  const total = BigInt(whole + fraction) * SIZE_UNITS[unit];
  if (total % factor !== 0n || total / factor > MAX_INT64) {
    return {
      error:
        locale === 'en-US'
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

function readOptionInt(opts: Record<string, unknown> | undefined, key: string): string {
  const raw = opts?.[key];
  if (typeof raw === 'number' && Number.isFinite(raw) && Number.isInteger(raw)) return String(raw);
  if (typeof raw === 'string' && /^\d+$/.test(raw.trim())) return raw.trim();
  return '';
}

function readUploadMode(opts: Record<string, unknown> | undefined): UploadModeDraft {
  const raw = opts?.upload_mode;
  return raw === 'auto' || raw === 'proxy' ? raw : '';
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

function readRestoredMode(
  restored: Record<string, unknown> | undefined,
  saved: Record<string, unknown> | undefined,
): UploadModeDraft {
  if (restored && Object.hasOwn(restored, 'upload_mode')) {
    return restored.upload_mode == null ? '' : readUploadMode(restored);
  }
  return readUploadMode(saved);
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
  const allowed = restored?.allowed_mime_types ?? policy?.allowed_mime_types ?? [];
  return {
    name: restored?.name ?? policy?.name ?? '',
    label: restored?.label ?? policy?.label ?? '',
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
  const en = locale === 'en-US';
  const errors: Record<string, string> = {};
  if (!draft.name.trim()) {
    errors.name = en ? 'Enter an internal policy name.' : '请填写策略内部名称';
  }
  if (!draft.label.trim()) {
    errors.label = en ? 'Enter a display name.' : '请填写显示名称';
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
          : `并行分片数需为 ${PARALLEL_MIN} 至 ${PARALLEL_MAX} 的整数`;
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
  return { errors, quotaBytes: quota.bytes, maxFileBytes: maxFile.bytes };
}

function hasSavedValue(saved: Record<string, unknown> | undefined, key: string) {
  return saved !== undefined && saved[key] !== undefined && saved[key] !== null;
}

export function buildUploadOptionsPayload(
  upload: UploadOptionsDraft,
  driver: StorageDriverDTO | undefined,
  savedOptions?: Record<string, unknown>,
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  const numericFields: Array<{
    key: 'chunk_size_mib' | 'parallel_parts' | 'session_ttl_hours';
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

  const hadSavedMode = hasSavedValue(savedOptions, 'upload_mode');
  if (!supportsDirectUpload(driver)) {
    if (hadSavedMode) out.upload_mode = null;
    return out;
  }
  const mode = upload.upload_mode;
  if (!mode) {
    if (hadSavedMode) out.upload_mode = null;
  } else if (!(hadSavedMode && savedOptions?.upload_mode === mode)) {
    out.upload_mode = mode;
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
  const options: Record<string, unknown> = {};
  const numericKeys: Array<{
    key: 'chunk_size_mib' | 'parallel_parts' | 'session_ttl_hours';
    min: number;
    max: number;
  }> = [
    { key: 'chunk_size_mib', min: CHUNK_MIN_MIB, max: CHUNK_MAX_MIB },
    { key: 'parallel_parts', min: PARALLEL_MIN, max: PARALLEL_MAX },
    { key: 'session_ttl_hours', min: TTL_MIN_HOURS, max: TTL_MAX_HOURS },
  ];
  for (const { key, min, max } of numericKeys) {
    const raw = draft.upload[key].trim();
    if (!raw) {
      if (hasSavedValue(savedOpts, key)) options[key] = null;
      continue;
    }
    const parsed = parseStrictInt(raw, min, max);
    options[key] = parsed ?? raw;
  }
  if (draft.upload.upload_mode) options.upload_mode = draft.upload.upload_mode;
  else if (hasSavedValue(savedOpts, 'upload_mode')) options.upload_mode = null;

  return {
    name: draft.name,
    label: draft.label,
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
  const en = locale === 'en-US';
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
  const en = locale === 'en-US';
  const configured = parseStrictInt(upload.parallel_parts, PARALLEL_MIN, PARALLEL_MAX);
  if (configured !== null) return String(configured);
  return en ? `${PARALLEL_DEFAULT} (default)` : `${PARALLEL_DEFAULT}（默认）`;
}

export function describeEffectiveTTL(upload: UploadOptionsDraft, locale: Locale) {
  const en = locale === 'en-US';
  const configured = parseStrictInt(upload.session_ttl_hours, TTL_MIN_HOURS, TTL_MAX_HOURS);
  if (configured !== null) {
    return en ? `${configured} ${configured === 1 ? 'hour' : 'hours'}` : `${configured} 小时`;
  }
  return en ? 'Follow site default' : '跟随站点';
}

export function describeEffectiveUploadMode(upload: UploadOptionsDraft, locale: Locale) {
  const en = locale === 'en-US';
  if (upload.upload_mode === 'proxy') return en ? 'Server proxy' : '服务端中转';
  return en ? 'Auto (direct when supported)' : '自动（支持时直传）';
}

export function formatPolicyUploadSummary(
  policy: AdminPolicy,
  driver: StorageDriverDTO | undefined,
  locale: Locale,
) {
  const en = locale === 'en-US';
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

const STEP2_FIELD_MAP: Record<string, string> = {
  name: 'name',
  label: 'label',
  quota_total_bytes: 'quota_total_bytes',
  max_file_size_bytes: 'max_file_size_bytes',
  prefix: 'prefix',
  allowed_mime_types: 'mime',
  mime: 'mime',
  enabled: 'enabled',
  is_default: 'is_default',
  group_ids: 'group_ids',
  chunk_size_mib: 'chunk_size_mib',
  'options.chunk_size_mib': 'chunk_size_mib',
  parallel_parts: 'parallel_parts',
  'options.parallel_parts': 'parallel_parts',
  session_ttl_hours: 'session_ttl_hours',
  'options.session_ttl_hours': 'session_ttl_hours',
  upload_mode: 'upload_mode',
  'options.upload_mode': 'upload_mode',
};

export function mapPolicyFieldErrorKey(
  key: string,
  driverFieldKeys: Set<string>,
): { step: 1 | 2; field: string } | null {
  const normalized = key.trim();
  if (STEP2_FIELD_MAP[normalized]) {
    return { step: 2, field: STEP2_FIELD_MAP[normalized] };
  }
  const stripped = normalized.startsWith('options.') ? normalized.slice(8) : normalized;
  if (STEP2_FIELD_MAP[stripped]) {
    return { step: 2, field: STEP2_FIELD_MAP[stripped] };
  }
  if (driverFieldKeys.has(stripped)) {
    return { step: 1, field: stripped };
  }
  return null;
}
