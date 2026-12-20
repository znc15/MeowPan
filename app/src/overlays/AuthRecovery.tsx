import { useRef, useState, type FormEvent } from 'react';
import { ApiError, requestRaw } from '../lib/api';
import { Icon } from '../components/ui/Icon';
import { authErrorText, localizedFieldErrors, type AuthCopy } from './AuthText';

type FieldErrors = Record<string, string>;

const labelClass = 'mb-1.5 block text-[12px] font-medium md-text-variant';
const inputClass = 'md-container md-text h-12 w-full rounded-[12px] px-4 text-[15px] lg:h-11';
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
  onBack,
}: {
  copy: AuthCopy;
  initialEmail: string;
  onBack: () => void;
}) {
  const [email, setEmail] = useState(initialEmail);
  const [sent, setSent] = useState(false);
  const [lastEmail, setLastEmail] = useState('');
  const [resent, setResent] = useState(false);
  const [busy, setBusy] = useState(false);
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const emailRef = useRef<HTMLInputElement>(null);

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
    setBusy(true);
    setError(null);
    setFieldError(null);
    try {
      await requestRaw<void>('/api/v1/auth/password-reset/request', {
        method: 'POST',
        body: { email: trimmed },
      });
      setEmail(trimmed);
      setLastEmail(trimmed);
      setResent(false);
      setSent(true);
    } catch (err) {
      const fields = localizedFieldErrors(err, copy);
      if (fields.email) setFieldError(fields.email);
      else setError(authErrorText(err, copy));
    } finally {
      setBusy(false);
    }
  };

  const resendRequest = async () => {
    if (busy) return;
    const target = (lastEmail || email).trim();
    if (!target) return;
    setBusy(true);
    setError(null);
    setResent(false);
    try {
      await requestRaw<void>('/api/v1/auth/password-reset/request', {
        method: 'POST',
        body: { email: target },
      });
      setLastEmail(target);
      setResent(true);
    } catch (err) {
      setError(authErrorText(err, copy));
    } finally {
      setBusy(false);
    }
  };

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
            {copy.recovery.sentSubtitle}
          </p>
        </div>
        <div
          role="status"
          className="mp-status-info mb-5 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
        >
          <Icon name="key-round" className="mt-0.5 h-4 w-4 shrink-0" />
          <span className="min-w-0 break-words">
            {copy.recovery.sentNotice(lastEmail || email)}
          </span>
        </div>
        {resent ? (
          <div
            role="status"
            className="mp-status-success mb-5 flex items-start gap-2 rounded-[12px] px-3.5 py-3 text-[12px] font-medium"
          >
            <Icon name="check-circle-2" className="mt-0.5 h-4 w-4 shrink-0" />
            <span className="min-w-0 break-words">{copy.recovery.resent}</span>
          </div>
        ) : null}
        {error ? <ErrorBanner message={error} /> : null}
        <div className="auth-recovery-actions">
          <button
            id="auth-reset-resend"
            type="button"
            autoFocus
            disabled={busy}
            aria-busy={busy}
            onClick={() => void resendRequest()}
            className="md-btn-tonal md-ripple flex h-12 w-full items-center justify-center gap-2 rounded-[12px] text-[15px] font-semibold disabled:cursor-not-allowed disabled:opacity-60 lg:h-11"
          >
            {busy ? <Spinner /> : <Icon name="refresh-cw" className="h-4 w-4" />}
            <span>{busy ? copy.recovery.resending : copy.recovery.resend}</span>
          </button>
          <button
            id="auth-reset-change-email"
            type="button"
            disabled={busy}
            onClick={() => {
              setEmail(lastEmail || email);
              setSent(false);
              setResent(false);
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
      await requestRaw<void>('/api/v1/auth/password-reset/confirm', {
        method: 'POST',
        body: { token, password },
      });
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
              className="md-container md-text h-12 w-full rounded-[12px] pr-11 pl-4 text-[15px] lg:h-11"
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
              className="md-container md-text h-12 w-full rounded-[12px] pr-11 pl-4 text-[15px] lg:h-11"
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
