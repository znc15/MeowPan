import { useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../lib/api';
import { selectionRoots } from '../../lib/browse';
import { formatError } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import { Icon } from '../ui/Icon';
import { useCopyTasks, useOperationFeedback } from './fileUtils';
import FolderPicker from './FolderPicker';
import { isNonChineseLocale } from '../../lib/appearance';

export function MoveDialog({ ids, copy = false }: { ids: string[]; copy?: boolean }) {
  const { state, set, closeModal, refreshFiles, refreshUser } = useApp();
  const notify = useOperationFeedback();
  const { showQueue, notifySubmitted } = useCopyTasks();
  const en = isNonChineseLocale(state.locale);
  const [target, setTarget] = useState({ id: 'root', name: en ? 'My files' : '我的文件' });
  const [keepBoth, setKeepBoth] = useState(copy);
  // Refreshing after a partial success can replace the whole visible page.
  const [selection] = useState(() => {
    const selected = new Set(ids);
    const roots = selectionRoots([...selected], state);
    const byId = new Map(state.files.map((file) => [file.id, file]));
    const files = roots.flatMap((id) => {
      const file = byId.get(id);
      if (!file) return [];
      const { name, parentId, size } = file;
      return [{ id, name, parentId, size, etag: file.etag || String(file.version) }];
    });
    return { selected, files, missing: !files.length || files.length !== roots.length };
  });
  const count = selection.files.length;
  const [background, setBackground] = useState(
    () =>
      copy &&
      (count >= 10 ||
        (count > 1 && selection.files.reduce((sum, file) => sum + file.size, 0) >= 64 * 1024 ** 2)),
  );
  const [failed, setFailed] = useState(new Map<string, string>());
  const [skipped, setSkipped] = useState(0);
  const [submitted, setSubmitted] = useState(0);
  const [requestError, setRequestError] = useState('');
  const [processed, setProcessed] = useState<number | null>(null);
  const busy = processed !== null;
  const running = useRef(false);
  const pending = failed.size ? selection.files.filter((f) => failed.has(f.id)) : selection.files;
  const same = !copy && pending.every((file) => file.parentId === target.id);
  const disabled =
    busy || selection.missing || same || pending.some((file) => file.id === target.id);

  useEffect(() => {
    const backdrop = document.getElementById('modal-root');
    const outside = (event: MouseEvent) => {
      if (running.current && event.target === backdrop) event.stopPropagation();
    };
    const escape = (event: KeyboardEvent) => {
      if (running.current && event.key === 'Escape') event.preventDefault();
    };
    backdrop?.addEventListener('click', outside, true);
    window.addEventListener('keydown', escape, true);
    return () => {
      running.current = false;
      backdrop?.removeEventListener('click', outside, true);
      window.removeEventListener('keydown', escape, true);
    };
  }, []);

  const summary = (changed: number, unchanged: number, queued: number, failures = 0) => {
    const parts = [];
    if (changed) {
      const done = en
        ? `${copy ? 'Copied' : 'Moved'} ${changed} item${changed === 1 ? '' : 's'}`
        : `已${copy ? '复制' : '移动'} ${changed} 项`;
      parts.push(
        failures || queued ? done : done + (en ? ` to “${target.name}”` : `到「${target.name}」`),
      );
    }
    if (queued)
      parts.push(
        en
          ? `Submitted ${queued} copy task${queued === 1 ? '' : 's'}`
          : `已提交 ${queued} 项复制任务`,
      );
    if (unchanged) parts.push(en ? `${unchanged} already in place` : `${unchanged} 项已在目标目录`);
    if (failures) parts.push(en ? `${failures} failed` : `${failures} 项失败`);
    return parts.join(en ? ', ' : '，');
  };

  const confirm = async () => {
    if (disabled || running.current) return;
    running.current = true;
    setProcessed(0);
    setRequestError('');
    const errors = new Map<string, string>();
    let operationId: string | undefined;
    let unchanged = 0;
    let queued = 0;
    let stale = false;
    const record = (id: string, err: unknown) => {
      if (err instanceof ApiError && err.code === 'VERSION_CONFLICT') {
        stale = true;
        errors.set(
          id,
          en ? 'Item changed. Close and select it again.' : '项目已更新，请关闭后重新选择',
        );
      } else if (err instanceof ApiError && err.code === 'NAME_CONFLICT') {
        errors.set(
          id,
          en ? `Name already in use in “${target.name}”.` : `「${target.name}」已有同名项目`,
        );
      } else errors.set(id, formatError(state.locale, err));
    };
    try {
      if (copy) {
        const queue = pending.values();
        let done = 0;
        const worker = async () => {
          for (const file of queue) {
            if (!running.current) return;
            try {
              const result = await api.files.copy(
                file.id,
                { target_parent_id: target.id, ...(keepBoth ? {} : { display_name: file.name }) },
                file.etag,
                background ? 1 : 'auto',
              );
              if ('job_id' in result) queued++;
            } catch (err) {
              record(file.id, err);
            }
            setProcessed(++done);
          }
        };
        await Promise.all([worker(), worker()]);
      } else {
        const result = await api.files.batch({
          operation: 'move',
          items: pending.map(({ id, etag }) => ({ id, etag })),
          target_parent_id: target.id,
          auto_rename: keepBoth,
        });
        operationId = result.operation_id;
        for (const item of result.items) {
          if (item.error) record(item.id, new ApiError(200, item.error));
          else if (!item.changed) unchanged++;
        }
      }
    } catch (err) {
      running.current = false;
      setRequestError(formatError(state.locale, err));
      setProcessed(null);
      return;
    }
    if (!running.current) return;
    const accepted = pending.length - errors.size;
    const completed = accepted - queued;
    if (accepted) {
      set(
        'selectedIds',
        (prev) => new Set([...prev].filter((id) => !selection.selected.has(id) || errors.has(id))),
      );
    }
    if (queued) showQueue();
    if (copy && completed) void refreshUser();
    if (completed || stale) await refreshFiles();
    if (!running.current) return;
    running.current = false;
    if (errors.size) {
      if (operationId)
        notify(summary(completed - unchanged, unchanged, 0, errors.size), operationId, 'error');
      setFailed(errors);
      setSkipped(skipped + unchanged);
      setSubmitted(submitted + queued);
      setProcessed(null);
      return;
    }
    const tasks = submitted + queued;
    if (tasks) notifySubmitted(summary(count - tasks, 0, tasks));
    else notify(summary(completed - unchanged, unchanged, 0), operationId);
    closeModal();
  };

  const title = copy ? (en ? 'Copy' : '复制') : en ? 'Move' : '移动';
  const subject = count === 1 ? selection.files[0].name : en ? `${count} items` : `${count} 项`;
  let action = copy ? (en ? 'Copy here' : '确认复制') : en ? 'Move here' : '确认移动';
  if (busy && copy) action = `${en ? 'Submitting' : '提交中'} ${processed} / ${pending.length}`;
  else if (busy) action = en ? 'Moving…' : '移动中…';
  else if (failed.size) action = en ? 'Retry failed' : '重试失败项';
  else if (requestError) action = en ? 'Retry' : '重试';

  return (
    <div className="space-y-4 p-4 text-[13px] md-text sm:p-6">
      <div className="flex items-center gap-3">
        <h2 className="shrink-0 text-lg font-semibold">{title}</h2>
        <span className="min-w-0 flex-1 truncate md-text-variant" title={subject}>
          {subject}
        </span>
        <button
          type="button"
          data-close-modal
          aria-label={en ? 'Close' : '关闭'}
          disabled={busy}
          onClick={closeModal}
          className="md-btn-text flex h-8 w-8 shrink-0 items-center justify-center rounded-lg disabled:opacity-50"
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <FolderPicker
        value={target.id}
        onChange={(id, name) => setTarget({ id, name })}
        excludeIds={pending.map((file) => file.id)}
        disabled={busy}
      />
      <fieldset
        disabled={busy}
        className="flex min-w-0 flex-wrap items-center justify-between gap-2"
      >
        <legend className="float-left mr-2 md-text-variant">
          {en ? 'If names match' : '遇到同名'}
        </legend>
        <div className="md-container flex rounded-xl p-1">
          {[true, false].map((keep) => (
            <label
              key={String(keep)}
              className={`relative flex min-h-8 cursor-pointer items-center gap-1 rounded-lg px-2 font-medium has-[:focus-visible]:outline sm:px-3 ${keepBoth === keep ? 'md-btn-tonal' : 'md-text-variant'}`}
            >
              <input
                className="absolute inset-0 h-full w-full cursor-pointer opacity-0 disabled:cursor-default"
                type="radio"
                name="conflict-policy"
                checked={keepBoth === keep}
                onChange={() => setKeepBoth(keep)}
              />
              {keepBoth === keep && <Icon name="check" className="h-4 w-4" />}
              {keep ? (en ? 'Keep both' : '保留两者') : en ? 'Report conflicts' : '提示冲突'}
            </label>
          ))}
        </div>
      </fieldset>
      {selection.missing ? (
        <p role="alert" className="text-[var(--rx-red-11)]">
          {en
            ? 'Selection changed. Close and select the items again.'
            : '文件列表已变化，请关闭后重新选择'}
        </p>
      ) : same ? (
        <p role="status" className="md-text-variant">
          {en ? 'Already in this folder. Choose another folder.' : '已在此目录，请选择其他目录'}
        </p>
      ) : null}
      {!busy && (requestError || failed.size > 0) && (
        <div role="alert" className="mp-status-error rounded-xl px-3 py-2">
          {requestError || (
            <>
              <div className="font-semibold">
                {summary(
                  count - skipped - submitted - failed.size,
                  skipped,
                  submitted,
                  failed.size,
                )}
              </div>
              <ul className="mt-1 max-h-28 space-y-1 overflow-y-auto text-[12px] [overflow-wrap:anywhere]">
                {pending.map((file) => (
                  <li key={file.id}>
                    {file.name}
                    {en ? ': ' : '：'}
                    {failed.get(file.id)}
                  </li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-end gap-2">
        {copy && (
          <label className="mr-auto flex min-h-10 cursor-pointer items-center gap-2 font-medium">
            <input
              id="copy-background"
              type="checkbox"
              className="h-4 w-4 accent-[var(--md-primary)]"
              checked={background}
              disabled={busy}
              onChange={(event) => setBackground(event.target.checked)}
            />
            {en ? 'Copy in background' : '后台复制'}
          </label>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          <button
            type="button"
            data-close-modal
            disabled={busy}
            onClick={closeModal}
            className="md-btn-text rounded-[10px] px-4 py-2.5 font-semibold disabled:opacity-50"
          >
            {failed.size || requestError ? (en ? 'Close' : '关闭') : en ? 'Cancel' : '取消'}
          </button>
          <button
            type="button"
            id={copy ? 'confirm-copy-btn' : 'confirm-move-btn'}
            disabled={disabled}
            aria-busy={busy}
            aria-live="polite"
            onClick={() => void confirm()}
            className="md-btn-filled rounded-[10px] px-5 py-2.5 font-semibold tabular-nums disabled:opacity-50"
          >
            {action}
          </button>
        </div>
      </div>
    </div>
  );
}
