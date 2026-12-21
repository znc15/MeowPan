import { useEffect } from 'react';
import { useApp } from '../lib/store';
import SettingsPage from './SettingsPage';

export default function ProfilePage() {
  const { patch } = useApp();

  useEffect(() => {
    const syncHash = () => {
      const hash = window.location.hash;
      if (hash === '#security') {
        patch({ settingsTab: 'account', profileTab: 'security' });
      } else if (hash === '#dav') {
        patch({ settingsTab: 'files', profileTab: 'dav' });
      } else if (hash === '#tokens') {
        patch({ settingsTab: 'files', profileTab: 'tokens' });
      } else if (hash === '#events') {
        patch({ settingsTab: 'account', profileTab: 'events' });
      }
    };
    syncHash();
    window.addEventListener('hashchange', syncHash);
    return () => window.removeEventListener('hashchange', syncHash);
  }, [patch]);

  return <SettingsPage />;
}
