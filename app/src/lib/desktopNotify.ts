import { loadPrefs } from './appearance';

export type DesktopNotificationPermission = NotificationPermission | 'unsupported';

export function isDesktopNotificationSupported(): boolean {
  return typeof window !== 'undefined' && 'Notification' in window;
}

export function getDesktopNotificationPermission(): DesktopNotificationPermission {
  if (!isDesktopNotificationSupported()) return 'unsupported';
  return window.Notification.permission;
}

export async function requestDesktopNotificationPermission(): Promise<DesktopNotificationPermission> {
  if (!isDesktopNotificationSupported()) return 'unsupported';
  try {
    return await window.Notification.requestPermission();
  } catch {
    return window.Notification.permission;
  }
}

export function isDesktopNotificationEnabled(): boolean {
  if (!isDesktopNotificationSupported()) return false;
  return loadPrefs().desktopNotifications === true;
}

export function sendDesktopNotification(opts: {
  title: string;
  body?: string;
  tag?: string;
  force?: boolean;
  onClick?: () => void;
}): Notification | null {
  if (!isDesktopNotificationSupported()) return null;
  if (window.Notification.permission !== 'granted') return null;
  if (!opts.force && !isDesktopNotificationEnabled()) return null;
  try {
    const notification = new window.Notification(opts.title, {
      body: opts.body,
      tag: opts.tag,
    });
    notification.onclick = () => {
      try {
        window.focus();
      } catch {
        // Ignore focus errors in restricted contexts.
      }
      opts.onClick?.();
      notification.close();
    };
    return notification;
  } catch {
    return null;
  }
}
