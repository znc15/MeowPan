import { memo, useMemo, useState, type ComponentType } from 'react';
import { Activity, FolderSync, Plus, RefreshCw, Search } from 'lucide-react';
import type { AdminPolicy, ProbeResultDTO, StorageDriverDTO } from '../../lib/api';
import type { Locale } from '../../lib/i18n';
import { driverName, formatError, probeMessage } from '../../lib/i18n/errors';
import { useApp } from '../../lib/store';
import Pagination, { usePagination } from '../../components/ui/Pagination';
import Select from '../../components/ui/Select';
import { admin, bytes, when } from './data';
import { englishDriverName, policyError, policyLabel, policyName } from './storageLabels';
import { formatPolicyUploadSummary } from './storageOptions';
import { Badge, Empty, ErrorBar, Modal } from './ui';
import { usePolicyChecks } from './usePolicyChecks';
import './storageList.css';

function capacity(p: AdminPolicy) {
  const total = BigInt(p.quota_total_bytes);
  const occupied = BigInt(p.quota_used_bytes) + BigInt(p.quota_reserved_bytes);
  if (occupied > total) return 'over';
  if (total === 0n) return 'zero';
  return occupied === total ? 'full' : 'free';
}

const Usage = memo(function Usage({
  policy: p,
  status,
  locale,
}: {
  policy: AdminPolicy;
  status: ReturnType<typeof capacity>;
  locale: Locale;
}) {
  const en = locale === 'en-US';
  const total = Number(p.quota_total_bytes);
  const used = Number(p.quota_used_bytes);
  const reserved = Number(p.quota_reserved_bytes);
  const scale = Math.max(total, used + reserved, 1);
  const label = {
    over: en ? 'Over quota' : '已超额',
    zero: en ? 'Zero quota' : '零容量',
    full: en ? 'Full' : '已满',
    free: '',
  }[status];
  return (
    <div className="storage-usage" data-capacity={status}>
      <div className="storage-line">
        <span title={p.quota_used_bytes + ' / ' + p.quota_total_bytes + ' B'}>
          {en ? 'Used' : '已用'} <strong>{bytes(p.quota_used_bytes, locale)}</strong> /{' '}
          {bytes(p.quota_total_bytes, locale)}
        </span>
        {label && <strong className="storage-limit">{label}</strong>}
      </div>
      <div className="storage-bar" aria-hidden="true">
        <span style={{ width: (used / scale) * 100 + '%' }} />
        <span style={{ width: (reserved / scale) * 100 + '%' }} />
      </div>
      <div className="storage-line">
        <span title={p.quota_reserved_bytes + ' B'}>
          {en ? 'Reserved' : '上传预留'} <strong>{bytes(p.quota_reserved_bytes, locale)}</strong>
        </span>
        <span title={p.quota_available_bytes + ' B'}>
          {en ? 'Available' : '当前可用'} <strong>{bytes(p.quota_available_bytes, locale)}</strong>
        </span>
      </div>
    </div>
  );
});

const LatestCheck = memo(function LatestCheck({
  result,
  error,
  locale,
}: {
  result?: ProbeResultDTO;
  error?: unknown;
  locale: Locale;
}) {
  const en = locale === 'en-US';
  return (
    <div className="storage-check">
      {!!error && (
        <>
          <strong className="storage-failed">{en ? 'Check request failed' : '检测请求失败'}</strong>
          <small>{formatError(locale, error)}</small>
        </>
      )}
      {result ? (
        <>
          <div className="storage-result">
            {!!error && <small>{en ? 'Last result' : '上次结果'}</small>}
            <strong className={result.healthy ? 'storage-healthy' : 'storage-failed'}>
              {result.healthy ? (en ? 'Healthy' : '连接正常') : en ? 'Unhealthy' : '连接失败'}
            </strong>
            {result.latency_ms != null && <span>{result.latency_ms} ms</span>}
          </div>
          <small>
            <time dateTime={result.checked_at}>{when(result.checked_at, locale)}</time>
          </small>
          {!error && !result.healthy && result.message && (
            <small>{probeMessage(locale, result.message)}</small>
          )}
        </>
      ) : (
        !error && <small>{en ? 'Not checked' : '未检测'}</small>
      )}
    </div>
  );
});

interface Props {
  items: AdminPolicy[];
  drivers: StorageDriverDTO[];
  visible: boolean;
  edit: (policy: AdminPolicy | null) => void;
  migrate: (policies: AdminPolicy[]) => void;
  done: () => void;
  DriverMark: ComponentType<{ driver: string }>;
}

type Change = 'enable' | 'disable' | 'default' | 'delete';

export default function StorageList({
  items,
  drivers,
  visible,
  edit,
  migrate,
  done,
  DriverMark,
}: Props) {
  const {
    state: { locale },
    toast,
  } = useApp();
  const en = locale === 'en-US';
  const { policies, run, progress, checked, errors, refreshError } = usePolicyChecks(items);
  const [saving, setSaving] = useState(false);
  const [failure, setError] = useState<unknown>();
  const error = failure ? policyError(locale, failure) : '';
  const [confirm, setConfirm] = useState<{
    kind: Exclude<Change, 'enable'>;
    policy: AdminPolicy;
  }>();
  const [query, setQuery] = useState('');
  const [health, setHealth] = useState('');
  const [enabled, setEnabled] = useState('');
  const [space, setSpace] = useState('');
  const needle = query.trim().toLowerCase();
  const rows = useMemo(() => {
    const driverMap = new Map(drivers.map((d) => [d.driver, d]));
    return policies.map((p) => {
      const driverMeta = driverMap.get(p.driver);
      const driver = englishDriverName(p.driver);
      const label = policyLabel(p.id, p.label, true);
      const name = policyName(p.id, p.name, true);
      const text = [
        p.label,
        p.name,
        p.id,
        p.driver,
        driverMeta?.name,
        driver,
        label,
        name,
        p.region,
        p.driver === 's3' ? 'Amazon S3 / OCI MinIO Oracle Cloud 甲骨文' : '',
      ]
        .join(' ')
        .toLowerCase();
      const state = errors.has(p.id)
        ? 'error'
        : !p.last_probe
          ? 'unknown'
          : p.last_probe.healthy
            ? 'healthy'
            : 'unhealthy';
      return {
        p,
        driver: en ? driver : driverMeta?.name || driverName(locale, p.driver),
        label: en ? label : p.label,
        name: en ? name : p.name,
        uploadSummary: formatPolicyUploadSummary(p, driverMeta, locale),
        text,
        state,
        space: capacity(p),
        failed: checked.has(p.id) && (state === 'error' || state === 'unhealthy'),
      } as const;
    });
  }, [policies, drivers, locale, en, errors, checked]);
  const { filtered, targets, retry, failed, attempted, passed } = useMemo(() => {
    const matching = rows.filter((row) => {
      if (needle && !row.text.includes(needle)) return false;
      if (enabled && row.p.enabled !== (enabled === 'enabled')) return false;
      if (space === 'uploading') return row.p.open_upload_count > 0;
      if (space === 'zero') return row.p.quota_total_bytes === '0';
      return !space || space === row.space;
    });
    const attempted = matching.filter(({ p }) => checked.has(p.id));
    const failed = attempted.filter((row) => row.failed);
    const filtered = matching.filter(
      (row) => !health || (health === 'recent' ? row.failed : row.state === health),
    );
    return {
      filtered,
      targets: filtered.filter(({ p }) => p.enabled).map(({ p }) => p),
      retry: failed.filter(({ p }) => p.enabled).map(({ p }) => p),
      failed: failed.length,
      attempted: attempted.length,
      passed: attempted.filter(({ state }) => state === 'healthy').length,
    };
  }, [rows, needle, enabled, space, health, checked]);
  const list = usePagination(filtered, 10, JSON.stringify([needle, health, enabled, space]));
  const busy = !!progress || saving;
  const isFiltered = needle || health || enabled || space;
  if (!visible) return null;

  const labels = {
    enable: en ? 'Enable' : '启用',
    disable: en ? 'Disable' : '禁用',
    default: en ? 'Set as default' : '设为默认',
    delete: en ? 'Delete' : '删除',
  };
  function closeConfirm() {
    setConfirm(undefined);
    setError('');
  }
  async function change(kind: Change, p: AdminPolicy) {
    setSaving(true);
    setError('');
    try {
      if (kind === 'delete') {
        await admin.deletePolicy(p.id);
        toast(en ? 'Storage policy deleted' : '已删除存储策略', 'success');
      } else if (kind === 'default') {
        await admin.updatePolicy(p.id, { is_default: true });
        toast(en ? 'Default storage updated' : '默认存储已更新', 'success');
      } else {
        await admin.updatePolicy(p.id, { enabled: kind === 'enable' });
        toast(en ? 'Storage status updated' : '已更新策略状态', 'success');
      }
      closeConfirm();
      done();
    } catch (e) {
      setError(e);
    } finally {
      setSaving(false);
    }
  }
  function request(kind: Change, policy: AdminPolicy) {
    setError('');
    if (kind === 'enable') void change(kind, policy);
    else setConfirm({ kind, policy });
  }
  const search = en ? 'Name, ID, driver or region' : '搜索名称、标识、驱动或地区';
  const reset = () => {
    setQuery('');
    setHealth('');
    setEnabled('');
    setSpace('');
  };
  const refresh = en ? 'Refresh' : '刷新';
  const confirmLabel = confirm && policyLabel(confirm.policy.id, confirm.policy.label, en);
  return (
    <>
      <div className="adm-actions storage-actions">
        <button className="adm-primary" disabled={busy} onClick={() => edit(null)}>
          <Plus size={17} />
          {en ? 'Add storage' : '添加存储'}
        </button>
        <button className="adm-secondary" disabled={busy} onClick={() => migrate(policies)}>
          <FolderSync size={17} />
          {en ? 'Migrate & import' : '迁移与导入'}
        </button>
      </div>
      <section className="adm-panel storage-list" lang={locale}>
        <div className="adm-tools storage-filters">
          <label className="adm-search">
            <Search size={16} aria-hidden="true" />
            <input
              type="search"
              id="storage-search"
              aria-label={search}
              value={query}
              placeholder={search}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          <Select
            id="storage-health"
            label={en ? 'Availability' : '可用性'}
            value={health}
            onChange={setHealth}
            options={{
              '': en ? 'Availability' : '全部连接',
              healthy: en ? 'Healthy' : '连接正常',
              unhealthy: en ? 'Unhealthy' : '连接失败',
              unknown: en ? 'Not checked' : '未检测',
              error: en ? 'Request failed' : '请求失败',
              ...(checked.size || health === 'recent'
                ? { recent: en ? 'Failed checks' : '本次失败' }
                : {}),
            }}
          />
          <Select
            id="storage-enabled"
            label={en ? 'Status' : '启停状态'}
            value={enabled}
            onChange={setEnabled}
            options={{
              '': en ? 'Status' : '全部状态',
              enabled: en ? 'Enabled' : '已启用',
              disabled: en ? 'Disabled' : '已停用',
            }}
          />
          <Select
            id="storage-capacity"
            label={en ? 'Capacity' : '容量状态'}
            value={space}
            onChange={setSpace}
            options={{
              '': en ? 'Capacity' : '全部容量',
              free: en ? 'Space left' : '有余量',
              full: en ? 'Full' : '已满',
              over: en ? 'Over quota' : '已超额',
              zero: en ? 'Zero quota' : '零容量',
              uploading: en ? 'Open uploads' : '未完成上传',
            }}
          />
          <button
            className="adm-icon"
            disabled={busy}
            aria-label={refresh}
            title={refresh}
            onClick={() => void run()}
          >
            <RefreshCw size={16} />
          </button>
        </div>
        <div className="storage-toolbar adm-row">
          <span>
            {en
              ? `${list.total} ${list.total === 1 ? 'policy' : 'policies'}`
              : `共 ${list.total} 项`}
          </span>
          {health === 'recent' ? (
            <button className="adm-link" onClick={() => setHealth('')}>
              {en ? 'All connections' : '全部连接'}
            </button>
          ) : (
            isFiltered && (
              <button className="adm-link" onClick={reset}>
                {en ? 'Clear filters' : '清除筛选'}
              </button>
            )
          )}
          {health !== 'recent' && (
            <button
              className="adm-secondary"
              id="storage-probe-all"
              disabled={busy || !targets.length}
              onClick={() => void run(targets)}
            >
              <Activity size={16} />
              {en ? 'Check enabled' : '检测已启用策略'} ({targets.length})
            </button>
          )}
          <div className="adm-row storage-progress" role="status">
            {progress ? (
              progress.total ? (
                <span>
                  {en ? 'Checking' : '检测中'} {progress.done} / {progress.total}
                </span>
              ) : (
                <span>{en ? 'Refreshing…' : '刷新中…'}</span>
              )
            ) : (
              attempted > 0 && (
                <>
                  <span>
                    {en ? 'Passed' : '检测通过'} {passed} / {attempted}
                  </span>
                  {failed > 0 && (
                    <>
                      {health !== 'recent' && (
                        <button
                          className="adm-link"
                          id="storage-show-failed"
                          onClick={() => setHealth('recent')}
                        >
                          {en ? 'View failures' : '查看失败项'} ({failed})
                        </button>
                      )}
                      {retry.length > 0 && (
                        <button
                          className="adm-link"
                          id="storage-retry"
                          disabled={busy}
                          onClick={() => void run(retry, true)}
                        >
                          {en ? 'Retry failed' : '重试失败项'} ({retry.length})
                        </button>
                      )}
                    </>
                  )}
                </>
              )
            )}
          </div>
        </div>
        {!!refreshError && (
          <ErrorBar
            message={
              (en ? 'Could not refresh: ' : '列表刷新失败：') + formatError(locale, refreshError)
            }
            retry={!busy ? () => void run() : undefined}
          />
        )}
        {!confirm && <ErrorBar message={error} />}
        {list.total ? (
          <>
            <div className="storage-columns storage-head" aria-hidden="true">
              <span>{en ? 'Storage policy' : '存储策略'}</span>
              <span>{en ? 'Capacity' : '容量'}</span>
              <span>{en ? 'Latest check' : '最近检测'}</span>
              <span>{en ? 'Actions' : '操作'}</span>
            </div>
            {list.items.map(({ p, driver, label, name, uploadSummary, state, space }) => {
              const checking = progress?.active.includes(p.id);
              return (
                <article
                  key={p.id}
                  aria-label={label}
                  data-policy-id={p.id}
                  data-health={state}
                  data-enabled={p.enabled}
                  className="storage-columns storage-row"
                >
                  <div className="storage-identity">
                    <DriverMark driver={p.driver} />
                    <strong className="storage-name" title={label}>
                      {label}
                    </strong>
                    {name !== label && name !== driver && (
                      <small title={name + ' / ' + p.id}>{name}</small>
                    )}
                    <small title={[driver, p.region, p.id].filter(Boolean).join(' / ')}>
                      {driver}
                      {p.region && ' / ' + p.region}
                    </small>
                    <div className="storage-state">
                      {p.is_default && <Badge>{en ? 'Default' : '默认'}</Badge>}
                      <span>
                        {p.enabled ? (en ? 'Enabled' : '已启用') : en ? 'Disabled' : '已停用'}
                      </span>
                    </div>
                  </div>
                  <div className="storage-details">
                    <Usage policy={p} status={space} locale={locale} />
                    <small>
                      {en
                        ? `Files: ${p.file_count} / Open uploads: ${p.open_upload_count}`
                        : `${p.file_count} 个文件 / 未完成上传 ${p.open_upload_count}`}
                    </small>
                    {uploadSummary && (
                      <small className="storage-upload-meta">{uploadSummary}</small>
                    )}
                  </div>
                  <LatestCheck result={p.last_probe} error={errors.get(p.id)} locale={locale} />
                  <div className="storage-commands">
                    <button
                      className="adm-link"
                      data-probe-policy={p.id}
                      disabled={busy}
                      onClick={() => void run([p], true)}
                    >
                      {checking ? (en ? 'Checking…' : '检测中…') : en ? 'Check' : '连接测试'}
                    </button>
                    <button className="adm-link" disabled={busy} onClick={() => edit(p)}>
                      {en ? 'Edit' : '编辑配置'}
                    </button>
                    {!p.is_default && (
                      <>
                        <button
                          className="adm-link"
                          disabled={busy}
                          onClick={() => request(p.enabled ? 'disable' : 'enable', p)}
                        >
                          {p.enabled ? labels.disable : labels.enable}
                        </button>
                        {p.enabled && (
                          <button
                            className="adm-link"
                            disabled={busy}
                            onClick={() => request('default', p)}
                          >
                            {labels.default}
                          </button>
                        )}
                        <button
                          className="adm-link danger"
                          disabled={busy}
                          onClick={() => request('delete', p)}
                        >
                          {labels.delete}
                        </button>
                      </>
                    )}
                  </div>
                </article>
              );
            })}
            <Pagination
              page={list.page}
              pages={list.pages}
              onChange={(page) => {
                list.setPage(page);
                document.querySelector('.adm-scroll')?.scrollTo(0, 0);
              }}
            />
          </>
        ) : (
          <Empty
            label={
              health === 'recent' && attempted > 0
                ? en
                  ? 'No failed checks'
                  : '没有失败项'
                : isFiltered
                  ? en
                    ? 'No matching policies'
                    : '没有符合条件的策略'
                  : en
                    ? 'No storage policies'
                    : '暂无存储策略'
            }
          />
        )}
      </section>
      {confirm && (
        <Modal title={labels[confirm.kind]} busy={saving} close={closeConfirm}>
          <p>
            {confirm.kind === 'delete'
              ? en
                ? `Delete storage policy “${confirmLabel}”?`
                : `删除存储策略「${confirm.policy.label}」？`
              : confirm.kind === 'disable'
                ? en
                  ? `Disable “${confirmLabel}”? Uploads to this policy will stop.`
                  : `禁用「${confirm.policy.label}」后将停止向该策略上传文件。`
                : en
                  ? `Use “${confirmLabel}” as default? Built-in groups using the old default will also switch.`
                  : `切换到「${confirm.policy.label}」？跟随原默认策略的内置用户组也将更新。`}
          </p>
          <ErrorBar message={error} />
          <footer>
            <button className="adm-secondary" disabled={saving} onClick={closeConfirm}>
              {en ? 'Cancel' : '取消'}
            </button>
            <button
              className="adm-danger"
              disabled={saving}
              onClick={() => void change(confirm.kind, confirm.policy)}
            >
              {en ? labels[confirm.kind] : '确认' + labels[confirm.kind]}
            </button>
          </footer>
        </Modal>
      )}
    </>
  );
}
