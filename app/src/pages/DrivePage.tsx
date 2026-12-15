import {
  Fragment,
  useCallback,
  useEffect,
  useRef,
  useState,
  type ChangeEvent,
  type FormEvent,
  type ReactNode,
} from 'react';
import {
  api,
  ApiError,
  formatApiErrorMessage,
  type CloudConnectionDTO,
  type DriveItemDTO,
  type DriveQuotaDTO,
} from '../lib/api';
import { useApp } from '../lib/store';
import { formatBytes } from '../lib/format';
import { Icon } from '../components/ui/Icon';
import {
  CloudProviderGrid,
  ProviderPickerDialog,
  WebDAVConnectDialog,
} from '../components/drive/CloudDrivePanels';
import {
  driveProviderInfo,
  normalizeDriveProviders,
  type DriveProviderInfo,
} from '../lib/connectors';

const GOOGLE_FOLDER_MIME = 'application/vnd.google-apps.folder';
const DIRECTORY_MIMES = new Set([
  GOOGLE_FOLDER_MIME,
  'inode/directory',
  'application/x-directory',
  'httpd/unix-directory',
]);

function isDriveFolder(item: DriveItemDTO): boolean {
  return item.is_folder === true || item.kind === 'folder' || DIRECTORY_MIMES.has(item.mime_type);
}

interface GooglePickerDocument {
  id?: string;
  resourceKey?: string;
  name?: string;
}

interface GooglePickerResponse {
  action?: string;
  docs?: GooglePickerDocument[];
}

interface GooglePickerInstance {
  setVisible(visible: boolean): void;
}

interface GooglePickerBuilder {
  addView(view: unknown): GooglePickerBuilder;
  setOAuthToken(token: string): GooglePickerBuilder;
  setDeveloperKey(key: string): GooglePickerBuilder;
  setAppId(appId: string): GooglePickerBuilder;
  setCallback(callback: (data: GooglePickerResponse) => void): GooglePickerBuilder;
  build(): GooglePickerInstance;
}

interface GoogleWindow extends Window {
  gapi?: {
    load: (name: string, callback: () => void) => void;
  };
  google?: {
    picker?: {
      PickerBuilder: new () => GooglePickerBuilder;
      ViewId: { DOCS: unknown };
      Action: { PICKED: string };
    };
  };
}

type DriveDialog =
  | { kind: 'new-folder' }
  | { kind: 'rename'; item: DriveItemDTO }
  | { kind: 'trash'; item: DriveItemDTO }
  | { kind: 'disconnect' }
  | { kind: 'picker-manual'; message?: string };

interface DriveMeta {
  icon: string;
  bg: string;
  text: string;
  label: string;
}

function formatDriveBytes(raw?: string | number | null): string {
  const bytes = Number(raw ?? 0);
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  return formatBytes(bytes);
}

function formatModified(iso?: string): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function driveItemMeta(item: DriveItemDTO): DriveMeta {
  if (isDriveFolder(item)) {
    return {
      icon: 'folder',
      bg: 'bg-amber-500/15',
      text: 'text-amber-700 dark:text-amber-300',
      label: '文件夹',
    };
  }
  if (item.mime_type === 'application/vnd.google-apps.document') {
    return {
      icon: 'file-text',
      bg: 'bg-sky-500/15',
      text: 'text-sky-700 dark:text-sky-300',
      label: 'Google 文档',
    };
  }
  if (item.mime_type === 'application/vnd.google-apps.spreadsheet') {
    return {
      icon: 'file-spreadsheet',
      bg: 'bg-emerald-500/15',
      text: 'text-emerald-700 dark:text-emerald-300',
      label: 'Google 表格',
    };
  }
  if (item.mime_type === 'application/vnd.google-apps.presentation') {
    return {
      icon: 'file-spreadsheet',
      bg: 'bg-rose-500/15',
      text: 'text-rose-700 dark:text-rose-300',
      label: 'Google 幻灯片',
    };
  }
  if (item.mime_type === 'application/pdf') {
    return {
      icon: 'file-text',
      bg: 'bg-rose-500/15',
      text: 'text-rose-700 dark:text-rose-300',
      label: 'PDF 文档',
    };
  }
  if (item.mime_type.startsWith('image/')) {
    return {
      icon: 'image',
      bg: 'bg-sky-500/15',
      text: 'text-sky-700 dark:text-sky-300',
      label: '图片',
    };
  }
  if (item.mime_type.startsWith('video/') || item.mime_type.startsWith('audio/')) {
    return {
      icon: 'film',
      bg: 'bg-violet-500/15',
      text: 'text-violet-700 dark:text-violet-300',
      label: '影音',
    };
  }
  if (
    item.mime_type.startsWith('text/') ||
    item.mime_type.includes('json') ||
    item.mime_type.includes('xml')
  ) {
    return {
      icon: 'file-code-2',
      bg: 'bg-indigo-500/15',
      text: 'text-indigo-700 dark:text-indigo-300',
      label: '文本',
    };
  }
  return {
    icon: 'file',
    bg: 'bg-zinc-500/15',
    text: 'text-zinc-700 dark:text-zinc-300',
    label: '文件',
  };
}

function loadScript(src: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const existing = document.querySelector<HTMLScriptElement>(`script[src="${src}"]`);
    if (existing) {
      if (existing.dataset.loaded === 'true') {
        resolve();
        return;
      }
      existing.addEventListener(
        'load',
        () => {
          existing.dataset.loaded = 'true';
          resolve();
        },
        { once: true },
      );
      existing.addEventListener('error', () => reject(new Error('Google Picker 脚本加载失败')), {
        once: true,
      });
      return;
    }
    const script = document.createElement('script');
    script.src = src;
    script.async = true;
    script.defer = true;
    script.onload = () => {
      script.dataset.loaded = 'true';
      resolve();
    };
    script.onerror = () => reject(new Error('Google Picker 脚本加载失败'));
    document.head.appendChild(script);
  });
}

async function openGooglePicker(
  accessToken: string,
  apiKey: string,
  appId: string,
  onPicked: (items: Array<{ file_id: string; resource_key?: string }>) => void,
): Promise<void> {
  await loadScript('https://apis.google.com/js/api.js');
  const apiWindow = window as GoogleWindow;
  const gapi = apiWindow.gapi;
  if (!gapi) throw new Error('Google API 不可用');
  await new Promise<void>((resolve, reject) => {
    try {
      gapi.load('picker', () => resolve());
    } catch (err) {
      reject(err instanceof Error ? err : new Error('Google Picker 加载失败'));
    }
  });
  const picker = apiWindow.google?.picker;
  if (!picker) throw new Error('Google Picker 不可用');
  const builder = new picker.PickerBuilder()
    .addView(picker.ViewId.DOCS)
    .setOAuthToken(accessToken)
    .setDeveloperKey(apiKey)
    .setAppId(appId)
    .setCallback((data: GooglePickerResponse) => {
      if (data.action !== picker.Action.PICKED) return;
      const picked: Array<{ file_id: string; resource_key?: string }> = [];
      (data.docs ?? []).forEach((doc) => {
        if (doc.id) picked.push({ file_id: doc.id, resource_key: doc.resourceKey || undefined });
      });
      if (picked.length > 0) onPicked(picked);
    });
  builder.build().setVisible(true);
}

function DriveDialogShell({
  title,
  onClose,
  children,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
}) {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose]);

  return (
    <div
      className="mp-backdrop-fade fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-[2px]"
      role="dialog"
      aria-modal="true"
      aria-label={title}
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
    >
      <div className="md-dialog animate-dialog w-full max-w-[440px] overflow-hidden rounded-[20px]">
        <div className="flex items-center justify-between px-6 pt-5 pb-2">
          <div className="text-[16px] font-semibold md-text">{title}</div>
          <button
            type="button"
            aria-label="关闭"
            onClick={onClose}
            className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px]"
          >
            <Icon name="x" className="h-5 w-5" />
          </button>
        </div>
        {children}
      </div>
    </div>
  );
}

function NewFolderDriveDialog({
  connId,
  parentId,
  onClose,
  onDone,
}: {
  connId: string;
  parentId?: string;
  onClose: () => void;
  onDone: (message: string) => void | Promise<void>;
}) {
  const [name, setName] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const trimmed = name.trim();
    if (!trimmed) {
      setError('请输入文件夹名称');
      return;
    }
    setBusy(true);
    setError('');
    try {
      await api.drive.createFolder(connId, { name: trimmed, parent_id: parentId || undefined });
      await onDone(`已创建文件夹「${trimmed}」`);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <DriveDialogShell
      title="新建文件夹"
      onClose={() => {
        if (!busy) onClose();
      }}
    >
      <form onSubmit={(e) => void submit(e)} className="space-y-4 px-6 pb-6 pt-2">
        <div>
          <label
            htmlFor="drive-folder-name"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            文件夹名称
          </label>
          <input
            id="drive-folder-name"
            type="text"
            autoFocus
            required
            value={name}
            aria-invalid={Boolean(error)}
            onChange={(e) => {
              setName(e.target.value);
              if (error) setError('');
            }}
            className="md-sheet md-text w-full rounded-[12px] px-3.5 py-2.5 text-[13px]"
          />
        </div>
        {error ? (
          <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {error}
          </div>
        ) : null}
        <div className="flex justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="md-btn-text rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="submit"
            disabled={busy}
            aria-busy={busy}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-60"
          >
            {busy ? '创建中...' : '创建'}
          </button>
        </div>
      </form>
    </DriveDialogShell>
  );
}

function RenameDriveDialog({
  connId,
  item,
  onClose,
  onDone,
}: {
  connId: string;
  item: DriveItemDTO;
  onClose: () => void;
  onDone: (message: string) => void | Promise<void>;
}) {
  const [name, setName] = useState(item.name);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const trimmed = name.trim();
    if (!trimmed) {
      setError('请输入新名称');
      return;
    }
    setBusy(true);
    setError('');
    try {
      await api.drive.patchFile(connId, item.remote_file_id || item.id, { name: trimmed });
      await onDone('已更新文件名');
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <DriveDialogShell
      title="重命名"
      onClose={() => {
        if (!busy) onClose();
      }}
    >
      <form onSubmit={(e) => void submit(e)} className="space-y-4 px-6 pb-6 pt-2">
        <div>
          <label
            htmlFor="drive-rename-input"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            新名称
          </label>
          <input
            id="drive-rename-input"
            type="text"
            autoFocus
            required
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              if (error) setError('');
            }}
            className="md-sheet md-text w-full rounded-[12px] px-3.5 py-2.5 text-[13px]"
          />
        </div>
        {error ? (
          <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {error}
          </div>
        ) : null}
        <div className="flex justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="md-btn-text rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="submit"
            disabled={busy}
            aria-busy={busy}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-60"
          >
            {busy ? '保存中...' : '保存'}
          </button>
        </div>
      </form>
    </DriveDialogShell>
  );
}

function TrashDriveDialog({
  connId,
  item,
  providerName,
  onClose,
  onDone,
}: {
  connId: string;
  item: DriveItemDTO;
  providerName: string;
  onClose: () => void;
  onDone: (message: string) => void | Promise<void>;
}) {
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const confirm = async () => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await api.drive.trashFile(connId, item.remote_file_id || item.id);
      await onDone('已移至云端回收站');
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <DriveDialogShell
      title="移至云端回收站"
      onClose={() => {
        if (!busy) onClose();
      }}
    >
      <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
        <p className="break-words md-text">
          将移至 {providerName} 回收站：<span className="font-semibold">{item.name}</span>
          。该操作不影响 MeowPan 本站回收站。
        </p>
        {error ? (
          <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {error}
          </div>
        ) : null}
        <div className="flex justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="md-btn-text rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            aria-busy={busy}
            onClick={() => void confirm()}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-60"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? '处理中...' : '移至云端回收站'}
          </button>
        </div>
      </div>
    </DriveDialogShell>
  );
}

function DisconnectDriveDialog({
  conn,
  providerName,
  isGoogle,
  onClose,
  onDone,
}: {
  conn: CloudConnectionDTO;
  providerName: string;
  isGoogle: boolean;
  onClose: () => void;
  onDone: (result: {
    status: string;
    local_disconnected: boolean;
    remote_revoked: boolean;
    manage_url: string;
  }) => void | Promise<void>;
}) {
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const confirm = async () => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const res = await api.drive.disconnect(conn.id);
      await onDone(res);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <DriveDialogShell
      title={`断开 ${providerName} 连接`}
      onClose={() => {
        if (!busy) onClose();
      }}
    >
      <div className="space-y-4 px-6 pb-6 pt-2 text-[13px]">
        <p className="break-words md-text">
          断开 {conn.remote_email || conn.remote_name || providerName} 后，MeowPan
          将移除该云盘入口与本地索引，本地文件保持不变。
        </p>
        <p className="text-[12px] md-text-variant">
          {isGoogle ? 'Google Drive 中的原始文件不会被删除。' : '远端云盘中的原始文件不会被删除。'}
        </p>
        {error ? (
          <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {error}
          </div>
        ) : null}
        <div className="flex justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="md-btn-text rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            aria-busy={busy}
            onClick={() => void confirm()}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-60"
            style={{ backgroundColor: 'var(--rx-red-9)' }}
          >
            {busy ? '断开中...' : '断开连接'}
          </button>
        </div>
      </div>
    </DriveDialogShell>
  );
}

function ManualPickerDialog({
  connId,
  message,
  onClose,
  onDone,
}: {
  connId: string;
  message?: string;
  onClose: () => void;
  onDone: (message: string) => void | Promise<void>;
}) {
  const [raw, setRaw] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const ids = Array.from(
      new Set(
        raw
          .split(/[\s,，]+/)
          .map((x) => x.trim())
          .filter(Boolean),
      ),
    );
    if (ids.length === 0) {
      setError('请输入至少一个 Google Drive 文件 ID');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const registered = await api.drive.registerPickerItems(
        connId,
        ids.map((id) => ({ file_id: id })),
      );
      await onDone(`已登记 ${registered.length} 个已授权文件`);
    } catch (err) {
      setError(formatApiErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <DriveDialogShell
      title="登记已授权文件"
      onClose={() => {
        if (!busy) onClose();
      }}
    >
      <form onSubmit={(e) => void submit(e)} className="space-y-4 px-6 pb-6 pt-2">
        {message ? (
          <div className="mp-status-warn rounded-[10px] px-3 py-2 text-[12px]">{message}</div>
        ) : null}
        <div>
          <label
            htmlFor="drive-manual-ids"
            className="mb-1.5 block text-[12px] font-medium md-text-variant"
          >
            Google Drive 文件 ID
          </label>
          <textarea
            id="drive-manual-ids"
            rows={4}
            autoFocus
            value={raw}
            placeholder="每行一个文件 ID，或用逗号分隔"
            onChange={(e) => {
              setRaw(e.target.value);
              if (error) setError('');
            }}
            className="md-sheet md-text w-full rounded-[12px] p-3 font-mono text-[12px] leading-relaxed"
          />
        </div>
        {error ? (
          <div role="alert" className="mp-status-error rounded-[10px] px-3 py-2 text-[12px]">
            {error}
          </div>
        ) : null}
        <div className="flex justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="md-btn-text rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="submit"
            disabled={busy}
            aria-busy={busy}
            className="md-btn-filled md-ripple rounded-[10px] px-5 py-2 text-[12px] font-semibold disabled:opacity-60"
          >
            {busy ? '登记中...' : '登记文件'}
          </button>
        </div>
      </form>
    </DriveDialogShell>
  );
}

export default function DrivePage() {
  const { state, set, refreshDrive, toast, goNav } = useApp();
  const [busyProviderKey, setBusyProviderKey] = useState<string | null>(null);
  const [providers, setProviders] = useState<DriveProviderInfo[]>(() =>
    normalizeDriveProviders(undefined),
  );
  const [webdavOpen, setWebdavOpen] = useState(false);
  const [providerPickerOpen, setProviderPickerOpen] = useState(false);
  const [pickerBusy, setPickerBusy] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [actionId, setActionId] = useState<string | null>(null);
  const [dialog, setDialog] = useState<DriveDialog | null>(null);

  const [items, setItems] = useState<DriveItemDTO[]>([]);
  const [loadingFiles, setLoadingFiles] = useState(false);
  const [filesLoaded, setFilesLoaded] = useState(false);
  const [filesError, setFilesError] = useState<string | null>(null);
  const [incompleteSearch, setIncompleteSearch] = useState(false);
  const [scopeLabel, setScopeLabel] = useState('已授权文件');
  const [nextPageToken, setNextPageToken] = useState<string | undefined>(undefined);
  const [parentStack, setParentStack] = useState<Array<{ id: string; name: string }>>([]);
  const [queryInput, setQueryInput] = useState('');
  const [searchQuery, setSearchQuery] = useState('');
  const [quota, setQuota] = useState<DriveQuotaDTO | null>(null);
  const [loadingQuota, setLoadingQuota] = useState(false);
  const [quotaError, setQuotaError] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const requestSeq = useRef(0);

  useEffect(() => {
    if (state.features.drive_enabled) void refreshDrive();
  }, [state.features.drive_enabled, refreshDrive]);

  useEffect(() => {
    if (!state.features.drive_enabled) return;
    let active = true;
    void api.drive
      .listProviders()
      .then((raw) => {
        if (active) setProviders(normalizeDriveProviders(raw));
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [state.features.drive_enabled]);

  const connections = state.driveConnections;
  const switchableConnections = connections.filter((c) => c.status !== 'disconnected');
  const activeConn =
    connections.find(
      (c) => c.id === state.activeDriveConnectionId && c.status !== 'disconnected',
    ) ??
    connections.find((c) => c.status === 'connected') ??
    connections.find((c) => c.status === 'reauth_required') ??
    connections.find((c) => c.status !== 'disconnected') ??
    null;
  const usableConn = activeConn;
  const connId = usableConn?.id ?? null;
  const connStatus = usableConn?.status ?? null;
  const activeProvider = driveProviderInfo(usableConn?.provider_key);
  const isGoogleDrive = activeProvider.provider_key === 'google_drive';
  const currentParentId =
    parentStack.length > 0 ? parentStack[parentStack.length - 1].id : undefined;

  const loadQuota = useCallback(async (id: string) => {
    setLoadingQuota(true);
    setQuotaError(null);
    try {
      const res = await api.drive.getQuota(id);
      setQuota(res);
    } catch (err) {
      setQuota(null);
      setQuotaError(formatApiErrorMessage(err));
    } finally {
      setLoadingQuota(false);
    }
  }, []);

  const loadFiles = useCallback(
    async (
      id: string,
      opts: { parentId?: string; q?: string; pageToken?: string; append?: boolean } = {},
    ) => {
      const seq = ++requestSeq.current;
      setLoadingFiles(true);
      if (!opts.append) setFilesError(null);
      try {
        const res = await api.drive.listFiles(id, {
          parent_id: opts.parentId,
          q: opts.q,
          page_token: opts.pageToken,
          limit: 50,
        });
        if (seq !== requestSeq.current) return;
        setItems((prev) => (opts.append ? [...prev, ...res.items] : res.items));
        setNextPageToken(res.next_page_token || undefined);
        setIncompleteSearch(Boolean(res.incomplete_search));
        if (res.scope_label) setScopeLabel(res.scope_label);
        setFilesLoaded(true);
      } catch (err) {
        if (seq !== requestSeq.current) return;
        if (!opts.append) {
          setItems([]);
          setNextPageToken(undefined);
          setIncompleteSearch(false);
        }
        setFilesLoaded(true);
        setFilesError(formatApiErrorMessage(err));
      } finally {
        if (seq === requestSeq.current) setLoadingFiles(false);
      }
    },
    [],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setParentStack([]);
      setQueryInput('');
      setSearchQuery('');
      setItems([]);
      setFilesLoaded(false);
      setNextPageToken(undefined);
      setIncompleteSearch(false);
      setFilesError(null);
      setQuota(null);
      setQuotaError(null);
      setLoadingFiles(false);
      setLoadingQuota(false);
      setScopeLabel(isGoogleDrive ? '已授权文件' : activeProvider.display_name);
      if (!connId || connStatus !== 'connected') return;
      void loadQuota(connId);
      void loadFiles(connId, {});
    }, 0);
    return () => {
      window.clearTimeout(timer);
      requestSeq.current += 1;
    };
  }, [connId, connStatus, loadQuota, loadFiles, isGoogleDrive, activeProvider.display_name]);

  const reloadCurrent = async () => {
    if (!connId || connStatus !== 'connected') return;
    await Promise.allSettled([
      loadQuota(connId),
      loadFiles(connId, {
        parentId: searchQuery ? undefined : currentParentId,
        q: searchQuery || undefined,
      }),
    ]);
  };

  const handleConnect = async (provider: DriveProviderInfo) => {
    if (provider.auth === 'webdav') {
      setProviderPickerOpen(false);
      setWebdavOpen(true);
      return;
    }
    if (busyProviderKey) return;
    setBusyProviderKey(provider.provider_key);
    try {
      const res = await api.oauth.start(provider.provider_key, {
        purpose: 'drive',
        return_to: '/drive',
      });
      window.location.assign(res.authorize_url);
    } catch (err) {
      let message = formatApiErrorMessage(err);
      if (err instanceof ApiError) {
        const text = `${err.code} ${err.message}`.toLowerCase();
        if (
          err.status === 404 ||
          err.status === 503 ||
          err.status === 400 ||
          text.includes('config') ||
          text.includes('配置') ||
          text.includes('未启用') ||
          text.includes('credential') ||
          text.includes('client')
        ) {
          message = `${provider.display_name} 尚未在服务端配置 OAuth 凭据，请联系管理员完成配置后再试`;
        }
      }
      toast(message, 'error');
    } finally {
      setBusyProviderKey(null);
    }
  };

  const handleWebDAVConnected = async (newConnId?: string) => {
    setWebdavOpen(false);
    setProviderPickerOpen(false);
    await refreshDrive();
    if (newConnId) set('activeDriveConnectionId', newConnId);
    toast('WebDAV 个人网盘已连接', 'success');
  };

  const handleDialogSuccess = async (message: string) => {
    setDialog(null);
    toast(message, 'success');
    await reloadCurrent();
  };

  const handleDisconnectDone = async (res: {
    status: string;
    local_disconnected: boolean;
    remote_revoked: boolean;
    manage_url: string;
  }) => {
    setDialog(null);
    if (res.remote_revoked || !res.manage_url) {
      toast(`已断开 ${activeProvider.display_name} 连接`, 'success');
    } else {
      toast('本地已断开，远端授权撤销待确认', 'info');
    }
    setItems([]);
    setQuota(null);
    setParentStack([]);
    setSearchQuery('');
    setQueryInput('');
    await refreshDrive();
  };

  const handleOpenPicker = async () => {
    if (!usableConn || pickerBusy) return;
    if (connStatus !== 'connected') {
      toast(`请先重新授权 ${activeProvider.display_name}`, 'error');
      return;
    }
    setPickerBusy(true);
    const id = usableConn.id;
    try {
      const token = await api.drive.pickerToken(id);
      if (token.picker_api_key && token.picker_app_id) {
        try {
          await openGooglePicker(
            token.access_token,
            token.picker_api_key,
            token.picker_app_id,
            (picked) => {
              void (async () => {
                try {
                  const registered = await api.drive.registerPickerItems(id, picked);
                  toast(`已登记 ${registered.length} 个已授权文件`, 'success');
                  await reloadCurrent();
                } catch (err) {
                  toast(formatApiErrorMessage(err), 'error');
                }
              })();
            },
          );
          return;
        } catch {
          setDialog({
            kind: 'picker-manual',
            message: '无法加载 Google Picker，可手动输入已授权文件 ID 登记',
          });
          return;
        }
      }
      setDialog({
        kind: 'picker-manual',
        message: '服务端未配置 Picker API Key，可手动输入已授权文件 ID 登记',
      });
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setPickerBusy(false);
    }
  };

  const handleUploadFiles = async (event: ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(event.target.files ?? []);
    event.target.value = '';
    if (!usableConn || connStatus !== 'connected' || files.length === 0) return;
    setUploading(true);
    let successCount = 0;
    for (const file of files) {
      try {
        await api.drive.uploadFile(usableConn.id, file, currentParentId);
        successCount += 1;
      } catch (err) {
        toast(`上传失败：${file.name}，${formatApiErrorMessage(err)}`, 'error');
      }
    }
    setUploading(false);
    if (successCount > 0) {
      toast(`已上传 ${successCount} 个文件到 ${activeProvider.display_name}`, 'success');
      await reloadCurrent();
    }
  };

  const handleCopy = async (item: DriveItemDTO) => {
    if (!usableConn || connStatus !== 'connected') return;
    setActionId(item.id);
    try {
      await api.drive.copyFile(usableConn.id, item.remote_file_id || item.id, {
        name: `副本 ${item.name}`,
        parent_id: (searchQuery ? undefined : currentParentId) || item.parents?.[0],
      });
      toast('已创建副本', 'success');
      await reloadCurrent();
    } catch (err) {
      toast(formatApiErrorMessage(err), 'error');
    } finally {
      setActionId(null);
    }
  };

  const openFolder = (item: DriveItemDTO) => {
    if (!usableConn) return;
    setSearchQuery('');
    setQueryInput('');
    setIncompleteSearch(false);
    setItems([]);
    setNextPageToken(undefined);
    const fileId = item.remote_file_id || item.id;
    setParentStack((prev) => [...prev, { id: fileId, name: item.name }]);
    void loadFiles(usableConn.id, { parentId: fileId });
  };

  const goCrumb = (index: number) => {
    if (!usableConn) return;
    setSearchQuery('');
    setQueryInput('');
    setIncompleteSearch(false);
    setItems([]);
    setNextPageToken(undefined);
    const nextStack = index < 0 ? [] : parentStack.slice(0, index + 1);
    setParentStack(nextStack);
    const targetParent = nextStack.length > 0 ? nextStack[nextStack.length - 1].id : undefined;
    void loadFiles(usableConn.id, { parentId: targetParent });
  };

  const handleSearchSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!usableConn) return;
    const q = queryInput.trim();
    setSearchQuery(q);
    setIncompleteSearch(false);
    setItems([]);
    setNextPageToken(undefined);
    void loadFiles(usableConn.id, {
      q: q || undefined,
      parentId: q ? undefined : currentParentId,
    });
  };

  const clearSearch = () => {
    if (!usableConn) return;
    setQueryInput('');
    setSearchQuery('');
    setIncompleteSearch(false);
    setItems([]);
    setNextPageToken(undefined);
    void loadFiles(usableConn.id, { parentId: currentParentId });
  };

  const loadMore = () => {
    if (!usableConn || !nextPageToken) return;
    void loadFiles(usableConn.id, {
      parentId: searchQuery ? undefined : currentParentId,
      q: searchQuery || undefined,
      pageToken: nextPageToken,
      append: true,
    });
  };

  if (!state.features.drive_enabled) {
    return (
      <div className="flex flex-col items-center justify-center py-20 text-center">
        <div className="md-container mb-4 flex h-16 w-16 items-center justify-center rounded-3xl md-text-variant">
          <Icon name="cloud-off" className="h-8 w-8" />
        </div>
        <p className="text-base font-semibold md-text">云盘连接未启用</p>
        <button
          type="button"
          onClick={() => goNav('files')}
          className="md-btn-tonal md-ripple mt-5 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
        >
          返回我的文件
        </button>
      </div>
    );
  }

  if (!usableConn) {
    return (
      <div className="space-y-5 pb-6">
        <div className="md-container rounded-[16px] p-5">
          <div className="flex min-w-0 items-start gap-3">
            <div
              className="flex h-11 w-11 shrink-0 items-center justify-center rounded-[12px]"
              style={{
                backgroundColor: 'var(--md-primary-container)',
                color: 'var(--md-on-primary-container)',
              }}
            >
              <Icon name="cloud" className="h-5 w-5" />
            </div>
            <div className="min-w-0">
              <h2 className="text-[16px] font-semibold md-text">云盘连接</h2>
              <p className="mt-1 text-[12px] leading-relaxed md-text-variant">
                连接 Google Drive、OneDrive、Dropbox、Box、Yandex Disk 或 WebDAV
                个人网盘，远端文件与本站配额相互独立。
              </p>
            </div>
          </div>
        </div>
        <CloudProviderGrid
          providers={providers}
          busyKey={busyProviderKey}
          onConnect={(provider) => void handleConnect(provider)}
          onWebDAV={() => setWebdavOpen(true)}
        />
        {webdavOpen ? (
          <WebDAVConnectDialog
            onClose={() => setWebdavOpen(false)}
            onDone={handleWebDAVConnected}
          />
        ) : null}
      </div>
    );
  }

  const connStatusForBadge = usableConn.status;
  const statusMeta =
    connStatusForBadge === 'connected'
      ? { cls: 'mp-status-success', label: '已连接' }
      : connStatusForBadge === 'reauth_required'
        ? { cls: 'mp-status-warn', label: '需重新授权' }
        : connStatusForBadge === 'disconnecting'
          ? { cls: 'mp-status-error', label: '断开中' }
          : { cls: 'mp-status-warn', label: '等待授权' };
  const canWrite = connStatus === 'connected';
  const quotaLimit = quota?.limit ?? null;
  const limitLabel = quota
    ? quotaLimit && quotaLimit.value !== null
      ? formatDriveBytes(quotaLimit.value)
      : quotaLimit?.reason && /unlimit|无限制|不限/i.test(quotaLimit.reason)
        ? '无限制'
        : '未提供上限'
    : '暂无数据';
  const usagePercent =
    quota && quotaLimit && quotaLimit.value !== null && Number(quotaLimit.value) > 0
      ? Math.min(100, Math.max(0, (Number(quota.usage_bytes) / Number(quotaLimit.value)) * 100))
      : null;
  const sortedItems = items.slice().sort((a, b) => {
    const aFolder = isDriveFolder(a);
    const bFolder = isDriveFolder(b);
    if (aFolder && !bFolder) return -1;
    if (!aFolder && bFolder) return 1;
    return a.name.localeCompare(b.name, 'zh-CN');
  });
  const activeConnectionId = usableConn.id;
  const rootLabel = isGoogleDrive ? scopeLabel || '已授权文件' : activeProvider.display_name;
  const showInitialLoading =
    items.length === 0 &&
    (loadingFiles || (connStatus === 'connected' && !filesLoaded && !filesError));

  return (
    <div className="space-y-4 pb-4">
      {/* Connected Cloud Drive Switcher */}
      {switchableConnections.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          <div className="mp-chip-strip min-w-0 flex-1">
            {switchableConnections.map((conn) => {
              const info = driveProviderInfo(conn.provider_key);
              const active = conn.id === usableConn.id;
              const account = conn.remote_email || conn.remote_name || conn.remote_subject;
              return (
                <button
                  key={conn.id}
                  type="button"
                  data-drive-connection={conn.id}
                  title={`${info.display_name} ${account}`}
                  onClick={() => set('activeDriveConnectionId', conn.id)}
                  className={`md-chip md-ripple inline-flex h-8 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold${
                    active ? ' active' : ''
                  }`}
                >
                  <Icon name={info.icon} className="h-3.5 w-3.5 shrink-0" />
                  <span className="shrink-0">{info.display_name}</span>
                  {account && account !== info.display_name ? (
                    <span className="max-w-[110px] truncate opacity-75">{account}</span>
                  ) : null}
                  {conn.status !== 'connected' ? (
                    <span className="mp-status-warn rounded-[5px] px-1.5 py-0.5 text-[12px]">
                      需重连
                    </span>
                  ) : null}
                </button>
              );
            })}
          </div>
          <button
            type="button"
            id="drive-add-connection-btn"
            onClick={() => setProviderPickerOpen(true)}
            className="md-btn-tonal md-ripple flex h-8 shrink-0 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold leading-none"
          >
            <Icon name="plus" className="h-3.5 w-3.5" />
            <span>添加云盘</span>
          </button>
        </div>
      ) : null}

      {/* Connection Header */}
      <div className="md-container rounded-[16px] p-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex min-w-0 items-center gap-3">
            <div
              className="flex h-11 w-11 shrink-0 items-center justify-center rounded-[12px]"
              style={{
                backgroundColor: 'var(--md-primary-container)',
                color: 'var(--md-on-primary-container)',
              }}
            >
              <Icon name={activeProvider.icon} className="h-5 w-5" />
            </div>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="truncate text-[15px] font-semibold md-text">
                  {usableConn.remote_email ||
                    usableConn.remote_name ||
                    usableConn.remote_subject ||
                    activeProvider.display_name}
                </span>
                <span className="mp-status-info rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
                  {activeProvider.display_name}
                </span>
                <span
                  className={`rounded-[6px] px-2 py-0.5 text-[12px] font-semibold ${statusMeta.cls}`}
                >
                  {statusMeta.label}
                </span>
              </div>
              {usableConn.remote_name && usableConn.remote_email ? (
                <div className="mt-0.5 truncate text-[12px] md-text-variant">
                  {usableConn.remote_name}
                </div>
              ) : null}
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {isGoogleDrive ? (
              <button
                type="button"
                id="drive-picker-btn"
                disabled={!canWrite || pickerBusy}
                aria-busy={pickerBusy}
                onClick={() => void handleOpenPicker()}
                className="md-btn-tonal md-ripple flex h-9 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold leading-none disabled:opacity-50"
              >
                <Icon name="folder-open" className="h-3.5 w-3.5" />
                <span>从 Google Drive 选择</span>
              </button>
            ) : null}
            <button
              type="button"
              id="drive-new-folder-btn"
              disabled={!canWrite}
              onClick={() => setDialog({ kind: 'new-folder' })}
              className="md-btn-tonal md-ripple flex h-9 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold leading-none disabled:opacity-50"
            >
              <Icon name="folder-plus" className="h-3.5 w-3.5" />
              <span>新建文件夹</span>
            </button>
            <button
              type="button"
              id="drive-upload-btn"
              disabled={!canWrite || uploading}
              aria-busy={uploading}
              onClick={() => fileInputRef.current?.click()}
              className="md-btn-filled md-ripple flex h-9 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold leading-none disabled:opacity-50"
            >
              <Icon name="upload" className="h-3.5 w-3.5" />
              <span>{uploading ? '上传中...' : '上传到云盘'}</span>
            </button>
            <button
              type="button"
              id="drive-refresh-btn"
              disabled={!canWrite || loadingFiles || loadingQuota}
              aria-label={`刷新 ${activeProvider.display_name}`}
              title="刷新"
              onClick={() => void reloadCurrent()}
              className="md-container md-text md-ripple flex h-9 w-9 items-center justify-center rounded-[10px] disabled:opacity-50"
            >
              <Icon name="refresh-cw" className="h-4 w-4" />
            </button>
            <button
              type="button"
              id="drive-disconnect-btn"
              disabled={usableConn.status === 'disconnecting'}
              onClick={() => setDialog({ kind: 'disconnect' })}
              className="md-btn-text md-ripple flex h-9 items-center gap-1.5 rounded-[10px] px-3 text-[12px] font-semibold leading-none disabled:opacity-50"
              style={{ color: 'var(--rx-red-11)' }}
            >
              <Icon name="unlink" className="h-3.5 w-3.5" />
              <span>断开连接</span>
            </button>
          </div>
        </div>
        <input
          ref={fileInputRef}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => void handleUploadFiles(e)}
        />
      </div>

      {connStatus === 'reauth_required' || connStatus === 'pending' ? (
        <div className="mp-status-warn flex flex-wrap items-center justify-between gap-2 rounded-[12px] px-3 py-2.5 text-[12px]">
          <span>
            {connStatus === 'reauth_required'
              ? `${activeProvider.display_name} 授权已失效，请重新授权后继续访问`
              : `等待完成 ${activeProvider.display_name} 授权`}
          </span>
          <button
            type="button"
            disabled={busyProviderKey !== null}
            onClick={() => void handleConnect(activeProvider)}
            className="md-btn-tonal md-ripple h-8 rounded-[8px] px-3 font-semibold leading-none disabled:opacity-50"
          >
            {busyProviderKey ? '跳转中...' : '重新授权'}
          </button>
        </div>
      ) : null}
      {connStatus === 'disconnecting' ? (
        <div className="mp-status-error rounded-[12px] px-3 py-2.5 text-[12px]">
          正在断开 {activeProvider.display_name} 连接，相关操作已暂停
        </div>
      ) : null}

      {/* Independent Cloud Drive Quota Summary */}
      <div className="md-container rounded-[14px] p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2 text-[13px] font-semibold md-text">
            <Icon name="gauge" className="h-4 w-4" style={{ color: 'var(--md-primary)' }} />
            <span>{activeProvider.display_name} 独立容量</span>
            <span className="mp-hairline md-container rounded-[6px] px-2 py-0.5 text-[12px] font-medium md-text-variant">
              不计入本站配额
            </span>
          </div>
          <div className="tabular-nums text-[13px] font-semibold md-text">
            {loadingQuota && !quota
              ? '正在读取...'
              : quota
                ? `已用 ${formatDriveBytes(quota.usage_bytes)} / ${limitLabel}`
                : '暂无数据'}
          </div>
        </div>
        {usagePercent !== null ? (
          <div
            className="md-sheet mt-2.5 flex h-2 w-full overflow-hidden rounded-[6px]"
            role="progressbar"
            aria-label={`${activeProvider.display_name} 容量用量`}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.round(usagePercent)}
          >
            <div
              className="h-full rounded-[6px] transition-all duration-700"
              style={{ width: `${usagePercent.toFixed(1)}%`, backgroundColor: 'var(--md-primary)' }}
            />
          </div>
        ) : null}
        {quota && quota.usage_in_drive_bytes !== undefined ? (
          <div className="tabular-nums mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] md-text-variant">
            <span>云端已用 {formatDriveBytes(quota.usage_in_drive_bytes)}</span>
            {quota.usage_in_drive_trash_bytes !== undefined ? (
              <span>云端回收站 {formatDriveBytes(quota.usage_in_drive_trash_bytes)}</span>
            ) : null}
          </div>
        ) : null}
        {quotaError ? (
          <div
            role="alert"
            className="mp-status-error mt-2 flex items-center justify-between gap-2 rounded-[10px] px-3 py-2 text-[12px]"
          >
            <span className="min-w-0 break-words">{quotaError}</span>
            <button
              type="button"
              onClick={() => void loadQuota(activeConnectionId)}
              className="shrink-0 rounded-[7px] px-2 py-1 font-semibold underline"
            >
              重试
            </button>
          </div>
        ) : null}
      </div>

      {/* Scope Banner */}
      <div className="md-container-low mp-hairline flex flex-wrap items-center justify-between gap-2 rounded-[12px] px-3 py-2 text-[12px]">
        <div className="flex min-w-0 items-center gap-2">
          <Icon
            name="shield-check"
            className="h-4 w-4 shrink-0"
            style={{ color: 'var(--md-primary)' }}
          />
          <span className="font-semibold md-text">{rootLabel}</span>
          <span className="truncate md-text-variant">
            {isGoogleDrive
              ? '仅访问你明确创建或选择的已授权文件'
              : '远端目录与文件由该云盘实时提供'}
          </span>
        </div>
        {searchQuery ? (
          <span className="mp-status-info shrink-0 rounded-[6px] px-2 py-0.5 text-[12px] font-semibold">
            搜索：{searchQuery}
          </span>
        ) : null}
      </div>

      {/* Breadcrumb + Search */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div
          id="drive-breadcrumb"
          className="no-scrollbar flex min-w-0 items-center gap-1 overflow-x-auto whitespace-nowrap"
        >
          {searchQuery ? (
            <span className="truncate px-1 text-[13px] font-semibold md-text">
              搜索结果：{searchQuery}
            </span>
          ) : (
            <>
              <button
                type="button"
                onClick={() => goCrumb(-1)}
                className="md-btn-text rounded-[9px] px-2.5 py-1 text-[13px] font-medium leading-none"
              >
                {rootLabel}
              </button>
              {parentStack.map((seg, idx) => (
                <Fragment key={seg.id}>
                  <Icon name="chevron-right" className="h-4 w-4 shrink-0 md-text-variant" />
                  {idx === parentStack.length - 1 ? (
                    <span className="truncate px-1 text-[13px] font-semibold md-text">
                      {seg.name}
                    </span>
                  ) : (
                    <button
                      type="button"
                      onClick={() => goCrumb(idx)}
                      className="md-btn-text truncate rounded-[9px] px-2.5 py-1 text-[13px] font-medium leading-none"
                    >
                      {seg.name}
                    </button>
                  )}
                </Fragment>
              ))}
            </>
          )}
        </div>
        <form onSubmit={handleSearchSubmit} className="flex min-w-0 items-center gap-1.5">
          <div className="relative">
            <Icon
              name="search"
              className="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 md-text-variant"
            />
            <input
              id="drive-search-input"
              type="search"
              value={queryInput}
              onChange={(e) => setQueryInput(e.target.value)}
              placeholder={isGoogleDrive ? '搜索已授权文件' : `搜索 ${activeProvider.display_name}`}
              aria-label={isGoogleDrive ? '搜索已授权文件' : `搜索 ${activeProvider.display_name}`}
              className="md-container-high md-text md-ctrl h-9 w-44 pl-8 pr-3 text-[12px] sm:w-56"
            />
          </div>
          <button
            type="submit"
            className="md-btn-tonal md-ripple h-9 rounded-[10px] px-3 text-[12px] font-semibold leading-none"
          >
            搜索
          </button>
          {searchQuery ? (
            <button
              type="button"
              onClick={clearSearch}
              className="md-btn-text h-9 rounded-[10px] px-2.5 text-[12px] font-semibold leading-none"
            >
              清除
            </button>
          ) : null}
        </form>
      </div>

      {incompleteSearch ? (
        <div
          role="status"
          className="mp-status-warn flex items-center gap-2 rounded-[10px] px-3 py-2 text-[12px]"
        >
          <Icon name="alert-triangle" className="h-4 w-4 shrink-0" />
          <span>搜索结果不完整，请缩小搜索范围</span>
        </div>
      ) : null}

      {filesError ? (
        <div
          role="alert"
          className="mp-status-error flex items-center justify-between gap-2 rounded-[10px] px-3 py-2 text-[12px]"
        >
          <span className="min-w-0 break-words">{filesError}</span>
          <button
            type="button"
            onClick={() => void reloadCurrent()}
            className="shrink-0 rounded-[7px] px-2 py-1 font-semibold underline"
          >
            重试
          </button>
        </div>
      ) : null}

      {loadingFiles && items.length > 0 ? (
        <div role="status" className="text-[12px] md-text-variant">
          正在更新列表...
        </div>
      ) : null}

      {showInitialLoading ? (
        <div
          className="md-container-low space-y-2 rounded-[14px] p-3"
          aria-busy="true"
          aria-label={`正在加载 ${activeProvider.display_name} 文件`}
        >
          {[0, 1, 2, 3].map((i) => (
            <div key={i} className="md-container h-14 animate-pulse rounded-[12px]" />
          ))}
        </div>
      ) : !filesError || items.length > 0 ? (
        <div className="md-container-low mp-hairline overflow-hidden rounded-[14px]">
          {sortedItems.length === 0 ? (
            <div className="flex flex-col items-center justify-center px-4 py-10 text-center">
              <div className="md-container mb-3 flex h-14 w-14 items-center justify-center rounded-2xl md-text-variant">
                <Icon name={searchQuery ? 'search' : 'cloud'} className="h-7 w-7" />
              </div>
              <p className="text-[14px] font-semibold md-text">
                {searchQuery
                  ? '没有匹配的文件'
                  : isGoogleDrive
                    ? '已授权文件中暂无项目'
                    : '当前目录暂无项目'}
              </p>
              {searchQuery ? (
                <button
                  type="button"
                  onClick={clearSearch}
                  className="md-btn-tonal md-ripple mt-4 rounded-[10px] px-4 py-2 text-[12px] font-semibold"
                >
                  清除搜索
                </button>
              ) : canWrite ? (
                <div className="mt-4 flex flex-wrap justify-center gap-2">
                  {isGoogleDrive ? (
                    <button
                      type="button"
                      onClick={() => void handleOpenPicker()}
                      className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-2 text-[12px] font-semibold"
                    >
                      从 Google Drive 选择
                    </button>
                  ) : null}
                  <button
                    type="button"
                    onClick={() => setDialog({ kind: 'new-folder' })}
                    className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-2 text-[12px] font-semibold"
                  >
                    新建文件夹
                  </button>
                  <button
                    type="button"
                    onClick={() => fileInputRef.current?.click()}
                    className="md-btn-tonal md-ripple rounded-[10px] px-3.5 py-2 text-[12px] font-semibold"
                  >
                    上传到云盘
                  </button>
                </div>
              ) : null}
            </div>
          ) : (
            <div className="divide-y md-border-subtle">
              {sortedItems.map((item) => {
                const isFolder = isDriveFolder(item);
                const meta = driveItemMeta(item);
                const caps = item.capabilities ?? {};
                const canDownload = !isFolder && caps.canDownload !== false;
                const canRename = canWrite && caps.canRename !== false;
                const canCopy = canWrite && caps.canCopy !== false && !(isGoogleDrive && isFolder);
                const canTrash = canWrite && caps.canTrash !== false;
                const rowBusy = actionId === item.id;
                return (
                  <div
                    key={item.id}
                    data-drive-item={item.id}
                    className="md-list-row flex items-center gap-2 px-3 py-2.5"
                  >
                    <div className="flex min-w-0 flex-1 items-center gap-3">
                      {isFolder ? (
                        <button
                          type="button"
                          onClick={() => openFolder(item)}
                          aria-label={`打开文件夹 ${item.name}`}
                          className="flex min-w-0 flex-1 items-center gap-3 text-left"
                        >
                          <div
                            className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl ${meta.bg} ${meta.text}`}
                          >
                            <Icon name={meta.icon} className="h-4 w-4" />
                          </div>
                          <div className="min-w-0 flex-1">
                            <div
                              className="truncate text-[13px] font-semibold md-text"
                              title={item.name}
                            >
                              {item.name}
                            </div>
                            <div className="mt-0.5 flex items-center gap-2 text-[12px] md-text-variant">
                              <span>{meta.label}</span>
                              <span className="truncate">{formatModified(item.modified_time)}</span>
                            </div>
                          </div>
                        </button>
                      ) : (
                        <>
                          <div
                            className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl ${meta.bg} ${meta.text}`}
                          >
                            <Icon name={meta.icon} className="h-4 w-4" />
                          </div>
                          <div className="min-w-0 flex-1">
                            <div
                              className="truncate text-[13px] font-semibold md-text"
                              title={item.name}
                            >
                              {item.name}
                            </div>
                            <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px] md-text-variant">
                              <span>{meta.label}</span>
                              {Number(item.size_bytes) > 0 ? (
                                <span className="tabular-nums">
                                  {formatDriveBytes(item.size_bytes)}
                                </span>
                              ) : null}
                              <span className="truncate">{formatModified(item.modified_time)}</span>
                            </div>
                          </div>
                        </>
                      )}
                    </div>
                    <div className="flex shrink-0 items-center gap-0.5">
                      {canDownload ? (
                        <a
                          href={api.drive.downloadUrl(
                            activeConnectionId,
                            item.remote_file_id || item.id,
                          )}
                          download={item.name}
                          title="下载"
                          aria-label={`下载 ${item.name}`}
                          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px] no-underline"
                        >
                          <Icon name="download" className="h-4 w-4" />
                        </a>
                      ) : null}
                      {item.web_view_link ? (
                        <a
                          href={item.web_view_link}
                          target="_blank"
                          rel="noopener noreferrer"
                          title={`在 ${activeProvider.display_name} 中打开`}
                          aria-label={`在 ${activeProvider.display_name} 中打开 ${item.name}`}
                          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px] no-underline"
                        >
                          <Icon name="external-link" className="h-4 w-4" />
                        </a>
                      ) : null}
                      {canRename ? (
                        <button
                          type="button"
                          disabled={rowBusy}
                          onClick={() => setDialog({ kind: 'rename', item })}
                          title="重命名"
                          aria-label={`重命名 ${item.name}`}
                          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px] disabled:opacity-50"
                        >
                          <Icon name="pencil" className="h-4 w-4" />
                        </button>
                      ) : null}
                      {canCopy ? (
                        <button
                          type="button"
                          disabled={rowBusy}
                          onClick={() => void handleCopy(item)}
                          title="复制"
                          aria-label={`复制 ${item.name}`}
                          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px] disabled:opacity-50"
                        >
                          <Icon name="copy" className="h-4 w-4" />
                        </button>
                      ) : null}
                      {canTrash ? (
                        <button
                          type="button"
                          disabled={rowBusy}
                          onClick={() => setDialog({ kind: 'trash', item })}
                          title="移至回收站"
                          aria-label={`移至回收站 ${item.name}`}
                          className="md-btn-text flex h-8 w-8 items-center justify-center rounded-[8px] disabled:opacity-50"
                          style={{ color: 'var(--rx-red-11)' }}
                        >
                          <Icon name="trash-2" className="h-4 w-4" />
                        </button>
                      ) : null}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      ) : null}

      {nextPageToken ? (
        <div className="flex justify-center">
          <button
            type="button"
            disabled={loadingFiles}
            onClick={loadMore}
            className="md-btn-tonal md-ripple rounded-[10px] px-4 py-2 text-[12px] font-semibold disabled:opacity-50"
          >
            {loadingFiles ? '加载中...' : '加载更多'}
          </button>
        </div>
      ) : null}

      {dialog?.kind === 'new-folder' ? (
        <NewFolderDriveDialog
          connId={activeConnectionId}
          parentId={currentParentId}
          onClose={() => setDialog(null)}
          onDone={handleDialogSuccess}
        />
      ) : null}
      {dialog?.kind === 'rename' ? (
        <RenameDriveDialog
          connId={activeConnectionId}
          item={dialog.item}
          onClose={() => setDialog(null)}
          onDone={handleDialogSuccess}
        />
      ) : null}
      {dialog?.kind === 'trash' ? (
        <TrashDriveDialog
          connId={activeConnectionId}
          item={dialog.item}
          providerName={activeProvider.display_name}
          onClose={() => setDialog(null)}
          onDone={handleDialogSuccess}
        />
      ) : null}
      {dialog?.kind === 'disconnect' ? (
        <DisconnectDriveDialog
          conn={usableConn}
          providerName={activeProvider.display_name}
          isGoogle={isGoogleDrive}
          onClose={() => setDialog(null)}
          onDone={handleDisconnectDone}
        />
      ) : null}
      {dialog?.kind === 'picker-manual' ? (
        <ManualPickerDialog
          connId={activeConnectionId}
          message={dialog.message}
          onClose={() => setDialog(null)}
          onDone={handleDialogSuccess}
        />
      ) : null}
      {providerPickerOpen ? (
        <ProviderPickerDialog
          providers={providers}
          busyKey={busyProviderKey}
          onConnect={(provider) => void handleConnect(provider)}
          onWebDAV={() => {
            setProviderPickerOpen(false);
            setWebdavOpen(true);
          }}
          onClose={() => setProviderPickerOpen(false)}
        />
      ) : null}
      {webdavOpen ? (
        <WebDAVConnectDialog onClose={() => setWebdavOpen(false)} onDone={handleWebDAVConnected} />
      ) : null}
    </div>
  );
}
