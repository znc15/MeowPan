import { useEffect, useState } from 'react';
import Select from '../components/ui/Select';
import { useAction, bytes } from '../lib/resources';
import { useApp } from '../lib/store';
import type { FileItem } from '../lib/types';
import {
  describePolicy,
  policyApi,
  statusLabels,
  usePolicyBatch,
  usePolicyHint,
} from './policyApi';

export default function PolicyActions({ file }: { file: FileItem }) {
  return <PolicyEditor key={file.id} file={file} />;
}

function PolicyEditor({ file }: { file: FileItem }) {
  const { state, refreshFiles } = useApp();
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
  if (error) return <p className="text-[12px] md-text-variant">{error}</p>;
  if (
    !hint ||
    file.locked ||
    (!folder && (!hint.can_migrate || (!Object.keys(options).length && !batch)))
  )
    return null;
  const pendingItems =
    batch?.items.filter((i) => i.status === 'pending' || i.status === 'failed') ?? [];
  return (
    <section className="mp-hairline-t mt-3 py-3 space-y-2 text-[13px] md-text [&_.mp-select]:w-full">
      {folder ? (
        <>
          <h3 className="font-semibold">新文件存储位置</h3>
          <Select
            label="目录首选存储"
            options={{ '': '继承上级', ...options }}
            value={hint.policy_id}
            disabled={action.busy}
            onChange={(id) =>
              void action.run(() => policyApi.save(file.id, id), '已更新目录首选存储')
            }
          />
          {!hint.policy_id && (
            <p className="text-[12px] md-text-variant break-words">
              {describePolicy(hint, state.policies)}
            </p>
          )}
        </>
      ) : (
        <>
          <h3 className="font-semibold">迁移文件与历史版本</h3>
          {!batch ? (
            <div className="space-y-2">
              <Select
                label="目标存储"
                options={{ '': '选择目标存储', ...options }}
                value={target}
                onChange={choose}
                disabled={action.busy}
              />
              {admin && (
                <input
                  value={reason}
                  onChange={(e) => change(e.target.value)}
                  className="md-ctrl md-container-high w-full p-2"
                  aria-label="操作理由"
                  maxLength={500}
                  placeholder="操作理由"
                />
              )}
              <button
                className="md-btn-text px-2 py-1.5 disabled:opacity-50"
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
                预览迁移
              </button>
            </div>
          ) : (
            <>
              <p>
                {state.policies.find((p) => p.id === batch.target_id)?.label} /{' '}
                {statusLabels[batch.status]}
              </p>
              <ul className="max-h-48 overflow-auto text-[12px] md-text-variant">
                {batch.items.map((i) => (
                  <li className="flex justify-between gap-2 py-1" key={i.position}>
                    <span>
                      版本 {i.version_no || '当前'} / {bytes(i.size_bytes)}
                    </span>
                    <span>{i.message || statusLabels[i.status]}</span>
                  </li>
                ))}
              </ul>
              {!pending && (
                <div className="flex gap-2">
                  {!!pendingItems.length && (
                    <button
                      className="md-btn-filled px-3 py-2"
                      type="button"
                      disabled={action.busy}
                      onClick={() =>
                        void action.run(async () => show(await policyApi.run(batch.id)), '')
                      }
                    >
                      {batch.status === 'preview' ? '确认迁移' : '重试'}
                    </button>
                  )}
                  <button
                    className="md-btn-text px-2 py-1.5"
                    type="button"
                    disabled={action.busy}
                    onClick={() => show(undefined)}
                  >
                    关闭
                  </button>
                </div>
              )}
            </>
          )}
        </>
      )}
      {(action.error || batchError) && (
        <p role="alert" className="text-[12px] text-[var(--rx-red-11)]">
          {action.error || batchError}
          {batchError && batch && (
            <button
              type="button"
              className="md-btn-text ml-2"
              onClick={() => void action.run(async () => show(await policyApi.load(batch.id)), '')}
            >
              刷新
            </button>
          )}
        </p>
      )}
    </section>
  );
}
