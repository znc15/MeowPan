import { useOperationFeedback } from './fileUtils';
import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { ArrowRight, CircleAlert, X } from 'lucide-react';
import { api, type FileBatchResult } from '../../lib/api';
import { formatError } from '../../lib/i18n/errors';
import { getFileMeta } from '../../lib/format';
import { useApp } from '../../lib/store';
import type { FileItem } from '../../lib/types';
import { Tabs } from '../ui/Common';
import { Icon } from '../ui/Icon';
import { renameDraft, type RenameRule } from './batchRename';
import './batchRename.css';
import { isNonChineseLocale } from '../../lib/appearance';

interface Review {
  draft: ReturnType<typeof renameDraft>;
  result?: FileBatchResult;
  error?: string;
}

function itemError(error: FileBatchResult['items'][number]['error'], en: boolean) {
  if (!error) return '';
  switch (error.code) {
    case 'NAME_CONFLICT':
      return en ? 'Name already in use' : '同一目录下已有此名称';
    case 'VERSION_CONFLICT':
      return en ? 'Item changed. Refresh to review.' : '项目已更新，请刷新后核对';
    case 'RESOURCE_NOT_FOUND':
      return en ? 'Item no longer available' : '项目已不存在或无权访问';
    case 'PERMISSION_DENIED':
      return en ? 'Item locked or permission denied' : error.message;
    default:
      return error.message;
  }
}

export function BatchRenameDialog({ files }: { files: FileItem[] }) {
  const { state, set, closeModal, refreshFiles } = useApp();
  const notify = useOperationFeedback();
  const en = isNonChineseLocale(state.locale);
  const [rule, setRule] = useState<RenameRule>({
    mode: 'affix',
    prefix: '',
    suffix: '',
    find: '',
    replacement: '',
    base: '',
    start: '1',
    digits: '2',
  });
  const [review, setReview] = useState<Review>();
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const [refreshed, setRefreshed] = useState(false);
  const preview = useRef<HTMLDivElement>(null);
  const sources = useMemo(() => {
    if (!refreshed) return files;
    const latest = new Map(state.files.map((file) => [file.id, file]));
    return files.map((file) => latest.get(file.id) ?? file);
  }, [files, refreshed, state.files]);
  const draft = useMemo(() => renameDraft(sources, rule, en), [sources, rule, en]);
  const tooMany = files.length > 100;
  const canCheck = !tooMany && draft.changed > 0 && !draft.errors.some(Boolean);

  useEffect(() => {
    if (!canCheck) return;
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(async () => {
      try {
        const result = await api.files.batch(
          { operation: 'rename', items: draft.items, preview: true },
          signal,
        );
        if (!signal.aborted) setReview({ draft, result });
      } catch (err) {
        if (!signal.aborted) setReview({ draft, error: formatError(state.locale, err) });
      }
    }, 300);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [draft, canCheck, attempt, state.locale]);

  const current = review?.draft === draft ? review : undefined;
  const results = current?.result?.items;
  const stale = results?.some((item) => item.error?.code === 'VERSION_CONFLICT');
  const problems = draft.errors.map((message, i) => {
    const item = results?.[i];
    if (refreshed && item?.error?.code === 'VERSION_CONFLICT') {
      if (state.filesError) return en ? 'Refresh failed. Try again.' : '刷新失败，请重试';
      if (!state.files.some((file) => file.id === item.id))
        return en ? 'No longer on this page. Select again.' : '项目已移出当前页，请重新选择';
    }
    return message || itemError(item?.error, en);
  });
  const problemCount = problems.filter(Boolean).length;
  const ready = canCheck && !problemCount && results?.some((item) => item.changed);
  const fieldError = draft.invalidStart
    ? en
      ? 'Use a non-negative whole number.'
      : '起始编号应为非负整数'
    : draft.invalidDigits
      ? en
        ? 'Enter 1 to 255 digits.'
        : '编号位数应为 1 到 255'
      : '';

  function statusText() {
    if (fieldError) return '';
    if (canCheck && !current) return en ? 'Checking…' : '检查中…';
    if (ready) return en ? `${draft.changed} to rename` : `将更改 ${draft.changed} 项`;
    return en ? 'No changes' : '无变化';
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready || busy) return;
    const form = event.currentTarget;
    setBusy(true);
    try {
      const result = await api.files.batch({ operation: 'rename', items: draft.items });
      if (!result.applied) {
        setReview({ draft, result });
        return;
      }
      const count = result.items.filter((item) => item.changed).length;
      if (form.isConnected) {
        set('selectedIds', new Set<string>());
        closeModal();
      }
      void refreshFiles();
      notify(
        en ? `Renamed ${count} item${count === 1 ? '' : 's'}` : `已重命名 ${count} 项`,
        result.operation_id,
      );
    } catch (err) {
      setReview({ draft, error: formatError(state.locale, err) });
    } finally {
      setBusy(false);
    }
  }

  function field(key: Exclude<keyof RenameRule, 'mode'>, label: string, placeholder?: string) {
    const numeric = key === 'start' || key === 'digits';
    const invalid =
      (key === 'start' && draft.invalidStart) || (key === 'digits' && draft.invalidDigits);
    return (
      <label className="mp-field">
        {label}
        <input
          id={`batch-rename-${key}`}
          autoFocus={key === 'prefix'}
          type={numeric ? 'number' : 'text'}
          inputMode={numeric ? 'numeric' : undefined}
          min={key === 'start' ? 0 : key === 'digits' ? 1 : undefined}
          max={key === 'digits' ? 255 : undefined}
          placeholder={placeholder}
          spellCheck={false}
          aria-invalid={invalid}
          aria-describedby={invalid ? 'batch-rename-error' : undefined}
          value={rule[key]}
          onChange={(event) => setRule({ ...rule, [key]: event.target.value })}
        />
      </label>
    );
  }

  return (
    <form
      id="batch-rename-dialog"
      className="mp-popup"
      onSubmit={submit}
      noValidate
      autoComplete="off"
      aria-labelledby="batch-rename-title"
    >
      <header className="mp-split">
        <h2 id="batch-rename-title">{en ? 'Batch rename' : '批量重命名'}</h2>
        <button
          type="button"
          data-close-modal
          disabled={busy}
          className="md-btn-text rounded-full p-2"
          aria-label={en ? 'Close' : '关闭'}
          onClick={closeModal}
        >
          <X size={18} />
        </button>
      </header>
      <fieldset disabled={busy} className="grid min-w-0 gap-3">
        <Tabs<RenameRule['mode']>
          items={{
            affix: en ? 'Prefix / suffix' : '前后缀',
            replace: en ? 'Replace' : '查找替换',
            number: en ? 'Numbering' : '统一编号',
          }}
          current={rule.mode}
          onChange={(mode) => setRule({ ...rule, mode })}
        />
        <div className="mp-rename-fields">
          {rule.mode === 'affix' && (
            <>
              {field('prefix', en ? 'Prefix' : '前缀')}
              {field('suffix', en ? 'Suffix' : '后缀')}
            </>
          )}
          {rule.mode === 'replace' && (
            <>
              {field('find', en ? 'Find' : '查找')}
              {field(
                'replacement',
                en ? 'Replace with' : '替换为',
                en ? 'Leave blank to remove' : '留空即删除',
              )}
            </>
          )}
          {rule.mode === 'number' && (
            <>
              {field('base', en ? 'Base name' : '统一名称', en ? 'Photo-' : '旅行-')}
              {field('start', en ? 'Start' : '起始编号')}
              {field('digits', en ? 'Digits' : '编号位数')}
            </>
          )}
        </div>
        {fieldError && (
          <p id="batch-rename-error" className="mp-rename-error" role="alert">
            {fieldError}
          </p>
        )}
      </fieldset>
      <div
        className="mp-rename-preview mp-scroll"
        ref={preview}
        tabIndex={0}
        role="region"
        aria-label={en ? 'Rename preview' : '重命名预览'}
      >
        <table>
          <thead>
            <tr>
              <th scope="col">
                {en ? 'Original name' : '原名称'} ({files.length})
              </th>
              <th scope="col">{en ? 'New name' : '新名称'}</th>
            </tr>
          </thead>
          <tbody>
            {sources.map((file, index) => {
              const name = draft.items[index].display_name;
              const meta = getFileMeta(file.type);
              return (
                <tr
                  key={file.id}
                  data-rename-row={file.id}
                  data-changed={file.name !== name}
                  data-error={!!problems[index]}
                >
                  <td>
                    <div className="flex items-center gap-2">
                      <Icon name={meta.icon} className={`h-4 w-4 shrink-0 ${meta.text}`} />
                      <span>{file.name}</span>
                    </div>
                  </td>
                  <td>
                    <ArrowRight size={14} aria-hidden="true" />
                    <span>{name}</span>
                    {problems[index] && <div className="mp-rename-error">{problems[index]}</div>}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <footer className="mp-split">
        <div className="mp-row mp-sub" role="status">
          {tooMany ? (
            <span className="mp-rename-error">
              {en ? 'Select up to 100 items.' : '一次最多选择 100 项'}
            </span>
          ) : current?.error ? (
            <>
              <span className="mp-rename-error">{current.error}</span>
              <button
                type="button"
                className="mp-text"
                onClick={() => {
                  setReview(undefined);
                  setAttempt(attempt + 1);
                }}
              >
                {en ? 'Retry' : '重试'}
              </button>
            </>
          ) : problemCount ? (
            <>
              <button
                type="button"
                className="mp-rename-error flex items-center gap-1"
                onClick={() =>
                  preview.current
                    ?.querySelector('[data-error="true"]')
                    ?.scrollIntoView({ block: 'center' })
                }
              >
                <CircleAlert size={15} />
                {en
                  ? `Review ${problemCount} item${problemCount === 1 ? '' : 's'}`
                  : `查看 ${problemCount} 项问题`}
              </button>
              {stale && (
                <button
                  type="button"
                  className="mp-text"
                  disabled={state.loadingFiles}
                  onClick={async () => {
                    await refreshFiles();
                    setRefreshed(true);
                  }}
                >
                  {en ? 'Refresh' : '刷新'}
                </button>
              )}
            </>
          ) : (
            statusText()
          )}
        </div>
        <div className="mp-end">
          <button
            type="button"
            className="mp-text"
            disabled={busy}
            data-close-modal
            onClick={closeModal}
          >
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            id="batch-rename-submit"
            type="submit"
            className="mp-button"
            disabled={!ready || busy}
            aria-busy={busy}
          >
            {busy ? (en ? 'Renaming…' : '重命名中…') : en ? 'Rename' : '重命名'}
          </button>
        </div>
      </footer>
    </form>
  );
}
