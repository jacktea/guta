import { createElement, useEffect } from "react";
import {
  renderMermaidToPng,
  type MermaidPngResult,
} from "@docfabric/kdoc-editor-bundle/renderer";
import {
  extractPdfPagesWithModule,
  type PdfExtractionModuleLike,
  type PdfExtractionResult,
} from "./pdfExtraction.ts";
import { pdfJsResources } from "./plugins/pdfResources.ts";
import type { createEditorHostController } from "./editorHost.ts";
import type {
  DocumentLinkAnchor,
  DocumentLinkRequestLike,
  LinkSearchResult,
} from "./documentLinkPicker.ts";

export interface MygoBridge {
  call<T = unknown>(method: string, ...args: unknown[]): Promise<T>;
}

export interface LinkPickerState {
  open: boolean;
  query: string;
  results: LinkSearchResult[];
  selectedIndex: number;
  loading: boolean;
  error: string;
  anchor: DocumentLinkAnchor;
  replacing: boolean;
}

export interface DocumentLinkEntryPayload {
  doc_id: string;
  title: string;
  block_id?: string;
  source_block_id?: string;
  occurrence_id?: string;
  snippet?: string;
}

export interface DocumentLinksPayload {
  doc_id: string;
  title: string;
  outlinks: DocumentLinkEntryPayload[];
  backlinks: DocumentLinkEntryPayload[];
}

export interface LinkSearchResponsePayload {
  results?: LinkSearchResult[];
}

declare global {
  interface Window {
    mygo?: MygoBridge;
    __gutaRenderMermaidPng?: (code: string) => Promise<MermaidPngResult>;
    __gutaExtractPdfPages?: (source: string) => Promise<PdfExtractionResult>;
    __gutaLastHostShortcut?: string;
    __gutaEditorReady?: boolean;
    __gutaHost?: ReturnType<typeof createEditorHostController>;
    __gutaPendingDocumentLinkRequest?: DocumentLinkRequestLike | null;
  }
}

export const DEFAULT_SAMPLE_SHA =
  "0000000000000000000000000000000000000000000000000000000000000000";

export const EMPTY_KDOC: Record<string, unknown> = {
  schema: "kdoc",
  version: 1,
  type: "document",
  content: [],
};

export const EMPTY_LINKS: DocumentLinksPayload = {
  doc_id: "",
  title: "",
  outlinks: [],
  backlinks: [],
};

export const INITIAL_LINK_PICKER: LinkPickerState = {
  open: false,
  query: "",
  results: [],
  selectedIndex: 0,
  loading: false,
  error: "",
  anchor: { left: 16, top: 16 },
  replacing: false,
};

export function MermaidOffscreenWorker() {
  useEffect(() => {
    window.__gutaRenderMermaidPng = async (code: string) => {
      return renderMermaidToPng(code, {
        scale: 2,
        maxWidthPx: 1400,
      });
    };
    return () => {
      delete window.__gutaRenderMermaidPng;
    };
  }, []);

  return createElement("div", { "data-testid": "mermaid-worker-ready" }, "mermaid-worker-ready");
}

export function PdfExtractionWorker() {
  useEffect(() => {
    window.__gutaExtractPdfPages = async (source: string) => {
      const container = document.createElement("div");
      container.style.display = "none";
      document.body?.appendChild(container);
      try {
        const module = (await import("@jacktea/pdf-viewer-component")) as unknown as PdfExtractionModuleLike;
        return await extractPdfPagesWithModule(
          module,
          source,
          pdfJsResources(),
          () => container,
        );
      } finally {
        container.remove();
      }
    };
    return () => {
      delete window.__gutaExtractPdfPages;
    };
  }, []);

  return createElement("div", { "data-testid": "pdf-extraction-worker-ready" }, "pdf-extraction-worker-ready");
}

export function selectionAnchor(rootEl: HTMLElement | null): DocumentLinkAnchor {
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
