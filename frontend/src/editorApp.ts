import { createElement, useEffect, useMemo, useReducer, useRef } from "react";
import {
  KdocEditor,
  type KdocEditorHandle,
} from "@docfabric/kdoc-editor-bundle";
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

interface MygoBridge {
  call<T = unknown>(method: string, ...args: unknown[]): Promise<T>;
}

interface PendingDocumentLinkRequest {
  replacing: boolean;
  apply(target: { documentId: string; blockId?: string }): void;
}

declare global {
  interface Window {
    mygo?: MygoBridge;
    __gotaRenderMermaidPng?: (code: string) => Promise<MermaidPngResult>;
    __gotaLastHostShortcut?: string;
    __gotaEditorReady?: boolean;
    __gotaHost?: ReturnType<typeof createEditorHostController>;
    __gotaPendingDocumentLinkRequest?: PendingDocumentLinkRequest | null;
  }
}

const DEFAULT_SAMPLE_SHA =
  "0000000000000000000000000000000000000000000000000000000000000000";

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

  const snapshot = controller.getSnapshot();
  const showDiff =
    snapshot.has_document && snapshot.view_mode === "diff";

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
        onRequestDocumentLink: (request: PendingDocumentLinkRequest) => {
          // Placeholder handoff for the document-link picker built in later tickets.
          window.__gotaPendingDocumentLinkRequest = request;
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
            className: "gota-diff-placeholder",
            "data-testid": "gota-diff-placeholder",
          },
          createElement("strong", null, snapshot.title || "Diff"),
          createElement(
            "p",
            null,
            "Diff review view is not wired in this ticket yet.",
          ),
        )
      : null,
  );
}
