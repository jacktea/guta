export type MarkdownMergeChoice = "left" | "right" | "both";

export interface MarkdownDiffHunk {
  id: string;
  leftStart: number;
  rightStart: number;
  leftLines: string[];
  rightLines: string[];
}

export interface MarkdownDiffResult {
  hunks: MarkdownDiffHunk[];
}

interface DiffOp {
  type: "equal" | "delete" | "insert";
  line: string;
}

export function detectMarkdownLineEnding(text: string): string {
  if (text.includes("\r\n")) return "\r\n";
  if (text.includes("\r")) return "\r";
  return "\n";
}

function splitLines(text: string): { lines: string[]; trailingNewline: boolean } {
  if (text === "") return { lines: [], trailingNewline: false };
  const normalized = text.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const trailingNewline = normalized.endsWith("\n");
  let lines = normalized.split("\n");
  if (trailingNewline) lines = lines.slice(0, -1);
  return { lines, trailingNewline };
}

function diffLines(left: string[], right: string[]): DiffOp[] {
  const n = left.length;
  const m = right.length;
  // LCS table for line-level diff. Markdown documents are small enough that the
  // quadratic table stays compact; avoid it for pathologically large files.
  if (n * m > 4_000_000) {
    const ops: DiffOp[] = [];
    for (const line of left) ops.push({ type: "delete", line });
    for (const line of right) ops.push({ type: "insert", line });
    return ops;
  }
  const table: Uint32Array[] = Array.from({ length: n + 1 }, () =>
    new Uint32Array(m + 1),
  );
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      if (left[i] === right[j]) {
        table[i][j] = table[i + 1][j + 1] + 1;
      } else {
        table[i][j] = Math.max(table[i + 1][j], table[i][j + 1]);
      }
    }
  }
  const ops: DiffOp[] = [];
  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (left[i] === right[j]) {
      ops.push({ type: "equal", line: left[i] });
      i++;
      j++;
    } else if (table[i + 1][j] >= table[i][j + 1]) {
      ops.push({ type: "delete", line: left[i] });
      i++;
    } else {
      ops.push({ type: "insert", line: right[j] });
      j++;
    }
  }
  while (i < n) {
    ops.push({ type: "delete", line: left[i] });
    i++;
  }
  while (j < m) {
    ops.push({ type: "insert", line: right[j] });
    j++;
  }
  return ops;
}

function groupHunks(ops: DiffOp[]): MarkdownDiffHunk[] {
  const hunks: MarkdownDiffHunk[] = [];
  let leftLine = 0;
  let rightLine = 0;
  let current: MarkdownDiffHunk | null = null;
  const flush = () => {
    if (current) {
      hunks.push(current);
      current = null;
    }
  };
  for (const op of ops) {
    if (op.type === "equal") {
      flush();
      leftLine++;
      rightLine++;
      continue;
    }
    if (!current) {
      current = {
        id: `hunk-${hunks.length}`,
        leftStart: leftLine + 1,
        rightStart: rightLine + 1,
        leftLines: [],
        rightLines: [],
      };
    }
    if (op.type === "delete") {
      current.leftLines.push(op.line);
      leftLine++;
    } else {
      current.rightLines.push(op.line);
      rightLine++;
    }
  }
  flush();
  return hunks;
}

/** Computes line-level hunks between local (left) and remote/target (right). */
export function computeMarkdownDiff(
  leftText: string,
  rightText: string,
): MarkdownDiffResult {
  const left = splitLines(leftText);
  const right = splitLines(rightText);
  const ops = diffLines(left.lines, right.lines);
  return { hunks: groupHunks(ops) };
}

export interface MarkdownMergeOptions {
  defaultChoice?: MarkdownMergeChoice;
}

/**
 * Applies per-hunk decisions to produce merged Markdown text. Line endings and
 * trailing newline follow the left/local side when present.
 */
export function mergeMarkdownText(
  leftText: string,
  rightText: string,
  decisions: Record<string, string> = {},
  options: MarkdownMergeOptions = {},
): string {
  const left = splitLines(leftText);
  const right = splitLines(rightText);
  const ops = diffLines(left.lines, right.lines);
  const defaultChoice: MarkdownMergeChoice = options.defaultChoice ?? "left";
  const out: string[] = [];
  let hunkIndex = 0;
  let idx = 0;
  while (idx < ops.length) {
    const op = ops[idx];
    if (op.type === "equal") {
      out.push(op.line);
      idx++;
      continue;
    }
    const leftLines: string[] = [];
    const rightLines: string[] = [];
    while (idx < ops.length && ops[idx].type !== "equal") {
      if (ops[idx].type === "delete") leftLines.push(ops[idx].line);
      else rightLines.push(ops[idx].line);
      idx++;
    }
    const hunkId = `hunk-${hunkIndex}`;
    hunkIndex++;
    const raw = decisions[hunkId];
    const choice: MarkdownMergeChoice =
      raw === "left" || raw === "right" || raw === "both"
        ? raw
        : defaultChoice;
    if (choice === "left") {
      out.push(...leftLines);
    } else if (choice === "right") {
      out.push(...rightLines);
    } else {
      out.push(...leftLines, ...rightLines);
    }
  }
  const ending = detectMarkdownLineEnding(leftText || rightText);
  const trailing = leftText !== "" ? left.trailingNewline : right.trailingNewline;
  const body = out.join(ending);
  return trailing && out.length > 0 ? body + ending : body;
}
