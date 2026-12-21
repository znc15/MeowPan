import { useCallback, useEffect, useRef } from 'react';
import { api, ApiError, requestData, type JobDTO } from './api';
import { formatError } from './i18n/errors';
import { useApp } from './store';
import { isNonChineseLocale } from './appearance';

export type JobAction = 'pause' | 'retry' | 'cancel' | 'locate';

export function useJobAction(refresh?: () => void) {
  const {
    state: { locale, user },
    jobFeed,
    toast,
    goNav,
    patch,
    refreshUser,
  } = useApp();
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, [jobFeed]);

  return useCallback(
    async (job: JobDTO, action: JobAction) => {
      const en = isNonChineseLocale(locale);
      try {
        if (action === 'locate') {
          const id = job.result?.node_id ?? (await jobFeed.publishedNode(job));
          if (!mounted.current || !jobFeed.current()) return;
          if (typeof id !== 'string' || !id) {
            toast(en ? 'Item not found' : '未找到该文件或文件夹', 'error');
            return;
          }
          const { node } = await api.files.get(id);
          if (!mounted.current || !jobFeed.current()) return;
          goNav('files');
          patch({
            currentFolderId: node.parent_id || 'root',
            selectedIds: new Set([id]),
            inspectedId: id,
            transferMinimized: true,
          });
          void refreshUser();
          return;
        }
        if (job.user_id !== user.id) return;
        const updated =
          action === 'pause'
            ? await requestData<JobDTO>('/api/v1/jobs/' + encodeURIComponent(job.id) + '/pause', {
                method: 'POST',
              })
            : await api.jobs[action](job.id);
        if (!jobFeed.current()) return;
        jobFeed.receive([updated], false, true);
        if (action === 'pause') toast(en ? 'Task paused' : '已暂停任务');
        else if (action === 'cancel') toast(en ? 'Task canceled' : '已取消任务');
        else if (job.status === 'paused') toast(en ? 'Task resumed' : '已继续任务');
        else toast(en ? 'Task resubmitted' : '已重新提交任务');
      } catch (err) {
        if (!jobFeed.current()) return;
        if (err instanceof ApiError && err.status === 409) {
          void jobFeed.restore();
          if (mounted.current) refresh?.();
        }
        toast(formatError(locale, err), 'error');
      }
    },
    [locale, user.id, goNav, patch, jobFeed, refresh, refreshUser, toast],
  );
}
