import ThemeButton from '../components/ui/ThemeButton';
import { LanguageButton } from '../lib/i18n/AppearanceButtons';
import { useEffect, useRef, useState, type CSSProperties, type FormEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import { ApiError, api, requestData, requestRaw, setCsrfToken, type UserDTO } from '../lib/api';
import { useApp, loginRedirect } from '../lib/store';
import { enabledLogins, accountChanged } from '../lib/accountSession';
import { AuthResetConfirm, AuthResetRequest } from './AuthRecovery';
import { authErrorText, authText, localizedFieldErrors } from './AuthText';
import './auth-recovery.css';

type FieldErrors = Record<string, string>;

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

export default function AuthOverlay({
  onCancelAdd,
  resetToken,
}: {
  onCancelAdd?: () => void;
  resetToken?: string;
} = {}) {
  const adding = !!onCancelAdd;
  const { state, set, toast, openOverlay, finishLogin, refreshBootstrap } = useApp();
  const copy = authText[state.locale];
  const needsSetup = !adding && state.needsSetup;
  const registrationEnabled = !adding && (state.features.registration_enabled || needsSetup);
  const passwordResetEnabled =
    'password_reset_enabled' in state.features && state.features.password_reset_enabled === true;
  const isLogin = !needsSetup && (state.authMode === 'login' || !registrationEnabled);
  const [recovery, setRecovery] = useState<'request' | null>(() => {
    if (adding || needsSetup || !isLogin || !passwordResetEnabled || resetToken) return null;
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
  const [showPwd, setShowPwd] = useState(false);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [name, setName] = useState('');
  const [rememberMe, setRememberMe] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const [oauthLoading, setOauthLoading] = useState<string | null>(null);
  const [mfa, setMfa] = useState(false);
  const [code, setCode] = useState('');
  const nameRef = useRef<HTMLInputElement>(null);
  const emailRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const overlayRef = useRef<HTMLDivElement>(null);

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
  const showForgot =
    passwordResetEnabled &&
    isLogin &&
    !adding &&
    !needsSetup &&
    !mfa &&
    !resetActive &&
    recovery === null;
  const [verifyEmail, askForCode] = useState(false);
  const [verificationCode, setVerificationCode] = useState('');
  const [sent, setSent] = useState(false);
  const sendCode = async () => {
    setSubmitting(true);
    setFormError(null);
    setSent(false);
    try {
      await requestRaw<void>('/api/v1/auth/registration-code', {
        method: 'POST',
        body: { email: email.trim() },
      });
      setVerificationCode('');
      setSent(true);
      requestAnimationFrame(() => document.getElementById('registration-code')?.focus());
    } catch (e) {
      setFormError(authErrorText(e, copy));
    } finally {
      setSubmitting(false);
    }
  };
  const register = async () => {
    const data = await requestData<{ user: UserDTO; csrf_token: string }>('/api/v1/auth/register', {
      method: 'POST',
      body: {
        email: email.trim(),
        name: name.trim(),
        password,
        verification_code: verifyEmail ? verificationCode : undefined,
      },
    });
    setCsrfToken(data.csrf_token);
    return data;
  };
  const switchMode = (mode: 'login' | 'register') => {
    if (mode === 'register' && !registrationEnabled) return;
    if (mode === 'login' && needsSetup) return;
    set('authMode', mode);
    setFormError(null);
    setFieldErrors({});
    setPassword('');
    setMfa(false);
    setCode('');
    setRecovery(null);
    askForCode(false);
    setVerificationCode('');
    setSent(false);
  };

  const clearFieldError = (key: string) => {
    setFieldErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting || oauthLoading) return;
    setSubmitting(true);
    setFormError(null);
    setFieldErrors({});
    try {
      const wasSetup = needsSetup;
      if (adding) {
        await requestData('/api/v1/auth/accounts/login', {
          method: 'POST',
          body: {
            email: email.trim(),
            password,
            remember_me: rememberMe,
            totp_code: mfa ? code : undefined,
          },
        });
        accountChanged();
        return;
      }
      const { user } = isLogin
        ? await api.auth.login({
            email: email.trim(),
            password,
            remember_me: rememberMe,
            totp_code: mfa ? code : undefined,
          })
        : await register();
      // Resolve site features and quota before opening the workspace. Large
      // personal file lists must not hold up an admin redirect.
      await refreshBootstrap();
      finishLogin(user);
      toast(
        wasSetup
          ? copy.toasts.setupDone
          : isLogin
            ? copy.toasts.loginDone
            : copy.toasts.registerDone,
        'success',
      );
    } catch (err) {
      if (!isLogin && err instanceof ApiError && err.code === 'EMAIL_VERIFICATION_REQUIRED') {
        askForCode(true);
        await sendCode();
        return;
      }
      if (isLogin && err instanceof ApiError && err.status === 401 && err.code === 'MFA_REQUIRED') {
        setMfa(true);
        setCode('');
        if (mfa) setFormError(copy.mfa.invalid);
        requestAnimationFrame(() => document.getElementById('auth-totp')?.focus());
        return;
      }
      const errors = localizedFieldErrors(err, copy);
      if (Object.keys(errors).length > 0) {
        setFieldErrors(errors);
        if (errors.name && nameRef.current) nameRef.current.focus();
        else if (errors.email && emailRef.current) emailRef.current.focus();
        else if (errors.password && passwordRef.current) passwordRef.current.focus();
        else if (errors.verification_code) document.getElementById('registration-code')?.focus();
      } else {
        setFormError(authErrorText(err, copy));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleOAuth = async (providerKey: string) => {
    if (oauthLoading || submitting) return;
    setOauthLoading(providerKey);
    setFormError(null);
    setFieldErrors({});
    try {
      const res = adding
        ? await requestData<{ authorize_url: string }>(
            '/api/v1/oauth/' + encodeURIComponent(providerKey) + '/start',
            { method: 'POST', body: { purpose: 'add', return_to: '/profile?account_added=1' } },
          )
        : await api.oauth.start(providerKey, {
            purpose: 'login',
            return_to: loginRedirect(),
          });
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
  const submitLabel = submitting
    ? isLogin
      ? copy.submit.signingIn
      : copy.submit.registering
    : isLogin
      ? mfa
        ? copy.submit.verifying
        : adding
          ? copy.submit.adding
          : copy.submit.login
      : needsSetup
        ? copy.submit.setup
        : copy.submit.register;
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
        {/* Desktop Left Showcase Panel (Hidden on Mobile < lg) */}
        <section
          className="cv-grid-backdrop relative hidden flex-col justify-between overflow-hidden border-r p-10 md-border-subtle lg:col-span-6 lg:flex xl:col-span-7 xl:p-14"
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

            <div className="mt-9 divide-y-[0.5px] mp-hairline-t mp-hairline-b">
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

        {/* Right Auth Panel (Desktop Right Column) / Dedicated Standalone Mobile Auth Interface (< lg) */}
        <section
          className="md-sheet flex min-h-[100dvh] w-full min-w-0 flex-1 flex-col lg:col-span-6 lg:min-h-0 xl:col-span-5"
          style={{ borderRadius: 0 }}
        >
          {/* Responsive Top Bar: mobile back/title, desktop utility actions */}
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

          {/* Centered Form Area */}
          <div className="mx-auto flex w-full max-w-[420px] min-w-0 flex-1 flex-col justify-between px-6 pt-7 pb-8 lg:justify-center lg:px-8 lg:py-8">
            <div className="min-w-0">
              {/* Mobile Dedicated Brand Emblem (< lg only) */}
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
                <AuthResetRequest copy={copy} initialEmail={email} onBack={exitRecovery} />
              ) : (
                <>
                  {/* Form Heading */}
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
                  {registrationEnabled && !mfa ? (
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

                  {needsSetup ? (
                    <div
                      role="status"
                      className="mp-status-info mb-5 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
                    >
                      <Icon name="shield-check" className="mt-0.5 h-4 w-4 shrink-0" />
                      <span className="min-w-0 break-words">{copy.setupNotice}</span>
                    </div>
                  ) : null}

                  {/* Unified Auth Form */}
                  <form id="auth-form" className="space-y-4" onSubmit={handleSubmit}>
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
                            className="md-container md-text h-12 w-full rounded-[12px] px-4 text-[15px] tracking-[0.2em] lg:h-11"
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
                        {!isLogin ? (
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
                              autoComplete="name"
                              placeholder={copy.fields.namePlaceholder}
                              value={name}
                              onChange={(event) => {
                                setName(event.target.value);
                                clearFieldError('name');
                              }}
                              aria-invalid={nameError ? true : undefined}
                              aria-describedby={nameError ? 'auth-name-error' : undefined}
                              className="md-container md-text h-12 w-full rounded-[12px] px-4 text-[15px] lg:h-11"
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
                        ) : null}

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
                              askForCode(false);
                              setSent(false);
                              clearFieldError('email');
                            }}
                            aria-invalid={emailError ? true : undefined}
                            aria-describedby={emailError ? 'auth-email-error' : undefined}
                            className="md-container md-text h-12 w-full rounded-[12px] px-4 text-[15px] lg:h-11"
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
                          {!isLogin && verifyEmail && (
                            <div className="mb-4">
                              <label
                                htmlFor="registration-code"
                                className="mb-1.5 block text-[12px] font-medium md-text-variant"
                              >
                                {sent ? copy.fields.sentTo(email) : copy.fields.verificationCode}
                              </label>
                              <div className="mp-row">
                                <input
                                  id="registration-code"
                                  className="md-container md-text h-11 min-w-0 flex-1 rounded-[12px] px-4 text-[15px]"
                                  autoComplete="one-time-code"
                                  inputMode="numeric"
                                  required
                                  pattern="[0-9]{6}"
                                  maxLength={6}
                                  value={verificationCode}
                                  onChange={(e) => {
                                    setVerificationCode(e.target.value.replace(/\D/g, ''));
                                    clearFieldError('verification_code');
                                  }}
                                />
                                <button
                                  className="mp-text"
                                  type="button"
                                  disabled={submitting}
                                  onClick={() => void sendCode()}
                                >
                                  {sent ? copy.code.resend : copy.code.send}
                                </button>
                              </div>
                              {fieldErrors.verification_code && (
                                <p
                                  role="alert"
                                  className="text-[12px]"
                                  style={{ color: 'var(--rx-red-11)' }}
                                >
                                  {fieldErrors.verification_code}
                                </p>
                              )}
                            </div>
                          )}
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
                              autoComplete={isLogin ? 'current-password' : 'new-password'}
                              placeholder={copy.fields.passwordPlaceholder}
                              value={password}
                              onChange={(event) => {
                                setPassword(event.target.value);
                                clearFieldError('password');
                              }}
                              aria-invalid={passwordError ? true : undefined}
                              aria-describedby={passwordError ? 'auth-pwd-error' : undefined}
                              className="md-container md-text h-12 w-full rounded-[12px] pr-11 pl-4 text-[15px] lg:h-11"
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

                        {isLogin ? (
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
                        ) : null}
                      </>
                    )}
                    <button
                      id="auth-submit-btn"
                      type="submit"
                      disabled={submitting || oauthLoading !== null || (mfa && code.length !== 6)}
                      aria-busy={submitting}
                      className="md-btn-filled md-ripple mt-2 flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
                    >
                      {submitting ? (
                        <span
                          className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                          aria-hidden="true"
                        />
                      ) : null}
                      <span>{submitLabel}</span>
                    </button>
                  </form>

                  {/* External OAuth Providers (only enabled login providers returned by bootstrap) */}
                  {!mfa && isLogin && loginProviders.length > 0 ? (
                    <div className="mt-5">
                      <div className="flex items-center gap-3 text-[12px] md-text-variant">
                        <span
                          className="h-px flex-1"
                          style={{ backgroundColor: 'var(--md-outline-variant)' }}
                        />
                        <span>{copy.oauth.divider}</span>
                        <span
                          className="h-px flex-1"
                          style={{ backgroundColor: 'var(--md-outline-variant)' }}
                        />
                      </div>
                      <div className="mt-4 space-y-2.5">
                        {loginProviders.map((provider) => {
                          const busy = oauthLoading === provider.provider_key;
                          return (
                            <button
                              key={provider.provider_key}
                              type="button"
                              disabled={oauthLoading !== null || submitting}
                              aria-busy={busy}
                              onClick={() => void handleOAuth(provider.provider_key)}
                              className="md-btn-tonal md-ripple flex h-11 w-full items-center justify-center gap-2 rounded-[12px] px-3 text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
                            >
                              {busy ? (
                                <span
                                  className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                                  aria-hidden="true"
                                />
                              ) : (
                                <Icon name="log-in" className="h-4 w-4" />
                              )}
                              <span className="min-w-0 truncate">
                                {busy
                                  ? copy.oauth.redirecting
                                  : copy.oauth.signInWith(provider.display_name)}
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  ) : null}
                </>
              )}
            </div>

            {/* Bottom Footer */}
            <div className="mt-8 flex items-center justify-between gap-3 border-t pt-5 text-[12px] md-border-subtle">
              <span className="min-w-0 truncate md-text-variant">{copy.footerBrand}</span>
              <button
                id="auth-footer-home-btn"
                type="button"
                onClick={back}
                className="shrink-0 font-medium hover:underline md-text"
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
