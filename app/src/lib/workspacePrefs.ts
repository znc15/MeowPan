export type WorkspacePrefs = {
  default_view: 'list' | 'grid';
  default_sort: 'updatedAt' | 'name' | 'size';
  default_direction: 'asc' | 'desc';
  page_size: 25 | 50 | 100;
  show_details: boolean;
  upload_slots: 1 | 2 | 3;
  minimize_uploads: boolean;
  download_mode: 'auto' | 'browser';
  share_code: boolean;
  share_days: 0 | 1 | 7 | 30;
  share_preview: boolean;
  share_download: boolean;
};

export const workspaceDefaults: WorkspacePrefs = {
  default_view: 'grid',
  default_sort: 'updatedAt',
  default_direction: 'desc',
  page_size: 50,
  show_details: true,
  upload_slots: 2,
  minimize_uploads: false,
  download_mode: 'auto',
  share_code: true,
  share_days: 7,
  share_preview: true,
  share_download: true,
};

export function workspaceDefaultsFor(raw: Record<string, unknown> = {}) {
  const prefs = { ...workspaceDefaults };
  // The profile API validates each preference and merges partial updates.
  for (const key of Object.keys(prefs) as (keyof WorkspacePrefs)[]) {
    if (typeof raw[key] === typeof prefs[key]) Object.assign(prefs, { [key]: raw[key] });
  }
  return {
    workspacePrefs: prefs,
    viewMode: prefs.default_view,
    sortBy: prefs.default_sort,
    sortDir: prefs.default_direction,
    inspectorOpen: prefs.show_details && window.innerWidth >= 1280,
  };
}
