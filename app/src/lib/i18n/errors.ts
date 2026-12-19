import { ApiError, formatApiErrorMessage, formatShortfall } from '../api';
import { storageDriverLabel } from '../connectors';
import { messages, type Locale } from './index';

const englishDrivers: Record<string, string> = {
  local: 'Local storage',
  remote: 'Remote node',
  oss: 'Alibaba Cloud OSS',
  cos: 'Tencent Cloud COS',
  obs: 'Huawei Cloud OBS',
  qiniu: 'Qiniu Kodo',
  upyun: 'Upyun USS',
};

export function driverName(locale: Locale, driver?: string) {
  if (!driver) return messages[locale].settings.unknownDriver;
  return (locale === 'en-US' && englishDrivers[driver]) || storageDriverLabel(driver);
}

const probeMessages: Record<string, string> = {
  存储策略已停用: 'Storage policy disabled.',
  存储策略配置无效: 'Invalid storage configuration.',
  存储目录不可读写: 'The storage directory is not readable or writable.',
  对象存储连接失败: 'Could not connect to object storage.',
  又拍云存储连接失败: 'Could not connect to Upyun.',
  远程存储节点连接失败: 'Could not connect to the remote node.',
  'WebDAV 存储连接失败': 'Could not connect to WebDAV.',
  'OneDrive 存储连接失败': 'Could not connect to OneDrive.',
  '云盘连接失败，请检查授权与根目录权限':
    'Check the cloud drive authorization and root folder permissions.',
  存储探测失败: 'Connection test failed.',
};

export function probeMessage(locale: Locale, message: string) {
  return locale === 'en-US' ? (probeMessages[message] ?? message) : message;
}

const englishErrors: Record<string, string> = {
  INVALID_ARGUMENT: 'Check the details you entered.',
  SESSION_EXPIRED: 'Your session expired. Sign in again.',
  PERMISSION_DENIED: 'You do not have permission to do that.',
  RESOURCE_NOT_FOUND: 'This item is no longer available.',
  NAME_CONFLICT: 'An item with this name already exists.',
  QUOTA_EXCEEDED: 'Not enough storage space.',
  VERSION_CONFLICT: 'This item changed. Refresh and try again.',
  DRIVE_REAUTH_REQUIRED: 'Ask an administrator to reconnect the cloud drive.',
  RATE_LIMITED: 'Too many requests. Try again later.',
  PROVIDER_ERROR: 'The provider could not complete this request.',
  STORAGE_UNAVAILABLE: 'Storage unavailable. Try again later.',
  CURSOR_EXPIRED: 'This list has expired. Refresh to continue.',
  IDEMPOTENCY_CONFLICT: 'This request conflicts with an earlier one.',
  INTERNAL_ERROR: 'Server error. Try again later.',
};

export function formatError(locale: Locale, error: unknown): string {
  if (error instanceof TypeError) {
    return locale === 'en-US' ? 'Check your connection and try again.' : '请检查网络连接后重试';
  }
  if (!(error instanceof ApiError)) {
    return locale === 'en-US' ? 'Request failed. Try again later.' : formatApiErrorMessage(error);
  }
  const fields = error.fieldErrors;
  if (locale === 'zh-CN') return Object.values(fields ?? {})[0] || formatApiErrorMessage(error);
  if (fields?.total_size_bytes === '超过单文件大小上限')
    return 'This file exceeds the file size limit.';
  if (fields?.mime_type === '存储策略不接受该文件类型')
    return 'The destination storage does not accept this file type.';
  if (fields?.current_password) return 'Check your current password.';
  if (fields?.new_password) return messages[locale].errors.shortPassword;
  if (fields?.name) return 'Use 1 to 120 characters for your display name.';
  if (fields?.bio) return 'Use up to 2,000 characters for your bio.';
  if (error.code === 'RATE_LIMITED' && error.retryAfterSeconds) {
    return `Too many requests. Try again in ${error.retryAfterSeconds} s.`;
  }
  const required = Number(error.params?.required_bytes);
  if (error.code === 'QUOTA_EXCEEDED' && required > 0) {
    return `Not enough storage. Free up ${formatShortfall(required)}.`;
  }
  if (error.code === 'PERMISSION_DENIED' && error.message === '文件或目录已锁定')
    return 'The file or folder is locked.';
  const message = englishErrors[error.code] ?? error.message;
  return error.requestId ? `${message} (Request ID: ${error.requestId})` : message;
}
