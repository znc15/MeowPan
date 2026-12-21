import { useState } from 'react';
import { api } from '../../lib/api';
export { useAction, useKeepPrevious, useResource, when, bytes, value } from '../../lib/resources';
export const admin = api.admin;
export type Query = Record<string, string>;
export function useQuery(initial: Query = {}) {
  const [params, setParams] = useState<Query>(initial);
  const change = (name: string, value: string) =>
    setParams((prev) => {
      if ((prev[name] ?? '') === value && (name === 'page' || !prev.page || prev.page === '1'))
        return prev;
      const next = { ...prev, [name]: value };
      if (name !== 'page') delete next.page;
      return next;
    });
  return { params, change, reset: () => setParams(initial) };
}
export type Filters = ReturnType<typeof useQuery>;

export function changed<T extends object>(before: T, after: Partial<T>): Partial<T> {
  const delta: Partial<T> = {};
  for (const key in after) if (before[key] !== after[key]) delta[key] = after[key];
  return delta;
}
