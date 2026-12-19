import { useApp } from '../../lib/store';
import { messages } from '../../lib/i18n';
import { Icon } from './Icon';

export default function ThemeButton({ id, className }: { id?: string; className: string }) {
  const { state, toggleTheme } = useApp();
  const dark = state.theme === 'dark';
  const { toLight, toDark } = messages[state.locale].appearance;
  const label = dark ? toLight : toDark;
  return (
    <button
      id={id}
      type="button"
      className={className}
      title={label}
      aria-label={label}
      aria-pressed={dark}
      onClick={() => toggleTheme()}
    >
      <Icon name={dark ? 'sun' : 'moon'} className="h-4 w-4" />
    </button>
  );
}
