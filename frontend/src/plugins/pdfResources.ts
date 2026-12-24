export const PDFJS_STATIC_BASE = "mygo://localhost/pdfjs/";

export interface PdfToolsResourceOptions {
  wasmUrl?: string;
  workerUrl?: string;
}

export interface PdfJsResourceOptions {
  workerSrc: string;
  cMapUrl: string;
  standardFontDataUrl: string;
  cMapPacked?: boolean;
  tools?: PdfToolsResourceOptions;
}

/** Offline PDF.js resource URLs served by Gota's mygo:// protocol. */
export function pdfJsResources(baseUrl: string = PDFJS_STATIC_BASE): PdfJsResourceOptions {
  const base = baseUrl.endsWith("/") ? baseUrl : `${baseUrl}/`;
  return {
    workerSrc: `${base}pdf.worker.min.mjs`,
    cMapUrl: `${base}cmaps/`,
    standardFontDataUrl: `${base}standard_fonts/`,
    cMapPacked: true,
  };
}

/**
 * On-demand PDF tools assets (annotated PDF export) served from the same
 * pdfjs/ directory. pdf-viewer-core 1.0+ requires explicit injection; without
 * it the tools stay disabled while preview rendering is unaffected.
 */
export function pdfToolsResources(baseUrl: string = PDFJS_STATIC_BASE): PdfToolsResourceOptions {
  const base = baseUrl.endsWith("/") ? baseUrl : `${baseUrl}/`;
  return {
    wasmUrl: `${base}pdf_tools_bg.wasm`,
    workerUrl: `${base}pdf-tools-worker.js`,
  };
}
