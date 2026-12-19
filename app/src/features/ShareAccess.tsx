import { useCallback, useState } from 'react';
import { ArrowLeft, ChevronRight, File, Folder, Plus, Trash2 } from 'lucide-react';
import { CopyButton, Notice, Readout } from '../components/ui/Common';
import Select from '../components/ui/Select';
import { requestData, requestRaw } from '../lib/api';
import { useAction, useResource } from '../lib/resources';

const names = {
  list: '列举目录',
  read: '预览',
  download: '下载',
  create: '上传',
  update: '修改',
  delete: '删除',
  share: '再分享',
};
type Action = keyof typeof names;
const subjects = { user: '用户', group: '用户组', anonymous: '匿名访客' };
interface Target {
  id: string;
  display_name: string;
  kind: 'file' | 'folder';
}
interface Rule {
  node_id: string;
  node_name: string;
  node_kind: Target['kind'];
  subject_type: keyof typeof subjects;
  subject_id: string;
  subject_name: string;
  allow: Action[];
  deny: Action[];
  pinned: boolean;
}
interface Access {
  derived: boolean;
  auth_version: number;
  public_read: boolean;
  price_cents: number;
  groups: { id: string; name: string }[];
  can_pin: boolean;
  rules: Rule[];
}
interface Props {
  id: string;
  root: Target;
  url?: string;
  done: () => void;
}

const base = (id: string) => '/api/v1/shares/' + encodeURIComponent(id);

function TargetPicker({
  id,
  root,
  choose,
}: {
  id: string;
  root: Target;
  choose: (node: Target) => void;
}) {
  const [trail, setTrail] = useState<Target[]>([root]);
  const folder = trail[trail.length - 1];
  const load = useCallback(
    () => requestData<Target[]>(base(id) + '/targets?parent_id=' + encodeURIComponent(folder.id)),
    [id, folder.id],
  );
  const source = useResource(load);
  return (
    <div className="mp-stack">
      <div className="mp-split">
        <button
          type="button"
          className="mp-text min-w-0"
          onClick={() => setTrail(trail.slice(0, -1))}
          disabled={trail.length === 1}
        >
          <ArrowLeft size={16} />
          <span className="truncate">{folder.display_name}</span>
        </button>
        <button type="button" className="mp-tonal" onClick={() => choose(folder)}>
          选择此目录
        </button>
      </div>
      <Readout source={source}>
        {(items) => (
          <div className="max-h-60 overflow-auto">
            {items.length === 0 && <div className="mp-empty">空目录</div>}
            {items.map((n) => (
              <button
                key={n.id}
                type="button"
                className="mp-text w-full"
                onClick={() => (n.kind === 'folder' ? setTrail([...trail, n]) : choose(n))}
              >
                {n.kind === 'folder' ? <Folder size={16} /> : <File size={16} />}
                <span className="flex-1 truncate text-left">{n.display_name}</span>
                {n.kind === 'folder' && <ChevronRight size={16} />}
              </button>
            ))}
          </div>
        )}
      </Readout>
    </div>
  );
}

function RuleEditor({
  id,
  root,
  access,
  rule,
  save,
  cancel,
}: {
  id: string;
  root: Target;
  access: Access;
  rule: Rule;
  save: (v: Rule) => void;
  cancel: () => void;
}) {
  const [draft, set] = useState(rule);
  const [picking, pick] = useState(false);
  const [confirm, ask] = useState(false);
  const anonymous = draft.subject_type === 'anonymous';
  const group = draft.subject_type === 'group';
  const risky = anonymous && draft.allow.some((k) => k === 'delete' || k === 'update');
  const patch = (value: Partial<Rule>) => {
    set({ ...draft, ...value });
    ask(false);
  };
  if (picking)
    return (
      <TargetPicker
        id={id}
        root={root}
        choose={(n) => {
          patch({
            node_id: n.id,
            node_name: n.display_name,
            node_kind: n.kind,
            pinned: draft.pinned && access.can_pin,
            ...(n.kind === 'file'
              ? {
                  allow: draft.allow.filter((k) => k !== 'create'),
                  deny: draft.deny.filter((k) => k !== 'create'),
                }
              : {}),
          });
          pick(false);
        }}
      />
    );
  return (
    <form
      className="mp-stack"
      onSubmit={(e) => {
        e.preventDefault();
        if (risky && !confirm) {
          ask(true);
          return;
        }
        save({ ...draft, subject_id: draft.subject_id.trim() });
      }}
    >
      <div className="mp-split">
        <strong className="min-w-0 flex-1 truncate">{draft.node_name}</strong>
        {root.kind === 'folder' && (
          <button className="mp-text" type="button" onClick={() => pick(true)}>
            选择文件或目录
          </button>
        )}
      </div>
      <div className="grid gap-3 sm:grid-cols-[124px_minmax(0,1fr)]">
        <div className="mp-field">
          授权对象
          <Select
            label="授权对象"
            options={subjects}
            value={draft.subject_type}
            onChange={(v) =>
              patch({
                subject_type: v as Rule['subject_type'],
                subject_id: v === 'group' ? access.groups[0]?.id || '' : '',
                subject_name: '',
                pinned: false,
                allow: [],
                deny: [],
              })
            }
          />
        </div>
        {!anonymous &&
          (group ? (
            <div className="mp-field">
              用户组
              <Select
                label="用户组"
                value={draft.subject_id}
                options={Object.fromEntries(access.groups.map((g) => [g.id, g.name]))}
                onChange={(v) =>
                  patch({ subject_id: v, subject_name: '', pinned: draft.pinned && access.can_pin })
                }
              />
            </div>
          ) : (
            <label className="mp-field">
              邮箱或用户 ID
              <input
                required
                value={draft.subject_id}
                onChange={(e) => patch({ subject_id: e.target.value, subject_name: '' })}
              />
            </label>
          ))}
      </div>
      {group && access.can_pin && (
        <label className="mp-row">
          <input
            type="checkbox"
            checked={draft.pinned}
            onChange={(e) => patch({ pinned: e.target.checked })}
          />
          设为组内默认分享
        </label>
      )}
      <div className="grid gap-1">
        {(Object.keys(names) as Action[])
          .filter(
            (key) =>
              (!anonymous || key !== 'share') &&
              (root.kind === 'folder' || key !== 'list') &&
              (draft.node_kind === 'folder' || key !== 'create'),
          )
          .map((key) => (
            <div key={key} className="flex items-center justify-between gap-2">
              <span>
                {key === 'list' && draft.node_kind === 'file' ? '列出文件名' : names[key]}
              </span>
              <div
                role="group"
                aria-label={names[key]}
                className="flex rounded-[10px] p-0.5 md-container"
              >
                {(['inherit', 'allow', 'deny'] as const).map((mode, i) => {
                  const active =
                    mode === 'inherit'
                      ? !draft.allow.includes(key) && !draft.deny.includes(key)
                      : draft[mode].includes(key);
                  const label = ['继承', '允许', '拒绝'][i];
                  return (
                    <button
                      key={mode}
                      type="button"
                      className={
                        `min-h-9 rounded-[8px] px-3 text-[12px] font-medium ` +
                        (active
                          ? ['md-sheet md-text', 'mp-status-success', 'mp-status-error'][i]
                          : 'md-text-variant')
                      }
                      aria-label={names[key] + '：' + label}
                      aria-pressed={active}
                      onClick={() => {
                        const allow = draft.allow.filter((k) => k !== key),
                          deny = draft.deny.filter((k) => k !== key);
                        if (mode === 'allow') allow.push(key);
                        if (mode === 'deny') deny.push(key);
                        patch({ allow, deny });
                      }}
                    >
                      {label}
                    </button>
                  );
                })}
              </div>
            </div>
          ))}
      </div>
      {confirm && (
        <div className="mp-status-warn rounded-xl p-3 text-[12px]" role="alert">
          匿名访客将能
          {draft.allow
            .filter((k) => k === 'delete' || k === 'update')
            .map((k) => names[k])
            .join('、')}
          「{draft.node_name}」。确认授权？
        </div>
      )}
      <div className="mp-end">
        <button type="button" className="mp-text" onClick={cancel}>
          取消
        </button>
        <button
          className={confirm ? 'mp-danger' : 'mp-button'}
          disabled={
            (!anonymous && !draft.subject_id.trim()) || (!draft.allow.length && !draft.deny.length)
          }
        >
          {confirm ? '确认授权' : '完成'}
        </button>
      </div>
    </form>
  );
}

function AccessForm({ id, root, done, access, url }: { access: Access } & Props) {
  const a = useAction();
  const [rules, setRules] = useState(access.rules);
  const [editing, edit] = useState<number | null>(null);
  const [publicRead, setPublic] = useState(access.public_read);
  const [price, setPrice] = useState(String(access.price_cents / 100));
  if (access.derived) return <p>再分享链接沿用原分享的只读授权。</p>;
  if (editing !== null)
    return (
      <RuleEditor
        id={id}
        root={root}
        access={access}
        rule={
          rules[editing] ?? {
            node_id: root.id,
            node_name: root.display_name,
            node_kind: root.kind,
            subject_type: 'user',
            subject_id: '',
            subject_name: '',
            allow: [],
            deny: [],
            pinned: false,
          }
        }
        cancel={() => edit(null)}
        save={(rule) => {
          const copy = rules.slice();
          copy[editing] = rule;
          setRules(copy);
          edit(null);
        }}
      />
    );
  return (
    <form
      className="mp-stack"
      onSubmit={(e) => {
        e.preventDefault();
        void a.run(
          () =>
            requestRaw<void>(base(id) + '/access', {
              method: 'PUT',
              body: {
                auth_version: access.auth_version,
                public_read: publicRead,
                price_cents: Math.round(Number(price) * 100),
                rules: rules.map(({ node_id, subject_id, subject_type, allow, deny, pinned }) => ({
                  node_id,
                  subject_id,
                  subject_type,
                  allow,
                  deny,
                  pinned,
                })),
              },
            }),
          '分享设置已保存',
          done,
        );
      }}
    >
      <strong className="truncate">{root.display_name}</strong>
      <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_128px]">
        <div className="mp-field">
          基础权限
          <Select
            label="基础权限"
            value={publicRead ? 'all' : 'restricted'}
            options={{ all: '持链接者可读', restricted: '仅按下方授权' }}
            onChange={(v) => setPublic(v === 'all')}
          />
        </div>
        <label className="mp-field">
          价格（元）
          <input
            type="number"
            min="0"
            max="1000000"
            step="0.01"
            required
            value={price}
            onChange={(e) => setPrice(e.target.value)}
          />
        </label>
      </div>
      <div className="mp-split">
        <h3>协作权限</h3>
        <button className="mp-tonal" type="button" onClick={() => edit(rules.length)}>
          <Plus size={16} />
          添加授权
        </button>
      </div>
      {rules.map((rule, i) => {
        const subject =
          rule.subject_name ||
          (rule.subject_type === 'group'
            ? access.groups.find((g) => g.id === rule.subject_id)?.name
            : rule.subject_id) ||
          subjects[rule.subject_type];
        return (
          <div key={i} className="mp-line flex items-center gap-2">
            <button className="min-w-0 flex-1 text-left" type="button" onClick={() => edit(i)}>
              <span className="block truncate font-semibold">
                {subject}
                {rule.pinned ? '（默认）' : ''}
              </span>
              <span className="block truncate text-[12px] md-text-variant">{rule.node_name}</span>
              <small>
                {[
                  rule.allow.length ? '允许' + rule.allow.map((k) => names[k]).join('、') : '',
                  rule.deny.length ? '拒绝' + rule.deny.map((k) => names[k]).join('、') : '',
                ]
                  .filter(Boolean)
                  .join(' / ')}
              </small>
            </button>
            {url && rule.node_id !== root.id && rule.allow.length > 0 && (
              <CopyButton
                text={url + '?node_id=' + encodeURIComponent(rule.node_id)}
                label="子链接"
              />
            )}
            <button className="mp-text" type="button" onClick={() => edit(i)}>
              编辑
            </button>
            <button
              className="mp-text"
              type="button"
              aria-label={'移除授权：' + subject}
              onClick={() => setRules(rules.filter((_, j) => j !== i))}
            >
              <Trash2 size={16} />
            </button>
          </div>
        );
      })}
      {!publicRead && rules.every((r) => r.allow.length === 0) && (
        <span className="mp-sub">当前没有可访问的用户或访客</span>
      )}
      <Notice error={a.error} />
      <div className="mp-end">
        <button className="mp-button" disabled={a.busy}>
          {a.busy ? '保存中…' : '保存设置'}
        </button>
      </div>
    </form>
  );
}

export default function ShareAccess(props: Props) {
  const load = useCallback(() => requestData<Access>(base(props.id) + '/access'), [props.id]);
  const source = useResource(load);
  return <Readout source={source}>{(access) => <AccessForm {...props} access={access} />}</Readout>;
}
