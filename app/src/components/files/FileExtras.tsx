import { useCallback, useState } from 'react';
import { api } from '../../lib/api';
import { useApp } from '../../lib/store';
import { useResource, useAction, value, expiry, when } from '../../lib/resources';
import { Notice, Readout, CopyValue, Expiration, Popup } from '../ui/Common';
import Pagination, { usePagination } from '../ui/Pagination';
import type { FileItem } from '../../lib/types';
import { inspectorCopy } from './inspectorLocale';

export function editable(f: FileItem) {
  return (
    f.type === 'code' ||
    f.mimeType?.startsWith('text/') ||
    f.mimeType === 'application/json' ||
    /\.(txt|md|markdown|csv|log|json|ini|rst|conf)$/i.test(f.name)
  );
}

export function DirectLinks({ file }: { file: FileItem }) {
  const { state } = useApp();
  const copy = inspectorCopy[state.locale];
  const links = useResource(useCallback(() => api.files.directLinks.list(file.id), [file.id]));
  const [last, setLast] = useState(links.data);
  if (links.data && links.data !== last) setLast(links.data);
  const linkPage = usePagination(links.data ?? last ?? [], 5, file.id);
  const action = useAction();
  const disabled =
    state.features.public_share_enabled === false || !state.features.download_enabled;
  return (
    <Popup title={copy.directLinkTitle}>
      <h3 className="select-text [overflow-wrap:anywhere]">{file.name}</h3>
      {disabled ? (
        <div role="status" className="mp-status-warn rounded-[8px] px-3 py-2 text-[12px]">
          {copy.directLinkUnavailable}
        </div>
      ) : (
        <form
          data-direct-link-form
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
              copy.directLinkCreated,
              () => {
                linkPage.setPage(1);
                links.reload();
              },
            );
          }}
        >
          <div className="mp-grid sm:!grid-cols-2">
            <label className="mp-field">
              {copy.downloadLimit}
              <input
                type="number"
                name="limit"
                min={0}
                inputMode="numeric"
                placeholder={copy.unlimited}
              />
            </label>
            <Expiration label={copy.expiresOptional} />
          </div>
          <button disabled={action.busy} className="mp-button">
            {copy.createDirectLink}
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
              <div className="mp-line" key={l.id} data-direct-link-item={l.id}>
                <CopyValue text={location.origin + new URL(l.url, location.origin).pathname} />
                <div className="mp-split">
                  <small>
                    {copy.linkUsage(l.downloads, l.max_downloads)}{' '}
                    {l.expires_at
                      ? copy.linkExpiresAt(when(l.expires_at, state.locale))
                      : copy.linkNoExpiry}
                  </small>
                  <button
                    className="mp-danger"
                    data-revoke-direct-link={l.id}
                    disabled={action.busy}
                    onClick={() =>
                      void action.run(
                        () => api.files.directLinks.revoke(l.id),
                        copy.directLinkRevoked,
                        links.reload,
                      )
                    }
                  >
                    {copy.revoke}
                  </button>
                </div>
              </div>
            ))
          ) : (
            <div className="mp-empty">{copy.noDirectLinks}</div>
          )
        }
      </Readout>
    </Popup>
  );
}
