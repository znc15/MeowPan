import { useApp } from '../../lib/store';
import { admin, changed, useResource, value } from './data';
import { Area, Check, Choice, Editor, Input, Size } from './forms';
import { Resource } from './ui';

const load = () => Promise.all([admin.getSettings(), admin.listGroups(), admin.listPolicies()]);
export default function Settings() {
  const source = useResource(load);
  const { refreshBootstrap, toast } = useApp();
  return (
    <Resource source={source}>
      {([s, groups, policies]) => (
        <div className="adm-panel adm-box">
          <Editor
            done={source.reload}
            submit="保存设置"
            save={async (data) => {
              const patch = changed(s, {
                site_name: value(data, 'site_name'),
                site_subtitle: value(data, 'site_subtitle'),
                site_announcement: value(data, 'site_announcement'),
                registration_enabled: data.has('registration_enabled'),
                default_group_id: value(data, 'default_group_id'),
                default_policy_id: value(data, 'default_policy_id'),
                max_upload_bytes: value(data, 'max_upload_bytes'),
                default_chunk_bytes: value(data, 'default_chunk_bytes'),
                trash_retention_days: Number(data.get('trash_retention_days')),
                public_share_enabled: data.has('public_share_enabled'),
                drive_enabled: data.has('drive_enabled'),
                offline_enabled: data.has('offline_enabled'),
              });
              if (!Object.keys(patch).length) {
                toast('设置未更改');
                return false;
              }
              await admin.updateSettings(patch);
              await refreshBootstrap();
            }}
          >
            <h2 className="wide">站点信息</h2>
            <Input name="site_name" label="站点名称" defaultValue={s.site_name} required />
            <Input name="site_subtitle" label="副标题" defaultValue={s.site_subtitle} />
            <Area name="site_announcement" label="站点公告" initial={s.site_announcement} />
            <h2 className="wide mp-hairline-t">注册与默认策略</h2>
            <Choice
              name="default_group_id"
              label="默认用户组"
              items={Object.fromEntries(groups.map((g) => [g.id, g.name]))}
              initial={s.default_group_id}
            />
            <Choice
              name="default_policy_id"
              label="默认存储策略"
              items={Object.fromEntries(
                policies.filter((p) => p.enabled).map((p) => [p.id, p.label]),
              )}
              initial={s.default_policy_id}
            />
            <Check name="registration_enabled" label="开放注册" initial={s.registration_enabled} />
            <h2 className="wide mp-hairline-t">上传与清理</h2>
            <Size name="max_upload_bytes" label="单文件上传上限" initial={s.max_upload_bytes} />
            <Size name="default_chunk_bytes" label="分片大小" initial={s.default_chunk_bytes} />
            <Input
              name="trash_retention_days"
              label="回收站保留天数"
              type="number"
              min={0}
              max={36500}
              required
              defaultValue={s.trash_retention_days}
            />
            <h2 className="wide mp-hairline-t">功能开关</h2>
            <Check name="public_share_enabled" label="公开分享" initial={s.public_share_enabled} />
            <Check name="drive_enabled" label="多云盘连接" initial={s.drive_enabled} />
            <Check name="offline_enabled" label="离线下载" initial={s.offline_enabled} />
          </Editor>
        </div>
      )}
    </Resource>
  );
}
