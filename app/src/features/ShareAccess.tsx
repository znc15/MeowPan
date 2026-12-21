import { useCallback, useState, type FormEvent } from 'react';
import { Pin, Plus, Trash2 } from 'lucide-react';
import CollectionSearch from '../components/ui/CollectionSearch';
import { CopyButton, Notice, Readout } from '../components/ui/Common';
import Pagination, { usePagination } from '../components/ui/Pagination';
import Select from '../components/ui/Select';
import { ApiError, requestData, requestRaw } from '../lib/api';
import { formatError } from '../lib/i18n/errors';
import { useResource } from '../lib/resources';
import { useApp } from '../lib/store';
import ShareRuleEditor, { labels, sameTarget, type Access, type Rule } from './ShareRuleEditor';
import type { Target } from './ShareTargetPicker';
import './ShareAccess.css';
import { isNonChineseLocale } from '../lib/appearance';

interface Props {
  id: string;
  root: Target;
  url?: string;
  done: () => void;
}

const ruleLimit = 500;
const ruleKey = (r: Rule) => JSON.stringify([r.node_id, r.subject_type, r.subject_id]);

function unchanged(a: Rule, b: Rule) {
  return (
    a === b ||
    (sameTarget(a, b) &&
      a.pinned === b.pinned &&
      a.allow.length === b.allow.length &&
      a.allow.every((key) => b.allow.includes(key)) &&
      a.deny.length === b.deny.length &&
      a.deny.every((key) => b.deny.includes(key)))
  );
}

function AccessForm({
  path,
  root,
  done,
  access,
  url,
}: Omit<Props, 'id'> & { path: string; access: Access }) {
  const {
    state: { locale },
    toast,
  } = useApp();
  const en = isNonChineseLocale(locale);
  const { subjects, modes, action } = labels(en);
  const [rules, setRules] = useState(access.rules);
  const [editing, edit] = useState<Rule | 'new' | null>(null);
  const [publicRead, setPublic] = useState(access.public_read);
  const [price, setPrice] = useState(String(access.price_cents / 100));
  const [search, setSearch] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const cents = Math.round(Number(price) * 100);
  const dirty =
    publicRead !== access.public_read ||
    cents !== access.price_cents ||
    rules.length !== access.rules.length ||
    rules.some((r, i) => !unchanged(r, access.rules[i]));
  const subject = (r: Rule) =>
    r.subject_name ||
    (r.subject_type === 'group' && access.groups.find((g) => g.id === r.subject_id)?.name) ||
    r.subject_id ||
    subjects[r.subject_type];
  const term = search.trim().toLowerCase();
  const matches = term
    ? rules.filter((r) =>
        [subject(r), subjects[r.subject_type], r.subject_id, r.node_name, r.node_id].some((part) =>
          part.toLowerCase().includes(term),
        ),
      )
    : rules;
  const list = usePagination(matches, 10, term);

  if (editing)
    return (
      <ShareRuleEditor
        key={editing === 'new' ? 'new' : ruleKey(editing)}
        path={path}
        root={root}
        access={access}
        rules={rules}
        rule={editing === 'new' ? undefined : editing}
        edit={edit}
        cancel={() => edit(null)}
        save={(rule) => {
          if (editing === 'new') {
            setRules([rule, ...rules]);
            setSearch('');
            list.setPage(1);
          } else if (!unchanged(editing, rule)) {
            setRules(rules.map((r) => (r === editing ? rule : r)));
          }
          setError(undefined);
          edit(null);
        }}
      />
    );

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || !dirty) return;
    const form = event.currentTarget;
    setBusy(true);
    setError(undefined);
    try {
      await requestRaw<void>(path + '/access', {
        method: 'PUT',
        body: {
          auth_version: access.auth_version,
          public_read: publicRead,
          price_cents: cents,
          rules: rules.map(({ node_id, subject_id, subject_type, allow, deny, pinned }) => ({
            node_id,
            subject_id,
            subject_type,
            allow,
            deny,
            pinned,
          })),
        },
      });
      toast(en ? 'Share settings saved' : '分享设置已保存', 'success');
      if (form.isConnected) done();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };
  const errorText = () => {
    if (error instanceof ApiError) {
      if (error.message === '同一项目的授权对象重复')
        return en
          ? 'An email and a user ID may refer to the same account. Keep one rule per person for each item.'
          : '同一项目的授权对象重复。请检查邮箱和用户 ID 是否对应同一人，保留一条授权。';
      if (error.message === '用户或用户组不存在')
        return en
          ? 'User or group not found. Check the email, ID or group.'
          : '找不到用户或用户组，请检查邮箱、用户 ID 或用户组';
    }
    return error ? formatError(locale, error) : undefined;
  };
  const baseLabel = en ? 'Base access' : '基础权限';
  const full = rules.length >= ruleLimit;
  return (
    <form
      id="share-access-form"
      inert={busy}
      className="mp-stack"
      onSubmit={save}
      onKeyDown={(e) => {
        if (
          e.key === 'Enter' &&
          (e.target as HTMLElement).matches('[role="searchbox"]') &&
          !e.nativeEvent.isComposing
        )
          e.preventDefault();
      }}
    >
      <strong className="truncate" title={root.display_name}>
        {root.display_name}
      </strong>
      <div className="mp-access-fields mp-access-pricing">
        <div className="mp-field">
          {baseLabel}
          <Select
            id="share-access-base"
            label={baseLabel}
            value={publicRead ? 'all' : 'restricted'}
            options={
              en
                ? { all: 'Anyone with the link', restricted: 'Restricted' }
                : { all: '持链接者可读', restricted: '仅按下方授权' }
            }
            onChange={(v) => setPublic(v === 'all')}
          />
        </div>
        <label className="mp-field">
          {en ? 'Price (CNY)' : '价格（元）'}
          <input
            id="share-access-price"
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
        <h3>
          {en ? 'Access rules' : '协作权限'}{' '}
          <span className="mp-sub tabular-nums">
            {term ? matches.length + ' / ' : ''}
            {rules.length}
          </span>
        </h3>
        <button
          className="mp-tonal"
          type="button"
          id="share-rule-add"
          disabled={full}
          onClick={() => edit('new')}
        >
          <Plus size={16} />
          {en ? 'Add rule' : '添加授权'}
        </button>
      </div>
      {full && (
        <span className="mp-sub">{en ? 'Limit of 500 rules reached' : '已达 500 条授权上限'}</span>
      )}
      {(rules.length > 0 || search) && (
        <CollectionSearch
          label={en ? 'Search by recipient or item' : '搜索授权对象或项目'}
          value={search}
          onChange={setSearch}
        />
      )}
      {term && !matches.length && (
        <div className="mp-empty">{en ? 'No matching rules' : '未找到匹配的授权'}</div>
      )}
      {!!matches.length && (
        <div className="mp-access-rules mp-scroll" key={list.page + ':' + term}>
          {list.items.map((rule) => {
            const name = subject(rule);
            const summary = (['allow', 'deny'] as const)
              .filter((mode) => rule[mode].length)
              .map(
                (mode) =>
                  modes[mode] +
                  (en ? ': ' : '：') +
                  rule[mode].map((key) => action(key, rule.node_kind)).join(en ? ', ' : '、'),
              )
              .join(' / ');
            const remove = (en ? 'Remove rule: ' : '移除授权：') + name + ' / ' + rule.node_name;
            return (
              <div
                key={ruleKey(rule)}
                className="mp-access-rule"
                data-share-rule={rule.node_id}
                data-subject-type={rule.subject_type}
                data-subject-id={rule.subject_id}
              >
                <button className="min-w-0 text-left" type="button" onClick={() => edit(rule)}>
                  <span className="flex items-center gap-2">
                    <strong className="truncate" title={name}>
                      {name}
                    </strong>
                    {rule.pinned && (
                      <span className="mp-sub inline-flex shrink-0 items-center gap-1">
                        <Pin size={12} />
                        {en ? 'Pinned' : '默认分享'}
                      </span>
                    )}
                  </span>
                  <span
                    className="block truncate text-[12px] md-text-variant"
                    title={rule.node_name}
                  >
                    {rule.node_name}
                  </span>
                  <small>{summary}</small>
                </button>
                <div className="mp-access-tools">
                  {url && rule.node_id !== root.id && rule.allow.length > 0 && (
                    <CopyButton
                      text={url + '?node_id=' + encodeURIComponent(rule.node_id)}
                      label={en ? 'Copy link' : '复制子链接'}
                    />
                  )}
                  <button
                    className="mp-text"
                    type="button"
                    data-rule-edit
                    onClick={() => edit(rule)}
                  >
                    {en ? 'Edit' : '编辑'}
                  </button>
                  <button
                    className="mp-text"
                    type="button"
                    data-rule-remove
                    aria-label={remove}
                    title={remove}
                    onClick={() => {
                      setRules(rules.filter((r) => r !== rule));
                      setError(undefined);
                    }}
                  >
                    <Trash2 size={16} />
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}
      <Pagination page={list.page} pages={list.pages} onChange={list.setPage} />
      {!publicRead && rules.every((r) => r.allow.length === 0) && (
        <span className="mp-sub">
          {en ? 'No one currently has access.' : '当前没有可访问的用户或访客'}
        </span>
      )}
      <Notice error={errorText()} />
      <div className="mp-end">
        {dirty && (
          <span className="mp-sub min-w-0 flex-1">
            {en ? 'Saving revokes existing reshare links.' : '保存后，已有再分享链接将失效'}
          </span>
        )}
        <button className="mp-button" id="share-access-save" disabled={busy || !dirty}>
          {busy ? (en ? 'Saving…' : '保存中…') : en ? 'Save settings' : '保存设置'}
        </button>
      </div>
    </form>
  );
}

export default function ShareAccess({ id, ...props }: Props) {
  const { locale } = useApp().state;
  const path = '/api/v1/shares/' + encodeURIComponent(id);
  const load = useCallback(async () => {
    try {
      return { data: await requestData<Access | { derived: true }>(path + '/access') };
    } catch (error) {
      return { error };
    }
  }, [path]);
  const { data: result, reload } = useResource(load);
  return (
    <div
      className="mp-access"
      data-share-access={id}
      onKeyDownCapture={(e) => {
        if (
          e.key === 'Escape' &&
          e.target instanceof HTMLInputElement &&
          e.target.role === 'searchbox' &&
          e.target.value &&
          !e.nativeEvent.isComposing
        )
          e.preventDefault();
      }}
    >
      <Readout
        source={{
          data: result?.data,
          error: result?.error ? formatError(locale, result.error) : undefined,
          reload,
        }}
      >
        {(access) =>
          access.derived ? (
            <p>
              {isNonChineseLocale(locale)
                ? 'Reshared links inherit read-only access from the original share.'
                : '再分享链接沿用原分享的只读授权。'}
            </p>
          ) : (
            <AccessForm key={id} {...props} path={path} access={access} />
          )
        }
      </Readout>
    </div>
  );
}
