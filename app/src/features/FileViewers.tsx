import { useCallback, useEffect, useRef, useState } from 'react';
import { FlipHorizontal, RotateCw, Square, Undo2 } from 'lucide-react';
import { requestData, requestRaw } from '../lib/api';
import { useApp } from '../lib/store';
import { useAction, useResource } from '../lib/resources';
import type { FileItem } from '../lib/types';
import { Popup, Readout, Notice } from '../components/ui/Common';
import Select from '../components/ui/Select';
import { fileToolsMessages } from './fileToolsLocale';

interface Props {
  file: FileItem;
}
const url = (f: FileItem) => '/api/v1/files/' + encodeURIComponent(f.id);

interface Book {
  title: string;
  author: string;
  chapters: { title: string; text: string }[];
}
export function Ebook({ file }: Props) {
  const locale = useApp().state.locale;
  const t = fileToolsMessages[locale].viewer.ebook;
  const source = useResource(useCallback(() => requestData<Book>(url(file) + '/ebook'), [file]));
  const [index, show] = useState(0);
  return (
    <Popup title={source.data?.title || file.name}>
      <Readout source={source}>
        {(book) => {
          if (!book.chapters.length)
            return (
              <div role="status" className="mp-empty">
                {t.empty}
              </div>
            );
          const current = Math.min(index, book.chapters.length - 1);
          return (
            <>
              {book.author && <div className="mp-sub">{book.author}</div>}
              <Select
                label={t.chapters}
                value={String(current)}
                options={Object.fromEntries(
                  book.chapters.map((c, i) => [
                    i,
                    i + 1 + ' / ' + (c.title || t.chapterFallback(i + 1)),
                  ]),
                )}
                onChange={(v) => show(Number(v))}
              />
              <article
                className="mp-book whitespace-pre-wrap break-words max-h-[58dvh] overflow-auto text-[16px] leading-loose"
                key={current}
                tabIndex={0}
              >
                {book.chapters[current].text}
              </article>
              <div className="mp-split">
                <button className="mp-tonal" disabled={!current} onClick={() => show(current - 1)}>
                  {t.previous}
                </button>
                <small>
                  {current + 1} / {book.chapters.length}
                </small>
                <button
                  className="mp-tonal"
                  disabled={current + 1 >= book.chapters.length}
                  onClick={() => show(current + 1)}
                >
                  {t.next}
                </button>
              </div>
            </>
          );
        }}
      </Readout>
    </Popup>
  );
}

async function readFile(file: FileItem, max: number, tooLarge: string) {
  const res = await requestRaw<Response>(url(file) + '/preview', { stream: true });
  if (Number(res.headers.get('Content-Length')) > max) {
    await res.body?.cancel();
    throw Error(tooLarge);
  }
  return res;
}

export function ImageEditor({ file }: Props) {
  const a = useAction();
  const { state, refreshFiles, refreshUser, closeModal } = useApp();
  const t = fileToolsMessages[state.locale].viewer.image;
  const canvas = useRef<HTMLCanvasElement>(null);
  const [rotation, rotate] = useState(0);
  const [flip, mirror] = useState(false);
  const [crop, square] = useState(false);
  const changed = Boolean(rotation || flip || crop);
  const source = useResource(
    useCallback(async () => {
      const res = await readFile(file, 32 << 20, t.tooLarge);
      return createImageBitmap(await res.blob());
    }, [file, t.tooLarge]),
  );
  const pic = source.data;
  useEffect(() => {
    if (!pic || !canvas.current) return;
    const { width, height } = pic;
    const w = crop ? Math.min(width, height) : width;
    const h = crop ? w : height;
    const out = canvas.current;
    out.width = rotation % 2 ? h : w;
    out.height = rotation % 2 ? w : h;
    const c = out.getContext('2d');
    if (!c) return;
    c.translate(out.width / 2, out.height / 2);
    c.scale(flip ? -1 : 1, 1);
    c.rotate((rotation * Math.PI) / 2);
    c.drawImage(pic, (width - w) / 2, (height - h) / 2, w, h, -w / 2, -h / 2, w, h);
  }, [pic, crop, rotation, flip]);
  useEffect(() => () => pic?.close(), [pic]);
  return (
    <Popup title={t.title}>
      <Readout source={source}>
        {() => (
          <>
            <canvas
              ref={canvas}
              className="mp-image-editor max-h-[48dvh] max-w-full justify-self-center object-contain"
              aria-label={file.name}
            />
            <div className="mp-row !gap-1">
              <button
                className="mp-text"
                disabled={a.busy}
                onClick={() => rotate((rotation + 1) % 4)}
              >
                <RotateCw size={16} />
                {t.rotate}
              </button>
              <button
                className={flip ? 'mp-tonal' : 'mp-text'}
                disabled={a.busy}
                aria-pressed={flip}
                onClick={() => mirror(!flip)}
              >
                <FlipHorizontal size={16} />
                {t.flip}
              </button>
              {pic?.width !== pic?.height && (
                <button
                  className={crop ? 'mp-tonal' : 'mp-text'}
                  disabled={a.busy}
                  aria-pressed={crop}
                  onClick={() => square(!crop)}
                >
                  <Square size={16} />
                  {t.cropSquare}
                </button>
              )}
              <button
                className="mp-text"
                disabled={a.busy || !changed}
                onClick={() => {
                  rotate(0);
                  square(false);
                  mirror(false);
                }}
              >
                <Undo2 size={16} />
                {t.reset}
              </button>
            </div>
            <Notice error={a.error} />
            <div className="mp-end">
              <button
                className="mp-button"
                disabled={a.busy || !changed || file.locked}
                onClick={() =>
                  void a.run(async () => {
                    const target = canvas.current;
                    if (!target) throw Error(t.reopen);
                    const type = /\.png$/i.test(file.name) ? 'image/png' : 'image/jpeg';
                    const part = await new Promise<Blob | null>((resolve) =>
                      target.toBlob(resolve, type, 0.94),
                    );
                    if (!part) throw Error(t.exportFailed);
                    await requestData(url(file) + '/image', {
                      method: 'POST',
                      rawBody: part,
                      headers: {
                        'If-Match': file.version != null ? String(file.version) : file.etag || '',
                      },
                    });
                    closeModal();
                    await Promise.all([refreshFiles(), refreshUser()]);
                  }, t.saved)
                }
              >
                {t.save}
              </button>
            </div>
          </>
        )}
      </Readout>
    </Popup>
  );
}

type Point = [number, number, number];
interface ModelMessages {
  invalidVertex: string;
  tooLarge: string;
  noGeometry: string;
}
function parseObj(text: string, messages: ModelMessages) {
  const points: Point[] = [];
  const edges: [number, number][] = [];
  const low = [Infinity, Infinity, Infinity],
    high = [-Infinity, -Infinity, -Infinity];
  for (const raw of text.split(/\r?\n/)) {
    const [kind, ...args] = raw.split('#', 1)[0].trim().split(/\s+/);
    if (kind === 'v') {
      const xyz = args.slice(0, 3).map(Number);
      if (xyz.length !== 3 || !xyz.every(Number.isFinite)) throw Error(messages.invalidVertex);
      xyz.forEach((n, i) => {
        low[i] = Math.min(n, low[i]);
        high[i] = Math.max(n, high[i]);
      });
      points.push([xyz[0], xyz[1], xyz[2]]);
    } else if (kind === 'f' || kind === 'l') {
      const path = args.map((v) => {
        const index = Number(v.split('/', 1)[0]);
        return index < 0 ? points.length + index : index - 1;
      });
      if (kind === 'f') path.push(path[0]);
      for (let i = 1; i < path.length; i++) edges.push([path[i - 1], path[i]]);
    }
    if (points.length > 50000 || edges.length > 120000) throw Error(messages.tooLarge);
  }
  if (!edges.length || edges.some(([a, b]) => !points[a] || !points[b]))
    throw Error(messages.noGeometry);
  const span = Math.max(...high.map((x, i) => x - low[i])) || 1;
  for (const p of points) for (let i = 0; i < 3; i++) p[i] = (p[i] - (high[i] + low[i]) / 2) / span;
  return { points, edges };
}

export function ModelViewer({ file }: Props) {
  const locale = useApp().state.locale;
  const t = fileToolsMessages[locale].viewer.model;
  const source = useResource(
    useCallback(
      async () => parseObj(await (await readFile(file, 8 << 20, t.tooLarge)).text(), t),
      [file, t],
    ),
  );
  const canvas = useRef<HTMLCanvasElement>(null);
  const [yaw, turn] = useState(25);
  const [pitch, tilt] = useState(20);
  const [zoom, scale] = useState(100);
  const model = source.data;
  useEffect(() => {
    const el = canvas.current;
    const g = el?.getContext('2d');
    if (!el || !g || !model) return;
    const a = (yaw * Math.PI) / 180,
      b = (pitch * Math.PI) / 180;
    const xy = model.points.map(([x, y, z]) => {
      const u = x * Math.cos(a) - z * Math.sin(a);
      const v = y * Math.cos(b) - (x * Math.sin(a) + z * Math.cos(a)) * Math.sin(b);
      return [el.width / 2 + u * zoom * 4, el.height / 2 - v * zoom * 4];
    });
    g.clearRect(0, 0, el.width, el.height);
    g.lineWidth = 1.5;
    g.strokeStyle = getComputedStyle(el).color;
    g.beginPath();
    for (const [i, j] of model.edges) {
      g.moveTo(xy[i][0], xy[i][1]);
      g.lineTo(xy[j][0], xy[j][1]);
    }
    g.stroke();
  }, [model, yaw, pitch, zoom]);
  return (
    <Popup title={file.name}>
      <Readout source={source}>
        {(m) => (
          <>
            <canvas
              ref={canvas}
              className="mp-obj w-full max-h-[50dvh] object-contain"
              width={960}
              height={720}
              aria-label={t.aria}
            />
            <small>{t.vertices(m.points.length)}</small>
            <label className="grid grid-cols-[4rem_1fr]">
              {t.rotate}
              <input
                type="range"
                min={-180}
                max={180}
                value={yaw}
                onChange={(e) => turn(Number(e.target.value))}
              />
            </label>
            <label className="grid grid-cols-[4rem_1fr]">
              {t.pitch}
              <input
                type="range"
                min={-90}
                max={90}
                value={pitch}
                onChange={(e) => tilt(Number(e.target.value))}
              />
            </label>
            <label className="grid grid-cols-[4rem_1fr]">
              {t.zoom}
              <input
                type="range"
                min={25}
                max={300}
                value={zoom}
                onChange={(e) => scale(Number(e.target.value))}
              />
            </label>
          </>
        )}
      </Readout>
    </Popup>
  );
}
