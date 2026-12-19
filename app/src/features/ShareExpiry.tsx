import { formatDateTime } from '../lib/i18n';
import { useApp } from '../lib/store';

export default function ShareExpiry({ at }: { at?: string | null }) {
  const {
    state: { locale },
  } = useApp();
  const en = locale === 'en-US';
  if (!at) return en ? 'Never expires' : '长期有效';
  const time = formatDateTime(locale, at);
  return <time dateTime={at}>{en ? `Expires ${time}` : `${time} 到期`}</time>;
}
