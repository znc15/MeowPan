import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ApiError, api, type CaptchaSubmission, type PublicCaptchaConfig } from '../lib/api';
import {
  CaptchaWidget,
  isCaptchaRequired,
  type CaptchaWidgetHandle,
} from '../components/ui/CaptchaWidget';
import { Icon } from '../components/ui/Icon';
import { authErrorText, localizedFieldErrors, type AuthCopy } from './AuthText';

type FieldErrors = Record<string, string>;

const labelClass = 'mb-1.5 block text-[12px] font-medium md-text-variant';
const inputClass =
  'md-container mp-hairline md-text h-12 w-full rounded-[12px] px-4 text-[15px] lg:h-11';
const errorTextStyle = { color: 'var(--rx-red-11)' };
const invalidInputStyle = { boxShadow: 'inset 0 0 0 1px var(--rx-red-8)' };
const eyeButtonClass =
  'md-text-variant absolute top-1/2 right-2 flex h-9 w-9 -translate-y-1/2 items-center justify-center rounded-[8px]';
const inlineButtonClass =
  'md-btn-text md-ripple flex h-10 w-full items-center justify-center rounded-[10px] px-3 text-[15px] font-medium disabled:cursor-not-allowed disabled:opacity-60';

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

function Spinner() {
  return (
    <span
      className="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
      aria-hidden="true"
    />
  );
}

function ErrorBanner({ message }: { message: string }) {
  return (
    <div
      role="alert"
      className="mp-status-error mb-5 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
    >
      <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
      <span className="min-w-0 break-words">{message}</span>
    </div>
  );
}

export function AuthResetRequest({
  copy,
  initialEmail,
  smtpEnabled = true,
  captcha,
  theme = 'light',
  locale,
  onBack,
}: {
  copy: AuthCopy;
  initialEmail: string;
  smtpEnabled?: boolean;
  captcha?: PublicCaptchaConfig;
  theme?: 'light' | 'dark';
  locale?: string;
  onBack: () => void;
}) {
  const en = copy.locale !== 'zh-CN';
  const activeLocale = locale ?? copy.locale;
  const captchaRequired = isCaptchaRequired(captcha, 'password_reset');
  const isV3 = captcha?.provider === 'recaptcha_v3';
  const [email, setEmail] = useState(initialEmail);
  const [sent, setSent] = useState(false);
  const [done, setDone] = useState(false);
  const [lastEmail, setLastEmail] = useState('');
  const [resent, setResent] = useState(false);
  const [cooldown, setCooldown] = useState(0);
  const [busy, setBusy] = useState(false);
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [captchaValue, setCaptchaValue] = useState<CaptchaSubmission | null>(null);
  const [captchaError, setCaptchaError] = useState<string | null>(null);
  const [resendCaptchaValue, setResendCaptchaValue] = useState<CaptchaSubmission | null>(null);
  const [showResendCaptcha, setShowResendCaptcha] = useState(false);
  const [resendCaptchaError, setResendCaptchaError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const [code, setCode] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showNewPassword, setShowNewPassword] = useState(false);
  const [showConfirmPassword, setShowConfirmPassword] = useState(false);
  const [codeFieldErrors, setCodeFieldErrors] = useState<FieldErrors>({});

  const emailRef = useRef<HTMLInputElement>(null);
  const codeRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const confirmRef = useRef<HTMLInputElement>(null);
  const captchaRef = useRef<CaptchaWidgetHandle>(null);
  const resendCaptchaRef = useRef<CaptchaWidgetHandle>(null);

  useEffect(() => {
    if (cooldown <= 0) return;
    const timer = window.setInterval(() => {
      setCooldown((prev) => (prev <= 1 ? 0 : prev - 1));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [cooldown]);

  if (!smtpEnabled) {
    return (
      <div className="auth-recovery">
        <div className="mb-5">
          <h2
            id="auth-heading"
            className="text-[24px] font-bold tracking-tight md-text lg:text-[26px]"
          >
            {copy.recovery.requestTitle}
          </h2>
          <p id="auth-subheading" className="mt-1 text-[12px] md-text-variant">
            {en ? 'Email recovery is not available yet.' : '当前站点尚未开启邮件找回服务'}
          </p>
        </div>
        <div
          role="status"
          className="mp-status-warn mb-5 flex items-start gap-2.5 rounded-[12px] px-4 py-3.5 text-[13px] leading-relaxed"
        >
          <Icon name="alert-triangle" className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0 space-y-1">
            <div className="font-semibold">
              {en ? 'SMTP mail is not configured' : '未配置 SMTP 邮件服务'}
            </div>
            <p className="text-[12px] opacity-90">
              {en
                ? 'Ask your site administrator to configure SMTP mail in Admin Settings, or reset your password directly from user management.'
                : '请联系站点管理员在后台管理设置中配置 SMTP 邮件服务，或由管理员在用户管理中直接重置密码。'}
            </p>
          </div>
        </div>
        <button
          id="auth-reset-back"
          type="button"
          autoFocus
          onClick={onBack}
          className="md-btn-filled md-ripple flex h-12 w-full items-center justify-center rounded-[12px] text-[15px] font-semibold lg:h-11"
        >
          {copy.recovery.backToLogin}
        </button>
      </div>
    );
  }

  const clearCodeError = (key: string) => {
    setCodeFieldErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const submitRequest = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const trimmed = email.trim();
    if (!trimmed) {
      setFieldError(copy.fieldErrors.emailRequired);
      setError(null);
      emailRef.current?.focus();
      return;
    }
    if (!isValidEmail(trimmed)) {
      setFieldError(copy.fieldErrors.emailInvalid);
      setError(null);
      emailRef.current?.focus();
      return;
    }
    if (captchaRequired && !isV3 && !captchaValue) {
      setCaptchaError(copy.fieldErrors.captchaRequired);
      setError(null);
      return;
    }
    setBusy(true);
    setError(null);
    setFieldError(null);
    setCaptchaError(null);
    try {
      let captchaSub: CaptchaSubmission | undefined;
      if (captchaRequired) {
        const resolved = isV3 ? await captchaRef.current?.execute() : captchaValue;
        if (!resolved) {
          setCaptchaError(copy.fieldErrors.captchaRequired);
          return;
        }
        captchaSub = resolved;
      }
      await api.auth.requestPasswordReset(trimmed, captchaSub);
      setEmail(trimmed);
      setLastEmail(trimmed);
      setResent(false);
      setCooldown(60);
      setCaptchaValue(null);
      setShowResendCaptcha(false);
      setResendCaptchaValue(null);
      setResendCaptchaError(null);
      setSent(true);
      requestAnimationFrame(() => codeRef.current?.focus());
    } catch (err) {
      if (captchaRequired) {
        captchaRef.current?.reset();
        setCaptchaValue(null);
      }
      const fields = localizedFieldErrors(err, copy);
      if (fields.captcha) setCaptchaError(fields.captcha);
      else if (fields.email) setFieldError(fields.email);
      else setError(authErrorText(err, copy));
    } finally {
      setBusy(false);
    }
  };

  const resendRequest = async () => {
    if (busy || cooldown > 0) return;
    const target = (lastEmail || email).trim();
    if (!target) return;
    if (captchaRequired && !isV3 && !resendCaptchaValue) {
      setShowResendCaptcha(true);
      setResendCaptchaError(copy.fieldErrors.captchaRequired);
      return;
    }
    setBusy(true);
    setError(null);
    setResendCaptchaError(null);
    setResent(false);
    try {
      let captchaSub: CaptchaSubmission | undefined;
      if (captchaRequired) {
        const resolved = isV3 ? await resendCaptchaRef.current?.execute() : resendCaptchaValue;
        if (!resolved) {
          setResendCaptchaError(copy.fieldErrors.captchaRequired);
          return;
        }
        captchaSub = resolved;
      }
      await api.auth.requestPasswordReset(target, captchaSub);
      setLastEmail(target);
      setResent(true);
      setCooldown(60);
      setShowResendCaptcha(false);
      setResendCaptchaValue(null);
    } catch (err) {
      if (captchaRequired) {
        resendCaptchaRef.current?.reset();
        setResendCaptchaValue(null);
      }
      const fields = localizedFieldErrors(err, copy);
      if (fields.captcha) {
        if (!isV3) setShowResendCaptcha(true);
        setResendCaptchaError(fields.captcha);
      } else {
        setError(authErrorText(err, copy));
      }
    } finally {
      setBusy(false);
    }
  };

  const submitInlineReset = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    setError(null);
    const errors: FieldErrors = {};
    if (code.trim().length !== 6) {
      errors.code = en ? 'Enter the 6-digit verification code.' : '请输入 6 位邮箱验证码';
    }
    if (!newPassword) {
      errors.password = copy.fieldErrors.newPasswordRequired;
    } else if (Array.from(newPassword).length < 8) {
      errors.password = copy.fieldErrors.passwordMin;
    }
    if (!confirmPassword) {
      errors.confirm = copy.fieldErrors.confirmRequired;
    } else if (confirmPassword !== newPassword) {
      errors.confirm = copy.fieldErrors.confirmMismatch;
    }
    setCodeFieldErrors(errors);
    if (Object.keys(errors).length > 0) {
      if (errors.code) codeRef.current?.focus();
      else if (errors.password) passwordRef.current?.focus();
      else confirmRef.current?.focus();
      return;
    }

    setBusy(true);
    try {
      await api.auth.confirmPasswordReset({
        email: (lastEmail || email).trim(),
        code: code.trim(),
        new_password: newPassword,
      });
      setCode('');
      setNewPassword('');
      setConfirmPassword('');
      setDone(true);
    } catch (err) {
      const fields = localizedFieldErrors(err, copy);
      if (fields.code || fields.verification_code || fields.password || fields.new_password) {
        setCodeFieldErrors({
          ...(fields.code || fields.verification_code
            ? { code: fields.code || fields.verification_code }
            : {}),
          ...(fields.password || fields.new_password
            ? { password: fields.password || fields.new_password }
            : {}),
        });
      } else {
        setError(authErrorText(err, copy));
      }
    } finally {
      setBusy(false);
    }
  };

  if (done) {
    return (
      <div className="auth-recovery">
        <div className="mb-5">
          <div className="mp-status-success mb-3 inline-flex h-11 w-11 items-center justify-center rounded-full">
            <Icon name="check-circle-2" className="h-5 w-5" />
          </div>
          <h2
            id="auth-heading"
            className="text-[24px] font-bold tracking-tight md-text lg:text-[26px]"
          >
            {copy.recovery.resetDoneTitle}
          </h2>
          <p id="auth-subheading" role="status" className="mt-1 text-[12px] md-text-variant">
            {copy.recovery.resetDoneSubtitle}
          </p>
        </div>
        <button
          id="auth-reset-done-login"
          type="button"
          autoFocus
          onClick={onBack}
          className="md-btn-filled md-ripple flex h-12 w-full items-center justify-center rounded-[12px] text-[15px] font-semibold lg:h-11"
        >
          {copy.recovery.backToLogin}
        </button>
      </div>
    );
  }

  if (sent) {
    return (
      <div className="auth-recovery">
        <div className="mb-5">
          <h2
            id="auth-heading"
            className="text-[24px] font-bold tracking-tight md-text lg:text-[26px]"
          >
            {copy.recovery.sentTitle}
          </h2>
          <p id="auth-subheading" className="mt-1 text-[12px] md-text-variant">
            {en
              ? 'Enter the 6-digit code from your email below, or open the reset link directly.'
              : '请查收邮件，直接打开重置链接或在下方输入 6 位验证码重设密码。'}
          </p>
        </div>

        <div
          role="status"
          className="mp-status-info mb-4 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
        >
          <Icon name="key-round" className="mt-0.5 h-4 w-4 shrink-0" />
          <span className="min-w-0 break-words">
            {copy.recovery.sentNotice(lastEmail || email)}
          </span>
        </div>

        {resent ? (
          <div
            role="status"
            className="mp-status-success mb-4 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
          >
            <Icon name="check-circle-2" className="mt-0.5 h-4 w-4 shrink-0" />
            <span className="min-w-0 break-words">{copy.recovery.resent}</span>
          </div>
        ) : null}

        {error ? <ErrorBanner message={error} /> : null}

        <form
          id="auth-reset-code-form"
          noValidate
          className="space-y-3.5"
          onSubmit={submitInlineReset}
        >
          <div>
            <label htmlFor="auth-reset-code" className={labelClass}>
              {en ? '6-digit verification code' : '6 位邮箱验证码'}
            </label>
            <div className="flex items-center gap-2">
              <input
                ref={codeRef}
                id="auth-reset-code"
                type="text"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                placeholder="000000"
                value={code}
                onChange={(event) => {
                  setCode(event.target.value.replace(/\D/g, '').slice(0, 6));
                  clearCodeError('code');
                  setError(null);
                }}
                aria-invalid={codeFieldErrors.code ? true : undefined}
                className="md-container mp-hairline md-text h-11 min-w-0 flex-1 rounded-[12px] px-4 font-mono text-[15px] tracking-[0.2em]"
                style={codeFieldErrors.code ? invalidInputStyle : undefined}
              />
              <button
                id="auth-reset-resend"
                type="button"
                disabled={busy || cooldown > 0}
                onClick={() => void resendRequest()}
                className="md-btn-tonal md-ripple h-11 shrink-0 rounded-[12px] px-3.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-60"
              >
                {cooldown > 0
                  ? `${cooldown}s`
                  : busy
                    ? copy.recovery.resending
                    : copy.recovery.resend}
              </button>
            </div>
            {codeFieldErrors.code ? (
              <p role="alert" className="mt-1.5 text-[12px] font-medium" style={errorTextStyle}>
                {codeFieldErrors.code}
              </p>
            ) : null}
            {captchaRequired && (isV3 || showResendCaptcha) ? (
              <div className="mt-3">
                <CaptchaWidget
                  ref={resendCaptchaRef}
                  id="auth-reset-resend-captcha"
                  config={captcha}
                  scene="password_reset"
                  theme={theme}
                  locale={activeLocale}
                  onChange={(val) => {
                    setResendCaptchaValue(val);
                    setResendCaptchaError(null);
                  }}
                  error={resendCaptchaError ?? undefined}
                />
              </div>
            ) : null}
          </div>

          <div>
            <label htmlFor="auth-reset-inline-password" className={labelClass}>
              {copy.recovery.newPassword}
            </label>
            <div className="relative">
              <input
                ref={passwordRef}
                id="auth-reset-inline-password"
                type={showNewPassword ? 'text' : 'password'}
                autoComplete="new-password"
                placeholder={copy.recovery.newPasswordPlaceholder}
                value={newPassword}
                onChange={(event) => {
                  setNewPassword(event.target.value);
                  clearCodeError('password');
                  setError(null);
                }}
                aria-invalid={codeFieldErrors.password ? true : undefined}
                className="md-container mp-hairline md-text h-11 w-full rounded-[12px] pr-11 pl-4 text-[15px]"
                style={codeFieldErrors.password ? invalidInputStyle : undefined}
              />
              <button
                type="button"
                onClick={() => setShowNewPassword((v) => !v)}
                className={eyeButtonClass}
                aria-label={
                  showNewPassword ? copy.recovery.hideNewPassword : copy.recovery.showNewPassword
                }
                aria-pressed={showNewPassword}
              >
                <Icon name={showNewPassword ? 'eye-off' : 'eye'} className="h-4 w-4" />
              </button>
            </div>
            {codeFieldErrors.password ? (
              <p role="alert" className="mt-1.5 text-[12px] font-medium" style={errorTextStyle}>
                {codeFieldErrors.password}
              </p>
            ) : null}
          </div>

          <div>
            <label htmlFor="auth-reset-inline-confirm" className={labelClass}>
              {copy.recovery.confirmPassword}
            </label>
            <div className="relative">
              <input
                ref={confirmRef}
                id="auth-reset-inline-confirm"
                type={showConfirmPassword ? 'text' : 'password'}
                autoComplete="new-password"
                placeholder={copy.recovery.confirmPlaceholder}
                value={confirmPassword}
                onChange={(event) => {
                  setConfirmPassword(event.target.value);
                  clearCodeError('confirm');
                  setError(null);
                }}
                aria-invalid={codeFieldErrors.confirm ? true : undefined}
                className="md-container mp-hairline md-text h-11 w-full rounded-[12px] pr-11 pl-4 text-[15px]"
                style={codeFieldErrors.confirm ? invalidInputStyle : undefined}
              />
              <button
                type="button"
                onClick={() => setShowConfirmPassword((v) => !v)}
                className={eyeButtonClass}
                aria-label={
                  showConfirmPassword
                    ? copy.recovery.hideConfirmPassword
                    : copy.recovery.showConfirmPassword
                }
                aria-pressed={showConfirmPassword}
              >
                <Icon name={showConfirmPassword ? 'eye-off' : 'eye'} className="h-4 w-4" />
              </button>
            </div>
            {codeFieldErrors.confirm ? (
              <p role="alert" className="mt-1.5 text-[12px] font-medium" style={errorTextStyle}>
                {codeFieldErrors.confirm}
              </p>
            ) : null}
          </div>

          <button
            id="auth-reset-confirm-submit"
            type="submit"
            disabled={busy}
            aria-busy={busy}
            className="md-btn-filled md-ripple mt-1 flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
          >
            {busy ? <Spinner /> : null}
            <span>{busy ? copy.recovery.resetSubmitting : copy.recovery.resetSubmit}</span>
          </button>
        </form>

        <div className="auth-recovery-actions mt-3">
          <button
            id="auth-reset-change-email"
            type="button"
            disabled={busy}
            onClick={() => {
              setEmail(lastEmail || email);
              setSent(false);
              setResent(false);
              setCode('');
              setNewPassword('');
              setConfirmPassword('');
              setCodeFieldErrors({});
              setError(null);
              setFieldError(null);
            }}
            className={inlineButtonClass}
          >
            {copy.recovery.changeEmail}
          </button>
          <button
            id="auth-reset-back"
            type="button"
            disabled={busy}
            onClick={onBack}
            className={inlineButtonClass}
          >
            {copy.recovery.backToLogin}
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="auth-recovery">
      <div className="mb-5">
        <h2
          id="auth-heading"
          className="text-[24px] font-bold tracking-tight md-text lg:text-[26px]"
        >
          {copy.recovery.requestTitle}
        </h2>
        <p id="auth-subheading" className="mt-1 text-[12px] md-text-variant">
          {copy.recovery.requestSubtitle}
        </p>
      </div>
      {error ? <ErrorBanner message={error} /> : null}
      <form id="auth-form" noValidate className="space-y-4" onSubmit={submitRequest}>
        <div>
          <label id="auth-reset-email-label" htmlFor="auth-reset-email" className={labelClass}>
            {copy.recovery.requestEmailLabel}
          </label>
          <input
            ref={emailRef}
            id="auth-reset-email"
            type="email"
            required
            autoFocus
            autoComplete="email"
            placeholder={copy.recovery.requestEmailPlaceholder}
            value={email}
            onChange={(event) => {
              setEmail(event.target.value);
              setFieldError(null);
              setError(null);
            }}
            aria-invalid={fieldError ? true : undefined}
            aria-describedby={fieldError ? 'auth-reset-email-error' : undefined}
            className={inputClass}
            style={fieldError ? invalidInputStyle : undefined}
          />
          {fieldError ? (
            <p
              id="auth-reset-email-error"
              role="alert"
              className="mt-1.5 text-[12px] font-medium"
              style={errorTextStyle}
            >
              {fieldError}
            </p>
          ) : null}
        </div>
        {captchaRequired ? (
          <CaptchaWidget
            ref={captchaRef}
            id="auth-reset-captcha"
            config={captcha}
            scene="password_reset"
            theme={theme}
            locale={activeLocale}
            onChange={(val) => {
              setCaptchaValue(val);
              setCaptchaError(null);
            }}
            error={captchaError ?? undefined}
          />
        ) : null}
        <button
          id="auth-reset-submit"
          type="submit"
          disabled={busy}
          aria-busy={busy}
          className="md-btn-filled md-ripple mt-2 flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
        >
          {busy ? <Spinner /> : null}
          <span>{busy ? copy.recovery.requestSubmitting : copy.recovery.requestSubmit}</span>
        </button>
        <button
          id="auth-reset-back"
          type="button"
          disabled={busy}
          onClick={onBack}
          className={inlineButtonClass}
        >
          {copy.recovery.backToLogin}
        </button>
      </form>
    </div>
  );
}

function isInvalidResetToken(err: unknown) {
  if (!(err instanceof ApiError)) return false;
  if (err.code === 'RATE_LIMITED' || err.status === 429) return false;
  const fields = err.fieldErrors ?? {};
  if (fields.password || fields.new_password) return false;
  if ('token' in fields || 'reset_token' in fields) return true;
  if (err.status >= 500) return false;
  if ([400, 401, 404, 410].includes(err.status)) return true;
  return /TOKEN|RESET|EXPIRED|INVALID/i.test(err.code);
}

export function AuthResetConfirm({
  copy,
  token,
  onExit,
  onRequestNew,
}: {
  copy: AuthCopy;
  token: string;
  onExit: () => void;
  onRequestNew: () => void;
}) {
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [showConfirm, setShowConfirm] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const [formError, setFormError] = useState<string | null>(null);
  const [invalid, setInvalid] = useState(false);
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);
  const passwordRef = useRef<HTMLInputElement>(null);
  const confirmRef = useRef<HTMLInputElement>(null);

  const clearFieldError = (key: string) => {
    setFieldErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const submitReset = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    setFormError(null);
    const errors: FieldErrors = {};
    if (!password) errors.password = copy.fieldErrors.newPasswordRequired;
    else if (Array.from(password).length < 8) errors.password = copy.fieldErrors.passwordMin;
    if (!confirm) errors.confirm = copy.fieldErrors.confirmRequired;
    else if (confirm !== password) errors.confirm = copy.fieldErrors.confirmMismatch;
    setFieldErrors(errors);
    if (Object.keys(errors).length > 0) {
      if (errors.password) passwordRef.current?.focus();
      else confirmRef.current?.focus();
      return;
    }
    setBusy(true);
    try {
      await api.auth.confirmPasswordReset({ token, new_password: password });
      setPassword('');
      setConfirm('');
      setDone(true);
    } catch (err) {
      const fields = localizedFieldErrors(err, copy);
      if (fields.password || fields.confirm) {
        setFieldErrors({
          ...(fields.password ? { password: fields.password } : {}),
          ...(fields.confirm ? { confirm: fields.confirm } : {}),
        });
        if (fields.password) passwordRef.current?.focus();
      } else if (isInvalidResetToken(err)) {
        setPassword('');
        setConfirm('');
        setFieldErrors({});
        setInvalid(true);
      } else {
        setFormError(authErrorText(err, copy));
      }
    } finally {
      setBusy(false);
    }
  };

  if (done) {
    return (
      <div className="auth-recovery">
        <div className="mb-5">
          <h2
            id="auth-heading"
            className="text-[24px] font-bold tracking-tight md-text lg:text-[26px]"
          >
            {copy.recovery.resetDoneTitle}
          </h2>
          <p id="auth-subheading" role="status" className="mt-1 text-[12px] md-text-variant">
            {copy.recovery.resetDoneSubtitle}
          </p>
        </div>
        <button
          id="auth-reset-done-login"
          type="button"
          autoFocus
          onClick={onExit}
          className="md-btn-filled md-ripple flex h-12 w-full items-center justify-center rounded-[12px] text-[15px] font-semibold lg:h-11"
        >
          {copy.recovery.backToLogin}
        </button>
      </div>
    );
  }

  if (invalid) {
    return (
      <div className="auth-recovery">
        <div className="mb-5">
          <h2
            id="auth-heading"
            className="text-[24px] font-bold tracking-tight md-text lg:text-[26px]"
          >
            {copy.recovery.invalidTitle}
          </h2>
        </div>
        <div
          role="alert"
          className="mp-status-error mb-5 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
        >
          <Icon name="alert-circle" className="mt-0.5 h-4 w-4 shrink-0" />
          <span className="min-w-0 break-words">{copy.recovery.invalidText}</span>
        </div>
        <div className="auth-recovery-actions">
          <button
            id="auth-reset-retry"
            type="button"
            autoFocus
            onClick={onRequestNew}
            className="md-btn-filled md-ripple flex h-12 w-full items-center justify-center rounded-[12px] text-[15px] font-semibold lg:h-11"
          >
            {copy.recovery.requestNew}
          </button>
          <button id="auth-reset-back" type="button" onClick={onExit} className={inlineButtonClass}>
            {copy.recovery.backToLogin}
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="auth-recovery">
      <div className="mb-5">
        <h2
          id="auth-heading"
          className="text-[24px] font-bold tracking-tight md-text lg:text-[26px]"
        >
          {copy.recovery.resetTitle}
        </h2>
        <p id="auth-subheading" className="mt-1 text-[12px] md-text-variant">
          {copy.recovery.resetSubtitle}
        </p>
      </div>
      {formError ? <ErrorBanner message={formError} /> : null}
      <form id="auth-form" noValidate className="space-y-4" onSubmit={submitReset}>
        <div>
          <label id="auth-reset-pwd-label" htmlFor="auth-reset-password" className={labelClass}>
            {copy.recovery.newPassword}
          </label>
          <div className="relative">
            <input
              ref={passwordRef}
              id="auth-reset-password"
              type={showPassword ? 'text' : 'password'}
              autoFocus
              autoComplete="new-password"
              placeholder={copy.recovery.newPasswordPlaceholder}
              value={password}
              onChange={(event) => {
                setPassword(event.target.value);
                clearFieldError('password');
                setFormError(null);
              }}
              aria-invalid={fieldErrors.password ? true : undefined}
              aria-describedby={fieldErrors.password ? 'auth-reset-pwd-error' : undefined}
              className="md-container mp-hairline md-text h-12 w-full rounded-[12px] pr-11 pl-4 text-[15px] lg:h-11"
              style={fieldErrors.password ? invalidInputStyle : undefined}
            />
            <button
              id="auth-reset-toggle-pwd"
              type="button"
              onClick={() => setShowPassword((value) => !value)}
              className={eyeButtonClass}
              aria-label={
                showPassword ? copy.recovery.hideNewPassword : copy.recovery.showNewPassword
              }
              aria-pressed={showPassword}
            >
              <Icon name={showPassword ? 'eye-off' : 'eye'} className="h-4 w-4" />
            </button>
          </div>
          {fieldErrors.password ? (
            <p
              id="auth-reset-pwd-error"
              role="alert"
              className="mt-1.5 text-[12px] font-medium"
              style={errorTextStyle}
            >
              {fieldErrors.password}
            </p>
          ) : null}
        </div>
        <div>
          <label id="auth-reset-confirm-label" htmlFor="auth-reset-confirm" className={labelClass}>
            {copy.recovery.confirmPassword}
          </label>
          <div className="relative">
            <input
              ref={confirmRef}
              id="auth-reset-confirm"
              type={showConfirm ? 'text' : 'password'}
              autoComplete="new-password"
              placeholder={copy.recovery.confirmPlaceholder}
              value={confirm}
              onChange={(event) => {
                setConfirm(event.target.value);
                clearFieldError('confirm');
                setFormError(null);
              }}
              aria-invalid={fieldErrors.confirm ? true : undefined}
              aria-describedby={fieldErrors.confirm ? 'auth-reset-confirm-error' : undefined}
              className="md-container mp-hairline md-text h-12 w-full rounded-[12px] pr-11 pl-4 text-[15px] lg:h-11"
              style={fieldErrors.confirm ? invalidInputStyle : undefined}
            />
            <button
              id="auth-reset-toggle-confirm"
              type="button"
              onClick={() => setShowConfirm((value) => !value)}
              className={eyeButtonClass}
              aria-label={
                showConfirm ? copy.recovery.hideConfirmPassword : copy.recovery.showConfirmPassword
              }
              aria-pressed={showConfirm}
            >
              <Icon name={showConfirm ? 'eye-off' : 'eye'} className="h-4 w-4" />
            </button>
          </div>
          {fieldErrors.confirm ? (
            <p
              id="auth-reset-confirm-error"
              role="alert"
              className="mt-1.5 text-[12px] font-medium"
              style={errorTextStyle}
            >
              {fieldErrors.confirm}
            </p>
          ) : null}
        </div>
        <button
          id="auth-reset-submit"
          type="submit"
          disabled={busy}
          aria-busy={busy}
          className="md-btn-filled md-ripple mt-2 flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
        >
          {busy ? <Spinner /> : null}
          <span>{busy ? copy.recovery.resetSubmitting : copy.recovery.resetSubmit}</span>
        </button>
        <button
          id="auth-reset-back"
          type="button"
          disabled={busy}
          onClick={onExit}
          className={inlineButtonClass}
        >
          {copy.recovery.backToLogin}
        </button>
      </form>
    </div>
  );
}
