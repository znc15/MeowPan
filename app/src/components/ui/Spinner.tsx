import { LoaderCircle } from 'lucide-react';

export default function Spinner({ label, className = '' }: { label?: string; className?: string }) {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={label ?? (document.documentElement.lang === 'en-US' ? 'Loading' : '加载中')}
      className={`mp-spinner grid min-h-[120px] place-items-center text-[var(--md-primary)] ${className}`}
    >
      <LoaderCircle
        aria-hidden="true"
        className="motion-safe:animate-spin"
        size={30}
        strokeWidth={2.3}
      />
    </div>
  );
}
