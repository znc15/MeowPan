import { useRef, useState } from 'react';
import { Upload, Share2 } from 'lucide-react';
import { requestData, requestRaw, type NodeDTO } from '../lib/api';
import { useAction } from '../lib/resources';
import { useApp } from '../lib/store';
import { CopyValue, Notice } from '../components/ui/Common';
import { OfficeButton } from './FileApps';

export type SharedNode = NodeDTO & { actions?: string[] };
export const can = (node: SharedNode | undefined, action: string) =>
  node?.actions?.includes(action) === true;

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
  const { run, error, busy } = useAction();
  const [mode, select] = useState<'rename' | 'delete' | 'replace' | 'share' | ''>('');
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

  function store(file: File) {
    const params = new URLSearchParams(
      folder ? { parent_id: node.id, name: file.name } : { node_id: node.id },
    );
    void run(async () => {
      const result = await requestData<{ pending: boolean }>(
        endpoint + '/content' + query + '&' + params,
        { method: 'PUT', headers, rawBody: file },
      );
      toast(result.pending ? '已提交，等待审核' : folder ? '已上传' : '文件已替换');
      if (!result.pending) changed(folder ? 'upload' : 'change');
    }, '');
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
          if (folder) store(picked);
          else {
            replace(picked);
            select('replace');
          }
        }}
      />
      {!mode ? (
        <div className="mp-row">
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
              {busy ? '处理中…' : folder ? '上传文件' : '替换文件'}
            </button>
          )}
          {can(node, 'update') && (
            <button
              type="button"
              className="mp-text"
              disabled={busy}
              onClick={() => select('rename')}
            >
              重命名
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
              再分享
            </button>
          )}
          {can(node, 'delete') && (
            <button
              type="button"
              className="mp-danger"
              disabled={busy}
              onClick={() => select('delete')}
            >
              删除
            </button>
          )}
        </div>
      ) : (
        <form
          className="mp-stack"
          onSubmit={(e) => {
            e.preventDefault();
            if (mode === 'replace' && file) store(file);
            if (mode === 'rename')
              void run(
                () =>
                  requestRaw<void>(item, {
                    method: 'PATCH',
                    headers,
                    body: { display_name: name },
                  }),
                '已重命名',
                () => changed('change'),
              );
            if (mode === 'delete')
              void run(
                () => requestRaw<void>(item, { method: 'DELETE', headers }),
                '已移入回收站',
                () => changed('delete'),
              );
            if (mode === 'share' && !link)
              void run(async () => {
                const data = await requestData<{ url: string }>(
                  endpoint + '/reshare' + query + '&node_id=' + encodeURIComponent(node.id),
                  { method: 'POST', headers },
                );
                created(new URL(data.url, location.origin).href);
                void refreshShares();
              }, '');
          }}
        >
          {mode === 'rename' && (
            <label className="mp-field">
              新名称
              <input value={name} required onChange={(e) => setName(e.target.value)} />
            </label>
          )}
          {mode === 'delete' && (
            <span>
              将「{node.display_name}」{folder ? '及其内容' : ''}移入分享者的回收站？
            </span>
          )}
          {mode === 'replace' && (
            <span>
              用「{file?.name}」替换「{node.display_name}」？
            </span>
          )}
          {mode === 'share' &&
            (link ? (
              <CopyValue text={link} />
            ) : (
              <span>为「{node.display_name}」生成只读链接？</span>
            ))}
          <div className="mp-end">
            <button type="button" className="mp-text" disabled={busy} onClick={() => select('')}>
              {mode === 'share' && link ? '完成' : '取消'}
            </button>
            {!(mode === 'share' && link) && (
              <button
                className={mode === 'delete' ? 'mp-danger' : 'mp-button'}
                disabled={busy || (mode === 'rename' && !name.trim())}
              >
                {mode === 'delete'
                  ? '确认删除'
                  : mode === 'replace'
                    ? '确认替换'
                    : mode === 'share'
                      ? '生成链接'
                      : '保存'}
              </button>
            )}
          </div>
        </form>
      )}
      <Notice error={error} />
    </div>
  );
}
