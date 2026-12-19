import Select from '../../components/ui/Select';
import Pagination, { usePagination } from '../../components/ui/Pagination';
import {
  createContext,
  useContext,
  useState,
  type ReactElement,
  type ReactNode,
  type InputHTMLAttributes,
} from 'react';
import { ApiError, formatApiErrorMessage } from '../../lib/api';
import { useApp } from '../../lib/store';
import { ErrorBar, Modal } from './ui';
import { value } from './data';

const Errors = createContext<Record<string, string>>({});

// Keep off-page controls in FormData, including edits to weights and group mappings.
export function PagedFields({ children }: { children: ReactElement[] }) {
  const size = 10;
  const { page, pages, total, setPage } = usePagination(children, size);
  const [count, setCount] = useState(total);
  if (count !== total) {
    setCount(total);
    if (total > count) setPage(pages);
  }
  return (
    <>
      {children.map((row, index) => {
        const owner = Math.floor(index / size) + 1;
        return (
          <div
            key={row.key}
            className={owner === page ? 'contents' : 'hidden'}
            onInvalidCapture={(event) => {
              const field = event.target;
              if (owner === page || !(field instanceof HTMLInputElement)) return;
              event.preventDefault();
              if (field === field.form?.querySelector('input:invalid')) {
                setPage(owner);
                requestAnimationFrame(() => field.reportValidity());
              }
            }}
          >
            {row}
          </div>
        );
      })}
      {pages > 1 && (
        <div className="wide w-full">
          <Pagination page={page} pages={pages} total={total} onChange={setPage} />
        </div>
      )}
    </>
  );
}

const units = {
  B: 1n,
  KB: 1000n,
  MB: 1000000n,
  GB: 1000000000n,
  TB: 1000000000000n,
  MiB: 1048576n,
  GiB: 1073741824n,
};
type Unit = keyof typeof units;

export function normalizeBytes(data: FormData) {
  const errors: Record<string, string> = {};
  for (const [field, unit] of data) {
    if (!field.startsWith('unit:')) continue;
    const name = field.slice(5);
    const raw = value(data, name);
    if (!raw) continue;
    if (!/^\d+(?:\.\d+)?$/.test(raw)) {
      errors[name] = '请输入非负数';
      continue;
    }
    const [whole, fraction = ''] = raw.split('.');
    const factor = 10n ** BigInt(fraction.length);
    const n = BigInt(whole + fraction) * units[unit as Unit];
    if (n % factor !== 0n || n / factor > 9223372036854775807n)
      errors[name] = '请填写有效的整数字节数';
    else data.set(name, String(n / factor));
  }
  return errors;
}
export function Editor({
  title,
  children,
  close,
  save,
  done,
  message = '已保存',
  submit = '保存',
  danger = false,
}: {
  title?: string;
  children: ReactNode;
  close?: () => void;
  save: (data: FormData) => Promise<unknown>;
  done: () => void;
  message?: string;
  submit?: string;
  danger?: boolean;
}) {
  const { toast } = useApp();
  const [busy, setBusy] = useState(false);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState('');
  const content = (
    <form
      onSubmit={async (e) => {
        e.preventDefault();
        if (busy) return;
        const form = e.currentTarget;
        const data = new FormData(form);
        setError('');
        setFields({});
        setBusy(true);
        try {
          const invalid = normalizeBytes(data);
          if (Object.keys(invalid).length) {
            setFields(invalid);
            const input = form.elements.namedItem(Object.keys(invalid)[0]);
            if (input instanceof HTMLElement) input.focus();
            return;
          }
          const result = await save(data);
          if (result === false) return;
          if (message) toast(message, 'success');
          close?.();
          done();
        } catch (e) {
          const issues = e instanceof ApiError ? (e.fieldErrors ?? {}) : {};
          setFields(issues);
          let focused = false;
          const other: string[] = [];
          for (const [name, msg] of Object.entries(issues)) {
            const input = form.elements.namedItem(name);
            if (input instanceof HTMLElement) {
              if (!focused) requestAnimationFrame(() => input.focus());
              focused = true;
            } else other.push(msg);
          }
          setError([...new Set([formatApiErrorMessage(e), ...other])].join(' / '));
        } finally {
          setBusy(false);
        }
      }}
    >
      <Errors.Provider value={fields}>
        <fieldset className="adm-form" disabled={busy}>
          {children}
        </fieldset>
      </Errors.Provider>
      <ErrorBar message={error} />
      <footer>
        {close && (
          <button type="button" className="adm-secondary" onClick={close} disabled={busy}>
            取消
          </button>
        )}
        <button type="submit" className={danger ? 'adm-danger' : 'adm-primary'} disabled={busy}>
          {busy ? '处理中…' : submit}
        </button>
      </footer>
    </form>
  );
  return title && close ? (
    <Modal title={title} close={close} busy={busy}>
      {content}
    </Modal>
  ) : (
    content
  );
}
type Props = { label: string; name: string; wide?: boolean };
export function Field({ label, name, wide, children }: { children: ReactNode } & Props) {
  const error = useContext(Errors)[name];
  return (
    <label className={'adm-field' + (wide ? ' wide' : '') + (error ? ' invalid' : '')}>
      <span>{label}</span>
      {children}
      {error && (
        <span className="adm-invalid" role="alert">
          {error}
        </span>
      )}
    </label>
  );
}
export function Input({
  label,
  name,
  wide,
  ...props
}: Props & InputHTMLAttributes<HTMLInputElement>) {
  return (
    <Field label={label} name={name} wide={wide}>
      <input name={name} aria-invalid={!!useContext(Errors)[name]} {...props} />
    </Field>
  );
}
export function Area({ label, name, initial }: { initial?: string } & Props) {
  return (
    <Field name={name} label={label} wide>
      <textarea rows={3} defaultValue={initial} name={name} />
    </Field>
  );
}
export function Check({
  label,
  name,
  initial,
  disabled,
}: { initial?: boolean; disabled?: boolean } & Props) {
  const error = useContext(Errors)[name];
  return (
    <label className="adm-check">
      <input
        name={name}
        defaultChecked={initial}
        disabled={disabled}
        type="checkbox"
        className="md-switch"
      />
      {label}
      {error && (
        <span role="alert" className="adm-invalid">
          {error}
        </span>
      )}
    </label>
  );
}
export function Choice({
  label,
  name,
  initial,
  items,
  optional,
}: { initial?: string; items: Record<string, string>; optional?: string } & Props) {
  return (
    <Field name={name} label={label}>
      <Select
        name={name}
        label={label}
        defaultValue={initial || (optional ? '' : undefined)}
        options={{ ...(optional ? { '': optional } : {}), ...items }}
        required={!optional}
      />
    </Field>
  );
}
export function Size({
  name,
  label,
  initial,
  placeholder,
  onUnitChange,
  required = true,
}: Props & {
  initial?: string;
  placeholder?: string;
  onUnitChange?: () => void;
  required?: boolean;
}) {
  const n = BigInt(initial || 0);
  const keys = Object.keys(units) as Unit[];
  const unit =
    initial === undefined
      ? 'GB'
      : n === 0n
        ? 'B'
        : keys
            .filter((key) => n % units[key] === 0n)
            .sort((a, b) => Number(units[b] - units[a]))[0];
  return (
    <Field name={name} label={label}>
      <span className="adm-size">
        <input
          name={name}
          inputMode="decimal"
          pattern="[0-9]+([.][0-9]+)?"
          title="请输入非负数"
          maxLength={32}
          placeholder={placeholder}
          required={required}
          defaultValue={initial === undefined ? '' : String(n / units[unit])}
        />
        <Select
          name={'unit:' + name}
          label={label + '单位'}
          defaultValue={unit}
          onChange={onUnitChange}
          options={Object.fromEntries(keys.map((k) => [k, k]))}
        />
      </span>
    </Field>
  );
}
