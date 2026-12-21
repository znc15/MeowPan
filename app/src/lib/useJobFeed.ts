import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useSyncExternalStore,
  type Dispatch,
  type SetStateAction,
} from 'react';
import { api, requestData, type JobDTO, type JobPage } from './api';
import { isFileSearch } from './browse';
import type { AppState } from './store';
import { isActive, isTransferJob, jobGroup, moveJobCount, newer } from './transferJob';

type HistoryListener = (jobs: JobDTO[], snapshot: boolean) => void;
type SetApp = Dispatch<SetStateAction<AppState>>;

function transferPage(page: number, filter: 'all' | 'active' | 'completed', signal: AbortSignal) {
  return requestData<JobPage>(`/api/v1/jobs?page=${page}&limit=100&transfers=1&filter=${filter}`, {
    signal,
  });
}

// Only the queue and task history need progress ticks. Keep them out of workspace renders.
function createFeed(owner: string, setState: SetApp) {
  let onRefresh: (parents: Set<string>) => void;
  const listeners = new Set<() => void>();
  const history = new Set<HistoryListener>();
  const rows = new Map<string, JobDTO>();
  const activeFloors = new Map<string, { progress: number; stage: string }>();
  const dismissed = new Map<string, string>();
  let queue: JobDTO[] = [];
  let controller = new AbortController();
  let baseline: { created: string; count: number } | undefined;
  let refreshTimer: number | undefined;
  const published = new Set<string>();

  function smoothActiveJob(job: JobDTO): JobDTO {
    if (!isActive(job)) {
      activeFloors.delete(job.id);
      return job;
    }
    const prevFloor = activeFloors.get(job.id);
    if (!prevFloor) {
      activeFloors.set(job.id, { progress: job.progress, stage: job.stage });
      return job;
    }
    const progress = Math.max(prevFloor.progress, job.progress);
    // Keep stage smooth when an active job briefly returns to queued across a server restart.
    const stage =
      job.status === 'queued' && prevFloor.stage && prevFloor.stage !== 'queued'
        ? prevFloor.stage
        : job.stage || prevFloor.stage;
    activeFloors.set(job.id, { progress, stage });
    if (progress === job.progress && stage === job.stage) return job;
    return { ...job, progress, stage };
  }

  function changed() {
    queue = Array.from(rows.values());
    listeners.forEach((notify) => notify());
  }

  function dismiss(ids: string[]) {
    for (const id of ids) {
      const job = rows.get(id);
      if (!job || isActive(job)) continue;
      dismissed.set(id, job.updated_at);
      rows.delete(id);
    }
    changed();
  }

  function refreshWorkspace(job: JobDTO) {
    if (job.status === 'succeeded')
      published.add(String(job.result?.parent_id || job.payload?.parent_id || 'root'));
    if (refreshTimer !== undefined) return;
    refreshTimer = window.setTimeout(() => {
      refreshTimer = undefined;
      onRefresh(published);
      published.clear();
    }, 300);
  }

  function merge(jobs: JobDTO[], addedCount = 0) {
    let added = false;
    let updated = false;
    for (const [index, rawJob] of jobs.entries()) {
      if (rawJob.user_id !== owner) continue;
      const job = smoothActiveJob(rawJob);
      if (!isTransferJob(job)) continue;
      const prev = rows.get(job.id);
      if (prev && !newer(job, prev)) continue;
      const removed = dismissed.get(job.id);
      if (removed && (!isActive(job) || !newer(job, { updated_at: removed }))) continue;
      // A new root can already be published when the submitter calls refreshJobs.
      const fresh =
        index < addedCount || (baseline && job.created_at.replace(/Z$/, '') > baseline.created);
      if (!prev && !isActive(job) && !fresh) continue;
      if (!prev) added = true;
      rows.set(job.id, job);
      dismissed.delete(job.id);
      updated = true;
      if (prev && jobGroup(prev.status) !== jobGroup(job.status)) {
        setState((s) =>
          s.user.id === owner ? { ...s, jobCounts: moveJobCount(s.jobCounts, prev, job) } : s,
        );
      }
      if (!isActive(job) || (!prev && fresh) || (prev && !isActive(prev))) {
        refreshWorkspace(job);
      }
    }
    if (added) {
      setState((s) =>
        s.user.id !== owner || s.transferForceVisible ? s : { ...s, transferForceVisible: true },
      );
    }
    if (updated) changed();
  }

  // A stream snapshot only contains the newest 200 jobs. Recover active jobs by
  // filter, reading history only if a tracked root finished outside the snapshot.
  async function recover(missing: Set<string>) {
    const { signal } = controller;
    for (const filter of ['active', 'all'] as const) {
      if (filter === 'all' && !missing.size) break;
      for (let page = 1; ; page++) {
        const data = await transferPage(page, filter, signal);
        if (signal.aborted) return;
        merge(data.items);
        for (const item of data.items) missing.delete(item.id);
        if (page >= data.total_pages || (filter === 'all' && !missing.size)) break;
      }
    }
  }

  function missingFrom(jobs: JobDTO[]) {
    const ids = new Set(queue.filter(isActive).map((j) => j.id));
    for (const job of jobs) ids.delete(job.id);
    return ids;
  }

  // Admin rows omit node IDs. Resolve only the signed-in owner's published root on demand.
  async function publishedNode(job: JobDTO) {
    if (!isTransferJob(job) || job.user_id !== owner || job.status !== 'succeeded') return;
    const cached = rows.get(job.id)?.result?.node_id;
    if (cached) return cached;
    const { signal } = controller;
    for (let page = 1; ; page++) {
      const data = await transferPage(page, 'completed', signal);
      const match = data.items.find((item) => item.id === job.id && item.user_id === owner);
      if (match || page >= data.total_pages) return match?.result?.node_id;
    }
  }

  async function loadHead(submitted: boolean) {
    const { signal } = controller;
    try {
      const { items, counts } = submitted
        ? await requestData<JobPage>('/api/v1/jobs?page=1&limit=100&filter=all', { signal })
        : await api.jobs.page(1, 'all', signal);
      if (signal.aborted || items.some((job) => job.user_id !== owner)) return;
      const added = baseline ? Math.max(0, counts.all - baseline.count) : Number(submitted);
      baseline ??= { created: items[0]?.created_at.replace(/Z$/, '') ?? '', count: counts.all };
      const smoothed = items.map(smoothActiveJob);
      merge(smoothed, added);
      setState((s) =>
        s.user.id !== owner ? s : { ...s, backendJobs: smoothed, jobCounts: counts },
      );
      const missing = missingFrom(items);
      if (missing.size || counts.active > items.filter(isActive).length) await recover(missing);
    } catch {
      // A manual refresh or reconnect can restore the queue after a network failure.
    }
  }

  function receive(jobs: JobDTO[], snapshot = false, action = false) {
    const items = jobs.filter((job) => job.user_id === owner).map(smoothActiveJob);
    merge(items, action ? items.length : 0);
    history.forEach((notify) => notify(items, snapshot));
    if (snapshot) {
      const missing = missingFrom(items);
      if (missing.size) void recover(missing).catch(() => {});
    }
  }

  return {
    subscribe(notify: () => void) {
      listeners.add(notify);
      return () => {
        listeners.delete(notify);
      };
    },
    listen(notify: HistoryListener) {
      history.add(notify);
      return () => {
        history.delete(notify);
      };
    },
    queue: () => queue,
    current: () => !controller.signal.aborted,
    active: () => queue.some(isActive),
    publishedNode,
    dismiss,
    merge,
    receive,
    refreshJobs: () => loadHead(true),
    restore: () => loadHead(false),
    start(refresh: typeof onRefresh) {
      onRefresh = refresh;
      controller = new AbortController();
      return () => {
        controller.abort();
        window.clearTimeout(refreshTimer);
        refreshTimer = undefined;
      };
    },
  };
}

export function useJobFeed(
  state: AppState,
  setState: SetApp,
  refreshFiles: () => void,
  refreshQuota: () => void,
) {
  const owner = state.authenticated ? (state.user.id ?? '') : '';
  const view = useRef(state);
  useLayoutEffect(() => {
    view.current = state;
  }, [state]);
  const feed = useMemo(() => createFeed(owner, setState), [owner, setState]);
  useEffect(
    () =>
      feed.start((parents) => {
        const s = view.current;
        if (s.user.id !== owner) return;
        if (
          parents.size &&
          (s.nav !== 'files' ||
            isFileSearch(s) ||
            parents.has(s.currentFolderId) ||
            s.files.some((file) => file.type === 'folder' && parents.has(file.id)))
        ) {
          void refreshFiles();
        }
        void refreshQuota();
      }),
    [owner, feed, refreshFiles, refreshQuota],
  );
  const active = useSyncExternalStore(feed.subscribe, feed.active);
  const restore = !!owner && state.nav !== 'admin';
  const stream = !!owner && (active || state.nav === 'tasks');

  useEffect(() => {
    if (!restore) return;
    const timer = window.setTimeout(() => void feed.restore(), 0);
    return () => window.clearTimeout(timer);
  }, [feed, restore]);
  useEffect(() => feed.merge(state.backendJobs), [feed, state.backendJobs]);

  useEffect(() => {
    if (!stream) return;
    const DISCONNECT_GRACE_MS = 15_000;
    const RECONNECT_DELAYS = [500, 1000, 1500, 2500, 4000, 5000] as const;
    let disposed = false;
    let connected = false;
    let reconnectAttempt = 0;
    let es: EventSource | null = null;
    let graceTimer: number | undefined;
    let reconnectTimer: number | undefined;

    const clearGrace = () => {
      if (graceTimer !== undefined) {
        window.clearTimeout(graceTimer);
        graceTimer = undefined;
      }
    };
    const clearReconnect = () => {
      if (reconnectTimer !== undefined) {
        window.clearTimeout(reconnectTimer);
        reconnectTimer = undefined;
      }
    };

    const onEvent = (event: MessageEvent<string>) => {
      clearGrace();
      reconnectAttempt = 0;
      let data;
      try {
        data = JSON.parse(event.data);
      } catch {
        return;
      }
      if (event.type === 'snapshot' && Array.isArray(data)) feed.receive(data, true);
      else if (event.type === 'job' && typeof data?.id === 'string') feed.receive([data]);
    };

    const connect = () => {
      if (disposed) return;
      clearReconnect();
      const current = new EventSource(api.jobs.streamUrl(), { withCredentials: true });
      es = current;
      current.onopen = () => {
        if (disposed || es !== current) return;
        clearGrace();
        reconnectAttempt = 0;
        const reconnect = connected;
        setState((s) =>
          !s.jobsDisconnected && !reconnect
            ? s
            : { ...s, jobsDisconnected: false, jobsReconnect: s.jobsReconnect + Number(reconnect) },
        );
        connected = true;
        if (reconnect) {
          void feed.restore();
        }
      };
      current.onerror = () => {
        if (disposed || es !== current) return;
        if (graceTimer === undefined) {
          graceTimer = window.setTimeout(() => {
            graceTimer = undefined;
            if (!disposed) {
              setState((s) => (s.jobsDisconnected ? s : { ...s, jobsDisconnected: true }));
            }
          }, DISCONNECT_GRACE_MS);
        }
        // HTTP 502/503/504 during server restart transitions EventSource to CLOSED;
        // reopen silently so brief restarts recover without flashing a disconnect banner.
        if (current.readyState === EventSource.CLOSED) {
          current.close();
          if (es === current) es = null;
          const delay = RECONNECT_DELAYS[Math.min(reconnectAttempt, RECONNECT_DELAYS.length - 1)];
          reconnectAttempt++;
          clearReconnect();
          reconnectTimer = window.setTimeout(() => {
            reconnectTimer = undefined;
            connect();
          }, delay);
        }
      };
      current.addEventListener('snapshot', onEvent);
      current.addEventListener('job', onEvent);
    };

    connect();
    return () => {
      disposed = true;
      clearGrace();
      clearReconnect();
      es?.close();
      es = null;
    };
  }, [feed, stream, setState]);

  return feed;
}
