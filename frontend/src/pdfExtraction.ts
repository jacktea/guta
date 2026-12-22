import type { PdfJsResourceOptions } from "./plugins/pdfResources.ts";

export interface ExtractedPdfPage {
  page: number;
  text: string;
}

export interface PdfExtractionResult {
  ok: boolean;
  pageCount: number;
  pages: ExtractedPdfPage[];
  hasTextLayer?: boolean;
  error?: string;
}

export interface PdfDocumentPageLike {
  pageIndex?: number;
  text?: string;
}

export interface PdfDocumentModelLike {
  pages: readonly PdfDocumentPageLike[];
  text?: string;
}

export interface HeadlessViewerLike {
  loadDocument(source: string): Promise<void>;
  getDocumentModel(): Promise<PdfDocumentModelLike | undefined>;
  unloadDocument?: () => void;
  destroy?: () => void;
}

export interface PdfExtractionModuleLike {
  setPdfJsResources?: (options: Partial<PdfJsResourceOptions>) => void;
  createHeadlessViewer?: (options: Record<string, unknown>) => HeadlessViewerLike;
}

/**
 * Runs deterministic per-page text extraction through the public
 * @jacktea/pdf-viewer-component headless API, always releasing document memory
 * with unloadDocument()/destroy() even on failure.
 */
export async function extractPdfPagesWithModule(
  module: PdfExtractionModuleLike,
  source: string,
  resources: Partial<PdfJsResourceOptions>,
  makeContainer: () => unknown,
): Promise<PdfExtractionResult> {
  let viewer: HeadlessViewerLike | null = null;
  try {
    if (!module || typeof module.createHeadlessViewer !== "function") {
      throw new Error("createHeadlessViewer is unavailable");
    }
    module.setPdfJsResources?.(resources);
    const container = makeContainer();
    viewer = module.createHeadlessViewer({ container, pdfJsResources: resources });
    if (!viewer) throw new Error("createHeadlessViewer returned no viewer");
    await viewer.loadDocument(source);
    const model = await viewer.getDocumentModel();
    const rawPages = Array.isArray(model?.pages) ? model!.pages : [];
    const pages = rawPages.map((page, index) => {
      const pageIndex =
        typeof page?.pageIndex === "number" && Number.isFinite(page.pageIndex)
          ? page.pageIndex
          : index;
      return {
        page: pageIndex + 1,
        text: typeof page?.text === "string" ? page.text : "",
      };
    });
    return {
      ok: true,
      pageCount: pages.length,
      pages,
      hasTextLayer: pages.some((p) => p.text.trim() !== ""),
    };
  } catch (err) {
    return {
      ok: false,
      pageCount: 0,
      pages: [],
      hasTextLayer: false,
      error: err instanceof Error ? err.message : String(err),
    };
  } finally {
    if (viewer) {
      try {
        viewer.unloadDocument?.();
      } catch {
        // continue to destroy even if unload fails
      }
      try {
        viewer.destroy?.();
      } catch {
        // ignore teardown errors
      }
    }
  }
}
