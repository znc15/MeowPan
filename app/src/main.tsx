import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import { OfflineShell, registerAppShell } from './lib/pwa';
import './styles/tailwind.css';
import './styles/admin-mdui3.css';
import './styles/workspace.css';

const offline = document.documentElement.hasAttribute('data-offline-shell');
if (!offline) registerAppShell();

createRoot(document.getElementById('root')!).render(
  <StrictMode>{offline ? <OfflineShell /> : <App />}</StrictMode>,
);
