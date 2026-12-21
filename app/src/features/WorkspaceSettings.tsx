import type { ReactNode } from 'react';
import { ArrowUpDown, Folder, Link2, RotateCcw, UploadCloud } from 'lucide-react';
import Select from '../components/ui/Select';
import { Notice } from '../components/ui/Common';
import { api } from '../lib/api';
import { messages } from '../lib/i18n';
import { useAction } from '../lib/resources';
import { useApp, type AppState } from '../lib/store';
import { workspaceDefaults, type WorkspacePrefs } from '../lib/workspacePrefs';
import { isNonChineseLocale } from '../lib/appearance';

function Group({ icon, title, children }: { icon: ReactNode; title: string; children: ReactNode }) {
  return (
    <section className="md-container rounded-[var(--md-radius-card)] px-4 py-2 sm:px-5">
      <h2 className="flex items-center gap-2 py-3 text-[15px] font-semibold md-text">
        <span className="text-[var(--md-primary)]">{icon}</span>
        {title}
      </h2>
      {children}
    </section>
  );
}

function Row({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="mp-hairline-t flex min-h-14 items-center justify-between gap-3 py-2.5">
      <span className="min-w-0 break-words text-[13px] font-medium leading-5 md-text">{title}</span>
      {children}
    </div>
  );
}

const sharingKeys = ['share_code', 'share_days', 'share_preview', 'share_download'] as const;
const filesKeys = [
  'default_view',
  'default_sort',
  'default_direction',
  'page_size',
  'show_details',
  'download_mode',
  'upload_slots',
  'minimize_uploads',
] as const;

export default function WorkspaceSettings({ sharing }: { sharing: boolean }) {
  const { state, patch } = useApp();
  const { workspacePrefs: prefs, locale } = state;
  const en = isNonChineseLocale(locale);
  const t = messages[locale];
  const action = useAction();
  const fields = sharing ? sharingKeys : filesKeys;
  const modified = fields.some((k) => prefs[k] !== workspaceDefaults[k]);
  function update(delta: Partial<WorkspacePrefs>) {
    void action.run(async () => {
      await api.auth.updateProfile({ preferences: delta });
      const next: Partial<AppState> = { workspacePrefs: { ...prefs, ...delta } };
      if (delta.default_view) next.viewMode = delta.default_view;
      if (delta.default_sort) next.sortBy = delta.default_sort;
      if (delta.default_direction) next.sortDir = delta.default_direction;
      if (delta.show_details !== undefined)
        next.inspectorOpen = delta.show_details && window.innerWidth >= 1280;
      patch(next);
    }, '');
  }
  function toggle(
    key: 'share_code' | 'share_preview' | 'share_download' | 'show_details' | 'minimize_uploads',
    title: string,
  ) {
    return (
      <Row title={title}>
        <input
          type="checkbox"
          className="md-switch shrink-0"
          aria-label={title}
          data-pref={key}
          checked={prefs[key]}
          onChange={(e) => update({ [key]: e.target.checked })}
        />
      </Row>
    );
  }
  function choice(
    key:
      | 'share_days'
      | 'default_view'
      | 'default_sort'
      | 'default_direction'
      | 'page_size'
      | 'download_mode'
      | 'upload_slots',
    title: string,
    options: Record<string, string>,
  ) {
    return (
      <Row title={title}>
        <div className="w-[44%] max-w-48 shrink-0 [&_.mp-select]:w-full">
          <Select
            id={'pref-' + key}
            label={title}
            options={options}
            value={String(prefs[key])}
            onChange={(v) => update({ [key]: typeof prefs[key] === 'number' ? Number(v) : v })}
          />
        </div>
      </Row>
    );
  }
  return (
    <fieldset
      className="grid min-w-0 max-w-3xl gap-4 pb-8"
      aria-busy={action.busy}
      disabled={action.busy}
    >
      {sharing ? (
        <Group title={en ? 'New share links' : '新建分享链接'} icon={<Link2 size={18} />}>
          {choice(
            'share_days',
            en ? 'Expires after' : '默认有效期',
            en
              ? { 1: '1 day', 7: '7 days', 30: '30 days', 0: 'Never' }
              : { 1: '1 天', 7: '7 天', 30: '30 天', 0: '永久有效' },
          )}
          {toggle('share_code', en ? 'Require an access code' : '使用提取码保护')}
          {toggle('share_preview', en ? 'Allow previews' : '允许预览')}
          {state.features.download_enabled &&
            toggle('share_download', en ? 'Allow downloads' : '允许下载')}
        </Group>
      ) : (
        <>
          <Group title={en ? 'File browser' : '文件浏览'} icon={<Folder size={18} />}>
            {choice('default_view', en ? 'Default view' : '默认视图', {
              grid: en ? 'Grid' : '网格',
              list: en ? 'List' : '列表',
            })}
            {choice(
              'page_size',
              en ? 'Items per page' : '每页显示数量',
              Object.fromEntries([25, 50, 100].map((n) => [n, en ? String(n) : n + ' 项'])),
            )}
            {toggle(
              'show_details',
              en ? 'Open details by default on desktop' : '桌面端默认展开详情栏',
            )}
          </Group>
          <Group title={en ? 'Sorting' : '默认排序'} icon={<ArrowUpDown size={18} />}>
            {choice('default_sort', en ? 'Sort by' : '排序依据', t.sort)}
            {choice('default_direction', en ? 'Order' : '排序方向', {
              asc: en ? 'Ascending' : '升序',
              desc: en ? 'Descending' : '降序',
            })}
          </Group>
          <Group title={en ? 'Transfers' : '上传与下载'} icon={<UploadCloud size={18} />}>
            <Row title={t.topbar.transfers}>
              <button
                type="button"
                className="mp-text"
                onClick={() =>
                  patch({
                    transferForceVisible: !state.transferForceVisible,
                    transferMinimized: false,
                  })
                }
              >
                {state.transferForceVisible ? (en ? 'Hide' : '隐藏') : en ? 'Show' : '查看'}
              </button>
            </Row>
            {state.features.download_enabled &&
              choice('download_mode', en ? 'Single file downloads' : '单文件下载', {
                auto: en ? 'Automatic' : '自动选择',
                browser: en ? 'Browser' : '浏览器直接下载',
              })}
            {choice('upload_slots', en ? 'Simultaneous uploads' : '同时上传文件数', {
              1: '1',
              2: '2',
              3: '3',
            })}
            {toggle(
              'minimize_uploads',
              en ? 'Start uploads with the queue minimized' : '开始上传时收起传输队列',
            )}
          </Group>
        </>
      )}
      <Notice error={action.error} />
      <div className="flex items-center justify-end">
        <button
          type="button"
          className="mp-text disabled:opacity-50"
          disabled={!modified}
          onClick={() => update(Object.fromEntries(fields.map((k) => [k, workspaceDefaults[k]])))}
        >
          <RotateCcw size={15} />
          {en ? 'Restore defaults' : '恢复本页默认值'}
        </button>
      </div>
    </fieldset>
  );
}
