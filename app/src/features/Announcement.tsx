import { useEffect, useRef } from 'react';
import { requestData, requestRaw } from '../lib/api';
import { useResource, useAction } from '../lib/resources';
import { Notice } from '../components/ui/Common';

const load = () => requestData<{ message?: string; revision?: string }>('/api/v1/announcement');

export default function Announcement() {
  const ref = useRef<HTMLDialogElement>(null);
  const { data, error } = useResource(load);
  const action = useAction();
  useEffect(() => {
    const dialog = ref.current;
    if (data?.message) dialog?.showModal();
    return () => dialog?.close();
  }, [data]);
  if (error) return <Notice error={error} />;
  if (!data?.message) return null;
  return (
    <dialog
      ref={ref}
      className="md-sheet m-auto w-[min(92vw,440px)] p-0"
      aria-labelledby="announcement-heading"
    >
      <div className="mp-popup">
        <h2 id="announcement-heading">站点公告</h2>
        <p className="max-h-[50dvh] overflow-auto whitespace-pre-line break-words">
          {data.message}
        </p>
        <Notice error={action.error} />
        <div className="mp-end">
          <button
            className="mp-button"
            disabled={action.busy}
            onClick={() =>
              void action.run(
                () =>
                  requestRaw<void>('/api/v1/announcement/read', {
                    method: 'POST',
                    body: { revision: data.revision },
                  }),
                '',
                () => ref.current?.close(),
              )
            }
          >
            知道了
          </button>
        </div>
      </div>
    </dialog>
  );
}
