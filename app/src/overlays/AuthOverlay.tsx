import ThemeButton from '../components/ui/ThemeButton';
import { LanguageButton } from '../lib/i18n/AppearanceButtons';
import { useEffect, useRef, useState, type CSSProperties, type FormEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import {
  OAuthProviderMark,
  isRainbowProvider,
  rainbowChannelLabel,
  rainbowChannelsOf,
  type ProviderIconInfo,
} from '../components/ui/OAuthProviderMark';
import { ApiError, api, requestData, type CaptchaSubmission, type UserDTO } from '../lib/api';
import {
  CaptchaWidget,
  isCaptchaRequired,
  type CaptchaWidgetHandle,
} from '../components/ui/CaptchaWidget';
import { isNonChineseLocale, pickLocale } from '../lib/appearance';
import { useApp, loginRedirect } from '../lib/store';
import { enabledLogins, accountChanged } from '../lib/accountSession';
import { AuthResetConfirm, AuthResetRequest } from './AuthRecovery';
import { authErrorText, authText, localizedFieldErrors } from './AuthText';
import './auth-recovery.css';

type FieldErrors = Record<string, string>;
type RegStep = 1 | 2 | 3 | 'done';
type OAuthLoginChoice = {
  id: string;
  providerKey: string;
  channel?: string;
  shortLabel: string;
  iconProvider: ProviderIconInfo;
};

function compactOAuthLabel(raw: string): string {
  const trimmed = raw.trim();
  const cleaned = trimmed
    .replace(/\s*(?:快捷登录|一键登录|聚合登录|登录|Sign[\s-]*in|Log[\s-]*in|Login)$/i, '')
    .trim();
  return cleaned || trimmed;
}

const RECOVERY_INTENT_KEY = 'meowpan_auth_recovery_intent';

function hasRecoveryIntent() {
  if (typeof window === 'undefined') return false;
  try {
    const raw = sessionStorage.getItem(RECOVERY_INTENT_KEY);
    if (!raw) return false;
    const at = Number(raw);
    return Number.isFinite(at) && Date.now() - at < 30000;
  } catch {
    return false;
  }
}

function isValidEmail(value: string) {
  if (!value || value.length > 254 || /\s/.test(value)) return false;
  const parts = value.split('@');
  if (parts.length !== 2) return false;
  const [local, domain] = parts;
  if (!local || !domain || !domain.includes('.')) return false;
  return (
    !domain.startsWith('.') &&
    !domain.endsWith('.') &&
    !domain.includes('..') &&
    !local.startsWith('.') &&
    !local.endsWith('.')
  );
}

export default function AuthOverlay({
  onCancelAdd,
  resetToken,
}: {
  onCancelAdd?: () => void;
  resetToken?: string;
} = {}) {
  const adding = !!onCancelAdd;
  const { state, set, toast, openOverlay, finishLogin, refreshBootstrap } = useApp();
  const copy = pickLocale(state.locale, authText);
  const en = isNonChineseLocale(state.locale);
  const needsSetup = !adding && state.needsSetup;
  const registrationEnabled = !adding && (state.features.registration_enabled || needsSetup);
  const passwordResetEnabled =
    state.features.password_reset_enabled === true || state.features.smtp_configured === true;
  const requireEmailVerification =
    state.requireEmailVerification || state.features.email_verification_required === true;
  const loginCaptchaRequired = isCaptchaRequired(state.captcha, 'login');
  const regCaptchaRequired = !needsSetup && isCaptchaRequired(state.captcha, 'register');
  const captchaIsV3 = state.captcha?.provider === 'recaptcha_v3';
  const regCaptchaInStep1 = regCaptchaRequired && requireEmailVerification;
  const regCaptchaInStep3 = regCaptchaRequired && !requireEmailVerification;
  const isLogin = !needsSetup && (state.authMode === 'login' || !registrationEnabled);
  const [recovery, setRecovery] = useState<'request' | null>(() => {
    if (adding || needsSetup || !isLogin || resetToken) return null;
    return hasRecoveryIntent() ? 'request' : null;
  });
  const resetActive = !!resetToken;
  const back = () => {
    if (resetActive) {
      window.location.replace('/');
      return;
    }
    if (adding) onCancelAdd?.();
    else openOverlay('home');
  };

  // Shared & Login state
  const [showPwd, setShowPwd] = useState(false);
  const [showConfirmPwd, setShowConfirmPwd] = useState(false);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [name, setName] = useState('');
  const [rememberMe, setRememberMe] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const [oauthLoading, setOauthLoading] = useState<string | null>(null);
  const [mfa, setMfa] = useState(false);
  const [code, setCode] = useState('');

  // 3-Step Registration Wizard state
  const [regStep, setRegStep] = useState<RegStep>(1);
  const [codeRequired, setCodeRequired] = useState(false);
  const [verificationCode, setVerificationCode] = useState('');
  const [resendCooldown, setResendCooldown] = useState(0);
  const [registeredUser, setRegisteredUser] = useState<UserDTO | null>(null);
  const [loginCaptcha, setLoginCaptcha] = useState<CaptchaSubmission | null>(null);
  const [regCaptcha, setRegCaptcha] = useState<CaptchaSubmission | null>(null);
  const [regResendCaptcha, setRegResendCaptcha] = useState<CaptchaSubmission | null>(null);
  const [showRegResendCaptcha, setShowRegResendCaptcha] = useState(false);

  const nameRef = useRef<HTMLInputElement>(null);
  const emailRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const confirmPwdRef = useRef<HTMLInputElement>(null);
  const regCodeRef = useRef<HTMLInputElement>(null);
  const overlayRef = useRef<HTMLDivElement>(null);
  const loginCaptchaRef = useRef<CaptchaWidgetHandle>(null);
  const regCaptchaRef = useRef<CaptchaWidgetHandle>(null);
  const regResendCaptchaRef = useRef<CaptchaWidgetHandle>(null);

  useEffect(() => {
    if (resendCooldown <= 0) return;
    const timer = window.setInterval(() => {
      setResendCooldown((prev) => (prev <= 1 ? 0 : prev - 1));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [resendCooldown]);

  useEffect(() => {
    const overlay = overlayRef.current;
    if (!overlay) return;
    const parent = overlay.parentElement;
    const siblings: Array<{ el: HTMLElement; inert: boolean; ariaHidden: string | null }> = [];
    if (parent) {
      for (const child of Array.from(parent.children)) {
        if (child === overlay || !(child instanceof HTMLElement)) continue;
        if (
          child.id === 'toast-container' ||
          child.id === 'modal-root' ||
          child.id === 'context-menu'
        ) {
          continue;
        }
        siblings.push({
          el: child,
          inert: child.hasAttribute('inert'),
          ariaHidden: child.getAttribute('aria-hidden'),
        });
        child.setAttribute('inert', '');
        child.setAttribute('aria-hidden', 'true');
      }
    }
    const getFocusable = () =>
      Array.from(
        overlay.querySelectorAll<HTMLElement>(
          'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
        ),
      ).filter((el) => el.getClientRects().length > 0);
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Tab') return;
      const items = getFocusable();
      if (items.length === 0) {
        event.preventDefault();
        overlay.focus();
        return;
      }
      const first = items[0];
      const last = items[items.length - 1];
      const active = document.activeElement;
      if (!(active instanceof HTMLElement) || !overlay.contains(active)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
        return;
      }
      if (event.shiftKey && active === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && active === last) {
        event.preventDefault();
        first.focus();
      }
    };
    overlay.addEventListener('keydown', onKeyDown);
    if (!overlay.contains(document.activeElement)) {
      overlay.focus({ preventScroll: true });
    }
    return () => {
      overlay.removeEventListener('keydown', onKeyDown);
      for (const item of siblings) {
        if (!item.inert) item.el.removeAttribute('inert');
        if (item.ariaHidden === null) item.el.removeAttribute('aria-hidden');
        else item.el.setAttribute('aria-hidden', item.ariaHidden);
      }
    };
  }, []);

  useEffect(() => {
    try {
      sessionStorage.removeItem(RECOVERY_INTENT_KEY);
    } catch {
      // Storage may be disabled.
    }
  }, []);

  const exitReset = () => {
    window.location.replace('/login');
  };

  const requestNewReset = () => {
    try {
      sessionStorage.setItem(RECOVERY_INTENT_KEY, String(Date.now()));
    } catch {
      // Storage may be disabled.
    }
    window.location.replace('/login');
  };

  const exitRecovery = () => {
    setRecovery(null);
    setFormError(null);
    setFieldErrors({});
    requestAnimationFrame(() => emailRef.current?.focus());
  };

  const openRecovery = () => {
    setRecovery('request');
    setFormError(null);
    setFieldErrors({});
  };

  const loginProviders = enabledLogins(state.oauthProviders);
  const loginChoices = loginProviders.flatMap<OAuthLoginChoice>((provider) => {
    if (isRainbowProvider(provider)) {
      return rainbowChannelsOf(provider).map((ch) => ({
        id: `${provider.provider_key}:${ch}`,
        providerKey: provider.provider_key,
        channel: ch,
        shortLabel: compactOAuthLabel(rainbowChannelLabel(ch, en)),
        iconProvider: {
          provider_key: provider.provider_key,
          protocol: 'rainbow',
          rainbow_type: ch,
        },
      }));
    }
    return [
      {
        id: provider.provider_key,
        providerKey: provider.provider_key,
        shortLabel: compactOAuthLabel(provider.display_name),
        iconProvider: provider,
      },
    ];
  });
  const showForgot = isLogin && !adding && !needsSetup && !mfa && !resetActive && recovery === null;

  const switchMode = (mode: 'login' | 'register') => {
    if (mode === 'register' && !registrationEnabled) return;
    if (mode === 'login' && needsSetup) return;
    set('authMode', mode);
    setFormError(null);
    setFieldErrors({});
    setPassword('');
    setConfirmPassword('');
    setMfa(false);
    setCode('');
    setRecovery(null);
    setRegStep(1);
    setCodeRequired(false);
    setVerificationCode('');
    setResendCooldown(0);
    setRegisteredUser(null);
    setLoginCaptcha(null);
    setRegCaptcha(null);
    setRegResendCaptcha(null);
    setShowRegResendCaptcha(false);
  };

  const clearFieldError = (key: string) => {
    setFieldErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const handleResendRegCode = async () => {
    if (submitting || resendCooldown > 0) return;
    if (regCaptchaRequired && !captchaIsV3 && !regResendCaptcha) {
      setShowRegResendCaptcha(true);
      setFieldErrors((prev) => ({ ...prev, captcha: copy.fieldErrors.captchaRequired }));
      return;
    }
    setSubmitting(true);
    setFormError(null);
    clearFieldError('captcha');
    try {
      let captchaSub: CaptchaSubmission | undefined;
      if (regCaptchaRequired) {
        const resolved = captchaIsV3
          ? await regResendCaptchaRef.current?.execute()
          : regResendCaptcha;
        if (!resolved) {
          setFieldErrors((prev) => ({ ...prev, captcha: copy.fieldErrors.captchaRequired }));
          return;
        }
        captchaSub = resolved;
      }
      const res = await api.auth.sendRegistrationCode(email.trim(), captchaSub);
      setCodeRequired(res.required !== false);
      setVerificationCode('');
      setResendCooldown(60);
      setShowRegResendCaptcha(false);
      setRegResendCaptcha(null);
      requestAnimationFrame(() => regCodeRef.current?.focus());
    } catch (err) {
      if (regCaptchaRequired) {
        regResendCaptchaRef.current?.reset();
        setRegResendCaptcha(null);
      }
      const fields = localizedFieldErrors(err, copy);
      if (fields.captcha) {
        if (!captchaIsV3) setShowRegResendCaptcha(true);
        setFieldErrors((prev) => ({ ...prev, captcha: fields.captcha }));
      } else {
        setFormError(authErrorText(err, copy));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleRegStep1 = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting) return;
    setFormError(null);
    const trimmedName = name.trim();
    const trimmedEmail = email.trim();
    const errors: FieldErrors = {};
    if (!trimmedName) errors.name = copy.fieldErrors.nameRequired;
    else if (trimmedName.length > 120) errors.name = copy.fieldErrors.nameTooLong;
    if (!trimmedEmail) errors.email = copy.fieldErrors.emailRequired;
    else if (!isValidEmail(trimmedEmail)) errors.email = copy.fieldErrors.emailInvalid;
    if (regCaptchaInStep1 && !captchaIsV3 && !regCaptcha) {
      errors.captcha = copy.fieldErrors.captchaRequired;
    }
    setFieldErrors(errors);
    if (Object.keys(errors).length > 0) {
      if (errors.name) nameRef.current?.focus();
      else if (errors.email) emailRef.current?.focus();
      return;
    }

    if (needsSetup || (!requireEmailVerification && regCaptchaRequired)) {
      setCodeRequired(false);
      setRegStep(2);
      return;
    }

    setSubmitting(true);
    try {
      let captchaSub: CaptchaSubmission | undefined;
      if (regCaptchaInStep1) {
        const resolved = captchaIsV3 ? await regCaptchaRef.current?.execute() : regCaptcha;
        if (!resolved) {
          setFieldErrors({ captcha: copy.fieldErrors.captchaRequired });
          return;
        }
        captchaSub = resolved;
      }
      const res = await api.auth.sendRegistrationCode(trimmedEmail, captchaSub);
      const required = res.required === true || (res.required === undefined && res.sent === true);
      setCodeRequired(required);
      setRegCaptcha(null);
      setShowRegResendCaptcha(false);
      setRegResendCaptcha(null);
      if (required) {
        setResendCooldown(60);
        setVerificationCode('');
      }
      setRegStep(2);
      if (required) requestAnimationFrame(() => regCodeRef.current?.focus());
    } catch (err) {
      if (regCaptchaInStep1) {
        regCaptchaRef.current?.reset();
        setRegCaptcha(null);
      }
      const fields = localizedFieldErrors(err, copy);
      if (Object.keys(fields).length > 0) {
        setFieldErrors(fields);
        if (fields.email) emailRef.current?.focus();
      } else {
        setFormError(authErrorText(err, copy));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleRegStep2 = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting) return;
    setFormError(null);
    setFieldErrors({});
    if (!codeRequired) {
      setRegStep(3);
      requestAnimationFrame(() => passwordRef.current?.focus());
      return;
    }
    const trimmedCode = verificationCode.trim();
    if (trimmedCode.length !== 6) {
      setFieldErrors({
        verification_code: en ? 'Enter the 6-digit verification code.' : '请输入 6 位邮箱验证码',
      });
      regCodeRef.current?.focus();
      return;
    }
    setSubmitting(true);
    try {
      await api.auth.verifyRegistrationCode(email.trim(), trimmedCode);
      setRegStep(3);
      requestAnimationFrame(() => passwordRef.current?.focus());
    } catch (err) {
      const fields = localizedFieldErrors(err, copy);
      if (fields.verification_code || fields.code) {
        setFieldErrors({ verification_code: fields.verification_code || fields.code });
        regCodeRef.current?.focus();
      } else {
        setFormError(authErrorText(err, copy));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleRegStep3 = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting) return;
    setFormError(null);
    const errors: FieldErrors = {};
    if (!password) errors.password = copy.fieldErrors.passwordRequired;
    else if (Array.from(password).length < 8) errors.password = copy.fieldErrors.passwordMin;
    if (!confirmPassword) errors.confirm = copy.fieldErrors.confirmRequired;
    else if (confirmPassword !== password) errors.confirm = copy.fieldErrors.confirmMismatch;
    if (regCaptchaInStep3 && !codeRequired && !captchaIsV3 && !regCaptcha) {
      errors.captcha = copy.fieldErrors.captchaRequired;
    }
    setFieldErrors(errors);
    if (Object.keys(errors).length > 0) {
      if (errors.password) passwordRef.current?.focus();
      else if (errors.confirm) confirmPwdRef.current?.focus();
      return;
    }

    setSubmitting(true);
    try {
      let captchaSub: CaptchaSubmission | undefined;
      if (regCaptchaInStep3 && !codeRequired) {
        const resolved = captchaIsV3 ? await regCaptchaRef.current?.execute() : regCaptcha;
        if (!resolved) {
          setFieldErrors({ captcha: copy.fieldErrors.captchaRequired });
          return;
        }
        captchaSub = resolved;
      }
      const wasSetup = needsSetup;
      const { user } = await api.auth.register({
        name: name.trim(),
        email: email.trim(),
        password,
        verification_code: codeRequired ? verificationCode.trim() : undefined,
        ...(captchaSub ? { captcha: captchaSub } : {}),
      });
      setRegCaptcha(null);
      setRegisteredUser(user);
      setRegStep('done');
      await refreshBootstrap();
      toast(wasSetup ? copy.toasts.setupDone : copy.toasts.registerDone, 'success');
      window.setTimeout(() => finishLogin(user), 650);
    } catch (err) {
      if (regCaptchaInStep3 && !codeRequired) {
        regCaptchaRef.current?.reset();
        setRegCaptcha(null);
      }
      if (err instanceof ApiError && err.code === 'EMAIL_VERIFICATION_REQUIRED') {
        setCodeRequired(true);
        if (regCaptchaRequired) {
          setRegStep(1);
          setFormError(authErrorText(err, copy));
        } else {
          setRegStep(2);
          await handleResendRegCode();
        }
        return;
      }
      const fields = localizedFieldErrors(err, copy);
      if (fields.verification_code) {
        setRegStep(2);
        setFieldErrors(fields);
        requestAnimationFrame(() => regCodeRef.current?.focus());
      } else if (fields.email || fields.name) {
        setRegStep(1);
        setFieldErrors(fields);
      } else if (Object.keys(fields).length > 0) {
        setFieldErrors(fields);
        if (fields.password) passwordRef.current?.focus();
      } else {
        setFormError(authErrorText(err, copy));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleLoginSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting || oauthLoading) return;
    if (loginCaptchaRequired && !captchaIsV3 && !loginCaptcha) {
      setFieldErrors({ captcha: copy.fieldErrors.captchaRequired });
      setFormError(null);
      return;
    }
    setSubmitting(true);
    setFormError(null);
    setFieldErrors({});
    try {
      let captchaSub: CaptchaSubmission | undefined;
      if (loginCaptchaRequired) {
        const resolved = captchaIsV3 ? await loginCaptchaRef.current?.execute() : loginCaptcha;
        if (!resolved) {
          setFieldErrors({ captcha: copy.fieldErrors.captchaRequired });
          return;
        }
        captchaSub = resolved;
      }
      if (adding) {
        await requestData('/api/v1/auth/accounts/login', {
          method: 'POST',
          body: {
            email: email.trim(),
            password,
            remember_me: rememberMe,
            totp_code: mfa ? code : undefined,
            ...(captchaSub ? { captcha: captchaSub } : {}),
          },
        });
        accountChanged();
        return;
      }
      const { user } = await api.auth.login({
        email: email.trim(),
        password,
        remember_me: rememberMe,
        totp_code: mfa ? code : undefined,
        ...(captchaSub ? { captcha: captchaSub } : {}),
      });
      setLoginCaptcha(null);
      await refreshBootstrap();
      finishLogin(user);
      toast(copy.toasts.loginDone, 'success');
    } catch (err) {
      if (loginCaptchaRequired) {
        loginCaptchaRef.current?.reset();
        setLoginCaptcha(null);
      }
      if (err instanceof ApiError && err.status === 401 && err.code === 'MFA_REQUIRED') {
        setMfa(true);
        setCode('');
        if (mfa) setFormError(copy.mfa.invalid);
        requestAnimationFrame(() => document.getElementById('auth-totp')?.focus());
        return;
      }
      const errors = localizedFieldErrors(err, copy);
      if (Object.keys(errors).length > 0) {
        setFieldErrors(errors);
        if (errors.email && emailRef.current) emailRef.current.focus();
        else if (errors.password && passwordRef.current) passwordRef.current.focus();
      } else {
        setFormError(authErrorText(err, copy));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleOAuth = async (choice: OAuthLoginChoice) => {
    if (oauthLoading || submitting) return;
    setOauthLoading(choice.id);
    setFormError(null);
    setFieldErrors({});
    try {
      const purpose = adding ? 'add' : 'login';
      const returnTo = adding ? '/settings?account_added=1' : loginRedirect();
      const res = await api.oauth.start(choice.providerKey, purpose, returnTo, choice.channel);
      window.location.assign(res.authorize_url);
    } catch (err) {
      setFormError(authErrorText(err, copy));
      setOauthLoading(null);
    }
  };

  const emailError = fieldErrors.email;
  const passwordError = fieldErrors.password;
  const nameError = fieldErrors.name;
  const heading = mfa
    ? copy.heading.mfa
    : isLogin
      ? adding
        ? copy.heading.add
        : copy.heading.login
      : needsSetup
        ? copy.heading.setup
        : copy.heading.register;
  const subheading = mfa
    ? email
    : isLogin
      ? copy.subheading.login
      : needsSetup
        ? copy.subheading.setup
        : copy.subheading.register;
  const loginSubmitLabel = submitting
    ? copy.submit.signingIn
    : mfa
      ? copy.submit.verifying
      : adding
        ? copy.submit.adding
        : copy.submit.login;

  const highlightIcons = ['hard-drive', 'upload-cloud', 'shield-check'];
  const highlightStyles = [
    {
      backgroundColor: 'var(--md-primary-container)',
      color: 'var(--md-on-primary-container)',
    },
    {
      backgroundColor: 'var(--md-secondary-container)',
      color: 'var(--md-on-secondary-container)',
    },
    {
      backgroundColor: 'var(--md-primary-container)',
      color: 'var(--md-on-primary-container)',
    },
  ];
  const iconButtonClass =
    'md-btn-text md-ripple flex h-10 w-10 shrink-0 items-center justify-center rounded-[10px]';
  const textButtonClass =
    'md-btn-text md-ripple flex h-10 w-full items-center justify-center rounded-[10px] px-3 text-[15px] font-medium disabled:cursor-not-allowed disabled:opacity-60';

  const wizardSteps = [
    { num: 1 as const, label: en ? 'Basic info' : '基本信息' },
    { num: 2 as const, label: en ? 'Verify email' : '验证邮箱' },
    { num: 3 as const, label: en ? 'Set password' : '设置密码' },
  ];

  const stepState = (num: 1 | 2 | 3) => {
    if (regStep === 'done') return 'done';
    if (regStep === num) return 'active';
    return num < regStep ? 'done' : 'pending';
  };

  return (
    <div
      ref={overlayRef}
      id="auth-page-overlay"
      role="dialog"
      aria-modal="true"
      aria-label={adding ? copy.aria.overlayAdd : copy.aria.overlayLogin}
      tabIndex={-1}
      className="md-shell cv-overlay-enter fixed inset-0 z-50 block overflow-x-hidden overflow-y-auto"
      style={{ outline: 'none' }}
    >
      <div className="flex min-h-[100dvh] w-full flex-col lg:grid lg:grid-cols-12">
        {/* Desktop Left Showcase Panel */}
        <section
          className="cv-grid-backdrop relative hidden flex-col justify-between overflow-hidden border-r-[0.5px] border-[color:var(--md-outline-variant)] p-10 lg:col-span-6 lg:flex xl:col-span-7 xl:p-14"
          style={{ backgroundColor: 'var(--md-surface-container)' }}
        >
          <div className="flex items-center justify-between gap-4">
            <button
              id="auth-brand-home-btn"
              type="button"
              onClick={back}
              className="flex min-w-0 items-center gap-3 text-left"
            >
              <div
                className="flex h-11 w-11 shrink-0 items-center justify-center rounded-[12px] shadow-sm"
                style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
              >
                <Icon name="cloud" className="h-6 w-6" />
              </div>
              <div className="min-w-0">
                <span className="block truncate text-[15px] font-bold tracking-tight md-text">
                  {state.brand}
                </span>
                <div id="auth-left-brand-sub" className="text-[12px] md-text-variant">
                  {state.siteSubtitle || copy.siteSubtitleFallback}
                </div>
              </div>
            </button>
            <button
              id="auth-back-home-desktop"
              type="button"
              onClick={back}
              className="md-btn-text md-ripple inline-flex h-9 shrink-0 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-medium"
            >
              <Icon name="arrow-left" className="h-4 w-4" />
              <span id="auth-back-home-label">{adding ? copy.backProfile : copy.backHome}</span>
            </button>
          </div>

          <div className="my-auto max-w-lg py-10">
            <p
              id="auth-left-pill"
              className="font-mono text-[12px] font-semibold tracking-[0.14em] uppercase"
              style={{ color: 'var(--md-primary)' }}
            >
              {copy.eyebrow}
            </p>
            <h1
              id="auth-left-title"
              className="mt-4 text-[34px] font-bold leading-[1.18] tracking-tight md-text xl:text-[40px]"
            >
              {copy.heroTitle}
            </h1>
            <p id="auth-left-desc" className="mt-3.5 text-[15px] leading-relaxed md-text-variant">
              {copy.heroDesc(state.brand)}
            </p>

            <div className="mt-9 divide-y-[0.5px] divide-[color:var(--md-outline-variant)] mp-hairline-t mp-hairline-b">
              {copy.highlights.map((item, index) => (
                <div className="flex items-center gap-3.5 py-4" key={item.title}>
                  <div
                    className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px]"
                    style={highlightStyles[index] ?? highlightStyles[0]}
                  >
                    <Icon name={highlightIcons[index] ?? 'cloud'} className="h-4 w-4" />
                  </div>
                  <div className="min-w-0">
                    <div id={`auth-hl${index + 1}-t`} className="text-[15px] font-semibold md-text">
                      {item.title}
                    </div>
                    <div
                      id={`auth-hl${index + 1}-d`}
                      className="mt-0.5 text-[12px] md-text-variant"
                    >
                      {item.desc}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          </div>

          <div className="flex items-center justify-between gap-4 text-[12px] md-text-variant">
            <span>{copy.storageCount}</span>
          </div>
        </section>

        {/* Right Auth Panel */}
        <section
          className="md-sheet flex min-h-[100dvh] w-full min-w-0 flex-1 flex-col lg:col-span-6 lg:min-h-0 xl:col-span-5"
          style={{ borderRadius: 0 }}
        >
          <div className="auth-topbar flex h-14 shrink-0 items-center justify-between gap-2 px-3 lg:h-auto lg:justify-end lg:px-8 lg:pt-6">
            <button
              id="auth-mob-back-btn"
              type="button"
              onClick={back}
              className="md-btn-text md-ripple flex h-10 shrink-0 items-center gap-1 rounded-[10px] px-2 text-[12px] font-medium lg:hidden"
            >
              <Icon name="chevron-left" className="h-5 w-5" />
              <span id="auth-mob-back-label">
                {adding ? copy.mobileBackAdd : copy.mobileBackHome}
              </span>
            </button>
            <span className="min-w-0 flex-1 truncate text-center text-[15px] font-semibold md-text lg:hidden">
              {state.brand}
            </span>
            <div className="flex shrink-0 items-center gap-1">
              <LanguageButton
                locale={state.locale}
                onChange={(next) => set('locale', next)}
                className={iconButtonClass}
              />
              <ThemeButton id="auth-mob-theme-btn" className={iconButtonClass + ' lg:hidden'} />
              <ThemeButton
                id="auth-desk-theme-btn"
                className="md-btn-text md-ripple hidden h-9 w-9 shrink-0 items-center justify-center rounded-[10px] lg:flex"
              />
            </div>
          </div>

          <div className="mx-auto flex w-full max-w-[420px] min-w-0 flex-1 flex-col justify-between px-6 pt-7 pb-8 lg:justify-center lg:px-8 lg:py-8">
            <div className="min-w-0">
              {/* Mobile Brand Emblem */}
              <div className="mb-6 flex items-center gap-3.5 lg:hidden">
                <div
                  className="flex h-12 w-12 shrink-0 items-center justify-center rounded-[14px] shadow-sm"
                  style={{ backgroundColor: 'var(--md-primary)', color: 'var(--md-on-primary)' }}
                >
                  <Icon name="cloud" className="h-6 w-6" />
                </div>
                <div className="min-w-0">
                  <div className="truncate text-[15px] font-bold tracking-tight md-text">
                    {state.brand}
                  </div>
                  <div id="auth-mob-sub" className="mt-0.5 text-[12px] md-text-variant">
                    {copy.mobileSub}
                  </div>
                </div>
              </div>

              {resetActive && resetToken ? (
                <AuthResetConfirm
                  key={resetToken}
                  copy={copy}
                  token={resetToken}
                  onExit={exitReset}
                  onRequestNew={requestNewReset}
                />
              ) : recovery === 'request' ? (
                <AuthResetRequest
                  copy={copy}
                  initialEmail={email}
                  smtpEnabled={passwordResetEnabled}
                  captcha={state.captcha}
                  theme={state.theme}
                  locale={state.locale}
                  onBack={exitRecovery}
                />
              ) : (
                <>
                  <div className="mb-5">
                    <h2
                      id="auth-heading"
                      className="text-[24px] font-bold tracking-tight md-text lg:text-[26px]"
                    >
                      {heading}
                    </h2>
                    <p id="auth-subheading" className="mt-1 text-[12px] md-text-variant">
                      {subheading}
                    </p>
                  </div>

                  {/* Segmented Login / Register Switcher */}
                  {registrationEnabled && !mfa && regStep !== 'done' ? (
                    <div className="md-container relative mb-5 grid grid-cols-2 rounded-[12px] p-1">
                      <div
                        id="auth-tab-slider"
                        className="cv-auth-slider"
                        style={
                          {
                            transform: isLogin ? 'translateX(0%)' : 'translateX(100%)',
                          } as CSSProperties
                        }
                      />
                      <button
                        id="auth-tab-login"
                        type="button"
                        disabled={needsSetup}
                        onClick={() => switchMode('login')}
                        className="relative z-10 flex h-9 items-center justify-center rounded-[8px] text-[15px] font-semibold transition-colors disabled:cursor-not-allowed disabled:opacity-50"
                        style={{
                          color: isLogin
                            ? 'var(--md-on-secondary-container)'
                            : 'var(--md-on-surface-variant)',
                        }}
                      >
                        {copy.tabs.login}
                      </button>
                      <button
                        id="auth-tab-register"
                        type="button"
                        onClick={() => switchMode('register')}
                        className="relative z-10 flex h-9 items-center justify-center rounded-[8px] text-[15px] font-semibold transition-colors"
                        style={{
                          color: !isLogin
                            ? 'var(--md-on-secondary-container)'
                            : 'var(--md-on-surface-variant)',
                        }}
                      >
                        {copy.tabs.register}
                      </button>
                    </div>
                  ) : null}

                  {needsSetup && regStep !== 'done' ? (
                    <div
                      role="status"
                      className="mp-status-info mb-5 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
                    >
                      <Icon name="shield-check" className="mt-0.5 h-4 w-4 shrink-0" />
                      <span className="min-w-0 break-words">{copy.setupNotice}</span>
                    </div>
                  ) : null}

                  {/* LOGIN FORM */}
                  {isLogin ? (
                    <>
                      <form id="auth-form" className="space-y-4" onSubmit={handleLoginSubmit}>
                        {formError ? (
                          <div
                            role="alert"
                            className="mp-status-error flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
                          >
                            <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
                            <span className="min-w-0 break-words">{formError}</span>
                          </div>
                        ) : null}

                        {mfa ? (
                          <div className="space-y-4">
                            <div>
                              <label
                                htmlFor="auth-totp"
                                className="mb-1.5 block text-[12px] font-medium md-text-variant"
                              >
                                {copy.mfa.label}
                              </label>
                              <input
                                id="auth-totp"
                                autoFocus
                                required
                                inputMode="numeric"
                                autoComplete="one-time-code"
                                pattern="[0-9]{6}"
                                maxLength={6}
                                value={code}
                                onChange={(e) => setCode(e.target.value.replace(/\D/g, ''))}
                                className="md-container mp-hairline md-text h-12 w-full rounded-[12px] px-4 text-[15px] tracking-[0.2em] lg:h-11"
                              />
                            </div>
                            <button
                              id="auth-mfa-back"
                              type="button"
                              disabled={submitting}
                              className={textButtonClass}
                              onClick={() => {
                                setMfa(false);
                                setCode('');
                                setFormError(null);
                              }}
                            >
                              {copy.mfa.back}
                            </button>
                          </div>
                        ) : (
                          <>
                            <div>
                              <label
                                id="auth-email-label"
                                htmlFor="auth-email-input"
                                className="mb-1.5 block text-[12px] font-medium md-text-variant"
                              >
                                {copy.fields.email}
                              </label>
                              <input
                                ref={emailRef}
                                id="auth-email-input"
                                type="email"
                                required
                                autoComplete="email"
                                placeholder={copy.fields.emailPlaceholder}
                                value={email}
                                onChange={(event) => {
                                  setEmail(event.target.value);
                                  clearFieldError('email');
                                }}
                                aria-invalid={emailError ? true : undefined}
                                aria-describedby={emailError ? 'auth-email-error' : undefined}
                                className="md-container mp-hairline md-text h-12 w-full rounded-[12px] px-4 text-[15px] lg:h-11"
                                style={
                                  emailError
                                    ? { boxShadow: 'inset 0 0 0 1px var(--rx-red-8)' }
                                    : undefined
                                }
                              />
                              {emailError ? (
                                <p
                                  id="auth-email-error"
                                  role="alert"
                                  className="mt-1.5 text-[12px] font-medium"
                                  style={{ color: 'var(--rx-red-11)' }}
                                >
                                  {emailError}
                                </p>
                              ) : null}
                            </div>

                            <div>
                              <label
                                id="auth-pwd-label"
                                htmlFor="auth-pwd-input"
                                className="mb-1.5 block text-[12px] font-medium md-text-variant"
                              >
                                {copy.fields.password}
                              </label>
                              <div className="relative">
                                <input
                                  ref={passwordRef}
                                  id="auth-pwd-input"
                                  type={showPwd ? 'text' : 'password'}
                                  required
                                  autoComplete="current-password"
                                  placeholder={copy.fields.passwordPlaceholder}
                                  value={password}
                                  onChange={(event) => {
                                    setPassword(event.target.value);
                                    clearFieldError('password');
                                  }}
                                  aria-invalid={passwordError ? true : undefined}
                                  aria-describedby={passwordError ? 'auth-pwd-error' : undefined}
                                  className="md-container mp-hairline md-text h-12 w-full rounded-[12px] pr-11 pl-4 text-[15px] lg:h-11"
                                  style={
                                    passwordError
                                      ? { boxShadow: 'inset 0 0 0 1px var(--rx-red-8)' }
                                      : undefined
                                  }
                                />
                                <button
                                  id="auth-toggle-pwd"
                                  type="button"
                                  onClick={() => setShowPwd((value) => !value)}
                                  className="md-text-variant absolute top-1/2 right-2 flex h-9 w-9 -translate-y-1/2 items-center justify-center rounded-[8px]"
                                  aria-label={
                                    showPwd ? copy.fields.hidePassword : copy.fields.showPassword
                                  }
                                  aria-pressed={showPwd}
                                >
                                  <Icon name={showPwd ? 'eye-off' : 'eye'} className="h-4 w-4" />
                                </button>
                              </div>
                              {passwordError ? (
                                <p
                                  id="auth-pwd-error"
                                  role="alert"
                                  className="mt-1.5 text-[12px] font-medium"
                                  style={{ color: 'var(--rx-red-11)' }}
                                >
                                  {passwordError}
                                </p>
                              ) : null}
                            </div>

                            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 pt-0.5 text-[12px]">
                              <label className="flex cursor-pointer items-center gap-2 md-text-variant">
                                <input
                                  id="auth-remember-input"
                                  type="checkbox"
                                  checked={rememberMe}
                                  onChange={(event) => setRememberMe(event.target.checked)}
                                  className="md-checkbox"
                                />
                                <span id="auth-remember-label">{copy.remember}</span>
                              </label>
                              {showForgot ? (
                                <button
                                  id="auth-forgot-btn"
                                  type="button"
                                  onClick={openRecovery}
                                  className="md-btn-text md-ripple -my-1 inline-flex min-h-[40px] shrink-0 items-center rounded-[8px] px-2 text-[12px] font-medium"
                                >
                                  {copy.recovery.forgot}
                                </button>
                              ) : null}
                            </div>
                          </>
                        )}

                        {loginCaptchaRequired ? (
                          <CaptchaWidget
                            ref={loginCaptchaRef}
                            id="auth-login-captcha"
                            config={state.captcha}
                            scene="login"
                            theme={state.theme}
                            locale={state.locale}
                            onChange={(val) => {
                              setLoginCaptcha(val);
                              clearFieldError('captcha');
                            }}
                            error={fieldErrors.captcha}
                          />
                        ) : null}

                        <button
                          id="auth-submit-btn"
                          type="submit"
                          disabled={
                            submitting || oauthLoading !== null || (mfa && code.length !== 6)
                          }
                          aria-busy={submitting}
                          className="md-btn-filled md-ripple mt-2 flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
                        >
                          {submitting ? (
                            <span
                              className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                              aria-hidden="true"
                            />
                          ) : null}
                          <span>{loginSubmitLabel}</span>
                        </button>
                      </form>

                      {!mfa && loginChoices.length > 0 ? (
                        <div className="mt-5">
                          <div className="flex items-center gap-3 text-[12px] md-text-variant">
                            <span
                              className="h-[0.5px] flex-1"
                              style={{ backgroundColor: 'var(--md-outline-variant)' }}
                            />
                            <span>{copy.oauth.divider}</span>
                            <span
                              className="h-[0.5px] flex-1"
                              style={{ backgroundColor: 'var(--md-outline-variant)' }}
                            />
                          </div>
                          <div className="auth-oauth-row" data-oauth-login-row>
                            {loginChoices.map((choice) => {
                              const busy = oauthLoading === choice.id;
                              const fullLabel = copy.oauth.signInWith(choice.shortLabel);
                              return (
                                <button
                                  key={choice.id}
                                  type="button"
                                  data-oauth-provider={choice.providerKey}
                                  data-oauth-channel={choice.channel}
                                  disabled={oauthLoading !== null || submitting}
                                  aria-busy={busy}
                                  aria-label={busy ? copy.oauth.redirecting : fullLabel}
                                  title={fullLabel}
                                  onClick={() => void handleOAuth(choice)}
                                  className="auth-oauth-btn md-ripple"
                                >
                                  {busy ? (
                                    <span
                                      className="h-3.5 w-3.5 shrink-0 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                                      aria-hidden="true"
                                    />
                                  ) : (
                                    <OAuthProviderMark
                                      provider={choice.iconProvider}
                                      size={16}
                                      className="shrink-0"
                                    />
                                  )}
                                  <span className="auth-oauth-label">{choice.shortLabel}</span>
                                </button>
                              );
                            })}
                          </div>
                        </div>
                      ) : null}
                    </>
                  ) : (
                    /* 3-STEP REGISTRATION WIZARD */
                    <div>
                      <ol
                        className="auth-wizard-steps"
                        aria-label={en ? 'Registration steps' : '注册步骤'}
                      >
                        {wizardSteps.map((s) => {
                          const st = stepState(s.num);
                          return (
                            <li
                              key={s.num}
                              className="auth-wizard-step"
                              data-state={st}
                              aria-current={st === 'active' ? 'step' : undefined}
                            >
                              <span className="auth-wizard-badge">
                                {st === 'done' ? <Icon name="check" className="h-3 w-3" /> : s.num}
                              </span>
                              <span className="truncate">{s.label}</span>
                            </li>
                          );
                        })}
                      </ol>

                      {formError ? (
                        <div
                          role="alert"
                          className="mp-status-error mb-4 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
                        >
                          <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
                          <span className="min-w-0 break-words">{formError}</span>
                        </div>
                      ) : null}

                      {regStep === 1 && (
                        <form
                          id="auth-form"
                          noValidate
                          className="space-y-4"
                          onSubmit={handleRegStep1}
                        >
                          <div id="auth-name-wrap">
                            <label
                              id="auth-name-label"
                              htmlFor="auth-name-input"
                              className="mb-1.5 block text-[12px] font-medium md-text-variant"
                            >
                              {copy.fields.name}
                            </label>
                            <input
                              ref={nameRef}
                              id="auth-name-input"
                              type="text"
                              required
                              autoFocus
                              autoComplete="name"
                              placeholder={copy.fields.namePlaceholder}
                              value={name}
                              onChange={(event) => {
                                setName(event.target.value);
                                clearFieldError('name');
                              }}
                              aria-invalid={nameError ? true : undefined}
                              aria-describedby={nameError ? 'auth-name-error' : undefined}
                              className="md-container mp-hairline md-text h-12 w-full rounded-[12px] px-4 text-[15px] lg:h-11"
                              style={
                                nameError
                                  ? { boxShadow: 'inset 0 0 0 1px var(--rx-red-8)' }
                                  : undefined
                              }
                            />
                            {nameError ? (
                              <p
                                id="auth-name-error"
                                role="alert"
                                className="mt-1.5 text-[12px] font-medium"
                                style={{ color: 'var(--rx-red-11)' }}
                              >
                                {nameError}
                              </p>
                            ) : null}
                          </div>

                          <div>
                            <label
                              id="auth-email-label"
                              htmlFor="auth-email-input"
                              className="mb-1.5 block text-[12px] font-medium md-text-variant"
                            >
                              {copy.fields.email}
                            </label>
                            <input
                              ref={emailRef}
                              id="auth-email-input"
                              type="email"
                              required
                              autoComplete="email"
                              placeholder={copy.fields.emailPlaceholder}
                              value={email}
                              onChange={(event) => {
                                setEmail(event.target.value);
                                setVerificationCode('');
                                clearFieldError('email');
                              }}
                              aria-invalid={emailError ? true : undefined}
                              aria-describedby={emailError ? 'auth-email-error' : undefined}
                              className="md-container mp-hairline md-text h-12 w-full rounded-[12px] px-4 text-[15px] lg:h-11"
                              style={
                                emailError
                                  ? { boxShadow: 'inset 0 0 0 1px var(--rx-red-8)' }
                                  : undefined
                              }
                            />
                            {emailError ? (
                              <p
                                id="auth-email-error"
                                role="alert"
                                className="mt-1.5 text-[12px] font-medium"
                                style={{ color: 'var(--rx-red-11)' }}
                              >
                                {emailError}
                              </p>
                            ) : null}
                          </div>

                          {regCaptchaInStep1 ? (
                            <CaptchaWidget
                              ref={regCaptchaRef}
                              id="auth-reg-captcha-step1"
                              config={state.captcha}
                              scene="register"
                              theme={state.theme}
                              locale={state.locale}
                              onChange={(val) => {
                                setRegCaptcha(val);
                                clearFieldError('captcha');
                              }}
                              error={fieldErrors.captcha}
                            />
                          ) : null}

                          <button
                            id="auth-reg-next-1"
                            type="submit"
                            disabled={submitting}
                            aria-busy={submitting}
                            className="md-btn-filled md-ripple mt-2 flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
                          >
                            {submitting ? (
                              <span
                                className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                                aria-hidden="true"
                              />
                            ) : null}
                            <span>{en ? 'Next' : '下一步'}</span>
                          </button>
                        </form>
                      )}

                      {regStep === 2 && (
                        <form
                          id="auth-form"
                          noValidate
                          className="space-y-4"
                          onSubmit={handleRegStep2}
                        >
                          <div className="md-container mp-hairline rounded-[12px] px-4 py-3 text-[13px]">
                            <div className="flex items-center justify-between gap-2">
                              <span className="text-[12px] md-text-variant">
                                {copy.fields.name}
                              </span>
                              <span className="truncate font-semibold md-text">{name.trim()}</span>
                            </div>
                            <div className="mp-hairline-t mt-2 flex items-center justify-between gap-2 pt-2">
                              <span className="text-[12px] md-text-variant">
                                {copy.fields.email}
                              </span>
                              <span className="truncate font-mono text-[13px] font-medium md-text">
                                {email.trim()}
                              </span>
                            </div>
                          </div>

                          {codeRequired ? (
                            <div>
                              <label
                                htmlFor="registration-code"
                                className="mb-1.5 block text-[12px] font-medium md-text-variant"
                              >
                                {copy.fields.sentTo(email.trim())}
                              </label>
                              <div className="flex items-center gap-2">
                                <input
                                  ref={regCodeRef}
                                  id="registration-code"
                                  className="md-container mp-hairline md-text h-11 min-w-0 flex-1 rounded-[12px] px-4 font-mono text-[15px] tracking-[0.2em]"
                                  autoComplete="one-time-code"
                                  inputMode="numeric"
                                  required
                                  placeholder="000000"
                                  maxLength={6}
                                  value={verificationCode}
                                  onChange={(e) => {
                                    setVerificationCode(
                                      e.target.value.replace(/\D/g, '').slice(0, 6),
                                    );
                                    clearFieldError('verification_code');
                                  }}
                                  style={
                                    fieldErrors.verification_code
                                      ? { boxShadow: 'inset 0 0 0 1px var(--rx-red-8)' }
                                      : undefined
                                  }
                                />
                                <button
                                  type="button"
                                  disabled={submitting || resendCooldown > 0}
                                  onClick={() => void handleResendRegCode()}
                                  className="md-btn-tonal md-ripple h-11 shrink-0 rounded-[12px] px-3.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
                                >
                                  {resendCooldown > 0 ? `${resendCooldown}s` : copy.code.resend}
                                </button>
                              </div>
                              {fieldErrors.verification_code ? (
                                <p
                                  role="alert"
                                  className="mt-1.5 text-[12px] font-medium"
                                  style={{ color: 'var(--rx-red-11)' }}
                                >
                                  {fieldErrors.verification_code}
                                </p>
                              ) : null}
                              {regCaptchaRequired && (captchaIsV3 || showRegResendCaptcha) ? (
                                <div className="mt-3">
                                  <CaptchaWidget
                                    ref={regResendCaptchaRef}
                                    id="auth-reg-resend-captcha"
                                    config={state.captcha}
                                    scene="register"
                                    theme={state.theme}
                                    locale={state.locale}
                                    onChange={(val) => {
                                      setRegResendCaptcha(val);
                                      clearFieldError('captcha');
                                    }}
                                    error={fieldErrors.captcha}
                                  />
                                </div>
                              ) : null}
                            </div>
                          ) : (
                            <div className="mp-status-info flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium">
                              <Icon name="check-circle-2" className="mt-0.5 h-4 w-4 shrink-0" />
                              <span className="min-w-0 break-words">
                                {en
                                  ? 'Email verification code is not required right now. Confirm your email address above to continue.'
                                  : '当前无需邮箱验证码，请核对上方邮箱地址后继续设置密码。'}
                              </span>
                            </div>
                          )}

                          <button
                            id="auth-reg-next-2"
                            type="submit"
                            disabled={submitting || (codeRequired && verificationCode.length !== 6)}
                            aria-busy={submitting}
                            className="md-btn-filled md-ripple flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
                          >
                            {submitting ? (
                              <span
                                className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                                aria-hidden="true"
                              />
                            ) : null}
                            <span>
                              {codeRequired
                                ? en
                                  ? 'Verify and continue'
                                  : '验证并继续'
                                : en
                                  ? 'Confirm email and continue'
                                  : '确认邮箱并继续'}
                            </span>
                          </button>

                          <button
                            type="button"
                            disabled={submitting}
                            onClick={() => {
                              setFormError(null);
                              setFieldErrors({});
                              setRegStep(1);
                            }}
                            className={textButtonClass}
                          >
                            {en ? 'Back' : '上一步'}
                          </button>
                        </form>
                      )}

                      {regStep === 3 && (
                        <form
                          id="auth-form"
                          noValidate
                          className="space-y-4"
                          onSubmit={handleRegStep3}
                        >
                          <div>
                            <label
                              id="auth-pwd-label"
                              htmlFor="auth-pwd-input"
                              className="mb-1.5 block text-[12px] font-medium md-text-variant"
                            >
                              {copy.fields.password}
                            </label>
                            <div className="relative">
                              <input
                                ref={passwordRef}
                                id="auth-pwd-input"
                                type={showPwd ? 'text' : 'password'}
                                required
                                autoFocus
                                autoComplete="new-password"
                                placeholder={copy.recovery.newPasswordPlaceholder}
                                value={password}
                                onChange={(event) => {
                                  setPassword(event.target.value);
                                  clearFieldError('password');
                                }}
                                aria-invalid={passwordError ? true : undefined}
                                aria-describedby={passwordError ? 'auth-pwd-error' : undefined}
                                className="md-container mp-hairline md-text h-12 w-full rounded-[12px] pr-11 pl-4 text-[15px] lg:h-11"
                                style={
                                  passwordError
                                    ? { boxShadow: 'inset 0 0 0 1px var(--rx-red-8)' }
                                    : undefined
                                }
                              />
                              <button
                                id="auth-toggle-pwd"
                                type="button"
                                onClick={() => setShowPwd((value) => !value)}
                                className="md-text-variant absolute top-1/2 right-2 flex h-9 w-9 -translate-y-1/2 items-center justify-center rounded-[8px]"
                                aria-label={
                                  showPwd ? copy.fields.hidePassword : copy.fields.showPassword
                                }
                                aria-pressed={showPwd}
                              >
                                <Icon name={showPwd ? 'eye-off' : 'eye'} className="h-4 w-4" />
                              </button>
                            </div>
                            {passwordError ? (
                              <p
                                id="auth-pwd-error"
                                role="alert"
                                className="mt-1.5 text-[12px] font-medium"
                                style={{ color: 'var(--rx-red-11)' }}
                              >
                                {passwordError}
                              </p>
                            ) : null}
                          </div>

                          <div>
                            <label
                              htmlFor="auth-confirm-pwd-input"
                              className="mb-1.5 block text-[12px] font-medium md-text-variant"
                            >
                              {copy.recovery.confirmPassword}
                            </label>
                            <div className="relative">
                              <input
                                ref={confirmPwdRef}
                                id="auth-confirm-pwd-input"
                                type={showConfirmPwd ? 'text' : 'password'}
                                required
                                autoComplete="new-password"
                                placeholder={copy.recovery.confirmPlaceholder}
                                value={confirmPassword}
                                onChange={(event) => {
                                  setConfirmPassword(event.target.value);
                                  clearFieldError('confirm');
                                }}
                                aria-invalid={fieldErrors.confirm ? true : undefined}
                                className="md-container mp-hairline md-text h-12 w-full rounded-[12px] pr-11 pl-4 text-[15px] lg:h-11"
                                style={
                                  fieldErrors.confirm
                                    ? { boxShadow: 'inset 0 0 0 1px var(--rx-red-8)' }
                                    : undefined
                                }
                              />
                              <button
                                type="button"
                                onClick={() => setShowConfirmPwd((value) => !value)}
                                className="md-text-variant absolute top-1/2 right-2 flex h-9 w-9 -translate-y-1/2 items-center justify-center rounded-[8px]"
                                aria-label={
                                  showConfirmPwd
                                    ? copy.recovery.hideConfirmPassword
                                    : copy.recovery.showConfirmPassword
                                }
                                aria-pressed={showConfirmPwd}
                              >
                                <Icon
                                  name={showConfirmPwd ? 'eye-off' : 'eye'}
                                  className="h-4 w-4"
                                />
                              </button>
                            </div>
                            {fieldErrors.confirm ? (
                              <p
                                role="alert"
                                className="mt-1.5 text-[12px] font-medium"
                                style={{ color: 'var(--rx-red-11)' }}
                              >
                                {fieldErrors.confirm}
                              </p>
                            ) : null}
                          </div>

                          {regCaptchaInStep3 && !codeRequired ? (
                            <CaptchaWidget
                              ref={regCaptchaRef}
                              id="auth-reg-captcha-step3"
                              config={state.captcha}
                              scene="register"
                              theme={state.theme}
                              locale={state.locale}
                              onChange={(val) => {
                                setRegCaptcha(val);
                                clearFieldError('captcha');
                              }}
                              error={fieldErrors.captcha}
                            />
                          ) : null}

                          <button
                            id="auth-submit-btn"
                            type="submit"
                            disabled={submitting}
                            aria-busy={submitting}
                            className="md-btn-filled md-ripple mt-2 flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
                          >
                            {submitting ? (
                              <span
                                className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                                aria-hidden="true"
                              />
                            ) : null}
                            <span>
                              {submitting
                                ? copy.submit.registering
                                : needsSetup
                                  ? copy.submit.setup
                                  : copy.submit.register}
                            </span>
                          </button>

                          <button
                            type="button"
                            disabled={submitting}
                            onClick={() => {
                              setFormError(null);
                              setFieldErrors({});
                              setRegStep(2);
                            }}
                            className={textButtonClass}
                          >
                            {en ? 'Back' : '上一步'}
                          </button>
                        </form>
                      )}

                      {regStep === 'done' && (
                        <div className="space-y-4 py-4 text-center">
                          <div className="mp-status-success mx-auto flex h-14 w-14 items-center justify-center rounded-full">
                            <Icon name="check-circle-2" className="h-7 w-7" />
                          </div>
                          <div>
                            <div className="text-[18px] font-semibold md-text">
                              {needsSetup ? copy.toasts.setupDone : copy.toasts.registerDone}
                            </div>
                            <p className="mt-1 text-[13px] md-text-variant">
                              {en ? 'Entering your workspace…' : '正在进入工作台…'}
                            </p>
                          </div>
                          {registeredUser ? (
                            <button
                              type="button"
                              onClick={() => finishLogin(registeredUser)}
                              className="md-btn-filled md-ripple flex h-11 w-full items-center justify-center rounded-[12px] text-[14px] font-semibold"
                            >
                              {en ? 'Enter workspace' : '立即进入工作台'}
                            </button>
                          ) : null}
                        </div>
                      )}
                    </div>
                  )}
                </>
              )}
            </div>

            <div className="mp-hairline-t mt-8 flex items-center justify-between gap-3 pt-5 text-[12px]">
              <span className="min-w-0 truncate md-text-variant">{copy.footerBrand}</span>
              <button
                id="auth-footer-home-btn"
                type="button"
                onClick={back}
                className="shrink-0 font-medium hover:underline md-text lg:hidden"
              >
                {adding ? copy.backProfile : copy.backHome}
              </button>
            </div>
          </div>
        </section>
      </div>
    </div>
  );
}
