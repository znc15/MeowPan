import { useEffect, useRef, useState } from 'react';
import type { AdminPolicy, ProbeResultDTO } from '../../lib/api';
import { formatError } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import { admin } from './data';

interface View {
  source: AdminPolicy[];
  policies: AdminPolicy[];
  errors: Map<string, string>;
  checked: Set<string>;
  refreshError?: string;
}

function initial(source: AdminPolicy[]): View {
  return { source, policies: source, errors: new Map(), checked: new Set() };
}

interface Progress {
  total: number;
  done: number;
  active: string[];
}

export function usePolicyChecks(source: AdminPolicy[]) {
  const { locale } = useApp().state;
  const [view, setView] = useState(() => initial(source));
  const [progress, setProgress] = useState<Progress>();
  const running = useRef(false);
  useEffect(
    () => () => {
      running.current = false;
    },
    [],
  );
  if (view.source !== source) setView(initial(source));

  async function run(targets: AdminPolicy[] = [], keepChecks = false) {
    if (running.current) return;
    running.current = true;
    const total = targets.length;
    const queue = targets.values();
    const results = new Map<string, ProbeResultDTO>();
    const errors = new Map(view.errors);
    const checked = keepChecks ? new Set(view.checked) : new Set<string>();
    setProgress({ total, done: 0, active: [] });

    async function worker() {
      for (const { id } of queue) {
        if (!running.current) return;
        setProgress((p) => p && { ...p, active: [...p.active, id] });
        checked.add(id);
        try {
          results.set(id, await admin.probePolicy(id));
          errors.delete(id);
        } catch (error) {
          errors.set(id, formatError(locale, error));
        }
        if (!running.current) return;
        setProgress(
          (p) => p && { ...p, done: p.done + 1, active: p.active.filter((key) => key !== id) },
        );
      }
    }

    // Commit the snapshot together so status filters don't move rows between pages mid-run.
    await Promise.all(Array.from({ length: Math.min(3, total) }, worker));
    if (!running.current) return;
    const next = total ? { source, errors, checked } : view;
    try {
      const policies = await admin.listPolicies();
      if (!running.current) return;
      // A missing last_probe may mean the configuration changed during a check.
      setView({ ...next, policies, refreshError: undefined });
    } catch (error) {
      if (!running.current) return;
      const policies = view.policies.map((p) =>
        results.has(p.id) ? { ...p, last_probe: results.get(p.id) } : p,
      );
      setView({ ...next, policies, refreshError: formatError(locale, error) });
    } finally {
      running.current = false;
      setProgress(undefined);
    }
  }
  return { ...view, progress, run };
}
