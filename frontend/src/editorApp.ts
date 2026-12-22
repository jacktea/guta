import {
  createElement,
  useEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
} from "react";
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
  createSpikeSampleDocument,
  isValidSha256AssetId,
} from "./editorConfig.ts";
import {
  EMPTY_EDITOR_KDOC,
  createEditorHostController,
  fetchDrawingPreviewViaBridge,
  uploadAssetViaBridge,
  type EditorHandleLike,
  type HostDocumentPayload,
  type MygoCall,
} from "./editorHost.ts";
import { selectedBlockIdsFromSelection } from "./editorSelection.ts";
import {
  detectDoubleBracketTrigger,
  findDoubleBracketEnd,
  insertDocumentLinkIntoKDoc,
  replaceTriggerTextKeepingMarks,
  type DocumentLinkAnchor,
  type DocumentLinkRequestLike,
  type DocumentLinkTrigger,
  type LinkSearchResult,
} from "./documentLinkPicker.ts";
import {
  DEFAULT_SAMPLE_SHA,
  EMPTY_LINKS,
  INITIAL_LINK_PICKER,
  MermaidOffscreenWorker,
  selectionAnchor,
  type DocumentLinksPayload,
  type LinkPickerState,
  type LinkSearchResponsePayload,
} from "./editorAppShared.ts";
import {
  renderDocumentLinksPanel,
  renderLinkPickerDialog,
} from "./editorLinkPanels.ts";
import { renderDiffPanel } from "./editorDiffPanel.ts";
import {
  createAiAuthoringBridge,
  type AiAuthoringHostApi,
} from "./aiAuthoring.ts";
import { DocumentAiModal } from "./editorDocAiModal.ts";

declare global {
  interface Window {
    __gotaAiAuthoring?: AiAuthoringHostApi;
  }
}

export function App() {
  const params = useMemo(
    () => new URLSearchParams(window.location.search),
    [],
  );
  const isMermaidWorker = params.get("mode") === "mermaid";
  const isSpikeMode = params.get("spike") === "1";
  const paramAsset = params.get("asset");
  const initialAssetId = isValidSha256AssetId(paramAsset ?? undefined)
    ? paramAsset!
    : DEFAULT_SAMPLE_SHA;

  const [assetId, setAssetId] = useReducer(
    (_prev: string, next: string) => next,
    initialAssetId,
  );
  const [, forceRender] = useReducer((n: number) => n + 1, 0);

  const editorRef = useRef<KdocEditorHandle>(null);
  const hostRef = useRef<HTMLDivElement>(null);
  const controllerRef = useRef<ReturnType<
    typeof createEditorHostController
  > | null>(null);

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

  if (!controllerRef.current) {
    controllerRef.current = createEditorHostController({
      getEditor: () =>
        (editorRef.current as unknown as EditorHandleLike | null) ?? null,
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
      notifyDirty: (docId: string) => {
        void window.mygo
          ?.call("HostBridge.NotifyEditorDirty", docId)
          .catch(() => {
            // Host bridge may be absent in standalone browser preview.
          });
      },
      onStateChange: () => {
        forceRender();
      },
      onToggleLinksPanel: () => {
        setLinksPanelOpen((open) => !open);
      },
      onFocusTitle: (selectAll: boolean) => {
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
      },
    });
  }
  const controller = controllerRef.current;
  const snapshot = controller.getSnapshot();

  const aiAuthoringBridge = useMemo(
    () =>
      createAiAuthoringBridge({
        getActiveDocId: () => controller.getActiveDocId(),
        locale: "zh-CN",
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
    [controller],
  );

  useEffect(() => {
    if (isMermaidWorker) return;
    window.__gotaAiAuthoring = aiAuthoringBridge.api;
    return () => {
      if (window.__gotaAiAuthoring === aiAuthoringBridge.api) {
        delete window.__gotaAiAuthoring;
      }
    };
  }, [aiAuthoringBridge, isMermaidWorker]);

  const runLinkSearch = async (query: string) => {
    const seq = ++linkPickerSeqRef.current;
    setLinkPicker((prev) => ({ ...prev, query, loading: true, error: "" }));
    const bridge = window.mygo;
    if (!bridge?.call) {
      if (seq === linkPickerSeqRef.current) {
        setLinkPicker((prev) => ({
          ...prev,
          loading: false,
          results: [],
          error: "Search bridge unavailable",
        }));
      }
      return;
    }
    try {
      const resp = await bridge.call<LinkSearchResponsePayload>(
        "HostBridge.Search",
        { query, limit: 10 },
      );
      if (seq !== linkPickerSeqRef.current) return;
      setLinkPicker((prev) => ({
        ...prev,
        loading: false,
        results: Array.isArray(resp?.results) ? resp.results : [],
        selectedIndex: 0,
        error: "",
      }));
    } catch (err) {
      if (seq !== linkPickerSeqRef.current) return;
      setLinkPicker((prev) => ({
        ...prev,
        loading: false,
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

    // Try to obtain the standard DocumentLinkRequest from KdocEditor's own
    // selection toolbar. If it is unavailable (e.g. headless DOM), selecting a
    // result falls back to the equivalent KDoc documentLink insertion below.
    let attempts = 0;
    const tryClaimRequest = () => {
      if (!linkPickerOpenRef.current || pendingLinkRequestRef.current) {
        return;
      }
      const root = hostRef.current;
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

  useEffect(() => {
    if (isMermaidWorker) return;
    window.__gotaHost = controller;
    let cancelled = false;

    const loadInitialState = async () => {
      const bridge = window.mygo;
      if (bridge?.call) {
        try {
          const active = await bridge.call<HostDocumentPayload>(
            "HostBridge.GetActiveDocument",
          );
          if (!cancelled && active?.has_document && active.doc_id) {
            controller.applyHostDocument(active);
            return;
          }
        } catch {
          // Ignore when running standalone in Vite browser preview without Go host.
        }
      }
      if (!cancelled && !paramAsset) {
        try {
          const sha = await bridge?.call<string>(
            "HostBridge.SampleAssetSHA256",
          );
          if (!cancelled && isValidSha256AssetId(sha)) {
            setAssetId(sha);
          }
        } catch {
          // Ignore when running standalone in Vite browser preview without Go host.
        }
      }
    };
    void loadInitialState();

    const onWindowBlur = () => {
      void window.mygo?.call("HostBridge.OnWindowBlur").catch(() => {
        // Host bridge unavailable in standalone preview.
      });
    };
    window.addEventListener("blur", onWindowBlur);

    return () => {
      cancelled = true;
      window.removeEventListener("blur", onWindowBlur);
      if (window.__gotaHost === controller) {
        delete window.__gotaHost;
      }
    };
  }, [controller, isMermaidWorker, paramAsset]);

  useEffect(() => {
    const host = hostRef.current;
    if (!host || isMermaidWorker) return;
    const onScroll = () => {
      const docId = controller.getActiveDocId();
      if (!docId) return;
      void window.mygo
        ?.call("HostBridge.UpdateTabScroll", docId, host.scrollTop)
        .catch(() => {
          // Ignore bridge errors while scrolling.
        });
    };
    host.addEventListener("scroll", onScroll, { passive: true });
    return () => host.removeEventListener("scroll", onScroll);
  }, [controller, isMermaidWorker]);

  // Report selected KDoc block IDs to the Go host so the AI sidebar can attach
  // focused selected-block context (doc_read BlockIDFilter).
  useEffect(() => {
    const host = hostRef.current;
    if (!host || isMermaidWorker) return;
    let lastKey = "";
    const reportSelection = () => {
      const docId = controller.getActiveDocId();
      if (!docId) return;
      const ids = selectedBlockIdsFromSelection(host, window.getSelection?.() ?? null);
      const key = `${docId}|${ids.join(",")}`;
      if (key === lastKey) return;
      lastKey = key;
      void Promise.resolve(
        window.mygo?.call("HostBridge.UpdateEditorSelection", docId, ids),
      ).catch(() => {
        // Host bridge unavailable in standalone preview.
      });
    };
    document.addEventListener("selectionchange", reportSelection);
    return () => document.removeEventListener("selectionchange", reportSelection);
  }, [controller, isMermaidWorker]);

  // Detect "[[" typed in the editor body and open the cursor-anchored picker.
  useEffect(() => {
    const host = hostRef.current;
    if (!host || isMermaidWorker) return;
    let timer: number | null = null;
    const check = () => {
      timer = null;
      if (linkPickerOpenRef.current) return;
      const selection = window.getSelection?.() ?? null;
      const info = detectDoubleBracketTrigger(host, selection);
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
    host.addEventListener("input", schedule);
    host.addEventListener("keyup", schedule);
    host.addEventListener("keydown", onKeyDown, true);
    return () => {
      host.removeEventListener("input", schedule);
      host.removeEventListener("keyup", schedule);
      host.removeEventListener("keydown", onKeyDown, true);
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [controller, isMermaidWorker]);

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
    void window.mygo?.call("HostBridge.RenameNode", docId, trimmed).catch(() => {
      // Host bridge unavailable in standalone preview.
    });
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
  const mergeResult = conflictMerge?.kind === "content"
    ? controller.getConflictMergeResult()
    : null;
  const proposalMerge = controller.getProposalMergePayload();
  const proposalMergeDecisions = controller.getProposalMergeDecisions();
  const proposalMergeResult =
    proposalMerge && proposalMerge.kind !== "meta" && proposalMerge.target_kdoc
      ? controller.getProposalMergeResult()
      : null;

  useEffect(() => {
    if (isMermaidWorker || !activeDocId) {
      setLinksData(EMPTY_LINKS);
      setLinksError("");
      return;
    }
    let cancelled = false;
    const bridge = window.mygo;
    if (!bridge?.call) {
      setLinksData(EMPTY_LINKS);
      return;
    }
    bridge
      .call<DocumentLinksPayload>("HostBridge.GetDocumentLinks", activeDocId)
      .then((data) => {
        if (cancelled) return;
        if (data) {
          setLinksData({
            doc_id: data.doc_id ?? activeDocId,
            title: data.title ?? snapshot.title,
            outlinks: Array.isArray(data.outlinks) ? data.outlinks : [],
            backlinks: Array.isArray(data.backlinks) ? data.backlinks : [],
          });
          setLinksError("");
        }
      })
      .catch((err) => {
        if (cancelled) return;
        setLinksError(err instanceof Error ? err.message : String(err));
      });
    return () => {
      cancelled = true;
    };
  }, [activeDocId, activeRev, linksPanelOpen, isMermaidWorker, snapshot.title]);

  const bridgeCall = useMemo<MygoCall>(
    () => (method, ...args) => {
      if (!window.mygo?.call) {
        return Promise.reject(
          new Error(
            "Go host bridge is unavailable; Base64 fallback is disabled in asset-only mode.",
          ),
        );
      }
      return window.mygo.call(method, ...args);
    },
    [],
  );

  const resourceAdapter = useMemo(
    () =>
      createGotaResourceAdapter({
        uploadAsset: async (file) => uploadAssetViaBridge(bridgeCall, file),
        getDrawingPreview: (drawingId, version) =>
          fetchDrawingPreviewViaBridge(bridgeCall, drawingId, version),
        resolveDocumentTitle: async (documentId) => {
          if (!window.mygo?.call || !documentId) return null;
          try {
            const title = await window.mygo.call<string>(
              "HostBridge.ResolveDocumentTitle",
              documentId,
            );
            return typeof title === "string" && title ? { title } : null;
          } catch {
            return null;
          }
        },
      }),
    [bridgeCall],
  );

  // Read-only drawing preview host: resolves imported dfpkg drawingBlock
  // snapshots through mygo://drawing/<id>/<version>. No openDrawingEditor hook
  // is exposed, so imported drawings stay static/read-only in the editor.
  const previewHostRef = useMemo(
    () => ({
      current: {
        locale: "zh-CN",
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
        },
      },
    }),
    [bridgeCall],
  );

  const initialDoc = useMemo(
    () => (isSpikeMode ? createSpikeSampleDocument(assetId) : EMPTY_EDITOR_KDOC),
    [assetId, isSpikeMode],
  );

  if (isMermaidWorker) {
    return createElement(MermaidOffscreenWorker);
  }

  const showDiff =
    snapshot.has_document && snapshot.view_mode === "diff";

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
      className: "gota-editor-host",
      ref: hostRef,
      "data-doc-id": snapshot.doc_id,
      "data-view-mode": snapshot.view_mode,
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
                  const pm = hostRef.current?.querySelector(".ProseMirror") as HTMLElement | null;
                  pm?.focus();
                }
              },
            }),
          )
        : null,
      createElement(KdocEditor, {
        key: assetId,
        ref: editorRef,
        defaultValue: initialDoc,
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
          openLinkPicker(request, trigger, selectionAnchor(hostRef.current));
        },
        onReady: () => {
          window.__gotaEditorReady = true;
          controller.noteEditorReady();
        },
        onHostShortcut: (shortcut: string, event: KeyboardEvent) => {
          // Prevent WKWebView from also forwarding the key as an unhandled WebViewKey.
          event.preventDefault();
          window.__gotaLastHostShortcut = shortcut;
          void window.mygo?.call("HostBridge.OnHostShortcut", shortcut);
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
    }),
    linksPanelOpen
      ? renderDocumentLinksPanel({
          linksData,
          linksError,
          fallbackTitle: snapshot.title,
          onEntryClick: (entry) => {
            void window.mygo
              ?.call("HostBridge.OpenDocumentAt", entry.doc_id, entry.block_id ?? "")
              .catch(() => {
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
    }),
  );
}

// Re-exported for host-contract tests that exercise the pure trigger helper.
export { findDoubleBracketEnd };
