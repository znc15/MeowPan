import { ChevronLeft, ChevronRight } from 'lucide-react';
import { Fragment, useState } from 'react';
import { useApp } from '../../lib/store';
import './pagination.css';
import { isNonChineseLocale } from '../../lib/appearance';

export function usePagination<T>(items: readonly T[], pageSize = 10, resetKey?: string) {
  const total = items.length;
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const [current, setCurrent] = useState({ page: 1, resetKey });
  const page = resetKey === current.resetKey ? Math.min(current.page, pages) : 1;
  if (page !== current.page || resetKey !== current.resetKey) setCurrent({ page, resetKey });

  const start = (page - 1) * pageSize;
  return {
    items: items.slice(start, start + pageSize),
    page,
    pages,
    total,
    setPage: (next: number) => setCurrent({ page: Math.max(1, next), resetKey }),
  };
}

interface Props {
  page: number;
  pages: number;
  total?: number;
  onChange: (page: number) => void;
  disabled?: boolean;
}

export default function Pagination({ page, pages, total, onChange, disabled }: Props) {
  const {
    state: { locale },
  } = useApp();
  if (pages <= 1) return null;
  const en = isNonChineseLocale(locale);
  const prev = en ? 'Previous page' : '上一页';
  const next = en ? 'Next page' : '下一页';
  const start = Math.max(1, Math.min(page - 2, pages - 4));
  const numbers = Array.from({ length: Math.min(5, pages) }, (_, i) => start + i);
  return (
    <nav aria-label={en ? 'Pagination' : '分页'} className="mp-pagination">
      {total !== undefined && (
        <span className="mp-page-count">{en ? `${total} items` : `共 ${total} 项`}</span>
      )}
      <div className="mp-page-buttons">
        <button
          type="button"
          aria-label={prev}
          title={prev}
          disabled={disabled || page === 1}
          onClick={() => onChange(page - 1)}
        >
          <ChevronLeft size={17} />
        </button>
        {numbers.map((n, i) => {
          const jump = i === 0 && n > 1 ? 1 : i === 4 && n < pages ? pages : n;
          const label = en ? `Page ${jump}` : `第 ${jump} 页`;
          return (
            <Fragment key={jump}>
              {jump > n && (
                <span className="mp-page-gap" aria-hidden="true">
                  …
                </span>
              )}
              <button
                type="button"
                data-distant={jump !== n || undefined}
                aria-label={label}
                title={label}
                aria-current={page === jump ? 'page' : undefined}
                disabled={disabled}
                onClick={() => {
                  if (jump !== page) onChange(jump);
                }}
              >
                {jump}
              </button>
              {jump < n && (
                <span className="mp-page-gap" aria-hidden="true">
                  …
                </span>
              )}
            </Fragment>
          );
        })}
        <button
          type="button"
          aria-label={next}
          title={next}
          disabled={disabled || page === pages}
          onClick={() => onChange(page + 1)}
        >
          <ChevronRight size={17} />
        </button>
      </div>
    </nav>
  );
}
