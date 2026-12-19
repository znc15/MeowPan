import { apiUrl, type OAuthProviderDTO } from './api';
import { draftKey } from './storageCallback';

export function enabledLogins(providers: OAuthProviderDTO[]) {
  return providers.filter((p) => p.purpose === 'login' && p.enabled && (p.available ?? true));
}

const channel =
  typeof BroadcastChannel === 'undefined'
    ? undefined
    : new BroadcastChannel('meowpan-identity:' + apiUrl('/'));

function clearAccountDraft() {
  try {
    sessionStorage.removeItem(draftKey);
  } catch {
    // Storage may be disabled.
  }
}
function restart() {
  clearAccountDraft();
  history.replaceState({}, '', '/profile');
  location.reload();
}
if (channel) channel.onmessage = restart;
window.addEventListener('pageshow', (event) => {
  if (event.persisted) location.reload();
});

export function accountChanged() {
  channel?.postMessage('switch');
  restart();
}

const params = new URLSearchParams(location.search);
if (
  location.pathname === '/profile' &&
  params.get('account_added') === '1' &&
  !params.has('oauth_error')
) {
  history.replaceState({}, '', '/profile');
  clearAccountDraft();
  channel?.postMessage('switch');
}
