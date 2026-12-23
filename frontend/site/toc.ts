// Pure TOC extraction and scroll-spy built on @docfabric/kdoc-editor-bundle/renderer
// helpers only (avoids pulling @tiptap/* / ProseMirror via editor/core into dist-site).

import {
  advanceHeadingCounters,
  normalizeHeadingLevel,
  type KDocNode,
} from "@docfabric/kdoc-editor-bundle/renderer";

export interface DocumentTocItem {
  id: string;
  blockId: string | null;
  level: number;
  text: string;
  depth: number;
  number?: string;
}

function normalizeLevel(raw: unknown): number {
  const num = typeof raw === "number" ? Math.trunc(raw) : Number(raw);
  if (!Number.isFinite(num) || num < 1 || num > 6) return 2;
  return num;
}

function extractHeadingText(nodes: readonly KDocNode[] | undefined): string {
  const parts: string[] = [];
  const walk = (items: readonly KDocNode[] | undefined) => {
    if (!items) return;
    for (const child of items) {
      if (child.type === "text") {
        parts.push(child.text ?? "");
      } else if (child.type === "hardBreak") {
        parts.push(" ");
      } else if (child.type === "mention") {
        parts.push(`@${String(child.attrs?.userId ?? "")}`);
      } else if (child.type === "inlineMath") {
        const latex = typeof child.attrs?.latex === "string" ? child.attrs.latex : "";
        if (latex) parts.push(`$${latex}$`);
      } else if (Array.isArray(child.content)) {
        walk(child.content);
      }
    }
  };
  walk(nodes);
  return parts.join("").replace(/\s+/g, " ").trim();
}

export function extractDocumentTocFromJson(
  doc: Record<string, unknown> | KDocNode | null | undefined,
): DocumentTocItem[] {
  if (!doc) return [];
  const raw: Array<{ blockId: string | null; level: number; text: string; number?: string }> = [];
  const counters = [0, 0, 0, 0, 0, 0];

  const walk = (node: KDocNode) => {
    if (!node || node.type === "codeBlock") return;
    if (node.type === "heading") {
      const level = normalizeHeadingLevel(node.attrs?.level);
      const num =
        node.attrs?.numbering === true
          ? advanceHeadingCounters(
              counters,
              level,
              typeof node.attrs?.numberingStart === "number"
                ? node.attrs.numberingStart
                : undefined,
            )
          : undefined;
      const text = extractHeadingText(node.content);
      if (text.length > 0) {
        const rawId = node.attrs?.id ?? node.id;
        raw.push({
          blockId: typeof rawId === "string" && rawId ? rawId : null,
          level: normalizeLevel(node.attrs?.level),
          text,
          ...(num ? { number: num } : {}),
        });
      }
      return;
    }
    if (Array.isArray(node.content)) {
      for (const child of node.content) {
        walk(child);
      }
    }
  };

  walk(doc as KDocNode);
  if (raw.length === 0) return [];
  const minLevel = Math.min(...raw.map((item) => item.level));
  const seen = new Map<string, number>();
  return raw.map((item, index) => {
    const base = item.blockId ?? `heading-${index}`;
    const count = seen.get(base) ?? 0;
    seen.set(base, count + 1);
    const id = count === 0 ? base : `${base}#${count}`;
    return {
      id,
      blockId: item.blockId,
      level: item.level,
      text: item.text,
      depth: item.level - minLevel,
      ...(item.number ? { number: item.number } : {}),
    };
  });
}

export function activeTocIdByScroll(
  entries: ReadonlyArray<{ id: string; top: number }>,
  viewportTop: number,
  offset = 84,
): string | null {
  if (entries.length === 0) return null;
  const threshold = viewportTop + offset;
  let active = entries[0].id;
  for (const entry of entries) {
    if (entry.top <= threshold) {
      active = entry.id;
    }
  }
  return active;
}
