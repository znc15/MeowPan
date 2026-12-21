import type { CSSProperties, ReactNode } from 'react';
import { isNonChineseLocale, normalizeLocale } from '../../lib/appearance';
import '../../styles/skeleton.css';

function defaultLabel(label?: string): string {
  if (label) return label;
  const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
  return en ? 'Loading' : '加载中';
}

export function SkeletonLine({
  width = '100%',
  height = 11,
  muted = false,
  className = '',
  style,
}: {
  width?: number | string;
  height?: number;
  muted?: boolean;
  className?: string;
  style?: CSSProperties;
}) {
  return (
    <span
      aria-hidden="true"
      className={`mp-skel mp-skel-line${muted ? ' mp-skel-muted' : ''}${className ? ' ' + className : ''}`}
      style={{ width, height, ...style }}
    />
  );
}

export function SkeletonCircle({
  size = 20,
  muted = false,
  className = '',
  style,
}: {
  size?: number;
  muted?: boolean;
  className?: string;
  style?: CSSProperties;
}) {
  return (
    <span
      aria-hidden="true"
      className={`mp-skel mp-skel-circle${muted ? ' mp-skel-muted' : ''}${className ? ' ' + className : ''}`}
      style={{ width: size, height: size, ...style }}
    />
  );
}

export function SkeletonBox({
  width = '100%',
  height = 38,
  radius,
  muted = false,
  className = '',
  style,
}: {
  width?: number | string;
  height?: number | string;
  radius?: number | string;
  muted?: boolean;
  className?: string;
  style?: CSSProperties;
}) {
  return (
    <span
      aria-hidden="true"
      className={`mp-skel mp-skel-box${muted ? ' mp-skel-muted' : ''}${className ? ' ' + className : ''}`}
      style={{ width, height, ...(radius !== undefined ? { borderRadius: radius } : {}), ...style }}
    />
  );
}

export type TableSkeletonColumn = {
  label?: ReactNode;
  kind: 'check' | 'avatar-text' | 'text' | 'short' | 'badge' | 'progress' | 'actions' | 'dual';
  align?: 'left' | 'right';
  width?: string;
};

const TEXT_WIDTHS = ['76%', '62%', '84%', '68%', '72%', '58%', '80%', '66%', '74%', '60%'];
const SUB_WIDTHS = ['48%', '38%', '54%', '42%', '46%', '36%', '52%', '44%', '40%', '50%'];
const SHORT_WIDTHS = [48, 56, 42, 60, 46, 54, 44, 58, 50, 40];

function renderCell(col: TableSkeletonColumn, rowIndex: number) {
  const mainW = TEXT_WIDTHS[rowIndex % TEXT_WIDTHS.length];
  const subW = SUB_WIDTHS[rowIndex % SUB_WIDTHS.length];
  const shortW = SHORT_WIDTHS[rowIndex % SHORT_WIDTHS.length];

  switch (col.kind) {
    case 'check':
      return <SkeletonCircle size={18} />;
    case 'avatar-text':
      return (
        <div className="mp-skel-cell-row">
          <SkeletonCircle size={22} />
          <SkeletonLine width={mainW} height={11} />
        </div>
      );
    case 'dual':
      return (
        <div className="mp-skel-cell-stack">
          <SkeletonLine width={mainW} height={11} />
          <SkeletonLine width={subW} height={9} muted />
        </div>
      );
    case 'short':
      return (
        <div className={col.align === 'right' ? 'mp-skel-cell-end' : undefined}>
          <SkeletonLine width={shortW} height={11} />
        </div>
      );
    case 'badge':
      return <SkeletonLine width={58} height={22} />;
    case 'progress':
      return (
        <div className="mp-skel-cell-stack">
          <SkeletonLine width={64} height={10} />
          <SkeletonLine width="100%" height={6} />
        </div>
      );
    case 'actions':
      return (
        <div className="mp-skel-cell-end">
          <SkeletonCircle size={22} />
        </div>
      );
    case 'text':
    default:
      return (
        <div className={col.align === 'right' ? 'mp-skel-cell-end' : undefined}>
          <SkeletonLine width={mainW} height={11} />
        </div>
      );
  }
}

export function TableSkeleton({
  columns,
  rows = 8,
  variant = 'admin',
  bordered = true,
  toolbar = false,
  label,
  className = '',
}: {
  columns?: TableSkeletonColumn[];
  rows?: number;
  variant?: 'admin' | 'workspace';
  bordered?: boolean;
  toolbar?: boolean;
  label?: string;
  className?: string;
}) {
  const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
  const resolvedColumns: TableSkeletonColumn[] = columns ?? [
    { kind: 'check', width: '44px' },
    { label: en ? 'Name' : '名称', kind: 'avatar-text' },
    { label: en ? 'Details' : '详情', kind: 'short', width: '110px' },
    { label: en ? 'Status' : '状态', kind: 'badge', width: '100px' },
    { label: en ? 'Updated' : '时间', kind: 'text', width: '160px' },
    { label: '', kind: 'actions', width: '72px', align: 'right' },
  ];
  const hasHeader = resolvedColumns.some((c) => c.label !== undefined || c.kind === 'check');
  const statusLabel = defaultLabel(label);

  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="table"
      className={`mp-skel-root${className ? ' ' + className : ''}`}
    >
      <span className="sr-only">{statusLabel}</span>
      <div
        className={`mp-skel-table-wrap${bordered ? ' mp-skel-bordered' : ''}${
          variant === 'workspace' ? ' mp-skel-workspace' : ''
        }`}
      >
        {toolbar && (
          <div className="mp-skel-toolbar" aria-hidden="true">
            <SkeletonBox width={220} height={36} />
            <SkeletonBox width={116} height={36} />
            <SkeletonBox width={116} height={36} />
            <span className="ml-auto">
              <SkeletonCircle size={36} />
            </span>
          </div>
        )}
        <table className="mp-skel-table" aria-hidden="true">
          {hasHeader && (
            <thead>
              <tr>
                {resolvedColumns.map((col, idx) => (
                  <th
                    key={idx}
                    style={{
                      ...(col.width ? { width: col.width } : {}),
                      ...(col.align === 'right' ? { textAlign: 'right' } : {}),
                    }}
                  >
                    {col.kind === 'check' && col.label === undefined ? (
                      <span className="mp-skel-check-head" />
                    ) : (
                      (col.label ?? '')
                    )}
                  </th>
                ))}
              </tr>
            </thead>
          )}
          <tbody>
            {Array.from({ length: rows }, (_, rowIndex) => (
              <tr key={rowIndex}>
                {resolvedColumns.map((col, colIndex) => (
                  <td
                    key={colIndex}
                    style={col.align === 'right' ? { textAlign: 'right' } : undefined}
                  >
                    {renderCell(col, rowIndex)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

export function CardGridSkeleton({
  variant = 'files',
  count,
  label,
  className = '',
}: {
  variant?: 'files' | 'images' | 'media' | 'docs' | 'storages' | 'kpi' | 'billing' | 'cards';
  count?: number;
  label?: string;
  className?: string;
}) {
  const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
  const statusLabel = defaultLabel(label);

  if (variant === 'storages') {
    const rows = count ?? 5;
    return (
      <div
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="storages"
        className={`mp-skel-root${className ? ' ' + className : ''}`}
      >
        <span className="sr-only">{statusLabel}</span>
        <div className="mp-skel-panel" aria-hidden="true">
          <div className="mp-skel-toolbar">
            <SkeletonBox width={240} height={36} />
            <SkeletonBox width={132} height={36} />
            <SkeletonBox width={112} height={36} />
            <SkeletonBox width={132} height={36} />
            <span className="ml-auto">
              <SkeletonCircle size={36} />
            </span>
          </div>
          <div className="mp-skel-storage-head">
            <span>{en ? 'Storage policy' : '存储策略'}</span>
            <span>{en ? 'Capacity' : '容量'}</span>
            <span>{en ? 'Latest check' : '最近检测'}</span>
            <span style={{ textAlign: 'right' }}>{en ? 'Actions' : '操作'}</span>
          </div>
          {Array.from({ length: rows }, (_, i) => (
            <div key={i} className="mp-skel-storage-row">
              <div className="mp-skel-cell-row">
                <SkeletonCircle size={26} />
                <div className="mp-skel-cell-stack flex-1">
                  <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={12} />
                  <SkeletonLine width={SUB_WIDTHS[i % SUB_WIDTHS.length]} height={10} muted />
                </div>
              </div>
              <div className="mp-skel-cell-stack">
                <SkeletonLine width="64%" height={10} />
                <SkeletonLine width="100%" height={6} />
                <SkeletonLine width="46%" height={9} muted />
              </div>
              <div className="mp-skel-cell-stack">
                <SkeletonLine width={74} height={11} />
                <SkeletonLine width={96} height={9} muted />
              </div>
              <div className="mp-skel-cell-end">
                <SkeletonBox width={68} height={32} radius={8} />
                <SkeletonBox width={58} height={32} radius={8} />
                <SkeletonCircle size={30} />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (variant === 'kpi') {
    const cards = count ?? 4;
    return (
      <div
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="kpi"
        className={`mp-skel-kpi-grid${className ? ' ' + className : ''}`}
      >
        <span className="sr-only">{statusLabel}</span>
        {Array.from({ length: cards }, (_, i) => (
          <div key={i} className="mp-skel-kpi-card" aria-hidden="true">
            <div className="mp-skel-cell-row">
              <SkeletonBox width={32} height={32} radius={10} />
              <SkeletonLine width="48%" height={12} />
            </div>
            <SkeletonLine width="38%" height={24} />
            <SkeletonLine width="66%" height={10} muted />
          </div>
        ))}
      </div>
    );
  }

  if (variant === 'billing') {
    return (
      <div
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="billing"
        className={`mp-stack${className ? ' ' + className : ''}`}
      >
        <span className="sr-only">{statusLabel}</span>
        <div className="mp-grid" aria-hidden="true">
          {Array.from({ length: 3 }, (_, i) => (
            <div key={i} className="mp-panel mp-hairline">
              <SkeletonLine width="46%" height={14} />
              <SkeletonLine width="72%" height={22} />
              <SkeletonBox width="100%" height={38} />
            </div>
          ))}
        </div>
        <div className="mp-grid" aria-hidden="true">
          {Array.from({ length: 3 }, (_, i) => (
            <div key={i} className="mp-panel mp-hairline">
              <SkeletonLine width="42%" height={15} />
              <SkeletonLine width="32%" height={24} />
              <SkeletonLine width="82%" height={11} muted />
              <SkeletonLine width="68%" height={11} muted />
              <SkeletonBox width="100%" height={38} />
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (variant === 'images') {
    const cards = count ?? 6;
    return (
      <div
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="images"
        className={`mp-skel-root${className ? ' ' + className : ''}`}
      >
        <span className="sr-only">{statusLabel}</span>
        <div className="mb-3 flex items-center justify-between" aria-hidden="true">
          <SkeletonLine width={110} height={15} />
          <SkeletonLine width={56} height={11} muted />
        </div>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3" aria-hidden="true">
          {Array.from({ length: cards }, (_, i) => (
            <div key={i} className="md-block-card mp-hairline overflow-hidden p-2.5">
              <SkeletonBox
                width="100%"
                height="auto"
                className="aspect-[16/10]"
                radius="var(--md-radius-inner)"
              />
              <div className="mt-2.5 flex items-center justify-between gap-2 px-1">
                <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={12} />
                <SkeletonLine width={44} height={10} muted />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (variant === 'media') {
    const cards = count ?? 6;
    return (
      <div
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="media"
        className={`mp-skel-root${className ? ' ' + className : ''}`}
      >
        <span className="sr-only">{statusLabel}</span>
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3" aria-hidden="true">
          {Array.from({ length: cards }, (_, i) => (
            <div key={i} className="md-block-card mp-hairline overflow-hidden p-3">
              <SkeletonBox
                width="100%"
                height="auto"
                className="aspect-video"
                radius="var(--md-radius-inner)"
              />
              <div className="mt-3 flex items-center justify-between gap-2 px-1">
                <div className="mp-skel-cell-stack flex-1">
                  <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={12} />
                  <SkeletonLine width={SUB_WIDTHS[i % SUB_WIDTHS.length]} height={10} muted />
                </div>
                <SkeletonCircle size={26} />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (variant === 'docs') {
    const cards = count ?? 6;
    return (
      <div
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="docs"
        className={`mp-skel-root${className ? ' ' + className : ''}`}
      >
        <span className="sr-only">{statusLabel}</span>
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2" aria-hidden="true">
          {Array.from({ length: cards }, (_, i) => (
            <div key={i} className="md-block-card mp-hairline flex flex-col gap-3 p-4">
              <div className="mp-skel-cell-row">
                <SkeletonBox width={44} height={44} radius={14} />
                <div className="mp-skel-cell-stack flex-1">
                  <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={12} />
                  <SkeletonLine width={SUB_WIDTHS[i % SUB_WIDTHS.length]} height={10} muted />
                </div>
                <SkeletonCircle size={22} />
              </div>
              <SkeletonBox width="100%" height={42} radius={12} muted />
              <div className="mp-skel-cell-end">
                <SkeletonBox width={64} height={28} radius={8} />
                <SkeletonBox width={64} height={28} radius={8} />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (variant === 'cards') {
    const cards = count ?? 4;
    return (
      <div
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="cards"
        className={`mp-grid${className ? ' ' + className : ''}`}
      >
        <span className="sr-only">{statusLabel}</span>
        {Array.from({ length: cards }, (_, i) => (
          <div key={i} className="mp-panel mp-hairline" aria-hidden="true">
            <SkeletonLine width="52%" height={14} />
            <SkeletonLine width="82%" height={11} muted />
            <SkeletonBox width="100%" height={40} />
          </div>
        ))}
      </div>
    );
  }

  // Default: 'files' workspace grid (folders strip + file cards)
  const fileCards = count ?? 8;
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="files-grid"
      className={`mp-file-grid mp-skel-root${className ? ' ' + className : ''}`}
    >
      <span className="sr-only">{statusLabel}</span>
      <section className="mb-6" aria-hidden="true">
        <div className="mb-3">
          <SkeletonLine width={56} height={11} muted />
        </div>
        <div className="md-folders-grid">
          {Array.from({ length: 4 }, (_, i) => (
            <div
              key={i}
              className="md-block-card mp-hairline flex items-center gap-3"
              style={{ padding: 'var(--md-card-pad)' }}
            >
              <SkeletonBox width={44} height={44} radius={12} />
              <div className="mp-skel-cell-stack flex-1">
                <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={12} />
                <SkeletonLine width={SUB_WIDTHS[i % SUB_WIDTHS.length]} height={10} muted />
              </div>
              <SkeletonCircle size={20} />
            </div>
          ))}
        </div>
      </section>
      <section aria-hidden="true">
        <div className="mb-3">
          <SkeletonLine width={44} height={11} muted />
        </div>
        <div className="md-files-grid">
          {Array.from({ length: fileCards }, (_, i) => (
            <div
              key={i}
              className="md-block-card mp-hairline flex flex-col"
              style={{ padding: 'var(--md-card-pad)' }}
            >
              <div className="mb-2.5 flex items-center justify-between gap-2 px-1">
                <div className="mp-skel-cell-row flex-1">
                  <SkeletonBox width={28} height={28} radius={8} />
                  <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={12} />
                </div>
                <SkeletonCircle size={20} />
              </div>
              <SkeletonBox
                width="100%"
                height="var(--md-thumb-h, 144px)"
                radius="var(--md-radius-inner)"
                muted
              />
              <div className="mt-2.5 flex items-center justify-between gap-2 px-1">
                <SkeletonLine width={52} height={10} muted />
                <SkeletonLine width={68} height={18} />
              </div>
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}

export function FormSectionSkeleton({
  sections = 2,
  fieldsPerSection = 4,
  variant = 'admin',
  label,
  className = '',
}: {
  sections?: number;
  fieldsPerSection?: number;
  variant?: 'admin' | 'workspace';
  label?: string;
  className?: string;
}) {
  const statusLabel = defaultLabel(label);
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="form"
      className={`mp-skel-root grid gap-4${className ? ' ' + className : ''}`}
    >
      <span className="sr-only">{statusLabel}</span>
      {Array.from({ length: sections }, (_, s) => (
        <div
          key={s}
          aria-hidden="true"
          className={
            variant === 'workspace' ? 'mp-panel mp-hairline' : 'mp-skel-panel mp-skel-panel-pad'
          }
        >
          <SkeletonLine width={148} height={15} />
          <div className="mp-skel-form-grid">
            {Array.from({ length: fieldsPerSection }, (_, f) => (
              <div key={f} className="mp-skel-field">
                <SkeletonLine width={88 + ((f * 17) % 44)} height={11} muted />
                <SkeletonBox width="100%" height={38} />
              </div>
            ))}
          </div>
          {s === sections - 1 && (
            <div className="mp-skel-cell-end pt-1">
              <SkeletonBox width={108} height={38} radius="var(--md-radius-ctrl)" />
            </div>
          )}
        </div>
      ))}
    </div>
  );
}

export function OverviewSkeleton({ label }: { label?: string }) {
  const statusLabel = defaultLabel(label);
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="overview"
      className="mp-skel-root grid gap-4"
    >
      <span className="sr-only">{statusLabel}</span>
      <div className="mp-skel-kpi-grid" aria-hidden="true">
        {Array.from({ length: 4 }, (_, i) => (
          <div key={i} className="mp-skel-kpi-card">
            <div className="mp-skel-cell-row">
              <SkeletonBox width={32} height={32} radius={10} />
              <SkeletonLine width="46%" height={12} />
            </div>
            <SkeletonLine width="36%" height={24} />
            <SkeletonLine width="72%" height={10} muted />
          </div>
        ))}
      </div>
      <div className="mp-skel-worklist" aria-hidden="true">
        {Array.from({ length: 3 }, (_, i) => (
          <div key={i} className="mp-skel-cell-row py-1.5">
            <SkeletonCircle size={18} />
            <SkeletonLine width="52%" height={12} />
            <span className="ml-auto">
              <SkeletonLine width={32} height={18} />
            </span>
          </div>
        ))}
      </div>
      <div className="mp-skel-two-col" aria-hidden="true">
        {Array.from({ length: 4 }, (_, i) => (
          <div key={i} className="mp-skel-panel mp-skel-panel-pad">
            <div className="mp-skel-cell-row justify-between">
              <SkeletonLine width={116} height={15} />
              <SkeletonLine width={68} height={20} />
            </div>
            {i === 0 ? (
              <div className="mp-skel-cell-row gap-6 py-2">
                <SkeletonCircle size={116} />
                <div className="grid flex-1 grid-cols-2 gap-3">
                  {Array.from({ length: 6 }, (_, k) => (
                    <SkeletonLine key={k} width="80%" height={12} />
                  ))}
                </div>
              </div>
            ) : (
              <div className="grid gap-3 py-1">
                <SkeletonBox width="100%" height={56} muted />
                <div className="grid grid-cols-3 gap-2">
                  <SkeletonLine width="74%" height={11} />
                  <SkeletonLine width="66%" height={11} />
                  <SkeletonLine width="70%" height={11} />
                </div>
              </div>
            )}
            <div className="mp-hairline-t pt-3">
              <SkeletonLine width="54%" height={12} muted />
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

export function Aria2Skeleton({ label }: { label?: string }) {
  const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
  const statusLabel = defaultLabel(label);
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="aria2"
      className="mp-skel-root grid gap-4"
    >
      <span className="sr-only">{statusLabel}</span>
      <div className="mp-skel-panel" aria-hidden="true">
        <div className="mp-skel-toolbar" style={{ borderBottom: 'none' }}>
          <SkeletonBox width={210} height={36} />
          <SkeletonLine width={64} height={22} />
          <span className="ml-auto flex items-center gap-2">
            <SkeletonBox width={96} height={32} radius={16} />
            <SkeletonCircle size={34} />
            <SkeletonBox width={92} height={34} />
          </span>
        </div>
      </div>
      <div className="mp-skel-aria2-metrics" aria-hidden="true">
        {Array.from({ length: 6 }, (_, i) => (
          <div key={i} className="mp-skel-aria2-metric">
            <SkeletonLine width="58%" height={10} muted />
            <SkeletonLine width="46%" height={18} />
          </div>
        ))}
      </div>
      <TableSkeleton
        variant="admin"
        rows={6}
        toolbar
        columns={[
          { label: en ? 'Task' : '任务名称', kind: 'avatar-text' },
          { label: en ? 'Progress' : '进度', kind: 'progress', width: '150px' },
          { label: en ? 'Transferred' : '已完成 / 总计', kind: 'short', width: '120px' },
          { label: en ? 'Speed' : '速度', kind: 'short', width: '96px' },
          { label: en ? 'Peers' : '连接 / 种子', kind: 'short', width: '88px' },
          { label: en ? 'Actions' : '操作', kind: 'actions', width: '84px', align: 'right' },
        ]}
      />
    </div>
  );
}

export function ListSkeleton({
  rows = 4,
  label,
  className = '',
}: {
  rows?: number;
  label?: string;
  className?: string;
}) {
  const statusLabel = defaultLabel(label);
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="list"
      className={`mp-skel-root grid gap-2.5 py-2${className ? ' ' + className : ''}`}
    >
      <span className="sr-only">{statusLabel}</span>
      {Array.from({ length: rows }, (_, i) => (
        <div
          key={i}
          aria-hidden="true"
          className="mp-hairline flex items-center gap-3 rounded-[var(--md-radius-inner)] px-3 py-2.5"
        >
          <SkeletonCircle size={22} />
          <div className="mp-skel-cell-stack flex-1">
            <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={11} />
            <SkeletonLine width={SUB_WIDTHS[i % SUB_WIDTHS.length]} height={9} muted />
          </div>
          <SkeletonCircle size={20} />
        </div>
      ))}
    </div>
  );
}

export function DialogSkeleton({ label }: { label?: string }) {
  const statusLabel = defaultLabel(label);
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="dialog"
      className="mp-popup"
    >
      <span className="sr-only">{statusLabel}</span>
      <div className="flex items-center justify-between gap-4" aria-hidden="true">
        <SkeletonLine width={140} height={16} />
        <SkeletonCircle size={28} />
      </div>
      <div className="grid gap-3.5" aria-hidden="true">
        <SkeletonBox width="100%" height={40} />
        <SkeletonBox width="100%" height={40} />
        <SkeletonBox width="100%" height={84} muted />
      </div>
      <div className="mp-skel-cell-end pt-1" aria-hidden="true">
        <SkeletonBox width={76} height={36} radius="var(--md-radius-ctrl)" />
        <SkeletonBox width={96} height={36} radius="var(--md-radius-ctrl)" />
      </div>
    </div>
  );
}

export function InspectorSkeleton({ label }: { label?: string }) {
  const statusLabel = defaultLabel(label);
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="inspector"
      className="mp-skel-root flex flex-1 flex-col gap-4"
    >
      <span className="sr-only">{statusLabel}</span>
      <div className="flex items-center justify-between gap-2" aria-hidden="true">
        <SkeletonLine width="56%" height={15} />
        <SkeletonCircle size={28} />
      </div>
      <SkeletonBox width="100%" height={148} radius="var(--md-radius-card)" muted />
      <div className="grid gap-3" aria-hidden="true">
        {Array.from({ length: 5 }, (_, i) => (
          <div key={i} className="flex items-center justify-between gap-3">
            <SkeletonLine width={72} height={11} muted />
            <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={11} />
          </div>
        ))}
      </div>
    </div>
  );
}

export function WorkspaceShellSkeleton({ label }: { label?: string }) {
  const statusLabel = defaultLabel(label);
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="workspace-shell"
      className="mp-boot-shell"
    >
      <span className="sr-only">{statusLabel}</span>
      <aside className="mp-boot-sidebar mp-boot-sidebar-ws" aria-hidden="true">
        <div className="mp-skel-cell-row py-1">
          <SkeletonBox width={38} height={38} radius={12} />
          <div className="mp-skel-cell-stack flex-1">
            <SkeletonLine width="64%" height={13} />
            <SkeletonLine width="44%" height={10} muted />
          </div>
        </div>
        <SkeletonBox width="100%" height={42} radius={14} />
        <div className="mt-2 grid gap-2">
          {Array.from({ length: 7 }, (_, i) => (
            <div key={i} className="mp-skel-cell-row px-2 py-2">
              <SkeletonCircle size={18} />
              <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={11} />
            </div>
          ))}
        </div>
      </aside>
      <div className="mp-boot-main" aria-hidden="true">
        <header className="mp-boot-topbar">
          <SkeletonBox width="min(420px, 56%)" height={40} radius={12} />
          <div className="mp-skel-cell-row">
            <SkeletonBox width={108} height={36} radius={12} />
            <SkeletonCircle size={36} />
            <SkeletonCircle size={36} />
          </div>
        </header>
        <div className="mp-boot-sheet">
          <div className="flex items-center justify-between gap-3">
            <SkeletonLine width={132} height={20} />
            <SkeletonBox width={96} height={34} radius={10} />
          </div>
          <div className="flex items-center gap-2">
            <SkeletonBox width={64} height={30} radius={10} />
            <SkeletonBox width={76} height={30} radius={10} />
            <SkeletonBox width={68} height={30} radius={10} />
          </div>
          <TableSkeleton variant="workspace" rows={8} />
        </div>
      </div>
    </div>
  );
}

export function AppBootSkeleton({
  mode = 'workspace',
  label,
}: {
  mode?: 'admin' | 'workspace' | 'overlay';
  label?: string;
}) {
  const statusLabel = defaultLabel(label);

  if (mode === 'admin') {
    return (
      <main
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="admin-boot"
        className="adm-gate mp-boot-shell"
      >
        <span className="sr-only">{statusLabel}</span>
        <aside className="mp-boot-sidebar" aria-hidden="true">
          <div className="mp-skel-cell-row py-2">
            <SkeletonCircle size={26} />
            <SkeletonLine width="56%" height={15} />
          </div>
          <div className="mt-2 grid gap-2">
            {Array.from({ length: 10 }, (_, i) => (
              <div key={i} className="mp-skel-cell-row px-2 py-2">
                <SkeletonCircle size={18} />
                <SkeletonLine width={TEXT_WIDTHS[i % TEXT_WIDTHS.length]} height={11} />
              </div>
            ))}
          </div>
        </aside>
        <div className="mp-boot-admin-main" aria-hidden="true">
          <header className="mp-boot-topbar px-6">
            <SkeletonLine width={160} height={14} />
            <div className="mp-skel-cell-row">
              <SkeletonBox width={180} height={36} radius={10} />
              <SkeletonCircle size={34} />
              <SkeletonCircle size={34} />
              <SkeletonCircle size={36} />
            </div>
          </header>
          <div className="mp-boot-admin-body">
            <SkeletonLine width={144} height={24} />
            <TableSkeleton variant="admin" toolbar rows={10} />
          </div>
        </div>
      </main>
    );
  }

  if (mode === 'overlay') {
    return (
      <div
        role="status"
        aria-busy="true"
        aria-label={statusLabel}
        data-skeleton="overlay-boot"
        className="adm-gate md-shell fixed inset-0 z-50 flex flex-col p-4 sm:p-6"
      >
        <span className="sr-only">{statusLabel}</span>
        <div className="mx-auto flex w-full max-w-5xl flex-col gap-6" aria-hidden="true">
          <div className="flex h-14 items-center justify-between">
            <div className="mp-skel-cell-row">
              <SkeletonBox width={36} height={36} radius={10} />
              <SkeletonLine width={108} height={16} />
            </div>
            <div className="mp-skel-cell-row">
              <SkeletonBox width={84} height={34} radius={10} />
              <SkeletonCircle size={34} />
            </div>
          </div>
          <div className="mp-skel-panel mp-skel-panel-pad">
            <SkeletonLine width="46%" height={24} />
            <SkeletonLine width="72%" height={13} muted />
            <SkeletonBox width="100%" height={220} muted />
          </div>
        </div>
      </div>
    );
  }

  return (
    <main
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="app-boot"
      className="adm-gate mp-boot-shell"
    >
      <WorkspaceShellSkeleton label={statusLabel} />
    </main>
  );
}

export type PageSkeletonVariant =
  | 'table'
  | 'grid'
  | 'overview'
  | 'settings'
  | 'aria2'
  | 'files'
  | 'files-list'
  | 'storages'
  | 'docs'
  | 'media'
  | 'images'
  | 'billing'
  | 'shares'
  | 'admin-shares'
  | 'trash'
  | 'tasks';

export function PageSkeleton({
  variant = 'table',
  label,
}: {
  variant?: PageSkeletonVariant;
  label?: string;
}) {
  switch (variant) {
    case 'overview':
      return <OverviewSkeleton label={label} />;
    case 'storages':
      return <CardGridSkeleton variant="storages" label={label} />;
    case 'settings':
      return <FormSectionSkeleton sections={2} fieldsPerSection={4} label={label} />;
    case 'aria2':
      return <Aria2Skeleton label={label} />;
    case 'files':
    case 'grid':
      return <CardGridSkeleton variant="files" label={label} />;
    case 'files-list':
      return <TableSkeleton variant="workspace" rows={10} label={label} />;
    case 'images':
      return <CardGridSkeleton variant="images" label={label} />;
    case 'media':
      return <CardGridSkeleton variant="media" label={label} />;
    case 'docs':
      return <CardGridSkeleton variant="docs" label={label} />;
    case 'billing':
      return <CardGridSkeleton variant="billing" label={label} />;
    case 'admin-shares': {
      const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
      return (
        <TableSkeleton
          variant="admin"
          rows={10}
          toolbar
          label={label}
          columns={
            en
              ? [
                  { label: 'Shared content', kind: 'avatar-text' },
                  { label: 'Owner', kind: 'avatar-text', width: '175px' },
                  { label: 'Views / Downloads', kind: 'short', width: '115px' },
                  { label: 'Expires', kind: 'text', width: '150px' },
                  { label: 'Status', kind: 'badge', width: '92px' },
                  { label: 'Actions', kind: 'actions', width: '96px', align: 'right' },
                ]
              : [
                  { label: '分享目标', kind: 'avatar-text' },
                  { label: '分享者', kind: 'avatar-text', width: '175px' },
                  { label: '访问 / 下载', kind: 'short', width: '115px' },
                  { label: '有效期', kind: 'text', width: '150px' },
                  { label: '状态', kind: 'badge', width: '92px' },
                  { label: '操作', kind: 'actions', width: '96px', align: 'right' },
                ]
          }
        />
      );
    }
    case 'shares': {
      const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
      return (
        <TableSkeleton
          variant="workspace"
          rows={8}
          toolbar
          label={label}
          columns={
            en
              ? [
                  { kind: 'check', width: '44px' },
                  { label: 'File / Link', kind: 'avatar-text' },
                  { label: 'Views', kind: 'short', width: '88px' },
                  { label: 'Downloads', kind: 'short', width: '96px' },
                  { label: 'Expiry', kind: 'text', width: '150px' },
                  { label: 'Status', kind: 'badge', width: '96px' },
                  { label: 'Actions', kind: 'actions', width: '104px', align: 'right' },
                ]
              : [
                  { kind: 'check', width: '44px' },
                  { label: '源文件 / 链接', kind: 'avatar-text' },
                  { label: '浏览', kind: 'short', width: '88px' },
                  { label: '下载', kind: 'short', width: '96px' },
                  { label: '有效期', kind: 'text', width: '150px' },
                  { label: '状态', kind: 'badge', width: '96px' },
                  { label: '操作', kind: 'actions', width: '104px', align: 'right' },
                ]
          }
        />
      );
    }
    case 'trash': {
      const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
      return (
        <TableSkeleton
          variant="workspace"
          rows={8}
          toolbar
          label={label}
          columns={
            en
              ? [
                  { kind: 'check', width: '44px' },
                  { label: 'Deleted item', kind: 'avatar-text' },
                  { label: 'Size', kind: 'short', width: '100px' },
                  { label: 'Deleted / Expires', kind: 'text', width: '180px' },
                  { label: 'Actions', kind: 'actions', width: '112px', align: 'right' },
                ]
              : [
                  { kind: 'check', width: '44px' },
                  { label: '已删除项目', kind: 'avatar-text' },
                  { label: '大小', kind: 'short', width: '100px' },
                  { label: '删除 / 到期时间', kind: 'text', width: '180px' },
                  { label: '操作', kind: 'actions', width: '112px', align: 'right' },
                ]
          }
        />
      );
    }
    case 'tasks': {
      const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
      return (
        <TableSkeleton
          variant="workspace"
          rows={8}
          toolbar
          label={label}
          columns={
            en
              ? [
                  { kind: 'check', width: '44px' },
                  { label: 'Task', kind: 'avatar-text' },
                  { label: 'Progress', kind: 'progress', width: '180px' },
                  { label: 'Updated', kind: 'text', width: '150px' },
                  { label: 'Actions', kind: 'actions', width: '96px', align: 'right' },
                ]
              : [
                  { kind: 'check', width: '44px' },
                  { label: '任务名称', kind: 'avatar-text' },
                  { label: '状态 / 进度', kind: 'progress', width: '180px' },
                  { label: '更新时间', kind: 'text', width: '150px' },
                  { label: '操作', kind: 'actions', width: '96px', align: 'right' },
                ]
          }
        />
      );
    }
    case 'table':
    default:
      return <TableSkeleton variant="admin" rows={10} toolbar label={label} />;
  }
}
