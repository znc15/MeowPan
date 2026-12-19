import { useRef, useState } from 'react';
import { Flag, X } from 'lucide-react';
import { requestData } from '../lib/api';
import { useAction, value } from '../lib/resources';
import { targets, reasons } from '../lib/reports';
import Select from '../components/ui/Select';
import { CopyButton, Notice } from '../components/ui/Common';

export default function ReportButton({ shareId }: { shareId: string }) {
  const ref = useRef<HTMLDialogElement>(null);
  const a = useAction();
  const [report, submitted] = useState('');
  return (
    <>
      <button
        className="mp-text inline-flex items-center gap-1"
        type="button"
        onClick={() => ref.current?.showModal()}
      >
        <Flag size={15} />
        {report ? '查看举报单' : '举报'}
      </button>
      <dialog
        className="md-sheet m-auto w-[min(92vw,440px)] p-0"
        ref={ref}
        aria-label="举报"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mp-popup">
          <header className="mp-split">
            <h2>{report ? '已收到举报' : '举报'}</h2>
            <button
              className="md-btn-text p-2"
              type="button"
              aria-label="关闭"
              onClick={() => ref.current?.close()}
            >
              <X size={18} />
            </button>
          </header>
          {report ? (
            <div className="mp-stack">
              <p className="break-all">举报单号：{report}</p>
              <div className="mp-end">
                <CopyButton text={location.origin + '/reports/' + report} label="复制查询链接" />
                <a
                  className="mp-button"
                  href={'/reports/' + report}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  查看进度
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
                举报对象
                <Select label="举报对象" options={targets} name="target" />
              </label>
              <label className="mp-field">
                举报原因
                <Select label="举报原因" options={reasons} name="reason" />
              </label>
              <label className="mp-field">
                情况说明
                <textarea name="description" required maxLength={1000} rows={4} />
              </label>
              <Notice error={a.error} />
              <div className="mp-end">
                <button className="mp-button" disabled={a.busy}>
                  提交举报
                </button>
              </div>
            </form>
          )}
        </div>
      </dialog>
    </>
  );
}
