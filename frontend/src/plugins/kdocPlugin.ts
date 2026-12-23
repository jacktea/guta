import {
  createElement,
  useEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
} from "react";
import { createRoot } from "react-dom/client";
import {
  KdocEditor,
  type KdocAiAction,
  type KdocEditorHandle,
} from "@docfabric/kdoc-editor-bundle";
import {
  GOTA_ALLOWED_IMAGE_SCHEMES,
  GOTA_HOST_SHORTCUTS,
  GOTA_IMAGE_SOURCE_MODE,
  GOTA_INSERT_KINDS,
  createGotaResourceAdapter,
} from "../editorConfig.ts";
import {
  EMPTY_EDITOR_KDOC,
  createEditorHostController,
  fetchDrawingPreviewViaBridge,
  type EditorHandleLike,
  type EditorHostController,
  type HostDocumentPayload,
  type MygoCall,
} from "../editorHost.ts";
import { selectedBlockIdsFromSelection } from "../editorSelection.ts";
import {
  detectDoubleBracketTrigger,
  findDoubleBracketEnd,
  insertDocumentLinkIntoKDoc,
  replaceTriggerTextKeepingMarks,
  type DocumentLinkAnchor,
  type DocumentLinkRequestLike,
  type DocumentLinkTrigger,
  type LinkSearchResult,
} from "../documentLinkPicker.ts";
import {
  EMPTY_LINKS,
  INITIAL_LINK_PICKER,
  selectionAnchor,
  type DocumentLinksPayload,
  type LinkPickerState,
} from "../editorAppShared.ts";
import {
  renderDocumentLinksPanel,
  renderLinkPickerDialog,
} from "../editorLinkPanels.ts";
import { renderDiffPanel } from "../editorDiffPanel.ts";
import { openEmbeddedDrawingEditor } from "./drawingEditorModal.ts";
import {
  createAiAuthoringBridge,
  type AiAuthoringHostApi,
} from "../aiAuthoring.ts";
import { DocumentAiModal } from "../editorDocAiModal.ts";
import type {
  ActiveNodePayload,
  DocumentPlugin,
  DocumentPluginInstanceWithHooks,
  PluginDirtyPayload,
  PluginDirtySnapshot,
  PluginHostContext,
  SaveAckPayload,
} from "./types.ts";

declare global {
  interface Window {
    __gotaAiAuthoring?: AiAuthoringHostApi;
  }
}

interface SharedEditorRef {
  current: KdocEditorHandle | null;
}

interface KdocPluginHookSlots {
  forceRender: (() => void) | null;
  onToggleLinksPanel: (() => void) | null;
  onFocusTitle: ((selectAll: boolean) => void) | null;
}

interface KdocPluginViewProps {
  controller: EditorHostController;
  host: PluginHostContext;
  editorRef: SharedEditorRef;
  slots: KdocPluginHookSlots;
}

function KdocPluginView({
  controller,
  host,
  editorRef,
  slots,
}: KdocPluginViewProps) {
  const pluginRootRef = useRef<HTMLDivElement>(null);
  const [, forceRender] = useReducer((n: number) => n + 1, 0);

  const [linkPicker, setLinkPicker] = useState<LinkPickerState>(INITIAL_LINK_PICKER);
  const [linksPanelOpen, setLinksPanelOpen] = useState(false);
  const [linksData, setLinksData] = useState<DocumentLinksPayload>(EMPTY_LINKS);
  const [linksError, setLinksError] = useState("");
  const [titleDraft, setTitleDraft] = useState("");
  const [docAiState, setDocAiState] = useState<{
    open: boolean;
    action: KdocAiAction;
    kdoc: Record<string, unknown>;
  }>({ open: false, action: "rewrite", kdoc: EMPTY_EDITOR_KDOC });

  const titleInputRef = useRef<HTMLInputElement>(null);
  const titleTimerRef = useRef<number | null>(null);
  const titleDocIdRef = useRef("");
  const titleLastAppliedRef = useRef("");
  const titleFocusPendingRef = useRef<boolean | null>(null);

  const linkPickerOpenRef = useRef(false);
  const linkPickerSeqRef = useRef(0);
  const pendingLinkRequestRef = useRef<DocumentLinkRequestLike | null>(null);
  const pendingTriggerRef = useRef<DocumentLinkTrigger | null>(null);
  const linkPickerInputRef = useRef<HTMLInputElement>(null);

  const snapshot = controller.getSnapshot();

  // Bind controller callbacks to this mounted plugin's React state/refs.
  const hooks = slots;
  hooks.forceRender = forceRender;
  hooks.onToggleLinksPanel = () => setLinksPanelOpen((open) => !open);
  hooks.onFocusTitle = (selectAll: boolean) => {
    titleFocusPendingRef.current = selectAll;
    const focusNow = () => {
      const el = titleInputRef.current;
      if (!el) return false;
      el.focus();
      if (selectAll) el.select();
      titleFocusPendingRef.current = null;
      return true;
    };
    if (!focusNow() && typeof window !== "undefined") {
      window.setTimeout(focusNow, 30);
    }
  };

  const bridgeCall = useMemo<MygoCall>(
    () => host.bridgeCall,
    [host],
  );

  const aiAuthoringBridge = useMemo(
    () =>
      createAiAuthoringBridge({
        getActiveDocId: () => controller.getActiveDocId(),
        locale: host.locale || "zh-CN",
        onOpenDocumentAi: (action) => {
          const live =
            (editorRef.current?.getKdoc() as unknown as Record<string, unknown> | null) ??
            EMPTY_EDITOR_KDOC;
          setDocAiState({
            open: true,
            action,
            kdoc: live,
          });
        },
      }),
    [controller, editorRef, host.locale],
  );

  useEffect(() => {
    window.__gotaAiAuthoring = aiAuthoringBridge.api;
    return () => {
      if (window.__gotaAiAuthoring === aiAuthoringBridge.api) {
        delete window.__gotaAiAuthoring;
      }
    };
  }, [aiAuthoringBridge]);

  const searchDocuments = async (query: string, limit = 10): Promise<LinkSearchResult[]> => {
    return host.searchDocuments(query, limit);
  };

  const runLinkSearch = async (query: string) => {
    const seq = ++linkPickerSeqRef.current;
    setLinkPicker((prev) => ({ ...prev, query, loading: true, error: "" }));
    try {
      const results = await searchDocuments(query, 10);
      if (seq !== linkPickerSeqRef.current) return;
      setLinkPicker((prev) => ({
        ...prev,
        loading: false,
        results: Array.isArray(results) ? results : [],
        selectedIndex: 0,
        error: "",
      }));
    } catch (err) {
      if (seq !== linkPickerSeqRef.current) return;
      setLinkPicker((prev) => ({
        ...prev,
        loading: false,
        selectedIndex: 0,
        results: [],
        error: err instanceof Error ? err.message : String(err),
      }));
    }
  };

  const closeLinkPicker = () => {
    linkPickerSeqRef.current += 1;
    linkPickerOpenRef.current = false;
    pendingLinkRequestRef.current = null;
    pendingTriggerRef.current = null;
    window.__gotaPendingDocumentLinkRequest = null;
    setLinkPicker(INITIAL_LINK_PICKER);
  };

  const openLinkPicker = (
    request: DocumentLinkRequestLike | null,
    trigger: DocumentLinkTrigger | null,
    anchor: DocumentLinkAnchor,
  ) => {
    pendingLinkRequestRef.current = request;
    pendingTriggerRef.current = trigger;
    linkPickerOpenRef.current = true;
    window.__gotaPendingDocumentLinkRequest = request;
    setLinkPicker({
      ...INITIAL_LINK_PICKER,
      open: true,
      anchor,
      replacing: request?.replacing ?? false,
      loading: true,
    });
    void runLinkSearch("");
  };

  const applyDocumentLinkResult = (result: LinkSearchResult) => {
    const target = {
      documentId: result.doc_id,
      blockId: result.block_id?.trim() || result.anchor?.trim() || undefined,
    };
    if (!target.documentId) {
      closeLinkPicker();
      return;
    }
    const title = result.title || result.doc_id;
    const request = pendingLinkRequestRef.current;
    const trigger = pendingTriggerRef.current;
    const editor = editorRef.current;
    pendingLinkRequestRef.current = null;
    pendingTriggerRef.current = null;
    window.__gotaPendingDocumentLinkRequest = null;
    linkPickerSeqRef.current += 1;
    linkPickerOpenRef.current = false;
    setLinkPicker(INITIAL_LINK_PICKER);

    if (request) {
      request.apply({
        documentId: target.documentId,
        ...(target.blockId ? { blockId: target.blockId } : {}),
      });
      if (trigger && editor) {
        const current = editor.getKdoc() as unknown as Record<string, unknown> | null;
        if (current) {
          const next = replaceTriggerTextKeepingMarks(current, { trigger, title });
          editor.replaceDocument(next, {
            preserveSelection: true,
            addToHistory: false,
            emitUpdate: false,
          });
        }
      }
      return;
    }
    if (!trigger || !editor) return;
    const current = editor.getKdoc() as unknown as Record<string, unknown> | null;
    if (!current) return;
    const next = insertDocumentLinkIntoKDoc(current, {
      target: { documentId: target.documentId, blockId: target.blockId, title },
      trigger,
    });
    editor.replaceDocument(next, {
      preserveSelection: true,
      addToHistory: true,
      emitUpdate: true,
    });
  };

  const beginBracketTrigger = (
    info: NonNullable<ReturnType<typeof detectDoubleBracketTrigger>>,
  ) => {
    if (linkPickerOpenRef.current) return;
    const trigger: DocumentLinkTrigger = {
      blockId: info.blockId,
      startOffset: info.startOffset,
    };
    if (info.range) {
      try {
        const selection = window.getSelection?.();
        selection?.removeAllRanges();
        selection?.addRange(info.range);
        document.dispatchEvent(new Event("selectionchange"));
      } catch {
        // Selection sync is best-effort; the direct KDoc fallback still applies.
      }
    }
    openLinkPicker(null, trigger, info.anchor);

    let attempts = 0;
    const tryClaimRequest = () => {
      if (!linkPickerOpenRef.current || pendingLinkRequestRef.current) {
        return;
      }
      const root = pluginRootRef.current;
      const btn = (root?.querySelector?.('button[aria-label="插入文档链接"]') ??
        document.querySelector('button[aria-label="插入文档链接"]')) as HTMLElement | null;
      if (btn) {
        btn.click();
        return;
      }
      attempts += 1;
      if (attempts < 4) {
        window.setTimeout(tryClaimRequest, 25);
      } else {
        linkPickerInputRef.current?.focus?.();
      }
    };
    window.setTimeout(tryClaimRequest, 0);
    window.setTimeout(() => {
      if (linkPickerOpenRef.current) {
        linkPickerInputRef.current?.focus?.();
      }
    }, 120);
  };

  // Report selected KDoc block IDs to the Go host so the AI sidebar can attach
  // focused selected-block context (doc_read BlockIDFilter).
  useEffect(() => {
    let lastKey = "";
    const reportSelection = () => {
      const docId = controller.getActiveDocId();
      if (!docId) return;
      const root = pluginRootRef.current;
      if (!root) return;
      const ids = selectedBlockIdsFromSelection(root, window.getSelection?.() ?? null);
      const key = `${docId}|${ids.join(",")}`;
      if (key === lastKey) return;
      lastKey = key;
      host.updateSelection?.(docId, ids);
    };
    document.addEventListener("selectionchange", reportSelection);
    return () => document.removeEventListener("selectionchange", reportSelection);
  }, [controller, host]);

  // Detect "[[" typed in the editor body and open the cursor-anchored picker.
  useEffect(() => {
    const root = pluginRootRef.current;
    if (!root) return;
    let timer: number | null = null;
    const check = () => {
      timer = null;
      if (linkPickerOpenRef.current) return;
      const selection = window.getSelection?.() ?? null;
      const info = detectDoubleBracketTrigger(root, selection);
      if (info) beginBracketTrigger(info);
    };
    const schedule = () => {
      if (timer !== null) return;
      timer = window.setTimeout(check, 0);
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.isComposing) return;
      if (ev.key === "[") schedule();
    };
    root.addEventListener("input", schedule);
    root.addEventListener("keyup", schedule);
    root.addEventListener("keydown", onKeyDown, true);
    return () => {
      root.removeEventListener("input", schedule);
      root.removeEventListener("keyup", schedule);
      root.removeEventListener("keydown", onKeyDown, true);
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [host]);

  const activeDocId = snapshot.doc_id;
  const activeRev = snapshot.rev;

  // Keep the inline document title input synced with the active host document.
  useEffect(() => {
    if (titleTimerRef.current !== null && titleDocIdRef.current !== activeDocId) {
      window.clearTimeout(titleTimerRef.current);
      titleTimerRef.current = null;
    }
    titleDocIdRef.current = activeDocId;
    titleLastAppliedRef.current = snapshot.title;
    setTitleDraft(snapshot.title);
    if (titleFocusPendingRef.current !== null && titleInputRef.current && activeDocId) {
      const selectAll = titleFocusPendingRef.current;
      titleFocusPendingRef.current = null;
      titleInputRef.current.focus();
      if (selectAll) titleInputRef.current.select();
    }
  }, [activeDocId, snapshot.title]);

  const commitTitleRename = (docId: string, rawTitle: string) => {
    if (titleTimerRef.current !== null) {
      window.clearTimeout(titleTimerRef.current);
      titleTimerRef.current = null;
    }
    if (!docId) return;
    const trimmed = rawTitle.trim();
    if (!trimmed) {
      setTitleDraft(titleLastAppliedRef.current);
      return;
    }
    if (trimmed === titleLastAppliedRef.current) return;
    titleLastAppliedRef.current = trimmed;
    controller.updateTitle(trimmed);
    if (host.renameNode) {
      void host.renameNode(docId, trimmed).catch(() => {
        // Host bridge unavailable in standalone preview.
      });
    } else {
      void host
        .bridgeCall("HostBridge.RenameNode", docId, trimmed)
        .catch(() => {
          // Host bridge unavailable in standalone preview.
        });
    }
  };

  const handleTitleChange = (value: string) => {
    setTitleDraft(value);
    const docId = titleDocIdRef.current;
    if (!docId) return;
    if (titleTimerRef.current !== null) {
      window.clearTimeout(titleTimerRef.current);
      titleTimerRef.current = null;
    }
    const trimmed = value.trim();
    if (!trimmed || trimmed === titleLastAppliedRef.current) return;
    titleTimerRef.current = window.setTimeout(() => {
      titleTimerRef.current = null;
      if (titleDocIdRef.current !== docId) return;
      commitTitleRename(docId, trimmed);
    }, 250);
  };

  const conflictMerge = controller.getConflictMergePayload();
  const mergeDecisions = controller.getConflictMergeDecisions();
  const mergeResult =
    conflictMerge?.kind === "content" ? controller.getConflictMergeResult() : null;
  const proposalMerge = controller.getProposalMergePayload();
  const proposalMergeDecisions = controller.getProposalMergeDecisions();
  const proposalMergeResult =
    proposalMerge && proposalMerge.kind !== "meta" && proposalMerge.target_kdoc
      ? controller.getProposalMergeResult()
      : null;

  useEffect(() => {
    if (!activeDocId) {
      setLinksData(EMPTY_LINKS);
      setLinksError("");
      return;
    }
    let cancelled = false;
    const load = async () => {
      try {
        const data = host.getDocumentLinks
          ? await host.getDocumentLinks(activeDocId)
          : await bridgeCall<DocumentLinksPayload>(
              "HostBridge.GetDocumentLinks",
              activeDocId,
            );
        if (cancelled || !data) return;
        const payload = data as unknown as DocumentLinksPayload;
        setLinksData({
          doc_id: payload.doc_id ?? activeDocId,
          title: payload.title ?? snapshot.title,
          outlinks: Array.isArray(payload.outlinks) ? payload.outlinks : [],
          backlinks: Array.isArray(payload.backlinks) ? payload.backlinks : [],
        });
        setLinksError("");
      } catch (err) {
        if (cancelled) return;
        setLinksError(err instanceof Error ? err.message : String(err));
      }
    };
    void load();
    return () => {
      cancelled = true;
    };
  }, [activeDocId, activeRev, linksPanelOpen, snapshot.title, host, bridgeCall]);

  const resourceAdapter = useMemo(
    () =>
      createGotaResourceAdapter({
        uploadAsset: async (file) => host.uploadAsset(file),
        resolveDocumentTitle: async (documentId) => {
          if (host.resolveDocumentTitle) {
            const title = await host.resolveDocumentTitle(documentId);
            return title ? { title } : null;
          }
          try {
            const title = await bridgeCall<string>(
              "HostBridge.ResolveDocumentTitle",
              documentId,
            );
            return typeof title === "string" && title ? { title } : null;
          } catch {
            return null;
          }
        },
        getDrawingPreview: (drawingId, version) =>
          fetchDrawingPreviewViaBridge(bridgeCall, drawingId, version),
      }),
    [bridgeCall, host],
  );

  const previewHostRef = useMemo(
    () => ({
      current: {
        locale: host.locale || "zh-CN",
        assetService: {
          getAsset: async () => {
            throw new Error("asset service is unavailable");
          },
          getAssetVersion: async () => {
            throw new Error("asset service is unavailable");
          },
          getAssetVersionContent: async () => {
            throw new Error("asset service is unavailable");
          },
        },
        documentTitles: {
          getDocumentTitle: async () => null,
        },
        snippets: {
          getSnippetRevision: async () => null,
        },
        drawings: {
          getRevisionSvgUrl: (drawingId: string, version: number) =>
            `mygo://drawing/${drawingId}/${version}`,
          getDrawingPreview: (drawingId: string, version: number) =>
            fetchDrawingPreviewViaBridge(bridgeCall, drawingId, version),
          openDrawingEditor: (
            request: import("@docfabric/kdoc-editor-bundle/editor/core").KdocDrawingEditorRequest,
          ) =>
            openEmbeddedDrawingEditor(host, request, {
              hostDocId: controller.getActiveDocId(),
            }),
        },
      },
    }),
    [bridgeCall, host.locale],
  );

  if (snapshot.has_document && controller.getConflictMergePayload()) {
    // no-op guard keeps snapshot reactive for diff-only updates below
  }

  const showDiff =
    snapshot.has_document &&
    (snapshot.view_mode === "diff" || snapshot.view_mode === "conflict");

  const linkPickerElement = renderLinkPickerDialog({
    state: linkPicker,
    inputRef: linkPickerInputRef,
    onQueryChange: (value: string) => {
      setLinkPicker((prev) => ({ ...prev, query: value }));
      void runLinkSearch(value);
    },
    onCancel: closeLinkPicker,
    onMoveSelection: (delta: number) => {
      setLinkPicker((prev) => ({
        ...prev,
        selectedIndex:
          delta > 0
            ? Math.min(prev.results.length - 1, prev.selectedIndex + 1)
            : Math.max(0, prev.selectedIndex - 1),
      }));
    },
    onSelect: applyDocumentLinkResult,
  });

  return createElement(
    "div",
    {
      className: "gota-kdoc-plugin",
      ref: pluginRootRef,
      "data-plugin-id": "kdoc",
    },
    createElement(
      "div",
      {
        className: "gota-doc-surface",
        style: { display: showDiff ? "none" : "block" },
      },
      snapshot.has_document
        ? createElement(
            "div",
            { className: "gota-doc-title-wrap" },
            createElement("input", {
              ref: titleInputRef,
              type: "text",
              className: "gota-doc-title-input",
              "data-testid": "doc-title-input",
              placeholder: "未命名",
              value: titleDraft,
              onChange: (ev: { target: { value: string } }) =>
                handleTitleChange(ev.target.value),
              onBlur: (ev: { target: { value: string } }) =>
                commitTitleRename(titleDocIdRef.current, ev.target.value),
              onKeyDown: (ev: KeyboardEvent) => {
                if (ev.isComposing) return;
                if (ev.key === "Enter") {
                  ev.preventDefault();
                  commitTitleRename(titleDocIdRef.current, titleDraft);
                  const pm = pluginRootRef.current?.querySelector(
                    ".ProseMirror",
                  ) as HTMLElement | null;
                  pm?.focus();
                }
              },
            }),
          )
        : null,
      createElement(KdocEditor, {
        key: host.initialAssetId ?? "kdoc",
        ref: editorRef as never,
        theme: host.effectiveThemeMode ?? "auto",
        defaultValue: host.initialDocument ?? EMPTY_EDITOR_KDOC,
        imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
        allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
        resourceAdapter,
        previewHost: previewHostRef,
        insertKinds: GOTA_INSERT_KINDS,
        ignoredShortcuts: [...GOTA_HOST_SHORTCUTS],
        aiAssistant: aiAuthoringBridge.assistant,
        onKdocChange: (kdoc: unknown) => {
          controller.handleKdocChange(kdoc);
        },
        onRequestDocumentLink: (request: DocumentLinkRequestLike) => {
          pendingLinkRequestRef.current = request;
          window.__gotaPendingDocumentLinkRequest = request;
          if (linkPickerOpenRef.current) {
            setLinkPicker((prev) => ({ ...prev, replacing: request.replacing }));
            return;
          }
          const trigger = pendingTriggerRef.current;
          pendingTriggerRef.current = null;
          openLinkPicker(request, trigger, selectionAnchor(pluginRootRef.current));
        },
        onReady: () => {
          window.__gotaEditorReady = true;
          controller.noteEditorReady();
        },
        onHostShortcut: (shortcut: string, event: KeyboardEvent) => {
          event.preventDefault();
          window.__gotaLastHostShortcut = shortcut;
          host.emitHostShortcut?.(shortcut, event);
        },
      }),
    ),
    renderDiffPanel({
      showDiff,
      title: snapshot.title,
      controller,
      forceRender,
      resourceAdapter,
      previewHost: previewHostRef,
      conflictMerge,
      mergeDecisions,
      mergeResult,
      proposalMerge,
      proposalMergeDecisions,
      proposalMergeResult,
      theme: host.effectiveThemeMode ?? "auto",
    }),
    linksPanelOpen
      ? renderDocumentLinksPanel({
          linksData,
          linksError,
          fallbackTitle: snapshot.title,
          onEntryClick: (entry) => {
            void host.openDocument(entry.doc_id, entry.block_id ?? "").catch(() => {
              // Ignore bridge errors in standalone preview.
            });
          },
        })
      : null,
    linkPickerElement,
    createElement(DocumentAiModal, {
      open: docAiState.open,
      initialAction: docAiState.action,
      title: snapshot.title,
      currentKdoc: docAiState.kdoc,
      assistant: aiAuthoringBridge.assistant,
      resourceAdapter,
      previewHost: previewHostRef,
      onApply: (nextKdoc, mode) => {
        editorRef.current?.replaceDocument(nextKdoc, {
          preserveSelection: mode === "append",
          addToHistory: true,
          emitUpdate: true,
        });
        setDocAiState((prev) => ({ ...prev, open: false }));
      },
      onClose: () => setDocAiState((prev) => ({ ...prev, open: false })),
      theme: host.effectiveThemeMode ?? "auto",
    }),
  );
}

export const kdocPlugin: DocumentPlugin = {
  id: "kdoc",
  match: (node) => {
    const docType = (node.doc_type ?? "kdoc").trim().toLowerCase();
    return docType === "" || docType === "kdoc";
  },
  capabilities: {
    editable: true,
    supportsConflictMerge: true,
    supportsAnchorJump: true,
  },
  async mount(container, host) {
    const pluginMount = container.ownerDocument.createElement("div");
    pluginMount.className = "gota-kdoc-plugin-mount";
    container.appendChild(pluginMount);

    const editorRef: SharedEditorRef = { current: null };
    const slots: KdocPluginHookSlots = {
      forceRender: null,
      onToggleLinksPanel: null,
      onFocusTitle: null,
    };

    const controller = createEditorHostController({
      getEditor: () =>
        (editorRef.current as unknown as EditorHandleLike | null) ?? null,
      getScrollTop: () => host.getScrollTop?.() ?? 0,
      setScrollTop: (top: number) => {
        host.setScrollTop?.(top);
      },
      notifyDirty: (docId: string) => {
        host.notifyDirty(docId);
      },
      onStateChange: () => {
        slots.forceRender?.();
      },
      onToggleLinksPanel: () => {
        slots.onToggleLinksPanel?.();
      },
      onFocusTitle: (selectAll: boolean) => {
        slots.onFocusTitle?.(selectAll);
      },
    });

    let currentPayload: ActiveNodePayload | null = null;
    const root = createRoot(pluginMount);
    root.render(
      createElement(KdocPluginView, { controller, host, editorRef, slots }),
    );

    const instance: DocumentPluginInstanceWithHooks = {
      async load(payload: ActiveNodePayload) {
        currentPayload = payload;
        controller.applyHostDocument(payload as unknown as HostDocumentPayload);
        slots.forceRender?.();
      },
      probeDirty(): PluginDirtySnapshot {
        const probe = controller.probe();
        return {
          ...probe,
          doc_type: "kdoc",
          dirty_payload: probe.dirty
            ? { kind: "kdoc", kdoc: probe.kdoc ?? undefined }
            : null,
        };
      },
      async flush(): Promise<PluginDirtyPayload | null> {
        const probe = controller.probe();
        if (!probe.dirty) return null;
        return {
          kind: "kdoc",
          kdoc: probe.kdoc ?? undefined,
        };
      },
      ackSaved(ack: SaveAckPayload) {
        controller.ackSaved(ack);
      },
      applyHostPreferences() {
        slots.forceRender?.();
      },
      getViewState() {
        const scrollTop = host.getScrollTop?.() ?? controller.probe().scroll_top;
        const snap = controller.getSnapshot();
        return {
          scrollTop: Number.isFinite(scrollTop) ? scrollTop : 0,
          mode: snap.view_mode,
        };
      },
      scrollToAnchor(anchor: string) {
        return controller.scrollToBlock(anchor);
      },
      async renderConflict(payload) {
        const current = currentPayload;
        const conflictMerge = payload.conflict_merge ??
          (payload.payload as { conflict_merge?: typeof payload.conflict_merge } | undefined)?.conflict_merge ??
          null;
        const proposalMerge = payload.proposal_merge ??
          (payload.payload as { proposal_merge?: typeof payload.proposal_merge } | undefined)?.proposal_merge ??
          null;
        controller.applyHostDocument({
          has_document: true,
          tab_id: current?.tab_id ?? "",
          doc_id: current?.doc_id ?? "",
          title: current?.title ?? "",
          doc_type: "kdoc",
          view_mode: "conflict",
          scroll_top: current?.scroll_top ?? 0,
          rev: current?.rev ?? 0,
          content_hash: current?.content_hash ?? "",
          kdoc: current?.kdoc ?? null,
          conflict_merge: conflictMerge ?? undefined,
          proposal_merge: proposalMerge ?? undefined,
        } as unknown as HostDocumentPayload);
        slots.forceRender?.();
      },
      getConflictResult() {
        return controller.getConflictMergeResult() ?? controller.getProposalMergeResult();
      },
      applyHostDocument(payload: ActiveNodePayload) {
        const ok = controller.applyHostDocument(payload as unknown as HostDocumentPayload);
        slots.forceRender?.();
        return ok;
      },
      refreshHostDocument(payload: ActiveNodePayload) {
        const ok = controller.refreshHostDocument(payload as unknown as HostDocumentPayload);
        slots.forceRender?.();
        return ok;
      },
      scrollToBlock(blockId: string, options?: { highlightMs?: number }) {
        return controller.scrollToBlock(blockId, options);
      },
      toggleLinksPanel() {
        return controller.toggleLinksPanel();
      },
      getConflictMergeResult() {
        return controller.getConflictMergeResult();
      },
      getConflictMergePayload() {
        return controller.getConflictMergePayload();
      },
      getConflictMergeDecisions() {
        return controller.getConflictMergeDecisions();
      },
      handleMergeDecisionChange(decisions, change) {
        controller.handleMergeDecisionChange(decisions, change);
        slots.forceRender?.();
      },
      getProposalMergeResult() {
        return controller.getProposalMergeResult();
      },
      getProposalMergePayload() {
        return controller.getProposalMergePayload();
      },
      getProposalMergeDecisions() {
        return controller.getProposalMergeDecisions();
      },
      handleProposalMergeDecisionChange(decisions, change) {
        controller.handleProposalMergeDecisionChange(decisions, change);
        slots.forceRender?.();
      },
      focusTitle(selectAll?: boolean) {
        return controller.focusTitle(selectAll);
      },
      updateTitle(title: string) {
        controller.updateTitle(title);
      },
      noteEditorReady() {
        controller.noteEditorReady();
      },
      handleKdocChange(kdoc?: unknown) {
        controller.handleKdocChange(kdoc);
      },
      clearDocument() {
        controller.clearDocument();
        slots.forceRender?.();
      },
      isDirty() {
        return controller.isDirty();
      },
      getActiveDocId() {
        return controller.getActiveDocId();
      },
      getSnapshot() {
        return controller.getSnapshot() as unknown as Record<string, unknown>;
      },
      unmount() {
        if (window.__gotaAiAuthoring) delete window.__gotaAiAuthoring;
        slots.forceRender = null;
        slots.onToggleLinksPanel = null;
        slots.onFocusTitle = null;
        root.unmount();
        pluginMount.remove();
      },
    };
    return instance;
  },
};

// Re-exported for host-contract tests that exercise the pure trigger helper.
export { findDoubleBracketEnd };
