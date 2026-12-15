import type { FileType } from './types';

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '—';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  let v = bytes;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)} ${units[i]}`;
}

export interface FileMeta {
  icon: string;
  bg: string;
  text: string;
  label: string;
}

const FILE_META: Record<string, FileMeta> = {
  folder: {
    icon: 'folder',
    bg: 'bg-amber-500/15',
    text: 'text-amber-700 dark:text-amber-300',
    label: '文件夹',
  },
  image: {
    icon: 'image',
    bg: 'bg-sky-500/15',
    text: 'text-sky-700 dark:text-sky-300',
    label: '图片',
  },
  pdf: {
    icon: 'file-text',
    bg: 'bg-rose-500/15',
    text: 'text-rose-700 dark:text-rose-300',
    label: 'PDF 文档',
  },
  doc: {
    icon: 'file-spreadsheet',
    bg: 'bg-emerald-500/15',
    text: 'text-emerald-700 dark:text-emerald-300',
    label: '办公文档',
  },
  code: {
    icon: 'file-code-2',
    bg: 'bg-indigo-500/15',
    text: 'text-indigo-700 dark:text-indigo-300',
    label: '代码 / 配置',
  },
  video: {
    icon: 'film',
    bg: 'bg-violet-500/15',
    text: 'text-violet-700 dark:text-violet-300',
    label: '影音媒体',
  },
  archive: {
    icon: 'archive',
    bg: 'bg-zinc-500/15',
    text: 'text-zinc-700 dark:text-zinc-300',
    label: '镜像 / 压缩包',
  },
};

export function getFileMeta(type: FileType | string): FileMeta {
  return (
    FILE_META[type] ?? {
      icon: 'file',
      bg: 'bg-zinc-500/15',
      text: 'text-zinc-700 dark:text-zinc-300',
      label: '文件',
    }
  );
}

export function guessFileType(filename: string): FileType {
  const ext = (filename.split('.').pop() || '').toLowerCase();
  if (['png', 'jpg', 'jpeg', 'webp', 'gif', 'svg'].includes(ext)) return 'image';
  if (ext === 'pdf') return 'pdf';
  if (['doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'txt', 'md'].includes(ext)) return 'doc';
  if (['js', 'ts', 'json', 'yml', 'yaml', 'css', 'html', 'go', 'py', 'sh', 'log'].includes(ext))
    return 'code';
  if (['mp4', 'mov', 'mkv', 'webm', 'mp3', 'flac'].includes(ext)) return 'video';
  if (['zip', 'tar', 'gz', 'zst', '7z', 'rar', 'iso'].includes(ext)) return 'archive';
  return 'doc';
}

export function nowFormatted(): string {
  const d = new Date();
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function randomCode(len = 6): string {
  const chars = 'abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789';
  let out = '';
  for (let i = 0; i < len; i++) out += chars[Math.floor(Math.random() * chars.length)];
  return out;
}
