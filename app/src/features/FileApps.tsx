import { useCallback, useEffect, useRef, useState } from 'react';
import { Archive, BookOpen, Box, FilePenLine, Folder, ImagePlus, PackageOpen } from 'lucide-react';
import { api, requestData } from '../lib/api';
import { bytes, useAction, useResource, value } from '../lib/resources';
import { useApp } from '../lib/store';
import type { FileItem } from '../lib/types';
import { Notice, Popup, Readout } from '../components/ui/Common';
import Select from '../components/ui/Select';
import FolderPicker from '../components/files/FolderPicker';
import { Ebook, ImageEditor, ModelViewer } from './FileViewers';
import './file-apps.css';

type Item = Pick<FileItem, 'id' | 'name'>;
type FileProps = { file: FileItem };
type ArchiveEntry = { path: string; folder: boolean; size_bytes: string };
type ArchiveContents = { entries: ArchiveEntry[]; total_bytes: string };

const filePath = (file: Item) => '/api/v1/files/' + encodeURIComponent(file.id);
export function isZip(file: FileItem) {
  return file.type !== 'folder' && /\.zip$/i.test(file.name);
}

export function ArchiveDialog({
  files,
  extract = false,
}: {
  files: FileItem[];
  extract?: boolean;
}) {
  const { state, set, refreshJobs, goNav, closeModal } = useApp();
  const a = useAction();
  const first = files[0];
  const en = state.locale === 'en-US';
  const title = extract
    ? en
      ? 'Extract archive'
      : '在线解压'
    : en
      ? 'Create archive'
      : '在线压缩';
  const policyLabel = en ? 'Storage policy' : '存储策略';
  const name =
    files.length > 1
      ? extract
        ? '解压文件'
        : '归档'
      : extract
        ? first.name.slice(0, -4)
        : first.name;
  const [target, setTarget] = useState(
    (files.length === 1 ? first.parentId : state.currentFolderId) || 'root',
  );
  return (
    <Popup title={title}>
      <form
        className="mp-stack"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          void a.run(
            async () => {
              await requestData<{ job_id: string }>(
                '/api/v1/files/' + (extract ? 'extract' : 'compress'),
                {
                  method: 'POST',
                  body: {
                    node_ids: files.map((file) => file.id),
                    name: value(data, 'name'),
                    parent_id: target,
                    policy_id: value(data, 'policy'),
                  },
                },
              );
              set('selectedIds', new Set<string>());
              set('taskFilter', 'all');
              closeModal();
              goNav('tasks');
              await refreshJobs();
            },
            en ? 'Added to tasks' : '已加入任务中心',
          );
        }}
      >
        <div className="mp-row">
          {extract ? <PackageOpen size={18} /> : <Archive size={18} />}
          <span className="min-w-0 flex-1 select-text [overflow-wrap:anywhere]">{first.name}</span>
          {files.length > 1 && (
            <small>{en ? 'Items: ' + files.length : '共 ' + files.length + ' 项'}</small>
          )}
        </div>
        <label className="mp-field">
          {extract ? (en ? 'New folder name' : '新文件夹名称') : en ? 'Archive name' : '压缩包名称'}
          <input
            name="name"
            required
            autoFocus
            defaultValue={extract ? name : name + '.zip'}
            onFocus={(e) => e.currentTarget.select()}
            maxLength={255}
          />
        </label>
        <div className="mp-field">
          {en ? 'Save to' : '保存到'}
          <FolderPicker value={target} onChange={setTarget} disabled={a.busy} />
        </div>
        <label className="mp-field">
          {policyLabel}
          <Select
            name="policy"
            label={policyLabel}
            defaultValue=""
            options={{
              '': en ? 'Automatic' : '自动选择',
              ...Object.fromEntries(
                state.policies.filter((p) => p.enabled && p.id).map((p) => [p.id, p.label]),
              ),
            }}
          />
        </label>
        <Notice error={a.error} />
        <div className="mp-end">
          <button type="button" className="mp-text" onClick={closeModal}>
            {en ? 'Cancel' : '取消'}
          </button>
          <button className="mp-button" disabled={a.busy}>
            {extract ? (en ? 'Extract' : '解压') : en ? 'Compress' : '压缩'}
          </button>
        </div>
      </form>
    </Popup>
  );
}

function ArchivePreview({ file }: FileProps) {
  const { openModal, state } = useApp();
  const en = state.locale === 'en-US';
  const [query, search] = useState('');
  const source = useResource(
    useCallback(() => requestData<ArchiveContents>(filePath(file) + '/archive'), [file]),
  );
  return (
    <Popup title={en ? 'Archive contents' : '压缩包内容'}>
      <div className="select-text font-semibold [overflow-wrap:anywhere]">{file.name}</div>
      <Readout source={source}>
        {(data) => {
          const matches = data.entries.filter((e) =>
            e.path.toLowerCase().includes(query.trim().toLowerCase()),
          );
          return (
            <>
              {data.entries.length > 8 && (
                <input
                  type="search"
                  className="mp-input"
                  aria-label={en ? 'Search archive' : '查找压缩包内容'}
                  placeholder={en ? 'Find files or folders' : '查找文件或文件夹'}
                  value={query}
                  onChange={(e) => search(e.target.value)}
                />
              )}
              <ul className="max-h-[44dvh] overflow-auto">
                {matches.map((e) => (
                  <li key={e.path} className="mp-line flex items-start gap-3 py-2">
                    {e.folder && <Folder size={16} className="mt-0.5 shrink-0" />}
                    <span className="min-w-0 flex-1 select-text [overflow-wrap:anywhere]">
                      {e.path}
                    </span>
                    {!e.folder && (
                      <small className="shrink-0 tabular-nums">{bytes(e.size_bytes)}</small>
                    )}
                  </li>
                ))}
                {!matches.length && (
                  <li className="mp-empty">
                    {query
                      ? en
                        ? 'No matches'
                        : '没有匹配项'
                      : en
                        ? 'Empty archive'
                        : '压缩包为空'}
                  </li>
                )}
              </ul>
              <div className="mp-split">
                <small>
                  {en
                    ? `Items: ${data.entries.length} / Extracted: ${bytes(data.total_bytes)}`
                    : `共 ${data.entries.length} 项 / 解压后 ${bytes(data.total_bytes)}`}
                </small>
                <button
                  className="mp-button"
                  onClick={() => openModal(<ArchiveDialog files={[file]} extract />)}
                >
                  {en ? 'Extract to…' : '解压到…'}
                </button>
              </div>
            </>
          );
        }}
      </Readout>
    </Popup>
  );
}

type OfficeOptions = { enabled: boolean; host: string; can_write: boolean; can_view: boolean };
type OfficeSession = { action_url: string; access_token: string; access_token_ttl: number };

function OfficeFrame({ session, file }: { session: OfficeSession; file: Item }) {
  const form = useRef<HTMLFormElement>(null);
  const posted = useRef(false);
  const { refreshFiles, refreshUser, state } = useApp();
  useEffect(() => {
    if (!posted.current) {
      form.current?.submit();
      posted.current = true;
    }
    return () => {
      void refreshFiles();
      void refreshUser();
    };
  }, [refreshFiles, refreshUser]);
  return (
    <Popup title={file.name}>
      <form hidden ref={form} method="post" target="meowpan-office" action={session.action_url}>
        <input name="access_token" type="hidden" value={session.access_token} />
        <input name="access_token_ttl" type="hidden" value={session.access_token_ttl} />
      </form>
      <iframe
        name="meowpan-office"
        title={state.locale === 'en-US' ? 'Office Online' : '在线 Office'}
        className="mp-office-frame"
        referrerPolicy="no-referrer"
        allow="clipboard-read; clipboard-write; fullscreen"
        sandbox="allow-scripts allow-same-origin allow-forms allow-downloads allow-popups allow-modals"
      />
    </Popup>
  );
}

function OfficeLaunch({ file, options }: { file: Item; options: OfficeOptions }) {
  const { openModal, state } = useApp();
  const en = state.locale === 'en-US';
  const a = useAction();
  function launch(mode: 'view' | 'edit') {
    void a.run(async () => {
      const session = await requestData<OfficeSession>(filePath(file) + '/office', {
        method: 'POST',
        body: { mode },
      });
      openModal(<OfficeFrame file={file} session={session} />);
    }, '');
  }
  return (
    <Popup title={en ? 'Office Online' : '在线 Office'}>
      <div>
        {en ? 'Allow ' : '允许 '}
        <strong>{options.host}</strong>
        {en ? ` to open “${file.name}”?` : ` 打开「${file.name}」？`}
      </div>
      <Notice error={a.error} />
      <div className="mp-end">
        {options.can_view && (
          <button
            className={options.can_write ? 'mp-tonal' : 'mp-button'}
            disabled={a.busy}
            onClick={() => launch('view')}
          >
            {en ? 'Open read-only' : '只读打开'}
          </button>
        )}
        {options.can_write && (
          <button className="mp-button" disabled={a.busy} onClick={() => launch('edit')}>
            {en ? 'Edit together' : '协作编辑'}
          </button>
        )}
      </div>
    </Popup>
  );
}

const officeFile = /\.(docx?|xlsx?|pptx?|odt|ods|odp|rtf)$/i;
export function OfficeButton({ file }: { file: Item }) {
  return officeFile.test(file.name) ? <OfficeEntry key={file.id} file={file} /> : null;
}
function OfficeEntry({ file }: { file: Item }) {
  const { openModal, state } = useApp();
  const path = filePath(file) + '/office';
  const option = useResource(useCallback(() => requestData<OfficeOptions>(path), [path]));
  const options = option.data;
  return options?.enabled ? (
    <button
      type="button"
      className="mp-tonal"
      onClick={() => openModal(<OfficeLaunch file={file} options={options} />)}
    >
      <FilePenLine size={16} />
      {state.locale === 'en-US' ? 'Office Online' : '在线 Office'}
    </button>
  ) : null;
}

interface Metadata {
  format: string;
  width?: number;
  height?: number;
  duration_seconds?: number;
  codec?: string;
  sample_rate?: number;
  channels?: number;
}

function duration(seconds: number) {
  const t = Math.round(seconds);
  return [Math.floor(t / 3600), Math.floor((t % 3600) / 60), t % 60]
    .slice(t >= 3600 ? 0 : 1)
    .map((n) => String(n).padStart(2, '0'))
    .join(':');
}
function Media({ file }: FileProps) {
  const { openModal } = useApp();
  const path = filePath(file) + '/media';
  const info = useResource(useCallback(() => requestData<Metadata>(path), [path]));
  const [playback, setPlayback] = useState<Partial<Metadata>>({});
  const meta = { ...playback, ...info.data };
  const detail = [
    meta.format?.toUpperCase(),
    meta.width && meta.height ? meta.width + ' × ' + meta.height : null,
    meta.duration_seconds != null ? duration(meta.duration_seconds) : null,
    meta.codec,
    meta.sample_rate ? meta.sample_rate / 1000 + ' kHz' : null,
    meta.channels ? meta.channels + ' 声道' : null,
  ].filter(Boolean);
  const edit = info.data && /\.(png|jpe?g)$/i.test(file.name) && !file.locked;
  return (
    <div className="mp-stack !gap-2">
      {file.type === 'video' &&
        (info.error || (info.data && info.data.duration_seconds == null)) && (
          <video
            hidden
            preload="metadata"
            crossOrigin="use-credentials"
            src={api.files.previewUrl(file.id)}
            onLoadedMetadata={(e) => {
              const v = e.currentTarget;
              setPlayback({
                duration_seconds: Number.isFinite(v.duration) ? v.duration : undefined,
                width: v.videoWidth,
                height: v.videoHeight,
              });
            }}
          />
        )}
      {detail.length > 0 && <div className="mp-sub tabular-nums">{detail.join(' / ')}</div>}
      {edit && (
        <button
          className="mp-tonal justify-self-start"
          type="button"
          onClick={() => openModal(<ImageEditor file={file} />)}
        >
          <ImagePlus size={16} />
          编辑图片
        </button>
      )}
    </div>
  );
}

export default function FileApps({ file }: FileProps) {
  const { openModal, state } = useApp();
  const en = state.locale === 'en-US';
  if (file.type === 'folder') return null;
  if (isZip(file))
    return (
      <div className="mp-archive-actions">
        <button
          className="md-btn-filled"
          data-action="preview"
          data-id={file.id}
          title={en ? 'Preview ZIP' : '预览压缩包'}
          type="button"
          onClick={() => openModal(<ArchivePreview file={file} />)}
        >
          <Archive size={16} aria-hidden="true" />
          {en ? 'View contents' : '查看内容'}
        </button>
        <button
          className="md-btn-tonal"
          type="button"
          onClick={() => openModal(<ArchiveDialog files={[file]} extract />)}
        >
          <PackageOpen size={16} aria-hidden="true" />
          {en ? 'Extract to…' : '解压到…'}
        </button>
      </div>
    );
  if (/\.epub$/i.test(file.name))
    return (
      <button className="mp-tonal" type="button" onClick={() => openModal(<Ebook file={file} />)}>
        <BookOpen size={16} />
        {en ? 'Read book' : '阅读电子书'}
      </button>
    );
  if (/\.obj$/i.test(file.name) && file.size <= 8 * 1024 * 1024)
    return (
      <button
        type="button"
        className="mp-tonal"
        onClick={() => openModal(<ModelViewer file={file} />)}
      >
        <Box size={16} />
        {en ? 'View 3D model' : '预览 3D 模型'}
      </button>
    );
  if (officeFile.test(file.name))
    return state.features.download_enabled ? <OfficeButton key={file.etag} file={file} /> : null;
  if (file.type === 'image' || file.type === 'video')
    return <Media key={file.id + file.version} file={file} />;
  return null;
}
