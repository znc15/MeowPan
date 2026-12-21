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
import { ApiError } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import { resourceError } from '../../lib/resources';
import { useApp } from '../../lib/store';
import { ErrorBar, Modal } from './ui';
import { isEnglish } from './adminTheme';
import { value } from './data';

const fieldMessages: Record<string, string> = {
  邮箱已被使用: 'This email address is already in use.',
  请输入有效的邮箱地址: 'Enter a valid email address.',
  '名称长度应为 1 至 120 个字符': 'Use 1 to 120 characters.',
  '密码至少需要 8 个字符': 'Use at least 8 characters.',
  '新密码至少需要 8 个字符': 'Use at least 8 characters.',
  个人简介过长: 'Shorten the bio.',
  请保留当前管理员账户及其管理权限: 'Keep this account active and retain administrator access.',
  用户组不存在: 'Choose an existing group.',
  '保留天数应为 0 至 36500': 'Enter a value from 0 to 36500 days.',
  '权重范围为 0 至 10000': 'Enter a weight between 0 and 10000.',
  请选择已启用的存储策略: 'Select an enabled storage policy.',
  默认策略须在可用范围内: 'Select a default from the available policies.',
  请在所选区域内设置至少一个正权重: 'Assign a positive weight to a policy in the selected region.',
  限速值超出范围: 'The speed limit is out of range.',
  文件名称无效: 'Enter a valid file name.',
  目标目录位于当前目录内: 'Choose a destination outside this folder.',
  请选择同一用户的有效目录: 'Choose a folder belonging to the same user.',
  '请检查名称、容量、价格和有效期': 'Check the name, capacity, price and duration.',
  '请检查生成数量、使用次数及天数': 'Check the number of codes, usage limit and duration.',
  套餐请选择普通用户组: 'Choose a non-administrator group for this plan.',
  '请填写 1 至 1000 字处理理由': 'Enter a reason between 1 and 1,000 characters.',
  '请填写 1 至 1000 字处理意见': 'Enter a decision between 1 and 1,000 characters.',
  请输入正整数: 'Enter a positive integer.',
  不能为空: 'Fill in this field.',
};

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

export function normalizeBytes(data: FormData, locale: Locale = 'zh-CN') {
  const errors: Record<string, string> = {};
  for (const [field, unit] of data) {
    if (!field.startsWith('unit:')) continue;
    const name = field.slice(5);
    const raw = value(data, name);
    if (!raw) continue;
    if (!/^\d+(?:\.\d+)?$/.test(raw)) {
      errors[name] = isEnglish(locale) ? 'Enter a non-negative number.' : '请输入非负数';
      continue;
    }
    const [whole, fraction = ''] = raw.split('.');
    const factor = 10n ** BigInt(fraction.length);
    const n = BigInt(whole + fraction) * units[unit as Unit];
    if (n % factor !== 0n || n / factor > 9223372036854775807n)
      errors[name] = isEnglish(locale)
        ? 'Enter a whole number of bytes within the supported range.'
        : '请填写有效的整数字节数';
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
  message,
  submit,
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
  const {
    toast,
    state: { locale },
  } = useApp();
  const en = isEnglish(locale);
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
          const invalid = normalizeBytes(data, locale);
          if (Object.keys(invalid).length) {
            setFields(invalid);
            const input = form.elements.namedItem(Object.keys(invalid)[0]);
            if (input instanceof HTMLElement) input.focus();
            return;
          }
          const result = await save(data);
          if (result === false) return;
          if (message !== '') toast(message ?? (en ? 'Saved' : '已保存'), 'success');
          close?.();
          done();
        } catch (e) {
          const issues = e instanceof ApiError ? (e.fieldErrors ?? {}) : {};
          const inline: Record<string, string> = {};
          const other = new Set<string>();
          let first: HTMLElement | null = null;
          for (const [name, message] of Object.entries(issues)) {
            const text = en
              ? (fieldMessages[message] ??
                (/\p{Script=Han}/u.test(message) ? 'Check the value you entered.' : message))
              : message;
            const input = form.elements.namedItem(name);
            if (!(input instanceof HTMLElement) || !input.closest('.adm-field,.adm-check')) {
              other.add(text);
              continue;
            }
            inline[name] = text;
            first ??=
              input instanceof HTMLInputElement && input.type === 'hidden'
                ? (input.closest('label')?.querySelector('button') ?? null)
                : input;
          }
          setFields(inline);
          if (first) requestAnimationFrame(() => first?.focus());
          if (!Object.keys(issues).length) other.add(resourceError(locale, e));
          setError([...other].join(' / '));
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
            {en ? 'Cancel' : '取消'}
          </button>
        )}
        <button type="submit" className={danger ? 'adm-danger' : 'adm-primary'} disabled={busy}>
          {busy ? (en ? 'Working…' : '处理中…') : (submit ?? (en ? 'Save' : '保存'))}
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
  wide,
}: { initial?: boolean; disabled?: boolean } & Props) {
  const error = useContext(Errors)[name];
  return (
    <label className={'adm-check' + (wide ? ' wide' : '')}>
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
  const en = isEnglish(useApp().state.locale);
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
          title={en ? 'Enter a non-negative number' : '请输入非负数'}
          maxLength={32}
          placeholder={placeholder}
          required={required}
          defaultValue={initial === undefined ? '' : String(n / units[unit])}
        />
        <Select
          name={'unit:' + name}
          label={label + (en ? ' unit' : '单位')}
          defaultValue={unit}
          onChange={onUnitChange}
          options={Object.fromEntries(keys.map((k) => [k, k]))}
        />
      </span>
    </Field>
  );
}
