export type FileType = 'folder' | 'image' | 'pdf' | 'doc' | 'code' | 'video' | 'archive';

export type NavKey =
  | 'files'
  | 'images'
  | 'docs'
  | 'media'
  | 'shares'
  | 'tasks'
  | 'billing'
  | 'trash'
  | 'settings'
  | 'profile'
  | 'drive'
  | 'admin';

export type OverlayKey = 'home' | 'share' | 'auth' | 'download' | 'docs';

export interface StoragePolicy {
  id?: string;
  value: string;
  label: string;
  driver?: string;
  region?: string;
  meta: string;
  dot: string;
  usedGB: number;
  totalGB: number;
  endpoint: string;
  direct: boolean;
  enabled?: boolean;
  isDefault?: boolean;
}

export interface FileVersion {
  ver: string;
  label: string;
  size: number;
  time: string;
  author: string;
  note: string;
}

export interface FileActivity {
  time: string;
  text: string;
  icon: string;
}

export interface FileItem {
  id: string;
  parentId: string;
  type: FileType;
  name: string;
  size: number;
  updatedAt: string;
  createdAt: string;
  policy: string;
  policyId?: string;
  version?: number;
  etag?: string;
  mimeType?: string;
  tags: string[];
  hash: string;
  starred?: boolean;
  locked?: boolean;
  customMeta?: Record<string, string>;
  previewText?: string;
  previewCode?: string;
  palette?: string[];
  resolution?: string;
  camera?: string;
  duration?: string;
  codec?: string;
  mediaKind?: 'video' | 'audio';
  folderColor?: string;
  folderEmoji?: string;
  versions?: FileVersion[];
  activities?: FileActivity[];
}

export interface Share {
  id: string;
  fileId: string;
  fileName: string;
  fileType: FileType;
  nodeKind?: 'folder' | 'file';
  sizeBytes?: number;
  policyName?: string;
  token?: string;
  url: string;
  password: string;
  hasPassword?: boolean;
  allowPreview?: boolean;
  allowDownload?: boolean;
  expires: string;
  expiresAt?: string | null;
  revokedAt?: string | null;
  views: number;
  downloads: number;
  createdAt: string;
}

export interface OfflineTask {
  id: string;
  name: string;
  source: string;
  policy: string;
  progress: number;
  speed: string;
  size: number;
  status: 'downloading' | 'completed' | 'paused' | 'failed';
  eta?: string;
  downloaded?: number;
  createdAt?: string;
  connections?: number;
  speedLimitMB?: number;
  errorReason?: string;
}

export interface TrashItem {
  id: string;
  name: string;
  type: FileType;
  size: number;
  deletedAt: string;
  purgeAt?: string | null;
  retentionDays?: number;
  subtreeCount?: number;
  policy: string;
  originalParent: string;
  /** 原始文件对象（保留标签、预览、版本等被回收站列表丢弃的字段）。 */
  payload?: FileItem;
  /** 删除目录时一并移入回收站的子项，parentId 仍指向该目录。 */
  subtree?: FileItem[];
}

export interface WebdavAccount {
  id: string;
  name: string;
  root: string;
  token: string;
  readonly: boolean;
  createdAt: string;
}

export interface SessionRecord {
  id: string;
  device: string;
  location: string;
  time: string;
  current: boolean;
}

export interface UserProfile {
  id?: string;
  name: string;
  email: string;
  bio: string;
  group: string;
  role?: 'user' | 'operator' | 'admin';
  avatarText: string;
  avatarBg: string;
  twoFA: boolean;
  joinedAt: string;
  lastIp: string;
}

export interface Plan {
  id: string;
  nameZh: string;
  nameEn: string;
  monthlyCNY: number;
  yearlyCNY: number;
  quotaGB: number;
  maxSpeedMB: number;
  maxConcurrent: number;
  perksZh: string[];
  perksEn: string[];
}

export interface StoragePack {
  id: string;
  addGB: number;
  priceCNY: number;
  validZh: string;
  validEn: string;
  tagZh: string;
  tagEn: string;
}

export interface PurchasedPack {
  id: string;
  labelZh: string;
  labelEn: string;
  addGB: number;
  date: string;
  orderId: string;
}

export interface Order {
  id: string;
  itemZh: string;
  itemEn: string;
  type: 'plan' | 'pack';
  targetId: string;
  amountCNY: number;
  method: string;
  status: 'paid' | 'failed' | 'pending' | 'cancelled' | 'refunded';
  createdAt: string;
  failReason: string;
}

export interface Transfer {
  id: string;
  uploadId?: string;
  name: string;
  size: number;
  confirmedBytes?: number;
  progress: number;
  speed: string;
  status: 'queued' | 'uploading' | 'paused' | 'done' | 'failed' | 'canceled';
  errorMessage?: string;
}

export interface MenuItem {
  icon: string;
  label: string;
  onClick: () => void;
  danger?: boolean;
  divider?: boolean;
}
