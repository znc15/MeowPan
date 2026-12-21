import { useRef, useState } from 'react';
import { Upload, Share2 } from 'lucide-react';
import { ApiError, requestData, requestRaw, type NodeDTO } from '../lib/api';
import { isNonChineseLocale, normalizeLocale } from '../lib/appearance';
import { formatError } from '../lib/i18n/errors';
import { useApp } from '../lib/store';
import { CopyValue, Notice } from '../components/ui/Common';
import { OfficeButton } from './FileApps';

export type SharedNode = NodeDTO & { actions?: string[] };
export const can = (node: SharedNode | undefined, action: string) =>
  node?.actions?.includes(action) === true;

const actionErrors: Record<string, string> = {
  名称无效: 'Enter a valid name.',
  文件名无效: 'Choose a file with a valid name.',
  超过单文件大小上限: 'This file exceeds the upload limit.',
  待审核文件已满: 'The review queue is full. Try again later.',
  目录中有受保护的项目: 'This folder contains protected items.',
  购买凭据已失效: 'Your purchase receipt has expired.',
};

type Mode = 'rename' | 'delete' | 'replace' | 'share' | '';

export default function ShareActions({
  token,
  node,
  version,
  changed,
}: {
  token: string;
  node: SharedNode;
  version: number;
  changed: (action: 'upload' | 'change' | 'delete') => void;
}) {
  const { state, toast, refreshShares } = useApp();
  const en = isNonChineseLocale(state.locale);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [mode, setMode] = useState<Mode>('');
  const [name, setName] = useState(node.display_name);
  const [file, replace] = useState<File>();
  const [link, created] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const folder = node.kind === 'folder';
  const endpoint = '/api/v1/public/shares/' + encodeURIComponent(token);
  const headers = { 'If-Match': String(node.version) };
  const query = '?auth_version=' + version;
  const item = endpoint + '/nodes/' + encodeURIComponent(node.id) + query;
  const upload = folder ? can(node, 'create') : can(node, 'update');
  if (!upload && !can(node, 'update') && !can(node, 'delete') && !can(node, 'share')) return null;
  const uploadLabel = folder ? (en ? 'Upload file' : '上传文件') : en ? 'Replace file' : '替换文件';
  const confirmLabel = {
    delete: en ? 'Delete' : '确认删除',
    replace: en ? 'Replace' : '确认替换',
    share: en ? 'Create link' : '生成链接',
    rename: en ? 'Save' : '保存',
  };
  const linkReady = mode === 'share' && !!link;

  function select(next: Mode) {
    setError(undefined);
    setMode(next);
  }

  function notify(zh: string, english: string, variant: 'info' | 'success' = 'info') {
    toast(
      isNonChineseLocale(normalizeLocale(document.documentElement.lang)) ? english : zh,
      variant,
    );
  }

  async function submit(picked?: File) {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      if (picked) {
        const params = new URLSearchParams(
          folder ? { parent_id: node.id, name: picked.name } : { node_id: node.id },
        );
        const result = await requestData<{ pending: boolean }>(
          endpoint + '/content' + query + '&' + params,
          { method: 'PUT', headers, rawBody: picked },
        );
        if (result.pending) notify('已提交，等待审核', 'Submitted for review');
        else {
          if (folder) notify('已上传', 'File uploaded');
          else notify('文件已替换', 'File replaced');
          changed(folder ? 'upload' : 'change');
        }
      } else if (mode === 'rename') {
        await requestRaw<void>(item, {
          method: 'PATCH',
          headers,
          body: { display_name: name },
        });
        notify('已重命名', 'Renamed', 'success');
        changed('change');
      } else if (mode === 'delete') {
        await requestRaw<void>(item, { method: 'DELETE', headers });
        notify('已移入回收站', 'Moved to trash', 'success');
        changed('delete');
      } else if (mode === 'share' && !link) {
        const data = await requestData<{ url: string }>(
          endpoint + '/reshare' + query + '&node_id=' + encodeURIComponent(node.id),
          { method: 'POST', headers },
        );
        created(new URL(data.url, location.origin).href);
        void refreshShares();
      }
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mp-stack">
      <input
        type="file"
        className="hidden"
        ref={input}
        onChange={(e) => {
          const picked = e.target.files?.[0];
          e.currentTarget.value = '';
          if (!picked) return;
          if (folder) void submit(picked);
          else {
            replace(picked);
            select('replace');
          }
        }}
      />
      {!mode ? (
        <div className="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap max-sm:[&>button]:!min-h-11 max-sm:[&>button]:!whitespace-normal max-sm:[&>button]:!px-2 [&>button:only-child]:col-span-full">
          {state.authenticated &&
            !folder &&
            can(node, 'read') &&
            can(node, 'download') &&
            can(node, 'update') && <OfficeButton file={{ id: node.id, name: node.display_name }} />}
          {upload && (
            <button
              type="button"
              className="mp-tonal"
              disabled={busy}
              onClick={() => input.current?.click()}
            >
              <Upload size={16} />
              {busy ? (en ? 'Working…' : '处理中…') : uploadLabel}
            </button>
          )}
          {can(node, 'update') && (
            <button
              type="button"
              className="mp-text"
              disabled={busy}
              onClick={() => select('rename')}
            >
              {en ? 'Rename' : '重命名'}
            </button>
          )}
          {can(node, 'share') && (
            <button
              type="button"
              className="mp-text"
              disabled={busy}
              onClick={() => select('share')}
            >
              <Share2 size={16} />
              {en ? 'Reshare' : '再分享'}
            </button>
          )}
          {can(node, 'delete') && (
            <button
              type="button"
              className="mp-danger"
              disabled={busy}
              onClick={() => select('delete')}
            >
              {en ? 'Delete' : '删除'}
            </button>
          )}
        </div>
      ) : (
        <form
          className="mp-stack"
          onSubmit={(e) => {
            e.preventDefault();
            void submit(mode === 'replace' ? file : undefined);
          }}
        >
          {mode === 'rename' && (
            <label className="mp-field">
              {en ? 'New name' : '新名称'}
              <input value={name} required onChange={(e) => setName(e.target.value)} />
            </label>
          )}
          {mode === 'delete' && (
            <span>
              {en
                ? `Move “${node.display_name}”${folder ? ' and its contents' : ''} to the owner’s trash?`
                : `将「${node.display_name}」${folder ? '及其内容' : ''}移入分享者的回收站？`}
            </span>
          )}
          {mode === 'replace' && (
            <span>
              {en
                ? `Replace “${node.display_name}” with “${file?.name}”?`
                : `用「${file?.name}」替换「${node.display_name}」？`}
            </span>
          )}
          {mode === 'share' &&
            (link ? (
              <CopyValue text={link} />
            ) : (
              <span>
                {en
                  ? `Create a read-only link for “${node.display_name}”?`
                  : `为「${node.display_name}」生成只读链接？`}
              </span>
            ))}
          <div className="mp-end max-sm:[&>button]:!min-h-11">
            <button type="button" className="mp-text" disabled={busy} onClick={() => select('')}>
              {linkReady ? (en ? 'Done' : '完成') : en ? 'Cancel' : '取消'}
            </button>
            {!linkReady && (
              <button
                className={mode === 'delete' ? 'mp-danger' : 'mp-button'}
                disabled={busy || (mode === 'rename' && !name.trim())}
              >
                {confirmLabel[mode]}
              </button>
            )}
          </div>
        </form>
      )}
      {error != null && (
        <Notice
          error={
            (en && error instanceof ApiError && actionErrors[error.message]) ||
            formatError(state.locale, error)
          }
        />
      )}
    </div>
  );
}
