import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ChevronDown, Pencil, Plus, Trash2 } from 'lucide-react';
import { api, ApiError, type SavedSearch } from '../lib/api';
import { restoreFilters, savedFilters } from '../lib/browse';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import './SavedSearches.css';
import { isNonChineseLocale } from '../lib/appearance';

type Props = { onClose: () => void };
type Editor = { kind: 'create' } | { kind: 'rename' | 'delete'; item: SavedSearch };
const maxSearches = 30;

export function SavedSearches({ onClose }: Props) {
  const { state } = useApp();
  return <SearchPanel key={state.user.id} onClose={onClose} />;
}

function SearchPanel({ onClose }: Props) {
  const { state, categories, patch } = useApp();
  const { locale } = state;
  const en = isNonChineseLocale(locale);
  const filters = savedFilters(state);
  const toggle = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [items, setItems] = useState<SavedSearch[]>();
  const [loadError, setLoadError] = useState('');
  const [editor, setEditor] = useState<Editor | null>(null);
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open || items || loadError) return;
    const controller = new AbortController();
    api.savedSearches.list(controller.signal).then(
      (data) => {
        if (controller.signal.aborted) return;
        setItems(data);
        if (data.length >= maxSearches) setEditor(null);
      },
      (err) => {
        if (!controller.signal.aborted) setLoadError(formatError(locale, err));
      },
    );
    return () => controller.abort();
  }, [open, items, loadError, locale]);

  const full = !!items && items.length >= maxSearches;
  const deleting = editor?.kind === 'delete';
  const trimmed = name.trim().normalize();
  const tooLong = Array.from(trimmed).length > 40;
  const limit = en ? '30 searches saved. Delete one to add another.' : '已保存 30 条，请先删除一条';
  const missing = en ? 'Enter a keyword or choose a filter' : '请先输入关键词或选择筛选条件';
  const invalid =
    !deleting &&
    (!trimmed ||
      tooLong ||
      (editor?.kind === 'create' && !filters) ||
      (editor?.kind === 'rename' && trimmed === editor.item.name));

  function edit(next: Editor) {
    setOpen(true);
    setEditor(next);
    setName(next.kind === 'create' ? (filters?.q ?? '') : next.item.name);
    setError('');
  }

  function showList() {
    setEditor(null);
    toggle.current?.focus();
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!editor || !items || busy || invalid) return;
    setBusy(true);
    setError('');
    try {
      if (editor.kind === 'delete') {
        await api.savedSearches.delete(editor.item.id);
        setItems(items.filter((item) => item.id !== editor.item.id));
      } else if (editor.kind === 'rename') {
        const renamed = await api.savedSearches.rename(editor.item.id, trimmed);
        setItems([renamed, ...items.filter((item) => item.id !== renamed.id)]);
      } else if (filters) {
        const created = await api.savedSearches.create(trimmed, filters);
        setItems([created, ...items]);
      }
      showList();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && err.code === 'INVALID_ARGUMENT') {
        setItems(undefined);
        showList();
      } else if (err instanceof ApiError && err.status === 409) {
        setError(en ? 'That name is already in use.' : '已有同名搜索，请换个名称');
      } else setError(formatError(locale, err));
    } finally {
      setBusy(false);
    }
  }

  const warning = tooLong ? (en ? 'Use up to 40 characters.' : '名称最多 40 个字符') : error;
  return (
    <section
      className="saved-searches mp-hairline-b mb-3 pb-2 text-[12px] md-text"
      onKeyDown={(event) => {
        if (!editor || event.key !== 'Escape' || event.nativeEvent.isComposing) return;
        event.stopPropagation();
        event.preventDefault();
        if (!busy) showList();
      }}
    >
      <div className="flex flex-wrap items-center justify-between gap-x-1 font-semibold">
        <button
          id="saved-searches-toggle"
          type="button"
          ref={toggle}
          aria-expanded={open}
          aria-controls="saved-searches-panel"
          aria-disabled={busy}
          onClick={() => {
            if (busy) return;
            setOpen(!open);
            setEditor(null);
          }}
        >
          {en ? 'Saved searches' : '常用搜索'}
          <ChevronDown size={15} className={open ? 'rotate-180' : ''} />
        </button>
        <button
          id="save-current-search"
          type="button"
          className="text-[var(--md-primary)]"
          disabled={!filters || full || !!editor}
          title={full ? limit : !filters ? missing : undefined}
          onClick={() => edit({ kind: 'create' })}
        >
          <Plus size={15} />
          {en ? 'Save current search' : '保存当前搜索'}
        </button>
      </div>
      <div id="saved-searches-panel" hidden={!open}>
        {loadError ? (
          <div
            role="alert"
            className="flex items-center justify-between gap-1 text-[var(--rx-red-11)]"
          >
            {loadError}
            <button
              type="button"
              className="shrink-0 text-[var(--md-primary)]"
              onClick={() => setLoadError('')}
            >
              {en ? 'Retry' : '重试'}
            </button>
          </div>
        ) : !items ? (
          <p role="status" className="py-2 md-text-variant">
            {en ? 'Loading…' : '加载中…'}
          </p>
        ) : null}
        {editor ? (
          <form onSubmit={submit} className="py-1">
            {deleting ? (
              <p>{en ? `Delete “${name}”?` : `删除常用搜索「${name}」？`}</p>
            ) : (
              <input
                id="saved-search-name"
                className="mp-input"
                autoFocus
                autoComplete="off"
                aria-label={en ? 'Search name' : '搜索名称'}
                placeholder={en ? 'Search name' : '搜索名称'}
                value={name}
                readOnly={busy}
                onFocus={(event) => event.target.select()}
                onChange={(event) => {
                  setName(event.target.value);
                  setError('');
                }}
              />
            )}
            {warning && (
              <p role="alert" className="mt-1 text-[var(--rx-red-11)]">
                {warning}
              </p>
            )}
            {editor.kind === 'create' && !filters && <p role="status">{missing}</p>}
            <div className="mt-2 flex justify-end gap-1">
              <button
                type="button"
                id="saved-search-cancel"
                className="mp-text"
                autoFocus={deleting}
                disabled={busy}
                onClick={showList}
              >
                {en ? 'Cancel' : '取消'}
              </button>
              <button
                id="saved-search-submit"
                type="submit"
                className={deleting ? 'mp-danger' : 'mp-button'}
                disabled={!items || invalid || busy}
              >
                {deleting ? (en ? 'Delete' : '删除') : en ? 'Save' : '保存'}
              </button>
            </div>
          </form>
        ) : !open || !items ? null : !items.length ? (
          <p className="py-2 md-text-variant">{en ? 'No saved searches' : '暂无常用搜索'}</p>
        ) : (
          <>
            {full && (
              <p role="status" className="md-text-variant">
                {limit}
              </p>
            )}
            <ul className="mp-scroll overflow-y-auto">
              {items.map((item) => {
                const restored = item.unavailable
                  ? null
                  : restoreFilters(state, item.filters, categories.items);
                const rename = (en ? 'Rename ' : '重命名 ') + item.name;
                const remove = (en ? 'Delete ' : '删除 ') + item.name;
                return (
                  <li key={item.id} data-saved-search={item.id} className="flex items-center">
                    <button
                      type="button"
                      data-search-action="apply"
                      className="min-w-0 flex-1 text-left text-[13px] font-medium"
                      disabled={!restored}
                      onClick={() => {
                        if (!restored) return;
                        patch(restored);
                        onClose();
                      }}
                    >
                      {item.name}
                      {!restored && (
                        <span className="block text-[12px] font-normal text-[var(--rx-amber-11)]">
                          {item.unavailable
                            ? en
                              ? 'Folder or category unavailable'
                              : '文件夹或分类不可用'
                            : en
                              ? 'Category or storage unavailable'
                              : '分类或存储策略不可用'}
                        </span>
                      )}
                    </button>
                    <button
                      type="button"
                      data-search-action="rename"
                      title={rename}
                      aria-label={rename}
                      onClick={() => edit({ kind: 'rename', item })}
                    >
                      <Pencil size={15} />
                    </button>
                    <button
                      type="button"
                      data-search-action="delete"
                      title={remove}
                      aria-label={remove}
                      onClick={() => edit({ kind: 'delete', item })}
                    >
                      <Trash2 size={15} />
                    </button>
                  </li>
                );
              })}
            </ul>
          </>
        )}
      </div>
    </section>
  );
}
