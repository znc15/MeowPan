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
  uploadOnly?: boolean;
  isCollection?: boolean;
  itemCount?: number;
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

export interface UploadConflict {
  changed?: boolean;
  target_id: string;
  target_version: number;
  can_replace: boolean;
  history_limit: number;
}

export interface UploadProgress {
  policyId: string;
  chunkSize: number;
  confirmedParts: number;
  totalParts: number;
  parallelParts: number;
  route: 'direct' | 'proxy' | 'fallback';
  expiresAt: string;
}

export interface Transfer {
  id: string;
  startedAt?: number;
  runningSince?: number;
  elapsedMs?: number;
  destination?: string;
  policyId?: string;
  upload?: UploadProgress;
  nodeId?: string;
  version?: number;
  batchId?: string;
  conflict?: UploadConflict;
  directory?: boolean;
  uploadId?: string;
  archiveIds?: string[];
  downloadId?: string;
  downloadExpired?: boolean;
  browserSave?: boolean;
  name: string;
  size: number;
  confirmedBytes?: number;
  progress: number;
  rate?: { bytes: number; startedAt: number; speedBps: number };
  status:
    | 'queued'
    | 'uploading'
    | 'downloading'
    | 'completing'
    | 'paused'
    | 'waiting'
    | 'canceling'
    | 'done'
    | 'failed'
    | 'canceled';
  cancelPending?: boolean;
  errorMessage?: string;
  errorCode?: string;
}

export interface MenuItem {
  icon: string;
  label: string;
  onClick: () => void;
  danger?: boolean;
  divider?: boolean;
}
