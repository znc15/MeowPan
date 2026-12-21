import { isNonChineseLocale, normalizeLocale } from '../../lib/appearance';
import '../../styles/skeleton.css';

function defaultLabel(label?: string): string {
  if (label) return label;
  const en = isNonChineseLocale(normalizeLocale(document.documentElement.lang));
  return en ? 'Loading' : '加载中';
}

export function WorkspaceShellSkeleton({ label }: { label?: string }) {
  const statusLabel = defaultLabel(label);
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label={statusLabel}
      data-skeleton="workspace-shell"
      className="mp-boot-shell w-full"
    >
      <span className="sr-only">{statusLabel}</span>
      <div className="mp-boot-sidebar" aria-hidden="true">
        <div className="flex h-14 items-center gap-2.5 px-1">
          <span className="mp-skel mp-skel-box h-10 w-10 shrink-0 rounded-[12px]" />
          <div className="mp-skel-cell-stack flex-1">
            <span className="mp-skel mp-skel-line" style={{ width: '68%', height: 13 }} />
            <span
              className="mp-skel mp-skel-line mp-skel-muted"
              style={{ width: '48%', height: 10 }}
            />
          </div>
        </div>
        <span className="mp-skel mp-skel-box h-11 w-full rounded-[12px]" />
        <div className="grid gap-2 pt-2">
          {Array.from({ length: 7 }, (_, i) => (
            <div key={i} className="flex items-center gap-3 px-2 py-2">
              <span className="mp-skel mp-skel-circle h-[18px] w-[18px]" />
              <span
                className="mp-skel mp-skel-line"
                style={{ width: `${54 + ((i * 13) % 34)}%`, height: 12 }}
              />
            </div>
          ))}
        </div>
        <div className="mt-auto">
          <span className="mp-skel mp-skel-box mp-skel-muted h-24 w-full rounded-[16px]" />
        </div>
      </div>
      <div className="mp-boot-main" aria-hidden="true">
        <div className="mp-boot-topbar">
          <span className="mp-skel mp-skel-box h-10 w-full max-w-md rounded-[12px]" />
          <div className="ml-auto flex items-center gap-2">
            <span className="mp-skel mp-skel-box hidden h-10 w-28 rounded-[12px] sm:inline-block" />
            <span className="mp-skel mp-skel-circle h-9 w-9" />
            <span className="mp-skel mp-skel-circle h-9 w-9" />
            <span className="mp-skel mp-skel-circle h-9 w-9" />
          </div>
        </div>
        <div className="mp-boot-sheet">
          <div className="flex items-center justify-between gap-3">
            <span className="mp-skel mp-skel-line" style={{ width: 148, height: 22 }} />
            <span className="mp-skel mp-skel-box h-9 w-28 rounded-[10px]" />
          </div>
          <div className="flex gap-2">
            {Array.from({ length: 4 }, (_, i) => (
              <span
                key={i}
                className="mp-skel mp-skel-box h-8 rounded-[10px]"
                style={{ width: 64 + i * 10 }}
              />
            ))}
          </div>
          <div className="mp-skel-table-wrap mp-skel-bordered mp-skel-workspace">
            <table className="mp-skel-table">
              <tbody>
                {Array.from({ length: 8 }, (_, i) => (
                  <tr key={i}>
                    <td style={{ width: 44 }}>
                      <span className="mp-skel mp-skel-circle h-[18px] w-[18px]" />
                    </td>
                    <td>
                      <div className="mp-skel-cell-row">
                        <span className="mp-skel mp-skel-circle h-[22px] w-[22px]" />
                        <span
                          className="mp-skel mp-skel-line"
                          style={{ width: `${56 + ((i * 11) % 30)}%`, height: 11 }}
                        />
                      </div>
                    </td>
                    <td style={{ width: 96 }}>
                      <span className="mp-skel mp-skel-line" style={{ width: 54, height: 11 }} />
                    </td>
                    <td style={{ width: 140 }}>
                      <span className="mp-skel mp-skel-line" style={{ width: 92, height: 11 }} />
                    </td>
                    <td style={{ width: 56 }}>
                      <div className="mp-skel-cell-end">
                        <span className="mp-skel mp-skel-circle h-[22px] w-[22px]" />
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </div>
  );
}

export function AppBootSkeleton({
  mode = 'workspace',
  label,
}: {
  mode?: 'workspace' | 'admin';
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
        <div className="mp-boot-sidebar" aria-hidden="true">
          <div className="flex h-12 items-center gap-2.5 px-1">
            <span className="mp-skel mp-skel-box h-9 w-9 shrink-0 rounded-[12px]" />
            <span className="mp-skel mp-skel-line" style={{ width: 110, height: 16 }} />
          </div>
          <div className="grid gap-1.5 pt-2">
            {Array.from({ length: 10 }, (_, i) => (
              <div key={i} className="flex items-center gap-3 px-2.5 py-2">
                <span className="mp-skel mp-skel-circle h-[18px] w-[18px]" />
                <span
                  className="mp-skel mp-skel-line"
                  style={{ width: `${52 + ((i * 11) % 36)}%`, height: 12 }}
                />
              </div>
            ))}
          </div>
        </div>
        <div className="mp-boot-main" aria-hidden="true">
          <div className="mp-boot-topbar">
            <span className="mp-skel mp-skel-line" style={{ width: 136, height: 22 }} />
            <div className="ml-auto flex items-center gap-2">
              <span className="mp-skel mp-skel-circle h-9 w-9" />
              <span className="mp-skel mp-skel-circle h-9 w-9" />
            </div>
          </div>
          <div className="mp-boot-sheet">
            <div className="mp-skel-table-wrap mp-skel-bordered">
              <table className="mp-skel-table">
                <tbody>
                  {Array.from({ length: 8 }, (_, i) => (
                    <tr key={i}>
                      <td>
                        <div className="mp-skel-cell-row">
                          <span className="mp-skel mp-skel-circle h-[22px] w-[22px]" />
                          <span
                            className="mp-skel mp-skel-line"
                            style={{ width: `${58 + ((i * 9) % 28)}%`, height: 11 }}
                          />
                        </div>
                      </td>
                      <td style={{ width: 110 }}>
                        <span className="mp-skel mp-skel-line" style={{ width: 58, height: 20 }} />
                      </td>
                      <td style={{ width: 150 }}>
                        <span className="mp-skel mp-skel-line" style={{ width: 96, height: 11 }} />
                      </td>
                      <td style={{ width: 64 }}>
                        <div className="mp-skel-cell-end">
                          <span className="mp-skel mp-skel-circle h-[22px] w-[22px]" />
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      </main>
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
