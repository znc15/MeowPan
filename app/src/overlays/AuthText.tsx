import { ApiError, formatApiErrorMessage } from '../lib/api';
import type { Locale } from '../lib/i18n';

export type AuthCopy = {
  locale: Locale;
  eyebrow: string;
  heroTitle: string;
  heroDesc: (brand: string) => string;
  highlights: { title: string; desc: string }[];
  storageCount: string;
  siteSubtitleFallback: string;
  backHome: string;
  backProfile: string;
  mobileBackHome: string;
  mobileBackAdd: string;
  mobileSub: string;
  footerBrand: string;
  heading: {
    login: string;
    add: string;
    setup: string;
    register: string;
    mfa: string;
  };
  subheading: {
    login: string;
    register: string;
    setup: string;
  };
  tabs: {
    login: string;
    register: string;
  };
  aria: {
    overlayLogin: string;
    overlayAdd: string;
  };
  setupNotice: string;
  fields: {
    name: string;
    namePlaceholder: string;
    email: string;
    emailPlaceholder: string;
    password: string;
    passwordPlaceholder: string;
    verificationCode: string;
    sentTo: (email: string) => string;
    showPassword: string;
    hidePassword: string;
  };
  errors: {
    generic: string;
    invalidCredentials: string;
    invalidTotp: string;
    rateLimited: (seconds?: number) => string;
    emailTaken: string;
    emailSendFailed: string;
    registrationClosed: string;
    domainDenied: string;
    permissionDenied: string;
    accountUnavailable: string;
    sessionExpired: string;
    emailUnverified: string;
  };
  fieldErrors: {
    emailRequired: string;
    emailInvalid: string;
    nameRequired: string;
    nameTooLong: string;
    passwordRequired: string;
    newPasswordRequired: string;
    passwordMin: string;
    verificationInvalid: string;
    confirmRequired: string;
    confirmMismatch: string;
    captchaRequired: string;
    captchaFailed: string;
  };
  remember: string;
  submit: {
    login: string;
    adding: string;
    register: string;
    setup: string;
    verifying: string;
    signingIn: string;
    registering: string;
  };
  code: {
    send: string;
    resend: string;
  };
  mfa: {
    label: string;
    back: string;
    invalid: string;
  };
  oauth: {
    divider: string;
    signInWith: (provider: string) => string;
    redirecting: string;
  };
  toasts: {
    setupDone: string;
    loginDone: string;
    registerDone: string;
  };
  recovery: {
    forgot: string;
    requestTitle: string;
    requestSubtitle: string;
    requestEmailLabel: string;
    requestEmailPlaceholder: string;
    requestSubmit: string;
    requestSubmitting: string;
    sentTitle: string;
    sentSubtitle: string;
    sentNotice: (email: string) => string;
    resend: string;
    resending: string;
    resent: string;
    changeEmail: string;
    backToLogin: string;
    resetTitle: string;
    resetSubtitle: string;
    newPassword: string;
    newPasswordPlaceholder: string;
    confirmPassword: string;
    confirmPlaceholder: string;
    resetSubmit: string;
    resetSubmitting: string;
    resetDoneTitle: string;
    resetDoneSubtitle: string;
    invalidTitle: string;
    invalidText: string;
    requestNew: string;
    showNewPassword: string;
    hideNewPassword: string;
    showConfirmPassword: string;
    hideConfirmPassword: string;
  };
};

const zh: AuthCopy = {
  locale: 'zh-CN',
  eyebrow: 'PRIVATE CLOUD WORKSPACE',
  heroTitle: '管理你的文件与分享',
  heroDesc: (brand) =>
    `登录 ${brand} 工作台，访问本地卷与 S3 兼容存储中的文件，管理外链、回收站与多云文件。`,
  highlights: [
    { title: '本地卷与 S3 兼容存储', desc: '上传时选择保存位置' },
    { title: '可恢复分片上传', desc: '分片传输大文件，减少中断影响' },
    { title: '外链与回收站保护', desc: '设置提取码、有效期与下载权限' },
  ],
  storageCount: '支持 16 种后端存储策略',
  siteSubtitleFallback: '私有云存储工作台',
  backHome: '返回首页',
  backProfile: '返回个人设置',
  mobileBackHome: '首页',
  mobileBackAdd: '返回',
  mobileSub: '安全访问你的私有文件',
  footerBrand: 'MeowPan 私有云存储',
  heading: {
    login: '欢迎回来',
    add: '添加账号',
    setup: '初始化站点管理员',
    register: '创建 MeowPan 账号',
    mfa: '两步验证',
  },
  subheading: {
    login: '使用邮箱密码或已启用的外部身份登录',
    register: '注册后即可使用工作台与存储配额',
    setup: '使用邮箱与密码完成首个管理员账号注册',
  },
  tabs: {
    login: '登录账号',
    register: '注册新账号',
  },
  aria: {
    overlayLogin: 'MeowPan 登录',
    overlayAdd: '添加账号',
  },
  setupNotice: '站点首次初始化：第一个注册的账号将自动设为系统管理员',
  fields: {
    name: '昵称',
    namePlaceholder: '输入显示名称',
    email: '电子邮箱',
    emailPlaceholder: 'name@example.com',
    password: '密码',
    passwordPlaceholder: '输入密码',
    verificationCode: '邮箱验证码',
    sentTo: (email) => `验证码已发送至 ${email}`,
    showPassword: '显示密码',
    hidePassword: '隐藏密码',
  },
  errors: {
    generic: '操作失败，请稍后重试',
    invalidCredentials: '邮箱或密码错误',
    invalidTotp: '动态码无效，请重新输入',
    rateLimited: (seconds) =>
      seconds ? `操作过于频繁，请在 ${seconds} 秒后重试` : '请求过于频繁，请稍后重试',
    emailTaken: '该邮箱已被注册',
    emailSendFailed: '邮件发送失败，请稍后重试或联系管理员',
    registrationClosed: '当前未开放注册',
    domainDenied: '该邮箱域名未开放注册',
    permissionDenied: '当前账号无权执行此操作',
    accountUnavailable: '账号已下线，请重新添加',
    sessionExpired: '登录状态已失效，请重新登录',
    emailUnverified: '请先完成邮箱验证',
  },
  fieldErrors: {
    emailRequired: '请输入邮箱',
    emailInvalid: '邮箱格式无效',
    nameRequired: '请输入名称',
    nameTooLong: '名称过长',
    passwordRequired: '请输入密码',
    newPasswordRequired: '请输入新密码',
    passwordMin: '密码至少需要 8 个字符',
    verificationInvalid: '验证码错误或已过期',
    confirmRequired: '请再次输入新密码',
    confirmMismatch: '两次输入的密码不一致',
    captchaRequired: '请先完成人机验证',
    captchaFailed: '人机验证未通过，请重试',
  },
  remember: '7 天内保持登录',
  submit: {
    login: '立即登录',
    adding: '登录并切换',
    register: '创建账号并进入',
    setup: '创建账号并进入',
    verifying: '验证并登录',
    signingIn: '登录中...',
    registering: '注册中...',
  },
  code: {
    send: '发送验证码',
    resend: '重新发送',
  },
  mfa: {
    label: '验证器中的 6 位动态码',
    back: '返回账号登录',
    invalid: '动态码无效，请重新输入',
  },
  oauth: {
    divider: '或使用以下方式登录',
    signInWith: (provider) => `使用 ${provider} 登录`,
    redirecting: '正在跳转...',
  },
  toasts: {
    setupDone: '注册成功，已设为系统管理员',
    loginDone: '登录成功',
    registerDone: '注册成功',
  },
  recovery: {
    forgot: '忘记密码？',
    requestTitle: '找回密码',
    requestSubtitle: '输入账号邮箱，我们会发送密码重置链接。',
    requestEmailLabel: '电子邮箱',
    requestEmailPlaceholder: 'name@example.com',
    requestSubmit: '发送重置链接',
    requestSubmitting: '发送中...',
    sentTitle: '检查你的邮箱',
    sentSubtitle: '请查收邮件并打开重置链接。',
    sentNotice: (email) => `如果 ${email} 已注册，我们已发送密码重置链接。`,
    resend: '重新发送',
    resending: '重新发送中...',
    resent: '重置邮件已重新发送。',
    changeEmail: '更换邮箱',
    backToLogin: '返回登录',
    resetTitle: '设置新密码',
    resetSubtitle: '设置新密码后需重新登录。',
    newPassword: '新密码',
    newPasswordPlaceholder: '至少 8 个字符',
    confirmPassword: '确认新密码',
    confirmPlaceholder: '再次输入新密码',
    resetSubmit: '保存新密码',
    resetSubmitting: '保存中...',
    resetDoneTitle: '密码已重置',
    resetDoneSubtitle: '请使用新密码重新登录。',
    invalidTitle: '重置链接无效',
    invalidText: '链接无效或已过期，请重新申请重置链接。',
    requestNew: '重新申请重置链接',
    showNewPassword: '显示新密码',
    hideNewPassword: '隐藏新密码',
    showConfirmPassword: '显示确认密码',
    hideConfirmPassword: '隐藏确认密码',
  },
};

const en: AuthCopy = {
  locale: 'en-US',
  eyebrow: 'PRIVATE CLOUD WORKSPACE',
  heroTitle: 'Manage your files and shares',
  heroDesc: (brand) =>
    `Sign in to ${brand} to access files on local disks and S3-compatible storage, and manage share links, trash and cloud files.`,
  highlights: [
    { title: 'Local disks and S3-compatible storage', desc: 'Choose storage when uploading' },
    {
      title: 'Resumable multipart uploads',
      desc: 'Send large files in parts and recover from interruptions',
    },
    {
      title: 'Protected shares and trash',
      desc: 'Set access codes, expiry and download permission',
    },
  ],
  storageCount: '16 storage backends supported',
  siteSubtitleFallback: 'Private cloud storage workspace',
  backHome: 'Back to home',
  backProfile: 'Back to personal settings',
  mobileBackHome: 'Home',
  mobileBackAdd: 'Back',
  mobileSub: 'Secure access to your private files',
  footerBrand: 'MeowPan private cloud storage',
  heading: {
    login: 'Welcome back',
    add: 'Add account',
    setup: 'Set up site administrator',
    register: 'Create your MeowPan account',
    mfa: 'Two-step verification',
  },
  subheading: {
    login: 'Sign in with your email and password or an enabled provider',
    register: 'Get workspace access and storage quota after signing up',
    setup: 'Create the first administrator account with email and password',
  },
  tabs: {
    login: 'Sign in',
    register: 'Sign up',
  },
  aria: {
    overlayLogin: 'MeowPan sign in',
    overlayAdd: 'Add account',
  },
  setupNotice: 'First-time setup: the first account registered becomes the system administrator',
  fields: {
    name: 'Display name',
    namePlaceholder: 'Enter a display name',
    email: 'Email',
    emailPlaceholder: 'name@example.com',
    password: 'Password',
    passwordPlaceholder: 'Enter password',
    verificationCode: 'Email verification code',
    sentTo: (email) => `Code sent to ${email}`,
    showPassword: 'Show password',
    hidePassword: 'Hide password',
  },
  errors: {
    generic: 'Something went wrong. Try again.',
    invalidCredentials: 'Incorrect email or password.',
    invalidTotp: 'Invalid verification code. Try again.',
    rateLimited: (seconds) =>
      seconds
        ? `Too many attempts. Try again in ${seconds} seconds.`
        : 'Too many attempts. Try again later.',
    emailTaken: 'This email is already registered.',
    emailSendFailed: 'Could not send the email. Try again later or contact an administrator.',
    registrationClosed: 'Registration is currently closed.',
    domainDenied: 'Registration is unavailable for this email domain.',
    permissionDenied: 'You do not have permission for this action.',
    accountUnavailable: 'This account is no longer available. Add it again.',
    sessionExpired: 'Your session expired. Sign in again.',
    emailUnverified: 'Verify your email before continuing.',
  },
  fieldErrors: {
    emailRequired: 'Enter your email address.',
    emailInvalid: 'Enter a valid email address.',
    nameRequired: 'Enter a name.',
    nameTooLong: 'Name is too long.',
    passwordRequired: 'Enter your password.',
    newPasswordRequired: 'Enter a new password.',
    passwordMin: 'Password must be at least 8 characters.',
    verificationInvalid: 'The verification code is invalid or expired.',
    confirmRequired: 'Re-enter the new password.',
    confirmMismatch: 'Passwords do not match.',
    captchaRequired: 'Complete the verification check first.',
    captchaFailed: 'Verification failed. Try again.',
  },
  remember: 'Keep me signed in for 7 days',
  submit: {
    login: 'Sign in',
    adding: 'Sign in and switch',
    register: 'Create account',
    setup: 'Create account',
    verifying: 'Verify and sign in',
    signingIn: 'Signing in...',
    registering: 'Creating account...',
  },
  code: {
    send: 'Send code',
    resend: 'Resend',
  },
  mfa: {
    label: '6-digit code from your authenticator app',
    back: 'Back to sign in',
    invalid: 'Invalid verification code. Try again.',
  },
  oauth: {
    divider: 'Or continue with',
    signInWith: (provider) => `Sign in with ${provider}`,
    redirecting: 'Redirecting...',
  },
  toasts: {
    setupDone: 'Account created. You are now the administrator.',
    loginDone: 'Signed in',
    registerDone: 'Account created',
  },
  recovery: {
    forgot: 'Forgot password?',
    requestTitle: 'Reset your password',
    requestSubtitle: 'Enter your account email and we will send a password reset link.',
    requestEmailLabel: 'Email',
    requestEmailPlaceholder: 'name@example.com',
    requestSubmit: 'Send reset link',
    requestSubmitting: 'Sending...',
    sentTitle: 'Check your email',
    sentSubtitle: 'Open the link in the email to reset your password.',
    sentNotice: (email) => `If ${email} is registered, we have sent a password reset link.`,
    resend: 'Resend email',
    resending: 'Resending...',
    resent: 'Reset email sent again.',
    changeEmail: 'Use another email',
    backToLogin: 'Back to sign in',
    resetTitle: 'Set a new password',
    resetSubtitle: 'You will sign in again after resetting your password.',
    newPassword: 'New password',
    newPasswordPlaceholder: 'At least 8 characters',
    confirmPassword: 'Confirm new password',
    confirmPlaceholder: 'Re-enter the new password',
    resetSubmit: 'Save new password',
    resetSubmitting: 'Saving...',
    resetDoneTitle: 'Password updated',
    resetDoneSubtitle: 'Sign in again with your new password.',
    invalidTitle: 'Reset link invalid',
    invalidText: 'This reset link is invalid or has expired. Request a new one.',
    requestNew: 'Request a new link',
    showNewPassword: 'Show new password',
    hideNewPassword: 'Hide new password',
    showConfirmPassword: 'Show confirmation password',
    hideConfirmPassword: 'Hide confirmation password',
  },
};

const zhTW: AuthCopy = {
  locale: 'zh-TW',
  eyebrow: 'PRIVATE CLOUD WORKSPACE',
  heroTitle: '管理你的檔案與分享',
  heroDesc: (brand) =>
    `登入 ${brand} 工作台，存取本機磁碟區與 S3 相容儲存中的檔案，管理外連、資源回收筒與多雲檔案。`,
  highlights: [
    { title: '本機磁碟區與 S3 相容儲存', desc: '上傳時選擇儲存位置' },
    { title: '可續傳的分片上傳', desc: '分片傳輸大檔案，降低中斷影響' },
    { title: '外連與資源回收筒保護', desc: '設定提取碼、有效期限與下載權限' },
  ],
  storageCount: '支援 16 種後端儲存策略',
  siteSubtitleFallback: '私有雲儲存工作台',
  backHome: '返回首頁',
  backProfile: '返回個人設定',
  mobileBackHome: '首頁',
  mobileBackAdd: '返回',
  mobileSub: '安全存取你的私有檔案',
  footerBrand: 'MeowPan 私有雲儲存',
  heading: {
    login: '歡迎回來',
    add: '新增帳號',
    setup: '初始化站台管理員',
    register: '建立 MeowPan 帳號',
    mfa: '兩步驟驗證',
  },
  subheading: {
    login: '使用電子郵件與密碼或已啟用的外部身分登入',
    register: '註冊後即可使用工作台與儲存配額',
    setup: '使用電子郵件與密碼完成第一個管理員帳號註冊',
  },
  tabs: {
    login: '登入帳號',
    register: '註冊新帳號',
  },
  aria: {
    overlayLogin: 'MeowPan 登入',
    overlayAdd: '新增帳號',
  },
  setupNotice: '站台首次初始化：第一個註冊的帳號將自動設為系統管理員',
  fields: {
    name: '暱稱',
    namePlaceholder: '輸入顯示名稱',
    email: '電子郵件',
    emailPlaceholder: 'name@example.com',
    password: '密碼',
    passwordPlaceholder: '輸入密碼',
    verificationCode: '電子郵件驗證碼',
    sentTo: (email) => `驗證碼已寄送至 ${email}`,
    showPassword: '顯示密碼',
    hidePassword: '隱藏密碼',
  },
  errors: {
    generic: '操作失敗，請稍後再試',
    invalidCredentials: '電子郵件或密碼錯誤',
    invalidTotp: '動態碼無效，請重新輸入',
    rateLimited: (seconds) =>
      seconds ? `操作過於頻繁，請在 ${seconds} 秒後再試` : '請求過於頻繁，請稍後再試',
    emailTaken: '此電子郵件已被註冊',
    emailSendFailed: '郵件寄送失敗，請稍後再試或聯絡管理員',
    registrationClosed: '目前未開放註冊',
    domainDenied: '此電子郵件網域未開放註冊',
    permissionDenied: '目前帳號無權執行此操作',
    accountUnavailable: '帳號已離線，請重新新增',
    sessionExpired: '登入狀態已失效，請重新登入',
    emailUnverified: '請先完成信箱驗證',
  },
  fieldErrors: {
    emailRequired: '請輸入電子郵件',
    emailInvalid: '電子郵件格式無效',
    nameRequired: '請輸入名稱',
    nameTooLong: '名稱過長',
    passwordRequired: '請輸入密碼',
    newPasswordRequired: '請輸入新密碼',
    passwordMin: '密碼至少需要 8 個字元',
    verificationInvalid: '驗證碼錯誤或已過期',
    confirmRequired: '請再次輸入新密碼',
    confirmMismatch: '兩次輸入的密碼不一致',
    captchaRequired: '請先完成人機驗證',
    captchaFailed: '人機驗證未通過，請重試',
  },
  remember: '7 天內保持登入',
  submit: {
    login: '立即登入',
    adding: '登入並切換',
    register: '建立帳號並進入',
    setup: '建立帳號並進入',
    verifying: '驗證並登入',
    signingIn: '登入中...',
    registering: '註冊中...',
  },
  code: {
    send: '傳送驗證碼',
    resend: '重新傳送',
  },
  mfa: {
    label: '驗證器中的 6 位數動態碼',
    back: '返回帳號登入',
    invalid: '動態碼無效，請重新輸入',
  },
  oauth: {
    divider: '或使用以下方式登入',
    signInWith: (provider) => `使用 ${provider} 登入`,
    redirecting: '正在跳轉...',
  },
  toasts: {
    setupDone: '註冊成功，已設為系統管理員',
    loginDone: '登入成功',
    registerDone: '註冊成功',
  },
  recovery: {
    forgot: '忘記密碼？',
    requestTitle: '找回密碼',
    requestSubtitle: '輸入帳號的電子郵件，我們會寄送密碼重設連結。',
    requestEmailLabel: '電子郵件',
    requestEmailPlaceholder: 'name@example.com',
    requestSubmit: '寄送重設連結',
    requestSubmitting: '寄送中...',
    sentTitle: '查看你的電子郵件',
    sentSubtitle: '請查收郵件並開啟重設連結。',
    sentNotice: (email) => `如果 ${email} 已註冊，我們已寄送密碼重設連結。`,
    resend: '重新寄送',
    resending: '重新寄送中...',
    resent: '重設郵件已重新寄送。',
    changeEmail: '更換電子郵件',
    backToLogin: '返回登入',
    resetTitle: '設定新密碼',
    resetSubtitle: '設定新密碼後需重新登入。',
    newPassword: '新密碼',
    newPasswordPlaceholder: '至少 8 個字元',
    confirmPassword: '確認新密碼',
    confirmPlaceholder: '再次輸入新密碼',
    resetSubmit: '儲存新密碼',
    resetSubmitting: '儲存中...',
    resetDoneTitle: '密碼已重設',
    resetDoneSubtitle: '請使用新密碼重新登入。',
    invalidTitle: '重設連結無效',
    invalidText: '連結無效或已過期，請重新申請重設連結。',
    requestNew: '重新申請重設連結',
    showNewPassword: '顯示新密碼',
    hideNewPassword: '隱藏新密碼',
    showConfirmPassword: '顯示確認密碼',
    hideConfirmPassword: '隱藏確認密碼',
  },
};

const ja: AuthCopy = {
  locale: 'ja-JP',
  eyebrow: 'PRIVATE CLOUD WORKSPACE',
  heroTitle: 'ファイルと共有をまとめて管理',
  heroDesc: (brand) =>
    `${brand} にサインインすると、ローカルボリュームと S3 互換ストレージのファイルにアクセスし、共有リンク、ゴミ箱、マルチクラウドのファイルを管理できます。`,
  highlights: [
    { title: 'ローカルボリュームと S3 互換ストレージ', desc: 'アップロード時に保存先を選択' },
    {
      title: '再開できる分割アップロード',
      desc: '大きなファイルを分割して転送し、中断の影響を抑えます',
    },
    {
      title: '共有リンクとゴミ箱の保護',
      desc: 'アクセスコード、有効期限、ダウンロード権限を設定',
    },
  ],
  storageCount: '16 種類のストレージバックエンドに対応',
  siteSubtitleFallback: 'プライベートクラウドストレージのワークスペース',
  backHome: 'ホームに戻る',
  backProfile: '個人設定に戻る',
  mobileBackHome: 'ホーム',
  mobileBackAdd: '戻る',
  mobileSub: 'プライベートなファイルへ安全にアクセス',
  footerBrand: 'MeowPan プライベートクラウドストレージ',
  heading: {
    login: 'おかえりなさい',
    add: 'アカウントを追加',
    setup: 'サイト管理者の初期設定',
    register: 'MeowPan アカウントを作成',
    mfa: '2 段階認証',
  },
  subheading: {
    login: 'メールアドレスとパスワード、または有効な外部プロバイダーでサインインします',
    register: '登録するとワークスペースとストレージ容量を利用できます',
    setup: 'メールアドレスとパスワードで最初の管理者アカウントを登録します',
  },
  tabs: {
    login: 'サインイン',
    register: '新規登録',
  },
  aria: {
    overlayLogin: 'MeowPan サインイン',
    overlayAdd: 'アカウントを追加',
  },
  setupNotice: '初回設定：最初に登録したアカウントが自動的にシステム管理者になります',
  fields: {
    name: '表示名',
    namePlaceholder: '表示名を入力',
    email: 'メールアドレス',
    emailPlaceholder: 'name@example.com',
    password: 'パスワード',
    passwordPlaceholder: 'パスワードを入力',
    verificationCode: 'メールの確認コード',
    sentTo: (email) => `確認コードを ${email} に送信しました`,
    showPassword: 'パスワードを表示',
    hidePassword: 'パスワードを隠す',
  },
  errors: {
    generic: '処理に失敗しました。しばらくしてからもう一度お試しください。',
    invalidCredentials: 'メールアドレスまたはパスワードが正しくありません。',
    invalidTotp: '確認コードが正しくありません。もう一度入力してください。',
    rateLimited: (seconds) =>
      seconds
        ? `試行回数が多すぎます。${seconds} 秒後にもう一度お試しください。`
        : '試行回数が多すぎます。しばらくしてからもう一度お試しください。',
    emailTaken: 'このメールアドレスはすでに登録されています。',
    emailSendFailed:
      'メールを送信できませんでした。しばらくしてからもう一度お試しいただくか、管理者にお問い合わせください。',
    registrationClosed: '現在、新規登録を受け付けていません。',
    domainDenied: 'このメールドメインでは登録できません。',
    permissionDenied: 'この操作を行う権限がありません。',
    accountUnavailable: 'このアカウントは利用できなくなりました。もう一度追加してください。',
    sessionExpired: 'セッションの有効期限が切れました。もう一度サインインしてください。',
    emailUnverified: '続行する前にメールアドレスを確認してください。',
  },
  fieldErrors: {
    emailRequired: 'メールアドレスを入力してください。',
    emailInvalid: 'メールアドレスの形式が正しくありません。',
    nameRequired: '名前を入力してください。',
    nameTooLong: '名前が長すぎます。',
    passwordRequired: 'パスワードを入力してください。',
    newPasswordRequired: '新しいパスワードを入力してください。',
    passwordMin: 'パスワードは 8 文字以上にしてください。',
    verificationInvalid: '確認コードが正しくないか、有効期限が切れています。',
    confirmRequired: '新しいパスワードをもう一度入力してください。',
    confirmMismatch: 'パスワードが一致しません。',
    captchaRequired: '先に人間認証を完了してください。',
    captchaFailed: '人間認証に失敗しました。もう一度お試しください。',
  },
  remember: '7 日間サインインを保持',
  submit: {
    login: 'サインイン',
    adding: 'サインインして切り替え',
    register: 'アカウントを作成',
    setup: 'アカウントを作成',
    verifying: '確認してサインイン',
    signingIn: 'サインインしています...',
    registering: '登録しています...',
  },
  code: {
    send: 'コードを送信',
    resend: '再送信',
  },
  mfa: {
    label: '認証アプリの 6 桁コード',
    back: 'サインインに戻る',
    invalid: '確認コードが正しくありません。もう一度入力してください。',
  },
  oauth: {
    divider: 'または次で続行',
    signInWith: (provider) => `${provider} でサインイン`,
    redirecting: 'リダイレクトしています...',
  },
  toasts: {
    setupDone: 'アカウントを作成しました。管理者として設定されました。',
    loginDone: 'サインインしました',
    registerDone: 'アカウントを作成しました',
  },
  recovery: {
    forgot: 'パスワードをお忘れですか？',
    requestTitle: 'パスワードを再設定',
    requestSubtitle: 'アカウントのメールアドレスを入力すると、再設定リンクをお送りします。',
    requestEmailLabel: 'メールアドレス',
    requestEmailPlaceholder: 'name@example.com',
    requestSubmit: '再設定リンクを送信',
    requestSubmitting: '送信しています...',
    sentTitle: 'メールをご確認ください',
    sentSubtitle: 'メールを開いて再設定リンクをクリックしてください。',
    sentNotice: (email) => `${email} が登録済みの場合、パスワード再設定リンクを送信しています。`,
    resend: 'メールを再送信',
    resending: '再送信しています...',
    resent: '再設定メールを再送信しました。',
    changeEmail: '別のメールアドレスを使う',
    backToLogin: 'サインインに戻る',
    resetTitle: '新しいパスワードを設定',
    resetSubtitle: '再設定したあとは、もう一度サインインが必要です。',
    newPassword: '新しいパスワード',
    newPasswordPlaceholder: '8 文字以上',
    confirmPassword: '新しいパスワードの確認',
    confirmPlaceholder: '新しいパスワードをもう一度入力',
    resetSubmit: '新しいパスワードを保存',
    resetSubmitting: '保存しています...',
    resetDoneTitle: 'パスワードを再設定しました',
    resetDoneSubtitle: '新しいパスワードでもう一度サインインしてください。',
    invalidTitle: '再設定リンクが無効です',
    invalidText: 'このリンクは無効か、有効期限が切れています。新しいリンクを申請してください。',
    requestNew: '新しいリンクを申請',
    showNewPassword: '新しいパスワードを表示',
    hideNewPassword: '新しいパスワードを隠す',
    showConfirmPassword: '確認用パスワードを表示',
    hideConfirmPassword: '確認用パスワードを隠す',
  },
};

const fr: AuthCopy = {
  locale: 'fr-FR',
  eyebrow: 'PRIVATE CLOUD WORKSPACE',
  heroTitle: 'Gérez vos fichiers et vos partages',
  heroDesc: (brand) =>
    `Connectez-vous à ${brand} pour accéder aux fichiers des volumes locaux et du stockage compatible S3, et gérer les liens de partage, la corbeille et les fichiers multicloud.`,
  highlights: [
    { title: 'Volumes locaux et stockage compatible S3', desc: 'Choisissez le stockage à l’envoi' },
    {
      title: 'Envois multiparties reprenables',
      desc: 'Transférez les gros fichiers par parties et reprenez après une interruption',
    },
    {
      title: 'Partages et corbeille protégés',
      desc: 'Définissez code d’accès, expiration et droits de téléchargement',
    },
  ],
  storageCount: '16 backends de stockage pris en charge',
  siteSubtitleFallback: 'Espace de stockage cloud privé',
  backHome: 'Retour à l’accueil',
  backProfile: 'Retour aux paramètres personnels',
  mobileBackHome: 'Accueil',
  mobileBackAdd: 'Retour',
  mobileSub: 'Accédez à vos fichiers privés en toute sécurité',
  footerBrand: 'MeowPan, stockage cloud privé',
  heading: {
    login: 'Bon retour',
    add: 'Ajouter un compte',
    setup: 'Configurer l’administrateur du site',
    register: 'Créez votre compte MeowPan',
    mfa: 'Vérification en deux étapes',
  },
  subheading: {
    login:
      'Connectez-vous avec votre adresse e-mail et votre mot de passe, ou un fournisseur activé',
    register: 'L’inscription ouvre l’espace de travail et le quota de stockage',
    setup: 'Créez le premier compte administrateur avec une adresse e-mail et un mot de passe',
  },
  tabs: {
    login: 'Se connecter',
    register: 'S’inscrire',
  },
  aria: {
    overlayLogin: 'Connexion à MeowPan',
    overlayAdd: 'Ajouter un compte',
  },
  setupNotice:
    'Première configuration : le premier compte créé devient automatiquement administrateur du système',
  fields: {
    name: 'Nom affiché',
    namePlaceholder: 'Saisissez un nom affiché',
    email: 'Adresse e-mail',
    emailPlaceholder: 'name@example.com',
    password: 'Mot de passe',
    passwordPlaceholder: 'Saisissez le mot de passe',
    verificationCode: 'Code de vérification par e-mail',
    sentTo: (email) => `Code envoyé à ${email}`,
    showPassword: 'Afficher le mot de passe',
    hidePassword: 'Masquer le mot de passe',
  },
  errors: {
    generic: 'L’opération a échoué. Réessayez plus tard.',
    invalidCredentials: 'Adresse e-mail ou mot de passe incorrect.',
    invalidTotp: 'Code de vérification invalide. Réessayez.',
    rateLimited: (seconds) =>
      seconds
        ? `Trop de tentatives. Réessayez dans ${seconds} secondes.`
        : 'Trop de tentatives. Réessayez plus tard.',
    emailTaken: 'Cette adresse e-mail est déjà enregistrée.',
    emailSendFailed:
      'Impossible d’envoyer l’e-mail. Réessayez plus tard ou contactez un administrateur.',
    registrationClosed: 'Les inscriptions sont actuellement fermées.',
    domainDenied: 'L’inscription n’est pas disponible pour ce domaine e-mail.',
    permissionDenied: 'Vous n’avez pas la permission pour cette action.',
    accountUnavailable: 'Ce compte n’est plus disponible. Ajoutez-le à nouveau.',
    sessionExpired: 'Votre session a expiré. Reconnectez-vous.',
    emailUnverified: 'Confirmez votre adresse e-mail pour continuer.',
  },
  fieldErrors: {
    emailRequired: 'Saisissez votre adresse e-mail.',
    emailInvalid: 'Saisissez une adresse e-mail valide.',
    nameRequired: 'Saisissez un nom.',
    nameTooLong: 'Le nom est trop long.',
    passwordRequired: 'Saisissez votre mot de passe.',
    newPasswordRequired: 'Saisissez un nouveau mot de passe.',
    passwordMin: 'Le mot de passe doit contenir au moins 8 caractères.',
    verificationInvalid: 'Le code de vérification est invalide ou a expiré.',
    confirmRequired: 'Saisissez à nouveau le nouveau mot de passe.',
    confirmMismatch: 'Les mots de passe ne correspondent pas.',
    captchaRequired: 'Veuillez terminer la vérification de sécurité.',
    captchaFailed: 'La vérification a échoué. Réessayez.',
  },
  remember: 'Rester connecté pendant 7 jours',
  submit: {
    login: 'Se connecter',
    adding: 'Se connecter et changer',
    register: 'Créer le compte',
    setup: 'Créer le compte',
    verifying: 'Vérifier et se connecter',
    signingIn: 'Connexion...',
    registering: 'Création du compte...',
  },
  code: {
    send: 'Envoyer le code',
    resend: 'Renvoyer',
  },
  mfa: {
    label: 'Code à 6 chiffres de votre application d’authentification',
    back: 'Retour à la connexion',
    invalid: 'Code de vérification invalide. Réessayez.',
  },
  oauth: {
    divider: 'Ou continuez avec',
    signInWith: (provider) => `Se connecter avec ${provider}`,
    redirecting: 'Redirection...',
  },
  toasts: {
    setupDone: 'Compte créé. Vous êtes désormais administrateur.',
    loginDone: 'Connecté',
    registerDone: 'Compte créé',
  },
  recovery: {
    forgot: 'Mot de passe oublié ?',
    requestTitle: 'Réinitialiser votre mot de passe',
    requestSubtitle:
      'Saisissez l’adresse e-mail de votre compte et nous vous enverrons un lien de réinitialisation.',
    requestEmailLabel: 'Adresse e-mail',
    requestEmailPlaceholder: 'name@example.com',
    requestSubmit: 'Envoyer le lien',
    requestSubmitting: 'Envoi...',
    sentTitle: 'Consultez vos e-mails',
    sentSubtitle: 'Ouvrez le lien de l’e-mail pour réinitialiser votre mot de passe.',
    sentNotice: (email) =>
      `Si ${email} est enregistrée, nous avons envoyé un lien de réinitialisation.`,
    resend: 'Renvoyer l’e-mail',
    resending: 'Renvoi...',
    resent: 'E-mail de réinitialisation renvoyé.',
    changeEmail: 'Utiliser une autre adresse',
    backToLogin: 'Retour à la connexion',
    resetTitle: 'Définir un nouveau mot de passe',
    resetSubtitle: 'Vous devrez vous reconnecter après la réinitialisation.',
    newPassword: 'Nouveau mot de passe',
    newPasswordPlaceholder: 'Au moins 8 caractères',
    confirmPassword: 'Confirmer le nouveau mot de passe',
    confirmPlaceholder: 'Saisissez à nouveau le nouveau mot de passe',
    resetSubmit: 'Enregistrer le mot de passe',
    resetSubmitting: 'Enregistrement...',
    resetDoneTitle: 'Mot de passe mis à jour',
    resetDoneSubtitle: 'Reconnectez-vous avec votre nouveau mot de passe.',
    invalidTitle: 'Lien de réinitialisation invalide',
    invalidText: 'Ce lien est invalide ou a expiré. Demandez-en un nouveau.',
    requestNew: 'Demander un nouveau lien',
    showNewPassword: 'Afficher le nouveau mot de passe',
    hideNewPassword: 'Masquer le nouveau mot de passe',
    showConfirmPassword: 'Afficher la confirmation',
    hideConfirmPassword: 'Masquer la confirmation',
  },
};

const de: AuthCopy = {
  locale: 'de-DE',
  eyebrow: 'PRIVATE CLOUD WORKSPACE',
  heroTitle: 'Dateien und Freigaben verwalten',
  heroDesc: (brand) =>
    `Melde dich bei ${brand} an, um Dateien auf lokalen Laufwerken und in S3-kompatiblem Speicher zu öffnen und Freigabelinks, Papierkorb und Cloud-Dateien zu verwalten.`,
  highlights: [
    {
      title: 'Lokale Laufwerke und S3-kompatibler Speicher',
      desc: 'Speicher beim Hochladen wählen',
    },
    {
      title: 'Fortsetzbare Teil-Uploads',
      desc: 'Große Dateien in Teilen übertragen und Unterbrechungen abfangen',
    },
    {
      title: 'Geschützte Freigaben und Papierkorb',
      desc: 'Zugriffscode, Ablauf und Download-Rechte festlegen',
    },
  ],
  storageCount: '16 Speicher-Backends unterstützt',
  siteSubtitleFallback: 'Arbeitsbereich für privaten Cloud-Speicher',
  backHome: 'Zurück zur Startseite',
  backProfile: 'Zurück zu den persönlichen Einstellungen',
  mobileBackHome: 'Startseite',
  mobileBackAdd: 'Zurück',
  mobileSub: 'Sicherer Zugriff auf deine privaten Dateien',
  footerBrand: 'MeowPan privater Cloud-Speicher',
  heading: {
    login: 'Willkommen zurück',
    add: 'Konto hinzufügen',
    setup: 'Website-Administrator einrichten',
    register: 'MeowPan-Konto erstellen',
    mfa: 'Zwei-Schritt-Verifizierung',
  },
  subheading: {
    login: 'Melde dich mit E-Mail und Passwort oder einem aktivierten Anbieter an',
    register: 'Nach der Registrierung stehen Arbeitsbereich und Speicherkontingent bereit',
    setup: 'Lege das erste Administratorkonto mit E-Mail und Passwort an',
  },
  tabs: {
    login: 'Anmelden',
    register: 'Registrieren',
  },
  aria: {
    overlayLogin: 'MeowPan Anmeldung',
    overlayAdd: 'Konto hinzufügen',
  },
  setupNotice:
    'Erste Einrichtung: Das erste registrierte Konto wird automatisch Systemadministrator',
  fields: {
    name: 'Anzeigename',
    namePlaceholder: 'Anzeigename eingeben',
    email: 'E-Mail-Adresse',
    emailPlaceholder: 'name@example.com',
    password: 'Passwort',
    passwordPlaceholder: 'Passwort eingeben',
    verificationCode: 'Bestätigungscode per E-Mail',
    sentTo: (email) => `Code gesendet an ${email}`,
    showPassword: 'Passwort anzeigen',
    hidePassword: 'Passwort verbergen',
  },
  errors: {
    generic: 'Der Vorgang ist fehlgeschlagen. Bitte später erneut versuchen.',
    invalidCredentials: 'E-Mail-Adresse oder Passwort ist falsch.',
    invalidTotp: 'Bestätigungscode ungültig. Bitte erneut eingeben.',
    rateLimited: (seconds) =>
      seconds
        ? `Zu viele Versuche. Bitte in ${seconds} Sekunden erneut versuchen.`
        : 'Zu viele Versuche. Bitte später erneut versuchen.',
    emailTaken: 'Diese E-Mail-Adresse ist bereits registriert.',
    emailSendFailed:
      'E-Mail konnte nicht gesendet werden. Bitte später erneut versuchen oder einen Administrator kontaktieren.',
    registrationClosed: 'Die Registrierung ist derzeit geschlossen.',
    domainDenied: 'Für diese E-Mail-Domain ist keine Registrierung möglich.',
    permissionDenied: 'Du hast keine Berechtigung für diese Aktion.',
    accountUnavailable: 'Dieses Konto ist nicht mehr verfügbar. Bitte erneut hinzufügen.',
    sessionExpired: 'Deine Sitzung ist abgelaufen. Bitte melde dich erneut an.',
    emailUnverified: 'Bestätige deine E-Mail-Adresse, um fortzufahren.',
  },
  fieldErrors: {
    emailRequired: 'Bitte E-Mail-Adresse eingeben.',
    emailInvalid: 'Bitte eine gültige E-Mail-Adresse eingeben.',
    nameRequired: 'Bitte einen Namen eingeben.',
    nameTooLong: 'Der Name ist zu lang.',
    passwordRequired: 'Bitte Passwort eingeben.',
    newPasswordRequired: 'Bitte ein neues Passwort eingeben.',
    passwordMin: 'Das Passwort muss mindestens 8 Zeichen lang sein.',
    verificationInvalid: 'Der Bestätigungscode ist ungültig oder abgelaufen.',
    confirmRequired: 'Bitte das neue Passwort erneut eingeben.',
    confirmMismatch: 'Die Passwörter stimmen nicht überein.',
    captchaRequired: 'Bitte schließen Sie zuerst die Sicherheitsprüfung ab.',
    captchaFailed: 'Die Prüfung ist fehlgeschlagen. Bitte erneut versuchen.',
  },
  remember: '7 Tage angemeldet bleiben',
  submit: {
    login: 'Anmelden',
    adding: 'Anmelden und wechseln',
    register: 'Konto erstellen',
    setup: 'Konto erstellen',
    verifying: 'Bestätigen und anmelden',
    signingIn: 'Anmeldung läuft...',
    registering: 'Registrierung läuft...',
  },
  code: {
    send: 'Code senden',
    resend: 'Erneut senden',
  },
  mfa: {
    label: '6-stelliger Code aus der Authenticator-App',
    back: 'Zurück zur Anmeldung',
    invalid: 'Bestätigungscode ungültig. Bitte erneut eingeben.',
  },
  oauth: {
    divider: 'Oder weiter mit',
    signInWith: (provider) => `Mit ${provider} anmelden`,
    redirecting: 'Weiterleitung...',
  },
  toasts: {
    setupDone: 'Konto erstellt. Du bist jetzt Administrator.',
    loginDone: 'Angemeldet',
    registerDone: 'Konto erstellt',
  },
  recovery: {
    forgot: 'Passwort vergessen?',
    requestTitle: 'Passwort zurücksetzen',
    requestSubtitle:
      'Gib die E-Mail-Adresse deines Kontos ein und wir senden dir einen Link zum Zurücksetzen.',
    requestEmailLabel: 'E-Mail-Adresse',
    requestEmailPlaceholder: 'name@example.com',
    requestSubmit: 'Link senden',
    requestSubmitting: 'Wird gesendet...',
    sentTitle: 'Prüfe deine E-Mails',
    sentSubtitle: 'Öffne den Link in der E-Mail, um dein Passwort zurückzusetzen.',
    sentNotice: (email) =>
      `Wenn ${email} registriert ist, haben wir einen Link zum Zurücksetzen gesendet.`,
    resend: 'E-Mail erneut senden',
    resending: 'Wird erneut gesendet...',
    resent: 'E-Mail zum Zurücksetzen erneut gesendet.',
    changeEmail: 'Andere E-Mail-Adresse verwenden',
    backToLogin: 'Zurück zur Anmeldung',
    resetTitle: 'Neues Passwort festlegen',
    resetSubtitle: 'Nach dem Zurücksetzen musst du dich erneut anmelden.',
    newPassword: 'Neues Passwort',
    newPasswordPlaceholder: 'Mindestens 8 Zeichen',
    confirmPassword: 'Neues Passwort bestätigen',
    confirmPlaceholder: 'Neues Passwort erneut eingeben',
    resetSubmit: 'Neues Passwort speichern',
    resetSubmitting: 'Wird gespeichert...',
    resetDoneTitle: 'Passwort aktualisiert',
    resetDoneSubtitle: 'Melde dich mit dem neuen Passwort erneut an.',
    invalidTitle: 'Link zum Zurücksetzen ungültig',
    invalidText: 'Dieser Link ist ungültig oder abgelaufen. Fordere einen neuen an.',
    requestNew: 'Neuen Link anfordern',
    showNewPassword: 'Neues Passwort anzeigen',
    hideNewPassword: 'Neues Passwort verbergen',
    showConfirmPassword: 'Bestätigung anzeigen',
    hideConfirmPassword: 'Bestätigung verbergen',
  },
};

const ko: AuthCopy = {
  locale: 'ko-KR',
  eyebrow: 'PRIVATE CLOUD WORKSPACE',
  heroTitle: '파일과 공유를 한곳에서 관리',
  heroDesc: (brand) =>
    `${brand}에 로그인하면 로컬 볼륨과 S3 호환 스토리지의 파일에 접근하고 외부 링크, 휴지통, 멀티클라우드 파일을 관리할 수 있습니다.`,
  highlights: [
    { title: '로컬 볼륨과 S3 호환 스토리지', desc: '업로드할 때 저장 위치 선택' },
    {
      title: '이어서 보낼 수 있는 분할 업로드',
      desc: '대용량 파일을 나누어 전송해 중단 영향을 줄입니다',
    },
    { title: '외부 링크와 휴지통 보호', desc: '추출 코드, 유효 기간, 다운로드 권한 설정' },
  ],
  storageCount: '16가지 백엔드 스토리지 지원',
  siteSubtitleFallback: '프라이빗 클라우드 스토리지 워크스페이스',
  backHome: '홈으로 돌아가기',
  backProfile: '개인 설정으로 돌아가기',
  mobileBackHome: '홈',
  mobileBackAdd: '뒤로',
  mobileSub: '내 프라이빗 파일에 안전하게 접근',
  footerBrand: 'MeowPan 프라이빗 클라우드 스토리지',
  heading: {
    login: '다시 오신 것을 환영합니다',
    add: '계정 추가',
    setup: '사이트 관리자 초기 설정',
    register: 'MeowPan 계정 만들기',
    mfa: '2단계 인증',
  },
  subheading: {
    login: '이메일과 비밀번호 또는 사용 설정된 외부 인증으로 로그인하세요',
    register: '가입하면 워크스페이스와 스토리지 할당량을 사용할 수 있습니다',
    setup: '이메일과 비밀번호로 첫 번째 관리자 계정을 등록합니다',
  },
  tabs: {
    login: '로그인',
    register: '회원가입',
  },
  aria: {
    overlayLogin: 'MeowPan 로그인',
    overlayAdd: '계정 추가',
  },
  setupNotice: '사이트 최초 설정: 처음 가입한 계정이 자동으로 시스템 관리자가 됩니다',
  fields: {
    name: '표시 이름',
    namePlaceholder: '표시 이름 입력',
    email: '이메일',
    emailPlaceholder: 'name@example.com',
    password: '비밀번호',
    passwordPlaceholder: '비밀번호 입력',
    verificationCode: '이메일 인증 코드',
    sentTo: (email) => `${email}(으)로 인증 코드를 보냈습니다`,
    showPassword: '비밀번호 표시',
    hidePassword: '비밀번호 숨기기',
  },
  errors: {
    generic: '작업을 완료하지 못했습니다. 잠시 후 다시 시도하세요.',
    invalidCredentials: '이메일 또는 비밀번호가 올바르지 않습니다.',
    invalidTotp: '인증 코드가 올바르지 않습니다. 다시 입력하세요.',
    rateLimited: (seconds) =>
      seconds
        ? `시도가 너무 많습니다. ${seconds}초 후에 다시 시도하세요.`
        : '시도가 너무 많습니다. 잠시 후 다시 시도하세요.',
    emailTaken: '이미 가입된 이메일입니다.',
    emailSendFailed: '메일을 보내지 못했습니다. 잠시 후 다시 시도하거나 관리자에게 문의하세요.',
    registrationClosed: '현재 회원가입을 받고 있지 않습니다.',
    domainDenied: '이 이메일 도메인으로는 가입할 수 없습니다.',
    permissionDenied: '이 작업을 수행할 권한이 없습니다.',
    accountUnavailable: '이 계정은 더 이상 사용할 수 없습니다. 다시 추가하세요.',
    sessionExpired: '로그인 세션이 만료되었습니다. 다시 로그인하세요.',
    emailUnverified: '계속하려면 이메일을 인증하세요.',
  },
  fieldErrors: {
    emailRequired: '이메일을 입력하세요.',
    emailInvalid: '올바른 이메일 형식이 아닙니다.',
    nameRequired: '이름을 입력하세요.',
    nameTooLong: '이름이 너무 깁니다.',
    passwordRequired: '비밀번호를 입력하세요.',
    newPasswordRequired: '새 비밀번호를 입력하세요.',
    passwordMin: '비밀번호는 8자 이상이어야 합니다.',
    verificationInvalid: '인증 코드가 올바르지 않거나 만료되었습니다.',
    confirmRequired: '새 비밀번호를 다시 입력하세요.',
    confirmMismatch: '비밀번호가 일치하지 않습니다.',
    captchaRequired: '먼저 보안 확인을 완료하세요.',
    captchaFailed: '보안 확인에 실패했습니다. 다시 시도하세요.',
  },
  remember: '7일 동안 로그인 유지',
  submit: {
    login: '로그인',
    adding: '로그인하고 전환',
    register: '계정 만들기',
    setup: '계정 만들기',
    verifying: '인증하고 로그인',
    signingIn: '로그인 중...',
    registering: '가입 중...',
  },
  code: {
    send: '인증 코드 전송',
    resend: '다시 전송',
  },
  mfa: {
    label: '인증 앱의 6자리 코드',
    back: '로그인으로 돌아가기',
    invalid: '인증 코드가 올바르지 않습니다. 다시 입력하세요.',
  },
  oauth: {
    divider: '또는 다음으로 계속',
    signInWith: (provider) => `${provider}(으)로 로그인`,
    redirecting: '이동 중...',
  },
  toasts: {
    setupDone: '계정을 만들었습니다. 시스템 관리자로 설정되었습니다.',
    loginDone: '로그인했습니다',
    registerDone: '가입했습니다',
  },
  recovery: {
    forgot: '비밀번호를 잊으셨나요?',
    requestTitle: '비밀번호 재설정',
    requestSubtitle: '계정 이메일을 입력하면 비밀번호 재설정 링크를 보내 드립니다.',
    requestEmailLabel: '이메일',
    requestEmailPlaceholder: 'name@example.com',
    requestSubmit: '재설정 링크 전송',
    requestSubmitting: '전송 중...',
    sentTitle: '이메일을 확인하세요',
    sentSubtitle: '메일함에서 재설정 링크를 열어 주세요.',
    sentNotice: (email) => `${email}이(가) 가입되어 있다면 비밀번호 재설정 링크를 보냈습니다.`,
    resend: '메일 다시 전송',
    resending: '다시 전송 중...',
    resent: '재설정 메일을 다시 보냈습니다.',
    changeEmail: '다른 이메일 사용',
    backToLogin: '로그인으로 돌아가기',
    resetTitle: '새 비밀번호 설정',
    resetSubtitle: '비밀번호를 재설정한 뒤에는 다시 로그인해야 합니다.',
    newPassword: '새 비밀번호',
    newPasswordPlaceholder: '8자 이상',
    confirmPassword: '새 비밀번호 확인',
    confirmPlaceholder: '새 비밀번호 다시 입력',
    resetSubmit: '새 비밀번호 저장',
    resetSubmitting: '저장 중...',
    resetDoneTitle: '비밀번호를 재설정했습니다',
    resetDoneSubtitle: '새 비밀번호로 다시 로그인하세요.',
    invalidTitle: '재설정 링크가 올바르지 않습니다',
    invalidText: '링크가 올바르지 않거나 만료되었습니다. 새 링크를 요청하세요.',
    requestNew: '새 링크 요청',
    showNewPassword: '새 비밀번호 표시',
    hideNewPassword: '새 비밀번호 숨기기',
    showConfirmPassword: '확인 비밀번호 표시',
    hideConfirmPassword: '확인 비밀번호 숨기기',
  },
};

const es: AuthCopy = {
  locale: 'es-ES',
  eyebrow: 'PRIVATE CLOUD WORKSPACE',
  heroTitle: 'Gestiona tus archivos y enlaces',
  heroDesc: (brand) =>
    `Inicia sesión en ${brand} para acceder a los archivos de los volúmenes locales y del almacenamiento compatible con S3, y gestionar enlaces compartidos, la papelera y los archivos multicloud.`,
  highlights: [
    {
      title: 'Volúmenes locales y almacenamiento compatible con S3',
      desc: 'Elige el almacenamiento al subir',
    },
    {
      title: 'Subidas multiparte reanudables',
      desc: 'Envía archivos grandes por partes y recupera las interrupciones',
    },
    {
      title: 'Enlaces compartidos y papelera protegidos',
      desc: 'Configura código de acceso, caducidad y permisos de descarga',
    },
  ],
  storageCount: '16 backends de almacenamiento compatibles',
  siteSubtitleFallback: 'Espacio de almacenamiento en la nube privado',
  backHome: 'Volver al inicio',
  backProfile: 'Volver a ajustes personales',
  mobileBackHome: 'Inicio',
  mobileBackAdd: 'Atrás',
  mobileSub: 'Acceso seguro a tus archivos privados',
  footerBrand: 'MeowPan almacenamiento privado en la nube',
  heading: {
    login: 'Bienvenido de nuevo',
    add: 'Añadir cuenta',
    setup: 'Configurar el administrador del sitio',
    register: 'Crea tu cuenta de MeowPan',
    mfa: 'Verificación en dos pasos',
  },
  subheading: {
    login: 'Inicia sesión con tu correo y contraseña o con un proveedor habilitado',
    register: 'Al registrarte obtienes el espacio de trabajo y la cuota de almacenamiento',
    setup: 'Crea la primera cuenta de administrador con correo y contraseña',
  },
  tabs: {
    login: 'Iniciar sesión',
    register: 'Registrarse',
  },
  aria: {
    overlayLogin: 'Inicio de sesión de MeowPan',
    overlayAdd: 'Añadir cuenta',
  },
  setupNotice:
    'Primera configuración: la primera cuenta registrada será administradora del sistema',
  fields: {
    name: 'Nombre visible',
    namePlaceholder: 'Introduce un nombre visible',
    email: 'Correo electrónico',
    emailPlaceholder: 'name@example.com',
    password: 'Contraseña',
    passwordPlaceholder: 'Introduce la contraseña',
    verificationCode: 'Código de verificación por correo',
    sentTo: (email) => `Código enviado a ${email}`,
    showPassword: 'Mostrar contraseña',
    hidePassword: 'Ocultar contraseña',
  },
  errors: {
    generic: 'La operación falló. Vuelve a intentarlo más tarde.',
    invalidCredentials: 'Correo o contraseña incorrectos.',
    invalidTotp: 'Código de verificación no válido. Vuelve a introducirlo.',
    rateLimited: (seconds) =>
      seconds
        ? `Demasiados intentos. Vuelve a intentarlo en ${seconds} segundos.`
        : 'Demasiados intentos. Vuelve a intentarlo más tarde.',
    emailTaken: 'Este correo ya está registrado.',
    emailSendFailed:
      'No se pudo enviar el correo. Vuelve a intentarlo más tarde o contacta con un administrador.',
    registrationClosed: 'El registro está cerrado por ahora.',
    domainDenied: 'El registro no está disponible para este dominio de correo.',
    permissionDenied: 'No tienes permiso para esta acción.',
    accountUnavailable: 'Esta cuenta ya no está disponible. Vuelve a añadirla.',
    sessionExpired: 'Tu sesión ha caducado. Inicia sesión de nuevo.',
    emailUnverified: 'Verifica tu correo para continuar.',
  },
  fieldErrors: {
    emailRequired: 'Introduce tu correo electrónico.',
    emailInvalid: 'Introduce un correo electrónico válido.',
    nameRequired: 'Introduce un nombre.',
    nameTooLong: 'El nombre es demasiado largo.',
    passwordRequired: 'Introduce tu contraseña.',
    newPasswordRequired: 'Introduce una contraseña nueva.',
    passwordMin: 'La contraseña debe tener al menos 8 caracteres.',
    verificationInvalid: 'El código de verificación no es válido o ha caducado.',
    confirmRequired: 'Vuelve a introducir la contraseña nueva.',
    confirmMismatch: 'Las contraseñas no coinciden.',
    captchaRequired: 'Completa primero la verificación de seguridad.',
    captchaFailed: 'La verificación falló. Vuelve a intentarlo.',
  },
  remember: 'Mantener la sesión durante 7 días',
  submit: {
    login: 'Iniciar sesión',
    adding: 'Iniciar sesión y cambiar',
    register: 'Crear cuenta',
    setup: 'Crear cuenta',
    verifying: 'Verificar e iniciar sesión',
    signingIn: 'Iniciando sesión...',
    registering: 'Creando cuenta...',
  },
  code: {
    send: 'Enviar código',
    resend: 'Reenviar',
  },
  mfa: {
    label: 'Código de 6 dígitos de tu aplicación de autenticación',
    back: 'Volver al inicio de sesión',
    invalid: 'Código de verificación no válido. Vuelve a introducirlo.',
  },
  oauth: {
    divider: 'O continúa con',
    signInWith: (provider) => `Iniciar sesión con ${provider}`,
    redirecting: 'Redirigiendo...',
  },
  toasts: {
    setupDone: 'Cuenta creada. Ya eres administrador.',
    loginDone: 'Sesión iniciada',
    registerDone: 'Cuenta creada',
  },
  recovery: {
    forgot: '¿Olvidaste tu contraseña?',
    requestTitle: 'Restablece tu contraseña',
    requestSubtitle:
      'Introduce el correo de tu cuenta y te enviaremos un enlace para restablecer la contraseña.',
    requestEmailLabel: 'Correo electrónico',
    requestEmailPlaceholder: 'name@example.com',
    requestSubmit: 'Enviar enlace',
    requestSubmitting: 'Enviando...',
    sentTitle: 'Revisa tu correo',
    sentSubtitle: 'Abre el enlace del correo para restablecer tu contraseña.',
    sentNotice: (email) =>
      `Si ${email} está registrado, hemos enviado un enlace para restablecer la contraseña.`,
    resend: 'Reenviar correo',
    resending: 'Reenviando...',
    resent: 'Correo de restablecimiento enviado de nuevo.',
    changeEmail: 'Usar otro correo',
    backToLogin: 'Volver al inicio de sesión',
    resetTitle: 'Establece una contraseña nueva',
    resetSubtitle: 'Tendrás que iniciar sesión de nuevo después de restablecerla.',
    newPassword: 'Contraseña nueva',
    newPasswordPlaceholder: 'Al menos 8 caracteres',
    confirmPassword: 'Confirmar contraseña nueva',
    confirmPlaceholder: 'Vuelve a introducir la contraseña nueva',
    resetSubmit: 'Guardar contraseña nueva',
    resetSubmitting: 'Guardando...',
    resetDoneTitle: 'Contraseña actualizada',
    resetDoneSubtitle: 'Inicia sesión de nuevo con tu contraseña nueva.',
    invalidTitle: 'Enlace de restablecimiento no válido',
    invalidText: 'Este enlace no es válido o ha caducado. Solicita uno nuevo.',
    requestNew: 'Solicitar un enlace nuevo',
    showNewPassword: 'Mostrar contraseña nueva',
    hideNewPassword: 'Ocultar contraseña nueva',
    showConfirmPassword: 'Mostrar confirmación',
    hideConfirmPassword: 'Ocultar confirmación',
  },
};

export const authText: Record<AuthCopy['locale'], AuthCopy> = {
  'zh-CN': zh,
  'zh-TW': zhTW,
  'en-US': en,
  'ja-JP': ja,
  'fr-FR': fr,
  'de-DE': de,
  'ko-KR': ko,
  'es-ES': es,
};

const cjk = /[\u3400-\u9fff]/;

export function authErrorText(err: unknown, copy: AuthCopy): string {
  const cjkLocale = copy.locale === 'zh-CN' || copy.locale === 'zh-TW';
  if (!(err instanceof ApiError)) {
    return cjkLocale ? formatApiErrorMessage(err) : copy.errors.generic;
  }
  if (err.code === 'RATE_LIMITED' || err.status === 429) {
    return copy.errors.rateLimited(err.retryAfterSeconds);
  }
  if (err.code === 'SESSION_EXPIRED') return copy.errors.sessionExpired;
  if (err.code === 'EMAIL_VERIFICATION_REQUIRED') return copy.errors.emailUnverified;
  if (err.status === 409 || err.code === 'NAME_CONFLICT') return copy.errors.emailTaken;
  if (err.status === 502 || err.code === 'PROVIDER_ERROR') return copy.errors.emailSendFailed;
  if (err.status === 401 && err.code !== 'MFA_REQUIRED') return copy.errors.invalidCredentials;
  if (err.status === 403 || err.code === 'PERMISSION_DENIED') {
    if (/域名/.test(err.message)) return copy.errors.domainDenied;
    if (/开放注册/.test(err.message)) return copy.errors.registrationClosed;
    return copy.errors.permissionDenied;
  }
  if (err.status === 404 && /账号/.test(err.message)) return copy.errors.accountUnavailable;
  if (cjkLocale) return formatApiErrorMessage(err);
  return cjk.test(err.message) || !err.message ? copy.errors.generic : err.message;
}

export function localizedFieldErrors(err: unknown, copy: AuthCopy): Record<string, string> {
  if (!(err instanceof ApiError) || !err.fieldErrors) return {};
  const cjkLocale = copy.locale === 'zh-CN' || copy.locale === 'zh-TW';
  const out: Record<string, string> = {};
  for (const [key, message] of Object.entries(err.fieldErrors)) {
    if (key === 'email') {
      if (err.status === 409 || /已注册|已被注册/.test(message)) out[key] = copy.errors.emailTaken;
      else if (/格式|有效/.test(message)) out[key] = copy.fieldErrors.emailInvalid;
      else if (/请输入/.test(message)) out[key] = copy.fieldErrors.emailRequired;
      else out[key] = cjkLocale ? message : copy.fieldErrors.emailInvalid;
    } else if (key === 'name') {
      if (/过长/.test(message)) out[key] = copy.fieldErrors.nameTooLong;
      else out[key] = copy.fieldErrors.nameRequired;
    } else if (key === 'password' || key === 'new_password') {
      out[key] = /至少|8/.test(message)
        ? copy.fieldErrors.passwordMin
        : /请输入/.test(message)
          ? copy.fieldErrors.passwordRequired
          : copy.fieldErrors.passwordMin;
    } else if (key === 'verification_code') {
      out[key] = copy.fieldErrors.verificationInvalid;
    } else if (key === 'captcha') {
      out[key] = /请先完成/.test(message)
        ? copy.fieldErrors.captchaRequired
        : cjkLocale
          ? message
          : copy.fieldErrors.captchaFailed;
    } else if (!cjkLocale && cjk.test(message)) {
      out[key] = copy.errors.generic;
    } else {
      out[key] = message;
    }
  }
  return out;
}
