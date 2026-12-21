import { useState } from 'react';
import { Plus } from 'lucide-react';
import type { AdminGroup, AdminPolicy } from '../../lib/api';
import type { GroupOptions } from '../../lib/types';
import Select from '../../components/ui/Select';
import { TableSkeleton } from '../../components/ui/Skeleton';
import { useApp } from '../../lib/store';
import { admin, bytes, changed, useResource, value } from './data';
import { Area, Check, Field, Editor, Input, PagedFields, Size } from './forms';
import { isEnglish } from './adminTheme';
import { Action, Badge, Empty, PagedTable, Resource } from './ui';
import './accounts.css';
import './groups.css';

type RoutedGroup = AdminGroup & {
  policy_ids: string[];
  balance_weights: Record<string, number>;
  balance_region: string;
  allow_policy_migration: boolean;
};

const load = () =>
  Promise.all([
    admin.listGroups() as Promise<RoutedGroup[]>,
    admin.listPolicies(),
    admin.getSettings(),
  ]);

function sectionLabels(en: boolean) {
  return {
    basic: en ? 'Basics and quota' : '基本信息与配额',
    storage: en ? 'Storage policies' : '存储策略',
    share: en ? 'Sharing' : '分享权限',
    files: en ? 'File management' : '文件管理',
    transfer: en ? 'Upload and download limits' : '上传与下载控制',
  };
}

function PolicyFields({
  group,
  policies,
  initial,
}: {
  group?: RoutedGroup | null;
  policies: AdminPolicy[];
  initial: string;
}) {
  const en = isEnglish(useApp().state.locale);
  const defaultStorage = en ? 'Default storage' : '默认存储策略';
  const regionLabel = en ? 'Allocation region' : '分配区域';
  const weight = en ? 'Weight' : '权重';
  const [selected, select] = useState(group?.policy_ids ?? [initial]);
  const [primary, setPrimary] = useState(initial);
  const [balance, setBalance] = useState(Object.keys(group?.balance_weights ?? {}).length > 0);
  const [region, setRegion] = useState(group?.balance_region ?? '');
  const shown = policies.filter((p) => p.enabled || group?.policy_ids.includes(p.id));
  const active = shown.filter((p) => p.enabled && selected.includes(p.id));
  const areas = [...new Set(active.map((p) => p.region).filter(Boolean))];
  return (
    <>
      <PagedFields>
        {shown.map((p) => (
          <div key={p.id} className="wide flex items-center gap-3">
            <label className="adm-check adm-group-policy min-w-0 flex-1">
              <input
                type="checkbox"
                className="md-checkbox"
                checked={selected.includes(p.id)}
                disabled={primary === p.id}
                onChange={(e) =>
                  select(
                    e.target.checked ? [...selected, p.id] : selected.filter((id) => id !== p.id),
                  )
                }
              />
              <span>
                {p.label}
                {p.region ? ' / ' + p.region : ''}
                {!p.enabled && (en ? ' / Disabled' : ' / 已停用')}
              </span>
            </label>
            {selected.includes(p.id) && <input type="hidden" name="policy_ids" value={p.id} />}
            {balance && selected.includes(p.id) && (
              <div className="w-28">
                <Input
                  label={weight}
                  aria-label={p.label + (en ? ' weight' : '权重')}
                  type="number"
                  min={0}
                  max={10000}
                  step={1}
                  required
                  name={'weight:' + p.id}
                  defaultValue={
                    group?.balance_weights[p.id] ??
                    (group && Object.keys(group.balance_weights).length ? 0 : 1)
                  }
                />
              </div>
            )}
          </div>
        ))}
      </PagedFields>
      <Field label={defaultStorage} name="default_policy_id">
        <Select
          name="default_policy_id"
          label={defaultStorage}
          value={primary}
          options={Object.fromEntries(active.map((p) => [p.id, p.label]))}
          onChange={setPrimary}
        />
      </Field>
      <label className="adm-check">
        <input
          type="checkbox"
          className="md-switch"
          name="balance"
          checked={balance}
          onChange={(e) => setBalance(e.target.checked)}
        />
        {en ? 'Weighted allocation' : '按权重分配'}
      </label>
      {balance && (
        <Field label={regionLabel} name="balance_region" wide>
          <Select
            label={regionLabel}
            name="balance_region"
            options={{
              '': en ? 'All regions' : '全部区域',
              ...Object.fromEntries(areas.map((area) => [area, area])),
            }}
            value={areas.includes(region) ? region : ''}
            onChange={setRegion}
          />
        </Field>
      )}
      <Check
        name="allow_policy_migration"
        label={en ? 'Allow moving files between policies' : '允许存储策略转移'}
        initial={group?.allow_policy_migration ?? true}
      />
    </>
  );
}

/** Number options are omitted when blank so the backend keeps its default. */
function NumberOption({
  name,
  label,
  initial,
  min = 0,
  max = 2147483647,
  hint,
}: {
  name: string;
  label: string;
  initial?: number;
  min?: number;
  max?: number;
  hint?: string;
}) {
  return (
    <Input
      name={'opt:' + name}
      label={label}
      type="number"
      min={min}
      max={max}
      step={1}
      defaultValue={initial ?? ''}
      placeholder={hint}
    />
  );
}

/**
 * Collects every optional permission switch, numeric cap and extension list.
 * Blank numerics are dropped so the backend keeps its own default.
 */
function groupOptions(data: FormData): GroupOptions {
  const options: GroupOptions = {};
  const numbers = {
    'opt:max_share_count': 'max_share_count',
    'opt:max_share_expiry_days': 'max_share_expiry_days',
    'opt:max_walk_files': 'max_walk_files',
    'opt:max_versions': 'max_versions',
    'opt:direct_link_batch_limit': 'direct_link_batch_limit',
    'opt:upload_speed_limit_kbps': 'upload_speed_limit_kbps',
    'opt:max_concurrent_uploads': 'max_concurrent_uploads',
  } as const;
  for (const [field, key] of Object.entries(numbers)) {
    const raw = value(data, field);
    if (raw !== '') options[key] = Number(raw);
  }
  for (const key of ['allowed_extensions', 'blocked_extensions'] as const) {
    const items = value(data, 'opt:' + key)
      .split(/[\s,，]+/)
      .map((item) => item.replace(/^\./, '').toLowerCase())
      .filter(Boolean);
    if (items.length) options[key] = [...new Set(items)];
  }
  const switches = {
    'opt:allow_view_shares': 'allow_view_shares',
    'opt:share_free_paid': 'share_free_paid',
    'opt:allow_anonymous_write_share': 'allow_anonymous_write_share',
    'opt:allow_archive_compress': 'allow_archive_compress',
    'opt:allow_archive_extract': 'allow_archive_extract',
    'opt:allow_select_offline_node': 'allow_select_offline_node',
    'opt:server_archive_download': 'server_archive_download',
    'opt:direct_link_enabled': 'direct_link_enabled',
    'opt:direct_link_redirect': 'direct_link_redirect',
    'opt:direct_link_reuse': 'direct_link_reuse',
    'opt:allow_dir_direct_link': 'allow_dir_direct_link',
    'opt:allow_advanced_delete': 'allow_advanced_delete',
  } as const;
  for (const [field, key] of Object.entries(switches)) options[key] = data.has(field);
  const note = value(data, 'opt:custom_note');
  if (note) options.custom_note = note;
  return options;
}

export default function Groups() {
  const source = useResource(load);
  const {
    refreshBootstrap,
    state: { locale },
  } = useApp();
  const en = isEnglish(locale);
  const s = sectionLabels(en);
  const permissions = {
    share_enabled: en ? 'Sharing' : '分享',
    drive_enabled: en ? 'Cloud drives' : '云盘连接',
    webdav_enabled: 'WebDAV',
    allow_remote_download: en ? 'Remote download' : '离线下载',
    allow_policy_migration: en ? 'Storage migration' : '存储迁移',
  };
  const keys = Object.keys(permissions) as (keyof typeof permissions)[];
  const createGroup = en ? 'New group' : '新建用户组';
  const members = en ? 'Members' : '成员';
  const policy = en ? 'Default policy' : '默认策略';
  const quota = en ? 'Quota' : '配额';
  const fileLimit = en ? 'File limit' : '单文件上限';
  const speed = en ? 'Speed limit' : '限速';
  const trash = en ? 'Trash' : '回收站';
  const grants = en ? 'Permissions' : '权限';
  const [editing, edit] = useState<RoutedGroup | null>();
  const done = () => {
    source.reload();
    void refreshBootstrap();
  };
  const skeleton = (
    <div className="adm-panel adm-groups">
      <TableSkeleton
        variant="admin"
        bordered={false}
        rows={6}
        columns={[
          { label: en ? 'Group' : '用户组', kind: 'avatar-text' },
          { label: members, kind: 'short', width: '80px' },
          { label: policy, kind: 'dual', width: '150px' },
          { label: quota + ' / ' + fileLimit, kind: 'dual', width: '150px' },
          { label: speed, kind: 'short', width: '90px' },
          { label: trash, kind: 'short', width: '80px' },
          { label: grants, kind: 'badge', width: '130px' },
          { label: en ? 'Actions' : '操作', kind: 'actions', width: '96px', align: 'right' },
        ]}
      />
    </div>
  );
  return (
    <Resource source={source} keepPrevious fallback={skeleton}>
      {([groups, policies, settings]) => (
        <>
          <div className="adm-actions">
            <button className="adm-primary" onClick={() => edit(null)}>
              <Plus size={18} />
              {createGroup}
            </button>
          </div>
          <div className="adm-panel adm-groups">
            {groups.length ? (
              <PagedTable
                items={groups}
                head={[
                  en ? 'Group' : '用户组',
                  members,
                  policy,
                  quota + ' / ' + fileLimit,
                  speed,
                  trash,
                  grants,
                  en ? 'Actions' : '操作',
                ]}
              >
                {(g) => {
                  const count = policies.filter(
                    (p) => p.enabled && g.policy_ids.includes(p.id),
                  ).length;
                  const weighted = Object.keys(g.balance_weights).length > 0;
                  return (
                    <tr key={g.id}>
                      <td className="adm-account-wide">
                        <strong>{g.name}</strong>
                        {settings.default_group_id === g.id && (
                          <small>{en ? 'Default signup group' : '注册默认组'}</small>
                        )}
                        {g.options?.custom_note && <small>{g.options.custom_note}</small>}
                      </td>
                      <td data-label={members}>{g.member_count}</td>
                      <td data-label={policy}>
                        {g.default_policy_name || g.default_policy_id}
                        <small>
                          {en
                            ? `${count} ${count === 1 ? 'policy' : 'policies'} available`
                            : `${count} 个可用存储`}
                          {weighted && (en ? ' / Weighted' : ' / 加权分配')}
                        </small>
                      </td>
                      <td className="adm-group-limits">
                        <span data-label={quota}>{bytes(g.quota_limit_bytes, locale)}</span>
                        <small data-label={fileLimit}>{bytes(g.max_file_size_bytes, locale)}</small>
                      </td>
                      <td data-label={speed}>
                        {g.speed_limit_kbps
                          ? g.speed_limit_kbps + ' kbps'
                          : en
                            ? 'Unlimited'
                            : '不限速'}
                      </td>
                      <td data-label={trash}>
                        {en
                          ? `${g.trash_retention_days} ${g.trash_retention_days === 1 ? 'day' : 'days'}`
                          : `${g.trash_retention_days} 天`}
                      </td>
                      <td className="adm-account-wide" data-label={grants}>
                        <div className="adm-row">
                          {keys.some((k) => g[k])
                            ? keys
                                .filter((k) => g[k])
                                .map((k) => <Badge key={k}>{permissions[k]}</Badge>)
                            : en
                              ? 'None'
                              : '未授权'}
                        </div>
                      </td>
                      <td className="adm-account-wide">
                        <div className="adm-row">
                          <button className="adm-link" onClick={() => edit(g)}>
                            {en ? 'Edit' : '编辑'}
                          </button>
                          <Action
                            label={en ? 'Delete group' : '删除用户组'}
                            confirm={en ? `Delete group “${g.name}”?` : `删除用户组「${g.name}」？`}
                            action={() => admin.deleteGroup(g.id)}
                            done={done}
                            message={en ? 'Group deleted' : '已删除用户组'}
                          />
                        </div>
                      </td>
                    </tr>
                  );
                }}
              </PagedTable>
            ) : (
              <Empty />
            )}
          </div>
          {editing !== undefined && (
            <Editor
              title={editing ? (en ? 'Edit group' : '编辑用户组') : createGroup}
              close={() => edit(undefined)}
              done={done}
              save={async (data) => {
                const ids = data.getAll('policy_ids').map(String);
                const options = groupOptions(data);

                const body = {
                  policy_ids: ids,
                  allow_policy_migration: data.has('allow_policy_migration'),
                  balance_weights: data.has('balance')
                    ? Object.fromEntries(ids.map((id) => [id, Number(data.get('weight:' + id))]))
                    : {},
                  balance_region: value(data, 'balance_region'),
                  name: value(data, 'name'),
                  default_policy_id: value(data, 'default_policy_id'),
                  quota_limit_bytes: value(data, 'quota_limit_bytes'),
                  max_file_size_bytes: value(data, 'max_file_size_bytes'),
                  trash_retention_days: Number(data.get('trash_retention_days')),
                  speed_limit_kbps: Number(data.get('speed_limit_kbps')),
                  share_enabled: data.has('share_enabled'),
                  drive_enabled: data.has('drive_enabled'),
                  webdav_enabled: data.has('webdav_enabled'),
                  allow_remote_download: data.has('allow_remote_download'),
                  options,
                };
                if (!editing) return admin.createGroup(body);
                const patch = changed(editing, body);
                return Object.keys(patch).length ? admin.updateGroup(editing.id, patch) : undefined;
              }}
            >
              <h2 className="wide">{s.basic}</h2>
              <Input
                label={en ? 'Group name' : '用户组名称'}
                name="name"
                defaultValue={editing?.name}
                required
                maxLength={120}
              />
              <Input
                name="speed_limit_kbps"
                label={speed + ' (kbps)'}
                type="number"
                min={0}
                max={2147483647}
                required
                defaultValue={editing?.speed_limit_kbps ?? 0}
              />
              <Size
                name="quota_limit_bytes"
                label={en ? 'Initial capacity' : '初始容量'}
                initial={editing?.quota_limit_bytes ?? '50000000000'}
              />
              <Size
                name="max_file_size_bytes"
                label={en ? 'Max file size' : '单文件上限'}
                initial={editing?.max_file_size_bytes ?? settings.max_upload_bytes}
              />
              <Input
                name="trash_retention_days"
                label={en ? 'Trash retention (days)' : '回收站保留天数'}
                type="number"
                min={0}
                max={36500}
                required
                defaultValue={editing?.trash_retention_days ?? settings.trash_retention_days}
              />
              <Area
                name="opt:custom_note"
                label={en ? 'Internal note' : '自定义备注'}
                initial={editing?.options?.custom_note}
              />

              <h2 className="wide mp-hairline-t">{s.storage}</h2>
              <PolicyFields
                policies={policies}
                group={editing}
                initial={editing?.default_policy_id ?? settings.default_policy_id}
              />

              <h2 className="wide mp-hairline-t">{s.share}</h2>
              <Check
                name="share_enabled"
                label={en ? 'Create share links' : '创建分享链接'}
                initial={editing?.share_enabled ?? true}
              />
              <Check
                name="opt:allow_view_shares"
                label={en ? 'Open shares from others' : '访问他人分享'}
                initial={editing?.options?.allow_view_shares ?? true}
              />
              <Check
                name="opt:share_free_paid"
                label={en ? 'Free access to paid shares' : '免付费访问付费分享'}
                initial={editing?.options?.share_free_paid ?? false}
              />
              <Check
                name="opt:allow_anonymous_write_share"
                label={en ? 'Anonymous uploads to write shares' : '允许匿名上传写权限分享'}
                initial={editing?.options?.allow_anonymous_write_share ?? false}
              />
              <NumberOption
                name="max_share_count"
                label={en ? 'Max active shares' : '最大有效分享数'}
                initial={editing?.options?.max_share_count}
                hint={en ? 'Unlimited' : '不限'}
              />
              <NumberOption
                name="max_share_expiry_days"
                label={en ? 'Max share lifetime (days)' : '最长分享有效期（天）'}
                initial={editing?.options?.max_share_expiry_days}
                hint={en ? 'No limit' : '不限'}
              />

              <h2 className="wide mp-hairline-t">{s.files}</h2>
              <Check
                name="webdav_enabled"
                label="WebDAV"
                initial={editing?.webdav_enabled ?? false}
              />
              <Check
                name="allow_remote_download"
                label={en ? 'Offline download' : '离线下载'}
                initial={editing?.allow_remote_download ?? false}
              />
              <Check
                name="opt:allow_archive_compress"
                label={en ? 'Online compression' : '在线压缩'}
                initial={editing?.options?.allow_archive_compress ?? true}
              />
              <Check
                name="opt:allow_archive_extract"
                label={en ? 'Online extraction' : '在线解压'}
                initial={editing?.options?.allow_archive_extract ?? true}
              />
              <Check
                name="opt:allow_select_offline_node"
                label={en ? 'Choose the offline download node' : '允许选择离线节点'}
                initial={editing?.options?.allow_select_offline_node ?? false}
              />
              <NumberOption
                name="max_walk_files"
                label={en ? 'Max files per operation' : '最大遍历文件数'}
                initial={editing?.options?.max_walk_files}
                hint={en ? 'Server limit' : '服务端默认'}
              />
              <NumberOption
                name="max_versions"
                label={en ? 'Max version history per file' : '单文件最大历史版本数'}
                initial={editing?.options?.max_versions}
                min={0}
                max={1000}
                hint={en ? 'Server limit' : '服务端默认'}
              />
              <Check
                name="opt:allow_advanced_delete"
                label={en ? 'Advanced delete options' : '高级删除选项'}
                initial={editing?.options?.allow_advanced_delete ?? false}
              />

              <h2 className="wide mp-hairline-t">{s.transfer}</h2>
              <NumberOption
                name="upload_speed_limit_kbps"
                label={en ? 'Upload limit (kbps)' : '上传限速（kbps）'}
                initial={editing?.options?.upload_speed_limit_kbps}
                hint={en ? 'Use group default' : '沿用组默认'}
              />
              <NumberOption
                name="max_concurrent_uploads"
                label={en ? 'Max concurrent uploads' : '最大并发上传数'}
                initial={editing?.options?.max_concurrent_uploads}
                hint={en ? 'Server limit' : '服务端默认'}
              />
              <Check
                name="opt:server_archive_download"
                label={en ? 'Server-side ZIP downloads' : '服务端打包下载'}
                initial={editing?.options?.server_archive_download ?? false}
              />
              <Check
                name="opt:direct_link_enabled"
                label={en ? 'Create direct links' : '获取直链'}
                initial={editing?.options?.direct_link_enabled ?? false}
              />
              <Check
                name="drive_enabled"
                label={en ? 'Cloud drives' : '云盘连接'}
                initial={editing?.drive_enabled ?? false}
              />
              <NumberOption
                name="direct_link_batch_limit"
                label={en ? 'Direct links per batch' : '批量直链上限'}
                initial={editing?.options?.direct_link_batch_limit}
                min={1}
                max={1000}
                hint="100"
              />
              <Check
                name="opt:direct_link_redirect"
                label={en ? 'Redirect direct links' : '重定向直链'}
                initial={editing?.options?.direct_link_redirect ?? false}
              />
              <Check
                name="opt:direct_link_reuse"
                label={en ? 'Reuse existing direct links' : '重用已有直链'}
                initial={editing?.options?.direct_link_reuse ?? false}
              />
              <Check
                name="opt:allow_dir_direct_link"
                label={en ? 'Direct links for folders' : '目录直链'}
                initial={editing?.options?.allow_dir_direct_link ?? false}
              />
              <Area
                name="opt:allowed_extensions"
                label={en ? 'Allowed extensions' : '允许扩展名'}
                initial={editing?.options?.allowed_extensions?.join(', ')}
              />
              <Area
                name="opt:blocked_extensions"
                label={en ? 'Blocked extensions' : '禁止扩展名'}
                initial={editing?.options?.blocked_extensions?.join(', ')}
              />
            </Editor>
          )}
        </>
      )}
    </Resource>
  );
}
