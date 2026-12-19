import { useCallback, useState } from 'react';
import ShareAccess from '../../features/ShareAccess';
import { money } from '../../lib/resources';
import type { AdminShare } from '../../lib/api';
import { useApp } from '../../lib/store';
import { admin, changed, useQuery, useResource, value, when } from './data';
import { Check, Editor, Input } from './forms';
import {
  Action,
  Badge,
  Modal,
  OwnerFilter,
  Reload,
  Resource,
  Results,
  SearchBox,
  Select,
  Table,
} from './ui';

type ManagedShare = AdminShare & {
  price_cents: number;
  public_read: boolean;
  derived: boolean;
  rule_count: number;
};
function summary(s: ManagedShare) {
  return [
    s.derived ? '再分享' : s.public_read ? '持链接者可读' : '指定授权',
    s.has_password ? '提取码' : '',
    s.price_cents ? money(s.price_cents) : '',
    s.rule_count ? s.rule_count + ' 条授权' : '',
  ]
    .filter(Boolean)
    .join(' / ');
}
const status = { active: '有效', expired: '已过期', revoked: '已撤销' };
export default function Shares() {
  const { refreshShares } = useApp();
  const filters = useQuery();
  const source = useResource(admin.listShares, filters.params);
  const [id, edit] = useState('');
  const [access, configure] = useState<ManagedShare | null>(null);
  const done = () => {
    source.reload();
    void refreshShares();
  };
  return (
    <div className="adm-panel">
      <div className="adm-tools">
        <SearchBox label="搜索分享" filters={filters} />
        <OwnerFilter filters={filters} />
        <Select name="status" label="全部状态" filters={filters} items={status} />
        <Select
          name="has_password"
          label="提取码"
          filters={filters}
          items={{ true: '有提取码', false: '无提取码' }}
        />
        <Reload reload={source.reload} />
      </div>
      <Results source={source} filters={filters}>
        {({ items }) => (
          <Table head={['分享目标', '分享者', '访问 / 下载', '有效期', '状态', '操作']}>
            {items.map((s) => (
              <tr key={s.id}>
                <td>
                  <strong>{s.node_name}</strong>
                  <small>{summary(s as ManagedShare)}</small>
                </td>
                <td>
                  {s.owner_name}
                  <small>{s.owner_email}</small>
                </td>
                <td>
                  {s.views} / {s.downloads}
                </td>
                <td>{s.expires_at ? when(s.expires_at) : '永久'}</td>
                <td>
                  <Badge
                    tone={
                      s.status === 'active' ? 'success' : s.status === 'expired' ? 'warn' : 'error'
                    }
                  >
                    {status[s.status]}
                  </Badge>
                </td>
                <td>
                  <div className="adm-row">
                    <button className="adm-link" onClick={() => edit(s.id)}>
                      详情与编辑
                    </button>
                    {s.status === 'active' && !(s as ManagedShare).derived && (
                      <button className="adm-link" onClick={() => configure(s as ManagedShare)}>
                        权限与定价
                      </button>
                    )}
                    {s.status === 'revoked' ? (
                      <Action
                        label="恢复分享"
                        action={() => admin.updateShare(s.id, { revoked: false })}
                        message="已恢复授权"
                        done={done}
                      />
                    ) : (
                      <Action
                        label="撤销分享"
                        confirm={'撤销「' + s.node_name + '」的分享链接？'}
                        action={() => admin.updateShare(s.id, { revoked: true })}
                        message="已撤销分享"
                        done={done}
                      />
                    )}
                    <Action
                      label="彻底删除"
                      confirm={'永久删除「' + s.node_name + '」的分享链接和记录？'}
                      action={() => admin.deleteShare(s.id)}
                      message="已删除分享"
                      done={done}
                    />
                  </div>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Results>
      {access && (
        <Modal title="权限与定价" close={() => configure(null)}>
          <ShareAccess
            id={access.id}
            root={{ id: access.node_id, display_name: access.node_name, kind: access.node_kind }}
            done={() => {
              configure(null);
              done();
            }}
          />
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
  const load = useCallback(() => admin.getShare(id), [id]);
  const source = useResource(load);
  return (
    <Modal title="分享详情" close={close}>
      <Resource source={source}>
        {(s) => (
          <>
            <dl className="adm-detail">
              <dt>目标</dt>
              <dd>{s.node_path}</dd>
              <dt>分享者</dt>
              <dd>{s.owner_email}</dd>
              <dt>创建时间</dt>
              <dd>{when(s.created_at)}</dd>
              <dt>提取码</dt>
              <dd>{s.has_password ? '已设置' : '未设置'}</dd>
              <dt>访问 / 下载</dt>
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
                label="到期时间（留空为永久）"
                wide
                name="expires_at"
                defaultValue={localDate(s.expires_at)}
              />
              <Check name="allow_preview" label="允许预览" initial={s.allow_preview} />
              <Check name="allow_download" label="允许下载" initial={s.allow_download} />
            </Editor>
          </>
        )}
      </Resource>
    </Modal>
  );
}
