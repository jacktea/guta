/**
 * Pure helpers for PDF Sidecar (PdfData JSON) annotations:
 *  - deterministic merge by annotation/comment ID + updatedAt for sync conflicts
 *  - synchronous PdfData snapshot from a <pdf-viewer> instance for dirty probes
 *  - #page_N anchor parsing
 */

export type ConflictSideChoice = "local" | "remote";

export interface PDFAnnotationMergeConflictItem {
  key: string;
  kind: "annotation" | "comment";
  id: string;
  target_annotation_id?: string;
  page_index?: number;
  local: Record<string, unknown>;
  remote: Record<string, unknown>;
  local_updated_at: number;
  remote_updated_at: number;
  default_choice: ConflictSideChoice;
}

export interface PDFAnnotationsMergeResult {
  merged: Record<string, unknown>;
  conflicts: PDFAnnotationMergeConflictItem[];
}

export interface PDFMigrationConflictViewItem {
  kind?: string;
  id?: string;
  target_annotation_id?: string;
  page_index?: number;
  local?: Record<string, unknown>;
  remote?: Record<string, unknown>;
  default_choice?: ConflictSideChoice;
}

export type PDFAnnotationChoices = Record<string, ConflictSideChoice>;

type JsonMap = Record<string, unknown>;

function isMap(value: unknown): value is JsonMap {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

export function clonePDFValue<T>(value: T): T {
  if (value === undefined) return value;
  try {
    return JSON.parse(JSON.stringify(value)) as T;
  } catch {
    return value;
  }
}

function canonicalize(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(canonicalize);
  if (isMap(value)) {
    const out: JsonMap = {};
    for (const key of Object.keys(value).sort()) {
      const v = value[key];
      if (v !== undefined) out[key] = canonicalize(v);
    }
    return out;
  }
  return value;
}

export function canonicalPDFJSON(value: unknown): string {
  try {
    return JSON.stringify(canonicalize(value));
  } catch {
    return String(value);
  }
}

export function pdfValueEqual(a: unknown, b: unknown): boolean {
  return canonicalPDFJSON(a) === canonicalPDFJSON(b);
}

export function pdfIdKey(value: unknown): string {
  if (value === null || value === undefined) return "";
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

function numberValue(value: unknown): number {
  if (typeof value === "number" && Number.isFinite(value)) return value;
  if (typeof value === "string" && value.trim() !== "") {
    const n = Number(value);
    if (Number.isFinite(n)) return n;
  }
  return 0;
}

export function pdfAnnotationUpdatedAt(annotation: Record<string, unknown>): number {
  const metadata = isMap(annotation.metadata) ? annotation.metadata : null;
  const updated = numberValue(metadata?.updatedAt);
  if (updated !== 0) return updated;
  const created = numberValue(metadata?.createdAt);
  if (created !== 0) return created;
  const topUpdated = numberValue(annotation.updatedAt);
  if (topUpdated !== 0) return topUpdated;
  return numberValue(annotation.createdAt);
}

export function pdfCommentUpdatedAt(comment: Record<string, unknown>): number {
  const updated = numberValue(comment.updatedAt);
  if (updated !== 0) return updated;
  return numberValue(comment.createdAt);
}

function mapList(value: unknown): Record<string, unknown>[] {
  if (!Array.isArray(value)) return [];
  return value.filter(isMap);
}

export function normalizePDFData(input: unknown): Record<string, unknown> {
  const out: JsonMap = isMap(input) ? { ...clonePDFValue(input) } : {};
  if (!out.version) out.version = "1.0";
  if (!Array.isArray(out.annotations)) out.annotations = [];
  return out;
}

function withoutCommentThread(annotation: Record<string, unknown>): Record<string, unknown> {
  const out: JsonMap = {};
  for (const [key, value] of Object.entries(annotation)) {
    if (key === "commentThread") continue;
    out[key] = value;
  }
  return out;
}

function choiceFor(
  choices: PDFAnnotationChoices | undefined,
  kind: "annotation" | "comment",
  id: string,
): ConflictSideChoice | undefined {
  if (!choices) return undefined;
  const scoped = choices[`${kind}:${id}`];
  if (scoped === "local" || scoped === "remote") return scoped;
  const bare = choices[id];
  if (bare === "local" || bare === "remote") return bare;
  return undefined;
}

function mergeCommentLists(
  localComments: Record<string, unknown>[],
  remoteComments: Record<string, unknown>[],
  annotationID: string,
  choices: PDFAnnotationChoices | undefined,
  conflicts: PDFAnnotationMergeConflictItem[],
): { comments: Record<string, unknown>[]; hadComments: boolean } {
  const hadComments = localComments.length > 0 || remoteComments.length > 0;
  const localByID = new Map<string, Record<string, unknown>>();
  const remoteByID = new Map<string, Record<string, unknown>>();
  const localOrder: string[] = [];
  const remoteOrder: string[] = [];
  localComments.forEach((comment, index) => {
    const key = pdfIdKey(comment.id) || `__comment_${index}`;
    localByID.set(key, comment);
    localOrder.push(key);
  });
  remoteComments.forEach((comment, index) => {
    const key = pdfIdKey(comment.id) || `__comment_${index}`;
    remoteByID.set(key, comment);
    remoteOrder.push(key);
  });
  const out: Record<string, unknown>[] = [];
  const seen = new Set<string>();
  for (const key of localOrder) {
    const local = localByID.get(key)!;
    seen.add(key);
    const remote = remoteByID.get(key);
    if (!remote) {
      out.push(clonePDFValue(local));
      continue;
    }
    const id = pdfIdKey(local.id) || pdfIdKey(remote.id) || key;
    if (pdfValueEqual(local, remote)) {
      out.push(clonePDFValue(local));
      continue;
    }
    const localAt = pdfCommentUpdatedAt(local);
    const remoteAt = pdfCommentUpdatedAt(remote);
    const choice = choiceFor(choices, "comment", id);
    if (choice === "remote") {
      out.push(clonePDFValue(remote));
    } else if (choice === "local") {
      out.push(clonePDFValue(local));
    } else if (remoteAt > localAt) {
      out.push(clonePDFValue(remote));
    } else if (localAt > remoteAt) {
      out.push(clonePDFValue(local));
    } else {
      out.push(clonePDFValue(local));
      conflicts.push({
        key: `comment:${id}`,
        kind: "comment",
        id,
        target_annotation_id: annotationID,
        local: clonePDFValue(local),
        remote: clonePDFValue(remote),
        local_updated_at: localAt,
        remote_updated_at: remoteAt,
        default_choice: "local",
      });
    }
  }
  for (const key of remoteOrder) {
    if (seen.has(key)) continue;
    out.push(clonePDFValue(remoteByID.get(key)!));
  }
  return { comments: out, hadComments };
}

export function mergePdfAnnotationsData(
  localInput: unknown,
  remoteInput: unknown,
  choices?: PDFAnnotationChoices,
): PDFAnnotationsMergeResult {
  const local = normalizePDFData(localInput);
  const remote = normalizePDFData(remoteInput);
  const conflicts: PDFAnnotationMergeConflictItem[] = [];
  const localAnns = mapList(local.annotations);
  const remoteAnns = mapList(remote.annotations);
  const localByID = new Map<string, Record<string, unknown>>();
  const remoteByID = new Map<string, Record<string, unknown>>();
  const localOrder: string[] = [];
  const remoteOrder: string[] = [];
  localAnns.forEach((ann, index) => {
    const key = pdfIdKey(ann.id) || `__ann_${index}`;
    localByID.set(key, ann);
    localOrder.push(key);
  });
  remoteAnns.forEach((ann, index) => {
    const key = pdfIdKey(ann.id) || `__ann_${index}`;
    remoteByID.set(key, ann);
    remoteOrder.push(key);
  });

  const mergedAnns: Record<string, unknown>[] = [];
  const seen = new Set<string>();
  for (const key of localOrder) {
    const localAnn = localByID.get(key)!;
    seen.add(key);
    const remoteAnn = remoteByID.get(key);
    if (!remoteAnn) {
      mergedAnns.push(clonePDFValue(localAnn));
      continue;
    }
    const localClone = clonePDFValue(localAnn);
    const remoteClone = clonePDFValue(remoteAnn);
    const id = pdfIdKey(localAnn.id) || pdfIdKey(remoteAnn.id) || key;
    const localCore = withoutCommentThread(localClone);
    const remoteCore = withoutCommentThread(remoteClone);
    const localAt = pdfAnnotationUpdatedAt(localAnn);
    const remoteAt = pdfAnnotationUpdatedAt(remoteAnn);
    const choice = choiceFor(choices, "annotation", id);
    let base: Record<string, unknown>;
    if (pdfValueEqual(localCore, remoteCore)) {
      base = localClone;
    } else if (choice === "remote") {
      base = remoteClone;
    } else if (choice === "local") {
      base = localClone;
    } else if (remoteAt > localAt) {
      base = remoteClone;
    } else if (localAt > remoteAt) {
      base = localClone;
    } else {
      base = localClone;
      conflicts.push({
        key: `annotation:${id}`,
        kind: "annotation",
        id,
        page_index: numberValue(localAnn.pageIndex),
        local: clonePDFValue(localAnn),
        remote: clonePDFValue(remoteAnn),
        local_updated_at: localAt,
        remote_updated_at: remoteAt,
        default_choice: "local",
      });
    }
    const localThread = isMap(localAnn.commentThread) ? localAnn.commentThread : null;
    const remoteThread = isMap(remoteAnn.commentThread) ? remoteAnn.commentThread : null;
    const localComments = mapList(localThread?.comments);
    const remoteComments = mapList(remoteThread?.comments);
    const mergedComments = mergeCommentLists(
      localComments,
      remoteComments,
      id,
      choices,
      conflicts,
    );
    if (mergedComments.hadComments || mergedComments.comments.length > 0) {
      const thread = clonePDFValue(localThread ?? remoteThread ?? {});
      thread.id = String(localThread?.id ?? remoteThread?.id ?? id);
      thread.targetAnnotationId = String(
        localThread?.targetAnnotationId ?? remoteThread?.targetAnnotationId ?? id,
      );
      thread.comments = mergedComments.comments;
      base.commentThread = thread;
    } else {
      delete base.commentThread;
    }
    mergedAnns.push(base);
  }
  for (const key of remoteOrder) {
    if (seen.has(key)) continue;
    mergedAnns.push(clonePDFValue(remoteByID.get(key)!));
  }

  const merged: JsonMap = {
    version: String(local.version || remote.version || "1.0"),
    annotations: mergedAnns,
  };
  const meta = isMap(local.meta) ? local.meta : isMap(remote.meta) ? remote.meta : null;
  if (meta) merged.meta = clonePDFValue(meta);
  if (local.watermark !== undefined && local.watermark !== null) {
    merged.watermark = clonePDFValue(local.watermark);
  } else if (remote.watermark !== undefined && remote.watermark !== null) {
    merged.watermark = clonePDFValue(remote.watermark);
  }
  if (Array.isArray(local.templates)) {
    merged.templates = clonePDFValue(local.templates);
  } else if (Array.isArray(remote.templates)) {
    merged.templates = clonePDFValue(remote.templates);
  } else {
    merged.templates = [];
  }
  return { merged, conflicts };
}

/**
 * Applies per-item conflict decisions on top of a server-side auto-merged
 * PdfData snapshot (whose conflicts defaulted to local).
 */
export function applyAnnotationConflictChoices(
  baseMergedInput: unknown,
  conflicts: PDFMigrationConflictViewItem[],
  choices: PDFAnnotationChoices,
): Record<string, unknown> {
  const merged = normalizePDFData(baseMergedInput);
  const annotations = mapList(merged.annotations).map((ann) => clonePDFValue(ann));
  const findAnnotation = (id: string) =>
    annotations.find((ann) => pdfIdKey(ann.id) === id);
  for (const item of conflicts) {
    const kind = item.kind === "comment" ? "comment" : "annotation";
    const id = pdfIdKey(item.id);
    if (!id) continue;
    const choice = choiceFor(choices, kind, id) ?? item.default_choice ?? "local";
    const chosen = choice === "remote" ? item.remote : item.local;
    if (!chosen) continue;
    if (kind === "annotation") {
      const idx = annotations.findIndex((ann) => pdfIdKey(ann.id) === id);
      if (idx >= 0) annotations[idx] = clonePDFValue(chosen);
      else annotations.push(clonePDFValue(chosen));
    } else {
      const targetID = pdfIdKey(item.target_annotation_id) || id;
      const target = findAnnotation(targetID);
      if (!target) continue;
      const thread = isMap(target.commentThread)
        ? target.commentThread
        : { id: targetID, targetAnnotationId: targetID, comments: [] };
      const comments = mapList(thread.comments).map((c) => clonePDFValue(c));
      const idx = comments.findIndex((c) => pdfIdKey(c.id) === id);
      if (idx >= 0) comments[idx] = clonePDFValue(chosen);
      else comments.push(clonePDFValue(chosen));
      target.commentThread = {
        ...thread,
        id: String(thread.id ?? targetID),
        targetAnnotationId: String(thread.targetAnnotationId ?? targetID),
        comments,
      };
    }
  }
  merged.annotations = annotations;
  return merged;
}

export interface PdfViewerSnapshotSource {
  getAnnotations?: () => unknown;
  getCommentThreads?: () => unknown;
}

/**
 * Builds the PdfData JSON synchronously from the viewer's stores. This is the
 * immediate dirty-probe snapshot used before the debounced viewer.exportData()
 * promise resolves.
 */
export function buildPdfDataFromViewer(
  viewer: PdfViewerSnapshotSource | null | undefined,
  source?: string,
): Record<string, unknown> {
  const rawAnnotations =
    typeof viewer?.getAnnotations === "function" ? viewer.getAnnotations() : [];
  const rawThreads =
    typeof viewer?.getCommentThreads === "function" ? viewer.getCommentThreads() : [];
  const annotations = Array.isArray(rawAnnotations) ? rawAnnotations : [];
  const threads = Array.isArray(rawThreads) ? rawThreads : [];
  const threadByTarget = new Map<string, Record<string, unknown>>();
  for (const thread of threads) {
    if (!isMap(thread)) continue;
    const key = pdfIdKey(thread.targetAnnotationId);
    if (key) threadByTarget.set(key, thread);
  }
  const mergedAnnotations = annotations.map((annotation) => {
    if (!isMap(annotation)) return annotation;
    const key = pdfIdKey(annotation.id);
    const thread = key ? threadByTarget.get(key) : undefined;
    const clone = clonePDFValue(annotation);
    if (thread) {
      const comments = mapList(thread.comments).map((comment) => clonePDFValue(comment));
      clone.commentThread = {
        id: thread.id ?? thread.targetAnnotationId ?? key,
        targetAnnotationId: thread.targetAnnotationId ?? key,
        ...(thread.status !== undefined ? { status: thread.status } : {}),
        comments,
      };
    }
    return clone;
  });
  return {
    version: "1.0",
    meta: {
      createdAt: Date.now(),
      ...(source ? { source } : {}),
    },
    annotations: mergedAnnotations,
    templates: [],
  };
}

export function emptyPdfData(source?: string): Record<string, unknown> {
  return {
    version: "1.0",
    meta: {
      createdAt: Date.now(),
      ...(source ? { source } : {}),
    },
    annotations: [],
    templates: [],
  };
}

/** Parses `page_N` / `#page_N` anchors into a 1-based PDF page number. */
export function parsePageAnchor(anchor: unknown): number | null {
  if (typeof anchor !== "string") return null;
  const raw = anchor.trim();
  if (!raw) return null;
  const match = raw.match(/^#?page[_-]?(\d+)$/i);
  if (!match) return null;
  const page = Number.parseInt(match[1], 10);
  if (!Number.isFinite(page) || page < 1) return null;
  return page;
}
