import { useLayoutEffect, useRef, useState } from 'react';
import { Maximize, Minus, Plus, RotateCw, Undo2 } from 'lucide-react';
import type { FileItem } from '../../lib/types';
import { useApp } from '../../lib/store';
import Spinner from '../ui/Spinner';
import { isNonChineseLocale } from '../../lib/appearance';

type Props = { file: FileItem; url: string; onError: () => void };

export default function PreviewImage({ file, url, onError }: Props) {
  const en = isNonChineseLocale(useApp().state.locale);
  const viewport = useRef<HTMLDivElement>(null);
  const drag = useRef<{ x: number; y: number } | null>(null);
  const [box, setBox] = useState({ width: 0, height: 0 });
  const [image, setImage] = useState({ width: 0, height: 0 });
  const [angle, rotate] = useState(0);
  const [zoom, scale] = useState<number | null>(null);
  const sideways = angle % 180 !== 0;
  const width = sideways ? image.height : image.width;
  const height = sideways ? image.width : image.height;
  const ready = width > 0 && box.width > 0 && box.height > 0;
  const fit = ready ? Math.min(box.width / width, box.height / height, 1) : 1;
  const ratio = zoom ?? fit;
  const min = Math.min(fit, 0.1);
  const pan = width * ratio > box.width + 0.5 || height * ratio > box.height + 0.5;
  const original = en ? 'Actual size' : '原始大小';
  const zoomIn = en ? 'Zoom in' : '放大';
  const zoomOut = en ? 'Zoom out' : '缩小';
  const turn = en ? 'Rotate clockwise' : '顺时针旋转';
  const contain = en ? 'Fit to window' : '适应窗口';
  const reset = en ? 'Reset image' : '复位';

  useLayoutEffect(() => {
    const observer = new ResizeObserver(([entry]) => setBox(entry.contentRect));
    observer.observe(viewport.current!);
    return () => observer.disconnect();
  }, []);

  useLayoutEffect(() => {
    const el = viewport.current!;
    el.scrollLeft = (el.scrollWidth - el.clientWidth) / 2;
    el.scrollTop = (el.scrollHeight - el.clientHeight) / 2;
  }, [ratio, angle, ready]);

  return (
    <>
      <div
        className="mp-preview-stage mp-preview-image"
        ref={viewport}
        data-pan={pan || undefined}
        onDoubleClick={() => scale(zoom === null ? (fit < 1 ? 1 : 2) : null)}
        onPointerDown={(e) => {
          if (!pan || e.pointerType !== 'mouse' || e.button !== 0) return;
          e.currentTarget.setPointerCapture(e.pointerId);
          drag.current = {
            x: e.clientX + e.currentTarget.scrollLeft,
            y: e.clientY + e.currentTarget.scrollTop,
          };
        }}
        onPointerMove={(e) => {
          if (!drag.current) return;
          e.currentTarget.scrollLeft = drag.current.x - e.clientX;
          e.currentTarget.scrollTop = drag.current.y - e.clientY;
        }}
        onLostPointerCapture={() => {
          drag.current = null;
        }}
      >
        {!ready && <Spinner className="absolute inset-0" />}
        <div className="mp-preview-canvas" style={{ width: width * ratio, height: height * ratio }}>
          <img
            draggable={false}
            alt={file.name}
            src={url}
            style={{
              width: image.width * ratio,
              height: image.height * ratio,
              transform: `translate(-50%, -50%) rotate(${angle}deg)`,
            }}
            onLoad={({ currentTarget }) =>
              setImage({ width: currentTarget.naturalWidth, height: currentTarget.naturalHeight })
            }
            onError={onError}
          />
        </div>
      </div>
      {ready && (
        <div className="mp-preview-tools" role="group" aria-label={en ? 'Image tools' : '图片工具'}>
          <button
            type="button"
            className="mp-preview-btn"
            aria-label={zoomOut}
            title={zoomOut}
            disabled={ratio <= min}
            onClick={() => scale(Math.max(min, ratio / 1.25))}
          >
            <Minus size={18} />
          </button>
          <button
            type="button"
            className="mp-preview-btn tabular-nums"
            title={original}
            aria-label={original}
            onClick={() => scale(1)}
          >
            {Math.round(ratio * 100)}%
          </button>
          <button
            type="button"
            className="mp-preview-btn"
            aria-label={zoomIn}
            title={zoomIn}
            disabled={ratio >= 8}
            onClick={() => scale(Math.min(8, ratio * 1.25))}
          >
            <Plus size={18} />
          </button>
          <button
            type="button"
            className="mp-preview-btn"
            aria-label={turn}
            title={turn}
            onClick={() => rotate((angle + 90) % 360)}
          >
            <RotateCw size={18} />
          </button>
          <button
            type="button"
            className="mp-preview-btn"
            aria-label={contain}
            title={contain}
            aria-pressed={zoom === null}
            onClick={() => scale(null)}
          >
            <Maximize size={18} />
          </button>
          <button
            type="button"
            className="mp-preview-btn"
            aria-label={reset}
            title={reset}
            disabled={zoom === null && !angle}
            onClick={() => {
              scale(null);
              rotate(0);
            }}
          >
            <Undo2 size={18} />
          </button>
          <span className="mp-sub tabular-nums">
            {image.width} × {image.height}
          </span>
        </div>
      )}
    </>
  );
}
