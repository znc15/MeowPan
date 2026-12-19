import { useCallback, useEffect, useRef, useState } from 'react';
import { FlipHorizontal, RotateCw, Square, Undo2 } from 'lucide-react';
import { requestData, requestRaw } from '../lib/api';
import { useApp } from '../lib/store';
import { useAction, useResource } from '../lib/resources';
import type { FileItem } from '../lib/types';
import { Popup, Readout, Notice } from '../components/ui/Common';
import Select from '../components/ui/Select';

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
  const source = useResource(useCallback(() => requestData<Book>(url(file) + '/ebook'), [file]));
  const [index, show] = useState(0);
  return (
    <Popup title={source.data?.title || file.name}>
      <Readout source={source}>
        {(book) => (
          <>
            {book.author && <div className="mp-sub">{book.author}</div>}
            <Select
              label="章节"
              value={String(index)}
              options={Object.fromEntries(
                book.chapters.map((c, i) => [
                  i,
                  i + 1 + ' / ' + (c.title || '第 ' + (i + 1) + ' 章'),
                ]),
              )}
              onChange={(v) => show(Number(v))}
            />
            <article
              className="mp-book whitespace-pre-wrap break-words max-h-[58dvh] overflow-auto text-[16px] leading-loose"
              key={index}
              tabIndex={0}
            >
              {book.chapters[index].text}
            </article>
            <div className="mp-split">
              <button className="mp-tonal" disabled={!index} onClick={() => show(index - 1)}>
                上一章
              </button>
              <small>
                {index + 1} / {book.chapters.length}
              </small>
              <button
                className="mp-tonal"
                disabled={index + 1 >= book.chapters.length}
                onClick={() => show(index + 1)}
              >
                下一章
              </button>
            </div>
          </>
        )}
      </Readout>
    </Popup>
  );
}

async function readFile(file: FileItem, max: number) {
  const res = await requestRaw<Response>(url(file) + '/preview', { stream: true });
  if (Number(res.headers.get('Content-Length')) > max) {
    await res.body?.cancel();
    throw Error('文件过大，请下载后打开');
  }
  return res;
}

export function ImageEditor({ file }: Props) {
  const a = useAction();
  const { refreshFiles, refreshUser, closeModal } = useApp();
  const canvas = useRef<HTMLCanvasElement>(null);
  const [rotation, rotate] = useState(0);
  const [flip, mirror] = useState(false);
  const [crop, square] = useState(false);
  const changed = Boolean(rotation || flip || crop);
  const source = useResource(
    useCallback(async () => {
      const res = await readFile(file, 32 << 20);
      return createImageBitmap(await res.blob());
    }, [file]),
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
    <Popup title="编辑图片">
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
                旋转
              </button>
              <button
                className={flip ? 'mp-tonal' : 'mp-text'}
                disabled={a.busy}
                aria-pressed={flip}
                onClick={() => mirror(!flip)}
              >
                <FlipHorizontal size={16} />
                镜像
              </button>
              {pic?.width !== pic?.height && (
                <button
                  className={crop ? 'mp-tonal' : 'mp-text'}
                  disabled={a.busy}
                  aria-pressed={crop}
                  onClick={() => square(!crop)}
                >
                  <Square size={16} />
                  裁方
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
                重置
              </button>
            </div>
            <Notice error={a.error} />
            <div className="mp-end">
              <button
                className="mp-button"
                disabled={a.busy || !changed}
                onClick={() =>
                  void a.run(async () => {
                    const target = canvas.current;
                    if (!target) throw Error('请重新打开图片');
                    const type = /\.png$/i.test(file.name) ? 'image/png' : 'image/jpeg';
                    const part = await new Promise<Blob | null>((resolve) =>
                      target.toBlob(resolve, type, 0.94),
                    );
                    if (!part) throw Error('导出图片失败');
                    await requestData(url(file) + '/image', {
                      method: 'POST',
                      rawBody: part,
                      headers: { 'If-Match': file.etag || String(file.version) },
                    });
                    closeModal();
                    await Promise.all([refreshFiles(), refreshUser()]);
                  }, '已保存新版本')
                }
              >
                保存为新版本
              </button>
            </div>
          </>
        )}
      </Readout>
    </Popup>
  );
}

type Point = [number, number, number];
function parseObj(text: string) {
  const points: Point[] = [];
  const edges: [number, number][] = [];
  const low = [Infinity, Infinity, Infinity],
    high = [-Infinity, -Infinity, -Infinity];
  for (const raw of text.split(/\r?\n/)) {
    const [kind, ...args] = raw.split('#', 1)[0].trim().split(/\s+/);
    if (kind === 'v') {
      const xyz = args.slice(0, 3).map(Number);
      if (xyz.length !== 3 || !xyz.every(Number.isFinite)) throw Error('模型顶点无效');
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
    if (points.length > 50000 || edges.length > 120000) throw Error('模型过大，请下载后打开');
  }
  if (!edges.length || edges.some(([a, b]) => !points[a] || !points[b]))
    throw Error('未找到可显示的 OBJ 线条或面');
  const span = Math.max(...high.map((x, i) => x - low[i])) || 1;
  for (const p of points) for (let i = 0; i < 3; i++) p[i] = (p[i] - (high[i] + low[i]) / 2) / span;
  return { points, edges };
}

export function ModelViewer({ file }: Props) {
  const source = useResource(
    useCallback(async () => parseObj(await (await readFile(file, 8 << 20)).text()), [file]),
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
              aria-label="OBJ 线框模型"
            />
            <small>{m.points.length} 个顶点</small>
            <label className="grid grid-cols-[4rem_1fr]">
              旋转
              <input
                type="range"
                min={-180}
                max={180}
                value={yaw}
                onChange={(e) => turn(Number(e.target.value))}
              />
            </label>
            <label className="grid grid-cols-[4rem_1fr]">
              俯仰
              <input
                type="range"
                min={-90}
                max={90}
                value={pitch}
                onChange={(e) => tilt(Number(e.target.value))}
              />
            </label>
            <label className="grid grid-cols-[4rem_1fr]">
              缩放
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
