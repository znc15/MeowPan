import { useEffect, useState } from 'react';
import { Popup } from '../components/ui/Common';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import type { TaskBulkAction } from './TaskBulk';
import { isNonChineseLocale } from '../lib/appearance';

export default function TaskBulkConfirm({
  action,
  count,
  owner,
  onConfirm,
}: {
  action: TaskBulkAction;
  count: number;
  owner: string;
  onConfirm: () => Promise<void>;
}) {
  const { state, closeModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (state.user.id !== owner) closeModal();
  }, [state.user.id, owner, closeModal]);

  const pause = action === 'pause';
  const remove = action === 'delete';
  const tasks = count === 1 ? 'task' : 'tasks';
  const title = pause
    ? en
      ? `Pause ${count} ${tasks}?`
      : `暂停 ${count} 个任务？`
    : remove
      ? en
        ? `Delete ${count} ${tasks}?`
        : `删除 ${count} 个任务记录？`
      : en
        ? `Cancel ${count} ${tasks}?`
        : `取消 ${count} 个任务？`;
  const detail = pause
    ? en
      ? 'Tasks stop at their current progress and can be resumed later.'
      : '任务将停在当前进度，稍后可继续。'
    : remove
      ? en
        ? 'Finished task records will be removed without affecting files saved in your drive.'
        : '已结束的任务记录将被移除，不会影响已保存到网盘的文件。'
      : en
        ? 'Tasks will stop and can be retried later.'
        : '任务将停止，之后可重试。';

  const submit = async () => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await onConfirm();
      closeModal();
    } catch (err) {
      setError(formatError(state.locale, err));
      setBusy(false);
    }
  };

  return (
    <Popup title={title}>
      <p>{detail}</p>
      {error && (
        <div role="alert" className="mp-status-error rounded-[12px] px-3 py-2 text-[12px]">
          {error}
        </div>
      )}
      <div className="mp-end">
        <button
          type="button"
          className="mp-text"
          data-task-bulk-back
          disabled={busy}
          onClick={closeModal}
        >
          {en ? 'Back' : '返回'}
        </button>
        <button
          type="button"
          data-task-bulk-confirm={action}
          className={pause ? 'mp-button' : 'mp-danger'}
          disabled={busy}
          onClick={() => void submit()}
        >
          {busy
            ? en
              ? 'Working…'
              : '处理中…'
            : pause
              ? en
                ? 'Pause tasks'
                : '确认暂停'
              : remove
                ? en
                  ? 'Delete tasks'
                  : '确认删除'
                : en
                  ? 'Cancel tasks'
                  : '确认取消'}
        </button>
      </div>
    </Popup>
  );
}
