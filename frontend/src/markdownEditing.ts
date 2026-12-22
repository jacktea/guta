export interface MarkdownDoubleBracketTrigger {
  /** Offset of the opening "[[" in the text before the caret. */
  start: number;
  /** Query typed after "[[" up to the caret. */
  query: string;
}

/**
 * Detects a trailing "[[" link trigger (optionally followed by query text)
 * immediately before the caret.
 */
export function findMarkdownDoubleBracketTrigger(
  textBeforeCaret: string,
): MarkdownDoubleBracketTrigger | null {
  const start = textBeforeCaret.lastIndexOf("[[");
  if (start < 0) return null;
  const query = textBeforeCaret.slice(start + 2);
  if (/[\n\r\]]/.test(query)) return null;
  return { start, query };
}

export interface MarkdownDocumentLinkTarget {
  docId: string;
  title?: string;
  anchor?: string;
}

function escapeLinkLabel(label: string): string {
  return label.replace(/\\/g, "\\\\").replace(/\[/g, "\\[").replace(/\]/g, "\\]");
}

/** Builds the standard Markdown link with a kdoc://doc/<node_id> target. */
export function formatMarkdownDocumentLink(
  target: MarkdownDocumentLinkTarget,
): string {
  const docId = target.docId.trim();
  if (!docId) return "";
  const title = (target.title ?? "").trim() || docId;
  const anchor = target.anchor?.trim();
  const fragment = anchor ? `#${anchor}` : "";
  return `[${escapeLinkLabel(title)}](kdoc://doc/${docId}${fragment})`;
}

/** Replaces the typed "[[" trigger range with a standard kdoc://doc link. */
export function insertMarkdownDocumentLink(
  text: string,
  triggerStart: number,
  caretOffset: number,
  target: MarkdownDocumentLinkTarget,
): { text: string; cursor: number } {
  const replacement = formatMarkdownDocumentLink(target);
  if (!replacement) return { text, cursor: caretOffset };
  const start = Math.max(0, Math.min(triggerStart, text.length));
  const end = Math.max(start, Math.min(caretOffset, text.length));
  const next = text.slice(0, start) + replacement + text.slice(end);
  return { text: next, cursor: start + replacement.length };
}

export function markdownImageMarkdown(alt: string, assetId: string): string {
  const cleanAlt = alt.replace(/[\r\n\]]/g, " ").trim() || "image";
  return `![${cleanAlt}](kdoc://asset/${assetId.toLowerCase()})`;
}

/** Maps a browser KeyboardEvent to the canonical Gota host shortcut ID. */
export function detectMarkdownHostShortcut(ev: {
  key?: string;
  ctrlKey?: boolean;
  metaKey?: boolean;
  shiftKey?: boolean;
  altKey?: boolean;
}): string | null {
  if (!ev.ctrlKey && !ev.metaKey) return null;
  if (ev.altKey) return null;
  const key = (ev.key ?? "").toLowerCase();
  if (ev.shiftKey) {
    if (key === "f") return "Mod-Shift-f";
    return null;
  }
  if (key === "p" || key === "s" || key === "w" || key === "t") {
    return `Mod-${key}`;
  }
  return null;
}

export function isImageFileLike(file: {
  name?: string;
  type?: string;
}): boolean {
  const type = (file.type ?? "").toLowerCase();
  if (type.startsWith("image/")) return true;
  const name = (file.name ?? "").toLowerCase();
  return /\.(png|jpe?g|gif|webp|svg|bmp|avif)$/.test(name);
}
