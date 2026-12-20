import { useCallback, useEffect, useRef, useState } from 'react';
import { mapNodeDTO, useApp } from '../../lib/store';
import { fileQuery, browseFiles } from '../../lib/browse';
import { formatError } from '../../lib/i18n/errors';
import type { FileItem } from '../../lib/types';
import { editable } from './FileExtras';

function previewable(file: FileItem) {
  return (
    file.type === 'image' ||
    file.type === 'video' ||
    file.type === 'pdf' ||
    ((file.type === 'doc' || file.type === 'code') && editable(file))
  );
}

type Page = { items: FileItem[]; offset: number; total: number };

export default function usePreviewNavigation(file: FileItem) {
  const { state, toast } = useApp();
  const [active, select] = useState(file);
  const [slice, setSlice] = useState<Page>();
  const [pending, setPending] = useState(false);
  const controller = useRef<AbortController | null>(null);
  const origin = fileQuery(state);
  const multiple =
    !!origin && !!state.filePage && state.filePage.total > state.files.length && previewable(file);
  const { policies, locale } = state;

  const load = useCallback(
    async (id: string, pageNumber?: number, backward = false) => {
      controller.current?.abort();
      const { signal } = (controller.current = new AbortController());
      const query = new URLSearchParams(origin);
      query.delete('with_tags');
      query.set('preview_only', 'true');
      if (pageNumber) query.set('page', String(pageNumber));
      else query.set('locate_id', id);
      setPending(true);
      try {
        const { page, data } = await browseFiles(query, signal);
        if (signal.aborted) return;
        const items = data.map((node) => mapNodeDTO(node, policies));
        const target = pageNumber
          ? backward
            ? items.at(-1)
            : items[0]
          : items.find((n) => n.id === id);
        if (!target) return;
        setSlice({ items, offset: page.offset, total: page.total });
        if (pageNumber) select(target);
      } catch (error) {
        if (!signal.aborted) toast(formatError(locale, error), 'error');
      } finally {
        if (!signal.aborted) setPending(false);
      }
    },
    [origin, locale, policies, toast],
  );

  useEffect(() => {
    if (!multiple) return;
    const timer = window.setTimeout(() => void load(file.id), 0);
    return () => {
      window.clearTimeout(timer);
      controller.current?.abort();
    };
  }, [file.id, multiple, load]);

  const items = slice?.items ?? state.files.filter(previewable);
  const index = items.findIndex((n) => n.id === active.id);
  const position = index < 0 ? -1 : (slice?.offset ?? 0) + index;
  const total = slice?.total ?? items.length;
  const listed = state.files.find((n) => n.id === active.id) ?? items[index];
  const current = listed && (listed.version ?? 0) >= (active.version ?? 0) ? listed : active;

  function jump(direction: -1 | 1) {
    if (pending || index < 0 || position + direction < 0 || position + direction >= total) return;
    const target = items[index + direction];
    if (target) select(target);
    else if (slice)
      void load(
        active.id,
        Math.floor(slice.offset / state.workspacePrefs.page_size) + 1 + direction,
        direction === -1,
      );
  }

  return {
    current,
    select,
    position,
    total,
    pending,
    previous: !pending && position > 0 ? () => jump(-1) : undefined,
    next: !pending && position >= 0 && position + 1 < total ? () => jump(1) : undefined,
  };
}
