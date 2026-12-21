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
  type KdocEditorHandle,
} from "@docfabric/kdoc-editor-bundle";
import { KdocDiffView } from "@docfabric/kdoc-editor-bundle/diff";
import {
  renderMermaidToPng,
  type MermaidPngResult,
} from "@docfabric/kdoc-editor-bundle/renderer";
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
  createEditorHostController,
  fetchDrawingPreviewViaBridge,
  uploadAssetViaBridge,
  type EditorHandleLike,
  type HostDocumentPayload,
  type MygoCall,
} from "./editorHost.ts";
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

interface MygoBridge {
  call<T = unknown>(method: string, ...args: unknown[]): Promise<T>;
}

interface LinkPickerState {
  open: boolean;
  query: string;
  results: LinkSearchResult[];
  selectedIndex: number;
  loading: boolean;
  error: string;
  anchor: DocumentLinkAnchor;
  replacing: boolean;
}

interface DocumentLinkEntryPayload {
  doc_id: string;
  title: string;
  block_id?: string;
  source_block_id?: string;
  occurrence_id?: string;
  snippet?: string;
}

interface DocumentLinksPayload {
  doc_id: string;
  title: string;
  outlinks: DocumentLinkEntryPayload[];
  backlinks: DocumentLinkEntryPayload[];
}

interface LinkSearchResponsePayload {
  results?: LinkSearchResult[];
}

declare global {
  interface Window {
    mygo?: MygoBridge;
    __gotaRenderMermaidPng?: (code: string) => Promise<MermaidPngResult>;
    __gotaLastHostShortcut?: string;
    __gotaEditorReady?: boolean;
    __gotaHost?: ReturnType<typeof createEditorHostController>;
    __gotaPendingDocumentLinkRequest?: DocumentLinkRequestLike | null;
  }
}

const DEFAULT_SAMPLE_SHA =
  "0000000000000000000000000000000000000000000000000000000000000000";

const EMPTY_KDOC: Record<string, unknown> = {
  schema: "kdoc",
  version: 1,
  type: "document",
  content: [],
};

const EMPTY_LINKS: DocumentLinksPayload = {
  doc_id: "",
  title: "",
  outlinks: [],
  backlinks: [],
};

const INITIAL_LINK_PICKER: LinkPickerState = {
  open: false,
  query: "",
  results: [],
  selectedIndex: 0,
  loading: false,
  error: "",
  anchor: { left: 16, top: 16 },
  replacing: false,
};

function MermaidOffscreenWorker() {
  useEffect(() => {
    window.__gotaRenderMermaidPng = async (code: string) => {
      return renderMermaidToPng(code, {
        scale: 2,
        maxWidthPx: 1400,
      });
    };
    return () => {
      delete window.__gotaRenderMermaidPng;
    };
  }, []);

  return createElement("div", { "data-testid": "mermaid-worker-ready" }, "mermaid-worker-ready");
}

function selectionAnchor(rootEl: HTMLElement | null): DocumentLinkAnchor {
  try {
    const selection = window.getSelection?.();
    if (selection && selection.rangeCount > 0) {
      const range = selection.getRangeAt(0);
      const rect = range.getBoundingClientRect();
      if (rect && (rect.left !== 0 || rect.top !== 0 || rect.width !== 0 || rect.height !== 0)) {
        return {
          left: Math.max(8, Math.round(rect.left)),
          top: Math.max(8, Math.round(rect.bottom + 4)),
        };
      }
    }
  } catch {
    // fall through to editor bounds
  }
  try {
    const hostRect = rootEl?.getBoundingClientRect();
    if (hostRect && (hostRect.left !== 0 || hostRect.top !== 0)) {
      return {
        left: Math.max(8, Math.round(hostRect.left + 40)),
        top: Math.max(8, Math.round(hostRect.top + 40)),
      };
    }
  } catch {
    // ignore
  }
  return { left: 16, top: 16 };
}

export function App() {
  const params = useMemo(
    () => new URLSearchParams(window.location.search),
    [],
  );
  const isMermaidWorker = params.get("mode") === "mermaid";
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
    });
  }
  const controller = controllerRef.current;
  const snapshot = controller.getSnapshot();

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
      blockId: result.block_id?.trim() || undefined,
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

  const sampleDoc = useMemo(
    () => createSpikeSampleDocument(assetId),
    [assetId],
  );

  if (isMermaidWorker) {
    return createElement(MermaidOffscreenWorker);
  }

  const showDiff =
    snapshot.has_document && snapshot.view_mode === "diff";

  const renderLinkEntry = (entry: DocumentLinkEntryPayload) =>
    createElement(
      "button",
      {
        type: "button",
        className: "gota-links-entry",
        "data-testid": "document-link-entry",
        "data-doc-id": entry.doc_id,
        ...(entry.block_id ? { "data-block-id": entry.block_id } : {}),
        key: `${entry.doc_id}:${entry.block_id ?? ""}:${entry.occurrence_id ?? ""}`,
        onClick: () => {
          void window.mygo
            ?.call("HostBridge.OpenDocumentAt", entry.doc_id, entry.block_id ?? "")
            .catch(() => {
              // Ignore bridge errors in standalone preview.
            });
        },
      },
      createElement("span", { className: "gota-links-entry-title" }, entry.title || entry.doc_id),
      entry.snippet
        ? createElement("span", { className: "gota-links-entry-snippet" }, entry.snippet)
        : null,
    );

  const linkPickerElement = linkPicker.open
    ? createElement(
        "div",
        {
          className: "gota-link-picker",
          "data-testid": "document-link-picker",
          role: "dialog",
          "aria-label": "Insert document link",
          style: {
            position: "fixed",
            left: `${Math.max(8, linkPicker.anchor.left)}px`,
            top: `${Math.max(8, linkPicker.anchor.top)}px`,
            zIndex: 40,
          },
        },
        createElement("input", {
          ref: linkPickerInputRef,
          type: "text",
          className: "gota-link-picker-input",
          "data-testid": "document-link-picker-input",
          placeholder: "搜索文档或块…",
          value: linkPicker.query,
          onChange: (ev: { target: { value: string } }) => {
            const value = ev.target.value;
            setLinkPicker((prev) => ({ ...prev, query: value }));
            void runLinkSearch(value);
          },
          onKeyDown: (ev: {
            key: string;
            preventDefault?: () => void;
          }) => {
            if (ev.key === "Escape") {
              ev.preventDefault?.();
              closeLinkPicker();
              return;
            }
            if (ev.key === "ArrowDown") {
              ev.preventDefault?.();
              setLinkPicker((prev) => ({
                ...prev,
                selectedIndex: Math.min(
                  prev.results.length - 1,
                  prev.selectedIndex + 1,
                ),
              }));
              return;
            }
            if (ev.key === "ArrowUp") {
              ev.preventDefault?.();
              setLinkPicker((prev) => ({
                ...prev,
                selectedIndex: Math.max(0, prev.selectedIndex - 1),
              }));
              return;
            }
            if (ev.key === "Enter") {
              ev.preventDefault?.();
              const choice =
                linkPicker.results[linkPicker.selectedIndex] ??
                linkPicker.results[0];
              if (choice) applyDocumentLinkResult(choice);
            }
          },
        }),
        linkPicker.loading
          ? createElement("div", { className: "gota-link-picker-status" }, "搜索中…")
          : null,
        linkPicker.error
          ? createElement("div", { className: "gota-link-picker-error" }, linkPicker.error)
          : null,
        createElement(
          "div",
          { className: "gota-link-picker-results" },
          ...linkPicker.results.map((result, index) =>
            createElement(
              "button",
              {
                type: "button",
                key: `${result.match_type ?? "hit"}:${result.doc_id}:${result.block_id ?? ""}`,
                className:
                  index === linkPicker.selectedIndex
                    ? "gota-link-picker-option is-selected"
                    : "gota-link-picker-option",
                "data-testid": "document-link-option",
                "data-doc-id": result.doc_id,
                ...(result.block_id ? { "data-block-id": result.block_id } : {}),
                onMouseDown: (ev: { preventDefault?: () => void }) =>
                  ev.preventDefault?.(),
                onClick: () => applyDocumentLinkResult(result),
              },
              createElement("span", { className: "gota-link-picker-title" }, result.title || result.doc_id),
              result.plain_snippet && result.plain_snippet !== result.title
                ? createElement("span", { className: "gota-link-picker-snippet" }, result.plain_snippet)
                : null,
            ),
          ),
        ),
      )
    : null;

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
      { style: { display: showDiff ? "none" : "block" } },
      createElement(KdocEditor, {
        key: assetId,
        ref: editorRef,
        defaultValue: sampleDoc,
        imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
        allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
        resourceAdapter,
        previewHost: previewHostRef,
        insertKinds: GOTA_INSERT_KINDS,
        ignoredShortcuts: [...GOTA_HOST_SHORTCUTS],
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
    showDiff
      ? createElement(
          "div",
          {
            className: "gota-diff-container",
            "data-testid": "gota-diff-container",
          },
          conflictMerge?.kind === "content"
            ? createElement(KdocDiffView, {
                left: {
                  label: conflictMerge.local_label || "本地 (Local)",
                  format: "kdoc",
                  content: conflictMerge.local?.kdoc ?? EMPTY_KDOC,
                },
                right: {
                  label: conflictMerge.remote_label || "远端 (Remote)",
                  format: "kdoc",
                  content: conflictMerge.remote?.kdoc ?? EMPTY_KDOC,
                },
                mode: "merge",
                decisions: mergeDecisions,
                onDecisionChange: (
                  decisions: Parameters<
                    NonNullable<
                      React.ComponentProps<typeof KdocDiffView>["onDecisionChange"]
                    >
                  >[0],
                  change: Parameters<
                    NonNullable<
                      React.ComponentProps<typeof KdocDiffView>["onDecisionChange"]
                    >
                  >[1],
                ) => {
                  controller.handleMergeDecisionChange(decisions, change);
                  forceRender();
                },
                resourceAdapter,
                imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
                allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
                allowLoopbackHttp: false,
                previewHost: previewHostRef,
                locale: "zh",
                className: "gota-conflict-diff",
              })
            : conflictMerge?.kind === "metadata"
              ? createElement(
                  "div",
                  {
                    className: "gota-metadata-conflict-notice",
                    "data-testid": "gota-metadata-conflict-notice",
                  },
                  "仅元数据冲突：请在原生冲突面板逐字段确认（无需正文 Diff）。",
                )
              : proposalMerge && proposalMerge.kind !== "meta" && proposalMerge.target_kdoc
                ? createElement(
                    "div",
                    {
                      "data-testid": "gota-proposal-diff",
                      "data-proposal-id": proposalMerge.proposal_id,
                      "data-stale": proposalMerge.stale ? "true" : "false",
                    },
                    createElement(KdocDiffView, {
                      left: {
                        label: proposalMerge.local_label || "当前本地 (Local)",
                        format: "kdoc",
                        content: proposalMerge.local?.kdoc ?? EMPTY_KDOC,
                      },
                      right: {
                        label: proposalMerge.target_label || "提案目标 (Proposal)",
                        format: "kdoc",
                        content: proposalMerge.target_kdoc ?? EMPTY_KDOC,
                      },
                      mode: "merge",
                      decisions: proposalMergeDecisions,
                      onDecisionChange: (
                        decisions: Parameters<
                          NonNullable<
                            React.ComponentProps<typeof KdocDiffView>["onDecisionChange"]
                          >
                        >[0],
                        change: Parameters<
                          NonNullable<
                            React.ComponentProps<typeof KdocDiffView>["onDecisionChange"]
                          >
                        >[1],
                      ) => {
                        controller.handleProposalMergeDecisionChange(decisions, change);
                        forceRender();
                      },
                      resourceAdapter,
                      imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
                      allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
                      allowLoopbackHttp: false,
                      previewHost: previewHostRef,
                      locale: "zh",
                      className: "gota-proposal-diff",
                    }),
                  )
                : proposalMerge?.kind === "meta"
                  ? createElement(
                      "div",
                      {
                        className: "gota-metadata-proposal-notice",
                        "data-testid": "gota-metadata-proposal-notice",
                      },
                      "仅元数据提案：请在原生提案队列中接受或拒绝（无需正文 Diff）。",
                    )
                  : createElement(
                      "div",
                      {
                        className: "gota-diff-placeholder",
                        "data-testid": "gota-diff-placeholder",
                      },
                      createElement("strong", null, snapshot.title || "Diff"),
                      createElement(
                        "p",
                        null,
                        "Diff review view is not wired in this ticket yet.",
                      ),
                    ),
          mergeResult?.error
            ? createElement(
                "div",
                {
                  className: "gota-merge-error",
                  "data-testid": "gota-merge-error",
                  role: "alert",
                },
                mergeResult.error,
              )
            : null,
          proposalMergeResult?.error
            ? createElement(
                "div",
                {
                  className: "gota-proposal-merge-error",
                  "data-testid": "gota-proposal-merge-error",
                  role: "alert",
                },
                proposalMergeResult.error,
              )
            : null,
        )
      : null,
    createElement(
      "div",
      { className: "gota-links-toggle-wrap" },
      createElement(
        "button",
        {
          type: "button",
          className: "gota-links-toggle",
          "data-testid": "toggle-links-panel",
          onClick: () => setLinksPanelOpen((open) => !open),
        },
        linksPanelOpen ? "隐藏双链" : "双链",
      ),
    ),
    linksPanelOpen
      ? createElement(
          "aside",
          {
            className: "gota-links-panel",
            "data-testid": "document-links-panel",
          },
          createElement(
            "div",
            { className: "gota-links-panel-title" },
            `双链 · ${linksData.title || snapshot.title || "文档"}`,
          ),
          linksError
            ? createElement("div", { className: "gota-links-error" }, linksError)
            : null,
          createElement(
            "section",
            { className: "gota-links-section", "data-testid": "outlinks-section" },
            createElement("h4", null, `出链 (${linksData.outlinks.length})`),
            ...(linksData.outlinks.length > 0
              ? linksData.outlinks.map(renderLinkEntry)
              : [createElement("div", { className: "gota-links-empty" }, "没有出链")]),
          ),
          createElement(
            "section",
            { className: "gota-links-section", "data-testid": "backlinks-section" },
            createElement("h4", null, `反向链接 (${linksData.backlinks.length})`),
            ...(linksData.backlinks.length > 0
              ? linksData.backlinks.map(renderLinkEntry)
              : [createElement("div", { className: "gota-links-empty" }, "没有反向链接")]),
          ),
        )
      : null,
    linkPickerElement,
  );
}

// Re-exported for host-contract tests that exercise the pure trigger helper.
export { findDoubleBracketEnd };
