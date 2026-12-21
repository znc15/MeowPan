import { useState, type FormEvent } from 'react';
import { api, ApiError, formatApiErrorMessage } from '../../lib/api';
import { isNonChineseLocale } from '../../lib/appearance';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import { Icon } from '../ui/Icon';
import { useOperationFeedback } from './fileUtils';

export function RenameDialog({ file }: { file: FileItem }) {
  const { state, closeModal, refreshFiles } = useApp();
  const notify = useOperationFeedback();
  const en = isNonChineseLocale(state.locale);
  const [name, setName] = useState(file.name);
  const [error, setError] = useState('');
  const [conflict, setConflict] = useState<'name' | 'version' | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting) return;
    const nextName = name.trim();
    if (!nextName) {
      setError(en ? 'Enter a new name' : '请输入新名称');
      return;
    }
    setSubmitting(true);
    setError('');
    setConflict(null);
    const current = state.files.find((f) => f.id === file.id);
    const etag = current?.etag ?? file.etag;
    try {
      const updated = await api.files.patch(file.id, { display_name: nextName }, etag);
      await refreshFiles();
      closeModal();
      notify(en ? 'Renamed' : '已更新名称', updated.operation_id);
    } catch (err) {
      if (err instanceof ApiError && err.code === 'NAME_CONFLICT') {
        setConflict('name');
        setError(formatApiErrorMessage(err));
      } else if (err instanceof ApiError && err.code === 'VERSION_CONFLICT') {
        setConflict('version');
        setError(formatApiErrorMessage(err));
      } else {
        setError(formatApiErrorMessage(err));
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <div className="text-lg font-semibold md-text">{en ? 'Rename' : '重命名'}</div>
        <button
          type="button"
          data-close-modal
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <form onSubmit={submit} className="space-y-4 px-6 pb-6 pt-2">
        <div>
          <label
            htmlFor="rename-input"
            className="mb-1.5 block text-xs font-medium md-text-variant"
          >
            {en ? 'New name' : '新名称'}
          </label>
          <input
            id="rename-input"
            type="text"
            required
            autoFocus
            value={name}
            aria-invalid={Boolean(error)}
            aria-describedby={error ? 'rename-error' : undefined}
            onChange={(e) => {
              setName(e.target.value);
              if (error) {
                setError('');
                setConflict(null);
              }
            }}
            className="md-sheet md-text w-full rounded-2xl px-4 py-2.5 text-sm"
          />
          {error ? (
            <div
              id="rename-error"
              role="alert"
              className="mt-1.5 text-[12px]"
              style={{ color: 'var(--rx-red-11)' }}
            >
              {error}
            </div>
          ) : null}
        </div>
        {conflict === 'version' ? (
          <button
            type="button"
            onClick={() => void refreshFiles()}
            className="md-btn-tonal md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold"
          >
            {en ? 'Refresh files' : '刷新文件列表'}
          </button>
        ) : null}
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            data-close-modal
            onClick={closeModal}
            className="md-btn-text md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold"
          >
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="submit"
            disabled={submitting}
            aria-busy={submitting}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold disabled:opacity-60"
          >
            {submitting ? (en ? 'Saving…' : '保存中…') : en ? 'Save' : '保存'}
          </button>
        </div>
      </form>
    </>
  );
}

export default RenameDialog;
