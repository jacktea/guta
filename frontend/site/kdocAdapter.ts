import {
  kdocUiLabels,
  renderKdocHtml,
  type KDocNode,
  type KdocRenderContext,
  type KdocRenderOptions,
} from "@docfabric/kdoc-editor-bundle/renderer";
import { buildDocRoute } from "./router.ts";
import type { SiteTexts } from "./i18n.ts";
import type { LightboxItem } from "./lightbox.ts";
import type { DocAssetRef, DocDrawingRef, DocPayload } from "./types.ts";

export type { LightboxItem } from "./lightbox.ts";

function findAsset(doc: DocPayload, attrs: Record<string, unknown>): DocAssetRef | null {
  const assets = doc.assets;
  if (!assets) return null;
  const rawId =
    (typeof attrs.assetId === "string" && attrs.assetId) ||
    (typeof attrs.objectId === "string" && attrs.objectId) ||
    (typeof attrs.object_id === "string" && attrs.object_id) ||
    "";
  if (rawId && assets[rawId]) {
    const entry = assets[rawId];
    return entry.missing || !entry.url ? null : entry;
  }
  if (typeof attrs.src === "string") {
    const match = /^(?:kdoc|mygo):\/\/asset\/([a-f0-9]{64})$/i.exec(attrs.src.trim());
    if (match) {
      const sha = match[1].toLowerCase();
      const entry = assets[sha] ?? assets[match[1]];
      if (entry && !entry.missing && entry.url) return entry;
    }
  }
  return null;
}

function findDrawing(doc: DocPayload, attrs: Record<string, unknown>): DocDrawingRef | null {
  const drawings = doc.drawings;
  if (!drawings) return null;
  const drawingId =
    (typeof attrs.drawingId === "string" && attrs.drawingId) ||
    (typeof attrs.id === "string" && attrs.id) ||
    "";
  if (!drawingId) return null;
  const version = attrs.version ?? attrs.drawingVersion;
  const candidates =
    version !== undefined && version !== null && String(version) !== ""
      ? [`${drawingId}#${version}`, drawingId]
      : [drawingId];
  for (const key of candidates) {
    const entry = drawings[key];
    if (entry) {
      if (entry.missing || (!entry.svg_url && !entry.png_url)) return null;
      return entry;
    }
  }
  return null;
}

export function extractKdocBodyNodes(body: Record<string, unknown> | undefined): KDocNode[] {
  if (!body) return [];
  const content = body.content;
  if (Array.isArray(content)) return content as KDocNode[];
  return [];
}

export function buildSiteKdocRenderOptions(
  doc: DocPayload,
  locale: string | undefined,
): KdocRenderOptions {
  const context: KdocRenderContext = {
    resolveDocument(_blockId, attrs) {
      const docId =
        typeof attrs.documentId === "string" ? attrs.documentId.trim() : "";
      if (!docId) return null;
      const blockId =
        typeof attrs.blockId === "string" && attrs.blockId.trim()
          ? attrs.blockId.trim()
          : undefined;
      const title =
        (typeof attrs.title === "string" && attrs.title.trim()) ||
        (typeof attrs.label === "string" && attrs.label.trim()) ||
        docId;
      return {
        href: buildDocRoute(docId, blockId),
        title,
      };
    },
    resolveImage(_blockId, attrs) {
      const asset = findAsset(doc, attrs);
      if (!asset || !asset.url) return null;
      return {
        src: asset.url,
        alt: asset.filename ?? "",
      };
    },
    resolveAttachment(_blockId, attrs) {
      const asset = findAsset(doc, attrs);
      if (!asset || !asset.url) return null;
      return {
        href: asset.url,
        name: asset.filename,
        mediaType: asset.mime_type,
        byteSize: asset.byte_size,
      };
    },
    resolveDrawing(_blockId, attrs) {
      const drawing = findDrawing(doc, attrs);
      if (!drawing) return null;
      const src = drawing.svg_url || drawing.png_url || "";
      if (!src) return null;
      return {
        src,
        title: drawing.title,
      };
    },
  };

  return {
    context,
    emitIds: true,
    emitBlockIds: true,
    imageSourceMode: "asset-only",
    redactApiDefinitionId: true,
    labels: kdocUiLabels(locale),
    blockHref(rawBlockId: string) {
      const mapped = doc.markdown_anchors?.[rawBlockId] ?? rawBlockId;
      if (!mapped) return undefined;
      return buildDocRoute(doc.id, mapped);
    },
  };
}

export function renderSiteKdocBody(doc: DocPayload, locale: string | undefined): string {
  const nodes = extractKdocBodyNodes(doc.body);
  if (nodes.length === 0) return "";
  return renderKdocHtml(nodes, buildSiteKdocRenderOptions(doc, locale));
}

export type CopyFn = (text: string) => Promise<void>;

async function defaultCopyText(text: string): Promise<void> {
  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const textarea = document.createElement("textarea");
  textarea.value = text;
  textarea.style.position = "fixed";
  textarea.style.opacity = "0";
  document.body.appendChild(textarea);
  textarea.select();
  document.execCommand?.("copy");
  textarea.remove();
}

export function attachCodeBlockDelegation(
  container: HTMLElement,
  texts: SiteTexts,
  copyFn: CopyFn = defaultCopyText,
): () => void {
  const copiedTimers = new WeakMap<HTMLElement, ReturnType<typeof setTimeout>>();

  const onClick = (event: Event) => {
    const target = event.target as HTMLElement | null;
    if (!target || typeof target.closest !== "function") return;

    const wrapBtn = target.closest("[data-wrap-code]") as HTMLElement | null;
    if (wrapBtn) {
      const figure = wrapBtn.closest("figure.kdoc-code");
      if (!figure) return;
      const wrapped = figure.getAttribute("data-wrap") === "true";
      const next = !wrapped;
      if (next) figure.setAttribute("data-wrap", "true");
      else figure.removeAttribute("data-wrap");
      wrapBtn.setAttribute("aria-pressed", next ? "true" : "false");
      const label = next ? texts.unwrapCode : texts.wrapCode;
      wrapBtn.setAttribute("aria-label", label);
      wrapBtn.setAttribute("title", label);
      return;
    }

    const collapseBtn = target.closest("[data-collapse-code]") as HTMLElement | null;
    if (collapseBtn) {
      const figure = collapseBtn.closest("figure.kdoc-code");
      if (!figure) return;
      const collapsed = figure.getAttribute("data-collapsed") === "true";
      const next = !collapsed;
      if (next) figure.setAttribute("data-collapsed", "true");
      else figure.removeAttribute("data-collapsed");
      collapseBtn.setAttribute("aria-expanded", next ? "false" : "true");
      const label = next ? texts.expandCode : texts.collapseCode;
      collapseBtn.setAttribute("aria-label", label);
      collapseBtn.setAttribute("title", label);
      return;
    }

    const copyBtn = target.closest("[data-copy-code]") as HTMLElement | null;
    if (copyBtn) {
      const figure = copyBtn.closest("figure.kdoc-code");
      const codeEl = figure?.querySelector("code.kdoc-code-text");
      const code = codeEl?.textContent ?? "";
      void Promise.resolve(copyFn(code)).then(() => {
        copyBtn.setAttribute("data-copied", "true");
        copyBtn.setAttribute("title", texts.copiedCode);
        const prev = copiedTimers.get(copyBtn);
        if (prev) clearTimeout(prev);
        const timer = setTimeout(() => {
          copyBtn.removeAttribute("data-copied");
          copyBtn.setAttribute("title", texts.copyCode);
          copiedTimers.delete(copyBtn);
        }, 1600);
        copiedTimers.set(copyBtn, timer);
      });
    }
  };

  container.addEventListener("click", onClick);
  return () => container.removeEventListener("click", onClick);
}

export const LIGHTBOX_IMAGE_SELECTOR = "img.kdoc-image-img, img.kdoc-drawing-img";

function toLightboxItem(img: HTMLImageElement): LightboxItem | null {
  const src = img.getAttribute("src") || img.src;
  if (!src) return null;
  const item: LightboxItem = {
    src,
    alt: img.getAttribute("alt") || "",
  };
  if (img.classList.contains("kdoc-drawing-img")) {
    item.lightSurface = true;
  }
  return item;
}

export function collectLightboxImages(container: HTMLElement): {
  items: LightboxItem[];
  elements: HTMLImageElement[];
} {
  const candidates = Array.from(
    container.querySelectorAll(LIGHTBOX_IMAGE_SELECTOR),
  ) as HTMLImageElement[];
  const items: LightboxItem[] = [];
  const elements: HTMLImageElement[] = [];
  for (const candidate of candidates) {
    const item = toLightboxItem(candidate);
    if (!item) continue;
    items.push(item);
    elements.push(candidate);
  }
  return { items, elements };
}

export function attachLightboxDelegation(
  container: HTMLElement,
  onOpen: (item: LightboxItem, items: LightboxItem[], index: number) => void,
): () => void {
  const onClick = (event: Event) => {
    const target = event.target as HTMLElement | null;
    if (!target || typeof target.closest !== "function") return;
    const img = target.closest(LIGHTBOX_IMAGE_SELECTOR) as HTMLImageElement | null;
    if (!img) return;
    const current = toLightboxItem(img);
    if (!current) return;

    const { items, elements } = collectLightboxImages(container);
    const clickedIndex = elements.indexOf(img);
    if (clickedIndex >= 0 && items.length > 0) {
      onOpen(items[clickedIndex], items, clickedIndex);
      return;
    }
    onOpen(current, [current], 0);
  };
  container.addEventListener("click", onClick);
  return () => container.removeEventListener("click", onClick);
}
