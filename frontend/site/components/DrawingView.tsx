import { useRef, useState, type PointerEvent, type WheelEvent } from "react";
import type { SiteTexts } from "../i18n.ts";
import type { DocPayload } from "../types.ts";

interface DrawingViewProps {
  doc: DocPayload;
  texts: SiteTexts;
}

const MIN_SCALE = 0.25;
const MAX_SCALE = 5;

function clampScale(value: number): number {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, Number(value.toFixed(3))));
}

export function DrawingView({ doc, texts }: DrawingViewProps) {
  const drawing = doc.drawings?.["preview"] ?? Object.values(doc.drawings ?? {})[0];
  const src = drawing && !drawing.missing ? drawing.svg_url || drawing.png_url : "";
  const [scale, setScale] = useState(1);
  const [offset, setOffset] = useState({ x: 0, y: 0 });
  const dragRef = useRef<{ x: number; y: number; originX: number; originY: number } | null>(null);

  if (!src) {
    return (
      <div className="gota-site-placeholder" role="status">
        {texts.drawingMissing}
      </div>
    );
  }

  const handleWheel = (event: WheelEvent<HTMLDivElement>) => {
    if (!event.ctrlKey && !event.metaKey && Math.abs(event.deltaY) < 4) return;
    event.preventDefault();
    const factor = event.deltaY < 0 ? 1.12 : 0.89;
    setScale((prev) => clampScale(prev * factor));
  };

  const handlePointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    event.currentTarget.setPointerCapture?.(event.pointerId);
    dragRef.current = {
      x: event.clientX,
      y: event.clientY,
      originX: offset.x,
      originY: offset.y,
    };
  };

  const handlePointerMove = (event: PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (!drag) return;
    setOffset({
      x: drag.originX + (event.clientX - drag.x),
      y: drag.originY + (event.clientY - drag.y),
    });
  };

  const handlePointerUp = (event: PointerEvent<HTMLDivElement>) => {
    dragRef.current = null;
    event.currentTarget.releasePointerCapture?.(event.pointerId);
  };

  const reset = () => {
    setScale(1);
    setOffset({ x: 0, y: 0 });
  };

  return (
    <div className="gota-site-drawing">
      <div className="gota-site-drawing-toolbar">
        <button
          type="button"
          className="gota-site-btn"
          onClick={() => setScale((prev) => clampScale(prev / 1.2))}
          aria-label={texts.zoomOut}
        >
          −
        </button>
        <span className="gota-site-drawing-zoom">{Math.round(scale * 100)}%</span>
        <button
          type="button"
          className="gota-site-btn"
          onClick={() => setScale((prev) => clampScale(prev * 1.2))}
          aria-label={texts.zoomIn}
        >
          +
        </button>
        <button type="button" className="gota-site-btn" onClick={reset}>
          {texts.zoomReset}
        </button>
        <a className="gota-site-btn" href={src} download>
          {texts.download}
        </a>
      </div>
      <div
        className="gota-site-drawing-stage"
        onWheel={handleWheel}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={handlePointerUp}
        onPointerCancel={handlePointerUp}
      >
        <img
          src={src}
          alt={drawing?.title || doc.title}
          draggable={false}
          className="gota-site-drawing-img"
          style={{
            transform: `translate(${offset.x}px, ${offset.y}px) scale(${scale})`,
          }}
        />
      </div>
    </div>
  );
}
