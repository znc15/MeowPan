import type { AppState } from './store';

export interface ShotConfig {
  name?: string;
  nav?: AppState['nav'];
  viewMode?: AppState['viewMode'];
  folder?: string;
  settingsTab?: AppState['settingsTab'];
  overlay?: AppState['overlay'];
  authMode?: AppState['authMode'];
  theme?: AppState['theme'];
  seed?: AppState['seed'];
  shape?: AppState['shape'];
  density?: AppState['density'];
  unlock?: boolean;
  shareId?: string;
}

declare global {
  interface Window {
    __shot?: (cfg: ShotConfig) => void;
  }
}

export function installShotHook(patch: (partial: Partial<AppState>) => void) {
  window.__shot = (cfg) => {
    const next: Partial<AppState> = {};
    if (cfg.nav) next.nav = cfg.nav;
    if (cfg.viewMode) next.viewMode = cfg.viewMode;
    if (cfg.folder) next.currentFolderId = cfg.folder;
    if (cfg.settingsTab) next.settingsTab = cfg.settingsTab;
    if (cfg.theme) next.theme = cfg.theme;
    if (cfg.seed) next.seed = cfg.seed;
    if (cfg.shape) next.shape = cfg.shape;
    if (cfg.density) next.density = cfg.density;
    if (cfg.authMode) next.authMode = cfg.authMode;
    next.overlay = cfg.overlay ?? null;
    next.animateEntrance = false;
    next.selectedIds = new Set();
    next.shareUnlockedIds = new Set(cfg.unlock ? [cfg.shareId ?? 'sh-1'] : []);
    if (cfg.overlay === 'share') next.activeShareOverlayId = cfg.shareId ?? 'sh-1';
    patch(next);
  };
}
