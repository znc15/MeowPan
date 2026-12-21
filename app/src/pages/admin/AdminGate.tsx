import { ShieldX, ArrowLeft } from 'lucide-react';
import type { ReactNode } from 'react';
import { useApp } from '../../lib/store';
import { AppBootSkeleton } from '../../components/ui/BootSkeleton';
import { LanguageButton } from '../../lib/i18n/AppearanceButtons';
import ThemeButton from '../../components/ui/ThemeButton';
import { isNonChineseLocale } from '../../lib/appearance';
import '../../styles/admin-mdui3.css';

export function AdminSkeleton() {
  return <AppBootSkeleton mode="admin" />;
}
export function AdminGate({ children }: { children: ReactNode }) {
  const { state, goNav, set } = useApp();
  const en = isNonChineseLocale(state.locale);
  if (!state.authReady || !state.authenticated) return <AdminSkeleton />;
  if (state.user.role !== 'admin')
    return (
      <main className="adm adm-gate" data-tone="trash">
        <div className="absolute right-5 top-5 flex gap-2">
          <LanguageButton
            locale={state.locale}
            onChange={(locale) => set('locale', locale)}
            className="adm-icon"
          />
          <ThemeButton className="adm-icon" />
        </div>
        <div className="adm-center">
          <div className="adm-art">
            <ShieldX size={48} />
          </div>
          <strong className="adm-code">403</strong>
          <h1>{en ? 'Access denied' : '无权限访问'}</h1>
          <p>
            {en ? 'This account does not have administrator access.' : '当前账户没有管理员权限。'}
          </p>
          <button className="adm-primary" onClick={() => goNav('files')}>
            <ArrowLeft size={17} />
            {en ? 'Back to drive' : '返回网盘'}
          </button>
        </div>
      </main>
    );
  return children;
}
