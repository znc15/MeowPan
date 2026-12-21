import { LoaderCircle } from 'lucide-react';
import { isNonChineseLocale, normalizeLocale } from '../../lib/appearance';

export default function Spinner({
  label,
  className = '',
  centered = false,
}: {
  label?: string;
  className?: string;
  centered?: boolean;
}) {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={
        label ??
        (isNonChineseLocale(normalizeLocale(document.documentElement.lang)) ? 'Loading' : '加载中')
      }
      className={`${centered ? 'mp-spinner mp-page-spinner' : 'mp-spinner grid min-h-[120px] place-items-center'} text-[var(--md-primary)] ${className}`.trim()}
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
