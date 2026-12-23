import type {
  KdocDrawingEditorRequest,
  KdocDrawingEditorResult,
} from "@docfabric/kdoc-editor-bundle/editor/core";
import type { PluginHostContext } from "./types.ts";
import {
  DEFAULT_DARK_THEME,
  DEFAULT_LIGHT_THEME,
  applyThemeToDrawingDesigner,
  resolveEffectiveTheme,
  syncDrawingDesignerShadowTheme,
} from "../theme.ts";
import {
  EMBEDDED_DESIGNER_CHROME_CSS,
  buildDesignerConfig,
  createDesignerCloseIcon,
  normalizeDrawingSchema,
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

const MAX_SCHEMA_BYTES = 4 * 1024 * 1024;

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

function hasOpenNestedDialog(doc: Document, designer: DrawingDesignerElementLike | null): boolean {
  const shadowDialogs = designer?.shadowRoot?.querySelectorAll?.("dialog[open]");
  if (shadowDialogs && shadowDialogs.length > 0) return true;
  const docDialogs = doc.querySelectorAll?.('dialog[open], [role="alertdialog"]');
  if (docDialogs && docDialogs.length > 0) return true;
  return false;
}

/**
 * Full-screen modal editor for a KDoc embedded drawing revision, aligned with
 * DocFabric's minimal chrome: no outer toolbar, Shadow DOM command-bar customization
 * (left close button + unsaved badge, right essential tools only), and close-to-save
 * semantics (no-op when unchanged, save error alert with discard confirmation).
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
  overlay.setAttribute("role", "dialog");
  overlay.setAttribute("aria-modal", "true");
  overlay.setAttribute(
    "aria-label",
    request.mode === "edit" ? "编辑画板" : "新建画板",
  );
  overlay.style.position = "fixed";
  overlay.style.inset = "0";
  overlay.style.zIndex = "9999";
  overlay.style.display = "flex";
  overlay.style.flexDirection = "column";
  overlay.style.background = "var(--gota-bg, #ffffff)";
  overlay.style.color = "var(--gota-fg, #222222)";

  const stage = doc.createElement("div");
  stage.className = "gota-embedded-drawing-stage";
  stage.setAttribute("data-testid", "embedded-drawing-designer-host");
  stage.style.position = "relative";
  stage.style.flex = "1 1 auto";
  stage.style.minHeight = "0";
  stage.style.width = "100%";
  stage.style.height = "100%";
  stage.style.overflow = "hidden";

  const loadingOverlay = doc.createElement("div");
  loadingOverlay.className = "gota-embedded-drawing-loading";
  loadingOverlay.setAttribute("role", "status");
  loadingOverlay.setAttribute("aria-label", "正在加载画板工作台");
  const loadingCloseWrap = doc.createElement("div");
  loadingCloseWrap.className = "gota-embedded-drawing-loading-close";
  const loadingCloseBtn = doc.createElement("button");
  loadingCloseBtn.type = "button";
  loadingCloseBtn.className = "gota-embedded-drawing-btn";
  loadingCloseBtn.setAttribute("data-testid", "drawing-loading-close-btn");
  loadingCloseBtn.textContent = "关闭";
  loadingCloseWrap.appendChild(loadingCloseBtn);
  const loadingText = doc.createElement("p");
  loadingText.textContent = "正在加载画板设计器…";
  loadingOverlay.append(loadingCloseWrap, loadingText);

  const errorBanner = doc.createElement("div");
  errorBanner.className = "gota-embedded-drawing-error-banner";
  errorBanner.setAttribute("data-testid", "embedded-drawing-error-banner");
  errorBanner.hidden = true;
  const errorText = doc.createElement("span");
  errorText.className = "gota-embedded-drawing-error-text";
  const errorActions = doc.createElement("div");
  errorActions.className = "gota-embedded-drawing-error-actions";
  const retryBtn = doc.createElement("button");
  retryBtn.type = "button";
  retryBtn.className = "gota-embedded-drawing-btn";
  retryBtn.setAttribute("data-testid", "embedded-drawing-retry-btn");
  retryBtn.textContent = "重试加载";
  retryBtn.hidden = true;
  const discardBtn = doc.createElement("button");
  discardBtn.type = "button";
  discardBtn.className = "gota-embedded-drawing-btn is-danger";
  discardBtn.setAttribute("data-testid", "embedded-drawing-discard-btn");
  discardBtn.textContent = "放弃更改并关闭";
  errorActions.append(retryBtn, discardBtn);
  errorBanner.append(errorText, errorActions);

  overlay.append(stage, loadingOverlay, errorBanner);
  doc.body.appendChild(overlay);

  let mod: DrawingDesignerModuleLike | null = null;
  let designer: DrawingDesignerElementLike | null = null;
  let shadowObserver: MutationObserver | null = null;
  let loading = true;
  let loadFailed = false;
  let saving = false;
  let closed = false;
  let dirty = false;
  let preservedTitle = request.title ?? "";
  let latestSchema: Record<string, unknown> | null = null;
  let initialSchemaJson: string | null = null;
  let keydownHandler: ((ev: KeyboardEvent) => void) | null = null;
  let chromeNodes: {
    closeBtn: HTMLButtonElement;
    closeLabel: HTMLSpanElement;
    dirtyBadge: HTMLSpanElement;
  } | null = null;

  return new Promise<KdocDrawingEditorResult | null>((resolve) => {
    const finish = (result: KdocDrawingEditorResult | null) => {
      if (closed) return;
      closed = true;
      try {
        shadowObserver?.disconnect();
      } catch {
        // ignore
      }
      shadowObserver = null;
      chromeNodes = null;
      try {
        designer?.remove?.();
      } catch {
        // ignore
      }
      designer = null;
      if (keydownHandler) {
        doc.removeEventListener("keydown", keydownHandler, true);
        keydownHandler = null;
      }
      overlay.remove();
      resolve(result);
    };

    const syncChromeButtons = () => {
      if (!chromeNodes) return;
      chromeNodes.closeBtn.disabled = loading || saving;
      chromeNodes.closeLabel.textContent = saving ? "正在保存…" : "关闭";
      chromeNodes.dirtyBadge.hidden = !dirty;
    };

    const showError = (message: string, isLoadError = false) => {
      errorText.textContent = message;
      errorBanner.hidden = false;
      retryBtn.hidden = !isLoadError;
      discardBtn.textContent = isLoadError ? "关闭" : "放弃更改并关闭";
    };

    const clearError = () => {
      errorText.textContent = "";
      errorBanner.hidden = true;
    };

    const save = async (): Promise<KdocDrawingEditorResult | null> => {
      if (saving || loading || !mod || !designer) return null;
      saving = true;
      clearError();
      syncChromeButtons();
      try {
        const rawSchema =
          latestSchema ?? designer.viewSchema ?? mod.createEmptyViewSchema();
        const prepared = mod.prepareViewSchema(rawSchema);
        if (!prepared.ok) {
          throw new Error(prepared.error?.message || "画板数据结构校验失败");
        }
        const candidateJson = JSON.stringify(prepared.schema);
        // Close-to-save: skip creating an empty revision if nothing changed.
        if (initialSchemaJson !== null && candidateJson === initialSchemaJson) {
          saving = false;
          syncChromeButtons();
          finish(null);
          return null;
        }
        if (typeof Blob === "function" && new Blob([candidateJson]).size > MAX_SCHEMA_BYTES) {
          throw new Error("画板模型 JSON 超出 4 MiB 上限，请精简画布后再保存");
        }

        const title = preservedTitle.trim();
        const bundleTarget: DrawingDesignerElementLike = {
          viewSchema: rawSchema,
          toSvg:
            typeof designer.toSvg === "function"
              ? (opts) => designer!.toSvg!(opts)
              : undefined,
        };
        const bundle = await prepareDrawingBundle(bundleTarget, mod, { title });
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
        dirty = false;
        saving = false;
        syncChromeButtons();
        const result: KdocDrawingEditorResult = {
          drawingId: saved.drawing_id,
          version: saved.version,
          ...(saved.title ?? title ? { title: saved.title ?? title } : {}),
        };
        finish(result);
        return result;
      } catch (err) {
        saving = false;
        syncChromeButtons();
        showError(err instanceof Error ? err.message : "画板保存失败", false);
        return null;
      }
    };

    const requestClose = () => {
      if (saving) return;
      if (loadFailed || loading) {
        finish(null);
        return;
      }
      if (dirty) {
        void save();
        return;
      }
      finish(null);
    };

    const activeModalTheme = () =>
      host.theme ??
      resolveEffectiveTheme({
        themeMode: host.themeMode,
        lightTheme: DEFAULT_LIGHT_THEME,
        darkTheme: DEFAULT_DARK_THEME,
      });

    const applyDesignerCustomChrome = (el: DrawingDesignerElementLike) => {
      const root = el.shadowRoot;
      if (!root) return;

      if (!root.querySelector('style[data-gota-chrome="true"]')) {
        const styleEl = doc.createElement("style");
        styleEl.setAttribute("data-gota-chrome", "true");
        styleEl.textContent = EMBEDDED_DESIGNER_CHROME_CSS;
        root.appendChild(styleEl);
      }
      syncDrawingDesignerShadowTheme(el, doc, activeModalTheme());

      const commandBar = root.querySelector(".command-bar") as HTMLElement | null;
      if (!commandBar) return;

      if (!commandBar.querySelector('[data-role="gota-drawing-actions"]')) {
        const group = doc.createElement("div");
        group.className = "gota-drawing-chrome-actions";
        group.setAttribute("data-role", "gota-drawing-actions");

        const closeBtn = doc.createElement("button");
        closeBtn.type = "button";
        closeBtn.className = "gota-drawing-chrome-btn gota-drawing-chrome-close";
        closeBtn.setAttribute("data-testid", "drawing-close-btn");
        closeBtn.setAttribute("aria-label", "关闭画板");
        closeBtn.title = "关闭并保存修改";
        const closeLabel = doc.createElement("span");
        closeLabel.textContent = "关闭";
        closeBtn.append(createDesignerCloseIcon(doc), closeLabel);
        closeBtn.addEventListener("click", () => {
          requestClose();
        });

        const dirtyBadge = doc.createElement("span");
        dirtyBadge.className = "gota-drawing-dirty-badge";
        dirtyBadge.setAttribute("data-testid", "drawing-unsaved-badge");
        dirtyBadge.textContent = "未保存";
        dirtyBadge.hidden = true;

        group.append(closeBtn, dirtyBadge);
        if (typeof commandBar.prepend === "function") {
          commandBar.prepend(group);
        } else {
          commandBar.insertBefore(group, commandBar.firstChild);
        }
        chromeNodes = { closeBtn, closeLabel, dirtyBadge };
      }

      syncChromeButtons();
    };

    loadingCloseBtn.addEventListener("click", () => requestClose());
    discardBtn.addEventListener("click", () => finish(null));
    retryBtn.addEventListener("click", () => {
      void bootstrap();
    });

    const onKeyDown = (ev: KeyboardEvent) => {
      if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === "s") {
        ev.preventDefault();
        ev.stopPropagation();
        void save();
        return;
      }
      if (ev.key === "Escape") {
        if (hasOpenNestedDialog(doc, designer)) return;
        ev.preventDefault();
        ev.stopPropagation();
        requestClose();
      }
    };
    keydownHandler = onKeyDown;
    doc.addEventListener("keydown", onKeyDown, true);

    const bootstrap = async () => {
      loading = true;
      loadFailed = false;
      dirty = false;
      initialSchemaJson = null;
      latestSchema = null;
      clearError();
      loadingOverlay.hidden = false;
      try {
        shadowObserver?.disconnect();
      } catch {
        // ignore
      }
      shadowObserver = null;
      chromeNodes = null;
      try {
        designer?.remove?.();
      } catch {
        // ignore
      }
      designer = null;
      stage.innerHTML = "";

      try {
        mod = await (options.loadDesigner ?? defaultLoadDesigner)();
        if (closed) return;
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
              if (!preservedTitle && loaded?.title) {
                preservedTitle = loaded.title;
              }
            }
          } catch {
            // Start with empty schema when the stored revision is unavailable.
          }
        }
        if (closed) return;
        const normalized = normalizeDrawingSchema(initialSchema, mod);
        latestSchema = normalized;
        const preparedInitial = mod.prepareViewSchema(normalized);
        initialSchemaJson = preparedInitial.ok
          ? JSON.stringify(preparedInitial.schema)
          : null;

        const el = (options.createDesignerElement ?? defaultCreateDesignerElement)(doc);
        if (el.style) {
          el.style.display = "block";
          el.style.width = "100%";
          el.style.height = "100%";
          el.style.setProperty?.("--drawing-board-designer-border-radius", "0px");
          el.style.setProperty?.("--drawing-board-designer-border-color", "transparent");
        }
        el.modelElements = [];
        el.viewSchema = normalized;
        const themeDef = activeModalTheme();
        el.config = buildDesignerConfig(
          themeDef.mode,
          host.locale,
          themeDef.tokens.accent,
        );
        applyThemeToDrawingDesigner(el, themeDef);
        el.addEventListener?.("schema-change", (event: Event) => {
          const detail = (
            event as CustomEvent<{ schema?: Record<string, unknown>; reason?: string }>
          ).detail;
          if (detail?.schema && typeof detail.schema === "object") {
            latestSchema = detail.schema;
          }
          if (
            detail?.reason !== "revert" &&
            detail?.reason !== "schema-migration"
          ) {
            dirty = true;
            syncChromeButtons();
          }
        });
        el.addEventListener?.("dirty-change", (event: Event) => {
          const detail = (event as CustomEvent<{ hasUnsavedChanges?: boolean }>).detail;
          if (typeof detail?.hasUnsavedChanges === "boolean") {
            dirty = detail.hasUnsavedChanges;
            syncChromeButtons();
          }
        });
        stage.appendChild(el as unknown as Node);
        designer = el;

        applyDesignerCustomChrome(el);
        if (el.shadowRoot && typeof MutationObserver !== "undefined") {
          shadowObserver = new MutationObserver(() => {
            if (!closed && designer) {
              applyDesignerCustomChrome(designer);
            }
          });
          shadowObserver.observe(el.shadowRoot, {
            childList: true,
            subtree: false,
          });
        }
        try {
          await el.updateComplete;
        } catch {
          // ignore
        }
        if (closed) return;
        applyDesignerCustomChrome(el);
        loading = false;
        loadingOverlay.hidden = true;
        syncChromeButtons();
      } catch (err) {
        if (closed) return;
        loading = false;
        loadFailed = true;
        loadingOverlay.hidden = true;
        showError(
          err instanceof Error ? err.message : "画板组件或版本数据加载失败",
          true,
        );
      }
    };

    void bootstrap();
  });
}
