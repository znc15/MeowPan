import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import CollectionSearch from '../components/ui/CollectionSearch';
import { Icon } from '../components/ui/Icon';
import Pagination from '../components/ui/Pagination';
import Spinner from '../components/ui/Spinner';
import type { NodeDTO } from '../lib/api';
import { browseFiles, folderPageSize, folderPath, type BrowsePage } from '../lib/browse';
import { getFileMeta } from '../lib/format';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import type { FileItem } from '../lib/types';
import { isNonChineseLocale } from '../lib/appearance';

export const collectionLimit = 100;
export type Member = Pick<FileItem, 'id' | 'name' | 'type'> & { path?: string };

export function member(
  item: NodeDTO | FileItem,
  parents: BrowsePage['parents'] | undefined,
  en: boolean,
): Member {
  const parent = ('parent_id' in item ? item.parent_id : item.parentId) || 'root';
  const path =
    parent === 'root' || parents?.[parent]
      ? folderPath(parent, parents ? { parents } : null)
          .map((part, i) => (i === 0 && en ? 'My files' : part.name))
          .join(' / ')
      : undefined;
  return 'display_name' in item
    ? {
        id: item.id,
        name: item.display_name,
        type: item.kind === 'folder' ? 'folder' : item.file_type,
        path,
      }
    : { id: item.id, name: item.name, type: item.type, path };
}

export function MemberLabel({ item, showPath }: { item: Member; showPath?: boolean }) {
  const meta = getFileMeta(item.type);
  return (
    <>
      <Icon name={meta.icon} className={'h-5 w-5 shrink-0 ' + meta.text} />
      <span className="min-w-0 flex-1 text-left">
        <span className="block truncate" title={item.name}>
          {item.name}
        </span>
        {showPath && item.path && (
          <span className="block text-[12px] md-text-variant">{item.path}</span>
        )}
      </span>
    </>
  );
}

interface Position {
  parent: string;
  name: string;
  search: string;
  page: number;
}

export default function ShareCollectionPicker({
  items,
  cancel,
  apply,
}: {
  items: Member[];
  cancel: () => void;
  apply: (next: Member[]) => void;
}) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const home = { parent: 'root', name: en ? 'My files' : '我的文件', search: '', page: 1 };
  const [request, setRequest] = useState<Position>(home);
  const [history, setHistory] = useState<Position[]>([]);
  const [result, setResult] = useState<{
    request: Position;
    data?: Awaited<ReturnType<typeof browseFiles>>;
    error?: string;
  }>();
  const [selected, setSelected] = useState(() => new Map(items.map((item) => [item.id, item])));
  const picker = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    const panel = picker.current;
    if (!panel?.contains(document.activeElement) || document.activeElement?.matches(':disabled'))
      panel?.focus();
  }, [request]);

  const q = request.search.trim();
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const params = new URLSearchParams({
      ...(q ? { scope: 'all', q } : { scope: 'folder', parent_id: request.parent }),
      page: String(request.page),
      limit: String(folderPageSize),
      sort_by: 'name',
      sort_dir: 'asc',
    });
    const timer = window.setTimeout(
      () => {
        void browseFiles(params, signal).then(
          (data) => {
            if (!signal.aborted) setResult({ request, data });
          },
          (err) => {
            if (!signal.aborted) setResult({ request, error: formatError(locale, err) });
          },
        );
      },
      q ? 220 : 0,
    );
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [request, q, locale]);

  const current = request === result?.request ? result : undefined;
  const page = current?.data?.page;
  const pagination =
    result?.request.parent === request.parent && result.request.search === request.search
      ? result.data?.page
      : undefined;
  const full = selected.size >= collectionLimit;
  const back = () => {
    setRequest(history.at(-1) ?? home);
    setHistory(history.slice(0, -1));
  };
  const toggle = (item: Member) => {
    const next = new Map(selected);
    if (next.has(item.id)) next.delete(item.id);
    else if (!full) next.set(item.id, item);
    setSelected(next);
  };

  return (
    <section
      id="share-collection-picker"
      ref={picker}
      tabIndex={-1}
      aria-labelledby="share-picker-title"
      className="mp-share-dialog outline-none"
      onKeyDown={(e) => {
        if (e.key === 'Escape' && !e.nativeEvent.isComposing) {
          e.preventDefault();
          cancel();
        }
      }}
    >
      <header className="flex items-center justify-between gap-2">
        <h2 id="share-picker-title" className="text-lg font-semibold">
          {en ? 'Add to collection' : '添加到合集'}
        </h2>
        <span className="text-[12px] tabular-nums md-text-variant" aria-live="polite">
          {en ? 'Selected' : '已选'} {selected.size} / {collectionLimit}
        </span>
      </header>
      <div>
        <CollectionSearch
          label={en ? 'Search all files and folders' : '全盘搜索文件和文件夹'}
          value={request.search}
          onChange={(search) => setRequest({ ...request, search, page: 1 })}
        />
      </div>
      <div className="flex min-h-10 items-center gap-2 mp-hairline-b">
        {q ? (
          <span className="md-text-variant">{en ? 'Search results' : '搜索结果'}</span>
        ) : (
          <>
            {!!history.length && (
              <button
                type="button"
                className="md-btn-text grid h-9 w-9 shrink-0 place-items-center rounded-full"
                onClick={back}
                aria-label={en ? 'Back' : '返回'}
              >
                <Icon name="arrow-left" className="h-4 w-4" />
              </button>
            )}
            <span className="min-w-0 flex-1 truncate font-medium" title={request.name}>
              {request.name}
            </span>
            {!!history.length && (
              <button
                type="button"
                className="md-btn-text h-9 shrink-0 rounded-lg px-2 text-[12px]"
                onClick={() => {
                  setHistory([]);
                  setRequest(home);
                }}
              >
                {home.name}
              </button>
            )}
          </>
        )}
      </div>
      <div className="mp-share-browser" aria-busy={!current} key={JSON.stringify(request)}>
        {!current ? (
          <Spinner />
        ) : current.error ? (
          <div
            role="alert"
            className="mp-status-error flex items-center justify-between gap-2 rounded-lg p-3 text-[12px]"
          >
            {current.error}
            <button
              type="button"
              className="shrink-0 underline"
              onClick={() => setRequest({ ...request })}
            >
              {en ? 'Retry' : '重试'}
            </button>
          </div>
        ) : current.data?.data.length ? (
          current.data.data.map((node) => {
            const item = member(node, page?.parents, en);
            const checked = selected.has(item.id);
            const disabled = full && !checked;
            const folder = item.type === 'folder';
            return (
              <div key={item.id} className="mp-share-option">
                <label className="grid h-11 w-10 shrink-0 cursor-pointer place-items-center">
                  <input
                    type="checkbox"
                    className="md-checkbox disabled:cursor-default disabled:opacity-40"
                    aria-label={q && item.path ? item.name + ' (' + item.path + ')' : item.name}
                    data-collection-pick={item.id}
                    checked={checked}
                    disabled={disabled}
                    onChange={() => toggle(item)}
                  />
                </label>
                <button
                  type="button"
                  className="flex min-h-11 min-w-0 flex-1 items-center gap-2 py-1 pr-2 disabled:opacity-50"
                  data-collection-open={folder ? item.id : undefined}
                  aria-label={folder ? (en ? 'Open ' : '打开 ') + item.name : undefined}
                  disabled={!folder && disabled}
                  onClick={() => {
                    if (!folder) return toggle(item);
                    setHistory([...history, request]);
                    setRequest({ parent: item.id, name: item.name, search: '', page: 1 });
                  }}
                >
                  <MemberLabel item={item} showPath={!!q} />
                  {folder && (
                    <Icon name="chevron-right" className="h-4 w-4 shrink-0 md-text-variant" />
                  )}
                </button>
              </div>
            );
          })
        ) : (
          <p className="py-8 text-center md-text-variant">
            {q
              ? en
                ? 'No results'
                : '没有匹配的文件或文件夹'
              : en
                ? 'Empty folder'
                : '文件夹为空'}
          </p>
        )}
      </div>
      {pagination && (
        <Pagination
          disabled={!current}
          page={Math.floor(pagination.offset / folderPageSize) + 1}
          pages={Math.ceil(pagination.total / folderPageSize)}
          onChange={(n) => setRequest({ ...request, page: n })}
        />
      )}
      <footer className="flex justify-end gap-2">
        <button
          type="button"
          className="md-btn-text rounded-[10px] px-4 py-2 font-semibold"
          onClick={cancel}
        >
          {en ? 'Cancel' : '取消'}
        </button>
        <button
          type="button"
          id="share-collection-apply"
          className="md-btn-filled rounded-[10px] px-5 py-2 font-semibold disabled:opacity-50"
          disabled={!selected.size || selected.size > collectionLimit}
          onClick={() => apply([...selected.values()])}
        >
          {en ? 'Done' : '完成'}
        </button>
      </footer>
    </section>
  );
}
