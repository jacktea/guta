import {
  createElement,
  useEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
} from "react";
import {
  type KdocDiffMergeDecisions,
} from "@docfabric/kdoc-editor-bundle/diff";
import {
  createSpikeSampleDocument,
  isValidSha256AssetId,
} from "./editorConfig.ts";
import {
  fetchDrawingPreviewViaBridge,
  importDroppedFilesViaBridge,
  uploadAssetViaBridge,
  type DirtyProbe,
  type EditorHostController,
  type HostDocumentPayload,
  type MygoCall,
} from "./editorHost.ts";
import {
  EMPTY_EDITOR_KDOC,
} from "./editorHost.ts";
import {
  MermaidOffscreenWorker,
  PdfExtractionWorker,
} from "./editorAppShared.ts";
import type { LinkSearchResult } from "./documentLinkPicker.ts";
import {
  matchDocumentPlugin,
  loadDocumentPluginForNode,
  listBuiltinPlugins,
} from "./plugins/registry.ts";
import type {
  ActiveNodeDescriptor,
  ActiveNodePayload,
  DocumentPluginInstanceWithHooks,
  PluginHostContext,
} from "./plugins/types.ts";
import { LazyAssetFetchView } from "./plugins/lazyAssetView.ts";
import {
  DEFAULT_DARK_THEME,
  DEFAULT_LIGHT_THEME,
  applyThemeToDocument,
  resolveEffectiveTheme,
  type HostPreferencesPayload,
  type ThemeDefinition,
} from "./theme.ts";

type RawBridge = {
  call?: <T = unknown>(method: string, ...args: unknown[]) => Promise<T>;
};

function hasFilePayload(ev: DragEvent): boolean {
  const dt = ev.dataTransfer;
  if (!dt) return false;
  try {
    if (dt.files && dt.files.length > 0) return true;
    const types = Array.from(dt.types ?? []);
    return types.includes("Files");
  } catch {
    return false;
  }
}

function needsLazyAssetFetch(payload: ActiveNodePayload | null | undefined): boolean {
  if (!payload || !payload.has_document) return false;
  return payload.object_ready === false;
}

function descriptorFromPayload(payload: ActiveNodePayload): ActiveNodeDescriptor {
  return {
    doc_id: payload.doc_id || "",
    title: payload.title || "",
    doc_type: payload.doc_type,
    mime_type: payload.mime_type,
    filename: payload.filename,
    object_id: payload.object_id ?? payload.payload?.object_id,
    object_ready: payload.object_ready,
    payload: payload.payload,
    sidecars: payload.sidecars,
    meta: payload.meta,
  };
}

function emptyLegacySnapshot(payload: ActiveNodePayload | null, dirty: boolean) {
  return {
    has_document: Boolean(payload?.has_document),
    doc_id: payload?.doc_id ?? "",
    title: payload?.title ?? "",
    view_mode: payload?.view_mode ?? "view",
    doc_type: payload?.doc_type ?? "kdoc",
    rev: payload?.rev ?? 0,
    content_hash: payload?.content_hash ?? "",
    dirty,
    conflict_merge_id: payload?.conflict_merge?.conflict_id ?? "",
    conflict_merge_kind: payload?.conflict_merge?.kind ?? "",
    proposal_merge_id: payload?.proposal_merge?.proposal_id ?? "",
  };
}

export function App() {
  const params = useMemo(
    () => new URLSearchParams(window.location.search),
    [],
  );
  const isMermaidWorker = params.get("mode") === "mermaid";
  const isPdfExtractionWorker = params.get("mode") === "pdf-extract";
  const isWorkerMode = isMermaidWorker || isPdfExtractionWorker;
  const isSpikeMode = params.get("spike") === "1";
  const paramAsset = params.get("asset");
  const initialAssetId = isValidSha256AssetId(paramAsset ?? undefined)
    ? paramAsset!
    : "";

  const [assetId, setAssetId] = useState(initialAssetId);
  const [, forceRender] = useReducer((n: number) => n + 1, 0);
  const hostRef = useRef<HTMLDivElement>(null);
  const pluginContainerRef = useRef<HTMLDivElement>(null);

  const activePayloadRef = useRef<ActiveNodePayload | null>(null);
  const activeInstanceRef = useRef<DocumentPluginInstanceWithHooks | null>(null);
  const activePluginKeyRef = useRef<string>("");
  const mountedDocIdRef = useRef<string>("");
  const mountGenRef = useRef(0);
  const mountingRef = useRef<Promise<DocumentPluginInstanceWithHooks | null> | null>(null);
  const hostContextRef = useRef<PluginHostContext | null>(null);
  const hostApiRef = useRef<EditorHostController | null>(null);
  const hostPreferencesRef = useRef<{
    locale: string;
    themeMode: string;
    themeId: string;
    theme: ThemeDefinition;
    lightTheme: ThemeDefinition;
    darkTheme: ThemeDefinition;
    effectiveThemeMode: "light" | "dark";
  }>({
    locale: "zh-CN",
    themeMode: "system",
    themeId: DEFAULT_LIGHT_THEME.id,
    theme: DEFAULT_LIGHT_THEME,
    lightTheme: DEFAULT_LIGHT_THEME,
    darkTheme: DEFAULT_DARK_THEME,
    effectiveThemeMode: "light",
  });
  const applyHostPreferences = (
    next: HostPreferencesPayload,
    forceReapply = false,
  ) => {
    const prev = hostPreferencesRef.current;
    const rawLocale =
      typeof next.locale === "string" ? next.locale.trim() : prev.locale;
    const locale = rawLocale === "en-US" ? "en-US" : "zh-CN";
    const rawTheme =
      typeof (next.theme_mode ?? next.themeMode) === "string"
        ? String(next.theme_mode ?? next.themeMode).trim().toLowerCase()
        : prev.themeMode;
    const themeMode =
      rawTheme === "light" || rawTheme === "dark" ? rawTheme : "system";
    const lightTheme = (next.light_theme ?? next.lightTheme) || prev.lightTheme;
    const darkTheme = (next.dark_theme ?? next.darkTheme) || prev.darkTheme;
    const incomingTheme = next.theme ?? null;
    const effective = resolveEffectiveTheme({
      themeMode,
      theme: incomingTheme,
      lightTheme,
      darkTheme,
    });
    const changed =
      forceReapply ||
      locale !== prev.locale ||
      themeMode !== prev.themeMode ||
      effective.id !== prev.theme.id ||
      JSON.stringify(effective.tokens) !== JSON.stringify(prev.theme.tokens);
    const updated = {
      locale,
      themeMode,
      themeId: effective.id,
      theme: effective,
      lightTheme,
      darkTheme,
      effectiveThemeMode: effective.mode,
    };
    hostPreferencesRef.current = updated;
    applyThemeToDocument(effective);
    if (!changed) return;
    try {
      activeInstanceRef.current?.applyHostPreferences?.(updated);
    } catch {
      // Ignore plugin preference reconfiguration errors.
    }
    forceRender();
  };


  const bridgeCall = useMemo<MygoCall>(
    () => (method, ...args) => {
      const bridge = (window as unknown as { mygo?: RawBridge }).mygo;
      if (!bridge?.call) {
        return Promise.reject(
          new Error(
            "Go host bridge is unavailable; Base64 fallback is disabled in asset-only mode.",
          ),
        );
      }
      return bridge.call(method, ...args);
    },
    [],
  );

  const initialDocument = useMemo(
    () => (isSpikeMode ? createSpikeSampleDocument(assetId || "0".repeat(64)) : EMPTY_EDITOR_KDOC),
    [assetId, isSpikeMode],
  );

  const hostContext = useMemo<PluginHostContext>(() => {
    return {
      get locale() {
        return hostPreferencesRef.current.locale;
      },
      get themeMode() {
        return hostPreferencesRef.current.themeMode;
      },
      get theme() {
        return hostPreferencesRef.current.theme;
      },
      get effectiveThemeMode() {
        return hostPreferencesRef.current.effectiveThemeMode;
      },
      shortcuts: ["Mod-p", "Mod-s", "Mod-w", "Mod-t", "Mod-Shift-f"],
      bridgeCall,
      resolveAssetUrl: (sha: string) => `mygo://asset/${sha.toLowerCase()}`,
      uploadAsset: async (file: File) => {
        return uploadAssetViaBridge(bridgeCall, file);
      },
      searchDocuments: async (query: string, limit = 10) => {
        const resp = await bridgeCall<{ results?: LinkSearchResult[] }>(
          "HostBridge.Search",
          { query, limit },
        );
        return Array.isArray(resp?.results) ? resp.results : [];
      },
      resolveDocumentTitle: async (docId: string) => {
        if (!docId) return null;
        try {
          const title = await bridgeCall<string>(
            "HostBridge.ResolveDocumentTitle",
            docId,
          );
          return typeof title === "string" && title ? title : null;
        } catch {
          return null;
        }
      },
      getDocumentLinks: async (docId: string) => {
        const data = await bridgeCall<Record<string, unknown>>(
          "HostBridge.GetDocumentLinks",
          docId,
        );
        return data ?? null;
      },
      getDrawingPreview: async (drawingId: string, version: number) => {
        const resolved = await fetchDrawingPreviewViaBridge(
          bridgeCall,
          drawingId,
          version,
        );
        return (resolved ?? null) as unknown as Record<string, unknown> | null;
      },
      renameNode: async (docId: string, title: string) => {
        await bridgeCall("HostBridge.RenameNode", docId, title);
      },
      openDocument: async (docId: string, anchor = "") => {
        await bridgeCall("HostBridge.OpenDocumentAt", docId, anchor);
      },
      notifyDirty: (docId: string) => {
        void (window as unknown as { mygo?: RawBridge }).mygo
          ?.call?.("HostBridge.NotifyEditorDirty", docId)
          .catch(() => {
            // Host bridge may be absent in standalone browser preview.
          });
      },
      updateSelection: (docId: string, blockIds: string[]) => {
        void (window as unknown as { mygo?: RawBridge }).mygo
          ?.call?.("HostBridge.UpdateEditorSelection", docId, blockIds)
          .catch(() => {
            // Host bridge may be absent in standalone browser preview.
          });
      },
      emitHostShortcut: (shortcut: string) => {
        void (window as unknown as { mygo?: RawBridge }).mygo
          ?.call?.("HostBridge.OnHostShortcut", shortcut)
          .catch(() => {
            // Host bridge may be absent in standalone browser preview.
          });
      },
      importDroppedFiles: async (files: File[]) => {
        return importDroppedFilesViaBridge(bridgeCall, files);
      },
      getScrollTop: () => hostRef.current?.scrollTop ?? 0,
      setScrollTop: (top: number) => {
        const apply = () => {
          if (hostRef.current) {
            hostRef.current.scrollTop = top;
          }
        };
        apply();
        if (typeof requestAnimationFrame === "function") {
          requestAnimationFrame(apply);
        }
      },
      getHostRoot: () => hostRef.current,
      initialAssetId: assetId || undefined,
      initialDocument,
    };
  }, [assetId, bridgeCall, initialDocument]);
  hostContextRef.current = hostContext;

  const unmountActivePlugin = () => {
    const old = activeInstanceRef.current;
    activeInstanceRef.current = null;
    activePluginKeyRef.current = "";
    const oldDocId = mountedDocIdRef.current;
    mountedDocIdRef.current = "";
    const containerEl = pluginContainerRef.current;
    if (containerEl) {
      containerEl.removeAttribute("data-plugin-id");
      containerEl.removeAttribute("data-doc-type");
    }
    if (old) {
      try {
        const viewState = old.getViewState?.();
        if (oldDocId && viewState && Object.keys(viewState).length > 0) {
          void (window as unknown as { mygo?: RawBridge }).mygo
            ?.call?.("HostBridge.UpdateTabViewState", oldDocId, viewState)
            .catch(() => {
              // Older host may not expose view-state persistence.
            });
        }
      } catch {
        // Ignore view-state errors during plugin teardown.
      }
      try {
        old.unmount();
      } catch {
        // Ignore plugin teardown errors.
      }
    }
  };

  const mountPluginForRegistration = async (
    registration: ReturnType<typeof matchDocumentPlugin>,
    payload: ActiveNodePayload | null,
  ): Promise<DocumentPluginInstanceWithHooks | null> => {
    const container = pluginContainerRef.current;
    if (!container) return null;
    const gen = ++mountGenRef.current;
    unmountActivePlugin();
    const plugin = await loadDocumentPluginForNode(
      payload ? descriptorFromPayload(payload) : { doc_id: "", title: "", doc_type: registration.id },
    );
    if (gen !== mountGenRef.current) return null;
    const currentContainer = pluginContainerRef.current;
    if (!currentContainer) return null;
    currentContainer.innerHTML = "";
    const instance = (await plugin.mount(
      currentContainer,
      hostContextRef.current ?? hostContext,
    )) as DocumentPluginInstanceWithHooks;
    if (gen !== mountGenRef.current) {
      try {
        instance.unmount();
      } catch {
        // ignore
      }
      return null;
    }
    activeInstanceRef.current = instance;
    activePluginKeyRef.current = plugin.id;
    mountedDocIdRef.current = activePayloadRef.current?.doc_id ?? payload?.doc_id ?? "";
    currentContainer.setAttribute("data-plugin-id", plugin.id);
    currentContainer.setAttribute(
      "data-doc-type",
      payload?.doc_type ?? plugin.id,
    );
    // Commit data-plugin-id on .guta-editor-host before instance.load() so
    // viewport-constrained plugins (e.g. pdf-viewer) measure a bounded height.
    forceRender();
    const latest = activePayloadRef.current;
    if (latest && latest.has_document) {
      activePluginKeyRef.current = matchDocumentPlugin(descriptorFromPayload(latest)).id;
      mountedDocIdRef.current = latest.doc_id;
      await instance.load(latest);
      if (latest.conflict_merge && instance.renderConflict) {
        await instance.renderConflict({ conflict_merge: latest.conflict_merge });
      }
    } else if (payload) {
      await instance.load(payload);
      if (payload.conflict_merge && instance.renderConflict) {
        await instance.renderConflict({ conflict_merge: payload.conflict_merge });
      }
    }
    forceRender();
    return instance;
  };

  const ensurePluginForPayload = (
    payload: ActiveNodePayload,
  ): DocumentPluginInstanceWithHooks | null => {
    const descriptor = descriptorFromPayload(payload);
    const registration = matchDocumentPlugin(descriptor);
    if (needsLazyAssetFetch(payload)) {
      if (activeInstanceRef.current) {
        unmountActivePlugin();
      }
      activePluginKeyRef.current = "";
      forceRender();
      return null;
    }
    const existing = activeInstanceRef.current;
    if (existing && activePluginKeyRef.current === registration.id) {
      mountedDocIdRef.current = payload.doc_id;
      if (existing.applyHostDocument) {
        existing.applyHostDocument(payload);
      } else {
        void existing.load(payload);
      }
      if (payload.conflict_merge && existing.renderConflict) {
        void existing.renderConflict({ conflict_merge: payload.conflict_merge });
      }
      return existing;
    }
    if (mountingRef.current) {
      // Wait for the in-flight mount; it will apply the latest payload after mount.
      void mountingRef.current.then((inst) => {
        const latest = activePayloadRef.current;
        if (inst && latest && latest.has_document) {
          const latestReg = matchDocumentPlugin(descriptorFromPayload(latest));
          if (latestReg.id === activePluginKeyRef.current) {
            if (inst.applyHostDocument) inst.applyHostDocument(latest);
            else void inst.load(latest);
            if (latest.conflict_merge && inst.renderConflict) {
              void inst.renderConflict({ conflict_merge: latest.conflict_merge });
            }
          }
        }
      });
      return existing;
    }
    const pending = mountPluginForRegistration(registration, payload).finally(() => {
      mountingRef.current = null;
    });
    mountingRef.current = pending;
    void pending;
    return null;
  };

  const reloadActiveFromBridge = () => {
    const bridge = (window as unknown as { mygo?: RawBridge }).mygo;
    if (bridge?.call) {
      void bridge
        .call<ActiveNodePayload>("HostBridge.GetActiveDocument")
        .then((active) => {
          if (active?.has_document && active.doc_id) {
            const readyPayload =
              active.object_ready === false
                ? { ...active, object_ready: true }
                : active;
            hostApiRef.current?.applyHostDocument(readyPayload);
            return;
          }
          const cur = activePayloadRef.current;
          if (cur) {
            hostApiRef.current?.applyHostDocument({ ...cur, object_ready: true });
          }
        })
        .catch(() => {
          const cur = activePayloadRef.current;
          if (cur) {
            hostApiRef.current?.applyHostDocument({ ...cur, object_ready: true });
          }
        });
    }
  };

  if (!hostApiRef.current) {
    const api: EditorHostController & {
      probeDirtyPayload?: () => Record<string, unknown>;
      applyHostPreferences?: (prefs: HostPreferencesPayload) => void;
    } = {
      applyHostPreferences(prefs: HostPreferencesPayload): void {
        applyHostPreferences(prefs);
      },
      probe(): DirtyProbe {
        const inst = activeInstanceRef.current;
        const payload = activePayloadRef.current;
        if (inst) {
          const dirty = inst.probeDirty();
          return {
            doc_id: dirty.doc_id || payload?.doc_id || "",
            doc_type: dirty.doc_type || payload?.doc_type || "kdoc",
            dirty: dirty.dirty,
            edit_seq: dirty.edit_seq,
            scroll_top: dirty.scroll_top,
            page: dirty.page,
            zoom: dirty.zoom,
            view_state: dirty.view_state,
            rev: dirty.rev ?? payload?.rev ?? 0,
            kdoc:
              (dirty.kdoc as Record<string, unknown> | null | undefined) ??
              payload?.kdoc ??
              null,
            dirty_payload: dirty.dirty_payload ?? null,
          };
        }
        return {
          doc_id: payload?.doc_id ?? "",
          doc_type: payload?.doc_type ?? "kdoc",
          dirty: false,
          edit_seq: 0,
          scroll_top: hostRef.current?.scrollTop ?? payload?.scroll_top ?? 0,
          rev: payload?.rev ?? 0,
          kdoc: payload?.kdoc ?? null,
          dirty_payload: null,
        };
      },
      async flush(): Promise<DirtyProbe> {
        const inst = activeInstanceRef.current;
        const payload = activePayloadRef.current;
        if (!inst) {
          return api.probe();
        }
        const dirty = inst.probeDirty();
        const probe: DirtyProbe = {
          doc_id: dirty.doc_id || payload?.doc_id || "",
          doc_type: dirty.doc_type || payload?.doc_type || "kdoc",
          dirty: dirty.dirty,
          edit_seq: dirty.edit_seq,
          scroll_top: dirty.scroll_top,
          page: dirty.page,
          zoom: dirty.zoom,
          view_state: dirty.view_state,
          rev: dirty.rev ?? payload?.rev ?? 0,
          kdoc:
            (dirty.kdoc as Record<string, unknown> | null | undefined) ??
            payload?.kdoc ??
            null,
          dirty_payload: dirty.dirty_payload ?? null,
        };
        if (!probe.dirty) return probe;
        try {
          const flushed = await inst.flush();
          if (flushed) {
            return { ...probe, dirty: true, dirty_payload: flushed };
          }
        } catch (err) {
          throw err instanceof Error ? err : new Error(String(err));
        }
        return probe;
      },
      handleKdocChange(kdoc?: unknown): void {
        activeInstanceRef.current?.handleKdocChange?.(kdoc);
      },
      applyHostDocument(payload: HostDocumentPayload): boolean {
        const active = payload as ActiveNodePayload;
        activePayloadRef.current = active;
        if (!active || !active.has_document || !active.doc_id) {
          activeInstanceRef.current?.clearDocument?.();
          forceRender();
          return false;
        }
        ensurePluginForPayload(active);
        forceRender();
        return true;
      },
      refreshHostDocument(payload: HostDocumentPayload): boolean {
        const active = payload as ActiveNodePayload;
        activePayloadRef.current = active;
        const inst = activeInstanceRef.current;
        if (inst?.refreshHostDocument) {
          const ok = inst.refreshHostDocument(active);
          forceRender();
          return ok;
        }
        if (inst) {
          const snapshot = inst.probeDirty();
          if (snapshot.dirty) return false;
          void inst.load(active);
          forceRender();
          return true;
        }
        ensurePluginForPayload(active);
        forceRender();
        return true;
      },
      scrollToBlock(
        blockId: string,
        options?: { highlightMs?: number },
      ): boolean {
        const inst = activeInstanceRef.current;
        if (inst?.scrollToBlock) return inst.scrollToBlock(blockId, options);
        if (inst?.scrollToAnchor) return inst.scrollToAnchor(blockId);
        return false;
      },
      scrollToAnchor(
        anchor: string,
        _options?: { highlightMs?: number },
      ): boolean {
        const inst = activeInstanceRef.current;
        if (inst?.scrollToAnchor) return inst.scrollToAnchor(anchor);
        if (inst?.scrollToBlock) return inst.scrollToBlock(anchor);
        return false;
      },
      noteEditorReady(): void {
        activeInstanceRef.current?.noteEditorReady?.();
      },
      ackSaved(payload): void {
        activeInstanceRef.current?.ackSaved(payload);
      },
      clearDocument(): void {
        activePayloadRef.current = null;
        activeInstanceRef.current?.clearDocument?.();
        forceRender();
      },
      toggleLinksPanel(): boolean {
        return activeInstanceRef.current?.toggleLinksPanel?.() ?? false;
      },
      focusTitle(selectAll = true): boolean {
        return activeInstanceRef.current?.focusTitle?.(selectAll) ?? false;
      },
      updateTitle(title: string): void {
        if (activePayloadRef.current) {
          activePayloadRef.current = {
            ...activePayloadRef.current,
            title,
          };
        }
        activeInstanceRef.current?.updateTitle?.(title);
      },
      setMarkdownMode(mode: "source" | "split" | "read"): boolean {
        const fn = activeInstanceRef.current?.setMarkdownMode;
        if (typeof fn !== "function") return false;
        fn(mode);
        return true;
      },
      exportAnnotatedPDF(): boolean {
        const fn = activeInstanceRef.current?.exportAnnotatedPDF;
        if (typeof fn !== "function") return false;
        void fn();
        return true;
      },
      convertToKDoc(): boolean {
        const fn = activeInstanceRef.current?.convertToKDoc;
        if (typeof fn !== "function") return false;
        void fn();
        return true;
      },
      getSnapshot() {
        const inst = activeInstanceRef.current;
        if (inst?.getSnapshot) {
          return inst.getSnapshot() as unknown as ReturnType<
            EditorHostController["getSnapshot"]
          >;
        }
        const payload = activePayloadRef.current;
        return emptyLegacySnapshot(payload, Boolean(inst?.probeDirty()?.dirty));
      },
      isDirty(): boolean {
        return activeInstanceRef.current?.isDirty?.() ?? false;
      },
      getActiveDocId(): string {
        const inst = activeInstanceRef.current;
        if (inst?.getActiveDocId) return inst.getActiveDocId();
        return activePayloadRef.current?.doc_id ?? "";
      },
      getConflictMergePayload() {
        return activeInstanceRef.current?.getConflictMergePayload?.() ?? null;
      },
      getConflictMergeDecisions(): KdocDiffMergeDecisions {
        return activeInstanceRef.current?.getConflictMergeDecisions?.() ?? {};
      },
      handleMergeDecisionChange(decisions, change): void {
        activeInstanceRef.current?.handleMergeDecisionChange?.(decisions, change);
        forceRender();
      },
      getConflictMergeResult() {
        const inst = activeInstanceRef.current;
        if (!inst) return null;
        const result = inst.getConflictMergeResult?.();
        if (result) return result;
        return (inst.getConflictResult?.() ?? null) as unknown as ReturnType<
          EditorHostController["getConflictMergeResult"]
        >;
      },
      getProposalMergePayload() {
        return activeInstanceRef.current?.getProposalMergePayload?.() ?? null;
      },
      getProposalMergeDecisions(): KdocDiffMergeDecisions {
        return activeInstanceRef.current?.getProposalMergeDecisions?.() ?? {};
      },
      handleProposalMergeDecisionChange(decisions, change): void {
        activeInstanceRef.current?.handleProposalMergeDecisionChange?.(
          decisions,
          change,
        );
        forceRender();
      },
      getProposalMergeResult() {
        return activeInstanceRef.current?.getProposalMergeResult?.() ?? null;
      },
    };
    hostApiRef.current = api;
  }

  useEffect(() => {
    if (isWorkerMode) return;
    const api = hostApiRef.current;
    if (api) {
      (window as unknown as { __gutaHost?: EditorHostController }).__gutaHost = api;
    }
    let cancelled = false;
    const loadInitialState = async () => {
      // Apply initial theme immediately (before async IPC returns).
      applyHostPreferences({}, true);
      const bridge = (window as unknown as { mygo?: RawBridge }).mygo;
      if (bridge?.call) {
        try {
          const prefs = await bridge.call<HostPreferencesPayload>(
            "HostBridge.GetHostPreferences",
          );
          if (!cancelled && prefs && typeof prefs === "object") {
            applyHostPreferences(prefs);
          }
        } catch {
          // Older hosts may not expose GetHostPreferences; keep defaults.
        }
        try {
          const active = await bridge.call<ActiveNodePayload>(
            "HostBridge.GetActiveDocument",
          );
          if (!cancelled && active?.has_document && active.doc_id) {
            hostApiRef.current?.applyHostDocument(active);
            return;
          }
        } catch {
          // Ignore when running standalone in Vite browser preview without Go host.
        }
      }
      if (!cancelled && !paramAsset) {
        try {
          const sha = await bridge?.call?.<string>(
            "HostBridge.SampleAssetSHA256",
          );
          if (!cancelled && isValidSha256AssetId(sha)) {
            setAssetId(sha);
          }
        } catch {
          // Ignore when running standalone in Vite browser preview without Go host.
        }
      }
      if (!cancelled) {
        // Standalone preview / no active tab: mount the default KDoc plugin.
        const kdoc = listBuiltinPlugins().find((p) => p.id === "kdoc");
        if (kdoc && !activeInstanceRef.current && !activePayloadRef.current) {
          void mountPluginForRegistration(kdoc, null);
        }
      }
    };
    void loadInitialState();

    const onHostPreferences = (ev: Event) => {
      const detail = (ev as CustomEvent<HostPreferencesPayload>).detail;
      if (!detail || typeof detail !== "object") return;
      applyHostPreferences(detail);
    };
    window.addEventListener("guta:host-preferences", onHostPreferences);

    let schemeMedia: MediaQueryList | null = null;
    const onSchemeChange = () => {
      if (hostPreferencesRef.current.themeMode === "system") {
        applyHostPreferences({}, true);
      }
    };
    if (typeof window.matchMedia === "function") {
      try {
        schemeMedia = window.matchMedia("(prefers-color-scheme: dark)");
        schemeMedia.addEventListener?.("change", onSchemeChange);
      } catch {
        schemeMedia = null;
      }
    }

    const onWindowBlur = () => {
      void (window as unknown as { mygo?: RawBridge }).mygo
        ?.call?.("HostBridge.OnWindowBlur")
        .catch(() => {
          // Host bridge unavailable in standalone preview.
        });
    };
    window.addEventListener("blur", onWindowBlur);

    return () => {
      cancelled = true;
      mountGenRef.current += 1;
      window.removeEventListener("guta:host-preferences", onHostPreferences);
      schemeMedia?.removeEventListener?.("change", onSchemeChange);
      window.removeEventListener("blur", onWindowBlur);
      if ((window as unknown as { __gutaHost?: unknown }).__gutaHost === api) {
        delete (window as unknown as { __gutaHost?: unknown }).__gutaHost;
      }
      unmountActivePlugin();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isWorkerMode, paramAsset, bridgeCall]);

  useEffect(() => {
    if (isWorkerMode) return;
    const host = hostRef.current;
    if (!host) return;
    const onScroll = () => {
      const docId =
        activeInstanceRef.current?.getActiveDocId?.() ||
        activePayloadRef.current?.doc_id ||
        "";
      if (!docId) return;
      void (window as unknown as { mygo?: RawBridge }).mygo
        ?.call?.("HostBridge.UpdateTabScroll", docId, host.scrollTop)
        .catch(() => {
          // Ignore bridge errors while scrolling.
        });
    };
    host.addEventListener("scroll", onScroll, { passive: true });
    return () => host.removeEventListener("scroll", onScroll);
  }, [isWorkerMode]);

  // Global file drop routing owned by the Document Plugin host.
  useEffect(() => {
    if (isWorkerMode) return;
    const onDragOver = (ev: Event) => {
      const dragEv = ev as DragEvent;
      if (hasFilePayload(dragEv)) {
        ev.preventDefault();
      }
    };
    const onDrop = (ev: Event) => {
      const dragEv = ev as DragEvent;
      if (!hasFilePayload(dragEv)) return;
      ev.preventDefault();
      ev.stopPropagation();
      let files: File[] = [];
      try {
        files = Array.from(dragEv.dataTransfer?.files ?? []);
      } catch {
        files = [];
      }
      if (files.length === 0) return;
      const ctx = hostContextRef.current;
      const inst = activeInstanceRef.current;
      const importFiles = () => {
        if (!ctx?.importDroppedFiles) return;
        void ctx.importDroppedFiles(files).catch(() => {
          // Host bridge may be unavailable in standalone preview.
        });
      };
      if (inst?.handleHostDrop) {
        try {
          const handled = inst.handleHostDrop(files, dragEv);
          if (handled && typeof (handled as Promise<boolean>).then === "function") {
            void (handled as Promise<boolean>)
              .then((ok) => {
                if (!ok) importFiles();
              })
              .catch(() => importFiles());
            return;
          }
          if (handled === true) return;
        } catch {
          // Fall through to host file intake.
        }
      }
      importFiles();
    };
    window.addEventListener("dragover", onDragOver, true);
    window.addEventListener("drop", onDrop, true);
    return () => {
      window.removeEventListener("dragover", onDragOver, true);
      window.removeEventListener("drop", onDrop, true);
    };
  }, [isWorkerMode]);

  if (isMermaidWorker) {
    return createElement(MermaidOffscreenWorker);
  }
  if (isPdfExtractionWorker) {
    return createElement(PdfExtractionWorker);
  }

  const payload = activePayloadRef.current;
  const showLazy = needsLazyAssetFetch(payload);

  return createElement(
    "div",
    {
      className: "guta-editor-host",
      ref: hostRef,
      "data-doc-id": payload?.doc_id ?? "",
      "data-view-mode": payload?.view_mode ?? "view",
      "data-doc-type": payload?.doc_type ?? "",
      "data-plugin-id": activePluginKeyRef.current || "",
    },
    showLazy && payload
      ? createElement(LazyAssetFetchView, {
          key: `${payload.doc_id}:${payload.object_id ?? payload.payload?.object_id ?? ""}`,
          nodeId: payload.doc_id,
          title: payload.title,
          assetId: payload.object_id ?? payload.payload?.object_id,
          filename: payload.filename,
          mimeType: payload.mime_type,
          host: hostContext,
          onReady: reloadActiveFromBridge,
        })
      : null,
    createElement("div", {
      className: "guta-plugin-container",
      ref: pluginContainerRef,
      style: {
        display: showLazy ? "none" : "block",
      },
    }),
  );
}

// Re-exported for host-contract tests that exercise the pure trigger helper.
export { findDoubleBracketEnd } from "./documentLinkPicker.ts";
export { App as DocumentPluginHost };
