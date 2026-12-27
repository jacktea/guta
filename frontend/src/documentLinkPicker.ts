export interface LinkSearchResult {
  doc_id: string;
  title: string;
  doc_type?: string;
  mime_type?: string;
  byte_size?: number;
  object_ready?: boolean;
  match_type?: string;
  block_id?: string;
  anchor?: string;
  anchors?: string[];
  top_level_block_id?: string;
  block_type?: string;
  heading_level?: number;
  snippet?: string;
  plain_snippet?: string;
  tags?: string[];
  score?: number;
}

export interface DocumentLinkRequestLike {
  replacing: boolean;
  apply(target: { documentId: string; blockId?: string }): void;
}

export interface DocumentLinkTrigger {
  blockId?: string;
  startOffset?: number;
}

export interface DocumentLinkAnchor {
  left: number;
  top: number;
}

export interface DoubleBracketTriggerInfo extends DocumentLinkTrigger {
  anchor: DocumentLinkAnchor;
  range: Range | null;
}

const KDOC_ID_RE = /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/;

export function generateOccurrenceId(): string {
  const rand = Math.random().toString(36).slice(2, 10);
  const stamp = Date.now().toString(36);
  const id = `link_${stamp}_${rand}`;
  return KDOC_ID_RE.test(id) ? id : `link_${rand || "occ"}`;
}

/** Returns the offset of the trailing "[[" trigger, or null when absent. */
export function findDoubleBracketEnd(textBeforeCaret: string): number | null {
  if (!textBeforeCaret.endsWith("[[")) return null;
  return textBeforeCaret.length - 2;
}

function textOffsetWithinBlock(blockEl: Element, targetNode: Node, targetOffset: number): number {
  let offset = 0;
  let found = false;
  const walk = (node: Node): void => {
    if (found) return;
    if (node === targetNode) {
      if (node.nodeType === 3) {
        offset += targetOffset;
        found = true;
        return;
      }
      for (let i = 0; i < targetOffset && i < node.childNodes.length; i++) {
        walk(node.childNodes[i]);
      }
      found = true;
      return;
    }
    if (node.nodeType === 3) {
      offset += node.textContent?.length ?? 0;
      return;
    }
    for (let i = 0; i < node.childNodes.length; i++) {
      walk(node.childNodes[i]);
      if (found) return;
    }
  };
  walk(blockEl);
  return offset;
}

function anchorFromRangeOrElement(range: Range | null, blockEl: Element | null): DocumentLinkAnchor {
  let rect: { left: number; top: number; width?: number; height?: number } | null = null;
  try {
    rect = range?.getBoundingClientRect?.() ?? null;
  } catch {
    rect = null;
  }
  if (!rect || (rect.left === 0 && rect.top === 0 && rect.width === 0 && rect.height === 0)) {
    try {
      rect = blockEl?.getBoundingClientRect?.() ?? null;
    } catch {
      rect = null;
    }
  }
  const left = Math.max(8, Math.round(rect?.left ?? 16));
  const top = Math.max(8, Math.round((rect?.top ?? 16) + (rect?.height ?? 0) + 4));
  return { left, top };
}

/**
 * Inspects the live DOM selection inside the ProseMirror editor and detects a
 * just-typed "[[" trigger immediately before the caret.
 */
export function detectDoubleBracketTrigger(
  rootEl: Element | null,
  selection: Selection | null,
): DoubleBracketTriggerInfo | null {
  if (!rootEl || !selection || !selection.isCollapsed || selection.rangeCount === 0) {
    return null;
  }
  const anchorNode = selection.anchorNode;
  if (!anchorNode || anchorNode.nodeType !== 3) return null;
  const text = anchorNode.textContent ?? "";
  const offset = selection.anchorOffset;
  const startInNode = findDoubleBracketEnd(text.slice(0, offset));
  if (startInNode === null) return null;
  const element = anchorNode.parentElement;
  if (!rootEl.contains(element as Node)) return null;
  const blockEl = (element?.closest?.("[data-block-id]") ?? element) as Element | null;
  const blockId = blockEl?.getAttribute?.("data-block-id") ?? undefined;
  const startOffset = blockEl ? textOffsetWithinBlock(blockEl, anchorNode, startInNode) : undefined;
  let range: Range | null = null;
  try {
    const doc = anchorNode.ownerDocument ?? (globalThis as { document?: Document }).document;
    if (doc) {
      range = doc.createRange();
      range.setStart(anchorNode, startInNode);
      range.setEnd(anchorNode, offset);
    }
  } catch {
    range = null;
  }
  return {
    blockId,
    startOffset,
    anchor: anchorFromRangeOrElement(range, blockEl),
    range,
  };
}

function cloneJson<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function isDocumentLinkMark(mark: unknown): boolean {
  return Boolean(
    mark &&
      typeof mark === "object" &&
      ((mark as { type?: string }).type === "documentLink" ||
        (mark as { type?: string }).type === "link"),
  );
}

function replaceRangeInTextNodes(
  content: unknown[],
  startOffset: number,
  length: number,
  replacement: string,
  options: {
    marksForReplacement?: (existingMarks: unknown[]) => unknown[];
    fallbackNeedle?: string;
  },
): { content: unknown[]; replaced: boolean } {
  const out: unknown[] = [];
  let cursor = 0;
  let replaced = false;
  for (const raw of content) {
    const node = raw as Record<string, unknown> | null;
    if (!node || node.type !== "text" || typeof node.text !== "string") {
      out.push(raw);
      continue;
    }
    const text = node.text;
    const nodeStart = cursor;
    const nodeEnd = cursor + text.length;
    cursor = nodeEnd;
    if (replaced) {
      out.push(node);
      continue;
    }
    let localStart = Math.max(0, startOffset - nodeStart);
    let localEnd = Math.min(text.length, startOffset + length - nodeStart);
    if (nodeEnd <= startOffset || nodeStart >= startOffset + length) {
      // Fallback: search the first occurrence of the trigger text in this node.
      if (options.fallbackNeedle && text.includes(options.fallbackNeedle)) {
        localStart = text.indexOf(options.fallbackNeedle);
        localEnd = localStart + options.fallbackNeedle.length;
      } else {
        out.push(node);
        continue;
      }
    }
    const before = text.slice(0, localStart);
    const after = text.slice(localEnd);
    const existingMarks = Array.isArray(node.marks) ? node.marks : [];
    const marks = options.marksForReplacement
      ? options.marksForReplacement(existingMarks)
      : existingMarks;
    if (before) {
      out.push({
        ...node,
        text: before,
        ...(existingMarks.length > 0 ? { marks: existingMarks } : {}),
      });
    }
    out.push({
      type: "text",
      text: replacement,
      ...(marks.length > 0 ? { marks } : {}),
    });
    if (after) {
      out.push({
        ...node,
        text: after,
        ...(existingMarks.length > 0 ? { marks: existingMarks } : {}),
      });
    }
    replaced = true;
  }
  if (replaced) {
    return { content: mergeAdjacentText(out), replaced: true };
  }
  return { content: out, replaced: false };
}

function mergeAdjacentText(content: unknown[]): unknown[] {
  const out: unknown[] = [];
  for (const raw of content) {
    const node = raw as Record<string, unknown>;
    if (
      node &&
      node.type === "text" &&
      typeof node.text === "string" &&
      out.length > 0
    ) {
      const prev = out[out.length - 1] as Record<string, unknown>;
      if (
        prev.type === "text" &&
        typeof prev.text === "string" &&
        JSON.stringify(prev.marks ?? []) === JSON.stringify(node.marks ?? [])
      ) {
        out[out.length - 1] = { ...prev, text: prev.text + node.text };
        continue;
      }
    }
    out.push(raw);
  }
  return out;
}

function findBlockById(node: unknown, blockId: string | undefined): Record<string, unknown> | null {
  if (!node || typeof node !== "object") return null;
  const map = node as Record<string, unknown>;
  if (blockId && map.id === blockId) return map;
  const content = Array.isArray(map.content) ? map.content : null;
  if (content) {
    for (const child of content) {
      const found = findBlockById(child, blockId);
      if (found) return found;
    }
  }
  return null;
}

function findBlockContainingTrigger(
  node: unknown,
  needle = "[[",
): Record<string, unknown> | null {
  if (!node || typeof node !== "object") return null;
  const map = node as Record<string, unknown>;
  const content = Array.isArray(map.content) ? map.content : null;
  if (content && content.some((child) => isTextNodeContaining(child, needle))) {
    return map;
  }
  if (content) {
    for (const child of content) {
      const found = findBlockContainingTrigger(child, needle);
      if (found) return found;
    }
  }
  return null;
}

function isTextNodeContaining(node: unknown, needle: string): boolean {
  if (!node || typeof node !== "object") return false;
  const map = node as Record<string, unknown>;
  if (map.type === "text" && typeof map.text === "string" && map.text.includes(needle)) {
    return true;
  }
  const content = Array.isArray(map.content) ? map.content : null;
  if (!content) return false;
  return content.some((child) => isTextNodeContaining(child, needle));
}

/**
 * Inserts a standard KDoc documentLink mark where "[[" was typed, replacing
 * the trigger text with the target title. Never creates an ordinary `link`
 * mark or a kdoc:// href.
 */
export function insertDocumentLinkIntoKDoc(
  kdoc: Record<string, unknown>,
  options: {
    target: { documentId: string; blockId?: string; title: string };
    trigger?: DocumentLinkTrigger;
    occurrenceId?: string;
  },
): Record<string, unknown> {
  const next = cloneJson(kdoc);
  const targetBlock =
    (options.trigger?.blockId
      ? findBlockById(next, options.trigger.blockId)
      : null) ?? findBlockContainingTrigger(next, "[[");
  if (!targetBlock || !Array.isArray(targetBlock.content)) {
    return next;
  }
  const occurrenceId = options.occurrenceId ?? generateOccurrenceId();
  const docLinkMark: Record<string, unknown> = {
    type: "documentLink",
    attrs: {
      occurrenceId,
      documentId: options.target.documentId,
      ...(options.target.blockId ? { blockId: options.target.blockId } : {}),
    },
  };
  const marksForReplacement = (existingMarks: unknown[]): unknown[] => [
    ...existingMarks.filter((mark) => !isDocumentLinkMark(mark)),
    docLinkMark,
  ];
  const start = options.trigger?.startOffset ?? 0;
  let result = replaceRangeInTextNodes(
    targetBlock.content,
    start,
    2,
    options.target.title,
    {
      marksForReplacement,
      fallbackNeedle: "[[",
    },
  );
  if (!result.replaced && start !== 0) {
    result = replaceRangeInTextNodes(targetBlock.content, 0, 2, options.target.title, {
      marksForReplacement,
      fallbackNeedle: "[[",
    });
  }
  targetBlock.content = result.content;
  return next;
}

/**
 * After documentLinkRequest.apply() has marked the "[[" range with the standard
 * documentLink mark, replace the trigger text with the target title while
 * keeping that exact mark/occurrenceId.
 */
export function replaceTriggerTextKeepingMarks(
  kdoc: Record<string, unknown>,
  options: {
    trigger?: DocumentLinkTrigger;
    title: string;
  },
): Record<string, unknown> {
  const next = cloneJson(kdoc);
  const targetBlock =
    (options.trigger?.blockId
      ? findBlockById(next, options.trigger.blockId)
      : null) ?? findBlockContainingTrigger(next, "[[");
  if (!targetBlock || !Array.isArray(targetBlock.content)) {
    return next;
  }
  const start = options.trigger?.startOffset ?? 0;
  let result = replaceRangeInTextNodes(targetBlock.content, start, 2, options.title, {
    fallbackNeedle: "[[",
  });
  if (!result.replaced && start !== 0) {
    result = replaceRangeInTextNodes(targetBlock.content, 0, 2, options.title, {
      fallbackNeedle: "[[",
    });
  }
  targetBlock.content = result.content;
  return next;
}

export interface DocumentLinkMarkInfo {
  occurrenceId?: string;
  documentId?: string;
  blockId?: string;
  text?: string;
}

/** Collects documentLink marks for host-contract assertions. */
export function collectDocumentLinkMarks(kdoc: unknown): DocumentLinkMarkInfo[] {
  const out: DocumentLinkMarkInfo[] = [];
  const walk = (node: unknown): void => {
    if (!node || typeof node !== "object") return;
    const map = node as Record<string, unknown>;
    if (map.type === "text" && Array.isArray(map.marks)) {
      for (const rawMark of map.marks) {
        const mark = rawMark as Record<string, unknown>;
        if (mark?.type !== "documentLink") continue;
        const attrs = (mark.attrs ?? {}) as Record<string, unknown>;
        out.push({
          occurrenceId: typeof attrs.occurrenceId === "string" ? attrs.occurrenceId : undefined,
          documentId: typeof attrs.documentId === "string" ? attrs.documentId : undefined,
          blockId: typeof attrs.blockId === "string" ? attrs.blockId : undefined,
          text: typeof map.text === "string" ? map.text : undefined,
        });
      }
    }
    const content = Array.isArray(map.content) ? map.content : null;
    if (content) content.forEach(walk);
  };
  walk(kdoc);
  return out;
}

/** Collects ordinary link marks (must never carry kdoc:// URIs in Guta). */
export function collectOrdinaryLinkHrefs(kdoc: unknown): string[] {
  const out: string[] = [];
  const walk = (node: unknown): void => {
    if (!node || typeof node !== "object") return;
    const map = node as Record<string, unknown>;
    if (map.type === "text" && Array.isArray(map.marks)) {
      for (const rawMark of map.marks) {
        const mark = rawMark as Record<string, unknown>;
        if (mark?.type !== "link") continue;
        const attrs = (mark.attrs ?? {}) as Record<string, unknown>;
        if (typeof attrs.href === "string") out.push(attrs.href);
      }
    }
    const content = Array.isArray(map.content) ? map.content : null;
    if (content) content.forEach(walk);
  };
  walk(kdoc);
  return out;
}
