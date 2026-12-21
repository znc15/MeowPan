import {
  LayoutDashboard,
  Users,
  ShieldCheck,
  KeyRound,
  HardDrive,
  Files,
  Share2,
  Trash2,
  Settings2,
  BadgeDollarSign,
  ListChecks,
  Activity,
  Flag,
  Megaphone,
} from 'lucide-react';
import { isNonChineseLocale } from '../../lib/appearance';
import type { Locale } from '../../lib/i18n';

export const modules = {
  overview: { name: '控制台概览', en: 'Overview', icon: LayoutDashboard },
  users: { name: '用户管理', en: 'Users', icon: Users },
  groups: { name: '用户组策略', en: 'Group policies', icon: ShieldCheck },
  oauth: { name: '第三方登录', en: 'OAuth & SSO', icon: KeyRound },
  storages: { name: '存储管理', en: 'Storage', icon: HardDrive },
  files: { name: '文件管理', en: 'Files', icon: Files },
  shares: { name: '分享管理', en: 'Shares', icon: Share2 },
  reports: { name: '举报与申诉', en: 'Reports & appeals', icon: Flag },
  announcements: { name: '公告管理', en: 'Announcements', icon: Megaphone },
  trash: { name: '回收站清理', en: 'Trash', icon: Trash2 },
  settings: { name: '系统设置', en: 'Site settings', icon: Settings2 },
  billing: { name: '会员与计费管理', en: 'Plans & billing', icon: BadgeDollarSign },
  tasks: { name: '后台任务', en: 'Background jobs', icon: ListChecks },
  logs: { name: '审计日志', en: 'Audit log', icon: Activity },
} as const;
export type Section = keyof typeof modules;
export const groups: { name: string; en: string; items: Section[] }[] = [
  { name: '', en: '', items: ['overview'] },
  { name: '账户与权限', en: 'Accounts', items: ['users', 'groups', 'oauth', 'billing'] },
  { name: '存储与内容', en: 'Storage & content', items: ['storages', 'files', 'shares', 'trash'] },
  { name: '站点运营', en: 'Site', items: ['announcements', 'reports', 'settings'] },
  { name: '运维与审计', en: 'Operations', items: ['tasks', 'logs'] },
];
export const route = (key: Section) => (key === 'overview' ? '/admin' : '/admin/' + key);

/** Both Chinese locales read the zh label; every other locale reads the English one. */
export function usesChinese(locale: Locale) {
  return !isNonChineseLocale(locale);
}

/**
 * Admin copy is authored in Chinese and English only.
 * Every locale other than a Chinese one reads the English branch.
 */
export function isEnglish(locale: Locale) {
  return isNonChineseLocale(locale);
}

export function moduleName(key: Section, locale: Locale) {
  return usesChinese(locale) ? modules[key].name : modules[key].en;
}

export function groupName(group: (typeof groups)[number], locale: Locale) {
  return usesChinese(locale) ? group.name : group.en;
}

export const jobLabels = {
  queued: '排队中',
  running: '运行中',
  paused: '已暂停',
  succeeded: '已完成',
  failed: '失败',
  canceled: '已取消',
};
