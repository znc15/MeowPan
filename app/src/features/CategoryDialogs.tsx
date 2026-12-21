import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Check, Plus, Tag } from 'lucide-react';
import Pagination from '../components/ui/Pagination';
import { ListSkeleton } from '../components/ui/Skeleton';
import { Popup, Notice } from '../components/ui/Common';
import { Icon } from '../components/ui/Icon';
import { useApp } from '../lib/store';
import { isNonChineseLocale } from '../lib/appearance';
import { saveCategory, deleteCategory, classify, type Category } from '../lib/categories';
import { browseFiles, emptyFileFilters } from '../lib/browse';
import { formatApiErrorMessage } from '../lib/api';
import { useAction } from '../lib/resources';

function useLibrary() {
  const { state, goNav, patch, closeModal } = useApp();
  function open(category: Category) {
    goNav('files');
    patch({ ...emptyFileFilters, category, currentFolderId: 'root' });
    if (document.querySelector('#modal-root:not(.hidden)')) closeModal();
  }
  return { open, en: isNonChineseLocale(state.locale) };
}

export function CategoryEditor({
  category,
  ids = [],
  remove = false,
}: {
  category?: Category;
  ids?: string[];
  remove?: boolean;
}) {
  const { categories, state, patch, refreshFiles, closeModal, toast } = useApp();
  const { en, open } = useLibrary();
  const action = useAction();
  const [name, setName] = useState(category?.name ?? '');
  const trimmed = name.trim();
  const duplicate = categories.items.some(
    (c) => c.id !== category?.id && c.name.toLowerCase() === trimmed.toLowerCase(),
  );
  const label = remove
    ? en
      ? 'Delete category'
      : '删除分类'
    : category
      ? en
        ? 'Rename category'
        : '重命名分类'
      : en
        ? 'New category'
        : '新建分类';
  function submit(event: FormEvent) {
    event.preventDefault();
    void action.run(async () => {
      if (remove && category) {
        await deleteCategory(category.id);
        if (state.category?.id === category.id) patch({ currentFolderId: 'root' });
        closeModal();
      } else {
        const result = await saveCategory(trimmed, category?.id);
        if (category) {
          if (state.category?.id === category.id) patch({ category: result });
          closeModal();
        } else if (ids.length) {
          closeModal();
          try {
            await classify(result.id, ids);
            await refreshFiles();
            toast(en ? 'Added to ' + result.name : '已加入「' + result.name + '」', 'success');
          } catch (e) {
            toast(
              (en ? 'Category created. Could not add items: ' : '分类已创建，加入失败：') +
                formatApiErrorMessage(e),
              'error',
            );
          }
        } else open(result);
      }
      await categories.refresh();
    }, '');
  }
  return (
    <Popup title={label}>
      <form className="mp-stack" onSubmit={submit}>
        {remove ? (
          <p>
            {en
              ? 'Delete “' + category?.name + '”? Files will stay in place.'
              : '删除「' + category?.name + '」？分类中的文件会保留在原位置。'}
          </p>
        ) : (
          <label className="mp-field">
            {en ? 'Name' : '分类名称'}
            <input
              id="category-name"
              autoFocus
              required
              maxLength={32}
              autoComplete="off"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </label>
        )}
        <Notice
          error={
            duplicate && !remove
              ? en
                ? 'That name is already in use'
                : '已有同名分类'
              : action.error
          }
        />
        <div className="mp-end">
          <button type="button" className="mp-text" onClick={closeModal}>
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="submit"
            className={remove ? 'mp-danger' : 'mp-button'}
            disabled={
              action.busy || (!remove && (!trimmed || duplicate || trimmed === category?.name))
            }
          >
            {remove
              ? en
                ? 'Delete'
                : '删除'
              : category
                ? en
                  ? 'Save'
                  : '保存'
                : ids.length
                  ? en
                    ? 'Create and add'
                    : '创建并加入'
                  : en
                    ? 'Create'
                    : '创建'}
          </button>
        </div>
      </form>
    </Popup>
  );
}

export function ClassifyDialog({ ids }: { ids: string[] }) {
  const { state, categories, openModal, closeModal, refreshFiles, toast } = useApp();
  const en = isNonChineseLocale(state.locale);
  const a = useAction();
  return (
    <Popup title={en ? 'Manage categories' : '管理分类'}>
      <div className="mp-scroll max-h-[50dvh] overflow-y-auto">
        {categories.items.map((c) => {
          const included = ids.filter((id) =>
            state.filePage?.category_ids?.[id]?.includes(c.id),
          ).length;
          const all = included === ids.length;
          return (
            <div key={c.id} className="flex min-h-12 items-center gap-3 py-1">
              {all ? (
                <Check className="md-text-primary shrink-0" size={17} />
              ) : (
                <Tag className="md-text-variant shrink-0" size={17} />
              )}
              <span className="min-w-0 flex-1 truncate" title={c.name}>
                {c.name}
              </span>
              {included > 0 && !all && (
                <span className="text-xs md-text-variant">
                  {included}/{ids.length}
                </span>
              )}
              <button
                type="button"
                className="mp-text"
                disabled={a.busy}
                data-remove-category={all ? c.id : undefined}
                onClick={() =>
                  void a.run(async () => {
                    await classify(c.id, ids, all ? 'remove' : 'add');
                    closeModal();
                    toast(
                      en
                        ? (all ? 'Removed from ' : 'Added to ') + c.name
                        : (all ? '已移出「' : '已加入「') + c.name + '」',
                      'success',
                    );
                    await Promise.all([categories.refresh(), refreshFiles()]);
                  }, '')
                }
              >
                {all ? (en ? 'Remove' : '移出') : en ? 'Add' : '加入'}
              </button>
            </div>
          );
        })}
        <button
          className="mp-text w-full justify-start"
          type="button"
          disabled={a.busy}
          onClick={() => openModal(<CategoryEditor ids={ids} />)}
        >
          <Plus size={16} />
          {en ? 'New category' : '新建分类'}
        </button>
      </div>
      <Notice error={a.error || categories.error} />
    </Popup>
  );
}

export function PickCategoryItems({ category }: { category: Category }) {
  const { state, categories, closeModal, refreshFiles } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [ids, setIds] = useState<Set<string>>(new Set());
  const pageSize = 25;
  const [query, setQuery] = useState({ text: '', page: 1 });
  const [result, setResult] = useState<Awaited<ReturnType<typeof browseFiles>>>();
  const [error, setError] = useState('');
  const list = useRef<HTMLDivElement>(null);
  const action = useAction();
  function search(next: typeof query) {
    setQuery(next);
    setError('');
    setResult(undefined);
  }
  useEffect(() => {
    const controller = new AbortController();
    const timer = setTimeout(
      () => {
        const params = new URLSearchParams({
          scope: 'all',
          q: query.text.trim(),
          limit: String(pageSize),
          page: String(query.page),
        });
        void browseFiles(params, controller.signal).then(
          (res) => {
            if (controller.signal.aborted) return;
            setResult(res);
            list.current?.scrollTo(0, 0);
          },
          (e) => {
            if (!controller.signal.aborted) setError(formatApiErrorMessage(e));
          },
        );
      },
      query.text && query.page === 1 ? 180 : 0,
    );
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [query]);
  const page = result?.page;
  return (
    <Popup title={en ? 'Add to ' + category.name : '添加到「' + category.name + '」'}>
      <label className="mp-field">
        <input
          autoFocus
          type="search"
          placeholder={en ? 'Search all files' : '搜索网盘文件'}
          aria-label={en ? 'Search all files' : '搜索网盘文件'}
          value={query.text}
          onChange={(e) => search({ text: e.target.value, page: 1 })}
        />
      </label>
      <div ref={list} className="mp-scroll max-h-[42dvh] min-h-24 overflow-y-auto">
        {error ? (
          <Notice error={error} />
        ) : !result ? (
          <ListSkeleton rows={4} />
        ) : result.data.length === 0 ? (
          <span>{en ? 'No files found' : '没有找到文件'}</span>
        ) : (
          result.data.map((item) => {
            const included = !!page?.category_ids?.[item.id]?.includes(category.id);
            const disabled = included || action.busy || (!ids.has(item.id) && ids.size >= 100);
            const parent = page?.parents[item.parent_id]?.name;
            return (
              <label
                key={item.id}
                className={
                  'flex items-center gap-3 rounded-[10px] px-2 py-2 text-[13px] ' +
                  (disabled
                    ? 'opacity-60'
                    : 'cursor-pointer hover:bg-[var(--md-surface-container-high)]')
                }
              >
                <input
                  type="checkbox"
                  disabled={disabled}
                  checked={included || ids.has(item.id)}
                  className="h-4 w-4 shrink-0 accent-[var(--md-primary)]"
                  onChange={() => {
                    const next = new Set(ids);
                    if (next.has(item.id)) next.delete(item.id);
                    else next.add(item.id);
                    setIds(next);
                  }}
                />
                <Icon
                  name={item.kind === 'folder' ? 'folder' : 'file'}
                  className="h-[18px] w-[18px] shrink-0 md-text-variant"
                />
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium" title={item.display_name}>
                    {item.display_name}
                  </span>
                  {parent && (
                    <span className="block truncate text-xs md-text-variant">{parent}</span>
                  )}
                </span>
                {included && <span className="text-xs">{en ? 'Added' : '已加入'}</span>}
              </label>
            );
          })
        )}
      </div>
      <Notice error={action.error} />
      {page && (
        <Pagination
          page={Math.floor(page.offset / pageSize) + 1}
          pages={Math.ceil(page.total / pageSize)}
          onChange={(n) => search({ ...query, page: n })}
        />
      )}
      <div className="mp-end">
        <button
          disabled={action.busy || !ids.size}
          type="button"
          className="mp-button"
          onClick={() =>
            void action.run(
              async () => {
                await classify(category.id, [...ids]);
                closeModal();
                await Promise.all([categories.refresh(), refreshFiles()]);
              },
              en ? 'Added to ' + category.name : '已加入「' + category.name + '」',
            )
          }
        >
          {en ? 'Add' : '添加'}
          {ids.size ? ' (' + ids.size + ')' : ''}
        </button>
      </div>
    </Popup>
  );
}
