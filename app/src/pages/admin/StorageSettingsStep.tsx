import type { ComponentType } from 'react';
import type { AdminGroup, AdminPolicy, StorageDriverDTO } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import Select from '../../components/ui/Select';
import { PagedFields } from './forms';
import { groupName } from './storageLabels';
import {
  CHUNK_MAX_MIB,
  CHUNK_MIN_MIB,
  PARALLEL_DEFAULT,
  PARALLEL_MAX,
  PARALLEL_MIN,
  S3_MIN_CHUNK_MIB,
  SIZE_UNIT_LIST,
  TTL_MAX_HOURS,
  TTL_MIN_HOURS,
  formatSiteChunkLabel,
  hasCustomUploadOptions,
  isS3CompatibleDriver,
  isUnderS3ChunkFloor,
  supportsDirectUpload,
  supportsMultipart,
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

function SizeControl({
  id,
  name,
  label,
  value,
  unit,
  error,
  en,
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
  onValueChange: (value: string) => void;
  onUnitChange: (unit: SizeUnit) => void;
}) {
  const errId = id + '-error';
  return (
    <div className={'adm-field' + (error ? ' invalid' : '')} data-field={name}>
      <label htmlFor={id}>{label + ' *'}</label>
      <span className="adm-size">
        <input
          id={id}
          name={name}
          inputMode="decimal"
          maxLength={32}
          value={value}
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
  driver,
  policy,
  groups,
  draft,
  errors,
  locale,
  siteChunkBytes,
  DriverMark,
  onChange,
  onUploadChange,
  onResetUpload,
  onClearError,
}: {
  driver: StorageDriverDTO;
  policy?: AdminPolicy;
  groups: AdminGroup[];
  draft: PolicySettingsDraft;
  errors: Record<string, string>;
  locale: Locale;
  siteChunkBytes?: string;
  DriverMark: ComponentType<{ driver: string }>;
  onChange: (patch: Partial<PolicySettingsDraft>) => void;
  onUploadChange: (patch: Partial<UploadOptionsDraft>) => void;
  onResetUpload: () => void;
  onClearError: (field: string) => void;
}) {
  const en = locale === 'en-US';
  const multipart = supportsMultipart(driver);
  const direct = supportsDirectUpload(driver);
  const s3 = isS3CompatibleDriver(driver.driver);
  const siteChunkLabel = formatSiteChunkLabel(siteChunkBytes, locale);
  const underS3Floor = isUnderS3ChunkFloor(draft.upload.chunk_size_mib, driver.driver);
  const customized = hasCustomUploadOptions(draft.upload, driver);
  const badges = [
    driver.capabilities?.multipart && (en ? 'Multipart' : '分片'),
    driver.capabilities?.range && 'Range',
    driver.capabilities?.presign && (en ? 'Direct upload' : '直传'),
    driver.oauth_supported && 'OAuth',
  ].filter(Boolean);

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

  function toggleGroup(id: string, checked: boolean) {
    const next = checked
      ? draft.group_ids.includes(id)
        ? draft.group_ids
        : [...draft.group_ids, id]
      : draft.group_ids.filter((item) => item !== id);
    onChange({ group_ids: next });
    onClearError('group_ids');
  }

  return (
    <div className="storage-settings">
      <div className="storage-step-driver mp-split">
        <span className="adm-row">
          <DriverMark driver={driver.driver} />
          <strong>{driver.name}</strong>
        </span>
        <span className="adm-row">
          {badges.map((label) => (
            <span key={String(label)} className="mp-pill md-container">
              {label}
            </span>
          ))}
        </span>
      </div>

      <section className="storage-section" aria-labelledby="storage-sec-basic">
        <div className="storage-section-head">
          <h3 id="storage-sec-basic">{en ? 'Policy & limits' : '基础信息与容量'}</h3>
        </div>
        <div className="adm-form storage-form-grid">
          <div className={'adm-field' + (errors.name ? ' invalid' : '')} data-field="name">
            <label htmlFor="storage-name">
              {(en ? 'Internal policy name' : '策略内部名称') + ' *'}
            </label>
            <input
              id="storage-name"
              name="name"
              value={draft.name}
              aria-invalid={!!errors.name}
              aria-describedby={errors.name ? 'storage-name-error' : undefined}
              onChange={(e) => {
                onChange({ name: e.target.value });
                onClearError('name');
              }}
            />
            <InlineError id="storage-name-error" message={errors.name} />
          </div>

          <div className={'adm-field' + (errors.label ? ' invalid' : '')} data-field="label">
            <label htmlFor="storage-label">{(en ? 'Display name' : '显示名称') + ' *'}</label>
            <input
              id="storage-label"
              name="label"
              value={draft.label}
              aria-invalid={!!errors.label}
              aria-describedby={errors.label ? 'storage-label-error' : undefined}
              onChange={(e) => {
                onChange({ label: e.target.value });
                onClearError('label');
              }}
            />
            <InlineError id="storage-label-error" message={errors.label} />
          </div>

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

          <div className={'adm-field' + (errors.prefix ? ' invalid' : '')} data-field="prefix">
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

          <div className={'adm-field' + (errors.mime ? ' invalid' : '')} data-field="mime">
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
              <label htmlFor="storage-parallel_parts">{en ? 'Parallel parts' : '并行分片数'}</label>
              <input
                id="storage-parallel_parts"
                name="parallel_parts"
                type="text"
                inputMode="numeric"
                min={PARALLEL_MIN}
                max={PARALLEL_MAX}
                autoComplete="off"
                value={draft.upload.parallel_parts}
                placeholder={en ? `Default ${PARALLEL_DEFAULT}` : `默认 ${PARALLEL_DEFAULT}`}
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
            <InlineError id="storage-session_ttl_hours-error" message={errors.session_ttl_hours} />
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
      </section>

      <section className="storage-section mp-hairline-t" aria-labelledby="storage-sec-status">
        <div className="storage-section-head">
          <h3 id="storage-sec-status">{en ? 'Status & default groups' : '启停与用户组'}</h3>
        </div>
        <div className="adm-form storage-form-grid">
          <label className="adm-check" data-field="enabled">
            <input
              id="storage-enabled-toggle"
              type="checkbox"
              className="md-switch"
              checked={draft.enabled}
              disabled={policy?.is_default}
              onChange={(e) => {
                const checked = e.target.checked;
                onChange({ enabled: checked, ...(checked ? {} : { is_default: false }) });
                onClearError('enabled');
              }}
            />
            {en ? 'Enable now' : '立即启用'}
          </label>
          <label className="adm-check" data-field="is_default">
            <input
              id="storage-default-toggle"
              type="checkbox"
              className="md-switch"
              disabled={!draft.enabled || policy?.is_default}
              checked={draft.is_default}
              onChange={(e) => {
                onChange({ is_default: e.target.checked });
                onClearError('is_default');
              }}
            />
            {en ? 'Set as default' : '设为默认策略'}
          </label>
          {errors.enabled && (
            <div className="wide">
              <InlineError id="storage-enabled-error" message={errors.enabled} />
            </div>
          )}
          <div className="wide storage-groups-block" data-field="group_ids">
            <span className="storage-groups-label">
              {en ? 'Use as default for these groups' : '设为以下用户组的默认策略'}
            </span>
            <div className="adm-row">
              <PagedFields>
                {groups.map((g) => {
                  const locked = policy?.id === g.default_policy_id;
                  return (
                    <label className="adm-check md-container-low rounded-xl p-3" key={g.id}>
                      <input
                        className="md-checkbox"
                        type="checkbox"
                        name="group"
                        value={g.id}
                        checked={locked || draft.group_ids.includes(g.id)}
                        disabled={!draft.enabled || locked}
                        onChange={(e) => toggleGroup(g.id, e.target.checked)}
                      />
                      {groupName(g, en)}
                    </label>
                  );
                })}
              </PagedFields>
            </div>
            <InlineError id="storage-group_ids-error" message={errors.group_ids} />
          </div>
        </div>
      </section>
    </div>
  );
}
