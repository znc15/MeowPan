import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Download, Folder, Link2, PencilLine, RefreshCw, UserRound, X } from 'lucide-react';
import CollectionSearch from '../components/ui/CollectionSearch';
import { CollectionError, Notice } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import { apiUrl, query, requestData, requestRaw, type AdminPage } from '../lib/api';
import { formatError } from '../lib/i18n/errors';
import { bytes } from '../lib/resources';
import { useApp } from '../lib/store';
import { useCollectionPage } from '../lib/useCollectionPage';
import './SubmissionInbox.css';
import { isNonChineseLocale } from '../lib/appearance';

type Submission = {
  id: string;
  display_name: string;
  parent_id: string;
  parent_name: string;
  share_id: string;
  submitter_name?: string | null;
  size_bytes: string;
  created_at: string;
  can_approve: boolean;
};
type SubmissionPage = AdminPage<Submission> & { all_total: number };
type Decision = { kind: 'rename'; item: Submission } | { kind: 'reject'; items: Submission[] };
type Failure = { item: Submission; error: string };
const base = '/api/v1/share-submissions';
const endpoint = (id: string) => base + '/' + encodeURIComponent(id);

async function loadPage(params: string, page: number, signal: AbortSignal) {
  const load = (n: number) =>
    requestData<SubmissionPage>(base + query({ page: n, limit: 10 }) + (params && '&' + params), {
      signal,
    });
  const result = await load(page);
  if (result.page > 1 && !result.items.length && result.total_pages < result.page)
    return load(Math.max(1, result.total_pages));
  return result;
}

function splitName(name: string) {
  const dot = name.lastIndexOf('.');
  return dot >= 0 ? [name.slice(0, dot), name.slice(dot)] : [name, ''];
}

function Submitter({ item, en }: { item: Submission; en: boolean }) {
  const name = item.submitter_name?.trim();
  if (!name) return null;
  const label = en ? 'Submitted by ' : '投稿人：';
  return (
    <span className="submission-submitter" title={label + name}>
      <UserRound aria-hidden="true" size={14} className="shrink-0" />
      <span className="sr-only">{label}</span>
      <span className="truncate" data-submission-submitter={item.id}>
        {name}
      </span>
    </span>
  );
}

function SubmissionDetails({ item }: { item: Submission }) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const [stem, extension] = splitName(item.display_name);
  const folder = item.parent_name || (en ? 'Folder deleted' : '目录已删除');
  return (
    <span className="submission-details">
      <span className="submission-name">
        <strong className="flex min-w-0 font-semibold" title={item.display_name}>
          <span className="truncate">{stem || extension}</span>
          {stem && extension && <span className="max-w-[7em] shrink-0 truncate">{extension}</span>}
        </strong>
        <Submitter item={item} en={en} />
      </span>
      <small className="flex min-w-0 items-center gap-1" title={folder}>
        <Folder size={14} className="shrink-0" />
        <span className={item.parent_name ? 'truncate' : 'truncate text-[var(--rx-amber-11)]'}>
          {folder}
        </span>
      </small>
      <small className="flex shrink-0 items-center gap-2 tabular-nums">
        <span>{bytes(item.size_bytes)}</span>
        <time dateTime={item.created_at}>
          {new Date(item.created_at).toLocaleString(locale, {
            dateStyle: 'short',
            timeStyle: 'short',
          })}
        </time>
      </small>
      {!item.can_approve && item.parent_name && (
        <span className="col-span-full text-xs text-[var(--rx-amber-11)]">
          {en ? 'Destination unavailable' : '目标目录不可用'}
        </span>
      )}
    </span>
  );
}

function ReviewDialog({
  decision,
  progress,
  onClose,
  onReview,
}: {
  decision: Decision;
  progress: string;
  onClose: () => void;
  onReview: (items: Submission[], approve: boolean, name?: string) => Promise<string | undefined>;
}) {
  const en = isNonChineseLocale(useApp().state.locale);
  const dialog = useRef<HTMLDialogElement>(null);
  const rename = decision.kind === 'rename';
  const items = rename ? [decision.item] : decision.items;
  const [stem, extension] = splitName(items[0].display_name);
  const [value, setValue] = useState(stem);
  const [error, setError] = useState<string>();
  const input = value.trim();
  const name = input.endsWith(extension) && input !== stem ? input : input + extension;
  const invalid = rename && (!input || name === items[0].display_name);
  const busy = !!progress;
  useLayoutEffect(() => {
    const el = dialog.current!;
    el.showModal();
    el.querySelector('input')?.select();
    return () => el.close();
  }, []);

  return (
    <dialog
      ref={dialog}
      id="submission-dialog"
      aria-labelledby="submission-dialog-title"
      className="md-dialog m-auto w-[min(440px,calc(100%_-_24px))] max-w-none rounded-[var(--md-radius-sheet)] p-0"
      onCancel={(event) => {
        event.preventDefault();
        if (!busy) onClose();
      }}
    >
      <form
        className="mp-popup"
        onSubmit={async (event) => {
          event.preventDefault();
          if (busy || invalid) return;
          if (rename && !extension && name.includes('.')) {
            setError(en ? 'Keep the file name without an extension.' : '请保留无扩展名的格式');
            return;
          }
          setError(await onReview(items, rename, rename ? name : undefined));
        }}
      >
        <h2 id="submission-dialog-title">
          {rename
            ? en
              ? 'Rename and accept'
              : '改名接收'
            : en
              ? `Reject and delete ${items.length === 1 ? 'this file' : `these ${items.length} files`}?`
              : items.length === 1
                ? '拒绝并删除此文件？'
                : `拒绝并删除这 ${items.length} 个文件？`}
        </h2>
        <ul className="grid max-h-[34dvh] gap-2 overflow-y-auto">
          {items.map((item) => (
            <li key={item.id} className="min-w-0">
              <p className="select-text font-medium">{item.display_name}</p>
              <small className="flex items-center gap-2">
                <span className="truncate">
                  {item.parent_name || (en ? 'Folder deleted' : '目标目录已删除')}
                </span>
                <span className="shrink-0">{bytes(item.size_bytes)}</span>
                <Submitter item={item} en={en} />
              </small>
            </li>
          ))}
        </ul>
        {rename && (
          <label className="mp-field">
            {en ? 'New file name' : '新文件名'}
            <span className="flex items-center gap-2">
              <input
                id="submission-name"
                autoComplete="off"
                disabled={busy}
                value={value}
                onChange={(event) => {
                  setValue(event.target.value);
                  setError(undefined);
                }}
                aria-invalid={!!error}
              />
              {extension && name !== input && (
                <span className="max-w-[40%] shrink-0 text-sm">{extension}</span>
              )}
            </span>
          </label>
        )}
        <Notice error={error} />
        <div className="mp-end">
          <button type="button" className="mp-text" disabled={busy} onClick={onClose}>
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="submit"
            id={rename ? 'submission-confirm-rename' : 'submission-confirm-reject'}
            className={rename ? 'mp-button' : 'mp-danger'}
            disabled={busy || invalid}
          >
            {progress ||
              (rename ? (en ? 'Accept' : '接收') : en ? 'Reject and delete' : '拒绝并删除')}
          </button>
        </div>
      </form>
    </dialog>
  );
}

export default function SubmissionInbox() {
  const { state, patch, toast, refreshBootstrap, refreshFiles } = useApp();
  const { locale, submissionShare: share } = state;
  const en = isNonChineseLocale(locale);
  const [search, setSearch] = useState('');
  const [total, setTotal] = useState(0);
  const params = query({ q: search.trim(), share_id: share?.id }).slice(1);
  const { data, error, refresh } = useCollectionPage(state.user.id, params, loadPage, setTotal);
  const [selected, setSelected] = useState(new Set<string>());
  const [decision, setDecision] = useState<Decision>();
  const [failures, setFailures] = useState<Failure[]>([]);
  const [progress, setProgress] = useState('');
  const busy = !!progress;
  const running = useRef(false);
  const batch = useRef<HTMLDialogElement>(null);
  const items = data?.items ?? [];
  const checked = items.filter((item) => selected.has(item.id));
  const eligible = checked.filter((item) => item.can_approve);
  const all = items.length > 0 && checked.length === items.length;
  const download = en ? 'Download' : '下载检查';
  const rename = en ? 'Rename and accept' : '改名接收';
  const accept = en ? 'Accept' : '接收';
  const reject = en ? 'Reject' : '拒绝';
  const keepBoth = en ? 'Keep both if a name matches' : '重名时保留两者';
  const reload = en ? 'Refresh' : '刷新';

  useEffect(
    () => () => {
      running.current = false;
    },
    [],
  );

  function reset() {
    setSelected(new Set());
    setFailures([]);
  }

  async function review(targets: Submission[], approve: boolean, name?: string) {
    if (running.current || !targets.length) return;
    running.current = true;
    if (approve && targets.length > 1) batch.current?.showModal();
    const body = !approve
      ? { approve }
      : name
        ? { approve, display_name: name }
        : { approve, conflict: 'keep_both' };
    const queue = targets.values();
    const failed: Failure[] = [];
    let done = 0;
    const update = () => setProgress(`${en ? 'Processing' : '处理中'} ${done}/${targets.length}`);
    update();
    async function worker() {
      for (const item of queue) {
        if (!running.current) return;
        try {
          await requestRaw<void>(endpoint(item.id), { method: 'POST', body });
        } catch (err) {
          failed.push({ item, error: formatError(locale, err) });
        }
        done++;
        update();
      }
    }

    try {
      await Promise.all([worker(), worker()]);
      batch.current?.close();
      const count = done - failed.length;
      if (count) {
        void refreshBootstrap();
        if (approve) void refreshFiles();
      }
      if (!running.current) return;
      if (name && failed.length) return failed[0].error;
      setDecision(undefined);
      setFailures(failed);
      setSelected(new Set(failed.map(({ item }) => item.id)));
      if (count) {
        const file = targets[0];
        toast(
          approve
            ? en
              ? `Accepted: ${count}`
              : `已接收 ${count} 项`
            : en
              ? `Rejected: ${count}`
              : `已拒绝 ${count} 项`,
          'success',
          approve && targets.length === 1
            ? {
                owner: state.user.id,
                label: en ? 'Show in folder' : '查看文件',
                run: () =>
                  patch({
                    nav: 'files',
                    currentFolderId: file.parent_id,
                    inspectedId: file.id,
                    selectedIds: new Set([file.id]),
                  }),
              }
            : undefined,
        );
      }
      if (failed.length) document.getElementById('content-scroll')?.scrollTo(0, 0);
      await refresh();
    } finally {
      running.current = false;
      setProgress('');
    }
  }

  return (
    <section id="submission-inbox" className="mp-stack" aria-busy={busy || (!data && !error)}>
      <div className="submission-search">
        <CollectionSearch
          label={en ? 'Search files and folders' : '搜索文件名或目录名'}
          value={search}
          disabled={busy}
          onChange={(value) => {
            reset();
            setSearch(value);
          }}
        />
        {share && (
          <button
            type="button"
            id="submission-clear-share"
            className="mp-tonal"
            title={share.name}
            aria-label={en ? `Clear link filter: ${share.name}` : `清除链接筛选：${share.name}`}
            disabled={busy}
            onClick={() => {
              reset();
              patch({ submissionShare: undefined });
            }}
          >
            <Link2 size={16} className="shrink-0" />
            <span className="truncate">{share.name}</span>
            <X size={16} className="shrink-0" />
          </button>
        )}
        <button
          type="button"
          className="mp-text"
          id="submission-refresh"
          title={reload}
          aria-label={reload}
          disabled={busy || !data}
          onClick={() => {
            reset();
            void refresh(data?.page);
          }}
        >
          <RefreshCw size={16} />
          <span>{reload}</span>
        </button>
      </div>
      {failures.length > 0 && (
        <div role="alert" className="mp-status-error rounded-xl p-3">
          <strong>{en ? `Failed: ${failures.length}` : `${failures.length} 项处理失败`}</strong>
          <ul className="max-h-36 overflow-y-auto text-xs leading-5">
            {failures.map(({ item, error }) => (
              <li key={item.id} data-submission-error={item.id}>
                <span className="inline-flex max-w-full items-center gap-2 align-bottom">
                  <span className="truncate" title={item.display_name}>
                    {item.display_name}
                  </span>
                  <Submitter item={item} en={en} />
                </span>
                {item.parent_name && ' / ' + item.parent_name}
                {en ? ': ' : '：'}
                {error}
              </li>
            ))}
          </ul>
        </div>
      )}
      {error ? (
        <CollectionError error={en ? 'Could not load submissions.' : error} retry={refresh} />
      ) : !data ? (
        <Spinner />
      ) : !items.length ? (
        <div className="mp-empty">
          {params && total
            ? en
              ? 'No matching submissions'
              : '没有匹配的投稿'
            : en
              ? 'No pending submissions'
              : '暂无待审核的投稿'}
        </div>
      ) : (
        <div>
          <div className="submission-selection">
            <label className="flex min-h-10 cursor-pointer items-center gap-3">
              <input
                id="submission-select-all"
                type="checkbox"
                checked={all}
                ref={(el) => {
                  if (el) el.indeterminate = !!checked.length && !all;
                }}
                aria-label={en ? 'Select this page' : '全选本页'}
                disabled={busy}
                onChange={() => setSelected(new Set(all ? [] : items.map((item) => item.id)))}
              />
              <span className="mp-sub">
                {checked.length
                  ? en
                    ? `${checked.length} selected`
                    : `已选 ${checked.length} 项`
                  : en
                    ? 'Select page'
                    : '全选本页'}
              </span>
            </label>
            {busy ? (
              <span role="status" className="mp-sub">
                {progress}
              </span>
            ) : checked.length ? (
              <div className="flex items-center gap-1">
                <button
                  id="submission-reject-selected"
                  type="button"
                  className="mp-text"
                  onClick={() => setDecision({ kind: 'reject', items: checked })}
                >
                  {reject} {checked.length}
                </button>
                <button
                  id="submission-accept-selected"
                  type="button"
                  title={keepBoth}
                  className="mp-button"
                  disabled={!eligible.length}
                  onClick={() => void review(eligible, true)}
                >
                  {accept} {eligible.length}
                </button>
              </div>
            ) : (
              <span className="mp-sub">
                {params
                  ? en
                    ? `${data.total} of ${total} pending`
                    : `匹配 ${data.total} 项 / 待审核 ${total} 项`
                  : en
                    ? `${data.total} pending`
                    : `待审核 ${data.total} 项`}
              </span>
            )}
          </div>
          <ul>
            {items.map((item) => (
              <li key={item.id} data-submission-id={item.id} className="submission-row">
                <label className="flex min-w-0 cursor-pointer items-center gap-3">
                  <input
                    type="checkbox"
                    aria-label={[item.display_name, item.submitter_name?.trim()]
                      .filter(Boolean)
                      .join(' / ')}
                    checked={selected.has(item.id)}
                    disabled={busy}
                    onChange={(event) => {
                      const next = new Set(selected);
                      if (event.target.checked) next.add(item.id);
                      else next.delete(item.id);
                      setSelected(next);
                    }}
                  />
                  <SubmissionDetails item={item} />
                </label>
                <div className="submission-actions">
                  {state.features.download_enabled && (
                    <a
                      className="mp-text"
                      href={apiUrl(endpoint(item.id))}
                      download={item.display_name}
                      data-submission-download={item.id}
                      title={download}
                      aria-label={download}
                    >
                      <Download size={17} />
                    </a>
                  )}
                  <button
                    type="button"
                    data-submission-rename={item.id}
                    className="mp-text"
                    title={rename}
                    aria-label={rename}
                    disabled={busy || !item.can_approve}
                    onClick={() => setDecision({ kind: 'rename', item })}
                  >
                    <PencilLine size={17} />
                  </button>
                  <button
                    type="button"
                    data-submission-reject={item.id}
                    className="mp-text"
                    disabled={busy}
                    onClick={() => setDecision({ kind: 'reject', items: [item] })}
                  >
                    {reject}
                  </button>
                  <button
                    type="button"
                    data-submission-accept={item.id}
                    className="mp-tonal"
                    title={keepBoth}
                    disabled={busy || !item.can_approve}
                    onClick={() => void review([item], true)}
                  >
                    {accept}
                  </button>
                </div>
              </li>
            ))}
          </ul>
          <Pagination
            page={data.page}
            pages={data.total_pages}
            disabled={busy}
            onChange={(page) => {
              reset();
              document.getElementById('content-scroll')?.scrollTo(0, 0);
              void refresh(page);
            }}
          />
        </div>
      )}
      <dialog
        ref={batch}
        id="submission-batch-progress"
        aria-label={en ? 'Accepting files' : '正在接收文件'}
        className="md-dialog m-auto rounded-[var(--md-radius-card)] px-6 py-4 md-text"
        onCancel={(event) => event.preventDefault()}
      >
        <span role="status">{progress}</span>
      </dialog>
      {decision && (
        <ReviewDialog
          decision={decision}
          progress={progress}
          onClose={() => setDecision(undefined)}
          onReview={review}
        />
      )}
    </section>
  );
}
