import {
  LayoutDashboard,
  Users,
  ShieldCheck,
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

export const modules = {
  overview: { name: '控制台概览', icon: LayoutDashboard },
  users: { name: '用户管理', icon: Users },
  groups: { name: '用户组策略', icon: ShieldCheck },
  storages: { name: '存储管理', icon: HardDrive },
  files: { name: '文件管理', icon: Files },
  shares: { name: '分享管理', icon: Share2 },
  reports: { name: '举报与申诉', icon: Flag },
  announcements: { name: '公告管理', icon: Megaphone },
  trash: { name: '回收站清理', icon: Trash2 },
  settings: { name: '系统设置', icon: Settings2 },
  billing: { name: '会员与计费管理', icon: BadgeDollarSign },
  tasks: { name: '后台任务', icon: ListChecks },
  logs: { name: '审计日志', icon: Activity },
} as const;
export type Section = keyof typeof modules;
export const groups: { name: string; items: Section[] }[] = [
  { name: '运行总览', items: ['overview'] },
  { name: '账户与权限', items: ['users', 'groups', 'billing'] },
  { name: '存储与内容', items: ['storages', 'files', 'shares', 'trash'] },
  { name: '站点运营', items: ['announcements', 'reports'] },
  { name: '系统', items: ['settings'] },
  { name: '运维与审计', items: ['tasks', 'logs'] },
];
export const route = (key: Section) => (key === 'overview' ? '/admin' : '/admin/' + key);
export const jobLabels = {
  queued: '排队中',
  running: '运行中',
  paused: '已暂停',
  succeeded: '已完成',
  failed: '失败',
  canceled: '已取消',
};
