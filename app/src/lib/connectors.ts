/* Storage driver and cloud drive provider catalogs shared across pages. */

export interface StorageDriverMeta {
  driver: string;
  label: string;
  description: string;
  category?: string;
  capabilities?: Record<string, boolean>;
  raw?: unknown;
}

export const STORAGE_DRIVER_CATALOG: StorageDriverMeta[] = [
  {
    driver: 'local',
    label: '本地存储',
    description: '站点本地卷，卷内直读，适合默认与快速存储。',
    category: 'local',
  },
  {
    driver: 's3',
    label: 'S3 / 甲骨文 OCI S3',
    description: 'AWS Signature V4 兼容对象存储，支持甲骨文 OCI S3 与自建 MinIO。',
    category: 'object',
  },
  {
    driver: 'oss',
    label: '阿里云 OSS',
    description: '阿里云对象存储 OSS。',
    category: 'object',
  },
  {
    driver: 'cos',
    label: '腾讯云 COS',
    description: '腾讯云对象存储 COS。',
    category: 'object',
  },
  {
    driver: 'obs',
    label: '华为云 OBS',
    description: '华为云对象存储服务 OBS。',
    category: 'object',
  },
  {
    driver: 'r2',
    label: 'Cloudflare R2',
    description: 'Cloudflare R2 对象存储，S3 兼容端点。',
    category: 'object',
  },
  {
    driver: 'b2',
    label: 'Backblaze B2',
    description: 'Backblaze B2 云存储，S3 兼容端点。',
    category: 'object',
  },
  {
    driver: 'kodo',
    label: '七牛云 Kodo',
    description: '七牛云对象存储 Kodo。',
    category: 'object',
  },
  {
    driver: 'uss',
    label: '又拍云 USS',
    description: '又拍云对象存储 USS。',
    category: 'object',
  },
  {
    driver: 'remote',
    label: '远程从机节点',
    description: '通过远程从机节点转发存储读写。',
    category: 'remote',
  },
  {
    driver: 'webdav',
    label: 'WebDAV 存储',
    description: '挂载 WebDAV 服务作为存储后端。',
    category: 'protocol',
  },
  {
    driver: 'onedrive',
    label: 'OneDrive 策略',
    description: '将 OneDrive 作为站点存储策略后端。',
    category: 'cloud',
  },
];

const DRIVER_ALIASES: Record<string, string> = {
  local: 'local',
  localstorage: 'local',
  s3: 's3',
  oci: 's3',
  ocis3: 's3',
  oss: 'oss',
  aliyun: 'oss',
  aliyunoss: 'oss',
  cos: 'cos',
  tencent: 'cos',
  tencentcos: 'cos',
  obs: 'obs',
  huawei: 'obs',
  huaweiobs: 'obs',
  r2: 'r2',
  cloudflare: 'r2',
  cloudflarer2: 'r2',
  b2: 'b2',
  backblaze: 'b2',
  backblazeb2: 'b2',
  kodo: 'kodo',
  qiniu: 'kodo',
  qiniukodo: 'kodo',
  uss: 'uss',
  upyun: 'uss',
  upyunuss: 'uss',
  remote: 'remote',
  slave: 'remote',
  remote_slave: 'remote',
  remotenode: 'remote',
  webdav: 'webdav',
  'web-dav': 'webdav',
  onedrive: 'onedrive',
  'one-drive': 'onedrive',
  onedrivepolicy: 'onedrive',
};

function driverKey(raw: unknown): string {
  const key = String(raw ?? '')
    .trim()
    .toLowerCase()
    .replace(/[\s_-]+/g, '');
  return DRIVER_ALIASES[key] || key;
}

function catalogDriver(driver: string): StorageDriverMeta | undefined {
  return STORAGE_DRIVER_CATALOG.find((d) => d.driver === driver);
}

function unwrapList(raw: unknown, property: 'drivers' | 'providers'): unknown[] {
  if (Array.isArray(raw)) return raw;
  if (!raw || typeof raw !== 'object') return [];
  if (property === 'drivers' && 'drivers' in raw && Array.isArray(raw.drivers)) {
    return raw.drivers;
  }
  if (property === 'providers' && 'providers' in raw && Array.isArray(raw.providers)) {
    return raw.providers;
  }
  return [];
}

function sanitizeCapabilities(value: unknown): Record<string, boolean> | undefined {
  if (!value || typeof value !== 'object') return undefined;
  const out: Record<string, boolean> = {};
  for (const [k, v] of Object.entries(value)) {
    if (typeof v === 'boolean') out[k] = v;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

export function normalizeStorageDrivers(raw: unknown): StorageDriverMeta[] {
  const fromApi: StorageDriverMeta[] = [];
  const inputs = unwrapList(raw, 'drivers');

  for (const item of inputs) {
    if (!item) continue;
    if (typeof item === 'string') {
      const driver = driverKey(item);
      if (!driver || fromApi.some((d) => d.driver === driver)) continue;
      const c = catalogDriver(driver);
      fromApi.push(c ? { ...c } : { driver, label: item, description: '' });
      continue;
    }
    if (typeof item !== 'object') continue;
    const rec = item as Record<string, unknown>;
    const driver = driverKey(rec.driver ?? rec.key ?? rec.id ?? rec.name ?? rec.type);
    if (!driver || fromApi.some((d) => d.driver === driver)) continue;
    const catalog = catalogDriver(driver);
    const label = String(
      rec.label ?? rec.display_name ?? rec.title ?? catalog?.label ?? rec.name ?? driver,
    );
    const description = String(rec.description ?? catalog?.description ?? '');
    const category = typeof rec.category === 'string' ? rec.category : catalog?.category;
    const capabilities = sanitizeCapabilities(rec.capabilities) ?? catalog?.capabilities;
    fromApi.push({ driver, label, description, category, capabilities, raw: item });
  }

  // Keep the 12-driver catalog complete even if the server omits or fails to list entries.
  const merged = [...fromApi];
  for (const c of STORAGE_DRIVER_CATALOG) {
    if (!merged.some((d) => d.driver === c.driver)) merged.push({ ...c });
  }
  return merged;
}

export function storageDriverLabel(driver?: string): string {
  const key = driverKey(driver);
  return catalogDriver(key)?.label ?? driver ?? '未知驱动';
}

export interface DriveProviderInfo {
  provider_key: string;
  display_name: string;
  description: string;
  icon: string;
  auth: 'oauth' | 'webdav';
  enabled: boolean;
  configured: boolean;
  supports_picker: boolean;
  badge?: string;
  raw?: unknown;
}

export const DRIVE_PROVIDER_CATALOG: DriveProviderInfo[] = [
  {
    provider_key: 'google_drive',
    display_name: 'Google Drive',
    description: '仅访问你明确创建或选择的已授权文件，支持 Google Picker。',
    icon: 'cloud',
    auth: 'oauth',
    enabled: true,
    configured: true,
    supports_picker: true,
    badge: 'drive.file 已授权文件',
  },
  {
    provider_key: 'onedrive',
    display_name: 'Microsoft OneDrive',
    description: '通过 Microsoft 账号连接 OneDrive 云端文件。',
    icon: 'cloud',
    auth: 'oauth',
    enabled: true,
    configured: true,
    supports_picker: false,
  },
  {
    provider_key: 'dropbox',
    display_name: 'Dropbox',
    description: '连接 Dropbox 云端文件并直接管理目录。',
    icon: 'cloud',
    auth: 'oauth',
    enabled: true,
    configured: true,
    supports_picker: false,
  },
  {
    provider_key: 'box',
    display_name: 'Box',
    description: '连接 Box 企业云盘中的文件。',
    icon: 'cloud',
    auth: 'oauth',
    enabled: true,
    configured: true,
    supports_picker: false,
  },
  {
    provider_key: 'yandex_disk',
    display_name: 'Yandex Disk',
    description: '连接 Yandex Disk 云端文件。',
    icon: 'cloud',
    auth: 'oauth',
    enabled: true,
    configured: true,
    supports_picker: false,
  },
  {
    provider_key: 'webdav_drive',
    display_name: 'WebDAV 个人网盘',
    description: '支持坚果云、Nextcloud、Alist、群晖 NAS，直接填写地址与账号密码连接。',
    icon: 'network',
    auth: 'webdav',
    enabled: true,
    configured: true,
    supports_picker: false,
    badge: '地址 + 账号密码',
  },
];

const PROVIDER_ALIASES: Record<string, string> = {
  google: 'google_drive',
  googledrive: 'google_drive',
  gdrive: 'google_drive',
  onedrive: 'onedrive',
  microsoftonedrive: 'onedrive',
  one_drive: 'onedrive',
  dropbox: 'dropbox',
  box: 'box',
  yandex: 'yandex_disk',
  yandexdisk: 'yandex_disk',
  yandex_disk: 'yandex_disk',
  yadisk: 'yandex_disk',
  webdav: 'webdav_drive',
  webdav_drive: 'webdav_drive',
  web_dav: 'webdav_drive',
};

export function canonicalDriveProviderKey(providerKey?: string | null): string {
  const raw = String(providerKey ?? '').trim();
  const compact = raw.toLowerCase().replace(/[\s-]+/g, '');
  return PROVIDER_ALIASES[compact] || PROVIDER_ALIASES[raw.toLowerCase()] || raw.toLowerCase();
}

function catalogProvider(key: string): DriveProviderInfo | undefined {
  return DRIVE_PROVIDER_CATALOG.find((p) => p.provider_key === key);
}

export function driveProviderInfo(providerKey?: string | null): DriveProviderInfo {
  const key = canonicalDriveProviderKey(providerKey);
  const catalog = catalogProvider(key);
  if (catalog) return { ...catalog };
  const name = String(providerKey ?? '').trim();
  return {
    provider_key: key || name || 'cloud',
    display_name: name || '云盘连接',
    description: '云端文件连接。',
    icon: 'cloud',
    auth: 'oauth',
    enabled: true,
    configured: true,
    supports_picker: false,
  };
}

export function driveProviderLabel(providerKey?: string | null): string {
  return driveProviderInfo(providerKey).display_name;
}

export function normalizeDriveProviders(raw: unknown): DriveProviderInfo[] {
  const inputs = unwrapList(raw, 'providers');

  const fromApi: DriveProviderInfo[] = [];
  for (const item of inputs) {
    if (!item) continue;
    if (typeof item === 'string') {
      const key = canonicalDriveProviderKey(item);
      if (!key || fromApi.some((p) => p.provider_key === key)) continue;
      fromApi.push(driveProviderInfo(key));
      continue;
    }
    if (typeof item !== 'object') continue;
    const rec = item as Record<string, unknown>;
    const rawKey = String(
      rec.provider_key ?? rec.key ?? rec.id ?? rec.provider ?? rec.name ?? '',
    ).trim();
    const key = canonicalDriveProviderKey(rawKey);
    if (!key || fromApi.some((p) => p.provider_key === key)) continue;
    const catalog = catalogProvider(key);
    const displayName = String(
      rec.display_name ?? rec.label ?? rec.title ?? catalog?.display_name ?? rawKey ?? key,
    );
    const description = String(rec.description ?? catalog?.description ?? '');
    const protocol = String(rec.protocol ?? rec.auth_type ?? rec.auth ?? '').toLowerCase();
    const auth: DriveProviderInfo['auth'] =
      key === 'webdav_drive' ||
      protocol === 'webdav' ||
      protocol === 'credentials' ||
      protocol === 'basic'
        ? 'webdav'
        : 'oauth';
    const enabled = rec.enabled !== false;
    const configured = rec.configured !== false && rec.available !== false && rec.ready !== false;
    const supportsPicker =
      rec.supports_picker === true || (key === 'google_drive' && rec.supports_picker !== false);
    const badge = typeof rec.badge === 'string' ? rec.badge : catalog?.badge;
    fromApi.push({
      provider_key: key,
      display_name: displayName,
      description,
      icon: typeof rec.icon === 'string' ? rec.icon : (catalog?.icon ?? 'cloud'),
      auth,
      enabled,
      configured,
      supports_picker: supportsPicker,
      badge,
      raw: item,
    });
  }

  const merged = [...fromApi];
  for (const c of DRIVE_PROVIDER_CATALOG) {
    if (!merged.some((p) => p.provider_key === c.provider_key)) merged.push({ ...c });
  }
  return merged;
}
