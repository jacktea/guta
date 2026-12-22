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

interface TextLineParts {
  lines: string[];
  endings: string[];
}

function splitTextWithEndings(text: string): TextLineParts {
  const lines: string[] = [];
  const endings: string[] = [];
  if (text === "") return { lines, endings };
  let i = 0;
  while (i < text.length) {
    let j = i;
    while (j < text.length && text[j] !== "\n" && text[j] !== "\r") j++;
    lines.push(text.slice(i, j));
    if (j >= text.length) {
      endings.push("");
      i = j;
      break;
    }
    if (text[j] === "\r" && text[j + 1] === "\n") {
      endings.push("\r\n");
      i = j + 2;
    } else {
      endings.push(text[j]);
      i = j + 1;
    }
  }
  return { lines, endings };
}

function dominantEnding(text: string): string {
  if (text.includes("\r\n")) return "\r\n";
  if (text.includes("\r")) return "\r";
  return "\n";
}

/**
 * Restores original per-line endings (including mixed CRLF/LF) for unchanged
 * lines after a CodeMirror edit. CodeMirror normalizes logical lines to one
 * configured separator; this adapter keeps unchanged lines byte-faithful.
 */
export function preserveMarkdownLineEndings(
  originalText: string,
  editedText: string,
): string {
  if (originalText === editedText) return originalText;
  const original = splitTextWithEndings(originalText);
  const edited = splitTextWithEndings(editedText);
  if (
    original.lines.length === edited.lines.length &&
    original.lines.every((line, idx) => line === edited.lines[idx])
  ) {
    return originalText;
  }
  const n = original.lines.length;
  const m = edited.lines.length;
  const fallback = dominantEnding(originalText);
  // LCS mapping so unchanged lines keep their original endings even when edits
  // shift line indices.
  const table: Uint32Array[] = Array.from({ length: n + 1 }, () =>
    new Uint32Array(m + 1),
  );
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      table[i][j] =
        original.lines[i] === edited.lines[j]
          ? table[i + 1][j + 1] + 1
          : Math.max(table[i + 1][j], table[i][j + 1]);
    }
  }
  const matchedEnding: Array<string | null> = new Array(m).fill(null);
  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (original.lines[i] === edited.lines[j]) {
      matchedEnding[j] = original.endings[i] ?? "";
      i++;
      j++;
    } else if (table[i + 1][j] >= table[i][j + 1]) {
      i++;
    } else {
      j++;
    }
  }
  let out = "";
  for (let idx = 0; idx < m; idx++) {
    out += edited.lines[idx];
    const editedEnding = edited.endings[idx] ?? "";
    if (idx === m - 1) {
      if (editedEnding === "") continue;
      const preserved = matchedEnding[idx];
      out += preserved && preserved !== "" ? preserved : fallback;
    } else {
      const preserved = matchedEnding[idx];
      out += preserved && preserved !== "" ? preserved : fallback;
    }
  }
  return out;
}
