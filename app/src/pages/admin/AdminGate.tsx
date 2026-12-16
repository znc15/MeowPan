import { ShieldX, ArrowLeft } from 'lucide-react';
import type { ReactNode } from 'react';
import { useApp } from '../../lib/store';
import ThemeButton from '../../components/ui/ThemeButton';

export function AdminSkeleton() {
  return (
    <main className="adm adm-gate" aria-busy="true" aria-label="正在加载">
      <div className="adm-skeleton">
        <i />
        <i />
        <i />
      </div>
    </main>
  );
}
export function AdminGate({ children }: { children: ReactNode }) {
  const { state, goNav } = useApp();
  if (!state.authReady || !state.authenticated) return <AdminSkeleton />;
  if (state.user.role !== 'admin')
    return (
      <main className="adm adm-gate" data-tone="trash">
        <ThemeButton className="adm-icon absolute right-5 top-5" />
        <div className="adm-center">
          <div className="adm-art">
            <ShieldX size={48} />
          </div>
          <strong className="adm-code">403</strong>
          <h1>无权限访问</h1>
          <p>当前账户没有管理员权限。</p>
          <button className="adm-primary" onClick={() => goNav('files')}>
            <ArrowLeft size={17} />
            返回网盘
          </button>
        </div>
      </main>
    );
  return children;
}
