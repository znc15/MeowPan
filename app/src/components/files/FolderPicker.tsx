import Pagination from '../ui/Pagination';
import Spinner from '../ui/Spinner';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { folderPageSize, folderPath, listChildFolders } from '../../lib/browse';
import { formatError } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import { Icon } from '../ui/Icon';
import { isNonChineseLocale } from '../../lib/appearance';

interface FolderPickerProps {
  value: string;
  onChange: (id: string, name: string) => void;
  excludeIds?: readonly string[];
  disabled?: boolean;
  name?: string;
}

type FolderResult = Awaited<ReturnType<typeof listChildFolders>>;

export default function FolderPicker({
  value,
  onChange,
  excludeIds = [],
  disabled,
  name,
}: FolderPickerProps) {
  const { locale, filePage } = useApp().state;
  const en = isNonChineseLocale(locale);
  const crumbs = useRef<HTMLDivElement>(null);
  const [request, setRequest] = useState(() => ({
    parent: value,
    page: 1,
    path: folderPath(value, filePage),
  }));
  const [result, setResult] = useState<{
    request: typeof request;
    data?: FolderResult;
    error?: string;
  }>();
  if (request.parent !== value)
    setRequest({ parent: value, page: 1, path: folderPath(value, filePage) });
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    void listChildFolders(request.parent, request.page, signal).then(
      (data) => {
        if (!signal.aborted) setResult({ request, data });
      },
      (err) => {
        if (!signal.aborted) setResult({ request, error: formatError(locale, err) });
      },
    );
    return () => controller.abort();
  }, [request, locale]);
  const current = result?.request === request ? result : undefined;
  const page = current?.data?.page;
  const path = (page ? folderPath(value, page) : request.path).map((folder, i) =>
    i === 0 ? { id: 'root', name: en ? 'My files' : '我的文件' } : folder,
  );
  useLayoutEffect(() => {
    if (crumbs.current) crumbs.current.scrollLeft = crumbs.current.scrollWidth;
  }, [value, page]);
  const choose = (next: typeof path) => {
    const folder = next[next.length - 1];
    setRequest({ parent: folder.id, page: 1, path: next });
    onChange(folder.id, folder.name);
  };
  const excluded = new Set(excludeIds);
  const blocked = path.some((p) => excluded.has(p.id));
  const options = current?.data?.data.filter((f) => !excluded.has(f.id)) ?? [];
  return (
    <fieldset
      aria-label={en ? 'Select folder' : '选择目录'}
      disabled={disabled}
      className="mp-hairline min-w-0 rounded-2xl bg-[var(--md-surface-sheet)] p-2 text-[13px] md-text"
    >
      {name && <input type="hidden" name={name} value={value} />}
      <div ref={crumbs} className="flex items-center overflow-x-auto pb-1.5 mp-hairline-b">
        {path.map((folder, i) => (
          <button
            type="button"
            className="md-btn-text flex max-w-[80%] shrink-0 items-center gap-1 rounded-lg px-1.5 py-2 font-medium aria-[current=location]:font-semibold aria-[current=location]:text-[var(--md-primary)]"
            key={folder.id}
            disabled={value === folder.id}
            aria-current={value === folder.id ? 'location' : undefined}
            title={folder.name}
            onClick={() => choose(path.slice(0, i + 1))}
          >
            <Icon name={i ? 'chevron-right' : 'hard-drive'} className="h-4 w-4 shrink-0" />
            <span className="truncate">{folder.name}</span>
          </button>
        ))}
      </div>
      <div
        key={value + request.page}
        className="max-h-40 overflow-y-auto pt-1"
        aria-busy={!current}
      >
        {!current ? (
          <Spinner />
        ) : current.error ? (
          <div
            role="alert"
            className="mp-status-error flex items-center justify-between gap-2 rounded-lg p-2 text-[12px]"
          >
            <span>{current.error}</span>
            <button
              type="button"
              className="shrink-0 underline"
              onClick={() => setRequest({ ...request })}
            >
              {en ? 'Retry' : '重试'}
            </button>
          </div>
        ) : blocked ? (
          <div role="alert" className="p-2 text-[12px] text-[var(--rx-red-11)]">
            {en ? 'Select another folder' : '请选择其他目录'}
          </div>
        ) : options.length ? (
          options.map((f) => (
            <button
              type="button"
              key={f.id}
              title={f.display_name}
              className="move-opt md-btn-text flex w-full items-center gap-2 rounded-lg px-2 py-2.5 text-left"
              onClick={() => choose([...path, { id: f.id, name: f.display_name }])}
            >
              <Icon name="folder" className="h-4 w-4 shrink-0 text-[var(--rx-amber-11)]" />
              <span className="min-w-0 flex-1 truncate">{f.display_name}</span>
              <Icon name="chevron-right" className="h-4 w-4 shrink-0 md-text-variant" />
            </button>
          ))
        ) : (
          <p className="px-2 py-4 text-center text-[12px] md-text-variant">
            {en ? 'No subfolders' : '没有可选的子目录'}
          </p>
        )}
      </div>
      {page && (
        <Pagination
          page={Math.floor(page.offset / folderPageSize) + 1}
          pages={Math.ceil(page.total / folderPageSize)}
          onChange={(n) => setRequest({ parent: value, page: n, path })}
        />
      )}
    </fieldset>
  );
}
