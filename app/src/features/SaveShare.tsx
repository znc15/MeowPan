import { useLayoutEffect, useRef, useState } from 'react';
import FolderPicker from '../components/files/FolderPicker';
import { Icon } from '../components/ui/Icon';
import { api, ApiError, type CopyResult, type NodeDTO } from '../lib/api';
import { getFileMeta } from '../lib/format';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import { isNonChineseLocale } from '../lib/appearance';

interface Props {
  token: string;
  node: NodeDTO;
  authVersion: number;
  members?: NodeDTO[];
  onClose: () => void;
  onReload: () => void;
  onLogin: () => void;
}

export default function SaveShare({
  token,
  node,
  authVersion,
  members,
  onClose,
  onReload,
  onLogin,
}: Props) {
  const { state, patch, closeOverlay, goNav, refreshBootstrap, refreshJobs } = useApp();
  const en = isNonChineseLocale(state.locale);
  const dialog = useRef<HTMLDialogElement>(null);
  const submitting = useRef(false);
  const [parent, setParent] = useState({ id: 'root', name: en ? 'My files' : '我的文件' });
  const [background, setBackground] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<CopyResult>();
  const submitted = result && 'job_id' in result;
  const saved = result && !submitted ? result : undefined;
  const [error, setError] = useState<unknown>();
  const status = error instanceof ApiError ? error.status : undefined;
  const stale = status === 403 || status === 404 || status === 410 || status === 412;
  const close = stale ? onReload : onClose;
  const picking = !result && !stale && status !== 401;
  const excluded = (members ?? [node])
    .filter((item) => item.kind === 'folder')
    .map((item) => item.id);

  useLayoutEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);

  async function submit() {
    if (submitting.current || !picking) return;
    submitting.current = true;
    setBusy(true);
    setError(undefined);
    try {
      const response = await api.shares.save(
        token,
        {
          node_id: node.id,
          version: node.version,
          auth_version: authVersion,
          parent_id: parent.id,
        },
        background ? 1 : 'auto',
      );
      setResult(response);
      if ('job_id' in response) {
        patch({ transferForceVisible: true, transferMinimized: false });
        void refreshJobs();
      } else void refreshBootstrap();
    } catch (err) {
      submitting.current = false;
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  function showTasks() {
    closeOverlay();
    patch({ taskFilter: 'all' });
    goNav('tasks');
  }

  function showInDrive(result: NodeDTO) {
    closeOverlay();
    patch({
      nav: 'files',
      currentFolderId: result.parent_id,
      inspectedId: result.id,
      selectedIds: new Set([result.id]),
    });
  }

  function errorText() {
    if (status === 404 || status === 410)
      return en ? 'This share or item is no longer available.' : '分享已失效或所选内容已移除';
    if (status === 403) {
      if (node.kind === 'folder')
        return en
          ? 'Some items are restricted. Try saving individual files.'
          : '部分内容无权保存，请单独选择可下载的文件';
      return en ? 'You don’t have permission to save this file.' : '无权保存此文件';
    }
    if (status === 412)
      return en ? 'The shared content or permissions changed.' : '分享内容或权限已变更';
    if (error instanceof ApiError && error.fieldErrors) return formatError(state.locale, error);
    if (status === 400 && en) return 'Choose a different destination folder.';
    return formatError(state.locale, error);
  }

  return (
    <dialog
      id="share-save-dialog"
      ref={dialog}
      aria-labelledby="share-save-title"
      className="md-dialog m-auto w-[min(460px,calc(100%_-_24px))] max-w-none rounded-[var(--md-radius-sheet)] p-0 backdrop:bg-black/40"
      onCancel={(event) => {
        event.preventDefault();
        if (!busy) close();
      }}
      onClick={(event) => {
        if (!busy && event.target === event.currentTarget) close();
      }}
    >
      <div className="mp-popup [&_button[aria-current=location]]:!opacity-100">
        <h2 id="share-save-title" className="flex items-center gap-2" aria-live="polite">
          {submitted ? (
            <>
              <Icon name="list" className="h-5 w-5 text-[var(--md-primary)]" />
              {en ? 'Save task submitted' : '已提交保存任务'}
            </>
          ) : saved ? (
            <>
              <Icon name="check-circle-2" className="h-5 w-5 text-[var(--rx-green-11)]" />
              {en ? 'Saved to my drive' : '已保存到我的网盘'}
            </>
          ) : en ? (
            'Save to my drive'
          ) : (
            '保存到我的网盘'
          )}
        </h2>
        <div className="flex min-w-0 items-start gap-2">
          <Icon
            name={members && !saved ? 'layers' : getFileMeta(node.file_type).icon}
            className="mt-0.5 h-[18px] w-[18px] shrink-0 text-[var(--md-primary)]"
          />
          <div className="min-w-0">
            <p id="share-save-name" className="select-text font-medium">
              {(saved ?? node).display_name}
            </p>
            {result && (
              <p className="mp-sub">
                {en ? 'Destination: ' : '保存位置：'}
                {parent.name}
              </p>
            )}
          </div>
        </div>
        {picking && (
          <FolderPicker
            value={parent.id}
            excludeIds={excluded}
            disabled={busy}
            onChange={(id, name) => {
              setParent({ id, name });
              setError(undefined);
            }}
          />
        )}
        {error != null && (
          <p
            id="share-save-error"
            role="alert"
            className="mp-status-error rounded-xl p-3 text-[12px]"
          >
            {errorText()}
          </p>
        )}
        <div className="mp-end">
          {picking && (
            <label className="mr-auto flex min-h-10 cursor-pointer items-center gap-2 font-medium">
              <input
                id="share-save-background"
                type="checkbox"
                className="h-4 w-4 accent-[var(--md-primary)]"
                checked={background}
                disabled={busy}
                onChange={(event) => setBackground(event.target.checked)}
              />
              {en ? 'Save in background' : '后台保存'}
            </label>
          )}
          <div className="mp-end">
            {!stale && (
              <button
                id="share-save-cancel"
                type="button"
                className="mp-text"
                disabled={busy}
                onClick={close}
              >
                {result ? (en ? 'Done' : '完成') : en ? 'Cancel' : '取消'}
              </button>
            )}
            {submitted ? (
              <button id="share-save-tasks" type="button" className="mp-button" onClick={showTasks}>
                {en ? 'View tasks' : '查看任务中心'}
              </button>
            ) : saved ? (
              <button
                id="share-save-open"
                type="button"
                className="mp-button"
                onClick={() => showInDrive(saved)}
              >
                <Icon name="folder-open" className="h-4 w-4" />
                {en ? 'Show in drive' : '在网盘中查看'}
              </button>
            ) : stale ? (
              <button id="share-save-reload" type="button" className="mp-button" onClick={onReload}>
                {en ? 'Reload share' : '重新加载分享'}
              </button>
            ) : status === 401 ? (
              <button type="button" className="mp-button" onClick={onLogin}>
                {en ? 'Sign in again' : '重新登录'}
              </button>
            ) : (
              <button
                id="share-save-submit"
                type="button"
                className="mp-button"
                disabled={busy}
                aria-busy={busy}
                onClick={submit}
              >
                {busy ? (en ? 'Submitting…' : '提交中…') : en ? 'Save here' : '保存到这里'}
              </button>
            )}
          </div>
        </div>
      </div>
    </dialog>
  );
}
