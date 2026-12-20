import type { Locale } from '../../lib/i18n';
import type { FileType } from '../../lib/types';

const zh = {
  common: {
    retry: '重试',
    errorDetail: '请稍后重试',
  },
  images: {
    loadError: '图片列表加载失败',
    image: '图片',
    photos: (count: number) => `${count} 张`,
    unknownMonth: '未知月份',
    select: (name: string) => `选择 ${name}`,
    download: '下载',
    downloadFile: (name: string) => `下载 ${name}`,
    more: '更多操作',
    preview: '大图预览',
    previewFile: (name: string) => `大图预览 ${name}`,
  },
  docs: {
    loadError: '文档列表加载失败',
    select: (name: string) => `选择 ${name}`,
    more: '更多操作',
    share: '分享',
    shareFile: (name: string) => `分享 ${name}`,
    download: '下载',
    downloadFile: (name: string) => `下载 ${name}`,
    open: '打开阅读',
    openFile: (name: string) => `打开阅读 ${name}`,
    updated: (time: string) => `更新于 ${time}`,
    types: {
      folder: '文件夹',
      image: '图片',
      pdf: 'PDF 文档',
      doc: '办公文档',
      code: '代码 / 配置',
      video: '影音媒体',
      archive: '镜像 / 压缩包',
      other: '文件',
    },
  },
  media: {
    loadError: '影音列表加载失败',
    audio: '音频',
    video: '视频',
    audioFile: (name: string) => `${name} 音频`,
    videoFile: (name: string) => `${name} 视频`,
    select: (name: string) => `选择 ${name}`,
    more: '更多操作',
    share: '分享',
    shareFile: (name: string) => `分享 ${name}`,
    download: '下载',
    downloadFile: (name: string) => `下载 ${name}`,
    play: '播放预览',
    playFile: (name: string) => `播放预览 ${name}`,
  },
};

const en: typeof zh = {
  common: {
    retry: 'Retry',
    errorDetail: 'Please try again later.',
  },
  images: {
    loadError: 'Could not load images',
    image: 'Image',
    photos: (count) => `${count} ${count === 1 ? 'image' : 'images'}`,
    unknownMonth: 'Unknown month',
    select: (name) => `Select ${name}`,
    download: 'Download',
    downloadFile: (name) => `Download ${name}`,
    more: 'More actions',
    preview: 'Open preview',
    previewFile: (name) => `Open preview ${name}`,
  },
  docs: {
    loadError: 'Could not load documents',
    select: (name) => `Select ${name}`,
    more: 'More actions',
    share: 'Share',
    shareFile: (name) => `Share ${name}`,
    download: 'Download',
    downloadFile: (name) => `Download ${name}`,
    open: 'Open',
    openFile: (name) => `Open ${name}`,
    updated: (time) => `Updated ${time}`,
    types: {
      folder: 'Folder',
      image: 'Image',
      pdf: 'PDF document',
      doc: 'Document',
      code: 'Code / config',
      video: 'Media',
      archive: 'Archive',
      other: 'File',
    },
  },
  media: {
    loadError: 'Could not load media',
    audio: 'Audio',
    video: 'Video',
    audioFile: (name) => `${name} audio`,
    videoFile: (name) => `${name} video`,
    select: (name) => `Select ${name}`,
    more: 'More actions',
    share: 'Share',
    shareFile: (name) => `Share ${name}`,
    download: 'Download',
    downloadFile: (name) => `Download ${name}`,
    play: 'Play preview',
    playFile: (name) => `Play preview ${name}`,
  },
};

export const categoryMessages: Record<Locale, typeof zh> = { 'zh-CN': zh, 'en-US': en };

const typeKeys: Array<keyof typeof zh.docs.types> = [
  'folder',
  'image',
  'pdf',
  'doc',
  'code',
  'video',
  'archive',
  'other',
];

export function fileTypeLabel(locale: Locale, type: FileType | string) {
  const text = categoryMessages[locale].docs.types;
  return typeKeys.includes(type as keyof typeof zh.docs.types)
    ? text[type as keyof typeof zh.docs.types]
    : text.other;
}

const monthFormatter = new Intl.DateTimeFormat('en-US', {
  year: 'numeric',
  month: 'long',
  timeZone: 'UTC',
});

export function monthLabel(locale: Locale, year: string, month: string) {
  if (locale === 'zh-CN') return `${year} 年 ${month} 月`;
  const date = new Date(Date.UTC(Number(year), Number(month) - 1, 1));
  return Number.isNaN(date.getTime()) ? `${year}-${month}` : monthFormatter.format(date);
}

const cjk = /[\u3400-\u9fff]/;

export function errorDetailText(locale: Locale, message: string, fallback: string) {
  return locale === 'en-US' && cjk.test(message) ? fallback : message;
}
