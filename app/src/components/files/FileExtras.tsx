import { useCallback, useState } from 'react';
import { api } from '../../lib/api';
import { useApp } from '../../lib/store';
import { useResource, useAction, value, expiry, when } from '../../lib/resources';
import { Notice, Readout, CopyValue, Expiration, Popup } from '../ui/Common';
import Pagination, { usePagination } from '../ui/Pagination';
import type { FileItem } from '../../lib/types';

export function editable(f: FileItem) {
  return (
    f.type === 'code' ||
    f.mimeType?.startsWith('text/') ||
    f.mimeType === 'application/json' ||
    /\.(txt|md|markdown|csv|log|json|ini|rst|conf)$/i.test(f.name)
  );
}
export function TextPreview({ file }: { file: FileItem }) {
  const { refreshFiles, refreshUser, set } = useApp();
  const [editing, edit] = useState(false);
  const [draft, change] = useState('');
  const [version, update] = useState(file.version);
  const a = useAction();
  const load = useCallback(async () => {
    const res = await fetch(api.files.previewUrl(file.id) + '?version=' + version, {
      credentials: 'include',
      cache: 'no-store',
    });
    if (!res.ok) throw Error('读取文本失败 (' + res.status + ')');
    const text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(
      await res.arrayBuffer(),
    );
    if (text.includes('\u0000')) throw Error('请下载后使用本地编辑器打开此文件');
    return text;
  }, [file.id, version]);
  const content = useResource(load);
  const detail = useResource(useCallback(() => api.files.get(file.id), [file.id]));
  return (
    <div className="mp-stack">
      <Readout source={content}>
        {(text) => (
          <>
            {editing ? (
              <textarea
                className="mp-input font-mono"
                rows={14}
                spellCheck={false}
                autoFocus
                aria-label="文本内容"
                value={draft}
                onChange={(e) => change(e.target.value)}
              />
            ) : (
              <pre className="md-sheet max-h-[44dvh] min-h-40 overflow-auto whitespace-pre-wrap break-all p-4 font-mono text-[13px]">
                {text}
              </pre>
            )}
            <div className="mp-split">
              <span className="mp-sub">
                版本 {version ?? '暂无数据'}
                {detail.data ? ' / 共 ' + detail.data.versions.length + ' 个版本' : ''}
              </span>
              {editing ? (
                <div className="mp-row">
                  <button className="mp-text" disabled={a.busy} onClick={() => edit(false)}>
                    取消
                  </button>
                  <button
                    className="mp-button"
                    disabled={a.busy || draft === text}
                    onClick={() =>
                      void a.run(async () => {
                        if (new Blob([JSON.stringify({ content: draft })]).size > 2097152)
                          throw Error('内容过大，请缩减后保存或下载到本地编辑');
                        const n = await api.files.saveContent(file.id, draft, version);
                        set('inspectedId', file.id);
                        update(n.version);
                        edit(false);
                        detail.reload();
                        await Promise.all([refreshFiles(), refreshUser()]);
                      }, '新版本已保存')
                    }
                  >
                    保存为新版本
                  </button>
                </div>
              ) : (
                <button
                  className="mp-tonal"
                  disabled={file.locked}
                  onClick={() => {
                    change(text);
                    edit(true);
                  }}
                >
                  编辑
                </button>
              )}
            </div>
          </>
        )}
      </Readout>
      <Notice error={a.error || detail.error} />
    </div>
  );
}
export function DirectLinks({ file }: { file: FileItem }) {
  const { state } = useApp();
  const en = state.locale === 'en-US';
  const links = useResource(useCallback(() => api.files.directLinks.list(file.id), [file.id]));
  const [last, setLast] = useState(links.data);
  if (links.data && links.data !== last) setLast(links.data);
  const linkPage = usePagination(links.data ?? last ?? [], 5, file.id);
  const action = useAction();
  return (
    <Popup title={en ? 'Direct link' : '获取直链'}>
      <h3 className="select-text [overflow-wrap:anywhere]">{file.name}</h3>
      {state.features.public_share_enabled !== false && state.features.download_enabled && (
        <form
          className="mp-stack"
          onSubmit={(e) => {
            e.preventDefault();
            const data = new FormData(e.currentTarget);
            void action.run(
              () =>
                api.files.directLinks.create(file.id, {
                  max_downloads: Number(value(data, 'limit')),
                  expires_at: expiry(data),
                }),
              en ? 'Direct link created' : '直链已创建',
              () => {
                linkPage.setPage(1);
                links.reload();
              },
            );
          }}
        >
          <div className="mp-grid sm:!grid-cols-2">
            <label className="mp-field">
              {en ? 'Download limit' : '最大下载次数'}
              <input type="number" name="limit" min={0} placeholder={en ? 'Unlimited' : '不限'} />
            </label>
            <Expiration label={en ? 'Expires (optional)' : undefined} />
          </div>
          <button disabled={action.busy} className="mp-button">
            {en ? 'Create direct link' : '创建直链'}
          </button>
        </form>
      )}
      <Notice error={action.error} />
      <Pagination
        page={linkPage.page}
        pages={linkPage.pages}
        total={linkPage.total}
        onChange={linkPage.setPage}
        disabled={action.busy || !links.data}
      />
      <Readout source={links}>
        {(items) =>
          items.length ? (
            linkPage.items.map((l) => (
              <div className="mp-line" key={l.id}>
                <CopyValue text={location.origin + new URL(l.url, location.origin).pathname} />
                <div className="mp-split">
                  <small>
                    {en
                      ? `Downloads: ${l.downloads} / ${l.max_downloads || 'Unlimited'}`
                      : `已下载 ${l.downloads} / ${l.max_downloads || '不限'} 次`}{' '}
                    {l.expires_at
                      ? en
                        ? 'Expires ' + when(l.expires_at)
                        : when(l.expires_at) + ' 到期'
                      : en
                        ? 'No expiry'
                        : '长期有效'}
                  </small>
                  <button
                    className="mp-danger"
                    disabled={action.busy}
                    onClick={() =>
                      void action.run(
                        () => api.files.directLinks.revoke(l.id),
                        en ? 'Direct link revoked' : '直链已撤销',
                        links.reload,
                      )
                    }
                  >
                    {en ? 'Revoke' : '撤销'}
                  </button>
                </div>
              </div>
            ))
          ) : (
            <div className="mp-empty">{en ? 'No direct links' : '暂无直链'}</div>
          )
        }
      </Readout>
    </Popup>
  );
}
