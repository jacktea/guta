import type { KdocDiffMergeChoice } from "@docfabric/kdoc-editor-bundle/diff";
import {
  PDFJS_STATIC_BASE,
  pdfJsResources,
  pdfToolsResources,
  type PdfJsResourceOptions,
} from "./pdfResources.ts";
import type { ConflictMergePayload } from "../conflictMerge.ts";
import {
  DEFAULT_DARK_THEME,
  DEFAULT_LIGHT_THEME,
  applyThemeToPdfViewer,
  resolveEffectiveTheme,
} from "../theme.ts";
import {
  applyAnnotationConflictChoices,
  buildPdfDataFromViewer,
  emptyPdfData,
  mergePdfAnnotationsData,
  parsePageAnchor,
  pdfIdKey,
  type PDFAnnotationChoices,
  type PDFMigrationConflictViewItem,
} from "./pdfAnnotations.ts";
import type {
  ActiveNodeDescriptor,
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

export const PDF_PLUGIN_ID = "pdf";
export const PDF_HOST_LOCALE = "zh-CN";

export {
  PDFJS_STATIC_BASE,
  pdfJsResources,
  type PdfJsResourceOptions,
} from "./pdfResources.ts";

export function isPdfDescriptor(node: ActiveNodeDescriptor): boolean {
  const docType = String(node.doc_type ?? "").trim().toLowerCase();
  if (docType !== "file") return false;
  const mime = String(node.mime_type ?? "").trim().toLowerCase().split(";")[0];
  if (mime === "application/pdf") return true;
  if (!mime) {
    const name = String(node.filename ?? "").trim().toLowerCase();
    return name.endsWith(".pdf");
  }
  return false;
}

export function resolvePdfTheme(host: PluginHostContext, prefersDark?: boolean): string {
  const mode = String(host.themeMode ?? "system").trim().toLowerCase();
  if (mode === "dark") return "dark";
  if (mode === "light") return "light";
  let dark = prefersDark;
  if (dark === undefined && typeof window !== "undefined" && typeof window.matchMedia === "function") {
    try {
      dark = window.matchMedia("(prefers-color-scheme: dark)").matches;
    } catch {
      dark = false;
    }
  }
  return dark ? "dark" : "light";
}

export interface BuildPdfViewerConfigOptions {
  theme?: string;
  source?: string;
}

/**
 * Host-owned pdf-viewer configuration: localStorage disabled, first-phase
 * features fixed (no pageEditing/watermarks/dragAndDrop), host locale,
 * host shortcut passthrough, and no PDF tools WASM URL.
 */
export function resolvePdfLocale(host: PluginHostContext): string {
  const raw = String(host.locale ?? "").trim();
  return raw || PDF_HOST_LOCALE;
}

export function buildPdfViewerConfig(
  host: PluginHostContext,
  options: BuildPdfViewerConfigOptions = {},
): Record<string, unknown> {
  const theme = options.theme ?? resolvePdfTheme(host);
  return {
    persistence: "none",
    locale: resolvePdfLocale(host),
    theme,
    features: {
      annotations: true,
      comments: true,
      watermarks: false,
      export: true,
      print: true,
      thumbnails: true,
      outline: true,
      documentInfo: true,
      pageEditing: false,
      history: true,
      zoom: true,
      rotation: true,
      textSelection: true,
      keyboardShortcuts: true,
      dragAndDrop: false,
    },
    annotations: {
      autoSave: false,
    },
    layout: {
      toolbarPosition: "top",
      leftPanelVisible: true,
      rightPanelVisible: true,
      pageIndicator: true,
      header: false,
    },
    toolbar: {
      openFile: false,
      modeSwitcher: false,
      themeToggle: false,
      saveExport: false,
      zoomControls: true,
      scaleModeSelector: true,
      rotateButton: true,
    },
    layoutMode: {
      layout: "full",
      pageIndicator: {
        items: ["pageNo", "sep", "pageTotal"],
      },
      header: {
        visible: false,
        modes: ["preview"],
        buttons: [],
      },
      modes: {
        preview: {
          toolbar: [
            { key: "sidebar", pos: "left" },
            {
              pos: "center",
              container: "segment",
              children: [
                { key: "select", pos: "center" },
                { key: "pan", pos: "center" },
              ],
            },
            { key: "zoomControls", pos: "center" },
            {
              pos: "center",
              container: "segment",
              children: [
                { key: "fitPage", pos: "center" },
                { key: "fitWidth", pos: "center" },
                { key: "fitActual", pos: "center" },
              ],
            },
            { key: "rotate", pos: "center" },
            { key: "annotations", pos: "right" },
            { key: "info", pos: "right" },
          ],
          features: {
            annotation: false,
            pageEditing: false,
          },
        },
      },
    },
    ignoredShortcuts: [...(host.shortcuts ?? [])],
    onHostShortcut: (shortcut: string, event: KeyboardEvent) => {
      host.emitHostShortcut?.(shortcut, event);
    },
  };
}

export interface PdfViewerLike {
  setConfig?: (config: Record<string, unknown>) => void;
  loadDocument: (source: string) => Promise<void>;
  importData?: (data: Record<string, unknown>) => Promise<void>;
  exportData: () => Promise<Record<string, unknown>>;
  exportPdf?: (embedWatermark?: boolean) => Promise<Uint8Array | ArrayBuffer>;
  getAnnotations?: () => unknown[];
  getCommentThreads?: () => unknown[];
  getState?: () => Record<string, unknown>;
  setPage?: (page: number) => void;
  subscribe?: (listener: (state: Record<string, unknown>) => void) => () => void;
  addEventListener: (type: string, listener: EventListenerOrEventListenerObject, options?: boolean | AddEventListenerOptions) => void;
  removeEventListener: (type: string, listener: EventListenerOrEventListenerObject, options?: boolean | AddEventListenerOptions) => void;
  remove?: () => void;
  style?: Partial<CSSStyleDeclaration>;
  scale?: number;
  rotation?: number;
  page?: number;
  [key: string]: unknown;
}

export interface PdfViewerModuleLike {
  setPdfJsResources?: (options: Partial<PdfJsResourceOptions>) => void;
  definePdfViewer?: () => void;
  PdfViewerElement?: unknown;
}

export interface PdfPluginOptions {
  baseUrl?: string;
  debounceMs?: number;
  pollMs?: number;
  loadModule?: () => Promise<PdfViewerModuleLike>;
  createViewer?: (
    doc: Document,
    module: PdfViewerModuleLike,
    resources: PdfJsResourceOptions,
  ) => PdfViewerLike;
  fetchImpl?: (input: string, init?: RequestInit) => Promise<Response>;
  setTimerFn?: (fn: () => void, ms: number) => ReturnType<typeof setTimeout>;
  clearTimerFn?: (id: ReturnType<typeof setTimeout>) => void;
}

interface LazyAssetFetchStatus {
  state?: string;
  object_ready?: boolean;
  bytes_downloaded?: number;
  total_bytes?: number;
  progress?: number;
  error?: string;
}

interface PDFConflictState {
  conflictId: string;
  baseMerged: Record<string, unknown>;
  conflicts: PDFMigrationConflictViewItem[];
  choices: PDFAnnotationChoices;
  error: string;
}

const DIRTY_EVENTS = [
  "annotation:added",
  "annotation:updated",
  "annotation:removed",
  "comment:added",
  "comment:updated",
  "comment:removed",
];

function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

function numberOrUndefined(value: unknown): number | undefined {
  if (typeof value === "number" && Number.isFinite(value)) return value;
  if (typeof value === "string" && value.trim() !== "") {
    const n = Number(value);
    if (Number.isFinite(n)) return n;
  }
  return undefined;
}

function bytesToBase64(bytes: Uint8Array): string {
  const g = globalThis as unknown as { btoa?: (s: string) => string };
  let binary = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  if (typeof g.btoa === "function") return g.btoa(binary);
  throw new Error("base64 encoder is unavailable");
}

async function defaultLoadModule(): Promise<PdfViewerModuleLike> {
  const mod = await import("@jacktea/pdf-viewer-component");
  return mod as unknown as PdfViewerModuleLike;
}

export function createPdfPlugin(options: PdfPluginOptions = {}): DocumentPlugin {
  return {
    id: PDF_PLUGIN_ID,
    match: isPdfDescriptor,
    capabilities: {
      editable: false,
      supportsConflictMerge: true,
      supportsAnchorJump: true,
    },
    async mount(container, host) {
      return mountPdfPlugin(container, host, options);
    },
  };
}

export const pdfPlugin: DocumentPlugin = createPdfPlugin();

async function mountPdfPlugin(
  container: HTMLElement,
  host: PluginHostContext,
  options: PdfPluginOptions,
): Promise<DocumentPluginInstance> {
  const doc = container.ownerDocument;
  const debounceMs = options.debounceMs ?? 250;
  const pollMs = options.pollMs ?? 180;
  const setTimer = options.setTimerFn ?? ((fn, ms) => setTimeout(fn, ms));
  const clearTimer = options.clearTimerFn ?? ((id) => clearTimeout(id));
  const editorBase = options.baseUrl ?? PDFJS_STATIC_BASE;
  const resources = {
    ...pdfJsResources(editorBase),
    tools: pdfToolsResources(editorBase),
  };

  const root = doc.createElement("div");
  root.className = "gota-pdf-plugin";
  root.setAttribute("data-plugin-id", PDF_PLUGIN_ID);
  root.style.display = "flex";
  root.style.flexDirection = "column";
  root.style.width = "100%";
  root.style.height = "100%";
  root.style.minHeight = "0";
  root.style.overflow = "hidden";

  const toolbar = doc.createElement("div");
  toolbar.className = "gota-pdf-toolbar";
  toolbar.setAttribute("data-testid", "pdf-toolbar");
  const titleInput = doc.createElement("input");
  titleInput.type = "text";
  titleInput.className = "gota-pdf-title gota-pdf-title-input";
  titleInput.setAttribute("data-testid", "pdf-title-input");
  titleInput.setAttribute("aria-label", "PDF 标题");
  titleInput.placeholder = "未命名";
  const statusEl = doc.createElement("span");
  statusEl.className = "gota-pdf-status";
  statusEl.setAttribute("data-testid", "pdf-status");
  const exportBtn = doc.createElement("button");
  exportBtn.type = "button";
  exportBtn.className = "gota-pdf-export";
  exportBtn.setAttribute("data-testid", "pdf-export-annotated");
  exportBtn.textContent = "导出带批注 PDF";
  toolbar.append(titleInput, statusEl, exportBtn);

  const conflictPanel = doc.createElement("div");
  conflictPanel.className = "gota-pdf-conflict";
  conflictPanel.setAttribute("data-testid", "pdf-conflict-panel");
  conflictPanel.hidden = true;

  const noticeEl = doc.createElement("div");
  noticeEl.className = "gota-pdf-notice";
  noticeEl.setAttribute("data-testid", "pdf-no-text-layer-notice");
  noticeEl.setAttribute("role", "status");
  noticeEl.hidden = true;

  const viewerHost = doc.createElement("div");
  viewerHost.className = "gota-pdf-viewer-host";
  viewerHost.style.flex = "1 1 0%";
  viewerHost.style.minHeight = "0";
  viewerHost.style.overflow = "hidden";
  viewerHost.style.position = "relative";

  root.append(toolbar, conflictPanel, noticeEl, viewerHost);
  container.appendChild(root);

  let viewer: PdfViewerLike | null = null;
  let currentPayload: ActiveNodePayload | null = null;
  let currentDocId = "";
  let currentRev = 0;
  let currentSourceName = "";
  let dirty = false;
  let editSeq = 0;
  let suppressDirty = true;
  let exportedData: Record<string, unknown> | null = null;
  let fallbackData: Record<string, unknown> | null = null;
  let debounceTimer: ReturnType<typeof setTimeout> | null = null;
  let loadToken = 0;
  let exporting = false;
  let moduleError = "";
  let conflictState: PDFConflictState | null = null;
  let lastViewState: Record<string, unknown> = {};
  let unsubscribeState: (() => void) | null = null;
  let themeMedia: MediaQueryList | null = null;
  let themeListener: ((ev: MediaQueryListEvent) => void) | null = null;
  let lastAppliedTitle = "";
  let titleTimer: ReturnType<typeof setTimeout> | null = null;
  const eventListeners: Array<{ type: string; listener: EventListener }> = [];

  const updateStatus = (text: string, isError = false) => {
    statusEl.textContent = text;
    statusEl.setAttribute("data-state", isError ? "error" : text ? "info" : "idle");
    if (isError) statusEl.setAttribute("data-error", "true");
    else statusEl.removeAttribute("data-error");
  };

  const clearTitleTimer = () => {
    if (titleTimer !== null) {
      clearTimer(titleTimer);
      titleTimer = null;
    }
  };

  const applyTitleText = (name: string, force = false) => {
    lastAppliedTitle = name;
    if (force || doc.activeElement !== titleInput) {
      titleInput.value = name;
    }
  };

  const updateTitle = (payload: ActiveNodePayload | null, force = false) => {
    const name = payload?.title || payload?.filename || "PDF";
    applyTitleText(name, force);
  };

  const commitTitleRename = (rawTitle: string) => {
    clearTitleTimer();
    const docId = currentDocId;
    if (!docId) return;
    const trimmed = rawTitle.trim();
    if (!trimmed) {
      titleInput.value = lastAppliedTitle;
      return;
    }
    if (trimmed === lastAppliedTitle) return;
    lastAppliedTitle = trimmed;
    if (currentPayload) {
      currentPayload = { ...currentPayload, title: trimmed };
    }
    if (host.renameNode) {
      void host.renameNode(docId, trimmed).catch(() => {
        // Host bridge may be unavailable in standalone preview.
      });
    } else {
      void host.bridgeCall("HostBridge.RenameNode", docId, trimmed).catch(() => {
        // Host bridge may be unavailable in standalone preview.
      });
    }
  };

  titleInput.addEventListener("input", () => {
    clearTitleTimer();
    const trimmed = titleInput.value.trim();
    if (!trimmed || trimmed === lastAppliedTitle) return;
    const docId = currentDocId;
    if (!docId) return;
    titleTimer = setTimer(() => {
      titleTimer = null;
      if (currentDocId !== docId) return;
      commitTitleRename(titleInput.value);
    }, 250);
  });
  titleInput.addEventListener("blur", () => {
    commitTitleRename(titleInput.value);
  });
  titleInput.addEventListener("keydown", (ev: KeyboardEvent) => {
    if (ev.isComposing) return;
    if (ev.key === "Enter") {
      ev.preventDefault();
      commitTitleRename(titleInput.value);
      titleInput.blur();
    } else if (ev.key === "Escape") {
      ev.preventDefault();
      clearTitleTimer();
      titleInput.value = lastAppliedTitle;
      titleInput.blur();
    }
  });

  const clearDebounce = () => {
    if (debounceTimer !== null) {
      clearTimer(debounceTimer);
      debounceTimer = null;
    }
  };

  const snapshotData = (): Record<string, unknown> => {
    if (fallbackData) return fallbackData;
    if (exportedData) return exportedData;
    if (viewer) return buildPdfDataFromViewer(viewer, currentSourceName || undefined);
    return emptyPdfData(currentSourceName || undefined);
  };

  const refreshExportedData = async (): Promise<Record<string, unknown> | null> => {
    if (!viewer) return null;
    const token = loadToken;
    const docIdAtStart = currentDocId;
    try {
      const data = await viewer.exportData();
      if (token !== loadToken || docIdAtStart !== currentDocId) return null;
      if (data && typeof data === "object") {
        exportedData = data;
        fallbackData = data;
        return data;
      }
    } catch (err) {
      updateStatus(`导出批注数据失败: ${errorMessage(err)}`, true);
    }
    return null;
  };

  let instance: DocumentPluginInstanceWithHooks;

  const scheduleDebouncedExport = () => {
    clearDebounce();
    debounceTimer = setTimer(() => {
      debounceTimer = null;
      void refreshExportedData();
    }, debounceMs);
  };

  const markDirty = () => {
    if (suppressDirty || !currentDocId || !viewer) return;
    dirty = true;
    editSeq += 1;
    fallbackData = buildPdfDataFromViewer(viewer, currentSourceName || undefined);
    host.notifyDirty(currentDocId);
    scheduleDebouncedExport();
  };

  const getViewState = (): Record<string, unknown> => {
    const state = viewer?.getState?.() ?? {};
    const page =
      numberOrUndefined(state.page) ??
      numberOrUndefined(viewer?.page) ??
      numberOrUndefined(lastViewState.page) ??
      1;
    const zoom =
      numberOrUndefined(state.scale) ??
      numberOrUndefined(viewer?.scale) ??
      numberOrUndefined(lastViewState.zoom) ??
      1;
    const rotation = numberOrUndefined(state.rotation) ?? numberOrUndefined(viewer?.rotation) ?? 0;
    const scaleMode =
      typeof state.scaleMode === "string"
        ? state.scaleMode
        : typeof lastViewState.scaleMode === "string"
          ? lastViewState.scaleMode
          : "page";
    const next = { page, zoom, rotation, scaleMode, scrollTop: 0 };
    lastViewState = next;
    return next;
  };

  const applyTheme = () => {
    if (!viewer) return;
    const resolvedMode = resolvePdfTheme(host);
    const config = buildPdfViewerConfig(host, {
      theme: resolvedMode,
      source: currentSourceName || undefined,
    });
    viewer.setConfig?.(config);
    const themeDef =
      host.theme ??
      resolveEffectiveTheme({
        themeMode: resolvedMode,
        lightTheme: DEFAULT_LIGHT_THEME,
        darkTheme: DEFAULT_DARK_THEME,
      });
    applyThemeToPdfViewer(viewer as unknown as HTMLElement, themeDef);
  };

  const setupThemeWatcher = () => {
    if (themeMedia || typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    if (String(host.themeMode ?? "system").toLowerCase() !== "system") return;
    try {
      themeMedia = window.matchMedia("(prefers-color-scheme: dark)");
      if (typeof themeMedia.addEventListener === "function") {
        themeListener = () => applyTheme();
        themeMedia.addEventListener("change", themeListener);
      }
    } catch {
      themeMedia = null;
      themeListener = null;
    }
  };

  const attachViewer = (el: PdfViewerLike) => {
    el.setConfig?.(
      buildPdfViewerConfig(host, {
        source: currentSourceName || undefined,
      }),
    );
    for (const type of DIRTY_EVENTS) {
      const listener: EventListener = () => markDirty();
      el.addEventListener(type, listener);
      eventListeners.push({ type, listener });
    }
    if (typeof el.subscribe === "function") {
      unsubscribeState = el.subscribe((state) => {
        if (!state || typeof state !== "object") return;
        lastViewState = {
          ...lastViewState,
          page: numberOrUndefined(state.page) ?? lastViewState.page,
          zoom: numberOrUndefined(state.scale) ?? lastViewState.zoom,
          rotation: numberOrUndefined(state.rotation) ?? lastViewState.rotation,
          scaleMode:
            typeof state.scaleMode === "string" ? state.scaleMode : lastViewState.scaleMode,
        };
      });
    }
  };

  const ensureViewer = async (): Promise<void> => {
    if (viewer) return;
    if (moduleError) throw new Error(moduleError);
    try {
      const module = await (options.loadModule ?? defaultLoadModule)();
      module.setPdfJsResources?.(resources);
      const created = options.createViewer
        ? options.createViewer(doc, module, resources)
        : (doc.createElement("pdf-viewer") as unknown as PdfViewerLike);
      if (created.style) {
        created.style.width = "100%";
        created.style.height = "100%";
        created.style.display = "block";
        created.style.setProperty?.("--pv-header-height", "0px");
      }
      viewerHost.appendChild(created as unknown as Node);
      viewer = created;
      attachViewer(created);
      setupThemeWatcher();
    } catch (err) {
      moduleError = `PDF 组件加载失败: ${errorMessage(err)}`;
      updateStatus(moduleError, true);
      throw new Error(moduleError);
    }
  };

  const showLazyAssetFetch = async (
    payload: ActiveNodePayload,
    token: number,
  ): Promise<boolean> => {
    const box = doc.createElement("div");
    box.className = "gota-pdf-lazy";
    box.setAttribute("data-testid", "pdf-lazy-fetch");
    const label = doc.createElement("p");
    label.className = "gota-pdf-lazy-status";
    label.textContent = "正在按需下载大 PDF 资产…";
    const progress = doc.createElement("progress");
    progress.max = 100;
    progress.value = 0;
    const cancelBtn = doc.createElement("button");
    cancelBtn.type = "button";
    cancelBtn.className = "gota-pdf-lazy-cancel";
    cancelBtn.setAttribute("data-testid", "pdf-lazy-cancel");
    cancelBtn.textContent = "取消";
    box.append(label, progress, cancelBtn);
    viewerHost.appendChild(box);

    let cancelled = false;
    cancelBtn.addEventListener("click", () => {
      cancelled = true;
      label.textContent = "已取消下载";
      progress.remove();
      cancelBtn.remove();
      void Promise.resolve(
        host.bridgeCall("HostBridge.CancelNodeAssetFetch", payload.doc_id),
      ).catch(() => {
        // Host may not support lazy fetch cancel.
      });
    });
    const wait = (ms: number) =>
      new Promise<void>((resolve) => {
        setTimer(() => resolve(), ms);
      });
    const applyStatus = (status: LazyAssetFetchStatus | null | undefined): "ready" | "failed" | "waiting" => {
      if (cancelled || token !== loadToken) return "failed";
      if (!status) return "waiting";
      const downloaded = Number(status.bytes_downloaded ?? 0);
      const total = Number(status.total_bytes ?? 0);
      if (total > 0) {
        progress.value = Math.max(0, Math.min(100, Math.round((downloaded / total) * 100)));
        label.textContent = `正在按需下载大 PDF 资产… ${Math.round((downloaded / total) * 100)}%`;
      }
      const state = String(status.state ?? "fetching");
      if (state === "ready" || status.object_ready) {
        label.textContent = "PDF 资产已就绪";
        progress.value = 100;
        return "ready";
      }
      if (state === "cancelled") {
        label.textContent = "已取消下载";
        return "failed";
      }
      if (state === "error" || state === "unavailable") {
        label.textContent = status.error || "按需下载失败";
        label.setAttribute("data-error", "true");
        return "failed";
      }
      return "waiting";
    };
    try {
      let status = await host.bridgeCall<LazyAssetFetchStatus>(
        "HostBridge.FetchNodeAsset",
        payload.doc_id,
      );
      for (;;) {
        if (cancelled || token !== loadToken) {
          return false;
        }
        const result = applyStatus(status);
        if (result === "ready") {
          box.remove();
          return true;
        }
        if (result === "failed") {
          if (!cancelled) {
            const retryBtn = doc.createElement("button");
            retryBtn.type = "button";
            retryBtn.setAttribute("data-testid", "pdf-lazy-retry");
            retryBtn.textContent = "重试";
            retryBtn.addEventListener("click", () => {
              box.remove();
              const latest = currentPayload ?? payload;
              void instance.load({ ...latest, object_ready: true });
            });
            box.appendChild(retryBtn);
          }
          return false;
        }
        await wait(pollMs);
        if (cancelled || token !== loadToken) {
          return false;
        }
        try {
          status = await host.bridgeCall<LazyAssetFetchStatus>(
            "HostBridge.GetAssetFetchStatus",
            payload.doc_id,
          );
        } catch {
          await wait(pollMs);
        }
      }
    } catch (err) {
      label.textContent = `按需下载失败: ${errorMessage(err)}`;
      label.setAttribute("data-error", "true");
      return false;
    }
  };

  const fetchAnnotationSidecar = async (assetId: string): Promise<Record<string, unknown>> => {
    const url = host.resolveAssetUrl(assetId);
    const fetchFn =
      options.fetchImpl ??
      (typeof globalThis.fetch === "function" ? globalThis.fetch.bind(globalThis) : null);
    if (!fetchFn) throw new Error("fetch is unavailable for annotation sidecar");
    const res = await fetchFn(url);
    if (res && typeof res === "object" && "ok" in res && res.ok === false) {
      throw new Error(`annotation sidecar request failed: ${res.status ?? "error"}`);
    }
    const data = await res.json();
    if (!data || typeof data !== "object") throw new Error("invalid annotation sidecar JSON");
    return data as Record<string, unknown>;
  };

  const renderConflictPanel = () => {
    conflictPanel.innerHTML = "";
    if (!conflictState) {
      conflictPanel.hidden = true;
      return;
    }
    conflictPanel.hidden = false;
    const heading = doc.createElement("div");
    heading.className = "gota-pdf-conflict-heading";
    heading.textContent = `PDF 批注冲突 ${conflictState.conflictId}`;
    conflictPanel.appendChild(heading);
    if (conflictState.conflicts.length === 0) {
      const auto = doc.createElement("p");
      auto.className = "gota-pdf-conflict-auto";
      auto.textContent = "已按批注/评论 ID 与更新时间自动合并";
      conflictPanel.appendChild(auto);
    }
    for (const rawItem of conflictState.conflicts) {
      const kind = rawItem.kind === "comment" ? "comment" : "annotation";
      const id = pdfIdKey(rawItem.id);
      if (!id) continue;
      const key = `${kind}:${id}`;
      const row = doc.createElement("div");
      row.className = "gota-pdf-conflict-row";
      row.setAttribute("data-conflict-key", key);
      const label = doc.createElement("span");
      label.className = "gota-pdf-conflict-label";
      const selected = conflictState.choices[key] ?? rawItem.default_choice ?? "local";
      label.textContent = `${kind} ${id} (${selected})`;
      const localBtn = doc.createElement("button");
      localBtn.type = "button";
      localBtn.setAttribute("data-choice", "local");
      localBtn.textContent = selected === "local" ? "本地 ✓" : "本地";
      const remoteBtn = doc.createElement("button");
      remoteBtn.type = "button";
      remoteBtn.setAttribute("data-choice", "remote");
      remoteBtn.textContent = selected === "remote" ? "远端 ✓" : "远端";
      const choose = (choice: "local" | "remote") => {
        if (!conflictState) return;
        conflictState.choices[key] = choice;
        conflictState.baseMerged = applyAnnotationConflictChoices(
          conflictState.baseMerged,
          conflictState.conflicts,
          conflictState.choices,
        );
        renderConflictPanel();
      };
      localBtn.addEventListener("click", () => choose("local"));
      remoteBtn.addEventListener("click", () => choose("remote"));
      row.append(label, localBtn, remoteBtn);
      conflictPanel.appendChild(row);
    }
    if (conflictState.error) {
      const errEl = doc.createElement("p");
      errEl.className = "gota-pdf-conflict-error";
      errEl.textContent = conflictState.error;
      conflictPanel.appendChild(errEl);
    }
  };

  const renderConflict = async (payload: ConflictPayload): Promise<void> => {
    const direct = payload.conflict_merge as ConflictMergePayload | null | undefined;
    const nested = (payload.payload as { conflict_merge?: ConflictMergePayload | null } | undefined)
      ?.conflict_merge;
    const mergePayload = direct ?? nested ?? null;
    if (!mergePayload || typeof mergePayload !== "object") {
      conflictState = null;
      renderConflictPanel();
      return;
    }
    const file = mergePayload.file ?? null;
    const mergeDetail = file?.annotations_merge ?? null;
    const rawConflicts = Array.isArray(mergeDetail?.conflicts) ? mergeDetail!.conflicts! : [];
    const conflicts: PDFMigrationConflictViewItem[] = rawConflicts.map((item) => ({
      kind: item.kind,
      id: item.id,
      target_annotation_id: item.target_annotation_id,
      page_index: item.page_index,
      local: item.local,
      remote: item.remote,
      default_choice: item.default_choice,
    }));
    let baseMerged: Record<string, unknown> | null = null;
    if (mergeDetail?.merged && typeof mergeDetail.merged === "object") {
      baseMerged = mergeDetail.merged;
    } else if (Array.isArray(mergeDetail?.conflicts)) {
      baseMerged = { version: "1.0", annotations: [], templates: [] };
    } else {
      baseMerged = { version: "1.0", annotations: [], templates: [] };
    }
    conflictState = {
      conflictId: String(mergePayload.conflict_id ?? ""),
      baseMerged,
      conflicts,
      choices: {},
      error: "",
    };
    // If the payload carries explicit local/remote PdfData, recompute the
    // merge locally so per-item decisions can be evaluated without server help.
    const localPdf = (mergePayload as unknown as { local_pdf_annotations?: unknown }).local_pdf_annotations;
    const remotePdf = (mergePayload as unknown as { remote_pdf_annotations?: unknown }).remote_pdf_annotations;
    if (localPdf && remotePdf) {
      const localMerge = mergePdfAnnotationsData(localPdf, remotePdf, {});
      conflictState.baseMerged = localMerge.merged;
      conflictState.conflicts = localMerge.conflicts;
    }
    renderConflictPanel();
  };

  const exportAnnotatedPDF = async (): Promise<void> => {
    if (exporting) return;
    exporting = true;
    exportBtn.disabled = true;
    updateStatus("正在导出带批注 PDF…");
    const docIdAtStart = currentDocId;
    try {
      if (!viewer || typeof viewer.exportPdf !== "function") {
        throw new Error("PDF viewer exportPdf is unavailable");
      }
      const exported = await viewer.exportPdf(false);
      const bytes =
        exported instanceof Uint8Array
          ? exported
          : exported instanceof ArrayBuffer
            ? new Uint8Array(exported)
            : new Uint8Array(exported as ArrayLike<number>);
      if (!bytes.length) throw new Error("导出结果为空");
      const base64 = bytesToBase64(bytes);
      const result = await host.bridgeCall<{ out_path?: string; byte_size?: number } | null>(
        "HostBridge.ExportAnnotatedPDF",
        {
          doc_id: docIdAtStart,
          data_base64: base64,
          filename: currentPayload?.filename ?? "",
        },
      );
      updateStatus(
        result?.out_path ? `已导出: ${result.out_path}` : "已导出带批注 PDF",
      );
    } catch (err) {
      updateStatus(`导出失败: ${errorMessage(err)}`, true);
    } finally {
      exporting = false;
      exportBtn.disabled = false;
    }
  };

  exportBtn.addEventListener("click", () => {
    void exportAnnotatedPDF();
  });

  const load = async (payload: ActiveNodePayload): Promise<void> => {
    const nextDocId = payload.doc_id || "";
    if (currentDocId && nextDocId !== currentDocId && dirty) {
      clearDebounce();
      await refreshExportedData();
    }
    loadToken += 1;
    const token = loadToken;
    clearDebounce();
    currentPayload = payload;
    currentDocId = nextDocId;
    currentRev = Number.isFinite(payload.rev) ? Number(payload.rev) : 0;
    currentSourceName = payload.filename || payload.title || "";
    dirty = false;
    editSeq = 0;
    suppressDirty = true;
    exportedData = null;
    fallbackData = null;
    if (!payload.conflict_merge) {
      conflictState = null;
      renderConflictPanel();
    }
    updateTitle(payload, true);
    const showNoTextNotice = Boolean(payload.no_text_layer);
    noticeEl.hidden = !showNoTextNotice;
    if (showNoTextNotice) {
      const noticeText =
        typeof payload.extraction_notice === "string" && payload.extraction_notice.trim()
          ? payload.extraction_notice.trim()
          : "未检测到文本层：该 PDF 为扫描件/图片型，首期暂不支持 OCR，仅索引标题与标签。";
      noticeEl.textContent = noticeText;
    } else {
      noticeEl.textContent = "";
    }
    updateStatus("正在加载 PDF…");
    for (const stale of Array.from(viewerHost.querySelectorAll(".gota-pdf-lazy"))) {
      stale.remove();
    }
    try {
      await ensureViewer();
      if (token !== loadToken) return;
      applyTheme();
      setupThemeWatcher();
      let loadPayload = payload;
      if (payload.object_ready === false) {
        updateStatus("PDF 资产尚未下载");
        const ready = await showLazyAssetFetch(payload, token);
        if (!ready || token !== loadToken) {
          if (token === loadToken && !statusEl.getAttribute("data-error")) {
            updateStatus("已取消下载大 PDF");
          }
          return;
        }
        loadPayload = { ...payload, object_ready: true };
      }
      if (!viewer) throw new Error("PDF viewer unavailable");
      const objectId = loadPayload.object_id ?? loadPayload.payload?.object_id;
      const assetUrl =
        loadPayload.object_url ||
        (objectId ? host.resolveAssetUrl(objectId) : "");
      if (!assetUrl) throw new Error("PDF 原文件 Object URL 缺失");
      await viewer.loadDocument(assetUrl);
      if (token !== loadToken) return;
      const annotationsObjectId = loadPayload.sidecars?.annotations?.object_id;
      if (annotationsObjectId) {
        try {
          const data = await fetchAnnotationSidecar(annotationsObjectId);
          if (token !== loadToken) return;
          if (typeof viewer.importData === "function") {
            await viewer.importData(data);
          }
          if (token !== loadToken) return;
        } catch (err) {
          updateStatus(`恢复批注 Sidecar 失败: ${errorMessage(err)}`, true);
        }
      }
      const viewState = loadPayload.view_state ?? {};
      const desiredZoom =
        numberOrUndefined(loadPayload.zoom) ?? numberOrUndefined(viewState.zoom);
      if (desiredZoom !== undefined && desiredZoom > 0) {
        if ("scale" in viewer) viewer.scale = desiredZoom;
        if (typeof (viewer as unknown as { setScale?: (n: number) => void }).setScale === "function") {
          (viewer as unknown as { setScale: (n: number) => void }).setScale(desiredZoom);
        }
        lastViewState = { ...lastViewState, zoom: desiredZoom };
      }
      const desiredRotation = numberOrUndefined(viewState.rotation);
      if (desiredRotation !== undefined) {
        if ("rotation" in viewer) viewer.rotation = desiredRotation;
        lastViewState = { ...lastViewState, rotation: desiredRotation };
      }
      const anchorPage = parsePageAnchor(loadPayload.anchor);
      const desiredPage =
        anchorPage ??
        (numberOrUndefined(loadPayload.page) && Number(loadPayload.page) > 0
          ? Number(loadPayload.page)
          : numberOrUndefined(viewState.page));
      if (desiredPage !== undefined && desiredPage > 0) {
        viewer.setPage?.(desiredPage);
        lastViewState = { ...lastViewState, page: desiredPage };
      }
      dirty = false;
      editSeq = 0;
      exportedData = null;
      fallbackData = null;
      suppressDirty = false;
      if (!statusEl.getAttribute("data-error")) updateStatus("");
      if (loadPayload.conflict_merge) {
        await renderConflict({ conflict_merge: loadPayload.conflict_merge });
      }
    } catch (err) {
      suppressDirty = false;
      updateStatus(`PDF 加载失败: ${errorMessage(err)}`, true);
    }
  };

  // Kick off the component module eagerly on mount so failures surface clearly.
  try {
    await ensureViewer();
  } catch {
    // Status already updated; mount still succeeds with an error card.
  }

  instance = {
    async load(payload: ActiveNodePayload) {
      await load(payload);
    },
    probeDirty(): PluginDirtySnapshot {
      const view = getViewState();
      const payload: PluginDirtyPayload | null = dirty
        ? {
            kind: "pdf_annotations",
            pdf_annotations: snapshotData(),
          }
        : null;
      return {
        doc_id: currentDocId,
        doc_type: "file",
        dirty,
        edit_seq: editSeq,
        scroll_top: 0,
        page: numberOrUndefined(view.page),
        zoom: numberOrUndefined(view.zoom),
        view_state: view,
        rev: currentRev,
        kdoc: null,
        dirty_payload: payload,
      };
    },
    async flush(): Promise<PluginDirtyPayload | null> {
      if (!dirty) return null;
      clearDebounce();
      const fresh = await refreshExportedData();
      const data = fresh ?? fallbackData ?? exportedData ?? snapshotData();
      return {
        kind: "pdf_annotations",
        pdf_annotations: data,
      };
    },
    ackSaved(ack: SaveAckPayload): void {
      if (ack.doc_id && currentDocId && ack.doc_id !== currentDocId) return;
      if (Number.isFinite(ack.rev)) currentRev = Number(ack.rev);
      if (ack.edit_seq >= editSeq) {
        dirty = false;
        clearDebounce();
        exportedData = null;
        fallbackData = null;
      } else {
        dirty = true;
        host.notifyDirty(currentDocId);
      }
    },
    getViewState,
    applyHostPreferences(): void {
      applyTheme();
      setupThemeWatcher();
    },
    updateTitle(title: string): void {
      if (currentPayload) {
        currentPayload = { ...currentPayload, title };
      }
      applyTitleText(title || currentPayload?.filename || "PDF");
    },
    scrollToAnchor(anchor: string): boolean {
      const page = parsePageAnchor(anchor);
      if (page === null) return false;
      if (viewer?.setPage) viewer.setPage(page);
      lastViewState = { ...lastViewState, page };
      return true;
    },
    async renderConflict(payload: ConflictPayload): Promise<void> {
      await renderConflict(payload);
    },
    getConflictResult(): PluginConflictResult | null {
      if (!conflictState) return null;
      return {
        conflict_id: conflictState.conflictId,
        decisions: { ...conflictState.choices } as unknown as Record<string, KdocDiffMergeChoice>,
        merged_kdoc: null,
        merged_pdf_annotations: conflictState.baseMerged,
        annotation_choices: { ...conflictState.choices },
        error: conflictState.error,
      };
    },
    unmount(): void {
      loadToken += 1;
      clearDebounce();
      clearTitleTimer();
      if (unsubscribeState) {
        try {
          unsubscribeState();
        } catch {
          // ignore listener teardown errors
        }
        unsubscribeState = null;
      }
      if (themeMedia && themeListener) {
        try {
          themeMedia.removeEventListener("change", themeListener);
        } catch {
          // ignore media query teardown errors
        }
      }
      themeMedia = null;
      themeListener = null;
      if (viewer) {
        for (const { type, listener } of eventListeners) {
          try {
            viewer.removeEventListener(type, listener);
          } catch {
            // ignore
          }
        }
        eventListeners.length = 0;
        try {
          viewer.remove?.();
        } catch {
          // ignore
        }
        viewer = null;
      }
      root.remove();
    },
  };
  return instance;
}
