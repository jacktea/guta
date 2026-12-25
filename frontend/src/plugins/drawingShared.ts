import { blobToBase64 } from "../editorHost.ts";

export interface DrawingPreparedSchemaOk {
  ok: true;
  schema: Record<string, unknown>;
}
export interface DrawingPreparedSchemaErr {
  ok: false;
  error: { message?: string; code?: string; [key: string]: unknown };
}
export type DrawingPreparedSchemaResult =
  | DrawingPreparedSchemaOk
  | DrawingPreparedSchemaErr;

export interface DrawingDesignerModuleLike {
  defineDrawingBoardDesigner?: () => void;
  createEmptyViewSchema: () => Record<string, unknown>;
  prepareViewSchema: (
    raw: Record<string, unknown>,
  ) => DrawingPreparedSchemaResult;
  svgToPngBlob: (
    svg: string,
    options?: { scale?: number; backgroundColor?: string },
  ) => Promise<Blob | null>;
}

export interface DrawingDesignerElementLike {
  viewSchema?: Record<string, unknown> | null;
  modelElements?: unknown[];
  config?: unknown;
  style?: CSSStyleDeclaration;
  shadowRoot?: ShadowRoot | null;
  updateComplete?: Promise<unknown>;
  addEventListener?: (
    type: string,
    listener: (event: Event) => void,
  ) => void;
  removeEventListener?: (
    type: string,
    listener: (event: Event) => void,
  ) => void;
  toSvg?: (options?: { preserveDimensions?: boolean }) => Promise<string>;
  setTheme?: (theme: { mode?: string; accentColor?: string | null }) => void;
  hasUnsavedChanges?: boolean;
  remove?: () => void;
}

export interface DrawingBundle {
  [key: string]: unknown;
  schema_json: string;
  view_schema: Record<string, unknown>;
  preview_svg: string;
  preview_png_base64?: string;
  width_px: number;
  height_px: number;
  title?: string;
}

export interface DrawingBundleFlushPayload {
  kind: "drawing_bundle";
  drawing_bundle: DrawingBundle;
}

const MAX_DIMENSION_PX = 16384;
const DEFAULT_WIDTH_PX = 800;
const DEFAULT_HEIGHT_PX = 600;

/** Clamp PNG export scale so large canvases stay within the server byte cap. */
export function computePngExportScale(
  widthPx: number,
  heightPx: number,
): number {
  const maxDim = Math.max(widthPx, heightPx, 1);
  return Math.min(2, 2400 / maxDim);
}

/** Parse SVG viewBox/width/height into clamped pixel dimensions. */
export function parseSvgDimensions(svgText: string): {
  widthPx: number;
  heightPx: number;
} {
  const clampDim = (val: number, fallback: number): number => {
    if (!Number.isFinite(val) || val <= 0) return fallback;
    return Math.min(MAX_DIMENSION_PX, Math.max(1, Math.round(val)));
  };
  const viewBoxMatch =
    /<svg\b[^>]*\bviewBox\s*=\s*["']\s*([-\d.]+)[,\s]+([-\d.]+)[,\s]+([-\d.]+)[,\s]+([-\d.]+)\s*["']/i.exec(
      svgText,
    );
  if (viewBoxMatch) {
    const w = Number.parseFloat(viewBoxMatch[3]);
    const h = Number.parseFloat(viewBoxMatch[4]);
    if (Number.isFinite(w) && w > 0 && Number.isFinite(h) && h > 0) {
      return {
        widthPx: clampDim(w, DEFAULT_WIDTH_PX),
        heightPx: clampDim(h, DEFAULT_HEIGHT_PX),
      };
    }
  }
  const widthMatch = /<svg\b[^>]*\bwidth\s*=\s*["']\s*([\d.]+)/i.exec(svgText);
  const heightMatch = /<svg\b[^>]*\bheight\s*=\s*["']\s*([\d.]+)/i.exec(
    svgText,
  );
  const w = widthMatch ? Number.parseFloat(widthMatch[1]) : NaN;
  const h = heightMatch ? Number.parseFloat(heightMatch[1]) : NaN;
  return {
    widthPx: clampDim(w, DEFAULT_WIDTH_PX),
    heightPx: clampDim(h, DEFAULT_HEIGHT_PX),
  };
}

/** Controlled designer configuration shared by standalone and modal editors. */
export function buildDesignerConfig(
  themeMode: "light" | "dark" | string,
  locale = "zh-CN",
  accentColor?: string,
) {
  return {
    locale: locale === "en-US" ? "en-US" : "zh-CN",
    initialViewport: { fit: "content" as const, maxScale: 1 },
    theme: {
      mode: themeMode === "dark" ? "dark" : "light",
      ...(accentColor ? { accentColor } : {}),
    },
    features: {
      saveCommand: false,
      modeSwitch: false,
      themeToggle: false,
      decorationPalette: true,
      inspector: true,
      contextualToolbar: true,
      undoRedo: true,
      svgExport: false,
      pngExport: false,
      schemaExport: false,
      sourceEditor: true,
      svgImport: true,
      minimap: true,
    },
  };
}

/** Parse a ViewSchema JSON string into an object, returning null when invalid. */
export function parseDrawingSchemaJson(
  raw: string | null | undefined,
): Record<string, unknown> | null {
  if (!raw || !raw.trim()) return null;
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return null;
    }
    return parsed as Record<string, unknown>;
  } catch {
    return null;
  }
}

/**
 * Normalize a loaded ViewSchema for @drawing-board/designer.
 * Older Gota builds wrote DefaultDrawingSchemaJSON without `settings`, which
 * the designer rejects with "View settings must be an object." (locking the
 * board in an error state). Patch missing `settings` from createEmptyViewSchema().
 */
export function normalizeDrawingSchema(
  raw: Record<string, unknown> | null,
  mod: DrawingDesignerModuleLike,
): Record<string, unknown> {
  if (!raw) return mod.createEmptyViewSchema();
  const settings = raw.settings;
  if (settings && typeof settings === "object" && !Array.isArray(settings)) {
    return raw;
  }
  const empty = mod.createEmptyViewSchema();
  const fallbackSettings =
    empty.settings && typeof empty.settings === "object" && !Array.isArray(empty.settings)
      ? empty.settings
      : {
          background: "#ffffff",
          grid: { visible: true, size: 10, color: "#e5e7eb", snap: false },
        };
  return {
    ...raw,
    settings: fallbackSettings,
  };
}

/**
 * Shadow DOM chrome overrides injected into <drawing-board-designer> for the
 * embedded modal editor, matching DocFabric's minimal full-screen bar.
 * Upstream @drawing-board/designer ships without outer border/radius by default.
 */
export const EMBEDDED_DESIGNER_CHROME_CSS = `
  .command-bar {
    gap: 6px;
    padding: 0 10px;
    height: 36px;
    min-height: 36px;
    background: var(--drawing-board-designer-toolbar-background, var(--db-surface));
  }
  .command-bar [aria-label="History commands"],
  .command-bar .command-title,
  .command-bar [data-command="save-template"],
  .command-bar [data-role="command-download"] {
    display: none !important;
  }
  .gota-drawing-chrome-actions {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }
  .command-bar button.gota-drawing-chrome-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 4px;
    min-width: auto;
    height: 28px;
    min-height: 28px;
    padding: 0 8px;
    border-radius: 5px;
    font-size: 12px;
    font-weight: 500;
    line-height: 1;
  }
  .command-bar button.gota-drawing-chrome-close {
    border-color: transparent;
    background: transparent;
    color: var(--db-text);
  }
  .command-bar button.gota-drawing-chrome-close:hover:not(:disabled) {
    background: var(--db-panel-strong, var(--db-surface-secondary, rgba(15, 23, 42, 0.06)));
  }
  .gota-drawing-dirty-badge {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 7px;
    border-radius: 999px;
    font-size: 11px;
    font-weight: 500;
    color: var(--db-muted);
    background: var(--db-surface-secondary, rgba(15, 23, 42, 0.05));
  }
`;

export function createDesignerCloseIcon(doc: Document): SVGSVGElement {
  const ns = "http://www.w3.org/2000/svg";
  const svg = doc.createElementNS(ns, "svg");
  svg.setAttribute("width", "14");
  svg.setAttribute("height", "14");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "2");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");

  for (const [x1, y1, x2, y2] of [
    ["18", "6", "6", "18"],
    ["6", "6", "18", "18"],
  ]) {
    const line = doc.createElementNS(ns, "line");
    line.setAttribute("x1", x1);
    line.setAttribute("y1", y1);
    line.setAttribute("x2", x2);
    line.setAttribute("y2", y2);
    svg.appendChild(line);
  }
  return svg;
}

/**
 * Strip `settings.contentBounds` from a non-empty ViewSchema before SVG preview
 * export so @drawing-board/designer computes a tight bounding box around the
 * actual elements and edges instead of unioning the default 640×480 canvas.
 * Returns null when stripping is unnecessary (empty canvas or no contentBounds).
 */
export function stripDrawingContentBoundsForExport(
  schema: Record<string, unknown>,
): Record<string, unknown> | null {
  const elements = Array.isArray(schema.elements) ? schema.elements : [];
  const edges = Array.isArray(schema.edges) ? schema.edges : [];
  if (elements.length === 0 && edges.length === 0) return null;
  const settings = schema.settings;
  if (!settings || typeof settings !== "object" || Array.isArray(settings)) return null;
  if (
    !("contentBounds" in settings) ||
    (settings as Record<string, unknown>).contentBounds === undefined
  ) {
    return null;
  }
  const restSettings = { ...(settings as Record<string, unknown>) };
  delete restSettings.contentBounds;
  return {
    ...schema,
    settings: restSettings,
  };
}

export async function prepareDrawingBundle(
  element: DrawingDesignerElementLike,
  mod: DrawingDesignerModuleLike,
  options: {
    title?: string;
    warn?: (message: string, error: unknown) => void;
    renderCompactSvg?: (
      compactSchema: Record<string, unknown>,
      modelElements?: readonly unknown[],
    ) => Promise<string> | string;
  } = {},
): Promise<DrawingBundleFlushPayload> {
  const rawSchema =
    (element.viewSchema && typeof element.viewSchema === "object"
      ? element.viewSchema
      : null) ?? mod.createEmptyViewSchema();
  const prepared = mod.prepareViewSchema(rawSchema);
  if (!prepared.ok) {
    const message =
      prepared.error?.message || "画板 ViewSchema 校验失败";
    throw new Error(message);
  }
  if (typeof element.toSvg !== "function") {
    throw new Error("画板设计器尚未就绪");
  }
  const schemaJson = JSON.stringify(prepared.schema);
  let svg = "";
  const compactSchema = stripDrawingContentBoundsForExport(prepared.schema);
  if (compactSchema) {
    try {
      if (options.renderCompactSvg) {
        svg = await options.renderCompactSvg(compactSchema, element.modelElements);
      } else {
        const svgMod = await import("@drawing-board/designer/svg");
        svg = svgMod.viewSchemaToSvg(
          compactSchema as unknown as Parameters<typeof svgMod.viewSchemaToSvg>[0],
          {
            preserveDimensions: true,
            ...(Array.isArray(element.modelElements)
              ? {
                  modelElements: element.modelElements as Parameters<
                    typeof svgMod.viewSchemaToSvg
                  >[1] extends infer O
                    ? O extends { modelElements?: infer M }
                      ? M
                      : never
                    : never,
                }
              : {}),
          },
        );
      }
    } catch {
      svg = "";
    }
  }
  if (!svg || !svg.trim()) {
    svg = await element.toSvg({ preserveDimensions: true });
  }
  if (!svg || !svg.trim()) {
    throw new Error("画板 SVG 快照为空");
  }
  const { widthPx, heightPx } = parseSvgDimensions(svg);
  let pngBase64: string | undefined;
  try {
    const pngBlob = await mod.svgToPngBlob(svg, {
      scale: computePngExportScale(widthPx, heightPx),
      backgroundColor: "#ffffff",
    });
    if (pngBlob && pngBlob.size > 0) {
      pngBase64 = await blobToBase64(pngBlob);
    }
  } catch (pngErr) {
    const warn = options.warn ?? ((msg: string, err: unknown) => console.warn(msg, err));
    warn("Drawing: PNG rasterization degraded:", pngErr);
  }
  const title = options.title?.trim();
  return {
    kind: "drawing_bundle",
    drawing_bundle: {
      schema_json: schemaJson,
      view_schema: prepared.schema,
      preview_svg: svg,
      ...(pngBase64 ? { preview_png_base64: pngBase64 } : {}),
      width_px: widthPx,
      height_px: heightPx,
      ...(title ? { title } : {}),
    },
  };
}
