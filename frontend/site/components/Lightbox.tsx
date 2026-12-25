import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type WheelEvent as ReactWheelEvent,
} from "react";
import type { SiteTexts } from "../i18n.ts";
import {
  DEFAULT_LIGHTBOX_TRANSFORM,
  LIGHTBOX_MAX_ZOOM,
  LIGHTBOX_MIN_ZOOM,
  LIGHTBOX_PAN_KEY_STEP,
  LIGHTBOX_WHEEL_FACTOR,
  isDefaultLightboxTransform,
  normalizeRotationDeg,
  panLightbox,
  resetLightboxTransform,
  rotateLightbox,
  stepLightboxIndex,
  stepLightboxZoom,
  zoomLightboxAtPoint,
  type LightboxState,
} from "../lightbox.ts";
import {
  IconChevronLeft,
  IconChevronRight,
  IconRefresh,
  IconRotateCcw,
  IconRotateCw,
  IconZoomIn,
  IconZoomOut,
} from "./Icons.tsx";

interface LightboxProps {
  state: LightboxState | null;
  texts: SiteTexts;
  onIndexChange: (index: number) => void;
  onClose: () => void;
}

export function Lightbox({ state, texts, onIndexChange, onClose }: LightboxProps) {
  const [transform, setTransform] = useState(DEFAULT_LIGHTBOX_TRANSFORM);
  const [isPanning, setIsPanning] = useState(false);
  const [loadError, setLoadError] = useState(false);
  const viewportRef = useRef<HTMLDivElement | null>(null);
  const panCleanupRef = useRef<(() => void) | null>(null);
  const previousFocusRef = useRef<HTMLElement | null>(null);
  const wasOpenRef = useRef(false);

  const items = state?.items ?? [];
  const total = items.length;
  const currentIndex = total > 0 ? Math.min(total - 1, Math.max(0, state?.index ?? 0)) : 0;
  const currentItem = total > 0 ? items[currentIndex] : null;
  const hasMultiple = total > 1;
  const canPrev = hasMultiple && currentIndex > 0;
  const canNext = hasMultiple && currentIndex < total - 1;

  // Save and restore focus when opening/closing the lightbox.
  useEffect(() => {
    const isOpen = Boolean(currentItem);
    if (isOpen && !wasOpenRef.current) {
      previousFocusRef.current =
        document.activeElement instanceof HTMLElement ? document.activeElement : null;
    } else if (!isOpen && wasOpenRef.current) {
      const target = previousFocusRef.current;
      previousFocusRef.current = null;
      if (target && typeof target.focus === "function") {
        target.focus();
      }
    }
    wasOpenRef.current = isOpen;
  }, [currentItem]);

  // Reset transform and error flag whenever the active image changes.
  useEffect(() => {
    setTransform(resetLightboxTransform());
    setLoadError(false);
    panCleanupRef.current?.();
    panCleanupRef.current = null;
  }, [currentItem?.src, currentIndex]);

  // Ensure any lingering global drag listeners are cleaned up on unmount.
  useEffect(() => {
    return () => {
      panCleanupRef.current?.();
      panCleanupRef.current = null;
    };
  }, []);

  const handleZoomIn = useCallback(() => {
    setTransform((prev) => stepLightboxZoom(prev, 1));
  }, []);

  const handleZoomOut = useCallback(() => {
    setTransform((prev) => stepLightboxZoom(prev, -1));
  }, []);

  const handleRotateCcw = useCallback(() => {
    setTransform((prev) => rotateLightbox(prev, -90));
  }, []);

  const handleRotateCw = useCallback(() => {
    setTransform((prev) => rotateLightbox(prev, 90));
  }, []);

  const handleReset = useCallback(() => {
    setTransform(resetLightboxTransform());
  }, []);

  const handlePrev = useCallback(() => {
    if (!canPrev) return;
    onIndexChange(stepLightboxIndex(currentIndex, total, -1));
  }, [canPrev, currentIndex, total, onIndexChange]);

  const handleNext = useCallback(() => {
    if (!canNext) return;
    onIndexChange(stepLightboxIndex(currentIndex, total, 1));
  }, [canNext, currentIndex, total, onIndexChange]);

  // Keyboard shortcuts matching kdoc-editor, plus ArrowLeft/ArrowRight for gallery navigation.
  useEffect(() => {
    if (!currentItem) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        onClose();
        return;
      }

      const targetEl = event.target as HTMLElement | null;
      if (
        targetEl &&
        (targetEl.tagName === "INPUT" ||
          targetEl.tagName === "TEXTAREA" ||
          targetEl.tagName === "SELECT" ||
          targetEl.closest?.('[role="textbox"]'))
      ) {
        return;
      }

      if (event.metaKey || event.ctrlKey || event.altKey) return;

      if (hasMultiple && event.key === "ArrowLeft" && !event.shiftKey) {
        event.preventDefault();
        handlePrev();
        return;
      }
      if (hasMultiple && event.key === "ArrowRight" && !event.shiftKey) {
        event.preventDefault();
        handleNext();
        return;
      }

      if (loadError) return;

      switch (event.key) {
        case "+":
        case "=":
          event.preventDefault();
          handleZoomIn();
          break;
        case "-":
        case "_":
          event.preventDefault();
          handleZoomOut();
          break;
        case "0":
          event.preventDefault();
          handleReset();
          break;
        case "[":
          event.preventDefault();
          handleRotateCcw();
          break;
        case "]":
          event.preventDefault();
          handleRotateCw();
          break;
        case "r":
        case "R":
          event.preventDefault();
          if (event.shiftKey) {
            handleRotateCcw();
          } else {
            handleRotateCw();
          }
          break;
        case "ArrowLeft":
          event.preventDefault();
          setTransform((prev) => panLightbox(prev, -LIGHTBOX_PAN_KEY_STEP, 0));
          break;
        case "ArrowRight":
          event.preventDefault();
          setTransform((prev) => panLightbox(prev, LIGHTBOX_PAN_KEY_STEP, 0));
          break;
        case "ArrowUp":
          event.preventDefault();
          setTransform((prev) => panLightbox(prev, 0, -LIGHTBOX_PAN_KEY_STEP));
          break;
        case "ArrowDown":
          event.preventDefault();
          setTransform((prev) => panLightbox(prev, 0, LIGHTBOX_PAN_KEY_STEP));
          break;
        default:
          break;
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [
    currentItem,
    hasMultiple,
    loadError,
    onClose,
    handlePrev,
    handleNext,
    handleZoomIn,
    handleZoomOut,
    handleReset,
    handleRotateCcw,
    handleRotateCw,
  ]);

  if (!currentItem) return null;

  const hasContent = !loadError;

  const handleViewportPointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (!hasContent || event.button !== 0) return;
    event.preventDefault();
    panCleanupRef.current?.();
    let lastX = event.clientX;
    let lastY = event.clientY;
    setIsPanning(true);

    const onMove = (moveEvent: PointerEvent) => {
      const dx = moveEvent.clientX - lastX;
      const dy = moveEvent.clientY - lastY;
      lastX = moveEvent.clientX;
      lastY = moveEvent.clientY;
      if (dx === 0 && dy === 0) return;
      setTransform((prev) => panLightbox(prev, dx, dy));
    };

    const cleanup = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      panCleanupRef.current = null;
      setIsPanning(false);
    };

    const onUp = () => {
      cleanup();
    };

    panCleanupRef.current = cleanup;
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  };

  const handleViewportWheel = (event: ReactWheelEvent<HTMLDivElement>) => {
    if (!hasContent) return;
    event.preventDefault();
    const viewport = viewportRef.current;
    let cursorOffsetX = 0;
    let cursorOffsetY = 0;
    if (viewport) {
      const rect = viewport.getBoundingClientRect();
      cursorOffsetX = event.clientX - (rect.left + rect.width / 2);
      cursorOffsetY = event.clientY - (rect.top + rect.height / 2);
    }
    const factor = event.deltaY < 0 ? LIGHTBOX_WHEEL_FACTOR : 1 / LIGHTBOX_WHEEL_FACTOR;
    setTransform((prev) =>
      zoomLightboxAtPoint(prev, prev.scale * factor, cursorOffsetX, cursorOffsetY),
    );
  };

  const handleViewportDoubleClick = () => {
    if (!hasContent) return;
    setTransform((prev) => {
      if (Math.abs(prev.scale - 1) > 0.05) {
        return { ...prev, scale: 1, offsetX: 0, offsetY: 0 };
      }
      return { ...prev, scale: 2, offsetX: 0, offsetY: 0 };
    });
  };

  const isDefaultTransform = isDefaultLightboxTransform(transform);
  const normalizedRotation = normalizeRotationDeg(transform.rotation);
  const transformCss = `translate3d(${transform.offsetX}px, ${transform.offsetY}px, 0) scale(${transform.scale}) rotate(${transform.rotation}deg)`;

  return (
    <div
      className="gota-lightbox"
      role="dialog"
      aria-modal="true"
      aria-label={texts.lightboxTitle}
    >
      <button
        type="button"
        className="gota-lightbox-backdrop"
        aria-label={texts.lightboxClose}
        onClick={onClose}
      />

      <figure className="gota-lightbox-stage">
        <div
          ref={viewportRef}
          className="gota-lightbox-viewport"
          data-lightbox-viewport=""
          data-panning={isPanning ? "true" : undefined}
          onPointerDown={handleViewportPointerDown}
          onWheel={handleViewportWheel}
          onDoubleClick={handleViewportDoubleClick}
        >
          {hasMultiple && (
            <button
              type="button"
              className="gota-lightbox-nav gota-lightbox-nav--prev"
              data-lightbox-action="prev"
              aria-label={texts.lightboxPrev}
              title={`${texts.lightboxPrev} (←)`}
              disabled={!canPrev}
              onPointerDown={(e) => e.stopPropagation()}
              onDoubleClick={(e) => e.stopPropagation()}
              onClick={(e) => {
                e.stopPropagation();
                handlePrev();
              }}
            >
              <IconChevronLeft size={20} />
            </button>
          )}

          {hasContent ? (
            <div
              className="gota-lightbox-transform-layer"
              data-lightbox-transform=""
              data-scale={String(transform.scale)}
              data-rotation={String(normalizedRotation)}
              data-offset-x={String(transform.offsetX)}
              data-offset-y={String(transform.offsetY)}
              style={{ transform: transformCss }}
            >
              <img
                src={currentItem.src}
                alt={currentItem.alt}
                draggable={false}
                className={
                  currentItem.lightSurface
                    ? "gota-lightbox-img gota-lightbox-img-surface"
                    : "gota-lightbox-img"
                }
                onError={() => setLoadError(true)}
              />
            </div>
          ) : (
            <div className="gota-lightbox-fallback" role="status">
              {texts.lightboxLoadError}
            </div>
          )}

          {hasMultiple && (
            <button
              type="button"
              className="gota-lightbox-nav gota-lightbox-nav--next"
              data-lightbox-action="next"
              aria-label={texts.lightboxNext}
              title={`${texts.lightboxNext} (→)`}
              disabled={!canNext}
              onPointerDown={(e) => e.stopPropagation()}
              onDoubleClick={(e) => e.stopPropagation()}
              onClick={(e) => {
                e.stopPropagation();
                handleNext();
              }}
            >
              <IconChevronRight size={20} />
            </button>
          )}
        </div>

        <div
          className="gota-lightbox-toolbar"
          role="toolbar"
          aria-label={texts.lightboxToolbarLabel}
          data-testid="image-lightbox-toolbar"
        >
          <button
            type="button"
            className="gota-lightbox-tool-btn"
            data-lightbox-action="zoom-out"
            aria-label={texts.zoomOut}
            title={`${texts.zoomOut} (-)`}
            disabled={!hasContent || transform.scale <= LIGHTBOX_MIN_ZOOM}
            onClick={handleZoomOut}
          >
            <IconZoomOut size={16} />
          </button>
          <button
            type="button"
            className="gota-lightbox-tool-btn gota-lightbox-zoom-label"
            data-lightbox-action="zoom-label"
            aria-label={texts.lightboxZoomResetLabel}
            title={texts.lightboxZoomResetTitle}
            disabled={!hasContent}
            onClick={handleReset}
          >
            {Math.round(transform.scale * 100)}%
          </button>
          <button
            type="button"
            className="gota-lightbox-tool-btn"
            data-lightbox-action="zoom-in"
            aria-label={texts.zoomIn}
            title={`${texts.zoomIn} (+)`}
            disabled={!hasContent || transform.scale >= LIGHTBOX_MAX_ZOOM}
            onClick={handleZoomIn}
          >
            <IconZoomIn size={16} />
          </button>
          <span className="gota-lightbox-toolbar-sep" aria-hidden="true" />
          <button
            type="button"
            className="gota-lightbox-tool-btn"
            data-lightbox-action="rotate-ccw"
            aria-label={texts.lightboxRotateCcw}
            title={`${texts.lightboxRotateCcw} ([)`}
            disabled={!hasContent}
            onClick={handleRotateCcw}
          >
            <IconRotateCcw size={16} />
          </button>
          <button
            type="button"
            className="gota-lightbox-tool-btn"
            data-lightbox-action="rotate-cw"
            aria-label={texts.lightboxRotateCw}
            title={`${texts.lightboxRotateCw} (])`}
            disabled={!hasContent}
            onClick={handleRotateCw}
          >
            <IconRotateCw size={16} />
          </button>
          <span className="gota-lightbox-toolbar-sep" aria-hidden="true" />
          <button
            type="button"
            className="gota-lightbox-tool-btn gota-lightbox-reset-btn"
            data-lightbox-action="reset"
            aria-label={texts.zoomReset}
            title={texts.lightboxResetTitle}
            disabled={!hasContent || isDefaultTransform}
            onClick={handleReset}
          >
            <IconRefresh size={14} />
            <span>{texts.lightboxReset}</span>
          </button>
        </div>

        <figcaption className="gota-lightbox-caption">
          <span className="gota-lightbox-alt">{currentItem.alt || texts.lightboxNoAlt}</span>
          {hasMultiple ? (
            <span className="gota-lightbox-counter" data-lightbox-counter="">
              {currentIndex + 1} / {total}
            </span>
          ) : null}
          <button type="button" className="gota-lightbox-close" onClick={onClose}>
            {texts.lightboxCloseBtn}
          </button>
        </figcaption>
      </figure>
    </div>
  );
}
