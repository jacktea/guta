import { createElement, type ComponentProps, type ReactNode } from "react";
import { KdocDiffView } from "@docfabric/kdoc-editor-bundle/diff";
import type {
  KdocDiffMergeChoice,
  KdocDiffMergeDecisions,
} from "@docfabric/kdoc-editor-bundle/diff";
import {
  GUTA_ALLOWED_IMAGE_SCHEMES,
  GUTA_IMAGE_SOURCE_MODE,
} from "./editorConfig.ts";
import type { EditorHostController } from "./editorHost.ts";
import type {
  ConflictMergePayload,
  ConflictMergeResultPayload,
  ProposalMergePayload,
  ProposalMergeResultPayload,
} from "./conflictMerge.ts";
import { EMPTY_KDOC } from "./editorAppShared.ts";

type DiffDecision = (
  decisions: KdocDiffMergeDecisions,
  change: { anchorId: string; choice: KdocDiffMergeChoice },
) => void;

export interface DiffPanelProps {
  showDiff: boolean;
  title: string;
  controller: EditorHostController;
  forceRender: () => void;
  resourceAdapter: ComponentProps<typeof KdocDiffView>["resourceAdapter"];
  previewHost: ComponentProps<typeof KdocDiffView>["previewHost"];
  conflictMerge: ConflictMergePayload | null;
  mergeDecisions: KdocDiffMergeDecisions;
  mergeResult: ConflictMergeResultPayload | null;
  proposalMerge: ProposalMergePayload | null;
  proposalMergeDecisions: KdocDiffMergeDecisions;
  proposalMergeResult: ProposalMergeResultPayload | null;
  theme?: "light" | "dark" | "auto";
}

type DiffDecisionHandler = {
  controller: EditorHostController;
  forceRender: () => void;
};

function makeConflictDecisionHandler({
  controller,
  forceRender,
}: DiffDecisionHandler): DiffDecision {
  return (decisions, change) => {
    controller.handleMergeDecisionChange(decisions, change);
    forceRender();
  };
}

function makeProposalDecisionHandler({
  controller,
  forceRender,
}: DiffDecisionHandler): DiffDecision {
  return (decisions, change) => {
    controller.handleProposalMergeDecisionChange(decisions, change);
    forceRender();
  };
}

// Keeps the same createElement structure as the original inline JSX.
export function renderDiffPanel(props: DiffPanelProps): ReactNode {
  const {
    showDiff,
    title,
    controller,
    forceRender,
    resourceAdapter,
    previewHost,
    conflictMerge,
    mergeDecisions,
    mergeResult,
    proposalMerge,
    proposalMergeDecisions,
    proposalMergeResult,
    theme = "auto",
  } = props;
  if (!showDiff) return null;
  const renderConflictDecision = makeConflictDecisionHandler({ controller, forceRender });
  const renderProposalDecision = makeProposalDecisionHandler({ controller, forceRender });
  return createElement(
    "div",
    {
      className: "guta-diff-container",
      "data-testid": "guta-diff-container",
    },
    conflictMerge?.kind === "content"
      ? createElement(KdocDiffView, {
          left: {
            label: conflictMerge.local_label || "本地 (Local)",
            format: "kdoc",
            content: conflictMerge.local_kdoc ?? EMPTY_KDOC,
          },
          right: {
            label: conflictMerge.remote_label || "远端 (Remote)",
            format: "kdoc",
            content: conflictMerge.remote_kdoc ?? EMPTY_KDOC,
          },
          mode: "merge",
          decisions: mergeDecisions,
          onDecisionChange: renderConflictDecision,
          resourceAdapter,
          imageSourceMode: GUTA_IMAGE_SOURCE_MODE,
          allowedImageSchemes: [...GUTA_ALLOWED_IMAGE_SCHEMES],
          allowLoopbackHttp: false,
          previewHost,
          locale: "zh",
          theme,
          className: "guta-conflict-diff",
        })
      : conflictMerge?.kind === "metadata"
        ? createElement(
            "div",
            {
              className: "guta-metadata-conflict-notice",
              "data-testid": "guta-metadata-conflict-notice",
            },
            "仅元数据冲突：请在原生冲突面板逐字段确认（无需正文 Diff）。",
          )
        : proposalMerge && proposalMerge.kind !== "meta" && proposalMerge.target_kdoc
          ? createElement(
              "div",
              {
                "data-testid": "guta-proposal-diff",
                "data-proposal-id": proposalMerge.proposal_id,
                "data-stale": proposalMerge.stale ? "true" : "false",
              },
              createElement(KdocDiffView, {
                left: {
                  label: proposalMerge.local_label || "当前本地 (Local)",
                  format: "kdoc",
                  content: proposalMerge.local_kdoc ?? EMPTY_KDOC,
                },
                right: {
                  label: proposalMerge.target_label || "提案目标 (Proposal)",
                  format: "kdoc",
                  content: proposalMerge.target_kdoc ?? EMPTY_KDOC,
                },
                mode: "merge",
                decisions: proposalMergeDecisions,
                onDecisionChange: renderProposalDecision,
                resourceAdapter,
                imageSourceMode: GUTA_IMAGE_SOURCE_MODE,
                allowedImageSchemes: [...GUTA_ALLOWED_IMAGE_SCHEMES],
                allowLoopbackHttp: false,
                previewHost,
                locale: "zh",
                theme,
                className: "guta-proposal-diff",
              }),
            )
          : proposalMerge?.kind === "meta"
            ? createElement(
                "div",
                {
                  className: "guta-metadata-proposal-notice",
                  "data-testid": "guta-metadata-proposal-notice",
                },
                "仅元数据提案：请在原生提案队列中接受或拒绝（无需正文 Diff）。",
              )
            : createElement(
                "div",
                {
                  className: "guta-diff-placeholder",
                  "data-testid": "guta-diff-placeholder",
                },
                createElement("strong", null, title || "Diff"),
                createElement(
                  "p",
                  null,
                  "Diff review view is not wired in this ticket yet.",
                ),
              ),
    mergeResult?.error
      ? createElement(
          "div",
          {
            className: "guta-merge-error",
            "data-testid": "guta-merge-error",
            role: "alert",
          },
          mergeResult.error,
        )
      : null,
    proposalMergeResult?.error
      ? createElement(
          "div",
          {
            className: "guta-proposal-merge-error",
            "data-testid": "guta-proposal-merge-error",
            role: "alert",
          },
          proposalMergeResult.error,
        )
      : null,
  );
}
