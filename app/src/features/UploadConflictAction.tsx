import { useState } from 'react';
import { CopyPlus, FileSymlink, SkipForward } from 'lucide-react';
import { Popup } from '../components/ui/Common';
import { useApp } from '../lib/store';
import type { UploadResolution } from '../lib/api';
import type { Transfer } from '../lib/types';
import { resolveUploadConflicts } from './upload';
import { isNonChineseLocale } from '../lib/appearance';

type Choice = UploadResolution['conflict'] | 'skip';

function ConflictDialog({ item, matches }: { item: Transfer; matches: Transfer[] }) {
  const {
    state: { locale },
    closeModal,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const [all, setAll] = useState(false);
  const [choice, setChoice] = useState<Choice>('keep_both');
  const targets = all ? matches : [item];
  const replaceable = targets.every((t) => t.conflict?.can_replace);
  const noHistory = targets.some((t) => t.conflict?.history_limit === 0);
  const options = [
    { id: 'keep_both', label: en ? 'Keep both' : '保留两份', icon: CopyPlus },
    { id: 'replace', label: en ? 'Replace existing file' : '覆盖已有文件', icon: FileSymlink },
    { id: 'skip', label: en ? 'Skip upload' : '跳过上传', icon: SkipForward },
  ] as const;
  const label = options.find((o) => o.id === choice)!.label;
  return (
    <div data-conflict-dialog className="max-h-[calc(100dvh_-_32px)] overflow-y-auto">
      <Popup title={en ? 'Name conflict' : '处理同名文件'}>
        <p className="md-text-variant text-[13px] max-h-24 overflow-y-auto [overflow-wrap:anywhere]">
          {item.name}
          {item.conflict?.can_replace && (
            <span className="ml-2 inline-block font-medium">
              {en ? 'Current version: ' : '当前版本：'}v{item.conflict.target_version}
            </span>
          )}
        </p>
        {item.conflict?.changed && (
          <p role="alert" className="mp-status-warn rounded-[10px] px-3 py-2 text-[13px]">
            {en
              ? 'The original changed. Check the latest version before replacing it.'
              : '已有文件发生变化，请确认最新版本后再覆盖。'}
          </p>
        )}
        <fieldset className="grid gap-1">
          {options.map(({ id, label, icon: Glyph }) => {
            const blocked = id === 'replace' && !replaceable;
            return (
              <label
                key={id}
                className={`flex min-h-11 items-center gap-3 rounded-[10px] px-3 py-2 ${choice === id ? 'md-container-high' : ''} ${blocked ? 'opacity-60' : 'cursor-pointer'}`}
              >
                <input
                  type="radio"
                  name="upload-choice"
                  className="h-4 w-4 shrink-0 accent-[var(--md-primary)]"
                  data-conflict-choice={id}
                  value={id}
                  checked={choice === id}
                  onChange={() => setChoice(id)}
                  disabled={blocked}
                />
                <Glyph size={17} className="shrink-0 md-text-variant" aria-hidden />
                <span>{label}</span>
              </label>
            );
          })}
        </fieldset>
        {!replaceable && (
          <p className="mp-sub">
            {en
              ? 'Folders and locked files can’t be replaced.'
              : '同名文件夹或已锁定的文件无法覆盖。'}
          </p>
        )}
        {matches.length > 1 && (
          <label className="flex items-center gap-2 text-[13px] cursor-pointer">
            <input
              type="checkbox"
              data-conflict-all
              className="md-checkbox shrink-0"
              checked={all}
              onChange={(e) => {
                setAll(e.target.checked);
                if (
                  e.target.checked &&
                  choice === 'replace' &&
                  !matches.every((t) => t.conflict?.can_replace)
                )
                  setChoice('keep_both');
              }}
            />
            {en
              ? 'Apply to all ' + matches.length + ' matching conflicts in this batch'
              : '应用到本批次匹配的 ' + matches.length + ' 个重名项'}
          </label>
        )}
        {choice === 'replace' && (
          <p
            role="status"
            className={noHistory ? 'mp-status-warn rounded-[10px] px-3 py-2 text-[13px]' : 'mp-sub'}
          >
            {noHistory
              ? en
                ? 'Files with history disabled will lose their current contents.'
                : '未开启版本保留的文件会丢失当前内容。'
              : en
                ? 'The current contents will move to version history.'
                : '现有内容将保存到历史版本。'}
          </p>
        )}
        <div className="mp-end flex-wrap">
          <button type="button" className="mp-text" onClick={closeModal}>
            {en ? 'Cancel' : '取消'}
          </button>
          <button
            type="button"
            data-conflict-confirm
            className={choice === 'replace' ? 'mp-danger' : 'mp-button'}
            onClick={() => {
              resolveUploadConflicts(targets, choice);
              closeModal();
            }}
          >
            {all
              ? en
                ? label + ' (' + targets.length + ')'
                : label + '（' + targets.length + '）'
              : label}
          </button>
        </div>
      </Popup>
    </div>
  );
}

export default function UploadConflictAction({
  item,
  transfers,
}: {
  item: Transfer;
  transfers: Transfer[];
}) {
  const {
    state: { locale },
    openModal,
  } = useApp();
  const en = isNonChineseLocale(locale);
  return (
    <button
      type="button"
      data-resolve-conflict={item.id}
      title={item.name}
      aria-label={(en ? 'Resolve name conflict: ' : '处理重名：') + item.name}
      className="min-h-9 shrink-0 px-1 font-semibold text-[12px] text-[var(--md-primary)] hover:underline"
      onClick={() => {
        const matches = item.batchId
          ? transfers.filter((t) => t.batchId === item.batchId && t.conflict)
          : [item];
        openModal(<ConflictDialog item={item} matches={matches} />);
      }}
    >
      {en ? 'Resolve' : '处理'}
    </button>
  );
}
