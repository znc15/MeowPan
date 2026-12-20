import { ApiError, formatApiErrorMessage } from '../lib/api';

export type AuthCopy = {
  locale: 'zh-CN' | 'en-US';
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
  backProfile: '返回个人中心',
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
  backProfile: 'Back to profile',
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

export const authText: Record<AuthCopy['locale'], AuthCopy> = {
  'zh-CN': zh,
  'en-US': en,
};

const cjk = /[\u3400-\u9fff]/;

export function authErrorText(err: unknown, copy: AuthCopy): string {
  if (!(err instanceof ApiError)) return formatApiErrorMessage(err);
  const en = copy.locale === 'en-US';
  if (err.code === 'RATE_LIMITED' || err.status === 429) {
    return copy.errors.rateLimited(err.retryAfterSeconds);
  }
  if (err.code === 'SESSION_EXPIRED') return copy.errors.sessionExpired;
  if (err.code === 'EMAIL_VERIFICATION_REQUIRED') {
    return en ? 'Verify your email before continuing.' : '请先完成邮箱验证';
  }
  if (err.status === 409 || err.code === 'NAME_CONFLICT') return copy.errors.emailTaken;
  if (err.status === 502 || err.code === 'PROVIDER_ERROR') return copy.errors.emailSendFailed;
  if (err.status === 401 && err.code !== 'MFA_REQUIRED') return copy.errors.invalidCredentials;
  if (err.status === 403 || err.code === 'PERMISSION_DENIED') {
    if (/域名/.test(err.message)) return copy.errors.domainDenied;
    if (/开放注册/.test(err.message)) return copy.errors.registrationClosed;
    return copy.errors.permissionDenied;
  }
  if (err.status === 404 && /账号/.test(err.message)) return copy.errors.accountUnavailable;
  if (en && (cjk.test(err.message) || !err.message)) return copy.errors.generic;
  return formatApiErrorMessage(err);
}

export function localizedFieldErrors(err: unknown, copy: AuthCopy): Record<string, string> {
  if (!(err instanceof ApiError) || !err.fieldErrors) return {};
  const out: Record<string, string> = {};
  for (const [key, message] of Object.entries(err.fieldErrors)) {
    if (key === 'email') {
      if (err.status === 409 || /已注册|已被注册/.test(message)) out[key] = copy.errors.emailTaken;
      else if (/格式|有效/.test(message)) out[key] = copy.fieldErrors.emailInvalid;
      else if (/请输入/.test(message)) out[key] = copy.fieldErrors.emailRequired;
      else out[key] = copy.locale === 'zh-CN' ? message : copy.fieldErrors.emailInvalid;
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
    } else if (copy.locale === 'en-US' && cjk.test(message)) {
      out[key] = copy.errors.generic;
    } else {
      out[key] = message;
    }
  }
  return out;
}
