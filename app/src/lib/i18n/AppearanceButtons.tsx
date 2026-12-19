import { Icon } from '../../components/ui/Icon';
import { messages, type Locale } from './index';

const buttonClass =
  'md-btn-text md-ripple flex h-10 w-10 shrink-0 items-center justify-center rounded-full';

export function LanguageButton({
  locale,
  onChange,
  className = buttonClass,
}: {
  locale: Locale;
  onChange: (locale: Locale) => void;
  className?: string;
}) {
  const next = locale === 'zh-CN' ? 'en-US' : 'zh-CN';
  const label = next === 'en-US' ? 'English' : '简体中文';
  return (
    <button
      type="button"
      className={className}
      aria-label={label}
      title={label}
      lang={next}
      data-set-locale={next}
      onClick={() => onChange(next)}
    >
      <Icon name="languages" className="h-[18px] w-[18px]" />
    </button>
  );
}

export function ThemeSwitch({
  id,
  locale,
  dark,
  onClick,
  className = buttonClass,
}: {
  id?: string;
  locale: Locale;
  dark: boolean;
  onClick: () => void;
  className?: string;
}) {
  const t = messages[locale].appearance;
  const label = dark ? t.toLight : t.toDark;
  return (
    <button
      type="button"
      id={id}
      className={className}
      aria-label={label}
      title={label}
      aria-pressed={dark}
      onClick={onClick}
    >
      <Icon name={dark ? 'sun' : 'moon'} className="h-4 w-4" />
    </button>
  );
}
