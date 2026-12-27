import {
  isSafeGutaDrawingSrc,
  isValidDrawingId,
  type GutaDrawingPreview,
} from "./editorConfig.ts";
import {
  computeMergedConflictKdoc,
  computeMergedProposalKdoc,
  type ConflictMergePayload,
  type ConflictMergeResultPayload,
  type ProposalMergePayload,
  type ProposalMergeResultPayload,
} from "./conflictMerge.ts";
import type {
  KdocDiffMergeChoice,
  KdocDiffMergeDecisions,
} from "@docfabric/kdoc-editor-bundle/diff";

// Host/editor bridge contract shared by the React WebView and Go desktop shell.
//
// KdocEditor has no public flush/dirty API, so the host tracks dirty state from
// onKdocChange and exposes a synchronous probe returning the live getKdoc()
// result. Dirty is cleared only when Go confirms persistence via ackSaved().

export type GutaViewMode = "view" | "conflict" | "editor" | "diff";

export function normalizeViewMode(mode: unknown): GutaViewMode {
  if (mode === "conflict" || mode === "diff") return mode;
  if (mode === "view" || mode === "editor") return mode;
  return "editor";
}

export function isConflictViewMode(mode: unknown): boolean {
  return mode === "conflict" || mode === "diff";
}

export interface HostObjectRef {
  object_id: string;
  filename?: string;
  mime_type?: string;
  byte_size?: number;
  schema_version?: number;
  meta?: Record<string, unknown>;
}

export interface HostDocumentPayload {
  has_document: boolean;
  tab_id: string;
  doc_id: string;
  title: string;
  doc_type?: string;
  mime_type?: string;
  filename?: string;
  object_id?: string;
  object_url?: string;
  object_ready?: boolean;
  payload?: HostObjectRef | null;
  sidecars?: Record<string, HostObjectRef>;
  meta?: Record<string, unknown>;
  anchor?: string;
  view_mode: GutaViewMode;
  scroll_top: number;
  page?: number;
  zoom?: number;
  view_state?: Record<string, unknown>;
  rev: number;
  content_hash: string;
  /** Generic file card metadata for non-KDoc nodes (ticket 04). */
  file_card?: FileCardPayload | null;
  kdoc?: Record<string, unknown> | null;
  markdown_text?: string;
  schema_json?: string;
  /** Optional hot-refresh options overriding the default replaceDocument options. */
  replace?: ReplaceDocumentOptionsLike;
  /** Optional flag asking the frontend to focus and select the inline document title. */
  focus_title?: boolean;
  /** Active merge view payload for sync conflict resolution (content conflicts only). */
  conflict_merge?: ConflictMergePayload | null;
  /** Active proposal review merge payload (KdocDiffView merge mode). */
  proposal_merge?: ProposalMergePayload | null;
}

export interface FileCardPayload {
  node_id: string;
  title: string;
  doc_type: string;
  filename: string;
  mime_type: string;
  byte_size: number;
  sha256: string;
  object_id?: string;
  object_ready: boolean;
  summary: string;
  anchors?: string[];
  can_convert_to_kdoc: boolean;
  copy_path?: string;
  copy_exists: boolean;
  copy_sha256?: string;
  external_edit_changed: boolean;
  external_detected_at?: string;
}

export interface DirtyProbe {
  doc_id: string;
  doc_type?: string;
  dirty: boolean;
  edit_seq: number;
  scroll_top: number;
  page?: number;
  zoom?: number;
  view_state?: Record<string, unknown>;
  rev: number;
  kdoc: Record<string, unknown> | null;
  dirty_payload?: {
    kind?: string;
    kdoc?: Record<string, unknown>;
    markdown_text?: string;
    drawing_bundle?: Record<string, unknown>;
    pdf_annotations?: Record<string, unknown>;
  } | null;
}

export interface AckSavedPayload {
  doc_id: string;
  edit_seq: number;
  rev: number;
  content_hash?: string;
}

export interface ReplaceDocumentOptionsLike {
  preserveSelection?: boolean;
  addToHistory?: boolean;
  emitUpdate?: boolean;
}

export interface ScrollToBlockOptionsLike {
  highlightMs?: number;
}

export interface EditorHandleLike {
  getKdoc(): unknown;
  replaceDocument(
    next: unknown,
    options?: ReplaceDocumentOptionsLike,
  ): boolean;
  scrollToBlock?(
    blockId: string,
    options?: ScrollToBlockOptionsLike,
  ): boolean;
}

export interface EditorHostSnapshot {
  has_document: boolean;
  doc_id: string;
  title: string;
  view_mode: GutaViewMode;
  doc_type: string;
  rev: number;
  content_hash: string;
  dirty: boolean;
  conflict_merge_id: string;
  conflict_merge_kind: string;
  proposal_merge_id: string;
}

export interface EditorHostControllerOptions {
  getEditor: () => EditorHandleLike | null;
  getScrollTop: () => number;
  setScrollTop: (top: number) => void;
  notifyDirty?: (docId: string) => void;
  onStateChange?: (snapshot: EditorHostSnapshot) => void;
  onToggleLinksPanel?: () => void;
  onFocusTitle?: (selectAll: boolean) => void;
}

export interface EditorHostController {
  probe(): DirtyProbe;
  flush?(): Promise<DirtyProbe>;
  handleKdocChange(kdoc?: unknown): void;
  applyHostDocument(payload: HostDocumentPayload): boolean;
  refreshHostDocument(payload: HostDocumentPayload): boolean;
  scrollToBlock(
    blockId: string,
    options?: ScrollToBlockOptionsLike,
  ): boolean;
  scrollToAnchor?(
    anchor: string,
    options?: ScrollToBlockOptionsLike,
  ): boolean;
  noteEditorReady(): void;
  ackSaved(payload: AckSavedPayload): void;
  clearDocument(): void;
  toggleLinksPanel(): boolean;
  focusTitle(selectAll?: boolean): boolean;
  updateTitle(title: string): void;
  setMarkdownMode?(mode: "source" | "split" | "read"): boolean;
  exportAnnotatedPDF?(): boolean;
  convertToKDoc?(): boolean;
  getSnapshot(): EditorHostSnapshot;
  isDirty(): boolean;
  getActiveDocId(): string;
  getConflictMergePayload(): ConflictMergePayload | null;
  getConflictMergeDecisions(): KdocDiffMergeDecisions;
  handleMergeDecisionChange(
    decisions: KdocDiffMergeDecisions,
    change: { anchorId: string; choice: KdocDiffMergeChoice },
  ): void;
  getConflictMergeResult(): ConflictMergeResultPayload | null;
  getProposalMergePayload(): ProposalMergePayload | null;
  getProposalMergeDecisions(): KdocDiffMergeDecisions;
  handleProposalMergeDecisionChange(
    decisions: KdocDiffMergeDecisions,
    change: { anchorId: string; choice: KdocDiffMergeChoice },
  ): void;
  getProposalMergeResult(): ProposalMergeResultPayload | null;
}

export interface GutaEditorHostWindowApi extends EditorHostController {
  __kind: "guta-editor-host";
}

export const EMPTY_EDITOR_KDOC: Record<string, unknown> = {
  schema: "kdoc",
  version: 1,
  type: "document",
  content: [
    {
      type: "paragraph",
      id: "p-initial",
      content: [],
    },
  ],
};

// KdocEditor's replaceKdocDocumentInEditor rejects documents with empty content arrays
// (returning false and leaving the previous document visible). Normalizing empty KDoc
// payloads to a single empty paragraph guarantees new/blank notes open truly empty.
export function normalizeKdocForEditor(
  kdoc: Record<string, unknown> | null | undefined,
): Record<string, unknown> {
  if (!kdoc || typeof kdoc !== "object") {
    return EMPTY_EDITOR_KDOC;
  }
  const content = (kdoc as { content?: unknown }).content;
  if (!Array.isArray(content) || content.length === 0) {
    return EMPTY_EDITOR_KDOC;
  }
  return kdoc;
}

export function createEditorHostController(
  options: EditorHostControllerOptions,
): EditorHostController {
  let activeDocId = "";
  let activeTitle = "";
  let activeViewMode: GutaViewMode = "editor";
  let activeDocType = "kdoc";
  let activeRev = 0;
  let activeContentHash = "";
  let dirty = false;
  let editSeq = 0;
  let suppressChanges = false;
  let pending: HostDocumentPayload | null = null;
  let lastEmittedDirty = false;
  let conflictMerge: ConflictMergePayload | null = null;
  let mergeDecisions: KdocDiffMergeDecisions = {};
  let proposalMerge: ProposalMergePayload | null = null;
  let proposalMergeDecisions: KdocDiffMergeDecisions = {};

  function snapshot(): EditorHostSnapshot {
    return {
      has_document: activeDocId !== "",
      doc_id: activeDocId,
      title: activeTitle,
      view_mode: activeViewMode,
      doc_type: activeDocType,
      rev: activeRev,
      content_hash: activeContentHash,
      dirty,
      conflict_merge_id: conflictMerge?.conflict_id ?? "",
      conflict_merge_kind: conflictMerge?.kind ?? "",
      proposal_merge_id: proposalMerge?.proposal_id ?? "",
    };
  }

  function emitState(force = false): void {
    if (!force && dirty === lastEmittedDirty) return;
    lastEmittedDirty = dirty;
    options.onStateChange?.(snapshot());
  }

  function applyNow(payload: HostDocumentPayload): boolean {
    activeDocId = payload.doc_id || "";
    activeTitle = payload.title || "";
    activeViewMode = normalizeViewMode(payload.view_mode);
    activeDocType = payload.doc_type || "kdoc";
    activeRev = Number.isFinite(payload.rev) ? payload.rev : 0;
    activeContentHash = payload.content_hash || "";
    dirty = false;
    editSeq = 0;
    pending = null;
    if (payload.conflict_merge) {
      if (!conflictMerge || conflictMerge.conflict_id !== payload.conflict_merge.conflict_id) {
        mergeDecisions = {};
      }
      conflictMerge = payload.conflict_merge;
      proposalMerge = null;
      proposalMergeDecisions = {};
    } else if (payload.proposal_merge) {
      if (!proposalMerge || proposalMerge.proposal_id !== payload.proposal_merge.proposal_id) {
        proposalMergeDecisions = {};
      }
      proposalMerge = payload.proposal_merge;
      conflictMerge = null;
      mergeDecisions = {};
    } else {
      conflictMerge = null;
      mergeDecisions = {};
      proposalMerge = null;
      proposalMergeDecisions = {};
    }

    const editor = options.getEditor();
    if (!editor) {
      pending = payload;
      emitState(true);
      return false;
    }

    const replaceOptions: ReplaceDocumentOptionsLike = payload.replace
      ? {
          preserveSelection: Boolean(payload.replace.preserveSelection),
          addToHistory: Boolean(payload.replace.addToHistory),
          emitUpdate: Boolean(payload.replace.emitUpdate),
        }
      : {
          preserveSelection: false,
          addToHistory: false,
          emitUpdate: false,
        };
    suppressChanges = true;
    let replaced = false;
    try {
      replaced = editor.replaceDocument(normalizeKdocForEditor(payload.kdoc), replaceOptions);
    } finally {
      suppressChanges = false;
    }
    if (!replaced) {
      pending = payload;
      emitState(true);
      return false;
    }
    if (!(payload.replace && payload.replace.preserveSelection)) {
      options.setScrollTop(Number.isFinite(payload.scroll_top) ? payload.scroll_top : 0);
    }
    emitState(true);
    if (payload.focus_title) {
      options.onFocusTitle?.(true);
    }
    return true;
  }

  const controller: EditorHostController = {
    probe(): DirtyProbe {
      const editor = options.getEditor();
      let kdoc: Record<string, unknown> | null = null;
      if (activeDocId !== "") {
        if (editor) {
          const live = editor.getKdoc();
          if (live && typeof live === "object") {
            kdoc = live as Record<string, unknown>;
          }
        } else if (pending?.kdoc) {
          kdoc = pending.kdoc;
        }
      }
      return {
        doc_id: activeDocId,
        doc_type: activeDocType,
        dirty,
        edit_seq: editSeq,
        scroll_top: options.getScrollTop(),
        rev: activeRev,
        kdoc,
        dirty_payload:
          activeDocId !== "" && dirty
            ? { kind: "kdoc", kdoc: kdoc ?? undefined }
            : null,
      };
    },

    handleKdocChange(_kdoc?: unknown): void {
      if (suppressChanges || activeDocId === "") return;
      const wasDirty = dirty;
      dirty = true;
      editSeq += 1;
      if (!wasDirty) emitState();
      options.notifyDirty?.(activeDocId);
    },

    applyHostDocument(payload: HostDocumentPayload): boolean {
      if (!payload || !payload.doc_id) {
        controller.clearDocument();
        return false;
      }
      return applyNow(payload);
    },

    refreshHostDocument(payload: HostDocumentPayload): boolean {
      if (!payload || !payload.doc_id) return false;
      if (activeDocId !== "" && payload.doc_id !== activeDocId) return false;
      if (dirty) return false;
      const editor = options.getEditor();
      if (!editor) return false;
      activeTitle = payload.title || activeTitle;
      activeViewMode = normalizeViewMode(payload.view_mode);
      activeDocType = payload.doc_type || activeDocType;
      activeRev = Number.isFinite(payload.rev) ? payload.rev : activeRev;
      activeContentHash = payload.content_hash || activeContentHash;
      suppressChanges = true;
      let replaced = false;
      try {
        replaced = editor.replaceDocument(normalizeKdocForEditor(payload.kdoc), {
          preserveSelection: true,
          addToHistory: false,
          emitUpdate: false,
        });
      } finally {
        suppressChanges = false;
      }
      if (!replaced) return false;
      emitState(true);
      return true;
    },

    scrollToBlock(
      blockId: string,
      scrollOptions?: ScrollToBlockOptionsLike,
    ): boolean {
      if (!blockId) return false;
      const editor = options.getEditor();
      if (!editor || typeof editor.scrollToBlock !== "function") return false;
      return editor.scrollToBlock(blockId, {
        highlightMs: scrollOptions?.highlightMs ?? 1600,
      });
    },

    noteEditorReady(): void {
      if (!pending) return;
      const next = pending;
      pending = null;
      applyNow(next);
    },

    ackSaved(payload: AckSavedPayload): void {
      if (!payload || payload.doc_id !== activeDocId) return;
      if (Number.isFinite(payload.rev)) activeRev = payload.rev;
      if (payload.content_hash) activeContentHash = payload.content_hash;
      if (payload.edit_seq >= editSeq) {
        const wasDirty = dirty;
        dirty = false;
        if (wasDirty) emitState();
        return;
      }
      // Newer edits arrived while the save was in flight: stay dirty and make
      // sure Go schedules another debounce flush for the latest sequence.
      dirty = true;
      options.notifyDirty?.(activeDocId);
    },

    clearDocument(): void {
      activeDocId = "";
      activeTitle = "";
      activeViewMode = "editor";
      activeDocType = "kdoc";
      activeRev = 0;
      activeContentHash = "";
      dirty = false;
      editSeq = 0;
      pending = null;
      conflictMerge = null;
      mergeDecisions = {};
      proposalMerge = null;
      proposalMergeDecisions = {};
      emitState(true);
    },

    toggleLinksPanel(): boolean {
      if (!options.onToggleLinksPanel) return false;
      options.onToggleLinksPanel();
      return true;
    },

    focusTitle(selectAll = true): boolean {
      if (!options.onFocusTitle) return false;
      options.onFocusTitle(selectAll);
      return true;
    },

    updateTitle(title: string): void {
      if (activeDocId === "" || title === activeTitle) return;
      activeTitle = title;
      emitState(true);
    },

    getSnapshot(): EditorHostSnapshot {
      return snapshot();
    },

    isDirty(): boolean {
      return dirty;
    },

    getActiveDocId(): string {
      return activeDocId;
    },

    getConflictMergePayload(): ConflictMergePayload | null {
      return conflictMerge;
    },

    getConflictMergeDecisions(): KdocDiffMergeDecisions {
      return mergeDecisions;
    },

    handleMergeDecisionChange(
      decisions: KdocDiffMergeDecisions,
      _change: { anchorId: string; choice: KdocDiffMergeChoice },
    ): void {
      mergeDecisions = { ...decisions };
    },

    getConflictMergeResult(): ConflictMergeResultPayload | null {
      if (!conflictMerge) return null;
      let merged: Record<string, unknown> | null = null;
      let error = "";
      if (conflictMerge.kind === "content") {
        try {
          merged = computeMergedConflictKdoc(conflictMerge, mergeDecisions);
        } catch (err) {
          error = err instanceof Error ? err.message : String(err);
        }
      }
      return {
        conflict_id: conflictMerge.conflict_id,
        decisions: { ...mergeDecisions },
        merged_kdoc: merged,
        error,
      };
    },

    getProposalMergePayload(): ProposalMergePayload | null {
      return proposalMerge;
    },

    getProposalMergeDecisions(): KdocDiffMergeDecisions {
      return proposalMergeDecisions;
    },

    handleProposalMergeDecisionChange(
      decisions: KdocDiffMergeDecisions,
      _change: { anchorId: string; choice: KdocDiffMergeChoice },
    ): void {
      proposalMergeDecisions = { ...decisions };
    },

    getProposalMergeResult(): ProposalMergeResultPayload | null {
      if (!proposalMerge) return null;
      let merged: Record<string, unknown> | null = null;
      let error = "";
      if (proposalMerge.kind !== "meta" && proposalMerge.target_kdoc) {
        try {
          merged = computeMergedProposalKdoc(proposalMerge, proposalMergeDecisions);
        } catch (err) {
          error = err instanceof Error ? err.message : String(err);
        }
      }
      return {
        proposal_id: proposalMerge.proposal_id,
        decisions: { ...proposalMergeDecisions },
        merged_kdoc: merged,
        error,
      };
    },
  };

  return controller;
}

export type MygoCall = <T = unknown>(
  method: string,
  ...args: unknown[]
) => Promise<T>;

export interface BridgeUploadResult {
  object_id: string;
  sha256: string;
  media_type?: string;
  extension?: string;
  byte_size?: number;
  deduped?: boolean;
}

/** External boundary: DocFabric editor resource adapter expects camelCase assetId. */
export interface UploadedAsset {
  assetId: string;
  mediaType?: string;
}

export async function blobToBase64(blob: Blob): Promise<string> {
  const bytes = new Uint8Array(await blob.arrayBuffer());
  let binary = "";
  const chunkSize = 0x2000;
  for (let i = 0; i < bytes.length; i += chunkSize) {
    const chunk = bytes.subarray(i, i + chunkSize);
    binary += String.fromCharCode(...chunk);
  }
  const encoder = (globalThis as { btoa?: (s: string) => string }).btoa;
  if (!encoder) {
    throw new Error("base64 encoder is unavailable");
  }
  return encoder(binary);
}

export const DROPPED_FILE_CHUNK_BYTES = 1024 * 1024;

export interface DroppedImportResult {
  node_ids?: string[];
  errors?: string[];
}

/**
 * Stream dropped files to Go in bounded chunks via the chunked drop-upload
 * bridge API instead of materializing the whole file in JS memory.
 */
export async function importDroppedFilesViaBridge(
  call: MygoCall,
  files: File[],
  chunkBytes = DROPPED_FILE_CHUNK_BYTES,
): Promise<DroppedImportResult> {
  const nodeIds: string[] = [];
  const errors: string[] = [];
  const step = Math.max(1, Math.floor(chunkBytes));
  for (const file of files) {
    let uploadId = "";
    try {
      const session = await call<{ upload_id?: string }>(
        "HostBridge.BeginDroppedFileUpload",
        { filename: file.name, media_type: file.type ?? "" },
      );
      uploadId = String(session?.upload_id ?? "");
      if (!uploadId) {
        throw new Error("BeginDroppedFileUpload returned no upload id");
      }
      const size = Number(file.size ?? 0);
      for (let offset = 0; offset < size; offset += step) {
        const end = Math.min(size, offset + step);
        const chunk =
          typeof file.slice === "function" ? file.slice(offset, end) : file;
        const dataBase64 = await blobToBase64(chunk);
        await call("HostBridge.AppendDroppedFileChunk", {
          upload_id: uploadId,
          data_base64: dataBase64,
        });
      }
      const result = await call<DroppedImportResult>(
        "HostBridge.FinishDroppedFileUpload",
        { upload_id: uploadId },
      );
      uploadId = "";
      if (Array.isArray(result?.node_ids)) nodeIds.push(...result.node_ids);
      if (Array.isArray(result?.errors)) errors.push(...result.errors);
    } catch (err) {
      if (uploadId) {
        try {
          await call("HostBridge.CancelDroppedFileUpload", {
            upload_id: uploadId,
          });
        } catch {
          // Best-effort cleanup; Go also cleans up on finish failures.
        }
      }
      errors.push(
        `${file.name}: ${err instanceof Error ? err.message : String(err)}`,
      );
    }
  }
  return { node_ids: nodeIds, errors };
}

export async function uploadAssetViaBridge(
  call: MygoCall,
  file: File,
): Promise<UploadedAsset> {
  const dataBase64 = await blobToBase64(file);
  const result = await call<BridgeUploadResult>("HostBridge.UploadAsset", {
    filename: file.name,
    media_type: file.type ?? "",
    data_base64: dataBase64,
  });
  if (!result || typeof result.object_id !== "string") {
    throw new Error("HostBridge.UploadAsset did not return an object_id");
  }
  return {
    assetId: result.object_id,
    mediaType: result.media_type,
  };
}

export interface BridgeDrawingPreview {
  available?: boolean;
  src?: string;
  title?: string;
  width_px?: number;
  height_px?: number;
}

export async function fetchDrawingPreviewViaBridge(
  call: MygoCall,
  drawingId: string,
  version: number,
): Promise<GutaDrawingPreview | null> {
  if (!isValidDrawingId(drawingId) || !Number.isInteger(version) || version < 1) {
    return null;
  }
  try {
    const res = await call<BridgeDrawingPreview>(
      "HostBridge.GetDrawingPreview",
      drawingId,
      version,
    );
    if (!res || !res.available || !isSafeGutaDrawingSrc(res.src)) {
      return null;
    }
    return {
      src: res.src,
      title: res.title,
      widthPx: res.width_px,
      heightPx: res.height_px,
    };
  } catch {
    return null;
  }
}
