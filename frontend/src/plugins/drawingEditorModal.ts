import type {
  KdocDrawingEditorRequest,
  KdocDrawingEditorResult,
} from "@docfabric/kdoc-editor-bundle/editor/core";
import type { PluginHostContext } from "./types.ts";
import {
  buildDesignerConfig,
  parseDrawingSchemaJson,
  prepareDrawingBundle,
  type DrawingDesignerElementLike,
  type DrawingDesignerModuleLike,
} from "./drawingShared.ts";

export interface EmbeddedDrawingModalOptions {
  hostDocId: string;
  loadDesigner?: () => Promise<DrawingDesignerModuleLike>;
  createDesignerElement?: (doc: Document) => DrawingDesignerElementLike;
}

interface EmbeddedDrawingResponse {
  available?: boolean;
  drawing_id?: string;
  version?: number;
  title?: string;
  schema_json?: string;
}

interface EmbeddedDrawingSaveResponse {
  drawing_id?: string;
  version?: number;
  title?: string;
  width_px?: number;
  height_px?: number;
}

function defaultLoadDesigner(): Promise<DrawingDesignerModuleLike> {
  return import("@drawing-board/designer").then(
    (mod) => mod as unknown as DrawingDesignerModuleLike,
  );
}

function defaultCreateDesignerElement(doc: Document): DrawingDesignerElementLike {
  return doc.createElement(
    "drawing-board-designer",
  ) as unknown as DrawingDesignerElementLike;
}

/**
 * Full-screen modal editor for a KDoc embedded drawing revision. Saves produce
 * ViewSchema JSON/SVG/PNG content-addressed assets through
 * HostBridge.SaveEmbeddedDrawing and update the host KDoc envelope's
 * embedded_drawings["<drawingId>#<version>"] map.
 */
export function openEmbeddedDrawingEditor(
  host: PluginHostContext,
  request: KdocDrawingEditorRequest,
  options: EmbeddedDrawingModalOptions,
): Promise<KdocDrawingEditorResult | null> {
  const doc = document;
  const overlay = doc.createElement("div");
  overlay.className = "gota-embedded-drawing-modal";
  overlay.setAttribute("data-testid", "gota-embedded-drawing-modal");
  overlay.style.position = "fixed";
  overlay.style.inset = "0";
  overlay.style.zIndex = "9999";
  overlay.style.display = "flex";
  overlay.style.flexDirection = "column";
  overlay.style.background = "var(--gota-bg, #ffffff)";
  overlay.style.color = "var(--gota-fg, #222222)";

  const toolbar = doc.createElement("div");
  toolbar.className = "gota-embedded-drawing-toolbar";
  toolbar.style.display = "flex";
  toolbar.style.alignItems = "center";
  toolbar.style.gap = "8px";
  toolbar.style.padding = "8px 12px";
  toolbar.style.borderBottom = "1px solid var(--gota-border, #e4e4e4)";
  toolbar.style.flex = "0 0 auto";

  const titleInput = doc.createElement("input");
  titleInput.type = "text";
  titleInput.className = "gota-embedded-drawing-title";
  titleInput.setAttribute("data-testid", "embedded-drawing-title");
  titleInput.placeholder = "画板标题";
  titleInput.value = request.title ?? "";
  titleInput.style.flex = "1";
  titleInput.style.minWidth = "0";
  titleInput.style.fontSize = "14px";
  titleInput.style.padding = "4px 8px";

  const statusEl = doc.createElement("span");
  statusEl.className = "gota-embedded-drawing-status";
  statusEl.setAttribute("data-testid", "embedded-drawing-status");
  statusEl.style.fontSize = "12px";
  statusEl.style.color = "var(--gota-muted, #707070)";

  const standaloneBtn = doc.createElement("button");
  standaloneBtn.type = "button";
  standaloneBtn.setAttribute("data-testid", "embedded-drawing-save-standalone");
  standaloneBtn.textContent = "另存为独立画板";
  standaloneBtn.disabled = request.mode !== "edit";

  const cancelBtn = doc.createElement("button");
  cancelBtn.type = "button";
  cancelBtn.setAttribute("data-testid", "embedded-drawing-cancel");
  cancelBtn.textContent = "取消";

  const saveBtn = doc.createElement("button");
  saveBtn.type = "button";
  saveBtn.setAttribute("data-testid", "embedded-drawing-save");
  saveBtn.textContent = "保存";

  toolbar.append(titleInput, statusEl, standaloneBtn, cancelBtn, saveBtn);

  const stage = doc.createElement("div");
  stage.className = "gota-embedded-drawing-stage";
  stage.setAttribute("data-testid", "embedded-drawing-designer-host");
  stage.style.position = "relative";
  stage.style.flex = "1 1 auto";
  stage.style.minHeight = "0";
  stage.style.overflow = "hidden";

  overlay.append(toolbar, stage);
  doc.body.appendChild(overlay);

  let mod: DrawingDesignerModuleLike | null = null;
  let designer: DrawingDesignerElementLike | null = null;
  let saving = false;
  let closed = false;
  let dirty = false;
  let keydownHandler: ((ev: KeyboardEvent) => void) | null = null;
  let latestSaved: { drawingId: string; version: number; title?: string } | null =
    request.mode === "edit" && request.drawingId && request.version
      ? { drawingId: request.drawingId, version: request.version, title: request.title }
      : null;

  return new Promise<KdocDrawingEditorResult | null>((resolve) => {
    const finish = (result: KdocDrawingEditorResult | null) => {
      if (closed) return;
      closed = true;
      try {
        designer?.remove?.();
      } catch {
        // ignore
      }
      if (keydownHandler) {
        doc.removeEventListener("keydown", keydownHandler, true);
        keydownHandler = null;
      }
      overlay.remove();
      resolve(result);
    };

    const setStatus = (text: string) => {
      statusEl.textContent = text;
    };

    const save = async (): Promise<KdocDrawingEditorResult | null> => {
      if (saving || !mod || !designer) return null;
      saving = true;
      setStatus("保存中…");
      try {
        const title = titleInput.value.trim() || request.title || "";
        const bundle = await prepareDrawingBundle(designer, mod, { title });
        const payload = bundle.drawing_bundle;
        const saved = await host.bridgeCall<EmbeddedDrawingSaveResponse>(
          "HostBridge.SaveEmbeddedDrawing",
          {
            host_doc_id: options.hostDocId,
            drawing_id: request.mode === "edit" ? request.drawingId ?? "" : "",
            version: 0,
            title,
            schema_json: payload.schema_json,
            preview_svg: payload.preview_svg,
            preview_png_base64: payload.preview_png_base64 ?? "",
            width_px: payload.width_px,
            height_px: payload.height_px,
          },
        );
        if (!saved || !saved.drawing_id || !saved.version) {
          throw new Error("HostBridge.SaveEmbeddedDrawing returned no revision");
        }
        latestSaved = {
          drawingId: saved.drawing_id,
          version: saved.version,
          title: saved.title ?? title,
        };
        standaloneBtn.disabled = false;
        dirty = false;
        setStatus("已保存");
        saving = false;
        return {
          drawingId: saved.drawing_id,
          version: saved.version,
          ...(saved.title ?? title ? { title: saved.title ?? title } : {}),
        };
      } catch (err) {
        saving = false;
        setStatus(err instanceof Error ? err.message : "保存失败");
        return null;
      }
    };

    const saveAndClose = async () => {
      const result = await save();
      if (result) finish(result);
    };

    const saveAsStandalone = async () => {
      if (dirty || !latestSaved) {
        const saved = await save();
        if (!saved) return;
      }
      if (!latestSaved) {
        setStatus("请先保存画板");
        return;
      }
      setStatus("另存为独立画板…");
      try {
        const title = titleInput.value.trim() || latestSaved.title || "";
        const node = await host.bridgeCall<{ id?: string; title?: string }>(
          "HostBridge.SaveEmbeddedDrawingAsNode",
          options.hostDocId,
          latestSaved.drawingId,
          latestSaved.version,
          title,
        );
        setStatus(`已另存为独立画板节点${node?.title ? `: ${node.title}` : ""}`);
      } catch (err) {
        setStatus(err instanceof Error ? err.message : "另存为独立画板失败");
      }
    };

    saveBtn.addEventListener("click", () => {
      void saveAndClose();
    });
    cancelBtn.addEventListener("click", () => finish(null));
    standaloneBtn.addEventListener("click", () => {
      void saveAsStandalone();
    });

    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        finish(null);
      } else if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === "s") {
        ev.preventDefault();
        ev.stopPropagation();
        void saveAndClose();
      }
    };
    keydownHandler = onKeyDown;
    doc.addEventListener("keydown", onKeyDown, true);

    const bootstrap = async () => {
      try {
        mod = await (options.loadDesigner ?? defaultLoadDesigner)();
        mod.defineDrawingBoardDesigner?.();
        let initialSchema: Record<string, unknown> | null = null;
        if (
          request.mode === "edit" &&
          request.drawingId &&
          typeof request.version === "number"
        ) {
          try {
            const loaded = await host.bridgeCall<EmbeddedDrawingResponse>(
              "HostBridge.GetEmbeddedDrawing",
              request.drawingId,
              request.version,
            );
            if (loaded?.available !== false) {
              initialSchema = parseDrawingSchemaJson(loaded?.schema_json);
              if (!titleInput.value && loaded?.title) {
                titleInput.value = loaded.title;
              }
            }
          } catch {
            // Start with empty schema when the stored revision is unavailable.
          }
        }
        const schema = initialSchema ?? mod.createEmptyViewSchema();
        const el = (options.createDesignerElement ?? defaultCreateDesignerElement)(doc);
        if (el.style) {
          el.style.display = "block";
          el.style.width = "100%";
          el.style.height = "100%";
        }
        el.modelElements = [];
        el.viewSchema = schema;
        el.config = buildDesignerConfig(host.themeMode, host.locale);
        el.addEventListener?.("schema-change", () => {
          dirty = true;
          setStatus("未保存");
        });
        el.addEventListener?.("dirty-change", (event: Event) => {
          const detail = (event as CustomEvent<{ hasUnsavedChanges?: boolean }>).detail;
          if (detail?.hasUnsavedChanges) {
            dirty = true;
            setStatus("未保存");
          } else if (typeof detail?.hasUnsavedChanges === "boolean") {
            dirty = false;
          }
        });
        stage.appendChild(el as unknown as Node);
        designer = el;
        try {
          await el.updateComplete;
        } catch {
          // ignore
        }
        setStatus("");
      } catch (err) {
        setStatus(err instanceof Error ? err.message : "画板加载失败");
      }
    };
    void bootstrap();

  });
}
