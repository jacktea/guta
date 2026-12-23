import {
  createElement,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
} from "react";
import {
  KdocEditor,
  type KdocAiAction,
  type KdocAiContextMeta,
  type KdocAiTone,
  type KdocEditorAiAssistant,
} from "@docfabric/kdoc-editor-bundle";
import {
  KDOC_AI_STRUCTURIZE_HINTS,
  KDOC_AI_TONES,
  renderStreamingMarkdownToHtml,
} from "@docfabric/kdoc-editor-bundle/editor/core";
import {
  KdocDiffView,
  type KdocDiffMergeChoice,
  type KdocDiffMergeDecisions,
} from "@docfabric/kdoc-editor-bundle/diff";
import {
  GOTA_ALLOWED_IMAGE_SCHEMES,
  GOTA_IMAGE_SOURCE_MODE,
} from "./editorConfig.ts";
import { computeMergedKdoc } from "./conflictMerge.ts";
import {
  DOCUMENT_AI_ACTIONS,
  appendBlocksWithUniqueIds,
  extractDocumentTextForAi,
  hasSpecialRefBlocks,
} from "./aiAuthoring.ts";
import { EMPTY_KDOC } from "./editorAppShared.ts";

export interface DocumentAiModalProps {
  open: boolean;
  initialAction: KdocAiAction;
  title: string;
  currentKdoc: Record<string, unknown>;
  assistant: KdocEditorAiAssistant;
  resourceAdapter: ComponentProps<typeof KdocEditor>["resourceAdapter"];
  previewHost: ComponentProps<typeof KdocEditor>["previewHost"];
  onApply: (nextKdoc: Record<string, unknown>, mode: "replace" | "append") => void;
  onClose: () => void;
  theme?: "light" | "dark" | "auto";
}

type ModalStatus = "idle" | "streaming" | "ready" | "error";
type PreviewTab = "read" | "diff";

export function DocumentAiModal(props: DocumentAiModalProps) {
  const {
    open,
    initialAction,
    title,
    currentKdoc,
    assistant,
    resourceAdapter,
    previewHost,
    onApply,
    onClose,
    theme = "auto",
  } = props;

  const [action, setAction] = useState<KdocAiAction>(initialAction);
  const [tone, setTone] = useState<KdocAiTone>("technical");
  const [instruction, setInstruction] = useState("");
  const [useKnowledge, setUseKnowledge] = useState(false);
  const [status, setStatus] = useState<ModalStatus>("idle");
  const [previewTab, setPreviewTab] = useState<PreviewTab>("read");
  const [streamText, setStreamText] = useState("");
  const [previewDoc, setPreviewDoc] = useState<Record<string, unknown> | null>(null);
  const [citations, setCitations] = useState<Array<Record<string, unknown>>>([]);
  const [contextMeta, setContextMeta] = useState<KdocAiContextMeta | null>(null);
  const [errorMsg, setErrorMsg] = useState("");
  const [mergeDecisions, setMergeDecisions] = useState<KdocDiffMergeDecisions>({});
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    if (!open) {
      abortRef.current?.abort();
      abortRef.current = null;
      return;
    }
    setAction(initialAction);
    setStatus("idle");
    setPreviewTab("read");
    setStreamText("");
    setPreviewDoc(null);
    setCitations([]);
    setContextMeta(null);
    setErrorMsg("");
    setMergeDecisions({});
  }, [open, initialAction]);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
      abortRef.current = null;
    };
  }, []);

  const documentText = useMemo(
    () => extractDocumentTextForAi(currentKdoc),
    [currentKdoc],
  );
  const hasSpecialRefs = useMemo(
    () => hasSpecialRefBlocks(currentKdoc),
    [currentKdoc],
  );
  const activeMeta = useMemo(
    () =>
      DOCUMENT_AI_ACTIONS.find((item) => item.action === action) ??
      DOCUMENT_AI_ACTIONS[0],
    [action],
  );
  const liveHtml = useMemo(
    () => (status === "streaming" ? renderStreamingMarkdownToHtml(streamText, true) : ""),
    [status, streamText],
  );

  const handleStop = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setStatus((prev) => (prev === "streaming" ? "idle" : prev));
  }, []);

  const handleGenerate = useCallback(async () => {
    if (!documentText && !instruction.trim()) {
      setStatus("error");
      setErrorMsg("当前正文为空，请输入补充指令后再开始生成。");
      return;
    }
    abortRef.current?.abort();
    const ac = new AbortController();
    abortRef.current = ac;
    setStatus("streaming");
    setStreamText("");
    setPreviewDoc(null);
    setCitations([]);
    setContextMeta(null);
    setErrorMsg("");
    setMergeDecisions({});

    let receivedPreview: Record<string, unknown> | null = null;
    let failed = false;
    try {
      await assistant.stream(
        {
          action,
          scope: "document",
          instruction: instruction.trim() || undefined,
          selectedText: documentText || undefined,
          tone: action === "tone" ? tone : undefined,
          useProjectKnowledge: useKnowledge,
        },
        {
          onDelta: (chunk) => {
            if (!ac.signal.aborted) {
              setStreamText((prev) => prev + chunk);
            }
          },
          onKdocPreview: (doc) => {
            if (!ac.signal.aborted) {
              receivedPreview = doc;
              setPreviewDoc(doc);
            }
          },
          onCitations: (items) => {
            if (!ac.signal.aborted) {
              setCitations(items);
            }
          },
          onDone: (meta) => {
            if (ac.signal.aborted) return;
            if (meta?.contextMeta !== undefined) {
              setContextMeta(meta.contextMeta ?? null);
            }
            if (!receivedPreview) {
              setStatus("error");
              setErrorMsg("AI 未返回通过 KDoc V1 校验的文档预览，草稿未被修改。");
              return;
            }
            setStatus("ready");
          },
          onError: (err) => {
            if (ac.signal.aborted) return;
            failed = true;
            setStatus("error");
            setErrorMsg(err.message || "整篇 AI 文档操作失败，请稍后重试。");
          },
        },
        ac.signal,
      );
      if (!ac.signal.aborted && !failed) {
        setStatus((prev) => (prev === "streaming" ? (receivedPreview ? "ready" : "error") : prev));
      }
    } catch (err) {
      if (ac.signal.aborted) return;
      setStatus("error");
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      if (abortRef.current === ac) {
        abortRef.current = null;
      }
    }
  }, [action, assistant, documentText, instruction, tone, useKnowledge]);

  const handleReplace = useCallback(() => {
    if (!previewDoc) return;
    if (previewTab === "diff" && Object.keys(mergeDecisions).length > 0) {
      try {
        const merged = computeMergedKdoc(
          "当前文档正文",
          currentKdoc,
          `AI ${activeMeta.label}建议`,
          previewDoc,
          mergeDecisions,
        );
        onApply(merged, "replace");
        return;
      } catch (err) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
        return;
      }
    }
    onApply(previewDoc, "replace");
  }, [activeMeta.label, currentKdoc, mergeDecisions, onApply, previewDoc, previewTab]);

  const handleAppend = useCallback(() => {
    if (!previewDoc) return;
    const merged = appendBlocksWithUniqueIds(currentKdoc, previewDoc);
    onApply(merged, "append");
  }, [currentKdoc, onApply, previewDoc]);

  if (!open) return null;

  const isWide = status === "streaming" || status === "ready";

  return createElement(
    "div",
    {
      className: "gota-doc-ai-backdrop",
      "data-testid": "doc-ai-modal",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "整篇文档 AI 操作",
      onKeyDown: (ev: KeyboardEvent) => {
        if (ev.key === "Escape") {
          handleStop();
          onClose();
        }
      },
    },
    createElement(
      "div",
      {
        className: isWide ? "gota-doc-ai-modal is-wide" : "gota-doc-ai-modal",
      },
      // Header
      createElement(
        "div",
        { className: "gota-doc-ai-header" },
        createElement(
          "div",
          { className: "gota-doc-ai-title-wrap" },
          createElement("strong", null, `整篇文档 AI 操作 · ${activeMeta.label}`),
          createElement(
            "span",
            { className: "gota-doc-ai-badge" },
            "预览确认后写入 · 支持 ⌘Z 撤销",
          ),
        ),
        createElement(
          "button",
          {
            type: "button",
            className: "gota-doc-ai-close",
            "aria-label": "关闭",
            onClick: () => {
              handleStop();
              onClose();
            },
          },
          "×",
        ),
      ),

      // Body
      createElement(
        "div",
        { className: "gota-doc-ai-body" },
        createElement(
          "p",
          { className: "gota-doc-ai-desc" },
          `${activeMeta.description} 当前文档：${title || "未命名"}`,
        ),
        hasSpecialRefs
          ? createElement(
              "div",
              { className: "gota-doc-ai-warning", role: "note" },
              "提示：当前文档包含图片、附件或引用块。全文 AI 重写基于文本语义生成，替换全文前请先在「修改对比」中确认，或选择「追加到文末」。",
            )
          : null,

        // Controls
        createElement(
          "div",
          { className: "gota-doc-ai-actions", role: "group", "aria-label": "AI 操作选择" },
          ...DOCUMENT_AI_ACTIONS.map((item) =>
            createElement(
              "button",
              {
                key: item.action,
                type: "button",
                disabled: status === "streaming",
                className:
                  action === item.action
                    ? "gota-doc-ai-pill is-active"
                    : "gota-doc-ai-pill",
                "data-testid": `doc-ai-action-${item.action}`,
                onClick: () => setAction(item.action),
              },
              item.label,
            ),
          ),
        ),

        action === "tone"
          ? createElement(
              "div",
              { className: "gota-doc-ai-row" },
              createElement("label", { className: "gota-doc-ai-label" }, "目标语气"),
              createElement(
                "select",
                {
                  className: "gota-doc-ai-select",
                  disabled: status === "streaming",
                  value: tone,
                  onChange: (ev: { target: { value: string } }) =>
                    setTone(ev.target.value as KdocAiTone),
                },
                ...KDOC_AI_TONES.map((t) =>
                  createElement("option", { key: t.value, value: t.value }, t.label),
                ),
              ),
            )
          : null,

        action === "structurize"
          ? createElement(
              "div",
              { className: "gota-doc-ai-hints" },
              ...KDOC_AI_STRUCTURIZE_HINTS.map((hint) =>
                createElement(
                  "button",
                  {
                    key: hint.kind,
                    type: "button",
                    disabled: status === "streaming",
                    className: "gota-doc-ai-hint",
                    onClick: () =>
                      setInstruction((prev) =>
                        prev.trim() ? `${prev.trim()}；${hint.instruction}` : hint.instruction,
                      ),
                  },
                  hint.label,
                ),
              ),
            )
          : null,

        createElement(
          "textarea",
          {
            className: "gota-doc-ai-textarea",
            rows: 3,
            disabled: status === "streaming",
            placeholder: "补充指令（可选），例如：保留专有名词、面向新手读者、控制在 500 字内...",
            value: instruction,
            onChange: (ev: { target: { value: string } }) =>
              setInstruction(ev.target.value),
          },
        ),

        createElement(
          "label",
          { className: "gota-doc-ai-toggle" },
          createElement("input", {
            type: "checkbox",
            disabled: status === "streaming",
            checked: useKnowledge,
            onChange: (ev: { target: { checked: boolean } }) =>
              setUseKnowledge(ev.target.checked),
          }),
          createElement("span", null, "参考本地知识库（基于 SQLite FTS5 检索相关笔记）"),
        ),

        errorMsg
          ? createElement(
              "div",
              { className: "gota-doc-ai-error", role: "alert" },
              errorMsg,
            )
          : null,

        contextMeta?.knowledgeRequested && !contextMeta.knowledgeAvailable
          ? createElement(
              "div",
              { className: "gota-doc-ai-note" },
              "未检索到匹配的本地其他笔记，本次已自动降级为仅基于当前文档生成。",
            )
          : citations.length > 0
            ? createElement(
                "div",
                { className: "gota-doc-ai-note is-ok" },
                `已参考本地知识库 ${citations.length} 条片段`,
              )
            : null,

        status === "streaming"
          ? createElement(
              "div",
              { className: "gota-doc-ai-preview-box" },
              createElement("div", {
                className: "kdoc-body gota-doc-ai-stream",
                dangerouslySetInnerHTML: { __html: liveHtml || "<p>正在生成...</p>" },
              }),
            )
          : null,

        status === "ready" && previewDoc
          ? createElement(
              "div",
              { className: "gota-doc-ai-result" },
              createElement(
                "div",
                { className: "gota-doc-ai-tabs" },
                createElement(
                  "button",
                  {
                    type: "button",
                    className:
                      previewTab === "read"
                        ? "gota-doc-ai-tab is-active"
                        : "gota-doc-ai-tab",
                    onClick: () => setPreviewTab("read"),
                  },
                  "效果预览",
                ),
                createElement(
                  "button",
                  {
                    type: "button",
                    className:
                      previewTab === "diff"
                        ? "gota-doc-ai-tab is-active"
                        : "gota-doc-ai-tab",
                    onClick: () => setPreviewTab("diff"),
                  },
                  "修改对比（可逐块选择）",
                ),
              ),
              createElement(
                "div",
                { className: "gota-doc-ai-preview-box" },
                previewTab === "read"
                  ? createElement(KdocEditor, {
                      value: previewDoc,
                      editable: false,
                      mode: "preview",
                      theme,
                      imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
                      allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
                      resourceAdapter,
                      previewHost,
                      chrome: { toc: false },
                      ariaLabel: "AI 全文结果预览",
                    })
                  : createElement(KdocDiffView, {
                      left: {
                        label: "当前文档正文",
                        format: "kdoc",
                        content: currentKdoc ?? EMPTY_KDOC,
                      },
                      right: {
                        label: `AI ${activeMeta.label}建议`,
                        format: "kdoc",
                        content: previewDoc,
                      },
                      mode: "merge",
                      decisions: mergeDecisions,
                      onDecisionChange: (
                        decisions: KdocDiffMergeDecisions,
                        _change: { anchorId: string; choice: KdocDiffMergeChoice },
                      ) => setMergeDecisions({ ...decisions }),
                      resourceAdapter,
                      imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
                      allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
                      allowLoopbackHttp: false,
                      previewHost,
                      theme,
                      locale: "zh",
                    }),
              ),
            )
          : null,
      ),

      // Footer
      createElement(
        "div",
        { className: "gota-doc-ai-footer" },
        createElement(
          "button",
          {
            type: "button",
            className: "gota-doc-ai-btn",
            onClick: () => {
              handleStop();
              onClose();
            },
          },
          status === "ready" ? "暂不应用" : "关闭",
        ),
        createElement(
          "div",
          { className: "gota-doc-ai-footer-right" },
          status === "streaming"
            ? createElement(
                "button",
                {
                  type: "button",
                  className: "gota-doc-ai-btn",
                  "data-testid": "doc-ai-stop-btn",
                  onClick: handleStop,
                },
                "中止生成",
              )
            : null,
          status === "idle" || status === "error"
            ? createElement(
                "button",
                {
                  type: "button",
                  className: "gota-doc-ai-btn is-primary",
                  "data-testid": "doc-ai-generate-btn",
                  onClick: () => void handleGenerate(),
                },
                status === "error" ? "重新生成" : `开始${activeMeta.label}`,
              )
            : null,
          status === "ready" && previewDoc
            ? [
                createElement(
                  "button",
                  {
                    key: "regen",
                    type: "button",
                    className: "gota-doc-ai-btn",
                    onClick: () => void handleGenerate(),
                  },
                  "重新生成",
                ),
                createElement(
                  "button",
                  {
                    key: "append",
                    type: "button",
                    className: "gota-doc-ai-btn",
                    "data-testid": "doc-ai-append-btn",
                    onClick: handleAppend,
                  },
                  "追加到文末",
                ),
                createElement(
                  "button",
                  {
                    key: "replace",
                    type: "button",
                    className: "gota-doc-ai-btn is-primary",
                    "data-testid": "doc-ai-replace-btn",
                    onClick: handleReplace,
                  },
                  previewTab === "diff" && Object.keys(mergeDecisions).length > 0
                    ? "应用合并结果"
                    : "替换全文",
                ),
              ]
            : null,
        ),
      ),
    ),
  );
}
