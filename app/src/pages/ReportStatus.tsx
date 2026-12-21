import { useCallback } from 'react';
import { CopyButton, Readout } from '../components/ui/Common';
import { requestData } from '../lib/api';
import { reportLabels } from '../lib/reports';
import { isNonChineseLocale, normalizeLocale } from '../lib/appearance';
import { formatDateTime } from '../lib/i18n';
import { useResourceWithLocale } from '../lib/resources';

type Receipt = { status: string; created_at: string; reviewed_at: string | null };

export default function ReportStatus({ id }: { id: string }) {
  const load = useCallback(() => requestData<Receipt>('/api/v1/public/reports/' + id), [id]);
  const locale = normalizeLocale(document.documentElement.lang);
  const en = isNonChineseLocale(locale);
  const source = useResourceWithLocale(locale, load);
  const { statuses } = reportLabels(en);
  return (
    <main className="md-shell grid min-h-dvh place-items-center p-4">
      <section className="md-sheet mp-stack min-w-0 w-full max-w-md p-6">
        <header className="mp-split">
          <h1 className="text-lg font-semibold">{en ? 'Report status' : '举报进度'}</h1>
          <a className="mp-text" href="/">
            {en ? 'Home' : '返回首页'}
          </a>
        </header>
        <Readout source={source}>
          {(receipt) => (
            <>
              <strong role="status">{statuses[receipt.status]}</strong>
              <dl className="mp-stack text-sm">
                <div>
                  <dt>{en ? 'Report ID' : '举报单号'}</dt>
                  <dd className="break-all">{id}</dd>
                </div>
                <div className="mp-split">
                  <dt>{en ? 'Submitted' : '提交时间'}</dt>
                  <dd>{formatDateTime(locale, receipt.created_at)}</dd>
                </div>
                {receipt.reviewed_at && (
                  <div className="mp-split">
                    <dt>{en ? 'Reviewed' : '处理时间'}</dt>
                    <dd>{formatDateTime(locale, receipt.reviewed_at)}</dd>
                  </div>
                )}
              </dl>
              <div className="mp-end">
                <CopyButton text={location.href} label={en ? 'Copy status link' : '复制查询链接'} />
                {receipt.status === 'pending' && (
                  <button type="button" className="mp-button" onClick={source.reload}>
                    {en ? 'Refresh' : '刷新进度'}
                  </button>
                )}
              </div>
            </>
          )}
        </Readout>
      </section>
    </main>
  );
}
