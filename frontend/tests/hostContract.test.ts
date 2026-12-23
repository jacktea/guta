import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { Window } from "happy-dom";
import React from "react";
import { createRoot } from "react-dom/client";
import { act } from "react";
import { KdocEditor } from "@docfabric/kdoc-editor-bundle";
import {
  isSafeExternalImageSrc,
  isSafeRenderImageSrc,
} from "@docfabric/kdoc-editor-bundle/renderer";
import {
  GOTA_ALLOWED_IMAGE_SCHEMES,
  GOTA_HOST_SHORTCUTS,
  GOTA_IMAGE_SOURCE_MODE,
  GOTA_INSERT_KINDS,
  createGotaResourceAdapter,
  createSpikeSampleDocument,
  isValidDrawingId,
} from "../src/editorConfig.ts";
import {
  EMPTY_EDITOR_KDOC,
  createEditorHostController,
  fetchDrawingPreviewViaBridge,
  importDroppedFilesViaBridge,
  normalizeKdocForEditor,
  uploadAssetViaBridge,
  type EditorHandleLike,
} from "../src/editorHost.ts";
import {
  computeMergedConflictKdoc,
  computeMergedProposalKdoc,
  resolveMetadataMergeChoice,
} from "../src/conflictMerge.ts";
import { App } from "../src/editorApp.ts";
import { selectedBlockIdsFromSelection } from "../src/editorSelection.ts";
import {
  collectDocumentLinkMarks,
  collectOrdinaryLinkHrefs,
  findDoubleBracketEnd,
  insertDocumentLinkIntoKDoc,
  replaceTriggerTextKeepingMarks,
} from "../src/documentLinkPicker.ts";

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
  (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;
});

after(() => {
  win.document.body.innerHTML = "";
});

test("asset-only policy allows mygo://asset/<sha256> and blocks illegal schemes", async () => {
  const validSha =
    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855";
  const adapter = createGotaResourceAdapter();

  assert.equal(adapter.imageSourceMode, "asset-only");
  assert.deepEqual(adapter.allowedImageSchemes, ["mygo"]);

  const resolved = await adapter.resolveImage({ assetId: validSha });
  assert.equal(resolved.status, "ready");
  assert.equal(resolved.src, `mygo://asset/${validSha}`);

  const policy = {
    allowRelative: false,
    allowLoopbackHttp: false,
    allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
  };
  assert.equal(
    isSafeRenderImageSrc(`mygo://asset/${validSha}`, policy),
    `mygo://asset/${validSha}`,
  );
  assert.equal(isSafeRenderImageSrc("javascript:alert(1)", policy), null);
  assert.equal(isSafeRenderImageSrc("vbscript:msgbox(1)", policy), null);
  assert.equal(isSafeRenderImageSrc("file:///etc/passwd", policy), null);
  assert.equal(
    isSafeExternalImageSrc("data:image/png;base64,iVBORw0KGgo=", policy),
    null,
  );
  assert.equal(
    isSafeExternalImageSrc(`mygo://asset/${validSha}`, policy),
    `mygo://asset/${validSha}`,
  );

  // uploadImage without Go host bridge must reject instead of degrading to Base64
  await assert.rejects(
    adapter.uploadImage!(
      new File(["png"], "test.png", { type: "image/png" }),
    ),
    /Base64 fallback is disabled/,
  );

  // Invalid assetId must never downgrade to Base64 or succeed
  const badResolved = await adapter.resolveImage({ assetId: "../bad" });
  assert.equal(badResolved.status, "denied");
  assert.equal(badResolved.src, undefined);
});

test("KdocEditor consumes Mod-k for link dialog and routes host shortcuts via onHostShortcut", async () => {
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);

  const routed: string[] = [];
  const sampleSha =
    "2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae";
  const adapter = createGotaResourceAdapter();
  const sampleDoc = createSpikeSampleDocument(sampleSha);

  let ready = false;
  await act(async () => {
    root.render(
      React.createElement(KdocEditor, {
        defaultValue: sampleDoc,
        imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
        allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
        resourceAdapter: adapter,
        ignoredShortcuts: [...GOTA_HOST_SHORTCUTS],
        onHostShortcut: (shortcut) => {
          routed.push(shortcut);
        },
        onReady: () => {
          ready = true;
        },
      }),
    );
  });

  // Give ProseMirror / async image resolution microtasks a tick
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 40));
  });

  assert.equal(ready, true);
  const img = container.querySelector("img");
  assert.ok(img, "expected rendered <img> in KdocEditor");
  assert.equal(img.getAttribute("src"), `mygo://asset/${sampleSha}`);

  // Verify KdocEditor DOM blocks illegal schemes (javascript:, file:) under asset-only + mygo scheme policy
  await act(async () => {
    root.render(
      React.createElement(KdocEditor, {
        key: "illegal-img-check",
        defaultValue: {
          schema: "kdoc",
          version: 1,
          type: "document",
          content: [
            {
              type: "image",
              id: "bad-js-img",
              attrs: {
                src: "javascript:alert(1)",
                altText: "blocked js",
              },
            },
            {
              type: "image",
              id: "bad-file-img",
              attrs: {
                src: "file:///etc/passwd",
                altText: "blocked file",
              },
            },
          ],
        },
        imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
        allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
        resourceAdapter: adapter,
      }),
    );
  });
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 40));
  });
  const renderedSrcs = Array.from(container.querySelectorAll("img")).map((el) =>
    el.getAttribute("src"),
  );
  assert.ok(
    !renderedSrcs.some((src) => src?.startsWith("javascript:") || src?.startsWith("file:")),
    `illegal schemes leaked into KdocEditor DOM: ${JSON.stringify(renderedSrcs)}`,
  );

  // Restore sample doc for shortcut routing checks
  await act(async () => {
    root.render(
      React.createElement(KdocEditor, {
        key: "shortcut-check",
        defaultValue: sampleDoc,
        imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
        allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
        resourceAdapter: adapter,
        ignoredShortcuts: [...GOTA_HOST_SHORTCUTS],
        onHostShortcut: (shortcut) => {
          routed.push(shortcut);
        },
      }),
    );
  });
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 40));
  });

  const pm = container.querySelector(".ProseMirror") as HTMLElement | null;
  assert.ok(pm, "expected .ProseMirror editor element");
  pm.focus();

  const dispatchKey = (key: string, opts: { metaKey?: boolean; shiftKey?: boolean } = {}) => {
    const ev = new win.KeyboardEvent("keydown", {
      key,
      metaKey: opts.metaKey ?? true,
      shiftKey: opts.shiftKey ?? false,
      bubbles: true,
      cancelable: true,
    });
    pm.dispatchEvent(ev as unknown as Event);
  };

  await act(async () => {
    dispatchKey("p");
    dispatchKey("s");
    dispatchKey("w");
    dispatchKey("t");
    dispatchKey("f", { shiftKey: true });
    dispatchKey("k");
  });

  assert.deepEqual(routed, [
    "Mod-p",
    "Mod-s",
    "Mod-w",
    "Mod-t",
    "Mod-Shift-f",
  ]);

  // Mod-k should open the editor's link dialog without invoking onHostShortcut
  const dialogText = win.document.body.textContent ?? "";
  assert.ok(
    dialogText.includes("插入链接"),
    `expected Mod-k to open KdocEditor hyperlink dialog, body=${dialogText}`,
  );

  await act(async () => {
    root.unmount();
  });
  container.remove();
});

test("Gota insertKinds enables drawingBlock while keeping image insertion", () => {
  const kinds = GOTA_INSERT_KINDS.map(([kind]) => kind);
  assert.ok(kinds.includes("drawingBlock"), "drawingBlock must be available in insert menus");
  assert.ok(kinds.includes("image"));
  assert.ok(kinds.includes("image-upload"));
});

test("editor host controller tracks dirty state and clears only after confirmed ack", () => {
  const docA = createSpikeSampleDocument("a".repeat(64));
  const docB = {
    ...docA,
    content: [
      { type: "paragraph" as const, id: "p-b", content: [{ type: "text" as const, text: "Edited" }] },
    ],
  };
  const docC = {
    ...docA,
    content: [
      { type: "paragraph" as const, id: "p-c", content: [{ type: "text" as const, text: "Edited again" }] },
    ],
  };

  let liveKdoc: unknown = docA;
  let scrollTop = 0;
  const replaced: Array<{ next: unknown; options: unknown }> = [];
  const notified: string[] = [];
  const fakeEditor: EditorHandleLike = {
    getKdoc: () => liveKdoc,
    replaceDocument: (next, options) => {
      replaced.push({ next, options });
      liveKdoc = next;
      return true;
    },
  };

  const controller = createEditorHostController({
    getEditor: () => fakeEditor,
    getScrollTop: () => scrollTop,
    setScrollTop: (top) => {
      scrollTop = top;
    },
    notifyDirty: (docId) => {
      notified.push(docId);
    },
  });

  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha",
      view_mode: "editor",
      scroll_top: 120,
      rev: 1,
      content_hash: "sha256:alpha",
      kdoc: docA as unknown as Record<string, unknown>,
    }),
    true,
  );
  assert.equal(scrollTop, 120);
  assert.equal(replaced.length, 1);
  assert.deepEqual(replaced[0].options, {
    preserveSelection: false,
    addToHistory: false,
    emitUpdate: false,
  });
  assert.equal(controller.probe().dirty, false);
  assert.equal(controller.probe().doc_id, "doc-a");
  assert.deepEqual(controller.probe().kdoc, docA);

  // Simulate onKdocChange from live editor content.
  liveKdoc = docB;
  controller.handleKdocChange(docB);
  let probe = controller.probe();
  assert.equal(probe.dirty, true);
  assert.equal(probe.edit_seq, 1);
  assert.deepEqual(probe.kdoc, docB);
  assert.deepEqual(notified, ["doc-a"]);

  // A second edit before persistence advances the sequence; a stale ack must keep dirty.
  liveKdoc = docC;
  controller.handleKdocChange(docC);
  probe = controller.probe();
  assert.equal(probe.edit_seq, 2);
  notified.length = 0;
  controller.ackSaved({ doc_id: "doc-a", edit_seq: 1, rev: 2 });
  assert.equal(controller.probe().dirty, true);
  assert.deepEqual(notified, ["doc-a"], "stale ack should reschedule a dirty notification");

  // Ack matching latest edit clears dirty and records rev/content_hash.
  controller.ackSaved({
    doc_id: "doc-a",
    edit_seq: 2,
    rev: 3,
    content_hash: "sha256:beta",
  });
  assert.equal(controller.probe().dirty, false);
  assert.equal(controller.getSnapshot().rev, 3);
  assert.equal(controller.getSnapshot().content_hash, "sha256:beta");

  // Ack for a different document is ignored.
  controller.handleKdocChange();
  controller.ackSaved({ doc_id: "doc-other", edit_seq: 3, rev: 9 });
  assert.equal(controller.probe().dirty, true);

  controller.clearDocument();
  assert.equal(controller.getSnapshot().has_document, false);
  assert.equal(controller.probe().dirty, false);
  assert.equal(controller.probe().kdoc, null);
});

test("editor host controller defers document replace until editor is ready", () => {
  const doc = createSpikeSampleDocument("a".repeat(64));
  let editor: EditorHandleLike | null = null;
  const replaced: unknown[] = [];
  const controller = createEditorHostController({
    getEditor: () => editor,
    getScrollTop: () => 0,
    setScrollTop: () => undefined,
  });
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha",
      view_mode: "editor",
      scroll_top: 0,
      rev: 1,
      content_hash: "sha256:alpha",
      kdoc: doc as unknown as Record<string, unknown>,
    }),
    false,
  );
  assert.equal(controller.probe().doc_id, "doc-a");
  assert.deepEqual(controller.probe().kdoc, doc);

  editor = {
    getKdoc: () => doc,
    replaceDocument: (next) => {
      replaced.push(next);
      return true;
    },
  };
  controller.noteEditorReady();
  assert.equal(replaced.length, 1);
  assert.equal(controller.probe().dirty, false);
});

test("uploadAssetViaBridge sends bytes to Go and never falls back to Base64", async () => {
  const bytes = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);
  const file = new File([bytes], "pixel.png", { type: "image/png" });
  const sha = "b".repeat(64);
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const call = async <T = unknown>(method: string, ...args: unknown[]): Promise<T> => {
    calls.push({ method, args });
    return {
      object_id: sha,
      sha256: sha,
      media_type: "image/png",
      extension: "png",
      byte_size: bytes.length,
      deduped: false,
    } as T;
  };

  const uploaded = await uploadAssetViaBridge(call, file);
  assert.equal(uploaded.assetId, sha);
  assert.equal(uploaded.mediaType, "image/png");
  assert.equal(calls.length, 1);
  assert.equal(calls[0].method, "HostBridge.UploadAsset");
  const payload = calls[0].args[0] as {
    filename: string;
    media_type: string;
    data_base64: string;
  };
  assert.equal(payload.filename, "pixel.png");
  assert.equal(payload.media_type, "image/png");
  assert.equal(payload.data_base64, "iVBORw0KGgo=");

  const adapter = createGotaResourceAdapter({
    uploadAsset: async () => ({ assetId: sha.toUpperCase(), mediaType: "image/png" }),
  });
  const result = await adapter.uploadImage!(file);
  assert.equal(result.assetId, sha);
  assert.equal(result.assetVersion, 1);

  const badAdapter = createGotaResourceAdapter({
    uploadAsset: async () => ({
      assetId: "data:image/png;base64,iVBORw0KGgo=",
    }),
  });
  await assert.rejects(badAdapter.uploadImage!(file), /Invalid assetId/);
});

test("App reuses one editor instance across host document switches and restores scroll", async () => {
  const docA = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "para-a",
        content: [{ type: "text", text: "Alpha document body" }],
      },
    ],
  };
  const docB = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "para-b",
        content: [{ type: "text", text: "Beta document body" }],
      },
    ],
  };
  const payloadA = {
    has_document: true,
    tab_id: "tab-a",
    doc_id: "doc-a",
    title: "Alpha",
    view_mode: "editor" as const,
    scroll_top: 24,
    rev: 1,
    content_hash: "sha256:alpha",
    kdoc: docA,
  };
  const payloadB = {
    has_document: true,
    tab_id: "tab-b",
    doc_id: "doc-b",
    title: "Beta",
    view_mode: "editor" as const,
    scroll_top: 180,
    rev: 1,
    content_hash: "sha256:beta",
    kdoc: docB,
  };

  const bridgeCalls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      bridgeCalls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return payloadA;
      if (method === "HostBridge.NotifyEditorDirty") return null;
      if (method === "HostBridge.UpdateTabScroll") return null;
      if (method === "HostBridge.OnWindowBlur") return {};
      if (method === "HostBridge.SampleAssetSHA256") return "c".repeat(64);
      return null;
    },
  };

  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);

  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 60));
    });

    assert.ok(container.querySelector(".ProseMirror"), "expected mounted editor");
    assert.ok(
      (container.textContent ?? "").includes("Alpha document body"),
      `expected Alpha doc in DOM, got ${container.textContent}`,
    );
    const hostApi = (win as unknown as { __gotaHost?: { probe: () => { doc_id: string; dirty: boolean } } }).__gotaHost;
    assert.ok(hostApi, "expected window.__gotaHost runtime contract");
    assert.equal(hostApi.probe().doc_id, "doc-a");
    assert.equal(hostApi.probe().dirty, false);

    const pmBefore = container.querySelector(".ProseMirror");
    const hostEl = container.querySelector(".gota-editor-host") as unknown as HTMLElement;
    assert.ok(pmBefore && hostEl);

    // Apply a host tab switch through the same editor instance (replaceDocument path).
    await act(async () => {
      (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost.applyHostDocument(payloadB);
      await new Promise((resolve) => setTimeout(resolve, 60));
    });
    const pmAfter = container.querySelector(".ProseMirror");
    assert.equal(pmAfter, pmBefore, "document switch must reuse the same editor instance");
    assert.ok(
      (container.textContent ?? "").includes("Beta document body"),
      `expected Beta doc in DOM, got ${container.textContent}`,
    );
    assert.equal(hostEl.scrollTop, 180, "switching tabs restores saved scroll position");

    // Switching back restores document A and its scroll offset.
    await act(async () => {
      (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost.applyHostDocument(payloadA);
      await new Promise((resolve) => setTimeout(resolve, 60));
    });
    assert.equal(container.querySelector(".ProseMirror"), pmBefore);
    assert.ok((container.textContent ?? "").includes("Alpha document body"));
    assert.equal(hostEl.scrollTop, 24);

    // Scroll events report through the host bridge contract.
    bridgeCalls.length = 0;
    hostEl.scrollTop = 96;
    await act(async () => {
      hostEl.dispatchEvent(new win.Event("scroll") as unknown as Event);
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
    const scrollCall = bridgeCalls.find((c) => c.method === "HostBridge.UpdateTabScroll");
    assert.ok(scrollCall, "scroll should notify HostBridge.UpdateTabScroll");
    assert.deepEqual(scrollCall.args, ["doc-a", 96]);

    // Diff view mode swaps to placeholder while keeping the editor mounted.
    await act(async () => {
      (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost.applyHostDocument({
        ...payloadA,
        view_mode: "diff",
      });
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
    assert.ok(container.querySelector("[data-testid='gota-diff-placeholder']"));
    assert.equal(
      (container.querySelector(".gota-editor-host") as unknown as HTMLElement).dataset.viewMode,
      "diff",
    );
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("host hot refresh passes preserveSelection/addToHistory/emitUpdate replace options", () => {
  const localDoc = createSpikeSampleDocument("d".repeat(64));
  const remoteDoc = {
    ...localDoc,
    content: [
      {
        type: "paragraph" as const,
        id: "p-remote",
        content: [{ type: "text" as const, text: "Remote hot refresh" }],
      },
    ],
  };
  const replaced: Array<{ next: unknown; options: unknown }> = [];
  let scrollSet = 0;
  const editor: EditorHandleLike = {
    getKdoc: () => remoteDoc,
    replaceDocument: (next, options) => {
      replaced.push({ next, options });
      return true;
    },
  };
  const controller = createEditorHostController({
    getEditor: () => editor,
    getScrollTop: () => 42,
    setScrollTop: () => {
      scrollSet += 1;
    },
  });
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha",
      view_mode: "editor",
      scroll_top: 42,
      rev: 1,
      content_hash: "sha256:alpha",
      kdoc: localDoc as unknown as Record<string, unknown>,
    }),
    true,
  );
  const initialScrollSets = scrollSet;
  assert.equal(replaced.length, 1);
  assert.deepEqual(replaced[0].options, {
    preserveSelection: false,
    addToHistory: false,
    emitUpdate: false,
  });

  // Hot refresh: preserve selection/scroll, no history entry, no update event loop.
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha",
      view_mode: "editor",
      scroll_top: 0,
      rev: 2,
      content_hash: "sha256:beta",
      kdoc: remoteDoc as unknown as Record<string, unknown>,
      replace: {
        preserveSelection: true,
        addToHistory: false,
        emitUpdate: false,
      },
    }),
    true,
  );
  assert.equal(replaced.length, 2);
  assert.deepEqual(replaced[1].options, {
    preserveSelection: true,
    addToHistory: false,
    emitUpdate: false,
  });
  assert.equal(scrollSet, initialScrollSets, "hot refresh should not reset scroll");
  assert.equal(controller.probe().dirty, false, "hot refresh must not mark dirty");
  assert.equal(controller.probe().rev, 2);
});

test("resource adapter resolves read-only drawing snapshots over mygo://drawing", async () => {
  assert.equal(isValidDrawingId("drw_1"), true);
  assert.equal(isValidDrawingId("../bad"), false);
  const adapter = createGotaResourceAdapter({
    getDrawingPreview: async (drawingId, version) => {
      if (drawingId === "drw_1" && version === 2) {
        return { src: "mygo://drawing/drw_1/2", title: "Arch Board" };
      }
      return null;
    },
  });
  const resolved = await adapter.resolveDrawing!("drw_1", 2);
  assert.equal(resolved?.src, "mygo://drawing/drw_1/2");
  assert.equal(resolved?.title, "Arch Board");
  assert.equal(await adapter.resolveDrawing!("drw_1", 9), null);
  assert.equal(await adapter.resolveDrawing!("../bad", 2), null);
  assert.equal(await adapter.resolveDrawing!("drw_1", 0), null);

  // Unsafe or non-mygo sources are rejected rather than rendered.
  const unsafeAdapter = createGotaResourceAdapter({
    getDrawingPreview: async () => ({ src: "https://evil.example/a.svg" }),
  });
  assert.equal(await unsafeAdapter.resolveDrawing!("drw_1", 2), null);
  const throwingAdapter = createGotaResourceAdapter({
    getDrawingPreview: async () => {
      throw new Error("bridge down");
    },
  });
  assert.equal(await throwingAdapter.resolveDrawing!("drw_1", 2), null);

  const calls: Array<{ method: string; args: unknown[] }> = [];
  const call = async <T = unknown>(method: string, ...args: unknown[]): Promise<T> => {
    calls.push({ method, args });
    return {
      available: true,
      src: "mygo://drawing/drw_9/3",
      title: "Bridge Board",
      width_px: 320,
      height_px: 200,
    } as T;
  };
  const bridgePreview = await fetchDrawingPreviewViaBridge(call, "drw_9", 3);
  assert.equal(bridgePreview?.src, "mygo://drawing/drw_9/3");
  assert.equal(bridgePreview?.widthPx, 320);
  assert.equal(calls[0].method, "HostBridge.GetDrawingPreview");
  assert.deepEqual(calls[0].args, ["drw_9", 3]);
  const invalidBridge = await fetchDrawingPreviewViaBridge(
    async () => ({ available: true, src: "javascript:alert(1)" }) as never,
    "drw_9",
    3,
  );
  assert.equal(invalidBridge, null);
});

test("App renders imported drawingBlock snapshot preview and unavailable placeholder", async () => {
  const validSha = "c".repeat(64);
  const drawingDoc = (drawingId: string, title: string) => ({
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "p_draw",
        content: [{ type: "text", text: "Imported drawing" }],
      },
      {
        type: "drawingBlock",
        id: "blk_draw",
        attrs: { drawingId, version: 1, title, width: 320, align: "center" },
      },
    ],
  });
  const payload = {
    has_document: true,
    tab_id: "tab-draw",
    doc_id: "doc-draw",
    title: "Drawing Doc",
    view_mode: "editor" as const,
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:draw",
    kdoc: drawingDoc("drw_1", "Arch Board"),
  };
  const bridgeCalls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      bridgeCalls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return payload;
      if (method === "HostBridge.GetDrawingPreview") {
        const [drawingId, version] = args as [string, number];
        if (drawingId === "drw_1" && version === 1) {
          return {
            available: true,
            src: "mygo://drawing/drw_1/1",
            title: "Arch Board",
            width_px: 320,
            height_px: 200,
          };
        }
        return { available: false };
      }
      if (method === "HostBridge.SampleAssetSHA256") return validSha;
      if (method === "HostBridge.OnWindowBlur") return {};
      if (method === "HostBridge.UpdateTabScroll") return null;
      if (method === "HostBridge.NotifyEditorDirty") return null;
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 120));
    });
    const figure = container.querySelector("figure[data-node='drawingBlock']");
    assert.ok(figure, "expected imported drawingBlock figure");
    const img = figure.querySelector("img.kdoc-drawing-img") as HTMLImageElement | null;
    assert.ok(img, `expected drawing snapshot img, state=${figure.getAttribute("data-drawing-state")}`);
    assert.equal(img.getAttribute("src"), "mygo://drawing/drw_1/1");
    assert.equal(figure.getAttribute("data-drawing-id"), "drw_1");
    assert.ok(
      bridgeCalls.some(
        (c) =>
          c.method === "HostBridge.GetDrawingPreview" &&
          c.args[0] === "drw_1" &&
          c.args[1] === 1,
      ),
      "expected HostBridge.GetDrawingPreview bridge call",
    );

    // Missing snapshot renders the static unavailable placeholder rather than an <img>.
    await act(async () => {
      const hostApi = (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost;
      hostApi.applyHostDocument({
        ...payload,
        kdoc: drawingDoc("drw_missing", "Missing Board"),
      });
      await new Promise((resolve) => setTimeout(resolve, 120));
    });
    const missingFigure = container.querySelector("figure[data-node='drawingBlock']");
    assert.ok(missingFigure);
    assert.equal(missingFigure.getAttribute("data-drawing-state"), "error");
    assert.equal(missingFigure.querySelector("img.kdoc-drawing-img"), null);
    assert.ok(
      (missingFigure.textContent ?? "").includes("画板内容不可用"),
      `expected drawing unavailable placeholder, got ${missingFigure.textContent}`,
    );
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("editor host controller hot refresh preserves selection and scrollToBlock forwards highlight options", () => {
  const docA = createSpikeSampleDocument("a".repeat(64));
  const docB = {
    ...docA,
    content: [
      {
        type: "paragraph" as const,
        id: "p-refresh",
        content: [{ type: "text" as const, text: "Externally updated" }],
      },
    ],
  };
  let liveKdoc: unknown = docA;
  const replaced: Array<{ next: unknown; options: unknown }> = [];
  const scrollCalls: Array<{ blockId: string; options: unknown }> = [];
  const fakeEditor: EditorHandleLike = {
    getKdoc: () => liveKdoc,
    replaceDocument: (next, options) => {
      replaced.push({ next, options });
      liveKdoc = next;
      return true;
    },
    scrollToBlock: (blockId, options) => {
      scrollCalls.push({ blockId, options });
      return true;
    },
  };
  const controller = createEditorHostController({
    getEditor: () => fakeEditor,
    getScrollTop: () => 0,
    setScrollTop: () => undefined,
  });
  controller.applyHostDocument({
    has_document: true,
    tab_id: "tab-a",
    doc_id: "doc-a",
    title: "Alpha",
    view_mode: "editor",
    scroll_top: 40,
    rev: 1,
    content_hash: "sha256:alpha",
    kdoc: docA as unknown as Record<string, unknown>,
  });
  replaced.length = 0;

  assert.equal(
    controller.refreshHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha v2",
      view_mode: "editor",
      scroll_top: 0,
      rev: 2,
      content_hash: "sha256:alpha2",
      kdoc: docB as unknown as Record<string, unknown>,
    }),
    true,
  );
  assert.equal(replaced.length, 1);
  assert.deepEqual(replaced[0].options, {
    preserveSelection: true,
    addToHistory: false,
    emitUpdate: false,
  });
  assert.equal(controller.getSnapshot().rev, 2);
  assert.equal(controller.getSnapshot().title, "Alpha v2");
  assert.equal(controller.getSnapshot().dirty, false);

  // Dirty buffer must never be overwritten by an external hot refresh.
  controller.handleKdocChange(docB);
  assert.equal(
    controller.refreshHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha v3",
      view_mode: "editor",
      scroll_top: 0,
      rev: 3,
      content_hash: "sha256:alpha3",
      kdoc: docA as unknown as Record<string, unknown>,
    }),
    false,
  );
  assert.equal(replaced.length, 1);

  assert.equal(controller.scrollToBlock("blk-target", { highlightMs: 777 }), true);
  assert.deepEqual(scrollCalls, [
    { blockId: "blk-target", options: { highlightMs: 777 } },
  ]);
  assert.equal(controller.scrollToBlock(""), false);
});

test("documentLink helpers insert standard documentLink marks and never ordinary kdoc:// links", () => {
  assert.equal(findDoubleBracketEnd("hello [["), 6);
  assert.equal(findDoubleBracketEnd("hello ["), null);
  const baseDoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "p1",
        content: [{ type: "text", text: "见 [[" }],
      },
    ],
  };
  const next = insertDocumentLinkIntoKDoc(baseDoc, {
    target: { documentId: "doc-b", blockId: "blk-b", title: "目标文档" },
    trigger: { blockId: "p1", startOffset: 2 },
    occurrenceId: "link_test_1",
  });
  const marks = collectDocumentLinkMarks(next);
  assert.equal(marks.length, 1);
  assert.deepEqual(marks[0], {
    occurrenceId: "link_test_1",
    documentId: "doc-b",
    blockId: "blk-b",
    text: "目标文档",
  });
  assert.deepEqual(collectOrdinaryLinkHrefs(next), []);
  const paragraph = (next.content as Array<Record<string, unknown>>)[0];
  const text = (paragraph.content as Array<Record<string, unknown>>)
    .map((n) => n.text)
    .join("");
  assert.equal(text, "见 目标文档");
  assert.ok(!text.includes("[["));

  // Replacing trigger text after request.apply keeps the applied documentLink mark.
  const applied = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "p1",
        content: [
          { type: "text", text: "见 " },
          {
            type: "text",
            text: "[[",
            marks: [
              {
                type: "documentLink",
                attrs: {
                  occurrenceId: "link_applied",
                  documentId: "doc-c",
                  blockId: "blk-c",
                },
              },
            ],
          },
        ],
      },
    ],
  };
  const replaced = replaceTriggerTextKeepingMarks(applied, {
    trigger: { blockId: "p1", startOffset: 2 },
    title: "文档 C",
  });
  assert.deepEqual(collectDocumentLinkMarks(replaced), [
    {
      occurrenceId: "link_applied",
      documentId: "doc-c",
      blockId: "blk-c",
      text: "文档 C",
    },
  ]);
  assert.deepEqual(collectOrdinaryLinkHrefs(replaced), []);
});

test("resourceAdapter.resolveDocumentTitle resolves via the Go host bridge", async () => {
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      calls.push({ method, args });
      if (method === "HostBridge.ResolveDocumentTitle") return "目标标题";
      return null;
    },
  };
  try {
    const adapter = createGotaResourceAdapter();
    const resolved = await adapter.resolveDocumentTitle!("doc-b", "zh");
    assert.deepEqual(resolved, { title: "目标标题" });
    assert.deepEqual(calls[0], {
      method: "HostBridge.ResolveDocumentTitle",
      args: ["doc-b"],
    });
  } finally {
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

function findTextNode(root: unknown, needle: string): { node: unknown; index: number } | null {
  const doc = win.document as unknown as {
    createTreeWalker(node: unknown, whatToShow: number): {
      currentNode: unknown;
      nextNode(): unknown;
    };
  };
  const walker = doc.createTreeWalker(root, 4);
  let current: unknown = walker.currentNode;
  while ((current = walker.nextNode())) {
    const text = (current as { textContent?: string }).textContent ?? "";
    const idx = text.indexOf(needle);
    if (idx >= 0) {
      return { node: current, index: idx };
    }
  }
  return null;
}

test("App [[ picker inserts documentLink mark, links panel navigates, and scrollToBlock is exposed", async () => {
  const baseDoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "p1",
        content: [{ type: "text", text: "hello [[" }],
      },
    ],
  };
  const activePayload = {
    has_document: true,
    tab_id: "tab-a",
    doc_id: "doc-a",
    title: "Alpha",
    view_mode: "editor" as const,
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:alpha",
    kdoc: baseDoc,
  };
  const bridgeCalls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      bridgeCalls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return activePayload;
      if (method === "HostBridge.NotifyEditorDirty") return null;
      if (method === "HostBridge.UpdateTabScroll") return null;
      if (method === "HostBridge.OnWindowBlur") return {};
      if (method === "HostBridge.SampleAssetSHA256") return "c".repeat(64);
      if (method === "HostBridge.Search") {
        return {
          results: [
            {
              doc_id: "doc-b",
              title: "目标文档",
              match_type: "title",
              plain_snippet: "目标文档",
            },
            {
              doc_id: "doc-b",
              title: "目标块",
              match_type: "block",
              block_id: "blk-b",
              top_level_block_id: "blk-b",
              plain_snippet: "包含检索词的块内容",
            },
          ],
        };
      }
      if (method === "HostBridge.GetDocumentLinks") {
        return {
          doc_id: "doc-a",
          title: "Alpha",
          outlinks: [
            {
              doc_id: "doc-b",
              title: "目标文档",
              block_id: "blk-b",
              source_block_id: "p1",
              occurrence_id: "occ-1",
              snippet: "目标块内容",
            },
          ],
          backlinks: [
            {
              doc_id: "doc-c",
              title: "来源文档",
              block_id: "blk-c",
              source_block_id: "blk-c",
              occurrence_id: "occ-2",
              snippet: "引用 Alpha",
            },
          ],
        };
      }
      if (method === "HostBridge.ResolveDocumentTitle") return "目标文档";
      if (method === "HostBridge.OpenDocumentAt") return null;
      return null;
    },
  };

  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);

  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 60));
    });
    assert.ok(container.textContent?.includes("hello [["));

    const hostEl = container.querySelector(".gota-editor-host") as unknown as HTMLElement;
    assert.ok(hostEl);
    const hostApi = (win as unknown as {
      __gotaHost?: {
        probe: () => { doc_id: string; kdoc: Record<string, unknown> };
        scrollToBlock: (blockId: string, opts?: { highlightMs?: number }) => boolean;
      };
    }).__gotaHost;
    assert.ok(hostApi);
    assert.equal(typeof hostApi.scrollToBlock, "function");

    // Simulate caret after "[[" and an input event inside the ProseMirror host.
    const found = findTextNode(container, "hello [[");
    assert.ok(found, "expected rendered paragraph text");
    const selection = win.getSelection() as unknown as {
      removeAllRanges(): void;
      addRange(range: unknown): void;
    } | null;
    assert.ok(selection);
    const range = win.document.createRange() as unknown as {
      setStart(node: unknown, offset: number): void;
      collapse(toStart: boolean): void;
    };
    range.setStart(found.node, found.index + "hello [[".length);
    range.collapse(true);
    selection.removeAllRanges();
    selection.addRange(range);
    const pm = container.querySelector(".ProseMirror") as unknown as HTMLElement;
    assert.ok(pm);
    await act(async () => {
      pm.dispatchEvent(new win.Event("input", { bubbles: true }) as unknown as Event);
      await new Promise((resolve) => setTimeout(resolve, 80));
    });

    const picker = container.querySelector("[data-testid='document-link-picker']");
    assert.ok(picker, `expected [[ picker popup, body=${win.document.body.textContent}`);
    const options = Array.from(container.querySelectorAll("[data-testid='document-link-option']"));
    assert.equal(options.length, 2);
    const blockOption = options.find((el) => el.getAttribute("data-block-id") === "blk-b");
    assert.ok(blockOption, "expected block-level option");
    await act(async () => {
      (blockOption as unknown as HTMLElement).click();
      await new Promise((resolve) => setTimeout(resolve, 60));
    });

    const probe = hostApi.probe();
    const marks = collectDocumentLinkMarks(probe.kdoc);
    assert.equal(marks.length, 1, `expected documentLink mark, got ${JSON.stringify(marks)} kdoc=${JSON.stringify(probe.kdoc)}`);
    assert.equal(marks[0].documentId, "doc-b");
    assert.equal(marks[0].blockId, "blk-b");
    assert.equal(marks[0].text, "目标块");
    assert.deepEqual(collectOrdinaryLinkHrefs(probe.kdoc), []);
    assert.ok(
      !JSON.stringify(probe.kdoc).includes("kdoc://"),
      "document links must not use kdoc:// hrefs",
    );

    // Document links panel renders outlinks/backlinks and navigates via bridge.
    // Floating links toggle is removed in favor of the host nav bar button; toggle via window.__gotaHost.
    assert.equal(
      container.querySelector("[data-testid='toggle-links-panel']"),
      null,
      "floating toggle-links-panel button must not obstruct editor canvas",
    );
    await act(async () => {
      const api = (win as unknown as { __gotaHost: { toggleLinksPanel: () => boolean } }).__gotaHost;
      assert.equal(api.toggleLinksPanel(), true);
      await new Promise((resolve) => setTimeout(resolve, 40));
    });
    const panel = container.querySelector("[data-testid='document-links-panel']");
    assert.ok(panel, "expected links panel");
    assert.ok(panel.textContent?.includes("目标文档"));
    assert.ok(panel.textContent?.includes("来源文档"));
    const entries = Array.from(panel.querySelectorAll("[data-testid='document-link-entry']"));
    assert.ok(entries.length >= 2);
    await act(async () => {
      (entries[0] as unknown as HTMLElement).click();
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
    const openCall = bridgeCalls.find((c) => c.method === "HostBridge.OpenDocumentAt");
    assert.ok(openCall, "clicking a link entry should call HostBridge.OpenDocumentAt");
    assert.deepEqual(openCall.args, ["doc-b", "blk-b"]);
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("App selection toolbar onRequestDocumentLink opens picker and applies a standard documentLink mark", async () => {
  const baseDoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "p1",
        content: [{ type: "text", text: "Select me" }],
      },
    ],
  };
  const activePayload = {
    has_document: true,
    tab_id: "tab-a",
    doc_id: "doc-a",
    title: "Alpha",
    view_mode: "editor" as const,
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:alpha",
    kdoc: baseDoc,
  };
  const bridgeCalls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      bridgeCalls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return activePayload;
      if (method === "HostBridge.Search") {
        return {
          results: [
            { doc_id: "doc-target", title: "目标文档", match_type: "title" },
          ],
        };
      }
      if (method === "HostBridge.GetDocumentLinks") {
        return { doc_id: "doc-a", title: "Alpha", outlinks: [], backlinks: [] };
      }
      if (method === "HostBridge.ResolveDocumentTitle") return "目标文档";
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 60));
    });
    const found = findTextNode(container, "Select me");
    assert.ok(found);
    const selection = win.getSelection() as unknown as {
      removeAllRanges(): void;
      addRange(range: unknown): void;
    } | null;
    assert.ok(selection);
    const range = win.document.createRange() as unknown as {
      setStart(node: unknown, offset: number): void;
      setEnd(node: unknown, offset: number): void;
    };
    range.setStart(found.node, 7);
    range.setEnd(found.node, 9);
    selection.removeAllRanges();
    selection.addRange(range);
    const pm = container.querySelector(".ProseMirror") as unknown as HTMLElement;
    assert.ok(pm);
    pm.focus();
    await act(async () => {
      (win.document as unknown as { dispatchEvent(ev: unknown): void }).dispatchEvent(new win.Event("selectionchange"));
      pm.dispatchEvent(new win.Event("mouseup", { bubbles: true }) as unknown as Event);
      pm.dispatchEvent(new win.Event("keyup", { bubbles: true }) as unknown as Event);
      await new Promise((resolve) => setTimeout(resolve, 120));
    });
    const linkBtn = container.querySelector('button[aria-label="插入文档链接"]') as unknown as HTMLElement | null;
    assert.ok(linkBtn, `expected document link toolbar button; body=${win.document.body.textContent}`);
    await act(async () => {
      linkBtn.click();
      await new Promise((resolve) => setTimeout(resolve, 80));
    });
    const picker = container.querySelector("[data-testid='document-link-picker']");
    assert.ok(picker, "expected picker from onRequestDocumentLink");
    const option = container.querySelector("[data-testid='document-link-option']") as unknown as HTMLElement;
    assert.ok(option);
    await act(async () => {
      option.click();
      await new Promise((resolve) => setTimeout(resolve, 40));
    });
    const hostApi = (win as unknown as { __gotaHost?: { probe: () => { kdoc: Record<string, unknown> } } }).__gotaHost;
    const marks = collectDocumentLinkMarks(hostApi!.probe().kdoc);
    assert.equal(marks.length, 1, `expected applied documentLink mark, kdoc=${JSON.stringify(hostApi!.probe().kdoc)}`);
    assert.equal(marks[0].documentId, "doc-target");
    assert.equal(marks[0].text, "me");
    assert.ok(!JSON.stringify(hostApi!.probe().kdoc).includes("kdoc://"));
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("conflict metadata defaults consume Go payload metadata_defaults as authority", () => {
  const baseLocal = {
    id: "doc-1",
    title: "Local",
    parent_id: null,
    sort_order: 1,
    tags: ["l"],
    deleted_at: null,
    kdoc: { schema: "kdoc", version: 1, type: "document", content: [] },
  };
  const localDeleted = { ...baseLocal, deleted_at: "2026-06-01T00:00:00Z" };
  const remoteActive = { ...baseLocal, id: "doc-1", title: "Remote", deleted_at: null };

  // Go computes the conservative deleted_at choice; the frontend honors it.
  const payload = {
    conflict_id: "c1",
    node_id: "doc-1",
    kind: "metadata",
    local: localDeleted,
    remote: remoteActive,
    metadata_defaults: {
      title: "local" as const,
      parent_id: "local" as const,
      sort_order: "local" as const,
      tags: "local" as const,
      deleted_at: "remote" as const,
    },
  };
  const resolved = resolveMetadataMergeChoice(payload);
  assert.equal(resolved.title, "local");
  assert.equal(resolved.deleted_at, "remote", "deleted_at must follow Go's non-deleted side default");
  assert.deepEqual(resolved, payload.metadata_defaults);

  // Partial host defaults still take precedence over the trivial base fallback.
  const partial = resolveMetadataMergeChoice({
    ...payload,
    metadata_defaults: { title: "remote" as const },
  });
  assert.equal(partial.title, "remote");
  assert.equal(partial.deleted_at, "local");

  // Absent metadata_defaults falls back only to the trivial side base.
  const fallback = resolveMetadataMergeChoice({
    conflict_id: "c2",
    node_id: "doc-1",
    kind: "metadata",
    local: localDeleted,
    remote: remoteActive,
  });
  assert.deepEqual(fallback, {
    title: "local",
    parent_id: "local",
    sort_order: "local",
    tags: "local",
    deleted_at: "local",
  });
  const remoteOnly = resolveMetadataMergeChoice({
    conflict_id: "c3",
    node_id: "doc-1",
    kind: "remote_deleted",
    local: null,
    remote: remoteActive,
  });
  assert.equal(remoteOnly.title, "remote");
  assert.equal(remoteOnly.deleted_at, "remote");
});

test("mergeKdocDiff flow produces valid KDoc from conflict decisions", () => {
  const localKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      { type: "paragraph", id: "p1", content: [{ type: "text", text: "local text" }] },
    ],
  };
  const remoteKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      { type: "paragraph", id: "p1", content: [{ type: "text", text: "remote text" }] },
      { type: "paragraph", id: "p2", content: [{ type: "text", text: "remote added" }] },
    ],
  };
  const payload = {
    conflict_id: "c-content",
    node_id: "doc-1",
    kind: "content",
    local_label: "本地",
    remote_label: "远端",
    local: { id: "doc-1" },
    remote: { id: "doc-1" },
    local_kdoc: localKdoc,
    remote_kdoc: remoteKdoc,
  };
  const defaultMerged = computeMergedConflictKdoc(payload, {});
  assert.equal(defaultMerged.schema, "kdoc");
  assert.equal(defaultMerged.version, 1);
  assert.equal((defaultMerged.content as unknown[]).length, 1);
  assert.equal(
    ((defaultMerged.content as Array<{ content: Array<{ text: string }> }>)[0].content[0]).text,
    "local text",
  );

  const merged = computeMergedConflictKdoc(payload, { "blk-p1": "right", "blk-p2": "right" });
  const blocks = merged.content as Array<{ id: string; content: Array<{ text: string }> }>;
  assert.equal(blocks.length, 2);
  assert.equal(blocks[0].content[0].text, "remote text");
  assert.equal(blocks[1].id, "p2");
  assert.equal(blocks[1].content[0].text, "remote added");

  // Missing remote content is surfaced as an error instead of producing invalid output.
  assert.throws(() => computeMergedConflictKdoc({ ...payload, remote_kdoc: null }, {}), /local and remote KDoc/);
});

test("editor host controller exposes merge decision result for content conflict", () => {
  const localKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "local" }] }],
  };
  const remoteKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "remote" }] }],
  };
  const fakeEditor: EditorHandleLike = {
    getKdoc: () => localKdoc,
    replaceDocument: () => true,
  };
  const controller = createEditorHostController({
    getEditor: () => fakeEditor,
    getScrollTop: () => 0,
    setScrollTop: () => undefined,
  });
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "conflict_c1",
      doc_id: "doc-1",
      title: "Conflict Doc",
      view_mode: "diff",
      scroll_top: 0,
      rev: 2,
      content_hash: "sha256:local",
      kdoc: localKdoc,
      conflict_merge: {
        conflict_id: "c1",
        node_id: "doc-1",
        kind: "content",
        local_label: "本地 (Local)",
        remote_label: "远端 (Remote)",
        local: { id: "doc-1" },
        remote: { id: "doc-1" },
        local_kdoc: localKdoc,
        remote_kdoc: remoteKdoc,
      },
    }),
    true,
  );
  assert.equal(controller.getSnapshot().conflict_merge_id, "c1");
  const initial = controller.getConflictMergeResult();
  assert.ok(initial);
  assert.equal(initial!.error, "");
  assert.equal(
    ((initial!.merged_kdoc!.content as Array<{ content: Array<{ text: string }> }>)[0]).content[0].text,
    "local",
  );
  controller.handleMergeDecisionChange({ "blk-p1": "right" }, { anchorId: "blk-p1", choice: "right" });
  const updated = controller.getConflictMergeResult();
  assert.equal(
    ((updated!.merged_kdoc!.content as Array<{ content: Array<{ text: string }> }>)[0]).content[0].text,
    "remote",
  );
  assert.deepEqual(updated!.decisions, { "blk-p1": "right" });

  // Metadata-only payload never produces a merged diff body and exposes kind metadata.
  controller.applyHostDocument({
    has_document: true,
    tab_id: "conflict_c2",
    doc_id: "doc-1",
    title: "Conflict Doc",
    view_mode: "diff",
    scroll_top: 0,
    rev: 2,
    content_hash: "sha256:same",
    kdoc: localKdoc,
    conflict_merge: {
      conflict_id: "c2",
      node_id: "doc-1",
      kind: "metadata",
      local: { id: "doc-1" },
      remote: { id: "doc-1" },
      local_kdoc: localKdoc,
      remote_kdoc: localKdoc,
    },
  });
  assert.equal(controller.getSnapshot().conflict_merge_kind, "metadata");
  const metaResult = controller.getConflictMergeResult();
  assert.ok(metaResult);
  assert.equal(metaResult!.merged_kdoc, null);
});

test("App renders KdocDiffView in merge mode and handles onDecisionChange", async () => {
  const localKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "local merge side" }] }],
  };
  const remoteKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "remote merge side" }] }],
  };
  const payload = {
    has_document: true,
    tab_id: "conflict_c1",
    doc_id: "doc-conflict",
    title: "Merge Doc",
    view_mode: "diff" as const,
    scroll_top: 0,
    rev: 2,
    content_hash: "sha256:local",
    kdoc: localKdoc,
    conflict_merge: {
      conflict_id: "c1",
      node_id: "doc-conflict",
      kind: "content",
      local_label: "本地 (Local)",
      remote_label: "远端 (Remote)",
      local: { id: "doc-conflict", title: "Local" },
      remote: { id: "doc-conflict", title: "Remote" },
      local_kdoc: localKdoc,
      remote_kdoc: remoteKdoc,
    },
  };
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string) => {
      if (method === "HostBridge.GetActiveDocument") return payload;
      if (method === "HostBridge.SampleAssetSHA256") return "c".repeat(64);
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 80));
    });
    const diffRoot = container.querySelector("[data-kdoc-diff]");
    assert.ok(diffRoot, "expected KdocDiffView to render for content conflict");
    assert.equal(diffRoot.getAttribute("data-diff-mode"), "merge");
    assert.equal(container.querySelector("[data-testid='gota-diff-placeholder']"), null);
    assert.ok((container.textContent ?? "").includes("本地 (Local)"));
    assert.ok((container.textContent ?? "").includes("远端 (Remote)"));
    const hostApi = (
      win as unknown as {
        __gotaHost?: {
          getConflictMergeResult: () => {
            conflict_id: string;
            decisions: Record<string, "left" | "right">;
            merged_kdoc: { content: Array<{ content: Array<{ text: string }> }> } | null;
            error: string;
          } | null;
        };
      }
    ).__gotaHost;
    assert.ok(hostApi);
    assert.equal(hostApi!.getConflictMergeResult()!.error, "");
    assert.equal(
      hostApi!.getConflictMergeResult()!.merged_kdoc!.content[0].content[0].text,
      "local merge side",
    );

    // Clicking "accept right" in KdocDiffView fires onDecisionChange and updates merged output.
    const acceptRight = container.querySelector(
      'button[data-diff-merge-pick="right"][data-diff-merge-anchor="blk-p1"]',
    ) as unknown as HTMLElement | null;
    assert.ok(acceptRight, "expected per-block merge button");
    await act(async () => {
      acceptRight!.click();
      await new Promise((resolve) => setTimeout(resolve, 40));
    });
    const result = hostApi!.getConflictMergeResult();
    assert.ok(result);
    assert.equal(
      result!.merged_kdoc!.content[0].content[0].text,
      "remote merge side",
    );
    assert.deepEqual(result!.decisions, { "blk-p1": "right" });

    // Metadata-only conflict renders lightweight notice and no KdocDiffView.
    await act(async () => {
      (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost.applyHostDocument({
        ...payload,
        tab_id: "conflict_c2",
        conflict_merge: {
          conflict_id: "c2",
          node_id: "doc-conflict",
          kind: "metadata",
          local: { id: "doc-conflict" },
          remote: { id: "doc-conflict" },
          local_kdoc: localKdoc,
          remote_kdoc: localKdoc,
        },
      });
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    assert.equal(container.querySelector("[data-kdoc-diff]"), null);
    assert.ok(container.querySelector("[data-testid='gota-metadata-conflict-notice']"));
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("proposal host controller computes merged KDoc from per-block decisions", () => {
  const localKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "local proposal side" }] }],
  };
  const targetKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "target proposal side" }] }],
  };
  const fakeEditor: EditorHandleLike = {
    getKdoc: () => localKdoc,
    replaceDocument: () => true,
  };
  const controller = createEditorHostController({
    getEditor: () => fakeEditor,
    getScrollTop: () => 0,
    setScrollTop: () => {},
  });
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "proposal_prop_1",
      doc_id: "doc-prop",
      title: "Proposal Doc",
      view_mode: "diff",
      scroll_top: 0,
      rev: 2,
      content_hash: "sha256:local",
      kdoc: localKdoc as unknown as Record<string, unknown>,
      proposal_merge: {
        proposal_id: "prop_1",
        doc_id: "doc-prop",
        kind: "patch",
        base_rev: 1,
        current_rev: 2,
        stale: true,
        local: { id: "doc-prop", title: "Local" },
        local_kdoc: localKdoc,
        target_kdoc: targetKdoc,
      },
    }),
    true,
  );
  assert.equal(controller.getSnapshot().proposal_merge_id, "prop_1");
  assert.ok(controller.getProposalMergePayload());
  const initial = controller.getProposalMergeResult();
  assert.ok(initial);
  assert.equal(initial!.proposal_id, "prop_1");
  assert.equal(initial!.error, "");
  assert.equal(
    (initial!.merged_kdoc as { content: Array<{ content: Array<{ text: string }> }> }).content[0].content[0].text,
    "local proposal side",
  );

  controller.handleProposalMergeDecisionChange(
    { "blk-p1": "right" },
    { anchorId: "blk-p1", choice: "right" },
  );
  const updated = controller.getProposalMergeResult();
  assert.ok(updated);
  assert.deepEqual(updated!.decisions, { "blk-p1": "right" });
  assert.equal(
    (updated!.merged_kdoc as { content: Array<{ content: Array<{ text: string }> }> }).content[0].content[0].text,
    "target proposal side",
  );

  const payload = controller.getProposalMergePayload()!;
  const merged = computeMergedProposalKdoc(payload, { "blk-p1": "right" });
  assert.equal(
    (merged as { content: Array<{ content: Array<{ text: string }> }> }).content[0].content[0].text,
    "target proposal side",
  );
});

test("replaceDocument apply payload preserves addToHistory undo contract and avoids dirty loop", () => {
  const docA = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p-a", content: [{ type: "text", text: "Original" }] }],
  };
  const docB = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p-a", content: [{ type: "text", text: "AI changed" }] }],
  };
  const replaced: Array<{ next: unknown; options: unknown }> = [];
  const notified: string[] = [];
  let liveKdoc: unknown = docA;
  const fakeEditor: EditorHandleLike = {
    getKdoc: () => liveKdoc,
    replaceDocument: (next, options) => {
      replaced.push({ next, options });
      liveKdoc = next;
      return true;
    },
  };
  const controller = createEditorHostController({
    getEditor: () => fakeEditor,
    getScrollTop: () => 40,
    setScrollTop: () => {},
    notifyDirty: (docId) => notified.push(docId),
  });
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "A",
      view_mode: "editor",
      scroll_top: 40,
      rev: 2,
      content_hash: "sha256:new",
      kdoc: docB as unknown as Record<string, unknown>,
      replace: { preserveSelection: true, addToHistory: true, emitUpdate: false },
    }),
    true,
  );
  assert.deepEqual(replaced[0].options, {
    preserveSelection: true,
    addToHistory: true,
    emitUpdate: false,
  });
  assert.equal(controller.isDirty(), false);
  assert.equal(controller.probe().edit_seq, 0);
  assert.deepEqual(notified, []);
  assert.deepEqual(controller.probe().kdoc, docB);
});

test("App renders stale proposal KdocDiffView merge view and applies decisions", async () => {
  const localKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "local proposal side" }] }],
  };
  const targetKdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "target proposal side" }] }],
  };
  const payload = {
    has_document: true,
    tab_id: "proposal_prop_1",
    doc_id: "doc-prop",
    title: "Proposal Doc",
    view_mode: "diff" as const,
    scroll_top: 0,
    rev: 2,
    content_hash: "sha256:local",
    kdoc: localKdoc,
    proposal_merge: {
      proposal_id: "prop_1",
      doc_id: "doc-prop",
      kind: "patch",
      doc_title: "Proposal Doc",
      base_rev: 1,
      current_rev: 2,
      stale: true,
      local_label: "当前本地 (Local)",
      target_label: "提案目标 (Proposal)",
      local: { id: "doc-prop", title: "Local" },
      local_kdoc: localKdoc,
      target_kdoc: targetKdoc,
    },
  };
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string) => {
      if (method === "HostBridge.GetActiveDocument") return payload;
      if (method === "HostBridge.SampleAssetSHA256") return "d".repeat(64);
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 80));
    });
    const proposalRoot = container.querySelector("[data-testid='gota-proposal-diff']");
    assert.ok(proposalRoot, "expected proposal diff container");
    assert.equal(proposalRoot!.getAttribute("data-stale"), "true");
    const diffRoot = proposalRoot!.querySelector("[data-kdoc-diff]");
    assert.ok(diffRoot, "expected KdocDiffView for stale proposal");
    assert.equal(diffRoot!.getAttribute("data-diff-mode"), "merge");
    assert.ok((container.textContent ?? "").includes("当前本地 (Local)"));
    assert.ok((container.textContent ?? "").includes("提案目标 (Proposal)"));
    const hostApi = (
      win as unknown as {
        __gotaHost?: {
          getProposalMergeResult: () => {
            proposal_id: string;
            decisions: Record<string, "left" | "right">;
            merged_kdoc: { content: Array<{ content: Array<{ text: string }> }> } | null;
            error: string;
          } | null;
        };
      }
    ).__gotaHost;
    assert.ok(hostApi);
    assert.equal(hostApi!.getProposalMergeResult()!.proposal_id, "prop_1");
    assert.equal(hostApi!.getProposalMergeResult()!.error, "");
    assert.equal(
      hostApi!.getProposalMergeResult()!.merged_kdoc!.content[0].content[0].text,
      "local proposal side",
    );
    const acceptRight = container.querySelector(
      'button[data-diff-merge-pick="right"][data-diff-merge-anchor="blk-p1"]',
    ) as unknown as HTMLElement | null;
    assert.ok(acceptRight, "expected per-block merge pick button");
    await act(async () => {
      acceptRight!.click();
      await new Promise((resolve) => setTimeout(resolve, 40));
    });
    const result = hostApi!.getProposalMergeResult();
    assert.ok(result);
    assert.equal(result!.merged_kdoc!.content[0].content[0].text, "target proposal side");
    assert.deepEqual(result!.decisions, { "blk-p1": "right" });

    await act(async () => {
      (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost.applyHostDocument({
        ...payload,
        tab_id: "proposal_prop_2",
        proposal_merge: {
          proposal_id: "prop_2",
          doc_id: "doc-prop",
          kind: "meta",
          base_rev: 1,
          current_rev: 1,
          stale: false,
          local: { id: "doc-prop" },
          local_kdoc: localKdoc,
          target_meta: { title: "New Title" },
        },
      });
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    assert.equal(container.querySelector("[data-kdoc-diff]"), null);
    assert.ok(container.querySelector("[data-testid='gota-metadata-proposal-notice']"));
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("App reports selected editor block IDs to Go host for AI context", async () => {
  const baseDoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "p1",
        content: [{ type: "text", text: "Selected block alpha" }],
      },
      {
        type: "paragraph",
        id: "p2",
        content: [{ type: "text", text: "Selected block beta" }],
      },
    ],
  };
  const activePayload = {
    has_document: true,
    tab_id: "tab-a",
    doc_id: "doc-a",
    title: "Alpha",
    view_mode: "editor" as const,
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:alpha",
    kdoc: baseDoc,
  };
  const bridgeCalls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      bridgeCalls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return activePayload;
      if (method === "HostBridge.GetDocumentLinks") {
        return { doc_id: "doc-a", title: "Alpha", outlinks: [], backlinks: [] };
      }
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 80));
    });
    const hostEl = container.querySelector(".gota-editor-host") as unknown as HTMLElement;
    assert.ok(hostEl, "expected editor host");
    const found = findTextNode(container, "Selected block alpha");
    assert.ok(found);
    const selection = win.getSelection() as unknown as {
      removeAllRanges(): void;
      addRange(range: unknown): void;
    } | null;
    assert.ok(selection);
    const range = win.document.createRange() as unknown as {
      setStart(node: unknown, offset: number): void;
      setEnd(node: unknown, offset: number): void;
    };
    range.setStart(found.node, 0);
    range.setEnd(found.node, 8);
    selection.removeAllRanges();
    selection.addRange(range);
    assert.deepEqual(selectedBlockIdsFromSelection(hostEl, selection as unknown as Selection), ["p1"]);
    await act(async () => {
      (win.document as unknown as { dispatchEvent(ev: unknown): void }).dispatchEvent(
        new win.Event("selectionchange"),
      );
      await new Promise((resolve) => setTimeout(resolve, 40));
    });
    const selectionCalls = bridgeCalls.filter(
      (c) => c.method === "HostBridge.UpdateEditorSelection",
    );
    const selectionCall = selectionCalls[selectionCalls.length - 1];
    assert.ok(selectionCall, "expected selectionchange to report block IDs to Go host");
    assert.deepEqual(selectionCall!.args, ["doc-a", ["p1"]]);
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("normalizeKdocForEditor ensures empty documents replace with a blank paragraph instead of failing", async () => {
  assert.deepEqual(normalizeKdocForEditor(null), EMPTY_EDITOR_KDOC);
  assert.deepEqual(
    normalizeKdocForEditor({ schema: "kdoc", version: 1, type: "document", content: [] }),
    EMPTY_EDITOR_KDOC,
  );
  const nonEmpty = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "Hi" }] }],
  };
  assert.equal(normalizeKdocForEditor(nonEmpty), nonEmpty);

  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string) => {
      if (method === "HostBridge.GetActiveDocument") {
        return {
          has_document: true,
          tab_id: "tab-empty",
          doc_id: "doc-empty",
          title: "未命名",
          view_mode: "editor",
          scroll_top: 0,
          rev: 1,
          content_hash: "sha256:empty",
          kdoc: { schema: "kdoc", version: 1, type: "document", content: [] },
        };
      }
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 60));
    });
    const text = container.textContent ?? "";
    assert.ok(
      !text.includes("Gota Desktop Bootstrap Spike"),
      `empty document must not display bootstrap spike content, got: ${text}`,
    );
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});


test("importDroppedFilesViaBridge streams >16MB files in bounded chunks", async () => {
  const total = 17 * 1024 * 1024;
  const chunkSize = 1024 * 1024;
  const sliceCalls: Array<[number, number]> = [];
  const calls: Array<{ method: string; args: unknown[] }> = [];
  let wholeBufferReads = 0;
  const fakeFile = {
    name: "large.pdf",
    type: "application/pdf",
    size: total,
    async arrayBuffer(): Promise<ArrayBuffer> {
      wholeBufferReads += 1;
      throw new Error("must not read the whole dropped file");
    },
    slice(start: number, end: number) {
      sliceCalls.push([start, end]);
      return {
        async arrayBuffer(): Promise<ArrayBuffer> {
          return new Uint8Array([start % 256, end % 256]).buffer;
        },
      };
    },
  } as unknown as File;

  const result = await importDroppedFilesViaBridge(async <T = unknown>(method: string, ...args: unknown[]) => {
    calls.push({ method, args });
    if (method === "HostBridge.BeginDroppedFileUpload") {
      return { upload_id: "up-large", filename: "large.pdf", media_type: "application/pdf" } as T;
    }
    if (method === "HostBridge.AppendDroppedFileChunk") {
      return { upload_id: "up-large", bytes_received: chunkSize } as T;
    }
    if (method === "HostBridge.FinishDroppedFileUpload") {
      return { node_ids: ["node-large"], errors: [] } as T;
    }
    return null as T;
  }, [fakeFile]);

  assert.equal(wholeBufferReads, 0);
  assert.deepEqual(result, { node_ids: ["node-large"], errors: [] });
  assert.equal(sliceCalls.length, 17);
  assert.deepEqual(sliceCalls[0], [0, chunkSize]);
  assert.equal(sliceCalls[sliceCalls.length - 1][1], total);
  for (const [start, end] of sliceCalls) {
    assert.ok(end - start <= chunkSize, `chunk ${start}-${end} exceeded bound`);
  }
  assert.equal(
    calls.filter((c) => c.method === "HostBridge.AppendDroppedFileChunk").length,
    17,
  );
  assert.equal(calls.filter((c) => c.method === "HostBridge.BeginDroppedFileUpload").length, 1);
  assert.equal(calls.filter((c) => c.method === "HostBridge.FinishDroppedFileUpload").length, 1);
  assert.equal(calls.some((c) => c.method === "HostBridge.ImportDroppedFiles"), false);
});
