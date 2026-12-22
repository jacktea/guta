import type {
  KdocAiAction,
  KdocAiAuthoringRequest,
  KdocAiContextMeta,
  KdocAiStreamHandlers,
  KdocEditorAiAssistant,
} from "@docfabric/kdoc-editor-bundle";
import type { MygoBridge } from "./editorAppShared.ts";

export interface AiAuthoringErrorPayload {
  code?: string;
  status?: number;
  message: string;
}

export interface AiAuthoringEventPayload {
  stream_id: string;
  type: "delta" | "kdocPreview" | "citations" | "done" | "error";
  delta?: string;
  kdoc_preview?: Record<string, unknown>;
  citations?: Array<Record<string, unknown>>;
  finish_reason?: string;
  context_meta?: KdocAiContextMeta | null;
  error?: AiAuthoringErrorPayload;
}

export interface AiAuthoringResultPayload {
  stream_id: string;
  text?: string;
  kdoc_preview?: Record<string, unknown>;
  citations?: Array<Record<string, unknown>>;
  context_meta?: KdocAiContextMeta | null;
  finish_reason?: string;
  aborted?: boolean;
  error?: AiAuthoringErrorPayload;
}

export interface AiAuthoringHostApi {
  __kind: "gota-ai-authoring";
  dispatch(event: AiAuthoringEventPayload): boolean;
  openDocumentAi(action?: string): boolean;
}

export interface DocumentAiActionItem {
  action: KdocAiAction;
  label: string;
  description: string;
}

export const DOCUMENT_AI_ACTIONS: readonly DocumentAiActionItem[] = [
  {
    action: "rewrite",
    label: "重写 / 改写",
    description: "重构全文表达与行文逻辑，保持核心技术语义一致。",
  },
  {
    action: "polish",
    label: "润色",
    description: "优化语言流畅度、准确性与可读性。",
  },
  {
    action: "expand",
    label: "扩写",
    description: "补充细节解释、操作说明与实用上下文。",
  },
  {
    action: "shorten",
    label: "精简",
    description: "提炼要点并移除冗余表述，使全文更紧凑。",
  },
  {
    action: "tone",
    label: "调整语气",
    description: "统一切换整篇文档的写作风格与语气。",
  },
  {
    action: "fix_grammar",
    label: "语法纠错",
    description: "修正错别字、语法及标点，尽量保持原结构。",
  },
  {
    action: "structurize",
    label: "结构化排版",
    description: "将正文整理为标题、列表、引用块或表格等规范结构。",
  },
  {
    action: "draft",
    label: "按指令重写",
    description: "根据补充指令重新生成或改造整篇文档。",
  },
];

const VALID_DOC_ACTIONS = new Set<string>(DOCUMENT_AI_ACTIONS.map((it) => it.action));

export function normalizeDocumentAiAction(action?: string): KdocAiAction {
  const cleaned = typeof action === "string" ? action.trim() : "";
  if (VALID_DOC_ACTIONS.has(cleaned)) {
    return cleaned as KdocAiAction;
  }
  return "rewrite";
}

const SPECIAL_REF_TYPES = new Set([
  "image",
  "attachment",
  "drawingBlock",
  "snippetRef",
  "documentRef",
  "apiRef",
  "embed",
]);

function extractNodePlainText(node: unknown): string {
  if (!node || typeof node !== "object") return "";
  const rec = node as Record<string, unknown>;
  if (typeof rec.text === "string") return rec.text;
  const content = rec.content;
  if (!Array.isArray(content)) return "";
  return content.map(extractNodePlainText).join("");
}

export function extractDocumentTextForAi(
  kdoc: Record<string, unknown> | null | undefined,
  maxChars = 30000,
): string {
  if (!kdoc || typeof kdoc !== "object") return "";
  const blocks = kdoc.content;
  if (!Array.isArray(blocks)) return "";
  const lines: string[] = [];
  for (const raw of blocks) {
    if (!raw || typeof raw !== "object") continue;
    const node = raw as Record<string, unknown>;
    const type = typeof node.type === "string" ? node.type : "";
    if (type === "heading") {
      const attrs = (node.attrs ?? {}) as Record<string, unknown>;
      const level = Math.min(6, Math.max(1, Number(attrs.level ?? 2)));
      const text = extractNodePlainText(node).trim();
      if (text) lines.push(`${"#".repeat(level)} ${text}`);
      continue;
    }
    if (type === "codeBlock") {
      const attrs = (node.attrs ?? {}) as Record<string, unknown>;
      const lang = typeof attrs.language === "string" ? attrs.language : "";
      const text = extractNodePlainText(node);
      lines.push(`\`\`\`${lang}\n${text}\n\`\`\``);
      continue;
    }
    if (type === "bulletList" || type === "orderedList" || type === "taskList") {
      const items = Array.isArray(node.content) ? node.content : [];
      items.forEach((item, idx) => {
        const text = extractNodePlainText(item).trim();
        if (!text) return;
        const prefix = type === "orderedList" ? `${idx + 1}. ` : "- ";
        lines.push(prefix + text);
      });
      continue;
    }
    if (type === "blockquote") {
      const text = extractNodePlainText(node).trim();
      if (text) lines.push(`> ${text}`);
      continue;
    }
    const text = extractNodePlainText(node).trim();
    if (text) lines.push(text);
  }
  const joined = lines.join("\n\n").trim();
  return joined.length > maxChars ? joined.slice(0, maxChars) : joined;
}

export function hasSpecialRefBlocks(
  kdoc: Record<string, unknown> | null | undefined,
): boolean {
  const walk = (node: unknown): boolean => {
    if (!node || typeof node !== "object") return false;
    const rec = node as Record<string, unknown>;
    if (typeof rec.type === "string" && SPECIAL_REF_TYPES.has(rec.type)) {
      return true;
    }
    if (Array.isArray(rec.content)) {
      return rec.content.some(walk);
    }
    return false;
  };
  return walk(kdoc);
}

function collectBlockIds(node: unknown, used: Set<string>): void {
  if (!node || typeof node !== "object") return;
  const rec = node as Record<string, unknown>;
  if (typeof rec.id === "string" && rec.id) {
    used.add(rec.id);
  }
  if (Array.isArray(rec.content)) {
    for (const child of rec.content) {
      collectBlockIds(child, used);
    }
  }
}

function cloneWithFreshIds(
  node: unknown,
  used: Set<string>,
  seqRef: { n: number },
): unknown {
  if (Array.isArray(node)) {
    return node.map((item) => cloneWithFreshIds(item, used, seqRef));
  }
  if (!node || typeof node !== "object") return node;
  const rec = node as Record<string, unknown>;
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(rec)) {
    if (k === "id" && typeof v === "string") {
      if (used.has(v)) {
        let candidate = `${v}_ai_${++seqRef.n}`;
        while (used.has(candidate)) {
          candidate = `${v}_ai_${++seqRef.n}`;
        }
        used.add(candidate);
        out[k] = candidate;
      } else {
        used.add(v);
        out[k] = v;
      }
      continue;
    }
    out[k] = cloneWithFreshIds(v, used, seqRef);
  }
  return out;
}

export function appendBlocksWithUniqueIds(
  currentDoc: Record<string, unknown>,
  previewDoc: Record<string, unknown>,
): Record<string, unknown> {
  const curContent = Array.isArray(currentDoc.content) ? currentDoc.content : [];
  const nextContent = Array.isArray(previewDoc.content) ? previewDoc.content : [];
  const used = new Set<string>();
  collectBlockIds(currentDoc, used);
  const seqRef = { n: 0 };
  const appended = nextContent.map((blk) => cloneWithFreshIds(blk, used, seqRef));
  return {
    ...currentDoc,
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [...curContent, ...appended],
  };
}

export interface CreateAiAuthoringBridgeOptions {
  getActiveDocId: () => string;
  getBridge?: () => MygoBridge | undefined;
  onOpenDocumentAi?: (action: KdocAiAction) => void;
  locale?: string;
}

export interface AiAuthoringBridge {
  assistant: KdocEditorAiAssistant;
  api: AiAuthoringHostApi;
}

interface ActiveStreamEntry {
  handlers: KdocAiStreamHandlers;
  sawPreview: boolean;
  sawDone: boolean;
  sawError: boolean;
}

export function createAiAuthoringBridge(
  options: CreateAiAuthoringBridgeOptions,
): AiAuthoringBridge {
  const activeStreams = new Map<string, ActiveStreamEntry>();
  let streamSeq = 0;

  const resolveBridge = (): MygoBridge | undefined => {
    if (options.getBridge) return options.getBridge();
    return (globalThis as { window?: { mygo?: MygoBridge } }).window?.mygo;
  };

  const api: AiAuthoringHostApi = {
    __kind: "gota-ai-authoring",
    dispatch(event: AiAuthoringEventPayload): boolean {
      if (!event || !event.stream_id) return false;
      const entry = activeStreams.get(event.stream_id);
      if (!entry) return false;
      switch (event.type) {
        case "delta":
          if (typeof event.delta === "string" && event.delta) {
            entry.handlers.onDelta(event.delta);
          }
          return true;
        case "citations":
          if (Array.isArray(event.citations)) {
            entry.handlers.onCitations?.(event.citations);
          }
          return true;
        case "kdocPreview":
          if (event.kdoc_preview && typeof event.kdoc_preview === "object") {
            entry.sawPreview = true;
            entry.handlers.onKdocPreview(event.kdoc_preview);
          }
          return true;
        case "done":
          entry.sawDone = true;
          entry.handlers.onDone({
            finishReason: event.finish_reason,
            contextMeta: event.context_meta ?? null,
          });
          return true;
        case "error":
          entry.sawError = true;
          entry.handlers.onError({
            code: event.error?.code,
            status: event.error?.status,
            message: event.error?.message || "AI 生成失败",
          });
          return true;
        default:
          return false;
      }
    },
    openDocumentAi(action?: string): boolean {
      if (!options.onOpenDocumentAi) return false;
      options.onOpenDocumentAi(normalizeDocumentAiAction(action));
      return true;
    },
  };

  const assistant: KdocEditorAiAssistant = {
    enabled: true,
    locale: options.locale ?? "zh-CN",
    knowledgeAssistantEnabled: true,
    async stream(
      request: KdocAiAuthoringRequest,
      handlers: KdocAiStreamHandlers,
      signal: AbortSignal,
    ): Promise<void> {
      const bridge = resolveBridge();
      if (!bridge?.call) {
        handlers.onError({
          code: "bridge_unavailable",
          message: "Go 宿主桥接不可用，无法发起 AI 写作请求。",
        });
        return;
      }
      if (signal.aborted) {
        return;
      }
      const streamId = `ai_auth_${Date.now()}_${++streamSeq}`;
      const entry: ActiveStreamEntry = {
        handlers,
        sawPreview: false,
        sawDone: false,
        sawError: false,
      };
      activeStreams.set(streamId, entry);

      const onAbort = () => {
        void Promise.resolve(
          bridge.call("HostBridge.CancelAiAuthoring", streamId),
        ).catch(() => {
          // Best-effort cancellation.
        });
      };
      signal.addEventListener("abort", onAbort, { once: true });

      try {
        const result = await bridge.call<AiAuthoringResultPayload>(
          "HostBridge.StartAiAuthoring",
          {
            stream_id: streamId,
            doc_id: options.getActiveDocId(),
            action: request.action,
            scope: request.scope ?? "selection",
            instruction: request.instruction ?? "",
            selected_text: request.selectedText ?? "",
            selected_kdoc: request.selectedKdoc ?? null,
            surrounding_context: request.surroundingContext ?? "",
            target_locale: request.targetLocale ?? "",
            tone: request.tone ?? "",
            use_project_knowledge: Boolean(request.useProjectKnowledge),
          },
        );
        if (signal.aborted || result?.aborted) {
          return;
        }
        if (result?.citations && Array.isArray(result.citations) && result.citations.length > 0) {
          handlers.onCitations?.(result.citations);
        }
        if (result?.error && !entry.sawError) {
          entry.sawError = true;
          handlers.onError({
            code: result.error.code,
            status: result.error.status,
            message: result.error.message || "AI 生成失败",
          });
          return;
        }
        if (result?.kdoc_preview && !entry.sawPreview) {
          entry.sawPreview = true;
          handlers.onKdocPreview(result.kdoc_preview);
        }
        if (!entry.sawDone && !entry.sawError) {
          entry.sawDone = true;
          handlers.onDone({
            finishReason: result?.finish_reason,
            contextMeta: result?.context_meta ?? null,
          });
        }
      } catch (err) {
        if (signal.aborted) return;
        const message = err instanceof Error ? err.message : String(err);
        if (!entry.sawError && !/canceled|cancelled/i.test(message)) {
          entry.sawError = true;
          handlers.onError({
            code: "bridge_error",
            message,
          });
        }
      } finally {
        signal.removeEventListener("abort", onAbort);
        activeStreams.delete(streamId);
      }
    },
  };

  return { assistant, api };
}
