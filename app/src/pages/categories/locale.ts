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

export type CategoryCopy = typeof zh;

const en: CategoryCopy = {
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

const zhTW: CategoryCopy = {
  common: {
    retry: '重試',
    errorDetail: '請稍後重試',
  },
  images: {
    loadError: '圖片列表載入失敗',
    image: '圖片',
    photos: (count) => `${count} 張`,
    unknownMonth: '未知月份',
    select: (name) => `選擇 ${name}`,
    download: '下載',
    downloadFile: (name) => `下載 ${name}`,
    more: '更多操作',
    preview: '大圖預覽',
    previewFile: (name) => `大圖預覽 ${name}`,
  },
  docs: {
    loadError: '文件列表載入失敗',
    select: (name) => `選擇 ${name}`,
    more: '更多操作',
    share: '分享',
    shareFile: (name) => `分享 ${name}`,
    download: '下載',
    downloadFile: (name) => `下載 ${name}`,
    open: '開啟閱讀',
    openFile: (name) => `開啟閱讀 ${name}`,
    updated: (time) => `更新於 ${time}`,
    types: {
      folder: '資料夾',
      image: '圖片',
      pdf: 'PDF 文件',
      doc: '辦公文件',
      code: '程式碼 / 設定',
      video: '影音',
      archive: '映像檔 / 壓縮檔',
      other: '檔案',
    },
  },
  media: {
    loadError: '影音列表載入失敗',
    audio: '音訊',
    video: '影片',
    audioFile: (name) => `${name} 音訊`,
    videoFile: (name) => `${name} 影片`,
    select: (name) => `選擇 ${name}`,
    more: '更多操作',
    share: '分享',
    shareFile: (name) => `分享 ${name}`,
    download: '下載',
    downloadFile: (name) => `下載 ${name}`,
    play: '播放預覽',
    playFile: (name) => `播放預覽 ${name}`,
  },
};

const ja: CategoryCopy = {
  common: {
    retry: '再試行',
    errorDetail: 'しばらくしてからもう一度お試しください',
  },
  images: {
    loadError: '画像一覧を読み込めませんでした',
    image: '画像',
    photos: (count) => `${count} 枚`,
    unknownMonth: '不明な月',
    select: (name) => `${name} を選択`,
    download: 'ダウンロード',
    downloadFile: (name) => `${name} をダウンロード`,
    more: 'その他の操作',
    preview: '拡大プレビュー',
    previewFile: (name) => `${name} を拡大プレビュー`,
  },
  docs: {
    loadError: 'ドキュメント一覧を読み込めませんでした',
    select: (name) => `${name} を選択`,
    more: 'その他の操作',
    share: '共有',
    shareFile: (name) => `${name} を共有`,
    download: 'ダウンロード',
    downloadFile: (name) => `${name} をダウンロード`,
    open: '開いて読む',
    openFile: (name) => `${name} を開いて読む`,
    updated: (time) => `${time} に更新`,
    types: {
      folder: 'フォルダー',
      image: '画像',
      pdf: 'PDF ドキュメント',
      doc: 'オフィス文書',
      code: 'コード / 設定',
      video: '動画と音声',
      archive: 'ディスクイメージ / 圧縮ファイル',
      other: 'ファイル',
    },
  },
  media: {
    loadError: 'メディア一覧を読み込めませんでした',
    audio: '音声',
    video: '動画',
    audioFile: (name) => `${name} の音声`,
    videoFile: (name) => `${name} の動画`,
    select: (name) => `${name} を選択`,
    more: 'その他の操作',
    share: '共有',
    shareFile: (name) => `${name} を共有`,
    download: 'ダウンロード',
    downloadFile: (name) => `${name} をダウンロード`,
    play: 'プレビュー再生',
    playFile: (name) => `${name} をプレビュー再生`,
  },
};

const fr: CategoryCopy = {
  common: {
    retry: 'Réessayer',
    errorDetail: 'Réessayez dans un instant.',
  },
  images: {
    loadError: 'Impossible de charger les images',
    image: 'Image',
    photos: (count) => `${count} image${count === 1 ? '' : 's'}`,
    unknownMonth: 'Mois inconnu',
    select: (name) => `Sélectionner ${name}`,
    download: 'Télécharger',
    downloadFile: (name) => `Télécharger ${name}`,
    more: 'Autres actions',
    preview: 'Ouvrir l’aperçu',
    previewFile: (name) => `Ouvrir l’aperçu de ${name}`,
  },
  docs: {
    loadError: 'Impossible de charger les documents',
    select: (name) => `Sélectionner ${name}`,
    more: 'Autres actions',
    share: 'Partager',
    shareFile: (name) => `Partager ${name}`,
    download: 'Télécharger',
    downloadFile: (name) => `Télécharger ${name}`,
    open: 'Ouvrir la lecture',
    openFile: (name) => `Ouvrir la lecture de ${name}`,
    updated: (time) => `Modifié le ${time}`,
    types: {
      folder: 'Dossier',
      image: 'Image',
      pdf: 'Document PDF',
      doc: 'Document bureautique',
      code: 'Code / configuration',
      video: 'Audio et vidéo',
      archive: 'Image disque / archive',
      other: 'Fichier',
    },
  },
  media: {
    loadError: 'Impossible de charger les médias',
    audio: 'Audio',
    video: 'Vidéo',
    audioFile: (name) => `Audio ${name}`,
    videoFile: (name) => `Vidéo ${name}`,
    select: (name) => `Sélectionner ${name}`,
    more: 'Autres actions',
    share: 'Partager',
    shareFile: (name) => `Partager ${name}`,
    download: 'Télécharger',
    downloadFile: (name) => `Télécharger ${name}`,
    play: 'Lancer l’aperçu',
    playFile: (name) => `Lancer l’aperçu de ${name}`,
  },
};

const de: CategoryCopy = {
  common: {
    retry: 'Erneut versuchen',
    errorDetail: 'Versuchen Sie es gleich noch einmal.',
  },
  images: {
    loadError: 'Bilder konnten nicht geladen werden',
    image: 'Bild',
    photos: (count) => (count === 1 ? `${count} Bild` : `${count} Bilder`),
    unknownMonth: 'Unbekannter Monat',
    select: (name) => `${name} auswählen`,
    download: 'Herunterladen',
    downloadFile: (name) => `${name} herunterladen`,
    more: 'Weitere Aktionen',
    preview: 'Große Vorschau öffnen',
    previewFile: (name) => `Große Vorschau von ${name} öffnen`,
  },
  docs: {
    loadError: 'Dokumente konnten nicht geladen werden',
    select: (name) => `${name} auswählen`,
    more: 'Weitere Aktionen',
    share: 'Teilen',
    shareFile: (name) => `${name} teilen`,
    download: 'Herunterladen',
    downloadFile: (name) => `${name} herunterladen`,
    open: 'Zum Lesen öffnen',
    openFile: (name) => `${name} zum Lesen öffnen`,
    updated: (time) => `Geändert am ${time}`,
    types: {
      folder: 'Ordner',
      image: 'Bild',
      pdf: 'PDF-Dokument',
      doc: 'Office-Dokument',
      code: 'Code / Konfiguration',
      video: 'Audio und Video',
      archive: 'Datenträgerabbild / Archiv',
      other: 'Datei',
    },
  },
  media: {
    loadError: 'Medien konnten nicht geladen werden',
    audio: 'Audio',
    video: 'Video',
    audioFile: (name) => `Audio: ${name}`,
    videoFile: (name) => `Video: ${name}`,
    select: (name) => `${name} auswählen`,
    more: 'Weitere Aktionen',
    share: 'Teilen',
    shareFile: (name) => `${name} teilen`,
    download: 'Herunterladen',
    downloadFile: (name) => `${name} herunterladen`,
    play: 'Vorschau abspielen',
    playFile: (name) => `Vorschau von ${name} abspielen`,
  },
};

const ko: CategoryCopy = {
  common: {
    retry: '다시 시도',
    errorDetail: '잠시 후 다시 시도하세요',
  },
  images: {
    loadError: '사진 목록을 불러오지 못했습니다',
    image: '사진',
    photos: (count) => `${count}장`,
    unknownMonth: '알 수 없는 월',
    select: (name) => `${name} 선택`,
    download: '다운로드',
    downloadFile: (name) => `${name} 다운로드`,
    more: '추가 작업',
    preview: '크게 미리보기',
    previewFile: (name) => `${name} 크게 미리보기`,
  },
  docs: {
    loadError: '문서 목록을 불러오지 못했습니다',
    select: (name) => `${name} 선택`,
    more: '추가 작업',
    share: '공유',
    shareFile: (name) => `${name} 공유`,
    download: '다운로드',
    downloadFile: (name) => `${name} 다운로드`,
    open: '열어서 읽기',
    openFile: (name) => `${name} 열어서 읽기`,
    updated: (time) => `${time} 업데이트`,
    types: {
      folder: '폴더',
      image: '사진',
      pdf: 'PDF 문서',
      doc: '오피스 문서',
      code: '코드 / 설정',
      video: '동영상과 오디오',
      archive: '디스크 이미지 / 압축 파일',
      other: '파일',
    },
  },
  media: {
    loadError: '미디어 목록을 불러오지 못했습니다',
    audio: '오디오',
    video: '동영상',
    audioFile: (name) => `${name} 오디오`,
    videoFile: (name) => `${name} 동영상`,
    select: (name) => `${name} 선택`,
    more: '추가 작업',
    share: '공유',
    shareFile: (name) => `${name} 공유`,
    download: '다운로드',
    downloadFile: (name) => `${name} 다운로드`,
    play: '재생 미리보기',
    playFile: (name) => `${name} 재생 미리보기`,
  },
};

const es: CategoryCopy = {
  common: {
    retry: 'Reintentar',
    errorDetail: 'Vuelva a intentarlo en un momento.',
  },
  images: {
    loadError: 'No se pudieron cargar las imágenes',
    image: 'Imagen',
    photos: (count) => `${count} imagen${count === 1 ? '' : 'es'}`,
    unknownMonth: 'Mes desconocido',
    select: (name) => `Seleccionar ${name}`,
    download: 'Descargar',
    downloadFile: (name) => `Descargar ${name}`,
    more: 'Más acciones',
    preview: 'Abrir vista previa',
    previewFile: (name) => `Abrir vista previa de ${name}`,
  },
  docs: {
    loadError: 'No se pudieron cargar los documentos',
    select: (name) => `Seleccionar ${name}`,
    more: 'Más acciones',
    share: 'Compartir',
    shareFile: (name) => `Compartir ${name}`,
    download: 'Descargar',
    downloadFile: (name) => `Descargar ${name}`,
    open: 'Abrir para leer',
    openFile: (name) => `Abrir ${name} para leer`,
    updated: (time) => `Actualizado el ${time}`,
    types: {
      folder: 'Carpeta',
      image: 'Imagen',
      pdf: 'Documento PDF',
      doc: 'Documento de oficina',
      code: 'Código / configuración',
      video: 'Audio y vídeo',
      archive: 'Imagen de disco / comprimido',
      other: 'Archivo',
    },
  },
  media: {
    loadError: 'No se pudieron cargar los medios',
    audio: 'Audio',
    video: 'Vídeo',
    audioFile: (name) => `Audio de ${name}`,
    videoFile: (name) => `Vídeo de ${name}`,
    select: (name) => `Seleccionar ${name}`,
    more: 'Más acciones',
    share: 'Compartir',
    shareFile: (name) => `Compartir ${name}`,
    download: 'Descargar',
    downloadFile: (name) => `Descargar ${name}`,
    play: 'Reproducir vista previa',
    playFile: (name) => `Reproducir vista previa de ${name}`,
  },
};

export const categoryMessages: Record<Locale, CategoryCopy> = {
  'zh-CN': zh,
  'en-US': en,
  'zh-TW': zhTW,
  'ja-JP': ja,
  'fr-FR': fr,
  'de-DE': de,
  'ko-KR': ko,
  'es-ES': es,
};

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

const monthFormatters = new Map<string, Intl.DateTimeFormat>();

function monthFormatter(locale: Locale) {
  let formatter = monthFormatters.get(locale);
  if (!formatter) {
    formatter = new Intl.DateTimeFormat(locale, {
      year: 'numeric',
      month: 'long',
      timeZone: 'UTC',
    });
    monthFormatters.set(locale, formatter);
  }
  return formatter;
}

export function monthLabel(locale: Locale, year: string, month: string) {
  if (locale === 'zh-CN' || locale === 'zh-TW') return `${year} 年 ${month} 月`;
  const date = new Date(Date.UTC(Number(year), Number(month) - 1, 1));
  return Number.isNaN(date.getTime()) ? `${year}-${month}` : monthFormatter(locale).format(date);
}

const han = /\p{Script=Han}/u;

export function errorDetailText(locale: Locale, message: string, fallback: string) {
  if (locale === 'zh-CN' || locale === 'zh-TW') return message;
  return han.test(message) ? fallback : message;
}
