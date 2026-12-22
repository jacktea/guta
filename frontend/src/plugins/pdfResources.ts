export const PDFJS_STATIC_BASE = "mygo://localhost/pdfjs/";

export interface PdfJsResourceOptions {
  workerSrc: string;
  cMapUrl: string;
  standardFontDataUrl: string;
  cMapPacked?: boolean;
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
