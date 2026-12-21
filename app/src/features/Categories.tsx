import { lazy, Suspense, useState } from 'react';
import { ChevronDown, Ellipsis, Layers, Plus, Tag } from 'lucide-react';
import { useApp } from '../lib/store';
import { isNonChineseLocale, pickLocale } from '../lib/appearance';
import { messages } from '../lib/i18n';
import { classify, type Category } from '../lib/categories';
import { emptyFileFilters } from '../lib/browse';
import { formatApiErrorMessage } from '../lib/api';
import { prefetchProps } from '../lib/prefetch';
import { workspaceLoaders } from '../lib/routeLoaders';
import { Popup } from '../components/ui/Common';
import { DialogSkeleton } from '../components/ui/Skeleton';
import { Icon } from '../components/ui/Icon';
import { dragType } from '../components/files/BrowseItems';

const LazyCategoryEditor = lazy(() =>
  import('./CategoryDialogs').then((m) => ({ default: m.CategoryEditor })),
);
const LazyClassifyDialog = lazy(() =>
  import('./CategoryDialogs').then((m) => ({ default: m.ClassifyDialog })),
);
const LazyPickCategoryItems = lazy(() =>
  import('./CategoryDialogs').then((m) => ({ default: m.PickCategoryItems })),
);

function CategoryEditorModal(props: { category?: Category; ids?: string[]; remove?: boolean }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyCategoryEditor {...props} />
    </Suspense>
  );
}

export function ClassifyDialog({ ids }: { ids: string[] }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyClassifyDialog ids={ids} />
    </Suspense>
  );
}

export function PickCategoryItems({ category }: { category: Category }) {
  return (
    <Suspense fallback={<DialogSkeleton />}>
      <LazyPickCategoryItems category={category} />
    </Suspense>
  );
}

function useLibrary() {
  const { state, goNav, patch, closeModal } = useApp();
  function open(category: Category) {
    goNav('files');
    patch({ ...emptyFileFilters, category, currentFolderId: 'root' });
    if (document.querySelector('#modal-root:not(.hidden)')) closeModal();
  }
  return { open, en: isNonChineseLocale(state.locale) };
}

const systemCategories = [
  ['images', 'image'],
  ['docs', 'file-text'],
  ['media', 'film'],
] as const;

export function Categories({ mobile = false }: { mobile?: boolean }) {
  const { state, categories, goNav, patch, closeModal, openModal, openMenu, toast, refreshFiles } =
    useApp();
  const { en, open } = useLibrary();
  const [folded, setFolded] = useState(false);
  const [hover, setHover] = useState('');
  const rail = state.railMode && !mobile;
  const title = en ? 'Categories' : '分类';
  const create = en ? 'New category' : '新建分类';
  const more = en ? 'Manage category' : '管理分类';
  const nav = pickLocale(state.locale, messages).nav;
  const isCollapsed = folded && !rail;
  const pill =
    'md-nav-pill flex h-10 w-full min-w-0 items-center gap-3 px-3 text-[13px] font-medium';
  const button = 'md-btn-text grid h-8 w-8 shrink-0 place-items-center rounded-[9px]';
  async function add(id: string, node: string) {
    if (!state.files.some((item) => item.id === node)) return;
    try {
      await classify(id, state.selectedIds.has(node) ? [...state.selectedIds] : [node]);
      toast(en ? 'Added to category' : '已加入分类', 'success');
      await Promise.all([categories.refresh(), refreshFiles()]);
    } catch (e) {
      toast(formatApiErrorMessage(e), 'error');
    }
  }
  return (
    <section aria-label={title} className="space-y-1">
      {!rail && (
        <div className="flex h-8 items-center justify-between pl-3 pr-1">
          <button
            type="button"
            className="md-text-variant flex items-center gap-1 text-xs font-semibold"
            aria-expanded={!folded}
            onClick={() => setFolded(!folded)}
          >
            {title}
            <ChevronDown
              size={14}
              className={`transition-transform duration-[250ms] ease-out ${folded ? '-rotate-90' : 'rotate-0'}`}
            />
          </button>
          <button
            type="button"
            className={button}
            title={create}
            aria-label={create}
            onClick={() => {
              setFolded(false);
              openModal(<CategoryEditorModal />);
            }}
          >
            <Plus size={17} />
          </button>
        </div>
      )}
      <div
        inert={isCollapsed}
        aria-hidden={isCollapsed || undefined}
        className="grid transition-[grid-template-rows,opacity] duration-[250ms] ease-out"
        style={{
          gridTemplateRows: isCollapsed ? '0fr' : '1fr',
          opacity: isCollapsed ? 0 : 1,
        }}
      >
        <div className="space-y-1 overflow-hidden">
          {systemCategories.map(([key, icon]) => (
            <button
              type="button"
              key={key}
              data-category-nav={key}
              title={nav[key]}
              aria-label={nav[key]}
              aria-current={state.nav === key ? 'page' : undefined}
              className={pill + (state.nav === key ? ' active' : '')}
              {...prefetchProps(`workspace:${key}`, workspaceLoaders[key])}
              onClick={() => {
                goNav(key);
                patch({ ...emptyFileFilters, docFilter: 'all', mediaFilter: 'all' });
                if (mobile) closeModal();
              }}
            >
              <Icon name={icon} className="h-[18px] w-[18px] shrink-0" />
              {!rail && <span>{nav[key]}</span>}
            </button>
          ))}
          {rail ? (
            <button
              className={pill + (state.category ? ' active' : '')}
              type="button"
              title={title}
              aria-label={title}
              onClick={() => openModal(<CategoryPicker />)}
            >
              <Layers size={18} />
            </button>
          ) : (
            categories.items.map((c) => {
              const selected = state.nav === 'files' && state.category?.id === c.id;
              return (
                <div
                  key={c.id}
                  className="group relative flex min-w-0 items-center"
                  onDragOver={(e) => {
                    if (e.dataTransfer.types.includes(dragType)) {
                      e.preventDefault();
                      e.dataTransfer.dropEffect = 'copy';
                      setHover(c.id);
                    }
                  }}
                  onDragLeave={(e) => {
                    if (
                      !(e.relatedTarget instanceof Node) ||
                      !e.currentTarget.contains(e.relatedTarget)
                    )
                      setHover('');
                  }}
                  onDrop={(e) => {
                    setHover('');
                    if (!e.dataTransfer.types.includes(dragType)) return;
                    e.preventDefault();
                    void add(c.id, e.dataTransfer.getData(dragType));
                  }}
                >
                  <button
                    type="button"
                    data-category-id={c.id}
                    className={pill + ' !pr-12' + (selected || hover === c.id ? ' active' : '')}
                    title={c.name}
                    aria-current={selected ? 'page' : undefined}
                    onClick={() => open(c)}
                  >
                    <Tag size={17} className="shrink-0" />
                    <span className="truncate">{c.name}</span>
                  </button>
                  {c.count > 0 && !mobile && (
                    <span className="pointer-events-none absolute right-3 hidden text-xs tabular-nums md-text-variant group-hover:invisible group-focus-within:invisible [@media(hover:hover)]:block">
                      {c.count}
                    </span>
                  )}
                  <button
                    type="button"
                    aria-label={more + ' ' + c.name}
                    title={more}
                    className={
                      button +
                      ' absolute right-1 ' +
                      (!mobile
                        ? '[@media(hover:hover)]:opacity-0 group-hover:!opacity-100 group-focus-within:!opacity-100'
                        : '')
                    }
                    onClick={(e) => {
                      const r = e.currentTarget.getBoundingClientRect();
                      openMenu(r.right - 32, r.bottom, [
                        {
                          icon: 'pencil',
                          label: en ? 'Rename category' : '重命名分类',
                          onClick: () => openModal(<CategoryEditorModal category={c} />),
                        },
                        {
                          icon: 'trash-2',
                          label: en ? 'Delete category' : '删除分类',
                          danger: true,
                          onClick: () => openModal(<CategoryEditorModal category={c} remove />),
                        },
                      ]);
                    }}
                  >
                    <Ellipsis size={16} />
                  </button>
                </div>
              );
            })
          )}
          {categories.error && !rail && (
            <button className="mp-text text-xs" onClick={() => void categories.refresh()}>
              {en ? 'Retry categories' : '重新加载分类'}
            </button>
          )}
        </div>
      </div>
    </section>
  );
}

export function CategoryPicker() {
  const { state } = useApp();
  return (
    <Popup title={isNonChineseLocale(state.locale) ? 'Browse files' : '浏览文件'}>
      <div className="mp-scroll max-h-[60dvh] overflow-y-auto">
        <Categories mobile />
      </div>
    </Popup>
  );
}
