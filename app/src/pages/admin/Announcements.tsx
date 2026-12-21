import { useEffect, useRef, useState } from 'react';
import { Bell, Pin, Plus } from 'lucide-react';
import Pagination from '../../components/ui/Pagination';
import Picker from '../../components/ui/Select';
import { TableSkeleton, type TableSkeletonColumn } from '../../components/ui/Skeleton';
import {
  ApiError,
  query,
  requestData,
  requestRaw,
  type AdminPage,
  type AdminQuery,
} from '../../lib/api';
import { formatDateTime } from '../../lib/i18n';
import { formatError } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import { admin, useAction, useKeepPrevious, useQuery, useResource, value } from './data';
import { Check, Field, Input } from './forms';
import { Badge, Empty, ErrorBar, Modal, Reload, Resource, SearchBox, Select, Table } from './ui';
import './announcements.css';
import { isNonChineseLocale } from '../../lib/appearance';

interface Announcement {
  id: string;
  title: string;
  content: string;
  status: 'draft' | 'published' | 'withdrawn';
  state: 'draft' | 'scheduled' | 'active' | 'expired' | 'withdrawn';
  group_ids: string[];
  starts_at: string | null;
  ends_at: string | null;
  pinned: boolean;
  popup: boolean;
  read_count: number;
  revision: number;
  updated_at: string;
}

type Dialog =
  | { mode: 'create'; item?: never }
  | { mode: 'edit' | 'publish' | 'withdraw' | 'delete'; item: Announcement };
type Groups = Record<string, string>;
const base = '/api/v1/admin/announcements';
const load = (params: AdminQuery) => requestData<AdminPage<Announcement>>(base + query(params));

function audience(item: Announcement, groups: Groups, en: boolean) {
  if (!item.group_ids.length) return en ? 'Everyone' : '全部用户';
  return item.group_ids
    .map((id) => groups[id] ?? (en ? 'Deleted group' : '已删除的用户组'))
    .join(en ? ', ' : '、');
}

export default function Announcements() {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const filters = useQuery({ limit: '10' });
  const filtered = Boolean(filters.params.q || filters.params.status);
  const source = useResource(load, filters.params);
  const groupSource = useResource(admin.listGroups);
  const initialAnnouncements = useKeepPrevious(source.data);
  const groupList = useKeepPrevious(groupSource.data);
  const [dialog, open] = useState<Dialog>();
  const tools = useRef<HTMLDivElement>(null);
  const groups = Object.fromEntries((groupList ?? []).map((g) => [g.id, g.name]));
  const states = en
    ? {
        draft: 'Draft',
        scheduled: 'Scheduled',
        active: 'Live',
        expired: 'Expired',
        withdrawn: 'Withdrawn',
      }
    : {
        draft: '草稿',
        scheduled: '待生效',
        active: '生效中',
        expired: '已过期',
        withdrawn: '已下架',
      };
  const labels = en
    ? { edit: 'Edit', publish: 'Publish', withdraw: 'Withdraw', delete: 'Delete' }
    : { edit: '编辑', publish: '发布', withdraw: '下架', delete: '删除' };
  const { data, reload } = source;
  useEffect(() => {
    if (data && data.page > Math.max(1, data.total_pages))
      filters.change('page', String(Math.max(1, data.total_pages)));
  }, [data, filters]);
  useEffect(() => {
    if (!data) return;
    const now = Date.now();
    const times = data.items
      .flatMap((a) => (a.status === 'published' ? [a.starts_at, a.ends_at] : []))
      .map((t) => (t ? Date.parse(t) : 0))
      .filter((t) => t > now);
    if (!times.length) return;
    const timer = setTimeout(reload, Math.min(Math.min(...times) - now + 100, 2147483647));
    return () => clearTimeout(timer);
  }, [data, reload]);
  function done(created: boolean) {
    open(undefined);
    if (created) filters.reset();
    reload();
  }
  const skeletonColumns: TableSkeletonColumn[] = en
    ? [
        { label: 'Announcement', kind: 'dual' },
        { label: 'Status', kind: 'badge', width: '100px' },
        { label: 'Audience', kind: 'text', width: '140px' },
        { label: 'Schedule', kind: 'dual', width: '180px' },
        { label: 'Readers', kind: 'short', width: '110px' },
        { label: 'Actions', kind: 'actions', width: '120px', align: 'right' },
      ]
    : [
        { label: '公告', kind: 'dual' },
        { label: '状态', kind: 'badge', width: '100px' },
        { label: '接收范围', kind: 'text', width: '140px' },
        { label: '有效期', kind: 'dual', width: '180px' },
        { label: '已读人数', kind: 'short', width: '110px' },
        { label: '操作', kind: 'actions', width: '120px', align: 'right' },
      ];
  if (!groupList && groupSource.error) {
    return (
      <ErrorBar
        message={groupSource.error}
        retry={() => {
          groupSource.reload();
          if (source.error) reload();
        }}
      />
    );
  }
  if (!initialAnnouncements && source.error) {
    return <ErrorBar message={source.error} retry={reload} />;
  }
  const initialLoading = !groupList || !initialAnnouncements;
  return (
    <>
      <div className="adm-actions ann-actions">
        <button
          className="adm-primary"
          disabled={initialLoading}
          onClick={() => open({ mode: 'create' })}
        >
          <Plus size={17} />
          {en ? 'New announcement' : '新建公告'}
        </button>
      </div>
      <div className="adm-panel adm-announcements">
        <div className="adm-tools" ref={tools}>
          <SearchBox filters={filters} label={en ? 'Search title or text' : '标题或正文'} />
          <Select
            filters={filters}
            name="status"
            label={en ? 'All statuses' : '全部状态'}
            items={states}
          />
          {filtered && (
            <button className="adm-link" onClick={filters.reset}>
              {en ? 'Reset' : '重置'}
            </button>
          )}
          <Reload
            reload={() => {
              reload();
              groupSource.reload();
            }}
          />
        </div>
        {initialLoading ? (
          <TableSkeleton bordered={false} rows={8} columns={skeletonColumns} />
        ) : (
          <>
            <ErrorBar message={groupSource.error} retry={groupSource.reload} />
            <Resource
              source={source}
              keepPrevious
              fallback={<TableSkeleton bordered={false} rows={8} columns={skeletonColumns} />}
            >
              {({ items, page, total, total_pages }) =>
                items.length ? (
                  <>
                    <Table
                      page={page}
                      head={
                        en
                          ? ['Announcement', 'Status', 'Audience', 'Schedule', 'Readers', 'Actions']
                          : ['公告', '状态', '接收范围', '有效期', '已读人数', '操作']
                      }
                    >
                      {items.map((item) => (
                        <tr key={item.id}>
                          <td>
                            <div className="ann-heading">
                              {item.pinned && <Pin size={14} aria-label={en ? 'Pinned' : '置顶'} />}
                              {item.popup && <Bell size={14} aria-label={en ? 'Popup' : '弹窗'} />}
                              <strong>{item.title}</strong>
                            </div>
                            <small className="ann-preview">{item.content}</small>
                          </td>
                          <td>
                            <Badge
                              tone={
                                item.state === 'active'
                                  ? 'success'
                                  : item.state === 'scheduled'
                                    ? 'warn'
                                    : 'info'
                              }
                            >
                              {states[item.state]}
                            </Badge>
                          </td>
                          <td className="ann-audience">{audience(item, groups, en)}</td>
                          <td className="ann-window">
                            {item.starts_at || item.ends_at ? (
                              <>
                                <span>
                                  {item.starts_at
                                    ? formatDateTime(locale, item.starts_at)
                                    : en
                                      ? 'On publication'
                                      : '发布时生效'}
                                </span>
                                <small>
                                  {item.ends_at
                                    ? (en ? 'Until ' : '至 ') + formatDateTime(locale, item.ends_at)
                                    : en
                                      ? 'No end date'
                                      : '长期有效'}
                                </small>
                              </>
                            ) : (
                              <>
                                <span>{en ? 'No end date' : '长期有效'}</span>
                                <small>
                                  {(en ? 'Updated ' : '更新于 ') +
                                    formatDateTime(locale, item.updated_at)}
                                </small>
                              </>
                            )}
                          </td>
                          <td className="ann-reads">
                            <span>
                              {item.read_count.toLocaleString(locale)}
                              {en ? (item.read_count === 1 ? ' reader' : ' readers') : ' 人已读'}
                            </span>
                            <span>v{item.revision}</span>
                          </td>
                          <td>
                            <div className="adm-row">
                              <button
                                className="adm-link"
                                onClick={() => open({ mode: 'edit', item })}
                              >
                                {labels.edit}
                              </button>
                              {item.status === 'published' ? (
                                <button
                                  className="adm-link"
                                  onClick={() => open({ mode: 'withdraw', item })}
                                >
                                  {labels.withdraw}
                                </button>
                              ) : (
                                <button
                                  className="adm-link"
                                  onClick={() => open({ mode: 'publish', item })}
                                >
                                  {labels.publish}
                                </button>
                              )}
                              <button
                                className="adm-link danger"
                                onClick={() => open({ mode: 'delete', item })}
                              >
                                {labels.delete}
                              </button>
                            </div>
                          </td>
                        </tr>
                      ))}
                    </Table>
                    <div className="adm-pager mp-hairline-t">
                      <span>
                        {en
                          ? total === 1
                            ? '1 announcement'
                            : `${total.toLocaleString(locale)} announcements`
                          : `共 ${total} 条`}
                      </span>
                      <Pagination
                        page={page}
                        pages={total_pages}
                        onChange={(n) => {
                          filters.change('page', String(n));
                          tools.current?.scrollIntoView({ block: 'nearest' });
                        }}
                      />
                    </div>
                  </>
                ) : (
                  <Empty
                    label={
                      filtered
                        ? en
                          ? 'No matching announcements'
                          : '未找到符合条件的公告'
                        : en
                          ? 'No announcements'
                          : '暂无公告'
                    }
                  />
                )
              }
            </Resource>
          </>
        )}
      </div>
      {dialog && (
        <AnnouncementDialog
          dialog={dialog}
          groups={groups}
          close={() => open(undefined)}
          done={done}
          reload={reload}
        />
      )}
    </>
  );
}

function localDate(iso?: string | null) {
  if (!iso) return '';
  const date = new Date(iso);
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

function dateValue(data: FormData, name: string, original?: string | null) {
  const raw = value(data, name);
  if (!raw) return null;
  return raw === localDate(original) ? original : new Date(raw).toISOString();
}

function AnnouncementDialog({
  dialog: { item, mode },
  groups,
  close,
  done,
  reload,
}: {
  dialog: Dialog;
  groups: Groups;
  close: () => void;
  done: (created: boolean) => void;
  reload: () => void;
}) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const { run, error, busy } = useAction();
  const [targeted, target] = useState(Boolean(item?.group_ids.length));
  const [stale, setStale] = useState(false);
  const editing = mode === 'create' || mode === 'edit';
  const published = item?.status === 'published';
  const title = (
    en
      ? {
          create: 'New announcement',
          edit: 'Edit announcement',
          publish: 'Publish announcement',
          withdraw: 'Withdraw announcement',
          delete: 'Delete announcement',
        }
      : {
          create: '新建公告',
          edit: '编辑公告',
          publish: '发布公告',
          withdraw: '下架公告',
          delete: '删除公告',
        }
  )[mode];
  const submit = (
    en
      ? {
          delete: 'Delete',
          withdraw: 'Withdraw',
          publish: 'Publish',
          create: 'Publish',
          edit: published ? 'Update announcement' : 'Publish',
        }
      : {
          delete: '确认删除',
          withdraw: '确认下架',
          publish: '确认发布',
          create: '发布',
          edit: published ? '更新公告' : '发布',
        }
  )[mode];
  const saved = en
    ? {
        delete: 'Announcement deleted',
        withdraw: 'Announcement withdrawn',
        publish: 'Announcement published',
        update: 'Announcement updated',
        draft: 'Draft saved',
        keep: 'Saved',
      }
    : {
        delete: '已删除',
        withdraw: '公告已下架',
        publish: '公告已发布',
        update: '公告已更新',
        draft: '草稿已保存',
        keep: '已保存',
      };
  const path = item ? base + '/' + encodeURIComponent(item.id) : base;
  async function save(data: FormData, keep: boolean) {
    const revision = item?.revision;
    const status = keep
      ? (item?.status ?? 'draft')
      : mode === 'withdraw'
        ? 'withdrawn'
        : 'published';
    const group_ids = targeted ? data.getAll('group_ids').map(String) : [];
    const starts_at = editing ? dateValue(data, 'starts_at', item?.starts_at) : item?.starts_at;
    const ends_at = editing ? dateValue(data, 'ends_at', item?.ends_at) : item?.ends_at;
    if (editing && !value(data, 'title')) throw Error(en ? 'Enter a title.' : '请填写标题');
    if (editing && !value(data, 'content')) throw Error(en ? 'Enter a message.' : '请填写正文');
    if (editing && targeted && !group_ids.length)
      throw Error(en ? 'Select at least one group.' : '请选择至少一个用户组');
    if (starts_at && ends_at && Date.parse(ends_at) <= Date.parse(starts_at))
      throw Error(en ? 'End must be after start.' : '结束时间须晚于开始时间');
    if (status === 'published' && mode !== 'delete' && ends_at && Date.parse(ends_at) <= Date.now())
      throw Error(
        en
          ? 'Edit the announcement to clear the end date or set a future date.'
          : '发布前请将结束时间改到未来或清空',
      );
    try {
      if (mode === 'delete')
        return await requestRaw<void>(path + query({ revision }), { method: 'DELETE' });
      const changes = editing
        ? {
            title: value(data, 'title'),
            content: value(data, 'content'),
            group_ids,
            starts_at,
            ends_at,
            pinned: data.has('pinned'),
            popup: data.has('popup'),
          }
        : {};
      await requestData(path, {
        method: item ? 'PATCH' : 'POST',
        body: { revision, status, ...changes },
      });
    } catch (e) {
      if (e instanceof ApiError && e.code === 'VERSION_CONFLICT') {
        setStale(true);
        reload();
        throw Error(
          en
            ? 'This announcement changed or was deleted. Copy any edits you need, then reopen it.'
            : '公告已更新或删除。请复制要保留的修改，关闭后重新打开。',
          { cause: e },
        );
      }
      if (en && e instanceof ApiError && e.fieldErrors) {
        const field = Object.keys(e.fieldErrors)[0];
        if (field === 'group_ids')
          throw Error('A group no longer exists. Select the audience again.', { cause: e });
        if (field === 'content' || field === 'title')
          throw Error('Enter a plain-text title and message without HTML tags.', { cause: e });
      }
      throw Error(formatError(locale, e), { cause: e });
    }
  }
  return (
    <Modal title={title} close={close} busy={busy}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget, (e.nativeEvent as SubmitEvent).submitter);
          const keep = data.has('keep');
          const message = !editing
            ? saved[mode]
            : keep
              ? item?.status === 'withdrawn'
                ? saved.keep
                : saved.draft
              : published
                ? saved.update
                : saved.publish;
          void run(
            () => save(data, keep),
            message,
            () => done(mode === 'create'),
          );
        }}
      >
        {editing ? (
          <fieldset className="adm-form ann-form" disabled={busy}>
            <Input
              wide
              required
              label={en ? 'Title' : '标题'}
              name="title"
              maxLength={120}
              defaultValue={item?.title}
            />
            <Field wide label={en ? 'Message' : '正文'} name="content">
              <textarea
                name="content"
                rows={5}
                required
                maxLength={10000}
                defaultValue={item?.content}
              />
            </Field>
            <Field wide label={en ? 'Audience' : '接收范围'} name="audience">
              <Picker
                label={en ? 'Audience' : '接收范围'}
                options={
                  en
                    ? { all: 'Everyone', groups: 'Selected groups' }
                    : { all: '全部用户', groups: '指定用户组' }
                }
                value={targeted ? 'groups' : 'all'}
                onChange={(v) => target(v === 'groups')}
              />
            </Field>
            <fieldset className="wide ann-groups mp-scroll" hidden={!targeted} disabled={!targeted}>
              {Object.entries(groups).map(([id, name]) => (
                <label key={id} className="adm-check">
                  <input
                    className="md-checkbox"
                    type="checkbox"
                    name="group_ids"
                    value={id}
                    defaultChecked={item?.group_ids.includes(id)}
                  />
                  {name}
                </label>
              ))}
              {item?.group_ids.some((id) => !groups[id]) && (
                <small>
                  {en
                    ? 'A selected group was deleted. Review the audience.'
                    : '原用户组已删除，请核对接收范围'}
                </small>
              )}
            </fieldset>
            <Input
              label={en ? 'Start (optional)' : '开始时间（可选）'}
              name="starts_at"
              type="datetime-local"
              defaultValue={localDate(item?.starts_at)}
            />
            <Input
              label={en ? 'End (optional)' : '结束时间（可选）'}
              name="ends_at"
              type="datetime-local"
              defaultValue={localDate(item?.ends_at)}
            />
            <div className="wide ann-switches">
              <Check label={en ? 'Pin to top' : '置顶'} name="pinned" initial={item?.pinned} />
              <Check label={en ? 'Show as popup' : '弹窗提醒'} name="popup" initial={item?.popup} />
            </div>
          </fieldset>
        ) : (
          item && (
            <div className="ann-confirm">
              <strong>{item.title}</strong>
              <small>{audience(item, groups, en)}</small>
              {mode === 'delete' ? (
                <p>
                  {en ? 'This also deletes all read receipts.' : '公告及全部已读记录将永久删除。'}
                </p>
              ) : mode === 'withdraw' ? (
                <p>
                  {en
                    ? 'Members will lose access immediately.'
                    : '下架后，用户将立即看不到这条公告。'}
                </p>
              ) : (
                <>
                  <p className="mp-scroll">{item.content}</p>
                  <small>
                    {item.starts_at
                      ? formatDateTime(locale, item.starts_at)
                      : en
                        ? 'On publication'
                        : '发布时生效'}{' '}
                    —{' '}
                    {item.ends_at
                      ? formatDateTime(locale, item.ends_at)
                      : en
                        ? 'No end date'
                        : '长期有效'}
                  </small>
                  {item.popup && <Badge tone="warn">{en ? 'Popup enabled' : '弹窗提醒'}</Badge>}
                </>
              )}
            </div>
          )
        )}
        <footer className="ann-footer">
          <ErrorBar message={error} />
          <button className="adm-secondary" type="button" disabled={busy} onClick={close}>
            {en ? 'Cancel' : '取消'}
          </button>
          {editing && !published && (
            <button className="adm-secondary" name="keep" type="submit" disabled={busy || stale}>
              {item?.status === 'withdrawn'
                ? en
                  ? 'Save'
                  : '保存'
                : en
                  ? 'Save draft'
                  : '保存草稿'}
            </button>
          )}
          <button
            className={mode === 'delete' ? 'adm-danger' : 'adm-primary'}
            type="submit"
            disabled={busy || stale}
          >
            {submit}
          </button>
        </footer>
      </form>
    </Modal>
  );
}
