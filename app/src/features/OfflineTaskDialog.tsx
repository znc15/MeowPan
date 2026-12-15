import { useState, type FormEvent } from 'react';
import { Icon } from '../components/ui/Icon';
import { useApp } from '../lib/store';

export default function OfflineTaskDialog() {
  const { state, closeModal } = useApp();
  const [url, setUrl] = useState('');
  const [policy, setPolicy] = useState(state.defaultPolicy);
  const [error, setError] = useState('');
  const offlineEnabled = state.features.offline_enabled;

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const trimmed = url.trim();
    if (!/^(https?:\/\/|magnet:\?)/i.test(trimmed)) {
      setError('请输入有效的 http://、https:// 或 magnet:? 链接');
      return;
    }
    setError('HTTP 离线下载预计在 E3 版本提供，当前构建暂未接入服务端任务');
  };

  return (
    <>
      <div className="flex items-center justify-between px-6 pt-5 pb-2">
        <div className="text-lg font-semibold md-text">新建离线下载</div>
        <button
          type="button"
          data-close-modal
          aria-label="关闭"
          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          onClick={closeModal}
        >
          <Icon name="x" className="h-5 w-5" />
        </button>
      </div>
      {offlineEnabled ? (
        <form id="offline-form" className="space-y-4 px-6 pb-6 pt-2" onSubmit={submit}>
          <div>
            <label
              htmlFor="offline-url-input"
              className="mb-1.5 block text-xs font-medium md-text-variant"
            >
              下载链接 (HTTP / HTTPS / Magnet)
            </label>
            <input
              id="offline-url-input"
              type="text"
              required
              autoFocus
              placeholder="输入 HTTP / HTTPS 或 magnet 链接"
              value={url}
              onChange={(event) => {
                setUrl(event.target.value);
                if (error) setError('');
              }}
              className="md-sheet md-text w-full rounded-2xl px-4 py-2.5 font-mono text-xs"
            />
            <div
              id="offline-url-error"
              role="alert"
              className={`mt-1.5 text-[12px] font-medium${error ? '' : ' hidden'}`}
              style={{ color: 'var(--rx-red-11)' }}
            >
              {error}
            </div>
          </div>
          <div className="md-container flex items-center justify-between rounded-2xl px-4 py-3 text-xs">
            <label htmlFor="offline-policy-select" className="md-text-variant">
              目标存储节点
            </label>
            <select
              id="offline-policy-select"
              value={policy}
              onChange={(event) => setPolicy(event.target.value)}
              className="md-text bg-transparent text-right font-semibold outline-none"
            >
              {state.policies.map((p) => (
                <option key={p.id || p.value} value={p.value} disabled={p.enabled === false}>
                  {p.label || p.value}
                </option>
              ))}
            </select>
          </div>
          <div className="flex items-center justify-end gap-2">
            <button
              type="button"
              data-close-modal
              className="md-btn-text md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold"
              onClick={closeModal}
            >
              取消
            </button>
            <button
              type="submit"
              className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-xs font-semibold"
            >
              开始离线下载
            </button>
          </div>
        </form>
      ) : (
        <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
          <div className="md-container rounded-2xl px-4 py-3.5 leading-relaxed md-text-variant">
            HTTP 离线下载计划于 E3 版本提供，当前配置下未启用。
          </div>
          <div className="flex justify-end">
            <button
              type="button"
              data-close-modal
              className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[13px] font-semibold"
              onClick={closeModal}
            >
              知道了
            </button>
          </div>
        </div>
      )}
    </>
  );
}
