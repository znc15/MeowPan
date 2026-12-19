import { useApp } from '../../lib/store';
import { ThemeSwitch } from '../../lib/i18n/AppearanceButtons';

export default function ThemeButton({ id, className }: { id?: string; className: string }) {
  const { state, toggleTheme } = useApp();
  return (
    <ThemeSwitch
      id={id}
      className={className}
      locale={state.locale}
      dark={state.theme === 'dark'}
      onClick={() => toggleTheme()}
    />
  );
}
