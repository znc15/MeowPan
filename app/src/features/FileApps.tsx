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
import { fileToolsMessages, localizedApiText } from './fileToolsLocale';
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
  const t = fileToolsMessages[state.locale].apps.archive;
  const a = useAction();
  const first = files[0];
  const title = extract ? t.extractTitle : t.createTitle;
  const name =
    files.length > 1
      ? extract
        ? t.defaultExtractName
        : t.defaultArchiveName
      : extract
        ? first.name.length > 4
          ? first.name.slice(0, -4)
          : t.defaultExtractName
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
          void a.run(async () => {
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
          }, t.submitted);
        }}
      >
        <div className="mp-row">
          {extract ? <PackageOpen size={18} /> : <Archive size={18} />}
          <span className="min-w-0 flex-1 select-text [overflow-wrap:anywhere]">{first.name}</span>
          {files.length > 1 && <small>{t.items(files.length)}</small>}
        </div>
        <label className="mp-field">
          {extract ? t.folderName : t.archiveName}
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
          {t.saveTo}
          <FolderPicker value={target} onChange={setTarget} disabled={a.busy} />
        </div>
        <label className="mp-field">
          {t.policy}
          <Select
            name="policy"
            label={t.policy}
            defaultValue=""
            options={{
              '': t.automatic,
              ...Object.fromEntries(
                state.policies.filter((p) => p.enabled && p.id).map((p) => [p.id, p.label]),
              ),
            }}
          />
        </label>
        <Notice error={a.error} />
        <div className="mp-end">
          <button type="button" className="mp-text" onClick={closeModal}>
            {t.cancel}
          </button>
          <button className="mp-button" disabled={a.busy}>
            {extract ? t.extract : t.compress}
          </button>
        </div>
      </form>
    </Popup>
  );
}

function ArchivePreview({ file }: FileProps) {
  const { openModal, state } = useApp();
  const locale = state.locale;
  const t = fileToolsMessages[locale].apps.archive;
  const [query, search] = useState('');
  const source = useResource(
    useCallback(() => requestData<ArchiveContents>(filePath(file) + '/archive'), [file]),
  );
  return (
    <Popup title={t.previewTitle}>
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
                  aria-label={t.searchLabel}
                  placeholder={t.searchPlaceholder}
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
                      <small className="shrink-0 tabular-nums">{bytes(e.size_bytes, locale)}</small>
                    )}
                  </li>
                ))}
                {!matches.length && <li className="mp-empty">{query ? t.noMatches : t.empty}</li>}
              </ul>
              <div className="mp-split">
                <small>{t.summary(data.entries.length, bytes(data.total_bytes, locale))}</small>
                <button
                  className="mp-button"
                  onClick={() => openModal(<ArchiveDialog files={[file]} extract />)}
                >
                  {t.extractTo}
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
        title={fileToolsMessages[state.locale].apps.office.title}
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
  const t = fileToolsMessages[state.locale].apps.office;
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
    <Popup title={t.title}>
      <div>
        {t.allowBefore}
        <strong className="break-all">{options.host}</strong>
        {t.allowAfter(file.name)}
      </div>
      <Notice error={a.error} />
      <div className="mp-end">
        {options.can_view && (
          <button
            className={options.can_write ? 'mp-tonal' : 'mp-button'}
            disabled={a.busy}
            onClick={() => launch('view')}
          >
            {t.readOnly}
          </button>
        )}
        {options.can_write && (
          <button className="mp-button" disabled={a.busy} onClick={() => launch('edit')}>
            {t.edit}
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
      {fileToolsMessages[state.locale].apps.actions.office}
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
  const { openModal, state } = useApp();
  const locale = state.locale;
  const t = fileToolsMessages[locale].apps.media;
  const path = filePath(file) + '/media';
  const info = useResource(useCallback(() => requestData<Metadata>(path), [path]));
  const [playback, setPlayback] = useState<Partial<Metadata>>({});
  const meta = { ...playback, ...info.data };
  const errorDetail = info.error ? localizedApiText(locale, info.error, '') : '';
  const detail = [
    meta.format?.toUpperCase(),
    meta.width && meta.height ? meta.width + ' × ' + meta.height : null,
    meta.duration_seconds != null ? duration(meta.duration_seconds) : null,
    meta.codec,
    meta.sample_rate ? meta.sample_rate / 1000 + ' kHz' : null,
    meta.channels ? t.channels(meta.channels) : null,
  ].filter(Boolean);
  const edit = file.type === 'image' && /\.(png|jpe?g)$/i.test(file.name) && !file.locked;
  return (
    <div className="mp-stack !gap-2">
      {file.type === 'video' &&
        (info.error || (info.data && info.data.duration_seconds == null)) && (
          <video
            hidden
            muted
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
      {info.error && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-[12px] md-text-variant">
          <span className="min-w-0 break-words">
            {t.loadError}
            {errorDetail && <span className="block break-words">{errorDetail}</span>}
          </span>
          <button
            type="button"
            className="md-btn-text rounded-lg px-2 py-1 text-[12px] font-semibold whitespace-nowrap"
            onClick={info.reload}
          >
            {fileToolsMessages[locale].common.retry}
          </button>
        </div>
      )}
      {edit && (
        <button
          className="mp-tonal justify-self-start"
          type="button"
          onClick={() => openModal(<ImageEditor file={file} />)}
        >
          <ImagePlus size={16} />
          {t.editImage}
        </button>
      )}
    </div>
  );
}

export default function FileApps({ file }: FileProps) {
  const { openModal, state } = useApp();
  const t = fileToolsMessages[state.locale].apps;
  if (file.type === 'folder') return null;
  if (isZip(file))
    return (
      <div className="mp-archive-actions">
        <button
          className="md-btn-filled"
          data-action="preview"
          data-id={file.id}
          title={t.actions.previewZip}
          type="button"
          onClick={() => openModal(<ArchivePreview file={file} />)}
        >
          <Archive size={16} aria-hidden="true" />
          {t.actions.viewZip}
        </button>
        <button
          className="md-btn-tonal"
          type="button"
          onClick={() => openModal(<ArchiveDialog files={[file]} extract />)}
        >
          <PackageOpen size={16} aria-hidden="true" />
          {t.actions.extractTo}
        </button>
      </div>
    );
  if (/\.epub$/i.test(file.name))
    return (
      <button className="mp-tonal" type="button" onClick={() => openModal(<Ebook file={file} />)}>
        <BookOpen size={16} />
        {t.actions.readBook}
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
        {t.actions.viewModel}
      </button>
    );
  if (officeFile.test(file.name)) return <OfficeButton key={file.etag} file={file} />;
  if (file.type === 'image' || file.type === 'video')
    return <Media key={file.id + file.version} file={file} />;
  return null;
}
