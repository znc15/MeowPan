import { classify } from '../lib/categories';
import { useRef, useState, type FormEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import { api } from '../lib/api';
import { messages } from '../lib/i18n';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import OfflineTaskDialog from './OfflineTaskDialog';
import { triggerFilePicker } from './upload';
import { isNonChineseLocale } from '../lib/appearance';

function makeIdemKey(prefix: string): string {
  const uuid =
    typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? crypto.randomUUID()
      : `${Date.now()}-${Math.random().toString(16).slice(2, 10)}`;
  return `${prefix}-${uuid}`;
}

function usePlaceCreatedNode() {
  const { state, patch, toast, closeModal, refreshFiles, categories } = useApp();
  const en = isNonChineseLocale(state.locale);
  return async (id: string, parentId: string, message: string) => {
    closeModal();
    if (state.category) {
      try {
        await classify(state.category.id, [id]);
        await Promise.all([refreshFiles(), categories.refresh()]);
        toast(
          en ? 'Added to ' + state.category.name : '已加入「' + state.category.name + '」',
          'success',
        );
        return;
      } catch (e) {
        toast(
          (en ? 'Created, but could not add to the category: ' : '创建成功，加入分类失败：') +
            formatError(state.locale, e),
          'error',
        );
      }
    } else toast(message, 'success');
    patch({
      nav: 'files',
      currentFolderId: parentId,
      inspectedId: id,
      selectedIds: new Set<string>(),
    });
  };
}

export function NewFolderDialog() {
  const { state, closeModal } = useApp();
  const place = usePlaceCreatedNode();
  const en = isNonChineseLocale(state.locale);
  const [name, setName] = useState('');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const idemRef = useRef<{ name: string; key: string } | null>(null);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting) return;
    const trimmed = name.trim();
    if (!trimmed) {
      setError(en ? 'Enter a folder name.' : '请输入文件夹名称');
      return;
    }
    setSubmitting(true);
    setError('');
    const targetFolderId = state.nav === 'files' ? state.currentFolderId : 'root';
    if (!idemRef.current || idemRef.current.name !== trimmed) {
      idemRef.current = { name: trimmed, key: makeIdemKey('folder') };
    }
    try {
      const node = await api.files.createFolder(
        {
          parent_id: targetFolderId,
          display_name: trimmed,
          policy_id: state.manualPolicyId || undefined,
        },
        idemRef.current.key,
      );
      await place(
        node.id,
        targetFolderId,
        en ? 'Created folder “' + trimmed + '”' : `已创建文件夹「${trimmed}」`,
      );
    } catch (err) {
      setError(formatError(state.locale, err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <div className="text-lg font-semibold md-text">{messages[state.locale].sidebar.folder}</div>
        <button
          type="button"
          data-close-modal
          aria-label={en ? 'Close' : '关闭'}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          onClick={closeModal}
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <form id="folder-form" className="space-y-4 px-6 pb-6 pt-2" onSubmit={submit}>
        <div>
          <label
            htmlFor="folder-name-input"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            {en ? 'Folder name' : '文件夹名称'}
          </label>
          <input
            id="folder-name-input"
            type="text"
            required
            autoFocus
            placeholder={en ? 'For example, Project files' : '例如：项目发布包'}
            value={name}
            aria-invalid={Boolean(error)}
            aria-describedby={error ? 'folder-name-error' : undefined}
            onChange={(event) => {
              setName(event.target.value);
              if (error) setError('');
            }}
            className="md-sheet md-text w-full rounded-2xl px-4 py-2.5 text-sm"
          />
          {error ? (
            <div
              id="folder-name-error"
              role="alert"
              className="mt-1.5 text-[12px]"
              style={{ color: 'var(--rx-red-11)' }}
            >
              {error}
            </div>
          ) : null}
        </div>
        <div className="flex items-center justify-between gap-2 text-[12px] md-text-variant">
          <span>{en ? 'Storage' : '存储策略'}</span>
          <span className="md-container rounded-[7px] px-2 py-1 font-medium md-text">
            {state.manualPolicyId
              ? state.policies.find((p) => p.id === state.manualPolicyId)?.label
              : en
                ? 'Automatic'
                : '自动选择'}
          </span>
        </div>
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            data-close-modal
            className="md-btn-text md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold"
            onClick={closeModal}
          >
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="submit"
            disabled={submitting}
            aria-busy={submitting}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold disabled:opacity-60"
          >
            {en ? (submitting ? 'Creating…' : 'Create') : submitting ? '创建中…' : '创建'}
          </button>
        </div>
      </form>
    </>
  );
}

export function NewMarkdownDialog() {
  const { state, closeModal, refreshUser } = useApp();
  const place = usePlaceCreatedNode();
  const en = isNonChineseLocale(state.locale);
  const untitled = en ? 'Untitled.md' : '未命名笔记.md';
  const [name, setName] = useState(untitled);
  const [content, setContent] = useState(en ? '# Project notes\n\n' : '# 项目笔记\n\n');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting) return;
    let nextName = name.trim() || untitled;
    if (!nextName.toLowerCase().endsWith('.md')) nextName += '.md';
    setSubmitting(true);
    setError('');
    const targetFolderId = state.nav === 'files' ? state.currentFolderId : 'root';
    try {
      const node = await api.files.createMarkdown({
        parent_id: targetFolderId,
        name: nextName,
        content,
        policy_id: state.manualPolicyId || undefined,
      });
      await Promise.all([
        place(node.id, targetFolderId, en ? 'Created ' + nextName : `已创建 ${nextName}`),
        refreshUser(),
      ]);
    } catch (err) {
      setError(formatError(state.locale, err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="p-6">
      <div className="mb-4 flex items-center justify-between">
        <h3 className="text-base font-semibold md-text">
          {messages[state.locale].sidebar.markdown}
        </h3>
        <button
          type="button"
          data-close-modal
          aria-label={en ? 'Close' : '关闭'}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          onClick={closeModal}
        >
          <Icon name="x" className="h-4 w-4" />
        </button>
      </div>
      <form id="new-md-form" className="space-y-3.5" onSubmit={submit}>
        <div>
          <label
            htmlFor="md-filename-input"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            {en ? 'File name' : '文件名'}
          </label>
          <input
            id="md-filename-input"
            type="text"
            required
            value={name}
            onChange={(event) => setName(event.target.value)}
            className="md-container md-text w-full rounded-[10px] px-3.5 py-2.5 text-sm"
          />
        </div>
        <div>
          <label
            htmlFor="md-content-input"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            {en ? 'Content' : '正文内容'}
          </label>
          <textarea
            id="md-content-input"
            rows={6}
            value={content}
            onChange={(event) => setContent(event.target.value)}
            className="md-container md-text w-full rounded-[10px] p-3.5 font-mono text-[12px] leading-relaxed"
          />
        </div>
        {error ? (
          <div role="alert" className="text-[12px]" style={{ color: 'var(--rx-red-11)' }}>
            {error}
          </div>
        ) : null}
        <div className="flex justify-end gap-2 pt-1">
          <button
            type="button"
            data-close-modal
            className="md-btn-text rounded-[10px] px-4 py-2 text-[13px] font-semibold"
            onClick={closeModal}
          >
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="submit"
            disabled={submitting}
            aria-busy={submitting}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[13px] font-semibold disabled:opacity-60"
          >
            {en ? (submitting ? 'Saving…' : 'Save document') : submitting ? '保存中…' : '保存文档'}
          </button>
        </div>
      </form>
    </div>
  );
}

export function MobileCreatePanel() {
  const { state, openModal, closeModal } = useApp();
  const en = isNonChineseLocale(state.locale);
  const { sidebar, topbar } = messages[state.locale];

  return (
    <>
      <div className="flex items-center justify-between px-5 pt-4 pb-2">
        <div className="text-[16px] font-semibold md-text">{topbar.create}</div>
        <button
          type="button"
          data-close-modal
          aria-label={en ? 'Close' : '关闭'}
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          onClick={closeModal}
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      <div className="grid grid-cols-2 gap-2.5 px-5 pb-5 pt-2 text-[13px]">
        <button
          type="button"
          id="mob-act-upload"
          className="md-container md-ripple flex flex-col items-center gap-2 rounded-[14px] p-4 font-semibold md-text"
          onClick={() => {
            closeModal();
            triggerFilePicker();
          }}
        >
          <span className="flex h-10 w-10 items-center justify-center rounded-[10px] bg-[var(--rx-blue-3)] text-[var(--rx-blue-11)]">
            <Icon name="upload-cloud" className="h-5 w-5" />
          </span>
          <span>{sidebar.upload}</span>
        </button>
        <button
          type="button"
          id="mob-act-directory"
          className="md-container md-ripple flex flex-col items-center gap-2 rounded-[14px] p-4 font-semibold md-text"
          onClick={() => {
            closeModal();
            triggerFilePicker(true);
          }}
        >
          <span className="flex h-10 w-10 items-center justify-center rounded-[10px] bg-[var(--rx-blue-3)] text-[var(--rx-blue-11)]">
            <Icon name="folder" className="h-5 w-5" />
          </span>
          <span>{sidebar.directory}</span>
        </button>
        <button
          type="button"
          id="mob-act-folder"
          className="md-container md-ripple flex flex-col items-center gap-2 rounded-[14px] p-4 font-semibold md-text"
          onClick={() => {
            closeModal();
            openModal(<NewFolderDialog />);
          }}
        >
          <span className="flex h-10 w-10 items-center justify-center rounded-[10px] bg-[var(--rx-amber-3)] text-[var(--rx-amber-11)]">
            <Icon name="folder-plus" className="h-5 w-5" />
          </span>
          <span>{sidebar.folder}</span>
        </button>
        <button
          type="button"
          id="mob-act-md"
          className="md-container md-ripple flex flex-col items-center gap-2 rounded-[14px] p-4 font-semibold md-text"
          onClick={() => {
            closeModal();
            openModal(<NewMarkdownDialog />);
          }}
        >
          <span className="flex h-10 w-10 items-center justify-center rounded-[10px] bg-[var(--rx-green-3)] text-[var(--rx-green-11)]">
            <Icon name="file-plus-2" className="h-5 w-5" />
          </span>
          <span>{en ? 'New document' : '新建文档'}</span>
        </button>
        {state.features.offline_enabled ? (
          <button
            type="button"
            id="mob-act-offline"
            className="md-container md-ripple col-span-2 flex items-center justify-center gap-2 rounded-[14px] py-2 font-semibold md-text"
            onClick={() => {
              closeModal();
              openModal(<OfflineTaskDialog />);
            }}
          >
            <span className="flex h-10 w-10 items-center justify-center rounded-[10px] md-container-high md-text-variant">
              <Icon name="magnet" className="h-5 w-5" />
            </span>
            <span>{sidebar.offline}</span>
          </button>
        ) : null}
      </div>
    </>
  );
}
