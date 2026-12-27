import { useEffect, useRef, useState } from "react";
import { pdfJsResources } from "../../src/plugins/pdfResources.ts";
import type { ThemeDefinition } from "../../src/theme.ts";
import type { SiteTexts } from "../i18n.ts";
import { buildReadOnlyPdfViewerConfig } from "../pdfConfig.ts";
import { applySiteThemeToPdfViewer } from "../theme.ts";
import type { DocPayload } from "../types.ts";

interface PdfViewerElementLike extends HTMLElement {
  setConfig?: (config: Record<string, unknown>) => void;
  loadDocument: (source: string) => Promise<void>;
  importData?: (data: Record<string, unknown>) => Promise<void>;
}

interface PdfViewProps {
  doc: DocPayload;
  theme: ThemeDefinition;
  texts: SiteTexts;
}

export function PdfView({ doc, theme, texts }: PdfViewProps) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const viewerRef = useRef<PdfViewerElementLike | null>(null);
  const [status, setStatus] = useState<string>(texts.pdfLoading);
  const [error, setError] = useState<string>("");

  const pdf = doc.pdf;
  const pdfUrl = pdf && !pdf.missing ? pdf.url : "";
  const hasAnnotations = Boolean(pdf?.has_annotations);

  useEffect(() => {
    if (!pdfUrl) return;
    const host = hostRef.current;
    if (!host) return;
    let cancelled = false;
    setStatus(texts.pdfLoading);
    setError("");
    host.innerHTML = "";

    void (async () => {
      try {
        const mod = await import("@jacktea/pdf-viewer-component");
        if (cancelled) return;
        mod.setPdfJsResources?.(pdfJsResources("./pdfjs/"));
        mod.definePdfViewer?.();
        const viewer = document.createElement("pdf-viewer") as unknown as PdfViewerElementLike;
        viewer.style.width = "100%";
        viewer.style.height = "100%";
        viewer.style.display = "block";
        viewer.style.setProperty("--pv-header-height", "0px");
        viewer.setAttribute("compact", "");
        viewer.setConfig?.(
          buildReadOnlyPdfViewerConfig(theme.mode, texts.locale, { hasAnnotations }),
        );
        host.appendChild(viewer);
        applySiteThemeToPdfViewer(viewer, theme);
        viewerRef.current = viewer;

        await viewer.loadDocument(pdfUrl);
        if (cancelled) return;
        applySiteThemeToPdfViewer(viewer, theme);

        if (pdf?.has_annotations && pdf.annotations_url && typeof viewer.importData === "function") {
          try {
            const res = await fetch(pdf.annotations_url);
            if (!res.ok) throw new Error(`HTTP ${res.status}`);
            const data = (await res.json()) as Record<string, unknown>;
            if (!cancelled) {
              await viewer.importData(data);
            }
          } catch {
            if (!cancelled) {
              setStatus(texts.pdfAnnotationError);
              return;
            }
          }
        }
        if (!cancelled) setStatus("");
      } catch (err) {
        if (!cancelled) {
          setStatus("");
          setError(`${texts.pdfLoadError}: ${err instanceof Error ? err.message : String(err)}`);
        }
      }
    })();

    return () => {
      cancelled = true;
      viewerRef.current = null;
      host.innerHTML = "";
    };
  }, [pdfUrl, hasAnnotations, pdf?.annotations_url, texts.locale]);

  useEffect(() => {
    const viewer = viewerRef.current;
    if (!viewer) return;
    viewer.setConfig?.(
      buildReadOnlyPdfViewerConfig(theme.mode, texts.locale, { hasAnnotations }),
    );
    applySiteThemeToPdfViewer(viewer, theme);
  }, [theme, texts.locale, hasAnnotations]);

  if (!pdfUrl) {
    return (
      <div className="guta-site-full-empty">
        <div className="guta-site-placeholder" role="status">
          {texts.pdfMissing}
        </div>
      </div>
    );
  }

  return (
    <div className="guta-site-pdf">
      {status && (
        <div className="guta-site-status-banner" role="status">
          {status}
        </div>
      )}
      {error && (
        <div className="guta-site-status-banner is-error" role="alert">
          {error}
        </div>
      )}
      <div ref={hostRef} className="guta-site-pdf-host" />
    </div>
  );
}
