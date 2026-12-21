import { ApiError, type AdminGroup, type DriverField, type StorageDriverDTO } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import { driverName, formatError } from '../../lib/i18n/errors';
import { isEnglish } from './adminTheme';

const fieldLabelsZh: Record<string, string> = {
  name: '策略内部名称',
  label: '显示名称',
  remark: '存储备注',
  quota_total_bytes: '容量上限',
  max_file_size_bytes: '单文件上限',
  min_file_size_bytes: '最小文件大小',
  prefix: '路径前缀',
  dir_name_rule: '目录命名规则',
  file_name_rule: '文件命名规则',
  auto_rename: '同名自动重命名',
  ext_filter_mode: '扩展名过滤模式',
  ext_filter_list: '扩展名列表',
  allowed_mime_types: '允许的 MIME 类型',
  mime: '允许的 MIME 类型',
  chunk_size_mib: '分片大小（MiB）',
  parallel_parts: '上传并发线程数',
  session_ttl_hours: '会话有效期（小时）',
  upload_mode: '上传方式',
  verify_checksum: '上传校验文件哈希',
  custom_domain: '自定义 CDN 域名',
  download_proxy: '服务端代理下载',
  force_download: '强制附件下载',
  is_private: '私有存储空间',
  download_url_ttl_sec: '下载签名有效期（秒）',
  enable_direct_link: '允许生成直链',
  thumb_enabled: '启用缩略图',
  thumb_max_size: '缩略图最大尺寸',
  thumb_quality: '缩略图质量',
  extract_media_meta: '提取媒体元数据',
  quota_warn_percent: '容量告警阈值',
  delete_remote_on_purge: '清理时删除远端对象',
  group_ids: '默认用户组',
  enabled: '启用状态',
  is_default: '默认策略',
};

const fieldLabelsEn: Record<string, string> = {
  name: 'Internal policy name',
  label: 'Display name',
  remark: 'Storage remark',
  quota_total_bytes: 'Capacity limit',
  max_file_size_bytes: 'Max file size',
  min_file_size_bytes: 'Min file size',
  prefix: 'Path prefix',
  dir_name_rule: 'Directory naming rule',
  file_name_rule: 'File naming rule',
  auto_rename: 'Auto-rename conflicts',
  ext_filter_mode: 'Extension filter mode',
  ext_filter_list: 'Extension list',
  allowed_mime_types: 'Allowed MIME types',
  mime: 'Allowed MIME types',
  chunk_size_mib: 'Chunk size (MiB)',
  parallel_parts: 'Parallel upload threads',
  session_ttl_hours: 'Upload session TTL (hours)',
  upload_mode: 'Upload mode',
  verify_checksum: 'Verify upload checksum',
  custom_domain: 'Custom CDN domain',
  download_proxy: 'Proxy download via server',
  force_download: 'Force attachment download',
  is_private: 'Private bucket',
  download_url_ttl_sec: 'Download URL TTL (sec)',
  enable_direct_link: 'Allow direct links',
  thumb_enabled: 'Enable thumbnails',
  thumb_max_size: 'Max thumbnail dimension',
  thumb_quality: 'Thumbnail JPEG quality',
  extract_media_meta: 'Extract media metadata',
  quota_warn_percent: 'Quota warning threshold',
  delete_remote_on_purge: 'Delete remote object on purge',
  group_ids: 'Default groups',
  enabled: 'Status',
  is_default: 'Default policy',
};

export function policyFieldLabel(key: string, locale: Locale, driverFields: DriverField[] = []) {
  const clean = key.startsWith('options.') ? key.slice(8) : key;
  const matched = driverFields.find((f) => f.key === clean);
  if (matched) return matched.label;
  return (isEnglish(locale) ? fieldLabelsEn[clean] : fieldLabelsZh[clean]) ?? clean;
}

export function localizePolicyFieldError(key: string, message: string, locale: Locale) {
  if (!isEnglish(locale)) return message;
  const clean = key.startsWith('options.') ? key.slice(8) : key;
  if (clean === 'remark') return 'Use at most 120 characters.';
  if (clean === 'chunk_size_mib') {
    if (message.includes('5'))
      return 'S3-compatible storage requires a chunk size of at least 5 MiB.';
    return 'Enter an integer from 1 to 1024 MiB.';
  }
  if (clean === 'parallel_parts') return 'Enter an integer from 1 to 32.';
  if (clean === 'session_ttl_hours') return 'Enter an integer from 1 to 168 hours.';
  if (clean === 'upload_mode') return 'Choose Auto or Server proxy.';
  if (clean === 'dir_name_rule')
    return 'Use at most 180 characters without ".." or control characters.';
  if (clean === 'file_name_rule')
    return 'Use at most 180 characters without slashes, ".." or control characters.';
  if (clean === 'ext_filter_mode') return 'Choose Allow, Deny or Unlimited.';
  if (clean === 'ext_filter_list')
    return 'Enter up to 128 valid extensions (letters, digits and dots only).';
  if (clean === 'min_file_size_bytes') return 'Enter a valid minimum file size in bytes.';
  if (clean === 'custom_domain')
    return 'Enter an HTTP(S) domain without credentials, query or fragment.';
  if (clean === 'download_url_ttl_sec') return 'Enter an integer from 60 to 86400 seconds.';
  if (clean === 'thumb_max_size') return 'Enter an integer from 64 to 2048 px.';
  if (clean === 'thumb_quality') return 'Enter an integer from 40 to 95.';
  if (clean === 'quota_warn_percent') return 'Enter an integer from 0 to 100.';
  if (clean === 'allowed_mime_types' || clean === 'mime') {
    return 'Enter valid MIME types, such as image/* or text/plain.';
  }
  if (clean === 'endpoint') {
    return 'Check the endpoint URL and remove credentials, queries and fragments.';
  }
  if (clean === 'client_id') return 'Check the client ID and tenant ID.';
  if (clean === 'account_id') return 'Enter an account ID or endpoint.';
  if (clean === 'region') return 'Enter a region or endpoint.';
  if (clean === 'enabled') return 'Enable the storage policy first.';
  if (clean === 'group_ids') return 'Enable the policy and choose existing groups.';
  if (message === '不能为空') return 'Fill in this field.';
  if (/\p{Script=Han}/u.test(message)) return 'Check the value you entered.';
  return message;
}

export function policyError(locale: Locale, error: unknown) {
  if (isEnglish(locale) && error instanceof ApiError) {
    switch (error.message) {
      case '策略仍有关联对象或上传任务，无法切换驱动':
        return 'Move stored objects and finish active uploads before changing drivers.';
      case '请先更改关联用户组的默认策略':
        return 'Change the default storage for the affected groups first.';
      case '默认策略及内置本地策略需保留':
        return 'The default and built-in local policies must be kept.';
      case '策略仍被文件、对象、上传会话或用户组使用':
        return 'Files, objects, uploads or groups still use this policy.';
      case '请填写有效的 MIME 类型，如 image/* 或 text/plain':
        return 'Enter valid MIME types, such as image/* or text/plain.';
      case '授权已失效，请重新授权':
        return 'Authorization expired. Authorize access again.';
      case '请重新填写客户端密钥':
        return 'Enter the client secret again.';
    }
    const fields = error.fieldErrors ?? {};
    for (const [k, v] of Object.entries(fields)) {
      const clean = k.startsWith('options.') ? k.slice(8) : k;
      if (fieldLabelsEn[clean]) {
        return localizePolicyFieldError(clean, v, locale);
      }
    }
    if (fields.client_id) return 'Check the client ID and tenant ID.';
    if (fields.options) return 'Check the driver settings and credentials.';
    if (fields.endpoint)
      return 'Check the endpoint URL and remove credentials, queries and fragments.';
  }
  return formatError(locale, error);
}

// Seeded names are editable. Only localize the original value on its original record.
export function policyLabel(id: string | undefined, label: string, en: boolean) {
  if (en && id === 'pol-local' && label === '本地存储 NVMe SSD') return 'Local NVMe SSD';
  if (en && id === 'pol-s3' && label === 'S3 兼容对象存储') return 'S3-compatible object storage';
  return label;
}

export function policyName(id: string | undefined, name: string, en: boolean) {
  if (en && id === 'pol-local' && name === '本地 SSD') return 'Local SSD';
  if (en && id === 'pol-s3' && name === 'S3 兼容存储') return 'S3-compatible storage';
  return name;
}

export function groupName(g: AdminGroup, en: boolean) {
  if (en && g.id === 'grp-admin' && g.name === '管理员') return 'Administrators';
  if (en && g.id === 'grp-user' && g.name === '标准用户') return 'Standard users';
  return g.name;
}

const descriptions: Record<string, string> = {
  local: 'Store files and upload parts on a local disk.',
  remote: 'Connect to another MeowPan node over signed HTTP.',
  s3: 'Amazon S3, MinIO, Oracle Cloud (OCI) and more.',
  r2: 'S3-compatible storage with the region set to auto.',
  upyun: 'Use an operator name and password with the USS REST API.',
  webdav: 'Connect to AList, Nextcloud, Jianguoyun or Synology NAS.',
  onedrive: 'Microsoft Graph with upload sessions and token refresh.',
};

const fieldNames: Record<string, string> = {
  endpoint: 'Endpoint',
  bucket: 'Bucket',
  secret_ref: 'Credential reference',
  region: 'Region',
  force_path_style: 'Use path-style addressing',
  account_id: 'Account ID',
  operator: 'Operator',
  password: 'Password',
  username: 'Username',
  auth_type: 'Authentication',
  access_token: 'Access token',
  refresh_token: 'Refresh token',
};

function englishField(f: DriverField, driver: string): DriverField {
  let label = fieldNames[f.key] ?? f.label;
  let placeholder = f.placeholder;
  let description = f.description;
  if (f.key === 'secret_ref')
    description = 'Environment variable prefix for _ACCESS_KEY, _SECRET_KEY, _TOKEN or _PASSWORD.';
  if (f.key === 'endpoint') {
    if (driver === 'local') {
      label = 'Storage directory';
      placeholder = 'Defaults to objects in the data directory';
    } else if (driver === 'remote') label = 'Node endpoint';
    else if (driver === 'webdav') label = 'WebDAV endpoint';
    else if (driver === 'onedrive') label = 'Graph API URL';
  }
  if (driver === 'remote' && f.key === 'bucket') label = 'Namespace';
  if (driver === 'remote' && f.key === 'secret_key') label = 'Signing key';
  if (driver === 'webdav' && f.key === 'bucket') label = 'Root folder';
  if (driver === 'upyun' && f.key === 'password') label = 'Operator password';
  if (driver === 'webdav' && f.key === 'bucket')
    placeholder = 'Optional subfolder under the WebDAV root';
  if (driver === 'remote' && (f.key === 'bucket' || f.key === 'access_key'))
    placeholder = 'Optional';
  else if (['access_key', 'secret_key', 'password'].includes(f.key))
    placeholder = 'Leave blank to use the credential reference';
  if (f.key === 'token') placeholder = 'For bearer authentication';
  if (driver === 'onedrive') placeholder = graphHints[f.key] ?? placeholder;
  return { ...f, label, placeholder, description };
}

const graphHints: Record<string, string> = {
  access_token: 'Leave blank to use the refresh token',
  refresh_token: 'Optional',
  client_id: 'Azure application client ID',
  client_secret: 'Azure application client secret',
  drive_id: 'Optional, defaults to /me/drive',
  site_id: 'Optional SharePoint site ID',
};

export function englishDriverName(driver: string) {
  return driver === 's3' ? 'S3-compatible storage' : driverName('en-US', driver);
}

export function englishDriver(d: StorageDriverDTO): StorageDriverDTO {
  const name = englishDriverName(d.driver);
  const description =
    descriptions[d.driver] ??
    (d.oauth_supported
      ? 'OAuth with token refresh and a dedicated folder.'
      : 'S3-compatible object storage.');
  let guide = 'Enter the bucket, region and credentials, then test the connection.';
  if (d.oauth_supported)
    guide = `Register an app with ${name}, add the callback URL and authorize access.`;
  else if (d.driver === 'local') guide = 'Choose a directory the server can read and write.';
  else if (d.driver === 'remote')
    guide = 'Enter the node URL and signing credentials, then test the connection.';
  else if (d.driver === 'webdav')
    guide = 'Enter the WebDAV URL, root folder and credentials, then test the connection.';
  else if (d.driver === 'upyun')
    guide = 'Enter the bucket and operator credentials, then test the connection.';
  return {
    ...d,
    name,
    description,
    setup_guide: guide,
    oci_hint:
      d.oci_hint &&
      'Use https://<namespace>.compat.objectstorage.<region>.oraclecloud.com and a region such as us-ashburn-1. Path-style addressing is recommended.',
    fields: d.fields.map((f) => englishField(f, d.driver)),
  };
}
