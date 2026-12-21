import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import { OfflineShell, registerAppShell } from './lib/pwa';
import './styles/tailwind.css';
import './styles/workspace.css';

const offline = document.documentElement.hasAttribute('data-offline-shell');
if (!offline) {
  registerAppShell();
  // Fire route chunk preload in parallel with /api/v1/bootstrap.
  const path = location.pathname;
  if (path === '/admin' || path.startsWith('/admin/')) {
    void import('./pages/admin/AdminGate').catch(() => {});
    void import('./pages/admin/AdminShell').catch(() => {});
  } else if (!/^\/(?:s|reports|login|register|docs|download)(?:\/|$)/.test(path)) {
    let authedHint = false;
    try {
      authedHint = localStorage.getItem('meowpan_auth_hint') === '1';
    } catch {
      // Ignore storage access failures.
    }
    if (authedHint) {
      void import('./Workspace').catch(() => {});
    } else if (path === '/') {
      void import('./overlays/HomeOverlay').catch(() => {});
    }
  }
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>{offline ? <OfflineShell /> : <App />}</StrictMode>,
);
