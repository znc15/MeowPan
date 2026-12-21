import type { FileItem, FileType } from './types';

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

const AUDIO_EXTENSIONS = new Set(['mp3', 'flac', 'wav', 'm4a', 'aac', 'ogg', 'opus']);

export function isAudioFile(
  item:
    | Pick<FileItem, 'mediaKind' | 'mimeType' | 'name'>
    | {
        mediaKind?: 'video' | 'audio' | '' | null;
        mimeType?: string | null;
        name?: string | null;
      },
): boolean {
  if (item.mediaKind === 'audio') return true;
  if (item.mimeType && item.mimeType.toLowerCase().startsWith('audio/')) return true;
  const name = item.name ?? '';
  const dot = name.lastIndexOf('.');
  if (dot > 0) {
    const ext = name.slice(dot + 1).toLowerCase();
    if (AUDIO_EXTENSIONS.has(ext)) return true;
  }
  return false;
}

const FILE_META: Record<string, FileMeta> = {
  folder: {
    icon: 'folder',
    bg: 'bg-[var(--rx-amber-3)]',
    text: 'text-[var(--rx-amber-11)]',
    label: '文件夹',
  },
  image: {
    icon: 'image',
    bg: 'bg-[var(--rx-blue-3)]',
    text: 'text-[var(--rx-blue-11)]',
    label: '图片',
  },
  pdf: {
    icon: 'file-text',
    bg: 'bg-[var(--rx-red-3)]',
    text: 'text-[var(--rx-red-11)]',
    label: 'PDF 文档',
  },
  doc: {
    icon: 'file-spreadsheet',
    bg: 'bg-[var(--rx-green-3)]',
    text: 'text-[var(--rx-green-11)]',
    label: '办公文档',
  },
  code: {
    icon: 'file-code-2',
    bg: 'md-container-high',
    text: 'md-text-variant',
    label: '代码 / 配置',
  },
  video: {
    icon: 'film',
    bg: 'md-container-high',
    text: 'md-text-variant',
    label: '视频',
  },
  audio: {
    icon: 'music',
    bg: 'bg-[var(--rx-purple-3)]',
    text: 'text-[var(--rx-purple-11)]',
    label: '音频',
  },
  archive: {
    icon: 'archive',
    bg: 'md-container-high',
    text: 'md-text-variant',
    label: '镜像 / 压缩包',
  },
};

export function getFileMeta(type: FileType | string): FileMeta {
  return (
    FILE_META[type] ?? {
      icon: 'file',
      bg: 'md-container-high',
      text: 'md-text-variant',
      label: '文件',
    }
  );
}

export function getItemVisualMeta(item: {
  type?: FileType | string;
  mediaKind?: 'video' | 'audio' | '' | null;
  mimeType?: string | null;
  name?: string | null;
}): FileMeta {
  if (item.type !== 'folder' && isAudioFile(item)) {
    return FILE_META.audio;
  }
  return getFileMeta(item.type ?? 'file');
}

export function guessFileType(filename: string): FileType {
  const ext = (filename.split('.').pop() || '').toLowerCase();
  if (['png', 'jpg', 'jpeg', 'webp', 'gif', 'svg'].includes(ext)) return 'image';
  if (ext === 'pdf') return 'pdf';
  if (['doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'txt', 'md'].includes(ext)) return 'doc';
  if (['js', 'ts', 'json', 'yml', 'yaml', 'css', 'html', 'go', 'py', 'sh', 'log'].includes(ext))
    return 'code';
  if (
    ['mp4', 'mov', 'mkv', 'webm', 'mp3', 'flac', 'wav', 'm4a', 'aac', 'ogg', 'opus'].includes(ext)
  )
    return 'video';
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
