import { ArrowLeft, ExternalLink, Monitor, Smartphone, Terminal } from 'lucide-react';
import ThemeButton from '../components/ui/ThemeButton';
import { CopyValue } from '../components/ui/Common';
import { useApp } from '../lib/store';
import { apiUrl } from '../lib/api';
import { downloadCopy, type DownloadAppId } from '../lib/i18n/download';

const apps: Array<{ id: DownloadAppId; name: string; href: string }> = [
  { id: 'raidrive', name: 'RaiDrive', href: 'https://www.raidrive.com/download' },
  {
    id: 'finder',
    name: 'Finder',
    href: 'https://support.apple.com/guide/mac-help/mchlp1140/mac',
  },
  { id: 'cyberduck', name: 'Cyberduck', href: 'https://cyberduck.io/download/' },
  { id: 'infuse', name: 'Infuse', href: 'https://firecore.com/infuse' },
  { id: 'rclone', name: 'Rclone', href: 'https://rclone.org/downloads/' },
];

export default function DownloadOverlay() {
  const { state, set, goNav, openOverlay, navigatePath } = useApp();
  const copy = downloadCopy[state.locale];
  return (
    <div id="download-page-overlay" className="md-shell fixed inset-0 z-50 overflow-y-auto">
      <main className="mp-stack mx-auto max-w-5xl px-5 pb-16">
        <header className="mp-split py-5">
          <button
            className="mp-text"
            onClick={() => (state.authenticated ? goNav('files') : openOverlay('home'))}
          >
            <ArrowLeft size={18} />
            {state.brand}
          </button>
          <ThemeButton className="mp-text" />
        </header>
        <h1 className="text-2xl font-semibold">{copy.heading}</h1>
        {state.features.windows_sync_available && (
          <section className="mp-panel !bg-[var(--md-surface-sheet)]">
            <div className="mp-split">
              <h2>{copy.windowsTitle}</h2>
              <a
                className="mp-button"
                href={apiUrl('/api/v1/desktop/windows')}
                download="MeowPan.Sync.exe"
              >
                <Monitor size={16} /> {copy.windowsDownload}
              </a>
            </div>
            <p>{copy.windowsNote}</p>
            <CopyValue
              text={new URL(apiUrl('/'), window.location.origin).href.replace(/\/$/, '')}
            />
          </section>
        )}
        <section className="mp-panel !bg-[var(--md-surface-sheet)]">
          <div className="mp-split">
            <h2>{copy.davTitle}</h2>
            <button
              className="mp-button"
              onClick={() => {
                set('profileTab', 'dav');
                if (state.authenticated) goNav('profile');
                else {
                  set('authMode', 'login');
                  openOverlay('auth');
                  navigatePath('/login?redirect=' + encodeURIComponent('/profile#dav'));
                }
              }}
            >
              {state.authenticated ? copy.davCreate : copy.davSignInCreate}
            </button>
          </div>
          <CopyValue text={new URL(apiUrl('/dav/'), window.location.origin).href} />
        </section>
        <div className="mp-grid">
          {apps.map(({ id, name, href }) => {
            const app = copy.apps[id];
            const Icon = id === 'infuse' ? Smartphone : id === 'rclone' ? Terminal : Monitor;
            return (
              <section key={id} className="mp-panel !flex flex-col !bg-[var(--md-surface-sheet)]">
                <div className="mp-row">
                  <span className="mdui-block-primary grid h-11 w-11 place-items-center rounded-2xl">
                    <Icon size={20} />
                  </span>
                  <div>
                    <h2>{name}</h2>
                    <small>{app.os}</small>
                  </div>
                </div>
                <p>{app.guide}</p>
                <a
                  href={href}
                  className="mp-text mt-auto self-start"
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {app.action}
                  <ExternalLink size={14} />
                </a>
              </section>
            );
          })}
        </div>
      </main>
    </div>
  );
}
