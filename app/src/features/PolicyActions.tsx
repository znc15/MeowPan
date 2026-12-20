import { useEffect, useState } from 'react';
import Select from '../components/ui/Select';
import { useAction, bytes } from '../lib/resources';
import { useApp } from '../lib/store';
import type { FileItem } from '../lib/types';
import { policyApi, usePolicyBatch, usePolicyHint } from './policyApi';
import { fileToolsMessages, localizedApiText } from './fileToolsLocale';

export default function PolicyActions({ file }: { file: FileItem }) {
  return <PolicyEditor key={file.id} file={file} />;
}

function PolicyEditor({ file }: { file: FileItem }) {
  const { state, refreshFiles } = useApp();
  const locale = state.locale;
  const t = fileToolsMessages[locale].policy;
  const { hint, error } = usePolicyHint(file.id);
  const action = useAction();
  const { batch, show, pending, error: batchError } = usePolicyBatch();
  const [target, choose] = useState('');
  const [reason, change] = useState('');
  const folder = file.type === 'folder';
  const admin = state.user.role === 'admin';
  const options = Object.fromEntries(
    state.policies
      .filter((p) => p.enabled && p.id && (folder || p.id !== file.policyId))
      .map((p) => [p.id, p.label]),
  );
  useEffect(() => {
    if (batch?.status === 'succeeded') void refreshFiles();
  }, [batch?.status, refreshFiles]);
  if (error) {
    return (
      <section className="mp-hairline-t mt-3 min-w-0 py-3 text-[13px] md-text">
        <div role="alert" className="flex flex-wrap items-center gap-2 text-[12px] md-text-variant">
          <span className="min-w-0 break-words">
            {localizedApiText(locale, error, t.loadError)}
          </span>
          <button
            type="button"
            className="md-btn-text rounded-lg px-2 py-1 text-[12px] font-semibold whitespace-nowrap"
            onClick={() => window.dispatchEvent(new Event('policy-change'))}
          >
            {t.retry}
          </button>
        </div>
      </section>
    );
  }
  if (
    !hint ||
    file.locked ||
    (!folder && (!hint.can_migrate || (!Object.keys(options).length && !batch)))
  )
    return null;
  const policyName = state.policies.find((p) => p.id === hint.effective_policy_id)?.label;
  const description =
    hint.source === 'weighted'
      ? t.weighted
      : !policyName
        ? t.automatic
        : hint.source === 'ancestor'
          ? `${policyName} / ${t.inheritFrom(hint.folder_name)}`
          : hint.source === 'folder'
            ? `${policyName} / ${t.folderSource}`
            : `${policyName} / ${t.groupDefault}`;
  const pendingItems =
    batch?.items.filter((i) => i.status === 'pending' || i.status === 'failed') ?? [];
  return (
    <section
      data-policy-actions
      className="mp-hairline-t mt-3 min-w-0 space-y-2 py-3 text-[13px] md-text [&_.mp-select]:w-full"
    >
      {folder ? (
        <>
          <h3 className="font-semibold">{t.folderTitle}</h3>
          <Select
            label={t.folderLabel}
            options={{ '': t.inherit, ...options }}
            value={hint.policy_id}
            disabled={action.busy}
            onChange={(id) => void action.run(() => policyApi.save(file.id, id), t.saveDone)}
          />
          {!hint.policy_id && (
            <p className="text-[12px] break-words md-text-variant">{description}</p>
          )}
        </>
      ) : (
        <>
          <h3 className="font-semibold">{t.fileTitle}</h3>
          {!batch ? (
            <div className="min-w-0 space-y-2">
              <Select
                label={t.targetLabel}
                options={{ '': t.chooseTarget, ...options }}
                value={target}
                onChange={choose}
                disabled={action.busy}
              />
              {admin && (
                <input
                  value={reason}
                  onChange={(e) => change(e.target.value)}
                  className="md-ctrl md-container-high w-full min-w-0 p-2"
                  aria-label={t.reasonLabel}
                  maxLength={500}
                  placeholder={t.reasonLabel}
                />
              )}
              <button
                className="md-btn-text rounded-lg px-2 py-1.5 text-[12px] font-semibold whitespace-nowrap disabled:opacity-50"
                disabled={!target || action.busy || (admin && !reason.trim())}
                type="button"
                onClick={() =>
                  void action.run(
                    async () =>
                      show(
                        await policyApi.preview({
                          kind: 'move',
                          target_id: target,
                          node_ids: [file.id],
                          reason,
                        }),
                      ),
                    '',
                  )
                }
              >
                {t.preview}
              </button>
            </div>
          ) : (
            <>
              <p className="min-w-0 break-words">
                {state.policies.find((p) => p.id === batch.target_id)?.label || t.unknownTarget} /{' '}
                {t.status[batch.status] || batch.status}
              </p>
              <ul className="max-h-48 space-y-1 overflow-auto text-[12px] md-text-variant">
                {batch.items.map((i) => (
                  <li
                    className="flex flex-wrap justify-between gap-x-2 gap-y-1 py-1"
                    key={i.position}
                  >
                    <span className="min-w-0 break-words">
                      {t.version(i.version_no ? String(i.version_no) : t.current)} /{' '}
                      {bytes(i.size_bytes, locale)}
                    </span>
                    <span className="min-w-0 break-words text-end">
                      {localizedApiText(
                        locale,
                        i.message || t.status[i.status] || i.status,
                        t.actionError,
                      )}
                    </span>
                  </li>
                ))}
              </ul>
              {!pending && (
                <div className="flex flex-wrap gap-2">
                  {!!pendingItems.length && (
                    <button
                      className="md-btn-filled rounded-lg px-3 py-2 text-[12px] font-semibold whitespace-nowrap"
                      type="button"
                      disabled={action.busy}
                      onClick={() =>
                        void action.run(async () => show(await policyApi.run(batch.id)), '')
                      }
                    >
                      {batch.status === 'preview' ? t.confirm : t.retry}
                    </button>
                  )}
                  <button
                    className="md-btn-text rounded-lg px-2 py-1.5 text-[12px] font-semibold whitespace-nowrap"
                    type="button"
                    disabled={action.busy}
                    onClick={() => show(undefined)}
                  >
                    {t.close}
                  </button>
                </div>
              )}
            </>
          )}
        </>
      )}
      {(action.error || batchError) && (
        <p
          role="alert"
          className="flex flex-wrap items-center gap-2 text-[12px] text-[var(--rx-red-11)]"
        >
          <span className="min-w-0 break-words">
            {localizedApiText(locale, action.error || batchError || '', t.actionError)}
          </span>
          {batchError && batch && (
            <button
              type="button"
              className="md-btn-text shrink-0 rounded-lg px-2 py-1 text-[12px] font-semibold whitespace-nowrap"
              onClick={() => void action.run(async () => show(await policyApi.load(batch.id)), '')}
            >
              {t.refresh}
            </button>
          )}
        </p>
      )}
    </section>
  );
}
