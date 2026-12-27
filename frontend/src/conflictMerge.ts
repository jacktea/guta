import {
  buildKdocDocumentDiff,
  mergeKdocDiff,
  normalizeDiffInput,
  type KdocDiffMergeChoice,
  type KdocDiffMergeDecisions,
  type KdocDiffSideInput,
} from "@docfabric/kdoc-editor-bundle/diff";
import {
  GUTA_ALLOWED_IMAGE_SCHEMES,
  GUTA_IMAGE_SOURCE_MODE,
} from "./editorConfig.ts";

export type ConflictSideChoice = "local" | "remote";
export type ConflictMergeKind =
  | "content"
  | "metadata"
  | "remote_deleted"
  | (string & {});

export interface ConflictObjectRef {
  object_id: string;
  filename?: string;
  mime_type?: string;
  byte_size?: number;
  schema_version?: number;
  meta?: Record<string, unknown>;
}

export interface ConflictNodeMeta {
  id: string;
  title?: string;
  doc_type?: string;
  parent_id?: string | null;
  sort_order?: number;
  tags?: string[];
  deleted_at?: string | null;
  rev?: number;
  content_hash?: string;
  payload?: ConflictObjectRef | null;
  sidecars?: Record<string, ConflictObjectRef>;
  meta?: Record<string, unknown>;
  [key: string]: unknown;
}

export interface MetadataMergeChoice {
  title: ConflictSideChoice;
  parent_id: ConflictSideChoice;
  sort_order: ConflictSideChoice;
  tags: ConflictSideChoice;
  deleted_at: ConflictSideChoice;
}

export interface PDFAnnotationsMergeDetailLike {
  auto_merged?: boolean;
  local_count?: number;
  remote_count?: number;
  merged_count?: number;
  merged?: Record<string, unknown> | null;
  conflicts?: Array<{
    kind?: "annotation" | "comment" | string;
    id?: string;
    target_annotation_id?: string;
    page_index?: number;
    local?: Record<string, unknown>;
    remote?: Record<string, unknown>;
    default_choice?: ConflictSideChoice;
  }>;
}

export interface FileConflictDetailLike {
  local?: Record<string, unknown> | null;
  remote?: Record<string, unknown> | null;
  payload_conflict?: boolean;
  annotations_conflict?: boolean;
  annotations_only?: boolean;
  local_annotations_object_id?: string;
  remote_annotations_object_id?: string;
  annotations_merge?: PDFAnnotationsMergeDetailLike | null;
}

export interface MarkdownConflictDetail {
  local_object_id?: string;
  remote_object_id?: string;
  local_text?: string;
  remote_text?: string;
  local_text_available?: boolean;
  remote_text_available?: boolean;
  text_diff?: boolean;
}

export interface ConflictMergePayload {
  conflict_id: string;
  node_id: string;
  kind: ConflictMergeKind;
  doc_type?: string;
  tier?: string;
  local_label?: string;
  remote_label?: string;
  local?: ConflictNodeMeta | null;
  remote?: ConflictNodeMeta | null;
  local_kdoc?: Record<string, unknown> | null;
  remote_kdoc?: Record<string, unknown> | null;
  metadata_defaults?: Partial<MetadataMergeChoice>;
  drawing?: {
    local_payload_object_id?: string;
    remote_payload_object_id?: string;
    local_preview_svg_object_id?: string;
    remote_preview_svg_object_id?: string;
    local_preview_png_object_id?: string;
    remote_preview_png_object_id?: string;
    dual_svg_compare?: boolean;
    [key: string]: unknown;
  } | null;
  file?: FileConflictDetailLike | null;
  markdown?: MarkdownConflictDetail | null;
  [key: string]: unknown;
}

export interface ConflictMergeResultPayload {
  conflict_id: string;
  decisions: Record<string, KdocDiffMergeChoice>;
  merged_kdoc: Record<string, unknown> | null;
  merged_pdf_annotations?: Record<string, unknown> | null;
  annotation_choices?: Record<string, string>;
  merged_text?: string | null;
  error: string;
}

export interface ProposalMergePayload {
  proposal_id: string;
  doc_id: string;
  doc_type?: string;
  kind: string;
  doc_title?: string;
  base_rev: number;
  current_rev: number;
  stale: boolean;
  local_label?: string;
  target_label?: string;
  local?: ConflictNodeMeta | null;
  local_kdoc?: Record<string, unknown> | null;
  target_kdoc?: Record<string, unknown> | null;
  target_text?: string;
  local_text?: string;
  target_meta?: Record<string, unknown> | null;
  diff_active?: boolean;
}

export interface ProposalMergeResultPayload {
  proposal_id: string;
  decisions: Record<string, KdocDiffMergeChoice>;
  merged_kdoc: Record<string, unknown> | null;
  merged_text?: string | null;
  error: string;
}

export const CONFLICT_METADATA_FIELDS = [
  "title",
  "parent_id",
  "sort_order",
  "tags",
  "deleted_at",
] as const;

export type ConflictMetadataField = (typeof CONFLICT_METADATA_FIELDS)[number];

/**
 * Resolves metadata defaults for a conflict payload. Go is the single authority
 * for conservative metadata merge rules (including deleted_at), delivered in
 * payload.metadata_defaults. The frontend only applies a trivial base fallback
 * when defaults are absent.
 */
export function resolveMetadataMergeChoice(
  payload: ConflictMergePayload,
): MetadataMergeChoice {
  const base: ConflictSideChoice = !payload.local && payload.remote ? "remote" : "local";
  const provided = payload.metadata_defaults;
  return {
    title: provided?.title ?? base,
    parent_id: provided?.parent_id ?? base,
    sort_order: provided?.sort_order ?? base,
    tags: provided?.tags ?? base,
    deleted_at: provided?.deleted_at ?? base,
  };
}

function kdocSideInput(label: string, kdoc: Record<string, unknown>): KdocDiffSideInput {
  return {
    label,
    format: "kdoc",
    content: kdoc,
  };
}

export function computeMergedKdoc(
  leftLabel: string,
  leftKdoc: Record<string, unknown>,
  rightLabel: string,
  rightKdoc: Record<string, unknown>,
  decisions: KdocDiffMergeDecisions,
): Record<string, unknown> {
  const left = kdocSideInput(leftLabel, leftKdoc);
  const right = kdocSideInput(rightLabel, rightKdoc);
  const normalizeOptions = {
    imageSourceMode: GUTA_IMAGE_SOURCE_MODE,
    allowedImageSchemes: [...GUTA_ALLOWED_IMAGE_SCHEMES],
    allowLoopbackHttp: false,
  } as const;
  const normalizedLeft = normalizeDiffInput(left, normalizeOptions);
  const normalizedRight = normalizeDiffInput(right, normalizeOptions);
  const diffResult = buildKdocDocumentDiff(
    normalizedLeft.blocks,
    normalizedRight.blocks,
  );
  const merged = mergeKdocDiff(left, right, diffResult, decisions);
  return merged as unknown as Record<string, unknown>;
}

/**
 * Computes a merged KDoc using the same normalization + diffResult flow as
 * KdocDiffView (mode="merge") and mergeKdocDiff. The default asset-only mode
 * forces KDoc V1 validation inside mergeKdocDiff and throws on invalid output.
 */
export function computeMergedConflictKdoc(
  payload: ConflictMergePayload,
  decisions: KdocDiffMergeDecisions = {},
): Record<string, unknown> {
  const localKdoc = payload.local_kdoc;
  const remoteKdoc = payload.remote_kdoc;
  if (!localKdoc || !remoteKdoc) {
    throw new Error("Conflict merge requires both local and remote KDoc content");
  }
  return computeMergedKdoc(
    payload.local_label || "本地 (Local)",
    localKdoc,
    payload.remote_label || "远端 (Remote)",
    remoteKdoc,
    decisions,
  );
}

/**
 * Computes a merged KDoc for a proposal review diff: left is the latest local
 * document and right is the proposal target. Validates the merged output via
 * mergeKdocDiff (asset-only mode) before it is returned to Go for persistence.
 */
export function computeMergedProposalKdoc(
  payload: ProposalMergePayload,
  decisions: KdocDiffMergeDecisions = {},
): Record<string, unknown> {
  const localKdoc = payload.local_kdoc;
  const targetKdoc = payload.target_kdoc;
  if (!localKdoc || !targetKdoc) {
    throw new Error("Proposal merge requires both local and target KDoc content");
  }
  return computeMergedKdoc(
    payload.local_label || "当前本地 (Local)",
    localKdoc,
    payload.target_label || "提案目标 (Proposal)",
    targetKdoc,
    decisions,
  );
}
