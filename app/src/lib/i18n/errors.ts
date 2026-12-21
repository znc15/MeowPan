import { ApiError, formatApiErrorMessage, formatShortfall } from '../api';
import { storageDriverLabel } from '../connectors';
import { messages, type Locale } from './index';

/** zh-CN keeps the server's own wording; every other locale reads its own copy below. */
function chinese(locale: Locale) {
  return locale === 'zh-CN';
}

const han = /\p{Script=Han}/u;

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
  return (!chinese(locale) && englishDrivers[driver]) || storageDriverLabel(driver);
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
  if (chinese(locale) || locale === 'zh-TW') return message;
  return probeMessages[message] ?? (han.test(message) ? messages[locale].errors.sync : message);
}

type ErrorCopy = {
  network: string;
  generic: string;
  totalSize: string;
  mimeType: string;
  currentPassword: string;
  name: string;
  bio: string;
  rateLimited: (seconds: number) => string;
  quota: (shortfall: string) => string;
  locked: string;
  codes: Record<string, string>;
};

const en: ErrorCopy = {
  network: 'Check your connection and try again.',
  generic: 'Request failed. Try again later.',
  totalSize: 'This file exceeds the file size limit.',
  mimeType: 'The destination storage does not accept this file type.',
  currentPassword: 'Check your current password.',
  name: 'Use 1 to 120 characters for your display name.',
  bio: 'Use up to 2,000 characters for your bio.',
  rateLimited: (s) => `Too many requests. Try again in ${s} s.`,
  quota: (short) => `Not enough storage. Free up ${short}.`,
  locked: 'The file or folder is locked.',
  codes: {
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
  },
};

const zhTW: ErrorCopy = {
  network: '請檢查網路連線後重試',
  generic: '請求失敗，請稍後重試',
  totalSize: '檔案超過單檔大小上限',
  mimeType: '目標儲存策略不接受此檔案類型',
  currentPassword: '請確認目前密碼',
  name: '顯示名稱需為 1 到 120 個字元',
  bio: '個人簡介最多 2000 個字元',
  rateLimited: (s) => `操作過於頻繁，請在 ${s} 秒後重試`,
  quota: (short) => `空間不足，還需 ${short}`,
  locked: '檔案或資料夾已鎖定',
  codes: {
    INVALID_ARGUMENT: '請檢查填寫的內容',
    SESSION_EXPIRED: '登入狀態已失效，請重新登入',
    PERMISSION_DENIED: '沒有執行此操作的權限',
    RESOURCE_NOT_FOUND: '此項目已不存在',
    NAME_CONFLICT: '已有同名的檔案或資料夾',
    QUOTA_EXCEEDED: '儲存空間不足',
    VERSION_CONFLICT: '內容已被更新，請重新整理後重試',
    DRIVE_REAUTH_REQUIRED: '雲端硬碟授權已失效，請聯絡管理員重新授權',
    RATE_LIMITED: '請求過於頻繁，請稍後重試',
    PROVIDER_ERROR: '儲存服務無法完成此請求',
    STORAGE_UNAVAILABLE: '儲存節點暫不可用，請稍後重試',
    CURSOR_EXPIRED: '分頁已過期，請重新整理後繼續',
    IDEMPOTENCY_CONFLICT: '此請求與先前的請求衝突',
    INTERNAL_ERROR: '伺服器錯誤，請稍後重試',
  },
};

const ja: ErrorCopy = {
  network: '接続を確認してからもう一度お試しください',
  generic: 'リクエストに失敗しました。しばらくしてからお試しください',
  totalSize: 'このファイルはサイズ上限を超えています',
  mimeType: '保存先のストレージはこの形式に対応していません',
  currentPassword: '現在のパスワードを確認してください',
  name: '表示名は 1 から 120 文字で入力してください',
  bio: '自己紹介は 2000 文字以内で入力してください',
  rateLimited: (s) => `操作が多すぎます。${s} 秒後にお試しください`,
  quota: (short) => `容量が不足しています。あと ${short} 必要です`,
  locked: 'ファイルまたはフォルダーはロックされています',
  codes: {
    INVALID_ARGUMENT: '入力内容を確認してください',
    SESSION_EXPIRED: 'セッションの有効期限が切れました。再度ログインしてください',
    PERMISSION_DENIED: 'この操作を行う権限がありません',
    RESOURCE_NOT_FOUND: 'この項目はすでに存在しません',
    NAME_CONFLICT: '同じ名前のファイルまたはフォルダーがすでにあります',
    QUOTA_EXCEEDED: 'ストレージの空き容量が不足しています',
    VERSION_CONFLICT: '内容が更新されました。再読み込みしてお試しください',
    DRIVE_REAUTH_REQUIRED: 'クラウドドライブの認証が切れています。管理者に再接続を依頼してください',
    RATE_LIMITED: 'リクエストが多すぎます。しばらくしてからお試しください',
    PROVIDER_ERROR: 'ストレージがこのリクエストを完了できませんでした',
    STORAGE_UNAVAILABLE: 'ストレージを利用できません。しばらくしてからお試しください',
    CURSOR_EXPIRED: '一覧の有効期限が切れました。再読み込みしてください',
    IDEMPOTENCY_CONFLICT: 'このリクエストは以前のものと競合しています',
    INTERNAL_ERROR: 'サーバーエラーです。しばらくしてからお試しください',
  },
};

const fr: ErrorCopy = {
  network: 'Vérifiez votre connexion puis réessayez.',
  generic: 'Échec de la requête. Réessayez plus tard.',
  totalSize: 'Ce fichier dépasse la limite de taille.',
  mimeType: 'Le stockage de destination refuse ce type de fichier.',
  currentPassword: 'Vérifiez votre mot de passe actuel.',
  name: 'Le nom affiché doit contenir entre 1 et 120 caractères.',
  bio: 'La biographie est limitée à 2 000 caractères.',
  rateLimited: (s) => `Trop de requêtes. Réessayez dans ${s} s.`,
  quota: (short) => `Espace insuffisant. Libérez ${short}.`,
  locked: 'Le fichier ou le dossier est verrouillé.',
  codes: {
    INVALID_ARGUMENT: 'Vérifiez les informations saisies.',
    SESSION_EXPIRED: 'Votre session a expiré. Reconnectez-vous.',
    PERMISSION_DENIED: 'Vous n’avez pas l’autorisation de faire cela.',
    RESOURCE_NOT_FOUND: 'Cet élément n’existe plus.',
    NAME_CONFLICT: 'Un élément portant ce nom existe déjà.',
    QUOTA_EXCEEDED: 'Espace de stockage insuffisant.',
    VERSION_CONFLICT: 'Cet élément a changé. Actualisez puis réessayez.',
    DRIVE_REAUTH_REQUIRED: 'Demandez à un administrateur de reconnecter le cloud.',
    RATE_LIMITED: 'Trop de requêtes. Réessayez plus tard.',
    PROVIDER_ERROR: 'Le fournisseur n’a pas pu traiter cette requête.',
    STORAGE_UNAVAILABLE: 'Stockage indisponible. Réessayez plus tard.',
    CURSOR_EXPIRED: 'Cette liste a expiré. Actualisez pour continuer.',
    IDEMPOTENCY_CONFLICT: 'Cette requête entre en conflit avec une précédente.',
    INTERNAL_ERROR: 'Erreur du serveur. Réessayez plus tard.',
  },
};

const de: ErrorCopy = {
  network: 'Prüfen Sie die Verbindung und versuchen Sie es erneut.',
  generic: 'Anfrage fehlgeschlagen. Versuchen Sie es später erneut.',
  totalSize: 'Diese Datei überschreitet die Größenbeschränkung.',
  mimeType: 'Der Zielspeicher akzeptiert diesen Dateityp nicht.',
  currentPassword: 'Prüfen Sie Ihr aktuelles Passwort.',
  name: 'Der Anzeigename muss 1 bis 120 Zeichen lang sein.',
  bio: 'Die Beschreibung umfasst höchstens 2.000 Zeichen.',
  rateLimited: (s) => `Zu viele Anfragen. Versuchen Sie es in ${s} s erneut.`,
  quota: (short) => `Speicher reicht nicht. Geben Sie ${short} frei.`,
  locked: 'Die Datei oder der Ordner ist gesperrt.',
  codes: {
    INVALID_ARGUMENT: 'Prüfen Sie Ihre Eingaben.',
    SESSION_EXPIRED: 'Ihre Sitzung ist abgelaufen. Melden Sie sich erneut an.',
    PERMISSION_DENIED: 'Sie haben keine Berechtigung dafür.',
    RESOURCE_NOT_FOUND: 'Dieses Element gibt es nicht mehr.',
    NAME_CONFLICT: 'Ein Element mit diesem Namen existiert bereits.',
    QUOTA_EXCEEDED: 'Nicht genügend Speicherplatz.',
    VERSION_CONFLICT:
      'Dieses Element wurde geändert. Aktualisieren Sie und versuchen Sie es erneut.',
    DRIVE_REAUTH_REQUIRED: 'Bitten Sie einen Administrator, das Cloud-Laufwerk neu zu verbinden.',
    RATE_LIMITED: 'Zu viele Anfragen. Versuchen Sie es später erneut.',
    PROVIDER_ERROR: 'Der Anbieter konnte die Anfrage nicht abschließen.',
    STORAGE_UNAVAILABLE: 'Speicher nicht verfügbar. Versuchen Sie es später erneut.',
    CURSOR_EXPIRED: 'Diese Liste ist abgelaufen. Aktualisieren Sie, um fortzufahren.',
    IDEMPOTENCY_CONFLICT: 'Diese Anfrage steht im Konflikt mit einer früheren.',
    INTERNAL_ERROR: 'Serverfehler. Versuchen Sie es später erneut.',
  },
};

const ko: ErrorCopy = {
  network: '연결을 확인한 뒤 다시 시도하십시오.',
  generic: '요청이 실패했습니다. 잠시 후 다시 시도하십시오.',
  totalSize: '이 파일은 크기 제한을 초과했습니다.',
  mimeType: '대상 저장소에서 이 파일 형식을 지원하지 않습니다.',
  currentPassword: '현재 비밀번호를 확인하십시오.',
  name: '표시 이름은 1자에서 120자 사이여야 합니다.',
  bio: '소개는 2000자까지 입력할 수 있습니다.',
  rateLimited: (s) => `요청이 너무 많습니다. ${s}초 후 다시 시도하십시오.`,
  quota: (short) => `공간이 부족합니다. ${short}를 확보하십시오.`,
  locked: '파일이나 폴더가 잠겨 있습니다.',
  codes: {
    INVALID_ARGUMENT: '입력한 내용을 확인하십시오.',
    SESSION_EXPIRED: '세션이 만료되었습니다. 다시 로그인하십시오.',
    PERMISSION_DENIED: '이 작업을 수행할 권한이 없습니다.',
    RESOURCE_NOT_FOUND: '이 항목은 더 이상 존재하지 않습니다.',
    NAME_CONFLICT: '같은 이름의 항목이 이미 있습니다.',
    QUOTA_EXCEEDED: '저장 공간이 부족합니다.',
    VERSION_CONFLICT: '항목이 변경되었습니다. 새로 고친 뒤 다시 시도하십시오.',
    DRIVE_REAUTH_REQUIRED:
      '클라우드 드라이브 인증이 만료되었습니다. 관리자에게 재연결을 요청하십시오.',
    RATE_LIMITED: '요청이 너무 많습니다. 잠시 후 다시 시도하십시오.',
    PROVIDER_ERROR: '저장소에서 이 요청을 완료하지 못했습니다.',
    STORAGE_UNAVAILABLE: '저장소를 사용할 수 없습니다. 잠시 후 다시 시도하십시오.',
    CURSOR_EXPIRED: '목록이 만료되었습니다. 새로 고친 뒤 계속하십시오.',
    IDEMPOTENCY_CONFLICT: '이 요청은 이전 요청과 충돌합니다.',
    INTERNAL_ERROR: '서버 오류입니다. 잠시 후 다시 시도하십시오.',
  },
};

const es: ErrorCopy = {
  network: 'Compruebe la conexión y vuelva a intentarlo.',
  generic: 'La solicitud falló. Inténtelo de nuevo más tarde.',
  totalSize: 'Este archivo supera el límite de tamaño.',
  mimeType: 'El almacenamiento de destino no acepta este tipo de archivo.',
  currentPassword: 'Compruebe su contraseña actual.',
  name: 'El nombre visible debe tener entre 1 y 120 caracteres.',
  bio: 'La biografía admite hasta 2000 caracteres.',
  rateLimited: (s) => `Demasiadas solicitudes. Vuelva a intentarlo en ${s} s.`,
  quota: (short) => `Espacio insuficiente. Libere ${short}.`,
  locked: 'El archivo o la carpeta está bloqueado.',
  codes: {
    INVALID_ARGUMENT: 'Compruebe los datos introducidos.',
    SESSION_EXPIRED: 'Su sesión caducó. Inicie sesión de nuevo.',
    PERMISSION_DENIED: 'No tiene permiso para hacer eso.',
    RESOURCE_NOT_FOUND: 'Este elemento ya no existe.',
    NAME_CONFLICT: 'Ya existe un elemento con este nombre.',
    QUOTA_EXCEEDED: 'No hay espacio de almacenamiento suficiente.',
    VERSION_CONFLICT: 'Este elemento cambió. Actualice y vuelva a intentarlo.',
    DRIVE_REAUTH_REQUIRED: 'Pida a un administrador que reconecte el disco en la nube.',
    RATE_LIMITED: 'Demasiadas solicitudes. Inténtelo de nuevo más tarde.',
    PROVIDER_ERROR: 'El proveedor no pudo completar esta solicitud.',
    STORAGE_UNAVAILABLE: 'Almacenamiento no disponible. Inténtelo más tarde.',
    CURSOR_EXPIRED: 'Esta lista caducó. Actualice para continuar.',
    IDEMPOTENCY_CONFLICT: 'Esta solicitud entra en conflicto con una anterior.',
    INTERNAL_ERROR: 'Error del servidor. Inténtelo de nuevo más tarde.',
  },
};

const copy: Record<Exclude<Locale, 'zh-CN'>, ErrorCopy> = {
  'zh-TW': zhTW,
  'en-US': en,
  'ja-JP': ja,
  'fr-FR': fr,
  'de-DE': de,
  'ko-KR': ko,
  'es-ES': es,
};

export function formatError(locale: Locale, error: unknown): string {
  const text = locale === 'zh-CN' ? formatChinese(error) : formatLocalized(locale, error);
  const id = error instanceof ApiError ? error.requestId : undefined;
  if (!id || locale === 'zh-CN') return text;
  return `${text} (Request ID: ${id})`;
}

function formatChinese(error: unknown): string {
  if (error instanceof TypeError) return '请检查网络连接后重试';
  if (!(error instanceof ApiError)) return formatApiErrorMessage(error);
  return Object.values(error.fieldErrors ?? {})[0] || formatApiErrorMessage(error);
}

function formatLocalized(locale: Exclude<Locale, 'zh-CN'>, error: unknown): string {
  const text = copy[locale];
  if (error instanceof TypeError) return text.network;
  if (!(error instanceof ApiError)) return text.generic;
  const fields = error.fieldErrors;
  if (fields?.total_size_bytes === '超过单文件大小上限') return text.totalSize;
  if (fields?.mime_type === '存储策略不接受该文件类型') return text.mimeType;
  if (fields?.current_password) return text.currentPassword;
  if (fields?.new_password) return messages[locale].errors.shortPassword;
  if (fields?.name) return text.name;
  if (fields?.bio) return text.bio;
  if (error.code === 'RATE_LIMITED' && error.retryAfterSeconds)
    return text.rateLimited(error.retryAfterSeconds);
  const required = Number(error.params?.required_bytes);
  if (error.code === 'QUOTA_EXCEEDED' && required > 0) return text.quota(formatShortfall(required));
  if (error.code === 'PERMISSION_DENIED' && error.message === '文件或目录已锁定')
    return text.locked;
  return text.codes[error.code] ?? (han.test(error.message) ? text.generic : error.message);
}
