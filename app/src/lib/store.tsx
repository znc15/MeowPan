import './storageCallback';
import { useCategories, type Category } from './categories';
import { useCollectionPage, type CollectionPage } from './useCollectionPage';
import { workspaceDefaultsFor, type WorkspacePrefs } from './workspacePrefs';
import { emptyFileFilters, fileQuery, isFileSearch, type BrowsePage } from './browse';
import { invalidateBrowseCache } from './browseCache';
import { useJobFeed } from './useJobFeed';
import { useFileListing } from './useFileListing';
import {
  loadPrefs,
  parsePrefs,
  paint,
  pickLocale,
  savePrefs,
  scheme,
  resolved,
  prefKey,
  legacyKey,
  type Appearance,
} from './appearance';
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { Icon } from '../components/ui/Icon';
import {
  ensureLocaleLoaded,
  getLocaleRevision,
  messages,
  onLocaleLoaded,
  type Locale,
} from './i18n';
import { storageDriverLabel } from './connectors';
import {
  api,
  apiUrl,
  query,
  type ShareListPage,
  type TrashListPage,
  type FeatureFlags,
  type IdentityDTO,
  type JobDTO,
  type JobFilter,
  type JobPage,
  type NodeDTO,
  type OAuthProviderDTO,
  type PolicyDTO,
  type PublicCaptchaConfig,
  type SessionDTO,
  type ShareDTO,
  type TrashItemDTO,
  type UserDTO,
} from './api';
import type {
  FileItem,
  MenuItem,
  NavKey,
  OverlayKey,
  SessionRecord,
  Share,
  SiteBranding,
  StoragePolicy,
  Transfer,
  TrashItem,
  UserProfile,
} from './types';

export interface AppState extends Appearance {
  brand: string;
  siteSubtitle: string;
  siteAnnouncement: string;
  branding?: SiteBranding;
  adminPath: string;
  // Real backend auth & bootstrap state
  authReady: boolean;
  bootstrapFailed: boolean;
  authenticated: boolean;
  needsSetup: boolean;
  features: FeatureFlags;
  captcha?: PublicCaptchaConfig;
  requireEmailVerification: boolean;
  oauthProviders: OAuthProviderDTO[];
  policies: StoragePolicy[];
  identities: IdentityDTO[];
  backendJobs: JobDTO[];
  jobCounts: JobPage['counts'];
  jobsDisconnected: boolean;
  jobsReconnect: number;
  guestShareToken: string | null;
  loadingFiles: boolean;
  filesError: string | null;
  quotaLimitBytes: number;
  quotaUsedBytes: number;
  quotaReservedBytes: number;

  files: FileItem[];
  filePage: BrowsePage | null;
  fileScope: 'folder' | 'tree' | 'all' | null;
  fileTarget: { id: string; select: boolean } | null;
  shareCount: number | null;
  trashCount: number | null;
  shareTab: 'mine' | 'incoming' | 'pending' | 'appeals';
  submissionShare?: { id: string; name: string };
  appealReportId?: string;
  shareSearch: string;
  shareStatus: 'all' | 'active' | 'expired' | 'revoked';
  trashSearch: string;
  user: UserProfile;
  sessions: SessionRecord[];

  nav: NavKey;
  overlay: OverlayKey | null;
  activePopover: string | null;

  currentFolderId: string;
  viewMode: 'grid' | 'list';
  sortBy: 'name' | 'updatedAt' | 'size';
  sortDir: 'asc' | 'desc';
  search: string;
  activeTag: string | { tag: string };
  savedBounds: { from?: string; before?: string } | null;
  advType: 'all' | 'image' | 'doc' | 'video' | 'archive' | 'code' | 'folder' | 'pdf';
  advExtension: string;
  advFrom: string;
  advTo: string;
  advPolicy: 'all' | string;
  advSize: 'all' | 'small' | 'medium' | 'large';
  listCols: { policy: boolean; size: boolean; updated: boolean; hash: boolean; meta: boolean };

  selectedIds: Set<string>;
  inspectedId: string | null;
  inspectorOpen: boolean;
  inspectorTab: 'details' | 'versions' | 'activity';

  docFilter: 'all' | 'pdf' | 'doc' | 'code';
  mediaFilter: 'all' | 'video' | 'audio';
  shareFilter: 'all' | 'private' | 'public';
  taskFilter: JobFilter;
  profileTab: 'overview' | 'security' | 'tokens' | 'dav' | 'events';
  settingsTab:
    | 'account'
    | 'security'
    | 'files'
    | 'sharing'
    | 'policies'
    | 'notifications'
    | 'appearance'
    | 'events';
  authMode: 'login' | 'register';

  transfers: Transfer[];
  transferMinimized: boolean;
  transferForceVisible: boolean;

  theme: 'light' | 'dark';
  localeVersion: number;
  animateEntrance: boolean;
  defaultPolicy: string;
  defaultPolicyId: string;
  manualPolicyId: string;

  quotaUsedGB: number;
  quotaTotalGB: number;
  notifications: {
    uploadDone: boolean;
    taskStatus: boolean;
    membershipExpiry: boolean;
    securityLogin: boolean;
  };
  workspacePrefs: WorkspacePrefs;
  category: Category | null;

  activeShareOverlayId: string | null;
  shareUnlockedIds: Set<string>;
}

function setAuthHint(authed: boolean) {
  try {
    if (authed) localStorage.setItem('meowpan_auth_hint', '1');
    else localStorage.removeItem('meowpan_auth_hint');
  } catch {
    // Storage unavailable.
  }
}

export function loginRedirect() {
  const path = new URLSearchParams(location.search).get('redirect');
  if (!path || !path.startsWith('/') || path.startsWith('//') || path.includes('\\')) return '/';
  try {
    const url = new URL(path, location.origin);
    if (url.origin === location.origin && !url.pathname.startsWith('//'))
      return url.pathname + url.search + url.hash;
  } catch {
    /* Discard malformed redirects. */
  }
  return '/';
}

function parseInitialLocation(): {
  overlay: OverlayKey | null;
  nav: NavKey;
  guestShareToken: string | null;
} {
  if (typeof window === 'undefined') {
    return { overlay: 'home', nav: 'files', guestShareToken: null };
  }
  const path = window.location.pathname;
  const shareMatch = path.match(/^\/s\/([^/]+)/);
  if (shareMatch) {
    return { overlay: 'share', nav: 'files', guestShareToken: decodeURIComponent(shareMatch[1]) };
  }
  if (path === '/login' || path === '/register') {
    return { overlay: 'auth', nav: 'files', guestShareToken: null };
  }
  if (path === '/docs') {
    return { overlay: 'docs', nav: 'files', guestShareToken: null };
  }
  if (path === '/download') {
    return { overlay: 'download', nav: 'files', guestShareToken: null };
  }
  if (path === '/admin' || path.startsWith('/admin/')) {
    return { overlay: null, nav: 'admin', guestShareToken: null };
  }
  if (path === '/profile') return { overlay: null, nav: 'settings', guestShareToken: null };
  if (path === '/settings') return { overlay: null, nav: 'settings', guestShareToken: null };
  if (path === '/billing') return { overlay: null, nav: 'billing', guestShareToken: null };
  return { overlay: 'home', nav: 'files', guestShareToken: null };
}

function formatShortTime(iso?: string | null): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function mapNodeDTO(n: NodeDTO, policies: StoragePolicy[]): FileItem {
  const pol = policies.find((p) => p.id === n.policy_id);
  return {
    id: n.id,
    parentId: n.parent_id || 'root',
    type: n.kind === 'folder' ? 'folder' : n.file_type || 'doc',
    name: n.display_name,
    size: Number(n.size_bytes) || 0,
    updatedAt: formatShortTime(n.updated_at),
    createdAt: formatShortTime(n.created_at),
    policy: n.policy_name || pol?.value || '本地 SSD',
    policyId: n.policy_id,
    version: n.version,
    etag: n.etag,
    mimeType: n.mime_type,
    tags: Array.isArray(n.tags) ? n.tags : [],
    hash: n.sha256 || (n.kind === 'folder' ? '—' : ''),
    starred: n.starred,
    locked: n.locked,
    customMeta: n.custom_meta || {},
    mediaKind: n.media_kind === 'audio' ? 'audio' : n.media_kind === 'video' ? 'video' : undefined,
    folderColor: n.folder_color || undefined,
    folderEmoji: n.folder_emoji || undefined,
  };
}

export function mapPolicyDTO(p: PolicyDTO): StoragePolicy {
  const usedGB = (Number(p.quota_used_bytes) || 0) / 1e9;
  const totalGB = Number(p.quota_total_bytes) / 1e9;
  const driver = (p.driver || 'local').toLowerCase();
  const isLocal = driver === 'local';
  const remark =
    (p.remark || (typeof p.options?.remark === 'string' ? p.options.remark : '')).trim() ||
    undefined;
  return {
    id: p.id,
    value: p.name,
    label: p.label,
    remark,
    driver: p.driver,
    region: p.region,
    meta: isLocal
      ? '本地存储 卷内直读'
      : `${storageDriverLabel(p.driver)}${p.region ? ` ${p.region}` : ''}`,
    dot: !p.enabled
      ? 'bg-[var(--md-outline)]'
      : isLocal
        ? 'bg-[var(--rx-blue-9)]'
        : 'bg-[var(--rx-green-9)]',
    usedGB,
    totalGB,
    endpoint: p.endpoint,
    direct: !isLocal,
    enabled: p.enabled,
    isDefault: p.is_default,
  };
}

export function mapUserDTO(u: UserDTO): UserProfile {
  return {
    id: u.id,
    name: u.name,
    email: u.email,
    bio: u.bio || '',
    group:
      u.group_name ||
      (u.role === 'admin' ? '管理员' : u.role === 'operator' ? '运维审计' : '标准用户'),
    role: u.role,
    avatarText: u.avatar_text || u.name.slice(0, 2).toUpperCase() || 'MP',
    avatarBg: u.avatar_bg || '#0B57D0',
    avatarUrl: u.avatar_url || undefined,
    twoFA: u.two_fa_enabled,
    joinedAt: formatShortTime(u.created_at),
    lastIp: u.last_ip || '',
  };
}

export function mapShareDTO(s: ShareDTO): Share {
  const origin = typeof window !== 'undefined' ? window.location.origin : '';
  const fullUrl = !s.url || s.url.startsWith('http') ? s.url : `${origin}${s.url}`;
  return {
    id: s.id,
    fileId: s.node_id,
    uploadOnly: s.upload_only,
    isCollection: s.is_collection,
    itemCount: s.item_count,
    fileName: s.node_name,
    fileType: s.file_type,
    nodeKind: s.node_kind,
    sizeBytes: Number(s.size_bytes) || 0,
    policyName: s.policy_name,
    token: s.token,
    url: fullUrl,
    password: s.extract_code || '',
    hasPassword: s.has_password,
    allowPreview: s.allow_preview,
    allowDownload: s.allow_download,
    expires: s.expires_at ? `${formatShortTime(s.expires_at)} 到期` : '长期有效',
    expiresAt: s.expires_at,
    revokedAt: s.revoked_at,
    views: s.views,
    downloads: s.downloads,
    createdAt: formatShortTime(s.created_at),
  };
}

export function mapTrashDTO(t: TrashItemDTO): TrashItem {
  return {
    id: t.id,
    name: t.display_name,
    type: t.kind === 'folder' ? 'folder' : t.file_type,
    size: Number(t.subtree_bytes) || Number(t.size_bytes) || 0,
    deletedAt: formatShortTime(t.deleted_at),
    purgeAt: t.purge_at,
    retentionDays: t.retention_days,
    subtreeCount: t.subtree_count,
    policy: t.policy_name || '本地 SSD',
    originalParent: t.original_parent_id || 'root',
  };
}

export function mapSessionDTO(s: SessionDTO): SessionRecord {
  return {
    id: s.id,
    device: s.device || 'Web 浏览器',
    location: s.ip_masked || '未知位置',
    time: formatShortTime(s.last_seen_at),
    current: s.current,
  };
}

const savedPrefs = loadPrefs();
const initLoc = parseInitialLocation();

const EMPTY_USER: UserProfile = {
  id: '',
  name: '访客',
  email: '',
  bio: '',
  group: '未登录',
  role: 'user',
  avatarText: 'MP',
  avatarBg: '#0B57D0',
  twoFA: false,
  joinedAt: '',
  lastIp: '',
};

const accountFiles = {
  backendJobs: [] as JobDTO[],
  jobCounts: { all: 0, active: 0, completed: 0, failed: 0 },
  jobsDisconnected: false,
  jobsReconnect: 0,
  taskFilter: 'all',
  transferForceVisible: false,
  transferMinimized: false,
  shareCount: null,
  trashCount: null,
  shareTab: 'mine',
  submissionShare: undefined,
  appealReportId: undefined,
  shareFilter: 'all',
  shareSearch: '',
  shareStatus: 'all',
  trashSearch: '',
  ...emptyFileFilters,
  currentFolderId: 'root',
  manualPolicyId: '',
  docFilter: 'all',
  mediaFilter: 'all',
  files: [] as FileItem[],
  filePage: null,
  fileTarget: null,
  selectedIds: new Set<string>(),
  inspectedId: null,
  filesError: null,
  loadingFiles: false,
} satisfies Partial<AppState>;

function changeWorkspace(prev: AppState, partial: Partial<AppState>): AppState {
  const next = { ...prev, ...partial };
  if (next.advFrom !== prev.advFrom || next.advTo !== prev.advTo) {
    next.savedBounds = partial.savedBounds ?? null;
  }
  if (partial.currentFolderId !== undefined) {
    Object.assign(next, emptyFileFilters, partial);
    next.fileTarget = partial.inspectedId
      ? { id: partial.inspectedId, select: partial.selectedIds?.has(partial.inspectedId) ?? false }
      : null;
    next.selectedIds = new Set();
    next.inspectedId = null;
  } else {
    if (prev.fileTarget && fileQuery(next) !== fileQuery(prev)) next.fileTarget = null;
    if (next.fileScope && !isFileSearch(next)) next.fileScope = null;
  }
  return next;
}

const initialState: AppState = {
  authReady: false,
  bootstrapFailed: false,
  brand: 'MeowPan',
  siteSubtitle: '',
  siteAnnouncement: '',
  adminPath: location.pathname.startsWith('/admin/')
    ? location.pathname + location.search
    : location.pathname,
  authenticated: false,
  needsSetup: false,
  features: {
    registration_enabled: true,
    offline_enabled: false,
    billing_enabled: false,
    download_enabled: false,
    drive_enabled: false,
  },
  captcha: undefined,
  requireEmailVerification: false,
  oauthProviders: [],
  policies: [],
  identities: [],
  guestShareToken: initLoc.guestShareToken,
  quotaLimitBytes: 50 * 1e9,
  quotaUsedBytes: 0,
  quotaReservedBytes: 0,

  ...accountFiles,
  user: EMPTY_USER,
  sessions: [],

  nav: initLoc.nav,
  overlay: initLoc.overlay,
  activePopover: null,

  ...workspaceDefaultsFor(),
  listCols: { policy: true, size: true, updated: true, hash: false, meta: false },
  inspectorTab: 'details',

  profileTab:
    location.hash === '#dav' ? 'dav' : location.hash === '#security' ? 'security' : 'overview',
  settingsTab:
    location.pathname === '/profile'
      ? location.hash === '#security'
        ? 'security'
        : location.hash === '#dav'
          ? 'files'
          : 'account'
      : 'account',
  authMode: location.pathname === '/register' ? 'register' : 'login',

  transfers: [],

  ...savedPrefs,
  theme: resolved(savedPrefs.themeMode),
  localeVersion: getLocaleRevision(),
  animateEntrance: true,
  defaultPolicy: '',
  defaultPolicyId: '',

  quotaUsedGB: 0,
  quotaTotalGB: 50,
  notifications: {
    uploadDone: true,
    taskStatus: true,
    membershipExpiry: true,
    securityLogin: true,
  },

  activeShareOverlayId: null,
  shareUnlockedIds: new Set(),
};

export type SetState = <K extends keyof AppState>(
  key: K,
  value: AppState[K] | ((prev: AppState[K]) => AppState[K]),
) => void;

interface ToastRecord {
  id: number;
  message: string;
  variant: 'info' | 'error' | 'success';
  action?: { label: string; run: () => void; owner?: string };
}

const workspaceText: Partial<
  Record<
    Locale,
    {
      oauth: Record<string, string>;
      bootstrapError: string;
      authFailed: string;
      linked: string;
      signedOut: string;
    }
  >
> & {
  'zh-CN': {
    oauth: Record<string, string>;
    bootstrapError: string;
    authFailed: string;
    linked: string;
    signedOut: string;
  };
  'en-US': {
    oauth: Record<string, string>;
    bootstrapError: string;
    authFailed: string;
    linked: string;
    signedOut: string;
  };
} = {
  'zh-CN': {
    bootstrapError: '前台配置刷新失败，请重新加载',
    oauth: {
      access_denied: '已取消外部授权，原登录状态不受影响',
      account_exists_bind_required: '该邮箱已存在本地账号，请先登录原账号后在个人设置中绑定',
      identity_in_use: '该外部身份已绑定到其他账号',
      qq_bind_required: '请先登录已有账号，在个人设置中绑定 QQ',
      registration_domain_denied: '该邮箱域名未开放注册',
      email_required: '请先在身份服务中验证邮箱',
      oidc_validation_failed: '外部身份验证失败，请重新登录',
    },
    authFailed: '外部授权未完成',
    linked: '外部登录方式已绑定',
    signedOut: '已退出登录',
  },
  'zh-TW': {
    bootstrapError: '前景設定重新整理失敗，請重新載入',
    oauth: {
      access_denied: '已取消外部授權，原登入狀態不受影響',
      account_exists_bind_required: '此信箱已存在本機帳號，請先登入原帳號後在個人設定中綁定',
      identity_in_use: '此外部身分已綁定至其他帳號',
      qq_bind_required: '請先登入既有帳號，並在個人設定中綁定 QQ',
      registration_domain_denied: '此信箱網域未開放註冊',
      email_required: '請先在身分服務中驗證信箱',
      oidc_validation_failed: '外部身分驗證失敗，請重新登入',
    },
    authFailed: '外部授權未完成',
    linked: '已綁定外部登入方式',
    signedOut: '已登出',
  },
  'en-US': {
    bootstrapError: 'Could not load site settings. Reload the page.',
    oauth: {
      access_denied: 'Authorization canceled. Your current session is unchanged.',
      account_exists_bind_required:
        'Sign in with your existing account and link this provider in Personal settings.',
      identity_in_use: 'This identity is linked to another account.',
      qq_bind_required: 'Sign in with your existing account, then link QQ in Personal settings.',
      registration_domain_denied: 'Registration is unavailable for this email domain.',
      email_required: 'Verify your email with your identity provider first.',
      oidc_validation_failed: 'Identity verification failed. Sign in again.',
    },
    authFailed: 'Authorization failed',
    linked: 'Sign-in method linked',
    signedOut: 'Signed out',
  },
  'ja-JP': {
    bootstrapError: 'サイト設定を読み込めませんでした。再読み込みしてください。',
    oauth: {
      access_denied: '外部認証はキャンセルされました。現在のセッションは維持されます。',
      account_exists_bind_required:
        '既存のアカウントでログインし、個人設定から外部プロバイダーを連携してください。',
      identity_in_use: 'この外部アカウントは既に別のアカウントに連携されています。',
      qq_bind_required: '既存のアカウントでログインしてから個人設定で QQ を連携してください。',
      registration_domain_denied: 'このメールドメインでは登録できません。',
      email_required: '先に認証プロバイダー側でメールアドレスを確認してください。',
      oidc_validation_failed: '外部認証の検証に失敗しました。再度ログインしてください。',
    },
    authFailed: '外部認証に失敗しました',
    linked: '外部ログインを連携しました',
    signedOut: 'ログアウトしました',
  },
  'fr-FR': {
    bootstrapError: 'Impossible de charger les paramètres du site. Veuillez actualiser.',
    oauth: {
      access_denied: 'Autorisation annulée. Votre session actuelle reste inchangée.',
      account_exists_bind_required:
        'Connectez-vous à votre compte existant puis associez ce fournisseur dans Paramètres personnels.',
      identity_in_use: 'Cette identité est déjà associée à un autre compte.',
      qq_bind_required:
        'Connectez-vous à votre compte existant puis associez QQ dans Paramètres personnels.',
      registration_domain_denied: "L'inscription n'est pas autorisée pour ce domaine.",
      email_required: "Vérifiez d'abord votre adresse e-mail auprès du fournisseur.",
      oidc_validation_failed: "Échec de la vérification d'identité. Reconnectez-vous.",
    },
    authFailed: "Échec de l'autorisation",
    linked: 'Méthode de connexion associée',
    signedOut: 'Déconnecté',
  },
  'de-DE': {
    bootstrapError: 'Seiteneinstellungen konnten nicht geladen werden. Bitte neu laden.',
    oauth: {
      access_denied: 'Autorisierung abgebrochen. Ihre Sitzung bleibt unverändert.',
      account_exists_bind_required:
        'Melden Sie sich mit Ihrem bestehenden Konto an und verknüpfen Sie den Anbieter in den persönlichen Einstellungen.',
      identity_in_use: 'Diese Identität ist bereits mit einem anderen Konto verknüpft.',
      qq_bind_required:
        'Melden Sie sich an und verknüpfen Sie QQ in den persönlichen Einstellungen.',
      registration_domain_denied: 'Registrierung für diese E-Mail-Domain nicht verfügbar.',
      email_required: 'Bestätigen Sie zuerst Ihre E-Mail-Adresse beim Identitätsanbieter.',
      oidc_validation_failed: 'Identitätsprüfung fehlgeschlagen. Bitte erneut anmelden.',
    },
    authFailed: 'Autorisierung fehlgeschlagen',
    linked: 'Anmeldemethode verknüpft',
    signedOut: 'Abgemeldet',
  },
  'ko-KR': {
    bootstrapError: '사이트 설정을 불러올 수 없습니다. 페이지를 새로고침하세요.',
    oauth: {
      access_denied: '외부 인증이 취소되었습니다. 현재 세션은 유지됩니다.',
      account_exists_bind_required: '기존 계정으로 로그인한 뒤 개인 설정에서 연결하세요.',
      identity_in_use: '이 외부 계정은 이미 다른 계정에 연결되어 있습니다.',
      qq_bind_required: '기존 계정으로 로그인한 뒤 개인 설정에서 QQ를 연결하세요.',
      registration_domain_denied: '이 이메일 도메인은 가입할 수 없습니다.',
      email_required: '먼저 인증 공급자에서 이메일을 인증하세요.',
      oidc_validation_failed: '외부 인증에 실패했습니다. 다시 로그인하세요.',
    },
    authFailed: '외부 인증 실패',
    linked: '로그인 방식이 연결되었습니다',
    signedOut: '로그아웃되었습니다',
  },
  'es-ES': {
    bootstrapError: 'No se pudo cargar la configuración del sitio. Recarga la página.',
    oauth: {
      access_denied: 'Autorización cancelada. Tu sesión actual no cambió.',
      account_exists_bind_required:
        'Inicia sesión en tu cuenta existente y vincula este proveedor en Ajustes personales.',
      identity_in_use: 'Esta identidad ya está vinculada a otra cuenta.',
      qq_bind_required: 'Inicia sesión en tu cuenta existente y vincula QQ en Ajustes personales.',
      registration_domain_denied: 'El registro no está disponible para este dominio.',
      email_required: 'Verifica primero tu correo con el proveedor de identidad.',
      oidc_validation_failed: 'Error de verificación de identidad. Inicia sesión de nuevo.',
    },
    authFailed: 'Error de autorización',
    linked: 'Método de inicio de sesión vinculado',
    signedOut: 'Sesión cerrada',
  },
};

const fileActionsByLocale: Partial<Record<Locale, Record<string, string>>> = {
  'zh-TW': {
    打开目录: '開啟資料夾',
    在线预览: '線上預覽',
    获取直链: '取得直連',
    下载: '下載',
    创建分享: '建立分享',
    创建副本: '建立複本',
    管理分类: '管理分類',
    '移动到...': '移動到…',
    重命名: '重新命名',
    查看详情: '檢視詳情',
    移至回收站: '移至資源回收筒',
  },
  'en-US': {
    打开目录: 'Open folder',
    在线预览: 'Preview',
    获取直链: 'Get direct link',
    下载: 'Download',
    创建分享: 'Share',
    创建副本: 'Make a copy',
    管理分类: 'Manage categories',
    '移动到...': 'Move to…',
    重命名: 'Rename',
    查看详情: 'View details',
    移至回收站: 'Move to trash',
  },
  'ja-JP': {
    打开目录: 'フォルダを開く',
    在线预览: 'プレビュー',
    获取直链: 'ダイレクトリンクを取得',
    下载: 'ダウンロード',
    创建分享: '共有を作成',
    创建副本: 'コピーを作成',
    管理分类: 'カテゴリを管理',
    '移动到...': '移動…',
    重命名: '名前を変更',
    查看详情: '詳細を表示',
    移至回收站: 'ゴミ箱へ移動',
  },
  'fr-FR': {
    打开目录: 'Ouvrir le dossier',
    在线预览: 'Aperçu',
    获取直链: 'Lien direct',
    下载: 'Télécharger',
    创建分享: 'Partager',
    创建副本: 'Créer une copie',
    管理分类: 'Gérer les catégories',
    '移动到...': 'Déplacer vers…',
    重命名: 'Renommer',
    查看详情: 'Afficher les détails',
    移至回收站: 'Mettre à la corbeille',
  },
  'de-DE': {
    打开目录: 'Ordner öffnen',
    在线预览: 'Vorschau',
    获取直链: 'Direktlink abrufen',
    下载: 'Herunterladen',
    创建分享: 'Teilen',
    创建副本: 'Kopie erstellen',
    管理分类: 'Kategorien verwalten',
    '移动到...': 'Verschieben nach…',
    重命名: 'Umbenennen',
    查看详情: 'Details anzeigen',
    移至回收站: 'In den Papierkorb',
  },
  'ko-KR': {
    打开目录: '폴더 열기',
    在线预览: '미리보기',
    获取直链: '직접 링크 가져오기',
    下载: '다운로드',
    创建分享: '공유 만들기',
    创建副本: '사본 만들기',
    管理分类: '카테고리 관리',
    '移动到...': '이동…',
    重命名: '이름 바꾸기',
    查看详情: '세부 정보 보기',
    移至回收站: '휴지통으로 이동',
  },
  'es-ES': {
    打开目录: 'Abrir carpeta',
    在线预览: 'Vista previa',
    获取直链: 'Obtener enlace directo',
    下载: 'Descargar',
    创建分享: 'Compartir',
    创建副本: 'Crear una copia',
    管理分类: 'Gestionar categorías',
    '移动到...': 'Mover a…',
    重命名: 'Renombrar',
    查看详情: 'Ver detalles',
    移至回收站: 'Mover a la papelera',
  },
};

interface AppContextValue {
  jobFeed: ReturnType<typeof useJobFeed>;
  categories: ReturnType<typeof useCategories>;
  state: AppState;
  set: SetState;
  patch: (partial: Partial<AppState>) => void;
  toggleTheme: (targetTheme?: Appearance['themeMode']) => void;
  refreshBootstrap: () => Promise<void>;
  goAdmin: (path: string) => void;
  finishLogin: (user?: UserDTO) => void;
  toast: (
    message: string,
    variant?: ToastRecord['variant'],
    action?: ToastRecord['action'],
  ) => void;
  openModal: (node: ReactNode) => void;
  closeModal: () => void;
  openMenu: (x: number, y: number, items: MenuItem[]) => void;
  closeMenu: () => void;
  openOverlay: (key: OverlayKey) => void;
  closeOverlay: () => void;
  goNav: (key: NavKey) => void;
  navigatePath: (path: string) => void;
  refreshFiles: () => Promise<void>;
  turnFilePage: (page: number) => Promise<void>;
  shareList: CollectionPage<ShareListPage>;
  trashList: CollectionPage<TrashListPage>;
  refreshShares: () => Promise<void>;
  refreshTrash: (removed?: string[] | 'all') => Promise<void>;
  refreshJobs: () => Promise<void>;
  refreshUser: () => Promise<void>;
  refreshCounts: () => Promise<void>;
  refreshAfterTrash: () => Promise<void>;
  logout: () => Promise<void>;
}

const AppContext = createContext<AppContextValue | null>(null);

export function AppProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<AppState>(initialState);
  const workspaceOwner =
    state.authenticated && state.overlay !== 'share' && state.nav !== 'admin' ? state.user.id : '';
  const categories = useCategories(workspaceOwner ?? '');
  const [toasts, setToasts] = useState<ToastRecord[]>([]);
  const [modal, setModal] = useState<ReactNode | null>(null);
  const [menu, setMenu] = useState<{ x: number; y: number; items: MenuItem[] } | null>(null);
  const toastSeq = useRef(0);
  const timers = useRef<Set<number>>(new Set());
  const policiesRef = useRef<StoragePolicy[]>(initialState.policies);
  const lastFocusRef = useRef<HTMLElement | null>(null);
  const toast = useCallback(
    (message: string, variant: ToastRecord['variant'] = 'info', action?: ToastRecord['action']) => {
      const id = ++toastSeq.current;
      setToasts((prev) => [...prev, { id, message, variant, action }]);
      const timer = window.setTimeout(
        () => {
          timers.current.delete(timer);
          setToasts((prev) => prev.filter((t) => t.id !== id));
        },
        action ? 8000 : 3000,
      );
      timers.current.add(timer);
    },
    [],
  );

  // Ignore account refreshes that complete after logout and preference reads
  // overtaken by a local edit or a change in another tab.
  const sessionVersion = useRef(0);
  const appearance = useRef(savedPrefs);
  const revision = useRef(0);
  const pendingSave = useRef(Promise.resolve());
  const applyAppearance = useCallback((prefs: Appearance, persist = true) => {
    appearance.current = prefs;
    const theme = paint(prefs);
    if (persist) savePrefs(prefs);
    setState((prev) => ({ ...prev, ...prefs, theme }));
  }, []);

  useLayoutEffect(() => {
    paint(appearance.current);
    savePrefs(appearance.current);
    const onSystem = () => {
      if (appearance.current.themeMode === 'system') applyAppearance(appearance.current, false);
    };
    const onStorage = (e: StorageEvent) => {
      if (e.key !== prefKey && e.key !== legacyKey && e.key !== null) return;
      revision.current++;
      applyAppearance(loadPrefs(), false);
    };
    scheme.addEventListener('change', onSystem);
    window.addEventListener('storage', onStorage);
    return () => {
      scheme.removeEventListener('change', onSystem);
      window.removeEventListener('storage', onStorage);
    };
  }, [applyAppearance]);

  useEffect(() => {
    let active = true;
    const syncLoaded = () => {
      const rev = getLocaleRevision();
      if (!active) return;
      setState((prev) => (prev.localeVersion === rev ? prev : { ...prev, localeVersion: rev }));
    };
    const off = onLocaleLoaded(syncLoaded);
    syncLoaded();
    void ensureLocaleLoaded(state.locale);
    return () => {
      active = false;
      off();
    };
  }, [state.locale]);

  const syncPrefs = useCallback(
    (u: UserDTO, version: number) => {
      if (version !== revision.current || !u.preferences || !Object.keys(u.preferences).length)
        return;
      const next = parsePrefs(u.preferences, appearance.current);
      if (Object.entries(next).some(([k, v]) => appearance.current[k as keyof Appearance] !== v))
        applyAppearance(next);
    },
    [applyAppearance],
  );

  const changePref = useCallback(
    <K extends keyof Appearance>(key: K, value: Appearance[K]) => {
      revision.current++;
      applyAppearance({ ...appearance.current, [key]: value });
      if (!state.authenticated) return;
      const field =
        key === 'themeMode'
          ? 'theme'
          : key === 'railMode'
            ? 'rail_mode'
            : key === 'desktopNotifications'
              ? 'desktop_notifications'
              : key;
      pendingSave.current = pendingSave.current
        .then(async () => {
          await api.auth.updateProfile({ preferences: { [field]: value } });
        })
        .catch(() =>
          toast((messages[appearance.current.locale] ?? messages['en-US']).errors.sync, 'error'),
        );
    },
    [state.authenticated, applyAppearance, toast],
  );

  const toggleTheme = useCallback(
    (mode?: Appearance['themeMode']) => {
      changePref(
        'themeMode',
        mode ?? (resolved(appearance.current.themeMode) === 'dark' ? 'light' : 'dark'),
      );
    },
    [changePref],
  );

  useEffect(() => {
    policiesRef.current = state.policies;
  }, [state.policies]);

  // Apply site branding (title, SEO meta tags, favicon & app icons) dynamically.
  useEffect(() => {
    const branding = state.branding;
    const seoTitle = branding?.site_seo_title?.trim();
    const title =
      seoTitle ||
      (state.siteSubtitle ? `${state.brand} - ${state.siteSubtitle}` : state.brand || 'MeowPan');
    if (title) document.title = title;

    const setMeta = (name: string, content?: string) => {
      const value = content?.trim();
      let el = document.querySelector<HTMLMetaElement>(`meta[name="${name}"]`);
      if (!value) {
        if (el && el.dataset.mpDynamic === '1') el.remove();
        return;
      }
      if (!el) {
        el = document.createElement('meta');
        el.name = name;
        el.dataset.mpDynamic = '1';
        document.head.appendChild(el);
      }
      el.content = value;
    };
    setMeta('description', branding?.site_seo_description || state.siteSubtitle);
    setMeta('keywords', branding?.site_seo_keywords);

    const setLink = (rel: string, href?: string) => {
      const value = href?.trim();
      if (!value) return;
      let el = document.querySelector<HTMLLinkElement>(`link[rel="${rel}"]`);
      if (!el) {
        el = document.createElement('link');
        el.rel = rel;
        document.head.appendChild(el);
      }
      el.href = apiUrl(value);
    };
    if (branding?.site_favicon) setLink('icon', branding.site_favicon);
    if (branding?.site_icon_192) setLink('apple-touch-icon', branding.site_icon_192);
  }, [state.brand, state.siteSubtitle, state.branding]);

  // R7: Esc closes ONLY topmost layer (menu -> modal -> popover -> overlay) and restores focus
  useEffect(() => {
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Tab' && modal) {
        const focusable = Array.from(
          document.querySelectorAll<HTMLElement>(
            '#modal-box :is(input,button,a[href],textarea,[tabindex]):not([disabled],[tabindex="-1"])',
          ),
        ).filter((el) => el.getClientRects().length);
        const first = focusable[0],
          last = focusable.at(-1);
        if (
          first &&
          last &&
          (!document.getElementById('modal-box')?.contains(document.activeElement) ||
            document.activeElement === (event.shiftKey ? first : last))
        ) {
          event.preventDefault();
          (event.shiftKey ? last : first).focus();
        }
      }
      if (event.defaultPrevented || event.key !== 'Escape') return;
      if (menu) {
        setMenu(null);
        return;
      }
      if (modal) {
        setModal(null);
        lastFocusRef.current?.focus();
        return;
      }
      setState((prev) => {
        if (prev.activePopover) return { ...prev, activePopover: null };
        if (prev.overlay && prev.overlay !== 'share' && prev.authenticated) {
          return { ...prev, overlay: null };
        }
        return prev;
      });
    };
    window.addEventListener('keydown', closeOnEscape);
    return () => window.removeEventListener('keydown', closeOnEscape);
  }, [menu, modal]);

  useEffect(() => {
    if (!menu) return;
    const closeOnPointerDown = (event: PointerEvent) => {
      if ((event.target as HTMLElement | null)?.closest('#context-menu')) return;
      setMenu(null);
    };
    const content = document.getElementById('content-scroll');
    const top = content?.scrollTop;
    const closeOnScroll = (event: Event) => {
      // Ignore a queued scroll event from revealing the trigger, and scrolling
      // inside the menu or the inspector.
      if (event.target === document || (event.target === content && content?.scrollTop !== top))
        setMenu(null);
    };
    window.addEventListener('pointerdown', closeOnPointerDown);
    window.addEventListener('scroll', closeOnScroll, true);
    return () => {
      window.removeEventListener('pointerdown', closeOnPointerDown);
      window.removeEventListener('scroll', closeOnScroll, true);
    };
  }, [menu]);

  useEffect(() => {
    const active = timers.current;
    return () => {
      active.forEach((id) => window.clearTimeout(id));
    };
  }, []);

  const set = useCallback<SetState>(
    (key, value) => {
      if (Object.hasOwn(savedPrefs, key)) {
        const pref = key as keyof Appearance;
        const next =
          typeof value === 'function'
            ? value(appearance.current[pref] as AppState[typeof key])
            : value;
        changePref(pref, next as Appearance[typeof pref]);
        return;
      }
      setState((prev) =>
        changeWorkspace(prev, {
          [key]: typeof value === 'function' ? value(prev[key]) : value,
        }),
      );
    },
    [changePref],
  );

  const patch = useCallback(
    (partial: Partial<AppState>) => {
      if (partial.theme || partial.seed || partial.shape || partial.density || partial.locale) {
        applyAppearance(
          parsePrefs(
            { ...partial, themeMode: partial.themeMode ?? partial.theme },
            appearance.current,
          ),
          false,
        );
      }
      setState((prev) => changeWorkspace(prev, partial));
    },
    [applyAppearance],
  );

  const navigatePath = useCallback((path: string) => {
    if (
      typeof window !== 'undefined' &&
      location.pathname + location.search + location.hash !== path
    ) {
      window.history.pushState({}, '', path);
    }
  }, []);

  const syncLocation = useCallback(() => {
    const loc = parseInitialLocation();
    const path = location.pathname;
    setMenu(null);
    setModal(null);
    setState((prev) => ({
      ...prev,
      ...loc,
      category: null,
      adminPath: loc.nav === 'admin' ? path + location.search : path,
      profileTab:
        location.hash === '#dav'
          ? 'dav'
          : location.hash === '#security'
            ? 'security'
            : prev.profileTab,
      settingsTab:
        path === '/profile'
          ? location.hash === '#security'
            ? 'security'
            : location.hash === '#dav'
              ? 'files'
              : 'account'
          : prev.settingsTab,
      activePopover: null,
      authMode: path === '/register' || prev.needsSetup ? 'register' : 'login',
      overlay:
        prev.authenticated && (loc.overlay === 'auth' || loc.overlay === 'home')
          ? null
          : loc.overlay,
    }));
  }, []);
  const finishLogin = useCallback(
    (user?: UserDTO) => {
      if (user) {
        setAuthHint(true);
        syncPrefs(user, revision.current);
        setState((prev) => {
          if (prev.user.id !== user.id) invalidateBrowseCache();
          return {
            ...prev,
            authenticated: true,
            authReady: true,
            needsSetup: false,
            ...(prev.user.id === user.id
              ? {}
              : { ...accountFiles, ...workspaceDefaultsFor(user.preferences) }),
            user: mapUserDTO(user),
          };
        });
      }
      history.replaceState({}, '', loginRedirect());
      syncLocation();
    },
    [syncLocation, syncPrefs],
  );
  const goAdmin = useCallback(
    (path: string) => {
      navigatePath(path);
      syncLocation();
    },
    [navigatePath, syncLocation],
  );

  useEffect(() => {
    if (
      !state.authReady ||
      state.authenticated ||
      !['admin', 'profile', 'billing', 'settings'].includes(state.nav)
    )
      return;
    const target = location.pathname + location.search + location.hash;
    history.replaceState({}, '', '/login?redirect=' + encodeURIComponent(target));
    window.dispatchEvent(new PopStateEvent('popstate'));
  }, [state.authReady, state.authenticated, state.nav, state.adminPath]);

  const applyUserQuota = useCallback((u: UserDTO) => {
    const limit = Number(u.quota_limit_bytes);
    const used = Number(u.quota_used_bytes) || 0;
    const reserved = Number(u.quota_reserved_bytes) || 0;
    return {
      user: mapUserDTO(u),
      quotaLimitBytes: limit,
      quotaUsedBytes: used,
      quotaReservedBytes: reserved,
      quotaUsedGB: used / 1e9,
      quotaTotalGB: limit / 1e9,
    };
  }, []);

  const { refreshFiles, turnFilePage } = useFileListing(state, setState, mapNodeDTO);

  const countsRequest = useRef(0);
  const shareRequest = useRef(0);
  const trashRequest = useRef(0);
  const refreshCounts = useCallback(async () => {
    const session = sessionVersion.current;
    const request = ++countsRequest.current;
    const shares = shareRequest.current;
    const trash = trashRequest.current;
    try {
      const counts = await api.workspaceCounts();
      if (session !== sessionVersion.current || request !== countsRequest.current) return;
      const updateShares = shares === shareRequest.current;
      const updateTrash = trash === trashRequest.current;
      setState((prev) => ({
        ...prev,
        shareCount: updateShares ? counts.shares : prev.shareCount,
        trashCount: updateTrash ? counts.trash : prev.trashCount,
      }));
    } catch {
      // Badges remain unknown until the corresponding collection loads.
    }
  }, []);

  const setShareCount = useCallback(
    (total: number) => {
      shareRequest.current++;
      set('shareCount', total);
    },
    [set],
  );
  const setTrashCount = useCallback(
    (total: number) => {
      trashRequest.current++;
      set('trashCount', total);
    },
    [set],
  );
  const mine = state.nav === 'shares' && state.shareTab === 'mine';
  const shareList = useCollectionPage(
    mine ? workspaceOwner : undefined,
    query({
      filter: state.shareFilter,
      status: state.shareStatus,
      q: state.shareSearch.trim(),
    }).slice(1),
    api.shares.page,
    setShareCount,
  );
  const trashList = useCollectionPage(
    state.nav === 'trash' ? workspaceOwner : undefined,
    query({ q: state.trashSearch.trim() }).slice(1),
    api.trash.page,
    setTrashCount,
  );
  const { refresh: reloadShares } = shareList;
  const { refresh: reloadTrash } = trashList;
  const refreshCategories = categories.refresh;
  const refreshShares = mine && workspaceOwner ? reloadShares : refreshCounts;
  const refreshTrash = useCallback(
    async (removed?: string[] | 'all') => {
      if (removed) {
        setState((prev) => {
          if (prev.nav !== 'trash') return prev;
          const selectedIds = new Set(prev.selectedIds);
          if (removed === 'all') selectedIds.clear();
          else removed.forEach((id) => selectedIds.delete(id));
          return { ...prev, selectedIds };
        });
      }
      await Promise.all([reloadTrash(), refreshCategories(), refreshCounts()]);
    },
    [reloadTrash, refreshCategories, refreshCounts],
  );
  const refreshAfterTrash = useCallback(async () => {
    await Promise.all([refreshFiles(), refreshTrash(), reloadShares()]);
  }, [refreshFiles, refreshTrash, reloadShares]);

  const refreshUser = useCallback(async () => {
    const session = sessionVersion.current;
    const version = revision.current;
    await pendingSave.current;
    try {
      const [me, sessions, policies] = await Promise.all([
        api.auth.me(),
        api.auth.listSessions().catch(() => [] as SessionDTO[]),
        api.policies.list().catch(() => [] as PolicyDTO[]),
      ]);
      if (session !== sessionVersion.current) return;
      syncPrefs(me.user, version);
      const mappedPolicies = policies.length > 0 ? policies.map(mapPolicyDTO) : policiesRef.current;
      const defPol =
        mappedPolicies.find((p) => p.isDefault && p.enabled) ??
        mappedPolicies.find((p) => p.enabled) ??
        mappedPolicies[0];
      setState((prev) => {
        if (prev.user.id !== me.user.id) invalidateBrowseCache();
        const current =
          prev.authenticated && prev.user.id === me.user.id
            ? mappedPolicies.find((p) => p.enabled && p.id === prev.defaultPolicyId)
            : undefined;
        return {
          ...prev,
          authenticated: true,
          authReady: true,
          ...(prev.user.id === me.user.id
            ? {}
            : { ...accountFiles, ...workspaceDefaultsFor(me.user.preferences) }),
          ...applyUserQuota(me.user),
          manualPolicyId:
            prev.user.id === me.user.id &&
            mappedPolicies.some((p) => p.id === prev.manualPolicyId && p.enabled)
              ? prev.manualPolicyId
              : '',
          identities: me.identities ?? [],
          sessions: sessions.map(mapSessionDTO),
          policies: mappedPolicies,
          defaultPolicy: current?.value ?? defPol?.value ?? prev.defaultPolicy,
          defaultPolicyId: current?.id ?? defPol?.id ?? prev.defaultPolicyId,
        };
      });
    } catch {
      // Session expired or unauthenticated
    }
  }, [applyUserQuota, syncPrefs]);

  const refreshQuota = useCallback(async () => {
    const session = sessionVersion.current;
    const me = await api.auth.me().catch(() => null);
    if (!me || session !== sessionVersion.current) return;
    const quota = applyUserQuota(me.user);
    setState((prev) =>
      prev.authenticated && prev.user.id === me.user.id
        ? { ...prev, ...quota, user: prev.user }
        : prev,
    );
  }, [applyUserQuota]);
  const jobFeed = useJobFeed(state, setState, refreshFiles, refreshQuota);
  const { refreshJobs } = jobFeed;

  useEffect(() => {
    if (!workspaceOwner) return;
    const timer = window.setTimeout(() => void refreshCounts(), 0);
    return () => window.clearTimeout(timer);
  }, [workspaceOwner, refreshCounts]);

  const refreshBootstrap = useCallback(async () => {
    try {
      const session = sessionVersion.current;
      const boot = await api.bootstrap();
      if (session !== sessionVersion.current) return;
      const policies = boot.policies?.map(mapPolicyDTO) ?? [];
      const def = policies.find((p) => p.enabled && p.isDefault) ?? policies.find((p) => p.enabled);
      setState((prev) => {
        if (boot.user && prev.user.id !== boot.user.id) invalidateBrowseCache();
        const current = prev.policies.find((p) => p.id === prev.defaultPolicyId);
        const selected =
          current && !current.isDefault
            ? policies.find((p) => p.enabled && p.id === current.id)
            : undefined;
        return {
          ...prev,
          features: boot.features,
          captcha: boot.captcha,
          requireEmailVerification: Boolean(
            boot.features.email_verification_required || boot.branding?.require_email_verification,
          ),
          oauthProviders: boot.oauth_providers ?? [],
          brand: boot.brand,
          siteSubtitle: boot.site_subtitle,
          siteAnnouncement: boot.site_announcement,
          branding: boot.branding,
          ...(boot.user && prev.user.id !== boot.user.id
            ? { ...accountFiles, ...workspaceDefaultsFor(boot.user.preferences) }
            : {}),
          ...(boot.user ? applyUserQuota(boot.user) : {}),
          manualPolicyId:
            boot.user?.id === prev.user.id &&
            policies.some((p) => p.id === prev.manualPolicyId && p.enabled)
              ? prev.manualPolicyId
              : '',
          ...(def
            ? {
                policies,
                defaultPolicy: selected?.value ?? def.value,
                defaultPolicyId: selected?.id ?? def.id ?? prev.defaultPolicyId,
              }
            : {}),
        };
      });
    } catch {
      toast(pickLocale(appearance.current.locale, workspaceText).bootstrapError, 'error');
    }
  }, [applyUserQuota, toast]);

  // Initial bootstrap on mount + OAuth callback feedback
  useEffect(() => {
    let active = true;
    const params = new URLSearchParams(window.location.search);
    const oauthErr = params.get('oauth_error');
    const oauthOk = params.get('oauth');
    const copy = pickLocale(appearance.current.locale, workspaceText);
    if (oauthErr) {
      const reason = Object.hasOwn(copy.oauth, oauthErr)
        ? copy.oauth[oauthErr as keyof typeof copy.oauth]
        : `${copy.authFailed} (${oauthErr})`;
      toast(reason, 'error');
      params.delete('account_added');
    } else if (oauthOk === 'bound') {
      toast(copy.linked, 'success');
    }
    if (oauthErr || oauthOk === 'bound') {
      params.delete('oauth_error');
      params.delete('oauth');
      const url = new URL(location.href);
      url.search = params.toString();
      window.history.replaceState({}, '', url);
    }

    void (async () => {
      try {
        const version = revision.current;
        const boot = await api.bootstrap({ useEarly: true });
        if (!active) return;
        const mappedPolicies =
          boot.policies && boot.policies.length > 0
            ? boot.policies.map(mapPolicyDTO)
            : initialState.policies;
        policiesRef.current = mappedPolicies;
        const defPol =
          mappedPolicies.find((p) => p.isDefault && p.enabled) ??
          mappedPolicies.find((p) => p.enabled) ??
          mappedPolicies[0];

        if (boot.authenticated && boot.user) {
          setAuthHint(true);
          syncPrefs(boot.user, version);
          if (location.pathname === '/login' && params.has('redirect')) finishLogin();
          const loc = parseInitialLocation();
          setState((prev) => ({
            ...prev,
            authReady: true,
            authenticated: true,
            nav: loc.nav,
            needsSetup: false,
            brand: boot.brand,
            siteSubtitle: boot.site_subtitle,
            siteAnnouncement: boot.site_announcement,
            branding: boot.branding,
            features: boot.features,
            captcha: boot.captcha,
            requireEmailVerification: Boolean(
              boot.features.email_verification_required ||
              boot.branding?.require_email_verification,
            ),
            oauthProviders: boot.oauth_providers ?? [],
            policies: mappedPolicies,
            defaultPolicy: defPol?.value ?? prev.defaultPolicy,
            defaultPolicyId: defPol?.id ?? prev.defaultPolicyId,
            ...applyUserQuota(boot.user!),
            ...workspaceDefaultsFor(boot.user!.preferences),
            overlay: loc.guestShareToken
              ? 'share'
              : loc.overlay === 'docs' ||
                  (loc.overlay === 'download' && boot.features.download_enabled)
                ? loc.overlay
                : null,
          }));
        } else {
          setAuthHint(false);
          invalidateBrowseCache();
          const loc = parseInitialLocation();
          const needsSetup = boot.needs_setup === true;
          setState((prev) => ({
            ...prev,
            authReady: true,
            authenticated: false,
            needsSetup,
            authMode: needsSetup ? 'register' : prev.authMode,
            brand: boot.brand,
            siteSubtitle: boot.site_subtitle,
            siteAnnouncement: boot.site_announcement,
            branding: boot.branding,
            features: boot.features,
            captcha: boot.captcha,
            requireEmailVerification: Boolean(
              boot.features.email_verification_required ||
              boot.branding?.require_email_verification,
            ),
            oauthProviders: boot.oauth_providers ?? [],
            policies: mappedPolicies,
            defaultPolicy: defPol?.value ?? prev.defaultPolicy,
            defaultPolicyId: defPol?.id ?? prev.defaultPolicyId,
            ...accountFiles,
            overlay:
              loc.nav === 'admin'
                ? null
                : loc.guestShareToken
                  ? 'share'
                  : needsSetup || loc.overlay === 'auth' || loc.overlay === 'docs'
                    ? loc.overlay === 'docs' && !needsSetup
                      ? 'docs'
                      : 'auth'
                    : loc.overlay === 'download' && boot.features.download_enabled
                      ? 'download'
                      : 'home',
          }));
        }
      } catch {
        if (!active) return;
        setState((prev) => ({ ...prev, bootstrapFailed: true }));
      }
    })();

    const onPopState = syncLocation;
    window.addEventListener('popstate', onPopState);
    return () => {
      active = false;
      window.removeEventListener('popstate', onPopState);
    };
  }, [applyUserQuota, syncPrefs, syncLocation, finishLogin, toast]);

  const logout = useCallback(async () => {
    sessionVersion.current++;
    setAuthHint(false);
    invalidateBrowseCache();
    setToasts([]);
    setModal(null);
    try {
      await pendingSave.current;
      await api.auth.logout();
    } catch {
      // Clear local state regardless
    }
    setState((prev) => ({
      ...prev,
      authenticated: false,
      nav: 'files',
      authMode: 'login',
      user: EMPTY_USER,
      ...accountFiles,
      ...workspaceDefaultsFor(),
      defaultPolicy: '',
      defaultPolicyId: '',
      policies: [],
      sessions: [],
      profileTab: 'overview',
      identities: [],
      overlay: 'auth',
      activePopover: null,
    }));
    navigatePath('/login');
    toast(pickLocale(appearance.current.locale, workspaceText).signedOut);
  }, [navigatePath, toast]);

  const openMenu = useCallback(
    (x: number, y: number, items: MenuItem[]) => setMenu({ x, y, items }),
    [],
  );
  const closeMenu = useCallback(() => setMenu(null), []);
  const openModal = useCallback((node: ReactNode) => {
    lastFocusRef.current = document.activeElement as HTMLElement | null;
    setModal(node);
  }, []);
  useLayoutEffect(() => {
    if (!modal) return;
    const box = document.getElementById('modal-box');
    if (box && !box.contains(document.activeElement))
      box
        .querySelector<HTMLElement>(
          'input:not([disabled],[type="hidden"]),textarea,button:not([disabled])',
        )
        ?.focus({ preventScroll: true });
  }, [modal]);
  const closeModal = useCallback(() => {
    setModal(null);
    lastFocusRef.current?.focus();
  }, []);
  const openOverlay = useCallback(
    (key: OverlayKey) => {
      setState((prev) => ({ ...prev, overlay: key, activePopover: null }));
      if (key === 'auth') navigatePath('/login');
      else if (key === 'download') navigatePath('/download');
      else if (key === 'docs') navigatePath('/docs');
      else if (key === 'home') navigatePath('/');
    },
    [navigatePath],
  );
  const closeOverlay = useCallback(() => {
    setState((prev) => ({ ...prev, overlay: null, guestShareToken: null }));
    navigatePath('/');
  }, [navigatePath]);
  const goNav = useCallback(
    (key: NavKey) => {
      const normalized = key === 'profile' ? 'settings' : key;
      setState((prev) => ({
        ...prev,
        nav: normalized,
        ...(key === 'profile' ? { settingsTab: 'account' as const } : {}),
        appealReportId: undefined,
        category: null,
        transferForceVisible:
          prev.transferForceVisible &&
          (key !== 'settings' ||
            jobFeed.active() ||
            prev.transfers.some((t) => t.status !== 'done' && t.status !== 'canceled')),
        fileTarget: null,
        overlay: prev.authenticated ? null : prev.overlay,
        activePopover: null,
        selectedIds: new Set(),
      }));
      document.getElementById('content-scroll')?.scrollTo(0, 0);
      if (key === 'admin') goAdmin('/admin');
      else if (key === 'profile' || key === 'settings') navigatePath('/settings');
      else if (key === 'billing') navigatePath('/billing');
      else navigatePath('/');
    },
    [navigatePath, goAdmin, jobFeed],
  );

  const value = useMemo<AppContextValue>(
    () => ({
      state,
      categories,
      set,
      patch,
      toggleTheme,
      goAdmin,
      finishLogin,
      refreshBootstrap,
      toast,
      openModal,
      closeModal,
      openMenu,
      closeMenu,
      openOverlay,
      closeOverlay,
      goNav,
      navigatePath,
      refreshFiles,
      turnFilePage,
      shareList,
      trashList,
      refreshShares,
      refreshTrash,
      jobFeed,
      refreshJobs,
      refreshUser,
      refreshCounts,
      refreshAfterTrash,
      logout,
    }),
    [
      state,
      categories,
      set,
      patch,
      toggleTheme,
      goAdmin,
      finishLogin,
      refreshBootstrap,
      toast,
      openModal,
      closeModal,
      openMenu,
      closeMenu,
      openOverlay,
      closeOverlay,
      goNav,
      navigatePath,
      refreshFiles,
      turnFilePage,
      shareList,
      trashList,
      refreshShares,
      refreshTrash,
      jobFeed,
      refreshJobs,
      refreshUser,
      refreshCounts,
      refreshAfterTrash,
      logout,
    ],
  );

  return (
    <AppContext.Provider value={value}>
      {children}
      <div
        id="modal-root"
        role="dialog"
        aria-modal="true"
        className={
          modal
            ? 'mp-backdrop-fade fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-[2px]'
            : 'hidden'
        }
        onClick={(e) => {
          if (e.target === e.currentTarget) closeModal();
        }}
      >
        <div
          id="modal-box"
          className="md-dialog animate-dialog w-full max-w-[512px] overflow-hidden rounded-[20px]"
        >
          {modal}
        </div>
      </div>
      <div
        id="context-menu"
        role="menu"
        className={`md-dropdown-menu fixed z-50 w-52 rounded-2xl p-1.5${menu ? ' open' : ' hidden'}`}
        style={
          menu
            ? {
                left: Math.max(8, Math.min(menu.x, window.innerWidth - 208 - 8)),
                top: Math.max(
                  8,
                  Math.min(menu.y, window.innerHeight - menu.items.length * 38 - 12),
                ),
              }
            : undefined
        }
      >
        {menu?.items.map((item) => (
          <div key={item.label}>
            {item.divider ? <div className="my-1 mp-hairline-t" /> : null}
            <button
              type="button"
              role="menuitem"
              className={`md-btn-text md-ripple flex w-full items-center gap-2.5 rounded-[10px] px-3 py-2 text-left text-[13px] ${
                item.danger ? 'text-[var(--rx-red-11)]' : ''
              }`}
              onClick={() => {
                setMenu(null);
                item.onClick();
              }}
            >
              <Icon name={item.icon} className="h-4 w-4" />
              <span>
                {state.locale === 'zh-CN'
                  ? item.label
                  : ((fileActionsByLocale[state.locale] ?? fileActionsByLocale['en-US'])?.[
                      item.label
                    ] ?? item.label)}
              </span>
            </button>
          </div>
        ))}
      </div>
      <div
        id="toast-container"
        aria-live="polite"
        aria-atomic="false"
        className="pointer-events-none fixed bottom-[88px] right-4 z-50 flex max-w-[calc(100vw-32px)] flex-col gap-2 break-words lg:bottom-6 lg:right-6"
      >
        {toasts
          .filter(
            (t) => !t.action?.owner || (t.action.owner === state.user.id && state.authenticated),
          )
          .map((t) => (
            <div
              key={t.id}
              role="status"
              className="mp-toast-enter pointer-events-none flex items-center gap-2.5 rounded-2xl px-4 py-3 text-[13px] font-medium shadow-lg"
              style={{
                backgroundColor:
                  t.variant === 'error'
                    ? 'var(--rx-red-12)'
                    : t.variant === 'success'
                      ? 'var(--rx-green-12)'
                      : 'var(--md-on-surface)',
                color:
                  t.variant === 'error'
                    ? 'var(--rx-red-2)'
                    : t.variant === 'success'
                      ? 'var(--rx-green-2)'
                      : 'var(--md-surface-sheet)',
              }}
            >
              <Icon
                name={t.variant === 'error' ? 'alert-circle' : 'check-circle-2'}
                className="h-4 w-4 shrink-0"
              />
              <span>{t.message}</span>
              {t.action && (
                <button
                  type="button"
                  className="pointer-events-auto -my-2 -mr-1 shrink-0 rounded-lg px-2 py-2 font-semibold underline underline-offset-4 hover:bg-[var(--md-ripple)]"
                  onClick={() => {
                    setToasts((prev) => prev.filter((item) => item.id !== t.id));
                    t.action?.run();
                  }}
                >
                  {t.action.label}
                </button>
              )}
            </div>
          ))}
      </div>
    </AppContext.Provider>
  );
}

export function useApp(): AppContextValue {
  const ctx = useContext(AppContext);
  if (!ctx) throw new Error('useApp must be used inside AppProvider');
  return ctx;
}
