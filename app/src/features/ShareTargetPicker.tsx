import { useEffect, useState } from 'react';
import { ArrowLeft, ChevronRight, File, Folder } from 'lucide-react';
import CollectionSearch from '../components/ui/CollectionSearch';
import { Readout } from '../components/ui/Common';
import Pagination from '../components/ui/Pagination';
import { query, requestData, type AdminPage } from '../lib/api';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import { isNonChineseLocale } from '../lib/appearance';

export interface Target {
  id: string;
  display_name: string;
  kind: 'file' | 'folder';
}

interface Position {
  folder: Target;
  page: number;
  search: string;
}

export default function ShareTargetPicker({
  path,
  root,
  choose,
  cancel,
}: {
  path: string;
  root: Target;
  choose: (target: Target) => void;
  cancel: () => void;
}) {
  const { locale } = useApp().state;
  const en = isNonChineseLocale(locale);
  const [trail, setTrail] = useState<Position[]>([{ folder: root, page: 1, search: '' }]);
  const current = trail[trail.length - 1];
  const { folder, page, search } = current;
  const ancestors = trail.slice(0, -1);
  const update = (changes: Partial<Position>) =>
    setTrail([...ancestors, { ...current, ...changes }]);
  const [result, setResult] = useState<{
    position: Position;
    data?: AdminPage<Target>;
    error?: unknown;
  }>();
  const q = search.trim();
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const url = path + query({ parent_id: folder.id, page, limit: 10, q });
    const timer = window.setTimeout(
      () => {
        void requestData<AdminPage<Target>>(url, { signal }).then(
          (data) => {
            if (!signal.aborted) setResult({ position: current, data });
          },
          (error) => {
            if (!signal.aborted) setResult({ position: current, error });
          },
        );
      },
      q && page === 1 ? 220 : 0,
    );
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [path, current, folder.id, page, q]);

  const source = current === result?.position ? result : undefined;
  const back = en ? 'Back to parent folder' : '返回上级目录';
  return (
    <section
      id="share-target-picker"
      className="mp-stack"
      onKeyDown={(e) => {
        if (e.key === 'Escape' && !e.nativeEvent.isComposing) {
          e.preventDefault();
          cancel();
        }
      }}
    >
      <div className="flex min-w-0 items-center gap-2">
        {ancestors.length > 0 && (
          <button
            type="button"
            id="share-target-back"
            className="mp-text shrink-0"
            onClick={() => setTrail(ancestors)}
            aria-label={back}
            title={back}
          >
            <ArrowLeft size={18} />
          </button>
        )}
        <strong className="truncate" title={folder.display_name}>
          {folder.display_name}
        </strong>
      </div>
      <CollectionSearch
        label={en ? 'Search this folder' : '搜索当前目录'}
        value={search}
        onChange={(value) => update({ search: value, page: 1 })}
      />
      <Readout
        source={{
          data: source?.data,
          error: source?.error ? formatError(locale, source.error) : undefined,
          reload: () => update({}),
        }}
      >
        {(data) => (
          <>
            <div className="mp-access-targets mp-scroll">
              {data.items.length === 0 && (
                <div className="mp-empty">
                  {q ? (en ? 'No matches' : '未找到匹配项') : en ? 'Empty folder' : '空目录'}
                </div>
              )}
              {data.items.map((item) => (
                <button
                  key={item.id}
                  data-share-target={item.id}
                  type="button"
                  title={item.display_name}
                  className="mp-text w-full"
                  onClick={() =>
                    item.kind === 'folder'
                      ? setTrail([...trail, { folder: item, page: 1, search: '' }])
                      : choose(item)
                  }
                >
                  {item.kind === 'folder' ? <Folder size={18} /> : <File size={18} />}
                  <span className="min-w-0 flex-1 truncate text-left md-text">
                    {item.display_name}
                  </span>
                  {item.kind === 'folder' && <ChevronRight size={16} className="md-text-variant" />}
                </button>
              ))}
            </div>
            <Pagination
              page={data.page}
              pages={data.total_pages}
              total={data.total}
              onChange={(next) => update({ page: next })}
            />
          </>
        )}
      </Readout>
      <div className="mp-end">
        <button type="button" className="mp-text" onClick={cancel}>
          {en ? 'Cancel' : '取消'}
        </button>
        <button
          type="button"
          className="mp-tonal"
          id="share-target-choose"
          onClick={() => choose(folder)}
        >
          {en ? 'Select this folder' : '选择此目录'}
        </button>
      </div>
    </section>
  );
}
