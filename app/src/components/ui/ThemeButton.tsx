import { useApp } from '../../lib/store';
import { Icon } from './Icon';

export default function ThemeButton({ id, className }: { id?: string; className: string }) {
  const { state, toggleTheme } = useApp();
  const dark = state.theme === 'dark';
  const label = dark ? '切换到浅色主题' : '切换到深色主题';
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
