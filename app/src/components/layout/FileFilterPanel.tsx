import { useRef, useState, type FormEvent, type ReactNode } from 'react';
import { messages } from '../../lib/i18n';
import { useApp } from '../../lib/store';
import { Icon } from '../ui/Icon';

const types = ['all', 'folder', 'image', 'video', 'doc', 'pdf', 'archive', 'code'] as const;
const documentTypes = ['all', 'doc', 'pdf', 'code'] as const;
const sizes = ['all', 'small', 'medium', 'large'] as const;

type Props = {
  children: ReactNode;
  active: boolean;
  onReset: () => void;
  onClose: () => void;
};

export default function FileFilterPanel({ children, active, onReset, onClose }: Props) {
  const { state, set, patch } = useApp();
  const { topbar: bar, tabs } = messages[state.locale];
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState<{ field: string; message: string }>();
  const from = useRef<HTMLInputElement>(null);
  const to = useRef<HTMLInputElement>(null);
  const extension = useRef<HTMLInputElement>(null);
  const folders = state.advType === 'folder';

  function datesChanged() {
    const start = from.current!;
    const end = to.current!;
    return (
      !start.validity.valid ||
      !end.validity.valid ||
      start.value !== state.advFrom ||
      end.value !== state.advTo
    );
  }

  function updateDraft() {
    setDirty(datesChanged() || extension.current!.value !== state.advExtension);
  }

  function apply(event: FormEvent) {
    event.preventDefault();
    const start = from.current!;
    const end = to.current!;
    const input = extension.current!;
    function invalid(field: HTMLInputElement, message: string) {
      setError({ field: field.id, message });
      field.focus();
    }
    if (!start.validity.valid) return invalid(start, bar.invalidDate);
    if (!end.validity.valid) return invalid(end, bar.invalidDate);
    if (start.value && end.value && start.value > end.value) return invalid(end, bar.dateOrder);
    const raw = input.value.trim();
    const suffix = raw.replace(/^\./, '').normalize().toLowerCase();
    if (
      raw &&
      (Array.from(suffix).length > 32 || !/^[\p{L}\p{N}_+-]+(?:\.[\p{L}\p{N}_+-]+)*$/u.test(suffix))
    )
      return invalid(input, bar.invalidExtension);
    patch({ advFrom: start.value, advTo: end.value, advExtension: suffix });
    onClose();
  }

  return (
    <>
      <div className="md-container-low sticky top-0 z-10 flex items-center gap-2 py-2">
        <span className="mr-auto text-[13px] font-semibold md-text">{bar.filters}</span>
        <button
          id="reset-adv-filter-btn"
          type="button"
          className="h-9 text-[12px] font-semibold text-[var(--md-primary)] enabled:hover:underline disabled:opacity-50"
          disabled={!active && !dirty}
          onClick={() => {
            onReset();
            onClose();
          }}
        >
          {bar.reset}
        </button>
        <button
          type="button"
          aria-label={bar.closeFilters}
          className="md-btn-text md-ctrl-sm grid h-9 w-9 place-items-center"
          onClick={onClose}
        >
          <Icon name="x" className="h-4 w-4" />
        </button>
      </div>
      {children && (
        <>
          <div hidden={dirty}>{children}</div>
          {dirty && (
            <p
              role="status"
              className="mp-hairline-b mb-3 flex min-h-11 items-center pb-2 text-[12px] md-text-variant"
            >
              {bar.applyBeforeSave}
            </p>
          )}
        </>
      )}
      {(state.nav === 'files' || state.nav === 'docs') && (
        <div className="mb-3">
          <div className="mb-1.5 text-[12px] font-medium md-text-variant">{bar.fileType}</div>
          <div
            className="grid grid-cols-4 gap-1.5"
            id="adv-type-group"
            role="group"
            aria-label={bar.fileType}
          >
            {(state.nav === 'docs' ? documentTypes : types).map((type) => (
              <button
                key={type}
                type="button"
                data-adv-type={type}
                aria-pressed={state.advType === type}
                className={`md-chip${state.advType === type ? ' active' : ''}`}
                onClick={() => {
                  if (type === 'folder' && !folders) {
                    patch({ advType: type, advExtension: '', advSize: 'all' });
                    setDirty(datesChanged());
                    setError(undefined);
                  } else if (state.nav === 'docs' && type !== 'all') {
                    patch({ advType: state.advType === type ? 'all' : type, docFilter: 'all' });
                  } else set('advType', state.advType === type ? 'all' : type);
                }}
              >
                {bar.types[type]}
              </button>
            ))}
          </div>
        </div>
      )}
      <form
        id="adv-fields"
        className="mp-hairline-b mb-3 grid gap-2.5 pb-3"
        noValidate
        onSubmit={apply}
        onBlur={updateDraft}
        onInput={() => {
          updateDraft();
          setError(undefined);
        }}
      >
        <div className="grid grid-cols-2 gap-2">
          <label className="mp-field">
            {bar.from}
            <input
              id="adv-from"
              ref={from}
              type="date"
              min="0001-01-01"
              max="9999-12-30"
              defaultValue={state.advFrom}
              aria-invalid={error?.field === 'adv-from'}
              aria-errormessage="adv-error"
            />
          </label>
          <label className="mp-field">
            {bar.to}
            <input
              id="adv-to"
              ref={to}
              type="date"
              min="0001-01-01"
              max="9999-12-30"
              defaultValue={state.advTo}
              aria-invalid={error?.field === 'adv-to'}
              aria-errormessage="adv-error"
            />
          </label>
        </div>
        <div className="flex items-end gap-2">
          <label className="mp-field flex-1">
            {bar.extension}
            <input
              key={String(folders)}
              id="adv-extension"
              ref={extension}
              type="text"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              disabled={folders}
              placeholder={folders ? '' : bar.extensionExample}
              defaultValue={state.advExtension}
              aria-invalid={error?.field === 'adv-extension'}
              aria-errormessage="adv-error"
            />
          </label>
          <button
            id="apply-adv-filter-btn"
            type="submit"
            className="md-btn-filled h-10 px-5 text-[13px] font-semibold disabled:opacity-50"
            disabled={!dirty}
          >
            {bar.apply}
          </button>
        </div>
        {error && (
          <p role="alert" id="adv-error" className="text-[12px] text-[var(--rx-red-11)]">
            {error.message}
          </p>
        )}
      </form>
      {!folders && (
        <div className="mb-3">
          <div className="mb-1.5 text-[12px] font-medium md-text-variant">{bar.fileSize}</div>
          <div
            className="grid grid-cols-2 gap-1.5"
            id="adv-size-group"
            role="group"
            aria-label={bar.fileSize}
          >
            {sizes.map((size) => (
              <button
                key={size}
                type="button"
                data-adv-size={size}
                aria-pressed={state.advSize === size}
                className={`md-chip${state.advSize === size ? ' active' : ''}`}
                onClick={() => set('advSize', state.advSize === size ? 'all' : size)}
              >
                {bar.sizes[size]}
              </button>
            ))}
          </div>
        </div>
      )}
      <div className="mb-1.5 text-[12px] font-medium md-text-variant">{tabs.policies}</div>
      <div
        className="grid grid-cols-2 gap-1.5"
        id="adv-policy-group"
        role="group"
        aria-label={tabs.policies}
      >
        <button
          type="button"
          data-adv-policy="all"
          aria-pressed={state.advPolicy === 'all'}
          className={`md-chip${state.advPolicy === 'all' ? ' active' : ''}`}
          onClick={() => set('advPolicy', 'all')}
        >
          {bar.allNodes}
        </button>
        {state.policies.map((p) => (
          <button
            key={p.id || p.value}
            type="button"
            data-adv-policy={p.value}
            aria-pressed={state.advPolicy === p.value}
            title={p.label || p.value}
            className={`md-chip truncate${state.advPolicy === p.value ? ' active' : ''}`}
            onClick={() => set('advPolicy', state.advPolicy === p.value ? 'all' : p.value)}
          >
            {p.label || p.value}
          </button>
        ))}
      </div>
    </>
  );
}
