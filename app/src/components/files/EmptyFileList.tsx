import type { MouseEventHandler } from 'react';
import { triggerFilePicker } from '../../features/upload';
import { messages } from '../../lib/i18n';
import { clearedFileFilters, getAdvancedFilters } from '../../lib/select';
import { useApp } from '../../lib/store';
import { Icon } from '../ui/Icon';
import { isNonChineseLocale } from '../../lib/appearance';

export default function EmptyFileList({
  onClick,
}: {
  onClick?: MouseEventHandler<HTMLDivElement>;
}) {
  const { state, patch } = useApp();
  const { nav, locale } = state;
  const en = isNonChineseLocale(locale);
  const { topbar, sidebar } = messages[locale];
  const filtered =
    state.search.trim() !== '' ||
    (nav === 'files' && state.activeTag !== '全部') ||
    (nav === 'docs' && state.docFilter !== 'all') ||
    (nav === 'media' && state.mediaFilter !== 'all') ||
    getAdvancedFilters(state).length > 0;

  if (nav === 'files' && state.category && !filtered) {
    return (
      <div className="grid justify-items-center gap-3 py-24 text-center">
        <Icon name="tags" className="h-9 w-9 md-text-variant" />
        <p className="text-[15px] font-semibold md-text">
          {en ? 'This category is empty' : '这个分类还没有文件'}
        </p>
        <p className="text-[13px] md-text-variant">
          {en
            ? 'Add existing items or upload files here.'
            : '从网盘添加已有文件，或直接上传到此分类。'}
        </p>
        <button type="button" className="mp-tonal" onClick={() => triggerFilePicker()}>
          {sidebar.upload}
        </button>
      </div>
    );
  }

  const [icon, title] = {
    files: ['folder-open', en ? 'No files yet' : '还没有文件'],
    images: ['image', en ? 'No photos yet' : '还没有图片'],
    docs: ['file-text', en ? 'No documents yet' : '还没有文档'],
    media: ['film', en ? 'No media yet' : '还没有影音'],
  }[nav === 'images' || nav === 'docs' || nav === 'media' ? nav : 'files'];

  return (
    <div
      className="flex flex-col items-center justify-center py-12 text-center sm:py-24"
      onClick={onClick}
    >
      <div className="md-container mb-4 flex h-16 w-16 items-center justify-center rounded-3xl md-text-variant">
        <Icon name={filtered ? 'search' : icon} className="h-8 w-8" />
      </div>
      <p className="text-base font-semibold md-text">
        {filtered ? (en ? 'No matching files' : '没有匹配的文件') : title}
      </p>
      {filtered ? (
        <button
          type="button"
          id="reset-filter-btn"
          onClick={() => patch(clearedFileFilters(state))}
          className="md-btn-tonal md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
        >
          {topbar.clearFilters}
        </button>
      ) : (
        <button
          type="button"
          id="upload-empty-btn"
          onClick={() => triggerFilePicker()}
          className="md-btn-filled md-ripple mt-5 flex items-center gap-1.5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
        >
          <Icon name="upload" className="h-3.5 w-3.5" />
          <span>{sidebar.upload}</span>
        </button>
      )}
    </div>
  );
}
