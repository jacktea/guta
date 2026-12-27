export interface MarkdownSection {
  anchor: string;
  index: number;
  level: number;
  heading: string;
  startLine: number;
  endLine: number;
}

const SHA256_RE = /^[a-f0-9]{64}$/i;
const DOC_ID_RE = /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/;

function normalizeNewlines(text: string): string {
  return text.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
}

function parseATXHeading(line: string): { level: number; text: string } | null {
  const trimmedLeft = line.replace(/^ +/, "");
  const indent = line.length - trimmedLeft.length;
  if (indent > 3 || !trimmedLeft.startsWith("#")) return null;
  let i = 0;
  while (i < trimmedLeft.length && trimmedLeft[i] === "#") i++;
  if (i === 0 || i > 6) return null;
  if (i < trimmedLeft.length && trimmedLeft[i] !== " " && trimmedLeft[i] !== "\t") {
    return null;
  }
  let rest = trimmedLeft.slice(i).trim();
  if (rest.endsWith("#")) {
    const trimmedRight = rest.replace(/#+$/, "");
    if (trimmedRight === "" || /[ \t]$/.test(trimmedRight)) {
      rest = trimmedRight.trim();
    }
  }
  return { level: i, text: rest };
}

function isFenceLine(line: string): { marker: string; length: number } | null {
  const trimmed = line.replace(/^ +/, "");
  const indent = line.length - trimmed.length;
  if (indent > 3) return null;
  if (!trimmed.startsWith("```") && !trimmed.startsWith("~~~")) return null;
  const marker = trimmed[0];
  let n = 0;
  while (n < trimmed.length && trimmed[n] === marker) n++;
  if (n < 3) return null;
  return { marker, length: n };
}

function trimBlankEdgeLines(lines: string[]): string[] {
  let start = 0;
  while (start < lines.length && lines[start].trim() === "") start++;
  let end = lines.length;
  while (end > start && lines[end - 1].trim() === "") end--;
  return lines.slice(start, end);
}

/**
 * Mirrors the Go-side lightweight Markdown sharding parser so preview anchors
 * and the FTS `sec_<n>` anchors agree.
 */
export function parseMarkdownSections(content: string): MarkdownSection[] {
  const normalized = normalizeNewlines(content);
  if (normalized === "") return [];
  let lines = normalized.split("\n");
  if (lines.length > 0 && lines[lines.length - 1] === "") {
    lines = lines.slice(0, -1);
  }
  const sections: MarkdownSection[] = [];
  let currentLines: string[] = [];
  let currentStart = 0;
  let currentLevel = 0;
  let currentHeading = "";
  let currentSet = false;
  let fenceMarker = "";
  let fenceLength = 0;

  const flush = (endLine: number) => {
    if (!currentSet) return;
    const trimmed = trimBlankEdgeLines(currentLines);
    if (trimmed.length === 0) {
      currentLines = [];
      currentSet = false;
      currentLevel = 0;
      currentHeading = "";
      return;
    }
    const index = sections.length + 1;
    sections.push({
      anchor: `sec_${index}`,
      index,
      level: currentLevel,
      heading: currentHeading,
      startLine: currentStart,
      endLine,
    });
    currentLines = [];
    currentSet = false;
    currentLevel = 0;
    currentHeading = "";
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const lineNo = i + 1;
    const fence = isFenceLine(line);
    if (fence) {
      if (fenceMarker === "") {
        fenceMarker = fence.marker;
        fenceLength = fence.length;
      } else if (fence.marker === fenceMarker && fence.length >= fenceLength) {
        fenceMarker = "";
        fenceLength = 0;
      }
      if (!currentSet) {
        currentSet = true;
        currentStart = lineNo;
      }
      currentLines.push(line);
      continue;
    }
    if (fenceMarker === "") {
      const heading = parseATXHeading(line);
      if (heading) {
        flush(lineNo - 1);
        currentSet = true;
        currentStart = lineNo;
        currentLevel = heading.level;
        currentHeading = heading.text;
        currentLines = [line];
        continue;
      }
    }
    if (!currentSet) {
      if (line.trim() === "") continue;
      currentSet = true;
      currentStart = lineNo;
    }
    currentLines.push(line);
  }
  flush(lines.length);
  return sections;
}

/**
 * Resolves an image URL from Markdown source to the safe mygo asset stream URL.
 * Only canonical 64-hex `kdoc://asset/<sha256>` and `mygo://asset/<sha256>` are
 * accepted; every other protocol (javascript:, data:, http(s):, file:, ...) is
 * blocked by returning null.
 */
export function resolveMarkdownImageSrc(raw: string): string | null {
  if (typeof raw !== "string") return null;
  const value = raw.trim().replace(/^<|>$/g, "");
  const match = /^(?:kdoc|mygo):\/\/asset\/([a-f0-9]{64})$/i.exec(value);
  if (!match) return null;
  const sha = match[1].toLowerCase();
  if (!SHA256_RE.test(sha)) return null;
  return `mygo://asset/${sha}`;
}

export interface MarkdownDocLink {
  docId: string;
  anchor?: string;
}

/** Parses `kdoc://doc/<node_id>[#<anchor>]` links written by the [[ picker. */
export function parseMarkdownDocLink(raw: string): MarkdownDocLink | null {
  if (typeof raw !== "string") return null;
  const match = /^kdoc:\/\/doc\/([A-Za-z0-9][A-Za-z0-9_-]{0,127})(?:#([A-Za-z0-9_.:-]+))?$/i.exec(
    raw.trim(),
  );
  if (!match || !DOC_ID_RE.test(match[1])) return null;
  return {
    docId: match[1],
    ...(match[2] ? { anchor: match[2] } : {}),
  };
}

/** Only explicit http(s)/mailto links are allowed as external anchors. */
export function isSafeMarkdownExternalLink(raw: string): boolean {
  if (typeof raw !== "string") return false;
  const value = raw.trim();
  if (!value || /[\s\u0000-\u001f]/.test(value)) return false;
  return /^(https?:\/\/|mailto:)/i.test(value);
}

export interface MarkdownPreviewOptions {
  onOpenDocument?: (docId: string, anchor?: string) => void;
}

interface BlockRenderContext {
  doc: Document;
  root: HTMLElement;
  sections: MarkdownSection[];
  assigned: Set<string>;
  options: MarkdownPreviewOptions;
}

function assignSectionAnchor(el: HTMLElement, startLine: number, ctx: BlockRenderContext): void {
  for (const sec of ctx.sections) {
    if (ctx.assigned.has(sec.anchor)) continue;
    if (startLine >= sec.startLine && startLine <= sec.endLine) {
      el.setAttribute("data-anchor", sec.anchor);
      ctx.assigned.add(sec.anchor);
      return;
    }
  }
}

function appendText(parent: Node, text: string, doc: Document): void {
  if (!text) return;
  parent.appendChild(doc.createTextNode(text));
}

function findClosing(text: string, token: string, from: number): number {
  return text.indexOf(token, from);
}

function parseDestination(raw: string): string {
  let value = raw.trim();
  if (value.startsWith("<")) {
    const end = value.indexOf(">");
    if (end > 0) value = value.slice(1, end);
  } else {
    const space = value.search(/\s/);
    if (space >= 0) value = value.slice(0, space);
  }
  return value.trim();
}

function appendInline(parent: Node, text: string, ctx: BlockRenderContext): void {
  const doc = ctx.doc;
  let i = 0;
  let buffer = "";
  const flush = () => {
    if (buffer) {
      appendText(parent, buffer, doc);
      buffer = "";
    }
  };

  while (i < text.length) {
    const ch = text[i];
    // Image: ![alt](url)
    if (ch === "!" && text[i + 1] === "[") {
      const closeBracket = text.indexOf("]", i + 2);
      if (closeBracket > 0 && text[closeBracket + 1] === "(") {
        const closeParen = text.indexOf(")", closeBracket + 2);
        if (closeParen > 0) {
          flush();
          const alt = text.slice(i + 2, closeBracket);
          const dest = parseDestination(text.slice(closeBracket + 2, closeParen));
          const safeSrc = resolveMarkdownImageSrc(dest);
          if (safeSrc) {
            const img = doc.createElement("img");
            img.setAttribute("src", safeSrc);
            img.setAttribute("alt", alt);
            img.className = "guta-md-image";
            parent.appendChild(img);
          } else {
            const blocked = doc.createElement("span");
            blocked.className = "guta-md-blocked-image";
            blocked.setAttribute("data-blocked-src", dest);
            blocked.textContent = `[blocked image: ${alt || dest}]`;
            parent.appendChild(blocked);
          }
          i = closeParen + 1;
          continue;
        }
      }
    }
    // Link: [text](url)
    if (ch === "[") {
      const closeBracket = text.indexOf("]", i + 1);
      if (closeBracket > 0 && text[closeBracket + 1] === "(") {
        const closeParen = text.indexOf(")", closeBracket + 2);
        if (closeParen > 0) {
          flush();
          const label = text.slice(i + 1, closeBracket);
          const dest = parseDestination(text.slice(closeBracket + 2, closeParen));
          const docLink = parseMarkdownDocLink(dest);
          if (docLink) {
            const a = doc.createElement("a");
            a.setAttribute("href", "#");
            a.setAttribute("data-kdoc-doc-id", docLink.docId);
            if (docLink.anchor) a.setAttribute("data-kdoc-anchor", docLink.anchor);
            a.className = "guta-md-doc-link";
            appendInline(a, label || docLink.docId, ctx);
            a.addEventListener("click", (ev) => {
              ev.preventDefault();
              ctx.options.onOpenDocument?.(docLink.docId, docLink.anchor);
            });
            parent.appendChild(a);
          } else if (isSafeMarkdownExternalLink(dest)) {
            const a = doc.createElement("a");
            a.setAttribute("href", dest);
            a.setAttribute("target", "_blank");
            a.setAttribute("rel", "noopener noreferrer");
            appendInline(a, label || dest, ctx);
            parent.appendChild(a);
          } else {
            const blocked = doc.createElement("span");
            blocked.className = "guta-md-blocked-link";
            blocked.setAttribute("data-blocked-href", dest);
            appendInline(blocked, label || dest, ctx);
            parent.appendChild(blocked);
          }
          i = closeParen + 1;
          continue;
        }
      }
    }
    // Inline code
    if (ch === "`") {
      const end = findClosing(text, "`", i + 1);
      if (end > i + 1) {
        flush();
        const code = doc.createElement("code");
        code.textContent = text.slice(i + 1, end);
        parent.appendChild(code);
        i = end + 1;
        continue;
      }
    }
    // Bold / strikethrough / emphasis
    const strongToken = text.startsWith("**", i)
      ? "**"
      : text.startsWith("__", i)
        ? "__"
        : null;
    if (strongToken) {
      const end = findClosing(text, strongToken, i + 2);
      if (end > i + 2) {
        flush();
        const strong = doc.createElement("strong");
        appendInline(strong, text.slice(i + 2, end), ctx);
        parent.appendChild(strong);
        i = end + 2;
        continue;
      }
    }
    if (text.startsWith("~~", i)) {
      const end = findClosing(text, "~~", i + 2);
      if (end > i + 2) {
        flush();
        const del = doc.createElement("del");
        appendInline(del, text.slice(i + 2, end), ctx);
        parent.appendChild(del);
        i = end + 2;
        continue;
      }
    }
    if (ch === "*" || ch === "_") {
      const end = findClosing(text, ch, i + 1);
      if (end > i + 1) {
        flush();
        const em = doc.createElement("em");
        appendInline(em, text.slice(i + 1, end), ctx);
        parent.appendChild(em);
        i = end + 1;
        continue;
      }
    }
    buffer += ch;
    i += 1;
  }
  flush();
}

function isBlockStart(lines: string[], idx: number): boolean {
  const line = lines[idx];
  if (line.trim() === "") return true;
  if (isFenceLine(line)) return true;
  if (parseATXHeading(line)) return true;
  if (/^ {0,3}((\*\s*){3,}|(-\s*){3,}|(_\s*){3,})$/.test(line)) return true;
  if (/^ {0,3}>\s?/.test(line)) return true;
  if (/^ {0,3}[-*+][ \t]+/.test(line)) return true;
  if (/^ {0,3}\d+[.)][ \t]+/.test(line)) return true;
  return false;
}

export function renderMarkdownPreview(
  doc: Document,
  content: string,
  options: MarkdownPreviewOptions = {},
): HTMLElement {
  const root = doc.createElement("div");
  root.className = "guta-markdown-preview-content";
  const sections = parseMarkdownSections(content);
  const ctx: BlockRenderContext = {
    doc,
    root,
    sections,
    assigned: new Set<string>(),
    options,
  };
  const normalized = normalizeNewlines(content);
  if (normalized === "") {
    const empty = doc.createElement("p");
    empty.className = "guta-md-empty";
    empty.textContent = "";
    root.appendChild(empty);
    return root;
  }
  const lines = normalized.split("\n");

  let i = 0;
  // Frontmatter is rendered verbatim (never reinterpreted as Markdown/HTML).
  if (lines[0]?.trim() === "---") {
    let end = -1;
    for (let j = 1; j < lines.length; j++) {
      if (lines[j].trim() === "---") {
        end = j;
        break;
      }
    }
    if (end > 0) {
      const pre = doc.createElement("pre");
      pre.className = "guta-md-frontmatter";
      pre.textContent = lines.slice(0, end + 1).join("\n");
      assignSectionAnchor(pre, 1, ctx);
      root.appendChild(pre);
      i = end + 1;
    }
  }

  while (i < lines.length) {
    const line = lines[i];
    const lineNo = i + 1;
    if (line.trim() === "") {
      i++;
      continue;
    }
    const fence = isFenceLine(line);
    if (fence) {
      const start = i;
      i++;
      const codeLines: string[] = [];
      while (i < lines.length) {
        const close = isFenceLine(lines[i]);
        if (close && close.marker === fence.marker && close.length >= fence.length) {
          i++;
          break;
        }
        codeLines.push(lines[i]);
        i++;
      }
      const pre = doc.createElement("pre");
      pre.className = "guta-md-code-block";
      const code = doc.createElement("code");
      code.textContent = codeLines.join("\n");
      pre.appendChild(code);
      assignSectionAnchor(pre, start + 1, ctx);
      root.appendChild(pre);
      continue;
    }
    const heading = parseATXHeading(line);
    if (heading) {
      const el = doc.createElement(`h${heading.level}`) as HTMLElement;
      appendInline(el, heading.text, ctx);
      assignSectionAnchor(el, lineNo, ctx);
      root.appendChild(el);
      i++;
      continue;
    }
    if (/^ {0,3}((\*\s*){3,}|(-\s*){3,}|(_\s*){3,})$/.test(line)) {
      const hr = doc.createElement("hr");
      assignSectionAnchor(hr, lineNo, ctx);
      root.appendChild(hr);
      i++;
      continue;
    }
    if (/^ {0,3}>\s?/.test(line)) {
      const quote = doc.createElement("blockquote");
      const parts: string[] = [];
      while (i < lines.length && /^ {0,3}>\s?/.test(lines[i])) {
        parts.push(lines[i].replace(/^ {0,3}>\s?/, ""));
        i++;
      }
      const p = doc.createElement("p");
      appendInline(p, parts.join("\n"), ctx);
      quote.appendChild(p);
      assignSectionAnchor(quote, lineNo, ctx);
      root.appendChild(quote);
      continue;
    }
    const ulMatch = /^ {0,3}[-*+][ \t]+(.*)$/.exec(line);
    const olMatch = /^ {0,3}\d+[.)][ \t]+(.*)$/.exec(line);
    if (ulMatch || olMatch) {
      const ordered = Boolean(olMatch);
      const list = doc.createElement(ordered ? "ol" : "ul");
      while (i < lines.length) {
        const m = ordered
          ? /^ {0,3}\d+[.)][ \t]+(.*)$/.exec(lines[i])
          : /^ {0,3}[-*+][ \t]+(.*)$/.exec(lines[i]);
        if (!m) break;
        const li = doc.createElement("li");
        appendInline(li, m[1], ctx);
        list.appendChild(li);
        i++;
      }
      assignSectionAnchor(list, lineNo, ctx);
      root.appendChild(list);
      continue;
    }
    // Paragraph: gather until blank line or another block opener.
    const parts: string[] = [line];
    i++;
    while (i < lines.length && !isBlockStart(lines, i)) {
      parts.push(lines[i]);
      i++;
    }
    const p = doc.createElement("p");
    appendInline(p, parts.join(" "), ctx);
    assignSectionAnchor(p, lineNo, ctx);
    root.appendChild(p);
  }
  return root;
}
