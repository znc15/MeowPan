import { lazy, Suspense, useCallback, useState } from 'react';
import {
  FormSectionSkeleton,
  TableSkeleton,
  type TableSkeletonColumn,
} from '../../components/ui/Skeleton';
import { money } from '../../lib/resources';
import type { AdminShare } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import { useApp } from '../../lib/store';
import { admin, changed, useKeepPrevious, useQuery, useResource, value, when } from './data';
import { Check, Editor, Input } from './forms';
import { collectionLabel } from './shareTarget';
import {
  Action,
  Badge,
  ErrorBar,
  Modal,
  OwnerFilter,
  Reload,
  Resource,
  Results,
  SearchBox,
  Select,
  Table,
} from './ui';
import './shares.css';
import './file-list.css';
import { isNonChineseLocale } from '../../lib/appearance';

const ShareAccess = lazy(() => import('../../features/ShareAccess'));

type ManagedShare = AdminShare & {
  price_cents: number;
  public_read: boolean;
  derived: boolean;
  rule_count: number;
};
function summary(s: ManagedShare, locale: Locale) {
  const en = isNonChineseLocale(locale);
  const code = s.has_password ? (en ? 'Code required' : '提取码') : '';
  if (s.upload_only) return [en ? 'File request' : '收集文件', code].filter(Boolean).join(' / ');
  if (s.is_collection) return [collectionLabel(s, en), code].filter(Boolean).join(' / ');
  const access = en
    ? { derived: 'Reshared', public: 'Anyone with the link', private: 'Restricted' }
    : { derived: '再分享', public: '持链接者可读', private: '指定授权' };
  return [
    s.derived ? access.derived : s.public_read ? access.public : access.private,
    code,
    s.price_cents ? money(s.price_cents, locale) : '',
    s.rule_count ? (en ? `Rules: ${s.rule_count}` : s.rule_count + ' 条授权') : '',
  ]
    .filter(Boolean)
    .join(' / ');
}
export default function Shares() {
  const {
    refreshShares,
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const status = en
    ? { active: 'Active', expired: 'Expired', revoked: 'Revoked' }
    : { active: '有效', expired: '已过期', revoked: '已撤销' };
  const pricing = en ? 'Access and pricing' : '权限与定价';
  const filters = useQuery();
  const source = useResource(admin.listShares, filters.params);
  const initialShares = useKeepPrevious(source.data);
  const [id, edit] = useState('');
  const [access, configure] = useState<ManagedShare | null>(null);
  if (!initialShares && source.error) {
    return <ErrorBar message={source.error} retry={source.reload} />;
  }
  const head = en
    ? ['Shared content', 'Owner', 'Views / Downloads', 'Expires', 'Status', 'Actions']
    : ['分享目标', '分享者', '访问 / 下载', '有效期', '状态', '操作'];
  const skeletonColumns: TableSkeletonColumn[] = [
    { label: head[0], kind: 'avatar-text' },
    { label: head[1], kind: 'avatar-text', width: '175px' },
    { label: head[2], kind: 'short', width: '115px' },
    { label: head[3], kind: 'text', width: '150px' },
    { label: head[4], kind: 'badge', width: '92px' },
    { label: head[5], kind: 'actions', width: '96px', align: 'right' },
  ];
  const done = () => {
    source.reload();
    void refreshShares();
  };
  return (
    <div className="adm-panel adm-shares">
      <div className="adm-tools">
        <SearchBox label={en ? 'Share or item name' : '分享名称或合集成员'} filters={filters} />
        <OwnerFilter filters={filters} />
        <Select
          name="status"
          label={en ? 'All statuses' : '全部状态'}
          filters={filters}
          items={status}
        />
        <Select
          name="has_password"
          label={en ? 'Access code' : '提取码'}
          filters={filters}
          items={
            en
              ? { true: 'Code required', false: 'No code' }
              : { true: '有提取码', false: '无提取码' }
          }
        />
        <Reload reload={source.reload} />
      </div>
      {!initialShares ? (
        <TableSkeleton variant="admin" bordered={false} rows={10} columns={skeletonColumns} />
      ) : (
        <Results
          source={source}
          filters={filters}
          fallback={
            <TableSkeleton variant="admin" bordered={false} rows={10} columns={skeletonColumns} />
          }
        >
          {({ items, page }) => (
            <Table page={page} head={head}>
              {items.map((s) => (
                <tr key={s.id} data-admin-request={s.upload_only ? s.id : undefined}>
                  <td>
                    <strong>{s.node_name}</strong>
                    <small>{summary(s as ManagedShare, locale)}</small>
                  </td>
                  <td>
                    {s.owner_name}
                    <small>{s.owner_email}</small>
                  </td>
                  <td>
                    <span className="share-stat-label">
                      {en ? 'Views / Downloads' : '访问 / 下载'}{' '}
                    </span>
                    {s.views} / {s.downloads}
                  </td>
                  <td>
                    <span className="share-stat-label">{en ? 'Expires' : '有效期'} </span>
                    {s.expires_at ? when(s.expires_at, locale) : en ? 'Never' : '永久'}
                  </td>
                  <td>
                    <Badge
                      tone={
                        s.status === 'active'
                          ? 'success'
                          : s.status === 'expired'
                            ? 'warn'
                            : 'error'
                      }
                    >
                      {status[s.status]}
                    </Badge>
                  </td>
                  <td>
                    <div className="adm-row">
                      <button className="adm-link" onClick={() => edit(s.id)}>
                        {en ? 'Edit details' : '详情与编辑'}
                      </button>
                      {s.status === 'active' &&
                        !s.upload_only &&
                        !s.is_collection &&
                        !(s as ManagedShare).derived && (
                          <button className="adm-link" onClick={() => configure(s as ManagedShare)}>
                            {pricing}
                          </button>
                        )}
                      {s.status === 'revoked' && !(s.is_collection && s.item_count === 0) && (
                        <Action
                          label={en ? 'Restore link' : '恢复分享'}
                          action={() => admin.updateShare(s.id, { revoked: false })}
                          message={en ? 'Link restored' : '已恢复授权'}
                          done={done}
                        />
                      )}
                      {s.status !== 'revoked' && (
                        <Action
                          label={en ? 'Revoke link' : '撤销分享'}
                          confirm={
                            en
                              ? `Revoke the link to “${s.node_name}”?`
                              : `撤销「${s.node_name}」的分享链接？`
                          }
                          action={() => admin.updateShare(s.id, { revoked: true })}
                          message={en ? 'Link revoked' : '已撤销分享'}
                          done={done}
                        />
                      )}
                      <Action
                        label={en ? 'Delete permanently' : '彻底删除'}
                        confirm={
                          en
                            ? `Permanently delete the link and history for “${s.node_name}”?`
                            : `永久删除「${s.node_name}」的分享链接和记录？`
                        }
                        action={() => admin.deleteShare(s.id)}
                        message={en ? 'Link deleted' : '已删除分享'}
                        done={done}
                      />
                    </div>
                  </td>
                </tr>
              ))}
            </Table>
          )}
        </Results>
      )}
      {access && (
        <Modal title={pricing} close={() => configure(null)}>
          <Suspense fallback={<FormSectionSkeleton sections={1} fieldsPerSection={3} />}>
            <ShareAccess
              id={access.id}
              root={{ id: access.node_id, display_name: access.node_name, kind: access.node_kind }}
              done={() => {
                configure(null);
                done();
              }}
            />
          </Suspense>
        </Modal>
      )}
      {id && <ShareEditor id={id} close={() => edit('')} done={done} />}
    </div>
  );
}
function localDate(raw: string | null) {
  if (!raw) return '';
  const d = new Date(raw);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}
function ShareEditor({ id, close, done }: { id: string; close: () => void; done: () => void }) {
  const {
    state: { locale },
  } = useApp();
  const en = isNonChineseLocale(locale);
  const load = useCallback(() => admin.getShare(id), [id]);
  const source = useResource(load);
  return (
    <Modal title={en ? 'Share details' : '分享详情'} close={close}>
      <Resource
        source={source}
        fallback={<FormSectionSkeleton sections={1} fieldsPerSection={3} />}
      >
        {(s) => (
          <>
            <dl className="adm-detail">
              <dt>
                {s.upload_only
                  ? en
                    ? 'File request'
                    : '收集文件'
                  : collectionLabel(s, en) || (en ? 'Target' : '目标')}
              </dt>
              <dd>{s.is_collection ? s.node_name : s.node_path}</dd>
              <dt>{en ? 'Owner' : '分享者'}</dt>
              <dd>{s.owner_email}</dd>
              <dt>{en ? 'Created' : '创建时间'}</dt>
              <dd>{when(s.created_at, locale)}</dd>
              <dt>{en ? 'Access code' : '提取码'}</dt>
              <dd>{s.has_password ? (en ? 'Required' : '已设置') : en ? 'None' : '未设置'}</dd>
              <dt>{en ? 'Views / Downloads' : '访问 / 下载'}</dt>
              <dd>
                {s.views} / {s.downloads}
              </dd>
            </dl>
            <Editor
              done={done}
              close={close}
              save={async (data) => {
                const end = value(data, 'expires_at');
                const patch = changed(s, {
                  allow_preview: data.has('allow_preview'),
                  allow_download: data.has('allow_download'),
                  ...(end !== localDate(s.expires_at)
                    ? { expires_at: end ? new Date(end).toISOString() : null }
                    : {}),
                });
                if (Object.keys(patch).length) await admin.updateShare(id, patch);
              }}
            >
              <Input
                type="datetime-local"
                label={en ? 'Expires (leave blank for no expiry)' : '到期时间（留空为永久）'}
                wide
                name="expires_at"
                defaultValue={localDate(s.expires_at)}
              />
              {!s.upload_only && (
                <>
                  <Check
                    name="allow_preview"
                    label={en ? 'Allow preview' : '允许预览'}
                    initial={s.allow_preview}
                  />
                  <Check
                    name="allow_download"
                    label={en ? 'Allow download' : '允许下载'}
                    initial={s.allow_download}
                  />
                </>
              )}
            </Editor>
          </>
        )}
      </Resource>
    </Modal>
  );
}
