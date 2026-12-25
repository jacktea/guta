import { useEffect, useMemo, useRef } from "react";
import {
  attachKdocMermaid,
  attachKdocTabs,
  revealKdocAnchor,
} from "@docfabric/kdoc-editor-bundle/renderer";
import {
  attachCodeBlockDelegation,
  attachLightboxDelegation,
  renderSiteKdocBody,
  type LightboxItem,
} from "../kdocAdapter.ts";
import type { SiteTexts } from "../i18n.ts";
import type { DocPayload } from "../types.ts";

interface KdocViewProps {
  doc: DocPayload;
  texts: SiteTexts;
  activeBlockId?: string;
  onOpenLightbox: (item: LightboxItem, items: LightboxItem[], index: number) => void;
}

export function KdocView({ doc, texts, activeBlockId, onOpenLightbox }: KdocViewProps) {
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const html = useMemo(
    () => renderSiteKdocBody(doc, texts.locale),
    [doc, texts.locale],
  );

  useEffect(() => {
    const root = bodyRef.current;
    if (!root) return;
    const detachMermaid = attachKdocMermaid(root);
    const detachTabs = attachKdocTabs(root);
    const detachCode = attachCodeBlockDelegation(root, texts);
    const detachLightbox = attachLightboxDelegation(root, onOpenLightbox);
    return () => {
      detachMermaid();
      detachTabs();
      detachCode();
      detachLightbox();
    };
  }, [html, texts, onOpenLightbox]);

  useEffect(() => {
    const root = bodyRef.current;
    if (!root || !activeBlockId) return;
    const resolvedId = doc.markdown_anchors?.[activeBlockId] ?? activeBlockId;
    const safeSelector =
      typeof CSS !== "undefined" && typeof CSS.escape === "function"
        ? `[data-block-id="${CSS.escape(resolvedId)}"], #${CSS.escape(resolvedId)}`
        : `[data-block-id="${resolvedId.replace(/"/g, '\\"')}"]`;
    const target = root.querySelector(safeSelector) as HTMLElement | null;
    if (target) {
      revealKdocAnchor(target);
    }
  }, [doc, activeBlockId, html]);

  return <div ref={bodyRef} className="kdoc-body gota-site-kdoc" dangerouslySetInnerHTML={{ __html: html }} />;
}
