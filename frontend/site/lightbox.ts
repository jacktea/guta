export interface LightboxItem {
  src: string;
  alt: string;
  lightSurface?: boolean;
}

export interface LightboxState {
  items: LightboxItem[];
  index: number;
}

export interface LightboxTransform {
  scale: number;
  offsetX: number;
  offsetY: number;
  rotation: number;
}

export const LIGHTBOX_MIN_ZOOM = 0.25;
export const LIGHTBOX_MAX_ZOOM = 5;
export const LIGHTBOX_ZOOM_STEPS = [
  0.25, 0.5, 0.75, 1, 1.25, 1.5, 2, 3, 4, 5,
] as const;
export const LIGHTBOX_WHEEL_FACTOR = 1.15;
export const LIGHTBOX_PAN_KEY_STEP = 40;

export const DEFAULT_LIGHTBOX_TRANSFORM: LightboxTransform = {
  scale: 1,
  offsetX: 0,
  offsetY: 0,
  rotation: 0,
};

export function clampLightboxScale(scale: number): number {
  if (!Number.isFinite(scale)) return 1;
  const clamped = Math.min(LIGHTBOX_MAX_ZOOM, Math.max(LIGHTBOX_MIN_ZOOM, scale));
  return Math.round(clamped * 100) / 100;
}

export function normalizeRotationDeg(deg: number): number {
  if (!Number.isFinite(deg)) return 0;
  return ((deg % 360) + 360) % 360;
}

export function stepLightboxZoom(
  state: LightboxTransform,
  direction: 1 | -1,
): LightboxTransform {
  const current = clampLightboxScale(state.scale);
  let nextScale = current;
  if (direction === 1) {
    const higher = LIGHTBOX_ZOOM_STEPS.find((step) => step > current + 0.001);
    nextScale = higher ?? LIGHTBOX_MAX_ZOOM;
  } else {
    const lower = [...LIGHTBOX_ZOOM_STEPS]
      .reverse()
      .find((step) => step < current - 0.001);
    nextScale = lower ?? LIGHTBOX_MIN_ZOOM;
  }
  if (nextScale === current) return state;
  const ratio = nextScale / current;
  return {
    ...state,
    scale: nextScale,
    offsetX: Math.round(state.offsetX * ratio),
    offsetY: Math.round(state.offsetY * ratio),
  };
}

export function zoomLightboxAtPoint(
  state: LightboxTransform,
  nextScale: number,
  cursorOffsetX: number,
  cursorOffsetY: number,
): LightboxTransform {
  const prevScale = clampLightboxScale(state.scale);
  const clampedNext = clampLightboxScale(nextScale);
  if (clampedNext === prevScale) return state;
  const ratio = clampedNext / prevScale;
  return {
    ...state,
    scale: clampedNext,
    offsetX: Math.round(cursorOffsetX - (cursorOffsetX - state.offsetX) * ratio),
    offsetY: Math.round(cursorOffsetY - (cursorOffsetY - state.offsetY) * ratio),
  };
}

export function rotateLightbox(
  state: LightboxTransform,
  deltaDeg: number,
): LightboxTransform {
  return {
    ...state,
    rotation: state.rotation + deltaDeg,
  };
}

export function panLightbox(
  state: LightboxTransform,
  dx: number,
  dy: number,
): LightboxTransform {
  return {
    ...state,
    offsetX: Math.round(state.offsetX + dx),
    offsetY: Math.round(state.offsetY + dy),
  };
}

export function resetLightboxTransform(): LightboxTransform {
  return { ...DEFAULT_LIGHTBOX_TRANSFORM };
}

export function isDefaultLightboxTransform(state: LightboxTransform): boolean {
  return (
    state.scale === DEFAULT_LIGHTBOX_TRANSFORM.scale &&
    state.offsetX === DEFAULT_LIGHTBOX_TRANSFORM.offsetX &&
    state.offsetY === DEFAULT_LIGHTBOX_TRANSFORM.offsetY &&
    state.rotation === DEFAULT_LIGHTBOX_TRANSFORM.rotation
  );
}

export function stepLightboxIndex(
  index: number,
  total: number,
  delta: 1 | -1,
): number {
  if (total <= 0) return 0;
  const safe = Math.min(total - 1, Math.max(0, index));
  const next = safe + delta;
  return Math.min(total - 1, Math.max(0, next));
}
