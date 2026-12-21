import { useRef, useState } from 'react';
import { Flag, X } from 'lucide-react';
import { requestData } from '../lib/api';
import { useAction, value } from '../lib/resources';
import { reportLabels } from '../lib/reports';
import { useApp } from '../lib/store';
import Select from '../components/ui/Select';
import { CopyButton, Notice } from '../components/ui/Common';
import { isNonChineseLocale } from '../lib/appearance';

export default function ReportButton({ shareId }: { shareId: string }) {
  const ref = useRef<HTMLDialogElement>(null);
  const a = useAction();
  const en = isNonChineseLocale(useApp().state.locale);
  const { targets, reasons } = reportLabels(en);
  const title = en ? 'Report' : '举报';
  const target = en ? 'Report against' : '举报对象';
  const reason = en ? 'Reason' : '举报原因';
  const [report, submitted] = useState('');
  return (
    <>
      <button
        className="mp-text inline-flex items-center gap-1"
        type="button"
        onClick={() => ref.current?.showModal()}
      >
        <Flag size={15} />
        {report ? (en ? 'View report' : '查看举报单') : title}
      </button>
      <dialog
        className="md-sheet m-auto w-[min(92vw,440px)] p-0"
        ref={ref}
        aria-label={title}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mp-popup">
          <header className="mp-split">
            <h2>{report ? (en ? 'Report received' : '已收到举报') : title}</h2>
            <button
              className="md-btn-text p-2"
              type="button"
              aria-label={en ? 'Close' : '关闭'}
              onClick={() => ref.current?.close()}
            >
              <X size={18} />
            </button>
          </header>
          {report ? (
            <div className="mp-stack">
              <p className="break-all">
                {en ? 'Report ID: ' : '举报单号：'}
                {report}
              </p>
              <div className="mp-end">
                <CopyButton
                  text={location.origin + '/reports/' + report}
                  label={en ? 'Copy status link' : '复制查询链接'}
                />
                <a
                  className="mp-button"
                  href={'/reports/' + report}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {en ? 'Check status' : '查看进度'}
                </a>
              </div>
            </div>
          ) : (
            <form
              className="mp-stack"
              onSubmit={(e) => {
                e.preventDefault();
                const form = new FormData(e.currentTarget);
                void a.run(async () => {
                  const res = await requestData<{ id: string }>('/api/v1/public/reports', {
                    method: 'POST',
                    body: {
                      share_id: shareId,
                      target: value(form, 'target'),
                      reason: value(form, 'reason'),
                      description: value(form, 'description'),
                    },
                  });
                  submitted(res.id);
                }, '');
              }}
            >
              <label className="mp-field">
                {target}
                <Select label={target} options={targets} name="target" />
              </label>
              <label className="mp-field">
                {reason}
                <Select label={reason} options={reasons} name="reason" />
              </label>
              <label className="mp-field">
                {en ? 'Details' : '情况说明'}
                <textarea name="description" required maxLength={1000} rows={4} />
              </label>
              <Notice error={a.error} />
              <div className="mp-end">
                <button className="mp-button" disabled={a.busy}>
                  {en ? 'Submit report' : '提交举报'}
                </button>
              </div>
            </form>
          )}
        </div>
      </dialog>
    </>
  );
}
