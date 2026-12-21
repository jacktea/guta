import {
  buildKdocDocumentDiff,
  mergeKdocDiff,
  normalizeDiffInput,
  type KdocDiffMergeChoice,
  type KdocDiffMergeDecisions,
  type KdocDiffSideInput,
} from "@docfabric/kdoc-editor-bundle/diff";
import {
  GOTA_ALLOWED_IMAGE_SCHEMES,
  GOTA_IMAGE_SOURCE_MODE,
} from "./editorConfig.ts";

export type ConflictSideChoice = "local" | "remote";
export type ConflictMergeKind =
  | "content"
  | "metadata"
  | "remote_deleted"
  | (string & {});

export interface ConflictNodeMeta {
  id: string;
  title?: string;
  parent_id?: string | null;
  sort_order?: number;
  tags?: string[];
  deleted_at?: string | null;
  rev?: number;
  content_hash?: string;
  kdoc?: Record<string, unknown> | null;
  [key: string]: unknown;
}

export interface MetadataMergeChoice {
  title: ConflictSideChoice;
  parent_id: ConflictSideChoice;
  sort_order: ConflictSideChoice;
  tags: ConflictSideChoice;
  deleted_at: ConflictSideChoice;
}

export interface ConflictMergePayload {
  conflict_id: string;
  node_id: string;
  kind: ConflictMergeKind;
  local_label?: string;
  remote_label?: string;
  local?: ConflictNodeMeta | null;
  remote?: ConflictNodeMeta | null;
  metadata_defaults?: Partial<MetadataMergeChoice>;
}

export interface ConflictMergeResultPayload {
  conflict_id: string;
  decisions: Record<string, KdocDiffMergeChoice>;
  merged_kdoc: Record<string, unknown> | null;
  error: string;
}

export interface ProposalMergePayload {
  proposal_id: string;
  doc_id: string;
  kind: string;
  doc_title?: string;
  base_rev: number;
  current_rev: number;
  stale: boolean;
  local_label?: string;
  target_label?: string;
  local?: ConflictNodeMeta | null;
  target_kdoc?: Record<string, unknown> | null;
  target_meta?: Record<string, unknown> | null;
  diff_active?: boolean;
}

export interface ProposalMergeResultPayload {
  proposal_id: string;
  decisions: Record<string, KdocDiffMergeChoice>;
  merged_kdoc: Record<string, unknown> | null;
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
 * Conservative per-field metadata defaults: local wins by default, while a
 * deleted_at conflict always preselects the non-deleted side.
 */
export function defaultMetadataMergeChoice(
  local?: ConflictNodeMeta | null,
  remote?: ConflictNodeMeta | null,
): MetadataMergeChoice {
  const base: ConflictSideChoice = !local && remote ? "remote" : "local";
  const choice: MetadataMergeChoice = {
    title: base,
    parent_id: base,
    sort_order: base,
    tags: base,
    deleted_at: base,
  };
  if (!remote) {
    return {
      title: "local",
      parent_id: "local",
      sort_order: "local",
      tags: "local",
      deleted_at: "local",
    };
  }
  if (!local) return choice;
  const localDeleted = Boolean(local.deleted_at);
  const remoteDeleted = Boolean(remote.deleted_at);
  if (localDeleted && !remoteDeleted) {
    choice.deleted_at = "remote";
  } else if (!localDeleted && remoteDeleted) {
    choice.deleted_at = "local";
  } else {
    choice.deleted_at = base;
  }
  return choice;
}

/** Resolves metadata defaults for a conflict payload, honoring explicit host defaults. */
export function resolveMetadataMergeChoice(
  payload: ConflictMergePayload,
): MetadataMergeChoice {
  const defaults = defaultMetadataMergeChoice(payload.local, payload.remote);
  const provided = payload.metadata_defaults;
  if (!provided) return defaults;
  return {
    title: provided.title ?? defaults.title,
    parent_id: provided.parent_id ?? defaults.parent_id,
    sort_order: provided.sort_order ?? defaults.sort_order,
    tags: provided.tags ?? defaults.tags,
    deleted_at: provided.deleted_at ?? defaults.deleted_at,
  };
}

function kdocSideInput(label: string, kdoc: Record<string, unknown>): KdocDiffSideInput {
  return {
    label,
    format: "kdoc",
    content: kdoc,
  };
}

function computeMergedKdoc(
  leftLabel: string,
  leftKdoc: Record<string, unknown>,
  rightLabel: string,
  rightKdoc: Record<string, unknown>,
  decisions: KdocDiffMergeDecisions,
): Record<string, unknown> {
  const left = kdocSideInput(leftLabel, leftKdoc);
  const right = kdocSideInput(rightLabel, rightKdoc);
  const normalizeOptions = {
    imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
    allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
    allowLoopbackHttp: false,
  } as const;
  const normalizedLeft = normalizeDiffInput(left, normalizeOptions);
  const normalizedRight = normalizeDiffInput(right, normalizeOptions);
  const diffResult = buildKdocDocumentDiff(
    normalizedLeft.blocks,
    normalizedRight.blocks,
  );
  const merged = mergeKdocDiff(left, right, diffResult, decisions, {
    imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
  });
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
  const localKdoc = payload.local?.kdoc;
  const remoteKdoc = payload.remote?.kdoc;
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
  const localKdoc = payload.local?.kdoc;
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
