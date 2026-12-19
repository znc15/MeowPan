import { useEffect, useState } from 'react';
import {
  requestData,
  formatApiErrorMessage,
  query,
  type AdminQuery,
  type RecordPage,
} from '../lib/api';
import type { StoragePolicy } from '../lib/types';

interface Hint {
  policy_id: string;
  effective_policy_id: string;
  source: 'folder' | 'ancestor' | 'default' | 'weighted' | 'file';
  folder_name: string;
  can_migrate: boolean;
}

const policyPath = (id: string) => '/api/v1/files/' + encodeURIComponent(id) + '/policy';

export function usePolicyHint(id: string) {
  const [result, setResult] = useState<{ id: string; hint?: Hint; error?: string }>();
  useEffect(() => {
    if (!id) return;
    let active = true;
    const refresh = () =>
      requestData<Hint>(policyPath(id))
        .then((hint) => {
          if (active) setResult({ id, hint });
        })
        .catch((e) => {
          if (active) setResult({ id, error: formatApiErrorMessage(e) });
        });
    void refresh();
    window.addEventListener('policy-change', refresh);
    return () => {
      active = false;
      window.removeEventListener('policy-change', refresh);
    };
  }, [id]);
  return result?.id === id ? result : { id };
}
export function describePolicy(hint: Hint, policies: StoragePolicy[]) {
  const name = policies.find((p) => p.id === hint.effective_policy_id)?.label;
  if (hint.source === 'weighted') return '按权重分配';
  if (!name) return '自动选择';
  if (hint.source === 'ancestor') return name + ' / 继承自 ' + hint.folder_name;
  if (hint.source === 'folder') return name + ' / 目录首选';
  return name + ' / 用户组默认';
}

export interface PolicyBatch {
  id: string;
  kind: 'move' | 'import';
  target_id: string;
  owner_id: string;
  created_at: string;
  status: 'preview' | 'queued' | 'running' | 'failed' | 'succeeded' | 'canceled' | 'paused';
  reason: string;
  items: Array<{
    position: number;
    name: string;
    node_id: string;
    version_no: number;
    size_bytes: string;
    status: 'pending' | 'conflict' | 'done' | 'failed';
    message: string;
  }>;
}
export const statusLabels = {
  preview: '待确认',
  queued: '排队中',
  running: '执行中',
  failed: '执行失败',
  succeeded: '已完成',
  canceled: '已取消',
  paused: '已暂停',
  pending: '待处理',
  conflict: '跳过',
  done: '完成',
};
const base = '/api/v1/policy-batches';
export const policyApi = {
  save: async (id: string, policy_id: string) => {
    await requestData<Hint>(policyPath(id), { method: 'PUT', body: { policy_id } });
    window.dispatchEvent(new Event('policy-change'));
  },
  list: (params?: AdminQuery) =>
    requestData<
      RecordPage & {
        roots: string[];
        batches: Omit<PolicyBatch, 'items'>[];
      }
    >(base + query(params)),
  preview: (body: Record<string, unknown>) =>
    requestData<PolicyBatch>(base, { method: 'POST', body }),
  load: (id: string) => requestData<PolicyBatch>(base + '/' + encodeURIComponent(id)),
  run: (id: string) =>
    requestData<PolicyBatch>(base + '/' + encodeURIComponent(id) + '/run', { method: 'POST' }),
};

export function usePolicyBatch() {
  const [batch, show] = useState<PolicyBatch>();
  const [error, fail] = useState('');
  const pending = batch?.status === 'running' || batch?.status === 'queued';
  useEffect(() => {
    if (!batch || !pending) return;
    let active = true;
    const timer = setTimeout(() => {
      void policyApi
        .load(batch.id)
        .then((data) => {
          if (active) {
            show(data);
            fail('');
          }
        })
        .catch((e) => {
          if (active) fail(formatApiErrorMessage(e));
        });
    }, 1500);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [batch, pending]);
  return { batch, show, pending, error };
}
