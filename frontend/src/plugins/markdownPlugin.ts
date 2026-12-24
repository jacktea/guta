import { Compartment, EditorState, StateEffect, StateField } from "@codemirror/state";
import {
  Decoration,
  EditorView,
  drawSelection,
  dropCursor,
  highlightActiveLine,
  keymap,
  lineNumbers,
  type DecorationSet,
} from "@codemirror/view";
import {
  defaultKeymap,
  history,
  historyKeymap,
  indentWithTab,
} from "@codemirror/commands";
import { markdown } from "@codemirror/lang-markdown";
import { HighlightStyle, defaultHighlightStyle, syntaxHighlighting } from "@codemirror/language";
import { isValidSha256AssetId } from "../editorConfig.ts";
import { isConflictViewMode } from "../editorHost.ts";
import type { LinkSearchResult } from "../documentLinkPicker.ts";
import {
  detectMarkdownLineEnding,
  computeMarkdownDiff,
  mergeMarkdownText,
  type MarkdownMergeChoice,
} from "../markdownDiff.ts";
import {
  detectMarkdownHostShortcut,
  findMarkdownDoubleBracketTrigger,
  formatMarkdownDocumentLink,
  isImageFileLike,
  markdownImageMarkdown,
  preserveMarkdownLineEndings,
} from "../markdownEditing.ts";
import {
  parseMarkdownSections,
  renderMarkdownPreview,
} from "../markdownPreview.ts";
import type {
  ConflictMergePayload,
  ProposalMergePayload,
} from "../conflictMerge.ts";
import type {
  ActiveNodeDescriptor,
  ActiveNodePayload,
  DocumentPlugin,
  DocumentPluginInstanceWithHooks,
  PluginDirtyPayload,
  PluginDirtySnapshot,
  PluginHostContext,
  SaveAckPayload,
} from "./types.ts";

type MarkdownViewMode = "source" | "split" | "read";

interface ConflictTexts {
  left: string;
  right: string;
}

const gotaCodeMirrorTheme = EditorView.theme({
  "&": {
    color: "var(--gota-fg, #222222)",
    backgroundColor: "var(--gota-bg, #ffffff)",
  },
  ".cm-content": {
    caretColor: "var(--gota-accent, #7c3aed)",
  },
  ".cm-cursor, .cm-dropCursor": {
    borderLeftColor: "var(--gota-accent, #7c3aed)",
  },
  "&.cm-focused .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection": {
    backgroundColor: "var(--gota-accent-soft, rgba(124, 58, 237, 0.16))",
  },
  ".cm-activeLine": {
    backgroundColor: "var(--gota-bg-secondary, rgba(127, 127, 127, 0.08))",
  },
  ".cm-gutters": {
    backgroundColor: "var(--gota-bg-secondary, #f6f6f6)",
    color: "var(--gota-muted, #6b7280)",
    borderRight: "1px solid var(--gota-border, #e4e4e4)",
  },
  ".cm-activeLineGutter": {
    backgroundColor: "var(--gota-surface-hover, rgba(127, 127, 127, 0.14))",
    color: "var(--gota-fg, #222222)",
  },
});

const COLOR_VAR_BY_DEFAULT_HEX: Record<string, string> = {
  "#404740": "var(--kdoc-tok-com)",
  "#708": "var(--kdoc-tok-kw)",
  "#219": "var(--kdoc-tok-num)",
  "#164": "var(--kdoc-tok-str)",
  "#a11": "var(--kdoc-tok-str)",
  "#e40": "var(--kdoc-tok-str)",
  "#00f": "var(--kdoc-tok-fn)",
  "#30a": "var(--kdoc-tok-fn)",
  "#085": "var(--kdoc-tok-key)",
  "#167": "var(--kdoc-tok-key)",
  "#256": "var(--kdoc-tok-fn)",
  "#00c": "var(--kdoc-tok-key)",
  "#940": "var(--kdoc-tok-com)",
  "#f00": "var(--gota-danger)",
};

const gotaHighlightStyle = HighlightStyle.define(
  defaultHighlightStyle.specs.map((spec) => {
    const color = typeof spec.color === "string" ? COLOR_VAR_BY_DEFAULT_HEX[spec.color] : undefined;
    if (!color) {
      // Preserve bold/italic/underline for headings, emphasis, strong, links.
      const tags = Array.isArray(spec.tag) ? spec.tag : [spec.tag];
      const hasHeading = tags.some((tg) => tg && "name" in tg && (tg as { name?: string }).name === "heading");
      const hasLink = tags.some((tg) => tg && "name" in tg && (tg as { name?: string }).name === "link");
      if (hasHeading) return { ...spec, color: "var(--kdoc-tok-fn)" };
      if (hasLink) return { ...spec, color: "var(--kdoc-link)" };
      return spec;
    }
    return { ...spec, color };
  }),
);

const setMarkdownHighlight = StateEffect.define<DecorationSet | null>();
const markdownHighlightField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(deco, tr) {
    deco = deco.map(tr.changes);
    for (const effect of tr.effects) {
      if (effect.is(setMarkdownHighlight)) {
        deco = effect.value ?? Decoration.none;
      }
    }
    return deco;
  },
  provide: (field) => EditorView.decorations.from(field),
});

function normalizeMarkdownMode(raw: unknown): MarkdownViewMode | null {
  if (raw === "source" || raw === "split" || raw === "read") return raw;
  return null;
}

function element<K extends keyof HTMLElementTagNameMap>(
  doc: Document,
  tag: K,
  className?: string,
  text?: string,
): HTMLElementTagNameMap[K] {
  const node = doc.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

export async function mountMarkdownPlugin(
  container: HTMLElement,
  host: PluginHostContext,
): Promise<DocumentPluginInstanceWithHooks> {
  const doc = container.ownerDocument;
  const root = element(doc, "div", "gota-markdown-plugin");
  root.setAttribute("data-plugin-id", "markdown");
  container.appendChild(root);

  const toolbar = element(doc, "div", "gota-markdown-toolbar");
  const titleEl = element(doc, "span", "gota-markdown-title");
  const metaEl = element(doc, "span", "gota-markdown-meta");
  const modeGroup = element(doc, "div", "gota-markdown-mode-group");
  const sourceBtn = element(doc, "button", "gota-markdown-mode-btn", "源码");
  const splitBtn = element(doc, "button", "gota-markdown-mode-btn", "分屏");
  const readBtn = element(doc, "button", "gota-markdown-mode-btn", "阅读");
  sourceBtn.type = "button";
  splitBtn.type = "button";
  readBtn.type = "button";
  sourceBtn.setAttribute("data-testid", "markdown-mode-source");
  splitBtn.setAttribute("data-testid", "markdown-mode-split");
  readBtn.setAttribute("data-testid", "markdown-mode-read");
  modeGroup.append(sourceBtn, splitBtn, readBtn);
  const convertBtn = element(doc, "button", "gota-markdown-convert-btn");
  convertBtn.type = "button";
  convertBtn.setAttribute("data-testid", "markdown-convert-kdoc");
  const statusEl = element(doc, "span", "gota-markdown-status");
  statusEl.setAttribute("data-testid", "markdown-status");
  toolbar.append(titleEl, metaEl, modeGroup, convertBtn, statusEl);

  const body = element(doc, "div", "gota-markdown-body");
  const sourcePane = element(doc, "div", "gota-markdown-source-pane");
  sourcePane.setAttribute("data-testid", "markdown-source-pane");
  const previewPane = element(doc, "div", "gota-markdown-preview-pane");
  previewPane.setAttribute("data-testid", "markdown-preview-pane");
  const conflictPane = element(doc, "div", "gota-markdown-conflict-pane");
  conflictPane.setAttribute("data-testid", "markdown-conflict-pane");
  body.append(sourcePane, previewPane, conflictPane);
  const linkPickerEl = element(doc, "div", "gota-markdown-link-picker");
  linkPickerEl.setAttribute("data-testid", "markdown-link-picker");
  linkPickerEl.style.display = "none";
  linkPickerEl.addEventListener("mousedown", (ev) => ev.preventDefault());
  root.append(toolbar, body, linkPickerEl);

  let docId = "";
  let title = "";
  let filename = "";
  let docType = "markdown";
  let rev = 0;
  let currentText = "";
  let originalText = "";
  let dirty = false;
  let editSeq = 0;
  let mode: MarkdownViewMode = "split";
  let view: "document" | "conflict" = "document";
  let scrollTop = 0;
  let statusMessage = "";
  let statusIsError = false;
  let suppressEditor = false;
  let loadSeq = 0;
  let currentLocale = host.locale || "zh-CN";
  let converting = false;

  let conflictPayload: ConflictMergePayload | null = null;
  let proposalPayload: ProposalMergePayload | null = null;
  let mergeDecisions: Record<string, string> = {};
  let currentMergedText = "";
  let manualMergedText: string | null = null;
  let conflictError = "";
  let conflictDefaultChoice: MarkdownMergeChoice = "left";

  let editorView: EditorView | null = null;
  const editableCompartment = new Compartment();

  let linkPickerOpen = false;
  let linkPickerStart = 0;
  let linkPickerQuery = "";
  let linkPickerResults: LinkSearchResult[] = [];
  let linkPickerSelected = 0;
  let linkPickerLoading = false;
  let linkPickerError = "";
  let linkSearchSeq = 0;
  let linkCheckTimer: ReturnType<typeof setTimeout> | null = null;
  let highlightTimer: ReturnType<typeof setTimeout> | null = null;
  let scrollRestoreTimer: ReturnType<typeof setTimeout> | null = null;
  let anchorTimer: ReturnType<typeof setTimeout> | null = null;

  function isEnglish(): boolean {
    return currentLocale.toLowerCase().startsWith("en");
  }

  function convertButtonLabel(): string {
    return isEnglish() ? "Convert to KDoc" : "转为 KDoc";
  }

  async function convertToKDoc(): Promise<void> {
    if (converting || !docId || view === "conflict") return;
    converting = true;
    convertBtn.disabled = true;
    setStatus(isEnglish() ? "Converting..." : "转换中…");
    try {
      if (dirty) {
        await host.bridgeCall("HostBridge.FlushActiveDocument");
      }
      await host.bridgeCall("HostBridge.ConvertNodeToKDoc", docId);
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      setStatus(
        isEnglish() ? `Convert failed: ${message}` : `转换失败: ${message}`,
        true,
      );
      converting = false;
      convertBtn.disabled = false;
      return;
    }
    converting = false;
    convertBtn.disabled = false;
  }

  function setStatus(message: string, isError = false): void {
    statusMessage = message;
    statusIsError = isError;
    statusEl.textContent = message;
    statusEl.classList.toggle("is-error", isError);
  }

  function currentScrollTop(): number {
    const fromHost = host.getScrollTop?.();
    if (typeof fromHost === "number" && Number.isFinite(fromHost)) return fromHost;
    return scrollTop;
  }

  function getEditorText(): string {
    if (editorView) {
      return preserveMarkdownLineEndings(
        originalText,
        editorView.state.sliceDoc(),
      );
    }
    return currentText;
  }

  function markEdited(text: string): void {
    currentText = text;
    dirty = true;
    editSeq += 1;
    host.notifyDirty(docId);
    setStatus("未保存");
    if (view === "document" && mode !== "source") renderPreview();
  }

  function makeEditorState(text: string, editable: boolean): EditorState {
    const sep = detectMarkdownLineEnding(text);
    return EditorState.create({
      doc: text,
      extensions: [
        lineNumbers(),
        history(),
        drawSelection(),
        dropCursor(),
        highlightActiveLine(),
        EditorView.lineWrapping,
        markdown(),
        gotaCodeMirrorTheme,
        syntaxHighlighting(gotaHighlightStyle, { fallback: true }),
        keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
        EditorState.lineSeparator.of(sep),
        markdownHighlightField,
        editableCompartment.of(EditorView.editable.of(editable)),
        EditorView.updateListener.of((update) => {
          if (suppressEditor) return;
          if (update.docChanged) {
            markEdited(update.state.sliceDoc());
          }
          if (update.docChanged || update.selectionSet) {
            scheduleLinkCheck();
          }
        }),
      ],
    });
  }

  function ensureEditor(text: string, editable: boolean): void {
    const state = makeEditorState(text, editable);
    suppressEditor = true;
    try {
      if (!editorView) {
        editorView = new EditorView({ state, parent: sourcePane });
      } else {
        editorView.setState(state);
      }
    } finally {
      suppressEditor = false;
    }
  }

  function insertTextAtSelection(text: string): void {
    if (editorView && view === "document") {
      const tr = editorView.state.replaceSelection(text);
      editorView.dispatch(tr);
      return;
    }
    currentText += text;
    dirty = true;
    editSeq += 1;
    host.notifyDirty(docId);
    setStatus("未保存");
    renderPreview();
  }

  function renderPreview(): void {
    previewPane.innerHTML = "";
    previewPane.appendChild(
      renderMarkdownPreview(doc, currentText, {
        onOpenDocument: (id, anchor) => {
          void Promise.resolve(host.openDocument(id, anchor)).catch(() => {
            // Host bridge may be unavailable in standalone preview.
          });
        },
      }),
    );
  }

  function resolveConflictTexts(): ConflictTexts | null {
    if (conflictPayload) {
      if (conflictPayload.kind !== "content") return null;
      const md = conflictPayload.markdown;
      if (!md) return null;
      if (md.local_text_available === false || md.remote_text_available === false) {
        return null;
      }
      return {
        left: typeof md.local_text === "string" ? md.local_text : "",
        right: typeof md.remote_text === "string" ? md.remote_text : "",
      };
    }
    if (proposalPayload) {
      if (proposalPayload.kind !== "text") return null;
      const left =
        typeof proposalPayload.local_text === "string"
          ? proposalPayload.local_text
          : "";
      const right =
        typeof proposalPayload.target_text === "string"
          ? proposalPayload.target_text
          : "";
      return { left, right };
    }
    return null;
  }

  function initConflictState(): void {
    mergeDecisions = {};
    manualMergedText = null;
    conflictError = "";
    const texts = resolveConflictTexts();
    if (!texts) {
      currentMergedText = "";
      if (conflictPayload && conflictPayload.kind !== "content") {
        conflictError = "仅内容冲突支持文本 Diff 合并";
      } else if (proposalPayload && proposalPayload.kind !== "text") {
        conflictError = "仅 Markdown 文本提案支持 Diff 合并";
      } else if (conflictPayload) {
        conflictError = "无法加载 Markdown 冲突文本";
      } else if (proposalPayload) {
        conflictError = "无法加载 Markdown 提案文本";
      }
      return;
    }
    conflictDefaultChoice = conflictPayload
      ? "left"
      : proposalPayload?.stale
        ? "left"
        : "right";
    currentMergedText = mergeMarkdownText(texts.left, texts.right, {}, {
      defaultChoice: conflictDefaultChoice,
    });
  }

  function getMergedText(): string {
    return manualMergedText !== null ? manualMergedText : currentMergedText;
  }

  function recomputeMergedText(): void {
    const texts = resolveConflictTexts();
    if (!texts) return;
    manualMergedText = null;
    currentMergedText = mergeMarkdownText(texts.left, texts.right, mergeDecisions, {
      defaultChoice: conflictDefaultChoice,
    });
  }

  function renderConflictPane(): void {
    conflictPane.innerHTML = "";
    if (view !== "conflict") return;
    const kind = conflictPayload ? "conflict" : proposalPayload ? "proposal" : "";
    const wrapper = element(doc, "div", "gota-markdown-diff");
    wrapper.setAttribute("data-testid", "markdown-diff-view");
    wrapper.setAttribute("data-diff-kind", kind);
    conflictPane.appendChild(wrapper);

    const header = element(doc, "div", "gota-markdown-diff-header");
    const leftLabel = conflictPayload
      ? conflictPayload.local_label || "本地 (Local)"
      : proposalPayload?.local_label || "当前本地 (Local)";
    const rightLabel = conflictPayload
      ? conflictPayload.remote_label || "远端 (Remote)"
      : proposalPayload?.target_label || "提案目标 (Proposal)";
    header.append(
      element(doc, "span", "gota-markdown-diff-label", `左侧: ${leftLabel}`),
      element(doc, "span", "gota-markdown-diff-label", `右侧: ${rightLabel}`),
    );
    wrapper.appendChild(header);

    if (proposalPayload?.stale) {
      const stale = element(
        doc,
        "p",
        "gota-markdown-diff-stale",
        "提案基于旧修订 (base_rev ≠ 当前 rev)，已进入文本 Diff 合并，不会盲目覆盖当前内容。",
      );
      stale.setAttribute("data-testid", "markdown-proposal-stale");
      wrapper.appendChild(stale);
    }

    if (conflictError) {
      const notice = element(doc, "p", "gota-markdown-diff-unavailable", conflictError);
      notice.setAttribute("data-testid", "markdown-diff-unavailable");
      wrapper.appendChild(notice);
      return;
    }
    const texts = resolveConflictTexts();
    if (!texts) return;
    const diff = computeMarkdownDiff(texts.left, texts.right);

    if (diff.hunks.length === 0) {
      const same = element(doc, "p", "gota-markdown-diff-same", "两侧文本一致");
      wrapper.appendChild(same);
    }

    const hunksEl = element(doc, "div", "gota-markdown-diff-hunks");
    for (const hunk of diff.hunks) {
      const hunkEl = element(doc, "div", "gota-markdown-diff-hunk");
      hunkEl.setAttribute("data-hunk", hunk.id);
      const heading = element(
        doc,
        "div",
        "gota-markdown-diff-hunk-head",
        `@@ -${hunk.leftStart} +${hunk.rightStart} @@`,
      );
      hunkEl.appendChild(heading);

      const columns = element(doc, "div", "gota-markdown-diff-columns");
      const leftCol = element(doc, "pre", "gota-markdown-diff-side is-left");
      leftCol.textContent = hunk.leftLines.map((l) => `- ${l}`).join("\n");
      const rightCol = element(doc, "pre", "gota-markdown-diff-side is-right");
      rightCol.textContent = hunk.rightLines.map((l) => `+ ${l}`).join("\n");
      columns.append(leftCol, rightCol);
      hunkEl.appendChild(columns);

      const actions = element(doc, "div", "gota-markdown-diff-actions");
      const chosen = mergeDecisions[hunk.id] ?? conflictDefaultChoice;
      const choices: Array<[MarkdownMergeChoice, string]> = conflictPayload
        ? [
            ["left", "采用本地"],
            ["right", "采用远端"],
            ["both", "合并两者"],
          ]
        : [
            ["left", "保留当前"],
            ["right", "采用提案"],
            ["both", "合并两者"],
          ];
      for (const [choice, label] of choices) {
        const btn = element(doc, "button", "gota-markdown-diff-btn", label);
        btn.type = "button";
        btn.setAttribute("data-testid", "markdown-merge-pick");
        btn.setAttribute("data-choice", choice);
        btn.setAttribute("data-hunk", hunk.id);
        if (chosen === choice) btn.classList.add("is-selected");
        btn.addEventListener("click", () => {
          mergeDecisions = { ...mergeDecisions, [hunk.id]: choice };
          recomputeMergedText();
          renderConflictPane();
        });
        actions.appendChild(btn);
      }
      hunkEl.appendChild(actions);
      hunksEl.appendChild(hunkEl);
    }
    wrapper.appendChild(hunksEl);

    const mergedWrap = element(doc, "div", "gota-markdown-diff-merged");
    const mergedLabel = element(doc, "label", "gota-markdown-diff-merged-label", "合并结果");
    const textarea = element(doc, "textarea", "gota-markdown-diff-textarea");
    textarea.setAttribute("data-testid", "markdown-merged-text");
    textarea.value = getMergedText();
    textarea.addEventListener("input", () => {
      manualMergedText = textarea.value;
      currentMergedText = textarea.value;
    });
    mergedWrap.append(mergedLabel, textarea);
    wrapper.appendChild(mergedWrap);
  }

  function renderChrome(): void {
    root.setAttribute("data-view", view);
    root.setAttribute("data-mode", mode);
    titleEl.textContent = title || "Markdown";
    metaEl.textContent = filename ? `Markdown · ${filename}` : "Markdown";
    for (const [btn, value] of [
      [sourceBtn, "source"],
      [splitBtn, "split"],
      [readBtn, "read"],
    ] as const) {
      btn.classList.toggle("is-active", mode === value);
      btn.setAttribute("aria-pressed", mode === value ? "true" : "false");
    }
    modeGroup.style.display = view === "conflict" ? "none" : "flex";
    convertBtn.textContent = convertButtonLabel();
    convertBtn.style.display = view === "conflict" || !docId ? "none" : "inline-flex";
    convertBtn.disabled = converting || !docId;
    statusEl.textContent = statusMessage || (dirty ? "未保存" : "已保存");
    statusEl.classList.toggle("is-error", statusIsError);
    const inConflict = view === "conflict";
    sourcePane.style.display = inConflict || mode === "read" ? "none" : "block";
    previewPane.style.display = inConflict || mode === "source" ? "none" : "block";
    conflictPane.style.display = inConflict ? "block" : "none";
    body.setAttribute("data-mode", mode);
  }

  function renderAll(): void {
    renderChrome();
    if (view === "conflict") {
      renderConflictPane();
      return;
    }
    renderPreview();
  }

  function closeLinkPicker(): void {
    if (!linkPickerOpen && linkPickerEl.style.display === "none") return;
    linkPickerOpen = false;
    linkSearchSeq += 1;
    linkPickerResults = [];
    linkPickerQuery = "";
    linkPickerLoading = false;
    linkPickerError = "";
    linkPickerEl.style.display = "none";
    linkPickerEl.innerHTML = "";
  }

  function renderLinkPicker(): void {
    if (!linkPickerOpen) {
      linkPickerEl.style.display = "none";
      linkPickerEl.innerHTML = "";
      return;
    }
    linkPickerEl.style.display = "block";
    linkPickerEl.innerHTML = "";
    const header = element(
      doc,
      "div",
      "gota-markdown-link-picker-header",
      linkPickerQuery ? `[[${linkPickerQuery}` : "[[ 链接文档",
    );
    linkPickerEl.appendChild(header);
    if (linkPickerLoading) {
      linkPickerEl.appendChild(
        element(doc, "div", "gota-markdown-link-picker-status", "搜索中…"),
      );
      return;
    }
    if (linkPickerError) {
      linkPickerEl.appendChild(
        element(doc, "div", "gota-markdown-link-picker-error", linkPickerError),
      );
      return;
    }
    if (linkPickerResults.length === 0) {
      linkPickerEl.appendChild(
        element(doc, "div", "gota-markdown-link-picker-status", "无匹配文档"),
      );
      return;
    }
    linkPickerResults.forEach((result, index) => {
      const option = element(doc, "button", "gota-markdown-link-option");
      option.type = "button";
      option.setAttribute("data-testid", "markdown-link-option");
      option.setAttribute("data-doc-id", result.doc_id);
      if (result.block_id || result.anchor) {
        option.setAttribute(
          "data-anchor",
          result.block_id?.trim() || result.anchor?.trim() || "",
        );
      }
      if (index === linkPickerSelected) option.classList.add("is-selected");
      const titleText = result.title || result.doc_id;
      const snippet = result.plain_snippet || "";
      option.append(
        element(doc, "span", "gota-markdown-link-option-title", titleText),
        element(doc, "span", "gota-markdown-link-option-snippet", snippet),
      );
      option.addEventListener("click", () => selectLinkResult(index));
      linkPickerEl.appendChild(option);
    });
  }

  async function searchLinkPicker(query: string): Promise<void> {
    const seq = ++linkSearchSeq;
    linkPickerLoading = true;
    linkPickerError = "";
    renderLinkPicker();
    try {
      const results = await host.searchDocuments(query, 10);
      if (seq !== linkSearchSeq || !linkPickerOpen) return;
      linkPickerResults = Array.isArray(results) ? results : [];
      linkPickerSelected = 0;
      linkPickerLoading = false;
      renderLinkPicker();
    } catch (err) {
      if (seq !== linkSearchSeq || !linkPickerOpen) return;
      linkPickerLoading = false;
      linkPickerError = err instanceof Error ? err.message : String(err);
      renderLinkPicker();
    }
  }

  function checkLinkTrigger(): void {
    if (view !== "document" || mode === "read" || !editorView) {
      closeLinkPicker();
      return;
    }
    const state = editorView.state;
    const head = state.selection.main.head;
    const before = state.sliceDoc(0, head);
    const trigger = findMarkdownDoubleBracketTrigger(before);
    if (!trigger) {
      closeLinkPicker();
      return;
    }
    if (!linkPickerOpen || linkPickerStart !== trigger.start) {
      linkPickerOpen = true;
      linkPickerStart = trigger.start;
      linkPickerQuery = trigger.query;
      linkPickerResults = [];
      linkPickerSelected = 0;
      linkPickerError = "";
      renderLinkPicker();
      void searchLinkPicker(trigger.query);
      return;
    }
    if (linkPickerQuery !== trigger.query) {
      linkPickerQuery = trigger.query;
      renderLinkPicker();
      void searchLinkPicker(trigger.query);
    }
  }

  function scheduleLinkCheck(): void {
    if (linkCheckTimer !== null) clearTimeout(linkCheckTimer);
    linkCheckTimer = setTimeout(() => {
      linkCheckTimer = null;
      checkLinkTrigger();
    }, 0);
  }

  function selectLinkResult(index: number): void {
    const result = linkPickerResults[index];
    if (!result || !editorView) return;
    const head = editorView.state.selection.main.head;
    const anchor =
      result.block_id?.trim() || result.anchor?.trim() || undefined;
    const replacement = formatMarkdownDocumentLink({
      docId: result.doc_id,
      title: result.title || result.doc_id,
      anchor,
    });
    const start = linkPickerStart;
    closeLinkPicker();
    if (!replacement) return;
    editorView.dispatch({
      changes: { from: start, to: head, insert: replacement },
      selection: { anchor: start + replacement.length },
    });
  }

  async function uploadAndInsertImages(files: File[]): Promise<void> {
    const images = files.filter(isImageFileLike);
    if (images.length === 0) return;
    setStatus("上传图片…");
    for (const file of images) {
      try {
        const uploaded = await host.uploadAsset(file);
        if (!uploaded || !isValidSha256AssetId(uploaded.assetId)) {
          throw new Error("宿主返回了无效的 assetId");
        }
        const md = markdownImageMarkdown(
          file.name || "image",
          uploaded.assetId,
        );
        insertTextAtSelection(md);
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        setStatus(`图片上传失败: ${message}`, true);
        return;
      }
    }
    setStatus(dirty ? "未保存" : "已保存");
  }

  function pastedImageFiles(ev: ClipboardEvent): File[] {
    const files: File[] = [];
    const dt = ev.clipboardData;
    if (!dt) return files;
    try {
      for (const file of Array.from(dt.files ?? [])) {
        if (isImageFileLike(file)) files.push(file);
      }
    } catch {
      // ignore
    }
    if (files.length === 0) {
      try {
        for (const item of Array.from(dt.items ?? [])) {
          if (item.kind === "file" && item.type.startsWith("image/")) {
            const file = item.getAsFile();
            if (file) files.push(file);
          }
        }
      } catch {
        // ignore
      }
    }
    return files;
  }

  function droppedImageFiles(ev: DragEvent): File[] {
    const files: File[] = [];
    try {
      for (const file of Array.from(ev.dataTransfer?.files ?? [])) {
        if (isImageFileLike(file)) files.push(file);
      }
    } catch {
      // ignore
    }
    return files;
  }

  function scrollToAnchor(anchor: string): boolean {
    const normalized = anchor.trim().replace(/^#/, "");
    const match = /^sec_(\d+)$/.exec(normalized);
    if (!match) return false;
    const sections = parseMarkdownSections(currentText);
    const section = sections.find(
      (s) => s.anchor === normalized || s.index === Number(match[1]),
    );
    if (!section) return false;
    if (view === "document" && mode !== "read" && editorView) {
      const docLines = editorView.state.doc.lines;
      const startLine = Math.max(1, Math.min(section.startLine, docLines));
      const endLine = Math.max(startLine, Math.min(section.endLine, docLines));
      const decos = [];
      for (let lineNo = startLine; lineNo <= endLine; lineNo++) {
        decos.push(
          Decoration.line({ class: "gota-markdown-line-highlight" }).range(
            editorView.state.doc.line(lineNo).from,
          ),
        );
      }
      editorView.dispatch({
        effects: setMarkdownHighlight.of(Decoration.set(decos, true)),
        selection: {
          anchor: editorView.state.doc.line(startLine).from,
        },
        scrollIntoView: true,
      });
      if (highlightTimer !== null) clearTimeout(highlightTimer);
      highlightTimer = setTimeout(() => {
        highlightTimer = null;
        if (editorView) {
          editorView.dispatch({ effects: setMarkdownHighlight.of(null) });
        }
      }, 1600);
    }
    if (view === "document" && mode !== "source") {
      const anchorEl = previewPane.querySelector(
        `[data-anchor="${section.anchor}"]`,
      ) as HTMLElement | null;
      if (anchorEl) {
        anchorEl.classList.add("gota-markdown-anchor-highlight");
        try {
          anchorEl.scrollIntoView({ block: "center" });
        } catch {
          // happy-dom may not implement scrollIntoView.
        }
        if (highlightTimer !== null) clearTimeout(highlightTimer);
        highlightTimer = setTimeout(() => {
          highlightTimer = null;
          anchorEl.classList.remove("gota-markdown-anchor-highlight");
        }, 1600);
      }
    }
    return true;
  }

  async function resolveDocumentText(next: ActiveNodePayload): Promise<string> {
    const inline = next.markdown_text;
    if (typeof inline === "string") return inline;
    if (next.object_url) {
      try {
        const fetchFn = (globalThis as { fetch?: typeof fetch }).fetch;
        if (typeof fetchFn === "function") {
          const res = await fetchFn(next.object_url);
          if (res && res.ok) return await res.text();
        }
      } catch {
        // Fall through to the host bridge.
      }
    }
    if (next.doc_id) {
      try {
        const text = await host.bridgeCall<string>(
          "HostBridge.ReadMarkdownText",
          next.doc_id,
        );
        if (typeof text === "string") return text;
      } catch {
        // Host bridge unavailable in standalone preview.
      }
    }
    return "";
  }

  function applyMeta(next: ActiveNodePayload): void {
    docId = next.doc_id || "";
    title = next.title || "";
    filename = next.filename || "";
    docType = next.doc_type || "markdown";
    rev = Number.isFinite(next.rev) ? next.rev : 0;
    root.setAttribute("data-doc-id", docId);
  }

  function applyConflictPayloads(
    conflict: ConflictMergePayload | null,
    proposal: ProposalMergePayload | null,
  ): void {
    conflictPayload = conflict;
    proposalPayload = conflict ? null : proposal;
    view = "conflict";
    initConflictState();
    renderChrome();
    renderConflictPane();
  }

  async function applyPayload(
    next: ActiveNodePayload,
    options: { hotRefresh?: boolean } = {},
  ): Promise<void> {
    const seq = ++loadSeq;
    applyMeta(next);
    if (next.conflict_merge || next.proposal_merge) {
      applyConflictPayloads(
        next.conflict_merge ?? null,
        next.proposal_merge ?? null,
      );
      return;
    }
    if (isConflictViewMode(next.view_mode)) {
      conflictPayload = null;
      proposalPayload = null;
      view = "conflict";
      conflictError = "无合并数据";
      currentMergedText = "";
      renderChrome();
      renderConflictPane();
      return;
    }
    conflictPayload = null;
    proposalPayload = null;
    view = "document";
    conflictError = "";
    const restoredMode = normalizeMarkdownMode(next.view_state?.mode);
    if (restoredMode) {
      mode = restoredMode;
    } else if (!options.hotRefresh) {
      mode = "split";
    }
    let text = "";
    const inline = next.markdown_text;
    if (typeof inline === "string") {
      text = inline;
    } else {
      text = await resolveDocumentText(next);
      if (seq !== loadSeq) return;
    }
    originalText = text;
    currentText = text;
    dirty = false;
    editSeq = 0;
    ensureEditor(text, mode !== "read");
    renderAll();
    setStatus("已保存");
    const targetScrollRaw =
      next.view_state?.scrollTop ?? next.scroll_top ?? 0;
    const targetScroll =
      typeof targetScrollRaw === "number" && Number.isFinite(targetScrollRaw)
        ? targetScrollRaw
        : 0;
    if (!options.hotRefresh) {
      scrollTop = targetScroll;
      host.setScrollTop?.(targetScroll);
      if (scrollRestoreTimer !== null) clearTimeout(scrollRestoreTimer);
      scrollRestoreTimer = setTimeout(() => {
        scrollRestoreTimer = null;
        host.setScrollTop?.(targetScroll);
      }, 0);
    }
    if (next.anchor && !options.hotRefresh) {
      const anchor = next.anchor;
      if (anchorTimer !== null) clearTimeout(anchorTimer);
      anchorTimer = setTimeout(() => {
        anchorTimer = null;
        scrollToAnchor(anchor);
      }, 0);
      scrollToAnchor(anchor);
    }
  }

  function setMode(nextMode: MarkdownViewMode): void {
    if (mode === nextMode) return;
    mode = nextMode;
    if (editorView) {
      editorView.dispatch({
        effects: editableCompartment.reconfigure(
          EditorView.editable.of(mode !== "read"),
        ),
      });
    }
    renderChrome();
    if (view === "document") renderPreview();
    if (docId) {
      void Promise.resolve(
        host.bridgeCall("HostBridge.UpdateTabViewState", docId, getViewState()),
      ).catch(() => {
        // Host bridge unavailable in standalone preview.
      });
    }
  }

  function getViewState(): Record<string, unknown> {
    return {
      scrollTop: currentScrollTop(),
      mode,
    };
  }

  function buildConflictResult(): Record<string, unknown> | null {
    if (!conflictPayload) return null;
    return {
      conflict_id: conflictPayload.conflict_id,
      decisions: { ...mergeDecisions },
      merged_kdoc: null,
      merged_text: getMergedText(),
      error: conflictError,
    };
  }

  function buildProposalResult(): Record<string, unknown> | null {
    if (!proposalPayload) return null;
    return {
      proposal_id: proposalPayload.proposal_id,
      decisions: { ...mergeDecisions },
      merged_kdoc: null,
      merged_text: getMergedText(),
      error: conflictError,
    };
  }

  const onRootKeyDown = (ev: KeyboardEvent) => {
    if (linkPickerOpen) {
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        closeLinkPicker();
        return;
      }
      if (ev.key === "ArrowDown") {
        ev.preventDefault();
        ev.stopPropagation();
        if (linkPickerResults.length > 0) {
          linkPickerSelected = Math.min(
            linkPickerResults.length - 1,
            linkPickerSelected + 1,
          );
          renderLinkPicker();
        }
        return;
      }
      if (ev.key === "ArrowUp") {
        ev.preventDefault();
        ev.stopPropagation();
        if (linkPickerResults.length > 0) {
          linkPickerSelected = Math.max(0, linkPickerSelected - 1);
          renderLinkPicker();
        }
        return;
      }
      if (ev.key === "Enter") {
        ev.preventDefault();
        ev.stopPropagation();
        selectLinkResult(linkPickerSelected);
        return;
      }
    }
    const shortcut = detectMarkdownHostShortcut(ev);
    if (shortcut) {
      ev.preventDefault();
      ev.stopPropagation();
      const win = (globalThis as { window?: { __gotaLastHostShortcut?: string } })
        .window;
      if (win) win.__gotaLastHostShortcut = shortcut;
      host.emitHostShortcut?.(shortcut, ev);
    }
  };

  const onPaste = (ev: ClipboardEvent) => {
    const files = pastedImageFiles(ev);
    if (files.length === 0) return;
    ev.preventDefault();
    ev.stopPropagation();
    void uploadAndInsertImages(files);
  };

  const onDrop = (ev: DragEvent) => {
    const files = droppedImageFiles(ev);
    if (files.length === 0) return;
    ev.preventDefault();
    ev.stopPropagation();
    void uploadAndInsertImages(files);
  };

  const onDragOver = (ev: DragEvent) => {
    const types = Array.from(ev.dataTransfer?.types ?? []);
    if (types.includes("Files")) ev.preventDefault();
  };

  root.addEventListener("keydown", onRootKeyDown, true);
  root.addEventListener("paste", onPaste, true);
  root.addEventListener("drop", onDrop, true);
  root.addEventListener("dragover", onDragOver, true);

  sourceBtn.addEventListener("click", () => setMode("source"));
  splitBtn.addEventListener("click", () => setMode("split"));
  readBtn.addEventListener("click", () => setMode("read"));
  convertBtn.addEventListener("click", () => {
    void convertToKDoc();
  });

  const instance: DocumentPluginInstanceWithHooks = {
    async load(next: ActiveNodePayload) {
      await applyPayload(next);
    },
    probeDirty(): PluginDirtySnapshot {
      return {
        doc_id: docId,
        doc_type: docType || "markdown",
        dirty,
        edit_seq: editSeq,
        scroll_top: currentScrollTop(),
        view_state: getViewState(),
        rev,
        dirty_payload: dirty
          ? { kind: "markdown_text", markdown_text: getEditorText() }
          : null,
      };
    },
    async flush(): Promise<PluginDirtyPayload | null> {
      if (!dirty) return null;
      return {
        kind: "markdown_text",
        markdown_text: getEditorText(),
      };
    },
    ackSaved(ack: SaveAckPayload) {
      if (!ack || (ack.doc_id && ack.doc_id !== docId)) return;
      if (Number.isFinite(ack.rev)) rev = ack.rev;
      if (ack.edit_seq >= editSeq) {
        dirty = false;
        setStatus("已保存");
        renderChrome();
      } else {
        dirty = true;
        host.notifyDirty(docId);
      }
    },
    getViewState,
    applyHostPreferences(prefs) {
      if (prefs?.locale) {
        currentLocale = prefs.locale;
      }
      renderChrome();
      if (view === "document" && mode !== "source") renderPreview();
    },
    scrollToAnchor,
    async renderConflict(next) {
      const nested = next.payload as
        | {
            conflict_merge?: ConflictMergePayload | null;
            proposal_merge?: ProposalMergePayload | null;
          }
        | undefined;
      const conflict = next.conflict_merge ?? nested?.conflict_merge ?? null;
      const proposal = next.proposal_merge ?? nested?.proposal_merge ?? null;
      if (!conflict && !proposal) return;
      applyConflictPayloads(conflict, proposal);
    },
    getConflictResult() {
      return (buildConflictResult() ?? buildProposalResult()) as never;
    },
    handleHostDrop(files: File[], ev: DragEvent) {
      if (files.length === 0 || !files.every(isImageFileLike)) return false;
      ev.preventDefault();
      ev.stopPropagation();
      void uploadAndInsertImages(files);
      return true;
    },
    applyHostDocument(next: ActiveNodePayload) {
      if (!next || !next.doc_id) {
        instance.clearDocument?.();
        return false;
      }
      void applyPayload(next, { hotRefresh: next.replace != null });
      return true;
    },
    refreshHostDocument(next: ActiveNodePayload) {
      if (!next || !next.doc_id) return false;
      if (docId && next.doc_id !== docId) return false;
      if (dirty) return false;
      void applyPayload(next, { hotRefresh: true });
      return true;
    },
    clearDocument() {
      loadSeq += 1;
      docId = "";
      title = "";
      filename = "";
      currentText = "";
      originalText = "";
      dirty = false;
      editSeq = 0;
      conflictPayload = null;
      proposalPayload = null;
      view = "document";
      conflictError = "";
      closeLinkPicker();
      renderChrome();
      editorView?.destroy();
      editorView = null;
      sourcePane.innerHTML = "";
      previewPane.innerHTML = "";
      conflictPane.innerHTML = "";
    },
    getConflictMergeResult() {
      return buildConflictResult() as never;
    },
    getProposalMergeResult() {
      return buildProposalResult() as never;
    },
    getConflictMergePayload() {
      return conflictPayload;
    },
    getProposalMergePayload() {
      return proposalPayload;
    },
    getConflictMergeDecisions() {
      return { ...mergeDecisions } as never;
    },
    getProposalMergeDecisions() {
      return { ...mergeDecisions } as never;
    },
    handleMergeDecisionChange(decisions, change) {
      const next = { ...decisions } as Record<string, string>;
      if (change && change.anchorId && change.choice) {
        next[change.anchorId] = change.choice;
      }
      mergeDecisions = next;
      recomputeMergedText();
      renderConflictPane();
    },
    handleProposalMergeDecisionChange(decisions, change) {
      const next = { ...decisions } as Record<string, string>;
      if (change && change.anchorId && change.choice) {
        next[change.anchorId] = change.choice;
      }
      mergeDecisions = next;
      recomputeMergedText();
      renderConflictPane();
    },
    isDirty() {
      return dirty;
    },
    getActiveDocId() {
      return docId;
    },
    updateTitle(nextTitle: string) {
      title = nextTitle;
      renderChrome();
    },
    unmount() {
      loadSeq += 1;
      if (linkCheckTimer !== null) clearTimeout(linkCheckTimer);
      if (highlightTimer !== null) clearTimeout(highlightTimer);
      if (scrollRestoreTimer !== null) clearTimeout(scrollRestoreTimer);
      if (anchorTimer !== null) clearTimeout(anchorTimer);
      root.removeEventListener("keydown", onRootKeyDown, true);
      root.removeEventListener("paste", onPaste, true);
      root.removeEventListener("drop", onDrop, true);
      root.removeEventListener("dragover", onDragOver, true);
      editorView?.destroy();
      editorView = null;
      root.remove();
    },
  };
  return instance;
}

export const markdownPlugin: DocumentPlugin = {
  id: "markdown",
  match: (node: ActiveNodeDescriptor) =>
    (node.doc_type ?? "").trim().toLowerCase() === "markdown",
  capabilities: {
    editable: true,
    supportsConflictMerge: true,
    supportsAnchorJump: true,
  },
  async mount(container, host) {
    return mountMarkdownPlugin(container, host);
  },
};

export { computeMarkdownDiff, mergeMarkdownText };
