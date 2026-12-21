import { useCallback, useState } from 'react';
import { Link2 } from 'lucide-react';
import { CopyButton, Notice, Popup, Readout } from '../components/ui/Common';
import { api, apiUrl, type DirectLink } from '../lib/api';
import { expiry, useAction, useResource, value, when } from '../lib/resources';
import { useApp } from '../lib/store';
import type { FileItem } from '../lib/types';
import { isNonChineseLocale } from '../lib/appearance';

function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

function LinkAddress({ link }: { link: DirectLink }) {
  const en = isNonChineseLocale(useApp().state.locale);
  const [path, setPath] = useState('');
  const parts = path.normalize('NFC').split('/');
  const invalid =
    path !== '' &&
    parts.some(
      (part) =>
        !part ||
        part === '.' ||
        part === '..' ||
        /[\\:]/.test(part) ||
        new TextEncoder().encode(part).length > 255,
    );
  const prefix = new URL(apiUrl(new URL(link.url, location.origin).pathname), location.origin).href;
  const address = prefix + parts.map(encodeURIComponent).join('/');
  return (
    <div className="grid min-w-0 gap-2">
      <label className="mp-field">
        {en ? 'Relative file path' : '文件相对路径'}
        <input
          placeholder={en ? 'e.g. images/cover.png' : '例如 图片/封面.png'}
          value={path}
          onChange={(e) => setPath(e.target.value)}
          spellCheck={false}
          autoComplete="off"
          aria-invalid={invalid}
        />
      </label>
      {invalid ? (
        <span role="alert" className="text-xs text-[var(--rx-red-11)]">
          {en
            ? 'Enter a file path within this folder, using / between names.'
            : '请输入目录内的文件路径，用 / 分隔各级名称'}
        </span>
      ) : (
        <div className="mp-copy flex-wrap">
          <code className="break-all !text-xs">{address}</code>
          <CopyButton
            key={address}
            text={address}
            label={
              path
                ? en
                  ? 'Copy file link'
                  : '复制文件直链'
                : en
                  ? 'Copy folder prefix'
                  : '复制目录前缀'
            }
          />
        </div>
      )}
    </div>
  );
}

function DirectoryLinkDialog({ file }: { file: FileItem }) {
  const { state } = useApp();
  const en = isNonChineseLocale(state.locale);
  const links = useResource(useCallback(() => api.files.directLinks.list(file.id), [file.id]));
  const action = useAction();
  const [now] = useState(() => Date.now());
  const enabled = state.features.public_share_enabled !== false && state.features.download_enabled;
  return (
    <Popup title={en ? 'Folder link' : '目录直链'}>
      <h3 className="select-text font-semibold [overflow-wrap:anywhere]">{file.name}</h3>
      {enabled ? (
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
              en ? 'Folder link created' : '目录直链已创建',
              links.reload,
            );
          }}
        >
          <div className="mp-grid sm:!grid-cols-[2fr_3fr]">
            <label className="mp-field">
              {en ? 'Folder download limit' : '全目录下载上限'}
              <input
                type="number"
                name="limit"
                min={1}
                max={Number.MAX_SAFE_INTEGER}
                placeholder={en ? 'Unlimited' : '不限次数'}
              />
            </label>
            <label className="mp-field">
              {en ? 'Expires' : '到期时间'}
              <input
                type="datetime-local"
                name="expires_at"
                required
                min={localMinute(new Date(now + 60000))}
                defaultValue={localMinute(new Date(now + 7 * 86400000))}
              />
            </label>
          </div>
          <button className="mp-button" disabled={action.busy}>
            {en ? 'Create folder link' : '创建目录直链'}
          </button>
        </form>
      ) : (
        <p className="mp-sub">
          {en ? 'Public sharing or downloads are disabled' : '公开分享或下载已关闭'}
        </p>
      )}
      <Notice error={action.error} />
      <Readout source={links}>
        {(items) =>
          items.length ? (
            items.map((link) => {
              const expired = link.expires_at && Date.parse(link.expires_at) <= now;
              const exhausted = link.max_downloads > 0 && link.downloads >= link.max_downloads;
              return (
                <div key={link.id} className="mp-line grid min-w-0 gap-2">
                  <div className="mp-split">
                    <div>
                      <div className="font-medium tabular-nums">
                        {en
                          ? `Downloads: ${link.downloads} / ${link.max_downloads || 'Unlimited'}`
                          : `已下载 ${link.downloads} / ${link.max_downloads || '不限'} 次`}
                      </div>
                      <small>
                        {expired
                          ? en
                            ? 'Expired'
                            : '已过期'
                          : exhausted
                            ? en
                              ? 'Limit reached'
                              : '已达上限'
                            : en
                              ? 'Expires ' + when(link.expires_at)
                              : when(link.expires_at) + ' 到期'}
                      </small>
                    </div>
                    <button
                      type="button"
                      className="mp-danger"
                      disabled={action.busy}
                      onClick={() =>
                        void action.run(
                          () => api.files.directLinks.revoke(link.id),
                          en ? 'Folder link revoked' : '目录直链已撤销',
                          links.reload,
                        )
                      }
                    >
                      {en ? 'Revoke' : '撤销'}
                    </button>
                  </div>
                  {enabled && !expired && !exhausted && <LinkAddress link={link} />}
                </div>
              );
            })
          ) : (
            <div className="mp-empty">{en ? 'No folder links' : '暂无目录直链'}</div>
          )
        }
      </Readout>
    </Popup>
  );
}

export default function DirectoryLinks({ file }: { file: FileItem }) {
  const { openModal, state } = useApp();
  if (file.type !== 'folder') return null;
  return (
    <button type="button" onClick={() => openModal(<DirectoryLinkDialog file={file} />)}>
      <Link2 size={16} aria-hidden="true" />
      {isNonChineseLocale(state.locale) ? 'Folder link' : '目录直链'}
    </button>
  );
}
