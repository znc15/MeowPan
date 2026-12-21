import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from 'react';
import { Icon } from '../components/ui/Icon';
import Spinner from '../components/ui/Spinner';
import { api, ApiError, type ShareCollectionDTO } from '../lib/api';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import type { FileItem, Share } from '../lib/types';
import ShareCollectionPicker, {
  collectionLimit,
  member,
  MemberLabel,
  type Member,
} from './ShareCollectionPicker';
import './ShareCollection.css';
import { isNonChineseLocale } from '../lib/appearance';

export type ShareTarget =
  | { node_id: string; upload_only: true }
  | (Pick<ShareCollectionDTO, 'allow_preview' | 'allow_download'> &
      ({ node_id: string } | { node_ids: string[]; collection_name: string }));

export function ViewSubmissions({ share }: { share: Share }) {
  const { state, patch, goNav, closeModal } = useApp();
  return (
    <button
      type="button"
      data-share-submissions={share.id}
      onClick={() => {
        if (state.nav !== 'shares') {
          closeModal();
          goNav('shares');
        }
        patch({ shareTab: 'pending', submissionShare: { id: share.id, name: share.fileName } });
      }}
      className="md-btn-text mp-hairline flex shrink-0 items-center gap-1 rounded-[10px] px-3 py-1.5 text-[12px] font-semibold"
    >
      <Icon name="folder-input" className="h-3.5 w-3.5" />
      {isNonChineseLocale(state.locale) ? 'View submissions' : '查看投稿'}
    </button>
  );
}

type FormProps =
  | {
      files: FileItem[];
      onCreate: (target: ShareTarget) => Promise<void>;
      children: ReactNode;
      edit?: never;
    }
  | {
      edit: ShareCollectionDTO;
      share: Share;
      reload: () => void;
    };

export function ShareForm(props: FormProps) {
  const { state, closeModal, refreshShares, toast } = useApp();
  const { locale, workspacePrefs: prefs } = state;
  const en = isNonChineseLocale(locale);
  const [items, setItems] = useState<Member[]>(() => {
    const files = props.edit ? props.edit.items : props.files;
    const parents = props.edit ? props.edit.parents : state.filePage?.parents;
    return files.map((file) => member(file, parents, en));
  });
  const [collection, setCollection] = useState(!!props.edit || items.length > 1);
  const folder =
    !props.edit && !collection && props.files[0]?.type === 'folder' ? props.files[0] : null;
  const [uploadOnly, setUploadOnly] = useState(false);
  const [name, setName] = useState(props.edit?.collection_name ?? '');
  const [preview, setPreview] = useState(props.edit?.allow_preview ?? prefs.share_preview);
  const [download, setDownload] = useState(props.edit?.allow_download ?? prefs.share_download);
  const [picking, setPicking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [conflict, setConflict] = useState(false);
  const add = useRef<HTMLButtonElement>(null);
  const nameField = useRef<HTMLInputElement>(null);
  const [nameError, setNameError] = useState('');
  const invalidCount = items.length === 0 || items.length > collectionLimit;
  const duplicates = new Set<string>();
  const seen = new Set<string>();
  for (const item of items) {
    if (seen.has(item.name)) duplicates.add(item.name);
    seen.add(item.name);
  }

  const title = props.edit
    ? en
      ? 'Manage collection'
      : '管理合集内容'
    : collection
      ? en
        ? 'Share collection'
        : '分享合集'
      : uploadOnly
        ? en
          ? 'Create file request'
          : '创建收集链接'
        : en
          ? 'Create share link'
          : '创建分享链接';
  const action = props.edit
    ? en
      ? 'Save changes'
      : '保存修改'
    : uploadOnly
      ? en
        ? 'Create request'
        : '生成收集链接'
      : en
        ? 'Create link'
        : '生成分享链接';
  const progress = props.edit ? (en ? 'Saving…' : '保存中…') : en ? 'Creating…' : '生成中…';
  const finishPicking = (next?: Member[]) => {
    if (next) {
      setItems(next);
      setCollection(true);
      setError('');
    }
    setPicking(false);
    requestAnimationFrame(() => (next && !collection ? nameField : add).current?.focus());
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || conflict || picking || invalidCount) return;
    const form = event.currentTarget;
    setError('');
    const trimmed = name.trim().normalize();
    if (collection) {
      const invalid = /[/\\\r\n]/.test(name) || name.includes('\0');
      if (invalid || !trimmed || Array.from(trimmed).length > 80) {
        setNameError(
          invalid
            ? en
              ? 'Remove slashes, backslashes and control characters.'
              : '请移除斜杠、反斜杠和控制字符'
            : en
              ? 'Enter a name with 1 to 80 characters.'
              : '请输入 1 到 80 个字符的合集名称',
        );
        nameField.current?.focus();
        return;
      }
    }
    const flags = { allow_preview: preview, allow_download: download };
    const fields = { collection_name: trimmed, node_ids: items.map((item) => item.id), ...flags };
    setBusy(true);
    try {
      if (props.edit) {
        await api.shares.updateCollection(props.share.id, {
          ...fields,
          auth_version: props.edit.auth_version,
        });
        void refreshShares();
        if (form.isConnected) closeModal();
        toast(en ? 'Collection updated' : '合集已更新', 'success');
      } else if (uploadOnly) {
        await props.onCreate({ node_id: items[0].id, upload_only: true });
      } else {
        await props.onCreate(collection ? fields : { node_id: items[0].id, ...flags });
      }
    } catch (err) {
      if (props.edit && err instanceof ApiError && err.code === 'VERSION_CONFLICT') {
        setConflict(true);
        void refreshShares();
      } else {
        setError(formatError(locale, err));
        if (props.edit && err instanceof ApiError && [403, 404, 410].includes(err.status))
          void refreshShares();
      }
    } finally {
      setBusy(false);
    }
  };

  const addButton = (
    <button
      type="button"
      id="share-collection-add"
      ref={add}
      className="mp-text shrink-0"
      onClick={() => setPicking(true)}
    >
      <Icon name="plus" className="h-4 w-4" />
      {en ? 'Add files' : '添加文件'}
    </button>
  );

  return (
    <>
      {picking && (
        <ShareCollectionPicker items={items} cancel={() => finishPicking()} apply={finishPicking} />
      )}
      <form className="mp-share-dialog" hidden={picking} noValidate onSubmit={submit}>
        <header className="flex items-center justify-between gap-2">
          <h2 className="text-lg font-semibold">{title}</h2>
          <button
            type="button"
            data-close-modal
            aria-label={en ? 'Close' : '关闭'}
            disabled={busy}
            onClick={closeModal}
            className="md-btn-text grid h-9 w-9 place-items-center rounded-full"
          >
            <Icon name="x" className="h-5 w-5" />
          </button>
        </header>
        <fieldset className="mp-share-fields" disabled={busy || conflict}>
          {folder && (
            <div
              className="mp-tabs mp-share-mode mp-hairline"
              role="group"
              aria-label={en ? 'Link type' : '链接类型'}
            >
              <button
                type="button"
                id="share-mode-standard"
                aria-pressed={!uploadOnly}
                onClick={() => {
                  setUploadOnly(false);
                  setError('');
                }}
              >
                <Icon name="share-2" className="h-4 w-4" />
                {en ? 'Share folder' : '普通分享'}
              </button>
              <button
                type="button"
                id="share-mode-upload-only"
                disabled={folder.locked}
                title={
                  folder.locked ? (en ? 'Unlock this folder first' : '请先解锁文件夹') : undefined
                }
                className="disabled:opacity-50"
                aria-pressed={uploadOnly}
                onClick={() => {
                  setUploadOnly(true);
                  setError('');
                }}
              >
                <Icon name="upload-cloud" className="h-4 w-4" />
                {en ? 'Collect files' : '收集文件'}
              </button>
            </div>
          )}
          {collection ? (
            <>
              <div className="mp-field">
                <label htmlFor="share-collection-name">{en ? 'Collection name' : '合集名称'}</label>
                <input
                  id="share-collection-name"
                  ref={nameField}
                  required
                  value={name}
                  aria-invalid={!!nameError}
                  aria-describedby={nameError ? 'share-name-error' : undefined}
                  onChange={(e) => {
                    setName(e.target.value);
                    setNameError('');
                  }}
                />
                {nameError && (
                  <span id="share-name-error" role="alert" className="text-[var(--rx-red-11)]">
                    {nameError}
                  </span>
                )}
              </div>
              <div>
                <div className="flex items-center justify-between gap-2">
                  <span aria-live="polite" className="font-medium tabular-nums">
                    {en ? 'Selected' : '已选'} {items.length} / {collectionLimit}
                  </span>
                  {addButton}
                </div>
                {items.length > 0 && (
                  <ul
                    id="share-collection-items"
                    className="md-container rounded-[var(--md-radius-inner)]"
                  >
                    {items.map((item) => (
                      <li key={item.id} className="flex min-h-10 items-center gap-2 pl-3 pr-1">
                        <MemberLabel item={item} showPath={duplicates.has(item.name)} />
                        <button
                          type="button"
                          data-collection-remove={item.id}
                          aria-label={
                            (en ? 'Remove ' : '移除 ') +
                            item.name +
                            (duplicates.has(item.name) && item.path ? ' (' + item.path + ')' : '')
                          }
                          onClick={() => {
                            setItems(items.filter((f) => f.id !== item.id));
                            setError('');
                          }}
                          className="md-btn-text grid h-9 w-9 shrink-0 place-items-center rounded-full"
                        >
                          <Icon name="x" className="h-4 w-4" />
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
                {invalidCount && (
                  <p role="alert" className="text-[12px] text-[var(--rx-red-11)]">
                    {en ? 'Select 1 to 100 items.' : '请选择 1 到 100 项'}
                  </p>
                )}
              </div>
            </>
          ) : (
            <div className="md-container flex min-h-12 items-center gap-2 rounded-[var(--md-radius-inner)] py-1.5 pl-3 pr-1">
              <MemberLabel item={items[0]} />
              {!uploadOnly && addButton}
            </div>
          )}
          {uploadOnly && (
            <p className="text-[12px] md-text-variant">
              {en
                ? 'Visitors can only upload. Files appear in this folder once you accept them.'
                : '访客只能上传，文件经你接收后存入此文件夹。'}
            </p>
          )}
          {!props.edit && props.children}
          {!uploadOnly && (
            <div className="mp-share-flags">
              <label>
                {en ? 'Allow previews' : '允许预览'}
                <input
                  id="share-allow-preview"
                  type="checkbox"
                  checked={preview}
                  onChange={(e) => setPreview(e.target.checked)}
                  className="md-switch"
                />
              </label>
              <label>
                {en ? 'Allow downloads' : '允许下载'}
                <input
                  id="share-allow-download"
                  type="checkbox"
                  checked={download}
                  onChange={(e) => setDownload(e.target.checked)}
                  className="md-switch"
                />
              </label>
            </div>
          )}
        </fieldset>
        {conflict && (
          <p role="alert" className="mp-status-warn rounded-[10px] px-3 py-2 text-[12px]">
            {en
              ? 'The collection changed elsewhere. Reload to replace your draft with the latest version.'
              : '合集已在别处更新。重新加载将替换当前修改。'}
          </p>
        )}
        {error && (
          <p role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {error}
          </p>
        )}
        <footer className="flex justify-end gap-2">
          <button
            type="button"
            data-close-modal
            onClick={closeModal}
            disabled={busy}
            className="mp-text"
          >
            {en ? 'Cancel' : '取消'}
          </button>
          {conflict && props.edit ? (
            <button
              type="button"
              id="share-collection-reload"
              className="mp-button"
              onClick={props.reload}
            >
              {en ? 'Reload' : '重新加载'}
            </button>
          ) : (
            <button
              type="submit"
              id="share-submit"
              disabled={busy || invalidCount}
              aria-busy={busy}
              className="mp-button disabled:opacity-50"
            >
              {busy ? progress : action}
            </button>
          )}
        </footer>
      </form>
    </>
  );
}

export function EditShareCollection({ share }: { share: Share }) {
  const {
    state: { locale },
    refreshShares,
    closeModal,
    shareList,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [result, setResult] = useState<{ data: ShareCollectionDTO } | { error: unknown }>();
  const [version, setVersion] = useState(0);
  const reload = () => {
    setResult(undefined);
    setVersion((v) => v + 1);
  };
  const [expired, setExpired] = useState(
    () => !!share.expiresAt && Date.parse(share.expiresAt) <= Date.now(),
  );
  const revoked = shareList.data?.items.find((s) => s.id === share.id)?.revoked_at;
  useLayoutEffect(() => {
    if (!share.expiresAt || expired) return;
    const remaining = Date.parse(share.expiresAt) - Date.now();
    if (remaining > 2_147_483_647) return;
    const timer = window.setTimeout(() => setExpired(true), remaining);
    return () => window.clearTimeout(timer);
  }, [share.expiresAt, expired]);

  useEffect(() => {
    if (expired || revoked) return;
    const controller = new AbortController();
    const { signal } = controller;
    void api.shares.collection(share.id, signal).then(
      (data) => {
        if (!signal.aborted) setResult({ data });
      },
      (err) => {
        if (signal.aborted) return;
        setResult({ error: err });
        if (err instanceof ApiError && [403, 404, 410].includes(err.status)) void refreshShares();
      },
    );
    return () => controller.abort();
  }, [share.id, version, refreshShares, expired, revoked]);

  if (result && 'data' in result && !expired && !revoked)
    return <ShareForm share={share} edit={result.data} reload={reload} />;
  return (
    <div className="mp-share-dialog">
      <h2 className="text-lg font-semibold">{en ? 'Manage collection' : '管理合集内容'}</h2>
      {expired || revoked ? (
        <p role="alert">
          {revoked ? (en ? 'Link revoked' : '分享已撤销') : en ? 'Link expired' : '分享已过期'}
        </p>
      ) : result && 'error' in result ? (
        <p role="alert" className="mp-status-error rounded-lg p-3">
          {formatError(locale, result.error)}
        </p>
      ) : (
        <Spinner />
      )}
      <footer className="flex justify-end gap-2">
        <button type="button" className="mp-text" onClick={closeModal}>
          {en ? 'Close' : '关闭'}
        </button>
        {!expired && !revoked && result && 'error' in result && (
          <button type="button" className="mp-button" onClick={reload}>
            {en ? 'Retry' : '重试'}
          </button>
        )}
      </footer>
    </div>
  );
}
