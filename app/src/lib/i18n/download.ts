import type { Locale } from './index';

export type DownloadAppId = 'raidrive' | 'finder' | 'cyberduck' | 'infuse' | 'rclone';

export type DownloadCopy = {
  heading: string;
  windowsTitle: string;
  windowsDownload: string;
  windowsNote: string;
  davTitle: string;
  davCreate: string;
  davSignInCreate: string;
  apps: Record<DownloadAppId, { os: string; guide: string; action: string }>;
};

const zh: DownloadCopy = {
  heading: '客户端下载与挂载',
  windowsTitle: 'MeowPan Windows 同步',
  windowsDownload: '下载 Windows x64 版',
  windowsNote: '首次同步建议选择空文件夹。填写下方站点地址，使用个人设置创建的读写 API 令牌连接。',
  davTitle: 'WebDAV 挂载地址',
  davCreate: '创建 WebDAV 账号',
  davSignInCreate: '登录并创建 WebDAV 账号',
  apps: {
    raidrive: {
      os: 'Windows',
      guide:
        '点击添加，选择 NAS 下的 WebDAV。填写站点域名、端口与路径 /dav/，输入独立账号和密码后连接。',
      action: '前往下载',
    },
    finder: {
      os: 'macOS',
      guide: '按 ⌘ K 打开“连接服务器”，粘贴挂载地址。选择“注册用户”，输入 WebDAV 凭证。',
      action: '查看指南',
    },
    cyberduck: {
      os: 'macOS / Windows',
      guide:
        '新建连接，选择与站点协议一致的 WebDAV，输入主机与凭证，在更多选项中将路径设为 /dav/。',
      action: '前往下载',
    },
    infuse: {
      os: 'iPhone / iPad / Apple TV',
      guide:
        '在“添加文件”中选择 WebDAV，填写服务器和独立凭证，将路径设为 /dav/，保存后选择媒体目录。',
      action: '前往下载',
    },
    rclone: {
      os: '命令行',
      guide:
        '运行 rclone config 新建 remote，类型选 webdav，URL 填挂载地址，供应商选 other，按提示输入 WebDAV 凭证。',
      action: '前往下载',
    },
  },
};

const zhTW: DownloadCopy = {
  heading: '用戶端下載與掛載',
  windowsTitle: 'MeowPan Windows 同步',
  windowsDownload: '下載 Windows x64 版',
  windowsNote: '首次同步建議選擇空資料夾。填寫下方站台位址，使用個人設定建立的讀寫 API 權杖連線。',
  davTitle: 'WebDAV 掛載位址',
  davCreate: '建立 WebDAV 帳號',
  davSignInCreate: '登入並建立 WebDAV 帳號',
  apps: {
    raidrive: {
      os: 'Windows',
      guide:
        '點擊新增，選擇 NAS 下的 WebDAV。填寫站台網域、連接埠與路徑 /dav/，輸入獨立帳號與密碼後連線。',
      action: '前往下載',
    },
    finder: {
      os: 'macOS',
      guide: '按 ⌘ K 開啟「連接伺服器」，貼上掛載位址。選擇「註冊使用者」，輸入 WebDAV 認證。',
      action: '查看指引',
    },
    cyberduck: {
      os: 'macOS / Windows',
      guide:
        '新增連線，選擇與站台協定一致的 WebDAV，輸入主機與認證，在更多選項中將路徑設為 /dav/。',
      action: '前往下載',
    },
    infuse: {
      os: 'iPhone / iPad / Apple TV',
      guide:
        '在「新增檔案」中選擇 WebDAV，填寫伺服器與獨立認證，將路徑設為 /dav/，儲存後選擇媒體資料夾。',
      action: '前往下載',
    },
    rclone: {
      os: '命令列',
      guide:
        '執行 rclone config 新增 remote，類型選 webdav，URL 填掛載位址，供應商選 other，依提示輸入 WebDAV 認證。',
      action: '前往下載',
    },
  },
};

const en: DownloadCopy = {
  heading: 'Desktop apps and mounts',
  windowsTitle: 'MeowPan Sync for Windows',
  windowsDownload: 'Download Windows x64',
  windowsNote:
    'Start with an empty folder. Use the site address below and a read-write API token from Personal settings.',
  davTitle: 'WebDAV mount address',
  davCreate: 'Create WebDAV account',
  davSignInCreate: 'Sign in and create WebDAV account',
  apps: {
    raidrive: {
      os: 'Windows',
      guide:
        'Add a NAS WebDAV location. Enter the site host, port and the /dav/ path, then sign in with a WebDAV account.',
      action: 'Download',
    },
    finder: {
      os: 'macOS',
      guide:
        'Press ⌘ K to connect to a server, paste the mount address, choose a registered user and enter your WebDAV credentials.',
      action: 'Open guide',
    },
    cyberduck: {
      os: 'macOS / Windows',
      guide:
        'Create a connection with WebDAV matching the site protocol, enter the host and credentials, then set the path to /dav/.',
      action: 'Download',
    },
    infuse: {
      os: 'iPhone / iPad / Apple TV',
      guide:
        'Add a WebDAV source, enter the server and credentials, set the path to /dav/, save, then pick a media folder.',
      action: 'Download',
    },
    rclone: {
      os: 'Command line',
      guide:
        'Run rclone config, add a webdav remote, set the URL to the mount address, vendor to other, then enter your credentials.',
      action: 'Download',
    },
  },
};

const ja: DownloadCopy = {
  heading: 'クライアントアプリとマウント',
  windowsTitle: 'MeowPan Windows 同期',
  windowsDownload: 'Windows x64 版をダウンロード',
  windowsNote:
    '初回の同期には空のフォルダーを選んでください。下のサイトアドレスと、個人設定で作成した読み書き可能な API トークンを使って接続します。',
  davTitle: 'WebDAV マウントアドレス',
  davCreate: 'WebDAV アカウントを作成',
  davSignInCreate: 'ログインして WebDAV アカウントを作成',
  apps: {
    raidrive: {
      os: 'Windows',
      guide:
        '追加を選び、NAS の WebDAV を指定します。サイトのホスト名、ポート、パス /dav/ を入力し、WebDAV アカウントで接続してください。',
      action: 'ダウンロード',
    },
    finder: {
      os: 'macOS',
      guide:
        '⌘ K でサーバーに接続し、マウントアドレスを貼り付けます。登録ユーザーを選び、WebDAV の認証情報を入力してください。',
      action: 'ガイドを見る',
    },
    cyberduck: {
      os: 'macOS / Windows',
      guide:
        '接続を作成し、サイトと同じプロトコルの WebDAV を選びます。ホストと認証情報を入力し、パスを /dav/ に設定してください。',
      action: 'ダウンロード',
    },
    infuse: {
      os: 'iPhone / iPad / Apple TV',
      guide:
        'WebDAV を追加し、サーバーと認証情報を入力してパスを /dav/ に設定します。保存後にメディアフォルダーを選んでください。',
      action: 'ダウンロード',
    },
    rclone: {
      os: 'コマンドライン',
      guide:
        'rclone config を実行して webdav のリモートを追加します。URL にマウントアドレス、ベンダーに other を指定し、認証情報を入力してください。',
      action: 'ダウンロード',
    },
  },
};

const fr: DownloadCopy = {
  heading: 'Applications de bureau et montages',
  windowsTitle: 'MeowPan Sync pour Windows',
  windowsDownload: 'Télécharger Windows x64',
  windowsNote:
    'Choisissez un dossier vide pour la première synchronisation. Utilisez l’adresse du site ci-dessous et un jeton API en lecture et écriture créé dans Paramètres personnels.',
  davTitle: 'Adresse de montage WebDAV',
  davCreate: 'Créer un compte WebDAV',
  davSignInCreate: 'Se connecter et créer un compte WebDAV',
  apps: {
    raidrive: {
      os: 'Windows',
      guide:
        'Ajoutez un emplacement WebDAV de type NAS, puis saisissez l’hôte, le port et le chemin /dav/. Connectez-vous avec un compte WebDAV.',
      action: 'Télécharger',
    },
    finder: {
      os: 'macOS',
      guide:
        'Appuyez sur ⌘ K pour vous connecter à un serveur, collez l’adresse de montage, choisissez un utilisateur enregistré et saisissez vos identifiants WebDAV.',
      action: 'Ouvrir le guide',
    },
    cyberduck: {
      os: 'macOS / Windows',
      guide:
        'Créez une connexion WebDAV conforme au protocole du site, renseignez l’hôte et les identifiants, puis définissez le chemin sur /dav/.',
      action: 'Télécharger',
    },
    infuse: {
      os: 'iPhone / iPad / Apple TV',
      guide:
        'Ajoutez une source WebDAV, renseignez le serveur et les identifiants, définissez le chemin sur /dav/, enregistrez puis choisissez un dossier multimédia.',
      action: 'Télécharger',
    },
    rclone: {
      os: 'Ligne de commande',
      guide:
        'Lancez rclone config, ajoutez un remote webdav, renseignez l’URL de montage, choisissez other comme fournisseur puis saisissez vos identifiants.',
      action: 'Télécharger',
    },
  },
};

const de: DownloadCopy = {
  heading: 'Desktop-Apps und Laufwerke',
  windowsTitle: 'MeowPan Sync für Windows',
  windowsDownload: 'Windows x64 herunterladen',
  windowsNote:
    'Wählen Sie beim ersten Abgleich einen leeren Ordner. Nutzen Sie die Adresse unten und ein Lese- und Schreib-API-Token aus den persönlichen Einstellungen.',
  davTitle: 'WebDAV-Einbindung',
  davCreate: 'WebDAV-Konto anlegen',
  davSignInCreate: 'Anmelden und WebDAV-Konto anlegen',
  apps: {
    raidrive: {
      os: 'Windows',
      guide:
        'Fügen Sie einen WebDAV-Speicherort hinzu. Tragen Sie Host, Port und den Pfad /dav/ ein und melden Sie sich mit einem WebDAV-Konto an.',
      action: 'Herunterladen',
    },
    finder: {
      os: 'macOS',
      guide:
        'Drücken Sie ⌘ K, um einen Server zu verbinden, fügen Sie die Adresse ein, wählen Sie einen registrierten Benutzer und geben Sie Ihre WebDAV-Zugangsdaten ein.',
      action: 'Anleitung öffnen',
    },
    cyberduck: {
      os: 'macOS / Windows',
      guide:
        'Legen Sie eine WebDAV-Verbindung passend zum Protokoll der Site an, tragen Sie Host und Zugangsdaten ein und setzen Sie den Pfad auf /dav/.',
      action: 'Herunterladen',
    },
    infuse: {
      os: 'iPhone / iPad / Apple TV',
      guide:
        'Fügen Sie eine WebDAV-Quelle hinzu, tragen Sie Server und Zugangsdaten ein, setzen Sie den Pfad auf /dav/, speichern Sie und wählen Sie einen Medienordner.',
      action: 'Herunterladen',
    },
    rclone: {
      os: 'Kommandozeile',
      guide:
        'Starten Sie rclone config, legen Sie ein webdav-Remote an, tragen Sie die Adresse als URL ein, wählen Sie other als Anbieter und geben Sie Ihre Zugangsdaten ein.',
      action: 'Herunterladen',
    },
  },
};

const ko: DownloadCopy = {
  heading: '클라이언트 앱과 마운트',
  windowsTitle: 'MeowPan Windows 동기화',
  windowsDownload: 'Windows x64 다운로드',
  windowsNote:
    '처음 동기화할 때는 빈 폴더를 선택하십시오. 아래 사이트 주소와 개인 설정에서 만든 읽기 및 쓰기 API 토큰으로 연결합니다.',
  davTitle: 'WebDAV 마운트 주소',
  davCreate: 'WebDAV 계정 만들기',
  davSignInCreate: '로그인하고 WebDAV 계정 만들기',
  apps: {
    raidrive: {
      os: 'Windows',
      guide:
        '추가를 선택하고 NAS의 WebDAV를 고릅니다. 사이트 호스트, 포트, /dav/ 경로를 입력한 뒤 WebDAV 계정으로 연결하십시오.',
      action: '다운로드',
    },
    finder: {
      os: 'macOS',
      guide:
        '⌘ K로 서버에 연결하고 마운트 주소를 붙여 넣습니다. 등록 사용자를 선택한 뒤 WebDAV 자격 증명을 입력하십시오.',
      action: '안내 보기',
    },
    cyberduck: {
      os: 'macOS / Windows',
      guide:
        '연결을 만들고 사이트와 같은 프로토콜의 WebDAV를 선택합니다. 호스트와 자격 증명을 입력하고 경로를 /dav/로 지정하십시오.',
      action: '다운로드',
    },
    infuse: {
      os: 'iPhone / iPad / Apple TV',
      guide:
        'WebDAV를 추가하고 서버와 자격 증명을 입력한 뒤 경로를 /dav/로 지정합니다. 저장한 다음 미디어 폴더를 선택하십시오.',
      action: '다운로드',
    },
    rclone: {
      os: '명령줄',
      guide:
        'rclone config를 실행해 webdav 원격을 추가합니다. URL에 마운트 주소를, 공급자에 other를 지정하고 자격 증명을 입력하십시오.',
      action: '다운로드',
    },
  },
};

const es: DownloadCopy = {
  heading: 'Aplicaciones de escritorio y montajes',
  windowsTitle: 'MeowPan Sync para Windows',
  windowsDownload: 'Descargar Windows x64',
  windowsNote:
    'Elija una carpeta vacía para la primera sincronización. Use la dirección del sitio de abajo y un token de API de lectura y escritura creado en Ajustes personales.',
  davTitle: 'Dirección de montaje WebDAV',
  davCreate: 'Crear cuenta WebDAV',
  davSignInCreate: 'Iniciar sesión y crear cuenta WebDAV',
  apps: {
    raidrive: {
      os: 'Windows',
      guide:
        'Añada una ubicación WebDAV del NAS, introduzca el host, el puerto y la ruta /dav/ y conéctese con una cuenta WebDAV.',
      action: 'Descargar',
    },
    finder: {
      os: 'macOS',
      guide:
        'Pulse ⌘ K para conectar con un servidor, pegue la dirección de montaje, elija un usuario registrado e introduzca sus credenciales WebDAV.',
      action: 'Abrir guía',
    },
    cyberduck: {
      os: 'macOS / Windows',
      guide:
        'Cree una conexión WebDAV acorde al protocolo del sitio, introduzca el host y las credenciales y fije la ruta en /dav/.',
      action: 'Descargar',
    },
    infuse: {
      os: 'iPhone / iPad / Apple TV',
      guide:
        'Añada un origen WebDAV, introduzca el servidor y las credenciales, fije la ruta en /dav/, guarde y elija una carpeta multimedia.',
      action: 'Descargar',
    },
    rclone: {
      os: 'Línea de comandos',
      guide:
        'Ejecute rclone config, añada un remoto webdav, indique la dirección de montaje como URL, elija other como proveedor e introduzca sus credenciales.',
      action: 'Descargar',
    },
  },
};

export const downloadCopy: Record<Locale, DownloadCopy> = {
  'zh-CN': zh,
  'zh-TW': zhTW,
  'en-US': en,
  'ja-JP': ja,
  'fr-FR': fr,
  'de-DE': de,
  'ko-KR': ko,
  'es-ES': es,
};
