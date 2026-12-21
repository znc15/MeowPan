import type { AdminGroup, AdminPolicy, StorageDriverDTO } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import Select from '../../components/ui/Select';
import { isEnglish } from './adminTheme';
import { PagedFields } from './forms';
import { groupName } from './storageLabels';
import {
  CHUNK_MAX_MIB,
  CHUNK_MIN_MIB,
  DIR_RULE_TOKENS,
  DOWNLOAD_TTL_DEFAULT_SEC,
  DOWNLOAD_TTL_MAX_SEC,
  DOWNLOAD_TTL_MIN_SEC,
  FILE_RULE_TOKENS,
  PARALLEL_DEFAULT,
  PARALLEL_MAX,
  PARALLEL_MIN,
  QUOTA_WARN_DEFAULT,
  QUOTA_WARN_MAX,
  QUOTA_WARN_MIN,
  S3_MIN_CHUNK_MIB,
  SIZE_UNIT_LIST,
  THUMB_QUALITY_DEFAULT,
  THUMB_QUALITY_MAX,
  THUMB_QUALITY_MIN,
  THUMB_SIZE_DEFAULT,
  THUMB_SIZE_MAX,
  THUMB_SIZE_MIN,
  TTL_MAX_HOURS,
  TTL_MIN_HOURS,
  formatSiteChunkLabel,
  hasCustomUploadOptions,
  isS3CompatibleDriver,
  isUnderS3ChunkFloor,
  supportsDirectUpload,
  supportsMultipart,
  type ExtFilterMode,
  type PolicyEditorTab,
  type PolicySettingsDraft,
  type SizeUnit,
  type UploadOptionsDraft,
} from './storageOptions';

const unitOptions = Object.fromEntries(SIZE_UNIT_LIST.map((u) => [u, u]));

function InlineError({ id, message }: { id: string; message?: string }) {
  return message ? (
    <span id={id} className="adm-invalid" role="alert">
      {message}
    </span>
  ) : null;
}

export function ToggleRow({
  id,
  field,
  label,
  checked,
  disabled,
  onChange,
}: {
  id: string;
  field: string;
  label: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className={'storage-toggle-row' + (disabled ? ' is-disabled' : '')} data-field={field}>
      <span className="storage-toggle-label">{label}</span>
      <input
        id={id}
        type="checkbox"
        className="md-switch"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
    </label>
  );
}

function SizeControl({
  id,
  name,
  label,
  value,
  unit,
  error,
  en,
  required = true,
  placeholder,
  onValueChange,
  onUnitChange,
}: {
  id: string;
  name: string;
  label: string;
  value: string;
  unit: SizeUnit;
  error?: string;
  en: boolean;
  required?: boolean;
  placeholder?: string;
  onValueChange: (value: string) => void;
  onUnitChange: (unit: SizeUnit) => void;
}) {
  const errId = id + '-error';
  return (
    <div className={'adm-field' + (error ? ' invalid' : '')} data-field={name}>
      <label htmlFor={id}>{label + (required ? ' *' : '')}</label>
      <span className="adm-size">
        <input
          id={id}
          name={name}
          inputMode="decimal"
          maxLength={32}
          value={value}
          placeholder={placeholder}
          aria-invalid={!!error}
          aria-describedby={error ? errId : undefined}
          onChange={(e) => onValueChange(e.target.value)}
        />
        <Select
          name={'unit:' + name}
          label={label + (en ? ' unit' : '单位')}
          value={unit}
          options={unitOptions}
          onChange={(next) => onUnitChange(next as SizeUnit)}
        />
      </span>
      <InlineError id={errId} message={error} />
    </div>
  );
}

export default function StorageSettingsStep({
  tab,
  driver,
  policy,
  groups,
  draft,
  errors,
  locale,
  siteChunkBytes,
  siteParallelParts = PARALLEL_DEFAULT,
  onChange,
  onUploadChange,
  onResetUpload,
  onClearError,
}: {
  tab: Exclude<PolicyEditorTab, 'connection'>;
  driver: StorageDriverDTO;
  policy?: AdminPolicy;
  groups: AdminGroup[];
  draft: PolicySettingsDraft;
  errors: Record<string, string>;
  locale: Locale;
  siteChunkBytes?: string;
  siteParallelParts?: number;
  onChange: (patch: Partial<PolicySettingsDraft>) => void;
  onUploadChange: (patch: Partial<UploadOptionsDraft>) => void;
  onResetUpload: () => void;
  onClearError: (field: string) => void;
}) {
  const en = isEnglish(locale);
  const multipart = supportsMultipart(driver);
  const direct = supportsDirectUpload(driver);
  const s3 = isS3CompatibleDriver(driver.driver);
  const siteChunkLabel = formatSiteChunkLabel(siteChunkBytes, locale);
  const underS3Floor = isUnderS3ChunkFloor(draft.upload.chunk_size_mib, driver.driver);
  const customized = hasCustomUploadOptions(draft.upload, driver);

  const chunkPlaceholder = siteChunkLabel
    ? s3
      ? en
        ? `Follow site (${siteChunkLabel}, S3 min ${S3_MIN_CHUNK_MIB} MiB)`
        : `跟随站点（当前 ${siteChunkLabel}，S3 下限 ${S3_MIN_CHUNK_MIB} MiB）`
      : en
        ? `Follow site (${siteChunkLabel})`
        : `跟随站点（当前 ${siteChunkLabel}）`
    : s3
      ? en
        ? `Follow site (S3 min ${S3_MIN_CHUNK_MIB} MiB)`
        : `跟随站点（S3 下限 ${S3_MIN_CHUNK_MIB} MiB）`
      : en
        ? 'Follow site default'
        : '跟随站点';

  const uploadModeOptions = en
    ? {
        auto: 'Auto (direct when supported)',
        proxy: 'Server proxy',
      }
    : {
        auto: '自动（支持时直传）',
        proxy: '服务端中转',
      };

  const extFilterOptions: Record<ExtFilterMode, string> = en
    ? { '': 'Unlimited', allow: 'Allow only', deny: 'Deny' }
    : { '': '不限', allow: '仅允许', deny: '禁止' };

  function toggleGroup(id: string, checked: boolean) {
    const next = checked
      ? draft.group_ids.includes(id)
        ? draft.group_ids
        : [...draft.group_ids, id]
      : draft.group_ids.filter((item) => item !== id);
    onChange({ group_ids: next });
    onClearError('group_ids');
  }

  function appendDirToken(token: string) {
    const cur = draft.upload.dir_name_rule.trim();
    const next = cur ? (cur.endsWith('/') ? cur + token : `${cur}/${token}`) : token;
    onUploadChange({ dir_name_rule: next });
    onClearError('dir_name_rule');
  }

  function appendFileToken(token: string) {
    const cur = draft.upload.file_name_rule.trim();
    const next = !cur
      ? token
      : token === '{ext}' && !cur.endsWith('.')
        ? `${cur}.${token}`
        : `${cur}${token}`;
    onUploadChange({ file_name_rule: next });
    onClearError('file_name_rule');
  }

  if (tab === 'upload') {
    const showExtList =
      draft.upload.ext_filter_mode !== '' || !!draft.upload.ext_filter_list.trim();
    return (
      <div className="storage-settings">
        <section className="storage-section" aria-labelledby="storage-sec-naming">
          <div className="storage-section-head">
            <h3 id="storage-sec-naming">{en ? 'Path & naming' : '路径与命名规则'}</h3>
          </div>
          <div className="adm-form storage-form-grid">
            <div
              className={'adm-field wide' + (errors.prefix ? ' invalid' : '')}
              data-field="prefix"
            >
              <label htmlFor="storage-prefix">{en ? 'Path prefix' : '路径前缀'}</label>
              <input
                id="storage-prefix"
                name="prefix"
                value={draft.prefix}
                placeholder="meowpan/"
                aria-invalid={!!errors.prefix}
                aria-describedby={errors.prefix ? 'storage-prefix-error' : undefined}
                onChange={(e) => {
                  onChange({ prefix: e.target.value });
                  onClearError('prefix');
                }}
              />
              <InlineError id="storage-prefix-error" message={errors.prefix} />
            </div>

            <div
              className={'adm-field' + (errors.dir_name_rule ? ' invalid' : '')}
              data-field="dir_name_rule"
            >
              <label htmlFor="storage-dir_name_rule">
                {en ? 'Directory naming rule' : '目录命名规则'}
              </label>
              <input
                id="storage-dir_name_rule"
                name="dir_name_rule"
                value={draft.upload.dir_name_rule}
                placeholder="u/{uid}/{year}/{month}"
                aria-invalid={!!errors.dir_name_rule}
                aria-describedby={errors.dir_name_rule ? 'storage-dir_name_rule-error' : undefined}
                onChange={(e) => {
                  onUploadChange({ dir_name_rule: e.target.value });
                  onClearError('dir_name_rule');
                }}
              />
              <div className="storage-token-row">
                {DIR_RULE_TOKENS.map((token) => (
                  <button
                    key={token}
                    type="button"
                    className="storage-token-chip"
                    onClick={() => appendDirToken(token)}
                  >
                    {token}
                  </button>
                ))}
              </div>
              <InlineError id="storage-dir_name_rule-error" message={errors.dir_name_rule} />
            </div>

            <div
              className={'adm-field' + (errors.file_name_rule ? ' invalid' : '')}
              data-field="file_name_rule"
            >
              <label htmlFor="storage-file_name_rule">
                {en ? 'File naming rule' : '文件命名规则'}
              </label>
              <input
                id="storage-file_name_rule"
                name="file_name_rule"
                value={draft.upload.file_name_rule}
                placeholder="{uuid}.{ext}"
                aria-invalid={!!errors.file_name_rule}
                aria-describedby={
                  errors.file_name_rule ? 'storage-file_name_rule-error' : undefined
                }
                onChange={(e) => {
                  onUploadChange({ file_name_rule: e.target.value });
                  onClearError('file_name_rule');
                }}
              />
              <div className="storage-token-row">
                {FILE_RULE_TOKENS.map((token) => (
                  <button
                    key={token}
                    type="button"
                    className="storage-token-chip"
                    onClick={() => appendFileToken(token)}
                  >
                    {token}
                  </button>
                ))}
              </div>
              <InlineError id="storage-file_name_rule-error" message={errors.file_name_rule} />
            </div>
          </div>

          <div className="storage-toggle-list">
            <ToggleRow
              id="storage-auto_rename"
              field="auto_rename"
              label={en ? 'Auto-rename duplicate file names' : '同名文件自动重命名'}
              checked={draft.upload.auto_rename}
              onChange={(auto_rename) => onUploadChange({ auto_rename })}
            />
          </div>
        </section>

        <section className="storage-section mp-hairline-t" aria-labelledby="storage-sec-limits">
          <div className="storage-section-head">
            <h3 id="storage-sec-limits">{en ? 'Capacity & file filtering' : '容量与文件过滤'}</h3>
          </div>
          <div className="adm-form storage-form-grid">
            <SizeControl
              id="storage-quota_total_bytes"
              name="quota_total_bytes"
              label={en ? 'Capacity limit' : '容量上限'}
              value={draft.quotaValue}
              unit={draft.quotaUnit}
              error={errors.quota_total_bytes}
              en={en}
              onValueChange={(quotaValue) => {
                onChange({ quotaValue });
                onClearError('quota_total_bytes');
              }}
              onUnitChange={(quotaUnit) => {
                onChange({ quotaUnit });
                onClearError('quota_total_bytes');
              }}
            />

            <SizeControl
              id="storage-max_file_size_bytes"
              name="max_file_size_bytes"
              label={en ? 'Max file size' : '单文件上限'}
              value={draft.maxFileValue}
              unit={draft.maxFileUnit}
              error={errors.max_file_size_bytes}
              en={en}
              onValueChange={(maxFileValue) => {
                onChange({ maxFileValue });
                onClearError('max_file_size_bytes');
              }}
              onUnitChange={(maxFileUnit) => {
                onChange({ maxFileUnit });
                onClearError('max_file_size_bytes');
              }}
            />

            <SizeControl
              id="storage-min_file_size_bytes"
              name="min_file_size_bytes"
              label={en ? 'Min file size' : '最小文件大小'}
              value={draft.upload.min_file_size_value}
              unit={draft.upload.min_file_size_unit}
              error={errors.min_file_size_bytes}
              en={en}
              required={false}
              placeholder={en ? 'No minimum' : '不限'}
              onValueChange={(min_file_size_value) => {
                onUploadChange({ min_file_size_value });
                onClearError('min_file_size_bytes');
              }}
              onUnitChange={(min_file_size_unit) => {
                onUploadChange({ min_file_size_unit });
                onClearError('min_file_size_bytes');
              }}
            />

            <div
              className={'adm-field' + (errors.ext_filter_mode ? ' invalid' : '')}
              data-field="ext_filter_mode"
            >
              <label htmlFor="storage-ext_filter_mode">
                {en ? 'Extension filter' : '扩展名过滤'}
              </label>
              <Select
                id="storage-ext_filter_mode"
                name="ext_filter_mode"
                label={en ? 'Extension filter' : '扩展名过滤'}
                value={draft.upload.ext_filter_mode}
                options={extFilterOptions}
                onChange={(next) => {
                  onUploadChange({ ext_filter_mode: next as ExtFilterMode });
                  onClearError('ext_filter_mode');
                  onClearError('ext_filter_list');
                }}
              />
              <InlineError id="storage-ext_filter_mode-error" message={errors.ext_filter_mode} />
            </div>

            {showExtList && (
              <div
                className={'adm-field wide' + (errors.ext_filter_list ? ' invalid' : '')}
                data-field="ext_filter_list"
              >
                <label htmlFor="storage-ext_filter_list">
                  {en ? 'Extension list' : '扩展名列表'}
                </label>
                <input
                  id="storage-ext_filter_list"
                  name="ext_filter_list"
                  value={draft.upload.ext_filter_list}
                  placeholder={en ? 'e.g. jpg, png, pdf, mp4' : '例如 jpg, png, pdf, mp4'}
                  aria-invalid={!!errors.ext_filter_list}
                  aria-describedby={
                    errors.ext_filter_list ? 'storage-ext_filter_list-error' : undefined
                  }
                  onChange={(e) => {
                    onUploadChange({ ext_filter_list: e.target.value });
                    onClearError('ext_filter_list');
                  }}
                />
                <InlineError id="storage-ext_filter_list-error" message={errors.ext_filter_list} />
              </div>
            )}

            <div className={'adm-field wide' + (errors.mime ? ' invalid' : '')} data-field="mime">
              <label htmlFor="storage-mime">{en ? 'Allowed MIME types' : '允许的 MIME 类型'}</label>
              <input
                id="storage-mime"
                name="mime"
                value={draft.mime}
                placeholder={en ? 'e.g. image/*, text/plain' : '例如 image/*, text/plain'}
                aria-invalid={!!errors.mime}
                aria-describedby={errors.mime ? 'storage-mime-error' : undefined}
                onChange={(e) => {
                  onChange({ mime: e.target.value });
                  onClearError('mime');
                }}
              />
              <InlineError id="storage-mime-error" message={errors.mime} />
            </div>
          </div>
        </section>

        <section className="storage-section mp-hairline-t" aria-labelledby="storage-sec-upload">
          <div className="storage-section-head mp-split">
            <h3 id="storage-sec-upload">{en ? 'Upload & transfer' : '上传与传输'}</h3>
            {customized && (
              <button
                type="button"
                className="adm-link"
                id="storage-reset-upload"
                onClick={onResetUpload}
              >
                {en ? 'Reset defaults' : '恢复默认'}
              </button>
            )}
          </div>
          <div className="adm-form storage-form-grid">
            {multipart && (
              <div
                className={'adm-field' + (errors.chunk_size_mib ? ' invalid' : '')}
                data-field="chunk_size_mib"
              >
                <label htmlFor="storage-chunk_size_mib">
                  {en ? 'Chunk size (MiB)' : '分片大小（MiB）'}
                </label>
                <input
                  id="storage-chunk_size_mib"
                  name="chunk_size_mib"
                  type="text"
                  inputMode="numeric"
                  min={CHUNK_MIN_MIB}
                  max={CHUNK_MAX_MIB}
                  autoComplete="off"
                  value={draft.upload.chunk_size_mib}
                  placeholder={chunkPlaceholder}
                  aria-invalid={!!errors.chunk_size_mib}
                  aria-describedby={
                    errors.chunk_size_mib
                      ? 'storage-chunk_size_mib-error'
                      : underS3Floor
                        ? 'storage-chunk_size_mib-hint'
                        : undefined
                  }
                  onChange={(e) => {
                    onUploadChange({ chunk_size_mib: e.target.value });
                    onClearError('chunk_size_mib');
                  }}
                />
                {errors.chunk_size_mib ? (
                  <InlineError id="storage-chunk_size_mib-error" message={errors.chunk_size_mib} />
                ) : underS3Floor ? (
                  <small id="storage-chunk_size_mib-hint" className="storage-field-note">
                    {en
                      ? `Below ${S3_MIN_CHUNK_MIB} MiB: S3-compatible uploads use ${S3_MIN_CHUNK_MIB} MiB minimum.`
                      : `低于 ${S3_MIN_CHUNK_MIB} MiB，S3 兼容实际按 ${S3_MIN_CHUNK_MIB} MiB 下限分片`}
                  </small>
                ) : null}
              </div>
            )}

            {multipart && (
              <div
                className={'adm-field' + (errors.parallel_parts ? ' invalid' : '')}
                data-field="parallel_parts"
              >
                <label htmlFor="storage-parallel_parts">
                  {en ? 'Parallel upload threads' : '上传并发线程数'}
                </label>
                <input
                  id="storage-parallel_parts"
                  name="parallel_parts"
                  type="text"
                  inputMode="numeric"
                  min={PARALLEL_MIN}
                  max={PARALLEL_MAX}
                  autoComplete="off"
                  value={draft.upload.parallel_parts}
                  placeholder={
                    en
                      ? `Follow site (${siteParallelParts} threads)`
                      : `跟随站点（当前 ${siteParallelParts} 线程）`
                  }
                  aria-invalid={!!errors.parallel_parts}
                  aria-describedby={
                    errors.parallel_parts ? 'storage-parallel_parts-error' : undefined
                  }
                  onChange={(e) => {
                    onUploadChange({ parallel_parts: e.target.value });
                    onClearError('parallel_parts');
                  }}
                />
                <InlineError id="storage-parallel_parts-error" message={errors.parallel_parts} />
              </div>
            )}

            <div
              className={'adm-field' + (errors.session_ttl_hours ? ' invalid' : '')}
              data-field="session_ttl_hours"
            >
              <label htmlFor="storage-session_ttl_hours">
                {en ? 'Upload session TTL (hours)' : '会话有效期（小时）'}
              </label>
              <input
                id="storage-session_ttl_hours"
                name="session_ttl_hours"
                type="text"
                inputMode="numeric"
                min={TTL_MIN_HOURS}
                max={TTL_MAX_HOURS}
                autoComplete="off"
                value={draft.upload.session_ttl_hours}
                placeholder={en ? 'Follow site default' : '跟随站点'}
                aria-invalid={!!errors.session_ttl_hours}
                aria-describedby={
                  errors.session_ttl_hours ? 'storage-session_ttl_hours-error' : undefined
                }
                onChange={(e) => {
                  onUploadChange({ session_ttl_hours: e.target.value });
                  onClearError('session_ttl_hours');
                }}
              />
              <InlineError
                id="storage-session_ttl_hours-error"
                message={errors.session_ttl_hours}
              />
            </div>

            {direct && (
              <div
                className={'adm-field' + (errors.upload_mode ? ' invalid' : '')}
                data-field="upload_mode"
              >
                <label htmlFor="storage-upload_mode">{en ? 'Upload mode' : '上传方式'}</label>
                <Select
                  id="storage-upload_mode"
                  name="upload_mode"
                  label={en ? 'Upload mode' : '上传方式'}
                  value={draft.upload.upload_mode || 'auto'}
                  options={uploadModeOptions}
                  onChange={(next) => {
                    onUploadChange({ upload_mode: next === 'proxy' ? 'proxy' : '' });
                    onClearError('upload_mode');
                  }}
                />
                <InlineError id="storage-upload_mode-error" message={errors.upload_mode} />
              </div>
            )}
          </div>

          <div className="storage-toggle-list">
            <ToggleRow
              id="storage-verify_checksum"
              field="verify_checksum"
              label={en ? 'Verify file checksum on upload' : '上传完成校验文件哈希'}
              checked={draft.upload.verify_checksum}
              onChange={(verify_checksum) => onUploadChange({ verify_checksum })}
            />
          </div>
        </section>
      </div>
    );
  }

  if (tab === 'download') {
    return (
      <div className="storage-settings">
        <section className="storage-section" aria-labelledby="storage-sec-cdn">
          <div className="storage-section-head">
            <h3 id="storage-sec-cdn">{en ? 'CDN & signed URLs' : 'CDN 与下载链接'}</h3>
          </div>
          <div className="adm-form storage-form-grid">
            <div
              className={'adm-field' + (errors.custom_domain ? ' invalid' : '')}
              data-field="custom_domain"
            >
              <label htmlFor="storage-custom_domain">
                {en ? 'Custom CDN domain' : '自定义 CDN 域名'}
              </label>
              <input
                id="storage-custom_domain"
                name="custom_domain"
                type="url"
                value={draft.upload.custom_domain}
                placeholder="https://cdn.example.com"
                aria-invalid={!!errors.custom_domain}
                aria-describedby={errors.custom_domain ? 'storage-custom_domain-error' : undefined}
                onChange={(e) => {
                  onUploadChange({ custom_domain: e.target.value });
                  onClearError('custom_domain');
                }}
              />
              <InlineError id="storage-custom_domain-error" message={errors.custom_domain} />
            </div>

            <div
              className={'adm-field' + (errors.download_url_ttl_sec ? ' invalid' : '')}
              data-field="download_url_ttl_sec"
            >
              <label htmlFor="storage-download_url_ttl_sec">
                {en ? 'Download signature TTL (seconds)' : '下载签名有效期（秒）'}
              </label>
              <input
                id="storage-download_url_ttl_sec"
                name="download_url_ttl_sec"
                type="text"
                inputMode="numeric"
                min={DOWNLOAD_TTL_MIN_SEC}
                max={DOWNLOAD_TTL_MAX_SEC}
                autoComplete="off"
                value={draft.upload.download_url_ttl_sec}
                placeholder={
                  en ? `Default ${DOWNLOAD_TTL_DEFAULT_SEC}` : `默认 ${DOWNLOAD_TTL_DEFAULT_SEC}`
                }
                aria-invalid={!!errors.download_url_ttl_sec}
                aria-describedby={
                  errors.download_url_ttl_sec ? 'storage-download_url_ttl_sec-error' : undefined
                }
                onChange={(e) => {
                  onUploadChange({ download_url_ttl_sec: e.target.value });
                  onClearError('download_url_ttl_sec');
                }}
              />
              <InlineError
                id="storage-download_url_ttl_sec-error"
                message={errors.download_url_ttl_sec}
              />
            </div>
          </div>

          <div className="storage-toggle-list">
            <ToggleRow
              id="storage-is_private"
              field="is_private"
              label={en ? 'Private bucket (signed URLs)' : '私有存储空间'}
              checked={draft.upload.is_private}
              onChange={(is_private) => onUploadChange({ is_private })}
            />
            <ToggleRow
              id="storage-download_proxy"
              field="download_proxy"
              label={en ? 'Proxy downloads through server' : '通过服务端代理下载'}
              checked={draft.upload.download_proxy}
              onChange={(download_proxy) => onUploadChange({ download_proxy })}
            />
            <ToggleRow
              id="storage-force_download"
              field="force_download"
              label={en ? 'Force attachment download' : '强制浏览器附件下载'}
              checked={draft.upload.force_download}
              onChange={(force_download) => onUploadChange({ force_download })}
            />
            <ToggleRow
              id="storage-enable_direct_link"
              field="enable_direct_link"
              label={en ? 'Allow direct links' : '允许生成外链直链'}
              checked={draft.upload.enable_direct_link}
              onChange={(enable_direct_link) => onUploadChange({ enable_direct_link })}
            />
          </div>
        </section>
      </div>
    );
  }

  if (tab === 'media') {
    return (
      <div className="storage-settings">
        <section className="storage-section" aria-labelledby="storage-sec-thumb">
          <div className="storage-section-head">
            <h3 id="storage-sec-thumb">{en ? 'Thumbnails & metadata' : '缩略图与媒体解析'}</h3>
          </div>

          <div className="storage-toggle-list">
            <ToggleRow
              id="storage-thumb_enabled"
              field="thumb_enabled"
              label={en ? 'Enable thumbnails' : '启用缩略图生成'}
              checked={draft.upload.thumb_enabled}
              onChange={(thumb_enabled) => onUploadChange({ thumb_enabled })}
            />
          </div>

          <div className="adm-form storage-form-grid">
            <div
              className={'adm-field' + (errors.thumb_max_size ? ' invalid' : '')}
              data-field="thumb_max_size"
            >
              <label htmlFor="storage-thumb_max_size">
                {en ? 'Max thumbnail dimension (px)' : '缩略图最大边长（px）'}
              </label>
              <input
                id="storage-thumb_max_size"
                name="thumb_max_size"
                type="text"
                inputMode="numeric"
                min={THUMB_SIZE_MIN}
                max={THUMB_SIZE_MAX}
                autoComplete="off"
                disabled={!draft.upload.thumb_enabled}
                value={draft.upload.thumb_max_size}
                placeholder={en ? `Default ${THUMB_SIZE_DEFAULT}` : `默认 ${THUMB_SIZE_DEFAULT}`}
                aria-invalid={!!errors.thumb_max_size}
                aria-describedby={
                  errors.thumb_max_size ? 'storage-thumb_max_size-error' : undefined
                }
                onChange={(e) => {
                  onUploadChange({ thumb_max_size: e.target.value });
                  onClearError('thumb_max_size');
                }}
              />
              <InlineError id="storage-thumb_max_size-error" message={errors.thumb_max_size} />
            </div>

            <div
              className={'adm-field' + (errors.thumb_quality ? ' invalid' : '')}
              data-field="thumb_quality"
            >
              <label htmlFor="storage-thumb_quality">
                {en ? 'Thumbnail JPEG quality (40-95)' : '缩略图 JPEG 质量（40-95）'}
              </label>
              <input
                id="storage-thumb_quality"
                name="thumb_quality"
                type="text"
                inputMode="numeric"
                min={THUMB_QUALITY_MIN}
                max={THUMB_QUALITY_MAX}
                autoComplete="off"
                disabled={!draft.upload.thumb_enabled}
                value={draft.upload.thumb_quality}
                placeholder={
                  en ? `Default ${THUMB_QUALITY_DEFAULT}` : `默认 ${THUMB_QUALITY_DEFAULT}`
                }
                aria-invalid={!!errors.thumb_quality}
                aria-describedby={errors.thumb_quality ? 'storage-thumb_quality-error' : undefined}
                onChange={(e) => {
                  onUploadChange({ thumb_quality: e.target.value });
                  onClearError('thumb_quality');
                }}
              />
              <InlineError id="storage-thumb_quality-error" message={errors.thumb_quality} />
            </div>
          </div>

          <div className="storage-toggle-list">
            <ToggleRow
              id="storage-extract_media_meta"
              field="extract_media_meta"
              label={en ? 'Extract media metadata' : '提取音视频与图片元数据'}
              checked={draft.upload.extract_media_meta}
              onChange={(extract_media_meta) => onUploadChange({ extract_media_meta })}
            />
          </div>
        </section>

        <section className="storage-section mp-hairline-t" aria-labelledby="storage-sec-maint">
          <div className="storage-section-head">
            <h3 id="storage-sec-maint">{en ? 'Quota & object cleanup' : '配额告警与对象清理'}</h3>
          </div>
          <div className="adm-form storage-form-grid">
            <div
              className={'adm-field' + (errors.quota_warn_percent ? ' invalid' : '')}
              data-field="quota_warn_percent"
            >
              <label htmlFor="storage-quota_warn_percent">
                {en ? 'Quota warning threshold (%)' : '容量告警阈值（%）'}
              </label>
              <input
                id="storage-quota_warn_percent"
                name="quota_warn_percent"
                type="text"
                inputMode="numeric"
                min={QUOTA_WARN_MIN}
                max={QUOTA_WARN_MAX}
                autoComplete="off"
                value={draft.upload.quota_warn_percent}
                placeholder={en ? `Default ${QUOTA_WARN_DEFAULT}` : `默认 ${QUOTA_WARN_DEFAULT}`}
                aria-invalid={!!errors.quota_warn_percent}
                aria-describedby={
                  errors.quota_warn_percent ? 'storage-quota_warn_percent-error' : undefined
                }
                onChange={(e) => {
                  onUploadChange({ quota_warn_percent: e.target.value });
                  onClearError('quota_warn_percent');
                }}
              />
              <InlineError
                id="storage-quota_warn_percent-error"
                message={errors.quota_warn_percent}
              />
            </div>
          </div>

          <div className="storage-toggle-list">
            <ToggleRow
              id="storage-delete_remote_on_purge"
              field="delete_remote_on_purge"
              label={en ? 'Delete remote object on purge' : '彻底删除时同步清理远端对象'}
              checked={draft.upload.delete_remote_on_purge}
              onChange={(delete_remote_on_purge) => onUploadChange({ delete_remote_on_purge })}
            />
          </div>
        </section>
      </div>
    );
  }

  return (
    <div className="storage-settings">
      <section className="storage-section" aria-labelledby="storage-sec-status">
        <div className="storage-section-head">
          <h3 id="storage-sec-status">{en ? 'Policy status' : '策略状态'}</h3>
        </div>
        <div className="storage-toggle-list">
          <ToggleRow
            id="storage-enabled-toggle"
            field="enabled"
            label={en ? 'Enable storage policy' : '启用此存储策略'}
            checked={draft.enabled}
            disabled={policy?.is_default}
            onChange={(checked) => {
              onChange({ enabled: checked, ...(checked ? {} : { is_default: false }) });
              onClearError('enabled');
            }}
          />
          <ToggleRow
            id="storage-default-toggle"
            field="is_default"
            label={en ? 'Set as site default policy' : '设为默认策略'}
            checked={draft.is_default}
            disabled={!draft.enabled || policy?.is_default}
            onChange={(is_default) => {
              onChange({ is_default });
              onClearError('is_default');
            }}
          />
        </div>
        {errors.enabled && <InlineError id="storage-enabled-error" message={errors.enabled} />}
      </section>

      <section className="storage-section mp-hairline-t" aria-labelledby="storage-sec-groups">
        <div className="storage-section-head">
          <h3 id="storage-sec-groups">
            {en ? 'Default policy for user groups' : '设为以下用户组的默认策略'}
          </h3>
        </div>
        <div className="storage-groups-block" data-field="group_ids">
          <div className="storage-group-grid">
            <PagedFields>
              {groups.map((g) => {
                const locked = policy?.id === g.default_policy_id;
                return (
                  <label className="adm-check storage-group-item" key={g.id}>
                    <input
                      className="md-checkbox"
                      type="checkbox"
                      name="group"
                      value={g.id}
                      checked={locked || draft.group_ids.includes(g.id)}
                      disabled={!draft.enabled || locked}
                      onChange={(e) => toggleGroup(g.id, e.target.checked)}
                    />
                    <span>{groupName(g, en)}</span>
                  </label>
                );
              })}
            </PagedFields>
          </div>
          <InlineError id="storage-group_ids-error" message={errors.group_ids} />
        </div>
      </section>
    </div>
  );
}
