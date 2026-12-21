import { useState } from 'react';
import { File, Folder, Pin } from 'lucide-react';
import Select from '../components/ui/Select';
import { useApp } from '../lib/store';
import ShareTargetPicker, { type Target } from './ShareTargetPicker';
import { isNonChineseLocale } from '../lib/appearance';

const actions = ['list', 'read', 'download', 'create', 'update', 'delete', 'share'] as const;
type Action = (typeof actions)[number];
export interface Rule {
  node_id: string;
  node_name: string;
  node_kind: Target['kind'];
  subject_type: 'user' | 'group' | 'anonymous';
  subject_id: string;
  subject_name: string;
  allow: Action[];
  deny: Action[];
  pinned: boolean;
}
export interface Access {
  derived: false;
  auth_version: number;
  public_read: boolean;
  price_cents: number;
  groups: { id: string; name: string }[];
  can_pin: boolean;
  rules: Rule[];
}

export function labels(en: boolean) {
  const subjects = en
    ? { user: 'User', group: 'Group', anonymous: 'Anonymous' }
    : { user: '用户', group: '用户组', anonymous: '匿名访客' };
  const names = en
    ? {
        list: 'List folder',
        read: 'Preview',
        download: 'Download',
        create: 'Upload',
        update: 'Edit',
        delete: 'Delete',
        share: 'Reshare',
      }
    : {
        list: '列举目录',
        read: '预览',
        download: '下载',
        create: '上传',
        update: '修改',
        delete: '删除',
        share: '再分享',
      };
  const modes = en
    ? { inherit: 'Inherit', allow: 'Allow', deny: 'Deny' }
    : { inherit: '继承', allow: '允许', deny: '拒绝' };
  const action = (key: Action, kind: Target['kind']) =>
    key === 'list' && kind === 'file' ? (en ? 'List file name' : '列出文件名') : names[key];
  return { subjects, modes, action };
}

export function sameTarget(a: Rule, b: Rule) {
  return (
    a.node_id === b.node_id &&
    a.subject_type === b.subject_type &&
    (a.subject_id === b.subject_id ||
      (a.subject_type === 'user' &&
        a.subject_id.includes('@') &&
        a.subject_id.toLowerCase() === b.subject_id.toLowerCase()))
  );
}

function knownUsers(rules: Rule[]) {
  const users = new Map<string, string>();
  for (const r of rules) {
    if (r.subject_type === 'user' && r.subject_name) users.set(r.subject_id, r.subject_name);
  }
  const seen = new Set<string>();
  const repeated = new Set<string>();
  for (const name of users.values()) {
    if (seen.has(name)) repeated.add(name);
    seen.add(name);
  }
  return Object.fromEntries(
    Array.from(users, ([id, name]) => [id, repeated.has(name) ? name + ' / ' + id : name]),
  );
}

export default function ShareRuleEditor({
  path,
  root,
  access,
  rules,
  rule,
  edit,
  save,
  cancel,
}: {
  path: string;
  root: Target;
  access: Access;
  rules: Rule[];
  rule?: Rule;
  edit: (rule: Rule) => void;
  save: (rule: Rule) => void;
  cancel: () => void;
}) {
  const en = isNonChineseLocale(useApp().state.locale);
  const { subjects, action, modes } = labels(en);
  const [draft, set] = useState<Rule>(
    rule ?? {
      node_id: root.id,
      node_name: root.display_name,
      node_kind: root.kind,
      subject_type: 'user',
      subject_id: '',
      subject_name: '',
      allow: [],
      deny: [],
      pinned: false,
    },
  );
  const [picking, pick] = useState(false);
  const [confirm, ask] = useState(false);
  const [users] = useState(() => knownUsers(access.rules));
  const anonymous = draft.subject_type === 'anonymous';
  const group = draft.subject_type === 'group';
  const subjectId = draft.subject_id.trim();
  const named = Object.hasOwn(users, subjectId);
  const patch = (value: Partial<Rule>) => set({ ...draft, ...value });
  const next = {
    ...draft,
    subject_id: subjectId,
    subject_name: group
      ? (access.groups.find((g) => g.id === subjectId)?.name ?? '')
      : named
        ? users[subjectId]
        : '',
    pinned: group && (access.can_pin ? draft.pinned : !!rule?.pinned && sameTarget(draft, rule)),
  };
  const duplicate = rules.find((r) => r !== rule && sameTarget(r, next));
  const pinNeedsAllow = next.pinned && !draft.allow.length;
  const risky = draft.allow.filter((key) => key === 'update' || key === 'delete');
  const subjectLabel = en ? 'Recipient' : '授权对象';
  const accountLabel = en ? 'Email or user ID' : '邮箱或用户 ID';
  const cancelLabel = en ? 'Cancel' : '取消';

  if (picking)
    return (
      <ShareTargetPicker
        path={path + '/targets'}
        root={root}
        cancel={() => pick(false)}
        choose={(n) => {
          patch({
            node_id: n.id,
            node_name: n.display_name,
            node_kind: n.kind,
            ...(n.id !== draft.node_id && n.kind === 'file'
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

  if (confirm) {
    const operations = risky.map((key) => action(key, draft.node_kind)).join(en ? ' and ' : '、');
    return (
      <section
        className="mp-stack"
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.preventDefault();
            ask(false);
          }
        }}
      >
        <div className="mp-status-warn rounded-xl p-3" role="alert">
          {en
            ? 'Allow signed-out visitors to ' +
              operations.toLowerCase() +
              ' “' +
              draft.node_name +
              '”' +
              (draft.node_kind === 'folder' ? ' and its contents?' : '?')
            : '允许匿名访客' +
              operations +
              '「' +
              draft.node_name +
              '」' +
              (draft.node_kind === 'folder' ? '及其内容？' : '？')}
        </div>
        <div className="mp-end">
          <button type="button" className="mp-text" autoFocus onClick={() => ask(false)}>
            {en ? 'Back to editing' : '返回编辑'}
          </button>
          <button
            type="button"
            className="mp-danger"
            id="share-rule-confirm"
            onClick={() => save(next)}
          >
            {en ? 'Confirm access' : '确认授权'}
          </button>
        </div>
      </section>
    );
  }

  return (
    <form
      className="mp-stack"
      id="share-rule-editor"
      onKeyDown={(e) => {
        if (e.key === 'Escape' && !e.nativeEvent.isComposing) {
          e.preventDefault();
          cancel();
        }
      }}
      onSubmit={(e) => {
        e.preventDefault();
        if (anonymous && risky.length) ask(true);
        else save(next);
      }}
    >
      <div className="mp-access-item">
        {draft.node_kind === 'folder' ? <Folder size={18} /> : <File size={18} />}
        <strong title={draft.node_name}>{draft.node_name}</strong>
        {root.kind === 'folder' && (
          <button
            id="share-target-open"
            className="mp-text"
            type="button"
            onClick={() => pick(true)}
          >
            {en ? 'Choose item' : '选择文件或目录'}
          </button>
        )}
      </div>
      <div className="mp-access-fields">
        <div className="mp-field">
          {subjectLabel}
          <Select
            id="share-rule-subject"
            label={subjectLabel}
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
        {group && (
          <div className="mp-field">
            {subjects.group}
            {access.groups.length ? (
              <Select
                id="share-rule-group"
                label={subjects.group}
                value={draft.subject_id}
                options={Object.fromEntries(access.groups.map((g) => [g.id, g.name]))}
                onChange={(v) => patch({ subject_id: v })}
              />
            ) : (
              <span>{en ? 'No groups available' : '暂无用户组'}</span>
            )}
          </div>
        )}
        {draft.subject_type === 'user' && (
          <div className="grid min-w-0 gap-2">
            {!!Object.keys(users).length && (
              <div className="mp-field">
                {subjects.user}
                <Select
                  id="share-rule-user"
                  label={subjects.user}
                  value={draft.subject_name ? subjectId : ''}
                  options={{ '': en ? 'Other user' : '其他用户', ...users }}
                  onChange={(v) => patch({ subject_id: v, subject_name: users[v] ?? '' })}
                />
              </div>
            )}
            {!draft.subject_name && (
              <label className="mp-field">
                {accountLabel}
                <input
                  id="share-rule-account"
                  required
                  value={draft.subject_id}
                  autoComplete="off"
                  onChange={(e) => patch({ subject_id: e.target.value })}
                />
              </label>
            )}
          </div>
        )}
      </div>
      {group && access.can_pin && (
        <label className="mp-row cursor-pointer">
          <input
            id="share-rule-pinned"
            type="checkbox"
            className="md-checkbox"
            checked={draft.pinned}
            onChange={(e) => patch({ pinned: e.target.checked })}
          />
          {en ? 'Pin as a group default' : '设为组内默认分享'}
        </label>
      )}
      {!access.can_pin && rule?.pinned && (
        <span className="mp-sub flex items-center gap-1">
          <Pin size={14} />
          {next.pinned
            ? en
              ? 'Group default'
              : '组内默认分享'
            : en
              ? 'Changing the group or item removes the pin.'
              : '更换用户组或项目将取消默认分享'}
        </span>
      )}
      <div className="grid gap-1">
        {actions
          .filter(
            (key) =>
              (!anonymous || key !== 'share') &&
              (root.kind === 'folder' || key !== 'list') &&
              (draft.node_kind === 'folder' || key !== 'create'),
          )
          .map((key) => {
            const name = action(key, draft.node_kind);
            const current = draft.allow.includes(key)
              ? 'allow'
              : draft.deny.includes(key)
                ? 'deny'
                : 'inherit';
            return (
              <div key={key} className="mp-access-action">
                <span>{name}</span>
                <div role="group" aria-label={name} data-share-action={key}>
                  {(['inherit', 'allow', 'deny'] as const).map((mode) => (
                    <button
                      key={mode}
                      type="button"
                      data-mode={mode}
                      className={
                        current !== mode
                          ? 'md-text-variant'
                          : mode === 'inherit'
                            ? 'md-sheet md-text'
                            : mode === 'allow'
                              ? 'mp-status-success'
                              : 'mp-status-error'
                      }
                      aria-label={name + (en ? ': ' : '：') + modes[mode]}
                      aria-pressed={current === mode}
                      onClick={() => {
                        if (current === mode) return;
                        const allow = draft.allow.filter((k) => k !== key);
                        const deny = draft.deny.filter((k) => k !== key);
                        if (mode === 'allow') allow.push(key);
                        if (mode === 'deny') deny.push(key);
                        patch({ allow, deny });
                      }}
                    >
                      {modes[mode]}
                    </button>
                  ))}
                </div>
              </div>
            );
          })}
      </div>
      {duplicate ? (
        <div role="alert" className="mp-status-warn rounded-xl p-3">
          {en ? 'This recipient already has a rule for this item.' : '该对象在此项目上已有授权。'}
          <button
            type="button"
            className="ml-1 font-semibold underline"
            id="share-rule-existing"
            onClick={() => edit(duplicate)}
          >
            {en ? 'Edit existing rule' : '编辑已有授权'}
          </button>
        </div>
      ) : (
        pinNeedsAllow && (
          <div role="alert" className="mp-sub">
            {en
              ? 'Allow at least one action for a group default.'
              : '组内默认分享需至少允许一项操作'}
          </div>
        )
      )}
      <div className="mp-end">
        <button type="button" className="mp-text" onClick={cancel}>
          {cancelLabel}
        </button>
        <button
          id="share-rule-apply"
          className="mp-button"
          disabled={
            !!duplicate ||
            pinNeedsAllow ||
            (!anonymous && !subjectId) ||
            (!draft.allow.length && !draft.deny.length)
          }
        >
          {en ? 'Done' : '完成'}
        </button>
      </div>
    </form>
  );
}
