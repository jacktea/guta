import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { Window } from "happy-dom";
import { mountMarkdownPlugin } from "../src/plugins/markdownPlugin.ts";
import type {
  ActiveNodePayload,
  PluginHostContext,
} from "../src/plugins/types.ts";
import {
  computeMarkdownDiff,
  detectMarkdownLineEnding,
  mergeMarkdownText,
} from "../src/markdownDiff.ts";
import {
  detectMarkdownHostShortcut,
  findMarkdownDoubleBracketTrigger,
  formatMarkdownDocumentLink,
  insertMarkdownDocumentLink,
  isImageFileLike,
  markdownImageMarkdown,
  preserveMarkdownLineEndings,
} from "../src/markdownEditing.ts";
import {
  isSafeMarkdownExternalLink,
  parseMarkdownDocLink,
  parseMarkdownSections,
  renderMarkdownPreview,
  resolveMarkdownImageSrc,
} from "../src/markdownPreview.ts";

let win: Window;

before(() => {
  win = new Window({ url: "mygo://localhost/" });
  for (const key of [
    "window",
    "document",
    "navigator",
    "HTMLElement",
    "Element",
    "Node",
    "Text",
    "DocumentFragment",
    "Event",
    "CustomEvent",
    "DragEvent",
    "KeyboardEvent",
    "MouseEvent",
    "MutationObserver",
    "ResizeObserver",
    "getComputedStyle",
    "DOMParser",
    "Range",
    "Selection",
    "requestAnimationFrame",
    "cancelAnimationFrame",
    "File",
    "Blob",
    "FileReader",
  ] as const) {
    const val =
      key === "window" ? win : (win as unknown as Record<string, unknown>)[key];
    if (val !== undefined) {
      Object.defineProperty(globalThis, key, {
        configurable: true,
        writable: true,
        value:
          typeof val === "function" && !/^[A-Z]/.test(key)
            ? val.bind(win)
            : val,
      });
    }
  }
});

after(() => {
  win.document.body.innerHTML = "";
});

const SHA_A = "a".repeat(64);
const SHA_B = "b".repeat(64);

function makeHost(overrides: Partial<PluginHostContext> = {}) {
  const state = {
    scrollTop: 0,
    notified: [] as string[],
    shortcuts: [] as string[],
    opened: [] as Array<{ docId: string; anchor?: string }>,
    searched: [] as string[],
    uploaded: [] as File[],
    nextAssetId: SHA_A,
  };
  const host: PluginHostContext = {
    locale: "zh-CN",
    themeMode: "system",
    shortcuts: ["Mod-p", "Mod-s", "Mod-w", "Mod-t", "Mod-Shift-f"],
    bridgeCall: async <T = unknown>() => null as T,
    resolveAssetUrl: (sha: string) => `mygo://asset/${sha.toLowerCase()}`,
    uploadAsset: async (file: File) => {
      state.uploaded.push(file);
      return { assetId: state.nextAssetId, mediaType: "image/png" };
    },
    searchDocuments: async (query: string) => {
      state.searched.push(query);
      return [
        {
          doc_id: "doc_target",
          title: "目标文档",
          match_type: "title",
          plain_snippet: "目标文档",
        },
        {
          doc_id: "doc_target",
          title: "目标章节",
          match_type: "block",
          block_id: "sec_2",
          plain_snippet: "章节内容",
        },
      ];
    },
    openDocument: async (docId: string, anchor?: string) => {
      state.opened.push({ docId, anchor });
    },
    notifyDirty: (docId: string) => {
      state.notified.push(docId);
    },
    emitHostShortcut: (shortcut: string) => {
      state.shortcuts.push(shortcut);
    },
    getScrollTop: () => state.scrollTop,
    setScrollTop: (top: number) => {
      state.scrollTop = top;
    },
    ...overrides,
  };
  return { host, state };
}

function createContainer(): HTMLElement {
  const el = win.document.createElement("div");
  win.document.body.appendChild(el);
  return el as unknown as HTMLElement;
}

function markdownPayload(
  overrides: Partial<ActiveNodePayload> = {},
): ActiveNodePayload {
  return {
    has_document: true,
    tab_id: "tab_md",
    doc_id: "doc_md",
    title: "Notes",
    doc_type: "markdown",
    mime_type: "text/markdown",
    filename: "notes.md",
    object_id: SHA_B,
    object_url: `mygo://asset/${SHA_B}`,
    object_ready: true,
    view_mode: "view",
    scroll_top: 0,
    rev: 1,
    content_hash: `sha256:${SHA_B}`,
    markdown_text: "# Notes\n\nHello **world**\n\n![pic](kdoc://asset/" + SHA_A + ")\n",
    ...overrides,
  };
}

test("markdown preview parser mirrors sec_<n> sections and escapes unsafe content", () => {
  const content =
    "---\ntitle: Notes\n---\n\n# One\n\nBody\n\n```md\n# not a heading\n```\n\n## Two\n\n![ok](kdoc://asset/" +
    SHA_A +
    ")\n![bad](javascript:alert(1))\n![data](data:image/png;base64,AAAA)\n![http](http://example.com/a.png)\n[doc](kdoc://doc/doc_target#sec_2)\n[badlink](javascript:alert(1))\n<script>alert(1)</script>\n";
  const sections = parseMarkdownSections(content);
  assert.equal(sections.length, 3);
  assert.deepEqual(
    sections.map((s) => [s.anchor, s.heading, s.startLine]),
    [
      ["sec_1", "", 1],
      ["sec_2", "One", 5],
      ["sec_3", "Two", 13],
    ],
  );
  const opened: Array<{ docId?: string; anchor?: string }> = [];
  const root = renderMarkdownPreview(win.document as unknown as Document, content, {
    onOpenDocument: (docId, anchor) => opened.push({ docId, anchor }),
  });
  const h1 = root.querySelector("h1");
  assert.ok(h1);
  assert.equal(h1!.getAttribute("data-anchor"), "sec_2");
  const pre = root.querySelector("pre.gota-md-code-block");
  assert.ok(pre);
  assert.ok(pre!.textContent?.includes("# not a heading"));
  assert.equal(root.querySelectorAll("h1").length, 1);
  assert.equal(root.querySelectorAll("h2").length, 1);
  const images = root.querySelectorAll("img");
  assert.equal(images.length, 1);
  assert.equal(images[0].getAttribute("src"), `mygo://asset/${SHA_A}`);
  assert.equal(root.querySelectorAll(".gota-md-blocked-image").length, 3);
  assert.equal(root.querySelectorAll(".gota-md-blocked-link").length, 1);
  assert.equal(root.querySelector("script"), null);
  const docLink = root.querySelector("a.gota-md-doc-link") as HTMLElement | null;
  assert.ok(docLink);
  assert.equal(docLink!.getAttribute("data-kdoc-doc-id"), "doc_target");
  assert.equal(docLink!.getAttribute("data-kdoc-anchor"), "sec_2");
  const rootLink = root.querySelector("a.gota-md-doc-link") as HTMLElement;
  rootLink.dispatchEvent(new win.Event("click", { bubbles: true, cancelable: true }) as unknown as Event);
  assert.deepEqual(opened, [{ docId: "doc_target", anchor: "sec_2" }]);

  assert.equal(resolveMarkdownImageSrc(`kdoc://asset/${SHA_A}`), `mygo://asset/${SHA_A}`);
  assert.equal(resolveMarkdownImageSrc(`mygo://asset/${SHA_A}`), `mygo://asset/${SHA_A}`);
  assert.equal(resolveMarkdownImageSrc("javascript:alert(1)"), null);
  assert.equal(resolveMarkdownImageSrc("data:image/png;base64,AAAA"), null);
  assert.equal(resolveMarkdownImageSrc("https://example.com/a.png"), null);
  assert.equal(resolveMarkdownImageSrc("file:///etc/passwd"), null);
  assert.deepEqual(parseMarkdownDocLink("kdoc://doc/doc_target#sec_2"), {
    docId: "doc_target",
    anchor: "sec_2",
  });
  assert.equal(isSafeMarkdownExternalLink("https://example.com"), true);
  assert.equal(isSafeMarkdownExternalLink("mailto:a@example.com"), true);
  assert.equal(isSafeMarkdownExternalLink("javascript:alert(1)"), false);
  assert.equal(isSafeMarkdownExternalLink("data:text/html,hi"), false);
});

test("markdown text diff computes hunks and merges with left/right/both choices", () => {
  const left = "# Notes\r\n\r\nlocal line\r\nshared\r\n";
  const right = "# Notes\n\nremote line\nshared\n";
  const diff = computeMarkdownDiff(left, right);
  assert.equal(diff.hunks.length, 1);
  assert.deepEqual(diff.hunks[0].leftLines, ["local line"]);
  assert.deepEqual(diff.hunks[0].rightLines, ["remote line"]);

  assert.equal(
    mergeMarkdownText(left, right, {}, { defaultChoice: "left" }),
    "# Notes\r\n\r\nlocal line\r\nshared\r\n",
  );
  assert.equal(
    mergeMarkdownText(left, right, {}, { defaultChoice: "right" }),
    "# Notes\r\n\r\nremote line\r\nshared\r\n",
  );
  assert.equal(
    mergeMarkdownText(left, right, { "hunk-0": "both" }),
    "# Notes\r\n\r\nlocal line\r\nremote line\r\nshared\r\n",
  );
  assert.equal(detectMarkdownLineEnding(left), "\r\n");
  assert.equal(detectMarkdownLineEnding("# a\nb"), "\n");

  // No trailing newline stays absent; pure insertion/deletion hunks work.
  assert.equal(mergeMarkdownText("a\nb", "a\nb\nc", {}, { defaultChoice: "right" }), "a\nb\nc");
  assert.equal(mergeMarkdownText("a\nb\nc", "a\nc", {}, { defaultChoice: "right" }), "a\nc");
  assert.equal(mergeMarkdownText("a\nb\nc", "a\nc", {}, { defaultChoice: "left" }), "a\nb\nc");
});

test("markdown editing helpers handle [[ triggers, kdoc links, shortcuts and images", () => {
  assert.deepEqual(findMarkdownDoubleBracketTrigger("see [[目标"), {
    start: 4,
    query: "目标",
  });
  assert.deepEqual(findMarkdownDoubleBracketTrigger("see [["), {
    start: 4,
    query: "",
  });
  assert.equal(findMarkdownDoubleBracketTrigger("see [[done]"), null);
  assert.equal(findMarkdownDoubleBracketTrigger("no trigger"), null);

  assert.equal(
    formatMarkdownDocumentLink({ docId: "doc_target", title: "目标", anchor: "sec_2" }),
    "[目标](kdoc://doc/doc_target#sec_2)",
  );
  const inserted = insertMarkdownDocumentLink(
    "see [[目标 now",
    4,
    8,
    { docId: "doc_target", title: "目标文档" },
  );
  assert.equal(inserted.text, "see [目标文档](kdoc://doc/doc_target) now");
  assert.equal(inserted.cursor, inserted.text.indexOf(" now"));

  assert.equal(
    detectMarkdownHostShortcut({ key: "p", metaKey: true }),
    "Mod-p",
  );
  assert.equal(
    detectMarkdownHostShortcut({ key: "S", ctrlKey: true }),
    "Mod-s",
  );
  assert.equal(
    detectMarkdownHostShortcut({ key: "f", metaKey: true, shiftKey: true }),
    "Mod-Shift-f",
  );
  assert.equal(detectMarkdownHostShortcut({ key: "p", metaKey: true, altKey: true }), null);
  assert.equal(detectMarkdownHostShortcut({ key: "x", metaKey: true }), null);
  assert.equal(isImageFileLike({ name: "a.png", type: "image/png" }), true);
  assert.equal(isImageFileLike({ name: "a.PNG", type: "" }), true);
  assert.equal(isImageFileLike({ name: "a.md", type: "text/markdown" }), false);
  assert.equal(
    markdownImageMarkdown("pic.png", SHA_A),
    `![pic.png](kdoc://asset/${SHA_A})`,
  );
  assert.equal(
    preserveMarkdownLineEndings(
      "# A\r\nline\nend\r\n",
      "# A\nline\nend\n",
    ),
    "# A\r\nline\nend\r\n",
  );
  assert.equal(
    preserveMarkdownLineEndings(
      "# A\r\nline\nend\r\n",
      "# A\nline changed\nend\nnew\n",
    ),
    "# A\r\nline changed\r\nend\r\nnew\r\n",
  );
});

test("markdown plugin mounts CodeMirror, switches modes, restores view state and handles shortcuts", async () => {
  const container = createContainer();
  const { host, state } = makeHost();
  const instance = await mountMarkdownPlugin(container, host);
  try {
    const content = "---\ntitle: N\n---\n\n# One\n\nBody one\n\n## Two\n\nBody two\n";
    await instance.load(
      markdownPayload({
        scroll_top: 140,
        view_state: { mode: "split", scrollTop: 140 },
        anchor: "sec_2",
        markdown_text: content,
      }),
    );
    await new Promise((resolve) => setTimeout(resolve, 10));
    assert.equal(state.scrollTop, 140);
    assert.deepEqual(instance.getViewState(), { scrollTop: 140, mode: "split" });
    assert.ok(container.querySelector(".cm-editor"), "expected CodeMirror editor");
    const preview = container.querySelector("[data-testid='markdown-preview-pane']");
    assert.ok(preview);
    assert.ok(preview!.textContent?.includes("One"));
    const anchorHeading = container.querySelector("[data-anchor='sec_2']");
    assert.ok(anchorHeading);
    assert.ok(
      anchorHeading!.classList.contains("gota-markdown-anchor-highlight") ||
        container.querySelector(".gota-markdown-line-highlight"),
      "expected anchor highlight in preview or editor",
    );

    // Mode toggles hide/show source and preview panes.
    const readBtn = container.querySelector(
      "[data-testid='markdown-mode-read']",
    ) as HTMLElement;
    readBtn.click();
    assert.equal(instance.getViewState().mode, "read");
    const sourcePane = container.querySelector(
      "[data-testid='markdown-source-pane']",
    ) as HTMLElement;
    assert.equal(sourcePane.style.display, "none");
    const sourceBtn = container.querySelector(
      "[data-testid='markdown-mode-source']",
    ) as HTMLElement;
    sourceBtn.click();
    assert.equal(instance.getViewState().mode, "source");
    const previewPane = container.querySelector(
      "[data-testid='markdown-preview-pane']",
    ) as HTMLElement;
    assert.equal(previewPane.style.display, "none");

    // Host shortcut passthrough.
    const root = container.querySelector(".gota-markdown-plugin") as HTMLElement;
    root.dispatchEvent(
      new win.KeyboardEvent("keydown", {
        key: "s",
        metaKey: true,
        bubbles: true,
        cancelable: true,
      }) as unknown as Event,
    );
    root.dispatchEvent(
      new win.KeyboardEvent("keydown", {
        key: "f",
        metaKey: true,
        shiftKey: true,
        bubbles: true,
        cancelable: true,
      }) as unknown as Event,
    );
    assert.deepEqual(state.shortcuts, ["Mod-s", "Mod-Shift-f"]);

    // Scroll anchor lookup returns false for unknown anchors and true for sec_2.
    assert.equal(instance.scrollToAnchor!("sec_99"), false);
    assert.equal(instance.scrollToAnchor!("sec_2"), true);
  } finally {
    instance.unmount();
    container.remove();
  }
});

test("markdown plugin pastes/drops images through host upload without base64 fallback and tracks dirty flush", async () => {
  const container = createContainer();
  const { host, state } = makeHost();
  const instance = await mountMarkdownPlugin(container, host);
  try {
    const content = "# Notes\r\n\nindent\r\n  keep\n\r\n";
    await instance.load(
      markdownPayload({ markdown_text: content }),
    );
    const root = container.querySelector(".gota-markdown-plugin") as HTMLElement;

    const file = new win.File(["fake-png"], "paste.png", {
      type: "image/png",
    }) as unknown as File;
    const pasteEv = new win.Event("paste", {
      bubbles: true,
      cancelable: true,
    }) as unknown as Event & { clipboardData: unknown };
    Object.defineProperty(pasteEv, "clipboardData", {
      value: { files: [file], items: [] },
      configurable: true,
    });
    root.dispatchEvent(pasteEv);
    await new Promise((resolve) => setTimeout(resolve, 10));

    assert.equal(state.uploaded.length, 1);
    const probe = instance.probeDirty();
    assert.equal(probe.dirty, true);
    assert.equal(probe.doc_type, "markdown");
    assert.equal(probe.dirty_payload?.kind, "markdown_text");
    const text = probe.dirty_payload?.markdown_text ?? "";
    assert.ok(text.includes(`![paste.png](kdoc://asset/${SHA_A})`));
    assert.ok(text.includes("# Notes\r\n\nindent\r\n  keep\n\r\n"), "mixed line endings must be preserved");
    assert.ok(text.includes("  keep"), "indentation must be preserved");
    assert.ok(!text.includes("base64"));
    assert.deepEqual(state.notified, ["doc_md"]);
    const flushed = await instance.flush();
    assert.deepEqual(flushed, {
      kind: "markdown_text",
      markdown_text: text,
    });
    instance.ackSaved({
      doc_id: "doc_md",
      edit_seq: probe.edit_seq,
      rev: 2,
      content_hash: "sha256:new",
    });
    assert.equal(instance.probeDirty().dirty, false);

    // Drop routing hook handles image drops and declines non-image files.
    state.nextAssetId = SHA_B;
    const dropFile = new win.File(["img"], "drop.png", {
      type: "image/png",
    }) as unknown as File;
    const dropEv = new win.Event("drop", {
      bubbles: true,
      cancelable: true,
    }) as unknown as Event & { dataTransfer: unknown };
    Object.defineProperty(dropEv, "dataTransfer", {
      value: { files: [dropFile], types: ["Files"] },
      configurable: true,
    });
    assert.equal(
      await instance.handleHostDrop!([dropFile], dropEv as unknown as DragEvent),
      true,
    );
    await new Promise((resolve) => setTimeout(resolve, 10));
    assert.ok(
      (instance.probeDirty().dirty_payload?.markdown_text ?? "").includes(
        `kdoc://asset/${SHA_B}`,
      ),
    );
    const mdFile = new win.File(["# hi"], "note.md", {
      type: "text/markdown",
    }) as unknown as File;
    assert.equal(
      await instance.handleHostDrop!([mdFile], dropEv as unknown as DragEvent),
      false,
    );

    // Upload failure never falls back to base64; it surfaces an error and keeps text unchanged.
    const failingContainer = createContainer();
    const failing = makeHost({
      uploadAsset: async () => {
        throw new Error("host bridge unavailable");
      },
    });
    const failingInstance = await mountMarkdownPlugin(failingContainer, failing.host);
    try {
      await failingInstance.load(
        markdownPayload({ markdown_text: "# Base\n" }),
      );
      const failFile = new win.File(["img"], "fail.png", {
        type: "image/png",
      }) as unknown as File;
      const failRoot = failingContainer.querySelector(
        ".gota-markdown-plugin",
      ) as HTMLElement;
      const failEv = new win.Event("drop", {
        bubbles: true,
        cancelable: true,
      }) as unknown as Event & { dataTransfer: unknown };
      Object.defineProperty(failEv, "dataTransfer", {
        value: { files: [failFile], types: ["Files"] },
        configurable: true,
      });
      failRoot.dispatchEvent(failEv);
      await new Promise((resolve) => setTimeout(resolve, 10));
      assert.equal(failingInstance.probeDirty().dirty, false);
      const status = failingContainer.querySelector(
        "[data-testid='markdown-status']",
      ) as HTMLElement;
      assert.match(status.textContent ?? "", /图片上传失败/);
    } finally {
      failingInstance.unmount();
      failingContainer.remove();
    }
  } finally {
    instance.unmount();
    container.remove();
  }
});

test("markdown plugin renders conflict and proposal text diff merge views and exposes merged text", async () => {
  const container = createContainer();
  const { host } = makeHost();
  const instance = await mountMarkdownPlugin(container, host);
  try {
    await instance.load(
      markdownPayload({
        view_mode: "conflict",
        conflict_merge: {
          conflict_id: "c1",
          node_id: "doc_md",
          kind: "content",
          doc_type: "markdown",
          local_label: "本地 (Local)",
          remote_label: "远端 (Remote)",
          markdown: {
            local_text: "# Local\n\nlocal line\n",
            remote_text: "# Remote\n\nremote line\n",
            local_text_available: true,
            remote_text_available: true,
            text_diff: true,
          },
        },
      }),
    );
    const diff = container.querySelector("[data-testid='markdown-diff-view']");
    assert.ok(diff);
    assert.equal(diff!.getAttribute("data-diff-kind"), "conflict");
    const textarea = container.querySelector(
      "[data-testid='markdown-merged-text']",
    ) as HTMLTextAreaElement;
    assert.equal(textarea.value, "# Local\n\nlocal line\n");
    type MergeResult = {
      conflict_id?: string;
      proposal_id?: string;
      merged_text?: string;
      decisions?: Record<string, string>;
      error?: string;
    };
    let result = instance.getConflictMergeResult!() as unknown as MergeResult;
    assert.equal(result.conflict_id, "c1");
    assert.equal(result.merged_text, "# Local\n\nlocal line\n");
    assert.equal(result.error, "");

    const rightHunk0 = container.querySelector(
      "[data-testid='markdown-merge-pick'][data-choice='right'][data-hunk='hunk-0']",
    ) as HTMLElement;
    assert.ok(rightHunk0);
    rightHunk0.click();
    const rightHunk1 = container.querySelector(
      "[data-testid='markdown-merge-pick'][data-choice='right'][data-hunk='hunk-1']",
    ) as HTMLElement;
    assert.ok(rightHunk1);
    rightHunk1.click();
    result = instance.getConflictMergeResult!() as unknown as MergeResult;
    assert.equal(result.merged_text, "# Remote\n\nremote line\n");
    assert.deepEqual(result.decisions, {
      "hunk-0": "right",
      "hunk-1": "right",
    });

    instance.handleMergeDecisionChange!(
      { "hunk-0": "both", "hunk-1": "both" } as never,
      { anchorId: "hunk-0", choice: "both" } as never,
    );
    result = instance.getConflictMergeResult!() as unknown as MergeResult;
    assert.equal(
      result.merged_text,
      "# Local\n# Remote\n\nlocal line\nremote line\n",
    );

    // Proposal stale view defaults to local (no blind overwrite) and can adopt target.
    await instance.load(
      markdownPayload({
        tab_id: "proposal_p1",
        view_mode: "conflict",
        proposal_merge: {
          proposal_id: "p1",
          doc_id: "doc_md",
          doc_type: "markdown",
          kind: "text",
          base_rev: 1,
          current_rev: 2,
          stale: true,
          local_label: "当前本地 (Local)",
          target_label: "提案目标 (Proposal)",
          local_text: "# Local\n\nlocal line\n",
          target_text: "# Proposal\n\nproposal line\n",
        },
      }),
    );
    const proposalDiff = container.querySelector(
      "[data-testid='markdown-diff-view']",
    );
    assert.ok(proposalDiff);
    assert.equal(proposalDiff!.getAttribute("data-diff-kind"), "proposal");
    assert.ok(container.querySelector("[data-testid='markdown-proposal-stale']"));
    let proposalResult = instance.getProposalMergeResult!() as unknown as MergeResult;
    assert.equal(proposalResult.proposal_id, "p1");
    assert.equal(proposalResult.merged_text, "# Local\n\nlocal line\n");
    const proposalRight0 = container.querySelector(
      "[data-testid='markdown-merge-pick'][data-choice='right'][data-hunk='hunk-0']",
    ) as HTMLElement;
    proposalRight0.click();
    const proposalRight1 = container.querySelector(
      "[data-testid='markdown-merge-pick'][data-choice='right'][data-hunk='hunk-1']",
    ) as HTMLElement;
    proposalRight1.click();
    proposalResult = instance.getProposalMergeResult!() as unknown as MergeResult;
    assert.equal(proposalResult.merged_text, "# Proposal\n\nproposal line\n");
    assert.equal(instance.getConflictMergeResult!(), null);
    assert.ok(instance.getConflictResult!());

    // Metadata-only proposals show an unavailable notice instead of a diff.
    await instance.load(
      markdownPayload({
        tab_id: "proposal_p2",
        view_mode: "conflict",
        proposal_merge: {
          proposal_id: "p2",
          doc_id: "doc_md",
          doc_type: "kdoc",
          kind: "meta",
          base_rev: 1,
          current_rev: 1,
          stale: false,
          target_meta: { title: "New" },
        },
      }),
    );
    assert.ok(container.querySelector("[data-testid='markdown-diff-unavailable']"));
  } finally {
    instance.unmount();
    container.remove();
  }
});

test("markdown plugin convert button respects locale, flushes dirty edits, and surfaces errors", async () => {
  const calls: Array<{ method: string; args: unknown[] }> = [];
  let shouldFail = false;
  const container = createContainer();
  const { host } = makeHost({
    locale: "zh-CN",
    bridgeCall: async <T = unknown>(method: string, ...args: unknown[]) => {
      calls.push({ method, args });
      if (method === "HostBridge.ConvertNodeToKDoc" && shouldFail) {
        throw new Error("conversion exploded");
      }
      return null as T;
    },
  });
  const instance = await mountMarkdownPlugin(container, host);
  try {
    await instance.load(markdownPayload({ markdown_text: "# Title\n\nBody\n" }));
    const btn = container.querySelector(
      "[data-testid='markdown-convert-kdoc']",
    ) as HTMLButtonElement | null;
    assert.ok(btn);
    assert.equal(btn!.textContent, "转为 KDoc");
    assert.notEqual(btn!.style.display, "none");

    // Locale update switches button text dynamically.
    instance.applyHostPreferences!({ locale: "en-US", themeMode: "light" });
    assert.equal(btn!.textContent, "Convert to KDoc");

    // Make document dirty by uploading an image.
    const file = new win.File(["png"], "img.png", { type: "image/png" }) as unknown as File;
    const pasteEv = new win.Event("paste", { bubbles: true, cancelable: true }) as unknown as Event & {
      clipboardData: unknown;
    };
    Object.defineProperty(pasteEv, "clipboardData", {
      value: { files: [file], items: [] },
      configurable: true,
    });
    container.querySelector(".gota-markdown-plugin")!.dispatchEvent(pasteEv);
    await new Promise((resolve) => setTimeout(resolve, 10));
    assert.equal(instance.probeDirty().dirty, true);

    // Click flushes before converting.
    btn!.click();
    await new Promise((resolve) => setTimeout(resolve, 10));
    assert.deepEqual(
      calls.map((c) => c.method),
      ["HostBridge.FlushActiveDocument", "HostBridge.ConvertNodeToKDoc"],
    );
    assert.deepEqual(calls[1].args, ["doc_md"]);

    // Failure shows error status and re-enables button.
    shouldFail = true;
    btn!.click();
    await new Promise((resolve) => setTimeout(resolve, 10));
    assert.equal(btn!.disabled, false);
    const status = container.querySelector("[data-testid='markdown-status']") as HTMLElement;
    assert.match(status.textContent ?? "", /Convert failed: conversion exploded/);

    // Hidden in conflict view.
    await instance.load(
      markdownPayload({
        view_mode: "conflict",
        conflict_merge: {
          conflict_id: "c1",
          node_id: "doc_md",
          kind: "content",
          doc_type: "markdown",
          local_label: "Local",
          remote_label: "Remote",
          markdown: {
            local_text: "a",
            remote_text: "b",
            local_text_available: true,
            remote_text_available: true,
            text_diff: true,
          },
        },
      }),
    );
    assert.equal(btn!.style.display, "none");
  } finally {
    instance.unmount();
    container.remove();
  }
});
