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
  remark?: string;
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
  avatarUrl?: string;
  twoFA: boolean;
  joinedAt: string;
  lastIp: string;
}

export interface SiteBranding {
  site_name: string;
  site_subtitle: string;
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
}

export interface GroupOptions {
  allow_view_shares?: boolean;
  share_free_paid?: boolean;
  allow_anonymous_write_share?: boolean;
  max_share_count?: number;
  max_share_expiry_days?: number;
  allow_archive_compress?: boolean;
  allow_archive_extract?: boolean;
  allow_select_offline_node?: boolean;
  allowed_offline_node_ids?: string[];
  max_walk_files?: number;
  max_versions?: number;
  server_archive_download?: boolean;
  direct_link_enabled?: boolean;
  direct_link_batch_limit?: number;
  direct_link_redirect?: boolean;
  direct_link_reuse?: boolean;
  allow_dir_direct_link?: boolean;
  upload_speed_limit_kbps?: number;
  max_concurrent_uploads?: number;
  allowed_extensions?: string[];
  blocked_extensions?: string[];
  allow_advanced_delete?: boolean;
  custom_note?: string;
}

export interface ManagedAria2StatusDTO {
  available: boolean;
  running: boolean;
  binary_path?: string;
  rpc_url?: string;
  rpc_port?: number;
  download_dir?: string;
  pid?: number;
  last_error?: string;
}

export interface Aria2StatusDTO {
  node_id: string;
  node_name: string;
  endpoint: string;
  connected: boolean;
  version?: string;
  enabled_features?: string[];
  download_speed_bps: string;
  upload_speed_bps: string;
  num_active: number;
  num_waiting: number;
  num_stopped: number;
  num_stopped_total: number;
  error?: string;
  managed: ManagedAria2StatusDTO;
}

export interface Aria2TaskDTO {
  gid: string;
  status: 'active' | 'waiting' | 'paused' | 'error' | 'complete' | 'removed' | string;
  name: string;
  total_length: string;
  completed_length: string;
  upload_length: string;
  download_speed: string;
  upload_speed: string;
  connections: number;
  num_seeders?: number;
  error_code?: string;
  error_message?: string;
  dir?: string;
  info_hash?: string;
}

export interface QBittorrentStatusCounts {
  all: number;
  downloading: number;
  seeding: number;
  completed: number;
  paused: number;
  errored: number;
}

export interface QBittorrentStatusDTO {
  node_id: string;
  node_name: string;
  endpoint: string;
  connected: boolean;
  version?: string;
  api_version?: string;
  connection_status?: 'connected' | 'firewalled' | 'disconnected' | string;
  dht_nodes?: number;
  download_speed_bps: string;
  upload_speed_bps: string;
  session_downloaded_bytes: string;
  session_uploaded_bytes: string;
  download_limit_bps?: string;
  upload_limit_bps?: string;
  counts?: QBittorrentStatusCounts;
  error?: string;
}

export interface QBittorrentTaskDTO {
  hash: string;
  name: string;
  state: 'downloading' | 'seeding' | 'completed' | 'paused' | 'errored' | string;
  progress: number;
  size: string;
  completed: string;
  downloaded?: string;
  uploaded?: string;
  download_speed_bps: string;
  upload_speed_bps: string;
  num_seeds: number;
  num_complete: number;
  num_leechs: number;
  num_incomplete?: number;
  ratio: number;
  eta: number;
  save_path?: string;
  category?: string;
  tags?: string;
  added_on?: number;
  completion_on?: number;
}

export interface QBittorrentTaskListDTO {
  items: QBittorrentTaskDTO[];
  counts: QBittorrentStatusCounts;
}

export interface QBittorrentAddTaskBody {
  uri?: string;
  torrent?: string;
  savepath?: string;
  category?: string;
  tags?: string;
  paused?: boolean;
  dl_limit?: number;
  up_limit?: number;
}

export type QBittorrentTaskAction = 'pause' | 'resume' | 'recheck' | 'reannounce' | 'remove';

export interface QBittorrentPreferencesDTO {
  save_path?: string;
  listen_port?: number;
  bittorrent_protocol?: number;
  encryption?: number;
  dht?: boolean;
  pex?: boolean;
  lsd?: boolean;
  dl_limit?: number;
  up_limit?: number;
  max_connec?: number;
  max_connec_per_torrent?: number;
  max_uploads?: number;
  max_active_downloads?: number;
  max_active_uploads?: number;
  max_active_torrents?: number;
  max_ratio_enabled?: boolean;
  max_ratio?: number;
  max_seeding_time_enabled?: boolean;
  max_seeding_time?: number;
  add_trackers_enabled?: boolean;
  add_trackers?: string;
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
  inFlightBytes?: number;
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
