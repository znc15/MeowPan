import { useCallback } from 'react';
import { CopyButton, Readout } from '../components/ui/Common';
import { requestData } from '../lib/api';
import { statuses } from '../lib/reports';
import { useResource, when } from '../lib/resources';

type Receipt = { status: string; created_at: string; reviewed_at: string | null };

export default function ReportStatus({ id }: { id: string }) {
  const load = useCallback(() => requestData<Receipt>('/api/v1/public/reports/' + id), [id]);
  const source = useResource(load);
  return (
    <main className="md-shell grid min-h-dvh place-items-center p-4">
      <section className="md-sheet mp-stack min-w-0 w-full max-w-md p-6">
        <header className="mp-split">
          <h1 className="text-lg font-semibold">举报进度</h1>
          <a className="mp-text" href="/">
            返回首页
          </a>
        </header>
        <Readout source={source}>
          {(receipt) => (
            <>
              <strong role="status">{statuses[receipt.status]}</strong>
              <dl className="mp-stack text-sm">
                <div>
                  <dt>举报单号</dt>
                  <dd className="break-all">{id}</dd>
                </div>
                <div className="mp-split">
                  <dt>提交时间</dt>
                  <dd>{when(receipt.created_at)}</dd>
                </div>
                {receipt.reviewed_at && (
                  <div className="mp-split">
                    <dt>处理时间</dt>
                    <dd>{when(receipt.reviewed_at)}</dd>
                  </div>
                )}
              </dl>
              <div className="mp-end">
                <CopyButton text={location.href} label="复制查询链接" />
                {receipt.status === 'pending' && (
                  <button type="button" className="mp-button" onClick={source.reload}>
                    刷新进度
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
