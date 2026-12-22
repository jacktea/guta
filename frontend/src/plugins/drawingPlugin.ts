import { isValidSha256AssetId } from "../editorConfig.ts";
import type {
  ActiveNodePayload,
  ConflictPayload,
  DocumentPlugin,
  DocumentPluginInstance,
  DocumentPluginInstanceWithHooks,
  PluginConflictResult,
  PluginDirtyPayload,
  PluginDirtySnapshot,
  PluginHostContext,
  SaveAckPayload,
} from "./types.ts";
import {
  buildDesignerConfig,
  parseDrawingSchemaJson,
  prepareDrawingBundle,
  type DrawingDesignerElementLike,
  type DrawingDesignerModuleLike,
} from "./drawingShared.ts";

export interface DrawingPluginOptions {
  loadDesigner?: () => Promise<DrawingDesignerModuleLike>;
  createDesignerElement?: (doc: Document) => DrawingDesignerElementLike;
}

interface DrawingConflictNode {
  title?: string;
  preview_svg_asset_id?: string;
  preview_png_asset_id?: string;
  blob_asset_id?: string;
  blob?: { asset_id?: string; filename?: string };
  [key: string]: unknown;
}

interface DrawingConflictMerge {
  conflict_id?: string;
  node_id?: string;
  local?: DrawingConflictNode | null;
  remote?: DrawingConflictNode | null;
  drawing?: {
    local_preview_svg_asset_id?: string;
    remote_preview_svg_asset_id?: string;
    local_preview_png_asset_id?: string;
    remote_preview_png_asset_id?: string;
    local_preview_svg_available?: boolean;
    remote_preview_svg_available?: boolean;
    remote_preview_svg_error?: string;
    [key: string]: unknown;
  } | null;
  [key: string]: unknown;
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

function previewSrc(assetId: string | undefined): string | null {
  if (!isValidSha256AssetId(assetId)) return null;
  return `mygo://asset/${assetId.toLowerCase()}`;
}

function extractConflictMerge(payload: ConflictPayload): DrawingConflictMerge | null {
  const direct = payload.conflict_merge as DrawingConflictMerge | null | undefined;
  if (direct && typeof direct === "object") return direct;
  const nested = (payload.payload as { conflict_merge?: DrawingConflictMerge } | undefined)
    ?.conflict_merge;
  if (nested && typeof nested === "object") return nested;
  return null;
}

export function createDrawingPlugin(
  options: DrawingPluginOptions = {},
): DocumentPlugin {
  const loadDesigner = options.loadDesigner ?? defaultLoadDesigner;
  const createDesignerElement =
    options.createDesignerElement ?? defaultCreateDesignerElement;

  return {
    id: "drawing",
    match: (node) => (node.doc_type ?? "").toLowerCase() === "drawing",
    capabilities: {
      editable: true,
      supportsConflictMerge: true,
      supportsAnchorJump: false,
    },
    async mount(container, host) {
      return mountDrawingPlugin(container, host, {
        loadDesigner,
        createDesignerElement,
      });
    },
  };
}

async function mountDrawingPlugin(
  container: HTMLElement,
  host: PluginHostContext,
  deps: Required<DrawingPluginOptions>,
): Promise<DocumentPluginInstance> {
  const doc = container.ownerDocument;
  const root = doc.createElement("div");
  root.className = "gota-drawing-plugin";
  root.setAttribute("data-plugin-id", "drawing");
  root.style.display = "flex";
  root.style.flexDirection = "column";
  root.style.width = "100%";
  root.style.height = "100%";
  root.style.minHeight = "0";
  root.style.boxSizing = "border-box";

  const toolbar = doc.createElement("div");
  toolbar.className = "gota-drawing-toolbar";
  toolbar.style.display = "flex";
  toolbar.style.alignItems = "center";
  toolbar.style.gap = "8px";
  toolbar.style.padding = "6px 12px";
  toolbar.style.borderBottom = "1px solid var(--gota-border, #e4e4e4)";
  toolbar.style.flex = "0 0 auto";

  const titleEl = doc.createElement("strong");
  titleEl.className = "gota-drawing-title";
  titleEl.style.flex = "1";
  titleEl.style.minWidth = "0";
  titleEl.style.overflow = "hidden";
  titleEl.style.textOverflow = "ellipsis";
  titleEl.style.whiteSpace = "nowrap";

  const statusEl = doc.createElement("span");
  statusEl.className = "gota-drawing-status";
  statusEl.setAttribute("data-testid", "drawing-save-status");
  statusEl.style.fontSize = "12px";
  statusEl.style.color = "var(--gota-muted, #707070)";

  const saveBtn = doc.createElement("button");
  saveBtn.type = "button";
  saveBtn.className = "gota-drawing-save";
  saveBtn.setAttribute("data-testid", "drawing-save-button");
  saveBtn.textContent = "保存";
  saveBtn.addEventListener("click", () => {
    void saveNow();
  });
  toolbar.append(titleEl, statusEl, saveBtn);

  const stage = doc.createElement("div");
  stage.className = "gota-drawing-stage";
  stage.setAttribute("data-testid", "drawing-stage");
  stage.style.position = "relative";
  stage.style.flex = "1 1 auto";
  stage.style.minHeight = "0";
  stage.style.overflow = "hidden";

  root.append(toolbar, stage);
  container.appendChild(root);

  let payload: ActiveNodePayload | null = null;
  let mod: DrawingDesignerModuleLike | null = null;
  let designer: DrawingDesignerElementLike | null = null;
  let dirty = false;
  let editSeq = 0;
  let currentRev = 0;
  let currentTitle = "";
  let saving = false;
  let conflictResult: { conflict_id: string; action: string } | null = null;

  const setStatus = (text: string) => {
    statusEl.textContent = text;
  };

  const markDirty = () => {
    dirty = true;
    editSeq += 1;
    setStatus("未保存");
    if (payload?.doc_id) {
      host.notifyDirty(payload.doc_id);
    }
  };

  const syncDesignerDirty = (): boolean => {
    if (designer?.hasUnsavedChanges === true && !dirty) {
      markDirty();
    }
    return dirty;
  };

  const cleanupDesigner = () => {
    if (designer) {
      try {
        designer.remove?.();
      } catch {
        // ignore teardown errors
      }
      designer = null;
    }
    stage.innerHTML = "";
  };

  const saveNow = async () => {
    if (saving) return;
    saving = true;
    try {
      const res = await host.bridgeCall<{ saved?: boolean }>(
        "HostBridge.FlushActiveDocument",
      );
      if (res?.saved) {
        setStatus("已保存");
      }
    } catch (err) {
      setStatus(err instanceof Error ? err.message : "保存失败");
    } finally {
      saving = false;
    }
  };

  const onKeyDown = (ev: KeyboardEvent) => {
    if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === "s") {
      ev.preventDefault();
      ev.stopPropagation();
      void saveNow();
    }
  };
  root.addEventListener("keydown", onKeyDown, true);

  const renderConflictView = async (conflictPayload: ConflictPayload) => {
    cleanupDesigner();
    root.style.height = "";
    stage.innerHTML = "";
    const merge = extractConflictMerge(conflictPayload);
    if (!merge) {
      const empty = doc.createElement("div");
      empty.setAttribute("data-testid", "drawing-conflict-view");
      empty.textContent = "冲突数据不可用";
      stage.appendChild(empty);
      return;
    }
    const conflictId = merge.conflict_id ?? "";
    const localNode = merge.local ?? null;
    const remoteNode = merge.remote ?? null;
    const drawing = merge.drawing ?? {};
    const localSVG =
      drawing.local_preview_svg_available === false
        ? null
        : (previewSrc(drawing.local_preview_svg_asset_id) ??
          previewSrc(localNode?.preview_svg_asset_id));
    const remoteSVG =
      drawing.remote_preview_svg_available === false
        ? null
        : (previewSrc(drawing.remote_preview_svg_asset_id) ??
          previewSrc(remoteNode?.preview_svg_asset_id));
    const remoteSVGError =
      typeof drawing.remote_preview_svg_error === "string"
        ? drawing.remote_preview_svg_error.trim()
        : "";

    const wrapper = doc.createElement("div");
    wrapper.className = "gota-drawing-conflict";
    wrapper.setAttribute("data-testid", "drawing-conflict-view");
    wrapper.setAttribute("data-conflict-id", conflictId);
    wrapper.style.display = "flex";
    wrapper.style.flexDirection = "column";
    wrapper.style.gap = "10px";
    wrapper.style.padding = "12px";
    wrapper.style.height = "100%";
    wrapper.style.boxSizing = "border-box";
    wrapper.style.overflow = "auto";

    const heading = doc.createElement("h2");
    heading.textContent = "画板冲突对比";
    heading.style.margin = "0";
    wrapper.appendChild(heading);

    const compare = doc.createElement("div");
    compare.className = "gota-drawing-conflict-compare";
    compare.style.display = "grid";
    compare.style.gridTemplateColumns = "1fr 1fr";
    compare.style.gap = "10px";
    compare.style.minHeight = "240px";

    const makeSide = (
      label: string,
      src: string | null,
      node: DrawingConflictNode | null,
      testId: string,
      missingNote = "无 SVG 预览快照",
    ) => {
      const panel = doc.createElement("section");
      panel.className = "gota-drawing-conflict-side";
      panel.setAttribute("data-testid", testId);
      panel.style.border = "1px solid var(--gota-border, #e4e4e4)";
      panel.style.borderRadius = "8px";
      panel.style.padding = "8px";
      panel.style.display = "flex";
      panel.style.flexDirection = "column";
      panel.style.gap = "6px";
      panel.style.minWidth = "0";
      const h3 = doc.createElement("h3");
      h3.textContent = `${label}${node?.title ? ` · ${node.title}` : ""}`;
      h3.style.margin = "0";
      h3.style.fontSize = "13px";
      panel.appendChild(h3);
      if (src) {
        const img = doc.createElement("img");
        img.className = "gota-drawing-conflict-svg";
        img.src = src;
        img.alt = label;
        img.style.width = "100%";
        img.style.height = "auto";
        img.style.maxHeight = "420px";
        img.style.objectFit = "contain";
        img.style.background = "#fff";
        panel.appendChild(img);
      } else {
        const missing = doc.createElement("p");
        missing.textContent = missingNote;
        missing.style.color = "var(--gota-muted, #707070)";
        panel.appendChild(missing);
      }
      return panel;
    };

    compare.append(
      makeSide("本地 (Local)", localSVG, localNode, "drawing-conflict-local"),
      makeSide(
        "远端 (Remote)",
        remoteSVG,
        remoteNode,
        "drawing-conflict-remote",
        remoteSVGError ? `远端 SVG 预览不可用：${remoteSVGError}` : "无 SVG 预览快照",
      ),
    );
    wrapper.appendChild(compare);

    const actions = doc.createElement("div");
    actions.className = "gota-drawing-conflict-actions";
    actions.style.display = "flex";
    actions.style.gap = "8px";
    actions.style.flexWrap = "wrap";

    const actionButton = (
      action: string,
      label: string,
      testId: string,
    ) => {
      const btn = doc.createElement("button");
      btn.type = "button";
      btn.setAttribute("data-testid", testId);
      btn.setAttribute("data-action", action);
      btn.textContent = label;
      btn.addEventListener("click", () => {
        void resolveConflict(action);
      });
      return btn;
    };

    const resolveConflict = async (action: string) => {
      conflictResult = { conflict_id: conflictId, action };
      setStatus(`处理中: ${action}`);
      try {
        await host.bridgeCall(
          "HostBridge.ResolveConflictAction",
          conflictId,
          action,
        );
        setStatus("冲突已解决");
        try {
          const active = await host.bridgeCall<ActiveNodePayload>(
            "HostBridge.GetActiveDocument",
          );
          if (active?.has_document && active.doc_id === merge.node_id) {
            await load(active);
          }
        } catch {
          // Host refresh is best-effort; the native shell also pushes updates.
        }
      } catch (err) {
        setStatus(err instanceof Error ? err.message : "冲突解决失败");
      }
    };

    actions.append(
      actionButton("keep_local", "保留本地", "drawing-conflict-keep-local"),
      actionButton("take_remote", "采用远端", "drawing-conflict-take-remote"),
      actionButton("save_as_copy", "另存为新画板副本", "drawing-conflict-save-copy"),
    );
    wrapper.appendChild(actions);
    stage.appendChild(wrapper);
  };

  const loadDesignerSchema = async (next: ActiveNodePayload) => {
    const fromPayload = next.payload?.schema_json;
    if (typeof fromPayload === "string") {
      const parsed = parseDrawingSchemaJson(fromPayload);
      if (parsed) return parsed;
    }
    if (next.doc_id) {
      try {
        const res = await host.bridgeCall<{ schema_json?: string }>(
          "HostBridge.GetDrawingSchema",
          next.doc_id,
        );
        const parsed = parseDrawingSchemaJson(res?.schema_json);
        if (parsed) return parsed;
      } catch {
        // Fall through to optional blob fetch / empty schema.
      }
    }
    if (next.blob_url) {
      try {
        const resp = await fetch(next.blob_url);
        if (resp.ok) {
          const parsed = parseDrawingSchemaJson(await resp.text());
          if (parsed) return parsed;
        }
      } catch {
        // ignore; use empty schema
      }
    }
    return null;
  };

  const load = async (next: ActiveNodePayload) => {
    payload = next;
    currentRev = Number.isFinite(next.rev) ? next.rev : 0;
    currentTitle = next.title ?? "";
    dirty = false;
    editSeq = 0;
    conflictResult = null;
    titleEl.textContent = currentTitle || "Drawing";
    root.style.height = "100%";
    if (next.view_mode === "conflict" || next.view_mode === "diff" || next.conflict_merge) {
      await renderConflictView(next as unknown as ConflictPayload);
      return;
    }
    cleanupDesigner();
    setStatus("加载中…");
    mod = await deps.loadDesigner();
    mod.defineDrawingBoardDesigner?.();
    const loaded = await loadDesignerSchema(next);
    const initialSchema = loaded ?? mod.createEmptyViewSchema();

    const el = deps.createDesignerElement(doc);
    if (el.style) {
      el.style.display = "block";
      el.style.width = "100%";
      el.style.height = "100%";
    }
    el.modelElements = [];
    el.viewSchema = initialSchema;
    el.config = buildDesignerConfig(host.themeMode, host.locale);
    el.addEventListener?.("schema-change", (event: Event) => {
      const detail = (event as CustomEvent<{ schema?: Record<string, unknown>; reason?: string }>).detail;
      if (detail?.reason !== "revert" && detail?.reason !== "schema-migration") {
        markDirty();
      }
    });
    el.addEventListener?.("dirty-change", (event: Event) => {
      const detail = (event as CustomEvent<{ hasUnsavedChanges?: boolean }>).detail;
      if (typeof detail?.hasUnsavedChanges === "boolean") {
        if (detail.hasUnsavedChanges && !dirty) {
          markDirty();
        } else if (!detail.hasUnsavedChanges) {
          dirty = false;
          setStatus("");
        }
      }
    });
    stage.appendChild(el as unknown as Node);
    designer = el;
    try {
      await el.updateComplete;
    } catch {
      // custom element may not expose updateComplete in lightweight hosts
    }
    setStatus("");
  };

  const instance: DocumentPluginInstanceWithHooks = {
    async load(next: ActiveNodePayload) {
      await load(next);
    },
    probeDirty(): PluginDirtySnapshot {
      const isDirty = syncDesignerDirty();
      return {
        doc_id: payload?.doc_id ?? "",
        doc_type: "drawing",
        dirty: isDirty,
        edit_seq: editSeq,
        scroll_top: host.getScrollTop?.() ?? 0,
        view_state: { scrollTop: host.getScrollTop?.() ?? 0 },
        rev: currentRev,
        kdoc: null,
        dirty_payload: null,
      };
    },
    async flush(): Promise<PluginDirtyPayload | null> {
      if (!syncDesignerDirty() || !designer || !mod) return null;
      const bundle = await prepareDrawingBundle(designer, mod, {
        title: currentTitle,
      });
      return bundle;
    },
    ackSaved(ack: SaveAckPayload) {
      if (ack.doc_id && payload?.doc_id && ack.doc_id !== payload.doc_id) {
        return;
      }
      if (Number.isFinite(ack.rev)) currentRev = ack.rev;
      if (ack.edit_seq >= editSeq) {
        dirty = false;
        setStatus("已保存");
      } else {
        dirty = true;
        if (payload?.doc_id) host.notifyDirty(payload.doc_id);
      }
    },
    getViewState() {
      return {
        scrollTop: host.getScrollTop?.() ?? 0,
        mode: payload?.view_mode ?? "view",
      };
    },
    applyHostPreferences(): void {
      if (!designer) return;
      const themeMode = host.themeMode === "dark" ? "dark" : "light";
      designer.config = buildDesignerConfig(themeMode, host.locale);
      try {
        designer.setTheme?.({ mode: themeMode });
      } catch {
        // Older designer builds may not expose setTheme.
      }
    },
    scrollToAnchor() {
      return false;
    },
    async renderConflict(conflictPayload: ConflictPayload) {
      await renderConflictView(conflictPayload);
    },
    getConflictResult(): PluginConflictResult | null {
      return conflictResult
        ? (conflictResult as unknown as PluginConflictResult)
        : null;
    },
    applyHostDocument(next: ActiveNodePayload) {
      if (!next || !next.has_document) {
        return false;
      }
      const sameDoc = payload?.doc_id === next.doc_id;
      const nextConflict =
        next.view_mode === "conflict" ||
        next.view_mode === "diff" ||
        Boolean(next.conflict_merge);
      const currentConflict =
        payload?.view_mode === "conflict" ||
        payload?.view_mode === "diff" ||
        Boolean(payload?.conflict_merge);
      if (
        !sameDoc ||
        nextConflict ||
        currentConflict ||
        (payload && payload.rev !== next.rev)
      ) {
        void load(next);
        return true;
      }
      payload = next;
      currentTitle = next.title ?? currentTitle;
      titleEl.textContent = currentTitle || "Drawing";
      return true;
    },
    refreshHostDocument(next: ActiveNodePayload) {
      if (!next || !next.has_document) return false;
      if (dirty) return false;
      void load(next);
      return true;
    },
    unmount() {
      root.removeEventListener("keydown", onKeyDown, true);
      cleanupDesigner();
      root.remove();
    },
  };

  return instance;
}

export const drawingPlugin: DocumentPlugin = createDrawingPlugin();
